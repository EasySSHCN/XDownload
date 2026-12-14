package segmenter

// P1-CLIMB-20261203：连接数爬山控制器（对照 GeZi ConnectionClimber 的实测模型）。
//
// 并发上限不能用静态公式拍死：在"服务端还肯给"的区间里加连接是线性有效的；
// 一旦撞到服务端单 IP 配额墙，继续堆连接只会因 NAT 会话表/路由队列溢出而
// 变慢。正确做法是爬山：小步加、看总量涨不涨、不涨就退回拐点并记住。
//
// 三条硬约束（GeZi 实测沉淀）：
//  ① 每 ClimbAdjustIntervalMs 最多调一次，绝不允许来回抖；
//  ② 只有"加完 N 路总量反而降 ClimbRevertDropPct% 以上"才判定加错、回退；
//  ③ 记住拐点（ceiling），后续不再越过它；拐点带 5 分钟过期——
//     CDN 抖一下就永久钉死在低位是"最坏的自伤"，要能跟服务端策略变化。
//
// 与 GeZi 的差异：其模型从用户天花板起步向下收缩；XDownload 从低并发
// 起步向上爬（默认 4 → 目标 ≤32），首次 Evaluate 只记基线不跳变。
//
// 纯计算、无 I/O、无计时器——时间由调用方以 nowMs 传入，可穷举单测。

// ClimbAdjustIntervalMs 两次调整的最小间隔。
const ClimbAdjustIntervalMs = 30000

// ClimbStepUpPercent 每次上调的比例（一次加得够看出来、又不至于跳太多）。
const ClimbStepUpPercent = 25

// ClimbRevertDropPct 判定"加错了"的容许下降比例。
const ClimbRevertDropPct = 15

// ClimbStallResetMs 总速度连续为 0 视为彻底停滞，允许立刻减半（不受节流限制）。
const ClimbStallResetMs = 20000

// ClimbMinTarget 爬坡下限。XDownload 上限 32（GeZi 4096 量级），下限相应取 4。
const ClimbMinTarget = 4

// ClimbCeilingForgetMs 拐点记忆有效期。
const ClimbCeilingForgetMs = 300000

// ConnClimber 连接数爬山状态机。零值不可用，用 NewConnClimber 构造。
type ConnClimber struct {
	lastAdjustMs int64
	lastTotalBps int64
	lastTarget   int
	target       int
	ceiling      int // 已探明的拐点（在这里加连接反而变慢）
	ceilingSetMs int64
	stallSinceMs int64
}

// NewConnClimber 以 startTarget 为起点（≤0 表示等首次 Evaluate 再定）。
func NewConnClimber(startTarget int) *ConnClimber {
	c := &ConnClimber{ceiling: -1, lastAdjustMs: -1, stallSinceMs: -1}
	if startTarget > 0 {
		c.target = startTarget
	}
	return c
}

// Target 当前建议的目标并发数（0 = 尚未开始爬）。
func (c *ConnClimber) Target() int { return c.target }

// Ceiling 已探明的拐点；-1 = 尚未探明。
func (c *ConnClimber) Ceiling() int { return c.ceiling }

// Reset 重置到未爬坡状态（换任务/用户改并发上限时调用）。
func (c *ConnClimber) Reset(startTarget int) {
	*c = ConnClimber{ceiling: -1, lastAdjustMs: -1, stallSinceMs: -1}
	if startTarget > 0 {
		c.target = startTarget
	}
}

// Evaluate 喂一次观测，返回新的目标并发数（<=0 表示这次不调整，沿用原值）。
//   - nowMs：当前毫秒时间（调用方注入，便于测试）；
//   - totalBps：当前总速度（字节/秒，所有在飞连接窗口速度之和）；
//   - hardCeiling：硬上限（用户/配置天花板），任何情况下不超过它；
//   - inFlight：当前在飞连接数（判断"加了到底有没有真的开出来"）。
func (c *ConnClimber) Evaluate(nowMs, totalBps int64, hardCeiling, inFlight int) int {
	if hardCeiling < ClimbMinTarget {
		hardCeiling = ClimbMinTarget
	}

	// 拐点过期（仅非停滞状态下遗忘，GeZi 同款守卫）：
	// CDN 抖一下就永久钉死在低位是最坏的自伤，5 分钟没人提起就忘掉重新试探。
	if c.stallSinceMs < 0 {
		if c.ceiling >= 0 && c.ceilingSetMs >= 0 && nowMs-c.ceilingSetMs >= ClimbCeilingForgetMs {
			c.ceiling = -1
			c.ceilingSetMs = -1
		}
	}

	// 首次进入：只记基线，本轮回初值、不判涨跌。
	if c.lastAdjustMs < 0 {
		if c.target <= 0 {
			c.target = hardCeiling
		}
		if c.target > hardCeiling {
			c.target = hardCeiling
		}
		c.lastAdjustMs = nowMs
		c.lastTotalBps = totalBps
		return 0 // XDownload 变体：起步不跳变
	}

	// 停滞检测：总速度连续 20s 为 0 → 当前这堆连接已全废，
	// 立刻减半重开（不受 30s 节流限制）。
	if totalBps <= 0 {
		if c.stallSinceMs < 0 {
			c.stallSinceMs = nowMs
		} else if nowMs-c.stallSinceMs >= ClimbStallResetMs && inFlight > 0 {
			c.stallSinceMs = nowMs
			c.lastAdjustMs = nowMs
			c.lastTotalBps = 0
			half := c.target / 2
			if half < ClimbMinTarget {
				half = ClimbMinTarget
			}
			if half > hardCeiling {
				half = hardCeiling
			}
			c.target = half
			return c.target
		}
		return 0
	}
	c.stallSinceMs = -1

	// 30s 节流：没到点就不动。
	if nowMs-c.lastAdjustMs < ClimbAdjustIntervalMs {
		return 0
	}

	prevBps := c.lastTotalBps
	c.lastAdjustMs = nowMs
	c.lastTotalBps = totalBps

	// 上一轮无基准（刚起步/刚停滞过），这一轮只记录不判定。
	if prevBps <= 0 {
		return 0
	}

	// 总速度明显下降 ⇒ 判定上一轮加连接是错的：记拐点并回退。
	// 乘法避免浮点：(prev-now)/prev > 15% ⇔ now*100 < prev*85。
	if totalBps*100 < prevBps*(100-ClimbRevertDropPct) {
		if c.lastTarget > 0 && (c.ceiling < 0 || c.lastTarget < c.ceiling) {
			c.ceiling = c.lastTarget
			c.ceilingSetMs = nowMs
		}
		back := c.lastTarget
		if back <= 0 {
			back = c.target
		}
		if back < ClimbMinTarget {
			back = ClimbMinTarget
		}
		if c.ceiling >= 0 && back > c.ceiling {
			back = c.ceiling
		}
		if back > hardCeiling {
			back = hardCeiling
		}
		c.target = back
		return c.target
	}

	// 总速度没降（含小幅波动与上涨）⇒ 还能吃，小步加。
	// 若"加完了在飞数根本没涨"，瓶颈不在这边（片不够分/服务端不接），保持不动。
	if inFlight > 0 && inFlight < ClimbMinTarget {
		return 0
	}

	next := int(int64(c.target) * (100 + ClimbStepUpPercent) / 100)
	if next > hardCeiling {
		next = hardCeiling
	}
	if c.ceiling >= 0 && next > c.ceiling {
		next = c.ceiling
	}
	if next <= c.target {
		return 0
	}
	c.lastTarget = c.target
	c.target = next
	return c.target
}
