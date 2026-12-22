package enginefacade

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/xdownload/xdownload/internal/core/hls"
	"github.com/xdownload/xdownload/internal/core/scheduler"
)

type taskAddURL struct {
	URL  string `json:"url"`
	Kind string `json:"kind"`
}

type taskAddOptions struct {
	TargetRef     string          `json:"targetRef"`
	RelDir        string          `json:"relDir"`
	FileName      string          `json:"fileName"`
	HeadersRef    string          `json:"headersRef"`
	ProxyRef      string          `json:"proxyRef"`
	Checksum      json.RawMessage `json:"checksum"`
	Conflict      string          `json:"conflict"`
	StartPaused   bool            `json:"startPaused"`
	Connections   *int            `json:"connections"`
	LimitBps      *int64          `json:"limitBps"`
	SelectedFiles []int           `json:"selectedFiles"`
}

type taskAddParams struct {
	URLs    []taskAddURL    `json:"urls"`
	Options *taskAddOptions `json:"options"`
}

func (e *Engine) handleTaskAdd(raw json.RawMessage) (any, *Error) {
	return e.handleTaskAddMode(raw, false)
}

func (e *Engine) handleTaskAddV2(raw json.RawMessage) (any, *Error) {
	return e.handleTaskAddMode(raw, true)
}

