package ext

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/dop251/goja"
)

// fetchMaxBodyBytes caps the response body a single fetch may buffer
// (10 MiB). Larger bodies fail the fetch instead of ballooning the goja
// heap.
const fetchMaxBodyBytes = 10 << 20

// defaultFetchTimeout is the default whole-exchange deadline (connect +
// headers + body read) applied to every extension fetch. The deadline lives
// as an Extension-level field (see Extension.fetchTimeout), not a package
// variable: R-20261207-008 removed the package-global test seam so tests
// shrink one instance's timeout without touching shared mutable state.
const defaultFetchTimeout = 15 * time.Second

// jsFetch implements ctx.fetch(url, opts). Synchronous by design: the hook
// runs inside the extension's serialized goja call, so the whole engine is
// single-threaded around hooks and a blocking HTTP round-trip is safe there
// (see report for the throughput implication).
func (ext *Extension) jsFetch(call goja.FunctionCall) goja.Value {
	rt := ext.runtime
	if len(call.Arguments) < 1 || goja.IsUndefined(call.Arguments[0]) || goja.IsNull(call.Arguments[0]) {
		jsThrow(rt, errors.New("fetch: url is required"))
	}
	rawURL := call.Arguments[0].String()

	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		jsThrow(rt, fmt.Errorf("fetch: invalid url %q: %w", rawURL, err))
	}
	if scheme := strings.ToLower(u.Scheme); scheme != "http" && scheme != "https" {
		jsThrow(rt, fmt.Errorf("fetch: only http/https scheme is allowed, got %q", u.Scheme))
	}

	method, headers, body := "GET", map[string]string{}, ""
	if len(call.Arguments) >= 2 && !goja.IsUndefined(call.Arguments[1]) && !goja.IsNull(call.Arguments[1]) {
		raw, ok := call.Arguments[1].Export().(map[string]interface{})
		if !ok {
			jsThrow(rt, errors.New("fetch: opts must be an object"))
		}
		if m := jsString(raw["method"]); m != "" {
			method = m
		}
		body = jsString(raw["body"])
		if hm, ok := raw["headers"].(map[string]interface{}); ok {
			for k, v := range hm {
				headers[k] = jsString(v)
			}
		}
	}

	req, err := http.NewRequest(strings.ToUpper(method), u.String(), strings.NewReader(body))
	if err != nil {
		jsThrow(rt, fmt.Errorf("fetch: build request: %w", err))
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	// 每个 fetch 独立 client：超时按次生效。Jar = 本扩展私有 cookie store
	//（域+path 匹配；跨扩展结构性隔离）：携带与回写交给 net/http 的重定向
	// 机制——每一跳请求前自动带上该跳域/路径匹配的 cookie，每一跳响应（含
	// 302 等中间跳）的 Set-Cookie 回写 jar。登录 POST 302 + Set-Cookie 这一最
	// 常见形态的会话 cookie 因此不丢（R-20261207-010 终审修正：此前手工
	// "首跳携带 + 仅最终响应回写"，中间跳的 Set-Cookie 被丢弃）。
	client := &http.Client{Timeout: ext.fetchTimeout, Jar: ext.cookies}
	resp, err := client.Do(req)
	if err != nil {
		jsThrow(rt, fmt.Errorf("fetch %s failed: %w", rawURL, err))
	}
	// CookieJar 回调无返回值：jar 持久化是 best-effort，失败在此取走上报日志。
	if serr := ext.cookies.takeSaveError(); serr != nil {
		ext.logger.Printf("cookie persist: %v", serr)
	}

	// 响应体封顶读取，读完立即释放（10MB+1 判超限）。
	limited := io.LimitReader(resp.Body, fetchMaxBodyBytes+1)
	data, readErr := io.ReadAll(limited)
	_ = resp.Body.Close()
	if readErr != nil {
		jsThrow(rt, fmt.Errorf("fetch %s: read body: %w", rawURL, readErr))
	}
	if len(data) > fetchMaxBodyBytes {
		jsThrow(rt, fmt.Errorf("fetch %s: response body exceeds %d MiB limit", rawURL, fetchMaxBodyBytes>>20))
	}

	return ext.buildFetchResponse(resp, data)
}

// buildFetchResponse bridges the Go response into the JS surface:
// {status, headers, get(k), text(), json(), arrayBuffer()}.
func (ext *Extension) buildFetchResponse(resp *http.Response, data []byte) goja.Value {
	rt := ext.runtime
	obj := rt.NewObject()
	_ = obj.Set("status", resp.StatusCode)

	hdr := rt.NewObject()
	for k, vs := range resp.Header {
		_ = hdr.Set(k, strings.Join(vs, ", "))
	}
	_ = obj.Set("headers", hdr)

	_ = obj.Set("get", func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) < 1 {
			return goja.Null()
		}
		if v := resp.Header.Get(call.Arguments[0].String()); v != "" {
			return rt.ToValue(v)
		}
		return goja.Null()
	})
	// []byte → string 是整份拷贝（上限 10MiB）：text() / json() 共用一份惰性
	// 缓存的字符串，脚本对同一响应多次调用不重复拷贝（JS 字符串不可变，
	// 返回同一值语义等价）。响应对象只在钩子 goroutine 上被调用，无需加锁。
	var textStr string
	textCached := false
	bodyText := func() string {
		if !textCached {
			textStr, textCached = string(data), true
		}
		return textStr
	}
	_ = obj.Set("text", func(call goja.FunctionCall) goja.Value {
		return rt.ToValue(bodyText())
	})
	_ = obj.Set("json", func(call goja.FunctionCall) goja.Value {
		return jsJSONParse(rt, bodyText())
	})
	_ = obj.Set("arrayBuffer", func(call goja.FunctionCall) goja.Value {
		// goja 的 ArrayBuffer 是包装体：ToValue 后才是 JS 侧的 ArrayBuffer 值。
		return rt.ToValue(rt.NewArrayBuffer(data))
	})
	return obj
}

// jsJSONParse parses s via the runtime's own JSON.parse (this goja version
// has no Runtime.ParseJSON) and panics with a JS error on invalid JSON.
func jsJSONParse(rt *goja.Runtime, s string) goja.Value {
	jsonVal := rt.GlobalObject().Get("JSON")
	jsonObj, ok := jsonVal.(*goja.Object)
	if !ok {
		jsThrow(rt, errors.New("fetch: JSON global unavailable"))
	}
	parseFn, ok := goja.AssertFunction(jsonObj.Get("parse"))
	if !ok {
		jsThrow(rt, errors.New("fetch: JSON.parse unavailable"))
	}
	v, err := parseFn(goja.Undefined(), rt.ToValue(s))
	if err != nil {
		jsThrow(rt, fmt.Errorf("fetch: response is not valid JSON: %w", err))
	}
	return v
}

// jsThrow converts a Go error into a JS exception inside native callbacks.
func jsThrow(rt *goja.Runtime, err error) {
	panic(rt.NewGoError(err))
}
