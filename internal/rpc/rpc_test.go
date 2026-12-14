package rpc

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xdownload/xdownload/internal/core/hls"
	"github.com/xdownload/xdownload/internal/core/scheduler"
)

// newTestServer 构建带临时数据目录的 RPC Server（无配额/无网关暂停/无 BT）。
func newTestServer(t *testing.T) (*Server, *scheduler.Scheduler, string) {
	t.Helper()
	dir := t.TempDir()
	sched, err := scheduler.New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sched.Shutdown)
	return New(sched, "t0ken"), sched, dir
}

// call 组装 JSON-RPC 请求并直接走 dispatch（同包层测试，不依赖网络端口）。
// 默认携带 Bearer token（模拟已鉴权前端）；匿名语义用 callNoAuth。
func call(t *testing.T, s *Server, method string, params ...any) *jsonRpcResponse {
	t.Helper()
	r := httptest.NewRequest("POST", "/jsonrpc", nil)
	r.Header.Set("Authorization", "Bearer t0ken")
	return dispatchReq(s, r, method, params...)
}

// callNoAuth 匿名请求（验证鉴权边界）。
func callNoAuth(t *testing.T, s *Server, method string, params ...any) *jsonRpcResponse {
	t.Helper()
	return dispatchReq(s, httptest.NewRequest("POST", "/jsonrpc", nil), method, params...)
}

func dispatchReq(s *Server, r *http.Request, method string, params ...any) *jsonRpcResponse {
	raw := make([]json.RawMessage, 0, len(params))
	for _, p := range params {
		b, err := json.Marshal(p)
		if err != nil {
			return nil
		}
		raw = append(raw, b)
	}
	req := &jsonRpcRequest{ID: json.RawMessage(`"t1"`), Method: method, Params: raw}
	return s.dispatch(r, req)
}

// ---- 契约A：xd-conflict 同名冲突策略 ----

// fileExistsError 解出 wire 格式的 error.data 字段（逐字断言字段名 code/path/policy）。
type fileExistsError struct {
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Code   string `json:"code"`
			Path   string `json:"path"`
			Policy string `json:"policy"`
		} `json:"data"`
	} `json:"error"`
}

func decodeConflict(t *testing.T, resp *jsonRpcResponse) fileExistsError {
	t.Helper()
	b, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	var fe fileExistsError
	if err := json.Unmarshal(b, &fe); err != nil {
		t.Fatalf("decode response %s: %v", b, err)
	}
	return fe
}

const addProbeURI = "http://127.0.0.1:9/no-such.bin" // 端口 9 甩探针：创建即失败，不写文件

func TestConflictRename(t *testing.T) {
	s, sched, dir := newTestServer(t)
	old := filepath.Join(dir, "a.bin")
	os.WriteFile(old, []byte("OLD-CONTENT"), 0o644)

	resp := call(t, s, "aria2.addUri", []string{addProbeURI}, map[string]any{"dir": dir, "out": "a.bin", "xd-conflict": "rename"})
	if resp.Error != nil {
		t.Fatalf("rename should succeed, got %v", resp.Error)
	}
	got := sched.Get(fmt.Sprint(resp.Result))
	if got == nil {
		t.Fatal("task not created")
	}
	if got.Out != "a (1).bin" {
		t.Fatalf("renamed out = %q, want %q", got.Out, "a (1).bin")
	}
}

func TestConflictRenameSuffixKept(t *testing.T) {
	s, sched, dir := newTestServer(t)
	os.WriteFile(filepath.Join(dir, "movie.bin"), []byte("OLD"), 0o644)
	os.WriteFile(filepath.Join(dir, "movie (1).bin"), []byte("OLD1"), 0o644)

	resp := call(t, s, "aria2.addUri", []string{addProbeURI}, map[string]any{"dir": dir, "out": "movie.bin", "xd-conflict": "rename"})
	if resp.Error != nil {
		t.Fatalf("err = %v", resp.Error)
	}
	got := sched.Get(fmt.Sprint(resp.Result))
	if got == nil || got.Out != "movie (2).bin" {
		t.Fatalf("out = %+v, want movie (2).bin", got)
	}
}

func TestConflictOverwrite(t *testing.T) {
	s, _, dir := newTestServer(t)
	old := filepath.Join(dir, "a.bin")
	os.WriteFile(old, []byte("OLD-CONTENT"), 0o644)

	resp := call(t, s, "aria2.addUri", []string{addProbeURI}, map[string]any{"dir": dir, "out": "a.bin", "xd-conflict": "overwrite"})
	if resp.Error != nil {
		t.Fatalf("overwrite should succeed, got %v", resp.Error)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("overwrite must remove the old file")
	}
}

