package scheduler

// hls_race_test.go —— RV-20261213 复审阻断 B-1 的回归用例。
//
// 被保护的修复：awaitPrevRun（scheduler.go）。Pause 只做 cancel + 清 t.cancel，
// 运行 goroutine 还要收尾（在途分片正在写 seg_*.done.part，或正把它 rename 成
// seg_*.done）。若 Start 不等上一次 runDone 关闭就起第二个引擎，两次运行共用
// 同一 dst 的 .hlsparts 临时目录：Windows 上 Go 的 open 不带 FILE_SHARE_DELETE，
// rename 期间对同名 .part 的 open/rename 直接 sharing violation
// （"The process cannot access the file because it is being used by another
// process" / "另一个程序正在使用此文件"），恢复轮被误判 error。
//
// 判据（B-1 的交付判据）：
//  ① 全程不得出现 sharing violation 类错误、任务不得被误判 error；
//  ② 每轮 Pause + 并发 Start 之后，任务状态与 cancel 槽一致——不出现
//     "StatePaused 但 cancel 非空"（槽被释放后状态又被旧写入覆盖成 paused）；
//  ③ Pause 后的新运行**不得在上一次运行退出前发起清单请求**（awaitPrevRun
//     的契约本身：新引擎不得与旧引擎时间重叠）——这条是本用例的确定性判据，
//     不依赖 Windows 是否恰好在那一轮报出共享冲突；
//  ④ 反复 Pause/立即 Start（20 轮 × 4 并发 Start）之后仍跑到 complete，
//     成品与源分片拼接逐字节一致（并发双引擎会串字节/截断）。
//
// 为什么用「清单请求」当观测点：VOD 任务每次运行只拉一次清单（ProbeLive 一次、
// 引擎复用 FirstPlaylist），所以 Pause 之后出现的清单请求必定属于新运行；旧运行
// 在取消后不会再发清单。传输层包装（raceProbeTransport）在请求发生的瞬间用
// 非阻塞 select 检查"上一次运行的 runDone 是否已关闭"，与调度器内部状态无关。
//
// 取消延迟（runTailDelay）：真实网络里 ctx 取消对在途响应体的收尾不是瞬间的
// （这正是共享冲突的窗口）。包装体在"读失败且 ctx 已取消"时确定性停 runTailDelay
// 再返回，于是旧运行的收尾时长可控——负向验证（把 awaitPrevRun 首行改成
// `return true`）因此必然变红，而不是靠运气撞上文件锁。
//
// RV-20261213-flake（本用例自身的两处时间敏感，均已改成事件驱动/结构化判据）：
//
//  ① "task did not settle"：旧实现用包内 settle()（20s 固定预算轮询终态）
//     收尾。实测末尾那次全量下载要写的分片文件是 400 个 2KB 小文件，服务端
//     每片还有 hlsRaceSegWritePause 的停顿；跑满 4 worker 的理论下限≈2s，
//     但 Windows 上每个 .part/.done 新建都会被实时扫描（Defender/索引器）拦一下，
//     单跑实测 3~14s、`go test ./...` 满载（19 个包同时压盘）时曾达 24s>20s →
//     假红。现在改为**等运行 goroutine 的退出事件**（runDone 关闭：终态已在
//     runHLSTask 内落定），settleBackstop 只做死锁护栏；同时轮次循环结束后
//     关掉服务端的分片停顿（**只在收尾阶段**，Pause 落在"响应体在途"的窗口
//     全部发生在轮次循环内，收尾提速不影响任何一条判据）。
//     注意：判据一条没动——终态必须是 done、成品必须逐字节一致、不得出现
//     共享冲突、任务不得被误判 error。
//
//  ② 假"重叠"：runHLSTask 先置 State=StateRunning（waitTaskLive 看到的就是
//     这个）再 persist 落盘，之后才走到 ProbeLive 发清单请求。机器忙时这个
//     窗口被拉长：本轮那次运行被 Pause 取消后，它**临终**的那次清单请求才送到
//     传输层，于是"prev 未关闭 + 有清单请求"同时成立 —— 但该请求的 ctx 已经
//     是取消态，它属于正在退出的旧运行，不可能是新运行的第一个清单请求
//     （新运行的 ctx 由 beginRun 现场创建，到下一轮 Pause 前一直是活的）。
//     探针按 ctx 状态区分这两者：只把"prev 未关闭且 ctx 仍活着"的清单请求
//     计为重叠。这不会削弱判别力——把 awaitPrevRun 短路成 `return true` 时，
//     新运行带着**活 ctx** 立刻发清单请求，而旧运行还要收尾几十毫秒，必然命中。

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	// hlsRaceSegments 分片数：必须远大于「20 轮快速 Pause 能推进的片数」，
	// 否则循环中途任务就已 done，后面的轮次测不到"Pause 后立即 Start"的窗口。
	hlsRaceSegments = 400
	// hlsRaceSegWritePause 单个分片响应两段写之间的停顿：让 4 个分片 worker
	// 在任意时刻都处于"响应体在途"，Pause 因此总是落在真实写入窗口里。
	hlsRaceSegWritePause = 20 * time.Millisecond
	// runTailDelay ctx 取消后在途响应体收尾的确定性延迟（见文件头说明）。
	runTailDelay = 40 * time.Millisecond
	// settleBackstop 终态等待的**死锁护栏**（不是"等待预算"）：终态由运行
	// goroutine 的退出事件（runDone 关闭）驱动，这里只在"事件永远不来"时失败
	// 并打印现场。取值远大于实测最坏值（满载 24s），留足 CI 抖动余量。
	settleBackstop = 180 * time.Second
	// slotReleaseBackstop 终态之后运行槽释放（endRun）的条件等待上限：endRun
	// 紧跟 close(runDone) 执行且不碰 IO，正常在微秒级完成；这里同样只是护栏。
	slotReleaseBackstop = 60 * time.Second
)

