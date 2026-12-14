package hls

// live_test.go —— HLS 直播录制（R-20261205-015 ②）离线验收。
// 全部用 httptest 本地源，无公网依赖。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// liveServer 可编排的 HLS 直播源：
//   - /live.m3u8 每次请求推进一轮清单，到末轮后停在末轮（模拟持续滚动）；
//   - /seg<N>.ts 按 idx 提供分片，可注入前 N 次 500 失败与请求钩子。
type liveServer struct {
	srv    *httptest.Server
	rounds []string
	segs   [][]byte

	mu     sync.Mutex
	round  int
	hits   map[int]int
	failN  map[int]int
	onSeg  func(idx int)
	plHits int
}

func newLiveServer(t *testing.T, rounds []string, segs [][]byte) *liveServer {
	t.Helper()
	ls := &liveServer{rounds: rounds, segs: segs, hits: map[int]int{}, failN: map[int]int{}}
	ls.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/live.m3u8":
			ls.mu.Lock()
			idx := ls.round
			if idx >= len(ls.rounds) {
				idx = len(ls.rounds) - 1
			}
			text := ls.rounds[idx]
			if ls.round < len(ls.rounds)-1 {
				ls.round++
			}
			ls.plHits++
			ls.mu.Unlock()
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			io.WriteString(w, text)
		case strings.HasPrefix(r.URL.Path, "/seg") && strings.HasSuffix(r.URL.Path, ".ts"):
			var idx int
			fmt.Sscanf(r.URL.Path, "/seg%d.ts", &idx)
			ls.mu.Lock()
			ls.hits[idx]++
			fail := ls.failN[idx]
			if fail > 0 {
				ls.failN[idx] = fail - 1
			}
			hook := ls.onSeg
			ls.mu.Unlock()
			if hook != nil {
				hook(idx)
			}
			if fail > 0 {
				http.Error(w, "injected 500", http.StatusInternalServerError)
				return
			}
			if idx < 0 || idx >= len(ls.segs) {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "video/mp2t")
			w.Write(ls.segs[idx])
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ls.srv.Close)
	return ls
}

func (ls *liveServer) url() string { return ls.srv.URL + "/live.m3u8" }
func (ls *liveServer) client() *http.Client {
	return ls.srv.Client()
}
func (ls *liveServer) hitsFor(idx int) int {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	return ls.hits[idx]
}
func (ls *liveServer) setFail(idx, n int) {
	ls.mu.Lock()
	ls.failN[idx] = n
	ls.mu.Unlock()
}
func (ls *liveServer) setHook(f func(int)) {
	ls.mu.Lock()
	ls.onSeg = f
	ls.mu.Unlock()
}

// livePL 生成一轮直播清单（无 ENDLIST；endList=true 时封口）。
func livePL(mediaSeq int, segIdx []int, endList bool) string {
	var b strings.Builder
	b.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n")
	fmt.Fprintf(&b, "#EXT-X-MEDIA-SEQUENCE:%d\n", mediaSeq)
	for _, i := range segIdx {
		b.WriteString("#EXTINF:1.0,\n")
		fmt.Fprintf(&b, "seg%d.ts\n", i)
	}
	if endList {
		b.WriteString("#EXT-X-ENDLIST\n")
	}
	return b.String()
}

// shortLiveTiming 把重试退避/进度节拍压到毫秒级（生产值 1s/2s/4s 与 1s）。
func shortLiveTiming(t *testing.T) {
	t.Helper()
	ob, op := liveSegBackoffBase, liveProgressEvery
	liveSegBackoffBase = time.Millisecond
	liveProgressEvery = 5 * time.Millisecond
	t.Cleanup(func() { liveSegBackoffBase, liveProgressEvery = ob, op })
}

// progLog 并发安全地收集 OnProgress 回调。
type progLog struct {
	mu sync.Mutex
	b  []int64
	s  []int
}

func (p *progLog) hook(bytes int64, segs int) {
	p.mu.Lock()
	p.b = append(p.b, bytes)
	p.s = append(p.s, segs)
	p.mu.Unlock()
}

func (p *progLog) snapshot() ([]int64, []int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]int64(nil), p.b...), append([]int(nil), p.s...)
}

func mustReadFile(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("读取产物失败 %s: %v", p, err)
	}
	return b
}

// ① 直播清单逐轮滚动（滑动窗口 + 重复分片）：三轮各推进一批分片，断言产物
// 恰为各轮分片按序拼接、无重复，且 OnProgress 单调递增到终态。
//
// flaky-20261213：原实现 MaxDuration=300ms 同时充当"收尾条件"——三轮清单
// 靠 20ms 轮询推进，机器负载高时（`go test ./...` 并行包、CI 满核）300ms
// 内跑不完三轮，录制被截断成 160/240 字节（实测 hls 包与 scheduler 包并行
// 跑时必现）。改为末轮封口 #EXT-X-ENDLIST：收尾由清单内容驱动（与
// TestLiveEndListFinishes 同口径），MaxDuration 只作安全网，不再参与判定；
// 断言一字未改（产物逐字节、去重次数、进度单调与终态字节）。
func TestLiveRollingPlaylistAppendsNoDuplicate(t *testing.T) {
	shortLiveTiming(t)
	segs, raw := buildHLSFixture(6, 40)
	ls := newLiveServer(t, []string{
		livePL(0, []int{0, 1}, false),
		livePL(1, []int{1, 2, 3}, false), // 重叠：seg1 重复出现
		livePL(2, []int{2, 3, 4, 5}, true),
	}, segs)

	dir := t.TempDir()
	pl := &progLog{}
	err := DownloadLive(context.Background(), ls.url(), LiveOptions{
		Client:       ls.client(),
		Dir:          dir,
		Out:          "live.ts",
		MaxDuration:  10 * time.Second, // 安全网：正常由末轮 ENDLIST 收尾
		PollInterval: 20 * time.Millisecond,
		OnProgress:   pl.hook,
	})
	if err != nil && !errors.Is(err, ErrLiveCapped) {
		t.Fatalf("DownloadLive: %v", err)
	}
	got := mustReadFile(t, filepath.Join(dir, "live.ts"))
	if string(got) != string(raw) {
		t.Fatalf("产物 %d 字节，期望 %d 字节（各轮分片按序拼接、无重复）", len(got), len(raw))
	}
	// 每个分片只应被取回一次（去重）。
	for i := 0; i < 6; i++ {
		if n := ls.hitsFor(i); n != 1 {
			t.Fatalf("seg%d 取回 %d 次，期望 1 次（去重失效）", i, n)
		}
	}
	bs, ss := pl.snapshot()
	if len(bs) == 0 {
		t.Fatal("OnProgress 未被调用")
	}
	for i := 1; i < len(bs); i++ {
		if bs[i] < bs[i-1] {
			t.Fatalf("OnProgress 字节非单调：%v", bs)
		}
	}
	if last := bs[len(bs)-1]; last != int64(len(raw)) {
		t.Fatalf("终态进度字节 %d，期望 %d", last, len(raw))
	}
	if last := ss[len(ss)-1]; last != 6 {
		t.Fatalf("终态进度分片数 %d，期望 6", last)
	}
}

