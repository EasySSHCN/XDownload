# W-10 P1 首条真链路自动化 harness + CH-A 窗口脚本（2026-12-20）

- 角色：W-10 P1 子代理（w10-chain-harness，主机侧）。
- 范围：仅新增/修改 `mobile/android/` 与本文件；未改引擎、契约、桌面、`internal/`、`mobile/contracts/`、`releases/`；未执行任何 adb 设备命令，未开真机/模拟器；未 git commit/push。
- 结论：debug 构建已含自动链路 harness（`xdP1Url` extra 触发，无 extra 零副作用）；CH-A 窗口脚本 `cha-chain-test.ps1` 已完成并通过 PS 5.1 解析（0 错）与 `-WhatIf` 主机侧预检；Gradle `:app:assembleDebug :app:testDebugUnitTest` 退出码 0，单测 6/6。**真机链路未执行**，留待 CH-A 窗口由窗口 runner 按本脚本取证。

## 1. 文件清单（行数，ReadAllLines 口径）

新增：

| 文件（相对 `mobile/android/`） | 行数 | 职责 |
|---|---:|---|
| `app/src/main/java/cn/xdownload/mobile/P1ChainHarness.kt` | 365 | P1 自动链路 harness：等仓库就绪 → add → 观察 downloading → pause → 冻结 ≥2s → resume → completed；写 `filesDir/p1-chain.log`（每行 append+flush） |
| `scripts/cha-chain-test.ps1` | 1242 | CH-A 窗口脚本（UTF-8 BOM，PS 5.1）：主机校验 → 设备预检 → fixture-server → reverse → 安装/等待包可见/启动 → **通知权限弹窗处理（最多 10s 轮询，仅 permissioncontroller 前台通知弹窗点「允许」，最多 2 次）** → 轮询日志 → 判据/哈希/通知/截图 → 固定收尾（含 `adb uninstall cn.xdownload.mobile.dev`）；fixture 就绪只走 HTTP `/healthz`，重定向输出写 `fixture-stdout.raw.log`/`fixture-stderr.raw.log` 且运行期绝不读取；`pm path` 可见性按 `(?m)^package:\S+` 判定并记录退出码/输出摘要；`-SelfTest` 为主机侧弹窗 XML 解析单测（14 项，不调用 adb） |

修改：

| 文件（相对 `mobile/android/`） | 行数 | 变更 |
|---|---:|---|
| `app/src/main/java/cn/xdownload/mobile/MainActivity.kt` | 259 | `onCreate` 中 `BuildConfig.DEBUG && savedInstanceState == null` 守卫下调用 `P1ChainHarness.maybeStart(applicationContext, intent)`（+4 行） |
| `app/src/main/java/cn/xdownload/mobile/data/EngineTaskRepository.kt` | 209 | 新增 `val ready: StateFlow<Boolean>`（首轮 `task.list` 同步落定后为 true；重连开始同步时重置 false）；其余行为不变 |
| `build/SHA256SUMS.txt` | 4 | APK 条目更新为新构建哈希/大小 |
| `build/apk/XDownload-Mobile-P1-W10-debug.apk` | — | 由 `app/build/outputs/apk/debug/app-debug.apk` 复制的新构建产物 |
| `build/w10-chain-gradle.log` | — | 本轮 Gradle 日志 |

## 2. Harness 触发方式与执行语义

