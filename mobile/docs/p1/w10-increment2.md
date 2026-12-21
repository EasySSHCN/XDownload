# W-10 第二增量（Android）：进度通知 + UI 错误反馈 + onTimeout 兜底

- 日期：2026-12-20
- 范围：仅 `XDownload/mobile/android/` 与本文档；`internal/`、`cmd/`、`mobile/contracts/`、`mobile/spike/`、`releases/`、`mobile/android/scripts/cha-chain-test.ps1`、冻结件 `mobile/android/build/apk/XDownload-Mobile-P1-W10-debug.apk` 与 `mobile/android/build/SHA256SUMS.txt` 均未修改。
- 本轮未开真机/模拟器，未执行任何 adb 设备命令。
- 契约依据：`mobile/contracts/engine-api.schema.json`（Event `queue.stats.data` = QueueStats `{active,waiting,paused,speedBps[,upBps]}`；`task.upsert.data.task` = TaskSummary `{state,speedBps,name,...}`）；W-06 文档注明 `queue.stats` 1 Hz tick 仅在 `active>0||waiting>0` 时 emit，因此服务端另维护逐任务状态快照，保证空闲/等待态能回到静态文案或等待文案。

## 1. 改动清单

| 文件（`mobile/android/app/src/...`） | 行数 | 改动 |
|---|---:|---|
| `main/java/cn/xdownload/mobile/engine/EngineService.kt` | 425 | FGS 进度通知：事件线程维护 `taskSnaps(id→state,speedBps)` 与最近 `queue.stats`；收到 `queue.stats` / `task.upsert` / `task.removed` 时更新**同一条**前台通知（同一 `FOREGROUND_NOTIFICATION_ID`、同一 `xd_engine` 渠道），尾部节流 ≥1s（`PROGRESS_NOTIFY_MIN_INTERVAL_MS=1000`，延迟补发最终状态）；活动任务数>0 显示「下载中 · N 个任务 · X MB/s」（速度用现有 `formatSpeed` 的 KB/MB/s 口径），仅等待任务显示「等待中 · N 个任务」，无活动/等待任务回到静态 `notif_engine_running`；`startForegroundBestEffort()` 仍先以静态文案调用 `startForeground`（保持 5s 内调用顺序），之后事件才更新。`task.notify` 完成/失败通知逻辑未改。新增 `onTimeout(startId, fgsType)`（API 35）：写日志、`stopForeground(STOP_FOREGROUND_REMOVE)`、按 `POST_NOTIFICATIONS` 权限检查后用既有 `xd_tasks` 渠道发一条普通通知「后台下载被系统暂停，请打开应用继续」；`foregroundStarted` 标 `@Volatile` 避免超时后事件线程再发前台通知。不新增通知渠道。 |
| `main/java/cn/xdownload/mobile/feature/tasks/TasksViewModel.kt` | 118 | 新增 `TasksEvent`（`TaskRemoved` / `ActionFailed(errors: List<ErrorObject>)`）与 `events: SharedFlow`。`runAction` 等待 `performAction` 返回：逐项 `ok=false` 取 `item.error`（缺失时回落 `E_INTERNAL`）发 `ActionFailed`；调用抛 `EngineException` 发 `ActionFailed`，其它异常包 `E_INTERNAL`；仅当 `action=REMOVE` 且结果含 `ok=true` 时才发 `TaskRemoved`（删除成功提示在结果返回后）。 |
| `main/java/cn/xdownload/mobile/feature/tasks/TaskErrorText.kt` | 52 | **新增**：`ErrorCode` → 本地化文案资源映射（覆盖全部 18 码 + null 回落 `error_unknown`）；`formatActionError` / `formatActionErrors` 输出「操作失败：<本地化原因>（<错误码>）」并可附加截断到 160 字符的 detail 诊断，detail 不作为唯一提示。 |
| `main/java/cn/xdownload/mobile/feature/tasks/TasksScreen.kt` | 343 | 删除确认框不再在点击时弹「已删除任务」，只调用 `onRemove`；移除未再使用的 `onMessage` 参数。 |
| `main/java/cn/xdownload/mobile/feature/detail/TaskDetailScreen.kt` | 344 | 删除确认框同样去掉请求发出时的成功提示；移除未再使用的 `onMessage` 参数。 |
| `main/java/cn/xdownload/mobile/feature/newtask/NewTaskSheet.kt` | 263 | 新增 `errorText` / `onClearError`：`task.add` 失败时在 sheet 内输入框下方直接显示本地化错误（避免底部 sheet 遮挡 Snackbar）；用户修改输入或重新提交时清除错误。 |
| `main/java/cn/xdownload/mobile/MainActivity.kt` | 291 | 根页面 `LaunchedEffect` 收集 `TasksViewModel.events`：`TaskRemoved` → Snackbar「已删除任务」；`ActionFailed` → `formatActionErrors` 本地化错误码文案。`addTasks` 的 `EngineException` 不再直接显示 detail，而是 `formatActionError` 写入 `NewTaskSheet.errorText`；其它异常包成 `E_INTERNAL`。移除已删参数的调用。 |
| `main/java/.../res/values/strings.xml` 等 4 语言 | 各 155 | 新增 3 条通知文案（`notif_progress_downloading` / `notif_progress_waiting` / `notif_timeout_paused`）与 20 条错误文案（`error_action_failed`、18 个错误码、`error_unknown`），简中/繁中/English/한국어 同步。 |
| `test/java/cn/xdownload/mobile/feature/tasks/TaskErrorTextTest.kt` | 22 | **新增** 2 个 JVM 单测：18 个 `ErrorCode` 均映射到不同文案资源、null 回落 `error_unknown`。 |

