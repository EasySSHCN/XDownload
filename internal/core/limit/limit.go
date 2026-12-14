// Package limit implements the three-tier rate limiting (R-20261129-009):
// global download / per-task download / BT upload, backed by
// golang.org/x/time/rate token buckets. Config values are KB/s; 0 = unlimited.
// Burst capacity is capped at 512KB to keep speed statistics smooth.
package limit

import (
	"context"
	"io"

	"golang.org/x/time/rate"
)

// MaxBurst caps every token bucket so a fresh bucket cannot gulp a big
// chunk instantly and skew per-second speed samples (≤512KB, spec).
const MaxBurst = 512 << 10

// NewLimiter builds a bytes/sec token bucket; bytesPerSec <= 0 → nil (unlimited).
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

// Down combines the global download bucket with one task bucket.
// A nil *Down is a valid unlimited passthrough.
type Down struct {
	global *rate.Limiter
	task   *rate.Limiter
}

// NewDown builds the combined downloader limiter from KB/s config values
// (0 = unlimited). Either side may be unlimited independently.
func NewDown(globalKBPerSec, taskKBPerSec int64) *Down {
	return &Down{
		global: NewLimiter(kbToBytes(globalKBPerSec)),
		task:   NewLimiter(kbToBytes(taskKBPerSec)),
	}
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
	for _, l := range []*rate.Limiter{d.global, d.task} {
		if l == nil {
			continue
		}
		remaining := n
		for remaining > 0 {
			chunk := remaining
			if chunk > l.Burst() {
				chunk = l.Burst()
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
