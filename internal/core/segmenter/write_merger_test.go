package segmenter

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// ---- mergeRuns 纯函数测试 ----

func pkt(off int64, n int) writePkt {
	b := make([]byte, n)
	return writePkt{segIdx: 0, ci: 0, off: off, buf: &b, n: n}
}

func TestMergeRunsSortAndMerge(t *testing.T) {
	// 0/64K/128K 三包偏移相邻 → 合并为一个 run[0,192KB)；1M 与 2M 各有空洞 → 独立 run
	in := []writePkt{pkt(2 << 20, 64 << 10), pkt(0, 64 << 10), pkt(64 << 10, 64 << 10), pkt(128 << 10, 64 << 10), pkt(1 << 20, 64 << 10)}
	orig := append([]writePkt(nil), in...)
	runs := mergeRuns(in)
	if len(runs) != 3 {
		t.Fatalf("want 3 runs, got %d: %+v", len(runs), runs)
	}
	if runs[0].off != 0 || runs[0].size != int64(3)*(64<<10) || len(runs[0].pkts) != 3 {
		t.Fatalf("run0: off=%d size=%d pkts=%d", runs[0].off, runs[0].size, len(runs[0].pkts))
	}
	if runs[1].off != 1<<20 || runs[1].size != 64<<10 {
		t.Fatalf("run1: off=%d size=%d", runs[1].off, runs[1].size)
	}
	if runs[2].off != 2<<20 || runs[2].size != 64<<10 {
		t.Fatalf("run2: off=%d size=%d", runs[2].off, runs[2].size)
	}
	// 纯函数：输入切片顺序不得被改写
	for i := range orig {
		if in[i].off != orig[i].off {
			t.Fatal("mergeRuns mutated input order")
		}
	}
}

func TestMergeRunsEmpty(t *testing.T) {
	if runs := mergeRuns(nil); runs != nil {
		t.Fatal("empty input must yield nil")
	}
}

// ---- 集成：模式化内容 + 逐出竞态混合场景下的字节级精确校验 ----
// 直接验证 P1-WMERGE 全链路（乱序包 → 排序合并 → Done 记账 → 续传位图）：
// 任何错位/丢失/重复记账都会让文件 SHA-256 与模式期望不符。

const patternMul byte = 251

func patternByte(pos int64) byte { return byte((pos*7 + 13) % 251) }

func patternedServer(t *testing.T, size int64, fastSleep, slowSleep time.Duration) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	seen := map[string]int{}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		tier, ok := seen[r.RemoteAddr]
		if !ok {
			tier = len(seen)
			seen[r.RemoteAddr] = tier
		}
		mu.Unlock()
		var start, end int64
		if rng := r.Header.Get("Range"); rng == "" {
			start, end = 0, size-1
			w.Header().Set("Content-Length", fmt.Sprint(size))
			w.WriteHeader(http.StatusOK)
		} else {
			fmt.Sscanf(rng, "bytes=%d-%d", &start, &end)
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
			w.Header().Set("Content-Length", fmt.Sprint(end-start+1))
			w.WriteHeader(http.StatusPartialContent)
		}
		const step = 64 << 10
		for pos := start; pos <= end; {
			n := int64(step)
			if remain := end - pos + 1; remain < n {
				n = remain
			}
			if tier == 0 {
				time.Sleep(fastSleep)
			} else {
				time.Sleep(slowSleep)
			}
			buf := make([]byte, n)
			for i := int64(0); i < n; i++ {
				buf[i] = patternByte(pos + i)
			}
			if _, err := w.Write(buf); err != nil {
				return
			}
			pos += n
		}
	}))
}

func TestDownloadBytesExactUnderEviction(t *testing.T) {
	tuneFastTest(t)
	size := int64(8 << 20)
	srv := patternedServer(t, size, time.Millisecond, 100*time.Millisecond)
	defer srv.Close()
	client := multiSourceClient(InitialSegs) // 固定 4 连接拓扑触发逐出

	dir := t.TempDir()
	dst := filepath.Join(dir, "pattern.bin")
	probe := &ProbeResult{TotalSize: size, AcceptRanges: true}
	// ×8 工作窃取切片：小片多、重派频繁，最大化乱序/逐出竞态覆盖
	segs := NewSegmentsWorkStealing(size, InitialSegs)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// 期望哈希：流式生成同一模式
	want := sha256.New()
	for pos := int64(0); pos < size; pos += 1 << 20 {
		n := int64(1 << 20)
		if size-pos < n {
			n = size - pos
		}
		for i := int64(0); i < n; i++ {
			want.Write([]byte{patternByte(pos + i)})
		}
	}

	// 有意制造逐出（1 快 3 慢），同时每 tick 快照位图模拟 persist
	if err := Download(ctx, srv.URL, dst, probe, segs, "", "", client,
		func(bm Bitmap) {}, WithConnCeiling(InitialSegs)); err != nil {
		t.Fatalf("download failed: %v", err)
	}
	fi, err := os.Stat(dst)
	if err != nil || fi.Size() != size {
		t.Fatalf("size wrong: %v %v", err, fi)
	}
	f, err := os.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got := sha256.New()
	if _, err := io.Copy(got, f); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Sum(nil), want.Sum(nil)) {
		t.Fatal("file bytes mismatch: write-merge path corrupted data ordering/content")
	}
}

// TestDownloadSmallSingleConn：无逐出、单连接场景的基本正确性（writer 独走）。
func TestDownloadSmallSingleConn(t *testing.T) {
	tuneFastTest(t)
	size := int64(1 << 20)
	srv := patternedServer(t, size, 0, 0)
	defer srv.Close()
	dir := t.TempDir()
	dst := filepath.Join(dir, "small.bin")
	probe := &ProbeResult{TotalSize: size, AcceptRanges: false}
	segs := []Segment{{ID: 0, Start: 0, End: size - 1, Conn: -1}}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := Download(ctx, srv.URL, dst, probe, segs, "", "", NewHTTPClient(false), func(bm Bitmap) {}); err != nil {
		t.Fatalf("download failed: %v", err)
	}
	data, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(data)) != size {
		t.Fatalf("size %d want %d", len(data), size)
	}
	for i := int64(0); i < size; i += 4096 {
		if data[i] != patternByte(i) {
			t.Fatalf("byte mismatch at %d", i)
			break
		}
	}
}
