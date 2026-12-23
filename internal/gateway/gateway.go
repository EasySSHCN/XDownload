// Package gateway implements the "Harmony 壳 ↔ PC 引擎" gateway access plane:
// an HTTP(S) JSON-RPC v2 bridge in front of internal/enginefacade so the
// mobile ArkWeb shell can drive the desktop engine over the LAN.
//
// Endpoints (all token-gated, no anonymous surface):
//
//	POST /gw/pair    — pairing handshake: token verify + engine.info (v2)
//	POST /gw/rpc     — JSON-RPC v2 envelope pass-through to Engine.CallEnvelope
//	                   (task.add/list/get/update/... full v2 semantics)
//	GET  /gw/events  — SSE stream of facade events (task.upsert/task.notify/
//	                   engine.state/queue.stats/...) + initial resync snapshot
//
// Security model:
//   - token 必配：三个端点全部要求 token（Bearer / X-Download-Token / ?token=），
//     与 internal/rpc aria2 兼容 ?token= 口径一致；401 响应体不带 token 内容。
//   - 默认只绑 127.0.0.1；LAN 绑定必须显式传非回环 bind（Start 返回的实际地址
//     由调用方打印/记录），无 0.0.0.0 隐式面。
//   - 网关不落盘任何凭证；token 由调用方（桌面引擎，token 单源化
//     internal/config/token.go）传入。
package gateway

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/xdownload/xdownload/internal/enginefacade"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"
)

const maxRequestBytes = 1 << 20 // 1 MiB

// Server is one gateway instance bound to one engine.
type Server struct {
	eng   *enginefacade.Engine
	token string

	// GWRUN2-UI-20261223：可选 WebUI 静态面（gwrun2 壳 ArkWeb 根路径加载）与
	// legacy /jsonrpc 兼容路由（壳 EngineWatch/卡片 aria2.* 口径）。两者默认
	// 关闭——桌面/单测既有面零行为差异，gwrun2 经 SetWebUI/EnableLegacyJSONRPC 打开。
	webUI      http.Handler
	legacyRPC  bool
	accessLogf func(string, ...any)

	mu  sync.Mutex
	srv *http.Server
	ln  net.Listener
}

// New creates a gateway for the engine. Token must be non-empty.
func New(eng *enginefacade.Engine, token string) (*Server, error) {
	if eng == nil {
		return nil, errors.New("gateway: nil engine")
	}
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("gateway: empty token (token 必配，无匿名面)")
	}
	return &Server{eng: eng, token: token}, nil
}

// SetWebUI mounts the given handler at "/" (WebUI 静态面). Call before Start.
// nil（默认）= 不挂载，根路径保持 404 —— 与引入前零行为差异。
func (s *Server) SetWebUI(h http.Handler) { s.webUI = h }

// EnableLegacyJSONRPC mounts POST /jsonrpc (aria2 兼容子集桥接 enginefacade，
// 供壳 EngineWatch/SpeedCard `aria2.tellActive/tellWaiting/tellStopped` 轮询)。
// Call before Start. 默认关闭。
func (s *Server) EnableLegacyJSONRPC() { s.legacyRPC = true }

// SetAccessLog installs a per-request logger ("METHOD PATH -> status dur").
// Query 串一律不落日志（token 不外泄）。nil（默认）= 不打点。
func (s *Server) SetAccessLog(f func(string, ...any)) { s.accessLogf = f }

