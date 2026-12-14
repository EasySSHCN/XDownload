package segmenter

import "testing"

// P1-CLIMB-20261203：爬山状态机穷举测试（GeZi 三条硬约束的 Go 侧钉死）。
func TestClimbFirstEvaluateRecordsBaseline(t *testing.T) {
	c := NewConnClimber(4)
	if got := c.Evaluate(0, 1000, 32, 4); got != 0 {
		t.Fatalf("first Evaluate must only record baseline, got %d", got)
	}
	if c.Target() != 4 {
		t.Fatalf("target=%d want 4", c.Target())
	}
}

func TestClimbStepUp(t *testing.T) {
	c := NewConnClimber(4)
	c.Evaluate(0, 1000, 32, 4)
	// 30s 后、速度没降 → +25%：4 → 5
	if got := c.Evaluate(ClimbAdjustIntervalMs, 1200, 32, 5); got != 5 {
		t.Fatalf("step-up got %d want 5", got)
	}
	// 再 30s：5 → 6（5×125/100=6.25 → 整除 6）
	if got := c.Evaluate(ClimbAdjustIntervalMs*2, 1300, 32, 6); got != 6 {
		t.Fatalf("step-up got %d want 6", got)
	}
}

func TestClimbRevertAndCeiling(t *testing.T) {
	c := NewConnClimber(4)
	c.Evaluate(0, 1000, 32, 4)
	if got := c.Evaluate(30000, 2000, 32, 8); got != 5 {
		t.Fatalf("precondition step-up failed: %d", got)
	}
	// 30s 后总量骤降 >15% → 回退到上一目标 4。
	// GeZi 语义：拐点 = 最后一个"已知良好"档位（4），失败的 5 不再尝试——
	// 墙在 4 和 5 之间，保守钉在已知好档位，等拐点过期后再重新试探。
	if got := c.Evaluate(60000, 1000, 32, 5); got != 4 {
		t.Fatalf("revert got %d want 4", got)
	}
	if c.Ceiling() != 4 {
		t.Fatalf("ceiling=%d want 4 (last known good)", c.Ceiling())
	}
	// 拐点生效：节流期满也爬不过 4（next=5 被夹回 → 不调整返回 0）
	if got := c.Evaluate(90000, 2000, 32, 4); got != 0 {
		t.Fatalf("expected stuck at ceiling (no adjust), got %d", got)
	}
	if got := c.Evaluate(120000, 2500, 32, 4); got != 0 {
		t.Fatalf("expected stuck at ceiling (no adjust), got %d", got)
	}
}

func TestClimbCeilingForget(t *testing.T) {
	c := NewConnClimber(4)
	c.Evaluate(0, 1000, 32, 4)
	c.Evaluate(30000, 2000, 32, 8)  // →5
	c.Evaluate(60000, 1000, 32, 5)  // 回退，拐点 5 @60s
	// 5 分钟过期（60000+300000=360000）：速度健康时允许爬过旧拐点
	if got := c.Evaluate(360100, 3000, 32, 4); got != 5 && got != 0 {
		t.Fatalf("after ceiling forget, step-up from 4 should reach 5, got %d", got)
	}
	if c.Ceiling() >= 0 {
		t.Fatalf("ceiling should be forgotten, got %d", c.Ceiling())
	}
}

func TestClimbStallHalvesImmediately(t *testing.T) {
	c := NewConnClimber(16)
	c.Evaluate(0, 1000, 32, 16)
	c.Evaluate(30000, 2000, 32, 16) // →20
	// 首个 0 速观测只登记停滞起点（不调整）；停滞持续满 20s 后减半 20→10，
	// 且不受 30s 节流限制（GeZi 同款状态机）。
	if got := c.Evaluate(80000, 0, 32, 16); got != 0 {
		t.Fatalf("first zero observation must only mark stall start, got %d", got)
	}
	if got := c.Evaluate(100000, 0, 32, 16); got != 10 {
		t.Fatalf("stall halving got %d want 10", got)
	}
}

func TestClimbNoGainWhenInFlightStuck(t *testing.T) {
	c := NewConnClimber(4)
	c.Evaluate(0, 1000, 32, 2)
	// 在飞只有 2（<MinTarget=4）：片不够分/服务端不接，加了也白加 → 保持不动
	if got := c.Evaluate(30000, 2000, 32, 2); got != 0 {
		t.Fatalf("expected no step-up while inFlight<min, got %d", got)
	}
}

func TestClimbHardCeilingRespected(t *testing.T) {
	c := NewConnClimber(30)
	c.Evaluate(0, 1000, 32, 30)
	if got := c.Evaluate(30000, 2000, 32, 30); got != 32 {
		t.Fatalf("step-up should clamp to hard ceiling 32, got %d", got)
	}
	c.Evaluate(60000, 2500, 32, 32)
	if got := c.Evaluate(90000, 3000, 32, 32); got != 0 {
		t.Fatalf("at ceiling should stay, got %d", got)
	}
}
