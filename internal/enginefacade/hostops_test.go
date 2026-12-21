package enginefacade

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// --- fake host -----------------------------------------------------------

type fakeOpenCall struct {
	targetRef string
	relPath   string
	sizeHint  int64
}

type fakeCloseCall struct {
	targetRef string
	relPath   string
	fd        int
	commit    bool
	finalSize int64
}

type fakeDeleteCall struct {
	targetRef string
	relPath   string
}

type fakeResolveCall struct {
	ref string
	key string
}

type fakeHost struct {
	mu     sync.Mutex
	dir    string
	seq    int
	paths  map[string]string // relPath -> local temp file backing the fd
	opened []fakeOpenCall
	closed []fakeCloseCall
	del    []fakeDeleteCall
	res    []fakeResolveCall

	secrets   map[string]map[string]string
	openErr   map[string]error
	closeErr  error
	deleteErr error
}

// fixtureOpenFiles pins every *os.File whose raw fd is handed to the engine
// through OpenWrite. The engine wraps the same OS handle with os.NewFile and
// closes it; when the windows poll fd closes it deregisters and calls
// CloseHandle. If the fixture's *os.File were later garbage collected, its
// finalizer would close the same handle value a second time. Windows reuses
// handle values, so that second close can kill a later test's file, socket or
// httptest listener ("The handle is invalid", connection refused, poll
// panics). Keeping the fixture objects reachable for the life of the test
// binary prevents the stale close; the engine's close remains the only one.
var fixtureOpenFiles struct {
	mu    sync.Mutex
	files []*os.File
}

func keepFixtureFile(f *os.File) {
	fixtureOpenFiles.mu.Lock()
	fixtureOpenFiles.files = append(fixtureOpenFiles.files, f)
	fixtureOpenFiles.mu.Unlock()
}

func newFakeHost(dir string) *fakeHost {
	return &fakeHost{
		dir:     dir,
		paths:   map[string]string{},
		secrets: map[string]map[string]string{},
		openErr: map[string]error{},
	}
}

func (f *fakeHost) OpenWrite(targetRef, relPath string, sizeHint int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opened = append(f.opened, fakeOpenCall{targetRef: targetRef, relPath: relPath, sizeHint: sizeHint})
	if err := f.openErr[relPath]; err != nil {
		return -1, err
	}
	if err := f.openErr["*"]; err != nil {
		return -1, err
	}
	f.seq++
	local := filepath.Join(f.dir, fmt.Sprintf("%d-%s", f.seq, strings.ReplaceAll(relPath, "/", "_")))
	if err := os.MkdirAll(filepath.Dir(local), 0o755); err != nil {
		return -1, err
	}
	file, err := os.OpenFile(local, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o644)
	if err != nil {
		return -1, err
	}
	fd := int(file.Fd())
	f.paths[relPath] = local
	keepFixtureFile(file)
	return fd, nil
}

func (f *fakeHost) CloseFile(targetRef, relPath string, fd int, commit bool, finalSize int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = append(f.closed, fakeCloseCall{targetRef: targetRef, relPath: relPath, fd: fd, commit: commit, finalSize: finalSize})
	return f.closeErr
}

func (f *fakeHost) DeleteEntry(targetRef, relPath string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.del = append(f.del, fakeDeleteCall{targetRef: targetRef, relPath: relPath})
	if f.deleteErr != nil {
		return f.deleteErr
	}
	if p, ok := f.paths[relPath]; ok {
		_ = os.Remove(p)
	}
	return nil
}

func (f *fakeHost) ResolveSecret(ref, key string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.res = append(f.res, fakeResolveCall{ref: ref, key: key})
	m, ok := f.secrets[ref]
	if !ok {
		return "", NewError(ErrNotFound, "secret not found")
	}
	v, ok := m[key]
	if !ok {
		return "", NewError(ErrNotFound, "secret key not found")
	}
	return v, nil
}

func (f *fakeHost) openCalls() []fakeOpenCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeOpenCall(nil), f.opened...)
}

func (f *fakeHost) closeCalls() []fakeCloseCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeCloseCall(nil), f.closed...)
}

