// cli.go —— R-20261207-006：xd-tools 实例控制子命令族。
//
// 经 internal/rpc/client 以 HTTP JSON-RPC 控制已运行的 XDownload 实例
// （CLI 不启动第二个 GUI 进程；token 默认读数据目录 rpc.token，--rpc-token 覆盖）。
// 每个子命令实现统一返回 (业务字段 map, error)，text 模式自行打印既有同款输出，
// json 模式由 emitResult 落 {"status":"completed",...} / {"status":"failed",...}；
// 日志/进度一律 stderr（stdout 保持机器可捕获纯净）。
package main

import (
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/xdownload/xdownload/internal/config"
	"github.com/xdownload/xdownload/internal/rpc/client"
)

// rpcSubcommands 子命令清单（usage 展示与白名单判定共用）。
var rpcSubcommands = []struct{ name, brief, usage string }{
	{"add", "添加下载任务", "add <URL|本地.torrent|.m3u8路径> [更多URL...] [--dir <目录>] [--out <文件名>]"},
	{"tasks", "列出全部任务", "tasks"},
	{"task", "查看单个任务详情", "task <gid>"},
	{"pause", "暂停任务（批量）", "pause <gid> [gid...]"},
	{"start", "恢复任务（批量）", "start <gid> [gid...]"},
	{"remove", "删除任务（批量）", "remove <gid> [gid...]"},
	{"wait", "等待任务完成（完成退出 0 / 失败退出 1）", "wait <gid>"},
	{"probe", "探测 URL（预览文件名/大小/可续传，不建任务）", "probe <URL>"},
}

// isRPCSubcommand 白名单判定。
func isRPCSubcommand(name string) bool {
	for _, s := range rpcSubcommands {
		if s.name == name {
			return true
		}
	}
	return false
}

// rpcInlineFlags 子命令后允许的尾随选项（写回对应全局 flag 值）。
var rpcInlineFlags = map[string]bool{
	"dir": true, "out": true, "format": true,
	"rpc-endpoint": true, "rpc-port": true, "rpc-token": true, "config": true,
}

// extractInlineFlags 从子命令参数中提取尾随选项并写回对应 flag。
// Go flag 包遇首个位置参数即停止解析，`add <URL> --dir <目录>` 这类
// 尾随选项必须手工提取；返回纯位置参数列表。
func extractInlineFlags(args []string) []string {
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-h" || a == "--help" {
			usage() // 内部 os.Exit(1)
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			name := strings.TrimLeft(a, "-")
			if !rpcInlineFlags[name] {
				fmt.Fprintf(os.Stderr, "未知选项: %s\n（xd-tools 支持: --format --dir --out --rpc-endpoint --rpc-port --rpc-token --config）\n", a)
				os.Exit(1)
			}
			if i+1 >= len(args) {
				fmt.Fprintf(os.Stderr, "选项 %s 缺少参数值\n", a)
				os.Exit(1)
			}
			if f := flag.Lookup(name); f == nil || f.Value.Set(args[i+1]) != nil {
				fmt.Fprintf(os.Stderr, "选项 %s 取值无效: %s\n", a, args[i+1])
				os.Exit(1)
			}
			i++ // 跳过已消费的值
			continue
		}
		pos = append(pos, a)
	}
	return pos
}

// runRPCSubcommand 分派实例控制子命令；返回进程退出码。
func runRPCSubcommand(format, sub string, args []string) int {
	var fields map[string]any
	var err error
	switch sub {
	case "probe": // 不依赖运行实例，先于连接分派
		fields, err = rpcProbe(format, args)
	default:
		var c *client.Client
		c, err = connectRPC()
		if err == nil {
			switch sub {
			case "add":
				fields, err = rpcAdd(format, c, args)
			case "tasks":
				fields, err = rpcTasks(format, c)
			case "task":
				fields, err = rpcTask(format, c, args)
			case "pause":
				fields, err = rpcSetPaused(format, c, args, true)
			case "start":
				fields, err = rpcSetPaused(format, c, args, false)
			case "remove":
				fields, err = rpcRemove(format, c, args)
			case "wait":
				fields, err = rpcWait(format, c, args)
			}
		}
	}
	return emitResult(os.Stdout, os.Stderr, fields, err, format)
}

