// select_files_test.go —— BTFRAGSEL-20261211：xdownload.selectFiles RPC 验收
// + taskDetail 的文件选择字段契约。
//
// 注入点说明：Server 持有具体 *scheduler.Scheduler（无接口/无 fake 注入面），
// 因此成功路径用真实调度器 + 未注入 BT 管理器的磁力任务跑通——这种形态下
// 调度层只会"落盘选择集合"（会话必然不存在），正好覆盖"元数据未就绪先勾选"
// 这条最主要的前端链路；引擎侧的优先级重排由 bt 包 select_test.go 覆盖。
package rpc

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

// callRaw 用原始 JSON 参数走 dispatch（已鉴权），用于构造"类型非法"的参数形态。
// rpc_test.go 的 call() 只接受 any（会被 json.Marshal 规范化），无法表达坏 JSON。
func callRaw(t *testing.T, s *Server, method string, raw ...json.RawMessage) *jsonRpcResponse {
	t.Helper()
	r := httptest.NewRequest("POST", "/jsonrpc", nil)
	r.Header.Set("Authorization", "Bearer t0ken")
	return s.dispatch(r, &jsonRpcRequest{ID: json.RawMessage(`"t1"`), Method: method, Params: raw})
}

// 成功路径：勾选集合落盘、详情回显、且不影响既有 tellStatus 契约。
func TestSelectFilesRPC_Success(t *testing.T) {
	s, sched, _ := newTestServer(t)
	resp := call(t, s, "aria2.addUri", []string{"magnet:?xt=urn:btih:abcdefgh"})
	if resp.Error != nil {
		t.Fatalf("addUri(magnet) err = %v", resp.Error)
	}
	gid := fmt.Sprint(resp.Result)

	r := call(t, s, "xdownload.selectFiles", map[string]any{"gid": gid, "indices": []int{2, 0, 2}})
	if r.Error != nil {
		t.Fatalf("selectFiles err = %v", r.Error)
	}
	if got, _ := r.Result.(string); got != "OK" {
		t.Fatalf("result = %#v, want \"OK\"", r.Result)
	}
	// 调度层：去重 + 升序
	sel := sched.SelectedFilesOf(gid)
	if len(sel) != 2 || sel[0] != 0 || sel[1] != 2 {
		t.Fatalf("selectedFiles = %v, want [0 2]", sel)
	}

	// 详情回显：顶层 selectedFiles（供元数据未就绪时前端回显）
	d := call(t, s, "xdownload.getTaskDetail", gid)
	if d.Error != nil {
		t.Fatalf("getTaskDetail err = %v", d.Error)
	}
	det, _ := d.Result.(map[string]any)
	if det == nil {
		t.Fatalf("detail type %T", d.Result)
	}
	arr, ok := det["selectedFiles"].([]int)
	if !ok || len(arr) != 2 || arr[0] != 0 || arr[1] != 2 {
		t.Fatalf("detail.selectedFiles = %#v, want [0 2]", det["selectedFiles"])
	}
	// 契约样例（-v 可见）：无会话时 bt 块缺省，选择集合走顶层 selectedFiles。
	if wire, err := json.MarshalIndent(d.Result, "", "  "); err == nil {
		t.Logf("taskDetail 线格式（元数据未就绪、已勾选 [0,2]）：\n%s", wire)
	}
	// 无 BT 会话：不出 bt 块（既有契约不变），isBT 仍为 true
	if _, has := det["bt"]; has {
		t.Fatalf("无会话时不应出现 bt 块: %v", det["bt"])
	}
	if isBT, _ := det["isBT"].(bool); !isBT {
		t.Fatalf("isBT = %v, want true", det["isBT"])
	}

	// 全选（nil）在 wire 上是 null：清不掉"选择"但能如实表达状态——
	// 新建的 HTTP 任务作对照，nil → null（typed nil 切片在接口里非 nil，
	// 所以断言 wire 形态而不是 Go 值）。
	httpResp := call(t, s, "aria2.addUri", []string{addProbeURI}, map[string]any{"out": "x.bin"})
	httpGID := fmt.Sprint(httpResp.Result)
	d2 := call(t, s, "xdownload.getTaskDetail", httpGID)
	if _, has := d2.Result.(map[string]any)["selectedFiles"]; !has {
		t.Fatal("selectedFiles 字段必须恒存在（nil → null）")
	}
	wire, err := json.Marshal(d2.Result)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(wire), `"selectedFiles":null`) {
		t.Fatalf("全选任务 selectedFiles 线格式 = %s, want \"selectedFiles\":null", wire)
	}
	// tellStatus 维持既有字段（不塞 BT 选择键，避免 aria2 层语义漂移）
	st := call(t, s, "aria2.tellStatus", gid)
	stm, _ := st.Result.(map[string]any)
	if _, has := stm["selectedFiles"]; has {
		t.Fatal("aria2.tellStatus 不应新增 selectedFiles 键")
	}
}

