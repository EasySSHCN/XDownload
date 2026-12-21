package enginefacade

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xdownload/xdownload/internal/core/scheduler"
)

// Options parameterizes every on-disk location of the embedded engine.  The
// mobile host passes its private filesDir here; no desktop layout is used.
type Options struct {
	DataDir  string // engine-owned state: db/tasks.json, db/settings.json
	WorkDir  string // default download/staging directory (defaults to <DataDir>/work)
	LogLevel string // debug|info|warn|error (accepted, log sink not wired yet)
	Version  string // engine.info version override
}

type subscriber struct {
	ticket uint64
	cb     func(eventJSON string)
}

// start/completed timestamps are owned by the scheduler (E-04): it persists
// them in tasks.json and exposes TaskTimes(id) as epoch seconds (nil = unset),
// so the facade reads the same source for list/get/resync and across restarts.

// Engine is the domain facade behind the C ABI.  Independent instances are
// isolated by handle in internal/engineffi.
type Engine struct {
	lifecycleMu sync.Mutex

	mu          sync.Mutex
	opts        Options
	state       string
	sched       *scheduler.Scheduler
	dataDir     string
	workDir     string
	settings    SettingsValues
	settingsRev int
	sessionSeq  uint64
	seq         uint64
	startedOnce bool
	destroyed   bool

	lastSnap    map[string]TaskSummary
	lastOrder   []string
	taskSetRev  int
	sessionDown int64
	// unresolvedSecrets holds per-task errors for ref-backed tasks whose
	// headersRef/proxyRef could not be resolved after restore (H-03). Such
	// tasks stay paused; resume retries resolution and returns the explicit
	// contract error instead of silently running without secrets.
	unresolvedSecrets map[string]*Error

	// event pump state (protected by evMu except seq/eventLog which are also
	// under mu — emitLocked is always called with mu held).
	evMu      sync.Mutex
	eventLog  []Event // retained log of the current session
	pending   []Event
	evWake    chan struct{}
	evDropped uint64
	dispStop  chan struct{}
	dispDone  chan struct{}
	now       func() time.Time

	tickStop chan struct{}
	tickDone chan struct{}

	subMu      sync.Mutex
	subs       map[uint64]subscriber
	nextTicket uint64
	subsClosed bool

	// host callback wiring (W-07 increment 1).  hostOps/hostTasks are
	// protected by mu; hostWG tracks publish workers so Destroy can wait for
	// all host callbacks to finish before returning.
	hostOps   HostOps
	hostTasks map[string]*hostTaskState
	hostWG    sync.WaitGroup

	// v2Mode flips once the v2 envelope dispatcher is used: events and task
	// summaries then carry v2 envelope version/optional fields. The legacy
	// Engine.Call path stays available for pre-S3 FFI/adapter tests.
	v2Mode atomic.Bool
}

// New creates a stopped engine bound to opts.  Settings are loaded from
// opts.DataDir when provided; otherwise defaults are held in memory.
func New(opts Options) (*Engine, error) {
	e := &Engine{
		opts:              opts,
		state:             StateStopped,
		sessionSeq:        1,
		lastSnap:          map[string]TaskSummary{},
		evWake:            make(chan struct{}, 1),
		dispStop:          make(chan struct{}),
		dispDone:          make(chan struct{}),
		now:               time.Now,
		subs:              map[uint64]subscriber{},
		hostTasks:         map[string]*hostTaskState{},
		unresolvedSecrets: map[string]*Error{},
	}
	if strings.TrimSpace(opts.DataDir) != "" {
		sv, rev, err := loadSettings(opts.DataDir)
		if err != nil {
			if ce, ok := err.(*Error); ok {
				return nil, ce
			}
			return nil, errInternal("load settings: " + err.Error())
		}
		e.settings = sv
		e.settingsRev = rev
		e.dataDir = opts.DataDir
	} else {
		e.settings = defaultSettings()
	}
	if strings.TrimSpace(opts.WorkDir) != "" {
		e.workDir = opts.WorkDir
	} else if strings.TrimSpace(opts.DataDir) != "" {
		e.workDir = filepath.Join(opts.DataDir, "work")
	}
	go e.dispatchLoop()
	return e, nil
}