// Start listens and serves. bind is a host:port; use 127.0.0.1:0 for loopback
// self-tests. Returns the resolved address. The HTTP server runs in the
// background; Close shuts it down.
func (s *Server) Start(bind string) (string, error) {
	if bind == "" {
		bind = "127.0.0.1:0"
	}
	ln, err := net.Listen("tcp", bind)
	if err != nil {
		return "", fmt.Errorf("gateway: listen %s: %w", bind, err)
	}
	if isLoopbackBind(bind) && !isLoopbackAddr(ln.Addr().String()) {
		ln.Close()
		return "", fmt.Errorf("gateway: loopback bind requested but resolved to %s", ln.Addr())
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/gw/pair", s.handlePair)
	mux.HandleFunc("/gw/rpc", s.handleRPC)
	mux.HandleFunc("/gw/events", s.handleEvents)
	if s.webUI != nil {
		// GW3-FIX-20261223 缺口①：双前缀兼容。壳 gwBase=/gw/ 形态下 ArkWeb
		// 相对路径/直连可能打到无前缀端点（/pair /rpc /events），与 /gw/* 同
		// handler 双挂。仅在挂了 WebUI（gwrun2 壳场景）时开放，桌面/单测默认
		// 面保持零行为差异。
		mux.HandleFunc("/pair", s.handlePair)
		mux.HandleFunc("/rpc", s.handleRPC)
		mux.HandleFunc("/events", s.handleEvents)
	}
	if s.legacyRPC {
		// GW3-FIX-20261223 缺口③：legacy jsonrpc 双口径。gwrun2 挂 /jsonrpc，
		// 壳 EngineWatch 拼 gwBase(/gw/)+jsonrpc=/gw/jsonrpc —— 两口径同 handler
		// 双挂，任一侧 200。
		mux.HandleFunc("/jsonrpc", s.handleLegacyJSONRPC)
		mux.HandleFunc("/gw/jsonrpc", s.handleLegacyJSONRPC)
	}
	if s.webUI != nil {
		// gwrun2 壳 ArkWeb 根路径：dist 内 index.html 的资源引用为相对路径
		// （app.css?v=…、app.js?v=…、icon.png），根挂载直接兼容。已知 API
		// 前缀（/gw/* /pair /rpc /events /jsonrpc）已在上面精确注册，不会
		// 落到这里；其余 GET/HEAD 由 webui.Handler 的 SPA fallback 兜底
		// （GW3-FIX-20261223：修 GET /gw → 404，任意相对资源 → index.html）。
		mux.Handle("/", s.webUI)
	}

	var handler http.Handler = mux
	if s.accessLogf != nil {
		handler = s.accessLogMiddleware(mux)
	}

	// h2c 明文 HTTP/2 兼容（2026-12-23）：HarmonyOS NETSTACK 会以 h2c
	// 先验知识（httpVer:2）直连明文端口，裸 ServeMux 会把 h2 preface
	// `PRI *` 当未知路径 → 404。包 h2c.NewHandler 后 h2c 与 HTTP/1.1
	// 客户端两可，v1/v2 契约不变。
	srv := &http.Server{Handler: h2c.NewHandler(handler, &http2.Server{})}
	s.mu.Lock()
	s.ln = ln
	s.srv = srv
	s.mu.Unlock()
	go func() { _ = srv.Serve(ln) }()
	return ln.Addr().String(), nil
}

// Close shuts the HTTP server down. Idempotent.
func (s *Server) Close() {
	s.mu.Lock()
	srv, ln := s.srv, s.ln
	s.mu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
	if ln != nil {
		_ = ln.Close()
	}
}

func isLoopbackBind(bind string) bool {
	host, _, err := net.SplitHostPort(bind)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// tokenOf extracts the caller token (Bearer header, X-Download-Token header,
// or ?token= aria2-compatible query param).
func tokenOf(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	if len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	if t := r.Header.Get("X-Download-Token"); t != "" {
		return strings.TrimSpace(t)
	}
	return strings.TrimSpace(r.URL.Query().Get("token"))
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{"code": code, "message": msg},
	})
}

// authorize enforces the token on every endpoint. 401 with a generic message;
// no echo of the expected token.
func (s *Server) authorize(w http.ResponseWriter, r *http.Request) bool {
	if tokenOf(r) == s.token {
		return true
	}
	writeErr(w, http.StatusUnauthorized, "E_INVALID", "unauthorized: token required (pair first)")
	return false
}

// handlePair — POST /gw/pair. On success returns the v2 engine.info result so
// the shell can pin contractVersion/minClientVersion/caps at pairing time.
func (s *Server) handlePair(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "E_INVALID", "POST required")
		return
	}
	if !s.authorize(w, r) {
		return
	}
	info := s.eng.InfoV2()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"v":      2,
		"paired": true,
		"engine": info,
	})
}

// handleRPC — POST /gw/rpc. Body must be a v2 contract envelope
// {v:2,id,method,params,timeoutMs}; the raw engine response
// ({v,id,result?,error?}) is passed through untouched so field semantics stay
// single-sourced in enginefacade.
func (s *Server) handleRPC(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "E_INVALID", "POST required")
		return
	}
	if !s.authorize(w, r) {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBytes+1))
	if err != nil || int64(len(raw)) > maxRequestBytes {
		writeErr(w, http.StatusBadRequest, "E_PAYLOAD_TOO_LARGE", "request body too large")
		return
	}
	var probe struct {
		V      *int `json:"v"`
		Method string
	}
	if json.Unmarshal(raw, &probe) != nil || probe.V == nil {
		writeErr(w, http.StatusBadRequest, "E_VERSION", "request envelope is missing v (v2 hard cut)")
		return
	}
	resp := s.eng.CallEnvelope(raw)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(resp)
}