// ② 清单出现 #EXT-X-ENDLIST → 按点播收尾，正常返回且不空转。
func TestLiveEndListFinishes(t *testing.T) {
	shortLiveTiming(t)
	segs, raw := buildHLSFixture(2, 48)
	ls := newLiveServer(t, []string{livePL(0, []int{0, 1}, true)}, segs)

	dir := t.TempDir()
	start := time.Now()
	err := DownloadLive(context.Background(), ls.url(), LiveOptions{
		Client:       ls.client(),
		Dir:          dir,
		Out:          "vod.ts",
		MaxDuration:  10 * time.Second,
		PollInterval: 20 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("DownloadLive: %v", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("ENDLIST 后耗时 %v，未及时收尾", d)
	}
	if got := mustReadFile(t, filepath.Join(dir, "vod.ts")); string(got) != string(raw) {
		t.Fatalf("产物 %d 字节，期望 %d", len(got), len(raw))
	}
	if !strings.Contains(ls.rounds[0], "#EXT-X-ENDLIST") {
		t.Fatal("测试前提错误：清单未封口")
	}
}

// ③ MaxDuration 到点停止（无 ENDLIST 的持续流）。
func TestLiveMaxDurationStops(t *testing.T) {
	shortLiveTiming(t)
	segs, raw := buildHLSFixture(2, 32)
	ls := newLiveServer(t, []string{livePL(0, []int{0, 1}, false)}, segs)

	dir := t.TempDir()
	start := time.Now()
	err := DownloadLive(context.Background(), ls.url(), LiveOptions{
		Client:       ls.client(),
		Dir:          dir,
		Out:          "cap.ts",
		MaxDuration:  150 * time.Millisecond,
		PollInterval: 20 * time.Millisecond,
	})
	if err != nil && !errors.Is(err, ErrLiveCapped) {
		t.Fatalf("到点收尾应正常收尾（ErrLiveCapped）: %v", err)
	}
	d := time.Since(start)
	if d > 3*time.Second {
		t.Fatalf("MaxDuration 未生效，耗时 %v", d)
	}
	// 同一批分片被多轮轮询看到，只应录一次。
	if got := mustReadFile(t, filepath.Join(dir, "cap.ts")); string(got) != string(raw[:64]) {
		t.Fatalf("产物 %d 字节，期望 %d（重复分片不得重复写）", len(got), 64)
	}
}

// ④ 分片 500 后重试成功：重试耗尽前恢复，产物完整且无缺失错误。
func TestLiveSegmentRetryThenSuccess(t *testing.T) {
	shortLiveTiming(t)
	segs, raw := buildHLSFixture(2, 40)
	ls := newLiveServer(t, []string{livePL(0, []int{0, 1}, true)}, segs)
	ls.setFail(1, 2) // seg1 前两次 500，第三次成功（重试上限 3 次）

	dir := t.TempDir()
	err := DownloadLive(context.Background(), ls.url(), LiveOptions{
		Client:       ls.client(),
		Dir:          dir,
		Out:          "retry.ts",
		MaxDuration:  5 * time.Second,
		PollInterval: 20 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("重试成功不应返回错误: %v", err)
	}
	if got := mustReadFile(t, filepath.Join(dir, "retry.ts")); string(got) != string(raw) {
		t.Fatalf("产物 %d 字节，期望 %d", len(got), len(raw))
	}
	if n := ls.hitsFor(1); n != 3 {
		t.Fatalf("seg1 请求 %d 次，期望 3 次（首取 + 2 次失败重试）", n)
	}
}

// ⑤ 连续 5 个分片失败 → 中止并带回错误；文件为 0 字节，状态记录缺失 seq。
func TestLiveConsecutiveSegmentFailuresAbort(t *testing.T) {
	shortLiveTiming(t)
	segs, _ := buildHLSFixture(5, 16)
	ls := newLiveServer(t, []string{livePL(0, []int{0, 1, 2, 3, 4}, false)}, segs)
	for i := 0; i < 5; i++ {
		ls.setFail(i, 1<<20)
	}

	dir := t.TempDir()
	err := DownloadLive(context.Background(), ls.url(), LiveOptions{
		Client:       ls.client(),
		Dir:          dir,
		Out:          "fail.ts",
		MaxDuration:  5 * time.Second,
		PollInterval: 20 * time.Millisecond,
	})
	if err == nil {
		t.Fatal("连续 5 个分片失败应中止并返回错误")
	}
	if !strings.Contains(err.Error(), "连续 5 个分片下载失败") {
		t.Fatalf("错误信息未汇总连续失败: %v", err)
	}
	if got := mustReadFile(t, filepath.Join(dir, "fail.ts")); len(got) != 0 {
		t.Fatalf("产物应为空，实际 %d 字节", len(got))
	}
	st := readLiveState(t, filepath.Join(dir, "fail.ts.rec.json"))
	if len(st.Missing) != 5 {
		t.Fatalf("缺失记账 %v，期望 5 个 seq", st.Missing)
	}
}

// ⑥ 取消后重启续录：第一次录 2 个分片被 ctx 取消（保留 .rec.json），第二次
// 只追加剩余分片，不重复取回已录分片。
func TestLiveResumeAfterCancel(t *testing.T) {
	shortLiveTiming(t)
	segs, raw4 := buildHLSFixture(4, 40)

	dir := t.TempDir()
	dst := filepath.Join(dir, "resume.ts")

	// 第一次：清单 4 个分片；请求 seg2 时取消 ctx（前两片已落盘）。
	ls1 := newLiveServer(t, []string{livePL(0, []int{0, 1, 2, 3}, false)}, segs)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ls1.setHook(func(idx int) {
		if idx == 2 {
			cancel()
		}
	})
	err := DownloadLive(ctx, ls1.url(), LiveOptions{
		Client:       ls1.client(),
		Dir:          dir,
		Out:          "resume.ts",
		MaxDuration:  5 * time.Second,
		PollInterval: 20 * time.Millisecond,
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("取消应返回 context.Canceled，得到 %v", err)
	}
	first := mustReadFile(t, dst)
	if want := raw4[:80]; string(first) != string(want) {
		t.Fatalf("首轮产物 %d 字节，期望 %d（前两片）", len(first), len(want))
	}
	st := readLiveState(t, dst+".rec.json")
	if st.LastSeq != 1 || st.Segs != 2 || st.Bytes != 80 {
		t.Fatalf("续录状态 %+v，期望 last_seq=1 segs=2 bytes=80", st)
	}

	// 第二次：同一目录同一 Out，清单封口含 4 个分片 → 只追加 2、3。
	ls2 := newLiveServer(t, []string{livePL(0, []int{0, 1, 2, 3}, true)}, segs)
	if err := DownloadLive(context.Background(), ls2.url(), LiveOptions{
		Client:       ls2.client(),
		Dir:          dir,
		Out:          "resume.ts",
		MaxDuration:  5 * time.Second,
		PollInterval: 20 * time.Millisecond,
	}); err != nil {
		t.Fatalf("续录失败: %v", err)
	}
	if got := mustReadFile(t, dst); string(got) != string(raw4) {
		t.Fatalf("续录产物 %d 字节，期望 %d（4 片按序、无重复）", len(got), len(raw4))
	}
	for _, idx := range []int{0, 1} {
		if n := ls2.hitsFor(idx); n != 0 {
			t.Fatalf("续录重复取回 seg%d（%d 次）", idx, n)
		}
	}
	if n := ls2.hitsFor(2); n != 1 {
		t.Fatalf("seg2 取回 %d 次，期望 1 次", n)
	}
	st2 := readLiveState(t, dst+".rec.json")
	if st2.LastSeq != 3 || st2.Segs != 4 || st2.Bytes != int64(len(raw4)) {
		t.Fatalf("续录后状态 %+v，期望 last_seq=3 segs=4 bytes=%d", st2, len(raw4))
	}
}

// ⑦ 跨主机分片被拒绝（清单被投毒成跨站抓取）。
func TestLiveCrossHostSegmentRejected(t *testing.T) {
	shortLiveTiming(t)
	segs, _ := buildHLSFixture(1, 16)
	other := newLiveServer(t, []string{livePL(0, []int{0}, false)}, segs)

	pl := "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:0\n" +
		"#EXTINF:1.0,\n" + other.srv.URL + "/seg0.ts\n"
	ls := newLiveServer(t, []string{pl}, segs)

	dir := t.TempDir()
	err := DownloadLive(context.Background(), ls.url(), LiveOptions{
		Client:       ls.client(),
		Dir:          dir,
		Out:          "cross.ts",
		MaxDuration:  time.Second,
		PollInterval: 20 * time.Millisecond,
	})
	if err == nil || !strings.Contains(err.Error(), "分片主机与清单不一致") {
		t.Fatalf("跨主机分片应被拒绝，得到 %v", err)
	}
	if n := other.hitsFor(0); n != 0 {
		t.Fatalf("跨主机分片被实际请求 %d 次", n)
	}
}

// ⑧ SAMPLE-AES / DRM 直播：仍明确报错（ErrLiveDRM + 旧语义 ErrLiveEncrypted），
// 且不产出任何字节。v1.4.12 遗留项：AES-128 已改为支持（见 ⑫），本用例守住
// "DRM 类不假装能录"的底线。
func TestLiveSampleAESRejected(t *testing.T) {
	shortLiveTiming(t)
	segs, _ := buildHLSFixture(1, 16)
	pl := "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:0\n" +
		"#EXT-X-KEY:METHOD=SAMPLE-AES,URI=\"sk.bin\"\n#EXTINF:1.0,\nseg0.ts\n"
	ls := newLiveServer(t, []string{pl}, segs)

	dir := t.TempDir()
	err := DownloadLive(context.Background(), ls.url(), LiveOptions{
		Client:       ls.client(),
		Dir:          dir,
		Out:          "enc.ts",
		MaxDuration:  time.Second,
		PollInterval: 20 * time.Millisecond,
	})
	if !errors.Is(err, ErrLiveDRM) {
		t.Fatalf("SAMPLE-AES 直播应返回 ErrLiveDRM，得到 %v", err)
	}
	if !errors.Is(err, ErrLiveEncrypted) {
		t.Fatalf("旧语义 ErrLiveEncrypted 必须仍成立（向后兼容），得到 %v", err)
	}
	if !strings.Contains(err.Error(), "SAMPLE-AES") {
		t.Fatalf("错误信息未指明 SAMPLE-AES: %v", err)
	}
	if n := ls.hitsFor(0); n != 0 {
		t.Fatalf("DRM 直播不应请求分片，实际 %d 次", n)
	}
	if fi, serr := os.Stat(filepath.Join(dir, "enc.ts")); serr == nil && fi.Size() != 0 {
		t.Fatalf("DRM 流不应写出字节，实际 %d", fi.Size())
	}
}

// ⑨ 首轮清单为空（刚开播）后才有分片：去重水位不得把 seq0 误判为已处理。
func TestLiveFirstPollEmptyThenSegments(t *testing.T) {
	shortLiveTiming(t)
	segs, raw := buildHLSFixture(2, 24)
	empty := "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:0\n"
	ls := newLiveServer(t, []string{
		empty,
		livePL(0, []int{0, 1}, false),
		livePL(0, []int{0, 1}, true),
	}, segs)

	dir := t.TempDir()
	if err := DownloadLive(context.Background(), ls.url(), LiveOptions{
		Client:       ls.client(),
		Dir:          dir,
		Out:          "late.ts",
		MaxDuration:  5 * time.Second,
		PollInterval: 20 * time.Millisecond,
	}); err != nil {
		t.Fatalf("DownloadLive: %v", err)
	}
	if got := mustReadFile(t, filepath.Join(dir, "late.ts")); string(got) != string(raw) {
		t.Fatalf("产物 %d 字节，期望 %d（空清单后出现的分片必须录到）", len(got), len(raw))
	}
}

// ⑩ MaxDuration=0 表示不限时长：录制进行到清单封口才结束（不被时长上限截断）。
func TestLiveMaxDurationZeroIsUnlimited(t *testing.T) {
	shortLiveTiming(t)
	segs, raw := buildHLSFixture(3, 24)
	ls := newLiveServer(t, []string{
		livePL(0, []int{0}, false),
		livePL(0, []int{0, 1}, false),
		livePL(0, []int{0, 1, 2}, true),
	}, segs)

	dir := t.TempDir()
	if err := DownloadLive(context.Background(), ls.url(), LiveOptions{
		Client:       ls.client(),
		Dir:          dir,
		Out:          "unlimited.ts",
		MaxDuration:  0, // 不限
		PollInterval: 20 * time.Millisecond,
	}); err != nil {
		t.Fatalf("DownloadLive: %v", err)
	}
	if got := mustReadFile(t, filepath.Join(dir, "unlimited.ts")); string(got) != string(raw) {
		t.Fatalf("产物 %d 字节，期望 %d（三轮滚动后封口）", len(got), len(raw))
	}
}

// ⑪ ProbeLive：直播清单 true / ENDLIST 清单 false / 取不到时返回错误。
func TestProbeLiveDetectsLiveAndVOD(t *testing.T) {
	segs, _ := buildHLSFixture(2, 16)
	liveSrc := newLiveServer(t, []string{livePL(0, []int{0, 1}, false)}, segs)
	vodSrc := newLiveServer(t, []string{livePL(0, []int{0, 1}, true)}, segs)

	liveMedia, err := ProbeLive(context.Background(), liveSrc.url(), liveSrc.client(), nil)
	if err != nil || liveMedia == nil || liveMedia.EndList {
		t.Fatalf("直播清单应判定 live（got %+v, %v）", liveMedia, err)
	}
	vodMedia, err := ProbeLive(context.Background(), vodSrc.url(), vodSrc.client(), nil)
	if err != nil || vodMedia == nil || !vodMedia.EndList {
		t.Fatalf("ENDLIST 清单应判定点播（got %+v, %v）", vodMedia, err)
	}
	if _, err := ProbeLive(context.Background(), "http://127.0.0.1:1/none.m3u8", nil, nil); err == nil {
		t.Fatal("清单取不到应返回错误（调用方据此回落点播路径）")
	}
}

func readLiveState(t *testing.T, p string) liveState {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("读取续录状态失败 %s: %v", p, err)
	}
	var st liveState
	if err := json.Unmarshal(b, &st); err != nil {
		t.Fatalf("解析续录状态失败: %v", err)
	}
	return st
}

// ═══════════════════════════════════════════════════════════════════════════
// v1.4.12 遗留项：AES-128 加密直播 / fMP4 直播 / 跨主机 CDN 可注册域
// 全部 httptest 离线，无公网、无 DNS 依赖。
// ═══════════════════════════════════════════════════════════════════════════

// advLive 通用离线直播源（新用例专用，与上文 liveServer 的固定 seg%d.ts /
// 单 key 路由解耦）：
//   - "/live.m3u8"：每次请求推进一轮清单，末轮停住（模拟持续滚动）；
//     清单文本里的 {{BASE}} / {{PORT}} 在响应时替换为真实地址——用于构造
//     "同一监听、不同 host 名"的跨域用例，无需 DNS；
//   - 其余路径按 segs / files 返回固定字节（分片、init 段、key 都走这里的
//     命中计数，便于断言"每 key URI 一次""续录不重取 init"）。
type advLive struct {
	srv   *httptest.Server
	pls   []string
	segs  map[string][]byte
	files map[string][]byte

	mu    sync.Mutex
	round int
	hits  map[string]int
}

func newAdvLive(t *testing.T, pls []string, segs, files map[string][]byte) *advLive {
	t.Helper()
	a := &advLive{pls: pls, segs: segs, files: files, hits: map[string]int{}}
	a.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		a.mu.Lock()
		a.hits[path]++
		var round int
		if path == "/live.m3u8" {
			round = a.round
			if round >= len(a.pls) {
				round = len(a.pls) - 1
			}
			if a.round < len(a.pls)-1 {
				a.round++
			}
		}
		a.mu.Unlock()

		if path == "/live.m3u8" {
			text := a.pls[round]
			if strings.Contains(text, "{{") {
				_, port, _ := net.SplitHostPort(strings.TrimPrefix(a.srv.URL, "http://"))
				text = strings.ReplaceAll(text, "{{BASE}}", a.srv.URL)
				text = strings.ReplaceAll(text, "{{PORT}}", port)
			}
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			io.WriteString(w, text)
			return
		}
		if b, ok := a.segs[path]; ok {
			w.Write(b)
			return
		}
		if b, ok := a.files[path]; ok {
			w.Write(b)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(a.srv.Close)
	return a
}

func (a *advLive) url() string          { return a.srv.URL + "/live.m3u8" }
func (a *advLive) client() *http.Client { return a.srv.Client() }

// hitsFor 某路径被请求的次数（key/init/分片断言用）。
func (a *advLive) hitsFor(path string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.hits[path]
}

// advSeg 第 i 个可复现明文分片：n 为 16 的倍数（CBC 对齐），首两字节带序号，
// 末字节固定 0 —— 使 decryptCBC 的 stripPKCS7 判定 p<=0 而不剥填充，加密用例
// 才能逐字节断言"产物 = 明文拼接"。
func advSeg(i, n int) []byte {
	b := make([]byte, n)
	for j := range b {
		b[j] = byte((i*29 + j*7) % 241)
	}
	// 模拟真实 TS 分片：首字节为同步字节 0x47（解密自校验据此识别正确密钥）。
	b[0] = 0x47
	b[n-1] = 0
	return b
}

// advSegPath 明文分片在 advLive 上的路径（清单内写相对名 seg<i>.ts）。
func advSegPath(i int) string { return fmt.Sprintf("/seg%d.ts", i) }

// encPL 生成一轮 AES-128 加密直播清单：keyURI 为空 ⇒ 明文；ivHex 为空 ⇒
// 不给 IV（客户端按 media sequence 派生，RFC 8216 §4.3.2.4）。
func encPL(keyURI, ivHex string, idx []int, endList bool) string {
	var b strings.Builder
	b.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:0\n")
	if keyURI != "" {
		fmt.Fprintf(&b, "#EXT-X-KEY:METHOD=AES-128,URI=%q", keyURI)
		if ivHex != "" {
			fmt.Fprintf(&b, ",IV=%s", ivHex)
		}
		b.WriteString("\n")
	}
	for _, i := range idx {
		fmt.Fprintf(&b, "#EXTINF:1.0,\nseg%d.ts\n", i)
	}
	if endList {
		b.WriteString("#EXT-X-ENDLIST\n")
	}
	return b.String()
}

// fmp4PL 生成一轮 fMP4 直播清单（EXT-X-MAP + moof/mdat 分片）。
func fmp4PL(mapURI string, frags []int, endList bool) string {
	var b strings.Builder
	b.WriteString("#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:0\n")
	fmt.Fprintf(&b, "#EXT-X-MAP:URI=%q\n", mapURI)
	for _, i := range frags {
		fmt.Fprintf(&b, "#EXTINF:1.0,\nfrag%d.m4s\n", i)
	}
	if endList {
		b.WriteString("#EXT-X-ENDLIST\n")
	}
	return b.String()
}

// mustParseMedia 离线解析一段清单文本（不发起任何请求），返回 media。
func mustParseMedia(t *testing.T, base, text string) *Media {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatalf("测试前提：base URL 非法 %q: %v", base, err)
	}
	_, m, err := Parse(u, []byte(text))
	if err != nil || m == nil {
		t.Fatalf("清单解析失败（base=%s）: %v", base, err)
	}
	return m
}

// ⑫ AES-128 加密直播（含 mid-stream 换 key）：服务端提供两把 key 与对应
// 密文分片，断言产物恰为「明文按序拼接」——第一轮 k1+显式 IV 的两片、第二轮
// k2+seq 派生 IV 的两片都要正确解出；且每把 key 的 URI 只请求一次。
func TestLiveAES128RotatedKeysProducePlaintext(t *testing.T) {
	shortLiveTiming(t)
	const segLen = 48 // 16 的倍数
	k1 := []byte("0123456789abcdef")
	k2 := []byte("fedcba9876543210")
	iv1 := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	const ivHex = "0x000102030405060708090a0b0c0d0e0f"

	plain := make([][]byte, 4)
	for i := range plain {
		plain[i] = advSeg(i, segLen)
	}
	// 分片密文：0/1 用 k1 + 显式 IV；2/3 用 k2 + media sequence 派生 IV。
	segs := map[string][]byte{
		advSegPath(0): encryptAES(k1, iv1, plain[0]),
		advSegPath(1): encryptAES(k1, iv1, plain[1]),
		advSegPath(2): encryptAES(k2, seqIV(2), plain[2]),
		advSegPath(3): encryptAES(k2, seqIV(3), plain[3]),
	}
	// 第二轮清单里再插一个 EXT-X-KEY：同一清单内 mid-stream 换钥（curKey 切换）。
	pl2 := "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:0\n" +
		fmt.Sprintf("#EXT-X-KEY:METHOD=AES-128,URI=%q,IV=%s\n", "k1.bin", ivHex) +
		"#EXTINF:1.0,\nseg0.ts\n#EXTINF:1.0,\nseg1.ts\n" +
		fmt.Sprintf("#EXT-X-KEY:METHOD=AES-128,URI=%q\n", "k2.bin") +
		"#EXTINF:1.0,\nseg2.ts\n#EXTINF:1.0,\nseg3.ts\n#EXT-X-ENDLIST\n"

	a := newAdvLive(t, []string{
		encPL("k1.bin", ivHex, []int{0, 1}, false),
		pl2,
	}, segs, map[string][]byte{
		"/k1.bin": k1,
		"/k2.bin": k2,
	})

	dir := t.TempDir()
	if err := DownloadLive(context.Background(), a.url(), LiveOptions{
		Client:       a.client(),
		Dir:          dir,
		Out:          "enc.ts",
		MaxDuration:  5 * time.Second,
		PollInterval: 20 * time.Millisecond,
	}); err != nil {
		t.Fatalf("AES-128 直播录制失败: %v", err)
	}
	var want []byte
	for _, p := range plain {
		want = append(want, p...)
	}
	got := mustReadFile(t, filepath.Join(dir, "enc.ts"))
	if string(got) != string(want) {
		t.Fatalf("产物 %d 字节，期望 %d（明文按序拼接）", len(got), len(want))
	}
	if n := a.hitsFor("/k1.bin"); n != 1 {
		t.Fatalf("k1 请求 %d 次，期望 1（每 key URI 缓存一次）", n)
	}
	if n := a.hitsFor("/k2.bin"); n != 1 {
		t.Fatalf("k2 请求 %d 次，期望 1（每 key URI 缓存一次）", n)
	}
	st := readLiveState(t, filepath.Join(dir, "enc.ts.rec.json"))
	if !st.Enc || !strings.HasSuffix(st.KeyURI, "/k2.bin") {
		t.Fatalf("续录状态未记录换钥后的 key URI：%+v", st)
	}
}

// ⑬ fMP4 直播：清单带 EXT-X-MAP + 两个分片 → 产物 = init + frag0 + frag1；
// LiveOutputExtension 返回 .mp4（TS 清单返回 .ts）；重启续录不重复写 init
// （init 段全局只被请求一次）。
func TestLiveFMP4InitWrittenOnceAndFragmentsAppended(t *testing.T) {
	shortLiveTiming(t)
	initSeg := []byte("\x00\x00\x00\x18ftypiso6\x00\x00\x02\x00iso6mp41")
	frag0 := []byte("\x00\x00\x00\x10moof-FRAG0-mdat-AAAA")
	frag1 := []byte("\x00\x00\x00\x10moof-FRAG1-mdat-BBBB")

	a := newAdvLive(t, []string{
		fmp4PL("init.mp4", []int{0}, true),    // 第一轮：init + frag0
		fmp4PL("init.mp4", []int{0, 1}, true), // 续录轮：只剩 frag1 待写
	}, map[string][]byte{
		"/frag0.m4s": frag0,
		"/frag1.m4s": frag1,
	}, map[string][]byte{
		"/init.mp4": initSeg,
	})

	dir := t.TempDir()
	dst := filepath.Join(dir, "live.mp4")
	for round := 0; round < 2; round++ {
		if err := DownloadLive(context.Background(), a.url(), LiveOptions{
			Client:       a.client(),
			Dir:          dir,
			Out:          "live.mp4",
			MaxDuration:  5 * time.Second,
			PollInterval: 20 * time.Millisecond,
		}); err != nil {
			t.Fatalf("第 %d 轮录制失败: %v", round+1, err)
		}
		want := append([]byte{}, initSeg...)
		want = append(want, frag0...)
		if round == 1 {
			want = append(want, frag1...)
		}
		if got := mustReadFile(t, dst); string(got) != string(want) {
			t.Fatalf("第 %d 轮产物 %d 字节，期望 %d（init+分片直拼）",
				round+1, len(got), len(want))
		}
	}
	if n := a.hitsFor("/init.mp4"); n != 1 {
		t.Fatalf("init 段被请求 %d 次，期望 1（续录重复写 init）", n)
	}
	st := readLiveState(t, dst+".rec.json")
	if !strings.HasSuffix(st.MapURI, "/init.mp4") {
		t.Fatalf("续录状态未记录已写 init：%+v", st)
	}
	if st.Segs != 2 {
		t.Fatalf("分片计数 %d，期望 2（init 段不计入分片数）", st.Segs)
	}
	if st.Bytes != int64(len(initSeg)+len(frag0)+len(frag1)) {
		t.Fatalf("字节检查点 %d，期望 %d（含 init 段）",
			st.Bytes, len(initSeg)+len(frag0)+len(frag1))
	}

	// 输出扩展名选择（调度层补扩展名用同一函数）：
	if got := LiveOutputExtension(mustParseMedia(t, "http://h/live.m3u8",
		fmp4PL("init.mp4", []int{0}, false))); got != ".mp4" {
		t.Fatalf("fMP4 直播扩展名 = %q，期望 .mp4", got)
	}
	if got := LiveOutputExtension(mustParseMedia(t, "http://h/live.m3u8",
		livePL(0, []int{0}, false))); got != ".ts" {
		t.Fatalf("TS 直播扩展名 = %q，期望 .ts", got)
	}
	if got := LiveOutputExtension(nil); got != ".ts" {
		t.Fatalf("nil 清单扩展名 = %q，期望回落 .ts", got)
	}
}

// ⑭ sameRegistrableDomain 纯函数表驱动（离线可测全部域名形态，无需 DNS）：
// 同名注册域的不同子域互认、跨注册域拒绝、IP 字面量要求 host:port 全等。
func TestSameRegistrableDomain(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
		why  string
	}{
		{"a.example.com", "b.example.com", true, "同注册域不同子域"},
		{"a.example.com", "example.com", true, "子域与注册域本身"},
		{"b.example.com", "example.com:8443", true, "域名判定忽略端口"},
		{"a.example.com", "a.example.net", false, "不同注册域"},
		{"a.example.net", "a.example.com", false, "不同注册域（反向）"},
		{"a.example.co.uk", "b.example.co.uk", true, "多级 TLD：eTLD+1 生效"},
		{"a.example.co.uk", "b.example.com", false, "多级 TLD 不同域"},
		{"127.0.0.1", "127.0.0.1", true, "同一 IP 无端口"},
		{"127.0.0.1:8000", "127.0.0.1:8000", true, "同一 IP 同端口"},
		{"127.0.0.1:8000", "127.0.0.1:9000", false, "同 IP 不同端口 = 跨站"},
		{"127.0.0.1", "localhost", false, "IP 与域名不同域"},
		{"localhost", "127.0.0.1", false, "域名与 IP 不同域（反向）"},
		{"localhost", "LOCALHOST", true, "单标签 host 全等（大小写不敏感）"},
		{"[::1]", "::1", true, "IPv6 方括号等价"},
		{"::1", "[::1]:8080", false, "IPv6 端口不同"},
		{"Example.COM.", "example.com", true, "大小写与 FQDN 结尾点归一"},
		{"", "example.com", false, "空 host 一律不同域"},
	}
	for _, c := range cases {
		if got := sameRegistrableDomain(c.a, c.b); got != c.want {
			t.Errorf("sameRegistrableDomain(%q, %q) = %v，期望 %v（%s）",
				c.a, c.b, got, c.want, c.why)
		}
	}
}

// ⑮ 跨主机集成（IP ↔ 域名）：清单在 127.0.0.1:PORT，分片写
// http://localhost:PORT/seg0.ts（同一监听、不同 host 名）→ 不同可注册域，
// 拒绝且不发起分片请求。同 host 放行由 ①（全相对 URL 的滚动录制）覆盖，
// 同 IP 不同端口的拒绝由 ⑦ 覆盖。
func TestLiveCrossHostDifferentNameRejected(t *testing.T) {
	shortLiveTiming(t)
	plText := "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:0\n" +
		"#EXTINF:1.0,\nhttp://localhost:{{PORT}}/seg0.ts\n"
	a := newAdvLive(t, []string{plText},
		map[string][]byte{"/seg0.ts": advSeg(0, 32)}, nil)

	dir := t.TempDir()
	err := DownloadLive(context.Background(), a.url(), LiveOptions{
		Client:       a.client(),
		Dir:          dir,
		Out:          "cross-name.ts",
		MaxDuration:  time.Second,
		PollInterval: 20 * time.Millisecond,
	})
	if err == nil || !strings.Contains(err.Error(), "分片主机与清单不一致") {
		t.Fatalf("同 IP 不同 host 名应被拒绝，得到 %v", err)
	}
	if !strings.Contains(err.Error(), "可注册域") {
		t.Fatalf("错误信息应说明可注册域原因（同域不同子域允许）: %v", err)
	}
	if n := a.hitsFor("/seg0.ts"); n != 0 {
		t.Fatalf("被拒绝的跨域分片仍被请求 %d 次", n)
	}
	if fi, serr := os.Stat(filepath.Join(dir, "cross-name.ts")); serr == nil && fi.Size() != 0 {
		t.Fatalf("拒绝路径不应写出字节，实际 %d", fi.Size())
	}
}

// ⑯ CDN 多级子域放行/拒绝（离线，纯 URL 判定；不解析 DNS）：
// 直接驱动 validate——"同注册域不同子域/端口放行、跨注册域拒绝并说明原因"。
// 这补上了"httptest 无法离线提供多级子域"的空档（判定只看 URL 文本）。
func TestLiveValidateRegistrableDomainSubdomains(t *testing.T) {
	stubLiveResolver(t, nil) // 离线：所有域名解析为空（= 非私网，不发 DNS）
	const plURL = "http://media.example.com/live.m3u8"
	mk := func(segHost string) *Media {
		pl := "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:0\n" +
			"#EXTINF:1.0,\nhttp://" + segHost + "/s0.ts\n"
		return mustParseMedia(t, plURL, pl)
	}
	r := &liveRecorder{ctx: context.Background(), keyFeed: map[string][]byte{}}

	for _, host := range []string{
		"cdn.example.com",        // 同域不同子域
		"a.b.cdn.example.com",    // 多级子域
		"media.example.com:8080", // 同域不同端口
		"media.example.com",      // 同 host
	} {
		if err := r.validate(mk(host), plURL); err != nil {
			t.Fatalf("同注册域 %q 应放行: %v", host, err)
		}
	}
	err := r.validate(mk("edge.example.net"), plURL)
	if err == nil || !strings.Contains(err.Error(), "可注册域") {
		t.Fatalf("跨注册域应拒绝并说明原因，得到 %v", err)
	}
	// DRM 兜底：解析期拦不住时 validate 也必须拒绝（哨兵双兼容）。
	drm := mustParseMedia(t, plURL, "#EXTM3U\n#EXT-X-TARGETDURATION:1\n"+
		"#EXT-X-MEDIA-SEQUENCE:0\n#EXTINF:1.0,\nhttp://media.example.com/s0.ts\n")
	drm.Segments[0].Key = &Key{Method: "SAMPLE-AES", URI: "http://media.example.com/k"}
	if err := r.validate(drm, plURL); !errors.Is(err, ErrLiveDRM) {
		t.Fatalf("SAMPLE-AES 分片应被 validate 以 ErrLiveDRM 拒绝，得到 %v", err)
	}
}

// ⑰ REVIEW-FIX-20261211b：同 URI 换钥（清单 key 与分片实际密钥不一致）时，
// CBC 解出的是乱码而非错误 —— 必须靠明文形态自校验拒绝，绝不把脏字节写进产物。
func TestLiveWrongKeyNeverWritesGarbage(t *testing.T) {
	shortLiveTiming(t)
	initSeg := []byte("\x00\x00\x00\x18ftypiso6\x00\x00\x02\x00iso6mp41")
	k1 := []byte("0123456789abcdef")
	k2 := []byte("fedcba9876543210")
	frag0 := []byte("\x00\x00\x00\x10moof-FRAG0-mdat-AAAA")
	frag1 := []byte("\x00\x00\x00\x10moof-FRAG1-mdat-BBBB")

	pl := "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:0\n" +
		"#EXT-X-MAP:URI=\"init.mp4\"\n" +
		fmt.Sprintf("#EXT-X-KEY:METHOD=AES-128,URI=%q,IV=0x000102030405060708090a0b0c0d0e0f\n", "k1.bin") +
		"#EXTINF:1.0,\nfrag0.m4s\n#EXTINF:1.0,\nfrag1.m4s\n#EXT-X-ENDLIST\n"

	a := newAdvLive(t, []string{pl}, map[string][]byte{
		"/frag0.m4s": encryptAES(k2, []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}, frag0),
		"/frag1.m4s": encryptAES(k2, []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}, frag1),
	}, map[string][]byte{
		"/init.mp4": initSeg,
		"/k1.bin":   k1, // 清单宣告 k1，分片实际用 k2 加密
	})

	dir := t.TempDir()
	err := DownloadLive(context.Background(), a.url(), LiveOptions{
		Client:       a.client(),
		Dir:          dir,
		Out:          "badkey.mp4",
		MaxDuration:  3 * time.Second,
		PollInterval: 20 * time.Millisecond,
	})
	if err == nil {
		t.Fatal("错钥应报缺失/失败，而不是静默成功")
	}
	got := mustReadFile(t, filepath.Join(dir, "badkey.mp4"))
	if len(got) != len(initSeg) {
		t.Fatalf("产物 %d 字节，期望仅 init（%d）——错钥分片不得写入", len(got), len(initSeg))
	}
	if string(got) != string(initSeg) {
		t.Fatal("产物含非 init 字节（疑似脏明文）")
	}
}

