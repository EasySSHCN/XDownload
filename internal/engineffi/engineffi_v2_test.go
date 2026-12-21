package engineffi

// engineffi_v2_test.go —— W-13 S3 FFI 层 v2 信封路由与 v1→v2 负例测试。
//
// ABI 不变断言：C ABI 常量保持 1；v2 信封经既有 xd_call(method="", params=完整
// 请求信封) 通道进入（S3 设计：不扩签名、不加 host ops）。v1 两参调用路径
// （method 非空）行为零差异（同包既有 engineffi_test.go 覆盖，此处再断言信封
// 形态 v=1/contractVersion=1 作为回归锚）。
//
// cgo 说明：cmd/xdengine 的 cgo 包装（xd_call → engineffi.Call）无任何 v2 分支
// 逻辑，Go 层测试等价覆盖 JSONL/信封语义；c-shared 构建由 `go build
// ./cmd/xdengine` 单独验证（S3 验收命令）。

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/xdownload/xdownload/internal/enginefacade"
)

type envV2 struct {
	V      int                 `json:"v"`
	OK     bool                `json:"-"`
	ID     *string             `json:"id,omitempty"`
	Result json.RawMessage     `json:"result,omitempty"`
	Error  *enginefacade.Error `json:"error,omitempty"`
}

func parseAnyV(t *testing.T, s string) envV2 {
	t.Helper()
	var env envV2
	if err := json.Unmarshal([]byte(s), &env); err != nil {
		t.Fatalf("parse envelope: %v (raw=%q)", err, s)
	}
	// v2 信封无 ok 字段：error 缺席即成功（facade responseEnvelope 语义）。
	env.OK = env.Error == nil
	return env
}

// ffiEnvelopeCall drives Call with an empty method name and a full request
// envelope as params (the frozen-ABI v2 routing contract).
func ffiEnvelopeCall(t *testing.T, h uint64, envelope string) (okEnv string, errEnv string, rc int32) {
	t.Helper()
	out, errStr, rc := Call(h, "", envelope)
	return out, errStr, rc
}

func TestFFIABIFrozen(t *testing.T) {
	if ABI != 1 {
		t.Fatalf("engineffi.ABI must stay 1 for contract v2, got %d", ABI)
	}
	if enginefacade.ABIVersion != 1 {
		t.Fatalf("enginefacade.ABIVersion must stay 1, got %d", enginefacade.ABIVersion)
	}
	// v1 两参路径回归锚：信封 v=1 / contractVersion=1。
	h := newHandle(t)
	env := callOK(t, h, "engine.info", "{}")
	if env.V != 1 {
		t.Fatalf("legacy v1 envelope v=%d want 1", env.V)
	}
	var info enginefacade.EngineInfoResult
	if err := json.Unmarshal(env.Result, &info); err != nil {
		t.Fatalf("info decode: %v", err)
	}
	if info.ContractVersion != 1 || info.Abi != 1 {
		t.Fatalf("legacy info must stay v1: %+v", info)
	}
}

func TestFFIEnvelopeV2Info(t *testing.T) {
	h := newHandle(t)
	out, errStr, rc := ffiEnvelopeCall(t, h, `{"v":2,"method":"engine.info","params":{},"id":"ffi2"}`)
	if rc != 0 || errStr != "" || out == "" {
		t.Fatalf("v2 envelope call: rc=%d err=%q out=%q", rc, errStr, out)
	}
	env := parseAnyV(t, out)
	if env.V != 2 || !env.OK || env.Error != nil {
		t.Fatalf("want ok v2 envelope, got %+v", env)
	}
	if env.ID == nil || *env.ID != "ffi2" {
		t.Fatalf("id echo missing: %+v", env.ID)
	}
	var info enginefacade.EngineInfoResult
	if err := json.Unmarshal(env.Result, &info); err != nil {
		t.Fatalf("info decode: %v", err)
	}
	if info.ContractVersion != 2 || info.MinClientVersion != 2 || info.Abi != 1 {
		t.Fatalf("v2 info wrong: %+v", info)
	}
	for _, want := range []string{"url.probe", "task.update", "task.selectFiles",
		"task.reorder", "bt", "magnet", "ftp", "hls", "events.subscribe"} {
		found := false
		for _, c := range info.Caps {
			if c == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("v2 caps missing %q: %v", want, info.Caps)
		}
	}
}

