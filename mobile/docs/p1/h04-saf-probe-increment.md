# H-04 SAF ops 探针与短窗准备增量（仅准备，未开真机）

- 日期：2026-12-20
- 范围：仅 `mobile/android/app/src/main/java/cn/xdownload/mobile/DebugProbes.kt`、`MainActivity.kt`（加 debug-only 探针入口）、新建 `mobile/android/scripts/cha-saf-ops-test.ps1`、新建本文件与 `saf-ops-window-execution.md`、新候选 APK 与 `build/safops/SHA256SUMS.txt`。`internal/`、`cmd/`、`mobile/contracts/`、既有 `cha-*.ps1`、既有 APK、主清单 `build/SHA256SUMS.txt`、`p1-review-criteria.md`、`p1-evidence-index.md`、`mobile/docs/p1/evidence/` 均未改动。
- 约束执行：未开真机/模拟器，未执行任何 adb/hdc 设备命令；未执行 git commit/push。
- 结论（准备态）：H-04 复审缺口（`deleteEntry`、`close(abort)`、`-2/-4/-3`、H2 幂等、内存/树遍历路径）的设备探针、脚本、判据、执行单与新 APK 已就绪；**设备验证仍为 UNVERIFIED，待 CH-A 窗口按执行单跑一次后由 `result.json` 判定**。

## 1. 改动文件（行数 / 大小 / SHA-256）

| 文件 | 行数 | 大小 (bytes) | SHA-256 | 变更 |
|---|---:|---:|---|---|
| `app/src/main/java/cn/xdownload/mobile/DebugProbes.kt` | 807（原 390） | 41,082 | `C673F3ACB339391428A990EB2384BBDE571BA0C51951BBBD87982F026F236268` | **修改**：新增 `maybeRunSafOps` + `runSafOps`（直调 AndroidHostOps + EngineClient 引擎路径）+ `findCompletedSafTask`/`fetchTask`/`parseActionRaw`/`safDocExists` |
| `app/src/main/java/cn/xdownload/mobile/MainActivity.kt` | 721（原 719） | 32,606 | `A095AC6C4A7E0BAAF9E47EDD5733227217A1DF14F8FBFA59AAAF4AAFC202938C` | **修改**：`onCreate`/`onNewIntent` 的 `BuildConfig.DEBUG` 块各加 1 行 `DebugProbes.maybeRunSafOps(applicationContext, intent)` |
| `scripts/cha-saf-ops-test.ps1` | 2117 | 132,310 | `A03C643FCDFB8A3B31021AE302A28B64AE5BCAE47A7ED9360E338627ACE41B49` | **新增**（BOM `EF BB BF`，Parser 0 错） |
| `build/apk/XDownload-Mobile-P2-safops-debug.apk` | — | 69,068,570 | `4D6F0047C19ABCE5B6B065D0E397AC8942A579AE91B9BD056D7FBB5B1FD4D4D3` | **新增候选**（另存，旧 APK 未覆盖） |
| `build/safops/SHA256SUMS.txt` | 1 | 128 | `B739C6F3669AF19FCA3C884E7E720C2EE832DDFAD3FC937CA0381A197452C44C` | **新增清单**（单行） |
| `docs/p1/saf-ops-window-execution.md` | 68 | — | — | **新增执行单** |
| `docs/p1/h04-saf-probe-increment.md` | 本文件 | — | — | **新增本文档** |

- 探针入口（仅 debug，`BuildConfig.DEBUG` 守卫，release 零入口）：Intent extra `xdSafOpsProbe=true`，可选 `xdSafOpsSlowUrl=<8MiB 限速 URL>`、`xdSafOpsDoneName=<已完成 SAF 文件名，默认 p1-chain.bin>`。
- 探针日志：`files/saf-ops-probe.log`，每行 `time=<ms> op=<name> ok=<true|false> [key=value ...]`；值只做 `%`/空白转义；`raw=<percent-encoded 引擎原始响应 JSON>`；不读取、不输出任何密钥。

## 2. 缺口逐项实现方式（直调与引擎路径）

### 2.1 deleteEntry（saf 目标）：内存 entry 路径 + 树遍历路径