// 参数校验：缺参数 / 缺 gid / 空 indices / 非 BT / 未知 gid 全部 -1 且带可读文案。
func TestSelectFilesRPC_Validation(t *testing.T) {
	s, _, _ := newTestServer(t)

	// 完全无参数
	if r := call(t, s, "xdownload.selectFiles"); r.Error == nil || r.Error.Code != -1 {
		t.Fatalf("无参数应 -1, got %+v", r.Error)
	}
	// 缺 gid
	r := call(t, s, "xdownload.selectFiles", map[string]any{"indices": []int{0}})
	if r.Error == nil || !strings.Contains(r.Error.Message, "gid 不能为空") {
		t.Fatalf("缺 gid err = %+v", r.Error)
	}
	// gid 空白（TrimSpace 后为空）
	r = call(t, s, "xdownload.selectFiles", map[string]any{"gid": "   ", "indices": []int{0}})
	if r.Error == nil || !strings.Contains(r.Error.Message, "gid 不能为空") {
		t.Fatalf("空白 gid err = %+v", r.Error)
	}

	// 建一个 BT 任务供后面的 indices 断言使用
	btGID := fmt.Sprint(call(t, s, "aria2.addUri", []string{"magnet:?xt=urn:btih:abcdefgh"}).Result)

	// 缺 indices 字段 / 空数组：都按"空"处理并说明原因
	for _, params := range []map[string]any{
		{"gid": btGID},
		{"gid": btGID, "indices": []int{}},
		{"gid": btGID, "indices": nil},
	} {
		r = call(t, s, "xdownload.selectFiles", params)
		if r.Error == nil || !strings.Contains(r.Error.Message, "indices 不能为空") {
			t.Fatalf("空 indices(%v) err = %+v", params, r.Error)
		}
	}

	// 非 BT 任务：调度层的 ErrSelectNotBT 文案透传
	httpGID := fmt.Sprint(call(t, s, "aria2.addUri", []string{addProbeURI}, map[string]any{"out": "y.bin"}).Result)
	r = call(t, s, "xdownload.selectFiles", map[string]any{"gid": httpGID, "indices": []int{0}})
	if r.Error == nil || !strings.Contains(r.Error.Message, "仅 BT/磁力任务") {
		t.Fatalf("非 BT err = %+v", r.Error)
	}
	if r.Error.Code != -1 {
		t.Fatalf("非 BT error code = %d, want -1", r.Error.Code)
	}

	// 未知 gid
	r = call(t, s, "xdownload.selectFiles", map[string]any{"gid": "nope", "indices": []int{0}})
	if r.Error == nil || !strings.Contains(r.Error.Message, "不存在") {
		t.Fatalf("未知 gid err = %+v", r.Error)
	}

	// 参数类型错误（indices 不是数组）→ 解析失败文案
	bad := callRaw(t, s, "xdownload.selectFiles",
		json.RawMessage(`{"gid":"`+btGID+`","indices":"0,2"}`))
	if bad.Error == nil || !strings.Contains(bad.Error.Message, "参数解析失败") {
		t.Fatalf("坏参数 err = %+v", bad.Error)
	}
}

// bt.files 字段契约：btFileItems(nil) 必须是"空数组"而非 null（前端 .map 不炸），
// 且键集合固定为 index/path/length/completed/selected。
func TestBTFileItemsContract(t *testing.T) {
	items := btFileItems(nil)
	if items == nil {
		t.Fatal("btFileItems(nil) 必须返回空切片（JSON [] 而非 null）")
	}
	b, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "[]" {
		t.Fatalf("序列化 = %s, want []", b)
	}
}
