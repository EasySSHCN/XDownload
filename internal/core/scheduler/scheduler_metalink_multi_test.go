package scheduler

// H-04b 接入路径验收（离线：httptest 提供清单/torrent，或本地文件，不触外网）：
//   - 多 `<file>` → 多个独立任务（共享 MetaLinkGroup），AddURIOpts/aria2.addUri
//     侧仍只拿首个任务/首个 gid；
//   - `<file>` 带 mediatype=torrent 的 metaurl → 走既有 BT 入口（磁力任务），
//     失败记 `metalink-metaurl-fallback=<reason>` 并回落 URL 列表；
//   - 本地 `.meta4` 路径（裸路径 / file://）→ 读文件解析展开；
//   - 文档内部引用的本地路径（file:///etc/passwd、相对路径）→ 拒绝并记
//     `metalink-reject=`，不读取、不建任务；
//   - 非 metalink 输入仍 (nil) → 单任务、零请求、零新字段。

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

// multiFileDoc 两个 <file>，每个 2 个镜像（H-04b 验收主用例）。
const multiFileDoc = `<?xml version="1.0" encoding="UTF-8"?>
<metalink xmlns="urn:ietf:params:xml:ns:metalink">
  <file name="a.bin" size="10">
    <hash type="sha-256">aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa</hash>
    <url priority="2">http://m2.example.com/a.bin</url>
    <url priority="1">http://m1.example.com/a.bin</url>
  </file>
  <file name="b.bin" size="20">
    <url priority="1">http://m1.example.com/b.bin</url>
    <url priority="2">http://m2.example.com/b.bin</url>
  </file>
</metalink>`

// metaURLDoc 同时给 metaurl(mediatype=torrent) 与普通镜像（BT 优先用例）。
const metaURLDoc = `<metalink xmlns="urn:ietf:params:xml:ns:metalink">
  <file name="tor.iso">
    <hash type="sha-256">bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb</hash>
    <metaurl mediatype="torrent">%s</metaurl>
    <url priority="1">http://m1.example.com/tor.iso</url>
    <url priority="2">http://m2.example.com/tor.iso</url>
  </file>
</metalink>`

// captureMetaLinkLog 替换 editLogf（默认 log.Printf），把日志收进缓冲区供断言；
// 返回读取函数（互斥保护：建任务链路上的后台 goroutine 也可能写日志）。
func captureMetaLinkLog(t *testing.T) func() string {
	t.Helper()
	var mu sync.Mutex
	var buf strings.Builder
	prev := editLogf
	editLogf = func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Fprintf(&buf, format+"\n", args...)
	}
	t.Cleanup(func() { editLogf = prev })
	return func() string {
		mu.Lock()
		defer mu.Unlock()
		return buf.String()
	}
}

// testTorrent 构造一份最小合法 .torrent（bencode），返回字节与其 infohash 磁力。
func testTorrent(t *testing.T, name string) ([]byte, string) {
	t.Helper()
	info := map[string]any{
		"name":         name,
		"length":       12,
		"piece length": 16384,
		"pieces":       strings.Repeat("a", 20),
	}
	body, err := bencode.Marshal(map[string]any{
		"announce": "http://tracker.example.invalid/announce",
		"info":     info,
	})
	if err != nil {
		t.Fatalf("bencode: %v", err)
	}
	mi, err := metainfo.Load(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("metainfo.Load: %v", err)
	}
	h := mi.HashInfoBytes()
	return body, "magnet:?xt=urn:btih:" + hex.EncodeToString(h[:])
}

