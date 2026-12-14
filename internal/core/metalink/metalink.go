// Package metalink 解析 Metalink 4（RFC 5854，`.meta4`）与 Metalink 3
// （`.metalink`，`<resources><url>` 形态）镜像清单，产出「同一文件的多个
// 镜像 URL + 期望校验值」，交给 internal/core/multiuri 做多源竞速。
//
// H-04（核实表 C 类：Metalink 多源竞速缺失）：引入前仓库内 `metaurl` 零命中、
// 无 `.meta4`/`.metalink` 解析，也无「多镜像同源竞速」。本包只负责
// **解析 / 排序 / 可用性择优**，竞速本身由既有 multiuri.Pool 承担——
// 调度层收到多个 URI 即建池竞速（AddURIOpts 既有行为，无需改动）。
//
// 安全约定（H-04 验收项）：
//   - 只接受 http/https/ftp 镜像地址；ftp 仅解析、不承诺可下（H-02：FTP
//     传输在手册 §1.2 仍属「规划中」，本包不引入 FTP 传输实现，命中 ftp
//     只保留地址并记一条 warning）；
//   - 拒绝 file://、data:、javascript: 等非网络 scheme；拒绝含 userinfo 的
//     URL（`http://user:pass@host/x`），避免清单把凭据投喂给任务层；
//   - XML 用 encoding/xml 流式解析，**不启用 entity 展开**：Go 标准库默认
//     不解析 DOCTYPE 内部子集、不展开自定义实体（未设置 Decoder.Entity 时
//     未知实体直接报错），billion laughs 天然失效；此处再对含 ENTITY 声明的
//     Directive 显式拒绝（纵深防御，可测）；
//   - 节点数 / 嵌套深度 / 文档字节数三重上限，超限返回 Err*（不做「尽量解析」）。
//
// 本包**不发任何网络请求**：可用性探测由调用方以 probe 回调注入
// （见 Pick），调度层只在需要取清单时才用现役 HTTP 客户端下载文档。
//
// H-04b（一期 5 条未决中的 3 条）：
//   - 多 `<file>` 展开：ParseAll 返回文档内**全部** `<file>`（每个一份
//     MetaLink），Parse 仍只取首个（既有调用方零适配）；
//   - metaurl 接入：MetaLink.TorrentMetaURLs 收集 mediatype=torrent 的
//     http/https 二次清单地址，由调度层取回 .torrent 后走既有 BT 入口；
//   - 本地 `.metalink` 路径：LocalPathOf 只解析**用户显式给出**的路径
//     （`file://` 或裸路径），文档内部引用的本地地址一律进 Refused
//     （防本地文件读取/SSRF，见 acceptURL）。
package metalink

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// 解析上限（H-04 验收：「>200 个 URL 的文档在节点上限内正常截断并给 warning」）。
const (
	// MaxURLs 单清单保留的镜像 URL 上限；超出部分截断并记一条 warning。
	MaxURLs = 256
	// MaxMetaURLs 单清单保留的 metaurl（torrent / 二次 metalink）上限。
	MaxMetaURLs = 32
	// MaxNodes XML 元素节点上限（防超大/膨胀文档）。
	MaxNodes = 4096
	// MaxDepth XML 元素嵌套深度上限。
	MaxDepth = 32
	// MaxDocBytes 单份清单字节上限（调用方可用 io.LimitReader 再收紧）。
	MaxDocBytes = 4 << 20
	// MaxFiles 单份文档展开的 <file> 上限（H-04b：多文件 → 多任务，需防
	// 「一个文档建上万任务」）；超出部分截断并记一条 warning。
	MaxFiles = 32
	// maxRefused 单文件保留的被拒地址条数上限（只用于日志/诊断）。
	maxRefused = 16
	// DefaultPriority 缺失 priority 属性时的排序权重（RFC 5854：数值越大越靠后）。
	DefaultPriority = 999999
	// maxWarnings 单次解析保留的 warning 上限（畸形文档不得刷爆日志/内存）。
	maxWarnings = 32
	// maxCaptureText 单个元素捕获的字符上限（畸形文档可能塞入超大文本）。
	maxCaptureText = 8192
)

