package scheduler

// SEC-20261213 验收：Metalink SSRF 守卫的**接入面**（调度层）。
//
// 覆盖三处接入点：
//   - 清单里 `<url>` 指向私网 → 剔除、任务只剩公网镜像、日志
//     `metalink-url-blocked=n`；
//   - 清单里 `<metaurl>` 指向私网 → 一律不取（硬拒绝），无可用镜像时不建任务；
//   - 清单**自身地址**指向私网 → 硬失败（不建任务、不发请求）。
//
// 离线：清单由 httptest 提供（127.0.0.1），故本包测试进程内放开**回环**判定；
// 私网 10/8、192.168/16 与全部变形地址的严格判定在 metalink 包用例里验证。

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/xdownload/xdownload/internal/core/metalink"
)

// RV-20261213（复审 P3）：metalink 包原来导出 SetTestAllowLoopback(bool) 供
// 跨包测试调用，该符号会随发布二进制一起发出去，已删除。现在的测试开关是
// 「环境变量 XD_TEST_ALLOW_LOOPBACK=1 + testing.Testing()」双闸：
//   - 环境变量必须在 m.Run() 之前设置（init 阶段可设，但 t.Setenv 只能作用于
//     单个用例，本包 4 个用例都要，故统一放 TestMain）；
//   - testing.Testing() 在 go test 二进制里恒为真（cmd/link 的 -X 设置），
//     生产进程为假，因此生产语义下回环照旧被拒（守护用例见 metalink 包
//     TestLoopbackBlockedInProductionSemantics）。
func TestMain(m *testing.M) {
	if err := os.Setenv("XD_TEST_ALLOW_LOOPBACK", "1"); err != nil {
		panic("设置测试回环开关失败: " + err.Error())
	}
	os.Exit(m.Run())
}

// mixedURLDoc 一个 <file>：1 私网 + 2 公网镜像（验收主用例）。
const mixedURLDoc = `<?xml version="1.0" encoding="UTF-8"?>
<metalink xmlns="urn:ietf:params:xml:ns:metalink">
  <file name="mix.iso" size="10">
    <hash type="sha-256">cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc</hash>
    <url priority="1">https://m1.example.com/mix.iso</url>
    <url priority="2">http://192.168.1.66/mix.iso</url>
    <url priority="3">https://m2.example.com/mix.iso</url>
  </file>
</metalink>`

// privateMetaURLDoc 只有一个私网 metaurl（没有 <url>）：必须硬失败、不建任务。
const privateMetaURLDoc = `<metalink xmlns="urn:ietf:params:xml:ns:metalink">
  <file name="only.tor">
    <metaurl mediatype="torrent">http://10.1.2.3/t.torrent</metaurl>
  </file>
</metalink>`

// 私网镜像剔除：任务 URIs 只含 2 个公网地址，日志 metalink-url-blocked=1。
func TestMetaLinkSSRFFiltersPrivateMirrors(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/mixed.meta4", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/metalink4+xml")
		io.WriteString(w, mixedURLDoc)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	logs := captureMetaLinkLog(t)

	s, err := New(t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	task, err := s.AddURIOpts([]string{srv.URL + "/mixed.meta4"}, "", "", TaskOpts{})
	if err != nil {
		t.Fatalf("AddURIOpts: %v", err)
	}
	want := []string{
		"https://m1.example.com/mix.iso",
		"https://m2.example.com/mix.iso",
	}
	if len(task.URIs) != len(want) {
		t.Fatalf("URIs = %v, want %v（私网镜像必须被剔除）", task.URIs, want)
	}
	for i := range want {
		if task.URIs[i] != want[i] {
			t.Fatalf("URIs[%d] = %q, want %q（保持 priority 升序）", i, task.URIs[i], want[i])
		}
	}
	for _, u := range task.URIs {
		if strings.Contains(u, "192.168.1.66") {
			t.Fatalf("私网地址不得进入任务: %v", task.URIs)
		}
	}
	if got := len(task.pool.Pick()); got != 2 {
		t.Fatalf("pool 源数 = %d, want 2（只入池公网镜像）", got)
	}
	line := logs()
	if !strings.Contains(line, "metalink-url-blocked=1") {
		t.Fatalf("日志缺 metalink-url-blocked=1:\n%s", line)
	}
	if !strings.Contains(line, "private=1") {
		t.Fatalf("日志缺原因分类 private=1:\n%s", line)
	}
	t.Logf("阻断日志样例: %s", logLineWith(line, "metalink-url-blocked="))
	// 清单自身是 127.0.0.1（回环在测试进程内放行），不应触发 manifest 拒绝。
	if strings.Contains(line, "metalink-ssrf-reject=manifest") {
		t.Fatalf("清单自身地址不应被拒:\n%s", line)
	}
}

