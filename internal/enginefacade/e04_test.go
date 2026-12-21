package enginefacade

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// E-04 Phase 1 item 4: settings.defaultTargetRef accepts private,
// mediastore:downloads and saf:content://<authority>/tree/<encoded>; the
// default is applied to task.add when targetRef is omitted; explicit
// options.targetRef overrides it; host targets require host ops.
func TestE04DefaultTargetRefSettingsAndTaskAdd(t *testing.T) {
	e, dir := newTestEngine(t)
	fh := newFakeHost(t.TempDir())
	e.SetHostOps(fh)
	mustStart(t, e)
	col := newCollector(t, e)

	// settings.patch -> mediastore:downloads (host ops registered)
	res, ferr := callResult[SettingsResult](t, e, "settings.patch", map[string]any{
		"rev": 0, "patch": map[string]any{"defaultTargetRef": MediaStoreDownloadsRef},
	})
	if ferr != nil || res.Rev != 1 || res.Values.DefaultTargetRef != MediaStoreDownloadsRef {
		t.Fatalf("patch mediastore: %+v %v", res, ferr)
	}
	ev := col.waitFor(t, 3e9, func(ev eventRec) bool {
		return ev.Type == "settings.changed"
	})
	var sd settingsChangedEventData
	if err := json.Unmarshal(ev.Data, &sd); err != nil || sd.Rev != 1 || len(sd.Changed) != 1 || sd.Changed[0] != "defaultTargetRef" {
		t.Fatalf("settings.changed: %+v err=%v %s", sd, err, string(ev.Data))
	}

	// task.add without targetRef uses the settings default -> open_write.
	added, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": "http://origin.invalid/def.bin"}},
		"options": map[string]any{"fileName": "def.bin", "startPaused": true},
	})
	if ferr != nil || len(added.Tasks) != 1 {
		t.Fatalf("default host add: %+v %v", added, ferr)
	}
	opens := fh.openCalls()
	if len(opens) != 1 || opens[0].targetRef != MediaStoreDownloadsRef || opens[0].relPath != "def.bin" {
		t.Fatalf("default host open_write: %+v", opens)
	}
	got, ferr := callResult[TaskSummary](t, e, "task.get", map[string]any{"id": added.Tasks[0].ID})
	if ferr != nil || got.TargetRef != MediaStoreDownloadsRef || got.RelPath != "def.bin" {
		t.Fatalf("default host summary: %+v %v", got, ferr)
	}

	// explicit options.targetRef=private overrides the default; no open_write.
	priv, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": "http://origin.invalid/priv.bin"}},
		"options": map[string]any{"targetRef": PrivateStorageRef, "fileName": "priv.bin", "startPaused": true},
	})
	if ferr != nil || len(priv.Tasks) != 1 {
		t.Fatalf("explicit private add: %+v %v", priv, ferr)
	}
	ps, ferr := callResult[TaskSummary](t, e, "task.get", map[string]any{"id": priv.Tasks[0].ID})
	if ferr != nil || ps.TargetRef != PrivateStorageRef || ps.RelPath != "priv.bin" {
		t.Fatalf("explicit private summary: %+v %v", ps, ferr)
	}
	if len(fh.openCalls()) != 1 {
		t.Fatalf("explicit private must not call open_write: %+v", fh.openCalls())
	}

	// SAF tree target: format accepted, persisted, applied as default.
	const safRef = "saf:content://com.android.externalstorage.documents/tree/primary%3ADownload%2FXDownload"
	res, ferr = callResult[SettingsResult](t, e, "settings.patch", map[string]any{
		"rev": 1, "patch": map[string]any{"defaultTargetRef": safRef},
	})
	if ferr != nil || res.Rev != 2 || res.Values.DefaultTargetRef != safRef {
		t.Fatalf("patch saf: %+v %v", res, ferr)
	}
	added2, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": "http://origin.invalid/s.bin"}},
		"options": map[string]any{"fileName": "s.bin", "startPaused": true},
	})
	if ferr != nil || len(added2.Tasks) != 1 {
		t.Fatalf("saf default add: %+v %v", added2, ferr)
	}
	opens = fh.openCalls()
	if len(opens) != 2 || opens[1].targetRef != safRef || opens[1].relPath != "s.bin" {
		t.Fatalf("saf open_write: %+v", opens)
	}

	// Unknown / malformed targets are rejected without changing rev/values.
	bad := []struct {
		name string
		val  any
		code string
	}{
		{"unknown scheme", "foo:bar", ErrUnsupported},
		{"empty", "", ErrInvalid},
		{"blank", "   ", ErrInvalid},
		{"saf missing tree", "saf:content://com.example/x", ErrUnsupported},
		{"saf empty tree id", "saf:content://com.example/tree/", ErrUnsupported},
		{"saf tree suffix", "saf:content://com.example/tree/a/document/b", ErrUnsupported},
		{"saf bad encoding", "saf:content://com.example/tree/a%2", ErrUnsupported},
		{"saf whitespace", "saf:content://com.example/tree/a b", ErrUnsupported},
		{"saf query", "saf:content://com.example/tree/a?x=1", ErrUnsupported},
		{"saf bad authority", "saf:content://co mexample/tree/a", ErrUnsupported},
		{"saf not content", "saf:http://com.example/tree/a", ErrUnsupported},
	}
	for _, tc := range bad {
		if _, ferr := callResult[SettingsResult](t, e, "settings.patch", map[string]any{
			"rev": 2, "patch": map[string]any{"defaultTargetRef": tc.val},
		}); errCode(ferr) != tc.code {
			t.Fatalf("%s: got %v want %s", tc.name, ferr, tc.code)
		}
	}
	sg, ferr := callResult[SettingsResult](t, e, "settings.get", nil)
	if ferr != nil || sg.Rev != 2 || sg.Values.DefaultTargetRef != safRef {
		t.Fatalf("settings changed by rejected patches: %+v %v", sg, ferr)
	}

	// OpenWrite error is passed through with its contract code.
	fh.mu.Lock()
	fh.openErr["denied.bin"] = NewError(ErrStoragePermission, "denied")
	fh.mu.Unlock()
	if _, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": "http://origin.invalid/denied.bin"}},
		"options": map[string]any{"fileName": "denied.bin", "startPaused": true},
	}); errCode(ferr) != ErrStoragePermission {
		t.Fatalf("open_write error passthrough: got %v want E_STORAGE_PERMISSION", ferr)
	}

	// Without host ops, non-private targets are rejected on patch and add.
	e.SetHostOps(nil)
	if _, ferr := callResult[SettingsResult](t, e, "settings.patch", map[string]any{
		"rev": 2, "patch": map[string]any{"defaultTargetRef": MediaStoreDownloadsRef},
	}); errCode(ferr) != ErrUnsupported {
		t.Fatalf("mediastore patch without host ops: %v", ferr)
	}
	if _, ferr := callResult[SettingsResult](t, e, "settings.patch", map[string]any{
		"rev": 2, "patch": map[string]any{"defaultTargetRef": safRef},
	}); errCode(ferr) != ErrUnsupported {
		t.Fatalf("saf patch without host ops: %v", ferr)
	}
	if _, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": "http://origin.invalid/noops.bin"}},
		"options": map[string]any{"fileName": "noops.bin", "startPaused": true},
	}); errCode(ferr) != ErrUnsupported {
		t.Fatalf("default host add without host ops: got %v want E_UNSUPPORTED", ferr)
	}

	// Persisted default reloads across a new Engine instance.
	e.Destroy()
	e2, err := New(Options{DataDir: dir, WorkDir: filepath.Join(dir, "work")})
	if err != nil {
		t.Fatalf("New again: %v", err)
	}
	defer e2.Destroy()
	persisted, ferr := callResult[SettingsResult](t, e2, "settings.get", nil)
	if ferr != nil || persisted.Rev != 2 || persisted.Values.DefaultTargetRef != safRef {
		t.Fatalf("persisted defaultTargetRef: %+v %v", persisted, ferr)
	}
}

