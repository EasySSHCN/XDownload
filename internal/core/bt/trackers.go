// trackers.go —— H-52/H-53 tracker 源合并入库 + 健康度评分（核实表 C 类）。
//
// 改动前的现状（2026-12-13 核实）：
//   - config.BTCfg.TrackerSyncHours 有字段、无消费方；
//   - internal/core/bt 只在 addIn 里把 7 条公共 tracker 硬编码拼进磁力 URI，
//     没有"多源合并去重 + 上限入库"的入口，也没有缓存列表文件的概念；
//   - 没有任何 tracker 级健康度：某个 tracker 常年只超时，也不会被剔除。
//
// 本文件补两块能力（都对"没有缓存文件 / 没有健康度文件"的存量用户零行为差异）：
//
//	H-52 MergeTrackerSources：多源（内置列表 + <btDataDir>/trackers/list.txt）
//	     逐行解析 → 规范化 → 去重保序 → 上限 6144 截断（截断时返回 ErrTrackerLimit，
//	     但结果仍然有效）。addIn 里原本硬编码的公共 tracker 并入点改为消费本函数
//	     的合并结果，列表在"无缓存文件"时与改动前逐条一致。
//	H-53 TrackerHealth：每 tracker 的成功/失败事件 → 连续失败 ≥3 从活跃集移除，
//	     成功一次清零；score 用 7 天半衰期的简单指数衰减（成功 +1 / 失败 −1，
//	     无随机）。状态落 <btDataDir>/trackers/health.json（原子写 + schemaVersion）；
//	     读到损坏文件时回退空集并把坏文件留成 .corrupt-<ts>（绝不静默覆盖）。
//
// 明确不做的部分：TrackerSyncHours 的网络同步（本任务不联网）。启动/首次取列表时
// 只记一行 tracker-sync=manual(skip)，表示"同步是人工投放 list.txt，程序不拉取"。
//
// 目录约定与 H-54 同根：btDataDir 即 Manager.defaultDir（cmd 层已按
// "cacheDir 非空用 cacheDir、否则 dataDir" 解析并拼上 "bt"）。
package bt

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// TrackerLimitDefault H-52：合并结果上限（手册 §3.3 "上限 6144"）。
	TrackerLimitDefault = 6144
	// trackerDirName H-52：<btDataDir>/trackers/（列表缓存 + 健康度同根）
	trackerDirName = "trackers"
	// trackerListFileName H-52：人工投放的缓存列表（存在才用；程序不联网拉取）
	trackerListFileName = "list.txt"
	// trackerHealthFileName H-53：健康度状态文件
	trackerHealthFileName = "health.json"
	// TrackerHealthSchemaVersion H-53：健康度文件格式版本（带版本号便于迁移）
	TrackerHealthSchemaVersion = 1
	// trackerFailRemoveThreshold H-53：连续失败达到此值即从活跃集移除
	trackerFailRemoveThreshold = 3
	// trackerScoreHalfLife H-53：评分衰减半衰期（7 天）
	trackerScoreHalfLife = 7 * 24 * time.Hour
	// trackerCorruptSuffix H-53：损坏文件留档后缀（.corrupt-<unix-ts>）
	trackerCorruptSuffix = ".corrupt-"
)

// ErrTrackerLimit H-52：合并结果超过上限被截断。调用方用
// errors.Is(err, ErrTrackerLimit) 判定——此时返回的列表依然可用（已截断到 limit）。
var ErrTrackerLimit = errors.New("bt tracker list truncated at limit")

// trackerSchemes H-52：接受的 tracker 地址 scheme。
// 只认 udp / http / https / wss（手册 §3.3 口径；ws 明文与其余 scheme 一律丢弃）。
var trackerSchemes = map[string]struct{}{
	"udp":   {},
	"http":  {},
	"https": {},
	"wss":   {},
}

// builtinTrackerList H-52：内置公共 tracker（原 addIn 里的硬编码列表，逐条搬出，
// 顺序与取值不变——这是"无缓存文件时零行为差异"的判据基础）。
// TRKLST-20261202：已剔除 2015 年停运的 open.demonii.com（纯超时黑洞）。
func builtinTrackerList() []string {
	return []string{
		"udp://tracker.opentrackr.org:1337/announce",
		"udp://tracker.openbittorrent.com:6969/announce",
		"udp://exodus.desync.com:6969/announce",
		"udp://tracker.torrent.eu.org:451/announce",
		"https://tracker.tamersunion.net:443/announce",
		"https://tracker.gbitt.info:443/announce",
		"http://tracker.gbitt.info:80/announce",
	}
}

