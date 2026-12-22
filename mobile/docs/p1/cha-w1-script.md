# CH-A W1 窗口脚本（cha-w1-test.ps1）

- 日期：2026-12-20
- 范围：仅新建 `mobile/android/scripts/cha-w1-test.ps1`（由 `cha-hostops-test.ps1` 复制改造）与本文件；原脚本 `cha-hostops-test.ps1` 保持原哈希 `446A9B9C…F922810`（2,385 行）；APK、`P1ChainHarness.kt`、冻结件 `cha-chain-test.ps1` 均未修改；未开真机、未执行 adb 设备命令。
- 受测 APK 仅当前件：`mobile/android/build/apk/XDownload-Mobile-P1-W10-hostops-fixed-debug.apk`，68,617,323 bytes，SHA-256 `8B7AB2572A744806C34055F96A4E5AC197A356F4B471E9D63D5ED940B5A79734`（已核对 `build/SHA256SUMS.txt` 同值）。
- **W1 不含 R2**：当前 APK 的 settings UI 未接线，R2（`defaultTargetRef` / private 删除）留待含 W-09 设置接线的下一 APK。

## 1. 脚本产物与参数

| 项 | 值 |
|---|---|
| 路径 | `mobile/android/scripts/cha-w1-test.ps1` |
| 行数 / bytes | 3,413 行 / 225,677 bytes（2026-12-20 超时/离线短路修复后） |
| SHA-256 | `6ED3EE5054D1F8E246C6BEC4FF615C34E55645551C894B6AB830C3F72970633B` |
| 编码 | UTF-8 with BOM（前 3 字节 `EF BB BF`） |
| 默认证据目录 | `mobile/docs/p1/evidence/cha-w1-<yyyyMMdd-HHmmss>/`（`-OutDir` 可指定） |
| 默认 APK | `mobile/android/build/apk/XDownload-Mobile-P1-W10-hostops-fixed-debug.apk` |
| 默认预期 SHA 来源 | `-ExpectedSha256` 为空时读 `build/SHA256SUMS.txt` 同名条目（当前命中 `8B7AB257…A79734`） |
| 收尾 | 停 fixture、仅 `adb reverse --remove tcp:<port>`、force-stop、HOME、`pm clear`、`adb uninstall cn.xdownload.mobile.dev`、清理全部公共测试文件（含同名变体）、核对 `pm list packages` 仅真实包 `cn.xdownload.mobile`；真实包零操作 |
| 包常量 | 仅 `cn.xdownload.mobile.dev`；脚本内无 `--remove-all` |

新增/保留参数：

| 参数 | 默认 | 说明 |
|---|---|---|
| `-Apk` | 上述 fixed APK | 传其它 APK 时须同时核对 `-ExpectedSha256` 或 `SHA256SUMS.txt` 条目 |
| `-ExpectedSha256` | 空 | 空则读 `SHA256SUMS.txt`；窗口建议显式传 `8B7AB257…A79734` |
| `-OutDir` | `cha-w1-<时间>` | 证据目录 |
| `-TargetRef` | `mediastore:downloads` | 公共目标 |
| `-PublicDirName` | `p1-chain.bin` | 公共测试文件名；同名变体为 `p1-chain (N).bin` |
| `-SameNameSecondRun` | `$true` | R6b 第二次运行开关（默认开） |
| `-SkipSecondRun` | 未指定 | 跳过第二次运行（优先于 `-SameNameSecondRun`） |
| `-WhatIf` | — | 仅主机校验与计划打印；不启动 fixture、不执行设备命令 |
| `-HostPreflightOnly` | — | 仅主机预检（fixture + /healthz + 预期哈希 + 共享读 fixture.log）；不调用 adb |
| `-SelfTest` | — | 纯函数单测（含 adb 超时参数解析/超时结果对象/设备离线判定/Windows 参数转义）；不调用 adb、不启动 fixture |

保留的既有能力：APK 哈希/包名/Activity 校验、设备预检、fixture-server、`pm grant`、通知权限弹窗精确处理、主链日志序列校验、公共三证（行存在 / `is_pending=0` / SHA-256 等于预期）、私有目录同名探针、完成通知、`run.log`/`result.json`/证据文件、失败取证、全套收尾与 `cleanupIssues`。

## 2. 本轮增量

### 2.1 R5 进度通知（非硬判据）

