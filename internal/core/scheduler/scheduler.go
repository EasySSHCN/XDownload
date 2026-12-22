// Package scheduler manages the global task queue, per-task lifecycle
// (probing/running/merging/paused/error/done) and 5s persistence.
package scheduler

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xdownload/xdownload/internal/config"
	"github.com/xdownload/xdownload/internal/core/bt"
	"github.com/xdownload/xdownload/internal/core/hls"
	"github.com/xdownload/xdownload/internal/core/indexhub"
	"github.com/xdownload/xdownload/internal/core/integrity"
	"github.com/xdownload/xdownload/internal/core/limit"
	"github.com/xdownload/xdownload/internal/core/multiuri"
	"github.com/xdownload/xdownload/internal/core/persist"
	"github.com/xdownload/xdownload/internal/core/segmenter"
	"github.com/xdownload/xdownload/internal/fsutil"
	"github.com/xdownload/xdownload/internal/webhook"
	"golang.org/x/time/rate"
)

// TaskState enumerates task lifecycle states.
type TaskState string

const (
	StateProbing TaskState = "probing"
	StateRunning TaskState = "running"
	StateMerging TaskState = "merging"
	StatePaused  TaskState = "paused"
	StateError   TaskState = "error"
	StateDone    TaskState = "done"
	// StateWaiting E-04：已 Start 但运行槽已满，在 FIFO 等待队列中（不启动
	// 任何 goroutine）。重启恢复时落回 paused（队列仅在内存），facade 将其
	// 映射到既有契约状态 waiting。
	StateWaiting TaskState = "waiting"
)

// Kind 任务类型标记（R-20261205-007）："" = 普通 HTTP/BT；KindHLS = HLS/M3U8。
const KindHLS = "hls"

// E-04 连接上限常量：默认 32（与 segmenter.MaxConns / settings 默认一致），
// 可配置上限 64（与冻结契约 settings.connectionsPerTask/task connections 的
// 1..64 范围一致）。
const (
	defaultTaskConnections = 32
	maxTaskConnections     = segmenter.MaxConfigurableConns
)

// Task is the scheduler-facing task record exposed to RPC/WebUI.
type Task struct {
	ID       string              `json:"gid"`
	URIs     []string            `json:"uris"`
	State    TaskState           `json:"status"`
	Dir      string              `json:"dir"`
	Out      string              `json:"out"`
	Total    int64               `json:"totalLength"`
	Done     int64               `json:"completedLength"`
	Speed    int64               `json:"downloadSpeed"`
	ETag     string              `json:"-"`
	LastMod  string              `json:"-"`
	ErrMsg   string              `json:"errorMessage,omitempty"`
	Segments []segmenter.Segment `json:"-"`
	// Kind 任务类型（R-20261205-007）："" = 普通 HTTP；"hls" = HLS 引擎任务。
	// R-20261207-012：HLS 任务的 Total/Done 语义 = 累计已知分片字节/已完成
	// 分片字节（字节口径，与 HTTP 同字段同义；tellStatus totalLength/
	// completedLength/pieces_* 与 integrity 尺寸同口径）。
	Kind string `json:"-"`
	// Header 任务级 HTTP 请求头（R-20261207-009：aria2 addUri options
	// user-agent/referer/header 的解析产物，注入探测/分片/HLS 全链路请求）。
	// 创建后只读（AddURIOpts/AddHLSOpts 写入一次，此后无写者），并发读取
	// 沿用 Task 既有模式（与 URIs/Dir/Out 同级：创建期写入 + 只读共享）。
	// BT/磁力任务写入但生命周期不消费（header 对 BT 无意义，忽略语义）。
	//
	// R-20261205-017：UpdateTask 是唯一运行期写者——写入时机被约束在
	// "运行 goroutine 已退出（runDone 关闭）之后"（见 scheduler_edit.go），
	// 因此与其他字段的并发读模型保持一致（写者独占运行期之外）。
	Header map[string]string `json:"-"`
	// Proxy 任务级代理（R-20261205-017）：http/https/socks5 URL；
	// 空串 = 无任务级代理，走现役全局 client（与引入前零差异）。
	// 运行期写入时机同 Header（UpdateTask 暂停落地后替换）。落盘到任务 JSON
	// （persist.TaskRow.Proxy），旧存档无此字段 → 反序列化为空串 = 全局语义。
	Proxy string `json:"proxy,omitempty"`
	// HeadersRef/ProxyRef 任务级密钥引用（H-03 手机端重构）：非空时表示
	// Header/Proxy 的值来自宿主 resolve_secret 回调，属于运行时敏感值，
	// **不会进入 tasks.json 的 headers/proxy 字段**；恢复时由上层（facade）
	// 通过 hostOps 按 ref 重新解析并调用 ApplyRuntimeSecrets 注入。ref 本身
	// 不是密钥，随 TaskRow 的 headers_ref/proxy_ref 落盘以便新进程重解析。
	// 桌面直接传 header/proxy 的任务这两个字段为空，落盘行为与引入前一致。
	HeadersRef string `json:"-"`
	ProxyRef   string `json:"-"`
	// MetaLinkHashes H-04：Metalink 清单声明的期望校验值（key = sha-256/
	// sha-1/md5，value = 小写 hex）。**仅记录，不强制校验**：既有
	// integrity.Fingerprint 是「本地实算指纹」而非期望值，语义不同故不复用；
	// 也刻意不进 persist.TaskRow——重启恢复后该字段为空即「不校验」，
	// 与引入前行为一致（不改变任何既有落库/校验链路）。
	MetaLinkHashes map[string]string `json:"metalink,omitempty"`
	// MetaLinkGroup H-04b：多 `<file>` 文档展开出的任务共享同一个组标记
	// （`ml-<16hex>`，一个文档一个），供「只拿首个 gid 的 aria2.addUri 之后
	// 反查同组其余任务」。空串 = 非 metalink 多文件展开（含单文件展开、
	// 普通任务）——与引入前零差异。与 MetaLinkHashes 同口径：**仅内存**，
	// 不进 persist.TaskRow（重启后该字段为空即「无组」，不改变任何落库链路）。
	MetaLinkGroup string `json:"metalink_group,omitempty"`
	// BTPHASE-20261202：BT/磁力任务元数据发现阶段的细分提示（"正在发现节点…"）。
	// 空串 = 无细分阶段（HTTP 任务恒空；BT 拿到元数据或失败后清空）。
	// 与 aria2 兼容层无关的扩展字段，仅 WebUI 展示。
	StatusText string `json:"statusText,omitempty"`
	// SelectedFiles BT/磁力任务的文件选择集合（BTFRAGSEL-20261211，手机版
	// 方案 §6.3「文件列表（勾选下载）」）。三态语义：
	//   nil（字段缺失/旧任务/非 BT 任务） = 全选，与引入前零行为差异；
	//   [0,2]                            = 只下索引 0、2 两个文件（升序去重）；
	//   空切片 []                        = 全部取消（引擎允许，SelectBTFiles 拒绝）。
	// 并发模型：RPC goroutine 写（SelectBTFiles），运行 goroutine 每秒读
	// （进度口径）与恢复路径读（元数据就绪后应用），故 selMu 保护——读写一律
	// 走 SelectedFilesSnapshot / SetSelectedFiles，勿直接取字段。
	SelectedFiles []int `json:"selected_files,omitempty"`

	// P5 INTEGRITY（R-20261129-012）：终态后台异步校验结果
	Fingerprint *integrity.Fingerprint `json:"-"` // 本地指纹（path,size,sha256,mtime）③
	Verified    bool                   `json:"verified"`
	VerifyErr   string                 `json:"verifyError,omitempty"`

	pool    *multiuri.Pool
	cancel  context.CancelFunc
	created time.Time
	// runDone 本次运行的退出信号（R-20261205-017）：Start 每次重建，
	// 运行 goroutine 的 defer 关闭。UpdateTask 的"暂停等待落地"用它做条件
	// 等待（≤2s，见 scheduler_edit.go）——不阻塞 RPC，也不靠 sleep 猜时序。
	// nil = 从无运行实例（paused/done/error/重启恢复的任务）。
	runDone chan struct{}
	// bt 当前 BT/磁力会话（BTDEL-20261128：Remove 时连数据一起删）
	bt *bt.Torrent
	// selMu 保护 SelectedFiles（BTFRAGSEL-20261211）：RPC 写 + 运行 goroutine
	// 每秒读 + 落盘读三方并发，裸切片读写在 Go 内存模型下即数据竞争。
	// 与 t.bt 的既有约定不同——t.bt 只在运行 goroutine 内写、RPC 只读。
	selMu sync.Mutex
	// CONNS-20261202：HTTP 连接快照集散点（runTask 时注入；BT 任务恒 nil，
	// BT 侧连接信息走 bt.Torrent.PeerSnapshot）
	connHub *segmenter.ConnHub
	// ELAPSED-20261128：任务进入终态（done/error）或被暂停的时间点。
	// 已用时长 = finished(非零)-created，否则 now-created；避免已完成任务
	// 时长持续增长。
	finished time.Time
	// R-20261207-012：原 hlsBytes 字节旁路通道废止——HLS Total/Done 已改为
	// 字节口径（见 Kind 注释），真实字节数直接由 Total/Done 承载。

	// E-04：per-task 连接上限（0 = 跟随 scheduler 默认值；范围 1..64）。
	// 仅作用于 HTTP 分片链路（BT/HLS 引擎无连接数参数，接受但不影响）。
	Connections int `json:"-"`
	// ChecksumAlgo/ChecksumExpected W-13：期望成品校验值（空 = 不校验）。
	// 由上层 TaskOpts 在创建/恢复时写入，运行期只读。
	ChecksumAlgo     string `json:"-"`
	ChecksumExpected string `json:"-"`
	// v2 checksum observability (internal keys persisted incrementally):
	// status pending|verifying|verified|mismatch|skipped, actual computed
	// digest, and reason (required when skipped).
	ChecksumStatus string `json:"-"`
	ChecksumActual string `json:"-"`
	ChecksumReason string `json:"-"`
	// LimitBps v2 task-level download limit in bytes/second (0 = global only).
	LimitBps int64 `json:"-"`
	// MetadataState for bt/magnet (fetching|ready|failed); empty for others.
	MetadataState string `json:"-"`
	// limitTask is the hot-updatable per-task bucket (never nil after add).
	limitTask *rate.Limiter
	// E-04：跨会话时间戳（epoch 秒，0 = 未发生），受 s.mu 保护并经 TaskTimes
	// 暴露给 facade。startedAt = 首次进入 StateRunning；completedAt = 首次进入
	// 终态（done/error），resume 清空、再次终态写新值；暂停时两值保持原样。
	startedAt   int64
	completedAt int64
	// E-04：是否在 maxConcurrent FIFO 等待队列中（受 s.mu 保护）。
	queued bool
}

// Created 返回任务创建时间（RPC/WS 已用时长展示用）。
func (t *Task) Created() time.Time { return t.created }

// ElapsedSec 返回已用时长（秒）。终态/暂停按冻结点计算，运行中实时计算。
func (t *Task) ElapsedSec() int64 {
	if t.finished.IsZero() {
		return int64(time.Since(t.created).Seconds())
	}
	return int64(t.finished.Sub(t.created).Seconds())
}

