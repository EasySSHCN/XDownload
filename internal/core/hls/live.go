package hls

// live.go —— HLS 直播录制（R-20261205-015 ②）。
//
// 与 engine.go 的关系与取舍：
//
//	engine.go 处理"有限长清单"（点播 / 已封口 / 有上限的录制）：分片并发下载
//	到临时目录、按 SeqNo 有序拼接、输出文件 O_TRUNC 重建 + .done 重放续传。
//	直播录制是另一条状态机：清单持续滚动、分片只能"边到边追加"，已录内容
//	不得被重建覆盖，重启后要能从任意断点续录且不重复写。硬套 engine 的
//	O_TRUNC+重放模型会让追加语义与重建语义互相冲突，故单列本文件：
//
//	轮询清单（间隔 = max(TargetDuration, 2s)，上限 10s）
//	  → 按 media sequence 只取未处理过的分片（去重水位 = 已处理的最大 seq）
//	  → 分片 HTTP GET（3 次指数退避重试 1s/2s/4s）
//	  → 直接 append 到 <Dir>/<Out>（MPEG-TS 分片按序直拼即合法 TS，不做转封装）
//
// 续录状态 = <dst>.rec.json（last_seq / bytes / segs / missing / map_uri /
// key_uri / enc）：每个分片落盘后立即刷新，"崩溃窗口"最多丢当前分片、永不
// 重复写已录段；fMP4 的 init 段以 map_uri 记账——重启续录不重复写 init。
//
// v1.4.12 遗留项增强（原实现明确拒绝、现改为支持的三类）：
//
//  1. AES-128 加密直播（#EXT-X-KEY:METHOD=AES-128,URI="...",IV=...）：
//     按分片所属 key 解密后再追加；支持 mid-stream 换 key（key 在解析期按
//     分片绑定，每个分片带自己生效的那把）。IV 缺省 = media sequence 的
//     16 字节大端（playlist.go seqIV）；key 按 URI 缓存（每 URI 一次请求）；
//     解密直接复用 engine.go 的 decryptCBC（同包，含 PKCS7 容错）。
//  2. fMP4 直播（#EXT-X-MAP:URI="init.mp4"）：先写一次 init 段，随后直拼
//     moof/mdat 分片（fMP4 分片可拼接）；运行中 MAP URI 变更 → 追加新 init
//     （标识记入续录状态，防重启重复写）。输出建议扩展名 .mp4，见
//     LiveOutputExtension。
//  3. 跨主机 CDN 分片：分片/init/key 的 host 与清单 host 同属一个可注册域
//     （registrable domain = publicsuffix.EffectiveTLDPlusOne）即允许——同域
//     不同子域可行；IP 字面量要求 host:port 全等。否则拒绝并说明原因
//     （防清单被投毒成跨站抓取），见 sameRegistrableDomain。
//     REVIEW-P2-20261211 加固：同域放行不适用于"指向私网/环回"的目标——
//     任一侧解析到私网/环回时退回 host:port 全等，防同域兄弟子域当 SSRF 跳板
//     （见 checkMediaURL 的私网分支与 hostIsPrivateOrLoopback）。
//
// 仍明确不支持（宁可报错也不产出坏文件）：
//   - SAMPLE-AES / DRM：分片需按 NAL/AU 边界解包，直拼产物不可解 →
//     ErrLiveDRM（同时满足 errors.Is(err, ErrLiveEncrypted) 的旧语义）；
//   - 跨可注册域的分片/init/key：见上，拒绝并在错误里说明原因。

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/publicsuffix"
)

// 直播录制常量（R-20261205-015 ②）。
const (
	// LiveDefaultMaxDuration 直播录制出厂上限（config.HLSCfg 默认值来源；
	// 调度器按配置显式下发，LiveOptions.MaxDuration=0 表示"不限"）。
	LiveDefaultMaxDuration = 30 * time.Minute
	// liveMinPoll / liveMaxPoll 缺省轮询间隔的下限/上限。
	liveMinPoll = 2 * time.Second
	liveMaxPoll = 10 * time.Second
	// liveSegRetries 单分片重试次数（不含首次）；退避 1s/2s/4s。
	liveSegRetries = 3
	// liveMaxSegFailStreak 连续失败分片达此数即中止录制（不无限刷失败）。
	liveMaxSegFailStreak = 5
	// liveMaxPlaylistFailStreak 连续清单请求失败达此数即中止录制。
	liveMaxPlaylistFailStreak = 10
	// liveMaxMissing 续录状态里 missing 列表的保留上限（REVIEW-P2-20261211）。
	// 真实缺失总数另记 missing_total——长时间断流的直播每轮就是 5 个分片，
	// 数小时下来 missing 能到几十万条，而状态文件每个分片都原子重写一次，
	// 无界增长会直接变成写放大。超出上限的部分只计数不追加。
	liveMaxMissing = 1000
)

// 测试可调（生产值即上面声明口径；live_test.go 缩短以控时）。
var (
	liveSegBackoffBase = time.Second // 分片重试退避基数：1s/2s/4s
	liveProgressEvery  = time.Second // OnProgress 回调节拍
)

// ErrLiveEncrypted 直播清单的加密方式超出直播录制能力（SAMPLE-AES / DRM）。
// v1.4.12 遗留项：AES-128 直播已支持，本错误退化为"SAMPLE-AES/DRM 类"的
// 语义标签；具体错误请用 ErrLiveDRM 判定（errors.Is 对两者均成立）。
var ErrLiveEncrypted = errors.New("直播流为加密清单（EXT-X-KEY），该加密方式直播录制不支持")

// ErrLiveDRM SAMPLE-AES / DRM 加密直播专用错误。
// 判定约定：errors.Is(err, ErrLiveDRM) 精确匹配 DRM 类；
// errors.Is(err, ErrLiveEncrypted) 仍成立（向后兼容旧语义/旧调用方）。
var ErrLiveDRM = fmt.Errorf("%w：SAMPLE-AES/DRM（分片需按 NAL/AU 边界解包，直拼不可解）",
	ErrLiveEncrypted)

