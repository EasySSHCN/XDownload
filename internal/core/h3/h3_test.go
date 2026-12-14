package h3

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// countingRT 记录调用次数，并按 handler 生成响应（离线，绝不触网）。
type countingRT struct {
	n       atomic.Int64
	handler func(*http.Request) (*http.Response, error)
}

func (c *countingRT) RoundTrip(req *http.Request) (*http.Response, error) {
	c.n.Add(1)
	return c.handler(req)
}

func (c *countingRT) count() int { return int(c.n.Load()) }

func mkResp(req *http.Request, status int, altSvc string) *http.Response {
	h := http.Header{}
	if altSvc != "" {
		h.Set("Alt-Svc", altSvc)
	}
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     h,
		Body:       io.NopCloser(strings.NewReader("ok")),
		Request:    req,
	}
}

func countBody(body io.ReadCloser) {
	if body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, body)
	_ = body.Close()
}

// installFakeH3 注入 h3 传输层假实现，返回其计数与还原函数。
func installFakeH3(t *testing.T, h func(*http.Request) (*http.Response, error)) *countingRT {
	t.Helper()
	fake := &countingRT{handler: h}
	old := newH3Transport
	newH3Transport = func() http.RoundTripper { return fake }
	t.Cleanup(func() { newH3Transport = old })
	return fake
}

// 1) 未启用：原样透传 base，请求全部落 base。
func TestDisabledPassthrough(t *testing.T) {
	base := &http.Client{Transport: &countingRT{handler: func(r *http.Request) (*http.Response, error) {
		return mkResp(r, 200, `h3=":443"; ma=3600`), nil
	}}}
	fake := installFakeH3(t, func(r *http.Request) (*http.Response, error) {
		t.Fatalf("未启用时不应触碰 h3：%s", r.URL)
		return nil, nil
	})

	got := Wrap(base, Options{Enabled: false})
	if got != base {
		t.Fatalf("未启用应原样返回 base，got %p want %p", got, base)
	}
	for i := 0; i < 3; i++ {
		req, _ := http.NewRequest(http.MethodGet, "https://example.com/f.bin", nil)
		resp, err := got.Do(req)
		if err != nil {
			t.Fatalf("Do: %v", err)
		}
		countBody(resp.Body)
	}
	if n := base.Transport.(*countingRT).count(); n != 3 {
		t.Fatalf("base 计数=%d want 3", n)
	}
	if n := fake.count(); n != 0 {
		t.Fatalf("h3 计数=%d want 0", n)
	}
}

// 2) Alt-Svc 探测：首次走 base（本响应体仍用 base），第二次起走 h3 端点。
func TestAltSvcDiscoveryThenH3(t *testing.T) {
	base := &http.Client{Transport: &countingRT{handler: func(r *http.Request) (*http.Response, error) {
		return mkResp(r, 206, `h3=":443"; ma=3600`), nil
	}}}
	var h3Req *http.Request
	h3c := installFakeH3(t, func(r *http.Request) (*http.Response, error) {
		h3Req = r
		return mkResp(r, 206, ""), nil
	})

	c := Wrap(base, Options{Enabled: true, ProbeTimeout: time.Second, HostTTL: time.Minute})
	req1, _ := http.NewRequest(http.MethodGet, "https://example.com/f.bin", nil)
	req1.Header.Set("Range", "bytes=0-1023")
	r1, err := c.Do(req1)
	if err != nil {
		t.Fatalf("req1: %v", err)
	}
	if r1.StatusCode != 206 {
		t.Fatalf("req1 status=%d", r1.StatusCode)
	}
	countBody(r1.Body)
	if got := base.Transport.(*countingRT).count(); got != 1 {
		t.Fatalf("首次应只走 base：base=%d want 1", got)
	}
	if got := h3c.count(); got != 0 {
		t.Fatalf("首次不应走 h3：%d", got)
	}

	req2, _ := http.NewRequest(http.MethodGet, "https://example.com/f.bin", nil)
	req2.Header.Set("Range", "bytes=1024-2047")
	r2, err := c.Do(req2)
	if err != nil {
		t.Fatalf("req2: %v", err)
	}
	countBody(r2.Body)
	if got := h3c.count(); got != 1 {
		t.Fatalf("第二次应走 h3：h3=%d want 1", got)
	}
	if got := base.Transport.(*countingRT).count(); got != 1 {
		t.Fatalf("第二次不应再走 base：base=%d want 1", got)
	}
	if h3Req == nil {
		t.Fatal("h3 未收到请求")
	}
	if h3Req.URL.Host != "example.com:443" {
		t.Fatalf("h3 端点改写错误：%q want example.com:443", h3Req.URL.Host)
	}
	if h3Req.Host != "example.com" {
		t.Fatalf(":authority 应为 origin host：%q", h3Req.Host)
	}
	if h3Req.Header.Get("Range") != "bytes=1024-2047" {
		t.Fatalf("Range 头未透传：%q", h3Req.Header.Get("Range"))
	}
	if h3Req.URL.Path != "/f.bin" {
		t.Fatalf("path 未保留：%q", h3Req.URL.Path)
	}
}

