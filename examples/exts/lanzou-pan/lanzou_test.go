package lanzoupan

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/xdownload/xdownload/internal/ext"
)

// 本文件是 R-20261207-015 的 mock 单测（终审 2026-12-08 按真实站点逐跳抓包
// 重铸）：httptest 完整模拟蓝奏云真实链路——
//
//	acw_sc__v2 JS 反爬挑战 → 分享页 → iframe 签名子页(/fn?…) → POST
//	/ajaxfiles.php?file=N（签名页自己的 ajax 声明）→ dom + /file/ + url
//
// 经 internal/ext.Engine 真实加载 examples/exts/lanzou-pan 并断言展开结果。
// 挑战闸按真实 WAF 语义应答：没有与本次下发 acw_tc 配对的有效 acw_sc__v2，
// 即返回挑战页并轮换 arg1；「唯一正确 cookie」由 Go 侧参考实现 acwReference
// （与 index.js 求解器相互独立）计算。另保留旧版无挑战/ajaxm.php 形态路由。

const testUA = "XDownload-LanzouTest/1.0"

// 真实挑战页(acw_sc__v2)的固定要素（2026-12-08 抓包，golden 样本见
// testdata/acw_challenge_real.html）：置换表 m、通用密钥 p、混淆器字母表。
var acwPos = []int{0xf, 0x23, 0x1d, 0x18, 0x21, 0x10, 0x1, 0x26, 0xa, 0x9, 0x13, 0x1f, 0x28, 0x1b, 0x16, 0x17, 0x19, 0xd, 0x6, 0xb, 0x27, 0x12, 0x14, 0x8, 0xe, 0x15, 0x20, 0x1a, 0x2, 0x1e, 0x7, 0x4, 0x11, 0x5, 0x3, 0x1c, 0x22, 0x25, 0xc, 0x24}

const acwDefaultKey = "3000176000856006061501533003690027800375"

const acwAlphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789+/="

// acwCustomKey 供「密钥必须从页面解析」用例：与默认值不同，求解器若退回
// 兜底常量则解不出正确 cookie。
const acwCustomKey = "0123456789abcdef0123456789abcdef01234567"

// acwPos0 是旧式 0 基挑战页的置换表（值域 0..39）。真实新式表的 0x28(=40)
// 只在 1 基下合法，合成 0 基页若沿用会越界。
var acwPos0 = func() []int {
	p0 := make([]int, len(acwPos))
	for i, p := range acwPos {
		p0[i] = p % 40
	}
	return p0
}()

// acwReference 是挑战求解的 Go 侧参考实现（与 index.js 求解器相互独立）：
// q[z] = arg1[m[z] - base]，v = hex(q) 逐字节异或 hex(key)。
func acwReference(arg1, key string, oneBased bool) string {
	pos := acwPos
	if !oneBased {
		pos = acwPos0
	}
	q := make([]byte, len(pos))
	for z, p := range pos {
		src := p
		if oneBased {
			src--
		}
		if src >= 0 && src < len(arg1) {
			q[z] = arg1[src]
		}
	}
	u := string(q)
	var b strings.Builder
	for i := 0; i+1 < len(u) && i+1 < len(key); i += 2 {
		x, _ := strconv.ParseUint(u[i:i+2], 16, 32)
		y, _ := strconv.ParseUint(key[i:i+2], 16, 32)
		fmt.Fprintf(&b, "%02x", x^y)
	}
	return b.String()
}

// obfEncode 是混淆器字符串数组所用 base64 的编码器（标准算法、仅字母表不同），
// 用于合成挑战页里的密钥字面量。
func obfEncode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i += 3 {
		var c [3]byte
		n := copy(c[:], s[i:])
		b.WriteByte(acwAlphabet[c[0]>>2])
		b.WriteByte(acwAlphabet[((c[0]&0x03)<<4)|(c[1]>>4)])
		if n >= 2 {
			b.WriteByte(acwAlphabet[((c[1]&0x0f)<<2)|(c[2]>>6)])
		} else {
			b.WriteByte('=')
		}
		if n >= 3 {
			b.WriteByte(acwAlphabet[c[2]&0x3f])
		} else {
			b.WriteByte('=')
		}
	}
	return b.String()
}

// acwChallengePage 合成与真实挑战页同构的挑战页：var arg1、十六进制置换表、
// 自定义 base64 字面量字符串数组（密钥与无关字面量混排）、置换基比较式。
func acwChallengePage(arg1, key string, textOneBased, table0 bool) string {
	// textOneBased:比较式文本声明的基;table0:页面置换表是否为 0 基值域表。
	// 两者可独立组合(检测失灵用例:文本说 0 基、表却是 1 基表)。
	oneBased := textOneBased
	cmp := "m[z]==x&&(q[z]=y)" // 旧式 0 基
	if oneBased {
		cmp = "m[z]==x+0x1&&(q[z]=y)" // 新式 1 基
	}
	lits := []string{
		obfEncode("while (true) {}"), "C3rYAw5N", obfEncode(key),
		obfEncode(";max-age=3600;path=/;"), obfEncode("cookie"), "245424FHTLsI",
		obfEncode("acw_sc__v2="), obfEncode("toString"),
	}
	table := acwPos
	if table0 {
		table = acwPos0 // 旧式 0 基页用值域 0..39 的表
	}
	pos := make([]string, len(table))
	for i, p := range table {
		pos[i] = "0x" + strconv.FormatInt(int64(p), 16)
	}
	return "<html><script>var arg1='" + arg1 + "';(function(a,c){var G=a0j,d=a();while(!![]){try{var e=-parseInt(G(0x117))/0x1;c(++d);}catch(d){}}(a0i,0x15c));" +
		"function a0i(){var N=['" + strings.Join(lits, "','") + "'];a0i=function(){return N;};return a0i();}" +
		"for(var m=[" + strings.Join(pos, ",") + "],p=L(0x115),q=[],u='',v='',w=L(0x116),x=0x0;x<arg1[w];x++)" +
		"for(var y=arg1[x],z=0x0;z<m[w];z++)" + cmp + ";" +
		"document[L(0x121)]='acw_sc__v2='+v+L(0x120);</script></html>"
}