// H-04b 验收①：一个文档 2 个 <file>（各 2 URL）→ 2 个任务、同组、日志
// metalink-files=2；AddURIOpts（aria2.addUri 口径）只返回首个任务。
func TestMetaLinkMultiFileTasks(t *testing.T) {
	var hits int32
	mux := http.NewServeMux()
	mux.HandleFunc("/multi.meta4", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "application/metalink4+xml")
		w.Write([]byte(multiFileDoc))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	logs := captureMetaLinkLog(t)

	s, err := New(t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	first, err := s.AddURIOpts([]string{srv.URL + "/multi.meta4"}, "", "", TaskOpts{})
	if err != nil {
		t.Fatalf("AddURIOpts: %v", err)
	}
	all := s.List(nil)
	if len(all) != 2 {
		t.Fatalf("任务数 = %d, want 2（每个 <file> 一个任务）", len(all))
	}
	if all[0].ID != first.ID {
		t.Fatalf("AddURIOpts 应返回首个任务，got %s want %s", first.ID, all[0].ID)
	}
	group := all[0].MetaLinkGroup
	if group == "" || !strings.HasPrefix(group, "ml-") {
		t.Fatalf("MetaLinkGroup = %q, want ml-<hex>", group)
	}
	if all[1].MetaLinkGroup != group {
		t.Fatalf("同文档任务必须共享组标记：%q vs %q", all[0].MetaLinkGroup, all[1].MetaLinkGroup)
	}
	// 每个任务只带自己那个 <file> 的镜像（不串味）。
	if len(all[0].URIs) != 2 || all[0].URIs[0] != "http://m1.example.com/a.bin" {
		t.Fatalf("task0.URIs = %v", all[0].URIs)
	}
	if len(all[1].URIs) != 2 || all[1].URIs[0] != "http://m1.example.com/b.bin" {
		t.Fatalf("task1.URIs = %v", all[1].URIs)
	}
	if all[0].Out != "a.bin" || all[1].Out != "b.bin" {
		t.Fatalf("Out = %q/%q, want 各自 <file name>", all[0].Out, all[1].Out)
	}
	// hash 只落到声明它的那个任务（a.bin 有 sha-256，b.bin 没有）。
	if all[0].MetaLinkHashes["sha-256"] == "" {
		t.Fatalf("task0 缺 sha-256 记录: %v", all[0].MetaLinkHashes)
	}
	if all[1].MetaLinkHashes != nil {
		t.Fatalf("task1.MetaLinkHashes = %v, want nil", all[1].MetaLinkHashes)
	}
	// 只取一次文档（不多发请求）。
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("清单请求数 = %d, want 1", got)
	}
	out := logs()
	if !strings.Contains(out, "metalink-files=2") {
		t.Fatalf("日志缺 metalink-files=2:\n%s", out)
	}
	if !strings.Contains(out, "first=a.bin") {
		t.Fatalf("日志缺 first=a.bin:\n%s", out)
	}
}

// H-04b 验收②：metaurl(mediatype=torrent) 优先 → 建 BT 任务（磁力），不建 URL 任务。
func TestMetaLinkMetaURLTorrentPreferred(t *testing.T) {
	torrentBytes, wantMagnet := testTorrent(t, "tor.iso")
	var torrentHits int32
	mux := http.NewServeMux()
	mux.HandleFunc("/tor.torrent", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&torrentHits, 1)
		w.Header().Set("Content-Type", "application/x-bittorrent")
		w.Write(torrentBytes)
	})
	var docURL string
	mux.HandleFunc("/tor.meta4", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(fmt.Sprintf(metaURLDoc, docURL+"/tor.torrent")))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	docURL = srv.URL
	logs := captureMetaLinkLog(t)

	s, err := New(t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	tasks, err := s.AddURIMulti([]string{srv.URL + "/tor.meta4"}, "", "", TaskOpts{})
	if err != nil {
		t.Fatalf("AddURIMulti: %v", err)
	}
	if len(tasks) != 1 {
		t.Fatalf("任务数 = %d, want 1（BT 优先，且不再为同一 file 建 URL 任务）", len(tasks))
	}
	got := tasks[0]
	if len(got.URIs) != 1 || got.URIs[0] != wantMagnet {
		t.Fatalf("URIs = %v, want 仅 %s（走既有 BT 磁力入口）", got.URIs, wantMagnet)
	}
	for _, u := range got.URIs {
		if strings.Contains(u, "m1.example.com") || strings.HasPrefix(u, "http") {
			t.Fatalf("BT 优先时不得残留 URL 任务形态: %v", got.URIs)
		}
	}
	if got.Out != "tor.iso" {
		t.Fatalf("Out = %q, want 清单文件名 tor.iso", got.Out)
	}
	if got.MetaLinkHashes["sha-256"] == "" {
		t.Fatalf("BT 任务也要带上清单期望校验值: %v", got.MetaLinkHashes)
	}
	if n := atomic.LoadInt32(&torrentHits); n != 1 {
		t.Fatalf("torrent 请求数 = %d, want 1", n)
	}
	if out := logs(); !strings.Contains(out, "metalink-metaurl=bt") {
		t.Fatalf("日志缺 metalink-metaurl=bt:\n%s", out)
	}
}

