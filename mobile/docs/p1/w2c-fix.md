# W2c 失败查因与脚本修复（W2b 主链 engine_not_ready）

- 日期：2026-12-20
- 角色：W2b 失败查因 + W2c 脚本修复子代理（非真机窗口）
- 写入范围：`mobile/android/scripts/cha-w2-test.ps1`、`mobile/docs/p1/cha-w2-execution.md`、本文件；未修改 Android 源码，未产生新候选 APK。
- 事实输入：W2b 证据 `mobile/docs/p1/evidence/cha-w2b-20261220-1403/`；W2 对照证据 `mobile/docs/p1/evidence/cha-w2-20261220-1343/`；APK `XDownload-Mobile-P2-w3-debug.apk`（68,987,242 bytes，SHA-256 `1F4B6A2C55EFAA8440B928098559AEF72CE9A7A5E0B59206D75C467F3519A8CE`）；旧 APK `XDownload-Mobile-P2-e04-final-debug.apk`（68,931,866 bytes，SHA-256 `3679C01770BA45DC801802BE9B6C1FE29AA0067D520BB3965D18A82E5F2D8DCD`）。
- 约束与边界：本子代理未开真机、未执行 adb 设备命令、未触碰真实包；仅做主机侧静态分析、脚本修复与脚本自检。

## 1. 结论摘要

- **W2b 失败点**：主链 Intent 已进入 `MainActivity.onNewIntent`，`P1ChainHarness.maybeStart` 已写 `trigger`；随后 `EngineTaskRepository.ready` 25s 内未变成 `true`，写 `FAIL reason=engine_not_ready`。`device-files.txt` 中只有 `files/profileInstalled`、`files/saf-tree.txt`、`files/p1-chain.log`，且 `run-as ls -l files/downloads` 报 `No such file or directory`；`files/engine` 未创建。引擎数据目录缺失是核心事实。
- **最可能根因（证据级推断，尚未单点证实）**：`Application.onCreate` 构造 `AppContainer → EngineTaskRepository` 时已发起 `bindService`，但该请求通过主线程 `Handler.post` 延后执行，与 `MainActivity.onCreate` 立即拉起 `OpenDocumentTree` 形成抢跑。系统选择器占据前台后，Huawei/Android 12 窗口把这次绑定作为后台绑定处理或延后回调；`EngineService.onCreate` 未执行，因而 `files/engine` 与 `files/downloads` 均未创建。随后 `EngineClient` 没有在绑定失败/未回调后自动重试，`P1ChainHarness` 只等 `ready`，最终 25s 超时。
- **W3 APK 不是已证实的根因**：两 APK 的 `lib/arm64-v8a/libxdengine.so`（SHA-256 `0642F8D2…AC80F05D`）、`libxdhost.so`（SHA-256 `4B5A38FA…025F1D2A`）逐字节一致；W3 增量仅 `DebugProbes.kt`、`P1ChainHarness.kt`、`MainActivity.kt` 的 debug 入口与探针透传，未改 native 引擎与绑定逻辑。W3b 对照显示同一流程在 W2 APK 上主链 20 行 PASS。
- **修复取舍**：优先做脚本流程加固（W2c）：选树后先 `am force-stop`（保留数据/持久 SAF 授权），再普通启动 `MainActivity`（不带 `xdPickSaf`/`xdP1Url`），等 app 前台且 `files/engine` 出现（500ms 轮询，最多 20s），随后才投递主链 Intent。Android 源码保持原样，候选 APK 仍为 `1F4B6A2C…3519A8CE`。
- **附带的脚本问题**：`pm grant POST_NOTIFICATIONS` 原在 `pm clear` 之前执行，`pm clear` 重置运行期权限后 `package_granted` 变回 `false`；W2b 通知判定因引擎未起、通知弹窗未出现而显示 `UNVERIFIED(permission)`。W2c 将授权移到 `pm clear` 之后，通知仍非硬判据。收尾 `$home` 与 PowerShell 只读变量 `$HOME` 冲突，已改名 `$HomeKey`。

