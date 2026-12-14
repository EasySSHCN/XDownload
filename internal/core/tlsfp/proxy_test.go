package tlsfp

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xdownload/xdownload/internal/config"
)

// ---------------------------------------------------------------------------
// 代理语义：与原生 http.Transport{Proxy: ProxyFromEnvironment} 行为一致
// （HTTP CONNECT 隧道 / SOCKS5 / 直连），且 uTLS 握手发生在隧道之内。
// ---------------------------------------------------------------------------

// connectProxy 是最小 HTTP CONNECT 代理，记录每个 CONNECT 目标与认证头。
type connectProxy struct {
	t        *testing.T
	ln       net.Listener
	mu       sync.Mutex
	targets  []string
	authSeen []string
	conns    int32
	reject   int32 // 非 0：对该状态码的 CONNECT 一律拒绝
}

func startConnectProxy(t *testing.T) (*connectProxy, *url.URL) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &connectProxy{t: t, ln: ln}
	go p.serve()
	t.Cleanup(func() { ln.Close() })
	return p, &url.URL{Scheme: "http", Host: ln.Addr().String()}
}

func (p *connectProxy) serve() {
	for {
		c, err := p.ln.Accept()
		if err != nil {
			return
		}
		atomic.AddInt32(&p.conns, 1)
		go p.handle(c)
	}
}

func (p *connectProxy) handle(c net.Conn) {
	defer c.Close()
	br := bufio.NewReader(c)
	req, err := http.ReadRequest(br)
	if err != nil || req.Method != http.MethodConnect {
		io.WriteString(c, "HTTP/1.1 400 Bad Request\r\n\r\n")
		return
	}
	p.mu.Lock()
	p.targets = append(p.targets, req.Host)
	p.authSeen = append(p.authSeen, req.Header.Get("Proxy-Authorization"))
	p.mu.Unlock()
	if code := atomic.LoadInt32(&p.reject); code != 0 {
		fmt.Fprintf(c, "HTTP/1.1 %d Rejected\r\nContent-Length: 6\r\n\r\ndenied", code)
		return
	}
	up, err := net.DialTimeout("tcp", req.Host, 5*time.Second)
	if err != nil {
		io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
		return
	}
	defer up.Close()
	io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\n")
	go func() { io.Copy(up, br); up.Close() }()
	io.Copy(c, up)
}

func (p *connectProxy) stats() (targets, auth []string, conns int32) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.targets...), append([]string(nil), p.authSeen...), atomic.LoadInt32(&p.conns)
}

// socks5Proxy 是最小无认证 SOCKS5 代理（仅 CONNECT）。
type socks5Proxy struct {
	ln    net.Listener
	conns int32
}

func startSocks5Proxy(t *testing.T) (*socks5Proxy, *url.URL) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &socks5Proxy{ln: ln}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			atomic.AddInt32(&p.conns, 1)
			go p.handle(c)
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return p, &url.URL{Scheme: "socks5", Host: ln.Addr().String()}
}

