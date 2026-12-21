// Package persist implements crash-safe task state persistence:
// atomic JSON snapshots on a unified 5s heartbeat plus human-readable
// `.xd` sidecar export/import for cross-machine migration (design §3.2).
//
// R-20261129-010 写放大治理：Upsert/Remove 只更新内存并标记 dirty，
// 真正写盘由统一节拍（默认 5s）合并执行；关键事件（终态/暂停/删除/关停）
// 调 Flush() 立即落盘。BT 任务每秒 persist 调用被节拍合并，崩溃窗口
// 最多丢 5s 进度（BT 进度靠磁盘 BytesCompleted 自恢复，可接受）。
package persist

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/xdownload/xdownload/internal/core/integrity"
	"github.com/xdownload/xdownload/internal/core/segmenter"
)

const (
	sidecarMagic = "XDSIDECAR1"

	// FlushInterval 统一落盘节拍（R-20261129-010）。
	FlushInterval = 5 * time.Second
)

// writeSnapshot 是快照落盘的唯一写入口（生产恒为 atomicWriteFile）。
//
// RV-20261213 F1（复审 B-2 阻断项）：提成包内变量只为让单测能注入"写失败"
// ——磁盘满/只读目录在 Windows CI 上不可靠地复现，而这条链的语义（写失败必须
// 保住 dirty 以便下一拍重试）恰恰只有注入才测得住。生产路径不读不写该变量。
var writeSnapshot = atomicWriteFile

// Backend abstracts the persistence layer so a SQLite implementation can
// be swapped in later without touching callers (R-20261129-010 ③：本期只留
// 接口不迁移；TaskRow 已按 SQLite `task` 表 shape 定义).
type Backend interface {
	// Upsert records one task snapshot (memory/dirty only for JSON store).
	Upsert(row *TaskRow)
	// Remove deletes a task row.
	Remove(id string)
	// All returns every stored row (crash recovery set).
	All() []*TaskRow
	// Flush persists pending dirty state immediately.
	Flush()
}

