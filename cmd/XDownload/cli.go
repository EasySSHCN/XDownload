// cli.go —— R-20261205-005 CLI 子命令族 + R-20261205-013 文件关联/本地文件分派。
//
// 设计约束（docs/GhostDownloader改进参考清单.md §2 §3 文件边界契约）：
//   - CLI 不启动第二个 GUI 实例：经 internal/rpc/client 以 HTTP JSON-RPC 控制
//     已运行的 XDownload 实例（token 取数据目录 rpc.token / --rpc-token 覆盖）；
//   - main.go 接线仅两处：cliRegisterFlags()（flag.Parse 前）+ cliRun()（flag.Parse 后）；
//   - 本文件 GOOS 中立；Windows 专属实现收敛在 internal/sysutil
//     （fileassoc_windows.go：RegisterFileAssoc/UnregisterFileAssoc/AttachParentConsole）。
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/xdownload/xdownload/internal/config"
	"github.com/xdownload/xdownload/internal/rpc/client"
	"github.com/xdownload/xdownload/internal/sysutil"
	"github.com/xdownload/xdownload/internal/uriutil"
)

// CLI 专属 flag（R-013 ②：文件关联注册/注销）。
var (
	cliRegisterAssoc   bool
	cliUnregisterAssoc bool
)

// cliRegisterFlags 注册 CLI 专属 flag（main.go 在 flag.Parse 之前调用一次）。
func cliRegisterFlags() {
	flag.BoolVar(&cliRegisterAssoc, "register-fileassoc", false, "注册 .torrent/.m3u8 文件关联（当前用户 HKCU，双击即用 XDownload 接管）")
	flag.BoolVar(&cliUnregisterAssoc, "unregister-fileassoc", false, "注销 .torrent/.m3u8 文件关联")
}

// cliSubcmds 子命令清单（usage 展示与白名单判定共用，对标 ghd 交互思路）。
var cliSubcmds = []struct{ name, brief, usage string }{
	{"add", "添加下载任务", "add <URL|本地.torrent|.m3u8路径> [更多URL...] [--dir <目录>]"},
	{"tasks", "列出全部任务", "tasks"},
	{"task", "查看单个任务详情", "task <gid>"},
	{"pause", "暂停任务", "pause <gid>"},
	{"start", "恢复任务", "start <gid>"},
	{"remove", "删除任务", "remove <gid>"},
	{"wait", "等待任务完成（完成退出 0 / 失败退出 1）", "wait <gid>"},
	{"probe", "探测 URL（预览文件名/大小/可续传，不建任务）", "probe <URL>"},
}

