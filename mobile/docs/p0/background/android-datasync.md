# W-04 Android dataSync 后台策略（主机侧预研 + 真机探测单 · 2026-12-19）

> 范围：仅补 SDK 层事实与真机探测单；现有 `android-shell` 代码缺口沿用 `docs/手机端重构-P0证据-签名与数据基线-20261219.md` D 节（不重复调研）。
> 本轮零真机操作、未运行 `android-shell`、生产代码零改动。所有数值/行为未实测前一律标 **待真机实测**，不冒充实测值。

## 1. 本机 SDK 与 javap 证据

- SDK：`B:\dev\android-sdk\platforms\android-35\android.jar`（platform 35）；sources：`B:\dev\android-sdk\sources\android-35\`；`javap`：`C:\Users\ZhenAn\Java\jdk1.8.0_392\bin\javap.exe`。
- 既有壳基线（仅引用，未改）：`android-shell/app/build.gradle.kts:15-20` 为 `compileSdk=35 / minSdk=26 / targetSdk=34`；`AndroidManifest.xml:10-11,87-91` 已声明 `FOREGROUND_SERVICE`、`FOREGROUND_SERVICE_DATA_SYNC` 与 `dataSync` 服务；`DownloadForegroundService` 未覆写 `onTimeout`（P0 证据 D.1/D.2）。**targetSdk 34 不触发 Android 15 的 dataSync 超时新规**（该新规仅对 targetSdk 35+ 生效，见 §3）；验证新规需用 targetSdk 35 的 probe 包。

### 1.1 javap 命令与输出摘要

| # | 命令 | 输出摘要（原文关键行） |
|---|---|---|
| J1 | `javap -classpath B:\dev\android-sdk\platforms\android-35\android.jar android.app.Service` | `public void onTimeout(int);`、**`public void onTimeout(int, int);`**、`public final void startForeground(int, android.app.Notification, int);`、`public final void stopForeground(int);` 均存在 |
| J2 | `javap -classpath B:\dev\android-sdk\platforms\android-35\android.jar -constants android.content.pm.ServiceInfo` | **`FOREGROUND_SERVICE_TYPE_DATA_SYNC = 1;`**、`FOREGROUND_SERVICE_TYPE_SHORT_SERVICE = 2048;`、`FOREGROUND_SERVICE_TYPE_SPECIAL_USE = 1073741824;`、`FOREGROUND_SERVICE_TYPE_MANIFEST = -1;` |
| J3 | `javap -classpath B:\dev\android-sdk\platforms\android-35\android.jar -constants "android.Manifest$permission"` | **`FOREGROUND_SERVICE_DATA_SYNC = "android.permission.FOREGROUND_SERVICE_DATA_SYNC";`**、`FOREGROUND_SERVICE = "android.permission.FOREGROUND_SERVICE";`、`POST_NOTIFICATIONS = "android.permission.POST_NOTIFICATIONS";`、`RECEIVE_BOOT_COMPLETED = "android.permission.RECEIVE_BOOT_COMPLETED";` |
| J4 | `javap -classpath B:\dev\android-sdk\platforms\android-35\android.jar -constants "android.os.Build$VERSION_CODES"` | `Q = 29;`、`R = 30;`、`TIRAMISU = 33;`、`UPSIDE_DOWN_CAKE = 34;`、**`VANILLA_ICE_CREAM = 35;`** |
| J5 | `javap -classpath B:\dev\android-sdk\platforms\android-35\android.jar android.content.pm.ServiceInfo`（无 `-constants`） | 类可见 `FOREGROUND_SERVICE_TYPE_*` 常量；`ServiceInfo` 为 `android.content.pm` 下类（J2 为常量值） |

### 1.2 SDK sources 注释证据（逐行）

- `sources/android-35/android/app/Service.java`（`onTimeout(int startId, int fgsType)` 上方 Javadoc）：
  - 回调给应用“a small grace period of a few seconds”完成停止；未停则“the app will crash”。
  - 停止方式：`stopSelf()`、`stopService()` 或其重载；`stopForeground(int)` 可把服务降为后台服务（随后被系统停止）。
  - **时间限制按滚动 24 小时窗口计算**（“time limits are restricted to a rolling 24-hour window”）；计数从该 FGS 启动起算，**每 24 小时重置一次，或在应用进入前台时重置**。
  - 参数：`startId` = `onStartCommand` 传入的 startId；`fgsType` = 触发超时的 `ServiceInfo.ForegroundServiceType` 位值。
- `sources/android-35/android/content/pm/ServiceInfo.java:140-164`（`FOREGROUND_SERVICE_TYPE_DATA_SYNC = 1 << 0` 注释）：
  - “This type has time limit of **6 hours** starting from Android version `VANILLA_ICE_CREAM`.”
  - 超时后须用 `stopSelf()/stopService()/stopForeground(int)` 停止；“If the service isn't stopped within the timeout, `Service.onTimeout(int, int)` will be called.”
  - API 35 以下 `onTimeout(int, int)` 不存在、**永远不会被调用**；应用须自行保证停止该 FGS。
- `android.os.Build.VERSION_CODES.VANILLA_ICE_CREAM = 35`（J4 已核）。

## 2. 官方口径（来源 URL 与命令）

> 官方页面本机 `web_fetch` 超时，以下为检索结果摘要 + 本机 SDK 注释互证；实测数值仍需真机确认。

1. **6 小时/24 小时**：`https://developer.android.com/about/versions/15/behavior-changes-15`（Data sync foreground service timeout behavior）与 `https://developer.android.com/develop/background-work/services/fgs/timeout`：
   - 仅对 **targetSdk 35+** 的应用生效（`mediaProcessing` 同规则，分开计时）；
   - 应用处于后台时，`dataSync` 服务在 24 小时周期内累计可运行 **6 小时**；到限系统调用 `Service.onTimeout(int, int)`；数秒内须 `stopSelf()`，否则系统判故障（crash/ANR 类 fault，实测确认）。
