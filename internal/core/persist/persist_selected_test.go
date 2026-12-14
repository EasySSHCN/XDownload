package persist

// persist_selected_test.go —— REVIEW-P2-20261211：TaskRow.SelectedFiles 三态
// 落盘契约。
//
// 修复前的缺陷：字段是 `[]int` + omitempty，空集 `[]` 落盘即丢键 →
// 重启后反序列化成 nil，语义从"用户取消全部"翻成"全选"。本组用例把三态
// （nil / 空集 / 非空集）的落盘字节形态与回读语义各自钉住。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 空集合必须落键：`"selected_files":[]`（键存在，值为空数组）。
func TestTaskRowEmptySelectedFilesKeepsKey(t *testing.T) {
	row := &TaskRow{ID: "t1", URIs: "[]", State: "paused"}
	row.SetSelectedFiles([]int{}) // 用户取消全部
	b, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"selected_files":[]`) {
		t.Fatalf("空集合落盘丢了键/形态不对:\n%s", b)
	}

	// 反序列化：非 nil 空切片 ≠ nil（这是"取消全部 vs 全选"的分界）
	var back TaskRow
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if back.SelectedFiles == nil {
		t.Fatal("空集合反序列化成了 nil（全选）——这正是被修复的缺陷")
	}
	sel, ok := back.SelectedFilesOf()
	if !ok {
		t.Fatal("SelectedFilesOf 应报告'字段已写'")
	}
	if sel == nil || len(sel) != 0 {
		t.Fatalf("回读集合 = %v（nil=%v）, want 非 nil 空切片", sel, sel == nil)
	}
}

// nil（全选）不写键：与旧档字节形态兼容。
func TestTaskRowNilSelectedFilesOmitsKey(t *testing.T) {
	row := &TaskRow{ID: "t1", URIs: "[]", State: "paused"}
	row.SetSelectedFiles(nil)
	b, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "selected_files") {
		t.Fatalf("全选（nil）不应写 selected_files:\n%s", b)
	}
	var back TaskRow
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if got, ok := back.SelectedFilesOf(); ok || got != nil {
		t.Fatalf("缺字段回读 = (%v, %v), want (nil, false)", got, ok)
	}
}

// 旧存档（无 selected_files 字段）→ 全选，零行为差异。
func TestTaskRowLegacySelectedFilesMissing(t *testing.T) {
	legacy := `{"id":"old","uris":"[]","state":"paused","dir":"d","out":"f","total":0,"done":0}`
	var row TaskRow
	if err := json.Unmarshal([]byte(legacy), &row); err != nil {
		t.Fatal(err)
	}
	if row.SelectedFiles != nil {
		t.Fatalf("旧档 SelectedFiles = %v, want nil", row.SelectedFiles)
	}
}

// 端到端（Store 落盘 → 重开）：三种形态各自还原，且空集不因落盘丢语义。
func TestStoreSelectedFilesTriStateRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "db")
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	all := &TaskRow{ID: "all", URIs: "[]", State: "paused", CreatedAt: 1}
	all.SetSelectedFiles(nil) // 全选
	none := &TaskRow{ID: "none", URIs: "[]", State: "paused", CreatedAt: 1}
	none.SetSelectedFiles([]int{}) // 取消全部
	some := &TaskRow{ID: "some", URIs: "[]", State: "paused", CreatedAt: 1}
	some.SetSelectedFiles([]int{0, 2})
	s.Upsert(all)
	s.Upsert(none)
	s.Upsert(some)
	s.Flush()

	raw, err := os.ReadFile(filepath.Join(dir, "tasks.json"))
	if err != nil {
		t.Fatal(err)
	}
	// 磁盘上必须能区分三种形态：all 无键、none 是 []、some 是 [0,2]
	if n := strings.Count(string(raw), `"selected_files"`); n != 2 {
		t.Fatalf("磁盘 selected_files 键出现 %d 次，want 2（空集与非空集各一）:\n%s", n, raw)
	}
	if !strings.Contains(string(raw), `"selected_files": []`) {
		t.Fatalf("空集键值形态不对:\n%s", raw)
	}

	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]*TaskRow{}
	for _, r := range s2.All() {
		byID[r.ID] = r
	}
	if sel, ok := byID["all"].SelectedFilesOf(); ok || sel != nil {
		t.Fatalf("all 回读 = (%v,%v), want (nil,false)", sel, ok)
	}
	sel, ok := byID["none"].SelectedFilesOf()
	if !ok || sel == nil || len(sel) != 0 {
		t.Fatalf("none 回读 = (%v,%v), want 非 nil 空切片 + true", sel, ok)
	}
	sel, ok = byID["some"].SelectedFilesOf()
	if !ok || len(sel) != 2 || sel[0] != 0 || sel[1] != 2 {
		t.Fatalf("some 回读 = (%v,%v), want [0 2]", sel, ok)
	}
}
