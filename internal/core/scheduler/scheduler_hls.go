package scheduler

// scheduler_hls.go —— HLS/M3U8 任务生命周期（R-20261205-007）。
//
// 与 HTTP（runTask）/BT（runBTTask）并列的第三条生命周期：
//   addUri 识别 m3u8 → AddHLS（Kind=hls）→ Start → runHLSTask → hls.Download。
//
// 进度映射（R-20261207-012 修订，原 R-20261205-007 片粒度映射废止）：
//   Done/Total = 已完成分片字节/累计已知分片字节（字节口径，直接映射现有
//   totalLength/completedLength 字段；rpc tellStatus 的 pieces_total/pieces_done
//   自定义键同源透传，故同为字节累计——修复 T5「done 后 totalLength=分片条目数」
//   缺陷，与 integrity 尺寸（分片拼接总长）同口径对齐）；运行期 Total 为累计
//   已知分片字节（BYTERANGE 前置已知 + 已完成实际字节），收尾回调 = 拼接总长。
//   Speed = 分片字节下载速率（bytes/sec，与 HTTP 任务同口径）。
//
// 直播分支（R-20261205-015 ②，见 runHLSLiveRecording）：
//   下载前先 Probe 清单——缺 #EXT-X-ENDLIST 的清单走 hls.DownloadLive
//   （追加式录制，进度 Total=0 表示总长未知/indeterminate），有 ENDLIST 的
//   点播清单走原 hls.Download（路径与行为完全不变）。开关关闭时直播任务
//   直接报错但保留任务，供用户改设置后重试。

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/xdownload/xdownload/internal/config"
	"github.com/xdownload/xdownload/internal/core/hls"
	"github.com/xdownload/xdownload/internal/webhook"
)

// errHLSLiveRecordDisabled 直播清单 + 录制开关关闭时的任务错误。保留任务
// （不删除），用户到设置页打开开关后可重新 Start 重试。
var errHLSLiveRecordDisabled = errors.New("直播流未启用录制（设置 → 下载 → HLS 直播录制）")

// SetHLSConfig 热更 HLS 直播录制配置（R-20261205-015 ②）。启动时与设置页
// SaveConfig 后各调用一次（调用点见 cmd/XDownload/main.go）；不调用则维持
// 出厂默认（录制开、上限 30 分钟）。
func (s *Scheduler) SetHLSConfig(cfg config.HLSCfg) {
	c := cfg
	s.hlsMu.Lock()
	s.hlsCfg = &c
	s.hlsMu.Unlock()
}

// snapshotHLSCfg 返回 HLS 配置一致性快照（未注入 = 出厂默认）。
func (s *Scheduler) snapshotHLSCfg() config.HLSCfg {
	s.hlsMu.Lock()
	defer s.hlsMu.Unlock()
	if s.hlsCfg != nil {
		return *s.hlsCfg
	}
	return config.DefaultHLSCfg()
}

// runHLSTask 执行 HLS 下载生命周期。pause/shutdown（ctx 取消）时保留任务
// 状态与分片临时文件（恢复=重新 Start，引擎从临时分片重放缓启）。
func (s *Scheduler) runHLSTask(ctx context.Context, t *Task) {
	t.State = StateRunning
	t.markStarted() // E-04：首次进入 running 记录 startedAt
	t.StatusText = "HLS 清单解析中"
	s.persist(t)

	dst := filepath.Join(t.Dir, t.Out)
	var bytes atomic.Int64
	// R-20261207-012：进度回调改字节口径（见文件头注释）。done/total 片数
	// 计数不再映射字段，仅保留回调参数位置（引擎文档口径）。
	prog := func(done, total int, bytesDone, bytesTotal int64) {
		_, _ = done, total
		t.Done, t.Total = bytesDone, bytesTotal
		bytes.Store(bytesDone)
		t.StatusText = ""
	}

	// 每秒差分速度 + 节拍落盘（与 runTask tick 同口径）。
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	done := make(chan struct{})
	go func() {
		prev := int64(0)
		for {
			select {
			case <-tick.C:
				cur := bytes.Load()
				t.Speed = cur - prev
				prev = cur
				s.persist(t)
			case <-done:
				return
			}
		}
	}()

	// R-20261205-015 ②：下载前探测清单是否直播——live 清单走追加式录制，
	// 点播清单（含探测失败）走现役 Download，路径与行为完全不变。
	// 探测失败不改变结论：按点播继续，让引擎给出真实错误（不掩盖失败原因）。
	// REVIEW-FIX-20261211：探测结果整份复用——点播清单直接交给引擎（不再二次
	// GET，单次签名清单可用）；直播清单交给录制器作首轮输入。
	probeMedia, probeErr := hls.ProbeLive(ctx, t.URIs[0], s.clientFor(t), t.Header)
	live := probeErr == nil && probeMedia != nil && !probeMedia.EndList

	var err error
	if live {
		err = s.runHLSLiveRecording(ctx, t, &dst, &bytes, probeMedia)
	} else {
		err = hls.Download(ctx, t.URIs[0], dst, hls.Options{
			// R-20261205-017：HLS 引擎自带 client 参数——这里接线到任务级传输
			// 客户端（无任务代理时 = 现役全局 client，零差异）。
			Client:        s.clientFor(t),
			OnProgress:    prog,
			Header:        t.Header, // R-20261207-009：任务级自定义头下发引擎全链路请求
			FirstPlaylist: probeMedia,
		})
	}
	close(done)

	if ctx.Err() != nil {
		return // 暂停/关停：保留位图与状态（Pause 路径统一落盘）
	}
	if err == nil || errors.Is(err, hls.ErrLiveCapped) {
		// W-13 v2：点播成品按期望校验值比对；直播 HLS 无有限成品，
		// checksum 只能记为 skipped + reason，不得当 verified。
		if live {
			if serr := MarkTaskChecksumSkipped(t, true, 0, "live HLS has no finite output artifact"); serr != nil {
				t.State, t.Speed, t.ErrMsg = StateError, 0, serr.Error()
				t.StatusText = ""
				t.finishAt()
				t.markCompleted()
				s.persist(t)
				s.store.Flush()
				s.notifyTerminal(t, webhook.StateFail, t.ErrMsg)
				return
			}
		} else if cerr := VerifyTaskChecksum(t, dst); cerr != nil {
			t.State, t.Speed, t.ErrMsg = StateError, 0, cerr.Error()
			t.StatusText = ""
			t.finishAt()
			t.markCompleted()
			s.persist(t)
			s.store.Flush()
			s.notifyTerminal(t, webhook.StateFail, t.ErrMsg)
			return
		}
		t.State, t.Speed = StateDone, 0
		if errors.Is(err, hls.ErrLiveCapped) {
			cfg := s.snapshotHLSCfg()
			mins := cfg.LiveMaxMinutes
			if mins <= 0 {
				mins = int(hls.LiveDefaultMaxDuration / time.Minute)
			}
			t.StatusText = fmt.Sprintf("直播录制达 %d 分钟上限，已截断收尾", mins)
		}
		t.finishAt()
		t.markCompleted() // E-04：终态记录 completedAt
		s.persist(t)
		s.store.Flush()                               // 终态立即落盘（R-20261129-010 口径）
		s.notifyTerminal(t, webhook.StateSuccess, "") // R-20261207-004：HLS 下载完成
		// P5 ①：终态后台异步校验（指纹用真实字节量，见 verifyTask 的 KindHLS 分支）
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.verifyTask(t, dst, nil)
		}()
		return
	}
	t.State, t.ErrMsg = StateError, err.Error()
	t.StatusText = ""
	t.finishAt()
	t.markCompleted() // E-04：终态记录 completedAt
	s.persist(t)
	s.store.Flush()
	s.notifyTerminal(t, webhook.StateFail, t.ErrMsg) // R-20261207-004：HLS 失败终态
}