2. **测试开关（官方 Testing 段）**：
   - 启用超时行为（可对非 target 35 应用，只要跑在 Android 15 设备上）：`adb shell am compat enable FGS_INTRODUCE_TIME_LIMITS [PROBE_PKG]`
   - 缩短超时时长：`adb shell device_config put activity_manager data_sync_fgs_timeout_duration [MS]`
   - 恢复：执行前先 `adb shell device_config get activity_manager data_sync_fgs_timeout_duration` 记原值；收尾恢复原值/删除（按设备实际支持的 `device_config` 子命令），并 `am compat reset` 该开关（若设备支持），结果留档。
3. **开机启动限制**：`https://developer.android.com/about/versions/15/changes/foreground-service-types`（数据同步）：target 35+ 不允许从 `BOOT_COMPLETED` 广播接收器启动 `dataSync` 前台服务；触发 `ForegroundServiceStartNotAllowedException`。测试开关：`adb shell am compat enable FGS_BOOT_COMPLETED_RESTRICTIONS [PROBE_PKG]`（非 target 35 也可在 Android 15 设备启用）。
4. **官方口径与本地证据一致处**：6h/24h、onTimeout 参数、API 35 引入、前台恢复重置（SDK Javadoc；“进入前台重置”以 SDK 注释为准，真机复核）。

## 3. 待真机实测项（W-04 Android）

> 设备：CH-A（Mate 40 Pro，`adb -s 192.168.200.161:5555`）；probe 包占位 `[PROBE_PKG]`（targetSdk 35、声明 `FOREGROUND_SERVICE`+`FOREGROUND_SERVICE_DATA_SYNC`、`dataSync` 服务覆写 `onTimeout(int,int)` 并打日志）。每条日志同步落盘 `RESULT_DIR/w4-<id>.txt`；**时间戳统一取 PC 与设备 `date` 双记**。CH-A 实际 SDK 版本未知：若 `<35`，Android 15 新规项直接标 `UNVERIFIED(设备API<35)` 并上报 LEAD 需要 Android 15 设备，不冒充实测。
> 通用观测命令：`adb logcat -v time -s XdFgsProbe:V ActivityManager:V ForegroundServiceManager:V`；`adb shell dumpsys activity services [PROBE_PKG]`；`adb shell dumpsys activity processes | findstr [PROBE_PKG]`（Windows）或 `grep`；`adb shell dumpsys deviceidle`（Doze 场景）。

