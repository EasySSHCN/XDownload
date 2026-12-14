// Package update 在线升级全链路（设计方案 §三）：
// 检查 → 下载（走自家分段引擎）→ SHA-256 + Ed25519 验签 → 自替换 → 重启清理。
package update

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/xdownload/xdownload/internal/sysutil"
)

// PubKeyHex Ed25519 公钥（构建期注入；私钥离线保管，见 secrets/keys）。
var PubKeyHex = "" // 由 -ldflags -X 注入

// PubKeysHex 多公钥验签列表（R-20261208-001 换钥过渡，LB 2026-12-08 批复双验）：
// 旧包签名私钥已随历史 src tar 公开泄漏（16/20 包），换钥过渡期内新旧公钥并存验证。
// 构建期注入，格式 = 分号分隔多公钥 hex（如 "旧钥hex;新钥hex"），顺序不限。
//   - 非空：逐公钥验签，任一通过即 PASS（双验过渡语义），全部失败才拒绝；
//   - 为空（含拆分后无有效片段）：回退 PubKeyHex 单钥逻辑（存量构建零破坏）；
//   - 单个公钥解码失败/长度非法（≠32B）：跳过该钥不 panic；全部无效 → 验签失败拒绝。
var PubKeysHex = "" // 由 -ldflags -X 注入

// P0-SEC-20261203：无公钥构建默认拒绝升级（fail-closed）。
// 仅当运行环境显式设置 XDOWNLOAD_ALLOW_UNSIGNED_UPDATE=1（开发自测）时放行，
// 防止"忘记注入公钥的发布构建"静默接受任意未签名升级包——升级通道是安全命门。
const allowUnsignedEnv = "XDOWNLOAD_ALLOW_UNSIGNED_UPDATE"

// ManifestPubKeyHex 清单验签 Ed25519 公钥（R-20261203-002，内置客户端）。
// 对应私钥只存发布凭据库（secrets-vault，X-03 落地前暂存 secrets/keys/
// manifest-ed25519.private.key，已 gitignore），regen-ota.ps1 v3 用其签清单。
// 可用 -ldflags -X 覆盖实现密钥轮换；置空 = 客户端拒绝一切清单（fail-closed）。
var ManifestPubKeyHex = "7543b50bdf8ffaceec8ecd6581801bef2b9369dc40c57e36f8b1196d43a9c8a1"

// Downloader 下载接口（由 main 注入引擎实现，避免环依赖）。
// UPDPROG-20261209：onProgress(down,total) 下载进度回调（total<=0=服务器未给
// Content-Length，前端退化为不确定态）；nil 安全。
type Downloader interface {
	DownloadToFile(url, dst string, onProgress func(down, total int64)) error
}

// DownloaderImpl main 注入。
var DownloaderImpl Downloader

// Manifest 升级描述（官网 /v1/update/check 响应体）。
type Manifest struct {
	Version     string `json:"version"`
	ReleaseDate string `json:"release_date"`
	// NOTES-FIX-20261128：服务器历史版本 notes 为字符串 URL，旧客户端 map 解码失败
	// 导致整份清单解析错误 → 静默"无更新"。改宽容类型，string/object 均可解析。
	Notes        json.RawMessage `json:"notes,omitempty"`
	Full         Asset           `json:"full"`
	Delta        *Asset          `json:"delta,omitempty"`
	MinSupported string          `json:"min_supported"`
	// Sig 清单级 Ed25519 签名（R-20261203-002，regen-ota.ps1 v3 写入，hex 小写）：
	// 对 BuildManifestCanonical 规范串签名。缺失/验签失败 → 拒绝更新（见 VerifyManifestSignature）。
	Sig string `json:"sig,omitempty"`
}

// NotesText 宽容提取 notes 文本：老格式为字符串 URL，新格式可能为对象；
// 缺失返回空串。UI 展示与 i18n 文案均由此取值，不再依赖具体 JSON 形状。
func (m *Manifest) NotesText() string {
	raw := m.Notes
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return trimmed // 对象/数组等结构化内容原样返回 JSON 文本
}

