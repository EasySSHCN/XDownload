# W-08 第二增量：真实 Go enginefacade adapter 接入 contract-runner（2026-12-20）

- 执行：W-08 子代理（w08-adapter）。
- 范围：新增 `cmd/xdengine-adapter/`、`mobile/tools/contract-runner/adapters/`、`mobile/contracts/cases/p1-chain-real.cases.json` 与本文件；未触碰 `mobile/contracts/` 既有真源（schema、p1-chain.cases.json、examples）、`runner.mjs`、`internal/enginefacade`、桌面入口、`mobile/spike/`、`releases/`；未构建 Android、未开真机。
- 结论：**真实链路 `runner.mjs --adapter "<go adapter>"` 跑通 `p1-chain-real` 用例，输出 `RUNNER PASS ... steps=11/11 ... seq=1..12 monotonic=true contiguous=true`，退出码 0**；Go 单测 2/2 PASS（exit 0）；自测脚本 12/12 PASS（exit 0，含正例 + 两个负例）；结束后残留 fixture 进程 0。

## 1. 文件清单与行数（新增文件）

| 文件 | 行数 | 职责 |
|---|---:|---|
| `cmd/xdengine-adapter/main.go` | 243 | Go adapter：stdin JSONL 指令 → `enginefacade.Engine.Call`；订阅事件逐行写 stdout；`--data-dir`/`--work-dir`/`--version` |
| `cmd/xdengine-adapter/main_test.go` | 332 | `go test`：httptest 慢速夹具 + adapter 正例链路（start/add/connecting/downloading/completed/notify/stop + seq 连续 + 8 KiB 分块限速）与负例（E_UNSUPPORTED/E_INVALID/E_NOT_FOUND/坏 JSON/未知消息类型） |
| `mobile/tools/contract-runner/adapters/xdengine-adapter.selftest.mjs` | 191 | 端到端自测：`go build`（CGO_ENABLED=0）→ 起 fixture-server（port 0）→ runner 正例（PASS, exit 0）→ 负例 A（fault=503 → RUNNER FAIL, exit 1）→ 负例 B（原生 JSONL 协议错误响应/坏 JSON error 行/正常 shutdown） |
| `mobile/contracts/cases/p1-chain-real.cases.json` | 224 | 真实引擎用用例副本（仅调整 task.add options 与默认 fixtureUrl 的限速/首包延迟；步骤断言、schema 钩子、seq 策略与 `p1-chain.cases.json` 一致） |
| `mobile/docs/p1/w08-increment2.md` | 本文件 | 协议、启动方式、注入方式、正负例证据、未完成项 |

## 2. adapter 协议（与 runner 现状对齐）

runner 的 `--adapter <cmd>` 走 `spawn(cmd, { shell: true })`，stdin/stdout 每行一个 JSON；`runner.mjs` 本次**保持原样**（协议与用例容忍规则未扩，真实引擎完全适配现有协议）。

| 方向 | 消息 |
|---|---|
| runner → adapter | `{"type":"call","callId":"s02-add","request":{"v":1,"id":"s02-add","method":"task.add","params":{...}}}` |
| adapter → runner | `{"type":"response","callId":"s02-add","response":{"v":1,"ok":true,"result":{...}}}` |
| adapter → runner | `{"type":"response","callId":"...","response":{"v":1,"ok":false,"error":{"code":"E_...","retryable":false,"detail":"..."}}}`（facade 业务错误原样映射） |
| adapter → runner | `{"type":"event","event":{"v":1,"seq":N,"ts":...,"type":"...","data":{...}}}`（任意时刻，订阅回调转发） |
| adapter → runner | `{"type":"error","callId":"...","message":"..."}`（坏 JSON / 坏 request / 未知消息类型） |
| runner → adapter | `{"type":"shutdown"}` → adapter 退订、`Destroy()`、退出码 0 |

实现要点：

