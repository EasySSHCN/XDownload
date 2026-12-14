package ext

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestParseManifestValid(t *testing.T) {
	raw := `{
		"name": "demo",
		"author": "xd",
		"version": "1.0.0",
		"match": [
			{"event": "onResolve", "pattern": "^https://origin\\.example\\.com/"}
		],
		"settings": [
			{"name": "mirror", "type": "string", "label": "Mirror", "default": "https://m.example.net"}
		]
	}`
	m, err := ParseManifest([]byte(raw))
	if err != nil {
		t.Fatalf("ParseManifest(valid) = %v, want nil", err)
	}
	if m.Name != "demo" || m.Author != "xd" || m.Version != "1.0.0" {
		t.Fatalf("identity fields lost: %+v", m)
	}
	if len(m.Match) != 1 || m.Match[0].Event != EventOnResolve {
		t.Fatalf("match rules lost: %+v", m.Match)
	}
	if len(m.Settings) != 1 || m.Settings[0].Default != "https://m.example.net" {
		t.Fatalf("settings lost: %+v", m.Settings)
	}
}

func TestParseManifestMissingRequired(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string // substring expected in the error
	}{
		{"no name", `{"author":"a","version":"1"}`, "name is required"},
		{"no author", `{"name":"n","version":"1"}`, "author is required"},
		{"no version", `{"name":"n","author":"a"}`, "version is required"},
		{"bad regexp", `{"name":"n","author":"a","version":"1","match":[{"event":"onResolve","pattern":"^https://(["}]}`, "invalid pattern"},
		{"unknown event", `{"name":"n","author":"a","version":"1","match":[{"event":"onFoo","pattern":"."}]}`, "unknown event"},
		{"bad setting type", `{"name":"n","author":"a","version":"1","settings":[{"name":"s","type":"color","label":"L"}]}`, "unknown type"},
		{"setting no label", `{"name":"n","author":"a","version":"1","settings":[{"name":"s","type":"string"}]}`, "label is required"},
		{"not json", `this is not json`, "parse manifest.json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseManifest([]byte(tc.raw))
			if err == nil {
				t.Fatalf("ParseManifest(%s) = nil error, want failure", tc.name)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q misses %q", err, tc.want)
			}
		})
	}
}

func TestValidateManifestNil(t *testing.T) {
	if err := ValidateManifest(nil); err == nil {
		t.Fatal("ValidateManifest(nil) = nil, want error")
	}
}

func TestStorageRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kv", "store.json")
	s := NewStorage(path)
	if err := s.Load(); err != nil { // file absent -> empty store
		t.Fatalf("Load(missing) = %v, want nil", err)
	}
	if err := s.Set("token", "abc123"); err != nil {
		t.Fatalf("Set = %v, want nil", err)
	}
	if err := s.Set("counter", "42"); err != nil {
		t.Fatalf("Set = %v, want nil", err)
	}
	if err := s.Delete("counter"); err != nil {
		t.Fatalf("Delete = %v, want nil", err)
	}

	// A fresh store hydrated from the same file must see the surviving key.
	s2 := NewStorage(path)
	if err := s2.Load(); err != nil {
		t.Fatalf("Load = %v, want nil", err)
	}
	if v, ok := s2.Get("token"); !ok || v != "abc123" {
		t.Fatalf("Get(token) = %q,%v, want abc123,true", v, ok)
	}
	if _, ok := s2.Get("counter"); ok {
		t.Fatal("Get(counter) exists, want deleted")
	}
	got := s2.Keys()
	if len(got) != 1 || got[0] != "token" {
		t.Fatalf("Keys() = %v, want [token]", got)
	}
	// 原子落盘：落盘文件必须是完整 JSON，且 .tmp 不残留。
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("atomic save must not leave %s.tmp behind (stat err=%v)", path, err)
	}
	if b, err := os.ReadFile(path); err != nil || !strings.Contains(string(b), `"token": "abc123"`) {
		t.Fatalf("backing file = %q, err=%v; want persisted token", b, err)
	}

	// Corrupt file must surface as an error, not silently reset.
	if err := os.WriteFile(path, []byte("{oops"), 0o644); err != nil {
		t.Fatalf("seed corrupt file: %v", err)
	}
	s3 := NewStorage(path)
	if err := s3.Load(); err == nil {
		t.Fatal("Load(corrupt) = nil, want error")
	}
}

