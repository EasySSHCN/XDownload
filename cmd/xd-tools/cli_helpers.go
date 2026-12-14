// cli_helpers.go —— R-20261207-006：实例控制子命令的展示辅助与 JSON 业务字段构造。
//
// JSON 业务字段契约（与 text 输出键语义一致，稳定英文键）：
//
//	taskDetail: gid/status/name/fullPath/dir/totalLength/completedLength/
//	            downloadSpeed/progress/elapsed/eta/created/errorMessage/statusText/
//	            sha256?/files:[{path,size}]
//	taskSummary（列表项）: gid/status/name/totalLength/completedLength/
//	            downloadSpeed/progress/speed
//	files 元素: {path,size}（size 取服务端 files[].length，字符串数值口径不变；
//	            规整实现 = client.FilesOf）
//	probe: url/httpStatus/name/size/sizeBytes/resumable/contentType/etag/lastModified
//	            （size 为人读串、sizeBytes 为机器值；resumable 为 bool；
//	             httpStatus 形如 "200 OK"）
//	类型口径：数值字段保持服务端字符串；布尔/结构字段用原生类型。
//	fullPath/path 为本机原生路径（filepath.FromSlash），text 的"完整路径"行
//	保持服务端斜杠口径（历史输出零差异）。
package main

import (
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/xdownload/xdownload/internal/rpc/client"
)

// drawWaitProgress 单行进度刷新（\r 覆写，仅 stderr；json 模式同样写 stderr 不污染 stdout）。
func drawWaitProgress(w io.Writer, t map[string]any) {
	total := taskInt(t, "totalLength")
	done := taskInt(t, "completedLength")
	pct := 0.0
	if total > 0 {
		pct = float64(done) / float64(total) * 100
	}
	line := fmt.Sprintf("  [%s] %5.1f%%  %s / %s  %s/s",
		statusCN(taskStr(t, "status")), pct,
		humanSize(done), humanSize(total), humanSize(taskInt(t, "downloadSpeed")))
	fmt.Fprintf(w, "\r%-76s", line)
}

// flagLookupValue / flagLookupValueInt 全局 flag 取值辅助（未注册返回零值）。
func flagLookupValue(name string) string {
	if f := flag.Lookup(name); f != nil {
		return f.Value.String()
	}
	return ""
}

func flagLookupValueInt(name string) int {
	if f := flag.Lookup(name); f != nil {
		v, _ := strconv.Atoi(f.Value.String())
		return v
	}
	return 0
}

// rpcSetPaused pause/start 共用（批量 gid）：pause=true 调 Pause，否则 Unpause。
// 返回 {"affected":N}（任务契约：批量 remove/pause → affected）。
func rpcSetPaused(format string, c *client.Client, args []string, pause bool) (map[string]any, error) {
	if len(args) == 0 {
		if pause {
			return nil, fmt.Errorf("用法: xd-tools pause <gid> [gid...]")
		}
		return nil, fmt.Errorf("用法: xd-tools start <gid> [gid...]")
	}
	for _, gid := range args {
		var err error
		if pause {
			err = c.Pause(gid)
		} else {
			err = c.Unpause(gid)
		}
		if err != nil {
			if pause {
				return nil, fmt.Errorf("暂停 %s: %w", gid, err)
			}
			return nil, fmt.Errorf("恢复 %s: %w", gid, err)
		}
		if format == formatText {
			if pause {
				fmt.Printf("已暂停: %s\n", gid)
			} else {
				fmt.Printf("已恢复: %s\n", gid)
			}
		}
	}
	return map[string]any{"affected": len(args)}, nil
}

// ---- JSON 业务字段构造 ----

// taskDetail 单任务完整业务字段（task 子命令）。files 规整复用
// client.FilesOf（与 client.ListFiles 同一份实现，不在此平行重写）。
func taskDetail(t map[string]any) map[string]any {
	fullPath := taskFullPath(t)
	d := map[string]any{
		"gid":             taskStr(t, "gid"),
		"status":          taskStr(t, "status"),
		"name":            taskName(t),
		"fullPath":        fullPath,
		"dir":             taskStr(t, "dir"),
		"totalLength":     taskStr(t, "totalLength"),
		"completedLength": taskStr(t, "completedLength"),
		"downloadSpeed":   taskStr(t, "downloadSpeed"),
		"progress":        taskProgress(t),
		"elapsed":         taskStr(t, "elapsed"),
		"eta":             taskStr(t, "eta"),
		"errorMessage":    taskStr(t, "errorMessage"),
		"statusText":      taskStr(t, "statusText"),
		"files":           client.FilesOf(t),
	}
	if sec, err := strconv.ParseInt(taskStr(t, "created"), 10, 64); err == nil && sec > 0 {
		d["created"] = time.Unix(sec, 0).Format("2006-01-02 15:04:05")
	} else {
		d["created"] = ""
	}
	if sha := taskStr(t, "sha256"); sha != "" {
		d["sha256"] = sha
	}
	return d
}

