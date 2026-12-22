package engineffi

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xdownload/xdownload/internal/enginefacade"
)

type envelope struct {
	V      int                 `json:"v"`
	OK     bool                `json:"ok"`
	Result json.RawMessage     `json:"result,omitempty"`
	Error  *enginefacade.Error `json:"error,omitempty"`
}

func parseEnvelope(t *testing.T, s string) envelope {
	t.Helper()
	var env envelope
	if err := json.Unmarshal([]byte(s), &env); err != nil {
		t.Fatalf("parse envelope: %v (raw=%q)", err, s)
	}
	if env.V != 1 {
		t.Fatalf("envelope v=%d want 1", env.V)
	}
	if env.OK && (env.Result == nil || env.Error != nil) {
		t.Fatalf("ok envelope must carry result and no error: %s", s)
	}
	if !env.OK && (env.Error == nil || env.Result != nil) {
		t.Fatalf("error envelope must carry error and no result: %s", s)
	}
	return env
}

// BT-PROBE-FIX-20261222（LB 2026-12-22 零容忍口径）：本包测试态 BT 监听一律
// 回环（Create 经 facade 默认值生效），绝不绑 0.0.0.0。
func init() { enginefacade.SetBTLoopbackListenDefault(true) }

func newHandle(t *testing.T) uint64 {
	t.Helper()
	dir := t.TempDir()
	cfg := fmt.Sprintf(`{"dataDir":%q,"workDir":%q,"logLevel":"info"}`, dir, filepath.Join(dir, "work"))
	h := Create(cfg)
	if h == 0 {
		t.Fatalf("Create returned 0")
	}
	t.Cleanup(func() { Destroy(h) })
	return h
}

func callOK(t *testing.T, h uint64, method, params string) envelope {
	t.Helper()
	out, errStr, rc := Call(h, method, params)
	if rc != 0 {
		t.Fatalf("%s rc=%d err=%s", method, rc, errStr)
	}
	if out == "" || errStr != "" {
		t.Fatalf("%s expected ok envelope, got out=%q err=%q", method, out[:min(len(out), 200)], errStr)
	}
	env := parseEnvelope(t, out)
	if !env.OK {
		t.Fatalf("%s returned ok=false: %s", method, out)
	}
	return env
}

func callErr(t *testing.T, h uint64, method, params string, wantRC int32, wantCode string) envelope {
	t.Helper()
	out, errStr, rc := Call(h, method, params)
	if rc != wantRC {
		t.Fatalf("%s rc=%d want %d (out=%q err=%q)", method, rc, wantRC, out, errStr)
	}
	if out != "" {
		t.Fatalf("%s expected no out envelope, got %q", method, out)
	}
	env := parseEnvelope(t, errStr)
	if env.OK || env.Error == nil || env.Error.Code != wantCode {
		t.Fatalf("%s error envelope=%+v want code %s", method, env.Error, wantCode)
	}
	return env
}

func TestAbiAndCreateConfig(t *testing.T) {
	if AbiVersion() != 1 {
		t.Fatalf("AbiVersion=%d want 1", AbiVersion())
	}
	if ContractVersion != 1 {
		t.Fatalf("ContractVersion=%d want 1", ContractVersion)
	}
	if h := Create("{bad"); h != 0 {
		t.Fatalf("invalid JSON must yield handle 0, got %d", h)
	}
	if h := Create(`[1,2]`); h != 0 {
		t.Fatalf("non-object config must yield handle 0, got %d", h)
	}
	if h := Create(`{"logLevel":"verbose"}`); h != 0 {
		t.Fatalf("invalid logLevel must yield handle 0, got %d", h)
	}
	dir := t.TempDir()
	h := Create(fmt.Sprintf(`{"dataDir":%q,"workDir":%q}`, dir, filepath.Join(dir, "work")))
	if h == 0 {
		t.Fatalf("Create with valid config returned 0")
	}
	if n := HandleCount(); n < 1 {
		t.Fatalf("HandleCount=%d", n)
	}
	Destroy(h)
	Destroy(h) // idempotent
	// invalid handle after destroy
	callErr(t, h, "engine.info", "{}", -1, enginefacade.ErrState)
}

