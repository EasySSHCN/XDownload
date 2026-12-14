// Package accel 实现 R-20261205-008（GD-04）：GitHub/HuggingFace 镜像加速。
//
// 设计要点（对照档案 G-04，借鉴 Ghost Downloader 加速功能包思路，零 GPL 代码移植）：
//
//  1. 域命中判定：仅当任务 URI 的 host 精确命中 GitHub / HuggingFace 域名族时
//     才生效，其它下载零行为差异（零注入、零 goroutine）。
//  2. 镜像模板：Mirror{Name, Template}，Template 支持 {url}（prefix 形态，
//     如 https://gh-proxy.com/{url}）与 {host}（原域名占位）两种占位；
//     不含 {url} 的条目按 host-replace 形态表达（镜像基址整体替换原域名，
//     保留原 path+query），HF 的 hf-mirror.com 即该形态。
//  3. config 覆盖：config.Accel.GitHubMirrors / HFMirrors 非空时整体覆盖内置
//     默认列表；用户填写的裸域名/URL 按规则自适应——含 {url} 占位 → prefix
//     形态，否则 → host-replace 形态（缺 scheme 补 https://）。
//  4. 测速选优：ProbeAndInject 对原 URL 与各镜像并发探测（HEAD 优先，失败
//     回退 GET Range: bytes=0-1；单探测超时 cfg.ProbeTimeoutMs，默认 1500ms），
//     评分 = 可续传（Accept-Ranges/206）优先，RTT 小者优先；胜者为镜像时经
//     Injector 注入 multiuri 源列表头部，原 URL 保留在列表内作后备，EWMA
//     竞速自然接管后续调度。探测在独立 goroutine 中执行，绝不阻塞任务创建。
//  5. 安全：注入前做 URI 形态合法性校验（仅 http/https）；镜像列表去重；
//     prefix 形态替换 {url} 时剥离 userinfo，绝不向镜像外泄凭据。
//
// 接线契约（集成者执行，本包不改任何公共文件）：
//
//	accel.ApplyAll(cfg) // main.go 启动 + SaveConfig 热更各一行
//
// 未接线时的快照初值与 config.Defaults 同源（Enabled=true、1500ms），即域命中
// 即按内置默认镜像工作；接线后以用户配置为准（含关闭）。
package accel

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xdownload/xdownload/internal/config"
)

// 域名族标识。
const (
	KindGitHub = "github"
	KindHF     = "hf"
)

// 探测超时边界：<=0 取默认，超出上限截断（防止错误配置拖死探测 goroutine）。
const (
	DefaultProbeTimeoutMs = 1500
	MaxProbeTimeoutMs     = 30000
)

// builtinGitHubMirrors 内置 GitHub prefix 形态镜像（顺序即评分平局时的优先序）。
var builtinGitHubMirrors = []Mirror{
	{Name: "gh-proxy.com", Template: "https://gh-proxy.com/{url}"},
	{Name: "ghfast.top", Template: "https://ghfast.top/{url}"},
	{Name: "mirror.ghproxy.com", Template: "https://mirror.ghproxy.com/{url}"},
	{Name: "hub.gitmirror.com", Template: "https://hub.gitmirror.com/{url}"},
}

// builtinHFMirrors 内置 HuggingFace host-replace 形态镜像。
var builtinHFMirrors = []Mirror{
	{Name: "hf-mirror.com", Template: "https://hf-mirror.com"},
}

// Mirror 是一条镜像规则。Template 支持占位符：
//
//	{url}  — 原始完整 URL（prefix 形态，条目含该占位即为 prefix 镜像）
//	{host} — 原始域名（不含端口）
//
// 不含 {url} 的 Template 按 host-replace 形态使用：Template 为镜像基址，
// 构造结果 = 基址 + 原 path+query。
type Mirror struct {
	Name     string `json:"name"`     // 展示名（一般取镜像域名）
	Template string `json:"template"` // 含 {url}/{host} 占位的模板或 host-replace 基址
}

// IsAcceleratable 判定 rawURL 是否命中 GitHub/HuggingFace 域名族。
// 命中返回 (kind, true)。判定规则：
//   - 仅接受 http/https scheme；
//   - host 精确匹配（不含端口，大小写不敏感）——子域不命中（防 lookalike 域）；
//   - 路径与 query 不参与判定。
func IsAcceleratable(rawURL string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	switch host {
	case "github.com", "raw.githubusercontent.com", "objects.githubusercontent.com", "codeload.github.com":
		return KindGitHub, true
	case "huggingface.co", "cdn-lfs.huggingface.co":
		return KindHF, true
	}
	overrideMu.RLock()
	k, ok := overrideFamilies[host]
	overrideMu.RUnlock()
	if ok {
		return k, true
	}
	return "", false
}

