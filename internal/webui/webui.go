// Package webui serves the embedded WebUI over the RPC port with
// no-store caching, plus skin-pack (theme) CSS injection.
package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

//go:embed dist/*
var distFS embed.FS

var themesDir string

// authToken 非空时 /ui/ 静态资源与同源端点要求 token（网关公网暴露场景）。
// 空字符串 = 不鉴权（保持旧行为）。由入口经 SetAuthToken 注入。
var authToken string

// SetAuthToken 设置 /ui/ 静态资源鉴权 token；空 = 不鉴权。
func SetAuthToken(tok string) { authToken = tok }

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
func Handler() http.Handler {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		panic(err)
	}
	fileServer := http.FileServer(http.FS(sub))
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
		fileServer.ServeHTTP(w, r)
	})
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
		if e.IsDir() && e.Name() != "default" {
			out = append(out, e.Name())
		}
	}
	return out
}
