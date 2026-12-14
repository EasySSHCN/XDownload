// Package segmenter implements the adaptive multi-connection download
// engine: PROBE → SPLIT → TAIL with exponential-backoff retries and
// per-segment resume bitmaps (design §3.1).
//
// R-20261129-008 (SEG-EVICT): per-connection 5s sliding-window speed
// sampling; speed-gap-triggered bisection (>2× slowest/fastest and
// remaining > 2×MinSplitSize); bad-source eviction (3 consecutive
// windows < 10% of global mean → remaining range re-dispatched);
// immediate rescheduling on segment-completion events; per-seg speed
// persisted in every bitmap snapshot for warm restarts.
package segmenter

import (
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xdownload/xdownload/internal/config"
	"github.com/xdownload/xdownload/internal/core/h3"
	"github.com/xdownload/xdownload/internal/core/integrity"
	"github.com/xdownload/xdownload/internal/core/tlsfp"
)

const (
	MinSplitSize   int64 = 4 << 20 // 4 MB, design §7
	MinFileToSplit int64 = 8 << 20
	MaxConns             = 32
	InitialSegs          = 4
	SplitTick            = 5 * time.Second
	MaxTries             = 20
	BackoffBase          = 2 * time.Second
	BackoffMax           = 300 * time.Second
	PersistEvery         = 5 * time.Second
)

// SEG-EVICT policy constants (R-20261129-008).
const (
	SpeedWindowDur   = 5 * time.Second // sliding-window sample period per connection
	EvictStreakLimit = 3               // consecutive low windows before eviction
	EvictRatio       = 0.10            // window speed < EvictRatio * global mean ⇒ low
	SplitSpeedRatio  = 2.0             // slowest*2 < fastest ⇒ eligible for bisection
)

// Test tunables (production defaults mirror the consts above).
var (
	speedWindowDur   = SpeedWindowDur
	monitorTick      = SplitTick
	evictStreakLimit = EvictStreakLimit
	evictRatio       = EvictRatio
	splitSpeedRatio  = SplitSpeedRatio
	speedGateEnabled = true // false ⇒ legacy always-split behaviour (A/B benchmarks)
	persistEvery     = PersistEvery
)

// Segment is one ranged piece of the target file.
type Segment struct {
	ID    int64   `json:"id"`
	Start int64   `json:"start"`
	End   int64   `json:"end"` // inclusive
	Done  int64   `json:"done"`
	Conn  int     `json:"conn"`            // carrier connection index, -1 = idle, -2 = evicted
	Speed float64 `json:"speed,omitempty"` // bytes/sec, last sampled window (R-20261129-008 ④)
	// SourceURL is the multi-source binding (R-20261129-011 ①): the URI the
	// dispatcher bound this segment to. Empty in single-source mode and in
	// pre-P4 bitmaps (④ old bitmaps resume as single-source-compatible).
	SourceURL string `json:"source_url,omitempty"`
}

// BitmapVersion is the bitmap schema written since R-20261129-011. Version 0
// (absent field) marks legacy pre-P4 bitmaps: they carry no SourceURL
// bindings and resume as single-source-compatible (④).
const BitmapVersion = 2

// ProbeResult carries server capability facts from the single-connection probe.
type ProbeResult struct {
	TotalSize    int64
	AcceptRanges bool
	ETag         string
	LastModified string
	SpeedSample  float64 // bytes/sec observed during probe
}

// Probe performs a HEAD (fallback ranged GET) and reports capabilities.
func Probe(ctx context.Context, uri string, client *http.Client) (*ProbeResult, error) {
	return ProbeHeaders(ctx, uri, client, nil)
}

