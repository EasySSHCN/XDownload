// emit 单测（R-20261207-006 验收 ⑤）：输出形状 JSON 断言——
// 成功 / 失败 / 列表三形状；text 模式零行为差异（失败走 stderr、成功不重复输出）。
package main

import (
	"bytes"
	"encoding/json"
	"testing"
)

func runEmit(fields map[string]any, err error, format string) (stdout, stderr string, code int) {
	var so, se bytes.Buffer
	code = emitResult(&so, &se, fields, err, format)
	return so.String(), se.String(), code
}

func mustUnmarshal(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("输出非合法 JSON: %v\nraw=%q", err, s)
	}
	return m
}

// TestEmitSuccessShape 成功形状：{"status":"completed", ...业务字段}，exit 0。
func TestEmitSuccessShape(t *testing.T) {
	so, se, code := runEmit(map[string]any{"gid": "g1", "uris": 2}, nil, formatJSON)
	if code != 0 {
		t.Fatalf("exit = %d, 期望 0", code)
	}
	if se != "" {
		t.Fatalf("json 成功时 stderr 应为空, 得 %q", se)
	}
	m := mustUnmarshal(t, so)
	if m["status"] != "completed" {
		t.Fatalf("status = %v, 期望 completed", m["status"])
	}
	if m["gid"] != "g1" || m["uris"] != float64(2) {
		t.Fatalf("业务字段缺失: %v", m)
	}
	if _, has := m["error"]; has {
		t.Fatal("成功形状不得携带 error 字段")
	}
	// status 恒为首个键（人类可读性）
	if len(so) < len(`{"status":"completed"`) || so[:len(`{"status"`)] != `{"status"` {
		t.Fatalf("status 应为首键, raw=%q", so)
	}
}

// TestEmitFailShape 失败形状：{"status":"failed","error":"..."}，exit 1；stdout 独占 JSON。
func TestEmitFailShape(t *testing.T) {
	so, se, code := runEmit(nil, errFake("gid not found"), formatJSON)
	if code != 1 {
		t.Fatalf("exit = %d, 期望 1", code)
	}
	if se != "" {
		t.Fatalf("json 失败时 stderr 应为空(错误进 error 字段), 得 %q", se)
	}
	m := mustUnmarshal(t, so)
	if m["status"] != "failed" {
		t.Fatalf("status = %v, 期望 failed", m["status"])
	}
	if m["error"] != "gid not found" {
		t.Fatalf("error = %v, 期望 gid not found", m["error"])
	}
	if _, has := m["gid"]; has {
		t.Fatal("失败形状不得携带业务字段")
	}
}

// TestEmitListShape 列表形状：tasks 数组 + summary 计数，经 emit 后业务字段完整。
func TestEmitListShape(t *testing.T) {
	fields := map[string]any{
		"tasks": []map[string]any{
			{"gid": "a", "status": "running", "name": "f.bin", "progress": "50.0%", "speed": "1.00 KB/s"},
			{"gid": "b", "status": "done", "name": "g.bin", "progress": "100.0%", "speed": "-"},
		},
		"summary": map[string]any{"total": 2, "active": 1, "waiting": 0, "stopped": 1},
	}
	so, _, code := runEmit(fields, nil, formatJSON)
	if code != 0 {
		t.Fatalf("exit = %d, 期望 0", code)
	}
	m := mustUnmarshal(t, so)
	if m["status"] != "completed" {
		t.Fatalf("status = %v", m["status"])
	}
	tasks, ok := m["tasks"].([]any)
	if !ok || len(tasks) != 2 {
		t.Fatalf("tasks 形状不符: %v", m["tasks"])
	}
	first := tasks[0].(map[string]any)
	if first["gid"] != "a" || first["status"] != "running" || first["name"] != "f.bin" {
		t.Fatalf("tasks[0] 字段不符: %v", first)
	}
	sum := m["summary"].(map[string]any)
	if sum["total"] != float64(2) || sum["active"] != float64(1) || sum["stopped"] != float64(1) {
		t.Fatalf("summary 不符: %v", sum)
	}
}

// TestEmitTextZeroDiff text 默认模式：成功不重复输出（子命令已自行打印）、
// 失败走 stderr 且 exit 1——零行为差异。
func TestEmitTextZeroDiff(t *testing.T) {
	so, se, code := runEmit(map[string]any{"gid": "g1"}, nil, formatText)
	if code != 0 || so != "" || se != "" {
		t.Fatalf("text 成功应静默: stdout=%q stderr=%q exit=%d", so, se, code)
	}
	so, se, code = runEmit(nil, errFake("boom"), formatText)
	if code != 1 || so != "" || se != "boom\n" {
		t.Fatalf("text 失败应 stderr 输出: stdout=%q stderr=%q exit=%d", so, se, code)
	}
}

// TestCompletedJSONEmpty 空业务字段 → {"status":"completed"} 合法单行。
func TestCompletedJSONEmpty(t *testing.T) {
	b, err := completedJSON(nil)
	if err != nil {
		t.Fatalf("completedJSON: %v", err)
	}
	m := mustUnmarshal(t, string(b))
	if m["status"] != "completed" {
		t.Fatalf("status = %v", m["status"])
	}
}

// TestNormalizeFormat 非法 --format 报错；空串回退 text。
func TestNormalizeFormat(t *testing.T) {
	if f, err := normalizeFormat(""); err != nil || f != formatText {
		t.Fatalf("空 format = %q,%v", f, err)
	}
	if f, err := normalizeFormat("json"); err != nil || f != formatJSON {
		t.Fatalf("json = %q,%v", f, err)
	}
	if _, err := normalizeFormat("yaml"); err == nil {
		t.Fatal("非法 format 应报错")
	}
}

// errFake 测试用错误（Error() 固定文本）。
type errFake string

func (e errFake) Error() string { return string(e) }
