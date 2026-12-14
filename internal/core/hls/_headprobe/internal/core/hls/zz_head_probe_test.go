package hls

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// 终审查证探针（HEAD 快照，临时）：多轮暂停恢复是否重下已完成分片。
func TestZZProbeMultiPauseNoRefetch(t *testing.T) {
	const n, segLen = 10, 200
	segs := make([][]byte, n)
	var raw []byte
	for i := 0; i < n; i++ {
		b := make([]byte, segLen)
		for j := range b {
			b[j] = byte((i*7 + j*13) % 251)
		}
		segs[i] = b
		raw = append(raw, b...)
	}
	var pl strings.Builder
	pl.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:0\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&pl, "#EXTINF:2,\n/seg%d.ts\n", i)
	}
	pl.WriteString("#EXT-X-ENDLIST\n")
	gates := make([]chan struct{}, n)
	for i := range gates {
		gates[i] = make(chan struct{})
	}
	var mu sync.Mutex
	hits := make([]int, n)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/pl.m3u8" {
			w.Write([]byte(pl.String()))
			return
		}
		var idx int
		fmt.Sscanf(r.URL.Path, "/seg%d.ts", &idx)
		mu.Lock()
		hits[idx]++
		mu.Unlock()
		select {
		case <-gates[idx]:
		case <-r.Context().Done():
			return
		}
		w.Write(segs[idx])
	}))
	defer srv.Close()
	dst := filepath.Join(t.TempDir(), "multi.ts")
	parts := dst + ".hlsparts"
	pauseAfter := func(seq int64, open func()) {
		t.Helper()
		open()
		ctx, cancel := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() { errCh <- Download(ctx, srv.URL+"/pl.m3u8", dst, Options{}) }()
		deadline := time.Now().Add(10 * time.Second)
		for !fileExists(donePath(parts, seq)) {
			if time.Now().After(deadline) {
				cancel()
				t.Fatalf("seg %d not done in 10s", seq)
			}
			select {
			case err := <-errCh:
				t.Fatalf("download finished before pause (err=%v)", err)
			default:
			}
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
		if err := <-errCh; err != context.Canceled {
			t.Fatalf("pause err = %v", err)
		}
	}
	pauseAfter(0, func() { close(gates[0]) })
	es, _ := os.ReadDir(parts)
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	t.Logf("after pause1: files=%v", names)
	pauseAfter(1, func() { close(gates[1]) })
	es, _ = os.ReadDir(parts)
	names = nil
	for _, e := range es {
		names = append(names, e.Name())
	}
	t.Logf("after pause2: files=%v", names)
	for i := range gates {
		select {
		case <-gates[i]:
		default:
			close(gates[i])
		}
	}
	if err := Download(context.Background(), srv.URL+"/pl.m3u8", dst, Options{}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dst)
	if string(got) != string(raw) {
		t.Fatalf("output mismatch %d vs %d", len(got), len(raw))
	}
	mu.Lock()
	defer mu.Unlock()
	t.Logf("hits=%v", hits)
	if hits[0] != 1 {
		t.Fatalf("completed segment refetched: hits=%v", hits)
	}
}