// 2b) h3 返回 4xx：h3 本身可用（服务端正常答复），不降级。
func TestH3ClientErrorKeepsH3(t *testing.T) {
	base := &http.Client{Transport: &countingRT{handler: func(r *http.Request) (*http.Response, error) {
		return mkResp(r, 200, `h3=":443"`), nil
	}}}
	h3c := installFakeH3(t, func(r *http.Request) (*http.Response, error) {
		return mkResp(r, 404, ""), nil
	})
	c := Wrap(base, Options{Enabled: true, ProbeTimeout: time.Second, HostTTL: time.Minute})

	do := func() int {
		req, _ := http.NewRequest(http.MethodGet, "https://example.com/x", nil)
		r, err := c.Do(req)
		if err != nil {
			t.Fatalf("Do: %v", err)
		}
		countBody(r.Body)
		return r.StatusCode
	}
	do() // 探测
	if code := do(); code != 404 {
		t.Fatalf("第二次应原样返回 h3 的 404，got %d", code)
	}
	do()
	if got := h3c.count(); got != 2 {
		t.Fatalf("4xx 不应降级：h3=%d want 2", got)
	}
	if got := base.Transport.(*countingRT).count(); got != 1 {
		t.Fatalf("base=%d want 1", got)
	}
}

// 3) h3 失败：本次回退 base，host 进入 fallback，TTL 内不再尝试 h3。
func TestH3FailureFallsBackAndSticks(t *testing.T) {
	var mu sync.Mutex
	first := true
	base := &http.Client{Transport: &countingRT{handler: func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		alt := ""
		if first {
			alt = `h3=":443"; ma=3600`
			first = false
		}
		mu.Unlock()
		return mkResp(r, 200, alt), nil
	}}}
	h3c := installFakeH3(t, func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("quic: handshake failed")
	})
	c := Wrap(base, Options{Enabled: true, ProbeTimeout: time.Second, HostTTL: time.Minute})
	tr := c.Transport.(*transport)

	do := func() (int, bool) {
		req, _ := http.NewRequest(http.MethodGet, "https://example.com/f.bin", nil)
		r, err := c.Do(req)
		if err != nil {
			return 0, false
		}
		countBody(r.Body)
		return r.StatusCode, true
	}

	if _, ok := do(); !ok { // 探测
		t.Fatal("探测请求失败")
	}
	if _, ok := do(); !ok { // 第二次 → h3 失败 → 回退 base
		t.Fatal("回退请求失败")
	}
	if got := h3c.count(); got != 1 {
		t.Fatalf("h3 尝试次数=%d want 1", got)
	}
	if got := base.Transport.(*countingRT).count(); got != 2 {
		t.Fatalf("base=%d want 2（探测+回退）", got)
	}
	tr.mu.Lock()
	e := tr.hosts["https://example.com"]
	tr.mu.Unlock()
	if e == nil || e.state != stateFallback {
		t.Fatalf("host 应进入 fallback，got %+v", e)
	}
	if e.until.Sub(time.Now()) <= 0 {
		t.Fatal("fallback 应有未来到期时间")
	}

	for i := 0; i < 2; i++ {
		if _, ok := do(); !ok {
			t.Fatal("fallback 请求失败")
		}
	}
	if got := h3c.count(); got != 1 {
		t.Fatalf("fallback 期内不应再尝试 h3：%d want 1", got)
	}
	if got := base.Transport.(*countingRT).count(); got != 4 {
		t.Fatalf("base=%d want 4", got)
	}
}

