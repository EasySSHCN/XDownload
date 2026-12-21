# XDownload 手机端契约 v1 语义冻结记录（W-05，2026-12-20）

- 范围：`XDownload/mobile/contracts/`、`XDownload/mobile/tools/contract-check.mjs`、`XDownload/mobile/tools/codegen/`（生成器与重生成物）。
- 输入依据：`mobile/contracts/README.md`、`engine-api.schema.json`、`errors.json`、`CHANGELOG.md`、`docs/手机端重构-P0裁定记录-20261220.md`、`mobile/docs/p0/p0-report.md` §3（W-05 未定项）、`docs/XDownload手机端完全重构开发与设计方案.md` §4.4/§5。
- 结论：v1 语义冻结，契约版本保持 `v=1`；P1 不引入 sealed 判别联合；生成物拆分为小文件；P4 三个错误码已在冻结前并入枚举。

## 1. 冻结决定（逐条）

### D-01 `TaskSummary.rev` 下界统一为 1
- **结论**：`TaskSummary.rev` 最小值统一为 1（新任务初始为 1，任一可见字段变化 +1），schema `minimum` 由 0 改为 1，并补 `maximum: 9007199254740991`。
- **理由**：README §6.1/§7.2 与 P0 报告均已描述“从 1 起”，仅 schema 为 0；冻结前消除文档与 schema 冲突，避免客户端把 rev=0 当作合法初值。
- **落点**：`mobile/contracts/engine-api.schema.json:150-155`（TaskSummary.rev）；`mobile/contracts/README.md` §6.1（TaskSummary 条目）、§7.2；`mobile/tools/contract-check.mjs:404-409`（rev minimum 检查）；非法样例 `mobile/contracts/examples/invalid-task-rev-zero.event.json`（rejected: `$.data.task.rev: 0 < minimum 1`）；生成物 `generated/kotlin/XdModels.kt`、`generated/arkts/XdGuards.ets` 已重生成。

### D-02 `TaskListResult.nextCursor` 可选性
- **结论**：`nextCursor` 仅当还有下一页时出现；末页省略该字段，禁止以 `null` 表示末页。schema 类型为 `string`、`minLength: 1`、不在 `required` 中。
- **理由**：把“字段缺席”与“游标值”分开，客户端只需判断 presence；避免 `string|null` 双态导致末页语义歧义。
- **落点**：`mobile/contracts/engine-api.schema.json:381-385`（nextCursor）；`:353-360`（TaskListParams.cursor 说明省略/null=第一页）；`mobile/contracts/README.md` §3.4、§6 方法表；`mobile/tools/contract-check.mjs:417-424`（nextCursor 可选且仅 string 检查）。
- **备注**：`Response.result` 为开放对象，信封层不含 method，故 `nextCursor=null` 的非法性由 `TaskListResult` 生成模型在客户端/契约测试侧校验（schema 已定类型），信封级样例文件不作为非法样例用例。

### D-03 `events.resync` 的 `sinceSeq` 语义
- **结论**：
  1. `sinceSeq` = 客户端已连续应用的最后事件 `seq`（会话内）；省略或 `null` 等同于请求全量快照并返回 `reset=true`。
  2. `sinceSeq` 早于事件保留窗口起点，或大于当前会话最新 `seq`（客户端状态超前）时返回 `reset=true`。
  3. 响应 `sessionSeq` 为当前引擎会话号；请求不携带本地 `sessionSeq`，引擎侧不代判会话变化，**客户端必须把响应 `sessionSeq` 与本地保存值比对，不一致时自行清空本地状态重建（即使 `reset=false`）**。
  4. `tasks` 始终为该基线时刻的全量任务集合（不是增量事件列表）；`seq` 为快照基线——序号不大于 `seq` 的事件已被快照覆盖，客户端只处理大于 `seq` 的事件（`reset=true/false` 同口径）。
  5. `reset=false`：本地状态连续，可按 `id` + `rev` 将全量快照归并到本地；`reset=true`：先清空本地任务表再按 `tasks` 重建。
  6. `events.resync.cursor` 为 P1 保留字段（省略或 `null`，P1 一次性返回快照，不分页）。
- **理由**：原 README 写“会话已变时返回 reset=true”，但请求无会话号，引擎侧不可实现；改为引擎按窗口/超前判定 + 客户端比对 `sessionSeq`，并明确 `tasks` 全量与 `seq` 基线，避免差量/全量歧义。
- **落点**：`mobile/contracts/engine-api.schema.json:483-496`（EventsResyncParams.sinceSeq/cursor）、`:498-520`（EventsResyncResult.seq/reset/sessionSeq）；`mobile/contracts/README.md` §7.1（`seq`/`sessionSeq`/补拉）、§3.4。

