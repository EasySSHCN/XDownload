package scheduler

// scheduler_hls.go —— HLS/M3U8 任务生命周期（R-20261205-007）。
//
// 与 HTTP（runTask）/BT（runBTTask）并列的第三条生命周期：
//   addUri 识别 m3u8 → AddHLS（Kind=hls）→ Start → runHLSTask → hls.Download。
//
// 进度映射（规格指定）：Done/Total = 已完成片数/总片数（片粒度，直接映射
// 现有 total/done 字段，tellStatus 另带 pieces_total/pieces_done 自定义键）；
// Speed = 分片字节下载速率（bytes/sec，与 HTTP 任务同口径）；
// hlsBytes 保留真实字节量供完整性校验指纹使用。

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/xdownload/xdownload/internal/core/hls"
	"github.com/xdownload/xdownload/internal/webhook"
)

// runHLSTask 执行 HLS 下载生命周期。pause/shutdown（ctx 取消）时保留任务
// 状态与分片临时文件（恢复=重新 Start，引擎从临时分片重放缓启）。
func (s *Scheduler) runHLSTask(ctx context.Context, t *Task) {
	t.State = StateRunning
	t.StatusText = "HLS 清单解析中"
	s.persist(t)

	dst := filepath.Join(t.Dir, t.Out)
	var bytes atomic.Int64
	prog := func(done, total int, bytesDone int64) {
		t.Done, t.Total = int64(done), int64(total)
		bytes.Store(bytesDone)
		t.hlsBytes.Store(bytesDone)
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

	err := hls.Download(ctx, t.URIs[0], dst, hls.Options{
		Client:     s.client,
		OnProgress: prog,
		Header:     t.Header, // R-20261207-009：任务级自定义头下发引擎全链路请求
	})
	close(done)

	if ctx.Err() != nil {
		return // 暂停/关停：保留位图与状态（Pause 路径统一落盘）
	}
	if err == nil || errors.Is(err, hls.ErrLiveCapped) {
		t.State, t.Speed = StateDone, 0
		if errors.Is(err, hls.ErrLiveCapped) {
			t.StatusText = "直播录制达 30 分钟上限，已截断收尾"
		}
		t.finishAt()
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
	s.persist(t)
	s.store.Flush()
	s.notifyTerminal(t, webhook.StateFail, t.ErrMsg) // R-20261207-004：HLS 失败终态
}
