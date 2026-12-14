package h3

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"math/big"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quic-go/quic-go/http3"
)

// selfSignedCert 生成本地回环测试用自签证书（IP SAN: 127.0.0.1）。
func selfSignedCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("生成密钥失败: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1)},
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("签发证书失败: %v", err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// TestRealQUICLoopback 用真实 quic-go 服务端验证：Alt-Svc 探测后，请求确实经
// HTTP/3（UDP/QUIC）到达服务端，且 :authority / Range 头保持 origin 语义。
// 全程回环（127.0.0.1），不访问公网。
func TestRealQUICLoopback(t *testing.T) {
	cert := selfSignedCert(t)

	var (
		mu       sync.Mutex
		h3Hits   int
		lastAuth string
		lastRng  string
	)
	mux := http.NewServeMux()
	mux.HandleFunc("/f.bin", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		h3Hits++
		lastAuth = r.Host
		lastRng = r.Header.Get("Range")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte("h3-ok"))
	})

	udpConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("监听回环 UDP 失败: %v", err)
	}
	srv := &http3.Server{Handler: mux, TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}}}
	go func() { _ = srv.Serve(udpConn) }()
	t.Cleanup(func() {
		_ = srv.Close()
		_ = udpConn.Close()
	})
	port := udpConn.LocalAddr().(*net.UDPAddr).Port
	if port <= 0 {
		t.Fatalf("回环端口解析失败: %v", udpConn.LocalAddr())
	}

	// 真实 quic-go 传输层（回环自签证书，故跳过校验）；只替换「假 h3」注入点。
	old := newH3Transport
	newH3Transport = func() http.RoundTripper {
		return &http3.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	}
	t.Cleanup(func() { newH3Transport = old })

	// base：模拟 h1 探测响应，宣告 h3 在本回环端口。
	baseCalls := 0
	base := &http.Client{Transport: &countingRT{handler: func(r *http.Request) (*http.Response, error) {
		baseCalls++
		return mkResp(r, 206, `h3=":`+strconv.Itoa(port)+`"; ma=60`), nil
	}}}
	c := Wrap(base, Options{Enabled: true, ProbeTimeout: 5 * time.Second, HostTTL: time.Minute})

	do := func(origin string) (*http.Response, error) {
		req, err := http.NewRequest(http.MethodGet, origin+"/f.bin", nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Range", "bytes=0-4")
		return c.Do(req)
	}

	// 第一次：base 探测（本响应仍来自 base）
	r1, err := do("https://127.0.0.1")
	if err != nil {
		t.Fatalf("探测请求失败: %v", err)
	}
	countBody(r1.Body)

	// 第二次：应真实走 QUIC 到回环服务端
	r2, err := do("https://127.0.0.1")
	if err != nil {
		t.Fatalf("h3 请求失败（真实 QUIC 未联通）: %v", err)
	}
	body, err := io.ReadAll(r2.Body)
	_ = r2.Body.Close()
	if err != nil {
		t.Fatalf("读取 h3 响应体失败: %v", err)
	}
	if !strings.Contains(string(body), "h3-ok") {
		t.Fatalf("响应体=%q，期望来自回环 h3 服务端", body)
	}

	mu.Lock()
	hits, auth, rng := h3Hits, lastAuth, lastRng
	mu.Unlock()
	if hits < 1 {
		t.Fatal("回环 h3 服务端未收到请求")
	}
	if strings.Split(auth, ":")[0] != "127.0.0.1" {
		t.Fatalf(":authority=%q，应保持 origin host 127.0.0.1", auth)
	}
	if rng != "bytes=0-4" {
		t.Fatalf("Range 头=%q，应原样透传到 h3", rng)
	}
	if baseCalls != 1 {
		t.Fatalf("base 调用=%d，h3 成功后不应再回 base", baseCalls)
	}
}