// 3b) fallback 到期 → 重新按 unknown 探测（再次命中 h3）。
func TestFallbackTTLExpiryReprobes(t *testing.T) {
	base := &http.Client{Transport: &countingRT{handler: func(r *http.Request) (*http.Response, error) {
		return mkResp(r, 200, `h3=":443"; ma=3600`), nil
	}}}
	h3c := installFakeH3(t, func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("quic: timeout")
	})
	c := Wrap(base, Options{Enabled: true, ProbeTimeout: time.Second, HostTTL: 40 * time.Millisecond})

	do := func() {
		req, _ := http.NewRequest(http.MethodGet, "https://example.com/x", nil)
		r, err := c.Do(req)
		if err != nil {
			t.Fatalf("Do: %v", err)
		}
		countBody(r.Body)
	}

	do() // base 探测 → 记录 h3
	do() // h3 失败 → fallback（+base）
	if got := h3c.count(); got != 1 {
		t.Fatalf("h3=%d want 1", got)
	}
	do() // fallback 内 → base
	if got := h3c.count(); got != 1 {
		t.Fatalf("TTL 内不应重试 h3：%d want 1", got)
	}

	time.Sleep(80 * time.Millisecond)
	do() // 到期 → unknown → base 探测，重新记录 h3
	if got := base.Transport.(*countingRT).count(); got != 4 {
		t.Fatalf("base=%d want 4", got)
	}
	do() // 再次走 h3（再失败一次）
	if got := h3c.count(); got != 2 {
		t.Fatalf("到期后应重新探测 h3：%d want 2", got)
	}
}

// 4) 无 Alt-Svc：始终走 base，且不残留状态。
func TestNoAltSvcAlwaysBase(t *testing.T) {
	base := &http.Client{Transport: &countingRT{handler: func(r *http.Request) (*http.Response, error) {
		return mkResp(r, 200, ""), nil
	}}}
	h3c := installFakeH3(t, func(r *http.Request) (*http.Response, error) {
		t.Fatalf("无 Alt-Svc 不应走 h3：%s", r.URL)
		return nil, nil
	})
	c := Wrap(base, Options{Enabled: true, ProbeTimeout: time.Second, HostTTL: time.Minute})
	for i := 0; i < 4; i++ {
		req, _ := http.NewRequest(http.MethodGet, "https://example.com/a", nil)
		r, err := c.Do(req)
		if err != nil {
			t.Fatalf("Do: %v", err)
		}
		countBody(r.Body)
	}
	if got := base.Transport.(*countingRT).count(); got != 4 {
		t.Fatalf("base=%d want 4", got)
	}
	if got := h3c.count(); got != 0 {
		t.Fatalf("h3=%d want 0", got)
	}
	tr := c.Transport.(*transport)
	tr.mu.Lock()
	n := len(tr.hosts)
	tr.mu.Unlock()
	if n != 0 {
		t.Fatalf("无 Alt-Svc 不应留下 host 记忆：%d", n)
	}
}

