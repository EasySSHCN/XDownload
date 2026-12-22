package bt

// bt_loopback_test.go —— BT-PROBE-FIX-20261222（LB 2026-12-22 零容忍口径）：
// 测试态 BT 管理器的全部监听地址必须是回环（127.0.0.1/::1），绝不绑 0.0.0.0。

import (
	"testing"
)

func TestLoopbackManagerBindsLoopbackOnly(t *testing.T) {
	m, err := NewLoopbackManagerForTest(t.TempDir())
	if err != nil {
		t.Fatalf("NewLoopbackManagerForTest: %v", err)
	}
	t.Cleanup(func() { _ = m.Close() })
	addrs := m.client.ListenAddrs()
	if len(addrs) == 0 {
		t.Fatal("no listen addrs")
	}
	for _, a := range addrs {
		ip := splitHostPortIP(a.String())
		if ip == "0.0.0.0" || ip == "::" {
			t.Fatalf("loopback manager bound non-loopback addr %s", a)
		}
	}
	// dir 客户端同口径（2026-12-22 09:00 弹窗根因：clientForDir 曾绑 0.0.0.0）
	dc, err := m.clientForDir(t.TempDir())
	if err != nil {
		t.Fatalf("clientForDir: %v", err)
	}
	for _, a := range dc.ListenAddrs() {
		ip := splitHostPortIP(a.String())
		if ip == "0.0.0.0" || ip == "::" {
			t.Fatalf("loopback dir client bound non-loopback addr %s", a)
		}
	}
}

// splitHostPortIP 从 addr 字符串取主机部分（容忍 [::1]:port 形态）。
func splitHostPortIP(s string) string {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == ':' {
			host := s[:i]
			if len(host) > 1 && host[0] == '[' && host[len(host)-1] == ']' {
				host = host[1 : len(host)-1]
			}
			return host
		}
	}
	return s
}
