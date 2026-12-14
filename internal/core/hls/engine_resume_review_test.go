package hls

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// 本文件是 R-20261207-013 终审补强的回归线（终审人 agent-24，2026-12-08）：
// worker-a 的修复（replayAndInit 保留 .done）经多暂停交叉场景复核后补齐三处
// 覆盖缺口——
//   ① 恢复轮进度口径：重放字节计入 bytesDone 却未计入 bytesTotal，恢复后
//      completedLength > totalLength（R-012 不变量 bytesTotal ≥ bytesDone 在
//      续传/fMP4 路径被打破）；
//   ② 非连续完成集（断档）下的多暂停（R-012 连续前缀语义 × R-013 保留文件）；
//   ③ 直播清单刷新（reload/滑窗）× 暂停恢复：清单窗口滑过已录分片后，历史
//      分片必须回写进输出（O_TRUNC 重开否则丢录）。

// gatedSource 可控闸门 HLS 源：每个分片一把闸，闸未开时请求挂起（随客户端
// 取消返回）；hits 按「完整取回」口径计数（响应写出之后）。inflight 追踪
// 仍在服务端存活的分片请求，供轮次切换前 waitIdle（见 pauseWhen）。
type gatedSource struct {
	srv      *httptest.Server
	gates    []chan struct{}
	ones     []sync.Once
	hits     []atomic.Int32
	inflight atomic.Int32
	round    atomic.Int32 // 轮次令牌:每轮 Download 前自增,分片 URL 以 ?r= 携带
}

func newGatedSource(t *testing.T, segs [][]byte, playlist func() string) *gatedSource {
	t.Helper()
	g := &gatedSource{
		gates: make([]chan struct{}, len(segs)),
		ones:  make([]sync.Once, len(segs)),
		hits:  make([]atomic.Int32, len(segs)),
	}
	for i := range g.gates {
		g.gates[i] = make(chan struct{})
	}
	g.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/pl.m3u8" || r.URL.Path == "/live.m3u8":
			w.Write([]byte(playlist()))
		case strings.HasPrefix(r.URL.Path, "/seg"):
			var idx int
			fmt.Sscanf(r.URL.Path, "/seg%d.ts", &idx)
			if idx < 0 || idx >= len(segs) || r.URL.Query().Get("r") != strconv.Itoa(int(g.round.Load())) {
				http.NotFound(w, r) // 上一轮迟到的残留请求:令牌过期,不进闸门不计数
				return
			}
			g.inflight.Add(1)
			defer g.inflight.Add(-1)
			select {
			case <-g.gates[idx]:
			case <-r.Context().Done():
				return
			}
			w.Write(segs[idx])
			g.hits[idx].Add(1)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(g.srv.Close)
	return g
}

// segURL 分片地址(带当前轮令牌),供各测试的清单构造器调用。
func (g *gatedSource) segURL(i int) string {
	return fmt.Sprintf("/seg%d.ts?r=%d", i, g.round.Load())
}

// nextRound 进入下一轮:开启新令牌。上一轮被取消的请求若在服务端「迟到」
// (请求字节已发出、handler 尚未启动——高负载下可达数毫秒,waitIdle 等不到
// 尚未启动的 handler),其令牌已过期而被 404 拒绝;否则残留 handler 会在本轮
// 放行闸门后把响应写给已断开的连接并计入 hits(40 轮复跑实测 hits=[.. 2 2])。
func (g *gatedSource) nextRound() { g.round.Add(1) }

// open 放行若干分片闸门（幂等）。
func (g *gatedSource) open(idx ...int) {
	for _, i := range idx {
		k := i
		g.ones[k].Do(func() { close(g.gates[k]) })
	}
}

func (g *gatedSource) hitsAllOne(t *testing.T) {
	t.Helper()
	var got []int32
	for i := range g.hits {
		got = append(got, g.hits[i].Load())
	}
	for i, h := range got {
		if h != 1 {
			t.Fatalf("分片被重复完整取回: hits=%v（seg%d=%d）", got, i, h)
		}
	}
}

