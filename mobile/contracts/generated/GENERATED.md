# XDownload Mobile Contracts · Generated Artifacts

> GENERATED — 勿手改，源：engine-api.schema.json + errors.json

- 生成器：`mobile/tools/codegen/generate.mjs` v1.0.0
- 契约版本：1
- 时间策略：生成物仅含固定版本号、源文件 SHA-256 与契约常量；同一输入复现逐字节一致结果。
- 校验模式：`--check` 在内存中重新生成，并与目标目录逐文件逐字节比较；陈旧、缺失或多余文件均以退出码 1 结束并打印相对路径。

## 源文件 SHA-256

| 文件 | SHA-256 |
|---|---|
| `mobile/contracts/engine-api.schema.json` | `5415f0070b43b214ce325ba52bd9491942acad6d8c3a06e64cd9cb60e3721144` |
| `mobile/contracts/errors.json` | `1acfef51b45ca4b688d0b46916c7932f5094cd2bd4e0772c1d921562595a0a68` |

## 生成物

| 文件 | SHA-256 |
|---|---|
| `arkts/XdConstants.ets` | `44744689155226373253e093f09e7394ef684dc5b22a2515ca2e47180411a909` |
| `arkts/XdEnums.ets` | `a9550ff0ada328f2a9e6949a8acc10877b1d04373855a96cc328ee3b657304a0` |
| `arkts/XdGuards.ets` | `18bad5685a4d8df1dc075fa2f2cda4d96a0a1c087c467facd5703c14a9f53d10` |
| `arkts/XdModels.ets` | `9f420e9fcdc5510594e117106bbcd0032447663ff45127466953b1e710c8ea82` |
| `kotlin/XdAliases.kt` | `c08e997944e1ae7921edc2b4145c4a6513ae4211d9bdc7e23369ecb97a49eb8f` |
| `kotlin/XdConstants.kt` | `e2e60df51ab25e2c53f1ff20ad9c070d4ad691998b11dbc8ef1f3a3dacbc3e60` |
| `kotlin/XdEnums.kt` | `d60a639892f09fa2235e0ce2c2bbac47b357a1ffa60323f1102154e9edb3de9a` |
| `kotlin/XdModels.kt` | `bb1b789536a4a4093bcd9b4d3b7072dd7511a3f5f780319445b4d9b8671b4463` |

- `kotlin/`（package `cn.xdownload.mobile.contract`，plain data class / enum / typealias，按用途拆分小文件）：`XdConstants.kt`（契约版本与方法/事件常量）、`XdAliases.kt`、`XdEnums.kt`、`XdModels.kt`（数据模型）。
- `arkts/`（按用途拆分小文件）：`XdConstants.ets`（契约版本与方法/事件列表）、`XdEnums.ets`（枚举 + `errorRetryableDefault`）、`XdModels.ets`（别名 + interface）、`XdGuards.ets`（运行期类型守卫）。

## 覆盖类型

### 枚举（16）

- `ErrorCode`：18 项（defaultRetryable 取自 errors.json）
- `EngineState`：5 项
- `TaskKind`：5 项
- `TaskState`：7 项
- `ConflictPolicy`：4 项
- `TaskField`：16 项
- `SettingKey`：6 项
- `ChecksumAlgo`：4 项
- `TaskFilter`：6 项
- `TaskSortKey`：5 项
- `TaskInclude`：5 项
- `TaskAction`：3 项
- `LogLevel`：4 项
- `TaskNotifyKind`：3 项
- `RequestMethod`：11 项
- `EventType`：7 项

### 数据模型（40）

- `ErrorObject`（3 字段）
- `TaskSummary`（16 字段）
- `QueueStats`（7 字段）
- `SettingsValues`（6 字段）
- `SettingsPatch`（6 字段）
- `ChecksumSpec`（2 字段）
- `TaskAddOptions`（9 字段）
- `TaskAddParams`（2 字段）
- `TaskAddUrl`（2 字段）
- `TaskAddResult`（1 字段）
- `TaskAddTaskResult`（3 字段）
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

### 类型别名（6）

- `ContractVersion`
- `EpochSec`
- `ByteCount`
- `BytesPerSec`
- `WarningCode`
- `QueueStatsResult`

## 方法映射（P1 最小集）

| method | params 模型 | result 模型 |
|---|---|---|
| `engine.start` | `EngineStartParams` | `EngineStartResult` |
| `engine.info` | `EngineInfoParams` | `EngineInfoResult` |
| `engine.stop` | `EngineStopParams` | `EngineStopResult` |
| `task.add` | `TaskAddParams` | `TaskAddResult` |
| `task.list` | `TaskListParams` | `TaskListResult` |
| `task.get` | `TaskGetParams` | `TaskSummary` |
| `task.action` | `TaskActionParams` | `TaskActionResult` |
| `settings.get` | `SettingsGetParams` | `SettingsGetResult` |
| `settings.patch` | `SettingsPatchParams` | `SettingsPatchResult` |
| `queue.stats` | `QueueStatsParams` | `QueueStatsResult` |
| `events.resync` | `EventsResyncParams` | `EventsResyncResult` |

## 事件映射（P1 最小集）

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
node mobile/tools/codegen/generate.mjs
node mobile/tools/codegen/generate.mjs --check
```

- 写入模式：重生成 Kotlin（4 文件）/ ArkTS（4 文件）/ 本文件，并清理输出目录内的陈旧生成物与空目录。
- 检查模式：退出码 0 表示逐字节一致；退出码 1 表示存在差异。
- CI 用法：执行 `node mobile/tools/codegen/generate.mjs --check`，未重生成即失败。

## P4 扩展

P4 方法、事件、错误码与模型先在 schema 的 `$defs`（及 `methods` / `eventData`）登记，再运行生成器。当前生成范围为 P1 最小契约集；`task.get.include` 的 P4 枚举位与 `E_STORAGE_COMMIT` / `E_STORAGE_EXPORT` / `E_BAD_RESPONSE` 错误码已按 schema 生成，P4 方法本身仍待 P4 登记。