- **仅 debug 生效**：`MainActivity.onCreate` 里 `BuildConfig.DEBUG` 守卫；release 构建不带该逻辑入口。
- **触发**：`am start ... --es xdP1Url <url>`。Intent 无 `xdP1Url`（或空白）时 `maybeStart` 直接返回，不启动协程、不产生日志、手动使用行为不受影响。`savedInstanceState != null`（配置变更重建）不重复触发；同进程内 `AtomicBoolean started` 保证只执行一次。
- **提交/暂停/续传路径**：读代码确认 UI 为 `NewTaskSheet.onSubmit` → `XdRoot` 的 `tasksViewModel.addTasks(urls, TaskAddOptions(conflict))` → `EngineTaskRepository.addTasks(urls, options)`（`TasksViewModel.addTasks` 只是单行委托）；暂停/续传为 `TasksViewModel.pause/resume` → `runAction` → `EngineTaskRepository.performAction(ids, TaskAction.PAUSE/RESUME)`。harness 直接调用同一个 `EngineTaskRepository` 实例的 `addTasks(listOf(url), null)`（`conflict=null` 即新建 sheet 默认 chip 的取值）与 `performAction(listOf(id), PAUSE/RESUME)`，不绕开仓库、不直接调 `EngineClient`/引擎。
- **就绪判定**：等待 `EngineTaskRepository.ready`（`EngineClient` 绑定成功 + 首轮 `task.list` 分页同步完成）最长 25s；超时写 `FAIL reason=engine_not_ready`。
- **状态观察**：收集 `repository.observeTasks()` 的 `StateFlow<List<TaskSummary>>`，按 `task.id` 过滤；每次 `(rev,state,completedBytes)` 变化写 `snapshot` 行（含时间戳）。
- **状态机**：
  1. `addTasks` 成功取返回的首个 task id，写 `add`；空结果/`EngineException` → `FAIL`（带 contract 错误码与 detail）。
  2. 等 `state==downloading && completedBytes>0`（25s，超时 `FAIL reason=no_downloading_with_bytes`），写 `downloading`。
  3. 调 `performAction([id], PAUSE)`，检查 `TaskActionResult.results[].ok`；被拒 → `FAIL reason=pause_rejected`。
  4. 等 `state==paused`（10s，超时 `FAIL reason=paused_state_not_reached`）。
  5. 冻结判定：每 200ms 采样，要求 `paused` 下 `completedBytes` 连续 ≥2000ms 不变；期间若字节变化（暂停后 1 tick 落盘噪点）则重置窗口；若 `completedBytes` 达 `totalBytes` 记 `FAIL reason=paused_at_total_no_room_to_resume`；15s 内未冻结记 `FAIL reason=paused_not_frozen`。通过写 `paused-frozen`（`detail` 含 `stableMs=...`）。
  6. 调 `performAction([id], RESUME)`；被拒 → `FAIL reason=resume_rejected`。等 `state==downloading && completedBytes>frozenBytes`（20s，超时 `FAIL reason=resume_not_observed`），写 `resumed`。
  7. 等终态（45s）：`failed` → `FAIL reason=task_failed`；`completed` 但 `completedBytes!=totalBytes` 或 `totalBytes` 与 URL 的 `size=` 不一致 → `FAIL`；全部满足写 `completed` 与 `PASS`。
  8. 整体 90s 超时写 `FAIL reason=overall_timeout_ms=90000`；顶层异常写 `FAIL reason=exception_class=...`。

### 2.1 日志格式（`<filesDir>/p1-chain.log`）

每行固定 8 列（空白分隔，`detail` 内空白替换为 `_`）：

```
<epochMs> <phase> <taskId> <state> <completedBytes> <totalBytes> <speedBps> <detail>
```

- `phase`：`trigger` / `snapshot` / `add` / `downloading` / `paused-frozen` / `resumed` / `completed` / `PASS` / `FAIL`。
- `add` 之前 `taskId=-`、字节列为 0；`snapshot` 行 `detail=rev=<n>`；`add` 行 `detail=add_ok,name=<taskName>`；`paused-frozen` 行 `detail=stableMs=<ms>,thresholdMs=2000`；`resumed` 行 `detail=frozenBytes=<n>,delta=<n>`。
- 写入方式：`FileOutputStream(file, true)` 追加模式，每行 `write` 后立即 `flush`；`synchronized` 串行化（状态收集协程与主流程共用同一 log 实例）。
- 示例：`1797730000123 paused-frozen t-abc paused 2097152 6291456 0 stableMs=2004,thresholdMs=2000`

## 3. CH-A 窗口脚本 `scripts/cha-chain-test.ps1`

UTF-8 BOM（`EF BB BF`）；`powershell.exe` 5.1 Parser 0 错；`-WhatIf` 只做主机侧校验并打印计划，不启动 fixture-server、不调用 adb；`-HostPreflightOnly` 做主机侧夹具健康检查子集（启动 fixture-server + HTTP `/healthz` + 预期内容哈希 + 运行中共读 `fixture.log` 后停服），不调用 adb。

### 3.1 用法与参数

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\cha-chain-test.ps1 `
  -Serial 192.168.200.161:5555 -Port 18766 `
  -Apk .\build\apk\XDownload-Mobile-P1-W10-debug.apk `
  -SizeBytes 6291456 -ThrottleBps 524288 -TimeoutSec 90
```

| 参数 | 默认 | 说明 |
|---|---|---|
| `-Serial` | `192.168.200.161:5555` | adb 设备序列号 |
| `-Port` | `18766` | fixture-server 固定端口 + reverse 端口（启动前探测端口占用，占用即 ABORT） |
| `-Apk` | `build/apk/XDownload-Mobile-P1-W10-debug.apk` | dev APK；默认从 `build/SHA256SUMS.txt` 读取同名条目作为 SHA 基线，`-ExpectedSha256` 可显式覆盖 |
| `-OutDir` | `mobile/docs/p1/evidence/cha-chain-<yyyyMMdd-HHmmss>/` | 证据目录 |
| `-SizeBytes` | `6291456`（6 MiB） | 合成内容大小，限定 4–8 MiB |
| `-ThrottleBps` | `524288`（512 KiB/s） | 设备 URL 的 `throttleBps`；默认约 12s 下载完；预检要求 `SizeBytes/ThrottleBps` 在 9–22s 之间（10–20s 目标窗 + 调度余量） |
| `-TimeoutSec` | `90` | 轮询 `p1-chain.log` 直到 PASS/FAIL 的上限 |
| `-Adb` / `-Node` | `adb` / `node` | 可执行文件；本机 adb 不在 PATH 时传 `-Adb $env:ANDROID_HOME\platform-tools\adb.exe` |
| `-WhatIf` | 关 | 仅主机侧校验 + 打印计划；自定义 switch（未用 `SupportsShouldProcess`，避免 `-WhatIf` 抑制 `Get-FileHash`/`New-Item` 等主机侧命令） |
| `-HostPreflightOnly` | 关 | 仅主机侧预检子集：APK/参数校验 + 启动 fixture-server + HTTP `/healthz`（最多 10s）+ 预期内容哈希 + 运行中共读 `fixture.log` → 停 fixture-server；不检查/不调用 adb |
| `-SelfTest` | 关 | 仅主机侧解析单测（用窗口 4 证据 `dump-layout-fail.xml` 作样例，14 项）：根包校验、通知文案识别、允许按钮 bounds/中心点、前台不匹配/无允许/非通知权限/根包不符/畸形 XML/空 XML/bounds 非法/按钮不可点 → 一律跳过不点击；不调用 adb、不启动服务，输出 `SELFTEST result=PASS|FAIL pass=n fail=m total=14` |
| `-SelfTestXml` | 空 | 自定义 `-SelfTest` 样例 XML 路径；空则用 `mobile/docs/p1/evidence/cha-chain-20261220-1031/dump-layout-fail.xml` |

