// Package ytdlp 承接 R-20261205-015「yt-dlp 视频站解析桥接」：把视频站页面
// 地址交给外部 yt-dlp 进程解析成直链/播放列表，再交回本项目分段引擎下载。
//
// 设计约束（需求池 R-20261205-015 决策口径）：
//   - 不引入 FFmpeg（GPL）——yt-dlp（Unlicense）只作为独立外部进程做「解析」，
//     真正的下载仍由 internal/core/scheduler 的 HTTP/HLS 引擎完成，包里没有
//     任何转码/合流代码；
//   - 解析层零副作用可测：进程执行收敛到 RunFunc 注入点（默认 exec.CommandContext），
//     单测用注入执行器返回预制 JSON，完全不联网、不落盘、不起子进程；
//   - 配置为「快照回调」（Opts()）而非启动期拷贝：设置页保存 config 后
//     Resolver 下一次调用即读到新值，引擎无需重启，也无需热更代码。
package ytdlp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/textproto"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// Options 是解析器的配置快照（由宿主每次调用重新读取，热更即时生效）。
type Options struct {
	Enabled          bool   // 总开关（false = addUri 入口完全不走桥接）
	Binary           string // 显式 yt-dlp 路径（空 = 内置工具目录 → PATH）
	Format           string // yt-dlp -f 取值（空 = "b"：最佳单文件）
	Playlist         bool   // 是否解析播放列表（true = --flat-playlist 先枚举）
	MaxPlaylistItems int    // 播放列表最多解析条目（默认 10，硬上限 50）
	TimeoutSec       int    // 单次进程超时秒数（默认 30）
	DownloadURL      string // 一键安装下载地址（yt-dlp.exe）
}

// Media 是一条可直接交给分段引擎的解析结果。
type Media struct {
	URL     string            `json:"url"`
	Title   string            `json:"title"`
	Ext     string            `json:"ext"`
	Headers map[string]string `json:"headers,omitempty"` // 只保留 UA/Referer/Cookie/Origin
}

// RunFunc 是进程执行器签名（stdout/stderr/err 三态返回）。
// 测试用它替代真实 yt-dlp——本包任何测试都不得联网或起子进程。
type RunFunc func(ctx context.Context, bin string, args ...string) (stdout, stderr []byte, err error)

// Resolver 是视频站解析器。
type Resolver struct {
	DataDir string
	Opts    func() Options
	Logf    func(string, ...any)
	Run     RunFunc
}

const (
	// defaultFormat "b"：yt-dlp 的「最佳单文件」（已合流的 container），
	// 不会产出需要 FFmpeg 合流的分离流（本项目禁引入 FFmpeg）。
	defaultFormat           = "b"
	defaultTimeoutSec       = 30
	defaultMaxPlaylistItems = 10
	// maxPlaylistItemsHardCap 硬上限：防止畸形配置把一次 addUri 放大成几十次进程。
	maxPlaylistItemsHardCap = 50
	// maxErrTail 错误信息里 stderr 末行截断长度（字符数）。
	maxErrTail = 300
)

// New 构造 Resolver；Run 默认接 exec.CommandContext。
func New(dataDir string, opts func() Options, logf func(string, ...any)) *Resolver {
	return &Resolver{DataDir: dataDir, Opts: opts, Logf: logf, Run: execRunner}
}

// ToolPath 返回内置工具目录下的 yt-dlp.exe 路径（一键安装落点）。
func ToolPath(dataDir string) string {
	return filepath.Join(dataDir, "tools", "yt-dlp.exe")
}

// Options 返回当前配置快照（已补齐默认值并夹硬上限）。
func (r *Resolver) Options() Options {
	return r.opts().withDefaults()
}

// Enabled 报告桥接总开关；未接线（nil）视作关闭。
func (r *Resolver) Enabled() bool {
	return r.opts().Enabled
}

// Resolve 解析一个视频站地址。
// handled=false 表示地址不在白名单（调用方应回落到原有 addUri 路径），
// 此时返回 (nil,false,nil)，绝不产生错误也绝不执行外部进程。
func (r *Resolver) Resolve(ctx context.Context, rawURL string) ([]Media, bool, error) {
	if !Match(rawURL) {
		return nil, false, nil
	}
	if r == nil {
		return nil, true, errors.New("yt-dlp 未配置")
	}
	o := r.opts().withDefaults()
	bin, err := r.Locate()
	if err != nil {
		return nil, true, err
	}
	ms, err := r.resolveAt(ctx, bin, strings.TrimSpace(rawURL), o, 0)
	if err != nil {
		return nil, true, err
	}
	if len(ms) > o.MaxPlaylistItems {
		ms = ms[:o.MaxPlaylistItems] // 跨条目累计仍夹总条数上限
	}
	r.logf("ytdlp 解析 %s -> %d 条", redactURL(rawURL), len(ms))
	return ms, true, nil
}

