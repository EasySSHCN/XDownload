package mcp

// tools_out_test.go —— R-20261207-008 ⑤ create_task 增强回归线：
// header/out 真实透传到 AddURIOpts（此前 header 受理不生效）、out 参数
// 纯文件名白名单校验（防 ../ 越目录）。

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// TestCreateTaskHeaderAndOutPassedThrough header 与 out 透传到任务：
// pause=true 只创建不启动（无网络流量），直接断言调度器侧任务字段。
func TestCreateTaskHeaderAndOutPassedThrough(t *testing.T) {
	sched, _, cs := newTestServer(t)
	out := callTool(t, cs, "create_task", map[string]any{
		"uri":   "http://example.invalid/movie/file.bin",
		"out":   "movie.mp4",
		"dir":   t.TempDir(),
		"pause": true,
		"header": map[string]string{
			"Referer": "https://ref.example/page",
			"Cookie":  "sid=abc",
		},
	})
	var created createTaskOut
	if err := json.Unmarshal(out, &created); err != nil {
		t.Fatalf("解码 create_task 输出: %v (%s)", err, string(out))
	}
	tk := sched.Get(created.GID)
	if tk == nil {
		t.Fatalf("任务 %s 不存在", created.GID)
	}
	if tk.Out != "movie.mp4" {
		t.Fatalf("out 未透传到任务: got %q want %q", tk.Out, "movie.mp4")
	}
	if tk.Header["Referer"] != "https://ref.example/page" || tk.Header["Cookie"] != "sid=abc" {
		t.Fatalf("header 未透传到任务级请求头（此前受理不生效缺陷复现）: %+v", tk.Header)
	}
}

// TestCreateTaskOutValidation out 白名单：纯文件名放行；路径分隔符/盘符/
// 父目录分量/Windows 保留设备名/末尾点空格一律拒绝（Agent 直连面防 out
// 越下载目录写文件；out=NUL 会静默丢数据、COM1 写串口——加固⑤回归线）。
func TestCreateTaskOutValidation(t *testing.T) {
	_, _, cs := newTestServer(t)
	for _, bad := range []string{
		"../evil.exe",  // 父目录穿越
		"a/b.mp4",      // 正斜杠
		`a\b.mp4`,      // 反斜杠
		"/abs/x.mp4",   // 绝对路径
		`C:\tmp\x.mp4`, // 盘符路径
		"C:x.mp4",      // 盘符相对
		"..",           // 父目录分量本身
		"CON",          // Windows 保留设备名（加固⑤）
		"NUL",          // 同上（out=NUL 静默丢数据）
		"con.txt",      // 保留名带扩展名形态（Win32 按首点前主名判定）
		"Com1",         // 大小写不敏感
		"LPT3.log",     // LPT 系保留名
		"x.mp4.",       // 末尾点（Win32 剥离语义改写落盘名）
		"x.mp4 ",       // 末尾空格（同上）
	} {
		msg := callToolErr(t, cs, "create_task", map[string]any{
			"uri": "http://example.invalid/f.bin", "out": bad, "pause": true})
		if !strings.Contains(msg, "非法输出文件名") {
			t.Fatalf("out=%q 应被拒绝，得到: %s", bad, msg)
		}
	}
	// 合法纯文件名放行（example.invalid 不产生真实流量；pause 只建不启）
	out := callTool(t, cs, "create_task", map[string]any{
		"uri": "http://example.invalid/f.bin", "out": "合法-中文名.mp4", "pause": true})
	var created createTaskOut
	if err := json.Unmarshal(out, &created); err != nil {
		t.Fatalf("合法 out 应放行: %v (%s)", err, string(out))
	}
}

// TestValidateOutUnit validateOut 纯函数边界（空串合法=由服务端推导）。
func TestValidateOutUnit(t *testing.T) {
	if err := validateOut(""); err != nil {
		t.Fatalf("空 out 应合法（推导默认名）: %v", err)
	}
	for _, bad := range []string{"..", ".", "x/y", `x\y`, "C:x", "/x",
		"CON", "NUL", "nul.txt", "COM9", "lpt1.bar", "name.", "name "} {
		if err := validateOut(bad); err == nil {
			t.Fatalf("validateOut(%q) 应拒绝", bad)
		}
	}
	for _, ok := range []string{"movie.mp4", "中文 v2.zip", "a.b.c.bin", "conmovie.mp4", ".hidden"} {
		if err := validateOut(ok); err != nil {
			t.Fatalf("validateOut(%q) 应放行: %v", ok, err)
		}
	}
}

// TestCreateTaskHeaderReachesDownloadRequest 端到端（终审 R-20261207-008）：
// MCP create_task 的 header 经 AddURIOpts → 任务级请求头 → 真实下载请求——
// 探测与分片的每一跳都必须带上自定义头（只断言 Task.Header 字段不够，
// 字段在而请求不带同样是"受理不生效"）。
func TestCreateTaskHeaderReachesDownloadRequest(t *testing.T) {
	_, _, cs := newTestServer(t)
	data := bytes.Repeat([]byte("x"), 64*1024)
	var mu sync.Mutex
	var seen []http.Header
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Clone())
		mu.Unlock()
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		_, _ = w.Write(data)
	}))
	defer ts.Close()

	want := map[string]string{
		"Referer":    "https://ref.example/page",
		"Cookie":     "sid=abc",
		"User-Agent": "MCP-UA/1.0",
	}
	out := callTool(t, cs, "create_task", map[string]any{
		"uri": ts.URL + "/f.bin", "dir": t.TempDir(), "out": "hdr.bin", "header": want,
	})
	var created createTaskOut
	if err := json.Unmarshal(out, &created); err != nil {
		t.Fatalf("解码 create_task 输出: %v (%s)", err, string(out))
	}
	waitTaskState(t, cs, created.GID, "done")

	mu.Lock()
	reqs := append([]http.Header(nil), seen...)
	mu.Unlock()
	if len(reqs) == 0 {
		t.Fatal("下载已 done 但服务端未收到任何请求")
	}
	for i, h := range reqs {
		for k, v := range want {
			if got := h.Get(k); got != v {
				t.Fatalf("第 %d 个请求的头 %s = %q, want %q（header 未真实透传到下载请求）", i, k, got, v)
			}
		}
	}
}

// TestValidateHeaderMatchesTransport 校验口径与 net/http 传输层同源
// （httpguts）：私有副本此前只拒 CR/LF/NUL，值含 \x01/\x7f 等控制字符会
// 放行，任务在 net/http 层整体报错并被 probe failed 掩盖。TAB 与非 ASCII
// 字节（obs-text）传输层接受，校验也必须放行。
func TestValidateHeaderMatchesTransport(t *testing.T) {
	_, _, cs := newTestServer(t)
	for _, v := range []string{"v\x01", "v\x7f", "v\r\nX-Evil: 2", "v\x00"} {
		msg := callToolErr(t, cs, "create_task", map[string]any{
			"uri": "http://example.invalid/f.bin", "header": map[string]string{"X-Custom": v}})
		if !strings.Contains(msg, "X-Custom") || !strings.Contains(msg, "非法") {
			t.Fatalf("值 %q 含传输层拒绝的控制字符，应被拒绝，得到: %s", v, msg)
		}
	}
	for _, v := range []string{"a\tb", "café", "中文 值", ""} {
		if err := validateHeader(map[string]string{"X-Custom": v}); err != nil {
			t.Fatalf("传输层接受的值 %q 被误拒: %v", v, err)
		}
	}
}