// writeExt materializes a synthetic extension directory for engine tests.
func writeExt(t *testing.T, manifest, script string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.js"), []byte(script), 0o644); err != nil {
		t.Fatalf("write index.js: %v", err)
	}
	return dir
}

func TestRunOnResolveHook(t *testing.T) {
	var logBuf strings.Builder
	eng := NewEngine(&logBuf)
	dir := writeExt(t,
		`{"name":"hook","author":"xd","version":"1",
		  "match":[{"event":"onResolve","pattern":"^https://a\\.example\\.com/"}],
		  "settings":[{"name":"tag","type":"string","label":"Tag","default":"t1"}]}`,
		`function onResolve(ctx) {
			console.log("resolve", ctx.req.url, ctx.settings.tag);
			ctx.req.headers["X-Seen"] = "1";
			ctx.res.files = [
				{url: ctx.req.url.replace("a.example.com", "b.example.com"), name: "file.bin", size: 1024}
			];
		}`)
	ext, err := eng.LoadExtension(dir)
	if err != nil {
		t.Fatalf("LoadExtension = %v, want nil", err)
	}

	res, skipped, err := eng.RunOnResolve(ext, &ResourceRequest{
		URL:     "https://a.example.com/x/file.bin",
		Headers: map[string]string{"User-Agent": "xd-test"},
	})
	if err != nil {
		t.Fatalf("RunOnResolve = %v, want nil", err)
	}
	if skipped {
		t.Fatal("RunOnResolve skipped, want hit")
	}
	if res == nil || len(res.Files) != 1 {
		t.Fatalf("res = %+v, want 1 file", res)
	}
	f := res.Files[0]
	if f.URL != "https://b.example.com/x/file.bin" {
		t.Fatalf("file URL = %q, want rewritten mirror URL", f.URL)
	}
	if f.Name != "file.bin" || f.Size != 1024 {
		t.Fatalf("file name/size = %q/%d, want file.bin/1024", f.Name, f.Size)
	}
	if !strings.Contains(logBuf.String(), "[xd@hook] resolve https://a.example.com/x/file.bin t1") {
		t.Fatalf("console.log line missing, log = %q", logBuf.String())
	}
}

func TestRunOnResolveSkip(t *testing.T) {
	eng := NewEngine(nil)
	dir := writeExt(t,
		`{"name":"s","author":"xd","version":"1",
		  "match":[{"event":"onResolve","pattern":"^https://only-this-host/"}]}`,
		`function onResolve(ctx) { ctx.res.files = [{url: "https://leaked/never"}]; }`)
	ext, err := eng.LoadExtension(dir)
	if err != nil {
		t.Fatalf("LoadExtension = %v, want nil", err)
	}
	res, skipped, err := eng.RunOnResolve(ext, &ResourceRequest{URL: "https://other-host/file"})
	if err != nil {
		t.Fatalf("RunOnResolve = %v, want nil", err)
	}
	if !skipped || res != nil {
		t.Fatalf("skipped/res = %v/%v, want true/nil", skipped, res)
	}
}

func TestRunOnResolveMissingHookErrors(t *testing.T) {
	eng := NewEngine(nil)
	dir := writeExt(t,
		`{"name":"m","author":"xd","version":"1",
		  "match":[{"event":"onResolve","pattern":"."}]}`,
		`// no onResolve defined`)
	ext, err := eng.LoadExtension(dir)
	if err != nil {
		t.Fatalf("LoadExtension = %v, want nil", err)
	}
	_, _, err = eng.RunOnResolve(ext, &ResourceRequest{URL: "https://x/"})
	if err == nil || !strings.Contains(err.Error(), "does not define function onResolve") {
		t.Fatalf("RunOnResolve err = %v, want missing-hook error", err)
	}
}

