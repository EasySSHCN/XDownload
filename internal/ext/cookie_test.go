package ext

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cookieTestServer builds the shared fixture: /login plants a Set-Cookie,
// /data and /vip echo the received Cookie header back in the body.
func cookieTestServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			w.Header().Set("Set-Cookie", "sid=abc123; Path=/")
			_, _ = w.Write([]byte("login-ok"))
		case "/data", "/vip":
			_, _ = w.Write([]byte("cookie:" + r.Header.Get("Cookie")))
		default:
			http.NotFound(w, r)
		}
	}))
}

// TestCookieAutoCarryAndWriteBack: /login's Set-Cookie lands in the jar and
// the follow-up fetch automatically carries it.
func TestCookieAutoCarryAndWriteBack(t *testing.T) {
	srv := cookieTestServer()
	defer srv.Close()

	script := fmt.Sprintf(`
		function onResolve(ctx) {
			var l = ctx.fetch(%q + "/login");
			var token = ctx.cookies.get("sid");
			var d = ctx.fetch(%q + "/data");
			ctx.res.files = [{url: "probe", name: JSON.stringify({login: l.text(), token: token, echo: d.text()})}];
		}`, srv.URL, srv.URL)
	probe, _, err := runFetchProbe(t, NewEngine(nil), script, "https://trigger.local/x")
	if err != nil {
		t.Fatalf("RunOnResolve = %v, want nil", err)
	}
	m := fetchProbeMap(t, probe)
	if m["login"] != "login-ok" {
		t.Fatalf("login = %v", m["login"])
	}
	if m["token"] != "abc123" {
		t.Fatalf("cookies.get(sid) = %v, want abc123 (Set-Cookie write-back)", m["token"])
	}
	if !strings.Contains(fmt.Sprint(m["echo"]), "sid=abc123") {
		t.Fatalf("second fetch echo = %v, want auto-carried sid cookie", m["echo"])
	}
}

// TestCookieManualSetGetScoped: cookies.set with a domain is auto-sent to
// that host; without a domain it stays get-only.
func TestCookieManualSetGetScoped(t *testing.T) {
	srv := cookieTestServer()
	defer srv.Close()

	script := fmt.Sprintf(`
		function onResolve(ctx) {
			var host = %q.split("://")[1].split("/")[0];
			ctx.cookies.set("vip", "1", {domain: host, path: "/"});
			ctx.cookies.set("local-only", "x"); // no domain -> get-only
			var d = ctx.fetch(%q + "/data");
			ctx.res.files = [{url: "probe", name: JSON.stringify({vip: ctx.cookies.get("vip"), local: ctx.cookies.get("local-only"), echo: d.text()})}];
		}`, srv.URL, srv.URL)
	probe, _, err := runFetchProbe(t, NewEngine(nil), script, "https://trigger.local/x")
	if err != nil {
		t.Fatalf("RunOnResolve = %v, want nil", err)
	}
	m := fetchProbeMap(t, probe)
	if m["vip"] != "1" || m["local"] != "x" {
		t.Fatalf("get = %v/%v, want 1/x", m["vip"], m["local"])
	}
	echo := fmt.Sprint(m["echo"])
	if !strings.Contains(echo, "vip=1") {
		t.Fatalf("echo = %q, want auto-carried vip cookie", echo)
	}
	if strings.Contains(echo, "local-only") {
		t.Fatalf("echo = %q, get-only cookie must not be auto-sent", echo)
	}
}

