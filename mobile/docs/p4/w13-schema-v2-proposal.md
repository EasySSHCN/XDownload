# W-13 schema v2 评审提案（BT/详情/限速/校验/探查）

> 日期：2026-12-20 ｜ 状态：**评审稿，仅文档；未改动 v1 schema、errors.json、generated/*、任何 Go/Android 代码或生成物，未构建、未开真机**。
> 依据：LEAD 2026-12-20 21:02 裁定 C 与 22:14 裁定 ①–⑤；缺口证据见 `w13-v1-gap-list.md`；v1 冻结语义见 `mobile/contracts/README.md` §10.2。
> 本提案评审通过前，v1 保持冻结：BT/magnet/FTP 继续 E_UNSUPPORTED，任务级限速、checksum 状态/专用码、详情字段、类型探查均不实现。
> LEAD 22:14 ⑤：Android 选项与 p4 cases 在 v1 内做（另一棒），不属本提案；本提案只定义契约 v2 与受影响面。

## 1. 提案概要

引入移动端引擎契约 **v2**（JSON 契约 `v=2`，独立 schema 文件 `engine-api.v2.schema.json`），一次性补齐设计 §5.3/§9/§19 已列而在 v1 缺席的能力：BT/magnet/FTP 任务面、`task.selectFiles`/`task.update`/`task.reorder`/`retry`、`task.get` 详情模型、任务级限速、校验状态与专用错误码、独立 URL 类型探查方法。v2 是**评审后的破坏性版本切点**（旧端对 v2 引擎的 `v=1` 请求按 fail-closed 返回 `E_VERSION`），不与 v1 并行维护混合语义。

## 2. 目标 / 非目标

**目标**：v2 客户端可完整实现 §19 的 BT、详情、校验、限速与新建页能力；v1 冻结文件与行为保持原样；版本/能力协商、旧数据、降级路径都有明确判据；生成器/校验器/FFI/Android 的受影响面一次列全。

**非目标**：不在 `task.add` 内做联网 Content-Type 探测（LEAD 22:14 ④）；不新增事件类型（详情按需拉取）；保持 C ABI 函数签名/结构体布局不变（BT 目录提交 `commit_dir` 若需 host ops 扩展另立 ABI 2 评审）；不含 BT 设置项（做种比值/上传限速/DHT，留待 LEAD 决策 Q6）；不含 `.torrent` 二进制直传（沿用调用方/旧壳按 info 字典算 btih 转 magnet，见 `XDownload/AGENTS.md` 构建链坑位 5）；本轮不实现桌面端回归。

## 3. 契约面变更（v2 草案）

### 3.1 方法（`$defs.methods` 与 Request.method 枚举）

| 方法 | 参数 | 结果 | 说明 |
|---|---|---|---|
| `task.add` | 既有 + `options.limitBps?`、`options.selectedFiles?: int[]`；`urls[].kind` 接受 `bt`/`magnet`/`ftp` | 既有 `TaskAddResult`（每项可加 `kind`） | bt/magnet 接受 `magnet:` URI；ftp 接受 `ftp://`/`ftps://`；`selectedFiles` 在元数据就绪后自动应用（等价于一次 selectFiles） |
| `task.selectFiles` | `{id: string, selected: int[]}`（`minItems:1`，`uniqueItems:true`，索引 0 起） | `{task: TaskSummary}` | 非 BT/magnet → `E_INVALID`；终态 → `E_STATE`；空集合 → `E_INVALID`；元数据未就绪时只落盘选择、就绪后应用；越界 → `E_INVALID`（语义对齐 `scheduler_bt_select.go:7-11,34`） |
| `task.update` | `{id, rev?: int, patch: TaskUpdatePatch}` | `{task: TaskSummary}` | 整包先校验后应用（all-or-nothing）；rev 不匹配 → `E_CONFLICT`；字段适用性见 §3.2 |
| `task.action` | action 枚举追加 `retry` | 既有 `TaskActionResult` | retry 仅对 `failed` 有效（其余 `E_STATE`）；保持 `pause/resume/remove` 既有语义 |
| `task.reorder` | `{id: string, toIndex: int}` | `{ok: boolean}` | 仅对 `waiting` 任务生效；越界/非 waiting → `E_INVALID`/`E_STATE` |
| `task.get` | 既有 `{id, include?}` | **`TaskDetail`**（TaskSummary 全字段 + 可选详情） | include 为空/省略时 result 与 v1 摘要字段完全一致（多出的均为可选字段已缺席）；未知选择器仍 `E_INVALID` |
| `url.probe` | `{url, headersRef?, proxyRef?}` | `ProbeResult` | 只读探查，不创建任务、不落盘、不返回密钥；总耗时受请求 `timeoutMs`（上限 5000ms）约束；重定向最多 5 跳并回报 `finalUrl` |

### 3.2 模型与字段（新增字段一律可选，缺席即默认语义）

| 模型/字段 | 类型 | 可选性·默认 | 语义与边界 |
|---|---|---|---|
| `TaskSummary.limitBps` | integer ≥0（BytesPerSec） | 可选；缺席=0 | 任务级下行限速（bytes/second）。0=仅受全局；>0 时实际 ≤ min(limitBps, globalLimitBps 若>0)。写入后即生效（运行中任务由调度器热更新） |
| `TaskSummary.checksum` | object（见下） | 可选；缺席=无期望校验 | 校验状态随任务摘要下发，供列表/详情/通知使用；`algo/expected` 来自 `TaskAddOptions.checksum` |
| `ChecksumStatus` | `{algo, expected, actual: string\|null, status: "pending"\|"verifying"\|"verified"\|"mismatch"\|"skipped"}` | `actual` 可空 | `pending`=未开始；`verifying`=正在算；`verified`=一致；`mismatch`=不一致（同时任务 `failed`、错误码 E_CHECKSUM_MISMATCH）；`skipped`=直播/无成品等不适用场景 |
| `TaskSummary.metadataState` | `"fetching"\|"ready"\|"failed"` | 可选；仅 bt/magnet 出现 | 元数据获取阶段；`failed` 时 error 给具体错误码；文件选择在此前只落盘不应用 |
| `TaskUpdatePatch` | `{limitBps?, connections?, checksum?, headersRef?, proxyRef?, sourceUrls?: string[], fileName?}` | 至少一键 | `limitBps`/`connections`：HTTP/HLS/FTP/BT/magnet 均支持、运行中生效；`checksum`：仅非终态任务可改（改后重新校验）；`sourceUrls/headersRef/proxyRef`：仅 http/hls/ftp（BT/magnet → `E_INVALID`），按调度器暂停-替换-重启语义生效；`fileName`：仅未写入字节前可改；`connections` 1..64 |
| `TaskDetail` | TaskSummary + `files?`、`peers?`、`connections?`、`segments?`、`trackers?`、`avgSpeedBps?`、`elapsedSec?`、`sourceUrls?`、`truncated?: string[]` | 各详情块仅在 include 请求时返回 | `truncated` 列出被截断的选择器名（详情数组上限：files 512、peers 200、connections 100、segments 512、trackers 100；单响应仍受 64 KB 上限，超限返回 `E_PAYLOAD_TOO_LARGE`） |
| `FileEntry` | `{index:int≥0, path:string, lengthBytes:ByteCount, completedBytes:ByteCount, selected:boolean}` | — | index 与 `bt.FileInfo.Index`/selectFiles 同一口径；`path` 为种子内相对路径（已清洗 `..`，不含宿主绝对路径） |
| `PeerEntry` | `{address:string, client?:string, downBps:BytesPerSec, upBps:BytesPerSec, progressPermille?:int 0..1000, flags?:string[]}` | 可选字段可缺席 | 地址脱敏按调用方权限；不含节点私有信息 |
| `ConnectionEntry` | `{id:string, url?:string, remote?:string, state:"connecting"\|"active"\|"idle"\|"error", downBps:BytesPerSec, upBps:BytesPerSec, source?:string}` | 可选字段可缺席 | HTTP/HLS 连接来自 `ConnHub`，BT 连接不入此表（走 peers） |
| `SegmentEntry` | `{index:int≥0, startByte:ByteCount, endByte:ByteCount, completedBytes:ByteCount, state:"pending"\|"active"\|"done"}` | — | 分片热力条数据；仅 HTTP/HLS；BT 返回缺席 |
| `TrackerEntry` | `{url:string, state:"idle"\|"working"\|"error"\|"disabled", peers?:int, seeds?:int, lastError?:string}` | 可选字段可缺席 | 仅 bt/magnet；`lastError` 为诊断文本（非本地化） |
| `ProbeResult` | `{kind:"http"\|"hls"\|"unknown", contentType:string\|null, statusCode:int\|null, finalUrl:string\|null, totalBytes:ByteCount\|null, fileNameHint:string\|null, probedAt:EpochSec}` | required+nullable 按 v1 规则 | kind 判定以 Content-Type（mpegurl 类）+响应体前若干字节 `#EXTM3U` 为准；HEAD 优先，必要少量 Range GET；无凭据回显 |

### 3.3 枚举

- `TaskKind`：保持 `http|ftp|hls|bt|magnet`（v1 已有，不增）；v2 只是全量启用。
- `TaskState`：保持 v1 集合；校验过程复用 `verifying`，校验失败仍终态 `failed`（以 `error.code` 区分）；不新增状态。
- `TaskField`：追加 `"limitBps"`、`"checksum"`、`"metadataState"`（`task.upsert.data.changed` 可能携带），并保持 v1 旧值不变。
- `TaskAction`：追加 `"retry"`。
- `TaskInclude`：保持 `files|peers|connections|segments|trackers`（不增，校验状态走 TaskSummary.checksum）。
- `SettingKey`：不增（BT 设置项 Q6 另议）；`SettingsValues/Patch` 不增。

### 3.4 事件

- 事件类型保持 v1 7 种，不新增；`task.upsert.data.changed` 可含新 TaskField（上列）；BT 元数据就绪/文件勾选变化经 `task.upsert`（changed 含 `metadataState`/`name` 等）体现，详情由客户端 `task.get(include)` 按需拉取（拉取有节流，不随 1 Hz 进度全量拉详情）。
- `task.notify.code` 可为新错误码 `E_CHECKSUM_MISMATCH`；`task.notify.kind` 不变。

### 3.5 错误码（`errors.json` 与 ErrorCode 枚举同步）

| 新码 | retryable | 语义 | 四语言 key |
|---|---|---|---|
| `E_CHECKSUM_MISMATCH` | false | 成品实算摘要与期望不符；`error.detail` 保留 `checksum mismatch (algo): expected X got Y` 兼容文本，机器字段读 `TaskSummary.checksum`（algo/expected/actual） | `err.E_CHECKSUM_MISMATCH`（zh-CN/zh-TW/en/ko） |
| 既有码新用途 | — | `E_STORAGE_COMMIT`（BT 目录提交失败，P4 起有生产点）、`E_STORAGE_EXPORT`（导出失败）；BT/元数据失败复用 `E_NETWORK`/`E_TIMEOUT`/`E_INVALID`/`E_STATE`；不新增 BT 专用码 | 已有 |

`errors.json.schemaVersion` 建议随契约升为 2（Q8）；18 个既有码与 key 不动。`Error` 结构不变。未知错误码客户端仍回落 `E_INTERNAL` 文案。

## 4. 版本与兼容策略

- **标识**：JSON 信封 `v=2`；`$id` 指向 `.../engine-api.v2.schema.json`；`engine.info` 返回 `contractVersion:2`、`minClientVersion:2`；`xd_abi_version` 保持 1（新增方法走既有 `xd_call` JSON 通道，无签名/结构体变更）。
- **协商**：客户端启动先调 `engine.info`（v=2），只有 `contractVersion==2` 且 `abi==1` 才启用 v2 方法；否则停用 v2 能力并提示升级（fail-closed）。功能是否可用再看 `caps`（追加 `bt`、`magnet`、`ftp`、`task.selectFiles`、`task.update`、`task.reorder`、`task.action:retry`、`task.get:detail`、`limit:task`、`url.probe`；开放字符串数组，无 schema 变更）。
- **请求版本校验**：v2 引擎收到 `v!=2` 直接回 `E_VERSION`（不派发方法）：请求 `v=1` 时错误信封回 `v=1`（旧客户端可解析并提示升级）；请求 `v>=3` 时回 `v=2`。v2 客户端遇 v1 引擎（信封 `v=1`/`contractVersion=1`）同样按 `E_VERSION` 处理。
- **v2 内兼容**：沿用 v1 §10.2/§10.3——v2 大版本内只追加可选字段/方法/错误码/事件类型；解析方**忽略未知字段**（非 fail-closed）、未知事件类型忽略并计数、未知错误码回落 `E_INTERNAL`、未知枚举保守处理。**fail-closed 仅限**：信封 `v` 不匹配、required 字段缺失/类型错误、非法枚举值、超安全整数/超 64 KB 载荷。

| 客户端 \ 引擎 | v1 引擎（ABI1） | v2 引擎（ABI1） |
|---|---|---|
| v1 客户端 | 正常（现状） | 任意请求 `E_VERSION`（信封 v=1），提示升级；v1 数据面不受影响 |
| v2 客户端 | `engine.info` 返回 v=1 → 停用 v2 能力并提示（`E_VERSION`） | 正常；按 caps 逐项启用 |

- **v1 冻结**：`engine-api.schema.json`、v1 `generated/*`、v1 错误码语义、v1 现有方法行为保持原样；v2 实现落在新 schema 文件与新生成物目录/版本头，旧文件归档只读。
- **旧数据（tasks.json）**：v2 新键（limitBps、checksum actual/status、metadataState）为增量内部键；v1 引擎读 v2 档时 Go JSON 忽略未知键不崩，但降级后 v2 语义（限速、校验状态、元数据进度）不保留——迁移/降级前须整备份，文档明示“降级丢 v2 语义、不丢任务记录”。v2 读 v1 档：缺键取默认（limitBps=0、checksum 仅 algo/expected、metadataState 按 kind 推断）。

## 5. 受影响面清单

| 面 | 文件/组件 | 影响 |
|---|---|---|
| Schema | 新增 `mobile/contracts/engine-api.v2.schema.json`（v1 文件保持原样归档） | 新方法/字段/枚举 §3；`$id`、`ContractVersion.const`、Request/Event method/type 绑定 |
| 错误码 | `mobile/contracts/errors.json`（schemaVersion 2）、四语言词条表 | 新增 E_CHECKSUM_MISMATCH 及 `err.*` 键 |
| 生成物 | `generated/{kotlin,arkts}` 9 文件 + `GENERATED.md`（v2 版本头/哈希）、Android 契约副本 `mobile/android/.../core/contract/` | TaskDetail/新模型、TaskField/TaskAction 枚举、TaskUpdatePatch、ProbeResult、E 码 |
| FFI/ABI | `internal/engineffi`（信封 v 常量、方法透传）、`cmd/xdengine`、`cmd/xdengine-adapter` | 无新导出函数；信封版本改为按契约版本，未知 v 返回 E_VERSION；ABI 维持 1 |
| Go facade/scheduler | `enginefacade/{facade,tasks,types,settings,events}.go`、`scheduler/{scheduler,scheduler_bt_select,scheduler_checksum,scheduler_edit}.go`、`persist` | v 校验/caps、BT/magnet/FTP 接线、selectFiles/update/reorder/retry、include 详情、per-task limiter（bytes/s 口径）、校验状态/错误码、metadataState |
| Android UI/数据 | `EngineJson`/`EngineClient`、`TaskDetailScreen`、`NewTaskSheet`/`NewTaskPolicy`、`TaskErrorText`、设置/任务仓库、单测 | 新模型解析与 presence、新建页 BT/磁力/FTP 与显式 kind=hls、详情页分片/连接/BT 文件勾选/校验状态、新错误码文案、任务级限速展示与修改 |
| 工具/用例 | `tools/contract-check.mjs`、`tools/codegen/{generate,lib/*}.mjs`、`tools/contract-runner/*`、`tools/fixture-server/*`、`contracts/cases/*` | 期望方法/字段/错误码清单增补；新增旧→新 schema 兼容检查（v1→v2 差异门禁）；BT/HLS/FTP 夹具与 v2 用例 |
| 文档/迁移 | `contracts/README.md`、`CHANGELOG.md`、`w13-*.md`、迁移文档（旧任务导出/导入格式） | 版本规则、v2 字段语义、降级语义、旧数据默认值表 |

## 6. 实施阶段与回归计划（每阶段评审点）

1. **S0 评审（本提案）**：LEAD 对 §8 Q1–Q9 表态 → 锁定 v2 范围与版本策略（G0）。
2. **S1 契约与工具**：落 v2 schema/errors、contract-check（v1 冻结对照 + 新码/四语言键/样例）、codegen（含 `--check`）与 v1→v2 兼容检查；产出变更对照表 → 评审：v1 文件零差异、`contract-check`/`codegen --check` 通过、兼容检查对删除/收窄/改语义报红（G1）。
3. **S2 Go 门面/调度**：先 `task.get` 详情 + checksum 状态/错误码 + 任务级限速（低风险），再 `task.update/selectFiles/reorder/retry`、BT/magnet/FTP、`url.probe`；每步附契约用例与 Go 单测 → 评审：Go 全包测试、契约 runner mock 通过、v1 行为回归（G2）。
4. **S3 FFI/适配器**：engineffi/`xdengine`/`xdengine-adapter` 版本校验与 caps；contract-runner 真实 adapter 跑 v2 cases + v1→v2 负例（E_VERSION）→ 评审：adapter 回归通过（G3）。
5. **S4 Android**：生成物同步、新建页/详情页/错误文案/限速交互 + 单测 → 评审：Android 单测与契约副本一致性（G4）。
6. **S5 回归与真机确认**：旧档/新档互读、降级丢语义记录、BT 目录提交/导出、HLS 无后缀走 `url.probe`；真机仅确认不做试错（另窗审批，收尾按项目规范）→ 评审：功能矩阵对应项勾选 + 未验项单列（G5）。
7. 全程门禁：`contract-check`、`codegen --check`、Go/Node 测试、契约用例 ≤64 KB、生成物与 Android 副本逐字节一致；文档与 CHANGELOG 随版本同步。

## 7. 风险与缓解

| 风险 | 缓解 |
|---|---|
| 旧客户端/旧引擎混跑导致误解析 | v 不匹配 fail-closed `E_VERSION`；`engine.info` 协商；caps 逐项启用；移动端引擎随包内置降低混跑面，桌面 adapter 走同一校验 |
| tasks.json 旧档/降级丢语义 | 增量键 + 缺键默认；降级文档明示仅丢 v2 语义；迁移/降级前整备份；v1/v2 互读夹具回归 |
| 版本漂移（schema/生成物/Android 副本） | 单一 schema 真源 + codegen `--check` + contract-check 哈希/版本头 + Android 副本同步门禁；v1 文件只读归档 |
| 限速语义与单位 | scheduler 现用 KB/s 整数（`scheduler.go:455-457`、`facade.go:339`）；v2 请求 bytes/s，实现须把限速器改为 bytes/s 或明确取整规则并在契约注明；明确 0/缺席/全局取小语义；BT 上下行是否同限由 Q3 定 |
| 校验语义 | 仅成品终态校验、直播走 `skipped`；`E_CHECKSUM_MISMATCH` retryable=false，重试由用户换源后重新触发；actual 仅在下发请求方可见、不进日志；保留 detail 文本兼容 |
| BT 复杂度/安全 | 元数据大小上限、bencode 严格解析；文件索引边界与空选择报错；种子内路径清洗（`..`/绝对路径/符号链接）并限制写入 targetRef 内；tracker URL 仅允许约定 scheme；`headersRef/proxyRef` 解析值不落盘/不回显；默认不上传做种策略待 Q6 |
| 详情载荷膨胀 | 各详情数组上限 + `truncated` 标记 + 64 KB 上限 `E_PAYLOAD_TOO_LARGE`；客户端节流拉取 |

## 8. 未决问题（需 LEAD 决策）

- **Q1 版本切点**：采用“v2 硬切 fail-closed”（本提案推荐），还是 v2 引擎同时服务 v1 子集（双栈）？若双栈，`minClientVersion` 与错误语义需重新定义。
- **Q2 校验**：状态字段位置（本提案放 `TaskSummary.checksum` 供列表/事件可见，详情复用）是否接受？新错误码名 `E_CHECKSUM_MISMATCH` 与 `retryable=false` 是否确认？`skipped` 的适用场景清单（HLS 直播、BT 多文件）。
- **Q3 限速**：缺省 0 语义（本提案 0=仅受全局）、单任务上限是否允许高于全局（本提案不允许）；是否接受为实现精确 bytes/s 重构限速器；BT 上传是否纳入同一字段。
- **Q4 `task.update`**：可编辑字段集合与“运行中热生效/需暂停重启”的边界（本提案表 §3.2）；BT/magnet 仅允 limitBps/connections 是否确认。
- **Q5 `url.probe`**：方法名与是否允许 Android 新建页在用户输入后自动调用（带 headersRef）；探测超时 5000ms、是否允许跟随重定向；是否同时给“自动识别为 hls”开关。
- **Q6 BT 范围**：BT 设置项（做种比值/上传限速/DHT/监听端口）是否进 v2；host ops 的目录提交 `commit_dir` 是否扩容（涉 ABI 2）；种子目录原子提交目标（SAF/MediaStore/私有）的提交策略。
- **Q7 附带项**：`task.reorder`、`task.action:retry`、`events.subscribe` 口径（G-13）、`settings.get group`（G-14）、私有任务 `deleteFiles`（G-12）是否纳入 v2 或单列。
- **Q8 `errors.json.schemaVersion`**：随契约升 2（本提案建议）还是保持独立版本号 1。
- **Q9 `.torrent` 输入**：是否只支持 magnet（调用方/旧壳转 btih），还是 v2 为 `.torrent` 增加独立导入方法（base64/字节长度上限与安全解析）。

## 9. 冻结声明

本提案为评审输入：未写入 `mobile/contracts/**`、`internal/**`、`mobile/android/**`、`cmd/**`、`mobile/tools/**`、既有 P1 文档/证据或任何生成物；未运行构建/真机。评审通过前 v1 行为与文件保持冻结；评审通过后按 §6 分阶段实施，每阶段设评审点。
