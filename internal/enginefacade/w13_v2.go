package enginefacade

// w13_v2.go —— W-13 schema v2 · S2（Go 门面/调度 v2 行为实现）补齐件。
//
// 本文件收口 S2 剩余缺口（上一实例中断遗留）：
//   1) v2 信封分发器 CallEnvelope：v=2 硬切；v=1 请求回 v1 信封 E_VERSION；
//      v>=3 回 v2 信封 E_VERSION（Q1）。
//   2) v2-only 方法：task.update（patch absent/null/object 语义，Q4）、
//      task.selectFiles、task.reorder、url.probe（5 跳/5s/只读，Q5）。
//   3) task.add/task.get/settings.get 的 v2 helper（inferURLKind/
//      validateV2URLKind/validateSelectedFiles/fillTaskDetailLocked）。
//
// 约束：不改 ABI（保持 1）、不改 FFI（S3）、不改 Android（S4）；v1 Call 路径
// 行为零差异（v2Mode 只被 v2 信封入口翻转）。

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/xdownload/xdownload/internal/core/bt"
	"github.com/xdownload/xdownload/internal/core/scheduler"
	"github.com/xdownload/xdownload/internal/core/segmenter"
)

// ---------------------------------------------------------------------------
// URL kind helpers（task.add v2）
// ---------------------------------------------------------------------------

// inferURLKind 建议任务类型（v2）：magnet:/ftp: 显式前缀；.m3u8 路径建议 hls；
// 其余为 http。仅 task.add 未显式给 kind 时调用。
func inferURLKind(raw string) string {
	u := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.HasPrefix(u, "magnet:"):
		return KindMagnet
	case strings.HasPrefix(u, "ftp://"), strings.HasPrefix(u, "ftps://"):
		return KindFTP
	case strings.HasSuffix(strings.Split(u, "?")[0], ".m3u8"):
		return KindHLS
	default:
		return KindHTTP
	}
}

// validateV2URLKind 校验 v2 的 kind/url 组合。bt/magnet 仅接受 magnet: URI
// （Q9：调用方把 .torrent 的 info 字典算 btih 转 magnet，无 .torrent 导入）。
func validateV2URLKind(raw, kind string) error {
	u := strings.ToLower(strings.TrimSpace(raw))
	switch kind {
	case KindHTTP, KindHLS:
		if !isHTTPURL(u) {
			return fmt.Errorf("kind %s requires an http(s) URL", kind)
		}
	case KindFTP:
		if !strings.HasPrefix(u, "ftp://") && !strings.HasPrefix(u, "ftps://") {
			return fmt.Errorf("kind ftp requires an ftp(s) URL")
		}
	case KindBT, KindMagnet:
		if !strings.HasPrefix(u, "magnet:") {
			return fmt.Errorf("kind %s requires a magnet: URI", kind)
		}
	default:
		return fmt.Errorf("unsupported kind %s", kind)
	}
	return nil
}