// 测试专用域族覆盖（host → kind）；生产恒为空。仅经 SetTestOverrideFamily 写入。
var (
	overrideMu       sync.RWMutex
	overrideFamilies = map[string]string{}
)

// SetTestOverrideFamily 仅供单测/集成测试使用：把 host 临时映射到 kind 域族
// （httptest 的 127.0.0.1 由此注入 github 族）。生产代码禁止调用。
func SetTestOverrideFamily(host, kind string) {
	overrideMu.Lock()
	overrideFamilies[strings.ToLower(host)] = kind
	overrideMu.Unlock()
}

// ResetTestOverrideFamilies 清空全部测试域族覆盖。
func ResetTestOverrideFamilies() {
	overrideMu.Lock()
	overrideFamilies = map[string]string{}
	overrideMu.Unlock()
}

// DefaultMirrors 返回指定域族的内置默认镜像列表（拷贝，调用方可自由改写）。
// kind 未识别返回 nil。
func DefaultMirrors(kind string) []Mirror {
	var src []Mirror
	switch kind {
	case KindGitHub:
		src = builtinGitHubMirrors
	case KindHF:
		src = builtinHFMirrors
	default:
		return nil
	}
	out := make([]Mirror, len(src))
	copy(out, src)
	return out
}

// CustomMirrorsFor 取 cfg 中对应域族的自定义镜像原始条目（未归一化）。
func CustomMirrorsFor(cfg config.AccelCfg, kind string) []string {
	switch kind {
	case KindGitHub:
		return cfg.GitHubMirrors
	case KindHF:
		return cfg.HFMirrors
	}
	return nil
}

// MirrorFromEntry 把用户配置条目归一化为 Mirror。规则（验收②覆盖规则）：
//   - 含 {url} 占位 → prefix 形态，Template 原样保留；{url} 前缀部分缺 scheme
//     时补 https://；
//   - 否则 → host-replace 形态：裸域名/URL 补 https:// 作为镜像基址；
//   - 解析失败或基址无 host 的条目丢弃。
func MirrorFromEntry(entry string) (Mirror, bool) {
	e := strings.TrimSpace(entry)
	if e == "" {
		return Mirror{}, false
	}
	if strings.Contains(e, "{url}") {
		base := strings.SplitN(e, "{url}", 2)[0]
		if !strings.Contains(base, "://") {
			e = "https://" + e
			base = "https://" + base
		}
		name := hostOf(base)
		if name == "" {
			return Mirror{}, false // prefix 基址无 host，条目无效
		}
		return Mirror{Name: name, Template: e}, true
	}
	if !strings.Contains(e, "://") {
		e = "https://" + e
	}
	u, err := url.Parse(e)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return Mirror{}, false
	}
	return Mirror{Name: strings.ToLower(u.Host), Template: e}, true
}

// hostOf 尽力从模板基址部分提取 host（失败返回空串）。
func hostOf(base string) string {
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Host)
}

// MirrorsFor 汇出指定域族的生效镜像列表：custom 非空时逐条归一化并去重后
// 整体覆盖内置默认；custom 为空（或全部无效）时回落内置默认列表。
// 去重键 = 归一化后的 Template 精确匹配。
func MirrorsFor(kind string, custom []string) []Mirror {
	var out []Mirror
	seen := map[string]bool{}
	for _, e := range custom {
		m, ok := MirrorFromEntry(e)
		if !ok || seen[m.Template] {
			continue
		}
		seen[m.Template] = true
		out = append(out, m)
	}
	if len(out) == 0 {
		return DefaultMirrors(kind)
	}
	return out
}