func (f *fakeHost) deleteCalls() []fakeDeleteCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeDeleteCall(nil), f.del...)
}

func (f *fakeHost) resolveCalls() []fakeResolveCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeResolveCall(nil), f.res...)
}

func (f *fakeHost) hostedContent(relPath string) ([]byte, error) {
	f.mu.Lock()
	p := f.paths[relPath]
	f.mu.Unlock()
	return os.ReadFile(p)
}

func waitFor(t *testing.T, timeout time.Duration, what string, pred func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if pred() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func waitTaskState(t *testing.T, e *Engine, id string, want ...string) TaskSummary {
	t.Helper()
	var last TaskSummary
	deadline := time.Now().Add(20 * time.Second)
	for {
		s, ferr := callResult[TaskSummary](t, e, "task.get", map[string]any{"id": id})
		if ferr != nil {
			t.Fatalf("task.get: %v", ferr)
		}
		last = s
		for _, w := range want {
			if s.State == w {
				return s
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for state %v; last=%+v", want, last)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func servePayload(payload []byte) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "file.bin", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
}

// --- tests ---------------------------------------------------------------

func TestHostTargetDownloadPublishesToFdAndDeleteCallback(t *testing.T) {
	payload := bytes.Repeat([]byte("xdownload-host-fd-"), 1024) // ~19 KiB
	srv := servePayload(payload)
	defer srv.Close()

	e, _ := newTestEngine(t)
	fh := newFakeHost(t.TempDir())
	e.SetHostOps(fh)
	if caps := e.Info().Caps; !containsCap(caps, "storage:host") {
		t.Fatalf("caps missing storage:host with host ops: %v", caps)
	}
	mustStart(t, e)

	added, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls": []map[string]any{{"url": srv.URL + "/file.bin"}},
		"options": map[string]any{
			"targetRef": "mediastore:downloads",
			"relDir":    "dl/sub",
			"fileName":  "file.bin",
		},
	})
	if ferr != nil || len(added.Tasks) != 1 {
		t.Fatalf("task.add host target: %+v %v", added, ferr)
	}
	id := added.Tasks[0].ID

	opens := fh.openCalls()
	if len(opens) != 1 || opens[0].targetRef != "mediastore:downloads" || opens[0].relPath != "dl/sub/file.bin" || opens[0].sizeHint != 0 {
		t.Fatalf("open_write calls: %+v", opens)
	}

	summary := waitCompleted(t, e, id)
	if summary.TargetRef != "mediastore:downloads" || summary.RelPath != "dl/sub/file.bin" {
		t.Fatalf("summary targetRef/relPath: %+v", summary)
	}
	waitFor(t, 5*time.Second, "close_file callback", func() bool { return len(fh.closeCalls()) >= 1 })
	closes := fh.closeCalls()
	if len(closes) != 1 || !closes[0].commit || closes[0].finalSize != int64(len(payload)) {
		t.Fatalf("close_file calls: %+v", closes)
	}
	if closes[0].targetRef != "mediastore:downloads" || closes[0].relPath != "dl/sub/file.bin" || closes[0].fd <= 0 {
		t.Fatalf("close_file identity: %+v", closes[0])
	}
	got, err := fh.hostedContent("dl/sub/file.bin")
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("host fd content mismatch: err=%v len=%d want=%d", err, len(got), len(payload))
	}
	if _, _, committed, finalSize, closeErr, ok := e.HostTaskInfo(id); !ok || !committed || finalSize != int64(len(payload)) || closeErr != nil {
		t.Fatalf("HostTaskInfo: ok=%v committed=%v finalSize=%d closeErr=%v", ok, committed, finalSize, closeErr)
	}

	// deleteFiles=true with host ops -> delete_entry(targetRef, relPath).
	act, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{
		"ids": []string{id}, "action": "remove", "deleteFiles": true,
	})
	if ferr != nil || len(act.Results) != 1 || !act.Results[0].OK {
		t.Fatalf("remove deleteFiles: %+v %v", act, ferr)
	}
	dels := fh.deleteCalls()
	if len(dels) != 1 || dels[0].targetRef != "mediastore:downloads" || dels[0].relPath != "dl/sub/file.bin" {
		t.Fatalf("delete_entry calls: %+v", dels)
	}
	if len(fh.closeCalls()) != 1 {
		t.Fatalf("close_file must not be called again on remove: %+v", fh.closeCalls())
	}
}

