package metalink

// SEC-20261213（LEAD 2026-12-13 安全加固单）：Metalink SSRF 守卫。
//
// 一期（H-04）只拒了 file:// 与 userinfo；清单里的 `<url>` / `<metaurl>` 仍可
// 直指内网、回环、云元数据（169.254.169.254）等地址，而调度层对这些地址是
// **真的会发请求**的——这就是 SSRF。本文件补两层判定：
//
//  1. CheckURL（静态判定）：解析清单自身地址、metaurl、以及清单里的下载目标，
//     按 scheme / userinfo / 主机地址判定。IP 字面量必须**先归一化再判**：
//     十进制整数（`2130706433`）、十六进制（`0x7f000001`）、八进制
//     （`0177.0.0.1` / `00177.0.0.1`）、混合进制（`127.1` / `127.0.1`）、
//     尾点（`127.0.0.1.`）、IPv6 映射（`[::ffff:127.0.0.1]`）、URL 编码
//     （`%31%32%37.0.0.1`）。net.ParseIP 对这些形态里的绝大多数返回 nil，
//     所以本文件自带 parseHostIP（inet_aton 语义），不依赖 net.ParseIP 兜底。
//
//  2. DialGuard（动态判定）：把守卫挂到 http.Client 的 DialContext 上，**在
//     拨号时对解析结果再判一次**，并直接拨到已判定的 IP（而不是把 host 交回
//     系统解析器再解析一次），从而封死 DNS rebinding——静态判定时域名解析成
//     公网、拨号瞬间解析成 127.0.0.1 的经典走法。
//
// 角色差异（重要，别把 ftp 判死了）：
//   - 清单 / metaurl 的**获取地址**（RoleManifest）：只允许 http/https。
//     ftp 在这里一律 ErrURLScheme ——「为了拿清单去连 FTP」不是既有能力，
//     放开它等于多开一条非 HTTP 的清单取回通道。
//   - 清单里的**下载目标列表**（RoleDownload）：http/https/ftp 都允许
//     （与 H-02 的 ftp 镜像语义一致），只做私网 / userinfo 判定。
//
// 本文件**不发网络请求**：静态判定纯字符串；拨号守卫只在有人真的用它拨号时
// 才解析/连接（测试全部用注入的 Resolver/Dial，不触外网）。

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// SSRF 守卫的可判别错误（调用方用 errors.Is 分类，日志用 BlockedError.Reason）。
var (
	// ErrURLScheme 方案不在该角色的白名单内（含相对路径、非网络 scheme）。
	ErrURLScheme = errors.New("metalink: 拒绝的 URL scheme")
	// ErrURLHost URL 缺少主机名。
	ErrURLHost = errors.New("metalink: URL 缺少主机名")
	// ErrURLPrivateIP 目标是私网 / 回环 / 链路本地 / 未指定地址（SSRF）。
	ErrURLPrivateIP = errors.New("metalink: URL 指向私网/回环地址")
	// ErrURLUserinfo URL 含 userinfo（`http://user:pass@host/x`）。
	ErrURLUserinfo = errors.New("metalink: URL 含 userinfo")
)

// 阻断原因（BlockedError.Reason 的取值，用于分类计数与日志）。
const (
	ReasonScheme      = "scheme"          // scheme 不在白名单
	ReasonFTPManifest = "ftp-as-manifest" // ftp 出现在清单/metaurl 获取位置
	ReasonUserinfo    = "userinfo"        // 含 user:pass@
	ReasonHost        = "host"            // 缺主机名 / 空地址
	ReasonPrivate     = "private"         // 10/8、172.16/12、192.168/16、fc00::/7
	ReasonLoopback    = "loopback"        // 127/8、::1
	ReasonLinkLocal   = "link-local"      // 169.254/16、fe80::/10
	ReasonUnspecified = "unspecified"     // 0.0.0.0/8、::
)

// URLRole 决定 scheme 白名单（见文件头「角色差异」）。
type URLRole int

const (
	// RoleManifest 清单 / metaurl 的**获取地址**：仅 http/https。
	RoleManifest URLRole = iota
	// RoleDownload 清单里的**下载目标**：http/https/ftp。
	RoleDownload
)

// BlockedError 把「为什么被拒」结构化，调用方据此做分类计数并落日志。
// Unwrap 到 Kind，因此 errors.Is(err, ErrURLPrivateIP) 等判定仍然可用。
type BlockedError struct {
	// Kind 四类可判别错误之一（ErrURLScheme/ErrURLHost/ErrURLPrivateIP/ErrURLUserinfo）。
	Kind error
	// Reason 具体原因（Reason* 常量）。
	Reason string
	// Host 被判定的主机名（可原样进日志，不含凭据）。
	Host string
}