// Asset 单个分发资产。
type Asset struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	Sign   string `json:"sign"` // 旧字段名（PHP 链时代清单），保留兼容解码
	// Signature regen-ota.ps1 v2+ 实际写入的字段名（R-20261203-002 盘点发现：
	// 网关清单写 signature 而客户端只认 sign → 文件签名链在网关清单上静默空转）。
	Signature string `json:"signature,omitempty"`
}

// SigHex 文件签名取值：优先新字段 signature，回落旧字段 sign。
func (a Asset) SigHex() string {
	if a.Signature != "" {
		return a.Signature
	}
	return a.Sign
}

// ---- R-20261203-002：清单级 Ed25519 规范串验签（对齐 EasyRDP updater.rs
// build_canonical_internal 口径：固定字段/固定顺序/紧凑无空格/手工拼接）----

// jsonStrLiteral 产出完整 JSON 字符串字面量（含首尾引号，等价 Rust serde_json::to_string，
// EasyRDP 签名端语义）：仅转义 " 与 \，控制字符 <0x20 用短转义（\b \f \n \r \t）或
// \u00xx（小写十六进制）；其余字符（含 < > &、非 ASCII、U+2028/2029）原样保留。
// 禁止改用 encoding/json 生成：其默认 HTML 转义 <>&、强制转义 U+2028/2029，
// 与服务端签名输入不一致 → 验签必败。
func jsonStrLiteral(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 6)
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// BuildManifestCanonical 构建升级清单规范串（R-20261203-002）：
//
//	{"version":"..","url":"..","sha256":"..","size":N}
//
// 固定 4 字段、固定顺序 version→url→sha256→size、紧凑无空格、手工拼接；
// size 为十进制整数（无引号），字符串字段经 jsonStrLiteral 转义。
// 勿改用 json.Marshal(struct/map)：键名字母序（file 排前）+ HTML 转义都会改变
// 签名输入（R-20261117-008 同款坑：字段顺序错乱 → 验签必败）。
// channel/release_date/notes/min_supported/delta 不在签名覆盖内（notes 为宽容
// RawMessage，形状多变不可入签）；需覆盖新字段时新增 sig_v2 并同步客户端，
// 禁止原地改变本串格式。
func BuildManifestCanonical(m *Manifest) string {
	return `{"version":` + jsonStrLiteral(m.Version) +
		`,"url":` + jsonStrLiteral(m.Full.URL) +
		`,"sha256":` + jsonStrLiteral(m.Full.SHA256) +
		`,"size":` + strconv.FormatInt(m.Full.Size, 10) + `}`
}

// VerifyManifestSignature 清单 Ed25519 验签（R-20261203-002，fail-closed）：
//   - 客户端公钥被置空 → 拒绝；
//   - 清单缺 sig 字段（旧版无签名清单）→ 拒绝并提示手动下载（不再静默"无更新"）；
//   - sig 非法或验签失败（清单被篡改任一字节）→ 拒绝并提示手动下载。
//
// 开发豁免：XDOWNLOAD_ALLOW_UNSIGNED_UPDATE=1 时放行（与升级包签名同一开关，
// P0-SEC-20261203 口径）。签名覆盖 version/url/sha256/size——下载地址与完整性
// 摘要均被锁定，篡改其中任意值验签必败。
func VerifyManifestSignature(m *Manifest) error {
	if os.Getenv(allowUnsignedEnv) == "1" {
		return nil
	}
	if ManifestPubKeyHex == "" {
		return errors.New("客户端未内置清单验签公钥，已拒绝更新；请前往官网手动下载新版本")
	}
	if strings.TrimSpace(m.Sig) == "" {
		return errors.New("升级清单缺少 Ed25519 签名（旧版无签名清单已停止支持），已拒绝更新；请前往官网手动下载新版本")
	}
	pub, err := hex.DecodeString(ManifestPubKeyHex)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return errors.New("内置清单验签公钥非法，已拒绝更新；请重新安装客户端或前往官网手动下载")
	}
	sig, err := hex.DecodeString(strings.TrimSpace(m.Sig))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return errors.New("升级清单签名格式非法，已拒绝更新；请前往官网手动下载新版本")
	}
	if !ed25519.Verify(ed25519.PublicKey(pub), []byte(BuildManifestCanonical(m)), sig) {
		return errors.New("升级清单签名校验失败（清单可能被篡改），已拒绝更新；请前往官网手动下载新版本")
	}
	return nil
}

