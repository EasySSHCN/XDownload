package fsutil

// fsutil_test.go —— R-20261207-011 加固④⑤回归线：
// 保留设备名/末尾点空格判定（validateOut 与 validExtID 共用裁定）；
// 删除有界重试核（注入驱动：重试次数、NotExist 短路、最终失败透传）；
// 终审修订回归线：目录目标短路不重试、真实句柄竞争下重试删除成功。

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"
)

func TestIsWindowsReservedName(t *testing.T) {
	for _, bad := range []string{
		"CON", "con", "Con", "NUL", "nul.txt", "CON.txt", "Com1", "COM9",
		"lpt3.bar", "PRN", "AUX",
	} {
		if !IsWindowsReservedName(bad) {
			t.Errorf("IsWindowsReservedName(%q) = false，应命中保留名", bad)
		}
	}
	for _, ok := range []string{
		"movie.mp4", "conmovie.mp4", "a.b.c.bin", "console.log", "ultra.mkv",
		"", ".hidden", ".con", // 主名为空 → 不命中
	} {
		if IsWindowsReservedName(ok) {
			t.Errorf("IsWindowsReservedName(%q) = true，应放行", ok)
		}
	}
}

// errSharingViolation 模拟 Windows 句柄竞争错误（fixture：重试核对任意非
// NotExist 错误退避重试，跨平台无需真实 errno 32）。
var errSharingViolation = errors.New("sharing violation (fixture)")

func TestHasWindowsProhibitedTail(t *testing.T) {
	for _, bad := range []string{"name.", "name ", "中文名."} {
		if !HasWindowsProhibitedTail(bad) {
			t.Errorf("HasWindowsProhibitedTail(%q) = false，应拒绝", bad)
		}
	}
	for _, ok := range []string{"name.txt", "a.b", "名字 v2", "my list.m3u8"} {
		if HasWindowsProhibitedTail(ok) {
			t.Errorf("HasWindowsProhibitedTail(%q) = true，应放行", ok)
		}
	}
}

// TestRemoveBoundedRetryLoop 注入驱动重试核：前 3 次持句柄失败（模拟
// sharing violation），第 4 次成功——证明有界重试覆盖句柄竞争窗口。
func TestRemoveBoundedRetryLoop(t *testing.T) {
	attempts := 0
	remove := func(string) error {
		attempts++
		if attempts < 4 {
			return &os.PathError{Op: "remove", Path: "held.bin", Err: errSharingViolation}
		}
		return nil
	}
	start := time.Now()
	if err := removeBounded(remove, "held.bin", nil); err != nil {
		t.Fatalf("第 4 次应成功: %v", err)
	}
	if attempts != 4 {
		t.Fatalf("attempts = %d，want 4", attempts)
	}
	// 3 次退避 = 200+400+600ms，允许调度裕量
	if el := time.Since(start); el < 1*time.Second {
		t.Fatalf("退避间隔未生效（%v）", el)
	}
}

// TestRemoveBoundedNotExistShortCircuit 文件已不存在：0 额外重试，立即透传。
func TestRemoveBoundedNotExistShortCircuit(t *testing.T) {
	attempts := 0
	remove := func(string) error {
		attempts++
		return os.ErrNotExist
	}
	err := removeBounded(remove, "gone.bin", nil)
	if !os.IsNotExist(err) {
		t.Fatalf("NotExist 应原样透传: %v", err)
	}
	if attempts != 1 {
		t.Fatalf("NotExist 不应重试，attempts = %d", attempts)
	}
}

// TestRemoveBoundedGivesUpAfterAttempts 持续失败：5 次封顶，最后错误透传。
func TestRemoveBoundedGivesUpAfterAttempts(t *testing.T) {
	attempts := 0
	want := errors.New("busy")
	remove := func(string) error {
		attempts++
		return want
	}
	err := removeBounded(remove, "stuck.bin", nil)
	if !errors.Is(err, want) {
		t.Fatalf("最终错误应透传: %v", err)
	}
	if attempts != boundedRemoveAttempts {
		t.Fatalf("attempts = %d，want %d（封顶）", attempts, boundedRemoveAttempts)
	}
}