// Version 执行 `<bin> --version` 并取首行。
func (r *Resolver) Version(ctx context.Context) (string, error) {
	bin, err := r.Locate()
	if err != nil {
		return "", err
	}
	o := r.opts().withDefaults()
	cctx, cancel := context.WithTimeout(ctx, time.Duration(o.TimeoutSec)*time.Second)
	defer cancel()
	stdout, stderr, err := r.run()(cctx, bin, "--version")
	if err != nil {
		return "", errors.New(r.errText(cctx, err, stderr, o.TimeoutSec))
	}
	v := firstLine(stdout)
	if v == "" {
		return "", errors.New("yt-dlp --version 输出为空")
	}
	return v, nil
}

// Locate 定位可执行的 yt-dlp：显式 Binary → 内置 tools 目录 → PATH。
// 返回绝对路径（失败时给出可操作的原因）。
func (r *Resolver) Locate() (string, error) {
	o := r.opts()
	// ① 显式配置的二进制：存在即可执行（Windows 上无法可靠预判可执行性，
	// 留给 Version/Resolve 实测——这样也允许测试注入替身文件）。
	if b := strings.TrimSpace(o.Binary); b != "" {
		if st, err := os.Stat(b); err == nil && !st.IsDir() {
			return absPath(b), nil
		}
		return "", fmt.Errorf("yt-dlp 不存在: %s", b)
	}
	// ② 设置页一键安装落点（走自家分段引擎下载的 yt-dlp.exe）。
	// 体积可信度由 status/InstalledTool 判定（半截下载不报"已安装"）；此处只做
	// 存在性判断——真正能否执行由 Version/Resolve 实测（也便于测试注入替身）。
	if r != nil && r.DataDir != "" {
		if p := ToolPath(r.DataDir); fileExists(p) {
			return absPath(p), nil
		}
	}
	// ③ PATH 探测（安装版/包管理器安装）。
	for _, name := range []string{"yt-dlp.exe", "yt-dlp"} {
		if lp, err := exec.LookPath(name); err == nil {
			return absPath(lp), nil
		}
	}
	return "", errors.New("yt-dlp 未安装（可在设置页一键安装，或把 yt-dlp 放进 PATH）")
}

// InstalledTool 判断 <dataDir>/tools/yt-dlp.exe 是否已存在（供 status RPC 复用）。
// 半截下载（任务暂停/失败）同样会留下文件，是否真正可用由 Version/Resolve 实测暴露；
// 完整安装流程的原子改名（.part → 正式名）列入后续版本。
func InstalledTool(dataDir string) bool {
	if dataDir == "" {
		return false
	}
	st, err := os.Stat(ToolPath(dataDir))
	return err == nil && !st.IsDir() && st.Size() > 0
}

// ---------------------------------------------------------------------------
// 域名白名单
// ---------------------------------------------------------------------------

// videoDomains 是已确认可由 yt-dlp 解析的站点域名族（含子域后缀匹配）。
// 只在白名单内唤起外部进程——避免把普通直链/未知站点无谓地交给 yt-dlp。
var videoDomains = []string{
	"youtube.com", "youtu.be", "youtube-nocookie.com",
	"bilibili.com", "b23.tv",
	"vimeo.com",
	"dailymotion.com",
	"twitch.tv",
	"nicovideo.jp",
	"twitter.com", "x.com",
	"instagram.com",
	"tiktok.com",
	"facebook.com",
	"soundcloud.com",
	"youku.com",
	"iqiyi.com",
	"douyin.com",
	"kuaishou.com",
	"acfun.cn",
	"ted.com",
	"archive.org",
}

