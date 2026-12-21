// Package engineffi implements the Go core of the stable XDownload C ABI
// (v1, increment 1; the ABI version constant stays 1 for contract v2 — new
// contract surface rides the existing xd_call JSON channel).  cmd/xdengine
// wraps these functions with cgo //export definitions; tests use this
// package directly on the host.
//
// Threading: Call/Subscribe/Unsubscribe/Destroy are safe for concurrent use
// across handles.  Event callbacks registered via Subscribe are invoked
// serially on the engine's single event goroutine; a callback must not block
// and must not call back into the same engine synchronously.
package engineffi

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/xdownload/xdownload/internal/enginefacade"
)

const (
	// ABI is xd_abi_version(); incremented only on breaking C ABI changes.
	ABI = 1
	// ContractVersion is the JSON contract version (envelope v).
	ContractVersion = 1
	// MaxPayloadBytes is the contract limit for xd_call request/response JSON.
	MaxPayloadBytes = 64 * 1024
)

// EventSink receives one serialized event envelope per call.  In
// cmd/xdengine this closure forwards to the host's C function pointer.
type EventSink func(eventJSON string)

type createConfig struct {
	DataDir  string `json:"dataDir"`
	WorkDir  string `json:"workDir"`
	LogLevel string `json:"logLevel"`
}

type handleEntry struct {
	mu     sync.RWMutex
	eng    *enginefacade.Engine
	closed bool
}

var (
	registry struct {
		mu      sync.Mutex
		handles map[uint64]*handleEntry
	}
	nextID atomic.Uint64
)

func init() {
	registry.handles = map[uint64]*handleEntry{}
}

// AbiVersion returns the C ABI version.
func AbiVersion() uint32 { return ABI }

type responseEnvelope struct {
	V      int                 `json:"v"`
	OK     bool                `json:"ok"`
	Result json.RawMessage     `json:"result,omitempty"`
	Error  *enginefacade.Error `json:"error,omitempty"`
}

func errorEnvelope(err *enginefacade.Error) string {
	if err == nil {
		err = enginefacade.NewError(enginefacade.ErrInternal, "nil error")
	}
	b, mErr := json.Marshal(responseEnvelope{V: ContractVersion, OK: false, Error: err})
	if mErr != nil {
		return `{"v":1,"ok":false,"error":{"code":"E_INTERNAL","retryable":true,"detail":"envelope_marshal_failed"}}`
	}
	return string(b)
}

func envelopeErr(code, detail string) string {
	return errorEnvelope(enginefacade.NewError(code, detail))
}

// Create implements xd_create.  configJSON is optional; when present it must
// be a JSON object with dataDir/workDir/logLevel.  Returns 0 on invalid config
// or construction failure.
func Create(configJSON string) uint64 {
	cfg := createConfig{}
	s := strings.TrimSpace(configJSON)
	if s != "" && s != "null" {
		if s[0] != '{' {
			return 0
		}
		if err := json.Unmarshal([]byte(s), &cfg); err != nil {
			return 0
		}
	}
	if cfg.LogLevel != "" {
		switch cfg.LogLevel {
		case "debug", "info", "warn", "error":
		default:
			return 0
		}
	}
	eng, err := enginefacade.New(enginefacade.Options{
		DataDir:  strings.TrimSpace(cfg.DataDir),
		WorkDir:  strings.TrimSpace(cfg.WorkDir),
		LogLevel: cfg.LogLevel,
	})
	if err != nil {
		return 0
	}
	id := nextID.Add(1)
	registry.mu.Lock()
	registry.handles[id] = &handleEntry{eng: eng}
	registry.mu.Unlock()
	return id
}

func lookup(h uint64) *handleEntry {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	return registry.handles[h]
}

// Call implements xd_call.  rc semantics:
//
//	0  - the call ran; outJSON holds the ok:true envelope, or errJSON holds
//	     the ok:false envelope for business errors (E_INVALID, E_NOT_FOUND, ...).
//	<0 - protocol/transport failure before dispatch (unknown handle, missing
//	     method); errJSON still carries a valid error envelope when possible.
//
// The request/response payload limit (64 KB) is enforced here.
func Call(h uint64, method, paramsJSON string) (outJSON, errJSON string, rc int32) {
	outJSON, errJSON, rc = callInner(h, method, paramsJSON)
	if r := recover(); r != nil {
		outJSON = ""
		errJSON = envelopeErr(enginefacade.ErrInternal, fmt.Sprintf("panic: %v", r))
		rc = 0
	}
	return outJSON, errJSON, rc
}

// Envelope routing (W-13 S3, ABI stays 1): the C ABI xd_call signature is
// frozen (method + paramsJSON), so v2 requests ride the existing channel as
// a full request envelope. When method is empty and paramsJSON is itself a
// JSON request envelope (object with a "method" key), it is dispatched via
// Engine.CallEnvelope:
//
//	v=1 envelope  -> v1-shaped envelope E_VERSION (fail-closed)
//	v=2 envelope  -> v2 dispatch (v2 result fields)
//	v>=3 / missing/invalid v -> v2-shaped envelope E_VERSION
//
// The legacy two-argument v1 path (method non-empty) is unchanged.
func isEnvelopeRequest(method, params string) bool {
	if strings.TrimSpace(method) != "" {
		return false
	}
	s := strings.TrimSpace(params)
	if len(s) < 2 || s[0] != '{' {
		return false
	}
	var probe struct {
		Method *string `json:"method"`
	}
	if err := json.Unmarshal([]byte(s), &probe); err != nil || probe.Method == nil {
		return false
	}
	return true
}

