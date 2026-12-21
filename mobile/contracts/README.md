# XDownload 手机端契约 v1（2026-12-20 语义冻结）

> 状态：**v1 冻结（2026-12-20，W-05 语义冻结；后续兼容变更按 §10.2 保持 `v=1`，破坏性变更需评审）**
> 日期：2026-12-20（P0 初稿 2026-12-19）
> 基线：`docs/XDownload手机端完全重构开发与设计方案.md` v1.1（§4.4 事件模型、§5 契约）、`docs/手机端重构方案评审意见-20261219.md` §2 第 6 条、`docs/手机端重构-里程碑与P0执行计划.md` W-05、`mobile/docs/p0/p0-report.md` §3、`docs/手机端重构-P0裁定记录-20261220.md`。
> 冻结决定记录：`mobile/docs/p1/contract-v1-freeze.md`。
> 范围：仅定义跨边界契约（schema、错误码、样例、校验脚本与规则）；不含引擎、Kotlin/ArkTS/Go 实现代码。

---

## 1. 文件与单一真源

| 文件 | 职责 |
|---|---|
| `engine-api.schema.json` | **契约单一真源**：JSON Schema 2020-12，定义请求/响应/事件信封、P1 最小方法集、领域模型（TaskSummary / QueueStats / Settings）、事件载荷、错误码枚举与单位约束 |
| `errors.json` | **错误码真源**：每码默认 `retryable` 与四语言词条 key（`err.<CODE>`）；文案由后续词条表 `locales/{zh-CN,zh-TW,en,ko}.json` 提供 |
| `examples/` | 契约样例夹具：合法样例与 `invalid-*` 非法样例（校验器要求非法样例必须被拒） |
| `CHANGELOG.md` | 契约版本变更记录与未定项 |
| `../tools/contract-check.mjs` | 零依赖校验脚本（Node.js 内置模块），校验 schema 自洽、错误码引用一致、样例通过/被拒 |

**变更流程**（P1 起执行）：
1. 修改 `engine-api.schema.json`（及 `errors.json`，如涉及错误码）；
2. 运行生成器 `node mobile/tools/codegen/generate.mjs` 重生成 Kotlin / ArkTS 类型与校验器（当前覆盖 Kotlin/ArkTS；Go 与 P4 扩展随 P1/P4 补齐）；
3. 生成物与 schema、用例表同提交；
4. CI 执行 `codegen --check`：重生成结果与仓库内生成物存在差异即退出非 0（陈旧即红）；
5. CI 同时执行 `node mobile/tools/contract-check.mjs`、错误码四语言键集合检查、schema 兼容性检查（见 §11）。

**生成规则约定**（生成器已落地，当前覆盖 Kotlin/ArkTS）：
- 生成物目录：`mobile/contracts/generated/{kotlin,arkts}/`（Go 目录预留），另含 `GENERATED.md`；文件头带契约版本与源文件哈希，仅由生成器写入；
- 生成器只读取 `contracts/engine-api.schema.json` 与 `contracts/errors.json`，禁止读取手写补充类型；
- 生成器与 `--check` 模式同源：`--check` 在内存中重生成后逐字节比对，差异清单打印到 stderr 并退出非 0；
- 生成物与示例用例不得手改；mock/桩类型的形状必须由同一 schema 生成，避免手工 mock 与真实门面漂移。

---

## 2. 目录约定

```text
mobile/
├─ contracts/
│  ├─ engine-api.schema.json     # 单一真源
│  ├─ errors.json                # 错误码真源
│  ├─ README.md                  # 本文件
│  ├─ CHANGELOG.md
│  └─ examples/                  # 合法样例 + invalid-* 非法样例
├─ tools/
│  ├─ contract-check.mjs         # 零依赖校验（当前）
│  └─ codegen/                   # generate.mjs、--check 与 lib/ 生成模型
└─ docs/
   └─ p0/contract-v1.md          # P0 报告引用（后续补）
```

---

## 3. 通用约定

### 3.1 字段命名与编码
- 全部字段名 **camelCase**（对象键、事件 data、错误对象均同）；枚举值小写（`downloading`、`rename`）；错误码与告警码为大写下划线（`E_STATE`、`W_...`）。
- 全部 JSON 为 UTF-8；数值字段为 JSON 整数，不使用字符串承载数字。
- **大整数上界（冻结）**：所有 JSON 整数必须落在 JSON 安全整数范围 `0..9007199254740991`（`2^53-1`）；schema 中 `ByteCount` / `BytesPerSec` 及 `rev` / `seq` / 计数 / 修订号字段已写 `maximum: 9007199254740991`。Kotlin 侧以 `Long` 承载但只在安全范围内保证无损；ArkTS 侧 `number` 仅在安全范围内精确。超过 `2^53-1` 的数值不得以 JSON number 输出，须新增可选字符串字段承载（沿用 §10.2 兼容变更）。客户端解析时对越界整数判 `E_BAD_RESPONSE`/按未知值保守处理并计数。
- 不出现业务文案：引擎只返回枚举、码与诊断 `detail`；界面文案由客户端词条表按 key 映射。

