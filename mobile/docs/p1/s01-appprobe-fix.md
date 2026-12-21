# S-01 app 探针脚本修订记录（2026-12-20，主机侧，未开真机）

## 1. 结论

- 已按 LEAD 21:19 组合裁定完成脚本修订：**app 探针只取 netns inode（main+engine）+ shell `readlink /proc/self/ns/net` inode + shell 域（非 run-as）读取 main/:engine PID 的 `/proc/<pid>/net/tcp|tcp6` 表**；app 域 `/proc/self/net/tcp*` 的 EACCES 只作 info，不参与 gate、不补位。
- 新脚本：`mobile/android/scripts/cha-s01-appprobe-test2.ps1`，**2,053 行 / 118,141 B / SHA-256 `F3219C75D8AB4C064BC6896025C2A519E001A86EB62B21E32363285CB2D23690`**，UTF-8 BOM `EF BB BF`，PS 5.1 Parser 0 错，SelfTest **46/46 PASS**。
- 旧脚本 `cha-s01-appprobe-test.ps1` 保持 **1,520 行 / 87,842 B / SHA-256 `AE411AB418FDAFE4B9D05A14E099C8FEBC1FCF94EB67E68EEB94A6097A6234CC`** 未改；旧 `cha-s01-nolisten-test.ps1` 保持 **2,226 行 / 128,038 B / SHA-256 `09C5259AB32361D5C9A36241D7A0C5B3ADA510C691696ABA5B810B846BF2E064`** 未改。
- APK 未改：`mobile/android/build/apk/XDownload-Mobile-P2-s01probe-debug.apk`，**69,240,030 B / SHA-256 `1EB47AADDAAFFC1F589F8E15F5DF9A429B791092683E11E198C9EEE12E903C85`**；无新构建。未开真机、未执行任何 adb 设备命令；P1 criteria/evidence 未改。

## 2. 上一窗事实（证据：`evidence/cha-s01-appprobe-20261220-2148/`）

- `result.json` / `probe-main-raw.txt` / `probe-engine-raw.txt`：main PID 29470、`:engine` PID 29533、appUid=10363；两探针 `complete=1`、`proc` 匹配、`engineStartService=ok`；app 域 `readSymbolicLink /proc/self/ns/net` 成功，`netnsInode=4026532039`、`netnsMethod=readSymbolicLink`；shell `netns-shell.txt`=`net:[4026532039]` 相同。
- 同两份原始探针日志：`tcpReadOk=false`、`tcp6ReadOk=false`，错误均为 `FileNotFoundException: /proc/self/net/tcp(|tcp6): open failed: EACCES (Permission denied)`；`probe-*-tcp*.err.txt` 同内容 → app 域 tcp 表 4/4 指向同一 ROM SELinux 限制。
- `result.json`：`gate.pass=false`，`failures` 12 项（旧的 app 域 tcp 读取/解析/对照失败），`netns={}`，`reason` 为 StrictMode 异常文本；`run.log` 第 17 行 `ERROR stage=probe message=The property 'mainInode' cannot be found on this object.`。

## 3. StrictMode 异常根因（已定位并修复）

**根因：主流程脚本作用域变量名冲突。** PowerShell 变量名大小写不敏感，且主流程运行在脚本作用域：

1. 原脚本 `cha-s01-appprobe-test.ps1` 主流程先写 `$gate = Get-ProbeGateDecision ...`（返回含 `pass/failures/netnsEqual/mainInode/engineInode/shellInode` 的完整对象）；
2. 紧接着写 `$script:Gate = [ordered]@{ pass=...; failures=...; proxyExpectedUid=... }` —— 这里的 `$script:Gate` 与 `$gate` **是同一个变量**，把决策对象覆盖成了只含 `pass/failures/proxyExpectedUid` 的哈希表；
3. 下一行 `mainInode = $gate.mainInode` 在 `Set-StrictMode -Version 2.0` 下访问哈希表上不存在的属性，抛 `The property 'mainInode' cannot be found on this object.`，进程进入 catch，`netns` 保持 `{}`、`reason` 被写成该异常、`failures` 追加该异常。

这与现象完全吻合：`result.json.gate` 恰好只有 `pass/failures/proxyExpectedUid` 三个键，而 `netns={}`。离线用 AST 仅抽函数复算不复现，是因为没有执行“主流程脚本作用域内 `$gate` 与 `$script:Gate` 互相覆盖”这一步；属于调用点变量生命周期问题，不是探针日志解析或 StrictMode 对象形状问题。

