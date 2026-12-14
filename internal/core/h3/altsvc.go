package h3

import (
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// R-20261205-016（GD-13）Alt-Svc 解析子集：只关心「该 origin 是否宣告了 h3」，
// 以及宣告出来的 h3 端点 authority。完整 RFC 7838 语义（persist=1 的持久化、
// 多 origin 缓存、max-age 过期淘汰）对本需求无收益，故不做——端点一旦被宣告就
// 记到 host 状态里，直到 h3 实际失败降级（见 h3.go 状态机）。

// altSvcEntry 是一条解析后的 Alt-Svc 记录。
type altSvcEntry struct {
	Proto  string            // 小写协议名："h3" / "h3-29" / "h3-32" …
	Value  string            // 引号内原文：":443" / "alt.example.com:8443" / ""
	Params map[string]string // ma / host / persist …
}

// altSvc 是一次响应头的解析结论。
type altSvc struct {
	// Endpoint 选中的 h3 端点 authority（"host:port"）；无可用 h3 时为空。
	Endpoint string
	// Cleared 表示响应含 "clear" 记录：客户端应丢弃该 origin 的 Alt-Svc 缓存。
	Cleared bool
}

// altSvcFromResponse 解析响应的 Alt-Svc 头并选出最佳 h3 端点。
//
// 兼容形式（均为线上实测常见写法）：
//
//	Alt-Svc: h3=":443"; ma=86400
//	Alt-Svc: h3-29=":443"; ma=3600
//	Alt-Svc: h3="alt.example.com:8443"; ma=60
//	Alt-Svc: h3=":443"; host="alt.example.com"; ma=60
//	Alt-Svc: clear
//
// 选择规则：正式 h3 优先于草案（h3-29/h3-32…）；同类取 ma 最大者（缓存更久）。
func altSvcFromResponse(resp *http.Response, origin *url.URL) altSvc {
	var out altSvc
	if resp == nil || origin == nil {
		return out
	}
	entries, cleared := parseAltSvc(resp.Header.Values("Alt-Svc"))
	out.Cleared = cleared

	originHost, originPort := splitHostPort(origin)
	var (
		best     altSvcEntry
		bestRank       = 3 // 0=正式 h3，1=草案；越小越好
		bestMA   int64 = -1
		found    bool
	)
	for _, e := range entries {
		if !isH3Proto(e.Proto) {
			continue
		}
		rank := 1
		if e.Proto == "h3" {
			rank = 0
		}
		ma := parseInt64(e.Params["ma"])
		if found && (rank > bestRank || (rank == bestRank && ma <= bestMA)) {
			continue
		}
		best, bestRank, bestMA, found = e, rank, ma, true
	}
	if !found {
		return out
	}
	if auth, ok := resolveAuthority(best.Value, best.Params["host"], originHost, originPort); ok {
		out.Endpoint = auth
	}
	return out
}

// parseAltSvc 解析 Alt-Svc 头（逗号分隔的多条记录）。
func parseAltSvc(values []string) (entries []altSvcEntry, cleared bool) {
	for _, raw := range values {
		for _, field := range splitOutsideQuotes(raw, ',') {
			field = strings.TrimSpace(field)
			if field == "" {
				continue
			}
			if strings.EqualFold(field, "clear") {
				cleared = true
				continue
			}
			segs := splitOutsideQuotes(field, ';')
			head := strings.TrimSpace(segs[0])
			eq := strings.Index(head, "=")
			if eq <= 0 { // 无 "proto=value" 形态，忽略
				continue
			}
			e := altSvcEntry{
				Proto:  strings.ToLower(strings.TrimSpace(head[:eq])),
				Value:  unquote(strings.TrimSpace(head[eq+1:])),
				Params: map[string]string{},
			}
			for _, s := range segs[1:] {
				s = strings.TrimSpace(s)
				if s == "" {
					continue
				}
				k, v, ok := strings.Cut(s, "=")
				if !ok {
					continue
				}
				e.Params[strings.ToLower(strings.TrimSpace(k))] = unquote(strings.TrimSpace(v))
			}
			entries = append(entries, e)
		}
	}
	return entries, cleared
}

// isH3Proto 判断协议名是否为 h3 / h3-<草案号>。
func isH3Proto(p string) bool {
	if p == "h3" {
		return true
	}
	rest, ok := strings.CutPrefix(p, "h3-")
	if !ok || rest == "" {
		return false
	}
	for i := 0; i < len(rest); i++ {
		if rest[i] < '0' || rest[i] > '9' {
			return false
		}
	}
	return true
}

// resolveAuthority 把 Alt-Svc 的 alt-value 解析成 "host:port" authority。
//
// value 形态：""（沿用 origin）| ":443"（仅端口，沿用 origin host）|
// "host:port" | "host"（端口沿用 origin）。host 参数（host="…"）仅在
// value 本身未携带 host 时生效。
func resolveAuthority(value, hostParam, originHost, originPort string) (string, bool) {
	v := strings.TrimSpace(value)
	var host, port string
	switch {
	case v == "":
		// 沿用 origin
	case strings.HasPrefix(v, ":"):
		port = v[1:]
	case strings.HasPrefix(v, "["): // IPv6 字面量 [::1]:443
		if end := strings.Index(v, "]"); end > 0 {
			host = v[:end+1]
			if rest := v[end+1:]; strings.HasPrefix(rest, ":") {
				port = rest[1:]
			}
		}
	default:
		if i := strings.LastIndex(v, ":"); i >= 0 {
			host, port = v[:i], v[i+1:]
		} else if isAllDigits(v) {
			// 裸数字：按端口处理（非标准但线上出现过）
			port = v
		} else {
			host = v
		}
	}
	if host == "" && hostParam != "" {
		host = hostParam
	}
	if host == "" {
		host = originHost
	}
	if port == "" {
		port = originPort
	}
	if port == "" {
		port = "443"
	}
	// 防御：拒绝明显非法/可被用于注入的 host 字符。
	if host == "" || strings.ContainsAny(host, " \t\r\n/\\@?#") {
		return "", false
	}
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	if n, err := strconv.Atoi(port); err != nil || n <= 0 || n > 65535 {
		return "", false
	}
	return net.JoinHostPort(host, port), true
}

func splitHostPort(u *url.URL) (host, port string) {
	if u == nil {
		return "", ""
	}
	host, port = u.Hostname(), u.Port()
	if port == "" {
		switch u.Scheme {
		case "https":
			port = "443"
		case "http":
			port = "80"
		}
	}
	return host, port
}

// splitOutsideQuotes 按 sep 切分，引号内的 sep 不计（Alt-Svc 值可含逗号/分号）。
func splitOutsideQuotes(s string, sep byte) []string {
	var out []string
	start := 0
	inQuote := false
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			if inQuote && i+1 < len(s) {
				i++
			}
		case '"':
			inQuote = !inQuote
		case sep:
			if !inQuote {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}

func unquote(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = s[1 : len(s)-1]
		if strings.Contains(s, `\"`) {
			s = strings.ReplaceAll(s, `\"`, `"`)
		}
	}
	return s
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func parseInt64(s string) int64 {
	if s == "" {
		return 0
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0
	}
	return n
}
