package rpc

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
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
	// 指纹由终态后的后台异步校验落定（P5 ①④：Done 先于 Verified——与
	// scheduler 包 TestBackgroundVerify... 同一时序）。全量并行跑时校验常晚于
	// done 到达，裸断言是既有时序抖动（R-20261207-009/010 终审加固：有界轮询）。
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if tk = sched.Get(gid); tk != nil && tk.Fingerprint != nil && tk.Fingerprint.SHA256 != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if tk == nil || tk.Fingerprint == nil || tk.Fingerprint.SHA256 == "" {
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
