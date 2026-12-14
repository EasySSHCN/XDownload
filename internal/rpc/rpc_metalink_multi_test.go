package rpc

// H-04b 协议兼容验收：一个 metalink 文档含多个 <file> 时，调度层展开成多个
// 任务，但 **aria2.addUri 仍只返回一个 gid（字符串）**——返回的是首个任务，
// 其余任务靠 Task.MetaLinkGroup 反查（协议方法签名/返回形态零改动）。

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

const rpcMultiFileDoc = `<?xml version="1.0" encoding="UTF-8"?>
<metalink xmlns="urn:ietf:params:xml:ns:metalink">
  <file name="one.bin" size="4">
    <url priority="1">%s/one-a.bin</url>
    <url priority="2">%s/one-b.bin</url>
  </file>
  <file name="two.bin" size="4">
    <url priority="1">%s/two-a.bin</url>
    <url priority="2">%s/two-b.bin</url>
  </file>
</metalink>`

func newMultiFileRPCServer(t *testing.T) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/multi.meta4", func(w http.ResponseWriter, r *http.Request) {
		base := "http://" + r.Host
		w.Header().Set("Content-Type", "application/metalink4+xml")
		fmt.Fprintf(w, rpcMultiFileDoc, base, base, base, base)
	})
	for _, name := range []string{"one-a.bin", "one-b.bin", "two-a.bin", "two-b.bin"} {
		n := name
		mux.HandleFunc("/"+n, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write([]byte("data"))
		})
	}
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// H-04b 验收①（协议侧）：多 <file> → 多任务，addUri 只回首个 gid（字符串）。
func TestAria2AddUriMultiFileReturnsSingleGid(t *testing.T) {
	srv := newMultiFileRPCServer(t)
	s, sched, dir := newTestServer(t)

	resp := call(t, s, "aria2.addUri", []string{srv.URL + "/multi.meta4"}, map[string]any{"dir": dir})
	if resp.Error != nil {
		t.Fatalf("addUri err = %v", resp.Error)
	}
	gid, ok := resp.Result.(string)
	if !ok {
		t.Fatalf("aria2.addUri 必须返回单个 gid 字符串，got %T", resp.Result)
	}
	task := sched.Get(gid)
	if task == nil {
		t.Fatalf("返回的 gid %q 没有对应任务", gid)
	}
	all := sched.List(nil)
	if len(all) != 2 {
		t.Fatalf("任务数 = %d, want 2（每个 <file> 一个任务）", len(all))
	}
	if all[0].ID != gid {
		t.Fatalf("返回的 gid 应为首个任务：got %s want %s", gid, all[0].ID)
	}
	group := task.MetaLinkGroup
	if group == "" {
		t.Fatal("多文件任务必须带 MetaLinkGroup（供后续反查同组任务）")
	}
	for _, tk := range all {
		if tk.MetaLinkGroup != group {
			t.Fatalf("同文档任务组标记不一致：%q vs %q", group, tk.MetaLinkGroup)
		}
	}
	// 每个任务只带自己那个 <file> 的镜像。
	if len(task.URIs) != 2 {
		t.Fatalf("首个任务 URIs = %v, want 2 个镜像", task.URIs)
	}
	if task.Out != "one.bin" {
		t.Fatalf("首个任务 Out = %q, want one.bin", task.Out)
	}
}