// rehydrateRestoredSecrets implements the H-03 restart path. Tasks written by
// the ref-aware persist carry only headers_ref/proxy_ref (no resolved header
// or proxy plaintext); their values are resolved again through hostOps and
// injected in memory. Rows written before H-03 (plaintext without a ref) have
// the plaintext scrubbed from tasks.json and are blocked on resume with an
// explicit error (the user removes and re-adds the task with refs). A task
// whose ref fails to resolve stays paused and records the contract error for
// resume. It is called from Start before the engine enters the running state.
func (e *Engine) rehydrateRestoredSecrets(sched *scheduler.Scheduler) map[string]*Error {
	e.mu.Lock()
	ops := e.hostOps
	e.mu.Unlock()
	out := map[string]*Error{}
	if sched == nil {
		return out
	}
	scrubbed := false
	for _, t := range sched.List(nil) {
		if t == nil {
			continue
		}
		if t.HeadersRef == "" && t.ProxyRef == "" {
			if len(t.Header) > 0 || t.Proxy != "" {
				_ = sched.ScrubPersistedSecrets(t.ID)
				scrubbed = true
				out[t.ID] = errState("task secrets from an older engine version were removed from tasks.json; remove and re-add the task with headersRef/proxyRef")
			}
			continue
		}
		sec, rerr := resolveTaskSecretsWith(ops, t.HeadersRef, t.ProxyRef)
		if rerr != nil {
			out[t.ID] = rerr
			continue
		}
		hasHeader := t.HeadersRef != ""
		hasProxy := t.ProxyRef != ""
		if aerr := sched.ApplyRuntimeSecrets(t.ID, sec.headers, hasHeader, sec.proxy, hasProxy); aerr != nil {
			out[t.ID] = errInternal("restore task secrets: " + aerr.Error())
		}
	}
	if scrubbed {
		// Rotation copies of the pre-migration primary may retain the legacy
		// plaintext; drop the backup chain after the scrubbed primary is
		// flushed (flushLocked rotates the old primary into bak1).
		sched.PurgePersistedBackups()
	} else {
		// No legacy primary row was found, but older rotation backups may
		// still carry plaintext header/proxy values; strip those fields while
		// keeping the rest of each snapshot for crash recovery.
		sched.SanitizePersistedBackups()
	}
	return out
}

// retryUnresolvedSecretsLocked re-resolves ref secrets for a resumed task when
// the start-time rehydration failed (for example host ops were registered
// after engine.start or the secret was added afterwards). Legacy scrubbed
// tasks have no ref and keep returning their explicit error. Caller holds e.mu.
func (e *Engine) retryUnresolvedSecretsLocked(id string) *Error {
	if e.unresolvedSecrets == nil {
		return nil
	}
	blockedErr, blocked := e.unresolvedSecrets[id]
	if !blocked {
		return nil
	}
	var target *scheduler.Task
	for _, t := range e.sched.List(nil) {
		if t != nil && t.ID == id {
			target = t
			break
		}
	}
	if target == nil {
		delete(e.unresolvedSecrets, id)
		return nil
	}
	if target.HeadersRef == "" && target.ProxyRef == "" {
		return blockedErr
	}
	sec, rerr := resolveTaskSecretsWith(e.hostOps, target.HeadersRef, target.ProxyRef)
	if rerr != nil {
		e.unresolvedSecrets[id] = rerr
		return rerr
	}
	hasHeader := target.HeadersRef != ""
	hasProxy := target.ProxyRef != ""
	if aerr := e.sched.ApplyRuntimeSecrets(id, sec.headers, hasHeader, sec.proxy, hasProxy); aerr != nil {
		ce := errInternal("resume task secrets: " + aerr.Error())
		e.unresolvedSecrets[id] = ce
		return ce
	}
	delete(e.unresolvedSecrets, id)
	return nil
}

func (e *Engine) version() string {
	if v := strings.TrimSpace(e.opts.Version); v != "" {
		return v
	}
	return DefaultVersion
}