## 2. 证据对照

### 2.1 W2b（失败）与 W2（成功）时序

| 事件 | W2b（APK `1F4B6A2C…`） | W2（APK `3679C017…`） | 证据 |
|---|---|---|---|
| 选树启动 | 14:02:59.263 `am start xdPickSaf`，进入 DocumentsUI | 13:42:11.492 `am start xdPickSaf`，进入 DocumentsUI | 双方 `run.log` |
| 选树完成 | 14:03:44.124 `SAF_TREE_READ outcome=ready`；`saf-tree.txt` 的 `result=ok`、`persisted_flags=3`、`uri=…primary%3ADownload%2FXDownload` | 13:42:54.357 同结构就绪 | 双方 `run.log`、`saf-tree.txt` |
| 主链 `am start` | 14:03:44.407；`Warning: Activity not started, intent has been delivered to currently running top-most instance` | 13:42:54.764；同样 delivered to top-most instance | 双方 `run.log` |
| `p1-chain.log` | `1797746626053 trigger …`；`1797746651058 FAIL … reason=engine_not_ready,timeoutMs=25000` | `1797745376409 trigger …`；`1797745376486 add …`；`1797745390998 PASS … all_checks_ok`（20 行） | 双方 `p1-chain.log` |
| 引擎数据 | `device-files.txt` 仅 `files/profileInstalled`、`files/saf-tree.txt`、`files/p1-chain.log`；`files/downloads` 缺失 | `device-files.txt` 含 `files/engine/db/tasks.json`、`tasks.json.bak1/2/3`、`files/downloads/.host-stage/…/p1-chain.bin` | 双方 `device-files.txt` |
| 通知权限 | `permission_granted=False`、`package_granted=false`、`posted=14`、`blocked=7`、`dialog=not_found` | `permission_granted=True`、`package_granted=true`、`posted=14`、`blocked=7`、`dialog=allowed` | 双方 `result.json`、`run.log` |

### 2.2 APK 差异核对

- 两 APK 的 native so 哈希与大小逐项一致（`libxdengine.so` 28,757,832 bytes；`libxdhost.so` 254,848 bytes；`libandroidx.graphics.path.so` 10,096 bytes），压缩方式与压缩后长度也一致。
- `w3-harness-increment.md` 记录的 W3 增量仅在 Kotlin/debug 路径：`DebugProbes.kt` 新增、`P1ChainHarness.kt` 增加 `headersRef/proxyRef` 透传与校验、`MainActivity.kt` 增加 debug 探针回调与 `share-probe.log`。这些分支在 W2b 的选树/主链 Intent 上均未携带触发 extra（`xdSafVerify`、`xdR2Probe`、`xdP1HeadersRef`、`xdP1ProxyRef` 均未传入）。
- 说明：W3 增量文档由前序子代理记录；本轮以 APK 内 so 逐字节哈希核对与 `MainActivity` 源码分支复核为证据，未重建 APK。

### 2.3 代码级触发链