func TestRunOnDoneHookAndSkip(t *testing.T) {
	var logBuf strings.Builder
	eng := NewEngine(&logBuf)
	dir := writeExt(t,
		`{"name":"d","author":"xd","version":"1",
		  "match":[{"event":"onDone","pattern":"^report.*\\.pdf$"}]}`,
		`function onDone(ctx) { console.log("done", ctx.task.name, ctx.task.size); }`)
	ext, err := eng.LoadExtension(dir)
	if err != nil {
		t.Fatalf("LoadExtension = %v, want nil", err)
	}
	skipped, err := eng.RunOnDone(ext, &Task{ID: "t1", Name: "report-2026.pdf", Path: `C:\dl\report-2026.pdf`, Size: 2048})
	if err != nil || skipped {
		t.Fatalf("RunOnDone = %v/%v, want nil/false", err, skipped)
	}
	if !strings.Contains(logBuf.String(), "[xd@d] done report-2026.pdf 2048") {
		t.Fatalf("onDone log missing, log = %q", logBuf.String())
	}

	logBuf.Reset()
	skipped, err = eng.RunOnDone(ext, &Task{ID: "t2", Name: "song.mp3", Path: "x", Size: 1})
	if err != nil || !skipped {
		t.Fatalf("RunOnDone(skip) = %v/%v, want nil/true", err, skipped)
	}
	if logBuf.String() != "" {
		t.Fatalf("skipped hook must not log, got %q", logBuf.String())
	}
}

func TestLoadExtensionRejectsBadInputs(t *testing.T) {
	eng := NewEngine(nil)

	t.Run("bad manifest json", func(t *testing.T) {
		dir := writeExt(t, `not-json`, `function onResolve(ctx){}`)
		if _, err := eng.LoadExtension(dir); err == nil {
			t.Fatal("LoadExtension(bad json) = nil, want error")
		}
	})
	t.Run("missing required field", func(t *testing.T) {
		dir := writeExt(t, `{"name":"n"}`, `1`)
		if _, err := eng.LoadExtension(dir); err == nil {
			t.Fatal("LoadExtension(missing fields) = nil, want error")
		}
	})
	t.Run("missing manifest file", func(t *testing.T) {
		if _, err := eng.LoadExtension(t.TempDir()); err == nil {
			t.Fatal("LoadExtension(no manifest) = nil, want error")
		}
	})
	t.Run("missing index.js", func(t *testing.T) {
		dir := writeExt(t, `{"name":"n","author":"a","version":"1"}`, `1`)
		if err := os.Remove(filepath.Join(dir, "index.js")); err != nil {
			t.Fatalf("remove index.js: %v", err)
		}
		if _, err := eng.LoadExtension(dir); err == nil {
			t.Fatal("LoadExtension(no index.js) = nil, want error")
		}
	})
	t.Run("syntax error in index.js", func(t *testing.T) {
		dir := writeExt(t, `{"name":"n","author":"a","version":"1"}`, `function { broken`)
		if _, err := eng.LoadExtension(dir); err == nil {
			t.Fatal("LoadExtension(broken js) = nil, want error")
		}
	})
	t.Run("runtime error while evaluating index.js", func(t *testing.T) {
		dir := writeExt(t, `{"name":"n","author":"a","version":"1"}`, `throw new Error("boom")`)
		if _, err := eng.LoadExtension(dir); err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("LoadExtension(throw) = %v, want boom error", err)
		}
	})
}

func TestLoggerFormat(t *testing.T) {
	var buf strings.Builder
	l := NewLogger(&buf, "alice", "tool")
	l.Printf("code %d", 42)
	l.Println("plain", 7)
	if got := buf.String(); got != "[alice@tool] code 42\n[alice@tool] plain7\n" {
		t.Fatalf("logger output = %q, want prefixed lines", got)
	}
	// nil writer must not panic
	NewLogger(nil, "a", "b").Printf("ignored")
}