// 解析/择优错误。
var (
	// ErrTooLarge 文档超过 MaxDocBytes。
	ErrTooLarge = errors.New("metalink: 文档超过大小上限")
	// ErrTooDeep XML 嵌套超过 MaxDepth。
	ErrTooDeep = errors.New("metalink: XML 嵌套超过深度上限")
	// ErrTooManyNodes XML 元素节点数超过 MaxNodes。
	ErrTooManyNodes = errors.New("metalink: XML 节点数超过上限")
	// ErrUnsafeEntity 文档含 ENTITY 声明（billion laughs 形态），拒绝解析。
	ErrUnsafeEntity = errors.New("metalink: 文档含 ENTITY 声明，拒绝解析")
	// ErrNoURL 未提供候选镜像 URL（Pick 入参为空）。
	ErrNoURL = errors.New("metalink: 未提供候选镜像 URL")
	// ErrEmptyDocument 文档内没有任何可接受的镜像地址。
	ErrEmptyDocument = errors.New("metalink: 文档内没有可用的 http/https/ftp 镜像地址")
)

// MetaLink 是**一个 `<file>`** 的已解析、已排序镜像清单（一个文档可含多个
// `<file>`：ParseAll 每个产出一份 MetaLink，Parse 只返回首个）。
//
// H-04 的单文件模型是「一个任务 = 一个输出文件」；H-04b 起调度层把多文件
// 文档展开成多个独立任务（每个 `<file>` 一个任务，共享 MetaLinkGroup）。
type MetaLink struct {
	// Name 建议输出文件名（取自 <file name="...">，已剥离路径与保留字符）。
	Name string
	// Size 声明文件大小（字节；0 = 未声明）。
	Size int64
	// Hashes 期望校验值，key 归一化为 "sha-256" / "sha-1" / "md5"，value 为
	// 小写 hex（已去 `0x` 前缀并做长度校验）。**仅记录**，本包不强制校验。
	Hashes map[string]string
	// URLs 镜像地址，已按 priority 升序排列（同优先级保持文档顺序，稳定排序）。
	URLs []string
	// MetaURLs metaurl 地址（RFC 5854：mediatype=torrent/metalink 的二次清单）。
	MetaURLs []string
	// TorrentMetaURLs H-04b：MetaURLs 中 **mediatype=torrent** 且为 http/https
	// 的子集（保持文档顺序）。空 = 该 file 没有可接入的 torrent 二次清单，
	// 调度层据此直接走 URLs（与引入前一致）。
	TorrentMetaURLs []string
	// Refused H-04b：被拒绝的地址原文（file://、data:、相对路径、含 userinfo…）。
	// **只用于日志与诊断，绝不参与下载**：调度层读到非空即记
	// `metalink-reject=` 日志（验收项「文档内本地路径 → 拒绝并记日志，不读取」）。
	Refused []string
	// Warnings 解析期问题（非法 URL / 非法 hash / 截断 / 拒绝 scheme…）。
	Warnings []string
	// Version 文档版本（3 或 4；0 = 无法判定，仅诊断用）。
	Version int
}

// 捕获元素种类。
const (
	capNone = iota
	capURL
	capMetaURL
	capHash
	capSize
	capName
)

// capture 是一次元素文本捕获的上下文。
type capture struct {
	kind  int
	depth int
	attrs map[string]string
	text  strings.Builder
}

// ranked 是排序前的镜像条目。
type ranked struct {
	url string
	pri int
}

