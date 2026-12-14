package scheduler

// scheduler_edit_test.go —— R-20261205-017「任务下载途中编辑链接/请求头/代理，
// 进度不丢失」调度层验收（全部离线，本地 httptest 构造）。
//
// 口径说明（很重要，别把断言读成"整文件来自新源"）：
// 分段下载的位图按分片续传，编辑只换"后续请求打到哪里"——已下载的分片来自
// 旧源、切点之后的分片来自新源，最后一个分片内部还可能是两源混合（暂停瞬间
// 落在片中间）。因此验收断言的是：
//   ① 总完成量不回退（不归零、不重下）；
//   ② 新旧两源都真实贡献了字节，且新源是主力；
//   ③ 文件尺寸/内容结构正确。

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// editTestSize 8MiB：>= segmenter.MinFileToSplit（8MB），会被切成
// 256KB × 32 片（PlanChunkSize），足以让"切点前后"落在不同分片上。
const editTestSize = int64(8 << 20)

// ---- 可控节流的源站 ----

// gatedFileServer 是带"全局字节预算"的源站：预算耗尽后在途响应阻塞
// （模拟源站卡住/极慢），测试据此把下载稳定停在指定进度，再触发编辑。
// budget < 0 表示不限额。
type gatedFileServer struct {
	srv     *httptest.Server
	filler  byte
	size    int64
	mu      sync.Mutex
	budget  int64
	reqs    int
	needHdr map[string]string // 非空时缺头即 403（模拟防盗链闸门）
	gated   int               // 因预算耗尽而阻塞的次数（观测用）
}

func newGatedFileServer(t *testing.T, size int64, filler byte, budget int64, needHdr map[string]string) *gatedFileServer {
	t.Helper()
	g := &gatedFileServer{filler: filler, size: size, budget: budget, needHdr: needHdr}
	g.srv = httptest.NewServer(http.HandlerFunc(g.handle))
	t.Cleanup(g.srv.Close)
	return g
}

// release 放行全部阻塞请求（预算置为不限额）。
func (g *gatedFileServer) release() {
	g.mu.Lock()
	g.budget = -1
	g.mu.Unlock()
}

func (g *gatedFileServer) allow(n int64) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.budget < 0 {
		return true
	}
	if g.budget >= n {
		g.budget -= n
		return true
	}
	return false
}

func (g *gatedFileServer) stats() (reqs, gated int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.reqs, g.gated
}

func (g *gatedFileServer) handle(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.reqs++
	g.mu.Unlock()
	for k, v := range g.needHdr {
		if r.Header.Get(k) != v {
			w.WriteHeader(http.StatusForbidden) // 防盗链闸门：缺任务头即拒
			return
		}
	}
	w.Header().Set("Accept-Ranges", "bytes")
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Length", strconv.FormatInt(g.size, 10))
		w.WriteHeader(http.StatusOK)
		return
	}
	start, end := int64(0), g.size-1
	if rh := r.Header.Get("Range"); rh != "" {
		var s, e int64
		if _, err := fmt.Sscanf(rh, "bytes=%d-%d", &s, &e); err == nil {
			start, end = s, e
			if end > g.size-1 {
				end = g.size - 1
			}
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, g.size))
		w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
		w.WriteHeader(http.StatusPartialContent)
	} else {
		w.Header().Set("Content-Length", strconv.FormatInt(g.size, 10))
		w.WriteHeader(http.StatusOK)
	}
	buf := make([]byte, 32<<10)
	for i := range buf {
		buf[i] = g.filler
	}
	for pos := start; pos <= end; {
		n := int64(len(buf))
		if end-pos+1 < n {
			n = end - pos + 1
		}
		if !g.allow(n) {
			// 预算耗尽：阻塞在途响应（客户端仍在等 body），直到 release 或
			// 请求被取消（暂停/编辑会把 ctx 取消掉）。
			select {
			case <-r.Context().Done():
				return
			case <-time.After(10 * time.Millisecond):
				continue
			}
		}
		if _, err := w.Write(buf[:n]); err != nil {
			return
		}
		pos += n
	}
}

