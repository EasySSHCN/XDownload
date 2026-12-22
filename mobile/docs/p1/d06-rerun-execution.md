# D-06 合并重跑执行单（hostops + W1，FFAE 候选）

- 日期：2026-12-20（Asia/Shanghai）；依据：LEAD 复审整改裁定 D-06 选 A（`coord/inbox/XDownload-重构.md` L940/L950/L957）。
- 范围：**D-06 新证据**——在最终候选 APK FFAE 上等价重跑 hostops 主链 + W1（同一脚本、原判据）。旧窗（1132/1155/1230/1503/1528）PASS 不挪到本候选；本窗只作为 D-06 新窗自身的 APK+脚本绑定证据。
- 受测 APK：`mobile/android/build/apk/XDownload-Mobile-P2-e04ui-legacy-fix-debug.apk`
  - 大小 69,013,246B；SHA-256 `FFAE2F8DD50B8A66CB539F30B79BC819407F57344F74868D65C08484B3EB58AA`。
  - 与 `build/e04ui-fix/SHA256SUMS.txt` 一致；同源码 + SecretStore/SAF/E-04 兼容（包名 `cn.xdownload.mobile.dev`、launcher activity 不变）。
- 脚本：`mobile/android/scripts/cha-d06-test.ps1`（由 `cha-w1-test.ps1` 复制改造，原脚本未改）
  - 3,508 行 / 232,854B / SHA-256 `4DEDE67C7871C040B1D95F44F40E2DBFD80238C62170E714454AA8015F0013F6`。
  - 开头自记本脚本 SHA：run.log 首行 `SCRIPT_SHA256=<sha> SCRIPT_BYTES=232854 SCRIPT_LINES=3508`；result.json 顶层 `scriptSha256`（另含 `scriptPath`/`scriptBytes`/`scriptLines`）。
- 通道：CH-A（adb，`192.168.200.161:5555`）；预计 20–25min；**无人工选树**；按 LEAD 排程在 H-04 SAF 窗之后按队申请，获批后再执行。
- 证据目录：`mobile/docs/p1/evidence/cha-d06-<yyyyMMdd-HHmmss>/`（建议显式 `-OutDir`，例如 `mobile\docs\p1\evidence\cha-d06-20261220-HHmm`）。

## 建议命令（仓库根执行；若 PATH 无 adb 追加 `-Adb <adb.exe>`）

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\mobile\android\scripts\cha-d06-test.ps1 `
  -Serial 192.168.200.161:5555 -Port 18766 `
  -Apk .\mobile\android\build\apk\XDownload-Mobile-P2-e04ui-legacy-fix-debug.apk `
  -ExpectedSha256 FFAE2F8DD50B8A66CB539F30B79BC819407F57344F74868D65C08484B3EB58AA `
  -OutDir .\mobile\docs\p1\evidence\cha-d06-20261220-HHMM