// fileState 是**单个 `<file>`** 的解析状态（H-04b：一个文档可含多个 `<file>`；
// 去重集合 / 截断标志 / 告警配额一律按文件独立，互不串味）。
type fileState struct {
	ml        *MetaLink
	ranked    []ranked
	seen      map[string]struct{}
	seenMeta  map[string]struct{}
	truncated bool
	metaTrunc bool
	warnCap   bool
	ftpSeen   bool
}

// parser 保存单次解析的可变状态（避免把内部字段塞进对外结构体）。
type parser struct {
	files    []*fileState
	overflow bool // <file> 数量超过 MaxFiles（尾部文件被丢弃）
}

func newFileState() *fileState {
	return &fileState{
		ml:       &MetaLink{Hashes: map[string]string{}},
		seen:     map[string]struct{}{},
		seenMeta: map[string]struct{}{},
	}
}

// Parse 解析一份 Metalink 文档并返回**首个** `<file>`（既有调用方零适配）。
//
// H-04b：多 `<file>` 文档不再「仅展开第一个」——需要全量时用 ParseAll。
func Parse(r io.Reader) (*MetaLink, error) {
	docs, err := ParseAll(r)
	if err != nil {
		return nil, err
	}
	if len(docs) == 0 {
		return nil, ErrEmptyDocument
	}
	return docs[0], nil
}

// ParseAll 解析一份 Metalink 文档（Metalink 4 / Metalink 3 同入口），返回文档内
// **每个 `<file>` 一份** MetaLink（按文档顺序，最多 MaxFiles 个）。
//
// 行为契约：
//   - 每个 `<file>` 独立产出：name/size/hashes/URLs/metaurl 互不混淆，
//     URLs 按 priority 升序（缺省 DefaultPriority；v3 的 preference 折算）；
//   - `<url>`/`<metaurl>` 文本即地址；`<hash type="...">` 文本即校验值；
//     v4 的 size 在 file 属性上，v3 的 size 是 `<size>` 子元素（两者都支持）；
//   - metaurl 带 `mediatype="torrent"` 时另外记入 TorrentMetaURLs（H-04b
//     调度层据此优先建 BT 任务）；MetaURLs 仍收录全部 metaurl（语义不变）；
//   - 只有 metaurl、没有 `<url>` 的 `<file>` **保留**（torrent 二次清单可独立
//     成任务）；既无 `<url>` 也无 metaurl 的 `<file>` 丢弃并计入 Refused 统计；
//   - 全部 `<file>` 都不可用 → ErrEmptyDocument（错误文本带被拒地址样本）；
//   - 上限超限 → Err*（不是部分成功）。
func ParseAll(r io.Reader) ([]*MetaLink, error) {
	if r == nil {
		return nil, errors.New("metalink: nil reader")
	}
	p := &parser{}
	dec := xml.NewDecoder(&limitReader{r: r})
	var (
		depth     int
		nodes     int
		fileDepth int
		version   int
		cur       *capture
		curFile   *fileState
	)
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("metalink: XML 解析失败: %w", err)
		}
		switch t := tok.(type) {
		case xml.Directive:
			// 纵深防御：即使标准库不展开实体，含 ENTITY 声明的文档一律拒绝。
			if strings.Contains(strings.ToUpper(string(t)), "ENTITY") {
				return nil, ErrUnsafeEntity
			}
		case xml.StartElement:
			nodes++
			depth++
			if depth > MaxDepth {
				return nil, fmt.Errorf("%w（depth=%d）", ErrTooDeep, depth)
			}
			if nodes > MaxNodes {
				return nil, fmt.Errorf("%w（nodes=%d）", ErrTooManyNodes, nodes)
			}
			name := strings.ToLower(t.Name.Local)
			if name == "metalink" && depth == 1 && version == 0 && len(p.files) == 0 {
				version = versionOf(t.Attr)
				continue
			}
			if name == "file" && curFile == nil {
				if len(p.files) >= MaxFiles {
					// H-04b：文件数上限（防「一个文档建上万任务」）。
					p.overflow = true
					continue
				}
				fs := newFileState()
				p.files = append(p.files, fs)
				curFile = fs
				fileDepth = depth
				fs.applyFileAttrs(t.Attr)
				continue
			}
			if curFile != nil && depth > fileDepth && cur == nil {
				if k := captureKindOf(name); k != capNone {
					cur = &capture{kind: k, depth: depth, attrs: attrMap(t.Attr)}
				}
			}
		case xml.CharData:
			// 只累积当前捕获元素自身的文本（depth 相等 ⇒ 无嵌套子元素）。
			if cur != nil && depth == cur.depth && cur.text.Len() < maxCaptureText {
				cur.text.Write(t)
			}
		case xml.EndElement:
			if cur != nil && curFile != nil && depth == cur.depth {
				curFile.finish(cur)
				cur = nil
			}
			if fileDepth > 0 && depth == fileDepth {
				fileDepth, curFile = 0, nil
			}
			depth--
		}
	}
	return p.result(version)
}