// ElapsedMs 返回已用时长（毫秒，R-20261207-004 webhook 载荷用）。终态/暂停
// 按冻结点计算，运行中实时计算（与 ElapsedSec 同口径，保留毫秒精度）。
func (t *Task) ElapsedMs() int64 {
	if t.finished.IsZero() {
		return time.Since(t.created).Milliseconds()
	}
	return t.finished.Sub(t.created).Milliseconds()
}

// finishAt 在进入终态/暂停时冻结时长；幂等（首个冻结点生效）。
func (t *Task) finishAt() {
	if t.finished.IsZero() {
		t.finished = time.Now()
	}
}

// resume 清除冻结点（重新开始计时），并清除上一次终态的 completedAt
// （E-04：重试离开终态后再入终态写新值；startedAt 保持首次进入 running 的值）。
func (t *Task) resume() {
	t.finished = time.Time{}
	t.completedAt = 0
}

// markStarted 首次进入 StateRunning 时记录 startedAt（epoch 秒，幂等）。
func (t *Task) markStarted() {
	if t.startedAt == 0 {
		t.startedAt = time.Now().Unix()
	}
}

// markCompleted 首次进入终态（done/error）时记录 completedAt（epoch 秒，幂等；
// 新一次运行由 resume 清零后重新记录）。
func (t *Task) markCompleted() {
	if t.completedAt == 0 {
		t.completedAt = time.Now().Unix()
	}
}

// TaskTimes 返回任务跨会话时间戳（E-04；epoch 秒，nil = 未发生）。
// 受 s.mu 保护；任务不存在返回 nil, nil。
func (s *Scheduler) TaskTimes(id string) (startedAt, completedAt *int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.tasks[id]
	if t == nil {
		return nil, nil
	}
	return unixPtr(t.startedAt), unixPtr(t.completedAt)
}

func unixPtr(v int64) *int64 {
	if v <= 0 {
		return nil
	}
	cp := v
	return &cp
}

// BTSession 返回 BT/磁力会话句柄（RPC 任务详情面板用），无会话返回 nil。
func (t *Task) BTSession() *bt.Torrent { return t.bt }

// SelectedFilesSnapshot 返回文件选择集合的副本（BTFRAGSEL-20261211）。
// nil = 全选（旧任务/非 BT 任务）；非 nil 的返回值恒为独立底层数组，
// 调用方可安全遍历/缓存而不担心被 SelectBTFiles 并发改写。
func (t *Task) SelectedFilesSnapshot() []int {
	t.selMu.Lock()
	defer t.selMu.Unlock()
	if t.SelectedFiles == nil {
		return nil
	}
	out := make([]int, len(t.SelectedFiles))
	copy(out, t.SelectedFiles)
	return out
}

// SetSelectedFiles 写入文件选择集合（nil = 全选，空切片 = 全部取消）。
// 恒复制入参：调用方的切片后续变化不会回写任务状态。
func (t *Task) SetSelectedFiles(v []int) {
	t.selMu.Lock()
	defer t.selMu.Unlock()
	if v == nil {
		t.SelectedFiles = nil
		return
	}
	cp := make([]int, len(v))
	copy(cp, v)
	t.SelectedFiles = cp
}

// Segments 返回分片位图快照（RPC 任务详情面板用）。
func (t *Task) SegSnapshot() []segmenter.Segment { return t.Segments }

// ConnHub 返回 HTTP 连接快照集散点（CONNS-20261202 详情面板连接列表；
// nil = 非 HTTP 任务或本轮未运行，无数据）。
func (t *Task) ConnHub() *segmenter.ConnHub { return t.connHub }

