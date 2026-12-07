package webhook

// R-20261207-004 单测：占位符替换 / 命令白名单校验 / 参数化执行（不经 shell）。

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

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
	if err := n.RunOnSuccessCmd(filepath.Join(t.TempDir(), "f.bin"), 7); err == nil {
		t.Fatal("pipe in OnSuccessCmd must be rejected")
	}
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
