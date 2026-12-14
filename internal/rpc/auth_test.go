package rpc

// R-20261207-007：token 比较常时化后的行为回归（正确性 + 三通道鉴权面）。
// 时序侧信道本身无法在单测中断言纳秒差，这里固化的是"常时化不改变鉴权语义"。

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestTokenEqual(t *testing.T) {
	cases := []struct {
		name string
		a, b string
		want bool
	}{
		{"equal", "secret-token", "secret-token", true},
		{"unequal-same-length", "secret-token", "secret-tokfn", false},
		{"unequal-diff-prefix", "secret-token", "XXXXXXX-token", false},
		{"unequal-length", "secret-token", "secret-token-longer", false},
		{"empty-vs-value", "", "secret-token", false},
		{"both-empty", "", "", true},
	}
	for _, c := range cases {
		if got := tokenEqual(c.a, c.b); got != c.want {
			t.Errorf("%s: tokenEqual(%q,%q)=%v want %v", c.name, c.a, c.b, got, c.want)
		}
	}
}

func TestAuthorizedThreeChannels(t *testing.T) {
	s := New(nil, "t0ken-abc")
	// Bearer header 正/误
	r := httptest.NewRequest("POST", "/jsonrpc", nil)
	r.Header.Set("Authorization", "Bearer t0ken-abc")
	if !s.authorized(r, nil) {
		t.Fatal("Bearer ok-token 应通过")
	}
	r2 := httptest.NewRequest("POST", "/jsonrpc", nil)
	r2.Header.Set("Authorization", "Bearer t0ken-abd")
	if s.authorized(r2, nil) {
		t.Fatal("Bearer 错 token 应拒绝")
	}
	// query ?token= 正/误
	r3 := httptest.NewRequest("POST", "/jsonrpc?token=t0ken-abc", nil)
	if !s.authorized(r3, nil) {
		t.Fatal("query ok-token 应通过")
	}
	r4 := httptest.NewRequest("POST", "/jsonrpc?token=t0ken-abd", nil)
	if s.authorized(r4, nil) {
		t.Fatal("query 错 token 应拒绝")
	}
	// params[0] "token:xxx" 正/误
	p := []json.RawMessage{json.RawMessage(`"token:t0ken-abc"`)}
	r5 := httptest.NewRequest("POST", "/jsonrpc", nil)
	if !s.authorized(r5, p) {
		t.Fatal("params ok-token 应通过")
	}
	p2 := []json.RawMessage{json.RawMessage(`"token:t0ken-abd"`)}
	r6 := httptest.NewRequest("POST", "/jsonrpc", nil)
	if s.authorized(r6, p2) {
		t.Fatal("params 错 token 应拒绝")
	}
	// 无任何凭据
	r7 := httptest.NewRequest("POST", "/jsonrpc", nil)
	if s.authorized(r7, nil) {
		t.Fatal("无凭据应拒绝")
	}
}
