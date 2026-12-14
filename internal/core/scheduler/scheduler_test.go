package scheduler

import "testing"

// R-20261129-010 验收：进程中断（kill 模拟）后 restart，任务从磁盘恢复，
// 进度与状态正确；关停前 Flush 保证终态不丢。
func TestRestartRecovery(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	t1, err := s.AddURI([]string{"http://127.0.0.1:1/no-such.bin"}, "", "a.bin")
	if err != nil {
		t.Fatal(err)
	}
	s.Shutdown() // 触发统一 Flush（kill 模拟里等价于最后一次干净落盘点）

	s2, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Shutdown()
	rows := s2.List(nil)
	if len(rows) != 1 {
		t.Fatalf("restart lost tasks: got %d", len(rows))
	}
	got := rows[0]
	if got.ID != t1.ID || got.Out != "a.bin" || got.Dir == "" {
		t.Fatalf("restart mismatch: gid=%s out=%s dir=%s", got.ID, got.Out, got.Dir)
	}
	if got.State != StateError && got.State != StateProbing && got.State != StatePaused {
		t.Fatalf("unexpected restored state: %s", got.State)
	}
	if got.Created().IsZero() {
		t.Fatal("created time lost on restart")
	}
}

// BTERR-20261202 验收：error 任务失败原因（ErrMsg）必须落盘并在重启后恢复，
// 否则 UI 上 error 任务只显示 0% 无进展，用户看不到"为什么失败"。
func TestErrorMessageSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	t1, err := s.AddURI([]string{"http://127.0.0.1:1/no-such.bin"}, "", "a.bin")
	if err != nil {
		t.Fatal(err)
	}
	const wantMsg = "获取磁力元数据超时：180 秒内未连接到任何节点/做种"
	t1.State, t1.ErrMsg = StateError, wantMsg
	t1.finishAt()
	s.persist(t1)
	s.store.Flush() // 与 runBTTask 错误终态路径同口径：立即落盘
	s.Shutdown()

	s2, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Shutdown()
	got := s2.Get(t1.ID)
	if got == nil {
		t.Fatal("error task lost after restart")
	}
	if got.State != StateError {
		t.Fatalf("restored state = %s, want error", got.State)
	}
	if got.ErrMsg != wantMsg {
		t.Fatalf("error message lost after restart: got %q", got.ErrMsg)
	}
}
