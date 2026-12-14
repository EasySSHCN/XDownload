package main

// addflow_test.go —— R-20261207-011 加固⑧回归线：--add 单实例转发早退裁决
// 与扩展装载的时序契约（addEarlyAndExt 单函数承载两步，注入 tryConnect/
// loadExt 以断言）：
//   1. 已有实例且转发成功 → 进程立即退出（返回 true），扩展装载零调用
//      （短命 CLI 进程免编译 goja 扩展——本批时序收敛的核心断言）；
//   2. 无实例 → 本地直连建任务，继续常驻启动 → 扩展装载恰一次；
//   3. 无 --add → 纯常驻启动 → 扩展装载恰一次（旧序对常驻路径零变化）。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/xdownload/xdownload/internal/core/scheduler"
	"github.com/xdownload/xdownload/internal/rpc/client"
)

// stubRPCServer 最小 JSON-RPC 桩：globalStat 返回空统计（连接探测命中），
// addUri 返回固定 gid（转发成功）。仅内存无端口冲突（httptest 随机端口）。
func stubRPCServer(t *testing.T) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     string `json:"id"`
			Method string `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var result any = map[string]any{}
		if req.Method == "aria2.addUri" {
			result = "gid-fwd"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": req.ID, "result": result})
	}))
	t.Cleanup(ts.Close)
	return ts
}

func noExtCallsLogf(sink *[]string) func(string, ...any) {
	return func(f string, a ...any) { *sink = append(*sink, fmt.Sprintf(f, a...)) }
}

// TestAddEarlyForwardSkipsExtensionLoad 转发成功路径：扩展装载零调用，
// 函数返回 true（进程即退）。这正是加固⑧要保证的"短命 CLI 进程不编译扩展"。
func TestAddEarlyForwardSkipsExtensionLoad(t *testing.T) {
	ts := stubRPCServer(t)
	var extCalls int32
	loadExt := func(string, func(string, ...any)) int {
		atomic.AddInt32(&extCalls, 1)
		return 0
	}
	var logs []string
	tryConnect := func() *client.Client { return client.New(ts.URL, "") }

	done := addEarlyAndExt(nil, "http://example.invalid/f.bin", "", t.TempDir(),
		noExtCallsLogf(&logs), tryConnect, loadExt)

	if !done {
		t.Fatal("转发成功应返回 true（进程即退）")
	}
	if n := atomic.LoadInt32(&extCalls); n != 0 {
		t.Fatalf("转发成功路径不得装载扩展，loadExt 被调用 %d 次", n)
	}
	for _, l := range logs {
		if len(l) >= 5 && l[:5] == "ext: " {
			t.Fatalf("转发成功路径不得产生扩展日志: %q", l)
		}
	}
}

// TestAddEarlyNoInstanceLoadsExtensions 无实例 → 本地直连（127.0.0.1:1 瞬时
// 拒连，任务异步落 error，不影响流程）→ 继续常驻启动 → 扩展装载恰一次。
func TestAddEarlyNoInstanceLoadsExtensions(t *testing.T) {
	sched, err := scheduler.New(t.TempDir(), 1)
	if err != nil {
		t.Fatalf("scheduler.New: %v", err)
	}
	t.Cleanup(sched.Shutdown)
	var extCalls int32
	loadExt := func(string, func(string, ...any)) int {
		atomic.AddInt32(&extCalls, 1)
		return 0
	}
	done := addEarlyAndExt(sched, "http://127.0.0.1:1/x.bin", "", t.TempDir(),
		func(string, ...any) {}, func() *client.Client { return nil }, loadExt)

	if done {
		t.Fatal("无实例直连且非常驻单实例调用应返回 false（继续完整启动）")
	}
	if n := atomic.LoadInt32(&extCalls); n != 1 {
		t.Fatalf("常驻路径扩展装载应恰一次，got %d", n)
	}
}

// TestAddEarlyNoAddLoadsExtensions 无 --add 纯常驻启动：扩展装载恰一次，
// 返回 false——与旧序（装载先于完整启动）对常驻路径完全一致。
func TestAddEarlyNoAddLoadsExtensions(t *testing.T) {
	var extCalls int32
	loadExt := func(string, func(string, ...any)) int {
		atomic.AddInt32(&extCalls, 1)
		return 0
	}
	done := addEarlyAndExt(nil, "", "", t.TempDir(),
		func(string, ...any) {}, func() *client.Client { return nil }, loadExt)

	if done {
		t.Fatal("无 --add 应返回 false")
	}
	if n := atomic.LoadInt32(&extCalls); n != 1 {
		t.Fatalf("常驻启动扩展装载应恰一次，got %d", n)
	}
}
