# E-04 实现收尾报告（SB：facade 项 4/5 + 接线项 1/2/3 + Android UI D4）

- 日期：2026-12-20
- 角色：E-04 实现子代理 SB（`e04-facade-ui`）；并行子代理 SA 负责 `internal/core/{scheduler,segmenter,persist}`。
- 写入范围：`internal/enginefacade/*`（实现 + 测试）、`mobile/android/**`（D4 UI + JVM 单测 + 候选 APK/新清单）、本文件。
- 零改动范围：`internal/core/scheduler`、`internal/core/segmenter`、`internal/core/persist`（SA 负责）；`mobile/contracts`（schema/errors/generated）；冻结 APK 与既有 `build/SHA256SUMS.txt` 条目；冻结脚本；`P1ChainHarness.kt`；native `libxd*.so`（本轮未重编 so）。
- 设备：未开真机/模拟器，零 adb/hdc 命令；未执行 git commit/push。

## 1. 文件清单与行数

相对 `XDownload/`：

| 文件 | 行数 | 变更 |
|---|---:|---|
| `internal/enginefacade/settings.go` | 368 | `validDefaultTargetRef`（private / `mediastore:downloads` / `saf:content://<authority>/tree/<encoded>`，镜像 `SafTarget.parse` 的结构校验）；load 校验非法默认目标 → `E_INVALID`；`settings.patch` 默认目标校验 + 非 private 且无 hostOps → `E_UNSUPPORTED`；`settings.patch` 热更新 `SetMaxConcurrent` / `SetDefaultConnections`。 |
| `internal/enginefacade/tasks.go` | 723 | `conflict=ask` 方案 A（私有目标命中冲突 → `E_CONFLICT` + `E04_ASK` detail，零写盘/零任务/零改名）；host 目标 ask → `E_UNSUPPORTED`（在任何 `open_write` 之前）；`options.connections` 校验 1..64 并通过 `TaskOpts.Connections` 传入（移除旧 `E_UNSUPPORTED`）。 |
| `internal/enginefacade/facade.go` | 830 | 删除 facade 观察式 `taskTiming`/`restoreIDs`/`updateTimingLocked`/`clearCompletedForRetryLocked`；`summaryLocked` 改读 `sched.TaskTimes(id)`（list/get/resync 同源）；`mapTaskState` 增加 `scheduler.StateWaiting → TaskWaiting`；`Start` 调用 `SetDefaultConnections(settings.connectionsPerTask)`。 |
| `internal/enginefacade/e04_test.go` | 405 | **新增** Phase 1 测试：默认目标（private/mediastore/saf）、显式覆盖、非法值、无 hostOps、SAF 校验、OpenWrite 错误透传、持久化、非法存档 load 报错；`conflict=ask` 全策略/零写盘/零任务/host 目标/重提流程。 |
| `internal/enginefacade/e04_phase2_test.go` | 333 | **新增** Phase 2 测试：`TestE04MaxConcurrentGate`（等待队列、`queue.stats`、暂停补位、热更新）、`TestE04ConnectionsWiring`（默认值、任务级覆盖、热更新、host 目标、重启恢复）。 |
| `internal/enginefacade/increment2_test.go` | 769 | 改 `TestTaskTimestampsLifecycle` 为真实时钟区间 + 重启恢复断言；新增 `TestTaskTimesLegacyRow`；改 `TestConflictPolicies` 的 ask/host 断言为方案 A / D2。 |
| `internal/enginefacade/facade_test.go` | 784 | 移除 task 级 ask 的旧 `E_UNSUPPORTED` 用例；`options.connections=0/65 → E_INVALID` 两例（8 不再报 `E_UNSUPPORTED`）。 |
| `internal/enginefacade/h03_persist_secrets_test.go` | 341 | **零改动**（H-03 4 用例保持 PASS）。 |
| `mobile/android/.../feature/newtask/NewTaskPolicy.kt` | 50 | **新增**：纯函数 `isHostTargetRef` / `conflictChoicesFor`（host 目标去掉 ask）/ `isConflictAskError`（`E_CONFLICT` + detail 含 `E04_ASK`）/ `NewTaskSubmitResult`。 |
| `mobile/android/.../feature/newtask/NewTaskSheet.kt` | 359 | 保存位置默认显式 `private`；冲突选项含「询问」且 host 目标移除并显示副文案「公共目录不支持询问…」；收到 `AskConflict` 弹三选一（重命名/覆盖/跳过/取消），选项后带显式 `conflict` 重提同一 URL 与选项；取消保留 sheet。 |
| `mobile/android/.../feature/settings/SettingsModels.kt` | 118 | `DEFAULT_TARGET_REF.editable=true`。 |
| `mobile/android/.../feature/settings/SettingsViewModel.kt` | 201 | 新增 `setDefaultTargetRef(value)`（仅提交 `private` / `mediastore:downloads`，复用乐观提交/失败回滚/rev 冲突重拉）。 |
| `mobile/android/.../feature/settings/SettingsFormat.kt` | 66 | 新增 `validTargetChoice` / `isSafTargetRef`（纯函数，供 UI 与单测）。 |
| `mobile/android/.../feature/settings/EngineSettingsContent.kt` | 618 | 只读目标卡片改为 `TargetRefCard`：private / mediastore 单选；当前值为 `saf:` 时只读显示 URI 与说明。 |
| `mobile/android/.../MainActivity.kt` | 608 | 新建页 `onSubmit` 改为返回 `NewTaskSubmitResult`；捕获 `EngineException` 时 `isConflictAskError` → `AskConflict`（errorText 保持为空），其他错误沿用本地化提示。 |
| `mobile/android/app/src/main/res/values{,-zh-rTW,-en,-ko}/strings.xml` | 各 200 | 4 语言同步：目标位置选项/SAF 只读说明/冲突「询问」/host 禁 ask 副文案/三选一弹窗文案；更新 defaultTargetRef、conflict、maxConcurrent、connectionsPerTask 副文案为当前真实行为。 |
| `mobile/android/app/src/test/.../settings/SettingsFormatTest.kt` | 98 | 可编辑标记期望更新（全 true）；新增目标选项/SAF 判定/默认目标 patch 应用断言。 |
| `mobile/android/app/src/test/.../newtask/NewTaskPolicyTest.kt` | 57 | **新增** 3 个 JVM 单测：host 判定、ask 选项可用性、`E04_ASK` 错误检测。 |
| `mobile/android/build/apk/XDownload-Mobile-P2-e04-ui-debug.apk` | — | **新候选**（本轮新增，未覆盖任何冻结 APK）。 |
| `mobile/android/build/e04/SHA256SUMS.txt` | 2 行 | **新增清单**（只登记本轮候选与 `app-debug.apk`；既有 `build/SHA256SUMS.txt` 零改动）。 |
| `mobile/docs/p1/e04-facade-ui.md` | 本文件 | 新增。 |

