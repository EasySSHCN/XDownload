package segmenter

import "time"

// P1-MEDIAN-20261203：慢连接逐出的防风暴三件（对照 GeZi 实测教训的 Go 综合）。
//
// 与 GeZi 的差异说明（重要，别"照抄回去"）：
// GeZi 的中位数判慢线解决的是"这条慢连接值不值得断开重连"；XDownload 的
// 逐出目的是"把剩余负载集中到快源"（1 快 3 慢拓扑里 3 条慢恰恰是该逐出的
// 多数）——直接移植中位数规则会让多数派永远逃过逐出，负载集中失效。
// 因此判慢主判据保留"均值相对"（v < 均值 × evictRatio），再叠加 GeZi
// 真正的反风暴件：
//  ① 死亡底线 DeathFloorBps：低于它的连接不管同伴多慢都逐出
//     （正常 CDN 单连接最低也有 40~80KB/s，掉到 4KB 只能是落了坏节点）；
//  ② 整体供给枯竭抑制 overallSuppressed：慢数 × 2 ≥ 样本数 且 最快连接
//     也低于 FastSupplyFloorBps → 判"服务端整体供给低"，抑制逐出；
//  ③ 逐出节流 evictGovernor：滚动 EvictWindowDur 内最多 EvictWindowCap 次
//     逐出（逐出 = 区间重新派发），防连环处决。
//
// 均匀整体变慢的场景（GeZi 747 次重连风暴的原始形态）：全员 v ≈ mean →
// 没人低于 mean×10% → 无人判慢 → 无风暴；死亡底线误伤全体时由 ② 兜住。

// DeathFloorBps 死亡底线：低于此速度的连接视为坏节点。
const DeathFloorBps = 4 << 10 // 4 KB/s

// OverallSlowMinSamples 整体限速判定所需最小样本数（<4 不判定也不抑制）。
const OverallSlowMinSamples = 4

// OverallSlowEndgameConns 收尾期豁免阈值：在飞连接 ≤ 此数时不做整体抑制
// （收尾就该加速清理剩余尾巴，GeZi 同款豁免）。
const OverallSlowEndgameConns = 3

// FastSupplyFloorBps "健康接收者"底线：最快的在飞连接低于此速度时，
// 说明服务端对该 IP 的整体供给已经枯竭——逐出换不来更快的服务
// （GeZi OverallSlowGate 的场景），此时抑制逐出避免无意义空转。
// 反之只要存在健康接收者，把掉队连接的剩余区间集中给它就是纯收益
// （XDownload 的逐出 = 区间重派给在飞 worker，无重连成本）。
const FastSupplyFloorBps = 64 << 10 // 64 KB/s

// EvictWindowDur 逐出节流滚动窗口。
const EvictWindowDur = 10 * time.Second

// EvictWindowCap 滚动窗口内最大逐出次数。
const EvictWindowCap = 4

// isSlowWindow 纯函数：单个连接本轮窗口速度是否判慢。
//   - 相对判据：v < 均值 × evictRatio（负载集中：显著掉队的才逐出）；
//   - 死亡底线：v < DeathFloorBps 恒判慢（坏节点，换连接大概率更好）。
//     批量误伤时由 overallSuppressed 兜住，不产生风暴。
func isSlowWindow(v, mean float64) bool {
	if v <= 0 {
		return false // 0 速窗口不算"慢"（连接可能刚建连/在退避，另有超时兜底）
	}
	if v < DeathFloorBps {
		return true
	}
	return mean > 0 && v < mean*evictRatio
}

// overallSuppressed 纯函数：本轮是否应抑制逐出。
// 同时满足：① 慢连接数 × 2 ≥ 样本数（多数掉队）；② 样本 ≥ OverallSlowMinSamples；
// ③ 最快连接也低于 FastSupplyFloorBps（没有健康接收者，逐出徒劳）。
// 1快3慢这类"多数慢但存在健康接收者"的合法拓扑不抑制——那正是逐出的主战场。
func overallSuppressed(slowCount, nSamples int, fastestBps float64) bool {
	if nSamples < OverallSlowMinSamples || slowCount*2 < nSamples {
		return false
	}
	return fastestBps < FastSupplyFloorBps
}

// evictGovernor 逐出节流器（每次 Download 一个实例，绝不跨任务共享——
// 任务间拓扑无关，共享会让一个任务的限额吃掉另一个的逐出配额）。
type evictGovernor struct {
	times []time.Time
}

// allow 记录并判定本次逐出是否放行；超窗的旧记录先丢弃。
// 被拒绝时调用方应把该连接的 streak 回退 1（下个 tick 再试，不丢失判慢状态）。
func (g *evictGovernor) allow(now time.Time) bool {
	keep := g.times[:0]
	for _, t := range g.times {
		if now.Sub(t) < EvictWindowDur {
			keep = append(keep, t)
		}
	}
	g.times = keep
	if len(g.times) >= EvictWindowCap {
		return false
	}
	g.times = append(g.times, now)
	return true
}
