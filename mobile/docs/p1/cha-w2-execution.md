# CH-A W2 SAF 半自动窗口执行单（cha-w2）

- 日期：2026-12-20；状态：脚本与执行单定稿，待 LEAD 审批；未开真机、未执行任何 adb 设备命令。
- 范围（W2/W2c）：W2 新建 `mobile/android/scripts/cha-w2-test.ps1` 与本文件；W2c 修改脚本与本文件并新增 `w2c-fix.md`。`cha-w1-test.ps1`（SHA-256 `6ED3EE50…70633B`）、APK、其它脚本、`P1ChainHarness`、冻结件保持原样。
- 受测 APK：
  - **W2 修复轮 / 复跑受测件**：`mobile/android/build/apk/XDownload-Mobile-P2-w3-debug.apk`（**68,987,242 bytes**，SHA-256 `1F4B6A2C55EFAA8440B928098559AEF72CE9A7A5E0B59206D75C467F3519A8CE`；`build/w3/SHA256SUMS.txt` 同值），含 app 内日志 `files/saf-verify.log` 的 debug 探针 `xdSafVerify`（W2 修复）+ W3 探针（xdP1HeadersRef/xdP1ProxyRef/xdR2Probe/share-probe）。
  - **W2 首轮受测件（历史，保留冻结）**：`mobile/android/build/apk/XDownload-Mobile-P2-e04-final-debug.apk`（68,931,866 bytes，SHA-256 `3679C01770BA45DC801802BE9B6C1FE29AA0067D520BB3965D18A82E5F2D8DCD`）。首轮证据 `evidence/cha-w2-20261220-1343/`：选树 ok、主链 20 行 PASS、物理文件 SHA 匹配、通知 PASS、206；唯一 FAIL 为 shell 侧 `content query/read` 无 SAF 持久授权（Permission Denial），以及脚本 `Test-AdbDeviceOnline` 无参调用误判 offline 导致跳过设备侧收尾（runner 已手工补做）。
  - 旧 saf 候选 `DDDF70A5…C611`、SecretStore 候选 `9D0A977F…E0D54` 只作历史参考。
- 范围限制：W2 只做 SAF 项，R2 与 H-02/H-03 不在 W2 窗口判据内（归 W3）。
- 脚本：`mobile/android/scripts/cha-w2-test.ps1`，3,877 行 / 256,081 bytes，SHA-256 `0166A6981235383D189BF5661FA0C26D80754F365F20DC14D61957E04B67AAE5`；UTF-8 BOM `EF BB BF`；PS 5.1 Parser 0 错。默认 `-Apk` 已指向 `XDownload-Mobile-P2-w3-debug.apk`（可用 `-Apk`/`-ExpectedSha256` 覆盖）。
- 脚本自检（W2c 修复轮）：`SELFTEST result=PASS pass=70 fail=0 total=70`；`-WhatIf` exit 0（`VERDICT result=WHATIF exit=0 reason=plan_only`）；`-HostPreflightOnly -Adb no-such-adb-should-not-be-called` exit 0（fixture 已停，证明未调用 adb）。脚本全文无整表 reverse 清理参数。详细根因与修复见 `w2c-fix.md`。
- W2 修复内容：①`Test-AdbDeviceOnline` 的 `$Serial` 加默认回落（`Resolve-AdbSerial`：空/空白用脚本全局 serial），失败取证/清理无参调用不再误判；②SAF 文档侧硬判据改为 app 内探针 `--ez xdSafVerify true --es xdSafRelPath p1-chain.bin` → 轮询 `run-as cat files/saf-verify.log`，要求 `result=ok exists=true display_name=p1-chain.bin size=6291456 sha256=D65B…B7BB`；shell `content query/read` 仅 WARN 证据；③收尾 SAF 清理以物理 `rm -f` + `test -f` 回读为硬判据（content 删除命令仅尝试记录）。
- W2c 修复内容（W2b 主链 `engine_not_ready` 的脚本侧流程加固）：①选树就绪后抓 `logcat-startup.txt` → `am force-stop cn.xdownload.mobile.dev`（保留数据与持久 SAF 授权）→ 普通启动（不带 extras）→ 500ms 轮询 app 前台与 `run-as ls -d files/engine`，最多 20s；`ENGINE_PREP` 记录到 run.log，超时 reason=`engine_not_initialized` 并落盘 storage/logcat/services 诊断后按 FAIL 收尾（不重跑）；②抓 `logcat-chain.txt` 后再投递 `xdP1Url/xdP1Target`；主链失败时保存 `dumpsys activity services` 与 `ps -A | grep xdownload`；③`pm grant POST_NOTIFICATIONS` 移到 `pm clear` 之后（避免 clear 重置授权造成 `permission_granted=False` 与 notification stats 显示不一致）；④收尾 `KEYCODE_HOME` 变量 `$home` 改名 `$HomeKey`，消除只读变量异常；⑤`-SkipDiagnostics` 可关闭 startup/chain 原始 logcat 采集；⑥`-WhatIf` 主机校验不再依赖 adb 可执行文件，真机执行仍检查 adb。