// ProbeHeaders 同 Probe，但探测请求携带任务级自定义头（R-20261207-009）：
// 防盗链站点的 HEAD/Range 探测同样需要 Referer/UA 才能通过。headers 为
// nil/空时零行为（请求头与历史版本一致）。探测自身的 Range: bytes=0-0
// 控制头后置设置，优先不被任务头覆盖。
func ProbeHeaders(ctx context.Context, uri string, client *http.Client, headers map[string]string) (*ProbeResult, error) {
	// R-20261205-006：探测阶段视作一个独立任务（random 指纹按任务抽签）；派生可取消
	// ctx 保证返回时任务级连接池被回收。上游 ctx 已带任务标记则沿用同一身份。
	pctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ctx = tlsfp.WithTask(pctx)
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, uri, nil)
	if err != nil {
		return nil, err
	}
	ApplyTaskHeaders(req.Header, headers)
	resp, err := client.Do(req)
	if err == nil && resp.StatusCode == http.StatusOK {
		defer resp.Body.Close()
		return &ProbeResult{
			TotalSize:    resp.ContentLength,
			AcceptRanges: resp.Header.Get("Accept-Ranges") == "bytes",
			ETag:         resp.Header.Get("ETag"),
			LastModified: resp.Header.Get("Last-Modified"),
		}, nil
	}
	// HEAD blocked or failed → ranged GET probe.
	if resp != nil {
		resp.Body.Close()
	}
	req, err = http.NewRequestWithContext(ctx, http.MethodGet, uri, nil)
	if err != nil {
		return nil, err
	}
	ApplyTaskHeaders(req.Header, headers)
	req.Header.Set("Range", "bytes=0-0")
	resp, err = client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	// P1-CLIMB：探测阶段顺带测速（设计方案"阶段1 探测"此前有字段无实现——
	// SpeedSample 声明后从未赋值）。再读最多 64KB 计时；耗时 <20ms 样本
	// 不可信（缓存/本地回环抖动），宁缺毋滥不填。
	started := time.Now()
	sampled, _ := io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	sampleEl := time.Since(started)
	pr := &ProbeResult{
		AcceptRanges: resp.StatusCode == http.StatusPartialContent,
		ETag:         resp.Header.Get("ETag"),
		LastModified: resp.Header.Get("Last-Modified"),
	}
	// P0-PROBE-20261210（D6）：非 2xx 状态（404/403/500…）此前被当作"0 字节成功"，
	// 任务被误标完成（0/0）。探测阶段即判终局错误，让失败原因可见并可重试。
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return nil, fmt.Errorf("probe HTTP %d", resp.StatusCode)
	}
	if sampled > 0 && sampleEl >= 20*time.Millisecond {
		pr.SpeedSample = float64(sampled) / sampleEl.Seconds()
	}
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		var s, e, total int64
		if _, err := fmt.Sscanf(cr, "bytes %d-%d/%d", &s, &e, &total); err == nil {
			pr.TotalSize = total
		}
	} else if resp.StatusCode == http.StatusOK {
		pr.TotalSize = resp.ContentLength
	}
	// P0-PROBE-20261210（D6 补）：206 必须带 Content-Range 才能确定长度；缺失时
	// TotalSize 会以 0 进入 NewSegments → 单段 End=-1 → 被误标 0/0 完成。此处判错。
	if resp.StatusCode == http.StatusPartialContent && pr.TotalSize <= 0 {
		return nil, fmt.Errorf("probe HTTP 206 missing Content-Range")
	}
	return pr, nil
}

// NewSegments creates the initial segment split over [0,size).
func NewSegments(size int64, n int) []Segment {
	segs := make([]Segment, 0, n)
	chunk := size / int64(n)
	if chunk < MinSplitSize {
		return []Segment{{ID: 0, Start: 0, End: size - 1, Conn: -1}}
	}
	var start int64
	for i := 0; i < n; i++ {
		end := start + chunk - 1
		if i == n-1 {
			end = size - 1
		}
		segs = append(segs, Segment{ID: int64(i), Start: start, End: end, Conn: -1})
		start = end + 1
	}
	return segs
}

// SplitSegment bisects the segment at slowIdx in-place; new tail is appended
// through the slice pointer so the caller's slice header stays authoritative.
// The tail is queued idle (Conn=-1) for the dispatcher; Speed resets on the tail.
func SplitSegment(segsPtr *[]Segment, slowIdx int) bool {
	segs := *segsPtr
	s := segs[slowIdx]
	length := s.End - s.Start + 1
	left := s.Done
	right := length - left
	if right < 2*MinSplitSize {
		return false
	}
	half := s.Start + left + right/2
	tail := Segment{ID: int64(len(segs)), Start: half, End: s.End, Conn: -1}
	segs[slowIdx] = Segment{ID: s.ID, Start: s.Start, End: half - 1, Done: s.Done, Conn: s.Conn, Speed: s.Speed}
	*segsPtr = append(segs, tail)
	return true
}

// AdaptiveMaxConns caps concurrency by estimated bandwidth (2Mbps each).
func AdaptiveMaxConns(estBytesPerSec float64) int {
	if estBytesPerSec <= 0 {
		return InitialSegs
	}
	n := int(math.Ceil(estBytesPerSec / (2_000_000 / 8)))
	if n < InitialSegs {
		n = InitialSegs
	}
	if n > MaxConns {
		n = MaxConns
	}
	return n
}

// Backoff returns the delay for attempt n (0-based), capped.
func Backoff(n int) time.Duration {
	d := BackoffBase * time.Duration(1<<uint(n))
	if d > BackoffMax || d <= 0 {
		return BackoffMax
	}
	return d
}

// Bitmap is the resume state serialised to disk every PersistEvery.
type Bitmap struct {
	Segments []Segment `json:"segments"`
	Version  int       `json:"version,omitempty"` // BitmapVersion; 0 = legacy pre-P4 bitmap (④)
}

// netDefaults 是进程级传输参数（由 SetNetConfig 注入）。未注入时
// NewHTTPClient 仅按 verifyTLS 参数构建原生 go 栈客户端（历史行为）。
var netDefaults atomic.Pointer[config.NetCfg]

// SetNetConfig 注入进程级网络配置（net.tls_fingerprint / net.verify_tls），
// 之后由 NewHTTPClient 构建的客户端按该配置选择 TLS 指纹
// （默认 go = 原生 crypto/tls 栈，与历史版本行为零差异）。
// 应在创建调度器前调用一次（config.Load 之后）。
func SetNetConfig(n config.NetCfg) { netDefaults.Store(&n) }

// NetConfig 读回进程级网络配置（未注入返回 nil）——调度器构造时据此重建 client。
func NetConfig() *config.NetCfg { return netDefaults.Load() }

