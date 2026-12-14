package main

// 设备统计信息采集（对齐 EasySSH stats 字段白名单）：
// 软件版本/操作系统/系统架构/CPU/内存/磁盘容量/显卡/系统语言代码/客户端类型
// 采集方式：单次 PowerShell CIM 批量查询（约 1-2 秒），sync.Once 缓存。

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/xdownload/xdownload/internal/sysutil"
)

var (
	sysOnce    sync.Once
	sysFields  map[string]string
	sysLoaded  bool
	sysLoadErr error
)

func collectSysInfo() {
	const ps = `$ErrorActionPreference='SilentlyContinue'
[Console]::OutputEncoding=[System.Text.Encoding]::UTF8
$c=(Get-CimInstance Win32_Processor | Select-Object -First 1).Name
$m=[math]::Round((Get-CimInstance Win32_ComputerSystem | Select-Object -First 1).TotalPhysicalMemory/1GB,1)
$ds=0; Get-CimInstance Win32_LogicalDisk -Filter "DriveType=3" | ForEach-Object { $ds += [math]::Round($_.Size/1GB,1) }
$g=(Get-CimInstance Win32_VideoController | Select-Object -First 1).Name
$o=((Get-CimInstance Win32_OperatingSystem | Select-Object -First 1).Caption) -replace '^Microsoft ',''
$l=(Get-Culture).Name
Write-Output "$c|$m|$ds|$g|$o|$l"`
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", ps)
	sysutil.HideConsoleWindow(cmd) // 不弹控制台窗口（非 Windows 目标 no-op；powershell 不存在 → 采集失败即字段留空）
	out, err := cmd.Output()
	if err != nil {
		sysLoadErr = err
		return
	}
	parts := strings.SplitN(strings.TrimSpace(string(out)), "|", 6)
	if len(parts) < 6 {
		sysLoadErr = errorsNew("sysinfo: unexpected output")
		return
	}
	sysFields = map[string]string{}
	if v := strings.TrimSpace(parts[0]); v != "" {
		sysFields["CPU"] = v
	}
	if v := strings.TrimSpace(parts[1]); v != "" {
		sysFields["内存"] = v + " GB"
	}
	if v := strings.TrimSpace(parts[2]); v != "" {
		sysFields["磁盘容量"] = v + " GB"
	}
	if v := strings.TrimSpace(parts[3]); v != "" {
		sysFields["显卡"] = v
	}
	if v := strings.TrimSpace(parts[4]); v != "" {
		sysFields["操作系统"] = v
	}
	if v := strings.TrimSpace(parts[5]); v != "" {
		sysFields["系统语言代码"] = v
	}
}

func errorsNew(s string) error { return &simpleError{s} }

type simpleError struct{ msg string }

func (e *simpleError) Error() string { return e.msg }

// sysInfoFields 返回设备统计字段（白名单键名；首次调用采集并缓存）。
func sysInfoFields(version string) map[string]string {
	sysOnce.Do(func() { collectSysInfo() })
	arch := map[string]string{"amd64": "x64", "386": "x86", "arm64": "arm64"}[runtime.GOARCH]
	if arch == "" {
		arch = runtime.GOARCH
	}
	f := map[string]string{
		"软件版本":   strings.TrimPrefix(version, "v"),
		"操作系统":   osLabel(),
		"系统架构":   arch,
		"系统语言代码": localeCode(),
		"客户端类型":  clientKind(),
	}
	for _, k := range []string{"CPU", "内存", "磁盘容量", "显卡", "操作系统"} {
		if v := sysFields[k]; v != "" {
			f[k] = v
		}
	}
	return f
}

// localeCode 返回上报用系统语言代码：优先 CIM 查询结果，失败/为空时回退
// 原生 GetUserDefaultLocaleName（Windows）/ LANG 环境变量（其它平台）——
// 设备信息采集不得因 PowerShell 被策略拦截或超时而缺失「系统语言代码」。
func localeCode() string {
	if v := strings.TrimSpace(sysFields["系统语言代码"]); v != "" {
		return v
	}
	if v := strings.TrimSpace(sysutil.LocaleName()); v != "" {
		return v
	}
	return ""
}

// osLabel 上报用操作系统名；Windows 上报值仍为 "Windows"（随后被 PowerShell CIM
// 读到的 Caption 覆盖），其它目标按 GOOS 映射，避免 Android 端误报为 Windows。
func osLabel() string {
	switch runtime.GOOS {
	case "windows":
		return "Windows"
	case "android":
		return "Android"
	case "darwin":
		return "macOS"
	case "linux":
		return "Linux"
	}
	return runtime.GOOS
}

// clientKind 上报用客户端类型：android → mobile，其余沿用 desktop（Windows 值不变）。
func clientKind() string {
	if runtime.GOOS == "android" {
		return "mobile"
	}
	return "desktop"
}