// ---- 连接与配置解析（与 cmd/XDownload/cli.go 端口策略一致：配置端口起 +0..+9）----

// rpcDataDir 解析数据目录（只读，不创建）：exe 目录 portable.flag / exe 名含
// portable → exe 目录下 config/；否则 %APPDATA%\xdownload（与 config.DataDir 一致）。
func rpcDataDir() string {
	exe, err := os.Executable()
	if err != nil {
		exe = os.Args[0]
	}
	portable := hasFile(filepath.Dir(exe), "portable.flag") ||
		strings.Contains(strings.ToLower(filepath.Base(exe)), "portable")
	return config.DataDir(exe, portable)
}

// hasFile 目录下是否存在指定文件。
func hasFile(dir, name string) bool {
	st, err := os.Stat(filepath.Join(dir, name))
	return err == nil && !st.IsDir()
}

// rpcEndpointCandidates 端点候选列表 + token。
// --rpc-endpoint 直连覆盖返回单候选；否则配置端口（默认 16800）起最多 10 个。
func rpcEndpointCandidates() ([]string, string) {
	token := flagLookupValue("rpc-token")
	if token == "" {
		if b, err := os.ReadFile(filepath.Join(rpcDataDir(), "rpc.token")); err == nil {
			token = strings.TrimSpace(string(b))
		}
	}
	if ep := flagLookupValue("rpc-endpoint"); ep != "" {
		return []string{ep}, token
	}
	port := 16800
	host := "127.0.0.1"
	cfgPath := filepath.Join(rpcDataDir(), "config.json")
	if v := flagLookupValue("config"); v != "" {
		cfgPath = v
	}
	if cfg, err := config.Load(cfgPath); err == nil {
		if cfg.RPC.Port > 0 {
			port = cfg.RPC.Port
		}
		if cfg.RPC.Listen != "" {
			host = cfg.RPC.Listen
		}
	}
	if p := flagLookupValueInt("rpc-port"); p > 0 {
		port = p
	}
	eps := make([]string, 0, 10)
	for i := 0; i < 10; i++ {
		eps = append(eps, fmt.Sprintf("http://%s:%d/jsonrpc", host, port+i))
	}
	return eps, token
}

// connectRPC 探测运行实例并返回可用客户端；未运行/不可达返回携带原因的 error
// （由 emitResult 落 {"status":"failed","error":...} 或 text stderr，exit 1）。
func connectRPC() (*client.Client, error) {
	eps, token := rpcEndpointCandidates()
	for _, ep := range eps {
		c := client.New(ep, token)
		_, err := c.GlobalStat()
		if err == nil {
			return c, nil
		}
		if errors.Is(err, client.ErrUnauthorized) {
			return nil, fmt.Errorf("XDownload 实例在运行，但本机 token 与实例不匹配（实例可能以 --rpc-token 显式注入启动）；请用 --rpc-token <token> 指定后重试")
		}
	}
	return nil, fmt.Errorf("XDownload 实例未运行（无法连接 RPC %s）；请先启动 XDownload 或 xdownload --headless", eps[0])
}

// ---- 子命令实现：签名统一 (format, ...) → (业务字段 map, error)；
// text 模式在此打印与既有输出键一致的行，json 模式只构造 fields ----