### 3.2 单位（写死，不随字段变化）
| 语义 | 字段形态 | 单位 | 说明 |
|---|---|---|---|
| 字节数 | `totalBytes` / `completedBytes` / `sessionDown` / `sessionUp` | 字节（bytes，整数） | 二进制计量值，不带 KB/MB 后缀；`sessionDown`/`sessionUp` 为自本次引擎会话启动（`sessionSeq` 对应会话起点）以来累计下载/上传字节数，是累计量而非速率 |
| 速率 | `speedBps` / `upBps` / `globalLimitBps` | 字节/秒（bytes/second，整数） | `globalLimitBps=0` 表示不限速 |
| 时长 | `etaSec` | 秒（整数），`null` 表示不可估算 | P4 的 `elapsedSec` 同口径 |
| 时间戳 | `ts` / `createdAt` / `startedAt` / `completedAt` | **Unix epoch 秒（UTC 整数）** | 选择 epoch 秒而非 RFC 3339 字符串，与主方案附录 A 样例一致；**毫秒时间戳不合法** |

时间戳在 schema 中由 `$defs.EpochSec` 约束为 `0..4102444800`（2100-01-01T00:00:00Z）；毫秒值（约 1.7e12）落在上界之外，会被校验器直接拦截（见 `examples/invalid-ms-timestamp.event.json`）。若后续需要亚秒精度，新增加字段（如 `tsMs`）并走版本规则，**既有字段的单位与含义保持不变**。

### 3.3 可空与可选（缺席 vs null，冻结）
- **required + nullable**（如 `TaskSummary.totalBytes`、`etaSec`、`error`、`startedAt`、`completedAt`）：字段必须出现，未知或不适用时取 `null`；禁止用缺省、0、-1 或空串代替 `null`；字段缺席即为非法消息。
- **optional**（如请求里的 `options`、`cursor`、`id`、`timeoutMs`、响应里的 `nextCursor`、`QueueStats.sessionDown/sessionUp`）：允许省略；**缺席表示采用该字段的默认语义**（见各字段 description）。
- **显式 `null`** 仅在该字段 schema 允许 `null` 时合法（`type` 含 `null` 或 `anyOf` 含 `null`），表示未知/不适用；schema 不允许 `null` 的 optional 字段出现 `null` 属于非法消息。
- **Kotlin 侧 P1 解析层规则（冻结）**：解析 JSON 时必须先判断字段是否存在（如 `JSONObject.has(name)` / 生成的 presence 标记）——字段出现且值为 `null` 才表示 `null`；字段缺席按字段默认语义处理（缺席不得折叠成 `null` 再与显式 `null` 混用；对 optional 非空字段缺席即未提供，对 optional 可空字段缺席按该字段 description，默认等价于 `null`，除非 description 另有所指）。`required + nullable` 字段缺席按非法消息处理。
- 请求/响应中的未知字段由解析方忽略（见 §10.3）。

### 3.4 列表与分页（冻结）
- `task.list` 使用 `cursor` + `limit`（缺省 50，上限 200）；游标为不透明字符串，格式由引擎定义。
- `TaskListResult.nextCursor` **仅当还有下一页时出现**；末页省略该字段，禁止以 `null` 表示末页（schema 类型为 `string`，`minLength: 1`，不在 `required` 中）。客户端仅当字段存在时把其值作为下一次请求的 `cursor`。
- 响应序列化后超过 64 KB 时，调用方须调小 `limit` 或收窄过滤条件；引擎对超限响应返回 `E_PAYLOAD_TOO_LARGE`（见 §8.1）。

---

## 4. 信封

请求、响应、事件三类信封均带契约版本 `v`，当前 `v=1`。

```json
// 请求
{ "v": 1, "id": "req-0001", "method": "task.add", "params": { }, "timeoutMs": 5000 }

// 成功响应
{ "v": 1, "ok": true, "result": { } }

// 失败响应
{ "v": 1, "ok": false, "error": { "code": "E_STORAGE_PERMISSION", "retryable": false, "detail": "target-ref permission revoked" } }

// 事件
{ "v": 1, "seq": 1042, "ts": 1766112345, "type": "task.upsert",
  "coalesced": false, "data": { "task": { }, "changed": ["state", "completedBytes"] } }
```

- **请求**：`v`、`method`、`params` 必填；`params` 恒为对象（无参数方法传 `{}`）；`id` 可选，为调用方生成的请求关联标识（P4 `engine.cancel {requestId}` 以该 `id` 关联）；`timeoutMs` 可选，缺省 5000，上限 30000。
- **响应**：`ok=true` 时必带 `result`（对象）且不带 `error`；`ok=false` 时必带 `error` 且不带 `result`。
- **事件**：`v`、`seq`、`ts`、`type`、`data` 必填；`coalesced` 可选（缺省 `false`），由背压合并产生的事件置 `true`（见 §7.3）。

