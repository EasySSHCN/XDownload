package enginefacade

import (
	"bytes"
	"testing"
	"time"
)

// E-04 Phase 2: settings.maxConcurrent is a real scheduler gate.  With a
// limit of 1 the extra tasks stay in the contract's existing "waiting"
// state, queue.stats reports them, pausing the active task promotes the next
// FIFO entry and a hot settings.patch to 3 starts everything.
func TestE04MaxConcurrentGate(t *testing.T) {
	payload := bytes.Repeat([]byte("gate-"), 4096) // 20 KiB
	gates := map[string]chan struct{}{
		"/q1.bin": make(chan struct{}),
		"/q2.bin": make(chan struct{}),
		"/q3.bin": make(chan struct{}),
	}
	// Registered before newTestEngine so LIFO cleanup destroys the engine
	// (closing its client connections and cancelling handlers) first.
	var srv *resilientServer
	t.Cleanup(func() {
		if srv != nil {
			srv.Close()
		}
	})
	srv = gatedPayloadServer(payload, gates, nil, nil)

	e, _ := newTestEngine(t)
	mustStart(t, e)
	res, ferr := callResult[SettingsResult](t, e, "settings.patch", map[string]any{
		"rev": 0, "patch": map[string]any{"maxConcurrent": 1},
	})
	if ferr != nil || res.Values.MaxConcurrent != 1 {
		t.Fatalf("patch maxConcurrent=1: %+v %v", res, ferr)
	}

	added, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls": []map[string]any{
			{"url": srv.URL + "/q1.bin"},
			{"url": srv.URL + "/q2.bin"},
			{"url": srv.URL + "/q3.bin"},
		},
		"options": map[string]any{"fileName": "q1.bin"},
	})
	if ferr != nil || len(added.Tasks) != 3 {
		t.Fatalf("add 3 gated: %+v %v", added, ferr)
	}
	// The first task takes the only slot; the other two are waiting.
	waitingInAdd := 0
	for _, it := range added.Tasks {
		if it.State == TaskWaiting {
			waitingInAdd++
		}
	}
	if waitingInAdd != 2 {
		t.Fatalf("task.add waiting states=%d want 2: %+v", waitingInAdd, added.Tasks)
	}

	var id1, id2, id3 string
	// Name derivation: the first URL keeps q1.bin; the second is renamed by the
	// default conflict policy because fileName=q1.bin is shared, so map by ID order.
	id1, id2, id3 = added.Tasks[0].ID, added.Tasks[1].ID, added.Tasks[2].ID
	waitFor(t, 5*time.Second, "1 active + 2 waiting", func() bool {
		l, ferr := callResult[TaskListResult](t, e, "task.list", map[string]any{"filter": "all", "limit": 50})
		if ferr != nil {
			return false
		}
		active, waiting := 0, 0
		for _, s := range l.Items {
			switch s.State {
			case TaskConnecting, TaskDownloading, TaskVerifying:
				active++
			case TaskWaiting:
				waiting++
			}
		}
		return active == 1 && waiting == 2
	})
	stats, ferr := callResult[QueueStats](t, e, "queue.stats", nil)
	if ferr != nil || stats.Waiting != 2 || stats.Active != 1 {
		t.Fatalf("queue.stats: %+v %v", stats, ferr)
	}
	wl, ferr := callResult[TaskListResult](t, e, "task.list", map[string]any{"filter": "waiting", "limit": 50})
	if ferr != nil || wl.Total != 2 {
		t.Fatalf("task.list waiting: %+v %v", wl, ferr)
	}
	// get on a waiting task uses the same existing state value.
	g2, ferr := callResult[TaskSummary](t, e, "task.get", map[string]any{"id": id2})
	if ferr != nil || g2.State != TaskWaiting || g2.StartedAt != nil {
		t.Fatalf("waiting task.get: %+v %v", g2, ferr)
	}

	// Wait until the slot holder is actually downloading (pausing during probe
	// marks the task failed in the pre-existing scheduler), then pause it: the
	// next FIFO task takes over.
	var activeID string
	waitFor(t, 5*time.Second, "slot holder downloading", func() bool {
		list, ferr := callResult[TaskListResult](t, e, "task.list", map[string]any{"filter": "all", "limit": 50})
		if ferr != nil {
			return false
		}
		downloading := 0
		for _, s := range list.Items {
			if s.State == TaskDownloading {
				downloading++
				activeID = s.ID
			}
		}
		return downloading == 1
	})
	if r, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{
		"ids": []string{activeID}, "action": "pause",
	}); ferr != nil || !r.Results[0].OK {
		t.Fatalf("pause active: %+v %v", r, ferr)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		list, ferr := callResult[TaskListResult](t, e, "task.list", map[string]any{"filter": "all", "limit": 50})
		if ferr != nil {
			t.Fatalf("task.list after pause: %v", ferr)
		}
		paused, active, waiting := 0, 0, 0
		var states []string
		for _, s := range list.Items {
			states = append(states, s.ID+"="+s.State)
			switch s.State {
			case TaskPaused:
				paused++
			case TaskConnecting, TaskDownloading, TaskVerifying:
				active++
			case TaskWaiting:
				waiting++
			}
		}
		if paused == 1 && active == 1 && waiting == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for paused + 1 active + 1 waiting: paused=%d active=%d waiting=%d states=%v activeID=%s",
				paused, active, waiting, states, activeID)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Hot update: maxConcurrent 3 immediately promotes the remaining task.
	res, ferr = callResult[SettingsResult](t, e, "settings.patch", map[string]any{
		"rev": 1, "patch": map[string]any{"maxConcurrent": 3},
	})
	if ferr != nil || res.Values.MaxConcurrent != 3 {
		t.Fatalf("patch maxConcurrent=3: %+v %v", res, ferr)
	}
	waitFor(t, 5*time.Second, "both remaining tasks active", func() bool {
		list, ferr := callResult[TaskListResult](t, e, "task.list", map[string]any{"filter": "all", "limit": 50})
		if ferr != nil {
			return false
		}
		waiting := 0
		for _, s := range list.Items {
			if s.ID == id1 || s.ID == id2 || s.ID == id3 {
				if s.State == TaskWaiting {
					waiting++
				}
			}
		}
		return waiting == 0
	})
	stats, ferr = callResult[QueueStats](t, e, "queue.stats", nil)
	if ferr != nil || stats.Waiting != 0 {
		t.Fatalf("queue.stats after hot update: %+v %v", stats, ferr)
	}
	close(gates["/q1.bin"])
	close(gates["/q2.bin"])
	close(gates["/q3.bin"])
}