- 保留 downloading 期间重试抓取：仅当 `p1-chain.log` 最后一条状态行的 state 为 `downloading` 且未到 PASS/FAIL 时抓取；miss 继续重试，命中即停，单窗口最多 12 次；每次写 `run.log`：`progress_notification=hit|miss capture_exit=N attempt=N dev_records=N keyword=True|False`。
- 命中另存 `dumpsys-notification-progress-hit.txt`；始终保留 `dumpsys-notification-progress.txt`、`-attempt1.txt`、`-filtered.txt`。
- 命中时从活动 `NotificationRecord` 块提取 `id=` 与 `android.text=String (...)`，写入 `result.json`：`progress_notification`（`status/attempts/record_id/text/title/hit_file`）与 `resources.progressNotificationRecordId` / `resources.progressNotificationText`。
- 判据口径不变：进度通知仍为可选证据，不进硬判据，不影响 PASS/FAIL/退出码。

### 2.2 R6a downloading 期间 pending 可见性（观测证据，非硬判据）

- 触发：轮询 `p1-chain.log` 首次出现 `^\d+ downloading ` 行且尚未到 PASS/FAIL（仅执行一次）。
- 主机执行：
  1. `adb shell content query --uri content://media/external/downloads --projection _id:_display_name:relative_path:_size:_data:is_pending`（固定使用 `_size`，由 `Get-MediaStorePublicQuery` 校验投影并按 `QueryOk` + 文本错误判定查询失败）；
  2. `adb shell ls -l /sdcard/Download/XDownload/`。
- 写入 `result.json.resources.pendingVisibilityDuringDownload`：`observedAt/status/queryOk/queryExitCode/failureDetail/projection/rows/p1ChainRows/pendingSeen/visible/lsExitCode/names/sizes`；原始证据写 `pending-visibility-during-download.txt`。
- `status`：`query_failed`（查询失败，如实记录，不记 PASS）、`p1_chain_row_visible`、`no_p1_chain_row`。pending 期默认查询预期 0 行，脚本只记录设备实际；本项不进入硬判据。
- 完成后公共三证复查询沿用既有 `Get-PublicTargetSnapshot` 逻辑。

### 2.3 R6b 同名冲突（第二次运行，默认开启）

- 前置：首次 harness 链路 PASS 且公共三证通过；首个公共文件保留。
- 流程：
  1. `adb shell am force-stop cn.xdownload.mobile.dev`（仅 force-stop，不清数据；EMUI 权限与数据分开，保留通知授权/应用数据，进程重启使 `P1ChainHarness` 的 static `AtomicBoolean` once 守卫重置）；
  2. 读代码确认 `P1ChainHarness.ChainLog` 以 `FileOutputStream(file, true)` 追加写（`P1ChainHarness.kt:339-344`），故先 `run-as dev rm -f files/p1-chain.log` 并回读确认清空；清空失败时由 `Select-ChainLogRunSegment` 按首轮行数取尾部（`logReset=false`）；
  3. 同 URL、同 `xdP1Target` 再 `am start -W`（`am-start-second.txt`）；
  4. 轮询第二段日志直到 `PASS`/`FAIL` 或超时（`p1-chain-second.log`）；
  5. 第二次 PASS 后每 500ms、最多 15s 等待公共查询出现 2 行（原文件 + 系统自动改名文件，如 `p1-chain (1).bin`）；逐行记录 `_display_name`、`is_pending`、`_size`、`_data`、实际路径、设备 SHA-256；非 PASS 时取一次现场，不预设结果；
  6. 判据（硬判据，启用时）：`rowsBefore=1`、第二次 `PASS`、`rowsAfter=2`、存在原始名行与同名变体行、两行 `is_pending=0`、size 等于预期、SHA-256 等于预期、路径可见；MediaStore 报错、name 冲突或第二次 FAIL 均按实际记入 `hostops_criteria.failures`（`same_name_*`）；
  7. 成功/失败后均调用 `Invoke-PublicArtifactCleanup` 清理两条公共文件（按 `_id` `content delete` + `rm -f` 行路径与目录扫描到的变体路径），并核实行 0/文件不存在；`sameName.cleanup` 记录行，最终 `cleanupIssues` 记录残留。
