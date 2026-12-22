// Package gateway implements the "Harmony 壳 ↔ PC 引擎" gateway access plane:
// an HTTP(S) JSON-RPC v2 bridge in front of internal/enginefacade so the
// mobile ArkWeb shell can drive the desktop engine over the LAN.
//
// Endpoints (all token-gated, no anonymous surface):
//   POST /gw/pair    — pairing handshake: token verify + engine.info (v2)
//   POST /gw/rpc     — JSON-RPC v2 envelope pass-through to Engine.CallEnvelope
//                      (task.add/list/get/update/... full v2 semantics)
//   GET  /gw/events  — SSE stream of facade events (task.upsert/task.notify/
//                      engine.state/queue.stats/...) + initial resync snapshot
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
	"strings"
	"sync"
	"time"

	"github.com/xdownload/xdownload/internal/enginefacade"
)

const maxRequestBytes = 1 << 20 // 1 MiB

// Server is one gateway instance bound to one engine.
type Server struct {
	eng   *enginefacade.Engine
	token string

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

	srv := &http.Server{Handler: mux}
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
	fl, ok := w.(http.Flusher)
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
