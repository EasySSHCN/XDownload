package enginefacade

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// gatedPayloadServer serves payload for HEAD/path requests; ranged GETs for
// paths present in gates block after sending headers until that gate closes.
// Paths with flaky != nil and flakyOK false return 503 so probe fails fast.
// resilientServer is a loopback test server whose accept loop survives
// transient Windows accept errors (e.g. WSAECONNRESET when a client resets a
// connection before it is accepted).  httptest.Server stops serving and closes
// its listener on such an error, which turns a canceled probe (pause) into a
// later "connection refused" for the resumed task.
type resilientServer struct {
	URL  string
	addr string
	h    http.Handler

	mu   sync.Mutex
	ln   net.Listener
	stop chan struct{}
	once sync.Once
	wg   sync.WaitGroup
}

type nopCloseListener struct{ net.Listener }

func (nopCloseListener) Close() error { return nil }

// newResilientServer serves h on a loopback listener.  On Windows a client
// reset around Accept can put the listening socket into a state where AcceptEx
// returns WSAENOTSOCK ("an operation was attempted on something that is not a
// socket") forever; httptest.Server then stops and closes its listener, making
// a later probe fail with "connection refused".  The accept loop below
// re-binds the same address when Serve returns so pause/resume tests stay
// deterministic.
func newResilientServer(h http.Handler) *resilientServer {
	var ln net.Listener
	var err error
	for attempt := 0; attempt < 50; attempt++ {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		panic(err)
	}
	rs := &resilientServer{
		URL:  "http://" + ln.Addr().String(),
		addr: ln.Addr().String(),
		h:    h,
		ln:   ln,
		stop: make(chan struct{}),
	}
	rs.wg.Add(1)
	go func() {
		defer rs.wg.Done()
		for {
			rs.mu.Lock()
			ln := rs.ln
			rs.mu.Unlock()
			srv := &http.Server{Handler: rs.h}
			_ = srv.Serve(nopCloseListener{Listener: ln})
			select {
			case <-rs.stop:
				return
			default:
			}
			// Re-bind the same address to recover from a broken accept socket.
			rs.mu.Lock()
			if rs.ln == ln {
				_ = ln.Close()
				for {
					nl, lerr := net.Listen("tcp", rs.addr)
					if lerr == nil {
						rs.ln = nl
						break
					}
					select {
					case <-rs.stop:
						rs.mu.Unlock()
						return
					case <-time.After(10 * time.Millisecond):
					}
				}
			}
			rs.mu.Unlock()
		}
	}()
	return rs
}

func (rs *resilientServer) Close() {
	rs.once.Do(func() {
		close(rs.stop)
		rs.mu.Lock()
		_ = rs.ln.Close()
		rs.mu.Unlock()
		rs.wg.Wait()
	})
}

func gatedPayloadServer(payload []byte, gates map[string]chan struct{}, flaky map[string]*atomic.Bool, flakyOK *atomic.Bool) *resilientServer {
	return newResilientServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if flakyOK != nil {
			if _, isFlaky := flaky[path]; isFlaky && !flakyOK.Load() {
				http.Error(w, "flaky unavailable", http.StatusServiceUnavailable)
				return
			}
		}
		gate, gated := gates[path]
		if !gated {
			http.ServeContent(w, r, "file.bin", time.Unix(1700000000, 0), bytes.NewReader(payload))
			return
		}
		if r.Method == http.MethodHead {
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusOK)
			return
		}
		start, end := 0, len(payload)-1
		if rng := r.Header.Get("Range"); strings.HasPrefix(rng, "bytes=") {
			parts := strings.SplitN(strings.TrimPrefix(rng, "bytes="), "-", 2)
			if len(parts) == 2 {
				if parts[0] != "" {
					start, _ = strconv.Atoi(parts[0])
				}
				if parts[1] != "" {
					end, _ = strconv.Atoi(parts[1])
				}
			}
		}
		if start < 0 || start > end || start >= len(payload) {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		if end >= len(payload) {
			end = len(payload) - 1
		}
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
		w.Header().Set("Content-Length", strconv.Itoa(end-start+1))
		w.WriteHeader(http.StatusPartialContent)
		flusher, _ := w.(http.Flusher)
		if flusher != nil {
			flusher.Flush()
		}
		// Trickle the body so the download stays active (and cancellable)
		// until the test closes the gate; pause cancels r.Context promptly.
		off := start
		for off <= end {
			select {
			case <-gate:
				_, _ = w.Write(payload[off : end+1])
				return
			case <-r.Context().Done():
				return
			default:
			}
			n := 512
			if off+n-1 > end {
				n = end - off + 1
			}
			if _, err := w.Write(payload[off : off+n]); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
			off += n
			if off > end {
				return
			}
			select {
			case <-gate:
			case <-r.Context().Done():
				return
			case <-time.After(300 * time.Millisecond):
			}
		}
	}))
}