func (g *gatedSource) vodPlaylist(n int) string {
	var pl strings.Builder
	pl.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:0\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&pl, "#EXTINF:2,\n%s\n", g.segURL(i))
	}
	pl.WriteString("#EXT-X-ENDLIST\n")
	return pl.String()
}

// pauseWhen 开启新一轮并启动 Download，等到 cond 成立即取消（模拟一次暂停）。
//
// 取消返回后先等 inflight 归零再返回：客户端取消的瞬间，被闸门挂起的服务端
// handler 可能还停在 select 上（尚未观察到连接断开）；若此时立刻放行同一把
// 闸，残留 handler 会把响应写给已断开的连接并被计入 hits——那不是重复取回
// 而是计数的假阳性。迟到的请求由 round 令牌兜底拒绝。
func (g *gatedSource) pauseWhen(t *testing.T, url, dst string, opts Options, cond func() bool) {
	t.Helper()
	g.nextRound()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- Download(ctx, url, dst, opts) }()
	deadline := time.Now().Add(15 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("暂停点在 15s 内未到达")
		}
		select {
		case err := <-errCh:
			t.Fatalf("下载在暂停点之前结束（err=%v）", err)
		default:
		}
		time.Sleep(2 * time.Millisecond)
	}
	cancel()
	if err := <-errCh; err != context.Canceled {
		t.Fatalf("暂停返回 err = %v，期望 context.Canceled", err)
	}
	// 等上一轮在途分片请求在服务端全部退出（连接断开 → ctx 取消 → handler 返回）。
	deadline = time.Now().Add(15 * time.Second)
	for g.inflight.Load() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("上一轮在途请求 15s 内未退出（inflight=%d）", g.inflight.Load())
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// TestResumeProgressTotalCoversReplayed ①：恢复轮首个进度回调即不得出现
// bytesTotal < bytesDone。首轮仅 seg0 落盘后暂停；恢复轮 seg1 立即放行、
// 其余延迟 200ms——writer 写出 seg1 时（重放 300 + 新写 300 = 600）已取回
// 字节账只有 seg1 的 300，旧实现在此回调透出 bytesTotal(300) < bytesDone(600)。
func TestResumeProgressTotalCoversReplayed(t *testing.T) {
	const n, segLen = 8, 300
	segs, raw := buildHLSFixture(n, segLen)
	var src *gatedSource
	src = newGatedSource(t, segs, func() string { return src.vodPlaylist(n) })
	dst := filepath.Join(t.TempDir(), "resume.ts")
	parts := dst + ".hlsparts"
	done := func(seq int64) bool { return fileExists(donePath(parts, seq)) }

	src.open(0)
	src.pauseWhen(t, src.srv.URL+"/pl.m3u8", dst, Options{}, func() bool { return done(0) })

	src.open(1)
	timer := time.AfterFunc(200*time.Millisecond, func() { src.open(2, 3, 4, 5, 6, 7) })
	defer timer.Stop()

	var mu sync.Mutex
	var snaps []progressSnap
	src.nextRound()
	err := Download(context.Background(), src.srv.URL+"/pl.m3u8", dst, Options{
		OnProgress: func(doneCnt, total int, bd, bt int64) {
			mu.Lock()
			snaps = append(snaps, progressSnap{doneCnt, total, bd, bt})
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	got, _ := os.ReadFile(dst)
	if string(got) != string(raw) {
		t.Fatalf("恢复产物不符: %d vs %d 字节", len(got), len(raw))
	}
	mu.Lock()
	defer mu.Unlock()
	if len(snaps) == 0 {
		t.Fatal("无进度回调")
	}
	for i, s := range snaps {
		if s.bytesTotal < s.bytesDone {
			t.Fatalf("cb#%d: bytesTotal %d < bytesDone %d（重放字节未计入 bytesTotal）", i, s.bytesTotal, s.bytesDone)
		}
	}
	last := snaps[len(snaps)-1]
	if last.bytesDone != int64(len(raw)) || last.bytesTotal != int64(len(raw)) {
		t.Fatalf("终态 done=%d total=%d，期望均为 %d", last.bytesDone, last.bytesTotal, len(raw))
	}
}

// TestDownloadFMP4ProgressTotalIncludesInit ①的 fMP4 侧：init 段字节计入
// bytesDone，同样必须计入 bytesTotal——旧实现末次拼接回调 bytesDone =
// init(17)+分片总量 > bytesTotal = 分片总量。
func TestDownloadFMP4ProgressTotalIncludesInit(t *testing.T) {
	segs, raw := buildHLSFixture(5, 300)
	var pl strings.Builder
	pl.WriteString("#EXTM3U\n#EXT-X-MAP:URI=\"/init.mp4\"\n")
	for i := range segs {
		fmt.Fprintf(&pl, "#EXTINF:2.0,\n/seg%d.ts\n", i)
	}
	pl.WriteString("#EXT-X-ENDLIST\n")
	srv := serveHLS(t, pl.String(), segs, nil, "")
	var mu sync.Mutex
	var snaps []progressSnap
	dst := filepath.Join(t.TempDir(), "f.mp4")
	errCh := make(chan error, 1)
	go func() {
		errCh <- Download(context.Background(), srv.URL+"/pl.m3u8", dst, Options{
			OnProgress: func(doneCnt, total int, bd, bt int64) {
				mu.Lock()
				snaps = append(snaps, progressSnap{doneCnt, total, bd, bt})
				mu.Unlock()
			},
		})
	}()
	if err := waitDone(t, errCh); err != nil {
		t.Fatalf("download: %v", err)
	}
	want := append([]byte("FMP4-INIT-HEADER-"), raw...)
	mu.Lock()
	defer mu.Unlock()
	if len(snaps) == 0 {
		t.Fatal("无进度回调")
	}
	for i, s := range snaps {
		if s.bytesTotal < s.bytesDone {
			t.Fatalf("cb#%d: bytesTotal %d < bytesDone %d（init 段字节未计入 bytesTotal）", i, s.bytesTotal, s.bytesDone)
		}
	}
	if last := snaps[len(snaps)-1]; last.bytesDone != int64(len(want)) || last.bytesTotal != int64(len(want)) {
		t.Fatalf("终态 done=%d total=%d，期望均为 %d", last.bytesDone, last.bytesTotal, len(want))
	}
}

// TestMultiPauseGapNoRefetch ②：完成集断档（seg0 在途被取消、seg1-3 已完成）
// 下的多轮暂停——四轮之后产物逐字节一致，且每个分片只被完整取回一次。
// 第三轮前缀 {0..3} 已可连续重放；旧实现（重放即删）第四轮重放集为空，
// seg0-3 被重新取回（hits=2）。
func TestMultiPauseGapNoRefetch(t *testing.T) {
	const n, segLen = 8, 200
	segs, raw := buildHLSFixture(n, segLen)
	var src *gatedSource
	src = newGatedSource(t, segs, func() string { return src.vodPlaylist(n) })
	dst := filepath.Join(t.TempDir(), "gap.ts")
	parts := dst + ".hlsparts"
	done := func(seq int64) bool { return fileExists(donePath(parts, seq)) }
	url := src.srv.URL + "/pl.m3u8"

	// 第一轮：seg0 闸门不开（在途被取消），seg1-3 完成 → 完成集 {1,2,3}
	src.open(1, 2, 3)
	src.pauseWhen(t, url, dst, Options{}, func() bool { return done(1) && done(2) && done(3) })
	if done(0) {
		t.Fatal("前置：seg0 不应已完成")
	}
	// 第二轮：补齐 seg0 后暂停
	src.open(0)
	src.pauseWhen(t, url, dst, Options{}, func() bool { return done(0) })
	// 第三轮：推进到 seg4、seg5 后再暂停
	src.open(4, 5)
	src.pauseWhen(t, url, dst, Options{}, func() bool { return done(4) && done(5) })
	// 第四轮：收尾
	src.open(6, 7)
	src.nextRound()
	if err := Download(context.Background(), url, dst, Options{}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dst)
	if string(got) != string(raw) {
		t.Fatalf("多暂停产物不符: %d vs %d 字节", len(got), len(raw))
	}
	src.hitsAllOne(t)
}

// TestLiveReloadMultiPauseNoRefetch ③（清单刷新、窗口未滑动）：直播首轮录得
// seg0-3 后暂停；清单刷新增至 8 片，恢复后录到 seg4、seg5 再暂停；随后流
// 结束（ENDLIST），第三轮收尾。产物 = 全量拼接，且每个分片只完整取回一次。
// 旧实现（重放即删）第二轮删掉 seg0-3 的 .done，第三轮重放集为空 → 重取
// （hits=2）。
func TestLiveReloadMultiPauseNoRefetch(t *testing.T) {
	const n, segLen = 8, 200
	segs, raw := buildHLSFixture(n, segLen)
	var count atomic.Int32
	count.Store(4)
	var ended atomic.Bool
	var src *gatedSource
	playlist := func() string {
		var b strings.Builder
		b.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:0\n")
		for i := 0; i < int(count.Load()); i++ {
			fmt.Fprintf(&b, "#EXTINF:1.0,\n%s\n", src.segURL(i))
		}
		if ended.Load() {
			b.WriteString("#EXT-X-ENDLIST\n")
		}
		return b.String()
	}
	src = newGatedSource(t, segs, playlist)
	dst := filepath.Join(t.TempDir(), "live.ts")
	parts := dst + ".hlsparts"
	done := func(seq int64) bool { return fileExists(donePath(parts, seq)) }
	url := src.srv.URL + "/live.m3u8"

	src.open(0, 1, 2, 3)
	src.pauseWhen(t, url, dst, Options{}, func() bool {
		return done(0) && done(1) && done(2) && done(3)
	})

	count.Store(8) // 暂停期间清单刷新
	src.open(4, 5)
	src.pauseWhen(t, url, dst, Options{}, func() bool { return done(4) && done(5) })

	ended.Store(true)
	src.open(6, 7)
	src.nextRound()
	if err := Download(context.Background(), url, dst, Options{}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dst)
	if string(got) != string(raw) {
		t.Fatalf("直播刷新×多暂停产物不符: %d vs %d 字节", len(got), len(raw))
	}
	src.hitsAllOne(t)
}

// TestLiveResumeSlidingWindowKeepsHistory ③（滑窗）：直播首轮录得 seg0-3 后
// 暂停；恢复时清单窗口已滑动（MEDIA-SEQUENCE=4，只剩 seg4-7）并已结束。
// 已录历史分片不在当前清单内，仍必须回写进输出——否则 O_TRUNC 重开后
// 丢录前 4 片（R-012 改为「自 MediaSequence 起连续前缀」后引入）。
func TestLiveResumeSlidingWindowKeepsHistory(t *testing.T) {
	const n, segLen = 8, 200
	segs, raw := buildHLSFixture(n, segLen)
	var seqStart atomic.Int32 // MEDIA-SEQUENCE
	var ended atomic.Bool
	var src *gatedSource
	playlist := func() string {
		var b strings.Builder
		fmt.Fprintf(&b, "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:%d\n", seqStart.Load())
		for i := int(seqStart.Load()); i < n; i++ {
			fmt.Fprintf(&b, "#EXTINF:1.0,\n%s\n", src.segURL(i))
		}
		if ended.Load() {
			b.WriteString("#EXT-X-ENDLIST\n")
		}
		return b.String()
	}
	src = newGatedSource(t, segs, playlist)
	dst := filepath.Join(t.TempDir(), "slide.ts")
	parts := dst + ".hlsparts"
	done := func(seq int64) bool { return fileExists(donePath(parts, seq)) }
	url := src.srv.URL + "/live.m3u8"

	src.open(0, 1, 2, 3)
	src.pauseWhen(t, url, dst, Options{}, func() bool {
		return done(0) && done(1) && done(2) && done(3)
	})

	seqStart.Store(4) // 窗口滑动：seg0-3 已不在清单内
	ended.Store(true)
	src.open(4, 5, 6, 7)
	src.nextRound()
	if err := Download(context.Background(), url, dst, Options{}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dst)
	if string(got) != string(raw) {
		lost := len(raw) - len(got)
		t.Fatalf("滑窗恢复丢录：产物 %d 字节 < 拼接总长 %d（少 %d 字节）", len(got), len(raw), lost)
	}
	src.hitsAllOne(t)
}
