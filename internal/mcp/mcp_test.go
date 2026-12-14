package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xdownload/xdownload/internal/core/scheduler"
)

// ---------- 测试基建 ----------

// newTestServer 构建真实 Scheduler + 已注册 7 工具的 mcp.Server（内存传输直连）。
func newTestServer(t *testing.T) (*scheduler.Scheduler, *mcp.Server, *mcp.ClientSession) {
	t.Helper()
	sched, err := scheduler.New(t.TempDir(), 2)
	if err != nil {
		t.Fatalf("scheduler.New: %v", err)
	}
	t.Cleanup(sched.Shutdown)

	srv := newMCPServer(sched, "")
	st, ct := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(context.Background(), st, nil); err != nil {
		t.Fatalf("server connect: %v", err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0"}, nil).
		Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return sched, srv, cs
}

// callTool 调用工具并断言成功，返回结构化输出原始 JSON。
func callTool(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) json.RawMessage {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: 协议错误: %v", name, err)
	}
	if res.IsError {
		t.Fatalf("%s: 意外的工具错误: %s", name, toolErrText(res))
	}
	if raw, ok := res.StructuredContent.(json.RawMessage); ok {
		return raw
	}
	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatalf("%s: 结构化输出不可序列化: %v", name, err)
	}
	return b
}

// callToolErr 调用工具并断言得到工具错误，返回错误消息文本。
func callToolErr(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: 协议错误（应为工具级错误）: %v", name, err)
	}
	if !res.IsError {
		t.Fatalf("%s: 应返回工具错误，实际成功: %v", name, res.StructuredContent)
	}
	return toolErrText(res)
}

func toolErrText(res *mcp.CallToolResult) string {
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			return tc.Text
		}
	}
	return "<no text content>"
}

// waitTaskState 轮询直到任务进入目标状态（超时报错）。
func waitTaskState(t *testing.T, cs *mcp.ClientSession, gid, want string) taskDetail {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		out := callTool(t, cs, "get_task_status", map[string]any{"gid": gid})
		var d taskDetail
		if err := json.Unmarshal(out, &d); err != nil {
			t.Fatalf("解码 get_task_status 输出: %v (%s)", err, string(out))
		}
		if d.Status == want {
			return d
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("任务 %s 在 20s 内未进入状态 %s", gid, want)
	return taskDetail{}
}

// fileServer 提供支持 Range 的测试文件（内容可预测）。
func fileServer(t *testing.T, size int) (*httptest.Server, []byte) {
	t.Helper()
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i % 251)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/file.bin", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Accept-Ranges", "bytes")
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Length", strconv.Itoa(size))
			return
		}
		rng := r.Header.Get("Range")
		if rng == "" {
			w.Header().Set("Content-Length", strconv.Itoa(size))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
			return
		}
		var start, end int
		if _, err := fmt.Sscanf(rng, "bytes=%d-%d", &start, &end); err != nil || start < 0 || end >= size || start > end {
			http.Error(w, "bad range", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
		w.Header().Set("Content-Length", strconv.Itoa(end-start+1))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(data[start : end+1])
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts, data
}

// ---------- 工具注册与参数校验 ----------

func TestToolNamesRegistered(t *testing.T) {
	_, _, cs := newTestServer(t)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	got := map[string]bool{}
	for _, tl := range res.Tools {
		got[tl.Name] = true
	}
	want := ToolNames()
	if len(got) != len(want) {
		t.Fatalf("注册工具数 %d != 期望 %d: %v", len(got), len(want), got)
	}
	for _, n := range want {
		if !got[n] {
			t.Errorf("缺少工具 %q", n)
		}
	}
	// 顺序无关地核对完整集合
	if len(want) != 7 {
		t.Fatalf("首批工具应为 7 个，实际 %d", len(want))
	}
}

func TestListTasksBadStatusFilter(t *testing.T) {
	_, _, cs := newTestServer(t)
	msg := callToolErr(t, cs, "list_tasks", map[string]any{"status": "bogus"})
	if !strings.Contains(msg, "all/probing/running/merging/paused/error/done") {
		t.Fatalf("错误消息应列出合法状态值，得到: %s", msg)
	}
}

func TestGetTaskStatusValidation(t *testing.T) {
	_, _, cs := newTestServer(t)
	if msg := callToolErr(t, cs, "get_task_status", map[string]any{"gid": ""}); !strings.Contains(msg, "gid 不能为空") {
		t.Fatalf("空 gid 消息不符: %s", msg)
	}
	if msg := callToolErr(t, cs, "get_task_status", map[string]any{"gid": "nope"}); !strings.Contains(msg, "不存在") || !strings.Contains(msg, "nope") {
		t.Fatalf("不存在任务消息不符: %s", msg)
	}
}

// create_task 缺 uri：SDK 反射 schema（required）在进入 handler 前拒绝。
func TestCreateTaskSchemaRequiresURI(t *testing.T) {
	_, _, cs := newTestServer(t)
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "create_task"})
	if err != nil {
		t.Fatalf("协议错误: %v", err)
	}
	if !res.IsError {
		t.Fatalf("缺 uri 应被 schema 拒绝，实际成功: %v", res.StructuredContent)
	}
	msg := toolErrText(res)
	if !strings.Contains(strings.ToLower(msg), "uri") || !strings.Contains(msg, "required") {
		t.Fatalf("schema 校验消息应含 uri/required，得到: %s", msg)
	}
}