**修复：**
- 主流程改用 `$gateDecision` 承接 `Get-ProbeGateDecision` 返回值，`$script:Gate` 仅存汇总；不再有 `$gate = Get-ProbeGateDecision`。
- 新增统一函数 `New-NetnsSummaryObject -Decision $gateDecision`，总是返回完整对象（`mainInode/engineInode/shellInode/equal/mainEqualShell/engineEqualShell/mainEqualEngine/sources/methods`），主流程直接写入 `result.json.netns`。
- SelfTest 增加 `strict_gate_shape_no_throw`、`strict_netns_summary_shape`（严格模式下访问 `mainInode/engineInode/shellInode/equal/sources` 不抛异常）、`strict_gate_alias_regression`（源码不得再出现 `$gate = Get-ProbeGateDecision`，且必须存在 `$gateDecision = Get-ProbeGateDecision`）。

**排除项（代码/证据依据）：**
- 排除“探针日志缺失/不完整/角色错”：`probe-main-raw.txt`、`probe-engine-raw.txt` 均 `complete=1`、`proc` 正确，`result.json.mainProbe/engineProbe.ok=true`。
- 排除“netns inode 解析失败”：两日志 `netnsInode=4026532039` 非空且与 `netns-shell.txt` 相同；异常发生在读取 `$gate.mainInode` 时，而非解析时。
- 排除“StrictMode 禁止字典索引器”：`ConvertFrom-ProbeLog` 返回 `OrderedDictionary`，`result.json` 中 `mainProbe.parsed` 各字段完整，索引读取正常；抛错点是 PSCustomObject/哈希表属性访问。
- 排除“app 探针日志形状导致缺字段”：原始日志 43 个字段完整，`netnsMethod=readSymbolicLink`、`netnsReadlinkOk=true`。

## 4. 修订后的判据与实现（组合口径，全部满足才 PASS）

| 项 | 实现 | 失败码（reason 优先级见脚本） |
|---|---|---|
| app 探针完成 | main/engine 日志存在、`complete=1`、`proc` 匹配；`netnsInode` 为数字且 `netnsMethod` 非空；`netnsReadlinkOk` 或 `netnsStatOk` 为 true | `*_probe_log_missing` / `*_probe_incomplete` / `*_probe_role_mismatch` / `*_netns_inode_missing` / `*_netns_read_failed` |
| netns 同一 | app 探针 main/engine inode == shell `readlink /proc/self/ns/net` inode 且非空 | `shell_netns_inode_missing` / `netns_inode_mismatch` |
| app 域 tcp 仅 info | `New-AppProbeInfoObject` 把 `tcpReadOk/tcpReadError/tcp6ReadOk/tcp6ReadError/parse/listen` 写入 `result.json.probe.*.appDomainTcpRead`，`infoOnly=true`、`gateRelevant=false`；gate 不再读取探针 tcp 字段 | 不入 gate |
| shell PID 表 | `Invoke-PidNetRead`/`Get-PidNetViews`：`adb shell cat /proc/<pid>/net/tcp|tcp6`（无 run-as），保存 stdout/stderr/exit；`Get-ProcNetReadAssessment` 判定 exit/超时/权限/表头/非法输出；表头自适配 `rem_address`/`remote_address`，解析 `st=0A` 与 `uid` 列并按 dev appUid 过滤 | `pid_net_read_failed` / `shell_net_parse_failed` / `main_process_missing` / `engine_process_missing` |
| appUid LISTEN=0 | 每 PID 的 tcp/tcp6 `appUidListenCount` 必须为 0（`appUidRows` 允许 0） | `app_listen_found` |
| otherUid 对照 | 每 PID 每表 `otherUidRows>0`，记录 `otherUidListenCount` | `other_uid_control_missing` |
| uid 绑定 | 探针 `appUid` 合法且等于设备 dev uid（`run-as id -u` 与 `dumpsys` 交叉核）；shell 表与探针共用同一 appUid 过滤 | `app_uid_unavailable` / `*_app_uid_invalid` / `*_app_uid_mismatch`（另有 `app_uid_source_mismatch`） |
| 结果字段 | `result.json` 新增/扩展 `netns`（含 `equal/sources/methods`）、`pidViews`（每 PID `ok/source=shell_pid_net/tcp/tcp6`、行数、`appUidRows`、`listenCount`、`tcp6ListenCount`、`otherUidRows`、`otherUidListenCount`、`stderr`、原始文件/exit 文件）、`probe`（app 探针 complete/netns/readSymbolicLink info + app 域 tcp info）、`gate.pass/failures/failureDetails/reason`、`scriptSha256`、APK 绑定；`failures`/`reason` 反映最终判据 | — |
| run.log | 写 `PID_NET_READ`/`PID_VIEW`/`GATE ... reason=...`/`GATE_DETAIL`/`ERROR stage=... message=...`/`RESULT=... REASON=...`；不读 run.log（SelfTest `script_no_runlog_read` 守护） | — |