- `result.json.sameName`：`status/rowsBefore/rowsAfter/names/secondPass/reason/rows/queryOk/queryFailureDetail/terminal/logReset/logLines/criteria/cleanup`。`rows[]` 每项含 `id/display_name/is_pending/size/data/path/sha256/sha256Method`。
- 跳过时：`-SkipSecondRun` → `status=SKIPPED, reason=skipped_by_SkipSecondRun`；`-SameNameSecondRun $false` → `disabled_by_SameNameSecondRun_false`；非公共目标 → `not_applicable_public_target`；首次判据失败 → `first_run_criteria_failed`。跳过不进入硬判据。

### 2.4 清理扩展

- `Select-PublicMediaRows -IncludeSameNameVariants` 匹配 `p1-chain.bin` 与 `p1-chain (N).bin`；
- `Invoke-PublicArtifactCleanup` 清理原始名与全部同名变体：按 `_id` `content delete`，`rm -f` 行 `_data` 路径、默认路径及目录扫描到的变体路径；回读 MediaStore 行数、逐路径 `ls`、目录变体文件数，任一非 0 即 `public_test_file_remaining=True`；
- `cleanupIssues` 沿用 `Invoke-Cleanup` 的坏行过滤；预清理也会清掉上一窗残留的同名变体。

## 3. 主机 SelfTest 新增（47–58）

| 用例 | 内容 |
|---|---|
| 47 | R5 进度通知活动 dev 块提取 `RecordId=1480851457`、正文 `下载中 · 1 个任务 · 512 KB/s`、标题；静态块不提取 id/正文 |
| 48 | R6a 观测字段：0 行 + ls 可见 → `no_p1_chain_row`；provider 错误 → `query_failed`（queryOk=false）；`is_pending=1` 行 → `p1_chain_row_visible/pendingSeen` |
| 49 | R6b 同名行：原始名 + `(1)` + `(12)` 命中 3 行，裸查询只 1 行；`(x)`、`.apk`、前缀名、其它目录不命中 |
| 50 | R6b 判据：两行完整 → PASS；改名行 sha 错 → `same_name_renamed_sha256_mismatch`；仅 1 行 → `same_name_rows_after_not_2=1` + `same_name_renamed_row_missing`；第二次非 PASS；查询失败 |
| 51 | 二次启动日志取段：重置时整段；追加时按首轮行数取尾部；无新增返回空 |
| 52 | 两条清理目标：`_id` 800/805 与两条 `_data` 路径；`other.bin` 不命中 |
| 53 | `Quote-RemoteShellPath` 基础变体：`p1-chain.bin`、`p1-chain (1).bin`、`my file (2).bin`、`it's.bin`（输出 `'it'\''s.bin'`） |
| 54 | `Quote-RemoteShellPath` 设备路径样例：`/storage/emulated/0/...`、`/sdcard/...`、反斜杠与中文路径；`sha256sum`/`rm -f`/`ls -l` 命令拼接 |
| 55 | `Get-AdbTimeoutMs` 超时参数解析：默认 30000；install/pull/content query/pm path/getprop 60000；logcat/uiautomator dump/dumpsys/screencap 15000（≤20000） |
| 56 | `New-AdbResultObject` 超时结果对象：`TimedOut=true`、`ExitCode=124`（非 0）、`Text/Lines` 含 `TIMEOUT`；正常结果保持 `.Lines/.Text/.ExitCode`；启动失败 `ExitCode=-1` 且含 `ADB_ERROR` |
| 57 | 设备离线短路判定：`devices` 输出含目标 serial 且 state=device 才在线；无 serial、其它 serial、offline、unauthorized、空输出均判离线 |
| 58 | Windows adb 参数转义：单参数、空格、引号、尾反斜杠、含单引号的远程 shell 命令串 |

## 4. 主机侧验证（本机，无设备命令）

