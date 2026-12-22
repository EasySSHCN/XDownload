package enginefacade

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// --- helpers -------------------------------------------------------------

func rawParams(params any) json.RawMessage {
	if params == nil {
		return nil
	}
	switch v := params.(type) {
	case json.RawMessage:
		return v
	case []byte:
		return v
	}
	b, err := json.Marshal(params)
	if err != nil {
		panic(err)
	}
	return b
}

func callJSON(e *Engine, method string, params any) (json.RawMessage, *Error) {
	res, ferr := e.Call(method, rawParams(params))
	if ferr != nil {
		return nil, ferr
	}
	b, err := json.Marshal(res)
	if err != nil {
		return nil, errInternal("test marshal result: " + err.Error())
	}
	return b, nil
}

func callResult[T any](t *testing.T, e *Engine, method string, params any) (T, *Error) {
	t.Helper()
	var out T
	raw, ferr := callJSON(e, method, params)
	if ferr != nil {
		return out, ferr
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode %s result: %v (raw=%s)", method, err, string(raw))
	}
	return out, nil
}

// BT-PROBE-FIX-20261222（LB 2026-12-22 零容忍口径）：本包全部测试态 BT 监听
// 一律回环，绝不绑 0.0.0.0（不触发系统防火墙提示）。
func init() { SetBTLoopbackListenDefault(true) }

func newTestEngine(t *testing.T) (*Engine, string) {
	t.Helper()
	dir := t.TempDir()
	e, err := New(Options{DataDir: dir, WorkDir: filepath.Join(dir, "work")})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { e.Destroy() })
	return e, dir
}

func mustStart(t *testing.T, e *Engine) {
	t.Helper()
	res, ferr := callResult[EngineStartResult](t, e, "engine.start", nil)
	if ferr != nil {
		t.Fatalf("engine.start: %v", ferr)
	}
	if res.State != StateRunning {
		t.Fatalf("engine.start state=%q", res.State)
	}
}

type eventRec struct {
	V    int             `json:"v"`
	Seq  uint64          `json:"seq"`
	Ts   int64           `json:"ts"`
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
	Coal bool            `json:"coalesced"`
}

type collector struct {
	mu  sync.Mutex
	evs []eventRec
	ch  chan eventRec
}

func newCollector(t *testing.T, e *Engine) *collector {
	t.Helper()
	c := &collector{ch: make(chan eventRec, 512)}
	_, ferr := e.Subscribe(func(payload string) {
		var ev eventRec
		if err := json.Unmarshal([]byte(payload), &ev); err != nil {
			return
		}
		c.mu.Lock()
		c.evs = append(c.evs, ev)
		c.mu.Unlock()
		select {
		case c.ch <- ev:
		default:
		}
	})
	if ferr != nil {
		t.Fatalf("Subscribe: %v", ferr)
	}
	return c
}

func (c *collector) waitFor(t *testing.T, timeout time.Duration, pred func(eventRec) bool) eventRec {
	t.Helper()
	deadline := time.Now().Add(timeout)
	c.mu.Lock()
	for _, ev := range c.evs {
		if pred(ev) {
			c.mu.Unlock()
			return ev
		}
	}
	c.mu.Unlock()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case ev := <-c.ch:
			if pred(ev) {
				return ev
			}
		case <-timer.C:
			c.mu.Lock()
			n := len(c.evs)
			c.mu.Unlock()
			t.Fatalf("timeout after %s waiting for event (collected=%d)", timeout, n)
			return eventRec{}
		case <-time.After(time.Until(deadline)):
			t.Fatalf("deadline waiting for event")
			return eventRec{}
		}
	}
}

func (c *collector) snapshot() []eventRec {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]eventRec, len(c.evs))
	copy(out, c.evs)
	return out
}