// E-04 Phase 1: a stored settings.json defaultTargetRef outside the accepted
// grammar fails engine load with E_INVALID (manual repair restores service).
func TestE04InvalidStoredDefaultTargetRefRejected(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "db")
	if err := os.MkdirAll(db, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	body := `{"schemaVersion":1,"rev":0,"values":{"defaultTargetRef":"foo:bar","defaultRelDir":"","conflict":"rename","maxConcurrent":5,"connectionsPerTask":32,"globalLimitBps":0}}`
	if err := os.WriteFile(filepath.Join(db, "settings.json"), []byte(body), 0o644); err != nil {
		t.Fatalf("write settings: %v", err)
	}
	_, err := New(Options{DataDir: dir, WorkDir: filepath.Join(dir, "work")})
	ce, ok := err.(*Error)
	if !ok || errCode(ce) != ErrInvalid {
		t.Fatalf("New with invalid defaultTargetRef: got %v want E_INVALID", err)
	}
}

// E-04 Phase 1 item 5 (plan A): conflict=ask returns E_CONFLICT with the
// E04_ASK diagnostic marker when the private destination is occupied, creates
// no task and leaves files untouched; explicit rename/overwrite/skip keep
// their behavior; host targets reject ask with E_UNSUPPORTED and never call
// open_write.
func TestE04ConflictAskPolicy(t *testing.T) {
	payload := bytes.Repeat([]byte("e04-new-"), 200) // 1600 bytes
	// resilient loopback server: repeated sequential downloads must not trip
	// the Windows httptest accept-socket flake (see w06-increment2 §7).
	// Registered before newTestEngine so LIFO cleanup destroys the engine
	// (closing its client connections) before the server is closed.
	var srv *resilientServer
	t.Cleanup(func() {
		if srv != nil {
			srv.Close()
		}
	})
	srv = gatedPayloadServer(payload, map[string]chan struct{}{}, nil, nil)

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
	readFile := func(p string) string {
		t.Helper()
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		return string(b)
	}
	taskTotal := func(engine *Engine) int {
		t.Helper()
		l, ferr := callResult[TaskListResult](t, engine, "task.list", map[string]any{"filter": "all", "limit": 200})
		if ferr != nil {
			t.Fatalf("task.list: %v", ferr)
		}
		return l.Total
	}
	patchConflict := func(rev int, policy string) {
		t.Helper()
		res, ferr := callResult[SettingsResult](t, e, "settings.patch", map[string]any{
			"rev": rev, "patch": map[string]any{"conflict": policy},
		})
		if ferr != nil || res.Values.Conflict != policy {
			t.Fatalf("patch conflict=%s: %+v %v", policy, res, ferr)
		}
	}
	add := func(urls []string, opts map[string]any) (TaskAddResult, *Error) {
		t.Helper()
		list := make([]map[string]any, len(urls))
		for i, u := range urls {
			list[i] = map[string]any{"url": u}
		}
		params := map[string]any{"urls": list}
		if opts != nil {
			params["options"] = opts
		}
		return callResult[TaskAddResult](t, e, "task.add", params)
	}

	dupPath := writeFile("dup.bin", []byte("old-dup"))
	ovrPath := writeFile("ovr.bin", bytes.Repeat([]byte("z"), 6000))
	batchPath := writeFile("batch.bin", []byte("old-batch"))

	// settings-level ask hit -> E_CONFLICT + E04_ASK, zero writes/tasks.
	patchConflict(0, "ask")
	before := taskTotal(e)
	_, ferr := add([]string{srv.URL + "/dup.bin"}, map[string]any{"fileName": "dup.bin"})
	if errCode(ferr) != ErrConflict || ferr == nil || !strings.Contains(ferr.Detail, "E04_ASK") {
		t.Fatalf("ask hit: got %v want E_CONFLICT with E04_ASK", ferr)
	}
	if !strings.Contains(ferr.Detail, "rel_path=dup.bin") || !strings.Contains(ferr.Detail, "reason=on_disk") {
		t.Fatalf("ask detail: %q", ferr.Detail)
	}
	if taskTotal(e) != before || readFile(dupPath) != "old-dup" {
		t.Fatalf("ask hit changed tasks or existing file")
	}
	if _, err := os.Stat(filepath.Join(work, "dup (1).bin")); !os.IsNotExist(err) {
		t.Fatalf("ask hit must not rename/create: %v", err)
	}

	// task-level ask overrides settings rename.
	patchConflict(1, "rename")
	_, ferr = add([]string{srv.URL + "/dup.bin"}, map[string]any{"fileName": "dup.bin", "conflict": "ask"})
	if errCode(ferr) != ErrConflict || ferr == nil || !strings.Contains(ferr.Detail, "E04_ASK") {
		t.Fatalf("task-level ask: got %v want E_CONFLICT with E04_ASK", ferr)
	}
	if taskTotal(e) != before || readFile(dupPath) != "old-dup" {
		t.Fatalf("task-level ask changed tasks or existing file")
	}

	// ask with no conflict succeeds.
	patchConflict(2, "ask")
	okAdd, ferr := add([]string{srv.URL + "/fresh.bin"}, map[string]any{"fileName": "fresh.bin"})
	if ferr != nil || len(okAdd.Tasks) != 1 {
		t.Fatalf("ask no-conflict: %+v %v", okAdd, ferr)
	}
	waitCompleted(t, e, okAdd.Tasks[0].ID)

	// duplicate within one batch -> E04_ASK duplicate_in_batch, nothing created.
	before = taskTotal(e)
	_, ferr = add([]string{srv.URL + "/x1.bin", srv.URL + "/x2.bin"}, map[string]any{"fileName": "batchnew.bin"})
	if errCode(ferr) != ErrConflict || ferr == nil || !strings.Contains(ferr.Detail, "E04_ASK") ||
		!strings.Contains(ferr.Detail, "reason=duplicate_in_batch") {
		t.Fatalf("batch duplicate ask: got %v", ferr)
	}
	if taskTotal(e) != before {
		t.Fatalf("batch duplicate ask created tasks")
	}
	if _, err := os.Stat(filepath.Join(work, "batchnew.bin")); !os.IsNotExist(err) {
		t.Fatalf("batch duplicate ask created a file: %v", err)
	}

	// path in use by an existing task -> E04_ASK in_use_by_task.
	pausedAdd, ferr := add([]string{srv.URL + "/busy.bin"}, map[string]any{
		"fileName": "busy.bin", "conflict": "rename", "startPaused": true,
	})
	if ferr != nil || len(pausedAdd.Tasks) != 1 {
		t.Fatalf("add busy: %+v %v", pausedAdd, ferr)
	}
	_, ferr = add([]string{srv.URL + "/busy2.bin"}, map[string]any{"fileName": "busy.bin"})
	if errCode(ferr) != ErrConflict || ferr == nil || !strings.Contains(ferr.Detail, "reason=in_use_by_task") {
		t.Fatalf("in-use ask: got %v", ferr)
	}

	// multi-URL: a later conflict aborts the whole add (no earlier task/file).
	before = taskTotal(e)
	_, ferr = add([]string{srv.URL + "/uniq.bin", srv.URL + "/dup.bin"}, map[string]any{"conflict": "ask"})
	if errCode(ferr) != ErrConflict || ferr == nil || !strings.Contains(ferr.Detail, "E04_ASK") {
		t.Fatalf("multi-url ask: got %v", ferr)
	}
	if taskTotal(e) != before {
		t.Fatalf("multi-url ask created partial tasks")
	}
	if _, err := os.Stat(filepath.Join(work, "uniq.bin")); !os.IsNotExist(err) {
		t.Fatalf("multi-url ask created the first destination: %v", err)
	}
	// batch.bin existing is untouched by the rejected add.
	if readFile(batchPath) != "old-batch" {
		t.Fatalf("existing batch file modified")
	}

	// Re-submit flow: ask -> E_CONFLICT -> explicit rename / overwrite / skip.
	_, ferr = add([]string{srv.URL + "/dup.bin"}, map[string]any{"fileName": "dup.bin"})
	if errCode(ferr) != ErrConflict || ferr == nil || !strings.Contains(ferr.Detail, "E04_ASK") {
		t.Fatalf("re-submit ask: %v", ferr)
	}
	renAdd, ferr := add([]string{srv.URL + "/dup.bin"}, map[string]any{"fileName": "dup.bin", "conflict": "rename"})
	if ferr != nil || len(renAdd.Tasks) != 1 {
		t.Fatalf("re-submit rename: %+v %v", renAdd, ferr)
	}
	renFinal := waitCompleted(t, e, renAdd.Tasks[0].ID)
	if renFinal.RelPath != "dup (1).bin" || readFile(dupPath) != "old-dup" {
		t.Fatalf("rename re-submit: relPath=%q original=%q", renFinal.RelPath, readFile(dupPath))
	}
	if got := readFile(filepath.Join(work, "dup (1).bin")); got != string(payload) {
		t.Fatalf("renamed content mismatch: len=%d", len(got))
	}

	_, ferr = add([]string{srv.URL + "/ovr.bin"}, map[string]any{"fileName": "ovr.bin"})
	if errCode(ferr) != ErrConflict || ferr == nil || !strings.Contains(ferr.Detail, "E04_ASK") {
		t.Fatalf("overwrite ask: %v", ferr)
	}
	ovrAdd, ferr := add([]string{srv.URL + "/ovr.bin"}, map[string]any{"fileName": "ovr.bin", "conflict": "overwrite"})
	if ferr != nil || len(ovrAdd.Tasks) != 1 {
		t.Fatalf("overwrite re-submit: %+v %v", ovrAdd, ferr)
	}
	ovrFinal := waitCompleted(t, e, ovrAdd.Tasks[0].ID)
	if ovrFinal.RelPath != "ovr.bin" || readFile(ovrPath) != string(payload) {
		t.Fatalf("overwrite content: relPath=%q len=%d", ovrFinal.RelPath, len(readFile(ovrPath)))
	}

	skipBefore := taskTotal(e)
	for _, id := range []string{renFinal.ID, ovrFinal.ID} {
		_ = id
	}
	_, ferr = add([]string{srv.URL + "/dup.bin"}, map[string]any{"fileName": "dup.bin", "conflict": "skip"})
	if errCode(ferr) != ErrConflict || ferr == nil || strings.Contains(ferr.Detail, "E04_ASK") {
		t.Fatalf("skip re-submit: got %v want plain E_CONFLICT", ferr)
	}
	if taskTotal(e) != skipBefore || readFile(dupPath) != "old-dup" {
		t.Fatalf("skip re-submit changed tasks or files")
	}
	sg, ferr := callResult[SettingsResult](t, e, "settings.get", nil)
	if ferr != nil || sg.Values.Conflict != "ask" {
		t.Fatalf("settings default conflict changed: %+v %v", sg, ferr)
	}

	// Host targets: settings-level and task-level ask -> E_UNSUPPORTED with
	// zero open_write calls; explicit rename still opens the entry.
	fh := newFakeHost(t.TempDir())
	e.SetHostOps(fh)
	hostBefore := taskTotal(e)
	_, ferr = add([]string{srv.URL + "/h.bin"}, map[string]any{
		"targetRef": MediaStoreDownloadsRef, "fileName": "h.bin", "startPaused": true,
	})
	if errCode(ferr) != ErrUnsupported {
		t.Fatalf("settings ask on host: got %v want E_UNSUPPORTED", ferr)
	}
	patchConflict(3, "rename")
	_, ferr = add([]string{srv.URL + "/h.bin"}, map[string]any{
		"targetRef": MediaStoreDownloadsRef, "fileName": "h.bin", "conflict": "ask", "startPaused": true,
	})
	if errCode(ferr) != ErrUnsupported {
		t.Fatalf("task ask on host: got %v want E_UNSUPPORTED", ferr)
	}
	if len(fh.openCalls()) != 0 || taskTotal(e) != hostBefore {
		t.Fatalf("host ask must not call open_write or create a task")
	}
	hAdd, ferr := add([]string{srv.URL + "/h.bin"}, map[string]any{
		"targetRef": MediaStoreDownloadsRef, "fileName": "h.bin", "conflict": "rename", "startPaused": true,
	})
	if ferr != nil || len(hAdd.Tasks) != 1 {
		t.Fatalf("host rename add: %+v %v", hAdd, ferr)
	}
	if opens := fh.openCalls(); len(opens) != 1 || opens[0].relPath != "h.bin" {
		t.Fatalf("host rename open_write: %+v", opens)
	}
}
