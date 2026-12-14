package tlsfp

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	utls "github.com/refraction-networking/utls"
	"github.com/xdownload/xdownload/internal/config"
)

// ---------------------------------------------------------------------------
// 验收 ①：指纹映射完整性（7 个键全覆盖）
// ---------------------------------------------------------------------------

func TestFingerprintNamesAndMapping(t *testing.T) {
	want := []string{"go", "chrome", "firefox", "safari", "edge", "ios", "random"}
	if got := Names(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Names() = %v, want %v", got, want)
	}
	for _, n := range Names() {
		got, ok := Normalize("  " + strings.ToUpper(n) + " ")
		if !ok || got != n {
			t.Errorf("Normalize(%q) = %q,%v", n, got, ok)
		}
	}
	if got, ok := Normalize(""); !ok || got != Go {
		t.Errorf("空串应视为默认 go，得到 %q,%v", got, ok)
	}
	if _, ok := Normalize("chrom"); ok {
		t.Error("非法键名不应通过校验")
	}

	// 浏览器键全部映射到可构建的 uTLS ClientHelloID。
	browserClients := map[string]string{
		Chrome: "Chrome", Firefox: "Firefox", Safari: "Safari", Edge: "Chrome", IOS: "iOS",
	}
	for name, client := range browserClients {
		id, ok := ClientHelloIDFor(name)
		if !ok {
			t.Fatalf("%s 未映射", name)
		}
		if id.Client != client {
			t.Errorf("%s → Client=%q，期望 %q", name, id.Client, client)
		}
		if _, err := utls.UTLSIdToSpec(id); err != nil {
			t.Errorf("%s 的 ClientHelloID 无法构建 spec: %v", name, err)
		}
	}
	// Edge 为 Chromium 内核：与 Chrome 使用同一（最新）指纹。
	edge, _ := ClientHelloIDFor(Edge)
	chrome, _ := ClientHelloIDFor(Chrome)
	if edge != chrome {
		t.Errorf("edge 应复用 Chrome 系指纹：edge=%v chrome=%v", edge, chrome)
	}
	// go / random 不对应固定 ID。
	for _, n := range []string{Go, Random} {
		if _, ok := ClientHelloIDFor(n); ok {
			t.Errorf("%s 不应有固定 ClientHelloID", n)
		}
	}
}

// 验收 ①：go 模式返回与历史实现等价的原生 Transport。
func TestGoModeReturnsNativeTransport(t *testing.T) {
	for _, fp := range []string{Go, "", "  GO  "} {
		for _, verify := range []bool{true, false} {
			cfg := config.NetCfg{VerifyTLS: verify, TLSFingerprint: fp}
			rt, err := BuildTransport(cfg)
			if err != nil {
				t.Fatalf("fp=%q verify=%v: %v", fp, verify, err)
			}
			tr, ok := rt.(*http.Transport)
			if !ok {
				t.Fatalf("go 模式应返回 *http.Transport，得到 %T", rt)
			}
			legacy := legacyTransport(verify) // 改造前 segmenter.NewHTTPClient 的字面量
			if !reflect.DeepEqual(tr.TLSClientConfig, legacy.TLSClientConfig) {
				t.Errorf("TLSClientConfig 不一致: %v vs %v", tr.TLSClientConfig, legacy.TLSClientConfig)
			}
			if tr.ForceAttemptHTTP2 != legacy.ForceAttemptHTTP2 || !tr.ForceAttemptHTTP2 {
				t.Errorf("ForceAttemptHTTP2 = %v", tr.ForceAttemptHTTP2)
			}
			// Proxy 语义等价：对同一请求解析出相同代理。
			req, _ := http.NewRequest(http.MethodGet, "https://example.com/x", nil)
			want, werr := legacy.Proxy(req)
			got, gerr := tr.Proxy(req)
			if !reflect.DeepEqual(want, got) || !errors.Is(gerr, werr) {
				t.Errorf("Proxy 解析不一致: %v/%v vs %v/%v", got, gerr, want, werr)
			}
			// 其余字段保持零值（无 Dialer/超时/连接池上限），与历史一致。
			if tr.DialContext != nil || tr.DialTLSContext != nil || tr.Dial != nil || tr.DialTLS != nil || tr.TLSNextProto != nil ||
				tr.TLSHandshakeTimeout != 0 || tr.IdleConnTimeout != 0 ||
				tr.MaxIdleConnsPerHost != 0 || tr.ResponseHeaderTimeout != 0 {
				t.Errorf("go 模式 Transport 含非历史字段: %+v", tr)
			}
		}
	}
	// 非法键名：BuildTransport 报错；NewClientCompat 回退原生 go 栈。
	if _, err := BuildTransport(config.NetCfg{TLSFingerprint: "chrom"}); !errors.Is(err, ErrUnknownFingerprint) {
		t.Errorf("非法指纹应返回 ErrUnknownFingerprint，得到 %v", err)
	}
	c := NewClientCompat(config.NetCfg{TLSFingerprint: "chrom", VerifyTLS: false})
	tr, ok := c.Transport.(*http.Transport)
	if !ok || tr.TLSClientConfig.InsecureSkipVerify != true {
		t.Errorf("NewClientCompat 应回退原生 go 栈并保留 verify_tls 语义，得到 %T", c.Transport)
	}
	if _, err := NewClient(config.NetCfg{TLSFingerprint: "chrom"}); !errors.Is(err, ErrUnknownFingerprint) {
		t.Errorf("NewClient 对非法指纹应报错，得到 %v", err)
	}
}