// TaskRow mirrors the SQLite `task` table shape so a later SQLite backend
// can be swapped in without touching callers (design §3.2 schema).
type TaskRow struct {
	ID         string `json:"id"`
	URIs       string `json:"uris"` // json array of source urls
	State      string `json:"state"`
	Dir        string `json:"dir"`
	Out        string `json:"out"`
	Total      int64  `json:"total"`
	Done       int64  `json:"done"`
	ETag       string `json:"etag"`
	LastMod    string `json:"last_modified"`
	CreatedAt  int64  `json:"created_at"`
	UpdatedAt  int64  `json:"updated_at"`
	FinishedAt int64  `json:"finished_at,omitempty"` // 终态/暂停冻结点（已用时长用）
	// E-04：跨会话时间戳（epoch 秒）。nil = 未发生（旧档缺键/显式 null 均读回 nil）。
	// 指针形态让"没有值"稳定落为显式 null 键，与 paused/done 的语义分离：
	// started_at = 首次进入 running；completed_at = 首次进入终态（done/error），
	// 离开终态（resume）清 nil，再次终态写新值；暂停时两值保持原样。
	StartedAt   *int64              `json:"started_at"`
	CompletedAt *int64              `json:"completed_at"`
	Segments    []segmenter.Segment `json:"segments,omitempty"`
	// R-20261205-007：任务类型标记（"" = 普通 HTTP；"hls" = HLS/M3U8 引擎任务）。
	// 沿用现有行结构的最小扩展——旧 rows 无此字段反序列化为空串，语义不变。
	Type string `json:"type,omitempty"`
	// BTERR-20261202：任务失败原因落盘（与 Task.ErrMsg 同源）。
	// 修复重启后 error 任务看不到失败原因（如"磁力元数据超时"）的问题。
	ErrorMessage string `json:"errorMessage,omitempty"`
	// Fingerprint 本地指纹表（R-20261129-012 ③：path,size,sha256,mtime，
	// 为离线秒传/网盘 API 预留；mtime 变化即失效重算）
	Fingerprint *integrity.Fingerprint `json:"fingerprint,omitempty"`
	// R-20261207-009：任务级 HTTP 请求头（aria2 addUri options
	// user-agent/referer/header 解析产物，键 canonical 化）。旧存档无此字段
	// → 反序列化为 nil，续传恢复零行为（请求头与历史版本一致）。
	Headers map[string]string `json:"headers,omitempty"`
	// R-20261205-017：任务级代理（http/https/socks5 URL）。旧存档无此字段 →
	// 反序列化为空串 = 走全局 net.proxy（与引入前零行为差异）。
	Proxy string `json:"proxy,omitempty"`
	// H-03（手机端重构）：headers/proxy 若来自宿主 resolve_secret 的 ref，
	// 只落盘 ref（非密钥），解析后的 Headers/Proxy 明文零落盘；恢复时由上层
	// 重新解析注入。桌面直接传值的任务这两个字段为空，落盘行为不变。
	HeadersRef string `json:"headers_ref,omitempty"`
	ProxyRef   string `json:"proxy_ref,omitempty"`
	// BTFRAGSEL-20261211：BT/磁力任务的文件选择集合（文件索引，升序去重）。
	// 三态语义与 Task.SelectedFiles 一致：
	//   nil（字段缺失/old 存档/非 BT） = 全选，行为与引入前零差异；
	//   [0,2]                          = 只下这两个文件；
	//   空数组 []                      = 全部取消（引擎允许，调度层已拒绝写入）。
	//
	// REVIEW-P2-20261211 修复：字段必须是 *[]int 而不是 []int + omitempty。
	// 切片形态下 `omitempty` 把"空集合"和"字段缺失"压成同一形态（都不写键），
	// 于是空集落盘即丢键、重启反序列化成 nil —— 语义从"用户取消全部"翻成
	// "全选"，是该模块最不可查的一类状态漂移。指针形态下两者可分：
	//   nil       → 不写键（旧档兼容，全选）；
	//   &[]int{}  → 写 "selected_files":[]（显式空集，取消全部）；
	//   &[]int{0,2} → 写集合。
	// 旧存档无此字段 → nil = 全选，重启后与历史版本一致。
	SelectedFiles *[]int `json:"selected_files,omitempty"`
	// E-04：per-task 连接上限（1..64）。0/缺省 = 跟随 settings.connectionsPerTask
	// 默认值；旧存档无此键反序列化为 0，行为与引入前一致（使用默认 32）。
	Connections int `json:"connections,omitempty"`
	// W-13：期望成品校验值（md5/sha1/sha256/sha512 + 小写 hex）。旧存档无此
	// 两键 → 空串 = 不做期望校验，行为与引入前一致；均为非密钥元数据。
	ChecksumAlgo     string `json:"checksum_algo,omitempty"`
	ChecksumExpected string `json:"checksum_expected,omitempty"`
	// v2 incremental internal keys (old rows default to empty/0; downgrading
	// drops only v2 observability, not the task rows).
	ChecksumStatus string `json:"checksum_status,omitempty"`
	ChecksumActual string `json:"checksum_actual,omitempty"`
	ChecksumReason string `json:"checksum_reason,omitempty"`
	LimitBps       int64  `json:"limit_bps,omitempty"`
	MetadataState  string `json:"metadata_state,omitempty"`
}

// SelectedFilesOf 读回文件选择集合的三态（REVIEW-P2-20261211）。
// 第二个返回值为 false 表示"字段缺失/为 null"= 全选（nil）；true 表示存档里
// 显式写了集合（此时集合可以为空 = 用户取消全部）。返回值恒为独立副本。
func (r *TaskRow) SelectedFilesOf() ([]int, bool) {
	if r == nil || r.SelectedFiles == nil {
		return nil, false
	}
	src := *r.SelectedFiles
	out := make([]int, len(src))
	copy(out, src)
	return out, true
}