- 方法调用直接 `enginefacade.Engine.Call(method, params)`，覆盖 facade 当前全部方法：`engine.start/stop/info`、`task.add/list/get/action`、`settings.get/patch`、`queue.stats`、`events.resync`；**不起 HTTP RPC**、不读桌面配置。
- 启动时 `enginefacade.New(Options{DataDir, WorkDir, Version})` 并 `Subscribe`；事件回调把 facade 产出的完整 Event JSON 嵌入 `{"type":"event","event":...}` 行。call goroutine 与事件 goroutine 共用带互斥锁的 `lineWriter`，每次写入完整一行（含换行），不会交错。
- stdout 只写协议行；启动信息/诊断写 stderr（`xdengine-adapter: dataDir=... workDir=...`）。
- 未传 `--data-dir` 时用系统临时目录并在退出前清理；传入时保留（selftest 用临时目录）。
- 支持 `CGO_ENABLED=0` 构建（Windows amd64 实测，产物体积约 37 MB，来自既有 scheduler 依赖）。

## 3. 启动方式

```powershell
cd XDownload
$env:CGO_ENABLED='0'
go build -o "$env:TEMP\xdengine-adapter.exe" ./cmd/xdengine-adapter

# 起夹具（另开终端或由脚本启动；stdout 输出 FIXTURE_LISTENING port=<端口>）
node mobile/tools/fixture-server/server.mjs --root mobile/contracts/examples --port 0

# 跑真实链路（端口替换为实际值；示例 URL 带首包延迟+限速以稳定观测 downloading）
node mobile/tools/contract-runner/runner.mjs --cases mobile/contracts/cases/p1-chain-real.cases.json `
  --adapter "`"$env:TEMP\xdengine-adapter.exe`" --data-dir `"$env:TEMP\xd-adapter-data`"" `
  --fixture-url "http://127.0.0.1:<port>/files/sample.bin?size=65536&seed=7&slowStart=120&throttleBps=65536" `
  --timeout-ms 10000
```

## 4. cases 注入方式与相对 MOCK 用例的 diff

- 新增 `p1-chain-real.cases.json`，**原有 `p1-chain.cases.json` 与 schema 保持原样**；URL 仍用 `{fixtureUrl}` 占位符，由 `runner.mjs --fixture-url <url>` 或 `--var fixtureUrl=<url>` 注入（selftest 启动 fixture-server 后解析 `FIXTURE_LISTENING port=` 并注入）。
- `p1-chain-real` 相对 `p1-chain` 的差异（仅数据，非校验规则）：
  1. `s02-add.params.options` 去掉 `targetRef: "mediastore:downloads"` 与 `connections: 1`，保留 `relDir: "XDownload"`、`conflict: "rename"`。原因：facade 当前对非 `private` targetRef（未注册 host ops）与 per-task connections 明确返回 `E_UNSUPPORTED`（`internal/enginefacade/tasks.go:79-84,111-113`），MOCK 不校验这两项；保留它们会让真实引擎在 task.add 即失败。
  2. `fixtureUrl` 默认值追加 `slowStart=120&throttleBps=65536`。原因：本地 64 KiB 下载在 500 ms 引擎 tick 内完成时，`downloading` 状态可能来不及被观测（MOCK 用定时器脚本保证顺序）；夹具限速后真实引擎在 pause/resume 后都有可观测的 downloading→paused→downloading→completed 状态序列，无需放宽 runner 的事件匹配或 schema 校验。
  3. 其余步骤（s01…s11）、`expect`/`match`、`save`、schema 钩子、`seq` 策略（first=1、monotonic、contiguous）与 `p1-chain.cases.json` 完全相同。

## 5. 自测命令、退出码与关键输出

### 5.1 Go 单测

```powershell
cd XDownload
$env:CGO_ENABLED='0'
go test ./cmd/xdengine-adapter -count=1 -v
```

退出码 **0**，关键输出：

```text
=== RUN   TestAdapterPositiveChain
--- PASS: TestAdapterPositiveChain (1.60s)
=== RUN   TestAdapterNegativeErrors
--- PASS: TestAdapterNegativeErrors (0.00s)
PASS
ok  	github.com/xdownload/xdownload/cmd/xdengine-adapter	2.939s
```

`go vet ./cmd/xdengine-adapter` 退出码 **0**（无输出）。

### 5.2 端到端自测（Go adapter + fixture-server + runner）

```powershell
cd XDownload
node mobile/tools/contract-runner/adapters/xdengine-adapter.selftest.mjs
```

退出码 **0**，关键输出（脚本内部构建到临时目录，起停均由脚本管理）：