// TestExampleRedirectDemo loads the shipped example extension from its
// real directory and runs the full resolve flow against it.
func TestExampleRedirectDemo(t *testing.T) {
	var logBuf strings.Builder
	eng := NewEngine(&logBuf)
	extDir := filepath.Join("..", "..", "examples", "exts", "redirect-demo")
	ext, err := eng.LoadExtension(extDir)
	if err != nil {
		t.Fatalf("LoadExtension(example) = %v, want nil", err)
	}
	if ext.Manifest.Name != "redirect-demo" || ext.Manifest.Author != "xdownload" {
		t.Fatalf("manifest identity = %s/%s, want xdownload/redirect-demo",
			ext.Manifest.Author, ext.Manifest.Name)
	}
	// Manifest defaults must be hydrated into Settings.
	if ext.Settings["mirrorPrefix"] != "https://mirror.example.net" {
		t.Fatalf("Settings mirrorPrefix = %v, want default", ext.Settings["mirrorPrefix"])
	}

	res, skipped, err := eng.RunOnResolve(ext, &ResourceRequest{
		URL:     "https://origin.example.com/media/v1/movie.mkv",
		Headers: map[string]string{"Referer": "https://origin.example.com/"},
	})
	if err != nil || skipped {
		t.Fatalf("RunOnResolve = %v/skipped=%v, want nil/false", err, skipped)
	}
	if len(res.Files) != 1 {
		t.Fatalf("files = %+v, want exactly 1", res.Files)
	}
	f := res.Files[0]
	if f.URL != "https://mirror.example.net/media/v1/movie.mkv" {
		t.Fatalf("rewritten URL = %q, want mirror URL", f.URL)
	}
	if f.Name != "movie.mkv" {
		t.Fatalf("file name = %q, want movie.mkv", f.Name)
	}

	// Overriding a setting must flow into the hook context.
	ext.Settings["mirrorPrefix"] = "https://backup.example.org/mirror"
	res, _, err = eng.RunOnResolve(ext, &ResourceRequest{URL: "https://origin.example.com/a/b.bin"})
	if err != nil {
		t.Fatalf("RunOnResolve(override) = %v, want nil", err)
	}
	if res.Files[0].URL != "https://backup.example.org/mirror/a/b.bin" {
		t.Fatalf("override URL = %q, want backup mirror URL", res.Files[0].URL)
	}

	// Unrelated host must skip.
	_, skipped, err = eng.RunOnResolve(ext, &ResourceRequest{URL: "https://unrelated.example.io/x"})
	if err != nil || !skipped {
		t.Fatalf("RunOnResolve(unrelated) = %v/skipped=%v, want nil/true", err, skipped)
	}

	if !strings.Contains(logBuf.String(), "[xdownload@redirect-demo] redirect:") {
		t.Fatalf("example log missing, log = %q", logBuf.String())
	}
}

// TestExampleRedirectDemoOnDone proves the example dir also tolerates
// onDone dispatch (no rule -> skip) without error.
func TestExampleRedirectDemoOnDone(t *testing.T) {
	eng := NewEngine(nil)
	ext, err := eng.LoadExtension(filepath.Join("..", "..", "examples", "exts", "redirect-demo"))
	if err != nil {
		t.Fatalf("LoadExtension = %v, want nil", err)
	}
	skipped, err := eng.RunOnDone(ext, &Task{ID: "1", Name: "movie.mkv", Path: "dl/movie.mkv", Size: 4096})
	if err != nil || !skipped {
		t.Fatalf("RunOnDone = %v/skipped=%v, want nil/true (example declares no onDone rule)", err, skipped)
	}
}

// TestMatchRulesPrecompiled 加载期一次性预编译 match 规则并按事件归档；
// 钩子调用只查扩展自身的预编译表（终审回归线：matchHit 不得每次重新 Compile）。
func TestMatchRulesPrecompiled(t *testing.T) {
	eng := NewEngine(nil)
	dir := writeExt(t,
		`{"name":"p","author":"xd","version":"1",
		  "match":[{"event":"onResolve","pattern":"^https://a\\."},
		           {"event":"onDone","pattern":"\\.pdf$"}]}`,
		"function onResolve(ctx) {}\nfunction onDone(ctx) {}")
	ext, err := eng.LoadExtension(dir)
	if err != nil {
		t.Fatalf("LoadExtension = %v, want nil", err)
	}
	if len(ext.rules[EventOnResolve]) != 1 || len(ext.rules[EventOnDone]) != 1 {
		t.Fatalf("precompiled rules = %v, want exactly 1 per event", ext.rules)
	}
	if !matchHit(ext, EventOnResolve, "https://a.example.com/x") || matchHit(ext, EventOnResolve, "https://b.example.com/x") {
		t.Fatal("precompiled onResolve rule mismatch")
	}
	if !matchHit(ext, EventOnDone, "report.pdf") || matchHit(ext, EventOnDone, "song.mp3") {
		t.Fatal("precompiled onDone rule mismatch")
	}
}

