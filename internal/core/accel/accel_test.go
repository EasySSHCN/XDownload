package accel_test

// R-20261205-008（GD-04）验收①②：
//   ① 域判定矩阵（命中/不命中/大小写/带路径带 query/scheme 门禁/精确 host）
//   ② URI 构造（prefix 与 host-replace 两形态、{host} 占位、config 覆盖规则）

import (
	"testing"

	"github.com/xdownload/xdownload/internal/config"
	"github.com/xdownload/xdownload/internal/core/accel"
)

// ---- 验收①：域判定矩阵 -------------------------------------------------

func TestIsAcceleratableMatrix(t *testing.T) {
	cases := []struct {
		url  string
		kind string
		ok   bool
	}{
		// 命中 github 族
		{"https://github.com/owner/repo/releases/download/v1/x.bin", accel.KindGitHub, true},
		{"https://raw.githubusercontent.com/owner/repo/main/a.txt", accel.KindGitHub, true},
		{"https://objects.githubusercontent.com/prod/blobs/x", accel.KindGitHub, true},
		{"https://codeload.github.com/owner/repo/tar.gz/v1", accel.KindGitHub, true},
		// 命中 hf 族
		{"https://huggingface.co/repo/resolve/main/model.safetensors", accel.KindHF, true},
		{"https://cdn-lfs.huggingface.co/blob/x", accel.KindHF, true},
		// 大小写不敏感（host 与 scheme）
		{"HTTPS://GITHUB.COM/owner/repo", accel.KindGitHub, true},
		{"https://RAW.GITHUBUSERCONTENT.COM/a/b", accel.KindGitHub, true},
		{"HttpS://HuggingFace.Co/m/x", accel.KindHF, true},
		// 带路径 + query + fragment
		{"https://github.com/o/r/releases/download/1/f.bin?token=abc&x=1", accel.KindGitHub, true},
		{"https://huggingface.co/r/resolve/main/m.safetensors?download=true#frag", accel.KindHF, true},
		// 带端口（hostname 剥离端口后命中）
		{"https://github.com:443/o/r", accel.KindGitHub, true},
		// 不命中：其它域
		{"https://example.com/f.bin", "", false},
		{"https://hf.co/m/x", "", false},
		{"https://gitlab.com/o/r", "", false},
		// 不命中：子域不继承（精确 host 匹配，防 lookalike）
		{"https://gist.github.com/o/x", "", false},
		{"https://evil.com/https://github.com/o/r", "", false},
		{"https://huggingface.co.evil.com/x", "", false},
		{"https://github.com.example.com/x", "", false},
		// 不命中：非 http/https scheme
		{"ftp://github.com/o/r", "", false},
		{"magnet:?xt=urn:btih:abc", "", false},
		{"file:///C:/x", "", false},
		// 不命中：畸形与空
		{"", "", false},
		{"   ", "", false},
		{"://bad", "", false},
	}
	for _, c := range cases {
		kind, ok := accel.IsAcceleratable(c.url)
		if ok != c.ok || kind != c.kind {
			t.Errorf("IsAcceleratable(%q) = (%q,%v), want (%q,%v)", c.url, kind, ok, c.kind, c.ok)
		}
	}
}

// ---- 验收②：URI 构造两形态 ---------------------------------------------

