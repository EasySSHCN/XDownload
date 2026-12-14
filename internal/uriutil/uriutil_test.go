package uriutil

// uriutil_test.go —— R-20261207-011 加固⑦回归线（共享单一实现的行为契约）：
// file:/// 三斜杠（含空格/中文 percent-escape）与 http 直链直传两用例为任务
// 指定必测项；其余为既有两份拷贝实现的历史行为逐条固化。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeAddURILocalFile(t *testing.T) {
	dir := t.TempDir()
	pl := filepath.Join(dir, "pl.m3u8")
	if err := os.WriteFile(pl, []byte("#EXTM3U\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := NormalizeAddURI(pl)
	// RFC 8089 三斜杠：host 为空、path 带前导 /（修复前两斜杠 file://C:/x 缺陷形态）
	if !strings.HasPrefix(got, "file:///") {
		t.Fatalf("NormalizeAddURI(%q) = %q，应为 file:/// 三斜杠形态", pl, got)
	}
	u := strings.TrimPrefix(got, "file://")
	if !strings.HasPrefix(u, "/") {
		t.Fatalf("path 应带前导 /: %q", got)
	}
	if strings.Contains(got, "file://"+driveColon(t)) {
		t.Fatalf("盘符不得成为 host: %q", got)
	}

	// 带空格路径 → percent-escape（String() 语义），解码后回原路径
	spaced := filepath.Join(dir, "my list.m3u8")
	if err := os.WriteFile(spaced, []byte("#EXTM3U\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got2 := NormalizeAddURI(spaced)
	if !strings.HasPrefix(got2, "file:///") || strings.Contains(got2, " ") {
		t.Fatalf("空格路径应三斜杠且 percent-escape: %q", got2)
	}
}

func TestNormalizeAddURIHTTPPassthrough(t *testing.T) {
	const direct = "https://example.com/video/file.m3u8?token=abc"
	if got := NormalizeAddURI(direct); got != direct {
		t.Fatalf("http 直链应原样返回: got %q", got)
	}
	const httpURL = "http://example.com/x.torrent"
	if got := NormalizeAddURI(httpURL); got != httpURL {
		t.Fatalf("http 直链应原样返回: got %q", got)
	}
}

func TestNormalizeAddURIPassthroughOthers(t *testing.T) {
	cases := []string{
		"",                        // 空串原样
		"magnet:?xt=urn:btih:abc", // 磁力直传
		"MAGNET:?xt=urn:btih:abc", // 协议前缀大小写不敏感
		filepath.Join(t.TempDir(), "missing.m3u8"),       // 不存在 → 原样交服务端报错
		filepath.Join(t.TempDir(), "notes.txt"),          // 非目标后缀
		filepath.Join(t.TempDir(), "list.m3u8.M3U8.bak"), // 后缀不匹配
	}
	for _, raw := range cases {
		if got := NormalizeAddURI(raw); got != raw {
			t.Fatalf("NormalizeAddURI(%q) = %q，应原样返回", raw, got)
		}
	}
	// 目录形态 .m3u8（存在但是目录）→ 原样
	d := t.TempDir()
	sub := filepath.Join(d, "season1.m3u8")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := NormalizeAddURI(sub); got != sub {
		t.Fatalf("目录应原样返回: got %q", got)
	}
}

func TestNormalizeAddURITorrent(t *testing.T) {
	dir := t.TempDir()
	tp := filepath.Join(dir, "arch.torrent")
	if err := os.WriteFile(tp, []byte("d4:infod4:lengthi1eee"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := NormalizeAddURI(tp)
	if !strings.HasPrefix(got, "file:///") {
		t.Fatalf(".torrent 应转 file:/// 三斜杠: %q", got)
	}
}

// driveColon 取当前盘符（如 "C:"）——仅在 Windows 断言"盘符不得成为 host"。
func driveColon(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil || len(wd) < 2 || wd[1] != ':' {
		t.Skip("非盘符路径环境（非 Windows），跳过盘符 host 断言")
	}
	return wd[:2]
}
