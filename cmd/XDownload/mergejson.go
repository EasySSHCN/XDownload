package main

// mergeJSON 深合并 patch 到 base（就地）。
//
// 与平台无关：原先挂在 autolaunch_windows.go 里，非 Windows 目标缺少该定义
// 会导致 SaveConfig 链接失败，故独立成文件。
func mergeJSON(base map[string]any, patch map[string]any) {
	for k, v := range patch {
		if sub, ok := v.(map[string]any); ok {
			if bm, ok := base[k].(map[string]any); ok {
				mergeJSON(bm, sub)
				continue
			}
		}
		base[k] = v
	}
}