// waitStall 等到任务的完成量停止增长（预算耗尽 → 源站卡住）且已达到 minDone，
// 返回停滞点的完成量。admission 侧的预算按 32KB 粒度扣减，写不满整块就停，
// 所以不能拿"预算值"当精确阈值——用"进度不再变化"作为停滞判据。
func waitStall(t *testing.T, s *Scheduler, id string, minDone int64, quietFor, timeout time.Duration) int64 {
	t.Helper()
	deadline := time.Now().Add(timeout)
	last, lastChange := int64(-1), time.Now()
	for time.Now().Before(deadline) {
		tk := s.Get(id)
		if tk == nil {
			t.Fatalf("task %s disappeared", id)
		}
		if tk.State == StateError {
			t.Fatalf("任务在等待停滞时进入 error: %s", tk.ErrMsg)
		}
		if tk.Done != last {
			last, lastChange = tk.Done, time.Now()
		}
		if last >= minDone && time.Since(lastChange) >= quietFor {
			return last
		}
		time.Sleep(10 * time.Millisecond)
	}
	tk := s.Get(id)
	t.Fatalf("等待进度停滞超时（done=%d state=%s）", tk.Done, tk.State)
	return 0
}

// ---- 验收①：下载中途换源，进度不回退、完成、新源为主力 ----

