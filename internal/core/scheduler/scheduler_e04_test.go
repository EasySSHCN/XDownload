package scheduler

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xdownload/xdownload/internal/core/persist"
)

// ---- E-04 测试夹具：可控本地 HTTP 源（Range/闸门/故障路径/并发峰值） ----

type e04SchedServer struct {
	srv        *httptest.Server
	payload    []byte
	chunkSleep time.Duration
	mu         sync.Mutex
	gates      map[string]chan struct{}
	failUntil  map[string]time.Time
	active     map[string]int
	peak       map[string]int
}

func newE04SchedServer(t *testing.T, payload []byte, chunkSleep time.Duration) *e04SchedServer {
	t.Helper()
	s := &e04SchedServer{
		payload: payload, chunkSleep: chunkSleep,
		gates: map[string]chan struct{}{}, failUntil: map[string]time.Time{},
		active: map[string]int{}, peak: map[string]int{},
	}
	s.srv = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.srv.Close)
	return s
}

// gate 让该路径的 GET 在写出任何 body 前阻塞，直到 open(path) 或请求被取消。
func (s *e04SchedServer) gate(path string) {
	s.mu.Lock()
	if _, ok := s.gates[path]; !ok {
		s.gates[path] = make(chan struct{})
	}
	s.mu.Unlock()
}

func (s *e04SchedServer) open(path string) {
	s.mu.Lock()
	ch := s.gates[path]
	if ch != nil {
		select {
		case <-ch:
		default:
			close(ch)
		}
	}
	s.mu.Unlock()
}

// failPath 让该路径在测试期间持续返回 404（HEAD/GET 都失败 → 探测失败）。
func (s *e04SchedServer) failPath(path string) {
	s.mu.Lock()
	s.failUntil[path] = time.Now().Add(time.Hour)
	s.mu.Unlock()
}

func (s *e04SchedServer) unfailPath(path string) {
	s.mu.Lock()
	delete(s.failUntil, path)
	s.mu.Unlock()
}

func (s *e04SchedServer) peakFor(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.peak[path]
}

func (s *e04SchedServer) handle(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	s.mu.Lock()
	failing := time.Now().Before(s.failUntil[path])
	s.mu.Unlock()
	if failing {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	size := int64(len(s.payload))
	if r.Method == http.MethodHead {
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		w.WriteHeader(http.StatusOK)
		return
	}
	s.mu.Lock()
	gate := s.gates[path]
	s.active[path]++
	if s.active[path] > s.peak[path] {
		s.peak[path] = s.active[path]
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.active[path]--
		s.mu.Unlock()
	}()
	if gate != nil {
		select {
		case <-gate:
		case <-r.Context().Done():
			return
		}
	}
	start, end := int64(0), size-1
	if rng := r.Header.Get("Range"); rng != "" {
		if _, err := fmt.Sscanf(rng, "bytes=%d-%d", &start, &end); err != nil {
			http.Error(w, "bad range", http.StatusBadRequest)
			return
		}
		if start < 0 {
			start = 0
		}
		if end >= size {
			end = size - 1
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
		w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
		w.WriteHeader(http.StatusPartialContent)
	} else {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		w.WriteHeader(http.StatusOK)
	}
	const chunk = 32 << 10
	for pos := start; pos <= end; {
		if s.chunkSleep > 0 {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(s.chunkSleep):
			}
		}
		n := int64(chunk)
		if end-pos+1 < n {
			n = end - pos + 1
		}
		if _, err := w.Write(s.payload[pos : pos+n]); err != nil {
			return
		}
		pos += n
	}
}

func e04Payload(size int) []byte {
	p := make([]byte, size)
	x := uint32(0x9e3779b9)
	for i := range p {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		p[i] = byte(x)
	}
	return p
}

func waitTaskState(t *testing.T, s *Scheduler, id string, want TaskState, timeout time.Duration) *Task {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if tk := s.Get(id); tk != nil && tk.State == want {
			return tk
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("task %s not in state %s within %v (got %+v)", id, want, timeout, s.Get(id))
	return nil
}

func waitRunningCount(t *testing.T, s *Scheduler, want int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		n := s.running
		s.mu.Unlock()
		if n == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.mu.Lock()
	n := s.running
	s.mu.Unlock()
	t.Fatalf("scheduler running slots = %d, want %d", n, want)
}

func queueLen(s *Scheduler) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.queue)
}