// Scheduler owns tasks, workers and persistence.
type Scheduler struct {
	mu      sync.Mutex
	tasks   map[string]*Task
	order   []string
	store   *persist.Store
	client  *http.Client
	dataDir string
	maxConc int
	// E-04 并发闸门状态（受 s.mu 保护）：queue = StateWaiting 的 FIFO 任务 ID；
	// running = 已占运行槽的 goroutine 数（含 Pause 后正在收尾的 goroutine）。
	queue   []string
	running int
	// E-04：默认连接上限（0 = 出厂默认 32；SetDefaultConnections 夹取 1..64）。
	defaultConns int
	// W-13 v2：defaultConns 的无锁原子镜像（facade 摘要面取配置上限时不再
	// 取 s.mu，消除 e.mu→s.mu 锁序边；见 SetDefaultConnections/TaskConnectionsCap）。
	defaultConnsSnap atomic.Int64
	// DirOverride 非空时作为未指定 dir 的任务的默认保存目录（设置页可改，重启生效）
	DirOverride string
	BT          *bt.Manager // 可选：BT/磁力子系统（桌面模式注入）
	btCfg       config.BTCfg
	// SEEDCTL-20261205：btCfg 现含做种开关/限速且设置页可热更，读写加锁
	btCfgMu sync.Mutex
	// LIMIT v2: exact bytes/second global + per-task buckets (0=unlimited).
	// globalLimiter is allocated once and hot-updated in place so running
	// tasks see globalLimitBps changes without restart.
	limitMu       sync.Mutex
	globalDownBps int64
	taskDownBps   int64
	globalLimiter *rate.Limiter
	// P5 INTEGRITY（R-20261129-012 ①）：设置页校验开关（默认整文件开/分块关）
	verifyMu     sync.Mutex
	verifySHA    bool
	verifyBlocks bool
	// P8 IDXHUB（R-20261129-014）：镜像索引服务客户端（nil/未启用=零行为差异）
	// R-20261207-008 ②：设置页热更（SaveConfig → SetIndexHub）与任务 goroutine
	// 的并发读取（AddURI 分支判定）竞争同一裸指针，indexHubMu 保护——与
	// notifierMu/verifyMu/btCfgMu/limitMu 同款：热更字段一律加锁（终审遗留收敛）。
	indexHubMu sync.Mutex
	indexhub   *indexhub.Client
	// R-20261207-004：任务终态通知回调（nil = 未启用，零行为差异）。
	// 设置页热更（SetNotifier）与任务 goroutine 的终态读取并发，notifierMu
	// 保护——与 verifyMu/btCfgMu/limitMu 同款：热更字段一律加锁，裸指针写读
	// 在 Go 内存模型下即数据竞争（R-20261207 终审修正）。
	notifierMu sync.Mutex
	notifier   WebhookNotifier
	// R-20261205-017：任务级代理 client 缓存（实现见 scheduler_edit.go 的
	// clientFor）。proxyMu 独立于 s.mu：clientFor 在下载 goroutine 高频调用，
	// 不能与任务表锁串行；netGen 在 SetNetClient 时自增，使旧 TLS 配置构建
	// 的缓存项自然失效（key = netGen|proxy）。
	proxyMu      sync.Mutex
	proxyClients map[string]*http.Client
	proxyOrder   []string
	netGen       uint64
	// R-20261205-015 ②：HLS 直播录制配置（nil = 出厂默认：录制开、上限 30
	// 分钟）。设置页热更（SetHLSConfig，见 scheduler_hls.go）与任务 goroutine
	// 的读取并发，hlsMu 保护——与 verifyMu/notifierMu 同款：热更字段一律加锁。
	hlsMu  sync.Mutex
	hlsCfg *config.HLSCfg
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// SetVerifyConfig 热更校验开关（整文件 SHA-256 / 4MB 分块校验）。
func (s *Scheduler) SetVerifyConfig(shaOn, blocksOn bool) {
	s.verifyMu.Lock()
	s.verifySHA, s.verifyBlocks = shaOn, blocksOn
	s.verifyMu.Unlock()
}

// SetNetClient 热更传输客户端（GD-006/R-20261205-006）：设置页改
// net.tls_fingerprint / net.verify_tls 后即时生效。运行中任务继续持有
// 旧 client（Download 已按值传入），新任务用新 client。s.mu 保护 client 字段。
func (s *Scheduler) SetNetClient(n config.NetCfg) {
	s.mu.Lock()
	s.client = segmenter.NewHTTPClientWithNet(n)
	s.mu.Unlock()
	// R-20261205-017：全局传输配置变了，任务级代理 client 的 TLS 指纹也过期
	// （缓存 key 含 netGen，自增即令旧项不可达，无需逐项重建连接池）。
	s.proxyMu.Lock()
	s.netGen++
	s.proxyMu.Unlock()
}

// SetSeedEnabled 热更做种开关（SEEDCTL-20261205）：false=任务下载完成后立即
// 断开全部节点，不再对外上传；true=按做种比例/时间继续做种（即时生效）。
func (s *Scheduler) SetSeedEnabled(on bool) {
	s.btCfgMu.Lock()
	s.btCfg.SeedEnabled = on
	s.btCfgMu.Unlock()
}

// snapshotBTCfg 返回 btCfg 一致性快照（做种分支与热更并发安全）。
func (s *Scheduler) snapshotBTCfg() config.BTCfg {
	s.btCfgMu.Lock()
	defer s.btCfgMu.Unlock()
	return s.btCfg
}

// SetIndexHub 注入镜像索引服务客户端（P8）；nil = 禁用。可热更。
// R-20261207-008 ②：与 SetNotifier 同款加锁——热更裸写与任务 goroutine 的
// 裸读并发即数据竞争（终审遗留收敛）。
func (s *Scheduler) SetIndexHub(c *indexhub.Client) {
	s.indexHubMu.Lock()
	s.indexhub = c
	s.indexHubMu.Unlock()
}

// indexHubSnapshot 返回当前镜像索引客户端（与热更并发安全）。
func (s *Scheduler) indexHubSnapshot() *indexhub.Client {
	s.indexHubMu.Lock()
	defer s.indexHubMu.Unlock()
	return s.indexhub
}

// WebhookNotifier 任务终态通知回调接口（R-20261207-004）。
// 生产实现：webhook.Notifier（结构化类型天然匹配，本包不依赖其内部细节）。
type WebhookNotifier interface {
	// Notify 投递终态事件（实现方按 Events 过滤 + POST + 退避重试）。
	Notify(evt webhook.TaskEvent) error
	// RunOnSuccessCmd success 终态的可选本地命令（占位符/白名单见 webhook 包）。
	RunOnSuccessCmd(path string, size int64) error
}

// SetNotifier 注入任务终态通知器（R-20261207-004）；nil = 禁用。可热更。
func (s *Scheduler) SetNotifier(n WebhookNotifier) {
	s.notifierMu.Lock()
	s.notifier = n
	s.notifierMu.Unlock()
}

// notifierSnapshot 返回当前通知器（与热更并发安全）。
func (s *Scheduler) notifierSnapshot() WebhookNotifier {
	s.notifierMu.Lock()
	defer s.notifierMu.Unlock()
	return s.notifier
}

// notifyTerminal 任务终态外呼挂点（只加挂点不重构）：异步派发事件，永不
// 阻塞状态机；success 终态额外触发 OnSuccessCmd 本地命令。notifier 为 nil
// 时零开销直返（webhook.URL 为空时实现侧同样零行为）。
//
// webhook POST 与本地命令是两路独立副作用，各起一个 goroutine 互不阻塞：
// webhook 端点故障时的退避重试（1s/2s/4s + 每次超时）不能拖住"下载后脚本"，
// 反过来 60s 脚本上限也不拖住外呼（R-20261207 终审修正）。失败一律记日志——
// 静默丢弃会让配置错的 webhook URL / 脚本无从排查。两路均不入 s.wg：
// Shutdown 的 10s 窗不等待 fire-and-forget 外呼（实施报告已知边界 1）。
func (s *Scheduler) notifyTerminal(t *Task, state string, errMsg string) {
	n := s.notifierSnapshot()
	if n == nil {
		return
	}
	total := t.Total // R-20261207-012：HLS Total 亦为字节口径，与 HTTP 同源同义
	evt := webhook.TaskEvent{
		ID:         t.ID,
		Name:       t.Out,
		TotalBytes: total,
		ElapsedMs:  t.ElapsedMs(),
		State:      state,
		Error:      errMsg,
	}
	path := filepath.Join(t.Dir, t.Out)
	go func() {
		if err := n.Notify(evt); err != nil {
			log.Printf("[webhook] 任务 %s 的 %s 事件通知失败: %v", evt.ID, evt.State, err)
		}
	}()
	if state == webhook.StateSuccess {
		go func() {
			if err := n.RunOnSuccessCmd(path, evt.TotalBytes); err != nil {
				log.Printf("[webhook] 任务 %s 的下载后命令失败: %v", evt.ID, err)
			}
		}()
	}
}

// ApplyLimits 热更新全局下行/任务级默认下行限速（KB/s，0=不限速）。
// Retained for legacy desktop callers; v2 uses ApplyLimitsBps (exact bytes/s).
func (s *Scheduler) ApplyLimits(globalDownKB, taskKB int64) {
	s.ApplyLimitsBps(kbToBytesSched(globalDownKB), kbToBytesSched(taskKB))
}

func kbToBytesSched(kb int64) int64 {
	if kb <= 0 {
		return 0
	}
	return kb * 1024
}

// ApplyLimitsBps hot-updates global and default per-task download limits in
// exact bytes/second. +0 means unlimited. The global bucket is shared by all
// tasks and updated in place.
func (s *Scheduler) ApplyLimitsBps(globalBps, taskBps int64) {
	if globalBps < 0 {
		globalBps = 0
	}
	if taskBps < 0 {
		taskBps = 0
	}
	s.limitMu.Lock()
	s.globalDownBps, s.taskDownBps = globalBps, taskBps
	if s.globalLimiter == nil {
		s.globalLimiter = limit.NewDynamicLimiter(globalBps)
	} else {
		limit.SetLimiterBps(s.globalLimiter, globalBps)
	}
	s.limitMu.Unlock()
}

// ApplyGlobalLimitBps hot-updates only the global download limit (v2).
func (s *Scheduler) ApplyGlobalLimitBps(globalBps int64) {
	if globalBps < 0 {
		globalBps = 0
	}
	s.limitMu.Lock()
	s.globalDownBps = globalBps
	if s.globalLimiter == nil {
		s.globalLimiter = limit.NewDynamicLimiter(globalBps)
	} else {
		limit.SetLimiterBps(s.globalLimiter, globalBps)
	}
	s.limitMu.Unlock()
}

// GlobalLimitBps returns the current global download limit (bytes/second).
func (s *Scheduler) GlobalLimitBps() int64 {
	s.limitMu.Lock()
	defer s.limitMu.Unlock()
	return s.globalDownBps
}

// SetTaskLimitBps hot-updates one task's download limit (0 = global only).
// The per-task bucket is updated in place so an active reader observes it.
func (s *Scheduler) SetTaskLimitBps(id string, bps int64) error {
	if bps < 0 {
		bps = 0
	}
	s.mu.Lock()
	t := s.tasks[id]
	if t != nil {
		t.LimitBps = bps
		if t.limitTask == nil {
			t.limitTask = limit.NewDynamicLimiter(bps)
		} else {
			limit.SetLimiterBps(t.limitTask, bps)
		}
	}
	s.mu.Unlock()
	if t == nil {
		return fmt.Errorf("task not found")
	}
	s.persist(t)
	s.store.Flush()
	return nil
}

// TaskLimitBps returns the task-level limit and current effective limit
// (min of positive task/global values; 0 = no limit).
func (s *Scheduler) TaskLimitBps(id string) (limitBps, effectiveBps int64, ok bool) {
	s.limitMu.Lock()
	global := s.globalDownBps
	s.limitMu.Unlock()
	s.mu.Lock()
	t := s.tasks[id]
	if t != nil {
		limitBps = t.LimitBps
	}
	s.mu.Unlock()
	if t == nil {
		return 0, 0, false
	}
	return limitBps, EffectiveLimitBps(limitBps, global), true
}

// EffectiveLimitBps computes min(task,global) over positive sides; 0 = none.
func EffectiveLimitBps(taskBps, globalBps int64) int64 {
	switch {
	case taskBps > 0 && globalBps > 0:
		if taskBps < globalBps {
			return taskBps
		}
		return globalBps
	case taskBps > 0:
		return taskBps
	case globalBps > 0:
		return globalBps
	default:
		return 0
	}
}

// SetMaxConcurrent E-04：热更新最大并发任务数（运行槽上限）。新值高于当前
// 运行数时立即从 FIFO 等待队列补位；降低上限不抢占正在运行的任务（它们继续
// 跑完），后续只在 running < 新上限时补位。<=0 与构造参数同口径按 5 处理。
func (s *Scheduler) SetMaxConcurrent(n int) {
	s.mu.Lock()
	s.maxConc = n
	s.scheduleQueuedLocked()
	s.mu.Unlock()
}

// effMaxConcLocked 返回生效的最大并发任务数（<=0 取 5）；调用方持有 s.mu。
func (s *Scheduler) effMaxConcLocked() int {
	if s.maxConc <= 0 {
		return 5
	}
	return s.maxConc
}

// SetDefaultConnections E-04：设置新任务/未显式指定连接数的任务所使用的
// 默认连接上限。0 → 32（出厂默认）；其余夹取 1..64。
func (s *Scheduler) SetDefaultConnections(n int) {
	v := normalizeTaskConnections(n)
	s.mu.Lock()
	s.defaultConns = v
	s.mu.Unlock()
	// W-13 v2：为无锁快照读（TaskConnectionsCap）同步原子镜像，避免 facade
	// 在持有自身 e.mu 时取默认值造成 e.mu→s.mu 锁序边（死锁实证 2026-12-20）。
	s.defaultConnsSnap.Store(int64(v))
}

// normalizeTaskConnections 统一连接上限校验：0 → 默认 32，越界夹取 1..64。
func normalizeTaskConnections(n int) int {
	if n == 0 {
		return defaultTaskConnections
	}
	if n < 1 {
		return 1
	}
	if n > maxTaskConnections {
		return maxTaskConnections
	}
	return n
}

// defaultConnections 返回当前默认连接上限（并发安全）。
func (s *Scheduler) defaultConnections() int {
	s.mu.Lock()
	d := s.defaultConns
	s.mu.Unlock()
	return normalizeTaskConnections(d)
}

// effectiveConnections 解析任务的有效连接数：任务级覆盖优先，0 跟随默认，
// 最终夹取 1..64。
func (s *Scheduler) effectiveConnections(t *Task) int {
	conns := 0
	if t != nil {
		conns = t.Connections
	}
	if conns <= 0 {
		conns = s.defaultConnections()
	}
	return normalizeTaskConnections(conns)
}

// downLimiterFor returns the combined global+task limiter for t. The global
// bucket is the scheduler-wide shared limiter; t.limitTask is hot-updatable.
func (s *Scheduler) downLimiterFor(t *Task) *limit.Down {
	s.limitMu.Lock()
	global := s.globalLimiter
	if global == nil {
		global = limit.NewDynamicLimiter(s.globalDownBps)
		s.globalLimiter = global
	}
	s.limitMu.Unlock()
	var task *rate.Limiter
	if t != nil {
		s.mu.Lock()
		task = t.limitTask
		if task == nil {
			task = limit.NewDynamicLimiter(t.LimitBps)
			t.limitTask = task
		}
		s.mu.Unlock()
	}
	return limit.NewDownWithLimiters(global, task)
}

// downLimiter is the legacy helper used when no task is given.
func (s *Scheduler) downLimiter() *limit.Down {
	return s.downLimiterFor(nil)
}

// New creates a scheduler bound to a data dir.
func New(dataDir string, maxConcurrent int) (*Scheduler, error) {
	return NewWithCfg(dataDir, maxConcurrent, nil, "")
}

// NewWithCfg 带完整配置创建（btCfg 用于做种限制）。
func NewWithCfg(dataDir string, maxConcurrent int, btCfg *config.BTCfg, cacheDir string) (*Scheduler, error) {
	storeDir := dataDir
	if cacheDir != "" {
		storeDir = cacheDir
	}
	store, err := persist.Open(filepath.Join(storeDir, "db"))
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defaultCfg := config.BTCfg{SeedRatio: 1.0, SeedTimeMin: 60, SeedEnabled: true, SeedRateLimit: 0}
	if btCfg == nil {
		btCfg = &defaultCfg
	}
	s := &Scheduler{
		tasks:        map[string]*Task{},
		store:        store,
		client:       segmenter.NewHTTPClient(true),
		dataDir:      dataDir,
		maxConc:      maxConcurrent,
		defaultConns: defaultTaskConnections,
		btCfg:         *btCfg,
		verifySHA:     true, // P5 ①：设置页校验开关默认开
		ctx:           ctx,
		cancel:        cancel,
		globalLimiter: limit.NewDynamicLimiter(0),
	}
	s.defaultConnsSnap.Store(int64(defaultTaskConnections))
	// GD-006（R-20261205-006）beta-1 修复：NewWithCfg 构造 client 时 SetNetConfig
	// 尚未注入会固化 verify_tls=true/go 指纹——若进程级网络配置已就位则重建。
	if n := segmenter.NetConfig(); n != nil {
		s.client = segmenter.NewHTTPClientWithNet(*n)
	}
	s.restore()
	// R-20261129-010：统一 5s 节拍落盘。所有 persist(Upsert) 只更新内存，
	// 真正写盘由此节拍合并执行；BT 每秒 persist 被合并，崩溃窗口 ≤5s。
	go s.store.Run(ctx, persist.FlushInterval)
	return s, nil
}

// PersistHealth RV-20261213（复审 F1 闭环）：暴露 persist 层的启动期降级状态
// 与最近一次读/写盘错误，供 main 启动日志打一行机读标记
// `persist-degraded=<bool> lastErr=<...>`。
//
// 为什么需要：load 全链不可解析（LoadDegraded）与写盘失败（LastError）此前
// 只在 persist 内部记日志，主日志无痕——用户报"任务全丢/进度不保存"时没有
// 任何入口能自证。两者都是持久层事实，故由调度器转出、由 main 打印。
func (s *Scheduler) PersistHealth() (degraded bool, lastErr error) {
	return s.store.LoadDegraded(), s.store.LastError()
}

// restore reloads persisted tasks after restart（含已完成历史记录）。
func (s *Scheduler) restore() {
	for _, row := range s.store.All() {
		var uris []string
		json.Unmarshal([]byte(row.URIs), &uris)
		state := StatePaused
		switch row.State {
		case string(StateDone):
			state = StateDone
		case string(StateError):
			state = StateError
		case string(StateWaiting):
			// E-04：等待队列仅驻留内存，重启后一律落回 paused（不自动起）。
			state = StatePaused
		}
		t := &Task{
			ID: row.ID, URIs: uris, Dir: row.Dir, Out: row.Out,
			Total: row.Total, Done: row.Done, ETag: row.ETag, LastMod: row.LastMod,
			State: state, created: time.Unix(row.CreatedAt, 0),
			pool: multiuri.NewPool(uris),
			// E-04：跨会话时间戳/连接上限（旧档缺键 → nil / 0 = 跟随默认）。
			startedAt:   int64Value(row.StartedAt),
			completedAt: int64Value(row.CompletedAt),
			Connections: normalizeRestoredConnections(row.Connections),
			// BTERR-20261202：恢复落盘的失败原因，重启后 UI 可见
			ErrMsg: row.ErrorMessage,
			// R-20261205-007：恢复任务类型（Start 按此路由 HLS 引擎）
			Kind: row.Type,
			// H-03：ref 派生的头/代理不落盘，恢复时由上层按 ref 重解析注入。
			// 直接传值（桌面）仍按原样恢复：row.HeadersRef/ProxyRef 为空。
			HeadersRef: row.HeadersRef,
			ProxyRef:   row.ProxyRef,
			Header:     restoreRowHeaders(row),
			Proxy:      restoreRowProxy(row),
			// W-13：期望校验值随任务落盘，重启后续传/重试仍执行同一校验。
			ChecksumAlgo:     row.ChecksumAlgo,
			ChecksumExpected: row.ChecksumExpected,
			ChecksumStatus:   row.ChecksumStatus,
			ChecksumActual:   row.ChecksumActual,
			ChecksumReason:   row.ChecksumReason,
			LimitBps:         normalizeLimitBps(row.LimitBps),
			MetadataState:    row.MetadataState,
			// BTFRAGSEL-20261211：恢复文件选择集合（旧存档无 selected_files →
			// nil = 全选，与历史版本零差异）。恢复期无并发，直接落字段。
			// REVIEW-P2-20261211：走 SelectedFilesOf 的三态读回——显式空集合
			// （存档里是 `[]`）恢复成非 nil 空切片，不会被当成"全选"。
			SelectedFiles: rowSelectedFiles(row),
		}
		if t.ChecksumAlgo != "" && t.ChecksumExpected != "" && t.ChecksumStatus == "" {
			t.ChecksumStatus = "pending"
		}
		t.limitTask = limit.NewDynamicLimiter(t.LimitBps)
		if row.FinishedAt > 0 {
			t.finished = time.Unix(row.FinishedAt, 0)
		} else if state == StateDone || state == StateError || state == StatePaused {
			// ELAPSED-LEGACY-20261128：旧版本落盘的历史终态任务无 finished_at，
			// 用 UpdatedAt（运行期每 5s 刷新，终态≈完成时刻）当冻结点，避免时长继续增长。
			if row.UpdatedAt > 0 {
				t.finished = time.Unix(row.UpdatedAt, 0)
			} else {
				t.finishAt()
			}
		}
		s.tasks[t.ID] = t
		s.order = append(s.order, t.ID)
	}
}

// int64Value 解引用可空持久化时间戳（nil → 0）。
func int64Value(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

// normalizeRestoredConnections 恢复行里的连接上限：非法/缺省值归 0（跟随
// 默认），合法值夹取 1..64。
func normalizeRestoredConnections(n int) int {
	if n <= 0 {
		return 0
	}
	if n > maxTaskConnections {
		return maxTaskConnections
	}
	return n
}

func newGID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// TaskOpts 任务级下载选项（R-20261207-009）：aria2 标准 options 注入链。
// Header = 任务级自定义 HTTP 请求头（含 user-agent/referer 独立键归并结果），
// 由调度器下发到探测（ProbeHeaders）/分片（segmenter.WithHeaders）/
// HLS 引擎（hls.Options.Header）三个注入点；nil/空 = 零行为。
type TaskOpts struct {
	Header map[string]string
	// HeadersRef/ProxyRef 非空表示 Header/Proxy 由 ref 解析而来（H-03）：
	// 这两个字段只用于标记“敏感值不落盘 + 恢复时按 ref 重解析”，本身随
	// TaskRow 落盘（ref 非密钥）。桌面直接传 header/proxy 时保持为空。
	HeadersRef string
	ProxyRef   string

	// MetaLinkContentType H-04：调用方（rpc 层的 m3u8 识别探测）已获得的
	// Content-Type 原文；空串 = 未知（默认路径，不做任何额外探测）。
	// 仅用于识别「没有 .meta4/.metalink 后缀、但以 metalink MIME 返回」的清单；
	// 非 metalink 内容类型不影响任何既有分支（含 HLS 判定）。
	MetaLinkContentType string

	// Connections E-04：任务级连接上限（1..64；0 = 跟随 scheduler 默认值
	// SetDefaultConnections / 出厂默认 32）。仅作用于 HTTP 分片链路；
	// BT/HLS 引擎无连接数参数（接受但语义为不影响）。
	Connections int

	// ChecksumAlgo / ChecksumExpected W-13：期望的成品校验值（md5/sha1/
	// sha256/sha512 + 小写 hex）。空 = 不做期望校验（与历史行为一致）；
	// 非空时调度层在任务进入 done 前对成品文件实算并比对，不一致置 error。
	ChecksumAlgo     string
	ChecksumExpected string

	// v2 additions: exact bytes/second task download limit (0 = global only),
	// optional BT file selection applied before any auto-start, and a switch
	// that keeps the facade in control of Start for magnet tasks.
	LimitBps     int64
	SelectedFiles []int
	NoAutoStart  bool
}

// AddURI queues a new download.
// 兼容签名（R-20261207-009 口径：保留旧签名，全调用方零适配）；
// 需要任务级 header 时使用 AddURIOpts。
func (s *Scheduler) AddURI(uris []string, dir, out string) (*Task, error) {
	return s.AddURIOpts(uris, dir, out, TaskOpts{})
}

// AddURIOpts 带 TaskOpts 的 AddURI 变体（R-20261207-009）。
// BT/磁力分支照常记录 Header 字段但不消费（header 对 BT 无意义）。
//
// H-04b：签名保持「单任务」不变（返回**首个**任务，aria2.addUri 只回一个 gid
// 的语义由此兜住）；多 `<file>` 文档的其余任务已由 AddURIMulti 建好并挂同一个
// MetaLinkGroup——需要一次拿到全量时直接调 AddURIMulti。
func (s *Scheduler) AddURIOpts(uris []string, dir, out string, opts TaskOpts) (*Task, error) {
	tasks, err := s.AddURIMulti(uris, dir, out, opts)
	if err != nil {
		return nil, err
	}
	if len(tasks) == 0 {
		return nil, fmt.Errorf("no uri")
	}
	return tasks[0], nil
}

// addURIPlain 是既有「单任务建任务」主链路（H-04b：从 AddURIOpts 原样抽出，
// 供普通输入与 metalink 展开共用）。除 metalink 期望校验值改由参数注入
// （mlHashes）外，判定/建池/索引查询/BT 分支/落盘逐行未变。
func (s *Scheduler) addURIPlain(uris []string, dir, out string, opts TaskOpts, mlHashes map[string]string) (*Task, error) {
	// R-20261205-007：.m3u8 直链（后缀判定，忽略 query）自动建 HLS 任务。
	// Content-Type 探测识别在 rpc.addUri 层完成，AddURI 保持零网络请求。
	// CLI --add 直连 AddURI 的链路由此自动获得 m3u8 后缀识别。
	if hls.IsM3U8URI(uris[0]) {
		return s.AddHLSOpts(uris, dir, out, opts)
	}
	if dir == "" {
		dir = s.DirOverride
		if dir == "" {
			dir = filepath.Join(s.dataDir, "downloads")
		}
	}
	os.MkdirAll(dir, 0o755)
	if out == "" {
		out = guessName(uris[0])
	}
	t := &Task{
		ID: newGID(), URIs: uris, State: StateProbing, Dir: dir, Out: out,
		created: time.Now(), pool: multiuri.NewPool(uris),
		MetaLinkHashes:   mlHashes,                                       // H-04：清单期望校验值（仅记录，不强制校验）
		Header:           opts.Header,                                    // R-20261207-009：任务级自定义头（BT 分支不消费）
		HeadersRef:       opts.HeadersRef,                                // H-03：ref 派生头不落盘
		ProxyRef:         opts.ProxyRef,                                  // H-03：ref 派生代理不落盘
		Connections:      normalizeRestoredConnections(opts.Connections), // E-04：0 = 跟随默认
		ChecksumAlgo:     opts.ChecksumAlgo,                              // W-13
		ChecksumExpected: opts.ChecksumExpected,                          // W-13
		LimitBps:         normalizeLimitBps(opts.LimitBps),
		limitTask:        limit.NewDynamicLimiter(normalizeLimitBps(opts.LimitBps)),
	}
	if opts.ChecksumAlgo != "" && opts.ChecksumExpected != "" {
		t.ChecksumStatus = "pending"
	}
	if opts.SelectedFiles != nil {
		t.SetSelectedFiles(opts.SelectedFiles)
	}
	s.mu.Lock()
	s.tasks[t.ID] = t
	s.order = append(s.order, t.ID)
	s.mu.Unlock()

	// P8 IDXHUB（R-20261129-014）：并行后台查询镜像索引，结果以 suggested
	// 信任级并入源池；3s 超时/失败静默降级（不阻塞、不报错、零行为差异当禁用）。
	if ih := s.indexHubSnapshot(); ih != nil && ih.Enabled() {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			lctx, lcancel := context.WithTimeout(s.ctx, indexhub.Timeout+time.Second)
			defer lcancel()
			if mirrors := ih.Lookup(lctx, uris[0]); len(mirrors) > 0 {
				t.pool.AddSuggested(mirrors)
			}
		}()
	}

	// BT/磁力分支：magnet: 前缀走 BT 子系统。E-04：新建即自动起同样经过
	// maxConcurrent 闸门（Start 在 s.mu 下抢槽/入队，并由同一 launchRunLocked
	// 占住运行槽——并发 Start 拿到 ErrAlreadyStarting，不会双起 runBTTask）。
	if s.BT != nil && strings.HasPrefix(uris[0], "magnet:") && !opts.NoAutoStart {
		_ = s.Start(t.ID)
	}
	s.persist(t)
	return t, nil
}

// AddHLS 创建 HLS/M3U8 类型任务（R-20261205-007）：与 AddURI 同一任务体系，
// Kind=hls 标记，Start 走 runHLSTask；输出名经 hls.OutputName 推导（.m3u8
// 清单直链 → .ts 媒体文件），镜像索引查找对清单无意义故跳过。
// 兼容签名（R-20261207-009 口径：保留旧签名，全调用方零适配）。
func (s *Scheduler) AddHLS(uris []string, dir, out string) (*Task, error) {
	return s.AddHLSOpts(uris, dir, out, TaskOpts{})
}

// AddHLSOpts 带 TaskOpts 的 AddHLS 变体（R-20261207-009）：Header 下发到
// HLS 引擎全部请求（playlist/key/init/分片）。
func (s *Scheduler) AddHLSOpts(uris []string, dir, out string, opts TaskOpts) (*Task, error) {
	if len(uris) == 0 {
		return nil, fmt.Errorf("no uri")
	}
	if dir == "" {
		dir = s.DirOverride
		if dir == "" {
			dir = filepath.Join(s.dataDir, "downloads")
		}
	}
	os.MkdirAll(dir, 0o755)
	if out == "" {
		out = hls.OutputName(uris[0], "")
	}
	t := &Task{
		ID: newGID(), URIs: uris, State: StateProbing, Dir: dir, Out: out,
		created: time.Now(), pool: multiuri.NewPool(uris), Kind: KindHLS,
		Header:           opts.Header,                                    // R-20261207-009
		HeadersRef:       opts.HeadersRef,                                // H-03
		ProxyRef:         opts.ProxyRef,                                  // H-03
		Connections:      normalizeRestoredConnections(opts.Connections), // E-04：0 = 跟随默认
		ChecksumAlgo:     opts.ChecksumAlgo,                              // W-13
		ChecksumExpected: opts.ChecksumExpected,                          // W-13
		LimitBps:         normalizeLimitBps(opts.LimitBps),
		limitTask:        limit.NewDynamicLimiter(normalizeLimitBps(opts.LimitBps)),
	}
	if opts.ChecksumAlgo != "" && opts.ChecksumExpected != "" {
		t.ChecksumStatus = "pending"
	}
	if opts.SelectedFiles != nil {
		t.SetSelectedFiles(opts.SelectedFiles)
	}
	s.mu.Lock()
	s.tasks[t.ID] = t
	s.order = append(s.order, t.ID)
	s.mu.Unlock()
	s.persist(t)
	return t, nil
}

func normalizeLimitBps(v int64) int64 {
	if v < 0 {
		return 0
	}
	return v
}

// runBTTask 执行 BT/磁力下载生命周期。
func (s *Scheduler) runBTTask(ctx context.Context, t *Task, magnet string) {
	// RV-20261213 F4：ctx 与运行槽由调用方（beginRun）统一发放——本函数不再
	// 自建 ctx、不再自写 t.cancel，避免"两处都是槽主"的双槽语义（旧实现让
	// Pause 与并发 Start 各自看到不同的 cancel 值）。
	t.State = StateRunning
	t.markStarted() // E-04：首次进入 running 记录 startedAt
	t.MetadataState = "fetching"
	// BTPHASE-20261202：元数据发现阶段给 UI 细分提示，替代"正在下载 0%"假象
	t.StatusText = btPhaseText(-1, -1)
	s.persist(t)

	btT, err := s.BT.AddMagnetIn(t.Dir, magnet, func(seeds, peers int) {
		t.StatusText = btPhaseText(seeds, peers)
	})
	t.StatusText = "" // 成败均清空发现阶段提示
	if err != nil {
		t.State, t.ErrMsg = StateError, err.Error()
		t.MetadataState = "failed"
		t.finishAt()
		t.markCompleted() // E-04：终态记录 completedAt
		s.persist(t)
		s.store.Flush()                                  // R-20261129-010：错误终态立即落盘
		s.notifyTerminal(t, webhook.StateFail, t.ErrMsg) // R-20261207-004
		return
	}
	t.bt = btT
	t.MetadataState = "ready"
	t.Out = btT.Name
	// BTFRAGSEL-20261211：元数据就绪（AddMagnetIn 返回 ⟺ GotInfo 已触发、文件表
	// 已构建）→ 立刻应用用户勾选，再进入下载循环。这是唯一的应用点：新任务
	// （AddURIOpts 起的 goroutine）与恢复（Start 的 BT 分支）都汇聚到本函数，
	// 因此两条路径口径必然一致，不会出现"恢复后按全选下"的偏差。
	//   nil  = 全选（AddMagnetIn 内部已 DownloadAll，无需再动优先级）；
	//   非 nil = 先把片级优先级清零、再按集合重排（见 bt.select.go 注释）。
	if sel := t.SelectedFilesSnapshot(); sel != nil {
		if err := btT.SelectFiles(sel); err != nil {
			// 非致命：仅在"旧存档索引 vs 种子文件表变化"这类极端情形才会失败，
			// 记录诊断后按引擎当前状态（全选）继续，不让选择失败毁掉整个下载。
			editLogf("BT 文件选择应用失败（gid=%s, sel=%v）：%v", t.ID, sel, err)
		}
	}
	var prevRead int64
	tick := time.NewTicker(1 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			// SPEEDFIX-20261128：Stats 第三个返回值是累计读取字节（BytesReadData），
			// 旧代码直接把它当每秒速度导致速率虚高（累计量/秒口径错误）。
			// 改为每秒差分，与 HTTP 分支 t.Speed = cur - prev 同口径。
			total, done, read := btT.Stats()
			// REVIEW-P2-20261211：全种子长度单独留存——做种分享率的分母必须
			// 恒用它（见 seedRatioBase），选中的部分只决定进度/大小显示口径。
			fullTotal := total
			// BTFRAGSEL-20261211：部分选择时改用"选中文件口径"。Stats() 的
			// total 是全种子 Length()，未选中的文件永远不会下完 → done 永远
			// 追不上 total，任务会一直停在下载中、做种与终态回调永不触发。
			// 全选（SelectedFiles == nil）时不改变口径，与引入前逐字段相同。
			if sel := t.SelectedFilesSnapshot(); sel != nil {
				total, done = btT.SelectedTotals()
			}
			t.Total, t.Done = total, done
			t.Speed = read - prevRead
			prevRead = read
			if done >= total && total > 0 {
				// v2 checksum: single-file BT verifies the finished file;
				// multi-file targets are explicitly skipped with a reason.
				if t.ChecksumAlgo != "" && t.ChecksumExpected != "" {
					files := btT.Files()
					if len(files) > 1 {
						if serr := MarkTaskChecksumSkipped(t, false, len(files),
							"multi-file BT target has no single output artifact"); serr != nil {
							t.State, t.Speed, t.ErrMsg = StateError, 0, serr.Error()
							t.finishAt()
							t.markCompleted()
							s.persist(t)
							s.store.Flush()
							s.notifyTerminal(t, webhook.StateFail, t.ErrMsg)
							return
						}
					} else if len(files) == 1 {
						if path, ok := btSafeJoin(t.Dir, files[0].Path); ok {
							if cerr := VerifyTaskChecksum(t, path); cerr != nil {
								t.State, t.Speed, t.ErrMsg = StateError, 0, cerr.Error()
								t.finishAt()
								t.markCompleted()
								s.persist(t)
								s.store.Flush()
								s.notifyTerminal(t, webhook.StateFail, t.ErrMsg)
								return
							}
						}
					}
				}
				t.State, t.Done, t.Speed = StateDone, t.Total, 0
				t.finishAt()
				t.markCompleted() // E-04：终态记录 completedAt
				s.persist(t)
				s.store.Flush()                               // R-20261129-010：终态立即落盘
				s.notifyTerminal(t, webhook.StateSuccess, "") // R-20261207-004：BT 下载完成
				// SEEDCTL-20261205：做种开关 + 做种期上行总带宽。
				// 关：完成立即 Drop，断开全部节点，不再产生任何对外上传；
				// 开：进入做种限速域（BT 上行总带宽切到 seed_rate_limit，0=不限），
				// 直到真实分享率（本会话上行字节/总量）达到 seed_ratio，
				// 或做种满 seed_time_min（比例 0 / 时间 0 均为"完成即停"语义）。
				// 修复：旧实现用下载进度（BytesCompleted）算分享率，恒为 1.0，
				// 导致"做种 60 分钟"退化为完成约 30 秒即停；现改用上行字节。
				if cfg := s.snapshotBTCfg(); !cfg.SeedEnabled {
					s.BT.Drop(btT)
					s.notifyTerminal(t, webhook.StateSeedStop, "") // R-20261207-004：完成即停，节点立即断开
				} else {
					go func() {
						endSeed := s.BT.BeginSeed() // 做种限速域（引用计数，退出恢复 up_limit）
						defer endSeed()
						start := time.Now()
						for {
							if shouldStopSeeding(fullTotal, total, btT.Uploaded(), cfg.SeedRatio, time.Since(start), cfg.SeedTimeMin) {
								break
							}
							time.Sleep(30 * time.Second)
							if ctx.Err() != nil {
								return
							}
						}
						s.BT.Drop(btT)
						s.notifyTerminal(t, webhook.StateSeedStop, "") // R-20261207-004：做种会话自然结束
					}()
				}
				return
			}
			s.persist(t)
		}
	}
}