// TestACWReferenceKnownAnswer 把参考实现钉在两组真实抓包的 (arg1 → cookie)
// 上——两份 cookie 均被真实 WAF 接受（2026-12-08）。参考实现若漂移，后面
// 所有依赖它的闸口断言都会失去意义。
func TestACWReferenceKnownAnswer(t *testing.T) {
	cases := []struct{ arg1, want string }{
		{"007B4C9F031E265C93E511A7CDB31B01A8BC24CD", "6b17bb643065bb1cc4d4c20c511e629bb3f38199"},
		{"08A718ED763B8D5C8A3B3497154D19B4AFB395F2", "6b17bb6567be444f1e96fbeee346e0e7a62dfac6"},
	}
	for _, c := range cases {
		if got := acwReference(c.arg1, acwDefaultKey, true); got != c.want {
			t.Fatalf("acwReference(%s) = %s, want %s", c.arg1, got, c.want)
		}
	}
}

// lanzouReq 记录一次被捕获的请求（方法/URI/UA/Referer/Cookie/原始 body），
// 供断言「fetch 指定 UA 与 Referer」「Cookie jar 逐请求携带」。
type lanzouReq struct {
	method, uri, ua, referer, cookie, body string
}

// chalGate 一个受挑战闸保护的路径组的 WAF 状态。
type chalGate struct {
	pageOneBased  bool   // 挑战页文本声明的置换基
	validOneBased bool   // 闸校验采用的置换基（与 pageOneBased 不同 = 检测失灵,逼出换基重试）
	table0        bool   // 页面置换表为 0 基值域表(与 validOneBased=false 配套)
	key           string // 挑战页内嵌（闸校验所用）密钥
	golden        bool   // 挑战页原文使用 testdata 真实样本
	never         bool   // 永不放行:每次挑战后换密钥（模拟算法/密钥轮换）
	arg1          string // 当前挑战的 arg1
	tc            int    // 与当前挑战配对的 acw_tc
	issued        int    // 已下发挑战次数
	passed        int    // 已放行次数
}

type lzMock struct {
	srv        *httptest.Server
	mu         sync.Mutex
	reqs       []lanzouReq
	gates      map[string]*chalGate
	goldenArg1 string
}

// passLocked 判定请求是否携带与当前挑战配对的有效 cookie。
func (m *lzMock) passLocked(g *chalGate, r *http.Request) bool {
	if g.arg1 == "" {
		return false
	}
	sc, err1 := r.Cookie("acw_sc__v2")
	tc, err2 := r.Cookie("acw_tc")
	if err1 != nil || err2 != nil {
		return false
	}
	n, _ := strconv.Atoi(tc.Value)
	return n == g.tc && sc.Value == acwReference(g.arg1, g.key, g.validOneBased)
}

// issueLocked 下发一次新挑战：轮换 arg1、下发配对的 acw_tc，返回挑战页正文。
func (m *lzMock) issueLocked(w http.ResponseWriter, g *chalGate) string {
	g.issued++
	g.tc++
	if g.golden {
		g.arg1 = m.goldenArg1
	} else {
		sum := sha1.Sum([]byte(strconv.Itoa(g.tc) + "/" + strconv.Itoa(g.issued)))
		g.arg1 = strings.ToUpper(hex.EncodeToString(sum[:]))
	}
	w.Header().Set("Set-Cookie", fmt.Sprintf("acw_tc=%d; Path=/", g.tc))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	page := acwChallengePage(g.arg1, g.key, g.pageOneBased, g.table0)
	if g.never {
		// 页面里嵌的是一把密钥,校验却换另一把——求解器算得再对也不放行。
		sum := sha1.Sum([]byte("next" + g.arg1))
		g.key = hex.EncodeToString(sum[:])
	}
	if g.golden {
		return m.goldenPage()
	}
	return page
}

func (m *lzMock) goldenPage() string {
	raw, err := os.ReadFile(filepath.Join("testdata", "acw_challenge_real.html"))
	if err != nil {
		return acwChallengePage(m.goldenArg1, acwDefaultKey, true, false)
	}
	return string(raw)
}

func (m *lzMock) requests() []lanzouReq {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]lanzouReq, len(m.reqs))
	copy(out, m.reqs)
	return out
}

// gate 取某路径闸的快照。
func (m *lzMock) gate(path string) chalGate {
	m.mu.Lock()
	defer m.mu.Unlock()
	g := m.gates[path]
	if g == nil {
		return chalGate{}
	}
	return *g
}

// countReqs 统计 方法+URI 前缀 匹配的请求数。
func countReqs(reqs []lanzouReq, method, uri string) int {
	n := 0
	for _, r := range reqs {
		if r.method == method && r.uri == uri {
			n++
		}
	}
	return n
}