func TestHostTargetFailureAbortsFd(t *testing.T) {
	e, _ := newTestEngine(t)
	fh := newFakeHost(t.TempDir())
	e.SetHostOps(fh)
	mustStart(t, e)

	added, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls": []map[string]any{{"url": "http://127.0.0.1:1/missing.bin"}},
		"options": map[string]any{
			"targetRef": "saf:tree-1",
			"fileName":  "missing.bin",
		},
	})
	if ferr != nil {
		t.Fatalf("task.add: %v", ferr)
	}
	id := added.Tasks[0].ID
	waitTaskState(t, e, id, TaskFailed)
	waitFor(t, 5*time.Second, "abort close_file callback", func() bool { return len(fh.closeCalls()) >= 1 })
	closes := fh.closeCalls()
	if len(closes) != 1 || closes[0].commit || closes[0].relPath != "missing.bin" || closes[0].targetRef != "saf:tree-1" {
		t.Fatalf("abort close_file calls: %+v", closes)
	}
}

func TestHostSecretResolveHeadersAndProxy(t *testing.T) {
	payload := bytes.Repeat([]byte("secret-header-body"), 512)
	var gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get("X-Secret-Test")
		http.ServeContent(w, r, "h.bin", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	defer srv.Close()

	e, dir := newTestEngine(t)
	fh := newFakeHost(t.TempDir())
	fh.secrets["hdr-1"] = map[string]string{"headers": `{"X-Secret-Test":"s3cr3t-token"}`}
	e.SetHostOps(fh)
	mustStart(t, e)

	added, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/h.bin"}},
		"options": map[string]any{"headersRef": "hdr-1", "fileName": "h.bin"},
	})
	if ferr != nil {
		t.Fatalf("task.add headersRef: %v", ferr)
	}
	waitCompleted(t, e, added.Tasks[0].ID)
	if gotHeader != "s3cr3t-token" {
		t.Fatalf("origin did not receive injected header, got %q", gotHeader)
	}
	rc := fh.resolveCalls()
	if len(rc) != 1 || rc[0].ref != "hdr-1" || rc[0].key != "headers" {
		t.Fatalf("resolve_secret calls: %+v", rc)
	}
	// The facade's own settings file must not carry the resolved secret.
	if b, err := os.ReadFile(filepath.Join(dir, "db", "settings.json")); err == nil && bytes.Contains(b, []byte("s3cr3t-token")) {
		t.Fatalf("settings.json must not contain the resolved secret")
	}

	// invalid headers JSON -> E_INVALID
	fh.secrets["hdr-bad"] = map[string]string{"headers": "not-json"}
	if _, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/h.bin"}},
		"options": map[string]any{"headersRef": "hdr-bad"},
	}); errCode(ferr) != ErrInvalid {
		t.Fatalf("headersRef invalid JSON: got %v want E_INVALID", ferr)
	}
	// missing secret -> E_NOT_FOUND
	if _, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/h.bin"}},
		"options": map[string]any{"headersRef": "missing-ref"},
	}); errCode(ferr) != ErrNotFound {
		t.Fatalf("headersRef missing: got %v want E_NOT_FOUND", ferr)
	}
	// invalid proxy URL -> E_INVALID
	fh.secrets["proxy-bad"] = map[string]string{"proxy": "not a proxy url"}
	if _, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/h.bin"}},
		"options": map[string]any{"proxyRef": "proxy-bad"},
	}); errCode(ferr) != ErrInvalid {
		t.Fatalf("proxyRef invalid: got %v want E_INVALID", ferr)
	}

	// proxy injection: origin host is unresolvable, the local proxy serves the payload.
	proxySrv := servePayload(payload)
	defer proxySrv.Close()
	fh.secrets["proxy-1"] = map[string]string{"proxy": proxySrv.URL}
	added2, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": "http://origin.invalid/proxied.bin"}},
		"options": map[string]any{"proxyRef": "proxy-1", "fileName": "proxied.bin"},
	})
	if ferr != nil {
		t.Fatalf("task.add proxyRef: %v", ferr)
	}
	s2 := waitCompleted(t, e, added2.Tasks[0].ID)
	if s2.CompletedBytes != int64(len(payload)) {
		t.Fatalf("proxied task bytes=%d want %d", s2.CompletedBytes, len(payload))
	}
	sawProxy := false
	for _, c := range fh.resolveCalls() {
		if c.ref == "proxy-1" && c.key == "proxy" {
			sawProxy = true
		}
	}
	if !sawProxy {
		t.Fatalf("resolve_secret(proxy) not called: %+v", fh.resolveCalls())
	}
}

