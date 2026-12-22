# W-10 进度通知 `progress_notification=miss` 诊断（LEAD 裁定①）

- 日期：2026-12-20
- 窗口证据：`XDownload/mobile/docs/p1/evidence/cha-hostops-20261220-1155/`
- 范围：仅 `XDownload/mobile/android/scripts/cha-hostops-test.ps1` 与本文件；冻结 APK `F21CF5C3…` / `12D94718…` / `8B7AB257…`、`build/SHA256SUMS.txt` 全部条目、`scripts/cha-chain-test.ps1` 均未触碰。未开真机、未执行任何 adb 设备命令。
- 结论一句话：**进度通知已实现且在受测 APK `8B7AB257…` 内；本窗口 `miss` 属 (a) 抓取时机问题——11:56:19.040 抓取时系统通知列表尚无任何 dev 包 NotificationRecord（FGS 记录 `mCreationTimeMs=11:56:23.641` 才出现），实现存在，之前 miss 为抓取时机，非产品失败。**

## 1. 结论分类

| 假设 | 判定 | 依据（详见 §2/§3） |
|---|---|---|
| a) 已实现但抓取时机不对 | **成立（主因）** | 抓取时刻（11:56:19.040）`dumpsys notification --noredact` 的 68 条活动 `NotificationRecord` 中 dev 包记录 = 0；NMS 中 `xd_engine` 通道 `mFgServiceShown=false`；约 4.6s 后 FGS 记录才出现（`mCreationTimeMs=11:56:23.641`）。旧脚本只在首次见 `downloading` 后抓一次，错过系统登记通知的窗口。 |
| b) 事件未到服务/解析失败/文案关键字/节流 | 排除 | 完成通知标题 `p1-chain.bin` 来自 `taskNames`（仅在 `task.upsert` 解析成功时写入）→ 事件已到服务并解析；FGS 记录后续出现且 `mUpdateTimeMs=28.182` 证明更新循环在跑；抓取时 dev 记录为 0，关键字匹配无对象；节流 ≥1s 非记录缺失的原因。 |
| c) 功能未实现/后置 | 排除 | `EngineService.kt` 有完整路径；受测 APK `classes3.dex` 含 `scheduleProgressUpdate`、`notif_progress_downloading`、`progress notification update failed`；`resources.arsc` 含 `notif_progress_downloading` 与 `下载中 · `。 |

## 2. 证据

### 2.1 时间线（本地时间 Asia/Shanghai）

| 时刻 | 事件 | 证据 |
|---|---|---|
| 11:56:10.569 | 安装 dev APK（`8B7AB257…`） | `run.log:15` |
| 11:56:12.103 | `am start` 主 Activity（COLD，TotalTime 895ms） | `run.log:21` |
| 11:56:13.223 | harness `trigger`（task.add 前的链日志起点） | `p1-chain.log:1`（epoch `1797738973223`） |
| 11:56:13.999 | `add ... connecting`（taskId `c677598f28f90430`） | `p1-chain.log:2` |
| 11:56:14.167 | `snapshot ... downloading`（首次进入下载） | `p1-chain.log:4`（`1797738974167`） |
| 11:56:14.773 | 点击通知权限弹窗「允许」 | `run.log:23` |
| 11:56:15.691 → 17.713 | paused → paused-frozen（2s 冻结） | `p1-chain.log:7-8` |
| 11:56:17.934 | `PERMISSION_DIALOG=allowed attempts=1 elapsedMs=5809` | `run.log:24` |
| 11:56:18.175 | 恢复 `snapshot ... downloading`（resume 下载阶段） | `p1-chain.log:10-12` |
| 11:56:18.592 | `screenshot-01-running.png` 已存 | `run.log:25` |
| **11:56:19.040** | **`progress_notification=miss capture_exit=0`**（唯一一次抓取） | `run.log:26` |
| **11:56:23.641** | **NMS 中 `xd_engine` FGS 记录首次创建**（`mCreationTimeMs=1797738983641`） | `dumpsys-notification.txt:3387` |
| 11:56:28.189 | `completed ... PASS all_checks_ok` | `p1-chain.log:17-19`（`1797738988189`） |
| 11:56:28.182 | FGS 记录最后一次文本更新（`mUpdateTimeMs=1797738988182`） | `dumpsys-notification.txt:3389` |
| 11:56:30.744 | `completion_notification status=PASS found=True … taskName=p1-chain.bin` | `run.log:33` |

