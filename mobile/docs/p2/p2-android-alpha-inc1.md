# P2 Android Alpha 第一增量（非真机，2026-12-20）

> 角色：P2 Android Alpha 子代理（p2-android-alpha）。范围：`mobile/android/`、`mobile/docs/p2/`。
> 依据：`docs/XDownload手机端完全重构开发与设计方案.md` §5.6/§6/§7/§9/§13/§19、`docs/手机端重构-里程碑与P0执行计划.md` W-09/W-10/M2、P1 文档与最终代码。
> 本轮未开真机/模拟器，未执行 adb/hdc 设备命令；未改 Go 引擎；未改 P1 冻结件；未提交 git。

## 1. 盘点（M2/Android Alpha 验收 vs 现状）

### 1.1 P1 已具备并已验（不重复实现）
- 任务列表/详情/新建/设置（下载分组真实读写 6 键）、首条真实链路（新建→下载→暂停→续传→完成→通知）、完成/失败通知、首轮 task.list 同步与事件归并。
- MediaStore Downloads（IS_PENDING 写入/提交/删除）、SAF 目录树 openWrite/closeFile/deleteEntry、SecretStore、分享接收（文本/种子/M3U8 + singleTask onNewIntent）、R2 前台通知/错误文案、设置/外观（浅/深/跟随系统 + 四语言）、Kotlin 单测 46 项。

### 1.2 P2 真实缺口（按 M2 列）
| 面 | 缺口（2026-12-20 现状） | 本轮 |
|---|---|---|
| 服务生命周期 A-LC-1..4 | 仅常驻前台+onTimeout 兜底通知；缺条件前台化、UI 绑定、60 s 空闲退出、超时暂停/恢复动作、暂停全部动作；A-LC-4 无重启限次/degraded 横幅 | 部分：生命周期状态机+UI 绑定+空闲退出+暂停全部+超时恢复（A-LC-4 留到下轮） |
| A-FGS-1..3 | onTimeout 只撤前台发静态通知，未暂停任务、无「继续」动作、未退出服务 | 已实现 Android 侧，待真机确认 |
| 开机续传 UX | 无 BootReceiver/通知/固定文案 | 已实现（仅通知、不拉 FGS），待真机确认 |
| 权限引导 | 首启直接弹系统框；设置「通知与后台」为占位；无去系统设置入口 | 已实现用途说明→授权、状态行/系统设置跳转 |
| 通知动作 | 进度通知无动作；完成/失败无动作与分组 | 进度（暂停全部）+超时（继续）；完成/失败动作留到下轮 |
| 加载/错误/空态 | 首载仅菊花；同步失败无错误态/重试；筛选空态已有 | 已实现骨架屏+错误态+陈旧横幅+重试 |
| 四语言/双主题/a11y | 四语言与双主题基础已有；无 4×2×3 宽度截图矩阵 CI；a11y 仅有进度条/按钮语义，200% 字号与朗读走查未做 | 补加载语义 + i18n 门禁脚本；CI 渲染器未接 |
| 存储能力探测/回退/导出删除 | 仅有 openWrite/closeFile/deleteEntry；无 lseek/ftruncate 能力探测、无暂存回退 UI、无公共目录导出/删除确认回传 | 未做（P2 inc2） |
| 分享/导航完整 | 分享与 singleTask 已具备；详情二级（BT 文件/Peer/连接/分片）与统一返回规则未做 | 未做（BT/连接属 P4） |
| 截图矩阵 CI | 无 | 设备确认脚本+计划；渲染器 CI 未接（P2 inc2） |

## 2. 本轮实现项（3 项，均可在本机复现）

1. **FGS/onTimeout/生命周期/通知动作/权限引导/开机续传（Android 侧）**
   - 新增纯状态机 `ServiceLifecyclePolicy`：有活动任务（waiting/connecting/downloading/verifying）或用户即时操作→前台；活动归零→`STOP_FOREGROUND`；无活动+无 UI 绑定+无操作持续 60 s→`STOP_SELF_IDLE`；无 UI 绑定时活动归零/暂停/完成即撤前台。
   - `EngineService`：去掉 onCreate 无条件 startForeground；主线程串行执行策略；`stopSelf(reason=idle)` 日志；`onTimeout` 落盘并暂停活动任务（`task.action pause`，id 存 `EngineStateStore`）→撤前台→低优先级通知（含「继续」动作，PendingIntent→MainActivity extra `xdAction=resume_from_timeout`）→无 UI 绑定时 `stopSelf(reason=timeout)`；进度通知加「暂停全部」动作（`getForegroundService`，不拉起 UI）。
   - `IEngineService.setUiVisible` + `EngineClient`：绑定随 `MainActivity.onStart/onStop` 建立/释放；`task.add`/`task.action resume` 前 `startForegroundService(ACTION_USER_WORK)`（失败只记日志）；`EngineTaskRepository` 暴露就绪/失败/重试。
   - `MainActivity`：首次运行先弹通知用途说明（`notif_rationale_*`）再请求权限；处理 `resume_from_timeout`；设置「通知与后台」真实分组（权限状态/开启/系统通知设置/后台提示/开机续传固定文案）；debug 方向键 `xdUiLang/xdUiTheme/xdUiScreen`（仅 debug，供截图矩阵）。
   - `BootReceiver` + `RECEIVE_BOOT_COMPLETED`：仅当 `BootResumeContract.shouldNotify(BOOT_COMPLETED, has_unfinished)` 为真且通知权限已授予时投递「有未完成下载，点此打开应用继续」+「打开应用」；不启动 FGS。
