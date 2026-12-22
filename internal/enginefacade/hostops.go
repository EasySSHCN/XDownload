package enginefacade

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
)

// HostOps is the Go-side counterpart of the xd_host_ops C struct
// (mobile design §5.2).  The mobile C ABI (cmd/xdengine) adapts its C
// function pointers to this interface; tests inject a fake directly.
//
// Threading: every method may be called from different engine goroutines
// (task.add, remove, publish worker) at the same time, so implementations
// must be thread-safe.  Callbacks are invoked while the facade may hold its
// internal lock: methods must not call back into the same Engine/xd handle
// synchronously (same rule as event callbacks).
type HostOps interface {
	// OpenWrite opens/creates targetRef+relPath and returns a descriptor that
	// the ENGINE now owns.  The host must detach or dup the descriptor so no
	// other owner closes it.  The engine wraps it with os.NewFile and closes
	// it before calling CloseFile.  sizeHint is 0 when unknown.
	OpenWrite(targetRef, relPath string, sizeHint int64) (fd int, err error)
	// CloseFile finalises (commit=true) or aborts (commit=false) the entry
	// previously opened by OpenWrite.  fd is informational only: the engine
	// has already closed it, the host must not read/write/close it here.
	// finalSize is the number of bytes written to the fd (commit=true) or the
	// size of the staged partial data (commit=false).
	CloseFile(targetRef, relPath string, fd int, commit bool, finalSize int64) error
	// DeleteEntry removes targetRef+relPath.  Used for task.action remove
	// with deleteFiles=true when host ops are registered.
	DeleteEntry(targetRef, relPath string) error
	// ResolveSecret returns the secret selected by ref+key.  The engine calls
	// key "headers" (value: JSON object string of HTTP headers) for
	// headersRef and key "proxy" (value: proxy URL string) for proxyRef.
	// Values are held in engine memory only; the facade never writes them to
	// its own files.
	ResolveSecret(ref, key string) (string, error)
}

// Secret keys passed to HostOps.ResolveSecret / xd_host_ops.resolve_secret.
const (
	HostKeyHeaders = "headers"
	HostKeyProxy   = "proxy"
)

// Limits used by the C adapter (documented here so Go and C agree).
const (
	// HostSecretMaxBytes is the output buffer size for resolve_secret; a
	// longer value must be signalled by the host with return code 3.
	HostSecretMaxBytes = 8192
	// HostErrMaxBytes is the err buffer size passed to open_write.
	HostErrMaxBytes = 512
)

// resolve_secret return codes (C ABI).  Go hosts return a *Error through the
// error result instead; the C adapter translates these codes to the same
// *Error values.
const (
	HostSecretOK            = 0
	HostSecretNotFound      = 1 // E_NOT_FOUND
	HostSecretPermission    = 2 // E_STORAGE_PERMISSION
	HostSecretTooLarge      = 3 // E_LIMIT
	HostSecretGenericFailed = 4 // E_INTERNAL
)

const (
	hostPhaseOpen       = "open"
	hostPhasePublishing = "publishing"
	hostPhaseDone       = "done"
	hostPhaseAborted    = "aborted"
)

// hostTaskState tracks one task bound to a host storage entry.
type hostTaskState struct {
	ops         HostOps
	targetRef   string
	relPath     string
	fd          int
	stagingPath string
	phase       string
	finalSize   int64
	closeErr    *Error
	// S2b2: BT/magnet tasks stage a whole DIRECTORY (the torrent's own layout)
	// instead of a single fd opened at task.add. Publish walks the staging dir
	// and opens one host entry per file (per-file OpenWrite/CloseFile, no
	// cross-file atomicity per the W-13 design; SAF/MediaStore 多文件原子性不足
	// 的降级在宿主侧路由，引擎侧保证失败时私有 staging 完整保留可重试).
	dirPublish bool
	// publishedFiles lists relPaths committed via close_file(commit=true)
	// during dirPublish (diag/tests; empty on failure).
	publishedFiles []string
}

var stageCounter atomic.Uint64

