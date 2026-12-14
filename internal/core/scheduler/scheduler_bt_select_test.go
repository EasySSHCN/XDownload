// scheduler_bt_select_test.go —— BTFRAGSEL-20261211：BT 文件选择的调度层验收。
//
// 离线约束：不启动真实 BT 会话（不建 torrent.Client、不连 DHT/Peers）——
// BT 管理器为 nil 时 AddURI 只建任务、不起 runBTTask goroutine（与桌面端
// "BT 子系统未注入"形态一致），足以验证"落盘 / 恢复 / 拒绝"三类行为。
//
// 覆盖：
//
//	① 成功：勾选集合落盘（db/tasks.json 的 selected_files）+ 重启后原样恢复；
//	② 拒绝：非 BT 任务（ErrSelectNotBT）、空集合（ErrSelectEmpty）、负数索引、
//	   不存在的 gid；
//	③ 三态：nil = 全选（不写键、恢复后仍 nil）、去重升序、入参切片不被别名共享；
//	④ 旧存档兼容：没有 selected_files 字段的行恢复为 nil（全选）。
//	注：索引上界的校验必须在文件表可枚举时进行（bt.Torrent.SelectFiles），
//	   离线无会话时无从得知文件数——该断言由 bt 包 select_test.go 覆盖。
package scheduler

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testMagnet = "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567"

// newMagnetTask 建一个 BT/磁力任务（BT 管理器为 nil → 无运行 goroutine）。
func newMagnetTask(t *testing.T, s *Scheduler) *Task {
	t.Helper()
	tk, err := s.AddURI([]string{testMagnet}, "", "")
	if err != nil {
		t.Fatalf("AddURI(magnet) err = %v", err)
	}
	return tk
}

// ① 落盘 + 恢复：勾选集合必须进 tasks.json 并在重启后原样回来。
func TestSelectBTFiles_PersistAndRestore(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	tk := newMagnetTask(t, s)

	// 乱序 + 重复索引 → 升序去重后落盘
	if err := s.SelectBTFiles(tk.ID, []int{2, 0, 2}); err != nil {
		t.Fatalf("SelectBTFiles err = %v", err)
	}
	got := s.SelectedFilesOf(tk.ID)
	if len(got) != 2 || got[0] != 0 || got[1] != 2 {
		t.Fatalf("选中集合 = %v, want [0 2]（升序去重）", got)
	}

	// 落盘：行内的 SelectedFiles 与磁盘 JSON 都要有
	var rowSel []int
	found := false
	for _, r := range s.store.All() {
		if r.ID == tk.ID {
			var ok bool
			rowSel, ok = r.SelectedFilesOf()
			found = ok
		}
	}
	if !found {
		t.Fatal("任务行未落盘 selected_files")
	}
	if len(rowSel) != 2 || rowSel[0] != 0 || rowSel[1] != 2 {
		t.Fatalf("TaskRow.SelectedFiles = %v, want [0 2]", rowSel)
	}
	b, err := os.ReadFile(filepath.Join(dir, "db", "tasks.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"selected_files"`) {
		t.Fatalf("磁盘 JSON 缺 selected_files 键:\n%s", b)
	}
	s.Shutdown() // 与 TestRestartRecovery 同口径：干净落盘点

	// 恢复：新调度器从磁盘读回同一集合
	s2, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Shutdown()
	got2 := s2.SelectedFilesOf(tk.ID)
	if len(got2) != 2 || got2[0] != 0 || got2[1] != 2 {
		t.Fatalf("重启后选中集合 = %v, want [0 2]", got2)
	}
}

// ② 拒绝路径：非 BT / 空集合 / 负数索引 / 不存在的 gid。
func TestSelectBTFiles_RejectsInvalid(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	httpTask, err := s.AddURI([]string{"http://127.0.0.1:9/no-such.bin"}, "", "a.bin")
	if err != nil {
		t.Fatal(err)
	}
	btTask := newMagnetTask(t, s)

	// 非 BT：与 ErrEditBT 同款语义（errors.Is 可判定）
	if err := s.SelectBTFiles(httpTask.ID, []int{0}); !errors.Is(err, ErrSelectNotBT) {
		t.Fatalf("HTTP 任务 err = %v, want ErrSelectNotBT", err)
	}
	// 空集合：全部取消没有意义
	if err := s.SelectBTFiles(btTask.ID, nil); !errors.Is(err, ErrSelectEmpty) {
		t.Fatalf("nil 集合 err = %v, want ErrSelectEmpty", err)
	}
	if err := s.SelectBTFiles(btTask.ID, []int{}); !errors.Is(err, ErrSelectEmpty) {
		t.Fatalf("空切片 err = %v, want ErrSelectEmpty", err)
	}
	// 负数索引
	err = s.SelectBTFiles(btTask.ID, []int{-1, 0})
	if err == nil || !strings.Contains(err.Error(), "不能为负数") {
		t.Fatalf("负数索引 err = %v, want 明确说明", err)
	}
	// 不存在的 gid
	if err := s.SelectBTFiles("nope", []int{0}); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("未知 gid err = %v", err)
	}
	// 全部拒绝路径都不得改变任务状态
	if got := s.SelectedFilesOf(btTask.ID); got != nil {
		t.Fatalf("校验失败后选中集合被写入了: %v", got)
	}
}