### D-04 `QueueStats.sessionDown` / `sessionUp` 语义与单位
- **结论**：`sessionDown`/`sessionUp` 为**自本次引擎会话启动（`sessionSeq` 对应会话起点）以来累计下载/上传字节数**，单位 bytes（`ByteCount`），是累计量而非速率；新会话（引擎重启、`sessionSeq` 递增）从 0 重新累计。`queue.stats` 方法响应必须返回二者；`queue.stats` 事件中可省略；`upBps` 仅为事件可选（bytes/second）。
- **理由**：与主方案 §5.3 `queue.stats` 返回 `{..., sessionDown, sessionUp}`、事件仅 `{..., upBps?}` 对齐；命名带 Session 前缀但无 Bps 后缀，按字节累计量冻结，消除“会话速率”歧义。
- **落点**：`mobile/contracts/engine-api.schema.json:203-226`（QueueStats description 与 sessionDown/sessionUp/upBps）；`mobile/contracts/README.md` §3.2 单位表、§6.2 QueueStats；`mobile/tools/contract-check.mjs:426-433`（ByteCount 引用与“字节/非速率”描述检查）。

### D-05 信封开放对象与按 method/type 分派
- **结论**：`Request.params`、`Response.result`、`Event.data` 均为开放对象（`type: object`，不封闭）；P1 不引入 sealed 判别联合。schema 以 `allOf` + `if/then` 表达 `method -> params` 与 `type -> data` 绑定，`$defs.methods` / `$defs.eventData` 为映射真源。
  - 请求：发送方按 `method` 取 `$defs.methods[method].params` 对应生成模型序列化；引擎按同一绑定校验，不合法返回 `E_INVALID`。
  - 响应：成功响应按**发起调用时已知的 method** 取 `$defs.methods[method].result` 生成模型解析（响应信封不含 method，由同步返回或桥接层挂起请求关联）；`ok=false` 固定按 `Error` 解析。
  - 事件：先校验信封，再按 `type` 查 `$defs.eventData[type]` 取生成模型解析 `data`；未知 `type` 忽略并计数。
  - 生成类型中三者为开放对象类型（Kotlin `Map<String, Any?>`，ArkTS `Record<string, unknown>`），由解析层分派。
- **理由**：信封保持最小且可扩展（追加方法/事件无需改信封结构）；sealed 联合在 Kotlin/ArkTS 双端引入额外包装与版本耦合，P1 用映射表 + presence 分派成本更低。
- **落点**：`mobile/contracts/engine-api.schema.json:689-706`（Request.params）、`:765-787`（Response.result）、`:789-812`（Event.data）；`mobile/contracts/README.md` §4.1；`mobile/tools/contract-check.mjs:434-442`（开放对象与无 oneOf 检查）；生成物 `generated/kotlin/XdConstants.kt`（XdMethods/XdEvents）、`generated/arkts/XdConstants.ets`（XD_METHODS/XD_EVENT_TYPES）、`generated/arkts/XdGuards.ets`（守卫）。

### D-06 可选字段缺席 vs `null`
- **结论**：
  - `required + nullable`：字段必须出现，未知/不适用取 `null`；缺席即非法。
  - `optional`：缺席 = 采用该字段默认语义（见 description）；显式 `null` 仅在该字段 schema 允许 `null` 时合法（`type` 含 `null` 或 `anyOf` 含 `null`），表示未知/不适用；schema 不允许 `null` 的 optional 字段出现 `null` 即非法。
  - **Kotlin P1 解析层**：先判断字段是否存在（`JSONObject.has` / presence 标记）——字段出现且值为 `null` 才表示 `null`；字段缺席按字段默认语义处理，不把缺席折叠成 `null` 混用；`required + nullable` 缺席按非法消息处理。
- **理由**：JSON 序列化/反序列化默认常把缺席映射为 null，导致“未提供（取默认）”与“明确为空（未知/不适用）”混淆（如 `nextCursor`、`sinceSeq`、`include`）；冻结 presence 规则供 P1 解析层实现。
- **落点**：`mobile/contracts/engine-api.schema.json:5`（顶层 description）；`mobile/contracts/README.md` §3.3（缺席 vs null）；生成物文件头约定注释（`generated/kotlin/*.kt`、`generated/arkts/*.ets`）。

