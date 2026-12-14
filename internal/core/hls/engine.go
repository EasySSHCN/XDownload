package hls

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// engine 是一次 Download 运行的运行态。
type engine struct {
	opt     Options
	client  *http.Client
	retries int
	conc    int
	tempDir string

	keyMu   sync.Mutex
	keyFeed map[string][]byte // key URI → 已下载密钥（分片间复用，同一 HTTP 客户端）

	firstErr atomic.Value // error
	workCh   chan int     // 分片索引派发队列

	mu          sync.Mutex
	segs        []*Segment   // 全量已知分段（直播运行中追加）
	expectedEnd atomic.Int64 // 已知最大 SeqNo + 1（writer 拼接进度基准；派发/拼接并发读写）
	final       bool         // 清单封口（VOD / ENDLIST / 达直播上限）
	replayed    int64        // 重放恢复覆盖到的 SeqNo（派发时跳过 ≤ 它的分片）
	// bytesTotalExpected = 已获知尺寸分片的字节累计（R-20261207-012 终版口径）。
	// 分片尺寸一经获知（dispatch 实测尺寸 / EXT-X-BYTERANGE 区间长度 / 清单
	// 声明长度）即恒在账、永不结转：bytesTotal 单调不减且终态收敛于拼接总长，
	// 与 integrity 尺寸严格一致。运行期进度 = bytesDone(实落盘) / bytesTotal。
	// （弃用中间版动态账本：BYTERANGE 前置入账与实际结转不等额导致 bytesTotal
	// 虚高后回落——zz 探针测试即该缺陷的回归线，MultiPause 重取为独立缺陷另立。）
	bytesTotalExpected atomic.Int64
}

// Download 拉取 playlistURL 指向的 HLS 清单并下载解密拼接全部媒体分片，
// 顺序写入 dst（TS 直拼 / fMP4 init+fragments 直拼）。
//
// 行为要点（R-20261205-007）：
//   - master 清单自动选最高带宽变体；
//   - 分片并发下载（默认 4），单分片指数退避重试 3 次，key 复用同一客户端；
//   - AES-128-CBC 解密，IV=显式或媒体序列号 16 字节大端；PKCS7 容错去填充；
//   - VOD 全量拼接后清理临时目录；直播（无 ENDLIST）录制上限默认 30 分钟，
//     超时截断正常收尾（返回 ErrLiveCapped，调度层按完成处理）；
//   - SAMPLE-AES 在解析期即报「SAMPLE-AES 暂不支持」。
//
// 暂停/恢复模型：分片完成集的持久化载体 = 临时分片文件（seg_<seq>..done），
// ctx 取消即暂停（临时文件保留）；再次 Download 同一 dst 时从临时目录
// 重放已完成分片后续传（实现代价最小，无需额外持久化格式）。
func Download(ctx context.Context, playlistURL, dst string, opts Options) error {
	e := &engine{opt: opts}
	e.client = opts.Client
	if e.client == nil {
		e.client = &http.Client{Timeout: 5 * time.Minute}
	}
	e.retries = opts.Retries
	if e.retries <= 0 {
		e.retries = MaxRetries
	}
	e.conc = opts.Concurrency
	if e.conc <= 0 {
		e.conc = DefaultConcurrency
	}
	e.tempDir = opts.TempDir
	if e.tempDir == "" {
		e.tempDir = TempDirFor(dst)
	}
	e.keyFeed = map[string][]byte{}
	e.workCh = make(chan int, 128)
	return e.run(ctx, playlistURL, dst)
}

func (e *engine) setErr(err error) {
	if err == nil {
		return
	}
	if e.firstErr.Load() == nil {
		e.firstErr.Store(err)
	}
}

func (e *engine) err() error {
	if v := e.firstErr.Load(); v != nil {
		return v.(error)
	}
	return nil
}

func (e *engine) markFinal() {
	e.mu.Lock()
	e.final = true
	e.mu.Unlock()
}

func (e *engine) isFinal() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.final
}

