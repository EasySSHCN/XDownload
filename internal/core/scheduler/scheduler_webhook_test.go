package scheduler

// R-20261207-004：任务终态 webhook 挂点验收。
//   - HTTP 成功/失败终态 → WebhookNotifier 收到对应事件 + OnSuccessCmd 钩子
//   - notifier 未注入 / webhook.URL 空 → 零行为差异（任务照常完成）
//   - BT 做种停止挂点依赖 bt.Manager（重网络栈），由 scheduler.go 挂点代码
//     走同一 notifyTerminal 通道，此处以 HTTP 路径验收为准。

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/xdownload/xdownload/internal/config"
	"github.com/xdownload/xdownload/internal/webhook"
)

// recordingNotifier 记录型假通知器（接口实现面校验）。
type recordingNotifier struct {
	mu     sync.Mutex
	events []webhook.TaskEvent
	cmds   []string
}

func (r *recordingNotifier) Notify(evt webhook.TaskEvent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, evt)
	return nil
}

func (r *recordingNotifier) RunOnSuccessCmd(path string, size int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cmds = append(r.cmds, path)
	return nil
}

func (r *recordingNotifier) snapshot() ([]webhook.TaskEvent, []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]webhook.TaskEvent{}, r.events...), append([]string{}, r.cmds...)
}

// waitForState 轮询等待任务到达目标状态。
func waitForState(t *testing.T, s *Scheduler, id string, want TaskState) *Task {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if tk := s.Get(id); tk != nil && tk.State == want {
			return tk
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("task %s not in state %s (got %+v)", id, want, s.Get(id))
	return nil
}

// waitForEvents 轮询等待通知器收到 n 个事件（挂点异步派发）。
func waitForEvents(rec *recordingNotifier, n int) []webhook.TaskEvent {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if evs, _ := rec.snapshot(); len(evs) >= n {
			evs, _ := rec.snapshot()
			return evs
		}
		time.Sleep(20 * time.Millisecond)
	}
	evs, _ := rec.snapshot()
	return evs
}

// waitForCmds 轮询等待下载后命令被调用 n 次（与事件派发是两个独立 goroutine，
// 不能在收到事件后立即断言命令次数——终审修正的稳定性回归线）。
func waitForCmds(rec *recordingNotifier, n int) []string {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, cmds := rec.snapshot(); len(cmds) >= n {
			_, cmds := rec.snapshot()
			return cmds
		}
		time.Sleep(20 * time.Millisecond)
	}
	_, cmds := rec.snapshot()
	return cmds
}

