package mcp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xdownload/xdownload/internal/core/scheduler"
	"github.com/xdownload/xdownload/internal/fsutil"
	"golang.org/x/net/http/httpguts"
)

// ---------- 输入/输出 schema（结构体 + SDK 反射生成 jsonschema）----------
//
// 带 json 标 omitempty 的字段 = 可选；无 omitempty = 必填（jsonschema-go 规则）。
// jsonschema tag = 字段描述（喂给 Agent 的 schema 说明）。

// taskSummary 任务轻量状态（list_tasks 用）。
type taskSummary struct {
	GID     string   `json:"gid"`
	URIs    []string `json:"uris"`
	Status  string   `json:"status"`
	Dir     string   `json:"dir,omitempty" jsonschema:"保存目录"`
	Out     string   `json:"out,omitempty" jsonschema:"输出文件名"`
	Total   int64    `json:"totalLength,omitempty" jsonschema:"总字节（HLS 任务为总片数）"`
	Done    int64    `json:"completedLength,omitempty" jsonschema:"已完成字节（HLS 任务为已完成片数）"`
	Speed   int64    `json:"downloadSpeed,omitempty" jsonschema:"当前速度（字节/秒）"`
	Error   string   `json:"errorMessage,omitempty" jsonschema:"失败原因（仅 error 状态）"`
	Kind    string   `json:"kind,omitempty" jsonschema:"任务类型：空串为普通 HTTP，hls 为 HLS/M3U8"`
	Elapsed int64    `json:"elapsedSec,omitempty" jsonschema:"已用时长（秒）"`
}

// taskDetail 单任务完整状态（get_task_status 用）。
type taskDetail struct {
	GID        string   `json:"gid"`
	URIs       []string `json:"uris"`
	Status     string   `json:"status"`
	Dir        string   `json:"dir,omitempty" jsonschema:"保存目录"`
	Out        string   `json:"out,omitempty" jsonschema:"输出文件名"`
	Total      int64    `json:"totalLength,omitempty" jsonschema:"总字节（HLS 任务为总片数）"`
	Done       int64    `json:"completedLength,omitempty" jsonschema:"已完成字节（HLS 任务为已完成片数）"`
	Speed      int64    `json:"downloadSpeed,omitempty" jsonschema:"当前速度（字节/秒）"`
	Error      string   `json:"errorMessage,omitempty" jsonschema:"失败原因（仅 error 状态）"`
	Kind       string   `json:"kind,omitempty" jsonschema:"任务类型：空串为普通 HTTP，hls 为 HLS/M3U8"`
	Elapsed    int64    `json:"elapsedSec,omitempty" jsonschema:"已用时长（秒）"`
	StatusText string   `json:"statusText,omitempty" jsonschema:"细分阶段提示（BT 元数据发现等）"`
	Verified   bool     `json:"verified,omitempty" jsonschema:"完整性校验通过"`
	VerifyErr  string   `json:"verifyError,omitempty" jsonschema:"完整性校验失败原因"`
}

// ---------- list_tasks ----------

type listTasksIn struct {
	Status string `json:"status,omitempty" jsonschema:"按状态过滤：all/probing/running/merging/paused/error/done，省略表示全部"`
}

type listTasksOut struct {
	Tasks []taskSummary `json:"tasks" jsonschema:"任务列表"`
	Total int           `json:"total" jsonschema:"任务数"`
}

// ---------- get_task_status ----------

type getTaskStatusIn struct {
	GID string `json:"gid" jsonschema:"任务 ID（create_task/list_tasks 返回的 gid）"`
}

// ---------- create_task ----------

type createTaskIn struct {
	URI    string            `json:"uri" jsonschema:"下载地址：http/https 直链（.m3u8 自动走 HLS 引擎；磁力链接需启用 BT 子系统）"`
	Dir    string            `json:"dir,omitempty" jsonschema:"保存目录；省略用调度器默认下载目录"`
	Out    string            `json:"out,omitempty" jsonschema:"输出文件名（纯文件名，不可含路径分隔符）；省略由 URL/服务端推导"`
	Header map[string]string `json:"header,omitempty" jsonschema:"自定义 HTTP 请求头（如 Referer/Cookie/UA），逐请求透传给下载引擎（BT/磁力任务不消费）"`
	Pause  bool              `json:"pause,omitempty" jsonschema:"为 true 时只创建不启动（之后用 continue_task 启动）；缺省创建后立即开始下载"`
}

type createTaskOut struct {
	GID    string `json:"gid" jsonschema:"任务 ID"`
	Paused bool   `json:"paused" jsonschema:"是否只创建未启动"`
	Dir    string `json:"dir,omitempty" jsonschema:"任务保存目录"`
	Out    string `json:"out,omitempty" jsonschema:"输出文件名"`
}

// ---------- resolve_task ----------

