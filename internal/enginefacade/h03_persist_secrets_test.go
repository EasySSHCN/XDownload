package enginefacade

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// H-03: ref-derived header/proxy plaintext must never be written to
// tasks.json; same-process run/pause/resume keeps working; a new process
// re-resolves the refs through hostOps, and unresolvable tasks fail resume
// with an explicit contract error instead of running without secrets.

func readTasksJSON(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "db", "tasks.json"))
	if err != nil {
		t.Fatalf("read tasks.json: %v", err)
	}
	return string(b)
}

func assertNoPlaintext(t *testing.T, data string, forbidden ...string) {
	t.Helper()
	for _, f := range forbidden {
		if f != "" && strings.Contains(data, f) {
			t.Fatalf("tasks.json contains forbidden plaintext %q", f)
		}
	}
}

func TestH03RefSecretsNotPersistedAndLifecycle(t *testing.T) {
	payload := bytes.Repeat([]byte("xdownload-h03-"), 4096) // ~53 KiB
	var mu sync.Mutex
	var gotHeader string
	// Servers are closed by t.Cleanup registered before newTestEngine: cleanups
	// run LIFO, so the engine is destroyed first (cancelling downloads and
	// closing its client connections) and only then are the servers closed.
	// Closing a server while a handler is still writing can otherwise block.
	var proxySrv *httptest.Server
	var gs *resilientServer
	t.Cleanup(func() {
		if gs != nil {
			gs.Close()
		}
		if proxySrv != nil {
			proxySrv.Close()
		}
	})
	proxySrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if v := r.Header.Get("X-Secret-Test"); v != "" {
			gotHeader = v
		}
		mu.Unlock()
		http.ServeContent(w, r, "secret.bin", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	proxyURL := "http://u:h03-proxy-pass@" + strings.TrimPrefix(proxySrv.URL, "http://")

	e, dir := newTestEngine(t)
	fh := newFakeHost(t.TempDir())
	fh.secrets["hdr-1"] = map[string]string{"headers": `{"X-Secret-Test":"s3cr3t-token"}`}
	fh.secrets["proxy-1"] = map[string]string{"proxy": proxyURL}
	e.SetHostOps(fh)
	mustStart(t, e)

	// Add paused so tasks.json is flushed before any network happens.
	added, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls": []map[string]any{{"url": "http://origin.invalid/secret.bin"}},
		"options": map[string]any{
			"headersRef":  "hdr-1",
			"proxyRef":    "proxy-1",
			"fileName":    "secret.bin",
			"startPaused": true,
		},
	})
	if ferr != nil || len(added.Tasks) != 1 {
		t.Fatalf("task.add refs: %+v %v", added, ferr)
	}
	id := added.Tasks[0].ID
	raw := readTasksJSON(t, dir)
	assertNoPlaintext(t, raw, "s3cr3t-token", "h03-proxy-pass", proxyURL, proxySrv.URL)
	if !strings.Contains(raw, `"headers_ref": "hdr-1"`) || !strings.Contains(raw, `"proxy_ref": "proxy-1"`) {
		t.Fatalf("tasks.json must keep the refs (non-secret): %s", raw)
	}

	// Resume in the same process: resolved header and proxy still work.
	if r, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{
		"ids": []string{id}, "action": "resume",
	}); ferr != nil || !r.Results[0].OK {
		t.Fatalf("resume: %+v %v", r, ferr)
	}
	waitCompleted(t, e, id)
	mu.Lock()
	hdr := gotHeader
	mu.Unlock()
	if hdr != "s3cr3t-token" {
		t.Fatalf("origin did not receive injected header, got %q", hdr)
	}
	got, err := os.ReadFile(filepath.Join(dir, "work", "secret.bin"))
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("download content mismatch: err=%v len=%d", err, len(got))
	}
	// Terminal persist (completed) must still not write the plaintext.
	assertNoPlaintext(t, readTasksJSON(t, dir), "s3cr3t-token", "h03-proxy-pass", proxyURL, proxySrv.URL)

	// Pause / resume with a gated server keeps working with headersRef.
	payload2 := bytes.Repeat([]byte("gated-h03-"), 32768) // 256 KiB
	gate := make(chan struct{})
	gs = gatedPayloadServer(payload2, map[string]chan struct{}{"/gate.bin": gate}, nil, nil)
	fh.secrets["hdr-gate"] = map[string]string{"headers": `{"X-Gate":"gate-secret-value"}`}
	added2, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": gs.URL + "/gate.bin"}},
		"options": map[string]any{"headersRef": "hdr-gate", "fileName": "gate.bin"},
	})
	if ferr != nil || len(added2.Tasks) != 1 {
		t.Fatalf("task.add gated: %+v %v", added2, ferr)
	}
	id2 := added2.Tasks[0].ID
	waitTaskState(t, e, id2, TaskDownloading)
	waitFor(t, 5*time.Second, "some bytes before pause", func() bool {
		s, ferr := callResult[TaskSummary](t, e, "task.get", map[string]any{"id": id2})
		return ferr == nil && s.CompletedBytes > 0
	})
	if r, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{
		"ids": []string{id2}, "action": "pause",
	}); ferr != nil || !r.Results[0].OK {
		t.Fatalf("pause: %+v %v", r, ferr)
	}
	waitTaskState(t, e, id2, TaskPaused)
	assertNoPlaintext(t, readTasksJSON(t, dir), "gate-secret-value")
	close(gate)
	if r, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{
		"ids": []string{id2}, "action": "resume",
	}); ferr != nil || !r.Results[0].OK {
		t.Fatalf("resume after pause: %+v %v", r, ferr)
	}
	waitCompleted(t, e, id2)
	got2, err := os.ReadFile(filepath.Join(dir, "work", "gate.bin"))
	if err != nil || !bytes.Equal(got2, payload2) {
		t.Fatalf("pause/resume content mismatch: err=%v len=%d want=%d", err, len(got2), len(payload2))
	}
	assertNoPlaintext(t, readTasksJSON(t, dir), "gate-secret-value")
}