func TestUpdateTaskSwitchesSourceMidDownload(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	// 旧源：只放行 30% 字节就卡住，把下载钉在 30% 便于确定性地"中途"编辑。
	target := editTestSize * 3 / 10
	oldSrv := newGatedFileServer(t, editTestSize, 'A', target, nil)
	newSrv := newGatedFileServer(t, editTestSize, 'B', -1, nil)

	tk, err := s.AddURI([]string{oldSrv.srv.URL + "/old.bin"}, dir, "swap.bin")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(tk.ID); err != nil {
		t.Fatal(err)
	}

	baseline := waitStall(t, s, tk.ID, editTestSize/5, 400*time.Millisecond, 20*time.Second)
	if baseline < editTestSize/5 {
		t.Fatalf("基线进度异常: done=%d want>=%d", baseline, editTestSize/5)
	}
	if reqs, gated := oldSrv.stats(); gated == 0 && reqs < 5 {
		// gated 计数只反映"撞到预算"的次数，不是必要条件；仅作诊断输出
		t.Logf("旧源请求数=%d gated=%d", reqs, gated)
	}

	// 中途换源（running → 暂停落地 → 换 URIs → 续跑）
	if err := s.UpdateTask(tk.ID, EditPatch{URIs: []string{newSrv.srv.URL + "/new.bin"}}); err != nil {
		t.Fatalf("UpdateTask 失败: %v", err)
	}
	oldSrv.release() // 旧源即使还能连也不再被使用；放行避免连接悬挂

	// 采样到终态：任一采样低于基线即"进度回退"（本次修复的核心不变量）
	minSeen := int64(1 << 62)
	deadline := time.Now().Add(30 * time.Second)
	var final *Task
	for time.Now().Before(deadline) {
		cur := s.Get(tk.ID)
		if cur == nil {
			t.Fatal("task disappeared")
		}
		if cur.Done < minSeen {
			minSeen = cur.Done
		}
		if cur.State == StateDone || cur.State == StateError {
			final = cur
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if final == nil {
		t.Fatalf("任务未在 30s 内收敛（done=%d）", s.Get(tk.ID).Done)
	}
	if final.State != StateDone {
		t.Fatalf("任务状态 = %s err=%s", final.State, final.ErrMsg)
	}
	if minSeen < baseline {
		t.Fatalf("进度回退：基线 %d → 采样最低 %d（换源必须保留已完成分片）", baseline, minSeen)
	}
	if final.Done != final.Total || final.Total != editTestSize {
		t.Fatalf("终态进度异常: done=%d total=%d want=%d", final.Done, final.Total, editTestSize)
	}

	// 文件校验：尺寸正确，两源都贡献字节，新源为主力
	b, err := os.ReadFile(filepath.Join(dir, "swap.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(b)) != editTestSize {
		t.Fatalf("产物尺寸 = %d, want %d", len(b), editTestSize)
	}
	fromOld := int64(bytes.Count(b, []byte{'A'}))
	fromNew := int64(bytes.Count(b, []byte{'B'}))
	if fromOld == 0 {
		t.Fatalf("产物无旧源字节（已有分片被重下了？进度虽未回退但内容被覆盖）")
	}
	if fromNew <= fromOld {
		t.Fatalf("新源字节 %d <= 旧源字节 %d（换源未生效？）", fromNew, fromOld)
	}
	t.Logf("验收①通过：baseline=%d minSeen=%d 旧源字节=%d 新源字节=%d（切点在片边界/片内混合均属预期）",
		baseline, minSeen, fromOld, fromNew)
}

// ---- 验收②：下载途中补齐请求头，新源闸门放行 ----

func TestUpdateTaskAppliesHeaderMidDownload(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	target := editTestSize * 3 / 10
	oldSrv := newGatedFileServer(t, editTestSize, 'A', target, nil)
	// 新源是防盗链闸门站：HEAD/GET 都必须带 X-Test: 1，否则 403。
	newSrv := newGatedFileServer(t, editTestSize, 'B', -1, map[string]string{"X-Test": "1"})

	tk, err := s.AddURI([]string{oldSrv.srv.URL + "/old.bin"}, dir, "hdr.bin")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(tk.ID); err != nil {
		t.Fatal(err)
	}
	waitStall(t, s, tk.ID, editTestSize/5, 400*time.Millisecond, 20*time.Second)

	// 只改链接必然 403 → 在同一次编辑里同时补头
	if err := s.UpdateTask(tk.ID, EditPatch{
		URIs:   []string{newSrv.srv.URL + "/new.bin"},
		Header: map[string]string{"X-Test": "1"},
	}); err != nil {
		t.Fatalf("UpdateTask 失败: %v", err)
	}
	oldSrv.release()

	final := waitSettle(t, s, tk.ID)
	if final.State != StateDone {
		t.Fatalf("任务状态 = %s err=%s（编辑后补齐的 X-Test 头未生效？）", final.State, final.ErrMsg)
	}
	if v := s.Get(tk.ID).Header["X-Test"]; v != "1" {
		t.Fatalf("任务头未落地: %v", s.Get(tk.ID).Header)
	}
	b, err := os.ReadFile(filepath.Join(dir, "hdr.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if int64(bytes.Count(b, []byte{'B'})) == 0 {
		t.Fatal("产物无新源字节")
	}
}

// ---- 验收③：任务级代理 client（缓存/零差异/真实代理生效） ----

func TestUpdateTaskProxyClientFor(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	// 无任务代理 = 现役全局 client（指针相等，零差异）
	global := s.clientFor(nil)
	if global != s.client {
		t.Fatal("无任务代理时必须返回现役全局 client（指针相等）")
	}
	if c := s.clientFor(&Task{ID: "x"}); c != s.client {
		t.Fatal("空 Proxy 的任务必须走全局 client")
	}

	proxyA := "http://127.0.0.1:18080"
	proxyB := "http://127.0.0.1:18081"
	c1 := s.clientFor(&Task{ID: "a", Proxy: proxyA})
	c2 := s.clientFor(&Task{ID: "b", Proxy: proxyA})
	if c1 != c2 {
		t.Fatal("同一代理必须复用同一 client（缓存未生效）")
	}
	if c1 == s.client {
		t.Fatal("有任务代理时不能复用全局 client")
	}
	if c3 := s.clientFor(&Task{ID: "c", Proxy: proxyB}); c3 == c1 {
		t.Fatal("不同代理必须构建不同 client")
	}

	// Transport 层代理确实生效（不经网络即可断言）
	tr, ok := c1.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("代理 client 的 Transport 类型 = %T, want *http.Transport（go 指纹路径）", c1.Transport)
	}
	if tr.Proxy == nil {
		t.Fatal("Transport.Proxy 为 nil —— 任务代理没有进入传输层")
	}
	u, err := tr.Proxy(httptest.NewRequest(http.MethodGet, "http://example.com/x", nil))
	if err != nil || u == nil || u.String() != proxyA {
		t.Fatalf("Transport.Proxy 解析 = %v err=%v, want %s", u, err, proxyA)
	}

	// 缓存上限：10 个不同代理只留 maxProxyClients 个
	for i := 0; i < 10; i++ {
		s.clientFor(&Task{ID: fmt.Sprint(i), Proxy: fmt.Sprintf("http://127.0.0.1:%d", 20000+i)})
	}
	s.proxyMu.Lock()
	n := len(s.proxyClients)
	order := len(s.proxyOrder)
	s.proxyMu.Unlock()
	if n > maxProxyClients || order > maxProxyClients {
		t.Fatalf("代理 client 缓存 = %d 项（order=%d），超过上限 %d", n, order, maxProxyClients)
	}

	// 非法代理：不 panic，退回全局 client
	if c := s.clientFor(&Task{ID: "bad", Proxy: "://nope"}); c != s.client {
		t.Fatal("非法代理应退回全局 client")
	}
}

// TestUpdateTaskProxyRoutesThroughProxy 端到端：任务级代理真的走了代理，
// 且任务能正常完成（代理 = 最小 HTTP 转发/CONNECT 代理，本地监听）。
func TestUpdateTaskProxyRoutesThroughProxy(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	payload := bytes.Repeat([]byte("PROXY-BODY-"), 4096) // 48KB（单分片小文件）
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		w.Write(payload)
	}))
	t.Cleanup(target.Close)

	proxy := newTestProxy(t)

	tk, err := s.AddURI([]string{target.URL + "/p.bin"}, dir, "p.bin")
	if err != nil {
		t.Fatal(err)
	}
	// 未启动的任务（probing 无运行实例）直接编辑代理
	if err := s.UpdateTask(tk.ID, EditPatch{Proxy: proxy.url}); err != nil {
		t.Fatalf("UpdateTask 失败: %v", err)
	}
	if got := s.ProxyOf(tk.ID); got != proxy.url {
		t.Fatalf("ProxyOf = %q, want %q", got, proxy.url)
	}
	// RV-20261213（复审 F2）：UpdateTask 在 orig==probing 分支已按"改完自动
	// 恢复运行"起过一轮，这里的二次 Start 属于重复启动——Start 现在对该情形
	// 返回 ErrAlreadyStarting（旧实现静默 nil）。任务在跑即本用例的期望状态，
	// 故只容忍这一个错误。
	if err := s.Start(tk.ID); err != nil && !errors.Is(err, ErrAlreadyStarting) {
		t.Fatal(err)
	}
	final := waitSettle(t, s, tk.ID)
	if final.State != StateDone {
		t.Fatalf("任务状态 = %s err=%s", final.State, final.ErrMsg)
	}
	if got := proxy.count(); got == 0 {
		t.Fatal("代理未收到任何请求 —— 任务级代理未生效（直连了源站）")
	}
	b, err := os.ReadFile(filepath.Join(dir, "p.bin"))
	if err != nil || !bytes.Equal(b, payload) {
		t.Fatalf("产物不一致: %d bytes, err=%v", len(b), err)
	}
	t.Logf("经代理的请求数 = %d", proxy.count())
}

