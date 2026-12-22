# H-04 SAF ops 短窗执行单（CH-A，仅准备件）

- 范围：仅补齐 H-04 缺口——`saf:` 目标 `deleteEntry`（内存/树遍历）、下载中 remove 的 `close(commit=false)` abort、错误码 `-2/-4/-3`、H2 幂等、物理无残留。不含 A-04 与其它项。
- 状态：准备完成，**未开设备窗、未执行 adb/hdc**；窗口获批前保持 UNVERIFIED。
- 受测件：`mobile/android/build/apk/XDownload-Mobile-P2-safops-debug.apk`，size=69068570，SHA-256 `4D6F0047C19ABCE5B6B065D0E397AC8942A579AE91B9BD056D7FBB5B1FD4D4D3`。
- 脚本：`mobile/android/scripts/cha-saf-ops-test.ps1`，2149 行，SHA-256 `2CAF8FDFFB42D2453A8886D1B91B2FC39DA12D5FAE10B04604FB36529C1F7C59`（BOM `EF BB BF`，无 `--remove-all`；SelfTest 32/32 PASS）。
- 清单：`mobile/android/build/safops/SHA256SUMS.txt`，SHA-256 `B739C6F3669AF19FCA3C884E7E720C2EE832DDFAD3FC937CA0381A197452C44C`。

## 前置（runner）

1. CH-A 已获 LEAD 批准（coord_apply → coord_approve）；开窗前确认设备在线、已解锁、无遮挡。真实包 `cn.xdownload.mobile` 零操作（install/uninstall/pm clear/force-stop 均不施加）。
2. 运行命令（工作目录 `XDownload/mobile/android`）：
   `powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\scripts\cha-saf-ops-test.ps1 -Serial 192.168.200.161:5555 -Port 18773`
   OutDir 默认新建 `mobile/docs/p1/evidence/cha-safops-<时间戳>`（由 runner 执行窗内生成）。
3. **运行期不读 run.log**；判据只看 OutDir 的 `result.json`、`saf-ops-probe.log`、`p1-chain.log`、`saf-tree.txt`、`cleanup.log`。窗口内只跑一次，不重试，脚本/APK 保持原样。
4. 脚本不点击系统选树 UI；仅在 `permissioncontroller` 且识别为通知权限弹窗（含「发送通知」且按钮「允许」）时点击允许。

## 人工选树（LEAD/操作员一次）

- 看到屏幕出现系统目录选择器（约在安装+pm clear+grant 后 10–20s；run.log 出现 `SAF_PICK_PROMPT`/`WAITING_FOR_SAF_PICK`）后：
  1. 点「内部存储」→ 进入 `Download` → 进入 `XDownload`（不存在先新建）；
  2. 点底部「使用此文件夹」→ 弹窗点「允许」。
- 脚本等待 `files/saf-tree.txt` ≤180s，校验 `result=ok`、`persisted_flags=3`、`requested_flags=3`、docId 含 `Download/XDownload`。

## 窗口步骤与预计时长（15–25min）

1. 预检+安装+权限：`get-state`、`reverse tcp:18773`（仅本端口）、`install -r`、`pm clear dev`、`pm grant POST_NOTIFICATIONS`（≤2min）。
2. 选树等待（人工，≤3min）→ 引擎预热：force-stop（保留持久授权）→ 普通启动 → 前台 + `files/engine` ≤20s。
3. 主链：`--es xdP1Url '<6MiB URL>' --es xdP1Target 'saf:<uri>'`，6MiB@512KiB/s，`p1-chain.log` 到 `PASS` ≤110s。
4. 探针：`--ez xdSafOpsProbe true --es xdSafOpsSlowUrl '<8MiB@262144 URL>' --es xdSafOpsDoneName 'p1-chain.bin'`，等 `files/saf-ops-probe.log` 末行 `op=finish` ≤90s（实际约数秒–20s）。
5. 物理核对 + 截图 + 收尾（≤2min）。

## 逐项判据（result.json → safops 字段与 probe 行）

