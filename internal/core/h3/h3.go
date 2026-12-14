// Package h3 给既有 HTTP 客户端叠加可选的 HTTP/3（QUIC）传输：按 Alt-Svc
// 自协商、按 host 记忆、传输失败自动回退 HTTP/1.1 或 HTTP/2。
//
// R-20261205-016（GD-13）。设计要点：
//
//   - 关闭时零行为差异：Wrap 直接返回调用方传入的 *http.Client（不做任何包装）。
//   - 探测不重复下载：unknown 状态的请求仍由 base 客户端完成并返回其响应体，
//     只从响应头读取 Alt-Svc，从下一次请求起才改走 h3。
//   - h3 失败即降级：失败的那次请求当次回退 base 重发，并把该 host 标记为
//     fallback（默认 10 分钟），到期后重新按 unknown 探测。
//   - TLS 指纹：h3 路径由 quic-go 使用 crypto/tls 完成 QUIC 握手，tlsfp 的
//     浏览器指纹（uTLS）在该路径不生效——见 README/交付报告「遗留风险」。
package h3

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/quic-go/quic-go/http3"
)

// 默认参数（Options 零值时补齐）。
const (
	defaultProbeTimeout = 3 * time.Second  // 单次 h3 尝试的握手+响应头时限
	defaultHostTTL      = 10 * time.Minute // 降级有效期
	defaultMaxHosts     = 64               // host 状态表上限
)

// Options 控制 h3 传输的启用与探测/回退参数。零值 = 关闭（零行为差异）。
type Options struct {
	Enabled bool
	// ProbeTimeout 是单次 h3 尝试的上限：覆盖 QUIC 握手 + 响应头。
	// 一旦响应头到达即解除该时限（不会截断响应体的流式下载）。
	ProbeTimeout time.Duration
	// HostTTL 是 h3 失败后该 host 保持 fallback 的时长；到期重回探测。
	HostTTL time.Duration
	// MaxHosts 是 host 状态表上限（超限先淘汰已到期条目，再淘汰最久未用）。
	MaxHosts int
}

func (o Options) withDefaults() Options {
	if o.ProbeTimeout <= 0 {
		o.ProbeTimeout = defaultProbeTimeout
	}
	if o.HostTTL <= 0 {
		o.HostTTL = defaultHostTTL
	}
	if o.MaxHosts <= 0 {
		o.MaxHosts = defaultMaxHosts
	}
	return o
}

// hostState 是单个 host 的传输记忆状态。
type hostState uint8

const (
	// stateUnknown：尚未探测，请求走 base 并在响应头里找 Alt-Svc。
	stateUnknown hostState = iota
	// stateH3：已确认 h3 端点，请求优先走 h3。
	stateH3
	// stateFallback：h3 失败，降级到 base，直到 until 到期。
	stateFallback
)

// hostEntry 是一个 host（scheme://host[:port]）的传输记忆。
type hostEntry struct {
	state    hostState
	endpoint string    // stateH3：Alt-Svc 宣告的 h3 端点 authority（host:port）
	until    time.Time // stateFallback：降级到期时刻
	seen     time.Time // 最近访问时刻（MaxHosts 淘汰用）
}

// transport 是 h3.Wrap 产出的 *http.Client 使用的 RoundTripper。
type transport struct {
	base         *http.Client
	probeTimeout time.Duration
	hostTTL      time.Duration
	maxHosts     int

	mu    sync.Mutex
	hosts map[string]*hostEntry

	// h3 传输层惰性创建：未启用或从未命中 h3 时不占任何 UDP/QUIC 资源。
	h3Once sync.Once
	h3     http.RoundTripper
}

// newH3Transport 是测试注入点：默认返回 quic-go 的 HTTP/3 传输实现。
var newH3Transport = func() http.RoundTripper { return &http3.Transport{} }

// Wrap 返回带 h3 能力的客户端。
//
//   - 未启用（或 base 为 nil 且取默认客户端）时原样返回 base：调用方拿到的
//     传输与引入本包之前逐字节一致（零行为差异）。
//   - 已启用时浅拷贝 base（保留 Timeout/Jar/CheckRedirect），只替换 Transport；
//     对已包装过的客户端重复调用不会二次包装（幂等）。
//
// 注意：h3 失败时本包装用 base.Do 重发请求，因此 base 的重定向/超时语义对
// 探测与降级路径保持一致。
func Wrap(base *http.Client, o Options) *http.Client {
	if base == nil {
		base = http.DefaultClient
	}
	if !o.Enabled {
		return base
	}
	if _, ok := base.Transport.(*transport); ok {
		return base // 幂等：避免重复包装导致自我递归
	}
	o = o.withDefaults()
	c := *base
	c.Transport = &transport{
		base:         base,
		probeTimeout: o.ProbeTimeout,
		hostTTL:      o.HostTTL,
		maxHosts:     o.MaxHosts,
		hosts:        map[string]*hostEntry{},
	}
	return &c
}

