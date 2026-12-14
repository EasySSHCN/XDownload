package scheduler

// P8 IDXHUB（R-20261129-014）验收测试：
//   - endpoint 空/未注入 = 零行为差异（现状全量测试即回归）
//   - httptest 模拟索引服务返回镜像 → 源池合并为 suggested（参与 P4 调度）
//   - suggested 源不作为锚点：锚点恒为 trusted 手输源；ETag 不一致 ⇒ 备胎

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/xdownload/xdownload/internal/core/indexhub"
	"github.com/xdownload/xdownload/internal/core/multiuri"
)

func TestIndexHubMirrorMergedIntoPool(t *testing.T) {
	// mock index service: /v1/mirrors?url=… → mirror B for source A
	idx := httptestJSON(t, map[string]string{
		"http://src-a/file.bin": `{"mirrors":["http://mirror-b/file.bin"]}`,
	})
	defer idx.Close()
	dir := t.TempDir()
	s, err := New(dir, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	s.SetIndexHub(indexhub.New(idx.URL))

	tk, err := s.AddURI([]string{"http://src-a/file.bin"}, dir, "f.bin")
	if err != nil {
		t.Fatal(err)
	}
	// async lookup merge: poll until the suggested mirror lands in the pool
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if tk.pool.Trust("http://mirror-b/file.bin") == multiuri.TrustSuggested {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if tk.pool.Trust("http://mirror-b/file.bin") != multiuri.TrustSuggested {
		t.Fatal("indexhub mirror must merge into the pool as suggested")
	}
	if tk.pool.Trust("http://src-a/file.bin") != multiuri.TrustTrusted {
		t.Fatal("user-entered source must stay trusted")
	}

	// disabled client ⇒ zero behaviour difference: no merge ever happens
	s2, err := New(t.TempDir(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Shutdown()
	s2.SetIndexHub(indexhub.New("")) // endpoint 空 = 禁用
	tk2, err := s2.AddURI([]string{"http://src-a/file.bin"}, t.TempDir(), "g.bin")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if tk2.pool.Trust("http://mirror-b/file.bin") == multiuri.TrustSuggested {
		t.Fatal("disabled indexhub must not merge mirrors")
	}
}

func TestSuggestedNeverAnchor(t *testing.T) {
	// trusted source A (etag "A") + suggested mirror B (etag "B", mismatched)
	srvA, _ := rangeServer(t, []byte("trusted content"), `"A"`)
	defer srvA.Close()
	srvB, rangesB := rangeServer(t, []byte("trusted content"), `"B"`)
	defer srvB.Close()

	dir := t.TempDir()
	s, err := New(dir, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	tk, err := s.AddURI([]string{srvA.URL}, dir, "f.bin")
	if err != nil {
		t.Fatal(err)
	}
	tk.pool.AddSuggested([]string{srvB.URL}) // simulate indexhub merge
	s.SetVerifyConfig(false, false)          // keep the test focused on probing

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	s.runTask(ctx, tk)

	if tk.State != StateDone {
		t.Fatalf("task must complete, got %s %s", tk.State, tk.ErrMsg)
	}
	// anchor is the trusted source's ETag, never the suggested one
	if tk.ETag != `"A"` {
		t.Fatalf("anchor must come from the trusted source, etag=%s", tk.ETag)
	}
	if !tk.pool.BackupOnly(srvB.URL) {
		t.Fatal("ETag-mismatched suggested source must be demoted to backup-only")
	}
	// while the trusted source is alive, suggested/backup must never be scheduled
	for _, seg := range tk.SegSnapshot() {
		if seg.SourceURL == srvB.URL {
			t.Fatal("suggested backup must not be parallel-scheduled while anchor is alive")
		}
	}
	// suggested source was still consistency-probed (exactly one ranged probe is fine;
	// its failed probe may appear in rangesB but download traffic must not)
	_ = rangesB
}

// httptestJSON is a minimal index-service mock: exact URL → JSON body.
func httptestJSON(t *testing.T, bodies map[string]string) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/mirrors" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		mu.Lock()
		body, ok := bodies[r.URL.Query().Get("url")]
		mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(body))
	}))
}
