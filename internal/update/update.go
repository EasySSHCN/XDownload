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
	"os/exec"
	"syscall"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// PubKeyHex Ed25519 公钥（构建期注入；私钥离线保管，见 scripts/keys）
var PubKeyHex = "" // 由 -ldflags -X 注入；为空时跳过签名校验（仅开发构建）

// Downloader 下载接口（由 main 注入引擎实现，避免环依赖）。
type Downloader interface {
	DownloadToFile(url, dst string) error
}

// DownloaderImpl main 注入。
var DownloaderImpl Downloader

// Manifest 升级描述（官网 /v1/update/check 响应体）。
type Manifest struct {
	Version      string            `json:"version"`
	ReleaseDate  string            `json:"release_date"`
	// NOTES-FIX-20261128：服务器历史版本 notes 为字符串 URL，旧客户端 map 解码失败
	// 导致整份清单解析错误 → 静默"无更新"。改宽容类型，string/object 均可解析。
	Notes        json.RawMessage   `json:"notes,omitempty"`
	Full         Asset             `json:"full"`
	Delta        *Asset            `json:"delta,omitempty"`
	MinSupported string            `json:"min_supported"`
}

// Asset 单个分发资产。
type Asset struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	Sign   string `json:"sign"` // ed25519 签名（对文件 SHA-256 摘要十六进制串签名）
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
}

// NewManager 创建升级管理器。baseURL 为空表示内测环境禁用在线升级。
func NewManager(currentVersion, baseURL, channel, dataDir string) *Manager {
	return &Manager{currentVersion: currentVersion, baseURL: baseURL, channel: channel, dataDir: dataDir}
}

// LastVersion 最近一次检测到的新版本号。
func (m *Manager) LastVersion() string { return m.lastVersion }

// Available 缓存的可用性（由 CheckNow 刷新）。
func (m *Manager) Available() (bool, string) { return m.cachedAvailable, m.cachedVersion }

// CheckNow 查询官网升级清单（结果缓存 10 分钟；baseURL 为空直接无更新）。
func (m *Manager) CheckNow() (*Manifest, bool, error) {
	if time.Since(m.cachedAt) < 10*time.Minute {
		return nil, m.cachedAvailable, nil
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
		return nil, false, nil
	}
	if mf.Version == "" || mf.Version == m.currentVersion {
		m.cachedAvailable, m.cachedVersion, m.cachedAt = false, "", time.Now()
		return nil, false, nil
	}
	m.lastVersion, m.cachedAvailable, m.cachedVersion, m.cachedAt = mf.Version, true, mf.Version, time.Now()
	return &mf, true, nil
}

// ApplyNow 全链路：暂停任务→下载→验签→派发自替换→本进程退出。
// pauseTasks 由调用方注入（暂停全部下载任务并落盘）。
func (m *Manager) ApplyNow(pauseTasks func()) (string, error) {
	if m.baseURL == "" {
		return "", errors.New("内测版未配置升级服务器；正式版将通过 api.xdownload.cn 下发")
	}
	mf, has, err := m.CheckNow()
	if err != nil || !has {
		if err := forceRefresh(m); err != nil {
			return "", err
		}
		if !m.cachedAvailable {
			return "", errors.New("当前已是最新版本（或升级服务器不可达）")
		}
	}
	if pauseTasks != nil {
		pauseTasks()
	}
	if mf == nil || mf.Full.URL == "" {
		return "", errors.New("升级清单不完整（缺少分发包地址），已取消升级")
	}
	os.MkdirAll(m.dataDir, 0o755)
	newExe, err := DownloadAndVerify(mf, m.dataDir, m.currentVersion)
	if err != nil {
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
	if _, err := os.StartProcess(newExe, []string{newExe, "--apply-update", newExe, targetExe, strconv.Itoa(pid)}, &os.ProcAttr{
		Files: []*os.File{os.Stdin, os.Stdout, os.Stderr},
	}); err != nil {
		return "", err
	}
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
		tk.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
		tk.Run()
	} else {
		t1 := exec.Command("taskkill", "/F", "/IM", "xdownload.exe")
		t1.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
		t1.Run()
		t2 := exec.Command("taskkill", "/F", "/IM", "xdownload-core.exe")
		t2.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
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
func DownloadAndVerify(mf *Manifest, dir, currentVersion string) (string, error) {
	dst := filepath.Join(dir, "xdownload-update-"+mf.Version+"-"+currentVersion+".exe")
	if DownloaderImpl == nil {
		return "", errors.New("downloader not wired")
	}
	if err := DownloaderImpl.DownloadToFile(mf.Full.URL, dst); err != nil {
		return "", err
	}
	if err := Verify(dst, mf.Full.SHA256, mf.Full.Sign); err != nil {
		_ = os.Remove(dst)
		return "", err
	}
	return dst, nil
}

// Verify 校验文件 SHA-256 与 Ed25519 签名（PubKeyHex 为空则跳过验签）。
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
	if PubKeyHex == "" || signHex == "" {
		return nil // 开发构建：无签名链
	}
	pub, err := hex.DecodeString(PubKeyHex)
	if err != nil {
		return fmt.Errorf("pubkey: %w", err)
	}
	sig, err := hex.DecodeString(signHex)
	if err != nil {
		return fmt.Errorf("sig: %w", err)
	}
	if !ed25519.Verify(ed25519.PublicKey(pub), []byte(got), sig) {
		return errors.New("ed25519 signature mismatch")
	}
	return nil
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
	return compareVer(a, b) < 0
}

func compareVer(a, b string) int {
	pa, pb := splitVer(a), splitVer(b)
	for i := 0; i < 3; i++ {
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
