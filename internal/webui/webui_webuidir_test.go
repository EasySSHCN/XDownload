// H-102 回归用例：--webui-dir 外挂 WebUI 调试口。
// 覆盖三态——显式目录命中自定义 index.html；未指定时仍是内嵌 go:embed 页；
// 非法/不存在目录返回清晰错误且不静默回落（含鉴权不回归）。
package webui

import (
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// overrideMarker 是自制 index.html 里的唯一标记，用于证明响应来自外挂目录。
const overrideMarker = "WEBUI-OVERRIDE-OK"

// resetWebUIState 把包级全局（外挂目录 / 鉴权 token）还原成缺省态，
// 避免用例互相污染（Handler 在构造时读取 externalDir，必须先置位再构造）。
func resetWebUIState(t *testing.T) {
	t.Helper()
	if err := SetExternalDir(""); err != nil {
		t.Fatalf("reset external dir: %v", err)
	}
	SetAuthToken("")
	t.Cleanup(func() {
		_ = SetExternalDir("")
		SetAuthToken("")
	})
}

// embeddedIndex 直接读 go:embed 的 index.html，作为"内嵌页"的精确基准。
func embeddedIndex(t *testing.T) string {
	t.Helper()
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		t.Fatalf("fs.Sub(dist): %v", err)
	}
	b, err := fs.ReadFile(sub, "index.html")
	if err != nil {
		t.Fatalf("read embedded index.html: %v", err)
	}
	return string(b)
}

// doGet 用 httptest 跑一次 GET，返回状态码与 body。
func doGet(t *testing.T, h http.Handler, target string) (int, string) {
	t.Helper()
	srv := httptest.NewServer(h)
	defer srv.Close()
	resp, err := http.Get(srv.URL + target)
	if err != nil {
		t.Fatalf("GET %s: %v", target, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body %s: %v", target, err)
	}
	return resp.StatusCode, string(b)
}

// writeOverrideDir 造一个含唯一标记 index.html 的临时目录。
func writeOverrideDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	html := "<!DOCTYPE html>\n<html><head><title>override</title></head>\n<body>" +
		overrideMarker + "</body></html>\n"
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(html), 0o644); err != nil {
		t.Fatalf("write override index.html: %v", err)
	}
	return dir
}

// TestHandlerDefaultServesEmbedded：未指定 --webui-dir 时行为与现状完全一致（内嵌页）。
func TestHandlerDefaultServesEmbedded(t *testing.T) {
	resetWebUIState(t)
	want := embeddedIndex(t)

	code, body := doGet(t, Handler(), "/")
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	if body != want {
		t.Fatalf("默认应返回内嵌 index.html，实际不匹配（len got=%d want=%d）", len(body), len(want))
	}
	if strings.Contains(body, overrideMarker) {
		t.Fatalf("内嵌页不应包含外挂标记 %q", overrideMarker)
	}
	if ExternalDir() != "" {
		t.Fatalf("ExternalDir() = %q, want empty", ExternalDir())
	}
}

// TestHandlerExternalDirOverride：显式目录命中自定义 index.html（且不再是内嵌页）。
func TestHandlerExternalDirOverride(t *testing.T) {
	resetWebUIState(t)
	dir := writeOverrideDir(t)
	if err := SetExternalDir(dir); err != nil {
		t.Fatalf("SetExternalDir(%q): %v", dir, err)
	}
	if got, want := ExternalDir(), mustAbs(t, dir); got != want {
		t.Fatalf("ExternalDir() = %q, want %q", got, want)
	}

	code, body := doGet(t, Handler(), "/")
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	if !strings.Contains(body, overrideMarker) {
		t.Fatalf("/ui/ 未命中外挂 index.html（标记 %q 缺失）: %q", overrideMarker, body)
	}
	if body == embeddedIndex(t) {
		t.Fatal("/ui/ 仍返回内嵌页，外挂目录未生效")
	}
}

// TestSetExternalDirRejectsInvalid：不存在 / 非目录 / 缺 index.html 都要给出清晰错误，
// 且失败的调用不得改变现状（不静默回落到内嵌页，也不残留半生效状态）。
func TestSetExternalDirRejectsInvalid(t *testing.T) {
	resetWebUIState(t)

	missing := filepath.Join(t.TempDir(), "no-such-ui-dir")
	fileNotDir := filepath.Join(t.TempDir(), "ui.html")
	if err := os.WriteFile(fileNotDir, []byte("<html></html>"), 0o644); err != nil {
		t.Fatalf("write plain file: %v", err)
	}
	emptyDir := t.TempDir() // 存在但没有 index.html

	cases := []struct {
		name string
		dir  string
		want string // 错误信息必须包含的片段
	}{
		{"nonexistent", missing, "no-such-ui-dir"},
		{"file-not-dir", fileNotDir, "not a directory"},
		{"missing-index", emptyDir, "index.html not found"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := SetExternalDir(c.dir)
			if err == nil {
				t.Fatalf("SetExternalDir(%q) 应返回错误，实际 nil", c.dir)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("错误信息 %q 未包含 %q", err.Error(), c.want)
			}
			if ExternalDir() != "" {
				t.Fatalf("失败后 ExternalDir() = %q，应保持空（不静默回落）", ExternalDir())
			}
			// 失败后 Handler 仍是内嵌页：证明"错误中止"而非"静默换源"。
			code, body := doGet(t, Handler(), "/")
			if code != http.StatusOK || body != embeddedIndex(t) {
				t.Fatalf("失败调用后应仍服务内嵌页，实际 code=%d len=%d", code, len(body))
			}
		})
	}
}

// TestExternalDirAuthNotRegressed：外挂目录下 /ui/ 仍需 token（缺 token → 401）。
func TestExternalDirAuthNotRegressed(t *testing.T) {
	resetWebUIState(t)
	SetAuthToken("webuidir-token")
	dir := writeOverrideDir(t)
	if err := SetExternalDir(dir); err != nil {
		t.Fatalf("SetExternalDir(%q): %v", dir, err)
	}
	h := Handler()

	code, body := doGet(t, h, "/")
	if code != http.StatusUnauthorized {
		t.Fatalf("缺 token 应 401，实际 %d body=%q", code, body)
	}
	code, body = doGet(t, h, "/?token=wrong")
	if code != http.StatusUnauthorized {
		t.Fatalf("错误 token 应 401，实际 %d", code)
	}
	code, body = doGet(t, h, "/?token=webuidir-token")
	if code != http.StatusOK {
		t.Fatalf("正确 token 应 200，实际 %d", code)
	}
	if !strings.Contains(body, overrideMarker) {
		t.Fatalf("带 token 时应命中外挂页，实际 body=%q", body)
	}
}

func mustAbs(t *testing.T, p string) string {
	t.Helper()
	abs, err := filepath.Abs(p)
	if err != nil {
		t.Fatalf("filepath.Abs(%q): %v", p, err)
	}
	return abs
}
