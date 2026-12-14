// cli 单测（R-20261207-006 验收 ⑤）：httptest mock JSON-RPC 服务端跑
// 实例控制子命令实现，经 emitResult 全链路断言机器输出 JSON 形状
// （成功 / 失败 / 列表三形状 + 批量 affected + probe）。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/xdownload/xdownload/internal/core/hls"
	"github.com/xdownload/xdownload/internal/rpc/client"
	"github.com/xdownload/xdownload/internal/uriutil"
)

// registerFlagsOnce 测试二进制不执行 main()，全局 flag 需显式注册。
var registerFlagsOnce sync.Once

func ensureFlags(t *testing.T) {
	t.Helper()
	registerFlagsOnce.Do(registerGlobalFlags)
}

// setFlag 设置全局 flag 并在测试结束还原默认值。
func setFlag(t *testing.T, name, val string) {
	t.Helper()
	ensureFlags(t)
	f := flag.Lookup(name)
	if f == nil {
		t.Fatalf("flag %s 未注册", name)
	}
	old := f.Value.String()
	if err := f.Value.Set(val); err != nil {
		t.Fatalf("set %s=%s: %v", name, val, err)
	}
	t.Cleanup(func() { _ = f.Value.Set(old) })
}

// rpcMock 可编程 JSON-RPC mock：按方法名返回 result，支持动态 handler。
type rpcMock struct {
	mu       sync.Mutex
	handlers map[string]func(params []json.RawMessage) (string, error)
}

func (m *rpcMock) handle(method string, h func(params []json.RawMessage) (string, error)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.handlers[method] = h
}