// newLanzouMock 起一个按真实链路应答的蓝奏云 mock。受挑战闸保护的路由：
//
//	GET  /iJtpW3nwp6oj  真实形态分享页（title / meta 大小 / var fid / iframe /fn?…）
//	GET  /fn            真实形态签名子页（wp_sign / ajaxdata / url : '/ajaxfiles.php?file=N'）
//	POST /ajaxfiles.php -> {zt:1,dom,url,inf:0}
//	GET  /iGoldenReal5  挑战页用 testdata 真实样本;放行后旧版内联签名页
//	GET  /iOldChal2     旧式 0 基 + 自定义密钥;放行后仅 var fid(端点回退 ajaxm.php?file=fid)
//	GET  /iFlipChal3    页面声明 0 基而闸按 1 基校验(检测失灵 → 换基重试)
//	GET  /iNeverChal4   永不放行(密钥轮换)
//
// 旧版无挑战形态路由（保留）：
//
//	GET  /iJtpDemo1          单文件分享页(title+大小+iframe 签名子页)
//	GET  /fn286947/sign.html 签名子页(wp_sign/ajaxdata/ajaxm.php?file=N)
//	POST /ajaxm.php?file=N   -> 直链 JSON
//	GET  /b00demo123         文件夹页(内嵌 3 个 /iXXXX 文件链接)
//	GET  /iFileA1a /iFileB2b /iFileC3c(+query 变体) 文件页(签名内联形态)
//	GET  /iPwDemo9           带密码分享(skdklds 签名,无 iframe)
//	GET  /iAjaxFail3         链路正常但 ajaxm 返回 {zt:0,inf:"文件不存在"}
//	GET  /iChal7             畸形挑战页(arg1 仅 16 位,要素不全)
func newLanzouMock(t *testing.T) *lzMock {
	t.Helper()
	m := &lzMock{gates: map[string]*chalGate{}}
	real := &chalGate{pageOneBased: true, validOneBased: true, key: acwDefaultKey}
	m.gates["/iJtpW3nwp6oj"] = real
	m.gates["/fn"] = real
	m.gates["/ajaxfiles.php?file=283749109"] = real
	m.gates["/iGoldenReal5"] = &chalGate{pageOneBased: true, validOneBased: true, key: acwDefaultKey, golden: true}
	m.gates["/iOldChal2"] = &chalGate{pageOneBased: false, validOneBased: false, table0: true, key: acwCustomKey}
	m.gates["/iFlipChal3"] = &chalGate{pageOneBased: false, validOneBased: true, key: acwDefaultKey}
	m.gates["/iNeverChal4"] = &chalGate{pageOneBased: true, validOneBased: true, key: acwDefaultKey, never: true}
	if raw, err := os.ReadFile(filepath.Join("testdata", "acw_challenge_real.html")); err == nil {
		if mm := regexp.MustCompile(`var arg1='([0-9A-F]+)'`).FindStringSubmatch(string(raw)); mm != nil {
			m.goldenArg1 = mm[1]
		}
	}
	if m.goldenArg1 == "" || len(m.goldenArg1) != 40 {
		t.Fatalf("testdata/acw_challenge_real.html 缺少 40 位 arg1,golden 用例无法进行")
	}

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		m.mu.Lock()
		m.reqs = append(m.reqs, lanzouReq{
			method:  r.Method,
			uri:     r.URL.RequestURI(),
			ua:      r.Header.Get("User-Agent"),
			referer: r.Header.Get("Referer"),
			cookie:  r.Header.Get("Cookie"),
			body:    string(body),
		})
		var challenge string
		gk := r.URL.Path
		if r.URL.Path == "/ajaxfiles.php" {
			gk += "?file=" + r.URL.Query().Get("file") // 端点闸按 file 参数区分
		}
		if g := m.gates[gk]; g != nil {
			if m.passLocked(g, r) {
				g.passed++
			} else {
				challenge = m.issueLocked(w, g)
			}
		}
		m.mu.Unlock()
		if challenge != "" {
			_, _ = io.WriteString(w, challenge)
			return
		}

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/iJtpW3nwp6oj":
			// 真实分享页形态(2026-12-08 抓包,内容做等价缩减)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<html><head><meta http-equiv="Content-Type" content="text/html; charset=utf-8">
<title>飞书 webhook 发送 文字+图.zip - 蓝奏云</title>
<meta name="description" content="文件大小：273.8 K|蓝奏云" />
<meta name="keywords" content="飞书,webhook,蓝奏云" />
</head><body>
<script>var fid = 283749109;</script>
<div class="d2"><span class="p7">文件大小：</span>273.8 K<br></div>
<iframe class="ifr2" name="1796717542" src="/fn?BGJWPAhnA28DZgRlCmpXb1A7ADVeOAsvBnVVblI" frameborder="0" scrolling="no"></iframe>
</body></html>`)
		case r.Method == http.MethodGet && r.URL.Path == "/fn":
			// 真实签名子页形态:端点与 POST data 以页面自己的 ajax 声明为准
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<html><head>
<script type="text/javascript" src="https://images.bakstotre.com/assets/includes/js/jquery.js"></script>
<script src="https://developer4.lanrar.com/file/kdns.js"></script>
</head><body><script type="text/javascript">
		var wsk_sign = 'c20230908';
		var wp_sign = 'UzVVa1prAzIACQc4VGQCPlA4BjtUOAcyV2RWaQBtBzZSa1orCyIBaFUyC2pWOwI1AG1XY1M7ADZWZlZi';
		var ajaxdata = 'qKpi';
		var kdns =1;
		$.ajax({
			type : 'post',
			url : '/ajaxfiles.php?file=283749109',
		data : { 'action':'downprocess','websignkey':ajaxdata,'signs':ajaxdata,'sign':wp_sign,'websign':'','kd':kdns,'ves':1 },
			dataType : 'json',
			success:function(msg){ var dom_down = msg.dom; }
		});
</script></body></html>`)
		case r.Method == http.MethodPost && r.URL.Path == "/ajaxfiles.php":
			switch r.URL.Query().Get("file") {
			case "283749109":
				fmt.Fprintf(w, `{"zt":1,"dom":"%s/developer4","url":"?BmAHOQEwBDUJAFBoV2JRPQA/BT0CtAanBp9Rs1WwAKcGJgIiW2MGMF","inf":0}`, srv.URL)
			case "555003":
				fmt.Fprintf(w, `{"zt":1,"dom":"%s/devp","url":"?FlipLink","inf":0}`, srv.URL)
			default:
				http.NotFound(w, r)
			}
		case r.Method == http.MethodGet && r.URL.Path == "/iGoldenReal5":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<html><head><title>golden.bin - 蓝奏云</title>
<meta name="description" content="文件大小：2.4 M|蓝奏云" /></head><body>
<script>var wp_sign = 'GSign'; var ajaxdata = 'Gk'; url : '/ajaxm.php?file=555001',</script>
</body></html>`)
		case r.Method == http.MethodGet && r.URL.Path == "/iOldChal2":
			// 页面未声明 ajax 端点,只有 var fid → 端点回退 /ajaxm.php?file=<fid>
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<html><head><title>old-chal.pdf 蓝奏云</title></head><body>
<div class="n_filesize">大小：802.1 K</div>
<script>var skdklds = 'OldSign';</script>
<script>var fid = 555002;</script>
</body></html>`)
		case r.Method == http.MethodGet && r.URL.Path == "/iFlipChal3":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<html><head><title>flip.txt - 蓝奏云</title></head><body>