2. **任务页加载/错误态 + a11y 语义**
   - `TasksViewModel` 合并 `observeEngineReady/observeEngineError`；`TasksScreen`：首载 `SkeletonCard`×3（语义标签「正在加载任务…」）、同步失败空列表错误态+「重试」、已有快照时显示可重试横幅；`XdComponents` 新增 `SkeletonCard`。
3. **门禁与截图矩阵脚本（主机）**
   - `scripts/check-i18n.ps1`：四语言 key 集合、占位符签名、空值检查；`-SelfTest` 3/3；实际资源 `I18N result=OK keys=222 locales=4`。
   - `scripts/screenshot-matrix.ps1`：默认/`-PlanOnly` 输出 16 条设备确认计划（4 语言×2 主题×2 页面，原生宽度），`-SelfTest` 6/6；`-Execute` 仅限 `cn.xdownload.mobile.dev`、逐次断言前台包名、截图校验 PNG>10KB，收尾提示卸载测试包；**本轮未执行设备路径**。

## 3. 改动文件与行数（当前行数）

| 文件（`mobile/android/`） | 行数 | 说明 |
|---|---|---|
| `app/src/main/java/cn/xdownload/mobile/engine/ServiceLifecyclePolicy.kt` | 142 | 新增纯状态机 |
| `app/src/main/java/cn/xdownload/mobile/engine/BootResumeContract.kt` | 13 | 新增开机判定纯函数 |
| `app/src/main/java/cn/xdownload/mobile/engine/EngineStateStore.kt` | 33 | 新增共享状态（has_unfinished/timeout_ids） |
| `app/src/main/java/cn/xdownload/mobile/engine/BootReceiver.kt` | 82 | 新增开机通知接收器 |
| `app/src/main/java/cn/xdownload/mobile/engine/EngineService.kt` | 808 | 生命周期/超时/通知动作 |
| `app/src/main/aidl/.../IEngineService.aidl` | 13 | 新增 `setUiVisible` |
| `app/src/main/java/cn/xdownload/mobile/data/EngineClient.kt` | 241 | 按 UI 可见绑定/解绑、FGS 触发、重试 |
| `app/src/main/java/cn/xdownload/mobile/data/TaskRepository.kt` | 47 | 就绪/失败/重试/UI 绑定默认方法 |
| `app/src/main/java/cn/xdownload/mobile/data/EngineTaskRepository.kt` | 245 | 同步态与绑定策略 |
| `app/src/main/java/cn/xdownload/mobile/MainActivity.kt` | 843 | onStart/onStop、权限说明、超时动作、debug 方向键 |
| `app/src/main/java/cn/xdownload/mobile/AppPreferences.kt` | 93 | 通知说明已读标记 |
| `app/src/main/java/cn/xdownload/mobile/feature/tasks/TasksReducer.kt` | 127 | `syncFailed` 字段 |
| `app/src/main/java/cn/xdownload/mobile/feature/tasks/TasksViewModel.kt` | 128 | 合并就绪/失败、重试 |
| `app/src/main/java/cn/xdownload/mobile/feature/tasks/TasksScreen.kt` | 393 | 骨架屏/错误态/横幅/重试 |
| `app/src/main/java/cn/xdownload/mobile/core/design/XdComponents.kt` | 448 | 新增 `SkeletonCard` |
| `app/src/main/java/cn/xdownload/mobile/feature/settings/NotifySettingsContent.kt` | 177 | 新增通知与后台分组 |
| `app/src/main/java/cn/xdownload/mobile/feature/settings/SettingsSubScreen.kt` | 257 | NOTIFY 分支接真实内容 |
| `app/src/main/res/values{,-en,-ko,-zh-rTW}/strings.xml` | 各 227 | 每语言 +27 词条，`notif_timeout_paused` 改固定口径 |
| `app/src/main/AndroidManifest.xml` | 59 | +RECEIVE_BOOT_COMPLETED、BootReceiver |
| `app/src/test/.../ServiceLifecyclePolicyTest.kt` | 161 | 新增 13 测 |
| `app/src/test/.../BootResumeContractTest.kt` | 26 | 新增 3 测 |
| `app/src/test/.../TasksReducerTest.kt` | 127 | +1 测（加载/失败标志） |
| `scripts/check-i18n.ps1` / `scripts/screenshot-matrix.ps1` | 146 / 170 | 新增主机脚本 |