// Caps advertises the implemented contract surface of this increment.  The
// mobile-disabled capabilities (exec/yt-dlp/webhook/update/RPC server) are
// intentionally absent.
func Caps() []string {
	return []string{
		"http",
		"hls",
		"task.add", "task.list", "task.get", "task.action",
		"settings.get", "settings.patch",
		"queue.stats", "events.resync", "events.subscribe",
		"storage:private",
	}
}

// Info returns the legacy engine.info result (v1) used by the pre-S3 C ABI
// path. The v2 envelope dispatcher uses InfoV2.
func (e *Engine) Info() EngineInfoResult {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.infoLocked(ContractVersion, MinClientVersion, Caps())
}

// InfoV2 returns the v2 engine.info result (contractVersion/minClientVersion=2).
func (e *Engine) InfoV2() EngineInfoResult {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.infoLocked(ContractVersionV2, MinClientVersionV2, CapsV2())
}

func (e *Engine) infoLocked(contractV, minClient int, caps []string) EngineInfoResult {
	if e.hostOps != nil {
		caps = append(append([]string(nil), caps...), "storage:host")
	}
	return EngineInfoResult{
		Version:          e.version(),
		Abi:              ABIVersion,
		Caps:             caps,
		SessionSeq:       e.sessionSeq,
		ContractVersion:  contractV,
		MinClientVersion: minClient,
	}
}

// CapsV2 advertises the complete v2 surface (v1 caps + v2 additions).
func CapsV2() []string {
	return append(Caps(),
		"bt", "magnet", "ftp",
		"task.selectFiles", "task.update", "task.reorder",
		"task.action:retry", "task.get:detail", "limit:task", "url.probe",
	)
}

// State returns the current engine state (starting/running/stopping/stopped).
func (e *Engine) State() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state
}

type startParams struct {
	DataDir  string                     `json:"dataDir"`
	WorkDir  string                     `json:"workDir"`
	LogLevel string                     `json:"logLevel"`
	Flags    map[string]json.RawMessage `json:"flags"`
}

type stopParams struct {
	Flush *bool `json:"flush"`
}

