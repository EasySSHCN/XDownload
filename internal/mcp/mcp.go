// Package mcp 将 XDownload 的任务管理面以 MCP（Model Context Protocol）
// 暴露给 AI Agent 生态（R-20261207-002，参照 gopeed pkg/mcpserver §2.4）。
//
// 双传输形态：
//   - NewHTTPHandler：HTTP Streamable（SSE 流式），Bearer token 常时（constant-time）
//     校验，自实现 helper（不 import internal/rpc）；
//   - NewStdio：stdio 传输（本地信任通道，token 仅预留参数）。
//
// 首批 7 工具：list_tasks / get_task_status / create_task / resolve_task /
// pause_task / continue_task / delete_task。只调用 internal/core/scheduler
// 公开方法，不修改调度器。
package mcp

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xdownload/xdownload/internal/core/scheduler"
)

// serverImpl MCP 服务器身份（协议层 initialize 应答）。
var serverImpl = &mcp.Implementation{
	Name:        "xdownload",
	Title:       "XDownload",
	Description: "XDownload 多协议下载器的 MCP 管理面：创建/查询/暂停/恢复/删除下载任务",
	Version:     "0.1.0",
}

// serverInstructions 给 Agent 客户端的使用说明（initialize 应答携带）。
const serverInstructions = "XDownload 下载管理工具集。" +
	"创建任务用 create_task（可先 resolve_task 探测资源大小/文件名）；" +
	"list_tasks 按状态过滤任务；get_task_status 查询单任务进度；" +
	"pause_task/continue_task 暂停与恢复；delete_task 删除任务（可选连同文件）。" +
	"任务状态取值：probing/running/merging/paused/error/done。"

// newMCPServer 构建注册好首批 7 工具的 mcp.Server（HTTP 与 stdio 共用）。
func newMCPServer(sched *scheduler.Scheduler, token string) *mcp.Server {
	// token：HTTP 形态在传输层强制校验；stdio 为本地信任通道不校验，
	// 参数保留仅为两形态 API 对称（接线点见 docs/dev/R-20261207-002）。
	s := mcp.NewServer(serverImpl, &mcp.ServerOptions{Instructions: serverInstructions})
	registerTools(s, sched)
	return s
}

// NewHTTPHandler 返回 XDownload 的 MCP HTTP 入口（Streamable HTTP / SSE 流式形态）。
//
// 每个请求先过 Bearer token 常时校验（crypto/subtle 自实现，防时序攻击），
// 校验失败统一 401 + WWW-Authenticate。token 为空串时进入本地信任模式
// （放行全部请求，接线方须仅绑定回环地址，见实施报告）。
// 挂载路径由调用方决定（如 mux.Handle("/mcp", mcp.NewHTTPHandler(sched, token))）。
func NewHTTPHandler(sched *scheduler.Scheduler, token string) http.Handler {
	srv := newMCPServer(sched, token)
	// getServer 恒返回同一 server：SDK 侧一个 Server 可承载多会话。
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !bearerAuthorized(r, token) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="xdownload-mcp"`)
			http.Error(w, "unauthorized: missing or invalid bearer token", http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	})
}

// NewStdio 以 stdio 传输运行 MCP server（阻塞直至 stdin 关闭或传输出错）。
// 典型接线：go func() { _ = mcp.NewStdio(sched, "") }()。
func NewStdio(sched *scheduler.Scheduler, token string) error {
	s := newMCPServer(sched, token)
	return s.Run(context.Background(), &mcp.StdioTransport{})
}

// bearerAuthorized 校验请求的 Bearer token；token 为空串 = 本地信任模式放行。
func bearerAuthorized(r *http.Request, token string) bool {
	if token == "" {
		return true
	}
	h := r.Header.Get("Authorization")
	const prefix = "Bearer "
	// scheme 名按 RFC 7235 大小写不敏感；前缀本身非机密，常规比较安全。
	if len(h) <= len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return false
	}
	return constantTimeTokenEqual(h[len(prefix):], token)
}

// constantTimeTokenEqual 常时时间比较两个 token（防时序侧信道），
// 自实现 helper，不 import internal/rpc。
func constantTimeTokenEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// toolNames 首批 7 工具清单（ToolNames 导出供测试与文档核对）。
var toolNames = []string{
	"list_tasks",
	"get_task_status",
	"create_task",
	"resolve_task",
	"pause_task",
	"continue_task",
	"delete_task",
}

// ToolNames 返回本包注册的全部 MCP 工具名。
func ToolNames() []string {
	out := make([]string, len(toolNames))
	copy(out, toolNames)
	return out
}