func (e *BlockedError) Error() string {
	if e == nil {
		return "metalink: SSRF 守卫拒绝"
	}
	host := ""
	if e.Host != "" {
		host = " host=" + e.Host
	}
	return fmt.Sprintf("%v（reason=%s%s）", e.Kind, e.Reason, host)
}

// Unwrap 返回四类可判别错误，保持 errors.Is 语义。
func (e *BlockedError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Kind
}

func blocked(kind error, reason, host string) error {
	return &BlockedError{Kind: kind, Reason: reason, Host: host}
}

// CheckURL 校验「清单自身 / metaurl 的获取地址」：只允许 http/https。
//
// 拒绝顺序：空地址 → scheme → userinfo → 主机 → 私网地址（归一化后判定）。
// 返回的错误都可用 errors.Is 判定四类之一，*BlockedError 给出细分原因。
func CheckURL(raw string) error { return checkURL(raw, RoleManifest) }

// CheckDownloadURL 校验「清单里的下载目标」：http/https/ftp 均可，
// 但仍拒绝 userinfo 与私网/回环地址（那正是 SSRF 的落点）。
func CheckDownloadURL(raw string) error { return checkURL(raw, RoleDownload) }

func checkURL(raw string, role URLRole) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return blocked(ErrURLHost, ReasonHost, "")
	}
	// URL 编码的主机位（`%31%32%37.0.0.1`）会让 url.Parse 直接报错（Go 对 host
	// 位置的非法转义 fail-closed），那样只能归到 scheme 类、丢掉「私网」这个
	// 真实原因。先把 authority 的百分号编码还原，再走统一判定。
	raw = decodeAuthorityEscapes(raw)
	u, err := url.Parse(raw)
	if err != nil {
		// 解析失败按 scheme 类归口（畸形地址不进入任何请求路径）。
		return blocked(ErrURLScheme, ReasonScheme, "")
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	switch scheme {
	case "http", "https":
	case "ftp":
		if role != RoleDownload {
			return blocked(ErrURLScheme, ReasonFTPManifest, "")
		}
	default:
		return blocked(ErrURLScheme, ReasonScheme, "")
	}
	if u.User != nil {
		return blocked(ErrURLUserinfo, ReasonUserinfo, "")
	}
	host := u.Hostname()
	if host == "" {
		return blocked(ErrURLHost, ReasonHost, "")
	}
	if ip, ok := parseHostIP(host); ok {
		if reason, isBlocked := blockReason(ip); isBlocked {
			return blocked(ErrURLPrivateIP, reason, host)
		}
	}
	return nil
}

// decodeAuthorityEscapes 只还原 `scheme://authority` 里 authority 段的百分号
// 编码（`%31%32%37.0.0.1` → `127.0.0.1`），其余部分（path/query/fragment）
// 原样保留——避免顺手改写查询串语义。authority 段没有 `%` 时零改动。
func decodeAuthorityEscapes(raw string) string {
	i := strings.Index(raw, "://")
	if i < 0 {
		return raw
	}
	rest := raw[i+3:]
	end := len(rest)
	if j := strings.IndexAny(rest, "/?#"); j >= 0 {
		end = j
	}
	authority := rest[:end]
	if !strings.ContainsRune(authority, '%') {
		return raw
	}
	dec, err := url.PathUnescape(authority)
	if err != nil || dec == authority {
		return raw
	}
	return raw[:i+3] + dec + rest[end:]
}

// parseHostIP 把「被 URL 主机位接受的各种 IP 形态」归一化成 net.IP。
//
// 与 net.ParseIP 的差别（本函数存在的唯一理由）：ParseIP 只认点分十进制与
// 标准 IPv6 字面量，对 `2130706433`、`0x7f000001`、`0177.0.0.1`、`127.1`、
// `127.0.0.1.`、`%31%32%37.0.0.1` 一律返回 nil——浏览器与 inet_aton 却都认，
// 于是这些形态天然就是 SSRF 绕过的入口。
//
// 返回 (ip, true) 表示「这确实是个 IP 字面量」；返回 (nil, false) 表示是普通
// 域名（域名不做静态解析：本包不发网络，域名留给 DialGuard 在拨号层判定）。
func parseHostIP(host string) (net.IP, bool) {
	h := strings.TrimSpace(host)
	if h == "" {
		return nil, false
	}
	// URL 编码（`%31%32%37.0.0.1`）：url.Parse 会把 %XX 原样留在 Host 里。
	if strings.ContainsRune(h, '%') {
		if dec, err := url.PathUnescape(h); err == nil {
			h = dec
		}
	}
	h = strings.ToLower(h)
	// IPv6 字面量：`[::1]` / `[::ffff:127.0.0.1]` / `[fe80::1%25eth0]`。
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		h = h[1 : len(h)-1]
		if i := strings.IndexByte(h, '%'); i >= 0 { // zone id
			h = h[:i]
		}
	}
	// 尾点（`127.0.0.1.` 是合法的绝对域名写法，解析等价于 127.0.0.1）。
	h = strings.TrimRight(h, ".")
	if h == "" {
		return nil, false
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip, true
	}
	if strings.ContainsRune(h, ':') {
		return nil, false // 含冒号的非 IPv6：交由域名路径
	}
	return parseAtomsIP(h)
}

