package rpc

// R-20261212-006：401 必须自证"引擎用的是哪份 token"——
// 响应体带 token-source=，日志带实际文件路径 + 期望 token 前 4 位。

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUnauthorizedIncludesTokenSource(t *testing.T) {
	var logged []string
	oldLogf := LogfAuth
	LogfAuth = func(f string, a ...any) { logged = append(logged, fmt.Sprintf(f, a...)) }
	t.Cleanup(func() { LogfAuth = oldLogf })

	s := &Server{
		token:       "deadbeefdeadbeefdeadbeefdeadbeef",
		TokenSource: `file:C:\portable\config\rpc.token`,
		TokenFile:   `C:\portable\config\rpc.token`,
	}
	body := `{"jsonrpc":"2.0","id":"1","method":"aria2.addUri","params":[["http://example.com/a"]]}`
	req := httptest.NewRequest("POST", "/jsonrpc", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer wrong-token-wrong-token")

	var jr jsonRpcRequest
	if err := json.Unmarshal([]byte(body), &jr); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	resp := s.dispatch(req, &jr)
	if resp == nil || resp.Error == nil {
		t.Fatalf("期望 401 错误响应，得到 %+v", resp)
	}
	if resp.Error.Code != -32600 {
		t.Fatalf("code=%d want -32600", resp.Error.Code)
	}
	if !strings.HasPrefix(resp.Error.Message, "unauthorized") {
		t.Fatalf("响应文案需保留旧前缀 unauthorized：%q", resp.Error.Message)
	}
	if !strings.Contains(resp.Error.Message, "token-source=file:") {
		t.Fatalf("响应体未带 token-source=：%q", resp.Error.Message)
	}

	joined := strings.Join(logged, "\n")
	if !strings.Contains(joined, `token-file=C:\portable\config\rpc.token`) {
		t.Fatalf("日志未打实际 token 文件路径：%s", joined)
	}
	if !strings.Contains(joined, "expect=dead...") {
		t.Fatalf("日志未打期望 token 前 4 位：%s", joined)
	}
	if strings.Contains(joined, s.token) {
		t.Fatalf("日志泄露完整 token：%s", joined)
	}
}

// 未注入来源时保持旧文案（兼容既有断言/前端提示）。
func TestUnauthorizedWithoutSourceKeepsOldMessage(t *testing.T) {
	s := &Server{token: "deadbeefdeadbeefdeadbeefdeadbeef"}
	body := `{"jsonrpc":"2.0","id":"1","method":"aria2.addUri","params":[["http://example.com/a"]]}`
	req := httptest.NewRequest("POST", "/jsonrpc", strings.NewReader(body))

	var jr jsonRpcRequest
	if err := json.Unmarshal([]byte(body), &jr); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	resp := s.dispatch(req, &jr)
	if resp == nil || resp.Error == nil || resp.Error.Message != "unauthorized" {
		t.Fatalf("resp=%+v want message=unauthorized", resp)
	}
}