// SetSelectedFiles 按三态写入文件选择集合（REVIEW-P2-20261211）：
// sel == nil → 全选，字段置 nil（序列化丢弃键，旧档形态）；
// sel 非 nil（含空切片）→ 取独立副本并写字段，空集合因此能原样落盘。
func (r *TaskRow) SetSelectedFiles(sel []int) {
	if sel == nil {
		r.SelectedFiles = nil
		return
	}
	cp := make([]int, len(sel))
	copy(cp, sel)
	r.SelectedFiles = &cp
}

// Store persists tasks as an atomic JSON file in the data dir.
// Implements Backend.
type Store struct {
	mu      sync.Mutex
	dir     string
	rows    map[string]*TaskRow
	dirty   bool
	flushes int // 测试/观测用：实际写盘次数（写放大治理验收指标）

	// C3-20261213 硬化：最近一次读写错误（供上层日志/诊断），以及"读到旧版本
	// 将迁移"的标记——迁移在下次 flush 时以新 envelope 落盘。
	lastErr  error
	migrated bool

	// RV-20261213 F5：全链（主文件 + 全部备份）不可解析时置位——此时 rows 为空
	// 但**不代表用户没有任务**，上层据此打警告而不是当成"全新安装"。
	loadDegraded bool
}

// Open prepares the persistence dir.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, rows: map[string]*TaskRow{}}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

// Run starts the unified flush heartbeat until ctx is cancelled.
// 每个节拍只写一次盘（有 dirty 才写），合并所有每秒级 Upsert。
func (s *Store) Run(ctx context.Context, interval time.Duration) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.Flush()
		}
	}
}

// Flush writes dirty state to disk immediately (atomic tmp → rename).
//
// RV-20261213 F1（复审 B-2）：**写成功后才清 dirty**。原实现先 s.dirty=false
// 再写盘，写失败（磁盘满/只读/权限错）只记 lastErr，本轮状态永久丢失且下一拍
// 不会重试——复审判定为阻断项。
func (s *Store) Flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirty {
		return
	}
	if !s.flushLocked() {
		// 写失败：保持 dirty=true，下一拍（Run 的 5s 节拍）或下次显式 Flush 自动重试；
		// lastErr 已由 flushLocked 写入，供 LastError()/诊断读取。
		return
	}
	s.dirty = false
}

// Flushes reports how many actual disk writes happened (write-amplification metric).
func (s *Store) Flushes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flushes
}

func (s *Store) file() string { return filepath.Join(s.dir, "tasks.json") }

// load 按"主文件 → bak1..bakN"顺序读取首个可解析快照。
// C3-20261213：主文件损坏不再静默当成"无任务"（旧实现会表现为任务全部消失），
// 而是回退到最近一份可用备份；版本高于本程序则拒绝启动（ErrSchemaTooNew）。
func (s *Store) load() error {
	rows, version, from, err := s.readSnapshotChain()
	if err != nil {
		return err
	}
	if from != "" && version < SnapshotSchemaVersion {
		s.migrated = true
		s.dirty = true // 迁移：下一次 flush 以新 envelope 落盘
	}
	for _, r := range rows {
		if r != nil && r.ID != "" {
			s.rows[r.ID] = r
		}
	}
	return nil
}

// PurgeBackups removes the tasks.json.bak1..bakN rotation chain. H-03 uses it
// after migrating legacy plaintext out of the primary snapshot: the rotation
// copies of the old primary would otherwise retain that plaintext.
func (s *Store) PurgeBackups() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := 1; i <= backupKeep; i++ {
		_ = os.Remove(s.backupFile(i))
	}
}

// ScrubBackupSecretFields removes headers/proxy plaintext from the
// tasks.json.bak rotation chain while keeping the rest of each snapshot for
// crash recovery (H-03 migration for backups written by older versions).
func (s *Store) ScrubBackupSecretFields() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := 1; i <= backupKeep; i++ {
		p := s.backupFile(i)
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		rows, _, derr := decodeSnapshot(b)
		if derr != nil {
			continue
		}
		changed := false
		for _, r := range rows {
			if r == nil {
				continue
			}
			if r.Headers != nil {
				r.Headers = nil
				changed = true
			}
			if r.Proxy != "" {
				r.Proxy = ""
				changed = true
			}
		}
		if !changed {
			continue
		}
		out, merr := json.MarshalIndent(snapshotFile{SchemaVersion: SnapshotSchemaVersion, Rows: rows}, "", "  ")
		if merr != nil {
			continue
		}
		_ = atomicWriteFile(p, out, 0o644)
	}
}