// ---- 验收④：校验与非法输入 ----

func TestUpdateTaskValidation(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	// paused 任务（不发请求、不启动）
	tk, err := s.AddURI([]string{"http://127.0.0.1:9/a.bin"}, dir, "v.bin")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Pause(tk.ID); err != nil {
		t.Fatal(err)
	}

	t.Run("不存在 gid", func(t *testing.T) {
		if err := s.UpdateTask("no-such-gid", EditPatch{URIs: []string{"http://x/y"}}); err == nil {
			t.Fatal("不存在的 gid 必须报错")
		}
	})

	t.Run("非法 scheme 拒绝", func(t *testing.T) {
		err := s.UpdateTask(tk.ID, EditPatch{URIs: []string{"javascript:alert(1)"}})
		if err == nil || !strings.Contains(err.Error(), "协议") {
			t.Fatalf("err = %v, want 协议不受支持", err)
		}
		if err := s.UpdateTask(tk.ID, EditPatch{URIs: []string{"http://ok.example/a", "gopher://bad/b"}}); err == nil {
			t.Fatal("任一 URI scheme 非法必须整体拒绝")
		}
		if got := s.Get(tk.ID).URIs; len(got) != 1 || got[0] != "http://127.0.0.1:9/a.bin" {
			t.Fatalf("校验失败时任务不得被改动: %v", got)
		}
	})

	t.Run("magnet 拒绝（新配置）", func(t *testing.T) {
		err := s.UpdateTask(tk.ID, EditPatch{URIs: []string{"magnet:?xt=urn:btih:deadbeef"}})
		if err == nil || !strings.Contains(err.Error(), "磁力") {
			t.Fatalf("err = %v, want 磁力链接拒绝", err)
		}
	})

	t.Run("magnet 任务拒绝编辑", func(t *testing.T) {
		mt, err := s.AddURI([]string{"magnet:?xt=urn:btih:cafebabe"}, dir, "t.torrent")
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Pause(mt.ID); err != nil {
			t.Fatal(err)
		}
		got := s.UpdateTask(mt.ID, EditPatch{URIs: []string{"http://ok.example/f"}})
		if !errors.Is(got, ErrEditBT) {
			t.Fatalf("err = %v, want ErrEditBT", got)
		}
	})

	t.Run("空 urls 允许（只改头/代理）", func(t *testing.T) {
		if err := s.UpdateTask(tk.ID, EditPatch{Proxy: "socks5://127.0.0.1:1080"}); err != nil {
			t.Fatalf("只改代理应成功: %v", err)
		}
		if got := s.ProxyOf(tk.ID); got != "socks5://127.0.0.1:1080" {
			t.Fatalf("proxy = %q", got)
		}
		// 清空代理
		if err := s.UpdateTask(tk.ID, EditPatch{}); err != nil {
			t.Fatalf("清空代理应成功: %v", err)
		}
		if got := s.ProxyOf(tk.ID); got != "" {
			t.Fatalf("proxy 应被清空, got %q", got)
		}
	})

	t.Run("非法代理拒绝", func(t *testing.T) {
		if err := s.UpdateTask(tk.ID, EditPatch{Proxy: "ftp://127.0.0.1:21"}); err == nil {
			t.Fatal("代理协议非法必须报错")
		}
		if err := s.UpdateTask(tk.ID, EditPatch{Proxy: "http://"}); err == nil {
			t.Fatal("代理缺 host:port 必须报错")
		}
	})

	t.Run("非法头拒绝", func(t *testing.T) {
		if err := s.UpdateTask(tk.ID, EditPatch{Header: map[string]string{"Bad Name": "v"}}); err == nil {
			t.Fatal("非法头名必须报错")
		}
		if err := s.UpdateTask(tk.ID, EditPatch{Header: map[string]string{"X-Evil": "a\r\nInjected: 1"}}); err == nil {
			t.Fatal("头注入形态必须报错")
		}
	})

	t.Run("头合并/删除/清空", func(t *testing.T) {
		if err := s.UpdateTask(tk.ID, EditPatch{Header: map[string]string{"X-Keep": "1", "X-Drop": "2"}}); err != nil {
			t.Fatal(err)
		}
		h := s.Get(tk.ID).Header
		if h["X-Keep"] != "1" || h["X-Drop"] != "2" {
			t.Fatalf("header = %v", h)
		}
		// 值为空串 = 删除该键；其余保留
		if err := s.UpdateTask(tk.ID, EditPatch{Header: map[string]string{"X-Drop": ""}}); err != nil {
			t.Fatal(err)
		}
		h = s.Get(tk.ID).Header
		if _, ok := h["X-Drop"]; ok {
			t.Fatalf("X-Drop 应被删除: %v", h)
		}
		if h["X-Keep"] != "1" {
			t.Fatalf("X-Keep 应保留: %v", h)
		}
		// 空 map = 清空
		if err := s.UpdateTask(tk.ID, EditPatch{Header: map[string]string{}}); err != nil {
			t.Fatal(err)
		}
		if h := s.Get(tk.ID).Header; h != nil {
			t.Fatalf("空 map 应清空头, got %v", h)
		}
	})

	t.Run("done 拒绝", func(t *testing.T) {
		done := &Task{ID: "done-gid", URIs: []string{"http://127.0.0.1:9/z"}, State: StateDone}
		s.mu.Lock()
		s.tasks[done.ID] = done
		s.order = append(s.order, done.ID)
		s.mu.Unlock()
		got := s.UpdateTask(done.ID, EditPatch{URIs: []string{"http://ok.example/z"}})
		if !errors.Is(got, ErrEditDone) {
			t.Fatalf("err = %v, want ErrEditDone", got)
		}
	})

	t.Run("paused 编辑后保持 paused", func(t *testing.T) {
		if err := s.UpdateTask(tk.ID, EditPatch{URIs: []string{"http://127.0.0.1:9/b.bin"}}); err != nil {
			t.Fatal(err)
		}
		cur := s.Get(tk.ID)
		if cur.State != StatePaused {
			t.Fatalf("paused 任务编辑后状态 = %s, want paused（不自动启动）", cur.State)
		}
		if len(cur.URIs) != 1 || cur.URIs[0] != "http://127.0.0.1:9/b.bin" {
			t.Fatalf("URIs = %v", cur.URIs)
		}
	})
}

