package gateway

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xdownload/xdownload/internal/enginefacade"
	"golang.org/x/net/http2"
)

// GW-LOOPBACK（对齐 enginefacade facade_test.go init 口径）：本包全部测试态
// 监听一律回环，绝不绑 0.0.0.0（不触发系统防火墙提示）；BT 关 DHT/UPnP 端口
// 转发，零外呼。
func init() { enginefacade.SetBTLoopbackListenDefault(true) }

const testToken = "0123456789abcdef0123456789abcdef"

func newTestEngine(t *testing.T) *enginefacade.Engine {
	t.Helper()
	dir := t.TempDir()
	e, err := enginefacade.New(enginefacade.Options{
		DataDir: dir, WorkDir: filepath.Join(dir, "work"),
		BTLoopbackListen: true, BTNoDHT: true, BTDebug: true,
	})
	if err != nil {
		t.Fatalf("enginefacade.New: %v", err)
	}
	t.Cleanup(func() { e.Destroy() })
	if _, ferr := e.Call("engine.start", []byte("{}")); ferr != nil {
		t.Fatalf("engine.start: %+v", ferr)
	}
	return e
}

func newTestGateway(t *testing.T) (*Server, string) {
	t.Helper()
	s, err := New(newTestEngine(t), testToken)
	if err != nil {
		t.Fatalf("gateway.New: %v", err)
	}
	addr, err := s.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("gateway.Start: %v", err)
	}
	t.Cleanup(s.Close)
	return s, addr
}

func httpReq(t *testing.T, method, url, token string, body []byte) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 10 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return res.StatusCode, b
}