<script>var wp_sign = 'FlipSign'; url : '/ajaxfiles.php?file=555003'</script>
</body></html>`)
		case r.Method == http.MethodGet && r.URL.Path == "/iJtpDemo1":
			// 单文件页:Set-Cookie 演示 jar 回写;title 即文件名;iframe 指签名子页
			w.Header().Set("Set-Cookie", "c_time=1779256017; Path=/")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<html><head><title>App-Setup-1.2.3.exe - 蓝奏云</title></head><body>
<div class="n_file">App-Setup-1.2.3.exe</div>
<div class="n_filesize">大小：85.7 M</div>
<iframe name="123" src="/fn286947/sign.html" frameborder="0"></iframe>
</body></html>`)
		case r.Method == http.MethodGet && r.URL.Path == "/fn286947/sign.html":
			// 签名子页:公开抓包形态 wp_sign + ajaxdata(websignkey) + ajaxm 端点
			w.Header().Set("Set-Cookie", "abck=sign1; Path=/")
			fmt.Fprintf(w, `<html><body><script>
var wp_sign = 'AGZRb1prAjNRWAc4BzcHOwBoAz4DagM4ADNVZFI5UGZTa1MiWnM';
var ajaxdata = 'QcSp';
var kdns = 1;
url : '/ajaxm.php?file=286947778', data: {}
</script></body></html>`)
		case r.Method == http.MethodPost && r.URL.Path == "/ajaxm.php":
			switch r.URL.Query().Get("file") {
			case "286947778":
				fmt.Fprintf(w, `{"zt":1,"dom":"%s/developer3","url":"?BGJRbw08VGUIAQY","inf":0}`, srv.URL)
			case "3000001":
				fmt.Fprintf(w, `{"zt":1,"dom":"%s/devpool","url":"?UVW1","inf":0}`, srv.URL)
			case "3000002":
				fmt.Fprintf(w, `{"zt":1,"dom":"%s/devpool","url":"/file/UVW2","inf":0}`, srv.URL)
			case "3000003":
				fmt.Fprintf(w, `{"zt":1,"dom":"%s/devpool/","url":"UVW3","inf":0}`, srv.URL)
			case "998877":
				fmt.Fprintf(w, `{"zt":1,"dom":"%s/devp","url":"?PwLink","inf":"Secret-v2.7z"}`, srv.URL)
			case "777000":
				fmt.Fprint(w, `{"zt":0,"inf":"文件不存在"}`)
			case "555001":
				fmt.Fprintf(w, `{"zt":1,"dom":"%s/devp","url":"?GoldenLink","inf":0}`, srv.URL)
			case "555002":
				fmt.Fprintf(w, `{"zt":1,"dom":"%s/devp","url":"OldLink","inf":0}`, srv.URL)
			default:
				http.NotFound(w, r)
			}
		case r.Method == http.MethodGet && r.URL.Path == "/b00demo123":
			// 文件夹页:服务端渲染/HTML 内嵌链接形态(C3c 带查询串变体)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<html><head><title>共享资料 - 蓝奏云</title></head><body>
<ul>
<li><a href="/iFileA1a" title="alpha.zip">alpha.zip</a> 大小：12.3 M</li>
<li><a href="/iFileB2b">beta-报告.pdf</a> 大小：802.1 K</li>
<li><a href="/iFileC3c?from=list">gamma.exe</a> 大小：1 G</li>
</ul>
</body></html>`)
		case r.Method == http.MethodGet && r.URL.Path == "/iFileA1a":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<html><head><title>alpha.zip - 蓝奏云</title></head><body>
<div class="n_filesize">大小：12.3 M</div>
<script>var wp_sign = 'SgnA'; var ajaxdata = 'Ka'; url : '/ajaxm.php?file=3000001'</script>
</body></html>`)
		case r.Method == http.MethodGet && r.URL.Path == "/iFileB2b":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<html><head><title>beta-报告.pdf - 蓝奏云</title></head><body>
<div class="n_filesize">大小：802.1 K</div>
<script>var wp_sign = 'SgnB'; var ajaxdata = 'Kb'; url : '/ajaxm.php?file=3000002'</script>
</body></html>`)
		case r.Method == http.MethodGet && r.URL.Path == "/iFileC3c":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<html><head><title>gamma.exe 蓝奏云</title></head><body>
<div class="n_filesize">大小：1 G</div>
<script>var wp_sign = 'SgnC'; var ajaxdata = 'Kc'; url : '/ajaxm.php?file=3000003'</script>
</body></html>`)
		case r.Method == http.MethodGet && r.URL.Path == "/iPwDemo9":
			// 带密码分享:无 iframe,签名 skdklds 直接在本页(公开 PHP 实现形态)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<html><head><title>蓝奏云</title></head><body>
<div class="n_filesize">大小：3.5 G</div>
<script>function down_p(){ return true; }</script>
<script>var skdklds = 'SkdSignValue==';</script>
url : '/ajaxm.php?file=998877'
</body></html>`)
		case r.Method == http.MethodGet && r.URL.Path == "/iChal7":
			// 畸形挑战页:arg1 仅 16 位(非 WAF 真实形态),求解器必须显式报错
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<html><head><script>var arg1='B47A77C7EC96A6C6';</script>
<script>function _acw_sc__v2(x){return x;}</script></head><body></body></html>`)
		case r.Method == http.MethodGet && r.URL.Path == "/iNoEndpoint6":
			// 有签名但既无 ajax url 声明、也无 file=/var fid:不得盲打端点
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, "<html><head><title>noep.bin - 蓝奏云</title></head><body><script>var wp_sign = 'NoEpSign';</script></body></html>")
		case r.Method == http.MethodGet && r.URL.Path == "/iAjaxFail3":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<html><head><title>gone.bin - 蓝奏云</title></head><body>
<script>var wp_sign = 'SgnF'; url : '/ajaxm.php?file=777000'</script>
</body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	m.srv = srv
	return m
}

// findReq 按 方法+URI子串 查找被捕获的请求。
func findReq(reqs []lanzouReq, method, uriSub string) *lanzouReq {
	for i := range reqs {
		if reqs[i].method == method && strings.Contains(reqs[i].uri, uriSub) {
			return &reqs[i]
		}
	}
	return nil
}

// manifestDefaultString 读 manifest 某 setting 的默认值(让默认 UA 断言跟随
// manifest,避免测试内再抄一份常量漂移)。
func manifestDefaultString(t *testing.T, e *ext.Extension, name string) string {
	t.Helper()
	for _, s := range e.Manifest.Settings {
		if s.Name == name {
			v, ok := s.Default.(string)
			if !ok {
				t.Fatalf("manifest setting %s default is %T, want string", name, s.Default)
			}
			return v
		}
	}
	t.Fatalf("manifest has no setting %s", name)
	return ""
}