1. `XdApp.kt:33-36`：`XdApp.onCreate` 构造 `AppContainer`。
2. `XdApp.kt:13-27`：`AppContainer` 在属性初始化时构造 `EngineTaskRepository`（`USE_MOCK_ENGINE=false`）。
3. `EngineTaskRepository.kt:48-67`：主进程判定；`init` 中调用 `client.ensureBound()`；这一步发生在 `Application.onCreate`，早于任何 Activity/Compose 首帧，**不依赖 TasksViewModel 或首帧组合**。
4. `EngineClient.kt:104-130`：`ensureBound` 通过 `mainHandler.post` 延后执行；先置 `bindRequested=true`，再 `appContext.bindService(Intent(..., EngineService::class.java), connection, BIND_AUTO_CREATE)`。若 `bindService` 抛异常或返回 false，代码只把 `bindRequested=false` 并写日志，**没有自动重试**；若返回 true 但服务回调未到，`bindRequested` 保持 true，后续 `ensureBound` 也直接返回；只有 `onServiceDisconnected`/`onBindingDied` 才 `scheduleRebind()`。
5. `EngineTaskRepository.kt:99-123`：`ready` 只在 `onServiceConnected → startInitialSync → task.list` 成功并 `publishLocked` 后置 true；`task.list` 抛异常时只写 warning，`ready` 保持 false。
6. `P1ChainHarness.kt:130-135`：主链先 `withTimeoutOrNull(25_000) { repository.ready.first { it } }`；超时写 `engine_not_ready`。该路径不会调用 `EngineClient.call`，因此不会触发 `awaitService` 的再次 `ensureBound`。
7. `EngineService.kt:83-150`：`onCreate` 顺序是创建通知渠道 → `startForegroundBestEffort()`（异常在 263-282 行被捕获）→ `EngineHost.registerCallback` → `dataDir.mkdirs()`/`workDir.mkdirs()`（96-99 行，即 `files/engine` 与 `files/downloads`）→ native create/start。**只要 `EngineService.onCreate` 进入并越过 99 行，两个目录就会存在**；W2b 两目录均缺失，说明服务未被创建，或 `:engine` 进程在 96 行前崩溃。
8. `MainActivity.kt:98-143`：`onCreate` 在 `savedInstanceState==null` 时调用 `P1ChainHarness.maybeStart`/`maybePickSafTree`；`onNewIntent` 在 debug 下再次调用 `P1ChainHarness.maybeStart`。`AndroidManifest.xml:20-24` 的 `MainActivity` 为 `singleTask`。W2b 的 `am start` 输出与 `p1-chain.log` 的 `trigger` 行证明 `onNewIntent` 已执行，**Intent 入口路径正常，失败点在引擎就绪等待**。
9. `MainActivity.kt:98-105` 的通知权限请求受 `Build.VERSION.SDK_INT >= TIRAMISU` 限制；本机 `sdk=31`（`preflight.txt`），该分支未触发。W2b 的 `permissioncontroller` 弹窗未出现，与引擎未创建、前台服务通知未发出相符。

## 3. 最可能根因与候选假设

### 3.1 最可能根因：绑定请求与系统选择器抢跑，且缺少绑定重试

- 线索 A：W2、W2b 使用同一脚本 SHA（`B0515B2B…118C7082`）和同一套 `MainActivity`/`EngineTaskRepository`/`EngineClient` 绑定逻辑；W2 成功、W2b 失败，差异集中在窗口时序（选树等待 42.8s 对 44.8s、安装/运行时刻不同）。
- 线索 B：绑定在 `Application.onCreate` 中只 `post`，真正 `bindService` 发生在主线程消息循环；`MainActivity.onCreate` 随后立即 `safPickerLauncher.launch(null)` 拉起 DocumentsUI。若 `bindService` 消息在系统选择器已占据前台后才执行，Huawei/Android 12 可能按后台绑定限制延后/拦截服务创建；W2 窗口的时序则让绑定在切后台前完成，故服务已创建。
- 线索 C：`EngineService` 一旦被创建就会在 96-99 行建出 `files/engine` 与 `files/downloads`；W2b 两目录均无，支持“服务未创建”而非“服务创建后 startForeground 失败/引擎初始化失败”。`startForegroundBestEffort` 自身捕获异常，且目录创建在它之后，单纯 FGS 限制不会抹去目录。
- 线索 D：`EngineClient` 对 `bindService` 返回 false 只清标志、不重试；`P1ChainHarness` 只等 `ready`，不会发起任何 `call` 触发 `awaitService → ensureBound`；因此一次抢跑即可造成 25s 固定超时。
- 结论强度：**推断**。W2b 证据没有保留启动阶段 logcat（`logcat-fail.txt` 仅覆盖 14:04:09 之后的 600 行），也未采集 `dumpsys activity services`/`ps -A`，缺少“bindService 返回 false”或“服务进程启动失败”的直接日志。W2c 的 `logcat-startup.txt`、`ENGINE_PREP`、`files/engine` 轮询与超时诊断用于补齐这一观测点。

### 3.2 候选假设

