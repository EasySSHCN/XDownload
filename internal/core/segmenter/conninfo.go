package segmenter

import (
	"math"
	"net/url"
	"sync"
)

// CONNS-20261202（R-20261202-004）：任务详情连接面板的连接级快照。
// HTTP 分片连接与 BT peer 统一为同一行结构，前端单表渲染；
// Score/Level 为服务端健康度评估结论（0-100 分 + 五级徽章）。

// 连接状态（State）：
//   http: connecting / downloading / backoff / banned / idle / done
//   bt:   transferring / connected / stalled
// 健康等级（Level）：good 优 / fine 良 / slow 慢 / idle 闲置 / fail 失败
const (
	StateConnecting   = "connecting"
	StateDownloading  = "downloading"
	StateBackoff      = "backoff"
	StateBanned       = "banned"
	StateIdle         = "idle"
	StateDone         = "done"
	StateTransferring = "transferring"
	StateConnected    = "connected"
	StateStalled      = "stalled"

	LevelGood = "good"
	LevelFine = "fine"
	LevelSlow = "slow"
	LevelIdle = "idle"
	LevelFail = "fail"
)

// ConnInfo 单条连接的详情快照（HTTP 连接与 BT peer 通用）。
type ConnInfo struct {
	Kind      string  `json:"kind"`                // http | bt
	Index     int     `json:"index"`               // 连接序号（http 0-based；bt 恒 -1）
	State     string  `json:"state"`               // 见上方状态字典
	Addr      string  `json:"addr"`                // 远端地址 IP:port（http=真实连接对端；bt=peer 地址）
	Host      string  `json:"host,omitempty"`      // 来源主机（http URL host；bt=客户端标识）
	SourceURL string  `json:"sourceUrl,omitempty"` // http 当前绑定的源 URL（多源调度可见）
	SegID     int64   `json:"segId"`               // http 当前承载分片 ID（-1=空闲）
	DownBPS   float64 `json:"downBps"`             // 实时下行速度 bytes/s
	UpBPS     float64 `json:"upBps"`               // 实时上行速度 bytes/s（http 恒 0）
	BytesDown int64   `json:"bytesDown"`           // 累计下行字节
	BytesUp   int64   `json:"bytesUp"`             // 累计上行字节
	AgeSec    float64 `json:"ageSec"`              // 连接存活秒数
	IdleSec   float64 `json:"idleSec"`             // 距上次收到数据的秒数
	Retries   int     `json:"retries"`             // 本连接累计失败重试次数
	LastErr   string  `json:"lastErr,omitempty"`   // 最近一次失败原因
	Progress  float64 `json:"progress"`            // bt peer 远端完成度 0-1（http 恒 0）
	Score     int     `json:"score"`               // 健康分 0-100
	Level     string  `json:"level"`               // good|fine|slow|idle|fail
}

// ConnHub 承载最新一次连接快照（任务侧持引用，RPC 侧读取；nil 安全）。
type ConnHub struct {
	mu    sync.Mutex
	conns []ConnInfo
}

// Store 覆盖最新快照。
func (h *ConnHub) Store(conns []ConnInfo) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.conns = conns
	h.mu.Unlock()
}

// Latest 返回最新快照（无数据返回 nil）。
func (h *ConnHub) Latest() []ConnInfo {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.conns) == 0 {
		return nil
	}
	out := make([]ConnInfo, len(h.conns))
	copy(out, h.conns)
	return out
}

// WithConnHub 注入连接快照集散点：Download 运行期每秒Store一次最新连接状态。
func WithConnHub(h *ConnHub) DownloadOption {
	return func(o *downloadOpts) { o.connHub = h }
}

// connHealth 评估单条连接健康度（0-100 + 五级）。
// 因子：实时速度（相对任务内最快连接）、累计传输量（对数）、空闲时长、
// 失败重试（当前 backoff/终态 banned 视为失败）、bt 侧叠加远端完成度。
// 该函数纯函数无状态，HTTP 与 BT 快照构建共用。
func connHealth(c *ConnInfo, maxSpeed float64, btPeerProgress bool) (int, string) {
	// 失败态直接判负分：被劣源淘汰 / 重试退避中（带最近错误）
	if c.State == StateBanned || (c.State == StateBackoff && c.Retries > 0) {
		return 12, LevelFail
	}
	score := 15 // 连接建立的基础分
	// ① 速度因子（0-45）：相对本任务最快连接
	if maxSpeed > 0 {
		ratio := c.DownBPS / maxSpeed
		if ratio > 1 {
			ratio = 1
		}
		score += int(math.Round(45 * ratio))
	}
	// ② 传输量因子（0-20）：对数尺度，8MB 封顶
	if c.BytesDown > 0 {
		bf := math.Log2(float64(c.BytesDown)+1) / math.Log2(8*1024*1024)
		if bf > 1 {
			bf = 1
		}
		score += int(math.Round(20 * bf))
	}
	// ③ 新鲜度因子（0-20）：空闲越久越低
	switch {
	case c.IdleSec <= 2:
		score += 20
	case c.IdleSec <= 10:
		score += 20 - int((c.IdleSec-2)/8*12) // 2s→20, 10s→8
	default:
		score += 4
	}
	// ④ bt 远端完成度加成（0-8）：做种越完整越可信
	if btPeerProgress && c.Progress > 0 {
		score += int(math.Round(8 * c.Progress))
	}
	// ⑤ 失败惩罚：历史重试越多越低（每次 -4，封顶 -20）
	if c.Retries > 0 {
		score -= c.Retries * 4
		if score < 25 {
			score = 25
		}
	}
	if score > 100 {
		score = 100
	}
	if score < 0 {
		score = 0
	}
	// 等级：传输中按分数分档；不活跃看闲置/失败
	level := LevelIdle
	switch {
	case c.State == StateDownloading || c.State == StateTransferring:
		switch {
		case score >= 80:
			level = LevelGood
		case score >= 60:
			level = LevelFine
		case score >= 40:
			level = LevelSlow
		}
	case c.State == StateBackoff:
		level = LevelFail
	case c.State == StateConnected || c.State == StateIdle || c.State == StateDone || c.State == StateStalled:
		if score >= 60 {
			level = LevelFine
		} else {
			level = LevelIdle
		}
	}
	// 无任何数据的连接（含 bt stalled）不得高估
	if c.BytesDown == 0 && c.DownBPS == 0 && c.State != StateConnecting {
		if level == LevelGood || level == LevelFine {
			level = LevelIdle
		}
	}
	return score, level
}

// ScoreAll 为整组连接计算健康度（先求组内最快速度作为基准）。
// 导出：BT 侧（internal/core/bt）peer 快照同样经此评估。
func ScoreAll(conns []ConnInfo) {
	max := 0.0
	for i := range conns {
		if conns[i].DownBPS > max {
			max = conns[i].DownBPS
		}
	}
	for i := range conns {
		conns[i].Score, conns[i].Level = connHealth(&conns[i], max, conns[i].Kind == "bt")
	}
}

// SanitizeFloat 把 NaN/Inf 归零：json.Marshal 拒绝非有限浮点（RPCPANIC-20261202
// 实测 NaN 让 getTaskDetail 整个响应凭空消失：200 + 0 字节）。所有进入 ConnInfo
// 的外部浮点（anacrolix 速率等）必须过一遍。
func SanitizeFloat(f float64) float64 {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	return f
}

// urlHost 提取 URL 的 host:port 展示值；解析失败返回截断原串。
func urlHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		if len(raw) > 64 {
			return raw[:64]
		}
		return raw
	}
	return u.Host
}
