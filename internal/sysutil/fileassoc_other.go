//go:build !windows

// 非 Windows 平台桩：注册表文件关联与父控制台接管仅 Windows 有效。
// cmd/XDownload（GOOS 中立）引用本包导出符号，保证安卓/Linux 交叉编译通过。
package sysutil

import "errors"

// RegisterFileAssoc 非 Windows 无注册表，返回显式错误。
func RegisterFileAssoc() error { return errors.New("文件关联仅支持 Windows 平台") }

// UnregisterFileAssoc 非 Windows 无注册表，返回显式错误。
func UnregisterFileAssoc() error { return errors.New("文件关联仅支持 Windows 平台") }

// AttachParentConsole 非 Windows 原生控制台输出，no-op。
func AttachParentConsole() {}