### 3.2 步骤

1. **主机校验**：APK 存在、SHA-256 == `-ExpectedSha256` 或 `build/SHA256SUMS.txt` 同名条目；`aapt dump badging` 包名 `cn.xdownload.mobile.dev` 且 launchable-activity 为 `cn.xdownload.mobile.MainActivity`；参数范围校验；`apk-info.txt` 落盘。
2. **设备预检**：`adb -s <serial> get-state == device`；记录 SDK/型号/版本；`dumpsys power` 需 `mWakefulness=Awake`；`dumpsys window` 取 `mCurrentFocus/mFocusedApp` 写入 `preflight.txt`，出现 `mDreamingLockscreen|mShowingLockscreen|mKeyguardShowing|mKeyguardOccluded|isStatusBarKeyguard=true` 或未唤醒 → `ABORT`（不安装，仍走固定收尾）。
3. **fixture-server**：`node mobile/tools/fixture-server/server.mjs --host 127.0.0.1 --port <P> --root mobile/contracts/examples --log-file <OutDir>/fixture.log`，`Start-Process -PassThru` 记录 PID（stdout/stderr 重定向到 `fixture-stdout.raw.log`/`fixture-stderr.raw.log`，运行期不读取）；就绪判定只轮询 HTTP `GET /healthz` 200 + `ok`（最多 10s；不读被 Start-Process 持有的重定向文件）。
4. **预期内容哈希**：PC 侧从同一 fixture-server 拉取 `http://127.0.0.1:<P>/files/p1-chain.bin?size=<SIZE>&seed=7`（省略限速参数，内容与设备 URL 逐字节相同）到临时文件，核对长度 == SIZE，计算 SHA-256 写 `expected.sha256` 后删除临时文件。
5. **reverse**：`adb -s <serial> reverse tcp:<P> tcp:<P>`，并核对 `reverse --list` 含该映射；`$ReverseAdded` 标记仅在成功添加后置位。
6. **安装与启动**：`adb install -r <apk>`（要求 `ExitCode=0` 且输出含独立的 `Success` 行）→ 轮询 `adb shell pm path cn.xdownload.mobile.dev`（每 500ms，最多 15s）直到 `ExitCode=0` 且输出命中 `(?m)^package:\S+`（设备实际输出 `package:/data/app/.../base.apk`，`package:` 后是 APK 路径而非包名），判到即返回；`PACKAGE_VISIBLE` 日志行与 `preflight.txt` 的 `package_visible` 行均记录 `exit=<n>` 与去换行、截断约 200 字符的原始输出摘要，超时才按 `package_not_present_after_install` 失败；后续沿用该可见性结果 → `pm grant cn.xdownload.mobile.dev android.permission.POST_NOTIFICATIONS`（best-effort；记录权限态；若包尚未就绪短重试 3 次 × 500ms）→ `am force-stop` → `pm clear`（要求 `ExitCode=0` 且独立 `Success` 行）→
   `adb shell am start -W -n cn.xdownload.mobile.dev/cn.xdownload.mobile.MainActivity --es xdP1Url "http://127.0.0.1:<P>/files/p1-chain.bin?size=<SIZE>&seed=7&throttleBps=<BPS>"`（URL 以单引号包裹后传给设备 shell，避免 `&` 被设备 shell 拆开；首次若退出码非 0 或输出含 `Error:`/`Error type`/`Exception`/`Permission Denial`/`unable to resolve Intent`/`does not exist` 则短重试一次并记录，最终仍以 harness 日志/字节/哈希/通知为硬判据）。
