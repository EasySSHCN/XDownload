package enginefacade

// w13_v2_test.go —— W-13 S2 行为测试（v2 信封/方法/限速/patch 语义）。
// 所有 v2 方法经 CallEnvelope（v2 信封分发器）调用；v1 路径行为零差异不在
// 本文件范围（既有 facade_test.go 覆盖）。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xdownload/xdownload/internal/core/scheduler"
)

// callV2Result routes one request through the v2 envelope dispatcher.
func callV2Result[T any](t *testing.T, e *Engine, method string, params any) (T, *Error) {
	t.Helper()
	var out T
	req, _ := json.Marshal(map[string]any{"v": 2, "method": method, "params": params})
	resp := e.CallEnvelope(req)
	var env responseEnvelope
	if err := json.Unmarshal(resp, &env); err != nil {
		t.Fatalf("envelope decode: %v (%s)", err, resp)
	}
	if env.Error != nil {
		return out, env.Error
	}
	b, _ := json.Marshal(env.Result)
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("result decode: %v (%s)", err, b)
	}
	return out, nil
}

// --- 信封（Q1） -------------------------------------------------------------

func TestCallEnvelopeV1FailClosed(t *testing.T) {
	e, _ := newTestEngine(t)
	resp := e.CallEnvelope([]byte(`{"v":1,"method":"engine.info","params":{}}`))
	var out responseEnvelope
	if err := json.Unmarshal(resp, &out); err != nil {
		t.Fatalf("unmarshal: %v (%s)", err, resp)
	}
	if out.V != 1 {
		t.Fatalf("v1 request must get v1 envelope, got v=%d", out.V)
	}
	if out.Error == nil || out.Error.Code != ErrVersion {
		t.Fatalf("want E_VERSION, got %+v", out.Error)
	}
}

func TestCallEnvelopeV3AndMissing(t *testing.T) {
	e, _ := newTestEngine(t)
	for _, raw := range []string{
		`{"v":3,"method":"engine.info","params":{}}`,
		`{"method":"engine.info","params":{}}`,
		`{"v":0,"method":"engine.info","params":{}}`,
	} {
		resp := e.CallEnvelope([]byte(raw))
		var out responseEnvelope
		if err := json.Unmarshal(resp, &out); err != nil {
			t.Fatalf("unmarshal %s: %v", raw, err)
		}
		if out.V != 2 {
			t.Fatalf("v>=3/missing request must get v2 envelope, got v=%d", out.V)
		}
		if out.Error == nil || out.Error.Code != ErrVersion {
			t.Fatalf("raw=%s want E_VERSION, got %+v", raw, out.Error)
		}
	}
}

func TestCallEnvelopeV2Info(t *testing.T) {
	e, _ := newTestEngine(t)
	resp := e.CallEnvelope([]byte(`{"v":2,"method":"engine.info","params":{},"id":"q1"}`))
	var out responseEnvelope
	if err := json.Unmarshal(resp, &out); err != nil {
		t.Fatalf("unmarshal: %v (%s)", err, resp)
	}
	if out.Error != nil {
		t.Fatalf("unexpected error: %+v", out.Error)
	}
	if out.ID == nil || *out.ID != "q1" {
		t.Fatalf("id echo missing: %+v", out.ID)
	}
	var info EngineInfoResult
	b, _ := json.Marshal(out.Result)
	if err := json.Unmarshal(b, &info); err != nil {
		t.Fatalf("result decode: %v", err)
	}
	if info.ContractVersion != 2 || info.MinClientVersion != 2 || info.Abi != 1 {
		t.Fatalf("v2 info wrong: %+v", info)
	}
	capsOK := false
	for _, c := range info.Caps {
		if c == "url.probe" {
			capsOK = true
		}
	}
	if !capsOK {
		t.Fatalf("v2 caps missing url.probe: %v", info.Caps)
	}
}

// --- task.add v2 / 限速 / effective -----------------------------------------

