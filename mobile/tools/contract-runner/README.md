# contract-runner（W-08 第一增量）

XDownload 手机端契约用例执行器骨架：读用例表 → 通过适配器发请求/收事件 → 用 `mobile/contracts/engine-api.schema.json` 做 schema 校验（信封 + 方法结果 + 事件 data）→ 断言期望与事件 `seq` → 输出 JSON 结果与退出码。

- 零依赖（仅 Node.js 内置模块；Node v24.22.2 实测）。
- **v2 支持（W-13 schema v2 S4 增量）**：用例表 `"contractVersion": 2` 时 runner 构造 v2 CallEnvelope（`{v:2,id,method,params}`）并应配 `--schema mobile/contracts/v2/engine-api.v2.schema.json`；内置 MOCK 以 `version=2` 走 v2 模式（engine.info v2 caps / task.get TaskDetail+connectionList / task.update 三态 patch / task.selectFiles / task.reorder / settings.get·patch（globalLimitBps → effectiveLimitBps=min） / url.probe（E_PROBE_FAILED）/ E_CHECKSUM_MISMATCH）。v1 用例与 MOCK v1 行为零差异。
- 适配器：内置 MOCK（`mock-adapter.mjs`，内存桩）、`--adapter <cmd>` JSONL 子进程通路（`adapter-mock.mjs` 验证），以及真实 Go 桌面适配器 `cmd/xdengine-adapter`（P1 第二增量，自测脚本 `adapters/xdengine-adapter.selftest.mjs`；v2 信封经 `Engine.CallEnvelope` 通道，S4 起）。Android JNI 侧适配器留待后续增量。
- 契约真源：`mobile/contracts/engine-api.schema.json`（v1）；v2：`mobile/contracts/v2/engine-api.v2.schema.json`。用例表：`mobile/contracts/cases/p1-chain.cases.json`（MOCK）、`p1-chain-real.cases.json`（真实 Go adapter）、`mobile/contracts/cases/v2/w13-v2-{mock-chain,mock-negative,real-chain,real-negative}.cases.json`（v2，驱动 `mobile/tools/ci/w13-v2-regression.mjs`）。

## 快速开始

```powershell
# 在 XDownload 仓库根执行
# 1) 内置 MOCK 正向用例（exit 0）
node mobile/tools/contract-runner/runner.mjs --cases mobile/contracts/cases/p1-chain.cases.json --adapter mock

# 2) 用 --adapter <cmd> JSONL 通路（同样先接内置 mock 包装器验证通路；exit 0）
node mobile/tools/contract-runner/runner.mjs --cases mobile/contracts/cases/p1-chain.cases.json --adapter "node mobile/tools/contract-runner/adapter-mock.mjs"

# 3) 负例：临时 mutation 文件让 task.add 响应 v=2（非合规），期望 exit 1
node -e "require('fs').writeFileSync(process.argv[1], JSON.stringify({mutations:[{target:'response',method:'task.add',set:{v:2}}]}))" "$env:TEMP\xd-w08-mutate.json"
node mobile/tools/contract-runner/runner.mjs --cases mobile/contracts/cases/p1-chain.cases.json --adapter mock --mock-mutate "$env:TEMP\xd-w08-mutate.json"
Remove-Item "$env:TEMP\xd-w08-mutate.json"

# 4) 输出机器可读结果
node mobile/tools/contract-runner/runner.mjs --cases mobile/contracts/cases/p1-chain.cases.json --adapter mock --json-out .tmp-run/w08-result.json

# 5) 未知事件容忍开关自测（P2 扩展；4 项）
node mobile/tools/contract-runner/unknown-event.selftest.mjs
```

退出码：`0` 全部步骤通过且 schema/expect/seq 断言通过；`1` 用例失败（含 schema 校验失败、expect 失败、超时、`seq` 违例）；`2` 用法/配置错误（用例文件、schema、mutation 文件解析失败等）。

## 命令行参数