7. **通知权限弹窗处理（窗口 5 修复；`am start -W` 之后、轮询 `p1-chain.log` 之前）**：轮询最多 10s（间隔 500ms）`adb -s <serial> shell uiautomator dump /sdcard/xd-perm.xml` + `adb -s <serial> shell cat /sdcard/xd-perm.xml`：
   - **根包校验**：dump 根节点（`hierarchy/node`）`package` 必须为 `com.android.permissioncontroller` 才视为弹窗出现；窗口是应用（如 `cn.xdownload.mobile.dev`）或解析失败/为空则继续轮询，10s 后记 `PERMISSION_DIALOG=not_found`。
   - **允许按钮解析**：只认包名为 permissioncontroller 且 `text`（或回退 `content-desc`）**精确等于「允许」**的节点（不做子串匹配：标题「是否允许…」也含“允许”）；要求 `clickable=true`、`enabled!=false`、`bounds` 匹配 `^\[x1,y1\]\[x2,y2\]$` 且 x2>x1、y2>y1；中心点 = `floor((x1+x2)/2), floor((y1+y2)/2)`（窗口 4 样例 `[589,2184][1068,2256]` → `(828,2220)`）。
   - **点击前前台断言（真机红线）**：`dumpsys window` 取**最后一个**带 activity 的 `mCurrentFocus=Window{... pkg/...}` 的包名（窗口 4 的 dumpsys 先输出 LAST ANR 段再输出当前焦点，故取最后一个；无匹配则回退 `dumpsys activity activities` 的 `topResumedActivity/mResumedActivity` 取最后一个）；该前台包名与 dump 根包必须**同时**为 `com.android.permissioncontroller`，否则只记录不点击。
   - **通知权限文案校验**：弹窗文本须含「发送通知」，或同时含「通知」与「XDownload」；其它权限弹窗（如位置/照片）一律不点击。
   - 全部条件满足才 `adb shell input tap <x> <y>`；点击后等待 600ms 重新 dump + 前台取证；弹窗仍在时最多再试一次（共 2 次，每次重新断言前台/重新解析；第 2 次文件加 `-2` 后缀）。点击前/后 XML 与前台摘要落盘：`perm-dialog-before.xml`、`perm-dialog-after.xml`、`perm-foreground-before.txt`、`perm-foreground-after.txt`。
   - 结果：`run.log` 记 `PERMISSION_DIALOG=<状态> attempts=<n> elapsedMs=<ms>`（另记 `PERMISSION_DIALOG_PROBE`/`PERMISSION_DIALOG_TAP` 过程行）；`result.json.resources.permissionDialog` / `permissionDialogAttempts`。状态取值：`not_found`（未出现，如 `pm grant` 已生效/系统无此弹窗）、`allowed`（点击后 dump 不再是 permissioncontroller 弹窗）、`allowed_dialog_still_present`（2 次点击后弹窗仍在）、`foreground_mismatch`、`present_without_allow`、`non_notification`、`allow_bounds_invalid`、`allow_not_clickable`、`tap_failed`、`allowed_after_state_unknown`、`error`（异常）。任何非 `allowed` 状态均不阻断流程，由后续原判据判定；绝不点击「禁止」或任何非「允许」节点。
   - **兼容性**：`pm grant POST_NOTIFICATIONS` 保留为 best-effort（不再作为弹窗路径前提）；`notificationExpected`（API<33 或 `POST_NOTIFICATIONS: granted=true`）、通知判定（仅认活动 `NotificationRecord`）、其余全部判据与收尾不变。
8. **轮询日志**：每秒 `adb shell run-as cn.xdownload.mobile.dev cat files/p1-chain.log`（EMUI 可能过滤 logcat，故以该文件为主证据），出现行首 `PASS`/`FAIL` 或 90s 超时结束；保存 `p1-chain.log`。首次见到 ` downloading ` 行时截 `screenshot-01-running.png`，结束时截 `screenshot-02-final.png`（`cmd /c adb exec-out screencap -p > file`，校验 PNG 魔数与 >1KB）。
9. **判据校验**（对末条 `PASS`/`FAIL` 的 taskId 过滤）：
   - 日志行均符合 8 列格式、时间戳单调；末条终态为 `PASS`。
   - 必含 `add → downloading → paused-frozen → resumed → completed`，时间戳顺序满足 `add ≤ downloading ≤ paused-frozen ≤ resumed ≤ completed`。
   - `downloading`：`state=downloading` 且 `completedBytes>0`。
   - `paused-frozen`：`state=paused`、`0<completedBytes<totalBytes`、`detail` 的 `stableMs≥2000`。
   - `resumed`：`state=downloading` 且 `completedBytes > paused-frozen.completedBytes`；`completed` 字节数大于 `resumed`。
   - `completed`：`state=completed`、`completedBytes==totalBytes==SizeBytes`。
