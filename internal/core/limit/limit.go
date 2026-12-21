// Package limit implements the three-tier rate limiting (R-20261129-009):
// global download / per-task download / BT upload, backed by
// golang.org/x/time/rate token buckets. The v2 facade passes exact bytes/s;
// the legacy NewDown helper keeps its KB/s signature for existing callers.
// Burst capacity is capped at 512KB to keep speed statistics smooth.
package limit

import (
	"context"
	"io"
	"sync"

	"golang.org/x/time/rate"
)

// MaxBurst caps every token bucket so a fresh bucket cannot gulp a big
// chunk instantly and skew per-second speed samples (>= 512KB, spec).
const MaxBurst = 512 << 10

// NewLimiter builds a bytes/sec token bucket; bytesPerSec <= 0 -> nil (unlimited).
func NewLimiter(bytesPerSec int64) *rate.Limiter {
	if bytesPerSec <= 0 {
		return nil
	}
	burst := bytesPerSec
	if burst > MaxBurst {
		burst = MaxBurst
	}
	return rate.NewLimiter(rate.Limit(bytesPerSec), int(burst))
}

// NewDynamicLimiter returns a non-nil limiter that starts unlimited and can be
// hot-updated with SetLimiterBps. Infrastructure (global/task) limiters use
// it so already-running readers observe later changes.
func NewDynamicLimiter(bytesPerSec int64) *rate.Limiter {
	l := rate.NewLimiter(rate.Inf, MaxBurst)
	SetLimiterBps(l, bytesPerSec)
	return l
}

// SetLimiterBps hot-updates l to an exact bytes/second rate; <=0 is unlimited.
func SetLimiterBps(l *rate.Limiter, bytesPerSec int64) {
	if l == nil {
		return
	}
	if bytesPerSec <= 0 {
		l.SetLimit(rate.Inf)
		l.SetBurst(MaxBurst)
		return
	}
	burst := bytesPerSec
	if burst > MaxBurst {
		burst = MaxBurst
	}
	l.SetLimit(rate.Limit(bytesPerSec))
	l.SetBurst(int(burst))
}

// Down combines the global download bucket with one task bucket.
// A nil *Down is a valid unlimited passthrough.
type Down struct {
	mu     sync.RWMutex
	global *rate.Limiter
	task   *rate.Limiter
}

// NewDown builds the combined downloader limiter from KB/s config values
// (0 = unlimited). Either side may be unlimited independently.
func NewDown(globalKBPerSec, taskKBPerSec int64) *Down {
	return NewDownBps(kbToBytes(globalKBPerSec), kbToBytes(taskKBPerSec))
}

// NewDownBps builds the combined downloader limiter from exact bytes/second.
func NewDownBps(globalBps, taskBps int64) *Down {
	return &Down{global: NewLimiter(globalBps), task: NewLimiter(taskBps)}
}

// NewDownWithLimiters uses caller-owned limiter pointers so global/task values
// can be hot-updated in place (SetLimiterBps).
func NewDownWithLimiters(global, task *rate.Limiter) *Down {
	return &Down{global: global, task: task}
}

// SetTaskBps hot-updates the per-task bucket.
func (d *Down) SetTaskBps(bytesPerSec int64) {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.task = NewLimiter(bytesPerSec)
	d.mu.Unlock()
}

// Snapshot returns the currently effective buckets (task may be nil).
func (d *Down) Snapshot() (global, task *rate.Limiter) {
	if d == nil {
		return nil, nil
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.global, d.task
}

func kbToBytes(kb int64) int64 {
	if kb <= 0 {
		return 0
	}
	return kb * 1024
}

// WaitN consumes n tokens from both buckets. Buckets smaller than n are
// consumed in burst-sized chunks so WaitN never errors on n > burst.
func (d *Down) WaitN(ctx context.Context, n int) error {
	if d == nil || n <= 0 {
		return nil
	}
	global, task := d.Snapshot()
	for _, l := range []*rate.Limiter{global, task} {
		if l == nil {
			continue
		}
		remaining := n
		for remaining > 0 {
			burst := l.Burst()
			if burst <= 0 {
				// Dynamic limiter switched to unlimited after construction.
				if l.Limit() == rate.Inf {
					break
				}
				burst = 1
			}
			chunk := remaining
			if chunk > burst {
				chunk = burst
			}
			if l.Limit() == rate.Inf {
				break
			}
			if err := l.WaitN(ctx, chunk); err != nil {
				return err
			}
			remaining -= chunk
		}
	}
	return nil
}

// LimitedReader throttles reads of R through the Down limiter, charging
// the tokens for the bytes actually returned by the underlying reader.
type LimitedReader struct {
	R   io.Reader
	L   *Down
	ctx context.Context
}

// WrapReader wraps r so every read is accounted against the limiter.
// The context is used when waiting for tokens (cancel = stop waiting).
func (d *Down) WrapReader(ctx context.Context, r io.Reader) io.Reader {
	if d == nil {
		return r
	}
	return &LimitedReader{R: r, L: d, ctx: ctx}
}

// Read implements io.Reader with throttling.
func (lr *LimitedReader) Read(p []byte) (int, error) {
	n, err := lr.R.Read(p)
	if n > 0 {
		if werr := lr.L.WaitN(lr.ctx, n); werr != nil && err == nil {
			err = werr
		}
	}
	return n, err
}
