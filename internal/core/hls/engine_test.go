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

	// 第一轮：中途暂停
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Download(ctx, srv.URL+"/pl.m3u8", dst, Options{}) }()
	time.Sleep(150 * time.Millisecond)
	cancel()
	if err := <-done; err != context.Canceled {
		t.Fatalf("pause err = %v", err)
	}
	parts := dst + ".hlsparts"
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
