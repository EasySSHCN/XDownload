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
	// R-20261205-015：视频站解析桥接（外部 yt-dlp 进程，enabled=false 零行为差异）
	Ytdlp YtdlpCfg `json:"ytdlp"`
	// R-20261205-015 ②：HLS 直播录制（仅对"无 #EXT-X-ENDLIST 的直播清单"生效，
	// 点播任务零行为差异）
	HLS HLSCfg `json:"hls"`
}

// IndexHubCfg 自建镜像索引服务客户端配置。
type IndexHubCfg struct {
	Endpoint string `json:"endpoint"` // 空=禁用；形如 https://idx.example.com
}

type DownloadCfg struct {
	Dir              string `json:"dir"`
	CacheDir         string `json:"cache_dir"`
	MaxConcurrent    int    `json:"max_concurrent"`
	MaxConnsPerTask  int    `json:"max_conns_per_task"`
	MinSplitSizeMB   int    `json:"min_split_size_mb"`
	MaxTries         int    `json:"max_tries"`
	RetryBackoffMaxS int    `json:"retry_backoff_max_sec"`
	PersistIntervalS int    `json:"persist_interval_sec"`
	// LIMIT-20261129-009：三级限速下行两级（KB/s，0=不限速，兼容存量配置）
	GlobalDownLimit int64 `json:"global_down_limit"`
	TaskLimit       int64 `json:"task_limit"`
	// P5 INTEGRITY（R-20261129-012 ①②）：设置页-下载节校验开关
	VerifySHA256 bool `json:"verify_sha256"` // 整文件 SHA-256 校验（默认开）
	VerifyBlocks bool `json:"verify_blocks"` // 4MB 分块校验 + 坏块重拉（显式开启）
	// GD-009（R-20261205-009）同名文件冲突策略：rename(默认,追加 (1)) / overwrite(覆盖) / ask(前端询问后传 task 级覆盖)
	ConflictPolicy string `json:"conflict_policy"`
}

// BTCfg BT 子系统配置（默认值见手册 §5.2）。
//
// H-52 现状说明（注释级，无逻辑改动）：TrackerSyncHours **目前没有网络同步
// 消费方**——tracker 列表由 internal/core/bt 的 MergeTrackerSources 从
// "内置列表 + <btDataDir>/trackers/list.txt（人工投放，存在才用）"合并而来，
// 上限 6144、去重保序，启动日志固定打印 tracker-sync=manual(skip) 表示
// "不做联网拉取"。保留该字段是为了配置兼容；真正实现多 CDN 拉取时再作为周期值。
type BTCfg struct {
	ListenPort       int     `json:"listen_port"`
	DHTPort          int     `json:"dht_port"`
	EnableDHT        bool    `json:"enable_dht"`
	EnableLPD        bool    `json:"enable_lpd"`
	EnablePEX        bool    `json:"enable_pex"`
	UPnP             bool    `json:"upnp"`
	SeedRatio        float64 `json:"seed_ratio"`
	SeedTimeMin      int     `json:"seed_time_min"`
	TrackerSyncHours int     `json:"tracker_sync_hours"`
	// UpLimit BT 上行限速（KB/s，0=不限速，LIMIT-20261129-009）
	UpLimit int64 `json:"up_limit"`
	// SEEDCTL-20261205：做种开关与做种期上行总带宽。
	// SeedEnabled=false 时任务下载完成立即断开全部节点，不再对外上传；
	// SeedRateLimit 为做种期间 BT 上行总带宽（KB/s，0=不限速，即时热更）。
	SeedEnabled   bool  `json:"seed_enabled"`
	SeedRateLimit int64 `json:"seed_rate_limit"`
}

type RPCCfg struct {
	Listen    string `json:"listen"`
	Port      int    `json:"port"`
	TokenAuth bool   `json:"token_auth"`
}

type UICfg struct {
	Language        string `json:"language"`
	Theme           string `json:"theme"`
	TraySpeedometer bool   `json:"tray_speedometer"`
	// BrowserFallback 仅内测期允许：WebView2 运行时缺失时退回系统浏览器。
	// 正式发布（v1.0）起移除该开关——缺失时只提示安装 WebView2 Runtime。
	BrowserFallback bool `json:"browser_fallback"`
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
	// GD-13（R-20261205-016）HTTP/3（QUIC）传输开关，默认 false（零行为差异）。
	// 打开后按 Alt-Svc 自协商升级到 h3；UDP 被墙/握手失败时自动回退 h1/h2
	// （降级 TTL 10 分钟，到期重新探测）。注意：h3 路径由 quic-go 自行完成
	// QUIC/TLS 握手，上面的 TLSFingerprint 在该路径不生效。
	HTTP3 bool `json:"http3"`
}