// TestRunOnResolveConcurrent 同一扩展被多 goroutine 并发调用钩子：引擎内按
// 扩展串行化 goja.Runtime，每次调用各自拿到自己的 req（无跨调用串扰）。
func TestRunOnResolveConcurrent(t *testing.T) {
	eng := NewEngine(nil)
	dir := writeExt(t,
		`{"name":"c","author":"xd","version":"1","match":[{"event":"onResolve","pattern":"."}]}`,
		`var n = 0;
		 function onResolve(ctx) { n++; ctx.res.files = [{url: ctx.req.url, name: "f", size: n}]; }`)
	ext, err := eng.LoadExtension(dir)
	if err != nil {
		t.Fatalf("LoadExtension = %v, want nil", err)
	}
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			url := "https://h.example.com/" + strings.Repeat("x", i+1)
			for j := 0; j < 20; j++ {
				res, _, err := eng.RunOnResolve(ext, &ResourceRequest{URL: url})
				if err != nil {
					errs <- err
					return
				}
				if res == nil || len(res.Files) != 1 || res.Files[0].URL != url {
					errs <- fmt.Errorf("hook result cross-talk: got %+v, want url %q", res, url)
					return
				}
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

// TestExamplePanResolveDemo 真实跑通 examples/exts/pan-resolve-demo：httptest
// 扮演同源"网盘"（分享页 + login Set-Cookie + vip 回显），验证
// fetch 拉页 → 正则展开文件列表 → cookie get/set 全链路（R-20261207-010）。
func TestExamplePanResolveDemo(t *testing.T) {
	var logBuf strings.Builder
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/share/demo123":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<html><body>
<h1>Share demo123</h1>
<a class="dl" href="%s/d/movie.mkv" data-name="movie.mkv">movie.mkv</a>
<a class="dl" href="%s/d/album.zip" data-name="album.zip">album.zip</a>
</body></html>`, srv.URL, srv.URL)
		case "/login":
			w.Header().Set("Set-Cookie", "pan_token=tok999; Path=/")
			_, _ = w.Write([]byte("ok"))
		case "/vip":
			_, _ = w.Write([]byte("vip-cookie:" + r.Header.Get("Cookie")))
		case "/d/movie.mkv", "/d/album.zip":
			_, _ = w.Write([]byte("binary"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	eng := NewEngine(&logBuf)
	ext, err := eng.LoadExtension(filepath.Join("..", "..", "examples", "exts", "pan-resolve-demo"))
	if err != nil {
		t.Fatalf("LoadExtension(pan-resolve-demo) = %v, want nil", err)
	}
	if ext.Manifest.Name != "pan-resolve-demo" || ext.Manifest.Author != "xdownload" {
		t.Fatalf("manifest identity = %s/%s, want xdownload/pan-resolve-demo",
			ext.Manifest.Author, ext.Manifest.Name)
	}
	// 宿主覆写 baseURL 指向同源测试服务器（manifest 默认是占位域名）。
	ext.Settings["baseURL"] = srv.URL

	res, skipped, err := eng.RunOnResolve(ext, &ResourceRequest{
		URL: srv.URL + "/share/demo123",
	})
	if err != nil || skipped {
		t.Fatalf("RunOnResolve = %v/skipped=%v, want nil/false", err, skipped)
	}
	if len(res.Files) != 2 {
		t.Fatalf("files = %+v, want 2 direct links", res.Files)
	}
	want := map[string]string{
		srv.URL + "/d/movie.mkv": "movie.mkv",
		srv.URL + "/d/album.zip": "album.zip",
	}
	for _, f := range res.Files {
		if name, ok := want[f.URL]; !ok || name != f.Name {
			t.Fatalf("file = %+v, want entry of %v", f, want)
		}
	}
	// cookie 演示链路：Set-Cookie 回写可读；手动 vip cookie 随 fetch 上行。
	log := logBuf.String()
	if !strings.Contains(log, "pan-resolve: pan_token = tok999") {
		t.Fatalf("log missing Set-Cookie write-back read, log = %q", log)
	}
	if !strings.Contains(log, "vip-cookie:pan_token=tok999") || !strings.Contains(log, "vip=1") {
		t.Fatalf("log missing vip echo with both cookies, log = %q", log)
	}
}

// TestExamplePanResolveDemoRejectsForeignPages: match 规则限定 demo 只对
// http(s) 分享页触发，其余 URL skip 不报错。
func TestExamplePanResolveDemoRejectsForeignPages(t *testing.T) {
	eng := NewEngine(nil)
	ext, err := eng.LoadExtension(filepath.Join("..", "..", "examples", "exts", "pan-resolve-demo"))
	if err != nil {
		t.Fatalf("LoadExtension = %v, want nil", err)
	}
	_, skipped, err := eng.RunOnResolve(ext, &ResourceRequest{URL: "ftp://share.example/x"})
	if err != nil || !skipped {
		t.Fatalf("RunOnResolve(ftp) = %v/skipped=%v, want nil/true", err, skipped)
	}
}