// Manager 升级管理器。
type Manager struct {
	currentVersion string
	baseURL        string
	channel        string
	dataDir        string
	lastVersion    string
	LastUpdateFile string // 最近一次下载并验签通过的升级包路径
	// 桌面壳注入：升级目标是壳 exe（非核心自身）；ShellPid 为壳进程 pid
	ShellExe string
	ShellPid int
	// 缓存：避免每次 getInfo 都走网络（网络不可达时会阻塞 UI 轮询）
	cachedAvailable bool
	cachedVersion   string
	cachedAt        time.Time
	// CACHEFIX-20261129：缓存命中时随缓存返回完整清单——
	// 此前缓存分支返回 (nil, true)，RPC 层 has=true 直接解引用 → nil panic，
	// 首检成功后 10 分钟内的第二次「立即检查」必然连接被掐（前端表现为 Failed to fetch）。
	lastManifest *Manifest
	// P0-SEC-20261203：min_supported 强制升级线命中时的阻断原因（空=未阻断）。
	// 语义：阻断 ≠ 禁止升级，恰恰相反——客户端应强推升级；
	// 其余功能是否锁死由 WebUI 按 blocked 字段决定。
	blockedReason string
	// UPDPROG-20261209：升级实时进度快照（ApplyNow 单写、RPC
	// xdownload.updateProgress 轮询读；atomic.Pointer 单写多读零锁）。
	prog atomic.Pointer[Progress]
}

// ---- UPDPROG-20261209：升级实时进度（横幅进度条数据源）----

// Progress 升级进度快照。stage 机：checking→downloading→verifying→replacing→
// restarting→（进程随后被 --apply-update 接力终止，前端视连接断开为升级接管成功）
// 任意一步失败 → failed + message。total<=0 = 服务器未给长度（前端不确定态）。
type Progress struct {
	Stage      string `json:"stage"`
	Version    string `json:"version"`
	Downloaded int64  `json:"downloaded"`
	Total      int64  `json:"total"`
	StartedAt  int64  `json:"started_at"`        // unix ms（本轮升级起点）
	UpdatedAt  int64  `json:"updated_at"`        // unix ms（最近一次状态变化）
	Message    string `json:"message,omitempty"` // failed 时的原因
}

// setProgress 写入进度快照（保留本轮 StartedAt；lastVersion 取最近清单版本）。
func (m *Manager) setProgress(stage, message string, downloaded, total int64) {
	now := time.Now().UnixMilli()
	p := &Progress{Stage: stage, Version: m.lastVersion, Downloaded: downloaded, Total: total, Message: message, StartedAt: now, UpdatedAt: now}
	if prev := m.prog.Load(); prev != nil && prev.StartedAt > 0 {
		p.StartedAt = prev.StartedAt
	}
	m.prog.Store(p)
}

// ProgressSnapshot 最近一次升级进度（无升级史 → Stage=idle）。
// 供 RPC xdownload.updateProgress 轮询；返回值拷贝，调用方可随意持有。
func (m *Manager) ProgressSnapshot() Progress {
	if p := m.prog.Load(); p != nil {
		return *p
	}
	return Progress{Stage: "idle"}
}

// NewManager 创建升级管理器。baseURL 为空表示内测环境禁用在线升级。
func NewManager(currentVersion, baseURL, channel, dataDir string) *Manager {
	return &Manager{currentVersion: currentVersion, baseURL: baseURL, channel: channel, dataDir: dataDir}
}

// LastVersion 最近一次检测到的新版本号。
func (m *Manager) LastVersion() string { return m.lastVersion }