// trackersRoot H-52：tracker 数据目录（<btDataDir>/trackers）。
// Manager 未初始化（defaultDir 为空）时返回 ""——所有读写路径都按"无目录"跳过。
func (m *Manager) trackersRoot() string {
	if m == nil || m.defaultDir == "" {
		return ""
	}
	return filepath.Join(m.defaultDir, trackerDirName)
}

// MergeTrackerSources H-52：多源 tracker 列表合并。
//
// 每个源按行处理（调用方可直接传 strings.Split 后的切片）：
//   - 跳过空行、以 '#' 开头的注释行、以及任何不可解析/非 tracker scheme 的行；
//   - 规范化：去首尾空白、scheme 与 host 转小写、去掉路径尾部多余的 '/'；
//     注意不动 query（tracker 的 passkey 属于敏感值，只做原样保留）；
//   - 去重保序：首次出现的顺序即输出顺序（同一 tracker 的不同大小写/尾斜杠写法算同一条）；
//   - 上限：超过 limit（≤0 用 TrackerLimitDefault=6144）即截断，返回 ErrTrackerLimit。
//
// limit ≤0 视为使用默认上限；截断时返回的列表已经截到 limit，error 只表达"有丢弃"，
// 调用方可以既用结果又记日志。
func MergeTrackerSources(sources [][]string, limit int) ([]string, error) {
	if limit <= 0 {
		limit = TrackerLimitDefault
	}
	out := make([]string, 0, 32)
	seen := make(map[string]struct{}, 32)
	for _, src := range sources {
		for _, raw := range src {
			tr, ok := normalizeTrackerURL(raw)
			if !ok {
				continue
			}
			if _, dup := seen[tr]; dup {
				continue
			}
			seen[tr] = struct{}{}
			out = append(out, tr)
		}
	}
	if len(out) <= limit {
		return out, nil
	}
	total := len(out)
	out = out[:limit]
	return out, fmt.Errorf("%w: 上限 %d，已截断 %d 条（合并后共 %d 条）",
		ErrTrackerLimit, limit, total-limit, total)
}