```text
PASS go build (CGO_ENABLED=0) succeeds — exit=0 bin=...\xdengine-adapter.exe
PASS fixture-server listening — port=50400
--- positive runner stdout ---
RUNNER PASS case=p1-chain-real adapter="...\xdengine-adapter.exe" --data-dir "...\data-positive" steps=11/11 validations=51 events=12 seq=1..12 monotonic=true contiguous=true
RUNNER JSON ...\result-positive.json
--- positive runner stderr ---
xdengine-adapter: dataDir=...\data-positive workDir=...\data-positive\work
PASS positive runner exit code 0 — exit=0
PASS positive runner prints RUNNER PASS
PASS positive result JSON written — ...\result-positive.json
--- negative-A runner stdout ---

--- negative-A runner stderr ---
xdengine-adapter: dataDir=...\data-negative workDir=...\data-negative\work
RUNNER FAIL case=p1-chain-real adapter="...\xdengine-adapter.exe" --data-dir "...\data-negative" steps=3/11 validations=18 failed=0 events=5
FAIL step=s04-upsert-downloading kind=expectEvent timeout after 10000ms waiting for event=task.upsert match={"type":"task.upsert","data.task.id":"...","data.task.state":"downloading","data.changed":{"includes":"state"}}; buffered=[task.upsert#4(failed),task.notify#5]
PASS negative-A runner exit code 1 — exit=1
PASS negative-A runner prints RUNNER FAIL
PASS raw protocol engine.start ok=true — {"type":"response","callId":"p-start","response":{"v":1,"ok":true,"result":{"state":"running"}}}
PASS raw protocol engine.info returns caps
PASS raw protocol task.add(ftp) -> E_UNSUPPORTED — {"code":"E_UNSUPPORTED","retryable":false,"detail":"kind ftp is P4; increment 1 enables http only"}
PASS raw protocol bad JSON -> error line — {"type":"error","message":"bad json: invalid character 'n' looking for beginning of object key string"}
PASS raw protocol shutdown exit 0 — exit=0
XDENGINE-ADAPTER-SELFTEST PASS checks=12 failures=0
```

说明：正例中真实引擎事件序为 `engine.state(starting,running)` → `task.upsert connecting`（rev1）→ `task.upsert downloading`（rev2，changed 含 state）→ `task.upsert paused`（rev3）→ 进度/连接更新（paused 下 changed=[connections]）→ resume 后 `connecting`（rev5）→ `downloading`（rev6）→ 期间 `queue.stats`（seq9）→ `task.upsert completed`（rev7，changed 含 state）→ `task.notify completed` → `engine.state stopping`；seq 连续 1..12，到达校验与步骤钩子共 51 项全过。`engine.stop` 的 `stopped` 事件在 runner 关闭 adapter 前未落入结果（结果以 `stopping` 结尾），不影响 seq 连续性与运行器判定。

### 5.3 负例

- **负例 A（真实引擎网络失败路径）**：`--fixture-url "http://127.0.0.1:<port>/files/sample.bin?size=65536&seed=7&fault=503"`。真实引擎 probed/下载阶段得到 HTTP 503，事件流出现 `task.upsert failed` + `task.notify failed`，`downloading` 事件不出现；runner 在 s04 超时后 `RUNNER FAIL ... steps=3/11`，退出码 **1**。证明引擎错误状态与事件经 adapter 真实传递，且 runner 对真实失败判 FAIL。
- **负例 B（协议/业务错误）**：向 adapter 原生 stdin 发送 `task.add`（`kind=ftp`）→ 收到 `ok:false, error.code=E_UNSUPPORTED`（与 facade 错误一致）；发送坏 JSON → 收到 `{"type":"error","message":"bad json: ..."}`；随后 `shutdown` 退出码 0。证明错误响应与协议错误行均按 runner 约定输出。

### 5.4 残留进程核对

```powershell
$left = Get-CimInstance Win32_Process | Where-Object { $_.CommandLine -match 'fixture-server[\\/]server\.mjs' }
"LEFTOVER_FIXTURE_PROCESSES=$(@($left).Count)"
# LEFTOVER_FIXTURE_PROCESSES=0
```

