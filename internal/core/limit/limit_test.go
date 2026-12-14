// R-20261129-009 验收测试：
//  1) 限速 1MB/s 时实测速度稳定在目标 ±10% 内（httptest 大文件流）；
//  2) 0 值 = 不限速（高速直通）；
//  3) 桶突发 ≤512KB。
package limit

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// readAllWith 通过 httptest 流式读取 payload，返回平均字节速率。
// steady=true 时先消耗满桶突发（512KB）做预热，再对剩余部分计时，
// 排除首桶免等待带来的瞬时超速（毛刺），测的是稳态速率。
func readAllWith(t *testing.T, d *Down, payload []byte, steady bool) float64 {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write(payload)
	}))
	defer srv.Close()
	resp, err := srv.Client().Get(srv.URL)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	body := d.WrapReader(context.Background(), resp.Body)
	if steady && d != nil {
		warm := int64(MaxBurst)
		if int64(len(payload)) <= warm {
			warm = int64(len(payload)) / 2
		}
		if _, err := io.CopyN(io.Discard, body, warm); err != nil {
			t.Fatalf("warmup: %v", err)
		}
	}
	start := time.Now()
	n, err := io.Copy(io.Discard, body)
	if err != nil {
		t.Fatalf("copy: %v", err)
	}
	elapsed := time.Since(start)
	if elapsed <= 0 {
		elapsed = time.Millisecond
	}
	return float64(n) / elapsed.Seconds()
}

func TestRateLimitedAt1MBps(t *testing.T) {
	const target = 1 << 20            // 1 MB/s
	payload := make([]byte, 8<<20)    // 8MB → 预热满桶后稳态 ~7.5s
	d := NewDown(target/1024, 0)
	got := readAllWith(t, d, payload, true)
	t.Logf("measured rate: %.0f B/s (target %d)", got, target)
	if got < target*0.9 || got > target*1.1 {
		t.Fatalf("rate out of ±10%%: got %.0f, want ~%d", got, target)
	}
}

func TestUnlimitedWhenZero(t *testing.T) {
	payload := make([]byte, 8<<20)
	got := readAllWith(t, nil, payload, false) // nil Down = unlimited passthrough
	if got < 20<<20 {                   // 本地回环应远高于 20MB/s
		t.Fatalf("unlimited path too slow: %.0f B/s", got)
	}
	d := NewDown(0, 0) // 0 值配置同样不限速
	start := time.Now()
	readAllWith(t, d, payload, false)
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("zero-config not unlimited: took %v", took)
	}
}

func TestBurstCap512KB(t *testing.T) {
	lim := NewLimiter(4 << 20) // 4MB/s
	if lim.Burst() != MaxBurst {
		t.Fatalf("expected burst capped to %d, got %d", MaxBurst, lim.Burst())
	}
	small := NewLimiter(64 << 10)
	if small.Burst() != 64<<10 {
		t.Fatalf("small limiter burst should equal its rate, got %d", small.Burst())
	}
}

func TestTaskLimitApplies(t *testing.T) {
	const target = 1 << 20
	payload := make([]byte, 6<<20)
	// global 不限速 + task 1MB/s → 仍应 ~1MB/s（预热后稳态）
	d := NewDown(0, target/1024)
	got := readAllWith(t, d, payload, true)
	if got < target*0.9 || got > target*1.1 {
		t.Fatalf("task-only limit out of ±10%%: got %.0f, want ~%d", got, target)
	}
}
