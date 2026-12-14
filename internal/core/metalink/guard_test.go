package metalink

// SEC-20261213 验收：Metalink SSRF 守卫。
//
// 全部离线：静态判定是纯字符串；拨号层用**注入的 Resolver/Dial**桩，
// httptest 只在本机回环起服务（守卫在拨号前就拒绝，连接根本不会建立）。

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// 变形 IP 的准入判据：这些写法在浏览器/inet_aton 眼里都是 127.0.0.1，
// net.ParseIP 却只认其中两三种——必须由 parseHostIP 归一化后拒掉。
func TestCheckURLDeformedPrivateIPv4(t *testing.T) {
	cases := []struct {
		name string
		url  string
	}{
		{"十进制整数", "http://2130706433/"},
		{"十六进制", "http://0x7f000001/"},
		{"八进制单零", "http://0177.0.0.1/"},
		{"八进制双零", "http://00177.0.0.1/"},
		{"混合进制2段", "http://127.1/"},
		{"混合进制3段", "http://127.0.1/"},
		{"带尾点", "http://127.0.0.1./"},
		{"IPv6映射", "http://[::ffff:127.0.0.1]/"},
		{"URL编码", "http://%31%32%37.0.0.1/"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := CheckURL(c.url)
			if !errors.Is(err, ErrURLPrivateIP) {
				t.Fatalf("CheckURL(%q) = %v, want ErrURLPrivateIP", c.url, err)
			}
			// 变形同样不能漏到「下载目标」角色上。
			if derr := CheckDownloadURL(c.url); !errors.Is(derr, ErrURLPrivateIP) {
				t.Fatalf("CheckDownloadURL(%q) = %v, want ErrURLPrivateIP", c.url, derr)
			}
			// 十进制整数（2130706433）必须真的归一化为 127.0.0.1 而不是被判成域名。
			if ip, ok := parseHostIP(hostOf(t, c.url)); !ok || !ip.Equal(net.IPv4(127, 0, 0, 1)) {
				t.Fatalf("parseHostIP(%q) = %v,%v, want 127.0.0.1,true", c.url, ip, ok)
			}
		})
	}
}

// 私网/回环/链路本地/未指定：每个网段各一条。
func TestCheckURLPrivateRanges(t *testing.T) {
	urls := []string{
		"http://127.0.0.1/",           // 127/8
		"http://[::1]/",               // ::1
		"http://0.0.0.0/",             // 0.0.0.0
		"http://0.1.2.3/",             // 0/8
		"http://10.1.2.3/",            // 10/8
		"http://172.16.0.9/",          // 172.16/12
		"http://172.31.255.254/",      // 172.16/12 上界
		"http://192.168.1.1/",         // 192.168/16
		"http://169.254.169.254/",     // 链路本地（云元数据）
		"http://[fc00::1]/",           // fc00::/7
		"http://[fd12:3456::1]/",      // fc00::/7 内
		"http://[fe80::1]/",           // fe80::/10
		"http://[0:0:0:0:0:0:0:1]/",   // ::1 全写
		"http://[::ffff:10.0.0.1]/",   // 映射到 10/8
		"http://2130706433/a/b.meta4", // 带路径的十进制形态
	}
	for _, u := range urls {
		if err := CheckURL(u); !errors.Is(err, ErrURLPrivateIP) {
			t.Fatalf("CheckURL(%q) = %v, want ErrURLPrivateIP", u, err)
		}
	}
}

// 公网必须放行（守卫不能把正常清单判死）。
func TestCheckURLPublicAllowed(t *testing.T) {
	urls := []string{
		"http://1.1.1.1/x.bin",
		"https://8.8.8.8/x.bin",
		"https://[2606:4700::1111]/x.bin",
		"https://mirror-a.example.com/example.iso", // 域名：静态阶段不解析
		"http://m1.example.com:8080/a.meta4?x=1#f",
		"https://172.32.0.1/x.bin", // 172.16/12 之外，属公网
		"https://11.0.0.1/x.bin",   // 10/8 之外
	}
	for _, u := range urls {
		if err := CheckURL(u); err != nil {
			t.Fatalf("CheckURL(%q) = %v, want nil（公网/域名放行）", u, err)
		}
	}
}

