package main

// integration_test.go —— 真实链路集成测试（R-20261207 终审新增）。
//
// 与 cli_test.go 的 JSON-RPC mock 用例互补：这里起真实 rpc.Server（HandleHTTP）
// + 真实 scheduler + 真实 HLS 引擎，走真实 client 调用，覆盖
// `xd-tools add <本地.m3u8>` 的全链路——CLI file URI 规范化 → JSON-RPC 线格式
// → 服务端 prepareAdd/AddURI 路由到 HLS → 分片读取落盘 → wait 返回成品路径。
// 不依赖运行中的桌面实例（不起单实例互斥体、不碰用户数据目录）。

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/xdownload/xdownload/internal/core/scheduler"
	"github.com/xdownload/xdownload/internal/rpc"
)

// TestRPCAddLocalPlaylistIntegration 回归线：修复前 normalizeAddURI 产出两斜杠
// `file://C:/x`，服务端 url.Parse 回读时盘符变成 host、路径丢失盘符，HLS 引擎
// 读成盘根相对路径而失败（"The system cannot find the path specified"）。
func TestRPCAddLocalPlaylistIntegration(t *testing.T) {
	ensureFlags(t)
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

	setFlag(t, "rpc-endpoint", ts.URL+"/jsonrpc")
	setFlag(t, "rpc-token", "itoken")
	setFlag(t, "dir", dlDir)

	c, err := connectRPC()
	if err != nil {
		t.Fatalf("连接真实 rpc.Server 失败: %v", err)
	}
	fields, err := rpcAdd(formatJSON, c, []string{local})
	m, code := runSub(t, fields, err)
	out := requireCompleted(t, m, code)
	gid, _ := out["gid"].(string)
	if gid == "" {
		t.Fatalf("add 未返回 gid: %v", out)
	}

	wf, err := rpcWait(formatJSON, c, []string{gid})
	wm, wcode := runSub(t, wf, err)
	wout := requireCompleted(t, wm, wcode)
	path, _ := wout["path"].(string)
	if path == "" || !bytes.HasPrefix([]byte(path), []byte(dlDir)) {
		t.Fatalf("wait 返回的成品路径不在指定下载目录内: %q (dir %q)", path, dlDir)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("成品未生成: %v", err)
	}
	if want := append(append([]byte{}, seg0...), seg1...); !bytes.Equal(got, want) {
		t.Fatalf("成品内容不符: got %q want %q", got, want)
	}
}