- `ConvertFrom-ProcNetTable` 复用旧 `cha-s01-nolisten-test.ps1` 已实测 4/4 ok 的解析逻辑（旧脚本当时 shell 域读 app PID 表成功），并保留 `headerOk/rowCount/appUidListenCount/totalListenCount` 等既有属性名以兼容既有单测。
- `Invoke-PidNetRead` 使用 `adb shell cat /proc/<pid>/net/<tcp|tcp6>`，函数体不含 `run-as`（SelfTest `script_pid_net_shell_domain` 用 AST 函数体断言），selfTest `script_no_reverse_command` 断言无 reverse/`--remove-all`；收尾逻辑未改（force-stop → HOME → pm clear → uninstall dev → 回读仅真实包 → 真实包只读 → 清 `/sdcard/xd-s01-perm.xml`；无 fixture/reverse）。

## 5. 验证输出（实际）

- **SelfTest**（`powershell.exe -NoProfile -ExecutionPolicy Bypass -File ...\cha-s01-appprobe-test2.ps1 -SelfTest`）：`SELFTEST result=PASS pass=46 fail=0 total=46`，exit 0。覆盖：
  - `gate_pass_combined`（app netns 成功 + shell 表 appUid LISTEN 0）、`gate_pass_app_tcp_eacces_info`（app 域 tcp EACCES 且探针 listen/other 值不参与 gate 仍 PASS）；
  - `gate_fail_netns_mismatch` / `gate_fail_main_inode_missing` / `gate_fail_engine_inode_missing` / `gate_fail_netns_read_failed` / `gate_fail_shell_inode_missing`；
  - `gate_fail_pid_net_read_failed` / `gate_fail_shell_net_parse_invalid` / `gate_fail_shell_net_zero_rows` / `gate_fail_app_listen_found_tcp` / `gate_fail_app_listen_found_tcp6` / `gate_fail_other_uid_control_missing_tcp` / `gate_fail_other_uid_control_missing_tcp6` / `gate_fail_main_process_missing`；
  - `strict_gate_shape_no_throw` / `strict_netns_summary_shape` / `strict_gate_alias_regression` / `probe_info_eacces_recorded`；
  - parser/BOM/AST/无 reverse/不读 run.log/shell 域无 run-as 等。
- **Parser**：PS 5.1 `Parser::ParseFile` → `PS51_PARSE_ERRORS=0`；BOM `EF BB BF`。
- **WhatIf**：`WHATIF_EXIT=0`，`result=WHATIF reason=plan_only failures=[]`（仅主机校验，不调 adb）。
- **HostPreflightOnly**：`HOSTPRE_EXIT=0`，`result=HOSTPREFLIGHT reason=host_validation_ok`；`host-preflight.txt`：`apkSize=69240030`、`apkSha256=1EB47AADDAAFFC1F589F8E15F5DF9A429B791092683E11E198C9EEE12E903C85`、`scriptSha256=F3219C75D8AB4C064BC6896025C2A519E001A86EB62B21E32363285CB2D23690`、`adbInvoked=false fixtureUsed=false reverseUsed=false`（使用伪 adb 名亦未调用）。
- **冻结复核**：旧 appprobe 脚本 `AE411AB4…34CC`、旧 nolisten 脚本 `09C5259A…E064`、APK `1EB47AAD…3C85/69,240,030B` 前后一致；P1 criteria、证据目录、AndroidManifest、16 个既有 APK 未改。仅新增 `cha-s01-appprobe-test2.ps1`、更新 `s01-appprobe-window-execution.md`、新增本文件；临时自检输出目录已清理。

## 6. 未决项

- 真机验证仍待下一可行 CH-A 窗口按更新后的执行单执行；本文件不声称设备 PASS，不关闭 S-01 no-listen MUST 子项。
- 上一窗 app 域 `/proc/self/net/tcp*` EACCES 已按 LEAD 21:19 裁定降为 info，不再作 FAIL 判据；其 `EACCES` 证据保留在上一窗证据目录，未改动。
- 新脚本尚未在真机跑过；若下一窗口 shell 域读 app PID 表本身失败、app LISTEN 非 0 或 otherUid 对照缺失，脚本按新判据保守 FAIL 并留原始 stdout/stderr/exit；需要按失败证据另行处置。