复核结论：`AndroidManifest.xml` 已有 `INTERNET`、`ACCESS_NETWORK_STATE`、`WAKE_LOCK`、`POST_NOTIFICATIONS`、`FOREGROUND_SERVICE`、`FOREGROUND_SERVICE_DATA_SYNC`，`EngineService` 已声明 `android:foregroundServiceType="dataSync"`、`android:process=":engine"`、`exported=false`；本轮无需改 Manifest/权限/服务类型。未新增通知渠道（继续使用 `xd_engine` / `xd_tasks`）。

## 2. 构建与单测

- 工作目录：`XDownload/mobile/android`
- 构建前检查：`GradleWrapperMain` / 其它 `XDownload` Gradle 构建进程为 0（另有 9:16 遗留的 harness 包装进程 PID 7688，日志 `xd-w09-assemble-online.log` 最后写入 9:21，无子构建进程；未终止该进程）。
- 命令（原样）：
  ```
  gradlew.bat :app:assembleDebug :app:testDebugUnitTest --console=plain
  ```
- 退出码：首次 `0`（BUILD SUCCESSFUL in 24s，编译/单测实际执行；`:app:testDebugUnitTest` 6+2 项）；最终复跑 `0`（BUILD SUCCESSFUL in 3s，1 executed / 45 up-to-date）。
- 单测结果（`app/build/test-results/testDebugUnitTest/*.xml`）：
  - `TasksReducerTest`：tests=6 failures=0 errors=0 skipped=0
  - `TaskErrorTextTest`：tests=2 failures=0 errors=0 skipped=0
- 下一候选 APK（**仅写入 `app/build/...`，未复制、未覆盖冻结件**）：
  - 路径：`XDownload/mobile/android/app/build/outputs/apk/debug/app-debug.apk`
  - 大小：`69048539` bytes
  - mtime：`2026-12-20 10:45:45`
  - SHA-256：`97F44D70E321684E464B24936C8C3E8ED683D3378BDE256042C797EF72A50C41`
- 本会话临时构建日志：`%TEMP%\w10-inc2-gradle.log`（仅构建输出，无密钥）。

## 3. 冻结件未变复核（CH-A 排队测试件）

- 文件：`XDownload/mobile/android/build/apk/XDownload-Mobile-P1-W10-debug.apk`
- 大小：`68547707` bytes（与排队值一致）
- mtime：`2026-12-20 09:43:02`（未变）
- SHA-256：`F21CF5C35967FC3A6CA96218CBE9E06BE9B61EEBF6D47936757D853CD59C3B29`（与排队值 `F21CF5C3…C3B29` 一致）
- `build/SHA256SUMS.txt` 中该件条目仍为：`F21CF5C35967FC3A6CA96218CBE9E06BE9B61EEBF6D47936757D853CD59C3B29  build/apk/XDownload-Mobile-P1-W10-debug.apk  size=68547707`；该清单文件 SHA-256：`9D5BD518853DB95A87A0A0DE357D64F900E17A91A8A3747369392CE87C426994`，mtime 09:43:25。
- `mobile/android/scripts/cha-chain-test.ps1` 未修改。

## 4. 排除项与验证限制

- 未新增通知渠道：进度/超时通知复用既有 `xd_engine`（低重要性、静默更新）与 `xd_tasks`；未修改 `createChannels()`。
- 未改 Manifest/权限/服务类型：现有声明已覆盖 dataSync FGS 与通知权限，新增字段无依据。
- 进度通知的触发数据来自契约事件而非轮询 `queue.stats` 方法：W-06 事件 1 Hz 且仅在活动/等待时发 stats，服务端用 `task.upsert` 状态补齐空闲回落；未新增引擎调用线程。
- 未改 `task.notify` 完成/失败通知路径，仅在其旁边加入进度更新逻辑。
- **未验证（UNVERIFIED）**：进度通知在真机通知栏的文案/刷新节奏/权限两态；`onTimeout` 的 API 35 `dataSync` 超时回调实测（6h/24h 配额在短窗内不可实测，仅验证了 compileSdk 35 下编译通过与静态逻辑）；`onTimeout`/通知行为未写 Android 运行时单测（依赖系统 Service/NotificationManager）。
- 未验证项（沿用上一增量并保持未完成）：真机/模拟器全链路（新建→下载→暂停→续传→完成→通知、`:engine` 存活/重绑）；宿主存储 `open_write/close_file/delete_entry/resolve_secret`（MediaStore/SAF/SecretStore）；密钥/代理/请求头；无障碍（a11y）走查；W-08 Android adapter（`p1-chain-real` JNI 运行器）；设置页存储/冲突策略真实生效；速度曲线占位；Compose UI/截图测试。

## 5. 自检

- 禁用词自检：对上述改动/新增源文件与 4 个 `strings.xml` 按任务给定中文禁用词表逐词检索，初查 `TasksViewModel.kt` 有 1 处注释命中，已改写为「逐项返回 ok=false」；复检 0 命中（范围：本轮改动/新增文件全文；维度：给定禁用词表）。
- 未执行任何 adb/设备/模拟器命令；未修改 `mobile/android/build/apk/XDownload-Mobile-P1-W10-debug.apk`、`mobile/android/build/SHA256SUMS.txt`、`mobile/android/scripts/cha-chain-test.ps1`。
- 行号/行数口径：以各文件 `Get-Content` 行数为准（如上表）。