// TestGatewayNoAnonymousFace — token 必配：pair/rpc/events 三端点无 token 与
// 错 token 一律 401，无匿名面。
func TestGatewayNoAnonymousFace(t *testing.T) {
	_, addr := newTestGateway(t)
	base := "http://" + addr
	for _, ep := range []string{"/gw/pair", "/gw/rpc"} {
		code, _ := httpReq(t, "POST", base+ep, "", []byte(`{}`))
		if code != http.StatusUnauthorized {
			t.Fatalf("%s no-token: status=%d want 401", ep, code)
		}
		code, _ = httpReq(t, "POST", base+ep, strings.Repeat("f", 32), []byte(`{}`))
		if code != http.StatusUnauthorized {
			t.Fatalf("%s bad-token: status=%d want 401", ep, code)
		}
	}
	res, err := http.Get(base + "/gw/events")
	if err != nil {
		t.Fatalf("events no-token: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("/gw/events no-token: status=%d want 401", res.StatusCode)
	}
}

// TestGatewayPairAndV1Rejected — 正确 token 配对成功（engine.info v2）；
// v1 信封经 /gw/rpc 被拒（E_VERSION，v2 hard cut）。
func TestGatewayPairAndV1Rejected(t *testing.T) {
	_, addr := newTestGateway(t)
	base := "http://" + addr

	code, body := httpReq(t, "POST", base+"/gw/pair", testToken, []byte(`{}`))
	if code != http.StatusOK {
		t.Fatalf("pair: status=%d body=%s", code, body)
	}
	var pair struct {
		Paired bool `json:"paired"`
		Engine struct {
			ContractVersion int `json:"contractVersion"`
		} `json:"engine"`
	}
	if err := json.Unmarshal(body, &pair); err != nil {
		t.Fatalf("pair body: %v (%s)", err, body)
	}
	if !pair.Paired || pair.Engine.ContractVersion != 2 {
		t.Fatalf("pair: paired=%v contractVersion=%d", pair.Paired, pair.Engine.ContractVersion)
	}

	_, body = httpReq(t, "POST", base+"/gw/rpc", testToken,
		[]byte(`{"v":1,"id":"x","method":"task.list"}`))
	if !strings.Contains(string(body), "E_VERSION") {
		t.Fatalf("v1 envelope: want E_VERSION, body=%s", body)
	}
	_, body = httpReq(t, "POST", base+"/gw/rpc", testToken,
		[]byte(`{"id":"x","method":"task.list"}`))
	if !strings.Contains(string(body), "E_VERSION") {
		t.Fatalf("missing v: want E_VERSION, body=%s", body)
	}
}

// TestGatewayRPCTaskList — /gw/rpc 全 v2 语义透传：task.list 经 CallEnvelope
// 返回 v2 信封 result。
func TestGatewayRPCTaskList(t *testing.T) {
	_, addr := newTestGateway(t)
	base := "http://" + addr
	code, body := httpReq(t, "POST", base+"/gw/rpc", testToken,
		[]byte(`{"v":2,"id":"l1","method":"task.list","params":{"filter":"all","limit":10}}`))
	if code != http.StatusOK {
		t.Fatalf("rpc task.list: status=%d body=%s", code, body)
	}
	var resp struct {
		V      int          `json:"v"`
		ID     string       `json:"id"`
		Result *struct{}    `json:"result"`
		Error  *interface{} `json:"error"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("rpc body: %v (%s)", err, body)
	}
	if resp.V != 2 || resp.ID != "l1" || resp.Result == nil || resp.Error != nil {
		t.Fatalf("rpc envelope unexpected: %s", body)
	}
}

// TestGatewayNodeSelfTest — PC 侧验证桩全链（模拟手机客户端，Node）：
// pairing → task.add → task.update(patch) → /gw/events SSE 进度事件 →
// 错误面抽查，127.0.0.1，脚本 exit 0。
func TestGatewayNodeSelfTest(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatalf("node not on PATH: %v", err)
	}
	script := filepath.Join("..", "..", "scripts", "gw-selftest.mjs")
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("selftest script missing: %v", err)
	}

	// 本机回环 fixture：4 MiB，给 SSE 留出运行态 task.update 窗口。
	payload := bytes.Repeat([]byte("xDL"), 4*1024*1024/3)
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", itoa(len(payload)))
		_, _ = w.Write(payload)
	}))
	t.Cleanup(fixture.Close)

	_, addr := newTestGateway(t)

	cmd := exec.Command(node, script)
	cmd.Env = append(os.Environ(),
		"GW_ADDR="+addr,
		"GW_TOKEN="+testToken,
		"FIXTURE_URL="+fixture.URL+"/gw-selftest.bin",
	)
	out, err := cmd.CombinedOutput()
	t.Logf("node selftest output:\n%s", out)
	if err != nil {
		t.Fatalf("node selftest exit: %v", err)
	}
	if !strings.Contains(string(out), "SELFTEST-OK") {
		t.Fatalf("selftest did not print SELFTEST-OK:\n%s", out)
	}
}

func itoa(n int) string {
	return json.Number(intToStr(n)).String()
}

// TestGatewayH2CClient — h2c 先验知识客户端（模拟 HarmonyOS NETSTACK
// httpVer:2 明文直连）：修复前 h2 preface `PRI *` 落 ServeMux → 404；
// 包 h2c.NewHandler 后 /gw/pair 错 token=401、对 token=200，且同端
// HTTP/1.1 回归 200 不变（两端任何层兼容）。
func TestGatewayH2CClient(t *testing.T) {
	_, addr := newTestGateway(t)
	base := "http://" + addr
	tr := &http2.Transport{
		AllowHTTP: true,
		// h2c 明文：拨号直接落 TCP（不发 TLS 握手），等价 NETSTACK
		// 明文 h2c 先验知识直连。
		DialTLSContext: func(ctx context.Context, network, a string, _ *tls.Config) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, a)
		},
	}
	client := &http.Client{Timeout: 10 * time.Second, Transport: tr}
	h2cReq := func(token string) (int, string) {
		req, err := http.NewRequest("POST", base+"/gw/pair", bytes.NewReader([]byte(`{}`)))
		if err != nil {
			t.Fatalf("h2c new request: %v", err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatalf("h2c POST /gw/pair: %v", err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatalf("h2c read body: %v", err)
		}
		return res.StatusCode, string(b)
	}

	code, body := h2cReq(strings.Repeat("f", 32))
	if code != http.StatusUnauthorized {
		t.Fatalf("h2c wrong token: status=%d body=%s (want 401; 404=h2c 未兼容)", code, body)
	}
	code, body = h2cReq(testToken)
	if code != http.StatusOK {
		t.Fatalf("h2c right token: status=%d body=%s want 200", code, body)
	}
	var pair struct {
		Paired bool `json:"paired"`
	}
	if err := json.Unmarshal([]byte(body), &pair); err != nil || !pair.Paired {
		t.Fatalf("h2c pair body: %v (%s)", err, body)
	}

	// HTTP/1.1 回归：同一端口同端点不变。
	code, _ = httpReq(t, "POST", base+"/gw/pair", testToken, []byte(`{}`))
	if code != http.StatusOK {
		t.Fatalf("http/1.1 regression: status=%d want 200", code)
	}
}

func intToStr(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// ─── GWRUN2-UI-20261223：/jsonrpc legacy 桥接 + WebUI 静态面 + 访问日志 ───

// TestGatewayJSONRPCDisabledByDefault — 未 EnableLegacyJSONRPC 时 /jsonrpc
// 保持 404（与引入前零行为差异）。
func TestGatewayJSONRPCDisabledByDefault(t *testing.T) {
	_, addr := newTestGateway(t)
	code, _ := httpReq(t, "POST", "http://"+addr+"/jsonrpc", testToken,
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"aria2.tellActive","params":[]}`))
	if code != http.StatusNotFound {
		t.Fatalf("/jsonrpc default: status=%d want 404", code)
	}
}