// 大小换算 helper:与 index.js lzSizeBytes 同口径(float64 乘出后截断,
// 避免小数字面量常量直接转 int64 的编译错)。
func kb(f float64) int64 { return int64(f * 1024) }
func mb(f float64) int64 { return int64(f * 1024 * 1024) }
func gb(f float64) int64 { return int64(f * 1024 * 1024 * 1024) }

func loadLanzouExt(t *testing.T, eng *ext.Engine, logBuf *strings.Builder) *ext.Extension {
	t.Helper()
	extension, err := eng.LoadExtension(".")
	if err != nil {
		t.Fatalf("LoadExtension(lanzou-pan) = %v, want nil", err)
	}
	if extension.Manifest.Name != "lanzou-pan" || extension.Manifest.Author != "xdownload" {
		t.Fatalf("manifest identity = %s/%s, want xdownload/lanzou-pan",
			extension.Manifest.Author, extension.Manifest.Name)
	}
	return extension
}

// newExt 起引擎 + 加载扩展 + 指向 mock 基址。
func newExt(t *testing.T, mk *lzMock) (*ext.Engine, *ext.Extension) {
	t.Helper()
	var logBuf strings.Builder
	eng := ext.NewEngine(&logBuf)
	extension := loadLanzouExt(t, eng, &logBuf)
	extension.Settings["apiOrigin"] = mk.srv.URL // mock 基址(manifest 默认空=用分享页自身 origin)
	return eng, extension
}

// resolve 对 mock 跑一次 onResolve 并要求成功,返回展开结果。
func resolve(t *testing.T, eng *ext.Engine, extension *ext.Extension, share string) []ext.ResourceFile {
	t.Helper()
	res, skipped, err := eng.RunOnResolve(extension, &ext.ResourceRequest{URL: share})
	if err != nil || skipped {
		t.Fatalf("RunOnResolve(%s) = %v/skipped=%v, want nil/false", share, err, skipped)
	}
	return res.Files
}

// TestLanzouRealSiteChallengeChain 真实链路全链路(2026-12-08 抓包形态):
// 分享页首个响应是 acw_sc__v2 挑战 → 扩展求解 cookie 写入私有 jar → 重试
// 得真实分享页(meta 大小 / var fid / iframe /fn?…) → 签名子页 → POST 页面
// 自己声明的 /ajaxfiles.php?file=N(请求形态取自页面 data 声明)→ 直链。
// 断言:仅下发 1 次挑战;重试与后续请求携带配对的 acw_tc+acw_sc__v2;POST
// body 与真实页面 $.ajax data 逐字段一致;第二次解析复用 jar 不再触发挑战。
func TestLanzouRealSiteChallengeChain(t *testing.T) {
	mk := newLanzouMock(t)
	eng, extension := newExt(t, mk)
	extension.Settings["userAgent"] = testUA
	share := "https://wwbnj.lanzoul.com/iJtpW3nwp6oj"

	files := resolve(t, eng, extension, share)
	if len(files) != 1 {
		t.Fatalf("files = %+v, want 1", files)
	}
	f := files[0]
	wantURL := mk.srv.URL + "/developer4/file/?BmAHOQEwBDUJAFBoV2JRPQA/BT0CtAanBp9Rs1WwAKcGJgIiW2MGMF"
	if f.URL != wantURL {
		t.Fatalf("direct url = %s, want %s", f.URL, wantURL)
	}
	if f.Name != "飞书 webhook 发送 文字+图.zip" {
		t.Fatalf("name = %q", f.Name)
	}
	if want := kb(273.8); f.Size != want { // meta description "273.8 K"
		t.Fatalf("size = %d, want %d", f.Size, want)
	}

	g := mk.gate("/iJtpW3nwp6oj")
	if g.issued != 1 {
		t.Fatalf("挑战下发次数 = %d, want 1", g.issued)
	}
	wantSC := "acw_sc__v2=" + acwReference(g.arg1, acwDefaultKey, true)
	wantTC := fmt.Sprintf("acw_tc=%d", g.tc)
	rs := mk.requests()
	if n := countReqs(rs, http.MethodGet, "/iJtpW3nwp6oj"); n != 2 {
		t.Fatalf("分享页 GET 次数 = %d, want 2(挑战 + 求解后重试)", n)
	}
	first := rs[0]
	if first.method != http.MethodGet || first.uri != "/iJtpW3nwp6oj" || strings.Contains(first.cookie, "acw_sc__v2") {
		t.Fatalf("首个分享页请求 = %+v, want 无 acw_sc__v2 的裸请求", first)
	}
	second := rs[1]
	if !strings.Contains(second.cookie, wantSC) || !strings.Contains(second.cookie, wantTC) {
		t.Fatalf("重试请求 cookie = %q, want 含 %s 与 %s", second.cookie, wantSC, wantTC)
	}
	if second.ua != testUA || second.referer != mk.srv.URL+"/" {
		t.Fatalf("重试请求 UA/Referer = %q/%q", second.ua, second.referer)
	}
	// 签名子页与 POST 同样带着配对 cookie 过闸
	sign := findReq(rs, http.MethodGet, "/fn?")
	if sign == nil || !strings.Contains(sign.cookie, wantSC) || sign.referer != share {
		t.Fatalf("签名子页请求 = %+v", sign)
	}
	post := findReq(rs, http.MethodPost, "/ajaxfiles.php?file=283749109")
	if post == nil {
		t.Fatalf("未捕获 /ajaxfiles.php POST(端点应取自签名页 ajax 声明)")
	}
	if !strings.Contains(post.cookie, wantSC) || !strings.Contains(post.cookie, wantTC) {
		t.Fatalf("POST cookie = %q, want 含配对的 acw_sc__v2 与 acw_tc", post.cookie)
	}
	if post.ua != testUA || post.referer != share {
		t.Fatalf("POST UA/Referer = %q/%q", post.ua, post.referer)
	}
	wantBody := "action=downprocess&websignkey=qKpi&signs=qKpi" +
		"&sign=UzVVa1prAzIACQc4VGQCPlA4BjtUOAcyV2RWaQBtBzZSa1orCyIBaFUyC2pWOwI1AG1XY1M7ADZWZlZi" +
		"&websign=&kd=1&ves=1"
	if post.body != wantBody {
		t.Fatalf("POST body = %q\n         want %q", post.body, wantBody)
	}
	if findReq(rs, http.MethodPost, "ajaxm.php") != nil {
		t.Fatalf("不应请求旧版 ajaxm.php 端点")
	}

	// 第二次解析:jar 里的挑战 cookie 仍有效,不再触发挑战
	files = resolve(t, eng, extension, share)
	if len(files) != 1 || files[0].URL != wantURL {
		t.Fatalf("二次解析 files = %+v", files)
	}
	if g = mk.gate("/iJtpW3nwp6oj"); g.issued != 1 {
		t.Fatalf("二次解析后挑战下发次数 = %d, want 仍为 1(cookie 复用)", g.issued)
	}
	if n := countReqs(mk.requests(), http.MethodGet, "/iJtpW3nwp6oj"); n != 3 {
		t.Fatalf("分享页 GET 总次数 = %d, want 3", n)
	}
}

