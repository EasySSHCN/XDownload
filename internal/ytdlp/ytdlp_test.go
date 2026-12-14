package ytdlp

// ytdlp_test.go 覆盖 R-20261205-015 解析桥接的纯离线行为：
// 所有进程执行都换成注入执行器返回预制 JSON，**不联网、不起子进程**。

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeRunner 记录每次调用的参数，并按调用序号返回预制结果。
type fakeRunner struct {
	calls [][]string
	fn    func(call int, args []string) ([]byte, []byte, error)
}

func (f *fakeRunner) run(_ context.Context, _ string, args ...string) ([]byte, []byte, error) {
	f.calls = append(f.calls, args)
	return f.fn(len(f.calls)-1, args)
}

// newTestResolver 构造带临时数据目录的 Resolver（Opts 回调返回固定快照）。
// 预置一个 tools/yt-dlp.exe 占位文件，让 Locate() 走「内置工具目录」分支——
// 占位文件永不被执行（Run 全程注入），测试因此完全离线。
func newTestResolver(t *testing.T, o Options) *Resolver {
	t.Helper()
	dir := t.TempDir()
	stub := ToolPath(dir)
	if err := os.MkdirAll(filepath.Dir(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stub, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	return New(dir, func() Options { return o }, nil)
}

func argsContain(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

// ---- ① 域名白名单矩阵 ----

func TestMatchVideoHosts(t *testing.T) {
	yes := []string{
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ",
		"https://youtu.be/dQw4w9WgXcQ",
		"https://m.youtube.com/watch?v=abc",
		"https://youtube-nocookie.com/embed/abc",
		"https://www.youtube-nocookie.com/embed/abc",
		"https://www.bilibili.com/video/BV1xx411c7mD",
		"https://b23.tv/abcd1234",
		"https://vimeo.com/123456789",
		"https://www.dailymotion.com/video/x8abc",
		"https://www.twitch.tv/videos/123456",
		"https://www.nicovideo.jp/watch/sm9",
		"https://x.com/someone/status/1",
		"https://twitter.com/someone/status/1",
		"https://www.instagram.com/reel/abc",
		"https://www.tiktok.com/@user/video/1",
		"https://www.facebook.com/watch/?v=1",
		"https://soundcloud.com/artist/track",
		"https://v.youku.com/v_show/id_X.html",
		"https://www.iqiyi.com/v_19.html",
		"https://www.douyin.com/video/1",
		"https://www.kuaishou.com/short-video/1",
		"https://www.acfun.cn/v/ac1",
		"https://www.ted.com/talks/x",
		"https://archive.org/details/x",
		"HTTPS://WWW.YOUTUBE.COM/watch?v=abc", // 大小写不敏感
		"http://youtube.com:8080/watch?v=abc", // 带端口
	}
	for _, u := range yes {
		if !Match(u) {
			t.Errorf("Match(%q) = false, want true", u)
		}
	}

	no := []string{
		"",
		"   ",
		"not a url at all",
		"ftp://youtube.com/watch?v=1",   // 非 http(s)
		"file:///c:/videos/youtube.com", // 非 http(s)
		"https://example.com/video.mp4",
		"https://notyoutube.com/watch?v=1",       // 不是标签边界后缀
		"https://youtube.com.evil.com/watch?v=1", // 前缀伪装
		"https://evil.com/?u=youtube.com",
		"magnet:?xt=urn:btih:abcdef",
		"https://github.com/xdownload/xdownload",
	}
	for _, u := range no {
		if Match(u) {
			t.Errorf("Match(%q) = true, want false", u)
		}
	}
}

// ---- ② 文件名净化 ----

func TestSafeName(t *testing.T) {
	cases := []struct{ title, ext, want string }{
		{`a/b\c:d*e?f"g<h>i|j`, "mp4", "a_b_c_d_e_f_g_h_i_j.mp4"},
		{"  video   title.  ", "mp4", "video title.mp4"}, // 首尾空格与点、连续空格压缩
		{"tab\there\x01ctl", "mp4", "tab_here_ctl.mp4"},  // 控制字符 → _
		{"", "mp4", "video.mp4"},
		{"...", "mp4", "video.mp4"},
		{"title", "", "title"}, // 无 ext
		{"title", ".mkv", "title.mkv"},
		// REVIEW-FIX-20261211（安全）：ext 为不可信外部输出，路径分隔符必须被剥离，
		// 不能拼出 "mp4/../../x" 这类逃逸下载目录的文件名。
		{"title", "mp4/../../evil", "title"}, // 分隔符剥离后超长 → 不拼扩展名
		{"title", `..\..\evil`, "title.evil"},
		{"title", "MP4", "title.mp4"},
		{"title", "123456789", "title"}, // 超长 ext 丢弃
		{"title", "", "title"},          // 空 ext
		{strings.Repeat("长", 200), "mp4", strings.Repeat("长", 120) + ".mp4"},
	}
	for _, c := range cases {
		if got := SafeName(c.title, c.ext); got != c.want {
			t.Errorf("SafeName(%q,%q) = %q, want %q", c.title, c.ext, got, c.want)
		}
	}
}

// ---- ③ 单视频：formats 选流 + headers 过滤 ----

func TestResolvePicksMuxedStreamAndHeaders(t *testing.T) {
	fake := &fakeRunner{fn: func(int, []string) ([]byte, []byte, error) {
		return []byte(`{
		  "_type":"video","id":"abc","title":"Clip: A/B","ext":"mp4",
		  "http_headers":{"user-agent":"Mozilla/5.0","Referer":"https://www.youtube.com/","X-Trace":"drop-me"},
		  "formats":[
		    {"format_id":"137","url":"https://cdn.example/137.mp4","ext":"mp4","vcodec":"avc1","acodec":"none","tbr":4000,"height":1080},
		    {"format_id":"18","url":"https://cdn.example/18.mp4","ext":"mp4","vcodec":"avc1","acodec":"mp4a","tbr":800,"height":360},
		    {"format_id":"22","url":"https://cdn.example/22.mp4","ext":"mp4","vcodec":"avc1","acodec":"mp4a","tbr":1500,"height":720},
		    {"format_id":"140","url":"https://cdn.example/140.m4a","ext":"m4a","vcodec":"none","acodec":"mp4a","tbr":128}
		  ]}`), nil, nil
	}}
	r := newTestResolver(t, Options{Enabled: true})
	r.Run = fake.run

	ms, handled, err := r.Resolve(context.Background(), "https://www.youtube.com/watch?v=abc")
	if err != nil || !handled {
		t.Fatalf("handled=%v err=%v", handled, err)
	}
	if len(ms) != 1 {
		t.Fatalf("len(ms) = %d, want 1", len(ms))
	}
	m := ms[0]
	// 音视频同体里 tbr 最高的 22.mp4（137 是纯视频流、140 是纯音频流，均被排除）
	if m.URL != "https://cdn.example/22.mp4" {
		t.Errorf("URL = %q, want 22.mp4", m.URL)
	}
	if m.Ext != "mp4" {
		t.Errorf("Ext = %q, want mp4", m.Ext)
	}
	if m.Title != "Clip: A/B" {
		t.Errorf("Title = %q", m.Title)
	}
	if m.Headers["User-Agent"] != "Mozilla/5.0" {
		t.Errorf("User-Agent = %q", m.Headers["User-Agent"])
	}
	if m.Headers["Referer"] != "https://www.youtube.com/" {
		t.Errorf("Referer = %q", m.Headers["Referer"])
	}
	if _, ok := m.Headers["X-Trace"]; ok {
		t.Errorf("X-Trace 应被丢弃, got %v", m.Headers)
	}
}

// 顶层 url 优先于 formats 选流。
func TestResolveTopLevelURLPreferred(t *testing.T) {
	fake := &fakeRunner{fn: func(int, []string) ([]byte, []byte, error) {
		return []byte(`{"_type":"video","title":"T","url":"https://cdn.example/direct.mp4",
		  "formats":[{"url":"https://cdn.example/best.mp4","vcodec":"avc1","acodec":"mp4a","tbr":9000}]}`), nil, nil
	}}
	r := newTestResolver(t, Options{Enabled: true})
	r.Run = fake.run
	ms, _, err := r.Resolve(context.Background(), "https://youtu.be/x")
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 1 || ms[0].URL != "https://cdn.example/direct.mp4" {
		t.Fatalf("got %+v, want direct.mp4", ms)
	}
	// ext 缺省 → 从 URL 路径猜
	if ms[0].Ext != "mp4" {
		t.Errorf("Ext = %q, want mp4 (guessed)", ms[0].Ext)
	}
}

// 执行参数顺序固定，且非播放列表用 --no-playlist。
func TestResolveArgsOrder(t *testing.T) {
	fake := &fakeRunner{fn: func(int, []string) ([]byte, []byte, error) {
		return []byte(`{"url":"https://cdn.example/a.mp4","ext":"mp4","title":"a"}`), nil, nil
	}}
	r := newTestResolver(t, Options{Enabled: true})
	r.Run = fake.run
	if _, _, err := r.Resolve(context.Background(), "https://youtu.be/xyz"); err != nil {
		t.Fatal(err)
	}
	want := []string{"-J", "--no-warnings", "--no-progress", "--ignore-config", "-f", "b", "--no-playlist", "https://youtu.be/xyz"}
	got := fake.calls[0]
	if len(got) != len(want) {
		t.Fatalf("args = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("args[%d] = %q, want %q (full: %v)", i, got[i], want[i], got)
		}
	}
}

// stdout 混入进度噪音时仍能抠出 JSON。
func TestResolveToleratesNoise(t *testing.T) {
	fake := &fakeRunner{fn: func(int, []string) ([]byte, []byte, error) {
		return []byte("[youtube] Extracting\nprogress 12%\n{\"url\":\"https://cdn.example/n.mp4\"}\r\ntrailing junk\n"), nil, nil
	}}
	r := newTestResolver(t, Options{Enabled: true})
	r.Run = fake.run
	ms, _, err := r.Resolve(context.Background(), "https://youtu.be/n")
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 1 || ms[0].URL != "https://cdn.example/n.mp4" {
		t.Fatalf("got %+v", ms)
	}
	if !strings.HasPrefix(ms[0].Title, "video-") { // title 缺省 → video-<ts>
		t.Errorf("Title = %q, want video-<timestamp>", ms[0].Title)
	}
}

// ---- ④ 播放列表 ----

// flat 枚举：条目自带 formats → 本地选流，不再起进程；条数按 MaxPlaylistItems 截断。
func TestResolvePlaylistFlatCap(t *testing.T) {
	entry := func(id string) string {
		return `{"_type":"url","id":"` + id + `","title":"Ep ` + id + `","url":"https://www.youtube.com/watch?v=` + id + `",
		  "formats":[{"url":"https://cdn.example/` + id + `.mp4","ext":"mp4","vcodec":"avc1","acodec":"mp4a","tbr":900}]}`
	}
	body := `{"_type":"playlist","id":"PL1","title":"Mix","entries":[` +
		entry("e1") + "," + entry("e2") + "," + entry("e3") + `]}`
	fake := &fakeRunner{fn: func(int, []string) ([]byte, []byte, error) {
		return []byte(body), nil, nil
	}}
	r := newTestResolver(t, Options{Enabled: true, Playlist: true, MaxPlaylistItems: 2})
	r.Run = fake.run

	ms, _, err := r.Resolve(context.Background(), "https://www.youtube.com/playlist?list=PL1")
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 2 {
		t.Fatalf("len(ms) = %d, want 2 (上限截断)", len(ms))
	}
	if ms[0].URL != "https://cdn.example/e1.mp4" || ms[1].URL != "https://cdn.example/e2.mp4" {
		t.Fatalf("got %+v", ms)
	}
	if len(fake.calls) != 1 {
		t.Fatalf("起进程 %d 次, want 1（flat 条目应本地选流）", len(fake.calls))
	}
	if !argsContain(fake.calls[0], "--flat-playlist") || argsContain(fake.calls[0], "--no-playlist") {
		t.Fatalf("顶层应 --flat-playlist: %v", fake.calls[0])
	}
}

// 条目无 formats → 逐条再解析一次（--no-playlist）拿直链，顺序执行。
func TestResolvePlaylistRecursiveEntry(t *testing.T) {
	fake := &fakeRunner{fn: func(call int, _ []string) ([]byte, []byte, error) {
		if call == 0 {
			return []byte(`{"_type":"playlist","entries":[
			  {"_type":"url","id":"e1","title":"Ep 1","url":"https://www.youtube.com/watch?v=e1"}]}`), nil, nil
		}
		return []byte(`{"_type":"video","id":"e1","title":"Ep 1","ext":"mp4","url":"https://cdn.example/e1.mp4"}`), nil, nil
	}}
	r := newTestResolver(t, Options{Enabled: true, Playlist: true})
	r.Run = fake.run

	ms, _, err := r.Resolve(context.Background(), "https://www.youtube.com/playlist?list=PL2")
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 1 || ms[0].URL != "https://cdn.example/e1.mp4" {
		t.Fatalf("got %+v", ms)
	}
	if len(fake.calls) != 2 {
		t.Fatalf("起进程 %d 次, want 2", len(fake.calls))
	}
	second := fake.calls[1]
	if !argsContain(second, "--no-playlist") || argsContain(second, "--flat-playlist") {
		t.Fatalf("条目级应 --no-playlist: %v", second)
	}
	if second[len(second)-1] != "https://www.youtube.com/watch?v=e1" {
		t.Fatalf("条目 URL = %q", second[len(second)-1])
	}
}

// 深度限 1：条目再解析仍返回播放列表时只做本地兜底，不再继续起进程。
func TestResolvePlaylistDepthGuard(t *testing.T) {
	fake := &fakeRunner{fn: func(call int, _ []string) ([]byte, []byte, error) {
		if call == 0 {
			return []byte(`{"_type":"playlist","entries":[{"_type":"url","url":"https://www.youtube.com/watch?v=n1"}]}`), nil, nil
		}
		return []byte(`{"_type":"playlist","entries":[
		  {"_type":"url","title":"nested","formats":[{"url":"https://cdn.example/n1.mp4","vcodec":"avc1","acodec":"mp4a","tbr":500}]}]}`), nil, nil
	}}
	r := newTestResolver(t, Options{Enabled: true, Playlist: true})
	r.Run = fake.run

	ms, _, err := r.Resolve(context.Background(), "https://www.youtube.com/playlist?list=PL3")
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.calls) != 2 {
		t.Fatalf("起进程 %d 次, want 2（深度限 1）", len(fake.calls))
	}
	if len(ms) != 1 || ms[0].URL != "https://cdn.example/n1.mp4" {
		t.Fatalf("got %+v", ms)
	}
}

// 硬上限：畸形配置超过 50 时夹到 50。
func TestPlaylistHardCap(t *testing.T) {
	r := newTestResolver(t, Options{Enabled: true, MaxPlaylistItems: 999})
	if got := r.Options().MaxPlaylistItems; got != maxPlaylistItemsHardCap {
		t.Fatalf("MaxPlaylistItems = %d, want %d", got, maxPlaylistItemsHardCap)
	}
}

// ---- ⑤ 错误路径 ----

func TestResolveNonZeroExitUsesStderrTail(t *testing.T) {
	fake := &fakeRunner{fn: func(int, []string) ([]byte, []byte, error) {
		return nil, []byte("WARNING: falling back\nERROR: Unsupported URL: https://www.youtube.com/shorts/1"), errors.New("exit status 1")
	}}
	r := newTestResolver(t, Options{Enabled: true})
	r.Run = fake.run

	_, handled, err := r.Resolve(context.Background(), "https://www.youtube.com/shorts/1")
	if !handled || err == nil {
		t.Fatalf("handled=%v err=%v, want handled 且报错", handled, err)
	}
	if !strings.Contains(err.Error(), "ERROR: Unsupported URL") {
		t.Errorf("err = %q, want stderr 末行", err)
	}
	if strings.Contains(err.Error(), "WARNING") {
		t.Errorf("err = %q, 不应包含首行", err)
	}
}

func TestResolveErrorTailTruncated(t *testing.T) {
	long := strings.Repeat("x", 500)
	fake := &fakeRunner{fn: func(int, []string) ([]byte, []byte, error) {
		return nil, []byte(long), errors.New("exit status 2")
	}}
	r := newTestResolver(t, Options{Enabled: true})
	r.Run = fake.run
	_, _, err := r.Resolve(context.Background(), "https://youtu.be/t")
	if err == nil {
		t.Fatal("want error")
	}
	if n := len([]rune(err.Error())); n != maxErrTail {
		t.Fatalf("err 长度 = %d, want %d", n, maxErrTail)
	}
}

func TestResolveTimeout(t *testing.T) {
	fake := &fakeRunner{fn: func(int, []string) ([]byte, []byte, error) {
		return nil, nil, context.DeadlineExceeded
	}}
	r := newTestResolver(t, Options{Enabled: true, TimeoutSec: 7})
	r.Run = fake.run
	_, handled, err := r.Resolve(context.Background(), "https://youtu.be/slow")
	if !handled || err == nil {
		t.Fatalf("handled=%v err=%v", handled, err)
	}
	if err.Error() != "yt-dlp 超时(7s)" {
		t.Fatalf("err = %q, want yt-dlp 超时(7s)", err)
	}
}

func TestResolveJSONParseFailure(t *testing.T) {
	fake := &fakeRunner{fn: func(int, []string) ([]byte, []byte, error) {
		return []byte("no json here"), nil, nil
	}}
	r := newTestResolver(t, Options{Enabled: true})
	r.Run = fake.run
	_, _, err := r.Resolve(context.Background(), "https://youtu.be/bad")
	if err == nil || !strings.Contains(err.Error(), "JSON") {
		t.Fatalf("err = %v, want 明确 JSON 错误", err)
	}
}

// ---- ⑥ 未命中白名单：零副作用 ----

func TestResolveNotHandled(t *testing.T) {
	fake := &fakeRunner{fn: func(int, []string) ([]byte, []byte, error) {
		t.Error("非白名单地址不应执行 yt-dlp")
		return nil, nil, nil
	}}
	r := newTestResolver(t, Options{Enabled: true})
	r.Run = fake.run
	ms, handled, err := r.Resolve(context.Background(), "https://example.com/a.mp4")
	if handled || err != nil || ms != nil {
		t.Fatalf("Resolve = (%v,%v,%v), want (nil,false,nil)", ms, handled, err)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("起进程 %d 次, want 0", len(fake.calls))
	}
}

// ---- ⑦ 定位 / 版本 ----

func TestLocateExplicitBinary(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "mytool.exe")
	if err := os.WriteFile(bin, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := newTestResolver(t, Options{Binary: bin})
	got, err := r.Locate()
	if err != nil {
		t.Fatal(err)
	}
	if got != bin {
		t.Fatalf("Locate = %q, want %q", got, bin)
	}
}

func TestLocateExplicitBinaryMissing(t *testing.T) {
	r := newTestResolver(t, Options{Binary: filepath.Join(t.TempDir(), "nope.exe")})
	if _, err := r.Locate(); err == nil {
		t.Fatal("want error for missing explicit binary")
	}
}

func TestLocateToolPath(t *testing.T) {
	dataDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dataDir, "tools"), 0o755); err != nil {
		t.Fatal(err)
	}
	want := ToolPath(dataDir)
	if err := os.WriteFile(want, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := New(dataDir, func() Options { return Options{} }, nil)
	got, err := r.Locate()
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("Locate = %q, want %q", got, want)
	}
	if !strings.HasSuffix(want, filepath.Join("tools", "yt-dlp.exe")) {
		t.Fatalf("ToolPath = %q", want)
	}
}