// Start implements engine.start (idempotent while running).  It creates the
// existing scheduler on <dataDir>/db and points default downloads at workDir.
func (e *Engine) Start(raw json.RawMessage) (EngineStartResult, *Error) {
	var p startParams
	if err := unmarshalParams(raw, &p); err != nil {
		return EngineStartResult{}, err
	}
	if p.LogLevel != "" && !validSet(p.LogLevel, "debug", "info", "warn", "error") {
		return EngineStartResult{}, errInvalid("logLevel must be debug|info|warn|error")
	}

	e.lifecycleMu.Lock()
	defer e.lifecycleMu.Unlock()

	e.mu.Lock()
	if e.destroyed {
		e.mu.Unlock()
		return EngineStartResult{}, errState("engine destroyed")
	}
	if e.state == StateRunning || e.state == StateStarting {
		e.mu.Unlock()
		return EngineStartResult{State: StateRunning}, nil
	}
	if e.state == StateStopping {
		e.mu.Unlock()
		return EngineStartResult{}, errState("engine stopping")
	}
	dataDir := strings.TrimSpace(p.DataDir)
	if dataDir == "" {
		dataDir = strings.TrimSpace(e.opts.DataDir)
	}
	if dataDir == "" {
		e.mu.Unlock()
		return EngineStartResult{}, errInvalid("dataDir required")
	}
	workDir := strings.TrimSpace(p.WorkDir)
	if workDir == "" {
		workDir = strings.TrimSpace(e.opts.WorkDir)
	}
	if workDir == "" {
		workDir = filepath.Join(dataDir, "work")
	}
	e.mu.Unlock()

	sv, rev, err := loadSettings(dataDir)
	if err != nil {
		if ce, ok := err.(*Error); ok {
			return EngineStartResult{}, ce
		}
		return EngineStartResult{}, errInternal("load settings: " + err.Error())
	}
	sched, err2 := scheduler.NewWithCfg(dataDir, sv.MaxConcurrent, nil, "")
	if err2 != nil {
		return EngineStartResult{}, errInternal("scheduler start: " + err2.Error())
	}
	// Existing scheduler: DirOverride is the default target directory for
	// tasks without an explicit dir; we point it at the injected workDir.
	sched.DirOverride = workDir
	sched.ApplyLimitsBps(sv.GlobalLimitBps, 0)
	// E-04: settings.connectionsPerTask is the default per-task connection
	// cap; tasks without options.connections (or restored rows with 0) use it.
	sched.SetDefaultConnections(sv.ConnectionsPerTask)

	// H-03: tasks restored from tasks.json never carry ref-derived header /
	// proxy plaintext; resolve their refs again through hostOps so a new
	// process can continue them. Unresolvable tasks stay paused with an
	// explicit error returned on resume.
	restoredUnresolved := e.rehydrateRestoredSecrets(sched)

	e.mu.Lock()
	if e.destroyed || e.state != StateStopped {
		e.mu.Unlock()
		sched.Shutdown()
		return EngineStartResult{}, errState("engine state changed during start")
	}
	if e.startedOnce {
		e.sessionSeq++
	} else {
		e.startedOnce = true
		if e.sessionSeq == 0 {
			e.sessionSeq = 1
		}
	}
	e.seq = 0
	e.eventLog = nil
	e.lastSnap = map[string]TaskSummary{}
	e.lastOrder = nil
	e.taskSetRev = 0
	e.sessionDown = 0
	e.unresolvedSecrets = restoredUnresolved
	e.settings = sv
	e.settingsRev = rev
	e.sched = sched
	e.dataDir = dataDir
	e.workDir = workDir
	e.opts.DataDir = dataDir
	e.opts.WorkDir = workDir
	if p.LogLevel != "" {
		e.opts.LogLevel = p.LogLevel
	}
	e.state = StateStarting
	e.emitLocked("engine.state", engineStateEventData{State: StateStarting}, false)
	e.state = StateRunning
	e.emitLocked("engine.state", engineStateEventData{State: StateRunning}, false)
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	e.tickStop = stopCh
	e.tickDone = doneCh
	go e.tickLoop(sched, stopCh, doneCh)
	// Restored tasks are surfaced as first snapshots (not counted as
	// session traffic).
	e.observeLocked(true, false)
	e.mu.Unlock()
	return EngineStartResult{State: StateRunning}, nil
}

// Stop implements engine.stop (idempotent).  The scheduler always flushes at
// shutdown; params.flush=false is recorded as not supported by a split API.
func (e *Engine) Stop(raw json.RawMessage) (EngineStopResult, *Error) {
	var p stopParams
	if err := unmarshalParams(raw, &p); err != nil {
		return EngineStopResult{}, err
	}
	e.lifecycleMu.Lock()
	defer e.lifecycleMu.Unlock()
	return e.stopLocked()
}

func (e *Engine) stopLocked() (EngineStopResult, *Error) {
	e.mu.Lock()
	if e.destroyed {
		e.mu.Unlock()
		return EngineStopResult{State: StateStopped}, nil
	}
	if e.state == StateStopped || e.state == StateStopping {
		e.mu.Unlock()
		return EngineStopResult{State: StateStopped}, nil
	}
	e.state = StateStopping
	e.emitLocked("engine.state", engineStateEventData{State: StateStopping}, false)
	stopCh, doneCh, sched := e.tickStop, e.tickDone, e.sched
	e.tickStop, e.tickDone = nil, nil
	e.mu.Unlock()

	if stopCh != nil {
		close(stopCh)
		<-doneCh
	}
	if sched != nil {
		sched.Shutdown()
	}

	e.mu.Lock()
	e.sched = nil
	e.state = StateStopped
	e.emitLocked("engine.state", engineStateEventData{State: StateStopped}, false)
	e.mu.Unlock()
	return EngineStopResult{State: StateStopped}, nil
}