// callEnvelopeLocked routes a full v1/v2 request envelope through the
// facade's CallEnvelope (payload cap enforced first) and splits the single
// response envelope back into the (outJSON, errJSON, rc) channel semantics.
// Caller holds entry.mu (read).
func callEnvelopeLocked(entry *handleEntry, params string) (outJSON, errJSON string, rc int32) {
	p := strings.TrimSpace(params)
	if len(p) > MaxPayloadBytes {
		return "", envelopeErr(enginefacade.ErrPayloadTooLarge,
			fmt.Sprintf("request payload %d bytes exceeds %d", len(p), MaxPayloadBytes)), 0
	}
	resp := entry.eng.CallEnvelope([]byte(p))
	var parsed struct {
		V     int             `json:"v"`
		Error json.RawMessage `json:"error"`
	}
	if uerr := json.Unmarshal([]byte(resp), &parsed); uerr != nil {
		return "", envelopeErr(enginefacade.ErrInternal, "envelope reparse failed"), 0
	}
	if len(parsed.Error) == 0 {
		return string(resp), "", 0
	}
	return "", string(resp), 0
}

func callInner(h uint64, method, paramsJSON string) (outJSON, errJSON string, rc int32) {
	if h == 0 {
		return "", envelopeErr(enginefacade.ErrState, "handle=0"), -1
	}
	entry := lookup(h)
	if entry == nil {
		return "", envelopeErr(enginefacade.ErrState, "unknown handle"), -1
	}
	if strings.TrimSpace(method) == "" {
		// W-13 S3: envelope-routed v2/v1 requests ride xd_call with an empty
		// method name and a full request envelope as params. ABI unchanged;
		// the legacy two-argument path below stays byte-compatible.
		if isEnvelopeRequest(method, paramsJSON) {
			return callEnvelopeLocked(entry, paramsJSON)
		}
		return "", envelopeErr(enginefacade.ErrInvalid, "missing method"), -2
	}
	if len(paramsJSON) > MaxPayloadBytes {
		return "", envelopeErr(enginefacade.ErrPayloadTooLarge,
			fmt.Sprintf("request payload %d bytes exceeds %d", len(paramsJSON), MaxPayloadBytes)), 0
	}

	entry.mu.RLock()
	defer entry.mu.RUnlock()
	if entry.closed {
		return "", envelopeErr(enginefacade.ErrState, "handle closed"), -1
	}

	params := strings.TrimSpace(paramsJSON)
	if params == "" || params == "null" {
		params = "{}"
	}
	res, ferr := entry.eng.Call(method, json.RawMessage(params))
	if ferr != nil {
		return "", errorEnvelope(ferr), 0
	}
	result, mErr := json.Marshal(res)
	if mErr != nil {
		return "", envelopeErr(enginefacade.ErrInternal, "marshal result: "+mErr.Error()), 0
	}
	env, mErr := json.Marshal(responseEnvelope{V: ContractVersion, OK: true, Result: result})
	if mErr != nil {
		return "", envelopeErr(enginefacade.ErrInternal, "marshal envelope: "+mErr.Error()), 0
	}
	if len(env) > MaxPayloadBytes {
		return "", envelopeErr(enginefacade.ErrPayloadTooLarge,
			fmt.Sprintf("response payload %d bytes exceeds %d", len(env), MaxPayloadBytes)), 0
	}
	return string(env), "", 0
}

// SetHostOps implements xd_set_host_ops: it registers (or clears with nil)
// the host callback table for a live handle.  rc: 0 ok, -1 unknown or closed
// handle.  The ops value is stored by reference; the caller (cmd/xdengine)
// keeps the C struct copy alive until Destroy.
func SetHostOps(h uint64, ops enginefacade.HostOps) int32 {
	if h == 0 {
		return -1
	}
	entry := lookup(h)
	if entry == nil {
		return -1
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.closed {
		return -1
	}
	entry.eng.SetHostOps(ops)
	return 0
}

// Subscribe implements xd_subscribe.  rc: 0 ok, -1 unknown/closed handle,
// -2 nil callback.  The ticket is written through outTicket semantics in the
// C wrapper; this function returns it directly.
func Subscribe(h uint64, cb EventSink) (ticket uint64, rc int32) {
	if cb == nil {
		return 0, -2
	}
	entry := lookup(h)
	if entry == nil {
		return 0, -1
	}
	entry.mu.RLock()
	defer entry.mu.RUnlock()
	if entry.closed {
		return 0, -1
	}
	t, ferr := entry.eng.Subscribe(func(ev string) { cb(ev) })
	if ferr != nil {
		return 0, -1
	}
	return t, 0
}

// Unsubscribe implements xd_unsubscribe.  Unknown tickets are ignored (0).
func Unsubscribe(h uint64, ticket uint64) int32 {
	entry := lookup(h)
	if entry == nil {
		return -1
	}
	entry.mu.RLock()
	defer entry.mu.RUnlock()
	if entry.closed {
		return -1
	}
	if ferr := entry.eng.Unsubscribe(ticket); ferr != nil {
		return -1
	}
	return 0
}

// Destroy implements xd_destroy: stops the engine (flush), drains pending
// events, then releases the handle.  Idempotent.
func Destroy(h uint64) {
	if h == 0 {
		return
	}
	registry.mu.Lock()
	entry := registry.handles[h]
	delete(registry.handles, h)
	registry.mu.Unlock()
	if entry == nil {
		return
	}
	entry.mu.Lock()
	if !entry.closed {
		entry.closed = true
		entry.eng.Destroy()
	}
	entry.mu.Unlock()
}

// HandleCount reports live handles (diagnostics/tests).
func HandleCount() int {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	return len(registry.handles)
}