// seedRatioBase 做种分享率的分母（REVIEW-P2-20261211）。
//
// 恒用全种子长度（bt.Torrent.Length()，即 Stats() 的第一个返回值），绝不用
// "选中文件口径"：后者只服务进度/大小显示（t.Total/t.Done）。旧实现把循环里
// 已被改写过的 total 传进 seedStop，部分选择的任务（如 10GB 种子只勾 100MB）
// 会在上行 100MB 时算出分享率 1.0 → 分享率虚高、提前停种。
// 全种子长度未知（0）时退回选中总量：与"总量未知只按时间兜底"的既有分支等价。
func seedRatioBase(fullTotal, selectedTotal int64) int64 {
	if fullTotal > 0 {
		return fullTotal
	}
	return selectedTotal
}

// shouldStopSeeding 做种停止判定的唯一入口：runBTTask 与单测同口径，
// 分母由 seedRatioBase 统一决定（REVIEW-P2-20261211）。
func shouldStopSeeding(fullTotal, selectedTotal, uploaded int64, seedRatio float64,
	seedElapsed time.Duration, seedTimeMin int) bool {
	return seedStop(seedRatioBase(fullTotal, selectedTotal), uploaded, seedRatio, seedElapsed, seedTimeMin)
}

// seedStop 判定做种会话是否应停止（SEEDCTL-20261205 纯函数，便于单测）。
// 规则：做种满 seedTimeMin 分钟（<=0 = 完成即停）→ 停；
// seedRatio<=0 → 完成即停；总量已知时真实分享率（本会话上行字节/总量）
// 达到 seedRatio → 停；总量未知时只按时间兜底。
// 注意：total 必须传"全种子长度"（经 seedRatioBase 取值），不要传选中口径。
func seedStop(total, uploaded int64, seedRatio float64, seedElapsed time.Duration, seedTimeMin int) bool {
	if seedTimeMin <= 0 || seedElapsed >= time.Duration(seedTimeMin)*time.Minute {
		return true
	}
	if seedRatio <= 0 {
		return true
	}
	if total <= 0 {
		return false
	}
	return float64(uploaded)/float64(total) >= seedRatio
}

