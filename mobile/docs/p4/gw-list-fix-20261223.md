# GW-LIST-FIX-20261223：完成任务列表回填缺口（E2E8 F2 WebUI 完成 0）

## 根因（最小修点：gateway legacy 桥状态词表）
- 链路：WebUI（web/dist/app.js:162/1021/1028）完成页签 → `rpc("aria2.tellStopped")`
  → `POST /jsonrpc` → gwrun2 legacy 桥（gateway.go `handleLegacyJSONRPC`）
  → `ariaStatusOf` 把 facade `completed` 映射成 **`"done"`**。
- WebUI 词表：`tabStatuses.stopped = ["complete","error"]`（app.js:165），移动卡片入口
  `M.renderTasks` 对 `!statusMatches(tk.status)` 的列表**整体丢弃**（app.js:2904）；
  桌面表格也按 `status === "complete"` 渲染（app.js:882/927）。于是 `done` 全部被丢 →
  「下载 0/等待 0/完成 0/暂无任务」；切页签/下拉只重复同一查询，故不回填。
- 标尺：引擎 /jsonrpc 透出层一直是 aria2 标准词表（internal/rpc taskstatus_aria_test.go
  期望 `complete`），只有网关桥把它改成了内部词 `done`；壳 SpeedCard 也按 `complete`
  判定（另兼容 done），EngineWatch 则只认 `done`（历史口径）。
- 排除项：② `/gw/rpc task.list` 无缺陷——`filter:"completed"` 返回该任务 `state=completed`
  （p4-tasklist.json / 预演断言）；③ 壳 `nxdOnTaskUpsert` 回推 WebUI 无消费者（WebUI 无该
  回调，只轮询 aria2.*），不是本缺口路径；④ SSE `task.notify completed` 只驱动壳通知面，
  WebUI 无 EventSource，列表靠 800ms 轮询+页签刷新，SSE 事件本身不丢。

## 修法（壳零逻辑改动，服务端单点）
- `internal/gateway/gateway.go` `ariaStatusOf`：`TaskCompleted → "complete"`（与 /jsonrpc
  透出层、WebUI、SpeedCard 同词表）；注释同步。
- `harmony/.../common/enginewatch.ets`：完成判定 `st === 'complete' || st === 'done'`
  双向兼容（避免网关改词表后老 EngineWatch 把完成误判失败）。
- 单测：`TestGatewayCompletedTaskListFill`（gateway_test.go）——HTTP fixture 建任务→
  completed→SSE `task.notify completed`→legacy tellStopped `status=complete` 且长度对账→
  `/gw/rpc task.list{filter:completed}` 含该任务 `state=completed`。
- 预演脚本：`mobile/tools/gw-list-fix-check.ps1`（全回环，token 不落证据）。

## 验证证据
- `CGO_ENABLED=0 go test ./internal/gateway/... ./internal/webui/...` → 全 PASS
  （gateway 36.1s，含新用例；webui ok）。
- 本机全链预演（seedbox 127.0.0.1:22346 → gwrun2 127.0.0.1:22345，magnet x.pe）：
  `build/gw-list-fix-20261223/run-20261223-121830/result.log`：
  task 3bc289666504162b completed 2,097,152B；legacy `/jsonrpc` 与 `/gw/jsonrpc`
  tellStopped 均 `status=complete`；`/gw/rpc task.list{filter:completed}` matched=1；
  SSE task.notify completed；产物 sha256 0112ffc4…b2d304 与 seed 一致；
  `GW-LIST-FIX-CHECK=OK`，cleanup alive=0 portsFree=True/True。
- gwrun2 重编：`CGO_ENABLED=0 go build -o mobile/tools/gwrun/gwrun2.exe ./mobile/tools/gwrun`
  sha256=1b05d112dfe813a1dd432b17e02e30e7d1bd3196b7c4945f1928c886e7b348f2
  size=38529536（2026-12-23 12:16:56，旧 89467537…CEFB 作废）。
