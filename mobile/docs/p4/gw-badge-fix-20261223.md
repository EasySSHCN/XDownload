# GW-BADGE-FIX-20261223：WebUI 完成页签徽标计数恒 0

## 根因
- WebUI 顶栏徽标 `tabCounts()`（app.js:2961）无 WS 时取 `aria2.getGlobalStat` 的
  `numActive/numWaiting/numStopped`（6s 缓存；E2E9 三徽标 0/0/0 即此路径）。
- gwrun2 legacy 桥 `aria2.getGlobalStat` 把 `numStopped` 错映为 `queue.stats.Paused`；
  完成列表 `tellStopped` 返回 completed+failed（GW-LIST-FIX 后 status=complete）→ 列表 1、徽标 0。
  `numWaiting` 也漏算 `Paused`，与列表（waiting+paused）及桌面 `GlobalStat` 口径不一致。
- 排除：dist 已使 tellStopped 回填 payload.bin（列表正常）；手机 WebUI 无 EventSource、
  壳回推非本缺口路径；v2 `queue.stats` schema 无 stopped 字段（非其缺陷）。

## 修法（最小改动；v1/v2 契约零变化，桌面/dist 零差异）
- gateway.go `aria2.getGlobalStat`：`numWaiting = Waiting+Paused`；
  `numStopped = task.list{filter:completed}.total + task.list{filter:failed}.total`
  （新增 `legacyTaskCount` 读 v2 Total，不受分页上限影响）；/jsonrpc 与 /gw/jsonrpc 同 handler。
- 单测 `TestGatewayLegacyGlobalStatBadgeCounts`：1 暂停+1 完成 → 徽标计数与
  tellActive/Waiting/Stopped 列表条数一致（stopped=1 status=complete；waiting=1 paused）。
- WebUI dist 未改，无需双源同步/重编 HAP。

## 验证证据
- `CGO_ENABLED=0 go test -count=1 ./internal/gateway/... ./internal/webui/...` → ok
  （gateway 36.1s / webui 2.2s，含新用例），gofmt 干净。
- 本机全链回环 `mobile/tools/gw-badge-fix-check.ps1`
  → `build/gw-badge-fix-20261223/run-20261223-143544/result.log`：
  task 4cc6c02948821c8d completed 2,097,152B；双前缀 `webui-badge-vs-list-jsonrpc`/
  `-gw-jsonrpc`：badge(active/waiting/stopped)=0/0/1，list=0/0/1（完成徽标=列表=1）；
  tellStopped status=complete；task.list{filter:completed} matched=1 total=1；
  SSE task.notify completed；产物 sha256 c5d84062…d7e6 与 seed 一致；
  `GW-BADGE-FIX-CHECK=OK`，cleanup alive=0 portsFree=True/True。
- gwrun2 重编（`CGO_ENABLED=0 go build -o mobile/tools/gwrun/gwrun2.exe ./mobile/tools/gwrun`）：
  sha256=4be9e646a990d473b0520ff553bde7d81c1614fc0195331c9a8ba9cb6268c9fe
  size=38532608（2026-12-23 14:34:59；旧 1b05d112…48f2 作废）。HAP 未改 af631273…6b4ec4 沿用。