// handleEvents — GET /gw/events. Server-Sent Events stream of facade events.
// On connect an initial `event: resync` frame carries the full snapshot
// (events.resync semantics: tasks + stats + sessionSeq/seq + reset), then every
// subscribed facade event is forwarded as a `data:` frame. The shell maps
// task.upsert/task.notify/engine.state onto the NxdShellEvents 7-callback push
// face (nxdOnTaskUpsert / nxdOnEngineState / nxdOnProgress ...).
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "E_INVALID", "GET required")
		return
	}
	if !s.authorize(w, r) {
		return
	}
	fl, ok := flusherOf(w)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "E_INTERNAL", "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ctx := r.Context()
	// resync snapshot first so late joiners get the current state.
	snap := s.eng.CallEnvelope([]byte(`{"v":2,"method":"events.resync","params":{}}`))
	fmt.Fprintf(w, "event: resync\ndata: %s\n\n", snap)
	fl.Flush()

	ch := make(chan string, 256)
	ticket, ferr := s.eng.Subscribe(func(eventJSON string) {
		select {
		case ch <- eventJSON:
		default: // slow consumer: drop progress-class frames, resync covers it
		}
	})
	if ferr != nil {
		writeErr(w, http.StatusInternalServerError, "E_INTERNAL", ferr.Error())
		return
	}
	defer s.eng.Unsubscribe(ticket)

	keepAlive := time.NewTicker(15 * time.Second)
	defer keepAlive.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-ch:
			fmt.Fprintf(w, "data: %s\n\n", ev)
			fl.Flush()
		case <-keepAlive.C:
			fmt.Fprint(w, ": keepalive\n\n")
			fl.Flush()
		}
	}
}

// ─── legacy /jsonrpc 兼容面（GWRUN2-UI-20261223）────────────────────────
//
// 壳 EngineWatch/SpeedCardAbility 走桌面引擎 legacy RPC v1 口径：
//   POST <base>jsonrpc  body {jsonrpc:"2.0", id, method:"aria2.*", params:[]}
//   header Authorization: Bearer <token>
// enginefacade 无 aria2.* 分发面，故此处做最小桥接（单源语义仍取 facade）：
//   aria2.tellActive   → Call task.list{filter:"active"}   status=active
//   aria2.tellWaiting  → waiting+paused 合并                status=waiting/paused
//   aria2.tellStopped  → completed+failed 合并              status=complete/error
//   aria2.getGlobalStat → queue.stats + task.list 过滤计数（aria2 字段名；
//     numWaiting=waiting+paused，numStopped=completed+failed，与桌面
//     scheduler.GlobalStat 同口径）。GW-BADGE-FIX-20261223：此前
//     numStopped 错取 st.Paused，完成页签徽标恒 0。
// 其余方法 → JSON-RPC -32601（不在桥接面，避免越权放大）。token 门禁与
// /gw/pair 同源（authorize），401 语义一致。

type legacyJSONRPCRequest struct {
	JSONRPC string            `json:"jsonrpc"`
	ID      json.RawMessage   `json:"id"`
	Method  string            `json:"method"`
	Params  []json.RawMessage `json:"params"`
}

// ariaStatusOf maps a facade TaskState onto the aria2 standard status
// vocabulary（complete/error），与引擎 /jsonrpc 透出层（internal/rpc
// taskstatus_aria_test.go）及 WebUI tabStatuses（stopped=["complete","error"]）
// 同词表。GW-LIST-FIX-20261223：此前 completed→"done" 导致 WebUI 完成页签
// 把列表项全部按状态不匹配丢弃（下载 0/等待 0/完成 0/暂无任务）。
func ariaStatusOf(state string) string {
	switch state {
	case enginefacade.TaskDownloading, enginefacade.TaskConnecting, enginefacade.TaskVerifying:
		return "active"
	case enginefacade.TaskWaiting:
		return "waiting"
	case enginefacade.TaskPaused:
		return "paused"
	case enginefacade.TaskCompleted:
		return "complete"
	case enginefacade.TaskFailed:
		return "error"
	}
	return state
}