func (e *Engine) handleTaskAddMode(raw json.RawMessage, v2 bool) (any, *Error) {
	var p taskAddParams
	if err := unmarshalParams(raw, &p); err != nil {
		return nil, err
	}
	if len(p.URLs) == 0 {
		return nil, errInvalid("urls must contain at least one entry")
	}
	// Normalize URL kinds in v2 (magnet:/ftp: inferred when kind is omitted).
	for i := range p.URLs {
		u := &p.URLs[i]
		if strings.TrimSpace(u.URL) == "" {
			return nil, errInvalid(fmt.Sprintf("urls[%d].url is empty", i))
		}
		if u.Kind != "" && !validSet(u.Kind, KindHTTP, KindFTP, KindHLS, KindBT, KindMagnet) {
			return nil, errInvalid(fmt.Sprintf("urls[%d].kind invalid", i))
		}
		if v2 {
			if u.Kind == "" {
				u.Kind = inferURLKind(u.URL)
			}
			if err := validateV2URLKind(u.URL, u.Kind); err != nil {
				return nil, errInvalid(fmt.Sprintf("urls[%d]: %s", i, err.Error()))
			}
		} else {
			if u.Kind != "" && u.Kind != KindHTTP && u.Kind != KindHLS {
				return nil, errUnsupported("kind " + u.Kind + " is not enabled yet")
			}
			if !isHTTPURL(u.URL) {
				return nil, errUnsupported("only http(s) URLs are enabled")
			}
		}
	}

	opts := taskAddOptions{}
	if p.Options != nil {
		opts = *p.Options
	}
	explicitRelDir := ""
	if opts.RelDir != "" {
		clean, ok := cleanRelDir(opts.RelDir)
		if !ok {
			return nil, errInvalid("relDir must be a relative path without ..")
		}
		explicitRelDir = clean
	}
	if !validFileName(opts.FileName) {
		return nil, errInvalid("fileName must not contain path separators or ..")
	}
	// ChecksumSpec (frozen v1): {algo: md5|sha1|sha256|sha512, expected: hex}.
	// The expected digest is validated/normalised here; the scheduler verifies
	// the finished file before the task can reach completed.
	checksumAlgo, checksumExpected := "", ""
	if raw := bytes.TrimSpace(opts.Checksum); len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		var cs struct {
			Algo     string `json:"algo"`
			Expected string `json:"expected"`
		}
		if uerr := json.Unmarshal(raw, &cs); uerr != nil {
			return nil, errInvalid("checksum must be an object with algo and expected")
		}
		a := strings.ToLower(strings.TrimSpace(cs.Algo))
		w := strings.ToLower(strings.TrimSpace(cs.Expected))
		if !validSet(a, "md5", "sha1", "sha256", "sha512") {
			return nil, errInvalid("checksum.algo must be md5|sha1|sha256|sha512")
		}
		if !validChecksumHex(a, w) {
			return nil, errInvalid("checksum.expected must be hex with the digest length for " + a)
		}
		checksumAlgo, checksumExpected = a, w
	}
	if opts.Conflict != "" && !validSet(opts.Conflict, "ask", "overwrite", "rename", "skip") {
		return nil, errInvalid("conflict must be ask|overwrite|rename|skip")
	}
	connections := 0
	if opts.Connections != nil {
		if *opts.Connections < 1 || *opts.Connections > 64 {
			return nil, errInvalid("connections must be 1..64")
		}
		connections = *opts.Connections
	}
	limitBps := int64(0)
	if opts.LimitBps != nil {
		if !v2 {
			return nil, errInvalid("limitBps requires contract v2")
		}
		if *opts.LimitBps < 0 {
			return nil, errInvalid("limitBps must be >= 0")
		}
		limitBps = *opts.LimitBps
	}
	var selectedFiles []int
	if opts.SelectedFiles != nil {
		if !v2 {
			return nil, errInvalid("selectedFiles requires contract v2")
		}
		if len(p.URLs) != 1 || (p.URLs[0].Kind != KindMagnet && p.URLs[0].Kind != KindBT) {
			return nil, errInvalid("selectedFiles is only valid for a single bt/magnet task")
		}
		sel, serr := validateSelectedFiles(opts.SelectedFiles)
		if serr != nil {
			return nil, errInvalid(serr.Error())
		}
		selectedFiles = sel
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sched == nil || e.state != StateRunning {
		return nil, errState("engine not running")
	}
	// defaultRelDir applies when task.add omits relDir; it is re-read on every
	// add, so a settings.patch affects the next add without touching tasks
	// that are already running.
	relDir := explicitRelDir
	if relDir == "" {
		clean, ok := cleanRelDir(e.settings.DefaultRelDir)
		if !ok {
			return nil, errInvalid("settings defaultRelDir is invalid")
		}
		relDir = clean
	}

	baseWorkDir := e.workDir
	if baseWorkDir == "" {
		baseWorkDir = filepath.Join(e.dataDir, "work")
	}
	dir := baseWorkDir
	if relDir != "" {
		dir = filepath.Join(dir, relDir)
	}

	targetRef := strings.TrimSpace(opts.TargetRef)
	if targetRef == "" {
		targetRef = e.settings.DefaultTargetRef
		if targetRef == "" {
			targetRef = PrivateStorageRef
		}
	}
	if targetRef != PrivateStorageRef && e.hostOps == nil {
		return nil, errUnsupported("non-private targetRef requires host storage callbacks (xd_host_ops)")
	}

	// Effective conflict policy: task-level option overrides settings.
	effectivePolicy := opts.Conflict
	if effectivePolicy == "" {
		effectivePolicy = e.settings.Conflict
	}
	// Host targets have no engine-side rename/overwrite/skip view of the
	// target entry (the host callback owns open_write).  conflict=ask therefore
	// fails explicitly instead of silently reusing/overwriting a same-name
	// entry; rename/overwrite/skip keep the host open_write behavior.
	if targetRef != PrivateStorageRef && effectivePolicy == "ask" {
		return nil, errUnsupported("host target conflict=ask requires host-side conflict resolution")
	}

	// Conflict policy preflight covers private targets only (host targets are
	// resolved by the host storage callbacks, W-07).  Names are resolved
	// before any task/file is created so skip/ask failures leave no partial
	// task behind.
	effectiveNames := make([]string, len(p.URLs))
	for i := range p.URLs {
		effectiveNames[i] = opts.FileName
	}
	var overwriteRemovals []string
	if targetRef == PrivateStorageRef {
		policy := effectivePolicy
		planned := map[string]bool{}
		for i, u := range p.URLs {
			name := opts.FileName
			if name == "" {
				name = privateTaskName(u.URL, u.Kind)
			}
			if name == "" {
				// The scheduler also derives an empty name here; leave it to
				// the existing behavior without a conflict decision.
				continue
			}
			path := filepath.Join(dir, name)
			onDisk, oerr := pathOccupied(path)
			if oerr != nil {
				return nil, errInternal("conflict check: " + oerr.Error())
			}
			byTask := e.taskUsesPathLocked(dir, name)
			key := filepath.Clean(path)
			switch policy {
			case "rename":
				if onDisk || byTask || planned[key] {
					resolved, rerr := e.uniqueTaskNameLocked(dir, name, planned)
					if rerr != nil {
						return nil, rerr
					}
					name = resolved
					path = filepath.Join(dir, name)
					key = filepath.Clean(path)
				}
				effectiveNames[i] = name
				planned[key] = true
			case "overwrite":
				if byTask || planned[key] {
					return nil, errConflict("destination is in use by another task: " + filepath.ToSlash(filepath.Join(relDir, name)))
				}
				if onDisk {
					overwriteRemovals = append(overwriteRemovals, path)
				}
				planned[key] = true
			case "ask":
				// Plan A (zero contract change): an existing destination under
				// conflict=ask returns E_CONFLICT with an E04_ASK diagnostic
				// marker in detail.  Nothing is written, renamed or created;
				// the caller re-submits with an explicit conflict choice.
				if onDisk || byTask || planned[key] {
					reason := "duplicate_in_batch"
					if onDisk {
						reason = "on_disk"
					} else if byTask {
						reason = "in_use_by_task"
					}
					return nil, errConflict(fmt.Sprintf("E04_ASK rel_path=%s reason=%s",
						filepath.ToSlash(filepath.Join(relDir, name)), reason))
				}
				planned[key] = true
			case "skip":
				if onDisk || byTask || planned[key] {
					return nil, errConflict("destination already exists: " + filepath.ToSlash(filepath.Join(relDir, name)))
				}
				planned[key] = true
			default:
				return nil, errInvalid("conflict must be ask|overwrite|rename|skip")
			}
		}
	}

	secrets, serr := e.resolveTaskSecrets(opts.HeadersRef, opts.ProxyRef)
	if serr != nil {
		return nil, serr
	}

	// overwrite: remove the existing files before the scheduler writes the
	// new content (segmenter.Download truncates its destination anyway; an
	// explicit removal also avoids stale content when a new task fails early).
	for _, path := range overwriteRemovals {
		info, lerr := os.Lstat(path)
		if lerr != nil {
			if os.IsNotExist(lerr) {
				continue
			}
			return nil, errInternal("overwrite: stat existing file: " + lerr.Error())
		}
		if info.IsDir() {
			return nil, errInvalid("overwrite target is a directory: " + filepath.Base(path))
		}
		if rerr := os.Remove(path); rerr != nil && !os.IsNotExist(rerr) {
			return nil, errInternal("overwrite: remove existing file: " + rerr.Error())
		}
	}

	tasks := make([]TaskAddItem, 0, len(p.URLs))
	var hostCreated []string
	rollbackHost := func() {
		for _, id := range hostCreated {
			if ht := e.hostTasks[id]; ht != nil {
				e.abortOpenHostLocked(ht)
				delete(e.hostTasks, id)
			}
			_ = e.sched.Remove(id)
		}
	}
	for idx, u := range p.URLs {
		taskDir := dir
		name := effectiveNames[idx]
		var ht *hostTaskState
		// S2b2: BT/magnet tasks on host targets publish a whole directory
		// (per-file open_write at completion); no fd is opened at task.add.
		btHost := targetRef != PrivateStorageRef && (u.Kind == KindMagnet || u.Kind == KindBT)
		if targetRef != PrivateStorageRef {
			if btHost {
				// BT 任务在宿主目标下以 relPath 目录容器发布：summary.RelPath
				// 稳定为 relDir/<name>/，实际文件为 relDir/<name>/<种子相对路径>。
				// fileName 为空时沿用私有目标的 BT 命名口径（download.bt）。
				name = opts.FileName
				if name == "" {
					name = privateTaskName(u.URL, u.Kind)
				}
				taskDir = filepath.Join(baseWorkDir, ".host-stage", randomStageID())
				ht = &hostTaskState{
					ops:        e.hostOps,
					targetRef:  targetRef,
					relPath:    hostRelPath(relDir, name),
					phase:      hostPhaseOpen,
					dirPublish: true,
				}
			} else {
				// Host targets keep the W-07 naming behavior; conflict policy is
				// not applied to host rel_path in this increment.
				name = opts.FileName
				if name == "" {
					if u.Kind == KindHLS || hls.IsM3U8URI(u.URL) {
						name = hls.OutputName(u.URL, "")
					} else {
						name = deriveFileName(u.URL)
					}
				}
				relPath := hostRelPath(relDir, name)
				fd, oerr := e.hostOps.OpenWrite(targetRef, relPath, 0)
				if oerr != nil || fd < 0 {
					rollbackHost()
					if oerr == nil {
						oerr = NewError(ErrInternal, "open_write returned an invalid fd")
					}
					return nil, mapHostErr("open_write", oerr, ErrInternal)
				}
				// Private staging directory: the existing scheduler/segmenter open
				// destinations by path, so the host target receives the finished
				// file through the host-owned fd at completion (publishHostTask).
				taskDir = filepath.Join(baseWorkDir, ".host-stage", randomStageID())
				ht = &hostTaskState{
					ops:       e.hostOps,
					targetRef: targetRef,
					relPath:   relPath,
					fd:        fd,
					phase:     hostPhaseOpen,
				}
			}
		}
		// H-03: pass the (non-secret) refs so the scheduler persists only the
		// refs and never the resolved header/proxy plaintext in tasks.json.
		// W-13: explicit kind=hls (or a .m3u8 playlist URL) routes to the HLS
		// lifecycle; checksum fields (frozen v1 ChecksumSpec) are verified by
		// the scheduler before a task reaches completed.
		schedOpts := scheduler.TaskOpts{
			Header:           secrets.headers,
			HeadersRef:       strings.TrimSpace(opts.HeadersRef),
			ProxyRef:         strings.TrimSpace(opts.ProxyRef),
			Connections:      connections,
			ChecksumAlgo:     checksumAlgo,
			ChecksumExpected: checksumExpected,
			LimitBps:         limitBps,
			SelectedFiles:    selectedFiles,
			NoAutoStart:      v2,
		}
		var t *scheduler.Task
		var err error
		if u.Kind == KindHLS || hls.IsM3U8URI(u.URL) {
			t, err = e.sched.AddHLSOpts([]string{u.URL}, taskDir, name, schedOpts)
		} else {
			t, err = e.sched.AddURIOpts([]string{u.URL}, taskDir, name, schedOpts)
		}
		if err != nil {
			if ht != nil {
				e.abortOpenHostLocked(ht)
			}
			rollbackHost()
			return nil, errInternal("task.add: " + err.Error())
		}
		if ht != nil {
			if ht.dirPublish {
				// S2b2: stage the whole task directory; publish walks it.
				ht.stagingPath = taskDir
			} else {
				ht.stagingPath = filepath.Join(taskDir, t.Out)
			}
			e.hostTasks[t.ID] = ht
			hostCreated = append(hostCreated, t.ID)
		}
		if strings.TrimSpace(opts.ProxyRef) != "" {
			// Injected in memory before Start; the scheduler's existing
			// per-task client path consumes t.Proxy. persist() omits it
			// because ProxyRef is set (H-03).
			t.Proxy = secrets.proxy
		}
		if opts.StartPaused {
			if err := e.sched.Pause(t.ID); err != nil {
				rollbackHost()
				return nil, mapSchedErr("pause new task", err)
			}
		} else {
			if err := e.sched.Start(t.ID); err != nil && !errors.Is(err, scheduler.ErrAlreadyStarting) {
				rollbackHost()
				return nil, mapSchedErr("start new task", err)
			}
		}
		tasks = append(tasks, TaskAddItem{ID: t.ID, Kind: taskKind(t)})
	}
	e.observeLocked(true, true)
	for i := range tasks {
		if s, found := e.lastSnap[tasks[i].ID]; found {
			tasks[i].State = s.State
			tasks[i].Name = s.Name
			if !v2 {
				tasks[i].Kind = ""
			}
		}
	}
	return TaskAddResult{Tasks: tasks}, nil
}