// violationMarkers sharing violation 一类错误的关键字（英文 + 中文 Windows）。
var violationMarkers = []string{
	"used by another process",
	"sharing violation",
	"另一个程序正在使用此文件",
	"进程无法访问",
}

// isViolation 判定错误文本是否属于 B-1 要防的共享冲突类错误。
func isViolation(msg string) bool {
	low := strings.ToLower(msg)
	for _, m := range violationMarkers {
		if strings.Contains(low, strings.ToLower(m)) {
			return true
		}
	}
	return false
}

// delayedBody 在"读失败且请求 ctx 已取消"时延迟返回错误（见文件头 runTailDelay
// 说明）。只影响取消路径，正常分片下载零变化。
type delayedBody struct {
	rc   io.ReadCloser
	ctx  context.Context
	once sync.Once
}

func (b *delayedBody) Read(p []byte) (int, error) {
	n, err := b.rc.Read(p)
	if err != nil && b.ctx != nil && b.ctx.Err() != nil {
		b.once.Do(func() { time.Sleep(runTailDelay) })
	}
	return n, err
}

func (b *delayedBody) Close() error { return b.rc.Close() }

// raceProbeTransport 观测"新运行是否与旧运行重叠"：布防后每个清单请求都要
// 发生在 prev（上一次运行的 runDone）关闭之后，否则计一次违约。
//
// RV-20261213-flake：prev 未关闭时的清单请求要按**请求 ctx 是否已取消**分流
// （见文件头 ②）：已取消 = 正在退出的旧运行的临终请求（合规）；ctx 仍活着 =
// 新运行抢在旧运行退出前发的清单请求（违约）。
type raceProbeTransport struct {
	base http.RoundTripper

	mu      sync.Mutex
	prev    chan struct{}
	overlap int
	// overlapCancelled 只做诊断：被判为"旧运行临终请求"（ctx 已取消）的次数。
	overlapCancelled int
}

// arm 布防：prev = 即将被 Pause 掉的这次运行的退出信号。
func (rt *raceProbeTransport) arm(prev chan struct{}) {
	rt.mu.Lock()
	rt.prev = prev
	rt.mu.Unlock()
}