func randomStageID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err == nil {
		return hex.EncodeToString(b[:])
	}
	return fmt.Sprintf("s%d", stageCounter.Add(1))
}

// SetHostOps registers (or clears with nil) the host callback table.  Host
// ops are not persisted; a new process/handle must register them again.
func (e *Engine) SetHostOps(ops HostOps) {
	e.mu.Lock()
	if !e.destroyed {
		e.hostOps = ops
	}
	e.mu.Unlock()
}

// NewHostError builds a contract *Error from a host error text.  If the text
// starts with a known contract code (e.g. "E_STORAGE_PERMISSION: denied") that
// code is used; otherwise the text becomes the detail of E_INTERNAL.  The C
// adapter uses this for the open_write err buffer.
func NewHostError(text string) *Error {
	s := strings.TrimSpace(text)
	if s == "" {
		return NewError(ErrInternal, "host callback failed")
	}
	code := s
	detail := ""
	if i := strings.IndexAny(s, ": "); i > 0 {
		code = s[:i]
		detail = strings.TrimSpace(strings.TrimLeft(s[i:], ": "))
	}
	if knownErrorCodes[code] {
		return NewError(code, detail)
	}
	return NewError(ErrInternal, s)
}

func mapHostErr(op string, err error, fallback string) *Error {
	if err == nil {
		return nil
	}
	var ce *Error
	if errors.As(err, &ce) && ce != nil {
		if ce.Code == "" {
			return NewError(fallback, op+": "+ce.Detail)
		}
		return ce
	}
	return NewError(fallback, op+": "+err.Error())
}

// validHeaderName / validHeaderValue implement the minimal RFC 7230 token
// checks for header names/values resolved from headersRef.
func validHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.ContainsRune("!#$%&'*+-.^_`|~", rune(c)):
		default:
			return false
		}
	}
	return true
}

func validHeaderValue(v string) bool {
	for i := 0; i < len(v); i++ {
		if v[i] == '\r' || v[i] == '\n' || v[i] == 0 {
			return false
		}
	}
	return true
}

// parseHeadersSecret parses the resolve_secret(key="headers") value: an empty
// string means "no headers"; otherwise it must be a JSON object whose values
// are strings ({"X-Token":"..."}).
func parseHeadersSecret(raw string) (map[string]string, *Error) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "null" {
		return nil, nil
	}
	if s[0] != '{' {
		return nil, errInvalid("headersRef value must be a JSON object of string values")
	}
	var h map[string]string
	if err := json.Unmarshal([]byte(s), &h); err != nil {
		return nil, errInvalid("headersRef value is not a valid JSON string map")
	}
	if len(h) == 0 {
		return nil, nil
	}
	for k, v := range h {
		if !validHeaderName(k) {
			return nil, errInvalid("headersRef contains an invalid header name")
		}
		if !validHeaderValue(v) {
			return nil, errInvalid("headersRef contains an invalid header value")
		}
	}
	return h, nil
}

func validProxySecret(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u == nil || u.Host == "" {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5", "socks5h":
		return true
	default:
		return false
	}
}

type taskSecrets struct {
	headers map[string]string
	proxy   string
}

// resolveTaskSecrets resolves headersRef/proxyRef once per task.add call.
// Caller must hold e.mu (so e.hostOps is stable).
func (e *Engine) resolveTaskSecrets(headersRef, proxyRef string) (taskSecrets, *Error) {
	return resolveTaskSecretsWith(e.hostOps, headersRef, proxyRef)
}