// userinfo：`http://example.com@127.0.0.1/` 这类「看着像域名、实际连回环」的
// 写法必须在 userinfo 或私网任一处被拒（本实现先判 userinfo）。
func TestCheckURLUserinfo(t *testing.T) {
	cases := map[string]error{
		"http://example.com@127.0.0.1/":         ErrURLUserinfo,
		"http://user:pass@mirror.example.com/x": ErrURLUserinfo,
		"https://a:b@10.0.0.1/x":                ErrURLUserinfo,
	}
	for u, want := range cases {
		err := CheckURL(u)
		if !errors.Is(err, want) {
			t.Fatalf("CheckURL(%q) = %v, want %v", u, err, want)
		}
	}
}

// 非网络 scheme 一律 ErrURLScheme。
func TestCheckURLBadScheme(t *testing.T) {
	urls := []string{
		"file:///etc/passwd",
		"file://localhost/C:/x.meta4",
		"data:text/plain,x",
		"javascript:alert(1)",
		"gopher://127.0.0.1:6379/_INFO",
		"vbscript:msgbox",
		"//host/x.bin", // 协议相对：解析后无 scheme
		"/local/rel.meta4",
		"",
	}
	for _, u := range urls {
		err := CheckURL(u)
		if !errors.Is(err, ErrURLScheme) && !errors.Is(err, ErrURLHost) {
			t.Fatalf("CheckURL(%q) = %v, want ErrURLScheme/ErrURLHost", u, err)
		}
	}
}

// ftp 的角色差异：能当下载目标，不能当清单/metaurl 的获取地址。
func TestCheckURLFTPRoleSplit(t *testing.T) {
	u := "ftp://mirror.example.com/pub/x.bin"
	if err := CheckURL(u); !errors.Is(err, ErrURLScheme) {
		t.Fatalf("CheckURL(ftp) = %v, want ErrURLScheme（清单/metaurl 只允许 http/https）", err)
	}
	if err := CheckDownloadURL(u); err != nil {
		t.Fatalf("CheckDownloadURL(ftp) = %v, want nil（下载目标允许 ftp）", err)
	}
	// ftp 指向私网：下载目标同样要拒。
	if err := CheckDownloadURL("ftp://10.0.0.1/x.bin"); !errors.Is(err, ErrURLPrivateIP) {
		t.Fatalf("CheckDownloadURL(ftp私网) = %v, want ErrURLPrivateIP", err)
	}
}

// parseHostIP：归一化矩阵（含「不是 IP」的域名必须返回 false）。
func TestParseHostIP(t *testing.T) {
	cases := []struct {
		host string
		want string // "" = 不是 IP 字面量
	}{
		{"2130706433", "127.0.0.1"},
		{"0x7f000001", "127.0.0.1"},
		{"0X7F000001", "127.0.0.1"},
		{"0177.0.0.1", "127.0.0.1"},
		{"00177.0.0.1", "127.0.0.1"},
		{"127.1", "127.0.0.1"},
		{"127.0.1", "127.0.0.1"},
		{"127.0.0.1.", "127.0.0.1"},
		{"[::ffff:127.0.0.1]", "127.0.0.1"},
		{"::ffff:7f00:1", "127.0.0.1"},
		{"%31%32%37.0.0.1", "127.0.0.1"},
		{"3232235777", "192.168.1.1"},
		{"0xc0.0xa8.0.1", "192.168.0.1"},
		{"[fe80::1%25eth0]", "fe80::1"},
		{"1.1.1.1", "1.1.1.1"},
		{"2606:4700::1111", "2606:4700::1111"},
		{"example.com", ""},
		{"mirror-a.example.com", ""},
		{"localhost", ""}, // 域名：静态阶段不判，交拨号守卫
		{"256.1.1.1", ""}, // 越界 → 非法 IP 形态
		{"1.2.3.4.5", ""}, // 段数越界
		{"", ""},
		{"-1", ""},
	}
	for _, c := range cases {
		ip, ok := parseHostIP(c.host)
		if c.want == "" {
			if ok {
				t.Fatalf("parseHostIP(%q) = %v,true, want false（不是 IP 字面量）", c.host, ip)
			}
			continue
		}
		if !ok || !ip.Equal(net.ParseIP(c.want)) {
			t.Fatalf("parseHostIP(%q) = %v,%v, want %s,true", c.host, ip, ok, c.want)
		}
	}
}

// ---- 拨号层再判（DNS rebinding）-------------------------------------------

// stubDial 记录拨号目标并返回一个假连接（不触网）。
type stubDial struct {
	calls []string
}

