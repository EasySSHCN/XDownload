package enginefacade

// bt_prod_leg_test.go —— HS-ADAPTER-20261222 矩阵补腿回归：**生产引擎腿**。
// 既有 TestBTDialLoopbackViaFacade 走 NewLoopbackManagerForTest（测试构造器）；
// 真机 diag3 的 EOF 腿走生产构造器 NewManagerWithUpload。本测用生产构造器 +
// Options.BTNoDHT（DEBUG-ONLY 离线口径：NoDHT + 回环监听，红线合规）跑通
// seedbox 口径种子端 ↔ facade 全链（engine.start→task.add magnet(x.pe)→完成下载）。
// 生产（桌面/真机）不传 BTNoDHT ⇒ 语义零变化。

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBTProductionManagerLegViaFacade(t *testing.T) {
	// 测试 init 的 btLoopbackDefault=true 会把 facade 推进测试构造器；本测
	// 临时关掉以走生产构造器 NewManagerWithUpload（测后恢复）。
	SetBTLoopbackListenDefault(false)
	t.Cleanup(func() { SetBTLoopbackListenDefault(true) })

	seedCli, payload, magnet := btdialSeedClient(t, t.TempDir())
	_ = seedCli

	e, err := New(Options{DataDir: t.TempDir(), BTNoDHT: true})
	if err != nil {
		t.Fatalf("engine: %v", err)
	}
	t.Cleanup(func() { e.Destroy() })
	if _, ferr := e.Start(nil); ferr != nil {
		t.Fatalf("engine.start: %v", ferr)
	}
	add, ferr := callV2Result[TaskAddResult](t, e, "task.add", map[string]any{
		"urls": []map[string]any{{"url": magnet, "kind": "magnet"}},
	})
	if ferr != nil {
		t.Fatalf("task.add magnet(x.pe): %v", ferr)
	}
	if len(add.Tasks) != 1 {
		t.Fatalf("task.add tasks=%d", len(add.Tasks))
	}
	id := add.Tasks[0].ID

	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		sum, gferr := callV2Result[TaskDetail](t, e, "task.get", map[string]any{"id": id})
		if gferr != nil {
			t.Fatalf("task.get: %v", gferr)
		}
		switch sum.State {
		case TaskCompleted:
			data, rerr := os.ReadFile(filepath.Join(e.opts.WorkDir, "btdemo.bin"))
			if rerr != nil {
				t.Fatalf("downloaded file missing: %v", rerr)
			}
			want, _ := os.ReadFile(payload)
			if !bytesEqual(data, want) {
				t.Fatal("downloaded payload mismatch")
			}
			return // 生产构造器腿 PC 回环实证 PASS
		case TaskFailed:
			t.Fatalf("production-leg magnet task failed: %+v", sum)
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("production-constructor leg: magnet download not completed within 60s")
}

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