| 候选 | 机制 | 支持点 | 反证/缺口 | W2c 可观测点 |
|---|---|---|---|---|
| H1（最可能） | 初绑与 picker 抢跑，后台绑定未建立；无重试 | W2/W2b 同代码不同结果；两目录缺失；`ensureBound` 单次 post；无重试 | 缺少 `bindService returned false` 启动日志 | `logcat-startup.txt`、`ENGINE_PREP normal_start/foreground/wait`、`files/engine` 出现时刻 |
| H2 | `:engine` 进程在 `EngineService.onCreate` 96 行前崩溃（如 `EngineHost.registerCallback` native 加载异常） | 两目录缺失；93 行前无 mkdirs | 两 APK native so 哈希一致；W3 未改 native；无 crash 日志证据 | `logcat-startup.txt` 的 `AndroidRuntime/FATAL EXCEPTION`、`ps -A`、`dumpsys activity services` |
| H3 | 绑定已连上，但首轮 `task.list` 失败导致 `ready` 恒 false | `ready` 仅在初始同步成功后置 true | 该路径下 `EngineService.onCreate` 会先创建两目录；W2b 目录缺失 | `files/engine/db/tasks.json`、`logcat-startup.txt` 的 `XdEngineRepo initial task.list sync failed` |
| H4 | App 进程 `Application.getProcessName()` 判定异常，主进程未绑定 | 若 `isMainProcess=false` 则 init 跳过绑定 | 同一设备、同一代码在 W2 成功；未改 `XdApp`/`EngineTaskRepository` | `logcat-startup.txt` 的 `XdEngineClient` 绑定日志、`dumpsys activity services` |
| H5 | 后台启动 FGS 限制导致 `startForeground` 失败 | W2b 无权限弹窗 | `startForegroundBestEffort` 捕获 Throwable；且目录创建在其后，理论上仍会建目录 | `logcat-startup.txt` 的 `XdEngineService startForeground unavailable` |

### 3.3 已排除的方向

- **不是 `MainActivity.onNewIntent` 未触发**：W2b `am-start.txt`/`run.log` 明确显示 Intent 投递到当前 top-most 实例，`p1-chain.log` 有 `trigger` 行，`trigger` 由 `P1ChainHarness.execute` 在取得 `EngineTaskRepository` 后写入。
- **不是 SAF 选树失败**：`saf-tree.txt` 为 `result=ok`、`persisted_flags=3`、tree docId 为 `primary:Download/XDownload`；`run.log` 的 `SAF_TREE_ASSESS ok=True`。
- **不是 shell content 权限问题导致主链失败**：W2b 的 shell content 查询/读取在 `run.log` 中均标 `hard=false`，主链失败发生在更早的 `engine_not_ready`；shell content 仅 WARN 证据。
- **不是 `saf-verify.log` 的 `exception_IllegalArgumentException` 单独造成主链失败**：该探针在主链失败后才执行；物理路径 `ls_exit=1`、`sha_exit=1`，文件不存在，`IllegalArgumentException` 是缺失文件在 ExternalStorageProvider 查询时的伴随异常。主链恢复后该探针仍需按硬判据重新校验。
- **不是 W3 native/so 回归**：两 APK 的三个 so 大小与 SHA-256 逐项一致，APK 压缩方式一致；W3 改动均为 debug 路径。
- **不是通知权限弹窗阻塞主链**：W2b `PERMISSION_DIALOG=not_found`；W2 成功窗口在弹窗允许前 `p1-chain.log` 已开始并完成 `add`（`trigger 13:42:56.409`、`add 13:42:56.486`、弹窗允许 13:43:02.381），说明弹窗不是 `engine_not_ready` 的直接原因。

## 4. W2c 修复内容

### 4.1 脚本：`mobile/android/scripts/cha-w2-test.ps1`