func findTaskSummary(items []TaskSummary, id string) (TaskSummary, bool) {
	for _, it := range items {
		if it.ID == id {
			return it, true
		}
	}
	return TaskSummary{}, false
}

func TestTaskTimestampsLifecycle(t *testing.T) {
	payload := bytes.Repeat([]byte("timestamps-payload"), 4096) // ~72 KiB
	gates := map[string]chan struct{}{
		"/slow.bin":   make(chan struct{}),
		"/slow2.bin":  make(chan struct{}),
		"/slow3.bin":  make(chan struct{}),
		"/flaky.bin":  make(chan struct{}),
		"/flaky2.bin": make(chan struct{}),
	}
	var flakyOK atomic.Bool
	flaky := map[string]*atomic.Bool{
		"/flaky.bin":  &flakyOK,
		"/flaky2.bin": &flakyOK,
	}
	srv := gatedPayloadServer(payload, gates, flaky, &flakyOK)
	defer srv.Close()

	e, dir := newTestEngine(t)
	mustStart(t, e)

	nowUnix := func() int64 { return time.Now().Unix() }
	inRange := func(label string, v *int64, lo, hi int64) int64 {
		t.Helper()
		if v == nil {
			t.Fatalf("%s is nil, want within [%d,%d]", label, lo, hi)
		}
		if *v < lo || *v > hi {
			t.Fatalf("%s=%d outside [%d,%d]", label, *v, lo, hi)
		}
		return *v
	}
	addOne := func(engine *Engine, url, name string, opts map[string]any) string {
		t.Helper()
		options := map[string]any{"fileName": name}
		for k, v := range opts {
			options[k] = v
		}
		added, ferr := callResult[TaskAddResult](t, engine, "task.add", map[string]any{
			"urls":    []map[string]any{{"url": url}},
			"options": options,
		})
		if ferr != nil || len(added.Tasks) != 1 {
			t.Fatalf("task.add %s: %+v %v", name, added, ferr)
		}
		return added.Tasks[0].ID
	}
	checkThreeSources := func(engine *Engine, id string, started, completed *int64) {
		t.Helper()
		got, ferr := callResult[TaskSummary](t, engine, "task.get", map[string]any{"id": id})
		if ferr != nil || !int64PtrEqual(got.StartedAt, started) || !int64PtrEqual(got.CompletedAt, completed) {
			t.Fatalf("task.get timestamps: %+v %v", got, ferr)
		}
		listed, ferr := callResult[TaskListResult](t, engine, "task.list", map[string]any{"filter": "all", "limit": 50})
		if ferr != nil {
			t.Fatalf("task.list: %v", ferr)
		}
		li, ok := findTaskSummary(listed.Items, id)
		if !ok || !int64PtrEqual(li.StartedAt, started) || !int64PtrEqual(li.CompletedAt, completed) {
			t.Fatalf("task.list timestamps: ok=%v %+v", ok, li)
		}
		res, ferr := callResult[EventsResyncResult](t, engine, "events.resync", nil)
		if ferr != nil {
			t.Fatalf("events.resync: %v", ferr)
		}
		ri, ok := findTaskSummary(res.Tasks, id)
		if !ok || !int64PtrEqual(ri.StartedAt, started) || !int64PtrEqual(ri.CompletedAt, completed) {
			t.Fatalf("events.resync timestamps: ok=%v %+v", ok, ri)
		}
	}

	// --- 1) startedAt on first running; completedAt on terminal
	lo := nowUnix()
	id1 := addOne(e, srv.URL+"/slow.bin", "slow.bin", nil)
	s1 := waitTaskState(t, e, id1, TaskDownloading)
	hi := nowUnix()
	started1 := inRange("startedAt", s1.StartedAt, lo, hi)
	if s1.CompletedAt != nil {
		t.Fatalf("completedAt must be null while downloading: %v", *s1.CompletedAt)
	}
	checkThreeSources(e, id1, s1.StartedAt, nil)

	close(gates["/slow.bin"])
	final := waitCompleted(t, e, id1)
	completed1 := inRange("completedAt", final.CompletedAt, started1, nowUnix())
	if final.StartedAt == nil || *final.StartedAt != started1 {
		t.Fatalf("final startedAt changed: %v want %d", final.StartedAt, started1)
	}
	checkThreeSources(e, id1, &started1, &completed1)

	// --- 2) pause/resume keeps the original startedAt; completedAt only at end
	lo = nowUnix()
	id2 := addOne(e, srv.URL+"/slow2.bin", "slow2.bin", map[string]any{"startPaused": true})
	ps := waitTaskState(t, e, id2, TaskPaused)
	if ps.StartedAt != nil || ps.CompletedAt != nil {
		t.Fatalf("paused-before-start timestamps must be null: %+v", ps)
	}
	if r, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{"ids": []string{id2}, "action": "resume"}); ferr != nil || !r.Results[0].OK {
		t.Fatalf("resume 1: %+v %v", r, ferr)
	}
	s2 := waitTaskState(t, e, id2, TaskDownloading)
	started2 := inRange("slow2 startedAt", s2.StartedAt, lo, nowUnix())
	if s2.CompletedAt != nil {
		t.Fatalf("slow2 downloading completedAt must be null: %+v", s2)
	}
	if r, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{"ids": []string{id2}, "action": "pause"}); ferr != nil || !r.Results[0].OK {
		t.Fatalf("pause: %+v %v", r, ferr)
	}
	paused := waitTaskState(t, e, id2, TaskPaused)
	if paused.StartedAt == nil || *paused.StartedAt != started2 || paused.CompletedAt != nil {
		t.Fatalf("paused timestamps must keep startedAt: %+v", paused)
	}
	if r, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{"ids": []string{id2}, "action": "resume"}); ferr != nil || !r.Results[0].OK {
		t.Fatalf("resume 2: %+v %v", r, ferr)
	}
	s2b := waitTaskState(t, e, id2, TaskDownloading)
	if s2b.StartedAt == nil || *s2b.StartedAt != started2 || s2b.CompletedAt != nil {
		t.Fatalf("resume must not reset startedAt: %+v", s2b)
	}
	close(gates["/slow2.bin"])
	final2 := waitCompleted(t, e, id2)
	completed2 := inRange("slow2 completedAt", final2.CompletedAt, started2, nowUnix())
	if final2.StartedAt == nil || *final2.StartedAt != started2 {
		t.Fatalf("slow2 final startedAt: %v want %d", final2.StartedAt, started2)
	}
	_ = completed2

	// --- 3) failed: completedAt on failure; resume clears it and records anew
	lo = nowUnix()
	id3 := addOne(e, srv.URL+"/flaky.bin", "flaky.bin", nil)
	failed := waitTaskState(t, e, id3, TaskFailed)
	completed3 := inRange("failed completedAt", failed.CompletedAt, lo, nowUnix())
	if failed.StartedAt != nil {
		t.Fatalf("failed-before-download startedAt must be null: %v", *failed.StartedAt)
	}
	flakyOK.Store(true)
	lo = nowUnix()
	if r, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{"ids": []string{id3}, "action": "resume"}); ferr != nil || !r.Results[0].OK {
		t.Fatalf("resume failed: %+v %v", r, ferr)
	}
	fd := waitTaskState(t, e, id3, TaskDownloading)
	if fd.CompletedAt != nil {
		t.Fatalf("retried downloading must clear completedAt: %+v", fd)
	}
	started3 := inRange("retried startedAt", fd.StartedAt, lo, nowUnix())
	close(gates["/flaky.bin"])
	final3 := waitCompleted(t, e, id3)
	completed3b := inRange("retried completedAt", final3.CompletedAt, started3, nowUnix())
	if final3.StartedAt == nil || *final3.StartedAt != started3 {
		t.Fatalf("flaky final startedAt: %v want %d", final3.StartedAt, started3)
	}
	if completed3b < completed3 {
		t.Fatalf("retried completedAt %d older than first failure %d", completed3b, completed3)
	}

	// --- 4) paused task keeps startedAt across restart; completedAt null
	lo = nowUnix()
	id4 := addOne(e, srv.URL+"/slow3.bin", "slow3.bin", nil)
	s4 := waitTaskState(t, e, id4, TaskDownloading)
	started4 := inRange("slow3 startedAt", s4.StartedAt, lo, nowUnix())
	if r, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{"ids": []string{id4}, "action": "pause"}); ferr != nil || !r.Results[0].OK {
		t.Fatalf("pause slow3: %+v %v", r, ferr)
	}
	p4 := waitTaskState(t, e, id4, TaskPaused)
	if p4.StartedAt == nil || *p4.StartedAt != started4 || p4.CompletedAt != nil {
		t.Fatalf("paused slow3 timestamps: %+v", p4)
	}

	// --- 5) failed task persists completedAt across restart
	flakyOK.Store(false)
	lo = nowUnix()
	id5 := addOne(e, srv.URL+"/flaky2.bin", "flaky2.bin", nil)
	f5 := waitTaskState(t, e, id5, TaskFailed)
	completed5 := inRange("failed2 completedAt", f5.CompletedAt, lo, nowUnix())
	if f5.StartedAt != nil {
		t.Fatalf("failed2 startedAt must be null: %v", *f5.StartedAt)
	}

	// --- 6) restart: persisted timestamps are visible through the new engine
	if _, ferr := callResult[EngineStopResult](t, e, "engine.stop", nil); ferr != nil {
		t.Fatalf("engine.stop: %v", ferr)
	}
	e2, err := New(Options{DataDir: dir, WorkDir: filepath.Join(dir, "work")})
	if err != nil {
		t.Fatalf("New again: %v", err)
	}
	defer e2.Destroy()
	mustStart(t, e2)

	r1 := waitTaskState(t, e2, id1, TaskCompleted)
	if !int64PtrEqual(r1.StartedAt, &started1) || !int64PtrEqual(r1.CompletedAt, &completed1) {
		t.Fatalf("restored completed timestamps: %+v want %d/%d", r1, started1, completed1)
	}
	checkThreeSources(e2, id1, &started1, &completed1)
	r2 := waitTaskState(t, e2, id2, TaskCompleted)
	if !int64PtrEqual(r2.StartedAt, &started2) || !int64PtrEqual(r2.CompletedAt, &completed2) {
		t.Fatalf("restored slow2 timestamps: %+v want %d/%d", r2, started2, completed2)
	}
	r3 := waitTaskState(t, e2, id3, TaskCompleted)
	if !int64PtrEqual(r3.StartedAt, &started3) || !int64PtrEqual(r3.CompletedAt, &completed3b) {
		t.Fatalf("restored flaky timestamps: %+v want %d/%d", r3, started3, completed3b)
	}
	r4 := waitTaskState(t, e2, id4, TaskPaused)
	if !int64PtrEqual(r4.StartedAt, &started4) || r4.CompletedAt != nil {
		t.Fatalf("restored paused timestamps: %+v want started=%d completed=nil", r4, started4)
	}
	r5 := waitTaskState(t, e2, id5, TaskFailed)
	if r5.StartedAt != nil || !int64PtrEqual(r5.CompletedAt, &completed5) {
		t.Fatalf("restored failed timestamps: %+v want started=nil completed=%d", r5, completed5)
	}
}

