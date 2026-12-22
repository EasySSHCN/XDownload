package gateway

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xdownload/xdownload/internal/enginefacade"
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