func TestConflictSkip(t *testing.T) {
	s, _, dir := newTestServer(t)
	old := filepath.Join(dir, "a.bin")
	os.WriteFile(old, []byte("OLD-CONTENT"), 0o644)

	resp := call(t, s, "aria2.addUri", []string{addProbeURI}, map[string]any{"dir": dir, "out": "a.bin", "xd-conflict": "skip"})
	if resp.Error == nil {
		t.Fatal("skip must fail with file-exists")
	}
	fe := decodeConflict(t, resp)
	// 逐字断言 error.code 与 data 字段名/值（wire 形态：error.data）
	if fe.Error.Code != -32001 {
		t.Fatalf("error code = %d, want -32001", fe.Error.Code)
	}
	if fe.Error.Data.Code != "file-exists" {
		t.Fatalf(`data.code = %q, want "file-exists"`, fe.Error.Data.Code)
	}
	if fe.Error.Data.Path != old {
		t.Fatalf("data.path = %q, want %q", fe.Error.Data.Path, old)
	}
	// beta-1 语义改进：显式 xd-conflict=skip 时 policy 如实透传 "skip"（信息字段，
	// 前端判定只依赖 data.code）；全局 ask 触发时才是 "ask"（见 TestConflictGlobalAskPolicy）。
	if fe.Error.Data.Policy != "skip" {
		t.Fatalf(`data.policy = %q, want "skip"`, fe.Error.Data.Policy)
	}
	// 旧文件保持原样
	if b, _ := os.ReadFile(old); string(b) != "OLD-CONTENT" {
		t.Fatal("skip must not touch the existing file")
	}
}

// 默认策略（未传 xd-conflict 且全局 hook 未接线）= rename（出厂默认）。
func TestConflictDefaultPolicy(t *testing.T) {
	s, sched, dir := newTestServer(t)
	os.WriteFile(filepath.Join(dir, "a.bin"), []byte("OLD"), 0o644)

	resp := call(t, s, "aria2.addUri", []string{addProbeURI}, map[string]any{"dir": dir, "out": "a.bin"})
	if resp.Error != nil {
		t.Fatalf("err = %v", resp.Error)
	}
	got := sched.Get(fmt.Sprint(resp.Result))
	if got == nil || got.Out != "a (1).bin" {
		t.Fatalf("default policy should rename, out = %v", got)
	}
}

// 全局 hook（cfg.Download.ConflictPolicy 接线形态）在任务未传选项时生效。
func TestConflictGlobalHook(t *testing.T) {
	s, _, dir := newTestServer(t)
	s.ConflictPolicy = func() string { return "skip" }
	os.WriteFile(filepath.Join(dir, "a.bin"), []byte("OLD"), 0o644)

	resp := call(t, s, "aria2.addUri", []string{addProbeURI}, map[string]any{"dir": dir, "out": "a.bin"})
	if resp.Error == nil || decodeConflict(t, resp).Error.Data.Code != "file-exists" {
		t.Fatal("global hook policy skip should produce file-exists")
	}
	// 任务级选项优先于全局 hook
	resp2 := call(t, s, "aria2.addUri", []string{addProbeURI}, map[string]any{"dir": dir, "out": "a.bin", "xd-conflict": "overwrite"})
	if resp2.Error != nil {
		t.Fatalf("task-level overwrite should win, got %v", resp2.Error)
	}
}

// BT/磁力任务跳过冲突检查。
func TestConflictSkipsMagnet(t *testing.T) {
	s, sched, dir := newTestServer(t)
	resp := call(t, s, "aria2.addUri", []string{"magnet:?xt=urn:btih:abcdefgh"},
		map[string]any{"dir": dir, "out": "a.bin", "xd-conflict": "skip"})
	if resp.Error != nil {
		t.Fatalf("magnet must skip conflict check, got %v", resp.Error)
	}
	if sched.Get(fmt.Sprint(resp.Result)) == nil {
		t.Fatal("magnet task not created")
	}
}

// xdownload.addUri 显式结构同样支持 xd-conflict。
func TestConflictXDownloadAddUri(t *testing.T) {
	s, sched, dir := newTestServer(t)
	os.WriteFile(filepath.Join(dir, "a.bin"), []byte("OLD"), 0o644)

	resp := call(t, s, "xdownload.addUri", map[string]any{
		"urls": []string{addProbeURI}, "dir": dir, "out": "a.bin", "xd-conflict": "rename",
	})
	if resp.Error != nil {
		t.Fatalf("err = %v", resp.Error)
	}
	got := sched.Get(fmt.Sprint(resp.Result))
	if got == nil || got.Out != "a (1).bin" {
		t.Fatalf("xdownload.addUri rename out = %v", got)
	}
}

