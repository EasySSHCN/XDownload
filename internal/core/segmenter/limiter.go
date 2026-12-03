// limiter.go — R-20261129-009: rate-limit injection point for Download.
// Kept as a separate small file so segmenter.go's main loop stays intact
// (parallel-agent constraint): only a variadic option and one body-wrap line.
package segmenter

import (
	"github.com/xdownload/xdownload/internal/core/integrity"
	"github.com/xdownload/xdownload/internal/core/limit"
	"github.com/xdownload/xdownload/internal/core/multiuri"
)

// downloadOpts carries optional Download behaviours (zero value = defaults).
type downloadOpts struct {
	limiter  *limit.Down        // R-20261129-009: rate-limit injection
	pool     *multiuri.Pool     // R-20261129-011: multi-source dispatcher (nil = single-source)
	tracker  *integrity.Tracker // R-20261129-012: block-hash tracker on the write path
	connHub  *ConnHub           // CONNS-20261202: per-second connection snapshot sink
	maxConns int                // P1-CLIMB-20261203: 并发硬上限（0 = MaxConns 默认）
}

// DownloadOption mutates optional Download settings.
type DownloadOption func(*downloadOpts)

// WithLimiter injects a combined (global+task) download limiter; the
// per-connection response bodies are throttled through it. nil/omitted = unlimited.
func WithLimiter(l *limit.Down) DownloadOption {
	return func(o *downloadOpts) { o.limiter = l }
}

// WithBlockTracker feeds every written chunk to a 4MB block-hash tracker
// (P5 INTEGRITY ②). nil/omitted = no block tracking.
func WithBlockTracker(t *integrity.Tracker) DownloadOption {
	return func(o *downloadOpts) { o.tracker = t }
}

// WithPool injects the task's multiuri pool: idle segments bind the best
// parallel-eligible source at dispatch time, per-source EWMA samples and
// failures are reported back, and backup/cooling sources are only used
// through the failover path. nil/omitted = single-source mode on uri.
func WithPool(p *multiuri.Pool) DownloadOption {
	return func(o *downloadOpts) { o.pool = p }
}

// WithConnCeiling 注入并发硬上限（P1-CLIMB-20261203）。爬山器在该上限内
// 小步爬升；0/缺省 = MaxConns（32）。供后续把 config.max_conns_per_task
// 接进引擎（P3 常量单一权威点）。
func WithConnCeiling(n int) DownloadOption {
	return func(o *downloadOpts) { o.maxConns = n }
}