// 私网 metaurl：一律不取，且无可用镜像时不建任务（硬失败）。
func TestMetaLinkSSRFPrivateMetaURLHardFails(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/meta-only.meta4", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/metalink4+xml")
		io.WriteString(w, privateMetaURLDoc)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	logs := captureMetaLinkLog(t)

	s, err := New(t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	_, err = s.AddURIOpts([]string{srv.URL + "/meta-only.meta4"}, "", "", TaskOpts{})
	if err == nil {
		t.Fatal("私网 metaurl 的 <file> 必须硬失败（不得建任务）")
	}
	if rows := s.List(nil); len(rows) != 0 {
		t.Fatalf("不得落任务: %+v", rows)
	}
	line := logs()
	if !strings.Contains(line, "metalink-ssrf-reject=metaurl") {
		t.Fatalf("日志缺 metaurl 拒绝记录:\n%s", line)
	}
	if !strings.Contains(line, "metalink-url-blocked=1") {
		t.Fatalf("日志缺 metalink-url-blocked=1:\n%s", line)
	}
}

// 清单自身地址是私网：硬失败、不建任务、不起请求。
func TestMetaLinkSSRFPrivateManifestHardFails(t *testing.T) {
	logs := captureMetaLinkLog(t)
	s, err := New(t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	cases := []struct {
		name string
		url  string
	}{
		{"点分私网", "http://10.9.9.9/x.meta4"},
		{"十六进制私网", "http://0x0a000001/x.meta4"}, // 10.0.0.1
		{"链路本地元数据", "http://169.254.169.254/latest/x.meta4"},
		// 回环形态（如 `http://2130706433/x.meta4`）在本包测试进程内被开关放行
		// （httptest 需要），严格判定见 metalink/guard_test.go 的变形用例。
	}
	for _, c := range cases {
		_, aerr := s.AddURIOpts([]string{c.url}, "", "", TaskOpts{MetaLinkContentType: "application/metalink4+xml"})
		if aerr == nil {
			t.Fatalf("%s：清单地址必须被 SSRF 守卫拒绝", c.name)
		}
		if !errors.Is(aerr, metalink.ErrURLPrivateIP) {
			t.Fatalf("%s：err = %v, want ErrURLPrivateIP", c.name, aerr)
		}
	}
	if rows := s.List(nil); len(rows) != 0 {
		t.Fatalf("被拒的清单不得建任务: %+v", rows)
	}
	if !strings.Contains(logs(), "metalink-ssrf-reject=manifest") {
		t.Fatalf("日志缺 manifest 拒绝记录:\n%s", logs())
	}
}

// 拨号层再判**确实接在线路上**：metalinkClient 的拨号器对私网字面量直接拒，
// 且日志里能拿到 metalink-ssrf-block=…（不是只有静态判定在起作用）。
func TestMetaLinkClientDialGuardWired(t *testing.T) {
	logs := captureMetaLinkLog(t)
	s, err := New(t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	client := s.metalinkClient()
	if client == nil {
		t.Fatal("metalinkClient 不得返回 nil")
	}
	req, err := http.NewRequest(http.MethodGet, "http://10.255.255.1:9/never-fetched", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, derr := client.Do(req)
	if derr == nil {
		resp.Body.Close()
		t.Fatal("私网字面量的拨号必须被拒")
	}
	if !errors.Is(derr, metalink.ErrURLPrivateIP) {
		t.Fatalf("err = %v, want ErrURLPrivateIP（拨号层判定）", derr)
	}
	line := logs()
	if !strings.Contains(line, "metalink-ssrf-block=host=10.255.255.1") {
		t.Fatalf("日志缺拨号层阻断记录:\n%s", line)
	}
	if !strings.Contains(line, "reason=private") {
		t.Fatalf("日志缺 reason=private:\n%s", line)
	}
	t.Logf("拨号层阻断样例: %s", logLineWith(line, "metalink-ssrf-block="))
}

// logLineWith 取日志里第一条包含 marker 的行（测试辅助：把样例打进 -v 输出）。
func logLineWith(logs, marker string) string {
	for _, l := range strings.Split(logs, "\n") {
		if strings.Contains(l, marker) {
			return strings.TrimSpace(l)
		}
	}
	return ""
}
