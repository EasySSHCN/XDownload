package segmenter

import (
	"math/rand"
	"testing"
	"time"
)

// P1-MEDIAN-20261203：判慢与防风暴纯函数测试（含 GeZi 教训场景复现）。

func TestIsSlowWindow(t *testing.T) {
	// 1 快 3 慢（65MB/s vs 0.66MB/s）：均值 16.7MB/s，10% 线 1.67MB/s
	mean := 16.7e6
	if !isSlowWindow(0.66e6, mean) {
		t.Fatal("明显掉队的慢连接必须判慢（负载集中）")
	}
	if isSlowWindow(65e6, mean) {
		t.Fatal("快连接绝不能判慢")
	}
	// GeZi 747 次重连风暴场景：全员均匀 13.5KB/s（服务端整体供给低）
	uniform := 13.5 * 1024
	if isSlowWindow(uniform, uniform) {
		t.Fatal("全员均匀变慢时谁也不该判慢（防风暴）")
	}
	// 死亡底线：0.5KB/s 恒判慢，无论同伴多慢
	if !isSlowWindow(500, 100) {
		t.Fatal("死亡底线之下的连接必须判慢")
	}
	// 底线之上但显著掉队（5KB/s vs 均值 1MB/s，相对线 102KB/s）→ 判慢
	if !isSlowWindow(5<<10, 1<<20) {
		t.Fatal("相对线之下的掉队连接必须判慢")
	}
	// 相对线之上（200KB/s vs 均值 1MB/s）→ 不判慢
	if isSlowWindow(200<<10, 1<<20) {
		t.Fatal("相对线之上的连接不应判慢")
	}
	// 0 速不算慢（刚建连/退避中，另有超时兜底）
	if isSlowWindow(0, 1e6) {
		t.Fatal("0 速窗口不应判慢")
	}
	// 均值不可用时只有死亡底线生效
	if isSlowWindow(1<<20, 0) {
		t.Fatal("无均值时健康速度不应判慢")
	}
	if !isSlowWindow(1<<10, 0) {
		t.Fatal("无均值时死亡底线仍要生效")
	}
}

func TestOverallSuppressed(t *testing.T) {
	// 场景 A（GeZi 整体限速）：全员掉到死亡线下、最快也只有 3KB/s
	// → 没有健康接收者，逐出徒劳 → 抑制
	if !overallSuppressed(4, 4, 3<<10) {
		t.Fatal("供给枯竭（最快 <64KB/s）必须抑制逐出")
	}
	// 场景 B（合法拓扑）：1 快 3 慢，多数慢但快连接健康
	// → 不抑制，逐出正是主战场
	if overallSuppressed(3, 4, 65e6) {
		t.Fatal("存在健康接收者时不得抑制逐出")
	}
	// 少数慢：不触发
	if overallSuppressed(1, 4, 3<<10) {
		t.Fatal("1/4 慢不应触发抑制")
	}
	// 样本不足：不判定
	if overallSuppressed(4, 3, 3<<10) {
		t.Fatal("样本 <4 不判定")
	}
	// 多数慢但最快者刚过底线（100KB/s ≥ 64KB/s）：仍视为有接收者，不抑制
	if overallSuppressed(3, 4, 100<<10) {
		t.Fatal("最快连接过 64KB/s 底线即视为健康接收者")
	}
}

func TestEvictGovernorCapsStorm(t *testing.T) {
	g := &evictGovernor{}
	base := time.Now()
	allowed := 0
	for i := 0; i < 20; i++ {
		if g.allow(base.Add(time.Duration(i)*100*time.Millisecond)) {
			allowed++
		}
	}
	if allowed != EvictWindowCap {
		t.Fatalf("10s 窗口内应最多放行 %d 次逐出，实际 %d", EvictWindowCap, allowed)
	}
	// 窗口滑过后配额恢复
	if !g.allow(base.Add(EvictWindowDur + time.Second)) {
		t.Fatal("窗口滑过应恢复配额")
	}
}

// TestIsSlowWindowPrecision：快模式连接在任何混合分布下都绝不被判慢
// （精度不变量——防"批量误杀"回归）。
func TestIsSlowWindowPrecision(t *testing.T) {
	rnd := rand.New(rand.NewSource(20261203))
	for round := 0; round < 200; round++ {
		n := 8 + rnd.Intn(24)
		speeds := make([]float64, n)
		isSlowMode := make([]bool, n)
		for i := range speeds {
			if rnd.Intn(5) == 0 {
				speeds[i] = float64(10 + rnd.Intn(20)) * 1e3 // 10~30KB/s 少数慢
				isSlowMode[i] = true
			} else {
				speeds[i] = float64(10+rnd.Intn(10)) * 1e5 // 1~2MB/s 主流快
			}
		}
		var sum float64
		for _, v := range speeds {
			sum += v
		}
		mean := sum / float64(n)
		slowCount := 0
		for i, v := range speeds {
			if isSlowWindow(v, mean) {
				slowCount++
				if !isSlowMode[i] {
					t.Fatalf("round %d: 快模式连接(%0.fKB/s, mean=%0.fKB/s)被误判慢",
						round, v/1e3, mean/1e3)
				}
			}
		}
		_ = slowCount
	}
}

// TestIsSlowWindowUniformCalm：均匀分布（全员同量级）下判慢数必须为 0
// （防风暴不变量——GeZi 747 次重连风暴的原始形态）。
func TestIsSlowWindowUniformCalm(t *testing.T) {
	rnd := rand.New(rand.NewSource(20261204))
	for round := 0; round < 200; round++ {
		n := 8 + rnd.Intn(24)
		base := float64(500+rnd.Intn(500)) * 1e3 // 0.5~1MB/s 基线
		speeds := make([]float64, n)
		for i := range speeds {
			speeds[i] = base * (0.8 + rnd.Float64()*0.4) // ±20% 抖动
		}
		var sum float64
		for _, v := range speeds {
			sum += v
		}
		mean := sum / float64(n)
		for i, v := range speeds {
			if isSlowWindow(v, mean) {
				t.Fatalf("round %d: 均匀分布下 conn %d(%0.fKB/s, mean=%0.fKB/s)被判慢——防风暴不变量被破坏",
					round, i, v/1e3, mean/1e3)
			}
		}
	}
}