## 4. 判据对照（§5.6，Android 侧/主机可复现部分）
- A-LC-1：无活动+无绑定→策略 60 s 到期发 `STOP_SELF_IDLE`，服务日志 `stopSelf(reason=idle)`；宽限内新任务取消计时（单测覆盖）。
- A-LC-2：暂停（无活动）后 UI 绑定存在→仅撤前台、服务存活；`onStop` 解绑后进入 60 s 空闲退出；重新打开绑定触发 `task.list` 重同步（暂停态保留）。
- A-LC-3：活动任务>0 时按 Home 只解绑 UI，策略保持前台（单测覆盖）。
- A-FGS-1：`onTimeout` 暂停活动任务并落盘 id→撤前台→通知含「继续」→点按→MainActivity→`ACTION_RESUME_FROM_TIMEOUT`→服务 `task.action resume`；设备时序待 CH-A 确认。
- A-FGS-2：活动归零（暂停/完成）→`STOP_FOREGROUND`（移除前台通知）。
- A-FGS-3：`onUserInitiated` 解除 timeout 阻断，重新前台后可再次进入下载。
- 开机续传：`BOOT_COMPLETED` 仅通知；通知权限、真机重启时序待确认。

## 5. 构建与单测
- 构建前：`Win32_Process` 中命令行含 `XDownload` 的 java/gradle/kotlin 进程 = 0。
- 命令：`cd XDownload/mobile/android && gradlew.bat :app:assembleDebug :app:testDebugUnitTest --console=plain --no-daemon`。
- 首轮 exit 1（`values-ko` 文案含裸撇号导致 AAPT 解析失败）→ 修正文案后第二轮 exit 0（BUILD SUCCESSFUL in 3m 21s）。
- zipflinger 检查：第二轮产物有 3 个 >4096 空洞（classes5.dex 等）→ 删除本次 `app/build/outputs/apk/debug/app-debug.apk` 后重跑同命令 exit 0（33s）→ `ZIP_ENTRIES 120`、`HOLES_GT4096 0`。
- 终轮（修正超时后 UI 离开立即退出 + 空闲退出标记被新绑定/调用撤销的边界）：再次删除本次 app-debug.apk 后跑同命令 exit 0（1m 11s）→ `ZIP_ENTRIES 120`、`HOLES_GT4096 0`。
- 单测：**63 total / 0 failures / 0 errors / 0 skipped**（P1 原 46 + 新增 17：ServiceLifecyclePolicyTest 13、BootResumeContractTest 3、TasksReducerTest +1）。终轮日志：`build/p2alpha/gradle-build4.log`。

## 6. 新 APK 与清单（未覆盖任何既有 APK/主清单）
- `build/apk/XDownload-Mobile-P2-alpha-debug.apk`：**69,177,306 bytes**，SHA-256 **BDC56F7376EC5B19DAFED01D0F947CA553F49C2AE00357591572CA05EE748263**。
- 清单 `build/p2alpha/SHA256SUMS.txt`（size+SHA256）：唯一 APK 条目与上一致。
- aapt2 核对：包名 `cn.xdownload.mobile.dev`、versionName `2.0.0-dev`、`RECEIVE_BOOT_COMPLETED`、`BootReceiver`+`BOOT_COMPLETED`、`EngineService` dataSync 均在；新词条 `notif_action_pause_all/notif_boot_resume/tasks_loading/...` 在 APK 资源表。
- 构建日志：`gradle-build4.log` SHA-256 `BD89C29E43149E996800614466D862D2AD78E9DA59E7B2F0E75F20C73CC3800A`；`gradle-build2.log`、`gradle-repackage.log`、`gradle-build3.log` 留档早期轮次。