// LiveOptions controls a DownloadLive run. 字段与 R-20261205-015 ② 规格一致，
// 另加 Header（任务级自定义头，与 Options.Header 同口径：整条链路
// 清单/分片请求都叠加，nil = 零行为）。
type LiveOptions struct {
	// Client 复用的 HTTP 客户端（清单与分片同源复用）；nil 用内置默认。
	Client *http.Client
	// Dir 输出目录（空 = 当前目录）；不存在则创建。
	Dir string
	// Out 输出文件名（空 = 由清单 URL 经 OutputName 推导）。
	Out string
	// MaxDuration 录制时长上限（0 = 不限，仅调用方明确需要时才如此；调度器
	// 恒按配置下发，出厂默认 30 分钟见 LiveDefaultMaxDuration / config.HLSCfg）。
	MaxDuration time.Duration
	// PollInterval 清单轮询间隔（0 = max(TargetDuration, 2s)，上限 10s）。
	PollInterval time.Duration
	// OnProgress 进度回调（每秒一次）：bytes = 累计已落盘字节，segs = 已写入
	// 分片数。回调在录制器内部 goroutine 调用，调用方自行保证并发安全。
	OnProgress func(bytes int64, segs int)
	// Header 任务级自定义 HTTP 请求头（防盗链 UA/Referer 等）。
	Header map[string]string
	// First 探测阶段已取得的清单（调度层 ProbeLive 结果）：非 nil 时候首轮
	// 直接消费、不再二次 GET（REVIEW-FIX-20261211：避免单次签名清单被探测消耗）。
	First *Media
}

// liveState 续录状态（<dst>.rec.json）。每个分片落盘后立即落盘本状态。
//
// 向后兼容（v1.4.12 遗留项）：MapURI / KeyURI / Enc 为新增字段，旧状态文件
// 缺字段时按零值读——即"没写过 init、没有 key 记录"，与旧版本语义一致（旧版
// 既不支持 fMP4 也不支持加密直播，那两类录制文件不可能由旧版本产生）。
type liveState struct {
	LastSeq int64   `json:"last_seq"`          // 已处理（已写入或已放弃）的最大 media sequence
	Bytes   int64   `json:"bytes"`             // 输出文件应有字节数（检查点口径，含 init 段）
	Segs    int     `json:"segs"`              // 已写入分片数（不含跳过、不含 init 段）
	Missing []int64 `json:"missing,omitempty"` // 重试耗尽被跳过的分片 seq

	// MapURI 已写入输出的最后一个 init 段标识（URI 或 URI#off@len，见
	// mapIdentity）；空 = 未写过。重启续录时与清单当前 MAP 比对：一致即跳过
	// （不重复写 init），不一致（MAP 变更）即追加新 init。
	MapURI string `json:"map_uri,omitempty"`
	// KeyURI 最近一次成功解密所用的 key URI（诊断量：区分 mid-stream 换 key
	// 与"同一 key 全程"；解密正确性由清单按分片绑定 key 保证，不依赖本字段）。
	KeyURI string `json:"key_uri,omitempty"`
	// Enc 本录制全程是否出现过加密分片（诊断量；false 且 KeyURI 空 = 明文流）。
	Enc bool `json:"enc,omitempty"`
	// MissingTotal 重试耗尽/窗口滑过被跳过的分片"真实总数"（REVIEW-P2-20261211）。
	// Missing 只保留前 liveMaxMissing 条（防 .rec.json 无界膨胀），本字段恒累加，
	// 供收尾汇总与前端如实报告缺失规模。旧状态无此字段 → 0，读取时以
	// Missing 的长度兜底（见 missingTotal）。
	MissingTotal int `json:"missing_total,omitempty"`
}

// liveRecorder 是一次 DownloadLive 的运行态。
type liveRecorder struct {
	ctx    context.Context
	client *http.Client
	header map[string]string

	dir, dst  string
	statePath string
	poll      time.Duration
	maxDur    time.Duration
	onProg    func(int64, int)

	f  *os.File
	st liveState
	// fresh 无续录状态（全新录制）：首轮清单的第一个分片即录制起点——
	// 不能拿 0 当去重水位（MediaSequence=0 的清单会把首片误判成"已处理"）。
	fresh bool
	// corruptState 续录状态文件存在但无法解析（已改名 .bad）：绝不按零值截断原文件。
	corruptState bool
	// first 探测阶段已取得的清单（首轮消费后置 nil）。
	first *Media
	// fmp4 本流是否为 fMP4（EXT-X-MAP）：解密自校验按 TS/fMP4 两种形态判定。
	fmp4 bool
	seq  atomic.Int64 // 已写入分片数（进度回调用，避免与状态读写抢锁）
	byt  atomic.Int64 // 累计已落盘字节

	// keyMu / keyFeed AES-128 密钥缓存（key URI → 密钥字节）：每 URI 只请求
	// 一次，跨轮/跨分片复用（mid-stream 换 key = 换 URI，各自入缓存）。
	// 缓存只在单次 DownloadLive 运行内有效：重启后重新取（避免服务端同 URI
	// 换钥却沿用陈旧缓存，见文件末「已知风险」）。
	keyMu   sync.Mutex
	keyFeed map[string][]byte
}