// Call routes a contract method.  It is safe for concurrent use and returns
// either a contract result object or a contract *Error.
func (e *Engine) Call(method string, params json.RawMessage) (any, *Error) {
	method = strings.TrimSpace(method)
	if method == "" {
		return nil, errInvalid("missing method")
	}
	if len(params) > 0 {
		t := bytes.TrimSpace(params)
		if len(t) > 0 && t[0] != '{' && !bytes.Equal(t, []byte("null")) {
			return nil, errInvalid("params must be a JSON object")
		}
	}
	e.mu.Lock()
	destroyed := e.destroyed
	e.mu.Unlock()
	if destroyed {
		return nil, errState("engine destroyed")
	}

	switch method {
	case "engine.info":
		var dummy struct{}
		if err := unmarshalParams(params, &dummy); err != nil {
			return nil, err
		}
		return e.Info(), nil
	case "engine.start":
		return e.Start(params)
	case "engine.stop":
		return e.Stop(params)
	case "task.add":
		return e.handleTaskAdd(params)
	case "task.list":
		return e.handleTaskList(params)
	case "task.get":
		return e.handleTaskGet(params)
	case "task.action":
		return e.handleTaskAction(params)
	case "settings.get":
		return e.handleSettingsGet(params)
	case "settings.patch":
		return e.handleSettingsPatch(params)
	case "queue.stats":
		var dummy struct{}
		if err := unmarshalParams(params, &dummy); err != nil {
			return nil, err
		}
		return e.handleQueueStats(), nil
	case "events.resync":
		return e.handleEventsResync(params)
	case "url.probe":
		// R-S5-1（2026-12-21）：Android 壳经 xd_call 两参旧路径调用（EngineService
		// binder call → Engine.Call），v2 信封路径（空 method + 完整信封）未被
		// Android 使用，导致 v2-only 的 url.probe 报 unknown method。在旧分发点
		// 补路由（只读探查，结果与 v2 信封路径同形；不翻转 v2Mode，v1 事件形状
		// 保持零差异）。task.update/selectFiles/reorder 不在本次缺陷范围。
		return e.handleUrlProbe(params)
	default:
		return nil, errInvalid("unknown method: " + method)
	}
}

func (e *Engine) handleQueueStats() QueueStats {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sched != nil && e.state == StateRunning {
		e.observeLocked(true, true)
	}
	return e.statsLocked()
}

// Destroy stops the engine, drains pending events to current subscribers and
// releases the event pump.  Idempotent.
func (e *Engine) Destroy() {
	e.lifecycleMu.Lock()
	e.mu.Lock()
	if e.destroyed {
		e.mu.Unlock()
		e.lifecycleMu.Unlock()
		return
	}
	e.mu.Unlock()
	_, _ = e.stopLocked()
	// Abort host entries still open and wait for in-flight publish workers so
	// no host callback runs after Destroy returns.
	e.mu.Lock()
	for _, ht := range e.hostTasks {
		e.abortOpenHostLocked(ht)
	}
	e.mu.Unlock()
	e.hostWG.Wait()
	e.mu.Lock()
	e.destroyed = true
	e.mu.Unlock()
	e.lifecycleMu.Unlock()

	e.subMu.Lock()
	e.subsClosed = true
	e.subMu.Unlock()
	close(e.dispStop)
	<-e.dispDone

	e.subMu.Lock()
	e.subs = map[uint64]subscriber{}
	e.subMu.Unlock()
}

func (e *Engine) tickLoop(sched *scheduler.Scheduler, stop, done chan struct{}) {
	defer close(done)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	lastProgress := time.Now()
	for {
		select {
		case <-stop:
			return
		case now := <-ticker.C:
			force := now.Sub(lastProgress) >= time.Second
			e.mu.Lock()
			if e.sched == sched && e.state == StateRunning {
				e.observeLocked(force, true)
				if force {
					st := e.statsLocked()
					if st.Active > 0 || st.Waiting > 0 {
						e.emitLocked("queue.stats", st, true)
					}
					lastProgress = now
				}
			}
			e.mu.Unlock()
		}
	}
}

