//go:build windows

// fileassoc_windows.go —— R-20261205-013 文件关联（HKCU 注册表，无需管理员）。
//
// 注册形态（对照 docs/GhostDownloader改进参考清单.md G-09）：
//   HKCU\Software\Classes\XDownload.torrent / XDownload.m3u8   ← ProgId
//       默认值 = 文件类型描述；DefaultIcon = 当前 exe；shell\open\command =
//       "当前exe路径" --add "%1"（双击文件 → 传给运行实例建任务）。
//   HKCU\Software\Classes\.torrent / .m3u8 默认值 → XDownload ProgId（双击接管）。
//
// 跨 worker 契约：rpc.go（gd-hls 独占）的 xd.fileassoc.register /
// xd.fileassoc.unregister 方法对应本文件导出的 RegisterFileAssoc /
// UnregisterFileAssoc —— 函数签名保持稳定，勿改语义。
//
// 本文件同时承载 CLI 输出支撑 AttachParentConsole（windowsgui 子系统无控制台，
// 从交互式控制台启动 CLI 时接管父控制台；收敛在本文件以遵守批次文件边界契约）。
package sysutil

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

// 关联键常量（ProgId 命名带 XDownload 前缀，天然归属本程序）。
const (
	assocProgIDTorrent = "XDownload.torrent"
	assocProgIDM3U8    = "XDownload.m3u8"
	assocDescTorrent   = "XDownload BT 种子文件"
	assocDescM3U8      = "XDownload HLS/M3U8 清单文件"
)

// RegisterFileAssoc 幂等注册 .torrent / .m3u8 文件关联：
//   - ProgId 三键（描述 / DefaultIcon / shell\open\command）始终覆写为当前 exe
//     路径 —— exe 移动后重新注册即整体指向新路径，不留旧路径残留；
//   - 扩展名默认值覆写为 XDownload ProgId（即双击接管语义）；
//   - 重复执行产生完全相同的注册表值（幂等）。
// HKCU 级写入，无需管理员权限。
func RegisterFileAssoc() error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("解析当前 exe 路径失败: %w", err)
	}
	exe = filepath.Clean(exe)
	command := fmt.Sprintf(`"%s" --add "%%1"`, exe) // 双击文件 → 参数 %1 交运行实例
	icon := fmt.Sprintf(`"%s",0`, exe)
	for _, a := range []struct{ progID, desc, ext string }{
		{assocProgIDTorrent, assocDescTorrent, ".torrent"},
		{assocProgIDM3U8, assocDescM3U8, ".m3u8"},
	} {
		if err := setAssocValue(`Software\Classes\`+a.progID, a.desc); err != nil {
			return err
		}
		if err := setAssocValue(`Software\Classes\`+a.progID+`\DefaultIcon`, icon); err != nil {
			return err
		}
		if err := setAssocValue(`Software\Classes\`+a.progID+`\shell\open\command`, command); err != nil {
			return err
		}
		// 扩展名默认值 → ProgId（双击接管）
		if err := setAssocValue(`Software\Classes\`+a.ext, a.progID); err != nil {
			return err
		}
	}
	return nil
}

// UnregisterFileAssoc 幂等清理注册的文件关联：
//   - 删除两个 XDownload ProgId 键树（含 DefaultIcon / shell 子键）；
//   - 扩展名默认值仅在仍指向 XDownload ProgId 时清除 —— 用户此后改绑其他
//     程序的场景不误删他人关联；
//   - 键不存在视为清理成功（幂等，可重复执行）。
func UnregisterFileAssoc() error {
	var firstErr error
	for _, progID := range []string{assocProgIDTorrent, assocProgIDM3U8} {
		if err := deleteKeyTree(registry.CURRENT_USER, `Software\Classes\`+progID); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	for _, e := range []struct{ ext, progID string }{
		{".torrent", assocProgIDTorrent},
		{".m3u8", assocProgIDM3U8},
	} {
		k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Classes\`+e.ext, registry.QUERY_VALUE|registry.SET_VALUE)
		if err != nil {
			continue // 无扩展名键 → 幂等成功
		}
		if cur, _, err := k.GetStringValue(""); err == nil && cur == e.progID {
			_ = k.DeleteValue("")
		}
		k.Close()
	}
	return firstErr
}

// setAssocValue 建/开 HKCU 键并覆写默认值（幂等写入）。
func setAssocValue(path, value string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("写注册表 %s: %w", path, err)
	}
	defer k.Close()
	if err := k.SetStringValue("", value); err != nil {
		return fmt.Errorf("写注册表默认值 %s: %w", path, err)
	}
	return nil
}

// deleteKeyTree 递归删除注册表键（registry.DeleteKey 不删带子键的键）。
// 目标不存在视为成功（幂等）。
func deleteKeyTree(root registry.Key, path string) error {
	k, err := registry.OpenKey(root, path, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) || errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
			return nil
		}
		return fmt.Errorf("打开注册表 %s: %w", path, err)
	}
	sub, err := k.ReadSubKeyNames(-1)
	k.Close()
	if err != nil {
		return fmt.Errorf("枚举子键 %s: %w", path, err)
	}
	for _, s := range sub {
		if err := deleteKeyTree(root, path+`\`+s); err != nil {
			return err
		}
	}
	if err := registry.DeleteKey(root, path); err != nil {
		if errors.Is(err, registry.ErrNotExist) || errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
			return nil
		}
		return fmt.Errorf("删除注册表 %s: %w", path, err)
	}
	return nil
}

// ---- CLI 输出支撑（windowsgui 子系统无控制台）----

const (
	attachParentProcess = ^uint32(0) // ATTACH_PARENT_PROCESS = (DWORD)-1
	stdOutputHandle     = ^uint32(0) // STD_OUTPUT_HANDLE
)

var (
	kernel32          = syscall.NewLazyDLL("kernel32.dll")
	procAttachConsole = kernel32.NewProc("AttachConsole")
	procGetStdHandle  = kernel32.NewProc("GetStdHandle")
	procCreateFileW   = kernel32.NewProc("CreateFileW")
)

// AttachParentConsole 让 -H=windowsgui 构建的 CLI 子命令输出可见：
//   - stdout 已有效（pwsh/CI 管道、文件重定向）→ 原样保留，绝不干扰捕获；
//   - 无控制台（交互式控制台直启）→ AttachConsole(父进程) + 重开 CONOUT$
//     绑定 os.Stdout/os.Stderr；
//   - 拿不到父控制台（计划任务/服务启动）→ 静默丢弃输出，不影响退出码。
func AttachParentConsole() {
	if h, _, _ := procGetStdHandle.Call(uintptr(stdOutputHandle)); h != 0 && h != ^uintptr(0) {
		return // 已有有效 stdout（重定向/管道）
	}
	if r, _, _ := procAttachConsole.Call(uintptr(attachParentProcess)); r == 0 {
		return // 接管父控制台失败
	}
	p, err := syscall.UTF16PtrFromString("CONOUT$")
	if err != nil {
		return
	}
	h, _, callErr := procCreateFileW.Call(uintptr(unsafe.Pointer(p)),
		uintptr(syscall.GENERIC_WRITE),
		uintptr(syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE),
		0, uintptr(syscall.OPEN_EXISTING), 0, 0)
	if h == ^uintptr(0) || callErr != nil {
		_ = callErr // CreateFileW 失败：LazyProc 已把 errno 置为非零，保持静默
		return
	}
	f := os.NewFile(h, "CONOUT$")
	os.Stdout = f
	os.Stderr = f
}