关键差值：抓取发生在权限弹窗处理完 +1.1s、`downloading` 持续期间；但 FGS 记录在抓取后 **4.601s** 才被 NMS 登记。

### 2.2 抓取时刻的 dumpsys（`dumpsys-notification-progress.txt`，507,718 bytes / 6,130 行）

- 活动 `NotificationRecord` 共 **68** 条；其中 `pkg=cn.xdownload.mobile.dev` 记录 **0 条**（按 `^\s*NotificationRecord\([^\r\n]*pkg=cn\.xdownload\.mobile\.dev` 全量扫描）。
- dev 包只出现在 AppSettings/zen 记录中：
  - `dumpsys-notification-progress.txt:5415` `AppSettings: cn.xdownload.mobile.dev (10345)`
  - `:5416` `NotificationChannel{mId='xd_tasks' …}`
  - `:5417` `NotificationChannel{mId='xd_engine', mName=下载引擎, … mFgServiceShown=false …}`
- `dumpsys-notification-progress-filtered.txt` 共 13 行，全部是 channel 定义 / zen 规则 / 包列表，不含任何 `NotificationRecord`。
- 抓取时间取自 `run.log:26` 的 `[11:56:19.040]`；dumpsys 文本自身无绝对时间头。`dumpsys-notification-progress-filtered.txt` 中出现「任务通知 / 下载引擎」是 channel 名，不是通知正文。

### 2.3 窗口后段 dumpsys（`dumpsys-notification.txt`，运行结束后抓取，`run.log:33` 之前）

- `:3` completion 记录 `NotificationRecord(0x02671b43: pkg=cn.xdownload.mobile.dev … id=1550442719 … channel=xd_tasks)`
  - `:26` `android.title=String (p1-chain.bin)`
  - `:30` `android.text=String (下载完成)`
  - `:63/:65` `mCreationTimeMs=1797738988197` / `mUpdateTimeMs=1797738988197`（=11:56:28.197，与 `completed` 11:56:28.189 对齐）
- `:3327` FGS 记录 `NotificationRecord(0x01a6a23e: pkg=cn.xdownload.mobile.dev … id=1480851457 … channel=xd_engine … flags=0x6a …)`
  - `1480851457 = 0x58440001`，与 `EngineService.kt:440` `FOREGROUND_NOTIFICATION_ID` 一致
  - `:3354` `android.text=String (下载引擎运行中)`（任务已 completed，FGS 文本回到静态）
  - `:3387` `mCreationTimeMs=1797738983641`（=11:56:23.641，首次登记时间）
  - `:3389` `mUpdateTimeMs=1797738988182`（=11:56:28.182，完成前最后一次更新）
  - `:3401` channel `xd_engine … mFgServiceShown=true`（抓取时为 false）
- 全文件「下载中」命中 0 次（窗口后段已过下载阶段）。

### 2.4 代码与受测 APK

- 实现路径（`EngineService.kt`，445 行）：
  - `:50-57` `taskSnaps` / `statsActive` / `statsWaiting` / `statsSpeedBps` / `lastProgressNotifyMs` / `progressFlushScheduled`
  - `:156-210` `onEngineEvent`：
    - `task.upsert` → `:167-174` 写 `taskNames[id]`、`taskSnaps[id] = TaskSnap(state, speedBps)`、`scheduleProgressUpdate()`
    - `queue.stats` → `:188-196` 写 active/waiting/speedBps、`scheduleProgressUpdate()`
    - `task.notify` → `:198-205` `postTaskNotification(id, taskNames[id] ?: id, kind == "completed")`
  - `:263-282` `startForegroundBestEffort()` 先以静态文案 `notif_engine_running` 调用 `startForeground(FOREGROUND_NOTIFICATION_ID, …, FOREGROUND_SERVICE_TYPE_DATA_SYNC)`
  - `:290-309` `progressNotificationText()`：活动状态集合 `connecting/downloading/verifying`；活动 >0 → `notif_progress_downloading`（「下载中 · N 个任务 · X」）；等待 >0 → `notif_progress_waiting`；否则回静态
  - `:311-338` 尾部节流 ≥`PROGRESS_NOTIFY_MIN_INTERVAL_MS=1000L`（`:443`），`flushProgressNotification` 调 `notificationManager.notify(FOREGROUND_NOTIFICATION_ID, …)`；最早/最终状态都会补发
  - `:381-404` 完成/失败通知走 `xd_tasks` 渠道