10. **文件取证**：`run-as ... find files -type f` + `ls -l files/downloads`（落 `device-files.txt`），对 `files/downloads/` 下候选逐个 `sha256sum`（落 `sha256-device.txt`），要求存在哈希 == `expectedSha256` 的文件；记录 `deviceSha256`/`deviceFile`。
11. **通知检查**：`dumpsys notification --noredact`（全量 `dumpsys-notification.txt` + 过滤 `dumpsys-notification-filtered.txt`），命中条件：仅在当前活动的 `Notification List` 中，存在 `NotificationRecord` 块同时含 `pkg=cn.xdownload.mobile.dev` 与 `xd_tasks`（或 `add` 行记录的任务名）；`AppSettings` 里的已安装包及 `NotificationChannel{mId='xd_tasks'...}` 定义不计为通知已发布。中文正文受 Windows 控制台编码影响，不作为判据。API<33 或 `POST_NOTIFICATIONS` 已授予时通知缺失记 FAIL；API33+ 授权未成功时记 warning（`notificationExpected=false`）。
12. **补充证据（非硬判据）**：`fixture.log` 是否出现 `status=206` 且 `range=bytes=`（`range206Seen`），用于旁证续传 Range 请求。读取在 fixture-server 运行期以 `FileShare.ReadWrite|Delete` 共享方式打开；若仍遇 IOException，则在收尾停服后补读并回填 `result.json.resources.range206Seen`。
13. **失败取证**：`uiautomator dump` → `dump-layout-<tag>.xml`；`logcat -d -t 600` 过滤包名/引擎/harness tag → `logcat-<tag>.txt`；`dumpsys notification`；截图；保留 `p1-chain.log`。
14. **固定收尾（无论成败，`finally`）**：
    - 按本脚本 PID 精确停 fixture-server：`Get-CimInstance Win32_Process` 读回命令行，确认含 `fixture-server` 且 `--port <P>` 后才 `Stop-Process -Id <pid> -Force`；否则记 `fixture_server_skip`。
    - `adb reverse --remove tcp:<P>`（仅本端口，未使用 `--remove-all`），并核对 `reverse --list`。
    - `am force-stop cn.xdownload.mobile.dev` → `input keyevent KEYCODE_HOME` → `pm clear cn.xdownload.mobile.dev` → **`adb uninstall cn.xdownload.mobile.dev`**（LB 2026-12-20 新规）→ `pm list packages cn.xdownload.mobile.dev` 核对已不在机。
    - 全程不查询、不调用真实包 `cn.xdownload.mobile`；脚本内 `$Package` 为常量并在开场断言等于 `cn.xdownload.mobile.dev`。
    - 收尾动作与结果写 `cleanup.log`，问题项进 `result.json.cleanupIssues`；PASS 但收尾有问题时最终结果置 FAIL、退出码 1。
    - `coord_apply`/`coord_release` 由窗口 runner 另行执行，脚本不调用 coord。
15. **结果文件**：`result.json`（result/reason/timestamp/serial/port/package/sizeBytes/throttleBps/timeoutSec/outDir/terminal/resources{apk,apkSha256,apkSize,expectedSha256,fixturePid,notificationExpected,notificationFound,permissionDialog,permissionDialogAttempts,taskId,deviceSha256,deviceFile,range206Seen,uninstalled,cleanupIssues}）。

### 3.3 退出码

| 退出码 | 含义 |
|---:|---|
| 0 | 全部判据 PASS 且收尾无问题（或 `-WhatIf` 计划模式） |
| 1 | FAIL：判据未过 / 超时 / 异常 / 收尾失败 |
| 2 | ABORT：参数或主机校验失败、设备离线/锁屏/未唤醒、端口占用、fixture-server 未就绪等预检问题 |

### 3.4 证据目录文件

`run.log`、`preflight.txt`、`apk-info.txt`、`fixture.log`、`fixture-stdout.raw.log`、`fixture-stderr.raw.log`、`expected.sha256`、`install.txt`、`am-start.txt`、弹窗出现时 `perm-dialog-before.xml` / `perm-dialog-after.xml` / `perm-foreground-before.txt` / `perm-foreground-after.txt`（第 2 次尝试加 `-2` 后缀）、`p1-chain.log`、`dumpsys-notification.txt`、`dumpsys-notification-filtered.txt`、`device-files.txt`、`sha256-device.txt`、`screenshot-01-running.png`、`screenshot-02-final.png`、失败时 `dump-layout-*.xml` / `logcat-*.txt` / `screenshot-*.png`、`cleanup.log`、`result.json`。

## 4. 主机侧验证证据