## 2. 实现落地

### 2.1 项 4：`settings.defaultTargetRef`

- 接受值：`private`、`mediastore:downloads`、`saf:content://<authority>/tree/<percent-encoded id>`。SAF 校验按 Android `SafTarget.parse` 结构：去 `saf:` 后须为 `content://`、authority 仅 `[A-Za-z0-9._-]`、路径 `/tree/` 后为单个非空段（无后缀 `/`）、禁止空白/控制字符/`?`/`#`、百分号编码可解码且解码结果非空、无控制字符。
- `settings.patch`：空串/非字符串 → `E_INVALID`；未知格式 → `E_UNSUPPORTED`（detail 说明允许值）；非 private 且 `e.hostOps == nil` → `E_UNSUPPORTED("non-private storage target requires host storage callbacks (xd_host_ops)")`；通过后写盘并广播 `settings.changed`。
- `loadSettings`：既有文件中的非法 `defaultTargetRef` → `E_INVALID`（`New`/`engine.start` 返回该错误；手工修正 `settings.json` 可恢复）。空值仍回填 `private`。
- `task.add`：未给 `options.targetRef` 时取 settings 默认（每次 add 重新读取）；非 private 且无 hostOps → `E_UNSUPPORTED`；显式 `options.targetRef` 覆盖默认；host 目标经 `HostOps.OpenWrite(targetRef, relPath, 0)`，宿主错误码原样透传（如 `E_STORAGE_PERMISSION`）。SAF 持久授权由宿主决定，引擎只存字符串（未伪造授权）。