// normalizeTrackerURL H-52：单行规范化。返回 ("", false) 表示该行应被丢弃
// （空行/注释/不可解析/非 tracker scheme/缺 host）。
//
// 规范化只在"不影响 tracker 语义"的维度上动手：
//   - 首尾空白（含 \r，Windows 换行）；'#' 开头的注释行；
//   - scheme 与 host 大小写（DNS 大小写不敏感、scheme 本身大小写不敏感）；
//   - 路径尾部 '/'（announce 后多一个斜杠是常见的手抄错误）。
//
// 刻意不重排/不重编码 query：passkey 之类参数一个字节都不能变，否则 tracker 不认。
func normalizeTrackerURL(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(s, "#") {
		return "", false
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if _, ok := trackerSchemes[scheme]; !ok {
		return "", false
	}
	u.Scheme = scheme
	u.Host = strings.ToLower(u.Host)
	out := u.String()
	// 只削路径部分的尾部 '/'，query 原样保留（含 ? 之后的一切）。
	if i := strings.IndexByte(out, '?'); i >= 0 {
		out = strings.TrimRight(out[:i], "/") + out[i:]
	} else {
		out = strings.TrimRight(out, "/")
	}
	if out == "" {
		return "", false
	}
	return out, true
}

// ---------------------------------------------------------------------------
// H-53 Tracker 健康度
// ---------------------------------------------------------------------------

// trackerEntry H-53：单个 tracker 的持久化状态。
// 字段全部小写下划线 JSON 键，便于人工排障时直接读 health.json。
type trackerEntry struct {
	// Failures 连续失败次数（成功一次即清零；达到阈值触发移除）
	Failures int `json:"consecutive_failures"`
	// Score 健康评分（成功 +1 / 失败 −1，按 7 天半衰期衰减；无随机）
	Score float64 `json:"score"`
	// UpdatedAt 最近一次事件时间（评分衰减的基准点）
	UpdatedAt time.Time `json:"updated_at"`
	// RemovedAt 从活跃集移除的时间（零值=仍活跃）
	RemovedAt time.Time `json:"removed_at,omitempty"`
}

// trackerHealthFile H-53：health.json 的落盘形态（带 schemaVersion）。
type trackerHealthFile struct {
	SchemaVersion int                      `json:"schemaVersion"`
	Entries       map[string]*trackerEntry `json:"entries"`
}

// TrackerHealth H-53：tracker 健康度状态机（并发安全）。
//
// 语义边界：
//   - 事件只改内存，落盘由调用方显式 Save（避免每条事件一次 fsync）；
//   - 连续失败 ≥3 → 记 removedAt 并计入"移除"（RecordFailure 返回 true）；
//     已被移除后继续失败不再重复返回 true（触发点只看"活跃→移除"这一跳）；
//   - 成功一次：失败计数清零、removedAt 清零（重新纳入活跃集）、score +1。
type TrackerHealth struct {
	mu      sync.Mutex
	dir     string // <btDataDir>/trackers
	entries map[string]*trackerEntry
}

// NewTrackerHealth H-53：以 trackers 目录（<btDataDir>/trackers）创建状态机。
// 不读盘——调用方按需调 Load（不存在=空集，等价于"没有健康度"）。
func NewTrackerHealth(trackersDir string) *TrackerHealth {
	return &TrackerHealth{dir: trackersDir, entries: map[string]*trackerEntry{}}
}

// Path H-53：health.json 路径（dir 为空时返回 ""）。
func (h *TrackerHealth) Path() string {
	if h == nil || h.dir == "" {
		return ""
	}
	return filepath.Join(h.dir, trackerHealthFileName)
}

// Load H-53：从 health.json 读入状态。
//
// 只有"文件不存在"与"文件损坏"两种情形返回 nil（都归一为"空集"，不阻塞启动）：
//   - 不存在：全新安装，空集；
//   - 损坏：留档为 .corrupt-<ts>（保留现场供排障），空集继续跑；
//   - 其它 IO 错误：原样返回，调用方记日志后按空集继续。
//
// 版本号高于本程序支持时按"不可读"处理（同样留档而不是覆盖写），
// 避免降级运行时把高版本数据写坏。
func (h *TrackerHealth) Load() error {
	if h == nil {
		return errors.New("tracker health: nil")
	}
	path := h.Path()
	if path == "" {
		return errors.New("tracker health: 目录未初始化")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil // 无文件 = 空集 = 与改动前零行为差异
		}
		return err
	}
	f, derr := decodeTrackerHealth(b)
	if derr != nil {
		moved := quarantineTrackerFile(path, time.Now())
		log.Printf("[bt] tracker-health-corrupt path=%s archived=%s reason=%v", path, moved, derr)
		h.mu.Lock()
		h.entries = map[string]*trackerEntry{}
		h.mu.Unlock()
		return nil
	}
	h.mu.Lock()
	h.entries = f.Entries
	h.mu.Unlock()
	return nil
}

// decodeTrackerHealth H-53：解析 health.json（容忍 UTF-8 BOM，与 config/persist 同口径）。
func decodeTrackerHealth(b []byte) (*trackerHealthFile, error) {
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		b = b[3:] // 外部编辑器/PowerShell 常写 BOM
	}
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 {
		return nil, errors.New("empty tracker health file")
	}
	var f trackerHealthFile
	if err := json.Unmarshal(trimmed, &f); err != nil {
		return nil, err
	}
	if f.SchemaVersion <= 0 {
		return nil, errors.New("tracker health missing schemaVersion")
	}
	if f.SchemaVersion > TrackerHealthSchemaVersion {
		return nil, fmt.Errorf("schemaVersion %d 高于本程序支持的 %d",
			f.SchemaVersion, TrackerHealthSchemaVersion)
	}
	entries := make(map[string]*trackerEntry, len(f.Entries))
	for k, e := range f.Entries {
		key, ok := normalizeTrackerURL(k)
		if !ok || e == nil {
			continue // 丢弃无法规范化的键与空值，不让坏数据进内存
		}
		entries[key] = e
	}
	f.Entries = entries
	return &f, nil
}

// Save H-53：把状态原子写入 health.json（tmp → fsync → rename，复用本包唯一的
// 原子写实现 atomicWriteTorrent：任一失败路径都删除 tmp，目录里不留 .tmp-*）。
func (h *TrackerHealth) Save() error {
	if h == nil {
		return errors.New("tracker health: nil")
	}
	path := h.Path()
	if path == "" {
		return errors.New("tracker health: 目录未初始化")
	}
	h.mu.Lock()
	snap := trackerHealthFile{
		SchemaVersion: TrackerHealthSchemaVersion,
		Entries:       make(map[string]*trackerEntry, len(h.entries)),
	}
	for k, e := range h.entries {
		if e == nil {
			continue
		}
		c := *e
		snap.Entries[k] = &c
	}
	h.mu.Unlock()
	b, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteTorrent(path, b)
}