// RoundTrip 实现 http.RoundTripper：按 host 状态决定 h3 或 base。
func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	key, endpoint, st := t.route(req)
	switch st {
	case stateH3:
		resp, err := t.roundTripH3(req, endpoint)
		if err == nil {
			// REVIEW-FIX-20261211：4xx/5xx 都是服务端正常答复（非传输故障），
			// 直接透传并维持 h3；只有传输错误才降级回退。
			t.noteAltSvc(resp, req, key)
			return resp, nil
		}
		if resp != nil {
			drainAndClose(resp.Body)
		}
		t.degrade(key)
		// 请求体不可重放时不能拿半读的 Body 重发 base（会发出残体）。
		if req.Body != nil && req.Body != http.NoBody && req.GetBody == nil {
			return nil, fmt.Errorf("HTTP/3 传输失败且请求体不可重放: %w", err)
		}
		if req.GetBody != nil {
			if nb, gerr := req.GetBody(); gerr == nil {
				req.Body = nb
			}
		}
		return t.base.Do(req)
	case stateFallback:
		return t.base.Do(req)
	}

	// stateUnknown（首次或降级到期）：先走 base，只读 Alt-Svc 头，不重复下载。
	resp, err := t.base.Do(req)
	if err != nil {
		return nil, err
	}
	t.noteAltSvc(resp, req, key)
	return resp, nil
}

// route 读出该请求的 host 状态；到期/无效条目在此就地清理并降级为 unknown。
func (t *transport) route(req *http.Request) (key, endpoint string, st hostState) {
	if req.URL == nil || req.URL.Scheme != "https" {
		// 明文 http 不涉及 h3（Alt-Svc 只对 https origin 生效）。
		return "", "", stateFallback
	}
	key = hostKey(req.URL)
	now := time.Now()

	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.hosts[key]
	if e == nil {
		return key, "", stateUnknown
	}
	switch e.state {
	case stateH3:
		if e.endpoint != "" {
			e.seen = now
			return key, e.endpoint, stateH3
		}
		delete(t.hosts, key)
		return key, "", stateUnknown
	case stateFallback:
		if now.Before(e.until) {
			e.seen = now
			return key, "", stateFallback
		}
		// 降级到期 → 删除记忆，重回 unknown 重新探测。
		delete(t.hosts, key)
		return key, "", stateUnknown
	}
	return key, "", stateUnknown
}

// noteAltSvc 从响应头提取 Alt-Svc 并记录 h3 端点（仅 GET/HEAD，Range GET 也算）。
func (t *transport) noteAltSvc(resp *http.Response, req *http.Request, key string) {
	if resp == nil || key == "" || req.URL == nil || req.URL.Scheme != "https" {
		return
	}
	if !altSvcEligibleMethod(req.Method) {
		return
	}
	r := altSvcFromResponse(resp, req.URL)
	if r.Cleared {
		t.forget(key)
		return
	}
	if r.Endpoint == "" {
		return
	}
	// REVIEW-FIX-20261211（安全）：只接受与 origin 同主机的 Alt-Svc 端点。
	// 跨主机端点会让后续请求的 Cookie/Referer 等头发给第三方 host。
	if !sameHost(r.Endpoint, req.URL.Host) {
		return
	}
	t.advertise(key, r.Endpoint)
}

// advertise 记录 host 的 h3 端点（stateH3）。
func (t *transport) advertise(key, endpoint string) {
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.hosts == nil {
		t.hosts = map[string]*hostEntry{}
	}
	if e := t.hosts[key]; e != nil {
		if e.state != stateH3 || e.endpoint != endpoint {
			e.state, e.endpoint, e.until = stateH3, endpoint, time.Time{}
		}
		e.seen = now
		return
	}
	if len(t.hosts) >= t.maxHosts {
		t.evictLocked(now)
	}
	t.hosts[key] = &hostEntry{state: stateH3, endpoint: endpoint, seen: now}
}

// degrade 把 host 标记为 fallback（TTL 内不再尝试 h3）。
func (t *transport) degrade(key string) {
	if key == "" {
		return
	}
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.hosts[key]
	if e == nil {
		e = &hostEntry{}
		t.hosts[key] = e
	}
	e.state, e.endpoint, e.until, e.seen = stateFallback, "", now.Add(t.hostTTL), now
}

// forget 丢弃 host 记忆（Alt-Svc: clear）。
func (t *transport) forget(key string) {
	t.mu.Lock()
	delete(t.hosts, key)
	t.mu.Unlock()
}

// evictLocked 在状态表超限时腾位：先删已到期的 fallback，再删最久未访问的。
func (t *transport) evictLocked(now time.Time) {
	for k, e := range t.hosts {
		if e.state == stateFallback && !now.Before(e.until) {
			delete(t.hosts, k)
		}
	}
	for len(t.hosts) >= t.maxHosts {
		oldestKey := ""
		var oldest time.Time
		for k, e := range t.hosts {
			if oldestKey == "" || e.seen.Before(oldest) {
				oldestKey, oldest = k, e.seen
			}
		}
		if oldestKey == "" {
			return
		}
		delete(t.hosts, oldestKey)
	}
}

