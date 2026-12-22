# W-08 第一增量：fixture-server + contract-runner 起步（2026-12-20）

- 执行：W-08 子代理（w08-fixture）。
- 范围：仅新建 `mobile/tools/fixture-server/`、`mobile/tools/contract-runner/`、`mobile/contracts/cases/p1-chain.cases.json` 与本文件；未触碰引擎/端代码；未构建 Android/Go；未开真机。
- 结论：fixture-server 自测 **29/29 PASS（exit 0）**；contract-runner 的 MOCK 正向用例 **11/11 PASS（exit 0）**、`--adapter <cmd>` 通路 **11/11 PASS（exit 0）**；schema 校验失败负例 **exit 1**。**MOCK 全绿只证明 runner + 校验链可跑，不代表真实 Go 引擎已接入。**

## 1. 产物清单（行数）

| 文件 | 行数 | 职责 |
|---|---:|---|
| `mobile/tools/fixture-server/server.mjs` | 796 | 零依赖 HTTP 夹具服务器（healthz / files / Range / ETag / 限速 / fault） |
| `mobile/tools/fixture-server/selftest.mjs` | 441 | 夹具自测（自起子进程、结束必停，29 项检查） |
| `mobile/tools/fixture-server/README.md` | 69 | 夹具用法/参数/路由/限制 |
| `mobile/tools/contract-runner/runner.mjs` | 773 | 契约 runner（用例执行、schema 钩子校验、expect、seq 断言、JSON 结果） |
| `mobile/tools/contract-runner/mock-adapter.mjs` | 312 | 内置内存 MOCK 适配器（脚本化 P1 链路；含 mutation 负例注入） |
| `mobile/tools/contract-runner/adapter-mock.mjs` | 45 | MOCK 的 JSONL 子进程包装（验证 `--adapter <cmd>` 通路） |
| `mobile/tools/contract-runner/schema-lite.mjs` | 186 | 零依赖 JSON Schema 子集校验器（与 contract-check 同口径） |
| `mobile/tools/contract-runner/util.mjs` | 127 | 路径读写、深比较、`{placeholder}` 插值 |
| `mobile/tools/contract-runner/README.md` | 137 | runner 用法/用例格式/adapter 接口/下一增量接入点 |
| `mobile/contracts/cases/p1-chain.cases.json` | 226 | P1 最小链路用例表（11 步，带 schema 钩子与 `{fixtureUrl}` 占位符） |
| `mobile/docs/p1/w08-increment1.md` | 160 | 增量说明与自测证据 |

## 2. 做了什么

### 2.1 fixture-server（`server.mjs`）

- CLI：`--host 127.0.0.1 --port 0 --root <dir> --no-range --no-etag --throttle-bps N --chunk-size N --fault-once 500 --etag-v1/--etag-v2 --log-file <path>`；启动后 stdout 固定输出 `FIXTURE_LISTENING port=<实际端口>`。
- 路由：
  - `GET|HEAD /healthz` → 200 `ok`。
  - `GET|HEAD /files/<name>`：读 `--root` 下文件；`?size=N&seed=S` 时流式生成确定性内容（每 4096 字节一块 xorshift32，按块定位，支持任意 Range 起点，内存占用与文件大小无关）。
  - Range：单段 `bytes=start-end` / `bytes=start-` / `bytes=-suffix`；206 + `Content-Range` + `Content-Length`；不可满足 416 + `Content-Range: bytes */size`；`--no-range` 忽略 Range 返回 200（`Accept-Ranges: none`）。
  - ETag + `If-Range`：匹配走 206，版本不符走 200 全量；ETag 版本由 `--etag-v1/--etag-v2` 或查询参数 `etag=v1|v2` 指定；`--no-etag` 时不发 ETag 且忽略 `If-Range`。
  - 限速：每请求独立 token bucket（容量 chunk-size、初始令牌 0、每次唤醒攒约 20ms 额度）；`--throttle-bps` 默认值，可被 `?rate=`/`?throttleBps=` 覆盖。
  - 注入：`?slowStart=ms`/`delayMs`/`ttfbMs` 首包延迟；`/fault/status?code=500&once=1`（首次返回 code、再次 200）；`/fault/drop?after=N` 发 N 字节后销毁连接；`/files/...?dropAfter=N`、`?fault=CODE` 亦可。