// overlaps 返回"清单请求早于上一次运行退出"的累计次数。
func (rt *raceProbeTransport) overlaps() int {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.overlap
}

// cancelledOverlaps 返回被判为"旧运行临终请求"（ctx 已取消）的次数，仅用于
// 失败信息里说明为什么它们不计违约（RV-20261213-flake）。
func (rt *raceProbeTransport) cancelledOverlaps() int {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.overlapCancelled
}

func (rt *raceProbeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if strings.Contains(req.URL.Path, ".m3u8") {
		rt.mu.Lock()
		prev := rt.prev
		if prev != nil {
			select {
			case <-prev: // 上一次运行已退出 → 合规（awaitPrevRun 生效）
			default: // 旧运行还活着：按 ctx 状态区分"旧运行的临终请求"与"新运行抢跑"
				if req.Context().Err() != nil {
					// RV-20261213-flake：被 Pause 取消的旧运行在收尾途中才把
					// 它的清单请求送进传输层（State=Running 先于 ProbeLive，
					// 中间还夹一次 persist 落盘）。取消态的请求不可能是新运行的
					// 第一个清单请求，不计违约。
					rt.overlapCancelled++
				} else {
					// 活 ctx + 旧运行未退出 ⇒ 新引擎与旧引擎时间重叠
					// （awaitPrevRun 未生效）。
					rt.overlap++
				}
			}
		}
		rt.mu.Unlock()
	}
	resp, err := rt.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if resp.Body != nil {
		resp.Body = &delayedBody{rc: resp.Body, ctx: req.Context()}
	}
	return resp, nil
}

// hlsRaceServer 起一个 hlsRaceSegments 片的点播 HLS 源（明文 TS，无需密钥）。
// 分片响应拆成两段写、中间停 hlsRaceSegWritePause：这段停顿让引擎的写盘句柄
// 在响应流上保持打开，Pause 落在这段窗口里时"在途分片写入"就是常态。
//
// 返回值 raw 是各分片按序拼接后的期望成品（逐字节比对用）。
func hlsRaceServer(t *testing.T) (*httptest.Server, []byte) {
	t.Helper()
	srv, raw, _ := hlsRaceServerCtl(t)
	return srv, raw
}

// hlsRaceServerCtl 同上，另返回"分片停顿开关"（初值 true = 保持停顿）。
//
// RV-20261213-flake：停顿只在轮次循环里有用（让 Pause 落在"响应体在途"的写盘
// 窗口）；收尾阶段（断言④的"跑到 done + 逐字节一致"）不需要任何停顿，关掉它
// 只是把 400 个分片的固定 20ms 服务端等待从收尾里去掉，不改任何判据——
// 响应体照样分两段写、照样落 .part→.done、照样走完整的 HTTP 取回链路，
// 只是不再人为压速，避免满载时收尾时长被放大到 settle 上限之外。
func hlsRaceServerCtl(t *testing.T) (*httptest.Server, []byte, *atomic.Bool) {
	t.Helper()
	paced := &atomic.Bool{}
	paced.Store(true)
	segs := make([][]byte, hlsRaceSegments)
	var raw []byte
	for i := 0; i < hlsRaceSegments; i++ {
		b := make([]byte, 2048)
		for j := range b {
			b[j] = byte((i*13 + j*7) % 251)
		}
		copy(b, fmt.Sprintf("SEG%03d", i)) // 每片可辨识前缀，便于定位串片
		segs[i] = b
		raw = append(raw, b...)
	}
	var pl strings.Builder
	pl.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:0\n")
	for i := 0; i < hlsRaceSegments; i++ {
		fmt.Fprintf(&pl, "#EXTINF:2,\n/seg%d.ts\n", i)
	}
	pl.WriteString("#EXT-X-ENDLIST\n")
	playlist := pl.String()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/pl.m3u8" {
			w.Write([]byte(playlist))
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/seg") {
			http.NotFound(w, r)
			return
		}
		var idx int
		fmt.Sscanf(r.URL.Path, "/seg%d.ts", &idx)
		if idx < 0 || idx >= len(segs) {
			http.NotFound(w, r)
			return
		}
		body := segs[idx]
		half := len(body) / 2
		w.Write(body[:half])
		if f, ok := w.(http.Flusher); ok {
			f.Flush() // 半片先落到引擎的临时文件句柄上
		}
		if paced.Load() {
			time.Sleep(hlsRaceSegWritePause)
		}
		w.Write(body[half:])
	}))
	t.Cleanup(srv.Close)
	return srv, raw, paced
}

