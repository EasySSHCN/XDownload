// Command xdengine-adapter bridges contract-runner's JSONL adapter protocol to
// the Go enginefacade (desktop, CGO_ENABLED=0 build).  It never starts the
// desktop HTTP RPC server; every method call goes straight to facade.Call and
// every facade subscription event is forwarded as a JSONL line.
//
// Protocol (see mobile/tools/contract-runner/README.md):
//
//	runner -> adapter: {"type":"call","callId":"s02-add","request":{v,id,method,params}}
//	adapter -> runner: {"type":"response","callId":"s02-add","response":{v,ok,result|error}}
//	adapter -> runner: {"type":"event","event":{v,seq,ts,type,data}}   (any time)
//	adapter -> runner: {"type":"error","callId":"...","message":"..."} (protocol errors)
//	runner -> adapter: {"type":"shutdown"}
//
// stdout carries protocol JSON lines only; diagnostics go to stderr.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/xdownload/xdownload/internal/enginefacade"
)

type requestEnvelope struct {
	V         int             `json:"v"`
	ID        string          `json:"id,omitempty"`
	Method    string          `json:"method"`
	Params    json.RawMessage `json:"params,omitempty"`
	TimeoutMs int             `json:"timeoutMs,omitempty"`
}

type responseEnvelope struct {
	V      int                 `json:"v"`
	OK     bool                `json:"ok"`
	Result json.RawMessage     `json:"result,omitempty"`
	Error  *enginefacade.Error `json:"error,omitempty"`
}

type inLine struct {
	Type    string          `json:"type"`
	CallID  string          `json:"callId"`
	Request json.RawMessage `json:"request"`
}

type eventLine struct {
	Type  string          `json:"type"`
	Event json.RawMessage `json:"event"`
}

type responseLine struct {
	Type     string           `json:"type"`
	CallID   string           `json:"callId"`
	Response responseEnvelope `json:"response"`
}

type errorLine struct {
	Type    string `json:"type"`
	CallID  string `json:"callId,omitempty"`
	Message string `json:"message"`
}

// lineWriter serializes complete JSON lines from the stdin call goroutine and
// the facade event goroutine so concurrent writes never interleave.
type lineWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (lw *lineWriter) write(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	lw.mu.Lock()
	defer lw.mu.Unlock()
	_, err = lw.w.Write(b)
	return err
}

type adapter struct {
	eng        *enginefacade.Engine
	out        *lineWriter
	ticket     uint64
	subscribed bool
}

func newAdapter(out *lineWriter, opts enginefacade.Options) (*adapter, error) {
	eng, err := enginefacade.New(opts)
	if err != nil {
		return nil, err
	}
	a := &adapter{eng: eng, out: out}
	ticket, ferr := eng.Subscribe(func(payload string) {
		// payload is the facade's marshaled contract Event envelope.
		_ = out.write(eventLine{Type: "event", Event: json.RawMessage(payload)})
	})
	if ferr != nil {
		eng.Destroy()
		return nil, ferr
	}
	a.ticket = ticket
	a.subscribed = true
	return a, nil
}

func (a *adapter) close() {
	if a.subscribed {
		_ = a.eng.Unsubscribe(a.ticket)
		a.subscribed = false
	}
	a.eng.Destroy()
}

// handleRequest maps one contract Request envelope to a contract Response
// envelope.  Facade business errors become ok=false responses; the runner
// validates them against the contract schema.
//
// v2 (W-13 schema v2, S4 contract-runner): a request with v=2 is dispatched
// through Engine.CallEnvelope (v2 hard cut).  CallEnvelope returns the raw
// response JSON ({v,id,result?,error?}, "error absent = success"); the adapter
// re-wraps it into the JSONL {v,ok,result|error} Response shape without
// touching the v1 Engine.Call path.
func (a *adapter) handleRequest(req requestEnvelope) (resp responseEnvelope) {
	defer func() {
		if r := recover(); r != nil {
			resp = responseEnvelope{
				V:     1,
				OK:    false,
				Error: enginefacade.NewError(enginefacade.ErrInternal, fmt.Sprintf("adapter panic: %v", r)),
			}
		}
	}()
	if req.V == 2 {
		return a.handleRequestV2(req)
	}
	method := strings.TrimSpace(req.Method)
	if method == "" {
		return responseEnvelope{
			V:     1,
			OK:    false,
			Error: enginefacade.NewError(enginefacade.ErrInvalid, "missing method"),
		}
	}
	params := req.Params
	if len(bytes.TrimSpace(params)) == 0 {
		params = json.RawMessage("{}")
	}
	result, ferr := a.eng.Call(method, params)
	if ferr != nil {
		return responseEnvelope{V: 1, OK: false, Error: ferr}
	}
	resultJSON, err := json.Marshal(result)
	if err != nil {
		return responseEnvelope{
			V:     1,
			OK:    false,
			Error: enginefacade.NewError(enginefacade.ErrInternal, "marshal result: "+err.Error()),
		}
	}
	return responseEnvelope{V: 1, OK: true, Result: resultJSON}
}

// rawV2Response mirrors the CallEnvelope response JSON (no ok field).
type rawV2Response struct {
	V      int                 `json:"v"`
	ID     *string             `json:"id,omitempty"`
	Result json.RawMessage     `json:"result,omitempty"`
	Error  *enginefacade.Error `json:"error,omitempty"`
}

