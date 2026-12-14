// 离线单测（H-75/H-76）：全部皮肤包由测试自建 zip，无网络、无真机、无外部产物。
// 临时目录一律走 t.TempDir()（自带 t.Cleanup）。
package xtheme

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// ---- 构造工具 ----

type zipEntry struct {
	name string
	data []byte
	mode os.FileMode // 0 = 普通文件 0644
}

func themeMap(id string) map[string]any {
	return map[string]any{
		"schemaVersion": 1,
		"id":            id,
		"name": map[string]any{
			"zh-CN": "极光", "zh-TW": "極光", "en": "Aurora", "ko": "오로라",
		},
		"author":        "XDownload",
		"version":       "1.0.0",
		"minAppVersion": "1.0.0",
		"tokens":        map[string]any{"--xd-primary": "#8b5cf6", "--xd-bg": "#0f1115"},
		"assets":        []string{"bg.png"},
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

func makeZip(t *testing.T, dir, name string, entries []zipEntry) string {
	t.Helper()
	p := filepath.Join(dir, name)
	f, err := os.Create(p)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	zw := zip.NewWriter(f)
	for _, e := range entries {
		hdr := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		mode := e.mode
		if mode == 0 {
			mode = 0o644
		}
		hdr.SetMode(mode)
		w, werr := zw.CreateHeader(hdr)
		if werr != nil {
			t.Fatalf("zip create %q: %v", e.name, werr)
		}
		if _, werr := w.Write(e.data); werr != nil {
			t.Fatalf("zip write %q: %v", e.name, werr)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("file close: %v", err)
	}
	return p
}

// makePkg 用给定 theme.json 覆盖值 + 资产字节组一个标准包。
func makePkg(t *testing.T, dir, name string, patch map[string]any, assets map[string][]byte) string {
	t.Helper()
	m := themeMap("aurora")
	for k, v := range patch {
		if v == nil {
			delete(m, k)
			continue
		}
		m[k] = v
	}
	entries := []zipEntry{{name: ThemeFileName, data: mustJSON(t, m)}}
	names := make([]string, 0, len(assets))
	for a := range assets {
		names = append(names, a)
	}
	sort.Strings(names)
	for _, a := range names {
		entries = append(entries, zipEntry{name: AssetsDirName + "/" + a, data: assets[a]})
	}
	return makeZip(t, dir, name, entries)
}

func pngBytes() []byte { return []byte("\x89PNG\r\n\x1a\nfakepngpayload") }

// assertNoLeftovers 断言 dataDir 下没有临时目录残留（失败路径不留半成品）。
func assertNoLeftovers(t *testing.T, dataDir string) {
	t.Helper()
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		if os.IsNotExist(err) {
			return
		}
		t.Fatalf("read dataDir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".xtheme-tmp-") || strings.HasPrefix(e.Name(), ".xtheme-old-") {
			t.Fatalf("临时残留: %s", e.Name())
		}
	}
}

func assertNotInstalled(t *testing.T, dataDir, id string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(dataDir, "themes", id)); err == nil {
		t.Fatalf("失败包不应落盘: %s", filepath.Join(dataDir, "themes", id))
	}
	assertNoLeftovers(t, dataDir)
}

// ---- 白名单 / 解析 ----

// TestTokenWhitelistMatchesAppCSS 锁死白名单 = web/dist/app.css :root token 区实测 13 键。
func TestTokenWhitelistMatchesAppCSS(t *testing.T) {
	want := []string{
		"--active-bg", "--bd", "--bd-soft", "--hover",
		"--xd-accent", "--xd-bg", "--xd-density", "--xd-muted",
		"--xd-primary", "--xd-radius", "--xd-row-divider", "--xd-surface", "--xd-text",
	}
	got := TokenKeys()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("白名单与 app.css 不一致:\n got=%v\nwant=%v", got, want)
	}
	for _, k := range got {
		if strings.HasPrefix(k, "--m-") {
			t.Fatalf("手机端扩展 token 不应进白名单: %s", k)
		}
	}
}

func TestParseThemeJSONValid(t *testing.T) {
	th, err := ParseThemeJSON(mustJSON(t, themeMap("aurora")))
	if err != nil {
		t.Fatalf("合法包应通过: %v", err)
	}
	if th.ID != "aurora" || th.Name.ZhCN != "极光" || th.Tokens["--xd-primary"] != "#8b5cf6" {
		t.Fatalf("解析结果不符: %+v", th)
	}
}