func legacyTransport(verifyTLS bool) *http.Transport {
	return &http.Transport{
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: !verifyTLS}, //nolint:gosec
		Proxy:             http.ProxyFromEnvironment,
		ForceAttemptHTTP2: true,
	}
}

// 验收 ①：random 覆盖测试——只抽非 go 浏览器指纹，且 5 个键全部可达。
func TestRandomCoverage(t *testing.T) {
	seen := map[string]int{}
	for i := 0; i < 1000; i++ {
		name := randomBrowserName()
		if name == Go || name == Random {
			t.Fatalf("random 抽到了非浏览器指纹 %q", name)
		}
		if _, ok := ClientHelloIDFor(name); !ok {
			t.Fatalf("抽到的 %q 无 ClientHelloID", name)
		}
		seen[name]++
	}
	for _, n := range browserNames() {
		if seen[n] == 0 {
			t.Errorf("random 1000 次未覆盖 %q: %v", n, seen)
		}
	}
	for i := 0; i < 200; i++ {
		id := randomClientHelloID()
		if id.Client == utls.HelloGolang.Client {
			t.Fatal("randomClientHelloID 返回了 Golang 指纹")
		}
		if _, err := utls.UTLSIdToSpec(id); err != nil {
			t.Fatalf("随机指纹无法构建 spec: %v", err)
		}
	}
	// random 模式构建出 Router（而非原生 Transport）。
	rt, err := BuildTransport(config.NetCfg{TLSFingerprint: Random})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := rt.(*Router); !ok {
		t.Fatalf("random 模式应返回 *Router，得到 %T", rt)
	}
}

// ---------------------------------------------------------------------------
// 本地 TLS 测试服：抓取原始 ClientHello（验收 ②）
// ---------------------------------------------------------------------------

// helloInfo 是连接层嗅探原始 ClientHello 字节解析出的摘要。
type helloInfo struct {
	suites []uint16 // 密码套件（发送顺序，含 GREASE）
	exts   []uint16 // 扩展 ID（发送顺序，含 GREASE）
	curves []uint16 // supported_groups（发送顺序，含 GREASE）
	alpn   []string // ALPN 列表
}

func (h helloInfo) String() string {
	return fmt.Sprintf("suites=%x exts=%x curves=%x alpn=%v", h.suites, h.exts, h.curves, h.alpn)
}

func hasGREASE(v []uint16) bool {
	for _, x := range v {
		if isGREASE(x) {
			return true
		}
	}
	return false
}

// isGREASE 判定 RFC 8701 GREASE 值：两字节相同且低字节形如 0x?a。
func isGREASE(x uint16) bool {
	hi, lo := byte(x>>8), byte(x)
	return hi == lo && lo&0x0f == 0x0a
}

func hasExt(exts []uint16, id uint16) bool {
	for _, e := range exts {
		if e == id {
			return true
		}
	}
	return false
}

// browserMarker 判定 ClientHello 是否带浏览器栈特征（原生 Go 栈不具备其一）：
// GREASE 套件/曲线/扩展（Chrome、Safari、iOS）或 encrypt_then_mac(22) /
// compress_certificate(27) / delegated_credentials(34) / psk_key_exchange_modes(45)
// 常驻（Firefox 与各浏览器）。
func browserMarker(h helloInfo) bool {
	return hasGREASE(h.suites) || hasGREASE(h.curves) || hasGREASE(h.exts) ||
		hasExt(h.exts, 22) || hasExt(h.exts, 27) || hasExt(h.exts, 34) || hasExt(h.exts, 45)
}