- 日志：每个响应结束时 stdout 输出 `REQ ts=... method=... path=... range=... status=... bytes=...`，`--log-file` 同时追加（带 ISO 时间戳前缀）。
- 自测 `selftest.mjs` 覆盖：普通 200、HEAD、路径穿越拦截、Range 206、二次续传 Range、open-ended、suffix、416、If-Range 匹配/不符、ETag 变化→200、slowStart、限速、fault 500 once→200、`/fault/status once`、drop 断流后 Range 续传、`--no-range`、`--no-etag`、日志文件写入。

### 2.2 contract-runner（`runner.mjs` + 用例表）

- 用例表 `mobile/contracts/cases/p1-chain.cases.json` 描述 P1 最小链路（11 步）：
  `s01-start(engine.start)` → `s02-add(task.add，urls[0].url = "{fixtureUrl}")` → `s03-upsert-connecting` → `s04-upsert-downloading` → `s05-pause(task.action)` → `s06-upsert-paused` → `s07-resume(task.action)` → `s08-upsert-resumed-downloading` → `s09-upsert-completed` → `s10-notify-completed(task.notify)` → `s11-stop(engine.stop)`。
- 每步带 `schema` 校验钩子，全部是 `engine-api.schema.json` 的 JSON Pointer：
  - 调用步：`request: #/$defs/Request`、`response: #/$defs/Response`、`result: #/$defs/methods/<method>/result`；
  - 事件步：`event: #/$defs/Event`、`data: #/$defs/eventData/<type>`。
- 校验：请求信封（含 method→params 的 if/then 绑定）、响应信封（ok/result/error 互斥）、成功响应 result 的方法模型、事件到达时的 `Event` + `eventData.<type>`、步骤显式钩子；`expect`/`match` 支持点路径 + `eq/in/includes/matches/exists/gte/lte/not`；`save` 把响应/事件里的值存为 `{var}`。
- `seq` 断言：默认 `first=1`、严格递增、连续 +1（契约 §7.1）；违例记入 `seq.violations` 与 `failures[]` 并使退出码为 1。
- 适配器：`--adapter mock`（内置内存桩）；`--adapter <cmd>`（JSONL 子进程协议：`call` → `response`/`event`/`error`，runner 发送 `shutdown`）。`adapter-mock.mjs` 把 MOCK 包装成子进程，用于验证 `<cmd>` 通路。
- 结果：`--json-out` 写出 `ok/exitCode/steps/calls/events/seq/validations/failures` 等字段，供后续 CI 与双端比对。
- 负例：`--mock-mutate <temp-file>` 对 MOCK 响应/事件注入 mutation（正式用例保持原样），用于验证校验失败路径 exit 1。
- README 已写清进程内 adapter 接口、`<cmd>` JSONL 协议、下一增量接入点（桌面 Go 适配器 / Android JNI 适配器）。

## 3. 怎么跑（在 `XDownload` 仓库根执行）

```powershell
# 夹具自测（29 项；自起子进程并全部停掉）
node mobile/tools/fixture-server/selftest.mjs

# MOCK 正向用例（exit 0）
node mobile/tools/contract-runner/runner.mjs --cases mobile/contracts/cases/p1-chain.cases.json --adapter mock

# --adapter <cmd> JSONL 通路（先用内置 MOCK 包装器验证；exit 0）
node mobile/tools/contract-runner/runner.mjs --cases mobile/contracts/cases/p1-chain.cases.json --adapter "node mobile/tools/contract-runner/adapter-mock.mjs"

# 负例：临时 mutation 让 task.add 响应 v=2（期望 exit 1）
node -e "require('fs').writeFileSync(process.argv[1], JSON.stringify({mutations:[{target:'response',method:'task.add',set:{v:2}}]}))" "$env:TEMP\xd-w08-mutate.json"
node mobile/tools/contract-runner/runner.mjs --cases mobile/contracts/cases/p1-chain.cases.json --adapter mock --mock-mutate "$env:TEMP\xd-w08-mutate.json"
Remove-Item "$env:TEMP\xd-w08-mutate.json"

# 机器可读结果
node mobile/tools/contract-runner/runner.mjs --cases mobile/contracts/cases/p1-chain.cases.json --adapter mock --json-out "$env:TEMP\xd-w08-result.json"
```

## 4. 自测证据（环境：Windows，Node v24.22.2）

### 4.1 fixture-server 自测

命令原文：

```powershell
cd XDownload
node mobile/tools/fixture-server/selftest.mjs
```

关键输出（exit code **0**）：

