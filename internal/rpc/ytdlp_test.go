package rpc

// ytdlp_test.go —— R-20261205-015「yt-dlp 视频站解析桥接」在 RPC 层的接线验证：
//   ① 未接线/未启用/非白名单/多 URI → tryYtdlp 返回 handled=false（零行为差异）；
//   ② 命中后直链按 Media 逐条建任务（文件名净化、请求头优先、HLS 路由）；
//   ③ 三个新 RPC（status/install/resolve）的正常与错误分支。
// 全程离线：Resolver.Run 注入预制 JSON，直链指向本地 httptest 服务。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xdownload/xdownload/internal/core/scheduler"
	"github.com/xdownload/xdownload/internal/ytdlp"
)

// fakeYtdlp 是可注入的 yt-dlp 替身：记录调用次数，按参数返回预制输出。
type fakeYtdlp struct {
	calls   int
	body    string
	version string
	stderr  string
	err     error
}

func (f *fakeYtdlp) run(_ context.Context, _ string, args ...string) ([]byte, []byte, error) {
	f.calls++
	if len(args) > 0 && args[0] == "--version" {
		return []byte(f.version + "\n"), nil, nil
	}
	if f.err != nil {
		return nil, []byte(f.stderr), f.err
	}
	return []byte(f.body), nil, nil
}