- **PS 5.1 解析**：`powershell.exe` 5.1.19041.7940 `Parser::ParseFile` → `PARSE_ERRORS=0`；文件首 3 字节 `EF BB BF`。
- **`-WhatIf`**：`cha-chain-test.ps1 -WhatIf -Adb B:\dev\android-sdk\platform-tools\adb.exe -OutDir %TEMP%\xd-cha-whatif3` → `VERDICT result=WHATIF exit=0 reason=plan_only`；主机校验输出 `apk sha ok name=XDownload-Mobile-P1-W10-debug.apk size=68547707 sha256=F21CF5C3…`、`aapt ok package=cn.xdownload.mobile.dev`；未启动 node、未调用 adb。
- **fixture-server 主机冒烟**（不涉及设备）：`node mobile/tools/fixture-server/server.mjs --port 18766 --log-file ...` → `/healthz` 200；`GET /files/p1-chain.bin?size=6291456&seed=7` 返回 6291456 字节，SHA-256 `D65B2C1DF3CB7C8B5AAB9C61646E781A0EC1C80EF6762D3C9D793C7C6BF8B7BB`；手工带 `Range: bytes=1024-2047` 请求得到 `206`、`Content-Range: bytes 1024-2047/65536`，`fixture.log` 行含 `range=bytes=1024-2047 status=206`（脚本 `range206Seen` 判定口径与此一致）。
- **Gradle 构建**：构建前进程检查（按命令行含 `XDownload\mobile\android` 或 `assembleDebug` 的 java/go/gradle/cmd 过滤，排除自身）→ `XDOWNLOAD_BUILD_PROCS=0`；`cd XDownload\mobile\android; .\gradlew.bat :app:assembleDebug :app:testDebugUnitTest --console=plain` → **退出码 0**（日志 `build/w10-chain-gradle.log`）。两轮：首轮（新增 harness 后）`BUILD SUCCESSFUL in 10s`、`46 actionable tasks: 8 executed, 38 up-to-date`；末轮（仅修改 harness 注释）`BUILD SUCCESSFUL in 4s`、`46 actionable tasks: 1 executed, 45 up-to-date`，APK 字节未变。测试结果 XML：`tests=6 failures=0 errors=0 skipped=0 time=0.116`。
- **新 APK**：`app/build/outputs/apk/debug/app-debug.apk` → 复制为 `build/apk/XDownload-Mobile-P1-W10-debug.apk`，**68,547,707 bytes**，SHA-256 **`F21CF5C35967FC3A6CA96218CBE9E06BE9B61EEBF6D47936757D853CD59C3B29`**（时间 `2026-12-20T09:43:02+08:00`）；`aapt dump badging`：`package: name='cn.xdownload.mobile.dev' versionCode='2000000' versionName='2.0.0-dev'`，`launchable-activity: cn.xdownload.mobile.MainActivity`。APK 内 `classes3.dex` 含 `P1ChainHarness` / `xdP1Url` 字符串（zip 解包扫描）。`build/SHA256SUMS.txt` 的 APK 条目已更新为该哈希/大小。
- **旧产物说明**：W-10 第一增量 APK（68,700,295 bytes，`71016B4E…`）已被本轮新构建替换，仅作历史记录；`build/native/*.so` 未重建、哈希未变（`SHA256SUMS.txt` 中 .so 与 symbols 条目保持原值）。
- **2026-12-20 CH-A 首链脚本文件锁修复**：根因=旧脚本在 fixture-server 启动后读取 `Start-Process -RedirectStandardOutput` 重定向目标（子进程持有写句柄）→ Windows IOException，尚未进入 adb reverse/安装/am start。修复：就绪只走 HTTP `/healthz`（最多 10s）；重定向改到 `fixture-stdout.raw.log`/`fixture-stderr.raw.log` 且运行期不读；`fixture.log` 以 `FileShare.ReadWrite|Delete` 共享读，失败则停服后补读；新增 `-HostPreflightOnly`。自测：PS 5.1 `PARSE_ERRORS=0`、首 3 字节 `EF BB BF`；`-WhatIf` → `VERDICT result=WHATIF exit=0 reason=plan_only`；`-HostPreflightOnly -Port 18767 -Adb no-such-adb-should-not-be-called` → `fixture healthz ok via http`、`expected content size=6291456 sha256=D65B2C1D…`、`fixture.log shared-read ok`、`VERDICT result=HOSTPREFLIGHT exit=0`，fixture pid 已停、无残留 node fixture 进程。
- **2026-12-20 CH-A 首链脚本安装后包可见性判定修复（第三次窗 `req-mxv76we8-ud6mnn`）**：根因=旧正则把 `pm path` 输出期待成 `package:<包名>`，但设备实际输出为 `package:/data/app/~~xxxx==/cn.xdownload.mobile.dev-.../base.apk`（`package:` 后是 APK 路径，不是包名）→ 正则永不匹配；此前“华为时序差/15s 等待不足”的归因撤回。事实：`adb install -r`=Success、logcat 证包已装、收尾 `pm clear`/`uninstall` 均 Success。修复：①可见性正则改为 `(?m)^package:\S+`，保留 `ExitCode -eq 0` 与 500ms × 15s 等待/重试结构，判到即返回；②`PACKAGE_VISIBLE` 日志行与 `preflight.txt` 写入 `ExitCode` 及去 CR/LF、截断约 200 字符的原始 `pm path` 输出摘要；③复核其它输出解析：install/pm clear 的 `Success` 改为独立行锚定并带退出码，`Test-GrantSuccess` 补充 `Permission Denial`/`not a changeable permission`，`am start` 失败判定纳入退出码、`Error type`、`Permission Denial`、`unable to resolve Intent`、`does not exist`，通知检查仅认活动 `NotificationRecord`、排除 `AppSettings` 中 `xd_tasks` channel 定义的假阳性，`run-as cat` 与 `sha256sum` 输出正则复核未见同类错误。自测：PS 5.1 Parser 0 错、BOM `EF BB BF`；23 项主机单测全 PASS（样例 `package:/data/.../base.apk` 新正则 True、旧正则 False）；`-WhatIf` 与 `-HostPreflightOnly` 退出码 0（不调用 adb/不碰设备）。
- **2026-12-20 CH-A 首链脚本通知权限弹窗处理（窗口 4 `req-mxv7hrdw-tb6mzj` 唯一 FAIL `completion_notification_not_found`）**：事实=除通知外全链路 PASS（`p1-chain.log` 21 行 8 列单调、末行 PASS、设备文件 SHA-256 匹配、fixture 206 行、两张截图）；华为设备首次启动弹 `com.android.permissioncontroller` 通知权限弹窗（文本「是否允许“XDownload 下载器”发送通知？… 禁止 允许」），`dumpsys notification` AggregatedStats 为 `numEnqueuedByApp=2 / numPostedByApp=0 / numBlocked=2`，`pm grant POST_NOTIFICATIONS` 在该 Android 12/EMUI 上未生效。修复（仅脚本 + 本文件）：在 `am start -W ... xdP1Url` 之后、轮询 `p1-chain.log` 之前新增 `Invoke-PermissionDialogStep`（步骤 7）：`uiautomator dump /sdcard/xd-perm.xml` + `cat` 轮询最多 10s；解析纯函数 `Get-PermissionDialogAnalysis`/`Get-PermissionDialogDecision` 要求根包与前台焦点（`dumpsys window` 最后一条 `mCurrentFocus`，回退 `dumpsys activity activities`）均为 `com.android.permissioncontroller`、通知权限文案、精确「允许」节点（clickable+enabled、bounds 合法），才 `input tap` 中心点；最多 2 次；点击前/后 XML 与前台摘要落盘；未出现→`PERMISSION_DIALOG=not_found`，任一条件不满足→记录状态且绝不点击；`notificationExpected`/通知判定/全部判据/收尾不变。
  - 自测（主机侧，不调用 adb）：`powershell.exe` 5.1 `Parser::ParseFile` → `PARSE_ERRORS=0`；脚本首 3 字节 `EF BB BF`（1242 行）。`-SelfTest`（样例窗口 4 `dump-layout-fail.xml`）→ `SELFTEST result=PASS pass=14 fail=0 total=14`：根包 `com.android.permissioncontroller`、通知文案识别、允许按钮 bounds `[589,2184][1068,2256]`/中心 `(828,2220)`、前台不匹配/无允许/非通知权限/根包不符/畸形 XML/空 XML/bounds 非法/按钮不可点/焦点解析（含窗口 4 dumpsys 先 ANR 后当前焦点的最后匹配）全部按预期 skip 或 allow。`-WhatIf` → `VERDICT result=WHATIF exit=0 reason=plan_only`。`-HostPreflightOnly -Port 18767 -Adb no-such-adb-should-not-be-called` → `VERDICT result=HOSTPREFLIGHT exit=0 reason=fixture_health_ok`，fixture pid 已停。
  - 未验证项：本修复只在主机侧用窗口 4 的 dump 样例验证解析/判定，**真机时序（弹窗出现延迟、uiautomator dump 耗时/取到其他窗口、点击后弹窗消失、权限生效后的通知发布）仍待下一 CH-A 窗口验证**；若 `uiautomator dump` 在弹窗动画期间返回失败，脚本继续轮询最多 10s 后记 `not_found`，由原判据判定。