// newRPCMock 起 mock JSON-RPC 服务并返回直连客户端。
func newRPCMock(t *testing.T, routes map[string]string) (*client.Client, *rpcMock) {
	t.Helper()
	m := &rpcMock{handlers: map[string]func(params []json.RawMessage) (string, error){}}
	for method, result := range routes {
		res := result // 捕获
		m.handle(method, func([]json.RawMessage) (string, error) { return res, nil })
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     string            `json:"id"`
			Method string            `json:"method"`
			Params []json.RawMessage `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		m.mu.Lock()
		h, ok := m.handlers[req.Method]
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if !ok {
			_, _ = fmt.Fprintf(w, `{"id":%q,"error":{"code":-1,"message":"method not found: %s"}}`, req.ID, req.Method)
			return
		}
		result, err := h(req.Params)
		if err != nil {
			_, _ = fmt.Fprintf(w, `{"id":%q,"error":{"code":-1,"message":%s}}`, req.ID, mustJSONStr(err.Error()))
			return
		}
		_, _ = fmt.Fprintf(w, `{"id":%q,"result":%s}`, req.ID, result)
	}))
	t.Cleanup(srv.Close)
	return client.New(srv.URL+"/jsonrpc", "tok"), m
}

// mustJSONStr 字符串 → JSON 字符串字面量。
func mustJSONStr(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// runSub 全链路跑子命令函数：fields → emitResult(json) → 解析 stdout。
func runSub(t *testing.T, fields map[string]any, err error) (map[string]any, int) {
	t.Helper()
	var so, se bytes.Buffer
	code := emitResult(&so, &se, fields, err, formatJSON)
	if se.String() != "" {
		t.Fatalf("json 模式 stderr 应为空, 得 %q", se.String())
	}
	var m map[string]any
	if e := json.Unmarshal(so.Bytes(), &m); e != nil {
		t.Fatalf("stdout 非合法 JSON: %v\nraw=%q", e, so.String())
	}
	return m, code
}

// requireCompleted 断言成功形状 + 提取业务字段。
func requireCompleted(t *testing.T, m map[string]any, code int) map[string]any {
	t.Helper()
	if code != 0 {
		t.Fatalf("exit = %d, 期望 0 (m=%v)", code, m)
	}
	if m["status"] != "completed" {
		t.Fatalf("status = %v, 期望 completed (m=%v)", m["status"], m)
	}
	delete(m, "status")
	return m
}

// requireFailed 断言失败形状。
func requireFailed(t *testing.T, m map[string]any, code int, wantErr string) {
	t.Helper()
	if code != 1 {
		t.Fatalf("exit = %d, 期望 1", code)
	}
	if m["status"] != "failed" {
		t.Fatalf("status = %v, 期望 failed", m["status"])
	}
	if m["error"] != wantErr {
		t.Fatalf("error = %v, 期望 %q", m["error"], wantErr)
	}
}

const taskResultA = `{"gid":"a","status":"running","dir":"D:/dl",
  "totalLength":"1000","completedLength":"500","downloadSpeed":"128",
  "elapsed":"42","eta":"4","created":"1765058000",
  "errorMessage":"","statusText":"",
  "files":[{"path":"f.bin","fullPath":"D:/dl/f.bin","length":"1000","completedLength":"500","selected":"true"}]}`

// TestRPCTasksJSONShape 列表形状：tasks 数组 + summary（验收 ③ 列表契约）。
func TestRPCTasksJSONShape(t *testing.T) {
	ensureFlags(t)
	c, _ := newRPCMock(t, map[string]string{
		"aria2.tellActive":  `[` + taskResultA + `]`,
		"aria2.tellWaiting": `[{"gid":"b","status":"paused","dir":"","totalLength":"0","completedLength":"0","downloadSpeed":"0","files":[{"path":"g.bin","length":"0"}]}]`,
		"aria2.tellStopped": `[{"gid":"c","status":"done","dir":"","totalLength":"10","completedLength":"10","downloadSpeed":"0","files":[{"path":"h.bin","length":"10"}]}]`,
	})
	fields, err := rpcTasks(formatJSON, c)
	if err != nil {
		t.Fatalf("rpcTasks: %v", err)
	}
	m, code := runSub(t, fields, err)
	out := requireCompleted(t, m, code)
	tasks, ok := out["tasks"].([]any)
	if !ok || len(tasks) != 3 {
		t.Fatalf("tasks 形状不符: %v", out)
	}
	first := tasks[0].(map[string]any)
	for _, key := range []string{"gid", "status", "name", "progress", "speed", "totalLength", "completedLength", "downloadSpeed"} {
		if _, has := first[key]; !has {
			t.Fatalf("列表项缺字段 %s: %v", key, first)
		}
	}
	if first["gid"] != "a" || first["status"] != "running" || first["name"] != "f.bin" {
		t.Fatalf("tasks[0] 不符: %v", first)
	}
	if first["progress"] != "50.0%" {
		t.Fatalf("progress = %v, 期望 50.0%%", first["progress"])
	}
	sum := out["summary"].(map[string]any)
	if sum["total"] != float64(3) || sum["active"] != float64(1) || sum["waiting"] != float64(1) || sum["stopped"] != float64(1) {
		t.Fatalf("summary 不符: %v", sum)
	}
}

// TestRPCTaskJSONShape 单任务形状：task 对象 + files[{path,size}]（验收 ③④ 契约）。
func TestRPCTaskJSONShape(t *testing.T) {
	ensureFlags(t)
	c, _ := newRPCMock(t, map[string]string{"aria2.tellStatus": taskResultA})
	fields, err := rpcTask(formatJSON, c, []string{"a"})
	if err != nil {
		t.Fatalf("rpcTask: %v", err)
	}
	m, code := runSub(t, fields, err)
	out := requireCompleted(t, m, code)
	task, ok := out["task"].(map[string]any)
	if !ok {
		t.Fatalf("task 形状不符: %v", out)
	}
	for _, key := range []string{"gid", "status", "name", "fullPath", "dir", "totalLength", "completedLength", "downloadSpeed", "progress", "elapsed", "eta", "created", "errorMessage", "statusText", "files"} {
		if _, has := task[key]; !has {
			t.Fatalf("task 缺字段 %s: %v", key, task)
		}
	}
	if task["gid"] != "a" || task["status"] != "running" {
		t.Fatalf("task 标识不符: %v", task)
	}
	if task["totalLength"] != "1000" || task["completedLength"] != "500" {
		t.Fatalf("数值字段应保持字符串口径: %v", task)
	}
	files, ok := task["files"].([]any)
	if !ok || len(files) != 1 {
		t.Fatalf("files 形状不符: %v", task["files"])
	}
	f0 := files[0].(map[string]any)
	if f0["path"] != "f.bin" || f0["size"] != "1000" {
		t.Fatalf("files[0] = %v, 期望 {path:f.bin,size:1000}", f0)
	}
	if _, has := f0["fullPath"]; has {
		t.Fatal("files 元素应只含 path/size 两键")
	}
}

// TestRPCAddJSONShape add 形状：{"status":"completed","gid":"..."}（验收 ③ 契约）。
func TestRPCAddJSONShape(t *testing.T) {
	ensureFlags(t)
	c, _ := newRPCMock(t, map[string]string{"aria2.addUri": `"gid-42"`})
	fields, err := rpcAdd(formatJSON, c, []string{"http://x/f.iso"})
	if err != nil {
		t.Fatalf("rpcAdd: %v", err)
	}
	m, code := runSub(t, fields, err)
	out := requireCompleted(t, m, code)
	if out["gid"] != "gid-42" {
		t.Fatalf("gid = %v, 期望 gid-42", out["gid"])
	}
}

// TestRPCBatchAffected 批量 remove/pause/start → {"status":"completed","affected":N}。
func TestRPCBatchAffected(t *testing.T) {
	ensureFlags(t)
	removed := map[string]bool{}
	c, mock := newRPCMock(t, map[string]string{})
	mock.handle("aria2.remove", func(params []json.RawMessage) (string, error) {
		var gid string
		_ = json.Unmarshal(params[0], &gid)
		removed[gid] = true
		return `"ok"`, nil
	})
	fields, err := rpcRemove(formatJSON, c, []string{"g1", "g2", "g3"})
	if err != nil {
		t.Fatalf("rpcRemove: %v", err)
	}
	m, code := runSub(t, fields, err)
	out := requireCompleted(t, m, code)
	if out["affected"] != float64(3) {
		t.Fatalf("affected = %v, 期望 3", out["affected"])
	}
	if !removed["g1"] || !removed["g2"] || !removed["g3"] {
		t.Fatalf("逐 gid 调用缺失: %v", removed)
	}
	okRoute := func([]json.RawMessage) (string, error) { return `"ok"`, nil }
	mock.handle("aria2.pause", okRoute)
	mock.handle("aria2.unpause", okRoute)
	pf, perr := rpcSetPaused(formatJSON, c, []string{"g1", "g2"}, true)
	if perr != nil {
		t.Fatalf("rpcSetPaused(pause): %v", perr)
	}
	m, code = runSub(t, pf, perr)
	out = requireCompleted(t, m, code)
	if out["affected"] != float64(2) {
		t.Fatalf("pause affected = %v, 期望 2", out["affected"])
	}
	sf, serr := rpcSetPaused(formatJSON, c, []string{"g1"}, false)
	if serr != nil {
		t.Fatalf("rpcSetPaused(start): %v", serr)
	}
	m, code = runSub(t, sf, serr)
	out = requireCompleted(t, m, code)
	if out["affected"] != float64(1) {
		t.Fatalf("start affected = %v, 期望 1", out["affected"])
	}
}

// TestRPCTaskNotFoundFailShape 业务失败形状：gid 不存在 → {"status":"failed","error":...} exit 1。
func TestRPCTaskNotFoundFailShape(t *testing.T) {
	ensureFlags(t)
	c, _ := newRPCMock(t, map[string]string{}) // 无 tellStatus 路由 → method not found 业务错误
	fields, err := rpcTask(formatJSON, c, []string{"nope"})
	m, code := runSub(t, fields, err)
	requireFailed(t, m, code, "RPC 错误(code=-1): method not found: aria2.tellStatus")
}

// TestRPCWaitDone wait 终态 done → {"status":"completed","gid","path"} exit 0。
func TestRPCWaitDone(t *testing.T) {
	ensureFlags(t)
	c, _ := newRPCMock(t, map[string]string{
		"aria2.tellStatus": `{"gid":"a","status":"done","dir":"D:/dl","totalLength":"1000","completedLength":"1000","downloadSpeed":"0",
		  "files":[{"path":"f.bin","fullPath":"D:/dl/f.bin","length":"1000"}]}`,
	})
	fields, err := rpcWait(formatJSON, c, []string{"a"})
	if err != nil {
		t.Fatalf("rpcWait: %v", err)
	}
	m, code := runSub(t, fields, err)
	out := requireCompleted(t, m, code)
	if out["gid"] != "a" {
		t.Fatalf("gid = %v", out["gid"])
	}
	// Windows 路径来自 fullPath 的 FromSlash：D:\dl\f.bin 或 D:/dl/f.bin 皆接受
	if p, _ := out["path"].(string); !strings.Contains(p, "f.bin") {
		t.Fatalf("path = %v, 期望含 f.bin", out["path"])
	}
}

// TestRPCWaitError wait 终态 error → {"status":"failed","error":errorMessage} exit 1。
func TestRPCWaitError(t *testing.T) {
	ensureFlags(t)
	c, _ := newRPCMock(t, map[string]string{
		"aria2.tellStatus": `{"gid":"a","status":"error","errorMessage":"HTTP 403","dir":"","totalLength":"0","completedLength":"0","downloadSpeed":"0","files":[]}`,
	})
	fields, err := rpcWait(formatJSON, c, []string{"a"})
	m, code := runSub(t, fields, err)
	requireFailed(t, m, code, "HTTP 403")
}

// TestRPCProbeShape probe 形状（不依赖运行实例，httptest 静态端点）。
func TestRPCProbeShape(t *testing.T) {
	ensureFlags(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", "2048")
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Content-Disposition", `attachment; filename="big.bin"`)
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusMethodNotAllowed)
	}))
	defer srv.Close()
	fields, err := rpcProbe(formatJSON, []string{srv.URL + "/big.bin"})
	if err != nil {
		t.Fatalf("rpcProbe: %v", err)
	}
	m, code := runSub(t, fields, err)
	out := requireCompleted(t, m, code)
	probe, ok := out["probe"].(map[string]any)
	if !ok {
		t.Fatalf("probe 形状不符: %v", out)
	}
	if probe["name"] != "big.bin" {
		t.Fatalf("name = %v, 期望 big.bin", probe["name"])
	}
	if probe["sizeBytes"] != float64(2048) {
		t.Fatalf("sizeBytes = %v, 期望 2048", probe["sizeBytes"])
	}
	if probe["resumable"] != true {
		t.Fatalf("resumable = %v (%T), 期望 bool true（机器契约原生类型）", probe["resumable"], probe["resumable"])
	}
	if probe["url"] != srv.URL+"/big.bin" {
		t.Fatalf("url = %v", probe["url"])
	}
}

// TestRPCProbeNotResumable 服务端未声明 Accept-Ranges → resumable=false（而非
// 缺省/中文串），HEAD 网络失败不回退（probe 语义：探测失败即报错）。
func TestRPCProbeNotResumable(t *testing.T) {
	ensureFlags(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "10")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	fields, err := rpcProbe(formatJSON, []string{srv.URL + "/noheader.bin"})
	if err != nil {
		t.Fatalf("rpcProbe: %v", err)
	}
	m, code := runSub(t, fields, err)
	out := requireCompleted(t, m, code)
	if probe := out["probe"].(map[string]any); probe["resumable"] != false {
		t.Fatalf("resumable = %v, 期望 false", probe["resumable"])
	}
}

// TestConnectRPCNotRunning 实例不可达 → 失败 error（json 落 failed 形状）。
func TestConnectRPCNotRunning(t *testing.T) {
	ensureFlags(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close() // 先关闭制造连接拒绝
	setFlag(t, "rpc-endpoint", url+"/jsonrpc")
	_, err := connectRPC()
	if err == nil {
		t.Fatal("期望连接失败错误")
	}
	if !strings.Contains(err.Error(), "实例未运行") {
		t.Fatalf("错误文本不符: %v", err)
	}
}

// TestConnectRPCUnauthorized token 不匹配 → 精确错误文本（区分于未运行）。
func TestConnectRPCUnauthorized(t *testing.T) {
	ensureFlags(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"x","error":{"code":-32600,"message":"unauthorized"}}`))
	}))
	defer srv.Close()
	setFlag(t, "rpc-endpoint", srv.URL+"/jsonrpc")
	setFlag(t, "rpc-token", "bad")
	_, err := connectRPC()
	if err == nil {
		t.Fatal("期望未授权错误")
	}
	if !strings.Contains(err.Error(), "token 与实例不匹配") {
		t.Fatalf("错误文本不符: %v", err)
	}
}