```text
PASS server prints FIXTURE_LISTENING with real port — port=54602
PASS GET /healthz -> 200 ok — status=200 body="ok"
PASS GET /files/<name> -> 200 full file — status=200 bytes=365
PASS Range bytes=0-9999 -> 206 + Content-Range — status=206 content-range=bytes 0-9999/100000 bytes=10000
PASS resume second Range bytes=10000-19999 -> 206 — status=206 content-range=bytes 10000-19999/100000 bytes=10000
PASS If-Range mismatch ETag -> 200 full — status=200 bytes=100000
PASS ETag changed (v1 -> v2) + old If-Range -> 200 full — status=200 bytes=100000 etagNew="xd-v2-100000-seed7"
PASS dropAfter=1234 interrupts connection — UND_ERR_SOCKET
PASS after drop, Range bytes=1234-29999 resumes -> 206 and content matches — status=206 content-range=bytes 1234-29999/100000 bytes=28766
PASS /fault/drop?after=4096 interrupts connection — UND_ERR_SOCKET
PASS /fault/drop after resume Range bytes=4096-8191 -> 206 and content matches — status=206 content-range=bytes 4096-8191/65536 bytes=4096
PASS --fault-once 500: first /files -> 500, second -> 200 full — first=500 second=200 bytes=1024
PASS /fault/status?code=503&once=1 -> first 503, second 200 — first=503 second=200
PASS --no-range: Range ignored -> 200 full, Accept-Ranges none — status=200 bytes=1000 accept-ranges=none
PASS --no-etag: no ETag, If-Range ignored, Range still 206 — status=206 bytes=10 etag=null
PASS throttle token bucket: measured <= rate*1.15 and not early — bytes=262144 elapsedMs=1028 measuredBps=255008 limitBps=262144 upperBound=301466
FIXTURE-SELFTEST PASS checks=29 failures=0
```

（完整输出另有：HEAD 200 无体、路径穿越 403、open-ended/suffix Range、416、If-Range 匹配、slowStart=200 实测 204.8ms、query fault=503、日志文件 21 行、stdout REQ 行等。）

### 4.2 contract-runner 正向（MOCK）

```powershell
node mobile/tools/contract-runner/runner.mjs --cases mobile/contracts/cases/p1-chain.cases.json --adapter mock
```

输出（exit code **0**）：

```text
RUNNER PASS case=p1-chain adapter=mock steps=11/11 validations=45 events=9 seq=1..9 monotonic=true contiguous=true
```

### 4.3 contract-runner 正向（`--adapter <cmd>` JSONL 通路）

```powershell
node mobile/tools/contract-runner/runner.mjs --cases mobile/contracts/cases/p1-chain.cases.json --adapter "node mobile/tools/contract-runner/adapter-mock.mjs"
```

输出（exit code **0**）：

```text
RUNNER PASS case=p1-chain adapter=node mobile/tools/contract-runner/adapter-mock.mjs steps=11/11 validations=45 events=9 seq=1..9 monotonic=true contiguous=true
```

说明：该通路当前接的是内置 MOCK 的 JSONL 包装器，仅证明 runner 的子进程协议可用；真实 Go/JNI 适配器尚未接入。

### 4.4 负例（校验失败响应 → exit 1）

临时 mutation 文件内容：

```json
{ "mutations": [ { "target": "response", "method": "task.add", "set": { "v": 2 } } ] }
```

命令原文与输出（stderr）：

```powershell
node -e "require('fs').writeFileSync(process.argv[1], JSON.stringify({mutations:[{target:'response',method:'task.add',set:{v:2}}]}))" "$env:TEMP\xd-w08-mutate.json"
node mobile/tools/contract-runner/runner.mjs --cases mobile/contracts/cases/p1-chain.cases.json --adapter mock --mock-mutate "$env:TEMP\xd-w08-mutate.json"
# exit code 1
```

```text
RUNNER FAIL case=p1-chain adapter=mock+mutate(1) steps=1/11 validations=8 failed=1 events=2
FAIL step=s02-add kind=call response schema failed: $.v: expected const 1, got 2
```

负例文件写在 `%TEMP%` 并在演示后删除；正式用例文件保持原样。

### 4.5 JSON 结果输出

```powershell
node mobile/tools/contract-runner/runner.mjs --cases mobile/contracts/cases/p1-chain.cases.json --adapter mock --json-out "$env:TEMP\xd-w08-result.json"
```

输出（exit code **0**）：