func waitCompleted(t *testing.T, e *Engine, id string) TaskSummary {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	var last TaskSummary
	for {
		s, ferr := callResult[TaskSummary](t, e, "task.get", map[string]any{"id": id})
		if ferr != nil {
			t.Fatalf("task.get: %v", ferr)
		}
		last = s
		if s.State == TaskCompleted {
			return s
		}
		if s.State == TaskFailed {
			t.Fatalf("task failed: %+v", s.Error)
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for completion; last state=%s", last.State)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func errCode(err *Error) string {
	if err == nil {
		return ""
	}
	return err.Code
}

func containsCap(caps []string, want string) bool {
	for _, c := range caps {
		if c == want {
			return true
		}
	}
	return false
}

// --- tests ---------------------------------------------------------------

func TestLifecycleInfoStartStopEvents(t *testing.T) {
	e, _ := newTestEngine(t)
	info := e.Info()
	if info.Abi != 1 || info.ContractVersion != 1 || info.MinClientVersion != 1 {
		t.Fatalf("unexpected versions: %+v", info)
	}
	if info.Version == "" || info.SessionSeq < 1 {
		t.Fatalf("unexpected info: %+v", info)
	}
	if !containsCap(info.Caps, "http") {
		t.Fatalf("caps missing http: %v", info.Caps)
	}
	for _, disabled := range []string{"exec", "yt-dlp", "webhook", "update", "rpc-server", "rpc"} {
		if containsCap(info.Caps, disabled) {
			t.Fatalf("caps must not advertise disabled capability %q: %v", disabled, info.Caps)
		}
	}

	col := newCollector(t, e)
	mustStart(t, e)
	// idempotent start
	if res, ferr := callResult[EngineStartResult](t, e, "engine.start", nil); ferr != nil || res.State != StateRunning {
		t.Fatalf("second start: %+v %v", res, ferr)
	}
	if r, ferr := callResult[EngineStopResult](t, e, "engine.stop", nil); ferr != nil || r.State != StateStopped {
		t.Fatalf("stop: %+v %v", r, ferr)
	}
	if r, ferr := callResult[EngineStopResult](t, e, "engine.stop", nil); ferr != nil || r.State != StateStopped {
		t.Fatalf("second stop: %+v %v", r, ferr)
	}
	// second session
	mustStart(t, e)
	if info2 := e.Info(); info2.SessionSeq != 2 {
		t.Fatalf("sessionSeq after restart=%d want 2", info2.SessionSeq)
	}
	if r, ferr := callResult[EngineStopResult](t, e, "engine.stop", nil); ferr != nil || r.State != StateStopped {
		t.Fatalf("stop2: %+v %v", r, ferr)
	}

	// Wait for the final stopped event of the second session (8 total).
	cl := newCollectorWait(t, col, 8, 5*time.Second)
	_ = cl
	evs := col.snapshot()
	if len(evs) < 8 {
		t.Fatalf("expected >=8 events, got %d", len(evs))
	}
	// seq restarts at 1 for the second session (sessionSeq=2); within each
	// session seq is strictly +1.
	var session, wantSeq uint64
	var stateEvents int
	for _, ev := range evs {
		if ev.V != 1 || ev.Ts <= 0 {
			t.Fatalf("event envelope invalid: %+v", ev)
		}
		if ev.Type != "engine.state" {
			t.Fatalf("unexpected event type %q in lifecycle test", ev.Type)
		}
		if ev.Seq == 1 {
			if wantSeq != 0 && wantSeq != 5 {
				t.Fatalf("session restarted early at event %d", ev.Seq)
			}
			session++
			wantSeq = 1
		}
		if session == 2 && ev.Seq == 1 && !strings.Contains(string(ev.Data), `"starting"`) {
			t.Fatalf("new session must begin with engine.state=starting, got %s", string(ev.Data))
		}
		if ev.Seq != wantSeq {
			t.Fatalf("event seq not contiguous in session %d: got %d want %d (%s)", session, ev.Seq, wantSeq, ev.Type)
		}
		wantSeq++
		stateEvents++
	}
	if session != 2 || stateEvents != 8 {
		t.Fatalf("expected 2 sessions / 8 engine.state events, got sessions=%d events=%d", session, stateEvents)
	}
}

// newCollectorWait blocks until at least n events have been collected.
func newCollectorWait(t *testing.T, c *collector, n int, timeout time.Duration) int {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		c.mu.Lock()
		got := len(c.evs)
		c.mu.Unlock()
		if got >= n {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %d events (got %d)", n, got)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTaskAddListGetActionDownload(t *testing.T) {
	payload := bytes.Repeat([]byte("0123456789abcdef"), 8192) // 128 KiB
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "file.bin", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	defer srv.Close()

	e, dir := newTestEngine(t)
	col := newCollector(t, e)
	mustStart(t, e)

	added, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls": []map[string]any{{"url": srv.URL + "/file.bin"}},
		"options": map[string]any{
			"startPaused": true,
			"relDir":      "docs",
			"fileName":    "file.bin",
		},
	})
	if ferr != nil {
		t.Fatalf("task.add: %v", ferr)
	}
	if len(added.Tasks) != 1 || added.Tasks[0].ID == "" {
		t.Fatalf("task.add result: %+v", added)
	}
	id := added.Tasks[0].ID
	if added.Tasks[0].State != TaskPaused || added.Tasks[0].Name != "file.bin" {
		t.Fatalf("new paused task: %+v", added.Tasks[0])
	}

	list, ferr := callResult[TaskListResult](t, e, "task.list", map[string]any{"filter": "paused", "limit": 10})
	if ferr != nil {
		t.Fatalf("task.list: %v", ferr)
	}
	if list.Total != 1 || len(list.Items) != 1 || list.Rev < 1 || list.NextCursor != nil {
		t.Fatalf("list paused: %+v", list)
	}
	item := list.Items[0]
	if item.ID != id || item.State != TaskPaused || item.Kind != KindHTTP || item.Name != "file.bin" {
		t.Fatalf("list item: %+v", item)
	}
	if item.TargetRef != PrivateStorageRef || item.RelPath != "docs/file.bin" {
		t.Fatalf("list paths: %+v", item)
	}
	if item.Rev < 1 || item.CreatedAt <= 0 || item.CompletedBytes != 0 || item.SpeedBps != 0 {
		t.Fatalf("list item basics: %+v", item)
	}
	if item.StartedAt != nil || item.CompletedAt != nil || item.Error != nil {
		t.Fatalf("nullable fields must be null: %+v", item)
	}
	if item.TotalBytes != nil {
		// Scheduler has not probed yet, so totalBytes is unknown -> null.
		t.Fatalf("totalBytes should be null before probe: %v", *item.TotalBytes)
	}

	got, ferr := callResult[TaskSummary](t, e, "task.get", map[string]any{"id": id})
	if ferr != nil || got.ID != id {
		t.Fatalf("task.get: %+v %v", got, ferr)
	}
	gotInc, ferr := callResult[TaskSummary](t, e, "task.get", map[string]any{"id": id, "include": []string{"files"}})
	if ferr != nil || gotInc.ID != id || gotInc.State != TaskPaused {
		t.Fatalf("task.get include: %+v %v", gotInc, ferr)
	}

	// idempotent pause on paused
	if r, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{"ids": []string{id}, "action": "pause"}); ferr != nil || len(r.Results) != 1 || !r.Results[0].OK {
		t.Fatalf("pause paused: %+v %v", r, ferr)
	}
	// resume -> download -> complete
	if r, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{"ids": []string{id}, "action": "resume"}); ferr != nil || len(r.Results) != 1 || !r.Results[0].OK {
		t.Fatalf("resume: %+v %v", r, ferr)
	}
	final := waitCompleted(t, e, id)
	if final.CompletedBytes != int64(len(payload)) || final.TotalBytes == nil || *final.TotalBytes != int64(len(payload)) {
		t.Fatalf("final bytes: completed=%d total=%v", final.CompletedBytes, final.TotalBytes)
	}
	if final.Error != nil || final.EtaSec != nil {
		t.Fatalf("final nullable fields: error=%v eta=%v", final.Error, final.EtaSec)
	}

	// downloaded file landed under the injected workDir + relDir
	onDisk, err := os.ReadFile(filepath.Join(dir, "work", "docs", "file.bin"))
	if err != nil {
		t.Fatalf("read downloaded file: %v", err)
	}
	if !bytes.Equal(onDisk, payload) {
		t.Fatalf("downloaded bytes mismatch: %d vs %d", len(onDisk), len(payload))
	}

	// completed notification event
	col.waitFor(t, 5*time.Second, func(ev eventRec) bool {
		if ev.Type != "task.notify" {
			return false
		}
		var d struct {
			ID   string `json:"id"`
			Kind string `json:"kind"`
		}
		if err := json.Unmarshal(ev.Data, &d); err != nil {
			return false
		}
		return d.ID == id && d.Kind == "completed"
	})

	// per-task rev must strictly increase across task.upsert events
	var lastRev int
	sawCompleted := false
	for _, ev := range col.snapshot() {
		if ev.Type != "task.upsert" {
			continue
		}
		var d struct {
			Task    TaskSummary `json:"task"`
			Changed []string    `json:"changed"`
		}
		if err := json.Unmarshal(ev.Data, &d); err != nil {
			t.Fatalf("upsert data: %v", err)
		}
		if d.Task.ID != id {
			continue
		}
		if len(d.Changed) == 0 {
			t.Fatalf("task.upsert changed must be non-empty")
		}
		for _, f := range d.Changed {
			if !containsField(allTaskFields(), f) {
				t.Fatalf("task.upsert changed has unknown field %q", f)
			}
		}
		if d.Task.Rev <= lastRev {
			t.Fatalf("task rev not increasing: prev=%d now=%d", lastRev, d.Task.Rev)
		}
		lastRev = d.Task.Rev
		if d.Task.State == TaskCompleted {
			sawCompleted = true
		}
	}
	if !sawCompleted {
		t.Fatalf("no task.upsert with completed state observed")
	}

	// resume completed -> E_STATE per-item
	if r, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{"ids": []string{id}, "action": "resume"}); ferr != nil || r.Results[0].OK || errCode(r.Results[0].Error) != ErrState {
		t.Fatalf("resume completed: %+v %v", r, ferr)
	}
	// deleteFiles=true is not wired
	if r, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{"ids": []string{id}, "action": "remove", "deleteFiles": true}); ferr != nil || r.Results[0].OK || errCode(r.Results[0].Error) != ErrUnsupported {
		t.Fatalf("remove deleteFiles: %+v %v", r, ferr)
	}
	// remove (file kept)
	if r, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{"ids": []string{id}, "action": "remove"}); ferr != nil || !r.Results[0].OK {
		t.Fatalf("remove: %+v %v", r, ferr)
	}
	if _, ferr := callResult[TaskSummary](t, e, "task.get", map[string]any{"id": id}); errCode(ferr) != ErrNotFound {
		t.Fatalf("task.get after remove: %v", ferr)
	}
	col.waitFor(t, 5*time.Second, func(ev eventRec) bool {
		if ev.Type != "task.removed" {
			return false
		}
		var d struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(ev.Data, &d)
		return d.ID == id
	})
	if _, err := os.Stat(filepath.Join(dir, "work", "docs", "file.bin")); err != nil {
		t.Fatalf("remove without deleteFiles must keep the file: %v", err)
	}
	stats, ferr := callResult[QueueStats](t, e, "queue.stats", nil)
	if ferr != nil || stats.Active != 0 || stats.Paused != 0 {
		t.Fatalf("queue.stats after remove: %+v %v", stats, ferr)
	}
	if stats.SessionDown != int64(len(payload)) {
		t.Fatalf("sessionDown=%d want %d", stats.SessionDown, len(payload))
	}
}