### 2.2 项 5：`conflict=ask`（D1 方案 A / D2）

- 删除参数层与预检层的旧 ask `E_UNSUPPORTED` 拦截。
- 私有目标预检循环内新增 `case "ask"`：命中占用（磁盘已存在 / 被现有任务使用 / 本批已计划）立即返回 `E_CONFLICT`，detail 形如 `E04_ASK rel_path=<relDir/name> reason=<on_disk|in_use_by_task|duplicate_in_batch>`；返回发生在 secrets 解析、overwrite 删除与任何任务创建之前 → 零写盘、零任务、零改名。未命中则按普通路径创建任务。
- host 目标（`targetRef != private`）：有效策略（task 级优先，否则 settings 级）为 `ask` → 在 `OpenWrite` 之前返回 `E_UNSUPPORTED("host target conflict=ask requires host-side conflict resolution")`（0 次 `open_write`、0 任务）。rename/overwrite/skip 维持既有 host open_write 行为。
- 显式 `rename` / `overwrite` / `skip` 行为保持：rename 生成 `name (n).ext`；overwrite 预检通过后、secrets 解析后、建任务前删除旧文件；skip 命中返回 `E_CONFLICT`（detail 不含 `E04_ASK`）。
- 契约零变更：`TaskAddResult`、`errors.json`、schema、生成物均未动；`node mobile/tools/contract-check.mjs` 39 checks、`generate.mjs --check` 9 files 保持通过。

### 2.3 接线项 1：时间戳跨会话

- `summaryLocked` 改读 `e.sched.TaskTimes(t.ID)`（epoch 秒，0 → nil）。`task.list` / `task.get` / `events.resync` 全部经 `observeLocked → lastSnap`，天然同源；`task.upsert.changed[]` 仍包含 `startedAt`/`completedAt`。
- 语义（由 SA 持久化/打点实现）：startedAt = 首次进入 running；暂停/恢复/重试保持；completedAt = 首次进入 done/error，暂停不置位，resume 清空并再次终态写新值；重启后读取 `tasks.json` 持久值；旧档缺键 → nil（flush 后写回 `null`）。
- facade 删除观察式 `taskTiming`、`restoreIDs`、`updateTimingLocked`、`clearCompletedForRetryLocked` 及 `resume` 中的清空调用；`e.now` 只继续用于事件时间戳。

### 2.4 接线项 2：maxConcurrent 真实闸门

- `mapTaskState` 增 `scheduler.StateWaiting → TaskWaiting`（契约既有 `waiting`，未新增枚举）；`task.list?filter=waiting`、`queue.stats.waiting` 按既有逻辑统计。
- `settings.patch` 在 `e.sched != nil` 时调用 `e.sched.SetMaxConcurrent(cand.MaxConcurrent)` 热更新；`engine.start` 仍把 `sv.MaxConcurrent` 传入 `scheduler.NewWithCfg`。
- `queue.stats` / `task.add` 返回的 state 沿用映射后的既有状态（排队任务为 `waiting`，`startedAt/completedAt` 为 null）。

### 2.5 接线项 3：connections / connectionsPerTask