type resolveTaskIn struct {
	URI string `json:"uri" jsonschema:"待探测的 http/https 下载地址"`
}

type resolveTaskOut struct {
	OK           bool   `json:"ok" jsonschema:"探测是否成功"`
	URL          string `json:"url,omitempty" jsonschema:"最终 URL（跟随重定向后）"`
	Status       int    `json:"status,omitempty" jsonschema:"HTTP 状态码"`
	Size         int64  `json:"size,omitempty" jsonschema:"文件大小（字节；未知为 0）"`
	SizeKnown    bool   `json:"sizeKnown,omitempty" jsonschema:"服务器是否报告了文件大小"`
	Filename     string `json:"filename,omitempty" jsonschema:"推断文件名（Content-Disposition 优先，回退 URL 路径）"`
	ContentType  string `json:"contentType,omitempty" jsonschema:"Content-Type"`
	AcceptRanges bool   `json:"acceptRanges,omitempty" jsonschema:"服务器是否支持 Range 断点续传"`
	Error        string `json:"error,omitempty" jsonschema:"探测失败原因（ok 为 false 时）"`
}

// ---------- pause/continue/delete ----------

type pauseTaskIn struct {
	GID string `json:"gid" jsonschema:"任务 ID"`
}

type continueTaskIn struct {
	GID string `json:"gid" jsonschema:"任务 ID"`
}

type deleteTaskIn struct {
	GID       string `json:"gid" jsonschema:"任务 ID"`
	WithFiles bool   `json:"withFiles,omitempty" jsonschema:"为 true 时同时删除已下载文件（文件不存在视为已删；HLS 分片临时目录由核心自动清理）"`
}

type taskOpOut struct {
	OK  bool   `json:"ok" jsonschema:"操作是否成功"`
	GID string `json:"gid" jsonschema:"任务 ID"`
}

type deleteTaskOut struct {
	OK           bool   `json:"ok" jsonschema:"操作是否成功"`
	GID          string `json:"gid" jsonschema:"任务 ID"`
	FilesDeleted bool   `json:"filesDeleted" jsonschema:"是否实际删除了文件"`
	FilesError   string `json:"filesError,omitempty" jsonschema:"文件删除失败原因（任务删除本身仍成功）"`
}

// ---------- 注册 ----------

