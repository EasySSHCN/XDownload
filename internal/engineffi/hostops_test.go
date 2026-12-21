package engineffi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/xdownload/xdownload/internal/enginefacade"
)

type ffiFakeHost struct {
	mu      sync.Mutex
	dir     string
	paths   map[string]string
	closes  []string
	deletes []string
}

// ffiFixtureOpenFiles pins every *os.File whose raw fd is handed to the
// engine. The engine wraps the handle with os.NewFile and closes it; letting
// the original *os.File be finalized would close the same handle value again
// after Windows has reused it for a later file/socket/test listener.
var ffiFixtureOpenFiles struct {
	mu    sync.Mutex
	files []*os.File
}

func keepFFIFixtureFile(f *os.File) {
	ffiFixtureOpenFiles.mu.Lock()
	ffiFixtureOpenFiles.files = append(ffiFixtureOpenFiles.files, f)
	ffiFixtureOpenFiles.mu.Unlock()
}

func (f *ffiFakeHost) OpenWrite(targetRef, relPath string, sizeHint int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	local := filepath.Join(f.dir, filepath.Base(relPath))
	file, err := os.OpenFile(local, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o644)
	if err != nil {
		return -1, err
	}
	f.paths[relPath] = local
	keepFFIFixtureFile(file)
	return int(file.Fd()), nil
}

func (f *ffiFakeHost) CloseFile(targetRef, relPath string, fd int, commit bool, finalSize int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closes = append(f.closes, relPath)
	return nil
}

func (f *ffiFakeHost) DeleteEntry(targetRef, relPath string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletes = append(f.deletes, relPath)
	return nil
}

func (f *ffiFakeHost) ResolveSecret(ref, key string) (string, error) {
	return "", enginefacade.NewError(enginefacade.ErrNotFound, "secret not found")
}

func (f *ffiFakeHost) closeCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.closes)
}

func TestSetHostOpsThroughFFI(t *testing.T) {
	h := newHandle(t)
	fh := &ffiFakeHost{dir: t.TempDir(), paths: map[string]string{}}

	if rc := SetHostOps(0, fh); rc != -1 {
		t.Fatalf("SetHostOps(0)=%d want -1", rc)
	}
	if rc := SetHostOps(999999999, fh); rc != -1 {
		t.Fatalf("SetHostOps(unknown)=%d want -1", rc)
	}
	if rc := SetHostOps(h, fh); rc != 0 {
		t.Fatalf("SetHostOps(h)=%d want 0", rc)
	}

	payload := bytes.Repeat([]byte("ffi-host-ops-"), 256)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "ffi.bin", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	defer srv.Close()

	callOK(t, h, "engine.start", "{}")
	added := callOK(t, h, "task.add", `{"urls":[{"url":"`+srv.URL+`/ffi.bin"}],"options":{"targetRef":"mediastore:downloads","fileName":"ffi.bin"}}`)
	var addRes enginefacade.TaskAddResult
	if err := json.Unmarshal(added.Result, &addRes); err != nil || len(addRes.Tasks) != 1 {
		t.Fatalf("task.add result: %v %s", err, string(added.Result))
	}
	id := addRes.Tasks[0].ID
	deadline := time.Now().Add(20 * time.Second)
	for {
		got := callOK(t, h, "task.get", `{"id":"`+id+`"}`)
		var s enginefacade.TaskSummary
		if err := json.Unmarshal(got.Result, &s); err != nil {
			t.Fatalf("task.get result: %v", err)
		}
		if s.State == enginefacade.TaskCompleted {
			if s.TargetRef != "mediastore:downloads" || s.RelPath != "ffi.bin" {
				t.Fatalf("host task summary: %+v", s)
			}
			break
		}
		if s.State == enginefacade.TaskFailed {
			t.Fatalf("task failed: %+v", s.Error)
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for completion, last=%+v", s)
		}
		time.Sleep(50 * time.Millisecond)
	}
	cdl := time.Now().Add(5 * time.Second)
	for fh.closeCount() == 0 {
		if time.Now().After(cdl) {
			t.Fatalf("timeout waiting for close_file")
		}
		time.Sleep(20 * time.Millisecond)
	}
	got, err := os.ReadFile(fh.paths["ffi.bin"])
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("host fd content mismatch: err=%v len=%d want=%d", err, len(got), len(payload))
	}

	// Run through remove + deleteFiles so delete_entry is exercised too.
	callOK(t, h, "task.action", `{"ids":["`+id+`"],"action":"remove","deleteFiles":true}`)
	fh.mu.Lock()
	deletes := append([]string(nil), fh.deletes...)
	fh.mu.Unlock()
	if len(deletes) != 1 || deletes[0] != "ffi.bin" {
		t.Fatalf("delete_entry calls: %v", deletes)
	}

	Destroy(h)
	if rc := SetHostOps(h, fh); rc != -1 {
		t.Fatalf("SetHostOps after destroy=%d want -1", rc)
	}
}