```

> 注意：窗口内 runner **不要读取 run.log 或 OutDir 中脚本正在写的文件**（W2c 1500 共享冲突教训）；只等进程结束/退出码后再读。不得执行 `adb reverse --remove-all`。

## 步骤（脚本自动完成）

1. 主机校验：APK 存在、SHA=`FFAE…`、aapt 包名/activity；端口 18766；脚本 SHA 自记。
2. 设备预检（在线/亮屏/未锁屏/前台记录）→ 启动 fixture-server（HTTP /healthz）→ 只建 `tcp:18766` reverse。
3. 安装 dev APK → 等包可见 → 通知权限 grant → `pm clear` → `am start` 触发 P1ChainHarness（`xdP1Url` + `xdP1Target=mediastore:downloads`）。
4. 主链：add→downloading→pause→paused-frozen(≥2s)→resume→completed 6291456；fixture 206；公共三证（MediaStore 行、`is_pending=0`、文件 SHA=`D65B2C1D…BF8B7B`）；私有目录无同名文件；完成通知。
5. R5 进度通知重试抓取（≤12 次；**非硬判据**，hit/miss 均记录）；R6a 下载中 pending 可见性观测（记录 rows/visible/queryOk，非硬判据）；R6b 同名冲突二次运行（第二次 PASS + 两行 `p1-chain.bin`/`p1-chain (1).bin` 均 `is_pending=0`/size/SHA=预期；失败如实记入）。
6. 无论成败按脚本固定收尾（见下）。

## 判据（原 W1+hostops 判据不变）

- `result.json.result=PASS` 且进程 exit=0；`hostops_criteria.status=PASS`、`failures=[]`；`public` 三证满足（行存在、`is_pending=0`、size/SHA=预期）；`privateTargetFilePresent=false`；fixture 206 命中；完成通知按原口径（权限弹窗未允许时 `UNVERIFIED(permission)` 不算硬失败）。
- W1：R5 `progress_notification.status` 为 hit/miss 记录；R6a `pendingVisibilityDuringDownload` 已落盘；R6b `sameName.status=PASS`（或如实 FAIL 则整窗 FAIL）；`cleanupIssues=[]`。
- **脚本绑定**：`result.json.scriptSha256` 与 `run.log` 首行 `SCRIPT_SHA256=` 均等于当前 `cha-d06-test.ps1` 的 SHA `4DEDE67C…`，`scriptBytes=232854`、`scriptLines=3508`；`result.json.resources.apkSha256=FFAE…`、`apkSize=69013246`。
- 窗后复核：当前脚本/APK 哈希与 result.json/run.log 一致；不把本窗结果回填给旧候选或旧 PASS。

## 收尾（脚本执行，runner 回读确认）

- 停本脚本 fixture 进程（cmdline 校验）；仅 `adb reverse --remove tcp:18766`；`am force-stop cn.xdownload.mobile.dev` + `KEYCODE_HOME` + `pm clear`；**`adb uninstall cn.xdownload.mobile.dev`**（测试专用包必须卸载，回读 `package_present_after_uninstall=False`）。
- 清理公共 `Download/XDownload/` 测试文件（原名+同名变体）并回读 MediaStore 行 0/物理文件不存在；真实包 `cn.xdownload.mobile` 1.4.17 零操作（仅只读核对存在）。
- 失败窗：不重试、保留全部证据与退出码，立即释放 CH-A 并在窗口回执注明已卸载测试包。
- 回执记录：脚本行数/字节/SHA、APK SHA/大小、窗口起止、result/reason、scriptSha256（run.log+result.json）、cleanupIssues、证据目录。

## 脚本版本差异注记（1752 窗后 cleanup 误判修复，2026-12-20）

- 1752 窗口实际执行脚本：**SHA-256 `4DEDE67C7871C040B1D95F44F40E2DBFD80238C62170E714454AA8015F0013F6` / 232,854B / 3,508 行**（`run.log` 首行与 `result.json.scriptSha256` 自记）。
- 当前 `cha-d06-test.ps1`：**SHA-256 `F53376255C7F15F29A163CB14B5031729420ABC07AD282766FC66795A34591A6` / 242,955B / 3,638 行**；窗口后仅做 cleanup 设备在线误判修复（`Test-AdbDeviceOnline` Serial 继承、在线判定纯函数、cleanup 决策与离线手工收尾留痕、`/sdcard/xd-*` 临时文件清理、SelfTest 63–66），SelfTest **PASS 66/66**；PS5.1 Parser 0 错；BOM `EF BB BF`；`-WhatIf` exit 0；`-HostPreflightOnly` exit 0；`--remove-all` 0 命中。
- 本次改动不重跑 1752、不触碰 1752 证据目录；1752 的 `result=PASS` / `failures=[]` / `cleanupIssues=[]` 判据字段保持原样，其设备收尾由 runner 按 `cleanup-manual.log` 手工补齐。
- **D-06 对当前候选（FFAE）的权威证据仍为 1752**（`scriptSha256=4DEDE67C…`）；新脚本版本注记用于后续窗口，详见 `d06-cleanup-fix.md`。