- PS 5.1 Parser：`PARSE_ERRORS=0`；首 3 字节 `EF BB BF`。
- `-SelfTest`（`powershell.exe` 5.1，`-OutDir %TEMP%\xd-w1-selftest-fix`）：`SELFTEST result=PASS pass=54 fail=0 total=54`，`EXIT=0`。
- `-WhatIf -Adb B:\dev\android-sdk\platform-tools\adb.exe -OutDir %TEMP%\xd-w1-whatif-fix`：`VERDICT result=WHATIF exit=0 reason=plan_only`，`WHATIF_EXIT=0`；打印 R5/R6a/R6b 计划，未启动 fixture、未执行设备命令。
- `-HostPreflightOnly -Port 18767 -Adb no-such-adb-should-not-be-called -OutDir %TEMP%\xd-w1-hostpre-fix`：`VERDICT result=HOSTPREFLIGHT exit=0 reason=fixture_health_ok`，`HOSTPREFLIGHT_EXIT=0`；`fixture_server_stopped pid=15736 verified_cmdline=true`；18767 监听数 0；未调用 adb。
- 原脚本 `cha-hostops-test.ps1` 哈希核对为 `446A9B9C…F922810`（与改造前一致）；APK 默认路径/哈希核对为 `8B7AB257…A79734` / 68,617,323 bytes。

## 5. 排除项与未决项

排除项：

- R2 未纳入 W1：当前 APK 的 settings UI 未接线；按计划留待含 W-09 设置接线的下一 APK。
- 原 `cha-hostops-test.ps1`、APK、`P1ChainHarness.kt`、冻结件均未触碰（脚本哈希与文件 mtime 前后核对；本轮写入仅新脚本与本文件）。
- 未执行任何 adb/hdc 设备命令、未启动真机窗口、未申请或占用 CH-A。

未决项：

1. R5 进度通知正文真实命中仍待 CH-A 窗口；若再次 miss，按 `run.log` 的 `attempt/dev_records/keyword` 与 `dumpsys-notification-progress-attempt1.txt` 区分登记时序与文案问题。
2. R6a pending 期默认查询行数、`ls` 可见性以设备实际为准（本脚本只记录，不预设 PASS）。
3. R6b 同名文件是否由系统自动改名为 `p1-chain (1).bin`、以及第二次 add/下载是否被引擎或 MediaStore 驳回，均以窗口实际为准；失败会记入 `sameName` 与 `hostops_criteria.failures`。
4. 第二次运行仅 force-stop、不清数据；若窗口实际观察到权限弹窗或进程残留，按 `run.log`/`am-start-second.txt` 记录后再评估。

## 6. 禁用词自检

对本文件与新脚本全文按任务给定的禁用词表逐词做字面扫描，0 命中（范围：`cha-w1-test.ps1` + 本文件；维度：字面量）。本轮引号修复后复核仍为 0 命中。

## 7. 修复轮次：含括号/空格路径 shell 引号（2026-12-20 12:19–12:21）

- 证据窗口：`mobile/docs/p1/evidence/cha-w1-20261220-1216/`（R6b 第二次链 PASS、公共行 2 条；脚本对含括号路径未引用，`ls`/`sha256sum` 报 `/system/bin/sh: syntax error: unexpected '('`，cleanup `rm` 同名变体 exit=1）。
- 新增纯函数 `Quote-RemoteShellPath`（脚本 189–193 行）：按 POSIX sh 单引号规则返回 `'...'`，路径内单引号替换为 `'\''`，空格、括号、反斜杠、中文按字面保留。
- 设备侧路径统一经该函数并以单条远程命令串传给 `Invoke-Adb`（不再是多参数直拼）：
  - 公共目标快照 `ls`：1197 行；同名快照 `ls`：1289 行；
  - 公共文件 SHA：1088 行（`sha256sum`），1100–1101 行（`exec-out cat` 回退）；R6b 私有文件 SHA：2791 行；
  - 公共清理 `ls`/`rm`：1487、1507、1518、1523 行；R6a 目录 `ls`：2626 行；
  - 私有目录探针 `test -f`：2776–2781 行；链日志 `run-as rm/cat`：1370、1372、1396、2612 行；
  - 权限/失败 dump 与 `cat`：1725、1728、2242、2245 行。