// resolveTaskSecretsWith is the shared ref resolution used by task.add and the
// restored-task rehydration path (H-03). ops may be nil (no host callbacks).
func resolveTaskSecretsWith(ops HostOps, headersRef, proxyRef string) (taskSecrets, *Error) {
	var out taskSecrets
	headersRef = strings.TrimSpace(headersRef)
	proxyRef = strings.TrimSpace(proxyRef)
	if headersRef == "" && proxyRef == "" {
		return out, nil
	}
	if ops == nil {
		if headersRef != "" {
			return out, errUnsupported("headersRef requires host resolve_secret callback (xd_host_ops)")
		}
		return out, errUnsupported("proxyRef requires host resolve_secret callback (xd_host_ops)")
	}
	if headersRef != "" {
		val, err := ops.ResolveSecret(headersRef, HostKeyHeaders)
		if err != nil {
			return out, mapHostErr("resolve_secret(headers)", err, ErrStoragePermission)
		}
		h, herr := parseHeadersSecret(val)
		if herr != nil {
			return out, herr
		}
		out.headers = h
	}
	if proxyRef != "" {
		val, err := ops.ResolveSecret(proxyRef, HostKeyProxy)
		if err != nil {
			return out, mapHostErr("resolve_secret(proxy)", err, ErrStoragePermission)
		}
		p := strings.TrimSpace(val)
		if p != "" && !validProxySecret(p) {
			return out, errInvalid("proxyRef value must be an http(s)/socks5 proxy URL")
		}
		out.proxy = p
	}
	return out, nil
}

// deriveFileName mirrors scheduler guessName for host targets so rel_path is
// known before the task exists (open_write happens at task.add).
func deriveFileName(rawURL string) string {
	u := rawURL
	if i := strings.IndexByte(u, '?'); i >= 0 {
		u = u[:i]
	}
	if i := strings.LastIndexByte(u, '/'); i >= 0 {
		u = u[i+1:]
	}
	if u == "" || u == "." || u == ".." {
		return "download.bin"
	}
	return u
}

func hostRelPath(relDir, name string) string {
	if relDir == "" {
		return name
	}
	return relDir + "/" + name
}

// abortOpenHostLocked closes an uncommitted host task (close_file commit=0).
// Caller holds e.mu.  Tasks already publishing/done/aborted are left alone.
func (e *Engine) abortOpenHostLocked(ht *hostTaskState) {
	if ht == nil || ht.phase != hostPhaseOpen {
		return
	}
	if ht.dirPublish {
		// S2b2: no fd is held for directory-publish tasks; nothing to abort on
		// the host side (staging dir stays in the engine's private work dir).
		ht.phase = hostPhaseAborted
		return
	}
	if f := os.NewFile(uintptr(ht.fd), ht.relPath); f != nil {
		_ = f.Close()
	}
	var finalSize int64
	if fi, err := os.Stat(ht.stagingPath); err == nil {
		finalSize = fi.Size()
	}
	_ = ht.ops.CloseFile(ht.targetRef, ht.relPath, ht.fd, false, finalSize)
	ht.finalSize = finalSize
	ht.phase = hostPhaseAborted
}

// startHostPublishLocked launches the publish worker for a host task whose
// scheduler state became completed (commit=true) or failed (commit=false).
// Caller holds e.mu; e.hostWG.Add happens under e.mu so Destroy's Wait cannot
// race with it.
func (e *Engine) startHostPublishLocked(ht *hostTaskState, commit bool) {
	if ht == nil || ht.phase != hostPhaseOpen {
		return
	}
	ht.phase = hostPhasePublishing
	e.hostWG.Add(1)
	go e.publishHostTask(ht, commit)
}