// Available 缓存的可用性（由 CheckNow 刷新）。
func (m *Manager) Available() (bool, string) { return m.cachedAvailable, m.cachedVersion }

// BlockedReason 最近一次成功检查的强制升级线阻断原因（空=未阻断）。
func (m *Manager) BlockedReason() string { return m.blockedReason }

// CheckNow 查询官网升级清单（结果缓存 10 分钟；baseURL 为空直接无更新）。
func (m *Manager) CheckNow() (*Manifest, bool, error) {
	if time.Since(m.cachedAt) < 10*time.Minute {
		return m.lastManifest, m.cachedAvailable, nil
	}
	if m.baseURL == "" {
		m.cachedAvailable, m.cachedVersion, m.cachedAt = false, "", time.Now()
		return nil, false, nil
	}
	url := fmt.Sprintf("%s/v1/update/check?channel=%s&os=windows&ver=%s&lang=auto",
		m.baseURL, m.channel, m.currentVersion)
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		m.cachedAvailable, m.cachedVersion, m.cachedAt = false, "", time.Now()
		return nil, false, nil // 网络不可达 = 无更新（内测静默）
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		m.cachedAvailable, m.cachedVersion, m.cachedAt = false, "", time.Now()
		return nil, false, nil
	}
	var mf Manifest
	if err := json.NewDecoder(resp.Body).Decode(&mf); err != nil {
		// NOTES-FIX-20261128：清单解码失败不再静默吞错——留日志并上抛，
		// 避免"无更新"假象掩盖服务器清单格式异常。
		log.Printf("[update] manifest decode failed from %s: %v", url, err)
		m.cachedAvailable, m.cachedVersion, m.cachedAt, m.blockedReason = false, "", time.Now(), ""
		return nil, false, fmt.Errorf("升级清单解析失败: %w", err)
	}
	// EMPTY-MANIFEST-FIX：服务器对"已是最新版"返回空清单 {}（无 version/full
	// 字段）——这是服务端的明确"无更新"语义，不是被篡改的清单；先于验签返回。
	// 旧顺序会让最新版用户每次检查都吃到"清单缺少 Ed25519 签名"误报
	// （2026-12-04 真机冒烟 xd-err 实证：ver=当前最新版 → 误报拒绝）。
	// 有内容的清单缺签名/坏签名仍走下方 fail-closed 拒绝，安全语义不变。
	if mf.Version == "" && mf.Full.URL == "" {
		m.cachedAvailable, m.cachedVersion, m.cachedAt, m.blockedReason = false, "", time.Now(), ""
		return nil, false, nil
	}
	// R-20261203-002：清单级 Ed25519 验签，先于一切信任决策（版本比较、
	// min_supported 阻断线、下载地址均以清单内容为准，未验签前不可信）。
	// 缺失/坏签名 → 明确报错上抛（RPC 层 fail(-1) 直达 UI），不再静默"无更新"。
	if err := VerifyManifestSignature(&mf); err != nil {
		log.Printf("[update] manifest signature rejected from %s: %v", url, err)
		m.cachedAvailable, m.cachedVersion, m.cachedAt, m.blockedReason = false, "", time.Now(), ""
		return nil, false, err
	}
	// P0-SEC-20261203：min_supported 强制升级线。此前该字段收下后无任何消费方，
	// 含安全修复的最低版本线形同虚设。命中判定放在版本比较之前：
	// 即使服务端误配（清单版本 ≤ 当前版本），只要 min_supported > 当前版本
	// 就必须放行"有更新"，否则被阻断的旧客户端永远爬不出坑。
	m.blockedReason = ""
	if mf.MinSupported != "" && compareVersion(m.currentVersion, mf.MinSupported) < 0 {
		m.blockedReason = fmt.Sprintf("当前版本 %s 低于最低支持版本 %s，必须升级后继续使用", m.currentVersion, mf.MinSupported)
	}
	if m.blockedReason != "" {
		m.lastManifest = &mf
		m.cachedAvailable, m.cachedVersion, m.cachedAt = true, mf.Version, time.Now()
		return &mf, true, nil
	}
	// R-20261129-006：语义比较代替字符串 == 判定。
	// 清单版本 <= 当前版本（含 v 前缀差异、1.1.10 vs 1.1.9 字符串序陷阱）
	// 均视为无更新；仅清单版本严格更大才提示可升级。
	if mf.Version == "" || compareVersion(mf.Version, m.currentVersion) <= 0 {
		m.cachedAvailable, m.cachedVersion, m.cachedAt = false, "", time.Now()
		return nil, false, nil
	}
	m.lastVersion, m.cachedAvailable, m.cachedVersion, m.cachedAt = mf.Version, true, mf.Version, time.Now()
	m.lastManifest = &mf
	return &mf, true, nil
}

