package tlsfp

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	utls "github.com/refraction-networking/utls"
	"golang.org/x/net/proxy"
)

// dialUTLS 建立 TCP 连接（直连或经代理），并用本连接池对的浏览器指纹完成
// uTLS 握手。返回的 *utls.UConn 已完成握手，可直接交给 HTTP 传输层。
func (p *pair) dialUTLS(ctx context.Context, addr string) (*utls.UConn, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = strings.Trim(addr, "[]")
	}
	conn, err := p.r.connect(ctx, addr)
	if err != nil {
		return nil, err
	}
	cfg := &utls.Config{ServerName: host} // IP 字面量不发送 SNI，仅用于证书校验（与 crypto/tls 一致）
	if !p.r.verifyTLS {
		cfg.InsecureSkipVerify = true //nolint:gosec // task-level opt-out（net.verify_tls=false）
	}
	uconn := utls.UClient(conn, cfg, p.id)
	if err := uconn.BuildHandshakeState(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("tlsfp: 构建浏览器 ClientHello 失败: %w", err)
	}
	if err := setALPN(uconn, p.r.alpn); err != nil {
		conn.Close()
		return nil, fmt.Errorf("tlsfp: 设置 ALPN 失败: %w", err)
	}
	if err := uconn.HandshakeContext(ctx); err != nil {
		conn.Close()
		return nil, err
	}
	return uconn, nil
}

// setALPN 把 ClientHello 的 ALPN 列表固定为 alpn 并重新封存。
// 各浏览器预置的 ALPN 本就是 ["h2","http/1.1"]，此处统一改写是为了
// 防御未来预置列表变化（如加入 h3）导致协商出传输层无法处理的协议。
// 采用"替换扩展对象"而非改写字段，避免与共享同一 ClientHelloSpec 的连接产生数据竞争。
func setALPN(uconn *utls.UConn, alpn []string) error {
	found := false
	for i, ext := range uconn.Extensions {
		if _, ok := ext.(*utls.ALPNExtension); ok {
			uconn.Extensions[i] = &utls.ALPNExtension{AlpnProtocols: alpn}
			found = true
		}
	}
	if !found {
		uconn.Extensions = append(uconn.Extensions, &utls.ALPNExtension{AlpnProtocols: alpn})
	}
	if err := uconn.ApplyConfig(); err != nil {
		return err
	}
	return uconn.MarshalClientHello()
}

// connect 建立 TCP 连接。代理语义与原生 http.Transport{Proxy: ProxyFromEnvironment}
// 一致：优先使用路由层随 ctx 下传的解析结果（保留 NO_PROXY 按 URL 匹配的语义）；
// 没有下传结果时按 addr 合成 https URL 解析一次。
func (r *Router) connect(ctx context.Context, addr string) (net.Conn, error) {
	pv, ok := ctx.Value(proxyKey{}).(proxyVal)
	if !ok {
		u := &url.URL{Scheme: "https", Host: addr}
		pu, err := r.proxy(&http.Request{URL: u})
		if err != nil {
			return nil, err
		}
		pv = proxyVal{u: pu}
	}
	if pv.u == nil {
		return r.dial(ctx, addr)
	}
	switch strings.ToLower(pv.u.Scheme) {
	case "socks5", "socks5h":
		d, err := proxy.FromURL(pv.u, forwardDialer{dial: r.dial})
		if err != nil {
			return nil, err
		}
		cd, ok := d.(proxy.ContextDialer)
		if !ok {
			return nil, fmt.Errorf("tlsfp: SOCKS 拨号器不支持 ctx 取消: %T", d)
		}
		return cd.DialContext(ctx, "tcp", addr)
	case "http", "https":
		return r.connectHTTPProxy(ctx, pv.u, addr)
	default:
		return nil, fmt.Errorf("tlsfp: 不支持的代理协议 %q", pv.u.Scheme)
	}
}

// connectHTTPProxy 经 HTTP(S) 代理建立 CONNECT 隧道（隧道内再由 dialUTLS 握手）。
func (r *Router) connectHTTPProxy(ctx context.Context, proxyURL *url.URL, addr string) (net.Conn, error) {
	if ctx.Done() == nil {
		// 与 net/http 一致：不可取消的 ctx 给 CONNECT 阶段一个宽上限，防止永久阻塞。
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Minute)
		defer cancel()
	}
	https := strings.EqualFold(proxyURL.Scheme, "https")
	pconn, err := r.dial(ctx, proxyAddr(proxyURL, https))
	if err != nil {
		// 与 net/http 同型的错误（go issue 16997），便于上层按代理错误识别。
		return nil, &net.OpError{Op: "proxyconnect", Net: "tcp", Err: err}
	}
	if https {
		paddr := proxyAddr(proxyURL, https)
		host, _, _ := net.SplitHostPort(paddr)
		// 代理层 TLS 与原生 Transport 一样受 verify_tls 控制（原生实现复用 TLSClientConfig）。
		tc := tls.Client(pconn, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, InsecureSkipVerify: !r.verifyTLS}) //nolint:gosec // task-level opt-out
		if err := tc.HandshakeContext(ctx); err != nil {
			pconn.Close()
			return nil, &net.OpError{Op: "proxyconnect", Net: "tcp", Err: err}
		}
		pconn = tc
	}
	connectReq := &http.Request{
		Method: http.MethodConnect,
		URL:    &url.URL{Opaque: addr},
		Host:   addr,
		Header: make(http.Header),
	}
	if u := proxyURL.User; u != nil {
		pass, _ := u.Password()
		connectReq.Header.Set("Proxy-Authorization",
			"Basic "+base64.StdEncoding.EncodeToString([]byte(u.Username()+":"+pass)))
	}
	if err := connectReq.Write(pconn); err != nil {
		pconn.Close()
		return nil, &net.OpError{Op: "proxyconnect", Net: "tcp", Err: err}
	}
	// 隧道建立后服务端不会先发言，缓冲区可安全丢弃（与 net/http 相同处理）。
	br := bufio.NewReader(pconn)
	resp, err := http.ReadResponse(br, connectReq)
	if err != nil {
		pconn.Close()
		return nil, &net.OpError{Op: "proxyconnect", Net: "tcp", Err: err}
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		pconn.Close()
		return nil, &net.OpError{Op: "proxyconnect", Net: "tcp",
			Err: errors.New("代理拒绝 CONNECT " + addr + ": " + resp.Status + " " + strings.TrimSpace(string(body)))}
	}
	return pconn, nil
}

// proxyAddr 返回代理的 host:port（缺省端口：https=443，http=80）。
func proxyAddr(u *url.URL, https bool) string {
	port := u.Port()
	if port == "" {
		if https {
			port = "443"
		} else {
			port = "80"
		}
	}
	return net.JoinHostPort(u.Hostname(), port)
}