// publishHostTask copies the private staging file into the host-owned fd
// (staging fallback: the existing scheduler/segmenter open destinations by
// path, so data is written privately and published into the fd once complete)
// and then calls close_file(commit, final_size).  Must not hold e.mu while
// doing I/O or host callbacks.
func (e *Engine) publishHostTask(ht *hostTaskState, commit bool) {
	defer e.hostWG.Done()
	// S2b2: directory publish (BT/magnet host tasks). A failed task publishes
	// nothing; a completed task publishes file-by-file.
	if ht.dirPublish {
		e.publishHostDir(ht, commit)
		return
	}
	ops := ht.ops
	finalSize := int64(0)
	var copyErr error
	if commit {
		src, err := os.Open(ht.stagingPath)
		if err != nil {
			copyErr = err
		} else {
			f := os.NewFile(uintptr(ht.fd), ht.relPath)
			if f == nil {
				copyErr = errors.New("host fd is not a valid descriptor")
			} else {
				if err := f.Truncate(0); err != nil {
					copyErr = err
				}
				if copyErr == nil {
					n, werr := io.Copy(f, src)
					finalSize = n
					if werr != nil {
						copyErr = werr
					}
				}
				if serr := f.Sync(); serr != nil && copyErr == nil {
					copyErr = serr
				}
				if cerr := f.Close(); cerr != nil && copyErr == nil {
					copyErr = cerr
				}
			}
			_ = src.Close()
		}
	} else {
		if f := os.NewFile(uintptr(ht.fd), ht.relPath); f != nil {
			_ = f.Close()
		}
		if fi, err := os.Stat(ht.stagingPath); err == nil {
			finalSize = fi.Size()
		}
	}
	if copyErr != nil {
		commit = false
	}
	closeErr := ops.CloseFile(ht.targetRef, ht.relPath, ht.fd, commit, finalSize)

	e.mu.Lock()
	ht.phase = hostPhaseDone
	ht.finalSize = finalSize
	warnDetail := ""
	if copyErr != nil {
		ht.closeErr = NewError(ErrInternal, "host publish: "+copyErr.Error())
		warnDetail = ht.closeErr.Error()
	} else if closeErr != nil {
		fallback := ErrInternal
		if commit {
			fallback = ErrStorageCommit
		}
		ht.closeErr = mapHostErr("close_file", closeErr, fallback)
		warnDetail = ht.closeErr.Error()
	}
	if warnDetail != "" {
		e.emitLocked("engine.warning", engineWarningEventData{Code: "W_HOST_WRITE", Detail: warnDetail}, false)
	}
	e.mu.Unlock()
}

type engineWarningEventData struct {
	Code   string `json:"code"`
	Detail string `json:"detail,omitempty"`
}

// publishHostDir implements the S2b2 multi-file BT publish for host targets
// (W-13 design §6.1): every staged file is published individually via one
// open_write/copy/close_file(commit=true) transaction per file. There is no
// cross-file atomicity by design (SAF/MediaStore cannot commit a directory
// atomically); the degradation contract is: any failure stops publishing,
// keeps the complete private staging directory (私有目录回退——数据永不丢失、
// 可重新发布), and surfaces E_STORAGE_COMMIT via engine.warning W_HOST_WRITE.
// Must not hold e.mu while doing I/O or host callbacks.
func (e *Engine) publishHostDir(ht *hostTaskState, commit bool) {
	var published []string
	var pubErr *Error
	if commit {
		pubErr = e.publishDirFiles(ht, &published)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	ht.phase = hostPhaseDone
	ht.publishedFiles = published
	if pubErr != nil {
		ht.closeErr = pubErr
		e.emitLocked("engine.warning", engineWarningEventData{
			Code:   "W_HOST_WRITE",
			Detail: pubErr.Error() + "; staged files kept in private storage for re-publish",
		}, false)
	}
}

// publishDirFiles walks the staging directory and publishes each regular file.
// published accumulates the committed relPaths; the first error aborts the
// walk (already-open entries were either committed or explicitly aborted).
func (e *Engine) publishDirFiles(ht *hostTaskState, published *[]string) *Error {
	ops := ht.ops
	var walkErr error
	var files []string
	err := filepath.WalkDir(ht.stagingPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			walkErr = err
			return err
		}
		if d.IsDir() {
			return nil
		}
		files = append(files, path)
		return nil
	})
	if err != nil {
		return NewError(ErrStorageCommit, "host publish: walk staging: "+err.Error())
	}
	if walkErr != nil {
		return NewError(ErrStorageCommit, "host publish: walk staging: "+walkErr.Error())
	}
	// Deterministic order: publish in sorted relative-path order so partial
	// publishes and diagnostics are reproducible.
	rels := make([]string, 0, len(files))
	for _, path := range files {
		rel, rerr := filepath.Rel(ht.stagingPath, path)
		if rerr != nil {
			return NewError(ErrStorageCommit, "host publish: rel: "+rerr.Error())
		}
		rels = append(rels, filepath.ToSlash(rel))
	}
	sort.Strings(rels)
	for _, rel := range rels {
		srcPath := filepath.Join(ht.stagingPath, filepath.FromSlash(rel))
		var size int64
		if fi, serr := os.Stat(srcPath); serr == nil {
			size = fi.Size()
		}
		relPath := ht.relPath + "/" + rel
		fd, oerr := ops.OpenWrite(ht.targetRef, relPath, size)
		if oerr != nil || fd < 0 {
			if oerr == nil {
				oerr = NewError(ErrInternal, "open_write returned an invalid fd")
			}
			// 设计 §6.1：目录发布失败统一以 E_STORAGE_COMMIT 报告（原错误码文本
			// 进 detail，宿主侧错误语义不丢）。
			return NewError(ErrStorageCommit, "host publish: open_write: "+oerr.Error())
		}
		n, copyErr := copyStagedToHostFd(srcPath, fd, relPath)
		if copyErr != nil {
			// Abort this entry explicitly (commit=false deletes the half-written
			// host entry) before reporting the publish failure.
			_ = ops.CloseFile(ht.targetRef, relPath, fd, false, n)
			return NewError(ErrStorageCommit, "host publish: "+copyErr.Error())
		}
		if cerr := ops.CloseFile(ht.targetRef, relPath, fd, true, n); cerr != nil {
			return NewError(ErrStorageCommit, "host publish: close_file: "+cerr.Error())
		}
		*published = append(*published, relPath)
	}
	return nil
}