| 参数 | 默认 | 说明 |
|---|---|---|
| `--cases <path>` | `mobile/contracts/cases/p1-chain.cases.json` | 用例表路径（相对 runner 所在目录解析默认值；显式传参按当前目录解析） |
| `--adapter <value>` | `mock` | `mock` 用内置内存桩；其他值当作命令，经 stdin/stdout JSONL 协议交互 |
| `--fixture-url <url>` | 用例 `fixtureUrl` | 覆盖 `{fixtureUrl}` 占位符（MOCK 只解析其 `size` 查询参数，不发起 HTTP 请求） |
| `--var key=value` | — | 追加/覆盖占位符变量（可重复） |
| `--schema <path>` | `mobile/contracts/engine-api.schema.json` | 契约 schema 路径 |
| `--mock-mutate <path>` | — | 仅 `--adapter mock`：负例注入，文件形如 `{"mutations":[...]}` 或数组 |
| `--json-out <path>` | — | 写出完整机器可读结果（含 steps/calls/events/seq/validations/failures） |
| `--timeout-ms <n>` | `5000` | 单步默认超时（1..30000） |
| `--ignore-unknown-events` | 关 | 未知事件类型忽略并计数（契约 §10.3）；默认硬失败（`Event.type` 枚举校验） |
| `--verbose` | 关 | 逐步打印 schema 钩子校验结果 |

## 用例表格式（`p1-chain.cases.json`）

顶层字段：

| 字段 | 说明 |
|---|---|
| `name` / `description` / `contractVersion` | 用例标识与说明；`contractVersion` 当前 1 |
| `fixtureUrl` | 默认 `{fixtureUrl}` 值（可被 `--fixture-url`/`--var` 覆盖） |
| `seq` | `{first:1, monotonic:true, contiguous:true}`：事件 seq 断言策略 |
| `steps[]` | 有序步骤；`id` 唯一；`kind` 为 `call` 或 `expectEvent` |

`call` 步骤：

```json
{
  "id": "s02-add",
  "kind": "call",
  "method": "task.add",
  "params": { "urls": [{ "url": "{fixtureUrl}", "kind": "http" }] },
  "schema": {
    "request": "#/$defs/Request",
    "response": "#/$defs/Response",
    "result": "#/$defs/methods/task.add/result"
  },
  "expect": { "ok": true, "result.tasks[0].state": { "in": ["waiting", "connecting", "downloading"] } },
  "save": { "taskId": "result.tasks[0].id" }
}
```

- runner 构造 `{v:1, id:<step.id>, method, params}` 请求信封，按 `schema.request` 钩子校验（含 method→params 的 if/then 绑定）。
- `schema.response` 校验响应信封（ok/result/error 互斥）；`ok=true` 时再按 `schema.result` 钩子校验 result（默认 `#/$defs/methods/<method>/result`）。
- `ok=false` 且步骤未设 `"allowError": true` 时判失败。
- `expect`：点路径取值 + 比较；`save`：把响应里的点路径值存为变量供后续 `{var}` 使用。

`expectEvent` 步骤：

```json
{
  "id": "s09-upsert-completed",
  "kind": "expectEvent",
  "event": "task.upsert",
  "match": {
    "type": "task.upsert",
    "data.task.id": "{taskId}",
    "data.task.state": "completed",
    "data.changed": { "includes": "state" }
  },
  "schema": {
    "event": "#/$defs/Event",
    "data": "#/$defs/eventData/task.upsert"
  }
}
```

- 等待事件队列里首个 `type === event` 且 `match` 全部成立的事件（first-match；匹配项之前的缓冲事件被丢弃，匹配项被消费）。
- 匹配后按 `schema.event`、`schema.data` 钩子显式校验信封与 data（校验结果计入该步骤）。
- 支持 `save`（在事件信封上取点路径）。
- 事件到达（无论是否被某步骤消费）都会先做一遍到达校验（`Event` 信封 + `#/$defs/eventData/<type>` data）并参与 `seq` 断言；到达校验失败会作为背景错误让后续等待/最终结果失败。

`expect` / `match` 支持的值形态：

