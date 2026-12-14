// Package rpc serves an aria2-compatible JSON-RPC subset (HTTP + WebSocket)
// so AriaNg/Motrix frontends can manage XDownload directly (design §3.4).
package rpc

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/xdownload/xdownload/internal/config"
	"github.com/xdownload/xdownload/internal/core/bt"
	"github.com/xdownload/xdownload/internal/core/hls"
	"github.com/xdownload/xdownload/internal/core/metalink"
	"github.com/xdownload/xdownload/internal/core/scheduler"
	"github.com/xdownload/xdownload/internal/core/segmenter"
	"github.com/xdownload/xdownload/internal/sysutil"
	"github.com/xdownload/xdownload/internal/ui/xtheme"
	"github.com/xdownload/xdownload/internal/ytdlp"
	"golang.org/x/net/http/httpguts"
)

// Server is the RPC endpoint bound to 127.0.0.1 by default.
type Server struct {
	mu    sync.Mutex
	sched *scheduler.Scheduler
	token string
	ln    net.Listener
	http  *http.Server
	mux   *http.ServeMux

	// AuthRead=true 时读接口（tell*/getGlobalStat 等）同样要求 token 鉴权。
	// 由入口在显式传入 --rpc-token（桌面壳/Android 壳/网关部署）时开启，
	// 防止引擎经反向代理公网暴露后任务元数据被匿名读；未开启时保持旧行为。
	AuthRead bool

	// R-20261212-006：token 来源与来源文件路径，仅用于 401 诊断——
	// 响应体带 token-source=，日志额外打实际文件路径与期望 token 前 4 位。
	// 入口（cmd/XDownload）在 rpc.New 之后赋值；空值时 401 文案保持旧的 "unauthorized"。
	TokenSource string
	TokenFile   string

	// ShellHooks 供桌面壳/宿主注入：配置持久化与默认目录查询
	DownloadsDir func() string
	SetUiTheme   func(string) error
	GetUiTheme   func() string
	OpenPath     func(string) error
	BrowseDir    func() (string, error)

	// 升级 hooks（v1.0）
	CheckUpdate func() (map[string]any, bool, error)
	UpdateNow   func() (string, error)
	// UPDPROG-20261209：升级实时进度快照（前端横幅进度条 400ms 轮询）。
	UpdateProgress func() any
	Extra          func() map[string]any

	// 皮肤 hooks
	ListThemes    func() []string
	ActivateTheme func(string) error
	// H-75/H-76（.xtheme 皮肤包）：安装/卸载入口由 main 注入（dataDir 与 app 版本在入口侧持有），
	// 方法名沿用既有 xdownload.* 风格；为 nil 时对应方法返回 -2（与其它 hook 一致）。
	InstallTheme func(zipPath string, force bool) (*xtheme.Theme, error)
	RemoveTheme  func(id string) error

	// 配置/系统 hooks（设置页）
	GetConfig     func() map[string]any
	SaveConfig    func(map[string]any) error
	SetAutoLaunch func(bool) error
	// CreateShortcut 创建系统快捷方式（SC-20261128）：kind = "desktop" | "quicklaunch"
	CreateShortcut func(kind string) error

	// 反馈/遥测 hooks
	SendFeedback  func(contact, fbType, body string) error
	SendTelemetry func()

	// FILEDL-20261203（A 段）：网关代下文件回传 —— /file?taskId=<gid> 路由按
	// TaskFile 解析任务产物绝对路径。实现约束：路径只能来自已登记任务
	// （scheduler.Get → Dir+Out），无任意路径遍历面；BT 多文件任务由实现方拒绝。
	TaskFile func(gid string) (path string, err error)

	// GWSRV-QUOTA-20261203：网关代下空间配额。QuotaBytes<=0 = 不限（桌面默认），
	// 仅网关部署经 --quota-gb 显式开启；QuotaDir 为统计/水位检查目录（downloads）。
	QuotaBytes int64
	QuotaDir   string

	// GWSRV-ADMIN-20261203：网关管理端点注入的暂停开关（nil = 永不暂停）。
	// paused=true 时 addUri 一律拒绝（现有任务继续跑完），由 /admin/pause 控制。
	GatewayPaused func() bool

	// R-20261205-009 契约A：全局同名冲突策略 hook（main 接线
	// `rpcSrv.ConflictPolicy = func() string { return cfg.Download.ConflictPolicy }`；
	// 未接线时回退 config.Defaults() 的 "rename"）。任务级 xd-conflict 选项优先。
	ConflictPolicy func() string

	// R-20261205-013 契约B：文件关联 RPC 接线（nil 时直调 sysutil 导出实现；
	// 测试可注入 mock 验证方法注册与错误透传）。
	RegisterFileAssoc   func() error
	UnregisterFileAssoc func() error

	// R-20261205-015：视频站解析桥接（yt-dlp 外部进程）。
	// nil = 未接线；Enabled()=false = 未启用——两种情形 addUri 都完全跳过桥接，
	// 与引入前零行为差异（判定集中在 tryYtdlp 首行）。
	Ytdlp *ytdlp.Resolver
}

// errGatewayPaused 供 addUri 入口返回统一错误码。
const errGatewayPaused = "gateway_paused: downloads temporarily disabled by administrator"

// jsonRpcRequest is the aria2 wire request; params may carry a leading token.
type jsonRpcRequest struct {
	ID     json.RawMessage   `json:"id"`
	Method string            `json:"method"`
	Params []json.RawMessage `json:"params,omitempty"`
}

// jsonRpcError aria2 线格式错误对象；R-20261205-009 契约A起支持 data 载荷
// （file-exists 冲突应答），不带 data 的旧错误形态不受影响。
type jsonRpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type jsonRpcResponse struct {
	ID     json.RawMessage `json:"id"`
	Result any             `json:"result,omitempty"`
	Error  *jsonRpcError   `json:"error,omitempty"`
}

// New builds a Server; token gates every mutating call.
func New(sched *scheduler.Scheduler, token string) *Server {
	return &Server{sched: sched, token: token}
}

// Listen binds the RPC listener.
func (s *Server) Listen(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	s.ln = ln
	return nil
}

// ServeMux serves the provided mux on the bound listener (blocking).
func (s *Server) ServeMux(mux *http.ServeMux) error {
	s.mux = mux
	s.http = &http.Server{Handler: mux}
	return s.http.Serve(s.ln)
}

// Serve runs the built-in mux (blocking; call Listen first).
func (s *Server) Serve() error {
	mux := http.NewServeMux()
	mux.HandleFunc("/jsonrpc", s.handleHTTP)
	mux.HandleFunc("/rpc", s.handleHTTP) // aria2 websocket alias
	s.http = &http.Server{Handler: mux}
	return s.http.Serve(s.ln)
}

// Close stops serving.
func (s *Server) Close() error {
	if s.http != nil {
		return s.http.Close()
	}
	return nil
}

// GWSRV-QUOTA-20261203：downloads 目录已用字节统计（WalkDir 累加；文件数千级可接受，
// quotaStatus 每 30s 由 WebUI 拉取一次，addUri 每次调用 walk 一次——频率均低）。
func dirSize(root string) int64 {
	var n int64
	if root == "" {
		return 0
	}
	_ = filepath.WalkDir(root, func(_ string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // 不可读条目跳过（不阻断统计）
		}
		if !d.IsDir() {
			if info, err := d.Info(); err == nil {
				n += info.Size()
			}
		}
		return nil
	})
	return n
}

// quotaCheck 在任务创建入口（aria2.addUri / xdownload.addUri）前置执行：
// ① 物理磁盘水位硬保护：downloads 所在盘剩余 < 1GB 无条件拒绝（防配额外写满）；
// ② 配额：已用 + 新任务预估 > 配额 → 拒绝。预估 = 首个可测 HTTP URI 的远端
//
//	Content-Length（HEAD / Range GET 双探）；BT/磁力与无法探测的按 0 计。
//
// R-20261207-009：探测请求携带任务级自定义头（防盗链直链的配额预估同样需要
// Referer/UA）；headers 为 nil/空时缺省仍用原 UA，零行为。
// 返回错误消息已含已用/预估/配额数字与释放指引，WebUI 直接展示。
func (s *Server) quotaCheck(uris []string, taskHeaders map[string]string) error {
	if s.QuotaBytes <= 0 || s.QuotaDir == "" {
		return nil // 不限（桌面默认）
	}
	if total, free, _ := diskSpaceInfo(s.QuotaDir); total > 0 && free < 1<<30 {
		return fmt.Errorf("disk almost full: only %d MB free on server — download refused", free>>20)
	}
	used := dirSize(s.QuotaDir)
	est := estimateRemoteSize(uris, taskHeaders)
	if used+est > s.QuotaBytes {
		return fmt.Errorf("quota_exceeded: server storage used %s (+%s new task) / quota %s — delete finished tasks to free space",
			fmtSize(used), fmtSize(est), fmtSize(s.QuotaBytes))
	}
	return nil
}

