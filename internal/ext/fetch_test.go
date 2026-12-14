package ext

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// runFetchProbe loads a one-hook extension (onResolve matches everything)
// whose script must finish by writing a probe JSON string into
// res.files[0].name, then runs the hook and returns the probe value.
func runFetchProbe(t *testing.T, eng *Engine, script, reqURL string) (string, *Extension, error) {
	t.Helper()
	dir := writeExt(t,
		`{"name":"p","author":"xd","version":"1","match":[{"event":"onResolve","pattern":"."}]}`,
		script)
	ext, err := eng.LoadExtension(dir)
	if err != nil {
		t.Fatalf("LoadExtension = %v, want nil", err)
	}
	res, _, err := eng.RunOnResolve(ext, &ResourceRequest{URL: reqURL})
	if err != nil {
		return "", ext, err
	}
	if res == nil || len(res.Files) != 1 {
		t.Fatalf("res = %+v, want exactly 1 probe file", res)
	}
	return res.Files[0].Name, ext, nil
}

func fetchProbeMap(t *testing.T, probe string) map[string]interface{} {
	t.Helper()
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(probe), &m); err != nil {
		t.Fatalf("probe %q is not JSON: %v", probe, err)
	}
	return m
}

// TestFetchGetBasic covers the default GET: status, headers map,
// case-insensitive get(), text().
func TestFetchGetBasic(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Test", "yes")
		_, _ = w.Write([]byte("hello fetch"))
	}))
	defer srv.Close()

	script := fmt.Sprintf(`
		function onResolve(ctx) {
			var r = ctx.fetch(%q);
			ctx.res.files = [{url: "probe", name: JSON.stringify({
				status: r.status,
				xtest: r.get("X-Test"),
				lower: r.get("x-test"),
				hdr: r.headers["Content-Type"],
				text: r.text()
			})}];
		}`, srv.URL+"/f")
	probe, _, err := runFetchProbe(t, NewEngine(nil), script, "https://trigger.local/x")
	if err != nil {
		t.Fatalf("RunOnResolve = %v, want nil", err)
	}
	m := fetchProbeMap(t, probe)
	if m["status"] != float64(200) {
		t.Fatalf("status = %v, want 200", m["status"])
	}
	if m["xtest"] != "yes" || m["lower"] != "yes" {
		t.Fatalf("get() = %v/%v, want yes/yes (case-insensitive)", m["xtest"], m["lower"])
	}
	if !strings.Contains(fmt.Sprint(m["hdr"]), "text/plain") {
		t.Fatalf("headers[Content-Type] = %v, want text/plain", m["hdr"])
	}
	if m["text"] != "hello fetch" {
		t.Fatalf("text() = %v, want body", m["text"])
	}
}

// TestFetchPostHeadersBody verifies opts.method/opts.headers/opts.body all
// reach the wire.
func TestFetchPostHeadersBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if string(body) != "a=1&b=2" {
			t.Errorf("body = %q, want a=1&b=2", body)
		}
		if r.Header.Get("X-Ext") != "xd" {
			t.Errorf("X-Ext = %q, want xd", r.Header.Get("X-Ext"))
		}
		if r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
			t.Errorf("Content-Type = %q", r.Header.Get("Content-Type"))
		}
		_, _ = w.Write([]byte("posted"))
	}))
	defer srv.Close()

	script := fmt.Sprintf(`
		function onResolve(ctx) {
			var r = ctx.fetch(%q, {
				method: "POST",
				headers: {"X-Ext": "xd", "Content-Type": "application/x-www-form-urlencoded"},
				body: "a=1&b=2"
			});
			ctx.res.files = [{url: "probe", name: JSON.stringify({status: r.status, text: r.text()})}];
		}`, srv.URL+"/submit")
	probe, _, err := runFetchProbe(t, NewEngine(nil), script, "https://trigger.local/x")
	if err != nil {
		t.Fatalf("RunOnResolve = %v, want nil", err)
	}
	m := fetchProbeMap(t, probe)
	if m["status"] != float64(200) || m["text"] != "posted" {
		t.Fatalf("probe = %v, want 200/posted (server asserts failed otherwise)", m)
	}
}

