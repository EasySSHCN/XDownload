package webhook

// R-20261207-004 单测：占位符替换 / 命令白名单校验 / 参数化执行（不经 shell）。

import (
	"bytes"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xdownload/xdownload/internal/config"
)

func TestBuildArgsPlaceholders(t *testing.T) {
	argv, err := BuildArgs(
		`notifier.exe --file {{path}} --size {{size}} --tag "my file"`,
		`C:\dl\my video.mp4`, 4096)
	if err != nil {
		t.Fatalf("BuildArgs: %v", err)
	}
	// 含空格路径必须保持单一参数（{{path}} 分词后才替换）
	want := []string{"notifier.exe", "--file", `C:\dl\my video.mp4`, "--size", "4096", "--tag", "my file"}
	if !reflect.DeepEqual(argv, want) {
		t.Fatalf("argv = %q, want %q", argv, want)
	}
}

func TestBuildArgsForbidden(t *testing.T) {
	for _, bad := range []string{
		`a | b`,     // 管道
		`a; rm -rf`, // 分号
		"`whoami`",  // 反引号
		`a && b`,    // shell 链接符
		"prog\narg", // 换行
	} {
		if _, err := BuildArgs(bad, "p", 1); err == nil {
			t.Fatalf("BuildArgs(%q) must be rejected", bad)
		}
	}
	if _, err := BuildArgs(`prog "unclosed`, "p", 1); err == nil {
		t.Fatal("unterminated quote must be rejected")
	}
	if _, err := BuildArgs("   ", "p", 1); err == nil {
		t.Fatal("empty command must be rejected")
	}
}

func TestRunOnSuccessCmdDisabled(t *testing.T) {
	n := New(config.WebhookCfg{}) // OnSuccessCmd 空 = 零行为
	if err := n.RunOnSuccessCmd(filepath.Join(t.TempDir(), "x.bin"), 1); err != nil {
		t.Fatalf("empty OnSuccessCmd must be no-op nil, got %v", err)
	}
}

func TestRunOnSuccessCmdRejectsInjection(t *testing.T) {
	n := New(config.WebhookCfg{OnSuccessCmd: `echo {{path}} | findstr x`})
	err := n.RunOnSuccessCmd(filepath.Join(t.TempDir(), "f.bin"), 7)
	assertRejectedByBlacklist(t, err)
}

func TestRunOnSuccessCmdExecutes(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("cmd.exe fixture is windows-only")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "cwd.txt")
	// cmd /c cd>cwd.txt：由 cmd 自己的内建重定向把当前目录写进文件。
	// 工作目录被限制为下载目录 → 相对落点 cwd.txt 必须出现在 dir 里，
	// 且文件内容 = dir（验证工作目录绑定 + 命令确实执行）。
	n := New(config.WebhookCfg{OnSuccessCmd: `cmd /c cd> cwd.txt`})
	if err := n.RunOnSuccessCmd(filepath.Join(dir, "movie file.bin"), 10); err != nil {
		t.Fatalf("RunOnSuccessCmd: %v", err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("command output missing in download dir: %v", err)
	}
	got := strings.TrimSpace(string(b))
	if !strings.EqualFold(got, dir) {
		t.Fatalf("cmd ran in %q, want download dir %q", got, dir)
	}
}

// ---------- R-20261207-008 ④：OnErrorCmd 同款机制 ----------

func TestRunOnErrorCmdDisabled(t *testing.T) {
	n := New(config.WebhookCfg{}) // OnErrorCmd 空 = 零行为
	if err := n.RunOnErrorCmd("f.bin", 1, "boom"); err != nil {
		t.Fatalf("empty OnErrorCmd must be no-op nil, got %v", err)
	}
}

func TestRunOnErrorCmdRejectsInjection(t *testing.T) {
	n := New(config.WebhookCfg{OnErrorCmd: `echo {{path}} | findstr x`})
	err := n.RunOnErrorCmd("f.bin", 7, "boom")
	assertRejectedByBlacklist(t, err)
}

// assertRejectedByBlacklist 断言拒绝来自黑名单校验本身，而不是命令恰好不存在
// /退出非零的旁路失败（只断言 err != nil 时，没有 echo.exe 的机器上绕过
// 黑名单的变异同样会"通过"）。
func assertRejectedByBlacklist(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("pipe in command must be rejected")
	}
	if !strings.Contains(err.Error(), "forbidden character") {
		t.Fatalf("rejection must come from the blacklist, got: %v", err)
	}
}

// TestRunOnErrorCmdFailureReturnsError 命令不存在 / 退出非零 → 以 error 返回
// （调用方只记日志），不 panic。
func TestRunOnErrorCmdFailureReturnsError(t *testing.T) {
	n := New(config.WebhookCfg{OnErrorCmd: `xd-nonexistent-bin-9f3a --x {{path}} --e {{error}}`})
	if err := n.RunOnErrorCmd("f.bin", 1, "boom"); err == nil {
		t.Fatal("non-existent command must return an error")
	}
	if runtime.GOOS != "windows" {
		return // 退出非零 fixture 用 cmd.exe，仅 Windows
	}
	nz := New(config.WebhookCfg{OnErrorCmd: `cmd /c exit 3`})
	err := nz.RunOnErrorCmd("f.bin", 1, "boom")
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("non-zero exit must surface as *exec.ExitError, got %T: %v", err, err)
	}
}