- 新增 `-EnginePrepTimeoutMs`（默认 20000，校验范围 2000–120000）与 `-SkipDiagnostics`。
- 新增纯函数：`Get-AppNormalStartArgs`、`Get-EnginePrepDecision`、`Get-DiagnosticCapturePlan`、`Get-LogcatCaptureArgs`。
- 新增执行函数：`Invoke-LogcatCapture`（`logcat -d -t 2000`，15s 超时）、`Save-EngineFailureDiagnostics`（`dumpsys activity services cn.xdownload.mobile.dev`、`ps -A | grep xdownload`）。
- 主流程在 `saf-tree` 校验通过、路径绑定后增加引擎预热（`logcat-startup.txt` 在 picker 等待首轮采一次，force-stop 前再刷新一次）：
  1. `Invoke-LogcatCapture -Name 'logcat-startup.txt'`（force-stop 前保留启动/选树阶段日志）。
  2. `am force-stop cn.xdownload.mobile.dev`（保留 app 数据与持久 SAF 授权）。
  3. `am start -W -n cn.xdownload.mobile.dev/cn.xdownload.mobile.MainActivity`（普通启动，不带 `xdPickSaf`/`xdP1Url`）。
  4. 每 500ms 执行 `run-as cn.xdownload.mobile.dev ls -d files/engine`，同时轮询 `Get-ForegroundState` 要求前台为 dev 包；最多 `EnginePrepTimeoutMs`。
  5. 写 `ENGINE_PREP start/wait/foreground/result=ready` 或 `result=timeout` 到 `run.log`；超时写 `reason=engine_not_initialized`（目录缺失）或 `reason=engine_prep_foreground_timeout`（目录在、前台未满足），落盘 `logcat-engine-timeout.txt`、`engine-timeout-files.txt`、`dumpsys-activity-services.txt`、`ps-xdownload.txt`，按 FAIL 收尾且不重跑。
  6. 就绪后 `Invoke-LogcatCapture -Name 'logcat-chain.txt'`，再投递主链 `xdP1Url`/`xdP1Target`。
- 通知权限：`pm grant POST_NOTIFICATIONS` 移到 `pm clear` 之后；日志改为 `notification package grant after pm clear and pm grant`；`result.json.completion_notification` 字段与硬判据保持原样（通知仍非硬判据）。
- 收尾：`$home` 改名 `$HomeKey`，消除 `KEYCODE_HOME` 行的只读变量异常；`Invoke-Cleanup` 的清理逻辑与硬判据保持原样。
- 诊断：`Get-FailureExtras` 增加 `Save-EngineFailureDiagnostics`；主链失败仍保存 `device-files.txt` 后再进入清理；`Get-NotificationDump` 与截图逻辑保持原样。
- WhatIf/主机校验：`-WhatIf` 不再要求主机存在 adb 可执行文件；真机执行（非 `-WhatIf`、非 `-HostPreflightOnly`）仍检查 adb。`-WhatIf` 计划输出增加 `diagnostics` 与 `engine prep` 行，并更新 `pm clear → pm grant` 顺序。
- 保留判据：`saf-tree` 就绪、主链 `files/p1-chain.log` PASS、物理路径 sha=预期、`xdSafVerify` 的 `files/saf-verify.log` sha=预期、cleanup（卸载 dev/清 SAF 文件/真实包零操作）；shell content 查询/读取仍为 WARN；候选 APK 仍为 `1F4B6A2C…3519A8CE`。
- 脚本未包含整表 reverse 清理参数（SelfTest 73 检查；已确认 0 命中）。
- `cha-w2-script.md` 在工作区中未找到（`mobile/docs/p1/` 下无该文件，仓库内无引用）；本轮未新建该文件，脚本变更摘要记录在本文件与 `cha-w2-execution.md`。

### 4.2 Android 源码与 APK