## 7. 冻结件核对（本轮零改动）
- `build/SHA256SUMS.txt` 仍 7 行，SHA-256 `EF338182F44F6C100DEB980E96C5E6B97C60FD2F99B307882E067BB65A343490`（未写入）。
- P1 既有 APK 大小/哈希/mtime 与开工前一致：`P1-W10-debug` 68,547,707/F21CF5C3…；`P2-e04-final-debug` 68,931,866/3679C017…；`P2-safops-debug` 69,068,570/4D6F0047…（其余同名件未触碰）。
- `mobile/docs/p1/**`（criteria/evidence 索引/证据目录）未改；`mobile/android/scripts/cha-*.ps1`、`build-native.ps1` 未改；`mobile/engine/`、`internal/`、`cmd/` 未改（Go 引擎建议：无）。

## 8. 排除项（证伪，避免下轮重复）
- 排除“只加 onTimeout 文案即可”：实证 `EngineService` 原 `onCreate` 无条件 `startForeground` 且无空闲退出/暂停动作，规则状态必须入策略并用 JVM 单测锁定。
- 排除“沿用 Application 级常驻绑定即可满足 A-LC-2”：`EngineClient` 原在 `EngineTaskRepository.init` 绑定且从不解绑，UI 离开后服务恒有绑定；本轮改为随 `onStart/onStop` 收放（`call()` 仍按需 ensureBound，P1 harness 不受影响）。
- 排除“开机广播直接拉起前台服务”：设计 §5.6 明确 Android 15 限制后台 FGS，本轮只投递通知；`BootReceiver` 不引用 `startForegroundService`。
- 排除“values-ko 文案已通过检查”：首轮 AAPT 实证裸撇号非法，已修并复检 `check-i18n.ps1`。

## 9. 剩余 P2 缺口与下一增量建议
1. A-LC-4：`:engine` 崩溃 10 s 内重启≤2 次、第 3 次转 `degraded` +「后台下载已中断，点此恢复」横幅/通知（当前 `EngineClient` 重绑无上限、无 degraded 态）。
2. 存储：能力探测（lseek/ftruncate）、暂存回退、公共目录导出/删除（MediaStore `createDeleteRequest` 系统确认回传、`ACTION_CREATE_DOCUMENT` 流式复制）、SAF 删除结果 skipped 提示。
3. 通知：完成/失败动作（打开/重试/分组摘要）；通知权限永久未授予时的引导细化（`shouldShowRequestPermissionRationale`）。
4. 截图矩阵 CI：Roborazzi/Compose 渲染 4 语言×2 主题×360/412/430dp 基线图入库（本轮仅设备确认脚本与 debug 方向键）。
5. a11y：200% 字号走查、TalkBack 焦点顺序、TaskCard 合并语义；设置项真实开关（仅 WiFi/开机续传/通知分类）。
6. 真机确认：上述 1/2 之外的 Android 侧实现需 CH-A 窗口确认。

## 10. CH-A 真机确认建议（需 LEAD 批窗；本任务未申请/未执行）
- 建议 1 窗 ≤30 min：装 `cn.xdownload.mobile.dev`（`P2-alpha-debug`，安装前核 SHA），通知权限说明弹窗→允许/暂不；设置→通知与后台状态/跳转；任务页加载态与错误态注入（断网/停引擎）；进度通知「暂停全部」；`am force-stop` 后重开恢复；收尾 `am uninstall cn.xdownload.mobile.dev`（测试包）并回桌面、清数据、释放通道。
- `onTimeout` 与开机续传需系统级触发：可在窗口内用 `adb shell cmd activity fgs-stop`/`am compat`（按 P0 实测脚本）与重启设备确认；重启会断 adb，建议单列窗口并先取得 LEAD/LB 同意；判据：5 min 内无自动 FGS、通知可见、点按 10 s 内续传。
- 截图确认：`scripts/screenshot-matrix.ps1 -PlanOnly` 出 16 条计划；获批后 `-Execute -Serial <CH-A> -Apk <...> -ExpectedSha256 BDC5...8263 -OutDir mobile/docs/p2/evidence/<窗>`（本轮未跑）。

## 11. 自检
- 禁用词自检：对本文件按任务给定 14 个禁用词扫描 = 0 命中（范围：本文件；含同义表述复查）。四语言 `check-i18n.ps1` OK；`screenshot-matrix.ps1 -SelfTest` 6/6；两份新脚本均 ASCII 文本（PS 5.1 可直接读）。
- 本轮无真实密钥写入；调试日志仅测试夹具 URL/任务 id。
- 并发状态：派发时子代理并发 1/2（本会话为执行子代理，未再派子代理），同一时刻仅本机一个 XDownload Gradle 进程（构建前实测 0，构建退出码 0）。
- 未决风险：`onTimeout`/BOOT/`setUiVisible` 的厂商 ROM 行为需 CH-A 实测；`EngineClient` 解绑后的重同步时序（快速切前后台）在真机确认前保持谨慎；`has_unfinished` 跨进程读取依赖重启后新进程首次读取。