// TestLanzouGoldenRealChallengePage 挑战页用 testdata 里的真实 WAF 样本
// (javascript-obfuscator 字符串数组 + 轮换 + 自校验桩):求解器须从真实
// 混淆形态里解析出置换表与密钥,一次解出被闸接受的 cookie。
func TestLanzouGoldenRealChallengePage(t *testing.T) {
	mk := newLanzouMock(t)
	eng, extension := newExt(t, mk)
	resolve(t, eng, extension, "https://xltxa.lanzoul.com/iGoldenReal5")
	if g := mk.gate("/iGoldenReal5"); g.issued != 1 {
		t.Fatalf("golden 挑战下发次数 = %d, want 1(真实样本须一次解出)", g.issued)
	}
}

// TestLanzouChallengeZeroBasedCustomKey 旧式 0 基置换 + 页面内嵌自定义密钥:
// 密钥只能从页面的自定义 base64 字面量解析(兜底常量解不出);放行后页面
// 未声明 ajax 端点、只有 var fid → 端点回退 /ajaxm.php?file=<fid>。
func TestLanzouChallengeZeroBasedCustomKey(t *testing.T) {
	mk := newLanzouMock(t)
	eng, extension := newExt(t, mk)
	files := resolve(t, eng, extension, "https://wwbur.lanzoul.com/iOldChal2")
	if len(files) != 1 {
		t.Fatalf("files = %+v, want 1", files)
	}
	if want := mk.srv.URL + "/devp/file/OldLink"; files[0].URL != want {
		t.Fatalf("direct url = %s, want %s", files[0].URL, want)
	}
	if files[0].Name != "old-chal.pdf" || files[0].Size != kb(802.1) {
		t.Fatalf("file = {%q %d}", files[0].Name, files[0].Size)
	}
	if g := mk.gate("/iOldChal2"); g.issued != 1 {
		t.Fatalf("挑战下发次数 = %d, want 1", g.issued)
	}
	post := findReq(mk.requests(), http.MethodPost, "/ajaxm.php?file=555002")
	if post == nil {
		t.Fatalf("未捕获 /ajaxm.php?file=555002(端点应由 var fid 回退得到)")
	}
	wantBody := "action=downprocess&websignkey=&signs=&sign=OldSign&websign=&kd=1&ves=1"
	if post.body != wantBody {
		t.Fatalf("POST body = %q, want %q", post.body, wantBody)
	}
}

// TestLanzouChallengeFlipBaseRetry 页面文本声明的置换基与闸校验的不一致
// (检测失灵):首次求解不放行 → 换基重试一次 → 放行。
func TestLanzouChallengeFlipBaseRetry(t *testing.T) {
	mk := newLanzouMock(t)
	eng, extension := newExt(t, mk)
	files := resolve(t, eng, extension, "https://wwbur.lanzoul.com/iFlipChal3")
	if len(files) != 1 || files[0].Name != "flip.txt" {
		t.Fatalf("files = %+v", files)
	}
	if g := mk.gate("/iFlipChal3"); g.issued != 2 {
		t.Fatalf("挑战下发次数 = %d, want 2(首解被拒 → 换基重试)", g.issued)
	}
}

// TestLanzouUnsolvableChallengeErrors 挑战永不放行(密钥轮换):两次求解后
// 显式报错,绝不把挑战页当正文解析出空/错结果;请求次数收敛(1+2)。
func TestLanzouUnsolvableChallengeErrors(t *testing.T) {
	mk := newLanzouMock(t)
	eng, extension := newExt(t, mk)
	_, _, err := eng.RunOnResolve(extension, &ext.ResourceRequest{
		URL: "https://wwbnj.lanzoul.com/iNeverChal4",
	})
	if err == nil {
		t.Fatalf("RunOnResolve(永不放行的挑战) = nil error, want challenge error")
	}
	if !strings.Contains(err.Error(), "反爬挑战") || !strings.Contains(err.Error(), "求解未通过") {
		t.Fatalf("err = %v, want 反爬挑战求解未通过 wording", err)
	}
	if g := mk.gate("/iNeverChal4"); g.issued != 3 {
		t.Fatalf("挑战下发次数 = %d, want 3(首访 + 2 次求解重试)", g.issued)
	}
	if n := countReqs(mk.requests(), http.MethodGet, "/iNeverChal4"); n != 3 {
		t.Fatalf("分享页 GET 次数 = %d, want 3", n)
	}
}

