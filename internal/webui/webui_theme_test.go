package webui

// RV-20261213 F13 回归（复审报告-20261213-代码 §3 F13 / P3）：
// ThemeCSS 读侧必须同样过 xtheme.IsValidID —— active.txt 是可手工编辑的文本，
// 写侧校验挡不住它。非法 id 一律按"无自定义主题"处理（返回空 CSS），不读该路径。
//
// 抽验方法：把 ThemeCSS 里 `if !xtheme.IsValidID(name) { return nil }` 删掉，
// TestThemeCSSRejectsInvalidActiveID 立刻变红（会读到 themesDir 之外的 evil 皮肤）。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// setThemesDirForTest 设置包级 themesDir 并在用例结束后还原（全局状态隔离）。
func setThemesDirForTest(t *testing.T, dir string) {
	t.Helper()
	SetThemesDir(dir)
	t.Cleanup(func() { SetThemesDir("") })
}

// writeTheme 在 <themesRoot>/<id>/override.css 写一份可识别的皮肤 CSS。
func writeTheme(t *testing.T, themesRoot, id, body string) string {
	t.Helper()
	dir := filepath.Join(themesRoot, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "override.css"), []byte(body), 0o644); err != nil {
		t.Fatalf("write override.css %s: %v", dir, err)
	}
	return dir
}

// setActive 写 themesRoot/active.txt。
func setActive(t *testing.T, themesRoot, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(themesRoot, "active.txt"), []byte(name), 0o644); err != nil {
		t.Fatalf("write active.txt: %v", err)
	}
}

// 合法 id：读侧正常返回 override.css（证明新增校验没有误伤正常路径）。
func TestThemeCSSReadsValidActiveTheme(t *testing.T) {
	root := filepath.Join(t.TempDir(), "themes")
	setThemesDirForTest(t, root)
	const want = ":root{--xd-primary:#8b5cf6;}"
	writeTheme(t, root, "aurora", want)
	setActive(t, root, "aurora")

	if got := string(ThemeCSS()); got != want {
		t.Fatalf("合法激活皮肤应返回 override.css，实际 %q", got)
	}
}

// 非法 id（路径穿越 / 绝对路径 / 大写 / 保留设备名 / 空白）一律返回空 CSS，
// 且**不得**读到 themesDir 之外的 override.css。
func TestThemeCSSRejectsInvalidActiveID(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "themes")
	setThemesDirForTest(t, root)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("mkdir themes root: %v", err)
	}

	// 越界目标：themes 的兄弟目录 evil/override.css。若读侧不校验，
	// active.txt 里的 "../evil" 会被 filepath.Join 拼到这里。
	writeTheme(t, base, "evil", ":root{--evil:1;}")
	if _, err := os.Stat(filepath.Join(base, "evil", "override.css")); err != nil {
		t.Fatalf("越界样本未就绪: %v", err)
	}

	cases := []struct{ name, active string }{
		{"traversal", "../evil"},
		{"traversal-deep", "../../../../etc/passwd"},
		{"absolute", filepath.Join(base, "evil")},
		{"uppercase", "Aurora"},
		{"too-short", "a"},
		{"reserved-device", "con"},
		{"dots", ".."},
		{"space", "au rora"},
		{"empty-after-trim", "   "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			setActive(t, root, c.active)
			if got := ThemeCSS(); len(got) != 0 {
				t.Fatalf("active.txt=%q 属非法 id，ThemeCSS 应返回空，实际 %q", c.active, got)
			}
		})
	}
}

// 合法 id 但目录/CSS 不存在：仍返回空（原有语义不变）。
func TestThemeCSSCleanWhenThemeMissing(t *testing.T) {
	root := filepath.Join(t.TempDir(), "themes")
	setThemesDirForTest(t, root)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	setActive(t, root, "ghost")
	if got := ThemeCSS(); len(got) != 0 {
		t.Fatalf("皮肤不存在应返回空，实际 %q", got)
	}
	if got := ThemeCSS(); strings.Contains(string(got), "evil") {
		t.Fatalf("不应读到任何越界内容: %q", got)
	}
}

// RV-20261213 F7 协同：ListThemes 不列点号目录（残留 .xtheme-tmp-* 不是皮肤）。
func TestListThemesSkipsDotDirs(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"aurora", ".xtheme-tmp-abc", "default"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	got := ListThemes(root)
	want := []string{"default", "aurora"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("ListThemes = %v, want %v", got, want)
	}
}