## 1. 前置条件与窗口申请摘要（供 LEAD 审批）

| 项 | 内容 |
|---|---|
| 通道 | CH-A，Mate 40 Pro，WiFi adb `192.168.200.161:5555`；单项目单通道；需 `coord_apply CH-A` → LEAD `coord_approve` |
| 预计时长 | 15–20 min（安装/选树 5 min、主链 3 min、落盘校验 4 min、收尾/回读 3 min，余量留选树/自动化） |
| 人工配合 | **由 LEAD 在 CH-A 上操作（或自动化），不劳 LB**：在系统文件选择器中选择 内部存储/Download/XDownload（目录不存在则先新建 XDownload），点“使用此文件夹”→允许 |
| 人工不在时 | 若 LEAD 未在 CH-A 上操作且自动化不可用：窗口不开；已开窗则记录 `SAF_PICK_PROMPT`/超时原因并中止、照常收尾释放 |
| 窗口禁令 | 禁止 `svc wifi disable`（会断 adb）；禁止整表清理 reverse（会静默破坏同机其他会话的映射）；真实包 `cn.xdownload.mobile` 零操作 |
| 审批返回 | 批准后按本单执行；收尾回报注明“已卸载测试包 cn.xdownload.mobile.dev”，并释放 CH-A |

## 2. 窗口步骤（按序）

1. **主机预检**：核 APK 路径/大小/SHA；核脚本 SHA；确认 `coord_status=active`；不执行设备动作。
2. **启动（15–20 min 计时开始）**：脚本完成设备在线/解锁/前台、fixture 启动、`adb reverse` 仅本端口、安装 dev 包、`pm clear`、随后 `pm grant POST_NOTIFICATIONS`（授权在 clear 之后执行）。
3. **选树**：脚本启动 `am start -W -n cn.xdownload.mobile.dev/cn.xdownload.mobile.MainActivity --ez xdPickSaf true`；轮询 `run-as cn.xdownload.mobile.dev cat files/saf-tree.txt`（每 5s 写 `WAITING_FOR_SAF_PICK`），处理可能出现的 permissioncontroller 通知权限弹窗；脚本不点击系统文件选择器，由 LEAD 在 CH-A 上操作或自动化完成（不劳 LB）。超时 120s。
4. **引擎预热（W2c 前置）**：选树通过后先抓 `logcat-startup.txt`（`logcat -d -t 2000`）；`am force-stop cn.xdownload.mobile.dev`（保留数据与持久 SAF 授权）→ 普通启动 `am start -W -n cn.xdownload.mobile.dev/cn.xdownload.mobile.MainActivity`（不带 `xdPickSaf`/`xdP1Url`）→ 每 500ms 检查 app 前台与 `run-as cn.xdownload.mobile.dev ls -d files/engine`，最多 20s；`ENGINE_PREP start/wait/result=ready` 写 run.log；20s 未出现 engine 目录则 `ENGINE_PREP result=timeout reason=engine_not_initialized`，落盘 `logcat-engine-timeout.txt`、`engine-timeout-files.txt`、`dumpsys-activity-services.txt`、`ps-xdownload.txt` 后按 FAIL 收尾（不重跑）；就绪后抓 `logcat-chain.txt`。
5. **主链**：引擎预热就绪后启动主链，`--es xdP1Target 'saf:<uri>'`（uri 原样取自 `saf-tree.txt`），URL 为 `http://127.0.0.1:<port>/files/p1-chain.bin?size=6291456&seed=7&throttleBps=524288`；等待 `files/p1-chain.log` PASS。主链失败时脚本追加保存 `dumpsys activity services cn.xdownload.mobile.dev` 与 `ps -A | grep xdownload` 到证据；`device-files.txt` 保持在收尾前采集。
6. **落盘校验**：物理路径 `/storage/emulated/0/<rel>/p1-chain.bin` 做 `ls -l` + `sha256sum`（补充）；硬判据为 app 内探针 `am start -W -n cn.xdownload.mobile.dev/cn.xdownload.mobile.MainActivity --ez xdSafVerify true --es xdSafRelPath p1-chain.bin` → 20s 内轮询 `run-as cat files/saf-verify.log`，取最后一条 `result=ok|fail` 记录，要求 `exists=true`、`display_name=p1-chain.bin`、`size=6291456`、`sha256=D65B2C1DF3CB7C8B5AAB9C61646E781A0EC1C80EF6762D3C9D793C7C6BF8B7BB`；shell `content query/read` 输出仅存 `saf-document-*.txt` 作 WARN 证据（预期 Permission Denial，不进判据）。
7. **可选证据**：完成后 `dumpsys notification` 通知命中，复用 W1 判定；非硬判据，R5 相关不做。
8. **收尾**：停 fixture；`adb reverse --remove tcp:<port>`（仅本端口）；force-stop + KEYCODE_HOME；清理 SAF 测试文件（物理 `rm -f` + `test -f` 回读为硬判据；`run-as content delete` 仅尝试记录）；`pm clear`；`adb uninstall cn.xdownload.mobile.dev`；再次回读物理文件不存在；`pm list packages` 仅真实包。