### 4.1 开放对象与按 method / type 分派（冻结）
- `Request.params`、`Response.result`、`Event.data` 都是**开放对象**（`type: object`，不封闭、不加 `additionalProperties: false`）；**P1 不引入 sealed 判别联合**，schema 以 `allOf` + `if/then` 表达 `method -> params` 与 `type -> data` 的绑定（`$defs.methods` / `$defs.eventData` 为映射真源）。
- **请求解析**：发送方按 `method` 取 `$defs.methods[method].params` 对应的生成模型序列化 `params`；引擎按同一绑定校验，不合法返回 `E_INVALID`。
- **响应解析**：成功响应的 `result` 按**发起调用时已知的 method** 取 `$defs.methods[method].result` 生成模型解析（响应信封不含 `method`；桥接层按同步返回或挂起请求关联调用与响应）。`ok=false` 固定按 `$defs.Error` 解析；响应总是先校验信封（`v`/`ok`/`result`/`error`）。
- **事件解析**：客户端先校验事件信封，再按 `data.type` 的值（即信封 `type`）查 `$defs.eventData[type]` 取生成模型解析 `data`；`type` 不在枚举内的事件忽略并计数（§10.3）。
- **生成物对应**：Kotlin 生成模型按 `$defs` 拆分文件（`XdConstants.kt` 含 `XdMethods`/`XdEvents` 常量；`XdAliases.kt`/`XdEnums.kt`/`XdModels.kt`）；ArkTS 生成 `XdConstants.ets`（`XD_METHODS`/`XD_EVENT_TYPES`）、`XdEnums.ets`、`XdModels.ets`、`XdGuards.ets`。`Request.params`/`Response.result`/`Event.data` 在生成类型中是开放对象类型（Kotlin `Map<String, Any?>` / ArkTS `Record<string, unknown>`），由解析层按上列规则分派到具体模型。
- **未知字段**：开放对象内出现未知字段时解析方忽略并可保留（§10.3），不得因未知字段判消息非法。

---

## 5. 错误对象与错误码

错误对象固定为 `{ code, retryable, detail? }`：
- `code`：取值见 `errors.json`（18 码），客户端**只按 `code` 做分支与提示**；
- `retryable`：该实例是否可重试；缺省取 `errors.json` 中该码的 `retryable` 默认值；
- `detail`：仅进日志的诊断细节（非本地化文案，不直接显示给用户）。

最小契约错误码（`errors.json` 为准，共 18 码）：

| code | 默认 retryable | 备注 |
|---|---|---|
| `E_STATE` | false | 状态不允许当前操作 |
| `E_NOT_FOUND` | false | 任务或设置项不存在 |
| `E_INVALID` | false | 参数不合法 |
| `E_STORAGE_PERMISSION` | false | 目录授权失效或被撤销 |
| `E_STORAGE_CAPABILITY` | false | 目标不支持所需能力（如随机写） |
| `E_STORAGE_COMMIT` | true | BT 多文件目录提交失败（部分文件未公开，`work/` 保留），重试提交、不重下（P4 提交路径，错误码已在 v1 冻结并入） |
| `E_STORAGE_EXPORT` | true | 导出到用户目录失败，保留源文件并提示重试/换目标（P4 导出路径，错误码已在 v1 冻结并入） |
| `E_DISK_FULL` | false | 空间不足 |
| `E_NETWORK` | true | 网络错误 |
| `E_LIMIT` | false | 并发/速度等受限 |
| `E_CANCELLED` | false | 用户取消或调用被取消（幂等） |
| `E_UNSUPPORTED` | false | 当前平台关闭的能力 |
| `E_CONFLICT` | true | 版本冲突（如 settings rev 过期），重拉后重试 |
| `E_INTERNAL` | true | 内部错误 |
| `E_PAYLOAD_TOO_LARGE` | false | 载荷超过 64 KB 上限（调用方缺陷，记日志） |
| `E_BAD_RESPONSE` | false | 响应解析失败，触发一次 resync，连续 3 次失败进入 `degraded`（已在 v1 冻结并入） |
| `E_TIMEOUT` | true | 调用超时 |
| `E_VERSION` | false | 契约/客户端版本不兼容（能力协商失败） |

- 四语言 key：`err.<CODE>`，语言集合为 `zh-CN`、`zh-TW`、`en`、`ko`；词条文案由后续词条表提供，本目录只登记 key。
- 未知错误码：客户端回落到 `E_INTERNAL` 文案并计数。
- 主方案 §5.4 的 18 码已全部并入 v1（P1 冻结时补入 `E_STORAGE_COMMIT`、`E_STORAGE_EXPORT`、`E_BAD_RESPONSE`）；错误码并入属兼容变更（保持 `v=1`），但对应的 P4 提交/导出方法与路径仍留 P4（§6.4）。

---

## 6. 最小方法集（P1 必须跑通）