func TestMirrorBuildPrefixForm(t *testing.T) {
	m := accel.Mirror{Name: "gh-proxy.com", Template: "https://gh-proxy.com/{url}"}
	cases := []struct{ in, want string }{
		{"https://github.com/o/r/releases/download/v1/f.zip",
			"https://gh-proxy.com/https://github.com/o/r/releases/download/v1/f.zip"},
		{"http://raw.githubusercontent.com/o/r/main/a.txt",
			"https://gh-proxy.com/http://raw.githubusercontent.com/o/r/main/a.txt"},
	}
	for _, c := range cases {
		got, err := m.Build(c.in)
		if err != nil || got != c.want {
			t.Errorf("Build(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	// {host} 占位在 prefix 形态中一并替换
	mh := accel.Mirror{Name: "x", Template: "https://m.example/{host}/{url}"}
	got, err := mh.Build("https://github.com/o/r/raw.txt")
	if err != nil {
		t.Fatalf("{host} build err: %v", err)
	}
	if want := "https://m.example/github.com/https://github.com/o/r/raw.txt"; got != want {
		t.Errorf("{host}+{url} build = %q, want %q", got, want)
	}
	// prefix 形态剥离 userinfo，不向镜像外泄凭据
	got, err = m.Build("https://user:secret@github.com/o/r/f.bin")
	if err != nil {
		t.Fatalf("userinfo build err: %v", err)
	}
	if got != "https://gh-proxy.com/https://github.com/o/r/f.bin" {
		t.Errorf("userinfo must be stripped from {url}, got %q", got)
	}
}

func TestMirrorBuildHostReplaceForm(t *testing.T) {
	// 内置 HF 镜像：基址整体替换原域名，保留 path+query
	m := accel.Mirror{Name: "hf-mirror.com", Template: "https://hf-mirror.com"}
	got, err := m.Build("https://huggingface.co/r/resolve/main/m.safetensors?download=true")
	if err != nil {
		t.Fatalf("host-replace build err: %v", err)
	}
	if want := "https://hf-mirror.com/r/resolve/main/m.safetensors?download=true"; got != want {
		t.Errorf("host-replace = %q, want %q", got, want)
	}
	// 基址带自身路径前缀
	mp := accel.Mirror{Name: "m", Template: "https://mirror.example.com/gh"}
	got, err = mp.Build("https://github.com/o/r/f.bin")
	if err != nil || got != "https://mirror.example.com/gh/o/r/f.bin" {
		t.Errorf("prefix-base host-replace = %q, %v", got, err)
	}
	// {host} 占位（子域镜像形态）：替换后作为新基址
	ms := accel.Mirror{Name: "m", Template: "https://{host}.mirror.example.cn"}
	got, err = ms.Build("https://huggingface.co/a/b?c=1")
	if err != nil || got != "https://huggingface.co.mirror.example.cn/a/b?c=1" {
		t.Errorf("{host} host-replace = %q, %v", got, err)
	}
	// 基址缺 scheme 自动补 https://
	ms2 := accel.Mirror{Name: "m", Template: "bare.example.com"}
	got, err = ms2.Build("https://huggingface.co/x")
	if err != nil || got != "https://bare.example.com/x" {
		t.Errorf("scheme-less base = %q, %v", got, err)
	}
	// 非 http/https 原始 URL 一律拒绝
	if _, err := m.Build("ftp://huggingface.co/x"); err == nil {
		t.Error("ftp origin must be rejected")
	}
}

// ---- 验收②：config 覆盖规则（含 {url}→prefix，否则→host-replace） -------

func TestMirrorFromEntryAdaptRules(t *testing.T) {
	cases := []struct {
		entry string
		name  string
		tpl   string
		ok    bool
	}{
		// 含 {url} → prefix 形态（原样保留占位）
		{"https://m.example/{url}", "m.example", "https://m.example/{url}", true},
		{"m.example/{url}", "m.example", "https://m.example/{url}", true}, // 缺 scheme 补齐
		// 裸域名 → host-replace 形态
		{"mirror.example.com", "mirror.example.com", "https://mirror.example.com", true},
		{"  https://m2.example/base/  ", "m2.example", "https://m2.example/base/", true},
		// 非法条目
		{"", "", "", false},
		{"   ", "", "", false},
		{"https:///{url}", "", "", false},
	}
	for _, c := range cases {
		m, ok := accel.MirrorFromEntry(c.entry)
		if ok != c.ok {
			t.Errorf("MirrorFromEntry(%q) ok=%v, want %v", c.entry, ok, c.ok)
			continue
		}
		if ok && (m.Name != c.name || m.Template != c.tpl) {
			t.Errorf("MirrorFromEntry(%q) = {%s,%s}, want {%s,%s}", c.entry, m.Name, m.Template, c.name, c.tpl)
		}
	}
}

func TestMirrorsForOverrideAndDedup(t *testing.T) {
	// custom 为空 → 内置默认
	def := accel.MirrorsFor(accel.KindGitHub, nil)
	if len(def) != 4 {
		t.Fatalf("builtin github mirrors = %d, want 4", len(def))
	}
	if def[0].Name != "gh-proxy.com" {
		t.Fatalf("builtin order changed: %v", def)
	}
	hf := accel.MirrorsFor(accel.KindHF, nil)
	if len(hf) != 1 || hf[0].Name != "hf-mirror.com" {
		t.Fatalf("builtin hf mirrors wrong: %v", hf)
	}
	if accel.DefaultMirrors("nope") != nil {
		t.Fatal("unknown kind must yield nil defaults")
	}

	// custom 非空 → 整体覆盖内置；重复模板去重；非法条目剔除；剔除后回落默认
	custom := []string{
		"https://a.example/{url}",
		"https://a.example/{url}", // 重复（去重）
		"b.example",               // 裸域名 → host-replace
		"",                        // 空（剔除）
	}
	got := accel.MirrorsFor(accel.KindGitHub, custom)
	if len(got) != 2 {
		t.Fatalf("override dedup wrong: %+v", got)
	}
	if got[0].Template != "https://a.example/{url}" || got[1].Template != "https://b.example" {
		t.Fatalf("override order/normalize wrong: %+v", got)
	}
	if len(accel.MirrorsFor(accel.KindGitHub, []string{"", "   "})) != 4 {
		t.Fatal("all-invalid custom must fall back to builtin defaults")
	}

	// 覆盖后 Build 同构可用（config 覆盖与内置同构表达）
	m := accel.MirrorsFor(accel.KindGitHub, []string{"c.example"})[0]
	u, err := m.Build("https://github.com/o/r/f.bin")
	if err != nil || u != "https://c.example/o/r/f.bin" {
		t.Fatalf("override build = %q, %v", u, err)
	}
}

// ---- 探测超时归一化（经公开快照间接验证默认值） ---------------------------

func TestSnapshotDefaultsMatchConfigDefaults(t *testing.T) {
	cfg := accel.Snapshot()
	if !cfg.Enabled || cfg.ProbeTimeoutMs != 1500 {
		t.Fatalf("未接线时快照应与 config.Defaults 同源（enabled+1500ms），got %+v", cfg)
	}
	// Apply 覆盖与恢复
	accel.Apply(config.AccelCfg{Enabled: false})
	if accel.Snapshot().Enabled {
		t.Fatal("Apply(false) must take effect")
	}
	accel.Apply(config.AccelCfg{Enabled: true, ProbeTimeoutMs: 1500})
}