// registerTools 注册首批 7 工具。只调用 scheduler 公开方法（AddURI/Start/
// Pause/Remove/Get/List），不修改调度器。
func registerTools(s *mcp.Server, sched *scheduler.Scheduler) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_tasks",
		Description: "列出下载任务，可按状态过滤（all/probing/running/merging/paused/error/done，省略=all）",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in listTasksIn) (*mcp.CallToolResult, listTasksOut, error) {
		states, err := parseStatusFilter(in.Status)
		if err != nil {
			return nil, listTasksOut{}, err
		}
		tasks := sched.List(states)
		out := make([]taskSummary, 0, len(tasks))
		for _, t := range tasks {
			out = append(out, summaryFromTask(t))
		}
		return nil, listTasksOut{Tasks: out, Total: len(out)}, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_task_status",
		Description: "查询单个下载任务的轻量状态（进度/速度/状态/错误原因/完整性校验结果）",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in getTaskStatusIn) (*mcp.CallToolResult, taskDetail, error) {
		if strings.TrimSpace(in.GID) == "" {
			return nil, taskDetail{}, fmt.Errorf("gid 不能为空")
		}
		t := sched.Get(in.GID)
		if t == nil {
			return nil, taskDetail{}, fmt.Errorf("任务 %q 不存在（用 list_tasks 查看现有任务）", in.GID)
		}
		return nil, detailFromTask(t), nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "create_task",
		Description: "创建下载任务（可先 resolve_task 探测资源）；默认创建后立即开始下载，pause=true 只创建不启动",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in createTaskIn) (*mcp.CallToolResult, createTaskOut, error) {
		uri := strings.TrimSpace(in.URI)
		if uri == "" {
			return nil, createTaskOut{}, fmt.Errorf("uri 不能为空")
		}
		// 协议前缀大小写不敏感（MAGNET:/HTTP: 形态的链接同样按协议识别）。
		if sched.BT == nil && strings.HasPrefix(strings.ToLower(uri), "magnet:") {
			return nil, createTaskOut{}, fmt.Errorf("磁力链接需要 BT 子系统（当前会话未启用 BT），请改用 http/https 直链")
		}
		if err := validateHeader(in.Header); err != nil {
			return nil, createTaskOut{}, err
		}
		// R-20261207-008 ⑤：header 经 AddURIOpts 真实透传到任务级请求头
		// （此前受理不生效）；out 同步透传（终审 B5 缺 out 参数）。
		if err := validateOut(in.Out); err != nil {
			return nil, createTaskOut{}, err
		}
		t, err := sched.AddURIOpts([]string{uri}, in.Dir, in.Out, scheduler.TaskOpts{Header: in.Header})
		if err != nil {
			return nil, createTaskOut{}, fmt.Errorf("创建任务失败: %w", err)
		}
		if !in.Pause {
			if err := sched.Start(t.ID); err != nil {
				return nil, createTaskOut{}, fmt.Errorf("启动任务 %s 失败: %w", t.ID, err)
			}
		}
		return nil, createTaskOut{GID: t.ID, Paused: in.Pause, Dir: t.Dir, Out: t.Out}, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "resolve_task",
		Description: "建任务前探测资源：HEAD（必要时回退 GET Range 0-0）获取文件大小、文件名、Content-Type 与断点续传支持",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in resolveTaskIn) (*mcp.CallToolResult, resolveTaskOut, error) {
		uri := strings.TrimSpace(in.URI)
		if uri == "" {
			return nil, resolveTaskOut{}, fmt.Errorf("uri 不能为空")
		}
		if low := strings.ToLower(uri); !strings.HasPrefix(low, "http://") && !strings.HasPrefix(low, "https://") {
			return nil, resolveTaskOut{}, fmt.Errorf("resolve_task 仅支持 http/https 直链，收到: %q", uri)
		}
		out := probeResource(ctx, uri, resolveHTTPClient())
		return nil, out, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "pause_task",
		Description: "暂停下载任务（保留已下载进度位图，continue_task 可恢复）",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in pauseTaskIn) (*mcp.CallToolResult, taskOpOut, error) {
		if strings.TrimSpace(in.GID) == "" {
			return nil, taskOpOut{}, fmt.Errorf("gid 不能为空")
		}
		if err := sched.Pause(in.GID); err != nil {
			return nil, taskOpOut{}, fmt.Errorf("暂停任务 %s 失败: %w", in.GID, err)
		}
		return nil, taskOpOut{OK: true, GID: in.GID}, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "continue_task",
		Description: "启动/恢复下载任务（新任务或 pause_task 暂停的任务）",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in continueTaskIn) (*mcp.CallToolResult, taskOpOut, error) {
		if strings.TrimSpace(in.GID) == "" {
			return nil, taskOpOut{}, fmt.Errorf("gid 不能为空")
		}
		// RV-20261213（复审 F2）：Start 对"运行槽已被占用"返回
		// scheduler.ErrAlreadyStarting；continue_task 是幂等恢复语义（任务
		// 已在跑即达成目的），故仅该错误按成功处理。
		if err := sched.Start(in.GID); err != nil && !errors.Is(err, scheduler.ErrAlreadyStarting) {
			return nil, taskOpOut{}, fmt.Errorf("恢复任务 %s 失败: %w", in.GID, err)
		}
		return nil, taskOpOut{OK: true, GID: in.GID}, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "delete_task",
		Description: "删除下载任务记录；withFiles=true 时同时删除已下载文件（磁盘文件删除失败不影响任务删除）",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in deleteTaskIn) (*mcp.CallToolResult, deleteTaskOut, error) {
		if strings.TrimSpace(in.GID) == "" {
			return nil, deleteTaskOut{}, fmt.Errorf("gid 不能为空")
		}
		t := sched.Get(in.GID)
		if t == nil {
			return nil, deleteTaskOut{}, fmt.Errorf("任务 %q 不存在（用 list_tasks 查看现有任务）", in.GID)
		}
		dir, out := t.Dir, t.Out
		if err := sched.Remove(in.GID); err != nil {
			return nil, deleteTaskOut{}, fmt.Errorf("删除任务 %s 失败: %w", in.GID, err)
		}
		res := deleteTaskOut{OK: true, GID: in.GID}
		if in.WithFiles && out != "" && dir != "" {
			dst := filepath.Join(dir, out)
			if !pathContained(dir, dst) {
				res.FilesError = fmt.Sprintf("输出路径 %q 越出保存目录，跳过文件删除", dst)
				return nil, res, nil
			}
			// R-20261207-011 加固④：有界重试删除（5 次×200ms 递增退避）——
			// 任务 done 后后台 SHA256 校验（P5 时序：Done 先于 Verified）可能仍
			// 持文件句柄，Windows 下一次性 os.Remove 报 sharing violation，
			// 此前直接落 FilesError（用户"连文件删除"在最常见的"刚完成就删"
			// 时序下失败）。NotExist 立即透传（视为已删净，不烧重试预算）。
			if err := fsutil.RemoveFileBounded(dst); err == nil {
				res.FilesDeleted = true
			} else if !os.IsNotExist(err) {
				res.FilesError = fmt.Sprintf("删除文件 %s 失败: %v", dst, err)
			}
			// 文件不存在：视为已删净，FilesDeleted 保持 false，不报错。
		}
		return nil, res, nil
	})
}