type taskSortParam struct {
	Key  string `json:"key"`
	Desc bool   `json:"desc"`
}

type taskListParams struct {
	Filter string         `json:"filter"`
	Sort   *taskSortParam `json:"sort"`
	Cursor *string        `json:"cursor"`
	Limit  *int           `json:"limit"`
}

type taskGetParams struct {
	ID      string   `json:"id"`
	Include []string `json:"include"`
}

func (e *Engine) handleTaskList(raw json.RawMessage) (any, *Error) {
	var p taskListParams
	if err := unmarshalParams(raw, &p); err != nil {
		return nil, err
	}
	filter := p.Filter
	if filter == "" {
		filter = "all"
	}
	if !validSet(filter, "all", "active", "waiting", "paused", "completed", "failed") {
		return nil, errInvalid("filter must be all|active|waiting|paused|completed|failed")
	}
	limit := 50
	if p.Limit != nil {
		limit = *p.Limit
		if limit < 1 || limit > 200 {
			return nil, errInvalid("limit must be 1..200")
		}
	}
	if p.Sort != nil {
		if !validSet(p.Sort.Key, "createdAt", "name", "state", "completedBytes", "speedBps") {
			return nil, errInvalid("sort.key invalid")
		}
	}
	offset := 0
	if p.Cursor != nil && *p.Cursor != "" {
		cur := *p.Cursor
		if !strings.HasPrefix(cur, "o:") {
			return nil, errInvalid("invalid cursor")
		}
		n, err := strconv.Atoi(strings.TrimPrefix(cur, "o:"))
		if err != nil || n < 0 {
			return nil, errInvalid("invalid cursor")
		}
		offset = n
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sched == nil || e.state != StateRunning {
		return nil, errState("engine not running")
	}
	e.observeLocked(true, true)

	all := e.sortedSnapshotsLocked()
	items := make([]TaskSummary, 0, len(all))
	for _, s := range all {
		if matchFilter(s.State, filter) {
			items = append(items, s)
		}
	}
	if p.Sort != nil {
		key, desc := p.Sort.Key, p.Sort.Desc
		sort.SliceStable(items, func(i, j int) bool {
			c := compareTaskBy(items[i], items[j], key)
			if desc {
				return c > 0
			}
			return c < 0
		})
	}
	total := len(items)
	start := offset
	if start > total {
		start = total
	}
	end := start + limit
	if end > total {
		end = total
	}
	page := items[start:end]
	if page == nil {
		page = []TaskSummary{}
	}
	var next *string
	if end < total {
		v := "o:" + strconv.Itoa(end)
		next = &v
	}
	return TaskListResult{Items: page, Total: total, Rev: e.taskSetRev, NextCursor: next}, nil
}

func matchFilter(state, filter string) bool {
	switch filter {
	case "all":
		return true
	case "active":
		return state == TaskConnecting || state == TaskDownloading || state == TaskVerifying
	case "waiting":
		return state == TaskWaiting
	case "paused":
		return state == TaskPaused
	case "completed":
		return state == TaskCompleted
	case "failed":
		return state == TaskFailed
	default:
		return false
	}
}

func compareTaskBy(a, b TaskSummary, key string) int {
	switch key {
	case "createdAt":
		return compareInt64(a.CreatedAt, b.CreatedAt)
	case "name":
		return strings.Compare(a.Name, b.Name)
	case "state":
		return strings.Compare(a.State, b.State)
	case "completedBytes":
		return compareInt64(a.CompletedBytes, b.CompletedBytes)
	case "speedBps":
		return compareInt64(a.SpeedBps, b.SpeedBps)
	default:
		return 0
	}
}

func compareInt64(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

func (e *Engine) handleTaskGet(raw json.RawMessage) (any, *Error) {
	return e.handleTaskGetMode(raw, false)
}

func (e *Engine) handleTaskGetV2(raw json.RawMessage) (any, *Error) {
	return e.handleTaskGetMode(raw, true)
}

func (e *Engine) handleTaskGetMode(raw json.RawMessage, v2 bool) (any, *Error) {
	var p taskGetParams
	if err := unmarshalParams(raw, &p); err != nil {
		return nil, err
	}
	if strings.TrimSpace(p.ID) == "" {
		return nil, errInvalid("id required")
	}
	for _, inc := range p.Include {
		if !validSet(inc, "files", "peers", "connections", "segments", "trackers") {
			return nil, errInvalid("include contains unknown selector: " + inc)
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sched == nil || e.state != StateRunning {
		return nil, errState("engine not running")
	}
	e.observeLocked(true, true)
	s, found := e.lastSnap[p.ID]
	if !found {
		return nil, errNotFound("task not found: " + p.ID)
	}
	if !v2 {
		// Legacy path: include selectors are accepted but only the summary
		// core fields are returned (v1 behavior, pre-S3 FFI).
		return s, nil
	}
	t := e.sched.Get(p.ID)
	detail := TaskDetail{TaskSummary: s}
	e.fillTaskDetailLocked(&detail, t, p.Include)
	if e.hostPublishRetryableLocked(p.ID) {
		yes := true
		detail.PublishRetryable = &yes
	}
	return detail, nil
}

type taskActionParams struct {
	IDs         []string `json:"ids"`
	Action      string   `json:"action"`
	DeleteFiles *bool    `json:"deleteFiles"`
}

func (e *Engine) handleTaskAction(raw json.RawMessage) (any, *Error) {
	return e.handleTaskActionMode(raw, false)
}

func (e *Engine) handleTaskActionV2(raw json.RawMessage) (any, *Error) {
	return e.handleTaskActionMode(raw, true)
}

func (e *Engine) handleTaskActionMode(raw json.RawMessage, v2 bool) (any, *Error) {
	var p taskActionParams
	if err := unmarshalParams(raw, &p); err != nil {
		return nil, err
	}
	if len(p.IDs) == 0 {
		return nil, errInvalid("ids must contain at least one id")
	}
	seen := make(map[string]bool, len(p.IDs))
	for _, id := range p.IDs {
		if strings.TrimSpace(id) == "" {
			return nil, errInvalid("ids contains an empty id")
		}
		if seen[id] {
			return nil, errInvalid("ids contains duplicate id: " + id)
		}
		seen[id] = true
	}
	allowedActions := []string{"pause", "resume", "remove"}
	if v2 {
		allowedActions = append(allowedActions, "retry", "retrigger_publish")
	}
	if !validSet(p.Action, allowedActions...) {
		if v2 {
			return nil, errInvalid("action must be pause|resume|remove|retry|retrigger_publish")
		}
		return nil, errInvalid("action must be pause|resume|remove")
	}
	deleteFiles := p.DeleteFiles != nil && *p.DeleteFiles

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sched == nil || e.state != StateRunning {
		return nil, errState("engine not running")
	}
	e.observeLocked(true, true)

	results := make([]TaskActionItemResult, 0, len(p.IDs))
	for _, id := range p.IDs {
		item := TaskActionItemResult{ID: id}
		cur, found := e.lastSnap[id]
		if !found {
			item.Error = errNotFound("task not found: " + id)
			results = append(results, item)
			continue
		}
		switch p.Action {
		case "pause":
			if cur.State == TaskCompleted || cur.State == TaskFailed {
				item.Error = errState("pause not allowed in state " + cur.State)
				break
			}
			if cur.State == TaskPaused {
				item.OK = true
				break
			}
			if err := e.sched.Pause(id); err != nil {
				item.Error = mapSchedErr("pause", err)
				break
			}
			item.OK = true
		case "resume":
			if cur.State == TaskCompleted {
				item.Error = errState("resume not allowed for completed task")
				break
			}
			if cur.State == TaskConnecting || cur.State == TaskDownloading || cur.State == TaskVerifying {
				item.OK = true
				break
			}
			if rerr := e.retryUnresolvedSecretsLocked(id); rerr != nil {
				item.Error = rerr
				break
			}
			serr := e.sched.Start(id)
			if cur.State == TaskFailed && errors.Is(serr, scheduler.ErrAlreadyStarting) {
				// The failed run goroutine may still be unwinding (observed
				// failed before endRun released its slot); retry briefly so an
				// immediate retry is not silently swallowed.
				for attempt := 0; attempt < 100; attempt++ {
					time.Sleep(10 * time.Millisecond)
					serr = e.sched.Start(id)
					if !errors.Is(serr, scheduler.ErrAlreadyStarting) {
						break
					}
				}
			}
			if serr != nil && !errors.Is(serr, scheduler.ErrAlreadyStarting) {
				item.Error = mapSchedErr("resume", serr)
				break
			}
			item.OK = true
		case "retry":
			if cur.State != TaskFailed {
				item.Error = errState("retry only allowed in state failed")
				break
			}
			// Clear the previous failure/checksum state and start again.
			if t := e.sched.Get(id); t != nil && t.ChecksumAlgo != "" && t.ChecksumExpected != "" {
				_ = e.sched.SetTaskChecksum(id, t.ChecksumAlgo, t.ChecksumExpected)
			}
			if rerr := e.retryUnresolvedSecretsLocked(id); rerr != nil {
				item.Error = rerr
				break
			}
			serr := e.sched.Start(id)
			if errors.Is(serr, scheduler.ErrAlreadyStarting) {
				serr = nil
			}
			if serr != nil {
				item.Error = mapSchedErr("retry", serr)
				break
			}
			item.OK = true
		case "retrigger_publish":
			// S2b2 遗留项（s2b2-retry-publish-20261222.md）：对 BT/magnet 目录
			// 发布失败（E_STORAGE_COMMIT）且私有 staging 完整的任务重新执行
			// 逐文件发布拷贝；不满足条件返回明确错误码，不静默。
			ht := e.hostTasks[id]
			switch {
			case ht == nil || !ht.dirPublish:
				item.Error = errState("retrigger_publish requires a BT/magnet host directory-publish task")
			case ht.phase != hostPhaseDone || ht.closeErr == nil:
				item.Error = errState("retrigger_publish requires a failed directory publish (E_STORAGE_COMMIT) in terminal state")
			case !e.hostPublishRetryableLocked(id):
				item.Error = errNotFound("private staging directory unavailable for task " + id)
			default:
				ht.closeErr = nil
				ht.publishedFiles = nil
				ht.phase = hostPhasePublishing
				e.hostWG.Add(1)
				go func() {
					defer e.hostWG.Done()
					e.publishHostDir(ht, true)
				}()
				item.OK = true
			}
		case "remove":
			ht := e.hostTasks[id]
			if deleteFiles {
				if e.hostOps == nil {
					item.Error = errUnsupported("deleteFiles requires host delete_entry callback (xd_host_ops)")
					break
				}
				if ht != nil && ht.phase == hostPhasePublishing {
					item.Error = errState("host task publish in progress")
					break
				}
				if ht != nil {
					e.abortOpenHostLocked(ht)
				}
				if derr := e.hostOps.DeleteEntry(cur.TargetRef, cur.RelPath); derr != nil {
					item.Error = mapHostErr("delete_entry", derr, ErrInternal)
					break
				}
			} else if ht != nil {
				e.abortOpenHostLocked(ht)
			}
			if err := e.sched.Remove(id); err != nil {
				item.Error = mapSchedErr("remove", err)
				break
			}
			delete(e.hostTasks, id)
			delete(e.unresolvedSecrets, id)
			item.OK = true
		}
		results = append(results, item)
	}
	e.observeLocked(true, true)
	return TaskActionResult{Results: results}, nil
}

func mapSchedErr(op string, err error) *Error {
	if errIsNotFound(err) {
		return errNotFound("task not found")
	}
	return errInternal(op + ": " + err.Error())
}

// --- private-target conflict helpers -------------------------------------

// schedulerGuessName mirrors scheduler.guessName so a private task's target
// path can be evaluated before the task exists.
func schedulerGuessName(rawURL string) string {
	u := rawURL
	if i := strings.IndexByte(u, '?'); i >= 0 {
		u = u[:i]
	}
	if i := strings.LastIndexByte(u, '/'); i >= 0 {
		return u[i+1:]
	}
	return "download.bin"
}

// privateTaskName returns the effective output name the scheduler will use
// for a private-target URL when options.fileName is omitted (HLS .m3u8 URLs
// follow hls.OutputName, matching scheduler.AddURIOpts routing).
func privateTaskName(rawURL, kind string) string {
	if kind == KindHLS || hls.IsM3U8URI(rawURL) {
		return hls.OutputName(rawURL, "")
	}
	if kind == KindMagnet || kind == KindBT || strings.HasPrefix(strings.ToLower(strings.TrimSpace(rawURL)), "magnet:") {
		return "download.bt"
	}
	return schedulerGuessName(rawURL)
}

// validChecksumHex reports whether expected is lowercase/uppercase hex with
// the exact digest length for algo (md5/sha1/sha256/sha512).
func validChecksumHex(algo, expected string) bool {
	sizes := map[string]int{"md5": 32, "sha1": 40, "sha256": 64, "sha512": 128}
	want, ok := sizes[algo]
	if !ok || len(expected) != want {
		return false
	}
	_, err := hex.DecodeString(expected)
	return err == nil
}

func pathOccupied(path string) (bool, error) {
	_, err := os.Lstat(path)
	if err == nil {
		return true, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return false, err
}

// taskUsesPathLocked reports whether an existing scheduler task already
// targets dir/name.  Caller holds e.mu.
func (e *Engine) taskUsesPathLocked(dir, name string) bool {
	if e.sched == nil {
		return false
	}
	cleanDir := filepath.Clean(dir)
	for _, t := range e.sched.List(nil) {
		if t == nil {
			continue
		}
		if t.Out == name && filepath.Clean(t.Dir) == cleanDir {
			return true
		}
	}
	return false
}

// uniqueTaskNameLocked finds the first "base (n).ext" name that is neither on
// disk, used by an existing task, nor already planned in this task.add call.
// Caller holds e.mu.
func (e *Engine) uniqueTaskNameLocked(dir, name string, planned map[string]bool) (string, *Error) {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	if base == "" {
		base, ext = name, ""
	}
	for n := 1; n < 10000; n++ {
		cand := fmt.Sprintf("%s (%d)%s", base, n, ext)
		candPath := filepath.Join(dir, cand)
		if planned[filepath.Clean(candPath)] || e.taskUsesPathLocked(dir, cand) {
			continue
		}
		occupied, err := pathOccupied(candPath)
		if err != nil {
			return "", errInternal("conflict rename: " + err.Error())
		}
		if occupied {
			continue
		}
		return cand, nil
	}
	return "", errInternal("conflict rename: no free name for " + name)
}
