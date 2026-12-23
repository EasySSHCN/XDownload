// GW3-FIX-20261223 回归用例：SPA fallback（index.html 兜底）。
// 缺口①关联面：壳 gwBase=/gw/ 形态下 ArkWeb 加载 <gwBase> → GET /gw 落在
// dist 内不存在的路径 → 404。开启 SetSPAFallback(true) 后 GET/HEAD 未命中
// 文件回落 index.html；默认关闭保持桌面 /ui/ 零行为差异。
package webui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// newPOSTServer 起 httptest 服务器供 POST 用例。
func newPOSTServer(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func readAll(t *testing.T, resp *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return string(b)
}

// TestSPAFallbackOn：开启后 GET /gw 与任意 SPA 路由回落 index.html；
// 真实文件（index.html 自身）照常命中。
func TestSPAFallbackOn(t *testing.T) {
	resetWebUIState(t)
	SetSPAFallback(true)
	t.Cleanup(func() { SetSPAFallback(false) })

	for _, target := range []string{"/", "/gw", "/gw/", "/some/spa/route?x=1"} {
		code, body := doGet(t, Handler(), target)
		if code != http.StatusOK {
			t.Fatalf("GET %s: status=%d want 200 (SPA fallback)", target, code)
		}
		if body != embeddedIndex(t) {
			t.Fatalf("GET %s: body 不是 index.html", target)
		}
	}
}

// TestSPAFallbackOffByDefault：默认关闭——不存在的路径保持 404（零行为差异）。
func TestSPAFallbackOffByDefault(t *testing.T) {
	resetWebUIState(t)
	code, _ := doGet(t, Handler(), "/gw")
	if code != http.StatusNotFound {
		t.Fatalf("default GET /gw: status=%d want 404 (zero-diff)", code)
	}
}

// TestSPAFallbackPOSTNotRewritten：POST 写方法不兜底（仍 404）。
func TestSPAFallbackPOSTNotRewritten(t *testing.T) {
	resetWebUIState(t)
	SetSPAFallback(true)
	t.Cleanup(func() { SetSPAFallback(false) })
	srv := newPOSTServer(t, Handler())
	defer srv.Close()
	resp, err := srv.Client().Post(srv.URL+"/gw", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatalf("POST /gw: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("POST /gw: status=%d want 404（写方法不 SPA 兜底）body=%s", resp.StatusCode, readAll(t, resp))
	}
}
