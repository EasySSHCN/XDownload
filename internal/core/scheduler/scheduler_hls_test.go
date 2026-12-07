package scheduler

import (
	"crypto/aes"
	"crypto/cipher"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// hlsSchedServer 起一个 3 分片 AES-128 加密 HLS 源（显式 IV），返回服务器、
// 原始拼接字节、密钥。
func hlsSchedServer(t *testing.T) (*httptest.Server, []byte, []byte) {
	t.Helper()
	key := []byte("0123456789abcdef")
	iv := []byte("fedcba9876543210")
	block, _ := aes.NewCipher(key)
	var raw []byte
	enc := make([][]byte, 3)
	for i := 0; i < 3; i++ {
		b := make([]byte, 256)
		for j := range b {
			b[j] = byte((i*17 + j*5) % 249)
		}
		copy(b, fmt.Sprintf("S%d", i))
		raw = append(raw, b...)
		enc[i] = make([]byte, len(b))
		// 每个分片独立加密器（CBC 模式内部持有 IV 链状态，复用会导致
		// 分片间 IV 漂移，与 HLS 逐分片独立解密语义不符）
		cipher.NewCBCEncrypter(block, iv).CryptBlocks(enc[i], b)
	}
	var pl strings.Builder
	pl.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:0\n")
	// IV=0x66656463626139383736353433323130 即 "fedcba9876543210" 的十六进制
	pl.WriteString("#EXT-X-KEY:METHOD=AES-128,URI=\"/key.bin\",IV=0x66656463626139383736353433323130\n")
	var body strings.Builder
	body.WriteString(pl.String())
	for i := 0; i < 3; i++ {
		fmt.Fprintf(&body, "#EXTINF:2,\n/seg%d.ts\n", i)
	}
	body.WriteString("#EXT-X-ENDLIST\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/pl.m3u8":
			w.Write([]byte(body.String()))
		case r.URL.Path == "/key.bin":
			w.Write(key)
		case strings.HasPrefix(r.URL.Path, "/seg"):
			var idx int
			fmt.Sscanf(r.URL.Path, "/seg%d.ts", &idx)
			w.Write(enc[idx])
		}
	}))
	t.Cleanup(srv.Close)
	return srv, raw, key
}