| 方法 | 参数（要点） | 返回（要点） |
|---|---|---|
| `engine.start` | `{dataDir?, workDir?, logLevel?, flags?}` | `{state:"running"}`，幂等 |
| `engine.info` | `{}` | `{version, abi, caps[], sessionSeq, contractVersion?, minClientVersion?}` |
| `engine.stop` | `{flush?}`（缺省 true） | `{state:"stopped"}`，幂等 |
| `task.add` | `{urls:[{url, kind?}], options?}` | `{tasks:[{id, state, name?}]}` |
| `task.list` | `{filter?, sort?, cursor?, limit?}` | `{items:[TaskSummary], total, rev, nextCursor?}`（`nextCursor` 仅还有下一页时出现） |
| `task.get` | `{id, include?}`（`include` 可空/可省略，数组元素为 P4 详情扩展位） | P1 仅返回 `TaskSummary` 核心字段 |
| `task.action` | `{ids[], action:"pause"|"resume"|"remove", deleteFiles?}` | `{results:[{id, ok, error?}]}` |
| `settings.get` | `{group?}` | `{rev, values}` |
| `settings.patch` | `{rev, patch}`（rev 过期返回 `E_CONFLICT`） | `{rev, values}` |
| `queue.stats` | `{}` | `QueueStats` |
| `events.resync` | `{sinceSeq?, cursor?}` | `{sessionSeq, seq, tasks[], stats, settingsRev, reset}`（`tasks` 始终为基线时刻全量任务快照） |

### 6.1 TaskSummary（核心字段，必填，可空见 schema）
`id` / `rev` / `kind` / `state` / `name` / `totalBytes` / `completedBytes` / `speedBps` / `etaSec` / `connections` / `targetRef` / `relPath` / `error` / `createdAt` / `startedAt` / `completedAt`。
- `kind`：`http|ftp|hls|bt|magnet`（P1 仅打通 http，其余为预留枚举）；
- `state`：`waiting|connecting|downloading|paused|verifying|completed|failed`；
- `rev`：任务可见字段修订号，**从 1 起（最小值 1，新任务初始为 1）**，任一字段变化即 +1；schema `TaskSummary.rev.minimum = 1`；
- `error`：`state="failed"` 时为错误对象，其余为 `null`。

### 6.2 QueueStats
`{active, waiting, paused, speedBps}` 必填；`sessionDown` / `sessionUp` 为**自本次引擎会话启动（`sessionSeq` 对应会话起点）以来累计下载/上传字节数，单位 bytes（`ByteCount`），是累计量而非速率**，在 `queue.stats` 方法响应中必须返回、在 `queue.stats` 事件中可省略；`upBps`（bytes/second）仅在 `queue.stats` 事件可选返回。`active/waiting/paused` 为任务计数。`sessionDown`/`sessionUp` 在新会话（引擎重启、`sessionSeq` 递增）时从 0 重新累计。

### 6.3 Settings 最小键集
| 键 | 类型 | 约束 | 说明 |
|---|---|---|---|
| `defaultTargetRef` | string | 非空 | 默认保存位置（宿主存储目标引用，如 `mediastore:downloads`） |
| `defaultRelDir` | string | 可空串 | 默认保存位置内的相对目录；空串表示 targetRef 根 |
| `conflict` | enum | `ask|overwrite|rename|skip` | 同名策略（`ask` 询问、`overwrite` 覆盖、`rename` 重命名、`skip` 跳过） |
| `maxConcurrent` | integer | 1..16 | 同时下载任务数 |
| `connectionsPerTask` | integer | 1..64 | 单任务连接数 |
| `globalLimitBps` | integer | ≥0 | 全局限速（bytes/second）；0 表示不限速 |

`settings.get` 返回 `{rev, values}`；`settings.patch` 携带当前 `rev` 与局部 `patch`（至少一个键），版本冲突返回 `E_CONFLICT`，成功则 `rev` 递增并广播 `settings.changed`。

### 6.4 P4 扩展方法（标注：P4 扩展）

以下方法/能力统一标注为 **P4 扩展**，不在 P1 最小契约集内，schema 中暂未列入 `methods` 映射。**P1 冻结已并入的错误码**：`E_STORAGE_COMMIT`、`E_STORAGE_EXPORT`、`E_BAD_RESPONSE` 已在 `ErrorCode` 枚举与 `errors.json` 中，相关方法/路径本身仍留 P4：

- **P4 扩展**：`task.update`、`task.selectFiles`、`task.reorder`、`task.action` 的 `retry` 动作；
- **P4 扩展**：`task.get` 的 `include` 详情字段（`files` / `peers` / `connections` / `segments` / `trackers`）及 `TaskDetail` 全量模型；
- **P4 扩展**：`engine.cancel {requestId}`（调用级取消）、`diag.info`、`events.subscribe`（P1 事件订阅走 C ABI `xd_subscribe` / `xd_unsubscribe`，不占 JSON 方法）；
- **P4 扩展**：宿主存储 fd 回调 `open_write` / `close_file` / `delete_entry` / `resolve_secret` 与目录提交 `commit_dir`（属 `xd_host_ops` ABI，不是 JSON 方法）；
- **P4 扩展**：代理、校验、HLS、BT 代理等设置项，以及连接详情、分片热力、peers、trackers 数据。

> 契约与能力位从 P0 起预留枚举/字段位，避免二次改 schema；P4 扩展方法加入时按 §10.2 兼容规则保持 `v=1`（仅追加）。

---

## 7. 事件模型