// rpcAdd 添加任务；本地 .torrent/.m3u8 文件路径转 file:// URI。
func rpcAdd(format string, c *client.Client, args []string) (map[string]any, error) {
	if len(args) == 0 {
		return nil, errors.New("用法: xd-tools add <URL|本地.torrent|.m3u8路径> [更多URL...] [--dir <目录>] [--out <文件名>]")
	}
	uris := make([]string, 0, len(args))
	for _, a := range args {
		uris = append(uris, normalizeAddURI(a))
	}
	gid, err := c.AddUri(uris, flagLookupValue("dir"), flagLookupValue("out"))
	if err != nil {
		return nil, err
	}
	if format == formatText {
		fmt.Printf("已添加任务 gid=%s（URI 数: %d）\n", gid, len(uris))
		fmt.Printf("等待完成: xd-tools wait %s\n", gid)
		// 末行输出纯 gid（脚本可 `gid=$(xd-tools add URL | tail -1)` 直接捕获）
		fmt.Println(gid)
	}
	return map[string]any{"gid": gid, "uris": len(uris)}, nil
}

// normalizeAddURI 单个参数规范化：存在的本地 .torrent/.m3u8 文件 → file:// URI。
func normalizeAddURI(raw string) string {
	p := strings.Trim(raw, `"`)
	if p == "" || strings.Contains(p, "://") || strings.HasPrefix(strings.ToLower(p), "magnet:") {
		return raw // URL/磁力直传
	}
	ext := strings.ToLower(filepath.Ext(p))
	if ext != ".torrent" && ext != ".m3u8" {
		return raw
	}
	if st, err := os.Stat(p); err != nil || st.IsDir() {
		return raw // 不存在/是目录 → 原样交给服务端报错
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return raw
	}
	// 必须生成 RFC 8089 三斜杠形态 file:///C:/x（host 为空、path 带前导 /）。
	// url.URL{Path:"C:/x"} 会拼出 file://C:/x：服务端 url.Parse 回读时盘符变成
	// host、路径丢失盘符，hls.fetchBytes 只认 u.Path → 读不到文件。含空格/中文
	// 路径由 String() 做 percent-escape（R-20261207 终审修复）。
	slash := filepath.ToSlash(abs)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	return (&url.URL{Scheme: "file", Path: slash}).String()
}

// rpcTasks 全量任务表（活动中/暂停/已结束 三段）。
func rpcTasks(format string, c *client.Client) (map[string]any, error) {
	active, err := c.TellActive()
	if err != nil {
		return nil, err
	}
	waiting, err := c.TellWaiting()
	if err != nil {
		return nil, err
	}
	stopped, err := c.TellStopped()
	if err != nil {
		return nil, err
	}
	total := len(active) + len(waiting) + len(stopped)
	if format == formatText {
		fmt.Printf("共 %d 个任务（活动中 %d / 暂停 %d / 已结束 %d）\n", total, len(active), len(waiting), len(stopped))
		sections := []struct {
			title string
			list  []map[string]any
		}{
			{"【活动中】", active},
			{"【已暂停】", waiting},
			{"【已结束】", stopped},
		}
		for _, sec := range sections {
			if len(sec.list) == 0 {
				continue
			}
			fmt.Println()
			fmt.Println(sec.title)
			fmt.Printf("%s\t%s\t%s\t%s\t%s\n", "GID", "状态", "进度", "速度", "文件")
			for _, t := range sec.list {
				fmt.Printf("%s\t%s\t%s\t%s\t%s\n",
					taskStr(t, "gid"), statusCN(taskStr(t, "status")),
					taskProgress(t), taskSpeed(t), taskName(t))
			}
		}
	}
	merged := make([]map[string]any, 0, total)
	merged = append(merged, active...)
	merged = append(merged, waiting...)
	merged = append(merged, stopped...)
	return map[string]any{
		"tasks":   taskSummaries(merged),
		"summary": map[string]any{"total": total, "active": len(active), "waiting": len(waiting), "stopped": len(stopped)},
	}, nil
}

