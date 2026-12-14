package indexhub

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestDisabledZeroBehaviour(t *testing.T) {
	c := New("")
	if c.Enabled() {
		t.Fatal("empty endpoint must be disabled")
	}
	if got := c.Lookup(context.Background(), "http://x/file.zip"); got != nil {
		t.Fatalf("disabled lookup must return nil, got %v", got)
	}
	var nilClient *Client
	if nilClient.Enabled() {
		t.Fatal("nil client must be disabled")
	}
	if nilClient.Lookup(context.Background(), "http://x") != nil {
		t.Fatal("nil client lookup must be nil")
	}
}

func TestLookupParseAndCache(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		if r.URL.Path != "/v1/mirrors" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if got := r.URL.Query().Get("url"); got != "http://src/file.zip" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"mirrors":["http://m1/file.zip","http://src/file.zip","","http://m2/file.zip"]}`))
	}))
	defer srv.Close()

	c := New(srv.URL)
	got := c.Lookup(context.Background(), "http://src/file.zip")
	if len(got) != 2 || got[0] != "http://m1/file.zip" || got[1] != "http://m2/file.zip" {
		t.Fatalf("mirrors must exclude self/empty, got %v", got)
	}
	// cached second lookup: no extra server hit
	c.Lookup(context.Background(), "http://src/file.zip")
	c.Lookup(context.Background(), "http://src/file.zip")
	if n := atomic.LoadInt32(&hits); n != 1 {
		t.Fatalf("cache must serve repeat lookups, server hits=%d", n)
	}
	// different URL → new request
	c.Lookup(context.Background(), "http://other/file.zip")
	if n := atomic.LoadInt32(&hits); n != 2 {
		t.Fatalf("uncached url must hit server, hits=%d", n)
	}
}

func TestLookupSilentDegrade(t *testing.T) {
	// dead endpoint: connection refused → nil, no panic
	c := New("http://127.0.0.1:1")
	if got := c.Lookup(context.Background(), "http://x/f"); got != nil {
		t.Fatalf("failure must degrade silently, got %v", got)
	}
	// timeout: slow server with tiny timeout hook
	old := timeout
	timeout = 100 * time.Millisecond
	defer func() { timeout = old }()
	hits := int32(0)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		time.Sleep(500 * time.Millisecond)
	}))
	defer srv.Close()
	c2 := New(srv.URL)
	begin := time.Now()
	if got := c2.Lookup(context.Background(), "http://x/f"); got != nil {
		t.Fatalf("timeout must degrade silently, got %v", got)
	}
	if time.Since(begin) > 2*time.Second {
		t.Fatal("timeout should bound the lookup")
	}
}

func TestCacheTTLExpiry(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Write([]byte(`{"mirrors":["http://m/f"]}`))
	}))
	defer srv.Close()
	c := New(srv.URL)
	c.Lookup(context.Background(), "http://x/f")
	// force expiry via the cache entry clock
	c.mu.Lock()
	for k, e := range c.cache {
		c.cache[k] = cacheEntry{mirrors: e.mirrors, at: e.at.Add(-CacheTTL - time.Second)}
	}
	c.mu.Unlock()
	c.Lookup(context.Background(), "http://x/f")
	if atomic.LoadInt32(&hits) != 2 {
		t.Fatalf("expired cache must refetch, hits=%d", atomic.LoadInt32(&hits))
	}
}
