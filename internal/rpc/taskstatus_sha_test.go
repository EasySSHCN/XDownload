package rpc

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// beta-1 内测回归（GD-07 R-20261205-011）：完成任务后 taskStatus 必须暴露
// sha256/integrity 字段（前端校验粘贴对比的数据源）。
func TestTaskStatusExposesSHA256(t *testing.T) {
	s, sched, dir := newTestServer(t)
	content := "hello-sha256-exposure"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(len(content)))
		w.Write([]byte(content))
	}))
	defer srv.Close()

	resp := call(t, s, "aria2.addUri", []string{srv.URL + "/f.bin"}, map[string]any{"dir": dir, "out": "f.bin"})
	if resp.Error != nil {
		t.Fatalf("add err: %v", resp.Error)
	}
	gid := fmt.Sprint(resp.Result)
	tk := waitTaskDone(t, sched, gid)
	if tk.Fingerprint == nil || tk.Fingerprint.SHA256 == "" {
		t.Fatal("fingerprint missing after done")
	}
	st := taskStatus(tk)
	if st["sha256"] != tk.Fingerprint.SHA256 {
		t.Fatalf("taskStatus sha256 = %v, want %q", st["sha256"], tk.Fingerprint.SHA256)
	}
	// 落盘产物哈希一致性
	b, err := os.ReadFile(filepath.Join(dir, "f.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != content {
		t.Fatal("content mismatch")
	}
}
