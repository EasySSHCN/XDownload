package tlsfp

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/url"
	"sync"

	utls "github.com/refraction-networking/utls"
	"github.com/xdownload/xdownload/internal/config"
	"golang.org/x/net/http2"
	"golang.org/x/net/idna"
)

// errProtoChanged 表示目标主机本次 ALPN 协商结果与其"已记忆协议"不一致
// （服务端换了配置）。Router 据此清空记忆并按首连流程重新探测。
var errProtoChanged = errors.New("tlsfp: 服务端 ALPN 协商结果已变化")

// defaultALPN 为现代浏览器统一携带的 ALPN 列表；由服务端决定协商结果。
var defaultALPN = []string{"h2", "http/1.1"}

// taskKey / task 是"任务"标识：random 指纹按任务抽签，同任务内所有连接
// （探测 + 最多 32 条分段连接）共用同一指纹与连接池。
type taskKey struct{}

type task struct {
	ctx context.Context // 任务级 ctx，Done 时回收该任务的连接池
}

// WithTask 把 ctx 标记为一个独立"下载任务"，random 指纹按此粒度抽签；
// 固定指纹模式忽略该标记。任务级连接池在 ctx 结束（Done）时回收，因此
// 调用方应传入"任务结束即取消"的 ctx（如 segmenter.Download 的内部派生 ctx）。
//
//   - ctx 已带任务标记（上游已标记）→ 原样返回，沿用同一身份；
//   - ctx 不可取消（Done()==nil，如 context.Background）→ 不标记：这类 ctx
//     永不结束，无法回收任务级连接池，请求退回共享连接池（仍不是每连接随机）。
func WithTask(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	if _, ok := ctx.Value(taskKey{}).(*task); ok {
		return ctx
	}
	if ctx.Done() == nil {
		return ctx
	}
	return context.WithValue(ctx, taskKey{}, &task{ctx: ctx})
}

// proxyKey：一次请求内解析好的代理，随 ctx 下传给拨号器（拨号器只拿到
// host:port，无法还原 NO_PROXY 等按 URL 匹配的语义，故在路由层解析一次）。
type proxyKey struct{}

type proxyVal struct {
	u *url.URL
}

// handoffKey：首连探测建好的连接，交给对应传输层的拨号器"取用"。
type handoffKey struct{}

// proto 是已确认（记忆）的目标协议。
type proto uint8

const (
	protoUnknown proto = iota
	protoH1
	protoH2
)

// Router 是浏览器指纹模式的传输层：按 ALPN 协商结果把连接路由到
// HTTP/1.1（*http.Transport）或 HTTP/2（*http2.Transport）连接池。
// 两个传输层共享同一套 uTLS 拨号器，保证每条连接的 ClientHello 一致。
type Router struct {
	verifyTLS bool
	proxy     func(*http.Request) (*url.URL, error)
	dialTCP   func(ctx context.Context, network, addr string) (net.Conn, error)
	alpn      []string

	fixed     bool               // 固定指纹：所有请求共享同一连接池对
	helloID   utls.ClientHelloID // fixed 模式使用的指纹
	shared    *pair
	taskPairs map[*task]*pair // random 模式：任务 → 连接池对
	mu        sync.Mutex
}

func newRouter(cfg config.NetCfg, name string, opt Options) *Router {
	r := &Router{
		verifyTLS: cfg.VerifyTLS,
		proxy:     opt.Proxy,
		dialTCP:   opt.TCPDialContext,
		alpn:      opt.ALPN,
	}
	if r.proxy == nil {
		r.proxy = http.ProxyFromEnvironment
	}
	if len(r.alpn) == 0 {
		r.alpn = defaultALPN
	}
	if name == Random {
		r.taskPairs = map[*task]*pair{}
		r.shared = r.newPair(randomClientHelloID()) // 无任务标记的请求使用
	} else {
		r.fixed = true
		r.helloID, _ = ClientHelloIDFor(name)
		r.shared = r.newPair(r.helloID)
	}
	return r
}

// RoundTrip 实现 http.RoundTripper。
func (r *Router) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" {
		// 明文 http 不涉及 TLS 指纹：沿用原生 HTTP/1.1 传输（含环境代理），与 go 模式一致。
		return r.shared.h1.RoundTrip(req)
	}
	return r.pairFor(req).roundTrip(req)
}

// CloseIdleConnections 关闭全部（共享 + 各任务）连接池的空闲连接。
// http.Client.CloseIdleConnections 会透传到此。
func (r *Router) CloseIdleConnections() {
	r.mu.Lock()
	pairs := make([]*pair, 0, len(r.taskPairs)+1)
	pairs = append(pairs, r.shared)
	for _, p := range r.taskPairs {
		pairs = append(pairs, p)
	}
	r.mu.Unlock()
	for _, p := range pairs {
		p.h1.CloseIdleConnections()
		p.h2.CloseIdleConnections()
	}
}