// TestCookieJarDomainPathMatching is a jar-level Go test: host-only vs
// domain cookies, path scoping, expiry/max-age deletion and foreign-domain
// refusal.
func TestCookieJarDomainPathMatching(t *testing.T) {
	store := NewCookieStore("")
	seed := func(raw string, host, path string) {
		t.Helper()
		u, err := url.Parse("http://" + host + path)
		if err != nil {
			t.Fatalf("parse url: %v", err)
		}
		h := http.Header{}
		h.Set("Set-Cookie", raw)
		if err := store.HandleResponse(u, h); err != nil {
			t.Fatalf("HandleResponse(%q): %v", raw, err)
		}
	}
	has := func(host, path, name string) bool {
		t.Helper()
		u, _ := url.Parse("http://" + host + path)
		for _, c := range store.CookiesForURL(u) {
			if c.Name == name {
				return true
			}
		}
		return false
	}

	seed("tok=t1; Path=/", "svc.example.com", "/a")                                // host-only
	seed("wide=w1; Domain=example.com; Path=/", "svc.example.com", "/a")           // domain attr
	seed("deep=d1; Path=/foo", "svc.example.com", "/foo/bar")                      // path-scoped
	seed("gone=g; Max-Age=0", "svc.example.com", "/a")                             // max-age delete
	seed("past=p; Expires=Wed, 21 Oct 2015 07:28:00 GMT", "svc.example.com", "/a") // expired
	seed("bad=b; Domain=other.example", "svc.example.com", "/a")                   // foreign domain refused

	if v, ok := store.Get("tok"); !ok || v != "t1" {
		t.Fatalf("Get(tok) = %q,%v, want t1,true", v, ok)
	}
	if !has("svc.example.com", "/a", "tok") {
		t.Fatal("host-only cookie missing for exact host")
	}
	if has("other.example.com", "/a", "tok") {
		t.Fatal("host-only cookie leaked to sibling subdomain")
	}
	if !has("other.example.com", "/a", "wide") {
		t.Fatal("domain cookie missing on sibling subdomain")
	}
	if !has("svc.example.com", "/foo/x", "deep") || has("svc.example.com", "/bar/x", "deep") {
		t.Fatal("path scoping broken for /foo-scoped cookie")
	}
	if has("svc.example.com", "/a", "gone") || has("svc.example.com", "/a", "past") || has("svc.example.com", "/a", "bad") {
		t.Fatal("expired/foreign cookie must not match")
	}
	if got := store.Len(); got != 3 {
		t.Fatalf("live jar size = %d, want 3 (tok/wide/deep)", got)
	}
}

// TestCookieCrossExtensionIsolation: two extensions on one engine keep
// separate jars — A's login cookie never reaches B's fetches.
func TestCookieCrossExtensionIsolation(t *testing.T) {
	srv := cookieTestServer()
	defer srv.Close()

	eng := NewEngine(nil)
	scriptA := fmt.Sprintf(`
		function onResolve(ctx) {
			ctx.fetch(%q + "/login");
			var d = ctx.fetch(%q + "/data");
			ctx.res.files = [{url: "probe", name: d.text()}];
		}`, srv.URL, srv.URL)
	dirA := writeExt(t,
		`{"name":"a","author":"xd","version":"1","match":[{"event":"onResolve","pattern":"."}]}`,
		scriptA)
	extA, err := eng.LoadExtension(dirA)
	if err != nil {
		t.Fatalf("LoadExtension(A) = %v", err)
	}
	res, _, err := eng.RunOnResolve(extA, &ResourceRequest{URL: "https://trigger.local/x"})
	if err != nil {
		t.Fatalf("RunOnResolve(A) = %v", err)
	}
	if !strings.Contains(res.Files[0].Name, "sid=abc123") {
		t.Fatalf("A echo = %q, want carried sid", res.Files[0].Name)
	}

	scriptB := fmt.Sprintf(`
		function onResolve(ctx) {
			var d = ctx.fetch(%q + "/data");
			ctx.res.files = [{url: "probe", name: JSON.stringify({echo: d.text(), token: ctx.cookies.get("sid")})}];
		}`, srv.URL)
	dirB := writeExt(t,
		`{"name":"b","author":"xd","version":"1","match":[{"event":"onResolve","pattern":"."}]}`,
		scriptB)
	extB, err := eng.LoadExtension(dirB)
	if err != nil {
		t.Fatalf("LoadExtension(B) = %v", err)
	}
	res, _, err = eng.RunOnResolve(extB, &ResourceRequest{URL: "https://trigger.local/x"})
	if err != nil {
		t.Fatalf("RunOnResolve(B) = %v", err)
	}
	m := fetchProbeMap(t, res.Files[0].Name)
	if strings.Contains(fmt.Sprint(m["echo"]), "sid=") || m["token"] != nil {
		t.Fatalf("B saw A's login state: %v — jar isolation broken", m)
	}
}

