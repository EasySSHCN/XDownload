// client 单测（R-20261205-005 验收）：httptest mock RPC 服务端，
// 覆盖请求构造（方法名/参数形态/Bearer 鉴权头）与错误映射（业务错误 /
// 未授权 / 实例不可达）。数值字段按服务端线格式为字符串。
package client

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// capturedReq 保存 mock 端收到的一次请求。
type capturedReq struct {
	Method string
	Path   string
	Bearer string
	Body   struct {
		ID     string            `json:"id"`
		RPC    string            `json:"method"`
		Params []json.RawMessage `json:"params"`
	}
}

// newMock 起 mock JSON-RPC 服务并返回客户端；handler 内完成断言。
func newMock(t *testing.T, status int, result string, check func(capturedReq)) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var c capturedReq
		c.Method = r.Method
		c.Path = r.URL.Path
		c.Bearer = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()
		_ = json.Unmarshal(b, &c.Body)
		check(c)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		resp := map[string]any{"id": c.Body.ID}
		if status == http.StatusOK {
			resp["result"] = json.RawMessage(result)
		} else {
			resp["error"] = map[string]any{"code": -32600, "message": "unauthorized"}
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL+"/jsonrpc", "tok123")
}

// TestAddUriRequestShape 核心验收点：请求构造（POST + /jsonrpc + Bearer +
// params[0]=uris 数组 + params[1]=opts{dir,out}）。
func TestAddUriRequestShape(t *testing.T) {
	c := newMock(t, http.StatusOK, `"gid-42"`, func(cReq capturedReq) {
		if cReq.Method != http.MethodPost {
			t.Fatalf("请求方法 = %s, 期望 POST", cReq.Method)
		}
		if cReq.Path != "/jsonrpc" {
			t.Fatalf("请求路径 = %s, 期望 /jsonrpc", cReq.Path)
		}
		if cReq.Bearer != "Bearer tok123" {
			t.Fatalf("鉴权头 = %q, 期望 %q", cReq.Bearer, "Bearer tok123")
		}
		if cReq.Body.RPC != "aria2.addUri" {
			t.Fatalf("method = %s, 期望 aria2.addUri", cReq.Body.RPC)
		}
		if len(cReq.Body.Params) != 2 {
			t.Fatalf("params 数量 = %d, 期望 2", len(cReq.Body.Params))
		}
		var uris []string
		if err := json.Unmarshal(cReq.Body.Params[0], &uris); err != nil {
			t.Fatalf("params[0] 非 URI 数组: %v", err)
		}
		if len(uris) != 2 || uris[0] != "http://a/f1" || uris[1] != "http://a/f2" {
			t.Fatalf("uris = %v", uris)
		}
		var opts map[string]string
		if err := json.Unmarshal(cReq.Body.Params[1], &opts); err != nil {
			t.Fatalf("params[1] 非对象: %v", err)
		}
		if opts["dir"] != `D:\dl` || opts["out"] != "a.iso" {
			t.Fatalf("opts = %v", opts)
		}
	})
	gid, err := c.AddUri([]string{"http://a/f1", "http://a/f2"}, `D:\dl`, "a.iso")
	if err != nil {
		t.Fatalf("AddUri: %v", err)
	}
	if gid != "gid-42" {
		t.Fatalf("gid = %q, 期望 gid-42", gid)
	}
}

// TestAddUriOmitsEmptyOpts dir/out 均空时不携带 opts 参数（贴近 aria2 线格式）。
func TestAddUriOmitsEmptyOpts(t *testing.T) {
	c := newMock(t, http.StatusOK, `"g"`, func(cReq capturedReq) {
		if len(cReq.Body.Params) != 1 {
			t.Fatalf("空 opts 时 params 数量 = %d, 期望 1", len(cReq.Body.Params))
		}
	})
	if _, err := c.AddUri([]string{"http://a/f"}, "", ""); err != nil {
		t.Fatalf("AddUri: %v", err)
	}
}

// TestTellStatusShape tellStatus 参数与结果解析（数值字符串字段按原样透出）。
func TestTellStatusShape(t *testing.T) {
	c := newMock(t, http.StatusOK,
		`{"gid":"g1","status":"running","totalLength":"1000","completedLength":"500","downloadSpeed":"128","files":[{"path":"f.bin","fullPath":"D:/dl/f.bin"}]}`,
		func(cReq capturedReq) {
			if cReq.Body.RPC != "aria2.tellStatus" {
				t.Fatalf("method = %s", cReq.Body.RPC)
			}
			var gid string
			_ = json.Unmarshal(cReq.Body.Params[0], &gid)
			if gid != "g1" {
				t.Fatalf("params[0] = %q, 期望 g1", gid)
			}
		})
	m, err := c.TellStatus("g1")
	if err != nil {
		t.Fatalf("TellStatus: %v", err)
	}
	if m["status"] != "running" || m["totalLength"] != "1000" {
		t.Fatalf("status 解析不符: %v", m)
	}
}