// E-04 Phase 2: connectionsPerTask reaches the scheduler as the default cap,
// options.connections overrides it per task (persisted/restored), and host
// targets accept the per-task value too.
func TestE04ConnectionsWiring(t *testing.T) {
	payload := bytes.Repeat([]byte("conns-"), 8192) // 48 KiB
	gates := map[string]chan struct{}{
		"/c1.bin": make(chan struct{}),
		"/c2.bin": make(chan struct{}),
		"/c3.bin": make(chan struct{}),
	}
	// Registered before newTestEngine so LIFO cleanup destroys the engine
	// (closing its client connections and cancelling handlers) first.
	var srv *resilientServer
	t.Cleanup(func() {
		if srv != nil {
			srv.Close()
		}
	})
	srv = gatedPayloadServer(payload, gates, nil, nil)

	e, dir := newTestEngine(t)
	mustStart(t, e)
	res, ferr := callResult[SettingsResult](t, e, "settings.patch", map[string]any{
		"rev": 0, "patch": map[string]any{"connectionsPerTask": 3},
	})
	if ferr != nil || res.Values.ConnectionsPerTask != 3 {
		t.Fatalf("patch connectionsPerTask=3: %+v %v", res, ferr)
	}

	peakConnections := func(id string, window time.Duration) int {
		t.Helper()
		peak := 0
		deadline := time.Now().Add(window)
		for {
			s, ferr := callResult[TaskSummary](t, e, "task.get", map[string]any{"id": id})
			if ferr == nil && s.Connections > peak {
				peak = s.Connections
			}
			if time.Now().After(deadline) {
				return peak
			}
			time.Sleep(30 * time.Millisecond)
		}
	}
	schedTask := func(id string) *schedulerTaskView {
		t.Helper()
		for _, st := range e.sched.List(nil) {
			if st != nil && st.ID == id {
				return &schedulerTaskView{Connections: st.Connections}
			}
		}
		return nil
	}

	// Default task: follows settings=3; peak observed connections <= 3.
	a1, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/c1.bin"}},
		"options": map[string]any{"fileName": "c1.bin"},
	})
	if ferr != nil || len(a1.Tasks) != 1 {
		t.Fatalf("add c1: %+v %v", a1, ferr)
	}
	id1 := a1.Tasks[0].ID
	waitTaskState(t, e, id1, TaskDownloading)
	// ConnHub snapshots are stored about once per second; sample long enough
	// to observe at least one full snapshot while the gated download is active.
	peak1 := peakConnections(id1, 2300*time.Millisecond)
	if peak1 < 1 || peak1 > 3 {
		t.Fatalf("default connections peak=%d want 1..3", peak1)
	}
	if v := schedTask(id1); v == nil || v.Connections != 0 {
		t.Fatalf("default task Connections field=%+v want 0 (follow setting)", v)
	}
	close(gates["/c1.bin"])
	waitCompleted(t, e, id1)

	// Per-task override 1.
	a2, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/c2.bin"}},
		"options": map[string]any{"fileName": "c2.bin", "connections": 1},
	})
	if ferr != nil || len(a2.Tasks) != 1 {
		t.Fatalf("add c2: %+v %v", a2, ferr)
	}
	id2 := a2.Tasks[0].ID
	waitTaskState(t, e, id2, TaskDownloading)
	peak2 := peakConnections(id2, 2300*time.Millisecond)
	if peak2 != 1 {
		t.Fatalf("override connections peak=%d want 1", peak2)
	}
	if v := schedTask(id2); v == nil || v.Connections != 1 {
		t.Fatalf("override task Connections field=%+v want 1", v)
	}
	close(gates["/c2.bin"])
	waitCompleted(t, e, id2)

	// New default value applies to tasks added afterwards (hot update).
	res, ferr = callResult[SettingsResult](t, e, "settings.patch", map[string]any{
		"rev": 1, "patch": map[string]any{"connectionsPerTask": 2},
	})
	if ferr != nil || res.Values.ConnectionsPerTask != 2 {
		t.Fatalf("patch connectionsPerTask=2: %+v %v", res, ferr)
	}
	a3, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/c3.bin"}},
		"options": map[string]any{"fileName": "c3.bin"},
	})
	if ferr != nil || len(a3.Tasks) != 1 {
		t.Fatalf("add c3: %+v %v", a3, ferr)
	}
	id3 := a3.Tasks[0].ID
	waitTaskState(t, e, id3, TaskDownloading)
	peak3 := peakConnections(id3, 2300*time.Millisecond)
	if peak3 < 1 || peak3 > 2 {
		t.Fatalf("new default connections peak=%d want 1..2", peak3)
	}
	close(gates["/c3.bin"])
	waitCompleted(t, e, id3)

	// Host target accepts a per-task value as well.
	fh := newFakeHost(t.TempDir())
	e.SetHostOps(fh)
	ah, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/hconn.bin"}},
		"options": map[string]any{"targetRef": MediaStoreDownloadsRef, "fileName": "hconn.bin", "connections": 2, "startPaused": true},
	})
	if ferr != nil || len(ah.Tasks) != 1 {
		t.Fatalf("host add with connections: %+v %v", ah, ferr)
	}
	if v := schedTask(ah.Tasks[0].ID); v == nil || v.Connections != 2 {
		t.Fatalf("host task Connections field=%+v want 2", v)
	}

	// Restart: the per-task override is restored from tasks.json.
	if _, ferr := callResult[EngineStopResult](t, e, "engine.stop", nil); ferr != nil {
		t.Fatalf("engine.stop: %v", ferr)
	}
	e2, err := New(Options{DataDir: dir, WorkDir: dir + "/work"})
	if err != nil {
		t.Fatalf("New again: %v", err)
	}
	defer e2.Destroy()
	mustStart(t, e2)
	foundOverride, foundDefault := false, false
	for _, st := range e2.sched.List(nil) {
		if st == nil {
			continue
		}
		switch st.ID {
		case id2:
			foundOverride = true
			if st.Connections != 1 {
				t.Fatalf("restored override Connections=%d want 1", st.Connections)
			}
		case id1:
			foundDefault = true
			if st.Connections != 0 {
				t.Fatalf("restored default Connections=%d want 0", st.Connections)
			}
		}
	}
	if !foundOverride || !foundDefault {
		t.Fatalf("restored tasks missing: override=%v default=%v", foundOverride, foundDefault)
	}
}

// schedulerTaskView keeps the test assertions readable while using scheduler API.
type schedulerTaskView struct {
	Connections int
}