| 事件 | data 载荷 | 触发/频率 |
|---|---|---|
| `engine.state` | `{state:"starting"|"running"|"degraded"|"stopping"|"stopped"}` | 状态变化时 |
| `queue.stats` | `QueueStats` | 活动时 1 Hz |
| `task.upsert` | `{task:TaskSummary, changed:[TaskField...]}` | 状态变化即时；进度 1 Hz |
| `task.removed` | `{id}` | 任务移除时 |
| `task.notify` | `{id, kind:"completed"|"failed"|"attention", code?}` | 变化时（宿主据此发通知，不驱动 UI 状态） |
| `settings.changed` | `{rev, changed:[SettingKey...]}` | 设置变化时 |
| `engine.warning` | `{code, detail?}`（code 形如 `W_<UPPER_SNAKE>`） | 告警变化时（初始集合见未定项） |

### 7.1 `seq`、`sessionSeq` 与补拉
- `seq`：**会话内全局单调递增**，从 1 开始，事件按 `seq` 严格 +1 连续编号；
- `sessionSeq`：引擎每次重启进入新会话则 +1；`engine.info` 与 `events.resync` 返回当前值；
- 宿主发现 `seq` 断档或重连后，以 `events.resync {sinceSeq}` 补拉：返回 `{sessionSeq, seq, tasks, stats, settingsRev, reset}`；
- **`sinceSeq` 语义（冻结）**：`sinceSeq` 是客户端已连续应用的最后事件 `seq`（会话内）。省略或 `null` 等同于请求全量快照并返回 `reset=true`；`sinceSeq` 早于事件保留窗口起点，或大于当前会话最新 `seq`（客户端状态超前）时返回 `reset=true`。事件日志至少保留最近 1000 条或 5 分钟（以先到者为准）。
- **会话变化判定（冻结）**：请求不携带客户端本地 `sessionSeq`，引擎只按 `sinceSeq` 与自身日志窗口计算 `reset`；响应返回当前 `sessionSeq`，**客户端必须将其与本地保存值比对，不一致时自行清空本地任务/设置状态并整表重建（即使 `reset=false`）**。
- **快照内容（冻结）**：`tasks` 始终为该基线时刻的全量任务集合（不是增量事件列表），`stats` 为队列统计，`settingsRev` 为设置修订号；`seq` 为快照基线序号——序号不大于 `seq` 的事件已被快照覆盖，客户端只处理大于 `seq` 的事件（`reset=true` 与 `false` 同口径）。`reset=false` 表示本地状态连续，可按 `id` + `rev` 将全量快照归并到本地；`reset=true` 表示须先清空本地任务表再按 `tasks` 重建。`events.resync.cursor` 为 P1 保留字段（省略或 `null`，P1 引擎一次性返回快照，不分页）。

### 7.2 `rev` 与 `changed`
- 任务：`rev` 从 1 起，**该任务在 TaskSummary 中任一字段变化即 +1**；`task.upsert.data.changed` 列出相对上一次该任务快照发生变化的字段名（取值为 `TaskSummary` 字段名集合，非空、去重）；
- 设置：`settings.rev` 初始 0，每次成功的 `settings.patch` 令其 +1；`settings.changed.data.changed` 列出变化的设置键名（非空、去重）；
- 列表：`task.list.rev` 为会话内全局任务集合修订号（从 0 起），任一任务加入、移除或字段变化即递增，用于判断列表快照新旧（与单任务 `TaskSummary.rev` 独立）；
- 客户端按 `task.id` + `rev` 归并，旧 `rev` 事件丢弃；状态类事件（`task.upsert`/`task.removed`/`engine.state`/`task.notify`/`settings.changed`）保证送达，进度类事件（`task.upsert` 的进度字段、`queue.stats`）允许合并。

### 7.3 背压与合并
- 状态变化立即发；进度/速度按 1 Hz 汇总；
- 宿主侧可合批：UI 不可见时降频或暂停投递，仅保留状态变化；
- 事件队列超过上限（默认 256 条）时，丢弃可合并的进度类事件并在合并事件上置 `coalesced=true`；状态类事件不得丢弃；必要时客户端调用 `events.resync`；
- `task.notify` 只用于宿主发通知，不作为 UI 状态来源。

---

## 8. 载荷上限、超时与取消

### 8.1 载荷上限 64 KB
- `xd_call` 请求与响应 JSON 均 ≤ **64 KB**；
- 超过上限：引擎返回 `E_PAYLOAD_TOO_LARGE`；宿主桥接层在发送前做同样校验（双保险）；
- 超过 64 KB 的数据一律改为分页（`cursor` + `limit`，缺省 50）或事件推送；不得以「先序列化再看大小」的方式赌下限；
- `task.get` 的 P4 详情（files/peers/connections/segments/trackers）与日志等大载荷走分页或事件。

### 8.2 超时
- 请求可带 `timeoutMs`，缺省 5000 ms，上限 30000 ms；
- 超时返回 `E_TIMEOUT`（`retryable=true`）；
- 长操作（BT 元数据、校验、导入导出等）一律异步化：调用立即返回任务 id，进度走事件，结果通过事件或查询获取；
- 超时后引擎侧已开始的操作，仍可凭任务 id 查询状态或用 `task.action` 取消/暂停。

### 8.3 取消
- 任务级取消：`task.action {action:"remove"}`（可带 `deleteFiles`）或 `pause` 生效；
- 调用级取消：P4 扩展 `engine.cancel {requestId}` 关联请求信封的 `id`，取消排队/进行中的调用并返回 `E_CANCELLED`（幂等）；v1 最小契约集未启用该 JSON 方法；
- `E_CANCELLED` 为静默结果，客户端不弹错误提示。