// LastError 返回最近一次读/写盘错误（无错为 nil），供启动日志与诊断输出。
func (s *Store) LastError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastErr
}

// LoadDegraded 报告"本轮启动处于降级状态"（RV-20261213 F5）：
// 主文件与全部备份都存在却无一可解析时，Open 仍返回可用 Store（rows 为空），
// 但任务集合并不可信——上层应打警告并保留现场，而不是当成"全新安装、无任务"。
// 全新目录（文件全部不存在）不算降级，返回 false。
func (s *Store) LoadDegraded() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadDegraded
}

// Upsert records one task snapshot in memory only; the unified heartbeat
// (Run/Flush) does the actual disk write — R-20261129-010 写放大治理.
func (s *Store) Upsert(row *TaskRow) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row.UpdatedAt = time.Now().Unix()
	s.rows[row.ID] = row
	s.dirty = true
}

// Remove deletes a task row; flushed by heartbeat or explicit Flush().
func (s *Store) Remove(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.rows, id)
	s.dirty = true
}

// All returns every stored row (crash recovery set).
func (s *Store) All() []*TaskRow {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*TaskRow, 0, len(s.rows))
	for _, r := range s.rows {
		out = append(out, r)
	}
	return out
}

// flushLocked 写盘：备份轮换 → envelope(schemaVersion) → tmp+fsync+rename。
// C3-20261213：原实现无 fsync、无版本号、无备份；断电可能留下半个 JSON 且
// 下次启动静默丢任务。现在任一步失败都会记入 lastErr，且主文件保持上一版完整内容。
//
// RV-20261213 F1：返回是否真的写成功——调用方（Flush）据此决定清不清 dirty。
func (s *Store) flushLocked() bool {
	rows := make([]*TaskRow, 0, len(s.rows))
	for _, r := range s.rows {
		rows = append(rows, r)
	}
	b, err := json.MarshalIndent(snapshotFile{SchemaVersion: SnapshotSchemaVersion, Rows: rows}, "", "  ")
	if err != nil {
		s.lastErr = err
		return false
	}
	s.rotateBackups()
	if err := writeSnapshot(s.file(), b, 0o644); err != nil {
		s.lastErr = err
		return false
	}
	s.migrated = false
	s.lastErr = nil
	s.flushes++
	return true
}

// ExportSidecar writes a human-inspectable `.xd` migration file:
// JSON header + base64 bitmap payload, design §3.2.
func (s *Store) ExportSidecar(id, path string) error {
	s.mu.Lock()
	row := s.rows[id]
	s.mu.Unlock()
	if row == nil {
		return fmt.Errorf("task %s not found", id)
	}
	b, err := json.MarshalIndent(map[string]any{
		"magic":  sidecarMagic,
		"task":   row,
		"export": time.Now().UTC().Format(time.RFC3339),
	}, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(path, b, 0o644)
}

// ImportSidecar reads a `.xd` sidecar file written by ExportSidecar and
// registers the task as a new row (id preserved; colliding ids are replaced).
// R-20261129-010 ②：补齐导入侧，与 ExportSidecar 对称。
func (s *Store) ImportSidecar(path string) (*TaskRow, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var env struct {
		Magic string   `json:"magic"`
		Task  *TaskRow `json:"task"`
	}
	if err := json.Unmarshal(b, &env); err != nil {
		return nil, fmt.Errorf("sidecar %s: %w", path, err)
	}
	if env.Magic != sidecarMagic || env.Task == nil || env.Task.ID == "" {
		return nil, fmt.Errorf("sidecar %s: invalid format", path)
	}
	row := env.Task
	row.UpdatedAt = time.Now().Unix()
	s.mu.Lock()
	s.rows[row.ID] = row
	s.dirty = true
	s.mu.Unlock()
	return row, nil
}