func (s *stubDial) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	s.calls = append(s.calls, addr)
	c1, c2 := net.Pipe()
	_ = c2.Close()
	return c1, nil
}

// 关键用例：域名静态看起来是普通域名，解析结果却是 127.0.0.1 → 拨号层必须拒。
func TestDialGuardBlocksRebinding(t *testing.T) {
	var lines []string
	sd := &stubDial{}
	g := &DialGuard{
		Resolve: func(ctx context.Context, host string) ([]net.IP, error) {
			if host != "rebind.test" {
				return nil, fmt.Errorf("unexpected host %q", host)
			}
			return []net.IP{net.IPv4(127, 0, 0, 1)}, nil
		},
		Dial: sd.dial,
		Logf: func(line string) { lines = append(lines, line) },
	}
	_, err := g.DialContext(context.Background(), "tcp", "rebind.test:80")
	if !errors.Is(err, ErrURLPrivateIP) {
		t.Fatalf("DialContext = %v, want ErrURLPrivateIP", err)
	}
	if len(sd.calls) != 0 {
		t.Fatalf("被拒后不得真正拨号，got %v", sd.calls)
	}
	if len(lines) != 1 {
		t.Fatalf("必须记一条阻断日志，got %v", lines)
	}
	want := "metalink-ssrf-block=host=rebind.test resolved=127.0.0.1 reason=loopback"
	if lines[0] != want {
		t.Fatalf("日志行 = %q, want %q", lines[0], want)
	}
}

// 解析到公网 → 放行，并且**拨号用的是已判定的 IP**（不给系统解析器第二次机会）。
func TestDialGuardDialsResolvedPublicIP(t *testing.T) {
	sd := &stubDial{}
	g := &DialGuard{
		Resolve: func(ctx context.Context, host string) ([]net.IP, error) {
			return []net.IP{net.IPv4(1, 1, 1, 1)}, nil
		},
		Dial: sd.dial,
	}
	if _, err := g.DialContext(context.Background(), "tcp", "rebind.test:80"); err != nil {
		t.Fatalf("DialContext = %v, want nil（公网放行）", err)
	}
	if len(sd.calls) != 1 || sd.calls[0] != "1.1.1.1:80" {
		t.Fatalf("拨号目标 = %v, want [1.1.1.1:80]（钉住已判定 IP）", sd.calls)
	}
}

// 字面量私网 IP 的拨号（不依赖解析器）同样要拒：`2130706433` 这种形态
// 直接出现在 URL 里时，DialContext 收到的就是它。
func TestDialGuardBlocksLiteralDeformedIP(t *testing.T) {
	sd := &stubDial{}
	g := &DialGuard{Dial: sd.dial}
	for _, addr := range []string{"2130706433:80", "0x7f000001:80", "0177.0.0.1:80", "[::ffff:127.0.0.1]:80"} {
		if _, err := g.DialContext(context.Background(), "tcp", addr); !errors.Is(err, ErrURLPrivateIP) {
			t.Fatalf("DialContext(%q) = %v, want ErrURLPrivateIP", addr, err)
		}
	}
	if len(sd.calls) != 0 {
		t.Fatalf("被拒后不得真正拨号，got %v", sd.calls)
	}
}

// GuardClient 端到端：请求一个「解析到 127.0.0.1」的域名，守卫在拨号层拒绝，
// httptest 服务一次都没被打到（证明请求没有发出去）。
func TestGuardClientBlocksRebindingRequest(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Write([]byte("should-not-be-served"))
	}))
	defer srv.Close()
	_, port, err := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	client := GuardClient(&http.Client{Timeout: 5 * time.Second}, &DialGuard{
		Resolve: func(ctx context.Context, host string) ([]net.IP, error) {
			return []net.IP{net.IPv4(127, 0, 0, 1)}, nil
		},
		Logf: func(line string) { lines = append(lines, line) },
	})
	req, err := http.NewRequest(http.MethodGet, "http://rebind.test:"+port+"/x.bin", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, derr := client.Do(req)
	if derr == nil {
		if resp != nil {
			resp.Body.Close()
		}
		t.Fatal("DNS rebinding 目标必须被拨号层拒绝")
	}
	if !errors.Is(derr, ErrURLPrivateIP) {
		t.Fatalf("err = %v, want ErrURLPrivateIP", derr)
	}
	if got := atomic.LoadInt32(&hits); got != 0 {
		t.Fatalf("httptest 命中数 = %d, want 0（请求不得发出）", got)
	}
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "metalink-ssrf-block=host=rebind.test resolved=127.0.0.1") {
		t.Fatalf("阻断日志 = %v", lines)
	}
}