// result 收尾：丢弃空文件、稳定排序、附 ftp/上限告警。
func (p *parser) result(version int) ([]*MetaLink, error) {
	out := make([]*MetaLink, 0, len(p.files))
	refused := 0
	var refusedSample []string
	for _, fs := range p.files {
		if len(fs.ranked) == 0 && len(fs.ml.TorrentMetaURLs) == 0 && len(fs.ml.MetaURLs) == 0 {
			// 既无镜像也无二次清单：该 <file> 无法成任务，丢弃（H-04b）。
			refused += len(fs.ml.Refused)
			refusedSample = append(refusedSample, fs.ml.Refused...)
			continue
		}
		fs.finalize()
		fs.ml.Version = version
		out = append(out, fs.ml)
	}
	if len(out) == 0 {
		if refused > 0 {
			// 验收项：文档内本地路径（file:///etc/passwd、相对路径）被拒绝后
			// 必须留痕——错误文本带上被拒地址，调用方原样落日志。
			return nil, fmt.Errorf("%w（拒绝 %d 个非网络地址：%s）",
				ErrEmptyDocument, refused, truncate(strings.Join(refusedSample, ", "), 160))
		}
		return nil, ErrEmptyDocument
	}
	if p.overflow && len(out[0].Warnings) < maxWarnings {
		out[0].Warnings = append(out[0].Warnings,
			fmt.Sprintf("文档 <file> 超过上限 %d，尾部文件已丢弃（H-04b 上限）", MaxFiles))
	}
	return out, nil
}

// IsMetaLinkURI 判定 URI 是否应按 Metalink 清单处理：http(s) 且路径以
// `.meta4` / `.metalink` 结尾（忽略 query/fragment 与大小写）。
// 纯字符串判定，零网络请求；Content-Type 形态见 IsMetaLinkContentType。
func IsMetaLinkURI(uri string) bool {
	u, err := url.Parse(strings.TrimSpace(uri))
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	default:
		return false
	}
	p := strings.ToLower(u.Path)
	return strings.HasSuffix(p, ".meta4") || strings.HasSuffix(p, ".metalink")
}

// IsMetaLinkContentType 判定 Content-Type 是否为 Metalink 清单
// （RFC 5854 `application/metalink4+xml`、Metalink 3 `application/metalink+xml`）。
// 参数剥离 `;charset=...` 并忽略大小写。
func IsMetaLinkContentType(ct string) bool {
	ct = strings.ToLower(strings.TrimSpace(ct))
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = strings.TrimSpace(ct[:i])
	}
	switch ct {
	case "application/metalink4+xml", "application/metalink+xml":
		return true
	}
	return false
}