- 字符串（`res/values/strings.xml`）：`notif_engine_running=下载引擎运行中`、`notif_progress_downloading=下载中 · %1$d 个任务 · %2$s`、`notif_progress_waiting=等待中 · %1$d 个任务`；`values-en` 对应 `Downloading · %1$d tasks · %2$s`。
- 受测 APK 内容扫描（只读 zip 字节，文件未改动）：`XDownload-Mobile-P1-W10-hostops-fixed-debug.apk`（`8B7AB257…A79734`）
  - `classes3.dex` 命中 `scheduleProgressUpdate`、`notif_progress_downloading`、`progress notification update failed`
  - `resources.arsc` 命中 `notif_progress_downloading`、`下载中 · `
- 引擎事件产生（只读 Go 源）：`internal/enginefacade/facade.go:461-486` 500ms tick/≥1s force，`:478` `emitLocked("queue.stats", st, true)`（仅 active>0||waiting>0）；`:523/:542` `emitLocked("task.upsert", taskUpsertEventData{Task: c, …})`；`:546` `task.notify`。事件 `data.task` 形状与 `EngineService.kt:165` 读取一致。

## 3. 分类判定与排除项（逐条依据）

1. **排除「未实现/后置」**：见 §2.4；`EngineService.kt` 445 行版本与 w10-increment2 文档的 425 行差异来自后续增量（hostops-fix 文档 `w10-hostops-fix.md:14` 记 445 行「未修改」），受测 APK 构建于 11:08:47，字节内含上述符号与文案资源。
2. **排除「事件未到服务」**：完成通知 `xd_tasks` 的 `android.title=p1-chain.bin`（`dumpsys-notification.txt:26`）。`taskNames` 仅在 `EngineService.kt:167-169` 的 `task.upsert` 分支写入，`postTaskNotification` 在 `:203` 取 `taskNames[id] ?: id`；若事件未到/解析失败，标题会回落为 taskId `c677598f28f90430`。
3. **排除「解析失败」**：同上；且 FGS 记录后续登记（`:3387`）并持续更新到 `:3389`（28.182），说明 `onEngineEvent` → `scheduleProgressUpdate` → `flushProgressNotification` 链路在工作。
4. **排除「文案不含预期关键字」**：抓取时 dev 包活动记录为 **0**（§2.2），关键字匹配无对象；且 APK 资源含 `下载中 · `。旧脚本 dump 过滤文件里「下载引擎」「任务通知」是 AppSettings 的 channel 名称。
5. **排除「节流导致记录缺失」**：节流只限制 `notify()` 频率（≥1s，尾部补发），不会让 NMS 中已有记录消失；抓取时 NMS 中 **从未** 出现 dev 记录（`mCreationTimeMs` 晚于抓取 4.6s）。节流可能使首次权限生效后的通知登记再晚约 1s 量级，但不是「无记录」的根因。
6. **抓取时机（成立）**：旧逻辑 `cha-hostops-test.ps1`（修复前 `:1938-1946`）在轮询到首条 `downloading` 行后截图，再执行**一次** `Invoke-ProgressNotificationCapture` 并置 `$progressCaptured = $true`；且 `downloading` 判定用全日志正则 `(?m)^\d+ downloading `，只看「曾经出现过」而非「当前最后状态」。本窗口 19.040 的这一次抓取早于系统登记 FGS 通知（23.641），所以 miss。
7. **权限状态**：`run.log:17-18` `pm grant POST_NOTIFICATIONS` exit=0 且 `package_granted=True`；`package-notification.txt` 中 `android.permission.POST_NOTIFICATIONS: granted=true, flags=[ USER_SET|… ]`；但 `run.log:22-24` 仍出现 permissioncontroller 通知权限弹窗并于 17.934 处理为 allowed。抓取时 channel `mFgServiceShown=false`、后段为 true，提示 FGS 记录登记受弹窗关闭/系统侧权限生效时序影响（NMS 日志本窗口未采集，具体系统侧延迟原因属推断，见 §7）。

## 4. 动作：仅改脚本（进度抓取改为 downloading 窗口内重试）

