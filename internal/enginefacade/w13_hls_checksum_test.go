package enginefacade

import (
	"bytes"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// W-13 increment 1: HLS lifecycle through enginefacade (explicit kind=hls and
// .m3u8 suffix) and expected-checksum verification (ChecksumSpec, frozen v1).
// Both use only fields already present in contract schema v1; no schema,
// generator or error-enum change.

// w13HLSSource is a deterministic local VOD playlist server. Any path other
// than /seg/<i>.ts serves the playlist, so callers can pick /playlist (no
// extension) or /name.m3u8. Paths with a /missing prefix answer 404 and /bad
// answers non-playlist garbage.
type w13HLSSource struct {
	srv          *httptest.Server
	raw          []byte
	playlist     string
	playlistHits atomic.Int64
	segHits      []atomic.Int64
	gateIdx      int
	reached      chan struct{}
	release      chan struct{}
	releaseOnce  sync.Once
}

func newW13HLSServer(t *testing.T, segs, baseSize, gateIdx int) *w13HLSSource {
	t.Helper()
	src := &w13HLSSource{
		gateIdx: gateIdx,
		reached: make(chan struct{}, 1),
		release: make(chan struct{}),
	}
	var pl strings.Builder
	pl.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:0\n")
	chunks := make([][]byte, segs)
	for i := 0; i < segs; i++ {
		size := baseSize + i*97
		b := make([]byte, size)
		for j := range b {
			b[j] = byte((i*31 + j*7 + 11) % 251)
		}
		copy(b, fmt.Sprintf("SEG-%02d|", i))
		chunks[i] = b
		src.raw = append(src.raw, b...)
		fmt.Fprintf(&pl, "#EXTINF:1.000,\n/seg/%d.ts\n", i)
	}
	pl.WriteString("#EXT-X-ENDLIST\n")
	src.playlist = pl.String()
	src.segHits = make([]atomic.Int64, segs)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/seg/"):
			idxStr := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/seg/"), ".ts")
			idx, err := strconv.Atoi(idxStr)
			if err != nil || idx < 0 || idx >= len(chunks) {
				http.NotFound(w, r)
				return
			}
			if idx == src.gateIdx {
				select {
				case src.reached <- struct{}{}:
				default:
				}
				<-src.release
			}
			src.segHits[idx].Add(1)
			w.Header().Set("Content-Type", "video/mp2t")
			_, _ = w.Write(chunks[idx])
		case strings.HasPrefix(r.URL.Path, "/missing"):
			http.NotFound(w, r)
		case strings.HasPrefix(r.URL.Path, "/bad"):
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("this is not a playlist\n"))
		default:
			src.playlistHits.Add(1)
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = w.Write([]byte(src.playlist))
		}
	}))
	src.srv = srv
	t.Cleanup(func() {
		src.openGate()
		srv.Close()
	})
	return src
}

func (s *w13HLSSource) openGate() {
	s.releaseOnce.Do(func() { close(s.release) })
}

