# P2 Android 收口第一增量（非真机，2026-12-20）

> 角色：p2-android-close（执行子代理）。范围：`mobile/android/app/**`、`mobile/version.json`、新增 `mobile/android/scripts/check-version.ps1`、`mobile/docs/p2/**`。
> 依据：`XDownload/AGENTS.md`、`docs/手机端重构-P2-P6执行计划.md`（含 LEAD 2026-12-20 21:02 五问裁定）、`docs/手机端重构-里程碑与P0执行计划.md`（W-09/W-10、M2/M3）、`p2-android-alpha-inc1.md`、主方案 §5.6/§15.1。
> 本轮未开真机/模拟器、未执行 adb/hdc、未改 Go 引擎与契约 schema v1、未提交 git；timebox 内交付 A-LC-4、单一版本源、通知权限永久未授予引导、TaskCard 合并语义 4 项。

## 1. 盘点对照（P2 缺口 vs 本轮）
| P2 面 | 开工前缺口 | 本轮结果 |
|---|---|---|
| A-LC-4 崩溃重启 | `EngineClient` 重绑无上限；无 degraded 态/横幅/通知 | 已实现策略、接线、横幅、通知、用户恢复；真机时序待 CH-A |
| 单一版本源 | `app/build.gradle.kts` 手写 `2.0.0-dev`/`2000000` | `mobile/version.json` + Gradle 读取/校验 + 回读脚本；tokens/locales 源留后 |
| 通知权限 | 永久未授予仍重复弹系统授权框 | 永久未授予或 Android 13 以下 → 系统通知设置引导；摘要/按钮同步 |
| a11y | TaskCard 子节点逐个聚焦、进度条重复朗读 | 整卡合并为一个 Button 语义节点；菜单独立节点保留 |
| 其余 P2 | 见 §9 | 未铺开，逐项留清单 |

## 2. 实现项
### 2.1 A-LC-4（`:engine` 绑定/进程崩溃重启策略）
- 新增 `engine/EngineRestartPolicy.kt`（纯状态机）：10 s 窗口内最多 2 次自动重绑（`REBIND`，延迟 500 ms）；窗口内第 3 次失联 → `DEGRADED`（不再自动重绑）；已 degraded 的后续失联返回 `IGNORE_DEGRADED`；`onHealthy`（首轮 `task.list` 同步成功）清零计数并退出 degraded；`onUserRecovery` 清零计数并允许重绑。
- `data/EngineClient.kt`：`onServiceDisconnected`/`onBindingDied`/`onNullBinding`/`bindService=false` 统一进入 `handleBindingLost`（去重：无有效绑定/重复回调忽略）；`bindRequested`/`uiVisible` 逻辑保留；degraded 时 `ensureBoundInternal` 不自动重绑、在途等待者以 `E_STATE` 失败；新增 `isDegraded()`、`recentRestartCount()`、`markHealthy()`、`recoverFromDegraded()`；`Listener` 增加 `onEngineRestartScheduled/onEngineDegraded/onEngineHealthy` 默认方法。
- 新增 `engine/EngineDegradedNotifier.kt`：在 `xd_engine` 渠道投递「后台下载已中断，点此恢复」通知（ID `0x58440004`），点击进入 MainActivity 携带 `xdAction=recover_engine`；通知权限未授予时只记日志（横幅仍由状态驱动）。
- `data/EngineTaskRepository.kt`：`observeEngineDegraded()` 暴露 `StateFlow<Boolean>`；首轮同步成功调 `client.markHealthy()`；`recoverEngine()` 重置并重绑；`retryConnect()` 在 degraded 时走恢复路径。
- `feature/tasks/{TasksReducer,TasksViewModel,TasksScreen}.kt`：`TasksUiState.engineDegraded`；顶部 error 色横幅「后台下载已中断，点此恢复」+「恢复」按钮；`MainActivity` 传 `onRecoverEngine` 并处理 `recover_engine`（调 `recoverEngine()` + `startForegroundService(ACTION_USER_WORK)` 恢复前台工作）。
- `engine/EngineService.kt`：新增 `ACTION_RECOVER_ENGINE` 常量；进程重建后 `onCreate` → `engine.start` → `seedTaskSnapsFromList` → 既有 `ServiceLifecyclePolicy` 在活动任务存在时 `START_FOREGROUND`，从而自动重绑后恢复前台/下载。
- 4 语言各 +4 词条：`tasks_engine_degraded_banner`、`tasks_engine_degraded_action`、`notif_engine_degraded`、`settings_notif_permission_blocked`。