// pairFor 返回该请求应使用的连接池对：固定指纹 → 共享；random → 按任务。
func (r *Router) pairFor(req *http.Request) *pair {
	if r.fixed {
		return r.shared
	}
	t, _ := req.Context().Value(taskKey{}).(*task)
	if t == nil {
		return r.shared
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.taskPairs[t]
	if p == nil {
		p = r.newPair(randomClientHelloID())
		r.taskPairs[t] = p
		go r.reap(t, p)
	}
	return p
}

// reap 在任务 ctx 结束后回收该任务的连接池（空闲连接关闭，表项删除）。
func (r *Router) reap(t *task, p *pair) {
	<-t.ctx.Done()
	r.mu.Lock()
	if r.taskPairs[t] == p {
		delete(r.taskPairs, t)
	}
	r.mu.Unlock()
	p.h1.CloseIdleConnections()
	p.h2.CloseIdleConnections()
}

// pair 是一套"HTTP/1.1 + HTTP/2"连接池，绑定单一 ClientHelloID。
type pair struct {
	r  *Router
	id utls.ClientHelloID

	h1 *http.Transport
	h2 *http2.Transport

	mu      sync.Mutex
	proto   map[string]proto    // authority(host:port) → 已记忆协议
	dialing map[string]*contact // authority → 首连探测（进行中）
}

// contact 是一次进行中的首连探测；并发请求等待其结果，避免重复握手。
type contact struct {
	done chan struct{}
}

func (r *Router) newPair(id utls.ClientHelloID) *pair {
	p := &pair{
		r:       r,
		id:      id,
		proto:   map[string]proto{},
		dialing: map[string]*contact{},
	}
	p.h1 = &http.Transport{
		Proxy: func(req *http.Request) (*url.URL, error) {
			if req.URL != nil && req.URL.Scheme == "https" {
				// TLS 连接的代理（CONNECT / SOCKS5）由 dialUTLS 自行处理：
				// net/http 在设置 DialTLSContext 时会把"代理地址"而非目标
				// 地址交给拨号器并跳过 CONNECT，二者无法共存。
				return nil, nil
			}
			return r.proxy(req) // 明文 http：保持原生代理语义
		},
		DialTLSContext: p.dialH1,
		// 禁用 net/http 自带的 HTTP/2 升级：*utls.UConn 不是 *tls.Conn，
		// net/http 不会为它派发 TLSNextProto，HTTP/2 由 p.h2 承接。
		TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{},
	}
	if r.dialTCP != nil {
		p.h1.DialContext = r.dialTCP
	}
	p.h2 = &http2.Transport{
		DialTLSContext: p.dialH2,
	}
	return p
}

// dial 建立 TCP 连接。未注入自定义拨号器时使用标准库零值拨号器
// （无超时，与原生 http.Transport 的 zeroDialer 完全一致）。
func (r *Router) dial(ctx context.Context, addr string) (net.Conn, error) {
	if r.dialTCP != nil {
		return r.dialTCP(ctx, "tcp", addr)
	}
	var d net.Dialer
	return d.DialContext(ctx, "tcp", addr)
}

// forwardDialer 把带 ctx 的拨号器适配成 x/net/proxy 需要的 proxy.Dialer；
// 同时实现 ContextDialer，使 SOCKS5 握手阶段的 TCP 连接仍受请求 ctx 取消控制。
type forwardDialer struct {
	dial func(ctx context.Context, addr string) (net.Conn, error)
}

func (f forwardDialer) Dial(network, addr string) (net.Conn, error) {
	return f.dial(context.Background(), addr)
}

func (f forwardDialer) DialContext(ctx context.Context, _, addr string) (net.Conn, error) {
	return f.dial(ctx, addr)
}

// dialH1 为 HTTP/1.1 传输层建立 uTLS 连接。
func (p *pair) dialH1(ctx context.Context, _, addr string) (net.Conn, error) {
	if c := takeHandoff(ctx); c != nil {
		return c, nil
	}
	uconn, err := p.dialUTLS(ctx, addr)
	if err != nil {
		return nil, err
	}
	if uconn.ConnectionState().NegotiatedProtocol == "h2" {
		// 记忆为 HTTP/1.1 的主机现已协商 h2：放弃本连接，触发重新探测。
		uconn.Close()
		return nil, errProtoChanged
	}
	return uconn, nil
}

// dialH2 为 HTTP/2 传输层建立 uTLS 连接。
func (p *pair) dialH2(ctx context.Context, _, addr string, _ *tls.Config) (net.Conn, error) {
	if c := takeHandoff(ctx); c != nil {
		return c, nil
	}
	uconn, err := p.dialUTLS(ctx, addr)
	if err != nil {
		return nil, err
	}
	if uconn.ConnectionState().NegotiatedProtocol != "h2" {
		uconn.Close()
		return nil, errProtoChanged
	}
	return uconn, nil
}

// roundTrip 把一个 https 请求路由到正确的协议传输层。
func (p *pair) roundTrip(req *http.Request) (*http.Response, error) {
	addr := authorityAddr(req.URL)
	ctx := req.Context()
	if _, ok := ctx.Value(proxyKey{}).(proxyVal); !ok {
		pu, err := p.r.proxy(req)
		if err != nil {
			return nil, err
		}
		ctx = context.WithValue(ctx, proxyKey{}, proxyVal{u: pu})
		req = req.WithContext(ctx)
	}
	for retry := 0; ; retry++ {
		switch p.protoOf(addr) {
		case protoH1:
			resp, err := p.h1.RoundTrip(req)
			if errors.Is(err, errProtoChanged) && retry < 3 {
				p.forget(addr)
				continue
			}
			return resp, err
		case protoH2:
			resp, err := p.h2.RoundTrip(req)
			if errors.Is(err, errProtoChanged) && retry < 3 {
				p.forget(addr)
				continue
			}
			return resp, err
		}
		// 未知协议 → 首连探测：本请求负责握手，其余并发请求等待结论。
		c, mine := p.beginContact(addr)
		if !mine {
			select {
			case <-c.done:
				continue // 按最新记忆路由；若探测失败（仍未知）则由本请求接管探测
			case <-ctx.Done():
				return nil, context.Cause(ctx)
			}
		}
		uconn, err := p.dialUTLS(ctx, addr)
		if err != nil {
			p.endContact(addr, c)
			return nil, err
		}
		pr := protoH1
		if uconn.ConnectionState().NegotiatedProtocol == "h2" {
			pr = protoH2
		}
		p.setProto(addr, pr)
		p.endContact(addr, c)
		return p.handoff(req, uconn, pr)
	}
}

// handoff 把首连探测建好的连接交给对应传输层的拨号器取用。
func (p *pair) handoff(req *http.Request, uconn *utls.UConn, pr proto) (*http.Response, error) {
	h := &handoffConn{Conn: uconn}
	req = req.WithContext(context.WithValue(req.Context(), handoffKey{}, h))
	var (
		resp *http.Response
		err  error
	)
	if pr == protoH2 {
		resp, err = p.h2.RoundTrip(req)
	} else {
		resp, err = p.h1.RoundTrip(req)
	}
	// 未被拨号器取用（如 h2 连接池发现同址拨号已在进行、复用了别的连接）→ 关闭防泄漏。
	h.release()
	return resp, err
}

func (p *pair) protoOf(addr string) proto {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.proto[addr]
}

func (p *pair) setProto(addr string, pr proto) {
	p.mu.Lock()
	p.proto[addr] = pr
	p.mu.Unlock()
}

func (p *pair) forget(addr string) {
	p.mu.Lock()
	delete(p.proto, addr)
	p.mu.Unlock()
}

// beginContact 登记一次首连探测；mine=false 表示已有探测在进行，应等待 c.done。
func (p *pair) beginContact(addr string) (c *contact, mine bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if c := p.dialing[addr]; c != nil {
		return c, false
	}
	c = &contact{done: make(chan struct{})}
	p.dialing[addr] = c
	return c, true
}

func (p *pair) endContact(addr string, c *contact) {
	p.mu.Lock()
	if p.dialing[addr] == c {
		delete(p.dialing, addr)
	}
	p.mu.Unlock()
	close(c.done)
}

// authorityAddr 与 net/http 的 canonicalAddr 同构（IDNA + 默认端口 + IPv6 方括号），
// 保证拨号器收到的 addr 与缓存键一致。
func authorityAddr(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = "443"
	}
	host := u.Hostname()
	if !isASCII(host) {
		if h, err := idna.Lookup.ToASCII(host); err == nil {
			host = h
		}
	}
	return net.JoinHostPort(host, port)
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8RuneSelf {
			return false
		}
	}
	return true
}

const utf8RuneSelf = 0x80

// handoffConn 包装首连探测建好的连接，保证它最多被取用一次；
// 未被取用则由 release() 关闭。
type handoffConn struct {
	net.Conn
	mu       sync.Mutex
	released bool
}

// take 取出连接；已释放 / 已取用返回 nil。
func (h *handoffConn) take() net.Conn {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.released {
		return nil
	}
	h.released = true
	return h.Conn
}

// release 在请求结束后关闭未被取用的连接。
func (h *handoffConn) release() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.released {
		h.released = true
		h.Conn.Close()
	}
}

func takeHandoff(ctx context.Context) net.Conn {
	h, _ := ctx.Value(handoffKey{}).(*handoffConn)
	if h == nil {
		return nil
	}
	return h.take()
}
