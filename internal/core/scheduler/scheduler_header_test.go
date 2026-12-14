package scheduler

// scheduler_header_test.go —— R-20261207-009：任务级自定义请求头注入链
// 调度层验收（httptest 断言探测/分片/HLS 全部请求携带任务头）。

import (
	"crypto/aes"
	"crypto/cipher"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/xdownload/xdownload/internal/core/persist"
)

// recordingServer 记录每个请求的 User-Agent/Referer/X-Task-Header/Range，
// 返回固定小内容（单分片，探测 + 分片各至少一跳）。
type recordingServer struct {
	srv  *httptest.Server
	mu   sync.Mutex
	reqs []http.Header
}

func newRecordingServer(t *testing.T, payload []byte) *recordingServer {
	t.Helper()
	rs := &recordingServer{}
	rs.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rs.mu.Lock()
		rs.reqs = append(rs.reqs, r.Header.Clone())
		rs.mu.Unlock()
		w.Header().Set("Accept-Ranges", "bytes")
		w.Write(payload)
	}))
	t.Cleanup(rs.srv.Close)
	return rs
}

func (rs *recordingServer) snapshot() []http.Header {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	out := make([]http.Header, len(rs.reqs))
	copy(out, rs.reqs)
	return out
}

func waitSettle(t *testing.T, s *Scheduler, id string) *Task {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if tk := s.Get(id); tk != nil && (tk.State == StateDone || tk.State == StateError) {
			return tk
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("task did not settle in 20s")
	return nil
}

// 验收②：分片下载请求携带自定义 UA/Referer/header（探测跳同样携带）。
func TestAddURIOptsHeadersOnAllRequests(t *testing.T) {
	payload := []byte("SEGMENT-HEADER-TEST-PAYLOAD")
	rs := newRecordingServer(t, payload)
	dir := t.TempDir()

	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	tk, err := s.AddURIOpts([]string{rs.srv.URL + "/f.bin"}, dir, "f.bin", TaskOpts{
		Header: map[string]string{
			"User-Agent":    "TaskUA/9.9",
			"Referer":       "https://pan.example.com/",
			"X-Task-Header": "yes",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(tk.ID); err != nil {
		t.Fatal(err)
	}
	tk = waitSettle(t, s, tk.ID)
	if tk.State != StateDone {
		t.Fatalf("task state = %s err=%s", tk.State, tk.ErrMsg)
	}
	reqs := rs.snapshot()
	if len(reqs) == 0 {
		t.Fatal("no requests observed")
	}
	for i, h := range reqs {
		if h.Get("User-Agent") != "TaskUA/9.9" {
			t.Fatalf("request #%d User-Agent = %q", i, h.Get("User-Agent"))
		}
		if h.Get("Referer") != "https://pan.example.com/" {
			t.Fatalf("request #%d Referer = %q", i, h.Get("Referer"))
		}
		if h.Get("X-Task-Header") != "yes" {
			t.Fatalf("request #%d X-Task-Header = %q", i, h.Get("X-Task-Header"))
		}
	}
	// 分片跳必须仍带引擎 Range 控制头（任务头不冲掉引擎控制头）
	sawRange := false
	for _, h := range reqs {
		if h.Get("Range") != "" {
			sawRange = true
		}
	}
	if !sawRange {
		t.Fatal("no request carried Range header — engine control headers lost")
	}
}

// 旧签名回归：AddURI（无 opts）任务 Header 为 nil，请求不带任何任务头。
func TestAddURILegacyNoHeader(t *testing.T) {
	payload := []byte("LEGACY-PAYLOAD")
	rs := newRecordingServer(t, payload)
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	tk, err := s.AddURI([]string{rs.srv.URL + "/f.bin"}, dir, "f.bin")
	if err != nil {
		t.Fatal(err)
	}
	if tk.Header != nil {
		t.Fatalf("legacy AddURI Header should be nil, got %v", tk.Header)
	}
	if err := s.Start(tk.ID); err != nil {
		t.Fatal(err)
	}
	tk = waitSettle(t, s, tk.ID)
	if tk.State != StateDone {
		t.Fatalf("task state = %s err=%s", tk.State, tk.ErrMsg)
	}
	for i, h := range rs.snapshot() {
		if h.Get("X-Task-Header") != "" || h.Get("Referer") != "" {
			t.Fatalf("request #%d 不应携带任务头", i)
		}
	}
}

// 验收③（调度层回环）：AddURIOpts 带头 → 落盘 → 新调度器 restore → Header 相等。
func TestHeaderPersistRestoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"User-Agent": "RT/1.0", "Referer": "https://r.example/"}
	tk, err := s.AddURIOpts([]string{"http://127.0.0.1:9/no-such.bin"}, dir, "rt.bin", TaskOpts{Header: want})
	if err != nil {
		t.Fatal(err)
	}
	s.persist(tk)
	s.store.Flush()
	s.Shutdown()

	s2, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Shutdown()
	got := s2.Get(tk.ID)
	if got == nil {
		t.Fatal("restored task missing")
	}
	if len(got.Header) != len(want) {
		t.Fatalf("restored Header = %v, want %v", got.Header, want)
	}
	for k, v := range want {
		if got.Header[k] != v {
			t.Fatalf("restored Header[%q] = %q, want %q", k, got.Header[k], v)
		}
	}
}

// 验收②（HLS 链）：AddHLSOpts 带 Referer → playlist + 分片请求全部携带。
func TestAddHLSOptsHeadersOnPlaylistAndSegments(t *testing.T) {
	const payload = "HLSPART"
	var segData []byte
	for i := 0; i < 2; i++ {
		segData = append(segData, payload...)
	}
	rs := &recordingServer{}
	mux := http.NewServeMux()
	mux.HandleFunc("/pl.m3u8", func(w http.ResponseWriter, r *http.Request) {
		rs.mu.Lock()
		rs.reqs = append(rs.reqs, r.Header.Clone())
		rs.mu.Unlock()
		fmt.Fprintf(w, "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXT-X-VERSION:3\n#EXT-X-MEDIA-SEQUENCE:0\n#EXTINF:1,\nseg0.ts\n#EXTINF:1,\nseg1.ts\n#EXT-X-ENDLIST\n")
	})
	mux.HandleFunc("/seg0.ts", func(w http.ResponseWriter, r *http.Request) {
		rs.mu.Lock()
		rs.reqs = append(rs.reqs, r.Header.Clone())
		rs.mu.Unlock()
		w.Write([]byte(payload))
	})
	mux.HandleFunc("/seg1.ts", func(w http.ResponseWriter, r *http.Request) {
		rs.mu.Lock()
		rs.reqs = append(rs.reqs, r.Header.Clone())
		rs.mu.Unlock()
		w.Write([]byte(payload))
	})
	rs.srv = httptest.NewServer(mux)
	t.Cleanup(rs.srv.Close)

	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	tk, err := s.AddHLSOpts([]string{rs.srv.URL + "/pl.m3u8"}, dir, "v.ts", TaskOpts{
		Header: map[string]string{
			"Referer":    "https://live.example/",
			"User-Agent": "HLSUA/1.0",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if tk.Kind != KindHLS {
		t.Fatalf("kind = %q", tk.Kind)
	}
	if err := s.Start(tk.ID); err != nil {
		t.Fatal(err)
	}
	tk = waitSettle(t, s, tk.ID)
	if tk.State != StateDone {
		t.Fatalf("task state = %s err=%s", tk.State, tk.ErrMsg)
	}
	reqs := rs.snapshot()
	if len(reqs) < 3 { // playlist + 2 分片
		t.Fatalf("expected >=3 requests (playlist+segments), got %d", len(reqs))
	}
	for i, h := range reqs {
		if h.Get("Referer") != "https://live.example/" || h.Get("User-Agent") != "HLSUA/1.0" {
			t.Fatalf("request #%d headers = UA %q Referer %q（任务头未注入 HLS 全链路）",
				i, h.Get("User-Agent"), h.Get("Referer"))
		}
	}
	// 产物拼接校验
	b, err := os.ReadFile(filepath.Join(dir, "v.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != string(segData) {
		t.Fatalf("merged output mismatch")
	}
}

// 终审新增：AES-128 密钥请求（fetchBytes 的 key 路径）同样带任务头——防盗链
// 站的 key URI 通常与清单同闸门。闸门式断言：playlist / key / 分片任一请求
// 缺头即 403，任务无法解出原始字节。
func TestAddHLSOptsHeadersOnKeyFetch(t *testing.T) {
	key := []byte("0123456789abcdef")
	iv := []byte("fedcba9876543210")
	block, _ := aes.NewCipher(key)
	var raw []byte
	enc := make([][]byte, 2)
	for i := range enc {
		b := make([]byte, 128)
		for j := range b {
			b[j] = byte((i*17 + j*5) % 249)
		}
		raw = append(raw, b...)
		enc[i] = make([]byte, len(b))
		// 每个分片独立加密器（CBC 持有 IV 链状态，复用会导致分片间 IV 漂移）
		cipher.NewCBCEncrypter(block, iv).CryptBlocks(enc[i], b)
	}
	var mu sync.Mutex
	perPath := map[string]int{}
	missing := 0 // 缺任务头的请求数（闸门触发次数）
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		perPath[r.URL.Path]++
		mu.Unlock()
		if r.Header.Get("Referer") != "https://live.example/" {
			mu.Lock()
			missing++
			mu.Unlock()
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/pl.m3u8":
			w.Write([]byte("#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:0\n" +
				"#EXT-X-KEY:METHOD=AES-128,URI=\"/key.bin\",IV=0x66656463626139383736353433323130\n" +
				"#EXTINF:2,\n/seg0.ts\n#EXTINF:2,\n/seg1.ts\n#EXT-X-ENDLIST\n"))
		case "/key.bin":
			w.Write(key)
		case "/seg0.ts":
			w.Write(enc[0])
		case "/seg1.ts":
			w.Write(enc[1])
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	tk, err := s.AddHLSOpts([]string{srv.URL + "/pl.m3u8"}, dir, "enc.ts", TaskOpts{
		Header: map[string]string{"Referer": "https://live.example/"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(tk.ID); err != nil {
		t.Fatal(err)
	}
	tk = waitSettle(t, s, tk.ID)
	if tk.State != StateDone {
		t.Fatalf("task state = %s err=%s", tk.State, tk.ErrMsg)
	}
	b, err := os.ReadFile(filepath.Join(dir, "enc.ts"))
	if err != nil || string(b) != string(raw) {
		t.Fatalf("解密拼接产物与原始字节不一致（err=%v, got %d bytes, want %d）", err, len(b), len(raw))
	}
	mu.Lock()
	defer mu.Unlock()
	for _, p := range []string{"/pl.m3u8", "/key.bin", "/seg0.ts", "/seg1.ts"} {
		if perPath[p] == 0 {
			t.Fatalf("%s 未被请求, per-path = %v", p, perPath)
		}
	}
	if missing != 0 {
		t.Fatalf("缺任务头的请求数 = %d（per-path %v）——HLS 链路有请求点未注入任务头", missing, perPath)
	}
}

// persist 层旧档兼容：无 headers 字段的历史 tasks.json 加载 → Headers nil 零行为。
func TestRestoreLegacyRowWithoutHeaders(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "db")
	if err := os.MkdirAll(db, 0o755); err != nil {
		t.Fatal(err)
	}
	legacy := `[{"id":"legacy1","uris":"[\"http://127.0.0.1:9/x.bin\"]","state":"done","dir":"X:\\d","out":"x.bin","total":10,"done":10,"etag":"","last_modified":"","created_at":1700000000,"updated_at":1700000000}]`
	if err := os.WriteFile(filepath.Join(db, "tasks.json"), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	store, err := persist.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	rows := store.All()
	if len(rows) != 1 {
		t.Fatalf("rows = %d", len(rows))
	}
	if rows[0].Headers != nil {
		t.Fatalf("legacy row Headers = %v, want nil（旧存档零行为）", rows[0].Headers)
	}

	// 终审补强：走调度器真实 restore() 路径复核（New → store.All → Task.Header），
	// 旧档任务恢复后 Header 为 nil，其余字段照常还原。
	s, err := New(dir, 2) // New 的 store 目录 = dir/db，即上面预置的旧档
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	tk := s.Get("legacy1")
	if tk == nil {
		t.Fatal("scheduler restore dropped legacy task")
	}
	if tk.Header != nil {
		t.Fatalf("restored legacy task Header = %v, want nil（旧档续传请求头零差异）", tk.Header)
	}
	if tk.State != StateDone || tk.Out != "x.bin" || len(tk.URIs) != 1 || tk.Total != 10 || tk.Done != 10 {
		t.Fatalf("restored legacy task = %+v", tk)
	}
}

// 终审新增：多源任务的"每一条 URI 探测"都带任务头——runTask 对全部 trusted
// 源逐条 ProbeHeaders 做一致性比对（注入清单第 3 处"multiuri 探测"）。
// 闸门式断言：任一请求缺头即 403，任务即无法完成；两源都必须被探测且全链路带头。
func TestAddURIOptsHeadersOnMultiURIProbe(t *testing.T) {
	payload := []byte("MULTI-URI-HEADER-PAYLOAD")
	var mu sync.Mutex
	perPath := map[string]int{}
	missing := 0 // 缺任务头的请求数（闸门触发次数）
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		perPath[r.URL.Path]++
		mu.Unlock()
		if r.Header.Get("Referer") != "https://pan.example.com/" || r.Header.Get("User-Agent") != "TaskUA/9.9" {
			mu.Lock()
			missing++
			mu.Unlock()
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Accept-Ranges", "bytes")
		w.Write(payload)
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	s, err := New(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	tk, err := s.AddURIOpts([]string{srv.URL + "/a.bin", srv.URL + "/b.bin"}, dir, "m.bin", TaskOpts{
		Header: map[string]string{"Referer": "https://pan.example.com/", "User-Agent": "TaskUA/9.9"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// 模拟 indexhub 发现的镜像源（TrustSuggested）：走第二个探测循环
	//（PickSuggested 一致性探测），与 trusted 源探测是两处独立注入点。
	if n := tk.pool.AddSuggested([]string{srv.URL + "/c.bin"}); n != 1 {
		t.Fatalf("AddSuggested = %d, want 1", n)
	}
	if err := s.Start(tk.ID); err != nil {
		t.Fatal(err)
	}
	tk = waitSettle(t, s, tk.ID)
	if tk.State != StateDone {
		t.Fatalf("task state = %s err=%s（多源探测/分片有请求缺任务头）", tk.State, tk.ErrMsg)
	}
	b, err := os.ReadFile(filepath.Join(dir, "m.bin"))
	if err != nil || string(b) != string(payload) {
		t.Fatalf("output = %q, err=%v, want payload", b, err)
	}
	mu.Lock()
	defer mu.Unlock()
	// trusted 两源（a/b）走第一个探测循环，suggested 镜像（c）走第二个——
	// 三条 URI 都必须被探测且全部请求带头。
	for _, p := range []string{"/a.bin", "/b.bin", "/c.bin"} {
		if perPath[p] == 0 {
			t.Fatalf("URI %s 未被探测, per-path = %v", p, perPath)
		}
	}
	// 全链路零缺头请求：第二源的探测若漏带头会吃 403 被降级，任务仍可经
	// 第一源完成——故必须断言"闸门触发次数为 0"，只看终态抓不到该回归。
	if missing != 0 {
		t.Fatalf("缺任务头的请求数 = %d（per-path %v）——multiuri 探测未注入任务头", missing, perPath)
	}
}