| ID | 探测项 | adb 步骤 | 判定输出 | 时长估计 | 失败/注意 |
|---|---|---|---|---|---|
| W4-A01 | 设备/API/targetSdk 基线 | `adb shell getprop ro.build.version.sdk`；`ro.build.version.release`；`ro.product.model`；`dumpsys package [PROBE_PKG] \| grep -E 'targetSdk\|versionName'`；`adb shell dumpsys deviceidle whitelist \| grep [PROBE_PKG]` | 实际 SDK、targetSdk、机型；是否 Android 15+；是否在电池优化白名单 | 2 min | 记录实际值；低于 API 35 → 标记受影响的项 |
| W4-A02 | dataSync FGS 基本后台存活 + 通知可见 | 启动 probe 的 FGS（`startForeground(id, notif, FOREGROUND_SERVICE_TYPE_DATA_SYNC)`）后按 Home 退后台：`adb shell input keyevent KEYCODE_HOME`；每 30 s `adb shell dumpsys activity services [PROBE_PKG] \| grep -E 'isForeground\|foregroundServiceType\|startRequested'`；`adb shell cmd notification list`（或 `dumpsys notification --noredact`）核对通知；持续 10 min | `isForeground=true`、类型含 dataSync(1)；通知存在；probe 心跳每 5 s 持续写入 | 12 min | 若立即被杀/降级：记录 `dumpsys activity processes` 的 `curProcState`、厂商省电设置；不重复试错 |
| W4-A03 | 缩短超时触发 onTimeout（API 35+） | 前置：记录原 compat/配置值；`adb shell am compat enable FGS_INTRODUCE_TIME_LIMITS [PROBE_PKG]`；`adb shell device_config put activity_manager data_sync_fgs_timeout_duration 60000`（或 120000）；启动 FGS 后按 Home；抓 3 min logcat；确认 probe 收到 `onTimeout(startId, fgsType)` | 记录：触发时刻（设备单调时钟/PC 时间）、`startId`、`fgsType` 值（预期含 1）、从启动到回调的实测秒数、回调后系统给的宽限窗口（到 fault 的秒数）、是否可重复触发 | 5 min | 若 `device_config` 报 `Unknown key`/权限错：记录原文，改跑长时自然超时不可行 → 标 `UNVERIFIED(无法缩短)` 并在报告写明；不改系统其他配置 |
| W4-A04 | onTimeout 内停止动作 vs 不停止 | 分支 a：回调内立即落盘→`stopForeground(STOP_FOREGROUND_REMOVE)`→`stopSelf()`；观测通知撤销、服务停止、`dumpsys` 无该服务、无 fault。分支 b：回调内不停止，观察数秒后是否出现 `ForegroundServiceDidNotStopInTimeException`/ANR/fault（logcat 与 `dumpsys activity faults`） | 分支 a：停止成功、无 crash/fault；分支 b：记录 fault 名称/时刻/进程是否被杀 | 5 min | 分支 b 会杀进程，属预期破坏性测试；仅对 probe 包；结束后重启 probe，清理数据按项目收尾 |
| W4-A05 | 计时口径（前台/后台、重置） | 用缩短阈值（如 120 s）：① 全程前台 4 min 观察是否不触发/是否回切后计时；② 前后台交替（前台 1 min/后台 2 min）；③ 触发前把应用拉回前台（`adb shell am start -n [PROBE_PKG]/[ACTIVITY]`）再退后台，观察计时是否重置；④ 触发后重建服务观察是否立刻再触发（24h 计数） | 记录各分支是否调用 onTimeout、调用时刻、是否重置；与 SDK 注释“滚动 24h；每 24h 或进入前台重置”对照 | 10 min | 缩短阈值下结论只对“测试配置”成立；不得据此写死正式数值，正式 6h/24h 未实测标 `UNVERIFIED(仅官方口径/可缩短配置实测)` |
| W4-A06 | 绑定/解绑与服务存活 | ① `am start` 仅 `bindService(BIND_AUTO_CREATE)`，不 startForeground：`dumpsys activity services` 看 `isForeground=false`、客户端数；② Activity 退后台（`KEYCODE_HOME`）后 unbind（在 probe 里 `onStop` 解绑）观察服务是否销毁；③ `startForeground` 后 unbind，观察服务继续；④ `stopForeground(STOP_FOREGROUND_REMOVE)` 未 `stopSelf`，观察进程/服务存活与 `dumpsys activity processes` 优先级变化 | 记录各状态：客户端数、isForeground、服务是否存活、进程重要性；核对方案 §5.6 停止条件（活动任务/绑定/空闲 60 s）可实现的信号 | 8 min | 若绑定态下 `stopForeground` 使服务很快被杀：记录时刻；W-09/W-10 需据此调整停止顺序 |
| W4-A07 | 后台启动 FGS 限制 | probe 在后台（无前台 Activity、无通知动作）时自动触发 `startForegroundService`：① 无任何豁免（预期抛 `ForegroundServiceStartNotAllowedException`）记录异常；② 通过通知 `PendingIntent` 动作触发（用户点击）应允许；③ 通过 `adb shell am start-foreground-service -n [PROBE_PKG]/[SERVICE]` 作为 shell 侧对照（注明 shell 不等价于应用后台） | 记录：异常类名、调用路径、当时进程状态、通知动作路径是否成功 | 5 min | 系统/厂商判定差异大，逐分支记录；通知动作属用户操作，方案 §5.6/§7.4 依赖此路径 |
| W4-A08 | 开机限制（BOOT_COMPLETED → dataSync） | 前置：记录 `am compat` 现状；`adb shell am compat enable FGS_BOOT_COMPLETED_RESTRICTIONS [PROBE_PKG]`；**设备重启需单独向 LEAD 申请并获准**；重启后在 probe BootReceiver 中试 `startForegroundService`（dataSync）并写日志；抓 `adb logcat -b all -d`；收尾复位 compat/配置 | target 35+（或启用 compat 的 API35 设备）：BootReceiver 启动抛 `ForegroundServiceStartNotAllowedException`，通知/记录动作成功；重启后 5 min 内无自动 FGS；用户点通知后 10 s 内可恢复（方案 §5.6 判据） | 12 min（含重启） | **重启属改变设备状态，须先获 LEAD/LB 同意**；未获批则只做主机侧引述 + 标 `UNVERIFIED(未重启)`；不得用 `am broadcast BOOT_COMPLETED` 冒充（系统保护广播，结果不具代表性） |
| W4-A09 | 进程被杀与恢复路径 | ① `adb shell am kill [PROBE_PKG]`（仅后台进程可 kill）；② `adb shell am force-stop [PROBE_PKG]`；③ `adb shell kill [PID]`（若 shell 权限允许）；每种后观测：服务是否重拉、`START_NOT_STICKY` 行为、通知是否残留；然后点通知动作/`am start` 拉起 probe 观测任务续传与 `onTimeout` 后降级状态恢复 | 三条路径各自的：系统是否重拉服务、通知是否残留、用户动作后 10 s 内是否恢复前台服务并读回任务状态 | 8 min | force-stop 后通知/组件均失效属系统设计；记录差异供 W-10 设计恢复入口 |
| W4-A10 | POST_NOTIFICATIONS 未授权的 FGS 通知可见性 | probe 安装后**不授予**通知权限（或 `adb shell pm revoke [PROBE_PKG] android.permission.POST_NOTIFICATIONS`）；启动 dataSync FGS；`adb shell dumpsys notification --noredact \| grep -i [PROBE_PKG]`；`adb shell cmd notification list`；观察通知栏/任务管理器（人工截图）；再授权后重测 | 未授权时：FGS 是否照常运行；通知栏是否出现；任务管理器（active apps）是否列出；授权后通知是否恢复 | 5 min | 截图留证；方案 §7.3 的“完成/进度通知”依赖授权；未授权路径的降级文案需写清 |