// 测试开关：放开回环后 127.0.0.1 通过（既有 httptest 用例依赖这一点），
// 但私网仍然被拒（开关不能顺手把整层守卫关掉）。
//
// RV-20261213（复审 P3）：开关从导出的 SetTestAllowLoopback(bool) 改为
// 「环境变量 XD_TEST_ALLOW_LOOPBACK=1 + testing.Testing()」双闸，故这里用
// t.Setenv 打开、t.Cleanup 自动复位（不再有可被生产代码调用的导出符号）。
func TestTestAllowLoopbackOnlyOpensLoopback(t *testing.T) {
	t.Setenv(envTestAllowLoopback, "1")
	if err := CheckURL("http://127.0.0.1:8080/x.meta4"); err != nil {
		t.Fatalf("放开回环后 127.0.0.1 应通过，got %v", err)
	}
	if err := CheckURL("http://2130706433/x.meta4"); err != nil {
		t.Fatalf("放开回环后十进制回环形态也应通过，got %v", err)
	}
	if err := CheckURL("http://10.0.0.1/x.meta4"); !errors.Is(err, ErrURLPrivateIP) {
		t.Fatalf("开关不得放开私网，got %v", err)
	}
	if err := CheckURL("http://169.254.169.254/latest/meta-data/"); !errors.Is(err, ErrURLPrivateIP) {
		t.Fatalf("开关不得放开链路本地，got %v", err)
	}
}

// RV-20261213（复审 P3 验收）：**生产语义下回环仍被拒**。
//
// 两道闸缺一不可，本用例逐条钉住：
//   - 环境变量未设 → 回环（含变形形态）与拨号层一律拒绝；
//   - 环境变量=1 但 inTest=false（= go build 产物，testing.Testing() 为 false）
//     → 仍不放行。把 loopbackAllowedForTest 里的 inTest 条件去掉，本用例立即红。
func TestLoopbackBlockedInProductionSemantics(t *testing.T) {
	unsetEnvForTest(t, envTestAllowLoopback)

	for _, raw := range []string{"http://127.0.0.1/", "http://[::1]/", "http://2130706433/"} {
		if err := CheckURL(raw); !errors.Is(err, ErrURLPrivateIP) {
			t.Fatalf("%s：生产语义下回环必须被拒，got %v", raw, err)
		}
	}
	dg := &DialGuard{Resolve: func(context.Context, string) ([]net.IP, error) {
		return []net.IP{net.IPv4(127, 0, 0, 1)}, nil
	}}
	if _, err := dg.DialContext(context.Background(), "tcp", "rebind.test:80"); !errors.Is(err, ErrURLPrivateIP) {
		t.Fatalf("拨号层应拒回环，got %v", err)
	}

	// 篡改环境变量：生产二进制（inTest=false）依旧不放行。
	t.Setenv(envTestAllowLoopback, "1")
	if loopbackAllowedForTest(false) {
		t.Fatal("inTest=false（go build 产物）时环境变量不得放行回环")
	}
	// 对照：测试进程内 inTest=true，闸门才打开——证明上面不是"闸门坏了"。
	if !loopbackAllowedForTest(true) {
		t.Fatal("inTest=true 且环境变量=1 时应放行回环")
	}
}

// unsetEnvForTest 真正删除环境变量（t.Setenv 只能设值，不能表达"未设置"），
// 用例结束按原状态恢复。
func unsetEnvForTest(t *testing.T, key string) {
	t.Helper()
	old, had := os.LookupEnv(key)
	if err := os.Unsetenv(key); err != nil {
		t.Fatalf("os.Unsetenv(%s): %v", key, err)
	}
	t.Cleanup(func() {
		if had {
			_ = os.Setenv(key, old)
		}
	})
}

// hostOf 取 URL 的主机位（测试辅助；先还原 authority 的百分号编码，
// 与 checkURL 的归一化顺序一致）。
func hostOf(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(decodeAuthorityEscapes(raw))
	if err != nil {
		t.Fatalf("url parse %q: %v", raw, err)
	}
	return u.Hostname()
}
