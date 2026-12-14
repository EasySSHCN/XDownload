package rpc

// rpc_header_test.go —— R-20261207-009：aria2 标准 options
//（user-agent / referer / header）解析与任务级请求头注入链验收。
//
// 覆盖验收项：
//   ① rpc opts 解析单测（三键 / 非法宽松忽略 / 独立键覆盖数组同键）；
//   ④ AriaNg 兼容：不带 header 的 addUri 走原有路径不变；
//   ⑤ OpenList 场景模拟：带 Referer 的防盗链直链 403 → 携带后 200。

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/xdownload/xdownload/internal/core/scheduler"
)

// ---- 验收①：opts 三键解析纯函数 ----

func TestBuildTaskOptsThreeKeys(t *testing.T) {
	got := buildTaskOpts("MyUA/2.0", "https://pan.example.com/", []string{
		"X-Api-Key: secret123",
		"Cookie: a=1; b=2",
		"Authorization: Bearer tk", // 小写键也按 canonical 落键
	})
	if got.Header == nil {
		t.Fatal("header map should not be nil")
	}
	if v := got.Header["User-Agent"]; v != "MyUA/2.0" {
		t.Fatalf("User-Agent = %q", v)
	}
	if v := got.Header["Referer"]; v != "https://pan.example.com/" {
		t.Fatalf("Referer = %q", v)
	}
	if v := got.Header["X-Api-Key"]; v != "secret123" {
		t.Fatalf("X-Api-Key = %q", v)
	}
	if v := got.Header["Cookie"]; v != "a=1; b=2" {
		t.Fatalf("Cookie = %q", v)
	}
	if v := got.Header["Authorization"]; v != "Bearer tk" {
		t.Fatalf("Authorization = %q (canonical 键应归并)", v)
	}
}

func TestBuildTaskOptsIndependentKeyWinsOverArray(t *testing.T) {
	// 独立键与数组同键时独立键优先：header 数组携带伪造 UA/Referer，
	// user-agent/referer 独立键必须覆盖。
	got := buildTaskOpts("GoodUA/1.0", "https://good.example/", []string{
		"User-Agent: EvilUA/9.9",
		"Referer: https://evil.example/",
		"X-Keep: yes",
	})
	if got.Header["User-Agent"] != "GoodUA/1.0" {
		t.Fatalf("User-Agent = %q, want 独立键覆盖", got.Header["User-Agent"])
	}
	if got.Header["Referer"] != "https://good.example/" {
		t.Fatalf("Referer = %q, want 独立键覆盖", got.Header["Referer"])
	}
	if got.Header["X-Keep"] != "yes" {
		t.Fatalf("X-Keep = %q, 数组其余键保留", got.Header["X-Keep"])
	}
}

func TestBuildTaskOptsInvalidEntriesIgnored(t *testing.T) {
	// 非法宽松忽略：无冒号项 / 空键项 / 空白 UA / 非法 MIME 键名
	got := buildTaskOpts("   ", "", []string{
		"no-colon-here",
		": value-without-key",
		"X-Valid: ok",
		"   :   ",
	})
	if got.Header["X-Valid"] != "ok" {
		t.Fatalf("X-Valid = %q", got.Header["X-Valid"])
	}
	if _, ok := got.Header["User-Agent"]; ok {
		t.Fatal("空白 UA 应被忽略")
	}
	if _, ok := got.Header["Referer"]; ok {
		t.Fatal("空 Referer 应被忽略")
	}
	if len(got.Header) != 1 {
		t.Fatalf("仅合法键应保留, got %v", got.Header)
	}
}

func TestBuildTaskOptsEmptyIsZeroBehavior(t *testing.T) {
	// 不带任何键 = 零值 TaskOpts（Header nil）→ 调用链零行为（AriaNg 兼容根基）。
	if got := buildTaskOpts("", "", nil); got.Header != nil {
		t.Fatalf("empty opts should yield nil Header, got %v", got.Header)
	}
	if got := buildTaskOpts("", "", []string{"bad"}); got.Header != nil {
		t.Fatalf("all-invalid opts should yield nil Header, got %v", got.Header)
	}
}