// estimateRemoteSize 探测首个 HTTP(S) URI 的远端总大小：先 HEAD 取
// Content-Length / Content-Range，失败降级 GET Range bytes=0-0 取总长。
// BT/磁力（magnet: 等）与非 HTTP 协议按 0 计；4s 超时、探测失败不阻断
// 创建（仅退化为「已用 ≥ 配额」水位语义）。
// R-20261207-009：先叠加任务级自定义头，未携带 User-Agent 时缺省仍用原 UA
// （"XDownload/1.3"，历史命名 UA 放行行为不变）；Range 控制头后置优先。
func estimateRemoteSize(uris []string, taskHeaders map[string]string) int64 {
	client := &http.Client{Timeout: 4 * time.Second}
	for _, raw := range uris {
		u := strings.TrimSpace(raw)
		low := strings.ToLower(u)
		if u == "" || strings.HasPrefix(low, "magnet:") || strings.HasPrefix(low, "bitcoin:") {
			continue
		}
		if !strings.HasPrefix(low, "http://") && !strings.HasPrefix(low, "https://") {
			continue
		}
		if req, err := http.NewRequest(http.MethodHead, u, nil); err == nil {
			// 命名 UA：部分测速/静态源（如 download.thinkbroadband.com）对 Go 默认
			// UA 直接 403，命名 UA 放行（实测 200 + Content-Length）。
			// R-20261207-009：任务携带 User-Agent 时覆盖缺省命名 UA。
			segmenter.ApplyTaskHeaders(req.Header, taskHeaders)
			if req.Header.Get("User-Agent") == "" {
				req.Header.Set("User-Agent", "XDownload/1.3 (+https://xdownload.cn)")
			}
			if resp, err := client.Do(req); err == nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1))
				resp.Body.Close()
				if resp.ContentLength > 0 {
					return resp.ContentLength
				}
				if n, ok := parseContentRangeTotal(resp.Header.Get("Content-Range")); ok {
					return n
				}
			}
		}
		if req, err := http.NewRequest(http.MethodGet, u, nil); err == nil {
			segmenter.ApplyTaskHeaders(req.Header, taskHeaders)
			if req.Header.Get("User-Agent") == "" {
				req.Header.Set("User-Agent", "XDownload/1.3 (+https://xdownload.cn)")
			}
			// 三级降级：Range GET（206/Content-Range）→ 服务器拒绝 Range（403 等）
			// 时直接普通 GET——多数反探测端点（如 cloudflare speed）对 HEAD/Range
			// 403 但放行普通 GET，200 + Content-Length 即总长；LimitReader(64)
			// 读 64 字节即断开，带宽代价一次 RTT。（历史实现：单个普通 GET，
			// 无 Range 头——保持零行为。）
			if resp, err := client.Do(req); err == nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64))
				resp.Body.Close()
				if n, ok := parseContentRangeTotal(resp.Header.Get("Content-Range")); ok {
					return n
				}
				if resp.StatusCode == http.StatusOK && resp.ContentLength > 0 {
					return resp.ContentLength
				}
			}
		}
		return 0 // 第一个 HTTP URI 测不出总长 → 按 0 计（镜像 URI 不再重复探测）
	}
	return 0
}

// parseContentRangeTotal 解析 "bytes 0-0/12345" → 12345。
func parseContentRangeTotal(cr string) (int64, bool) {
	i := strings.LastIndexByte(cr, '/')
	if i < 0 {
		return 0, false
	}
	total, err := strconv.ParseInt(strings.TrimSpace(cr[i+1:]), 10, 64)
	if err != nil || total <= 0 {
		return 0, false
	}
	return total, true
}

// fmtSize 字节人性化（quota 错误消息/前端展示共用）。
// XDR2-FIX：slice 不能声明为 const（编译错），改 var——语义不变。
func fmtSize(n int64) string {
	var u = []string{"B", "KB", "MB", "GB", "TB"}
	v := float64(n)
	i := 0
	for v >= 1024 && i < len(u)-1 {
		v /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", v, u[i])
}

// tokenEqual compares secrets in constant time (R-20261207-007,参照
// gopeed constantTimeTokenEqual 思路自研)以消除 token 比较的时序侧信道。
func tokenEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func (s *Server) authorized(r *http.Request, params []json.RawMessage) bool {
	// Header Bearer
	if h := r.Header.Get("Authorization"); tokenEqual(h, "Bearer "+s.token) {
		return true
	}
	// aria2 compat: ?token=xxx
	if tokenEqual(r.URL.Query().Get("token"), s.token) {
		return true
	}
	// params[0] == "token:xxx"
	if len(params) > 0 {
		var p string
		if json.Unmarshal(params[0], &p) == nil && tokenEqual(p, "token:"+s.token) {
			return true
		}
	}
	return false
}

// HandleHTTP serves one JSON-RPC request (exported so the embedding
// process can mount the RPC on its own mux alongside WebUI routes).
func (s *Server) HandleHTTP(w http.ResponseWriter, r *http.Request) {
	s.handleHTTP(w, r)
}

func (s *Server) handleHTTP(w http.ResponseWriter, r *http.Request) {
	// CORS：仅回显来源（页面/扩展均在本机，token 鉴权兜底）
	if origin := r.Header.Get("Origin"); origin != "" {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Allow-Headers", "Authorization,Content-Type")
		w.Header().Set("Access-Control-Allow-Methods", "POST,OPTIONS")
	}
	if r.Method == http.MethodOptions {
		return
	}
	var req jsonRpcRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, nil, -32700, "parse error")
		return
	}
	resp := s.dispatch(r, &req)
	w.Header().Set("Content-Type", "application/json")
	// RPCPANIC-20261202：序列化失败（如 NaN/Inf）会让响应凭空消失（200+0 字节），
	// 必须落盘才能定位。
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		LogfPanic("RPC encode %s: %v", req.Method, err)
	}
}