// ApplyNow 全链路：暂停任务→下载→验签→派发自替换→本进程退出。
// pauseTasks 由调用方注入（暂停全部下载任务并落盘）。
// UPDPROG-20261209：全程写 Progress 快照（stage 机见 Progress 注释），
// 前端经 xdownload.updateProgress 轮询渲染横幅进度条与阶段文案。
func (m *Manager) ApplyNow(pauseTasks func()) (string, error) {
	if m.baseURL == "" {
		return "", errors.New("内测版未配置升级服务器；正式版将通过 api.xdownload.cn 下发")
	}
	m.setProgress("checking", "", 0, 0)
	mf, has, err := m.CheckNow()
	if err != nil || !has {
		if err := forceRefresh(m); err != nil {
			m.setProgress("failed", err.Error(), 0, 0)
			return "", err
		}
		if !m.cachedAvailable {
			m.setProgress("failed", "当前已是最新版本（或升级服务器不可达）", 0, 0)
			return "", errors.New("当前已是最新版本（或升级服务器不可达）")
		}
	}
	if pauseTasks != nil {
		pauseTasks()
	}
	if mf == nil || mf.Full.URL == "" {
		m.setProgress("failed", "升级清单不完整（缺少分发包地址），已取消升级", 0, 0)
		return "", errors.New("升级清单不完整（缺少分发包地址），已取消升级")
	}
	os.MkdirAll(m.dataDir, 0o755)
	// UPDPROG-20261209：下载字节回调实时刷新快照；下载转验签阶段由
	// DownloadAndVerify 经 setStage("verifying") 通知（保留最近字节口径）。
	var lastDown, lastTotal int64
	newExe, err := DownloadAndVerify(mf, m.dataDir, m.currentVersion,
		func(down, total int64) {
			lastDown, lastTotal = down, total
			m.setProgress("downloading", "", down, total)
		},
		func(stage string) {
			m.setProgress(stage, "", lastDown, lastTotal)
		})
	if err != nil {
		m.setProgress("failed", err.Error(), lastDown, lastTotal)
		return "", err
	}
	m.LastUpdateFile = newExe
	// 目标 = 壳 exe（安装根的 xdownload.exe；dataDir = 安装根\core\config）
	// 桌面壳派生 targetExe/shellPid 注入；未注入时按便携布局推导
	targetExe := m.ShellExe
	pid := m.ShellPid
	if targetExe == "" {
		installRoot := filepath.Dir(filepath.Dir(m.dataDir)) // core\config → 安装根
		targetExe = filepath.Join(installRoot, "xdownload.exe")
	}
	m.setProgress("replacing", "", lastDown, lastTotal)
	if _, err := os.StartProcess(newExe, []string{newExe, "--apply-update", newExe, targetExe, strconv.Itoa(pid)}, &os.ProcAttr{
		Files: []*os.File{os.Stdin, os.Stdout, os.Stderr},
	}); err != nil {
		m.setProgress("failed", err.Error(), lastDown, lastTotal)
		return "", err
	}
	m.setProgress("restarting", "校验通过，应用即将重启完成升级", lastDown, lastTotal)
	return "updating→" + mf.Version, nil
}

// forceRefresh 清缓存后强制重新检查一次。
func forceRefresh(m *Manager) error {
	m.cachedAt = time.Time{}
	_, _, err := m.CheckNow()
	return err
}