// 终审新增：非法头名 / 含换行的头值必须宽松丢弃（与 net/http 传输层同一
// 口径 httpguts）——这类头会让每个请求都在 net/http 层整体报错（invalid
// header field name/value），任务探测全败且真实原因被
// "probe failed on all N uri(s)" 掩盖。行尾换行（粘贴的 "K: V\r\n"）裁剪后保留。
func TestBuildTaskOptsDropsIllegalHeaderNameOrValue(t *testing.T) {
	got := buildTaskOpts("UA\r\nX-Inject: 1", "https://r.example/\r\n", []string{
		"Bad Key: x",             // 头名含空格
		"X-NL: a\r\nInjected: 1", // 头值内换行（头注入形态）
		"X-CTL: \x01",            // 控制字节
		"X-Trail: v\r\n",         // 行尾 CRLF：裁剪后合法保留
		"",                       // 空项
		"X-Keep: yes",
	})
	if got.Header["X-Trail"] != "v" || got.Header["X-Keep"] != "yes" {
		t.Fatalf("合法项被误丢: %v", got.Header)
	}
	for _, k := range []string{"Bad Key", "X-NL", "X-CTL", "Injected", "User-Agent"} {
		if _, ok := got.Header[k]; ok {
			t.Fatalf("非法项 %q 未被丢弃: %v", k, got.Header)
		}
	}
	if len(got.Header) != 3 { // X-Trail / X-Keep / Referer
		t.Fatalf("残留非法项: %v", got.Header)
	}
	// 独立键 user-agent 含换行 → 丢弃后走缺省命名 UA（零行为路径）。
	if z := buildTaskOpts("Evil\r\nX-Inject: 1", "", nil); z.Header != nil {
		t.Fatalf("illegal user-agent should yield nil Header (default UA path), got %v", z.Header)
	}
}

// ---- 验收⑤：OpenList 场景模拟（防盗链直链 403 → 携带 Referer 后 200）----

// antiLeechFixture 模拟网盘防盗链直链：Referer 不匹配 → 403；匹配 → 200 + 固定
// 内容。所有请求（识别探测/引擎探测/分片）都过同一闸门，任一环节缺 Referer
// 任务即失败——端到端断言「每一跳」都带了任务头。
type antiLeechFixture struct {
	srv      *httptest.Server
	mu       sync.Mutex
	referers map[string][]string // path → 收到的 Referer 序列
}

func newAntiLeechFixture(t *testing.T) *antiLeechFixture {
	t.Helper()
	f := &antiLeechFixture{referers: map[string][]string{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.referers[r.URL.Path] = append(f.referers[r.URL.Path], r.Header.Get("Referer"))
		f.mu.Unlock()
		// OpenList 302 直链典型形态：Referer 必须是站点自身
		if r.Header.Get("Referer") != "https://pan.example.com/" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Accept-Ranges", "bytes")
		w.Write([]byte("PAN-DIRECT-LINK-PAYLOAD"))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func TestAddUriWithRefererDownloadsAntiLeechDirectLink(t *testing.T) {
	s, sched, dir := newTestServer(t)
	f := newAntiLeechFixture(t)

	// 带 referer 的 addUri（OpenList 场景）：识别探测 → 引擎探测 → 分片全链路
	resp := call(t, s, "aria2.addUri", []string{f.srv.URL + "/file.bin"},
		map[string]any{
			"dir":         dir,
			"out":         "file.bin",
			"referer":     "https://pan.example.com/",
			"xd-conflict": "overwrite",
		})
	if resp.Error != nil {
		t.Fatalf("addUri err = %v", resp.Error)
	}
	tk := waitTaskDone(t, sched, fmt.Sprint(resp.Result))
	if tk.State != scheduler.StateDone {
		t.Fatalf("携带 Referer 后应为 200（done）, got %s err=%s", tk.State, tk.ErrMsg)
	}
	b, err := os.ReadFile(filepath.Join(dir, tk.Out))
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "PAN-DIRECT-LINK-PAYLOAD" {
		t.Fatalf("payload = %q", b)
	}
	// 每一跳（识别探测/引擎探测/分片）都携带 Referer
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.referers) == 0 {
		t.Fatal("server received no requests")
	}
	for path, refs := range f.referers {
		for i, ref := range refs {
			if ref != "https://pan.example.com/" {
				t.Fatalf("request %s #%d 缺 Referer（got %q）——任务头未注入全链路", path, i, ref)
			}
		}
	}
}

func TestAddUriWithoutRefererBlocked(t *testing.T) {
	// 对照组：同一防盗链端点，不带 referer → 引擎探测遇 403 判终局错误（P0-PROBE-20261210，
	// 此前被误判为 0 字节 done）——断言：任务失败、错误信息含 probe、防盗链内容未落盘。
	s, sched, dir := newTestServer(t)
	f := newAntiLeechFixture(t)

	resp := call(t, s, "aria2.addUri", []string{f.srv.URL + "/file.bin"},
		map[string]any{"dir": dir, "out": "file.bin", "xd-conflict": "overwrite"})
	if resp.Error != nil {
		t.Fatalf("addUri err = %v", resp.Error)
	}
	tk := waitTaskDone(t, sched, fmt.Sprint(resp.Result))
	// P0-PROBE-20261210（D6）：探测遇 403 等非 2xx 现为失败态（此前被误判 0/0 完成），
	// 断言：任务失败且错误可见（含状态码），防盗链内容未落盘。
	if tk.State != scheduler.StateError {
		t.Fatalf("want error state, got %s err=%s", tk.State, tk.ErrMsg)
	}
	if !strings.Contains(tk.ErrMsg, "probe") {
		t.Fatalf("error message should mention probe, got %q", tk.ErrMsg)
	}
	b, err := os.ReadFile(filepath.Join(dir, tk.Out))
	if err == nil && len(b) > 0 {
		t.Fatalf("无 Referer 却下载到内容（%d 字节）——防盗链闸门失效", len(b))
	}
}

// ---- 验收④：AriaNg 兼容回归（不带 header 走原路径）----

func TestAddUriWithoutHeadersOriginalPath(t *testing.T) {
	s, sched, dir := newTestServer(t)
	payload := strings.Repeat("PLAIN", 64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 原路径回归：请求头不含任何任务级自定义头（Go 默认 UA）
		if r.Header.Get("X-Task-Header") != "" {
			t.Errorf("不应携带任务头, got X-Task-Header=%q", r.Header.Get("X-Task-Header"))
		}
		w.Write([]byte(payload))
	}))
	t.Cleanup(srv.Close)

	// opts 只有 dir/out/xd-conflict（AriaNg 典型形态），无三键
	resp := call(t, s, "aria2.addUri", []string{srv.URL + "/plain.bin"},
		map[string]any{"dir": dir, "out": "plain.bin", "xd-conflict": "overwrite"})
	if resp.Error != nil {
		t.Fatalf("addUri err = %v", resp.Error)
	}
	tk := waitTaskDone(t, sched, fmt.Sprint(resp.Result))
	if tk.State != scheduler.StateDone {
		t.Fatalf("task state = %s err=%s", tk.State, tk.ErrMsg)
	}
	if tk.Header != nil {
		t.Fatalf("无 header 任务 Task.Header 应为 nil, got %v", tk.Header)
	}
}