### 2.2 单一版本源 `mobile/version.json` + 构建回读
- 字段：`schemaVersion=1`；`product=XDownload Mobile`；`stage=internal-alpha`；`releaseStatus=internal-candidate`；`candidate=0.2.2`（LEAD 裁定的内部阶段候选）；`app=2.0.0`；`versionName=2.0.0-dev`（内部 dev 标识）；`versionCode=2000000`；`formalVersion=2.0.0`（仅作 W-17 定版参照）；`engine=1.4.x`（说明性字段，不作 so 构建依据）；`publicRelease=false`（未写公共 latest/OTA/渠道）。
- `app/build.gradle.kts`：构建期用 `JsonSlurper` 读取 `../version.json`，校验必填字段、semver、`versionCode>0`、`versionName` 等于 `app` 或以 `app-` 开头；`defaultConfig.versionName/versionCode` 与 `BuildConfig.BUILD_VERSION_{APP,STAGE,CANDIDATE,FORMAL}` 均取自该文件。
- 新增 `scripts/check-version.ps1`：校验 version.json（含 internal-candidate 不得 `publicRelease=true`）；`-Apk` 用 aapt2 dump badging 回读包名/versionName/versionCode 并比对；`-SelfTest` 4/4。

### 2.3 通知权限永久未授予引导 + a11y
- 新增 `NotifPermissionPolicy.kt`：`granted→GRANTED`；`sdk<33→OPEN_SYSTEM_SETTINGS`；`!requestedBefore || shouldShowRationale→REQUEST`；否则 `OPEN_SYSTEM_SETTINGS`（永久未授予）。
- `AppPreferences` 增加 `isNotifPermissionRequested/setNotifPermissionRequested`；MainActivity 首次说明点「允许」时落标记；`NotifySettingsContent` 按策略决定弹系统授权框或跳系统通知设置，永久未授予时摘要用 `settings_notif_permission_blocked`、按钮改「去设置」；返回前台 `ON_RESUME` 刷新授权状态。
- `core/design/TaskCard.kt`：卡片 `semantics(mergeDescendants=true)` + `combinedClickable(role=Role.Button)`；进度条移除重复 `contentDescription`（百分比文本已并入合并节点）；右上「更多」IconButton 为独立点击节点。

## 3. A-LC-4 判据对照（主方案 §5.6）
| 判据 | 实现/证据 | 状态 |
|---|---|---|
| 10 s 内自动重启 ≤2 次 | `EngineRestartPolicy`：第 1/2 次失联返回 `REBIND`（attempt=1/2，delay=500 ms）；单测 `firstTwoLossesRebind...`、`windowExpiry...` | JVM 单测 PASS |
| 第 3 次转 degraded、不再重绑 | 第 3 次窗口内失联返回 `DEGRADED`，`degraded=true`；`ensureBoundInternal` 在 degraded 时直接返回；`IGNORE_DEGRADED` 单测 | JVM 单测 PASS |
| degraded 横幅/通知 | `TasksScreen` 横幅 + `EngineDegradedNotifier` 通知（文案「后台下载已中断，点此恢复」）；资源键已在 APK 资源表 | 代码/APK 静态 PASS，界面待 CH-A |
| 点按恢复（重置计数/重绑/续传） | 横幅按钮 → `ViewModel.recoverEngine` → `EngineClient.recoverFromDegraded`（`onUserRecovery` 清零）→ `ensureBound`；通知 → MainActivity `recover_engine` → 同上 + `ACTION_USER_WORK`；服务重建 `engine.start` 续传 | 单测 + 静态 PASS，设备时序待 CH-A |
| 成功后计数重置 | 仅首轮 `task.list` 同步成功时 `client.markHealthy()` 清零（绑定成功本身不清零，防崩溃循环误判）；`onHealthy` 单测 | JVM 单测 PASS |

## 4. 单测与主机检查
- 单测：**78 total / 0 failures / 0 errors / 0 skipped**（P1 原 46 + alpha inc1 17 = 63；本轮 +15：`EngineRestartPolicyTest` 8、`NotifPermissionPolicyTest` 6、`TasksReducerTest` +1）。证据：`app/build/test-results/testDebugUnitTest/TEST-*.xml`。
- `check-i18n.ps1`：`I18N result=OK keys=226 locales=4`（新增 4 键 ×4 语言，占位符一致）。
- `check-version.ps1 -SelfTest`：`SELFTEST result=PASS pass=4 fail=0 total=4`；默认：`VERSION result=OK versionName=2.0.0-dev versionCode=2000000 app=2.0.0 formal=2.0.0 candidate=0.2.2 stage=internal-alpha publicRelease=False`。