// runHLSLiveRecording 执行直播录制分支（R-20261205-015 ②）：仅当清单探测为
// 直播时由 runHLSTask 调用。与点播路径的差异：
//
//   - 引擎换 hls.DownloadLive（追加式录制、无临时分片目录、不转封装）；
//   - 进度只有"已录字节/已录分片"两个量：Total 固定 0 = aria2 未知长度语义
//     （WebUI 按 indeterminate 呈现），state 保持 running；
//   - 输出名缺扩展名时按清单形态补全（hls.LiveOutputExtension：fMP4 直播
//     → .mp4，TS 直拼 → .ts），用户显式扩展名原样尊重——重命名后回写
//     t.Out 与 dst（终态 verification 按真实路径取指纹）。
func (s *Scheduler) runHLSLiveRecording(ctx context.Context, t *Task, dst *string, bytes *atomic.Int64, first *hls.Media) error {
	cfg := s.snapshotHLSCfg()
	if !cfg.LiveRecord {
		// 明确错误、任务保留（state=error）：用户到设置页打开开关后 Start
		// 即重试，无需重新添加 URI。
		return errHLSLiveRecordDisabled
	}
	maxDur := hls.LiveDefaultMaxDuration
	if cfg.LiveMaxMinutes > 0 {
		maxDur = time.Duration(cfg.LiveMaxMinutes) * time.Minute
	}
	out := t.Out
	// REVIEW-FIX-20261211b：OutputName 对 .m3u8/无扩展名都会补 .ts，因此
	// "ext 为空"永远不成立——缺省推导名（== OutputName(URI)）同样视为未指定，
	// 才能让 fMP4 直播落到 .mp4；用户显式写的其它扩展名仍原样尊重。
	defOut := hls.OutputName(t.URIs[0], "")
	ext := strings.TrimSpace(filepath.Ext(out))
	if ext == "" || (ext == ".ts" && out == defOut) {
		// 输出扩展名选择（v1.4.12 遗留项）：fMP4 直播（EXT-X-MAP）→ .mp4，
		// 否则 TS 直拼 → .ts。判定走 hls.LiveOutputExtension（单一事实源，
		// 与录制器是否写 init 段同源），用户显式扩展名原样尊重。
		out = strings.TrimSuffix(out, filepath.Ext(out)) + hls.LiveOutputExtension(first)
		t.Out = out
		*dst = filepath.Join(t.Dir, out)
	}
	t.StatusText = "直播录制中（总时长未知）"
	s.persist(t)

	err := hls.DownloadLive(ctx, t.URIs[0], hls.LiveOptions{
		Client:      s.clientFor(t),
		Dir:         t.Dir,
		Out:         out,
		MaxDuration: maxDur,
		Header:      t.Header, // 与点播路径同口径：任务级自定义头下发全链路
		First:       first,    // 探测清单复用（首轮不再二次 GET）
		OnProgress: func(b int64, _ int) {
			// 直播总长未知：Done=已录字节，Total=0（indeterminate）。
			t.Done, t.Total = b, 0
			bytes.Store(b)
		},
	})
	if err == nil {
		// 收尾把 Total 定桩为实际字节：verifyTask 的整文件 SHA-256 依赖
		// Total>0（与点播路径"Total=拼接总长"同口径），且终态进度回归确定值。
		t.Total = t.Done
		t.StatusText = "直播录制结束"
	}
	return err
}