// H-04b 验收②：metaurl 404 → 回落 URL 列表 + 日志 metalink-metaurl-fallback=。
func TestMetaLinkMetaURLFallback(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/gone.torrent", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "gone", http.StatusNotFound)
	})
	var docURL string
	mux.HandleFunc("/gone.meta4", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(fmt.Sprintf(metaURLDoc, docURL+"/gone.torrent")))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	docURL = srv.URL
	logs := captureMetaLinkLog(t)

	s, err := New(t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	tasks, err := s.AddURIMulti([]string{srv.URL + "/gone.meta4"}, "", "", TaskOpts{})
	if err != nil {
		t.Fatalf("AddURIMulti: %v", err)
	}
	if len(tasks) != 1 {
		t.Fatalf("任务数 = %d, want 1", len(tasks))
	}
	want := []string{"http://m1.example.com/tor.iso", "http://m2.example.com/tor.iso"}
	if len(tasks[0].URIs) != len(want) {
		t.Fatalf("URIs = %v, want 回落到 URL 列表 %v", tasks[0].URIs, want)
	}
	for i := range want {
		if tasks[0].URIs[i] != want[i] {
			t.Fatalf("URIs[%d] = %q, want %q", i, tasks[0].URIs[i], want[i])
		}
	}
	out := logs()
	if !strings.Contains(out, "metalink-metaurl-fallback=") {
		t.Fatalf("日志缺 metalink-metaurl-fallback=:\n%s", out)
	}
	if !strings.Contains(out, "metalink-metaurl-fallback=http-404") {
		t.Fatalf("fallback reason 应含 http-404:\n%s", out)
	}
}