// btPhaseText BTPHASE-20261202：BT 元数据发现阶段的 UI 提示文案。
// seeds/peers < 0 表示尚无统计（任务刚添加）；两者均 ≤0 表示还没连上任何节点。
func btPhaseText(seeds, peers int) string {
	if seeds < 0 || (peers <= 0 && seeds <= 0) {
		return "正在发现节点（DHT/Tracker，最长等待 3 分钟）"
	}
	return fmt.Sprintf("正在发现节点：已连接 %d 节点 / %d 做种", peers, seeds)
}

func guessName(uri string) string {
	// strip query, take last path element
	u := uri
	for i := len(u) - 1; i >= 0; i-- {
		if u[i] == '?' {
			u = u[:i]
			break
		}
	}
	for i := len(u) - 1; i >= 0; i-- {
		if u[i] == '/' {
			return u[i+1:]
		}
	}
	return "download.bin"
}

func (s *Scheduler) persist(t *Task) {
	uris, _ := json.Marshal(t.URIs)
	row := &persist.TaskRow{
		ID: t.ID, URIs: string(uris), State: string(t.State),
		Dir: t.Dir, Out: t.Out, Total: t.Total, Done: t.Done,
		ETag: t.ETag, LastMod: t.LastMod, CreatedAt: t.created.Unix(),
		FinishedAt:   finishedUnix(t.finished),
		Segments:     t.Segments,
		Fingerprint:  t.Fingerprint, // P5 ③：本地指纹随任务落盘
		ErrorMessage: t.ErrMsg,      // BTERR-20261202：失败原因落盘
		Type:         t.Kind,        // R-20261205-007：任务类型（hls / ""）
		HeadersRef:   t.HeadersRef,  // H-03：ref 可落盘（非密钥），解析值不落盘
		ProxyRef:     t.ProxyRef,
		// E-04：跨会话时间戳（nil = 未发生，显式落 null 键）与任务级连接上限。
		StartedAt:   unixPtr(t.startedAt),
		CompletedAt: unixPtr(t.completedAt),
		Connections: normalizeRestoredConnections(t.Connections),
		// W-13：期望校验值（非密钥）随任务落盘，旧档缺键 = 不校验。
		ChecksumAlgo:     t.ChecksumAlgo,
		ChecksumExpected: t.ChecksumExpected,
		ChecksumStatus:   t.ChecksumStatus,
		ChecksumActual:   t.ChecksumActual,
		ChecksumReason:   t.ChecksumReason,
		LimitBps:         t.LimitBps,
		MetadataState:    t.MetadataState,
	}
	// H-03：ref 派生的 Header/Proxy 是解析后的敏感明文，不会进入 tasks.json；
	// 头/代理直接传值（桌面，ref 为空）时落盘口径与引入前逐字节一致。
	if t.HeadersRef == "" {
		row.Headers = t.Header
	}
	if t.ProxyRef == "" {
		row.Proxy = t.Proxy
	}
	// BTFRAGSEL-20261211：文件选择集合落盘（nil = 全选，不写键；暂停/重启后
	// 仍按用户勾选继续）。REVIEW-P2-20261211：走 SetSelectedFiles 的指针三态
	// ——非 nil 的空集合（用户取消全部）也必须落键，否则重启后退化成"全选"。
	row.SetSelectedFiles(t.SelectedFilesSnapshot())
	s.store.Upsert(row)
}