// TestRPCWaitErrorEmptyMessage 终态 error 但实例未返回原因 → 失败形状携带
// 兜底文案（不得落成空 error 字段）。
func TestRPCWaitErrorEmptyMessage(t *testing.T) {
	ensureFlags(t)
	c, _ := newRPCMock(t, map[string]string{
		"aria2.tellStatus": `{"gid":"a","status":"error","errorMessage":"","files":[]}`,
	})
	fields, err := rpcWait(formatJSON, c, []string{"a"})
	m, code := runSub(t, fields, err)
	if code != 1 || m["status"] != "failed" {
		t.Fatalf("期望 failed/exit1，得到 status=%v code=%d", m["status"], code)
	}
	if e, _ := m["error"].(string); e == "" {
		t.Fatal("error 字段为空：wait 失败必须携带可读原因")
	}
}

// TestResolveCLIInlineFormat 尾随 --format（位于子命令/位置参数之后）必须生效：
// 先自提尾随选项、后解析 format（终审修复回归线：此前顺序颠倒，尾随
// `--format json` 被静默忽略、仍按 text 输出）。
func TestResolveCLIInlineFormat(t *testing.T) {
	ensureFlags(t)
	setFlag(t, "format", "")
	format, rest, err := resolveCLI([]string{"sha256", "x.bin", "--format", "json"})
	if err != nil || format != formatJSON {
		t.Fatalf("尾随 --format json 未生效: format=%q err=%v", format, err)
	}
	if len(rest) != 2 || rest[0] != "sha256" || rest[1] != "x.bin" {
		t.Fatalf("位置参数提取不符: %q", rest)
	}
	// 前置形态：flag.Parse 已消费，Args 不含选项，format 来自全局 flag。
	setFlag(t, "format", formatJSON)
	if format, rest, err = resolveCLI([]string{"sha256", "x.bin"}); err != nil || format != formatJSON || len(rest) != 2 {
		t.Fatalf("前置 --format: format=%q rest=%q err=%v", format, rest, err)
	}
	// 尾随非法取值同样必须报错（自提之后校验）。
	if _, _, err = resolveCLI([]string{"sha256", "--format", "yaml"}); err == nil {
		t.Fatal("尾随非法 --format 应报错")
	}
	setFlag(t, "format", "") // 复位，避免污染后续用例
}