---

## 9. AIDL 1 MB 限制与 JSON 序列化成本

- Binder 单事务上限约 **1 MB**；AIDL 同步调用只传小信封，目标 ≤ **64 KB**；
- 列表/详情/日志等大载荷必须分页或事件推送；`>64 KB` 在宿主桥接层即拦下并转分页/报错；
- **fd 只在 `:engine` 进程内使用**，不经 AIDL 传给 UI 进程；解析在 `:engine` 进程完成；
- AIDL 层不做业务解析，只转发信封；回调使用 `oneway`；
- JSON 序列化放在引擎侧**单线程批量/节流**（进度 1 Hz），避免每个 tick 全量序列化；
- `:engine` 进程与 UI 进程各自持有契约生成的类型；桥接层只做信封透传与大小校验。

---

## 10. 版本字段与兼容策略

### 10.1 `v` 与 `xd_abi_version` 的关系
- `v`：**JSON 契约版本**（请求/响应/事件信封字段），当前 `1`；只增；
- `xd_abi_version`：**C ABI 版本**（`uint32_t xd_abi_version(void)`，当前 `1`），约束结构体布局与导出函数签名；
- 二者独立演进：JSON 字段追加保持 `v=1`；C ABI 结构体/函数签名破坏性变更递增 `xd_abi_version`；两者都变更时同时递增；
- `engine.info` 返回 `abi`（即 `xd_abi_version`）、`contractVersion`（即 `v`）与 `minClientVersion`（最低可协作客户端契约版本），用于能力协商；
- 旧客户端低于 `minClientVersion` 时，引擎返回 `E_VERSION`，客户端按词条表提示升级。

### 10.2 前后兼容规则
**保持 `v=1`（兼容变更，允许）**：
- 响应/事件/模型追加可选字段或新字段；
- 追加新方法、新事件类型、新错误码、新告警码；
- 放宽校验上限（如扩大 limit 上限）；
- 追加可选参数（旧端省略时按缺省语义处理）。

**递增 `v`（破坏性变更，需评审）**：
- 删除字段、修改字段类型、修改字段单位或语义（例如把时间戳由秒改为毫秒）；
- 收窄枚举、收窄可空性、把可选字段改为必填；
- 修改信封结构或响应 `ok` 语义、删除方法或事件。

### 10.3 运行时容错
- 未知字段：解析方忽略，并可原样保留以便透传；
- 未知事件类型：忽略并计数；
- 未知错误码：回落 `E_INTERNAL` 文案；
- 未知枚举值：按该字段的保守语义处理（如未知 `state` 按 `failed`/`degraded` 保守展示），并计数上报；
- JSON 解析失败：记诊断日志并触发一次 `events.resync`；连续 3 次失败进入 `degraded` 状态（错误码 `E_BAD_RESPONSE` 已在 v1 冻结并入）；
- schema 默认不封闭对象（未设 `additionalProperties:false`），以支持字段追加；运行时未知字段处理按上款执行；
- `params` / `result` / `data` 为开放对象，解析时按 §4.1 分派到对应 method/type 生成模型，再做字段校验；信封字段（`v`/`ok`/`seq`/`ts`/`type` 等）先行校验。

---

## 11. 校验与 CI 规则

### 11.1 本地校验
```bash
# 在 XDownload 仓库根执行
node mobile/tools/contract-check.mjs
```
- 退出码 `0`：全部通过；退出码 `1`：存在失败项（逐条打印 `FAIL ...`）；
- 校验内容：schema 2020-12 元信息、`$ref` 可解析、`v` 常量、`EpochSec` 单位上界、`TaskSummary.rev` 最小值 1、JSON 安全整数上界（2^53-1）、`nextCursor` 可选且非 null、`sessionDown/sessionUp` 字节语义、信封开放对象与按 method/type 分派、错误码枚举与 `errors.json` 一致、错误码四语言 key、TaskSummary/Settings 字段完整性、方法与事件枚举和 if/then 绑定一致、样例合法/非法预期（`invalid-*` 前缀必须被拒）；
- 当前样例：6 个合法 + 3 个非法（缺 `v` 的请求、毫秒时间戳事件、`TaskSummary.rev=0` 事件）；当前 39 项检查（`CONTRACT-CHECK PASS checks=39 examples=9 files (6 valid, 3 invalid expected)`）。

### 11.2 CI 规则（`--check` 系列）
| 检查 | 规则 | 阶段 |
|---|---|---|
| schema 合法性 | `contract-check.mjs` 退出 0；schema 可被 2020-12 校验器加载 | 当前可用 |
| 样例校验 | 合法样例通过、`invalid-*` 被拒 | 当前可用 |
| 错误码键集合 | schema `ErrorCode` 枚举 = `errors.json` codes = 四语言词条表 `err.<CODE>` 键集合 | 当前（前两项）；词条表随 P1 词条实现接入 |
| 生成物陈旧检查 | `codegen --check`：重生成物与已提交生成物逐字节比对，差异即退出非 0 | 当前可用（Kotlin/ArkTS） |
| 兼容性检查 | 旧 schema → 新 schema：字段删除、类型变更、单位/语义变化、枚举收窄即红；仅兼容变更放行 | 待 P1 实现 |
| 载荷上限 | 样例与契约用例请求/响应 ≤ 64 KB | 待 P1 fixture/runner 接入 |