// NewHTTPClient 构建 HTTP 客户端。R-20261205-006：传输层统一经 tlsfp 构建——
// 已调用 SetNetConfig 时按配置构建（含浏览器 TLS 指纹）；否则保持历史语义：
// 原生 go 栈（TLSClientConfig.InsecureSkipVerify=!verifyTLS、ProxyFromEnvironment、
// ForceAttemptHTTP2），与改造前逐字段一致。
func NewHTTPClient(verifyTLS bool) *http.Client {
	if n := netDefaults.Load(); n != nil {
		return NewHTTPClientWithNet(*n)
	}
	return NewHTTPClientWithNet(config.NetCfg{VerifyTLS: verifyTLS})
}

// NewHTTPClientWithNet 按显式网络配置构建客户端（不读进程级默认值）。
// 指纹名非法时回退原生 go 栈，保证引擎始终可用。
// GD-13（R-20261205-016）：net.http3=true 时在 tlsfp 客户端外层包一层 h3
// （Alt-Svc 自协商 → QUIC 升级，失败自动降级）；关闭时逐字节等价原路径。
func NewHTTPClientWithNet(n config.NetCfg) *http.Client {
	c := tlsfp.NewClientCompat(n)
	// REVIEW-FIX-20261211b：QUIC 无 CONNECT 隧道语义，h3 会绕过代理直拨 UDP；
	// 配置了代理时禁用 h3（回退 h1/h2 走代理），避免"开了代理却漏真实 IP"。
	if !n.HTTP3 || strings.TrimSpace(n.Proxy) != "" {
		return c
	}
	return h3.Wrap(c, h3.Options{Enabled: true, ProbeTimeout: 3 * time.Second, HostTTL: 10 * time.Minute})
}

// speedWindow is one connection's sliding-window byte counter. Rotate()
// finalises a window once at least speedWindowDur has elapsed since the
// window opened; between rotations the previous computed speed stands.
type speedWindow struct {
	dur   time.Duration
	mu    sync.Mutex
	bytes int64
	start time.Time
	speed float64
}

func newSpeedWindow(d time.Duration) *speedWindow { return &speedWindow{dur: d} }

func (w *speedWindow) Add(n int64) {
	w.mu.Lock()
	if w.start.IsZero() {
		w.start = time.Now()
	}
	w.bytes += n
	w.mu.Unlock()
}

// Rotate finalises the window if it is due and returns the last computed speed.
func (w *speedWindow) Rotate(now time.Time) float64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.start.IsZero() {
		if el := now.Sub(w.start); el >= w.dur {
			w.speed = float64(w.bytes) / el.Seconds()
			w.bytes = 0
			w.start = now
		}
	}
	return w.speed
}

func (w *speedWindow) Speed() float64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.speed
}

// ShouldSpeedSplit reports whether SEG-EVICT speed gating warrants a
// bisection, returning the slowest in-flight segment index. Gate ①:
// slowest*SplitSpeedRatio < fastest AND slowest remaining > 2×MinSplitSize.
func ShouldSpeedSplit(segs []Segment) (slowIdx int, ok bool) {
	var mn, mx float64
	slow := -1
	for i := range segs {
		s := &segs[i]
		if s.Conn < 0 || s.Speed <= 0 {
			continue
		}
		if s.End-s.Start+1-s.Done <= 0 {
			continue
		}
		if mx == 0 || s.Speed > mx {
			mx = s.Speed
		}
		if mn == 0 || s.Speed < mn {
			mn = s.Speed
			slow = i
		}
	}
	if slow < 0 || mx <= 0 {
		return -1, false
	}
	if mn*splitSpeedRatio >= mx {
		return -1, false
	}
	if segs[slow].End-segs[slow].Start+1-segs[slow].Done <= 2*MinSplitSize {
		return -1, false
	}
	return slow, true
}

func hasSpeedSamples(segs []Segment) bool {
	for i := range segs {
		if segs[i].Conn >= 0 && segs[i].Speed > 0 {
			return true
		}
	}
	return false
}

// SplitSlowest bisects one segment. With the speed gate on, it splits only
// when the slowest/fastest gap exceeds SplitSpeedRatio and the slowest has
// enough remaining bytes (R-20261129-008 ①); before any speed samples exist
// (cold start) it falls back to the legacy largest-remaining bisection.
// Returns true when a split happened.
func SplitSlowest(segsPtr *[]Segment) bool {
	segs := *segsPtr
	if speedGateEnabled && hasSpeedSamples(segs) {
		idx, ok := ShouldSpeedSplit(segs)
		if !ok {
			return false
		}
		return SplitSegment(segsPtr, idx)
	}
	// legacy / cold-start: bisect the largest-remaining segment.
	copied := make([]Segment, len(segs))
	copy(copied, segs)
	sort.SliceStable(copied, func(i, j int) bool {
		return (copied[i].End - copied[i].Start + 1 - copied[i].Done) > (copied[j].End - copied[j].Start + 1 - copied[j].Done)
	})
	for _, s := range copied {
		for i := range segs {
			if segs[i].ID == s.ID {
				if SplitSegment(segsPtr, i) {
					return true
				}
			}
		}
	}
	return false
}

