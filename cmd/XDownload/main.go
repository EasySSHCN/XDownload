// XDownload: single-exe multi-protocol downloader (v0.1.0 beta).
// Entry point wires config, scheduler, aria2-compatible RPC, WebUI and tray.
// Platform-specific pieces (single-instance mutex, MessageBox, autolaunch,
// self-update) live in *_windows.go / *_other.go pairs; main.go is GOOS-neutral.
package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/xdownload/xdownload/internal/config"
	"github.com/xdownload/xdownload/internal/core/accel"
	"github.com/xdownload/xdownload/internal/core/bt"
	"github.com/xdownload/xdownload/internal/core/indexhub"
	"github.com/xdownload/xdownload/internal/core/scheduler"
	"github.com/xdownload/xdownload/internal/core/segmenter"
	"github.com/xdownload/xdownload/internal/i18n"
	"github.com/xdownload/xdownload/internal/rpc"
	"github.com/xdownload/xdownload/internal/rpc/client"
	"github.com/xdownload/xdownload/internal/sysutil"
	"github.com/xdownload/xdownload/internal/ui"
	"github.com/xdownload/xdownload/internal/ui/xtheme"
	"github.com/xdownload/xdownload/internal/update"
	"github.com/xdownload/xdownload/internal/uriutil"
	"github.com/xdownload/xdownload/internal/webhook"
	"github.com/xdownload/xdownload/internal/webui"
	"github.com/xdownload/xdownload/internal/ytdlp"
)

// version RV-20261213（复审 F8）：旧默认值硬编码为 "v1.3.1"，早已过期——任何
// 不经 ldflags 注入的构建（本地 go build / go run / 测试）都会把 v1.3.1 报给
// WebUI、更新检查与遥测，用户看到"版本号倒退"。默认改为 "dev"，启动时由
// resolveVersion 按构建元数据（debug.ReadBuildInfo 的模块版本）补全。
// 正式发布仍走 `-ldflags "-X main.version=vX.Y.Z"`：注入值 ≠ dev，原样优先。
var version = "dev"

// resolveVersion 计算生效版本号。优先级：
//  1. ldflags 注入值（不为空且不为 "dev"）——发布链路行为与引入前完全一致；
//  2. 构建元数据里的模块版本（go 1.24+ 从 VCS tag 盖章；模块发布版同源）；
//  3. "dev"（取不到：非模块构建、VCS 无关的 (devel) 伪版本等）。
func resolveVersion(injected string) string {
	if v := strings.TrimSpace(injected); v != "" && v != "dev" {
		return v
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		if v := buildInfoVersion(info.Main.Version); v != "" {
			return v
		}
	}
	return "dev"
}

// buildInfoVersion 规范化构建元数据里的版本串：过滤空值与 (devel)（本地
// 工作树构建的占位值），去掉 "+incompatible"/"+dirty" 这类构建元数据，
// 补齐 "v" 前缀。返回空串表示"元数据不可用"。
func buildInfoVersion(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" || v == "(devel)" {
		return ""
	}
	if i := strings.IndexByte(v, '+'); i > 0 {
		v = v[:i]
	}
	if v == "" {
		return ""
	}
	if !strings.HasPrefix(v, "v") {
		v = "v" + v
	}
	return v
}

func main() {
	// windowsgui 子系统无控制台：全局 panic 落日志，绝不无声消失
	defer func() {
		if r := recover(); r != nil {
			panicToFile(r)
		}
	}()
	mainRun()
}

// panicToFile writes a recovered panic into %APPDATA%\xdownload\xdownload.log.
func panicToFile(r any) {
	dir := appDataDir()
	if dir == "" {
		return
	}
	os.MkdirAll(dir, 0o755)
	f, err := os.OpenFile(filepath.Join(dir, "xdownload.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	buf := make([]byte, 1<<16)
	n := runtime.Stack(buf, true)
	fmt.Fprintf(f, "%s PANIC: %v\n%s\n", time.Now().Format(time.RFC3339), r, buf[:n])
}

func appDataDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(exe), "portable.flag")); err == nil {
		return filepath.Join(filepath.Dir(exe), "config")
	}
	return filepath.Join(os.Getenv("APPDATA"), "xdownload")
}

var gLogFile *os.File