// stripped 返回去掉 GREASE 值后的指纹签名（GREASE 每次握手随机，不代表指纹变化）。
func (h helloInfo) stripped() string {
	var s []uint16
	for _, x := range h.suites {
		if !isGREASE(x) {
			s = append(s, x)
		}
	}
	return fmt.Sprintf("%x", s)
}

// captureServer 启动 TLS 测试服并抓取每个连接的 ClientHello。
// h2=true 时服务端同时支持 h2 与 http/1.1（由客户端 ALPN 顺序决定协商结果）。
type captureServer struct {
	*httptest.Server
	mu      sync.Mutex
	hellos  []helloInfo
	conns   int32
	handler http.Handler
}

func newCaptureServer(t *testing.T, h2 bool, handler http.Handler) *captureServer {
	t.Helper()
	cs := &captureServer{handler: handler}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cs.handler.ServeHTTP(w, r)
	}))
	if h2 {
		srv.EnableHTTP2 = true
		srv.TLS = &tls.Config{NextProtos: []string{"h2", "http/1.1"}}
	}
	srv.Listener = &sniffListener{Listener: srv.Listener, cs: cs}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	cs.Server = srv
	return cs
}

func (cs *captureServer) snapshot() []helloInfo {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	out := make([]helloInfo, len(cs.hellos))
	copy(out, cs.hellos)
	return out
}

func (cs *captureServer) connCount() int32 { return atomic.LoadInt32(&cs.conns) }

func (cs *captureServer) reset() {
	cs.mu.Lock()
	cs.hellos = nil
	cs.mu.Unlock()
	atomic.StoreInt32(&cs.conns, 0)
}

// lastHello 返回最近一条抓到的 ClientHello。
func (cs *captureServer) lastHello(t *testing.T) helloInfo {
	t.Helper()
	hs := cs.snapshot()
	if len(hs) == 0 {
		t.Fatal("测试服未抓到 ClientHello")
	}
	return hs[len(hs)-1]
}

func okHandler(body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, body)
	})
}

// sniffListener 统计连接数，并把每条连接的首个 TLS 记录（ClientHello）回传给 captureServer。
type sniffListener struct {
	net.Listener
	cs *captureServer
}

func (l *sniffListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	atomic.AddInt32(&l.cs.conns, 1)
	return &sniffConn{Conn: c, cs: l.cs}, nil
}

type sniffConn struct {
	net.Conn
	cs      *captureServer
	record  []byte // 累积中的首条记录
	pending []byte // 已嗅探但尚未交付上层数据
	done    bool
}

func (c *sniffConn) Read(p []byte) (int, error) {
	for {
		if len(c.pending) > 0 {
			n := copy(p, c.pending)
			c.pending = c.pending[n:]
			return n, nil
		}
		if c.done {
			return c.Conn.Read(p)
		}
		buf := make([]byte, 32<<10)
		n, err := c.Conn.Read(buf)
		if n > 0 {
			c.record = append(c.record, buf[:n]...)
		}
		if len(c.record) >= 5 {
			need := 5 + (int(c.record[3]) << 8) + int(c.record[4])
			if len(c.record) >= need {
				if h, err := parseClientHello(c.record[:need]); err == nil {
					c.cs.mu.Lock()
					c.cs.hellos = append(c.cs.hellos, h)
					c.cs.mu.Unlock()
				}
				c.pending = append(c.pending, c.record...) // 首条记录（含可能的后续数据）原样交付 TLS 层
				c.done = true
			}
		}
		if n == 0 && err != nil {
			return 0, err
		}
		if err != nil {
			return 0, err
		}
	}
}