- `engine.start`：`NewWithCfg` 后调用 `sched.SetDefaultConnections(sv.ConnectionsPerTask)`。
- `settings.patch`：热更新 `sched.SetDefaultConnections(cand.ConnectionsPerTask)`；影响之后新建/恢复运行的任务，运行中任务保持已建 worker 上限（SA 语义）。
- `task.add`：`options.connections` 为空 → `TaskOpts.Connections = 0`（跟随默认）；给定则校验 1..64（0/65 → `E_INVALID`，按冻结 schema `minimum:1, maximum:64`）并传入 `TaskOpts.Connections`；host 目标同样传入。
- 连接上限作用于 HTTP 分片链路；BT/HLS 引擎无连接数入参（接口接受、语义不影响），已在设置副文案写明。

### 2.6 与 SA 接口对照（以实际代码为准）

| 计划 §0 约定 | 实际落地 | 偏差 |
|---|---|---|
| `scheduler.StateWaiting TaskState = "waiting"` | 一致 | 无 |
| `func (s *Scheduler) TaskTimes(id string) (startedAt, completedAt *int64)` | 一致 | 无 |
| `func (s *Scheduler) SetMaxConcurrent(n int)` | 一致（锁内更新；新值 > running 立即补位，降低不抢占） | 无 |
| `func (s *Scheduler) SetDefaultConnections(n int)` | 一致（内部夹取 1..64，0 → 32） | 无 |
| `TaskOpts.Connections int` | 一致（0 = 跟随默认） | 无 |
| `persist.TaskRow{StartedAt, CompletedAt, Connections}`（计划写 int64/int，`omitempty`） | `StartedAt *int64`（`json:"started_at"`）、`CompletedAt *int64`（`json:"completed_at"`）、`Connections int`（`json:"connections,omitempty"`） | 时间戳为指针且 JSON 键始终输出（null/数值）；facade 不直接碰 persist，经 `TaskTimes` 读取，接口无影响 |

## 3. Android UI（D4）

- 设置页「下载」分组：`defaultTargetRef` 可编辑——单选「应用私有（private）」「公共下载目录（mediastore:downloads）」；保存走 `settings.patch { rev, patch }`，沿用 `SettingsViewModel` 的乐观提交、失败回滚与 rev 冲突重拉；`settings_conflict_reloaded` / `SaveFailed` 提示沿用现有 Snackbar 机制。当前值为 `saf:` 树 URI 时只读显示 URI 与说明；本轮 UI 未新增系统目录选择器（SAF 选择/授权后续接入）。
- 新建任务 sheet：
  - 保存位置 chip 显式传 `private` 或 `mediastore:downloads`；默认选 `private`。
  - 冲突 chip 顺序：跟随设置 / 询问 / 重命名 / 覆盖 / 跳过；保存位置为 host 目标时移除「询问」（`conflictChoicesFor`），并显示副文案「公共目录不支持询问，请选择其他冲突策略」；若已选 ask 再切 host 目标则清回「跟随设置」。
  - 发起 `task.add` 收到 `E_CONFLICT` 且 detail 含 `E04_ASK` → 弹 `AlertDialog` 三选一（重命名 / 覆盖 / 跳过）与取消；选择后以显式 `conflict` 重提同一 URL 列表、同一保存位置；取消关闭弹窗、保留 sheet、不提交；其他错误仍写入 sheet 内 `errorText`（`formatActionError`）；成功沿用 `onAdded` 关闭与计数提示。

## 4. 测试证据（命令 + 退出码 + 关键输出）

工作目录：`XDownload/`（Go）；`XDownload/mobile/android/`（Gradle）。Go：`$env:CGO_ENABLED='0'`。

### 4.1 Go 全量回归

```powershell
cd XDownload
$env:CGO_ENABLED='0'
go test -count=1 ./internal/core/scheduler/... ./internal/core/segmenter/... ./internal/core/persist/...
```
退出码 `0`：
```text
ok  github.com/xdownload/xdownload/internal/core/scheduler  31.423s
ok  github.com/xdownload/xdownload/internal/core/segmenter  122.024s
ok  github.com/xdownload/xdownload/internal/core/persist    2.415s
```

