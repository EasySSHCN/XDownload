package accel_test

// R-20261205-008（GD-04）验收③：httptest 集成——
//   - 模拟「原站延迟高 + 镜像快」→ accel 注入后任务实际用镜像 URI 完成下载；
//   - enabled=false / 非命中域 → 零注入零 goroutine（零探测流量）；
//   - 全部探测失败 → 维持原样；原站自身最优 → 零注入；
//   - HEAD 被拒时回退 GET Range: bytes=0-1 探测仍可用。
//
// 测试通过 SetTestOverrideFamily 把 httptest 的 127.0.0.1 临时映射进 github
// 域族（生产路径恒为内置域名族，不受影响）。

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xdownload/xdownload/internal/config"
	"github.com/xdownload/xdownload/internal/core/accel"
	"github.com/xdownload/xdownload/internal/core/multiuri"
	"github.com/xdownload/xdownload/internal/core/segmenter"
)

const testFileSize = 1 << 20 // 1MB：<4MB chunk ⇒ NewSegments 收敛为单段（单源确定性）

func testContent() []byte {
	b := make([]byte, testFileSize)
	for i := range b {
		b[i] = byte(i % 251)
	}
	return b
}

type srvStats struct {
	head     atomic.Int64
	probeGet atomic.Int64 // Range: bytes=0-1（accel 探测回退路径）
	dataGet  atomic.Int64 // 其它 Range 请求（segmenter 数据流）
	otherGet atomic.Int64
}

func (s *srvStats) total() int64 {
	return s.head.Load() + s.probeGet.Load() + s.dataGet.Load() + s.otherGet.Load()
}

// newFileServer 构建一个可配置延迟/HEAD 行为的 Range 文件服务器。
func newFileServer(t *testing.T, content []byte, delay time.Duration, rejectHead bool) (*httptest.Server, *srvStats) {
	t.Helper()
	st := &srvStats{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if delay > 0 {
			time.Sleep(delay)
		}
		st := st
		switch {
		case r.Method == http.MethodHead:
			st.head.Add(1)
			if rejectHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(content)))
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("ETag", `"accel-test"`)
			w.WriteHeader(http.StatusOK)
		case r.Header.Get("Range") == "bytes=0-1":
			st.probeGet.Add(1)
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-1/%d", len(content)))
			w.Header().Set("Content-Length", "2")
			w.Header().Set("Accept-Ranges", "bytes")
			w.WriteHeader(http.StatusPartialContent)
			w.Write(content[:2])
		default:
			var start, end int64
			if rng := r.Header.Get("Range"); rng != "" {
				st.dataGet.Add(1)
				fmt.Sscanf(rng, "bytes=%d-%d", &start, &end)
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(content)))
				w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
				w.Header().Set("Accept-Ranges", "bytes")
				w.WriteHeader(http.StatusPartialContent)
				w.Write(content[start : end+1])
			} else {
				st.otherGet.Add(1)
				w.Header().Set("Content-Length", strconv.Itoa(len(content)))
				w.WriteHeader(http.StatusOK)
				w.Write(content)
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv, st
}