// TestTaskLists tellActive/tellWaiting/tellStopped 方法名与数组结果。
func TestTaskLists(t *testing.T) {
	want := map[string]bool{"aria2.tellActive": false, "aria2.tellWaiting": false, "aria2.tellStopped": false}
	c := newMock(t, http.StatusOK, `[{"gid":"a","status":"running"}]`, func(cReq capturedReq) {
		if _, ok := want[cReq.Body.RPC]; !ok {
			t.Fatalf("意外方法 %s", cReq.Body.RPC)
		}
		want[cReq.Body.RPC] = true
	})
	for name, fn := range map[string]func() ([]map[string]any, error){
		"tellActive": c.TellActive, "tellWaiting": c.TellWaiting, "tellStopped": c.TellStopped,
	} {
		list, err := fn()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(list) != 1 || list[0]["gid"] != "a" {
			t.Fatalf("%s 结果不符: %v", name, list)
		}
	}
	for m, seen := range want {
		if !seen {
			t.Fatalf("未验证方法 %s", m)
		}
	}
}

// TestControlMethods remove/pause/unpause 方法名 + gid 参数 + 字符串结果。
func TestControlMethods(t *testing.T) {
	c := newMock(t, http.StatusOK, `"g1"`, func(cReq capturedReq) {
		var gid string
		_ = json.Unmarshal(cReq.Body.Params[0], &gid)
		if gid != "g1" {
			t.Fatalf("%s params[0] = %q", cReq.Body.RPC, gid)
		}
		switch cReq.Body.RPC {
		case "aria2.remove", "aria2.pause", "aria2.unpause":
		default:
			t.Fatalf("意外方法 %s", cReq.Body.RPC)
		}
	})
	if err := c.Remove("g1"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if err := c.Pause("g1"); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if err := c.Unpause("g1"); err != nil {
		t.Fatalf("Unpause: %v", err)
	}
}

// TestGlobalStatShape 存活探测与汇总行使用的方法。
func TestGlobalStatShape(t *testing.T) {
	c := newMock(t, http.StatusOK, `{"numActive":"1","numWaiting":"0","numStopped":"2","downloadSpeed":"64"}`,
		func(cReq capturedReq) {
			if cReq.Body.RPC != "aria2.getGlobalStat" {
				t.Fatalf("method = %s", cReq.Body.RPC)
			}
		})
	m, err := c.GlobalStat()
	if err != nil {
		t.Fatalf("GlobalStat: %v", err)
	}
	if m["numActive"] != "1" || m["downloadSpeed"] != "64" {
		t.Fatalf("GlobalStat 解析不符: %v", m)
	}
}

// TestRPCErrorBusiness 服务端业务错误 → *RPCError（不得误判为未运行）。
func TestRPCErrorBusiness(t *testing.T) {
	c := newMock(t, http.StatusOK, ``, func(capturedReq) {}) // result 会被 error 覆盖
	// 直接以带 error 的响应覆盖：重新起一个专测端
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"id":"x","error":{"code":-1,"message":"gid not found"}}`)
	}))
	defer srv.Close()
	c2 := New(srv.URL+"/jsonrpc", "tok123")
	if _, err := c2.TellStatus("nope"); err == nil {
		t.Fatal("期望业务错误，得到 nil")
	} else {
		var rpcErr *RPCError
		if !errors.As(err, &rpcErr) {
			t.Fatalf("错误类型 = %T, 期望 *RPCError", err)
		}
		if rpcErr.Code != -1 || rpcErr.Message != "gid not found" {
			t.Fatalf("RPCError = %+v", rpcErr)
		}
		if errors.Is(err, ErrNotRunning) {
			t.Fatal("业务错误不得误判为 ErrNotRunning")
		}
	}
	_ = c
}

// TestUnauthorized HTTP 401 → ErrUnauthorized。
func TestUnauthorized(t *testing.T) {
	c := newMock(t, http.StatusUnauthorized, ``, func(capturedReq) {})
	if _, err := c.TellActive(); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("err = %v, 期望 ErrUnauthorized", err)
	}
}

// TestUnauthorizedJSONRPC 服务端鉴权失败走 HTTP 200 + JSON-RPC -32600
// （internal/rpc 约定），同样映射为 ErrUnauthorized。
func TestUnauthorizedJSONRPC(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"id":"x","error":{"code":-32600,"message":"unauthorized"}}`)
	}))
	defer srv.Close()
	c := New(srv.URL+"/jsonrpc", "bad-token")
	if _, err := c.GlobalStat(); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("err = %v, 期望 ErrUnauthorized", err)
	}
}

// TestNotRunning 服务端关闭（连接拒绝）→ ErrNotRunning。
func TestNotRunning(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close() // 先关闭制造连接拒绝
	c := New(url+"/jsonrpc", "tok123")
	if _, err := c.TellStatus("g"); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("err = %v, 期望 ErrNotRunning", err)
	}
}