// withYtdlp 把替身装到 Server 上（DataDir 里预置 tools/yt-dlp.exe 占位文件，
// 让 Locate() 走内置目录分支；占位文件永不被执行）。
func withYtdlp(t *testing.T, s *Server, o ytdlp.Options, f *fakeYtdlp) *ytdlp.Resolver {
	t.Helper()
	dataDir := t.TempDir()
	stub := ytdlp.ToolPath(dataDir)
	if err := os.MkdirAll(filepath.Dir(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stub, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := ytdlp.New(dataDir, func() ytdlp.Options { return o }, nil)
	r.Run = f.run
	s.Ytdlp = r
	return r
}

// mediaServer 提供本地直链（离线，供引擎真实下载）。
func mediaServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".m3u8") {
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = w.Write([]byte("#EXTM3U\n#EXTINF:1,\nseg1.ts\n"))
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte("0123456789"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// ---- ① 未启用 / 未命中 = 零行为差异 ----

func TestTryYtdlpSkipsWhenNotConfigured(t *testing.T) {
	s, _, _ := newTestServer(t)
	uris := []string{"https://www.youtube.com/watch?v=abc"}
	if resp, handled := s.tryYtdlp(json.RawMessage(`1`), uris, "", "", "", scheduler.TaskOpts{}); handled || resp != nil {
		t.Fatalf("nil resolver: handled=%v resp=%v, want false/nil", handled, resp)
	}

	f := &fakeYtdlp{body: `{"url":"http://127.0.0.1:1/x.mp4"}`}
	withYtdlp(t, s, ytdlp.Options{Enabled: false}, f) // 未启用
	if _, handled := s.tryYtdlp(json.RawMessage(`1`), uris, "", "", "", scheduler.TaskOpts{}); handled {
		t.Fatal("disabled resolver must not handle")
	}

	withYtdlp(t, s, ytdlp.Options{Enabled: true}, f) // 启用但地址/条数不满足
	if _, handled := s.tryYtdlp(json.RawMessage(`1`), []string{"https://example.com/a.mp4"}, "", "", "", scheduler.TaskOpts{}); handled {
		t.Fatal("non-whitelist url must not handle")
	}
	if _, handled := s.tryYtdlp(json.RawMessage(`1`), []string{uris[0], uris[0]}, "", "", "", scheduler.TaskOpts{}); handled {
		t.Fatal("multiple uris must not handle")
	}
	if _, handled := s.tryYtdlp(json.RawMessage(`1`), nil, "", "", "", scheduler.TaskOpts{}); handled {
		t.Fatal("empty uris must not handle")
	}
	if f.calls != 0 {
		t.Fatalf("yt-dlp 被调用 %d 次, want 0", f.calls)
	}
}

// ---- ② 命中：直链建任务（净化文件名 + 请求头优先 + 显式 out） ----

func TestXdownloadAddUriBridged(t *testing.T) {
	s, sched, _ := newTestServer(t)
	srv := mediaServer(t)
	body := `{"_type":"video","title":"Ep: 1/2","ext":"mp4","url":"` + srv.URL + `/media.mp4",
	  "http_headers":{"User-Agent":"UA-FromYtdlp","Referer":"https://www.bilibili.com/"}}`
	f := &fakeYtdlp{body: body}
	withYtdlp(t, s, ytdlp.Options{Enabled: true, Format: "b", TimeoutSec: 5}, f)

	resp := call(t, s, "xdownload.addUri", map[string]any{
		"urls":       []string{"https://www.bilibili.com/video/BV1xx411c7mD"},
		"user-agent": "UA-FromRequest",
	})
	if resp.Error != nil {
		t.Fatalf("addUri error: %+v", resp.Error)
	}
	gid, _ := resp.Result.(string)
	if gid == "" {
		t.Fatalf("gid = %v", resp.Result)
	}
	task := sched.Get(gid)
	if task == nil {
		t.Fatalf("task %s not found", gid)
	}
	// 文件名：Windows 非法字符净化（: / → _）
	if task.Out != "Ep_ 1_2.mp4" {
		t.Errorf("Out = %q, want Ep_ 1_2.mp4", task.Out)
	}
	// 请求显式 UA 优先，yt-dlp 的 Referer 保留
	if task.Header["User-Agent"] != "UA-FromRequest" {
		t.Errorf("User-Agent = %q", task.Header["User-Agent"])
	}
	if task.Header["Referer"] != "https://www.bilibili.com/" {
		t.Errorf("Referer = %q", task.Header["Referer"])
	}
	if len(task.URIs) != 1 || task.URIs[0] != srv.URL+"/media.mp4" {
		t.Errorf("URIs = %v", task.URIs)
	}
}

// 显式 out 且只解析出 1 条 → 用显式文件名。
func TestXdownloadAddUriExplicitOutWins(t *testing.T) {
	s, sched, _ := newTestServer(t)
	srv := mediaServer(t)
	f := &fakeYtdlp{body: `{"title":"ignored","ext":"mp4","url":"` + srv.URL + `/a.mp4"}`}
	withYtdlp(t, s, ytdlp.Options{Enabled: true, TimeoutSec: 5}, f)

	resp := call(t, s, "xdownload.addUri", map[string]any{
		"urls": []string{"https://youtu.be/abc"},
		"out":  "my-name.mp4",
	})
	if resp.Error != nil {
		t.Fatalf("addUri error: %+v", resp.Error)
	}
	gid, _ := resp.Result.(string)
	if task := sched.Get(gid); task == nil || task.Out != "my-name.mp4" {
		t.Fatalf("Out = %v, want my-name.mp4", task)
	}
}

// aria2.addUri 分支同样挂钩，且 m3u8 直链自动路由 HLS 引擎。
func TestAria2AddUriBridgedHLS(t *testing.T) {
	s, sched, _ := newTestServer(t)
	srv := mediaServer(t)
	f := &fakeYtdlp{body: `{"title":"stream","ext":"m3u8","url":"` + srv.URL + `/live/index.m3u8"}`}
	withYtdlp(t, s, ytdlp.Options{Enabled: true, TimeoutSec: 5}, f)

	resp := call(t, s, "aria2.addUri", []string{"https://www.twitch.tv/videos/1"}, map[string]any{
		"dir":        t.TempDir(),
		"user-agent": "UA-Aria",
	})
	if resp.Error != nil {
		t.Fatalf("aria2.addUri error: %+v", resp.Error)
	}
	gid, _ := resp.Result.(string)
	task := sched.Get(gid)
	if task == nil {
		t.Fatalf("task %s not found", gid)
	}
	if task.Kind != "hls" {
		t.Errorf("Kind = %q, want hls", task.Kind)
	}
	if task.Header["User-Agent"] != "UA-Aria" {
		t.Errorf("User-Agent = %q", task.Header["User-Agent"])
	}
}

// 播放列表：逐条建任务，返回首个 gid。
func TestAddUriBridgedPlaylist(t *testing.T) {
	s, sched, _ := newTestServer(t)
	srv := mediaServer(t)
	f := &fakeYtdlp{body: `{"_type":"playlist","entries":[
	  {"_type":"url","title":"Part 1","formats":[{"url":"` + srv.URL + `/p1.mp4","vcodec":"avc1","acodec":"mp4a","tbr":900}]},
	  {"_type":"url","title":"Part 2","formats":[{"url":"` + srv.URL + `/p2.mp4","vcodec":"avc1","acodec":"mp4a","tbr":900}]}]}`}
	withYtdlp(t, s, ytdlp.Options{Enabled: true, Playlist: true, MaxPlaylistItems: 5, TimeoutSec: 5}, f)

	resp := call(t, s, "xdownload.addUri", map[string]any{
		"urls": []string{"https://www.youtube.com/playlist?list=PL1"},
	})
	if resp.Error != nil {
		t.Fatalf("addUri error: %+v", resp.Error)
	}
	first, _ := resp.Result.(string)
	t1 := sched.Get(first)
	if t1 == nil || t1.Out != "Part 1.mp4" {
		t.Fatalf("首条任务 = %v, want Part 1.mp4", t1)
	}
	if len(sched.List(nil)) < 2 {
		t.Fatalf("任务数 = %d, want ≥2", len(sched.List(nil)))
	}
}

// 解析失败 → -1 + "yt-dlp 解析失败: <stderr 末行>"。
func TestAddUriBridgedResolveError(t *testing.T) {
	s, _, _ := newTestServer(t)
	f := &fakeYtdlp{stderr: "ERROR: Private video", err: errFake("exit status 1")}
	withYtdlp(t, s, ytdlp.Options{Enabled: true, TimeoutSec: 5}, f)

	resp := call(t, s, "xdownload.addUri", map[string]any{
		"urls": []string{"https://youtu.be/private"},
	})
	if resp.Error == nil {
		t.Fatal("want error response")
	}
	if resp.Error.Code != -1 {
		t.Errorf("code = %d, want -1", resp.Error.Code)
	}
	if !strings.Contains(resp.Error.Message, "yt-dlp 解析失败") || !strings.Contains(resp.Error.Message, "ERROR: Private video") {
		t.Errorf("message = %q", resp.Error.Message)
	}
}

type errFake string

func (e errFake) Error() string { return string(e) }

// ---- ③ 三个新 RPC ----

func TestYtdlpStatusNilResolver(t *testing.T) {
	s, _, _ := newTestServer(t)
	resp := call(t, s, "xdownload.ytdlpStatus")
	if resp.Error != nil {
		t.Fatalf("status error: %+v", resp.Error)
	}
	st := decodeStatus(t, resp.Result)
	if st.Enabled || st.Found || st.Binary != "" || st.Version != "" || st.Installed {
		t.Fatalf("nil resolver status = %+v, want all false/empty", st)
	}
}

func TestYtdlpStatusConfigured(t *testing.T) {
	s, _, _ := newTestServer(t)
	f := &fakeYtdlp{version: "2026.12.05", body: `{}`}
	r := withYtdlp(t, s, ytdlp.Options{
		Enabled: true, Format: "b", Playlist: true, MaxPlaylistItems: 3, TimeoutSec: 9,
		DownloadURL: "https://example.invalid/yt-dlp.exe",
	}, f)

	resp := call(t, s, "xdownload.ytdlpStatus")
	if resp.Error != nil {
		t.Fatalf("status error: %+v", resp.Error)
	}
	st := decodeStatus(t, resp.Result)
	if !st.Enabled || !st.Found || !st.Installed {
		t.Fatalf("status = %+v, want enabled/found/installed", st)
	}
	if st.Binary != ytdlp.ToolPath(r.DataDir) {
		t.Errorf("Binary = %q", st.Binary)
	}
	if st.Version != "2026.12.05" {
		t.Errorf("Version = %q", st.Version)
	}
	if st.ToolsDir != filepath.Join(r.DataDir, "tools") {
		t.Errorf("ToolsDir = %q", st.ToolsDir)
	}
	if st.Format != "b" || !st.Playlist || st.MaxPlaylistItems != 3 {
		t.Errorf("format/playlist/max = %+v", st)
	}
	if st.DownloadURL != "https://example.invalid/yt-dlp.exe" {
		t.Errorf("DownloadUrl = %q", st.DownloadURL)
	}
}

func TestYtdlpInstallAlreadyPresent(t *testing.T) {
	s, _, _ := newTestServer(t)
	f := &fakeYtdlp{body: `{}`}
	r := withYtdlp(t, s, ytdlp.Options{Enabled: true, DownloadURL: "https://example.invalid/yt-dlp.exe"}, f)

	resp := call(t, s, "xdownload.ytdlpInstall")
	if resp.Error != nil {
		t.Fatalf("install error: %+v", resp.Error)
	}
	m := decodeMap(t, resp.Result)
	if m["exists"] != true {
		t.Fatalf("exists = %v, want true", m["exists"])
	}
	if m["path"] != ytdlp.ToolPath(r.DataDir) {
		t.Errorf("path = %v", m["path"])
	}
	if m["gid"] != "" {
		t.Errorf("gid = %v, want empty", m["gid"])
	}
}

func TestYtdlpInstallCreatesTask(t *testing.T) {
	s, sched, _ := newTestServer(t)
	srv := mediaServer(t)
	f := &fakeYtdlp{body: `{}`}
	r := withYtdlp(t, s, ytdlp.Options{Enabled: true, DownloadURL: srv.URL + "/yt-dlp.exe"}, f)
	os.Remove(ytdlp.ToolPath(r.DataDir)) // 清掉占位 → 走「不存在 → 建下载任务」

	resp := call(t, s, "xdownload.ytdlpInstall")
	if resp.Error != nil {
		t.Fatalf("install error: %+v", resp.Error)
	}
	m := decodeMap(t, resp.Result)
	if m["exists"] != false {
		t.Fatalf("exists = %v, want false", m["exists"])
	}
	gid, _ := m["gid"].(string)
	if gid == "" {
		t.Fatalf("gid 空: %+v", m)
	}
	task := sched.Get(gid)
	if task == nil {
		t.Fatalf("task %s not found", gid)
	}
	if task.Out != "yt-dlp.exe" {
		t.Errorf("Out = %q, want yt-dlp.exe", task.Out)
	}
	if filepath.Dir(task.Dir) != filepath.Dir(r.DataDir) && task.Dir != filepath.Join(r.DataDir, "tools") {
		t.Errorf("Dir = %q, want <dataDir>/tools", task.Dir)
	}
}

func TestYtdlpInstallNotConfigured(t *testing.T) {
	s, _, _ := newTestServer(t)
	f := &fakeYtdlp{body: `{}`}
	withYtdlp(t, s, ytdlp.Options{Enabled: true, DownloadURL: ""}, f)

	resp := call(t, s, "xdownload.ytdlpInstall")
	if resp.Error == nil || resp.Error.Message != "yt-dlp 未配置" {
		t.Fatalf("resp = %+v, want yt-dlp 未配置", resp.Error)
	}

	s2, _, _ := newTestServer(t)
	resp2 := call(t, s2, "xdownload.ytdlpInstall") // nil resolver
	if resp2.Error == nil || resp2.Error.Message != "yt-dlp 未配置" {
		t.Fatalf("nil resolver resp = %+v", resp2.Error)
	}
}

func TestYtdlpResolveMethod(t *testing.T) {
	s, _, _ := newTestServer(t)
	srv := mediaServer(t)
	f := &fakeYtdlp{body: `{"title":"Clip","ext":"mp4","url":"` + srv.URL + `/c.mp4"}`}
	withYtdlp(t, s, ytdlp.Options{Enabled: true, TimeoutSec: 5}, f)

	resp := call(t, s, "xdownload.ytdlpResolve", map[string]any{"url": "https://vimeo.com/1"})
	if resp.Error != nil {
		t.Fatalf("resolve error: %+v", resp.Error)
	}
	m := decodeMap(t, resp.Result)
	if m["handled"] != true {
		t.Fatalf("handled = %v", m["handled"])
	}
	items, _ := m["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("items = %v", m["items"])
	}
	it, _ := items[0].(map[string]any)
	if it["title"] != "Clip" || it["ext"] != "mp4" || it["url"] != srv.URL+"/c.mp4" {
		t.Errorf("item = %v", it)
	}

	// 非白名单 → handled=false + 空 items
	resp2 := call(t, s, "xdownload.ytdlpResolve", map[string]any{"url": "https://example.com/a.mp4"})
	if resp2.Error != nil {
		t.Fatalf("resolve#2 error: %+v", resp2.Error)
	}
	if m2 := decodeMap(t, resp2.Result); m2["handled"] != false {
		t.Fatalf("handled = %v, want false", m2["handled"])
	}

	// 解析失败 → fail(-1)
	f.err = errFake("exit status 1")
	f.stderr = "ERROR: Unsupported URL"
	resp3 := call(t, s, "xdownload.ytdlpResolve", map[string]any{"url": "https://vimeo.com/2"})
	if resp3.Error == nil || resp3.Error.Code != -1 || !strings.Contains(resp3.Error.Message, "ERROR: Unsupported URL") {
		t.Fatalf("resp3 = %+v", resp3.Error)
	}
}

// ---- 解码辅助 ----

type ytdlpStatus struct {
	Enabled          bool   `json:"enabled"`
	Found            bool   `json:"found"`
	Binary           string `json:"binary"`
	Version          string `json:"version"`
	Format           string `json:"format"`
	Playlist         bool   `json:"playlist"`
	MaxPlaylistItems int    `json:"maxPlaylistItems"`
	ToolsDir         string `json:"toolsDir"`
	DownloadURL      string `json:"downloadUrl"`
	Installed        bool   `json:"installed"`
}

func decodeStatus(t *testing.T, result any) ytdlpStatus {
	t.Helper()
	var st ytdlpStatus
	b, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &st); err != nil {
		t.Fatal(err)
	}
	return st
}

func decodeMap(t *testing.T, result any) map[string]any {
	t.Helper()
	b, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}
