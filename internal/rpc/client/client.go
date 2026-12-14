// Package client 提供 XDownload 运行实例的轻量 JSON-RPC HTTP 客户端。
// R-20261205-005：CLI 子命令族（add/tasks/task/pause/start/remove/wait/probe）
// 通过本包控制已运行的 XDownload 实例——CLI 不启动第二个 GUI 进程。
//
// 鉴权与服务端（internal/rpc）对齐：Header `Authorization: Bearer <token>`，
// 兼容 `?token=` 与 params 首参 token 形态（本包统一走 Bearer 头）。
// 地址默认 http://127.0.0.1:16800/jsonrpc（与 config.RPC 默认值一致）。
package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// DefaultEndpoint 与引擎默认监听（config.RPC 默认 127.0.0.1:16800）对齐。
const DefaultEndpoint = "http://127.0.0.1:16800/jsonrpc"

// ErrNotRunning —— RPC 端点不可达（实例未运行 / 端口不对）。
// CLI 据此输出中文提示并退出非 0（errors.Is 判定）。
var ErrNotRunning = errors.New("rpc endpoint unreachable")

// ErrUnauthorized —— 实例在运行但 token 不匹配（典型：实例以 --rpc-token 显式注入）。
var ErrUnauthorized = errors.New("rpc unauthorized")

// RPCError 是服务端返回的 JSON-RPC 业务错误（如 gid 不存在）。
type RPCError struct {
	Code    int
	Message string
}

func (e *RPCError) Error() string { return fmt.Sprintf("RPC 错误(code=%d): %s", e.Code, e.Message) }

// Client 是面向单个运行实例的 JSON-RPC 客户端。
type Client struct {
	endpoint string
	token    string
	http     *http.Client
	id       int
}

// New 构造客户端；endpoint 为空时用 DefaultEndpoint。
func New(endpoint, token string) *Client {
	if strings.TrimSpace(endpoint) == "" {
		endpoint = DefaultEndpoint
	}
	return &Client{
		endpoint: endpoint,
		token:    token,
		http:     &http.Client{Timeout: 8 * time.Second},
	}
}

// Endpoint 返回当前端点（诊断输出用）。
func (c *Client) Endpoint() string { return c.endpoint }

// rpcRequest 与服务端 jsonRpcRequest 线格式一致（params 为任意值数组）。
type rpcRequest struct {
	ID     string `json:"id"`
	Method string `json:"method"`
	Params []any  `json:"params,omitempty"`
}

type rpcErrorBody struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	Result json.RawMessage `json:"result"`
	Error  *rpcErrorBody   `json:"error"`
}

