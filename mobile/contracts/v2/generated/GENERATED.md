# XDownload Mobile Contracts · Generated Artifacts

> GENERATED — 勿手改，源：engine-api.v2.schema.json + errors.v2.json

- 生成器：`mobile/tools/codegen/generate.mjs` v1.0.0
- 契约版本：2
- 时间策略：生成物仅含固定版本号、源文件 SHA-256 与契约常量；同一输入复现逐字节一致结果。
- 校验模式：`--check` 在内存中重新生成，并与目标目录逐文件逐字节比较；陈旧、缺失或多余文件均以退出码 1 结束并打印相对路径。

## 源文件 SHA-256

| 文件 | SHA-256 |
|---|---|
| `mobile/contracts/v2/engine-api.v2.schema.json` | `bb314b4452a1f5c6a6e4f71bf6ca2a5a461241ffe799fdd81a5066735d774eb0` |
| `mobile/contracts/v2/errors.v2.json` | `5b87708da9a27c377e79bfa5ef59be52f7b239494b2e5ca6609805a2afecc132` |

## 生成物

| 文件 | SHA-256 |
|---|---|
| `arkts/XdConstants.ets` | `265a8f8fdb83feba11e4202319cc7ab627a92e8604b780a47f6c42a503310914` |
| `arkts/XdEnums.ets` | `75fbf8a664fde0ae615974cfc6791ab184bd50a058a7249d8cef14f5161f07ec` |
| `arkts/XdGuards.ets` | `fe6863b6a5fcab0280e7bd5a317a4caa7a96d3e66df817c8416d6aa5b4490cdf` |
| `arkts/XdModels.ets` | `43bd9a36e13f8e44f2d40f1d4cfdbf21c06ec47eeb7b4c5d9641a9205ea6d307` |
| `kotlin/XdAliases.kt` | `068332e01290faf1c9fcae1740d1cc75991e15a94cfc6d7bd94230578b6e7ca8` |
| `kotlin/XdConstants.kt` | `2dde98b9f2cd20c19a5bf01a3fc57f303ae0aed20bf28030d0fd0772dd94ec34` |
| `kotlin/XdEnums.kt` | `791213e83b83cee1cbb1c1bae59900f7b65a453212979a45d591cc2f3d006993` |
| `kotlin/XdModels.kt` | `ce2f97399f7ba7c28650483841752ee032f8eb5c764789fcb4137efc55f65196` |

- `kotlin/`（package `cn.xdownload.mobile.contract`，plain data class / enum / typealias，按用途拆分小文件）：`XdConstants.kt`（契约版本与方法/事件常量）、`XdAliases.kt`、`XdEnums.kt`、`XdModels.kt`（数据模型）。
- `arkts/`（按用途拆分小文件）：`XdConstants.ets`（契约版本与方法/事件列表）、`XdEnums.ets`（枚举 + `errorRetryableDefault`）、`XdModels.ets`（别名 + interface）、`XdGuards.ets`（运行期类型守卫）。

## 覆盖类型

### 枚举（23）

- `ErrorCode`：20 项（defaultRetryable 取自 errors.v2.json）
- `EngineState`：5 项
- `TaskKind`：5 项
- `TaskState`：7 项
- `ConflictPolicy`：4 项
- `TaskField`：20 项
- `SettingKey`：6 项
- `TaskFilter`：6 项
- `TaskSortKey`：5 项
- `TaskAction`：5 项
- `LogLevel`：4 项
- `TaskNotifyKind`：3 项
- `RequestMethod`：15 项
- `EventType`：7 项
- `ChecksumAlgo`：4 项
- `ChecksumStatusKind`：5 项
- `MetadataState`：3 项
- `ConnectionState`：4 项
- `SegmentState`：3 项
- `TrackerState`：4 项
- `ProbeKind`：3 项
- `SettingsGroup`：1 项
- `TaskInclude`：5 项

### 数据模型（55）

- `ErrorObject`（3 字段）
- `TaskSummary`（20 字段）
- `QueueStats`（7 字段）
- `SettingsValues`（6 字段）
- `SettingsPatch`（6 字段）
- `ChecksumSpec`（2 字段）
- `TaskAddOptions`（11 字段）
- `TaskAddParams`（2 字段）
- `TaskAddUrl`（2 字段）
- `TaskAddResult`（1 字段）
- `TaskAddTaskResult`（4 字段）
- `TaskListParams`（4 字段）
- `TaskSort`（2 字段）
- `TaskListResult`（4 字段）
- `TaskGetParams`（2 字段）
- `TaskActionParams`（3 字段）
- `TaskActionItemResult`（3 字段）
- `TaskActionResult`（1 字段）
- `SettingsGetParams`（1 字段）
- `SettingsGetResult`（2 字段）
- `SettingsPatchParams`（2 字段）
- `SettingsPatchResult`（2 字段）
- `QueueStatsParams`（0 字段）
- `EventsResyncParams`（2 字段）
- `EventsResyncResult`（6 字段）
- `EngineStartParams`（4 字段）
- `EngineStartResult`（1 字段）
- `EngineInfoParams`（0 字段）
- `EngineInfoResult`（6 字段）
- `EngineStopParams`（1 字段）
- `EngineStopResult`（1 字段）
- `EngineStateEventData`（1 字段）
- `TaskUpsertEventData`（2 字段）
- `TaskRemovedEventData`（1 字段）
- `TaskNotifyEventData`（3 字段）
- `SettingsChangedEventData`（2 字段）
- `EngineWarningEventData`（2 字段）
- `Request`（5 字段）
- `Response`（4 字段）
- `Event`（6 字段）
- `ChecksumStatus`（5 字段）
- `TaskDetail`（30 字段）
- `FileEntry`（5 字段）
- `PeerEntry`（6 字段）
- `ConnectionEntry`（7 字段）
- `SegmentEntry`（5 字段）
- `TrackerEntry`（5 字段）
- `TaskMutationResult`（1 字段）
- `TaskSelectFilesParams`（2 字段）
- `TaskUpdatePatch`（7 字段）
- `TaskUpdateParams`（3 字段）
- `TaskReorderParams`（2 字段）
- `TaskReorderResult`（1 字段）
- `UrlProbeParams`（3 字段）
- `ProbeResult`（7 字段）