// parseAtomsIP 按 inet_aton 语义解析 1~4 段地址：
//
//	1 段：32 位整体（`2130706433`）
//	2 段：a(8) . b(24)（`127.1`）
//	3 段：a(8) . b(8) . c(16)（`127.0.1`）
//	4 段：a.b.c.d 各 8 位
//
// 每段的进制由前缀决定：`0x` 十六进制、前导 `0` 八进制、其余十进制。
func parseAtomsIP(h string) (net.IP, bool) {
	parts := strings.Split(h, ".")
	if len(parts) < 1 || len(parts) > 4 {
		return nil, false
	}
	vals := make([]uint64, len(parts))
	for i, p := range parts {
		v, ok := parseIPv4Atom(p)
		if !ok {
			return nil, false
		}
		vals[i] = v
	}
	var n uint64
	switch len(vals) {
	case 1:
		if vals[0] > 0xffffffff {
			return nil, false
		}
		n = vals[0]
	case 2:
		if vals[0] > 0xff || vals[1] > 0xffffff {
			return nil, false
		}
		n = vals[0]<<24 | vals[1]
	case 3:
		if vals[0] > 0xff || vals[1] > 0xff || vals[2] > 0xffff {
			return nil, false
		}
		n = vals[0]<<24 | vals[1]<<16 | vals[2]
	default:
		for _, v := range vals {
			if v > 0xff {
				return nil, false
			}
		}
		n = vals[0]<<24 | vals[1]<<16 | vals[2]<<8 | vals[3]
	}
	return net.IPv4(byte(n>>24), byte(n>>16), byte(n>>8), byte(n)).To4(), true
}

// parseIPv4Atom 解析单段：0x 十六进制 / 前导 0 八进制 / 十进制。
func parseIPv4Atom(s string) (uint64, bool) {
	if s == "" {
		return 0, false
	}
	base, digits := 10, s
	lower := strings.ToLower(s)
	switch {
	case strings.HasPrefix(lower, "0x"):
		base, digits = 16, s[2:]
	case len(s) > 1 && s[0] == '0':
		base, digits = 8, s[1:]
	}
	if digits == "" {
		return 0, false
	}
	v, err := strconv.ParseUint(digits, base, 32)
	if err != nil {
		return 0, false
	}
	return v, true
}

// envTestAllowLoopback 是「放开回环判定」的**测试专用**环境变量（值必须恰为 "1"）。
//
// RV-20261213（复审报告 P3 / fix-review-c）：原实现是导出的
// `SetTestAllowLoopback(bool)` + 包级 atomic 开关——虽无生产调用方，但
//   - 它是**导出符号**，会随发布二进制一起发出去（`strings`/`nm` 就能看到，
//     任何 import 本包的代码都能调用它），等于把"关掉 SSRF 回环拦截"的开关
//     做成公开 API；
//   - 一旦有人在生产路径误调，127/8 与 ::1 的拒绝就整层失效，且没有日志痕迹。
//
// 现改为两条闸同时满足才放开回环（其余原因一律不受影响）：
//  1. 环境变量 XD_TEST_ALLOW_LOOPBACK=1；
//  2. `testing.Testing()` 为真——该值来自 cmd/link 的 `-X testing.testBinary`，
//     `go test` 生成的二进制恒为 "1"，`go build` 产物恒为 "0"。
//
// 于是生产进程即使被人设了这个环境变量也不放行（见 TestLoopbackBlockedInProductionSemantics），
// 且本包不再导出任何开关符号。
const envTestAllowLoopback = "XD_TEST_ALLOW_LOOPBACK"