// ═══════════════════════════════════════════════════════════════════════════
// REVIEW-P2-20261211：同注册域 SSRF 加固 + Missing 列表上限
// 全部离线：DNS 解析打桩，无公网依赖。
// ═══════════════════════════════════════════════════════════════════════════

// stubLiveResolver 替换私网判定的 DNS 解析器：byName 里没有的 host 解析为空
// （= 非私网，等价于"解析失败"），保证用例不发真实 DNS。
func stubLiveResolver(t *testing.T, byName map[string][]net.IP) {
	t.Helper()
	old := liveResolveHostIPs
	liveResolveHostIPs = func(host string) []net.IP { return byName[host] }
	resetLiveHostPrivCache()
	t.Cleanup(func() {
		liveResolveHostIPs = old
		resetLiveHostPrivCache()
	})
}

// ⑱ hostIsPrivateOrLoopback 表驱动：localhost / 127.0.0.1 / 10.x / 192.168.x /
// ::1 各自带端口形态，外加 CGNAT、链路本地、ULA、0.0.0.0 与公网对照。
func TestHostIsPrivateOrLoopbackTable(t *testing.T) {
	stubLiveResolver(t, map[string][]net.IP{
		"lan.example.com":  {net.ParseIP("10.1.2.3")},
		"edge.example.com": {net.ParseIP("192.168.1.10")},
		"cdn.example.com":  {net.ParseIP("203.0.113.9")}, // TEST-NET-3，公网语义
	})
	cases := []struct {
		host string
		want bool
		why  string
	}{
		{"localhost", true, "RFC 6761 保留名"},
		{"localhost:16800", true, "localhost + 端口"},
		{"app.localhost", true, "*.localhost 子域"},
		{"LOCALHOST", true, "大小写不敏感"},
		{"127.0.0.1", true, "IPv4 回环"},
		{"127.0.0.1:8080", true, "回环 + 端口"},
		{"127.1.2.3", true, "127/8 全段回环"},
		{"10.0.0.5", true, "RFC1918 10/8"},
		{"10.255.255.254:9000", true, "10/8 + 端口"},
		{"172.16.3.4", true, "RFC1918 172.16/12"},
		{"192.168.1.10", true, "RFC1918 192.168/16"},
		{"192.168.1.10:8443", true, "192.168/16 + 端口"},
		{"[::1]", true, "IPv6 回环（方括号）"},
		{"[::1]:8080", true, "IPv6 回环 + 端口"},
		{"::1", true, "IPv6 回环（裸写法）"},
		{"[fd00::1]", true, "IPv6 ULA fc00::/7"},
		{"169.254.1.1", true, "链路本地 IPv4"},
		{"100.64.0.9", true, "CGNAT 100.64/10"},
		{"0.0.0.0", true, "未指定地址"},
		{"8.8.8.8", false, "公网 IPv4"},
		{"203.0.113.9:443", false, "公网 IPv4 + 端口"},
		{"cdn.example.com", false, "域名解析到公网"},
		{"lan.example.com", true, "域名解析到 10/8"},
		{"edge.example.com", true, "域名解析到 192.168/16"},
		{"unknown.example.net", false, "解析失败按未知→非私网"},
		{"", false, "空 host"},
	}
	for _, c := range cases {
		if got := hostIsPrivateOrLoopback(c.host); got != c.want {
			t.Errorf("hostIsPrivateOrLoopback(%q) = %v，期望 %v（%s）", c.host, got, c.want, c.why)
		}
	}
}