```powershell
$env:CGO_ENABLED='0'
go test -count=1 ./internal/enginefacade/... ./internal/engineffi/... ./cmd/xdengine-adapter/...
go vet ./internal/enginefacade/... ./internal/engineffi/...
go build ./internal/enginefacade/... ./internal/engineffi/... ./cmd/xdengine
```
退出码：测试 `0`、vet `0`、build `0`。关键输出：
```text
ok  github.com/xdownload/xdownload/internal/enginefacade       14.929s
ok  github.com/xdownload/xdownload/internal/engineffi          1.560s
ok  github.com/xdownload/xdownload/cmd/xdengine-adapter        2.415s
```

H-03 + E-04 详细用例（`go test -count=1 -v -run 'TestE04|TestH03' ./internal/enginefacade/`，退出码 `0`）：
```text
--- PASS: TestE04MaxConcurrentGate (0.10s)
--- PASS: TestE04ConnectionsWiring (7.62s)
--- PASS: TestE04DefaultTargetRefSettingsAndTaskAdd (0.12s)
--- PASS: TestE04InvalidStoredDefaultTargetRefRejected (0.00s)
--- PASS: TestE04ConflictAskPolicy (0.76s)
--- PASS: TestH03RefSecretsNotPersistedAndLifecycle (1.56s)
--- PASS: TestH03RestartRehydratesRefsAndExplicitFailure (0.49s)
--- PASS: TestH03LegacyPlaintextScrubbedOnStart (0.06s)
--- PASS: TestH03BackupPlaintextScrubbedWhenPrimaryClean (0.04s)
PASS
ok  github.com/xdownload/xdownload/internal/enginefacade 11.928s
```

契约回归（未改契约，确认链未漂移）：
```powershell
node mobile/tools/contract-check.mjs            # 退出码 0：CONTRACT-CHECK PASS checks=39 examples=9 files
node mobile/tools/codegen/generate.mjs --check  # 退出码 0：CODEGEN-CHECK PASS files=9 out=mobile/contracts/generated
```

说明：一次全量跑中 `TestH03BackupPlaintextScrubbedWhenPrimaryClean` 曾报 `tasks.json contains forbidden plaintext "bak-plain-token"`；单独复跑该用例与随后两次全量复跑均退出码 0。该用例文件零改动，重复全量回归（含最终一轮）全绿；此抖动记录在此，交由后续复审关注。

### 4.2 Android 构建与单测

```powershell
cd XDownload/mobile/android
.\gradlew.bat :app:assembleDebug :app:testDebugUnitTest --console=plain
```
- 最终一轮退出码 `0`：`BUILD SUCCESSFUL in 10s`，`46 actionable tasks: 7 executed, 39 up-to-date`（日志 `build/e04-ui-gradle-final.log`）。
- 中途曾因 zipflinger 增量空洞（3 处 >4096 bytes）仅删除本轮生成的 `app/build/outputs/apk/debug/app-debug.apk` 后重打；最终 APK zip 条目 120、>4096 bytes 空洞 0（`build/e04_zipcheck.py`：`ZIP_ENTRIES 120`、`HOLES_GT4096 0 []`）。
- 单测 XML（`app/build/test-results/testDebugUnitTest/*.xml`）合计 **46 tests / 0 failures / 0 errors / 0 skipped**：
  - `MediaStorePathsTest` 4、`SafTargetTest` 7、`SecretStorePureTest` 10、`NewTaskPolicyTest` 3（本轮新增）、`SettingsFormatTest` 5（本轮由 4 增 1）、`TaskErrorTextTest` 2、`TasksReducerTest` 6、`SharePayloadParserTest` 9。

### 4.3 新候选 APK 与新清单