### 11.3 生成器使用（codegen，当前覆盖 Kotlin/ArkTS）

生成器：`mobile/tools/codegen/generate.mjs`（零依赖，Node.js 内置模块；`lib/` 下为契约模型与 Kotlin/ArkTS/Markdown 发射器）。输入为 `engine-api.schema.json` + `errors.json`，输出共 9 个文件：`generated/kotlin/` 的 `XdConstants.kt`、`XdAliases.kt`、`XdEnums.kt`、`XdModels.kt`；`generated/arkts/` 的 `XdConstants.ets`、`XdEnums.ets`、`XdModels.ets`、`XdGuards.ets`；以及 `generated/GENERATED.md`（P1 冻结决定拆分为小文件，原单文件 `XdContract.kt` / `XdContract.ets` 已移除）。

```bash
# 在 XDownload 仓库根执行
node mobile/tools/codegen/generate.mjs                       # 重生成
node mobile/tools/codegen/generate.mjs --check               # 与已提交生成物逐字节比较
node mobile/tools/codegen/generate.mjs --check --out <dir>   # 对指定输出目录自测
```

- 写入模式：生成 9 个文件（Kotlin 4 + ArkTS 4 + `GENERATED.md`），清理输出目录中的陈旧生成物与空目录；默认输出 `mobile/contracts/generated`。
- 检查模式：在内存中重生成并逐字节比较；陈旧/缺失/多余文件打印相对路径，退出码 1；一致退出码 0。
- CI 用法：合并前执行 `node mobile/tools/codegen/generate.mjs --check`，schema/errors 改动后未重生成即红。
- 生成范围：schema `$defs` 中的枚举、数据模型、类型别名、方法 params/result 模型与事件 data 模型；Kotlin 为 plain data class/enum/typealias（不依赖序列化库，同一 package 内 4 文件按用途拆分），ArkTS 为 interface/type/enum + 运行期类型守卫（4 文件拆分，`XdGuards.ets` 从 `XdEnums.ets`/`XdModels.ets` 导入）。生成物不含实时时间，同一输入逐字节可复现。
- 拆分决定（P1 冻结）：为提高单文件可读性与 IDE 可用性，生成物由单文件改为按用途拆分的小文件；`--check` 仍逐字节比对，旧单文件会被写入模式清理。
- P4 扩展：新增方法/事件/错误码/模型时先在 schema 的 `$defs`（及 `methods`/`eventData`）登记，再重生成；P4 新内联对象或枚举需在 `mobile/tools/codegen/lib/model.mjs` 的 `INLINE_TYPE_NAMES` 登记生成名。

---

## 12. 冻结结论与遗留项（2026-12-20）

已在 P1 冻结拍板（逐条理由与落点见 `mobile/docs/p1/contract-v1-freeze.md`）：
1. `QueueStats.sessionDown` / `sessionUp`：自本次引擎会话启动累计的字节数（`ByteCount`，非速率）；`queue.stats` 方法响应必返、事件可省略。
2. `task.list.rev`：会话内全局任务集合修订号（从 0 起），与单任务 `TaskSummary.rev` 独立。
3. `TaskListResult.nextCursor`：仅当还有下一页时出现（optional 字符串，禁止 null）；`events.resync` 的 `sinceSeq`/`reset`/`seq`/`sessionSeq` 语义见 §7.1。
4. `TaskSummary.rev`：最小值 1（schema 已同步）。
5. 信封开放对象 `Request.params`/`Response.result`/`Event.data` 与按 method/type 分派规则：见 §4.1，P1 不引入 sealed 判别联合。
6. 缺席 vs `null`：见 §3.3（Kotlin 解析层区分 presence）。
7. 大整数上界：JSON 安全整数 `≤ 2^53-1`（见 §3.1）。
8. 生成物拆分：Kotlin/ArkTS 由单文件拆为按用途小文件（4+4），`--check` 逐字节校验。
9. P4 错误码并入：`E_STORAGE_COMMIT`、`E_STORAGE_EXPORT`、`E_BAD_RESPONSE` 已并入 `ErrorCode` 与 `errors.json`（共 18 码）；对应方法/路径仍留 P4。

仍留给 P4 / 后续：
1. `engine.warning` 的初始告警码集合（当前仅约束 `^W_[A-Z][A-Z0-9_]*$` 形态）。
2. `Settings` 各键默认值与上下限（`maxConcurrent` 上限 16、`connectionsPerTask` 上限 64 等）按移动端实测定稿。
3. `engine.cancel` / `requestId` 调用级取消、`events.subscribe` 的确切形态（P4 扩展）。
4. `task.get` 的 P4 详情字段模型（`TaskDetail`、files/peers/connections/segments/trackers）与 `task.selectFiles`/`task.reorder`、`task.update`、`retry` 动作。
5. Go 生成物目录与 Go 代码生成（P1 当前仅 Kotlin/ArkTS；Go 目录预留）。
6. 四语言词条 `err.<CODE>` 的具体文案（随词条表定稿，本目录只锁定 key）。
7. `TaskSummary.name` 在引擎尚未解析出文件名时的占位规则（当前要求非空字符串）。
8. 契约版本与 `xd_abi_version` 的对应表（当前 v1 ↔ ABI 1）及 `minClientVersion` 取值策略。
9. `events.resync.cursor` 快照分页协议（P1 恒为一次性全量快照，字段保留）。