// taskSummary 列表项业务字段（tasks 子命令；键与 text 表头 GID/状态/进度/速度/文件 对齐）。
func taskSummary(t map[string]any) map[string]any {
	return map[string]any{
		"gid":             taskStr(t, "gid"),
		"status":          taskStr(t, "status"),
		"name":            taskName(t),
		"totalLength":     taskStr(t, "totalLength"),
		"completedLength": taskStr(t, "completedLength"),
		"downloadSpeed":   taskStr(t, "downloadSpeed"),
		"progress":        taskProgress(t),
		"speed":           taskSpeed(t),
	}
}

// taskSummaries 列表项批量构造。
func taskSummaries(list []map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, t := range list {
		out = append(out, taskSummary(t))
	}
	return out
}

// ---- 状态展示辅助（与 cmd/XDownload/cli.go 同款语义；cmd 包间不可 import，就地复刻）----

// statusCN 任务状态中文。
func statusCN(s string) string {
	switch s {
	case "probing":
		return "探测中"
	case "running":
		return "下载中"
	case "paused":
		return "已暂停"
	case "done":
		return "已完成"
	case "error":
		return "失败"
	default:
		return s
	}
}

// taskStr 取字符串字段（服务端数值字段均为字符串）。
func taskStr(m map[string]any, key string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

// taskInt 字符串数值字段 → int64（解析失败按 0）。
func taskInt(m map[string]any, key string) int64 {
	n, _ := strconv.ParseInt(taskStr(m, key), 10, 64)
	return n
}

// taskName 任务文件名（files[0].path 回退 gid）。
func taskName(t map[string]any) string {
	if files, ok := t["files"].([]any); ok && len(files) > 0 {
		if f, ok := files[0].(map[string]any); ok {
			if p := taskStr(f, "path"); p != "" {
				return p
			}
		}
	}
	return taskStr(t, "gid")
}

// taskFullPath 完整产物路径（files[0].fullPath 回退 dir+out）。
func taskFullPath(t map[string]any) string {
	if files, ok := t["files"].([]any); ok && len(files) > 0 {
		if f, ok := files[0].(map[string]any); ok {
			if p := taskStr(f, "fullPath"); p != "" {
				return filepath.FromSlash(p)
			}
		}
	}
	if dir, out := taskStr(t, "dir"), taskStr(t, "out"); dir != "" && out != "" {
		return filepath.Join(dir, out)
	}
	return ""
}

// taskProgress 进度列（total 未知显示 —）。
func taskProgress(t map[string]any) string {
	total := taskInt(t, "totalLength")
	done := taskInt(t, "completedLength")
	if total <= 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", float64(done)/float64(total)*100)
}

// taskSpeed 速度列（非运行态显示 —）。
func taskSpeed(t map[string]any) string {
	if s := taskStr(t, "status"); s != "running" && s != "probing" {
		return "-"
	}
	return humanSize(taskInt(t, "downloadSpeed")) + "/s"
}

// formatDuration 秒 → 人读时长。
func formatDuration(sec int64) string {
	if sec <= 0 {
		return "-"
	}
	switch {
	case sec >= 3600:
		return fmt.Sprintf("%d小时%02d分%02d秒", sec/3600, sec%3600/60, sec%60)
	case sec >= 60:
		return fmt.Sprintf("%d分%02d秒", sec/60, sec%60)
	default:
		return fmt.Sprintf("%d秒", sec)
	}
}

// humanSize 字节 → 人读大小（与 cmd/XDownload/main.go 同款四档实现，输出键一致）。
func humanSize(n int64) string {
	const k = 1024
	switch {
	case n >= k*k*k:
		return fmt.Sprintf("%.2f GB", float64(n)/(k*k*k))
	case n >= k*k:
		return fmt.Sprintf("%.2f MB", float64(n)/(k*k))
	case n >= k:
		return fmt.Sprintf("%.2f KB", float64(n)/k)
	}
	return fmt.Sprintf("%d B", n)
}

// ---- probe 子命令 ----

// probeResult probe 子命令输出结构。
type probeResult struct {
	status      string
	name        string
	size        string
	sizeB       int64
	ranges      string
	acceptBytes bool // Accept-Ranges: bytes（json 契约 resumable 的机器值）
	ctype       string
	etag        string
	modified    string
}

// rpcProbe 对 URL 直接发 HEAD + Range: bytes=0-0 探测（不建任务，不依赖运行实例）。
func rpcProbe(format string, args []string) (map[string]any, error) {
	if len(args) != 1 {
		return nil, fmt.Errorf("用法: xd-tools probe <URL>")
	}
	raw := args[0]
	low := strings.ToLower(raw)
	if !strings.HasPrefix(low, "http://") && !strings.HasPrefix(low, "https://") {
		return nil, fmt.Errorf("probe 仅支持 http:// 或 https:// URL（磁力/BT 请用 add）")
	}
	res, err := probeURL(raw)
	if err != nil {
		return nil, err
	}
	if format == formatText {
		fmt.Printf("URL:       %s\n", raw)
		fmt.Printf("HTTP 状态: %s\n", res.status)
		fmt.Printf("文件名:    %s\n", res.name)
		fmt.Printf("大小:      %s\n", res.size)
		fmt.Printf("可续传:    %s\n", res.ranges)
		fmt.Printf("类型:      %s\n", res.ctype)
		if res.etag != "" {
			fmt.Printf("ETag:      %s\n", res.etag)
		}
		if res.modified != "" {
			fmt.Printf("最后修改:  %s\n", res.modified)
		}
		fmt.Println("（仅探测预览，未创建任务）")
	}
	// 机器契约字段用原生类型：resumable 为 bool（终审修正：此前落的是 text 用的
	// 中文串"是（支持断点续传）"，脚本/Agent 只能字符串匹配）；size 的人读串
	// 旁有 sizeBytes 兜底。
	return map[string]any{"probe": map[string]any{
		"url":          raw,
		"httpStatus":   res.status,
		"name":         res.name,
		"size":         res.size,
		"sizeBytes":    res.sizeB,
		"resumable":    res.acceptBytes,
		"contentType":  res.ctype,
		"etag":         res.etag,
		"lastModified": res.modified,
	}}, nil
}

// probeURL HEAD 优先；405/403/501 等拒绝 HEAD 的端点降级 GET Range: bytes=0-0
// （与 internal/rpc.estimateRemoteSize 探测策略对齐）。http 客户端可注入（单测）。
var probeHTTPClient = &http.Client{Timeout: 12 * time.Second}

func probeURL(raw string) (*probeResult, error) {
	do := func(method string, rng string) (*http.Response, error) {
		req, err := http.NewRequest(method, raw, nil)
		if err != nil {
			return nil, err
		}
		// 与引擎同源 UA：部分静态源对 Go 默认 UA 403
		req.Header.Set("User-Agent", "XDownload/1.3 (+https://xdownload.cn)")
		if rng != "" {
			req.Header.Set("Range", rng)
		}
		resp, err := probeHTTPClient.Do(req)
		if err != nil {
			return nil, err
		}
		resp.Body.Close()
		return resp, nil
	}
	resp, err := do(http.MethodHead, "")
	if err != nil {
		return nil, fmt.Errorf("探测失败: %w", err)
	}
	if resp.StatusCode >= 400 { // HEAD 被拒 → Range GET 降级
		if r2, e2 := do(http.MethodGet, "bytes=0-0"); e2 == nil && r2.StatusCode < 400 {
			resp = r2
		}
	}
	res := &probeResult{
		status:   resp.Status,
		ctype:    resp.Header.Get("Content-Type"),
		etag:     resp.Header.Get("ETag"),
		modified: resp.Header.Get("Last-Modified"),
	}
	if resp.Header.Get("Accept-Ranges") == "bytes" {
		res.acceptBytes = true
		res.ranges = "是（支持断点续传）"
	} else {
		res.ranges = "未声明（可能不支持）"
	}
	// 大小：Content-Length 优先；Range GET 用 Content-Range "bytes 0-0/N" 的 N
	size := resp.ContentLength
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		if i := strings.LastIndexByte(cr, '/'); i >= 0 {
			if n, perr := strconv.ParseInt(strings.TrimSpace(cr[i+1:]), 10, 64); perr == nil && n > 0 {
				size = n
			}
		}
	}
	res.sizeB = size
	if size > 0 {
		res.size = humanSize(size) + fmt.Sprintf("（%d 字节）", size)
	} else {
		res.size = "未知（服务端未给出长度）"
	}
	res.name = probeFilename(raw, resp.Header.Get("Content-Disposition"))
	return res, nil
}

// probeFilename 文件名解析：Content-Disposition（含 RFC 5987 filename*）优先，
// 回退 URL 路径末段（去查询串 + 路径反解码）。
func probeFilename(raw, disposition string) string {
	if disposition != "" {
		var plain string
		for _, part := range strings.Split(disposition, ";") {
			part = strings.TrimSpace(part)
			key, val, _ := strings.Cut(part, "=")
			key = strings.ToLower(strings.TrimSpace(key))
			val = strings.TrimSpace(val)
			switch key {
			case "filename*": // charset''percent-encoded-name（RFC 5987）
				// PathUnescape 而非 QueryUnescape：RFC 5987 只做百分号解码，
				// 字面 '+' 是文件名的一部分（QueryUnescape 会把它变成空格）。
				if _, name, ok := strings.Cut(val, "''"); ok {
					if u, derr := url.PathUnescape(name); derr == nil && u != "" {
						return u
					}
				}
			case "filename":
				plain = strings.Trim(val, `"`)
			}
		}
		if plain != "" {
			return plain
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	name := filepath.Base(u.Path)
	if dec, derr := url.PathUnescape(name); derr == nil {
		name = dec
	}
	if name == "" || name == "/" || name == "." {
		return "(未知名)"
	}
	return name
}