// ---- 契约B：xd.fileassoc.register / unregister ----

func TestFileAssocRegister(t *testing.T) {
	s, _, _ := newTestServer(t)
	var called int32
	s.RegisterFileAssoc = func() error { atomic.AddInt32(&called, 1); return nil }
	resp := call(t, s, "xd.fileassoc.register")
	if resp.Error != nil {
		t.Fatalf("err = %v", resp.Error)
	}
	if fmt.Sprint(resp.Result) != "ok" {
		t.Fatalf("result = %v, want ok", resp.Result)
	}
	if atomic.LoadInt32(&called) != 1 {
		t.Fatal("sysutil mock not invoked")
	}

	// 错误透传
	s.UnregisterFileAssoc = func() error { return fmt.Errorf("mock-unreg-failure") }
	resp2 := call(t, s, "xd.fileassoc.unregister")
	if resp2.Error == nil || !strings.Contains(resp2.Error.Message, "mock-unreg-failure") {
		t.Fatalf("unregister error passthrough = %+v", resp2.Error)
	}
	if resp2.Error.Code != -1 {
		t.Fatalf("error code = %d, want -1", resp2.Error.Code)
	}
}

func TestFileAssocUnregister(t *testing.T) {
	s, _, _ := newTestServer(t)
	s.UnregisterFileAssoc = func() error { return nil }
	resp := call(t, s, "xd.fileassoc.unregister")
	if resp.Error != nil || fmt.Sprint(resp.Result) != "ok" {
		t.Fatalf("unregister = %+v / %v", resp.Result, resp.Error)
	}
}

// ---- 契约C：mutating 判定剥 "aria2." 前缀 ----

func TestMutatingPrefixFix(t *testing.T) {
	s, _, _ := newTestServer(t)
	// AuthRead=false（默认）：读接口匿名可读——契约C的核心语义。
	// 修正前 "aria2.tellStatus" 等前缀形态被误判为写操作 → 匿名读得 -32600。
	resp := callNoAuth(t, s, "aria2.tellStatus", "nonexistent-gid")
	if resp.Error != nil && resp.Error.Code == -32600 {
		t.Fatal("aria2.tellStatus misjudged as mutating")
	}
	if resp.Error == nil || resp.Error.Code != -1 {
		t.Fatalf("tellStatus unknown gid should be -1, got %+v", resp.Error)
	}
	resp2 := callNoAuth(t, s, "aria2.getGlobalStat")
	if resp2.Error != nil {
		t.Fatalf("getGlobalStat should be anonymously readable, got %v", resp2.Error)
	}
	for _, m := range []string{"aria2.tellActive", "aria2.tellWaiting", "aria2.tellStopped"} {
		if r := callNoAuth(t, s, m); r.Error != nil && r.Error.Code == -32600 {
			t.Fatalf("%s misjudged as mutating", m)
		}
	}
	// 写操作仍要求鉴权
	if r := callNoAuth(t, s, "aria2.pause", "gid"); r.Error == nil || r.Error.Code != -32600 {
		t.Fatalf("aria2.pause without token must be unauthorized, got %+v", r.Error)
	}
	// xdownload.* 自有方法保持原判定（getTaskDetail 非 tell 前缀 → 需鉴权）
	if r := callNoAuth(t, s, "xdownload.getTaskDetail", "gid"); r.Error == nil || r.Error.Code != -32600 {
		t.Fatalf("xdownload.getTaskDetail without token must be unauthorized, got %+v", r.Error)
	}
	// AuthRead=true 时读接口同样要求 token；带 token（params[0]=token:xxx，aria2
	// 线格式）通过鉴权（gid 不存在 → -1，而非 -32600 未授权）
	s.AuthRead = true
	req := &jsonRpcRequest{ID: json.RawMessage(`"t"`), Method: "aria2.tellStatus",
		Params: []json.RawMessage{json.RawMessage(`"token:t0ken"`), json.RawMessage(`"x"`)}}
	if r := s.dispatch(httptest.NewRequest("POST", "/jsonrpc", nil), req); r.Error != nil && r.Error.Code == -32600 {
		t.Fatalf("token'd tellStatus with AuthRead should pass auth, got %v", r.Error)
	}
}

// ---- R-20261205-007：addUri 贴 .m3u8 直链自动建 hls 任务 + tellStatus pieces ----