func TestTaskAddV2LimitEffective(t *testing.T) {
	e, _ := newTestEngine(t)
	mustStart(t, e)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("xdownload-v2-limit-payload"))
	}))
	defer srv.Close()
	cur, ferr := callV2Result[SettingsResult](t, e, "settings.get", nil)
	if ferr != nil {
		t.Fatalf("settings.get: %v", ferr)
	}
	if _, ferr := callV2Result[SettingsResult](t, e, "settings.patch",
		map[string]any{"rev": cur.Rev, "patch": map[string]any{"globalLimitBps": 500}}); ferr != nil {
		t.Fatalf("settings.patch: %v", ferr)
	}
	add, ferr := callV2Result[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/file.bin", "kind": "http"}},
		"options": map[string]any{"limitBps": 1000},
	})
	if ferr != nil {
		t.Fatalf("task.add v2: %v", ferr)
	}
	if len(add.Tasks) != 1 || add.Tasks[0].Kind != KindHTTP {
		t.Fatalf("unexpected add result: %+v", add)
	}
	e.observeLocked(true, true)
	s, ok := e.lastSnap[add.Tasks[0].ID]
	if !ok {
		t.Fatalf("summary missing")
	}
	if s.LimitBps == nil || *s.LimitBps != 1000 {
		t.Fatalf("limitBps: %+v", s.LimitBps)
	}
	if s.EffectiveLimitBps == nil || *s.EffectiveLimitBps != 500 {
		t.Fatalf("effectiveLimitBps should be min(task=1000, global=500)=500, got %+v", s.EffectiveLimitBps)
	}
}

func TestTaskAddV2LimitZeroMeansGlobalOnly(t *testing.T) {
	e, _ := newTestEngine(t)
	mustStart(t, e)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("data"))
	}))
	defer srv.Close()
	add, ferr := callV2Result[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/z.bin", "kind": "http"}},
		"options": map[string]any{"limitBps": 0},
	})
	if ferr != nil {
		t.Fatalf("task.add: %v", ferr)
	}
	e.observeLocked(true, true)
	s := e.lastSnap[add.Tasks[0].ID]
	if s.LimitBps == nil || *s.LimitBps != 0 {
		t.Fatalf("limitBps=0 must be recorded, got %+v", s.LimitBps)
	}
	if s.EffectiveLimitBps != nil {
		t.Fatalf("no global limit -> effectiveLimitBps must be omitted, got %+v", s.EffectiveLimitBps)
	}
}

// --- task.update patch 语义（Q4） --------------------------------------------

func TestTaskUpdatePatchAbsentNullObject(t *testing.T) {
	e, _ := newTestEngine(t)
	mustStart(t, e)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("body"))
	}))
	defer srv.Close()
	add, ferr := callV2Result[TaskAddResult](t, e, "task.add", map[string]any{
		"urls": []map[string]any{{"url": srv.URL + "/p.bin", "kind": "http"}},
		"options": map[string]any{
			"startPaused": true,
			"checksum":    map[string]any{"algo": "sha256", "expected": strings.Repeat("ab", 32)},
		},
	})
	if ferr != nil {
		t.Fatalf("task.add: %v", ferr)
	}
	id := add.Tasks[0].ID

	// patch 缺失 / null / {} → E_INVALID。
	for _, bad := range []map[string]any{
		{"id": id},
		{"id": id, "patch": nil},
		{"id": id, "patch": map[string]any{}},
	} {
		if _, ferr := callV2Result[TaskMutationResult](t, e, "task.update", bad); ferr == nil || ferr.Code != ErrInvalid {
			t.Fatalf("patch=%v want E_INVALID, got %v", bad, ferr)
		}
	}
	// limitBps:null → E_INVALID；limitBps/connections 对象值 → 设置 + 热生效。
	if _, ferr := callV2Result[TaskMutationResult](t, e, "task.update", map[string]any{
		"id": id, "patch": map[string]any{"limitBps": nil}}); ferr == nil || ferr.Code != ErrInvalid {
		t.Fatalf("limitBps null want E_INVALID, got %v", ferr)
	}
	if _, ferr := callV2Result[TaskMutationResult](t, e, "task.update", map[string]any{
		"id": id, "patch": map[string]any{"limitBps": 2048, "connections": 8}}); ferr != nil {
		t.Fatalf("hot patch: %v", ferr)
	}
	e.observeLocked(true, true)
	s := e.lastSnap[id]
	// connections 摘要字段是"当前活跃连接数"（paused=0）；任务级配置上限查
	// scheduler 任务本身（热生效证明）。
	if s.LimitBps == nil || *s.LimitBps != 2048 {
		t.Fatalf("hot patch limitBps not applied: %+v", s)
	}
	if got := e.sched.Get(id).Connections; got != 8 {
		t.Fatalf("task connections hot-update want 8, got %d", got)
	}
	// checksum:null → 清除期望校验（显式 null 语义）。
	if _, ferr := callV2Result[TaskMutationResult](t, e, "task.update", map[string]any{
		"id": id, "patch": map[string]any{"checksum": nil}}); ferr != nil {
		t.Fatalf("checksum null clear: %v", ferr)
	}
	e.observeLocked(true, true)
	if s := e.lastSnap[id]; s.Checksum != nil {
		t.Fatalf("checksum should be cleared, got %+v", s.Checksum)
	}
	// checksum 对象 → 重新设置（paused 状态允许）。
	if _, ferr := callV2Result[TaskMutationResult](t, e, "task.update", map[string]any{
		"id": id, "patch": map[string]any{"checksum": map[string]any{"algo": "md5", "expected": strings.Repeat("cd", 16)}}}); ferr != nil {
		t.Fatalf("checksum set: %v", ferr)
	}
	e.observeLocked(true, true)
	if s := e.lastSnap[id]; s.Checksum == nil || s.Checksum.Algo != "md5" || s.Checksum.Status != "pending" {
		t.Fatalf("checksum should be pending md5, got %+v", s.Checksum)
	}
	// BT/magnet 仅允许 limitBps/connections（其余键 E_INVALID）。
	btAdd, ferr := callV2Result[TaskAddResult](t, e, "task.add", map[string]any{
		"urls": []map[string]any{{"url": "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567", "kind": "magnet"}},
	})
	if ferr != nil {
		t.Fatalf("magnet add: %v", ferr)
	}
	btID := btAdd.Tasks[0].ID
	if _, ferr := callV2Result[TaskMutationResult](t, e, "task.update", map[string]any{
		"id": btID, "patch": map[string]any{"headersRef": "hdr:1"}}); ferr == nil || ferr.Code != ErrInvalid {
		t.Fatalf("bt patch headersRef want E_INVALID, got %v", ferr)
	}
	if _, ferr := callV2Result[TaskMutationResult](t, e, "task.update", map[string]any{
		"id": btID, "patch": map[string]any{"limitBps": 64}}); ferr != nil {
		t.Fatalf("bt patch limitBps should be allowed: %v", ferr)
	}
}