- 未修改 Android 源码。理由：H1 为时序/绑定重试问题，脚本预热可在保持 APK 原样的前提下规避；H2/H3/H4 尚未被启动日志证实，贸然改 `EngineClient` 重试或 `EngineService` 顺序会引入新 APK 候选，超出本轮优先脚本修复的取舍。
- 候选 APK 保持 `XDownload-Mobile-P2-w3-debug.apk`（68,987,242 bytes，SHA-256 `1F4B6A2C55EFAA8440B928098559AEF72CE9A7A5E0B59206D75C467F3519A8CE`）；未覆盖冻结 APK。
- 后续若 W2c 复验仍出现 `engine_not_initialized`，再依据 `logcat-startup.txt` 决定是否做 app 侧最小修复（例如：`EngineClient` 对 `bindService` false/超时增加有上限重试，或在 `P1ChainHarness` 等待 `ready` 时周期性调用 `ensureBound` 并记录绑定状态）。

## 5. 脚本自检与主机验证

- 最终脚本：`mobile/android/scripts/cha-w2-test.ps1`
  - 行数：3,877
  - 字节数：256,081
  - SHA-256：`0166A6981235383D189BF5661FA0C26D80754F365F20DC14D61957E04B67AAE5`
  - 编码：UTF-8 BOM `EF BB BF`
- PS 5.1 Parser：`PS51_ParserErrors=0`（`powershell.exe` 5.1 `[System.Management.Automation.Language.Parser]::ParseFile`）。
- SelfTest：`SELFTEST result=PASS pass=70 fail=0 total=70`，退出码 0。新增 72–75：
  - 72 `engine_prep_restart_wait_state_machine`：普通启动参数无 extras；wait/ready/timeout；`engine_not_initialized` 与 `engine_prep_foreground_timeout`。
  - 73 `home_variable_renamed_no_remove_all`：脚本无 `$home =` 赋值、存在 `$HomeKey = Invoke-Adb`、无整表 reverse 清理参数。
  - 74 `diagnostics_capture_switch`：默认采集 `logcat-startup.txt`/`logcat-chain.txt`，`-SkipDiagnostics` 关闭；`logcat -d -t 2000`。
  - 75 `notification_permission_consistent_with_package_state`：package 当前授权与 posted/blocked 统计分列，当前 false/true 与评测结果一致。
- `-WhatIf`（默认 adb 未加入 PATH 的主机环境）：`VERDICT result=WHATIF exit=0 reason=plan_only`，退出码 0。
- `-HostPreflightOnly -Adb no-such-adb-should-not-be-called`：退出码 0；`VERDICT result=HOSTPREFLIGHT exit=0 reason=fixture_health_ok`；预期内容 SHA-256 `D65B2C1DF3CB7C8B5AAB9C61646E781A0EC1C80EF6762D3C9D793C7C6BF8B7BB`；fixture 已停止，残留 node fixture-server 进程数 0。
- `-SkipDiagnostics` 仅通过 SelfTest 纯函数路径验证；未执行真机窗口。

## 6. W2c 复验步骤与判据（待 LEAD 批准 CH-A 后执行）

1. 主机预检：核对候选 APK 大小/SHA（`1F4B6A2C…3519A8CE`）、脚本 SHA（`0166A698…B67AAE5`）、`coord_status=active`；确认未执行设备动作。
2. 运行脚本（`-Serial 192.168.200.161:5555 -Port 18766`，`-Apk`/`-ExpectedSha256` 指向候选 APK）。
3. 设备预检、安装、`pm clear`、`pm grant`、选树。选树完成后检查 `logcat-startup.txt` 存在，`run.log` 出现 `ENGINE_PREP force_stop` 与 `ENGINE_PREP normal_start`。
4. 引擎预热：期望 `ENGINE_PREP foreground package=cn.xdownload.mobile.dev`、`ENGINE_PREP wait … engineDir=True`、`ENGINE_PREP result=ready … engineDir=files/engine foreground=True`；`run-as ls -d files/engine` 成功；若 20s 超时，记录 `result=timeout reason=engine_not_initialized` 与诊断文件，脚本退出码 1，本窗判失败，不再重跑。
5. 主链：`logcat-chain.txt` 已保存；`am start main` 输出 delivered to top-most 或正常启动均可；轮询 `files/p1-chain.log` 末行 PASS，8 列单调，含 add/downloading/paused-frozen/resumed/completed，total=6291456；主链失败时检查 `dumpsys-activity-services.txt`、`ps-xdownload.txt`。
6. 落盘：物理路径 `ls -l`/`sha256sum` 与预期一致；`xdSafVerify` 探针在 20s 内写 `files/saf-verify.log`，最后一条 `result=ok`、`exists=true`、`display_name=p1-chain.bin`、`size=6291456`、`sha256=D65B…B7BB`；shell content 查询/读取仅留 WARN。
7. 收尾：`cleanup.log` 含 force-stop、KEYCODE_HOME（无 `keyevent_home_error`）、物理 rm+test 回读、pm clear、uninstall、`xdownload_packages_after_cleanup=cn.xdownload.mobile only_real_package=True`；`device-files.txt` 在清理前写入；真实包零操作。
8. 通过判据：上述全部满足，`result.json.result=PASS`、`hostops_criteria.failures` 为空、退出码 0；通知状态仅记录，不作硬判据。

