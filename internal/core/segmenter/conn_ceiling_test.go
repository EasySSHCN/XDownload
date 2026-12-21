package segmenter

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

// E-04 segmenter 连接上限测试夹具：支持 Range 的本地 HTTP 源，记录并发 GET
// 峰值（服务端视角的真实在飞连接数），按块限速以便观察并发重叠。
type e04SegServer struct {
	srv         *httptest.Server
	payload     []byte
	ignoreRange bool
	chunkSleep  time.Duration
	mu          sync.Mutex
	active      int
	peak        int
}

func newE04SegServer(t *testing.T, payload []byte, ignoreRange bool, chunkSleep time.Duration) *e04SegServer {
	t.Helper()
	s := &e04SegServer{payload: payload, ignoreRange: ignoreRange, chunkSleep: chunkSleep}
	s.srv = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *e04SegServer) peakConns() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.peak
}

func (s *e04SegServer) handle(w http.ResponseWriter, r *http.Request) {
	size := int64(len(s.payload))
	if r.Method == http.MethodHead {
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		w.WriteHeader(http.StatusOK)
		return
	}
	s.mu.Lock()
	s.active++
	if s.active > s.peak {
		s.peak = s.active
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.active--
		s.mu.Unlock()
	}()

	start, end := int64(0), size-1
	if rng := r.Header.Get("Range"); rng != "" && !s.ignoreRange {
		if _, err := fmt.Sscanf(rng, "bytes=%d-%d", &start, &end); err != nil {
			http.Error(w, "bad range", http.StatusBadRequest)
			return
		}
		if start < 0 {
			start = 0
		}
		if end >= size {
			end = size - 1
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
		w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
		w.WriteHeader(http.StatusPartialContent)
	} else {
		// 缺省或无 Range 支持：200 全量响应（Range 被忽略，仍从 0 开始）。
		start, end = 0, size-1
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		w.WriteHeader(http.StatusOK)
	}
	const chunk = 32 << 10
	for pos := start; pos <= end; {
		if s.chunkSleep > 0 {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(s.chunkSleep):
			}
		}
		n := int64(chunk)
		if end-pos+1 < n {
			n = end - pos + 1
		}
		if _, err := w.Write(s.payload[pos : pos+n]); err != nil {
			return
		}
		pos += n
	}
}

// e04SegPayload 生成确定性的非零载荷（xorshift32），用于逐字节校验。
func e04SegPayload(size int) []byte {
	p := make([]byte, size)
	x := uint32(0x9e3779b9)
	for i := range p {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		p[i] = byte(x)
	}
	return p
}

// TestConnCeilingNormalized 锁定 WithConnCeiling 的归一规则：0/缺省=32，
// 1..64 原样，>64 夹到 64。
func TestConnCeilingNormalized(t *testing.T) {
	cases := []struct{ in, want int }{
		{0, MaxConns}, {-3, MaxConns}, {1, 1}, {2, 2}, {16, 16},
		{32, MaxConns}, {64, MaxConfigurableConns}, {65, MaxConfigurableConns}, {1000, MaxConfigurableConns},
	}
	for _, c := range cases {
		if got := connCeiling(c.in); got != c.want {
			t.Fatalf("connCeiling(%d) = %d, want %d", c.in, got, c.want)
		}
	}
	if MaxConns != 32 || MaxConfigurableConns != 64 {
		t.Fatalf("constants changed: MaxConns=%d MaxConfigurableConns=%d", MaxConns, MaxConfigurableConns)
	}
}