- 引擎真实路径（`tasks.go` 602-629）：`task.action remove {deleteFiles:true}` → 若 `hostTasks[id]` 为 open 阶段先 `abortOpenHostLocked`（`closeFile(commit=false)`，其内已删除文档并移除 entry）→ `hostOps.DeleteEntry(cur.TargetRef, cur.RelPath)` → `sched.Remove`。已完成任务：发布时 `closeFile(commit=true)` 已移除 entry，`abortOpenHostLocked` 对非 open 阶段直接返回 → `DeleteEntry` 查内存 entries 无匹配 → **树遍历** `findDocumentUnderTree` → `deleteDocument`。下载中任务：同样先 abort（entry 已清）→ `DeleteEntry` 走**树遍历**并命中「无匹配 → 0」幂等。
- 结论：**引擎路径的 deleteEntry 总是走树遍历分支**（completed 任务：文档真实存在并被树遍历删除；downloading 任务：abort 已删，树遍历 no-match 返回 0）。探针用 `engine_completed_remove`/`engine_completed_doc_after` 记录「树遍历真实删除」，用 `engine_abort_remove`/`engine_abort_doc_after` 记录「abort 删除 + 树遍历幂等」。
- **内存 entry 路径**（`AndroidHostOps.deleteEntrySaf` 509-541）由探针直调覆盖：UI 进程构造 `AndroidHostOps(context)`（同 UID、同持久 SAF 授权）→ `openWrite(valid, "h04-mem-delete.bin")` 成功（entry 入内存 map，**不调用 closeFile**）→ `deleteEntry` 命中 `entries[targetRef+relPath]` 内存分支 → `deleteDocument` → 探针 `safDocExists` 确认 `exists=false` → 再次 `deleteEntry`（无 entry）走树遍历 no-match → 0。对应行：`deleteEntry_memory_direct_open`、`deleteEntry_memory_direct`（code=0）、`deleteEntry_memory_direct_exists_after`（exists=false）、`deleteEntry_memory_direct_repeat`（code=0）。
- 树遍历直调路径另覆盖：`commit_direct_open` → `commit_direct_close`（code=0）→ `commit_direct_exists_after_commit`（exists=true）→ `deleteEntry_tree_direct`（code=0；entry 已在 close 移除，走树遍历）→ `deleteEntry_tree_direct_exists_after`（exists=false）→ repeat（code=0）。
- 重复 remove 幂等：已完成任务 `engine_completed_remove_repeat` 与下载中任务 `engine_abort_remove_repeat` 均记录引擎原始响应，期望信封 `ok=true` 且 item `ok=false`、`error.code=E_NOT_FOUND`（`task not found`）；脚本用 `Test-SafEngineRawResponse` 单独复算 raw。

### 2.2 close/abort（commit=0）

- Go 路径确认（`tasks.go` 602-629 + `hostops.go` 291-307 + 371）：下载中 remove deleteFiles=true 命中 `ht.phase==open` → `abortOpenHostLocked`：`os.NewFile(fd).Close()` → `CloseFile(targetRef, relPath, fd, false, finalSize)`（`finalSize` 取私有 staging 文件大小）→ `ht.phase=aborted`。`AndroidHostOps.closeFileSaf(commit=false)`（375-405）对 `entry.uri` 调 `DocumentsContract.deleteDocument`，`FileNotFoundException/SecurityException/IllegalArgumentException/其它` 只记日志，随后移除 entry 并返回 0。之后 `DeleteEntry` 树遍历无匹配返回 0。
- 引擎路径验证：探针 `task.add` 一个 8MiB、`throttleBps=262144`（约 32s）的 `saf:` 任务（fileName `h04-saf-abort.bin`）→ 轮询 `task.get` 到 `state=downloading && completedBytes>0`（`engine_abort_active`）→ 立即 `task.action remove {deleteFiles:true}` → 记录 raw（`engine_abort_remove`，item.ok=true）→ 探针 `safDocExists` 确认 `exists=false`（`engine_abort_doc_after`，无残留）→ 再次 remove 记录 `E_NOT_FOUND`（`engine_abort_remove_repeat`）。
- 直调验证：`openWrite(valid, "h04-abort-direct.bin")` → `abort_direct_exists_before`（exists=true）→ 关闭原始 fd（`ParcelFileDescriptor.fromFd(fd).close()`，与引擎先关 fd 再调 close_file 的顺序一致）→ `closeFile(commit=false)`（`abort_direct_close`，code=0）→ `abort_direct_exists_after`（exists=false）→ 再次 `closeFile(commit=false)`（`abort_direct_close_repeat`，code=0）。

### 2.3 错误码分支与 H2 幂等（app 进程内直调 `AndroidHostOps`）