func TestParseThemeJSONRejectsBadTokenName(t *testing.T) {
	cases := []string{"--xd-pirmary", "--m-primary", "--bg", "background", "--xd-BG"}
	for _, tok := range cases {
		m := themeMap("aurora")
		m["tokens"] = map[string]any{tok: "#8b5cf6"}
		_, err := ParseThemeJSON(mustJSON(t, m))
		if !errors.Is(err, ErrInvalidPackage) || !strings.Contains(err.Error(), "白名单") {
			t.Fatalf("token %q 应因不在白名单被拒，err=%v", tok, err)
		}
	}
}

func TestParseThemeJSONRejectsBadColor(t *testing.T) {
	cases := []string{
		"red", "hsl(1,2%,3%)", "#12345", "#gggggg", "url(http://evil/x.png)",
		"javascript:alert(1)", "expression(alert(1))", "rgb(1,2)", "rgb(1,2,3,4)",
		"rgba(1,2,3)", "#8b5cf6; background:url(x)", "8px", "1",
	}
	for _, v := range cases {
		m := themeMap("aurora")
		m["tokens"] = map[string]any{"--xd-bg": v}
		_, err := ParseThemeJSON(mustJSON(t, m))
		if !errors.Is(err, ErrInvalidPackage) {
			t.Fatalf("颜色 %q 应被拒，err=%v", v, err)
		}
	}
	// 合法形态必须放行。
	for _, v := range []string{"#abc", "#AABBCC", "rgb(1,2,3)", "rgba(1,2,3,.5)", "rgba(0,0,0,0.08)", "var(--xd-primary)"} {
		m := themeMap("aurora")
		m["tokens"] = map[string]any{"--xd-bg": v}
		if _, err := ParseThemeJSON(mustJSON(t, m)); err != nil {
			t.Fatalf("颜色 %q 应放行，err=%v", v, err)
		}
	}
}

func TestParseThemeJSONRejectsBadMeta(t *testing.T) {
	t.Run("schemaVersion", func(t *testing.T) {
		m := themeMap("aurora")
		m["schemaVersion"] = 2
		if _, err := ParseThemeJSON(mustJSON(t, m)); !errors.Is(err, ErrInvalidPackage) {
			t.Fatalf("schemaVersion=2 应被拒: %v", err)
		}
	})
	t.Run("id", func(t *testing.T) {
		for _, id := range []string{"A", "a", "a b", "aurora!", "../evil", "default", strings.Repeat("a", 33)} {
			m := themeMap("aurora")
			m["id"] = id
			if _, err := ParseThemeJSON(mustJSON(t, m)); !errors.Is(err, ErrInvalidPackage) {
				t.Fatalf("id %q 应被拒: %v", id, err)
			}
		}
	})
	t.Run("unknownField", func(t *testing.T) {
		m := themeMap("aurora")
		m["script"] = "calc.exe"
		if _, err := ParseThemeJSON(mustJSON(t, m)); !errors.Is(err, ErrInvalidPackage) {
			t.Fatalf("未知顶层字段应被拒: %v", err)
		}
	})
	t.Run("version", func(t *testing.T) {
		for _, v := range []string{"1.0", "v1.0.0", "1.0.0-beta", ""} {
			m := themeMap("aurora")
			m["minAppVersion"] = v
			if _, err := ParseThemeJSON(mustJSON(t, m)); !errors.Is(err, ErrInvalidPackage) {
				t.Fatalf("minAppVersion %q 应被拒: %v", v, err)
			}
		}
	})
	t.Run("name", func(t *testing.T) {
		m := themeMap("aurora")
		m["name"] = map[string]any{"zh-CN": "", "en": ""}
		if _, err := ParseThemeJSON(mustJSON(t, m)); !errors.Is(err, ErrInvalidPackage) {
			t.Fatalf("空名称应被拒: %v", err)
		}
	})
	t.Run("emptyTokens", func(t *testing.T) {
		m := themeMap("aurora")
		m["tokens"] = map[string]any{}
		if _, err := ParseThemeJSON(mustJSON(t, m)); !errors.Is(err, ErrInvalidPackage) {
			t.Fatalf("空 tokens 应被拒: %v", err)
		}
	})
}

