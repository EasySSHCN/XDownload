package main

// cli_localfile_test.go —— R-20261207-008 ① 回归线。
//
// 修复前 normalizeAddURI 用 url.URL{Path:"C:/x"} 拼出两斜杠 file://C:/x：
// 服务端 url.Parse 回读时盘符进 host、路径丢盘符，HLS 引擎读成盘根相对路径
// 必败（终审 R-006 在 cmd/xd-tools 上的同款变异验证结论）。本文件：
//  1. 纯函数断言三斜杠 RFC 8089 形态；
//  2. probeFilename filename* 按 RFC 5987 只做百分号解码（PathUnescape）；
//  3. 真实链路集成：本地 m3u8 → normalizeAddURI → 真实 rpc.Server + 真实
//     HLS 引擎 → 任务终态 done + 成品落盘内容正确（终审同款验证脚本思路）。

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xdownload/xdownload/internal/core/scheduler"
	"github.com/xdownload/xdownload/internal/rpc"
	"github.com/xdownload/xdownload/internal/rpc/client"
	"github.com/xdownload/xdownload/internal/uriutil"
)

// TestNormalizeAddURILocalFile 本地存在的 .m3u8/.torrent 必须产出三斜杠
// file:/// 形态（host 为空、path 带前导 /、盘符保留在 path 内）。
func TestNormalizeAddURILocalFile(t *testing.T) {
	dir := t.TempDir()
	pl := filepath.Join(dir, "pl.m3u8")
	if err := os.WriteFile(pl, []byte("#EXTM3U\n#EXT-X-ENDLIST\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := uriutil.NormalizeAddURI(pl)
	if !strings.HasPrefix(got, "file:///") {
		t.Fatalf("本地 m3u8 必须产出 file:/// 三斜杠形态，得到 %q", got)
	}
	u := strings.TrimPrefix(got, "file://")
	if strings.Contains(u, ":") && !strings.HasPrefix(u, "/") {
		t.Fatalf("盘符变成 host（两斜杠缺陷复现）: %q", got)
	}
	// 含空格路径经 percent-escape 后仍能还原原路径
	spaced := filepath.Join(t.TempDir(), "my dir", "v 中文.m3u8")
	if err := os.MkdirAll(filepath.Dir(spaced), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(spaced, []byte("#EXTM3U\n#EXT-X-ENDLIST\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got2 := uriutil.NormalizeAddURI(spaced)
	if !strings.HasPrefix(got2, "file:///") {
		t.Fatalf("含空格/中文路径必须仍为三斜杠形态，得到 %q", got2)
	}
}

// TestNormalizeAddURIPassthrough URL/磁力/不存在的文件原样返回（既有契约）。
func TestNormalizeAddURIPassthrough(t *testing.T) {
	for _, raw := range []string{
		"https://x.example/a.m3u8",
		"http://x.example/a.torrent",
		"magnet:?xt=urn:btih:deadbeef",
		filepath.Join(t.TempDir(), "missing.m3u8"), // 不存在 → 原样交给服务端报错
		"", "plain.txt",
	} {
		if got := uriutil.NormalizeAddURI(raw); got != raw {
			t.Fatalf("uriutil.NormalizeAddURI(%q) = %q，应原样返回", raw, got)
		}
	}
}

// TestProbeFilenameRFC5987 filename* 按 RFC 5987 只做百分号解码：字面 '+'
// 是文件名的一部分（QueryUnescape 会误转成空格）——修复点 :607 的回归线。
func TestProbeFilenameRFC5987(t *testing.T) {
	if got := probeFilename("http://x/y", `attachment; filename*=UTF-8''report+2026.pdf`); got != "report+2026.pdf" {
		t.Fatalf("filename* 字面 + 应保留，得到 %q", got)
	}
	if got := probeFilename("http://x/y", `attachment; filename*=UTF-8''%E4%B8%AD%E6%96%87%20v2.zip`); got != "中文 v2.zip" {
		t.Fatalf("filename* 百分号解码不符，得到 %q", got)
	}
}

// TestRPCAddLocalPlaylistIntegration 真实链路：CLI file URI 规范化 → JSON-RPC
// → 服务端 HLS 引擎 → 分片读取落盘 → 终态 done + 成品内容正确。
// 不依赖运行中的桌面实例（不起单实例互斥体、不碰用户数据目录）。
func TestRPCAddLocalPlaylistIntegration(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "media dir") // 非盘根 + 含空格：同时验证转义与盘符
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	seg0, seg1 := []byte("SEG-ZERO-0123456789"), []byte("SEG-ONE-abcdefghij")
	if err := os.WriteFile(filepath.Join(sub, "seg0.ts"), seg0, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "seg1.ts"), seg1, 0o644); err != nil {
		t.Fatal(err)
	}
	pl := "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:0\n#EXTINF:2,\nseg0.ts\n#EXTINF:2,\nseg1.ts\n#EXT-X-ENDLIST\n"
	local := filepath.Join(sub, "pl.m3u8")
	if err := os.WriteFile(local, []byte(pl), 0o644); err != nil {
		t.Fatal(err)
	}
	dlDir := filepath.Join(root, "downloads")
	if err := os.MkdirAll(dlDir, 0o755); err != nil {
		t.Fatal(err)
	}

	sched, err := scheduler.New(root, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer sched.Shutdown()
	srv := rpc.New(sched, "itoken")
	ts := httptest.NewServer(http.HandlerFunc(srv.HandleHTTP))
	defer ts.Close()

	c := client.New(ts.URL+"/jsonrpc", "itoken")
	uri := uriutil.NormalizeAddURI(local) // CLI add 的规范化点（本批修复处）
	if !strings.HasPrefix(uri, "file:///") {
		t.Fatalf("规范化结果应为三斜杠 file URI: %q", uri)
	}
	gid, err := c.AddUri([]string{uri}, dlDir, "")
	if err != nil {
		t.Fatalf("真实 rpc.Server 创建本地 m3u8 任务失败: %v", err)
	}

	// 轮询至终态（本地分片读取毫秒级；30s 为 CI 富余）
	deadline := time.Now().Add(30 * time.Second)
	for {
		st, err := c.TellStatus(gid)
		if err != nil {
			t.Fatalf("tellStatus: %v", err)
		}
		switch taskStr(st, "status") {
		case "done":
			fullPath := ""
			if files, ok := st["files"].([]any); ok && len(files) > 0 {
				if f, ok := files[0].(map[string]any); ok {
					fullPath = taskStr(f, "fullPath")
				}
			}
			if fullPath == "" {
				t.Fatalf("终态 done 但无成品路径: %v", st)
			}
			got, err := os.ReadFile(fullPath)
			if err != nil {
				t.Fatalf("成品未生成: %v", err)
			}
			want := append(append([]byte{}, seg0...), seg1...)
			if string(got) != string(want) {
				t.Fatalf("成品内容不符: got %q want %q", got, want)
			}
			return
		case "error":
			t.Fatalf("任务终态 error（两斜杠缺陷会在此复现「找不到路径」）: %s", taskStr(st, "errorMessage"))
		}
		if time.Now().After(deadline) {
			t.Fatalf("任务 30s 未到终态（status=%s）", taskStr(st, "status"))
		}
		time.Sleep(200 * time.Millisecond)
	}
}