// call 执行一次 JSON-RPC 调用：POST + Bearer 鉴权；返回 Result 原始 JSON。
func (c *Client) call(method string, params []any) (json.RawMessage, error) {
	c.id++
	body, err := json.Marshal(rpcRequest{ID: fmt.Sprintf("cli-%d", c.id), Method: method, Params: params})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		// 连接层失败 = 实例未运行 / 端口不可达（CLI 的“实例未运行”判定依据）
		return nil, fmt.Errorf("%w: %v", ErrNotRunning, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, fmt.Errorf("%w (token 与运行实例不匹配)", ErrUnauthorized)
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("RPC HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var r rpcResponse
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return nil, fmt.Errorf("RPC 响应解析失败: %w", err)
	}
	if r.Error != nil {
		// 服务端约定：鉴权失败统一回 code=-32600（internal/rpc.dispatch fail(-32600,
		// "unauthorized")，HTTP 层仍是 200）——映射为 ErrUnauthorized，让 CLI 能把
		// "实例在跑但 token 不符" 与 "实例未运行" 精确区分开。
		if r.Error.Code == -32600 {
			return nil, fmt.Errorf("%w: %s", ErrUnauthorized, r.Error.Message)
		}
		return nil, &RPCError{Code: r.Error.Code, Message: r.Error.Message}
	}
	return r.Result, nil
}

// callString 调用返回纯字符串结果的方法（add/remove/pause/unpause）。
func (c *Client) callString(method string, params []any) (string, error) {
	raw, err := c.call(method, params)
	if err != nil {
		return "", err
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", fmt.Errorf("RPC 结果解析失败: %w", err)
	}
	return s, nil
}

// addOpts 组装 aria2.addUri 的可选参数对象；dir/out 均空时返回 nil
// （不携带 opts 参数，贴近 aria2 线格式 addUri(secret, uris[, options])）。
func addOpts(dir, out string) []any {
	if dir == "" && out == "" {
		return nil
	}
	opts := map[string]string{}
	if dir != "" {
		opts["dir"] = dir
	}
	if out != "" {
		opts["out"] = out
	}
	return []any{opts}
}

// AddUri 添加任务（aria2.addUri），返回新任务 gid。
func (c *Client) AddUri(uris []string, dir, out string) (string, error) {
	if len(uris) == 0 {
		return "", errors.New("no uri")
	}
	return c.callString("aria2.addUri", append([]any{uris}, addOpts(dir, out)...))
}

// TellStatus 查询单任务状态（aria2.tellStatus）。
// 结果字段与 internal/rpc.taskStatus 对齐：gid/status/totalLength/completedLength/
// downloadSpeed/dir/files/errorMessage/statusText（数值均为字符串）。
// R-20261207-014：服务端 status 为 aria2 标准词表，此处规整回内部词表
// （complete→done/active→running/waiting→paused）供 CLI 契约消费。
func (c *Client) TellStatus(gid string) (map[string]any, error) {
	return c.taskMap("aria2.tellStatus", []any{gid})
}

// TellActive 活动中任务（aria2.tellActive）。
func (c *Client) TellActive() ([]map[string]any, error) {
	return c.taskList("aria2.tellActive")
}

// TellWaiting 暂停/等待任务（aria2.tellWaiting）。
func (c *Client) TellWaiting() ([]map[string]any, error) {
	return c.taskList("aria2.tellWaiting")
}

// TellStopped 已结束任务（aria2.tellStopped：done + error）。
func (c *Client) TellStopped() ([]map[string]any, error) {
	return c.taskList("aria2.tellStopped")
}

// FilesOf 把 aria2.tellStatus 结果里的 files 数组规整为 [{path,size}]——size 取
// files[].length（服务端数值字符串口径不变），缺失字段按空串。无 files 字段
// 返回空数组（JSON 落 "[]" 而非 null）。纯函数：ListFiles 与 CLI 的任务详情
// 共用这一份规整逻辑（R-20261207 终审：消除 cmd/xd-tools 内的平行实现）。
func FilesOf(t map[string]any) []map[string]any {
	files, ok := t["files"].([]any)
	if !ok {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(files))
	for _, f := range files {
		fm, ok := f.(map[string]any)
		if !ok {
			continue
		}
		path, _ := fm["path"].(string)
		size, _ := fm["length"].(string)
		out = append(out, map[string]any{"path": path, "size": size})
	}
	return out
}

// ListFiles 取任务文件清单（R-20261207-006）：复用既有 aria2.tellStatus RPC 方法，
// files 规整见 FilesOf。单文件任务返回单元素；BT 多文件任务逐文件列出。
// 本方法只读 client 层，internal/rpc 服务端契约未动。
func (c *Client) ListFiles(gid string) ([]map[string]any, error) {
	t, err := c.TellStatus(gid)
	if err != nil {
		return nil, err
	}
	return FilesOf(t), nil
}

// GlobalStat 全局统计（aria2.getGlobalStat）：numActive/numWaiting/numStopped/
// downloadSpeed/uploadSpeed（字符串）。CLI 用作实例存活探测与 tasks 汇总行。
func (c *Client) GlobalStat() (map[string]any, error) {
	raw, err := c.call("aria2.getGlobalStat", nil)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("RPC 结果解析失败: %w", err)
	}
	return m, nil
}

// Remove 删除任务（aria2.remove）。
func (c *Client) Remove(gid string) error {
	_, err := c.callString("aria2.remove", []any{gid})
	return err
}

// Pause 暂停任务（aria2.pause）。
func (c *Client) Pause(gid string) error {
	_, err := c.callString("aria2.pause", []any{gid})
	return err
}

// Unpause 恢复任务（aria2.unpause）。
func (c *Client) Unpause(gid string) error {
	_, err := c.callString("aria2.unpause", []any{gid})
	return err
}

// normalizeStatus aria2 标准状态 → 内部状态词表（R-20261207-014）。
// 服务端透出层自本需求起按 aria2 标准词表输出（done→complete、
// probing/running/merging→active），而 CLI（cmd/**，按内部词表 done/running/
// paused/error 分支与展示）依赖入站为内部词表——客户端层统一规整：
// complete→done、active→running、waiting→paused（真实 aria2 队列态的对称映射）；
// error/paused 及历史内部词表（done/running/probing/merging，兼容老实例）原样透传。
func normalizeStatus(s string) string {
	switch s {
	case "complete":
		return "done"
	case "active":
		return "running"
	case "waiting":
		return "paused"
	}
	return s
}

// normalizeTaskStatus 原位规整任务对象 status 字段（缺失/非字符串跳过）。
func normalizeTaskStatus(m map[string]any) {
	if m == nil {
		return
	}
	if v, ok := m["status"].(string); ok {
		m["status"] = normalizeStatus(v)
	}
}

// taskMap 调用返回单个任务对象的方法。
func (c *Client) taskMap(method string, params []any) (map[string]any, error) {
	raw, err := c.call(method, params)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("RPC 结果解析失败: %w", err)
	}
	normalizeTaskStatus(m) // R-20261207-014：aria2 标准词表 → 内部词表
	return m, nil
}

// taskList 调用返回任务数组的方法。
func (c *Client) taskList(method string) ([]map[string]any, error) {
	raw, err := c.call(method, nil)
	if err != nil {
		return nil, err
	}
	var list []map[string]any
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("RPC 结果解析失败: %w", err)
	}
	for _, m := range list {
		normalizeTaskStatus(m) // R-20261207-014：aria2 标准词表 → 内部词表
	}
	return list, nil
}