---

## 13. 与主方案 §5.3 的差异记录
- 请求信封新增可选 `id`、`timeoutMs`（对应 §4.4 调用关联与超时语义）；
- 事件信封新增可选 `coalesced`（对应 §4.4 背压合并标记）；
- `task.list` 响应新增可选 `nextCursor`（仅还有下一页时出现）；
- `settings` 最小键集具体化（`defaultTargetRef` / `defaultRelDir` / `conflict` / `maxConcurrent` / `connectionsPerTask` / `globalLimitBps`）；
- `engine.warning.code` 采用 `W_` 前缀形态约束；
- 错误码表已与主方案 §5.4 对齐为 18 码（P1 冻结时补入 `E_STORAGE_COMMIT` / `E_STORAGE_EXPORT` / `E_BAD_RESPONSE`）；
- `events.resync` 响应在 §5.3 基础上明确 `sessionSeq`/`reset`/全量 `tasks`/基线 `seq` 语义；
- `TaskSummary.rev` 最小值统一为 1（schema/README/生成物/校验器同步）。

---

## 14. 宿主回调 ABI（`xd_host_ops`，W-07 第一增量；仅说明，schema 语义保持原样）

> 本节为 W-07 第一增量追加的实现说明；`engine-api.schema.json` / `errors.json` / 生成物与校验器零改动，JSON 契约仍为 `v=1`，`xd_abi_version()` 仍为 `1`（仅追加导出函数 `xd_set_host_ops` 与结构体 `xd_host_ops`，既有签名不变）。

- **注册方式**：`xd_create(config_json)` 保持原签名；新增 `int32_t xd_set_host_ops(xd_handle h, const xd_host_ops* ops)`（0=成功，-1=未知/已销毁句柄或分配失败；`ops==NULL` 清除）。结构体内容由库复制，调用方可在返回后释放自己的 struct；`userdata` 须存活到 `xd_destroy(h)` 返回。
- **结构体字段**（对齐主方案 §5.2；本增量不含 `commit_dir`）：`userdata`、`open_write`、`close_file`、`delete_entry`、`resolve_secret`（详见 `cmd/xdengine/xd_engine.h`）。
- **线程约定**：回调可能在不同引擎线程并发调用（`task.add`、`task.remove`、完成后发布 worker）；宿主实现须线程安全，且不得在回调内同步回调同一句柄的 `xd_call`/`xd_set_host_ops`/`xd_destroy`。`xd_destroy` 会先 abort 仍未提交的宿主条目并等待在途回调结束后才返回。
- **fd 所有权**：`open_write` 成功返回的 fd 归引擎所有（宿主须 detach/dup）；引擎用 `os.NewFile(uintptr(fd), rel_path)` 包装并在调用 `close_file` 前关闭。`close_file` 的 `fd` 仅作标识，宿主不得再读写/关闭它。`commit=1` 时 `final_size` 为写入 fd 的字节数；`commit=0` 时为暂存部分大小。
- **密钥解析**：`resolve_secret(ref, key, out_value, out_len)` 的 `key` 约定：`headers`（值为 JSON 对象字符串 `{"Header":"value",...}`，对应 `task.add.options.headersRef`）与 `proxy`（值为 `http/https/socks5/socks5h` 代理 URL，对应 `proxyRef`）。返回码：0 成功、1 未找到（`E_NOT_FOUND`）、2 权限不足（`E_STORAGE_PERMISSION`）、3 缓冲区不足（`E_LIMIT`）、其它非零（`E_INTERNAL`）。引擎输出缓冲区 8192 字节。
- **存储语义（最小 HTTP 单文件）**：`task.add.options.targetRef` 非空且非 `"private"` 时走 `open_write`；未注册 host ops 时对应入口仍返回 `E_UNSUPPORTED`。引擎在私有暂存目录下载，完成后把成品写入宿主 fd 并调用 `close_file(commit=1, final_size)`；失败或移除时 `close_file(commit=0, final_size)`。`task.action remove` 且 `deleteFiles=true` 且已注册 host ops 时调用 `delete_entry(targetRef, relPath)`（私有目标同样走该回调）；未注册 host ops 时保持既有 `E_UNSUPPORTED`。
- **能力位**：注册 host ops 后 `engine.info.caps` 追加 `storage:host`；未注册时 caps 与 W-06 一致。
- **未定/后续**：`commit_dir`（BT 多文件原子提交）留待下一增量；Android JNI / Harmony NAPI 的 `xd_host_ops` 映射由 W-09/W-10 后续实现；详见 `mobile/docs/p1/w07-increment1.md`。