// TestDefaultEndpoint 空端点回退默认地址。
func TestDefaultEndpoint(t *testing.T) {
	if got := New("", "t").Endpoint(); got != DefaultEndpoint {
		t.Fatalf("Endpoint = %q, 期望 %q", got, DefaultEndpoint)
	}
}

// TestListFiles R-20261207-006：ListFiles 复用 aria2.tellStatus，files 规整为
// [{path,size}]（size 取 length 字符串口径）；BT 多文件逐文件列出。
func TestListFiles(t *testing.T) {
	c := newMock(t, http.StatusOK,
		`{"gid":"g1","status":"done","files":[`+
			`{"path":"a.bin","fullPath":"D:/dl/a.bin","length":"100","completedLength":"100","selected":"true"},`+
			`{"path":"b.bin","fullPath":"D:/dl/b.bin","length":"200","completedLength":"200","selected":"true"}]}`,
		func(cReq capturedReq) {
			if cReq.Body.RPC != "aria2.tellStatus" {
				t.Fatalf("method = %s, 期望 aria2.tellStatus", cReq.Body.RPC)
			}
			var gid string
			_ = json.Unmarshal(cReq.Body.Params[0], &gid)
			if gid != "g1" {
				t.Fatalf("params[0] = %q, 期望 g1", gid)
			}
		})
	files, err := c.ListFiles("g1")
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	if len(files) != 2 {
		t.Fatalf("files 数量 = %d, 期望 2", len(files))
	}
	if files[0]["path"] != "a.bin" || files[0]["size"] != "100" {
		t.Fatalf("files[0] = %v, 期望 path=a.bin size=100", files[0])
	}
	if files[1]["path"] != "b.bin" || files[1]["size"] != "200" {
		t.Fatalf("files[1] = %v", files[1])
	}
	// size 必须是服务端字符串口径（不转数值）
	if _, isStr := files[0]["size"].(string); !isStr {
		t.Fatalf("size 应为字符串, 得 %T", files[0]["size"])
	}
}

// TestListFilesNoFiles 服务端无 files 字段 → 空数组而非 nil 报错。
func TestListFilesNoFiles(t *testing.T) {
	c := newMock(t, http.StatusOK, `{"gid":"g2","status":"probing"}`, func(capturedReq) {})
	files, err := c.ListFiles("g2")
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	if len(files) != 0 {
		t.Fatalf("files = %v, 期望空数组", files)
	}
}

// TestStatusNormalization R-20261207-014 回归：服务端透出口已改 aria2 标准
// 词表（complete/active/waiting），客户端入站统一规整回内部词表（done/running/
// paused），cmd/** CLI（wait 子命令按 done/error 分支、statusCN 中文标签）契约
// 不变；error/paused 与历史内部词表（done/running/probing/merging，兼容老实例）
// 原样透传。
func TestStatusNormalization(t *testing.T) {
	cases := []struct{ server, want string }{
		{"complete", "done"},   // 新服务端完成态
		{"active", "running"},  // 新服务端活动态
		{"waiting", "paused"},  // 真实 aria2 队列态对称映射
		{"error", "error"},     // 同名词透传
		{"paused", "paused"},   // 同名词透传
		{"done", "done"},       // 老实例内部词表透传
		{"running", "running"}, // 老实例内部词表透传
		{"probing", "probing"}, // 老实例内部词表透传
		{"merging", "merging"}, // 老实例内部词表透传
	}
	for _, c := range cases {
		body := `{"gid":"g1","status":"` + c.server + `","totalLength":"100"}`
		cl := newMock(t, http.StatusOK, body, func(capturedReq) {})
		got, err := cl.TellStatus("g1")
		if err != nil {
			t.Fatalf("TellStatus(%s): %v", c.server, err)
		}
		if s, _ := got["status"].(string); s != c.want {
			t.Fatalf("status %q → %q, want %q", c.server, s, c.want)
		}
	}

	// tellStatus 缺 status 字段 → 规整为空串跳过语义（不 panic、不注入键）。
	cl := newMock(t, http.StatusOK, `{"gid":"g3"}`, func(capturedReq) {})
	got, err := cl.TellStatus("g3")
	if err != nil {
		t.Fatalf("TellStatus: %v", err)
	}
	if _, has := got["status"]; has {
		t.Fatalf("缺失 status 字段不应被注入, 得 %v", got["status"])
	}

	// 任务列表（tellStopped 形态）：逐项规整。
	cl2 := newMock(t, http.StatusOK,
		`[{"gid":"a","status":"complete"},{"gid":"b","status":"error"},`+
			`{"gid":"c","status":"active"},{"gid":"d","status":"waiting"}]`,
		func(capturedReq) {})
	list, err := cl2.TellStopped()
	if err != nil {
		t.Fatalf("TellStopped: %v", err)
	}
	want := []string{"done", "error", "running", "paused"}
	for i, w := range want {
		if s, _ := list[i]["status"].(string); s != w {
			t.Fatalf("list[%d].status = %q, want %q", i, s, w)
		}
	}
}