func TestWebhookNotifyOnSuccess(t *testing.T) {
	content := []byte("hello webhook payload")
	srv, _ := rangeServer(t, content, `"w-etag"`)
	defer srv.Close()

	rec := &recordingNotifier{}
	s, err := New(t.TempDir(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	s.SetNotifier(rec)

	tk, err := s.AddURI([]string{srv.URL + "/file.bin"}, "", "out.bin")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(tk.ID); err != nil {
		t.Fatal(err)
	}
	done := waitForState(t, s, tk.ID, StateDone)

	evs := waitForEvents(rec, 1)
	if len(evs) != 1 {
		t.Fatalf("events = %d, want 1: %+v", len(evs), evs)
	}
	e := evs[0]
	if e.State != webhook.StateSuccess {
		t.Fatalf("state = %q, want %q", e.State, webhook.StateSuccess)
	}
	if e.ID != tk.ID || e.Name != "out.bin" || e.TotalBytes != int64(len(content)) {
		t.Fatalf("event identity mismatch: %+v (task %+v)", e, done)
	}
	if e.Error != "" {
		t.Fatalf("success event must not carry error, got %q", e.Error)
	}
	if e.ElapsedMs < 0 {
		t.Fatalf("negative elapsed: %d", e.ElapsedMs)
	}
	// success 终态必须触发 OnSuccessCmd 钩子（{{path}} 用完整文件路径）。
	cmds := waitForCmds(rec, 1)
	if len(cmds) != 1 || cmds[0] != filepath.Join(done.Dir, "out.bin") {
		t.Fatalf("on-success cmd calls = %q, want exactly once with full file path", cmds)
	}
}

// blockingNotifier 的 Notify 阻塞到 release 关闭（模拟 webhook 端点故障时的
// 退避重试期间），RunOnSuccessCmd 沿用记录型实现。
type blockingNotifier struct {
	recordingNotifier
	started chan struct{}
	release chan struct{}
}

func (b *blockingNotifier) Notify(evt webhook.TaskEvent) error {
	b.started <- struct{}{}
	<-b.release
	return nil
}

// TestWebhookCmdNotBlockedByNotify webhook 外呼与下载后命令是两路独立派发：
// Notify 仍在阻塞（重试退避中）时，下载后命令必须已经触发。
func TestWebhookCmdNotBlockedByNotify(t *testing.T) {
	srv, _ := rangeServer(t, []byte("decoupled"), `"d-etag"`)
	defer srv.Close()

	b := &blockingNotifier{started: make(chan struct{}, 1), release: make(chan struct{})}
	s, err := New(t.TempDir(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	defer close(b.release) // 兜底释放，避免 Shutdown 后 goroutine 泄漏
	s.SetNotifier(b)

	tk, err := s.AddURI([]string{srv.URL + "/d.bin"}, "", "d.bin")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(tk.ID); err != nil {
		t.Fatal(err)
	}
	waitForState(t, s, tk.ID, StateDone)
	select {
	case <-b.started: // webhook 派发已进入阻塞
	case <-time.After(5 * time.Second):
		t.Fatal("Notify 未被调用")
	}
	cmds := waitForCmds(&b.recordingNotifier, 1)
	if len(cmds) != 1 {
		t.Fatalf("Notify 阻塞期间下载后命令仍未触发: %q", cmds)
	}
}

func TestWebhookNotifyOnFail(t *testing.T) {
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := dead.URL
	dead.Close() // 立即下线 → probe 全源失败

	rec := &recordingNotifier{}
	s, err := New(t.TempDir(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	s.SetNotifier(rec)

	tk, err := s.AddURI([]string{deadURL + "/f.bin"}, "", "f.bin")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(tk.ID); err != nil {
		t.Fatal(err)
	}
	waitForState(t, s, tk.ID, StateError)

	evs := waitForEvents(rec, 1)
	if len(evs) != 1 {
		t.Fatalf("events = %d, want 1: %+v", len(evs), evs)
	}
	if evs[0].State != webhook.StateFail {
		t.Fatalf("state = %q, want %q", evs[0].State, webhook.StateFail)
	}
	if evs[0].Error == "" {
		t.Fatal("fail event must carry error message")
	}
	if _, cmds := rec.snapshot(); len(cmds) != 0 {
		t.Fatalf("fail terminal must not run on-success cmd, got %d", len(cmds))
	}
}

func TestWebhookDisabledZeroBehavior(t *testing.T) {
	// webhook.URL 为空（默认）时接入也必须零行为：任务照常完成、无外呼、
	// OnSuccessCmd 无操作（webhook 包内部 Enabled=false 短路）。
	srv, _ := rangeServer(t, []byte("zz"), `"z-etag"`)
	defer srv.Close()

	s, err := New(t.TempDir(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	s.SetNotifier(webhook.New(config.WebhookCfg{})) // URL 空 = 禁用

	tk, err := s.AddURI([]string{srv.URL + "/z.bin"}, "", "z.bin")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(tk.ID); err != nil {
		t.Fatal(err)
	}
	waitForState(t, s, tk.ID, StateDone)
}

func TestWebhookHLSNotifyOnSuccess(t *testing.T) {
	// HLS 终态挂点：成功后收到 success 事件，TotalBytes 为真实字节量（非片数）。
	srv, raw, _ := hlsSchedServer(t)

	rec := &recordingNotifier{}
	s, err := New(t.TempDir(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	s.SetNotifier(rec)

	tk, err := s.AddURI([]string{srv.URL + "/pl.m3u8"}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(tk.ID); err != nil {
		t.Fatal(err)
	}
	waitForState(t, s, tk.ID, StateDone)

	evs := waitForEvents(rec, 1)
	if len(evs) != 1 {
		t.Fatalf("events = %d, want 1: %+v", len(evs), evs)
	}
	if evs[0].State != webhook.StateSuccess {
		t.Fatalf("state = %q, want %q", evs[0].State, webhook.StateSuccess)
	}
	if evs[0].TotalBytes != int64(len(raw)) {
		t.Fatalf("TotalBytes = %d, want real bytes %d", evs[0].TotalBytes, len(raw))
	}
}