func (a *adapter) handleRequestV2(req requestEnvelope) responseEnvelope {
	params := req.Params
	if len(bytes.TrimSpace(params)) == 0 {
		params = json.RawMessage("{}")
	}
	env := map[string]any{"v": 2, "id": req.ID, "method": req.Method, "params": params}
	if req.TimeoutMs > 0 {
		env["timeoutMs"] = req.TimeoutMs
	}
	envJSON, err := json.Marshal(env)
	if err != nil {
		return responseEnvelope{V: 2, OK: false,
			Error: enginefacade.NewError(enginefacade.ErrInternal, "marshal v2 envelope: "+err.Error())}
	}
	raw := a.eng.CallEnvelope(envJSON)
	var rr rawV2Response
	if err := json.Unmarshal(raw, &rr); err != nil {
		return responseEnvelope{V: 2, OK: false,
			Error: enginefacade.NewError(enginefacade.ErrInternal, "unmarshal v2 response: "+err.Error())}
	}
	return responseEnvelope{V: rr.V, OK: rr.Error == nil, Result: rr.Result, Error: rr.Error}
}

// handleLine processes one stdin line.  done=true means the adapter should exit.
func (a *adapter) handleLine(raw []byte) (done bool) {
	var msg inLine
	if err := json.Unmarshal(raw, &msg); err != nil {
		_ = a.out.write(errorLine{Type: "error", Message: "bad json: " + err.Error()})
		return false
	}
	switch msg.Type {
	case "shutdown":
		return true
	case "call":
		var req requestEnvelope
		if err := json.Unmarshal(msg.Request, &req); err != nil {
			_ = a.out.write(errorLine{Type: "error", CallID: msg.CallID, Message: "bad request: " + err.Error()})
			return false
		}
		resp := a.handleRequest(req)
		_ = a.out.write(responseLine{Type: "response", CallID: msg.CallID, Response: resp})
		return false
	default:
		_ = a.out.write(errorLine{Type: "error", CallID: msg.CallID, Message: "unknown message type: " + msg.Type})
		return false
	}
}

func (a *adapter) run(r io.Reader) int {
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		line, err := br.ReadBytes('\n')
		if s := bytes.TrimSpace(line); len(s) > 0 {
			if a.handleLine(s) {
				return 0
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return 0
			}
			fmt.Fprintf(os.Stderr, "xdengine-adapter: read stdin: %v\n", err)
			return 1
		}
	}
}

func main() {
	dataDir := flag.String("data-dir", "", "engine data directory (default: a temp dir removed on exit)")
	workDir := flag.String("work-dir", "", "download/staging directory (default: <data-dir>/work)")
	version := flag.String("version", "", "engine.info version override")
	// BT-LOOPFIX-20261222（真因链：mobile/docs/p4/bt-diag-ch-a-20261222/confirm.md
	// DIAG-FORM=①）：昨晚 0.0.0.0 改绑批次把本 flag 默认误置 true，宿主侧
	// （mobile/android 全树）不传该参数 ⇒ 真机 BT 永远只听回环、零拨号。
	// 默认恢复 false（真实端口语义，Android 生产路径）；测试夹具 /
	// contract-runner 调用点必须显式传 -bt-listen-loopback=true 保住改绑成果。
	btLoopback := flag.Bool("bt-listen-loopback", false,
		"bind BT listeners to loopback (test fixtures MUST pass -bt-listen-loopback=true explicitly)")
	// HS-ADAPTER-20261222 DEBUG-ONLY：PC 回环复现/离线回归窗口用——生产构造器
	// NewManagerWithUpload 路径上关 DHT（外呼仅本机回环红线）；真机/桌面生产
	// 不传该 flag，默认 false 与真机 so 语义逐字节一致。
	btNoDHT := flag.Bool("bt-no-dht", false,
		"DEBUG-ONLY: disable DHT on the production BT manager path (loopback repro / offline regression only)")
	// HS-ADAPTER-20261222 DEBUG-ONLY：PC 上把 anacrolix 客户端 Debug=true +
	// Slogger→stderr，透出握手底层 err（真机由 diag 落盘承担同职责）。
	btDebug := flag.Bool("bt-debug", false,
		"DEBUG-ONLY: force anacrolix client Debug logging to stderr (handshake underlying err)")
	flag.Parse()

	dd := strings.TrimSpace(*dataDir)
	ownTmp := false
	if dd == "" {
		tmp, err := os.MkdirTemp("", "xdengine-adapter-*")
		if err != nil {
			fmt.Fprintf(os.Stderr, "xdengine-adapter: temp dir: %v\n", err)
			os.Exit(1)
		}
		dd = tmp
		ownTmp = true
	}
	wd := strings.TrimSpace(*workDir)
	if wd == "" {
		wd = filepath.Join(dd, "work")
	}
	out := &lineWriter{w: os.Stdout}
	a, err := newAdapter(out, enginefacade.Options{DataDir: dd, WorkDir: wd, Version: *version, BTLoopbackListen: *btLoopback, BTNoDHT: *btNoDHT, BTDebug: *btDebug})
	if err != nil {
		fmt.Fprintf(os.Stderr, "xdengine-adapter: init engine: %v\n", err)
		os.Exit(1)
	}
	// Diagnostics only; keep stdout protocol-pure.
	fmt.Fprintf(os.Stderr, "xdengine-adapter: dataDir=%s workDir=%s\n", dd, wd)
	code := a.run(os.Stdin)
	a.close()
	if ownTmp {
		_ = os.RemoveAll(dd)
	}
	os.Exit(code)
}