func TestParseThemeJSONRejectsBadAssetName(t *testing.T) {
	for _, a := range []string{"../../evil.png", "/etc/passwd.png", "sub/bg.png", "bg.gif", "bg.svg", "bg.exe", "..png"} {
		m := themeMap("aurora")
		m["assets"] = []string{a}
		if _, err := ParseThemeJSON(mustJSON(t, m)); !errors.Is(err, ErrInvalidPackage) {
			t.Fatalf("资产名 %q 应被拒: %v", a, err)
		}
	}
}

func TestCompareSemverAndNormalize(t *testing.T) {
	if CompareSemver("1.4.0", "1.4.19") != -1 || CompareSemver("1.4.19", "1.4.19") != 0 || CompareSemver("2.0.0", "1.9.9") != 1 {
		t.Fatalf("CompareSemver 结果不符")
	}
	cases := map[string]string{"v1.4.19": "1.4.19", "1.4.19-beta.1": "1.4.19", "1.4": "1.4.0", "": "0.0.0", "v2.0.0+build7": "2.0.0"}
	for in, want := range cases {
		if got := normalizeAppVersion(in); got != want {
			t.Fatalf("normalizeAppVersion(%q)=%q want %q", in, got, want)
		}
	}
}

// ---- 安装 / 枚举 / 卸载 ----

func TestInstallThenList(t *testing.T) {
	dataDir := t.TempDir()
	pkg := makePkg(t, t.TempDir(), "aurora.xtheme", nil, map[string][]byte{"bg.png": pngBytes()})

	th, err := Install(pkg, dataDir, "v1.4.19")
	if err != nil {
		t.Fatalf("安装应成功: %v", err)
	}
	if th.ID != "aurora" || th.InstalledAt == "" {
		t.Fatalf("安装结果缺字段: %+v", th)
	}
	dir := filepath.Join(dataDir, "themes", "aurora")
	for _, f := range []string{ThemeFileName, AssetsDirName + "/bg.png", OverrideCSSName, InstalledMetaName} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Fatalf("落位缺失 %s: %v", f, err)
		}
	}
	// theme.json 原字节保留（不写回 installedAt），可复核作者内容。
	got, err := os.ReadFile(filepath.Join(dir, ThemeFileName))
	if err != nil {
		t.Fatalf("read theme.json: %v", err)
	}
	if !bytes.Equal(got, mustJSON(t, themeMap("aurora"))) {
		t.Fatalf("theme.json 不应被改写")
	}
	// installed.json 带 installedAt。
	meta, err := readInstalledMeta(dir)
	if err != nil || meta.InstalledAt == "" || meta.AppVersion != "v1.4.19" {
		t.Fatalf("installed.json 不符: %+v err=%v", meta, err)
	}
	css, _ := os.ReadFile(filepath.Join(dir, OverrideCSSName))
	for _, want := range []string{":root, :root[data-theme=light]", ":root[data-theme=dark]", "prefers-color-scheme: dark", "--xd-primary: #8b5cf6;"} {
		if !strings.Contains(string(css), want) {
			t.Fatalf("override.css 缺 %q:\n%s", want, css)
		}
	}
	for _, bad := range []string{"<script", "@import", "url("} {
		if strings.Contains(string(css), bad) {
			t.Fatalf("override.css 不得含 %q", bad)
		}
	}

	items, err := List(dataDir)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 1 || items[0].Theme == nil || items[0].Theme.ID != "aurora" || items[0].Err != nil {
		t.Fatalf("List 结果不符: %+v", items)
	}
	assertNoLeftovers(t, dataDir)
}

func TestInstallRejectsMissingThemeJSON(t *testing.T) {
	dataDir := t.TempDir()
	pkg := makeZip(t, t.TempDir(), "nojson.xtheme", []zipEntry{
		{name: AssetsDirName + "/bg.png", data: pngBytes()},
	})
	_, err := Install(pkg, dataDir, "1.4.19")
	if !errors.Is(err, ErrInvalidPackage) || !strings.Contains(err.Error(), ThemeFileName) {
		t.Fatalf("缺 theme.json 应给可读错误: %v", err)
	}
	if entries, _ := os.ReadDir(filepath.Join(dataDir, "themes")); len(entries) != 0 {
		t.Fatalf("失败包不应在 themes/ 落任何条目: %v", entries)
	}
	assertNoLeftovers(t, dataDir)
}