- 判据未放宽：`Get-SameNameRowCriteria` / `Get-SameNameRowsAssessment` 保持原样，第二条仍要求 SHA 等于主机预期；`same_name_renamed_sha256_missing` / `same_name_renamed_path_missing` 仍只在引用修复后取不到时判 FAIL；cleanup `rm` 失败仍记 `public_cleanup_error` 并进 `cleanupIssues`。
- SelfTest：新增 53（普通名/`(1)`/空格/单引号）与 54（设备路径样例/反斜杠/中文/命令拼接）；`SELFTEST result=PASS pass=54 fail=0 total=54`，`SELFTEST_EXIT=0`。
- 静态校验：PS 5.1 Parser `PARSE_ERRORS=0`；首 3 字节 `EF BB BF`；脚本 SHA-256 `3FF62E244145A8E7B4CAC485889E7BC99F2BF092B4AB90A76C84459C4D4D510A`，205,004 bytes，3,068 行。
- 本轮仅修改 `cha-w1-test.ps1` 与本文件；APK、`P1ChainHarness.kt`、其它脚本未改动；未开真机、未执行 adb 设备命令。
- 未决项：需在下一次 CH-A 窗口重跑 W1，复验 R6b 同名变体 sha/ls 获取成功、判据转 PASS、cleanup 的 `rm -f` 对 `p1-chain (1).bin` 返回 exit=0。

## 8. 修复轮次：adb 调用超时与设备离线短路（2026-12-20 12:28–12:40）

- 事实与证据：`mobile/docs/p1/evidence/cha-w1-20261220-1222/`（`run.log`、`hang-evidence.txt`、`cleanup.log`、`install.txt`）。W1 重跑（req-mxvcai0f-k0o6tg）12:23:15 `adb install -r` 时设备 USB 掉线；`run.log` 显示 install exit=1 且错误为空，随后 dumpLayout exit=1 device not found；`hang-evidence.txt` 显示 `adb -s PQY0221128016894 logcat -d -t 600` 无超时挂起 >240s，被 runner 终止；`cleanup.log` 记录设备离线、fixture 已停、未执行设备侧清理。
- 修改范围：仅 `mobile/android/scripts/cha-w1-test.ps1` 与本文件；APK、其它脚本、`P1ChainHarness.kt` 未触碰；未开真机、未执行 adb 设备命令。

### 8.1 Invoke-Adb 超时（脚本 156–373 行）

- 156–187：`ConvertTo-Win32Argument` / `ConvertTo-Win32ArgumentLine`，按 Windows 命令行规则转义，保证 `shell` 远程命令串与含空格/括号路径不被拆参。
- 189–210：`Get-AdbTimeoutMs` 纯函数：默认 30000ms；`install`/`pull`/`shell content query`/`shell pm list|path`/`shell getprop` 60000ms；`logcat`/`exec-out`/`shell dumpsys`/`shell uiautomator ...`/`shell ... cat` 15000ms（≤20000ms）。
- 212–251：`New-AdbResultObject` 保持既有 `.Lines/.Text/.ExitCode` 形状，新增 `.TimedOut/.TimeoutMs/.ElapsedMs`；超时 `.ExitCode=124`（非 0）、`.Text/.Lines` 含 `TIMEOUT`；启动失败 `.ExitCode=-1` 且含 `ADB_ERROR`。
- 253–360：`Invoke-AdbProcessCore` 用 `System.Diagnostics.Process`（`ProcessStartInfo` 重定向 stdout/stderr，异步读取）替代 PS 5.1 `& adb`；`WaitForExit(TimeoutMs)` 超时后 `Kill()`，并以 `Stop-Process -Id -Force` 兜底；任何启动/读取异常转为失败结果对象，不向调用方抛出未捕获异常。
- 350–373：`Invoke-Adb` 默认 `-TimeoutMs 30000`（未显式传参时按 `Get-AdbTimeoutMs` 取类别值）；`Invoke-AdbBinaryToFile` 为截屏与 `exec-out cat` 提供同样的超时/Kill。
- 调用点：安装显式 `-TimeoutMs 60000`（2861 行）；`Wait-PackageVisible` 的 `pm path` 10000ms（1079 行）；preflight `get-state` 10000ms（2798 行）；失败取证 dump/cat/logcat 显式 15000ms（2541–2551 行）；`Save-Screenshot` 改走二进制封装 15000ms（1223 行）；`Get-DevicePublicFileSha256` 的 `exec-out cat` 改走二进制封装 15000ms（1338 行）。其余调用由类别映射取 30000/60000/15000ms。
- 既有调用方兼容：`.ExitCode/.Lines/.Text` 字段仍在；超时按非 0 退出码与 `TIMEOUT` 文本进入各调用方失败分支。

### 8.2 设备离线短路（脚本 377–400、2533–2596、2861–2875、3337 行）

