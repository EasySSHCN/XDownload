package scheduler

import (
	"testing"
	"time"
)

// SEEDCTL-20261205 验收：做种停止判定（真实分享率 = 本会话上行字节/总量）。
// 旧实现误用下载进度（BytesCompleted）当分享率分子，任务完成后恒为 1.0，
// 导致"做种 60 分钟"退化为完成约 30 秒即停；本组用例锁定新语义。
func TestSeedStop(t *testing.T) {
	cases := []struct {
		name        string
		total       int64
		uploaded    int64
		seedRatio   float64
		seedElapsed time.Duration
		seedTimeMin int
		want        bool
	}{
		{"ratio met: uploaded equal total", 1000, 1000, 1.0, time.Second, 60, true},
		{"ratio not met: keep seeding", 1000, 0, 1.0, time.Second, 60, false},
		{"ratio not met: partial upload", 1000, 500, 1.0, time.Second, 60, false},
		{"ratio 0 means stop immediately", 1000, 0, 0, time.Second, 60, true},
		{"time 0 means stop immediately", 1000, 0, 1.0, 0, 0, true},
		{"time budget reached", 1000, 0, 1.0, 61 * time.Minute, 60, true},
		{"unknown total: time-only fallback", 0, 0, 1.0, time.Second, 60, false},
		{"partial ratio 0.5 with half uploaded", 1000, 500, 0.5, time.Second, 60, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := seedStop(c.total, c.uploaded, c.seedRatio, c.seedElapsed, c.seedTimeMin)
			if got != c.want {
				t.Fatalf("seedStop(total=%d, uploaded=%d, ratio=%v, elapsed=%v, maxMin=%d) = %v, want %v",
					c.total, c.uploaded, c.seedRatio, c.seedElapsed, c.seedTimeMin, got, c.want)
			}
		})
	}
}

// REVIEW-P2-20261211：分享率分母必须是"全种子长度"，不能是"选中文件总量"。
// 旧实现把循环里已被选中口径覆盖的 total 直接传进 seedStop —— 10GB 种子只勾
// 100MB 时，上行到 100MB 就算出分享率 1.0，做种提前结束。
func TestSeedRatioBaseUsesFullSeedLength(t *testing.T) {
	const (
		fullSeed   int64 = 10 << 30  // 10GiB 全种子
		selected   int64 = 100 << 20 // 只勾了 100MiB
		uploadedOK int64 = 100 << 20 // 恰好等于选中总量：旧口径会停、新口径不该停
	)
	if got := seedRatioBase(fullSeed, selected); got != fullSeed {
		t.Fatalf("seedRatioBase(全种子=%d, 选中=%d) = %d, want 全种子", fullSeed, selected, got)
	}
	// 分母未知（全种子长度为 0）→ 退回选中总量（与"总量未知按时间兜底"等价）
	if got := seedRatioBase(0, selected); got != selected {
		t.Fatalf("seedRatioBase(0, %d) = %d, want 选中总量", selected, got)
	}
	if got := seedRatioBase(0, 0); got != 0 {
		t.Fatalf("seedRatioBase(0, 0) = %d, want 0", got)
	}

	// 回归断言：上行恰好等于"选中总量"、远小于全种子 → 不得停种（ratio=1.0）
	if shouldStopSeeding(fullSeed, selected, uploadedOK, 1.0, time.Minute, 60) {
		t.Fatalf("分享率虚高回归：上行 %d 只占全种子 %d 的 1%%，ratio=1.0 时不应停种", uploadedOK, fullSeed)
	}
	// 上行达到全种子长度 → 才停
	if !shouldStopSeeding(fullSeed, selected, fullSeed, 1.0, time.Minute, 60) {
		t.Fatal("上行达全种子长度、ratio=1.0 应停种")
	}
	// 对照：若沿用选中口径（错误实现）同一输入会停种——证明这条断言真的有牙
	if !seedStop(selected, uploadedOK, 1.0, time.Minute, 60) {
		t.Fatal("对照口径异常：选中总量做分母时上行=选中总量应判停（说明断言点失效）")
	}
}