### D-07 大整数上界（JSON 安全整数）
- **结论**：所有 JSON 整数必须落在 `0..9007199254740991`（`2^53-1`），schema 对 `ByteCount`、`BytesPerSec`、`rev`、`seq`、`sessionSeq`、任务计数、修订号、`sinceSeq`、`total`、`settingsRev` 等补 `maximum: 9007199254740991`。超过该上界的数值不得以 JSON number 输出，须新增可选字符串字段承载（兼容变更）；客户端对越界整数按解析异常保守处理并计数。Kotlin `Long`/ArkTS `number` 仅在安全范围内保证无损。
- **理由**：ArkTS/JS `number` 与跨端 JSON 数字在超过 `2^53-1` 后丢精度；下载字节数可能很大，冻结安全上界避免静默截断。
- **落点**：`mobile/contracts/engine-api.schema.json:22-32`（ByteCount/BytesPerSec）、`:150-155`（rev）、`:206-211`（计数）、`:371-379`（total/rev）、`:486-494`（sinceSeq）、`:500-515`（sessionSeq/seq/settingsRev）、`:551-553`（engine.info）；`mobile/contracts/README.md` §3.1；`mobile/tools/contract-check.mjs:410-415`（安全整数上界检查）。

### D-08 生成物拆分（单文件 → 小文件）
- **结论**：采用拆分方案。Kotlin 4 文件：`XdConstants.kt`、`XdAliases.kt`、`XdEnums.kt`、`XdModels.kt`；ArkTS 4 文件：`XdConstants.ets`、`XdEnums.ets`、`XdModels.ets`、`XdGuards.ets`；加 `GENERATED.md` 共 9 个生成物。原单文件 `XdContract.kt`（597 行）/ `XdContract.ets`（1709 行）由生成器写入模式清理。
- **理由**：原 ArkTS 单文件 1709 行、Kotlin 597 行，阅读/评审/IDE 导航成本高；按常量/别名/枚举/模型/守卫拆分后每个文件更小（ArkTS 守卫仍集中为 1250 行，枚举/模型各 < 320 行），`--check` 逐字节比对机制保持不变。
- **落点**：`mobile/tools/codegen/lib/emit-kotlin.mjs`（返回文件 Map）、`mobile/tools/codegen/lib/emit-arkts.mjs`（4 文件 + 跨文件 import）、`mobile/tools/codegen/generate.mjs:114-124`（合并多文件输出）、`mobile/tools/codegen/lib/emit-markdown.mjs`（按输出 Map 生成哈希表与说明）；`mobile/contracts/README.md` §11.3；`mobile/contracts/generated/`（9 文件）；`mobile/contracts/generated/GENERATED.md:17-35`。

### D-09 P4 扩展方法/错误码并入策略
- **结论**：P1 冻结前把主方案 §5.4 已有但未入 schema 的 `E_STORAGE_COMMIT`、`E_STORAGE_EXPORT`、`E_BAD_RESPONSE` 并入错误码枚举与 `errors.json`（共 18 码；默认 `retryable` 分别为 true / true / false）；P4 方法（`task.update`、`task.selectFiles`、`task.reorder`、`task.action.retry`、`engine.cancel`、`diag.info`、`events.subscribe` 等）与 `TaskDetail` 仍留 P4，`$defs.methods` 映射不扩充。
- **理由**：错误码是兼容追加项，提前并入可让 P1 解析层/词条表/生成枚举一次到位，避免 P4 再改生成物；方法涉及行为与详情模型，保持 P4 边界，不扩大 P1 最小契约集。
- **落点**：`mobile/contracts/engine-api.schema.json:35-56`（ErrorCode enum）；`mobile/contracts/errors.json:52-69` 与 `:142-150`（新增三码，四语言 key `err.<CODE>`）；`mobile/contracts/README.md` §5 错误表、§6.4；`mobile/tools/contract-check.mjs:70-89`（期望 18 码）、`:448`（18 码检查文字）；生成物 `generated/kotlin/XdEnums.kt`、`generated/arkts/XdEnums.ets`、`XdGuards.ets`。

### D-10 附带统一：`task.list.rev` 语义
- **结论**：`task.list.rev` 为会话内全局任务集合修订号（从 0 起），任一任务加入、移除或字段变化即递增；与单任务 `TaskSummary.rev`（从 1 起）独立。
- **理由**：P0 未定项之一；冻结为集合级修订号并写明起点/范围，列表快照新旧判断口径唯一。
- **落点**：`mobile/contracts/engine-api.schema.json:375-380`（TaskListResult.rev description）；`mobile/contracts/README.md` §7.2。