// ValidateResume validates a stored bitmap against a fresh probe.
func ValidateResume(probe *ProbeResult, stored Bitmap, etag, lastMod string) bool {
	if probe.ETag != "" && etag != "" && probe.ETag != etag {
		return false // source changed → refuse resume (design §3.2)
	}
	if probe.LastModified != "" && lastMod != "" && probe.LastModified != lastMod {
		return false
	}
	var covered int64
	for _, s := range stored.Segments {
		if s.Start < 0 || s.End >= probe.TotalSize {
			return false
		}
		covered += s.End - s.Start + 1
	}
	return covered == probe.TotalSize
}

var _ = filepath.Join // keep import for future .xd helpers

// Download drives one URI download job with a dynamic dispatcher:
// connections pull idle segments from the pool; segment-completion events
// reschedule immediately (③); a per-tick monitor applies speed-diff splits (①)
// and bad-source eviction (②); every snapshot carries per-seg speed (④).
func Download(
	ctx context.Context,
	uri string,
	dst string,
	probe *ProbeResult,
	segs []Segment,
	etag, lastMod string,
	client *http.Client,
	onTick func(bm Bitmap),
	opts ...DownloadOption,
) error {
	var cfg downloadOpts
	for _, o := range opts {
		if o != nil {
			o(&cfg)
		}
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Truncate(probe.TotalSize); err != nil {
		return err
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	stop := make(chan struct{})
	tickDone := make(chan struct{})
	// cond broadcasts reschedule events (completion, split, eviction).
	// Waiters always re-read authoritative state under mu, so no wakeup
	// can be lost (a buffered channel would).
	cond := sync.NewCond(&mu)

	// P0-CLASSIFY-20261203：内部派生 ctx——终局错误（写盘失败等）时取消全部
	// worker 的在途请求与退避睡眠；外部 ctx（暂停/关停）经父取消继续生效。
	base, dcancel := context.WithCancel(ctx)
	defer dcancel()
	// R-20261205-006：本次下载即一个"任务"——random TLS 指纹按此抽签，任务级
	// 连接池在 dcancel()（下载结束 / 暂停 / 出错）时回收。
	dctx := tlsfp.WithTask(base)
	// fatalErr 非 nil 表示某连接遇到终局错误，任务整体立即失败（不再重试）。
	var fatalErr error

	// Stored/resumed bitmaps may carry stale Conn markers; normalize so the
	// dispatcher can pick unfinished segments.
	for i := range segs {
		s := &segs[i]
		if s.Done < s.End-s.Start+1 && s.Conn != -1 {
			s.Conn = -1
		}
	}

	// P1-CLIMB-20261203：并发硬上限与初始在飞数解耦——旧实现 nConns=len(segs)
	// 把 worker 池钉死在初始段数（二分只重排区间、连接数永不爬升，见
	// AdaptiveMaxConns 此前只有测试调用）。新模型：worker 池由爬山器驱动，
	// 从初始段数向硬上限动态扩容；段池按 ×8 工作窃取切片（planning.go），
	// 快连接干完立刻抢下一片，慢的只拖自己手上一片。
	cfgCeiling := cfg.maxConns
	if cfgCeiling <= 0 || cfgCeiling > MaxConns {
		cfgCeiling = MaxConns
	}
	// 🚨 SMOKEFIX-20261204（真机冒烟抓到）：初始 worker 数绝不能取 len(segs)——
	// ×8 切片后 len(segs)=并发×8（如 128 片），取段数会让任务起步就顶格
	// cfgCeiling(32) 连接，慢启动直接失效，正中 GeZi"瞬时开满被风控"的教训。
	// 正确起点：InitialSegs(4) 个 worker 窃取 128 片段池，之后由爬山器扩容；
	// 单片任务（<8MB/无 Range）沿用 1 worker。
	live := InitialSegs
	if len(segs) < live {
		live = len(segs)
	}
	if live < 1 {
		live = 1
	}
	// 探测阶段有可信测速样本时直接以带宽推算起步（设计方案"阶段1 探测"
	// 的实现；SpeedSample 此前声明后从未赋值）。
	if probe.SpeedSample > 0 {
		live = AdaptiveMaxConns(probe.SpeedSample)
		if live > cfgCeiling {
			live = cfgCeiling
		}
		if live < 1 {
			live = 1
		}
	}
	targetConns := live // 🚨 SMOKEFIX-20261204：扩容目标初始=起步数，只由爬山器抬升——
	// 旧值 cfgCeiling 会让 monitor 绕过爬升器（idle≥2 就孵化）直通 32 连接。
	climb := NewConnClimber(live)
	evictG := &evictGovernor{} // P1-MEDIAN：逐出节流器（本任务私有）

	type connState struct {
		win    *speedWindow
		streak int
		banned bool
		segIdx int
	}
	conns := make([]*connState, cfgCeiling) // 槽位按上限预留，供 monitor 扩容
	for i := range conns {
		conns[i] = &connState{win: newSpeedWindow(speedWindowDur), segIdx: -1}
	}

	// CONNS-20261202：连接级实时统计（与 conns 一一对应），任务详情面板数据源。
	type connStat struct {
		state     string
		addr      string
		host      string
		sourceURL string
		segID     int64
		bytesDown int64
		ageStart  time.Time
		lastByte  time.Time
		retries   int
		lastErr   string
		// P1-WMERGE：本连接已入队尚未落盘的包数（EOF 后等落盘的判据）。
		outstanding int
	}
	cstats := make([]*connStat, cfgCeiling)
	bornAt := time.Now()
	for i := range cstats {
		cstats[i] = &connStat{state: StateIdle, segID: -1, ageStart: bornAt, lastByte: bornAt}
	}

	// P1-WMERGE-20261203：写盘 goroutine——批量排序合并 + Done 记账唯一所有者。
	// 背压：sink 容量 = writeQueueCap 包；满时 reader 阻塞 → TCP 窗口收缩
	// → 下载速度自动降到磁盘速度（在飞写内存上界 = 队列容量 × 64KB）。
	sink := make(chan writePkt, writeQueueCap)
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		scratch := make([]byte, 0, writeBatchMax*(64<<10))
		flush := func(batch []writePkt) {
			for _, r := range mergeRuns(batch) {
				total := int(r.size)
				if total > len(scratch) {
					scratch = make([]byte, total)
				}
				w := 0
				for _, p := range r.pkts {
					copy(scratch[w:w+p.n], (*p.buf)[:p.n])
					w += p.n
				}
				mu.Lock()
				if fatalErr != nil { // 已终局：剩余 run 不再落盘，释放缓冲
					mu.Unlock()
					for _, p := range r.pkts {
						integrity.PutBuf(p.buf)
					}
					continue
				}
				if _, werr := f.WriteAt(scratch[:w], r.off); werr != nil {
					// P0-CLASSIFY：写盘失败 = 终局错误（磁盘满/权限拒绝重试
					// 不可能好转），立即取消全部在途连接并中止任务。
					fatalErr = TerminalErr("写盘", r.off, werr)
					mu.Unlock()
					for _, p := range r.pkts {
						integrity.PutBuf(p.buf)
					}
					dcancel()
					cond.Broadcast()
					continue
				}
				// Done 记账：恰好接上才推进；空洞不推进（续传补拉）；
				// 迟到包（逐出竞态）区间已覆盖 → 丢弃。
				for _, p := range r.pkts {
					if cfg.tracker != nil {
						cfg.tracker.Feed(p.off, (*p.buf)[:p.n]) // P5 ②: 只喂真实落盘数据
					}
					s := &segs[p.segIdx]
					rel := p.off - s.Start
					if rel == s.Done {
						s.Done += int64(p.n)
					}
					cstats[p.ci].outstanding--
				}
				mu.Unlock()
				cond.Broadcast() // 唤醒 EOF 等落盘 / 收尾等待者重新评估
			}
		}
		for {
			p, ok := <-sink
			if !ok {
				return // sink 已关闭且队列排空：落盘义务全部结清
			}
			batch := make([]writePkt, 0, writeBatchMax)
			batch = append(batch, p)
		drain:
			for len(batch) < writeBatchMax {
				select {
				case q, ok := <-sink:
					if !ok {
						break drain
					}
					batch = append(batch, q)
				default:
					break drain
				}
			}
			flush(batch)
		}
	}()

	// persist ticker
	go func() {
		defer close(tickDone)
		t := time.NewTicker(persistEvery)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				mu.Lock()
				snap := make([]Segment, len(segs))
				copy(snap, segs)
				mu.Unlock()
				onTick(Bitmap{Segments: snap, Version: BitmapVersion})
			case <-stop:
				mu.Lock()
				snap := make([]Segment, len(segs))
				copy(snap, segs)
				mu.Unlock()
				onTick(Bitmap{Segments: snap, Version: BitmapVersion})
				return
			}
		}
	}()

	pickLocked := func(ci int) int {
		for i := range segs {
			s := &segs[i]
			if s.Conn == -1 && s.Done < s.End-s.Start+1 {
				s.Conn = ci
				return i
			}
		}
		return -1
	}
	// anyWorkLocked: pending idle segments or another connection still active.
	anyWorkLocked := func() bool {
		for i := range segs {
			if segs[i].Conn == -1 && segs[i].Done < segs[i].End-segs[i].Start+1 {
				return true
			}
		}
		for ci, cs := range conns {
			if cs.segIdx >= 0 && !cs.banned {
				_ = ci
				return true
			}
		}
		return false
	}
	// runSeg downloads segment idx on connection ci, honouring eviction
	// (Conn flipped to -2 mid-flight aborts the transfer immediately).
	// Multi-source (R-20261129-011 ①②③): each attempt binds the best
	// parallel-eligible source from the pool, reports EWMA samples back,
	// demotes failing sources and falls back to backups/anchor on failure.
	runSeg := func(ci int, idx int) {
		cs := conns[ci]
		// P1-WMERGE：读缓冲改为每包从池领取，包的所有权随队列移交 writer，
		// reader 不再持有/复用本地长生命周期缓冲。
		src := ""     // bound source for the current attempt
		srcBytes := 0 // bytes read on the current attempt (EWMA sample)
		var srcStart time.Time
		// pickSource binds the best available source; falls back to the
		// probe anchor uri when the pool offers nothing parallel-eligible.
		pickSource := func() string {
			if cfg.pool == nil {
				return uri
			}
			if s := cfg.pool.PickURL(); s != "" {
				return s
			}
			if s := cfg.pool.FallbackURL(); s != "" { // ③ failover (backups included)
				return s
			}
			return uri
		}
		// releaseSource drops the current attempt's in-flight binding.
		releaseSource := func() {
			if cfg.pool != nil && src != "" {
				cfg.pool.Done(src)
				src = ""
			}
		}
		defer releaseSource()
		for attempt := 0; attempt < MaxTries; attempt++ {
			if attempt > 0 {
				select {
				case <-dctx.Done():
					return
				case <-time.After(Backoff(attempt - 1)):
				}
			}
			if dctx.Err() != nil {
				return
			}
			mu.Lock()
			seg := segs[idx]
			aborted := seg.Conn != ci
			mu.Unlock()
			if aborted {
				return
			}
			if seg.Done > seg.End-seg.Start {
				return
			}
			start := seg.Start + seg.Done
			if start > seg.End {
				return
			}
			// ① bind best source for this attempt (re-bind after failures)
			releaseSource()
			src = pickSource()
			srcBytes = 0
			srcStart = time.Now()
			mu.Lock()
			segs[idx].SourceURL = src
			// CONNS-20261202：尝试绑定阶段（面板显示 来源主机/承载分片）
			cstats[ci].state = StateConnecting
			cstats[ci].host = urlHost(src)
			cstats[ci].sourceURL = src
			cstats[ci].segID = int64(idx)
			mu.Unlock()
			req, err := http.NewRequestWithContext(dctx, http.MethodGet, src, nil)
			if err != nil {
				return
			}
			// R-20261207-009：任务级自定义头先叠加（防盗链 UA/Referer/凭据），
			// 引擎控制头 Range/If-Range 随后设置——同名任务键被覆盖，控制头优先。
			// 头只在请求构造处按 map 落键（O(键数)），解析已在 rpc 层一次性完成。
			ApplyTaskHeaders(req.Header, cfg.headers)
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, seg.End))
			if etag != "" {
				req.Header.Set("If-Range", etag)
			}
			// CONNS-20261202：捕获真实对端地址（面板 IP 列），重用连接同样上报。
			trace := &httptrace.ClientTrace{
				GotConn: func(info httptrace.GotConnInfo) {
					mu.Lock()
					cstats[ci].addr = info.Conn.RemoteAddr().String()
					mu.Unlock()
				},
			}
			req = req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
			resp, err := client.Do(req)
			if err != nil {
				if cfg.pool != nil {
					cfg.pool.Demote(src) // ② transport failure
				}
				mu.Lock()
				cstats[ci].retries++
				cstats[ci].lastErr = err.Error()
				cstats[ci].state = StateBackoff
				mu.Unlock()
				continue
			}
			if resp.StatusCode != http.StatusPartialContent && !(resp.StatusCode == http.StatusOK && seg.Start == 0) {
				resp.Body.Close()
				if cfg.pool != nil {
					cfg.pool.Demote(src) // ② protocol failure (e.g. 404 after source loss)
				}
				mu.Lock()
				cstats[ci].retries++
				cstats[ci].lastErr = fmt.Sprintf("HTTP %d（源拒绝分片请求）", resp.StatusCode)
				cstats[ci].state = StateBackoff
				mu.Unlock()
				continue
			}
			// LIMIT-20261129-009: throttle the body through the injected limiter.
			body := cfg.limiter.WrapReader(dctx, io.Reader(resp.Body))
			for {
				mu.Lock()
				live := segs[idx].Conn == ci
				mu.Unlock()
				if !live {
					resp.Body.Close()
					return
				}
				bp := integrity.GetBuf() // P1-WMERGE：包缓冲所有权移交 writer
				n, rerr := body.Read(*bp)
				if n > 0 {
					cs.win.Add(int64(n))
					srcBytes += n
					mu.Lock()
					if segs[idx].Conn != ci || fatalErr != nil {
						mu.Unlock()
						integrity.PutBuf(bp)
						resp.Body.Close()
						return
					}
					cstats[ci].outstanding++
					pkt := writePkt{segIdx: idx, ci: ci, off: start, buf: bp, n: n}
					mu.Unlock()
					// P1-WMERGE 背压点：队列满 → reader 阻塞 → TCP 窗口收缩
					// → 下载速度自动降到磁盘速度（内存上界 = 队列容量）。
					select {
					case sink <- pkt:
					case <-dctx.Done():
						integrity.PutBuf(bp)
						mu.Lock()
						cstats[ci].outstanding--
						mu.Unlock()
						resp.Body.Close()
						return
					}
					start += int64(n) // 读游标前移；Done 由 writer 落盘成功后推进
					mu.Lock()
					// CONNS-20261202：累计下行字节 + 数据新鲜度
					cstats[ci].bytesDown += int64(n)
					cstats[ci].lastByte = time.Now()
					cstats[ci].state = StateDownloading
					mu.Unlock()
				} else {
					integrity.PutBuf(bp)
				}
				if rerr != nil {
					break
				}
				if dctx.Err() != nil {
					resp.Body.Close()
					return
				}
			}
			resp.Body.Close()
			// P1-WMERGE：EOF 后等 writer 把本段已排队数据落盘（Done 归 writer
			// 所有）。落盘完成 → finished；被逐出/终局/暂停/确无在途包且未完成
			// （截断传输）→ 退出走常规分支。
			mu.Lock()
			for {
				seg := segs[idx]
				waiting := seg.Conn == ci && fatalErr == nil && dctx.Err() == nil &&
					cstats[ci].outstanding > 0 &&
					seg.Done < seg.End-seg.Start+1
				if !waiting {
					break
				}
				cond.Wait()
			}
			segFin := segs[idx]
			finished := segFin.Conn == ci && fatalErr == nil && dctx.Err() == nil &&
				segFin.Done >= segFin.End-segFin.Start+1
			mu.Unlock()
			if finished {
				if cfg.pool != nil && srcBytes > 0 {
					cfg.pool.Report(src, int64(srcBytes), time.Since(srcStart), false) // ② EWMA sample
				}
				return
			}
			if segFin.Conn != ci || fatalErr != nil || dctx.Err() != nil {
				return
			}
			// truncated transfer (server died mid-body) ⇒ demote + retry elsewhere
			if cfg.pool != nil {
				cfg.pool.Report(src, int64(srcBytes), time.Since(srcStart), true)
			}
			mu.Lock()
			cstats[ci].retries++
			cstats[ci].lastErr = "连接中断：服务器提前断开传输"
			cstats[ci].state = StateBackoff
			mu.Unlock()
		}
	}

	// worker: connection ci pulls segments until banned or no work remains.
	worker := func(ci int) {
		defer wg.Done()
		cs := conns[ci]
		mu.Lock()
		cstats[ci].ageStart = time.Now() // CONNS-20261202：连接年龄从开始取活算起
		mu.Unlock()
		for {
			mu.Lock()
			var idx = -1
			for {
				if cs.banned || dctx.Err() != nil {
					mu.Unlock()
					cond.Broadcast()
					return
				}
				idx = pickLocked(ci)
				if idx >= 0 {
					cs.segIdx = idx
					break
				}
				if !anyWorkLocked() {
					mu.Unlock()
					cond.Broadcast() // let fellow waiters re-evaluate and exit
					return
				}
				cond.Wait()
			}
			mu.Unlock()

			runSeg(ci, idx)

			mu.Lock()
			cs.segIdx = -1
			if cstats[ci].state != StateBanned {
				cstats[ci].state = StateIdle // CONNS-20261202：分片完成回 idle，等下一次取活
			}
			cond.Broadcast() // ③ completion event → reschedule idle connections
			mu.Unlock()
		}
	}

	for i := 0; i < live; i++ { // 初始批次只孵化 live 个，扩容由 monitor 驱动
		wg.Add(1)
		go worker(i)
	}

	// CONNS-20261202：每秒快照连接级状态 → ConnHub（详情面板轮询数据源）。
	if cfg.connHub != nil {
		go func() {
			t := time.NewTicker(time.Second)
			defer t.Stop()
			for {
				select {
				case <-t.C:
					mu.Lock()
					snap := make([]ConnInfo, live) // 🚨 SMOKEFIX：只报已孵化槽位，不报幽灵占位
					for ci := 0; ci < live; ci++ {
						cs := conns[ci]
						st := cstats[ci]
						snap[ci] = ConnInfo{
							Kind: "http", Index: ci, State: st.state,
							Addr: st.addr, Host: st.host, SourceURL: st.sourceURL,
							SegID:     st.segID,
							DownBPS:   SanitizeFloat(cs.win.Speed()),
							BytesDown: st.bytesDown,
							AgeSec:    time.Since(st.ageStart).Seconds(),
							IdleSec:   time.Since(st.lastByte).Seconds(),
							Retries:   st.retries, LastErr: st.lastErr,
						}
					}
					mu.Unlock()
					ScoreAll(snap)
					cfg.connHub.Store(snap)
				case <-stop:
					return
				}
			}
		}()
	}

	// monitor: per-tick window rotation, speed-diff split gating ① and
	// bad-source eviction ②.
	go func() {
		t := time.NewTicker(monitorTick)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				mu.Lock()
				now := time.Now()
				var sum float64
				var nActive int
				for _, cs := range conns {
					v := cs.win.Rotate(now)
					if cs.segIdx >= 0 && !cs.banned {
						segs[cs.segIdx].Speed = v // ④ per-seg speed into snapshot
						if v > 0 {
							sum += v
							nActive++
						}
					}
				}
				mean := 0.0
				if nActive > 0 {
					mean = sum / float64(nActive)
				}
				// P1-CLIMB：喂爬山器（总速度 = 在飞连接窗口速度之和）。
				// 30s 节流、+25% 步进、总量降 15% 回退并记拐点、停滞 20s 减半。
				var totalBps int64
				var inFlight int
				for ci := 0; ci < live; ci++ {
					cs := conns[ci]
					if cs.banned || cs.segIdx < 0 {
						continue
					}
					inFlight++
					if v := cs.win.Speed(); v > 0 {
						totalBps += int64(v)
					}
				}
				if t := climb.Evaluate(now.UnixMilli(), totalBps, cfgCeiling, inFlight); t > 0 {
					targetConns = t // 回退即刻生效；向上扩容受下方 idle≥2 门控
				}
				// P1-STEAL：worker 池向目标并发扩容。空闲未领段 ≥2 才扩——
				// 片不够分时多开连接没有意义（与爬山器 inFlight 判据同源）。
				if live < targetConns {
					idle := 0
					for i := range segs {
						s := &segs[i]
						if s.Conn == -1 && s.Done < s.End-s.Start+1 {
							idle++
						}
					}
					if idle >= 2 {
						ci := live
						live++
						d := time.Duration(ci%8) * 25 * time.Millisecond // 错峰建连削 TLS 握手山峰
						wg.Add(1)
						go func(ci int, d time.Duration) {
							time.Sleep(d)
							worker(ci)
						}(ci, d)
					}
				}
				if speedGateEnabled {
					// P1-MEDIAN-20261203 防风暴三件：
					// ① 判慢 = 均值相对 + 死亡底线（isSlowWindow）；
					// ② 整体限速粘滞：慢数×2 ≥ 样本数 → 抑制逐出（收尾期豁免）；
					// ③ 逐出节流：滚动 10s 窗口最多 4 次执行。
					slowCount := 0
					var nSamples int
					var fastest float64
					for ci := 0; ci < live; ci++ {
						cs := conns[ci]
						if cs.banned || cs.segIdx < 0 {
							continue
						}
						v := cs.win.Speed()
						if isSlowWindow(v, mean) {
							slowCount++
						}
						if v > fastest {
							fastest = v
						}
						nSamples++
					}
					endgame := inFlight > 0 && inFlight <= OverallSlowEndgameConns
					suppress := overallSuppressed(slowCount, nSamples, fastest) && !endgame
					// ② eviction: 3 consecutive low windows ⇒ hand the
					// remaining range to the pool and retire this connection.
					for ci, cs := range conns {
						if cs.banned || cs.segIdx < 0 {
							continue
						}
						v := cs.win.Speed()
						low := isSlowWindow(v, mean)
						if !low {
							cs.streak = 0
							continue
						}
						cs.streak++
						if cs.streak < evictStreakLimit {
							continue
						}
						// 粘滞期暂缓处决 / 节流窗口满：streak 回退一档，
						// 下个 tick 重试（判慢状态不丢，也不产生执行风暴）
						if suppress || !evictG.allow(now) {
							cs.streak = evictStreakLimit - 1
							continue
						}
						// keep at least one healthy connection alive
						others := 0
						for cj, o := range conns {
							if cj != ci && !o.banned && o.segIdx >= 0 {
								others++
							}
						}
						if others == 0 {
							continue
						}
						idx := cs.segIdx
						s := segs[idx]
						remStart := s.Start + s.Done
						if remStart <= s.End {
							segs[idx].Conn = -2
							segs[idx].End = remStart - 1
							segs = append(segs, Segment{
								ID:    int64(len(segs)),
								Start: remStart,
								End:   s.End,
								Conn:  -1,
							})
						} else {
							segs[idx].Conn = -2
						}
						cs.banned = true
						cs.streak = 0
						cstats[ci].state = StateBanned // CONNS-20261202：劣源淘汰上面板
						if v < DeathFloorBps {
							cstats[ci].lastErr = "速度低于死亡底线被淘汰（坏节点）"
						} else {
							cstats[ci].lastErr = "速度持续低于均值被淘汰（劣源）"
						}
						cond.Broadcast() // re-dispatch evicted range immediately
					}
					// ① speed-diff gated bisection (slowest * 2 < fastest).
					if SplitSlowest(&segs) {
						cond.Broadcast()
					}
				} else {
					SplitSlowest(&segs)
					cond.Broadcast()
				}
				mu.Unlock()
			case <-stop:
				return
			}
		}
	}()

	wg.Wait()
	close(sink)  // P1-WMERGE：通知 writer 排空收尾（队列余包照常落盘记账）
	<-writerDone // 硬同步点：终检前所有写盘与 Done 记账必须结清
	close(stop)
	<-tickDone
	// CONNS-20261202：任务收尾定格一次终态连接快照（面板可见收尾状态）。
	if cfg.connHub != nil {
		mu.Lock()
		final := make([]ConnInfo, live) // 🚨 SMOKEFIX：只报已孵化槽位
		for ci := 0; ci < live; ci++ {
			st := cstats[ci]
			state := StateDone
			if st.bytesDown == 0 && st.addr == "" {
				state = StateIdle
			}
			final[ci] = ConnInfo{
				Kind: "http", Index: ci, State: state,
				Addr: st.addr, Host: st.host, SourceURL: st.sourceURL,
				SegID: st.segID, BytesDown: st.bytesDown,
				AgeSec: time.Since(st.ageStart).Seconds(), IdleSec: time.Since(st.lastByte).Seconds(),
				Retries: st.retries, LastErr: st.lastErr,
			}
			final[ci].DownBPS = SanitizeFloat(final[ci].DownBPS)
		}
		mu.Unlock()
		ScoreAll(final)
		cfg.connHub.Store(final)
	}
	mu.Lock()
	defer mu.Unlock()
	// P0-CLASSIFY-20261203：终局错误优先返回（附真实写盘原因），
	// 不落"segment incomplete"这种掩盖根因的笼统报错。
	if fatalErr != nil {
		return fatalErr
	}
	for _, s := range segs {
		if s.Done < s.End-s.Start+1 {
			return fmt.Errorf("segment %d incomplete: %d/%d", s.ID, s.Done, s.End-s.Start+1)
		}
	}
	return nil
}