## 5. 排除项（未采用方向与依据）

- **未通过 Compose 内的 `TasksViewModel` 实例触发 add/pause/resume**：`viewModel()` 只在 `XdRoot` 的 composable 作用域内可用，harness 要在此之外按 Intent 触发；读代码确认 `TasksViewModel.addTasks/pause/resume/retry` 全部是 `repository.addTasks` / `performAction` 的单行委托，故直接调用 `AppContainer.taskRepository`（真实类型 `EngineTaskRepository`）与 UI 走同一仓库入口、同一 `EngineClient`/AIDL/引擎，没有绕过仓库。若改成把 VM 提升到 Activity 字段会改动导航/组合结构，超出 harness 所需。
- **未走 `MockTaskRepository`**：`AppContainer.USE_MOCK_ENGINE=false`，`taskRepository` 实为 `EngineTaskRepository`；harness 对类型做 `as?` 校验，非真实仓库直接 `FAIL reason=repository_unavailable`，避免 mock 伪造 PASS。
- **未用 logcat 作主证据**：EMUI 可能过滤日志，按任务要求以 `run-as ... cat files/p1-chain.log` 为主；logcat 仅作失败附加证据。
- **未在 PC 侧重写 xorshift32 算法**：直接用 HTTP 从同一 fixture-server 拉取同 `size+seed` 内容算 SHA-256，避免算法复刻偏差；已实测哈希与 Range 206。
- **未用 `adb reverse --remove-all` / 未碰真实包**：reverse 仅按 `tcp:<P>` 移除；脚本所有包操作只针对常量 `cn.xdownload.mobile.dev`，无任何 `cn.xdownload.mobile` 命令（`Select-String` 自检仅出现在注释/说明文本）。
- **未用 `[CmdletBinding(SupportsShouldProcess)]` 的自动 `-WhatIf`**：实测自动 `$WhatIfPreference` 会把 `Get-FileHash`、`New-Item`、`Add-Content` 一并抑制，导致主机校验取不到 `Hash` 属性并中止；改为自定义 `[switch]$WhatIf` + `$script:PlanOnly`，`-WhatIf` 下主机校验与日志照常，设备/服务动作只打印计划。
- **排除“华为设备包注册时序差 / 15s 等待不足”**（第三次窗）：`Wait-PackageVisible` 轮询 26 次仍 `visible=false` 并非包尚未注册；旧正则要求 `package:` 后紧跟包名，而 `pm path` 实际输出 `package:/data/app/.../base.apk`，瞬时与轮询均不可能命中。依据：设备实际输出与旧正则单测（样例旧正则 False、新正则 True）；logcat 与收尾 `pm clear`/`uninstall` 成功均证包已存在。