## 2. 留给 P4 / 后续的事项
1. P4 扩展方法：`task.update`、`task.selectFiles`、`task.reorder`、`task.action` 的 `retry` 动作、`engine.cancel {requestId}`、`diag.info`、`events.subscribe`（P1 事件订阅走 C ABI `xd_subscribe` / `xd_unsubscribe`）。
2. `task.get` 的 `include` 详情模型：`TaskDetail` 与 `files`/`peers`/`connections`/`segments`/`trackers` 字段模型。
3. P4 存储路径：宿主存储 fd 回调 `open_write`/`close_file`/`delete_entry`/`resolve_secret` 与目录提交 `commit_dir`（`xd_host_ops` ABI，不是 JSON 方法）；对应 `E_STORAGE_COMMIT`/`E_STORAGE_EXPORT` 的使用路径。
4. `engine.warning` 初始告警码集合（当前仅约束 `^W_[A-Z][A-Z0-9_]*$` 形态）。
5. `Settings` 各键默认值与上下限按移动端实测定稿（`maxConcurrent` 上限 16、`connectionsPerTask` 上限 64 等）。
6. Go 代码生成物目录与生成器（P1 覆盖 Kotlin/ArkTS；Go 目录预留）。
7. 四语言词条 `err.<CODE>` 的具体文案（本目录只锁定 key）。
8. `TaskSummary.name` 在引擎尚未解析出文件名时的占位规则（当前要求非空字符串）。
9. 契约版本与 `xd_abi_version` 对应表（当前 v1 ↔ ABI 1）及 `minClientVersion` 取值策略。
10. `events.resync.cursor` 快照分页协议（P1 恒一次性返回全量快照，字段保留）。
11. 兼容性检查工具（旧 schema → 新 schema）与 64 KB 载荷上限 fixture/runner 接入 CI（属 P1 工具项，不在本次契约冻结改动内）。

## 3. 校验命令与输出摘要（在 `XDownload` 仓库根执行）

```text
$ node mobile/tools/codegen/generate.mjs
WROTE GENERATED.md sha256=bd1111ae...
WROTE arkts/XdConstants.ets sha256=44744689...
WROTE arkts/XdEnums.ets sha256=a9550ff0...
WROTE arkts/XdGuards.ets sha256=18bad568...
WROTE arkts/XdModels.ets sha256=9f420e9f...
WROTE kotlin/XdAliases.kt sha256=c08e9979...
WROTE kotlin/XdConstants.kt sha256=e2e60df5...
WROTE kotlin/XdEnums.kt sha256=d60a6398...
WROTE kotlin/XdModels.kt sha256=bb1b7895...
REMOVED arkts/XdContract.ets
REMOVED kotlin/XdContract.kt
CODEGEN OK files=9 out=mobile/contracts/generated
exit 0

$ node mobile/tools/contract-check.mjs
...
PASS TaskSummary.rev minimum is 1 (frozen) — minimum=1
PASS JSON integers bounded to 2^53-1 (ByteCount/BytesPerSec) — ByteCount=9007199254740991 BytesPerSec=9007199254740991
PASS TaskListResult.nextCursor optional, string only, omitted on last page — "string"
PASS QueueStats.sessionDown/sessionUp are ByteCount bytes (not rate) — desc=本次引擎会话启动以来累计下载字节数（bytes，累计量非速率）；queue.stats 方法响应必须返回，事件中可省略。
PASS envelope open objects bound by method/type (no sealed union) — params/result/data are open objects
PASS schema ErrorCode enum matches expected 18 codes — {"missing":[],"extra":[]}
PASS example invalid-task-rev-zero.event.json rejected as expected — $.data.task.rev: 0 < minimum 1
...
CONTRACT-CHECK PASS checks=39 examples=9 files (6 valid, 3 invalid expected)
exit 0

$ node mobile/tools/codegen/generate.mjs --check
CODEGEN-CHECK PASS files=9 out=mobile/contracts/generated
exit 0
```

- 生成物哈希见 `mobile/contracts/generated/GENERATED.md`（源 schema/errors 哈希与 9 个生成物哈希）。
- 校验覆盖：39 项检查 + 6 合法样例 + 3 非法样例（缺 `v` 请求、毫秒时间戳事件、`TaskSummary.rev=0` 事件；非法样例均被拒）。

## 4. 本次修改文件
- `mobile/contracts/engine-api.schema.json`
- `mobile/contracts/errors.json`
- `mobile/contracts/README.md`
- `mobile/contracts/CHANGELOG.md`
- `mobile/contracts/examples/invalid-task-rev-zero.event.json`（新增）
- `mobile/tools/contract-check.mjs`
- `mobile/tools/codegen/generate.mjs`、`lib/emit-kotlin.mjs`、`lib/emit-arkts.mjs`、`lib/emit-markdown.mjs`
- `mobile/contracts/generated/`（重生成 9 文件；移除 `kotlin/XdContract.kt`、`arkts/XdContract.ets`）
- `mobile/docs/p1/contract-v1-freeze.md`（本文件）
- 未改引擎/端代码，未开真机。
