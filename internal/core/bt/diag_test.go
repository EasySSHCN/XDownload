package bt

// diag_test.go —— P0-1 BT 诊断日志单测：验证 android so 运行形态下
// openDiag→diagf→diagClose 的事件落盘与幂等性（桌面 GOOS 下默认关闭）。
// 离线约束：不建 torrent 客户端、零网络（只测文件面）。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiagWritesEventsToFile(t *testing.T) {
	dir := t.TempDir()
	diagForce = true
	t.Cleanup(func() {
		diagForce = false
		diagClose()
	})

	openDiag(dir)
	diagf("event-a x.pe=%v trackers=%d", []string{"1.2.3.4:1"}, 3)
	openDiag(dir) // 幂等：重复打开不换句柄
	diagf("event-b")
	diagClose()

	b, err := os.ReadFile(filepath.Join(dir, "bt-diag.log"))
	if err != nil {
		t.Fatalf("read diag log: %v", err)
	}
	s := string(b)
	if !strings.Contains(s, "bt-diag-open") || !strings.Contains(s, "event-a") ||
		!strings.Contains(s, "event-b") {
		t.Fatalf("diag log missing expected events:\n%s", s)
	}
	if !strings.Contains(s, "x.pe=[1.2.3.4:1]") {
		t.Fatalf("diag log did not record x.pe payload:\n%s", s)
	}
}

func TestDiagDisabledByDefaultOnDesktop(t *testing.T) {
	// diagForce=false 且测试 GOOS 非 android：diagf 必须是空操作（不建文件）。
	if diagEnabled() {
		t.Skipf("diag enabled on this GOOS (%s); desktop-disable assertion not applicable", "current")
	}
	dir := t.TempDir()
	openDiag(dir)
	diagf("should-not-appear")
	if _, err := os.Stat(filepath.Join(dir, "bt-diag.log")); err == nil {
		t.Fatal("diag log must not be created when diagnostics are disabled")
	}
}