// RunApplyUpdate 由 --apply-update 调用：执行文件替换并重启新版。
func RunApplyUpdate(newExe, targetExe string, oldPid int) error {
	// 强杀旧进程树（壳 + 核心 + WebView2），替换必须干净：
	// 旧壳不退出会导致单实例互斥卡死新实例、旧核心占用 16800 端口
	if oldPid > 0 {
		tk := exec.Command("taskkill", "/F", "/T", "/PID", strconv.Itoa(oldPid))
		sysutil.HideConsoleWindow(tk)
		tk.Run()
	} else {
		t1 := exec.Command("taskkill", "/F", "/IM", "xdownload.exe")
		sysutil.HideConsoleWindow(t1)
		t1.Run()
		t2 := exec.Command("taskkill", "/F", "/IM", "xdownload-core.exe")
		sysutil.HideConsoleWindow(t2)
		t2.Run()
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if oldPid <= 0 || !processAlive(oldPid) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	time.Sleep(500 * time.Millisecond)
	old := targetExe + ".old"
	_ = os.Remove(old)
	if err := os.Rename(targetExe, old); err != nil {
		return fmt.Errorf("rename old: %w", err)
	}
	if err := copyFile(newExe, targetExe); err != nil {
		_ = os.Rename(old, targetExe)
		return fmt.Errorf("move new: %w", err)
	}
	if err := startDetached(targetExe); err != nil {
		return fmt.Errorf("restart: %w", err)
	}
	go func() {
		time.Sleep(5 * time.Second)
		_ = os.Remove(old)
	}()
	return nil
}

// DownloadAndVerify 下载升级包到 dir 并验签，返回本地路径。
// UPDPROG-20261209：onProgress(down,total)=下载字节回调（透传 Downloader）；
// setStage(stage)=阶段回调——下载完成进入 SHA-256+Ed25519 验签前调用
// setStage("verifying")；二者 nil 安全（测试/静默调用方零负担）。
func DownloadAndVerify(mf *Manifest, dir, currentVersion string, onProgress func(down, total int64), setStage func(stage string)) (string, error) {
	dst := filepath.Join(dir, "xdownload-update-"+mf.Version+"-"+currentVersion+".exe")
	if DownloaderImpl == nil {
		return "", errors.New("downloader not wired")
	}
	if err := DownloaderImpl.DownloadToFile(mf.Full.URL, dst, onProgress); err != nil {
		return "", err
	}
	if setStage != nil {
		setStage("verifying")
	}
	// R-20261203-002：SigHex() 优先读 signature（regen-ota v2+ 实际字段名），
	// 回落旧字段 sign——修复网关清单文件签名链静默空转（字段名不匹配）。
	if err := Verify(dst, mf.Full.SHA256, mf.Full.SigHex()); err != nil {
		_ = os.Remove(dst)
		return "", err
	}
	return dst, nil
}

// Verify 校验文件 SHA-256 与 Ed25519 签名。
// R-20261208-001（LB 2026-12-08 批复换钥双验过渡）：PubKeysHex 多公钥注入时
// 任一公钥验签通过即放行（旧钥签名包/新钥签名包并存窗口），全部失败才拒绝。
// P0-SEC-20261203 fail-closed：
//   - 公钥未注入（正式构建忘记 -X）→ 拒绝升级包，除非显式设置
//     XDOWNLOAD_ALLOW_UNSIGNED_UPDATE=1（开发自测豁免）；
//   - 公钥已注入但清单/包未带签名 → 拒绝（不允许"签了名的构建收无签名包"）。
//     旧实现两条路都直接 return nil，等于把升级通道变成任意代码执行入口。
func Verify(path, wantSHA, signHex string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		_ = f.Close()
		return err
	}
	_ = f.Close()
	got := hex.EncodeToString(h.Sum(nil))
	if wantSHA != "" && got != wantSHA {
		return fmt.Errorf("sha256 mismatch: got %s want %s", got, wantSHA)
	}
	if signHex == "" {
		return errors.New("升级包未携带签名，已拒绝（当前构建启用了签名校验）")
	}
	// R-20261208-001 双验过渡：PubKeysHex 非空（拆分后有有效片段）时走多钥验签，
	// 任一公钥通过即 PASS（新旧签名包并存窗口）；为空回退 PubKeyHex 单钥（存量兼容）。
	keyHexList := splitPubKeysHex(PubKeysHex)
	if len(keyHexList) == 0 && strings.TrimSpace(PubKeyHex) != "" {
		keyHexList = []string{strings.TrimSpace(PubKeyHex)}
	}
	if len(keyHexList) == 0 {
		if os.Getenv(allowUnsignedEnv) == "1" {
			return nil // 显式开发豁免：无签名链的开发构建
		}
		return errors.New("升级校验不可用：构建未注入验签公钥，拒绝安装未签名升级包（开发豁免请设 XDOWNLOAD_ALLOW_UNSIGNED_UPDATE=1）")
	}
	sig, err := hex.DecodeString(signHex)
	if err != nil {
		return fmt.Errorf("sig: %w", err)
	}
	// 逐公钥验签：解码失败/长度非法（≠32B）的公钥跳过（不 panic，单坏钥不拖垮验签链）；
	// 任一通过即 PASS；全部失败/全部无效 → 拒绝（fail-closed）。
	for _, keyHex := range keyHexList {
		pub, err := hex.DecodeString(keyHex)
		if err != nil || len(pub) != ed25519.PublicKeySize {
			continue
		}
		if ed25519.Verify(ed25519.PublicKey(pub), []byte(got), sig) {
			return nil
		}
	}
	return errors.New("ed25519 signature mismatch")
}

