// Package webhook 任务终态 Webhook 通知 + 下载后本地命令（R-20261207-004，
// gopeed 融合批次 P-05）。gopeed 的 webhook 事件外呼 + 下载后脚本自动化。
//
// 装配关系：cmd/XDownload/main.go 无条件构造 Notifier 并 sched.SetNotifier(...)
// （R-20261207-008 终审更正配方）：URL 空只禁用 POST 段，on_success_cmd /
// on_error_cmd 本地命令不受 URL 门控。本包只依赖
// internal/config 与标准库，不反向依赖 scheduler（接口在 scheduler 侧定义，
// 结构化类型天然匹配）。
package webhook

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/xdownload/xdownload/internal/config"
)

// 任务终态事件类型（wire 值，与 config.WebhookCfg.Events 词表一致）。
const (
	StateSuccess  = "success"
	StateFail     = "fail"
	StateSeedStop = "seed-stop"
)

// TaskEvent 任务终态事件载荷（POST JSON body）。
type TaskEvent struct {
	ID         string `json:"id"`              // 任务 gid
	Name       string `json:"name"`            // 输出文件名（Task.Out）
	TotalBytes int64  `json:"total_bytes"`     // 总字节数（HLS 任务为真实字节量）
	ElapsedMs  int64  `json:"elapsed_ms"`      // 已用时长（终态冻结点口径）
	State      string `json:"state"`           // success | fail | seed-stop
	Error      string `json:"error,omitempty"` // 失败原因（fail 时非空）
}

const defaultTimeoutMs = 5000 // 用户显式写 0/负值时兜底，与 config.Defaults 对齐

// Notifier 任务终态 Webhook 通知器。URL 空 = POST 段禁用；on_success_cmd /
// on_error_cmd 本地命令各自按配置独立生效（全空 = 零行为差异）。
type Notifier struct {
	cfg    config.WebhookCfg
	client *http.Client
	// delay 第 attempt 次重试（attempt 从 0 起）前的等待时长；单测注入点，
	// 生产默认 defaultBackoff（1s/2s/4s 指数退避）。
	delay func(attempt int) time.Duration
}

// New 构造通知器：TimeoutMs<=0 兜底 5000ms，Retries<0 归零（0=不重试）。
func New(cfg config.WebhookCfg) *Notifier {
	if cfg.TimeoutMs <= 0 {
		cfg.TimeoutMs = defaultTimeoutMs
	}
	if cfg.Retries < 0 {
		cfg.Retries = 0
	}
	return &Notifier{
		cfg:    cfg,
		client: &http.Client{Timeout: time.Duration(cfg.TimeoutMs) * time.Millisecond},
		delay:  defaultBackoff,
	}
}

// defaultBackoff 指数退避梯度：1s / 2s / 4s / 8s…（默认 Retries=3 → 1s/2s/4s）。
func defaultBackoff(attempt int) time.Duration {
	return time.Duration(1<<uint(attempt)) * time.Second
}

// Enabled 报告 webhook POST 是否启用（URL 非空）；本地命令钩子不受此门控。
func (n *Notifier) Enabled() bool { return n.cfg.URL != "" }

// matches 按 cfg.Events（逗号分隔：all / success / fail / seed-stop）过滤
// 事件；空串与 "all" 均表示全部终态，token 级容忍首尾空白。
func (n *Notifier) matches(state string) bool {
	ev := strings.TrimSpace(n.cfg.Events)
	if ev == "" || ev == "all" {
		return true
	}
	for _, e := range strings.Split(ev, ",") {
		if strings.TrimSpace(e) == state {
			return true
		}
	}
	return false
}

// Notify 按 Events 过滤后 POST JSON 到 cfg.URL；失败按 cfg.Retries 次指数
// 退避重试（2xx=成功，传输错误与非 2xx 同样计入）。同步阻塞（每次尝试受
// client.Timeout 约束），调用方（scheduler 挂点）自行异步派发。
// URL 为空或事件不在订阅集 → POST 段直接 no-op（零行为）。
//
// R-20261207-008 ④：fail 终态额外触发 OnErrorCmd 本地命令——与 POST 双路独立
// （fire-and-forget goroutine，不拖住外呼、不被 URL 空门控；URL 空、只配
// on_error_cmd 的部署同样生效）。命令失败不参与 POST 重试，仅记日志。
func (n *Notifier) Notify(evt TaskEvent) error {
	if !n.matches(evt.State) {
		return nil
	}
	if evt.State == StateFail && strings.TrimSpace(n.cfg.OnErrorCmd) != "" {
		go func() {
			if err := n.RunOnErrorCmd(evt.Name, evt.TotalBytes, evt.Error); err != nil {
				log.Printf("[webhook] 任务 %s 的失败后命令执行失败: %v", evt.ID, err)
			}
		}()
	}
	if !n.Enabled() {
		return nil
	}
	body, err := json.Marshal(evt)
	if err != nil {
		return err
	}
	var lastErr error
	for attempt := 0; ; attempt++ {
		if lastErr = n.post(body); lastErr == nil {
			return nil
		}
		if attempt >= n.cfg.Retries {
			return lastErr
		}
		time.Sleep(n.delay(attempt))
	}
}

// post 单次 POST（Content-Type: application/json；排干 body 以复用连接）。
func (n *Notifier) post(body []byte) error {
	req, err := http.NewRequest(http.MethodPost, n.cfg.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := n.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("webhook: unexpected status %d", resp.StatusCode)
	}
	return nil
}