func (e *engine) segAt(i int) *Segment {
	e.mu.Lock()
	defer e.mu.Unlock()
	if i < 0 || i >= len(e.segs) {
		return nil
	}
	return e.segs[i]
}

// run 主流程：解析 → init/重放重建 → 派发分片 → 有序拼接 → 收尾。
func (e *engine) run(ctx context.Context, root, dst string) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var media *Media
	if e.opt.FirstPlaylist != nil {
		media = e.opt.FirstPlaylist
	} else {
		var lerr error
		media, lerr = e.loadMedia(runCtx, root)
		if lerr != nil {
			return lerr
		}
	}
	if !media.Live && len(media.Segments) == 0 {
		return fmt.Errorf("invalid m3u8: no segments")
	}
	if err := os.MkdirAll(e.tempDir, 0o755); err != nil {
		return err
	}
	e.mu.Lock()
	e.segs = media.Segments
	e.mu.Unlock()

	// 输出文件每次运行重开（O_TRUNC），已完成分片从临时目录重放——
	// 续传语义：临时分片文件即持久化状态。
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer out.Close()

	// bytesDone 前置创建：恢复重放（含 fMP4 init 段）与 writer 拼接写出的字节
	// 都计入——R-20261207-012 口径：bytesDone ≡ 输出文件实落盘字节（终态=
	// 拼接总长，与 integrity 尺寸严格一致）。计数点在 writer 写出与 replay
	// 重放，而非分片取回：恢复场景中上一轮在途分片的产物由本轮 writer 落盘，
	// 取回点计数会漏计（暂停时机凑巧时 completedLength 偏小甚至为 0）。
	var bytesDone atomic.Int64
	lastReplayed, err := e.replayAndInit(runCtx, out, media, &bytesDone)
	if err != nil {
		return err
	}
	e.replayed = lastReplayed
	startSeq := lastReplayed + 1 // writer 拼接游标起点（首个待拼接 SeqNo）

	var written atomic.Int64 // writer 已拼接分片数（不含重放）

	// 分片 worker：并发下载 + 解密 + 落临时文件（.part → .done 原子改名）。
	var wg sync.WaitGroup
	for i := 0; i < e.conc; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range e.workCh {
				if runCtx.Err() != nil {
					continue // 出错/暂停后排空队列
				}
				seg := e.segAt(idx)
				if seg == nil || seg.SeqNo <= e.replayed {
					continue
				}
				if fileExists(donePath(e.tempDir, seg.SeqNo)) {
					continue
				}
				if err := e.fetchSegment(runCtx, seg); err != nil {
					if runCtx.Err() != nil {
						continue
					}
					e.setErr(err)
					cancel() // 首错触发全局收尾
					return
				}
			}
		}()
	}

	// 有序拼接 goroutine：游标按 SeqNo 前进，等 .done 出现即写入输出文件。
	// writerWG 保证任何 return 路径都等 writer 退出——避免上一轮 writer 在
	// 恢复重跑 O_TRUNC 之后仍向句柄写残余字节。
	var writerWG sync.WaitGroup
	writerWG.Add(1)
	go func() {
		defer writerWG.Done()
		for {
			if runCtx.Err() != nil {
				return
			}
			seq := startSeq + written.Load()
			if seq >= e.expectedEnd.Load() {
				if e.isFinal() {
					return
				}
				time.Sleep(10 * time.Millisecond)
				continue
			}
			p := donePath(e.tempDir, seq)
			if !fileExists(p) {
				if e.err() != nil {
					return
				}
				time.Sleep(10 * time.Millisecond)
				continue
			}
			b, rerr := readFileRetry(p)
			if rerr == nil {
				_, rerr = out.Write(b)
				if rerr == nil {
					// 不删除临时分片：它是「分片完成集」的持久化载体，
					// 暂停后恢复靠重放这些文件续传；清理统一发生在
					// VOD 成功收尾（RemoveAll）；恢复重放（replayAndInit）只回写不删除。
					written.Add(1)
					// R-20261207-012：字节计数点=拼接写出（bytesDone ≡ 实落盘
					// 字节；跨轮在途分片产物由本轮 writer 落盘，取回点计数漏计）。
					bytesDone.Add(int64(len(b)))
					if e.opt.OnProgress != nil {
						e.opt.OnProgress(int(startSeq+written.Load()), int(e.expectedEnd.Load()),
							bytesDone.Load(), e.bytesTotalExpected.Load())
					}
					continue
				}
			}
			e.setErr(rerr)
			cancel()
			return
		}
	}()

	// 派发循环：VOD 一次派发完；直播循环重拉清单追加新分片。
	liveCap := e.opt.LiveCap
	if liveCap == 0 {
		liveCap = LiveMaxDuration
	}
	started := time.Now()
	reload := time.Duration(media.TargetDuration) * time.Second
	if reload < time.Second {
		reload = time.Second
	}
	if reload > 30*time.Second {
		reload = 30 * time.Second
	}
	live := media.Live
	var capped bool
	for {
		if e.err() != nil {
			break
		}
		e.dispatchPending(runCtx)
		if !live || liveCap < 0 {
			e.markFinal()
			break
		}
		if time.Since(started) >= liveCap {
			capped = true
			e.markFinal()
			break
		}
		select {
		case <-runCtx.Done():
			close(e.workCh)
			wg.Wait()
			writerWG.Wait()  // 等 writer 停写再返回（句柄关闭/恢复重跑安全）
			return ctx.Err() // 外层暂停/关停（状态保留，分片临时文件保留）
		case <-time.After(reload):
		}
		m2, err := e.loadMedia(runCtx, media.variantURL)
		if err != nil {
			if runCtx.Err() != nil {
				close(e.workCh)
				wg.Wait()
				writerWG.Wait()
				return ctx.Err()
			}
			e.setErr(fmt.Errorf("playlist reload: %w", err))
			break
		}
		e.mu.Lock()
		e.segs = append(e.segs, m2.Segments...)
		e.mu.Unlock()
		live = m2.Live
		if !live {
			e.markFinal()
			break
		}
	}
	close(e.workCh)
	wg.Wait()
	writerWG.Wait()

	if ctx.Err() != nil {
		return ctx.Err()
	}
	// 等拼接 goroutine 把已落盘分片全部写入输出。
	deadline := time.Now().Add(60 * time.Second)
	for startSeq+written.Load() < e.expectedEnd.Load() {
		if err := e.err(); err != nil {
			return err
		}
		if runCtx.Err() != nil {
			return ctx.Err()
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("hls writer stalled: written=%d expected=%d", written.Load(), e.expectedEnd.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := e.err(); err != nil {
		return err
	}
	if e.opt.OnProgress != nil {
		// 终态进度定桩：bytesTotal=bytesDone=拼接总长（R-20261207-012 口径，
		// 与 integrity 尺寸严格一致；直播截断场景同样先经此回调再返回）。
		e.opt.OnProgress(int(e.expectedEnd.Load()), int(e.expectedEnd.Load()),
			bytesDone.Load(), bytesDone.Load())
	}
	// 成功收尾后清理临时分片；直播截断场景保留（续录重放数据源）。
	if !live {
		os.RemoveAll(e.tempDir)
	}
	if capped {
		return ErrLiveCapped
	}
	return nil
}

// dispatchPending 把所有「已知且未派发」的分片索引进 workCh（含续传中
// 已被重放的分片——它们只推进 expectedEnd 基准，不重复下载）。
func (e *engine) dispatchPending(ctx context.Context) {
	e.mu.Lock()
	segs := make([]*Segment, len(e.segs))
	copy(segs, e.segs)
	e.mu.Unlock()
	for i, seg := range segs {
		if seg == nil || seg.SeqNo < e.expectedEnd.Load() {
			continue
		}
		e.expectedEnd.Store(seg.SeqNo + 1)
		if seg.SeqNo <= e.replayed {
			continue // 已重放：字节已在 bytesDone（replayAndInit）
		}
		if st, err := os.Stat(donePath(e.tempDir, seg.SeqNo)); err == nil {
			// R-20261207-012：续传遗留分片（完成集断档之后的 .done，未被重放
			// 消费）——尺寸已知、待 writer 按序写出，等 writer 写出时结转。
			e.bytesTotalExpected.Add(st.Size())
			continue
		}
		// R-20261207-012：BYTERANGE 分片尺寸前置已知——首见派发时计入区间
		// 长度，取回成功时结转为实际（解密后）字节（fetchSegment）。
		if seg.Range != nil && seg.Range.Length > 0 {
			e.bytesTotalExpected.Add(seg.Range.Length)
		}
		select {
		case e.workCh <- i:
		case <-ctx.Done():
			return
		}
	}
}

func (e *engine) fetchSegment(ctx context.Context, seg *Segment) error {
	data, err := e.fetchWithRetry(ctx, seg.URI, rangeHeader(seg.Range))
	if err != nil {
		return fmt.Errorf("segment #%d: %w", seg.SeqNo, err)
	}
	if seg.Key != nil {
		key, err := e.keyFor(ctx, seg.Key)
		if err != nil {
			return fmt.Errorf("segment #%d key: %w", seg.SeqNo, err)
		}
		iv := seg.Key.IV
		if iv == nil {
			iv = seqIV(seg.SeqNo)
		}
		if data, err = decryptCBC(data, key, iv); err != nil {
			return fmt.Errorf("segment #%d decrypt: %w", seg.SeqNo, err)
		}
	}
	// R-20261207-012：尺寸获知即入账——BYTERANGE 分片把派发期预记的区间长度
	// 结转为实际取回（解密后）字节，其余分片在此首次入账。入账点先于 .done
	// 落名：writer 可见该分片时账已平，不会出现「已写出、尚未入账」的空窗
	//（字节进度计数点在 writer 拼接写出，见 run 内 bytesDone 注释）。
	known := int64(len(data))
	if seg.Range != nil && seg.Range.Length > 0 {
		known -= seg.Range.Length
	}
	e.bytesTotalExpected.Add(known)

	p := donePath(e.tempDir, seg.SeqNo)
	part := p + ".part"
	if err := os.WriteFile(part, data, 0o644); err != nil {
		return err
	}
	if err := renameRetry(part, p); err != nil {
		return err
	}
	return nil
}

// fetchWithRetry 指数退避重试：500ms 起 ×2 递增、封顶 8s，共 1+retries 次。
func (e *engine) fetchWithRetry(ctx context.Context, rawURL, rangeHdr string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt <= e.retries; attempt++ {
		if attempt > 0 {
			backoff := 500 * time.Millisecond << (attempt - 1)
			if backoff > 8*time.Second {
				backoff = 8 * time.Second
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(backoff):
			}
		}
		data, err := fetchBytes(ctx, e.client, rawURL, rangeHdr, e.opt.Header)
		if err == nil {
			return data, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, lastErr
}

// keyFor 下载解密密钥（跨分片缓存；同一 HTTP 客户端复用）。
func (e *engine) keyFor(ctx context.Context, k *Key) ([]byte, error) {
	e.keyMu.Lock()
	if b, ok := e.keyFeed[k.URI]; ok {
		e.keyMu.Unlock()
		return b, nil
	}
	e.keyMu.Unlock()
	b, err := e.fetchWithRetry(ctx, k.URI, "")
	if err != nil {
		return nil, err
	}
	e.keyMu.Lock()
	e.keyFeed[k.URI] = b
	e.keyMu.Unlock()
	return b, nil
}

// loadMedia 解析清单；master 链自动下钻选最高带宽变体（深度限 3）。
func (e *engine) loadMedia(ctx context.Context, root string) (*Media, error) {
	u, err := url.Parse(root)
	if err != nil {
		return nil, fmt.Errorf("invalid playlist url: %w", err)
	}
	for depth := 0; depth < 3; depth++ {
		data, err := e.fetchWithRetry(ctx, root, "")
		if err != nil {
			return nil, fmt.Errorf("playlist fetch: %w", err)
		}
		master, media, err := Parse(u, data)
		if err != nil {
			return nil, err
		}
		if media != nil {
			media.variantURL = root
			return media, nil
		}
		root = PickVariant(master).URI
		u, err = url.Parse(root)
		if err != nil {
			return nil, fmt.Errorf("invalid variant url: %w", err)
		}
	}
	return nil, fmt.Errorf("playlist nesting too deep (>3 master levels)")
}

// replayAndInit 输出文件重建：fMP4 先写 init 段，再把临时目录里已有的
// .done 分片按序重放（续传恢复），返回重放覆盖到的最后 SeqNo。
// R-20261207-012：init 段与重放分片字节计入 bytesDone——续传/fMP4 场景
// 终态字节进度与 integrity 尺寸（拼接总长）对齐。
func (e *engine) replayAndInit(ctx context.Context, out *os.File, media *Media, bytesDone *atomic.Int64) (int64, error) {
	// fMP4 init 段（每次运行重取；体积小代价可忽略）
	if len(media.Segments) > 0 && media.Segments[0].Map != nil {
		mp := media.Segments[0].Map
		initData, err := e.fetchWithRetry(ctx, mp.URI, rangeHeader(mp.Range))
		if err != nil {
			return 0, fmt.Errorf("init segment: %w", err)
		}
		if mp.Key != nil {
			key, err := e.keyFor(ctx, mp.Key)
			if err != nil {
				return 0, fmt.Errorf("init segment key: %w", err)
			}
			iv := mp.Key.IV
			if iv == nil && len(media.Segments) > 0 {
				iv = seqIV(media.Segments[0].SeqNo)
			}
			if initData, err = decryptCBC(initData, key, iv); err != nil {
				return 0, fmt.Errorf("init segment decrypt: %w", err)
			}
		}
		if _, err := out.Write(initData); err != nil {
			return 0, err
		}
		bytesDone.Add(int64(len(initData)))
		// R-20261207-013 终审：init 段字节同时入 bytesTotal 账——它恒在 bytesDone
		// 里，不入账则 fMP4 运行期 bytesTotal 恒比 bytesDone 少一段 init。
		e.bytesTotalExpected.Add(int64(len(initData)))
	}
	entries, err := os.ReadDir(e.tempDir)
	if err != nil {
		return media.MediaSequence - 1, nil
	}
	var seqs []int64
	for _, en := range entries {
		if en.IsDir() || !strings.HasSuffix(en.Name(), ".done") {
			continue
		}
		// R-20261207-012 顺带修复（同文件、被本需求回归暴露的存量缺陷）：
		// 分片文件名 = seg_<seq>.done（donePath 同源），此前只剥 .done 未剥
		// seg_ 前缀 → ParseInt 恒败 → 重放集恒空（恢复=全量重下；且恢复任务
		// 的字节进度只统计重下部分，暂停时机凑巧时 completedLength=0）。
		n := strings.TrimSuffix(strings.TrimPrefix(en.Name(), "seg_"), ".done")
		if seq, err := strconv.ParseInt(n, 10, 64); err == nil {
			seqs = append(seqs, seq)
		}
	}
	sort.Slice(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })
	var last int64 = media.MediaSequence - 1
	// R-20261207-012 顺带修复（被本需求回归暴露的存量设计缺陷）：恢复重放
	// 原实现把目录内全部 .done 按序写回并把 max(seq) 当「已重放水位」，隐含
	// 「完成集 = 连续前缀」假设。取消/暂停落点使完成集可非连续（如 {1,2} 而
	// seg0 在途）——旧逻辑会把 seg0 永久漏下：dispatch 以 fileExists 跳过
	// ≤ 水位的分片，seg0 既未重放也未重取 → 产物缺段且乱序。现只消费
	// [MediaSequence, X] 连续前缀；非连续 .done 留在磁盘，由 dispatch 跳过
	//（分片已在）+ writer 按 SeqNo 顺序消费，恢复产物恒完整有序。
	//
	// R-20261207-013 终审补强（滑窗历史回写）：直播清单刷新会使
	// MediaSequence 前移，上一轮已录得、seq < MediaSequence 的分片已滑出
	// 窗口、不在当前清单内——它们是本 dst 已录制的内容，dispatch 永远不会再
	// 派发它们，若不在此回写，O_TRUNC 重开后即丢录。故 seq < MediaSequence
	// 的 .done 全量按序回写（历史段），再从 MediaSequence 起消费连续前缀。
	expect := media.MediaSequence
	for _, seq := range seqs {
		isHistory := seq < media.MediaSequence
		if !isHistory && seq != expect {
			break // 断档：其后（含本文件）交还 dispatch/writer 路径按序补齐
		}
		b, err := readFileRetry(donePath(e.tempDir, seq))
		if err != nil {
			if isHistory {
				continue // 历史段读失败：清单内已无此分片可补，跳过（尽力保录）
			}
			break // 读失败同上：文件留在磁盘，不消费不计水位
		}
		if _, err := out.Write(b); err != nil {
			return last, err
		}
		// R-20261207-013：重放消费后保留 .done 文件（旧实现此处 os.Remove，
		// 与 writer 拼接路径「不删临时分片」口径相悖）。每轮 run 以 O_TRUNC
		// 重开输出文件，上一轮重放进输出的字节随 TRUNC 丢失，临时分片文件是
		// 完成集唯一持久化载体——消费即删会让下一轮重放扫描自 MediaSequence
		// 起步必然断档（前缀文件已不在目录），重放集为空、replayed 基准回落
		// 为 MediaSequence-1，已完成分片被重新派发取回（重放缓存失效，多轮
		// 暂停下逐轮放大）。保留文件后每轮重放 = 全部已完成前缀回写（磁盘
		// 命中，零网络请求）；清理统一在 VOD 成功收尾（RemoveAll）。
		//
		// R-20261207-013 终审：重放字节同步入 bytesTotal 账。它计入 bytesDone
		// 却不入账时，恢复轮 bytesTotal 只含本轮新取回分片，bytesDone >
		// bytesTotal（completedLength > totalLength），破坏 R-012 的
		// bytesTotal ≥ bytesDone 不变量；dispatch 对 ≤ replayed 的分片直接
		// 跳过不再入账，故入账点只能在此。
		bytesDone.Add(int64(len(b)))
		e.bytesTotalExpected.Add(int64(len(b)))
		last = seq
		if !isHistory {
			expect++
		}
	}
	if last < media.MediaSequence-1 {
		// 历史段与当前窗口之间留有未录缺口（暂停期间窗口滑过）：缺口分片
		// 已不在清单内无从补取，拼接游标直接对齐窗口起点（尽力保录，不让
		// writer 悬挂等一个永远不会出现的 .done）。
		last = media.MediaSequence - 1
	}
	return last, nil
}

// readFileRetry 读取临时分片，容忍 Windows Defender/索引器对新建文件的短暂
// 共享锁（sharing violation 瞬态冲突）：20ms 间隔重试 10 次后放弃。
// readFileRetry / renameRetry：Windows 上 .done 刚落地时可能被杀软实时扫描或
// 上一轮句柄短暂占用，200ms 窗口在高负载/并发测试下不够 → 提到 ~1s（20×50ms）。
// 仅影响暂停-恢复路径的瞬态重试，不影响成功路径时延（首次即成功不 sleep）。
func readFileRetry(p string) ([]byte, error) {
	var b []byte
	var err error
	for i := 0; i < 20; i++ {
		b, err = os.ReadFile(p)
		if err == nil {
			return b, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil, err
}

// renameRetry 同口径容忍 .part → .done 原子改名阶段的瞬态共享锁。
func renameRetry(from, to string) error {
	var err error
	for i := 0; i < 20; i++ {
		if err = os.Rename(from, to); err == nil {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return err
}

// ---- HTTP/file 取数 ----

const hlsUA = "XDownload/1.4 (+https://xdownload.cn)"

// applyTaskHeaders 把任务级自定义头叠加到请求（hls 包两处请求点共用：清单
// 识别探测 ProbeIsM3U8Headers + 引擎 fetchBytes；终审修正：此前两处各一份
// 拷贝）。调用方随后设置 Range 控制头即天然优先；task 为 nil/空时零行为。
func applyTaskHeaders(h http.Header, task map[string]string) {
	for k, v := range task {
		if k != "" {
			h.Set(k, v)
		}
	}
}

// fetchBytes 拉取一个 HTTP(S) 资源（playlist/key/分片共用）。
// R-20261207-009：先叠加任务级自定义头（headers），缺省 UA（hlsUA）仅在任务
// 未携带 User-Agent 时补齐——零行为口径：headers 空 ⇒ 请求头与历史版本一致。
// Range 分片控制头在任务头之后设置，同名任务键被覆盖（控制头优先）。
func fetchBytes(ctx context.Context, client *http.Client, rawURL, rangeHdr string, taskHeaders map[string]string) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(u.Scheme, "file") {
		p := u.Path
		// Windows: file:///C:/x → u.Path=/C:/x → 去掉开头斜杠
		if os.PathSeparator == '\\' && strings.HasPrefix(p, "/") && len(p) > 2 && p[2] == ':' {
			p = p[1:]
		}
		b, err := os.ReadFile(filepath.FromSlash(p))
		if err != nil {
			return nil, err
		}
		return sliceRange(b, rangeHdr), nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	applyTaskHeaders(req.Header, taskHeaders)
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", hlsUA)
	}
	if rangeHdr != "" {
		req.Header.Set("Range", rangeHdr)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if rangeHdr != "" && resp.StatusCode == http.StatusOK {
		// 服务端不支持 Range：拿全量后自行切片
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, err
		}
		return sliceRange(b, rangeHdr), nil
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return nil, fmt.Errorf("http %d for %s", resp.StatusCode, rawURL)
	}
	return io.ReadAll(resp.Body)
}

func rangeHeader(r *ByteRange) string {
	if r == nil || r.Length <= 0 {
		return ""
	}
	return fmt.Sprintf("bytes=%d-%d", r.Offset, r.Offset+r.Length-1)
}

func sliceRange(b []byte, rangeHdr string) []byte {
	rest, ok := strings.CutPrefix(rangeHdr, "bytes=")
	if !ok {
		return b
	}
	lo, hi, ok2 := strings.Cut(rest, "-")
	start, err1 := strconv.ParseInt(lo, 10, 64)
	end, err2 := strconv.ParseInt(hi, 10, 64)
	if !ok2 || err1 != nil || err2 != nil || start < 0 || end < start {
		return b
	}
	if start >= int64(len(b)) {
		return nil
	}
	if end >= int64(len(b)) {
		end = int64(len(b)) - 1
	}
	return b[start : end+1]
}

// ---- AES-128-CBC ----

// decryptCBC AES-128-CBC 解密；密文长度非块对齐时解密对齐前缀、尾部原样保留
// （截断分片容错）；PKCS7 去填充容错（末块非合法填充则不剥——TS 分片常无填充）。
func decryptCBC(data, key, iv []byte) ([]byte, error) {
	if len(key) != 16 {
		return nil, fmt.Errorf("bad AES-128 key length %d", len(key))
	}
	if len(iv) != 16 {
		return nil, fmt.Errorf("bad IV length %d", len(iv))
	}
	if len(data) == 0 {
		return data, nil
	}
	aligned := len(data) - len(data)%16
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	mode := cipher.NewCBCDecrypter(block, iv)
	out := make([]byte, aligned)
	mode.CryptBlocks(out, data[:aligned])
	out = append(out, data[aligned:]...)
	return stripPKCS7(out), nil
}

// stripPKCS7 容错去填充：末字节 n ∈ [1,16] 且末 n 字节全等 n 才剥；否则保留原样。
func stripPKCS7(b []byte) []byte {
	n := len(b)
	if n == 0 || n%16 != 0 {
		return b
	}
	p := int(b[n-1])
	if p <= 0 || p > 16 || p > n {
		return b
	}
	for _, c := range b[n-p:] {
		if int(c) != p {
			return b
		}
	}
	return b[:n-p]
}

// ---- 文件名/工具 ----

func donePath(tempDir string, seq int64) string {
	return filepath.Join(tempDir, "seg_"+fmt.Sprintf("%012d", seq)+".done")
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