// copyStagedToHostFd copies one staged file into the host-owned fd, truncating
// first and syncing/closing like the single-file publish path. Returns the
// copied byte count and the first error.
func copyStagedToHostFd(srcPath string, fd int, relPath string) (int64, error) {
	src, err := os.Open(srcPath)
	if err != nil {
		return 0, err
	}
	defer src.Close()
	f := os.NewFile(uintptr(fd), relPath)
	if f == nil {
		return 0, errors.New("host fd is not a valid descriptor")
	}
	if err := f.Truncate(0); err != nil {
		return 0, err
	}
	n, err := io.Copy(f, src)
	if err != nil {
		return n, err
	}
	if serr := f.Sync(); serr != nil {
		return n, serr
	}
	if cerr := f.Close(); cerr != nil {
		return n, cerr
	}
	return n, nil
}

// hostPublishRetryableLocked reports whether task.action retrigger_publish is
// eligible for the task (S2b2 遗留项): BT/magnet directory publish, publish
// already finalised with an E_STORAGE_COMMIT failure, and the private staging
// directory still present on disk. Caller holds e.mu.
func (e *Engine) hostPublishRetryableLocked(id string) bool {
	ht := e.hostTasks[id]
	if ht == nil || !ht.dirPublish || ht.phase != hostPhaseDone || ht.closeErr == nil || ht.stagingPath == "" {
		return false
	}
	_, err := os.Stat(ht.stagingPath)
	return err == nil
}

// HostTaskPublishedFiles reports the relPaths committed by a directory-publish// (BT/magnet) host task. ok=false when the task is not host-backed or is not
// a directory publish.
func (e *Engine) HostTaskPublishedFiles(id string) (targetRef string, files []string, ok bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	ht := e.hostTasks[id]
	if ht == nil || !ht.dirPublish {
		return "", nil, false
	}
	return ht.targetRef, append([]string(nil), ht.publishedFiles...), true
}

// HostTaskInfo reports the last host-commit outcome for a task (tests/diag).
// It returns ok=false when the task is not host-backed.
func (e *Engine) HostTaskInfo(id string) (targetRef, relPath string, committed bool, finalSize int64, closeErr *Error, ok bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	ht := e.hostTasks[id]
	if ht == nil {
		return "", "", false, 0, nil, false
	}
	committed = ht.phase == hostPhaseDone && ht.closeErr == nil
	return ht.targetRef, ht.relPath, committed, ht.finalSize, ht.closeErr, true
}