// loopbackAllowedForTest 判定 inTest（= testing.Testing()）语义下是否放开回环。
//
// 拆成"带参"是刻意的：只有这样才能在单测里直接证明
// `inTest=false`（生产语义）时**即使环境变量为 1 也不放行**——否则该分支在
// 测试进程内永远不可达，等于没有回归保护。
func loopbackAllowedForTest(inTest bool) bool {
	return inTest && os.Getenv(envTestAllowLoopback) == "1"
}

// isAllowedForTest 判定该原因是否被测试开关放行（只可能放行回环）。
func isAllowedForTest(reason string) bool {
	return reason == ReasonLoopback && loopbackAllowedForTest(testing.Testing())
}

// blockReason 判定一个 IP 是否落在禁连范围，返回原因（"" = 放行）。
//
// 覆盖（LEAD 明确要求的那一组 + IPv6 未指定）：
//
//	127.0.0.0/8、::1            回环
//	0.0.0.0、0.0.0.0/8、::     未指定（各栈上等价于「本机」）
//	10/8、172.16/12、192.168/16、fc00::/7   私网
//	169.254/16、fe80::/10      链路本地（含云元数据 169.254.169.254）
func blockReason(ip net.IP) (string, bool) {
	if ip == nil {
		return "", false
	}
	if v4 := ip.To4(); v4 != nil {
		var reason string
		switch {
		case v4[0] == 0:
			reason = ReasonUnspecified
		case v4[0] == 127:
			reason = ReasonLoopback
		case v4[0] == 10:
			reason = ReasonPrivate
		case v4[0] == 172 && v4[1]&0xf0 == 16:
			reason = ReasonPrivate
		case v4[0] == 192 && v4[1] == 168:
			reason = ReasonPrivate
		case v4[0] == 169 && v4[1] == 254:
			reason = ReasonLinkLocal
		}
		if reason == "" {
			return "", false
		}
		if isAllowedForTest(reason) {
			return "", false
		}
		return reason, true
	}
	v6 := ip.To16()
	if v6 == nil {
		return "", false
	}
	var reason string
	switch {
	case ip.IsUnspecified():
		reason = ReasonUnspecified
	case ip.Equal(net.IPv6loopback):
		reason = ReasonLoopback
	case ip.IsLinkLocalUnicast():
		reason = ReasonLinkLocal
	case v6[0]&0xfe == 0xfc: // fc00::/7（ULA）
		reason = ReasonPrivate
	}
	if reason == "" {
		return "", false
	}
	if isAllowedForTest(reason) {
		return "", false
	}
	return reason, true
}

// ---- 拨号层再判（DNS rebinding 防护）--------------------------------------

// SSRFBlock 是一次拨号层拦截的事实（日志用）。
type SSRFBlock struct {
	Host   string
	IP     net.IP
	Reason string
}

// LogLine 生成可 grep 的阻断日志行：
// `metalink-ssrf-block=host=<h> resolved=<ip> reason=<r>`。
func (b SSRFBlock) LogLine() string {
	return fmt.Sprintf("metalink-ssrf-block=host=%s resolved=%s reason=%s",
		b.Host, b.IP.String(), b.Reason)
}

// dialFunc 与 net.Dialer.DialContext 同签名（测试注入桩连接，不触外网）。
type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// resolveFunc 解析主机名（默认 net.DefaultResolver.LookupIPAddr）。
type resolveFunc func(ctx context.Context, host string) ([]net.IP, error)

// DialGuard 在拨号层对「解析结果」再判一次私网（防 DNS rebinding）。
//
// 与静态 CheckURL 的关系：静态判定管「地址字面量」，拨号守卫管「域名解析
// 结果」。两者都必须过，才算防住「TTL=0 域名先解公网、再解 127.0.0.1」。
type DialGuard struct {
	// Resolve 解析主机名；nil = 系统解析器（仅 IP 字面量路径的测试可不填）。
	Resolve resolveFunc
	// Logf 写阻断日志（调用方接到自己的日志器）；nil = 不记录。
	Logf func(line string)
	// Dial 真正建立连接；nil = 标准 *net.Dialer。
	Dial dialFunc
}

// skipKey 是「本请求走代理，拨号目标是代理本身」的 context 标记。
//
// 走代理时 DialContext 收到的是代理地址（可能是用户自建的内网/本机代理），
// 对它做私网拦截等于把用户的代理配置判死——代理本身是用户显式配置的可信
// 出口，真正的目标域名由代理侧解析，不在本守卫的判定范围内。
type skipKey struct{}