// LocalPathOf 把「用户显式给出的本地 Metalink 文档地址」解析成本地文件路径
// （H-04b：`--add <本地 .meta4>` / `--add file:///C:/x.meta4`）。
//
// 只认两种形态，其余一律返回 ok=false（零行为差异，绝不把普通 URI 当文件读）：
//   - `file://` URI（host 为空或 localhost），路径以 `.meta4` / `.metalink` 结尾；
//   - 裸本地路径（不含 `://`、非 magnet:），同样要求上述后缀。
//
// 安全边界：**本函数只处理调用方（用户）显式输入的地址**；文档内部引用的
// 本地路径由 acceptURL 拒绝并记入 Refused，永远不会走到这里。
// 返回的路径是否可用（存在/是文件）由调用方 os.Open 判定。
func LocalPathOf(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "magnet:") || strings.HasPrefix(lower, "bitcoin:") {
		return "", false
	}
	if strings.Contains(lower, "://") {
		u, err := url.Parse(raw)
		if err != nil || !strings.EqualFold(u.Scheme, "file") {
			return "", false
		}
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			return "", false // file://host/share 形态不在支持范围（不做 UNC 解析）
		}
		p := u.Path
		// RFC 8089 的 file:///C:/x 解析后 Path=/C:/x：Windows 盘符前导斜杠要去掉。
		if len(p) >= 3 && p[0] == '/' && p[2] == ':' {
			p = p[1:]
		}
		if p == "" || !hasMetaLinkExt(p) {
			return "", false
		}
		return filepath.FromSlash(p), true
	}
	if !hasMetaLinkExt(raw) {
		return "", false
	}
	return raw, true
}

// hasMetaLinkExt 判定路径是否以 .meta4 / .metalink 结尾（大小写不敏感，
// 忽略 query/fragment：裸路径理论上不会有，但 file:// 可能带）。
func hasMetaLinkExt(p string) bool {
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	p = strings.ToLower(strings.TrimSpace(p))
	return strings.HasSuffix(p, ".meta4") || strings.HasSuffix(p, ".metalink")
}

type PickFailure struct {
	URL string
	Err error
}

// PickError 是「全部镜像都不可用」的聚合错误（H-04 验收项）。
// 支持 errors.As(&*PickError) 取逐条失败原因，Unwrap 支持 errors.Is。
type PickError struct {
	Failures []PickFailure
}

func (e *PickError) Error() string {
	if e == nil || len(e.Failures) == 0 {
		return "metalink: 没有可探测的镜像"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "metalink: %d 个镜像全部不可用", len(e.Failures))
	for _, f := range e.Failures {
		fmt.Fprintf(&b, "; %s: %v", f.URL, f.Err)
	}
	return b.String()
}

// Unwrap 返回逐条失败原因（Go 1.20 多错误展开）。
func (e *PickError) Unwrap() []error {
	if e == nil {
		return nil
	}
	out := make([]error, 0, len(e.Failures))
	for _, f := range e.Failures {
		out = append(out, f.Err)
	}
	return out
}