func TestInstallRejectsBadTokenWithoutDiskWrite(t *testing.T) {
	dataDir := t.TempDir()
	pkg := makePkg(t, t.TempDir(), "badtoken.xtheme",
		map[string]any{"tokens": map[string]any{"--xd-nope": "#8b5cf6"}},
		map[string][]byte{"bg.png": pngBytes()})
	_, err := Install(pkg, dataDir, "1.4.19")
	if !errors.Is(err, ErrInvalidPackage) || !strings.Contains(err.Error(), "白名单") {
		t.Fatalf("非法 token 应给可读错误: %v", err)
	}
	assertNotInstalled(t, dataDir, "aurora")
}

func TestInstallRejectsBadColorWithoutDiskWrite(t *testing.T) {
	dataDir := t.TempDir()
	pkg := makePkg(t, t.TempDir(), "badcolor.xtheme",
		map[string]any{"tokens": map[string]any{"--xd-bg": "red"}},
		map[string][]byte{"bg.png": pngBytes()})
	_, err := Install(pkg, dataDir, "1.4.19")
	if !errors.Is(err, ErrInvalidPackage) {
		t.Fatalf("非法颜色应给可读错误: %v", err)
	}
	assertNotInstalled(t, dataDir, "aurora")
}

func TestInstallRejectsTraversalAssetName(t *testing.T) {
	dataDir := t.TempDir()
	pkgDir := t.TempDir()
	// (a) assets 声明里带穿越
	pkg := makePkg(t, pkgDir, "trav.xtheme",
		map[string]any{"assets": []string{"../../evil.png"}}, map[string][]byte{})
	_, err := Install(pkg, dataDir, "1.4.19")
	if !errors.Is(err, ErrInvalidPackage) {
		t.Fatalf("穿越资产名应被拒: %v", err)
	}
	assertNotInstalled(t, dataDir, "aurora")

	// (b) zip 条目名带穿越（声明本身合法，靠条目预检拦）
	m := themeMap("aurora")
	entries := []zipEntry{
		{name: ThemeFileName, data: mustJSON(t, m)},
		{name: "../evil.png", data: pngBytes()},
	}
	pkg2 := makeZip(t, pkgDir, "trav2.xtheme", entries)
	_, err = Install(pkg2, dataDir, "1.4.19")
	if !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("穿越条目应被拒: %v", err)
	}
	if _, err := os.Stat(filepath.Join(pkgDir, "evil.png")); err == nil {
		t.Fatalf("不得在包外写出文件")
	}
	assertNotInstalled(t, dataDir, "aurora")

	// (c) 反斜杠穿越（Windows 风格）
	pkg3 := makeZip(t, pkgDir, "trav3.xtheme", []zipEntry{
		{name: ThemeFileName, data: mustJSON(t, m)},
		{name: `..\evil.png`, data: pngBytes()},
	})
	if _, err := Install(pkg3, dataDir, "1.4.19"); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("反斜杠穿越条目应被拒: %v", err)
	}
}

func TestInstallRejectsAbsoluteAndSymlinkEntries(t *testing.T) {
	dataDir := t.TempDir()
	m := mustJSON(t, themeMap("aurora"))
	cases := map[string]zipEntry{
		"absolute": {name: "/etc/evil.png", data: pngBytes()},
		"drive":    {name: "C:/evil.png", data: pngBytes()},
		"symlink":  {name: "link.png", data: []byte("/etc/passwd"), mode: os.ModeSymlink | 0o777},
	}
	for label, bad := range cases {
		pkg := makeZip(t, t.TempDir(), label+".xtheme", []zipEntry{
			{name: ThemeFileName, data: m},
			bad,
		})
		if _, err := Install(pkg, dataDir, "1.4.19"); !errors.Is(err, ErrUnsafePath) {
			t.Fatalf("%s 条目应被拒: %v", label, err)
		}
		assertNotInstalled(t, dataDir, "aurora")
	}
}

func TestInstallRejectsOversizeAsset(t *testing.T) {
	dataDir := t.TempDir()
	big := make([]byte, MaxAssetBytes+1)
	copy(big, pngBytes())
	pkg := makePkg(t, t.TempDir(), "big.xtheme", nil, map[string][]byte{"bg.png": big})
	_, err := Install(pkg, dataDir, "1.4.19")
	if !errors.Is(err, ErrInvalidPackage) || !strings.Contains(err.Error(), "上限") {
		t.Fatalf("超大资产应被拒: %v", err)
	}
	assertNotInstalled(t, dataDir, "aurora")
}