推荐命令（窗口内以实际 `-OutDir` 为准）：

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File `
  mobile/android/scripts/cha-w2-test.ps1 `
  -Serial 192.168.200.161:5555 -Port 18766 `
  -Apk mobile/android/build/apk/XDownload-Mobile-P2-w3-debug.apk `
  -ExpectedSha256 1F4B6A2C55EFAA8440B928098559AEF72CE9A7A5E0B59206D75C467F3519A8CE
```

- 上述命令已回填 W2 修复轮受测 APK 的路径与 SHA-256（脚本接受 `-Apk`/`-ExpectedSha256`，默认亦指向该 APK）；首轮 `3679C017…F2D8DCD` 与旧候选只作历史参考。
- 临时失败/中止时脚本同样走收尾；USB/WiFi 掉线时按 `DEVICE_OFFLINE` 短路：停 fixture，跳过设备侧清理并记入 `cleanup.log`。

## 3. 逐项判据（全部满足才 PASS；exit 0）

- **选树**：`saf-tree.txt` 原始内容留档；`result=ok`，`uri=content://com.android.externalstorage.documents/tree/primary%3A…`，tree docId 为 `primary:Download/XDownload` 且包含 `Download/XDownload`，`persisted_flags` 含 READ|WRITE（实际字段为数值位图，3 即通过）。失败 reason：`saf_tree_result_cancel/fail`、`saf_tree_uri_invalid`、`saf_tree_not_primary`、`saf_tree_not_download_xdownload`、`saf_persist_denied`、`saf_tree_pick_timeout`。
- **引擎预热（W2c 前置门）**：`ENGINE_PREP result=ready`，且 `run-as ls -d files/engine` 成功；20s 内未出现 `files/engine` 记 `reason=engine_not_initialized`，`app 前台超时` 记 `reason=engine_prep_foreground_timeout`，均按 FAIL 收尾并保留 `logcat-engine-timeout.txt`、`engine-timeout-files.txt`、`dumpsys-activity-services.txt`、`ps-xdownload.txt`。
- **主链**：`files/p1-chain.log` 末行 PASS；8 列单调；含 add、downloading、paused-frozen（stableMs≥2000）、resumed、completed；completed total=completed=6291456。
- **SAF 文档侧（硬判据，app 内探针）**：`files/saf-verify.log` 最后一条有效记录满足 `result=ok`、`exists=true`、`display_name=p1-chain.bin`、`size=6291456`、`sha256=D65B2C1DF3CB7C8B5AAB9C61646E781A0EC1C80EF6762D3C9D793C7C6BF8B7BB`（`result.json.saf.safAppVerify*` 字段）；缺日志、result=fail、存在性/名称/大小/哈希任一不符即 FAIL（reason 前缀 `saf_app_verify_*`）。shell `content query/read` 仅 WARN 证据（`shellQueryOk`/`shellReadSha`/`shellEvidenceStatus=warn_non_hard`），Permission Denial 不判 FAIL。
- **物理路径（补充）**：`/storage/emulated/0/Download/XDownload/p1-chain.bin`（按实际 tree rel）存在且 `sha256sum` 等于上述预期；仅物理路径匹配不单独放行。字段写入 `result.json.saf`：`physicalPath`、`physicalSha`、`safAppVerifyResult`、`safAppVerifyDisplayName`、`safAppVerifySize`、`safAppVerifySha`、`safAppVerifyDocId`、`safAppVerifyReason`。
- **清理**：物理文件不存在（`cleanupPhysicalAbsent=true`，以 `rm -f` 后 `test -f` 回读为硬判据；`cleanupDocumentAbsent` 取同一结果）；`saf-content-read.bin` 仅本地证据；空目录 `XDownload` 保留（若为本窗新建，保留为空目录；由 LEAD/操作员决定是否保留，不得残留 `p1-chain.bin`）。
- **dev 卸载**：`adb uninstall cn.xdownload.mobile.dev` 成功，包列表无 dev；持久化 SAF 授权随卸载移除，未手动 revoke。
- **真实包零操作**：`cn.xdownload.mobile` 未启动、未 clear、未卸载；仅 `pm list packages` 读取核对。
- **完成通知**：命中为证据加分项，状态写入 `completion_notification`，不进硬判据。