// Match 判断地址是否属于视频站白名单（仅 http/https；大小写不敏感；
// www./m./任意子域按「.域名」后缀匹配，非后缀同名（notyoutube.com）不算）。
func Match(rawURL string) bool {
	raw := strings.TrimSpace(rawURL)
	if raw == "" {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return false
	}
	for _, d := range videoDomains {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// 解析核心
// ---------------------------------------------------------------------------

// videoJSON 是 yt-dlp -J 输出的所需子集（单视频/播放列表同构解析）。
type videoJSON struct {
	Type        string            `json:"_type"`
	URL         string            `json:"url"`
	Title       string            `json:"title"`
	Ext         string            `json:"ext"`
	WebpageURL  string            `json:"webpage_url"`
	HTTPHeaders map[string]string `json:"http_headers"`
	Formats     []formatJSON      `json:"formats"`
	Entries     []json.RawMessage `json:"entries"`
}

type formatJSON struct {
	FormatID    string            `json:"format_id"`
	URL         string            `json:"url"`
	Ext         string            `json:"ext"`
	VCodec      string            `json:"vcodec"`
	ACodec      string            `json:"acodec"`
	TBR         float64           `json:"tbr"`
	Height      int               `json:"height"`
	HTTPHeaders map[string]string `json:"http_headers"`
}

// resolveAt 执行一次解析（depth 0 = 顶层；depth>=1 = 播放列表条目级）。
// 深度限 1：条目再解析一次拿直链，不允许无限递归展开嵌套列表。
func (r *Resolver) resolveAt(ctx context.Context, bin, rawURL string, o Options, depth int) ([]Media, error) {
	obj, err := r.fetchJSON(ctx, bin, rawURL, o, depth == 0)
	if err != nil {
		return nil, err
	}
	if isPlaylist(obj) {
		return r.expandPlaylist(ctx, bin, obj, o, depth)
	}
	m, ok := mediaFromObject(obj, false)
	if !ok {
		return nil, errors.New("yt-dlp 未返回可下载直链")
	}
	return []Media{m}, nil
}

// expandPlaylist 逐条展开播放列表（顺序执行，最多 MaxPlaylistItems 条）。
func (r *Resolver) expandPlaylist(ctx context.Context, bin string, obj *videoJSON, o Options, depth int) ([]Media, error) {
	limit := o.MaxPlaylistItems
	out := make([]Media, 0, limit)
	var lastErr error
	for i, raw := range obj.Entries {
		if len(out) >= limit {
			break
		}
		var e videoJSON
		if err := json.Unmarshal(raw, &e); err != nil {
			lastErr = fmt.Errorf("播放列表条目 #%d 解析失败: %w", i+1, err)
			continue
		}
		// ① flat 枚举的条目自带 formats → 本地选流，不必再起进程。
		if len(e.Formats) > 0 {
			if m, ok := mediaFromObject(&e, true); ok {
				out = append(out, m)
				continue
			}
		}
		// ② 深度到顶（条目级）时到此为止：条目自身没有 formats 说明它是嵌套列表
		//    或纯页面地址——既不再起进程（防止嵌套列表把一次 addUri 放大成 N 层
		//    进程树），也不把页面地址当直链（否则会下一坨 HTML 而非媒体）。
		target := strings.TrimSpace(e.WebpageURL)
		if target == "" {
			target = strings.TrimSpace(e.URL)
		}
		if depth >= 1 {
			continue
		}
		if target == "" {
			continue
		}
		// ③ 条目级再解析一次（--no-playlist）：拿到真正的直链。
		ms, err := r.resolveAt(ctx, bin, target, o, depth+1)
		if err != nil {
			lastErr = err
			r.logf("ytdlp 播放列表条目 #%d 解析失败: %v", i+1, err)
			continue
		}
		out = append(out, ms...)
	}
	if len(out) == 0 {
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, errors.New("yt-dlp 播放列表为空")
	}
	return out, nil
}

// fetchJSON 跑一次 yt-dlp -J 并解析 JSON。
// allowPlaylist=true（且配置 Playlist=true）时加 --flat-playlist 先枚举，
// 否则 --no-playlist 只要单条。
func (r *Resolver) fetchJSON(ctx context.Context, bin, rawURL string, o Options, allowPlaylist bool) (*videoJSON, error) {
	args := []string{"-J", "--no-warnings", "--no-progress", "--ignore-config", "-f", o.Format}
	if allowPlaylist && o.Playlist {
		args = append(args, "--flat-playlist")
	} else {
		args = append(args, "--no-playlist")
	}
	args = append(args, rawURL)

	cctx, cancel := context.WithTimeout(ctx, time.Duration(o.TimeoutSec)*time.Second)
	defer cancel()
	stdout, stderr, err := r.run()(cctx, bin, args...)
	if err != nil {
		return nil, errors.New(r.errText(cctx, err, stderr, o.TimeoutSec))
	}
	body, jerr := extractJSON(stdout)
	if jerr != nil {
		return nil, jerr
	}
	var obj videoJSON
	if uerr := json.Unmarshal(body, &obj); uerr != nil {
		return nil, fmt.Errorf("yt-dlp JSON 解析失败: %v", uerr)
	}
	return &obj, nil
}

// isPlaylist 判定对象是否为播放列表（_type=playlist/multi_video 或含 entries）。
func isPlaylist(obj *videoJSON) bool {
	if obj == nil {
		return false
	}
	switch obj.Type {
	case "playlist", "multi_video":
		return true
	}
	return len(obj.Entries) > 0
}

// mediaFromObject 从单视频对象里取一条 Media。
// preferFormats=true 时优先用 formats 选流（播放列表条目里顶层 url 常是
// 页面地址/视频 id，直链只在 formats 里），否则按契约优先顶层 url。
func mediaFromObject(obj *videoJSON, preferFormats bool) (Media, bool) {
	if obj == nil {
		return Media{}, false
	}
	direct := strings.TrimSpace(obj.URL)
	sel := pickFormat(obj.Formats)
	selURL := ""
	if sel != nil {
		selURL = strings.TrimSpace(sel.URL)
	}
	chosen := ""
	usedFormat := false
	switch {
	case !preferFormats && direct != "":
		chosen = direct
	case selURL != "":
		chosen, usedFormat = selURL, true
	default:
		chosen = direct
	}
	if chosen == "" {
		return Media{}, false
	}
	ext := strings.TrimSpace(obj.Ext)
	if ext == "" {
		ext = guessExt(chosen)
	}
	if ext == "" {
		ext = "mp4"
	}
	title := strings.TrimSpace(obj.Title)
	if title == "" {
		title = fmt.Sprintf("video-%d", time.Now().Unix())
	}
	headers := map[string]string{}
	if usedFormat && sel != nil {
		mergeAllowedHeaders(headers, sel.HTTPHeaders)
	}
	mergeAllowedHeaders(headers, obj.HTTPHeaders)
	if len(headers) == 0 {
		headers = nil
	}
	return Media{URL: chosen, Title: title, Ext: ext, Headers: headers}, true
}

// pickFormat 选「音视频同体」的最佳格式：vcodec/acodec 都不是 none，
// 按 tbr 降序、同 tbr 再按 height 降序。
func pickFormat(formats []formatJSON) *formatJSON {
	var best *formatJSON
	for i := range formats {
		f := &formats[i]
		if strings.TrimSpace(f.URL) == "" {
			continue
		}
		if strings.EqualFold(f.VCodec, "none") || strings.EqualFold(f.ACodec, "none") {
			continue // 分离流需要 FFmpeg 合流 → 不选
		}
		if best == nil || betterFormat(f, best) {
			best = f
		}
	}
	return best
}

func betterFormat(a, b *formatJSON) bool {
	if a.TBR != b.TBR {
		return a.TBR > b.TBR
	}
	return a.Height > b.Height
}

// allowedHeaderKeys yt-dlp 的 http_headers 只保留这四个键（防盗链所需），
// 其余（X-*、Accept 等）丢弃，避免把上游的探测型头带进任务。
var allowedHeaderKeys = map[string]string{
	"user-agent": "User-Agent",
	"referer":    "Referer",
	"cookie":     "Cookie",
	"origin":     "Origin",
}

// mergeAllowedHeaders 过滤并合并 http_headers（键归一到 canonical 形态）。
func mergeAllowedHeaders(dst map[string]string, src map[string]string) {
	for k, v := range src {
		canon, ok := allowedHeaderKeys[strings.ToLower(strings.TrimSpace(k))]
		if !ok || strings.TrimSpace(v) == "" {
			continue
		}
		dst[textproto.CanonicalMIMEHeaderKey(canon)] = v
	}
}

// ---------------------------------------------------------------------------
// 输出净化与工具函数
// ---------------------------------------------------------------------------

// SafeName 按 Windows 文件名规则净化 title 并拼上 .ext：
// \ / : * ? " < > | 与控制字符 → _，去首尾空格与点，压缩连续空格，
// 空则 "video"，截断 120 字符。
func SafeName(title, ext string) string {
	name := strings.Map(func(r rune) rune {
		switch r {
		case '\\', '/', ':', '*', '?', '"', '<', '>', '|':
			return '_'
		}
		if r < 0x20 || r == 0x7f {
			return '_'
		}
		return r
	}, title)
	name = strings.Join(strings.Fields(name), " ") // 压缩空白（含连续空格/制表符）
	name = strings.Trim(name, " .")
	if name == "" {
		name = "video"
	}
	if runes := []rune(name); len(runes) > 120 {
		name = strings.Trim(string(runes[:120]), " .")
		if name == "" {
			name = "video"
		}
	}
	// REVIEW-FIX-20261211（安全）：ext 来自 yt-dlp 外部输出（不可信数据），
	// 必须与 title 同表净化并做白名单校验，否则 "mp4/../../../x" 会拼出目录穿越文件名
	// （rpc.prepareAdd 无同名冲突时不做 filepath.Base）。
	e := strings.TrimPrefix(strings.TrimSpace(ext), ".")
	e = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return -1 // 丢弃其余字符（含 / \ : . 等分隔符）
	}, e)
	e = strings.ToLower(e)
	if len(e) == 0 || len(e) > 5 {
		return name
	}
	return name + "." + e
}