// TestRemoveFileBoundedRealFile 真实文件即时删除（无竞争时 1 次成功）。
func TestRemoveFileBoundedRealFile(t *testing.T) {
	f := filepath.Join(t.TempDir(), "free.bin")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RemoveFileBounded(f); err != nil {
		t.Fatalf("无竞争删除应成功: %v", err)
	}
	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Fatalf("文件应已删除: %v", err)
	}
	if err := RemoveFileBounded(f); !os.IsNotExist(err) {
		t.Fatalf("二次删除应透传 NotExist: %v", err)
	}
}

// TestRemoveAllBoundedRealDir 真实目录递归删除（scheduler HLS 临时目录同款语义）。
func TestRemoveAllBoundedRealDir(t *testing.T) {
	d := filepath.Join(t.TempDir(), "tmpdir")
	if err := os.MkdirAll(filepath.Join(d, "seg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := RemoveAllBounded(d); err != nil {
		t.Fatalf("目录删除应成功: %v", err)
	}
	if _, err := os.Stat(d); !os.IsNotExist(err) {
		t.Fatalf("目录应已删除: %v", err)
	}
	// 不存在路径：os.RemoveAll 语义 = nil（已删净）
	if err := RemoveAllBounded(d); err != nil {
		t.Fatalf("不存在路径应视为已删净: %v", err)
	}
}

// TestRemoveBoundedDirTerminalNoRetry 目录短路（终审修订回归线）：单文件删除
// 失败后目标仍是目录 → 首次失败即透传，0 次额外重试。
func TestRemoveBoundedDirTerminalNoRetry(t *testing.T) {
	d := filepath.Join(t.TempDir(), "bt-out")
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "a.bin"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := &os.PathError{Op: "remove", Path: d, Err: syscall.ENOTEMPTY}
	attempts := 0
	remove := func(string) error {
		attempts++
		return want
	}
	if err := removeBounded(remove, d, dirRemoveTerminal); !errors.Is(err, want) {
		t.Fatalf("目录错误应原样透传: %v", err)
	}
	if attempts != 1 {
		t.Fatalf("目录目标不应重试，attempts = %d，want 1", attempts)
	}
}

// TestRemoveFileBoundedDirFastFail 真实非空目录（BT 多文件任务的 out 形态）：
// os.Remove 永不成功，RemoveFileBounded 须立即报错而非烧满 2s 重试预算。
func TestRemoveFileBoundedDirFastFail(t *testing.T) {
	d := filepath.Join(t.TempDir(), "bt-out")
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "a.bin"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := RemoveFileBounded(d); err == nil {
		t.Fatal("非空目录不应被单文件删除移除")
	}
	if el := time.Since(start); el >= 1500*time.Millisecond {
		t.Fatalf("非空目录应立即失败，实际耗时 %v（重试预算未被短路）", el)
	}
	if _, err := os.Stat(d); err != nil {
		t.Fatalf("目录内容应保持原样: %v", err)
	}
}

// TestRemoveFileBoundedHeldHandle 真实句柄竞争（生产侧加固④的端到端回归线）：
// os.Open 在 Windows 不带 FILE_SHARE_DELETE，持句柄期间删除报 sharing
// violation；持句柄跨过前两次尝试后释放，删除须在后续尝试成功（而非 5 次
// 封顶失败）。POSIX 允许 unlink 打开中的文件，该场景不成立故跳过。
func TestRemoveFileBoundedHeldHandle(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("句柄竞争回归线仅 Windows 有效（POSIX 允许 unlink 打开中的文件）")
	}
	f := filepath.Join(t.TempDir(), "held.bin")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(f)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close() // 显式 Close 之后的二次 Close 仅返回已关闭错误，无副作用

	// 前提自证：持句柄期间一次性 os.Remove 必败（否则本用例证不了重试的价值）。
	if err := os.Remove(f); err == nil {
		t.Fatal("前提不成立：持句柄期间 os.Remove 不应成功")
	}
	done := make(chan error, 1)
	go func() { done <- RemoveFileBounded(f) }()
	time.Sleep(600 * time.Millisecond) // 持句柄跨过第 1（0ms）、第 2（200ms）次尝试
	held.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("句柄释放后删除应成功: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("删除未在有界预算内返回")
	}
	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Fatalf("文件应已删除: %v", err)
	}
}