// TestFetchJson covers r.json() object/array/nested access and invalid JSON
// rejection.
func TestFetchJson(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"a":42,"list":[7,8],"nested":{"k":"v"}}`))
	}))
	defer srv.Close()

	script := fmt.Sprintf(`
		function onResolve(ctx) {
			var j = ctx.fetch(%q).json();
			ctx.res.files = [{url: "probe", name: JSON.stringify({a: j.a, l1: j.list[0], k: j.nested.k})}];
		}`, srv.URL+"/api")
	probe, _, err := runFetchProbe(t, NewEngine(nil), script, "https://trigger.local/x")
	if err != nil {
		t.Fatalf("RunOnResolve = %v, want nil", err)
	}
	m := fetchProbeMap(t, probe)
	if m["a"] != float64(42) || m["l1"] != float64(7) || m["k"] != "v" {
		t.Fatalf("json fields = %v, want 42/7/v", m)
	}

	// 非法 JSON 必须 JS 抛错（catch 捕获）。
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{oops`))
	}))
	defer bad.Close()
	script = fmt.Sprintf(`
		function onResolve(ctx) {
			try { ctx.fetch(%q).json(); ctx.res.files = [{url: "probe", name: "no-error"}]; }
			catch (e) { ctx.res.files = [{url: "probe", name: "ERR:" + e.message}]; }
		}`, bad.URL)
	probe, _, err = runFetchProbe(t, NewEngine(nil), script, "https://trigger.local/x")
	if err != nil {
		t.Fatalf("RunOnResolve = %v, want nil (error must surface via catch)", err)
	}
	if !strings.HasPrefix(probe, "ERR:") {
		t.Fatalf("probe = %q, want ERR:... for invalid JSON", probe)
	}
}

// TestFetchArrayBuffer covers binary bodies bridged as JS ArrayBuffer.
func TestFetchArrayBuffer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte{1, 2, 3, 4, 5})
	}))
	defer srv.Close()

	script := fmt.Sprintf(`
		function onResolve(ctx) {
			var b = ctx.fetch(%q).arrayBuffer();
			var u8 = new Uint8Array(b);
			ctx.res.files = [{url: "probe", name: JSON.stringify({len: b.byteLength, first: u8[0], last: u8[4]})}];
		}`, srv.URL+"/bin")
	probe, _, err := runFetchProbe(t, NewEngine(nil), script, "https://trigger.local/x")
	if err != nil {
		t.Fatalf("RunOnResolve = %v, want nil", err)
	}
	m := fetchProbeMap(t, probe)
	if m["len"] != float64(5) || m["first"] != float64(1) || m["last"] != float64(5) {
		t.Fatalf("arrayBuffer = %v, want len 5 bytes 1..5", m)
	}
}

// TestFetchTimeout covers the total-timeout guard. Since R-20261207-008 the
// deadline is an Extension-level field: the test shrinks the loaded
// instance's timeout instead of mutating a package global (no shared test
// seam, no cleanup dance).
func TestFetchTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
		_, _ = w.Write([]byte("too late"))
	}))
	defer srv.Close()

	script := fmt.Sprintf(`
		function onResolve(ctx) {
			try {
				var r = ctx.fetch(%q);
				ctx.res.files = [{url: "probe", name: "NO-TIMEOUT:" + r.status}];
			} catch (e) {
				ctx.res.files = [{url: "probe", name: "ERR:" + e.message}];
			}
		}`, srv.URL+"/slow")
	dir := writeExt(t,
		`{"name":"p","author":"xd","version":"1","match":[{"event":"onResolve","pattern":"."}]}`,
		script)
	eng := NewEngine(nil)
	ext, err := eng.LoadExtension(dir)
	if err != nil {
		t.Fatalf("LoadExtension = %v, want nil", err)
	}
	ext.fetchTimeout = 150 * time.Millisecond
	res, _, err := eng.RunOnResolve(ext, &ResourceRequest{URL: "https://trigger.local/x"})
	if err != nil {
		t.Fatalf("RunOnResolve = %v, want nil (timeout must surface via catch)", err)
	}
	if res == nil || len(res.Files) != 1 {
		t.Fatalf("res = %+v, want exactly 1 probe file", res)
	}
	probe := res.Files[0].Name
	if !strings.HasPrefix(probe, "ERR:") {
		t.Fatalf("probe = %q, want ERR:... (fetch must fail on timeout)", probe)
	}
	if !strings.Contains(probe, "Timeout") && !strings.Contains(probe, "deadline") {
		t.Fatalf("probe = %q, want timeout-flavored message", probe)
	}
}