// extractJSON 从 stdout 里抠出 JSON 主体：yt-dlp 偶有进度/警告混进 stdout，
// 从第一个 '{' 截到最后一个 '}' 再交给 encoding/json。
func extractJSON(stdout []byte) ([]byte, error) {
	i := bytes.IndexByte(stdout, '{')
	j := bytes.LastIndexByte(stdout, '}')
	if i < 0 || j < 0 || j <= i {
		return nil, errors.New("yt-dlp 输出不含 JSON（解析失败）")
	}
	return stdout[i : j+1], nil
}

// guessExt 从直链路径猜扩展名（2~5 位字母数字，否则空）。
func guessExt(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(u.Path), "."))
	if len(ext) < 2 || len(ext) > 5 {
		return ""
	}
	for _, c := range ext {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return ""
		}
	}
	return ext
}

func execRunner(ctx context.Context, bin string, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.SysProcAttr = hideWindowAttr() // GUI 引擎无控制台，避免黑框闪现
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	return out.Bytes(), errb.Bytes(), err
}

func (r *Resolver) opts() Options {
	if r == nil || r.Opts == nil {
		return Options{}
	}
	return r.Opts()
}

func (r *Resolver) run() RunFunc {
	if r != nil && r.Run != nil {
		return r.Run
	}
	return execRunner
}