func hlsFixtureServer(t *testing.T, n int) (*httptest.Server, [][]byte, string) {
	t.Helper()
	segs := make([][]byte, n)
	var raw []byte
	for i := 0; i < n; i++ {
		b := make([]byte, 128)
		for j := range b {
			b[j] = byte((i*11 + j*3) % 253)
		}
		copy(b, fmt.Sprintf("P%03d", i))
		segs[i] = b
		raw = append(raw, b...)
	}
	var pl strings.Builder
	pl.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:0\n")
	for i := range segs {
		fmt.Fprintf(&pl, "#EXTINF:2,\n/seg%d.ts\n", i)
	}
	pl.WriteString("#EXT-X-ENDLIST\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, ".m3u8") || r.URL.Path == "/playlist":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			w.Write([]byte(pl.String()))
		case strings.HasPrefix(r.URL.Path, "/seg"):
			var idx int
			fmt.Sscanf(r.URL.Path, "/seg%d.ts", &idx)
			w.Write(segs[idx])
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, segs, string(raw)
}

func waitTaskDone(t *testing.T, sched *scheduler.Scheduler, gid string) *scheduler.Task {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if tk := sched.Get(gid); tk != nil && (tk.State == scheduler.StateDone || tk.State == scheduler.StateError) {
			return tk
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("task did not settle in 20s")
	return nil
}

// 验收②：.m3u8 后缀直链 addUri → hls 任务 → 完整下载 → tellStatus 带 pieces 键。
func TestAddUriM3U8SuffixCreatesHLSTask(t *testing.T) {
	s, sched, dir := newTestServer(t)
	srv, _, raw := hlsFixtureServer(t, 3)

	resp := call(t, s, "aria2.addUri", []string{srv.URL + "/video.m3u8?token=x"},
		map[string]any{"dir": dir, "xd-conflict": "overwrite"})
	if resp.Error != nil {
		t.Fatalf("addUri err = %v", resp.Error)
	}
	gid := fmt.Sprint(resp.Result)
	tk := waitTaskDone(t, sched, gid)
	if tk.State != scheduler.StateDone {
		t.Fatalf("task state = %s err=%s", tk.State, tk.ErrMsg)
	}
	if tk.Kind != scheduler.KindHLS {
		t.Fatalf("task kind = %q, want hls", tk.Kind)
	}
	// 输出名：清单直链 .m3u8 → .ts
	if tk.Out != "video.ts" {
		t.Fatalf("out = %q, want video.ts", tk.Out)
	}
	got, err := os.ReadFile(filepath.Join(dir, tk.Out))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != raw {
		t.Fatalf("merged output mismatch (%d vs %d bytes)", len(got), len(raw))
	}
	// tellStatus pieces 键（片数语义）
	st := call(t, s, "aria2.tellStatus", gid)
	m, _ := st.Result.(map[string]any)
	if m == nil {
		t.Fatalf("tellStatus result type %T", st.Result)
	}
	// R-20261207-012: pieces keys pass through Task.Total/Done, now byte
	// totals of segments (aligned with integrity size); piece-count assert
	// obsoleted by the byte-metric change.
	if m["pieces_total"] != fmt.Sprint(len(raw)) || m["pieces_done"] != fmt.Sprint(len(raw)) {
		t.Fatalf("pieces = %v / %v, want %d / %d", m["pieces_total"], m["pieces_done"], len(raw), len(raw))
	}
	// 清理 hlsparts 断言（VOD 成功后临时目录移除）
	if _, err := os.Stat(filepath.Join(dir, tk.Out) + ".hlsparts"); !os.IsNotExist(err) {
		t.Fatal("hlsparts should be cleaned after success")
	}
}

// Content-Type 探测识别：无 .m3u8 后缀但响应 mpegurl → 同样建 hls 任务。
func TestAddUriProbeCreatesHLSTask(t *testing.T) {
	s, sched, dir := newTestServer(t)
	srv, _, raw := hlsFixtureServer(t, 2)

	resp := call(t, s, "aria2.addUri", []string{srv.URL + "/playlist"},
		map[string]any{"dir": dir, "xd-conflict": "overwrite"})
	if resp.Error != nil {
		t.Fatalf("addUri err = %v", resp.Error)
	}
	gid := fmt.Sprint(resp.Result)
	tk := waitTaskDone(t, sched, gid)
	if tk.Kind != scheduler.KindHLS || tk.State != scheduler.StateDone {
		t.Fatalf("kind=%q state=%s err=%s", tk.Kind, tk.State, tk.ErrMsg)
	}
	got, _ := os.ReadFile(filepath.Join(dir, tk.Out))
	if string(got) != raw {
		t.Fatalf("probe-detected download mismatch (%d bytes)", len(got))
	}
	_ = hls.TempDirFor // 保持 hls 引用（OutputName 断言已在 hls 包覆盖）
}

// HLS 任务删除时清理分片临时目录。
func TestRemoveHLSCleansParts(t *testing.T) {
	s, sched, dir := newTestServer(t)
	srv, _, _ := hlsFixtureServer(t, 1)
	resp := call(t, s, "aria2.addUri", []string{srv.URL + "/x.m3u8"},
		map[string]any{"dir": dir, "xd-conflict": "overwrite"})
	gid := fmt.Sprint(resp.Result)
	tk := waitTaskDone(t, sched, gid)
	parts := filepath.Join(dir, tk.Out) + ".hlsparts"
	os.MkdirAll(parts, 0o755) // 人为留存一个临时目录模拟中断态
	if err := call(t, s, "aria2.remove", gid).Error; err != nil {
		t.Fatalf("remove err = %v", err)
	}
	if _, err := os.Stat(parts); !os.IsNotExist(err) {
		t.Fatal("remove should clean hlsparts dir")
	}
}

// ---- beta-1 内测回归：out 为空且 dir 存在时必须先从 URI 推导默认名 ----
// （prepareAdd 曾以 target=Join(dir,"")=dir 本身做存在性检查 → rename 产出
// "目录名 (N)" / skip 全量误拒 / overwrite 可能删目录，2026-12-05 实测拦截）

func TestConflictEmptyOutUsesURIBasename(t *testing.T) {
	s, sched, dir := newTestServer(t)
	resp := call(t, s, "aria2.addUri", []string{addProbeURI}, map[string]any{"dir": dir})
	if resp.Error != nil {
		t.Fatalf("add should pass conflict check, got %v", resp.Error)
	}
	got := sched.Get(fmt.Sprint(resp.Result))
	if got == nil || got.Out != "no-such.bin" {
		t.Fatalf("out = %v, want no-such.bin (URL basename)", got)
	}
}

func TestConflictEmptyOutSkipNotRejected(t *testing.T) {
	s, _, dir := newTestServer(t)
	resp := call(t, s, "aria2.addUri", []string{addProbeURI}, map[string]any{"dir": dir, "xd-conflict": "skip"})
	if resp.Error != nil {
		t.Fatalf("skip must NOT reject when target file absent (dir exists), got %v", resp.Error)
	}
}

func TestConflictEmptyOutOverwriteKeepsDir(t *testing.T) {
	s, _, dir := newTestServer(t)
	resp := call(t, s, "aria2.addUri", []string{addProbeURI}, map[string]any{"dir": dir, "xd-conflict": "overwrite"})
	if resp.Error != nil {
		t.Fatalf("overwrite must not error, got %v", resp.Error)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal("download dir was removed by overwrite path")
	}
}

func TestDefaultOutFromURI(t *testing.T) {
	cases := map[string]string{
		"http://h/big.bin":                "big.bin",
		"https://h/a/b/movie.mkv?token=x": "movie.mkv",
		"file:///C:/x/plain.m3u8":         "plain.m3u8",
		"http://h/":                       "",
		"http://h":                        "",
		"ftp://h/x.bin":                   "",
	}
	for in, want := range cases {
		if got := defaultOutFromURI(in); got != want {
			t.Fatalf("defaultOutFromURI(%q) = %q, want %q", in, got, want)
		}
	}
}

// ---- beta-1 内测回归：全局策略 "ask" 必须生效（此前落入 default 被静默当 rename）----

func TestConflictGlobalAskPolicy(t *testing.T) {
	s, _, dir := newTestServer(t)
	os.WriteFile(filepath.Join(dir, "file.bin"), []byte("OLD"), 0o644)
	s.ConflictPolicy = func() string { return "ask" }
	resp := call(t, s, "aria2.addUri", []string{addProbeURI}, map[string]any{"dir": dir, "out": "file.bin"})
	if resp.Error == nil || resp.Error.Code != -32001 {
		t.Fatalf("global ask + existing target must return -32001, got %+v", resp.Error)
	}
	fe := decodeConflict(t, resp)
	if fe.Error.Data.Code != "file-exists" || fe.Error.Data.Policy != "ask" || fe.Error.Data.Path == "" {
		t.Fatalf("data = %+v", fe.Error.Data)
	}
	resp2 := call(t, s, "aria2.addUri", []string{addProbeURI}, map[string]any{"dir": dir, "out": "brand-new.bin"})
	if resp2.Error != nil {
		t.Fatalf("ask with absent target must pass, got %v", resp2.Error)
	}
}