| 判据字段 | 期望证据（saf-ops-probe.log 行 / 文件） |
|---|---|
| pickOk / flagsOk | `saf-tree.txt` result=ok、uri 为 externalstorage tree、persisted_flags=3、requested_flags=3、docId 含 Download/XDownload |
| chainPass | `p1-chain.log` 末行 `PASS <id> completed 6291456 6291456 ... all_checks_ok` |
| probeFinish | `op=finish ok=true passed=N failed=0`；且无 `ok=false` 行 |
| deleteEntryEngineCompleted | `op=engine_completed_remove ... item_ok=true ... raw=<引擎原始响应>` 且 `op=engine_completed_doc_after ... exists=false` |
| deleteEntryRepeat | `op=engine_completed_remove_repeat ... code=E_NOT_FOUND`，raw 中 item.ok=false |
| abortEngineActive | `op=engine_abort_active ... state=downloading completed>0 total=8388608` |
| abortEngineClose | `op=engine_abort_remove ... item_ok=true ... raw=...` 且 `op=engine_abort_doc_after ... exists=false`（Go abortOpenHostLocked→closeFile(commit=false)→deleteEntry） |
| abortEngineRepeat | `op=engine_abort_remove_repeat ... code=E_NOT_FOUND` |
| directAbortClose / directAbortDeleted | `abort_direct_close code=0`、`abort_direct_exists_before exists=true` → `abort_direct_exists_after exists=false`、`abort_direct_close_repeat code=0` |
| errorMinus2 | `openWrite_unauth code=-2`、`deleteEntry_unauth code=-2`（未授权 tree URI → SecurityException） |
| errorMinus4 | `openWrite_invalid_rel`/`deleteEntry_invalid_rel` 各 7 行 code=-4；`openWrite_invalid_target`/`deleteEntry_invalid_target` code=-4 |
| errorMinus3 | `openWrite_unsupported`/`deleteEntry_unsupported` code=-3；`closeFile_unsupported_commit`/`_abort` code=-3（`bogus:foo`） |
| idempotencyH2 | `closeFile_absent_abort code=0`、`closeFile_absent_commit code=-1`、`deleteEntry_absent_tree code=0`、各 repeat code=0 |
| deleteEntryMemoryPath | `deleteEntry_memory_direct_open`（openWrite 后未 closeFile）→ `deleteEntry_memory_direct code=0` → `..._exists_after exists=false` → repeat 0（命中内存 entries map） |
| deleteEntryTreePath | `commit_direct_exists_after_commit exists=true` → `deleteEntry_tree_direct code=0` → `..._exists_after exists=false`（entry 已清，走树遍历） |
| physicalMainAbsent / physicalAbortAbsent / physicalDirectResidueAbsent | `ls -l <物理目录>` 不含 `p1-chain.bin`、`h04-saf-abort.bin`、`h04-abort-direct.bin`/`h04-commit-tree.bin`/`h04-mem-delete.bin`；ls 不可用记 WARN，列出且存在记 FAIL |
| cleanup | `cleanup.log`：`reverse_remove_port=18773 exit=0 still_listed=False`、`pm clear` 成功、`adb uninstall cn.xdownload.mobile.dev ... Success`、`package_present_after_uninstall=False`、`xdownload_packages_after_cleanup=cn.xdownload.mobile only_real_package=True`、`temp_cleanup ... remaining=False` |

- PASS 口径：`result.json` `result=PASS` 且 `failures=[]` 且 `cleanupIssues=[]`；WARN 项单列，不计 PASS 证据。WhatIf/HostPreflightOnly 输出不计为设备 PASS。

## 收尾（freeze: true，无论成败）

1. 停 fixture（脚本按 pid+命令行校验后停止）。
2. 仅 `adb reverse --remove tcp:18773`（只删本轮端口，禁整表清理）。
3. `am force-stop cn.xdownload.mobile.dev` → `input keyevent KEYCODE_HOME` → `pm clear cn.xdownload.mobile.dev` → **`adb uninstall cn.xdownload.mobile.dev`**（撤销 SAF 授权；回执注明「已卸载测试包」）。
4. 真实包 `cn.xdownload.mobile` 零操作；核对 `pm list packages` 只剩真实包。
5. 清 `/sdcard/xd-safops-perm.xml`；证据全部留工作区 OutDir。

## 失败留证

- 脚本自动落盘：`logcat-<stage>.txt`（含 XdDebugProbe/XdP1Harness/XdAndroidHostOps/XdEngineService 等过滤）、`saf-ops-probe-<stage>.log`、`saf-tree-<stage>.txt`、`p1-chain-<stage>.log`、`tasks-<stage>.json`、`screenshot-<stage>.png`；OutDir 整体保留，`result.json` 记录 `failures` 与 `stage`。
- 真实失败（非清理失败）时 `result=FAIL`、exit 1；设备离线/解锁/安装预检失败为 ABORT、exit 2。