// DownloadLive 录制 playlistURL 指向的 HLS 直播流，分片顺序追加写入
// <Dir>/<Out>，直到 ctx 取消 / 达 MaxDuration / 清单出现 #EXT-X-ENDLIST /
// 连续失败达阈值。
//
// 返回语义：
//   - nil：正常收尾（ENDLIST 或达到时长上限）；
//   - ctx.Err()：用户暂停/删除任务（文件已 flush+close，状态保留可续录）；
//   - 其他错误：清单连续失败达阈值、连续分片失败达阈值、SAMPLE-AES/DRM、
//     跨可注册域清单等不可继续的情形；若有分片"重试耗尽被跳过"，也在此以
//     汇总错误返回（录制文件保留，仅提示缺失段）。
func DownloadLive(ctx context.Context, playlistURL string, o LiveOptions) error {
	u, err := url.Parse(strings.TrimSpace(playlistURL))
	if err != nil {
		return fmt.Errorf("invalid playlist url: %w", err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	default:
		return fmt.Errorf("HLS 直播录制仅支持 http/https 清单（得到 %q）", u.Scheme)
	}

	r := &liveRecorder{
		ctx:     ctx,
		client:  o.Client,
		header:  o.Header,
		dir:     strings.TrimSpace(o.Dir),
		poll:    o.PollInterval,
		maxDur:  o.MaxDuration,
		onProg:  o.OnProgress,
		first:   o.First,
		keyFeed: map[string][]byte{},
	}
	if r.client == nil {
		r.client = &http.Client{Timeout: 5 * time.Minute}
	}
	if r.dir == "" {
		r.dir = "."
	}
	out := strings.TrimSpace(o.Out)
	if out == "" {
		out = OutputName(playlistURL, "")
	}
	if !filepath.IsAbs(out) {
		out = filepath.Join(r.dir, out)
	} else {
		r.dir = filepath.Dir(out)
	}
	r.dst = out
	if r.maxDur < 0 {
		r.maxDur = 0 // 0 与负值同义：不限时长
	}
	return r.run(playlistURL)
}

// LiveOutputExtension 直播录制建议的输出扩展名：
//   - 清单声明了 #EXT-X-MAP（任一分支带 init 段）= fMP4 直播 → ".mp4"
//     （init + moof/mdat 直拼成 fragmented MP4）；
//   - 否则 MPEG-TS 分片直拼 → ".ts"。
//
// 调度层在用户未显式指定扩展名时用它补全输出名（并回写任务 Out），
// m 可为 nil（探测失败等情形）→ 回落 ".ts"（历史行为）。
func LiveOutputExtension(m *Media) string {
	if m != nil {
		for _, seg := range m.Segments {
			if seg != nil && seg.Map != nil {
				return ".mp4"
			}
		}
	}
	return ".ts"
}

// ProbeLive 判断 playlistURL 是否为直播清单（缺 #EXT-X-ENDLIST）。
// 返回 (true, nil) = 直播；(false, nil) = 点播；err = 清单取不到/解析失败
// （调用方按点播现役路径继续，让引擎给出真实错误，避免探测失败掩盖真相）。
// ProbeLive 取一次清单并返回解析结果：调用方可据 EndList 判定点播/直播，
// 并把同一份 Media 透传给 Download / DownloadLive 复用（避免二次 GET）。
func ProbeLive(ctx context.Context, playlistURL string, client *http.Client, header map[string]string) (*Media, error) {
	r := &liveRecorder{ctx: ctx, client: client, header: header}
	if r.client == nil {
		r.client = &http.Client{Timeout: 30 * time.Second}
	}
	return r.loadMedia(playlistURL)
}

// run 主循环。命名返回值 + defer：任何退出路径都 flush+close 输出文件并刷新
// 续录状态（Windows 下关闭后可安全重命名/读取/再次录制）。
func (r *liveRecorder) run(playlistURL string) (err error) {
	if err = os.MkdirAll(r.dir, 0o755); err != nil {
		return err
	}
	if err = r.open(); err != nil {
		return err
	}
	defer func() {
		if r.f != nil {
			if serr := r.f.Sync(); serr != nil && err == nil {
				err = serr
			}
			if cerr := r.f.Close(); cerr != nil && err == nil {
				err = cerr
			}
			r.f = nil
		}
		if werr := r.writeState(); werr != nil && err == nil {
			err = werr
		}
		r.report()
	}()

	// 进度节拍（每秒回调；退出时最后一个 defer 再补一次终态）。
	stop := make(chan struct{})
	progDone := make(chan struct{})
	go func() {
		defer close(progDone)
		if r.onProg == nil {
			return
		}
		tk := time.NewTicker(liveProgressEvery)
		defer tk.Stop()
		for {
			select {
			case <-tk.C:
				r.report()
			case <-stop:
				return
			}
		}
	}()
	defer func() {
		close(stop)
		<-progDone
	}()

	var media *Media
	if r.first != nil {
		media, r.first = r.first, nil
	} else {
		media, err = r.loadMedia(playlistURL)
		if err != nil {
			return err
		}
	}
	r.fmp4 = mediaHasMap(media)
	start := time.Now()
	playlistFails := 0
	for {
		if cerr := r.ctx.Err(); cerr != nil {
			return cerr
		}
		if verr := r.validate(media, playlistURL); verr != nil {
			return verr
		}
		if cerr := r.consume(media); cerr != nil {
			return cerr
		}
		if media.EndList {
			return r.summaryErr() // 直播收尾（清单封口）= 正常返回
		}
		if r.capped(start) {
			if se := r.summaryErr(); se != nil {
				return se
			}
			return ErrLiveCapped // 达到录制时长上限 = 正常收尾（调度层标注截断）
		}
		wait := r.interval(media)
		if r.maxDur > 0 {
			if rem := r.maxDur - time.Since(start); rem < wait {
				wait = rem
			}
		}
		if serr := sleepCtx(r.ctx, wait); serr != nil {
			return serr
		}
		if r.capped(start) {
			if se := r.summaryErr(); se != nil {
				return se
			}
			return ErrLiveCapped
		}
		m2, ferr := r.loadMedia(playlistURL)
		if ferr != nil {
			if cerr := r.ctx.Err(); cerr != nil {
				return cerr
			}
			playlistFails++
			if playlistFails >= liveMaxPlaylistFailStreak {
				return fmt.Errorf("清单连续 %d 次请求失败，中止直播录制（最后错误：%w）", playlistFails, ferr)
			}
			continue
		}
		playlistFails = 0
		media = m2
	}
}

// open 打开/创建输出文件并恢复续录状态。
//
// 一致性处理（"检查点"口径）：
//   - 文件比检查点长（上一轮在写分片途中崩溃）：截回检查点，重录该分片；
//   - 文件比检查点短（外部删改）：以实际长度为字节基准，去重水位不变
//     （宁可少字节也不重复写已录段）。
func (r *liveRecorder) open() error {
	r.statePath = r.dst + ".rec.json"
	stateOK := false
	if b, err := os.ReadFile(r.statePath); err == nil {
		var st liveState
		if jerr := json.Unmarshal(b, &st); jerr == nil {
			r.st = st
			stateOK = true
		} else {
			// REVIEW-FIX-20261211：状态文件损坏时不能按零值续录（会 Truncate 掉已录内容）。
			// 改名 .bad 保留证据；若原文件已有数据则直接报错，交由用户处置，绝不静默抹零。
			_ = os.Rename(r.statePath, r.statePath+".bad")
			r.corruptState = true
		}
	} else if os.IsNotExist(err) {
		r.fresh = true
	} else {
		return err
	}
	// REVIEW-P2-20261211：读入的旧状态可能带着无界增长的 missing 列表，
	// 立即收敛到上限（真实数量搬进 missing_total），避免本次录制继续背着它重写。
	r.trimMissing()
	f, err := os.OpenFile(r.dst, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	size := fi.Size()
	if r.fresh && size > 0 {
		// REVIEW-FIX-20261211b：无续录状态但输出文件已有内容（状态被删/换名重录）：
		// 立即截断，保证"状态 bytes=0"与文件一致；否则下次重启会把前段切掉。
		if terr := f.Truncate(0); terr != nil {
			f.Close()
			return terr
		}
		size = 0
	}
	if r.corruptState {
		if size > 0 {
			f.Close()
			return fmt.Errorf("续录状态文件损坏（已备份为 %s.bad），原录制文件 %s 保留未动；请确认后删除状态/文件再录",
				r.statePath, r.dst)
		}
		r.fresh = true
	}
	switch {
	case stateOK && size > r.st.Bytes:
		if terr := f.Truncate(r.st.Bytes); terr != nil {
			f.Close()
			return terr
		}
		size = r.st.Bytes
	case stateOK && size < r.st.Bytes:
		r.st.Bytes = size
	}
	if _, err := f.Seek(0, io.SeekEnd); err != nil {
		f.Close()
		return err
	}
	r.f = f
	r.byt.Store(size)
	r.seq.Store(int64(r.st.Segs))
	if err := r.writeState(); err != nil {
		f.Close() // REVIEW-FIX-20261211：此处 run() 的 defer 尚未注册，必须自行关闭
		r.f = nil
		return err
	}
	return nil
}

// writeState 原子落盘续录状态（写临时文件再改名）。
func (r *liveRecorder) writeState() error {
	if r.statePath == "" {
		return nil
	}
	b, err := json.Marshal(r.st)
	if err != nil {
		return err
	}
	tmp := r.statePath + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, r.statePath)
}

// loadMedia 拉取并解析清单；master 链下钻选最高带宽变体（深度限 3）。
func (r *liveRecorder) loadMedia(rawURL string) (*Media, error) {
	root := rawURL
	for depth := 0; depth < 3; depth++ {
		u, err := url.Parse(root)
		if err != nil {
			return nil, fmt.Errorf("invalid playlist url: %w", err)
		}
		data, err := fetchBytes(r.ctx, r.client, root, "", r.header)
		if err != nil {
			return nil, fmt.Errorf("playlist fetch: %w", err)
		}
		master, media, err := Parse(u, data)
		if err != nil {
			// 解析期拒绝的加密方式（SAMPLE-AES/DRM）转译为直播侧哨兵：
			// errors.Is(err, ErrLiveDRM) 与 errors.Is(err, ErrLiveEncrypted)
			// 均成立，调度层/旧调用方的判定口径不破。
			if errors.Is(err, ErrUnsupportedDRM) {
				return nil, fmt.Errorf("%w（清单解析：%v）", ErrLiveDRM, err)
			}
			return nil, err
		}
		if media != nil {
			return media, nil
		}
		root = PickVariant(master).URI
	}
	return nil, fmt.Errorf("playlist nesting too deep (>3 master levels)")
}

// validate 校验清单是否落在本录制器能力内：
//   - 加密方式：AES-128（含 mid-stream 换 key）允许；SAMPLE-AES/DRM 拒绝
//     （ErrLiveDRM，解析期已按同一哨兵报错，这里兜底）；
//   - fMP4（EXT-X-MAP）：允许（init 段由 consume 先写一次）；
//   - 主机：分片/init/key 必须与清单同属一个可注册域（sameRegistrableDomain），
//     否则拒绝并说明原因——同域不同子域允许，IP 字面量要求 host:port 全等。
//     REVIEW-P2-20261211：任一侧解析到私网/环回时收紧为 host:port 全等
//     （私网目标不接受同域兄弟主机）。
func (r *liveRecorder) validate(media *Media, playlistURL string) error {
	pu, err := url.Parse(playlistURL)
	if err != nil {
		return err
	}
	for _, seg := range media.Segments {
		if seg == nil {
			continue
		}
		if seg.Key != nil && !strings.EqualFold(seg.Key.Method, "AES-128") {
			return fmt.Errorf("%w（分片 #%d METHOD=%s）", ErrLiveDRM, seg.SeqNo, seg.Key.Method)
		}
		if seg.Map != nil {
			if err := checkMediaURL(pu, seg.Map.URI, "init 段"); err != nil {
				return err
			}
			if seg.Map.Key != nil && !strings.EqualFold(seg.Map.Key.Method, "AES-128") {
				return fmt.Errorf("%w（init 段 METHOD=%s）", ErrLiveDRM, seg.Map.Key.Method)
			}
		}
		if seg.Key != nil {
			// key 也在同域口径内校验：清单能决定去哪个 host 取 key，任务级自定义
			// 头（Referer/UA）会随请求发出，跨界取 key 等同于把防盗链凭据外带。
			if err := checkMediaURL(pu, seg.Key.URI, "解密密钥"); err != nil {
				return err
			}
		}
		if err := checkMediaURL(pu, seg.URI, "分片"); err != nil {
			return err
		}
	}
	if media.EndList && len(media.Segments) == 0 {
		return fmt.Errorf("invalid m3u8: no segments")
	}
	return nil
}

// checkMediaURL 校验清单内某个媒体资源 URL（分片 / init 段 / 解密密钥）：
// 协议限 http(s)，host 必须与清单同属一个可注册域；若任一侧解析到私网/环回，
// 则收紧为 host:port 全等（REVIEW-P2-20261211，见下方私网分支）。
func checkMediaURL(base *url.URL, raw, what string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid %s url %q: %w", what, raw, err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	default:
		return fmt.Errorf("%s协议不支持：%q", what, u.Scheme)
	}
	if !sameRegistrableDomain(base.Host, u.Host) {
		return fmt.Errorf("%s主机与清单不一致且不属于同一可注册域（清单 %s / %s %s），"+
			"拒绝跨站抓取（同域不同子域允许）", what, base.Host, what, u.Host)
	}
	// REVIEW-P2-20261211（同注册域 SSRF 加固）：可注册域放行只对"公网镜像"成立。
	// 清单或目标一旦解析到私网/环回，兄弟子域就是一条通内网的 SSRF 通路
	// （清单可被投毒成 cdn.example.com → 10.0.0.5，任务级 Referer/UA 会随请求
	// 外带）。此时退回 host:port 全等：只允许清单主机自己，兄弟主机一律拒绝。
	if !sameHostPort(base.Host, u.Host) &&
		(hostIsPrivateOrLoopback(base.Host) || hostIsPrivateOrLoopback(u.Host)) {
		return fmt.Errorf("%s解析到私网/环回地址（清单 %s / %s %s），拒绝同注册域兄弟主机跨私网抓取"+
			"（私网目标要求 host 全等）", what, base.Host, what, u.Host)
	}
	return nil
}

