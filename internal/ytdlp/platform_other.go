//go:build !windows

package ytdlp

import "syscall"

// hideWindowAttr 在非 Windows 平台不需要窗口隐藏（保持零 SysProcAttr）。
func hideWindowAttr() *syscall.SysProcAttr { return nil }
