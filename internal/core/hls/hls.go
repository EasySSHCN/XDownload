// Package hls implements a pure-Go HLS/M3U8 download engine (R-20261205-007,
// 对照档案 G-03): playlist parsing (master/media), AES-128-CBC segment
// decryption, concurrent segment fetching with retry, and binary
// concatenation of TS segments or fMP4 (init + fragments) into a single
// output file.
//
// 零 GPL 引擎引入（N_m3u8DL-RE/FFmpeg 禁用），纯标准库实现；
// SAMPLE-AES 明确不支持（解析期即报错）；
// 直播流（无 #EXT-X-ENDLIST）录制上限 LiveMaxDuration（默认 30 分钟）。
package hls

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// 引擎常量（R-20261205-007 规格）。
const (
	// DefaultConcurrency 分片并发下载数。
	DefaultConcurrency = 4
	// MaxRetries 单分片下载失败后的指数退避重试次数（不含首次）。
	MaxRetries = 3
	// LiveMaxDuration 直播流（无 ENDLIST）录制上限，超时截断正常收尾。
	LiveMaxDuration = 30 * time.Minute
)

// ErrLiveCapped 直播录制达到时长上限（正常收尾，非失败：调度层映射为 done）。
var ErrLiveCapped = errors.New("直播录制达到 30 分钟上限，已截断收尾")

// Options controls a Download run.
type Options struct {
	// Client 复用的 HTTP 客户端（分片/key/清单同源复用）；nil 用内置默认。
	Client *http.Client
	// Concurrency 分片并发（默认 DefaultConcurrency=4）。
	Concurrency int
	// Retries 单分片重试次数（默认 MaxRetries=3，指数退避）。
	Retries int
	// LiveCap 直播录制上限（0=默认 30 分钟；<0=不限，仅测试用）。
	LiveCap time.Duration
	// OnProgress 进度回调：done/total = 已写盘片数/已知名片数（片粒度计数，
	// 仅作参考）；bytesDone = 已拼接落盘字节累计（计数点=writer 写出与恢复
	// 重放，含 fMP4 init 段，恒等于输出文件实际大小），bytesTotal = 累计已知
	// 分片字节（BYTERANGE 前置已知 + 已落盘实际字节；无前置尺寸信息的清单
	// 运行期等于 bytesDone，收尾回调两者恒等且等于拼接总长，即 integrity
	// 校验尺寸口径）。回调在引擎内部 goroutine 调用，调用方自行保证并发安全。
	OnProgress func(done, total int, bytesDone, bytesTotal int64)
	// TempDir 分片临时目录（默认 TempDirFor(dst)）。
	TempDir string
	// Header 任务级自定义 HTTP 请求头（R-20261207-009：防盗链 UA/Referer 等，
	// 叠加到 playlist/key/init/分片全部请求）。nil/空 = 零行为（缺省 UA 仍为
	// hlsUA，请求头与历史版本一致）。Range 分片控制头后置设置优先不被覆盖；
	// 任务头携带 User-Agent 时覆盖引擎默认 UA。
	Header map[string]string
	// FirstPlaylist 调度层 ProbeLive 已取得的清单（点播：直接复用，避免二次
	// GET 消耗单次签名清单；REVIEW-FIX-20261211）。nil = 引擎自行拉取。
	FirstPlaylist *Media
}

// TempDirFor 返回目标文件对应的分片临时目录（调度层 Remove 清理与引擎默认值
// 保持同一推导，避免两处字面量漂移）。
func TempDirFor(dst string) string { return dst + ".hlsparts" }

// IsM3U8URI 判定 URI 是否应按 HLS 任务处理：http(s)/file 协议且路径以
// .m3u8 结尾（忽略 query/fragment）。磁力/BT/其他协议一律 false。
// 仅做字符串级判定，无网络请求（网络层探测见 ProbeIsM3U8）。
func IsM3U8URI(uri string) bool {
	u, err := url.Parse(strings.TrimSpace(uri))
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "file":
	default:
		return false
	}
	name := u.Path
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	return strings.HasSuffix(strings.ToLower(name), ".m3u8")
}

// ProbeIsM3U8 轻量 GET 探测：Content-Type 含 mpegurl 族（application/vnd.apple.mpegurl、
// application/x-mpegurl、audio/mpegurl）即视为 HLS 清单。
// 仅 http(s)；磁力/BT/file:// 恒 false。探测失败/无 Content-Type → false
// （按普通 HTTP 任务处理）。默认客户端 3s 超时，探测不阻塞任务创建体验。
func ProbeIsM3U8(ctx context.Context, uri string, client *http.Client) bool {
	return ProbeIsM3U8Headers(ctx, uri, client, nil)
}

// ProbeIsM3U8Headers 同 ProbeIsM3U8，但探测请求携带任务级自定义头
// （R-20261207-009：防盗链站点的清单识别探测同样需要 Referer/UA）。
// headers 为 nil/空时零行为（缺省 UA 仍为 XDownload/1.4）。
func ProbeIsM3U8Headers(ctx context.Context, uri string, client *http.Client, headers map[string]string) bool {
	isM3U8, _ := ProbeContentTypeHeaders(ctx, uri, client, headers)
	return isM3U8
}

// ProbeContentTypeHeaders 是 ProbeIsM3U8Headers 的「一次请求双结果」形态（H-04）：
// 同一次轻量 GET 同时返回「是否 HLS 清单」与原始 Content-Type，让调用方在
// **不增加任何探测请求、不改变超时口径**的前提下多识别一类清单
// （Metalink 4 的 application/metalink4+xml，见 internal/core/metalink）。
// isM3U8 判定口径与 ProbeIsM3U8Headers 逐字一致；contentType 为响应头原文
// （探测失败/无该头时为空串，调用方据此自行判定 MetaLink content-type）。
func ProbeContentTypeHeaders(ctx context.Context, uri string, client *http.Client, headers map[string]string) (bool, string) {
	u, err := url.Parse(strings.TrimSpace(uri))
	if err != nil {
		return false, ""
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	default:
		return false, ""
	}
	if client == nil {
		client = &http.Client{Timeout: 3 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, uri, nil)
	if err != nil {
		return false, ""
	}
	applyTaskHeaders(req.Header, headers)
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", hlsUA)
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, ""
	}
	defer resp.Body.Close()
	raw := resp.Header.Get("Content-Type")
	return strings.Contains(strings.ToLower(raw), "mpegurl"), raw
}

// OutputName 推导 HLS 任务输出文件名（拼接产物是媒体流而非清单本身）：
//   - out 显式给定 → 原样保留（用户意图优先）；
//   - 否则取 playlist URL 路径末段（去 query）：.m3u8 → .ts；无扩展名 → +.ts；
//   - 推导不出（根路径等）→ "stream.ts"。
//
// 调度层与 rpc 冲突检查共用本函数，保证目标路径推导一致。
func OutputName(uri, out string) string {
	if strings.TrimSpace(out) != "" {
		return out
	}
	name := "stream.ts"
	if u, err := url.Parse(strings.TrimSpace(uri)); err == nil && u.Path != "" {
		if base := u.Path[strings.LastIndexByte(u.Path, '/')+1:]; base != "" {
			name = base
		}
	}
	low := strings.ToLower(name)
	if strings.HasSuffix(low, ".m3u8") {
		return name[:len(name)-5] + ".ts"
	}
	if !strings.Contains(low, ".") {
		return name + ".ts"
	}
	return name
}