// initLog opens the startup log as the very first step with a fallback
// chain (APPDATA → Temp → exe dir), so a failing launch always leaves a trace.
func initLog(exePath string) {
	candidates := []string{}
	if app := os.Getenv("APPDATA"); app != "" {
		candidates = append(candidates, filepath.Join(app, "xdownload"))
	}
	candidates = append(candidates,
		os.TempDir(),
		filepath.Dir(exePath),
	)
	var errs []string
	for i, dir := range candidates {
		if dir == "" {
			errs = append(errs, fmt.Sprintf("cand%d: empty dir", i))
			continue
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			errs = append(errs, fmt.Sprintf("cand%d mkdir %s: %v", i, dir, err))
			continue
		}
		f, err := os.OpenFile(filepath.Join(dir, "xdownload.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err == nil {
			gLogFile = f
			for _, e := range errs {
				fmt.Fprintln(f, e)
			}
			logf("ENTRY pid=%d exe=%s logPath=%s", os.Getpid(), exePath, filepath.Join(dir, "xdownload.log"))
			return
		}
		errs = append(errs, fmt.Sprintf("cand%d open %s: %v", i, filepath.Join(dir, "xdownload.log"), err))
	}
}

func logf(format string, a ...any) {
	if gLogFile != nil {
		fmt.Fprintf(gLogFile, time.Now().Format(time.RFC3339)+" "+format+"\n", a...)
	}
}

func mainRun() {
	// F8（RV-20261213）：先把版本号定下来——下面所有 logf / WebUI / 更新检查
	// / 遥测都读同一个包级变量，注入值优先（见 resolveVersion）。
	version = resolveVersion(version)
	exePath, _ := os.Executable()
	initLog(exePath)
	defer func() {
		if r := recover(); r != nil {
			buf := make([]byte, 1<<16)
			n := runtime.Stack(buf, true)
			logf("PANIC: %v\n%s", r, buf[:n])
		}
	}()
	headless := flag.Bool("headless", false, "run without tray/webview (server mode)")
	add := flag.String("add", "", "add a download URI and exit into GUI mode")
	dir := flag.String("dir", "", "download directory override")
	port := flag.Int("rpc-port", 0, "RPC listen port override")
	portableFlag := flag.Bool("portable", false, "portable mode (data dir = exe dir config/)")
	rpcToken := flag.String("rpc-token", "", "pre-generated RPC token (desktop shell mode)")
	// H-102：外挂 WebUI 调试口——显式指定时 /ui/ 静态页从该目录读取（改 UI 免重编）；
	// 缺省空串 = 沿用 internal/webui/dist 的 go:embed 内嵌页，默认零行为差异。
	webuiDir := flag.String("webui-dir", "", "serve /ui/ from this directory instead of the embedded UI (debug; dir must contain index.html; empty = embedded, default)")
	// GWSRV-QUOTA-20261203：网关代下空间配额（GB）。0=不限（默认，桌面不受影响）；
	// 网关部署脚本/重启命令显式传入（如 --quota-gb 20）防用户写满服务器磁盘。
	quotaGB := flag.Int("quota-gb", 0, "gateway storage quota in GB (0 = unlimited)")
	_ = quotaGB // XDR2-FIX：编译占位——GWSRV-QUOTA 接线由并发 worker 完成中，flag 保持注册不破坏 --quota-gb 重启命令
	// GWSRV-ADMIN-20261203：官网管理端密钥。空 = 不启用 /admin/* 管理端点（默认）；
	// 网关部署启用 /admin/*，鉴权 X-Admin-Key 头，独立于 --rpc-token。
	// 安全强化 KEY-SRC-20261203：--admin-key flag 同机 ps 可见，生产推荐
	// 环境变量 XDOWNLOAD_ADMIN_KEY 或 <dataDir>/admin.key 文件（flag 保留兼容，
	// 优先级 flag > env > admin.key 文件）。
	adminKey := flag.String("admin-key", "", "admin API key for /admin/* endpoints (empty = disabled; prod: prefer XDOWNLOAD_ADMIN_KEY env or <dataDir>/admin.key file — flag value is visible in the process list)")
	// v1.2.4：原生 WebView2 窗口转正为默认；-browser 仅强制走浏览器（排障用），
	// -window 保留为历史兼容（原生窗口已是默认，该 flag 无副作用）。
	browserMode := flag.Bool("browser", false, "force system-browser UI (diagnostics; native window is the default)")
	windowMode := flag.Bool("window", false, "legacy no-op: native window is already the default")
	cfgFile := flag.String("config", "", "config file path")
	showVer := flag.Bool("version", false, "print version")
	applyUpdate := flag.String("apply-update", "", "内部升级器：新 exe 路径")
	applyTarget := flag.String("apply-target", "", "内部升级器：被替换的旧 exe 路径")
	applyPid := flag.Int("apply-pid", 0, "内部升级器：旧进程 PID")
	cliRegisterFlags() // R-20261205-005/013：CLI 子命令族与文件关联 flag（见 cli.go）
	flag.Parse()

	// 升级自替换模式：等旧进程退出 → 换文件 → 重启新版
	if *applyUpdate != "" {
		if err := update.RunApplyUpdate(*applyUpdate, *applyTarget, *applyPid); err != nil {
			fmt.Fprintf(os.Stderr, "apply-update failed: %v\n", err)
			os.Exit(1)
		}
		return
	}
	logf("flags parsed: headless=%v add=%q dir=%q port=%d browser=%v window(legacy)=%v", *headless, *add, *dir, *port, *browserMode, *windowMode)

	if *showVer {
		fmt.Println(version)
		return
	}

	// R-20261205-005/013：CLI 子命令（add/tasks/task/pause/start/remove/wait/probe）
	// 与文件关联参数分派。CLI 模式不进入 GUI/headless，经 RPC 控制运行中实例。
	if cliRun() {
		return
	}

	// R-20261129-001 真单进程便携版：exe 文件名含 "portable" 即便携模式
	// （单文件分发没有 portable.flag，用文件名兜底判定）。
	exeBase := strings.ToLower(filepath.Base(exePath))
	portable := hasFile(filepath.Dir(exePath), "portable.flag") || *portableFlag ||
		strings.Contains(exeBase, "portable")

	dataDir := config.DataDir(exePath, portable)
	os.MkdirAll(dataDir, 0o755)
	// 旧 Tauri 壳布局迁移：老数据在 <exe目录>\core\config，新单进程在 <exe目录>\config。
	migrateLegacyCoreData(filepath.Dir(exePath), dataDir)
	logf("dataDir=%s", dataDir)

	// KEY-SRC-20261203 admin key 三级读取（防 ps 泄露）：
	//   1) --admin-key flag（保留兼容；同机 ps 可见，生产不推荐）
	//   2) 环境变量 XDOWNLOAD_ADMIN_KEY（systemd EnvironmentFile 推荐）
	//   3) <dataDir>/admin.key 文件（首行去空白；建议 0600）
	// 下游 admin 端点接线统一用 adminKeyResolved，不再直接解引用 *adminKey。
	adminKeyResolved := strings.TrimSpace(*adminKey)
	if adminKeyResolved == "" {
		if v := strings.TrimSpace(os.Getenv("XDOWNLOAD_ADMIN_KEY")); v != "" {
			adminKeyResolved = v
			logf("admin key source: env XDOWNLOAD_ADMIN_KEY (flag not passed; ps-safe)")
		}
	}
	if adminKeyResolved == "" {
		if b, err := os.ReadFile(filepath.Join(dataDir, "admin.key")); err == nil {
			if v := strings.TrimSpace(string(b)); v != "" {
				adminKeyResolved = v
				logf("admin key source: %s (flag not passed; ps-safe)", filepath.Join(dataDir, "admin.key"))
			}
		}
	}
	cfgPath := *cfgFile
	if cfgPath == "" {
		cfgPath = filepath.Join(dataDir, "config.json")
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config load: %v\n", err)
	}
	if *port > 0 {
		cfg.RPC.Port = *port
	}
	// v1.2.6 P0：browser fallback 一票否决——原生 WebView2 是唯一 UI，
	// 旧配置里的 browser_fallback=true 一律覆盖为 false，绝不静默弹浏览器。
	if cfg.UI.BrowserFallback {
		cfg.UI.BrowserFallback = false
		logf("browser_fallback overridden to false (v1.2.6)")
	}
	if *dir != "" {
		os.MkdirAll(*dir, 0o755)
	}
	// 初始主题落盘，供桌面壳即时应用标题栏
	os.WriteFile(filepath.Join(dataDir, "ui-theme.txt"), []byte(cfg.UI.Theme), 0o644)

	// i18n: auto-detect from OS locale, allow external packs.
	if cfg.UI.Language == "auto" {
		locale := os.Getenv("LANG")
		if locale == "" {
			locale = os.Getenv("LC_ALL")
		}
		i18n.Set(i18n.Detect(locale))
	} else {
		i18n.Set(cfg.UI.Language)
	}
	i18n.LoadExternal(filepath.Join(dataDir, "locales"))

	cacheDir := cfg.Download.CacheDir
	if cacheDir != "" {
		os.MkdirAll(cacheDir, 0o755)
	}
	// GD-006（R-20261205-006）：TLS 指纹配置注入引擎（net.tls_fingerprint/net.verify_tls，默认 go=原生零变化）
	segmenter.SetNetConfig(cfg.Net)
	// GD-008（R-20261205-008）：GitHub/HF 镜像加速配置快照（域命中才生效，未接线时同源默认值）
	accel.ApplyAll(cfg)
	sched, err := scheduler.NewWithCfg(dataDir, cfg.Download.MaxConcurrent, &cfg.BT, cacheDir)
	if err != nil {
		fatal("scheduler: %v", err)
	}
	// F1 闭环（RV-20261213）：持久层启动期异常必须进主日志。此前 load 全链
	// 不可解析（降级为"任务全空"）与写盘失败只在 persist 内部记日志，用户报
	// "任务全丢/进度不保存"时主日志无任何痕迹。固定一行机读标记：
	//   persist-degraded=<bool> lastErr=<nil|错误原文>
	// 正常场景恒为 persist-degraded=false lastErr=<nil>，可用 grep 判异常。
	{
		degraded, perr := sched.PersistHealth()
		logf("persist-degraded=%v lastErr=%v", degraded, perr)
	}
	// LIMIT-20261129-009：启动即注入三级限速下行两级（KB/s，0=不限速）
	sched.ApplyLimits(cfg.Download.GlobalDownLimit, cfg.Download.TaskLimit)
	// P5 INTEGRITY（R-20261129-012 ①）：校验开关（整文件默认开 / 分块显式开）
	sched.SetVerifyConfig(cfg.Download.VerifySHA256, cfg.Download.VerifyBlocks)
	// P8 IDXHUB（R-20261129-014）：镜像索引服务客户端（endpoint 空=禁用）
	sched.SetIndexHub(indexhub.New(cfg.IndexHub.Endpoint))
	// R-20261207-008 ③（终审更正配方）：任务终态通知无条件注入——Notifier 内部
	// URL 空判零行为（Notify 的 POST 段自身 no-op），按 URL!="" 门控会让"只配
	// on_success_cmd/on_error_cmd 不配 URL"的下载后脚本永不执行。
	sched.SetNotifier(webhook.New(cfg.Webhook))
	sched.SetHLSConfig(cfg.HLS) // R-20261205-015 ②：HLS 直播录制开关/上限（默认录制开、30 分钟）
	// BT/磁力子系统（桌面模式启用；失败不阻断 HTTP 引擎）
	btDataDir := dataDir
	if cacheDir != "" {
		btDataDir = cacheDir
	}
	var btMgr *bt.Manager
	if cfg.BT.EnableDHT {
		if m, btErr := bt.NewManagerWithUpload(filepath.Join(btDataDir, "bt"), cfg.BT.ListenPort, cfg.BT.UpLimit, cfg.BT.UPnP); btErr == nil {
			btMgr = m
			m.SetSeedRateLimit(cfg.BT.SeedRateLimit) // SEEDCTL-20261205：做种期上行总带宽初值
			sched.BT = btMgr
			logf("bt subsystem enabled (listen %d)", cfg.BT.ListenPort)
		} else {
			logf("bt subsystem disabled: %v", btErr)
		}
	}
	if err != nil {
		fatal("scheduler: %v", err)
	}
	defer sched.Shutdown()

	// R-20261207-011 加固⑧：--add 单实例转发早退裁决与扩展装载时序收敛到
	// addEarlyAndExt——短命 CLI 进程（转发成功/单实例调用任务收敛）在扩展
	// 装载点之前退出，免编译全部扩展（此前 loadExtensions 位于 --add 早退
	// 之前，goja 引擎编译对每次双击接管都是纯开销）。
	if addEarlyAndExt(sched, *add, *dir, dataDir, logf, cliTryConnect, loadExtensions) {
		return
	}

	// R-20261212-006 token 单源化：portable(<exe>\config) 与非 portable(%APPDATA%) 共用同一 token，
	// 显式 --rpc-token 亦回写两份；启动固定打印 token-source=（机器判据：grep "token-source="）。
	tokenInfo := config.LoadOrCreateToken(dataDir, *rpcToken, logf)
	token := tokenInfo.Token
	logf("token-source=%s", tokenInfo.Source)
	logf("token-file=%s token-prefix=%s...", tokenInfo.File, tokenPrefix4(token))
	// 控制台/服务日志同样给出该行（headless 部署按 stdout 采集时可见）。
	fmt.Fprintf(os.Stderr, "token-source=%s\n", tokenInfo.Source)
	stage := func(msg string) { logf("%s", msg) }
	stage("startup: config+i18n+scheduler ok, token ready")

	// 单实例：命名互斥体（不依赖端口状态）。
	// Windows 由 Local\XDownload.SingleInstance 互斥体判定；其它目标为 no-op
	// （Android 由 Kotlin 壳保证一进程一引擎，端口扫描兜底）。
	releaseInstance, existed := acquireSingleInstance()
	if existed { // ERROR_ALREADY_EXISTS → 已有实例
		stage("single-instance: existing instance detected, waking its WebUI")
		for p := cfg.RPC.Port; p < cfg.RPC.Port+10; p++ {
			u := fmt.Sprintf("http://%s:%d/ui/", cfg.RPC.Listen, p)
			if r, err := http.Get(u + "?probe=1"); err == nil {
				r.Body.Close()
				// AUTH-READ：对端开启读鉴权时无 token 探测会得 401——同样证明引擎存活
				if r.StatusCode == 200 || r.StatusCode == 401 {
					// WAKE-FIX-20261129：优先原生唤醒——FindWindow 找到已有实例的
					// XDHostWnd 原生窗口，切前台+还原（最小化状态也恢复）。原生窗口
					// 找不到时才按 browser fallback 配置处理。
					if h := ui.FindXDHostWindow(); h != 0 {
						ui.NativeWakeWindow(h)
						time.Sleep(300 * time.Millisecond)
						return
					}
					if cfg.UI.BrowserFallback {
						openBrowser(u + "?token=" + token)
						time.Sleep(500 * time.Millisecond)
						return
					}
					guiFatal("XDownload 已有实例正在运行，已激活其窗口。\n若未见窗口，请检查任务栏。")
				}
			}
		}
		guiFatal("XDownload 已有实例在运行，但其 WebUI 端口不可达；请从任务管理器结束旧进程后重试。")
	}
	defer releaseInstance()

	// 启动动画已移除（v1.2.8）：主窗口直接显示（记忆位置全尺寸，深色底→UI）

	if cfg.Download.Dir != "" {
		sched.DirOverride = cfg.Download.Dir
	}
	// GWDIR-20261202：--dir flag 从"仅建目录"升级为接管默认下载目录（flag 优先于
	// 配置）：网关部署 systemd ProtectSystem=strict 下以 --dir <安装目录>/downloads
	// 保证下载落持久目录，而不是 /tmp/xdownload 等易失路径。
	if *dir != "" {
		sched.DirOverride = *dir
	}
	rpcSrv := rpc.New(sched, token)
	// R-20261212-006：把 token 来源带给 RPC 层，401 响应体/日志可直接自证来源。
	rpcSrv.TokenSource = tokenInfo.Source
	rpcSrv.TokenFile = tokenInfo.File
	rpc.LogfAuth = func(f string, a ...any) { logf(f, a...) }
	// R-20261205-015：视频站解析桥接（外部 yt-dlp 进程）。
	// Opts 回调每次重新读 cfg（SaveConfig 后 *cfg 已更新）→ 设置页保存的
	// enabled/binary/format/playlist/超时立即生效，无需热更代码或重启引擎；
	// enabled=false（出厂默认）时 rpc.tryYtdlp 首行即返回 handled=false，零行为差异。
	rpcSrv.Ytdlp = ytdlp.New(dataDir, func() ytdlp.Options {
		return ytdlp.Options{
			Enabled:          cfg.Ytdlp.Enabled,
			Binary:           cfg.Ytdlp.Binary,
			Format:           cfg.Ytdlp.Format,
			Playlist:         cfg.Ytdlp.Playlist,
			MaxPlaylistItems: cfg.Ytdlp.MaxPlaylistItems,
			TimeoutSec:       cfg.Ytdlp.TimeoutSec,
			DownloadURL:      cfg.Ytdlp.DownloadURL,
		}
	}, func(f string, a ...any) { logf(f, a...) })
	// AUTH-READ-20261202：显式传入 --rpc-token（桌面壳/Android 壳/网关部署）时，
	// 读接口与 /ui/ 静态页同样要求 token；桌面壳 WebUI URL 本就带 ?token=
	// （desktop/src-tauri/src/main.rs:110），行为不变。仅隐式自动生成 token
	// （无 --rpc-token）的场景保持"只鉴权写接口"的旧行为。
	if *rpcToken != "" {
		rpcSrv.AuthRead = true
		webui.SetAuthToken(token)
	}
	// GWSRV-QUOTA-20261203：--quota-gb > 0 时开启配额（网关部署；桌面默认 0=不限）。
	// QuotaDir 与 DownloadsDir hook 同源（cfg.Download.Dir || dataDir/downloads）——
	// 即 getInfo.downloadDir / WebUI addUri 显式 dir 的真实数据目录；
	// --dir 仅影响无显式 dir 任务的调度器默认（sched.DirOverride），不参与配额统计。
	dlQuotaDir := cfg.Download.Dir
	if dlQuotaDir == "" {
		dlQuotaDir = filepath.Join(dataDir, "downloads")
	}
	if *quotaGB > 0 {
		rpcSrv.QuotaBytes = int64(*quotaGB) << 30
		rpcSrv.QuotaDir = dlQuotaDir
		logf("quota enabled: %dGB on %s", *quotaGB, dlQuotaDir)
	}
	// FILEDL-20261203（A 段）：文件回传路径解析——仅接受已登记任务的产物路径。
	// 单文件 HTTP 任务（Out 非空）返回 Dir+Out；BT 等多文件任务明确拒绝。
	rpcSrv.TaskFile = func(gid string) (string, error) {
		t := sched.Get(gid)
		if t == nil {
			return "", fmt.Errorf("task not found")
		}
		if t.State != scheduler.StateDone {
			return "", fmt.Errorf("task not finished (state=%s)", string(t.State))
		}
		if t.Out == "" {
			return "", fmt.Errorf("multi-file task download-back not supported")
		}
		p := filepath.Join(t.Dir, t.Out)
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			return "", fmt.Errorf("file missing on server")
		}
		return p, nil
	}
	// GWSRV-ADMIN-20261203：pause 开关状态（引擎重启保持：dataDir/admin-state.json）
	adminState := struct {
		Paused bool `json:"paused"`
	}{}
	adminStatePath := filepath.Join(dataDir, "admin-state.json")
	if b, err := os.ReadFile(adminStatePath); err == nil {
		_ = json.Unmarshal(b, &adminState)
	}
	saveAdminState := func() {
		if b, err := json.Marshal(adminState); err == nil {
			_ = os.WriteFile(adminStatePath, b, 0o600)
		}
	}
	_ = saveAdminState // XDR2-FIX：编译占位——GWSRV-ADMIN 接线进行中
	rpcSrv.GatewayPaused = func() bool { return adminState.Paused }
	// 桌面/宿主注入：目录选择、路径打开、主题持久化（WebUI 任意模式可用）
	rpcSrv.DownloadsDir = func() string {
		d := cfg.Download.Dir
		if d == "" {
			d = filepath.Join(dataDir, "downloads")
		}
		// GWSRV-BROWSE-20261203：确保返回目录真实存在——WebUI 浏览对话框以
		// getInfo.downloadDir 为默认起点，os.ReadDir 对不存在目录会失败并
		// 回退根视图（网关部署首次使用时 config/downloads 尚未创建）。
		os.MkdirAll(d, 0o755)
		return d
	}
	rpcSrv.GetUiTheme = func() string { return cfg.UI.Theme }
	rpcSrv.SetUiTheme = func(theme string) error {
		if theme != "light" && theme != "dark" && theme != "follow-system" {
			return fmt.Errorf("invalid theme %q", theme)
		}
		cfg.UI.Theme = theme
		if err := config.Save(cfgPath, cfg); err != nil {
			return err
		}
		// 即时通知通道：桌面壳监听此文件应用原生标题栏主题
		os.WriteFile(filepath.Join(dataDir, "ui-theme.txt"), []byte(theme), 0o644)
		// v1.2.5：原生窗口宿主底色同步跟随主题切换
		go ui.SetHostTheme(theme)
		logf("ui theme set: %s", theme)
		return nil
	}
	rpcSrv.OpenPath = func(path string) error {
		p := filepath.FromSlash(strings.ReplaceAll(path, "\\", "/"))
		// 目标不存在（如任务 0% 文件尚未落盘）→ 回退到所在目录并确保其存在
		if _, err := os.Stat(p); err != nil {
			p = filepath.Dir(p)
			if err2 := os.MkdirAll(p, 0o755); err2 != nil {
				return err2
			}
		}
		// 目标是文件则打开其所在目录
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			p = filepath.Dir(p)
		}
		return exec.Command("explorer", p).Start()
	}
	rpcSrv.BrowseDir = nil // 目录选择器由桌面壳本地端点(16801)提供（带窗口归属，置顶）

	// ---- 在线升级（v1.0）：检查/下载/验签/自替换 ----
	// 自替换仅 Windows 支持（替换运行中的 exe）；Android 引擎位于 nativeLibraryDir
	// （APK 管理、只读），升级走 APK 安装，引擎内置升级器整体短路。
	update.DownloaderImpl = httpDownloader{}
	um := update.NewManager(version, cfg.Update.BaseURL, cfg.Update.Channel, dataDir)
	rpcSrv.CheckUpdate = func() (map[string]any, bool, error) {
		if !selfUpdateSupported() {
			return nil, false, nil
		}
		m, has, err := um.CheckNow()
		if err != nil {
			return nil, false, err
		}
		if !has || m == nil {
			return nil, false, nil
		}
		return map[string]any{
			"version": m.Version, "releaseDate": m.ReleaseDate,
			"notes": m.Notes, "minSupported": m.MinSupported,
			// P0-SEC-20261203：强制升级线命中标记，WebUI 据此锁定使用并强推升级
			"blocked":       um.BlockedReason() != "",
			"blockedReason": um.BlockedReason(),
		}, true, nil
	}
	rpcSrv.UpdateNow = func() (string, error) {
		if !selfUpdateSupported() {
			return "", fmt.Errorf("self-update is not supported on %s", runtime.GOOS)
		}
		// R-20261129-001 单进程布局：升级目标就是当前运行中的 portable exe 本体。
		// 兼容旧推导（壳 exe 在安装根），便携单文件场景直接用 exePath。
		targetExe := exePath
		um.ShellExe = targetExe
		um.ShellPid = os.Getpid()
		res, err := um.ApplyNow(func() {
			// 暂停全部运行中任务并落盘位图
			for _, t := range sched.List(nil) {
				_ = sched.Pause(t.ID)
			}
		})
		if err == nil && um.LastUpdateFile != "" {
			// 下载校验完成：用独立批处理完成「杀进程→换包→重启」（批处理独立于进程存活）
			newExe := um.LastUpdateFile
			bat := "@echo off\r\n" +
				"taskkill /F /IM \"" + filepath.Base(targetExe) + "\" >nul 2>&1\r\n" +
				"taskkill /F /IM xdownload.exe >nul 2>&1\r\n" +
				"taskkill /F /IM xdownload-core.exe >nul 2>&1\r\n" +
				"timeout /t 2 /nobreak >nul\r\n" +
				"copy /y \"" + newExe + "\" \"" + targetExe + "\" >nul\r\n" +
				"del \"" + newExe + "\" >nul 2>&1\r\n" +
				"start \"\" \"" + targetExe + "\"\r\n"
			batPath := filepath.Join(dataDir, "apply-update.bat")
			if werr := os.WriteFile(batPath, []byte(bat), 0o644); werr == nil {
				cmd := exec.Command("cmd", "/C", batPath)
				sysutil.HideConsoleWindow(cmd)
				if serr := cmd.Start(); serr == nil {
					logf("updater: apply batch launched, exiting for swap")
					go func() {
						time.Sleep(1500 * time.Millisecond)
						os.Exit(0)
					}()
				} else {
					return "", serr
				}
			}
		}
		return res, err
	}
	// UPDPROG-20261209：升级实时进度快照（横幅进度条数据源）。
	// updateNow 是同步 RPC——下载期间请求挂起，进度只能走独立轮询通道。
	rpcSrv.UpdateProgress = func() any {
		return um.ProgressSnapshot()
	}
	rpcSrv.Extra = func() map[string]any {
		// 只读缓存，不做网络调用（后台定时检查负责刷新缓存）
		has, ver := um.Available()
		// 缓存路径实际生效目录（配置为空时 = dataDir\db），供设置页显示完整默认路径
		cacheResolved := cacheDir
		if cacheResolved == "" {
			cacheResolved = filepath.Join(dataDir, "db")
		}
		extra := map[string]any{"appVersion": version, "updateAvailable": has, "updateVersion": ver,
			"cacheDir": cacheResolved}
		// P6 NATP（R-20261129-013）：设置-BT 页连接状态（直连/受限/未知）
		if btMgr != nil {
			ns := btMgr.NATStatus()
			extra["natStatus"] = string(ns.NAT)
			extra["natMapped"] = ns.Mapped
			extra["natExternalPort"] = ns.MappedPort
		}
		return extra
	} // 反馈：官网 PHP 加密信封通道（admin 后台使用反馈页直接可见）；失败时本地暂存兜底
	rpcSrv.SendFeedback = func(contact, fbType, body string) error {
		plain := map[string]any{
			"type":       fbType,
			"contact":    contact,
			"content":    body,
			"appVersion": version,
			// R-FBK-SYSINFO-20261203：反馈附带设备信息（官网后台「计算机与网络信息」折叠块数据源）
			// 复用遥测同一采集器 sysInfoFields（sync.Once 缓存，启动 5s 遥测已预热，此处零开销）；
			// Android/非 Windows 目标 CIM 采集失败留空，基础五项（版本/OS/架构/语言/客户端类型）恒有值。
			// 服务端 submit.php 白名单收纳：≤24 项、键≤24 字符、值≤300 字符。
			"systemInfo": sysInfoFields(version),
		}
		if err := fbPost("/api/feedback/submit.php", plain); err != nil {
			// 本地暂存兜底（不丢失）
			entry := fmt.Sprintf(`{"time":%q,"contact":%q,"type":%q,"body":%q,"ver":%q}`+"\n",
				time.Now().Format(time.RFC3339), contact, fbType, body, version)
			f, ferr := os.OpenFile(filepath.Join(dataDir, "feedback.json"),
				os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
			if ferr == nil {
				f.WriteString(entry)
				f.Close()
			}
			return err
		}
		return nil
	}
	rpcSrv.SendTelemetry = func() {
		cid := loadClientID()
		starts := fmt.Sprint(loadStartCount(dataDir))
		fields := sysInfoFields(strings.TrimPrefix(version, "v"))
		fields["启动次数"] = starts
		plain := map[string]any{
			"kind":   "stats",
			"anonId": cid,
			"fields": fields,
		}
		if err := fbPost("/api/stats/report.php", plain); err != nil {
			logf("telemetry failed: %v", err)
			return
		}
		logf("telemetry sent (cid %s)", cid)
	}
	// 每次启动 5s 后上报一次设备信息（匿名 cid）
	go func() {
		time.Sleep(5 * time.Second)
		rpcSrv.SendTelemetry()
	}()
	// 24h 自动检查（启动 10s 后首查）
	go func() {
		time.Sleep(10 * time.Second)
		for {
			if cfg.Update.AutoCheck {
				if _, has, err := um.CheckNow(); err == nil && has {
					logf("update available: " + um.LastVersion())
				}
			}
			time.Sleep(24 * time.Hour)
		}
	}()

	// 遥测/反馈需要的客户端 ID（稳定化）
	const cidFile = "client-id"
	if b, err := os.ReadFile(filepath.Join(dataDir, cidFile)); err == nil && len(b) > 0 {
		_ = b
	} else {
		nb := make([]byte, 16)
		rand.Read(nb)
		os.WriteFile(filepath.Join(dataDir, cidFile), []byte(hex.EncodeToString(nb)), 0o644)
	}
	loadClientID = func() string {
		b, err := os.ReadFile(filepath.Join(dataDir, cidFile))
		if err != nil {
			return "unknown"
		}
		return string(b)
	}

	addr := ""
	for p := cfg.RPC.Port; p < cfg.RPC.Port+10; p++ {
		addr = fmt.Sprintf("%s:%d", cfg.RPC.Listen, p)
		err := rpcSrv.Listen(addr)
		stage("listen " + addr + " err=" + fmt.Sprint(err))
		if err == nil {
			break
		}
		addr = ""
	}
	if addr == "" {
		// 已有实例在跑 → 唤醒其 WebUI（v1.2.6：仅显式 fallback 时弹浏览器）
		for p := cfg.RPC.Port; p < cfg.RPC.Port+10; p++ {
			u := fmt.Sprintf("http://%s:%d/ui/", cfg.RPC.Listen, p)
			if r, err := http.Get(u + "?probe=1"); err == nil {
				r.Body.Close()
				// AUTH-READ：对端开启读鉴权时无 token 探测会得 401——同样证明引擎存活
				if r.StatusCode == 200 || r.StatusCode == 401 {
					if cfg.UI.BrowserFallback {
						openBrowser(u + "?token=" + token)
						time.Sleep(500 * time.Millisecond)
						return
					}
					guiFatal("XDownload 已有实例正在运行，已激活其窗口。\n若未见窗口，请检查任务栏。")
				}
			}
		}
		guiFatal(fmt.Sprintf("RPC 端口 %d-%d 全部被占用，且未发现可连接的 XDownload 实例。", cfg.RPC.Port, cfg.RPC.Port+9))
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/jsonrpc", rpcSrv.HandleHTTP)
	mux.HandleFunc("/rpc", rpcSrv.HandleHTTP)
	// FILEDL-20261203（A 段）：网关代下文件回传 —— GET /file?taskId=<gid>。
	// 鉴权复用 webui.Authorized（?token= / xd_token cookie）；http.ServeContent 原生
	// 提供 Range 断点续传与 Content-Length。路径仅来自已登记任务（TaskFile hook），
	// 无任意路径遍历面；任务不存在/未完成/文件缺失 → 404 JSON。
	mux.HandleFunc("/file", func(w http.ResponseWriter, r *http.Request) {
		if !webui.Authorized(r) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":"unauthorized: missing or invalid RPC token"}`))
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Access-Control-Allow-Origin", "https://xdownload.cn")
		gid := r.URL.Query().Get("taskId")
		writeFileErr := func(code int, msg string) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(code)
			fmt.Fprintf(w, `{"error":%q}`, msg)
		}
		if gid == "" {
			writeFileErr(http.StatusNotFound, "missing taskId")
			return
		}
		if rpcSrv.TaskFile == nil {
			writeFileErr(http.StatusNotFound, "file download-back unavailable")
			return
		}
		path, err := rpcSrv.TaskFile(gid)
		if err != nil {
			writeFileErr(http.StatusNotFound, err.Error())
			return
		}
		f, err := os.Open(path)
		if err != nil {
			writeFileErr(http.StatusNotFound, "file missing on server")
			return
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || st.IsDir() {
			writeFileErr(http.StatusNotFound, "file missing on server")
			return
		}
		name := filepath.Base(path)
		// ASCII 回退 + RFC 5987 filename*（中文文件名在鸿蒙/浏览器下载框正确显示）
		w.Header().Set("Content-Disposition",
			`attachment; filename="`+strings.Map(func(rn rune) rune {
				if rn < 0x20 || rn > 0x7e || rn == '"' || rn == '\\' {
					return '_'
				}
				return rn
			}, name)+`"; filename*=UTF-8''`+url.PathEscape(name))
		http.ServeContent(w, r, name, st.ModTime(), f)
	})
	// GWSRV-ADMIN-20261203：官网管理端点（--admin-key 启用；X-Admin-Key 鉴权 +
	// 固定 CORS 白名单 xdownload.cn，管理台静态页跨域直调）。
	// GET  /admin/status  → 配额/磁盘/任务计数/版本
	// POST /admin/quota   {"quotaGb":20}      → 运行时改配额
	// POST /admin/pause   {"paused":true}     → 拒绝新 addUri（现有任务继续；重启保持）
	// POST /admin/cleanup {"keepActive":true} → 删除全部终态任务及其已下载文件
	if adminKeyResolved != "" {
		writeAdminJSON := func(w http.ResponseWriter, code int, v any) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(code)
			_ = json.NewEncoder(w).Encode(v)
		}
		readAdminBody := func(r *http.Request, v any) bool {
			b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
			return err == nil && len(b) > 0 && json.Unmarshal(b, v) == nil
		}
		dlSize := func() int64 {
			// 统计目录以 rpcSrv.QuotaDir 为准（与配额检查同一数据源）；未启用配额时
			// 退回 dlQuotaDir 仅作观测。QuotaDir 与 DownloadsDir hook 同源（真实数据目录）。
			dir := rpcSrv.QuotaDir
			if dir == "" {
				dir = dlQuotaDir
			}
			var n int64
			_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					if info, e2 := d.Info(); e2 == nil {
						n += info.Size()
					}
				}
				return nil
			})
			return n
		}
		mux.HandleFunc("/admin/", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Access-Control-Allow-Origin", "https://xdownload.cn")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type,X-Admin-Key")
			w.Header().Set("Access-Control-Allow-Methods", "GET,POST,OPTIONS")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			if r.Header.Get("X-Admin-Key") != adminKeyResolved {
				writeAdminJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized: bad X-Admin-Key"})
				return
			}
			switch {
			case r.URL.Path == "/admin/status" && r.Method == http.MethodGet:
				tasks := sched.List(nil)
				total, active, done := 0, 0, 0
				for _, t := range tasks {
					total++
					switch t.State {
					case scheduler.StateRunning, scheduler.StateProbing:
						active++
					case scheduler.StateDone:
						done++
					}
				}
				used := dlSize()
				var free uint64
				free, _ = rpc.DiskFree(dlQuotaDir)
				writeAdminJSON(w, http.StatusOK, map[string]any{
					"usedBytes": used, "quotaBytes": rpcSrv.QuotaBytes,
					"diskFreeBytes": free, "paused": adminState.Paused,
					"tasks":         map[string]any{"total": total, "active": active, "done": done},
					"engineVersion": version,
				})
			case r.URL.Path == "/admin/quota" && r.Method == http.MethodPost:
				var body struct {
					QuotaGb int64 `json:"quotaGb"`
				}
				if !readAdminBody(r, &body) || body.QuotaGb < 0 {
					writeAdminJSON(w, http.StatusBadRequest, map[string]any{"error": "body must be {\"quotaGb\":N>=0}"})
					return
				}
				if body.QuotaGb == 0 {
					rpcSrv.QuotaBytes = 0
				} else {
					rpcSrv.QuotaBytes = body.QuotaGb << 30
				}
				logf("admin: quota set to %dGB", body.QuotaGb)
				writeAdminJSON(w, http.StatusOK, map[string]any{"ok": true, "quotaBytes": rpcSrv.QuotaBytes})
			case r.URL.Path == "/admin/pause" && r.Method == http.MethodPost:
				var body struct {
					Paused bool `json:"paused"`
				}
				if !readAdminBody(r, &body) {
					writeAdminJSON(w, http.StatusBadRequest, map[string]any{"error": "body must be {\"paused\":bool}"})
					return
				}
				adminState.Paused = body.Paused
				saveAdminState()
				logf("admin: paused=%v", adminState.Paused)
				writeAdminJSON(w, http.StatusOK, map[string]any{"ok": true, "paused": adminState.Paused})
			case r.URL.Path == "/admin/cleanup" && r.Method == http.MethodPost:
				// 语义固定：删除全部终态（done/error）任务及其已下载文件，保留进行中
				// （keepActive 字段接受但恒按 true 执行——进行中任务绝不清除）。
				removed, freed := 0, int64(0)
				for _, t := range sched.List(nil) {
					if t.State != scheduler.StateDone && t.State != scheduler.StateError {
						continue
					}
					if t.Out != "" {
						p := filepath.Join(t.Dir, t.Out)
						if st, err := os.Stat(p); err == nil && !st.IsDir() {
							freed += st.Size()
							if err := os.Remove(p); err != nil {
								freed -= st.Size()
							}
						}
					}
					if err := sched.Remove(t.ID); err == nil {
						removed++
					}
				}
				logf("admin: cleanup removed=%d freed=%d", removed, freed)
				writeAdminJSON(w, http.StatusOK, map[string]any{"ok": true, "removedTasks": removed, "freedBytes": freed})
			default:
				writeAdminJSON(w, http.StatusNotFound, map[string]any{"error": "unknown admin endpoint"})
			}
		})
	}
	rpcSrv.ServeWS(mux)
	// 皮肤包目录 + /ui/theme.css 注入端点
	themesDir := filepath.Join(dataDir, "themes")
	os.MkdirAll(themesDir, 0o755)
	webui.SetThemesDir(themesDir)
	// NATIVE-TB-20261129：标题栏三键/拖拽确定性通道——页面 fetch 本端点直接驱动
	// 原生窗口操作（与 WebView2 桥接时序完全解耦；仅接受 127.0.0.1 同源请求）。
	mux.HandleFunc("/native-titlebar", func(w http.ResponseWriter, r *http.Request) {
		// AUTH-READ：同源端点一并纳入 token 门禁（页面首载已由 ?token= 下发
		// xd_token cookie，fetch 默认 same-origin 携带 cookie，桌面/Android 无回归）；
		// 否则经 nginx 公网暴露时 action=close 可被匿名触发关闭引擎。
		if !webui.Authorized(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		action := r.URL.Query().Get("action")
		host := ""
		if h := r.Header.Get("X-Real-Hop"); h != "" {
			host = h
		}
		_ = host
		hwnd := ui.CurrentNativeHwnd()
		if hwnd == 0 {
			http.Error(w, "no native window", http.StatusConflict)
			return
		}
		switch action {
		case "minimize":
			ui.NativeMinimize(hwnd)
		case "toggle":
			ui.NativeToggleMaximize(hwnd)
			time.Sleep(80 * time.Millisecond)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"zoomed":%t}`, ui.NativeIsZoomed(hwnd))
			return
		case "close":
			// 异步执行：先应答再退出，避免连接被掐
			logf("native-titlebar close action received")
			go func() { time.Sleep(150 * time.Millisecond); gracefulExit(rpcSrv, sched) }()
		case "drag":
			ui.NativeDrag(hwnd)
		case "":
			// 启动查询：返回当前最大化状态（供 JS 同步还原图标）
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"zoomed":%t}`, ui.NativeIsZoomed(hwnd))
			return
		default:
			http.Error(w, "bad action", http.StatusBadRequest)
			return
		}
		w.Write([]byte("ok"))
	})
	mux.HandleFunc("/ui/theme.css", func(w http.ResponseWriter, r *http.Request) {
		if !webui.Authorized(r) { // AUTH-READ：与 /ui/ 静态页同一 token 门禁
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if b := webui.ThemeCSS(); len(b) > 0 {
			w.Write(b)
			return
		}
		// 无皮肤包时下发内置主题变量（页面旧版组件依赖 --p/--t/--m/--s/--bg/--r/--a）
		theme := strings.TrimSpace(readUiTheme(dataDir))
		if theme == "" {
			theme = "dark"
		}
		var base string
		if theme == "light" {
			base = `:root,:root[data-theme=light]{--bg:#f6f7f9;--s:#ffffff;--t:#1c1e21;--m:#6b7280;--p:#2563eb;--r:#dc2626;--a:#16a34a;}`
		} else {
			base = `:root,:root[data-theme=dark],:root[data-theme=follow-system]{--bg:#0f1115;--s:#171a20;--t:#e5e7eb;--m:#9ca3af;--p:#4f8cff;--r:#ef4444;--a:#22c55e;}`
		}
		fmt.Fprint(w, base)
	})
	rpcSrv.ListThemes = func() []string { return webui.ListThemes(themesDir) }

	// XDR2-DEDUP：/file 路由已由 FILEDL（A 段）演进版在上方统一注册（TaskFile hook +
	// RFC 5987 + CORS），此处不再重复注册（ServeMux 重复注册会 panic）。

	rpcSrv.ActivateTheme = func(name string) error {
		// H-75/H-76：激活名一并纳入 .xtheme 的 id 白名单校验（"default" = 内置、不注入）。
		// 否则 active.txt 里可写入 "../../x"，被 webui.ThemeCSS 的 filepath.Join 拼成越界路径。
		if name != "default" && !xtheme.IsValidID(name) {
			return fmt.Errorf("invalid theme name %q (want [a-z0-9-]{2,32} or \"default\")", name)
		}
		return os.WriteFile(filepath.Join(themesDir, "active.txt"), []byte(name), 0o644)
	}

	// H-76：.xtheme 皮肤包安装/卸载入口（RPC: xdownload.installTheme / xdownload.removeTheme）。
	// 解析、校验、解包、原子落位都在 internal/ui/xtheme 内完成（不执行包内任何内容）。
	rpcSrv.InstallTheme = func(zipPath string, force bool) (*xtheme.Theme, error) {
		th, err := xtheme.InstallWith(zipPath, dataDir, version, xtheme.InstallOptions{Force: force})
		if err != nil {
			logf("xtheme install failed path=%q force=%v: %v", zipPath, force, err)
			return nil, err
		}
		logf("xtheme installed id=%s version=%s minAppVersion=%s tokens=%d assets=%d warnings=%d",
			th.ID, th.Version, th.MinAppVersion, len(th.Tokens), len(th.Assets), len(th.Warnings))
		for _, w := range th.Warnings {
			logf("xtheme warning: %s", w)
		}
		return th, nil
	}
	rpcSrv.RemoveTheme = func(id string) error {
		if err := xtheme.Remove(dataDir, id); err != nil {
			logf("xtheme remove failed id=%q: %v", id, err)
			return err
		}
		logf("xtheme removed id=%s", id)
		return nil
	}

	// 设置页 hooks：配置读写 + 开机自启动（注册表 HKCU Run）
	rpcSrv.GetConfig = func() map[string]any {
		b, _ := json.Marshal(cfg)
		var m map[string]any
		json.Unmarshal(b, &m)
		m["autolaunch"] = autoLaunchEnabled()
		return m
	}
	rpcSrv.SaveConfig = func(patch map[string]any) error {
		if v, ok := patch["autolaunch"]; ok {
			if b, ok2 := v.(bool); ok2 {
				if err := setAutoLaunch(b, exePath); err != nil {
					return err
				}
			}
			delete(patch, "autolaunch")
		}
		// 深合并：patch 覆盖现有 cfg
		cur, _ := json.Marshal(cfg)
		var cm map[string]any
		json.Unmarshal(cur, &cm)
		mergeJSON(cm, patch)
		merged, _ := json.Marshal(cm)
		var newCfg config.Config
		if err := json.Unmarshal(merged, &newCfg); err != nil {
			return err
		}
		*cfg = newCfg
		// LIMIT-20261129-009：限速值热更（下行两级 + BT 上行）
		sched.ApplyLimits(cfg.Download.GlobalDownLimit, cfg.Download.TaskLimit)
		// P5 INTEGRITY（R-20261129-012 ①）：校验开关热更
		sched.SetVerifyConfig(cfg.Download.VerifySHA256, cfg.Download.VerifyBlocks)
		// P8 IDXHUB（R-20261129-014）：endpoint 热更
		sched.SetIndexHub(indexhub.New(cfg.IndexHub.Endpoint))
		// R-20261207-008 ③：webhook 配置热更（无条件注入，与启动路径同配方）
		sched.SetNotifier(webhook.New(cfg.Webhook))
		sched.SetHLSConfig(cfg.HLS) // R-20261205-015 ②：HLS 直播录制开关/上限（默认录制开、30 分钟）
		// SEEDCTL-20261205：做种开关 + 做种期上行总带宽热更
		sched.SetSeedEnabled(cfg.BT.SeedEnabled)
		if btMgr != nil {
			btMgr.SetUploadRate(cfg.BT.UpLimit)
			btMgr.SetSeedRateLimit(cfg.BT.SeedRateLimit)
		}
		// GD-006（R-20261205-006）：TLS 指纹热更（进程级默认 + 调度器现役 client 双更新）
		segmenter.SetNetConfig(cfg.Net)
		sched.SetNetClient(cfg.Net)
		// GD-008（R-20261205-008）：镜像加速热更
		accel.ApplyAll(cfg)
		return config.Save(cfgPath, cfg)
	}
	rpcSrv.SetAutoLaunch = func(on bool) error { return setAutoLaunch(on, exePath) }
	// GD-009（R-20261205-009）：同名文件冲突策略全局默认值注入（未传 xd-conflict 时的全局策略）
	rpcSrv.ConflictPolicy = func() string { return cfg.Download.ConflictPolicy }
	// SC-20261128：设置页「添加桌面/快捷启动栏快捷方式」——WScript.Shell COM 建 .lnk
	rpcSrv.CreateShortcut = func(kind string) error {
		return createShortcut(kind, exePath, dataDir)
	}
	// H-102：--webui-dir 外挂 WebUI 调试口。显式指定时 /ui/ 从该目录读（改 UI 免重编）；
	// 未指定时仍走 internal/webui/dist 的 go:embed，默认零行为差异。
	// 目录非法/不存在在此直接 fatal，不静默回落到内嵌页。
	if *webuiDir != "" {
		if err := webui.SetExternalDir(*webuiDir); err != nil {
			fatal("--webui-dir: %v", err)
		}
		logf("webui-dir override active: %s (H-102, embedded UI bypassed)", webui.ExternalDir())
		fmt.Printf("webui-dir override active: %s\n", webui.ExternalDir())
	}
	mux.Handle("/ui/", http.StripPrefix("/ui/", webui.Handler()))

	if *headless {
		// 托盘功能已取消（v0.2-beta）；桌面壳负责窗口与标题栏主题
		fmt.Printf("XDownload %s headless: RPC+WebUI on http://%s/ (token %s... len=%d)\n", version, addr, tokenPrefix4(token), len(token))
		logf("headless ready: RPC+WebUI on http://%s/ (token %s... len=%d)", addr, tokenPrefix4(token), len(token))
		rpcSrv.ServeMux(mux)
		return
	}

	// GUI 模式无控制台，输出写日志文件
	logf("ready: WebUI http://%s/ui/ (token %s... len=%d; 完整 token 见 dataDir\\rpc.token 或启动参数)", addr, tokenPrefix4(token), len(token))

	stage("ready: serving + tray launching, WebUI http://" + addr + "/ui/")
	// SEC-20261213（复审②尾巴）：uiURL 含完整 token（URL 参数），仅用于"启动浏览器/
	// 托盘菜单打开页面"这一瞬间的进程间传递，不写日志文件；但它会进浏览器历史/最近
	// 打开记录等持久化面——若未来改为写文件/剪贴板/命令行拼接，必须改回
	// tokenPrefix4+len 口径，或改为从 dataDir\rpc.token 读取（等价于文件传递）。
	uiURL := fmt.Sprintf("http://%s/ui/?token=%s", addr, token)
	go func() {
		if err := rpcSrv.ServeMux(mux); err != nil {
			logf("serve: %v", err)
		}
	}()
	launchUI := func(from string) {
		// WebView2 的 COM 单元约束：创建窗口与消息泵必须在同一 OS 线程。
		// goroutine 会在 OS 线程间漂移，因此整个生命周期锁在专用线程上。
		done := make(chan struct{})
		go func() {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			defer close(done)
			defer func() { // 原生窗口路径任何 panic 都落日志，绝不无声消失
				if r := recover(); r != nil {
					logf("PANIC in webview goroutine: %v\n%s", r, debug.Stack())
				}
			}()
			var run func()
			var ok bool
			if !*browserMode {
				run, _, ok = ui.OpenWebView(ui.WebViewOptions{
					Title: "XDownload " + version, URL: uiURL,
					DataPath: filepath.Join(dataDir, "webview2"),
					Width:    1120, Height: 720,
					Theme: cfg.UI.Theme,
				})
			}
			if !ok {
				logf("webview2 unavailable (%s): %v", from, ui.LastWebViewError)
				// WebView2 运行时缺失：内测期兜底浏览器；正式版只提示安装运行时。
				if cfg.UI.BrowserFallback {
					logf("webview2 runtime unavailable (%s) → beta fallback to browser", from)
					if err := openBrowser(uiURL); err != nil {
						logf("openBrowser: %v", err)
					}
					return
				}
				logf("webview2 runtime unavailable (%s) → showing install guidance", from)
				guiError("XDownload 需要 Microsoft Edge WebView2 运行时才能显示界面。\n\n" +
					"请访问以下页面下载并安装 \"常青独立安装程序\"，然后重新打开 XDownload：\n" +
					"https://developer.microsoft.com/microsoft-edge/webview2/")
				return
			}
			logf("webview2 native window opened (%s)", from)
			run() // 同一线程上泵消息；窗口关闭（自绘 ✕ / 红叉 / Alt+F4）→ 返回
			logf("webview2 window closed — graceful exit (close = quit, v1.2.5)")
			gracefulExit(rpcSrv, sched)
		}()
		<-done
	}
	// v1.2.5：托盘图标在 Win11 默认折叠进隐藏区（用户不可见）→ 整体短路：
	// 不再创建托盘、不再跑 tooltip ticker，关闭=唯一退出语义。
	// 原生窗口模式：窗口关闭即 gracefulExit（launchUI 内部完成）；
	// 浏览器兜底模式：进程保持服务（旧语义），仅能经任务管理器结束。
	ui.LogfUI = func(f string, a ...any) { logf(f, a...) }
	// RPCPANIC-20261202：RPC handler panic 栈落盘（详见 rpc.LogfPanic 注释）
	rpc.LogfPanic = func(f string, a ...any) { logf(f, a...) }
	// 先起主窗口（v1.2.5 托盘已短路）
	launchUI("startup")
	<-make(chan struct{}) // 仅浏览器兜底路径会到达此处
}

