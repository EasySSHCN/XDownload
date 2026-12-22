package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xdownload/xdownload/internal/enginefacade"
)

// syncBuffer is a goroutine-safe stdout sink for the lineWriter tests.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type outEvent struct {
	V    int             `json:"v"`
	Seq  uint64          `json:"seq"`
	Ts   int64           `json:"ts"`
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

type outResponse struct {
	V      int                 `json:"v"`
	OK     bool                `json:"ok"`
	Result json.RawMessage     `json:"result"`
	Error  *enginefacade.Error `json:"error"`
}

type outMsg struct {
	Type     string       `json:"type"`
	Event    *outEvent    `json:"event"`
	CallID   string       `json:"callId"`
	Response *outResponse `json:"response"`
	Message  string       `json:"message"`
}

func parseLines(s string) []outMsg {
	var out []outMsg
	for _, line := range strings.Split(strings.TrimSpace(s), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var m outMsg
		if err := json.Unmarshal([]byte(line), &m); err == nil {
			out = append(out, m)
		}
	}
	return out
}

// newSlowFixtureServer serves a deterministic file, honouring HEAD + single
// Range so the scheduler's probe/download path behaves like the real fixture.
func newSlowFixtureServer(t *testing.T, size int) *httptest.Server {
	t.Helper()
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i % 251)
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, end := 0, len(data)-1
		status := http.StatusOK
		if rng := r.Header.Get("Range"); strings.HasPrefix(rng, "bytes=") {
			spec := strings.TrimPrefix(rng, "bytes=")
			if i := strings.IndexByte(spec, '-'); i >= 0 {
				if s, err := strconv.Atoi(spec[:i]); err == nil && s >= 0 && s < len(data) {
					start = s
				}
				if spec[i+1:] != "" {
					if e, err := strconv.Atoi(spec[i+1:]); err == nil && e >= start && e < len(data) {
						end = e
					}
				}
				status = http.StatusPartialContent
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(data)))
			}
		}
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("ETag", `"xd-adapter-test"`)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.Itoa(end-start+1))
		w.WriteHeader(status)
		if r.Method == http.MethodHead {
			return
		}
		fl, _ := w.(http.Flusher)
		body := data[start : end+1]
		for off := 0; off < len(body); off += 1024 {
			hi := off + 1024
			if hi > len(body) {
				hi = len(body)
			}
			if _, err := w.Write(body[off:hi]); err != nil {
				return
			}
			if fl != nil {
				fl.Flush()
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func newTestAdapter(t *testing.T) (*adapter, *syncBuffer, string) {
	t.Helper()
	buf := &syncBuffer{}
	dir := t.TempDir()
	a, err := newAdapter(&lineWriter{w: buf}, enginefacade.Options{
		DataDir: dir,
		WorkDir: filepath.Join(dir, "work"),
		// BT-LOOPFIX-20261222：flag 默认改回 false 后，测试夹具必须显式
		// 回环（-bt-listen-loopback=true 等价），保住 0.0.0.0 改绑成果。
		BTLoopbackListen: true,
	})
	if err != nil {
		t.Fatalf("newAdapter: %v", err)
	}
	t.Cleanup(a.close)
	return a, buf, dir
}

func doCall(t *testing.T, a *adapter, id, method string, params any) responseEnvelope {
	t.Helper()
	var raw json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			t.Fatalf("marshal params: %v", err)
		}
		raw = b
	}
	return a.handleRequest(requestEnvelope{V: 1, ID: id, Method: method, Params: raw})
}