// restoreRowHeaders / restoreRowProxy 实现 H-03 的恢复口径：ref 派生的
// 敏感值不落盘，因此 ref 非空时恢复为空、等待上层通过 hostOps 重解析；
// 直接传值（ref 为空）的任务按旧档原样恢复。
func restoreRowHeaders(row *persist.TaskRow) map[string]string {
	if row.HeadersRef != "" {
		return nil
	}
	return row.Headers
}

func restoreRowProxy(row *persist.TaskRow) string {
	if row.ProxyRef != "" {
		return ""
	}
	return row.Proxy
}

// ApplyRuntimeSecrets 把上层按 ref 重新解析出的 header/proxy 注入任务
// （H-03）。值只驻留内存：persist() 因 HeadersRef/ProxyRef 非空而跳过这两个
// 字段，不会把明文写回 tasks.json。用于恢复路径（新进程）与 resume 重试，
// 调用时任务处于暂停/未运行态，无运行 goroutine 并发读。
func (s *Scheduler) ApplyRuntimeSecrets(id string, header map[string]string, setHeader bool, proxy string, setProxy bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.tasks[id]
	if t == nil {
		return fmt.Errorf("task not found")
	}
	if setHeader {
		t.Header = header
	}
	if setProxy {
		t.Proxy = proxy
	}
	return nil
}

// ScrubPersistedSecrets 清除任务行里遗留的敏感明文（H-03 迁移）：ref 派生
// 的任务只清内存头/代理（持久化行本就无明文）；无 ref 的旧版任务清除后
// 重新落盘，使旧 tasks.json 中的明文被覆盖。桌面直接传值的任务由调用方
// （enginefacade）只对移动端数据目录调用，scheduler 自身不主动触发。
func (s *Scheduler) ScrubPersistedSecrets(id string) error {
	s.mu.Lock()
	t := s.tasks[id]
	if t == nil {
		s.mu.Unlock()
		return fmt.Errorf("task not found")
	}
	var cleared bool
	if t.HeadersRef == "" && t.Header != nil {
		t.Header = nil
		cleared = true
	}
	if t.ProxyRef == "" && t.Proxy != "" {
		t.Proxy = ""
		cleared = true
	}
	s.mu.Unlock()
	if cleared {
		s.persist(t)
		s.store.Flush()
	}
	return nil
}

// PurgePersistedBackups drops the tasks.json backup rotation chain (H-03
// legacy migration): backups taken before scrubbing may still carry the old
// plaintext header/proxy values.
func (s *Scheduler) PurgePersistedBackups() {
	s.store.PurgeBackups()
}

// SanitizePersistedBackups strips header/proxy plaintext from the backup
// rotation chain while keeping the remaining task rows (H-03).
func (s *Scheduler) SanitizePersistedBackups() {
	s.store.ScrubBackupSecretFields()
}

// rowSelectedFiles 把落盘行里的文件选择集合还原成 Task 的三态
// （REVIEW-P2-20261211）：字段缺失/为 null → nil（全选）；显式 `[]` → 非 nil
// 空切片（取消全部）。返回独立副本，不与 store 的内存行共享底层数组。
func rowSelectedFiles(row *persist.TaskRow) []int {
	sel, ok := row.SelectedFilesOf()
	if !ok {
		return nil
	}
	return sel // 显式空集时 SelectedFilesOf 返回非 nil 空切片（语义 = 取消全部）
}

func finishedUnix(fin time.Time) int64 {
	if fin.IsZero() {
		return 0
	}
	return fin.Unix()
}

// ErrAlreadyStarting RV-20261213（复审 F2）：任务的运行槽已被占用（并发 Start
// 的第二发）。旧实现静默 return nil——调用方无法区分"已在跑"与"已启动"，
// 并发双发也因此不可观测。现在返回可读错误，调用点按需容忍（见 rpc/mcp/edit）。
var ErrAlreadyStarting = errors.New("任务已在启动/运行中（运行槽被占用）")

// Start launches a paused/probing task in background. E-04：运行槽已达
// maxConcurrent 上限时任务进入 StateWaiting 并排入 FIFO 等待队列（不启动
// goroutine）；endRun / Pause / Remove / SetMaxConcurrent 释放或新增槽位时
// 由 scheduleQueuedLocked 按 FIFO 补位。
func (s *Scheduler) Start(id string) error {
	s.mu.Lock()
	t := s.tasks[id]
	if t == nil {
		s.mu.Unlock()
		return fmt.Errorf("task %s not found", id)
	}
	// RV-20261213：已完成任务不自动重下——与引入前行为一致（旧实现靠"槽未释放"
	// 顺带实现这个 no-op，现在槽由 endRun 释放，故显式判定）。要重下请
	// Remove+Add，或先 Pause（Pause 置回 paused 后 Start 即重跑）。
	if t.State == StateDone {
		s.mu.Unlock()
		return nil
	}
	// RV-20261213 F2/F4：running/probing 任务的运行槽已被占用，第二发返回
	// ErrAlreadyStarting；已在 FIFO 队列中的等待任务二次 Start 幂等。
	if t.cancel != nil {
		s.mu.Unlock()
		return ErrAlreadyStarting
	}
	if t.queued {
		s.mu.Unlock()
		return nil
	}
	if s.running >= s.effMaxConcLocked() {
		t.State = StateWaiting
		t.queued = true
		s.queue = append(s.queue, id)
		s.mu.Unlock()
		s.persist(t)
		return nil
	}
	ok := s.launchRunLocked(t)
	s.mu.Unlock()
	if !ok {
		return ErrAlreadyStarting
	}
	return nil
}

// endRun RV-20261213（复审 F2/F4）：运行 goroutine 退出时释放运行槽。
//
// 为什么需要：全仓原先只有 Pause 清 t.cancel，自然结束（done/error）的任务
// 退出后仍留着非 nil 的 cancel——于是 "already running" 门对已终结任务永远
// 成立（edit.go 曾为此专门用 Pause→Start 绕道，注释记作"假成功"），而
// "cancel 非 nil ⟺ 真在跑" 这条不变量不成立，Pause 的状态/槽一致性也就无从
// 断言。这里在退出时按 runDone 身份校验后清槽：若期间已有新运行接管
// （t.runDone 已被 beginRun 换成新 channel），旧运行的收尾不得清掉新槽位。
// runDone 保留（不清 nil）——它已是关闭态，UpdateTask 的 waitRunDone 与
// Start 的 awaitPrevRun 读到关闭信号都立即放行，语义不变。
func (s *Scheduler) endRun(t *Task, runDone chan struct{}) {
	s.mu.Lock()
	if t.runDone == runDone {
		t.cancel = nil
	}
	// E-04：每次 launchRunLocked 占一个运行槽，其 goroutine 退出时恰好归还
	// 一次（即使 t 已被 Remove 或已有新运行接管，running 计数仍按占用归还）。
	if s.running > 0 {
		s.running--
	}
	s.scheduleQueuedLocked()
	s.mu.Unlock()
}

// beginRunLocked 抢占任务的"运行槽"（cancel + runDone + 全局 running 计数）
// 并返回本次运行的 ctx、退出信号与上一次运行的退出信号 prev。调用方持有
// s.mu；并发 Start 只有第一发能拿到槽，第二发返回 ok=false。
func (s *Scheduler) beginRunLocked(t *Task) (ctx context.Context, runDone, prev chan struct{}, ok bool) {
	if t.cancel != nil {
		return nil, nil, nil, false
	}
	prev = t.runDone // nil = 从无运行实例（重启恢复/从未 Start）
	ctx, cancel := context.WithCancel(s.ctx)
	t.cancel = cancel
	t.State = StateProbing
	t.resume()
	runDone = make(chan struct{})
	t.runDone = runDone
	s.running++
	return ctx, runDone, prev, true
}

// launchRunLocked 为任务占用运行槽并启动对应生命周期的 goroutine
// （BT 磁力 / HLS / HTTP）。调用方持有 s.mu；返回 false 表示任务已在运行。
func (s *Scheduler) launchRunLocked(t *Task) bool {
	ctx, runDone, prev, ok := s.beginRunLocked(t)
	if !ok {
		return false
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer s.endRun(t, runDone) // RV-20261213：退出即释放槽并补位
		defer close(runDone)       // R-20261205-017：运行退出信号
		if !awaitPrevRun(ctx, prev) {
			return // 关停/再次暂停：本次运行不再启动（状态已由 Pause 落定）
		}
		switch {
		// RESUME-BT-20261128：BT/磁力任务恢复必须走 BT 分支。
		case s.BT != nil && len(t.URIs) > 0 && strings.HasPrefix(t.URIs[0], "magnet:"):
			s.runBTTask(ctx, t, t.URIs[0])
		// R-20261205-007：HLS 任务恢复走 HLS 引擎（分片完成集由临时分片文件重建）。
		case t.Kind == KindHLS:
			s.runHLSTask(ctx, t)
		default:
			s.runTask(ctx, t)
		}
	}()
	return true
}