// ③ 三态：nil = 全选（不写键）；入参切片不与任务状态共享底层数组。
func TestSelectBTFiles_NilMeansAllAndCopies(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	tk := newMagnetTask(t, s)
	if got := s.SelectedFilesOf(tk.ID); got != nil {
		t.Fatalf("新任务选中集合 = %v, want nil（全选）", got)
	}
	s.Shutdown()

	b, err := os.ReadFile(filepath.Join(dir, "db", "tasks.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"selected_files"`) {
		t.Fatalf("全选时不应写 selected_files（omitempty）:\n%s", b)
	}

	// 入性别名：调用方改自己的切片不得影响任务
	s2, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Shutdown()
	input := []int{1, 3}
	if err := s2.SelectBTFiles(tk.ID, input); err != nil {
		t.Fatalf("SelectBTFiles err = %v", err)
	}
	input[0] = 999
	if got := s2.SelectedFilesOf(tk.ID); len(got) != 2 || got[0] != 1 || got[1] != 3 {
		t.Fatalf("入参切片被别名共享了: %v", got)
	}
}

// ⑤ 状态门：paused 只落盘（有效，下一次 Start 会应用）、不触碰引擎；
// done/error 一律 ErrSelectFinished（REVIEW-P2-20261211：终态落盘永不生效，
// 静默成功会给用户"改了但进度不变"的错觉）。
func TestSelectBTFiles_NonRunningOnlyPersists(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	tk := newMagnetTask(t, s)
	// 暂停态（无会话）：只落盘，返回 nil
	tk.State = StatePaused
	if err := s.SelectBTFiles(tk.ID, []int{1}); err != nil {
		t.Fatalf("暂停态 selectFiles 应只落盘不报错, got %v", err)
	}
	if got := s.SelectedFilesOf(tk.ID); len(got) != 1 || got[0] != 1 {
		t.Fatalf("暂停态选中集合 = %v, want [1]", got)
	}
	s.Shutdown()
	// 落盘后重启仍可读回（用户"改完再点继续"的链路）
	s2, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Shutdown()
	if got := s2.SelectedFilesOf(tk.ID); len(got) != 1 || got[0] != 1 {
		t.Fatalf("重启后暂停态选中集合 = %v, want [1]", got)
	}
}

// ⑤b 终态拒绝（REVIEW-P2-20261211）：done / error 任务返回 ErrSelectFinished，
// 且任务零改动（不落盘、不回显新集合）。
func TestSelectBTFiles_FinishedRejected(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	for _, tc := range []struct {
		state TaskState
		name  string
	}{
		{StateDone, "done"},
		{StateError, "error"},
	} {
		tk := newMagnetTask(t, s)
		tk.State = tc.state
		tk.finishAt()
		// 先给一个基线集合（模拟"完成后想改勾选"）
		if err := s.SelectBTFiles(tk.ID, []int{0}); !errors.Is(err, ErrSelectFinished) {
			t.Fatalf("%s 任务 selectFiles err = %v, want ErrSelectFinished", tc.name, err)
		}
		if got := s.SelectedFilesOf(tk.ID); got != nil {
			t.Fatalf("%s 任务被拒绝后选中集合应保持 nil（零改动），实际 %v", tc.name, got)
		}
		// 错误文案要能指导用户（哨兵 + 当前状态）
		err := s.SelectBTFiles(tk.ID, []int{1})
		if err == nil || !strings.Contains(err.Error(), string(tc.state)) {
			t.Fatalf("%s 任务错误文案应带状态，得到 %v", tc.name, err)
		}
	}
}

// ⑤c 显式空集合的三态恢复（REVIEW-P2-20261211）：存档里写 `"selected_files":[]`
// 的旧行必须恢复成"非 nil 空切片"（取消全部），不能被 omitempty 形态退化成
// nil（全选）；同时缺字段的老档仍恢复 nil。
func TestRestoreSelectedFilesTriState(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "db"), 0o755); err != nil {
		t.Fatal(err)
	}
	rows := `[{"id":"empty-sel","uris":"[\"magnet:?xt=urn:btih:aa\"]","state":"paused",` +
		`"dir":"` + filepath.ToSlash(dir) + `","out":"a","total":0,"done":0,` +
		`"etag":"","last_modified":"","created_at":1700000000,"updated_at":1700000000,` +
		`"selected_files":[]},` +
		`{"id":"no-sel","uris":"[\"magnet:?xt=urn:btih:bb\"]","state":"paused",` +
		`"dir":"` + filepath.ToSlash(dir) + `","out":"b","total":0,"done":0,` +
		`"etag":"","last_modified":"","created_at":1700000000,"updated_at":1700000000}]`
	if err := os.WriteFile(filepath.Join(dir, "db", "tasks.json"), []byte(rows), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	if got := s.SelectedFilesOf("empty-sel"); got == nil || len(got) != 0 {
		t.Fatalf("显式空集恢复 = %v（nil=%v），want 非 nil 空切片", got, got == nil)
	}
	if got := s.SelectedFilesOf("no-sel"); got != nil {
		t.Fatalf("缺字段恢复 = %v, want nil（全选）", got)
	}
	// 真正落一次盘（restore 回来的 store 不 dirty，直接 Flush 是空操作），
	// 断言空集合的键被重新写出——omitempty 缺陷正是"重写即丢键"。
	s.persist(s.Get("empty-sel"))
	s.store.Flush()
	b, err := os.ReadFile(filepath.Join(dir, "db", "tasks.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"selected_files":[`) && !strings.Contains(string(b), `"selected_files": [`) {
		t.Fatalf("空集重新落盘后丢了键（omitempty 回归）:\n%s", b)
	}
}

// ④ 旧存档兼容：行里没有 selected_files → 恢复为 nil（全选，与历史版本一致）。
func TestSelectBTFiles_LegacyArchiveIsAllSelected(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "db"), 0o755); err != nil {
		t.Fatal(err)
	}
	legacy := `[{"id":"legacy1","uris":"[\"magnet:?xt=urn:btih:aa\"]","state":"paused",` +
		`"dir":"` + filepath.ToSlash(dir) + `","out":"old","total":0,"done":0,` +
		`"etag":"","last_modified":"","created_at":1700000000,"updated_at":1700000000}]`
	if err := os.WriteFile(filepath.Join(dir, "db", "tasks.json"), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	if s.Get("legacy1") == nil {
		t.Fatal("旧存档任务未恢复")
	}
	if got := s.SelectedFilesOf("legacy1"); got != nil {
		t.Fatalf("旧存档选中集合 = %v, want nil（全选）", got)
	}
}