func (r *Resolver) logf(format string, a ...any) {
	if r != nil && r.Logf != nil {
		r.Logf(format, a...)
	}
}

// errText 统一错误文案：超时 / 非零退出取 stderr 末行（截断 300 字符）。
func (r *Resolver) errText(ctx context.Context, err error, stderr []byte, timeoutSec int) string {
	if isTimeout(ctx, err) {
		return fmt.Sprintf("yt-dlp 超时(%ds)", timeoutSec)
	}
	msg := lastLine(stderr)
	if msg == "" {
		msg = err.Error()
	}
	return truncateRunes(msg, maxErrTail)
}

func isTimeout(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	return ctx.Err() != nil // exec.CommandContext 被杀时错误可能只带 signal
}

func (o Options) withDefaults() Options {
	if strings.TrimSpace(o.Format) == "" {
		o.Format = defaultFormat
	}
	if o.TimeoutSec <= 0 {
		o.TimeoutSec = defaultTimeoutSec
	}
	if o.MaxPlaylistItems <= 0 {
		o.MaxPlaylistItems = defaultMaxPlaylistItems
	}
	if o.MaxPlaylistItems > maxPlaylistItemsHardCap {
		o.MaxPlaylistItems = maxPlaylistItemsHardCap
	}
	return o
}

func firstLine(b []byte) string {
	s := strings.TrimSpace(string(b))
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

func lastLine(b []byte) string {
	s := strings.TrimRight(string(b), "\r\n \t")
	if s == "" {
		return ""
	}
	if i := strings.LastIndexAny(s, "\r\n"); i >= 0 {
		s = s[i+1:]
	}
	return strings.TrimSpace(s)
}

func truncateRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func absPath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

// redactURL 日志里只留 scheme+host+path，避免把带签名的 query 写进日志。
func redactURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "(unparsed)"
	}
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}