// AccelCfg GD-008（R-20261205-008）GitHub/HuggingFace 镜像加速。
// 仅当任务 URI 命中 github.com / huggingface.co 域名族时生效，其余下载零影响。
type AccelCfg struct {
	Enabled        bool     `json:"enabled"`          // 总开关（默认开，域命中才生效）
	GitHubMirrors  []string `json:"github_mirrors"`   // 自定义镜像（空=内置默认列表）
	HFMirrors      []string `json:"hf_mirrors"`       // 同上（空=内置默认）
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

// YtdlpCfg R-20261205-015：视频站解析桥接（外部 yt-dlp 进程）。
// Enabled=false 时任务创建入口完全不走桥接分支，与引入前零行为差异。
// 解析只产出直链/播放列表，下载仍由本项目分段引擎完成（不引入 FFmpeg）。
type YtdlpCfg struct {
	Enabled          bool   `json:"enabled"`            // 总开关（默认关）
	Binary           string `json:"binary"`             // 显式 yt-dlp 路径（空=内置 tools 目录 → PATH）
	Format           string `json:"format"`             // yt-dlp -f 取值（默认 "b"：最佳单文件）
	Playlist         bool   `json:"playlist"`           // 是否解析播放列表（默认 false=只要单条）
	MaxPlaylistItems int    `json:"max_playlist_items"` // 播放列表最多条目（默认 10，硬上限 50）
	TimeoutSec       int    `json:"timeout_sec"`        // 单次解析超时秒数（默认 30）
	DownloadURL      string `json:"download_url"`       // 一键安装下载地址（yt-dlp.exe）
}

// HLSCfg R-20261205-015 ②：HLS 直播录制开关与上限。
//
// 只在清单判定为直播（缺 #EXT-X-ENDLIST）时生效；点播清单（有 ENDLIST）无论
// 开关如何都走原 Download 路径，零行为差异。
type HLSCfg struct {
	// LiveRecord 是否录制直播流（默认开）。关：直播任务直接报错并保留任务
	// （用户改设置后重试即可），不写任何文件。
	LiveRecord bool `json:"live_record"`
	// LiveMaxMinutes 单次直播录制时长上限（分钟，默认 30；≤0 用默认 30 分钟）。
	LiveMaxMinutes int `json:"live_max_minutes"`
}

// HLSLiveDefaultMaxMinutes 直播录制缺省时长上限（分钟）。
const HLSLiveDefaultMaxMinutes = 30

// DefaultHLSCfg 返回 HLS 段的出厂默认值（Defaults 与调度器兜底共用，
// 避免两处字面量漂移）。
func DefaultHLSCfg() HLSCfg {
	return HLSCfg{LiveRecord: true, LiveMaxMinutes: HLSLiveDefaultMaxMinutes}
}

// Defaults returns the shipped baseline (design §5.2).
func Defaults() *Config {
	return &Config{
		Download: DownloadCfg{Dir: "", MaxConcurrent: 5, MaxConnsPerTask: 32, MinSplitSizeMB: 4, MaxTries: 20, RetryBackoffMaxS: 300, PersistIntervalS: 5, VerifySHA256: true, VerifyBlocks: false, ConflictPolicy: "rename"},
		BT:       BTCfg{ListenPort: 21301, DHTPort: 26701, EnableDHT: true, EnableLPD: true, EnablePEX: true, UPnP: true, SeedRatio: 1.0, SeedTimeMin: 60, TrackerSyncHours: 12, SeedEnabled: true, SeedRateLimit: 0},
		RPC:      RPCCfg{Listen: "127.0.0.1", Port: 16800, TokenAuth: true},
		UI:       UICfg{Language: "auto", Theme: "follow-system", TraySpeedometer: true, BrowserFallback: true},           // 内测默认 true；v1.0 正式版删除 BrowserFallback
		Update:   UpdateCfg{Channel: "stable", AutoCheck: true, AutoDownload: false, BaseURL: "https://api.xdownload.cn"}, // 正式版：启用在线升级（api.xdownload.cn）
		// GD-13（R-20261205-016）：HTTP/3 默认关（零行为差异）。
		Net:      NetCfg{VerifyTLS: true, TLSFingerprint: "go", HTTP3: false},
		IndexHub: IndexHubCfg{Endpoint: ""},                              // P8：默认禁用，零行为差异
		Accel:    AccelCfg{Enabled: true, ProbeTimeoutMs: 1500},          // GD-008：默认开，仅 GitHub/HF 域命中生效
		Webhook:  WebhookCfg{Events: "all", TimeoutMs: 5000, Retries: 3}, // R-20261207-004：URL 空=禁用，零行为差异
		// R-20261205-015：默认关闭（零行为差异）；format "b"=最佳单文件，10 条上限，30s 超时。
		Ytdlp: YtdlpCfg{Enabled: false, Format: "b", Playlist: false, MaxPlaylistItems: 10, TimeoutSec: 30, DownloadURL: "https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp.exe"},
		// R-20261205-015 ②：直播录制默认开（仅 live 清单生效），上限 30 分钟。
		HLS: DefaultHLSCfg(),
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