// TestFetchTimeoutDefaultsPerInstance：超时是实例级——新加载的扩展拿默认
// 15s，收窄只影响被改的那个实例（包级测试缝消除后的语义回归）。
func TestFetchTimeoutDefaultsPerInstance(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	dir := writeExt(t,
		`{"name":"p","author":"xd","version":"1","match":[{"event":"onResolve","pattern":"."}]}`,
		fmt.Sprintf(`function onResolve(ctx) {
			ctx.res.files = [{url: "probe", name: ctx.fetch(%q).text()}];
		}`, srv.URL+"/fast"))
	eng := NewEngine(nil)
	a, err := eng.LoadExtension(dir)
	if err != nil {
		t.Fatalf("LoadExtension(a) = %v", err)
	}
	b, err := eng.LoadExtension(dir)
	if err != nil {
		t.Fatalf("LoadExtension(b) = %v", err)
	}
	if a.fetchTimeout != defaultFetchTimeout || b.fetchTimeout != defaultFetchTimeout {
		t.Fatalf("initial timeouts = %v/%v, want %v both", a.fetchTimeout, b.fetchTimeout, defaultFetchTimeout)
	}
	a.fetchTimeout = time.Nanosecond
	if b.fetchTimeout != defaultFetchTimeout {
		t.Fatalf("shrinking instance a leaked into instance b: %v", b.fetchTimeout)
	}
	// b 不受 a 影响，fetch 照常成功（1ns 超时只作用于 a）。
	res, _, err := eng.RunOnResolve(b, &ResourceRequest{URL: "https://trigger.local/x"})
	if err != nil {
		t.Fatalf("RunOnResolve(b) = %v", err)
	}
	if res == nil || len(res.Files) != 1 || res.Files[0].Name != "ok" {
		t.Fatalf("b probe = %+v, want ok", res)
	}
}

// TestFetchBodyTooLarge covers the 10 MiB response cap.
func TestFetchBodyTooLarge(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(make([]byte, fetchMaxBodyBytes+100))
	}))
	defer srv.Close()

	script := fmt.Sprintf(`
		function onResolve(ctx) {
			try {
				var r = ctx.fetch(%q);
				ctx.res.files = [{url: "probe", name: "NO-LIMIT:" + r.text().length}];
			} catch (e) {
				ctx.res.files = [{url: "probe", name: "ERR:" + e.message}];
			}
		}`, srv.URL+"/big")
	probe, _, err := runFetchProbe(t, NewEngine(nil), script, "https://trigger.local/x")
	if err != nil {
		t.Fatalf("RunOnResolve = %v, want nil", err)
	}
	if !strings.HasPrefix(probe, "ERR:") || !strings.Contains(probe, "exceeds") {
		t.Fatalf("probe = %q, want ERR exceeding-limit message", probe)
	}
}

// TestFetchRejectsNonHTTPScheme covers the scheme allowlist.
func TestFetchRejectsNonHTTPScheme(t *testing.T) {
	for _, bad := range []string{"file:///etc/hosts", "ftp://example.com/x", "data:text/plain,hi"} {
		script := fmt.Sprintf(`
			function onResolve(ctx) {
				try {
					ctx.fetch(%q);
					ctx.res.files = [{url: "probe", name: "ALLOWED"}];
				} catch (e) {
					ctx.res.files = [{url: "probe", name: "ERR:" + e.message}];
				}
			}`, bad)
		probe, _, err := runFetchProbe(t, NewEngine(nil), script, "https://trigger.local/x")
		if err != nil {
			t.Fatalf("RunOnResolve(%s) = %v, want nil", bad, err)
		}
		if !strings.HasPrefix(probe, "ERR:") || !strings.Contains(probe, "http/https") {
			t.Fatalf("fetch(%s) probe = %q, want http/https rejection", bad, probe)
		}
	}
}