func TestTaskListPaginationAndSort(t *testing.T) {
	e, _ := newTestEngine(t)
	mustStart(t, e)
	// three paused tasks (never probed)
	var ids []string
	for _, name := range []string{"c.bin", "a.bin", "b.bin"} {
		added, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
			"urls":    []map[string]any{{"url": "http://127.0.0.1:9/" + name}},
			"options": map[string]any{"startPaused": true, "fileName": name},
		})
		if ferr != nil {
			t.Fatalf("add %s: %v", name, ferr)
		}
		ids = append(ids, added.Tasks[0].ID)
	}
	_ = ids
	page1, ferr := callResult[TaskListResult](t, e, "task.list", map[string]any{
		"sort": map[string]any{"key": "name"}, "limit": 2,
	})
	if ferr != nil {
		t.Fatalf("list page1: %v", ferr)
	}
	if page1.Total != 3 || len(page1.Items) != 2 || page1.NextCursor == nil {
		t.Fatalf("page1: %+v", page1)
	}
	if page1.Items[0].Name != "a.bin" || page1.Items[1].Name != "b.bin" {
		t.Fatalf("sort by name: %v %v", page1.Items[0].Name, page1.Items[1].Name)
	}
	page2, ferr := callResult[TaskListResult](t, e, "task.list", map[string]any{
		"sort": map[string]any{"key": "name"}, "limit": 2, "cursor": *page1.NextCursor,
	})
	if ferr != nil {
		t.Fatalf("list page2: %v", ferr)
	}
	if len(page2.Items) != 1 || page2.Items[0].Name != "c.bin" || page2.NextCursor != nil {
		t.Fatalf("page2: %+v", page2)
	}
	// desc sort
	desc, ferr := callResult[TaskListResult](t, e, "task.list", map[string]any{
		"sort": map[string]any{"key": "name", "desc": true}, "limit": 1,
	})
	if ferr != nil || len(desc.Items) != 1 || desc.Items[0].Name != "c.bin" {
		t.Fatalf("desc: %+v %v", desc, ferr)
	}
	// invalid inputs
	if _, ferr := callResult[TaskListResult](t, e, "task.list", map[string]any{"limit": 0}); errCode(ferr) != ErrInvalid {
		t.Fatalf("limit 0: %v", ferr)
	}
	if _, ferr := callResult[TaskListResult](t, e, "task.list", map[string]any{"filter": "bogus"}); errCode(ferr) != ErrInvalid {
		t.Fatalf("bad filter: %v", ferr)
	}
	if _, ferr := callResult[TaskListResult](t, e, "task.list", map[string]any{"cursor": "nope"}); errCode(ferr) != ErrInvalid {
		t.Fatalf("bad cursor: %v", ferr)
	}
}