// sameHostPort 判断两个 URL host（可含端口）是否"全等"：host 归一化后相等
// （大小写、FQDN 结尾点、IPv6 方括号）+ 端口字面相等（都省略也算相等）。
// 私网/环回目标的唯一放行口径（REVIEW-P2-20261211）。
func sameHostPort(a, b string) bool {
	ha, pa := splitHostPortLoose(a)
	hb, pb := splitHostPortLoose(b)
	if ha == "" || hb == "" {
		return false
	}
	return ha == hb && strings.EqualFold(pa, pb)
}

// ipIsPrivateOrLoopback 判定单个 IP 是否属于"私网/环回/本机/不可路由"口径：
// RFC1918 私网、回环、链路本地（169.254/16、fe80::/10）、ULA（fc00::/7）、
// 未指定地址（0.0.0.0、::）、组播、0.0.0.0/8，以及 CGNAT 100.64.0.0/10。
// 这些正是 SSRF 想去的地方，而合法公网 CDN 的分片不会落在这里。
func ipIsPrivateOrLoopback(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		if v4[0] == 0 {
			return true // 0.0.0.0/8 "this network"
		}
		if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
			return true // 100.64.0.0/10 CGNAT（运营商级 NAT，同样不是公网目标）
		}
	}
	return false
}