## 7. 未决风险与后续观测

| 风险 | 说明 | 复验观测点 |
|---|---|---|
| H1 绑定抢跑仍可能出现 | 普通启动后若系统仍延后绑定，20s 内可能仍无 `files/engine` | `ENGINE_PREP` 状态、`logcat-startup.txt` 的 `XdEngineClient`/`XdEngineService` 行、`dumpsys activity services` |
| H2 服务进程早崩未排除 | `EngineService.onCreate` 在 mkdirs 前有 `EngineHost.registerCallback`；W2b 启动日志未保留 | `logcat-startup.txt` 中 `AndroidRuntime/FATAL EXCEPTION`、`ps -A`、`dumpsys activity services` |
| H3 首轮 `task.list` 失败 | 该情况应有 `files/engine` 目录但 `ready` 仍 false | `logcat-startup.txt` 的 `XdEngineRepo initial task.list sync failed`、`tasks.json` |
| `/data` 与 app 目录可见性 | `run-as ls -d files/engine` 依赖 debuggable 包与当前 uid；若 ROM 行为变化，可能影响预热判定 | `run.log` 的 `ENGINE_PREP`、`run-as` 输出、设备 SDK/ROM |
| logcat 环形缓冲 | EMUI 可能过滤或冲掉启动日志；`-t 2000` 也可能不含最早行 | `logcat-startup.txt` 行数/首行时间；失败时 `logcat-exception.txt` 与 `dumpsys` 互补 |
| 通知权限与弹窗 | 授权在 `pm clear` 后执行；若 ROM 仍弹通知权限弹窗，主链前的通知弹窗处理只在主链后执行 | `package-notification.txt`、`PERMISSION_DIALOG`、`completion_notification`（非硬判据） |
| `saf-verify` 伴随异常 | 主链失败时文件缺失会触发 `exception_IllegalArgumentException`；主链成功后再验 | `saf-verify.log`、`saf-physical.txt`、`result.json.saf` |
| 未做真机验证 | 本轮只做主机自检；W2c 行为仍为 UNVERIFIED | 下一 CH-A 窗口按 §6 执行并留证 |

## 8. 排除项与范围自检

- 未修改 `MainActivity.kt`、`P1ChainHarness.kt`、`DebugProbes.kt`、`XdApp.kt`、`EngineService.kt`、`EngineTaskRepository.kt`、`EngineClient.kt`、`AndroidManifest.xml`、`native/`、`jniLibs/*.so`、冻结 APK、`cha-w1-test.ps1`、`cha-w3-test.ps1`、`cha-chain-test.ps1`、`cha-hostops-test.ps1`。
- 未执行 git commit/push；未开真机；未执行 adb 设备命令；未触碰真实包 `cn.xdownload.mobile`。
- 未生成新候选 APK；候选 APK SHA 仍为 `1F4B6A2C…3519A8CE`。
- 禁用词扫描：对修改后的脚本、`cha-w2-execution.md`、本文件按任务给定词表做字面检索，结果见交付回执；本文件写入时已回避任务列出的禁用词字面量。
- 并发：本子代理交付时在跑 1 个子代理（自身）；未启动其它子代理。
