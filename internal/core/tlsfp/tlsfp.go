// Package tlsfp 为 XDownload 的 HTTP(S) 传输层提供浏览器 TLS 指纹模拟
// （R-20261205-006，对标 GhostDownloader 的 wreq 思路）。
//
// 背景：Go 原生 crypto/tls 的 ClientHello（扩展顺序 / 密码套件 / 曲线组 /
// 无 GREASE）特征明显，风控 CDN（网盘直链、CF 盾站）易据此 403 或 RST
// 断流。本包在拨号层用 uTLS（BSD-3）复刻真实浏览器的 ClientHello，
// HTTP 语义（连接池、重试、Range 请求）仍完全由标准库 net/http 负责。
//
// 指纹选择由 config.NetCfg.TLSFingerprint 决定：
//
//	go     —— 原生 crypto/tls 栈（默认，与历史版本行为零差异）
//	chrome / firefox / safari / edge / ios —— 对应浏览器指纹
//	random —— 每个下载任务随机挑一个非 go 的浏览器指纹（见 WithTask）
//
// 设计要点：
//   - net/http 的 Transport 只会把 *tls.Conn 交给 TLSNextProto 做 HTTP/2
//     升级，而 uTLS 握手产物 *utls.UConn 不是 *tls.Conn，因此 HTTP/2 必须
//     由独立的 x/net/http2.Transport 承接（Router 负责按 ALPN 结果路由）。
//   - 每个 ClientHello 都按浏览器真实 ALPN 列表 ["h2","http/1.1"] 发出，
//     由服务端决定协商结果，客户端只负责把连接交给对应的传输层。
//   - 代理语义与原生 http.Transport{Proxy: http.ProxyFromEnvironment}
//     一致：HTTP(S) 代理走 CONNECT 隧道，SOCKS5(h) 走 x/net/proxy，
//     NO_PROXY 匹配逻辑复用同一个 ProxyFromEnvironment 实现。
package tlsfp

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strings"

	utls "github.com/refraction-networking/utls"
	"github.com/xdownload/xdownload/internal/config"
)

// 指纹键名（config.net.tls_fingerprint 取值）。
const (
	Go      = "go"      // 原生 crypto/tls（默认）
	Chrome  = "chrome"  // Google Chrome
	Firefox = "firefox" // Mozilla Firefox
	Safari  = "safari"  // Apple Safari (macOS)
	Edge    = "edge"    // Microsoft Edge
	IOS     = "ios"     // iOS Safari (iPhone/iPad)
	Random  = "random"  // 每任务随机一个非 go 浏览器指纹
)

// ErrUnknownFingerprint 指纹键名非法。
var ErrUnknownFingerprint = errors.New("tlsfp: 未知的 TLS 指纹")

// Names 返回全部合法指纹键名（固定顺序，供 UI / RPC 校验）。
func Names() []string {
	return []string{Go, Chrome, Firefox, Safari, Edge, IOS, Random}
}

// browserNames 返回 random 可抽取的浏览器指纹（不含 go）。
func browserNames() []string {
	return []string{Chrome, Firefox, Safari, Edge, IOS}
}

// Normalize 规范化指纹键名：去空白、转小写；空串视为默认 go。
// 第二个返回值表示键名是否合法。
func Normalize(name string) (string, bool) {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" {
		return Go, true
	}
	for _, k := range Names() {
		if n == k {
			return n, true
		}
	}
	return n, false
}

// ClientHelloIDFor 把指纹键名映射到 uTLS 的 ClientHelloID。
// go / random 不对应固定 ID（go 走原生栈，random 见 randomClientHelloID）。
func ClientHelloIDFor(name string) (utls.ClientHelloID, bool) {
	switch name {
	case Chrome:
		// HelloChrome_Auto = 库内推荐的最新 Chrome 版本（v1.8.2 为 Chrome 133）。
		// 库升级时自动跟进最新指纹；go.mod 锁定版本后行为稳定。
		return utls.HelloChrome_Auto, true
	case Firefox:
		return utls.HelloFirefox_Auto, true
	case Safari:
		return utls.HelloSafari_Auto, true
	case Edge:
		// Edge 自 2020 起为 Chromium 内核，其 ClientHello 与同代 Chrome 逐字节
		// 同构（同一套 BoringSSL 配置：相同密码套件 / GREASE / 扩展顺序 / ALPN）。
		// uTLS 自带的 HelloEdge_85 为 2020 年旧样本、HelloEdge_106 被标注与本库
		// 不兼容，故 Edge 直接复用最新 Chrome 指纹，比陈旧样本更贴近真实 Edge。
		return utls.HelloChrome_Auto, true
	case IOS:
		return utls.HelloIOS_Auto, true
	}
	return utls.ClientHelloID{}, false
}

// randomBrowserName 从浏览器指纹中等概率抽取一个键名（供 random 模式使用）。
func randomBrowserName() string {
	names := browserNames()
	return names[rand.IntN(len(names))]
}

