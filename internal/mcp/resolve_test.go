package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

// ---------- probeResource 各路径 ----------

func TestResolveBasicHead(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead {
			t.Errorf("应先 HEAD，得到 %s", r.Method)
		}
		w.Header().Set("Content-Length", "12345")
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Disposition", `attachment; filename="setup pack.zip"`)
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	out := probeResource(context.Background(), ts.URL+"/a/b/setup%20pack.zip", resolveHTTPClient())
	if !out.OK {
		t.Fatalf("应成功: %+v", out)
	}
	if out.Size != 12345 || !out.SizeKnown {
		t.Errorf("大小解析不符: %+v", out)
	}
	if out.Filename != "setup pack.zip" {
		t.Errorf("文件名解析不符: %q", out.Filename)
	}
	if !out.AcceptRanges || out.ContentType != "application/zip" || out.Status != 200 {
		t.Errorf("头字段解析不符: %+v", out)
	}
}

func TestResolveRFC5987Filename(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "10")
		// filename*=UTF-8''%E4%B8%AD%E6%96%87.bin 优先于 filename="fallback.bin"
		w.Header().Set("Content-Disposition", `attachment; filename="fallback.bin"; filename*=UTF-8''%E4%B8%AD%E6%96%87.bin`)
	}))
	defer ts.Close()
	out := probeResource(context.Background(), ts.URL+"/x", resolveHTTPClient())
	if out.Filename != "中文.bin" {
		t.Fatalf("RFC5987 文件名应优先且解码: %q", out.Filename)
	}
}

func TestResolveHeadRejectedFallsBackToRangeGET(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if cr := r.Header.Get("Range"); cr != "bytes=0-0" {
			t.Errorf("回退 GET 应带 bytes=0-0，得到 %q", cr)
		}
		w.Header().Set("Content-Range", "bytes 0-0/999999")
		w.WriteHeader(http.StatusPartialContent)
	}))
	defer ts.Close()
	out := probeResource(context.Background(), ts.URL+"/f", resolveHTTPClient())
	if !out.OK || out.Size != 999999 || out.Status != 206 {
		t.Fatalf("405→GET Range 回退失败: %+v", out)
	}
}

func TestResolveChunkedNoSize(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK) // 无 Content-Length
		// 显式 Flush 提交响应头：强制 chunked（否则 httptest 对小响应自动补
		// Content-Length，测试前提失效）。
		w.(http.Flusher).Flush()
		_, _ = w.Write([]byte("chunked body"))
	}))
	defer ts.Close()
	out := probeResource(context.Background(), ts.URL+"/f", resolveHTTPClient())
	if !out.OK {
		t.Fatalf("无 Content-Length 不应失败: %+v", out)
	}
	if out.SizeKnown {
		t.Fatalf("未知大小应 sizeKnown=false: %+v", out)
	}
	if out.Filename != "f" {
		t.Fatalf("回退文件名应为 URL basename: %q", out.Filename)
	}
}

func TestResolveHTTPError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "gone", http.StatusNotFound)
	}))
	defer ts.Close()
	out := probeResource(context.Background(), ts.URL+"/f", resolveHTTPClient())
	if out.OK {
		t.Fatalf("404 不应 ok: %+v", out)
	}
	if !strings.Contains(out.Error, "404") {
		t.Fatalf("错误消息应含状态码: %q", out.Error)
	}
}

func TestResolveUnreachable(t *testing.T) {
	// 占用后立刻关闭的端口 → 连接必然失败
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := ts.URL
	ts.Close()
	out := probeResource(context.Background(), url+"/f", resolveHTTPClient())
	if out.OK {
		t.Fatalf("不可达不应 ok: %+v", out)
	}
	if !strings.Contains(out.Error, "探测失败") {
		t.Fatalf("错误消息应明确: %q", out.Error)
	}
}

// ---------- 单元：文件名/Content-Range 解析 ----------

func TestParseFilename(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{`attachment; filename="a.zip"`, "a.zip"},
		{`attachment; filename=b.zip`, "b.zip"},
		{`attachment; filename*=UTF-8''%E5%90%8D%E7%A7%B0.tar.gz`, "名称.tar.gz"},
		{`attachment; filename="dir\\evil.exe"`, "evil.exe"}, // 剥路径
		{`attachment; filename=".."`, ""},                    // 点名剥空
		{`attachment`, ""},
	}
	for _, c := range cases {
		if got := parseFilename(c.in); got != c.want {
			t.Errorf("parseFilename(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	// 长文件名按 rune 截断：不得切在多字节字符中间（终审回归线）。
	long := `attachment; filename="` + strings.Repeat("中", 250) + `.zip"`
	got := parseFilename(long)
	if got != strings.Repeat("中", 200) || !utf8.ValidString(got) {
		t.Fatalf("超长多字节文件名截断不符: runes=%d valid=%v", len([]rune(got)), utf8.ValidString(got))
	}
	// 畸形头（mime 解析失败）走手工拆分兜底：filename* 仍优先于 filename，
	// 且参数值截到自身边界（后续参数不得混进文件名）。
	if got := parseFilename(`attachment; filename="fallback.zip"; filename*=UTF-8''%E4%B8%AD.bin; =bad`); got != "中.bin" {
		t.Fatalf("畸形头手工兜底 filename* = %q, want 中.bin", got)
	}
	if got := parseFilename(`attachment; filename="fallback.zip"; size=1; =bad`); got != "fallback.zip" {
		t.Fatalf("畸形头手工兜底 filename = %q, want fallback.zip", got)
	}
}

// TestResolveHTTPClientShared 探测客户端为进程级共享实例：连接池跨调用复用，
// 不随每次 resolve_task 新建 Transport（终审回归线：资源释放）。
func TestResolveHTTPClientShared(t *testing.T) {
	if resolveHTTPClient() != resolveHTTPClient() {
		t.Fatal("resolveHTTPClient 必须返回同一共享实例")
	}
}

func TestParseContentRangeTotal(t *testing.T) {
	cases := []struct {
		in   string
		want int64
		ok   bool
	}{
		{"bytes 0-0/12345", 12345, true},
		{"bytes 5-6/*", 0, false},
		{"", 0, false},
		{"garbage", 0, false},
		{"bytes 0-0/", 0, false},
	}
	for _, c := range cases {
		got, ok := parseContentRangeTotal(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("parseContentRangeTotal(%q) = (%d,%v), want (%d,%v)", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestPathContained(t *testing.T) {
	if pathContained(`C:\dl`, `C:\dl\out.bin`) != true {
		t.Fatalf("目录内应通过")
	}
	if pathContained(`C:\dl`, `C:\dl`) != false {
		t.Fatalf("等于目录本身不通过")
	}
	if pathContained(`C:\dl`, `C:\dl\..\secret.bin`) != false {
		t.Fatalf(".. 越界应拦截")
	}
	if pathContained(`C:\dl`, `C:\other\out.bin`) != false {
		t.Fatalf("外部路径应拦截")
	}
}

// resolve_task 全链路（走 MCP 工具面）核对大小回传。
func TestResolveTaskViaMCP(t *testing.T) {
	_, _, cs := newTestServer(t)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(4321))
		w.Header().Set("Content-Disposition", `attachment; filename="movie.mkv"`)
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	out := callTool(t, cs, "resolve_task", map[string]any{"uri": ts.URL + "/movie.mkv"})
	var res resolveTaskOut
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("解码 resolve_task: %v (%s)", err, string(out))
	}
	if !res.OK || res.Size != 4321 || res.Filename != "movie.mkv" {
		t.Fatalf("resolve 输出不符: %+v", res)
	}
}