// observeLocked diffs the scheduler task set against the last emitted
// snapshots and emits task.upsert / task.notify / task.removed events.
// When force is false only state-field changes are emitted (progress waits
// for the 1s tick).  countNew controls whether newly seen bytes count toward
// sessionDown (false for tasks restored at engine.start).
func (e *Engine) observeLocked(force bool, countNew bool) {
	if e.sched == nil {
		return
	}
	list := e.sched.List(nil)
	cur := make(map[string]TaskSummary, len(list))
	order := make([]string, 0, len(list))
	for _, t := range list {
		if t == nil {
			continue
		}
		if _, dup := cur[t.ID]; dup {
			continue
		}
		s := e.summaryLocked(t)
		cur[s.ID] = s
		order = append(order, s.ID)
	}
	e.lastOrder = order

	for _, id := range order {
		c := cur[id]
		prev, existed := e.lastSnap[id]
		if !existed {
			c.Rev = 1
			e.lastSnap[id] = c
			e.taskSetRev++
			changedFields := allTaskFields()
			if e.v2Mode.Load() {
				changedFields = allTaskFieldsV2()
			}
			e.emitLocked("task.upsert", taskUpsertEventData{Task: c, Changed: changedFields}, false)
			continue
		}
		fields := diffSummary(prev, c)
		if len(fields) == 0 {
			continue
		}
		if !force && !containsField(fields, "state") {
			continue
		}
		c.Rev = prev.Rev + 1
		e.lastSnap[id] = c
		e.taskSetRev++
		if countNew {
			if delta := c.CompletedBytes - prev.CompletedBytes; delta > 0 {
				e.sessionDown += delta
			}
		}
		droppable := !containsField(fields, "state") && !containsField(fields, "error")
		e.emitLocked("task.upsert", taskUpsertEventData{Task: c, Changed: fields}, droppable)
		if prev.State != c.State {
			switch c.State {
			case TaskCompleted:
				e.emitLocked("task.notify", taskNotifyEventData{ID: id, Kind: "completed"}, false)
			case TaskFailed:
				// S5 裁定②：task.notify failed 补 v2 error code（errors.v2 20 码内）。
				// failed 摘要的 Error 必非 nil（buildSummaryLocked: TaskFailed →
				// E_CHECKSUM_MISMATCH | E_INTERNAL），Code 缺席兜底 E_INTERNAL。
				failedCode := ErrInternal
				if c.Error != nil && c.Error.Code != "" {
					failedCode = c.Error.Code
				}
				e.emitLocked("task.notify", taskNotifyEventData{ID: id, Kind: "failed", Code: &failedCode}, false)
			}
		}
	}

	// Host-backed tasks: publish/finalise once the scheduler reaches a
	// terminal state (completed -> commit=true, failed -> commit=false).
	for _, id := range order {
		ht := e.hostTasks[id]
		if ht == nil || ht.phase != hostPhaseOpen {
			continue
		}
		switch cur[id].State {
		case TaskCompleted:
			e.startHostPublishLocked(ht, true)
		case TaskFailed:
			e.startHostPublishLocked(ht, false)
		}
	}

	var removed []string
	for id := range e.lastSnap {
		if _, ok := cur[id]; !ok {
			removed = append(removed, id)
		}
	}
	sort.Strings(removed)
	for _, id := range removed {
		delete(e.lastSnap, id)
		e.taskSetRev++
		e.emitLocked("task.removed", taskRemovedEventData{ID: id}, false)
	}
}

func mapTaskState(st scheduler.TaskState) string {
	switch st {
	case scheduler.StateWaiting:
		return TaskWaiting
	case scheduler.StateProbing:
		return TaskConnecting
	case scheduler.StateRunning:
		return TaskDownloading
	case scheduler.StateMerging:
		return TaskVerifying
	case scheduler.StatePaused:
		return TaskPaused
	case scheduler.StateError:
		return TaskFailed
	case scheduler.StateDone:
		return TaskCompleted
	default:
		return TaskFailed
	}
}