// waitTaskLive 等到任务处于活动态（probing/running）；超时返回 false。
func waitTaskLive(s *Scheduler, gid string, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if tk := s.Get(gid); tk != nil && (tk.State == StateProbing || tk.State == StateRunning) {
			return true
		}
		time.Sleep(2 * time.Millisecond)
	}
	return false
}

// slotSnapshot 在 s.mu 下取「状态 + 运行槽」的一致快照（复审 F2 的不变量）：
// cancel 非空 ⟺ 有运行实例占着槽。
func slotSnapshot(s *Scheduler, gid string) (state TaskState, cancelHeld bool, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.tasks[gid]
	if t == nil {
		return "", false, false
	}
	return t.State, t.cancel != nil, true
}

// currentRunDone 取当前运行实例的退出信号（本轮即将被 Pause 的那一次运行）。
func currentRunDone(s *Scheduler, gid string) chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t := s.tasks[gid]; t != nil {
		return t.runDone
	}
	return nil
}

// awaitRunExit RV-20261213-flake：等"当前这次运行"的 goroutine 真正退出，返回
// 此刻的终态快照。
//
// 为什么不是 settle() 式的"轮询到终态"：runDone 关闭是运行 goroutine 退出的
// **确定性事件**，而终态（done/error）在 runHLSTask 返回之前就已写入，
// 所以 close(runDone) 之后 s.Get() 读到的一定是终态（见 awaitPrevRun 与
// endRun 的注释）。于是判据变成事件驱动：等事件 → 直接断言终态，不再有
// "等 20s 还没好就判失败"的时间预算。backstop 仅在事件永不到达（死锁/挂死）
// 时触发，并打印现场，属于护栏而非等待预算。
func awaitRunExit(t *testing.T, s *Scheduler, gid string, backstop time.Duration) *Task {
	t.Helper()
	rd := currentRunDone(s, gid)
	if rd == nil {
		t.Fatalf("终态等待失败：任务没有运行实例（runDone == nil）")
	}
	timer := time.NewTimer(backstop)
	defer timer.Stop()
	select {
	case <-rd:
	case <-timer.C:
		st, held, ok := slotSnapshot(s, gid)
		cur := s.Get(gid)
		if cur == nil {
			t.Fatalf("等待运行退出超时（backstop=%v）：任务已消失", backstop)
		}
		t.Fatalf("等待运行退出超时（backstop=%v，死锁护栏）：state=%s cancelHeld=%v exists=%v done=%d total=%d err=%q",
			backstop, st, held, ok, cur.Done, cur.Total, cur.ErrMsg)
	}
	return s.Get(gid)
}