// scheduleQueuedLocked 按 FIFO 补位：只要 running < 生效上限，就从队首取
// 仍在 StateWaiting 且未删除的任务启动（跳过 Pause/Remove 留下的陈旧条目）。
// 调用方持有 s.mu。关停中（s.ctx 已取消）不补位，队列状态留给 Shutdown 落盘。
func (s *Scheduler) scheduleQueuedLocked() {
	if s.ctx.Err() != nil {
		return
	}
	for s.running < s.effMaxConcLocked() && len(s.queue) > 0 {
		id := s.queue[0]
		s.queue = s.queue[1:]
		t := s.tasks[id]
		if t == nil || !t.queued || t.State != StateWaiting {
			if t != nil && t.queued {
				t.queued = false
			}
			continue
		}
		t.queued = false
		if !s.launchRunLocked(t) {
			// 理论不可达（waiting 任务无运行槽）；保守放回队首等待下次机会。
			t.queued = true
			t.State = StateWaiting
			s.queue = append([]string{id}, s.queue...)
			return
		}
	}
}

// dequeueLocked 从 FIFO 队列移除指定任务 ID（Pause/Remove 用）。调用方持有 s.mu。
func (s *Scheduler) dequeueLocked(id string) {
	if len(s.queue) == 0 {
		return
	}
	out := s.queue[:0]
	for _, qid := range s.queue {
		if qid != id {
			out = append(out, qid)
		}
	}
	s.queue = out
}

// awaitPrevRun 等上一次运行的 goroutine 真正退出后才放行本次运行。
//
// flaky-20261213：Pause 只做 cancel + 清 t.cancel，运行 goroutine 还要收尾
// （在途分片可能正在写 seg_*.done.part，或正把 .part rename 成 .done）。旧
// 实现此时 Start 立刻起第二个引擎，两次运行共用同一 dst 的 .hlsparts 临时
// 目录：Windows 上 Go 的 syscall.Open 只带 FILE_SHARE_READ|FILE_SHARE_WRITE，
// 不带 FILE_SHARE_DELETE，rename 期间对同名 .part 的 open 直接 sharing
// violation → 恢复轮任务被误判 error（"The process cannot access the file
// because it is being used by another process"）。这里用 runDone 做确定性
// 同步（与 UpdateTask 的 waitRunDone 同口径，不靠 sleep/重试）。prev 为 nil
// 或已关闭时立即放行；ctx 取消（关停或再次暂停）时返回 false、不启动引擎。
func awaitPrevRun(ctx context.Context, prev chan struct{}) bool {
	if err := ctx.Err(); err != nil {
		return false
	}
	if prev != nil {
		select {
		case <-prev:
		case <-ctx.Done():
			return false
		}
	}
	return ctx.Err() == nil
}

// Pause stops a running task keeping its bitmap.
func (s *Scheduler) Pause(id string) error {
	// flaky-20261213：运行槽的释放与 beginRun 的抢占同锁（s.mu），避免
	// "Pause 刚清 t.cancel、Start 的同时判定 t.cancel==nil" 的穿透。注意
	// 清槽 ≠ 运行 goroutine 已退出——后者由 Start 侧的 awaitPrevRun 等待
	// runDone 保证（不在这里阻塞 RPC）。
	//
	// RV-20261213（复审 F2）：状态写入也必须进同一临界区。旧实现在解锁之后
	// 才写 t.State=StatePaused，与 beginRun 的写槽是两个不原子的事件：
	// 清槽 → 并发 Start 抢到槽（State=StateProbing）→ 旧 Pause 反手把
	// State 覆盖成 StatePaused，于是出现"StatePaused 但 cancel 非空"的
	// 错位状态（任务已被取消却仍占着运行槽，后续 Start 全被拒）。
	// 现在 cancel 清空、State 落定、finishAt 在同一临界区内完成。
	s.mu.Lock()
	t := s.tasks[id]
	if t == nil {
		s.mu.Unlock()
		return fmt.Errorf("task not found")
	}
	// E-04：等待队列中的任务不占运行槽，直接移出队列并置 paused（无 goroutine
	// 需要等待）；队列变化不影响运行中任务，无需补位。
	if t.queued {
		t.queued = false
		s.dequeueLocked(id)
		t.State = StatePaused
		t.finishAt()
		s.mu.Unlock()
		s.persist(t)
		s.store.Flush() // R-20261129-010：暂停立即落盘
		return nil
	}
	cancel := t.cancel
	t.cancel = nil
	t.State = StatePaused
	t.finishAt()
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.persist(t)
	s.store.Flush() // R-20261129-010：暂停立即落盘
	return nil
}

// Remove cancels and deletes a task (file kept on disk).
func (s *Scheduler) Remove(id string) error {
	s.mu.Lock()
	t := s.tasks[id]
	var cancel context.CancelFunc
	if t != nil {
		// E-04：等待队列中的任务移出队列（不占槽）；运行中的任务清槽并取消，
		// 其 goroutine 退出时由 endRun 归还运行槽并补位下一个等待任务。
		if t.queued {
			t.queued = false
			s.dequeueLocked(id)
		}
		cancel = t.cancel
		t.cancel = nil
	}
	delete(s.tasks, id)
	for i, oid := range s.order {
		if oid == id {
			s.order = append(s.order[:i], s.order[i+1:]...)
			break
		}
	}
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	// BTDEL-20261128：BT/磁力任务删除记录时连同数据一起删（含重启后无会话句柄的历史残留）
	if t != nil && s.BT != nil && len(t.URIs) > 0 && strings.HasPrefix(t.URIs[0], "magnet:") {
		if t.bt != nil {
			s.BT.Delete(t.bt)
			t.bt = nil
		} else {
			s.BT.RemoveData(t.Out)
		}
	}
	// R-20261205-007：HLS 任务删除时清掉分片临时目录（成品文件与 HTTP 同语义保留）。
	// R-20261207-011 加固④：删除路径有界重试（internal/fsutil，5 次×200ms 递增）
	// ——分片写入/校验收尾 goroutine 短暂持句柄时一次性 RemoveAll 会报 sharing
	// violation 残留目录；仅删除路径使用，不影响其他 IO。
	if t != nil && t.Kind == KindHLS && t.Out != "" {
		_ = fsutil.RemoveAllBounded(hls.TempDirFor(filepath.Join(t.Dir, t.Out)))
	}
	s.store.Remove(id)
	s.store.Flush() // R-20261129-010：删除立即落盘
	return nil
}

