// Package fsutil 收敛跨包共用的文件系统删除/文件名加固原语
// （R-20261207-011 加固④⑤，消费者：internal/mcp、internal/core/scheduler、
// cmd/XDownload）。
//
// 单一来源裁定：
//   - Windows 保留设备名判定（此前 cmd/XDownload/extload.go 私有一份
//     windowsReservedNames map，internal/mcp/tools.go 的 validateOut 则完全没有
//     该防线——终审 R-20261207-008 遗留 4：out=NUL 静默丢数据、COM1 写串口）；
//   - 删除路径的有界重试（终审遗留 1：任务 done 后后台 SHA256 校验仍可能
//     持有文件句柄，Windows 下一次性 os.Remove 报 sharing violation）。
//
// 使用约束：有界重试仅允许用于"删除路径"（delete/清理语义），其他 IO
// （读、写、改名）禁止套用——失败语义不同，重试会掩盖真实错误。
package fsutil

import (
	"os"
	"strings"
	"time"
)

// windowsReservedNames Windows 保留设备名（不分大小写；可带扩展名，如 CON.txt）。
// 口径与 cmd/XDownload/extload.go 原私有实现一致（CON/PRN/AUX/NUL/COM1-9/LPT1-9）。
var windowsReservedNames = map[string]bool{
	"con": true, "prn": true, "aux": true, "nul": true,
	"com1": true, "com2": true, "com3": true, "com4": true, "com5": true,
	"com6": true, "com7": true, "com8": true, "com9": true,
	"lpt1": true, "lpt2": true, "lpt3": true, "lpt4": true, "lpt5": true,
	"lpt6": true, "lpt7": true, "lpt8": true, "lpt9": true,
}

// IsWindowsReservedName 判定单个路径元素是否为 Windows 保留设备名（不分大小
// 写；"CON.txt" 形态同样命中——Win32 按首个点之前的主名判定保留性）。
func IsWindowsReservedName(name string) bool {
	base := strings.ToLower(name)
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	return windowsReservedNames[base]
}

// HasWindowsProhibitedTail 判定名字是否以点或空格结尾（Win32 会静默剥离，
// 落盘名与请求名不一致——目录名/文件名都应拒绝）。
func HasWindowsProhibitedTail(name string) bool {
	return strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ")
}

// 删除有界重试参数（终审轮询修法同源口径：5 次尝试、200ms 起步线性递增）。
const (
	boundedRemoveAttempts   = 5
	boundedRemoveBaseDelay  = 200 * time.Millisecond
	boundedRemoveDelayStep  = 200 * time.Millisecond
	boundedRemoveTotalDelay = boundedRemoveBaseDelay*time.Duration(boundedRemoveAttempts-1) +
		boundedRemoveDelayStep*(boundedRemoveAttempts-2)*(boundedRemoveAttempts-1)/2 // ≈2s
)

// RemoveFileBounded 有界重试删除单个文件（仅删除路径语义）：
// 5 次尝试、间隔 200ms 线性递增（200/400/600/800ms），覆盖任务终态后台
// SHA256 校验短暂持句柄的 sharing violation 窗口；os.IsNotExist 立即原样
// 返回（调用方按"已删净"口径处理，不重试）。
//
// 不可重试短路（终审修订）：失败后目标仍在且是目录 → 首次失败即透传。
// os.Remove 仅能删空目录，非空目录（BT 多文件任务的 out 即目录）重试永不
// 成功，此前会白等满 2s 预算才报同一个错。
func RemoveFileBounded(path string) error {
	return removeBounded(os.Remove, path, dirRemoveTerminal)
}

// RemoveAllBounded 有界重试递归删除（仅删除路径语义）：同 RemoveFileBounded
// 的尝试/退避口径，用于任务清理链路的目录删除（HLS 分片临时目录等）。
// 目录本就是合法目标，不设目录短路。
func RemoveAllBounded(path string) error {
	return removeBounded(os.RemoveAll, path, nil)
}

// dirRemoveTerminal 单文件删除的不可重试裁定：失败后目标仍在且是目录。
func dirRemoveTerminal(path string, _ error) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.IsDir()
}

// removeBounded 注入 remove 实现的重试核（测试用同款驱动生产包装）。
// terminal 为 nil 表示除 NotExist 外一律重试；返回 true 表示该错误立即透传。
func removeBounded(remove func(string) error, path string, terminal func(string, error) bool) error {
	var lastErr error
	for attempt := 0; attempt < boundedRemoveAttempts; attempt++ {
		err := remove(path)
		if err == nil {
			return nil
		}
		if os.IsNotExist(err) {
			return err // 已删净：立即透传，不烧重试预算
		}
		if terminal != nil && terminal(path, err) {
			return err // 不可重试：立即透传
		}
		lastErr = err
		if attempt < boundedRemoveAttempts-1 {
			time.Sleep(boundedRemoveBaseDelay + time.Duration(attempt)*boundedRemoveDelayStep)
		}
	}
	return lastErr
}