// H-04b 验收③：本地 .meta4（裸路径与 file:// 两种写法）→ 读文件解析展开。
func TestMetaLinkLocalFileExpands(t *testing.T) {
	dir := t.TempDir()
	docPath := filepath.Join(dir, "local.meta4")
	if err := os.WriteFile(docPath, []byte(multiFileDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	logs := captureMetaLinkLog(t)

	s, err := New(t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	// 1) 裸路径（CLI --add <tmp>/x.meta4 的形态）
	tasks, err := s.AddURIMulti([]string{docPath}, "", "", TaskOpts{})
	if err != nil {
		t.Fatalf("裸路径 AddURIMulti: %v", err)
	}
	if len(tasks) != 2 {
		t.Fatalf("裸路径展开任务数 = %d, want 2", len(tasks))
	}
	if tasks[0].MetaLinkGroup == "" || tasks[0].MetaLinkGroup != tasks[1].MetaLinkGroup {
		t.Fatalf("本地文档任务必须同组: %q/%q", tasks[0].MetaLinkGroup, tasks[1].MetaLinkGroup)
	}
	if tasks[0].Out != "a.bin" || tasks[1].Out != "b.bin" {
		t.Fatalf("Out = %q/%q", tasks[0].Out, tasks[1].Out)
	}

	// 2) RFC 8089 file:/// 形态（NormalizeAddURI 的产物形态）
	slash := filepath.ToSlash(docPath)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	fileURI := "file://" + slash
	tasks2, err := s.AddURIMulti([]string{fileURI}, "", "", TaskOpts{})
	if err != nil {
		t.Fatalf("file:// AddURIMulti: %v", err)
	}
	if len(tasks2) != 2 {
		t.Fatalf("file:// 展开任务数 = %d, want 2", len(tasks2))
	}
	out := logs()
	if !strings.Contains(out, "metalink-files=2") {
		t.Fatalf("本地文档展开缺 metalink-files=2 日志:\n%s", out)
	}
}

// H-04b 验收③（安全）：文档内部引用的本地路径 → 拒绝并记日志，不读取。
func TestMetaLinkLocalDocRefusesInternalLocalPath(t *testing.T) {
	doc := `<metalink xmlns="urn:ietf:params:xml:ns:metalink">
  <file name="safe.bin">
    <url priority="1">file:///etc/passwd</url>
    <url priority="2">../../etc/passwd</url>
    <url priority="3">http://m1.example.com/safe.bin</url>
  </file>
</metalink>`
	dir := t.TempDir()
	docPath := filepath.Join(dir, "evil.meta4")
	if err := os.WriteFile(docPath, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	logs := captureMetaLinkLog(t)

	s, err := New(t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	tasks, err := s.AddURIMulti([]string{docPath}, "", "", TaskOpts{})
	if err != nil {
		t.Fatalf("AddURIMulti: %v", err)
	}
	if len(tasks) != 1 {
		t.Fatalf("任务数 = %d, want 1", len(tasks))
	}
	if len(tasks[0].URIs) != 1 || tasks[0].URIs[0] != "http://m1.example.com/safe.bin" {
		t.Fatalf("URIs = %v，文档内本地/相对路径必须被丢弃", tasks[0].URIs)
	}
	for _, u := range tasks[0].URIs {
		if strings.Contains(u, "passwd") {
			t.Fatalf("本地路径不得进入任务: %v", tasks[0].URIs)
		}
	}
	out := logs()
	if !strings.Contains(out, "metalink-reject=") {
		t.Fatalf("文档内本地路径必须留 metalink-reject= 日志:\n%s", out)
	}
	if !strings.Contains(out, "etc/passwd") {
		t.Fatalf("拒绝日志应带被拒地址样本:\n%s", out)
	}
}

// H-04b 验收③（安全）：文档内只有本地路径 → 建任务失败，且没有任何任务落库。
func TestMetaLinkLocalDocAllRefused(t *testing.T) {
	doc := `<metalink xmlns="urn:ietf:params:xml:ns:metalink">
  <file name="bad.bin"><url priority="1">file:///etc/passwd</url></file>
</metalink>`
	dir := t.TempDir()
	docPath := filepath.Join(dir, "only-local.meta4")
	if err := os.WriteFile(docPath, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	logs := captureMetaLinkLog(t)

	s, err := New(t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	if _, err := s.AddURIMulti([]string{docPath}, "", "", TaskOpts{}); err == nil {
		t.Fatal("只有本地路径的文档必须报错（不读取、不建任务）")
	} else if !strings.Contains(err.Error(), "metalink") {
		t.Fatalf("错误信息应标明 metalink: %v", err)
	}
	if rows := s.List(nil); len(rows) != 0 {
		t.Fatalf("失败时不得落任务: %+v", rows)
	}
	out := logs()
	if !strings.Contains(out, "metalink-parse-fail") || !strings.Contains(out, "etc/passwd") {
		t.Fatalf("拒绝必须留日志（含被拒地址）:\n%s", out)
	}
}

// H-04b 零差异断言：非 metalink 输入经 AddURIMulti 仍只有 1 个任务、零请求、
// 无组标记、无 metalink 日志。
func TestMetaLinkAddURIMultiNonMetalinkZeroChange(t *testing.T) {
	var hits int32
	mux := http.NewServeMux()
	mux.HandleFunc("/plain.bin", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Write([]byte("0123456789"))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	logs := captureMetaLinkLog(t)

	s, err := New(t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	plain := srv.URL + "/plain.bin"
	tasks, err := s.AddURIMulti([]string{plain, "https://alt.example.com/plain.bin"}, "", "x.bin", TaskOpts{})
	if err != nil {
		t.Fatalf("AddURIMulti: %v", err)
	}
	if len(tasks) != 1 {
		t.Fatalf("任务数 = %d, want 1（非 metalink 零分叉）", len(tasks))
	}
	task := tasks[0]
	if len(task.URIs) != 2 || task.URIs[0] != plain {
		t.Fatalf("URIs = %v, want 原样两个", task.URIs)
	}
	if task.MetaLinkGroup != "" || task.MetaLinkHashes != nil {
		t.Fatalf("非 metalink 任务不得带 metalink 字段: group=%q hashes=%v",
			task.MetaLinkGroup, task.MetaLinkHashes)
	}
	if got := atomic.LoadInt32(&hits); got != 0 {
		t.Fatalf("零请求断言失败：请求数 = %d", got)
	}
	if out := logs(); strings.Contains(out, "metalink-files=") || strings.Contains(out, "metalink-reject=") {
		t.Fatalf("非 metalink 输入不得产生 metalink 日志:\n%s", out)
	}
}