// TestCookiePersistenceRoundTrip: Set-Cookie state survives across
// LoadExtensionWithStorage instances via cookie-store.json.
func TestCookiePersistenceRoundTrip(t *testing.T) {
	srv := cookieTestServer()
	defer srv.Close()

	dataDir := t.TempDir()
	cookiePath := filepath.Join(dataDir, "cookie-store.json")

	dir := writeExt(t,
		`{"name":"persist","author":"xd","version":"1","match":[{"event":"onResolve","pattern":"."}]}`,
		fmt.Sprintf(`
			function onResolve(ctx) {
				ctx.fetch(%q + "/login");
				ctx.res.files = [{url: "probe", name: ctx.cookies.get("sid")}];
			}`, srv.URL))

	eng := NewEngine(nil)
	ext, err := eng.LoadExtensionWithStorage(dir, dataDir)
	if err != nil {
		t.Fatalf("LoadExtensionWithStorage = %v", err)
	}
	res, _, err := eng.RunOnResolve(ext, &ResourceRequest{URL: "https://trigger.local/x"})
	if err != nil {
		t.Fatalf("RunOnResolve = %v", err)
	}
	if res.Files[0].Name != "abc123" {
		t.Fatalf("token = %q, want abc123", res.Files[0].Name)
	}
	raw, err := os.ReadFile(cookiePath)
	if err != nil || !strings.Contains(string(raw), "abc123") {
		t.Fatalf("cookie-store.json = %q, err=%v; want persisted sid", raw, err)
	}
	if _, err := os.Stat(cookiePath + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("atomic save must not leave .tmp behind (err=%v)", err)
	}

	// 新实例（新引擎、新 runtime）从同一数据目录水化，无需再打网络。
	eng2 := NewEngine(nil)
	ext2, err := eng2.LoadExtensionWithStorage(dir, dataDir)
	if err != nil {
		t.Fatalf("re-LoadExtensionWithStorage = %v", err)
	}
	res, _, err = eng2.RunOnResolve(ext2, &ResourceRequest{URL: "https://trigger.local/y"})
	if err != nil {
		t.Fatalf("RunOnResolve(hydrated) = %v", err)
	}
	if res.Files[0].Name != "abc123" {
		t.Fatalf("hydrated token = %q, want abc123 (cookie-store.json round trip)", res.Files[0].Name)
	}

	// 损坏的存储文件必须显式报错（与 KV Storage.Load 策略一致）。
	if err := os.WriteFile(cookiePath, []byte("{oops"), 0o644); err != nil {
		t.Fatalf("seed corrupt cookie store: %v", err)
	}
	if err := NewCookieStore(cookiePath).Load(); err == nil {
		t.Fatal("Load(corrupt cookie store) = nil, want error")
	}
	if _, err := eng2.LoadExtensionWithStorage(dir, dataDir); err == nil {
		t.Fatal("LoadExtensionWithStorage(corrupt store) = nil, want error")
	}

	// 空数据目录必须显式拒绝（提示走 LoadExtension 的内存 jar）。
	if _, err := eng.LoadExtensionWithStorage(dir, ""); err == nil {
		t.Fatal("LoadExtensionWithStorage(empty dataDir) = nil, want error")
	}
}

// TestManualCookieExpiryAndPort: ManualCookieOpts.MaxAge expires entries and
// a host:port domain is normalized to the bare host.
func TestManualCookieExpiryAndPort(t *testing.T) {
	store := NewCookieStore("")
	if err := store.SetManual("dead", "1", ManualCookieOpts{Domain: "svc.example.com", MaxAge: -1}); err != nil {
		t.Fatalf("SetManual(dead) = %v", err)
	}
	u, _ := url.Parse("http://svc.example.com/a")
	if got := store.CookiesForURL(u); len(got) != 0 {
		t.Fatalf("expired manual cookie matched: %v", got)
	}
	if err := store.SetManual("alive", "2", ManualCookieOpts{Domain: "svc.example.com:8080"}); err != nil {
		t.Fatalf("SetManual(alive) = %v", err)
	}
	got := store.CookiesForURL(u)
	if len(got) != 1 || got[0].Name != "alive" || got[0].Value != "2" {
		t.Fatalf("CookiesForURL = %v, want alive=2 (port stripped)", got)
	}
	if err := store.SetManual("", "x", ManualCookieOpts{}); err == nil {
		t.Fatal("SetManual(empty name) = nil, want error")
	}
}