func (s *Scheduler) runTask(ctx context.Context, t *Task) {
	// BT-PROBE-FIX-20261222（S0 裁定：探查仅 http/hls/ftp，BT magnet-only）：
	// 无 BT 子系统时 magnet 任务一律不得进入 HTTP 探查分支——真机
	// bt-e2e-r2-20261222 实证引擎未注入 BT 管理器时磁力任务掉进本函数，
	// 以 "probe failed on all N uri(s): unsupported protocol scheme \"magnet\""
	// 失败。此处直接置明确错误终态，不触网、不伪造 HTTP 探查错误。
	if s.BT == nil && len(t.URIs) > 0 && strings.HasPrefix(strings.ToLower(t.URIs[0]), "magnet:") {
		t.State, t.ErrMsg = StateError, "BT subsystem unavailable: magnet task requires the BT manager (engine did not inject one)"
		t.finishAt()
		t.markCompleted() // E-04：终态记录 completedAt
		s.persist(t)
		s.store.Flush()                                  // R-20261129-010：错误终态立即落盘
		s.notifyTerminal(t, webhook.StateFail, t.ErrMsg) // R-20261207-004
		return
	}
	// R-20261205-017：本任务的传输客户端（无任务级代理时 = 现役全局 client，
	// 零差异；有代理时按代理缓存构建）。探测/分片/坏块修复全链路共用同一实例。
	client := s.clientFor(t)
	// R-20261129-011 ⑤③ + R-20261129-014 P8: probe every mirror candidate
	// exhaustively; anchors come ONLY from trusted (user-entered) sources —
	// indexhub-suggested mirrors are consistency-probed afterwards but never
	// anchor. First trusted success anchors ETag+Size, mismatches are demoted
	// to backup-only (failover, never parallel-mixed), failures are demoted.
	urls := t.pool.PickTrusted()
	var probe *segmenter.ProbeResult
	var lastProbeErr error // P0-PROBE-20261210（D6）：聚合错误透出最后一次探测失败原因（含 HTTP 状态码）
	anchor := ""
	for _, u := range urls {
		// R-20261207-009：探测请求携带任务级自定义头（防盗链站点探测同样
		// 需要 UA/Referer）；Header 为 nil 时 ProbeHeaders 与 Probe 零差异。
		pr, err := segmenter.ProbeHeaders(ctx, u, client, t.Header)
		if err != nil {
			lastProbeErr = err
			t.pool.Demote(u) // failed source stays a penalised candidate
			continue
		}
		if probe == nil {
			probe, anchor = pr, u // ③ anchor: first probe success wins
			t.pool.SetProbe(u, pr.ETag, pr.TotalSize)
			continue
		}
		mismatch := (pr.ETag != "" && probe.ETag != "" && pr.ETag != probe.ETag) ||
			(pr.TotalSize > 0 && probe.TotalSize > 0 && pr.TotalSize != probe.TotalSize)
		if mismatch {
			t.pool.MarkBackup(u) // ③ downgrade to failover-only
		} else {
			t.pool.SetProbe(u, pr.ETag, pr.TotalSize)
		}
	}
	// P8: suggested (indexhub) mirrors are consistency-probed against the
	// anchor but can never become it — mismatch ⇒ backup-only, match ⇒
	// SetProbe (they join P4 parallel scheduling from the pool anyway).
	for _, u := range t.pool.PickSuggested() {
		pr, err := segmenter.ProbeHeaders(ctx, u, client, t.Header) // R-20261207-009
		if err != nil {
			t.pool.Demote(u)
			continue
		}
		if probe == nil {
			continue // no anchor available; suggested stays probe-less
		}
		mismatch := (pr.ETag != "" && probe.ETag != "" && pr.ETag != probe.ETag) ||
			(pr.TotalSize > 0 && probe.TotalSize > 0 && pr.TotalSize != probe.TotalSize)
		if mismatch {
			t.pool.MarkBackup(u)
		} else {
			t.pool.SetProbe(u, pr.ETag, pr.TotalSize)
		}
	}
	if probe == nil {
		msg := fmt.Sprintf("probe failed on all %d uri(s)", len(urls))
		if lastProbeErr != nil {
			msg += ": " + lastProbeErr.Error()
		}
		t.State, t.ErrMsg = StateError, msg
		t.finishAt()
		t.markCompleted() // E-04：终态记录 completedAt（从未进入 running 则 startedAt 保持 nil）
		s.persist(t)
		s.store.Flush()                                  // R-20261129-010：错误终态立即落盘
		s.notifyTerminal(t, webhook.StateFail, t.ErrMsg) // R-20261207-004
		return
	}
	t.Total = probe.TotalSize
	dst := filepath.Join(t.Dir, t.Out)

	// E-04：有效连接数 = 任务级覆盖优先，0 跟随 scheduler 默认（夹取 1..64）。
	conns := s.effectiveConnections(t)

	segs := t.Segments
	if len(segs) == 0 || !segmenter.ValidateResume(probe, segmenter.Bitmap{Segments: segs}, t.ETag, t.LastMod) {
		if !probe.AcceptRanges || probe.TotalSize < segmenter.MinFileToSplit {
			segs = segmenter.NewSegments(probe.TotalSize, 1)
		} else {
			// P1-STEAL-20261203：新任务改用 ×8 工作窃取切片——
			// 旧 4 大段模型把并发钉死在段数，慢连接攥着大段造成尾部塌缩；
			// 切成"并发×8"量级的小片后快连接抢片、慢连接只拖自己一片。
			// 纯函数规划，续传时位图逐字节一致才能对上。
			// E-04：规划并发取任务有效连接数（1..64），与引擎天花板同源。
			segs = segmenter.NewSegmentsWorkStealing(probe.TotalSize, conns)
		}
	}
	// ④ legacy bitmaps (no version / no SourceURL) resume as
	// single-source-compatible: dispatcher re-binds sources naturally.
	t.ETag, t.LastMod = probe.ETag, probe.LastModified
	t.State = StateRunning
	t.markStarted() // E-04：首次进入 running 记录 startedAt
	t.Segments = segs
	s.persist(t)

	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	done := make(chan struct{})
	go func() {
		prev := int64(0)
		for {
			select {
			case <-tick.C:
				cur := int64(0)
				for i := range t.Segments {
					cur += t.Segments[i].Done
				}
				t.Done = cur
				t.Speed = cur - prev
				prev = cur
			case <-done:
				return
			}
		}
	}()

	s.verifyMu.Lock()
	blocksOn := s.verifyBlocks
	s.verifyMu.Unlock()
	var tracker *integrity.Tracker
	opts := []segmenter.DownloadOption{
		segmenter.WithLimiter(s.downLimiterFor(t)), // v2: shared global + hot per-task bytes/s
		segmenter.WithPool(t.pool),             // R-20261129-011: 多源 dispatcher 注入
		segmenter.WithHeaders(t.Header),        // R-20261207-009: 任务级自定义头（nil = 零行为）
		segmenter.WithConnCeiling(conns),       // E-04：任务级有效连接上限（1..64）
	}
	// CONNS-20261202：连接快照集散点（每任务新实例，RPC 详情面板读取）
	connHub := &segmenter.ConnHub{}
	t.connHub = connHub
	opts = append(opts, segmenter.WithConnHub(connHub))
	if blocksOn {
		// P5 ②：显式开启分块校验的任务在写盘旁路累积 4MB 块 hash
		tracker = integrity.NewTracker(probe.TotalSize)
		opts = append(opts, segmenter.WithBlockTracker(tracker))
	}
	err := segmenter.Download(ctx, anchor, dst, probe, t.Segments, t.ETag, t.LastMod, client,
		func(bm segmenter.Bitmap) {
			t.Segments = bm.Segments
			s.persist(t)
		},
		opts...,
	)
	close(done)

	if ctx.Err() != nil {
		return // paused / shutdown: state kept
	}
	if err != nil {
		t.State, t.ErrMsg = StateError, err.Error()
		t.finishAt()
		t.markCompleted() // E-04：终态记录 completedAt
	} else if cerr := VerifyTaskChecksum(t, dst); cerr != nil {
		// W-13：期望校验不一致 → 失败终态（不进入 done，不触发异步指纹校验）。
		err = cerr
		t.State, t.Speed, t.ErrMsg = StateError, 0, cerr.Error()
		t.finishAt()
		t.markCompleted()
	} else {
		t.State, t.Speed = StateDone, 0
		t.Done = t.Total
		t.finishAt()
		t.markCompleted() // E-04：终态记录 completedAt
	}
	s.persist(t)
	s.store.Flush() // R-20261129-010：终态立即落盘
	// R-20261207-004：HTTP 任务终态外呼（成功/失败）
	if err != nil {
		s.notifyTerminal(t, webhook.StateFail, t.ErrMsg)
	} else {
		s.notifyTerminal(t, webhook.StateSuccess, "")
	}

	// P5 ①④：终态后台异步校验，不阻塞 UI/状态机
	if err == nil {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.verifyTask(t, dst, tracker)
		}()
	}
}

// verifyTask runs after the task reaches StateDone: strong-ETag short-circuit
// ①, mtime-invalidated fingerprint reuse ④, whole-file SHA-256, and when
// block verification is enabled ② the corrupted 4MB blocks are repaired by
// re-pulling only their span.
func (s *Scheduler) verifyTask(t *Task, dst string, tracker *integrity.Tracker) {
	s.verifyMu.Lock()
	shaOn, blocksOn := s.verifySHA, s.verifyBlocks
	s.verifyMu.Unlock()
	// R-20261207-012：HLS Total/Done 已是字节口径（=拼接总长），指纹尺寸
	// 与 HTTP 同源，原 hlsBytes 旁路废止。
	total := t.Total
	if !shaOn || total <= 0 {
		return
	}
	finish := func() { s.persist(t); s.store.Flush() }
	defer finish()

	// fingerprint quick path ④：mtime+size 未变直接复用
	if integrity.FingerprintValid(t.Fingerprint, dst) {
		t.Verified = true
		finish()
		return
	}
	// ① 强 ETag（quoted 32/64-hex）即视为整文件摘要，零读取校验
	if hexSha := integrity.StrongETagHex(t.ETag); hexSha != "" {
		mtime := fileMTime(dst)
		t.Fingerprint = &integrity.Fingerprint{Path: dst, Size: total, SHA256: hexSha, MTime: mtime}
		t.Verified = true
		finish()
		return
	}
	sha, err := integrity.SHA256File(dst)
	if err != nil {
		t.VerifyErr = err.Error()
		finish()
		return
	}
	mtime := fileMTime(dst)
	t.Fingerprint = &integrity.Fingerprint{Path: dst, Size: total, SHA256: sha, MTime: mtime}

	// ② BCID 式分块校验：坏块仅重拉对应 4MB span
	if blocksOn && tracker != nil && tracker.Complete() {
		const maxRounds = 3
		for round := 0; round < maxRounds; round++ {
			bad, err := integrity.VerifyBlocks(dst, t.Total, tracker.Blocks())
			if err != nil {
				t.VerifyErr = err.Error()
				finish()
				return
			}
			if len(bad) == 0 {
				t.Verified = true
				if sha2, err := integrity.SHA256File(dst); err == nil {
					t.Fingerprint.SHA256 = sha2
				}
				finish()
				return
			}
			for _, sp := range bad {
				if !s.repairSpan(t, dst, sp) {
					t.VerifyErr = fmt.Sprintf("block repair failed at [%d,%d)", sp.Start, sp.End)
					finish()
					return
				}
			}
		}
		t.VerifyErr = "block verification did not converge"
		finish()
		return
	}
	t.Verified = true
	finish()
}

// repairSpan re-pulls one corrupted span (a 4MB block inside its original
// segment) from the pool sources, best-first, demoting failures.
func (s *Scheduler) repairSpan(t *Task, dst string, sp integrity.Span) bool {
	var candidates []string
	seen := map[string]bool{}
	add := func(u string) {
		if u != "" && !seen[u] {
			seen[u] = true
			candidates = append(candidates, u)
		}
	}
	for _, u := range t.pool.Pick() {
		add(u)
	}
	add(t.pool.FallbackURL())
	const triesPerSource = 2
	client := s.clientFor(t) // R-20261205-017：坏块修复同样走任务级传输客户端
	for _, u := range candidates {
		for try := 0; try < triesPerSource; try++ {
			if repairRange(s.ctx, u, dst, sp, t.ETag, client, t.Header) { // R-20261207-009
				t.pool.Report(u, sp.End-sp.Start, 0, false)
				return true
			}
			t.pool.Demote(u) // ② 失败源降权，换下一候选
		}
	}
	return false
}

// repairRange fetches exactly [sp.Start, sp.End) and writes it at offset.
// R-20261207-009：坏块修复请求同样携带任务级自定义头（复用 segmenter.ApplyTaskHeaders）；
// Range/If-Range 控制头后置设置，优先不被任务头覆盖。
func repairRange(ctx context.Context, url, dst string, sp integrity.Span, etag string, client *http.Client, taskHeaders map[string]string) bool {
	f, err := os.OpenFile(dst, os.O_WRONLY, 0o644)
	if err != nil {
		return false
	}
	defer f.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	segmenter.ApplyTaskHeaders(req.Header, taskHeaders)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", sp.Start, sp.End-1))
	if etag != "" {
		req.Header.Set("If-Range", etag)
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent && !(resp.StatusCode == http.StatusOK && sp.Start == 0) {
		return false
	}
	bp := integrity.GetBuf()
	defer integrity.PutBuf(bp)
	buf := *bp
	off := sp.Start
	remain := sp.End - sp.Start
	for remain > 0 {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if int64(n) > remain {
				n = int(remain) // 200-fallback overshoot guard
			}
			if _, err := f.WriteAt(buf[:n], off); err != nil {
				return false
			}
			off += int64(n)
			remain -= int64(n)
		}
		if rerr != nil {
			return remain <= 0
		}
		if ctx.Err() != nil {
			return false
		}
	}
	return true
}

func fileMTime(path string) int64 {
	if fi, err := os.Stat(path); err == nil {
		return fi.ModTime().UnixNano()
	}
	return 0
}

// DefaultDir returns the default download directory (exposed to WebUI).
func (s *Scheduler) DefaultDir() string {
	if s.DirOverride != "" {
		return s.DirOverride
	}
	return filepath.Join(s.dataDir, "downloads")
}

// Get returns a copy pointer of one task (read-only use).
func (s *Scheduler) Get(id string) *Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tasks[id]
}

// List returns tasks filtered by state; empty filter = all.
func (s *Scheduler) List(states []TaskState) []*Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Task, 0, len(s.order))
	for _, id := range s.order {
		t := s.tasks[id]
		if len(states) == 0 {
			out = append(out, t)
			continue
		}
		for _, st := range states {
			if t.State == st {
				out = append(out, t)
				break
			}
		}
	}
	return out
}

// GlobalStat summarises active throughput.
func (s *Scheduler) GlobalStat() (active, waiting, stopped int, speed int64) {
	for _, t := range s.List(nil) {
		switch t.State {
		case StateRunning, StateProbing:
			active++
			speed += t.Speed
		case StatePaused, StateWaiting:
			waiting++
		default:
			stopped++
		}
	}
	sort.Strings(nil) // keep sort import used deterministically
	return
}

// Shutdown cancels all workers and flushes state.
func (s *Scheduler) Shutdown() {
	s.cancel()
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
	}
	for _, t := range s.List(nil) {
		s.persist(t)
	}
	s.store.Flush() // R-20261129-010：关停前统一落盘
}