## 5. 构建与产物
- 构建前后 `Win32_Process` 中命令行含 `XDownload` 的 java/gradle/kotlin 进程 = **0**；本轮仅一个 Gradle 进程。
- 命令：`cd XDownload/mobile/android && gradlew.bat :app:assembleDebug :app:testDebugUnitTest --console=plain --no-daemon`。
- 首轮 exit 0（`BUILD SUCCESSFUL in 2m 29s`，日志 `build/p2close/gradle-build1.log`，SHA-256 `47879EB612702F211E1786E87BA586F2EF5A3C0C52DBA0C91FA4C11BA9654D37`，12,862 B）。
- zip 检查：首轮 `ZIP_ENTRIES 120`、`HOLES_GT4096 3`（`classes5.dex` 69938、`libandroidx.graphics.path.so` 226050、`DebugProbesKt.bin` 217739）→ 仅删除本次 `app/build/outputs/apk/debug/app-debug.apk` 后重跑同命令 exit 0（`BUILD SUCCESSFUL in 26s`，日志 `build/p2close/gradle-repackage.log`，SHA-256 `0D3E9E7C4597E72F252C7BA280B610CF5D8E7A03651112532FD492E8C0EC4C1E`，12,384 B）→ `ZIP_ENTRIES 120`、`HOLES_GT4096 0 []`。
- 新 APK（另存，未覆盖任何既有 APK）：`build/apk/XDownload-Mobile-P2-close-debug.apk`，**69,211,266 bytes**，SHA-256 **5A32A16730CCE0365C6FAFBA44DD2E877CD19347A5D0D0288DD137C81AC1A562**，mtime 2026-12-20T21:22:13+08:00。
- 新清单 `build/p2close/SHA256SUMS.txt`（189 B，SHA-256 `32CC5E92762AA89AB3CBF189235F7A11B8A69A7F540B908D260818803FF4C434`）：`5A32A167…A562  build/apk/XDownload-Mobile-P2-close-debug.apk  size=69211266`。

## 6. aapt2 回读（新 APK）
- `APK-VERSION result=OK package=cn.xdownload.mobile.dev versionName=2.0.0-dev versionCode=2000000 aapt2=B:\dev\android-sdk\build-tools\36.0.0\aapt2.exe`。
- badging：`package: name='cn.xdownload.mobile.dev' versionCode='2000000' versionName='2.0.0-dev' compileSdkVersion='35'`；`minSdkVersion=29`、`targetSdkVersion=35`；native-code `arm64-v8a`。
- 权限：`INTERNET`、`ACCESS_NETWORK_STATE`、`WAKE_LOCK`、`POST_NOTIFICATIONS`、`FOREGROUND_SERVICE`、`FOREGROUND_SERVICE_DATA_SYNC`、`RECEIVE_BOOT_COMPLETED`（另含 androidx 动态 receiver 内部权限）。
- 组件：`MainActivity`（exported=true，MAIN/LAUNCHER + SEND）；`EngineService`（exported=false，process=` :engine`，foregroundServiceType=dataSync 0x1）；`BootReceiver`（exported=false，BOOT_COMPLETED）；`PreviewActivity`/`ProfileInstallReceiver` 来自工具依赖（与既有包一致）。
- 新词条资源键均在 APK 资源表：`notif_engine_degraded`、`settings_notif_permission_blocked`、`tasks_engine_degraded_action`、`tasks_engine_degraded_banner`。
- 生成的 `BuildConfig.java` 回读：`VERSION_CODE=2000000`、`VERSION_NAME="2.0.0-dev"`、`BUILD_VERSION_APP="2.0.0"`、`BUILD_VERSION_CANDIDATE="0.2.2"`、`BUILD_VERSION_FORMAL="2.0.0"`、`BUILD_VERSION_STAGE="internal-alpha"`。

## 7. 冻结核对（本轮未修改）
- `mobile/android/build/SHA256SUMS.txt`：仍 7 行，SHA-256 `EF338182F44F6C100DEB980E96C5E6B97C60FD2F99B307882E067BB65A343490`。
- 既有 APK：`P2-alpha` 69,177,306 / `BDC56F73…8263`；`P2-safops` 69,068,570 / `4D6F0047…D4D3`；`P2-e04-final` 68,931,866 / `3679C017…8DCD`；`P2-e04ui-legacy-fix` 69,013,246 / `FFAE2F8D…58AA`（均与开工前一致）；`build/p2alpha/SHA256SUMS.txt` SHA-256 `BC2F2E96…FDE2`。
- 本子代理本轮未写入 `mobile/docs/p1/**`、`mobile/contracts/**`、既有 `mobile/android/scripts/cha-*.ps1`、`build-native.ps1`、Go 引擎；本轮新增文件：`mobile/version.json`、`scripts/check-version.ps1`、`EngineRestartPolicy.kt`、`EngineDegradedNotifier.kt`、`NotifPermissionPolicy.kt`、2 个测试文件、本文件、新 APK/清单/日志。
- **并发观察（非本轮产物）**：21:16–21:23 另一会话（s01-nolisten）新增 `mobile/docs/p1/evidence/cha-s01-nolisten-20261220-2116/` 并更新 `s01-nolisten-prep.md`、`s01-nolisten-window-execution.md`、`scripts/cha-s01-nolisten-test.ps1`；本子代理未执行 adb/hdc、未触碰上述文件，P1 证据区最终冻结态由父级/LEAD 归口核对。