func TestHostMissingOpsErrorsAndDeletePrivate(t *testing.T) {
	e, _ := newTestEngine(t)
	if containsCap(e.Info().Caps, "storage:host") {
		t.Fatalf("caps must not advertise storage:host without host ops")
	}
	mustStart(t, e)
	// Without host ops the new entry points keep returning E_UNSUPPORTED.
	if _, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": "http://127.0.0.1:9/a.bin"}},
		"options": map[string]any{"targetRef": "mediastore:downloads"},
	}); errCode(ferr) != ErrUnsupported {
		t.Fatalf("targetRef without host ops: got %v want E_UNSUPPORTED", ferr)
	}
	if _, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": "http://127.0.0.1:9/a.bin"}},
		"options": map[string]any{"headersRef": "hdr-1"},
	}); errCode(ferr) != ErrUnsupported {
		t.Fatalf("headersRef without host ops: got %v want E_UNSUPPORTED", ferr)
	}
	if _, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": "http://127.0.0.1:9/a.bin"}},
		"options": map[string]any{"proxyRef": "proxy-1"},
	}); errCode(ferr) != ErrUnsupported {
		t.Fatalf("proxyRef without host ops: got %v want E_UNSUPPORTED", ferr)
	}

	// open_write error with code prefix maps to that contract error.
	fh := newFakeHost(t.TempDir())
	fh.openErr["blocked.bin"] = NewError(ErrStoragePermission, "denied")
	fh.openErr["io.bin"] = fmt.Errorf("plain host failure")
	e.SetHostOps(fh)
	if _, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": "http://127.0.0.1:9/blocked.bin"}},
		"options": map[string]any{"targetRef": "mediastore:downloads", "fileName": "blocked.bin"},
	}); errCode(ferr) != ErrStoragePermission {
		t.Fatalf("open_write coded error: got %v want E_STORAGE_PERMISSION", ferr)
	}
	if _, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": "http://127.0.0.1:9/io.bin"}},
		"options": map[string]any{"targetRef": "mediastore:downloads", "fileName": "io.bin"},
	}); errCode(ferr) != ErrInternal {
		t.Fatalf("open_write plain error: got %v want E_INTERNAL", ferr)
	}

	// deleteFiles on a private task with host ops present goes through delete_entry.
	added, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": "http://127.0.0.1:9/priv.bin"}},
		"options": map[string]any{"startPaused": true, "fileName": "priv.bin"},
	})
	if ferr != nil {
		t.Fatalf("add paused private: %v", ferr)
	}
	id := added.Tasks[0].ID
	act, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{
		"ids": []string{id}, "action": "remove", "deleteFiles": true,
	})
	if ferr != nil || !act.Results[0].OK {
		t.Fatalf("remove private deleteFiles: %+v %v", act, ferr)
	}
	dels := fh.deleteCalls()
	if len(dels) != 1 || dels[0].targetRef != PrivateStorageRef || dels[0].relPath != "priv.bin" {
		t.Fatalf("delete_entry private calls: %+v", dels)
	}
	if _, ferr := callResult[TaskSummary](t, e, "task.get", map[string]any{"id": id}); errCode(ferr) != ErrNotFound {
		t.Fatalf("task should be removed: %v", ferr)
	}
}