// ---- 验收⑤：任务级代理/头落盘 → 重启恢复 ----

func TestUpdateTaskPersistRestoreProxy(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	tk, err := s.AddURI([]string{"http://127.0.0.1:9/rt.bin"}, dir, "rt.bin")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Pause(tk.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateTask(tk.ID, EditPatch{
		URIs:   []string{"http://127.0.0.1:9/rt2.bin"},
		Header: map[string]string{"X-Rt": "1"},
		Proxy:  "http://127.0.0.1:7890",
	}); err != nil {
		t.Fatal(err)
	}
	s.persist(tk) // 与既有落盘口径一致（UpdateTask 内部已 Flush，这里再确保一次）
	s.store.Flush()
	s.Shutdown()

	s2, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Shutdown()
	got := s2.Get(tk.ID)
	if got == nil {
		t.Fatal("重启后任务丢失")
	}
	if got.Proxy != "http://127.0.0.1:7890" {
		t.Fatalf("恢复的 proxy = %q", got.Proxy)
	}
	if got.Header["X-Rt"] != "1" {
		t.Fatalf("恢复的 header = %v", got.Header)
	}
	if len(got.URIs) != 1 || got.URIs[0] != "http://127.0.0.1:9/rt2.bin" {
		t.Fatalf("恢复的 uris = %v", got.URIs)
	}
}

// 旧存档（无 proxy 字段）恢复 → 空串 = 全局语义，零行为差异。
func TestRestoreLegacyRowWithoutProxy(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "db")
	if err := os.MkdirAll(db, 0o755); err != nil {
		t.Fatal(err)
	}
	legacy := `[{"id":"legacy2","uris":"[\"http://127.0.0.1:9/x.bin\"]","state":"done","dir":"X:\\d","out":"x.bin","total":10,"done":10,"etag":"","last_modified":"","created_at":1700000000,"updated_at":1700000000}]`
	if err := os.WriteFile(filepath.Join(db, "tasks.json"), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	tk := s.Get("legacy2")
	if tk == nil {
		t.Fatal("legacy 任务未恢复")
	}
	if tk.Proxy != "" {
		t.Fatalf("旧存档 proxy = %q, want 空串（全局语义）", tk.Proxy)
	}
	if c := s.clientFor(tk); c != s.client {
		t.Fatal("旧存档任务应走全局 client")
	}
}

// ---- 最小 HTTP 代理（CONNECT 隧道 + absolute-form 转发） ----

type testProxy struct {
	ln     net.Listener
	url    string
	client *http.Client
	mu     sync.Mutex
	seen   []string
}

func newTestProxy(t *testing.T) *testProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &testProxy{
		ln:     ln,
		url:    "http://" + ln.Addr().String(),
		client: &http.Client{Transport: &http.Transport{}},
	}
	go p.serve()
	t.Cleanup(func() { ln.Close() })
	return p
}

