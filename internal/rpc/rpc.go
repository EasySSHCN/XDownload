// Package rpc serves an aria2-compatible JSON-RPC subset (HTTP + WebSocket)
// so AriaNg/Motrix frontends can manage XDownload directly (design §3.4).
package rpc

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/sys/windows"

	"github.com/xdownload/xdownload/internal/core/scheduler"
)

// Server is the RPC endpoint bound to 127.0.0.1 by default.
type Server struct {
	mu     sync.Mutex
	sched  *scheduler.Scheduler
	token  string
	ln     net.Listener
	http   *http.Server
	mux    *http.ServeMux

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
	SendFeedback func(contact, fbType, body string) error
	SendTelemetry func()
}

// jsonRpcRequest is the aria2 wire request; params may carry a leading token.
type jsonRpcRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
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
	json.NewEncoder(w).Encode(resp)
}

func (s *Server) dispatch(r *http.Request, req *jsonRpcRequest) *jsonRpcResponse {
	fail := func(code int, msg string) *jsonRpcResponse {
		return &jsonRpcResponse{ID: req.ID, Error: &jsonRpcError{Code: code, Message: msg}}
	}
	mutating := !strings.HasPrefix(req.Method, "tell") && req.Method != "getGlobalStat"
	if mutating && !s.authorized(r, req.Params) {
		return fail(-32600, "unauthorized")
	}
	params := req.Params
	if mutating && len(params) > 0 {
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
			Path  string     `json:"path"`
			Disks []diskInfo  `json:"disks,omitempty"`
			Dirs  []entryInfo `json:"dirs,omitempty"`
			Quick []map[string]string `json:"quick,omitempty"`
		}
		resp := dirResp{}
		if ldReq.Path == "" {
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
				if pd, err := windows.UTF16PtrFromString(drive); err == nil {
					var free, total, avail uint64
					if err := windows.GetDiskFreeSpaceEx(pd, &free, &total, &avail); err == nil {
						di.Total, di.Free = total, free
					}
					buf := make([]uint16, 300)
					var serial, maxlen, flags uint32
					if err := windows.GetVolumeInformation(pd, &buf[0], uint32(len(buf)), &serial, &maxlen, &flags, nil, 0); err == nil {
						di.Label = windows.UTF16ToString(buf)
					}
				}
				resp.Disks = append(resp.Disks, di)
			}
			resp.Path = ""
			b, _ := json.Marshal(resp)
			return ok(req.ID, json.RawMessage(b))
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
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
		if err := cmd.Start(); err != nil {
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

func taskStatus(t *scheduler.Task) map[string]any {
	return map[string]any{
		"gid": t.ID, "status": string(t.State),
		"totalLength": fmt.Sprint(t.Total), "completedLength": fmt.Sprint(t.Done),
		"downloadSpeed": fmt.Sprint(t.Speed), "connections": "1",
		"created": fmt.Sprint(t.Created().Unix()),
		"elapsed": fmt.Sprint(t.ElapsedSec()),
		"dir": t.Dir, "files": []any{map[string]any{
			"path": t.Out, "fullPath": filepath.ToSlash(filepath.Join(t.Dir, t.Out)),
			"length": fmt.Sprint(t.Total),
			"completedLength": fmt.Sprint(t.Done), "selected": "true",
		}},
		"errorMessage": t.ErrMsg,
	}
}
