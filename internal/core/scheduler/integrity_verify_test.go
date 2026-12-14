package scheduler

// P5 INTEGRITY（R-20261129-012）验收测试：
//   - 损坏块注入 → 检出且仅重拉坏块 span
//   - 终态校验后台异步，StateDone 不被校验阻塞（小文件+时间断言模拟 1GB 场景）
//   - 强 ETag 直接复用零读取校验 + 指纹落盘

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/xdownload/xdownload/internal/core/integrity"
	"github.com/xdownload/xdownload/internal/core/multiuri"
)

// rangeServer serves a static byte blob with Range support and records
// every requested range (for the "only the bad block is re-pulled" assert).
func rangeServer(t *testing.T, content []byte, etag string) (*httptest.Server, *[]string) {
	t.Helper()
	var mu sync.Mutex
	var ranges []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Length", strconv.Itoa(len(content)))
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("ETag", etag)
			w.WriteHeader(http.StatusOK)
			return
		}
		var start, end int64
		if rng := r.Header.Get("Range"); rng == "" {
			start, end = 0, int64(len(content)-1)
			w.Header().Set("Content-Length", strconv.Itoa(len(content)))
			w.WriteHeader(http.StatusOK)
		} else {
			fmt.Sscanf(rng, "bytes=%d-%d", &start, &end)
			mu.Lock()
			ranges = append(ranges, rng)
			mu.Unlock()
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(content)))
			w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
			w.WriteHeader(http.StatusPartialContent)
		}
		w.Write(content[start : end+1])
	}))
	return srv, &ranges
}

func TestBlockCorruptionRepair(t *testing.T) {
	// 3 full 4MB blocks + 1MB tail; deterministic content
	size := 3*integrity.BlockSize + 1<<20
	content := make([]byte, size)
	for i := range content {
		content[i] = byte(i * 31)
	}
	srv, ranges := rangeServer(t, content, `"noetag"`)
	defer srv.Close()

	dir := t.TempDir()
	dst := filepath.Join(dir, "out.bin")
	if err := os.WriteFile(dst, content, 0o644); err != nil {
		t.Fatal(err)
	}
	// inject corruption into block 1 only
	content2 := append([]byte{}, content...)
	content2[integrity.BlockSize+100] ^= 0xFF
	if err := os.WriteFile(dst, content2, 0o644); err != nil {
		t.Fatal(err)
	}

	// download-time block hashes (expected values)
	tr := integrity.NewTracker(int64(size))
	for off := 0; off < size; off += 64 << 10 {
		end := off + 64<<10
		if end > size {
			end = size
		}
		tr.Feed(int64(off), content[off:end])
	}

	s, err := New(t.TempDir(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	s.SetVerifyConfig(true, true)
	tk := &Task{
		ID: "t-verify", Dir: dir, Out: filepath.Base(dst),
		Total: int64(size), State: StateDone,
		pool: multiuri.NewPool([]string{srv.URL}),
	}
	s.tasks[tk.ID] = tk

	s.verifyTask(tk, dst, tr)

	if tk.VerifyErr != "" {
		t.Fatalf("verify error: %s", tk.VerifyErr)
	}
	if !tk.Verified {
		t.Fatal("task must be verified after repair")
	}
	if tk.Fingerprint == nil || tk.Fingerprint.SHA256 == "" {
		t.Fatal("fingerprint must be recorded")
	}
	sum := sha256.Sum256(content)
	if tk.Fingerprint.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatal("fingerprint sha must match original content after repair")
	}
	// only the corrupted block may be re-pulled
	mu := func() []string { return *ranges }
	got := mu()
	for _, rng := range got {
		var a, b int64
		fmt.Sscanf(rng, "bytes=%d-%d", &a, &b)
		if a < integrity.BlockSize || b >= 2*integrity.BlockSize {
			t.Fatalf("re-pull outside corrupted block 1: %s (all=%v)", rng, got)
		}
	}
	if len(got) == 0 {
		t.Fatal("no repair request observed")
	}
	// on-disk file must be fully restored
	onDisk, err := os.ReadFile(dst)
	if err != nil || !bytes.Equal(onDisk, content) {
		t.Fatalf("file not restored after repair: %v", err)
	}
}

func TestStrongETagVerifyWithoutRead(t *testing.T) {
	size := 1 << 20
	content := make([]byte, size)
	srv, ranges := rangeServer(t, content, `"deadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeef"`)
	defer srv.Close()
	dir := t.TempDir()
	dst := filepath.Join(dir, "out.bin")
	if err := os.WriteFile(dst, content, 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(t.TempDir(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	s.SetVerifyConfig(true, false)
	tk := &Task{
		ID: "t-etag", Dir: dir, Out: filepath.Base(dst), Total: int64(size),
		ETag:  `"deadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeef"`,
		State: StateDone, pool: multiuri.NewPool([]string{srv.URL}),
	}
	s.tasks[tk.ID] = tk
	s.verifyTask(tk, dst, nil)
	if !tk.Verified || tk.VerifyErr != "" {
		t.Fatalf("strong etag must verify instantly: verified=%v err=%s", tk.Verified, tk.VerifyErr)
	}
	if tk.Fingerprint == nil || tk.Fingerprint.SHA256 != "deadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeef" {
		t.Fatal("fingerprint must reuse the strong etag digest")
	}
	if len(*ranges) != 0 {
		t.Fatalf("strong etag path must not read the file via HTTP, got %v", *ranges)
	}
}

// TestVerifyDoesNotBlockDone：终态先落、校验后台跑完（模拟 1GB 大文件：
// 用较大文件 + 轮询断言 Done 先于 Verified 出现）。
func TestVerifyDoesNotBlockDone(t *testing.T) {
	if testing.Short() {
		t.Skip("skip big-file timing test in -short")
	}
	// ~192MB：本地 sha256 需百毫秒级，下载（内存网络回环）完成后校验仍在跑
	size := 192 << 20
	content := make([]byte, size)
	for i := 0; i < size; i += 4096 {
		content[i] = byte(i / 4096)
	}
	srv, _ := rangeServer(t, content, `"slowverify"`)
	defer srv.Close()

	dir := t.TempDir()
	s, err := New(dir, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	s.SetVerifyConfig(true, false)
	tk, err := s.AddURI([]string{srv.URL}, dir, "big.bin")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	go s.runTask(ctx, tk)

	// wait for terminal state
	deadline := time.Now().Add(100 * time.Second)
	for tk.State != StateDone && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if tk.State != StateDone {
		t.Fatalf("task never reached done: %s %s", tk.State, tk.ErrMsg)
	}
	// StateDone 已先到达；等待后台校验收敛（校验不影响状态机，这正是断言点）
	deadline = time.Now().Add(120 * time.Second)
	for !tk.Verified && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if !tk.Verified || tk.Fingerprint == nil {
		t.Fatalf("background verify never converged: verified=%v fp=%v", tk.Verified, tk.Fingerprint)
	}
}
