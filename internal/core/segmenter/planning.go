package segmenter

// P1-STEAL-20261203：×8 工作窃取切片规划（对照 GeZi ChunkSplitter 的实测结论）。
//
// 旧模型（NewSegments + 二分）：初始 4 大段，worker 数恒等于初始段数，
// 慢连接攥着一整段慢慢啃、其余连接早早空闲却无片可抢——"尾部塌缩"，
// 整个任务的完成时间被最慢的那条连接拖死（GeZi 实测：同文件同并发，
// 静态 32 片 1.00 MB/s vs 4096 片 2.69 MB/s）。
//
// 新模型：片数由"片长覆盖整个文件"自然得出（无反向夹取），
// worker 池与段池解耦（见 Download 内的动态扩容），
// 快连接干完立刻抢下一片，慢的只拖自己手上一片，负载自动均衡。
//
// 窃取深度 8（并发 ×8 = 片数下界系数）是 GeZi 全项目唯一被反复验证过的
// 比例，不要动：深度不足会退化成"每连接一片、干完就闲"。

// MaxRealConcurrency 单文件并发上限的唯一权威定义（与 MaxConns 同源）。
const MaxRealConcurrency = MaxConns

// MaxPartsGuard 元数据护栏：只防病态输入把位图撑爆，不参与调优。
// （100GB + 512 并发算出来是 6400 片，离护栏很远。）
const MaxPartsGuard = 65536

// minSegBySize 三档最小片长。128KB 是硬底线：单片 64KB 在 13KB/s 连接上
// 只要 4.7 秒，而一次 TLS 握手 0.3~0.6 秒——握手开销要吃掉 6~13%，净亏。
func minSegBySize(total int64) int64 {
	switch {
	case total < 8<<20:
		return 512 << 10 // <8MB → 512KB（5MB = 10 片）
	case total < 64<<20:
		return 256 << 10 // 8~64MB → 256KB（64MB = 256 片）
	default:
		return 128 << 10 // ≥64MB → 128KB（能真正吃满并发）
	}
}

// maxSegBySize 分档最大片长：文件越大单片可以越大（总时长久，
// 单片大一点也不显著拖长尾），但必须有上限防"巨片拖死收尾"。
func maxSegBySize(total int64) int64 {
	switch {
	case total < 32<<20:
		return 1 << 20 // <32MB → 1MB
	case total < 256<<20:
		return 2 << 20 // <256MB → 2MB
	case total < 2<<30:
		return 8 << 20 // <2GB → 8MB
	default:
		return 16 << 20 // ≥2GB → 16MB
	}
}

// PlanChunkSize 纯函数：seg = clamp(total/(并发×8), minSeg, maxSeg)。
// 结构上只有"先定片长"，没有反向夹取——片数由覆盖关系算出，
// 护栏只拦病态输入（P0-CLASSIFY 同款纪律：护栏与调优分离）。
func PlanChunkSize(total int64, concurrency int) int64 {
	if total <= 0 {
		return 1
	}
	eff := concurrency
	if eff < 1 {
		eff = 1
	}
	if eff > MaxRealConcurrency {
		eff = MaxRealConcurrency
	}
	seg := total / (int64(eff) * 8)
	if seg < 1 {
		seg = 1
	}
	if lo := minSegBySize(total); seg < lo {
		seg = lo
	}
	if hi := maxSegBySize(total); seg > hi {
		seg = hi
	}
	return seg
}

// NewSegmentsWorkStealing 按 ×8 模型切出首尾相接、完整覆盖 [0,size) 的
// 片列表。纯函数铁律：切片规划绝不能用时钟/随机数——每次重算必须与
// 续传位图逐字节一致，一旦不一致进度全丢（GeZi 用真实事故换来的教训）。
func NewSegmentsWorkStealing(size int64, concurrency int) []Segment {
	if size <= 0 {
		return []Segment{{ID: 0, Start: 0, End: 0, Conn: -1}}
	}
	seg := PlanChunkSize(size, concurrency)
	n := (size + seg - 1) / seg // 片数由覆盖关系自然得出，不做反向夹取
	if n < 1 {
		n = 1
	}
	if n > MaxPartsGuard {
		n = MaxPartsGuard
	}
	// 护栏夹过时按实际片数重推导，保证首尾相接精确覆盖（末片吃余量）。
	finalSeg := (size + n - 1) / n
	if finalSeg < 1 {
		finalSeg = 1
	}
	segs := make([]Segment, 0, n)
	var start int64
	for i := int64(0); i < n; i++ {
		if start >= size {
			break
		}
		end := start + finalSeg - 1
		if end > size-1 {
			end = size - 1
		}
		segs = append(segs, Segment{ID: int64(i), Start: start, End: end, Conn: -1})
		start = end + 1
	}
	return segs
}