// gatedKeyServer：仅当 X-Api-Key 命中时回 200（否则 403），并记录每个请求
// 实际收到的 X-Api-Key。读值经 mu 同步——handler goroutine 写、测试 goroutine
// 读，裸变量在 -race 下是数据竞争（终审修正：原实现裸写裸读）。
type gatedKeyServer struct {
	srv  *httptest.Server
	mu   sync.Mutex
	seen []string
}

func newGatedKeyServer(t *testing.T, wantKey string) *gatedKeyServer {
	t.Helper()
	g := &gatedKeyServer{}
	g.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get("X-Api-Key")
		g.mu.Lock()
		g.seen = append(g.seen, got)
		g.mu.Unlock()
		if got != wantKey {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Write([]byte("OK"))
	}))
	t.Cleanup(g.srv.Close)
	return g
}

func (g *gatedKeyServer) lastSeen() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.seen) == 0 {
		return ""
	}
	return g.seen[len(g.seen)-1]
}

// header 数组形态（aria2 原生 --header 多值）端到端：自定义键真正落到请求。
func TestAddUriHeaderArrayEndToEnd(t *testing.T) {
	s, sched, dir := newTestServer(t)
	srv := newGatedKeyServer(t, "secret123")

	resp := call(t, s, "aria2.addUri", []string{srv.srv.URL + "/api.bin"},
		map[string]any{
			"dir":         dir,
			"out":         "api.bin",
			"header":      []string{"X-Api-Key: secret123"},
			"xd-conflict": "overwrite",
		})
	if resp.Error != nil {
		t.Fatalf("addUri err = %v", resp.Error)
	}
	tk := waitTaskDone(t, sched, fmt.Sprint(resp.Result))
	if tk.State != scheduler.StateDone {
		t.Fatalf("header 数组任务应成功, got %s err=%s", tk.State, tk.ErrMsg)
	}
	if got := srv.lastSeen(); got != "secret123" {
		t.Fatalf("分片请求 X-Api-Key = %q", got)
	}
}

// 终审新增：header 数组混入非法项（头名含空格）时任务仍可完成——非法项被
// 宽松丢弃，其余头照常落请求。修正前：非法头名让每个请求都在 net/http 层
// 报错，任务以 "probe failed on all 1 uri(s)" 失败且真实原因被掩盖。
func TestAddUriIllegalHeaderItemDroppedNotFatal(t *testing.T) {
	s, sched, dir := newTestServer(t)
	srv := newGatedKeyServer(t, "secret123")

	resp := call(t, s, "aria2.addUri", []string{srv.srv.URL + "/api.bin"},
		map[string]any{
			"dir":         dir,
			"out":         "api.bin",
			"header":      []string{"Bad Key: x", "X-Api-Key: secret123"},
			"xd-conflict": "overwrite",
		})
	if resp.Error != nil {
		t.Fatalf("addUri err = %v", resp.Error)
	}
	tk := waitTaskDone(t, sched, fmt.Sprint(resp.Result))
	if tk.State != scheduler.StateDone {
		t.Fatalf("非法 header 项应被丢弃而非拖垮任务, got %s err=%s", tk.State, tk.ErrMsg)
	}
	if _, ok := tk.Header["Bad Key"]; ok {
		t.Fatalf("非法头名未被丢弃: %v", tk.Header)
	}
	if got := srv.lastSeen(); got != "secret123" {
		t.Fatalf("分片请求 X-Api-Key = %q", got)
	}
}