### 类型别名（8）

- `ContractVersion`
- `EpochSec`
- `ByteCount`
- `BytesPerSec`
- `WarningCode`
- `QueueStatsResult`
- `TaskSelectFilesResult`
- `TaskUpdateResult`

## 方法映射（v2 全量）

| method | params 模型 | result 模型 |
|---|---|---|
| `engine.start` | `EngineStartParams` | `EngineStartResult` |
| `engine.info` | `EngineInfoParams` | `EngineInfoResult` |
| `engine.stop` | `EngineStopParams` | `EngineStopResult` |
| `task.add` | `TaskAddParams` | `TaskAddResult` |
| `task.list` | `TaskListParams` | `TaskListResult` |
| `task.get` | `TaskGetParams` | `TaskDetail` |
| `task.action` | `TaskActionParams` | `TaskActionResult` |
| `task.selectFiles` | `TaskSelectFilesParams` | `TaskSelectFilesResult` |
| `task.update` | `TaskUpdateParams` | `TaskUpdateResult` |
| `task.reorder` | `TaskReorderParams` | `TaskReorderResult` |
| `settings.get` | `SettingsGetParams` | `SettingsGetResult` |
| `settings.patch` | `SettingsPatchParams` | `SettingsPatchResult` |
| `queue.stats` | `QueueStatsParams` | `QueueStatsResult` |
| `events.resync` | `EventsResyncParams` | `EventsResyncResult` |
| `url.probe` | `UrlProbeParams` | `ProbeResult` |

## 事件映射（v2 全量）

| type | data 模型 |
|---|---|
| `engine.state` | `EngineStateEventData` |
| `queue.stats` | `QueueStats` |
| `task.upsert` | `TaskUpsertEventData` |
| `task.removed` | `TaskRemovedEventData` |
| `task.notify` | `TaskNotifyEventData` |
| `settings.changed` | `SettingsChangedEventData` |
| `engine.warning` | `EngineWarningEventData` |

## 复现与 CI

```bash
# 在 XDownload 仓库根执行
node mobile/tools/codegen/generate.mjs --v2
node mobile/tools/codegen/generate.mjs --v2 --check
```

- 写入模式：重生成 Kotlin（4 文件）/ ArkTS（4 文件）/ 本文件，并清理输出目录内的陈旧生成物与空目录。
- 检查模式：退出码 0 表示逐字节一致；退出码 1 表示存在差异。
- CI 用法：执行 `node mobile/tools/codegen/generate.mjs --v2 --check`，未重生成即失败。

## v2 错误码（schema/errors 渲染）

以下 20 个错误码与 `engine-api.v2.schema.json` `ErrorCode.enum` 双向一致；retryable 为 `errors.v2.json` 的默认值。

| code | retryable |
|---|---|
| `E_BAD_RESPONSE` | `false` |
| `E_CANCELLED` | `false` |
| `E_CHECKSUM_MISMATCH` | `false` |
| `E_CONFLICT` | `true` |
| `E_DISK_FULL` | `false` |
| `E_INTERNAL` | `true` |
| `E_INVALID` | `false` |
| `E_LIMIT` | `false` |
| `E_NETWORK` | `true` |
| `E_NOT_FOUND` | `false` |
| `E_PAYLOAD_TOO_LARGE` | `false` |
| `E_PROBE_FAILED` | `true` |
| `E_STATE` | `false` |
| `E_STORAGE_CAPABILITY` | `false` |
| `E_STORAGE_COMMIT` | `true` |
| `E_STORAGE_EXPORT` | `true` |
| `E_STORAGE_PERMISSION` | `false` |
| `E_TIMEOUT` | `true` |
| `E_UNSUPPORTED` | `false` |
| `E_VERSION` | `false` |

## v2 范围

v2 为硬切契约（信封 `v=2`，`contractVersion`/`minClientVersion=2`，C ABI 保持 1）：在 v1 方法集上追加 `task.selectFiles` / `task.update` / `task.reorder` / `url.probe`，`task.action` 追加 `retry`、`retrigger_publish`（S2b2 遗留项：BT/magnet 目录发布失败后重试发布，配套 `TaskDetail.publishRetryable`），`task.get` 返回 `TaskDetail`，并新增 `TaskDetail`/`FileEntry`/`PeerEntry`/`ConnectionEntry`/`SegmentEntry`/`TrackerEntry`/`ProbeResult`/`ChecksumStatus`/`TaskUpdatePatch` 等模型与 `E_CHECKSUM_MISMATCH` 错误码。v1 契约文件与 v1 生成物归档只读，保持零差异。