## 8. 排除项（证伪）
- 排除「`onServiceConnected` 即重置重启计数」：服务连上后立刻崩溃会无限重绑；改为仅首轮 `task.list` 同步成功调 `markHealthy()` 重置，绑定成功不重置。
- 排除「degraded 期间 `ensureBound()` 仍自动重绑」：策略在 `ensureBoundInternal` 首行短路，只有 `recoverFromDegraded()`/`onHealthy` 解除。
- 排除「`onServiceDisconnected`+`onBindingDied` 双计一次崩溃」：失联处理要求存在有效 service 或 bindRequested，重复回调忽略。
- 排除「只改版本号文案即可满足单源」：Gradle 配置期实际解析并校验 `mobile/version.json`，`BuildConfig` 与 APK badging 均已回读一致。

## 9. 剩余 P2 清单（下一棒）
1. P2-5 剩余：`mobile/contracts/tokens.json`、`locales/{zh-CN,zh-TW,en,ko}.json` 与 codegen `--check` 扩展（本轮只落 version.json）。
2. 通知：完成/失败通知动作（打开/重试）与分组摘要；通知分类开关。
3. 存储：lseek/ftruncate 能力探测、暂存回退 UI、公共目录导出/删除系统确认回传、SAF 删除 skipped 提示。
4. 截图矩阵 CI：Roborazzi/Compose 4 语言 ×2 主题 × 360/412/430dp 基线图入库（沿用需 CH-A 的设备确认脚本）。
5. a11y：200% 字号走查、TalkBack 焦点顺序走查、Skeleton 细节；i18n 长文案长度门禁脚本。
6. 设置项真实开关（仅 WiFi/开机续传/通知分类）；W-08 CI 串联（另代理）。

## 10. 下一棒建议与 CH-A 确认建议
- 下一棒优先：tokens/locales 源 + i18n 长度门禁脚本（纯主机可测）→ 通知完成/失败动作 + 存储能力探测；A-LC-4 真机时序确认单列执行单。
- CH-A 建议 1 窗 ≤30 min（仅建议，本轮未申请/未执行）：装 `cn.xdownload.mobile.dev`（先核 SHA `5A32A167…A562`）→ 新建下载 → 记录 `:engine` pid，短时连续杀进程 ≤3 次：前两次 10 s 内自动重绑并恢复前台/下载；第 3 次出现通知 + 任务页横幅；点通知/横幅后恢复并续传 → 通知权限选「永久不再询问」后设置页显示「去设置」并跳系统通知设置 → TalkBack 检查 TaskCard 整卡朗读、菜单独立聚焦 → 收尾 `adb uninstall cn.xdownload.mobile.dev`（测试专用包必须卸载）、回桌面、释放 CH-A。S-01 no-listen 与 H-04 D1/D2 仍按计划在下一可行窗补证。

## 11. 并发与未决风险
- 并发：开工/构建前/构建后 XDownload Android 构建进程均为 0；本会话为执行子代理，未再派子代理（在跑 1 / 并发上限 2；本机仅 1 个 Gradle 进程）。构建期间另有 s01-nolisten 会话做真机只读取证/脚本更新（21:16–21:23，无 Gradle 构建）。
- 风险 1：A-LC-4 计数驻留主进程 `EngineClient`；主进程同时死亡后计数清零（`EngineService` 未落盘重启窗口，`onStartCommand` 仍 `START_NOT_STICKY`）；需下一增量评估持久化重启窗口与后台进程被杀检测。
- 风险 2：UI 隐藏时 `EngineClient` 已解绑，`:engine` 在后台崩溃的检测依赖系统重启服务/下次绑定；本轮已按「绑定失联」实现限次重绑，真机需验证后台形态。
- 风险 3：通知权限未授予时 degraded 仅体现为 App 内横幅；`recover_engine` 冷启时序（`onCreate` 处理 extra 后再 `onStart` 绑定）与 `ACTION_USER_WORK` 前台启动限制需 CH-A 确认。