// Pick 按给定顺序（Parse 已按 priority 升序排好）逐个探测镜像可用性，
// 返回首个可用 URL；全部不可用返回 *PickError 聚合错误。
//
// **本函数不发网络**：可用性判定完全由调用方注入的 probe 完成（探测语义、
// 超时、代理、UA 都是调用方的事）。probe 返回的 size 在此仅用于「能否取到
// 尺寸」的判定，尺寸本身不参与择优——候选顺序已由清单 priority 决定，
// 需要按速度竞速时用 internal/core/multiuri.Pool（本包不重复实现）。
//
// ctx 取消立即返回（已收集的失败原因一并带回）；urls 为空返回 ErrNoURL。
func Pick(ctx context.Context, urls []string, probe func(string) (int64, error)) (string, error) {
	if len(urls) == 0 {
		return "", ErrNoURL
	}
	if probe == nil {
		return "", errors.New("metalink: Pick 需要注入 probe（本包不发网络）")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	failures := make([]PickFailure, 0, len(urls))
	for _, u := range urls {
		if err := ctx.Err(); err != nil {
			return "", &PickError{Failures: append(failures, PickFailure{URL: u, Err: err})}
		}
		if _, err := probe(u); err != nil {
			failures = append(failures, PickFailure{URL: u, Err: err})
			continue
		}
		return u, nil
	}
	return "", &PickError{Failures: failures}
}

// ---- 解析辅助 -----------------------------------------------------------

// limitReader 把文档读取限制在 MaxDocBytes：读满上限后只有真正的 EOF 才
// 允许结束，否则返回 ErrTooLarge（避免「恰好等于上限」被误判为超限）。
type limitReader struct {
	r io.Reader
	n int64
}

func (l *limitReader) Read(p []byte) (int, error) {
	if l.n >= MaxDocBytes {
		var one [1]byte
		n, err := l.r.Read(one[:])
		if n == 0 && errors.Is(err, io.EOF) {
			return 0, io.EOF
		}
		return 0, ErrTooLarge
	}
	if room := MaxDocBytes - l.n; int64(len(p)) > room {
		p = p[:room]
	}
	n, err := l.r.Read(p)
	l.n += int64(n)
	return n, err
}

func captureKindOf(name string) int {
	switch name {
	case "url":
		return capURL
	case "metaurl":
		return capMetaURL
	case "hash":
		return capHash
	case "size":
		return capSize
	case "name":
		return capName
	}
	return capNone
}

func attrMap(attrs []xml.Attr) map[string]string {
	if len(attrs) == 0 {
		return nil
	}
	out := make(map[string]string, len(attrs))
	for _, a := range attrs {
		out[strings.ToLower(a.Name.Local)] = strings.TrimSpace(a.Value)
	}
	return out
}

func versionOf(attrs []xml.Attr) int {
	for _, a := range attrs {
		if !strings.EqualFold(a.Name.Local, "version") {
			continue
		}
		v := strings.TrimSpace(a.Value)
		switch {
		case strings.HasPrefix(v, "3"):
			return 3
		case strings.HasPrefix(v, "4"):
			return 4
		}
	}
	return 0
}

func (fs *fileState) applyFileAttrs(attrs []xml.Attr) {
	for _, a := range attrs {
		switch strings.ToLower(a.Name.Local) {
		case "name":
			if fs.ml.Name == "" {
				fs.ml.Name = sanitizeName(a.Value)
			}
		case "size":
			if fs.ml.Size == 0 {
				if n, err := strconv.ParseInt(strings.TrimSpace(a.Value), 10, 64); err == nil && n > 0 {
					fs.ml.Size = n
				}
			}
		}
	}
}

func (fs *fileState) finish(c *capture) {
	txt := strings.TrimSpace(c.text.String())
	switch c.kind {
	case capURL, capMetaURL:
		u, err := fs.acceptURL(txt)
		if err != nil {
			fs.warnf("忽略地址 %s：%v", truncate(txt, 64), err)
			return
		}
		if c.kind == capMetaURL {
			fs.addMetaURL(u, isTorrentMediaType(c.attrs["mediatype"]))
			return
		}
		fs.addURL(u, priorityOf(c.attrs))
	case capHash:
		fs.addHash(c.attrs["type"], txt)
	case capSize:
		if fs.ml.Size > 0 {
			return
		}
		if n, err := strconv.ParseInt(txt, 10, 64); err == nil && n > 0 {
			fs.ml.Size = n
		}
	case capName:
		if fs.ml.Name == "" {
			fs.ml.Name = sanitizeName(txt)
		}
	}
}

// finalize 把 ranked 稳定排序后落成 URLs，并补 ftp 告警。
func (fs *fileState) finalize() {
	// 稳定排序：priority 升序，同优先级保持文档出现顺序（H-04 验收项）。
	sort.SliceStable(fs.ranked, func(i, j int) bool { return fs.ranked[i].pri < fs.ranked[j].pri })
	fs.ml.URLs = make([]string, 0, len(fs.ranked))
	for _, it := range fs.ranked {
		fs.ml.URLs = append(fs.ml.URLs, it.url)
	}
	if fs.ftpSeen {
		fs.warnf("清单含 ftp:// 镜像：仅解析保留，FTP 传输尚未实现（H-02）")
	}
}

// acceptURL 校验并归一化镜像地址（H-04 安全约束的唯一判定点）。
//
// H-04b：被拒地址同时记入 Refused（去重、上限 maxRefused），调用方据此落
// `metalink-reject=` 日志；**绝不**把本地路径（file://、相对路径）交给上层读取。
func (fs *fileState) acceptURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("空地址")
	}
	u, err := url.Parse(raw)
	if err != nil {
		fs.refuse(raw)
		return "", fmt.Errorf("URL 非法: %v", err)
	}
	if u.Scheme == "" {
		// 文档内相对路径（含 `//host/x` 协议相对形态）一律拒绝：不做基于清单
		// 地址的解析，避免把「清单里的本地/内网相对路径」变成可读目标。
		fs.refuse(raw)
		return "", errors.New("拒绝相对路径/无 scheme（只接受绝对 http/https/ftp 地址）")
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	case "ftp":
		// H-02：FTP 传输未实现，仅保留地址（由上层决定是否展示/跳过）。
		fs.ftpSeen = true
	case "file", "data", "javascript", "vbscript", "about", "blob":
		fs.refuse(raw)
		return "", fmt.Errorf("拒绝 %s: 非网络 scheme", strings.ToLower(u.Scheme))
	default:
		fs.refuse(raw)
		return "", fmt.Errorf("拒绝 %q: 仅接受 http/https/ftp", u.Scheme)
	}
	if u.User != nil {
		fs.refuse(raw)
		return "", errors.New("拒绝含 userinfo 的 URL")
	}
	if u.Host == "" {
		fs.refuse(raw)
		return "", errors.New("缺少主机名")
	}
	return raw, nil
}