func TestCallEnvelopesAndPayloadLimit(t *testing.T) {
	h := newHandle(t)
	if out, errStr, rc := Call(0, "engine.info", "{}"); rc != -1 || out != "" || errStr == "" {
		t.Fatalf("handle 0: rc=%d out=%q err=%q", rc, out, errStr)
	}
	callErr(t, 0, "engine.info", "{}", -1, enginefacade.ErrState)
	callErr(t, 987654321, "engine.info", "{}", -1, enginefacade.ErrState)
	callErr(t, h, "", "{}", -2, enginefacade.ErrInvalid)

	info := callOK(t, h, "engine.info", "")
	var ir enginefacade.EngineInfoResult
	if err := json.Unmarshal(info.Result, &ir); err != nil {
		t.Fatalf("info result: %v", err)
	}
	if ir.Abi != 1 || ir.Version == "" || ir.SessionSeq < 1 || ir.ContractVersion != 1 || len(ir.Caps) == 0 {
		t.Fatalf("engine.info result: %+v", ir)
	}

	// business errors: rc=0 + ok:false envelope
	callErr(t, h, "bogus.method", "{}", 0, enginefacade.ErrInvalid)
	callErr(t, h, "task.list", "{}", 0, enginefacade.ErrState) // not started yet
	callErr(t, h, "engine.info", "{not-json", 0, enginefacade.ErrInvalid)
	callErr(t, h, "engine.info", "[]", 0, enginefacade.ErrInvalid)

	// 64 KB request limit
	big := `{"urls":[{"url":"http://127.0.0.1:9/x","pad":"` + strings.Repeat("a", MaxPayloadBytes) + `"}]}`
	if len(big) <= MaxPayloadBytes {
		t.Fatalf("test payload not large enough: %d", len(big))
	}
	callErr(t, h, "task.add", big, 0, enginefacade.ErrPayloadTooLarge)

	callOK(t, h, "engine.start", "{}")
	taskAdd := `{"urls":[{"url":"http://127.0.0.1:9/x.bin"}],"options":{"startPaused":true,"fileName":"x.bin"}}`
	added := callOK(t, h, "task.add", taskAdd)
	var addRes enginefacade.TaskAddResult
	if err := json.Unmarshal(added.Result, &addRes); err != nil || len(addRes.Tasks) != 1 || addRes.Tasks[0].ID == "" {
		t.Fatalf("task.add result: %v %s", err, string(added.Result))
	}
	if addRes.Tasks[0].State != enginefacade.TaskPaused {
		t.Fatalf("task.add state=%q", addRes.Tasks[0].State)
	}
	listed := callOK(t, h, "task.list", `{"filter":"paused"}`)
	var listRes enginefacade.TaskListResult
	if err := json.Unmarshal(listed.Result, &listRes); err != nil || listRes.Total != 1 || len(listRes.Items) != 1 {
		t.Fatalf("task.list result: %v %s", err, string(listed.Result))
	}
	stats := callOK(t, h, "queue.stats", "")
	var qs enginefacade.QueueStats
	if err := json.Unmarshal(stats.Result, &qs); err != nil || qs.Paused != 1 {
		t.Fatalf("queue.stats: %v %s", err, string(stats.Result))
	}
	callOK(t, h, "engine.stop", "")
}

type eventEnvelope struct {
	V    int             `json:"v"`
	Seq  uint64          `json:"seq"`
	Ts   int64           `json:"ts"`
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

func drainEvent(t *testing.T, ch <-chan eventEnvelope, timeout time.Duration) eventEnvelope {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case ev := <-ch:
		return ev
	case <-timer.C:
		t.Fatalf("timeout waiting for event")
		return eventEnvelope{}
	}
}