func waitEvent(t *testing.T, buf *syncBuffer, timeout time.Duration, what string, pred func(outEvent) bool) outEvent {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		for _, m := range parseLines(buf.String()) {
			if m.Type == "event" && m.Event != nil && pred(*m.Event) {
				return *m.Event
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s; events=%d", what, len(parseLines(buf.String())))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestAdapterPositiveChain(t *testing.T) {
	srv := newSlowFixtureServer(t, 65536)
	a, buf, _ := newTestAdapter(t)

	start := doCall(t, a, "s01-start", "engine.start", map[string]any{})
	if !start.OK || start.V != 1 {
		t.Fatalf("engine.start response = %+v", start)
	}
	var startRes struct {
		State string `json:"state"`
	}
	if err := json.Unmarshal(start.Result, &startRes); err != nil || startRes.State != "running" {
		t.Fatalf("engine.start result=%s err=%v", string(start.Result), err)
	}

	info := doCall(t, a, "s01b-info", "engine.info", map[string]any{})
	if !info.OK {
		t.Fatalf("engine.info failed: %+v", info.Error)
	}

	add := doCall(t, a, "s02-add", "task.add", map[string]any{
		"urls": []map[string]any{{"url": srv.URL + "/sample.bin", "kind": "http"}},
		"options": map[string]any{
			"relDir":   "XDownload",
			"conflict": "rename",
		},
	})
	if !add.OK {
		t.Fatalf("task.add failed: %+v", add.Error)
	}
	var addRes struct {
		Tasks []struct {
			ID    string `json:"id"`
			State string `json:"state"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(add.Result, &addRes); err != nil || len(addRes.Tasks) != 1 || addRes.Tasks[0].ID == "" {
		t.Fatalf("task.add result=%s err=%v", string(add.Result), err)
	}
	taskID := addRes.Tasks[0].ID

	// Real engine must surface connecting -> downloading -> completed events
	// plus the completed notification, all with a contiguous seq.
	waitEvent(t, buf, 10*time.Second, "task.upsert connecting", func(e outEvent) bool {
		return e.Type == "task.upsert" && taskEventMatches(e, taskID, "connecting")
	})
	waitEvent(t, buf, 10*time.Second, "task.upsert downloading", func(e outEvent) bool {
		return e.Type == "task.upsert" && taskEventMatches(e, taskID, "downloading")
	})
	waitEvent(t, buf, 15*time.Second, "task.upsert completed", func(e outEvent) bool {
		return e.Type == "task.upsert" && taskEventMatches(e, taskID, "completed")
	})
	waitEvent(t, buf, 5*time.Second, "task.notify completed", func(e outEvent) bool {
		if e.Type != "task.notify" {
			return false
		}
		var d struct {
			ID   string `json:"id"`
			Kind string `json:"kind"`
		}
		return json.Unmarshal(e.Data, &d) == nil && d.ID == taskID && d.Kind == "completed"
	})

	stop := doCall(t, a, "s11-stop", "engine.stop", map[string]any{"flush": true})
	if !stop.OK {
		t.Fatalf("engine.stop failed: %+v", stop.Error)
	}
	a.close()

	// seq must be strictly contiguous from 1 over all delivered events.
	seqs := make([]uint64, 0)
	for _, m := range parseLines(buf.String()) {
		if m.Type == "event" && m.Event != nil {
			seqs = append(seqs, m.Event.Seq)
		}
	}
	if len(seqs) < 6 {
		t.Fatalf("expected at least 6 events, got %d", len(seqs))
	}
	for i, seq := range seqs {
		if seq != uint64(i+1) {
			t.Fatalf("seq not contiguous: index %d has seq=%d (all=%v)", i, seq, seqs)
		}
	}
}

func taskEventMatches(e outEvent, taskID, state string) bool {
	var d struct {
		Task struct {
			ID    string `json:"id"`
			State string `json:"state"`
		} `json:"task"`
		Changed []string `json:"changed"`
	}
	if err := json.Unmarshal(e.Data, &d); err != nil {
		return false
	}
	if d.Task.ID != taskID || d.Task.State != state {
		return false
	}
	for _, f := range d.Changed {
		if f == "state" {
			return true
		}
	}
	return false
}

func TestAdapterNegativeErrors(t *testing.T) {
	a, buf, _ := newTestAdapter(t)

	start := doCall(t, a, "n01-start", "engine.start", map[string]any{})
	if !start.OK {
		t.Fatalf("engine.start failed: %+v", start.Error)
	}

	// Unsupported scheme is rejected by the facade as a contract Error object.
	ftp := doCall(t, a, "n02-add-ftp", "task.add", map[string]any{
		"urls": []map[string]any{{"url": "ftp://127.0.0.1/never.bin", "kind": "ftp"}},
	})
	if ftp.OK || ftp.Error == nil || ftp.Error.Code != enginefacade.ErrUnsupported {
		t.Fatalf("ftp task.add should fail E_UNSUPPORTED, got %+v", ftp)
	}

	// Unknown method maps to E_INVALID (not a crash / adapter error line).
	unknown := doCall(t, a, "n03-unknown", "task.bogus", map[string]any{})
	if unknown.OK || unknown.Error == nil || unknown.Error.Code != enginefacade.ErrInvalid {
		t.Fatalf("unknown method should fail E_INVALID, got %+v", unknown)
	}

	// task.get for a missing id maps to E_NOT_FOUND.
	missing := doCall(t, a, "n04-get-missing", "task.get", map[string]any{"id": "no-such-task"})
	if missing.OK || missing.Error == nil || missing.Error.Code != enginefacade.ErrNotFound {
		t.Fatalf("missing task should fail E_NOT_FOUND, got %+v", missing)
	}

	// Malformed stdin line and unknown message type yield protocol error lines.
	if done := a.handleLine([]byte("{not-json")); done {
		t.Fatalf("bad json line must not shut the adapter down")
	}
	if done := a.handleLine([]byte(`{"type":"mystery"}`)); done {
		t.Fatalf("unknown type must not shut the adapter down")
	}
	var sawBadJSON, sawUnknownType bool
	for _, m := range parseLines(buf.String()) {
		if m.Type != "error" {
			continue
		}
		if strings.Contains(m.Message, "bad json") {
			sawBadJSON = true
		}
		if strings.Contains(m.Message, "unknown message type") {
			sawUnknownType = true
		}
	}
	if !sawBadJSON || !sawUnknownType {
		t.Fatalf("missing protocol error lines: badJSON=%v unknownType=%v", sawBadJSON, sawUnknownType)
	}
}