// waitInjected 轮询等待 accel 把镜像 URI 注入源池（头插首位）。
func waitInjected(t *testing.T, pool *multiuri.Pool, mirrorURI string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got := pool.Pick()
		if len(got) > 0 && got[0] == mirrorURI {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("镜像 %s 未在 5s 内注入池首（当前池：%v）", mirrorURI, pool.Pick())
}

// ---- 主验收：慢原站 + 快镜像 → 注入后任务实际走镜像完成 ------------------

func TestAccelSlowOriginFastMirrorE2E(t *testing.T) {
	content := testContent()
	originSrv, originStats := newFileServer(t, content, 120*time.Millisecond, false)
	mirrorSrv, mirrorStats := newFileServer(t, content, 0, false)

	accel.SetTestOverrideFamily("127.0.0.1", accel.KindGitHub)
	defer accel.ResetTestOverrideFamilies()
	prev := accel.Snapshot()
	defer accel.Apply(prev)
	accel.Apply(config.AccelCfg{
		Enabled:       true,
		GitHubMirrors: []string{mirrorSrv.URL + "/{url}"}, // prefix 形态覆盖
	})

	started0, injected0 := accel.ProbeStats()
	begin := time.Now()
	pool := multiuri.NewPool([]string{originSrv.URL}) // 任务创建：异步探测，绝不阻塞
	if el := time.Since(begin); el > 80*time.Millisecond {
		t.Fatalf("NewPool 被探测阻塞：%v", el)
	}

	mirrorURI := mirrorSrv.URL + "/" + originSrv.URL // prefix 构造形态
	waitInjected(t, pool, mirrorURI)
	if pool.Pick()[0] != mirrorURI {
		t.Fatalf("镜像必须插在列表头部，got %v", pool.Pick())
	}
	if pool.Trust(mirrorURI) != multiuri.TrustSuggested {
		t.Fatal("注入镜像必须为 suggested 信任级（永不作一致性锚点）")
	}
	if pool.Trust(originSrv.URL) != multiuri.TrustTrusted {
		t.Fatal("原 URL 必须保持 trusted 并保留在列表内作后备")
	}
	if s, i := accel.ProbeStats(); s-started0 != 1 || i-injected0 != 1 {
		t.Fatalf("探测/注入计数不符：startedΔ=%d injectedΔ=%d", s-started0, i-injected0)
	}
	if pool.PickURL() != mirrorURI {
		t.Fatalf("调度器应优先镜像源，got %q", pool.PickURL())
	}
	pool.Done(mirrorURI)

	// 真实任务下载：单段（1MB < 4MB 切片下限），注入后应整体落在镜像上
	dst := filepath.Join(t.TempDir(), "out.bin")
	segs := segmenter.NewSegments(testFileSize, segmenter.InitialSegs)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	err := segmenter.Download(ctx, originSrv.URL, dst,
		&segmenter.ProbeResult{TotalSize: testFileSize, AcceptRanges: true},
		segs, "", "", segmenter.NewHTTPClient(false),
		func(segmenter.Bitmap) {}, segmenter.WithPool(pool))
	if err != nil {
		t.Fatalf("下载失败: %v", err)
	}
	got, rerr := os.ReadFile(dst)
	if rerr != nil {
		t.Fatalf("读产物失败: %v", rerr)
	}
	if !bytes.Equal(got, content) {
		t.Fatalf("产物内容不一致（镜像流可能损坏）")
	}
	if mirrorStats.dataGet.Load() < 1 {
		t.Fatal("镜像服务器未承载任何数据段——任务没有实际使用镜像 URI")
	}
	if originStats.dataGet.Load() != 0 {
		t.Fatalf("原站不应承载数据段（单段全走镜像），dataGet=%d", originStats.dataGet.Load())
	}
	t.Logf("e2e ok: origin(head=%d probeGet=%d) mirror(head=%d probeGet=%d data=%d)",
		originStats.head.Load(), originStats.probeGet.Load(),
		mirrorStats.head.Load(), mirrorStats.probeGet.Load(), mirrorStats.dataGet.Load())
}

// ---- enabled=false：零注入零 goroutine -----------------------------------

func TestAccelDisabledZeroInjection(t *testing.T) {
	content := testContent()
	originSrv, originStats := newFileServer(t, content, 0, false)
	mirrorSrv, mirrorStats := newFileServer(t, content, 0, false)

	accel.SetTestOverrideFamily("127.0.0.1", accel.KindGitHub) // 域命中，仅关总开关
	defer accel.ResetTestOverrideFamilies()
	prev := accel.Snapshot()
	defer accel.Apply(prev)
	accel.Apply(config.AccelCfg{Enabled: false, GitHubMirrors: []string{mirrorSrv.URL + "/{url}"}})

	started0, injected0 := accel.ProbeStats()
	pool := multiuri.NewPool([]string{originSrv.URL})
	time.Sleep(400 * time.Millisecond)

	if s, i := accel.ProbeStats(); s-started0 != 0 || i-injected0 != 0 {
		t.Fatalf("disabled 必须零探测零注入：startedΔ=%d injectedΔ=%d", s-started0, i-injected0)
	}
	if len(pool.Pick()) != 1 {
		t.Fatalf("disabled 必须零注入，池=%v", pool.Pick())
	}
	if originStats.total()+mirrorStats.total() != 0 {
		t.Fatalf("disabled 必须零探测流量：origin=%d mirror=%d",
			originStats.total(), mirrorStats.total())
	}
}

// ---- 非命中域：零注入零 goroutine ----------------------------------------

func TestAccelNonHitDomainZeroInjection(t *testing.T) {
	content := testContent()
	originSrv, originStats := newFileServer(t, content, 0, false)
	mirrorSrv, mirrorStats := newFileServer(t, content, 0, false)

	accel.ResetTestOverrideFamilies() // 不做域族覆盖 → 127.0.0.1 非命中
	defer accel.ResetTestOverrideFamilies()
	prev := accel.Snapshot()
	defer accel.Apply(prev)
	accel.Apply(config.AccelCfg{Enabled: true, GitHubMirrors: []string{mirrorSrv.URL + "/{url}"}})

	started0, _ := accel.ProbeStats()
	pool := multiuri.NewPool([]string{originSrv.URL})
	time.Sleep(400 * time.Millisecond)

	if s, _ := accel.ProbeStats(); s-started0 != 0 {
		t.Fatalf("非命中域不得启动探测 goroutine：startedΔ=%d", s-started0)
	}
	if len(pool.Pick()) != 1 {
		t.Fatalf("非命中域必须零注入，池=%v", pool.Pick())
	}
	if originStats.total()+mirrorStats.total() != 0 {
		t.Fatal("非命中域必须零探测流量")
	}
}

// ---- 全部镜像探测失败 → 维持原样；原站最优 → 零注入 -----------------------

func TestAccelAllMirrorsDeadKeepsOrigin(t *testing.T) {
	content := testContent()
	originSrv, _ := newFileServer(t, content, 0, false)

	accel.SetTestOverrideFamily("127.0.0.1", accel.KindGitHub)
	defer accel.ResetTestOverrideFamilies()
	prev := accel.Snapshot()
	defer accel.Apply(prev)
	// 两个死端口镜像（连接立即失败）
	accel.Apply(config.AccelCfg{
		Enabled:       true,
		GitHubMirrors: []string{"http://127.0.0.1:1/{url}", "http://127.0.0.1:2/{url}"},
	})

	started0, injected0 := accel.ProbeStats()
	pool := multiuri.NewPool([]string{originSrv.URL})
	time.Sleep(600 * time.Millisecond)

	if len(pool.Pick()) != 1 {
		t.Fatalf("全失败必须维持原样，池=%v", pool.Pick())
	}
	if s, i := accel.ProbeStats(); s-started0 != 1 || i-injected0 != 0 {
		t.Fatalf("startedΔ=%d injectedΔ=%d（应 1/0）", s-started0, i-injected0)
	}
}

func TestAccelOriginWinsNoInjection(t *testing.T) {
	content := testContent()
	originSrv, _ := newFileServer(t, content, 0, false)                    // 原站快
	mirrorSrv, _ := newFileServer(t, content, 300*time.Millisecond, false) // 镜像慢

	accel.SetTestOverrideFamily("127.0.0.1", accel.KindGitHub)
	defer accel.ResetTestOverrideFamilies()
	prev := accel.Snapshot()
	defer accel.Apply(prev)
	accel.Apply(config.AccelCfg{Enabled: true, GitHubMirrors: []string{mirrorSrv.URL + "/{url}"}})

	started0, injected0 := accel.ProbeStats()
	pool := multiuri.NewPool([]string{originSrv.URL})
	time.Sleep(900 * time.Millisecond) // 探测完成窗口

	if len(pool.Pick()) != 1 {
		t.Fatalf("原站最优时不得注入镜像，池=%v", pool.Pick())
	}
	if s, i := accel.ProbeStats(); s-started0 != 1 || i-injected0 != 0 {
		t.Fatalf("startedΔ=%d injectedΔ=%d（应 1/0）", s-started0, i-injected0)
	}
}

// ---- HEAD 被拒（405）→ GET Range: bytes=0-1 回退探测仍可用 -----------------

func TestAccelProbeFallsBackToRangeGet(t *testing.T) {
	content := testContent()
	originSrv, _ := newFileServer(t, content, 80*time.Millisecond, false)
	mirrorSrv, mirrorStats := newFileServer(t, content, 0, true) // 拒 HEAD，收 Range 探测

	accel.SetTestOverrideFamily("127.0.0.1", accel.KindGitHub)
	defer accel.ResetTestOverrideFamilies()
	prev := accel.Snapshot()
	defer accel.Apply(prev)
	accel.Apply(config.AccelCfg{Enabled: true, GitHubMirrors: []string{mirrorSrv.URL + "/{url}"}})

	pool := multiuri.NewPool([]string{originSrv.URL})
	mirrorURI := mirrorSrv.URL + "/" + originSrv.URL
	waitInjected(t, pool, mirrorURI)

	if mirrorStats.head.Load() == 0 {
		t.Fatal("镜像应先收到被拒的 HEAD 探测")
	}
	if mirrorStats.probeGet.Load() == 0 {
		t.Fatal("HEAD 被拒后应回退 GET Range: bytes=0-1 探测")
	}
	if pool.PickURL() != mirrorURI {
		t.Fatalf("回退探测胜出的镜像仍应被调度，got %q", pool.PickURL())
	}
	pool.Done(mirrorURI)
}