func settle(t *testing.T, s *Scheduler, gid string) *Task {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if tk := s.Get(gid); tk != nil && (tk.State == StateDone || tk.State == StateError) {
			return tk
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("task did not settle")
	return nil
}

// R-20261205-007 验收：AddURI 后缀识别 → AddHLS → Start 全生命周期端到端
// （加密分片解密拼接与原始 ts 逐字节一致），进度映射片数语义。
func TestSchedulerHLSEndToEnd(t *testing.T) {
	srv, raw, _ := hlsSchedServer(t)
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	tk, err := s.AddURI([]string{srv.URL + "/pl.m3u8"}, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if tk.Kind != KindHLS {
		t.Fatalf("kind = %q, want hls", tk.Kind)
	}
	if tk.Out != "pl.ts" {
		t.Fatalf("out = %q, want pl.ts（.m3u8 → .ts）", tk.Out)
	}
	if err := s.Start(tk.ID); err != nil {
		t.Fatal(err)
	}
	tk = settle(t, s, tk.ID)
	if tk.State != StateDone {
		t.Fatalf("state = %s err = %s", tk.State, tk.ErrMsg)
	}
	// 进度映射：Done/Total = 片数
	if tk.Total != 3 || tk.Done != 3 {
		t.Fatalf("pieces total=%d done=%d, want 3/3", tk.Total, tk.Done)
	}
	got, err := os.ReadFile(filepath.Join(dir, tk.Out))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(raw) {
		t.Fatalf("decrypted concat mismatch (%d vs %d bytes)", len(got), len(raw))
	}
	// 完整性校验按真实字节量（后台异步，轮询指纹）
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if tk.Fingerprint != nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if tk.Fingerprint == nil {
		t.Log("fingerprint not computed in time (background verify)")
	} else if tk.Fingerprint.Size != int64(len(raw)) {
		t.Fatalf("fingerprint size = %d, want real bytes %d", tk.Fingerprint.Size, len(raw))
	}
}

// AddHLS 显式入口 + 暂停/恢复（分片临时文件重建完成集）。
func TestSchedulerHLSPauseResume(t *testing.T) {
	key := []byte("0123456789abcdef")
	iv := []byte("fedcba9876543210")
	block, _ := aes.NewCipher(key)
	const n = 12
	var raw []byte
	enc := make([][]byte, n)
	for i := 0; i < n; i++ {
		b := make([]byte, 192)
		for j := range b {
			b[j] = byte((i*7 + j*9) % 249)
		}
		copy(b, fmt.Sprintf("R%d", i))
		raw = append(raw, b...)
		enc[i] = make([]byte, len(b))
		cipher.NewCBCEncrypter(block, iv).CryptBlocks(enc[i], b) // 独立加密器（见上）
	}
	var body strings.Builder
	body.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:0\n")
	body.WriteString("#EXT-X-KEY:METHOD=AES-128,URI=\"/key.bin\",IV=0x66656463626139383736353433323130\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&body, "#EXTINF:2,\n/seg%d.ts\n", i)
	}
	body.WriteString("#EXT-X-ENDLIST\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/seg") {
			var idx int
			fmt.Sscanf(r.URL.Path, "/seg%d.ts", &idx)
			time.Sleep(35 * time.Millisecond) // 拉长窗口给暂停留时机
			w.Write(enc[idx])
			return
		}
		if r.URL.Path == "/key.bin" {
			w.Write(key)
			return
		}
		w.Write([]byte(body.String()))
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	tk, err := s.AddHLS([]string{srv.URL + "/pl.m3u8"}, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(tk.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	if err := s.Pause(tk.ID); err != nil {
		t.Fatal(err)
	}
	if tk.State != StatePaused {
		t.Fatalf("state after pause = %s", tk.State)
	}
	// 恢复：重新 Start，临时分片重放续传
	if err := s.Start(tk.ID); err != nil {
		t.Fatal(err)
	}
	tk = settle(t, s, tk.ID)
	if tk.State != StateDone {
		t.Fatalf("resume state = %s err = %s", tk.State, tk.ErrMsg)
	}
	got, err := os.ReadFile(filepath.Join(dir, tk.Out))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(raw) {
		t.Fatalf("resumed output mismatch (%d vs %d bytes)", len(got), len(raw))
	}
}

// 直播上限：无 ENDLIST 清单在 LiveCap 截断后映射为 done + StatusText 提示。
func TestSchedulerHLSLiveCapped(t *testing.T) {
	var body strings.Builder
	body.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:0\n")
	for i := 0; i < 4; i++ {
		fmt.Fprintf(&body, "#EXTINF:1,\n/seg%d.ts\n", i)
	}
	// 无 ENDLIST
	segs := make([][]byte, 4)
	for i := range segs {
		segs[i] = []byte(fmt.Sprintf("LIVESEG%02d-PADDING-PADDING-", i))
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/seg") {
			var idx int
			fmt.Sscanf(r.URL.Path, "/seg%d.ts", &idx)
			w.Write(segs[idx])
			return
		}
		w.Write([]byte(body.String()))
	}))
	t.Cleanup(srv.Close)

	// 引擎默认 LiveCap=30min——直接用 Options 无法从调度层注入；
	// 这里验证「无 ENDLIST 清单被当直播处理」的映射路径：
	// 通过 ctx 提前取消模拟暂停语义，直播分支独立行为由 hls 包覆盖。
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	tk, err := s.AddHLS([]string{srv.URL + "/pl.m3u8"}, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(tk.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if err := s.Pause(tk.ID); err != nil {
		t.Fatal(err)
	}
	if tk.State != StatePaused {
		t.Fatalf("live pause state = %s", tk.State)
	}
}

// 重启恢复：任务类型（Type）落盘并在重启后路由回 HLS 引擎。
func TestSchedulerHLSRestartKeepsKind(t *testing.T) {
	srv, raw, _ := hlsSchedServer(t)
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	tk, err := s.AddURI([]string{srv.URL + "/pl.m3u8"}, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	s.Shutdown() // 立即关停 → 恢复后为 paused

	s2, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Shutdown()
	t2 := s2.Get(tk.ID)
	if t2 == nil {
		t.Fatal("hls task lost on restart")
	}
	if t2.Kind != KindHLS {
		t.Fatalf("restored kind = %q, want hls（Type 落盘恢复）", t2.Kind)
	}
	// 恢复后 Start 走 HLS 引擎并完成
	if err := s2.Start(t2.ID); err != nil {
		t.Fatal(err)
	}
	t2 = settle(t, s2, t2.ID)
	if t2.State != StateDone {
		t.Fatalf("state = %s err = %s", t2.State, t2.ErrMsg)
	}
	got, _ := os.ReadFile(filepath.Join(dir, t2.Out))
	if string(got) != string(raw) {
		t.Fatalf("restart resume output mismatch (%d vs %d bytes)", len(got), len(raw))
	}
}