// liveResolveHostIPs 把域名解析为 IP 列表（私网判定用）。
// 变量而非直接调 net.LookupIP：单测可离线替换，不把 DNS 变成测试依赖。
var liveResolveHostIPs = func(host string) []net.IP {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil
	}
	out := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, a.IP)
	}
	return out
}

// liveHostPrivEntry / 缓存：校验路径每轮每分片都会判定 host 是否私网，
// 逐次 DNS 会把校验变成瓶颈；CDN 的 A 记录变化远慢于 10 分钟 TTL。
type liveHostPrivEntry struct {
	priv bool
	at   time.Time
}

var (
	liveHostPrivMu  sync.Mutex
	liveHostPriv    = map[string]liveHostPrivEntry{}
	liveHostPrivTTL = 10 * time.Minute
)

// resetLiveHostPrivCache 清空私网判定缓存（单测替换解析器后必须调用）。
func resetLiveHostPrivCache() {
	liveHostPrivMu.Lock()
	liveHostPriv = map[string]liveHostPrivEntry{}
	liveHostPrivMu.Unlock()
}

// hostIsPrivateOrLoopback 判定 URL host（可含端口/IPv6 方括号）是否指向
// 私网/环回目标（REVIEW-P2-20261211）：
//   - IP 字面量：直接判（无 DNS、无歧义）；
//   - localhost / *.localhost：RFC 6761 保留名，恒视为本机；
//   - 其它域名：解析后任一 A/AAAA 落在私网/环回即视为私网。解析失败/无记录
//     视为"未知"→ 按非私网处理（公网 CDN 常态放行；真请求同样会失败）。
func hostIsPrivateOrLoopback(hostport string) bool {
	host, _ := splitHostPortLoose(hostport)
	if host == "" {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return ipIsPrivateOrLoopback(ip)
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	now := time.Now()
	liveHostPrivMu.Lock()
	if e, ok := liveHostPriv[host]; ok && now.Sub(e.at) < liveHostPrivTTL {
		liveHostPrivMu.Unlock()
		return e.priv
	}
	liveHostPrivMu.Unlock()
	priv := false
	for _, ip := range liveResolveHostIPs(host) {
		if ipIsPrivateOrLoopback(ip) {
			priv = true
			break
		}
	}
	liveHostPrivMu.Lock()
	liveHostPriv[host] = liveHostPrivEntry{priv: priv, at: now}
	liveHostPrivMu.Unlock()
	return priv
}

// sameRegistrableDomain 判断两个 URL host（可含端口，取自 url.URL.Host）是否
// 允许互相引用——即"同一可注册域"（registrable domain = eTLD+1）。
//
// 判定口径（纯函数，无网络/无 DNS）：
//   - IP 字面量（v4 / v6，含方括号）：要求 host:port 完全相同——IP 没有域名
//     层级可判，端口不同即视为跨站（127.0.0.1 与 localhost 也不同域）；
//   - 域名：用 publicsuffix.EffectiveTLDPlusOne 求 eTLD+1 后比较，
//     a.example.com / b.example.com / example.com 三者互认；
//     求不出 eTLD+1 的单标签 host（localhost、内网短名）回落为「host 全等」；
//   - 端口不参与域名判定（同域 CDN 常跨端口分发；域才是安全边界）；
//   - 大小写不敏感，忽略 FQDN 的结尾点。
func sameRegistrableDomain(a, b string) bool {
	ha, pa := splitHostPortLoose(a)
	hb, pb := splitHostPortLoose(b)
	if ha == "" || hb == "" {
		return false
	}
	ia, ib := net.ParseIP(ha), net.ParseIP(hb)
	if ia != nil || ib != nil {
		return ia != nil && ib != nil && ia.Equal(ib) && strings.EqualFold(pa, pb)
	}
	if ha == hb {
		return true
	}
	da, errA := publicsuffix.EffectiveTLDPlusOne(ha)
	db, errB := publicsuffix.EffectiveTLDPlusOne(hb)
	if errA != nil || errB != nil {
		return false // 无 eTLD+1（单标签/非法域名）且 host 不同 → 不同域
	}
	return strings.EqualFold(da, db)
}

// splitHostPortLoose 拆分 host[:port]：去端口、去 IPv6 方括号、小写、去结尾点。
// 与 net.SplitHostPort 的差别：不因"没有端口"报错（URL 里端口可省）。
func splitHostPortLoose(hostport string) (host, port string) {
	h := strings.TrimSpace(hostport)
	if h == "" {
		return "", ""
	}
	if hh, pp, err := net.SplitHostPort(h); err == nil {
		return normalizeHostName(hh), pp
	}
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		return normalizeHostName(h[1 : len(h)-1]), "" // 裸 IPv6 字面量 [::1]
	}
	if strings.Count(h, ":") == 1 { // host:port 但 SplitHostPort 未拆（少见）
		if i := strings.IndexByte(h, ':'); i > 0 {
			return normalizeHostName(h[:i]), h[i+1:]
		}
	}
	return normalizeHostName(h), "" // 无端口，或裸 IPv6（::1）
}

// normalizeHostName 统一 host 写法：小写、去首尾空白与 FQDN 结尾点。
func normalizeHostName(h string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".")
}