// TestNotifyOnErrorCmdFailureOnlyLogs 失败路径只日志不炸任务（终审专项）：
// 命令不存在 / 退出非零 / 命令串含禁用字符——Notify 均返回 nil，fire-and-
// forget goroutine 内不 panic（其中的 panic 会击穿整个进程，而不只是任务），
// 失败原因进日志。URL 为空（只配 on_error_cmd）同样覆盖。
func TestNotifyOnErrorCmdFailureOnlyLogs(t *testing.T) {
	type cmdCase struct{ name, cmd string }
	cases := []cmdCase{
		{"not-found", `xd-nonexistent-bin-9f3a --x {{path}} --e {{error}}`},
		{"forbidden", `echo {{error}} | findstr x`},
	}
	if runtime.GOOS == "windows" {
		cases = append(cases, cmdCase{"nonzero", `cmd /c exit 3`})
	}

	// 本包测试不并行：捕获全局 logger 观察失败日志（用完还原）。
	var buf lockedBuffer
	log.SetOutput(&buf)
	oldFlags := log.Flags()
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(os.Stderr)
		log.SetFlags(oldFlags)
	})

	for _, c := range cases {
		n := New(config.WebhookCfg{OnErrorCmd: c.cmd}) // URL 空
		if err := n.Notify(TaskEvent{ID: "g-" + c.name, Name: "f.bin", State: StateFail, Error: "boom"}); err != nil {
			t.Fatalf("Notify(%s): 失败路径必须只记日志、返回 nil，得到 %v", c.name, err)
		}
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if got := strings.Count(buf.String(), "失败后命令执行失败"); got >= len(cases) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("失败路径应逐条记日志（got %d want %d）:\n%s", strings.Count(buf.String(), "失败后命令执行失败"), len(cases), buf.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// lockedBuffer 供全局 logger 并发写的缓冲。
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestRunOnErrorCmdExecutes 实执行 + {{error}} 占位符透传：失败原因原样进入
// 命令参数（含空格保持单参数），命令真实运行（重定向产物出现）。
func TestRunOnErrorCmdExecutes(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("cmd.exe fixture is windows-only")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "errhook.txt")
	// 注意两点：① > 必须与占位符之间留空格——tokenize 后 ">" 才是独立 token
	// （无空格单参数不会被 EscapeArg 包引号，cmd 命令行层重定向才能生效）；
	// ② 重定向用绝对路径——RunOnErrorCmd 不绑定 cmd.Dir（终审口径：钩子
	// 拿不到任务目录），相对路径会落测试进程 cwd 而非 TempDir。
	n := New(config.WebhookCfg{OnErrorCmd: `cmd /c echo {{error}} > ` + out})
	if err := n.RunOnErrorCmd("movie file.bin", 10, "segment 403"); err != nil {
		t.Fatalf("RunOnErrorCmd: %v", err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("command output missing: %v", err)
	}
	if !strings.Contains(string(b), "segment 403") {
		t.Fatalf("{{error}} 占位符未透传失败原因: %q", string(b))
	}
}

// TestNotifyFailTriggersOnErrorCmd 失败终态触发：URL 为空（仅配 on_error_cmd）
// 时 Notify 仍须执行失败后命令——终审更正配方的语义回归线（URL 空只门控
// POST 段，不门控本地命令）。fire-and-forget 派发 → 轮询等待产物。
func TestNotifyFailTriggersOnErrorCmd(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("cmd.exe fixture is windows-only")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "notify_err.txt")
	n := New(config.WebhookCfg{OnErrorCmd: `cmd /c echo {{error}} > ` + out}) // URL 空
	if err := n.Notify(TaskEvent{ID: "g1", Name: "f.bin", State: StateFail, Error: "boom reason"}); err != nil {
		t.Fatalf("Notify (URL empty) must not error: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		b, err := os.ReadFile(out)
		if err == nil {
			if !strings.Contains(string(b), "boom reason") {
				t.Fatalf("{{error}} 未透传: %q", string(b))
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("fail 终态未触发 OnErrorCmd（URL 为空不应门控本地命令）")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestNotifySuccessDoesNotTriggerOnErrorCmd OnErrorCmd 仅失败终态触发：
// success/seed-stop 事件不得执行失败后命令；Events 过滤不匹配同样不执行。
func TestNotifySuccessDoesNotTriggerOnErrorCmd(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("cmd.exe fixture is windows-only")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "never.txt")
	// 否定断言同样用绝对路径重定向：若命令被意外触发，产物必落在可断言的
	// 确定位置（相对路径会落 cwd，使否定断言假绿）。
	n := New(config.WebhookCfg{URL: "", OnErrorCmd: `cmd /c echo x > ` + out})
	for _, state := range []string{StateSuccess, StateSeedStop} {
		if err := n.Notify(TaskEvent{ID: "g2", State: state}); err != nil {
			t.Fatalf("Notify(%s): %v", state, err)
		}
	}
	// Events 白名单把 fail 排除在外时同样不触发
	n2 := New(config.WebhookCfg{URL: "", Events: "success", OnErrorCmd: `cmd /c echo x > ` + filepath.Join(dir, "never2.txt")})
	if err := n2.Notify(TaskEvent{ID: "g3", State: StateFail, Error: "e"}); err != nil {
		t.Fatalf("Notify(fail, events=success): %v", err)
	}
	time.Sleep(500 * time.Millisecond) // fire-and-forget 窗口：不应有任何产物
	for _, f := range []string{out, filepath.Join(dir, "never2.txt")} {
		if _, err := os.Stat(f); err == nil {
			t.Fatalf("%s 不应存在（非失败终态/过滤外事件不得触发 OnErrorCmd）", filepath.Base(f))
		}
	}
}