// randomClientHelloID 从浏览器指纹中等概率抽取一个 ClientHelloID（供 random 模式使用）。
func randomClientHelloID() utls.ClientHelloID {
	id, _ := ClientHelloIDFor(randomBrowserName())
	return id
}

// Options 微调非指纹相关的传输细节。零值 = 与 segmenter 历史 Transport 完全一致。
type Options struct {
	// Proxy 解析代理；nil 表示 http.ProxyFromEnvironment（与原生行为一致）。
	Proxy func(*http.Request) (*url.URL, error)
	// TCPDialContext 自定义 TCP 拨号（极少需要；测试注入用）。nil 表示标准库零值拨号器。
	TCPDialContext func(ctx context.Context, network, addr string) (net.Conn, error)
	// ALPN 为空时使用浏览器真实列表 ["h2","http/1.1"]。
	ALPN []string
}

// BuildTransport 按配置构建 HTTP 传输层（R-20261205-006 统一构建点）。
//
//   - go（默认 / 空串）：返回原生 *http.Transport，字段与历史实现逐项一致
//     （InsecureSkipVerify=!verify_tls、ProxyFromEnvironment、ForceAttemptHTTP2）。
//   - 浏览器指纹：返回 *Router（http.RoundTripper），拨号层用 uTLS 握手，
//     按 ALPN 协商结果在 HTTP/1.1 / HTTP/2 连接池间路由。
//
// 返回类型为 http.RoundTripper 而非 *http.Transport：uTLS 的握手产物不是
// *tls.Conn，net/http 无法为其做 HTTP/2 升级，必须由 Router 显式路由。
// 键名非法时返回 ErrUnknownFingerprint。
func BuildTransport(cfg config.NetCfg) (http.RoundTripper, error) {
	return Build(cfg, Options{})
}

// Build 同 BuildTransport，但允许覆盖传输细节（测试 / 后续接 net.proxy 用）。
func Build(cfg config.NetCfg, opt Options) (http.RoundTripper, error) {
	name, ok := Normalize(cfg.TLSFingerprint)
	if !ok {
		return nil, fmt.Errorf("%w %q（可选: %s）", ErrUnknownFingerprint, cfg.TLSFingerprint, strings.Join(Names(), "/"))
	}
	if name == Go {
		return nativeTransport(cfg, opt), nil
	}
	return newRouter(cfg, name, opt), nil
}

// NewClient 按配置构建 http.Client（不跟随重定向策略等保持零值默认，
// 与 segmenter 历史用法一致）。键名非法时返回 ErrUnknownFingerprint。
func NewClient(cfg config.NetCfg) (*http.Client, error) {
	rt, err := BuildTransport(cfg)
	if err != nil {
		return nil, err
	}
	return &http.Client{Transport: rt}, nil
}

// NewClientCompat 同 NewClient，但键名非法 / 为空时回退原生 go 栈，
// 保证引擎始终可用（供无错误返回路径的调用方使用）。
func NewClientCompat(cfg config.NetCfg) *http.Client {
	opt := Options{}
	// REVIEW-FIX-20261211（全局代理）：设置页 net.proxy 此前从未进入传输层
	// （Build 只认 Options.Proxy），填了等于直连。这里把配置里的代理转成
	// 固定 Proxy 解析函数；空串/非法值退回 http.ProxyFromEnvironment（历史行为）。
	if p := proxyFunc(cfg.Proxy); p != nil {
		opt.Proxy = p
	}
	rt, err := Build(cfg, opt)
	if err != nil {
		cfg.TLSFingerprint = Go
		rt, _ = Build(cfg, opt)
	}
	return &http.Client{Transport: rt}
}

// proxyFunc 把配置里的代理串转成 http.Transport 的 Proxy 解析函数。
// 支持 http/https/socks5/socks5h（socks5h 归一为 socks5，DNS 交由代理侧解析）；
// socks5h 的语义差异在原生栈中不可见，这里只保证"填了代理就走代理"。
func proxyFunc(raw string) func(*http.Request) (*url.URL, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return nil
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	case "socks5", "socks5h":
		u.Scheme = "socks5"
	case "":
		u.Scheme = "http"
	default:
		return nil
	}
	return func(*http.Request) (*url.URL, error) { return u, nil }
}

// nativeTransport 复刻 segmenter 历史 Transport（行为零变化基线）。
func nativeTransport(cfg config.NetCfg, opt Options) *http.Transport {
	proxy := http.ProxyFromEnvironment
	if opt.Proxy != nil {
		proxy = opt.Proxy
	}
	t := &http.Transport{
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: !cfg.VerifyTLS}, //nolint:gosec // task-level opt-out
		Proxy:             proxy,
		ForceAttemptHTTP2: true,
	}
	if opt.TCPDialContext != nil {
		t.DialContext = opt.TCPDialContext
	}
	return t
}