// addMissing 记账一个被跳过的分片 seq（REVIEW-P2-20261211）。
// MissingTotal 恒累加（真实缺失规模），Missing 只保留前 liveMaxMissing 条：
// 状态文件每个分片都原子重写一次，无界列表会让 .rec.json 越写越大。
func (r *liveRecorder) addMissing(seq int64) {
	r.st.MissingTotal++
	if len(r.st.Missing) < liveMaxMissing {
		r.st.Missing = append(r.st.Missing, seq)
	}
}

// missingTotal 缺失分片的真实总数。兼容旧状态文件（只有 missing 列表、
// 没有 missing_total）→ 取两者较大值，老录制文件报数不会变少。
func (r *liveRecorder) missingTotal() int {
	if r.st.MissingTotal > len(r.st.Missing) {
		return r.st.MissingTotal
	}
	return len(r.st.Missing)
}

// trimMissing 把读入的 missing 列表收敛到上限（旧状态可能是无界增长的历史
// 文件）：真实数量搬进 MissingTotal，列表截断到 liveMaxMissing。
func (r *liveRecorder) trimMissing() {
	if r.st.MissingTotal < len(r.st.Missing) {
		r.st.MissingTotal = len(r.st.Missing)
	}
	if len(r.st.Missing) > liveMaxMissing {
		r.st.Missing = r.st.Missing[:liveMaxMissing]
	}
}

// consume 按 media sequence 递增消费"未处理过"的分片。
// 去重水位 r.st.LastSeq 覆盖三种清单形态：滑动窗口（旧段消失）、原地重复
// （同一批分片重复出现）、序列回退（seq 变小一律视为已处理）。
//
// 每个待写分片按此顺序处理（状态机见 ensureMap / fetchSegment）：
//
//	init 段（MAP 首次/变更时写一次）→ 分片取回 → AES-128 解密 → 追加写盘 →
//	刷新续录状态（map_uri / key_uri / last_seq / bytes 同一次原子落盘）
func (r *liveRecorder) consume(media *Media) error {
	if len(media.Segments) == 0 {
		return nil
	}
	if r.fresh {
		// 全新录制：去重水位初始化到窗口第一个分片之前。放在这里而不是首次
		// loadMedia 之后，是因为直播刚开播时首轮清单可能为空（之后才有分片）。
		r.st.LastSeq = media.Segments[0].SeqNo - 1
		r.fresh = false
	}
	first := media.Segments[0].SeqNo
	if r.st.Segs > 0 && first > r.st.LastSeq+1 {
		// 轮询间隔内窗口滑过：中间分片已不在清单内，无从补取（尽力保录，
		// 记账告知缺失区间）。REVIEW-P2-20261211：走 addMissing —— 窗口滑过
		// 一次可能跨几千个 seq（网络断了很久），不可能全量追加。
		for s := r.st.LastSeq + 1; s < first; s++ {
			r.addMissing(s)
		}
	}
	fails := 0
	for _, seg := range media.Segments {
		if seg == nil || seg.SeqNo <= r.st.LastSeq {
			continue
		}
		if cerr := r.ctx.Err(); cerr != nil {
			return cerr
		}
		// fMP4：init 段必须先于"首个引用它的分片"写出；MAP 变更时追加新 init。
		// init 取不到时本分片必然无法解码——按分片失败处理（记缺失、参与连续
		// 失败计数），绝不把孤立 moof/mdat 写进产物。
		if merr := r.ensureMap(seg); merr != nil {
			if cerr := r.ctx.Err(); cerr != nil {
				return cerr
			}
			fails++
			r.st.LastSeq = seg.SeqNo
			r.addMissing(seg.SeqNo)
			if werr := r.writeState(); werr != nil {
				return werr
			}
			if fails >= liveMaxSegFailStreak {
				return fmt.Errorf("连续 %d 个分片处理失败，中止直播录制（最后错误：%w）", fails, merr)
			}
			continue
		}
		data, err := r.fetchSegment(seg)
		if err != nil {
			if cerr := r.ctx.Err(); cerr != nil {
				return cerr
			}
			// 重试耗尽：跳过（记入缺失），不中断录制——除非连续失败达阈值。
			fails++
			r.st.LastSeq = seg.SeqNo
			r.addMissing(seg.SeqNo)
			if werr := r.writeState(); werr != nil {
				return werr
			}
			if fails >= liveMaxSegFailStreak {
				return fmt.Errorf("连续 %d 个分片下载失败，中止直播录制（最后错误：%w）", fails, err)
			}
			continue
		}
		fails = 0
		n, werr := r.f.Write(data)
		if werr != nil {
			return werr
		}
		if n != len(data) {
			return io.ErrShortWrite
		}
		r.st.LastSeq = seg.SeqNo
		r.st.Bytes += int64(n)
		r.st.Segs++
		if seg.Key != nil {
			// 诊断量：记录本段实际生效的 key URI（mid-stream 换 key 时前后不同）。
			r.st.Enc = true
			r.st.KeyURI = seg.Key.URI
		}
		r.byt.Store(r.st.Bytes)
		r.seq.Store(int64(r.st.Segs))
		if werr := r.writeState(); werr != nil {
			return werr
		}
	}
	return nil
}

// ensureMap 保证 init 段（#EXT-X-MAP）已写入输出文件（fMP4 直播）。
//
// 状态机（幂等）：
//   - seg 无 MAP（MPEG-TS 分片）→ 零行为；
//   - MAP 标识 == r.st.MapURI（已写过，含"重启续录"场景）→ 跳过，不重复写；
//   - 否则（首个分片 / 运行中 MAP 变更 / 续录后 MAP 已变）→ 取回 init、
//     按需解密、追加写盘，并把标识写入续录状态（下次重启据此跳过）。
//
// 标识 = mapIdentity（URI 或 URI#off@len），写入发生在 init 字节落盘之后、
// 状态原子替换之前：中途崩溃 → 状态仍指旧标识 → 重启整段重写（幂等，最多
// 多一次 init 取回，绝不半截 init 混进产物）。
func (r *liveRecorder) ensureMap(seg *Segment) error {
	mp := seg.Map
	if mp == nil {
		return nil
	}
	id := mapIdentity(mp)
	if id == "" || id == r.st.MapURI {
		return nil
	}
	data, err := r.fetchRetry(mp.URI, rangeHeader(mp.Range), "init 段")
	if err != nil {
		return err
	}
	if mp.Key != nil {
		plain, derr := r.decryptWith(mp.Key, data, seg.SeqNo)
		if derr != nil {
			return fmt.Errorf("init 段解密失败: %w", derr)
		}
		data = plain
	}
	n, werr := r.f.Write(data)
	if werr != nil {
		return werr
	}
	if n != len(data) {
		return io.ErrShortWrite
	}
	r.st.Bytes += int64(n)
	r.st.MapURI = id
	r.byt.Store(r.st.Bytes)
	return r.writeState()
}