## 6. 已知限制 / 未执行项

1. **真机未执行**：未开设备，无 CH-A 实测结果。待窗口 runner 获批并 `coord_apply` 后运行脚本；`coord_release` 由 runner 负责。
2. **预检字段的 ROM 差异**：`dumpsys power` 的 `mWakefulness=Awake` 与 `dumpsys window` 的锁屏字段取自 Android 10 常见输出；若 Mate40 Pro/EMUI 输出字段不同，脚本按“保守失败”ABORT，需按 `preflight.txt` 实际内容调整正则后再开窗。
3. **通知命中判定**：依赖 `dumpsys notification --noredact` 文本含包名与 `xd_tasks`（或任务名）；不同 ROM 的 dumpsys 排版若不含这些 ASCII 标识，需据实机输出补充匹配。API33+ 设备依赖 `pm grant` 成功才把通知缺失记 FAIL（`notificationExpected` 口径未变）。通知权限弹窗已由步骤 7 处理（仅 permissioncontroller 前台通知弹窗点「允许」），但窗口 4 之后尚未在真机重新验证：弹窗出现延迟、`uiautomator dump` 耗时/失败、点击后系统是否真正授权并发布通知均受设备时序影响，待下一 CH-A 窗口确认。
9. **权限弹窗处理的状态语义**：`PERMISSION_DIALOG=allowed` 只表示点击后 dump 不再是 permissioncontroller 弹窗（不直接证明通知发布成功）；`not_found` 可能是权限早已授予（无弹窗）、系统无该弹窗或 10s 内未取到弹窗，后续仍按 `notificationExpected` + 活动 `NotificationRecord` 判通知；`uiautomator dump` 与 `dumpsys window` 的首次调用有秒级开销，可能拉长 `am start` 到开始轮询日志的间隔（日志文件持久保留，不影响已写行）。
4. **设备文件定位**：假设引擎落盘在 `<filesDir>/downloads/` 且 `run-as ... find files -type f` 可用（设备若缺 `find`，`device-files.txt` 仍保留 `ls -l files/downloads` 输出供人工定位）。候选仅取 `files/downloads/` 下路径。
5. **限速/时长**：fixture-server 限速受 Node 调度抖动影响；脚本要求 `SizeBytes/ThrottleBps` 在 9–22s，默认 6 MiB / 512 KiB/s ≈ 12s。若实机下载时间偏离导致 90s 内未完成，先看 `p1-chain.log` 的失败原因再调 `-ThrottleBps`/`-SizeBytes`/`-TimeoutSec`。
6. **harness 状态机边界**：暂停冻结要求连续 ≥2s；暂停时若已到 total 直接 FAIL（无续传空间）；状态短暂离开 `paused` 会重置冻结窗口。冻结判据允许暂停后 1 次字节落盘（按 1Hz 契约），窗口内多次变化则重置计时并在 15s 超时。
7. **脚本依赖**：主机需 `node`；`adb` 不在 PATH 时需 `-Adb` 指定；`aapt` 从 `ANDROID_HOME\build-tools\<最新>\aapt.exe` 或 PATH 查找。
8. **未做**：未添加 Compose UI 指示条（可选项，跳过以保持 UI 代码改动最小）；未为 harness 写 JVM 单测（依赖 Android Context/真实引擎，需仪器/真机）；未修改 `mobile/contracts`、`internal/`、桌面。

## 7. 自检

- 禁用词自检：对本轮修改的 `cha-chain-test.ps1` 与本文件做字面量检索（不区分大小写，词表按任务单给定的 14 项中英文禁用词，文档内不复写词面），命中 0 条（详见交付回报）。
- 改动范围（窗口 4 弹窗修复）：仅 `mobile/android/scripts/cha-chain-test.ps1`（851 → 1242 行）与 `mobile/docs/p1/w10-chain-harness.md`；未改 harness/引擎/契约/APK；未开真机、未执行任何 adb 设备命令；`-SelfTest`/`-WhatIf`/`-HostPreflightOnly` 均为主机侧动作。