func TestSettingsGetPatchPersistence(t *testing.T) {
	e, dir := newTestEngine(t)
	// defaults
	def, ferr := callResult[SettingsResult](t, e, "settings.get", nil)
	if ferr != nil || def.Rev != 0 {
		t.Fatalf("settings.get defaults: %+v %v", def, ferr)
	}
	if def.Values.DefaultTargetRef != PrivateStorageRef || def.Values.Conflict != "rename" ||
		def.Values.MaxConcurrent != 5 || def.Values.ConnectionsPerTask != 32 || def.Values.GlobalLimitBps != 0 {
		t.Fatalf("default values: %+v", def.Values)
	}
	// patch before engine.start (stopped, dataDir set) -> rev 1
	res, ferr := callResult[SettingsResult](t, e, "settings.patch", map[string]any{
		"rev": 0,
		"patch": map[string]any{
			"maxConcurrent":      3,
			"globalLimitBps":     2048,
			"defaultRelDir":      "dl/sub",
			"conflict":           "ask",
			"connectionsPerTask": 8,
		},
	})
	if ferr != nil {
		t.Fatalf("settings.patch: %v", ferr)
	}
	if res.Rev != 1 || res.Values.MaxConcurrent != 3 || res.Values.GlobalLimitBps != 2048 ||
		res.Values.DefaultRelDir != "dl/sub" || res.Values.Conflict != "ask" || res.Values.ConnectionsPerTask != 8 {
		t.Fatalf("patched values: %+v", res)
	}
	// stale rev
	if _, ferr := callResult[SettingsResult](t, e, "settings.patch", map[string]any{"rev": 0, "patch": map[string]any{"maxConcurrent": 4}}); errCode(ferr) != ErrConflict {
		t.Fatalf("stale rev: %v", ferr)
	}
	// invalid patches
	invalid := []struct {
		name  string
		rev   int
		patch map[string]any
	}{
		{"maxConcurrent out of range", 1, map[string]any{"maxConcurrent": 17}},
		{"maxConcurrent zero", 1, map[string]any{"maxConcurrent": 0}},
		{"connectionsPerTask out of range", 1, map[string]any{"connectionsPerTask": 65}},
		{"unknown key", 1, map[string]any{"bogus": 1}},
		{"bad conflict", 1, map[string]any{"conflict": "maybe"}},
		{"negative limit", 1, map[string]any{"globalLimitBps": -1}},
		{"empty target", 1, map[string]any{"defaultTargetRef": ""}},
		{"traversal relDir", 1, map[string]any{"defaultRelDir": "../x"}},
	}
	for _, tc := range invalid {
		if _, ferr := callResult[SettingsResult](t, e, "settings.patch", map[string]any{"rev": tc.rev, "patch": tc.patch}); errCode(ferr) != ErrInvalid {
			t.Fatalf("%s: got %v want E_INVALID", tc.name, ferr)
		}
	}
	// non-private storage ref is not wired
	if _, ferr := callResult[SettingsResult](t, e, "settings.patch", map[string]any{"rev": 1, "patch": map[string]any{"defaultTargetRef": "mediastore:downloads"}}); errCode(ferr) != ErrUnsupported {
		t.Fatalf("non-private target: %v", ferr)
	}
	if _, ferr := callResult[SettingsResult](t, e, "settings.patch", map[string]any{"rev": 1, "patch": map[string]any{}}); errCode(ferr) != ErrInvalid {
		t.Fatalf("empty patch: %v", ferr)
	}
	if _, ferr := callResult[SettingsResult](t, e, "settings.patch", map[string]any{"patch": map[string]any{"maxConcurrent": 2}}); errCode(ferr) != ErrInvalid {
		t.Fatalf("missing rev: %v", ferr)
	}

	// settings.changed event on patch while running
	col := newCollector(t, e)
	mustStart(t, e)
	res2, ferr := callResult[SettingsResult](t, e, "settings.patch", map[string]any{"rev": 1, "patch": map[string]any{"maxConcurrent": 4, "conflict": "skip"}})
	if ferr != nil || res2.Rev != 2 || res2.Values.MaxConcurrent != 4 || res2.Values.Conflict != "skip" {
		t.Fatalf("patch running: %+v %v", res2, ferr)
	}
	ev := col.waitFor(t, 3*time.Second, func(ev eventRec) bool { return ev.Type == "settings.changed" && ev.Seq >= 3 })
	var sd settingsChangedEventData
	if err := json.Unmarshal(ev.Data, &sd); err != nil {
		t.Fatalf("settings.changed data: %v", err)
	}
	if sd.Rev != 2 || len(sd.Changed) != 2 || sd.Changed[0] != "conflict" || sd.Changed[1] != "maxConcurrent" {
		t.Fatalf("settings.changed: %+v", sd)
	}
	// group unsupported
	if _, ferr := callResult[SettingsResult](t, e, "settings.get", map[string]any{"group": "network"}); errCode(ferr) != ErrUnsupported {
		t.Fatalf("group: %v", ferr)
	}

	// persistence across engine instances (same dataDir)
	e.Destroy()
	e2, err := New(Options{DataDir: dir, WorkDir: filepath.Join(dir, "work")})
	if err != nil {
		t.Fatalf("New again: %v", err)
	}
	defer e2.Destroy()
	persisted, ferr := callResult[SettingsResult](t, e2, "settings.get", nil)
	if ferr != nil || persisted.Rev != 2 || persisted.Values.MaxConcurrent != 4 || persisted.Values.Conflict != "skip" || persisted.Values.GlobalLimitBps != 2048 {
		t.Fatalf("persisted settings: %+v %v", persisted, ferr)
	}
}