// parseStatusFilter 解析状态过滤参数；空/"all" = 不过滤。
func parseStatusFilter(s string) ([]scheduler.TaskState, error) {
	v := strings.ToLower(strings.TrimSpace(s))
	if v == "" || v == "all" {
		return nil, nil
	}
	st := scheduler.TaskState(v)
	switch st {
	case scheduler.StateProbing, scheduler.StateRunning, scheduler.StateMerging,
		scheduler.StatePaused, scheduler.StateError, scheduler.StateDone:
		return []scheduler.TaskState{st}, nil
	}
	return nil, fmt.Errorf("未知的状态过滤值 %q（可用值：all/probing/running/merging/paused/error/done）", s)
}

// summaryFromTask 任务 → 轻量状态（与 rpc taskStatus 字段口径一致：gid/totalLength/...）。
func summaryFromTask(t *scheduler.Task) taskSummary {
	return taskSummary{
		GID:     t.ID,
		URIs:    t.URIs,
		Status:  string(t.State),
		Dir:     t.Dir,
		Out:     t.Out,
		Total:   t.Total,
		Done:    t.Done,
		Speed:   t.Speed,
		Error:   t.ErrMsg,
		Kind:    t.Kind,
		Elapsed: t.ElapsedSec(),
	}
}

// detailFromTask 任务 → 完整状态。
func detailFromTask(t *scheduler.Task) taskDetail {
	return taskDetail{
		GID:        t.ID,
		URIs:       t.URIs,
		Status:     string(t.State),
		Dir:        t.Dir,
		Out:        t.Out,
		Total:      t.Total,
		Done:       t.Done,
		Speed:      t.Speed,
		Error:      t.ErrMsg,
		Kind:       t.Kind,
		Elapsed:    t.ElapsedSec(),
		StatusText: t.StatusText,
		Verified:   t.Verified,
		VerifyErr:  t.VerifyErr,
	}
}

// validateHeader 校验自定义请求头键值格式，口径与 net/http 传输层同源
// （golang.org/x/net/http/httpguts，R-20261207-008 终审收敛：header 自本批起
// 真实透传到下载引擎，此前私有副本只拒 CR/LF/NUL，值含 \x01/\x7f 等其余
// 控制字符会放行，任务在 net/http 层整体报错并被 probe failed 掩盖——与
// internal/rpc/rpc.go#buildTaskOpts 共用同一裁定，不留第二份拷贝）。
// Agent 直连面选择"严格报错"而非 rpc 的"宽松丢弃"：让调用方拿到可修正的
// 明确错误。
func validateHeader(h map[string]string) error {
	for k, v := range h {
		if !httpguts.ValidHeaderFieldName(k) {
			return fmt.Errorf("非法请求头名 %q（仅允许 RFC 7230 token 字符）", k)
		}
		if !httpguts.ValidHeaderFieldValue(v) {
			return fmt.Errorf("请求头 %q 的值含非法控制字符（换行/NUL/DEL 等）", k)
		}
	}
	return nil
}

// pathContained 判断 path 是否严格落在 dir 内（防 Out 携带 .. 越目录删除）。
func pathContained(dir, path string) bool {
	cleanDir := filepath.Clean(dir) + string(os.PathSeparator)
	cleanPath := filepath.Clean(path)
	return cleanPath != filepath.Clean(dir) && strings.HasPrefix(cleanPath, cleanDir)
}

// validateOut 校验 create_task 的 out 参数为纯文件名（R-20261207-008 ⑤）：
// 禁路径分隔符/盘符/父目录分量，防 out 携带 ../ 或绝对路径把产物写越出下载目录；
// R-20261207-011 加固⑤：补拒 Windows 保留设备名（CON/NUL/COM1-9/LPT1-9 等，
// 含 CON.txt 带扩展名形态——out=NUL 会静默丢数据、COM1 写串口）与末尾点/
// 空格（Win32 剥离语义落盘名与请求名不一致）。保留名裁定与 cmd/XDownload
// extload.go validExtID 共用 internal/fsutil 单一来源。
// 空串合法（由 URL/服务端推导默认名）。
func validateOut(out string) error {
	if out == "" {
		return nil
	}
	if out != filepath.Base(filepath.Clean(out)) ||
		strings.ContainsAny(out, `/\`) || strings.ContainsRune(out, ':') {
		return fmt.Errorf("非法输出文件名 %q（out 必须为纯文件名，不可含路径分隔符/盘符/..）", out)
	}
	switch out {
	case ".", "..":
		return fmt.Errorf("非法输出文件名 %q", out)
	}
	if fsutil.IsWindowsReservedName(out) || fsutil.HasWindowsProhibitedTail(out) {
		return fmt.Errorf("非法输出文件名 %q（Windows 保留设备名或末尾点/空格不可用作文件名）", out)
	}
	return nil
}