// TestLanzouSingleFileFullChain 旧版无挑战形态单文件全链路:分享页 → 签名
// 子页 → POST ajaxm → dom/file 直链;断言 UA/Referer 指定、两级 Set-Cookie
// 均随 POST 自动携带(jar 跨 fetch 持久)、POST body 参数齐、展开 {url,name,size}。
func TestLanzouSingleFileFullChain(t *testing.T) {
	mk := newLanzouMock(t)
	eng, extension := newExt(t, mk)
	extension.Settings["userAgent"] = testUA
	share := "https://wwbnj.lanzoul.com/iJtpDemo1"

	files := resolve(t, eng, extension, share)
	if len(files) != 1 {
		t.Fatalf("files = %+v, want 1", files)
	}
	f := files[0]
	if want := mk.srv.URL + "/developer3/file/?BGJRbw08VGUIAQY"; f.URL != want {
		t.Fatalf("direct url = %s, want %s", f.URL, want)
	}
	if f.Name != "App-Setup-1.2.3.exe" {
		t.Fatalf("name = %q, want App-Setup-1.2.3.exe", f.Name)
	}
	if want := mb(85.7); f.Size != want { // "85.7 M"
		t.Fatalf("size = %d, want %d", f.Size, want)
	}

	rs := mk.requests()
	// 分享页 GET:UA 已覆写,Referer 为站点根
	got := findReq(rs, http.MethodGet, "/iJtpDemo1")
	if got == nil || got.ua != testUA || got.referer != mk.srv.URL+"/" {
		t.Fatalf("share GET = %+v, want UA %q Referer %q", got, testUA, mk.srv.URL+"/")
	}
	// 签名子页 GET:UA + Referer=分享页
	got = findReq(rs, http.MethodGet, "/fn286947/sign.html")
	if got == nil || got.ua != testUA || got.referer != share {
		t.Fatalf("sign GET = %+v, want UA %q Referer %q", got, testUA, share)
	}
	// ajaxm POST:UA/Referer + 分享页与签名子页两级 Set-Cookie 均在 Cookie 头
	got = findReq(rs, http.MethodPost, "ajaxm.php?file=286947778")
	if got == nil {
		t.Fatalf("ajaxm POST not captured")
	}
	if got.ua != testUA || got.referer != share {
		t.Fatalf("ajaxm POST UA/Referer = %q/%q, want %q/%q", got.ua, got.referer, testUA, share)
	}
	if !strings.Contains(got.cookie, "c_time=1779256017") || !strings.Contains(got.cookie, "abck=sign1") {
		t.Fatalf("ajaxm POST cookie = %q, want c_time + abck carried by jar", got.cookie)
	}
	for _, frag := range []string{
		"action=downprocess",
		"sign=AGZRb1prAjNRWAc4BzcHOwBoAz4DagM4ADNVZFI5UGZTa1MiWnM",
		"websign=&kd=1&ves=1",
		"websignkey=QcSp", "signs=QcSp",
	} {
		if !strings.Contains(got.body, frag) {
			t.Fatalf("ajaxm POST body missing %q, body = %q", frag, got.body)
		}
	}
}

// TestLanzouFolderExpandsFiles 文件夹页逐文件展开:/b 开头 → HTML 提取 3 个
// /iXXXX → 每个走单文件链路 → ctx.res.files 三条;同时覆盖 url 变体
// (url 带 ?、url 已含 /file/、dom 带尾斜杠)与中文名/三种大小单位。
func TestLanzouFolderExpandsFiles(t *testing.T) {
	mk := newLanzouMock(t)
	eng, extension := newExt(t, mk)
	res, skipped, err := eng.RunOnResolve(extension, &ext.ResourceRequest{
		URL: "https://wwbur.lanzoul.com/b00demo123",
	})
	if err != nil || skipped {
		t.Fatalf("RunOnResolve = %v/skipped=%v, want nil/false", err, skipped)
	}
	if len(res.Files) != 3 {
		t.Fatalf("files = %+v, want 3", res.Files)
	}
	// 三种直链拼法(url 带 ?、url 已含 /file/、dom 带尾斜杠)+ 中文名 + 三种大小单位
	want := map[string]struct {
		url  string
		name string
		size int64
	}{
		"UVW1": {mk.srv.URL + "/devpool/file/?UVW1", "alpha.zip", mb(12.3)},   // "12.3 M"
		"UVW2": {mk.srv.URL + "/devpool/file/UVW2", "beta-报告.pdf", kb(802.1)}, // "802.1 K"
		"UVW3": {mk.srv.URL + "/devpool/file/UVW3", "gamma.exe", gb(1)},       // "1 G"
	}
	seen := map[string]bool{}
	for _, f := range res.Files {
		code := f.URL[strings.LastIndex(f.URL, "UVW"):]
		w, ok := want[code]
		if !ok {
			t.Fatalf("unexpected file URL %s", f.URL)
		}
		if f.URL != w.url || f.Name != w.name || f.Size != w.size {
			t.Fatalf("file = {%s %q %d}, want {%s %q %d}", f.URL, f.Name, f.Size, w.url, w.name, w.size)
		}
		seen[code] = true
	}
	if len(seen) != 3 {
		t.Fatalf("expanded codes = %v, want UVW1/UVW2/UVW3", seen)
	}
	// 文件夹内文件页的 POST 各自带签名
	rs := mk.requests()
	for _, frag := range []string{"sign=SgnA", "sign=SgnB", "sign=SgnC"} {
		found := false
		for _, r := range rs {
			if r.method == http.MethodPost && strings.Contains(r.body, frag) {
				found = true
			}
		}
		if !found {
			t.Fatalf("no ajaxm POST carries %s", frag)
		}
	}
}

// TestLanzouPasswordShare 带密码分享:无 iframe、skdklds 签名、POST 附
// p=密码;标题无文件名时回退 ajax inf 字段。
func TestLanzouPasswordShare(t *testing.T) {
	mk := newLanzouMock(t)
	eng, extension := newExt(t, mk)
	extension.Settings["password"] = "38dv"

	files := resolve(t, eng, extension, "https://wwbur.lanzoul.com/iPwDemo9")
	if len(files) != 1 {
		t.Fatalf("files = %+v, want 1", files)
	}
	f := files[0]
	if want := mk.srv.URL + "/devp/file/?PwLink"; f.URL != want {
		t.Fatalf("direct url = %s, want %s", f.URL, want)
	}
	if f.Name != "Secret-v2.7z" { // title 无名 → inf 回退
		t.Fatalf("name = %q, want Secret-v2.7z via inf fallback", f.Name)
	}
	if want := gb(3.5); f.Size != want { // "3.5 G"
		t.Fatalf("size = %d, want %d", f.Size, want)
	}
	got := findReq(mk.requests(), http.MethodPost, "ajaxm.php?file=998877")
	if got == nil {
		t.Fatalf("ajaxm POST not captured")
	}
	// == 经 encodeURIComponent 转义;skdklds 候选命中;密码随 body 上行
	if !strings.Contains(got.body, "sign=SkdSignValue%3D%3D") || !strings.Contains(got.body, "p=38dv") {
		t.Fatalf("ajaxm POST body = %q, want skdklds sign + p=38dv", got.body)
	}
	// 页面无 ajaxdata:websignkey/signs 以空值上行(真实页面 data 声明形态)
	if !strings.Contains(got.body, "websignkey=&signs=&") {
		t.Fatalf("ajaxm POST body = %q, want empty websignkey/signs", got.body)
	}
}

