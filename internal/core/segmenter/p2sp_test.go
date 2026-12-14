//go:build perf
// 性能验收组（TestMultiSourceAggregation ≥1.8x 等）：负载/机器敏感，默认 go test 跳过，
// 单独执行 go test -tags perf ./internal/core/segmenter/。MOBUI-20261210。

package segmenter

// R-20261129-011 (P4 MULTI-SRC) integration tests:
//   - shared-rate mirrors (per-source global throttle, not per-connection)
//   - 3-mirror aggregation ≥ 1.8× the fastest single source
//   - killing a mirror mid-task must not fail the task (failover)
//   - ETag-mismatched mirror stays backup-only: never mixed, used on failover,
//     file never corrupted
//   - legacy (pre-P4) bitmaps resume as single-source-compatible

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xdownload/xdownload/internal/core/multiuri"
)

// rateMirror serves `size` bytes throttled to one 64KB chunk per
// `chunkInterval` GLOBALLY (shared-rate source: N connections still get the
// same aggregate bandwidth, modelling a bandwidth-capped mirror).
func rateMirror(t *testing.T, chunkInterval time.Duration, etag string, size int64) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	var next time.Time
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("ETag", etag)
			w.WriteHeader(http.StatusOK)
			return
		}
		var start, end int64
		if rng := r.Header.Get("Range"); rng == "" {
			start, end = 0, size-1
			w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
			w.WriteHeader(http.StatusOK)
		} else {
			fmt.Sscanf(rng, "bytes=%d-%d", &start, &end)
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
			w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
			w.Header().Set("ETag", etag)
			w.WriteHeader(http.StatusPartialContent)
		}
		buf := make([]byte, 64<<10)
		pos := start
		for pos <= end {
			n := int64(len(buf))
			if remain := end - pos + 1; remain < n {
				n = remain
			}
			mu.Lock()
			now := time.Now()
			if next.Before(now) {
				next = now
			}
			next = next.Add(chunkInterval)
			wake := next
			mu.Unlock()
			time.Sleep(time.Until(wake))
			if _, err := w.Write(buf[:n]); err != nil {
				return
			}
			pos += n
		}
	}))
}

// runP2SP drives one Download with a pool and returns elapsed + last snapshot.
func runP2SP(t *testing.T, urls []string, size int64, pool *multiuri.Pool, timeout time.Duration, onTick func(Bitmap)) (time.Duration, Bitmap) {
	t.Helper()
	dir := t.TempDir()
	dst := filepath.Join(dir, "out.bin")
	probe := &ProbeResult{TotalSize: size, AcceptRanges: true}
	segs := NewSegments(size, InitialSegs)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	client := multiSourceClient(InitialSegs)
	var last Bitmap
	wrapped := func(bm Bitmap) {
		last = bm
		if onTick != nil {
			onTick(bm)
		}
	}
	begin := time.Now()
	opts := []DownloadOption{WithPool(pool)}
	if err := Download(ctx, urls[0], dst, probe, segs, "", "", client, wrapped, opts...); err != nil {
		t.Fatalf("p2sp download failed: %v", err)
	}
	el := time.Since(begin)
	if fi, err := os.Stat(dst); err != nil || fi.Size() != size {
		t.Fatalf("output size wrong: %v %v", err, fi)
	}
	return el, last
}

// TestMultiSourceAggregation: 3 equal mirrors (each ~13MB/s shared) must
// beat a single mirror by ≥1.8× (acceptance: ≥ fastest single source ×1.8).
func TestMultiSourceAggregation(t *testing.T) {
	tuneFastTest(t)
	size := int64(64 << 20)
	mk := func(n int) ([]string, []*httptest.Server, *multiuri.Pool) {
		var urls []string
		var srvs []*httptest.Server
		for i := 0; i < n; i++ {
			srv := rateMirror(t, 5*time.Millisecond, fmt.Sprintf(`"mirror-%d"`, i), size)
			srvs = append(srvs, srv)
			urls = append(urls, srv.URL)
		}
		return urls, srvs, multiuri.NewPool(urls)
	}

	urls1, srvs1, pool1 := mk(1)
	for _, s := range srvs1 {
		defer s.Close()
	}
	tSingle, _ := runP2SP(t, urls1, size, pool1, 120*time.Second, nil)

	urls3, srvs3, pool3 := mk(3)
	for _, s := range srvs3 {
		defer s.Close()
	}
	tMulti, _ := runP2SP(t, urls3, size, pool3, 120*time.Second, nil)

	ratio := tSingle.Seconds() / tMulti.Seconds()
	t.Logf("single mirror: %v, 3 mirrors: %v, speedup %.2fx", tSingle, tMulti, ratio)
	if ratio < 1.8 {
		t.Fatalf("acceptance ≥1.8x not met: %.2fx (single=%v multi=%v)", ratio, tSingle, tMulti)
	}
}