// refuse 记录一个被拒地址（去重、限额；只用于日志/诊断）。
func (fs *fileState) refuse(raw string) {
	if len(fs.ml.Refused) >= maxRefused {
		return
	}
	v := truncate(strings.TrimSpace(raw), 96)
	for _, seen := range fs.ml.Refused {
		if seen == v {
			return
		}
	}
	fs.ml.Refused = append(fs.ml.Refused, v)
}

func (fs *fileState) addURL(u string, pri int) {
	if _, ok := fs.seen[u]; ok {
		return // 去重：同一地址在清单内重复出现时取首个优先级
	}
	if len(fs.ranked) >= MaxURLs {
		if !fs.truncated {
			fs.truncated = true
			fs.warnf("镜像地址超过上限 %d，已截断（H-04 上限）", MaxURLs)
		}
		return
	}
	fs.seen[u] = struct{}{}
	fs.ranked = append(fs.ranked, ranked{url: u, pri: pri})
}

func (fs *fileState) addMetaURL(u string, torrent bool) {
	if _, ok := fs.seenMeta[u]; ok {
		return
	}
	if len(fs.ml.MetaURLs) >= MaxMetaURLs {
		if !fs.metaTrunc {
			fs.metaTrunc = true
			fs.warnf("metaurl 超过上限 %d，已截断（H-04 上限）", MaxMetaURLs)
		}
		return
	}
	fs.seenMeta[u] = struct{}{}
	fs.ml.MetaURLs = append(fs.ml.MetaURLs, u)
	if torrent {
		// H-04b：mediatype=torrent 的二次清单 → 调度层优先建 BT 任务。
		fs.ml.TorrentMetaURLs = append(fs.ml.TorrentMetaURLs, u)
	}
}