文件：`XDownload/mobile/android/scripts/cha-hostops-test.ps1`（最终 2,385 行 / 156,015 bytes / SHA-256 `446A9B9C1921B6B14DED4F8BDB4F04C28177144B53CF41CA22DE83D21F922810`；修改前 2,286 行 / 147,428 bytes / `6A8E89E2…724FD`）。

| 行号（修改后） | 改动 |
|---|---|
| `:6-32` | 文件头流程说明：加入「最后一条链状态为 downloading 时重试抓取可选进度通知（命中即停、最多 12 次、非硬判据）」；SelfTest 说明同步 |
| `:75` | 新增 `$ProgressCaptureMaxAttempts = 12` |
| `:530-553` | 新增 `Get-ProgressNotificationObservation`（活动 `Notification List` 分块内统计 dev 记录数、检查「下载中」/`Downloading`）；`Test-ProgressNotificationPresent` 改为其薄封装 |
| `:555-566` | 新增 `Get-LastChainTaskState`：取 `p1-chain.log` 最后一条时间戳状态行的 state 列（第 4 列） |
| `:568-575` | 新增 `Get-ProgressCaptureDecision`：hit→停；attempt≥max→停（`attempt_limit`）；离开 downloading→停（`download_phase_ended`）；否则 `retry_within_downloading` |
| `:800-830` | `Invoke-ProgressNotificationCapture` 增加 `-Attempt`；每次写 run.log `progress_notification=… capture_exit=… attempt=N dev_records=X keyword=True/False`；首次抓取另存 `dumpsys-notification-progress-attempt1.txt`、命中另存 `dumpsys-notification-progress-hit.txt`；过滤词补 `Downloading` |
| `:1833` | `-WhatIf` 计划文本更新为重试语义 |
| `:2018-2049` | 轮询循环：`$isTerminal` 提前判定；仅当未命中、未终态、`Get-LastChainTaskState == 'downloading'`、且 `attempt < 12` 时抓取；miss 且仍 downloading 则下轮重试；命中或达上限置 `$progressCaptured=true`；`Resource` 新增 `progressNotificationAttempts` |
| `:1603-1643` | SelfTest 新增 44（最新链状态解析）、45（重试决策）、46（观察结果：命中/无关键字/静态文案/英文/仅 AppSettings） |

判据口径保持：`progressNotification` 仍为可选证据（不进 `$crit`、不影响 PASS/FAIL/退出码），只是从「一次抓取」改为「downloading 窗口内重试，命中即停」。原证据位 `dumpsys-notification-progress.txt` / `-filtered.txt` / `result.json.resources.progressNotification` 保留。

**未重编 APK**：代码路径经核对已存在于受测 APK；本轮仅脚本修复，`app/build` 与候选 APK 无新增。

## 5. 主机自检（命令、退出码、关键输出）

工作目录 `XDownload/mobile/android`，均用 Windows PowerShell 5.1（`powershell.exe`），全部仅主机侧、无 adb 设备命令。

1) Parser（PS 5.1 语言解析）与 BOM：
   ```
   PARSE_ERRORS=0
   first3=EF BB BF
   ```
2) SelfTest（`-SelfTest -OutDir %TEMP%\xd-w10-progress-diag-selftest`）：
   ```
   [PASS] 44_last_chain_state_parse :: paused=paused downloading=downloading terminal=completed empty=
   [PASS] 45_progress_capture_retry_decision :: hit=progress_notification_found retry=retry_within_downloading max=attempt_limit ended=download_phase_ended
   [PASS] 46_progress_observation_active_dev_keyword :: hit=True/1 noKeyword=False static=False/2 en=True settings=False/0
   SELFTEST result=PASS pass=46 fail=0 total=46
   EXIT=0
   ```
3) `-WhatIf -Adb B:\dev\android-sdk\platform-tools\adb.exe -OutDir %TEMP%\xd-w10-progress-diag-whatif`：
   ```
   VERDICT result=WHATIF exit=0 reason=plan_only
   WHATIF_EXIT=0
   [WhatIf] poll files/p1-chain.log via run-as; optional progress notification dumpsys retried while last chain state == downloading (hit stops; max 12 attempts; non-hard criterion); …
   ```
