package hls

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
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

// buildHLSFixture 生成 n 个内容可复现的分片（每个 64 字节块带序号前缀，非
// 16 倍数长度模拟真实 TS 无填充），以及整份原始拼接结果。
func buildHLSFixture(n int, segLen int) ([][]byte, []byte) {
	segs := make([][]byte, n)
	var raw []byte
	for i := 0; i < n; i++ {
		b := make([]byte, segLen)
		for j := range b {
			b[j] = byte((i*7 + j*13) % 251)
		}
		copy(b, fmt.Sprintf("SEG%04d", i))
		segs[i] = b
		raw = append(raw, b...)
	}
	return segs, raw
}

func encryptAES(key, iv, plain []byte) []byte {
	block, _ := aes.NewCipher(key)
	mode := cipher.NewCBCEncrypter(block, iv)
	aligned := len(plain) - len(plain)%16
	out := make([]byte, len(plain))
	mode.CryptBlocks(out[:aligned], plain[:aligned])
	copy(out[aligned:], plain[aligned:]) // 尾部非对齐残留原样（TS 无填充）
	return out
}

// serveHLS 起一个本地 HLS 源：playlistURL + key + 分片路由。
func serveHLS(t *testing.T, playlist string, segs [][]byte, key []byte, mime string) *httptest.Server {
	t.Helper()
	mu := &sync.Mutex{}
	hits := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path]++
		mu.Unlock()
		switch {
		case r.URL.Path == "/pl.m3u8" || r.URL.Path == "/live.m3u8" || r.URL.Path == "/master.m3u8":
			if mime != "" {
				w.Header().Set("Content-Type", mime)
			} else {
				w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			}
			w.Write([]byte(playlist))
		case r.URL.Path == "/key.bin":
			w.Write(key)
		case strings.HasPrefix(r.URL.Path, "/seg"):
			var idx int
			fmt.Sscanf(r.URL.Path, "/seg%d.ts", &idx)
			if idx < 0 || idx >= len(segs) {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "video/mp2t")
			w.Write(segs[idx])
		case strings.HasPrefix(r.URL.Path, "/init"):
			w.Write([]byte("FMP4-INIT-HEADER-"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func waitDone(t *testing.T, errCh <-chan error) error {
	t.Helper()
	select {
	case err := <-errCh:
		return err
	case <-time.After(30 * time.Second):
		t.Fatal("download timeout")
		return nil
	}
}

// 验收①：AES-128 加密 m3u8（≥20 分片）端到端——显式 IV 与序列号 IV 两用例，
// 下载解密拼接后与原始 ts 逐字节一致。
func TestDownloadEncryptedExplicitIVAndSeqIV(t *testing.T) {
	for _, tc := range []struct {
		name string
		iv   string
	}{
		{"explicit-iv", "0x9c7db8778570d05c3177c341fd9e6a2b"},
		{"sequence-iv", ""}, // 无 IV 属性 → 媒体序列号 16 字节大端
	} {
		t.Run(tc.name, func(t *testing.T) {
			segs, raw := buildHLSFixture(24, 188*3) // 24 分片，每片 564 字节（非 16 倍数）
			key := []byte("0123456789abcdef")
			enc := make([][]byte, len(segs))
			var ivHex string
			var ivLine string
			if tc.iv != "" {
				ivBytes := make([]byte, 16)
				copy(ivBytes, key) // 任意确定性 IV
				ivHex = fmt.Sprintf("%x", ivBytes)
				ivLine = fmt.Sprintf("#EXT-X-KEY:METHOD=AES-128,URI=\"/key.bin\",IV=0x%s\n", ivHex)
				for i, s := range segs {
					enc[i] = encryptAES(key, ivBytes, s)
				}
			} else {
				ivLine = "#EXT-X-KEY:METHOD=AES-128,URI=\"/key.bin\"\n"
				for i, s := range segs {
					enc[i] = encryptAES(key, seqIV(int64(i)), s)
				}
			}
			var pl strings.Builder
			pl.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:9\n#EXT-X-MEDIA-SEQUENCE:0\n")
			pl.WriteString(ivLine)
			for i := range segs {
				fmt.Fprintf(&pl, "#EXTINF:9.0,\n/seg%d.ts\n", i)
			}
			pl.WriteString("#EXT-X-ENDLIST\n")

			srv := serveHLS(t, pl.String(), enc, key, "")
			dst := filepath.Join(t.TempDir(), "movie.ts")
			errCh := make(chan error, 1)
			go func() {
				errCh <- Download(context.Background(), srv.URL+"/pl.m3u8", dst, Options{})
			}()
			if err := waitDone(t, errCh); err != nil {
				t.Fatalf("download: %v", err)
			}
			got, err := os.ReadFile(dst)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(raw) {
				t.Fatalf("len = %d, want %d", len(got), len(raw))
			}
			for i := range raw {
				if got[i] != raw[i] {
					t.Fatalf("byte %d mismatch: got %02x want %02x", i, got[i], raw[i])
				}
			}
			if _, err := os.Stat(dst + ".hlsparts"); !os.IsNotExist(err) {
				t.Fatal("temp parts dir should be cleaned after VOD finish")
			}
		})
	}
}

// 验收①：明文 m3u8 同链路。
func TestDownloadPlaintext(t *testing.T) {
	segs, raw := buildHLSFixture(21, 500)
	var pl strings.Builder
	pl.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:0\n")
	for i := range segs {
		fmt.Fprintf(&pl, "#EXTINF:2.0,\n/seg%d.ts\n", i)
	}
	pl.WriteString("#EXT-X-ENDLIST\n")
	srv := serveHLS(t, pl.String(), segs, nil, "")
	dst := filepath.Join(t.TempDir(), "plain.ts")
	errCh := make(chan error, 1)
	go func() { errCh <- Download(context.Background(), srv.URL+"/pl.m3u8", dst, Options{}) }()
	if err := waitDone(t, errCh); err != nil {
		t.Fatalf("download: %v", err)
	}
	got, _ := os.ReadFile(dst)
	if string(got) != string(raw) {
		t.Fatalf("plaintext concat mismatch: %d vs %d bytes", len(got), len(raw))
	}
}

// 验收①：EXT-X-MAP（fMP4 init 段）用例。
func TestDownloadFMP4WithMap(t *testing.T) {
	segs, raw := buildHLSFixture(5, 300)
	var pl strings.Builder
	pl.WriteString("#EXTM3U\n#EXT-X-MAP:URI=\"/init.mp4\"\n")
	for i := range segs {
		fmt.Fprintf(&pl, "#EXTINF:2.0,\n/seg%d.ts\n", i)
	}
	pl.WriteString("#EXT-X-ENDLIST\n")
	srv := serveHLS(t, pl.String(), segs, nil, "")
	dst := filepath.Join(t.TempDir(), "f.mp4")
	errCh := make(chan error, 1)
	go func() { errCh <- Download(context.Background(), srv.URL+"/pl.m3u8", dst, Options{}) }()
	if err := waitDone(t, errCh); err != nil {
		t.Fatalf("download: %v", err)
	}
	got, _ := os.ReadFile(dst)
	want := append([]byte("FMP4-INIT-HEADER-"), raw...)
	if string(got) != string(want) {
		t.Fatalf("fMP4 concat mismatch: len %d vs %d", len(got), len(want))
	}
}

// master 清单自动选最高带宽变体。
func TestDownloadMasterPicksHighestBandwidth(t *testing.T) {
	hiSegs, hiRaw := buildHLSFixture(4, 400)
	loSegs, _ := buildHLSFixture(2, 100)
	master := "#EXTM3U\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=500000\nlow.m3u8\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=4000000\nhi.m3u8\n"
	var mediaOf func([][]byte) string
	mediaOf = func(s [][]byte) string {
		var pl strings.Builder
		pl.WriteString("#EXTM3U\n")
		for i := range s {
			fmt.Fprintf(&pl, "#EXTINF:2,\n/seg%d.ts\n", i)
		}
		pl.WriteString("#EXT-X-ENDLIST\n")
		return pl.String()
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/master.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			w.Write([]byte(master))
		case r.URL.Path == "/low.m3u8":
			w.Write([]byte(mediaOf(loSegs)))
		case r.URL.Path == "/hi.m3u8":
			w.Write([]byte(mediaOf(hiSegs)))
		case strings.HasPrefix(r.URL.Path, "/seg"):
			var idx int
			fmt.Sscanf(r.URL.Path, "/seg%d.ts", &idx)
			w.Write(hiSegs[idx])
		}
	}))
	t.Cleanup(srv.Close)

	dst := filepath.Join(t.TempDir(), "master.ts")
	errCh := make(chan error, 1)
	go func() { errCh <- Download(context.Background(), srv.URL+"/master.m3u8", dst, Options{}) }()
	if err := waitDone(t, errCh); err != nil {
		t.Fatalf("download: %v", err)
	}
	got, _ := os.ReadFile(dst)
	if string(got) != string(hiRaw) {
		t.Fatalf("should have picked hi variant (%d vs %d bytes)", len(got), len(hiRaw))
	}
}