func TestTaskUpdateRevConflict(t *testing.T) {
	e, _ := newTestEngine(t)
	mustStart(t, e)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("rev"))
	}))
	defer srv.Close()
	add, _ := callV2Result[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/r.bin", "kind": "http"}},
		"options": map[string]any{"startPaused": true},
	})
	id := add.Tasks[0].ID
	if _, ferr := callV2Result[TaskMutationResult](t, e, "task.update", map[string]any{
		"id": id, "rev": 9999, "patch": map[string]any{"limitBps": 1}}); ferr == nil || ferr.Code != ErrConflict {
		t.Fatalf("stale rev want E_CONFLICT, got %v", ferr)
	}
}

// --- settings.get group（S1 ②） ----------------------------------------------

func TestSettingsGetGroupEmptyInvalidV2(t *testing.T) {
	e, _ := newTestEngine(t)
	mustStart(t, e)
	if _, ferr := callV2Result[SettingsResult](t, e, "settings.get", map[string]any{"group": ""}); ferr == nil || ferr.Code != ErrInvalid {
		t.Fatalf("group='' want E_INVALID, got %v", ferr)
	}
	if _, ferr := callV2Result[SettingsResult](t, e, "settings.get", map[string]any{"group": "all"}); ferr != nil {
		t.Fatalf("group=all: %v", ferr)
	}
	if _, ferr := callV2Result[SettingsResult](t, e, "settings.get", nil); ferr != nil {
		t.Fatalf("group omitted: %v", ferr)
	}
}

// --- task.reorder / task.selectFiles ----------------------------------------

func TestTaskReorderStateAndRange(t *testing.T) {
	e, _ := newTestEngine(t)
	mustStart(t, e)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("reorder"))
	}))
	defer srv.Close()
	add, _ := callV2Result[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/q.bin", "kind": "http"}},
		"options": map[string]any{"startPaused": true},
	})
	id := add.Tasks[0].ID
	// paused（非 waiting）→ E_STATE。
	if _, ferr := callV2Result[TaskReorderResult](t, e, "task.reorder", map[string]any{"id": id, "toIndex": 0}); ferr == nil || ferr.Code != ErrState {
		t.Fatalf("non-waiting reorder want E_STATE, got %v", ferr)
	}
}

func TestTaskSelectFilesNonBT(t *testing.T) {
	e, _ := newTestEngine(t)
	mustStart(t, e)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("sel"))
	}))
	defer srv.Close()
	add, _ := callV2Result[TaskAddResult](t, e, "task.add", map[string]any{
		"urls": []map[string]any{{"url": srv.URL + "/s.bin", "kind": "http"}},
	})
	id := add.Tasks[0].ID
	if _, ferr := callV2Result[TaskMutationResult](t, e, "task.selectFiles", map[string]any{"id": id, "selected": []int{0}}); ferr == nil || ferr.Code != ErrInvalid {
		t.Fatalf("non-bt selectFiles want E_INVALID, got %v", ferr)
	}
}

// --- url.probe（Q5） ---------------------------------------------------------