4) `-HostPreflightOnly -Port 18767 -Adb no-such-adb-should-not-be-called -OutDir %TEMP%\xd-w10-progress-diag-hostpre`：
   ```
   host preflight expected content size=6291456 sha256=D65B2C1DF3CB7C8B5AAB9C61646E781A0EC1C80EF6762D3C9D793C7C6BF8B7BB
   host preflight fixture.log shared-read ok bytes=289 status_200=True redirect_present=True
   host preflight cleanup:
   fixture_server_stopped pid=11088 verified_cmdline=true
   VERDICT result=HOSTPREFLIGHT exit=0 reason=fixture_health_ok
   HOSTPREFLIGHT_EXIT=0
   ```

## 6. 冻结件与范围复核

| 文件 | size | SHA-256 | 结论 |
|---|---:|---|---|
| `mobile/android/build/apk/XDownload-Mobile-P1-W10-debug.apk` | 68,547,707 | `F21CF5C35967FC3A6CA96218CBE9E06BE9B61EEBF6D47936757D853CD59C3B29` | 未变 |
| `mobile/android/build/apk/XDownload-Mobile-P1-W10-hostops-debug.apk` | 68,611,291 | `12D9471898F2EC23E0A713BF13BD0AF48E5F5FBE1538E3BA39BFC5F9AE9DC15B` | 未变 |
| `mobile/android/build/apk/XDownload-Mobile-P1-W10-hostops-fixed-debug.apk` | 68,617,323 | `8B7AB2572A744806C34055F96A4E5AC197A356F4B471E9D63D5ED940B5A79734` | 未变（本窗口受测件） |
| `mobile/android/build/SHA256SUMS.txt` | 751 | `9BCA85F11755BE33221AD52FF8964B33409FC81CD60805B4614E4CAA33CACB7E` | 未变（mtime 11:09:00） |
| `mobile/android/scripts/cha-chain-test.ps1` | 72,003 | `687ABD8DD7475B9A8ECCCCC5BB1A23B24F1B849CCA3767C1B814B07367301C6A` | 未变 |

本轮写入仅：`mobile/android/scripts/cha-hostops-test.ps1`、`mobile/docs/p1/w10-progress-notify-diag.md`（自检临时目录在 `%TEMP%`）。

## 7. 未决项

1. **下载中通知文本的直接快照缺失**：本窗口 23.641–28.182 之间 NMS 内 FGS 记录存在且持续更新，但期间无 dumpsys。抓取点只有 19.040（无记录）与 30.x（已完成，静态文案）。「下载中 · 1 个任务 · X」文案本轮属**代码级成立 + 间接证据**（事件/更新循环存在），尚无窗口内直接 dumpsys 片段；下一窗口用重试抓取产出 `progress_notification=hit` 与 `dumpsys-notification-progress-hit.txt` 补证。
2. **NMS 首次登记延迟的系统侧原因**：`mCreationTimeMs=11:56:23.641` 晚于弹窗关闭（17.934）约 5.7s；`pm grant` 与 package dump 均显示 `granted=true`。本窗口未采集 logcat/NotificationManagerService 日志，具体是权限生效传播还是 EMUI 通知策略延迟属**推断**，待下窗口可选采集 logcat 复核（判据保持原样）。
3. **下一窗口若仍 miss**：查看 `run.log` 的 `progress_notification=… attempt=N dev_records=X keyword=Y` 逐次行与 `dumpsys-notification-progress-attempt1.txt`（及最近一次 `dumpsys-notification-progress.txt`）：
   - `dev_records=0` 贯穿：仍是 FGS 记录登记时序/权限问题，属环境侧；
   - `dev_records>=1` 且 `keyword=False`：转查 `EngineService.progressNotificationText()` 的实际文本（需通知正文快照或 logcat）；
   - `hit`：输出文件名补证完成。
4. 进度通知仍为可选证据；下一窗口无需为它改变 PASS/FAIL 判据。若后续要把「下载中」升级为硬判据，须先取得本窗口所缺的窗口内直接命中证据，并经 LEAD 裁定。
5. 未执行真机窗口；`cha-hostops-test.ps1` 的改动尚未在设备上实跑（真机复验留待下一 CH-A 窗口）。

## 8. 禁用词自检

对本文与 `cha-hostops-test.ps1` 全文按任务给定禁用词表逐词做字面检索，0 命中（范围：本文 + 脚本全文；维度：字面量）。