// 错误路径：SAMPLE-AES / 非法清单。
func TestDownloadErrorPaths(t *testing.T) {
	seg1, _ := buildHLSFixture(1, 100)
	srv := serveHLS(t, "#EXTM3U\n#EXT-X-KEY:METHOD=SAMPLE-AES,URI=\"/key.bin\"\n#EXTINF:2,\n/seg0.ts\n#EXT-X-ENDLIST\n",
		seg1, nil, "")
	dst := filepath.Join(t.TempDir(), "x.ts")
	err := Download(context.Background(), srv.URL+"/pl.m3u8", dst, Options{})
	if err == nil || !strings.Contains(err.Error(), "SAMPLE-AES 暂不支持") {
		t.Fatalf("SAMPLE-AES err = %v", err)
	}

	// 非 m3u8 内容（HTML 404 页）
	srv2 := serveHLS(t, "", nil, nil, "text/html")
	// serveHLS 只对 /pl.m3u8 返回 playlist 内容——这里返回空串模拟错误；
	// 再挂一个显式 HTML 端点更直接：
	htmlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("<html><body>not a playlist</body></html>"))
	}))
	defer htmlSrv.Close()
	err = Download(context.Background(), htmlSrv.URL+"/x", filepath.Join(t.TempDir(), "y.ts"), Options{})
	if err == nil || !strings.Contains(err.Error(), "#EXTM3U") {
		t.Fatalf("invalid playlist err = %v", err)
	}
	_ = srv2
}