// waitTerminal polls task.get until the task reaches completed or failed.
func waitTerminal(t *testing.T, e *Engine, id string, timeout time.Duration) TaskSummary {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		s, ferr := callResult[TaskSummary](t, e, "task.get", map[string]any{"id": id})
		if ferr != nil {
			t.Fatalf("task.get(%s): %v", id, ferr)
		}
		if s.State == TaskCompleted || s.State == TaskFailed {
			return s
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting terminal for %s; last state=%s", id, s.State)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func waitW13State(t *testing.T, e *Engine, id, want string, timeout time.Duration) TaskSummary {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last TaskSummary
	for {
		s, ferr := callResult[TaskSummary](t, e, "task.get", map[string]any{"id": id})
		if ferr != nil {
			t.Fatalf("task.get(%s): %v", id, ferr)
		}
		last = s
		if s.State == want {
			return s
		}
		if s.State == TaskFailed && want != TaskFailed {
			t.Fatalf("task %s failed while waiting for %s: %+v", id, want, s.Error)
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting state %s for %s; last=%s", want, id, last.State)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func addTaskOK(t *testing.T, e *Engine, url, kind string, options map[string]any) TaskAddItem {
	t.Helper()
	entry := map[string]any{"url": url}
	if kind != "" {
		entry["kind"] = kind
	}
	params := map[string]any{"urls": []any{entry}}
	if options != nil {
		params["options"] = options
	}
	res, ferr := callResult[TaskAddResult](t, e, "task.add", params)
	if ferr != nil {
		t.Fatalf("task.add(%s kind=%q): %v", url, kind, ferr)
	}
	if len(res.Tasks) != 1 || res.Tasks[0].ID == "" {
		t.Fatalf("task.add returned unexpected tasks: %+v", res.Tasks)
	}
	return res.Tasks[0]
}

func TestW13HLSExplicitKindEndToEnd(t *testing.T) {
	src := newW13HLSServer(t, 12, 1500, -1)
	e, dir := newTestEngine(t)
	mustStart(t, e)
	if !containsCap(e.Info().Caps, "hls") {
		t.Fatalf("engine.info caps missing hls: %v", e.Info().Caps)
	}
	col := newCollector(t, e)

	// No .m3u8 suffix: only the explicit kind=hls identifies the playlist.
	item := addTaskOK(t, e, src.srv.URL+"/playlist?token=abc", KindHLS, nil)
	sum := waitTerminal(t, e, item.ID, 30*time.Second)
	if sum.State != TaskCompleted {
		t.Fatalf("HLS task state=%s error=%+v", sum.State, sum.Error)
	}
	if sum.Kind != KindHLS {
		t.Fatalf("summary kind=%q want hls", sum.Kind)
	}
	if sum.Name != "playlist.ts" {
		t.Fatalf("summary name=%q want playlist.ts (OutputName for /playlist)", sum.Name)
	}
	if sum.TotalBytes == nil || *sum.TotalBytes != int64(len(src.raw)) {
		t.Fatalf("totalBytes=%v want %d", sum.TotalBytes, len(src.raw))
	}
	if sum.CompletedBytes != int64(len(src.raw)) {
		t.Fatalf("completedBytes=%d want %d", sum.CompletedBytes, len(src.raw))
	}
	got, err := os.ReadFile(filepath.Join(dir, "work", "playlist.ts"))
	if err != nil {
		t.Fatalf("read merged output: %v", err)
	}
	if !bytes.Equal(got, src.raw) {
		t.Fatalf("merged HLS output mismatch: got %d bytes want %d", len(got), len(src.raw))
	}
	for i := 0; i < 12; i++ {
		if src.segHits[i].Load() < 1 {
			t.Fatalf("segment %d was never requested", i)
		}
	}
	if src.playlistHits.Load() < 1 {
		t.Fatalf("playlist was never requested")
	}

	// Event flow: task.upsert carries kind=hls, task.notify completed fires.
	upsert := col.waitFor(t, 10*time.Second, func(ev eventRec) bool {
		if ev.Type != "task.upsert" {
			return false
		}
		var d struct {
			Task TaskSummary `json:"task"`
		}
		return json.Unmarshal(ev.Data, &d) == nil && d.Task.ID == item.ID && d.Task.Kind == KindHLS
	})
	if upsert.Type != "task.upsert" {
		t.Fatalf("unexpected event %+v", upsert)
	}
	col.waitFor(t, 10*time.Second, func(ev eventRec) bool {
		if ev.Type != "task.notify" {
			return false
		}
		var d struct {
			ID   string `json:"id"`
			Kind string `json:"kind"`
		}
		return json.Unmarshal(ev.Data, &d) == nil && d.ID == item.ID && d.Kind == "completed"
	})
}

func TestW13HLSM3U8SuffixAutoKind(t *testing.T) {
	src := newW13HLSServer(t, 10, 1024, -1)
	e, dir := newTestEngine(t)
	mustStart(t, e)

	// No kind supplied: the .m3u8 suffix still routes to the HLS lifecycle.
	item := addTaskOK(t, e, src.srv.URL+"/vod.m3u8", "", nil)
	sum := waitTerminal(t, e, item.ID, 30*time.Second)
	if sum.State != TaskCompleted {
		t.Fatalf("HLS suffix task state=%s error=%+v", sum.State, sum.Error)
	}
	if sum.Kind != KindHLS || sum.Name != "vod.ts" {
		t.Fatalf("summary kind=%q name=%q want hls/vod.ts", sum.Kind, sum.Name)
	}
	got, err := os.ReadFile(filepath.Join(dir, "work", "vod.ts"))
	if err != nil {
		t.Fatalf("read merged output: %v", err)
	}
	if !bytes.Equal(got, src.raw) {
		t.Fatalf("merged HLS output mismatch: got %d bytes want %d", len(got), len(src.raw))
	}
}

func TestW13HLSPauseResume(t *testing.T) {
	src := newW13HLSServer(t, 8, 4096, 4)
	e, dir := newTestEngine(t)
	mustStart(t, e)

	item := addTaskOK(t, e, src.srv.URL+"/pause.m3u8", KindHLS, map[string]any{"fileName": "pause.ts"})
	select {
	case <-src.reached:
	case <-time.After(20 * time.Second):
		t.Fatal("segment 4 was never requested")
	}
	pauseRes, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{
		"ids": []string{item.ID}, "action": "pause",
	})
	if ferr != nil || len(pauseRes.Results) != 1 || !pauseRes.Results[0].OK {
		t.Fatalf("pause: %+v %v", pauseRes, ferr)
	}
	waitW13State(t, e, item.ID, TaskPaused, 10*time.Second)
	src.openGate()

	resumeRes, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{
		"ids": []string{item.ID}, "action": "resume",
	})
	if ferr != nil || len(resumeRes.Results) != 1 || !resumeRes.Results[0].OK {
		t.Fatalf("resume: %+v %v", resumeRes, ferr)
	}
	sum := waitTerminal(t, e, item.ID, 30*time.Second)
	if sum.State != TaskCompleted {
		t.Fatalf("resumed HLS task state=%s error=%+v", sum.State, sum.Error)
	}
	got, err := os.ReadFile(filepath.Join(dir, "work", "pause.ts"))
	if err != nil {
		t.Fatalf("read merged output: %v", err)
	}
	if !bytes.Equal(got, src.raw) {
		t.Fatalf("resumed HLS output mismatch: got %d bytes want %d", len(got), len(src.raw))
	}
}

func TestW13HLSRemoveDuringDownload(t *testing.T) {
	src := newW13HLSServer(t, 6, 4096, 2)
	e, dir := newTestEngine(t)
	mustStart(t, e)

	item := addTaskOK(t, e, src.srv.URL+"/remove.m3u8", KindHLS, map[string]any{"fileName": "remove.ts"})
	select {
	case <-src.reached:
	case <-time.After(20 * time.Second):
		t.Fatal("segment 2 was never requested")
	}
	rmRes, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{
		"ids": []string{item.ID}, "action": "remove",
	})
	if ferr != nil || len(rmRes.Results) != 1 || !rmRes.Results[0].OK {
		t.Fatalf("remove: %+v %v", rmRes, ferr)
	}
	src.openGate()
	if _, ferr := callResult[TaskSummary](t, e, "task.get", map[string]any{"id": item.ID}); errCode(ferr) != ErrNotFound {
		t.Fatalf("removed task still visible: %v", ferr)
	}
	// HLS temp part directory is cleaned by the scheduler on remove.
	parts := filepath.Join(dir, "work", "remove.ts.hlsparts")
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(parts); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("HLS temp directory %s still present after remove", parts)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestW13HLSNegativePlaylists(t *testing.T) {
	src := newW13HLSServer(t, 3, 512, -1)
	e, _ := newTestEngine(t)
	mustStart(t, e)

	// 404 playlist -> failed with a diagnostic error.
	item := addTaskOK(t, e, src.srv.URL+"/missing.m3u8", KindHLS, nil)
	sum := waitTerminal(t, e, item.ID, 20*time.Second)
	if sum.State != TaskFailed || sum.Error == nil || strings.TrimSpace(sum.Error.Detail) == "" {
		t.Fatalf("404 playlist: state=%s error=%+v", sum.State, sum.Error)
	}
	// Garbage playlist body -> failed.
	item2 := addTaskOK(t, e, src.srv.URL+"/bad.m3u8", KindHLS, nil)
	sum2 := waitTerminal(t, e, item2.ID, 20*time.Second)
	if sum2.State != TaskFailed || sum2.Error == nil || strings.TrimSpace(sum2.Error.Detail) == "" {
		t.Fatalf("garbage playlist: state=%s error=%+v", sum2.State, sum2.Error)
	}
	// kind=hls with a non-http URL stays E_UNSUPPORTED.
	_, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
		"urls": []any{map[string]any{"url": "ftp://127.0.0.1/a.m3u8", "kind": KindHLS}},
	})
	if errCode(ferr) != ErrUnsupported {
		t.Fatalf("ftp + kind=hls: got %v want %s", ferr, ErrUnsupported)
	}
}