// parseClientHello 解析明文握手记录中的 ClientHello（套件 / 扩展顺序 / 曲线 / ALPN）。
func parseClientHello(rec []byte) (helloInfo, error) {
	var h helloInfo
	if len(rec) < 5 || rec[0] != 22 {
		return h, fmt.Errorf("不是 TLS 握手记录")
	}
	n := int(binary.BigEndian.Uint16(rec[3:5]))
	body := rec[5:]
	if len(body) < n {
		return h, fmt.Errorf("握手记录被截断")
	}
	body = body[:n]
	if len(body) < 4 || body[0] != 1 {
		return h, fmt.Errorf("不是 ClientHello")
	}
	p := body[4:]
	if len(p) < 34 {
		return h, fmt.Errorf("ClientHello 过短")
	}
	p = p[34:] // legacy_version + random
	sl := int(p[0])
	if len(p) < 1+sl+2 {
		return h, io.ErrUnexpectedEOF
	}
	p = p[1+sl:]
	cl := int(binary.BigEndian.Uint16(p[:2]))
	p = p[2:]
	if len(p) < cl+1 {
		return h, io.ErrUnexpectedEOF
	}
	for i := 0; i+1 < cl; i += 2 {
		h.suites = append(h.suites, binary.BigEndian.Uint16(p[i:]))
	}
	p = p[cl:]
	ml := int(p[0])
	if len(p) < 1+ml {
		return h, io.ErrUnexpectedEOF
	}
	p = p[1+ml:]
	if len(p) < 2 {
		return h, nil
	}
	el := int(binary.BigEndian.Uint16(p[:2]))
	p = p[2:]
	end := len(p)
	if end > el {
		end = el
	}
	p = p[:end]
	for len(p) >= 4 {
		id := binary.BigEndian.Uint16(p[:2])
		l := int(binary.BigEndian.Uint16(p[2:4]))
		p = p[4:]
		if len(p) < l {
			break
		}
		h.exts = append(h.exts, id)
		switch id {
		case 10: // supported_groups
			q := p[:l]
			if len(q) >= 2 {
				gn := int(binary.BigEndian.Uint16(q[:2]))
				q = q[2:]
				for i := 0; i+1 < gn && i+1 < len(q); i += 2 {
					h.curves = append(h.curves, binary.BigEndian.Uint16(q[i:]))
				}
			}
		case 16: // application_layer_protocol_negotiation
			q := p[:l]
			if len(q) >= 2 {
				ln := int(binary.BigEndian.Uint16(q[:2]))
				q = q[2:]
				for ln > 0 && len(q) >= 1 {
					nl := int(q[0])
					if nl == 0 || nl > len(q)-1 || nl > ln-1 {
						break
					}
					h.alpn = append(h.alpn, string(q[1:1+nl]))
					q = q[1+nl:]
					ln -= 1 + nl
				}
			}
		}
		p = p[l:]
	}
	return h, nil
}

func directOpt() Options {
	return Options{Proxy: func(*http.Request) (*url.URL, error) { return nil, nil }}
}

// newTestClient 构建直连（无代理）客户端，避免测试机环境代理变量干扰。
func newTestClient(t *testing.T, fp string, verify bool) *http.Client {
	t.Helper()
	rt, err := Build(config.NetCfg{VerifyTLS: verify, TLSFingerprint: fp}, directOpt())
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Transport: rt}
}

func get(t *testing.T, c *http.Client, rawURL string) *http.Response {
	t.Helper()
	resp, err := c.Get(rawURL)
	if err != nil {
		t.Fatalf("GET %s: %v", rawURL, err)
	}
	return resp
}

func drain(resp *http.Response) string {
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return string(b)
}