// 直播（无 ENDLIST）：达到录制上限截断正常收尾（ErrLiveCapped），输出为已
// 录得的分片拼接。
func TestDownloadLiveCap(t *testing.T) {
	segs, _ := buildHLSFixture(6, 200)
	var pl strings.Builder
	pl.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:0\n")
	for i := range segs {
		fmt.Fprintf(&pl, "#EXTINF:1.0,\n/seg%d.ts\n", i)
	}
	// 无 #EXT-X-ENDLIST → 直播
	srv := serveHLS(t, pl.String(), segs, nil, "")
	dst := filepath.Join(t.TempDir(), "live.ts")
	errCh := make(chan error, 1)
	go func() {
		errCh <- Download(context.Background(), srv.URL+"/live.m3u8", dst, Options{LiveCap: 300 * time.Millisecond})
	}()
	err := waitDone(t, errCh)
	if err != ErrLiveCapped {
		t.Fatalf("live cap err = %v, want ErrLiveCapped", err)
	}
	got, _ := os.ReadFile(dst)
	if len(got) == 0 {
		t.Fatal("live recording produced no output")
	}
	// 前 6 个分片都已录得 → 输出 = 全量拼接
	_, raw := buildHLSFixture(6, 200)
	if string(got) != string(raw) {
		t.Fatalf("live output = %d bytes, want %d", len(got), len(raw))
	}
}

