// Package webui serves the embedded WebUI over the RPC port with
// no-store caching, plus skin-pack (theme) CSS injection.
package webui

import (
	"embed"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/xdownload/xdownload/internal/ui/xtheme"
)

//go:embed dist/*
var distFS embed.FS

var themesDir string

// externalDir 非空时 /ui/ 静态页改从该目录读取（H-102 外挂 WebUI 调试口）；
// 空 = 沿用 internal/webui/dist 的 go:embed 内嵌页 —— 默认零行为差异。
var externalDir string

// SetExternalDir 设置外挂 WebUI 目录（H-102：改 UI 免重编的调试口）。
// 显式指定时 /ui/ 从该目录读取；传空串恢复内嵌页 —— 默认零行为差异。
// 目录不存在 / 不是目录 / 缺 index.html 均返回错误，由调用方中止启动，
// 不静默回落到内嵌页（避免"改了目录没生效却以为生效"）。
func SetExternalDir(dir string) error {
	if dir == "" {
		externalDir = ""
		return nil
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("webui dir %q: %v", dir, err)
	}
	st, err := os.Stat(abs)
	if err != nil {
		return fmt.Errorf("webui dir %q: %v", dir, err)
	}
	if !st.IsDir() {
		return fmt.Errorf("webui dir %q: not a directory", dir)
	}
	if fi, err := os.Stat(filepath.Join(abs, "index.html")); err != nil || fi.IsDir() {
		return fmt.Errorf("webui dir %q: index.html not found", dir)
	}
	externalDir = abs
	return nil
}

// ExternalDir 返回当前生效的外挂 WebUI 目录（空 = 使用内嵌 dist）。
func ExternalDir() string { return externalDir }

// authToken 非空时 /ui/ 静态资源与同源端点要求 token（网关公网暴露场景）。
// 空字符串 = 不鉴权（保持旧行为）。由入口经 SetAuthToken 注入。
var authToken string

// SetAuthToken 设置 /ui/ 静态资源鉴权 token；空 = 不鉴权。
func SetAuthToken(tok string) { authToken = tok }

// spaFallback GW3-FIX-20261223：true 时 GET/HEAD 命中 dist 内不存在文件的路径
// （如 /gw、任意 SPA 路由）回落 index.html，修 "GET /gw -> 404"。
// 默认 false —— 桌面 /ui/ 既有面零行为差异；gwrun2 经 SetSPAFallback(true) 打开。
var spaFallback bool

// SetSPAFallback 开关 SPA fallback（index.html 兜底）。gwrun2 用。
func SetSPAFallback(on bool) { spaFallback = on }

// Authorized 判断请求是否携带有效 token：query ?token= 优先，其次 cookie
// xd_token（首次带 ?token= 访问时由 Handler 下发，子资源请求免重复携带）。
// authToken 为空恒真（未启用鉴权）。
func Authorized(r *http.Request) bool {
	if authToken == "" {
		return true
	}
	if r.URL.Query().Get("token") == authToken {
		return true
	}
	if c, err := r.Cookie("xd_token"); err == nil && c.Value == authToken {
		return true
	}
	return false
}

// SetThemesDir 指定皮肤包目录；激活皮肤的 override.css 在 /ui/theme.css 提供。
func SetThemesDir(dir string) { themesDir = dir }

// Handler returns the WebUI filesystem handler with no-store caching,
// so UI 更新后 WebView2/浏览器不会复用旧脚本缓存。
// H-102：SetExternalDir 显式指定目录时该目录优先；未指定时走 go:embed，默认零行为差异。
func Handler() http.Handler {
	var root fs.FS
	if externalDir != "" {
		root = os.DirFS(externalDir)
	} else {
		sub, err := fs.Sub(distFS, "dist")
		if err != nil {
			panic(err)
		}
		root = sub
	}
	fileServer := http.FileServer(http.FS(root))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if authToken != "" && !Authorized(r) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte("401 Unauthorized: missing or invalid RPC token.\n" +
				"Append ?token=<RPC_TOKEN> to the URL; a session cookie will be set for subsequent requests."))
			return
		}
		// query 携带 token 的首次访问 → 下发会话 cookie，静态子资源（app.js/app.css/locales）
		// 与 /native-titlebar 等同源 fetch 免 token 直接过（fetch 默认 same-origin 带 cookie）。
		if authToken != "" && r.URL.Query().Get("token") == authToken {
			http.SetCookie(w, &http.Cookie{
				Name: "xd_token", Value: authToken, Path: "/",
				HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 60 * 60 * 24 * 30,
			})
		}
		w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
		w.Header().Set("Pragma", "no-cache")
		// GW3-FIX-20261223：SPA fallback —— dist 内无此文件且方法为 GET/HEAD 时
		// 以 "/" 重入 FileServer（serve index.html）。已知 API 前缀在 gateway
		// mux 精确注册，不会进入本 handler；POST 等写方法不兜底。
		if spaFallback && (r.Method == http.MethodGet || r.Method == http.MethodHead) && !distFileExists(root, r.URL.Path) {
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/"
			fileServer.ServeHTTP(w, r2)
			return
		}
		fileServer.ServeHTTP(w, r)
	})
}

// distFileExists 判断请求路径在静态根内是否存在为普通文件（目录与不存在均算否）。
func distFileExists(root fs.FS, urlPath string) bool {
	name := strings.TrimPrefix(urlPath, "/")
	if name == "" {
		return true // "/" 由 FileServer 自行处理 index.html
	}
	st, err := fs.Stat(root, path.Clean(name))
	return err == nil && !st.IsDir()
}

// activeThemeName 读取激活皮肤名（default = 不注入）。
func activeThemeName() string {
	if themesDir == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(themesDir, "active.txt"))
	if err != nil {
		return ""
	}
	name := strings.TrimSpace(string(b))
	if name == "" || name == "default" {
		return ""
	}
	return name
}

// ThemeCSS 返回激活皮肤的 override.css 内容（违规/缺失返回 nil）。
func ThemeCSS() []byte {
	name := activeThemeName()
	if name == "" {
		return nil
	}
	// RV-20261213 F13（复审 P3）：读侧同样过 xtheme.IsValidID。写侧（入口 setTheme）
	// 已校验，但 active.txt 是可手工编辑的文本文件——里面写 `../../x` 时
	// filepath.Join 会拼出 themesDir 之外的路径。非法 id 一律按"无自定义主题"处理。
	if !xtheme.IsValidID(name) {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(themesDir, name, "override.css"))
	if err != nil {
		return nil
	}
	low := strings.ToLower(string(b))
	if strings.Contains(low, "<script") || strings.Contains(low, "@import") || strings.Contains(low, "url(http") {
		return nil // 违规皮肤拒绝注入
	}
	return b
}

// ListThemes 枚举皮肤包目录（default 为内置）。
func ListThemes(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []string{"default"}
	}
	out := []string{"default"}
	for _, e := range entries {
		if !e.IsDir() || e.Name() == "default" {
			continue
		}
		// RV-20261213 F7：跳过点号目录（.xtheme-tmp-* 崩溃残留不是皮肤包）。
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		out = append(out, e.Name())
	}
	return out
}