func TestUrlProbeHLSAndFinalURL(t *testing.T) {
	e, _ := newTestEngine(t)
	mustStart(t, e)
	body := "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:10\n"
	inner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Write([]byte(body))
	}))
	defer inner.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, inner.URL+"/live.m3u8", http.StatusFound)
	}))
	defer srv.Close()
	res, ferr := callV2Result[ProbeResult](t, e, "url.probe", map[string]any{"url": srv.URL + "/live"})
	if ferr != nil {
		t.Fatalf("url.probe: %v", ferr)
	}
	if res.Kind != KindHLS {
		t.Fatalf("want suggested kind hls, got %s", res.Kind)
	}
	if res.FinalURL == nil || !strings.HasPrefix(*res.FinalURL, inner.URL) {
		t.Fatalf("finalUrl: %+v", res.FinalURL)
	}
	if res.StatusCode == nil || *res.StatusCode != 200 {
		t.Fatalf("statusCode: %+v", res.StatusCode)
	}
}

func TestUrlProbeRedirectCap(t *testing.T) {
	e, _ := newTestEngine(t)
	mustStart(t, e)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/next", http.StatusFound)
	}))
	defer srv.Close()
	// 6 跳（>5）→ E_PROBE_FAILED（LEAD 裁定②：失败/拒绝专用码），detail
	// 标注 redirect 阶段，绝不无限跟随。
	_, ferr := callV2Result[ProbeResult](t, e, "url.probe", map[string]any{"url": srv.URL + "/loop"})
	if ferr == nil || ferr.Code != ErrProbeFailed {
		t.Fatalf("redirect loop want E_PROBE_FAILED, got %v", ferr)
	}
	if !strings.Contains(ferr.Detail, "redirect") {
		t.Fatalf("detail must name the redirect stage, got %q", ferr.Detail)
	}
}

func TestUrlProbeFailureStageEProbeFailed(t *testing.T) {
	e, _ := newTestEngine(t)
	mustStart(t, e)
	// 连接拒绝（无监听端口）→ request 阶段 E_PROBE_FAILED；detail 不含任何
	// refs/头值（本用例未传 refs）。
	_, ferr := callV2Result[ProbeResult](t, e, "url.probe",
		map[string]any{"url": "http://127.0.0.1:1/no-listener"})
	if ferr == nil || ferr.Code != ErrProbeFailed {
		t.Fatalf("connection refused want E_PROBE_FAILED, got %v", ferr)
	}
	if !strings.Contains(ferr.Detail, "request") && !strings.Contains(ferr.Detail, "timeout") {
		t.Fatalf("detail must name a stage, got %q", ferr.Detail)
	}
	if strings.Contains(ferr.Detail, "hdr:") || strings.Contains(ferr.Detail, "proxy:") {
		t.Fatalf("detail must not echo refs, got %q", ferr.Detail)
	}
}

func TestUrlProbeNonHTTPInvalid(t *testing.T) {
	e, _ := newTestEngine(t)
	mustStart(t, e)
	if _, ferr := callV2Result[ProbeResult](t, e, "url.probe", map[string]any{"url": "ftp://example.invalid/f"}); ferr == nil || ferr.Code != ErrInvalid {
		t.Fatalf("non-http want E_INVALID, got %v", ferr)
	}
}

func TestUrlProbeTimeoutCap(t *testing.T) {
	if urlProbeTimeout != 5000_000_000 { // 5000ms
		t.Fatalf("url.probe timeout must be 5000ms, got %v", urlProbeTimeout)
	}
	if urlProbeMaxRedirect != 5 {
		t.Fatalf("url.probe max redirects must be 5, got %d", urlProbeMaxRedirect)
	}
}

// R-S5-1（2026-12-21）：Android 壳走 xd_call 两参旧路径（EngineService binder
// call → Engine.Call），url.probe 必须在旧分发点同样可达，结果与 v2 信封路径
// 同形；且不翻转 v2Mode（v1 事件形状零差异）。
func TestUrlProbeLegacyCallPath(t *testing.T) {
	e, _ := newTestEngine(t)
	mustStart(t, e)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Write([]byte("#EXTM3U\n"))
	}))
	defer srv.Close()
	params, _ := json.Marshal(map[string]any{"url": srv.URL + "/live"})
	res, ferr := e.Call("url.probe", params)
	if ferr != nil {
		t.Fatalf("legacy Call url.probe: %v", ferr)
	}
	probe, ok := res.(ProbeResult)
	if !ok {
		t.Fatalf("result type %T, want ProbeResult", res)
	}
	if probe.Kind != KindHLS {
		t.Fatalf("want suggested kind hls, got %s", probe.Kind)
	}
	if e.v2Mode.Load() {
		t.Fatal("legacy two-arg path must not flip v2Mode")
	}
}