- 377–400：`Test-AdbDeviceOnlineFromOutput` 纯函数解析 `adb devices` 输出，仅当目标 serial 行存在且 state 精确为 `device` 判在线；无 serial、其它 serial、`offline`、`unauthorized`、空输出均判离线。`Test-AdbDeviceOnline` 调用 `adb devices`（10000ms 超时），命令失败或超时同样判离线。
- 失败取证（`Get-FailureExtras`，2533 行起）：先调用 `Test-AdbDeviceOnline`；离线时写 `DEVICE_OFFLINE` 到 `run.log`，直接返回，跳过 `uiautomator dump`、`cat`、`logcat -d -t 600`、通知 dump 与截屏。
- 清理（`Invoke-Cleanup`，2567 行起）：先停 fixture 进程（本地），再清理本地临时文件 `public-read.tmp`/`expected.bin`；随后检测设备，离线时向 `cleanup.log` 与 `run.log` 写 `DEVICE_OFFLINE` 并记 `device_cleanup_not_executed reason=DEVICE_OFFLINE`，跳过 `reverse --remove`、`force-stop`、`KEYCODE_HOME`、`pm clear`、`uninstall`、包列表查询与公共文件清理；在线时沿用原清理流程。
- 安装失败（2861 行起）：安装结果失败（非 0 退出码、超时或缺少 `Success`）后先调用 `Test-AdbDeviceOnline`；离线时写 `ABORT:DEVICE_OFFLINE` 并抛出前缀为 `ABORT:DEVICE_OFFLINE` 的失败原因；catch 分支（3337 行）识别该前缀，置 `ABORT`/exit 2 且不进入失败取证；在线时保持原 `install_failed` → FAIL(exit 1) 流程。
- WhatIf 计划日志新增 adb 超时/离线短路说明（2751 行）。

### 8.3 主机侧验证（本机，无设备命令）

- PS 5.1 Parser：`PARSE_ERRORS=0`；脚本前 3 字节 `EF BB BF`；脚本 3,413 行 / 225,677 bytes / SHA-256 `6ED3EE5054D1F8E246C6BEC4FF615C34E55645551C894B6AB830C3F72970633B`。
- `-SelfTest`（`powershell.exe` 5.1）：`SELFTEST result=PASS pass=58 fail=0 total=58`，`SELFTEST_EXIT=0`；新增 55–58 全部 PASS。
- `-WhatIf -Adb B:\dev\android-sdk\platform-tools\adb.exe`：`VERDICT result=WHATIF exit=0 reason=plan_only`，`WHATIF_EXIT=0`；未启动 fixture、未执行设备命令。
- `-HostPreflightOnly -Port 18767 -Adb no-such-adb-should-not-be-called`：`VERDICT result=HOSTPREFLIGHT exit=0 reason=fixture_health_ok`，`HOSTPREFLIGHT_EXIT=0`；`fixture_server_stopped pid=20972 verified_cmdline=true`；18766/18767 监听数 0、fixture 进程数 0；未调用 adb。
- 补充主机校验（临时假 exe，未使用 adb 设备）：`Invoke-Adb -AdbArgs @('logcat','-d') -TimeoutMs 400` 返回 `TimedOut=True`、`ExitCode=124`、文本含 `TIMEOUT`，耗时约 753ms，假进程残留 0；正常输出、非 0 退出码与二进制落盘分支均返回预期结果。

### 8.4 排除项与未决项

- 排除项：本轮未改 APK/其它脚本/P1ChainHarness；未申请 CH-A 窗口；未执行任何 adb 设备命令；WhatIf 与 HostPreflightOnly 均不调用 adb；超时与离线逻辑通过纯函数单测和临时假 exe 主机校验覆盖。
- 未决项：真实 USB 掉线场景仍需下一次 CH-A 窗口重跑 W1 复验（预期：install 失败后 `adb devices` 无目标 serial → `ABORT:DEVICE_OFFLINE` exit 2，`run.log`/`cleanup.log` 含 `DEVICE_OFFLINE`，本地 fixture 已停，设备侧命令跳过）；若真实 adb 在 `adb devices` 阶段本身异常缓慢，10s 超时后按离线短路处理。

## 9. 禁用词自检（2026-12-20 超时/离线短路修复后）

对本文件与 `cha-w1-test.ps1` 全文按任务禁用词表逐词字面扫描，0 命中（范围：`cha-w1-test.ps1` + 本文件；维度：字面量）。