// splitPubKeysHex 拆分分号分隔的多公钥 hex 列表（R-20261208-001 注入格式）：
// 容忍首尾空白、空段与末尾分号，返回 trim 后的非空片段；
// 无任何有效片段（含整串空白/纯分号）返回 nil（调用方据此回退单钥路径）。
func splitPubKeysHex(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var keys []string
	for _, part := range strings.Split(s, ";") {
		if part = strings.TrimSpace(part); part != "" {
			keys = append(keys, part)
		}
	}
	return keys
}

// ---- helpers ----

func processAlive(pid int) bool {
	h, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	// Windows: Signal(0) 发送 kill 信号不可用；用 tasklist 探测代价高，
	// 简化：等待固定宽限时间即可（主流程已传 pid 且退出很快）。
	_ = h
	return true
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

func startDetached(exe string) error {
	_, err := os.StartProcess(exe, []string{exe}, &os.ProcAttr{
		Files: []*os.File{os.Stdin, os.Stdout, os.Stderr},
	})
	return err
}

// olderThan 语义化版本比较：a < b。
func olderThan(a, b string) bool {
	return compareVersion(a, b) < 0
}

// compareVersion 语义化版本比较（R-20261129-006）：
// 逐段数值比较，正确处理 '1.1.10' > '1.1.9'（字符串序会误判为更小）。
//   - v/V 前缀忽略（v1.1.9 == 1.1.9）；
//   - 段数不等时缺失段按 0 补齐（1.2 == 1.2.0；1.2 < 1.2.1）；
//   - 非数字段截断取前缀数字（1.1.9-beta 解析为 1.1.9；纯非法段为 0）。
//
// 返回 -1/0/1。
func compareVersion(a, b string) int {
	pa, pb := splitVer(a), splitVer(b)
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var ai, bi int
		if i < len(pa) {
			ai = pa[i]
		}
		if i < len(pb) {
			bi = pb[i]
		}
		if ai != bi {
			if ai < bi {
				return -1
			}
			return 1
		}
	}
	return 0
}

func splitVer(v string) []int {
	parts := []int{}
	for _, seg := range strings.Split(strings.TrimLeft(v, "vV"), ".") {
		n := 0
		for _, c := range seg {
			if c < '0' || c > '9' {
				break
			}
			n = n*10 + int(c-'0')
		}
		parts = append(parts, n)
	}
	return parts
}

var _ = strconv.Itoa