// E-04: a legacy tasks.json row without started_at/completed_at keys
// deserializes as nil timestamps; the next flush writes the keys back.
func TestTaskTimesLegacyRow(t *testing.T) {
	dir := t.TempDir()
	work := filepath.Join(dir, "work")
	db := filepath.Join(dir, "db")
	if err := os.MkdirAll(db, 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}
	legacy := `{
  "schemaVersion": 2,
  "rows": [
    {
      "id": "legacy-times",
      "uris": "[\"http://127.0.0.1:1/legacy.bin\"]",
      "state": "paused",
      "dir": "` + strings.ReplaceAll(work, `\`, `\\`) + `",
      "out": "legacy.bin",
      "total": 0, "done": 0, "etag": "", "last_modified": "",
      "created_at": 1700000000, "updated_at": 1700000000
    }
  ]
}`
	if err := os.WriteFile(filepath.Join(db, "tasks.json"), []byte(legacy), 0o644); err != nil {
		t.Fatalf("write legacy tasks.json: %v", err)
	}
	e, err := New(Options{DataDir: dir, WorkDir: work})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { e.Destroy() })
	mustStart(t, e)
	got, ferr := callResult[TaskSummary](t, e, "task.get", map[string]any{"id": "legacy-times"})
	if ferr != nil || got.StartedAt != nil || got.CompletedAt != nil {
		t.Fatalf("legacy row timestamps must be null: %+v %v", got, ferr)
	}
	// A paused add triggers a snapshot flush of every row.
	if _, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": "http://127.0.0.1:1/other.bin"}},
		"options": map[string]any{"fileName": "other.bin", "startPaused": true},
	}); ferr != nil {
		t.Fatalf("task.add: %v", ferr)
	}
	raw := readTasksJSON(t, dir)
	if !strings.Contains(raw, `"id": "legacy-times"`) {
		t.Fatalf("legacy row missing after flush: %s", raw)
	}
	idx := strings.Index(raw, `"id": "legacy-times"`)
	tail := raw[idx:]
	if !strings.Contains(tail, `"started_at": null`) || !strings.Contains(tail, `"completed_at": null`) {
		t.Fatalf("legacy row not flushed with null timestamps: %s", tail)
	}
}

func TestDefaultRelDirAppliedToTaskAdd(t *testing.T) {
	payload := bytes.Repeat([]byte("rel-dir-"), 512)
	srv := servePayload(payload)
	defer srv.Close()

	e, dir := newTestEngine(t)
	mustStart(t, e)
	work := filepath.Join(dir, "work")

	// settings.patch normalizes defaultRelDir and affects the next task.add
	res, ferr := callResult[SettingsResult](t, e, "settings.patch", map[string]any{
		"rev":   0,
		"patch": map[string]any{"defaultRelDir": "dl//sub/"},
	})
	if ferr != nil || res.Rev != 1 || res.Values.DefaultRelDir != "dl/sub" {
		t.Fatalf("patch defaultRelDir: %+v %v", res, ferr)
	}
	add := func(params map[string]any) TaskSummary {
		t.Helper()
		added, ferr := callResult[TaskAddResult](t, e, "task.add", params)
		if ferr != nil || len(added.Tasks) != 1 {
			t.Fatalf("task.add: %+v %v", added, ferr)
		}
		s := waitCompleted(t, e, added.Tasks[0].ID)
		return s
	}
	s1 := add(map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/a.bin"}},
		"options": map[string]any{"fileName": "a.bin"},
	})
	if s1.RelPath != "dl/sub/a.bin" {
		t.Fatalf("defaultRelDir not applied: relPath=%q", s1.RelPath)
	}
	onDisk, err := os.ReadFile(filepath.Join(work, "dl", "sub", "a.bin"))
	if err != nil || !bytes.Equal(onDisk, payload) {
		t.Fatalf("downloaded file under defaultRelDir: err=%v len=%d", err, len(onDisk))
	}

	// changing defaultRelDir affects the next add, not existing tasks
	res, ferr = callResult[SettingsResult](t, e, "settings.patch", map[string]any{
		"rev":   1,
		"patch": map[string]any{"defaultRelDir": "other/dir"},
	})
	if ferr != nil || res.Rev != 2 || res.Values.DefaultRelDir != "other/dir" {
		t.Fatalf("patch defaultRelDir 2: %+v %v", res, ferr)
	}
	s2 := add(map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/b.bin"}},
		"options": map[string]any{"fileName": "b.bin"},
	})
	if s2.RelPath != "other/dir/b.bin" {
		t.Fatalf("new defaultRelDir not applied: relPath=%q", s2.RelPath)
	}
	got1, ferr := callResult[TaskSummary](t, e, "task.get", map[string]any{"id": s1.ID})
	if ferr != nil || got1.RelPath != "dl/sub/a.bin" {
		t.Fatalf("existing task relPath changed: %+v %v", got1, ferr)
	}
	if _, err := os.Stat(filepath.Join(work, "other", "dir", "b.bin")); err != nil {
		t.Fatalf("second task file missing: %v", err)
	}

	// explicit relDir overrides defaultRelDir
	s3 := add(map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/c.bin"}},
		"options": map[string]any{"fileName": "c.bin", "relDir": "explicit"},
	})
	if s3.RelPath != "explicit/c.bin" {
		t.Fatalf("explicit relDir must override default: relPath=%q", s3.RelPath)
	}
	if _, err := os.Stat(filepath.Join(work, "explicit", "c.bin")); err != nil {
		t.Fatalf("explicit relDir file missing: %v", err)
	}
}

func TestConflictPolicies(t *testing.T) {
	payload := bytes.Repeat([]byte("conflict-new-"), 128) // 1536 bytes
	srv := servePayload(payload)
	defer srv.Close()

	e, dir := newTestEngine(t)
	mustStart(t, e)
	work := filepath.Join(dir, "work")
	writeFile := func(name string, data []byte) string {
		t.Helper()
		p := filepath.Join(work, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatalf("write fixture: %v", err)
		}
		return p
	}
	readFile := func(p string) []byte {
		t.Helper()
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		return b
	}
	taskTotal := func() int {
		t.Helper()
		l, ferr := callResult[TaskListResult](t, e, "task.list", map[string]any{"filter": "all", "limit": 200})
		if ferr != nil {
			t.Fatalf("task.list: %v", ferr)
		}
		return l.Total
	}

	aPath := writeFile("a.bin", []byte("old-a"))
	a1Path := writeFile("a (1).bin", []byte("old-a1"))

	// 1) default conflict=rename: picks the first free "name (n).ext"
	added, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/a.bin"}},
		"options": map[string]any{"fileName": "a.bin"},
	})
	if ferr != nil || len(added.Tasks) != 1 {
		t.Fatalf("rename add: %+v %v", added, ferr)
	}
	renamed := waitCompleted(t, e, added.Tasks[0].ID)
	if renamed.RelPath != "a (2).bin" {
		t.Fatalf("rename relPath=%q want %q", renamed.RelPath, "a (2).bin")
	}
	if got := readFile(filepath.Join(work, "a (2).bin")); !bytes.Equal(got, payload) {
		t.Fatalf("renamed content mismatch: len=%d", len(got))
	}
	if string(readFile(aPath)) != "old-a" || string(readFile(a1Path)) != "old-a1" {
		t.Fatalf("rename must not touch existing files")
	}

	// switch settings to skip
	res, ferr := callResult[SettingsResult](t, e, "settings.patch", map[string]any{
		"rev": 0, "patch": map[string]any{"conflict": "skip"},
	})
	if ferr != nil || res.Rev != 1 || res.Values.Conflict != "skip" {
		t.Fatalf("patch conflict skip: %+v %v", res, ferr)
	}
	exPath := writeFile("exist.bin", []byte("existing"))
	before := taskTotal()
	// settings-level skip on an existing target -> E_CONFLICT, no new task
	if _, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/exist.bin"}},
		"options": map[string]any{"fileName": "exist.bin"},
	}); errCode(ferr) != ErrConflict {
		t.Fatalf("skip existing: got %v want E_CONFLICT", ferr)
	}
	if taskTotal() != before || string(readFile(exPath)) != "existing" {
		t.Fatalf("skip must not create a task or modify the existing file")
	}
	// task-level skip overrides settings (default rename) too
	if _, ferr := callResult[SettingsResult](t, e, "settings.patch", map[string]any{
		"rev": 1, "patch": map[string]any{"conflict": "rename"},
	}); ferr != nil {
		t.Fatalf("patch conflict rename: %v", ferr)
	}
	if _, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/a.bin"}},
		"options": map[string]any{"fileName": "a.bin", "conflict": "skip"},
	}); errCode(ferr) != ErrConflict {
		t.Fatalf("task-level skip: got %v want E_CONFLICT", ferr)
	}
	// preflight is atomic: a later existing name prevents earlier new tasks
	before = taskTotal()
	if _, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls": []map[string]any{
			{"url": srv.URL + "/newunique.bin"},
			{"url": srv.URL + "/exist.bin"},
		},
		"options": map[string]any{"conflict": "skip"},
	}); errCode(ferr) != ErrConflict {
		t.Fatalf("multi-url skip: got %v want E_CONFLICT", ferr)
	}
	if taskTotal() != before {
		t.Fatalf("multi-url skip must not create partial tasks")
	}
	if _, err := os.Stat(filepath.Join(work, "newunique.bin")); !os.IsNotExist(err) {
		t.Fatalf("multi-url skip must not create the first destination: %v", err)
	}

	// 2) overwrite via task-level override (settings currently rename)
	ovrPath := writeFile("ovr.bin", bytes.Repeat([]byte("z"), 5000)) // longer than payload
	ovrAdded, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/ovr.bin"}},
		"options": map[string]any{"fileName": "ovr.bin", "conflict": "overwrite", "startPaused": true},
	})
	if ferr != nil || len(ovrAdded.Tasks) != 1 {
		t.Fatalf("overwrite add: %+v %v", ovrAdded, ferr)
	}
	if _, err := os.Stat(ovrPath); !os.IsNotExist(err) {
		t.Fatalf("overwrite must remove the existing destination before download: %v", err)
	}
	if r, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{"ids": []string{ovrAdded.Tasks[0].ID}, "action": "resume"}); ferr != nil || !r.Results[0].OK {
		t.Fatalf("resume overwrite: %+v %v", r, ferr)
	}
	ovrFinal := waitCompleted(t, e, ovrAdded.Tasks[0].ID)
	if ovrFinal.RelPath != "ovr.bin" {
		t.Fatalf("overwrite relPath=%q", ovrFinal.RelPath)
	}
	if got := readFile(ovrPath); !bytes.Equal(got, payload) {
		t.Fatalf("overwrite content mismatch: len=%d want=%d", len(got), len(payload))
	}

	// 3) settings-level overwrite
	if _, ferr := callResult[SettingsResult](t, e, "settings.patch", map[string]any{
		"rev": 2, "patch": map[string]any{"conflict": "overwrite"},
	}); ferr != nil {
		t.Fatalf("patch conflict overwrite: %v", ferr)
	}
	setPath := writeFile("setovr.bin", []byte("old-setovr"))
	setAdded, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/setovr.bin"}},
		"options": map[string]any{"fileName": "setovr.bin"},
	})
	if ferr != nil || len(setAdded.Tasks) != 1 {
		t.Fatalf("settings overwrite add: %+v %v", setAdded, ferr)
	}
	setFinal := waitCompleted(t, e, setAdded.Tasks[0].ID)
	if setFinal.RelPath != "setovr.bin" {
		t.Fatalf("settings overwrite relPath=%q", setFinal.RelPath)
	}
	if got := readFile(setPath); !bytes.Equal(got, payload) {
		t.Fatalf("settings overwrite content mismatch: len=%d", len(got))
	}

	// 4) ask (Phase 1 item 5 / plan A): an existing destination returns
	// E_CONFLICT with the E04_ASK diagnostic marker, creates no task and leaves
	// every existing file untouched; ask with no conflict creates the task.
	askPath := writeFile("ask.bin", []byte("old-ask"))
	if _, ferr := callResult[SettingsResult](t, e, "settings.patch", map[string]any{
		"rev": 3, "patch": map[string]any{"conflict": "ask"},
	}); ferr != nil {
		t.Fatalf("patch conflict ask: %v", ferr)
	}
	before = taskTotal()
	if _, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/ask.bin"}},
		"options": map[string]any{"fileName": "ask.bin"},
	}); errCode(ferr) != ErrConflict || !strings.Contains(ferr.Detail, "E04_ASK") {
		t.Fatalf("settings ask hit: got %v want E_CONFLICT with E04_ASK", ferr)
	}
	if taskTotal() != before {
		t.Fatalf("ask hit must not create tasks")
	}
	if string(readFile(askPath)) != "old-ask" {
		t.Fatalf("ask hit must leave the existing file untouched")
	}
	if _, err := os.Stat(filepath.Join(work, "ask (1).bin")); !os.IsNotExist(err) {
		t.Fatalf("ask hit must not rename/create a sibling file: %v", err)
	}
	// ask with no conflict proceeds normally.
	askNew, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/ask-new.bin"}},
		"options": map[string]any{"fileName": "ask-new.bin"},
	})
	if ferr != nil || len(askNew.Tasks) != 1 {
		t.Fatalf("ask no-conflict add: %+v %v", askNew, ferr)
	}
	waitCompleted(t, e, askNew.Tasks[0].ID)

	// 5) host targets: conflict=ask is unsupported (D2) and must not call
	// open_write; rename/overwrite/skip keep the host behavior.
	fh := newFakeHost(t.TempDir())
	e.SetHostOps(fh)
	before = taskTotal()
	if _, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls": []map[string]any{{"url": srv.URL + "/h.bin"}},
		"options": map[string]any{
			"targetRef": "mediastore:downloads", "fileName": "h.bin", "startPaused": true,
		},
	}); errCode(ferr) != ErrUnsupported {
		t.Fatalf("settings ask on host target: got %v want E_UNSUPPORTED", ferr)
	}
	if len(fh.openCalls()) != 0 || taskTotal() != before {
		t.Fatalf("host ask must not call open_write or create tasks")
	}
	if _, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/ask2.bin"}},
		"options": map[string]any{"targetRef": "mediastore:downloads", "fileName": "ask2.bin", "conflict": "ask", "startPaused": true},
	}); errCode(ferr) != ErrUnsupported {
		t.Fatalf("task-level ask on host target: got %v want E_UNSUPPORTED", ferr)
	}
	if _, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls": []map[string]any{{"url": srv.URL + "/h2.bin"}},
		"options": map[string]any{
			"targetRef": "mediastore:downloads", "fileName": "h2.bin", "conflict": "rename", "startPaused": true,
		},
	}); ferr != nil {
		t.Fatalf("host target rename add: %v", ferr)
	}
	opens := fh.openCalls()
	if len(opens) != 1 || opens[0].relPath != "h2.bin" {
		t.Fatalf("host open_write: %+v", opens)
	}
}
