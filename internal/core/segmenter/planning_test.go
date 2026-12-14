package segmenter

import "testing"

// P1-STEAL-20261203：×8 切片规划测试。切片必须纯函数（禁时钟/随机数）、
// 精确覆盖 [0,size)、首尾相接、无反向夹取。
func TestPlanChunkSizeTiers(t *testing.T) {
	cases := []struct {
		total        int64
		conc         int
		want         int64
	}{
		{5 << 20, 4, 512 << 10},        // <8MB → minSeg 512KB（总/32=160KB 被抬到下限）
		{8 << 20, 4, 256 << 10},        // 8MB：minSeg 256KB；总/32=256KB 正好
		{64 << 20, 4, 2 << 20},         // 64MB：总/32=2MB，maxSeg(<256MB)=2MB
		{100 << 20, 4, 2 << 20},        // 100MB：总/32=3.2MB 被压到 maxSeg 2MB
		{1 << 30, 4, 8 << 20},          // 1GB：总/32=32MB 压到 maxSeg 8MB
		{10 << 30, 4, 16 << 20},        // 10GB：总/32=320MB 压到 maxSeg 16MB
		{256 << 20, 32, 1 << 20},       // 256MB×32 并发：总/(32×8)=1MB（未触及 8MB 上限，×8 公式原样生效）
		{1 << 20, 4, 512 << 10},        // 1MB 小文件：片长被抬到 512KB → 单片
		{4 << 20, 0, 512 << 10},        // 非法并发归一
	}
	for i, c := range cases {
		if got := PlanChunkSize(c.total, c.conc); got != c.want {
			t.Fatalf("case %d PlanChunkSize(%dMB,%d)=%dKB want %dKB",
				i, c.total>>20, c.conc, got>>10, c.want>>10)
		}
	}
}

func TestNewSegmentsWorkStealingCoversExactly(t *testing.T) {
	sizes := []int64{1, 1 << 20, 5<<20 + 12345, 8 << 20, 88 << 20, 1 << 30, 100 << 30, (100 << 30) + 777}
	for _, size := range sizes {
		segs := NewSegmentsWorkStealing(size, 4)
		if len(segs) == 0 {
			t.Fatalf("size %d: no segments", size)
		}
		if len(segs) > MaxPartsGuard {
			t.Fatalf("size %d: %d parts exceed guard", size, len(segs))
		}
		var expect int64
		for i, s := range segs {
			if s.ID != int64(i) {
				t.Fatalf("size %d: seg %d has ID %d", size, i, s.ID)
			}
			if s.Start != expect {
				t.Fatalf("size %d: seg %d starts %d want %d (gap/overlap)", size, i, s.Start, expect)
			}
			if s.End < s.Start {
				t.Fatalf("size %d: seg %d inverted range", size, i)
			}
			expect = s.End + 1
		}
		if expect != size {
			t.Fatalf("size %d: coverage ends at %d, want %d (silent tail loss!)", size, expect, size)
		}
	}
}

func TestNewSegmentsWorkStealingDeterministic(t *testing.T) {
	a := NewSegmentsWorkStealing(88<<20, 4)
	b := NewSegmentsWorkStealing(88<<20, 4)
	if len(a) != len(b) {
		t.Fatalf("nondeterministic part count: %d vs %d", len(a), len(b))
	}
	for i := range a {
		if a[i].Start != b[i].Start || a[i].End != b[i].End {
			t.Fatalf("nondeterministic plan at part %d", i)
		}
	}
}

// 88MB（GeZi 教训中的实测样本）在 4 并发下应切出 ~704 片量级：
// 88MB/32 = 2.75MB → 被压到 maxSeg(<256MB)=2MB → n=44。
// 关键断言：n 显著大于并发数（窃取深度 ≥ 8 倍量级），片不再是 4 大段。
func TestNewSegmentsWorkStealingStealDepth(t *testing.T) {
	for _, tc := range []struct {
		size    int64
		minN    int
	}{
		{88 << 20, 32},   // 4 并发 × 8 = 32 片起
		{1 << 30, 32},
	} {
		segs := NewSegmentsWorkStealing(tc.size, 4)
		if len(segs) < tc.minN {
			t.Fatalf("size %dMB: only %d parts, steal depth broken", tc.size>>20, len(segs))
		}
	}
}