// cliRun 判定并执行 CLI 子命令 / 文件关联参数。
// 返回 true = 本次进程使命已完成（main.go 直接 return，不进入 GUI/headless）。
func cliRun() bool {
	sysutil.AttachParentConsole() // windowsgui 子系统：接管父控制台使输出可见

	// R-013 ②：文件关联注册/注销（不依赖运行实例，直接本地注册表操作）
	if cliRegisterAssoc && cliUnregisterAssoc {
		fmt.Fprintln(os.Stderr, "参数冲突：--register-fileassoc 与 --unregister-fileassoc 不可同时使用。")
		os.Exit(1)
	}
	if cliRegisterAssoc {
		if err := sysutil.RegisterFileAssoc(); err != nil {
			fmt.Fprintf(os.Stderr, "文件关联注册失败: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("已注册 .torrent / .m3u8 文件关联（当前用户，双击文件即由 XDownload 接管）。")
		fmt.Println("如需恢复其他程序的关联，请运行: xdownload --unregister-fileassoc")
		return true
	}
	if cliUnregisterAssoc {
		if err := sysutil.UnregisterFileAssoc(); err != nil {
			fmt.Fprintf(os.Stderr, "文件关联注销失败: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("已注销 .torrent / .m3u8 文件关联。")
		return true
	}

	args := flag.Args()
	if len(args) == 0 {
		return false // 无子命令 → 常规 GUI / --headless 启动路径
	}
	sub := args[0]
	known := false
	for _, s := range cliSubcmds {
		if s.name == sub {
			known = true
			break
		}
	}
	if !known {
		fmt.Fprintf(os.Stderr, "未知子命令: %s\n\n%s", sub, cliUsageText())
		os.Exit(1)
	}
	// 子命令之后的参数手工提取内联选项（Go flag 包遇首个位置参数即停止解析，
	// `add URL --dir D:\x` 形态的尾随选项必须自提；详见 extractInlineFlags）。
	rest := extractInlineFlags(args[1:])

	// probe 直接探测远端 URL，不依赖运行实例（须在 mustConnect 之前分派）
	if sub == "probe" {
		if err := cliProbe(rest); err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			os.Exit(1)
		}
		return true
	}

	c := mustConnect() // 实例未运行 → 中文提示并 exit 1
	var err error
	switch sub {
	case "add":
		err = cliAdd(c, rest)
	case "tasks":
		err = cliTasks(c)
	case "task":
		err = cliTask(c, rest)
	case "pause":
		err = cliSetPaused(c, rest, true)
	case "start":
		err = cliSetPaused(c, rest, false)
	case "remove":
		err = cliRemove(c, rest)
	case "wait":
		err = cliWait(c, rest)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
	return true
}

// cliInlineFlags CLI 子命令支持的尾随内联选项（值从 main.go 已注册 flag 复用）。
var cliInlineFlags = map[string]bool{
	"dir": true, "rpc-port": true, "rpc-token": true, "config": true,
}

// extractInlineFlags 从子命令参数中提取尾随选项并写回对应 flag。
// Go flag 包遇首个位置参数即停止解析，`add <URL> --dir <目录>` 这类
// 尾随选项必须手工提取；返回纯位置参数列表。
func extractInlineFlags(args []string) []string {
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-h" || a == "--help" {
			fmt.Print(cliUsageText())
			os.Exit(0)
		}
		name := strings.TrimLeft(a, "-")
		if name != a && a != "" && strings.HasPrefix(a, "-") {
			if cliInlineFlags[name] {
				if i+1 >= len(args) {
					fmt.Fprintf(os.Stderr, "选项 %s 缺少参数值\n", a)
					os.Exit(1)
				}
				if f := flag.Lookup(name); f != nil {
					if err := f.Value.Set(args[i+1]); err != nil {
						fmt.Fprintf(os.Stderr, "选项 %s 取值无效: %v\n", a, err)
						os.Exit(1)
					}
				}
				i++ // 跳过已消费的值
				continue
			}
			fmt.Fprintf(os.Stderr, "未知选项: %s\n（CLI 子命令支持: --dir --rpc-port --rpc-token --config）\n", a)
			os.Exit(1)
		}
		pos = append(pos, a)
	}
	return pos
}

// cliUsageText 中文用法说明。
func cliUsageText() string {
	var b strings.Builder
	b.WriteString("XDownload 命令行 —— 控制已运行的 XDownload 实例（不另启进程）\n\n用法:\n  xdownload <子命令> [参数]\n\n子命令:\n")
	for _, s := range cliSubcmds {
		fmt.Fprintf(&b, "  %-8s %s\n    例: %s\n", s.name, s.brief, s.usage)
	}
	b.WriteString(`
选项:
  --dir <目录>              add 指定保存目录
  --rpc-port <N>            RPC 端口覆盖（默认读配置，16800 起自动尝试 +0..+9）
  --rpc-token <TOKEN>       token 覆盖（默认读数据目录 rpc.token）
  --register-fileassoc      注册 .torrent/.m3u8 文件关联（当前用户）
  --unregister-fileassoc    注销 .torrent/.m3u8 文件关联

说明:
  - 实例未运行时命令直接失败退出（exit 1），请先启动 XDownload 或 xdownload --headless。
  - wait 每 1 秒轮询任务状态：完成退出 0，失败退出 1（可脚本化串联）。
`)
	return b.String()
}

// ---- 连接与配置解析 ----

// cliDataDir 复刻 main 启动逻辑解析数据目录（只读，不创建）。
func cliDataDir() string {
	exe, err := os.Executable()
	if err != nil {
		exe = os.Args[0]
	}
	portable := hasFile(filepath.Dir(exe), "portable.flag") ||
		flagBool("portable") ||
		strings.Contains(strings.ToLower(filepath.Base(exe)), "portable")
	return config.DataDir(exe, portable)
}

// rpcEndpointCandidates 端点候选列表 + token。
// 端口策略与引擎 Listen 一致：配置端口起最多 10 个（实例端口被占时依次 +1）。
func rpcEndpointCandidates() ([]string, string) {
	dataDir := cliDataDir()
	port := 16800
	host := "127.0.0.1"
	cfgPath := filepath.Join(dataDir, "config.json")
	if v := flagString("config"); v != "" {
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
	if p := flagInt("rpc-port"); p > 0 {
		port = p
	}
	token := flagString("rpc-token")
	if token == "" {
		// R-20261212-006：先读本形态 dataDir\rpc.token，缺失再读另一形态的 mirror
		// （引擎现已把同一 token 写到两份，脚本无论从哪种形态调用都能取到同一值）。
		if b, err := os.ReadFile(filepath.Join(dataDir, "rpc.token")); err == nil {
			token = strings.TrimSpace(string(b))
		} else if mirror, ok := config.TokenMirrorFile(dataDir); ok {
			if b2, err2 := os.ReadFile(mirror); err2 == nil {
				token = strings.TrimSpace(string(b2))
			}
		}
	}
	eps := make([]string, 0, 10)
	for i := 0; i < 10; i++ {
		eps = append(eps, fmt.Sprintf("http://%s:%d/jsonrpc", host, port+i))
	}
	return eps, token
}

// mustConnect 探测实例并返回可用客户端；未运行时输出中文提示并 exit 1。
func mustConnect() *client.Client {
	c := cliTryConnect()
	if c == nil {
		eps, _ := rpcEndpointCandidates()
		fmt.Fprintf(os.Stderr, "XDownload 实例未运行（无法连接 RPC %s）。\n请先启动 XDownload，或运行: xdownload --headless 启动服务模式后再用 CLI。\n", eps[0])
		os.Exit(1)
	}
	return c
}

// cliTryConnect 探测运行实例（不退出、无副作用）：命中返回客户端，未运行返回 nil；
// token 不匹配（实例以 --rpc-token 显式注入）输出提示并 exit 1。
func cliTryConnect() *client.Client {
	eps, token := rpcEndpointCandidates()
	for _, ep := range eps {
		c := client.New(ep, token)
		_, err := c.GlobalStat()
		if err == nil {
			return c
		}
		if errors.Is(err, client.ErrUnauthorized) {
			fmt.Fprintf(os.Stderr, "XDownload 实例在运行，但本机 token 与实例不匹配（实例可能以 --rpc-token 显式注入启动）。\n请用 --rpc-token <token> 指定后重试。\n")
			os.Exit(1)
		}
	}
	return nil
}

// ---- 子命令实现 ----

// cliAdd 添加任务；本地 .torrent/.m3u8 文件路径转 file:// URI（R-013 ①，
// file:// 的服务端解析由 R-20261205-007 承担，本条负责传递）。
func cliAdd(c *client.Client, args []string) error {
	if len(args) == 0 {
		return errors.New("用法: xdownload add <URL|本地.torrent|.m3u8路径> [更多URL...] [--dir <目录>]")
	}
	uris := make([]string, 0, len(args))
	for _, a := range args {
		uris = append(uris, uriutil.NormalizeAddURI(a))
	}
	gid, err := c.AddUri(uris, flagString("dir"), "")
	if err != nil {
		return err
	}
	fmt.Printf("已添加任务 gid=%s（URI 数: %d）\n", gid, len(uris))
	fmt.Printf("等待完成: xdownload wait %s\n", gid)
	// gh 对标脚本化约定：末行输出纯 gid（脚本可 `gid=$(xdownload add URL | tail -1)` 直接捕获）
	fmt.Println(gid)
	return nil
}

// cliTasks 全量任务表（活动中/暂停/已结束 三段）。
func cliTasks(c *client.Client) error {
	active, err := c.TellActive()
	if err != nil {
		return err
	}
	waiting, err := c.TellWaiting()
	if err != nil {
		return err
	}
	stopped, err := c.TellStopped()
	if err != nil {
		return err
	}
	total := len(active) + len(waiting) + len(stopped)
	fmt.Printf("共 %d 个任务（活动中 %d / 暂停 %d / 已结束 %d）\n", total, len(active), len(waiting), len(stopped))
	if total == 0 {
		return nil
	}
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
	return nil
}

// cliTask 单任务详情（键值对）。
func cliTask(c *client.Client, args []string) error {
	if len(args) != 1 {
		return errors.New("用法: xdownload task <gid>")
	}
	t, err := c.TellStatus(args[0])
	if err != nil {
		return err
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
	return nil
}

// cliSetPaused pause/start 共用：pause=true 调 Pause，否则 Unpause。
func cliSetPaused(c *client.Client, args []string, pause bool) error {
	if len(args) != 1 {
		if pause {
			return errors.New("用法: xdownload pause <gid>")
		}
		return errors.New("用法: xdownload start <gid>")
	}
	gid := args[0]
	var err error
	if pause {
		err = c.Pause(gid)
	} else {
		err = c.Unpause(gid)
	}
	if err != nil {
		return err
	}
	if pause {
		fmt.Printf("已暂停: %s\n", gid)
	} else {
		fmt.Printf("已恢复: %s\n", gid)
	}
	return nil
}

// cliRemove 删除任务（支持多个 gid）。
func cliRemove(c *client.Client, args []string) error {
	if len(args) == 0 {
		return errors.New("用法: xdownload remove <gid> [gid...]")
	}
	for _, gid := range args {
		if err := c.Remove(gid); err != nil {
			return fmt.Errorf("删除 %s: %w", gid, err)
		}
		fmt.Printf("已删除: %s\n", gid)
	}
	return nil
}

// cliWait 1 秒轮询 tellStatus 至终态：done → 退出 0；error → 退出 1。
func cliWait(c *client.Client, args []string) error {
	if len(args) != 1 {
		return errors.New("用法: xdownload wait <gid>")
	}
	gid := args[0]
	fmt.Printf("等待任务 %s 完成（每 1 秒轮询，Ctrl+C 中止）……\n", gid)
	for {
		t, err := c.TellStatus(gid)
		if err != nil {
			if errors.Is(err, client.ErrNotRunning) {
				return errors.New("实例在等待期间退出（RPC 不可达），任务最终状态未知")
			}
			return err // 含 gid not found 等业务错误
		}
		switch taskStr(t, "status") {
		case "done":
			fmt.Printf("\r%-70s\r", " ")
			if fp := taskFullPath(t); fp != "" {
				fmt.Printf("任务完成: %s\n", fp)
			} else {
				fmt.Printf("任务完成: %s\n", gid)
			}
			return nil // exit 0
		case "error":
			fmt.Println()
			return fmt.Errorf("任务失败: %s", taskStr(t, "errorMessage")) // exit 1
		}
		drawWaitProgress(t)
		time.Sleep(time.Second)
	}
}

// drawWaitProgress 单行进度刷新（\r 覆写）。
func drawWaitProgress(t map[string]any) {
	total := taskInt(t, "totalLength")
	done := taskInt(t, "completedLength")
	pct := 0.0
	if total > 0 {
		pct = float64(done) / float64(total) * 100
	}
	line := fmt.Sprintf("  [%s] %5.1f%%  %s / %s  %s/s",
		statusCN(taskStr(t, "status")), pct,
		humanSize(done), humanSize(total), humanSize(taskInt(t, "downloadSpeed")))
	fmt.Printf("\r%-76s", line)
}

// probeResult probe 子命令输出结构。
type probeResult struct {
	status   string
	name     string
	size     string
	ranges   string
	ctype    string
	etag     string
	modified string
}

// cliProbe 对 URL 直接发 HEAD + Range: bytes=0-0 探测（不建任务）。
func cliProbe(args []string) error {
	if len(args) != 1 {
		return errors.New("用法: xdownload probe <URL>")
	}
	raw := args[0]
	low := strings.ToLower(raw)
	if !strings.HasPrefix(low, "http://") && !strings.HasPrefix(low, "https://") {
		return errors.New("probe 仅支持 http:// 或 https:// URL（磁力/BT 请用 add）")
	}
	res, err := probeURL(raw)
	if err != nil {
		return err
	}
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
	return nil
}

// probeURL HEAD 优先；405/403/501 等拒绝 HEAD 的端点降级 GET Range: bytes=0-0
// （与 internal/rpc.estimateRemoteSize 探测策略对齐）。
func probeURL(raw string) (*probeResult, error) {
	c := &http.Client{Timeout: 12 * time.Second}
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
		resp, err := c.Do(req)
		if err != nil {
			return nil, err
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64))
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

// ---- 状态展示辅助 ----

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

// ---- flag 取值辅助（读 main.go 已注册的共享 flag，避免重复定义）----

func flagBool(name string) bool {
	if f := flag.Lookup(name); f != nil {
		v, _ := strconv.ParseBool(f.Value.String())
		return v
	}
	return false
}

func flagString(name string) string {
	if f := flag.Lookup(name); f != nil {
		return f.Value.String()
	}
	return ""
}

func flagInt(name string) int {
	if f := flag.Lookup(name); f != nil {
		v, _ := strconv.Atoi(f.Value.String())
		return v
	}
	return 0
}