// rpcTask 单任务详情（键值对）。
func rpcTask(format string, c *client.Client, args []string) (map[string]any, error) {
	if len(args) != 1 {
		return nil, errors.New("用法: xd-tools task <gid>")
	}
	t, err := c.TellStatus(args[0])
	if err != nil {
		return nil, err
	}
	fullPath := ""
	if files, ok := t["files"].([]any); ok && len(files) > 0 {
		if f, ok := files[0].(map[string]any); ok {
			fullPath = taskStr(f, "fullPath")
		}
	}
	created := ""
	if sec, perr := strconv.ParseInt(taskStr(t, "created"), 10, 64); perr == nil && sec > 0 {
		created = time.Unix(sec, 0).Format("2006-01-02 15:04:05")
	}
	if format == formatText {
		rows := [][2]string{
			{"任务 ID", taskStr(t, "gid")},
			{"状态", statusCN(taskStr(t, "status"))},
			{"文件", taskName(t)},
			{"完整路径", fullPath},
			{"保存目录", taskStr(t, "dir")},
			{"大小", humanSize(taskInt(t, "totalLength"))},
			{"已下载", humanSize(taskInt(t, "completedLength"))},
			{"进度", taskProgress(t)},
			{"实时速度", humanSize(taskInt(t, "downloadSpeed")) + "/s"},
			{"已用时间", formatDuration(taskInt(t, "elapsed"))},
			{"预计剩余", formatDuration(taskInt(t, "eta"))},
			{"创建时间", created},
		}
		if st := taskStr(t, "statusText"); st != "" {
			rows = append(rows, [2]string{"阶段提示", st})
		}
		if em := taskStr(t, "errorMessage"); em != "" {
			rows = append(rows, [2]string{"错误信息", em})
		}
		for _, r := range rows {
			fmt.Printf("%-10s %s\n", r[0]+":", r[1])
		}
	}
	return map[string]any{"task": taskDetail(t)}, nil
}

// rpcRemove 删除任务（批量 gid）。
func rpcRemove(format string, c *client.Client, args []string) (map[string]any, error) {
	if len(args) == 0 {
		return nil, errors.New("用法: xd-tools remove <gid> [gid...]")
	}
	for _, gid := range args {
		if err := c.Remove(gid); err != nil {
			return nil, fmt.Errorf("删除 %s: %w", gid, err)
		}
		if format == formatText {
			fmt.Printf("已删除: %s\n", gid)
		}
	}
	return map[string]any{"affected": len(args)}, nil
}

// rpcWait 1 秒轮询 tellStatus 至终态：done → 退出 0；error → 退出 1。
// 进度单行走 stderr（stdout 保持纯净，json/text 两模式皆然）。
func rpcWait(format string, c *client.Client, args []string) (map[string]any, error) {
	if len(args) != 1 {
		return nil, errors.New("用法: xd-tools wait <gid>")
	}
	gid := args[0]
	fmt.Fprintf(os.Stderr, "等待任务 %s 完成（每 1 秒轮询，Ctrl+C 中止）……\n", gid)
	for {
		t, err := c.TellStatus(gid)
		if err != nil {
			if errors.Is(err, client.ErrNotRunning) {
				return nil, errors.New("实例在等待期间退出（RPC 不可达），任务最终状态未知")
			}
			return nil, err // 含 gid not found 等业务错误
		}
		switch taskStr(t, "status") {
		case "done":
			fmt.Fprint(os.Stderr, "\r"+strings.Repeat(" ", 70)+"\r")
			fp := taskFullPath(t)
			if fp == "" {
				fp = gid
			}
			if format == formatText {
				fmt.Printf("任务完成: %s\n", fp)
			}
			return map[string]any{"gid": gid, "path": fp}, nil
		case "error":
			fmt.Fprintln(os.Stderr)
			msg := taskStr(t, "errorMessage")
			if msg == "" {
				msg = "任务失败（实例未返回失败原因）" // 空 error 字段不能落成 {"error":""}
			}
			return nil, errors.New(msg)
		}
		drawWaitProgress(os.Stderr, t)
		time.Sleep(time.Second)
	}
}