// Build 用本镜像规则构造 rawURL 的镜像 URI。
// prefix 形态（Template 含 {url}）：{url} → 原始 URL（剥离 userinfo，不向
// 镜像外泄凭据）、{host} → 原域名；host-replace 形态：Template 作基址
// （{host} 占位先替换，缺 scheme 补 https://，去掉尾斜杠）+ 原 path+query。
// 构造结果必须为合法 http/https URI，否则返回错误。
func (m Mirror) Build(rawURL string) (string, error) {
	trimmed := strings.TrimSpace(rawURL)
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("accel: 原始 URI 非法（仅接受 http/https）: %q", trimmed)
	}
	tpl := m.Template
	var out string
	if strings.Contains(tpl, "{url}") {
		// prefix 形态：剥离凭据后的完整原始 URL 作为占位值
		cu := *u
		cu.User = nil
		out = strings.ReplaceAll(tpl, "{url}", cu.String())
		out = strings.ReplaceAll(out, "{host}", u.Hostname())
	} else {
		// host-replace 形态：基址（含可选 {host} 占位）+ 原 path+query
		base := strings.ReplaceAll(tpl, "{host}", u.Hostname())
		if !strings.Contains(base, "://") {
			base = "https://" + base
		}
		base = strings.TrimRight(base, "/")
		bu, berr := url.Parse(base)
		if berr != nil || bu.Host == "" {
			return "", fmt.Errorf("accel: 镜像基址非法: %q", m.Template)
		}
		out = base + u.RequestURI()
	}
	ou, oerr := url.Parse(out)
	if oerr != nil || (ou.Scheme != "http" && ou.Scheme != "https") {
		return "", fmt.Errorf("accel: 构造出的镜像 URI 非法: %q", out)
	}
	return out, nil
}

// Injector 是镜像注入目标（multiuri.Pool 实现）。实现方自行去重。
type Injector interface {
	// InjectMirror 注入一个镜像源 URI；返回 true 表示成功插入。
	InjectMirror(url string) bool
}

// 探测/注入观测计数（诊断与验收"零 goroutine"观测点）。
var (
	startedProbes   atomic.Int64 // 已启动的测速注入任务数
	injectedMirrors atomic.Int64 // 实际注入镜像源的次数
)

// ProbeStats 返回 (已启动探测任务数, 已注入镜像次数)。
func ProbeStats() (started, injected int64) {
	return startedProbes.Load(), injectedMirrors.Load()
}

// 运行时配置快照：main 经 ApplyAll 接线（启动 + SaveConfig 热更各一行）。
// 初值与 config.Defaults 同源（Enabled=true、1500ms），未接线时按默认工作。
var (
	snapMu  sync.RWMutex
	snapCfg = config.AccelCfg{Enabled: true, ProbeTimeoutMs: DefaultProbeTimeoutMs}
	snapTLS = true // 探测 TLS 校验（对应 config.Net.VerifyTLS）
)

// Apply 安装 accel 运行时快照（探测 TLS 校验沿用默认开启）。单测/简化接线用。
func Apply(cfg config.AccelCfg) { ApplyFull(cfg, true) }

// ApplyFull 同 Apply，并显式指定探测的 TLS 校验开关（对应 config.Net.VerifyTLS）。
func ApplyFull(cfg config.AccelCfg, verifyTLS bool) {
	snapMu.Lock()
	snapCfg, snapTLS = cfg, verifyTLS
	snapMu.Unlock()
}

// ApplyAll 从完整应用配置提取 accel + net.verify_tls 快照。
// main.go 启动与 SaveConfig 热更各调用一次（接线契约点）。
func ApplyAll(cfg *config.Config) {
	if cfg == nil {
		return
	}
	ApplyFull(cfg.Accel, cfg.Net.VerifyTLS)
}

// Snapshot 返回当前生效的 accel 配置快照。
func Snapshot() config.AccelCfg {
	snapMu.RLock()
	defer snapMu.RUnlock()
	return snapCfg
}

// MaybeStart 域命中且 enabled 时异步启动测速注入（立即返回，不阻塞任务创建）；
// 禁用或非命中域直接返回 false——零注入、零 goroutine。
// inj 以接口传入，避免 accel 反向依赖 multiuri。
func MaybeStart(inj Injector, taskURIs []string) bool {
	if len(taskURIs) == 0 || inj == nil {
		return false
	}
	cfg := Snapshot()
	if !cfg.Enabled {
		return false
	}
	return ProbeAndInject(taskURIs, cfg, inj)
}

// probeResult 是单条探测结论。
type probeResult struct {
	url       string
	ok        bool
	resumable bool // 可续传（Accept-Ranges: bytes 或 206 响应）
	rtt       time.Duration
}