// TestNormalizeAddURILocalFile 本地 .m3u8 → file URI：必须生成 RFC 8089 三斜杠
// 形态（host 为空、path 带前导 /），回读后能还原同一绝对路径（终审修复
// 回归线：此前两斜杠形态 file://C:/x 解析回读时盘符变成 host、路径丢失盘符）。
func TestNormalizeAddURILocalFile(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub dir") // 非盘根 + 含空格
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(sub, "pl.m3u8")
	if err := os.WriteFile(local, []byte("#EXTM3U\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	uri := uriutil.NormalizeAddURI(local)
	u, err := url.Parse(uri)
	if err != nil {
		t.Fatalf("file URI 不可解析: %v", err)
	}
	if u.Scheme != "file" || u.Host != "" {
		t.Fatalf("file URI 必须是 file:/// 三斜杠形态且 host 为空，得到 %q (host=%q path=%q)", uri, u.Host, u.Path)
	}
	p := u.Path
	if os.PathSeparator == '\\' && strings.HasPrefix(p, "/") {
		p = p[1:] // 与服务端 hls.fetchBytes 同款还原（file:///C:/x → C:/x）
	}
	if filepath.FromSlash(p) != filepath.Clean(local) {
		t.Fatalf("file URI 回读路径不符: %q vs %q", filepath.FromSlash(p), local)
	}
	// URL / 磁力 / 不存在的路径原样透传
	for _, passthrough := range []string{"https://x/pl.m3u8", "magnet:?xt=urn:btih:1", filepath.Join(dir, "missing.m3u8")} {
		if got := uriutil.NormalizeAddURI(passthrough); got != passthrough {
			t.Fatalf("应原样透传 %q，得到 %q", passthrough, got)
		}
	}
}

// TestNormalizeAddURIEndToEndWithHLS 本地 m3u8 → file URI → HLS 引擎真实读取：
// 子目录 + 含空格路径全链路可读并拼接出成品（终审修复的端到端证据）。
func TestNormalizeAddURIEndToEndWithHLS(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "sub dir")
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

	uri := uriutil.NormalizeAddURI(local)
	dst := filepath.Join(root, "out.ts")
	if err := hls.Download(context.Background(), uri, dst, hls.Options{Retries: 0}); err != nil {
		t.Fatalf("HLS 引擎读取本地清单失败: %v (uri=%s)", err, uri)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("成品未生成: %v", err)
	}
	if !bytes.Equal(got, append(append([]byte{}, seg0...), seg1...)) {
		t.Fatalf("成品内容不符: %q", got)
	}
}

// TestProbeFilenameRFC5987 filename* 按 RFC 5987 只做百分号解码：字面 '+' 是
// 文件名的一部分（QueryUnescape 会误转成空格）。
func TestProbeFilenameRFC5987(t *testing.T) {
	if got := probeFilename("http://x/y", `attachment; filename*=UTF-8''report+2026.pdf`); got != "report+2026.pdf" {
		t.Fatalf("filename* 字面 + 应保留，得到 %q", got)
	}
	if got := probeFilename("http://x/y", `attachment; filename*=UTF-8''%E4%B8%AD%E6%96%87%20v2.zip`); got != "中文 v2.zip" {
		t.Fatalf("filename* 百分号解码不符，得到 %q", got)
	}
}