// ---- 项 1：时间戳跨会话 ----

func TestE04TaskTimesLifecycleAndPersist(t *testing.T) {
	payload := e04Payload(2048)
	srv := newE04SchedServer(t, payload, 0)
	srv.gate("/t")
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatalf("new scheduler: %v", err)
	}
	t.Cleanup(func() { s.Shutdown() })

	tk, err := s.AddURI([]string{srv.srv.URL + "/t"}, dir, "t.bin")
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	id := tk.ID
	if st, ct := s.TaskTimes(id); st != nil || ct != nil {
		t.Fatalf("new task times = %v/%v, want nil/nil", st, ct)
	}
	if err := s.Start(id); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitTaskState(t, s, id, StateRunning, 10*time.Second)
	st, ct := s.TaskTimes(id)
	if st == nil || ct != nil {
		t.Fatalf("running times = %v/%v, want started/nil", st, ct)
	}
	started := *st

	// 暂停：startedAt 保持，completedAt 仍为 nil；落盘值一致。
	if err := s.Pause(id); err != nil {
		t.Fatalf("pause: %v", err)
	}
	waitTaskState(t, s, id, StatePaused, 5*time.Second)
	st, ct = s.TaskTimes(id)
	if st == nil || *st != started || ct != nil {
		t.Fatalf("paused times = %v/%v, want started=%d / nil", st, ct, started)
	}
	s.Shutdown()

	raw, err := os.ReadFile(filepath.Join(dir, "db", "tasks.json"))
	if err != nil {
		t.Fatalf("read tasks.json: %v", err)
	}
	text := string(raw)
	if !strings.Contains(text, fmt.Sprintf(`"started_at": %d`, started)) ||
		!strings.Contains(text, `"completed_at": null`) {
		t.Fatalf("tasks.json does not carry paused times:\n%s", text)
	}

	// 跨会话（暂停态）：startedAt 保留、completedAt 为 nil。
	s2, err := New(dir, 2)
	if err != nil {
		t.Fatalf("new scheduler 2: %v", err)
	}
	t.Cleanup(func() { s2.Shutdown() })
	st, ct = s2.TaskTimes(id)
	if st == nil || *st != started || ct != nil {
		t.Fatalf("restored paused times = %v/%v, want %d/nil", st, ct, started)
	}

	// 恢复后完成：startedAt 不重置，completedAt 写新值；重启后保留。
	srv.open("/t")
	if err := s2.Start(id); err != nil {
		t.Fatalf("resume: %v", err)
	}
	waitTaskState(t, s2, id, StateDone, 15*time.Second)
	st, ct = s2.TaskTimes(id)
	if st == nil || *st != started || ct == nil || *ct < started {
		t.Fatalf("completed times = %v/%v, want started=%d completed>=started", st, ct, started)
	}
	completed := *ct
	s2.Shutdown()

	s3, err := New(dir, 2)
	if err != nil {
		t.Fatalf("new scheduler 3: %v", err)
	}
	t.Cleanup(func() { s3.Shutdown() })
	st, ct = s3.TaskTimes(id)
	if st == nil || *st != started || ct == nil || *ct != completed {
		t.Fatalf("restored completed times = %v/%v, want %d/%d", st, ct, started, completed)
	}
}