// TestCookieJarStdlibSemantics：终审把 Set-Cookie 解析改用标准库
// http.ParseSetCookie 后的口径回归（解析复用 net/http，jar 只做作用域裁定）——
// Max-Age 优先于 Expires 且与属性顺序无关、带引号的值解包、非法 cookie 名
// 整条丢弃、无法解析的 Expires 仅忽略该属性、Secure 仅随 https 携带。
func TestCookieJarStdlibSemantics(t *testing.T) {
	store := NewCookieStore("")
	seed := func(raw, target string) {
		t.Helper()
		u, err := url.Parse(target)
		if err != nil {
			t.Fatalf("parse url: %v", err)
		}
		h := http.Header{}
		h.Add("Set-Cookie", raw)
		if err := store.HandleResponse(u, h); err != nil {
			t.Fatalf("HandleResponse(%q): %v", raw, err)
		}
	}
	has := func(target, name string) bool {
		t.Helper()
		u, _ := url.Parse(target)
		for _, c := range store.CookiesForURL(u) {
			if c.Name == name {
				return true
			}
		}
		return false
	}

	seed(`win=w; Max-Age=3600; Expires=Thu, 01 Jan 1970 00:00:00 GMT`, "https://svc.example.com/a")
	seed(`win2=w2; Expires=Thu, 01 Jan 1970 00:00:00 GMT; Max-Age=3600`, "https://svc.example.com/a")
	seed(`q="quoted value"`, "https://svc.example.com/a")
	seed(`bad name=x`, "https://svc.example.com/a") // 非法 cookie 名：整条丢弃
	seed(`sec=s; Secure`, "https://svc.example.com/a")
	seed(`odd=o; Expires=not-a-date`, "https://svc.example.com/a")

	for _, name := range []string{"win", "win2", "sec", "odd"} {
		if !has("https://svc.example.com/a", name) {
			t.Fatalf("cookie %q missing", name)
		}
	}
	if v, ok := store.Get("q"); !ok || v != "quoted value" {
		t.Fatalf("Get(q) = %q,%v, want 解包后的 quoted value", v, ok)
	}
	if got := store.Len(); got != 5 { // win / win2 / q / sec / odd
		t.Fatalf("live jar size = %d, want 5（非法名应被丢弃）", got)
	}
	if !has("https://svc.example.com/a", "sec") || has("http://svc.example.com/a", "sec") {
		t.Fatal("Secure cookie 必须仅随 https 携带")
	}

	// Max-Age=0 = 删除语义：覆盖既有同名条目，Get 也不可见。
	seed(`q=; Max-Age=0`, "https://svc.example.com/a")
	if has("https://svc.example.com/a", "q") {
		t.Fatal("Max-Age=0 未删除既有 q")
	}
	if v, ok := store.Get("q"); ok {
		t.Fatalf("已删除的 q 仍可 Get: %q", v)
	}
}

// TestManualCookieExpiryGetAndIPv6：Get 不返回已过期条目（终审修正：原实现
// 不看过期，会把已失效的登录态读出来）；手动 domain 的 IPv6 字面量按
// url.Hostname() 口径归一（"[::1]:8080" / "[::1]" → "::1"；原实现保留方括号，
// 与 Hostname() 的裸字面量永不匹配）。
func TestManualCookieExpiryGetAndIPv6(t *testing.T) {
	store := NewCookieStore("")
	if err := store.SetManual("dead", "1", ManualCookieOpts{Domain: "svc.example.com", MaxAge: -1}); err != nil {
		t.Fatalf("SetManual(dead) = %v", err)
	}
	if v, ok := store.Get("dead"); ok {
		t.Fatalf("Get(dead) = %q,%v, want 已过期不可见", v, ok)
	}
	u, _ := url.Parse("http://svc.example.com/a")
	if got := store.CookiesForURL(u); len(got) != 0 {
		t.Fatalf("expired manual cookie matched: %v", got)
	}

	for _, dom := range []string{"[::1]:8080", "[::1]", "::1"} {
		if err := store.SetManual("v6", "1", ManualCookieOpts{Domain: dom}); err != nil {
			t.Fatalf("SetManual(domain=%q) = %v", dom, err)
		}
		v6, _ := url.Parse("http://[::1]:8080/x")
		got := store.CookiesForURL(v6)
		if len(got) != 1 || got[0].Value != "1" {
			t.Fatalf("domain %q: CookiesForURL = %v, want v6=1", dom, got)
		}
	}
}