// ProbeAndInject 异步测速并注入（验收③主路径）：
// 对原 URL（taskURIs[0]）与各镜像并发探测，评分 = 可续传优先、RTT 小者优先；
// 胜者为镜像时经 inj.InjectMirror 注入（原 URL 保留在源列表内作后备）；
// 全部探测失败或原站自身最优时维持原样（零注入）。
// 返回是否启动了探测 goroutine。调用方（MaybeStart）负责 enabled 门禁。
func ProbeAndInject(taskURIs []string, cfg config.AccelCfg, inj Injector) bool {
	if len(taskURIs) == 0 || inj == nil {
		return false
	}
	origin := strings.TrimSpace(taskURIs[0])
	kind, ok := IsAcceleratable(origin)
	if !ok {
		return false
	}
	mirrors := MirrorsFor(kind, CustomMirrorsFor(cfg, kind))
	timeout := normalizeTimeout(cfg.ProbeTimeoutMs)
	startedProbes.Add(1)
	go func() {
		snapMu.RLock()
		verifyTLS := snapTLS
		snapMu.RUnlock()
		client := newProbeClient(verifyTLS)

		targets := make([]string, 0, len(mirrors)+1)
		targets = append(targets, origin)
		seen := map[string]bool{origin: true}
		for _, m := range mirrors {
			mu, err := m.Build(origin)
			if err != nil || seen[mu] {
				continue // 非法/重复镜像条目跳过（⑤ 安全与去重）
			}
			seen[mu] = true
			targets = append(targets, mu)
		}

		results := make([]probeResult, len(targets))
		var wg sync.WaitGroup
		for i, t := range targets {
			wg.Add(1)
			go func(i int, target string) {
				defer wg.Done()
				pctx, cancel := context.WithTimeout(context.Background(), timeout)
				defer cancel()
				results[i] = probeOne(pctx, client, target)
			}(i, t)
		}
		wg.Wait()

		// 评分：可续传优先，RTT 小者优先；稳定排序保留镜像列表平局序
		sort.SliceStable(results, func(i, j int) bool {
			a, b := results[i], results[j]
			if a.ok != b.ok {
				return a.ok
			}
			if a.resumable != b.resumable {
				return a.resumable
			}
			return a.rtt < b.rtt
		})
		win := results[0]
		if !win.ok || win.url == origin {
			return // 全失败（或原站自身最优）→ 维持原样
		}
		if inj.InjectMirror(win.url) {
			injectedMirrors.Add(1)
		}
	}()
	return true
}

// normalizeTimeout 归一化探测超时：<=0 取默认，超上限截断。
func normalizeTimeout(ms int) time.Duration {
	if ms <= 0 {
		ms = DefaultProbeTimeoutMs
	}
	if ms > MaxProbeTimeoutMs {
		ms = MaxProbeTimeoutMs
	}
	return time.Duration(ms) * time.Millisecond
}

// newProbeClient 构建测速专用 HTTP 客户端（跟随重定向到镜像真实 CDN）。
func newProbeClient(verifyTLS bool) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify: !verifyTLS, //nolint:gosec // 跟随用户 verify_tls 配置
			},
			ForceAttemptHTTP2: true,
		},
	}
}

// probeOne 对 target 做一次探测：HEAD 优先（失败/4xx/5xx 回退
// GET Range: bytes=0-1）；RTT 记到响应头到达；只弃读极少量字节立即关闭。
func probeOne(ctx context.Context, client *http.Client, target string) probeResult {
	res := probeResult{url: target}
	// ① HEAD：Accept-Ranges: bytes 视为可续传
	if req, err := http.NewRequestWithContext(ctx, http.MethodHead, target, nil); err == nil {
		start := time.Now()
		if resp, derr := client.Do(req); derr == nil {
			el := time.Since(start)
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 2048))
			resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 400 {
				res.ok = true
				res.rtt = el
				res.resumable = strings.Contains(
					strings.ToLower(resp.Header.Get("Accept-Ranges")), "bytes")
				return res
			}
		}
	}
	// ② GET Range bytes=0-1：206 即可续传；部分服务器不接受 HEAD
	if req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil); err == nil {
		req.Header.Set("Range", "bytes=0-1")
		start := time.Now()
		if resp, derr := client.Do(req); derr == nil {
			el := time.Since(start)
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 2048))
			resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 400 {
				res.ok = true
				res.rtt = el
				res.resumable = resp.StatusCode == http.StatusPartialContent ||
					strings.Contains(strings.ToLower(resp.Header.Get("Accept-Ranges")), "bytes")
				return res
			}
		}
	}
	return res
}