// startFanout 并发发起 n 个 Start，返回成功抢到/续跑（nil）的次数。
// 除 ErrAlreadyStarting（并发第二发的正常回应，F2 引入）之外的错误一律判失败。
func startFanout(t *testing.T, s *Scheduler, gid string, n int) (started int) {
	t.Helper()
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := s.Start(gid)
			switch {
			case err == nil:
				mu.Lock()
				started++
				mu.Unlock()
			case errors.Is(err, ErrAlreadyStarting):
				// 并发第二发：运行槽已被占——可读错误是 F2 的预期行为。
			default:
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	for _, err := range errs {
		t.Fatalf("并发 Start 返回非预期错误（应为 nil 或 ErrAlreadyStarting）: %v", err)
	}
	return started
}

// TestSchedulerHLSPauseStartRace 是 B-1（HLS 竞态修复无回归保护）的回归用例。
func TestSchedulerHLSPauseStartRace(t *testing.T) {
	const (
		rounds = 20 // ≥20 轮 Pause→立即并发 Start
		fanout = 4  // 每轮 ≥4 goroutine 同时 Start
	)
	srv, raw, paced := hlsRaceServerCtl(t)
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	// 传输层包装：既做"重叠观测"，也在取消路径上给出确定性收尾延迟。
	rt := &raceProbeTransport{base: http.DefaultTransport}
	s.mu.Lock()
	s.client = &http.Client{Transport: rt, Timeout: 60 * time.Second}
	s.mu.Unlock()

	tk, err := s.AddHLS([]string{srv.URL + "/pl.m3u8"}, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	gid := tk.ID
	if err := s.Start(gid); err != nil {
		t.Fatalf("首轮 Start: %v", err)
	}

	for i := 0; i < rounds; i++ {
		if !waitTaskLive(s, gid, 10*time.Second) {
			st, held, _ := slotSnapshot(s, gid)
			cur := s.Get(gid)
			t.Fatalf("第 %d 轮：任务未能进入活动态（state=%s cancelHeld=%v err=%q）",
				i, st, held, cur.ErrMsg)
		}
		// 让本轮真的跑到"4 个分片 worker 的响应体在途"（服务端每片停 20ms）。
		time.Sleep(15 * time.Millisecond)
		prev := currentRunDone(s, gid) // 本轮即将被取消的那次运行的退出信号
		if err := s.Pause(gid); err != nil {
			t.Fatalf("第 %d 轮 Pause: %v", i, err)
		}
		rt.arm(prev) // 布防：Pause 之后出现的清单请求必须晚于 prev 关闭
		// 关键时序：Pause 返回后**立刻**（不 sleep）并发 Start。
		started := startFanout(t, s, gid, fanout)
		if started == 0 {
			t.Fatalf("第 %d 轮：Pause 后 %d 个并发 Start 全部未抢到运行槽（修复应至少放行一发）",
				i, fanout)
		}

		// 断言②：状态与 cancel 槽必须一致——不出现"StatePaused 但 cancel 非空"。
		// 旧实现把 State=StatePaused 写在锁外：Pause 清槽与并发 Start 抢槽交错时，
		// Pause 的旧写入会把 Start 刚落定的状态覆盖成 paused，槽却已被新运行占住，
		// 任务从此"暂停中却再也不能 Start"。
		state, held, ok := slotSnapshot(s, gid)
		if !ok {
			t.Fatalf("第 %d 轮：任务凭空消失", i)
		}
		if state == StatePaused && held {
			t.Fatalf("第 %d 轮：出现错位状态 StatePaused 但 cancel 非空（状态写回锁外 / 槽未释放）", i)
		}
		// Pause 立刻被 Start 接续 => 槽必须被占住（否则说明 Start 静默没起）
		if !held {
			t.Fatalf("第 %d 轮：Pause 后被 Start 接续，但运行槽为空（state=%s）", i, state)
		}

		// 断言①：本轮不得出现 sharing violation 类错误或其它误判。
		if cur := s.Get(gid); cur != nil && cur.ErrMsg != "" {
			if isViolation(cur.ErrMsg) {
				t.Fatalf("第 %d 轮：出现共享冲突（awaitPrevRun 未等上一次运行退出）: %s", i, cur.ErrMsg)
			}
			t.Fatalf("第 %d 轮：任务被误判 error: %s", i, cur.ErrMsg)
		}
	}

	// 断言④：反复暂停/立即恢复之后仍必须跑到 complete，且成品逐字节正确。
	//
	// RV-20261213-flake：轮次循环到此结束，Pause 落在"响应体在途"的窗口已经
	// 全部制造完毕，收尾阶段不再需要服务端的分片停顿——关掉它，让"下载完剩余
	// 分片"不再被 400×20ms 的人为等待拖长（判据不变：照样走完整 HTTP 取回、
	// 照样 .part→.done 落盘，只是不压速）。
	paced.Store(false)
	// 等**运行 goroutine 退出**这个事件（终态已在 runHLSTask 内落定），而不是
	// "睡一段固定时间后假设它已 settle"；backstop 只是死锁护栏。
	tk = awaitRunExit(t, s, gid, settleBackstop)
	if tk.State != StateDone {
		hint := ""
		if isViolation(tk.ErrMsg) {
			hint = "（共享冲突：两次运行共用 .hlsparts 临时目录）"
		}
		t.Fatalf("最终状态 = %s err = %q%s", tk.State, tk.ErrMsg, hint)
	}
	got, err := os.ReadFile(filepath.Join(dir, tk.Out))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(raw) {
		t.Fatalf("成品长度 = %d, want %d（并发双引擎会写坏/截断字节）", len(got), len(raw))
	}
	if string(got) != string(raw) {
		for i := range got {
			if got[i] != raw[i] {
				t.Fatalf("成品第 %d 字节 = %#x, want %#x（分片串位：两个引擎并发写同一临时目录）",
					i, got[i], raw[i])
			}
		}
		t.Fatalf("成品与源分片拼接不一致")
	}
	// 终态一致性：done 之后运行槽必须已释放（endRun），否则"继续/重试"永远被拒。
	// 注意 runDone 关闭（上面等的那个事件）发生在运行 goroutine 的 defer 链里，
	// endRun 是紧随其后的下一个 defer（不碰 IO，正常微秒级），故这里做**有界
	// 条件等待**：等到"槽已释放"这个可观测状态为止，deadline 只是护栏。
	released := false
	for deadline := time.Now().Add(slotReleaseBackstop); time.Now().Before(deadline); {
		if _, held, _ := slotSnapshot(s, gid); !held {
			released = true
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if !released {
		state, _, _ := slotSnapshot(s, gid)
		t.Fatalf("终态 state=%s 在 %v 内仍占着运行槽（cancel 非 nil），后续 Start 会被永久拒绝",
			state, slotReleaseBackstop)
	}
	// 断言③（确定性判据）：Pause 之后的新运行不得与上一次运行时间重叠。
	// overlaps() 只统计"旧运行未退出且请求 ctx 仍活着"的清单请求
	// （RV-20261213-flake：旧运行的临终请求 ctx 已取消，不属于新运行，见文件头 ②）。
	if n := rt.overlaps(); n > 0 {
		t.Fatalf("Pause 后有 %d 次清单请求发生在上一轮运行退出之前——新引擎与旧引擎重叠（awaitPrevRun 未生效）；"+
			"另 %d 次为旧运行临终请求（ctx 已取消），不计违约",
			n, rt.cancelledOverlaps())
	}
}

// 槽取消延迟：把运行槽里的 cancel 包一层 sleep，人为放大「槽已清 → 状态落定」
// 这段窗口。这正是旧 Pause（解锁后才写 State）与 beginRun 抢槽的交错区间：
// 放大后负向验证必然命中，而修复后（同临界区）任何交错都不会产生错位状态。
const slotCancelDelay = 20 * time.Millisecond

// TestSchedulerPauseStartSlotAtomic 是复审 F2 的守护用例：
// 「Pause 的状态写入必须与清槽同临界区」。
//
// 变异判据（负向验证）：把 Pause 里的 `t.State = StatePaused` 挪回解锁之后
// （旧实现），本用例必须变红。
//
// 做法：把 Pause 与 Start 同时挡在 s.mu 之外再一起放行——这正是旧实现出事的
// 时序：Pause 解锁 → 等待锁的 Start 立刻接手 beginRun（写 State=StateProbing
// 并占槽）→ Pause 继续往下执行（先把 cancel 调完），再把 State 覆盖回
// StatePaused。此后直到新运行真正进入引擎（awaitPrevRun 之后）都停在
// "StatePaused 但 cancel 非空"，这段窗口有毫秒级长度，可稳定采样到。
// 取消函数被包了 slotCancelDelay 的延迟，保证 Start 的 beginRun 一定落在
// Pause 的"解锁 → 写状态"之间——窗口放大是确定性的，不靠调度运气。
// 修复后两者的状态写入都在 s.mu 内，任何交错都只能得到
// 「Paused+cancel==nil」或「Probing/Running+cancel!=nil」。
func TestSchedulerPauseStartSlotAtomic(t *testing.T) {
	const iters = 12
	srv, _ := hlsRaceServer(t)
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	// 同一传输层包装：让"取消后在途响应体收尾"有 runTailDelay 的确定性延迟，
	// 从而把「新运行进入引擎之前」的窗口拉长到可稳定采样（旧运行的收尾就是
	// Pause 与 runHLSTask 置 Running 之间的那段空档）。
	s.mu.Lock()
	s.client = &http.Client{Transport: &raceProbeTransport{base: http.DefaultTransport}, Timeout: 60 * time.Second}
	s.mu.Unlock()

	tk, err := s.AddHLS([]string{srv.URL + "/pl.m3u8"}, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	gid := tk.ID
	if err := s.Start(gid); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !waitTaskLive(s, gid, 10*time.Second) {
		t.Fatalf("任务未能进入活动态: %+v", s.Get(gid))
	}

	for i := 0; i < iters; i++ {
		// 本轮竞争可能以 Pause 收尾（Start 拿到 ErrAlreadyStarting）——这是合法
		// 结果之一，重新拉起再进入下一轮；只有"Paused + 槽非空"才是错位。
		if st, held, ok := slotSnapshot(s, gid); ok && !held &&
			(st == StatePaused || st == StateError || st == StateDone) {
			if err := s.Start(gid); err != nil && !errors.Is(err, ErrAlreadyStarting) {
				t.Fatalf("第 %d 轮：复位 Start 失败: %v", i, err)
			}
		}
		if !waitTaskLive(s, gid, 10*time.Second) {
			st, held, _ := slotSnapshot(s, gid)
			t.Fatalf("第 %d 轮：任务未回到活动态（state=%s cancelHeld=%v）", i, st, held)
		}
		// 把运行槽里的 cancel 包一层延迟：旧 Pause 在"解锁 → 写 State"之间先调
		// cancel，包慢它就等于把这段窗口放大到毫秒级（确定性地，不靠调度运气）。
		s.mu.Lock()
		if t := s.tasks[gid]; t != nil && t.cancel != nil {
			real := t.cancel
			t.cancel = func() {
				time.Sleep(slotCancelDelay)
				real()
			}
		}
		s.mu.Unlock()

		// 复刻生产时序：Pause 先进入临界区（清槽）→ 在 cancel 延迟里停住
		// （此即"槽已清、状态未落定"的窗口）→ 此时另一路 Start 抢槽。
		pauseDone := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		s.mu.Lock()
		go func() { defer wg.Done(); _ = s.Pause(gid); close(pauseDone) }()
		s.mu.Unlock()
		time.Sleep(2 * time.Millisecond) // Pause 已解锁，正卡在注入的 cancel 延迟里
		sequenced := true
		select {
		case <-pauseDone: // 机器太忙，Pause 提前收工 → 本轮没复刻到窗口
			sequenced = false
		default:
		}
		go func() {
			defer wg.Done()
			if err := s.Start(gid); err != nil && !errors.Is(err, ErrAlreadyStarting) {
				t.Errorf("第 %d 轮并发 Start 非预期错误: %v", i, err)
			}
		}()
		wg.Wait()
		if !sequenced {
			continue
		}

		// 采样：新运行进入引擎前（awaitPrevRun 等待旧运行收尾的窗口）若出现
		// "StatePaused + cancel 非空"，即为状态写回锁外的错位。
		deadline := time.Now().Add(30 * time.Millisecond)
		for time.Now().Before(deadline) {
			state, held, ok := slotSnapshot(s, gid)
			if !ok {
				t.Fatalf("第 %d 轮：任务凭空消失", i)
			}
			if state == StatePaused && held {
				t.Fatalf("第 %d 轮：出现错位状态 StatePaused 但 cancel 非空（Pause 的状态写入在锁外）", i)
			}
			time.Sleep(200 * time.Microsecond)
		}
	}
}