func TestCreateTaskMagnetWithoutBT(t *testing.T) {
	_, _, cs := newTestServer(t)
	msg := callToolErr(t, cs, "create_task", map[string]any{"uri": "magnet:?xt=urn:btih:deadbeef"})
	if !strings.Contains(msg, "BT 子系统") {
		t.Fatalf("磁力无 BT 子系统消息不符: %s", msg)
	}
}

func TestCreateTaskHeaderValidation(t *testing.T) {
	_, _, cs := newTestServer(t)
	msg := callToolErr(t, cs, "create_task", map[string]any{
		"uri": "http://example.invalid/f.bin", "header": map[string]string{"bad name\n": "v"}})
	if !strings.Contains(msg, "非法请求头名") {
		t.Fatalf("非法 header 名消息不符: %s", msg)
	}
	msg = callToolErr(t, cs, "create_task", map[string]any{
		"uri": "http://example.invalid/f.bin", "header": map[string]string{"X-Ok": "v1\r\nX-Evil: 2"}})
	if !strings.Contains(msg, "X-Ok") || !strings.Contains(msg, "非法") {
		t.Fatalf("CRLF 注入应被拒: %s", msg)
	}
}

func TestResolveTaskValidation(t *testing.T) {
	_, _, cs := newTestServer(t)
	if msg := callToolErr(t, cs, "resolve_task", map[string]any{"uri": "magnet:?xt=urn:btih:x"}); !strings.Contains(msg, "仅支持 http/https") {
		t.Fatalf("非 http uri 消息不符: %s", msg)
	}
}

// ---------- 真实 Scheduler happy path ----------