func TestVersionFirstLine(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "yt-dlp.exe")
	if err := os.WriteFile(bin, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	fake := &fakeRunner{fn: func(_ int, args []string) ([]byte, []byte, error) {
		if !argsContain(args, "--version") {
			t.Errorf("args = %v, want --version", args)
		}
		return []byte("2026.12.05\nextra line\n"), nil, nil
	}}
	r := newTestResolver(t, Options{Binary: bin})
	r.Run = fake.run
	v, err := r.Version(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if v != "2026.12.05" {
		t.Fatalf("Version = %q", v)
	}
}

func TestEnabledNilSafe(t *testing.T) {
	var nilR *Resolver
	if nilR.Enabled() {
		t.Fatal("nil resolver must report disabled")
	}
	// nil resolver：白名单地址由 Match 判定 handled=true，但解析本身直接报错，
	// 不会 panic（RPC 层另有 s.Ytdlp==nil 前置判定，零行为差异）。
	ms, handled, err := nilR.Resolve(context.Background(), "https://youtu.be/x")
	if !handled || err == nil || ms != nil {
		t.Fatalf("nil resolver Resolve = (%v,%v,%v), want (nil,true,err)", ms, handled, err)
	}
	if newTestResolver(t, Options{}).Enabled() {
		t.Fatal("Enabled = true for zero Options")
	}
}