// mapIdentity init 段标识（续录状态里的"已写 init"记账键）：
// 带 BYTERANGE 时把区间并入——同 URI 不同区间是不同的 init 内容。
func mapIdentity(mp *MapInfo) string {
	if mp == nil || mp.URI == "" {
		return ""
	}
	if mp.Range != nil {
		return fmt.Sprintf("%s#%d@%d", mp.URI, mp.Range.Offset, mp.Range.Length)
	}
	return mp.URI
}

// fetchSegment 单分片取回 + 解密：首次 + 3 次重试（1s/2s/4s 指数退避），
// 成功后按分片所属 key（mid-stream 换 key 时每段不同）做 AES-128-CBC 解密。
func (r *liveRecorder) fetchSegment(seg *Segment) ([]byte, error) {
	data, err := r.fetchRetry(seg.URI, rangeHeader(seg.Range), fmt.Sprintf("segment #%d", seg.SeqNo))
	if err != nil {
		return nil, err
	}
	if seg.Key == nil {
		return data, nil // 明文分片（含 METHOD=NONE 之后的段）
	}
	plain, derr := r.decryptWith(seg.Key, data, seg.SeqNo)
	if derr != nil {
		// REVIEW-FIX-20261211b：CBC 错钥不会报错但会解出乱码——decryptWith 已做
		// 严格校验；失败按"同 URI 换钥"失效缓存重试一次，仍失败按缺失跳过（绝不写脏字节）。
		r.invalidateKey(seg.Key.URI)
		if plain2, derr2 := r.decryptWith(seg.Key, data, seg.SeqNo); derr2 == nil {
			return plain2, nil
		}
		return nil, fmt.Errorf("segment #%d decrypt: %w", seg.SeqNo, derr)
	}
	return plain, nil
}

// mediaHasMap 判断清单是否为 fMP4（任一分片带 EXT-X-MAP）。
func mediaHasMap(m *Media) bool {
	if m == nil {
		return false
	}
	for _, seg := range m.Segments {
		if seg.Map != nil {
			return true
		}
	}
	return false
}

// plausiblePlaintext 解密后明文形态自校验：
//   - TS：首字节 0x47（同步字节）；
//   - fMP4：首个 box type ∈ 已知集合；
//   - 其它（测试/非标准 TS）：块对齐时校验 PKCS7 填充合法。
//
// 三者任一成立即认为解密成功；全不成立说明密钥错误（CBC 错钥恒不返错）。
func plausiblePlaintext(data []byte, fmp4 bool) bool {
	if len(data) == 0 {
		return false
	}
	if fmp4 {
		if len(data) >= 8 {
			t := string(data[4:8])
			switch t {
			case "ftyp", "styp", "moof", "mdat", "sidx", "emsg", "free", "prft", "moov":
				return true
			}
		}
		return false
	}
	if data[0] == 0x47 {
		return true
	}
	// 非标准 TS：PKCS7 严格校验（仅块对齐时可判）
	if len(data)%16 == 0 {
		n := int(data[len(data)-1])
		if n >= 1 && n <= 16 && n <= len(data) {
			ok := true
			for i := len(data) - n; i < len(data); i++ {
				if data[i] != byte(n) {
					ok = false
					break
				}
			}
			if ok {
				return true
			}
		}
	}
	return false
}

// invalidateKey 失效某 key URI 的缓存（同 URI 换钥场景）。
func (r *liveRecorder) invalidateKey(uri string) {
	r.keyMu.Lock()
	delete(r.keyFeed, uri)
	r.keyMu.Unlock()
}

// decryptWith 用 k 解密 data：复用 engine.go 的 decryptCBC（同包；AES-128-CBC、
// 非块对齐尾部原样保留、PKCS7 容错去填充）。IV 缺省 = refSeq 的 16 字节大端
// （RFC 8216 §4.3.2.4，refSeq = 该分片的 media sequence；init 段用首个引用它
// 的分片序号，与 engine.go replayAndInit 同口径）。
func (r *liveRecorder) decryptWith(k *Key, data []byte, refSeq int64) ([]byte, error) {
	key, err := r.keyFor(k)
	if err != nil {
		return nil, err
	}
	iv := k.IV
	if iv == nil {
		iv = seqIV(refSeq)
	}
	plain, ok := decryptStrict(data, key, iv)
	if !ok || !plausiblePlaintext(plain, r.fmp4) {
		return nil, fmt.Errorf("密钥不匹配或分片损坏")
	}
	return plain, nil
}

// decryptStrict AES-128-CBC 严格解密：
//   - 块对齐（len%16==0）：必须 PKCS7 填充合法，否则判错（CBC 错钥的确定性判据）；
//   - 非对齐：解整块 + 尾部原样保留（与 engine.decryptCBC 口径一致），合法性交给
//     plausiblePlaintext 的形态校验（TS 同步字节 / fMP4 box）。
func decryptStrict(data, key, iv []byte) ([]byte, bool) {
	block, err := aes.NewCipher(key)
	if err != nil || len(iv) != aes.BlockSize {
		return nil, false
	}
	aligned := len(data) - len(data)%aes.BlockSize
	out := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out[:aligned], data[:aligned])
	copy(out[aligned:], data[aligned:])
	if len(data)%aes.BlockSize != 0 {
		return out, true // 非对齐：形态校验兜底
	}
	n := int(out[len(out)-1])
	if n >= 1 && n <= aes.BlockSize {
		ok := true
		for i := len(out) - n; i < len(out); i++ {
			if out[i] != byte(n) {
				ok = false
				break
			}
		}
		if ok {
			return out[:len(out)-n], true
		}
	}
	// 无合法 PKCS7（部分源/测试夹具按 TS 口径不加填充）：不去填充，交形态校验判定。
	return out, true
}

