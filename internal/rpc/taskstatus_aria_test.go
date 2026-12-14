package rpc

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/xdownload/xdownload/internal/core/scheduler"
)

// R-20261207-014 回归线：aria2.tellStatus 等 RPC 出口的 status 值兼容——
// 内部完成态 done 必须透出为 aria2 标准 "complete"；活动态（probing/running/
// merging）统一透出 "active"；paused/error 同名词透出。内部词表（任务对象/
// persist）不变，仅透出层映射。本文件为该映射的回归锚点（与
// taskstatus_sha_test.go 同级的稳定性测试）。

// TestAriaStatusMapping 词表映射单元断言（含未知态透传）。
func TestAriaStatusMapping(t *testing.T) {
	cases := []struct {
		in   scheduler.TaskState
		want string
	}{
		{scheduler.StateDone, "complete"},
		{scheduler.StateProbing, "active"},
		{scheduler.StateRunning, "active"},
		{scheduler.StateMerging, "active"},
		{scheduler.StatePaused, "paused"},
		{scheduler.StateError, "error"},
		{scheduler.TaskState("future-state"), "future-state"}, // 未知态透传
	}
	for _, c := range cases {
		if got := ariaStatus(c.in); got != c.want {
			t.Fatalf("ariaStatus(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// tellStatusOf 直接取 tellStatus 结果的 status 字段。
func tellStatusOf(t *testing.T, s *Server, gid string) string {
	t.Helper()
	resp := call(t, s, "aria2.tellStatus", gid)
	if resp.Error != nil {
		t.Fatalf("tellStatus err: %v", resp.Error)
	}
	m, ok := resp.Result.(map[string]any)
	if !ok {
		t.Fatalf("tellStatus result type %T", resp.Result)
	}
	st, _ := m["status"].(string)
	return st
}

// listStatuses 取 tell* 列表结果里的 (gid→status) 映射。
func listStatuses(t *testing.T, s *Server, method string) map[string]string {
	t.Helper()
	resp := call(t, s, method)
	if resp.Error != nil {
		t.Fatalf("%s err: %v", method, resp.Error)
	}
	items, ok := resp.Result.([]any)
	if !ok {
		t.Fatalf("%s result type %T", method, resp.Result)
	}
	out := map[string]string{}
	for _, it := range items {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		gid, _ := m["gid"].(string)
		st, _ := m["status"].(string)
		out[gid] = st
	}
	return out
}

// TestAria2TellStatusCompleteExports 核心验收：完成任务后 tellStatus /
// xdownload.getTaskDetail / tellStopped / WS 快照四处透出口全部为
// aria2 标准 "complete"（内部 Task.State 仍为 done）。
func TestAria2TellStatusCompleteExports(t *testing.T) {
	s, sched, dir := newTestServer(t)
	content := "aria2-complete-export"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(len(content)))
		w.Write([]byte(content))
	}))
	defer srv.Close()

	resp := call(t, s, "aria2.addUri", []string{srv.URL + "/f.bin"}, map[string]any{"dir": dir, "out": "f.bin"})
	if resp.Error != nil {
		t.Fatalf("add err: %v", resp.Error)
	}
	gid := fmt.Sprint(resp.Result)
	tk := waitTaskDone(t, sched, gid)
	if tk.State != scheduler.StateDone {
		t.Fatalf("内部态 = %s err=%s（词表保留断言前提）", tk.State, tk.ErrMsg)
	}
	if got := tk.State; got != scheduler.StateDone { // 内部词表保留
		t.Fatalf("task.State = %q, 内部词表必须保留 done", got)
	}

	// ① tellStatus → complete
	if got := tellStatusOf(t, s, gid); got != "complete" {
		t.Fatalf("tellStatus status = %q, want %q", got, "complete")
	}
	// ② xdownload.getTaskDetail → complete
	resp = call(t, s, "xdownload.getTaskDetail", gid)
	if resp.Error != nil {
		t.Fatalf("getTaskDetail err: %v", resp.Error)
	}
	dm, ok := resp.Result.(map[string]any)
	if !ok {
		t.Fatalf("getTaskDetail result type %T", resp.Result)
	}
	if st, _ := dm["status"].(string); st != "complete" {
		t.Fatalf("getTaskDetail status = %q, want complete", st)
	}
	// ③ tellStopped → complete
	sts := listStatuses(t, s, "aria2.tellStopped")
	if sts[gid] != "complete" {
		t.Fatalf("tellStopped[%s] = %q, want complete", gid, sts[gid])
	}
	// ④ WS 快照 → complete
	var snap struct {
		Tasks []map[string]any `json:"tasks"`
	}
	if err := json.Unmarshal(s.snapshotJSON(), &snap); err != nil {
		t.Fatalf("snapshotJSON 解析失败: %v", err)
	}
	wsStatus := ""
	for _, tk2 := range snap.Tasks {
		if fmt.Sprint(tk2["gid"]) == gid {
			wsStatus, _ = tk2["status"].(string)
		}
	}
	if wsStatus != "complete" {
		t.Fatalf("WS 快照 status = %q, want complete", wsStatus)
	}
}

