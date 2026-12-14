package webhook

// R-20261207-004 单测：payload JSON 形状 / Events 过滤 / 重试退避（httptest）。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xdownload/xdownload/internal/config"
)

// fastBackoff 单测退避注入：毫秒级，避免用例拖秒。
func fastBackoff(int) time.Duration { return time.Millisecond }

type capServer struct {
	srv  *httptest.Server
	mu   sync.Mutex
	hits int
}

func newCapServer(t *testing.T, status func(seq int) int) *capServer {
	t.Helper()
	c := &capServer{}
	c.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		c.hits++
		seq := c.hits
		c.mu.Unlock()
		code := http.StatusOK
		if status != nil {
			code = status(seq)
		}
		w.WriteHeader(code)
	}))
	t.Cleanup(c.srv.Close)
	return c
}

func (c *capServer) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hits
}

func TestNotifyPayloadShape(t *testing.T) {
	var got struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		TotalBytes int64  `json:"total_bytes"`
		ElapsedMs  int64  `json:"elapsed_ms"`
		State      string `json:"state"`
		Error      string `json:"error"`
	}
	var ct string
	ready := make(chan struct{})
	c := newCapServer(t, nil)
	c.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		c.hits++
		c.mu.Unlock()
		ct = r.Header.Get("Content-Type")
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.WriteHeader(http.StatusOK)
		close(ready)
	})
	n := New(config.WebhookCfg{URL: c.srv.URL})
	n.delay = fastBackoff
	err := n.Notify(TaskEvent{ID: "abcd1234", Name: "setup.exe", TotalBytes: 123456,
		ElapsedMs: 4200, State: StateSuccess})
	if err != nil {
		t.Fatalf("Notify: %v", err)
	}
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("no request received")
	}
	want := struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		TotalBytes int64  `json:"total_bytes"`
		ElapsedMs  int64  `json:"elapsed_ms"`
		State      string `json:"state"`
		Error      string `json:"error"`
	}{ID: "abcd1234", Name: "setup.exe", TotalBytes: 123456, ElapsedMs: 4200, State: "success"}
	if got != want {
		t.Fatalf("payload = %+v, want %+v", got, want)
	}
	if !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("content-type = %q, want application/json", ct)
	}
}

func TestNotifyFailCarriesError(t *testing.T) {
	var body map[string]any
	ready := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.WriteHeader(http.StatusOK)
		close(ready)
	}))
	defer srv.Close()
	n := New(config.WebhookCfg{URL: srv.URL})
	n.delay = fastBackoff
	if err := n.Notify(TaskEvent{ID: "x", State: StateFail, Error: "probe failed"}); err != nil {
		t.Fatalf("Notify: %v", err)
	}
	<-ready
	if body["state"] != "fail" || body["error"] != "probe failed" {
		t.Fatalf("fail payload = %v", body)
	}
}

func TestEventsFilter(t *testing.T) {
	c := newCapServer(t, nil)
	cases := []struct {
		events string
		state  string
		want   bool
	}{
		{"all", StateSuccess, true},
		{"all", StateFail, true},
		{"all", StateSeedStop, true},
		{"", StateSuccess, true}, // 空 = all（兜底，Defaults 里也是 all）
		{"success", StateSuccess, true},
		{"success", StateFail, false},
		{"success", StateSeedStop, false},
		{"fail,seed-stop", StateFail, true},
		{"fail,seed-stop", StateSeedStop, true},
		{"fail,seed-stop", StateSuccess, false},
		{" seed-stop , fail ", StateSeedStop, true}, // token 级容忍空白
	}
	for _, tc := range cases {
		c.mu.Lock()
		c.hits = 0
		c.mu.Unlock()
		n := New(config.WebhookCfg{URL: c.srv.URL, Events: tc.events})
		n.delay = fastBackoff
		_ = n.Notify(TaskEvent{State: tc.state})
		if got := c.count(); (got > 0) != tc.want {
			t.Fatalf("events=%q state=%q: hits=%d, want fired=%v", tc.events, tc.state, got, tc.want)
		}
	}
	// URL 空 = 整段禁用：任何事件零请求且返回 nil
	n := New(config.WebhookCfg{Events: "all"})
	if err := n.Notify(TaskEvent{State: StateSuccess}); err != nil {
		t.Fatalf("disabled notify must be no-op nil, got %v", err)
	}
	if n.Enabled() {
		t.Fatal("empty URL must be disabled")
	}
}

func TestRetryBackoffThenSuccess(t *testing.T) {
	c := newCapServer(t, func(seq int) int {
		if seq <= 2 {
			return http.StatusBadGateway // 前两次 502
		}
		return http.StatusOK
	})
	var sleeps []int
	n := New(config.WebhookCfg{URL: c.srv.URL, Retries: 3})
	n.delay = func(attempt int) time.Duration {
		sleeps = append(sleeps, attempt)
		return time.Millisecond
	}
	if err := n.Notify(TaskEvent{State: StateSuccess}); err != nil {
		t.Fatalf("retry should eventually succeed: %v", err)
	}
	if got := c.count(); got != 3 {
		t.Fatalf("attempts = %d, want 3", got)
	}
	if len(sleeps) != 2 || sleeps[0] != 0 || sleeps[1] != 1 {
		t.Fatalf("backoff attempts = %v, want [0 1]", sleeps)
	}
	// 默认退避梯度 1s/2s/4s（Retries=3）
	for i, want := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second} {
		if got := defaultBackoff(i); got != want {
			t.Fatalf("defaultBackoff(%d) = %v, want %v", i, got, want)
		}
	}
}

func TestRetryExhausted(t *testing.T) {
	c := newCapServer(t, func(int) int { return http.StatusInternalServerError })
	var sleeps int
	n := New(config.WebhookCfg{URL: c.srv.URL, Retries: 2})
	n.delay = func(int) time.Duration {
		sleeps++
		return time.Millisecond
	}
	err := n.Notify(TaskEvent{State: StateSuccess})
	if err == nil {
		t.Fatal("expected error after exhausting retries")
	}
	if got := c.count(); got != 3 { // 1 次首发 + 2 次重试
		t.Fatalf("attempts = %d, want 3", got)
	}
	if sleeps != 2 {
		t.Fatalf("backoff calls = %d, want 2", sleeps)
	}
}

func TestRetryTransportError(t *testing.T) {
	// 传输层错误（连接拒绝）同样走退避重试
	var delays int32
	n := New(config.WebhookCfg{URL: "http://127.0.0.1:1/nope", Retries: 1})
	n.delay = func(int) time.Duration {
		atomic.AddInt32(&delays, 1)
		return time.Millisecond
	}
	if err := n.Notify(TaskEvent{State: StateFail}); err == nil {
		t.Fatal("expected transport error")
	}
	if atomic.LoadInt32(&delays) != 1 {
		t.Fatalf("backoff calls = %d, want 1", delays)
	}
}

func TestNewSanitize(t *testing.T) {
	n := New(config.WebhookCfg{TimeoutMs: 0, Retries: -2})
	if n.cfg.TimeoutMs != defaultTimeoutMs {
		t.Fatalf("TimeoutMs = %d, want %d", n.cfg.TimeoutMs, defaultTimeoutMs)
	}
	if n.cfg.Retries != 0 {
		t.Fatalf("Retries = %d, want 0", n.cfg.Retries)
	}
	if n.client.Timeout != 5*time.Second {
		t.Fatalf("client timeout = %v, want 5s", n.client.Timeout)
	}
}
