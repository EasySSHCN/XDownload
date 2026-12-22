# D-06 重跑准备说明（cha-d06-test.ps1 + 执行单 + 历史 SHA 附录）

- 日期：2026-12-20（Asia/Shanghai）；依据：LEAD 复审整改裁定 D-06 选 A（`coord/inbox/XDownload-重构.md` L940/L950/L957）。
- 冻结保护：未改任何 APK、既有脚本、旧证据目录旧日志、criteria/evidence-index；仅新增新脚本/文档/5 个历史目录独立附录文件。未开真机、未执行任何 adb 设备命令。

## 1. 新脚本

- 路径：`mobile/android/scripts/cha-d06-test.ps1`（由 `cha-w1-test.ps1` 复制改造；原脚本未改）。
- 规格：**3,508 行 / 232,854B / SHA-256 `4DEDE67C7871C040B1D95F44F40E2DBFD80238C62170E714454AA8015F0013F6`**；UTF-8 BOM `EF BB BF`；Parser 0 错；无 `--remove-all`。
- 参数化 APK：默认指向 FFAE 候选 `XDownload-Mobile-P2-e04ui-legacy-fix-debug.apk`（69,013,246B / `FFAE2F8D…58AA`），`-ExpectedSha256` 默认 FFAE；可用 `-Apk`/`-ExpectedSha256` 覆盖；移除旧 8B7 默认硬编码。APK 校验仍按 SHA/清单；aapt 包名 `cn.xdownload.mobile.dev`/activity 校验保留（FFAE 兼容）。
- 开头自记 SHA：`Get-ScriptSelfIdentity` 计算 `SCRIPT_SHA256`（大写 hex，与 1647 `scriptSha256` 口径一致）/`SCRIPT_BYTES`/`SCRIPT_LINES`；`Write-RunLog` 首行固定写 `SCRIPT_SHA256=<sha> SCRIPT_BYTES=<n> SCRIPT_LINES=<n>`；`result.json` 顶层由 `New-ResultSummaryObject` 写 `scriptSha256`/`scriptPath`/`scriptBytes`/`scriptLines`。
- 判据保留：hostops 主链/公共三证/206/完成通知、W1 R5（非硬判据）、R6a pending 观察、R6b 同名冲突二次运行、收尾（停 fixture、仅 remove 本端口 reverse、force-stop+HOME+pm clear、adb uninstall dev、清公共测试文件回读、真实包零操作）；默认端口 18766；Serial 默认 `192.168.200.161:5555`。
- 已含既有 helper：adb 超时、离线短路、Win32 参数转义；自 `cha-pre-review-test.ps1` 合并 `Quote-DeviceShellArg`（同规则，`Get-HarnessStartArgs` 改用，输出不变）；未改变判据。
- 默认证据目录前缀改为 `cha-d06-<yyyyMMdd-HHmmss>`（可用 `-OutDir` 覆盖）。

## 2. 自检结果（主机侧，未调 adb/未开设备）

- `-SelfTest`：**PASS 62/62**（既有 58 项全 PASS；新增 59 脚本自记 SHA 实际文件哈希/字节/行数、60 result.json 顶层 `scriptSha256` 实际写盘+run.log 首行实际落盘、61 默认 APK 期望=FFAE、62 `Quote-DeviceShellArg` 转义）。
- Parser：0 错；BOM：`EF BB BF`。
- `-WhatIf`（显式 `-Adb` 路径，仅主机校验）：exit 0，`result=WHATIF`，run.log 首行/result.json `scriptSha256=4DEDE67C…`，`scriptBytes=232854`、`scriptLines=3508`。
- `-HostPreflightOnly`：exit 0，`result=HOSTPREFLIGHT`，expected content SHA=`D65B2C1D…BF8B7B`，fixture 已停；同字段落盘。
- 未执行 `-SelfTest` 以外的任何设备动作；未启动真机窗口。

## 3. 执行单与历史附录

- 执行单：`mobile/docs/p1/d06-rerun-execution.md`（范围/APK/脚本/命令/步骤/判据/收尾/窗口内不读 run.log/失败留证）。
- 历史附录：`mobile/docs/p1/d06-script-sha-addendum.md`（逐窗表 + inbox/台账行号来源）：
  - 1132：`cha-chain-test.ps1` `687ABD8D…`（inbox L358/L365；台账 L9584）；当前同哈希，mtime≤窗口。
  - 1155：`cha-hostops-test.ps1` 当时 `6A8E89E2…`（2,286 行；inbox L401/L407/L413；台账 L9601）；当前 `446A9B9C…` 更晚，历史参考。
  - 1230：`cha-w1-test.ps1` 当时 `3FF62E24…`（3,068 行；inbox L471/L491/L492；台账 L9629）；当前 `6ED3EE50…` 更晚，历史参考。
  - 1503：`cha-w2-test.ps1` `0166A698…`（inbox L669/L707/L719；台账 L9682）；当前同哈希，mtime≤窗口。
  - 1528：`cha-w3-test.ps1` `384E9769…`（inbox L751/L757/L767；台账 L9688/L9689）；当前同哈希，mtime≤窗口。
- 各历史证据目录已各新增独立 `script-sha256-addendum.md`（只新增文件，旧日志/result.json 保持原样）。

## 4. 权威性与未决项

- 权威性：5 个旧窗脚本 SHA **来源=窗内 runner 回执/台账记录，非窗内自动落盘**；旧 `result.json`/`run.log`/`preflight.txt` 无 `scriptSha256`。按 LEAD 裁定，1132/1503/1528 可用回执附录；1155/1230 回执已找回但当前脚本晚于窗口，仅历史参考。**D-06 当前权威证据以 FFAE 新重跑窗（`cha-d06-test.ps1` → `cha-d06-*`）为准**；旧 PASS 不挪到新候选。
- 未决：等待 CH-A 窗口（H-04 SAF 窗之后按队申请）执行 FFAE 重跑；criteria/evidence-index 由主会话在窗口后统一更新；本任务未改冻结文档与 APK。

## 5. 脚本版本差异注记（1752 窗后 cleanup 误判修复，2026-12-20）

- 1752 窗口实际执行脚本：**SHA-256 `4DEDE67C7871C040B1D95F44F40E2DBFD80238C62170E714454AA8015F0013F6` / 232,854B / 3,508 行**（`run.log` 首行、`result.json.scriptSha256`）。
- 当前 `cha-d06-test.ps1`：**SHA-256 `F53376255C7F15F29A163CB14B5031729420ABC07AD282766FC66795A34591A6` / 242,955B / 3,638 行**；仅修 cleanup 阶段 `Test-AdbDeviceOnline` 误判 `DEVICE_OFFLINE` 导致跳过设备收尾的问题，并新增 SelfTest 63–66；SelfTest **PASS 66/66**，PS5.1 Parser 0 错，BOM `EF BB BF`，`-WhatIf` exit 0，`-HostPreflightOnly` exit 0，`--remove-all` 0 命中。
- 1752 证据目录原样保留；1752 的 `result=PASS` / `failures=[]` / `cleanupIssues=[]` 判据字段保持原样，设备收尾由 runner 按 `cleanup-manual.log` 补齐；D-06 对当前候选（FFAE）的权威证据仍为 1752（`scriptSha256=4DEDE67C…`），新脚本版本注记用于后续窗口。详见 `d06-cleanup-fix.md`。
