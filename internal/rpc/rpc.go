// Package rpc serves an aria2-compatible JSON-RPC subset (HTTP + WebSocket)
// so AriaNg/Motrix frontends can manage XDownload directly (design §3.4).
package rpc

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/xdownload/xdownload/internal/core/scheduler"
	"github.com/xdownload/xdownload/internal/core/segmenter"
	"github.com/xdownload/xdownload/internal/sysutil"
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

	// ShellHooks 供桌面壳/宿主注入：配置持久化与默认目录查询
	DownloadsDir func() string
	SetUiTheme   func(string) error
	GetUiTheme   func() string
	OpenPath     func(string) error
	BrowseDir    func() (string, error)

	// 升级 hooks（v1.0）
	CheckUpdate func() (map[string]any, bool, error)
	UpdateNow   func() (string, error)
	Extra       func() map[string]any

	// 皮肤 hooks
	ListThemes    func() []string
	ActivateTheme func(string) error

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
}

// errGatewayPaused 供 addUri 入口返回统一错误码。
const errGatewayPaused = "gateway_paused: downloads temporarily disabled by administrator"

// jsonRpcRequest is the aria2 wire request; params may carry a leading token.
type jsonRpcRequest struct {
	ID     json.RawMessage   `json:"id"`
	Method string            `json:"method"`
	Params []json.RawMessage `json:"params,omitempty"`
}

type jsonRpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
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
//    Content-Length（HEAD / Range GET 双探）；BT/磁力与无法探测的按 0 计。
// 返回错误消息已含已用/预估/配额数字与释放指引，WebUI 直接展示。
func (s *Server) quotaCheck(uris []string) error {
	if s.QuotaBytes <= 0 || s.QuotaDir == "" {
		return nil // 不限（桌面默认）
	}
	if total, free, _ := diskSpaceInfo(s.QuotaDir); total > 0 && free < 1<<30 {
		return fmt.Errorf("disk almost full: only %d MB free on server — download refused", free>>20)
	}
	used := dirSize(s.QuotaDir)
	est := estimateRemoteSize(uris)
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
func estimateRemoteSize(uris []string) int64 {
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
			req.Header.Set("User-Agent", "XDownload/1.3 (+https://xdownload.cn)")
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
			req.Header.Set("User-Agent", "XDownload/1.3 (+https://xdownload.cn)")
			// 三级降级：Range GET（206/Content-Range）→ 服务器拒绝 Range（403 等）
			// 时直接普通 GET——多数反探测端点（如 cloudflare speed）对 HEAD/Range
			// 403 但放行普通 GET，200 + Content-Length 即总长；LimitReader(64)
			// 读 64 字节即断开，带宽代价一次 RTT。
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

func (s *Server) authorized(r *http.Request, params []json.RawMessage) bool {
	// Header Bearer
	if h := r.Header.Get("Authorization"); h == "Bearer "+s.token {
		return true
	}
	// aria2 compat: ?token=xxx
	if r.URL.Query().Get("token") == s.token {
		return true
	}
	// params[0] == "token:xxx"
	if len(params) > 0 {
		var p string
		if json.Unmarshal(params[0], &p) == nil && p == "token:"+s.token {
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
	mutating := !strings.HasPrefix(req.Method, "tell") && req.Method != "getGlobalStat"
	// AUTH-READ-20261202：AuthRead 开启时（--rpc-token 显式注入），读接口同样要求
	// token；未开启时保持旧行为（仅 mutating 鉴权，本机无 token 依赖场景不回归）。
	needAuth := mutating || s.AuthRead
	if needAuth && !s.authorized(r, req.Params) {
		return fail(-32600, "unauthorized")
	}
	params := req.Params
	if needAuth && len(params) > 0 {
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
		// GWSRV-QUOTA-20261203：创建入口配额/磁盘水位前置检查（解析出 uris 后——
		// HTTP 任务按远端 Content-Length 预估计入配额）
		if err := s.quotaCheck(uris); err != nil {
			return fail(-32001, err.Error())
		}
		t, err := s.sched.AddURI(uris, dir, out)
		if err != nil {
			return fail(-1, err.Error())
		}
		s.sched.Start(t.ID)
		return &jsonRpcResponse{ID: req.ID, Result: t.ID}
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
		if err := s.sched.Start(getStr(0)); err != nil {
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
		var addReq struct {
			Urls []string `json:"urls"`
			Dir  string   `json:"dir"`
			Out  string   `json:"out"`
		}
		if len(params) > 0 {
			json.Unmarshal(params[0], &addReq)
		}
		if len(addReq.Urls) == 0 {
			return fail(-1, "no uri")
		}
		// GWSRV-QUOTA-20261203：配额/水位前置检查（解析出 urls 后——HTTP 任务
		// 按远端 Content-Length 预估计入配额）
		if err := s.quotaCheck(addReq.Urls); err != nil {
			return fail(-32001, err.Error())
		}
		t, err := s.sched.AddURI(addReq.Urls, addReq.Dir, addReq.Out)
		if err != nil {
			return fail(-1, err.Error())
		}
		s.sched.Start(t.ID)
		return ok(req.ID, t.ID)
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

func ok(id json.RawMessage, result any) *jsonRpcResponse {
	return &jsonRpcResponse{ID: id, Result: result}
}

func writeErr(w http.ResponseWriter, id json.RawMessage, code int, msg string) {
	json.NewEncoder(w).Encode(jsonRpcResponse{Error: &jsonRpcError{Code: code, Message: msg}})
}

func statusList(tasks []*scheduler.Task) []any {
	out := make([]any, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, taskStatus(t))
	}
	return out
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
		"status":          string(t.State),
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
	}
	if isBT {
		if session := t.BTSession(); session != nil {
			seeds, peers := session.PeerStats()
			bt := map[string]any{"seeds": seeds, "peers": peers}
			files := []map[string]any{}
			for _, f := range session.T.Files() {
				files = append(files, map[string]any{
					"path":      f.Path(),
					"length":    fmt.Sprint(f.Length()),
					"completed": fmt.Sprint(f.BytesCompleted()),
				})
			}
			bt["files"] = files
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

func taskStatus(t *scheduler.Task) map[string]any {
	return map[string]any{
		"gid": t.ID, "status": string(t.State),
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
}