// validateSelectedFiles 校验 task.add options.selectedFiles / task.selectFiles
// 的索引集合：非空、无重复、非负。
func validateSelectedFiles(sel []int) ([]int, error) {
	if len(sel) == 0 {
		return nil, fmt.Errorf("selectedFiles must contain at least one index")
	}
	seen := make(map[int]bool, len(sel))
	out := make([]int, 0, len(sel))
	for _, idx := range sel {
		if idx < 0 {
			return nil, fmt.Errorf("selectedFiles contains a negative index: %d", idx)
		}
		if seen[idx] {
			return nil, fmt.Errorf("selectedFiles contains duplicate index: %d", idx)
		}
		seen[idx] = true
		out = append(out, idx)
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// task.update（Q4：patch 省略=不变 / 显式 null=清除 / 对象=设置替换）
// ---------------------------------------------------------------------------

type taskUpdateParams struct {
	ID    string          `json:"id"`
	Rev   *int            `json:"rev"`
	Patch json.RawMessage `json:"patch"`
}

func (e *Engine) handleTaskUpdate(raw json.RawMessage) (any, *Error) {
	var p taskUpdateParams
	if err := unmarshalParams(raw, &p); err != nil {
		return nil, err
	}
	if strings.TrimSpace(p.ID) == "" {
		return nil, errInvalid("id required")
	}
	// patch 必须是含至少一个键的 JSON 对象；缺失/null/{} 均 E_INVALID
	// （schema minProperties=1）。键值区分 absent（键不存在）/null/对象：
	// null 仅允许清除可清除字段（checksum/headersRef/proxyRef）。
	patch, perr := parseUpdatePatch(p.Patch)
	if perr != nil {
		return nil, perr
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sched == nil || e.state != StateRunning {
		return nil, errState("engine not running")
	}
	if s, found := e.lastSnap[p.ID]; !found {
		return nil, errNotFound("task not found: " + p.ID)
	} else if p.Rev != nil && *p.Rev != s.Rev {
		return nil, errConflict("task rev mismatch")
	}
	t := e.sched.Get(p.ID)
	if t == nil {
		return nil, errNotFound("task not found: " + p.ID)
	}
	kind := taskKind(t)
	running := mapTaskState(t.State) == TaskConnecting ||
		mapTaskState(t.State) == TaskDownloading ||
		mapTaskState(t.State) == TaskVerifying

	// 全部先校验后应用（all-or-nothing，schema TaskUpdatePatch 描述）。
	type edit struct {
		limitBps    *int64
		connections *int
		checksum    *[2]string // nil 表示显式 null（清除）
		headersRef  *string    // 空串指针 = 显式 null（清除）
		proxyRef    *string
		sourceUrls  []string
		fileName    *string
	}
	ed := edit{}
	for key, val := range patch {
		trimmed := bytes.TrimSpace(val)
		isNull := bytes.Equal(trimmed, []byte("null"))
		switch key {
		case "limitBps":
			if isNull {
				return nil, errInvalid("limitBps cannot be null (0 = global only)")
			}
			var n int64
			if uerr := json.Unmarshal(trimmed, &n); uerr != nil || n < 0 {
				return nil, errInvalid("limitBps must be an integer >= 0")
			}
			ed.limitBps = &n
		case "connections":
			if isNull {
				return nil, errInvalid("connections cannot be null")
			}
			var n int
			if uerr := json.Unmarshal(trimmed, &n); uerr != nil || n < 1 || n > 64 {
				return nil, errInvalid("connections must be 1..64")
			}
			ed.connections = &n
		case "checksum":
			if kind == KindBT || kind == KindMagnet {
				return nil, errInvalid("patch." + key + " is not allowed for bt/magnet tasks")
			}
			if isNull {
				ed.checksum = &[2]string{}
				continue
			}
			var cs struct {
				Algo     string `json:"algo"`
				Expected string `json:"expected"`
			}
			if uerr := json.Unmarshal(trimmed, &cs); uerr != nil {
				return nil, errInvalid("patch.checksum must be an object with algo and expected")
			}
			a := strings.ToLower(strings.TrimSpace(cs.Algo))
			w := strings.ToLower(strings.TrimSpace(cs.Expected))
			if !validSet(a, "md5", "sha1", "sha256", "sha512") {
				return nil, errInvalid("patch.checksum.algo must be md5|sha1|sha256|sha512")
			}
			if !validChecksumHex(a, w) {
				return nil, errInvalid("patch.checksum.expected must be hex with the digest length for " + a)
			}
			ed.checksum = &[2]string{a, w}
		case "headersRef", "proxyRef":
			if kind == KindBT || kind == KindMagnet {
				return nil, errInvalid("patch." + key + " is not allowed for bt/magnet tasks")
			}
			ref := ""
			if !isNull {
				if uerr := json.Unmarshal(trimmed, &ref); uerr != nil {
					return nil, errInvalid("patch." + key + " must be a string or null")
				}
				ref = strings.TrimSpace(ref)
				if ref == "" {
					return nil, errInvalid("patch." + key + " must be a non-empty string or null")
				}
			}
			if key == "headersRef" {
				ed.headersRef = &ref
			} else {
				ed.proxyRef = &ref
			}
		case "sourceUrls":
			if kind == KindBT || kind == KindMagnet {
				return nil, errInvalid("patch.sourceUrls is not allowed for bt/magnet tasks")
			}
			if isNull {
				return nil, errInvalid("sourceUrls cannot be null; provide a non-empty list")
			}
			var urls []string
			if uerr := json.Unmarshal(trimmed, &urls); uerr != nil {
				return nil, errInvalid("patch.sourceUrls must be an array of strings")
			}
			if len(urls) == 0 {
				return nil, errInvalid("patch.sourceUrls must contain at least one URL")
			}
			for i, raw := range urls {
				if strings.TrimSpace(raw) == "" {
					return nil, errInvalid(fmt.Sprintf("patch.sourceUrls[%d] is empty", i))
				}
			}
			ed.sourceUrls = urls
		case "fileName":
			if isNull {
				return nil, errInvalid("fileName cannot be null")
			}
			var name string
			if uerr := json.Unmarshal(trimmed, &name); uerr != nil {
				return nil, errInvalid("patch.fileName must be a string")
			}
			if !validFileName(name) {
				return nil, errInvalid("patch.fileName must not contain path separators or ..")
			}
			ed.fileName = &name
		default:
			return nil, errInvalid("unknown patch field: " + key)
		}
	}

	// 状态门（LEAD 裁定① 2026-12-20）：checksum/headersRef/proxyRef/
	// sourceUrls/fileName 仅 paused/waiting/error(failed) 可改；running
	// （connecting/downloading/verifying）→ E_STATE；completed 终态 →
	// E_STATE（failed 可改源后经 retry 重算）。limitBps/connections 任何
	// 非终态热生效（running/paused/waiting/error）。
	sourceEdit := ed.checksum != nil || ed.headersRef != nil ||
		ed.proxyRef != nil || ed.sourceUrls != nil || ed.fileName != nil
	curState := mapTaskState(t.State)
	if sourceEdit && running {
		return nil, errState("source/checksum/ref/fileName changes require a paused task")
	}
	if sourceEdit && curState == TaskCompleted {
		return nil, errState("task is finished; changes are no longer applicable")
	}

	// 应用（热生效字段先应用）。
	if ed.limitBps != nil {
		if err := e.sched.SetTaskLimitBps(p.ID, *ed.limitBps); err != nil {
			return nil, errInternal("task.update limitBps: " + err.Error())
		}
	}
	if ed.connections != nil {
		if err := e.sched.SetTaskConnections(p.ID, *ed.connections); err != nil {
			return nil, errInternal("task.update connections: " + err.Error())
		}
	}
	if ed.checksum != nil {
		algo, expected := ed.checksum[0], ed.checksum[1]
		if len(ed.checksum) == 2 && algo == "" && expected == "" {
			algo, expected = "", ""
		}
		if err := e.sched.SetTaskChecksum(p.ID, algo, expected); err != nil {
			return nil, errInternal("task.update checksum: " + err.Error())
		}
	}
	if ed.headersRef != nil || ed.proxyRef != nil {
		hRef, pRef := t.HeadersRef, t.ProxyRef
		if ed.headersRef != nil {
			hRef = *ed.headersRef
		}
		if ed.proxyRef != nil {
			pRef = *ed.proxyRef
		}
		if err := e.sched.SetTaskRefs(p.ID, hRef, pRef); err != nil {
			return nil, errInternal("task.update refs: " + err.Error())
		}
		if hRef != "" || pRef != "" {
			secrets, serr := e.resolveTaskSecrets(hRef, pRef)
			if serr != nil {
				return nil, serr
			}
			if hRef != "" {
				if aerr := e.sched.ApplyRuntimeSecrets(p.ID, secrets.headers, true, secrets.proxy, false); aerr != nil {
					return nil, errInternal("task.update headers: " + aerr.Error())
				}
			}
			if pRef != "" {
				if aerr := e.sched.ApplyRuntimeSecrets(p.ID, nil, false, secrets.proxy, true); aerr != nil {
					return nil, errInternal("task.update proxy: " + aerr.Error())
				}
			}
		}
	}
	if ed.sourceUrls != nil {
		if err := e.sched.UpdateTask(p.ID, scheduler.EditPatch{URIs: ed.sourceUrls}); err != nil {
			return nil, errInternal("task.update sourceUrls: " + err.Error())
		}
	}
	if ed.fileName != nil {
		if err := e.sched.SetTaskFileName(p.ID, *ed.fileName); err != nil {
			return nil, errState("task.update fileName: " + err.Error())
		}
	}
	e.observeLocked(true, true)
	s, found := e.lastSnap[p.ID]
	if !found {
		return nil, errInternal("task.update: summary missing after apply")
	}
	return TaskMutationResult{Task: s}, nil
}

// parseUpdatePatch requires patch to be a JSON object with at least one key.
func parseUpdatePatch(raw json.RawMessage) (map[string]json.RawMessage, *Error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || bytes.Equal(t, []byte("null")) || t[0] != '{' {
		return nil, errInvalid("patch must be an object with at least one field")
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(t, &m); err != nil {
		return nil, errInvalid("invalid patch: " + err.Error())
	}
	if len(m) == 0 {
		return nil, errInvalid("patch must contain at least one field")
	}
	return m, nil
}

// ---------------------------------------------------------------------------
// task.selectFiles / task.reorder
// ---------------------------------------------------------------------------

type taskSelectFilesParams struct {
	ID       string `json:"id"`
	Selected []int  `json:"selected"`
}

func (e *Engine) handleSelectFiles(raw json.RawMessage) (any, *Error) {
	var p taskSelectFilesParams
	if err := unmarshalParams(raw, &p); err != nil {
		return nil, err
	}
	if strings.TrimSpace(p.ID) == "" {
		return nil, errInvalid("id required")
	}
	sel, serr := validateSelectedFiles(p.Selected)
	if serr != nil {
		return nil, errInvalid(serr.Error())
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sched == nil || e.state != StateRunning {
		return nil, errState("engine not running")
	}
	t := e.sched.Get(p.ID)
	if t == nil {
		return nil, errNotFound("task not found: " + p.ID)
	}
	kind := taskKind(t)
	if kind != KindBT && kind != KindMagnet {
		return nil, errInvalid("task.selectFiles is only valid for bt/magnet tasks")
	}
	state := mapTaskState(t.State)
	if state == TaskCompleted || state == TaskFailed {
		return nil, errState("task is finished; selection can no longer be changed")
	}
	if state == TaskConnecting || state == TaskDownloading || state == TaskVerifying {
		return nil, errState("pause the task before changing file selection")
	}
	if err := e.sched.SelectBTFiles(p.ID, sel); err != nil {
		switch {
		case errors.Is(err, scheduler.ErrSelectEmpty), errors.Is(err, scheduler.ErrSelectNotBT):
			return nil, errInvalid(err.Error())
		case errors.Is(err, scheduler.ErrSelectFinished):
			return nil, errState(err.Error())
		default:
			return nil, errInternal("task.selectFiles: " + err.Error())
		}
	}
	e.observeLocked(true, true)
	s, found := e.lastSnap[p.ID]
	if !found {
		return nil, errInternal("task.selectFiles: summary missing after apply")
	}
	return TaskMutationResult{Task: s}, nil
}

type taskReorderParams struct {
	ID      string `json:"id"`
	ToIndex int    `json:"toIndex"`
}

func (e *Engine) handleReorder(raw json.RawMessage) (any, *Error) {
	var p taskReorderParams
	if err := unmarshalParams(raw, &p); err != nil {
		return nil, err
	}
	if strings.TrimSpace(p.ID) == "" {
		return nil, errInvalid("id required")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sched == nil || e.state != StateRunning {
		return nil, errState("engine not running")
	}
	if _, found := e.lastSnap[p.ID]; !found {
		return nil, errNotFound("task not found: " + p.ID)
	}
	if err := e.sched.Reorder(p.ID, p.ToIndex); err != nil {
		switch {
		case err == scheduler.ErrReorderOutOfRange:
			return nil, errInvalid("toIndex out of range")
		case err == scheduler.ErrReorderNotWaiting:
			return nil, errState("task is not waiting in the queue")
		default:
			return nil, errInternal("task.reorder: " + err.Error())
		}
	}
	return TaskReorderResult{OK: true}, nil
}

// ---------------------------------------------------------------------------
// url.probe（Q5）
// ---------------------------------------------------------------------------

const (
	urlProbeTimeout     = 5000 * time.Millisecond
	urlProbeMaxRedirect = 5
	urlProbeSniffBytes  = 512
)

type urlProbeParams struct {
	URL        string `json:"url"`
	HeadersRef string `json:"headersRef"`
	ProxyRef   string `json:"proxyRef"`
}

// handleUrlProbe 只读探查：不创建任务、不落盘；headersRef/proxyRef 解析出的
// 密钥只进请求头/代理，不落日志、不回显。
func (e *Engine) handleUrlProbe(raw json.RawMessage) (any, *Error) {
	var p urlProbeParams
	if err := unmarshalParams(raw, &p); err != nil {
		return nil, err
	}
	rawURL := strings.TrimSpace(p.URL)
	if rawURL == "" {
		return nil, errInvalid("url required")
	}
	lower := strings.ToLower(rawURL)
	if !isHTTPURL(lower) {
		return nil, errInvalid("url.probe only supports http/https URLs")
	}
	var headers map[string]string
	if strings.TrimSpace(p.HeadersRef) != "" || strings.TrimSpace(p.ProxyRef) != "" {
		secrets, serr := e.resolveTaskSecrets(strings.TrimSpace(p.HeadersRef), strings.TrimSpace(p.ProxyRef))
		if serr != nil {
			return nil, serr
		}
		headers = secrets.headers
	}

	client := &http.Client{
		Timeout: urlProbeTimeout,
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DisableCompression:    false,
			TLSHandshakeTimeout:   urlProbeTimeout,
			ResponseHeaderTimeout: urlProbeTimeout,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= urlProbeMaxRedirect {
				return fmt.Errorf("stopped after %d redirects", urlProbeMaxRedirect)
			}
			next := strings.ToLower(req.URL.Scheme)
			if next != "http" && next != "https" {
				return fmt.Errorf("non-http(s) redirect blocked")
			}
			return nil
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), urlProbeTimeout)
	defer cancel()
	req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if rerr != nil {
		return nil, errInvalid("invalid url: " + rerr.Error())
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Range", "bytes=0-"+strconv.Itoa(urlProbeSniffBytes-1))
	resp, herr := client.Do(req)
	if herr != nil {
		// LEAD 裁定② 2026-12-20：url.probe 失败/拒绝回 E_PROBE_FAILED，
		// detail 只带失败阶段与脱敏原因（不含 refs/头值/代理凭据）。
		stage := "request"
		if strings.Contains(herr.Error(), "redirect") {
			stage = "redirect"
		} else if isTimeoutErr(herr) {
			stage = "timeout"
		}
		return nil, errProbeFailed("url.probe failed at " + stage + " stage: " + redactURLString(herr.Error()))
	}
	defer resp.Body.Close()

	sniff := make([]byte, urlProbeSniffBytes)
	n, _ := io.ReadFull(io.LimitReader(resp.Body, urlProbeSniffBytes), sniff)
	body := sniff[:n]

	kind := KindHTTP
	ct := strings.TrimSpace(resp.Header.Get("Content-Type"))
	if strings.HasPrefix(strings.TrimSpace(string(body)), "#EXTM3U") ||
		strings.Contains(strings.ToLower(ct), "mpegurl") {
		kind = KindHLS // 建议值，用户可改（Q5）
	}

	res := ProbeResult{Kind: kind, ProbedAt: time.Now().Unix()}
	if ct != "" {
		v := ct
		res.ContentType = &v
	}
	code := resp.StatusCode
	res.StatusCode = &code
	final := resp.Request.URL.String()
	if final != "" && final != rawURL {
		res.FinalURL = &final
	}
	// totalBytes: Content-Range total 优先（Range 响应），其次 Content-Length。
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		if i := strings.LastIndex(cr, "/"); i >= 0 {
			if total, terr := strconv.ParseInt(cr[i+1:], 10, 64); terr == nil && total > 0 {
				res.TotalBytes = &total
			}
		}
	} else if cl := resp.Header.Get("Content-Length"); cl != "" {
		if n, terr := strconv.ParseInt(cl, 10, 64); terr == nil && n > 0 {
			res.TotalBytes = &n
		}
	}
	hint := probeFileNameHint(resp, rawURL)
	if hint != "" {
		res.FileNameHint = &hint
	}
	return res, nil
}

// isTimeoutErr classifies transport errors as the timeout stage (overall
// 5000ms budget, LEAD 裁定②).
func isTimeoutErr(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	return strings.Contains(err.Error(), "Client.Timeout")
}

// redactURLString strips URL userinfo (user:pass@host) from any URL text in
// an error string so environment proxy credentials are never echoed.
func redactURLString(s string) string {
	return regexp.MustCompile(`(?i)(https?|socks5h?)://[^/\s@]+@`).ReplaceAllString(s, "$1://[redacted]@")
}

// probeFileNameHint derives a file name from Content-Disposition (RFC 6266
// subset) or the final URL path basename. Header values never contain refs.
func probeFileNameHint(resp *http.Response, rawURL string) string {
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		for _, param := range strings.Split(cd, ";") {
			param = strings.TrimSpace(param)
			if strings.HasPrefix(strings.ToLower(param), "filename") {
				if i := strings.IndexByte(param, '='); i > 0 {
					name := strings.TrimSpace(param[i+1:])
					name = strings.Trim(name, `"`)
					if name != "" {
						return name
					}
				}
			}
		}
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	base := path.Base(u.Path)
	if base == "/" || base == "." || base == "" {
		return ""
	}
	return base
}

// ---------------------------------------------------------------------------
// task.get TaskDetail（v2，connectionList 命名与 connections 整数区分）
// ---------------------------------------------------------------------------

const (
	detailMaxFiles    = 512
	detailMaxPeers    = 200
	detailMaxConns    = 100
	detailMaxSegments = 512
	detailMaxTrackers = 100
)

// fillTaskDetailLocked fills the optional detail blocks per the include
// selectors (empty include = summary only). Caller holds e.mu.
func (e *Engine) fillTaskDetailLocked(d *TaskDetail, t *scheduler.Task, include []string) {
	if t == nil {
		return
	}
	want := map[string]bool{}
	for _, inc := range include {
		want[inc] = true
	}
	d.SourceUrls = append([]string(nil), t.URIs...)
	if es := t.ElapsedSec(); es > 0 {
		v := es
		d.ElapsedSec = &v
	}
	if hub := t.ConnHub(); hub != nil {
		conns := hub.Latest()
		if want["connections"] && len(conns) > 0 {
			list := make([]ConnectionEntry, 0, len(conns))
			for _, c := range conns {
				list = append(list, ConnectionEntry{
					ID:      fmt.Sprintf("c%d", c.Index),
					URL:     c.SourceURL,
					Remote:  c.Addr,
					State:   mapConnectionState(c.State),
					DownBps: int64(c.DownBPS),
					UpBps:   int64(c.UpBPS),
					Source:  c.Kind,
				})
			}
			truncated := len(list) > detailMaxConns
			if truncated {
				list = list[:detailMaxConns]
			}
			d.ConnectionList = &list
			if truncated {
				d.Truncated = append(d.Truncated, "connections")
			}
		}
		if want["peers"] {
			list := make([]PeerEntry, 0, len(conns))
			for _, c := range conns {
				if c.Kind != "bt" {
					continue
				}
				pe := PeerEntry{Address: c.Addr, Client: c.Host, DownBps: int64(c.DownBPS), UpBps: int64(c.UpBPS)}
				pm := int(c.Progress * 1000)
				pe.ProgressPermille = &pm
				list = append(list, pe)
			}
			truncated := len(list) > detailMaxPeers
			if truncated {
				list = list[:detailMaxPeers]
			}
			if len(list) > 0 {
				d.Peers = &list
			}
			if truncated {
				d.Truncated = append(d.Truncated, "peers")
			}
		}
	}
	if want["segments"] {
		segs := t.SegSnapshot()
		if len(segs) > 0 {
			list := make([]SegmentEntry, 0, len(segs))
			for _, s := range segs {
				list = append(list, SegmentEntry{
					Index:          int(s.ID),
					StartByte:      s.Start,
					EndByte:        s.End,
					CompletedBytes: s.Done,
					State:          segmentState(s),
				})
			}
			truncated := len(list) > detailMaxSegments
			if truncated {
				list = list[:detailMaxSegments]
			}
			d.Segments = &list
			if truncated {
				d.Truncated = append(d.Truncated, "segments")
			}
		}
	}
	if want["files"] || want["trackers"] {
		btSession := t.BTSession()
		if want["files"] && btSession != nil {
			files := btSession.Files()
			if len(files) > 0 {
				list := make([]FileEntry, 0, len(files))
				for _, f := range files {
					list = append(list, FileEntry{
						Index:          f.Index,
						Path:           f.Path,
						LengthBytes:    f.Length,
						CompletedBytes: f.Completed,
						Selected:       f.Selected,
					})
				}
				truncated := len(list) > detailMaxFiles
				if truncated {
					list = list[:detailMaxFiles]
				}
				d.Files = &list
				if truncated {
					d.Truncated = append(d.Truncated, "files")
				}
			}
		}
		if want["trackers"] {
			list := trackerDetailEntries(t, detailMaxTrackers)
			if len(list) > 0 {
				d.Trackers = &list
			}
		}
	}
}

// trackerDetailEntries fills the v2 TrackerEntry list. S2b2: a live BT session
// exposes the aggregate announce face (bt.Torrent.TrackerFace) first — states
// are task-level aggregates (idle/working/error/disabled per the v2 enum),
// NOT per-tracker announce results (upstream anacrolix/torrent has no
// per-tracker announce API; the face honestly derives from observable
// aggregates + the H-53 health removal set). The static magnet tr= derivation
// stays as fallback for sessions without a face.
func trackerDetailEntries(t *scheduler.Task, max int) []TrackerEntry {
	if bt := t.BTSession(); bt != nil {
		if face := bt.TrackerFace(max); len(face) > 0 {
			return trackerEntriesFromFace(face)
		}
	}
	return magnetTrackerEntries(t.URIs, max)
}

// trackerEntriesFromFace maps the bt aggregate announce face onto v2
// TrackerEntry values (pure; unit-tested — state strings are the v2 enum).
func trackerEntriesFromFace(face []bt.AnnounceEntry) []TrackerEntry {
	out := make([]TrackerEntry, 0, len(face))
	for _, f := range face {
		e := TrackerEntry{URL: f.URL, State: f.State}
		if f.LastError != "" {
			e.LastError = f.LastError
		}
		out = append(out, e)
	}
	return out
}

// magnetTrackerEntries derives tracker entries from the task's magnet URI
// tr= parameters (Q6 scheme whitelist: udp/http/https only).
func magnetTrackerEntries(uris []string, max int) []TrackerEntry {
	for _, raw := range uris {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || !strings.EqualFold(u.Scheme, "magnet") {
			continue
		}
		out := make([]TrackerEntry, 0, len(u.Query()["tr"]))
		for _, tr := range u.Query()["tr"] {
			if !scheduler.ValidTrackerURL(tr) {
				continue
			}
			out = append(out, TrackerEntry{URL: tr, State: "announcing"})
			if max > 0 && len(out) >= max {
				return out
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil
}

func segmentState(s segmenter.Segment) string {
	total := s.End - s.Start + 1
	switch {
	case s.Done >= total && total > 0:
		return "done"
	case s.Done > 0:
		return "downloading"
	default:
		return "waiting"
	}
}

// mapConnectionState projects segmenter ConnInfo.State (HTTP/BT free-form)
// onto the closed v2 ConnectionState enum (connecting|active|idle|error).
// S4 contract-runner 真实 adapter 负例/正例实证：ConnHub 快照里出现
// "downloading" 等内部态直接透传违反 v2 schema enum，故在此收敛。
// S5 收紧（W-13 v2）：引擎 ConnInfo.State 闭集共 9 态（conninfo.go 状态字典：
// http: connecting/downloading/backoff/banned/idle/done；bt: transferring/connected/stalled），
// 全部逐一映射，不留偏宽松透传。default 只进"真未知态"——按 v2 schema 枚举
// （connecting|active|idle|error）回落到最保守的 connecting（过渡态，
// 不向 UI 断言 active/idle/error 任何一种错误语义）。
func mapConnectionState(state string) string {
	switch state {
	case "connecting":
		return "connecting"
	case "downloading", "transferring", "connected":
		return "active"
	case "idle", "done", "stalled":
		return "idle"
	case "backoff", "banned":
		return "error"
	default:
		// 真未知态：保守回落 connecting（S5 裁定①，负例单测锁定）
		return "connecting"
	}
}

// ---------------------------------------------------------------------------
// v2 信封分发器（Q1 硬切）
// ---------------------------------------------------------------------------

type envelopeV2 struct {
	V         *int            `json:"v"`
	Method    string          `json:"method"`
	Params    json.RawMessage `json:"params"`
	ID        *string         `json:"id"`
	TimeoutMs *int            `json:"timeoutMs"`
}

type responseEnvelope struct {
	V      int     `json:"v"`
	ID     *string `json:"id,omitempty"`
	Result any     `json:"result,omitempty"`
	Error  *Error  `json:"error,omitempty"`
}

// CallEnvelope accepts one JSON request envelope and returns one JSON response
// envelope. Envelope routing (v1 fail-closed): v=1 → v1 envelope E_VERSION;
// v=2 → dispatch (v2 result fields); v>=3 → v2 envelope E_VERSION; missing/
// invalid v → v2 envelope E_VERSION. This is the Go-level entry the S3 FFI
// layer will bridge; it never mutates the legacy Engine.Call path.
func (e *Engine) CallEnvelope(raw []byte) json.RawMessage {
	var env envelopeV2
	jsonErr := json.Unmarshal(bytes.TrimSpace(raw), &env)
	v2Err := func(code, detail string) json.RawMessage {
		b, _ := json.Marshal(responseEnvelope{V: 2, ID: env.ID, Error: NewError(code, detail)})
		return b
	}
	if jsonErr != nil {
		return v2Err(ErrInvalid, "invalid request envelope")
	}
	if env.V == nil {
		return v2Err(ErrVersion, "request envelope is missing v (v2 hard cut)")
	}
	switch {
	case *env.V == 1:
		b, _ := json.Marshal(responseEnvelope{V: 1, ID: env.ID,
			Error: NewError(ErrVersion, "contract v2 required; v1 requests are no longer served")})
		return b
	case *env.V == 2:
		// dispatch below
	case *env.V >= 3:
		return v2Err(ErrVersion, fmt.Sprintf("unsupported contract version %d", *env.V))
	default:
		return v2Err(ErrVersion, fmt.Sprintf("invalid contract version %d", *env.V))
	}

	e.v2Mode.Store(true)
	result, cerr := e.callV2Method(env.Method, env.Params)
	resp := responseEnvelope{V: 2, ID: env.ID}
	if cerr != nil {
		resp.Error = cerr
	} else {
		resp.Result = result
	}
	b, _ := json.Marshal(resp)
	return b
}

// callV2Method routes one v2 method. The v2-only methods (task.update,
// task.selectFiles, task.reorder, url.probe) live here; shared methods
// delegate to the v2-mode handlers so summaries/events carry v2 fields.
func (e *Engine) callV2Method(method string, params json.RawMessage) (any, *Error) {
	method = strings.TrimSpace(method)
	if method == "" {
		return nil, errInvalid("missing method")
	}
	switch method {
	case "engine.info":
		return e.InfoV2(), nil
	case "engine.start":
		return e.Start(params)
	case "engine.stop":
		return e.Stop(params)
	case "task.add":
		return e.handleTaskAddV2(params)
	case "task.list":
		return e.handleTaskList(params)
	case "task.get":
		return e.handleTaskGetV2(params)
	case "task.action":
		return e.handleTaskActionV2(params)
	case "task.selectFiles":
		return e.handleSelectFiles(params)
	case "task.update":
		return e.handleTaskUpdate(params)
	case "task.reorder":
		return e.handleReorder(params)
	case "settings.get":
		return e.handleSettingsGetV2(params)
	case "settings.patch":
		return e.handleSettingsPatch(params)
	case "queue.stats":
		return e.handleQueueStats(), nil
	case "events.resync":
		return e.handleEventsResync(params)
	case "url.probe":
		return e.handleUrlProbe(params)
	default:
		return nil, errInvalid("unknown method: " + method)
	}
}
