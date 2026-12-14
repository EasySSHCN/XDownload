package rpc

// update_task_test.go —— R-20261205-017：xdownload.updateTask RPC 验收。
//
// 覆盖：
//   ① 成功：改链接 + 补头 + 设代理 → "OK"，任务字段与落盘同步；
//   ② 参数缺失字段 = 不改（代理/头未被清空），显式空串才清除；
//   ③ 失败：gid 不存在 / 非法头（头注入形态）/ magnet；
//   ④ 向后兼容：aria2.changeUri 维持既有行为（仍返回 "OK"，不触碰任务）。

import (
	"fmt"
	"strings"
	"testing"
)

func TestUpdateTaskRPC_Success(t *testing.T) {
	s, sched, dir := newTestServer(t)

	resp := call(t, s, "aria2.addUri", []string{addProbeURI}, map[string]any{"dir": dir, "out": "u.bin"})
	if resp.Error != nil {
		t.Fatalf("addUri err = %v", resp.Error)
	}
	gid := fmt.Sprint(resp.Result)

	newURL := "http://127.0.0.1:9/new.bin"
	r := call(t, s, "xdownload.updateTask", map[string]any{
		"gid":    gid,
		"urls":   []string{newURL},
		"header": map[string]string{"X-Test": "1"},
		"proxy":  "http://127.0.0.1:7890",
	})
	if r.Error != nil {
		t.Fatalf("updateTask err = %v", r.Error)
	}
	if got, _ := r.Result.(string); got != "OK" {
		t.Fatalf("result = %#v, want \"OK\"", r.Result)
	}
	tk := sched.Get(gid)
	if tk == nil {
		t.Fatal("task gone")
	}
	if len(tk.URIs) != 1 || tk.URIs[0] != newURL {
		t.Fatalf("uris = %v", tk.URIs)
	}
	if tk.Header["X-Test"] != "1" {
		t.Fatalf("header = %v（canonical 键应为 X-Test）", tk.Header)
	}
	if tk.Proxy != "http://127.0.0.1:7890" {
		t.Fatalf("proxy = %q", tk.Proxy)
	}
	// 详情面板透出（前端编辑弹窗预填用）
	d := call(t, s, "xdownload.getTaskDetail", gid)
	if d.Error != nil {
		t.Fatalf("getTaskDetail err = %v", d.Error)
	}
	if m, ok := d.Result.(map[string]any); ok {
		if p, _ := m["proxy"].(string); p != "http://127.0.0.1:7890" {
			t.Fatalf("detail.proxy = %#v", m["proxy"])
		}
	}

	// ② 只改链接：代理与头保持不变（字段缺失 = 不改）
	r = call(t, s, "xdownload.updateTask", map[string]any{
		"gid":  gid,
		"urls": []string{"http://127.0.0.1:9/new2.bin"},
	})
	if r.Error != nil {
		t.Fatalf("updateTask(仅改链接) err = %v", r.Error)
	}
	tk = sched.Get(gid)
	if tk.Proxy != "http://127.0.0.1:7890" {
		t.Fatalf("未提供 proxy 时被清空了: %q", tk.Proxy)
	}
	if tk.Header["X-Test"] != "1" {
		t.Fatalf("未提供 header 时被清空了: %v", tk.Header)
	}

	// proxy 显式空串 = 清除（回落全局 net.proxy）
	r = call(t, s, "xdownload.updateTask", map[string]any{"gid": gid, "proxy": ""})
	if r.Error != nil {
		t.Fatalf("updateTask(清代理) err = %v", r.Error)
	}
	if got := sched.ProxyOf(gid); got != "" {
		t.Fatalf("proxy 应被清除, got %q", got)
	}
}

func TestUpdateTaskRPC_Errors(t *testing.T) {
	s, sched, dir := newTestServer(t)

	// ③ gid 不存在
	r := call(t, s, "xdownload.updateTask", map[string]any{"gid": "no-such-gid", "urls": []string{"http://x/y"}})
	if r.Error == nil {
		t.Fatal("不存在的 gid 必须返回错误")
	}
	if !strings.Contains(r.Error.Message, "不存在") {
		t.Fatalf("error message = %q", r.Error.Message)
	}

	// 空 gid
	if r := call(t, s, "xdownload.updateTask", map[string]any{"urls": []string{"http://x/y"}}); r.Error == nil {
		t.Fatal("缺 gid 必须返回错误")
	}

	resp := call(t, s, "aria2.addUri", []string{addProbeURI}, map[string]any{"dir": dir, "out": "e.bin"})
	if resp.Error != nil {
		t.Fatalf("addUri err = %v", resp.Error)
	}
	gid := fmt.Sprint(resp.Result)

	// 非法头（含换行 = 头注入形态）必须报错，且任务零改动
	r = call(t, s, "xdownload.updateTask", map[string]any{
		"gid":    gid,
		"header": map[string]string{"X-Evil": "a\r\nInjected: 1"},
	})
	if r.Error == nil || !strings.Contains(r.Error.Message, "header") {
		t.Fatalf("非法头必须被拒: %v", r.Error)
	}
	if h := sched.Get(gid).Header; len(h) != 0 {
		t.Fatalf("拒绝后任务头被改了: %v", h)
	}

	// magnet 链接被拒
	r = call(t, s, "xdownload.updateTask", map[string]any{
		"gid":  gid,
		"urls": []string{"magnet:?xt=urn:btih:deadbeef"},
	})
	if r.Error == nil || !strings.Contains(r.Error.Message, "磁力") {
		t.Fatalf("magnet 必须被拒: %v", r.Error)
	}

	// 非法 scheme 被拒
	r = call(t, s, "xdownload.updateTask", map[string]any{
		"gid":  gid,
		"urls": []string{"javascript:alert(1)"},
	})
	if r.Error == nil {
		t.Fatal("非法 scheme 必须被拒")
	}
}

// ④ 向后兼容：aria2.changeUri 维持既有行为（返回 "OK"，不改任务）。
func TestChangeUriUnchangedCompat(t *testing.T) {
	s, sched, dir := newTestServer(t)
	resp := call(t, s, "aria2.addUri", []string{addProbeURI}, map[string]any{"dir": dir, "out": "c.bin"})
	if resp.Error != nil {
		t.Fatalf("addUri err = %v", resp.Error)
	}
	gid := fmt.Sprint(resp.Result)
	before := sched.Get(gid).URIs

	r := call(t, s, "aria2.changeUri", gid, "1", []string{"http://127.0.0.1:9/changed.bin"})
	if r.Error != nil {
		t.Fatalf("aria2.changeUri err = %v（既有语义：无操作成功应答）", r.Error)
	}
	if got, _ := r.Result.(string); got != "OK" {
		t.Fatalf("aria2.changeUri result = %#v, want \"OK\"（语义未变）", r.Result)
	}
	if after := sched.Get(gid).URIs; len(after) != len(before) || after[0] != before[0] {
		t.Fatalf("aria2.changeUri 不应改动任务链接: before=%v after=%v", before, after)
	}
}