// 暂停/恢复：ctx 取消保留分片临时文件；同一 dst 重跑从临时分片重放续传。
func TestDownloadPauseResume(t *testing.T) {
	segs, raw := buildHLSFixture(16, 400)
	var pl strings.Builder
	pl.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:0\n")
	for i := range segs {
		fmt.Fprintf(&pl, "#EXTINF:2,\n/seg%d.ts\n", i)
	}
	pl.WriteString("#EXT-X-ENDLIST\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/seg") {
			var idx int
			fmt.Sscanf(r.URL.Path, "/seg%d.ts", &idx)
			time.Sleep(40 * time.Millisecond) // 拉长窗口给暂停留时机
			w.Write(segs[idx])
			return
		}
		w.Write([]byte(pl.String()))
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	dst := filepath.Join(dir, "resume.ts")

	// 第一轮：等首个分片落盘后再暂停（确定性窗口——满载下固定 sleep 暂停可能
	// 早于首分片完成 → 空目录误报，或晚于完成 → 非暂停返回；首分片完成与
	// 全部完成之间必有窗口）。
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Download(ctx, srv.URL+"/pl.m3u8", dst, Options{}) }()
	parts := dst + ".hlsparts"
	deadline := time.Now().Add(10 * time.Second)
	for countFiles(parts) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("no segment temp file appeared within 10s")
		}
		select {
		case err := <-done:
			t.Fatalf("download finished before pause window (err=%v)", err)
		default:
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != context.Canceled {
		t.Fatalf("pause err = %v", err)
	}
	if n := countFiles(parts); n == 0 {
		t.Fatal("pause should keep segment temp files")
	}

	// 第二轮：恢复（同 dst，重放已完成分片后补齐）
	done2 := make(chan error, 1)
	go func() { done2 <- Download(context.Background(), srv.URL+"/pl.m3u8", dst, Options{}) }()
	if err := waitDone(t, done2); err != nil {
		t.Fatalf("resume: %v", err)
	}
	got, _ := os.ReadFile(dst)
	if string(got) != string(raw) {
		t.Fatalf("resumed output mismatch: %d vs %d bytes", len(got), len(raw))
	}
	if _, err := os.Stat(parts); !os.IsNotExist(err) {
		t.Fatal("temp dir should be cleaned after final success")
	}
}

// 分片失败重试路径：分片 404 → 指数退避重试后报错。
func TestDownloadSegmentFailure(t *testing.T) {
	pl := "#EXTM3U\n#EXTINF:2,\n/seg0.ts\n#EXT-X-ENDLIST\n"
	srv := serveHLS(t, pl, nil, nil, "") // /seg0.ts 不在 fixtures → 404
	dst := filepath.Join(t.TempDir(), "fail.ts")
	err := Download(context.Background(), srv.URL+"/pl.m3u8", dst, Options{Retries: 1})
	if err == nil || !strings.Contains(err.Error(), "segment #0") {
		t.Fatalf("segment failure err = %v", err)
	}
}

func countFiles(dir string) int {
	es, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range es {
		if !e.IsDir() {
			n++
		}
	}
	return n
}

// progressSnap 单次进度回调快照。
type progressSnap struct {
	done, total int
	bytesDone   int64
	bytesTotal  int64
}