func TestEventsResyncAndRetention(t *testing.T) {
	oldRetention := retentionEvents
	retentionEvents = 4
	t.Cleanup(func() { retentionEvents = oldRetention })

	e, _ := newTestEngine(t)
	col := newCollector(t, e)
	mustStart(t, e) // seq 1 starting, 2 running

	// full snapshot (sinceSeq omitted)
	r0, ferr := callResult[EventsResyncResult](t, e, "events.resync", nil)
	if ferr != nil {
		t.Fatalf("resync nil: %v", ferr)
	}
	if !r0.Reset || r0.SessionSeq != 1 || r0.Seq < 2 || r0.Tasks == nil || r0.SettingsRev != 0 {
		t.Fatalf("resync nil: %+v", r0)
	}
	baseSeq := r0.Seq

	// generate settings.changed events
	rev := 0
	for i := 1; i <= 3; i++ {
		res, ferr := callResult[SettingsResult](t, e, "settings.patch", map[string]any{"rev": rev, "patch": map[string]any{"maxConcurrent": 5}})
		if ferr != nil {
			t.Fatalf("patch %d: %v", i, ferr)
		}
		rev = res.Rev
	}
	col.waitFor(t, 3*time.Second, func(ev eventRec) bool { return ev.Type == "settings.changed" && ev.Seq == baseSeq+3 })
	r1, ferr := callResult[EventsResyncResult](t, e, "events.resync", map[string]any{"sinceSeq": baseSeq})
	if ferr != nil || r1.Reset || r1.Seq != baseSeq+3 || r1.SettingsRev != 3 {
		t.Fatalf("resync since base: %+v %v", r1, ferr)
	}
	// since current seq -> no reset
	r2, ferr := callResult[EventsResyncResult](t, e, "events.resync", map[string]any{"sinceSeq": r1.Seq})
	if ferr != nil || r2.Reset || r2.Seq != r1.Seq {
		t.Fatalf("resync caught up: %+v %v", r2, ferr)
	}
	// future seq -> reset
	r3, ferr := callResult[EventsResyncResult](t, e, "events.resync", map[string]any{"sinceSeq": r1.Seq + 50})
	if ferr != nil || !r3.Reset {
		t.Fatalf("resync future: %+v %v", r3, ferr)
	}
	// cursor pagination is not wired
	if _, ferr := callResult[EventsResyncResult](t, e, "events.resync", map[string]any{"cursor": "abc"}); errCode(ferr) != ErrUnsupported {
		t.Fatalf("resync cursor: %v", ferr)
	}
	if _, ferr := callResult[EventsResyncResult](t, e, "events.resync", map[string]any{"sinceSeq": -1}); errCode(ferr) != ErrInvalid {
		t.Fatalf("resync negative: %v", ferr)
	}

	// push more events so the retention window (4) drops the front
	for i := 0; i < 5; i++ {
		res, ferr := callResult[SettingsResult](t, e, "settings.patch", map[string]any{"rev": rev, "patch": map[string]any{"maxConcurrent": 5}})
		if ferr != nil {
			t.Fatalf("patch extra %d: %v", i, ferr)
		}
		rev = res.Rev
	}
	latest, ferr := callResult[EventsResyncResult](t, e, "events.resync", map[string]any{"sinceSeq": 0})
	if ferr != nil {
		t.Fatalf("resync after trim: %v", ferr)
	}
	if !latest.Reset {
		t.Fatalf("resync with old sinceSeq after retention trim must reset: %+v", latest)
	}
	// latest seq is always accepted without reset
	last, ferr := callResult[EventsResyncResult](t, e, "events.resync", map[string]any{"sinceSeq": latest.Seq})
	if ferr != nil || last.Reset || last.Seq != latest.Seq {
		t.Fatalf("resync latest seq: %+v %v", last, ferr)
	}
	if last.SettingsRev != rev {
		t.Fatalf("settingsRev=%d want %d", last.SettingsRev, rev)
	}
}