// TestGatewayLegacyJSONRPC — 桥接面：tellActive 空 → result:[]；tellStopped
// 合并 completed+failed；未知方法 → -32601；错 token → HTTP 401。
func TestGatewayLegacyJSONRPC(t *testing.T) {
	eng := newTestEngine(t)
	s, err := New(eng, testToken)
	if err != nil {
		t.Fatalf("gateway.New: %v", err)
	}
	s.EnableLegacyJSONRPC()
	addr, serr := s.Start("127.0.0.1:0")
	if serr != nil {
		t.Fatalf("gateway.Start: %v", serr)
	}
	t.Cleanup(s.Close)
	base := "http://" + addr

	// 错 token → 401（与 /gw/pair 同一门禁语义）。
	code, _ := httpReq(t, "POST", base+"/jsonrpc", strings.Repeat("f", 32),
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"aria2.tellActive","params":[]}`))
	if code != http.StatusUnauthorized {
		t.Fatalf("/jsonrpc bad token: status=%d want 401", code)
	}

	// 引擎空队列：tellActive → result=[]（壳 jsonrpc 信封解析目标形态）。
	code, body := httpReq(t, "POST", base+"/jsonrpc", testToken,
		[]byte(`{"jsonrpc":"2.0","id":7,"method":"aria2.tellActive","params":[]}`))
	if code != http.StatusOK {
		t.Fatalf("/jsonrpc tellActive: status=%d body=%s", code, body)
	}
	var env struct {
		ID     int              `json:"id"`
		Result []map[string]any `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("tellActive body: %v (%s)", err, body)
	}
	if env.Error != nil || env.ID != 7 || env.Result == nil || len(env.Result) != 0 {
		t.Fatalf("tellActive envelope unexpected: %s", body)
	}

	// 未知方法 → JSON-RPC -32601。
	_, body = httpReq(t, "POST", base+"/jsonrpc", testToken,
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"aria2.changeUri","params":[]}`))
	if !strings.Contains(string(body), "-32601") {
		t.Fatalf("unknown method: want -32601, body=%s", body)
	}

	// getGlobalStat → aria2 字段名（queue.stats 单源）。
	_, body = httpReq(t, "POST", base+"/jsonrpc", testToken,
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"aria2.getGlobalStat","params":[]}`))
	for _, key := range []string{"downloadSpeed", "numActive", "numWaiting", "numStopped"} {
		if !strings.Contains(string(body), key) {
			t.Fatalf("getGlobalStat missing %s: body=%s", key, body)
		}
	}
}