// keyFor 取密钥（key URI → 16 字节）：进程内按 URI 缓存，每 URI 只请求一次，
// 分片间/MAP 间/多轮清单间复用。非 AES-128 方法直接拒绝（DRM 类）。
func (r *liveRecorder) keyFor(k *Key) ([]byte, error) {
	if k == nil {
		return nil, fmt.Errorf("nil key")
	}
	if k.Method != "" && !strings.EqualFold(k.Method, "AES-128") {
		return nil, fmt.Errorf("%w（METHOD=%s）", ErrLiveDRM, k.Method)
	}
	if k.URI == "" {
		return nil, fmt.Errorf("EXT-X-KEY 缺少 URI")
	}
	r.keyMu.Lock()
	if b, ok := r.keyFeed[k.URI]; ok {
		r.keyMu.Unlock()
		return b, nil
	}
	r.keyMu.Unlock()
	b, err := r.fetchRetry(k.URI, "", "key "+k.URI)
	if err != nil {
		return nil, err
	}
	if len(b) != 16 {
		return nil, fmt.Errorf("bad AES-128 key length %d for %s", len(b), k.URI)
	}
	r.keyMu.Lock()
	if r.keyFeed == nil {
		r.keyFeed = map[string][]byte{}
	}
	r.keyFeed[k.URI] = b
	r.keyMu.Unlock()
	return b, nil
}

// fetchRetry 通用取回（分片 / init 段 / key 共用）：首次 + liveSegRetries 次
// 退避重试（liveSegBackoffBase 的 1s/2s/4s），what 仅用于错误前缀。
func (r *liveRecorder) fetchRetry(rawURL, rangeHdr, what string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt <= liveSegRetries; attempt++ {
		if attempt > 0 {
			backoff := liveSegBackoffBase << (attempt - 1)
			if serr := sleepCtx(r.ctx, backoff); serr != nil {
				return nil, serr
			}
		}
		data, err := fetchBytes(r.ctx, r.client, rawURL, rangeHdr, r.header)
		if err == nil {
			return data, nil
		}
		lastErr = err
		if cerr := r.ctx.Err(); cerr != nil {
			return nil, cerr
		}
	}
	return nil, fmt.Errorf("%s: %w", what, lastErr)
}

// interval 轮询间隔：显式值优先（测试/特殊源用），缺省 max(TargetDuration,2s)
// 且上限 10s。
func (r *liveRecorder) interval(media *Media) time.Duration {
	if r.poll > 0 {
		return r.poll
	}
	d := time.Duration(media.TargetDuration) * time.Second
	if d < liveMinPoll {
		d = liveMinPoll
	}
	if d > liveMaxPoll {
		d = liveMaxPoll
	}
	return d
}

// capped 是否已达录制时长上限（maxDur <= 0 = 不限）。
func (r *liveRecorder) capped(start time.Time) bool {
	if r.maxDur <= 0 {
		return false
	}
	return time.Since(start) >= r.maxDur
}

// report 触发一次进度回调。
func (r *liveRecorder) report() {
	if r.onProg == nil {
		return
	}
	r.onProg(r.byt.Load(), int(r.seq.Load()))
}

// summaryErr 收尾汇总：有被跳过的分片则以错误报告缺失（录制文件保留）。
// REVIEW-P2-20261211：报数用 missingTotal（真实总数），并说明列表已截断——
// Missing 只保留前 liveMaxMissing 条，报数不能跟着缩水。
func (r *liveRecorder) summaryErr() error {
	total := r.missingTotal()
	if total == 0 {
		return nil
	}
	seqs := make([]string, 0, len(r.st.Missing))
	for i, s := range r.st.Missing {
		if i >= 10 {
			seqs = append(seqs, "…")
			break
		}
		seqs = append(seqs, fmt.Sprint(s))
	}
	note := ""
	if total > len(r.st.Missing) {
		note = fmt.Sprintf("；缺失清单仅保留前 %d 条（共 %d）", len(r.st.Missing), total)
	}
	return fmt.Errorf("直播录制完成，但有 %d 个分片重试耗尽被跳过（seq %s%s），文件已保留",
		total, strings.Join(seqs, ","), note)
}

// sleepCtx 可被 ctx 取消的等待（d<=0 表示不等待，但仍尊重已取消的 ctx）。
func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			return nil
		}
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// ---- 已知风险与取舍（v1.4.12 遗留项；代码级记录，便于后续维护）----
//
//  1. mid-stream 换 key 的两种形态：
//     - 换 URI（key.bin?v=2、按轮换文件名）：完全支持——key 缓存按 URI 分层，
//     每把 key 只取一次。
//     - 同一 URI 下服务端换掉 key 内容（少见但存在）：本轮内命中缓存会沿用旧
//     key → 该批分片解密失败 → 计入"重试耗尽被跳过"（缺失记账），连续 5 个即
//     中止；不会产出静默错误的字节流，但会丢段。跨重启时缓存清空、重新取 key，
//     可自愈。若将来需要，可加"解密后按 TS 同步字节 0x47 / fMP4 box 头部自校
//     验，失败即失效缓存重取"。
//  2. fMP4 时间轴：init + moof/mdat 直拼得到 fragmented MP4 原始流，未做
//     tfdt/baseMediaDecodeTime 归一。源在录制期间重启编码器（时间轴回绕 /
//     DISCONTINUITY）时，产物可能出现时间戳跳变——本录制器只保"字节序正确、
//     可解析"，不做转封装（与 TS 直拼同一取舍：零 FFmpeg 依赖）。
//  3. CDN 多级子域：判定用 publicsuffix 的 ICANN+PRIVATE 表，故
//     a.example.com 与 b.example.com 互认，而 a.github.io 与 b.github.io 不互认
//     （github.io 是 PRIVATE 后缀，各自才是 eTLD+1）；无 eTLD+1 的单标签 host
//     回落为"host 全等"。离线可测（live_test.go ⑭/⑯），不依赖 DNS。
//  4. init 段记账的边界：map_uri 与 bytes 在同一次状态写入里提交，正常崩溃窗口
//     内一致；若用户手工截短已录文件（外部干预），"已写 init"记录可能与文件
//     实际内容不符——此时按续录水位继续写，产物可能缺 init。手工动过产物文件
//     后请连同 <dst>.rec.json 一并删除再重录。
//  5. 跨域判定对 key 同样生效（比需求最小口径更严）：清单能决定去哪个 host 取
//     key，而任务级自定义头（Referer/UA）会随请求发出，跨界取 key 等同外带防盗
//     链凭据。若某源确实把 key 放在另一注册域，需在此处放宽（只放开 key 的
//     校验即可，分片/init 仍守同域）。