func nativeNoProxyClient() *http.Client {
	return &http.Client{Transport: &http.Transport{
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // 自签测试证书
		ForceAttemptHTTP2: true,
		Proxy:             func(*http.Request) (*url.URL, error) { return nil, nil },
	}}
}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// 验收 ②：utls 模式的 ClientHello 与原生 Go 明显不同且带浏览器特征
// （GREASE / encrypt_then_mac / compress_certificate / psk_key_exchange_modes 等；
// 扩展集合与顺序、密码套件均与 Go 栈不同；ALPN 为浏览器真实列表）。
func TestClientHelloDiffersFromNative(t *testing.T) {
	cs := newCaptureServer(t, false, okHandler("ok"))

	resp := get(t, nativeNoProxyClient(), cs.URL)
	resp.Body.Close()
	base := cs.lastHello(t)
	if browserMarker(base) {
		t.Fatalf("原生 Go 栈不应带浏览器特征：%s", base)
	}
	if !reflect.DeepEqual(base.alpn, []string{"h2", "http/1.1"}) {
		t.Errorf("原生栈 ALPN = %v", base.alpn)
	}
	t.Logf("go 栈基线: %s", base)

	for _, fp := range browserNames() {
		t.Run(fp, func(t *testing.T) {
			c := newTestClient(t, fp, false)
			resp := get(t, c, cs.URL)
			if body := drain(resp); resp.StatusCode != http.StatusOK || body != "ok" {
				t.Fatalf("响应异常: %d %q", resp.StatusCode, body)
			}
			h := cs.lastHello(t)
			t.Logf("%s: %s", fp, h)
			if !browserMarker(h) {
				t.Errorf("%s 的 ClientHello 缺少浏览器特征：%s", fp, h)
			}
			if reflect.DeepEqual(h.exts, base.exts) {
				t.Errorf("%s 的扩展顺序与原生 Go 栈完全相同：%x", fp, h.exts)
			}
			if reflect.DeepEqual(h.suites, base.suites) {
				t.Errorf("%s 的密码套件与原生 Go 栈完全相同：%x", fp, h.suites)
			}
			if !hasExt(h.exts, 45) {
				t.Errorf("%s 缺少 psk_key_exchange_modes(45) 常驻扩展：%x", fp, h.exts)
			}
			if !reflect.DeepEqual(h.alpn, []string{"h2", "http/1.1"}) {
				t.Errorf("%s ALPN = %v", fp, h.alpn)
			}
		})
	}
	// Chrome / Edge 特有：GREASE 扩展置前、含 compress_certificate(27)、
	// supported_versions(43)、key_share(51)、application_settings(0x44cd)、
	// X25519MLKEM768(0x11ec) 后量子 key share 组。（扩展顺序由 utls 按真实 Chrome
	// 行为随机置乱，故只断言集合。）
	for _, fp := range []string{Chrome, Edge} {
		c := newTestClient(t, fp, false)
		get(t, c, cs.URL).Body.Close()
		h := cs.lastHello(t)
		if len(h.exts) == 0 || !isGREASE(h.exts[0]) {
			t.Errorf("%s 首个扩展应为 GREASE：%x", fp, h.exts)
		}
		for _, id := range []uint16{27, 43, 51, 0x44cd} {
			if !hasExt(h.exts, id) {
				t.Errorf("%s 缺少 Chrome 特征扩展 %#x：%x", fp, id, h.exts)
			}
		}
		if !hasGREASE(h.suites) || !hasGREASE(h.curves) {
			t.Errorf("%s 应带 GREASE 套件与曲线：%s", fp, h)
		}
	}
	// random 模式：多次握手均带浏览器特征（共享池 = 固定一个随机指纹）。
	rc := newTestClient(t, Random, false)
	for i := 0; i < 3; i++ {
		get(t, rc, cs.URL).Body.Close()
		h := cs.lastHello(t)
		if !browserMarker(h) {
			t.Errorf("random 第 %d 次握手缺少浏览器特征：%s", i, h)
		}
	}
}