// --- v2 kind 推断/校验 -------------------------------------------------------

func TestInferAndValidateV2URLKind(t *testing.T) {
	cases := []struct {
		url, want string
	}{
		{"magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567", KindMagnet},
		{"ftp://host/f.bin", KindFTP},
		{"http://host/live.m3u8", KindHLS},
		{"http://host/f.bin", KindHTTP},
	}
	for _, c := range cases {
		if got := inferURLKind(c.url); got != c.want {
			t.Fatalf("inferURLKind(%s)=%s want %s", c.url, got, c.want)
		}
		if err := validateV2URLKind(c.url, c.want); err != nil {
			t.Fatalf("validate(%s,%s): %v", c.url, c.want, err)
		}
	}
	if err := validateV2URLKind("http://host/f.bin", KindMagnet); err == nil {
		t.Fatal("http URL with kind magnet must be rejected")
	}
	if err := validateV2URLKind("http://host/f.bin", KindBT); err == nil {
		t.Fatal("http URL with kind bt must be rejected")
	}
}

// --- TaskDetail connectionList ----------------------------------------------

func TestTaskDetailShapeV2(t *testing.T) {
	e, _ := newTestEngine(t)
	mustStart(t, e)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("detail"))
	}))
	defer srv.Close()
	add, _ := callV2Result[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/d.bin", "kind": "http"}},
		"options": map[string]any{"startPaused": true},
	})
	raw, ferr := callV2Result[json.RawMessage](t, e, "task.get", map[string]any{
		"id": add.Tasks[0].ID, "include": []string{"connections", "segments", "trackers"}})
	if ferr != nil {
		t.Fatalf("task.get v2: %v", ferr)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	// connectionList 是数组命名（S1 ①），与 connections 整数区分；两者并存。
	if _, ok := out["connections"]; !ok {
		t.Fatal("TaskDetail must carry integer connections")
	}
	if cl, ok := out["connectionList"]; ok {
		if _, isArr := cl.([]any); !isArr {
			t.Fatal("connectionList must be an array")
		}
	}
	if tr, ok := out["truncated"]; ok {
		if _, isArr := tr.([]any); !isArr {
			t.Fatal("truncated must be an array")
		}
	}
}

// --- S2b：task.update 状态门（LEAD 裁定①：waiting/error 放行） --------------

func addPausedHTTPTaskV2(t *testing.T, e *Engine, name string) (string, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(name))
	}))
	t.Cleanup(srv.Close)
	add, ferr := callV2Result[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": srv.URL + "/" + name + ".bin", "kind": "http"}},
		"options": map[string]any{"startPaused": true, "fileName": name + ".bin"},
	})
	if ferr != nil {
		t.Fatalf("task.add: %v", ferr)
	}
	return add.Tasks[0].ID, srv
}

func TestTaskUpdateGateWaitingErrorAllowed(t *testing.T) {
	e, _ := newTestEngine(t)
	mustStart(t, e)

	// error(failed)：sourceUrls/headersRef 可改（改完可经 retry 重算）。
	idFail, _ := addPausedHTTPTaskV2(t, e, "gatefail")
	ft := e.sched.Get(idFail)
	if ft == nil {
		t.Fatalf("scheduler task missing")
	}
	ft.State = scheduler.StateError
	if _, ferr := callV2Result[TaskMutationResult](t, e, "task.update", map[string]any{
		"id": idFail,
		"patch": map[string]any{"sourceUrls": []string{
			"http://mirror-a.example/gatefail.bin", "http://mirror-b.example/gatefail.bin"}}}); ferr != nil {
		t.Fatalf("failed-state sourceUrls must be allowed (裁定①), got %v", ferr)
	}
	// running：源/refs/checksum 一律 E_STATE。
	idRun, _ := addPausedHTTPTaskV2(t, e, "gaterun")
	rt := e.sched.Get(idRun)
	rt.State = scheduler.StateRunning
	if _, ferr := callV2Result[TaskMutationResult](t, e, "task.update", map[string]any{
		"id": idRun, "patch": map[string]any{"sourceUrls": []string{"http://x.example/r.bin"}}}); ferr == nil || ferr.Code != ErrState {
		t.Fatalf("running sourceUrls want E_STATE, got %v", ferr)
	}
	// running 下 limitBps/connections 仍热生效。
	if _, ferr := callV2Result[TaskMutationResult](t, e, "task.update", map[string]any{
		"id": idRun, "patch": map[string]any{"limitBps": 123}}); ferr != nil {
		t.Fatalf("running limitBps hot edit: %v", ferr)
	}
	// completed：源/refs/checksum/fileName 全部 E_STATE。
	idDone, _ := addPausedHTTPTaskV2(t, e, "gatedone")
	dt := e.sched.Get(idDone)
	dt.State = scheduler.StateDone
	for _, patch := range []map[string]any{
		{"sourceUrls": []string{"http://x.example/d.bin"}},
		{"fileName": "gatedone2.bin"},
		{"checksum": map[string]any{"algo": "md5", "expected": strings.Repeat("01", 16)}},
	} {
		if _, ferr := callV2Result[TaskMutationResult](t, e, "task.update",
			map[string]any{"id": idDone, "patch": patch}); ferr == nil || ferr.Code != ErrState {
			t.Fatalf("completed patch %v want E_STATE, got %v", patch, ferr)
		}
	}
}