// entryLocked 取（必要时创建）某 tracker 的状态。调用方必须持有 h.mu。
func (h *TrackerHealth) entryLocked(key string, at time.Time) *trackerEntry {
	e := h.entries[key]
	if e == nil {
		e = &trackerEntry{UpdatedAt: at}
		h.entries[key] = e
	}
	return e
}

// RecordSuccess H-53：记一次成功。失败计数与移除标记清零，score +1（先按半衰期
// 衰减到 at 再 +1）。tr 无法规范化时静默忽略（脏输入不改状态）。
func (h *TrackerHealth) RecordSuccess(tr string, at time.Time) {
	if h == nil {
		return
	}
	key, ok := normalizeTrackerURL(tr)
	if !ok {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.entryLocked(key, at)
	e.Score = decayTrackerScore(e.Score, e.UpdatedAt, at) + 1
	e.UpdatedAt = at
	e.Failures = 0
	e.RemovedAt = time.Time{}
	e.Score = roundTrackerScore(e.Score)
}

// RecordFailure H-53：记一次失败，返回是否"本次触发移除"（连续失败数达到 3）。
// 已被移除的 tracker 继续失败返回 false——触发点是活跃→移除那一跳。
func (h *TrackerHealth) RecordFailure(tr string, at time.Time) bool {
	if h == nil {
		return false
	}
	key, ok := normalizeTrackerURL(tr)
	if !ok {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.entryLocked(key, at)
	e.Score = decayTrackerScore(e.Score, e.UpdatedAt, at) - 1
	e.UpdatedAt = at
	e.Failures++
	e.Score = roundTrackerScore(e.Score)
	if e.Failures >= trackerFailRemoveThreshold && e.RemovedAt.IsZero() {
		e.RemovedAt = at
		return true
	}
	return false
}

// Score H-53：返回当前时间点的衰减后评分（未记录过的 tracker 为 0）。
// 衰减基准是最近一次事件时间 UpdatedAt，半衰期 7 天：score*0.5^(dt/7d)。
func (h *TrackerHealth) Score(tr string) float64 {
	if h == nil {
		return 0
	}
	key, ok := normalizeTrackerURL(tr)
	if !ok {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.entries[key]
	if e == nil {
		return 0
	}
	return roundTrackerScore(decayTrackerScore(e.Score, e.UpdatedAt, time.Now()))
}

// Removed H-53：该 tracker 是否已被移出活跃集。
func (h *TrackerHealth) Removed(tr string) bool {
	if h == nil {
		return false
	}
	key, ok := normalizeTrackerURL(tr)
	if !ok {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.entries[key]
	return e != nil && !e.RemovedAt.IsZero()
}

// Active H-53：当前活跃 tracker 集合（按字典序，保证跨次读盘/跨进程稳定）。
// 只返回"有状态且未被移除"的 tracker——没有任何记录时返回 nil。
//
// now 目前不参与活跃判定（判定只看 removedAt）；参数保留以匹配接口契约，
// 供后续按时间窗做"冷却期后复活"时使用，避免调用方届时改签名。
func (h *TrackerHealth) Active(now time.Time) []string {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	keys := make([]string, 0, len(h.entries))
	for k, e := range h.entries {
		if e == nil || !e.RemovedAt.IsZero() {
			continue
		}
		keys = append(keys, k)
	}
	h.mu.Unlock()
	_ = now
	sort.Strings(keys)
	return keys
}

// FilterActive H-53：从列表里剔除已移除的 tracker，其余**保序原样**返回。
// 空健康度（无 health.json）时列表逐条不变——这是"无健康文件零行为差异"的落点。
func (h *TrackerHealth) FilterActive(list []string, now time.Time) []string {
	if h == nil {
		return list
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	_ = now
	out := make([]string, 0, len(list))
	for _, tr := range list {
		key, ok := normalizeTrackerURL(tr)
		if !ok {
			out = append(out, tr) // 不在本包规范范围内：原样保留，不做二次裁决
			continue
		}
		if e := h.entries[key]; e != nil && !e.RemovedAt.IsZero() {
			continue
		}
		out = append(out, tr)
	}
	return out
}

// decayTrackerScore H-53：按半衰期把历史评分衰减到 to 时刻。
// 半衰期 7 天：dt=7d → ×0.5；dt=14d → ×0.25。纯数学、无随机、无时间源依赖。
func decayTrackerScore(score float64, from, to time.Time) float64 {
	if score == 0 || from.IsZero() || !to.After(from) {
		return score
	}
	dt := to.Sub(from)
	return score * math.Pow(0.5, float64(dt)/float64(trackerScoreHalfLife))
}

// roundTrackerScore H-53：评分保留 6 位小数，避免浮点尾差写进 health.json
// 之后每次读盘都产生"文件变化"（也无益于排障可读性）。
func roundTrackerScore(v float64) float64 {
	return math.Round(v*1e6) / 1e6
}

// quarantineTrackerFile H-53：把损坏文件改名留档为 <name>.corrupt-<unix-ts>
// （同名冲突时追加 -1..-N）。返回留档路径；改名失败返回 ""（原文件保持不动，
// 只记日志——绝不为了"看起来干净"而删除用户数据）。
func quarantineTrackerFile(path string, ts time.Time) string {
	base := path + trackerCorruptSuffix + strconv.FormatInt(ts.Unix(), 10)
	for i := 0; i < 100; i++ {
		dst := base
		if i > 0 {
			dst = base + "-" + strconv.Itoa(i)
		}
		if _, err := os.Stat(dst); err == nil {
			continue // 同秒内多次损坏：换序号，绝不覆盖已有留档
		}
		if err := os.Rename(path, dst); err != nil {
			return ""
		}
		return dst
	}
	return ""
}

// readTrackerListFile H-52：读 <trackersDir>/list.txt（人工投放的多 CDN 源缓存）。
// 文件不存在/不可读 → nil（调用方按"没有缓存"处理，与改动前完全一致）。
func readTrackerListFile(trackersDir string) []string {
	if trackersDir == "" {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(trackersDir, trackerListFileName))
	if err != nil {
		return nil
	}
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		b = b[3:]
	}
	return strings.Split(string(b), "\n")
}

// publicTrackers H-52/H-53：本次会话使用的公共 tracker 列表（进程内只算一次）。
//
// 组合顺序 = 内置列表 → 缓存文件（<btDataDir>/trackers/list.txt，存在才用），
// 再按健康度剔除已移除项。**无缓存文件、无 health.json 时结果与改动前 addIn 里
// 硬编码的 7 条逐条一致**（同序同值），这是零行为差异的落点。
//
// TrackerSyncHours 的网络同步不在本任务范围：这里只记一行
// tracker-sync=manual(skip)，表示列表靠人工投放 list.txt，程序不拉取。
func (m *Manager) publicTrackers() []string {
	m.trackerOnce.Do(func() {
		root := m.trackersRoot()
		health := NewTrackerHealth(root)
		if err := health.Load(); err != nil {
			log.Printf("[bt] tracker-health-load-skip path=%s err=%v", health.Path(), err)
		}
		m.trackerHealth = health

		srcs := [][]string{builtinTrackerList()}
		cached := readTrackerListFile(root)
		if len(cached) > 0 {
			srcs = append(srcs, cached)
		}
		list, err := MergeTrackerSources(srcs, TrackerLimitDefault)
		if err != nil {
			// 截断不是失败：结果已截到上限，照常使用（errors.Is 可判 ErrTrackerLimit）。
			log.Printf("[bt] tracker-list-truncated=%v", err)
		}
		list = health.FilterActive(list, time.Now())
		m.trackers = list
		log.Printf("[bt] tracker-source=builtin+cache count=%d cache=%v health=%v tracker-sync=manual(skip)",
			len(list), len(cached) > 0, health.Path())
	})
	return m.trackers
}

// Trackers H-52/H-53 只读查询：返回本次会话实际使用的公共 tracker 列表
// （供排障与单测断言；返回副本，调用方随意改不影响内部状态）。
func (m *Manager) Trackers() []string {
	list := m.publicTrackers()
	out := make([]string, len(list))
	copy(out, list)
	return out
}

// TrackerHealth H-53 只读访问：返回健康度状态机（首次调用会触发列表初始化）。
// 供后续 tracker 探测/调度层记录成功失败事件；本任务不新增任何主动探测。
func (m *Manager) Health() *TrackerHealth {
	m.publicTrackers()
	return m.trackerHealth
}