| 目标 | 触发方式（探针 op） | 期望 |
|---|---|---|
| `-2 → E_STORAGE_PERMISSION` | 未授权 tree URI `saf:content://com.android.externalstorage.documents/tree/primary%3ADownload%2FNoSuchGranted`：`openWrite`（`openWrite_unauth`）与 `deleteEntry`（`deleteEntry_unauth`）；`resolver.query/createDocument` 抛 `SecurityException` 被 SAF 分支捕获 → -2 | code=-2（不影响已选树授权） |
| `-4 → E_INVALID` | 7 个非法 relPath：`../escape.bin`、`/abs.bin`、`a//b.bin`、`a/./b.bin`、`bad:name.bin`、`trail/`、空串；分别 `openWrite`/`deleteEntry`（`openWrite_invalid_rel`/`deleteEntry_invalid_rel` 各 7 行）；非法 targetRef `saf:not-content`（`openWrite_invalid_target`/`deleteEntry_invalid_target`） | code=-4 |
| `-3 → E_UNSUPPORTED` | 未知 targetRef `bogus:foo`：`openWrite`、`deleteEntry`、`closeFile(commit=true)`、`closeFile(commit=false)`（`openWrite_unsupported`/`deleteEntry_unsupported`/`closeFile_unsupported_commit`/`closeFile_unsupported_abort`） | code=-3 |
| H2 幂等 | entry 不存在时：`closeFile(commit=false)`（`closeFile_absent_abort`）→ 0；`closeFile(commit=true)`（`closeFile_absent_commit`）→ -1；`deleteEntry`（`deleteEntry_absent_tree`）→ 0；另有各 repeat 行 | 0 / -1 / 0 |
| 文档不存在确认 | 探针 `safDocExists`：按 displayName 逐级查 children，再查目标 document URI 是否还有行；`exists` 取 `true/false/unknown`（SecurityException 等记 unknown，判据只认明确的 false） | exists=false |

- `-3` 说明：`AndroidHostOps` 中 `UnsupportedOperationException → -3` 的 SAF provider 分支未在设备构造；本轮以「未知 targetRef 的 UNSUPPORTED 分类」覆盖 -3 实际返回（见 §5 未覆盖风险）。

## 3. 脚本 `cha-saf-ops-test.ps1`（2117 行）

- 结构：主机校验（APK SHA 对照 `build/safops/SHA256SUMS.txt` 或 `-ExpectedSha256`、aapt 包名/入口、脚本接线 AST 检查）→ 设备在线预检 → fixture（127.0.0.1:18773）→ `adb reverse tcp:18773`（仅本端口，端口已存在则中止）→ `install -r` → `pm clear dev` → `pm grant POST_NOTIFICATIONS` → `--ez xdPickSaf true` 等待选树（轮询 `run-as cat files/saf-tree.txt` ≤180s，每 5s 提示 `SAF_PICK_PROMPT`/`WAITING_FOR_SAF_PICK`）→ 引擎预热（force-stop 保留持久授权 → 普通启动 → 前台 + `files/engine` ≤20s）→ 主链（`xdP1Url` 6MiB@524288 + `xdP1Target saf:<uri>`，解析 `p1-chain.log` 8 列、`paused-frozen` ≥2s、`PASS`）→ 探针（`xdSafOpsProbe` + `xdSafOpsSlowUrl`，等 `op=finish` ≤90s）→ 解析 `saf-ops-probe.log` 并逐项判据 → 物理 `ls -l` 核对 → 收尾。
- SAF 选树：脚本不点击系统选择器；仅 `Invoke-PermissionDialogStep` 在 UI dump 根包为 `com.android.permissioncontroller`、文案含「发送通知」/「XDownload」且按钮「允许」可点时点击。
- 参数引用：`Quote-DeviceShellArg` 对 URL（含 `&`）与 `saf:<uri>`（含 `%`）整体单引号包裹；所有 input 前无其它包点击（仅权限弹窗校验前台包名）。
- 收尾（finally 始终执行）：停 fixture → `reverse --remove tcp:<Port>`（不含整表清理）→ `am force-stop dev` → `KEYCODE_HOME` → `pm clear dev` → `adb uninstall cn.xdownload.mobile.dev` → 核对 `package_present_after_uninstall=False`、`xdownload_packages_after_cleanup=cn.xdownload.mobile only_real_package=True` → 删 `/sdcard/xd-safops-perm.xml` 并回读 → 证据副本（probe/saf-tree/p1-chain/tasks）写入 OutDir。
- 判据字段：`pickOk`、`flagsOk`、`chainPass`、`probeFinish`、`deleteEntryEngineCompleted`、`deleteEntryRepeat`、`abortEngineActive`、`abortEngineClose`、`abortEngineRepeat`、`directAbortClose`、`directAbortDeleted`、`errorMinus2`、`errorMinus4`、`errorMinus3`、`idempotencyH2`、`deleteEntryMemoryPath`、`deleteEntryTreePath`；物理三项为 `PASS/WARN/FAIL`（ls 不可用记 WARN，列出且存在记 FAIL）。`result=PASS` 仅当上述 17 项全 PASS、`failures=[]`、`cleanupIssues=[]`。
- 失败留证：`Get-FailureExtras` 落 `logcat-<stage>.txt`、探针/链路/任务文件副本、`screenshot-<stage>.png`。