// 4b) 非 GET/HEAD（如 POST）不参与探测，也不改写请求。
func TestNonGetIgnoresAltSvc(t *testing.T) {
	base := &http.Client{Transport: &countingRT{handler: func(r *http.Request) (*http.Response, error) {
		return mkResp(r, 200, `h3=":443"`), nil
	}}}
	installFakeH3(t, func(r *http.Request) (*http.Response, error) {
		t.Fatalf("POST 不应走 h3：%s", r.URL)
		return nil, nil
	})
	c := Wrap(base, Options{Enabled: true, ProbeTimeout: time.Second, HostTTL: time.Minute})
	req, _ := http.NewRequest(http.MethodPost, "https://example.com/api", strings.NewReader("x"))
	r, err := c.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	countBody(r.Body)
	req2, _ := http.NewRequest(http.MethodGet, "https://example.com/api", nil)
	r2, err := c.Do(req2)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	countBody(r2.Body)
	if got := base.Transport.(*countingRT).count(); got != 2 {
		t.Fatalf("base=%d want 2（POST 不探测 → GET 探测也走 base）", got)
	}
}

// 5) 并发：10 goroutine 同时请求同一 host 不 panic（-race 下无数据竞争）。
func TestConcurrentSameHost(t *testing.T) {
	base := &http.Client{Transport: &countingRT{handler: func(r *http.Request) (*http.Response, error) {
		return mkResp(r, 200, `h3=":443"; ma=60`), nil
	}}}
	h3c := installFakeH3(t, func(r *http.Request) (*http.Response, error) {
		return mkResp(r, 200, ""), nil
	})
	c := Wrap(base, Options{Enabled: true, ProbeTimeout: time.Second, HostTTL: time.Minute})

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			req, _ := http.NewRequest(http.MethodGet, "https://example.com/concurrent", nil)
			req.Header.Set("Range", "bytes=0-1")
			r, err := c.Do(req)
			if err != nil {
				t.Errorf("goroutine %d: %v", i, err)
				return
			}
			countBody(r.Body)
			if r.StatusCode != 200 {
				t.Errorf("goroutine %d: status=%d", i, r.StatusCode)
			}
		}(i)
	}
	wg.Wait()
	total := base.Transport.(*countingRT).count() + h3c.count()
	if total != 10 {
		t.Fatalf("总请求数=%d want 10（base=%d h3=%d）", total,
			base.Transport.(*countingRT).count(), h3c.count())
	}
}

// 6) 重复包装幂等 + CloseIdleConnections 可调用。
func TestWrapIdempotentAndCloseIdle(t *testing.T) {
	base := &http.Client{Transport: &countingRT{handler: func(r *http.Request) (*http.Response, error) {
		return mkResp(r, 200, ""), nil
	}}}
	c1 := Wrap(base, Options{Enabled: true})
	c2 := Wrap(c1, Options{Enabled: true})
	if c1 != c2 {
		t.Fatal("重复包装应返回同一客户端")
	}
	c1.CloseIdleConnections()
}

// 7) Alt-Svc 解析（含 h3-29 / host= 参数 / clear）。
func TestAltSvcParsing(t *testing.T) {
	origin, _ := url.Parse("https://example.com/f.bin")
	cases := []struct {
		header   string
		endpoint string
		cleared  bool
	}{
		{`h3=":443"; ma=86400`, "example.com:443", false},
		{`h3-29=":4433"`, "example.com:4433", false},
		{`h3="alt.example.com:8443"; ma=60`, "alt.example.com:8443", false},
		{`h3=":443"; host="alt.example.com"; ma=60`, "alt.example.com:443", false},
		{`h3="alt.example.com"`, "alt.example.com:443", false},
		{`h3=":443"; ma=10, h3-29=":443"; ma=9999`, "example.com:443", false},
		{`h2=":443"`, "", false},
		{`clear`, "", true},
		{``, "", false},
		{`h3=":99999"`, "", false},
	}
	for _, c := range cases {
		resp := &http.Response{Header: http.Header{}}
		if c.header != "" {
			resp.Header.Set("Alt-Svc", c.header)
		}
		got := altSvcFromResponse(resp, origin)
		if got.Endpoint != c.endpoint || got.Cleared != c.cleared {
			t.Errorf("header %q → endpoint=%q cleared=%v，want endpoint=%q cleared=%v",
				c.header, got.Endpoint, got.Cleared, c.endpoint, c.cleared)
		}
	}
}