// gracefulExit v1.2.5：关闭=全进程优雅退出唯一语义。
// 停 RPC → 停调度器（暂停任务位图落盘/flush）→ 日志留痕 → 进程退出。
// 互斥体随进程退出自动释放；16800 端口随 rpcSrv.Close 释放。
func gracefulExit(rpcSrv *rpc.Server, sched *scheduler.Scheduler) {
	// 窗口大小/位置记忆：所有退出路径统一保存（✕ 按钮/graceful/信号）
	ui.SaveWindowBoundsNow()
	logf("graceful exit: bounds saved")
	logf("graceful exit: closing rpc + scheduler")
	rpcSrv.Close()
	logf("graceful exit: rpc closed, shutting scheduler")
	sched.Shutdown()
	logf("graceful exit: done")
	os.Exit(0)
}

// scQuote PowerShell 单引号字符串转义（' → ”）
func scQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// createShortcut 创建 Windows 快捷方式（SC-20261128）。
// kind=desktop → 桌面\XDownload.lnk；kind=quicklaunch → 快捷启动栏
// (%APPDATA%\Microsoft\Internet Explorer\Quick Launch)\XDownload.lnk。
// 用 WScript.Shell COM（经临时 ps1 + 隐藏窗口执行），失败返回错误供 UI 提示。
func createShortcut(kind, exePath, dataDir string) error {
	exePath = filepath.Clean(exePath)
	exeDir := filepath.Dir(exePath)
	var targetDirExpr string
	pinTaskbar := false
	switch kind {
	case "desktop":
		targetDirExpr = "[Environment]::GetFolderPath('Desktop')"
	case "quicklaunch":
		// SC-20261128-011：快捷启动栏升级为「固定到任务栏」（User Pinned\TaskBar，
		// 经 InvokeVerb('taskbarpin')），失败回退经典 Quick Launch 目录。
		pinTaskbar = true
		targetDirExpr = "[Environment]::GetFolderPath('ApplicationData') + '\\Microsoft\\Internet Explorer\\Quick Launch'"
	default:
		return fmt.Errorf("unknown shortcut kind %q", kind)
	}
	ps := `
$dir = ` + targetDirExpr + `
if ([string]::IsNullOrEmpty($dir) -or -not (Test-Path $dir)) { New-Item -ItemType Directory -Path $dir -Force | Out-Null }
$ws = New-Object -ComObject WScript.Shell
$lnk = $ws.CreateShortcut((Join-Path $dir 'XDownload.lnk'))
$lnk.TargetPath = ` + scQuote(exePath) + `
$lnk.WorkingDirectory = ` + scQuote(exeDir) + `
$lnk.IconLocation = ` + scQuote(exePath+",0") + `
$lnk.Description = 'XDownload'
$lnk.Save()
if (Test-Path (Join-Path $dir 'XDownload.lnk')) { exit 0 } else { exit 2 }
`
	if pinTaskbar {
		ps = `
$pinDir = [Environment]::GetFolderPath('ApplicationData') + '\Microsoft\Internet Explorer\Quick Launch\User Pinned\TaskBar'
$tmp = Join-Path $env:TEMP ('XDownload-pin-' + [guid]::NewGuid().ToString('N') + '.lnk')
$ws = New-Object -ComObject WScript.Shell
$lnk = $ws.CreateShortcut($tmp)
$lnk.TargetPath = ` + scQuote(exePath) + `
$lnk.WorkingDirectory = ` + scQuote(exeDir) + `
$lnk.IconLocation = ` + scQuote(exePath+",0") + `
$lnk.Description = 'XDownload'
$lnk.Save()
$sh = New-Object -ComObject Shell.Application
$item = $sh.Namespace((Split-Path $tmp)).ParseName((Split-Path $tmp -Leaf))
if ($item) {
  # 中文/英文系统动词名不同：按名称匹配「固定到任务栏 / Pin to taskbar」再执行
  foreach ($v in $item.Verbs()) {
    $n = ($v.Name -replace '&','')
    if ($n -match '固定到\s*任务栏|固定.*任务栏|Pin.*task|任务栏') { try { $v.DoIt(); Start-Sleep -Milliseconds 800 } catch {}; break }
  }
}
if (-not (Test-Path (Join-Path $pinDir 'XDownload.lnk'))) {
  # 任务栏固定失败（资源管理器未运行/策略限制）→ 回退经典 Quick Launch 目录
  $dir = [Environment]::GetFolderPath('ApplicationData') + '\Microsoft\Internet Explorer\Quick Launch'
  if (-not (Test-Path $dir)) { New-Item -ItemType Directory -Path $dir -Force | Out-Null }
  $l2 = $ws.CreateShortcut((Join-Path $dir 'XDownload.lnk'))
  $l2.TargetPath = ` + scQuote(exePath) + `
  $l2.WorkingDirectory = ` + scQuote(exeDir) + `
  $l2.IconLocation = ` + scQuote(exePath+",0") + `
  $l2.Description = 'XDownload'
  $l2.Save()
}
Remove-Item $tmp -Force -ErrorAction SilentlyContinue
exit 0
`
	}
	psPath := filepath.Join(dataDir, "mk-shortcut.ps1")
	if err := os.WriteFile(psPath, []byte(ps), 0o600); err != nil {
		return err
	}
	defer os.Remove(psPath)
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", psPath)
	sysutil.HideConsoleWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("创建快捷方式失败: %v %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// tokenPrefix4 返回 token 前 4 位（日志定位用，不泄露完整 token）。
// R-20261212-006：token 解析/落盘唯一实现点在 internal/config/token.go（LoadOrCreateToken），
// 本文件不再自带第二套读写逻辑（此前两形态各写一份是 -32600 的真因）。
func tokenPrefix4(s string) string {
	if len(s) <= 4 {
		return s
	}
	return s[:4]
}

func hasFile(dir, name string) bool {
	_, err := os.Stat(filepath.Join(dir, name))
	return err == nil
}

func splitLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

// isSingleInstanceCall reports whether this process should exit after the
// add finishes (no prior instance owned the RPC port).
func isSingleInstanceCall() bool {
	return false
}

// addEarlyAndExt —— --add 单实例转发早退裁决 + 扩展启动装载（R-20261207-011
// 加固⑧时序收敛，两步 MUST 同序：先裁决、后装载）。
//
// 返回 true = 进程应立即退出：
//   - 已有运行实例且转发成功：主实例接管任务，本进程即退（短命 CLI 进程，
//     不装载扩展——goja 引擎编译对每次双击接管都是纯开销）；
//   - 单实例调用（双击 .torrent/.m3u8 独立启动）：本进程下载至任务收敛后
//     退出，同样不装载扩展。
//
// 返回 false = 继续完整常驻启动（GUI/headless 服务模式，或 --add 直连无
// 实例的常驻形态），此时装载扩展——对常驻路径与旧序完全一致（GD-09 修复
// 沿用：本地 .torrent/.m3u8 参数先经 uriutil.NormalizeAddURI 规范化为
// file:// URI，已有实例经 RPC 转发）。tryConnect/loadExt 注入便于单测
// （生产传 cliTryConnect/loadExtensions）。
func addEarlyAndExt(sched *scheduler.Scheduler, add, dir, dataDir string,
	logf func(string, ...any),
	tryConnect func() *client.Client,
	loadExt func(string, func(string, ...any)) int) bool {

	if add != "" {
		uris := splitLines(add)
		for i := range uris {
			uris[i] = uriutil.NormalizeAddURI(uris[i])
		}
		if tryConnect != nil {
			if c := tryConnect(); c != nil {
				if _, ferr := c.AddUri(uris, dir, ""); ferr == nil {
					return true // 转发成功：主实例接管，本进程即退（扩展装载被跳过）
				}
			}
		}
		// H-04b：AddURIMulti 返回本次建成的全部任务——一个 metalink 文档含多个
		// `<file>` 时展开成多个独立任务（本地 .meta4/.metalink 路径同样在此展开）。
		// 非 metalink 输入恒为 1 个任务，与引入前逐行一致（含 Start 顺序）。
		tasks, aerr := sched.AddURIMulti(uris, dir, "", scheduler.TaskOpts{})
		if aerr != nil {
			fatal("add: %v", aerr)
		}
		for _, t := range tasks {
			sched.Start(t.ID)
		}
		if isSingleInstanceCall() {
			// invoked standalone: keep running until every expanded task settles
			for {
				alive := false
				for _, nt := range tasks {
					switch sched.Get(nt.ID).State {
					case scheduler.StateRunning, scheduler.StateProbing:
						alive = true
					}
				}
				if !alive {
					break
				}
				time.Sleep(500 * time.Millisecond)
			}
			return true
		}
	}
	// R-20261207-008 ③：扩展启动装载（加固⑧后仅常驻启动路径触达；扫描
	// <dataDir>/extensions/，author/name 白名单校验防路径穿越；单个扩展失败
	// 只记日志，不阻断启动）。
	if n := loadExt(dataDir, logf); n > 0 {
		logf("ext: 启动加载扩展 %d 个", n)
	}
	return false
}

// openBrowser opens the URL in the default browser; errors are returned for logging.
func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}

func humanSize(n int64) string {
	const k = 1024
	switch {
	case n >= k*k*k:
		return fmt.Sprintf("%.2f GB", float64(n)/(k*k*k))
	case n >= k*k:
		return fmt.Sprintf("%.2f MB", float64(n)/(k*k))
	case n >= k:
		return fmt.Sprintf("%.2f KB", float64(n)/k)
	}
	return fmt.Sprintf("%d B", n)
}

func fatal(f string, a ...any) {
	fmt.Fprintf(os.Stderr, f+"\n", a...)
	os.Exit(1)
}

// guiError / guiFatal: 平台相关（Windows = Win32 MessageBox；其它目标 = stderr），
// 见 platform_windows.go / platform_other.go。

var _ = json.Marshal
var _ = net.IP{}

// readUiTheme 读取当前 UI 主题（ui-theme.txt；缺省 dark）
func readUiTheme(dataDir string) string {
	b, err := os.ReadFile(filepath.Join(dataDir, "ui-theme.txt"))
	if err != nil {
		return ""
	}
	return string(b)
}

// loadStartCount 读取累计启动次数（start-count.txt；无则从 1 开始并写回）
func loadStartCount(dataDir string) int64 {
	p := filepath.Join(dataDir, "start-count.txt")
	if b, err := os.ReadFile(p); err == nil {
		if n, err2 := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err2 == nil {
			n++
			_ = os.WriteFile(p, []byte(strconv.FormatInt(n, 10)), 0o644)
			return n
		}
	}
	_ = os.WriteFile(p, []byte("1"), 0o644)
	return 1
}

// migrateLegacyCoreData R-20261129-001：旧 Tauri 壳双进程布局的便携数据
// 位于 <exe目录>\core\config；单进程便携版数据目录是 <exe目录>\config。
// 首次以新形态启动且新目录无 config.json 时，把旧数据整体迁移过来
// （配置/令牌/任务库/下载/遥测 ID 等），保证升级不丢任务。
func migrateLegacyCoreData(exeDir, dataDir string) {
	legacy := filepath.Join(exeDir, "core", "config")
	if legacy == dataDir {
		return
	}
	if _, err := os.Stat(filepath.Join(legacy, "config.json")); err != nil {
		return // 无旧数据或未迁移目标不存在
	}
	if _, err := os.Stat(filepath.Join(dataDir, "config.json")); err == nil {
		return // 新目录已有配置，跳过（避免覆盖新数据）
	}
	entries, err := os.ReadDir(legacy)
	if err != nil {
		return
	}
	for _, e := range entries {
		src := filepath.Join(legacy, e.Name())
		dst := filepath.Join(dataDir, e.Name())
		if _, err := os.Lstat(dst); err == nil {
			continue // 已存在不覆盖
		}
		if err := os.Rename(src, dst); err != nil {
			// 跨卷等情况回退为复制
			copyTree(src, dst)
		}
	}
	logf("legacy core/config data migrated to %s", dataDir)
}

// copyTree 递归复制文件/目录（迁移回退路径）。
func copyTree(src, dst string) {
	st, err := os.Stat(src)
	if err != nil {
		return
	}
	if st.IsDir() {
		os.MkdirAll(dst, 0o755)
		es, err := os.ReadDir(src)
		if err != nil {
			return
		}
		for _, e := range es {
			copyTree(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name()))
		}
		return
	}
	b, err := os.ReadFile(src)
	if err != nil {
		return
	}
	os.MkdirAll(filepath.Dir(dst), 0o755)
	os.WriteFile(dst, b, st.Mode().Perm())
}