func TestUnsupportedAndValidationErrors(t *testing.T) {
	e, _ := newTestEngine(t)
	// stopped engine: task.* is E_STATE, info/stats still answer
	if _, ferr := callResult[TaskListResult](t, e, "task.list", nil); errCode(ferr) != ErrState {
		t.Fatalf("task.list stopped: %v", ferr)
	}
	if _, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{"urls": []map[string]any{{"url": "http://127.0.0.1:9/a"}}}); errCode(ferr) != ErrState {
		t.Fatalf("task.add stopped: %v", ferr)
	}
	if stats, ferr := callResult[QueueStats](t, e, "queue.stats", nil); ferr != nil || stats.Active != 0 {
		t.Fatalf("queue.stats stopped: %+v %v", stats, ferr)
	}
	mustStart(t, e)

	if _, ferr := callResult[any](t, e, "no.such.method", nil); errCode(ferr) != ErrInvalid {
		t.Fatalf("unknown method: %v", ferr)
	}
	// params must be an object
	if _, ferr := e.Call("engine.info", json.RawMessage(`[]`)); errCode(ferr) != ErrInvalid {
		t.Fatalf("array params: %v", ferr)
	}

	baseURL := map[string]any{"url": "http://127.0.0.1:9/a.bin"}
	cases := []struct {
		name   string
		params any
		code   string
	}{
		{"non-private targetRef", map[string]any{"urls": []any{baseURL}, "options": map[string]any{"targetRef": "mediastore:downloads"}}, ErrUnsupported},
		{"headersRef", map[string]any{"urls": []any{baseURL}, "options": map[string]any{"headersRef": "hdr-1"}}, ErrUnsupported},
		{"proxyRef", map[string]any{"urls": []any{baseURL}, "options": map[string]any{"proxyRef": "proxy-1"}}, ErrUnsupported},
		{"checksum short expected", map[string]any{"urls": []any{baseURL}, "options": map[string]any{"checksum": map[string]any{"algo": "sha256", "expected": "aa"}}}, ErrInvalid},
		{"connections zero", map[string]any{"urls": []any{baseURL}, "options": map[string]any{"connections": 0}}, ErrInvalid},
		{"connections over max", map[string]any{"urls": []any{baseURL}, "options": map[string]any{"connections": 65}}, ErrInvalid},
		{"conflict invalid", map[string]any{"urls": []any{baseURL}, "options": map[string]any{"conflict": "maybe"}}, ErrInvalid},
		{"ftp url", map[string]any{"urls": []map[string]any{{"url": "ftp://127.0.0.1/a.bin"}}}, ErrUnsupported},
		{"bt kind", map[string]any{"urls": []map[string]any{{"url": "http://127.0.0.1:9/a.bin", "kind": "bt"}}}, ErrUnsupported},
		{"relDir traversal", map[string]any{"urls": []any{baseURL}, "options": map[string]any{"relDir": "../x"}}, ErrInvalid},
		{"fileName separator", map[string]any{"urls": []any{baseURL}, "options": map[string]any{"fileName": "a/b"}}, ErrInvalid},
		{"empty urls", map[string]any{"urls": []any{}}, ErrInvalid},
		{"empty url", map[string]any{"urls": []map[string]any{{"url": ""}}}, ErrInvalid},
		{"bad kind", map[string]any{"urls": []map[string]any{{"url": "http://127.0.0.1:9/a.bin", "kind": "weird"}}}, ErrInvalid},
	}
	for _, tc := range cases {
		if _, ferr := callResult[TaskAddResult](t, e, "task.add", tc.params); errCode(ferr) != tc.code {
			t.Fatalf("%s: got %v want %s", tc.name, ferr, tc.code)
		}
	}

	// action validation
	if _, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{"ids": []string{}, "action": "pause"}); errCode(ferr) != ErrInvalid {
		t.Fatalf("empty ids: %v", ferr)
	}
	if _, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{"ids": []string{"a", "a"}, "action": "pause"}); errCode(ferr) != ErrInvalid {
		t.Fatalf("duplicate ids: %v", ferr)
	}
	if _, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{"ids": []string{"a"}, "action": "retry"}); errCode(ferr) != ErrInvalid {
		t.Fatalf("retry action: %v", ferr)
	}
	r, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{"ids": []string{"missing"}, "action": "pause"})
	if ferr != nil || len(r.Results) != 1 || r.Results[0].OK || errCode(r.Results[0].Error) != ErrNotFound {
		t.Fatalf("missing id action: %+v %v", r, ferr)
	}

	// task.get include invalid selector
	added, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []any{baseURL},
		"options": map[string]any{"startPaused": true, "fileName": "a.bin"},
	})
	if ferr != nil {
		t.Fatalf("add paused: %v", ferr)
	}
	if _, ferr := callResult[TaskSummary](t, e, "task.get", map[string]any{"id": added.Tasks[0].ID, "include": []string{"bogus"}}); errCode(ferr) != ErrInvalid {
		t.Fatalf("bad include: %v", ferr)
	}
	if _, ferr := callResult[TaskSummary](t, e, "task.get", map[string]any{"id": "missing"}); errCode(ferr) != ErrNotFound {
		t.Fatalf("get missing: %v", ferr)
	}
	if _, ferr := callResult[TaskSummary](t, e, "task.get", map[string]any{"id": ""}); errCode(ferr) != ErrInvalid {
		t.Fatalf("get empty id: %v", ferr)
	}
}