自测脚本的 `finally` 中终止自己启动的 fixture-server 并删除临时目录（重试 3 次）；手工验证时启动的 fixture 进程已按 PID 终止。

## 6. 环境观察与规避

- 本地 Windows 首次冷启动新构建的 37 MB 可执行文件时，进程启动耗时可达数秒（疑为安全软件扫描）；曾出现 `--timeout-ms 2500` 下 `s01-start` 超时，改回 10000 ms 后连续 3 次正例 PASS。真实链路与 CI 建议使用 `--timeout-ms 10000`；这是环境冷启动波动，非 adapter 逻辑问题。
- `completedAt`/`startedAt` 在真实引擎事件中目前为 `null`（facade 既有 TODO：scheduler 未暴露时间戳）；用例 s09 的 `data.task.completedAt.exists=true` 对 `null` 成立，契约 schema 允许 null。若要断言非空时间戳，需后续在 `internal/enginefacade` 补齐（本增量未动引擎核心）。
- 真实引擎在 paused 状态仍会发一条 `task.upsert`（changed=[connections]），且期间会发 `queue.stats`；用例的 `expectEvent` 采用 first-match + 状态匹配，可自然跳过这些事件，未出现误匹配。

## 7. 排除项（未采用方向与依据）

- **未扩 runner 协议/容忍规则**：现有 JSONL 协议已满足需求；通过 `p1-chain-real.cases.json` 的 options 修正与夹具限速即可稳定匹配 MOCK 语义，避免降低 schema 或 seq 校验强度。
- **未改 `internal/enginefacade`**：`connections` 覆盖与 `mediastore` targetRef 属于当前 P1 明确未接线能力（返回 `E_UNSUPPORTED`），用例侧绕开即可，不动引擎核心。
- **未使用桌面 HTTP RPC/桌面入口**：adapter 直接调 facade，`CGO_ENABLED=0` 可编可跑，符合本机禁运行被测 Windows 端的约束。
- **未采用 adapter 内起 httptest 的方式作为端到端夹具**：端到端统一用 `mobile/tools/fixture-server/server.mjs` 以覆盖真实 HTTP 下载链路；httptest 仅用于 Go 单测内的快速自包含验证。
- **未把 MOCK 用例当作真实通过证据**：本文件的正例全部来自真实 enginefacade + 真实 HTTP 传输，与第一增量的 MOCK 结果分开记录。

## 8. 未完成项 / 下一增量

1. **Android JNI adapter**：本次只完成桌面 Go JSONL adapter；Android 侧需走 `xd_call`/`xd_subscribe`（或等效 JNI 桥）实现同一 JSONL 协议，并用同一 `p1-chain-real` 用例运行；涉及 Android 构建与真机/模拟器通道，本增量未做。
2. **真实 UI 绑定**：本 adapter 只验证引擎契约链路，不含 Kotlin/ArkUI 页面与引擎的实际交互。
3. **HLS / BT / FTP 夹具与用例**：fixture-server 现有 HTTP 夹具；HLS 10 段、BT 种子、FTP 小样本、重定向、缺 Content-Length 等尚未覆盖。
4. **契约用例扩展**：64 KB 载荷上限、`E_TIMEOUT`/`E_CANCELLED`、`events.resync` 补拉、`task.list` 分页、settings、`engine.warning` 等仍未纳入 p1 用例；`queue.stats` 事件已被真实链路观测（seq9）但尚无独立断言步骤。
5. **真实时间戳**：`startedAt`/`completedAt` 仍为 null（facade TODO），需要引擎侧后续增量补齐。
6. **CI 集成**：`xdengine-adapter.selftest.mjs` 目前手工运行；下一步与 fixture-server selftest、contract-runner、contract-check、codegen --check 串入流水线并归档 JSON 结果。
7. **未知事件类型容忍开关**：runner 仍按 schema 枚举硬校验未知事件（与契约 §10.3 忽略并计数口径不同）；本次真实引擎只产出契约内事件，未触发该差异。

## 9. 禁用词自检

对本次新增的 5 个文件（含本文件）按指定禁用词做字面量搜索，结果见交付回报（范围：`cmd/xdengine-adapter/`、`mobile/tools/contract-runner/adapters/`、`mobile/contracts/cases/p1-chain-real.cases.json`、本文件）。