## 4. 构建、单测与自检结果（本机实测）

- 构建前进程扫描：无 XDownload Gradle 构建（仅空闲 Gradle/Kotlin daemon 与他项目日志）；`PRE_BUILD_XDOWNLOAD_PROCS=0`。
- 命令（工作目录 `mobile/android`）：`.\gradlew.bat :app:assembleDebug :app:testDebugUnitTest --console=plain --no-daemon` → **exit 0**，`BUILD SUCCESSFUL in 1m 25s`，46 actionable tasks: 8 executed, 38 up-to-date（日志 `build/safops/gradle-build.log`）。
- 首轮 APK zip 空洞：`TOTAL_GAP=467622`、`BIG_GAPS=1 [classes4.dex 467586]`（zipflinger 已知现象）→ 删除本次 `app/build/outputs/apk/debug/app-debug.apk`（路径已校验）→ `.\gradlew.bat :app:assembleDebug --console=plain --no-daemon` → **exit 0**（`BUILD SUCCESSFUL in 31s`，日志 `build/safops/gradle-repackage.log`）→ `ZIP_ENTRIES=120`、`TOTAL_GAP=40`、`BIG_GAPS=0`。
- 单测：`app/build/test-results/testDebugUnitTest/*.xml` 8 套件合计 **total=46 failures=0 errors=0 skipped=0**（`SafTargetTest` 7、`MediaStorePathsTest` 4、`SettingsFormatTest` 4、`TaskErrorTextTest` 2、`TasksReducerTest` 6、`SharePayloadParserTest` 9 等；无新增 Kotlin 单测）。
- dex 标记（逐 dex 读字节）：`xdSafOpsProbe`=1、`xdSafOpsSlowUrl`=1、`saf-ops-probe.log`=1、`h04-saf-abort.bin`=1。
- aapt2 badging：`package: name='cn.xdownload.mobile.dev' versionCode='2000000' versionName='2.0.0-dev'`，launchable `cn.xdownload.mobile.MainActivity`，权限集与既有候选一致（未新增）。
- 脚本自检（Windows PowerShell 5.1）：
  - `powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\scripts\cha-saf-ops-test.ps1 -SelfTest` → `SELFTEST result=PASS pass=28 fail=0 total=28`，**exit 0**（日志 `build/safops/selftest.txt`）。
  - `-WhatIf -OutDir build/safops/check-whatif` → 主机校验通过、不调 adb、不启动 fixture，`RESULT=WHATIF REASON=plan_only EXIT=0`（`build/safops/check-whatif.txt`）。
  - `-HostPreflightOnly -OutDir build/safops/check-hostpreflight` → fixture 健康、main 6MiB SHA-256 `D65B2C1D…B7BB`、abort HEAD size=8388608、fixture.log 共享读 OK、fixture 按命令行校验停止，`RESULT=HOSTPREFLIGHT REASON=fixture_health_ok EXIT=0`（`build/safops/check-hostpreflight.txt`）；退出后 `node fixture-server` 进程数 0。
  - Parser：`[Parser]::ParseFile` → `PARSE_ERRORS=0`；脚本前 3 字节 `EF BB BF`；脚本/自检不含 `--remove-all` 标记（静态策略用例 27）；仅 `uninstall cn.xdownload.mobile.dev`（`$Package`），真实包零命令操作。
- 脚本 SelfTest 覆盖（28 项）：win32/adb shell 引号（含 URL `&` 与 `saf:` `%`）、SAF 百分号编解码、`saf-tree.txt` 解析、选树通过与否定（flags、requested、docId 不匹配）、选树等待状态机、fixture 预检原因、引擎预热状态机、引擎 raw 响应解析（成功/重复 remove `E_NOT_FOUND`/信封失败/错误码不符）、探针整体评估（好样本/缺 op/错码/`ok=false` 行/`finish` 失败/非法 rel 行数不足）、探针 key=value + raw 编码回读、物理缺失评估（absent/present/权限不足/目录缺失）、前台焦点解析、权限弹窗允许/跳过（前台不匹配、非通知）、脚本 AST 接线、接线错字检测、静态策略（无整表清理/真实包零命令/dev 卸载存在/BOM）。

