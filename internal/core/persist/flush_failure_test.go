package persist

// RV-20261213 F1/F5 回归（复审报告-20261213-代码 §1 阻断项 B-2 与 §3 F5）：
//   F1 写失败不得静默丢一轮状态：写成功后才清 dirty；失败保持 dirty=true 供下一拍
//      重试，并写 lastErr。用包内可替换的 writeSnapshot 注入失败（不依赖只读目录，
//      Windows 上只读属性对目录不生效，无法可靠复现）。
//   F5 全链不可解析不得静默当空集：主文件 + 全部备份都坏时置 loadDegraded，
//      与"全新安装"（文件都不存在）区分开。
//
// 抽验方法（"故意弄坏就会红"）：
//   - 把 Flush() 改回 `s.dirty=false; s.flushLocked()` → TestFlushKeepsDirtyOnWriteFailure 红；
//   - 把 readSnapshotChain 里 `s.loadDegraded = true` 删掉 → TestLoadDegraded* 红。

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestFlushKeepsDirtyOnWriteFailure(t *testing.T) {
	dir := t.TempDir()
	s := mustOpen(t, dir)
	s.Upsert(&TaskRow{ID: "t1", State: "active", Done: 7})

	orig := writeSnapshot
	defer func() { writeSnapshot = orig }()
	injected := errors.New("injected: disk full")
	writeSnapshot = func(string, []byte, os.FileMode) error { return injected }

	s.Flush()

	// ① 写失败后 dirty 必须仍为 true（否则本轮状态永远丢，且下一拍不再重试）
	if !s.dirty {
		t.Fatalf("写失败后 dirty 应为 true（否则丢一轮状态），实际 false")
	}
	// ② 错误必须可被 LastError() 读到
	if err := s.LastError(); !errors.Is(err, injected) {
		t.Fatalf("LastError()=%v want %v", err, injected)
	}
	// ③ 没有写成功，不应计入写盘次数，也不应产生主文件
	if n := s.Flushes(); n != 0 {
		t.Fatalf("写失败却计入了 %d 次写盘", n)
	}
	if _, err := os.Stat(filepath.Join(dir, "tasks.json")); err == nil {
		t.Fatalf("写失败不应落盘，但 tasks.json 已存在")
	}

	// ④ 连续两拍都失败：dirty 仍在（可重试语义，不是"只保一轮"）
	s.Flush()
	if !s.dirty {
		t.Fatalf("连续第二拍失败后 dirty 仍应为 true")
	}

	// ⑤ 恢复写成功后，同一 Store 的下一拍能把状态落盘并清 dirty/清 lastErr
	writeSnapshot = orig
	s.Flush()
	if s.dirty {
		t.Fatalf("写成功后 dirty 应为 false")
	}
	if err := s.LastError(); err != nil {
		t.Fatalf("写成功后 LastError 应清空，实际 %v", err)
	}
	if n := s.Flushes(); n != 1 {
		t.Fatalf("恢复后写盘次数=%d want 1", n)
	}

	// ⑥ 落盘内容可被新进程读回（失败期间的状态没有丢）
	s2 := mustOpen(t, dir)
	rows := s2.All()
	if len(rows) != 1 || rows[0].ID != "t1" || rows[0].Done != 7 {
		t.Fatalf("恢复写后回读不完整: %+v", rows)
	}
}

// 干净 flush（无 dirty）在 writeSnapshot 被替换为失败时也不应报错/写盘。
func TestFlushCleanIsNoOpEvenWhenWriterFails(t *testing.T) {
	dir := t.TempDir()
	s := mustOpen(t, dir)

	orig := writeSnapshot
	defer func() { writeSnapshot = orig }()
	calls := 0
	writeSnapshot = func(string, []byte, os.FileMode) error {
		calls++
		return errors.New("injected")
	}
	s.Flush() // dirty=false → 直接返回
	if calls != 0 {
		t.Fatalf("dirty=false 时不应调用写盘，实际调用 %d 次", calls)
	}
}

func TestLoadDegradedWhenWholeChainCorrupt(t *testing.T) {
	dir := t.TempDir()
	corrupt := []byte(`{"schemaVersion":2,"rows":[{"id":`)
	for _, name := range []string{"tasks.json", "tasks.json.bak1", "tasks.json.bak2", "tasks.json.bak3"} {
		if err := os.WriteFile(filepath.Join(dir, name), corrupt, 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	s, err := Open(dir)
	if err != nil {
		t.Fatalf("全链损坏不应拒绝启动（应降级启动）: %v", err)
	}
	if !s.LoadDegraded() {
		t.Fatalf("主文件+全部备份都不可解析时应置 loadDegraded=true")
	}
	if s.LastError() == nil {
		t.Fatalf("全链不可解析时应记录 lastErr（不能静默当空集）")
	}
	if got := len(s.All()); got != 0 {
		t.Fatalf("降级启动的任务集合应为空，实际 %d", got)
	}
}

// 主文件缺失但备份存在却损坏：仍属"降级"（不是全新安装），不能被 firstErr=NotExist 掩盖。
func TestLoadDegradedWhenPrimaryMissingButBackupCorrupt(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tasks.json.bak1"), []byte("{"), 0o644); err != nil {
		t.Fatalf("write bak1: %v", err)
	}
	s := mustOpen(t, dir)
	if !s.LoadDegraded() {
		t.Fatalf("主文件缺失 + 备份损坏应置 loadDegraded=true")
	}
	if s.LastError() == nil {
		t.Fatalf("应记录 lastErr")
	}
}

// 全新目录（文件都不存在）不是降级：不能因为"没有文件"就报降级。
func TestLoadDegradedFalseOnFreshDir(t *testing.T) {
	s := mustOpen(t, t.TempDir())
	if s.LoadDegraded() {
		t.Fatalf("全新目录不应标记降级")
	}
	if err := s.LastError(); err != nil {
		t.Fatalf("全新目录不应有 lastErr，实际 %v", err)
	}
}
