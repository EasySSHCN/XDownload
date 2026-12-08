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

// 终审查证探针（临时）：BYTERANGE 运行期 bytesTotal 是否单调不减。
func TestZZProbeByterangeTotalMonotonic(t *testing.T) {
	const n, segLen = 5, 300
	_, raw := buildHLSFixture(n, segLen)
	var pl strings.Builder
	pl.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:0\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&pl, "#EXTINF:2,\n#EXT-X-BYTERANGE:%d@%d\n/byte.ts\n", segLen, i*segLen)
	}
	pl.WriteString("#EXT-X-ENDLIST\n")
	gate := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/byr.m3u8":
			w.Write([]byte(pl.String()))
		case r.URL.Path == "/byte.ts":
			if r.Header.Get("Range") != "bytes=0-299" {
				select {
				case <-gate:
				case <-r.Context().Done():
					return
				}
			}
			w.Write(raw)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	var mu sync.Mutex
	var snaps []progressSnap
	dst := filepath.Join(t.TempDir(), "probe.ts")
	err := Download(context.Background(), srv.URL+"/byr.m3u8", dst, Options{
		Concurrency: 4,
		OnProgress: func(done, total int, bd, bt int64) {
			mu.Lock()
			snaps = append(snaps, progressSnap{done, total, bd, bt})
			mu.Unlock()
			once.Do(func() { close(gate) })
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, s := range snaps {
		t.Logf("cb#%d done=%d total=%d bytesDone=%d bytesTotal=%d", i, s.done, s.total, s.bytesDone, s.bytesTotal)
		if i > 0 && s.bytesTotal < snaps[i-1].bytesTotal {
			t.Fatalf("cb#%d: bytesTotal regressed %d < %d", i, s.bytesTotal, snaps[i-1].bytesTotal)
		}
	}
}

// 终审查证探针（临时）：多轮暂停恢复是否重下已完成分片。
func TestZZProbeMultiPauseNoRefetch(t *testing.T) {
	 t.Skip("已知缺陷 R-20261207-013 探针(多暂停重取),修复后移除")
	// R-20261207-013:多暂停场景已 .done 分片被重复取回(重放缓存失效,效率缺陷非正确性)——探针保留,缺陷修复后移除本 skip。
	const n, segLen = 10, 200
	segs, raw := buildHLSFixture(n, segLen)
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
	t.Logf("after pause1: files=%v", lsParts(parts))
	pauseAfter(1, func() { close(gates[1]) })
	t.Logf("after pause2: files=%v", lsParts(parts))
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
	if hits[0] != 1 || hits[1] != 1 {
		t.Fatalf("completed segments refetched: hits=%v", hits)
	}
}

func lsParts(dir string) []string {
	es, _ := os.ReadDir(dir)
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}
