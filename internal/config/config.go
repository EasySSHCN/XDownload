// Package config implements the three-layer configuration model
// (defaults → user file → CLI flags, design §5).
package config

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Config is the full application configuration.
type Config struct {
	Download DownloadCfg `json:"download"`
	BT       BTCfg       `json:"bt"`
	RPC      RPCCfg      `json:"rpc"`
	UI       UICfg       `json:"ui"`
	Update   UpdateCfg   `json:"update"`
	Net      NetCfg      `json:"net"`
	// R-20261129-014 P8：镜像索引服务客户端（endpoint 空=禁用，零行为差异）
	IndexHub IndexHubCfg `json:"indexhub"`
	// GD-008（R-20261205-008）：GitHub/HuggingFace 镜像加速
	Accel AccelCfg `json:"accel"`
	// R-20261207-004（gopeed 融合批次）：任务终态 Webhook + 下载后脚本
	// （契约键由 lead 预落；实施 worker 禁改本文件，只读引用）
	Webhook WebhookCfg `json:"webhook"`
}

// IndexHubCfg 自建镜像索引服务客户端配置。
type IndexHubCfg struct {
	Endpoint string `json:"endpoint"` // 空=禁用；形如 https://idx.example.com
}

type DownloadCfg struct {
	Dir               string `json:"dir"`
	CacheDir          string `json:"cache_dir"`
	MaxConcurrent     int `json:"max_concurrent"`
	MaxConnsPerTask   int `json:"max_conns_per_task"`
	MinSplitSizeMB    int `json:"min_split_size_mb"`
	MaxTries          int `json:"max_tries"`
	RetryBackoffMaxS  int `json:"retry_backoff_max_sec"`
	PersistIntervalS  int `json:"persist_interval_sec"`
	// LIMIT-20261129-009：三级限速下行两级（KB/s，0=不限速，兼容存量配置）
	GlobalDownLimit   int64 `json:"global_down_limit"`
	TaskLimit         int64 `json:"task_limit"`
	// P5 INTEGRITY（R-20261129-012 ①②）：设置页-下载节校验开关
	VerifySHA256 bool `json:"verify_sha256"` // 整文件 SHA-256 校验（默认开）
	VerifyBlocks bool `json:"verify_blocks"` // 4MB 分块校验 + 坏块重拉（显式开启）
	// GD-009（R-20261205-009）同名文件冲突策略：rename(默认,追加 (1)) / overwrite(覆盖) / ask(前端询问后传 task 级覆盖)
	ConflictPolicy string `json:"conflict_policy"`
}

type BTCfg struct {
	ListenPort       int   `json:"listen_port"`
	DHTPort          int   `json:"dht_port"`
	EnableDHT        bool  `json:"enable_dht"`
	EnableLPD        bool  `json:"enable_lpd"`
	EnablePEX        bool  `json:"enable_pex"`
	UPnP             bool  `json:"upnp"`
	SeedRatio        float64 `json:"seed_ratio"`
	SeedTimeMin      int   `json:"seed_time_min"`
	TrackerSyncHours int   `json:"tracker_sync_hours"`
	// UpLimit BT 上行限速（KB/s，0=不限速，LIMIT-20261129-009）
	UpLimit          int64 `json:"up_limit"`
	// SEEDCTL-20261205：做种开关与做种期上行总带宽。
	// SeedEnabled=false 时任务下载完成立即断开全部节点，不再对外上传；
	// SeedRateLimit 为做种期间 BT 上行总带宽（KB/s，0=不限速，即时热更）。
	SeedEnabled    bool  `json:"seed_enabled"`
	SeedRateLimit  int64 `json:"seed_rate_limit"`
}

type RPCCfg struct {
	Listen    string `json:"listen"`
	Port      int    `json:"port"`
	TokenAuth bool   `json:"token_auth"`
}

type UICfg struct {
	Language         string `json:"language"`
	Theme            string `json:"theme"`
	TraySpeedometer  bool   `json:"tray_speedometer"`
	// BrowserFallback 仅内测期允许：WebView2 运行时缺失时退回系统浏览器。
	// 正式发布（v1.0）起移除该开关——缺失时只提示安装 WebView2 Runtime。
	BrowserFallback  bool   `json:"browser_fallback"`
}

type UpdateCfg struct {
	Channel      string `json:"channel"`
	AutoCheck    bool   `json:"auto_check"`
	AutoDownload bool   `json:"auto_download"`
	BaseURL      string `json:"base_url"`
}

type NetCfg struct {
	Proxy       string `json:"proxy"`
	ProxyBackup string `json:"proxy_backup"`
	VerifyTLS   bool   `json:"verify_tls"`
	// GD-006（R-20261205-006）浏览器 TLS 指纹：go(默认,原生栈) / chrome / firefox / safari / edge / ios / random
	TLSFingerprint string `json:"tls_fingerprint"`
}

