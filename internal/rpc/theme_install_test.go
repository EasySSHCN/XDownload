// H-76（.xtheme 安装入口）RPC 接线测试：只验证 dispatch 语义与 hook 透传，
// 皮肤包本身的解析/落位由 internal/ui/xtheme 的单测覆盖（全离线）。
package rpc

import (
	"errors"
	"strings"
	"testing"

	"github.com/xdownload/xdownload/internal/ui/xtheme"
)

func TestInstallThemeHookNotAvailable(t *testing.T) {
	s, _, _ := newTestServer(t)
	for _, method := range []string{"xdownload.installTheme", "xdownload.removeTheme"} {
		res := call(t, s, method, "x")
		if res == nil || res.Error == nil || res.Error.Code != -2 {
			t.Fatalf("%s 未接线应返回 -2: %+v", method, res)
		}
	}
}

func TestInstallThemeEmptyPath(t *testing.T) {
	s, _, _ := newTestServer(t)
	s.InstallTheme = func(string, bool) (*xtheme.Theme, error) {
		t.Fatalf("空路径不应触达 hook")
		return nil, nil
	}
	res := call(t, s, "xdownload.installTheme", "   ")
	if res == nil || res.Error == nil || !strings.Contains(res.Error.Message, "empty zipPath") {
		t.Fatalf("空路径应报错: %+v", res)
	}
}

func TestInstallThemeSuccessAndForcePassthrough(t *testing.T) {
	s, _, _ := newTestServer(t)
	var gotPath string
	var gotForce bool
	s.InstallTheme = func(zipPath string, force bool) (*xtheme.Theme, error) {
		gotPath, gotForce = zipPath, force
		return &xtheme.Theme{
			ID: "aurora", Version: "1.0.0", MinAppVersion: "1.0.0",
			Tokens:      map[string]string{"--xd-primary": "#8b5cf6"},
			Assets:      []string{"bg.png"},
			InstalledAt: "2026-12-13T05:00:00Z",
			Warnings:    []string{"已忽略可执行文件 \"a.exe\""},
		}, nil
	}
	res := call(t, s, "xdownload.installTheme", `C:\themes\aurora.xtheme`, map[string]any{"force": true})
	if res == nil || res.Error != nil {
		t.Fatalf("安装应成功: %+v", res)
	}
	if gotPath != `C:\themes\aurora.xtheme` || !gotForce {
		t.Fatalf("hook 入参不符 path=%q force=%v", gotPath, gotForce)
	}
	m, ok := res.Result.(map[string]any)
	if !ok {
		t.Fatalf("结果应为对象: %T", res.Result)
	}
	if m["id"] != "aurora" || m["tokenCount"] != 1 || m["installedAt"] != "2026-12-13T05:00:00Z" {
		t.Fatalf("结果投影不符: %+v", m)
	}
	if w, ok := m["warnings"].([]string); !ok || len(w) != 1 {
		t.Fatalf("warnings 应透传: %+v", m["warnings"])
	}
}

func TestInstallThemeErrorPassthrough(t *testing.T) {
	s, _, _ := newTestServer(t)
	s.InstallTheme = func(string, bool) (*xtheme.Theme, error) {
		return nil, errors.New("皮肤包 \"aurora\" 要求 app 版本 ≥ 99.0.0，当前 v1.4.19")
	}
	res := call(t, s, "xdownload.installTheme", "x.xtheme")
	if res == nil || res.Error == nil || res.Error.Code != -1 {
		t.Fatalf("错误应透传为 -1: %+v", res)
	}
	if !strings.Contains(res.Error.Message, "99.0.0") {
		t.Fatalf("错误文案应可读: %q", res.Error.Message)
	}
}

func TestInstallThemeBadOptions(t *testing.T) {
	s, _, _ := newTestServer(t)
	s.InstallTheme = func(string, bool) (*xtheme.Theme, error) {
		t.Fatalf("非法 options 不应触达 hook")
		return nil, nil
	}
	res := call(t, s, "xdownload.installTheme", "x.xtheme", "not-an-object")
	if res == nil || res.Error == nil || !strings.Contains(res.Error.Message, "invalid options") {
		t.Fatalf("非法 options 应报错: %+v", res)
	}
}

func TestRemoveTheme(t *testing.T) {
	s, _, _ := newTestServer(t)
	s.RemoveTheme = func(id string) error {
		if id != "aurora" {
			t.Fatalf("id 透传不符: %q", id)
		}
		return nil
	}
	res := call(t, s, "xdownload.removeTheme", "aurora")
	if res == nil || res.Error != nil || res.Result != "OK" {
		t.Fatalf("卸载成功应返回 OK: %+v", res)
	}

	s.RemoveTheme = func(string) error { return errors.New("卸载失败: 皮肤包 \"ghost\" 未安装") }
	res = call(t, s, "xdownload.removeTheme", "ghost")
	if res == nil || res.Error == nil || res.Error.Code != -1 {
		t.Fatalf("卸载失败应返回 -1: %+v", res)
	}
	if res := call(t, s, "xdownload.removeTheme", " "); res == nil || res.Error == nil {
		t.Fatalf("空 id 应报错: %+v", res)
	}
}