func digestHex(algo string, data []byte) string {
	switch algo {
	case "md5":
		s := md5.Sum(data)
		return hex.EncodeToString(s[:])
	case "sha1":
		s := sha1.Sum(data)
		return hex.EncodeToString(s[:])
	case "sha256":
		s := sha256.Sum256(data)
		return hex.EncodeToString(s[:])
	case "sha512":
		s := sha512.Sum512(data)
		return hex.EncodeToString(s[:])
	}
	panic("unknown algo " + algo)
}

func newW13FileServer(t *testing.T, payload []byte, hits *atomic.Int64) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits != nil {
			hits.Add(1)
		}
		// ServeContent handles HEAD and Range for the segmented HTTP lifecycle.
		http.ServeContent(w, r, "file.bin", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func w13Payload(size int, seed byte) []byte {
	b := make([]byte, size)
	for i := range b {
		b[i] = byte((i*13 + int(seed)) % 251)
	}
	return b
}

func TestW13ChecksumHTTPMatchAndMismatch(t *testing.T) {
	payload := w13Payload(200*1024, 7)
	srv := newW13FileServer(t, payload, nil)
	e, dir := newTestEngine(t)
	mustStart(t, e)

	// All four frozen checksum algorithms accept a matching digest; expected is
	// accepted case-insensitively and stored lowercase.
	for i, algo := range []string{"md5", "sha1", "sha256", "sha512"} {
		name := fmt.Sprintf("ck-%s.bin", algo)
		want := digestHex(algo, payload)
		item := addTaskOK(t, e, srv.URL+"/"+name, "", map[string]any{
			"fileName": name,
			"checksum": map[string]any{"algo": algo, "expected": strings.ToUpper(want)},
		})
		sum := waitTerminal(t, e, item.ID, 30*time.Second)
		if sum.State != TaskCompleted {
			t.Fatalf("%s checksum match: state=%s error=%+v (i=%d)", algo, sum.State, sum.Error, i)
		}
		got, err := os.ReadFile(filepath.Join(dir, "work", name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if !bytes.Equal(got, payload) {
			t.Fatalf("%s output mismatch", name)
		}
	}

	// Wrong expected digest (valid sha256 hex of different bytes) -> failed
	// terminal state with a detail naming algorithm/expected/actual.
	actual := digestHex("sha256", payload)
	wrong := digestHex("sha256", []byte("some other content"))
	bad := addTaskOK(t, e, srv.URL+"/bad.bin", "", map[string]any{
		"fileName": "ck-bad.bin",
		"checksum": map[string]any{"algo": "sha256", "expected": wrong},
	})
	badSum := waitTerminal(t, e, bad.ID, 30*time.Second)
	if badSum.State != TaskFailed || badSum.Error == nil {
		t.Fatalf("checksum mismatch: state=%s error=%+v", badSum.State, badSum.Error)
	}
	d := badSum.Error.Detail
	if !strings.Contains(d, "checksum mismatch (sha256)") || !strings.Contains(d, wrong) || !strings.Contains(d, actual) {
		t.Fatalf("checksum mismatch detail lacks expected/actual: %q", d)
	}
	// The downloaded bytes stay on disk for diagnosis; completion was not declared.
	if _, err := os.Stat(filepath.Join(dir, "work", "ck-bad.bin")); err != nil {
		t.Fatalf("mismatched file should stay on disk: %v", err)
	}
}

func TestW13ChecksumHLS(t *testing.T) {
	src := newW13HLSServer(t, 12, 1200, -1)
	e, dir := newTestEngine(t)
	mustStart(t, e)

	want := digestHex("sha256", src.raw)
	ok := addTaskOK(t, e, src.srv.URL+"/ck.m3u8", KindHLS, map[string]any{
		"fileName": "ck-ok.ts",
		"checksum": map[string]any{"algo": "sha256", "expected": want},
	})
	sum := waitTerminal(t, e, ok.ID, 30*time.Second)
	if sum.State != TaskCompleted {
		t.Fatalf("HLS checksum match: state=%s error=%+v", sum.State, sum.Error)
	}
	got, err := os.ReadFile(filepath.Join(dir, "work", "ck-ok.ts"))
	if err != nil || !bytes.Equal(got, src.raw) {
		t.Fatalf("HLS checksum output mismatch (err=%v got=%d want=%d)", err, len(got), len(src.raw))
	}

	wrong := digestHex("sha256", []byte("not the stream"))
	bad := addTaskOK(t, e, src.srv.URL+"/ck.m3u8", KindHLS, map[string]any{
		"fileName": "ck-bad.ts",
		"checksum": map[string]any{"algo": "sha256", "expected": wrong},
	})
	badSum := waitTerminal(t, e, bad.ID, 30*time.Second)
	if badSum.State != TaskFailed || badSum.Error == nil ||
		!strings.Contains(badSum.Error.Detail, "checksum mismatch (sha256)") ||
		!strings.Contains(badSum.Error.Detail, want) {
		t.Fatalf("HLS checksum mismatch: state=%s error=%+v", badSum.State, badSum.Error)
	}
}

func TestW13ChecksumPersistsAcrossRestart(t *testing.T) {
	payload := w13Payload(96*1024, 31)
	srv := newW13FileServer(t, payload, nil)
	e, dir := newTestEngine(t)
	mustStart(t, e)

	goodWant := digestHex("sha256", payload)
	badWant := digestHex("sha256", []byte("mismatch after restart"))
	good := addTaskOK(t, e, srv.URL+"/persist-good.bin", "", map[string]any{
		"fileName": "persist-good.bin", "startPaused": true,
		"checksum": map[string]any{"algo": "sha256", "expected": goodWant},
	})
	bad := addTaskOK(t, e, srv.URL+"/persist-bad.bin", "", map[string]any{
		"fileName": "persist-bad.bin", "startPaused": true,
		"checksum": map[string]any{"algo": "sha256", "expected": badWant},
	})
	raw := readTasksJSON(t, dir)
	for _, needle := range []string{`"checksum_algo": "sha256"`, `"checksum_expected": "` + goodWant + `"`, `"checksum_expected": "` + badWant + `"`} {
		if !strings.Contains(raw, needle) {
			t.Fatalf("tasks.json missing %s", needle)
		}
	}

	if _, ferr := callResult[EngineStopResult](t, e, "engine.stop", nil); ferr != nil {
		t.Fatalf("engine.stop: %v", ferr)
	}
	mustStart(t, e)

	for _, id := range []string{good.ID, bad.ID} {
		res, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{
			"ids": []string{id}, "action": "resume",
		})
		if ferr != nil || len(res.Results) != 1 || !res.Results[0].OK {
			t.Fatalf("resume %s after restart: %+v %v", id, res, ferr)
		}
	}
	goodSum := waitTerminal(t, e, good.ID, 30*time.Second)
	if goodSum.State != TaskCompleted {
		t.Fatalf("restored checksum match: state=%s error=%+v", goodSum.State, goodSum.Error)
	}
	badSum := waitTerminal(t, e, bad.ID, 30*time.Second)
	if badSum.State != TaskFailed || badSum.Error == nil ||
		!strings.Contains(badSum.Error.Detail, "checksum mismatch (sha256)") {
		t.Fatalf("restored checksum mismatch: state=%s error=%+v", badSum.State, badSum.Error)
	}
	got, err := os.ReadFile(filepath.Join(dir, "work", "persist-good.bin"))
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("restored checksum output mismatch (err=%v)", err)
	}
}

func TestW13ChecksumInvalidOption(t *testing.T) {
	srv := newW13FileServer(t, []byte("x"), nil)
	e, _ := newTestEngine(t)
	mustStart(t, e)
	good := strings.Repeat("a", 64)
	cases := []struct {
		name     string
		checksum any
	}{
		{"unknown algo", map[string]any{"algo": "crc32", "expected": good}},
		{"non-hex expected", map[string]any{"algo": "sha256", "expected": strings.Repeat("z", 64)}},
		{"short expected", map[string]any{"algo": "sha256", "expected": "aa"}},
		{"long expected", map[string]any{"algo": "sha256", "expected": good + "aa"}},
		{"missing expected", map[string]any{"algo": "sha256"}},
		{"missing algo", map[string]any{"expected": good}},
		{"wrong type", "sha256:" + good},
	}
	for _, tc := range cases {
		_, ferr := callResult[TaskAddResult](t, e, "task.add", map[string]any{
			"urls":    []any{map[string]any{"url": srv.URL + "/x.bin"}},
			"options": map[string]any{"fileName": "x.bin", "startPaused": true, "checksum": tc.checksum},
		})
		if errCode(ferr) != ErrInvalid {
			t.Fatalf("%s: got %v want %s", tc.name, ferr, ErrInvalid)
		}
	}
	// checksum: null is "absent" (v1 optional field) and must be accepted.
	item := addTaskOK(t, e, srv.URL+"/x.bin", "", map[string]any{
		"fileName": "null-cs.bin", "startPaused": true, "checksum": nil,
	})
	sum, ferr := callResult[TaskSummary](t, e, "task.get", map[string]any{"id": item.ID})
	if ferr != nil || sum.State != TaskPaused {
		t.Fatalf("checksum null: %+v %v", sum, ferr)
	}
}
