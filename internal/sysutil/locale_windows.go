//go:build windows

package sysutil

import (
	"syscall"
	"unsafe"
)

var procGetUserDefaultLocaleName = syscall.NewLazyDLL("kernel32.dll").NewProc("GetUserDefaultLocaleName")

// LocaleName 返回当前用户默认区域名（如 zh-CN / en-US）。
// 原生 API 调用，不依赖 PowerShell/CIM——设备信息采集需要语言代码时作为兜底，
// 保证即使 CIM 查询被策略拦截或超时，上报里的「系统语言代码」也不为空。
func LocaleName() string {
	buf := make([]uint16, 85) // LOCALE_NAME_MAX_LENGTH
	n, _, _ := procGetUserDefaultLocaleName.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n-1])
}