// 验收 ②（可选，公网探测）：TLSFP_PUBLIC_PROBE=1 时对接 JA3/JA4 探测端点，
// 断言 chrome / firefox 指纹的 JA3、JA4 均与 go 栈不同。
func TestPublicFingerprintProbe(t *testing.T) {
	if os.Getenv("TLSFP_PUBLIC_PROBE") == "" {
		t.Skip("公网探测默认跳过；设置 TLSFP_PUBLIC_PROBE=1 启用")
	}
	if testing.Short() {
		t.Skip("-short")
	}
	const probeURL = "https://tls.peet.ws/api/all"
	type tlsInfo struct {
		JA3Hash string `json:"ja3_hash"`
		JA3     string `json:"ja3"`
		JA4     string `json:"ja4"`
		Peet    string `json:"peetprint_hash"`
	}
	fetch := func(fp string) tlsInfo {
		c, err := NewClient(config.NetCfg{VerifyTLS: true, TLSFingerprint: fp})
		if err != nil {
			t.Fatal(err)
		}
		c.Timeout = 30 * time.Second
		resp, err := c.Get(probeURL)
		if err != nil {
			t.Fatalf("%s 探测失败: %v", fp, err)
		}
		defer resp.Body.Close()
		var r struct {
			TLS tlsInfo `json:"tls"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
			t.Fatalf("%s 解码失败: %v", fp, err)
		}
		t.Logf("%-8s ja3=%s ja4=%s peet=%s", fp, r.TLS.JA3Hash, r.TLS.JA4, r.TLS.Peet)
		return r.TLS
	}
	goTLS := fetch(Go)
	chromeTLS := fetch(Chrome)
	ffTLS := fetch(Firefox)
	if goTLS.JA3Hash == "" || chromeTLS.JA3Hash == "" || ffTLS.JA3Hash == "" {
		t.Fatal("探测端点未返回 JA3")
	}
	for name, fi := range map[string]tlsInfo{"chrome": chromeTLS, "firefox": ffTLS} {
		if fi.JA3Hash == goTLS.JA3Hash || fi.JA4 == goTLS.JA4 {
			t.Errorf("%s 指纹与 go 栈相同: ja3=%s/%s ja4=%s/%s",
				name, fi.JA3Hash, goTLS.JA3Hash, fi.JA4, goTLS.JA4)
		}
	}
}

// ---------------------------------------------------------------------------
// 端到端：HTTP/1.1 与 HTTP/2 路由、连接复用、明文 http、证书校验
// ---------------------------------------------------------------------------

func TestHTTP1ServerRoutingAndReuse(t *testing.T) {
	cs := newCaptureServer(t, false, okHandler("h1-body"))
	for _, fp := range append(browserNames(), Random) {
		t.Run(fp, func(t *testing.T) {
			cs.reset()
			c := newTestClient(t, fp, false)
			for i := 0; i < 3; i++ {
				resp := get(t, c, cs.URL)
				if body := drain(resp); resp.ProtoMajor != 1 || body != "h1-body" {
					t.Errorf("期望 HTTP/1.1 h1-body，得到 %s %q", resp.Proto, body)
				}
			}
			if n := cs.connCount(); n != 1 {
				t.Errorf("3 次顺序请求应复用同一连接，实际连接数 %d", n)
			}
			r := c.Transport.(*Router)
			if r.shared.protoOf(authorityAddr(mustURL(t, cs.URL))) != protoH1 {
				t.Errorf("协议记忆应为 HTTP/1.1")
			}
		})
	}
}

func TestHTTP2ServerRoutingAndReuse(t *testing.T) {
	cs := newCaptureServer(t, true, okHandler("h2-body"))
	for _, fp := range append(browserNames(), Random) {
		t.Run(fp, func(t *testing.T) {
			cs.reset()
			c := newTestClient(t, fp, false)
			resp := get(t, c, cs.URL)
			if body := drain(resp); resp.ProtoMajor != 2 || body != "h2-body" {
				t.Fatalf("期望 HTTP/2 h2-body，得到 %s %q", resp.Proto, body)
			}
			before := cs.connCount()
			// 并发 8 请求：h2 多路复用，连接数不应随请求数线性增长。
			var wg sync.WaitGroup
			errs := make(chan error, 8)
			for i := 0; i < 8; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					resp, err := c.Get(cs.URL)
					if err != nil {
						errs <- err
						return
					}
					if _, err := io.Copy(io.Discard, resp.Body); err != nil {
						errs <- err
					}
					resp.Body.Close()
				}()
			}
			wg.Wait()
			close(errs)
			for err := range errs {
				t.Errorf("并发请求失败: %v", err)
			}
			if d := cs.connCount() - before; d > 3 {
				t.Errorf("8 个并发 h2 请求新增 %d 条连接，多路复用未生效", d)
			}
			r := c.Transport.(*Router)
			if r.shared.protoOf(authorityAddr(mustURL(t, cs.URL))) != protoH2 {
				t.Errorf("协议记忆应为 HTTP/2")
			}
		})
	}
}

// TestConcurrentFirstContact：首次接触即并发（分段下载常态）——全部成功，
// 且协议记忆只基于真实握手结果。
func TestConcurrentFirstContact(t *testing.T) {
	for _, h2 := range []bool{false, true} {
		cs := newCaptureServer(t, h2, okHandler("c"))
		c := newTestClient(t, Chrome, false)
		var wg sync.WaitGroup
		errs := make(chan error, 16)
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				resp, err := c.Get(cs.URL)
				if err != nil {
					errs <- err
					return
				}
				if body := drain(resp); body != "c" {
					errs <- fmt.Errorf("body %q", body)
				}
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Errorf("h2=%v 并发首连失败: %v", h2, err)
		}
		want := protoH1
		if h2 {
			want = protoH2
		}
		if got := c.Transport.(*Router).shared.protoOf(authorityAddr(mustURL(t, cs.URL))); got != want {
			t.Errorf("h2=%v 协议记忆 %v，期望 %v", h2, got, want)
		}
		// 握手次数有界：等待者复用结论，不会每请求一次握手。
		if n := cs.connCount(); n > 16 {
			t.Errorf("连接数 %d 超过请求数", n)
		}
	}
}

// TestPlainHTTPUnaffected：明文 http 不走 TLS 指纹，仍由原生 HTTP/1.1 传输处理；
// 非法 / 空指纹回退原生 Transport。
func TestPlainHTTPUnaffected(t *testing.T) {
	srv := httptest.NewServer(okHandler("plain"))
	defer srv.Close()
	for _, fp := range append(Names(), "bogus", "") {
		c := NewClientCompat(config.NetCfg{TLSFingerprint: fp, VerifyTLS: false})
		resp := get(t, c, srv.URL)
		if body := drain(resp); resp.StatusCode != http.StatusOK || body != "plain" || resp.ProtoMajor != 1 {
			t.Errorf("%q: 明文 http 响应异常 %d %q %s", fp, resp.StatusCode, body, resp.Proto)
		}
		_, isRouter := c.Transport.(*Router)
		if (fp == Go || fp == "" || fp == "bogus") && isRouter {
			t.Errorf("非法/空指纹 %q 应回退原生 Transport", fp)
		}
	}
}

// TestVerifyTLSSemantics：verify_tls=false 时接受自签证书；=true 时拒绝（go 与指纹模式一致）。
func TestVerifyTLSSemantics(t *testing.T) {
	cs := newCaptureServer(t, false, okHandler("v"))
	for _, fp := range append(browserNames(), Go) {
		resp := get(t, newTestClient(t, fp, false), cs.URL)
		if body := drain(resp); body != "v" {
			t.Errorf("%s: verify_tls=false 应成功，得到 %q", fp, body)
		}
		if _, err := newTestClient(t, fp, true).Get(cs.URL); err == nil {
			t.Errorf("%s: verify_tls=true 应拒绝自签证书", fp)
		}
	}
}

// TestTaskScopedRandom：random 指纹按任务抽签——同一任务内所有连接指纹一致，
// 不同任务指纹可不同（每连接随机 = 0），任务 ctx 结束后任务级连接池被回收。
func TestTaskScopedRandom(t *testing.T) {
	cs := newCaptureServer(t, false, okHandler("r"))
	rt, err := Build(config.NetCfg{TLSFingerprint: Random, VerifyTLS: false}, directOpt())
	if err != nil {
		t.Fatal(err)
	}
	r := rt.(*Router)
	c := &http.Client{Transport: r}

	const tasks = 24
	sigs := map[string]int{}
	for i := 0; i < tasks; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		tctx := WithTask(ctx)
		before := len(cs.snapshot())
		for j := 0; j < 3; j++ {
			req, _ := http.NewRequestWithContext(tctx, http.MethodGet, cs.URL, nil)
			resp, err := c.Do(req)
			if err != nil {
				t.Fatalf("task %d req %d: %v", i, j, err)
			}
			if s := drain(resp); s != "r" {
				t.Fatalf("body %q", s)
			}
		}
		// 本任务新增的握手：首个请求 1 次握手，后续复用连接（读完并关闭 body）。
		var mine []string
		for _, h := range cs.snapshot()[before:] {
			mine = append(mine, h.stripped()) // 去掉每次握手随机的 GREASE 值
		}
		if len(mine) == 0 {
			t.Fatalf("task %d 未产生握手", i)
		}
		if len(mine) > 1 {
			t.Errorf("task %d 内出现 %d 次握手，连接应被复用", i, len(mine))
		}
		for _, s := range mine {
			if s != mine[0] {
				t.Errorf("task %d 内指纹不一致（每任务应固定）: %v", i, mine)
			}
		}
		sigs[mine[0]]++
		cancel()
	}
	if len(sigs) < 2 {
		t.Errorf("%d 个任务只出现 %d 种指纹，random 未按任务随机: %v", tasks, len(sigs), sigs)
	}
	// 任务 ctx 结束 → 任务级连接池回收（回收 goroutine 异步，轮询等待）。
	deadline := time.Now().Add(3 * time.Second)
	for {
		r.mu.Lock()
		n := len(r.taskPairs)
		r.mu.Unlock()
		if n == 0 || time.Now().After(deadline) {
			if n != 0 {
				t.Errorf("任务结束后仍有 %d 个任务级连接池未回收", n)
			}
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	// 无任务标记（Background ctx）的请求走共享池，不新建任务级连接池。
	get(t, c, cs.URL).Body.Close()
	if n := len(r.pairsSnapshot()); n != 0 {
		t.Errorf("无任务标记的请求不应创建任务级连接池，实际 %d", n)
	}
	// 固定指纹模式忽略任务标记：始终只有共享池。
	fixed, _ := Build(config.NetCfg{TLSFingerprint: Chrome, VerifyTLS: false}, directOpt())
	fr := fixed.(*Router)
	for i := 0; i < 3; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		req, _ := http.NewRequestWithContext(WithTask(ctx), http.MethodGet, cs.URL, nil)
		resp, err := (&http.Client{Transport: fr}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		cancel()
	}
	if n := len(fr.pairsSnapshot()); n != 0 {
		t.Errorf("固定指纹模式不应创建任务级连接池，实际 %d", n)
	}
}

// TestProtocolMemoryReset：协议记忆与服务端实际协商不一致（服务端配置变更）时，
// Router 清空记忆、按首连流程重新探测并成功完成请求。
func TestProtocolMemoryReset(t *testing.T) {
	for _, tc := range []struct {
		h2  bool
		bad proto
	}{{false, protoH2}, {true, protoH1}} {
		cs := newCaptureServer(t, tc.h2, okHandler("flip"))
		c := newTestClient(t, Chrome, false)
		r := c.Transport.(*Router)
		addr := authorityAddr(mustURL(t, cs.URL))
		r.shared.setProto(addr, tc.bad) // 植入错误记忆
		resp := get(t, c, cs.URL)
		if body := drain(resp); body != "flip" {
			t.Errorf("h2=%v: body %q", tc.h2, body)
		}
		want, wantMajor := protoH1, 1
		if tc.h2 {
			want, wantMajor = protoH2, 2
		}
		if resp.ProtoMajor != wantMajor || r.shared.protoOf(addr) != want {
			t.Errorf("h2=%v: 协议 %s 记忆 %v，期望 %v", tc.h2, resp.Proto, r.shared.protoOf(addr), want)
		}
		// 第二次请求直接命中修正后的记忆。
		resp = get(t, c, cs.URL)
		drain(resp)
		if resp.ProtoMajor != wantMajor {
			t.Errorf("h2=%v: 第二次请求协议 %s", tc.h2, resp.Proto)
		}
		c.CloseIdleConnections()
	}
}

// TestCloseIdleConnections：Router 透传关闭共享池与任务池的空闲连接，
// 之后的请求重新建连。
func TestCloseIdleConnections(t *testing.T) {
	cs := newCaptureServer(t, false, okHandler("idle"))
	rt, _ := Build(config.NetCfg{TLSFingerprint: Random, VerifyTLS: false}, directOpt())
	r := rt.(*Router)
	c := &http.Client{Transport: r}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tctx := WithTask(ctx) // 标记一次，同一任务身份复用
	taskReq := func() {
		req, _ := http.NewRequestWithContext(tctx, http.MethodGet, cs.URL, nil)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		drain(resp)
	}
	drain(get(t, c, cs.URL)) // 共享池 1 条连接
	taskReq()                // 任务池 1 条连接
	if n := cs.connCount(); n != 2 {
		t.Fatalf("初始连接数 %d，期望 2", n)
	}
	c.CloseIdleConnections()
	drain(get(t, c, cs.URL)) // 空闲连接已被关闭 → 重新建连
	taskReq()
	if n := cs.connCount(); n != 4 {
		t.Errorf("CloseIdleConnections 后应重新建连，连接数 %d，期望 4", n)
	}
}

func (r *Router) pairsSnapshot() []*pair {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*pair, 0, len(r.taskPairs))
	for _, p := range r.taskPairs {
		out = append(out, p)
	}
	return out
}

// TestWithTaskIdempotent：上游已标记的 ctx 原样沿用；不可取消的 ctx 不标记。
func TestWithTaskIdempotent(t *testing.T) {
	if got := WithTask(context.Background()); got != context.Background() {
		t.Error("Background ctx 不应被标记")
	}
	if got := WithTask(nil); got != context.Background() {
		t.Error("nil ctx 应返回 Background")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	marked := WithTask(ctx)
	if _, ok := marked.Value(taskKey{}).(*task); !ok {
		t.Fatal("可取消 ctx 应被标记")
	}
	if WithTask(marked) != marked {
		t.Error("已有任务标记的 ctx 应原样返回（探测/下载共享任务身份）")
	}
	child, cancel2 := context.WithCancel(marked)
	defer cancel2()
	if WithTask(child) != child {
		t.Error("派生 ctx 应沿用上游任务标记")
	}
	if tk, _ := marked.Value(taskKey{}).(*task); tk.ctx != ctx {
		t.Error("task.ctx 应指向标记时的 ctx")
	}
}