func TestTaskLifecycleHappyPath(t *testing.T) {
	ts, data := fileServer(t, 256*1024+7)
	sched, _, cs := newTestServer(t)
	dir := t.TempDir()

	// 1) create_task（立即启动）
	out := callTool(t, cs, "create_task", map[string]any{"uri": ts.URL + "/file.bin", "dir": dir})
	var created createTaskOut
	if err := json.Unmarshal(out, &created); err != nil {
		t.Fatalf("解码 create_task 输出: %v (%s)", err, string(out))
	}
	if created.GID == "" || created.Paused {
		t.Fatalf("create_task 输出异常: %+v", created)
	}

	// 2) 等待完成并核对进度
	d := waitTaskState(t, cs, created.GID, "done")
	if d.Done != d.Total || d.Total != int64(len(data)) {
		t.Fatalf("完成态进度不符: done=%d total=%d want=%d", d.Done, d.Total, len(data))
	}

	// 3) list_tasks 过滤
	lst := callTool(t, cs, "list_tasks", map[string]any{"status": "done"})
	var lt listTasksOut
	if err := json.Unmarshal(lst, &lt); err != nil {
		t.Fatalf("解码 list_tasks: %v", err)
	}
	if lt.Total != 1 || len(lt.Tasks) != 1 || lt.Tasks[0].GID != created.GID {
		t.Fatalf("done 过滤结果不符: %+v", lt)
	}
	lst = callTool(t, cs, "list_tasks", nil)
	if err := json.Unmarshal(lst, &lt); err != nil {
		t.Fatalf("解码 list_tasks: %v", err)
	}
	if lt.Total != 1 {
		t.Fatalf("全量列表应含 1 任务: %+v", lt)
	}

	// 4) 第二任务：pause 创建 → pause_task → continue_task → done
	out = callTool(t, cs, "create_task", map[string]any{"uri": ts.URL + "/file.bin", "dir": dir, "pause": true})
	var created2 createTaskOut
	if err := json.Unmarshal(out, &created2); err != nil {
		t.Fatalf("解码 create_task: %v", err)
	}
	if !created2.Paused {
		t.Fatalf("pause 创建应返回 paused=true: %+v", created2)
	}
	op := callTool(t, cs, "pause_task", map[string]any{"gid": created2.GID})
	var paused taskOpOut
	_ = json.Unmarshal(op, &paused)
	d2 := waitTaskState(t, cs, created2.GID, "paused")
	if d2.Status != "paused" {
		t.Fatalf("暂停后状态不符: %s", d2.Status)
	}
	callTool(t, cs, "continue_task", map[string]any{"gid": created2.GID})
	waitTaskState(t, cs, created2.GID, "done")

	// 4.5) 等后台校验收敛再删文件（Windows 抖动加固，R-20261207-008）：
	// delete_task 的 withFiles 是一次性 os.Remove——任务进入 done 后，
	// 后台 SHA256 校验（P5 时序：Done 先于 Verified）可能仍持有文件句柄，
	// Windows 下 Remove 报 sharing violation → FilesError 非空、断言抖挂。
	// 有界轮询 Fingerprint 落定 = integrity.SHA256File 已返回 = 句柄已关闭
	//（scheduler.go 校验先读后置字段的实现保证）。修法参照终审在
	// rpc/taskstatus_sha_test.go 的同款有界轮询。
	// R-20261207-011 加固④后生产侧已是 fsutil.RemoveFileBounded 有界重试
	//（5 次 × 200ms 递增，覆盖句柄竞争窗口）；本步轮询保留为双保险，让断言
	// 不依赖退避时序。真实句柄竞争下重试删除成功的回归线见
	// internal/fsutil.TestRemoveFileBoundedHeldHandle。
	fpDeadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(fpDeadline) {
		if tk := sched.Get(created.GID); tk != nil && tk.Fingerprint != nil && tk.Fingerprint.SHA256 != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	// 5) delete_task 连文件删除
	full := filepath.Join(d.Dir, "file.bin")
	del := callTool(t, cs, "delete_task", map[string]any{"gid": created.GID, "withFiles": true})
	var dr deleteTaskOut
	if err := json.Unmarshal(del, &dr); err != nil {
		t.Fatalf("解码 delete_task: %v (%s)", err, string(del))
	}
	if !dr.OK || !dr.FilesDeleted {
		t.Fatalf("delete_task 输出异常: %+v", dr)
	}
	if msg := callToolErr(t, cs, "get_task_status", map[string]any{"gid": created.GID}); !strings.Contains(msg, "不存在") {
		t.Fatalf("删除后查询应报不存在: %s", msg)
	}
	if _, err := os.Stat(full); !os.IsNotExist(err) {
		t.Fatalf("withFiles 应删除文件 %s", full)
	}
}

// ---------- HTTP 传输 + Bearer 鉴权端到端 ----------

type bearerRT struct {
	token string
	next  http.RoundTripper
}

func (b bearerRT) RoundTrip(r *http.Request) (*http.Response, error) {
	if b.token != "" {
		r.Header.Set("Authorization", "Bearer "+b.token)
	}
	return b.next.RoundTrip(r)
}

func TestHTTPHandlerAuthAndE2E(t *testing.T) {
	ts, _ := fileServer(t, 4096)
	sched, err := scheduler.New(t.TempDir(), 2)
	if err != nil {
		t.Fatalf("scheduler.New: %v", err)
	}
	t.Cleanup(sched.Shutdown)

	const token = "s3cret-token"
	api := httptest.NewServer(NewHTTPHandler(sched, token))
	t.Cleanup(api.Close)

	// 无 token → 401 + WWW-Authenticate
	resp, err := http.Post(api.URL, "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("无 token 应 401，得到 %d", resp.StatusCode)
	}
	if resp.Header.Get("WWW-Authenticate") == "" {
		t.Fatalf("401 应带 WWW-Authenticate")
	}

	// 错 token → 401
	bad := &http.Client{Transport: bearerRT{token: "wrong", next: http.DefaultTransport}}
	resp, err = bad.Post(api.URL, "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("错 token 应 401，得到 %d", resp.StatusCode)
	}

	// 正确 token → MCP 客户端完整握手 + 工具调用
	good := &http.Client{Transport: bearerRT{token: token, next: http.DefaultTransport}}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "0"}, nil).
		Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: api.URL, HTTPClient: good}, nil)
	if err != nil {
		t.Fatalf("带正确 token 连接失败: %v", err)
	}
	defer cs.Close()
	out := callTool(t, cs, "create_task", map[string]any{"uri": ts.URL + "/file.bin"})
	var created createTaskOut
	if err := json.Unmarshal(out, &created); err != nil {
		t.Fatalf("解码 create_task: %v (%s)", err, string(out))
	}
	waitTaskState(t, cs, created.GID, "done")
}

// 空 token = 本地信任模式：无鉴权头也应放行（契约：接线方须仅绑定回环）。
func TestHTTPHandlerEmptyTokenAllowsLocal(t *testing.T) {
	sched, err := scheduler.New(t.TempDir(), 1)
	if err != nil {
		t.Fatalf("scheduler.New: %v", err)
	}
	t.Cleanup(sched.Shutdown)
	api := httptest.NewServer(NewHTTPHandler(sched, ""))
	t.Cleanup(api.Close)
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "anon", Version: "0"}, nil).
		Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: api.URL}, nil)
	if err != nil {
		t.Fatalf("空 token 应放行本地连接: %v", err)
	}
	defer cs.Close()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(res.Tools) != 7 {
		t.Fatalf("工具数应为 7: %d", len(res.Tools))
	}
}

func TestConstantTimeTokenEqual(t *testing.T) {
	if !constantTimeTokenEqual("abc", "abc") {
		t.Fatalf("相同 token 应相等")
	}
	if constantTimeTokenEqual("abc", "abd") || constantTimeTokenEqual("abc", "abcd") || constantTimeTokenEqual("", "x") {
		t.Fatalf("不同/长度不等 token 必须不等")
	}
}