// TestLanzouRejectsChallengePage 畸形挑战页(arg1 非 40 位、要素不全):
// 显式报错而非静默空结果,且不做无意义重试。
func TestLanzouRejectsChallengePage(t *testing.T) {
	mk := newLanzouMock(t)
	eng, extension := newExt(t, mk)
	_, _, err := eng.RunOnResolve(extension, &ext.ResourceRequest{
		URL: "https://wwbnj.lanzoul.com/iChal7",
	})
	if err == nil {
		t.Fatalf("RunOnResolve(畸形挑战页) = nil error, want challenge error")
	}
	if !strings.Contains(err.Error(), "反爬挑战") {
		t.Fatalf("err = %v, want challenge wording", err)
	}
	if n := countReqs(mk.requests(), http.MethodGet, "/iChal7"); n != 1 {
		t.Fatalf("分享页 GET 次数 = %d, want 1(要素不全不重试)", n)
	}
}

// TestLanzouAjaxmErrorPropagates ajaxm 返回 zt=0 时错误(含 inf)上抛为钩子错误。
func TestLanzouAjaxmErrorPropagates(t *testing.T) {
	mk := newLanzouMock(t)
	eng, extension := newExt(t, mk)
	_, _, err := eng.RunOnResolve(extension, &ext.ResourceRequest{
		URL: "https://wwbnj.lanzoul.com/iAjaxFail3",
	})
	if err == nil {
		t.Fatalf("RunOnResolve(zt=0) = nil error, want ajaxm failure error")
	}
	if !strings.Contains(err.Error(), "zt=0") || !strings.Contains(err.Error(), "文件不存在") {
		t.Fatalf("err = %v, want zt=0 + inf text", err)
	}
}

// TestLanzouEndpointMissingErrors 签名页既无 ajax url 声明、分享页也无
// file=/var fid:显式报错,不盲打无 file 参数的端点。
func TestLanzouEndpointMissingErrors(t *testing.T) {
	mk := newLanzouMock(t)
	eng, extension := newExt(t, mk)
	_, _, err := eng.RunOnResolve(extension, &ext.ResourceRequest{
		URL: "https://wwbnj.lanzoul.com/iNoEndpoint6",
	})
	if err == nil || !strings.Contains(err.Error(), "ajax 端点") {
		t.Fatalf("err = %v, want 端点缺失错误", err)
	}
	for _, r := range mk.requests() {
		if r.method == http.MethodPost {
			t.Fatalf("不应发出任何 POST: %+v", r)
		}
	}
}

// TestLanzouSkipsForeignURL match 规则限定 lanzou 系分享域:非 lanzou 域与
// 非 https 均应 skip 不报错。
func TestLanzouSkipsForeignURL(t *testing.T) {
	var logBuf strings.Builder
	eng := ext.NewEngine(&logBuf)
	extension := loadLanzouExt(t, eng, &logBuf)

	for _, u := range []string{
		"https://pan.baidu.com/s/1abcDEF",
		"http://wwbnj.lanzoul.com/iJtpDemo1", // 仅 https
		"ftp://example.com/x",
	} {
		_, skipped, err := eng.RunOnResolve(extension, &ext.ResourceRequest{URL: u})
		if err != nil || !skipped {
			t.Fatalf("RunOnResolve(%q) = %v/skipped=%v, want nil/true", u, err, skipped)
		}
	}
}

// TestLanzouDefaultUserAgent 未覆写设置时,fetch 使用 manifest 默认 UA。
func TestLanzouDefaultUserAgent(t *testing.T) {
	mk := newLanzouMock(t)
	eng, extension := newExt(t, mk)
	wantUA := manifestDefaultString(t, extension, "userAgent")

	if _, skipped, err := eng.RunOnResolve(extension, &ext.ResourceRequest{
		URL: "https://wwbnj.lanzoul.com/iJtpDemo1",
	}); err != nil || skipped {
		t.Fatalf("RunOnResolve = %v/skipped=%v, want nil/false", err, skipped)
	}
	got := findReq(mk.requests(), http.MethodGet, "/iJtpDemo1")
	if got == nil || got.ua != wantUA {
		t.Fatalf("share GET UA = %q, want manifest default %q", got.ua, wantUA)
	}
}

// isNetErr 粗判网络不可达类错误(冒烟降级用)。
func isNetErr(err error) bool {
	s := err.Error()
	for _, k := range []string{"dial tcp", "no such host", "i/o timeout", "context deadline exceeded", "connection refused", "unexpected EOF", "TLS handshake"} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

// TestLanzouRealSiteSmoke 真实站点冒烟:默认 skip,设 LANZOU_SMOKE_URL 后启用。
// 2026-12-08 终审起口径收紧——挑战已可求解,解析失败即 FAIL(站点改版/求解器
// 回归必须暴露);仅网络不可达类错误降级为日志。
func TestLanzouRealSiteSmoke(t *testing.T) {
	share := os.Getenv("LANZOU_SMOKE_URL")
	if share == "" {
		t.Skip("LANZOU_SMOKE_URL not set; real-site smoke skipped by default")
	}
	var logBuf strings.Builder
	eng := ext.NewEngine(&logBuf)
	extension := loadLanzouExt(t, eng, &logBuf)

	res, skipped, err := eng.RunOnResolve(extension, &ext.ResourceRequest{URL: share})
	if skipped {
		t.Fatalf("unexpected skip for %s (match pattern should hit lanzou domains)", share)
	}
	if err != nil {
		if isNetErr(err) {
			t.Logf("SMOKE-SKIP(network) share=%s err=%v", share, err)
			return
		}
		t.Errorf("SMOKE-FAIL share=%s err=%v", share, err)
		t.Logf("ext log:\n%s", logBuf.String())
		return
	}
	if len(res.Files) == 0 {
		t.Errorf("SMOKE-EMPTY share=%s: no files expanded", share)
	}
	for _, f := range res.Files {
		if !strings.HasPrefix(f.URL, "https://") || f.Name == "" {
			t.Errorf("SMOKE-FAIL file = %+v (want https direct url + name)", f)
			continue
		}
		t.Logf("SMOKE-OK share=%s -> url=%s name=%q size=%d", share, f.URL, f.Name, f.Size)
	}
}
