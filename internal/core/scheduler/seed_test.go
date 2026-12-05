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
