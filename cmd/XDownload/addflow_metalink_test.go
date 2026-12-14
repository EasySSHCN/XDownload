package main

// H-04b CLI 验收：`--add <本地 .meta4>` 路径（addEarlyAndExt 直连链路）——
// 本地文档被读取解析，文档内多个 <file> 各自成为独立任务（同组标记）。
// 镜像地址指向 127.0.0.1:1（瞬时拒连，不触外网），任务异步落 error 不影响断言。

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/xdownload/xdownload/internal/core/scheduler"
	"github.com/xdownload/xdownload/internal/rpc/client"
)

const cliLocalMeta4 = `<metalink xmlns="urn:ietf:params:xml:ns:metalink">
  <file name="cli-one.bin"><url priority="1">http://127.0.0.1:1/cli-one.bin</url></file>
  <file name="cli-two.bin"><url priority="1">http://127.0.0.1:1/cli-two.bin</url></file>
</metalink>`

func TestAddEarlyLocalMetaLinkExpands(t *testing.T) {
	// SSRF 守卫（SEC-20261213）默认拒回环；本用例的镜像指向 127.0.0.1:1（只测链路展开，
	// 不测联网），故显式打开测试开关，结束复位——生产路径仍严格拒回环。
	//
	// RV-20261213（复审 P3）：开关不再是 metalink 包的导出函数
	// （SetTestAllowLoopback 会让发布二进制带着"关掉回环拦截"的公开 API），
	// 改为 t.Setenv 打开环境变量；metalink 侧还有 testing.Testing() 这第二道闸，
	// 生产进程恒为 false，故环境变量在生产语义下无效。
	t.Setenv("XD_TEST_ALLOW_LOOPBACK", "1")
	dir := t.TempDir()
	docPath := filepath.Join(dir, "local.meta4")
	if err := os.WriteFile(docPath, []byte(cliLocalMeta4), 0o644); err != nil {
		t.Fatal(err)
	}
	sched, err := scheduler.New(t.TempDir(), 1)
	if err != nil {
		t.Fatalf("scheduler.New: %v", err)
	}
	t.Cleanup(sched.Shutdown)

	done := addEarlyAndExt(sched, docPath, dir, t.TempDir(),
		func(string, ...any) {}, func() *client.Client { return nil },
		func(string, func(string, ...any)) int { return 0 })
	if done {
		t.Fatal("非常驻单实例调用应返回 false（继续完整启动）")
	}
	rows := sched.List(nil)
	if len(rows) != 2 {
		t.Fatalf("任务数 = %d, want 2（本地 .meta4 的两个 <file> 各一任务）", len(rows))
	}
	if rows[0].MetaLinkGroup == "" || rows[0].MetaLinkGroup != rows[1].MetaLinkGroup {
		t.Fatalf("同文档任务必须共享组标记：%q / %q", rows[0].MetaLinkGroup, rows[1].MetaLinkGroup)
	}
	if rows[0].Out != "cli-one.bin" || rows[1].Out != "cli-two.bin" {
		t.Fatalf("Out = %q/%q, want 各自 <file name>", rows[0].Out, rows[1].Out)
	}
	for _, r := range rows {
		if len(r.URIs) != 1 || r.URIs[0] != "http://127.0.0.1:1/"+r.Out {
			t.Fatalf("URIs = %v, want 各自镜像", r.URIs)
		}
	}
}