## 5. 未覆盖与风险（未计 PASS）

1. **设备态仍 UNVERIFIED**：本轮仅准备件；以上均为主机侧构建/单测/自检结果。H-04 设备判据须由 CH-A 窗口执行后以 `result.json` 为准；执行前 `p1-review-criteria.md` 的 H-04 状态由主会话按流程处理（本任务未改判据/索引）。
2. **`-2` 构造依赖 provider 行为**：`NoSuchGranted` tree URI 未授权时预期 `SecurityException`；若 EMUI/ExternalStorageProvider 返回其它异常（如 `IllegalArgumentException`/`FileNotFoundException`），探针记录实际 code 并判 FAIL（窗口失败留证），不伪造 PASS。
3. **`-3` 仅覆盖未知 targetRef 分类**：`AndroidHostOps` 的 SAF `UnsupportedOperationException` 分支（provider 对某操作抛出该异常）未构造；`bogus:foo` 的 openWrite/deleteEntry/closeFile 返回 -3 已覆盖。
4. **内存 entry 路径仅直调**：引擎 `remove deleteFiles=true` 总是先 abort 或 entry 已在 commit 时移除，故引擎路径 deleteEntry 均走树遍历；内存 map 命中分支由探针直调 `deleteEntry_memory_direct` 覆盖（同 UID、真实 SAF provider）。
5. **`deleteDocument` 返回 false 的复查分支**（内存匹配 `!ok && documentExists` / 树遍历 `!ok` 再查）未构造，保持 UNVERIFIED。
6. **rename/原子提交** 仍未实现（既有 §8 未决）；`saf:` 目标冲突 `overwrite` 语义沿用既有 `openWrite` 复用同名文档；`SafSession` 解析/`-2/-4/-3` JNI 文本映射未改动（`xdhost_jni.cpp` 零改动）。
7. **物理路径核对**：脚本用 `adb shell ls -l <物理目录>` 判定；若 shell 权限受限则记 WARN（不阻断），app 内探针 `safDocExists` 为硬判据。
8. **窗口时长**：选树等待 ≤180s（人工一次），主链 6MiB@512KiB/s 约 12–25s，探针 8MiB@262144（约 32s 满速）在首字节后立即 remove，整体预计 15–25min；窗口内只跑一次。

## 6. 排除项（证伪/取舍）

- **排除改动 `internal/`/`cmd/`/`contracts/`**：Go 侧既有 remove/abort 流程已满足 H-04 场景（`tasks.go` remove 先 abort 再 DeleteEntry；`hostops.go` abort 调用 `CloseFile(commit=false)`）；本轮零改动，`go test` 未重跑（仅核对源码）。
- **排除复用 `xdSafVerify` 作为删除判据**：shell uid 无持久 SAF 授权（W2d 已实证 Permission Denial）；删除/存在性判定改为 app 进程内 `safDocExists`（同 UID 持久授权）。
- **排除修改 `AndroidHostOps.kt`/`SafTarget.kt`**：错误码与幂等语义已实现且单测/SelfTest 已有基础；本轮仅补设备探针入口。
- **排除把引擎 raw 响应仅解码后落盘**：探针同时落 percent-encoded 原始 JSON（`raw=`），脚本用 `Test-SafEngineRawResponse` 独立复算 item ok/code，避免只信探针自报字段。
- **排除整表清理 reverse 与真实包命令**：脚本仅 `reverse --remove tcp:18773`；真实包只出现在 `pm list packages` 只读核对中。

## 7. 自检

- 改动范围：仅限任务允许的 Kotlin 两文件（debug 探针）、新脚本、新文档、新 APK 与 `build/safops/*`；冻结 APK `FFAE2F8D…58AA`（69,013,246B）、`1F4B6A2C…19A8CE`（68,987,242B）、`3679C017…8DCD`（68,931,866B）与主清单 `SHA256SUMS.txt`（892B，`EF338182…3490`）实测未变；既有 `cha-*.ps1` 未写入。
- 禁用词自检：对 `h04-saf-probe-increment.md`、`saf-ops-window-execution.md` 按任务给定 14 词表（字面量）做子串检索，0 命中（范围：上述两文件全文；维度：字面量）。
- 无真实密钥/口令写入探针、日志、脚本或本文档（探针只读 saf-tree/任务/响应，不触碰 SecretStore）。