## 4. 证据与失败处理

- 默认证据目录：`mobile/docs/p1/evidence/cha-w2-<yyyyMMdd-HHmmss>/`（可 `-OutDir`）。
- 关键文件：`run.log`、`result.json`、`saf-tree.txt`、`saf-verify.log`、`am-start-saf-verify.txt`、`saf-document-query.txt`（WARN）、`saf-document-read.txt`（WARN）、`saf-physical.txt`、`p1-chain.log`、`cleanup.log`、`screenshot-*.png`、`logcat-*.txt`、`am-start-engine-prep.txt`、`logcat-startup.txt`、`logcat-chain.txt`、`logcat-engine-timeout.txt`、`engine-timeout-files.txt`、`dumpsys-activity-services.txt`、`ps-xdownload.txt`、`device-files.txt`。
- 首轮失败证据（历史）：`evidence/cha-w2-20261220-1343/`，见 `saf-document-query.txt`/`saf-document-read.txt` 的 Permission Denial 与 `cleanup.log` 的 `device_cleanup_not_executed reason=DEVICE_OFFLINE`（误判根因已修）；`cleanup-manual.txt` 为 runner 手工收尾记录（dev 包已卸载、物理测试文件已删、reverse 已清、真实包零操作）。
- 失败时先留证再收尾：`Get-FailureExtras` 抓 UI dump/logcat/通知/截图；`result.json` 记 `result=FAIL/ABORT`、`reason`、`hostops_criteria.failures`、`saf` 与 `cleanupIssues`。
- 失败后固定收尾：清理 SAF 测试文件、卸载 dev 包；若清理项或卸载失败，`cleanupIssues` 列出并在退出码/原因中体现。

## 5. W1 口径差异（防重复计分）

- R6a（下载中 pending 观测）与 R6b（同名第二次运行）本窗不做：W2 主流程无这两项调用，相关参数与自测用例已移除；W1 同名变体等纯函数 helper 保留在脚本库中但本窗主流程零调用。
- W1 的 MediaStore 公共三证 helper 与回归用例保留；SAF target 不走 MediaStore 公共判据，`result.json` 记 `public.status=NOT_APPLICABLE`，改由 SAF 文档查询/content read + 物理路径校验。
- 本窗未改 APK/P1ChainHarness/其它脚本；未申请或占用 CH-A；窗口外不执行 adb 设备命令。

## 6. 自检

- 按任务给定 14 项禁用词表扫描本文件、`w2c-fix.md` 与 `cha-w2-test.ps1`：0 命中（全文、字面量）。
- 脚本全文无整表 reverse 清理参数；SelfTest 70/70、PS 5.1 Parser 0 错、BOM `EF BB BF`、WhatIf exit 0、HostPreflightOnly exit 0；详见 `w2c-fix.md`。
- 并发：本子代理交付时在跑 1 个子代理（自身）。
