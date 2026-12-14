package main

import (
	"fmt"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`
const runValue = "XDownload"

func autoLaunchEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetStringValue(runValue)
	return err == nil && v != ""
}

func setAutoLaunch(on bool, exePath string) error {
	if on {
		k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
		if err != nil {
			return err
		}
		defer k.Close()
		quoted := fmt.Sprintf(`"%s"`, exePath)
		return k.SetStringValue(runValue, quoted)
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err // 键不存在视为已关闭
	}
	defer k.Close()
	return k.DeleteValue(runValue)
}

// mergeJSON 已移至 mergejson.go（平台无关，供 SaveConfig 在所有目标复用）。

var _ = strings.TrimSpace