func TestInstallRejectsMinAppVersionTooHigh(t *testing.T) {
	dataDir := t.TempDir()
	pkg := makePkg(t, t.TempDir(), "future.xtheme",
		map[string]any{"minAppVersion": "99.0.0"}, map[string][]byte{"bg.png": pngBytes()})
	_, err := Install(pkg, dataDir, "v1.4.19")
	if !errors.Is(err, ErrVersionTooLow) {
		t.Fatalf("高 minAppVersion 应被拒: %v", err)
	}
	for _, want := range []string{"99.0.0", "v1.4.19", "要求"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("错误缺少可读原因 %q: %v", want, err)
		}
	}
	assertNotInstalled(t, dataDir, "aurora")
}

func TestInstallDuplicateRejectedThenForce(t *testing.T) {
	dataDir := t.TempDir()
	dir := t.TempDir()
	pkg1 := makePkg(t, dir, "v1.xtheme", nil, map[string][]byte{"bg.png": pngBytes()})
	if _, err := Install(pkg1, dataDir, "1.4.19"); err != nil {
		t.Fatalf("首次安装: %v", err)
	}
	if _, err := Install(pkg1, dataDir, "1.4.19"); !errors.Is(err, ErrAlreadyInstalled) {
		t.Fatalf("重复安装应被拒: %v", err)
	}
	pkg2 := makePkg(t, dir, "v2.xtheme", map[string]any{"version": "1.0.1"}, map[string][]byte{"bg.png": pngBytes()})
	if _, err := InstallWith(pkg2, dataDir, "1.4.19", InstallOptions{Force: true}); err != nil {
		t.Fatalf("force 覆盖应成功: %v", err)
	}
	meta, err := readInstalledMeta(filepath.Join(dataDir, "themes", "aurora"))
	if err != nil || meta.Version != "1.0.1" {
		t.Fatalf("force 后版本未更新: %+v err=%v", meta, err)
	}
	assertNoLeftovers(t, dataDir)
}

func TestInstallIgnoresExecutablesAndWarns(t *testing.T) {
	dataDir := t.TempDir()
	m := mustJSON(t, themeMap("aurora"))
	pkg := makeZip(t, t.TempDir(), "exec.xtheme", []zipEntry{
		{name: ThemeFileName, data: m},
		{name: AssetsDirName + "/bg.png", data: pngBytes()},
		{name: "payload.ps1", data: []byte("Remove-Item -Recurse C:\\")},
		{name: "installer.exe", data: []byte("MZ fake")},
		{name: "assets/evil.js", data: []byte("alert(1)")},
	})
	th, err := Install(pkg, dataDir, "1.4.19")
	if err != nil {
		t.Fatalf("可执行文件应被忽略而非致命: %v", err)
	}
	joined := strings.Join(th.Warnings, "\n")
	for _, name := range []string{"payload.ps1", "installer.exe", "evil.js"} {
		if !strings.Contains(joined, name) {
			t.Fatalf("应告警被忽略的可执行文件 %s，warnings=%v", name, th.Warnings)
		}
	}
	dir := filepath.Join(dataDir, "themes", "aurora")
	for _, rel := range []string{"payload.ps1", "installer.exe", "assets/evil.js"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel))); err == nil {
			t.Fatalf("可执行文件不得落盘: %s", rel)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, AssetsDirName, "bg.png")); err != nil {
		t.Fatalf("合法资产应落盘: %v", err)
	}
}

func TestInstallAssetDeclarationMismatch(t *testing.T) {
	dataDir := t.TempDir()
	dir := t.TempDir()
	// assets 声明 bg.png 但包内缺文件
	m := themeMap("aurora")
	pkg := makeZip(t, dir, "missing.xtheme", []zipEntry{{name: ThemeFileName, data: mustJSON(t, m)}})
	if _, err := Install(pkg, dataDir, "1.4.19"); !errors.Is(err, ErrInvalidPackage) || !strings.Contains(err.Error(), "缺失") {
		t.Fatalf("声明资产缺失应被拒: %v", err)
	}
	// 包内多出未声明资产
	pkg2 := makeZip(t, dir, "extra.xtheme", []zipEntry{
		{name: ThemeFileName, data: mustJSON(t, m)},
		{name: AssetsDirName + "/bg.png", data: pngBytes()},
		{name: AssetsDirName + "/extra.png", data: pngBytes()},
	})
	if _, err := Install(pkg2, dataDir, "1.4.19"); !errors.Is(err, ErrInvalidPackage) {
		t.Fatalf("未声明资产应被拒: %v", err)
	}
	assertNotInstalled(t, dataDir, "aurora")
}