// TestFetchCookieSurvivesRedirectHop：登录 POST 302 + Set-Cookie 是最常见的
// 登录态下发形态。重定向**中间跳**的 Set-Cookie 必须回写 jar，且同一跳的
// 后续请求就带上（终审修正：此前仅最终响应回写，302 上的 cookie 直接丢失，
// 扩展无任何规避手段——fetch 没有 redirect:"manual"）。经 LoadExtensionWithStorage
// 运行，顺带验证中间跳的 cookie 同样落盘。
func TestFetchCookieSurvivesRedirectHop(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			if r.Method != http.MethodPost {
				t.Errorf("login method = %s, want POST", r.Method)
			}
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "red123", Path: "/"})
			http.Redirect(w, r, "/home", http.StatusFound)
		case "/home":
			_, _ = w.Write([]byte("home:" + r.Header.Get("Cookie")))
		case "/data":
			_, _ = w.Write([]byte("data:" + r.Header.Get("Cookie")))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	dir := writeExt(t,
		`{"name":"redir","author":"xd","version":"1","match":[{"event":"onResolve","pattern":"."}]}`,
		fmt.Sprintf(`
			function onResolve(ctx) {
				var r = ctx.fetch(%q + "/login", {method: "POST", body: "u=p"});
				var d = ctx.fetch(%q + "/data");
				ctx.res.files = [{url: "probe", name: JSON.stringify({
					status: r.status, home: r.text(), data: d.text(), token: ctx.cookies.get("sid")
				})}];
			}`, srv.URL, srv.URL))

	eng := NewEngine(nil)
	ext, err := eng.LoadExtensionWithStorage(dir, dataDir)
	if err != nil {
		t.Fatalf("LoadExtensionWithStorage = %v", err)
	}
	res, _, err := eng.RunOnResolve(ext, &ResourceRequest{URL: "https://trigger.local/x"})
	if err != nil {
		t.Fatalf("RunOnResolve = %v, want nil", err)
	}
	m := fetchProbeMap(t, res.Files[0].Name)
	if m["status"] != float64(200) {
		t.Fatalf("status = %v, want 200（跟随 302 后的终响应）", m["status"])
	}
	if !strings.Contains(fmt.Sprint(m["home"]), "sid=red123") {
		t.Fatalf("重定向跳请求未携带中间跳下发的 cookie: home = %v", m["home"])
	}
	if !strings.Contains(fmt.Sprint(m["data"]), "sid=red123") || m["token"] != "red123" {
		t.Fatalf("中间跳 Set-Cookie 未回写 jar: data=%v token=%v", m["data"], m["token"])
	}
	raw, err := os.ReadFile(filepath.Join(dataDir, "cookie-store.json"))
	if err != nil || !strings.Contains(string(raw), "red123") {
		t.Fatalf("cookie-store.json 未持久化中间跳 cookie: %q, err=%v", raw, err)
	}
}

// TestFetchTextAndJsonShareBody：text() / json() 共用一份惰性缓存的响应体
// 字符串——同一响应多次调用内容一致（缓存不改变语义）。
func TestFetchTextAndJsonShareBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"a":1,"b":"x"}`))
	}))
	defer srv.Close()

	script := fmt.Sprintf(`
		function onResolve(ctx) {
			var r = ctx.fetch(%q);
			var t1 = r.text();
			var j = r.json();
			var t2 = r.text();
			ctx.res.files = [{url: "probe", name: JSON.stringify({same: t1 === t2, a: j.a, b: j.b, len: t2.length})}];
		}`, srv.URL+"/api")
	probe, _, err := runFetchProbe(t, NewEngine(nil), script, "https://trigger.local/x")
	if err != nil {
		t.Fatalf("RunOnResolve = %v, want nil", err)
	}
	m := fetchProbeMap(t, probe)
	if m["same"] != true || m["a"] != float64(1) || m["b"] != "x" || m["len"] != float64(len(`{"a":1,"b":"x"}`)) {
		t.Fatalf("probe = %v, want consistent text()/json() over one body", m)
	}
}

// TestFetchBadInputs covers missing url and non-object opts.
func TestFetchBadInputs(t *testing.T) {
	cases := []struct{ name, call, want string }{
		{"no url", `ctx.fetch()`, "url is required"},
		{"opts not object", `ctx.fetch("https://ok.example/x", "nonsense")`, "opts must be an object"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			script := fmt.Sprintf(`
				function onResolve(ctx) {
					try { %s; ctx.res.files = [{url: "probe", name: "OK"}]; }
					catch (e) { ctx.res.files = [{url: "probe", name: "ERR:" + e.message}]; }
				}`, tc.call)
			probe, _, err := runFetchProbe(t, NewEngine(nil), script, "https://trigger.local/x")
			if err != nil {
				t.Fatalf("RunOnResolve = %v, want nil", err)
			}
			if !strings.HasPrefix(probe, "ERR:") || !strings.Contains(probe, tc.want) {
				t.Fatalf("probe = %q, want %q", probe, tc.want)
			}
		})
	}
}