func ariaI64(v int64) string { return strconv.FormatInt(v, 10) }

// ariaTaskFromSummary projects one facade TaskSummary onto the aria2 task shape
// consumed by enginewatch.ets (gid/status/totalLength/completedLength/
// downloadSpeed/files[0].path/bittorrent.info.name).
func ariaTaskFromSummary(t enginefacade.TaskSummary) map[string]any {
	total := ""
	if t.TotalBytes != nil {
		total = ariaI64(*t.TotalBytes)
	}
	out := map[string]any{
		"gid":             t.ID,
		"status":          ariaStatusOf(t.State),
		"totalLength":     total,
		"completedLength": ariaI64(t.CompletedBytes),
		"downloadSpeed":   ariaI64(t.SpeedBps),
		"files": []map[string]any{{
			"path":            t.RelPath,
			"length":          total,
			"completedLength": ariaI64(t.CompletedBytes),
		}},
	}
	if t.Kind == enginefacade.KindBT || t.Kind == enginefacade.KindMagnet {
		out["bittorrent"] = map[string]any{"info": map[string]any{"name": t.Name}}
	}
	return out
}

// handleLegacyJSONRPC — POST /jsonrpc（EnableLegacyJSONRPC 挂载）。
func (s *Server) handleLegacyJSONRPC(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.writeLegacyError(w, nil, -32600, "POST required")
		return
	}
	if !s.authorize(w, r) {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBytes+1))
	if err != nil || int64(len(raw)) > maxRequestBytes {
		s.writeLegacyError(w, nil, -32700, "request body too large")
		return
	}
	var req legacyJSONRPCRequest
	if json.Unmarshal(raw, &req) != nil {
		s.writeLegacyError(w, nil, -32700, "invalid JSON-RPC request")
		return
	}
	// aria2 位置参数口径：params[0] 可为 "token:xxx"（与 Authorization 头二选一）；
	// 请求已过 authorize（头/query 均已受理），tell* 桥接面无其余参数语义，位置参数忽略。

	id := json.RawMessage("null")
	if len(req.ID) > 0 {
		id = req.ID
	}

	var result any
	var hasResult bool
	switch req.Method {
	case "aria2.tellActive":
		items, lerr := s.legacyTaskList("active")
		if lerr != nil {
			s.writeLegacyError(w, id, -32000, lerr.Detail)
			return
		}
		result, hasResult = items, true
	case "aria2.tellWaiting":
		wait, lerr := s.legacyTaskList("waiting")
		if lerr == nil {
			paused, perr := s.legacyTaskList("paused")
			if perr == nil {
				wait = append(wait, paused...)
			}
		} else {
			s.writeLegacyError(w, id, -32000, lerr.Detail)
			return
		}
		result, hasResult = wait, true
	case "aria2.tellStopped":
		done, lerr := s.legacyTaskList("completed")
		if lerr == nil {
			failed, ferr := s.legacyTaskList("failed")
			if ferr == nil {
				done = append(done, failed...)
			}
		} else {
			s.writeLegacyError(w, id, -32000, lerr.Detail)
			return
		}
		result, hasResult = done, true
	case "aria2.getGlobalStat":
		st, serr := s.legacyQueueStats()
		if serr != nil {
			s.writeLegacyError(w, id, -32000, serr.Detail)
			return
		}
		// GW-BADGE-FIX-20261223：queue.stats 只含 active/waiting/paused；aria2
		// 语义 numWaiting 含暂停、numStopped 为终态（completed+failed），与
		// 桌面 scheduler.GlobalStat / WebUI 徽标（app.js tabCounts）同口径。
		stopped, lerr := s.legacyTaskCount("completed")
		if lerr != nil {
			s.writeLegacyError(w, id, -32000, lerr.Detail)
			return
		}
		if failed, ferr := s.legacyTaskCount("failed"); ferr == nil {
			stopped += failed
		}
		result, hasResult = map[string]any{
			"downloadSpeed": ariaI64(st.SpeedBps),
			"uploadSpeed":   ariaI64(st.SessionUp),
			"numActive":     strconv.Itoa(st.Active),
			"numWaiting":    strconv.Itoa(st.Waiting + st.Paused),
			"numStopped":    strconv.Itoa(stopped),
		}, true
	default:
		s.writeLegacyError(w, id, -32601, "unknown method: "+req.Method)
		return
	}
	s.writeLegacyResult(w, id, result, hasResult)
}