// --- S2b：TaskSummary.connections = 配置上限（LEAD 裁定③） -------------------

func TestSummaryConnectionsIsConfiguredCap(t *testing.T) {
	e, _ := newTestEngine(t)
	mustStart(t, e)
	id, _ := addPausedHTTPTaskV2(t, e, "cap8")
	// 配置 8 → 摘要 connections=8（配置值，不是活跃数；paused 活跃数恒 0）。
	if _, ferr := callV2Result[TaskMutationResult](t, e, "task.update", map[string]any{
		"id": id, "patch": map[string]any{"connections": 8}}); ferr != nil {
		t.Fatalf("connections patch: %v", ferr)
	}
	e.observeLocked(true, true)
	if s := e.lastSnap[id]; s.Connections != 8 {
		t.Fatalf("summary connections want configured cap 8, got %d", s.Connections)
	}
	// 未配置 → 跟随引擎默认（1..64 内，非 0 的配置值口径）。
	idDef, _ := addPausedHTTPTaskV2(t, e, "capdef")
	e.observeLocked(true, true)
	s := e.lastSnap[idDef]
	if s.Connections < 1 || s.Connections > 64 {
		t.Fatalf("default connections cap out of range: %d", s.Connections)
	}
}

// --- S2b：checksum skipped 面（Q2） -------------------------------------------

func TestSummaryChecksumSkippedSurface(t *testing.T) {
	e, _ := newTestEngine(t)
	e.v2Mode.Store(true)
	// 多文件 BT skipped：必须带 reason；不得当 verified（actual 为空）。
	tk := &scheduler.Task{
		ID:               "skip-bt",
		ChecksumAlgo:     "sha256",
		ChecksumExpected: strings.Repeat("ef", 32),
		ChecksumStatus:   scheduler.ChecksumSkipped,
		ChecksumReason:   "multi-file BT target has no single output artifact",
		Out:              "skip-bt",
	}
	s := e.summaryLocked(tk)
	if s.Checksum == nil || s.Checksum.Status != scheduler.ChecksumSkipped {
		t.Fatalf("want skipped status, got %+v", s.Checksum)
	}
	if s.Checksum.Reason == "" {
		t.Fatal("skipped requires reason (Q2)")
	}
	if s.Checksum.Actual != nil {
		t.Fatalf("skipped must not carry an actual digest (never verified), got %+v", s.Checksum)
	}
}

// --- S2b：sourceUrls 多源池（多 URL 列表替换/保留 suggested） ------------------

func TestSourceUrlsPoolUpdate(t *testing.T) {
	e, _ := newTestEngine(t)
	mustStart(t, e)
	id, _ := addPausedHTTPTaskV2(t, e, "poolsrc")
	patch := map[string]any{"sourceUrls": []string{
		"http://m1.example/poolsrc.bin", "http://m2.example/poolsrc.bin",
		"http://m3.example/poolsrc.bin"}}
	if _, ferr := callV2Result[TaskMutationResult](t, e, "task.update", map[string]any{
		"id": id, "patch": patch}); ferr != nil {
		t.Fatalf("multi-source patch: %v", ferr)
	}
	tk := e.sched.Get(id)
	if len(tk.URIs) != 3 {
		t.Fatalf("pool must hold 3 source URLs, got %v", tk.URIs)
	}
	// 空列表/含空串 → E_INVALID（校验先于应用）。
	for _, bad := range []any{[]string{}, []string{"http://a.example/x", ""}} {
		if _, ferr := callV2Result[TaskMutationResult](t, e, "task.update", map[string]any{
			"id": id, "patch": map[string]any{"sourceUrls": bad}}); ferr == nil || ferr.Code != ErrInvalid {
			t.Fatalf("bad sourceUrls %v want E_INVALID, got %v", bad, ferr)
		}
	}
	if len(e.sched.Get(id).URIs) != 3 {
		t.Fatal("failed validation must not mutate the pool")
	}
}