> 统计：Android 待真机项 **10 项（W4-A01–W4-A10）**。
> 设备风险：CH-A 若为 API < 35，W4-A03/A04/A05/A08 的 Android 15 新规部分无对应系统行为，需要另找 Android 15 真机或标 `UNVERIFIED`（上报 LEAD 决策，不默认放行）。

## 4. 与现有代码缺口的衔接
- 缺口清单直接沿用 P0 证据 D 节（引擎随 Activity 生命周期、无 onTimeout、通知单薄、启动限制、无 WorkManager/JobScheduler、权限/渠道单一）；本文不重复调研。
- 本轮新增的 SDK 层事实仅三条：① `onTimeout(int,int)` 在 platform 35 存在，API 35 以下不调用；② `FOREGROUND_SERVICE_TYPE_DATA_SYNC=1` 与权限常量确认；③ 官方 6h/24h 与测试开关命令、BOOT_COMPLETED 限制引用。
- 未决：正式 6h/24h 的实际点数（需 API 35 真机 + 长跑或官方缩短配置）；厂商省电策略对 Mate 40 Pro 的影响；targetSdk 35 的新包待 W-10 实现后回归。

## 5. 自查
- 禁用词逐词 grep（范围：本文件全文）结果见回报与总执行单 §5。
- 本文件新增；未修改既有文档/代码；未执行任何 adb/真机命令。