// R-20261207-012 回归：OnProgress 字节口径。
// ① 无 BYTERANGE 明文 VOD：终态回调 bytesDone==bytesTotal==拼接总长（与
// integrity 尺寸同口径）；全程 bytesDone 单调不减、bytesTotal ≥ bytesDone。
// ② EXT-X-BYTERANGE：分片尺寸前置已知——自首个回调起 bytesTotal 即等于
// 分片总字节（bytesDone+pendingKnown），收尾收敛于拼接总长。
func TestDownloadByteMetrics(t *testing.T) {
	collect := func(t *testing.T, srv *httptest.Server, playlist string, dst string) []progressSnap {
		t.Helper()
		var mu sync.Mutex
		var snaps []progressSnap
		errCh := make(chan error, 1)
		go func() {
			errCh <- Download(context.Background(), srv.URL+playlist, dst, Options{
				Concurrency: 2,
				OnProgress: func(done, total int, bd, bt int64) {
					mu.Lock()
					snaps = append(snaps, progressSnap{done, total, bd, bt})
					mu.Unlock()
				},
			})
		}()
		if err := waitDone(t, errCh); err != nil {
			t.Fatalf("download: %v", err)
		}
		mu.Lock()
		defer mu.Unlock()
		return snaps
	}

	// ① 无 BYTERANGE
	segs, raw := buildHLSFixture(3, 400)
	var pl strings.Builder
	pl.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:0\n")
	for i := range segs {
		fmt.Fprintf(&pl, "#EXTINF:2,\n/seg%d.ts\n", i)
	}
	pl.WriteString("#EXT-X-ENDLIST\n")
	srv := serveHLS(t, pl.String(), segs, nil, "")
	snaps := collect(t, srv, "/pl.m3u8", filepath.Join(t.TempDir(), "bm1.ts"))
	if len(snaps) == 0 {
		t.Fatal("no progress callbacks")
	}
	last := snaps[len(snaps)-1]
	if last.bytesDone != int64(len(raw)) || last.bytesTotal != int64(len(raw)) {
		t.Fatalf("final bytes done=%d total=%d, want %d/%d（拼接总长）",
			last.bytesDone, last.bytesTotal, len(raw), len(raw))
	}
	prev := int64(-1)
	for i, s := range snaps {
		if s.bytesDone < prev {
			t.Fatalf("cb#%d: bytesDone regressed %d < %d", i, s.bytesDone, prev)
		}
		if s.bytesTotal < s.bytesDone {
			t.Fatalf("cb#%d: bytesTotal %d < bytesDone %d", i, s.bytesTotal, s.bytesDone)
		}
		prev = s.bytesDone
	}

	// ② EXT-X-BYTERANGE（尺寸前置已知）：同一 600B 可字节寻址资源，
	// 两个 300B 区间（@0 与 @300）——服务端不支持 Range 时引擎按 200 全量
	// 取回后自行切片（sliceRange）。
	bsegs, braw := buildHLSFixture(2, 300)
	var byteRes []byte
	byteRes = append(byteRes, bsegs[0]...)
	byteRes = append(byteRes, bsegs[1]...)
	byrPl := "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:0\n" +
		"#EXTINF:2,\n#EXT-X-BYTERANGE:300@0\n/byte.ts\n" +
		"#EXTINF:2,\n#EXT-X-BYTERANGE:300@300\n/byte.ts\n#EXT-X-ENDLIST\n"
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/byr.m3u8":
			w.Write([]byte(byrPl))
		case "/byte.ts":
			// 仅第二区间慢速返回：确定性留出「分片0已写盘、分片1仍 pending」窗口
			if r.Header.Get("Range") == "bytes=300-599" {
				time.Sleep(80 * time.Millisecond)
			}
			w.Write(byteRes)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv2.Close)
	snaps2 := collect(t, srv2, "/byr.m3u8", filepath.Join(t.TempDir(), "bm2.ts"))
	if len(snaps2) == 0 {
		t.Fatal("no byterange progress callbacks")
	}
	// 前置已知不变式：至少存在一个「未完成且 bytesTotal==分片总字节」的
	// 回调（BYTERANGE 尺寸前置可见）；bytesTotal 全程 ≤ 真实总字节；
	// 终态回调 bytesDone==bytesTotal==拼接总长。
	//（注：分片「取回完成→写盘完成」窗口内该分片既非 pending 也未计入
	// bytesDone，bytesTotal 会短暂回落为 bytesDone——口径定义如此。）
	knownUpfront := false
	prevBd := int64(-1)
	for i, s := range snaps2 {
		if s.bytesTotal > int64(len(braw)) {
			t.Fatalf("byterange cb#%d: bytesTotal = %d exceeds true total %d", i, s.bytesTotal, len(braw))
		}
		if s.bytesDone < prevBd {
			t.Fatalf("byterange cb#%d: bytesDone regressed %d < %d", i, s.bytesDone, prevBd)
		}
		prevBd = s.bytesDone
		if s.bytesDone < int64(len(braw)) && s.bytesTotal == int64(len(braw)) {
			knownUpfront = true
		}
	}
	if !knownUpfront {
		t.Fatalf("byterange: no incomplete callback with bytesTotal=%d（分片总字节前置已知未体现）", len(braw))
	}
	if last2 := snaps2[len(snaps2)-1]; last2.bytesDone != int64(len(braw)) || last2.bytesTotal != int64(len(braw)) {
		t.Fatalf("byterange final done=%d total=%d, want %d/%d",
			last2.bytesDone, last2.bytesTotal, len(braw), len(braw))
	}
}