// DialContext 实现 http.Transport 的 DialContext 签名。
//
// 判定顺序：拆 host:port → 字面量 IP 直接判（含变形）→ 否则解析 → 逐个判 →
// 全部放行后**拨到已判定的那个 IP**（不给系统解析器第二次解析的机会）。
func (g *DialGuard) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if ctx != nil {
		if v, ok := ctx.Value(skipKey{}).(bool); ok && v {
			return g.dial(ctx, network, addr)
		}
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("metalink: 拨号地址非法 %q: %w", addr, err)
	}
	target := addr
	if ip, ok := parseHostIP(host); ok {
		if reason, isBlocked := blockReason(ip); isBlocked {
			g.log(SSRFBlock{Host: host, IP: ip, Reason: reason})
			return nil, fmt.Errorf("%w: 拨号目标 %s（reason=%s）", ErrURLPrivateIP, host, reason)
		}
		target = net.JoinHostPort(ip.String(), port)
	} else {
		ips, rerr := g.resolve(ctx, host)
		if rerr != nil {
			return nil, fmt.Errorf("metalink: 解析 %q 失败: %w", host, rerr)
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("metalink: 解析 %q 无结果", host)
		}
		picked := ""
		for _, ip := range ips {
			reason, isBlocked := blockReason(ip)
			if isBlocked {
				g.log(SSRFBlock{Host: host, IP: ip, Reason: reason})
				return nil, fmt.Errorf("%w: %s 解析到 %s（reason=%s）",
					ErrURLPrivateIP, host, ip, reason)
			}
			if picked == "" {
				picked = ip.String()
			}
		}
		target = net.JoinHostPort(picked, port)
	}
	return g.dial(ctx, network, target)
}

func (g *DialGuard) resolve(ctx context.Context, host string) ([]net.IP, error) {
	if g.Resolve != nil {
		return g.Resolve(ctx, host)
	}
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	out := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, a.IP)
	}
	return out, nil
}

func (g *DialGuard) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	if g.Dial != nil {
		return g.Dial(ctx, network, addr)
	}
	d := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	return d.DialContext(ctx, network, addr)
}

func (g *DialGuard) log(b SSRFBlock) {
	if g == nil || g.Logf == nil {
		return
	}
	g.Logf(b.LogLine())
}

// guardedTransport 在 RoundTrip 上认出「本次请求走代理」，并给拨号守卫发
// skipKey（见 skipKey 注释）。
type guardedTransport struct {
	base *http.Transport
}

func (gt *guardedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if gt.base.Proxy != nil && req != nil {
		if pu, err := gt.base.Proxy(req); err == nil && pu != nil {
			req = req.WithContext(context.WithValue(req.Context(), skipKey{}, true))
		}
	}
	return gt.base.RoundTrip(req)
}

// GuardClient 返回「拨号层再做一次私网判定」的客户端（SEC-20261213）。
//
//   - base 为 nil 时以零值 client 起步；base 的 Timeout/CheckRedirect/Jar 一并保留；
//   - base.Transport 是 *http.Transport（Go 指纹与空指纹的常态）→ Clone 后挂守卫
//     拨号，Proxy / TLSClientConfig / 连接池配置原样保留；
//   - base.Transport 为空或自定义 RoundTripper（uTLS 指纹 Router）→ 无法从外部
//     改写其拨号器，退回「新建受控 Transport」（ProxyFromEnvironment + 守卫拨号）：
//     清单/metaurl 取回是 KB 级纯 HTTP GET，拨号层私网判定优先于浏览器指纹
//     （这是取舍，不是遗漏；Go/空指纹用户不受影响）。
//
// 注意：本函数不改 base 本身（拷贝 client + Clone transport），调用方原 client
// 的连接池/配置零变化。
func GuardClient(base *http.Client, g *DialGuard) *http.Client {
	if g == nil {
		g = &DialGuard{}
	}
	if base == nil {
		base = &http.Client{}
	}
	c := *base
	var rt http.RoundTripper
	if t, ok := base.Transport.(*http.Transport); ok && t != nil {
		clone := t.Clone()
		clone.DialContext = g.DialContext
		// 显式置空：Clone 会连 DialTLSContext 一起复制，若原 Transport 自带
		// 拨号器就绕过守卫了。
		clone.DialTLSContext = nil
		rt = &guardedTransport{base: clone}
	} else {
		rt = &guardedTransport{base: &http.Transport{
			Proxy:             http.ProxyFromEnvironment,
			ForceAttemptHTTP2: true,
			DialContext:       g.DialContext,
		}}
	}
	c.Transport = rt
	return &c
}