func (p *socks5Proxy) handle(c net.Conn) {
	defer c.Close()
	br := bufio.NewReader(c)
	ver, _ := br.ReadByte()
	if ver != 5 {
		return
	}
	n, _ := br.ReadByte()
	io.ReadFull(br, make([]byte, n))
	c.Write([]byte{5, 0}) // no-auth
	hdr := make([]byte, 4)
	if _, err := io.ReadFull(br, hdr); err != nil || hdr[1] != 1 {
		return
	}
	var host string
	switch hdr[3] {
	case 1:
		b := make([]byte, 4)
		io.ReadFull(br, b)
		host = net.IP(b).String()
	case 3:
		l, _ := br.ReadByte()
		b := make([]byte, l)
		io.ReadFull(br, b)
		host = string(b)
	case 4:
		b := make([]byte, 16)
		io.ReadFull(br, b)
		host = net.IP(b).String()
	}
	pb := make([]byte, 2)
	io.ReadFull(br, pb)
	up, err := net.DialTimeout("tcp", net.JoinHostPort(host, fmt.Sprint(binary.BigEndian.Uint16(pb))), 5*time.Second)
	if err != nil {
		c.Write([]byte{5, 1, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer up.Close()
	c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}) // success
	go func() { io.Copy(up, br); up.Close() }()
	io.Copy(c, up)
}

// TestProxyConnectTunnel：HTTP 代理经 CONNECT 隧道完成 uTLS 握手与请求；
// 原生 go 栈经同一代理行为一致。
func TestProxyConnectTunnel(t *testing.T) {
	cs := newCaptureServer(t, false, okHandler("via-proxy"))
	proxy, proxyURL := startConnectProxy(t)
	backendHost := strings.TrimPrefix(cs.URL, "https://")

	for _, fp := range []string{Chrome, Firefox, Random, Go} {
		rt, err := Build(config.NetCfg{VerifyTLS: false, TLSFingerprint: fp}, Options{Proxy: http.ProxyURL(proxyURL)})
		if err != nil {
			t.Fatal(err)
		}
		c := &http.Client{Transport: rt}
		resp := get(t, c, cs.URL)
		if body := drain(resp); body != "via-proxy" {
			t.Errorf("%s: body %q", fp, body)
		}
		targets, _, _ := proxy.stats()
		if len(targets) == 0 || targets[len(targets)-1] != backendHost {
			t.Errorf("%s: 代理未收到指向 %s 的 CONNECT: %v", fp, backendHost, targets)
		}
		if fp != Go && !browserMarker(cs.lastHello(t)) {
			t.Errorf("%s: 隧道内握手不是浏览器指纹: %s", fp, cs.lastHello(t))
		}
		if _, isNative := rt.(*http.Transport); (fp == Go) != isNative {
			t.Errorf("%s: 传输层类型错误 %T", fp, rt)
		}
	}
}

// TestProxyAuthHeader：带 userinfo 的代理 URL 在 CONNECT 上携带 Basic 认证。
func TestProxyAuthHeader(t *testing.T) {
	cs := newCaptureServer(t, false, okHandler("auth"))
	proxy, proxyURL := startConnectProxy(t)
	proxyURL.User = url.UserPassword("u5er", "p:ss")
	rt, err := Build(config.NetCfg{VerifyTLS: false, TLSFingerprint: Chrome}, Options{Proxy: http.ProxyURL(proxyURL)})
	if err != nil {
		t.Fatal(err)
	}
	resp := get(t, &http.Client{Transport: rt}, cs.URL)
	drain(resp)
	_, auth, _ := proxy.stats()
	if len(auth) == 0 || !strings.HasPrefix(auth[len(auth)-1], "Basic ") {
		t.Errorf("CONNECT 缺少 Proxy-Authorization: %v", auth)
	}
}

// TestProxyRejected：代理拒绝 CONNECT 时请求失败，错误可按代理错误识别。
func TestProxyRejected(t *testing.T) {
	cs := newCaptureServer(t, false, okHandler("x"))
	proxy, proxyURL := startConnectProxy(t)
	atomic.StoreInt32(&proxy.reject, http.StatusProxyAuthRequired) // 407
	rt, _ := Build(config.NetCfg{VerifyTLS: false, TLSFingerprint: Chrome}, Options{Proxy: http.ProxyURL(proxyURL)})
	_, err := (&http.Client{Transport: rt}).Get(cs.URL)
	if err == nil {
		t.Fatal("代理 407 时请求应失败")
	}
	var opErr *net.OpError
	if !errors.As(err, &opErr) || opErr.Op != "proxyconnect" {
		t.Errorf("期望 proxyconnect OpError，得到 %T: %v", err, err)
	}
}

// TestProxyBypassDirect：Proxy 解析为 nil（NO_PROXY 命中等）→ 直连，代理零接触。
func TestProxyBypassDirect(t *testing.T) {
	cs := newCaptureServer(t, false, okHandler("direct"))
	proxy, proxyURL := startConnectProxy(t)
	calls := 0
	rt, _ := Build(config.NetCfg{VerifyTLS: false, TLSFingerprint: Chrome}, Options{Proxy: func(*http.Request) (*url.URL, error) {
		calls++
		return nil, nil
	}})
	resp := get(t, &http.Client{Transport: rt}, cs.URL)
	drain(resp)
	if _, _, conns := proxy.stats(); conns != 0 {
		t.Errorf("代理被绕过时不应有连接，实际 %d", conns)
	}
	if calls != 1 {
		t.Errorf("每次请求应只解析一次代理，实际 %d", calls)
	}
	_ = proxyURL
}

// TestSocks5ProxyTunnel：SOCKS5 代理经 x/net/proxy 建立隧道，握手与请求正常。
func TestSocks5ProxyTunnel(t *testing.T) {
	cs := newCaptureServer(t, false, okHandler("socks"))
	proxy, proxyURL := startSocks5Proxy(t)
	rt, err := Build(config.NetCfg{VerifyTLS: false, TLSFingerprint: Safari}, Options{Proxy: http.ProxyURL(proxyURL)})
	if err != nil {
		t.Fatal(err)
	}
	resp := get(t, &http.Client{Transport: rt}, cs.URL)
	if body := drain(resp); body != "socks" {
		t.Errorf("body %q", body)
	}
	if n := atomic.LoadInt32(&proxy.conns); n != 1 {
		t.Errorf("SOCKS5 代理应收到 1 个连接，实际 %d", n)
	}
	if !browserMarker(cs.lastHello(t)) {
		t.Errorf("隧道内握手不是浏览器指纹: %s", cs.lastHello(t))
	}
}

// TestClientCompatUsesConfigProxy（REVIEW-FIX-20261211）：设置页 net.proxy 必须
// 真正进入传输层——此前 Build 只认 Options.Proxy，cfg.Proxy 被忽略，填了等于直连。
func TestClientCompatUsesConfigProxy(t *testing.T) {
	cs := newCaptureServer(t, false, okHandler("cfg-proxy"))
	proxy, proxyURL := startConnectProxy(t)
	c := NewClientCompat(config.NetCfg{VerifyTLS: false, TLSFingerprint: Go, Proxy: proxyURL.String()})
	resp := get(t, c, cs.URL)
	if body := drain(resp); body != "cfg-proxy" {
		t.Fatalf("body %q", body)
	}
	targets, _, _ := proxy.stats()
	backendHost := strings.TrimPrefix(cs.URL, "https://")
	if len(targets) == 0 || targets[len(targets)-1] != backendHost {
		t.Fatalf("配置代理未生效，CONNECT 目标=%v", targets)
	}
}

// TestProxyFuncParsing：代理串归一化（socks5h→socks5、非法/空串退回环境默认）。
func TestProxyFuncParsing(t *testing.T) {
	if proxyFunc("") != nil || proxyFunc("not a url") != nil || proxyFunc("ftp://x:1") != nil {
		t.Fatal("空/非法/不支持 scheme 应返回 nil（退回 ProxyFromEnvironment）")
	}
	if u, _ := proxyFunc("socks5h://127.0.0.1:1080")(nil); u == nil || u.Scheme != "socks5" {
		t.Fatalf("socks5h 应归一为 socks5，got %v", u)
	}
	if u, _ := proxyFunc("http://127.0.0.1:7890")(nil); u == nil || u.Host != "127.0.0.1:7890" {
		t.Fatalf("http 代理解析错误，got %v", u)
	}
}
