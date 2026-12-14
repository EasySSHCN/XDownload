package mcp

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// resolveTimeout 单次探测总预算（建任务前探测不应卡住 Agent）：HEAD + 回退
// GET 两轮合计不超过此时长（context 截止），客户端单请求亦受同一上限约束。
const resolveTimeout = 15 * time.Second

// resolveUA 探测请求 UA（与 internal/rpc quota 估算口径一致）。
const resolveUA = "XDownload/1.3 (+https://xdownload.cn)"

var (
	resolveClientOnce sync.Once
	resolveClient     *http.Client
)

// resolveHTTPClient 返回探测用共享 HTTP 客户端（进程级单例，跟随重定向）。
// 连接池跨 resolve_task 调用复用——此前每次调用新建 Transport 且从不关闭，
// 自建 Transport 的 IdleConnTimeout 为 0，空闲 keep-alive 连接会一直悬挂
// （R-20261207 终审修正：资源释放）。
func resolveHTTPClient() *http.Client {
	resolveClientOnce.Do(func() {
		resolveClient = &http.Client{
			Timeout: resolveTimeout,
			Transport: &http.Transport{
				Proxy:               http.ProxyFromEnvironment,
				DialContext:         (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
				TLSHandshakeTimeout: 10 * time.Second,
				IdleConnTimeout:     30 * time.Second,
			},
		}
	})
	return resolveClient
}

// drainClose 排干小响应体后关闭，让连接回到共享连接池；大响应（服务器无视
// Range 的整文件 200）只读前 512 字节即断开，不拉取正文。
func drainClose(resp *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
	_ = resp.Body.Close()
}

// probeResource 建任务前资源探测：HEAD 优先；HEAD 网络失败或被拒（405/501 等）
// 时回退 GET Range bytes=0-0（aria2/迅雷同款口径）。成功时从响应头提取
// 文件大小（Content-Length 或 Content-Range 总量）与文件名
// （Content-Disposition 优先，filename* RFC 5987 优先于 filename，
// 回退 URL 路径 basename）。任何失败都以 ok=false + 明确 message 返回
// （探测本身不是错误，Agent 据此决定是否仍创建任务）。
func probeResource(ctx context.Context, uri string, client *http.Client) resolveTaskOut {
	out := resolveTaskOut{URL: uri}
	// 两轮探测共用一份总预算，不因回退翻倍。
	ctx, cancel := context.WithTimeout(ctx, resolveTimeout)
	defer cancel()

	do := func(method string, withRange bool) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, uri, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", resolveUA)
		if withRange {
			req.Header.Set("Range", "bytes=0-0")
		}
		return client.Do(req)
	}

	// --- 第一轮：HEAD ---
	if resp, err := do(http.MethodHead, false); err == nil {
		out.Status = resp.StatusCode
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			res := finalize(out, resp, false)
			drainClose(resp)
			return res
		}
		drainClose(resp) // HEAD 被拒：先释放响应再回退，不把连接挂到函数返回
	}

	// --- 第二轮：GET Range bytes=0-0 ---
	resp, err := do(http.MethodGet, true)
	if err != nil {
		return resolveTaskOut{URL: uri, OK: false,
			Error: fmt.Sprintf("探测失败: %v", err)}
	}
	out.Status = resp.StatusCode
	if resp.StatusCode >= 400 {
		drainClose(resp)
		return resolveTaskOut{URL: uri, Status: resp.StatusCode, OK: false,
			Error: fmt.Sprintf("服务器返回 HTTP %d，资源不可达", resp.StatusCode)}
	}
	res := finalize(out, resp, resp.StatusCode == http.StatusPartialContent)
	drainClose(resp)
	return res
}

// finalize 从探测响应提取大小/文件名/Content-Type/Accept-Ranges。
func finalize(out resolveTaskOut, resp *http.Response, ranged bool) resolveTaskOut {
	out.URL = resp.Request.URL.String()
	out.ContentType = resp.Header.Get("Content-Type")
	out.AcceptRanges = resp.Header.Get("Accept-Ranges") == "bytes"

	if ranged {
		// 206：Content-Range: bytes 0-0/12345
		if total, ok := parseContentRangeTotal(resp.Header.Get("Content-Range")); ok {
			out.Size, out.SizeKnown = total, true
		}
	} else if n, err := strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64); err == nil && n >= 0 {
		out.Size, out.SizeKnown = n, true
	}
	// 200 无 Content-Length（chunked）：sizeKnown=false，不视为失败。

	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		if name := parseFilename(cd); name != "" {
			out.Filename = name
		}
	}
	if out.Filename == "" {
		out.Filename = basenameFromURL(out.URL)
	}
	out.OK = true
	return out
}

