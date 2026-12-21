# XDownload Mobile Contracts · CHANGELOG

## v1（语义冻结）— 2026-12-20

**状态**：v1 冻结（W-05 契约语义冻结；决定记录见 `mobile/docs/p1/contract-v1-freeze.md`）

### 冻结变更（相对 v1 draft，保持 `v=1`）
- `TaskSummary.rev`：schema `minimum` 由 0 统一为 1（与 README/生成物/校验器一致），新增 `maximum: 9007199254740991`。
- `TaskListResult.nextCursor`：optional 字符串 `minLength: 1`，仅当还有下一页时出现；末页省略，禁止 `null`（schema 类型不再含 `null`）。
- `QueueStats.sessionDown` / `sessionUp`：写明为“自本次引擎会话启动以来累计字节数（bytes，累计量非速率）”；`queue.stats` 方法响应必返、事件可省略。
- 信封开放对象 `Request.params` / `Response.result` / `Event.data`：写明按 `method` / 调用上下文 / `type` 绑定到 `$defs.methods[method].params|result`、`$defs.eventData[type]` 生成模型；P1 不引入 sealed 判别联合；README §4.1 写明客户端分派解析流程。
- 可选字段缺席 vs `null`：schema 顶层描述与 README §3.3 写明规则（缺席按字段默认语义；显式 `null` 仅在允许时合法；Kotlin P1 解析层按字段 presence 区分）。
- 大整数上界：所有 JSON 整数约束为 `0..9007199254740991`（`2^53-1`）；`ByteCount`/`BytesPerSec`/`rev`/`seq`/计数/修订号补 `maximum`；README §3.1 写明。
- `events.resync`：写明 `sinceSeq` 语义（省略/null=全量快照且 `reset=true`；早于保留窗口或大于最新 seq 亦 `reset=true`；`sessionSeq` 变化由客户端比对）；`tasks` 始终为全量快照；`seq` 为快照基线（≤seq 的事件已被覆盖）；`reset=false` 时按 `id`+`rev` 归并；`cursor` 为 P1 保留字段。
- `TaskListResult.rev` / `task.list.rev`：注明会话内全局任务集合修订号（从 0 起），与单任务 `rev` 独立。
- 错误码并入：`E_STORAGE_COMMIT`（retryable=true）、`E_STORAGE_EXPORT`（retryable=true）、`E_BAD_RESPONSE`（retryable=false）纳入 `ErrorCode` 枚举与 `errors.json`，错误码共 18 个；对应方法/提交导出路径仍属 P4。
- 生成物拆分：Kotlin 由 `XdContract.kt` 拆为 `XdConstants.kt` / `XdAliases.kt` / `XdEnums.kt` / `XdModels.kt`；ArkTS 由 `XdContract.ets` 拆为 `XdConstants.ets` / `XdEnums.ets` / `XdModels.ets` / `XdGuards.ets`；生成器与 `GENERATED.md` 同步更新，`--check` 逐字节校验（共 9 个文件）。
- 校验脚本：`contract-check.mjs` 同步 18 错误码期望并新增 rev 下界、JSON 安全整数、`nextCursor`、`sessionDown/sessionUp`、信封开放对象检查；共 39 项检查；新增非法样例 `invalid-task-rev-zero.event.json`。

## v1 draft — 2026-12-19

**状态**：v1 draft（P0 起步，P1 冻结前可修订）

### 范围
- `engine-api.schema.json`（JSON Schema 2020-12）：请求/响应/事件信封；P1 最小方法集 11 个（`engine.start`、`engine.info`、`engine.stop`、`task.add`、`task.list`、`task.get`、`task.action`、`settings.get`、`settings.patch`、`queue.stats`、`events.resync`）；模型 `TaskSummary` / `QueueStats` / `SettingsValues` / `SettingsPatch`；最小事件集 7 个（`engine.state`、`queue.stats`、`task.upsert`、`task.removed`、`task.notify`、`settings.changed`、`engine.warning`）；错误对象 `{code, retryable, detail?}`。
- `errors.json`：15 个最小契约错误码（§5.4 十二码 + `E_PAYLOAD_TOO_LARGE`、`E_TIMEOUT`、`E_VERSION`），每码默认 `retryable` 与四语言 key（`zh-CN` / `zh-TW` / `en` / `ko`）。
- `examples/`：6 个合法样例（`task.add` 请求/成功响应、`task.upsert` 事件、错误响应、`settings.patch` 请求、`events.resync` 请求）+ 2 个非法样例（缺 `v` 请求、毫秒时间戳事件）。
- `../tools/contract-check.mjs`：Node.js 零依赖校验脚本（schema 自洽、错误码一致、样例合法/非法预期）。
- `../tools/codegen/`：零依赖 Node 生成器（Kotlin/ArkTS 类型 + `--check` + `GENERATED.md`），输出 `generated/kotlin/XdContract.kt`、`generated/arkts/XdContract.ets`；`--check` 对陈旧/缺失/多余文件退出非 0。
- `README.md`：单一真源与生成物/CI 规则、64 KB 载荷上限、超时/取消语义、`seq`/`sinceSeq`/背压合并、AIDL 1 MB 与 JSON 序列化成本、版本与兼容策略、`v`/`xd_abi_version` 关系、最小方法集与 P4 扩展清单、epoch 秒口径、camelCase 约定。

### 约定摘要
- 字段 camelCase；字节为整数 bytes；速率为整数 bytes/second；时长为秒；时间戳为 Unix epoch 秒（UTC 整数，上限 4102444800），毫秒值不合法。
- `seq` 会话内从 1 单调递增；`sessionSeq` 引擎会话重启递增；`sinceSeq` 早于保留窗口或会话变更时 `resync.reset=true`。
- `task.rev` 从 1 起，字段变化即 +1；`task.upsert.changed` 为变化字段名数组；`settings.rev` 初始 0，成功 patch 后 +1。
- 契约版本 `v` 只增；兼容变更保持 `v=1`；`xd_abi_version` 独立演进。

### 未定项
v1 draft 的未定项已在 2026-12-20 冻结中逐项拍板；剩余 P4/后续事项见 `README.md` §12 与 `mobile/docs/p1/contract-v1-freeze.md`。
