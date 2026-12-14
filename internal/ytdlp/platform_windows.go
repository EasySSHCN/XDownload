//go:build windows

package ytdlp

import "syscall"

// hideWindowAttr 让子进程不弹控制台窗口：windowsgui 子系统的引擎没有控制台，
// 裸 CreateProcess 会给 yt-dlp.exe 分配一个新控制台并闪一下黑框。
// CREATE_NO_WINDOW(0x08000000) + HideWindow 双保险。
func hideWindowAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