// TestKillSourceFailover: close one mirror mid-task; the task must finish
// on the surviving mirrors.
func TestKillSourceFailover(t *testing.T) {
	tuneFastTest(t)
	size := int64(32 << 20)
	var srvs []*httptest.Server
	var urls []string
	for i := 0; i < 3; i++ {
		srv := rateMirror(t, 20*time.Millisecond, fmt.Sprintf(`"m-%d"`, i), size)
		srvs = append(srvs, srv)
		urls = append(urls, srv.URL)
	}
	defer srvs[1].Close()
	defer srvs[2].Close()
	pool := multiuri.NewPool(urls)

	// pull the anchor mirror out from under the running download
	time.AfterFunc(600*time.Millisecond, func() { srvs[0].Close() })

	el, snap := runP2SP(t, urls, size, pool, 120*time.Second, nil)
	if el <= 0 {
		t.Fatal("no duration")
	}
	for _, s := range snap.Segments {
		if s.Done < s.End-s.Start+1 {
			t.Fatalf("segment %d incomplete after source loss", s.ID)
		}
	}
	t.Logf("kill-source run finished in %v, %d segments", el, len(snap.Segments))
}

// TestETagMismatchBackupOnly: a mirror with a different ETag must never be
// mixed in parallel (③); after the anchor dies the task still completes via
// failover and the file stays intact.
func TestETagMismatchBackupOnly(t *testing.T) {
	tuneFastTest(t)
	size := int64(16 << 20)
	srvA := rateMirror(t, 2*time.Millisecond, `"anchor-etag"`, size)
	defer srvA.Close()
	srvB := rateMirror(t, 2*time.Millisecond, `"different-etag"`, size)
	defer srvB.Close()
	urls := []string{srvA.URL, srvB.URL}
	pool := multiuri.NewPool(urls)

	// anchor like scheduler.runTask: probe both, mark the mismatch as backup
	client := NewHTTPClient(false)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, u := range urls {
		pr, err := Probe(ctx, u, client)
		if err != nil {
			t.Fatalf("probe %s: %v", u, err)
		}
		pool.SetProbe(u, pr.ETag, pr.TotalSize)
	}
	if pool.BackupOnly(srvB.URL) {
		t.Fatal("flag must not be set before MarkBackup")
	}
	pool.MarkBackup(srvB.URL)

	var anchorAlive atomic.Bool
	anchorAlive.Store(true)
	time.AfterFunc(700*time.Millisecond, func() {
		anchorAlive.Store(false)
		srvA.Close()
	})
	var mixed atomic.Bool
	el, snap := runP2SP(t, urls, size, pool, 120*time.Second, func(bm Bitmap) {
		if anchorAlive.Load() {
			for _, s := range bm.Segments {
				if s.SourceURL == srvB.URL {
					mixed.Store(true)
				}
			}
		}
	})
	if mixed.Load() {
		t.Fatal("ETag-mismatched mirror must not be mixed in parallel")
	}
	for _, s := range snap.Segments {
		if s.Done < s.End-s.Start+1 {
			t.Fatalf("segment %d incomplete after anchor loss", s.ID)
		}
	}
	t.Logf("etag-mismatch failover finished in %v", el)
}

// TestOldBitmapCompatResume (④): a pre-P4 bitmap (no version, no
// SourceURL bindings) must resume cleanly under the multi-source dispatcher.
func TestOldBitmapCompatResume(t *testing.T) {
	tuneFastTest(t)
	size := int64(16 << 20)
	srv := rateMirror(t, 1*time.Millisecond, `"legacy"`, size)
	defer srv.Close()

	dir := t.TempDir()
	dst := filepath.Join(dir, "out.bin")
	// simulate an old persisted bitmap: partially done, no SourceURL
	segs := NewSegments(size, InitialSegs)
	for i := range segs {
		segs[i].Done = 1 << 20 // 1MB into each legacy segment
	}
	probe := &ProbeResult{TotalSize: size, AcceptRanges: true}
	if !ValidateResume(probe, Bitmap{Segments: segs}, "", "") {
		t.Fatal("legacy bitmap must validate")
	}
	pool := multiuri.NewPool([]string{srv.URL})
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := Download(ctx, srv.URL, dst, probe, segs, "", "", multiSourceClient(InitialSegs),
		func(bm Bitmap) {}, WithPool(pool)); err != nil {
		t.Fatalf("legacy resume failed: %v", err)
	}
	if fi, err := os.Stat(dst); err != nil || fi.Size() != size {
		t.Fatalf("output size wrong: %v %v", err, fi)
	}
}
