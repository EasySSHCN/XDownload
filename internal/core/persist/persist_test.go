package persist

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/xdownload/xdownload/internal/core/segmenter"
)

// 编译期断言：JSON Store 实现预留的 Backend 接口（R-20261129-010 ③）。
var _ Backend = (*Store)(nil)

func TestStoreRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "db")
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.Upsert(&TaskRow{ID: "t1", State: "running", Dir: "d", Out: "f.bin", Total: 10, Done: 4,
		CreatedAt: 1, Segments: []segmenter.Segment{{ID: 0, Start: 0, End: 9, Done: 4}}})
	s.Flush() // R-20261129-010：模拟 5s 节拍到达，落盘后再重开验证

	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	rows := s2.All()
	if len(rows) != 1 || rows[0].ID != "t1" || rows[0].Done != 4 {
		t.Fatalf("round trip mismatch: %+v", rows)
	}
	if len(rows[0].Segments) != 1 || rows[0].Segments[0].Done != 4 {
		t.Fatal("segments must survive reload")
	}
}

func TestRemove(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "db")
	s, _ := Open(dir)
	s.Upsert(&TaskRow{ID: "t1", CreatedAt: 1})
	s.Remove("t1")
	if len(s.All()) != 0 {
		t.Fatal("row not removed")
	}
}

func TestExportSidecar(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "db")
	s, _ := Open(dir)
	s.Upsert(&TaskRow{ID: "t1", CreatedAt: 1})
	sc := filepath.Join(t.TempDir(), "task.xd")
	if err := s.ExportSidecar("t1", sc); err != nil {
		t.Fatal(err)
	}
	if err := s.ExportSidecar("missing", sc); err == nil {
		t.Fatal("missing task must error")
	}
}

// R-20261129-010：Upsert 不再逐次写盘，只标 dirty；显式 Flush 才落盘一次。
func TestUpsertNoWriteAmplification(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "db")
	s, _ := Open(dir)
	for i := 0; i < 100; i++ { // 模拟 BT 每秒 persist ×100
		s.Upsert(&TaskRow{ID: "t1", Done: int64(i), CreatedAt: 1})
	}
	if s.Flushes() != 0 {
		t.Fatalf("100 upserts caused %d writes, want 0", s.Flushes())
	}
	s.Flush()
	if s.Flushes() != 1 {
		t.Fatalf("flush wrote %d times, want 1", s.Flushes())
	}
	s.Flush() // clean flush is a no-op
	if s.Flushes() != 1 {
		t.Fatalf("clean flush wrote again (%d)", s.Flushes())
	}
}

// R-20261129-010：Run 节拍在窗口内合并多次 Upsert 为 ≤2 次写盘。
func TestHeartbeatMergesWrites(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "db")
	s, _ := Open(dir)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.Run(ctx, 50*time.Millisecond) // 测试用 50ms 节拍
	deadline := time.Now().Add(300 * time.Millisecond)
	n := 0
	for time.Now().Before(deadline) {
		n++
		s.Upsert(&TaskRow{ID: "t1", Done: int64(n), CreatedAt: 1})
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	// 写放大验收：~60 次 Upsert 在 300ms/50ms=最多 6 个节拍内合并，
	// 每节拍最多写 1 次（写次数 ≪ upsert 次数）。
	if f := s.Flushes(); f == 0 || f > 6 {
		t.Fatalf("heartbeat wrote %d times for ~60 upserts, want 1..6", f)
	}
	if len(s.All()) != 1 || s.All()[0].Done == 0 {
		t.Fatal("latest row state lost")
	}
}

// R-20261129-010 验收：kill 模拟——Flush 后进程"死掉"（直接重开），
// 进度与分片位图完整恢复。
func TestKill9Recovery(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "db")
	s, _ := Open(dir)
	s.Upsert(&TaskRow{ID: "t1", State: "running", Dir: "d", Out: "f.bin",
		Total: 100, Done: 42, CreatedAt: 1,
		Segments: []segmenter.Segment{{ID: 0, Start: 0, End: 99, Done: 42}}})
	s.Flush()

	// 模拟 kill -9：不做任何清理，直接用新进程视角重开。
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	rows := s2.All()
	if len(rows) != 1 || rows[0].Done != 42 {
		t.Fatalf("recovery mismatch: %+v", rows)
	}
	if rows[0].Segments[0].Done != 42 {
		t.Fatal("segment bitmap lost on crash recovery")
	}

	// 崩溃窗口语义：Flush 后的 5s 内新 Upsert 丢了是允许的（≤5s），
	// 但已落盘状态必须完整。
	s2.Upsert(&TaskRow{ID: "t1", State: "running", Done: 99, CreatedAt: 1})
	s3, _ := Open(dir) // 此刻"崩溃"
	rows = s3.All()
	if len(rows) != 1 || rows[0].Done != 42 || rows[0].State != "running" {
		t.Fatalf("crash-window state corrupt: %+v", rows)
	}
	if fi, err := os.Stat(filepath.Join(dir, "tasks.json")); err != nil || fi.Size() == 0 {
		t.Fatalf("tasks.json missing/empty after flush: %v %v", fi, err)
	}
}

// R-20261129-010 ②：ImportSidecar 与 ExportSidecar 对称——导出后导入，
// 任务行完整还原；坏文件/错误 magic 报错。
func TestImportSidecar(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "db")
	s, _ := Open(dir)
	orig := &TaskRow{ID: "t1", State: "paused", Dir: "d", Out: "f.bin",
		Total: 10, Done: 4, CreatedAt: 1,
		Segments: []segmenter.Segment{{ID: 0, Start: 0, End: 9, Done: 4}}}
	s.Upsert(orig)
	sc := filepath.Join(t.TempDir(), "task.xd")
	if err := s.ExportSidecar("t1", sc); err != nil {
		t.Fatal(err)
	}

	s2, _ := Open(filepath.Join(t.TempDir(), "db2"))
	row, err := s2.ImportSidecar(sc)
	if err != nil {
		t.Fatal(err)
	}
	if row.ID != "t1" || row.Done != 4 || row.State != "paused" {
		t.Fatalf("imported row mismatch: %+v", row)
	}
	if len(s2.All()) != 1 || s2.All()[0].Out != "f.bin" {
		t.Fatal("imported task not registered in store")
	}
	// 导入结果须可再导出（往返对称）。
	sc2 := filepath.Join(t.TempDir(), "task2.xd")
	if err := s2.ExportSidecar("t1", sc2); err != nil {
		t.Fatal(err)
	}
	// 非法输入：坏 JSON、错 magic、缺 task。
	bad := filepath.Join(t.TempDir(), "bad.xd")
	os.WriteFile(bad, []byte("not json"), 0o644)
	if _, err := s2.ImportSidecar(bad); err == nil {
		t.Fatal("bad json must error")
	}
	os.WriteFile(bad, []byte(`{"magic":"NOPE"}`), 0o644)
	if _, err := s2.ImportSidecar(bad); err == nil {
		t.Fatal("wrong magic must error")
	}
	if _, err := s2.ImportSidecar(filepath.Join(t.TempDir(), "missing.xd")); err == nil {
		t.Fatal("missing file must error")
	}
}
