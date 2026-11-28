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
