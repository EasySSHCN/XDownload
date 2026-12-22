# D-06 cleanup 设备在线误判修复说明（20261220-1752 窗后）

- 日期：2026-12-20（Asia/Shanghai）；范围：仅修 `mobile/android/scripts/cha-d06-test.ps1` 的 `Test-AdbDeviceOnline` / cleanup 误判，并补文档注记。
- 未触碰：1752 证据目录、APK、其它脚本、criteria、evidence-index；未开真机、未执行任何 adb 设备命令；未重跑 1752 窗口。

## 1. 1752 窗口事实（证据只读引用）

- 证据目录：`mobile/docs/p1/evidence/cha-d06-20261220-1752/`。
- `run.log` 首行：`SCRIPT_SHA256=4DEDE67C7871C040B1D95F44F40E2DBFD80238C62170E714454AA8015F0013F6 SCRIPT_BYTES=232854 SCRIPT_LINES=3508`；`result.json` 顶层 `scriptSha256=4DEDE67C…`。
- 主链结果：`result=PASS`、`hostops_criteria.failures=[]`、`cleanupIssues=[]`。
- `cleanup.log` 第 2 行：`DEVICE_OFFLINE serial=192.168.200.161:5555 stage=cleanup devices=List of devices attached 192.168.200.161:5555 device`；第 3 行：`device_cleanup_not_executed reason=DEVICE_OFFLINE`。
- 同刻 `adb devices` 输出已含 `192.168.200.161:5555 device`（状态串为精确 `device`）。
- 窗口退出后由 runner 依据 `cleanup-manual.log` 补做：reverse 仅移除 `tcp:18766`、force-stop+HOME+pm clear、`adb uninstall cn.xdownload.mobile.dev`、公共/MediaStore 行清理与回读、清理 `/sdcard/xd-perm.xml`、真实包 `cn.xdownload.mobile` 零操作只读核验。

## 2. 真正根因（代码 + 调用链 + 证据）

**根因：`Test-AdbDeviceOnline` 的函数参数 `$Serial` 无默认值，且清理/失败取证/安装失败探测三处调用均未传 `-Serial`；函数内解析状态串时读到空串，`Test-AdbDeviceOnlineFromOutput` 对空 Serial 直接返回 `false`。**

- 1752 版 `cha-d06-test.ps1` 函数定义（旧行 442–450）：`function Test-AdbDeviceOnline { param([string]$Serial, [int]$TimeoutMs = 10000) ... Test-AdbDeviceOnlineFromOutput -Text $r.Text -Serial $Serial ... }`。
- 调用点（旧行）：`Get-FailureExtras` 旧 2629、`Invoke-Cleanup` 旧 2677、安装失败探测旧 2961，均为 `Test-AdbDeviceOnline`（省略 `-Serial`）。
- `Invoke-AdbProcessCore` 构造 adb 命令时使用脚本级 `$Serial`（旧行 322：`$fullArgs = @('-s', [string]$Serial) + @($AdbArgs)`），所以 `adb -s 192.168.200.161:5555 devices` 实际执行成功，返回文本含 `192.168.200.161:5555 device`。
- `Test-AdbDeviceOnlineFromOutput`（旧行 428–439）第一行判断 `[string]::IsNullOrWhiteSpace($Serial)` 即 `return $false`，空串导致在线设备被判离线。
- `Invoke-Cleanup`（旧行 2678–2691）据此走离线分支，写入 `DEVICE_OFFLINE` / `device_cleanup_not_executed` 并跳过全部设备侧收尾；`cleanupIssues` 返回空数组，外观上仍是 PASS。

**已排除的方向（代码级依据）：**

- 排除 adb 超时：`cleanup.log` 第 2 行已带回完整可解析的 devices 输出（命令完成），且旧 `Invoke-Cleanup` 未把 `TimedOut` 写入日志；根因在随后用空 Serial 解析，而非命令超时。
- 排除状态串匹配错误：`Test-AdbDeviceOnlineFromOutput` 按 `\s+` 分列，`device` 精确匹配；证据中状态串正是 `192.168.200.161:5555 device`。
- 排除 `$?` / 管道污染：函数返回 `[pscustomobject]@{ Online = [bool]$online; TimedOut = ...; ExitCode = ...; Text = ... }`，决策读取 `$dev.Online`；调用链中无 `$?` 参与该判定。
- 排除未赋值变量异常：严格模式下函数参数已声明，空串是合法值，故不抛错、静默判离线。

## 3. 修法（当前脚本行号）

