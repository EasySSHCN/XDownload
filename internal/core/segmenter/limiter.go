// limiter.go — R-20261129-009: rate-limit injection point for Download.
// Kept as a separate small file so segmenter.go's main loop stays intact
// (parallel-agent constraint): only a variadic option and one body-wrap line.
package segmenter

import (
	"net/http"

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
	// headers 任务级自定义 HTTP 请求头（R-20261207-009：aria2 addUri options
	// user-agent/referer/header 注入链）。nil/空 = 零行为（请求头与历史版本一致）。
	// 注入点在 runSeg 请求构造处：先设任务头再设 Range/If-Range——
	// 引擎控制头（Range/If-Range）优先不被任务头覆盖。
	headers map[string]string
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

// WithHeaders 注入任务级自定义 HTTP 请求头（R-20261207-009）：
// 每个分片 GET 请求先叠加这些头，再由引擎设置 Range/If-Range——
// 引擎控制头优先（任务头中同名键被覆盖）。nil/空 map = 零行为。
func WithHeaders(h map[string]string) DownloadOption {
	return func(o *downloadOpts) { o.headers = h }
}

// ApplyTaskHeaders 把任务级自定义头叠加到请求（R-20261207-009 唯一注入点）。
// 经 http.Header.Set 落键，键名按 MIME 规范 canonical 化（大小写不敏感）；
// 调用方在此之后设置引擎控制头（Range/If-Range）即天然优先。
// task 为 nil/空时零开销直返（历史请求头零差异）。
//
// 导出供同链路的其他请求点复用（rpc 配额预估探测、scheduler 坏块修复请求）——
// 终审修正：此前同一循环在 rpc / scheduler 各有一份拷贝。
func ApplyTaskHeaders(h http.Header, task map[string]string) {
	for k, v := range task {
		if k == "" {
			continue
		}
		h.Set(k, v)
	}
}