func TestH03RestartRehydratesRefsAndExplicitFailure(t *testing.T) {
	payload := bytes.Repeat([]byte("xdownload-restart-"), 2048)
	var mu sync.Mutex
	var gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if v := r.Header.Get("X-Restart"); v != "" {
			gotHeader = v
		}
		mu.Unlock()
		http.ServeContent(w, r, "restart.bin", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	defer srv.Close()

	dir := t.TempDir()
	work := filepath.Join(dir, "work")

	// First process: add a paused ref task, then shut down.
	e1, err := New(Options{DataDir: dir, WorkDir: work})
	if err != nil {
		t.Fatalf("New e1: %v", err)
	}
	fh1 := newFakeHost(t.TempDir())
	fh1.secrets["hdr-restart"] = map[string]string{"headers": `{"X-Restart":"restart-secret"}`}
	e1.SetHostOps(fh1)
	mustStart(t, e1)
	added, ferr := callResult[TaskAddResult](t, e1, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/restart.bin"}},
		"options": map[string]any{"headersRef": "hdr-restart", "fileName": "restart.bin", "startPaused": true},
	})
	if ferr != nil {
		t.Fatalf("task.add: %v", ferr)
	}
	id := added.Tasks[0].ID
	assertNoPlaintext(t, readTasksJSON(t, dir), "restart-secret")
	e1.Destroy()

	// Second process: host ops registered before engine.start -> re-resolve.
	e2, err := New(Options{DataDir: dir, WorkDir: work})
	if err != nil {
		t.Fatalf("New e2: %v", err)
	}
	fh2 := newFakeHost(t.TempDir())
	fh2.secrets["hdr-restart"] = map[string]string{"headers": `{"X-Restart":"restart-secret"}`}
	e2.SetHostOps(fh2)
	mustStart(t, e2)
	rc := fh2.resolveCalls()
	if len(rc) != 1 || rc[0].ref != "hdr-restart" || rc[0].key != "headers" {
		t.Fatalf("restart resolve_secret calls: %+v", rc)
	}
	if r, ferr := callResult[TaskActionResult](t, e2, "task.action", map[string]any{
		"ids": []string{id}, "action": "resume",
	}); ferr != nil || !r.Results[0].OK {
		t.Fatalf("resume after restart: %+v %v", r, ferr)
	}
	waitCompleted(t, e2, id)
	mu.Lock()
	hdr := gotHeader
	mu.Unlock()
	if hdr != "restart-secret" {
		t.Fatalf("restored task did not send the re-resolved header, got %q", hdr)
	}
	assertNoPlaintext(t, readTasksJSON(t, dir), "restart-secret")

	// Third process: add another paused ref task, then restart without host
	// ops. Resume must fail explicitly (not run without the secret); after
	// host ops are registered, retrying resume succeeds.
	fh2.secrets["hdr-pending"] = map[string]string{"headers": `{"X-Restart":"pending-secret"}`}
	added3, ferr := callResult[TaskAddResult](t, e2, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/pending.bin"}},
		"options": map[string]any{"headersRef": "hdr-pending", "fileName": "pending.bin", "startPaused": true},
	})
	if ferr != nil {
		t.Fatalf("task.add pending: %v", ferr)
	}
	id3 := added3.Tasks[0].ID
	e2.Destroy()
	assertNoPlaintext(t, readTasksJSON(t, dir), "restart-secret", "pending-secret")

	e3, err := New(Options{DataDir: dir, WorkDir: work})
	if err != nil {
		t.Fatalf("New e3: %v", err)
	}
	t.Cleanup(func() { e3.Destroy() })
	mustStart(t, e3) // no host ops yet
	if r, ferr := callResult[TaskActionResult](t, e3, "task.action", map[string]any{
		"ids": []string{id3}, "action": "resume",
	}); ferr != nil || len(r.Results) != 1 || r.Results[0].OK || errCode(r.Results[0].Error) != ErrUnsupported {
		t.Fatalf("resume without host ops must fail E_UNSUPPORTED explicitly: %+v %v", r, ferr)
	}
	fh3 := newFakeHost(t.TempDir())
	fh3.secrets["hdr-pending"] = map[string]string{"headers": `{"X-Restart":"pending-secret"}`}
	e3.SetHostOps(fh3)
	if r, ferr := callResult[TaskActionResult](t, e3, "task.action", map[string]any{
		"ids": []string{id3}, "action": "resume",
	}); ferr != nil || len(r.Results) != 1 || !r.Results[0].OK {
		t.Fatalf("resume after registering host ops: %+v %v", r, ferr)
	}
	waitCompleted(t, e3, id3)
	assertNoPlaintext(t, readTasksJSON(t, dir), "restart-secret", "pending-secret")
}