func (p *testProxy) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.seen)
}

func (p *testProxy) serve() {
	for {
		c, err := p.ln.Accept()
		if err != nil {
			return
		}
		go p.handle(c)
	}
}

func (p *testProxy) handle(c net.Conn) {
	defer c.Close()
	br := bufio.NewReader(c)
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	p.mu.Lock()
	p.seen = append(p.seen, req.Method+" "+req.URL.String())
	p.mu.Unlock()

	if req.Method == http.MethodConnect { // https 隧道透传
		up, err := net.DialTimeout("tcp", req.Host, 5*time.Second)
		if err != nil {
			io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
			return
		}
		defer up.Close()
		io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\n")
		go func() { io.Copy(up, br); up.Close() }()
		io.Copy(c, up)
		return
	}
	// absolute-form（http:// 明文）：代发一次并把响应原样写回
	out, err := http.NewRequestWithContext(context.Background(), req.Method, req.URL.String(), nil)
	if err != nil {
		io.WriteString(c, "HTTP/1.1 400 Bad Request\r\n\r\n")
		return
	}
	out.Header = req.Header.Clone()
	resp, err := p.client.Do(out)
	if err != nil {
		io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
		return
	}
	defer resp.Body.Close()
	resp.Write(c)
}

// REVIEW-FIX-20261211（回归）：error 态编辑必须真正重试。
// 旧实现直接 Start 会被 "t.cancel != nil → already running" 门短路，任务停在
// error 却向调用方返回成功（假成功）。修复后按 Pause→Start 两步复位。
func TestUpdateTaskOnErrorRestarts(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	good := newGatedFileServer(t, 64*1024, 'G', -1, nil)
	// 不可达源：连接被拒 → 任务进入 error
	tk, err := s.AddURI([]string{"http://127.0.0.1:1/never.bin"}, dir, "retry.bin")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(tk.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		cur := s.Get(tk.ID)
		if cur != nil && cur.State == StateError {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if cur := s.Get(tk.ID); cur == nil || cur.State != StateError {
		t.Fatalf("前置条件：任务应进入 error，实际 %+v", cur)
	}

	if err := s.UpdateTask(tk.ID, EditPatch{URIs: []string{good.srv.URL + "/ok.bin"}}); err != nil {
		t.Fatalf("UpdateTask 失败: %v", err)
	}
	good.release()
	for time.Now().Before(deadline) {
		cur := s.Get(tk.ID)
		if cur == nil {
			t.Fatal("task disappeared")
		}
		if cur.State == StateDone {
			return
		}
		if cur.State == StateError {
			t.Fatalf("error 态编辑后仍失败: %s", cur.ErrMsg)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("error 态编辑后任务未在限时内完成（假成功回归）：state=%v", s.Get(tk.ID).State)
}