```text
RUNNER PASS case=p1-chain adapter=mock steps=11/11 validations=45 events=9 seq=1..9 monotonic=true contiguous=true
RUNNER JSON C:\Users\ZhenAn\AppData\Local\Temp\xd-w08-result.json
{"ok":true,"steps":"11/11","events":9,"seq":[1,2,3,4,5,6,7,8,9],"seqPolicy":{"first":1,"monotonic":true,"contiguous":true},"validations":45,"checks":45}
```

### 4.6 契约既有校验回归（确认未破坏契约真源）

```powershell
node mobile/tools/contract-check.mjs
# CONTRACT-CHECK PASS checks=39 examples=9 files (6 valid, 3 invalid expected)   exit 0
node mobile/tools/codegen/generate.mjs --check
# CODEGEN-CHECK PASS files=9 out=mobile/contracts/generated                    exit 0
```

### 4.7 结束后无后台进程

命令原文：

```powershell
$left = Get-CimInstance Win32_Process | Where-Object { $_.Name -eq 'node.exe' -and $_.CommandLine -match 'fixture-server[\\/]server\.mjs' }
"LEFTOVER_SERVER_PROCESSES=$(@($left).Count)"
```

输出：

```text
LEFTOVER_SERVER_PROCESSES=0
LEFTOVER_NODE_W08_PROCESSES=0
```

`selftest.mjs` 每个场景独立子进程（`--port 0`），场景结束 `kill` 并等待 `exit`；`runner.mjs` 退出前 `adapter.close()`，`adapter-mock.mjs` 收到 `shutdown` 后退出。

## 5. 未完成项 / 下一增量

1. **真实引擎 adapter**：桌面 Go 侧（把 `xd_call`/事件桥接为 JSONL 协议）与 Android JNI 侧适配器尚未接入；接入后用同一 `--adapter "<cmd>"` 跑同一用例表，并与本增量 MOCK 结果区分口径。
2. **CI 集成**：尚未接入流水线；下一步把 `fixture-server/selftest.mjs`、`contract-runner` 正向 + 负向、`contract-check.mjs`、`codegen --check` 串为 CI 任务，并归档 `--json-out` 结果。
3. **fixture 覆盖面**：HLS 10 段样例、FTP 小样本、BT 种子（含多文件）、重定向、Content-Length 缺失、磁盘满/限容夹具尚未实现（主方案 §13.2 其余项）。
4. **契约用例扩展**：载荷 64 KB 上限、超时/`E_TIMEOUT`、调用级取消、未知字段容错、未知事件忽略计数、版本兼容/`E_VERSION`、`events.resync` 补拉、`task.list` 分页 `nextCursor`、settings、`engine.warning` 尚未覆盖。
5. **真实引擎事件差异**：当前用例按 MOCK 的脚本化事件顺序（connecting → downloading → paused → downloading → completed）编写；真实引擎可能多发/少发事件（如 `queue.stats`、更细的进度 upsert），接入时需把用例改为顺序容忍或补充变体。
6. **真机/模拟器接入**：真机通过端口转发/局域网访问夹具需走真机通道审批；本次未开真机、未做端口转发。
7. **大文件夹具**：合成内容已支持 1 GiB+ 流式请求（`size` 上限 8 GiB，内存恒定），但 1 GB 全量下载/断点长跑尚未在本增量实测（只在 100 KB / 64 KiB 样本上验证 Range 与续传语义）。

## 6. 排除项与边界（可复核）

- 本次**未**修改 `internal/`、`cmd/`、`desktop/`、`android-shell/`、`harmony/`、`mobile/contracts/engine-api.schema.json` 等引擎/端/契约真源文件；`git status --short -- mobile/tools/fixture-server mobile/tools/contract-runner mobile/contracts/cases mobile/docs/p1/w08-increment1.md` 仅显示本增量的新增目录/文件。
- 本次**未**执行 Android/Go 构建、**未**启动真机通道、**未**调用真实引擎；判据全部来自 Node v24.22.2 本地运行与 `mobile/tools/contract-check.mjs` / `codegen --check` 回归。
- `--adapter mock` 是内存桩：`state` 转换由定时器脚本驱动，`task.add` 只解析 URL 的 `size` 查询参数，不访问 fixture URL；MOCK 通过不等于真实引擎行为通过。
- `contract-runner` 的未知事件类型按 schema 枚举判失败（与契约 §10.3 运行时"忽略并计数"口径的差异已在 README 标注，留待接入真实引擎时补开关/用例）。
- 禁用词自检：对本次新增的 10 个源码/用例/README 文件与本文件执行 `Select-String` 搜索指定禁用词，命中 0 条（搜索范围：上述新增文件；维度：字面量）。