func TestInstallRejectsDuplicateThemeJSON(t *testing.T) {
	dataDir := t.TempDir()
	m := mustJSON(t, themeMap("aurora"))
	pkg := makeZip(t, t.TempDir(), "dup.xtheme", []zipEntry{
		{name: ThemeFileName, data: m},
		{name: "./" + ThemeFileName, data: m},
	})
	if _, err := Install(pkg, dataDir, "1.4.19"); !errors.Is(err, ErrInvalidPackage) {
		t.Fatalf("重复 theme.json 应被拒: %v", err)
	}
	assertNotInstalled(t, dataDir, "aurora")
}

func TestInstallRejectsNonZip(t *testing.T) {
	dataDir := t.TempDir()
	p := filepath.Join(t.TempDir(), "fake.xtheme")
	if err := os.WriteFile(p, []byte("not a zip"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := Install(p, dataDir, "1.4.19"); err == nil {
		t.Fatalf("非 zip 应被拒")
	}
	assertNoLeftovers(t, dataDir)
}

func TestRemove(t *testing.T) {
	dataDir := t.TempDir()
	pkg := makePkg(t, t.TempDir(), "aurora.xtheme", nil, map[string][]byte{"bg.png": pngBytes()})
	if _, err := Install(pkg, dataDir, "1.4.19"); err != nil {
		t.Fatalf("安装: %v", err)
	}
	// active.txt 指向该包 → Remove 应一并清激活标记
	active := filepath.Join(dataDir, "themes", "active.txt")
	if err := os.WriteFile(active, []byte("aurora\n"), 0o644); err != nil {
		t.Fatalf("write active: %v", err)
	}
	if err := Remove(dataDir, "aurora"); err != nil {
		t.Fatalf("卸载: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "themes", "aurora")); !os.IsNotExist(err) {
		t.Fatalf("卸载后目录应消失: %v", err)
	}
	if _, err := os.Stat(active); !os.IsNotExist(err) {
		t.Fatalf("激活标记应被清除: %v", err)
	}
	items, _ := List(dataDir)
	if len(items) != 0 {
		t.Fatalf("List 应为空: %+v", items)
	}
}

func TestRemoveRejectsTraversalAndForeignDirs(t *testing.T) {
	dataDir := t.TempDir()
	themes := filepath.Join(dataDir, "themes")
	if err := os.MkdirAll(themes, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	keep := filepath.Join(dataDir, "keep.txt")
	if err := os.WriteFile(keep, []byte("keep"), 0o644); err != nil {
		t.Fatalf("write keep: %v", err)
	}
	for _, id := range []string{"../../keep", "..", "A", "a/b", ""} {
		if err := Remove(dataDir, id); err == nil {
			t.Fatalf("非法 id %q 应被拒", id)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("非法 id 不得影响包外文件: %v", err)
	}
	// 目录存在但不是皮肤包（无 theme.json）→ 拒绝删除
	foreign := filepath.Join(themes, "legacy")
	if err := os.MkdirAll(foreign, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := Remove(dataDir, "legacy"); !errors.Is(err, ErrInvalidPackage) {
		t.Fatalf("非皮肤包目录应拒绝删除: %v", err)
	}
	if _, err := os.Stat(foreign); err != nil {
		t.Fatalf("非皮肤包目录不得被删: %v", err)
	}
	// 未安装
	if err := Remove(dataDir, "ghost"); err == nil {
		t.Fatalf("未安装 id 应报错")
	}
}

func TestListReportsBrokenPackage(t *testing.T) {
	dataDir := t.TempDir()
	broken := filepath.Join(dataDir, "themes", "broken")
	if err := os.MkdirAll(broken, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(broken, ThemeFileName), []byte("{"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	items, err := List(dataDir)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 1 || items[0].Theme != nil || items[0].Err == nil {
		t.Fatalf("损坏包应带 Err 返回: %+v", items)
	}
	// 不存在的 dataDir 视为空集
	if items, err := List(filepath.Join(dataDir, "nope")); err != nil || len(items) != 0 {
		t.Fatalf("空目录应返回空集: %v %v", items, err)
	}
}

func TestRenderCSSNil(t *testing.T) {
	if RenderCSS(nil) != nil {
		t.Fatalf("nil 主题应返回 nil CSS")
	}
}