| 路径（相对 `XDownload/mobile/android/`） | 大小 (bytes) | SHA-256 |
|---|---:|---|
| `app/build/outputs/apk/debug/app-debug.apk` | 68,925,834 | `372BCC9536C2C742712026108A52A39E6ADAD597C0883202B173A10C0ACED3DE` |
| `build/apk/XDownload-Mobile-P2-e04-ui-debug.apk`（同字节复制） | 68,925,834 | `372BCC9536C2C742712026108A52A39E6ADAD597C0883202B173A10C0ACED3DE` |
| `build/e04/SHA256SUMS.txt`（2 行，新清单） | — | `E47A36F55253D65D472E920E311145C379C6F73702E4F041EB50DE674D21CE49` |

- APK mtime：2026-12-20 13:22:38。
- 冻结件核对（实测，未触碰）：`build/apk/XDownload-Mobile-P1-W10-debug.apk` 68,547,707 / `F21CF5C35967FC3A6CA96218CBE9E06BE9B61EEBF6D47936757D853CD59C3B29`；`...hostops-fixed-debug.apk` 68,617,323 / `8B7AB2572A744806C34055F96A4E5AC197A356F4B471E9D63D5ED940B5A79734`；`...hostops-harness-debug.apk` 68,613,095 / `82B13D92BA1564DCA1C4B2B4DC4D55A2917BD7029919DBBB9BF58ABF6B1BD165`；`scripts/cha-chain-test.ps1` 72,003 / `687ABD8DD7475B9A8ECCCCC5BB1A23B24F1B849CCA3767C1B814B07367301C6A`；既有 `build/SHA256SUMS.txt` 763 bytes / `97578E7ECCBCE3F9979071391264BB37034FABBA27C39B462E29B624F26533B0`（本轮零改动）。

## 5. 未完成项 / UNVERIFIED

1. **真机/设备行为 UNVERIFIED**：本轮零 adb/hdc；设置页目标切换、host 目标提示、新建页 `E04_ASK` 三选一弹窗、等待态 UI 展示均只经 JVM 单测/编译验证，未在设备联调。
2. **SAF 设置选择器**：设置页对 `saf:` 当前值只读显示；系统目录选择器（OpenDocumentTree）与持久授权接入本轮未做，归后续 W2 联动。
3. **新建页保存位置范围**：仍只有应用私有 / 公共下载目录两项，未在新建页提供 SAF 目标选项；「跟随设置」的冲突 chip 在 settings=ask 且保存位置选 host 目标时仍会提交并收到引擎 `E_UNSUPPORTED`（按契约错误提示），UI 未按 settings 值动态裁剪该默认项。
4. **native so 未重编**：候选 APK 打包的是既有 `libxdengine.so`/`libxdhost.so`；本轮 Go 改动（facade 项 4/5、接线、SA scheduler/segmenter/persist）需后续统一重建 so 后才在设备生效。
5. **连接数语义边界**：`connections` / `connectionsPerTask` 只作用于 HTTP 分片链路；BT/HLS 接口接受但语义不影响（已在文案写明）。
6. **H-03 备份清洗测试抖动**：见 §4.1 说明；连跑多次均绿，保留记录待复审。

## 6. 自检

- **禁用词自检**：对本轮全部改动/新增源码、4 份 `strings.xml` 与本文件按任务给定词表（中文 14 词 + 英文对应词，字面子串匹配）检索；初次扫描命中 1 处（`NewTaskSheet.kt` 注释中的禁用词，已改写），复扫 0 命中（范围：上述文件全文；维度：字面量匹配）。
- **路径核对**：写入仅位于 `internal/enginefacade/`、`mobile/android/` 与本文件；`internal/core/{scheduler,segmenter,persist}`、`mobile/contracts`、冻结 APK/脚本/既有清单条目零改动。
- **未执行**：git commit/push、真机/模拟器/adb/hdc、native so 重建。
