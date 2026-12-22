package bt

// diag.go —— P0-1「引擎 BT 零拨号」诊断（2026-12-22）。
//
// 背景：真机 bt-final-ch-a-20261222 实证 magnet(x.pe) 任务 180s 元数据超时、
// 设备 netstat 全程零外发 TCP socket，且 logd 压制三方应用 logcat（引擎
// log.Printf 不可观测），当轮完全无法区分「x.pe 未到达引擎 / listen 未建立 /
// dial 未发起 / dial 被拒」四种形态。PC 回环（纯 Go + facade 全链）已实证
// 引擎代码链路正常，差异集中在 so/Android 运行环境——因此给 BT 子系统加
// 落盘诊断：把客户端监听地址、磁力 x.pe 到达情况、anacrolix 内部错误
// （listen/dial/announce）写入 <btDataDir>/bt-diag.log，真机窗用 adb 直接
// pull 即可取证。
//
// 作用域：仅 GOOS=android（移动嵌入 so）自动启用；桌面 main.go 不受影响
// （诊断关闭时 diagf 为空操作，零行为差异）。日志只追加不轮转，单窗体量
// KB 级（anacrolix WRN/ERR + 事件行，无周期心跳刷屏）。

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/anacrolix/torrent"
)

var (
	diagMu     sync.Mutex
	diagFile   *os.File
	diagLogger *slog.Logger
)

// diagEnabled 仅 android so 生效；测试进程（linux/windows darwin）恒 false，
// 保证单测零写盘副作用（除非显式 diagForce=true 注入，见 diag_test.go）。
func diagEnabled() bool { return diagForce || runtime.GOOS == "android" }

// diagForce 测试注入开关：绕过 GOOS 门槛强制打开诊断（仅 *_test.go 使用）。
var diagForce bool

// openDiag 打开（或复用）诊断日志 <dataDir>/bt-diag.log；失败静默（诊断绝不
// 影响 BT 主链路）。多客户端共用同一文件句柄。
func openDiag(dataDir string) {
	if !diagEnabled() || dataDir == "" {
		return
	}
	diagMu.Lock()
	defer diagMu.Unlock()
	if diagFile != nil {
		return
	}
	// BT-LOOP2-20261222（bt-end 窗假阴性复盘）：dataDir 此前可能不存在，
	// os.OpenFile 不能建目录 ⇒ 真机 NewManagerWithUpload 路径静默拿不到 diag，
	// 「bt-diag.log 未生成」曾被误判为 loopback 构造器证据。先建目录。
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dataDir, "bt-diag.log"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	diagFile = f
	diagLogger = slog.New(slog.NewTextHandler(f, &slog.HandlerOptions{Level: slog.LevelDebug}))
	path := f.Name()
	ver := runtime.Version()
	diagMu.Unlock() // diagf 同锁，避免重入死锁（实证坑：同锁二次加锁挂死全测）
	diagf("engine=go/%s bt-diag-open path=%s", ver, path)
	diagMu.Lock()
}

// diagf 写一行诊断事件（诊断关闭或未打开时空操作）。
func diagf(format string, args ...any) {
	diagMu.Lock()
	defer diagMu.Unlock()
	if diagFile == nil {
		return
	}
	fmt.Fprintf(diagFile, "%s %s\n", time.Now().Format("0102-15:04:05.000"),
		fmt.Sprintf(format, args...))
}

// diagSlogger 返回写入诊断文件的 anacrolix client logger（把 listen 失败、
// dial 错误、announce 错误等内部日志落到盘上）；诊断未启用时返回 nil（客户端
// 保持默认 stderr 行为）。
func diagSlogger() *slog.Logger {
	diagMu.Lock()
	defer diagMu.Unlock()
	return diagLogger
}

// applyDiagClientTweaks BT-HS-DIAG-20261222（真机握手失败专项）：diag 态客户端统一
// 挂 slogger + 强制 Debug=true。理由：anacrolix/torrent v1.63 client.go:1043 的
// 「error establishing outgoing connection to %v: %v」——唯一携带握手底层 err
//（mse/EOF/reset/infohash mismatch 等）的日志行——被 `if cl.config.Debug` 门禁；
// 上一轮真机铁证 bt-diag2-20261222/bt-diag.log 只有「error doing protocol handshake
// with header obfuscation true/false」前缀、缺底层 err，正是该门禁所致。
// 诊断未启用时零差异（桌面保持原样）。单测见 diag_test.go。
func applyDiagClientTweaks(cfg *torrent.ClientConfig) {
	if s := diagSlogger(); s != nil {
		cfg.Slogger = s
		cfg.Debug = true
	}
}

// diagCloseSession 进程退出时关闭（Close 幂等，由 Manager.Close 触发）。
func diagClose() {
	diagMu.Lock()
	defer diagMu.Unlock()
	if diagFile != nil {
		_ = diagFile.Close()
		diagFile = nil
		diagLogger = nil
	}
}