func TestE04TaskTimesRetryAndLegacy(t *testing.T) {
	payload := e04Payload(2048)
	srv := newE04SchedServer(t, payload, 0)
	srv.failPath("/flaky")
	srv.gate("/flaky")
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatalf("new scheduler: %v", err)
	}
	t.Cleanup(func() { s.Shutdown() })

	tk, err := s.AddURI([]string{srv.srv.URL + "/flaky"}, dir, "flaky.bin")
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	id := tk.ID
	if err := s.Start(id); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitTaskState(t, s, id, StateError, 10*time.Second)
	st, ct := s.TaskTimes(id)
	if st != nil || ct == nil {
		t.Fatalf("probe-failed times = %v/%v, want nil/completed", st, ct)
	}
	oldCompleted := *ct

	// 让时钟进入下一秒，确保重试终态值与失败值可区分。
	time.Sleep(1100 * time.Millisecond)
	srv.unfailPath("/flaky")
	if err := s.Start(id); err != nil {
		t.Fatalf("retry start: %v", err)
	}
	// 重试启动即清 completedAt；任务被 GET 闸门卡在 running，startedAt 首次写入。
	waitTaskState(t, s, id, StateRunning, 10*time.Second)
	st, ct = s.TaskTimes(id)
	if st == nil || ct != nil {
		t.Fatalf("after retry enter running: times = %v/%v, want started/nil", st, ct)
	}
	firstStarted := *st
	srv.open("/flaky")
	waitTaskState(t, s, id, StateDone, 15*time.Second)
	st, ct = s.TaskTimes(id)
	if st == nil || *st != firstStarted || ct == nil || *ct <= oldCompleted {
		t.Fatalf("retry completed times = %v/%v, want started=%d completed>%d", st, ct, firstStarted, oldCompleted)
	}
	doneCompleted := *ct

	// 重启后 completedAt 为本次重试的新值。
	s.Shutdown()
	s2, err := New(dir, 2)
	if err != nil {
		t.Fatalf("new scheduler 2: %v", err)
	}
	t.Cleanup(func() { s2.Shutdown() })
	st, ct = s2.TaskTimes(id)
	if st == nil || *st != firstStarted || ct == nil || *ct != doneCompleted {
		t.Fatalf("restored retry times = %v/%v, want %d/%d", st, ct, firstStarted, doneCompleted)
	}
}