// ⑲ checkMediaURL：目标解析到私网/环回时同域兄弟子域不再放行（host:port 全等）。
func TestCheckMediaURLPrivateTargetRequiresExactHost(t *testing.T) {
	stubLiveResolver(t, map[string][]net.IP{
		"lan.example.com":   {net.ParseIP("10.1.2.3")},
		"edge.example.com":  {net.ParseIP("192.168.1.10")},
		"cdn.example.com":   {net.ParseIP("203.0.113.9")},
		"other.example.com": {net.ParseIP("203.0.113.10")},
	})
	parse := func(raw string) *url.URL {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		return u
	}
	cases := []struct {
		name     string
		playlist string
		media    string
		wantErr  bool
		wantMsg  string
	}{
		{"公网清单+公网同域兄弟子域 → 放行", "http://cdn.example.com/live.m3u8",
			"http://other.example.com/s0.ts", false, ""},
		{"私网清单+私网同域兄弟子域 → 拒绝", "http://lan.example.com/live.m3u8",
			"http://edge.example.com/s0.ts", true, "私网"},
		{"公网清单+私网同域兄弟子域 → 拒绝", "http://cdn.example.com/live.m3u8",
			"http://lan.example.com/s0.ts", true, "私网"},
		{"私网清单+同 host 同端口 → 放行", "http://lan.example.com:8080/live.m3u8",
			"http://lan.example.com:8080/s0.ts", false, ""},
		{"私网清单+同 host 不同端口 → 拒绝", "http://lan.example.com:8080/live.m3u8",
			"http://lan.example.com:9090/s0.ts", true, "host 全等"},
		{"127.0.0.1 同 host:port → 放行", "http://127.0.0.1:8000/live.m3u8",
			"http://127.0.0.1:8000/s0.ts", false, ""},
		{"127.0.0.1 同 host 不同端口 → 拒绝", "http://127.0.0.1:8000/live.m3u8",
			"http://127.0.0.1:9000/s0.ts", true, "可注册域"},
		{"localhost 同 host:port → 放行", "http://localhost:8000/live.m3u8",
			"http://localhost:8000/s0.ts", false, ""},
		{"localhost 清单+127.0.0.1 同端口 → 拒绝", "http://localhost:8000/live.m3u8",
			"http://127.0.0.1:8000/s0.ts", true, "可注册域"},
		{"10.x 清单+10.x 兄弟 → 拒绝", "http://10.0.0.5/live.m3u8",
			"http://10.0.0.6/s0.ts", true, "可注册域"},
		{"192.168.x 清单+192.168.x 兄弟 → 拒绝", "http://192.168.1.10:9000/live.m3u8",
			"http://192.168.1.11:9000/s0.ts", true, "可注册域"},
		{"[::1] 同 host:port → 放行", "http://[::1]:8000/live.m3u8",
			"http://[::1]:8000/s0.ts", false, ""},
		{"[::1] 同 host 不同端口 → 拒绝（IP 规则先命中）", "http://[::1]:8000/live.m3u8",
			"http://[::1]:9000/s0.ts", true, "可注册域"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := checkMediaURL(parse(c.playlist), c.media, "分片")
			if !c.wantErr {
				if err != nil {
					t.Fatalf("应放行，得到 %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("应拒绝（同域兄弟子域指向私网/不同端口）")
			}
			if c.wantMsg != "" && !strings.Contains(err.Error(), c.wantMsg) {
				t.Fatalf("错误信息应含 %q，得到 %v", c.wantMsg, err)
			}
		})
	}
}

// ⑳ REVIEW-P2-20261211：Missing 列表设上限——超出只计数不追加，.rec.json 不膨胀。
func TestLiveMissingListCapped(t *testing.T) {
	const extra = 500
	r := &liveRecorder{ctx: context.Background()}
	r.statePath = filepath.Join(t.TempDir(), "cap.ts.rec.json")
	for i := 0; i < liveMaxMissing+extra; i++ {
		r.addMissing(int64(i))
	}
	if len(r.st.Missing) != liveMaxMissing {
		t.Fatalf("Missing 长度 = %d, 期望上限 %d", len(r.st.Missing), liveMaxMissing)
	}
	if got := r.missingTotal(); got != liveMaxMissing+extra {
		t.Fatalf("missingTotal = %d, 期望真实总数 %d", got, liveMaxMissing+extra)
	}
	if r.st.Missing[0] != 0 || r.st.Missing[liveMaxMissing-1] != int64(liveMaxMissing-1) {
		t.Fatalf("前缀保留顺序错乱: head=%d tail=%d", r.st.Missing[0], r.st.Missing[liveMaxMissing-1])
	}

	// 落盘：数组截断到上限、真实总数在 missing_total 里
	if err := r.writeState(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(r.statePath)
	if err != nil {
		t.Fatal(err)
	}
	var back liveState
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if len(back.Missing) != liveMaxMissing || back.MissingTotal != liveMaxMissing+extra {
		t.Fatalf("落盘回读 = len(missing)=%d missing_total=%d, want %d/%d",
			len(back.Missing), back.MissingTotal, liveMaxMissing, liveMaxMissing+extra)
	}
	// 体积有界：1000 条 seq（最长 1500 → 4~5 字节）远小于 1MB
	if len(b) > 32*1024 {
		t.Fatalf(".rec.json 体积 %d 字节，超出预期（状态文件每个分片都会重写）", len(b))
	}

	// 旧状态兼容：只有 missing 列表、没有 missing_total → 以列表长度兜底
	legacy := &liveRecorder{st: liveState{Missing: []int64{7, 8, 9}}}
	if legacy.missingTotal() != 3 {
		t.Fatalf("旧状态 missingTotal = %d, want 3", legacy.missingTotal())
	}
	// 读入超限的历史列表 → trimMissing 截断并把真实数量搬进 missing_total
	big := &liveRecorder{st: liveState{Missing: make([]int64, liveMaxMissing*3)}}
	big.trimMissing()
	if len(big.st.Missing) != liveMaxMissing || big.st.MissingTotal != liveMaxMissing*3 {
		t.Fatalf("trimMissing = len %d / total %d, want %d / %d",
			len(big.st.Missing), big.st.MissingTotal, liveMaxMissing, liveMaxMissing*3)
	}

	// 收尾汇总报真实总数，并说明列表已截断
	se := r.summaryErr()
	if se == nil {
		t.Fatal("有缺失时应返回汇总错误")
	}
	if !strings.Contains(se.Error(), fmt.Sprint(liveMaxMissing+extra)) {
		t.Fatalf("汇总应报真实总数 %d: %v", liveMaxMissing+extra, se)
	}
	if !strings.Contains(se.Error(), "仅保留前") {
		t.Fatalf("汇总应说明列表已截断: %v", se)
	}
}