func (fs *fileState) addHash(rawType, rawVal string) {
	typ := normalizeHashType(rawType)
	if typ == "" {
		if strings.TrimSpace(rawType) != "" {
			fs.warnf("忽略不支持的 hash 类型 %q（仅 sha-256/sha-1/md5）", truncate(rawType, 32))
		}
		return
	}
	val, err := normalizeHashValue(typ, rawVal)
	if err != nil {
		fs.warnf("忽略非法 hash（type=%s）：%v", typ, err)
		return
	}
	if _, ok := fs.ml.Hashes[typ]; !ok { // 同类型取首个
		fs.ml.Hashes[typ] = val
	}
}

func (fs *fileState) warnf(format string, args ...any) {
	if len(fs.ml.Warnings) >= maxWarnings {
		if !fs.warnCap {
			fs.warnCap = true
			fs.ml.Warnings = append(fs.ml.Warnings, fmt.Sprintf("更多警告已省略（H-04 上限 %d 条）", maxWarnings))
		}
		return
	}
	fs.ml.Warnings = append(fs.ml.Warnings, fmt.Sprintf(format, args...))
}

// isTorrentMediaType 判定 metaurl 的 mediatype 是否指向 torrent 种子。
// RFC 5854 的取值形如 `torrent` / `application/x-bittorrent`；缺省（空串）不算
// ——不臆测二次清单类型，宁可不接入也不误把二级 metalink 当种子。
func isTorrentMediaType(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "torrent", "application/x-bittorrent", "bittorrent":
		return true
	}
	return false
}

// priorityOf 取排序权重：priority（RFC 5854，1 最好）→ 缺省 DefaultPriority；
// Metalink 3 常用 preference（0-100，越大越优先）→ 折算 101-preference。
func priorityOf(attrs map[string]string) int {
	if v, ok := attrs["priority"]; ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
			return n
		}
	}
	if v, ok := attrs["preference"]; ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			if n < 0 {
				n = 0
			}
			if n > 100 {
				n = 100
			}
			return 101 - n
		}
	}
	return DefaultPriority
}

// hashHexLen 是接受的 hash 类型 → hex 长度。
var hashHexLen = map[string]int{"sha-256": 64, "sha-1": 40, "md5": 32}

// normalizeHashType 归一化 hash 类型名；不在白名单返回 ""。
// 只接受 sha-256 / sha-1 / md5（H-04 字段契约），sha-512/tiger/crc32 一律忽略。
func normalizeHashType(t string) string {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "sha-256", "sha256", "sha_256":
		return "sha-256"
	case "sha-1", "sha1", "sha_1":
		return "sha-1"
	case "md5":
		return "md5"
	}
	return ""
}

// normalizeHashValue 把校验值规范成小写 hex：去空白、去 0x 前缀、长度校验。
// RFC 5854 允许 base64 变体，本实现只接受 hex（H-04 字段契约），其余判非法。
func normalizeHashValue(typ, raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if len(v) > 2 && v[0] == '0' && (v[1] == 'x' || v[1] == 'X') {
		v = v[2:]
	}
	v = strings.ToLower(v)
	if v == "" {
		return "", errors.New("空值")
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') {
			continue
		}
		return "", fmt.Errorf("非十六进制字符 %q", c)
	}
	if want := hashHexLen[typ]; len(v) != want {
		return "", fmt.Errorf("长度 %d != %d", len(v), want)
	}
	return v, nil
}

// sanitizeName 把清单里的文件名收成「单段文件名」：剥离路径分量、去控制字符、
// Windows 保留字符替换为下划线；「.」「..」等非法名返回空串（由调用方回退）。
func sanitizeName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if i := strings.LastIndexAny(s, `/\`); i >= 0 {
		s = s[i+1:]
	}
	s = strings.TrimSpace(s)
	switch s {
	case "", ".", "..":
		return ""
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 0x20 || r == 0x7f:
			continue
		case strings.ContainsRune(`<>:"|?*`, r):
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