// TestGatewayCompletedTaskListFill — GW-LIST-FIX-20261223：完成任务列表回填。
// 场景：task.add(HTTP fixture) → completed → /gw/events 收到 task.notify completed
// → legacy aria2.tellStopped 返回该任务且 status="complete"（WebUI 完成页签
// tabStatuses.stopped=["complete","error"] 与壳 EngineWatch 均按此词表）
// → /gw/rpc task.list{filter:"completed"} 返回该任务 state="completed"。
func TestGatewayCompletedTaskListFill(t *testing.T) {
	payload := bytes.Repeat([]byte("0123456789abcdef"), 4096) // 64 KiB
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "payload.bin", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	defer fixture.Close()

	eng := newTestEngine(t)
	s, err := New(eng, testToken)
	if err != nil {
		t.Fatalf("gateway.New: %v", err)
	}
	s.EnableLegacyJSONRPC()
	addr, serr := s.Start("127.0.0.1:0")
	if serr != nil {
		t.Fatalf("gateway.Start: %v", serr)
	}
	t.Cleanup(s.Close)
	base := "http://" + addr

	// SSE 订阅先于 task.add，收集 task.notify completed 帧。
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, rerr := http.NewRequestWithContext(ctx, "GET", base+"/gw/events", nil)
	if rerr != nil {
		t.Fatalf("sse request: %v", rerr)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	res, gerr := (&http.Client{}).Do(req)
	if gerr != nil {
		t.Fatalf("sse open: %v", gerr)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("sse status=%d want 200", res.StatusCode)
	}
	var mu sync.Mutex
	var sseBuf string
	go func() {
		chunk := make([]byte, 4096)
		for {
			n, _ := res.Body.Read(chunk)
			if n > 0 {
				mu.Lock()
				sseBuf += string(chunk[:n])
				mu.Unlock()
			}
		}
	}()

	// task.add（与 WebUI/壳同一 v2 入口）。
	addBody, _ := json.Marshal(map[string]any{
		"v": 2, "id": "add1", "method": "task.add",
		"params": map[string]any{"urls": []map[string]string{{"url": fixture.URL + "/payload.bin"}}},
	})
	code, addResp := httpReq(t, "POST", base+"/gw/rpc", testToken, addBody)
	if code != http.StatusOK {
		t.Fatalf("task.add: status=%d body=%s", code, addResp)
	}
	var added struct {
		Result struct {
			Tasks []struct {
				ID string `json:"id"`
			} `json:"tasks"`
		} `json:"result"`
		Error *struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(addResp, &added); err != nil || added.Error != nil || len(added.Result.Tasks) != 1 {
		t.Fatalf("task.add resp: %s (%v)", addResp, err)
	}
	id := added.Result.Tasks[0].ID

	// 等 SSE task.notify completed（终态事件推达）。
	waitSSE := func(needle string, d time.Duration) bool {
		deadline := time.Now().Add(d)
		for time.Now().Before(deadline) {
			mu.Lock()
			ok := strings.Contains(sseBuf, needle)
			mu.Unlock()
			if ok {
				return true
			}
			time.Sleep(20 * time.Millisecond)
		}
		return false
	}
	if !waitSSE(`"type":"task.notify"`, 10*time.Second) || !waitSSE(`"kind":"completed"`, 10*time.Second) {
		mu.Lock()
		tail := tailStr(sseBuf, 400)
		mu.Unlock()
		t.Fatalf("SSE missing task.notify completed; tail=%s", tail)
	}

	// 1) legacy aria2.tellStopped：WebUI 完成页签数据源，status 必须为 complete。
	code, body := httpReq(t, "POST", base+"/jsonrpc", testToken,
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"aria2.tellStopped","params":[]}`))
	if code != http.StatusOK {
		t.Fatalf("tellStopped: status=%d body=%s", code, body)
	}
	var env struct {
		Result []map[string]any `json:"result"`
		Error  any              `json:"error"`
	}
	if err := json.Unmarshal(body, &env); err != nil || env.Error != nil {
		t.Fatalf("tellStopped body: %s (%v)", body, err)
	}
	found := false
	for _, tk := range env.Result {
		if tk["gid"] == id {
			found = true
			if tk["status"] != "complete" {
				t.Fatalf("tellStopped completed task status=%v want complete (WebUI tabStatuses.stopped)", tk["status"])
			}
			if tk["completedLength"] != fmt.Sprint(len(payload)) || tk["totalLength"] != fmt.Sprint(len(payload)) {
				t.Fatalf("tellStopped lengths: %v / %v", tk["completedLength"], tk["totalLength"])
			}
		}
	}
	if !found {
		t.Fatalf("tellStopped missing completed task %s: %s", id, body)
	}

	// 2) /gw/rpc task.list{filter:"completed"}：v2 面同任务 state=completed。
	listBody, _ := json.Marshal(map[string]any{
		"v": 2, "id": "l2", "method": "task.list",
		"params": map[string]any{"filter": "completed", "limit": 50},
	})
	code, body = httpReq(t, "POST", base+"/gw/rpc", testToken, listBody)
	if code != http.StatusOK {
		t.Fatalf("task.list completed: status=%d body=%s", code, body)
	}
	var listResp struct {
		Result struct {
			Total int `json:"total"`
			Items []struct {
				ID    string `json:"id"`
				State string `json:"state"`
			} `json:"items"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &listResp); err != nil {
		t.Fatalf("task.list body: %s (%v)", body, err)
	}
	listed := false
	for _, it := range listResp.Result.Items {
		if it.ID == id && it.State == "completed" {
			listed = true
		}
	}
	if !listed {
		t.Fatalf("task.list completed missing %s state=completed: %s", id, body)
	}
}

// TestGatewayLegacyGlobalStatBadgeCounts — GW-BADGE-FIX-20261223：WebUI 顶栏
// 页签徽标走 legacy aria2.getGlobalStat（app.js tabCounts：numStopped 等），
// 必须与 tellStopped/tellWaiting/tellActive 列表条数一致。修复前 numStopped
// 错取 queue.stats.Paused（完成徽标恒 0），numWaiting 漏算 paused。
func TestGatewayLegacyGlobalStatBadgeCounts(t *testing.T) {
	payload := bytes.Repeat([]byte("badge-fix-20261223"), 1024) // 18 KiB
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "payload.bin", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	defer fixture.Close()

	eng := newTestEngine(t)
	s, err := New(eng, testToken)
	if err != nil {
		t.Fatalf("gateway.New: %v", err)
	}
	s.EnableLegacyJSONRPC()
	addr, serr := s.Start("127.0.0.1:0")
	if serr != nil {
		t.Fatalf("gateway.Start: %v", serr)
	}
	t.Cleanup(s.Close)
	base := "http://" + addr

	addTask := func(url string, startPaused bool) string {
		t.Helper()
		params := map[string]any{"urls": []map[string]string{{"url": url}}}
		if startPaused {
			params["options"] = map[string]any{"startPaused": true}
		}
		body, _ := json.Marshal(map[string]any{"v": 2, "id": "add", "method": "task.add", "params": params})
		code, resp := httpReq(t, "POST", base+"/gw/rpc", testToken, body)
		if code != http.StatusOK {
			t.Fatalf("task.add: status=%d body=%s", code, resp)
		}
		var out struct {
			Result struct {
				Tasks []struct {
					ID string `json:"id"`
				} `json:"tasks"`
			} `json:"result"`
			Error *struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if json.Unmarshal(resp, &out) != nil || out.Error != nil || len(out.Result.Tasks) != 1 {
			t.Fatalf("task.add resp: %s", resp)
		}
		return out.Result.Tasks[0].ID
	}
	addTask(fixture.URL+"/paused.bin", true)   // 暂停任务 → 等待徽标
	addTask(fixture.URL+"/payload.bin", false) // 完成任务 → 完成徽标

	// 等完成态落定（轮询 v2 task.list）。
	deadline := time.Now().Add(10 * time.Second)
	completed := false
	for time.Now().Before(deadline) {
		body, _ := json.Marshal(map[string]any{"v": 2, "id": "l1", "method": "task.list",
			"params": map[string]any{"filter": "completed", "limit": 10}})
		_, resp := httpReq(t, "POST", base+"/gw/rpc", testToken, body)
		var out struct {
			Result struct {
				Total int `json:"total"`
			} `json:"result"`
		}
		if json.Unmarshal(resp, &out) == nil && out.Result.Total >= 1 {
			completed = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !completed {
		t.Fatalf("task did not complete in time")
	}

	legacy := func(method string) []map[string]any {
		t.Helper()
		reqBody := []byte(`{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":[]}`)
		code, body := httpReq(t, "POST", base+"/jsonrpc", testToken, reqBody)
		if code != http.StatusOK {
			t.Fatalf("%s: status=%d body=%s", method, code, body)
		}
		var env struct {
			Result []map[string]any `json:"result"`
			Error  any              `json:"error"`
		}
		if json.Unmarshal(body, &env) != nil || env.Error != nil {
			t.Fatalf("%s body: %s", method, body)
		}
		return env.Result
	}
	active := legacy("aria2.tellActive")
	waiting := legacy("aria2.tellWaiting")
	stopped := legacy("aria2.tellStopped")

	code, body := httpReq(t, "POST", base+"/jsonrpc", testToken,
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"aria2.getGlobalStat","params":[]}`))
	if code != http.StatusOK {
		t.Fatalf("getGlobalStat: status=%d body=%s", code, body)
	}
	var stat struct {
		Result map[string]string `json:"result"`
		Error  any               `json:"error"`
	}
	if json.Unmarshal(body, &stat) != nil || stat.Error != nil {
		t.Fatalf("getGlobalStat body: %s", body)
	}
	if got, want := stat.Result["numActive"], strconv.Itoa(len(active)); got != want {
		t.Fatalf("numActive=%s want %s (tellActive=%d)", got, want, len(active))
	}
	if got, want := stat.Result["numWaiting"], strconv.Itoa(len(waiting)); got != want || got != "1" {
		t.Fatalf("numWaiting=%s want %s (tellWaiting=%d)", got, want, len(waiting))
	}
	if got, want := stat.Result["numStopped"], strconv.Itoa(len(stopped)); got != want || got != "1" {
		t.Fatalf("numStopped=%s want %s (tellStopped=%d)", got, want, len(stopped))
	}
	if stopped[0]["status"] != "complete" {
		t.Fatalf("tellStopped status=%v want complete", stopped[0]["status"])
	}
	if waiting[0]["status"] != "paused" {
		t.Fatalf("tellWaiting status=%v want paused", waiting[0]["status"])
	}
}

// TestGatewayWebUIMount — SetWebUI 后根路径与相对子资源可达（gwrun2 壳 ArkWeb
// 根路径口径：dist index.html 引用为相对路径）；未 SetWebUI 时根路径 404 不变。
func TestGatewayWebUIMount(t *testing.T) {
	_, addr := newTestGateway(t)
	base := "http://" + addr
	code, _ := httpReq(t, "GET", base+"/", "", nil)
	if code != http.StatusNotFound {
		t.Fatalf("root default: status=%d want 404", code)
	}

	eng := newTestEngine(t)
	s, err := New(eng, testToken)
	if err != nil {
		t.Fatalf("gateway.New: %v", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<!DOCTYPE html><html><head><link rel=\"stylesheet\" href=\"app.css?v=1\"></head><body>ok</body></html>"))
	})
	s.SetWebUI(mux)
	addr, serr := s.Start("127.0.0.1:0")
	if serr != nil {
		t.Fatalf("Start: %v", serr)
	}
	t.Cleanup(s.Close)
	base2 := "http://" + addr
	code, body := httpReq(t, "GET", base2+"/", "", nil)
	if code != http.StatusOK || !strings.Contains(string(body), "app.css?v=1") {
		t.Fatalf("root with webui: status=%d body=%s", code, body)
	}
	code, _ = httpReq(t, "POST", base2+"/gw/pair", testToken, []byte(`{}`))
	if code != http.StatusOK {
		t.Fatalf("pair after webui mount: status=%d", code)
	}
}

// TestGatewayAccessLog — SetAccessLog 后每请求一行 "REQ <M> <path> -> <code>"；
// query（token）不落日志。
func TestGatewayAccessLog(t *testing.T) {
	var mu sync.Mutex
	var lines []string
	s, err := New(newTestEngine(t), testToken)
	if err != nil {
		t.Fatalf("gateway.New: %v", err)
	}
	s.SetAccessLog(func(f string, a ...any) {
		mu.Lock()
		lines = append(lines, fmt.Sprintf(f, a...))
		mu.Unlock()
	})
	addr, err := s.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(s.Close)
	base := "http://" + addr
	code, _ := httpReq(t, "POST", base+"/gw/pair?token=secret-token-value", testToken, []byte(`{}`))
	if code != http.StatusOK {
		t.Fatalf("pair: status=%d", code)
	}
	httpReq(t, "POST", base+"/gw/rpc", "wrong", []byte(`{}`))
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(lines) != 2 {
		t.Fatalf("access log lines=%d want 2: %v", len(lines), lines)
	}
	if !strings.Contains(lines[0], "REQ POST /gw/pair -> 200") {
		t.Fatalf("pair log line: %s", lines[0])
	}
	if !strings.Contains(lines[1], "/gw/rpc -> 401") {
		t.Fatalf("rpc log line: %s", lines[1])
	}
	for _, l := range lines {
		if strings.Contains(l, "secret-token-value") {
			t.Fatalf("query leaked into access log: %s", l)
		}
	}
}

// ─── GW3-FIX-20261223：三缺口修复（双前缀路由 / legacy jsonrpc 双口径 /
// SPA fallback / h2c SSE Flush）───────────────────────────────────────────

// TestGatewayDualPrefixRoutes — 缺口①+③：挂 WebUI + legacy 后，gw 端点与
// legacy jsonrpc 双前缀（/gw/* 与 /pair /rpc /events、/gw/jsonrpc 与 /jsonrpc）
// 全部可达；未挂 WebUI 时无前缀端点保持 404（默认面零行为差异）。
func TestGatewayDualPrefixRoutes(t *testing.T) {
	eng := newTestEngine(t)
	s, err := New(eng, testToken)
	if err != nil {
		t.Fatalf("gateway.New: %v", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("webui"))
	})
	s.SetWebUI(mux)
	s.EnableLegacyJSONRPC()
	addr, serr := s.Start("127.0.0.1:0")
	if serr != nil {
		t.Fatalf("Start: %v", serr)
	}
	t.Cleanup(s.Close)
	base := "http://" + addr

	for _, ep := range []string{"/gw/pair", "/pair"} {
		code, _ := httpReq(t, "POST", base+ep, testToken, []byte(`{}`))
		if code != http.StatusOK {
			t.Fatalf("%s: status=%d want 200", ep, code)
		}
	}
	for _, ep := range []string{"/gw/rpc", "/rpc"} {
		code, body := httpReq(t, "POST", base+ep, testToken,
			[]byte(`{"v":2,"id":"d","method":"task.list","params":{}}`))
		if code != http.StatusOK || !strings.Contains(string(body), `"v":2`) {
			t.Fatalf("%s: status=%d body=%s", ep, code, body)
		}
	}
	for _, ep := range []string{"/gw/jsonrpc", "/jsonrpc"} {
		code, body := httpReq(t, "POST", base+ep, testToken,
			[]byte(`{"jsonrpc":"2.0","id":1,"method":"aria2.tellActive","params":[]}`))
		if code != http.StatusOK || !strings.Contains(string(body), `"result"`) {
			t.Fatalf("%s: status=%d body=%s", ep, code, body)
		}
	}
	for _, ep := range []string{"/gw/events", "/events"} {
		res, err := http.Get(base + ep + "?token=" + testToken)
		if err != nil {
			t.Fatalf("%s: %v", ep, err)
		}
		if res.StatusCode != http.StatusOK {
			res.Body.Close()
			t.Fatalf("%s: status=%d want 200", ep, res.StatusCode)
		}
		res.Body.Close() // SSE 已开流（首帧前关闭即取消）
	}

	// 默认面零差异：未挂 WebUI 的网关无前缀端点 404（/gw/jsonrpc 因缺口③
	// 双口径在 legacyRPC 开启时无条件双挂，不在零差异断言内）。
	s2, err := New(newTestEngine(t), testToken)
	if err != nil {
		t.Fatalf("gateway.New: %v", err)
	}
	s2.EnableLegacyJSONRPC()
	addr2, serr := s2.Start("127.0.0.1:0")
	if serr != nil {
		t.Fatalf("Start: %v", serr)
	}
	t.Cleanup(s2.Close)
	for _, ep := range []string{"/pair", "/rpc", "/events"} {
		code, _ := httpReq(t, "POST", "http://"+addr2+ep, testToken, []byte(`{}`))
		if code != http.StatusNotFound {
			t.Fatalf("default surface %s: status=%d want 404 (zero-diff)", ep, code)
		}
	}
}

// TestGatewayH2CSSE — 缺口②：h2c（明文 HTTP/2 先验知识）下 GET /gw/events
// 必须流式 200：首帧 resync 可读、随后 task.upsert 事件经 SSE 推达。
// 修复前 statusRecorder 遮蔽底层 Flusher → 恒 500 "streaming unsupported"。
func TestGatewayH2CSSE(t *testing.T) {
	eng := newTestEngine(t)
	s, err := New(eng, testToken)
	if err != nil {
		t.Fatalf("gateway.New: %v", err)
	}
	addr, serr := s.Start("127.0.0.1:0")
	if serr != nil {
		t.Fatalf("Start: %v", serr)
	}
	t.Cleanup(s.Close)
	base := "http://" + addr

	tr := &http2.Transport{
		AllowHTTP: true,
		DialTLSContext: func(ctx context.Context, network, a string, _ *tls.Config) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, a)
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", base+"/gw/events", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	res, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		t.Fatalf("h2c GET /gw/events: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		t.Fatalf("h2c events: status=%d body=%s (want 200 SSE; 500=Flusher 断言未透传)", res.StatusCode, b)
	}
	if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("content-type=%q want text/event-stream", ct)
	}

	// 后台读流，等待 resync 首帧 + task.upsert 事件。
	var mu sync.Mutex
	buf := make([]byte, 0, 64*1024)
	got := make(chan string, 1)
	go func() {
		chunk := make([]byte, 4096)
		for {
			n, rerr := res.Body.Read(chunk)
			if n > 0 {
				mu.Lock()
				buf = append(buf, chunk[:n]...)
				data := string(buf)
				mu.Unlock()
				if strings.Contains(data, "event: resync") && strings.Contains(data, "task.upsert") {
					select {
					case got <- data:
					default:
					}
					return
				}
			}
			if rerr != nil {
				return
			}
		}
	}()

	// 首帧（resync）必须在超时内可读 —— 流式成立的第一证明。
	resyncDeadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(resyncDeadline) {
		mu.Lock()
		has := strings.Contains(string(buf), "event: resync")
		mu.Unlock()
		if has {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	hasResync := strings.Contains(string(buf), "event: resync")
	mu.Unlock()
	if !hasResync {
		t.Fatalf("h2c SSE: no resync frame within 8s (streaming broken)")
	}

	// 触发 task.add → 引擎 task.upsert 事件应经 SSE 推达（流式第二证明）。
	body, _ := json.Marshal(map[string]any{
		"v": 2, "id": "sse-add", "method": "task.add",
		"params": map[string]any{"urls": []map[string]string{{"url": "http://127.0.0.1:1/sse-test.bin"}}},
	})
	code, _ := httpReq(t, "POST", base+"/gw/rpc", testToken, body)
	if code != http.StatusOK {
		t.Fatalf("task.add via rpc: status=%d", code)
	}

	select {
	case data := <-got:
		if !strings.Contains(data, "event: resync") {
			t.Fatalf("missing resync frame")
		}
		if !strings.Contains(data, "task.upsert") {
			t.Fatalf("missing task.upsert frame")
		}
	case <-time.After(10 * time.Second):
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("h2c SSE: no task.upsert within 10s; buf tail=%s", tailStr(string(buf), 400))
	}
	cancel() // 断开 SSE（幂等）
}

func tailStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}