func taskKind(t *scheduler.Task) string {
	if t.Kind == scheduler.KindHLS {
		return KindHLS
	}
	if len(t.URIs) > 0 {
		u := strings.ToLower(t.URIs[0])
		switch {
		case strings.HasPrefix(u, "magnet:"):
			return KindMagnet
		case strings.HasPrefix(u, "ftp://") || strings.HasPrefix(u, "ftps://"):
			return KindFTP
		}
	}
	return KindHTTP
}

func (e *Engine) summaryLocked(t *scheduler.Task) TaskSummary {
	st := mapTaskState(t.State)
	s := TaskSummary{
		ID:             t.ID,
		Kind:           taskKind(t),
		State:          st,
		Name:           t.Out,
		CompletedBytes: maxInt64(t.Done, 0),
		SpeedBps:       maxInt64(t.Speed, 0),
		TargetRef:      PrivateStorageRef,
		RelPath:        t.Out,
		CreatedAt:      t.Created().Unix(),
	}
	if s.Name == "" {
		s.Name = t.ID
	}
	if s.CreatedAt < 0 {
		s.CreatedAt = 0
	}
	if t.Total > 0 {
		v := t.Total
		s.TotalBytes = &v
	}
	// ETA only while actively downloading with a known total and speed.
	if st == TaskDownloading && s.TotalBytes != nil && s.SpeedBps > 0 {
		if *s.TotalBytes > s.CompletedBytes {
			v := (*s.TotalBytes - s.CompletedBytes) / s.SpeedBps
			s.EtaSec = &v
		} else {
			zero := int64(0)
			s.EtaSec = &zero
		}
	}
	// W-13 v2 LEAD 裁定③ 2026-12-20: TaskSummary.connections keeps the v1
	// integer semantic but reports the *configured* per-task connection cap
	// (config limit, not the live connection count; live connections live in
	// TaskDetail.connectionList). Clients must not conflate the two.
	if e.sched != nil {
		s.Connections = e.sched.TaskConnectionsCap(t)
	}
	if e.workDir != "" && t.Dir != "" {
		if rel, err := filepath.Rel(e.workDir, t.Dir); err == nil {
			rel = filepath.ToSlash(rel)
			if rel != "." && rel != ".." && !strings.HasPrefix(rel, "../") && !filepath.IsAbs(rel) {
				if t.Out != "" {
					s.RelPath = rel + "/" + t.Out
				} else {
					s.RelPath = rel
				}
			}
		}
	}
	if e.v2Mode.Load() {
		limit := t.LimitBps
		s.LimitBps = &limit
		if e.sched != nil {
			if _, eff, ok := e.sched.TaskLimitBps(t.ID); ok && eff > 0 {
				s.EffectiveLimitBps = &eff
			}
		}
		if t.ChecksumAlgo != "" && t.ChecksumExpected != "" {
			cs := &ChecksumStatus{
				Algo:     t.ChecksumAlgo,
				Expected: t.ChecksumExpected,
				Status:   t.ChecksumStatus,
			}
			if cs.Status == "" {
				cs.Status = "pending"
			}
			if t.ChecksumActual != "" {
				actual := t.ChecksumActual
				cs.Actual = &actual
			}
			if cs.Status == "skipped" {
				cs.Reason = t.ChecksumReason
			}
			s.Checksum = cs
		}
		if s.Kind == KindMagnet || s.Kind == KindBT {
			ms := t.MetadataState
			if ms == "" {
				if t.State == scheduler.StateError {
					ms = "failed"
				} else {
					ms = "fetching"
				}
			}
			s.MetadataState = ms
		}
	}
	if st == TaskFailed {
		// W-19 r5（LEAD 裁定 2026-12-21，第 3 次修复）：scheduler 探测全失败终态
		// （scheduler.go:1692 "probe failed on all N uri(s)"）必须映射
		// E_PROBE_FAILED（errors.v2 20 码内，retryable=true）。**去 v2Mode 门控**：
		// J4R2 真机实证 Android 壳经两参 Engine.Call（EngineService.kt:113 →
		// engineffi → facade.go Call），v2Mode 从不翻转（w13_v2.go:863 仅
		// CallEnvelope 翻转），r3 的 v2Mode 门控分支在真机恒走 else → E_INTERNAL。
		// 分类在源头不随信封版本漂移；v1 契约 18 码冻结不覆盖任务终态 code 语义
		// （contract-check v1 基线复跑为准）。checksum-mismatch 分支保持 v2 门控不动。
		if e.v2Mode.Load() && t.ChecksumStatus == "mismatch" {
			s.Error = &Error{Code: ErrChecksumMismatch, Retryable: false, Detail: t.ErrMsg}
		} else if strings.HasPrefix(t.ErrMsg, "probe failed on all ") {
			s.Error = &Error{Code: ErrProbeFailed, Retryable: defaultRetryable(ErrProbeFailed), Detail: t.ErrMsg}
		} else {
			s.Error = &Error{Code: ErrInternal, Retryable: true, Detail: t.ErrMsg}
		}
	}
	if ht := e.hostTasks[t.ID]; ht != nil {
		s.TargetRef = ht.targetRef
		s.RelPath = ht.relPath
	}
	// E-04: startedAt/completedAt are the scheduler's persisted task times
	// (same source for list/get/resync and after a restart; nil = unset).
	if e.sched != nil {
		startedAt, completedAt := e.sched.TaskTimes(t.ID)
		s.StartedAt = startedAt
		s.CompletedAt = completedAt
	}
	return s
}