// TestConnCeilingHonored E-04：WithConnCeiling(1)/(2)/(64)/缺省下服务端并发
// 峰值不超过上限（1/2 要求真实达到该峰值，证明多连接仍可用），最终文件
// 与源载荷逐字节一致；1 路带 SpeedSample 时初始在飞数同样被裁剪。
func TestConnCeilingHonored(t *testing.T) {
	const size = int64(8 << 20)
	payload := e04SegPayload(int(size))
	cases := []struct {
		name     string
		ceiling  int
		speed    float64
		wantPeak int
		maxPeak  int
		passOpts bool
	}{
		{name: "ceiling-1", ceiling: 1, wantPeak: 1, maxPeak: 1, passOpts: true},
		{name: "ceiling-1-speed-sample", ceiling: 1, speed: 10 << 20, wantPeak: 1, maxPeak: 1, passOpts: true},
		{name: "ceiling-2", ceiling: 2, wantPeak: 2, maxPeak: 2, passOpts: true},
		{name: "ceiling-64", ceiling: 64, maxPeak: 64, passOpts: true},
		{name: "default-32", ceiling: 0, maxPeak: 32},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newE04SegServer(t, payload, false, 2*time.Millisecond)
			dst := filepath.Join(t.TempDir(), "out.bin")
			probe := &ProbeResult{TotalSize: size, AcceptRanges: true, SpeedSample: tc.speed}
			segs := NewSegmentsWorkStealing(size, connCeiling(tc.ceiling))
			var opts []DownloadOption
			if tc.passOpts {
				opts = append(opts, WithConnCeiling(tc.ceiling))
			}
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			if err := Download(ctx, srv.srv.URL, dst, probe, segs, "", "", NewHTTPClient(false),
				func(Bitmap) {}, opts...); err != nil {
				t.Fatalf("download failed: %v", err)
			}
			got, err := os.ReadFile(dst)
			if err != nil {
				t.Fatalf("read output: %v", err)
			}
			if !bytes.Equal(got, payload) {
				t.Fatalf("output bytes differ from payload (len=%d)", len(got))
			}
			peak := srv.peakConns()
			if peak > tc.maxPeak {
				t.Fatalf("peak concurrent connections = %d, want <= %d (ceiling=%d)", peak, tc.maxPeak, tc.ceiling)
			}
			if tc.wantPeak > 0 && peak != tc.wantPeak {
				t.Fatalf("peak concurrent connections = %d, want exactly %d (ceiling=%d)", peak, tc.wantPeak, tc.ceiling)
			}
			t.Logf("ceiling=%d peak=%d bytes=%d bytes-ok", tc.ceiling, peak, len(got))
		})
	}
}

// TestConnCeilingServerIgnoresRange E-04：源站无视 Range 一律 200 时，
// 单段任务在 ceiling=2 下仍完整正确落盘。
func TestConnCeilingServerIgnoresRange(t *testing.T) {
	size := 1 << 20
	payload := e04SegPayload(size)
	srv := newE04SegServer(t, payload, true, 0)
	dst := filepath.Join(t.TempDir(), "norange.bin")
	probe := &ProbeResult{TotalSize: int64(size), AcceptRanges: false}
	segs := NewSegments(int64(size), 1)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := Download(ctx, srv.srv.URL, dst, probe, segs, "", "", NewHTTPClient(false),
		func(Bitmap) {}, WithConnCeiling(2)); err != nil {
		t.Fatalf("download failed: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("output differs from payload (len=%d)", len(got))
	}
	if peak := srv.peakConns(); peak != 1 {
		t.Fatalf("single-segment peak = %d, want 1", peak)
	}
}

// TestDownloadConnectionsResume E-04：ceiling=2 下载中取消 → 末次位图可校验
// （ValidateResume）→ 用同一位图续传（Range 206）→ 最终文件逐字节一致。
func TestDownloadConnectionsResume(t *testing.T) {
	const size = int64(16 << 20)
	payload := e04SegPayload(int(size))
	srv := newE04SegServer(t, payload, false, 2*time.Millisecond)
	dst := filepath.Join(t.TempDir(), "resume.bin")
	probe := &ProbeResult{TotalSize: size, AcceptRanges: true}
	segs := NewSegmentsWorkStealing(size, 2)
	client := NewHTTPClient(false)

	ctx1, cancel1 := context.WithCancel(context.Background())
	var mu sync.Mutex
	var saved Bitmap
	gotTick := false
	go func() {
		time.Sleep(120 * time.Millisecond)
		cancel1()
	}()
	err := Download(ctx1, srv.srv.URL, dst, probe, segs, "", "", client, func(bm Bitmap) {
		mu.Lock()
		saved = bm
		gotTick = true
		mu.Unlock()
	}, WithConnCeiling(2))
	cancel1()
	if err == nil {
		t.Fatal("first download unexpectedly completed before cancellation")
	}
	mu.Lock()
	bm, tick := saved, gotTick
	mu.Unlock()
	if !tick {
		t.Fatal("no bitmap snapshot emitted at stop")
	}
	if !ValidateResume(probe, bm, "", "") {
		t.Fatalf("stop bitmap failed ValidateResume: %d segs", len(bm.Segments))
	}
	var partial bool
	for _, s := range bm.Segments {
		if s.Done > 0 {
			partial = true
			break
		}
	}
	if !partial {
		t.Fatal("expected partial progress in stop bitmap before cancellation")
	}

	ctx2, cancel2 := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel2()
	if err := Download(ctx2, srv.srv.URL, dst, probe, bm.Segments, "", "", client,
		func(Bitmap) {}, WithConnCeiling(2)); err != nil {
		t.Fatalf("resume download failed: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read resumed output: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("resumed output differs from payload (len=%d)", len(got))
	}
	if peak := srv.peakConns(); peak > 2 {
		t.Fatalf("resume peak = %d, want <= 2", peak)
	}
}
