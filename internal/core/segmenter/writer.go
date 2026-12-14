package segmenter

// P1-WMERGE-20261203：写合并器 + 内存背压（对照 GeZi ConcurrentStream.Watcher
// 批量写合并 + ConcurrentPacketBuffer 背压的实测教训）。
//
// 旧写路径：每个连接在全局 mu 内同步 f.WriteAt——所有连接的磁盘写被一把锁
// 串行化；乱序 64KB 小块直接落盘，机械盘上每 4MB 产生几十次寻道。
//
// 新写路径（Download 内三段式）：
//   reader ──有界队列（背压点）──▶ writer goroutine ──排序合并──▶ WriteAt
//   ① 队列容量 = writeQueueCap 个 64KB 包：满时 reader 阻塞 → TCP 窗口收缩
//      → 下载速度自动降到磁盘速度（内存占用上界 = cap × 64KB，防 RSS 爆炸）；
//   ② writer 每批最多 writeBatchMax 包，按文件偏移排序、相邻合并成连续段
//      （拼入 scratch 缓冲）一次写入——减 syscall + HDD 写合并；
//   ③ Done 记账移到写盘成功之后（writer 独占推进）——位图里的 Done 永远
//      只代表"已真正落盘"的字节，崩溃/取消后续传不会 overstate；
//   ④ 写盘失败 = 终局错误（沿用 P0-CLASSIFY），立即取消全部连接。
//
// 逐出竞态安全：包携带绝对偏移，writer 按包独立判定——
//   rel == Done  → 正常落盘并推进 Done；
//   rel >  Done  → 落盘但不推进（空洞留给续传修复，绝不 overstate）；
//   rel <  Done  → 区间已覆盖（逐出重派竞态的迟到包）→ 跳过。
// 每段的包由单一连接按序生产，per-segment 到达序 = 偏移序，不变量自洽。

import "sort"

// writeQueueCap 背压队列容量（包数）。64 × 64KB = 4MB 在飞写内存上界。
var writeQueueCap = 64

// writeBatchMax writer 单批最大包数（批内排序 + 相邻合并）。
var writeBatchMax = 32

// writePkt 一个待落盘数据包。
type writePkt struct {
	segIdx int     // 目标段下标（segs 切片内位置）
	ci     int     // 生产者连接下标（outstanding 记账回扣用）
	off    int64   // 文件绝对偏移
	buf    *[]byte // 池化缓冲（writer 写完负责归还）
	n      int     // 有效字节数
}

// writeRun 合并后的连续写区间：偏移相邻的包序列（拼接后一次 WriteAt）。
type writeRun struct {
	off  int64
	pkts []writePkt
	size int64
}

// mergeRuns 纯函数：按偏移排序并把相邻（off+n == 下一个 off）的包合并成
// 连续写区间。不改写输入切片；run 内 pkts 保持偏移升序。
func mergeRuns(pkts []writePkt) []writeRun {
	if len(pkts) == 0 {
		return nil
	}
	sorted := make([]writePkt, len(pkts))
	copy(sorted, pkts)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].off < sorted[j].off })

	runs := make([]writeRun, 0, len(sorted))
	cur := writeRun{off: sorted[0].off, size: 0}
	expect := sorted[0].off
	for _, p := range sorted {
		if p.off == expect && len(cur.pkts) > 0 {
			cur.pkts = append(cur.pkts, p)
			cur.size += int64(p.n)
		} else {
			if len(cur.pkts) > 0 {
				runs = append(runs, cur)
			}
			cur = writeRun{off: p.off, pkts: []writePkt{p}, size: int64(p.n)}
		}
		expect = p.off + int64(p.n)
	}
	if len(cur.pkts) > 0 {
		runs = append(runs, cur)
	}
	return runs
}