// roundTripH3 用 h3 传输层向 Alt-Svc 端点发送同一请求。
//
// 请求 URL 的 host 被改写成 h3 端点 authority（含端口），但 req.Host 保留
// origin host，保证 :authority 与证书校验对象仍是站点本身。
func (t *transport) roundTripH3(req *http.Request, endpoint string) (*http.Response, error) {
	ctx, cancel := context.WithCancel(req.Context())
	alt := req.Clone(ctx)
	u := *req.URL
	u.Host = endpoint
	alt.URL = &u
	if alt.Host == "" {
		alt.Host = req.URL.Host
	}

	// 时限只覆盖握手 + 响应头；响应头一到即解绑，避免截断大范围下载的响应体。
	timer := time.AfterFunc(t.probeTimeout, cancel)
	resp, err := t.h3RoundTripper().RoundTrip(alt)
	timedOut := !timer.Stop()
	if err != nil {
		cancel()
		if timedOut {
			return nil, timeoutError{endpoint: endpoint, err: err}
		}
		return nil, err
	}
	if timedOut {
		// 握手/响应头阶段已超时（与 Stop 竞争）：当次按失败处理。
		drainAndClose(resp.Body)
		cancel()
		return nil, timeoutError{endpoint: endpoint}
	}
	resp.Body = &cancelBody{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

func (t *transport) h3RoundTripper() http.RoundTripper {
	t.h3Once.Do(func() {
		rt := newH3Transport()
		t.mu.Lock()
		t.h3 = rt
		t.mu.Unlock()
	})
	t.mu.Lock()
	rt := t.h3
	t.mu.Unlock()
	return rt
}

// CloseIdleConnections 关闭 base 与 h3 两侧的空闲连接。
func (t *transport) CloseIdleConnections() {
	if closer, ok := t.base.Transport.(interface{ CloseIdleConnections() }); ok && t.base.Transport != nil {
		closer.CloseIdleConnections()
	}
	t.mu.Lock()
	rt := t.h3
	t.mu.Unlock()
	if closer, ok := rt.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}

// cancelBody 在响应体读尽或关闭时释放 h3 请求 ctx。
type cancelBody struct {
	io.ReadCloser
	once   sync.Once
	cancel func()
}

func (b *cancelBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		b.release()
	}
	return n, err
}

func (b *cancelBody) Close() error {
	err := b.ReadCloser.Close()
	b.release()
	return err
}

func (b *cancelBody) release() {
	b.once.Do(b.cancel)
}

// timeoutError 表示 h3 尝试在 ProbeTimeout 内未拿到响应头。
type timeoutError struct {
	endpoint string
	err      error
}

func (e timeoutError) Error() string {
	if e.err != nil {
		return "h3: probe timeout for " + e.endpoint + ": " + e.err.Error()
	}
	return "h3: probe timeout for " + e.endpoint
}

func (e timeoutError) Unwrap() error { return e.err }

// h3Unhealthy 判断 h3 响应是否说明传输不可用：仅 5xx（服务端/传输层异常）。
// 4xx 是服务端对请求的正常答复（h3 本身可用），不降级。
// sameHost 比较 Alt-Svc 端点与 origin 的主机名（忽略端口与大小写）。
func sameHost(endpoint, originHostPort string) bool {
	hostOf := func(hp string) string {
		hp = strings.TrimSpace(hp)
		if i := strings.LastIndex(hp, "@"); i >= 0 {
			hp = hp[i+1:]
		}
		if strings.HasPrefix(hp, "[") { // IPv6 字面量
			if j := strings.Index(hp, "]"); j >= 0 {
				return strings.ToLower(hp[:j+1])
			}
		}
		if j := strings.LastIndex(hp, ":"); j >= 0 {
			hp = hp[:j]
		}
		return strings.ToLower(hp)
	}
	return hostOf(endpoint) != "" && hostOf(endpoint) == hostOf(originHostPort)
}

// altSvcEligibleMethod 只有幂等的 GET/HEAD 才用来探测 Alt-Svc（Range GET 亦为 GET）。
func altSvcEligibleMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead
}

// hostKey 生成 host 状态键（scheme + host:port，host 部分小写）。
func hostKey(u *url.URL) string {
	host := u.Host
	if i := strings.LastIndex(host, "@"); i >= 0 { // 去掉 userinfo（不应出现，防御）
		host = host[i+1:]
	}
	return u.Scheme + "://" + strings.ToLower(host)
}

// drainAndClose 读掉少量响应体后关闭，便于连接复用且不泄漏。
func drainAndClose(body io.ReadCloser) {
	if body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 4<<10))
	_ = body.Close()
}