func TestSubscribeEventsAndUnsubscribe(t *testing.T) {
	h := newHandle(t)
	events := make(chan eventEnvelope, 128)
	if _, rc := Subscribe(h, nil); rc != -2 {
		t.Fatalf("nil callback rc=%d want -2", rc)
	}
	ticket, rc := Subscribe(h, func(payload string) {
		var env eventEnvelope
		if err := json.Unmarshal([]byte(payload), &env); err == nil {
			events <- env
		}
	})
	if rc != 0 || ticket == 0 {
		t.Fatalf("Subscribe ticket=%d rc=%d", ticket, rc)
	}
	if _, rc := Subscribe(999999, func(string) {}); rc != -1 {
		t.Fatalf("unknown handle Subscribe rc=%d", rc)
	}

	callOK(t, h, "engine.start", "{}")

	// initial engine.state starting/running with contiguous seq
	e1 := drainEvent(t, events, 5*time.Second)
	e2 := drainEvent(t, events, 5*time.Second)
	if e1.V != 1 || e1.Seq != 1 || e1.Type != "engine.state" || e2.Seq != 2 || e2.Type != "engine.state" {
		t.Fatalf("unexpected initial events: %+v %+v", e1, e2)
	}
	if e1.Ts <= 0 {
		t.Fatalf("event ts must be epoch seconds > 0: %+v", e1)
	}
	var st1, st2 struct {
		State string `json:"state"`
	}
	_ = json.Unmarshal(e1.Data, &st1)
	_ = json.Unmarshal(e2.Data, &st2)
	if st1.State != "starting" || st2.State != "running" {
		t.Fatalf("states: %q %q", st1.State, st2.State)
	}

	// settings.patch -> settings.changed on the event thread
	callOK(t, h, "settings.patch", `{"rev":0,"patch":{"maxConcurrent":5}}`)
	var changed eventEnvelope
	deadline := time.After(5 * time.Second)
	for changed.Type != "settings.changed" {
		select {
		case ev := <-events:
			changed = ev
		case <-deadline:
			t.Fatalf("timeout waiting for settings.changed")
		}
	}
	if changed.Seq != 3 || changed.V != 1 {
		t.Fatalf("settings.changed envelope: %+v", changed)
	}
	var sd struct {
		Rev     int      `json:"rev"`
		Changed []string `json:"changed"`
	}
	if err := json.Unmarshal(changed.Data, &sd); err != nil || sd.Rev != 1 || len(sd.Changed) != 1 || sd.Changed[0] != "maxConcurrent" {
		t.Fatalf("settings.changed data: %v %+v", err, sd)
	}

	if rc := Unsubscribe(h, ticket); rc != 0 {
		t.Fatalf("Unsubscribe rc=%d", rc)
	}
	if rc := Unsubscribe(h, 424242); rc != 0 {
		t.Fatalf("Unsubscribe unknown ticket rc=%d", rc)
	}
	// drain queued
	for {
		select {
		case <-events:
			continue
		default:
		}
		break
	}
	callOK(t, h, "settings.patch", `{"rev":1,"patch":{"maxConcurrent":5}}`)
	select {
	case ev := <-events:
		t.Fatalf("event received after unsubscribe: %+v", ev)
	case <-time.After(200 * time.Millisecond):
	}
	callOK(t, h, "engine.stop", "")
}

func TestConcurrentCalls(t *testing.T) {
	h := newHandle(t)
	callOK(t, h, "engine.start", "{}")
	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				out, errStr, rc := Call(h, "engine.info", "{}")
				if rc != 0 || out == "" || errStr != "" {
					errs <- fmt.Sprintf("info rc=%d out=%q err=%q", rc, out, errStr)
					return
				}
				out, errStr, rc = Call(h, "task.list", "{}")
				if rc != 0 || out == "" || errStr != "" {
					errs <- fmt.Sprintf("list rc=%d out=%q err=%q", rc, out, errStr)
					return
				}
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatalf("concurrent call failed: %s", e)
	}
	callOK(t, h, "engine.stop", "")
}