// parseContentRangeTotal 解析 "bytes s-e/total" 中的 total；* 或缺失返回 false。
func parseContentRangeTotal(cr string) (int64, bool) {
	cr = strings.TrimSpace(cr)
	i := strings.LastIndexByte(cr, '/')
	if i < 0 || i == len(cr)-1 {
		return 0, false
	}
	total := cr[i+1:]
	if total == "*" {
		return 0, false
	}
	n, err := strconv.ParseInt(total, 10, 64)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// parseFilename 从 Content-Disposition 提取文件名：
// `filename*`（RFC 5987，charset + 两个单引号 + 百分号编码）优先于
// `filename`（RFC 6266，带引号或不带引号）。
//
// 注意：mime.ParseMediaType 自己会把 filename*（RFC 2231/5987 扩展）解码后
// 归并进 params["filename"]，params 里不会出现 "filename*" 键；decodeRFC5987
// 只服务于下方畸形头的手工拆分兜底路径。
func parseFilename(cd string) string {
	_, params, err := mime.ParseMediaType(cd)
	if err == nil {
		if v := params["filename"]; v != "" {
			return sanitizeFilename(v)
		}
	}
	// mime.ParseMediaType 对部分畸形头会失败，退化手工拆分：filename* 优先于
	// filename=。参数值必须截到自身边界（闭合引号或下一个分号），否则后续
	// 参数会混进文件名。
	low := strings.ToLower(cd)
	if i := strings.Index(low, "filename*="); i >= 0 {
		if name, ok := decodeRFC5987(strings.TrimSpace(paramValue(cd[i+len("filename*="):]))); ok {
			return sanitizeFilename(name)
		}
	}
	if i := strings.Index(low, "filename="); i >= 0 {
		return sanitizeFilename(paramValue(cd[i+len("filename="):]))
	}
	return ""
}

// paramValue 取畸形 Content-Disposition 里单个参数的值：带引号取到闭合引号
// （去引号），否则取到下一个参数分隔符 ';' 为止。
func paramValue(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, `"`) {
		if i := strings.IndexByte(s[1:], '"'); i >= 0 {
			return s[1 : i+1]
		}
		return s[1:]
	}
	if i := strings.IndexByte(s, ';'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}

// decodeRFC5987 解析 `filename*` 的 ext-value：charset + 两个单引号 + percent-encoded。
func decodeRFC5987(v string) (string, bool) {
	i := strings.IndexByte(v, '\'')
	if i < 0 {
		return "", false
	}
	charset := strings.ToLower(strings.TrimSpace(v[:i]))
	rest := v[i+1:]
	if j := strings.IndexByte(rest, '\''); j >= 0 {
		rest = rest[j+1:]
	}
	if charset == "" {
		charset = "utf-8"
	}
	if charset != "utf-8" && charset != "us-ascii" && charset != "iso-8859-1" {
		return "", false
	}
	name, err := url.PathUnescape(rest)
	if err != nil {
		return "", false
	}
	return name, true
}

// maxFilenameRunes 推断文件名的长度上限（按 rune 计）。
const maxFilenameRunes = 200

// sanitizeFilename 剥离路径分隔符，只留文件名部分（服务端返回值不可信）。
func sanitizeFilename(name string) string {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, "\\", "/")
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Trim(name, ". ")
	if name == "" {
		return ""
	}
	// 按 rune 截断：按字节切会落在多字节字符中间，产出非法 UTF-8 文件名。
	if r := []rune(name); len(r) > maxFilenameRunes {
		name = string(r[:maxFilenameRunes])
	}
	return name
}

// basenameFromURL 回退文件名：URL 路径最后一段（去 query，percent 解码尽力而为）。
func basenameFromURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	p := u.Path
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		p = p[i+1:]
	}
	if p == "" {
		return ""
	}
	if dec, derr := url.PathUnescape(p); derr == nil {
		p = dec
	}
	return sanitizeFilename(p)
}