func maxInt64(v, min int64) int64 {
	if v < min {
		return min
	}
	return v
}

func int64PtrEqual(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func errEqual(a, b *Error) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Code == b.Code && a.Retryable == b.Retryable && a.Detail == b.Detail
}

// diffSummary returns TaskSummary field names that differ, in schema order.
func diffSummary(a, b TaskSummary) []string {
	var out []string
	add := func(cond bool, name string) {
		if cond {
			out = append(out, name)
		}
	}
	add(a.ID != b.ID, "id")
	add(a.Kind != b.Kind, "kind")
	add(a.State != b.State, "state")
	add(a.Name != b.Name, "name")
	add(!int64PtrEqual(a.TotalBytes, b.TotalBytes), "totalBytes")
	add(a.CompletedBytes != b.CompletedBytes, "completedBytes")
	add(a.SpeedBps != b.SpeedBps, "speedBps")
	add(!int64PtrEqual(a.EtaSec, b.EtaSec), "etaSec")
	add(a.Connections != b.Connections, "connections")
	add(a.TargetRef != b.TargetRef, "targetRef")
	add(a.RelPath != b.RelPath, "relPath")
	add(!errEqual(a.Error, b.Error), "error")
	add(a.CreatedAt != b.CreatedAt, "createdAt")
	add(!int64PtrEqual(a.StartedAt, b.StartedAt), "startedAt")
	add(!int64PtrEqual(a.CompletedAt, b.CompletedAt), "completedAt")
	add(!int64PtrEqual(a.LimitBps, b.LimitBps), "limitBps")
	add(!int64PtrEqual(a.EffectiveLimitBps, b.EffectiveLimitBps), "effectiveLimitBps")
	add(!checksumEqual(a.Checksum, b.Checksum), "checksum")
	add(a.MetadataState != b.MetadataState, "metadataState")
	return out
}

func checksumEqual(a, b *ChecksumStatus) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Algo == b.Algo && a.Expected == b.Expected &&
		a.Status == b.Status && a.Reason == b.Reason &&
		stringPtrEqual(a.Actual, b.Actual)
}

func stringPtrEqual(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func unmarshalParams(raw json.RawMessage, v any) *Error {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || bytes.Equal(t, []byte("null")) {
		return nil
	}
	if t[0] != '{' {
		return errInvalid("params must be a JSON object")
	}
	if err := json.Unmarshal(t, v); err != nil {
		return errInvalid("invalid params: " + err.Error())
	}
	return nil
}

// errIsNotFound reports whether a scheduler error is a missing-task error.
func errIsNotFound(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, errTaskNotFound) || strings.Contains(err.Error(), "not found")
}

var errTaskNotFound = errors.New("task not found")
