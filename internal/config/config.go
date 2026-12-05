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
}

// Defaults returns the shipped baseline (design §5.2).
func Defaults() *Config {
	return &Config{
		Download: DownloadCfg{Dir: "", MaxConcurrent: 5, MaxConnsPerTask: 32, MinSplitSizeMB: 4, MaxTries: 20, RetryBackoffMaxS: 300, PersistIntervalS: 5, VerifySHA256: true, VerifyBlocks: false},
		BT:       BTCfg{ListenPort: 21301, DHTPort: 26701, EnableDHT: true, EnableLPD: true, EnablePEX: true, UPnP: true, SeedRatio: 1.0, SeedTimeMin: 60, TrackerSyncHours: 12, SeedEnabled: true, SeedRateLimit: 0},
		RPC:      RPCCfg{Listen: "127.0.0.1", Port: 16800, TokenAuth: true},
		UI:       UICfg{Language: "auto", Theme: "follow-system", TraySpeedometer: true, BrowserFallback: true}, // 内测默认 true；v1.0 正式版删除 BrowserFallback
		Update:   UpdateCfg{Channel: "stable", AutoCheck: true, AutoDownload: false, BaseURL: "https://api.xdownload.cn"}, // 正式版：启用在线升级（api.xdownload.cn）
		Net:      NetCfg{VerifyTLS: true},
		IndexHub: IndexHubCfg{Endpoint: ""}, // P8：默认禁用，零行为差异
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