// TestAria2ActivePausedVocabulary 活动线路径：running 任务经 tellActive 透出
// "active"；pause 后经 tellWaiting 透出 "paused"；恢复后走完 still → complete。
func TestAria2ActivePausedVocabulary(t *testing.T) {
	s, sched, dir := newTestServer(t)
	const total = 256 * 1024
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(total))
		flusher := w.(http.Flusher)
		buf := make([]byte, 4*1024)
		for written := 0; written < total; written += len(buf) {
			w.Write(buf)
			flusher.Flush()
			time.Sleep(40 * time.Millisecond) // 慢滴：给 tellActive 留观察窗
		}
	}))
	defer srv.Close()

	resp := call(t, s, "aria2.addUri", []string{srv.URL + "/slow.bin"}, map[string]any{"dir": dir, "out": "slow.bin"})
	if resp.Error != nil {
		t.Fatalf("add err: %v", resp.Error)
	}
	gid := fmt.Sprint(resp.Result)

	// 轮询 tellActive 至该任务出现，断言透出 "active"（内部 running/probing）。
	deadline := time.Now().Add(15 * time.Second)
	activeSeen := ""
	for time.Now().Before(deadline) {
		sts := listStatuses(t, s, "aria2.tellActive")
		if st, ok := sts[gid]; ok {
			activeSeen = st
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if activeSeen != "active" {
		t.Fatalf("tellActive status = %q, want %q", activeSeen, "active")
	}

	// 等进入稳定 running（probing 期 pause 会被 runTask 取消竞态改写终态，
	// 与被测词表无关——测 paused 词表必须在可恢复的 running 相位发 pause）。
	deadline = time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if tk := sched.Get(gid); tk != nil && tk.State == scheduler.StateRunning {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if tk := sched.Get(gid); tk == nil || tk.State != scheduler.StateRunning {
		st := "<nil>"
		if tk != nil {
			st = string(tk.State)
		}
		t.Fatalf("任务未进入 running（当前 %s），暂停词表用例前提不成立", st)
	}

	// pause → tellWaiting 透出 "paused"。
	if resp := call(t, s, "aria2.pause", gid); resp.Error != nil {
		t.Fatalf("pause err: %v", resp.Error)
	}
	deadline = time.Now().Add(10 * time.Second)
	pausedSeen := ""
	for time.Now().Before(deadline) {
		sts := listStatuses(t, s, "aria2.tellWaiting")
		if st, ok := sts[gid]; ok {
			pausedSeen = st
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if pausedSeen != "paused" {
		t.Fatalf("tellWaiting status = %q, want %q", pausedSeen, "paused")
	}

	// 恢复并走完 → tellStatus 回到 "complete"（终态词表闭环）。
	if resp := call(t, s, "aria2.unpause", gid); resp.Error != nil {
		t.Fatalf("unpause err: %v", resp.Error)
	}
	deadline = time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if tk := sched.Get(gid); tk != nil && tk.State == scheduler.StateDone {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	tk := sched.Get(gid)
	if tk == nil || tk.State != scheduler.StateDone {
		t.Fatalf("任务未完成: %+v", tk)
	}
	if got := tellStatusOf(t, s, gid); got != "complete" {
		t.Fatalf("恢复后 tellStatus status = %q, want complete", got)
	}
}

// TestAria2ErrorVocabulary 失败路径：error 任务经 tellStatus/tellStopped
// 透出同名词 "error"（词表不变项）。错误源用「起服即下线」的 dead URL
// （probe 全源失败 → StateError；与 scheduler_webhook_test.go 同款手法，
// 404 响应体会被当作正文落盘不会报错）。
func TestAria2ErrorVocabulary(t *testing.T) {
	s, sched, dir := newTestServer(t)
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := dead.URL
	dead.Close() // 立即下线 → probe 全源失败

	resp := call(t, s, "aria2.addUri", []string{deadURL + "/gone.bin"}, map[string]any{"dir": dir, "out": "gone.bin"})
	if resp.Error != nil {
		t.Fatalf("add err: %v", resp.Error)
	}
	gid := fmt.Sprint(resp.Result)
	tk := waitTaskDone(t, sched, gid)
	if tk.State != scheduler.StateError {
		t.Fatalf("内部态 = %s（期望 error）", tk.State)
	}
	if got := tellStatusOf(t, s, gid); got != "error" {
		t.Fatalf("tellStatus status = %q, want error", got)
	}
	sts := listStatuses(t, s, "aria2.tellStopped")
	if sts[gid] != "error" {
		t.Fatalf("tellStopped[%s] = %q, want error", gid, sts[gid])
	}
}