// --- S5 裁定①：mapConnectionState 闭集收紧 ------------------------------------
// 引擎 ConnInfo.State 闭集共 9 态（segmenter/conninfo.go 状态字典）：
// http: connecting/downloading/backoff/banned/idle/done
// bt:   transferring/connected/stalled
// 每个已知态逐一映射；default 只进真未知态并回落保守值 connecting。

func TestMapConnectionStateClosedSet(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"connecting", "connecting"},                    // http 建连中
		{"downloading", "active"},                       // http 传输中
		{"transferring", "active"},                      // bt 传输中
		{"connected", "active"},                         // bt 已握手
		{"idle", "idle"},                                // http 分片完成回闲置
		{"done", "idle"},                                // http 终态
		{"stalled", "idle"},                             // bt 停滞
		{"backoff", "error"},                            // http 退避重试
		{"banned", "error"},                             // http 劣源淘汰
		{"somefuturestate", "connecting"},               // 真未知态 → 保守回落（负例：不得是 active）
		{"", "connecting"},                              // 空串同属未知
	}
	for _, tc := range cases {
		if got := mapConnectionState(tc.in); got != tc.want {
			t.Fatalf("mapConnectionState(%q)=%q want %q", tc.in, got, tc.want)
		}
	}
	// 收紧判据：default 不得再产生 active/idle/error 之外的宽松透传，
	// 也禁止未知态被断言为 active（S4 偏宽松点）。
	for _, unknown := range []string{"", "unknown", "paused", "PROBING", "downloading-x"} {
		if got := mapConnectionState(unknown); got == "active" {
			t.Fatalf("unknown state %q must not map to active (S5 tightened), got %q", unknown, got)
		}
		if got := mapConnectionState(unknown); got != "connecting" {
			t.Fatalf("unknown state %q must fall back to connecting, got %q", unknown, got)
		}
	}
}

// --- S5 裁定②：task.notify failed 补 v2 error code -----------------------------

func TestTaskNotifyFailedCarriesV2Code(t *testing.T) {
	e, _ := newTestEngine(t)
	mustStart(t, e)
	col := newCollector(t, e)
	// 连不上的端口 → 下载失败 → task.notify failed 必须携带 v2 错误码。
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(50 * time.Millisecond)
	}))
	deadURL := dead.URL
	dead.Close() // 立即关闭，端口拒绝连接
	add, ferr := callV2Result[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": deadURL + "/dead.bin", "kind": "http"}},
		"options": map[string]any{"fileName": "dead.bin"},
	})
	if ferr != nil {
		t.Fatalf("task.add: %v", ferr)
	}
	id := add.Tasks[0].ID
	sum := waitTaskState(t, e, id, TaskFailed)
	if sum.Error == nil {
		t.Fatal("failed summary must carry Error")
	}
	ev := col.waitFor(t, 10*time.Second, func(ev eventRec) bool {
		if ev.Type != "task.notify" {
			return false
		}
		var d struct {
			ID   string  `json:"id"`
			Kind string  `json:"kind"`
			Code *string `json:"code"`
		}
		if err := json.Unmarshal(ev.Data, &d); err != nil {
			return false
		}
		return d.ID == id && d.Kind == "failed"
	})
	var d struct {
		ID   string  `json:"id"`
		Kind string  `json:"kind"`
		Code *string `json:"code"`
	}
	if err := json.Unmarshal(ev.Data, &d); err != nil {
		t.Fatalf("decode notify: %v", err)
	}
	if d.Code == nil {
		t.Fatal("task.notify failed must carry code (S5 裁定②)")
	}
	valid := map[string]bool{}
	if raw, err := os.ReadFile(filepath.Join("..", "..", "mobile", "contracts", "v2", "errors.v2.json")); err == nil {
		var doc struct {
			Codes map[string]json.RawMessage `json:"codes"`
		}
		if json.Unmarshal(raw, &doc) == nil {
			for k := range doc.Codes {
				valid[k] = true
			}
		}
	}
	if len(valid) > 0 && !valid[*d.Code] {
		t.Fatalf("notify code %q not in errors.v2 20-code set", *d.Code)
	}
	if *d.Code != sum.Error.Code {
		t.Fatalf("notify code %q must match summary error code %q", *d.Code, sum.Error.Code)
	}
}