func TestFFIEnvelopeV2TaskLifecycle(t *testing.T) {
	h := newHandle(t)
	_, errStr, rc := ffiEnvelopeCall(t, h, `{"v":2,"method":"engine.start","params":{}}`)
	if rc != 0 || errStr != "" {
		t.Fatalf("engine.start via envelope: rc=%d err=%q", rc, errStr)
	}
	out, errStr, rc := ffiEnvelopeCall(t, h, fmt.Sprintf(
		`{"v":2,"method":"task.add","params":{"urls":[{"url":"http://127.0.0.1:1/ffi-v2.bin","kind":"http"}],"options":{"startPaused":true}}}`))
	if rc != 0 || errStr != "" {
		t.Fatalf("task.add via envelope: rc=%d err=%q", rc, errStr)
	}
	if env := parseAnyV(t, out); !env.OK || env.V != 2 {
		t.Fatalf("task.add envelope wrong: %s", out)
	}
}

func TestFFIEnvelopeV1FailClosed(t *testing.T) {
	h := newHandle(t)
	out, errStr, rc := ffiEnvelopeCall(t, h, `{"v":1,"method":"engine.info","params":{},"id":"neg1"}`)
	if rc != 0 || out != "" || errStr == "" {
		t.Fatalf("v1 envelope must fail closed: rc=%d out=%q err=%q", rc, out, errStr)
	}
	env := parseAnyV(t, errStr)
	if env.V != 1 {
		t.Fatalf("v1 request must get v1-shaped envelope, got v=%d", env.V)
	}
	if env.OK || env.Error == nil || env.Error.Code != enginefacade.ErrVersion {
		t.Fatalf("want E_VERSION, got %+v", env.Error)
	}
}

func TestFFIEnvelopeV3AndMissingFailClosed(t *testing.T) {
	h := newHandle(t)
	cases := []string{
		`{"v":3,"method":"engine.info","params":{}}`,
		`{"v":9,"method":"engine.info","params":{}}`,
		`{"method":"engine.info","params":{}}`,
	}
	for _, raw := range cases {
		out, errStr, rc := ffiEnvelopeCall(t, h, raw)
		if rc != 0 || out != "" || errStr == "" {
			t.Fatalf("raw=%s must fail closed: rc=%d out=%q err=%q", raw, rc, out, errStr)
		}
		env := parseAnyV(t, errStr)
		if env.V != 2 {
			t.Fatalf("raw=%s v>=3/missing must get v2 envelope, got v=%d", raw, env.V)
		}
		if env.OK || env.Error == nil || env.Error.Code != enginefacade.ErrVersion {
			t.Fatalf("raw=%s want E_VERSION, got %+v", raw, env.Error)
		}
	}
}

func TestFFIEnvelopePayloadCap(t *testing.T) {
	h := newHandle(t)
	big := `{"v":2,"method":"task.get","params":{"id":"` + strings.Repeat("x", 70*1024) + `"}}`
	out, errStr, rc := ffiEnvelopeCall(t, h, big)
	if rc != 0 || out != "" || errStr == "" {
		t.Fatalf("oversized envelope must fail closed: rc=%d out=%q", rc, out)
	}
	env := parseAnyV(t, errStr)
	if env.Error == nil || env.Error.Code != enginefacade.ErrPayloadTooLarge {
		t.Fatalf("want E_PAYLOAD_TOO_LARGE, got %+v", env.Error)
	}
}