func TestE04TaskTimesLegacyRow(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "db")
	if err := os.MkdirAll(db, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	legacy := `{"schemaVersion":2,"rows":[` +
		`{"id":"legacy-e04","uris":"[\"http://127.0.0.1:9/x.bin\"]","state":"paused",` +
		`"dir":"D:\\d","out":"x.bin","total":10,"done":4,"etag":"","last_modified":"",` +
		`"created_at":1700000000,"updated_at":1700000000}]}`
	if err := os.WriteFile(filepath.Join(db, "tasks.json"), []byte(legacy), 0o644); err != nil {
		t.Fatalf("write legacy: %v", err)
	}
	s, err := New(dir, 2)
	if err != nil {
		t.Fatalf("new scheduler: %v", err)
	}
	t.Cleanup(func() { s.Shutdown() })
	st, ct := s.TaskTimes("legacy-e04")
	if st != nil || ct != nil {
		t.Fatalf("legacy row times = %v/%v, want nil/nil", st, ct)
	}
	// 触发一次 persist+Flush：新键以显式 null 落盘。
	if err := s.Pause("legacy-e04"); err != nil {
		t.Fatalf("pause legacy: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(db, "tasks.json"))
	if err != nil {
		t.Fatalf("read tasks.json: %v", err)
	}
	text := string(raw)
	if !strings.Contains(text, `"started_at": null`) || !strings.Contains(text, `"completed_at": null`) {
		t.Fatalf("legacy row did not gain explicit null time keys:\n%s", text)
	}
	s.Shutdown()
	s2, err := New(dir, 2)
	if err != nil {
		t.Fatalf("new scheduler 2: %v", err)
	}
	t.Cleanup(func() { s2.Shutdown() })
	if st, ct := s2.TaskTimes("legacy-e04"); st != nil || ct != nil {
		t.Fatalf("re-restored legacy times = %v/%v, want nil/nil", st, ct)
	}
}

// ---- 项 2：maxConcurrent 闸门 ----

func TestE04ConcurrencyGateFIFOPauseRemove(t *testing.T) {
	srv := newE04SchedServer(t, e04Payload(1024), 0)
	dir := t.TempDir()
	s, err := New(dir, 1)
	if err != nil {
		t.Fatalf("new scheduler: %v", err)
	}
	t.Cleanup(func() { s.Shutdown() })

	for _, p := range []string{"/a", "/b", "/c"} {
		srv.gate(p)
	}
	add := func(p string, out string) string {
		t.Helper()
		tk, aerr := s.AddURI([]string{srv.srv.URL + p}, dir, out)
		if aerr != nil {
			t.Fatalf("add %s: %v", p, aerr)
		}
		return tk.ID
	}
	a, b, c := add("/a", "a.bin"), add("/b", "b.bin"), add("/c", "c.bin")

	if err := s.Start(a); err != nil {
		t.Fatalf("start a: %v", err)
	}
	waitTaskState(t, s, a, StateRunning, 10*time.Second)
	if err := s.Start(b); err != nil {
		t.Fatalf("start b: %v", err)
	}
	if err := s.Start(c); err != nil {
		t.Fatalf("start c: %v", err)
	}
	waitTaskState(t, s, b, StateWaiting, 5*time.Second)
	waitTaskState(t, s, c, StateWaiting, 5*time.Second)
	if q := queueLen(s); q != 2 {
		t.Fatalf("queue len = %d, want 2", q)
	}

	// 等待中任务二次 Start 幂等 nil；运行中任务二次 Start 返回 ErrAlreadyStarting。
	if err := s.Start(b); err != nil {
		t.Fatalf("second Start on waiting task must be nil, got %v", err)
	}
	if tk := s.Get(b); tk.State != StateWaiting {
		t.Fatalf("waiting task state changed by idempotent Start: %s", tk.State)
	}
	if err := s.Start(a); !errors.Is(err, ErrAlreadyStarting) {
		t.Fatalf("Start on running task err = %v, want ErrAlreadyStarting", err)
	}

	// 释放 a → 完成 → 槽释放 → FIFO 补位 b（c 仍等待）。
	srv.open("/a")
	waitTaskState(t, s, a, StateDone, 15*time.Second)
	waitTaskState(t, s, b, StateRunning, 15*time.Second)
	if tk := s.Get(c); tk.State != StateWaiting {
		t.Fatalf("FIFO violated: c state = %s while b runs", tk.State)
	}

	// Pause 运行中的 b → goroutine 退出释放槽 → c 补位；b 的 startedAt 保留、
	// completedAt 为 nil。
	if err := s.Pause(b); err != nil {
		t.Fatalf("pause b: %v", err)
	}
	waitTaskState(t, s, b, StatePaused, 5*time.Second)
	waitTaskState(t, s, c, StateRunning, 15*time.Second)
	st, ct := s.TaskTimes(b)
	if st == nil || ct != nil {
		t.Fatalf("paused-b times = %v/%v, want started/nil", st, ct)
	}

	// Remove 运行中的 c → 取消、移出任务表；队列已空，槽归零。
	if err := s.Remove(c); err != nil {
		t.Fatalf("remove c: %v", err)
	}
	if tk := s.Get(c); tk != nil {
		t.Fatalf("removed task still present: %+v", tk)
	}
	waitRunningCount(t, s, 0, 10*time.Second)
	if q := queueLen(s); q != 0 {
		t.Fatalf("queue len after remove = %d, want 0", q)
	}
}

func TestE04SetMaxConcurrentRaiseLower(t *testing.T) {
	srv := newE04SchedServer(t, e04Payload(1024), 0)
	dir := t.TempDir()
	s, err := New(dir, 1)
	if err != nil {
		t.Fatalf("new scheduler: %v", err)
	}
	t.Cleanup(func() { s.Shutdown() })

	for _, p := range []string{"/a", "/b", "/c", "/d", "/e"} {
		srv.gate(p)
	}
	add := func(p string) string {
		t.Helper()
		tk, aerr := s.AddURI([]string{srv.srv.URL + p}, dir, strings.TrimPrefix(p, "/")+".bin")
		if aerr != nil {
			t.Fatalf("add %s: %v", p, aerr)
		}
		return tk.ID
	}
	a, b, c := add("/a"), add("/b"), add("/c")
	for _, id := range []string{a, b, c} {
		if err := s.Start(id); err != nil {
			t.Fatalf("start %s: %v", id, err)
		}
	}
	waitTaskState(t, s, a, StateRunning, 10*time.Second)
	waitTaskState(t, s, b, StateWaiting, 5*time.Second)
	waitTaskState(t, s, c, StateWaiting, 5*time.Second)

	// 提高上限到 3：立即补位所有等待任务。
	s.SetMaxConcurrent(3)
	waitTaskState(t, s, b, StateRunning, 10*time.Second)
	waitTaskState(t, s, c, StateRunning, 10*time.Second)

	// 降低上限到 1：运行中的三个任务继续，不被抢占；新任务排队。
	s.SetMaxConcurrent(1)
	time.Sleep(120 * time.Millisecond)
	for _, id := range []string{a, b, c} {
		if tk := s.Get(id); tk.State != StateRunning {
			t.Fatalf("lowering maxConcurrent preempted running task %s: %s", id, tk.State)
		}
	}
	d, e := add("/d"), add("/e")
	if err := s.Start(d); err != nil {
		t.Fatalf("start d: %v", err)
	}
	if err := s.Start(e); err != nil {
		t.Fatalf("start e: %v", err)
	}
	waitTaskState(t, s, d, StateWaiting, 5*time.Second)
	waitTaskState(t, s, e, StateWaiting, 5*time.Second)

	// 完成 a（running 3→2，仍 ≥1）：不补位。
	srv.open("/a")
	waitTaskState(t, s, a, StateDone, 15*time.Second)
	time.Sleep(100 * time.Millisecond)
	if tk := s.Get(d); tk.State != StateWaiting {
		t.Fatalf("d dispatched too early after a done: %s", tk.State)
	}
	// 完成 b（running 2→1，仍不小于 1）：不补位。
	srv.open("/b")
	waitTaskState(t, s, b, StateDone, 15*time.Second)
	time.Sleep(100 * time.Millisecond)
	if tk := s.Get(d); tk.State != StateWaiting {
		t.Fatalf("d dispatched too early after b done: %s", tk.State)
	}
	// 完成 c（running 1→0 < 1）：d 补位启动，e 继续等待。
	srv.open("/c")
	waitTaskState(t, s, c, StateDone, 15*time.Second)
	waitTaskState(t, s, d, StateRunning, 15*time.Second)
	if tk := s.Get(e); tk.State != StateWaiting {
		t.Fatalf("e state = %s while d runs", tk.State)
	}
	// d 完成 → e 补位并完成。
	srv.open("/d")
	waitTaskState(t, s, d, StateDone, 15*time.Second)
	waitTaskState(t, s, e, StateRunning, 15*time.Second)
	srv.open("/e")
	waitTaskState(t, s, e, StateDone, 15*time.Second)
	waitRunningCount(t, s, 0, 10*time.Second)
}

func TestE04WaitingPauseRemoveAndRestart(t *testing.T) {
	srv := newE04SchedServer(t, e04Payload(1024), 0)
	dir := t.TempDir()
	s, err := New(dir, 1)
	if err != nil {
		t.Fatalf("new scheduler: %v", err)
	}
	t.Cleanup(func() { s.Shutdown() })

	for _, p := range []string{"/x", "/y", "/z"} {
		srv.gate(p)
	}
	add := func(p string) string {
		t.Helper()
		tk, aerr := s.AddURI([]string{srv.srv.URL + p}, dir, strings.TrimPrefix(p, "/")+".bin")
		if aerr != nil {
			t.Fatalf("add %s: %v", p, aerr)
		}
		return tk.ID
	}
	x, y := add("/x"), add("/y")
	if err := s.Start(x); err != nil {
		t.Fatalf("start x: %v", err)
	}
	waitTaskState(t, s, x, StateRunning, 10*time.Second)
	if err := s.Start(y); err != nil {
		t.Fatalf("start y: %v", err)
	}
	waitTaskState(t, s, y, StateWaiting, 5*time.Second)

	// Pause 等待中的 y：移出队列、置 paused，不影响运行中的 x。
	if err := s.Pause(y); err != nil {
		t.Fatalf("pause waiting y: %v", err)
	}
	waitTaskState(t, s, y, StatePaused, 5*time.Second)
	if q := queueLen(s); q != 0 {
		t.Fatalf("queue len after pausing waiting task = %d, want 0", q)
	}
	if tk := s.Get(x); tk.State != StateRunning {
		t.Fatalf("pausing waiting task disturbed running x: %s", tk.State)
	}
	if st, ct := s.TaskTimes(y); st != nil || ct != nil {
		t.Fatalf("never-started waiting task times = %v/%v, want nil/nil", st, ct)
	}

	// 再次 Start y → 重新入队（x 仍占槽）。
	if err := s.Start(y); err != nil {
		t.Fatalf("restart waiting y: %v", err)
	}
	waitTaskState(t, s, y, StateWaiting, 5*time.Second)

	// Remove 等待中的 y：移出队列并从任务表删除；x 不受影响。
	if err := s.Remove(y); err != nil {
		t.Fatalf("remove waiting y: %v", err)
	}
	if tk := s.Get(y); tk != nil {
		t.Fatalf("removed waiting task still present: %+v", tk)
	}
	if q := queueLen(s); q != 0 {
		t.Fatalf("queue len after removing waiting task = %d, want 0", q)
	}
	if tk := s.Get(x); tk.State != StateRunning {
		t.Fatalf("removing waiting task disturbed running x: %s", tk.State)
	}

	// 再加入 z 并 Start（等待），随后 Shutdown：运行中的 x 与等待中的 z
	// 重启后都为 paused，队列为空。
	z := add("/z")
	if err := s.Start(z); err != nil {
		t.Fatalf("start z: %v", err)
	}
	waitTaskState(t, s, z, StateWaiting, 5*time.Second)
	s.Shutdown()

	s2, err := New(dir, 1)
	if err != nil {
		t.Fatalf("new scheduler 2: %v", err)
	}
	t.Cleanup(func() { s2.Shutdown() })
	if tk := s2.Get(x); tk == nil || tk.State != StatePaused {
		t.Fatalf("restored x = %+v, want paused", s2.Get(x))
	}
	if tk := s2.Get(z); tk == nil || tk.State != StatePaused {
		t.Fatalf("restored z = %+v, want paused (waiting must not auto-start)", s2.Get(z))
	}
	if q := queueLen(s2); q != 0 {
		t.Fatalf("restored queue len = %d, want 0", q)
	}
	if st, ct := s2.TaskTimes(x); st == nil || ct != nil {
		t.Fatalf("restored running-paused x times = %v/%v, want started/nil", st, ct)
	}
	if st, ct := s2.TaskTimes(z); st != nil || ct != nil {
		t.Fatalf("restored waiting z times = %v/%v, want nil/nil", st, ct)
	}
}

func TestE04ConcurrencyGateHLS(t *testing.T) {
	srv := newE04SchedServer(t, e04Payload(1024), 0)
	srv.gate("/slow")
	dir := t.TempDir()
	s, err := New(dir, 1)
	if err != nil {
		t.Fatalf("new scheduler: %v", err)
	}
	t.Cleanup(func() { s.Shutdown() })

	slow, err := s.AddURI([]string{srv.srv.URL + "/slow"}, dir, "slow.bin")
	if err != nil {
		t.Fatalf("add slow: %v", err)
	}
	if err := s.Start(slow.ID); err != nil {
		t.Fatalf("start slow: %v", err)
	}
	waitTaskState(t, s, slow.ID, StateRunning, 10*time.Second)

	// HLS 任务同样过闸门：槽满时等待，不直接启动。
	hlsTask, err := s.AddHLS([]string{"http://127.0.0.1:1/x.m3u8"}, dir, "x.ts")
	if err != nil {
		t.Fatalf("add hls: %v", err)
	}
	if err := s.Start(hlsTask.ID); err != nil {
		t.Fatalf("start hls: %v", err)
	}
	waitTaskState(t, s, hlsTask.ID, StateWaiting, 5*time.Second)

	// 释放 slow → HLS 补位启动（探测不可达源 → error 终态，证明确实被启动）。
	srv.open("/slow")
	waitTaskState(t, s, slow.ID, StateDone, 15*time.Second)
	waitTaskState(t, s, hlsTask.ID, StateError, 20*time.Second)
	st, ct := s.TaskTimes(hlsTask.ID)
	if st == nil || ct == nil {
		t.Fatalf("hls task times = %v/%v, want started/completed", st, ct)
	}
}

// ---- 项 3：connections 透传/默认/持久化/端到端 ----

func TestE04ConnectionsResolutionAndPersist(t *testing.T) {
	srv := newE04SchedServer(t, e04Payload(1024), 0)
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatalf("new scheduler: %v", err)
	}
	t.Cleanup(func() { s.Shutdown() })

	if d := s.defaultConnections(); d != 32 {
		t.Fatalf("initial defaultConnections = %d, want 32", d)
	}
	for _, tc := range []struct{ set, want int }{{0, 32}, {65, 64}, {1000, 64}, {-5, 1}, {3, 3}, {1, 1}, {64, 64}} {
		s.SetDefaultConnections(tc.set)
		if d := s.defaultConnections(); d != tc.want {
			t.Fatalf("SetDefaultConnections(%d) -> %d, want %d", tc.set, d, tc.want)
		}
	}
	s.SetDefaultConnections(3)

	tx, err := s.AddURIOpts([]string{srv.srv.URL + "/x"}, dir, "x.bin", TaskOpts{Connections: 5})
	if err != nil {
		t.Fatalf("add x: %v", err)
	}
	td, err := s.AddURI([]string{srv.srv.URL + "/d"}, dir, "d.bin")
	if err != nil {
		t.Fatalf("add d: %v", err)
	}
	tbad, err := s.AddURIOpts([]string{srv.srv.URL + "/bad"}, dir, "bad.bin", TaskOpts{Connections: 99})
	if err != nil {
		t.Fatalf("add bad: %v", err)
	}
	if tx.Connections != 5 || td.Connections != 0 || tbad.Connections != 64 {
		t.Fatalf("task connections = %d/%d/%d, want 5/0/64", tx.Connections, td.Connections, tbad.Connections)
	}
	if got := s.effectiveConnections(td); got != 3 {
		t.Fatalf("effectiveConnections(default task) = %d, want 3", got)
	}
	if got := s.effectiveConnections(tx); got != 5 {
		t.Fatalf("effectiveConnections(override task) = %d, want 5", got)
	}
	// 热改默认值：0 覆盖的任务跟随新默认，显式覆盖保持原值。
	s.SetDefaultConnections(6)
	if got := s.effectiveConnections(td); got != 6 {
		t.Fatalf("effectiveConnections after default change = %d, want 6", got)
	}
	if got := s.effectiveConnections(tx); got != 5 {
		t.Fatalf("explicit override changed with default: %d, want 5", got)
	}

	s.Shutdown()
	raw, err := os.ReadFile(filepath.Join(dir, "db", "tasks.json"))
	if err != nil {
		t.Fatalf("read tasks.json: %v", err)
	}
	var env struct {
		Rows []persist.TaskRow `json:"rows"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal tasks.json: %v", err)
	}
	byID := map[string]persist.TaskRow{}
	for _, r := range env.Rows {
		byID[r.ID] = r
	}
	if r, ok := byID[tx.ID]; !ok || r.Connections != 5 {
		t.Fatalf("persisted x row connections = %+v", r)
	}
	if r, ok := byID[td.ID]; !ok || r.Connections != 0 {
		t.Fatalf("persisted d row connections = %+v (want 0 = follow default)", r)
	}
	if r, ok := byID[tbad.ID]; !ok || r.Connections != 64 {
		t.Fatalf("persisted bad row connections = %+v (want clamped 64)", r)
	}
	if strings.Contains(string(raw), `"connections": 0`) {
		t.Fatalf("connections=0 must stay omitted from tasks.json")
	}

	// 重启恢复：任务级覆盖值保留；0 仍为 0（跟随重启后的默认）。
	s2, err := New(dir, 2)
	if err != nil {
		t.Fatalf("new scheduler 2: %v", err)
	}
	t.Cleanup(func() { s2.Shutdown() })
	if tk := s2.Get(tx.ID); tk == nil || tk.Connections != 5 {
		t.Fatalf("restored x connections = %+v, want 5", s2.Get(tx.ID))
	}
	if tk := s2.Get(td.ID); tk == nil || tk.Connections != 0 {
		t.Fatalf("restored d connections = %+v, want 0", s2.Get(td.ID))
	}
	if tk := s2.Get(tbad.ID); tk == nil || tk.Connections != 64 {
		t.Fatalf("restored bad connections = %+v, want 64", s2.Get(tbad.ID))
	}
	if got := s2.effectiveConnections(s2.Get(td.ID)); got != 32 {
		t.Fatalf("restored default task effective connections = %d, want 32 (factory default)", got)
	}
}

func TestE04ConnectionsEndToEnd(t *testing.T) {
	payload := e04Payload(8 << 20)
	srv := newE04SchedServer(t, payload, 3*time.Millisecond)
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatalf("new scheduler: %v", err)
	}
	t.Cleanup(func() { s.Shutdown() })

	checkFile := func(name string) {
		t.Helper()
		got, rerr := os.ReadFile(filepath.Join(dir, name))
		if rerr != nil {
			t.Fatalf("read %s: %v", name, rerr)
		}
		if !bytes.Equal(got, payload) {
			t.Fatalf("%s content differs from payload (len=%d)", name, len(got))
		}
	}
	runToDone := func(id string) {
		t.Helper()
		if err := s.Start(id); err != nil {
			t.Fatalf("start %s: %v", id, err)
		}
		waitTaskState(t, s, id, StateDone, 60*time.Second)
	}

	// 默认值 2：无覆盖任务峰值 ≤2 且确实使用了 2 路（若忽略默认会跑 4 路）。
	s.SetDefaultConnections(2)
	def, err := s.AddURI([]string{srv.srv.URL + "/def"}, dir, "def.bin")
	if err != nil {
		t.Fatalf("add def: %v", err)
	}
	runToDone(def.ID)
	checkFile("def.bin")
	if peak := srv.peakFor("/def"); peak > 2 || peak < 1 {
		t.Fatalf("default ceiling peak = %d, want <=2 (default=2)", peak)
	}

	// 默认值 4 下，任务级覆盖 1 优先：峰值必须恰为 1。
	s.SetDefaultConnections(4)
	ovr, err := s.AddURIOpts([]string{srv.srv.URL + "/ovr"}, dir, "ovr.bin", TaskOpts{Connections: 1})
	if err != nil {
		t.Fatalf("add ovr: %v", err)
	}
	runToDone(ovr.ID)
	checkFile("ovr.bin")
	if peak := srv.peakFor("/ovr"); peak != 1 {
		t.Fatalf("override connections=1 peak = %d, want 1", peak)
	}

	// 任务级 64（上限放开）：完整正确落盘，峰值不超过 64。
	hi, err := s.AddURIOpts([]string{srv.srv.URL + "/hi"}, dir, "hi.bin", TaskOpts{Connections: 64})
	if err != nil {
		t.Fatalf("add hi: %v", err)
	}
	runToDone(hi.ID)
	checkFile("hi.bin")
	if peak := srv.peakFor("/hi"); peak > 64 {
		t.Fatalf("connections=64 peak = %d, want <= 64", peak)
	}
}
