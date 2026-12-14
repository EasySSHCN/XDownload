package rpc

// H-04 接入路径端到端验收（离线：httptest 提供 .meta4 清单，不触外网）：
// 走完整的 aria2.addUri → prepareAdd（Content-Type 探测）→ scheduler.AddURIOpts
// 链路，断言"多镜像 URI 任务 + sha-256 记录"与"非 metalink 输入零差异"。

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

const rpcMetaLinkDoc = `<?xml version="1.0" encoding="UTF-8"?>
<metalink xmlns="urn:ietf:params:xml:ns:metalink">
  <file name="example.iso" size="4">
    <hash type="sha-256">abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789</hash>
    <url priority="2">%s/mirror-b.bin</url>
    <url priority="1">%s/mirror-a.bin</url>
  </file>
</metalink>`

func newMetaLinkRPCServer(t *testing.T) (*httptest.Server, *int32) {
	t.Helper()
	var listHits int32
	var srv *httptest.Server
	mux := http.NewServeMux()
	doc := func(base string) []byte {
		return []byte(fmt.Sprintf(rpcMetaLinkDoc, base, base))
	}
	mux.HandleFunc("/list", func(w http.ResponseWriter, r *http.Request) { // 无后缀 → 只能靠 Content-Type 识别
		atomic.AddInt32(&listHits, 1)
		w.Header().Set("Content-Type", "application/metalink4+xml")
		w.Write(doc("http://" + r.Host))
	})
	mux.HandleFunc("/mirror.meta4", func(w http.ResponseWriter, r *http.Request) { // 后缀识别
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write(doc("http://" + r.Host))
	})
	mux.HandleFunc("/mirror-a.bin", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("data")) })
	mux.HandleFunc("/mirror-b.bin", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("data")) })
	mux.HandleFunc("/plain.bin", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write([]byte("data"))
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &listHits
}

// H-04：Content-Type: application/metalink4+xml（无 .meta4 后缀）→ 多镜像任务。
func TestAria2AddUriMetalinkContentTypeExpands(t *testing.T) {
	srv, hits := newMetaLinkRPCServer(t)
	s, sched, dir := newTestServer(t)

	resp := call(t, s, "aria2.addUri", []string{srv.URL + "/list"}, map[string]any{"dir": dir, "out": "ml.iso"})
	if resp.Error != nil {
		t.Fatalf("addUri err = %v", resp.Error)
	}
	task := sched.Get(fmt.Sprint(resp.Result))
	if task == nil {
		t.Fatal("任务未创建")
	}
	if len(task.URIs) != 2 ||
		task.URIs[0] != srv.URL+"/mirror-a.bin" ||
		task.URIs[1] != srv.URL+"/mirror-b.bin" {
		t.Fatalf("URIs = %v, want priority 升序的两个镜像", task.URIs)
	}
	const wantSHA = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	if got := task.MetaLinkHashes["sha-256"]; got != wantSHA {
		t.Fatalf("MetaLinkHashes[sha-256] = %q, want %q", got, wantSHA)
	}
	if task.Out != "ml.iso" {
		t.Fatalf("Out = %q, want 显式 ml.iso（用户显式名优先于清单名）", task.Out)
	}
	// 一次 m3u8/清单识别探测 + 一次清单文档取回（解析必须取到文档），共 2 次。
	// 关键断言是"没有为识别 metalink 额外多发一次探测"（探测仍只有 1 次）。
	if got := atomic.LoadInt32(hits); got != 2 {
		t.Fatalf("清单地址请求次数 = %d, want 2（1 次识别探测 + 1 次取文档）", got)
	}
}

// H-04：.meta4 后缀 → 展开（后缀判定优先于 Content-Type）。
func TestAria2AddUriMetalinkSuffixExpands(t *testing.T) {
	srv, _ := newMetaLinkRPCServer(t)
	s, sched, dir := newTestServer(t)

	resp := call(t, s, "aria2.addUri", []string{srv.URL + "/mirror.meta4"}, map[string]any{"dir": dir})
	if resp.Error != nil {
		t.Fatalf("addUri err = %v", resp.Error)
	}
	task := sched.Get(fmt.Sprint(resp.Result))
	if task == nil {
		t.Fatal("任务未创建")
	}
	if len(task.URIs) != 2 {
		t.Fatalf("URIs = %v, want 2 个镜像", task.URIs)
	}
	if task.MetaLinkHashes["sha-256"] == "" {
		t.Fatal("缺 sha-256 记录")
	}
	// 未显式给 out → 清单声明名优先于 "mirror.meta4" 推导名。
	if task.Out != "example.iso" {
		t.Fatalf("Out = %q, want example.iso（清单 <file name>）", task.Out)
	}
}

// H-04 零差异：普通 URL 的 aria2.addUri 行为不变（单 URI、无 hash 字段）。
func TestAria2AddUriPlainUnchanged(t *testing.T) {
	srv, _ := newMetaLinkRPCServer(t)
	s, sched, dir := newTestServer(t)

	resp := call(t, s, "aria2.addUri", []string{srv.URL + "/plain.bin"}, map[string]any{"dir": dir, "out": "p.bin"})
	if resp.Error != nil {
		t.Fatalf("addUri err = %v", resp.Error)
	}
	task := sched.Get(fmt.Sprint(resp.Result))
	if task == nil {
		t.Fatal("任务未创建")
	}
	if len(task.URIs) != 1 || task.URIs[0] != srv.URL+"/plain.bin" {
		t.Fatalf("URIs = %v, want 原样单 URI", task.URIs)
	}
	if task.MetaLinkHashes != nil {
		t.Fatalf("MetaLinkHashes = %v, want nil", task.MetaLinkHashes)
	}
	if task.Out != "p.bin" {
		t.Fatalf("Out = %q, want p.bin", task.Out)
	}
}