func TestH03LegacyPlaintextScrubbedOnStart(t *testing.T) {
	dir := t.TempDir()
	work := filepath.Join(dir, "work")
	if err := os.MkdirAll(filepath.Join(dir, "db"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}
	legacy := `{
  "schemaVersion": 2,
  "rows": [
    {
      "id": "legacy-h03",
      "uris": "[\"http://127.0.0.1:1/legacy.bin\"]",
      "state": "paused",
      "dir": "` + strings.ReplaceAll(work, `\`, `\\`) + `",
      "out": "legacy.bin",
      "total": 0,
      "done": 0,
      "etag": "",
      "last_modified": "",
      "created_at": 1700000000,
      "updated_at": 1700000000,
      "headers": {"X-Legacy": "legacy-plain-token"},
      "proxy": "http://user:legacy-proxy-pass@127.0.0.1:9"
    }
  ]
}`
	if err := os.WriteFile(filepath.Join(dir, "db", "tasks.json"), []byte(legacy), 0o644); err != nil {
		t.Fatalf("write legacy tasks.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "db", "tasks.json.bak1"), []byte(legacy), 0o644); err != nil {
		t.Fatalf("write legacy backup: %v", err)
	}
	e, err := New(Options{DataDir: dir, WorkDir: work})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { e.Destroy() })
	mustStart(t, e)
	raw := readTasksJSON(t, dir)
	assertNoPlaintext(t, raw, "legacy-plain-token", "legacy-proxy-pass")
	// Rotation backups from before the migration must be gone as well.
	for i := 1; i <= 3; i++ {
		bak := filepath.Join(dir, "db", "tasks.json.bak"+string(rune('0'+i)))
		if b, err := os.ReadFile(bak); err == nil {
			assertNoPlaintext(t, string(b), "legacy-plain-token", "legacy-proxy-pass")
		}
	}
	// Legacy task stays visible but resume is blocked with an explicit error.
	if r, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{
		"ids": []string{"legacy-h03"}, "action": "resume",
	}); ferr != nil || len(r.Results) != 1 || r.Results[0].OK || errCode(r.Results[0].Error) != ErrState {
		t.Fatalf("legacy scrubbed task resume must fail E_STATE: %+v %v", r, ferr)
	}
}

func TestH03BackupPlaintextScrubbedWhenPrimaryClean(t *testing.T) {
	dir := t.TempDir()
	work := filepath.Join(dir, "work")
	db := filepath.Join(dir, "db")
	if err := os.MkdirAll(db, 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}
	clean := "{\n  \"schemaVersion\": 2,\n  \"rows\": []\n}"
	if err := os.WriteFile(filepath.Join(db, "tasks.json"), []byte(clean), 0o644); err != nil {
		t.Fatalf("write primary: %v", err)
	}
	legacy := `{
  "schemaVersion": 2,
  "rows": [
    {
      "id": "legacy-bak",
      "uris": "[\"http://127.0.0.1:1/old.bin\"]",
      "state": "paused",
      "dir": "` + strings.ReplaceAll(work, `\`, `\\`) + `",
      "out": "old.bin",
      "total": 0, "done": 0, "etag": "", "last_modified": "",
      "created_at": 1700000000, "updated_at": 1700000000,
      "headers": {"X-Legacy": "bak-plain-token"},
      "proxy": "http://user:bak-proxy-pass@127.0.0.1:9"
    }
  ]
}`
	if err := os.WriteFile(filepath.Join(db, "tasks.json.bak1"), []byte(legacy), 0o644); err != nil {
		t.Fatalf("write backup: %v", err)
	}
	e, err := New(Options{DataDir: dir, WorkDir: work})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { e.Destroy() })
	mustStart(t, e)
	b, err := os.ReadFile(filepath.Join(db, "tasks.json.bak1"))
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	assertNoPlaintext(t, string(b), "bak-plain-token", "bak-proxy-pass")
	if !strings.Contains(string(b), "legacy-bak") {
		t.Fatalf("backup should keep non-secret task rows for recovery: %s", string(b))
	}
}