// --- W-19 r3（LEAD 裁定③ 2026-12-21）：probe 全失败任务 code 语义 -----------------
// scheduler 探测全失败（"probe failed on all N uri(s)"，scheduler.go:1692）在 v2
// 摘要/notify 必须映射 E_PROBE_FAILED（errors.v2 20 码内，retryable=true），
// 不得兜底 E_INTERNAL——J4R2 真机实证语义偏差。
func TestProbeAllFailedMapsToEProbeFailed(t *testing.T) {
	e, _ := newTestEngine(t)
	mustStart(t, e)
	col := newCollector(t, e)
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(20 * time.Millisecond)
	}))
	deadURL := dead.URL
	dead.Close() // 立即关闭 → 全部 uri 探测连接拒绝 → scheduler probe 全失败终态
	add, ferr := callV2Result[TaskAddResult](t, e, "task.add", map[string]any{
		"urls":    []map[string]any{{"url": deadURL + "/never.bin", "kind": "http"}},
		"options": map[string]any{"fileName": "never.bin"},
	})
	if ferr != nil {
		t.Fatalf("task.add: %v", ferr)
	}
	id := add.Tasks[0].ID
	sum := waitTaskState(t, e, id, TaskFailed)
	if sum.Error == nil {
		t.Fatal("failed summary must carry Error")
	}
	if sum.Error.Code != ErrProbeFailed {
		t.Fatalf("probe-all-failed summary code = %q, want %s (detail=%q)",
			sum.Error.Code, ErrProbeFailed, sum.Error.Detail)
	}
	if !sum.Error.Retryable {
		t.Fatal("E_PROBE_FAILED must be retryable (errors.v2.json)")
	}
	if !strings.Contains(sum.Error.Detail, "probe failed on all") {
		t.Fatalf("detail must keep probe aggregation line, got %q", sum.Error.Detail)
	}
	ev := col.waitFor(t, 10*time.Second, func(ev eventRec) bool {
		if ev.Type != "task.notify" {
			return false
		}
		var d struct {
			ID   string `json:"id"`
			Kind string `json:"kind"`
		}
		return json.Unmarshal(ev.Data, &d) == nil && d.ID == id && d.Kind == "failed"
	})
	var d struct {
		Code *string `json:"code"`
	}
	if err := json.Unmarshal(ev.Data, &d); err != nil {
		t.Fatalf("decode notify: %v", err)
	}
	if d.Code == nil || *d.Code != ErrProbeFailed {
		t.Fatalf("task.notify failed code = %v, want %s", d.Code, ErrProbeFailed)
	}
}

// W-19 r5（LEAD 裁定 2026-12-21，J4 第 3 次修复）：Android 壳走两参 Engine.Call
// （v1 分发，v2Mode 恒 false），r3 的 v2Mode 门控映射在真机不生效 → E_INTERNAL。
// 修后分类不随信封版本漂移：v1 两参路径 task.get 的 task.error.code 也必须是
// E_PROBE_FAILED。全测试零 v2 信封调用，v2Mode 保持 false 以复现真机条件。
func TestProbeAllFailedMapsToEProbeFailedLegacyCallPath(t *testing.T) {
	e, _ := newTestEngine(t)
	mustStart(t, e)
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(20 * time.Millisecond)
	}))
	deadURL := dead.URL
	dead.Close()
	params, _ := json.Marshal(map[string]any{
		"urls":    []map[string]any{{"url": deadURL + "/never.bin", "kind": "http"}},
		"options": map[string]any{"fileName": "never.bin"},
	})
	add, ferr := e.Call("task.add", params)
	if ferr != nil {
		t.Fatalf("legacy task.add: %v", ferr)
	}
	addRes, ok := add.(TaskAddResult)
	if !ok {
		t.Fatalf("task.add result type %T", add)
	}
	id := addRes.Tasks[0].ID
	var sum TaskSummary
	deadline := time.Now().Add(10 * time.Second)
	for {
		raw, _ := json.Marshal(map[string]any{"id": id})
		res, ferr := e.Call("task.get", raw)
		if ferr != nil {
			t.Fatalf("legacy task.get: %v", ferr)
		}
		sum, ok = res.(TaskSummary)
		if !ok {
			t.Fatalf("task.get result type %T", res)
		}
		if sum.State == TaskFailed || sum.State == TaskCompleted {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("task not terminal in time, state=%s", sum.State)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if e.v2Mode.Load() {
		t.Fatal("legacy path must not flip v2Mode (device condition)")
	}
	if sum.State != TaskFailed {
		t.Fatalf("want failed, got %s", sum.State)
	}
	if sum.Error == nil {
		t.Fatal("failed summary must carry Error")
	}
	if sum.Error.Code != ErrProbeFailed {
		t.Fatalf("legacy-path probe-all-failed task.error.code = %q, want %s (detail=%q)",
			sum.Error.Code, ErrProbeFailed, sum.Error.Detail)
	}
	if !sum.Error.Retryable {
		t.Fatal("E_PROBE_FAILED must be retryable")
	}
	if !strings.Contains(sum.Error.Detail, "probe failed on all") {
		t.Fatalf("detail must keep probe aggregation line, got %q", sum.Error.Detail)
	}
}
