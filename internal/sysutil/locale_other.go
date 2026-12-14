//go:build !windows

package sysutil

import (
	"os"
	"strings"
)

// LocaleName 非 Windows 目标：按 POSIX 环境变量推断区域名（LANG / LC_ALL）。
// 采集失败返回空串，由调用方决定是否留空。
func LocaleName() string {
	for _, k := range []string{"LC_ALL", "LANG", "LANGUAGE"} {
		v := strings.TrimSpace(os.Getenv(k))
		if v == "" {
			continue
		}
		// 形如 zh_CN.UTF-8 / zh-CN@modifier → zh-CN
		if i := strings.IndexAny(v, ".@"); i >= 0 {
			v = v[:i]
		}
		v = strings.ReplaceAll(v, "_", "-")
		return v
	}
	return ""
}