func (s *Server) dispatch(r *http.Request, req *jsonRpcRequest) (resp *jsonRpcResponse) {
	// RPCPANIC-20261202：handler panic 捕获落盘（windowsgui 无 stderr，net/http
	// 默认吞掉栈 → 0 字节 200 假象；此处转错误响应 + 完整栈进 xdownload.log）。
	defer func() {
		if e := recover(); e != nil {
			buf := make([]byte, 1<<16)
			n := runtime.Stack(buf, false)
			LogfPanic("RPC panic %s: %v\n%s", req.Method, e, buf[:n])
			resp = &jsonRpcResponse{ID: req.ID, Error: &jsonRpcError{Code: -32603, Message: fmt.Sprintf("internal panic: %v", e)}}
		}
	}()
	fail := func(code int, msg string) *jsonRpcResponse {
		return &jsonRpcResponse{ID: req.ID, Error: &jsonRpcError{Code: code, Message: msg}}
	}
	// 契约C（一行级修正）：写操作判定先剥 "aria2." 前缀再判断——
	// 旧写法对 "aria2.tellStatus"/"aria2.getGlobalStat" 前缀形态误判为写操作，
	// 导致 aria2 兼容前端匿名读被要求 token；xdownload.* 自有方法语义不变。
	m := strings.TrimPrefix(req.Method, "aria2.")
	mutating := !strings.HasPrefix(m, "tell") && m != "getGlobalStat"
	// AUTH-READ-20261202：AuthRead 开启时（--rpc-token 显式注入），读接口同样要求
	// token；未开启时保持旧行为（仅 mutating 鉴权，本机无 token 依赖场景不回归）。
	needAuth := mutating || s.AuthRead
	if needAuth && !s.authorized(r, req.Params) {
		// R-20261212-006：401 必须能自证"引擎用的是哪份 token"——
		// 响应体带 token-source=（调用方可直接看到来源），日志带实际文件路径 + 期望 token 前 4 位。
		if s.TokenSource != "" {
			LogfAuth("RPC 401 %s token-source=%s token-file=%s expect=%s... len=%d",
				req.Method, s.TokenSource, s.TokenFile, tokenPrefix4(s.token), len(s.token))
		}
		return fail(-32600, s.unauthorizedMessage())
	}
	params := req.Params
	// beta-1 内测修复（aria2 官方 token 形态兼容）：params[0]="token:xxx" 的剥离
	// 与 needAuth 无关——读方法（tellStatus 等）不鉴权但同样要剥，否则
	// getStr(0) 把 "token:xxx" 当 gid 查任务（实测 aria2.tellStatus 全数 gid not found）。
	if len(params) > 0 {
		var p string
		if json.Unmarshal(params[0], &p) == nil && strings.HasPrefix(p, "token:") {
			params = params[1:]
		}
	}
	getStr := func(i int) string {
		if i < len(params) {
			var s string
			json.Unmarshal(params[i], &s)
			return s
		}
		return ""
	}
	switch req.Method {
	case "aria2.addUri":
		// GWSRV-ADMIN-20261203：网关管理端 pause 开关——拒绝新任务（现有任务继续）
		if s.GatewayPaused != nil && s.GatewayPaused() {
			return fail(-32001, errGatewayPaused)
		}
		var uris []string
		dir, out := "", ""
		conflict := ""
		topts := scheduler.TaskOpts{}
		if len(params) > 0 {
			// aria2 协议：params[0]=uris 数组，params[1]=opts 对象（含 dir/out）
			json.Unmarshal(params[0], &uris)
			if len(params) > 1 {
				var opts map[string]any
				if json.Unmarshal(params[1], &opts) == nil {
					if v, ok := opts["dir"].(string); ok {
						dir = v
					}
					if v, ok := opts["out"].(string); ok {
						out = v
					}
					// R-20261205-009 契约A：任务级同名冲突策略（未传用全局策略）
					if v, ok := opts["xd-conflict"].(string); ok {
						conflict = v
					}
					// R-20261207-009：aria2 标准 options 三键（user-agent/referer/
					// header）解析为任务级请求头；不带这些键的 addUri 解析结果
					// 为空 TaskOpts，与原有路径零行为差异（AriaNg 兼容）。
					ua, _ := opts["user-agent"].(string)
					ref, _ := opts["referer"].(string)
					var headerList []string
					if arr, ok := opts["header"].([]any); ok {
						for _, it := range arr {
							if sv, ok2 := it.(string); ok2 {
								headerList = append(headerList, sv)
							}
						}
					}
					topts = buildTaskOpts(ua, ref, headerList)
				}
			}
		}
		// aria2 also accepts base64 of uri list
		if len(uris) == 0 && len(params) > 0 {
			var b64 string
			if json.Unmarshal(params[0], &b64) == nil {
				if raw, err := base64.StdEncoding.DecodeString(b64); err == nil {
					json.Unmarshal(raw, &uris)
				}
			}
		}
		// R-20261205-015：视频站解析桥接——命中（enabled 且单条白名单地址）时
		// 由 yt-dlp 解析成直链后接管建任务；未命中返回 handled=false，后续路径与
		// 引入前完全一致（解析出 uris 之后、quotaCheck 之前挂载）。
		if resp, handled := s.tryYtdlp(req.ID, uris, dir, out, conflict, topts); handled {
			return resp
		}
		// GWSRV-QUOTA-20261203：创建入口配额/磁盘水位前置检查（解析出 uris 后——
		// HTTP 任务按远端 Content-Length 预估计入配额；R-20261207-009：探测
		// 请求携带任务级自定义头，防盗链直链的配额预估计同样需要 Referer/UA）
		if err := s.quotaCheck(uris, topts.Header); err != nil {
			return fail(-32001, err.Error())
		}
		// R-20261205-009 契约A + R-20261205-007：同名冲突预检 + m3u8 识别/改名
		//（R-20261207-009：识别探测携带任务头，防盗链清单直链同样可识别）
		finalOut, isHLS, probeCT, conflictResp := s.prepareAdd(req.ID, uris, dir, out, conflict, topts.Header)
		if conflictResp != nil {
			return conflictResp
		}
		// H-04：把 m3u8 探测同一次响应里的 Content-Type 传给调度层——
		// 命 application/metalink4+xml 时 AddURI 会先取清单再展开多镜像；
		// 非 metalink 类型下该字段不参与任何判定（零行为差异）。
		topts.MetaLinkContentType = probeCT
		// H-04b：AddURIMulti 返回本次建成的全部任务（一个 metalink 文档含多个
		// <file> 时会展开成多个任务）；aria2.addUri 协议只回一个 gid，因此这里
		// **只返回首个任务的 gid**，其余任务靠 Task.MetaLinkGroup 反查。
		var tasks []*scheduler.Task
		var err error
		if isHLS {
			var t *scheduler.Task
			t, err = s.sched.AddHLSOpts(uris, dir, finalOut, topts) // 探测识别的 m3u8（无后缀形态）
			if err == nil {
				tasks = []*scheduler.Task{t}
			}
		} else {
			tasks, err = s.sched.AddURIMulti(uris, dir, finalOut, topts) // 后缀识别在 AddURI 内自动路由 AddHLS
		}
		if err != nil {
			return fail(-1, err.Error())
		}
		if len(tasks) == 0 {
			return fail(-1, "no uri")
		}
		for _, nt := range tasks {
			s.sched.Start(nt.ID)
		}
		return &jsonRpcResponse{ID: req.ID, Result: tasks[0].ID}
	case "aria2.remove", "aria2.forceRemove":
		if err := s.sched.Remove(getStr(0)); err != nil {
			return fail(-1, err.Error())
		}
		return ok(req.ID, getStr(0))
	case "aria2.pause", "aria2.forcePause":
		if err := s.sched.Pause(getStr(0)); err != nil {
			return fail(-1, err.Error())
		}
		return ok(req.ID, getStr(0))
	case "aria2.unpause":
		// RV-20261213（复审 F2）：Start 对"运行槽已被占用"返回
		// scheduler.ErrAlreadyStarting。aria2.unpause 的语义是幂等恢复
		// （重复 unpause 在 aria2 里也是成功的），故仅此错误按成功处理——
		// 任务确实在跑就是调用方要的结果；其余错误（gid 不存在等）照旧上抛。
		if err := s.sched.Start(getStr(0)); err != nil && !errors.Is(err, scheduler.ErrAlreadyStarting) {
			return fail(-1, err.Error())
		}
		return ok(req.ID, getStr(0))
	case "aria2.tellStatus":
		t := s.sched.Get(getStr(0))
		if t == nil {
			return fail(-1, "gid not found")
		}
		return ok(req.ID, taskStatus(t))
	case "aria2.tellActive":
		return ok(req.ID, statusList(s.sched.List([]scheduler.TaskState{scheduler.StateRunning, scheduler.StateProbing})))
	case "aria2.tellWaiting":
		return ok(req.ID, statusList(s.sched.List([]scheduler.TaskState{scheduler.StatePaused})))
	case "aria2.tellStopped":
		return ok(req.ID, statusList(s.sched.List([]scheduler.TaskState{scheduler.StateDone, scheduler.StateError})))
	case "aria2.getGlobalStat":
		active, waiting, stopped, speed := s.sched.GlobalStat()
		return ok(req.ID, map[string]any{
			"numActive": fmt.Sprint(active), "numWaiting": fmt.Sprint(waiting),
			"numStopped": fmt.Sprint(stopped), "downloadSpeed": fmt.Sprint(speed),
			"uploadSpeed": "0", "version": "v0.1.0",
		})
	case "xdownload.listDir":
		// 文件夹选择器：path 空 → 快速访问 + 磁盘列表（卷标/总容量/可用空间）；否则列子目录（名称+修改时间）
		var ldReq struct {
			Path string `json:"path"`
		}
		if len(params) > 0 {
			json.Unmarshal(params[0], &ldReq)
		}
		type diskInfo struct {
			Drive string `json:"drive"`
			Label string `json:"label"`
			Total uint64 `json:"total"`
			Free  uint64 `json:"free"`
		}
		type entryInfo struct {
			Name  string `json:"name"`
			Mtime int64  `json:"mtime"`
		}
		type dirResp struct {
			Path  string              `json:"path"`
			Disks []diskInfo          `json:"disks,omitempty"`
			Dirs  []entryInfo         `json:"dirs,omitempty"`
			Quick []map[string]string `json:"quick,omitempty"`
		}
		resp := dirResp{}
		if ldReq.Path == "" {
			if runtime.GOOS == "windows" {
				home, _ := os.UserHomeDir()
				if home != "" {
					quick := []map[string]string{
						{"name": "桌面 Desktop", "path": filepath.Join(home, "Desktop")},
						{"name": "文档 Documents", "path": filepath.Join(home, "Documents")},
						{"name": "下载 Downloads", "path": filepath.Join(home, "Downloads")},
						{"name": "图片 Pictures", "path": filepath.Join(home, "Pictures")},
						{"name": "用户目录 Home", "path": home},
					}
					for _, q := range quick {
						if _, err := os.Stat(q["path"]); err == nil {
							resp.Quick = append(resp.Quick, q)
						}
					}
				}
				for c2 := 'A'; c2 <= 'Z'; c2++ {
					drive := string(c2) + `:\`
					if _, err := os.Stat(drive); err != nil {
						continue
					}
					di := diskInfo{Drive: drive}
					// 卷容量/卷标：Windows 走 GetDiskFreeSpaceEx/GetVolumeInformation
					di.Total, di.Free, di.Label = diskSpaceInfo(drive)
					resp.Disks = append(resp.Disks, di)
				}
			} else {
				// GWSRV-BROWSE-SEC-20261203：Linux/网关部署浏览根锁定 downloads。
				// 安全收敛：此前 quick 暴露 Home//opt//srv//media//mnt//tmp，且磁盘
				// 入口 "/"（disks 行点击 → fpPath="/" → os.ReadDir 无限制）可逐级
				// 浏览 /etc /boot /dev 等全部系统目录 → 服务器目录结构信息泄露。
				// 收敛语义（网关代下=用户文件区在 downloads）：
				//   quick 仅 downloads；磁盘统计保留（downloads 所在盘 statfs 容量）
				//   但入口 drive 直接指向 downloads（点击进 downloads，前端零改动）；
				//   非空 path 一律在下方校验 downloads 子树内（含符号链接逃逸防护）。
				// Windows 桌面本地版不收敛：本地用户对本机文件系统有全权，目录
				// 枚举行为维持原状（按部署场景区分：GOOS=windows 即本地语义）。
				dl := ""
				if s.DownloadsDir != nil {
					dl = s.DownloadsDir()
				}
				if dl == "" {
					// hook 不可用（异常部署）→ 空响应保底，不给任何系统入口
					resp.Path = ""
					b, _ := json.Marshal(resp)
					return ok(req.ID, json.RawMessage(b))
				}
				di := diskInfo{Drive: dl}
				di.Total, di.Free, _ = diskSpaceInfo(dl)
				di.Label = "downloads"
				resp.Disks = append(resp.Disks, di)
				resp.Quick = append(resp.Quick, map[string]string{"name": "downloads（默认保存目录）", "path": dl})
			}
			resp.Path = ""
			b, _ := json.Marshal(resp)
			return ok(req.ID, json.RawMessage(b))
		}
		// GWSRV-BROWSE-SEC-20261203：网关（非 Windows）非空 path 浏览根锁定。
		// 校验规范化路径落在 downloads 子树内：Abs+Clean 消除 .. 穿越；
		// EvalSymlinks 解析真实路径防符号链接逃逸（downloads 内软链指向 /etc
		// 等系统目录同样被拒）。越界返回 fail → WebUI catch 回退空路径根视图
		// （根视图仅剩 downloads 入口，上级导航到根自然止步）。Windows 不校验。
		if runtime.GOOS != "windows" {
			browseRoot := ""
			if s.DownloadsDir != nil {
				browseRoot = s.DownloadsDir()
			}
			if browseRoot == "" {
				return fail(-1, "browse restricted: downloads directory unavailable")
			}
			rootAbs, err := filepath.Abs(browseRoot)
			if err != nil {
				return fail(-1, err.Error())
			}
			pathAbs, err := filepath.Abs(ldReq.Path)
			if err != nil {
				return fail(-1, err.Error())
			}
			rootReal, err := filepath.EvalSymlinks(rootAbs)
			if err != nil {
				return fail(-1, err.Error())
			}
			pathReal, err := filepath.EvalSymlinks(pathAbs)
			if err != nil {
				return fail(-1, "no such directory: "+ldReq.Path)
			}
			rootReal = filepath.Clean(rootReal)
			pathReal = filepath.Clean(pathReal)
			if pathReal != rootReal && !strings.HasPrefix(pathReal, rootReal+string(filepath.Separator)) {
				return fail(-1, "browse restricted to downloads directory")
			}
		}
		entries, err := os.ReadDir(ldReq.Path)
		if err != nil {
			return fail(-1, err.Error())
		}
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			ei := entryInfo{Name: e.Name()}
			if info, err := e.Info(); err == nil {
				ei.Mtime = info.ModTime().UnixMilli()
			}
			resp.Dirs = append(resp.Dirs, ei)
		}
		resp.Path = filepath.Clean(ldReq.Path)
		b, _ := json.Marshal(resp)
		return ok(req.ID, json.RawMessage(b))
	case "xdownload.addUri":
		// GWSRV-ADMIN-20261203：pause 开关拒绝新任务
		if s.GatewayPaused != nil && s.GatewayPaused() {
			return fail(-32001, errGatewayPaused)
		}
		// 专用方法：params[0] = {"urls":[...],"dir":"...","out":"..."}（显式结构，无 opts 兼容歧义）
		// R-20261207-009：与 aria2.addUri 同口径的 user-agent/referer/header
		// 三键（可选；header 为 ["K: V",...] 数组）。不传 = 零行为。
		var addReq struct {
			Urls       []string `json:"urls"`
			Dir        string   `json:"dir"`
			Out        string   `json:"out"`
			XdConflict string   `json:"xd-conflict"` // R-20261205-009 契约A：任务级冲突策略
			UserAgent  string   `json:"user-agent"`  // R-20261207-009
			Referer    string   `json:"referer"`     // R-20261207-009
			Header     []string `json:"header"`      // R-20261207-009
		}
		if len(params) > 0 {
			json.Unmarshal(params[0], &addReq)
		}
		if len(addReq.Urls) == 0 {
			return fail(-1, "no uri")
		}
		topts := buildTaskOpts(addReq.UserAgent, addReq.Referer, addReq.Header)
		// R-20261205-015：视频站解析桥接（与 aria2.addUri 同一挂载点语义：
		// len(urls) 校验之后、quotaCheck 之前；未命中 handled=false 时零差异）。
		if resp, handled := s.tryYtdlp(req.ID, addReq.Urls, addReq.Dir, addReq.Out, addReq.XdConflict, topts); handled {
			return resp
		}
		// GWSRV-QUOTA-20261203：配额/水位前置检查（解析出 urls 后——HTTP 任务
		// 按远端 Content-Length 预估计入配额）
		if err := s.quotaCheck(addReq.Urls, topts.Header); err != nil {
			return fail(-32001, err.Error())
		}
		// R-20261205-009 契约A + R-20261205-007：同名冲突预检 + m3u8 识别/改名
		finalOut, isHLS, probeCT, conflictResp := s.prepareAdd(req.ID, addReq.Urls, addReq.Dir, addReq.Out, addReq.XdConflict, topts.Header)
		if conflictResp != nil {
			return conflictResp
		}
		topts.MetaLinkContentType = probeCT // H-04：与 aria2.addUri 同口径
		// H-04b：与 aria2.addUri 同口径——多 <file> 展开成多任务，本方法只回首个 gid。
		var tasks []*scheduler.Task
		var err error
		if isHLS {
			var t *scheduler.Task
			t, err = s.sched.AddHLSOpts(addReq.Urls, addReq.Dir, finalOut, topts)
			if err == nil {
				tasks = []*scheduler.Task{t}
			}
		} else {
			tasks, err = s.sched.AddURIMulti(addReq.Urls, addReq.Dir, finalOut, topts)
		}
		if err != nil {
			return fail(-1, err.Error())
		}
		if len(tasks) == 0 {
			return fail(-1, "no uri")
		}
		for _, nt := range tasks {
			s.sched.Start(nt.ID)
		}
		return ok(req.ID, tasks[0].ID)
	case "xdownload.ytdlpStatus":
		// R-20261205-015：桥接状态（设置页展示用）。二进制定位失败不算错误——
		// found=false + binary/version 空，前端据此提示「未安装」。
		st := map[string]any{
			"enabled":          false,
			"found":            false,
			"binary":           "",
			"version":          "",
			"format":           "",
			"playlist":         false,
			"maxPlaylistItems": 0,
			"toolsDir":         "",
			"downloadUrl":      "",
			"installed":        false,
		}
		if s.Ytdlp != nil {
			o := s.Ytdlp.Options()
			toolPath := ytdlp.ToolPath(s.Ytdlp.DataDir)
			st["enabled"] = o.Enabled
			st["format"] = o.Format
			st["playlist"] = o.Playlist
			st["maxPlaylistItems"] = o.MaxPlaylistItems
			st["toolsDir"] = filepath.Dir(toolPath)
			st["downloadUrl"] = o.DownloadURL
			st["installed"] = ytdlp.InstalledTool(s.Ytdlp.DataDir)
			if bin, err := s.Ytdlp.Locate(); err == nil {
				st["found"] = true
				st["binary"] = bin
				if v, verr := s.Ytdlp.Version(context.Background()); verr == nil {
					st["version"] = v
				}
			}
		}
		return ok(req.ID, st)
	case "xdownload.ytdlpInstall":
		// R-20261205-015：一键安装 yt-dlp.exe 到 <dataDir>/tools/——走自家分段引擎
		// （AddURIOpts + Start），因此断点续传/镜像加速/终态通知全部沿用现有能力。
		if s.Ytdlp == nil {
			return fail(-1, "yt-dlp 未配置")
		}
		o := s.Ytdlp.Options()
		if strings.TrimSpace(o.DownloadURL) == "" {
			return fail(-1, "yt-dlp 未配置")
		}
		toolPath := ytdlp.ToolPath(s.Ytdlp.DataDir)
		if _, err := os.Stat(toolPath); err == nil {
			return ok(req.ID, map[string]any{"exists": true, "path": toolPath, "gid": ""})
		}
		toolsDir := filepath.Dir(toolPath)
		if err := os.MkdirAll(toolsDir, 0o755); err != nil {
			return fail(-1, err.Error())
		}
		t, err := s.sched.AddURIOpts([]string{o.DownloadURL}, toolsDir, "yt-dlp.exe", scheduler.TaskOpts{})
		if err != nil {
			return fail(-1, err.Error())
		}
		s.sched.Start(t.ID)
		return ok(req.ID, map[string]any{"exists": false, "path": toolPath, "gid": t.ID})
	case "xdownload.ytdlpResolve":
		// R-20261205-015：解析预览（设置页/调试用）——params[0]={"url":"..."}。
		var yr struct {
			URL string `json:"url"`
		}
		if len(params) > 0 {
			json.Unmarshal(params[0], &yr)
		}
		if s.Ytdlp == nil {
			return fail(-1, "yt-dlp 未配置")
		}
		ms, handled, err := s.Ytdlp.Resolve(context.Background(), strings.TrimSpace(yr.URL))
		if err != nil {
			return fail(-1, err.Error())
		}
		items := make([]map[string]any, 0, len(ms))
		for _, m := range ms {
			items = append(items, map[string]any{"title": m.Title, "ext": m.Ext, "url": m.URL})
		}
		return ok(req.ID, map[string]any{"handled": handled, "items": items})
	case "xdownload.removeFile":
		// 删除下载文件（安全防护：仅允许删除 dataDir 下的文件）
		var rfReq struct {
			Path string `json:"path"`
		}
		if len(params) > 0 {
			json.Unmarshal(params[0], &rfReq)
		}
		if rfReq.Path == "" {
			return fail(-1, "empty path")
		}
		clean := filepath.Clean(rfReq.Path)
		// 黑名单防护：禁止删除系统目录内容，其余允许（用户可通过选择器任意指定下载目录）
		lower := strings.ToLower(clean)
		for _, denied := range []string{"c:\\windows", "c:\\program files", "c:\\programdata"} {
			if strings.HasPrefix(lower, denied) {
				return fail(-1, "refused: system directory")
			}
		}
		if err := os.Remove(clean); err != nil && !os.IsNotExist(err) {
			return fail(-1, err.Error())
		}
		return ok(req.ID, true)
	case "xdownload.getInfo":
		// 扩展方法：返回默认下载目录与当前主题，供 WebUI/桌面壳使用
		dir := ""
		if s.DownloadsDir != nil {
			dir = s.DownloadsDir()
		}
		theme := ""
		if s.GetUiTheme != nil {
			theme = s.GetUiTheme()
		}
		out := map[string]any{"downloadDir": dir, "uiTheme": theme}
		if s.Extra != nil {
			for k, v := range s.Extra() {
				out[k] = v
			}
		}
		return ok(req.ID, out)
	case "xdownload.quotaStatus":
		// GWSRV-QUOTA-20261203：配额状态（WebUI 配额进度条展示用）。
		// quotaBytes<=0 = 不限；diskFreeBytes 来自 downloads 所在文件系统 statfs。
		used := int64(0)
		if s.QuotaDir != "" {
			used = dirSize(s.QuotaDir)
		}
		var free int64
		if s.QuotaDir != "" {
			if _, f, _ := diskSpaceInfo(s.QuotaDir); f > 0 {
				free = int64(f)
			}
		}
		return ok(req.ID, map[string]any{
			"usedBytes":     used,
			"quotaBytes":    s.QuotaBytes,
			"diskFreeBytes": free,
		})
	case "xdownload.checkUpdate":
		if s.CheckUpdate == nil {
			return fail(-2, "checkUpdate not available")
		}
		info, has, err := s.CheckUpdate()
		if err != nil {
			return fail(-1, err.Error())
		}
		if !has {
			return ok(req.ID, map[string]any{"available": false})
		}
		info["available"] = true
		return ok(req.ID, info)
	case "xdownload.updateNow":
		if s.UpdateNow == nil {
			return fail(-2, "updateNow not available")
		}
		msg, err := s.UpdateNow()
		if err != nil {
			return fail(-1, err.Error())
		}
		return ok(req.ID, msg)
	case "xdownload.updateProgress":
		// UPDPROG-20261209：升级实时进度快照（stage/downloaded/total/…）。
		// 前端横幅进度条 400ms 轮询；未接线（内测无升级器）时返回 idle 快照
		// 而非报错——旧后端配新前端不会产生错误噪音。
		if s.UpdateProgress == nil {
			return ok(req.ID, map[string]any{"stage": "idle"})
		}
		return ok(req.ID, s.UpdateProgress())
	case "xdownload.listThemes":
		if s.ListThemes == nil {
			return ok(req.ID, []string{"default"})
		}
		return ok(req.ID, s.ListThemes())
	case "xdownload.activateTheme":
		if s.ActivateTheme == nil {
			return fail(-2, "activateTheme not available")
		}
		var name string
		if len(params) > 0 {
			json.Unmarshal(params[0], &name)
		}
		if err := s.ActivateTheme(name); err != nil {
			return fail(-1, err.Error())
		}
		return ok(req.ID, "OK")
	// H-76（.xtheme 安装入口）：xdownload.installTheme(zipPath [, {force:true}])
	// 语义：解包 → 全量校验 → 原子落位 <dataDir>/themes/<id>；失败返回可读原因，不落盘。
	case "xdownload.installTheme":
		if s.InstallTheme == nil {
			return fail(-2, "installTheme not available in this mode")
		}
		zipPath := strings.TrimSpace(getStr(0))
		if zipPath == "" {
			return fail(-1, "empty zipPath")
		}
		var opt struct {
			Force bool `json:"force"`
		}
		if len(params) > 1 && len(params[1]) > 0 && string(params[1]) != "null" {
			if err := json.Unmarshal(params[1], &opt); err != nil {
				return fail(-1, "invalid options: "+err.Error())
			}
		}
		th, err := s.InstallTheme(zipPath, opt.Force)
		if err != nil {
			return fail(-1, err.Error())
		}
		return ok(req.ID, themeInfo(th))
	// H-76（.xtheme 卸载入口）：xdownload.removeTheme(id)
	case "xdownload.removeTheme":
		if s.RemoveTheme == nil {
			return fail(-2, "removeTheme not available in this mode")
		}
		id := strings.TrimSpace(getStr(0))
		if id == "" {
			return fail(-1, "empty id")
		}
		if err := s.RemoveTheme(id); err != nil {
			return fail(-1, err.Error())
		}
		return ok(req.ID, "OK")
	case "xdownload.getConfig":
		if s.GetConfig == nil {
			return fail(-2, "getConfig not available")
		}
		return ok(req.ID, s.GetConfig())
	case "xdownload.saveConfig":
		if s.SaveConfig == nil {
			return fail(-2, "saveConfig not available")
		}
		var patch map[string]any
		if len(params) > 0 {
			json.Unmarshal(params[0], &patch)
		}
		if err := s.SaveConfig(patch); err != nil {
			return fail(-1, err.Error())
		}
		return ok(req.ID, "OK")
	case "xdownload.sendFeedback":
		if s.SendFeedback == nil {
			return fail(-2, "sendFeedback not available")
		}
		var contact, fbType, body string
		if len(params) > 0 {
			json.Unmarshal(params[0], &contact)
		}
		if len(params) > 1 {
			json.Unmarshal(params[1], &fbType)
		}
		if len(params) > 2 {
			json.Unmarshal(params[2], &body)
		}
		if err := s.SendFeedback(contact, fbType, body); err != nil {
			return fail(-1, err.Error())
		}
		return ok(req.ID, "OK")
	case "xdownload.setAutoLaunch":
		if s.SetAutoLaunch == nil {
			return fail(-2, "setAutoLaunch not available")
		}
		var on bool
		if len(params) > 0 {
			json.Unmarshal(params[0], &on)
		}
		if err := s.SetAutoLaunch(on); err != nil {
			return fail(-1, err.Error())
		}
		return ok(req.ID, "OK")
	case "xdownload.createShortcut":
		if s.CreateShortcut == nil {
			return fail(-2, "createShortcut not available in this mode")
		}
		kind := getStr(0)
		if kind != "desktop" && kind != "quicklaunch" {
			return fail(-1, "kind must be desktop|quicklaunch")
		}
		if err := s.CreateShortcut(kind); err != nil {
			return fail(-1, err.Error())
		}
		return ok(req.ID, "OK")
	case "xdownload.setUiTheme":
		if s.SetUiTheme == nil {
			return fail(-2, "setUiTheme not available")
		}
		if err := s.SetUiTheme(getStr(0)); err != nil {
			return fail(-1, err.Error())
		}
		return ok(req.ID, "OK")
	case "xdownload.browseDir":
		if s.BrowseDir == nil {
			return fail(-2, "browseDir not available in this mode")
		}
		dir, err := s.BrowseDir()
		if err != nil {
			return ok(req.ID, nil)
		}
		return ok(req.ID, dir)
	case "xdownload.openPath":
		p := getStr(0)
		if p == "" {
			return fail(-1, "empty path")
		}
		// 可选 mode: "dir" = 打开所在目录（右键"打开下载目录"）
		if len(params) > 1 {
			var mo struct {
				Mode string `json:"mode"`
			}
			if json.Unmarshal(params[1], &mo) == nil && mo.Mode == "dir" {
				p = filepath.Dir(filepath.Clean(p))
			}
		}
		if s.OpenPath != nil {
			if err := s.OpenPath(p); err != nil {
				return fail(-1, err.Error())
			}
			return ok(req.ID, "OK")
		}
		// 内置实现：explorer 打开；文件不存在（如任务未完成）→ 回退打开所在目录
		if _, err := os.Stat(p); err != nil {
			p = filepath.Dir(filepath.Clean(p))
			os.MkdirAll(p, 0o755)
		}
		p = strings.ReplaceAll(p, "/", "\\")
		cmd := exec.Command("cmd", "/C", "start", "", p)
		sysutil.HideConsoleWindow(cmd)
		if err := cmd.Start(); err != nil {
			return fail(-1, err.Error())
		}
		return ok(req.ID, "OK")
	case "xdownload.getTaskDetail":
		// R-20261129-002：任务详情面板数据（链接/目录/时间/平均速度/BT peers/分片概况）
		t := s.sched.Get(getStr(0))
		if t == nil {
			return fail(-1, "gid not found")
		}
		return ok(req.ID, taskDetail(t))
	case "xd.fileassoc.register", "xd.fileassoc.unregister":
		// R-20261205-013 契约B：文件关联注册/注销（HKCU，无需管理员）。
		// 实现在 internal/sysutil（fileassoc_windows.go，非 Windows 为错误桩）；
		// 成功返回 "ok"，失败透传错误信息。Server 字段为测试注入点，nil 直调 sysutil。
		register := req.Method == "xd.fileassoc.register"
		fn := s.RegisterFileAssoc
		if !register {
			fn = s.UnregisterFileAssoc
		}
		if fn == nil {
			if register {
				fn = sysutil.RegisterFileAssoc
			} else {
				fn = sysutil.UnregisterFileAssoc
			}
		}
		if err := fn(); err != nil {
			return fail(-1, err.Error())
		}
		return ok(req.ID, "ok")
	case "xdownload.updateTask":
		// R-20261205-017：任务下载途中编辑链接/请求头/代理（进度不丢）。
		// params[0] = {"gid":"...","urls":[...],"header":{"K":"V"},"proxy":"..."}。
		// 指针字段用于区分"字段缺失（不改）"与"显式空值（清空）"：
		//   urls 缺失 → 只改头/代理；header 缺失 → 不改头，header:{} → 清空头；
		//   proxy 缺失 → 保持现有任务级代理，proxy:"" → 清除（回落全局 net.proxy）。
		// 只改链接/头、却要保住代理时，前端不必回填——未提供即保持。
		var updReq struct {
			GID    string             `json:"gid"`
			URLs   *[]string          `json:"urls"`
			Header *map[string]string `json:"header"`
			Proxy  *string            `json:"proxy"`
		}
		if len(params) > 0 {
			if err := json.Unmarshal(params[0], &updReq); err != nil {
				return fail(-1, "updateTask 参数解析失败: "+err.Error())
			}
		}
		if strings.TrimSpace(updReq.GID) == "" {
			return fail(-1, "gid 不能为空")
		}
		updReq.GID = strings.TrimSpace(updReq.GID)
		patch := scheduler.EditPatch{}
		if updReq.URLs != nil {
			patch.URIs = *updReq.URLs
		}
		if updReq.Header != nil {
			// 与 addUri 的 buildTaskOpts 同一 httpguts 校验口径，但这里是严格
			// 模式（编辑是显式变更，非法头必须报错而不是静默丢弃）。
			h, err := sanitizeHeaderPatch(*updReq.Header)
			if err != nil {
				return fail(-1, err.Error())
			}
			patch.Header = h
		}
		if updReq.Proxy != nil {
			patch.Proxy = strings.TrimSpace(*updReq.Proxy)
		} else {
			patch.Proxy = s.sched.ProxyOf(updReq.GID) // 未提供 = 保持原值
		}
		if err := s.sched.UpdateTask(updReq.GID, patch); err != nil {
			return fail(-1, err.Error())
		}
		return ok(req.ID, "OK")
	case "xdownload.selectFiles":
		// BTFRAGSEL-20261211：BT/磁力任务的文件勾选（手机版方案 §6.3「文件列表
		// （勾选下载）」）。params[0] = {"gid":"...","indices":[0,2]}，成功返回 "OK"。
		// 语义（与 WebUI/桌面详情面板对接，索引即 detail.bt.files[i].index）：
		//   indices 必填且非空——空集等价于"全部取消"，引擎允许但任务永远
		//   无法完成，调度层以 ErrSelectEmpty 拒绝，这里提前判空给更直的文案；
		//   重复索引由调度层去重、无序由调度层升序。
		// 会话已在（本回合已拿到元数据）→ 引擎立即按新集合重排；会话不在
		// （还在找元数据 / paused / 刚重启）→ 只落盘，元数据就绪时自动应用。
		var sfReq struct {
			GID     string `json:"gid"`
			Indices []int  `json:"indices"`
		}
		if len(params) == 0 {
			return fail(-1, "selectFiles 需要参数 {gid, indices}")
		}
		if err := json.Unmarshal(params[0], &sfReq); err != nil {
			return fail(-1, "selectFiles 参数解析失败: "+err.Error())
		}
		gid := strings.TrimSpace(sfReq.GID)
		if gid == "" {
			return fail(-1, "gid 不能为空")
		}
		if len(sfReq.Indices) == 0 {
			return fail(-1, "indices 不能为空（至少要保留一个文件：全部取消会让任务永远无法完成）")
		}
		if err := s.sched.SelectBTFiles(gid, sfReq.Indices); err != nil {
			return fail(-1, err.Error())
		}
		return ok(req.ID, "OK")
	case "aria2.changeGlobalOption", "aria2.changeUri", "aria2.shutdown":
		if req.Method == "aria2.shutdown" {
			go s.sched.Shutdown()
		}
		return ok(req.ID, "OK")
	}
	return fail(-32601, "method not found: "+req.Method)
}

// LogfPanic 由 main 注入（同 ui.LogfUI 反转依赖模式）：RPC handler panic
// 完整栈落盘。未注入时静默（保持库形态零依赖）。
var LogfPanic = func(string, ...any) {}

// LogfAuth 由 main 注入：RPC 401 落盘（token 来源/文件/前 4 位），未注入时静默。
var LogfAuth = func(string, ...any) {}

// unauthorizedMessage 生成 401 文案：保留旧前缀 "unauthorized"，追加 token-source= 便于自证。
func (s *Server) unauthorizedMessage() string {
	if s.TokenSource == "" {
		return "unauthorized"
	}
	return "unauthorized (token-source=" + s.TokenSource + ")"
}

func tokenPrefix4(s string) string {
	if len(s) <= 4 {
		return s
	}
	return s[:4]
}

func ok(id json.RawMessage, result any) *jsonRpcResponse {
	return &jsonRpcResponse{ID: id, Result: result}
}

// themeInfo 把已安装的 .xtheme 包投影成 RPC 结果（H-76：安装成功后前端可即时刷新列表）。
func themeInfo(th *xtheme.Theme) map[string]any {
	if th == nil {
		return map[string]any{}
	}
	return map[string]any{
		"id":            th.ID,
		"name":          th.Name,
		"version":       th.Version,
		"minAppVersion": th.MinAppVersion,
		"tokenCount":    len(th.Tokens),
		"assets":        th.Assets,
		"installedAt":   th.InstalledAt,
		"warnings":      th.Warnings,
	}
}

func writeErr(w http.ResponseWriter, id json.RawMessage, code int, msg string) {
	json.NewEncoder(w).Encode(jsonRpcResponse{Error: &jsonRpcError{Code: code, Message: msg}})
}

// statusList maps a task slice into aria2-style status objects.
func statusList(tasks []*scheduler.Task) []any {
	out := make([]any, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, taskStatus(t))
	}
	return out
}

// globalConflictPolicy 返回生效的全局冲突策略（R-20261205-009 契约A）：
// ConflictPolicy hook 优先（main 注入 cfg.Download.ConflictPolicy）；
// 未接线回退出厂默认 "rename"（config.Defaults 与现网默认一致）。
func (s *Server) globalConflictPolicy() string {
	if s.ConflictPolicy != nil {
		if v := strings.ToLower(strings.TrimSpace(s.ConflictPolicy())); v != "" {
			return v
		}
	}
	return config.Defaults().Download.ConflictPolicy
}

// buildTaskOpts 归并 aria2 标准 options 三键为任务级请求头（R-20261207-009
// 核心纯函数，aria2.addUri 与 xdownload.addUri 共用）：
//   - userAgent / referer：独立键（string）；
//   - headerList：header 数组，每项形如 "Key: Value"（首个冒号切分，两侧
//     空白裁剪；无冒号或空键的项宽松忽略）。
//
// 合并口径：数组项先入 map，独立键后覆盖——独立键与数组同键时独立键优先
// （aria2 语义：user-agent/referer 是 header 的具名快捷方式）。键名经
// http.Header.Set 落键 canonical 化（"user-agent" → "User-Agent"，大小写
// 不敏感同键）。全部为空时返回零值 TaskOpts（Header=nil，零行为）；
// 非法类型/空值宽松忽略不报错（对 AriaNg 等前端零打扰）。
//
// 合法性（终审修正）：头名/头值按 net/http 传输层同一口径校验
// （httpguts：RFC 9110 token / 可见字节 + SP/HTAB），不合法的项同样宽松
// 丢弃——否则该头会让探测/分片的每一个请求都在 net/http 层整体报错
// （"invalid header field name/value"），任务全败且真实原因被
// "probe failed on all N uri(s)" 掩盖。含换行的值（头注入形态）一并丢弃。
func buildTaskOpts(userAgent, referer string, headerList []string) scheduler.TaskOpts {
	h := map[string]string{}
	for _, item := range headerList {
		k, v, ok := strings.Cut(item, ":")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !ok || !httpguts.ValidHeaderFieldName(k) || !httpguts.ValidHeaderFieldValue(v) {
			continue // 无冒号 / 非法头名 / 非法头值：宽松忽略
		}
		if ck := textproto.CanonicalMIMEHeaderKey(k); ck != "" {
			h[ck] = v
		}
	}
	if ua := strings.TrimSpace(userAgent); ua != "" && httpguts.ValidHeaderFieldValue(ua) {
		h["User-Agent"] = ua // 独立键覆盖数组同键
	}
	if ref := strings.TrimSpace(referer); ref != "" && httpguts.ValidHeaderFieldValue(ref) {
		h["Referer"] = ref
	}
	if len(h) == 0 {
		return scheduler.TaskOpts{}
	}
	return scheduler.TaskOpts{Header: h}
}

// sanitizeHeaderPatch 校验 xdownload.updateTask 的 header 补丁
// （R-20261205-017）。校验口径与 buildTaskOpts 完全一致（httpguts：RFC 9110
// token / 可见字节 + SP/HTAB），差异只是**严格报错**而非宽松丢弃：
//   - 头名非法 / 头值含控制字符（含换行 → 头注入形态）→ 报错并指出具体键；
//   - 头名 canonical 化（"x-test" → "X-Test"），与引擎落键一致；
//   - 值为空串 = 删除该头（调度器侧按此语义合并）。
func sanitizeHeaderPatch(in map[string]string) (map[string]string, error) {
	out := make(map[string]string, len(in))
	for k, v := range in {
		name, val := strings.TrimSpace(k), strings.TrimSpace(v)
		if name == "" {
			return nil, fmt.Errorf("header 参数含空头名")
		}
		if !httpguts.ValidHeaderFieldName(name) {
			return nil, fmt.Errorf("header 头名非法: %q", k)
		}
		if !httpguts.ValidHeaderFieldValue(val) {
			return nil, fmt.Errorf("header 头值非法（含控制字符/换行）: %s", name)
		}
		ck := textproto.CanonicalMIMEHeaderKey(name)
		if ck == "" {
			return nil, fmt.Errorf("header 头名非法: %q", k)
		}
		out[ck] = val
	}
	return out, nil
}

// mergeHeaders 合并任务头：extra（yt-dlp 解析出的防盗链头）为基底，
// base（请求显式头）覆盖其上——显式优先。两边都空返回 nil，让 TaskOpts
// 保持零值（与未引入桥接时的 TaskOpts{} 完全一致）。
func mergeHeaders(base, extra map[string]string) map[string]string {
	if len(base) == 0 && len(extra) == 0 {
		return nil
	}
	out := make(map[string]string, len(base)+len(extra))
	for k, v := range extra {
		out[k] = v
	}
	for k, v := range base {
		if strings.TrimSpace(v) == "" {
			continue
		}
		out[k] = v
	}
	return out
}

// tryYtdlp 是任务创建入口的视频站解析桥接（R-20261205-015）。
//
// handled=false 表示「本次请求与我无关」，调用方必须原样走原有 addUri 路径。
// 这正是「未启用零行为差异」的位置保证：s.Ytdlp==nil、!Enabled()、非单 URI、
// 不在视频站白名单——四种情形在首行就返回 false，连一次文件探测都不会发生，
// 更不会起进程、不会改 TaskOpts、不会影响 prepareAdd/quota 的既有判定顺序。
//
// handled=true 时本方法已接管整个请求：返回 ok(首个 gid) 或错误应答。
func (s *Server) tryYtdlp(id json.RawMessage, uris []string, dir, out, conflict string, topts scheduler.TaskOpts) (*jsonRpcResponse, bool) {
	if s.Ytdlp == nil || !s.Ytdlp.Enabled() || len(uris) != 1 || !ytdlp.Match(uris[0]) {
		return nil, false
	}
	medias, handled, err := s.Ytdlp.Resolve(context.Background(), uris[0])
	if !handled {
		return nil, false
	}
	if err != nil {
		return failWithData(id, -1, "yt-dlp 解析失败: "+err.Error(), nil), true
	}
	if len(medias) == 0 {
		return failWithData(id, -1, "yt-dlp 未返回可下载资源", nil), true
	}
	// 配额口径：桥接在 quotaCheck 之前接管，因此这里用解析出的**直链**补做一次
	// 配额/水位检查——否则「先加视频页 URL 再解析」会绕过网关配额。
	// QuotaBytes<=0（桌面默认）= 立即返回 nil，零网络开销、零行为差异。
	targets := make([]string, 0, len(medias))
	for _, m := range medias {
		targets = append(targets, m.URL)
	}
	if qerr := s.quotaCheck(targets, mergeHeaders(topts.Header, medias[0].Headers)); qerr != nil {
		return failWithData(id, -32001, qerr.Error(), nil), true
	}
	firstID := ""
	for _, m := range medias {
		u := []string{m.URL}
		name := ytdlp.SafeName(m.Title, m.Ext)
		// 请求显式给了 out 且只解析出 1 条 → 尊重显式文件名（多条时无法一一对应，
		// 统一用解析出的标题名，避免 N 条任务抢同一个文件名互相 rename）。
		if len(medias) == 1 && strings.TrimSpace(out) != "" {
			name = out
		}
		opts := topts
		opts.Header = mergeHeaders(topts.Header, m.Headers) // 请求显式头优先
		finalOut, isHLS, probeCT, conflictResp := s.prepareAdd(id, u, dir, name, conflict, opts.Header)
		if conflictResp != nil {
			return conflictResp, true
		}
		opts.MetaLinkContentType = probeCT // H-04：yt-dlp 直链同样可识别 metalink MIME
		var t *scheduler.Task
		var aerr error
		if isHLS || hls.IsM3U8URI(m.URL) {
			// 直链是 HLS 清单（后缀或 Content-Type 探测命中）→ 走 HLS 引擎
			t, aerr = s.sched.AddHLSOpts(u, dir, finalOut, opts)
		} else {
			t, aerr = s.sched.AddURIOpts(u, dir, finalOut, opts)
		}
		if aerr != nil {
			return failWithData(id, -1, aerr.Error(), nil), true
		}
		s.sched.Start(t.ID)
		if firstID == "" {
			firstID = t.ID
		}
	}
	return ok(id, firstID), true
}

// prepareAdd 任务创建前置处理（R-20261205-009 契约A + R-20261205-007）：
//  1. m3u8 识别：URI 后缀 .m3u8（忽略 query）或轻量 GET 探测 Content-Type
//     含 mpegurl（磁力/BT/file:// 恒跳过探测）→ 按 HLS 任务输出名推导
//     （清单直链 .m3u8 → .ts 媒体产物），冲突预检与调度层共用同一推导；
//     R-20261207-009：识别探测携带任务级自定义头（防盗链清单直链同样可识别），
//     headers 为 nil 时与历史行为零差异；
//  2. 同名冲突（仅 HTTP/HLS 单文件落盘型任务；BT/磁力跳过）：
//     rename → 追加 " (1)"/" (2)"…（保留扩展名）；overwrite → 删除旧文件；
//     skip → JSON-RPC 错误 -32001 + data={"code":"file-exists","path":<绝对路径>,"policy":"ask"}。
//
// 返回 (最终 out, 是否 HLS 任务, 冲突失败响应)；冲突失败响应已带 ID，直接 return 即可。
func (s *Server) prepareAdd(id json.RawMessage, uris []string, dir, out, policy string, taskHeaders map[string]string) (string, bool, string, *jsonRpcResponse) {
	if len(uris) == 0 {
		return out, false, "", nil
	}
	first := strings.TrimSpace(uris[0])
	low := strings.ToLower(first)
	if strings.HasPrefix(low, "magnet:") || strings.HasPrefix(low, "bitcoin:") {
		return out, false, "", nil // BT/磁力任务跳过（多文件落盘，无单文件同名语义）
	}
	// m3u8 识别：后缀直判；非 http(s)/file 后缀不匹配时做 Content-Type 探测
	isHLS := hls.IsM3U8URI(first)
	contentType := ""
	if !isHLS && (strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://")) {
		// H-04：同一次探测顺带取回 Content-Type（不新增请求、不改超时口径），
		// 供调度层识别 application/metalink4+xml；非 metalink 类型零影响。
		isHLS, contentType = hls.ProbeContentTypeHeaders(context.Background(), first, nil, taskHeaders) // R-20261207-009
	}
	if isHLS {
		out = hls.OutputName(first, out)
	}
	// R-20261205-009 beta-1 缺陷修复（内测实测发现）：out 为空时必须先从 URI 推导
	// 默认文件名，否则 target=filepath.Join(dir,"")=dir 目录本身，os.Stat 恒存在 →
	// rename 产出「目录名 (N)」（URL basename 全丢）/ skip 使任何 --dir 添加全量误拒 /
	// overwrite 可能 os.Remove 掉下载目录本身。
	// H-04：Metalink 清单的输出名由清单 <file name> 决定（调度层取回清单后才
	// 知道），这里不做 URI 末段推导——否则 1 个 .meta4 直链会被命名成
	// "xxx.meta4" 而不是真正的产物名。非 metalink 输入此条件恒为真，零差异。
	if out == "" && !isHLS && !metalink.IsMetaLinkURI(first) && !metalink.IsMetaLinkContentType(contentType) {
		out = defaultOutFromURI(first)
	}
	if out == "" {
		return out, isHLS, contentType, nil // 推导不出（保持旧行为，引擎侧自行处理文件名）
	}
	if policy == "" {
		policy = s.globalConflictPolicy()
	}
	switch policy {
	case "rename", "overwrite", "skip", "ask":
	default:
		policy = "rename" // 未知取值宽松回退默认
	}
	if dir == "" {
		dir = s.sched.DefaultDir()
	}
	target := filepath.Join(dir, out)
	if _, err := os.Stat(target); err != nil {
		return out, isHLS, contentType, nil // 无同名 → 直接放行
	}
	switch policy {
	case "overwrite":
		// 防呆：与 xdownload.removeFile 同一系统目录黑名单
		lowerTarget := strings.ToLower(filepath.Clean(target))
		for _, denied := range []string{"c:\\windows", "c:\\program files", "c:\\programdata"} {
			if strings.HasPrefix(lowerTarget, denied) {
				return out, isHLS, contentType, failWithData(id, -1, "refused: overwrite target in system directory", nil)
			}
		}
		if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
			return out, isHLS, contentType, failWithData(id, -1, err.Error(), nil)
		}
	case "skip", "ask":
		// beta-1 内测修复：全局策略 "ask" 此前落入 default 被静默当 rename——
		// 契约语义：ask 时目标存在 → -32001 让前端弹三选一；不存在 → 放行。
		abs, _ := filepath.Abs(target)
		pol := policy
		if pol != "skip" && pol != "ask" {
			pol = "ask"
		}
		return out, isHLS, contentType, failWithData(id, -32001, "file exists: "+abs,
			map[string]any{"code": "file-exists", "path": abs, "policy": pol})
	default: // rename：追加 " (1)"/" (2)"…，保留扩展名
		out = filepath.Base(uniquePath(target))
	}
	return out, isHLS, contentType, nil
}

// defaultOutFromURI 从 http(s)/file URI 路径末段推导默认输出文件名
// （url.Parse 的 Path 已去 query/fragment）；推导不出返回 ""，冲突检查随即放行。
func defaultOutFromURI(uri string) string {
	low := strings.ToLower(strings.TrimSpace(uri))
	if !strings.HasPrefix(low, "http://") && !strings.HasPrefix(low, "https://") && !strings.HasPrefix(low, "file://") {
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(uri))
	if err != nil || u.Path == "" {
		return ""
	}
	base := u.Path[strings.LastIndexByte(u.Path, '/')+1:]
	if base == "" || base == "/" || base == "." {
		return ""
	}
	return base
}

// failWithData 带载荷的失败形态（R-20261205-009 契约A）：file-exists 冲突应答
// data={"code","path","policy"}；前端按 data.code === "file-exists" 区分，
// 与 fail() 既有 -32001 用法（gateway paused/错误转发，无 data 字段）不冲突。
func failWithData(id json.RawMessage, code int, msg string, data any) *jsonRpcResponse {
	return &jsonRpcResponse{ID: id, Error: &jsonRpcError{Code: code, Message: msg, Data: data}}
}

// uniquePath 为已占用路径生成第一个不存在的 "base (n).ext" 候选。
func uniquePath(path string) string {
	ext := filepath.Ext(path)
	base := strings.TrimSuffix(path, ext)
	for i := 1; i < 10000; i++ {
		cand := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if _, err := os.Stat(cand); err != nil {
			return cand
		}
	}
	return fmt.Sprintf("%s (%d)%s", base, time.Now().UnixNano(), ext)
}

// btFileItems 把 BT 会话的文件表投影为详情面板条目（BTFRAGSEL-20261211）。
//
// 字段契约（前端勾选依赖，改名即破坏协议）：
//
//	index     文件索引（0 起，稳定；回传 xdownload.selectFiles 的 indices 元素）
//	path      种子内相对路径（'/' 分隔，含种子名）
//	length    文件字节数（字符串，与 aria2 数值字段同口径）
//	completed 已完成字节（字符串，同上）
//	selected  当前是否下载（引擎文件优先级：高/普通 = true，none = false）
//
// selected 取引擎真值：selectFiles 写入后调度层会立即调用引擎重排优先级，
// 因此详情面板读到的勾选态与磁盘上的选择集合一致（重启恢复后同样由
// runBTTask 在元数据就绪时应用后一致）。
//
// 元数据未就绪（磁力还在找 info）时会话文件表为空 → 返回空列表，不伪造条目：
// 文件路径只能来自元数据。此前的勾选集合由详情顶层 selectedFiles 承载
// （nil = 全选），前端可先用它渲染"待选清单"，拿到元数据后再渲染真实文件表。
func btFileItems(session *bt.Torrent) []map[string]any {
	files := []map[string]any{}
	if session == nil {
		return files
	}
	for _, f := range session.Files() {
		files = append(files, map[string]any{
			"index":     f.Index,
			"path":      f.Path,
			"length":    fmt.Sprint(f.Length),
			"completed": fmt.Sprint(f.Completed),
			"selected":  f.Selected,
		})
	}
	return files
}

// taskDetail 汇总单任务详情（R-20261129-002）：链接、目录、时间统计、
// BT 做种/Peer/文件列表、HTTP 分片概况。只读，不改任务状态。
func taskDetail(t *scheduler.Task) map[string]any {
	elapsed := t.ElapsedSec()
	avgSpeed := int64(0)
	if elapsed > 0 {
		avgSpeed = t.Done / elapsed
	}
	remaining := t.Total - t.Done
	if remaining < 0 {
		remaining = 0
	}
	eta := int64(0)
	if t.Speed > 0 && remaining > 0 {
		eta = remaining / t.Speed
	}
	isBT := len(t.URIs) > 0 && strings.HasPrefix(t.URIs[0], "magnet:")
	out := map[string]any{
		"gid":             t.ID,
		"status":          ariaStatus(t.State), // R-20261207-014：aria2 标准词表透出
		"uris":            t.URIs,
		"dir":             t.Dir,
		"out":             t.Out,
		"created":         fmt.Sprint(t.Created().Unix()),
		"elapsed":         fmt.Sprint(elapsed),
		"totalLength":     fmt.Sprint(t.Total),
		"completedLength": fmt.Sprint(t.Done),
		"downloadSpeed":   fmt.Sprint(t.Speed),
		"avgSpeed":        fmt.Sprint(avgSpeed),
		"remaining":       fmt.Sprint(remaining),
		"eta":             fmt.Sprint(eta),
		"isBT":            isBT,
		// R-20261205-017：任务级代理透出（编辑弹窗预填；空串 = 走全局 net.proxy）
		"proxy": t.Proxy,
		// BTFRAGSEL-20261211：任务级文件选择集合（nil → JSON null = 全选；
		// [0,2] = 只下这两个文件）。元数据未就绪、bt.files 还空的时候，
		// 前端靠这个字段回显"上次勾了哪几个"，不必等元数据。
		"selectedFiles": t.SelectedFilesSnapshot(),
	}
	// GD-07（R-20261205-011）数据源暴露：完成校验后的本地指纹（前端校验粘贴对比
	// 按 d.sha256 → d.integrity.sha256 兜底链读取，beta-1 实测此前字段缺失）。
	if t.Fingerprint != nil && t.Fingerprint.SHA256 != "" {
		out["sha256"] = t.Fingerprint.SHA256
		out["integrity"] = map[string]any{
			"sha256":   t.Fingerprint.SHA256,
			"size":     fmt.Sprint(t.Fingerprint.Size),
			"verified": true,
		}
	}
	if isBT {
		if session := t.BTSession(); session != nil {
			seeds, peers := session.PeerStats()
			bt := map[string]any{"seeds": seeds, "peers": peers}
			// BTFRAGSEL-20261211：文件列表带 index/selected（手机版 §6.3 勾选）。
			// index 是前端回传 xdownload.selectFiles.indices 的唯一标识；
			// selected 取引擎当前文件优先级（高/普通=选中，none=未选）——
			// 这是权威真值：调度器的 SelectedFiles 写入后引擎立即重排，两者同步。
			bt["files"] = btFileItems(session)
			out["bt"] = bt
		}
	}
	segs := t.SegSnapshot()
	if len(segs) > 0 {
		doneCnt := 0
		arr := make([]map[string]any, 0, len(segs))
		for _, sg := range segs {
			size := sg.End - sg.Start + 1
			if sg.Done >= size {
				doneCnt++
			}
			arr = append(arr, map[string]any{
				"id": sg.ID, "size": fmt.Sprint(size),
				"done": fmt.Sprint(sg.Done),
			})
		}
		out["segments"] = map[string]any{
			"total": len(segs), "done": doneCnt, "list": arr,
		}
	}
	// CONNS-20261202：连接级列表（HTTP=segmenter 每秒快照；BT=peer 实时快照；
	// 均含服务端健康度评估 Score/Level，前端徽章直渲染）
	var conns []segmenter.ConnInfo
	if h := t.ConnHub(); h != nil {
		conns = h.Latest()
	}
	if len(conns) == 0 && isBT {
		if session := t.BTSession(); session != nil {
			conns = session.PeerSnapshot()
		}
	}
	if conns == nil {
		conns = []segmenter.ConnInfo{}
	}
	out["connections"] = conns
	return out
}

// ariaStatus 内部任务状态 → aria2 标准状态词表（R-20261207-014）。
// 内部完成态 done 映射为 aria2 标准 "complete"；probing/running/merging
// 同属活动下载，统一透出 "active"；paused/error 同名词透出。仅作用于
// RPC 透出层（taskStatus/taskDetail/WS 快照）：任务对象与 persist 落盘
// 仍保留内部词表（done/running/probing/merging/...），入站与存储不受影响。
// 未知状态原样透传（向前兼容调度器新增态）。
func ariaStatus(st scheduler.TaskState) string {
	switch st {
	case scheduler.StateDone:
		return "complete"
	case scheduler.StateProbing, scheduler.StateRunning, scheduler.StateMerging:
		return "active"
	case scheduler.StatePaused:
		return "paused"
	case scheduler.StateError:
		return "error"
	}
	return string(st)
}

func taskStatus(t *scheduler.Task) map[string]any {
	st := map[string]any{
		"gid": t.ID, "status": ariaStatus(t.State),
		"totalLength": fmt.Sprint(t.Total), "completedLength": fmt.Sprint(t.Done),
		"downloadSpeed": fmt.Sprint(t.Speed), "connections": "1",
		"created": fmt.Sprint(t.Created().Unix()),
		"elapsed": fmt.Sprint(t.ElapsedSec()),
		"dir":     t.Dir, "files": []any{map[string]any{
			"path": t.Out, "fullPath": filepath.ToSlash(filepath.Join(t.Dir, t.Out)),
			"length":          fmt.Sprint(t.Total),
			"completedLength": fmt.Sprint(t.Done), "selected": "true",
		}},
		"errorMessage": t.ErrMsg,
		"statusText":   t.StatusText, // BTPHASE-20261202：BT 发现阶段细分提示
	}
	// R-20261205-007：HLS 任务的分片粒度进度自定义键（数值以字符串承载，
	// 与 aria2 数值字段口径一致）。Total/Done 同时承载片数语义（规格映射）。
	if t.Kind == scheduler.KindHLS {
		st["pieces_total"] = fmt.Sprint(t.Total)
		st["pieces_done"] = fmt.Sprint(t.Done)
	}
	// GD-07（R-20261205-011）数据源暴露：完成校验后的本地指纹（前端校验粘贴对比
	// 按 d.sha256 → d.integrity.sha256 兜底链读取；beta-1 实测此前字段缺失）。
	if t.Fingerprint != nil && t.Fingerprint.SHA256 != "" {
		st["sha256"] = t.Fingerprint.SHA256
		st["integrity"] = map[string]any{
			"sha256":   t.Fingerprint.SHA256,
			"size":     fmt.Sprint(t.Fingerprint.Size),
			"verified": t.Verified,
		}
	}
	return st
}