// AccelCfg GD-008（R-20261205-008）GitHub/HuggingFace 镜像加速。
// 仅当任务 URI 命中 github.com / huggingface.co 域名族时生效，其余下载零影响。
type AccelCfg struct {
	Enabled        bool     `json:"enabled"`         // 总开关（默认开，域命中才生效）
	GitHubMirrors  []string `json:"github_mirrors"`  // 自定义镜像（空=内置默认列表）
	HFMirrors      []string `json:"hf_mirrors"`      // 同上（空=内置默认）
	ProbeTimeoutMs int      `json:"probe_timeout_ms"` // 镜像测速单次超时（默认 1500ms）
}

// WebhookCfg R-20261207-004（gopeed 融合批次）：任务终态 Webhook + 下载后脚本。
// URL 空=不做 POST 外呼；OnSuccessCmd/OnErrorCmd 仍无条件生效
// （终审更正配方 2026-12-07：接线无条件 SetNotifier，Notifier 内部按字段判零行为）。
type WebhookCfg struct {
	URL          string `json:"url"`            // 终态 POST 目标（空=禁用 POST 外呼）
	Events       string `json:"events"`         // 触发终态集：all(默认)/success/fail/seed-stop 逗号分隔
	TimeoutMs    int    `json:"timeout_ms"`     // 单次 POST 超时（默认 5000ms）
	Retries      int    `json:"retries"`        // 失败重试次数（默认 3，指数退避）
	OnSuccessCmd string `json:"on_success_cmd"` // 成功后可选本地命令（{{path}}/{{size}} 占位符，白名单校验防注入）
	OnErrorCmd   string `json:"on_error_cmd"`   // 失败后可选本地命令（终审遗留收敛项 R-20261207-008,与 on_success_cmd 同一白名单约束）
}

// Defaults returns the shipped baseline (design §5.2).
func Defaults() *Config {
	return &Config{
		Download: DownloadCfg{Dir: "", MaxConcurrent: 5, MaxConnsPerTask: 32, MinSplitSizeMB: 4, MaxTries: 20, RetryBackoffMaxS: 300, PersistIntervalS: 5, VerifySHA256: true, VerifyBlocks: false, ConflictPolicy: "rename"},
		BT:       BTCfg{ListenPort: 21301, DHTPort: 26701, EnableDHT: true, EnableLPD: true, EnablePEX: true, UPnP: true, SeedRatio: 1.0, SeedTimeMin: 60, TrackerSyncHours: 12, SeedEnabled: true, SeedRateLimit: 0},
		RPC:      RPCCfg{Listen: "127.0.0.1", Port: 16800, TokenAuth: true},
		UI:       UICfg{Language: "auto", Theme: "follow-system", TraySpeedometer: true, BrowserFallback: true}, // 内测默认 true；v1.0 正式版删除 BrowserFallback
		Update:   UpdateCfg{Channel: "stable", AutoCheck: true, AutoDownload: false, BaseURL: "https://api.xdownload.cn"}, // 正式版：启用在线升级（api.xdownload.cn）
		Net:      NetCfg{VerifyTLS: true, TLSFingerprint: "go"},
		IndexHub: IndexHubCfg{Endpoint: ""}, // P8：默认禁用，零行为差异
		Accel:    AccelCfg{Enabled: true, ProbeTimeoutMs: 1500}, // GD-008：默认开，仅 GitHub/HF 域命中生效
		Webhook:  WebhookCfg{Events: "all", TimeoutMs: 5000, Retries: 3}, // R-20261207-004：URL 空=禁用，零行为差异
	}
}

// DataDir resolves config root: portable.flag → exe dir, else %APPDATA%.
func DataDir(exePath string, portable bool) string {
	if portable {
		return filepath.Join(filepath.Dir(exePath), "config")
	}
	if appdata := os.Getenv("APPDATA"); appdata != "" {
		return filepath.Join(appdata, "xdownload")
	}
	return filepath.Join(os.TempDir(), "xdownload")
}

// Load merges user config over defaults.
func Load(path string) (*Config, error) {
	cfg := Defaults()
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, err
	}
	// beta-1 内测修复：容忍 UTF-8 BOM（外部编辑器/PS Set-Content 常写入 BOM，
	// 此前 json.Unmarshal 直接失败 → 静默回退全部默认配置，用户设置无感丢失）。
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		b = b[3:]
	}
	if err := json.Unmarshal(b, cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// Save writes the user config atomically.
func Save(path string, cfg *Config) error {
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