// legacyTaskList — one filter projection to the aria task shape.
func (s *Server) legacyTaskList(filter string) ([]map[string]any, *enginefacade.Error) {
	params, _ := json.Marshal(map[string]any{"filter": filter, "limit": 200})
	res, ferr := s.eng.Call("task.list", params)
	if ferr != nil {
		return nil, ferr
	}
	list, ok := res.(enginefacade.TaskListResult)
	if !ok {
		return nil, enginefacade.NewError(enginefacade.ErrInternal, "unexpected task.list result")
	}
	out := make([]map[string]any, 0, len(list.Items))
	for _, t := range list.Items {
		out = append(out, ariaTaskFromSummary(t))
	}
	return out, nil
}

// legacyTaskCount returns the total number of tasks matching one
// task.list filter (v2 Total, independent of the page limit).
func (s *Server) legacyTaskCount(filter string) (int, *enginefacade.Error) {
	params, _ := json.Marshal(map[string]any{"filter": filter, "limit": 1})
	res, ferr := s.eng.Call("task.list", params)
	if ferr != nil {
		return 0, ferr
	}
	list, ok := res.(enginefacade.TaskListResult)
	if !ok {
		return 0, enginefacade.NewError(enginefacade.ErrInternal, "unexpected task.list result")
	}
	return list.Total, nil
}

func (s *Server) legacyQueueStats() (enginefacade.QueueStats, *enginefacade.Error) {
	res, ferr := s.eng.Call("queue.stats", []byte("{}"))
	if ferr != nil {
		return enginefacade.QueueStats{}, ferr
	}
	st, ok := res.(enginefacade.QueueStats)
	if !ok {
		return enginefacade.QueueStats{}, enginefacade.NewError(enginefacade.ErrInternal, "unexpected queue.stats result")
	}
	return st, nil
}

func (s *Server) writeLegacyResult(w http.ResponseWriter, id json.RawMessage, result any, has bool) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	payload := map[string]any{"jsonrpc": "2.0", "id": id}
	if has {
		payload["result"] = result
	}
	_ = json.NewEncoder(w).Encode(payload)
}

// writeLegacyError emits a JSON-RPC error envelope with HTTP 200 (aria2 兼容：
// JSON-RPC 错误走信封 error 字段，壳解析 env.error 分支；token 401 仍走 HTTP 401)。
func (s *Server) writeLegacyError(w http.ResponseWriter, id json.RawMessage, code int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": code, "message": msg},
	}
	_ = json.NewEncoder(w).Encode(payload)
}

// accessLogMiddleware logs one line per request: "REQ METHOD PATH -> status dur".
// 仅记 path，不记 query（token 不外泄）。
func (s *Server) accessLogMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		s.accessLogf("REQ %s %s -> %d %s", r.Method, r.URL.Path, rec.status, time.Since(start).Round(time.Millisecond))
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status  int
	written bool
}

func (r *statusRecorder) WriteHeader(code int) {
	if !r.written {
		r.status = code
		r.written = true
	}
	r.ResponseWriter.WriteHeader(code)
}

// Flush GW3-FIX-20261223 缺口②：statusRecorder 只嵌入 http.ResponseWriter
// 接口，h2c/http2 底层 writer 的 Flusher 能力被静态类型遮蔽——handleEvents
// 断言失败 → /gw/events 恒 500 "streaming unsupported"。显式透传 Flush，
// 并提供 Unwrap 供 flusherOf 逐层探测底层 Flusher。
func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap exposes the wrapped ResponseWriter for Flusher probing.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// flusherOf probes the response writer chain (including wrappers such as
// statusRecorder) for http.Flusher support. 访问日志中间件包一层后底层
// h2c writer 仍支持 Flush —— 只有全链都无 Flusher 才判 streaming unsupported。
func flusherOf(w http.ResponseWriter) (http.Flusher, bool) {
	for {
		if f, ok := w.(http.Flusher); ok {
			return f, true
		}
		type unwrapper interface{ Unwrap() http.ResponseWriter }
		u, ok := w.(unwrapper)
		if !ok {
			return nil, false
		}
		w = u.Unwrap()
	}
}