| 形态 | 语义 |
|---|---|
| 字面量（含 `null`、数组、对象） | 深比较相等 |
| `{ "eq": x }` | 深比较相等 |
| `{ "in": [x, y] }` | 实际值等于数组中的某一项 |
| `{ "includes": x }` | 实际值为数组且包含 x（深比较） |
| `{ "matches": "regex" }` | 实际值为字符串且匹配正则 |
| `{ "exists": true|false }` | 路径值存在/不存在（`undefined` 判定） |
| `{ "gte": n }` / `{ "lte": n }` | 实际值为数字且 ≥/≤ n |
| `{ "not": x }` | 实际值深比较不等于 x |

占位符：字符串中的 `{name}` 用变量替换；整串恰为 `{name}` 时保留变量原值类型。变量来源优先级：`--var` > `--fixture-url` > 用例 `vars`/`fixtureUrl` > 默认值。未解析的占位符会使该步失败（配置错误）。

## 事件 seq 断言

- 默认策略来自用例 `seq`：`first=1`（首个事件 seq 必须为 1）、`monotonic=true`（严格递增 `seq > lastSeq`）、`contiguous=true`（`seq === lastSeq + 1`，契约 §7.1 要求）。
- 任何违例都会记入结果 `seq.violations` 与 `failures[]`，最终退出码为 1（即使其它步骤全过）。
- 结果 JSON 的 `seq` 字段给出 `policy/values/firstOk/monotonic/contiguous/violations`。

## 适配器接口

### 进程内接口（内置 MOCK 实现）

```js
const adapter = {
  name: 'mock',
  onEvent(cb) {},              // 注册事件回调；cb(eventEnvelope)；返回取消函数（可选）
  async call(requestEnvelope) {}, // 返回 Response 信封；requestEnvelope 为契约 Request
  async close() {}             // 清理定时器/子进程（可选）
};
```

runner 通过 `adapter.onEvent` 收事件、`await adapter.call(request)` 调方法；MOCK 适配器的事件与响应均在内存中按用例脚本产生。

### `--adapter <cmd>` JSONL 子进程协议

runner 用 `spawn(cmd, { shell: true })` 启动子进程（stdin/stdout 管道；stderr 继承到当前终端）。每行一个 JSON：

| 方向 | 消息 |
|---|---|
| runner → adapter | `{"type":"call","callId":"<step.id>","request":{...Request 信封...}}` |
| adapter → runner | `{"type":"response","callId":"<step.id>","response":{...Response 信封...}}` |
| adapter → runner | `{"type":"event","event":{...Event 信封...}}`（可在响应前后任意时刻发送） |
| adapter → runner | `{"type":"error","callId":"<step.id>","message":"..."}`（可选，当前步骤失败） |
| runner → adapter | `{"type":"shutdown"}`，随后关闭；2 秒后仍未退出则 kill |

- 适配器必须在 stdout 只输出协议 JSON 行；诊断日志写 stderr。
- 响应按 `callId` 关联；未匹配的 response/error、非 JSON 行、未知消息类型记入 `adapter.adapterErrors()`，最终使 runner 失败（退出码 1）。
- 单步超时由 runner 控制（`--timeout-ms` / 步骤 `timeoutMs`）；超时后该步失败并停止后续步骤。
- 参考实现：`adapter-mock.mjs`（把内置 MOCK 包成子进程；验证通路用，不代表真实引擎）。

## 负例注入（`--mock-mutate`）

文件示例（临时文件，不进正式用例）：

```json
{
  "mutations": [
    { "target": "response", "method": "task.add", "set": { "v": 2 } },
    { "target": "event", "event": "task.upsert", "set": { "data.task.rev": 0 }, "delete": [] }
  ]
}
```

- `target`: `response`（按 `method` 匹配）或 `event`（按 `event` 匹配）。
- `set`: 点路径 → 值（可新建中间对象/数组）；`delete`: 点路径数组（删除属性/数组元素）。
- 仅 `--adapter mock` 可用；用于证明 schema/seq 校验失败路径返回非 0。正式用例文件不做改动。

