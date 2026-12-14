package scheduler

// H-04 接入路径验收（离线：httptest 提供 .meta4 清单，不触外网）：
//   - URI 以 .meta4 结尾 → AddURIOpts 先取清单，再以「多镜像 URI」建任务；
//   - Content-Type: application/metalink4+xml（无后缀 URI）→ 同样展开；
//   - 清单 sha-256 落到 Task.MetaLinkHashes（仅记录，不强制校验）；
//   - 非 metalink 输入零行为差异：URI 原样、无请求、无 hash 字段；
//   - 清单取回失败 → 建任务直接失败（不落半成品任务）。

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

const metatestDoc = `<?xml version="1.0" encoding="UTF-8"?>
<metalink xmlns="urn:ietf:params:xml:ns:metalink">
  <file name="example.iso" size="10485760">
    <hash type="sha-256">0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef</hash>
    <url priority="2">https://mirror-b.example.com/example.iso</url>
    <url priority="1">https://mirror-a.example.com/example.iso</url>
    <url priority="3">https://mirror-c.example.com/example.iso</url>
  </file>
</metalink>`

// metatestServer 提供清单与普通文件；hits 统计真实请求数（用于"零请求"断言）。
func metatestServer(t *testing.T) (*httptest.Server, *int32) {
	t.Helper()
	var hits int32
	mux := http.NewServeMux()
	mux.HandleFunc("/mirror.meta4", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "application/metalink4+xml")
		w.Write([]byte(metatestDoc))
	})
	mux.HandleFunc("/list", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "application/metalink4+xml; charset=utf-8")
		w.Write([]byte(metatestDoc))
	})
	mux.HandleFunc("/plain.bin", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write([]byte("0123456789"))
	})
	mux.HandleFunc("/missing.meta4", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		http.Error(w, "gone", http.StatusNotFound)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &hits
}

// H-04 验收主用例：.meta4 后缀 → 多 URI 任务 + hash 记录。
func TestMetalinkSuffixExpandsMirrors(t *testing.T) {
	srv, hits := metatestServer(t)
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	task, err := s.AddURIOpts([]string{srv.URL + "/mirror.meta4"}, "", "", TaskOpts{})
	if err != nil {
		t.Fatalf("AddURIOpts: %v", err)
	}
	want := []string{
		"https://mirror-a.example.com/example.iso",
		"https://mirror-b.example.com/example.iso",
		"https://mirror-c.example.com/example.iso",
	}
	if len(task.URIs) != len(want) {
		t.Fatalf("URIs = %v, want %v（多镜像展开）", task.URIs, want)
	}
	for i := range want {
		if task.URIs[i] != want[i] {
			t.Fatalf("URIs[%d] = %q, want %q（priority 升序）", i, task.URIs[i], want[i])
		}
	}
	// H-04：hash 只记录，不强制校验（字段存在即证据；任务照常 probing）。
	const wantSHA = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if got := task.MetaLinkHashes["sha-256"]; got != wantSHA {
		t.Fatalf("MetaLinkHashes[sha-256] = %q, want %q", got, wantSHA)
	}
	// 清单声明的文件名优先于镜像 URL 末段推导。
	if task.Out != "example.iso" {
		t.Fatalf("Out = %q, want example.iso", task.Out)
	}
	// 展开后的 URI 进入同一 multiuri 源池（即"多源竞速"是既有能力，无需新实现）。
	if got := len(task.pool.Pick()); got != 3 {
		t.Fatalf("pool 源数 = %d, want 3（展开后入池竞速）", got)
	}
	// 只取了一次清单（不多发请求）。
	if got := atomic.LoadInt32(hits); got != 1 {
		t.Fatalf("清单请求数 = %d, want 1", got)
	}
	// 任务已落盘可恢复（沿用既有 AddURIOpts 链路）。
	rows := s.List(nil)
	if len(rows) != 1 || rows[0].ID != task.ID {
		t.Fatalf("任务未入列表: %+v", rows)
	}
}

// H-04 验收：无 .meta4 后缀、但 rpc 层探测到 metalink MIME 时同样展开。
func TestMetalinkContentTypeHintExpands(t *testing.T) {
	srv, _ := metatestServer(t)
	s, err := New(t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	task, err := s.AddURIOpts([]string{srv.URL + "/list"}, "", "", TaskOpts{MetaLinkContentType: "application/metalink4+xml"})
	if err != nil {
		t.Fatalf("AddURIOpts: %v", err)
	}
	if len(task.URIs) != 3 {
		t.Fatalf("URIs = %v, want 3（Content-Type 触发展开）", task.URIs)
	}
	if task.MetaLinkHashes["sha-256"] == "" {
		t.Fatal("Content-Type 路径同样要记录 sha-256")
	}
}

// H-04 零差异断言：非 metalink 输入既不请求也不改字段。
func TestMetalinkNonMetalinkZeroChange(t *testing.T) {
	srv, hits := metatestServer(t)
	s, err := New(t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	plain := srv.URL + "/plain.bin"
	task, err := s.AddURIOpts([]string{plain, "https://alt.example.com/plain.bin"}, "", "x.bin", TaskOpts{})
	if err != nil {
		t.Fatalf("AddURIOpts: %v", err)
	}
	if len(task.URIs) != 2 || task.URIs[0] != plain {
		t.Fatalf("URIs = %v, want 原样两个（不改写非 metalink 入参）", task.URIs)
	}
	if task.MetaLinkHashes != nil {
		t.Fatalf("MetaLinkHashes = %v, want nil", task.MetaLinkHashes)
	}
	if task.Out != "x.bin" {
		t.Fatalf("Out = %q, want 显式 x.bin 不被清单名覆盖", task.Out)
	}
	if got := atomic.LoadInt32(hits); got != 0 {
		t.Fatalf("非 metalink 输入请求数 = %d, want 0（AddURIOpts 零网络）", got)
	}
	// 无 hint 时即使是 metalink MIME 的 URL 也不展开（避免额外探测）。
	task2, err := s.AddURIOpts([]string{srv.URL + "/list"}, "", "y.iso", TaskOpts{})
	if err != nil {
		t.Fatalf("AddURIOpts(list 无 hint): %v", err)
	}
	if len(task2.URIs) != 1 || task2.URIs[0] != srv.URL+"/list" {
		t.Fatalf("无 Content-Type hint 时不应展开: %v", task2.URIs)
	}
	if got := atomic.LoadInt32(hits); got != 0 {
		t.Fatalf("无 hint 时请求数 = %d, want 0", got)
	}
}

// H-04：清单取回失败 → 建任务失败且不落半成品任务。
func TestMetalinkFetchFailure(t *testing.T) {
	srv, _ := metatestServer(t)
	s, err := New(t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	if _, err := s.AddURIOpts([]string{srv.URL + "/missing.meta4"}, "", "", TaskOpts{}); err == nil {
		t.Fatal("404 清单必须返回错误")
	} else if !strings.Contains(err.Error(), "metalink") {
		t.Fatalf("错误信息应标明 metalink: %v", err)
	}
	if rows := s.List(nil); len(rows) != 0 {
		t.Fatalf("失败时不得落任务: %+v", rows)
	}
}