1. `Resolve-AdbProbeSerial`（L445）：显式传参为空/空白时继承脚本级 `$script:Serial`，显式值去空白使用。
2. `Get-AdbDeviceOnlineState`（L453）：纯函数统一判定——仅当结果对象非空、`TimedOut=false`、`ExitCode=0` 且 `Test-AdbDeviceOnlineFromOutput` 命中目标 serial 的 `device` 才 `Online=true`；超时/命令失败/空输出/状态非 `device` 均按离线（未知）处理，不误判在线。
3. `Test-AdbDeviceOnline`（L472）：参数默认值改为 `$script:Serial`，经 `Resolve-AdbProbeSerial` 解析后调用 `Invoke-Adb`，再交给纯函数判定；返回 `Online/TimedOut/ExitCode/Text/Serial`。
4. 三个调用点显式传 `-Serial $Serial`：`Get-FailureExtras`（L2720）、`Invoke-Cleanup`（L2769）、安装失败探测（L3088）。
5. 清理决策纯函数 `Get-CleanupDeviceDecision`（L480）：`online=true → execute`；`online=false → manual_required`。
6. `Invoke-Cleanup`（L2752 起）：
   - 在线：执行设备收尾（reverse 仅 `--remove tcp:<Port>`、force-stop、KEYCODE_HOME、pm clear、`adb uninstall cn.xdownload.mobile.dev`、包不存在回读、`pm list packages` 仅真实包核验、公共/MediaStore 行清理与回读、`/sdcard/xd-perm.xml` 与 `/sdcard/xd-p1-ui.xml` 清理与回读），写 `cleanup_decision=execute`，资源字段 `cleanupManualRequired=false` / `deviceCleanupPending=false`。
   - 离线/未知：写 `cleanup_decision=manual_required`、`cleanup_manual_required=true`、`device_cleanup_pending=true`、`device_online_probe ... timed_out=... exit=...`，并输出 `manual_cleanup_cmd=` 可执行手工收尾指令（reverse remove 本端口、force-stop、HOME、pm clear、uninstall、包列表回读、MediaStore 查询、`/sdcard/xd-*` 清理、真实包只读核验）；清理问题数组追加 `cleanup_manual_required`，避免静默通过。
   - `result.json` 顶层新增 `cleanupDecision` / `cleanupManualRequired` / `deviceCleanupPending`，`resources` 同步记录 `cleanupDecision` / `cleanupManualRequired` / `deviceCleanupPending` / `cleanupDeviceSkipped` / `sdcardXdTmpRemaining` 等。
7. `-WhatIf` 计划文案同步更新清理决策语义（L2972 附近）；脚本内 `--remove-all` 字面命中数为 0。

## 4. SelfTest 与主机侧验证（Windows PowerShell 5.1）

- `-SelfTest`：**PASS 66/66**（原 62 项全 PASS；新增 63 在线状态串→true、离线/未知/超时/命令失败→false；64 默认 Serial 继承脚本参数；65 清理决策 online=execute / offline=manual_required；66 模拟 1752 cleanup 条件走 execute 且手工指令完整）。
- PS5.1 Parser：**0 错**；BOM：**EF BB BF**。
- `-WhatIf`（显式 `-Adb` 路径，仅主机校验）：**exit 0**，`result=WHATIF`。
- `-HostPreflightOnly -Adb no-such-adb-should-not-be-called`：**exit 0**，`result=HOSTPREFLIGHT`，fixture 已停，未调用 adb。
- 脚本当前规格：**3,638 行 / 242,955B / SHA-256 `F53376255C7F15F29A163CB14B5031729420ABC07AD282766FC66795A34591A6`**。

## 5. 版本差异注记与 1752 权威性

- 1752 窗口实际执行脚本：**SHA-256 `4DEDE67C7871C040B1D95F44F40E2DBFD80238C62170E714454AA8015F0013F6` / 232,854B / 3,508 行**（`run.log` 首行、`result.json.scriptSha256` 自记）。
- 当前脚本：**SHA-256 `F53376255C7F15F29A163CB14B5031729420ABC07AD282766FC66795A34591A6` / 242,955B / 3,638 行**；窗口后仅做 cleanup 误判修复与对应 SelfTest / 文档注记。
- 本次改动**不重跑 1752**，**不修改 1752 证据目录任何文件**，1752 的 `result=PASS` / `failures=[]` / `cleanupIssues=[]` 判据字段保持原样；1752 收尾由 runner 手工补齐（`cleanup-manual.log` 已留档）。
- **D-06 对当前候选（FFAE）的权威证据仍为 1752**（`scriptSha256=4DEDE67C…`）；新脚本版本注记仅用于后续窗口。criteria / evidence-index 由主会话统一更新。
- 并发状态：本子代理未派生子代理、未启动后台任务；本任务侧并发 1（本子代理自身）。