## runner 的结果与校验口径

- 每次请求：请求信封（`Request`）+ 响应信封（`Response`）+ 成功响应的 result（对应 method 的 result 定义）各记一次校验。
- 每次事件：到达时校验 `Event` + `eventData.<type>`；被步骤消费时再按步骤 `schema` 钩子校验一遍并计入该步骤。
- 结果 JSON 顶层：`runner/case/adapter/schema/fixtureUrl/startedAt/finishedAt/durationMs/ok/exitCode/stepsTotal/stepsPassed/steps/calls/events/seq/validations/failures`。
- 校验器为 `schema-lite.mjs`（JSON Schema 子集，覆盖本契约用到的关键字），与 `mobile/tools/contract-check.mjs` 的校验语义对齐；校验钩子全部是 `engine-api.schema.json` 的 JSON Pointer，不硬编码模型字段。

## 已知限制与下一增量接入点

1. **真实引擎 adapter**：桌面 Go 侧 `cmd/xdengine-adapter` 已接入（`adapters/xdengine-adapter.selftest.mjs`，P1 第二增量）；Android JNI 侧适配器仍待接入（仪器化测试进程或宿主 harness 跑同一协议），接入后以 `--adapter "<cmd>"` 运行同一用例表并保留 JSON 结果。
2. **MOCK 是脚本化桩**：只实现 `engine.start`/`engine.stop`/`engine.info`/`task.add`/`task.action`（pause/resume/remove）；`state` 转换由定时器脚本驱动；不访问 fixture URL，只解析其 `size` 生成 `totalBytes`。MOCK 全绿只证明 runner + 校验链可跑，不代表真实引擎行为。
3. **用例表目前只有 mock 版本**：真实引擎的事件顺序/额外事件（`engine.state`、`queue.stats`、进度 upsert）可能不同；后续按实际桥接行为补充/参数化用例（如允许事件顺序变体和 `seq` 断档后的 `events.resync` 用例）。
4. **未知事件类型（W-08 P2 已补开关）**：默认仍按 schema `Event.type` 枚举硬校验、未知类型判失败（保持 P1 口径不放松）；加 `--ignore-unknown-events` 后，type 不在 `eventData` 的事件被忽略并计数（`result.unknownEvents={ignore,count,events:[{type,seq}]}`），其 `seq` 仍纳入连续性统计；不校验其 data（契约 §10.3）。自测：`node mobile/tools/contract-runner/unknown-event.selftest.mjs`（4 项，含 `XD_ADAPTER_INJECT_UNKNOWN=1` 注入未知事件的 adapter-mock 负例/正例）。
5. **未覆盖项**：载荷 64 KB 上限检查、超时/`E_TIMEOUT`/`E_CANCELLED` 用例、未知字段容错、版本兼容/`E_VERSION`、`events.resync` 补拉、`task.list` 分页 `nextCursor`、settings、`engine.warning`；HLS/redirect/stall/429 夹具已在 fixture-server 补齐（见其 README），BT/FTP/Content-Length 缺失/磁盘满仍待补；这些随 W-08 后续增量与 CI 集成补齐。
6. **未接 CI**：当前手工运行；下一增量把 `fixture-server` 自测、contract-runner 正向/负向用例、`contract-check.mjs`、`codegen --check` 串成流水线（见 `mobile/docs/p1/w08-increment1.md` 未完成项）。
7. **`expect` 不是完整 JSONPath**：支持点路径 + `[n]` 索引 + 上表操作符；复杂断言需在用例执行器扩展。
8. **事件匹配语义**：first-match 会丢弃匹配项之前的缓冲事件；若某步之后还要用这些被丢弃的事件，需要调整用例顺序或增加显式保留机制。
9. **子进程适配器**：`spawn(cmd, { shell: true })` 在 Windows 依赖 shell 解析；命令行含引号/空格时按 shell 语法转义。超时后迟到的响应会被忽略（`callId` 不再在 pending 中），不影响后续步骤但会留待进程关闭。
