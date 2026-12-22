# XDownload 重构 P1 独立复审报告（LEAD 第三方复审）

**结论：RETURN（不建议 LEAD 在现状下批准 P1 完成）**

- 复审日期：2026-12-20（Asia/Shanghai）
- 复审身份：LEAD 派出的独立第三方复审子代理（agent-2）
- 复审范围：`XDownload/` 当前工作树、`mobile/docs/p1/` 判据/证据索引与 `mobile/docs/p1/evidence/` 原始证据、候选 APK 与构建清单
- 只读约束执行情况：本次复审未修改源码、候选 APK、清单、证据目录与既有文档；仅新增本报告。未开设备窗口、未执行 adb/hdc、未申请/占用/释放任何通道。**无新设备窗口**。
- 结论依据：`p1-review-criteria.md` §4.4 规定“任一 MUST 出现哈希不符、证据窗口混用、失败窗计入 PASS、或 H-03 未闭环 → RETURN”，且“假 PASS”属 RETURN 情形。本次发现 H-04 以 PASS 记入但 delete/abort/错误分支缺设备证据（MUST），G-03 缺口清单漏列这些 UNVERIFIED 子项（MUST），D-06 脚本版本绑定 5/6 窗缺窗内证据（MUST）。因此不满足实现方自报的 **27 PASS / 1 DEFERRED**，独立复核为 **MUST 24 PASS / 2 UNVERIFIED / 1 FAIL / 1 DEFERRED**。

---

## 1. 复算环境与基线

- 主机：Windows；工作区 `B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace`；项目根 `XDownload/`；Android 工程 `XDownload/mobile/android/`。
- 工具：Node.js、Go、JDK/Gradle（本机缓存）、Android NDK `llvm-nm`。
- 隔离构建副本：`C:\Users\ZhenAn\AppData\Local\Temp\xd-p1-review-f501aafb`（由 `mobile/android` 的源码/Gradle 文件复制，未覆盖仓库冻结件）。
- 冻结件基线（`Get-FileHash -Algorithm SHA256`，exit 0）：

| 文件 | 大小 (bytes) | SHA-256 | 复核 |
|---|---:|---|---|
| `mobile/android/build/apk/XDownload-Mobile-P2-e04ui-legacy-fix-debug.apk` | 69,013,246 | `FFAE2F8DD50B8A66CB539F30B79BC819407F57344F74868D65C08484B3EB58AA` | 与索引/1647 一致 |
| `...P2-w3-debug.apk` | 68,987,242 | `1F4B6A2C55EFAA8440B928098559AEF72CE9A7A5E0B59206D75C467F3519A8CE` | 一致 |
| `...P2-e04-final-debug.apk` | 68,931,866 | `3679C01770BA45DC801802BE9B6C1FE29AA0067D520BB3965D18A82E5F2D8DCD` | 一致 |
| `...P2-e04-ui-debug.apk` | 68,925,834 | `372BCC9536C2C742712026108A52A39E6ADAD597C0883202B173A10C0ACED3DE` | 一致 |
| `...P1-W10-hostops-fixed-debug.apk` | 68,617,323 | `8B7AB2572A744806C34055F96A4E5AC197A356F4B471E9D63D5ED940B5A79734` | 一致 |
| `...P1-W10-debug.apk` | 68,547,707 | `F21CF5C35967FC3A6CA96218CBE9E06BE9B61EEBF6D47936757D853CD59C3B29` | 一致 |
| `...P1-W10-hostops-debug.apk` | 68,611,291 | `12D9471898F2EC23E0A713BF13BD0AF48E5F5FBE1538E3BA39BFC5F9AE9DC15B` | 一致 |
| `mobile/android/build/SHA256SUMS.txt` | 892 | `EF338182F44F6C100DEB980E96C5E6B97C60FD2F99B307882E067BB65A343490` | 一致 |
| `mobile/android/build/e04ui-fix/SHA256SUMS.txt` | 261 | `672CB5D96DA99928505A178E91D3F8D602F2E2DD7C4ED3D0C0486C19882D472C` | 一致 |
| `mobile/android/build/e04-final/SHA256SUMS.txt` | 487 | `4B558EBCFC794D189B191A33EB7529AEE85BCE3A4687FBB7EC342FB39CAE2EDA` | 一致 |
| `mobile/android/build/w3/SHA256SUMS.txt` | 124 | `A060C8ECE989FD1252C3227DB64E61D6FAD84BF215EBB65415C58E4B1C7B7903` | 一致 |
| `mobile/android/app/src/main/jniLibs/arm64-v8a/libxdengine.so` | 28,757,832 | `0642F8D2CF368610B9D0E7186C5A53552F2E86A944B3D8115BF6DFC3AC80F05D` | 主清单一致 |
| `mobile/android/app/src/main/jniLibs/arm64-v8a/libxdhost.so` | 254,848 | `4B5A38FA6759474DAB26F0F89904D59B21B72AED460E542E1DE09A81025F1D2A` | 主清单一致 |
| `mobile/android/build/e04-final/symbols.txt` | 77,123 | `22DAE9CB59B234912DE9583770884ADB85DBB1F81C3DE79BA4C8CF62748EC2C0` | 主清单一致 |

清单逐行复算：`build/SHA256SUMS.txt` 7/7 行、`build/e04ui-fix/SHA256SUMS.txt` 2/2 行、`build/e04-final/SHA256SUMS.txt` 4/4 行、`build/w3/SHA256SUMS.txt` 1/1 行，size 与 SHA-256 全部 OK（exit 0）。

脚本基线（`Get-FileHash` + `Get-Content` 行数，exit 0）：

| 文件 | 大小 | 行数 | SHA-256 |
|---|---:|---:|---|
| `scripts/cha-chain-test.ps1` | 72,003 | 1,241 | `687ABD8DD7475B9A8ECCCCC5BB1A23B24F1B849CCA3767C1B814B07367301C6A` |
| `scripts/cha-hostops-test.ps1` | 156,015 | 2,385 | `446A9B9C1921B6B14DED4F8BDB4F04C28177144B53CF41CA22DE83D21F922810` |
| `scripts/cha-w1-test.ps1` | 225,677 | 3,413 | `6ED3EE5054D1F8E246C6BEC4FF615C34E55645551C894B6AB830C3F72970633B` |
| `scripts/cha-w2-test.ps1` | 256,081 | 3,877 | `0166A6981235383D189BF5661FA0C26D80754F365F20DC14D61957E04B67AAE5` |
| `scripts/cha-w3-test.ps1` | 283,869 | 4,167 | `384E97696FBE39BB3B5D9543AFFBFFAFF031444338A2DE20D40D2C2127993D6A` |
| `scripts/cha-pre-review-test.ps1` | 169,534 | 2,667 | `07B9DDE7BC5EEFCB5480E8D5CBE2A264E6FDD887046238918C8AB768B48FA222` |

候选 APK 内 native 库与主清单一致（对 APK 做 zip 逐条目 SHA-256）：`FFAE2F8D`、`1F4B6A2C`、`3679C017` 三个 APK 内 `libxdengine.so` 均为 `0642f8d2…f05d`，`libxdhost.so` 均为 `4b5a38fa…1d2a`；`8B7AB257` 内 `libxdengine.so` 为旧 `da251309…811d`（与其历史清单一致）。

候选 APK 脱敏/路径扫描（对两个当前候选 APK 字节按 Latin-1 搜索）：`ZhenAn`、`deepseek-harness`、`default-workspace`、`B:\Users`、`C:\Users`、`B:\dev`、`P:\Program Files` 均 **0 命中**。未发现构建机用户名/工作区路径泄漏。P1 候选是 debug 包（`applicationIdSuffix=.dev`），release 构建与 release 脱敏步骤不在本轮产物内。

---

## 2. 独立复算命令与结果（命令原文 + exit code）

1. 契约校验：
   - `cd XDownload; node mobile/tools/contract-check.mjs` → stdout 末行 `CONTRACT-CHECK PASS checks=39 examples=9 files (6 valid, 3 invalid expected)`，**exit 0**。
   - `cd XDownload; node mobile/tools/codegen/generate.mjs --check` → `CODEGEN-CHECK PASS files=9 out=mobile/contracts/generated`，**exit 0**。
   - Kotlin 4 文件逐文件哈希：`XdAliases.kt` `C08E9979…EB8F`、`XdConstants.kt` `E2E60DF5…3B60`、`XdEnums.kt` `D60A6398…D9A`、`XdModels.kt` `BB1B7895…4463`，Android `app/src/main/java/cn/xdownload/mobile/core/contract/` 对应 4 文件 `same=True`（exit 0）。
   - `node -e "…errors.json…"`：`codes` 存在、四语言 `zh-CN/zh-TW/en/ko`；契约检查已断言 18 码 × 4 语言 key 引用与 default retryable（exit 0）。
2. 工具链：
   - `node mobile/tools/fixture-server/selftest.mjs` → `FIXTURE-SELFTEST PASS checks=29 failures=0`，**exit 0**。
   - `node mobile/tools/contract-runner/runner.mjs --cases mobile/contracts/cases/p1-chain.cases.json --adapter mock` → `RUNNER PASS case=p1-chain adapter=mock steps=11/11 validations=45 events=9 seq=1..9 monotonic=true contiguous=true`，**exit 0**。
   - `node mobile/tools/contract-runner/adapters/xdengine-adapter.selftest.mjs` → `XDENGINE-ADAPTER-SELFTEST PASS checks=12 failures=0`；负例 A `RUNNER FAIL … exit=1` 被断言通过；**exit 0**。
3. Go 引擎：
   - `cd XDownload; $env:CGO_ENABLED='0'; go test -count=1 ./internal/enginefacade/... ./internal/engineffi/... ./cmd/xdengine-adapter/...` → `ok enginefacade 15.224s / ok engineffi 1.921s / ok xdengine-adapter 1.733s`，**exit 0**。
   - 测试计数（`go test -count=1 -v`）：facade 顶层 `RUN=23 PASS=23 FAIL=0`，ffi `5/5/0`，adapter `2/2/0`（exit 0）。注：判据表写的“facade 13”是旧计数；当前源码含 E-04/H-03/hostops 新增用例，实际 23 项全部通过。
   - `go vet ./internal/enginefacade/... ./internal/engineffi/... ./cmd/xdengine-adapter/...` → **exit 0**。
   - `go build ./internal/enginefacade/... ./internal/engineffi/... ./cmd/xdengine` → **exit 0**。
   - `go test -count=1 ./internal/core/scheduler/... ./internal/core/segmenter/... ./internal/core/persist/...` → 三包 `ok`（25.124s / 93.255s / 1.895s），**exit 0**。
   - `go test -count=1 -v -run 'TestH03' ./internal/enginefacade` → 4 项 `PASS`（RefSecretsNotPersisted、RestartRehydrates、LegacyPlaintextScrubbed、BackupPlaintextScrubbed），**exit 0**。
4. ABI/符号：
   - 对 `app/src/main/jniLibs/arm64-v8a/libxdengine.so` 执行 NDK `llvm-nm -D --defined-only`，命中 8 个导出符号：`xd_abi_version`、`xd_create`、`xd_call`、`xd_subscribe`、`xd_unsubscribe`、`xd_destroy`、`xd_free`、`xd_set_host_ops`（exit 0）。`cmd/xdengine/xd_engine.h` 的 `xd_host_ops` 四回调（open_write/close_file/delete_entry/resolve_secret）签名、所有权与线程约定在头文件中写明。
5. Android 隔离构建（未覆盖冻结件）：
   - 复制 `mobile/android/{build.gradle.kts,settings.gradle.kts,gradle.properties,gradlew,gradlew.bat,gradle/,app/build.gradle.kts,app/proguard-rules.pro,app/src/}` 至 `%TEMP%\xd-p1-review-f501aafb`。
   - `.\gradlew.bat :app:assembleDebug :app:testDebugUnitTest --console=plain --no-daemon` → `BUILD SUCCESSFUL in 1m 14s`，**exit 0**；产物 `app/build/outputs/apk/debug/app-debug.apk` 大小 69,013,246、SHA-256 `FFAE2F8D…58AA`；测试结果 `total=46 failures=0 errors=0 skipped=0`。
   - `.\gradlew.bat :app:testDebugUnitTest --rerun-tasks --console=plain --no-daemon` → `BUILD SUCCESSFUL in 1m 3s`，**exit 0**；`total=46 failures=0 errors=0 skipped=0`（非缓存重跑）。
   - 仓库现有 `app/build/test-results/testDebugUnitTest/*.xml` 8 个套件合计 46 项、0/0/0，与隔离构建一致。
6. 证据 JSON 与脚本：
   - `node -e` 对 6 个 `result.json` 执行 `JSON.parse`，**exit 0**；`result=PASS`，APK SHA 绑定分别为 1132→`F21…`、1155/1230→`8B7…`、1503/1528→`1F4B…`、1647→`FFAE2F8D…`；仅 1647 的 `scriptSha256` 为 `07B9DDE7…A222`。
   - `powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\scripts\cha-pre-review-test.ps1 -SelfTest` → `SELFTEST result=PASS pass=49 fail=0 total=49`，**exit 0**；脚本无 `--remove-all`；BOM `EF BB BF`。

---

## 3. 逐项复核表（30 条）

说明：状态按独立复算填写；“证据”给关键字段原文/路径；“命令+exit”对应上节编号与结果。

| ID | 原状态 | 复算状态 | 证据（关键字段原文） | 命令+exit | 备注 |
|---|---|---|---|---|---|
| C-01 | PASS | **PASS** | `CONTRACT-CHECK PASS checks=39 examples=9 files (6 valid, 3 invalid expected)`；`v` const 1 | `contract-check` exit 0 | 一致 |
| C-02 | PASS | **PASS** | `CODEGEN-CHECK PASS files=9` | `generate.mjs --check` exit 0 | 一致 |
| C-03 | PASS | **PASS** | schema/errors 18 码；四语言 `zh-CN/zh-TW/en/ko`；每码 `err.<CODE>` 与 default retryable | `contract-check` exit 0 | 一致 |
| C-04 | PASS | **PASS** | 4 个 Kotlin 生成物与 Android 拷贝逐文件 SHA 相同（`same=True`×4） | `Get-FileHash` exit 0 | 一致 |
| C-05 | PASS | **PASS** | `contract-v1-freeze.md` D-01..D-10 齐全；D-06 缺席/null、README §3.3/§8.1 的 64KB、§6.4 P4 扩展边界明确；P4 方法未混入 `methods` | 文档核对 exit 0 | 一致 |
| E-01 | PASS | **PASS** | `go test` facade/ffi/adapter 全 `ok`；`go vet`/`go build` 无输出 exit 0 | 上节 3 exit 0 | facade 实际 23 tests（旧表 13 为过期计数） |
| E-02 | PASS | **PASS** | 8 个 `xd_*` 导出符号；`xd_host_ops` 四回调签名/所有权/线程约定在 `xd_engine.h` | `llvm-nm` / 文档 exit 0 | 一致 |
| E-03 | PASS | **PASS** | fixture 29/29；MOCK 11/11；adapter 12/12；负例 exit 1 | 上节 2 exit 0 | 一致 |
| E-04 | PASS | **PASS** | Go E-04 测试 5 项全 PASS（`MaxConcurrentGate`/`ConnectionsWiring`/`DefaultTargetRefSettingsAndTaskAdd`/`InvalidStoredDefaultTargetRefRejected`/`ConflictAskPolicy`）；`r2-probe.log` `step=finish ok=true succeeded=14 failed=0`；1647 A1 `UI_TARGET_PUBLIC engineReadback=mediastore:downloads attempts=1 elapsedMs=335`、`UI_TARGET_PRIVATE private attempts=1 elapsedMs=282`；A2 `ASK_DIALOG shown=True title=True msg=True renameCandidates=1 overwriteCandidates=1 skipCandidates=1 cancelCandidates=1`、`ASK_RENAME_TASK ok=True id=8ef81486084f93fa`、任务 `state=completed completed=4096 total=4096`、`ASK_CANCEL dialogGone=True sheetStill=True afterCount=1 has2=False` | `go test`/证据核对 exit 0 | 1647 候选（FFAE）实点；Go 实现+测试+最终构建（3679C017）成立。`TestE04ConflictAskPolicy` 含 host ask→`E_UNSUPPORTED` |
| H-01 | PASS | **PASS** | 1155 `result=PASS`；`public-download.txt` Row 12 `_display_name=p1-chain.bin relative_path=Download/XDownload/ _size=6291456 _data=/storage/emulated/0/Download/XDownload/p1-chain.bin is_pending=0`；`publicSha256=D65B…B7BB`；`privateTargetFilePresent=false`；`public_cleanup_media_rows_before=1 … public_test_file_remaining=False media_rows_after=0` | 证据核对 exit 0 | 一致 |
| H-02 | PASS | **PASS（残余子项 UNVERIFIED）** | `secretstore-probe-put.log` 两 ref `put result=ok … readback=match`（headers 16B/36、proxy 14B/22）；`secret-store-prefs.xml` 337B 仅 `v1:` 两信封；`secretstore-probe-get-restart.log` `get result=ok … readback=present`；`secretstore-probe-delete.log` `remove … removed=true` 后 `get readback=absent`；`logcat-hostops-chain/restart.txt` 各 `resolveSecret ok key=headers/proxy`；JVM `SecretStorePureTest` 10/10 | 证据核对/测试 exit 0 | 坏信封、密钥失效异常分支设备未实测，文档已单列 UNVERIFIED，未计入 PASS |
| H-03 | PASS | **PASS** | W3 1528：`tasks.json` 1265B，含 `headers_ref`/`proxy_ref`，无 `headers`/`proxy` 值键与明文，`fingerprint.sha256=d65b…b7bb`；`fixture.log` 头 SHA `3f8d…` 命中 4 次且 4 行 `note=proxy_absolute_form`（含 aborted 行 `proxy_absolute_form,aborted`）；`logcat-*` `resolveSecret ok`；1647：`LEGACY_SCRUB observed=True row=True state=paused headersKey=False proxyKey=False plaintext=False elapsedMs=91`；`LEGACY_BACKUP present= contains_plaintext=False`；`legacy-tasks-after-scrub.json` 行 `e04a1e6ac0000001` 保留 `paused`、无 headers/proxy；`legacy-probe.log` `code=E_STATE`、内层 `results[0].ok=false`、detail `task secrets from an older engine version were removed…`；`p1-chain-readd.log` 19 行末行 `PASS … completed 6291456 all_checks_ok`；`READD_FIXTURE_REQ throttled_206=True rate=524288`；Host `TestH03` 4/4 | `go test -run TestH03` exit 0；证据核对 exit 0 | 无明文成立。`LEGACY_BACKUP present=` 为空说明 bak1..bak3 已被清理（`LEGACY_DB_AFTER out=tasks.json`），属“备份链清除”而非“存在且干净”；`legacy-seed-bak1.json` 是 PC 侧 seed 副本（含测试占位明文），非设备备份 |
| H-04 | PASS | **UNVERIFIED（不得记 PASS）** | 1503：`saf-tree.txt result=ok persisted_flags=3`；`p1-chain.log` 19 行末行 `PASS … completed 6291456 all_checks_ok`（target=saf:…）；`saf-physical.txt sha256=d65b…b7bb`；`saf-verify.log result=ok exists=true size=6291456 sha256=d65b…b7bb`；但 `result.json.saf.safDocumentQueryOk=false`（shell `Permission Denial`，uid=2000），`safDocumentRead` 1224B 的 `DF6278AB…` 实为错误文本 SHA，不是文件；`cleanup.log` `saf_doc_delete_run_as … Permission Denial`，实际清理为 `saf_physical_rm`（shell `rm -f`）；`w10-saf-increment.md` §8（行 222–228）明确列 `close/abort`、`deleteEntry 幂等/权限分支`、`错误码实际触发` 为 **UNVERIFIED** | 证据核对 exit 0 | **缺口**：`saf:` 目标下的 `deleteEntry`（task remove deleteFiles=true）、close/abort（commit=0）、`SecurityException→-2`/`IllegalArgumentException→-4`/`UnsupportedOperationException→-3` 设备分支均无证据；W2d 只证选树/持久授权/写入 close(commit=1)/app 内 URI 回读/物理清理。A-04 延期不覆盖这些 SAF 子项 |
| A-01 | PASS | **PASS** | `app/src/main/java` 含 tasks/detail/new/settings/share/SAF/SecretStore 实现；`SecretStorePureTest` 10、`SafTargetTest` 7、`SharePayloadParserTest` 9、`TasksReducerTest` 6 等共 46 项通过 | 隔离 Gradle exit 0 | 不以截图矩阵未跑替代实现检查 |
| A-02 | PASS | **PASS** | 隔离构建 `BUILD SUCCESSFUL`；46/0/0/0；APK 69,013,246B / `FFAE2F8D…58AA`；`build/e04ui-fix/SHA256SUMS.txt` `672CB5D9…472C` 一致；重跑 46/0/0/0 | 上节 5 exit 0 | 完全复现候选 APK 字节 |
| A-03 | PASS | **PASS** | 1230 `dumpsys-notification-filtered.txt` 完成 `NotificationRecord(… pkg=cn.xdownload.mobile.dev … id=1697802464 … channel=xd_tasks …)`、`android.title=String (p1-chain.bin)`；进度 `id=1480851457` 在 `dumpsys-notification-progress-hit.txt`（`xd_engine`）；`result.progress_notification.status=hit, record_id=1480851457, text=下载中 · 1 个任务 · 501.8 KB/s`；`permission_dialog=allowed`；`notification_blocked_count=2`；1132 完成通知 `id=1519736707` | 证据核对 exit 0 | 一致 |
| A-04 | DEFERRED | **DEFERRED** | 判据/索引均注明 LEAD 2026-12-20 书面接受（设备前提不足，不记 PASS）；子项：API29/30/33/35 MediaStore 差异、API35 dataSync 6h/24h 与 `onTimeout`、开机/FGS 后台限制、旧 URI 重启续写、权限撤销；`cha-w03w04-remaining-plan.md` 明列 UNVERIFIED | 文档核对 exit 0 | 与 `coord/inbox/XDownload-重构.md:554-556`（12:53 LEAD 裁定“口径接受…不伪造 PASS”）一致；未写成 PASS |
| D-01 | PASS | **PASS** | 1132 `result=PASS`；`sha256-device.txt d65b…b7bb files/downloads/p1-chain.bin`；`fixture.log` 两次 `status=206`（range 0-6291455 aborted 1,004,010B；range 983040-6291455 5,308,416B；983040+5308416=6291456）；`dumpsys-notification-filtered.txt` 完成 record；`cleanup.log` dev uninstall Success、`package_present_after_uninstall=False` | 证据核对 exit 0 | 绑定 F21 APK；未在 FFAE 重跑 |
| D-02 | PASS | **PASS** | 1155 `hostops_criteria.status=PASS`、`public.is_pending=0`、`publicSizeField=6291456`、`publicSha256=d65b…b7bb`、`privateTargetFilePresent=false`；cleanup `media_rows_after=0 physical_paths_after=0`，dev 卸载、仅真实包保留 | 证据核对 exit 0 | 绑定 8B7 APK |
| D-03 | PASS | **PASS** | 1230 `pending-visibility-during-download.txt`：`summary status=no_p1_chain_row … p1ChainRows=0 pendingSeen=False visible=False`；`same-name-public.txt` Row 12/13 `p1-chain.bin`、`p1-chain (1).bin`，SHA 均 `D65B…B7BB`；进度通知 `id=1480851457`、`status=hit` | 证据核对 exit 0 | 绑定 8B7 APK |
| D-04 | PASS | **PASS** | 1230 `p1-chain.log` 19 行；`paused-frozen … stableMs=2023,thresholdMs=2000`；`resumed … frozenBytes=458752,delta=694674`；`fixture.log` `range=bytes=652734-6291455 status=206 bytes=5638722`，`652734+5638722=6291456`；最终 SHA `D65B…B7BB` | 证据核对 exit 0 | 复核结论：报告值 458,752 与 Range 起点 652,734 相差 193,982B，属 1Hz 上报滞后（首包已落盘）；首次 aborted GET 的 686,815B 中超出持久化点部分在续传时重下并覆盖，最终字节数/SHA 精确，无重复写/漏写 |
| D-05 | PASS | **PASS** | 1230 `cleanup.log`：`force-stop … exit=0`、`input keyevent KEYCODE_HOME -> exit=0`、`pm clear … Success`、`adb uninstall cn.xdownload.mobile.dev … Success`、`package_present_after_uninstall=False`、`xdownload_packages_after_cleanup=cn.xdownload.mobile only_real_package=True`、`media_rows_after=0 physical_paths_after=0`、`reverse_remove_port=18766 exit=0 still_listed=False` | 证据核对 exit 0 | 一致；仅删本轮端口 |
| D-06 | PASS | **UNVERIFIED（APK/分栏 PASS；脚本版本绑定不完整）** | APK 绑定：1132→`F21…C3B29`；1155/1230→`8B7…A79734`；1503/1528→`1F4B6A2C…19A8CE`；1647→`FFAE2F8D…B3EB58AA`，全部与 `result.json` 及当前 APK 哈希一致；未把旧窗 PASS 挪到新候选。脚本绑定：6 个 `result.json` 中仅 1647 有 `scriptSha256=07B9DDE7…`；1132/1155/1230/1503/1528 的 `result.json`/`run.log`/`preflight.txt` 均无脚本 SHA。当前 `cha-hostops-test.ps1` mtime 12:03:26 晚于 1155 窗 11:56:35，当前 `cha-w1-test.ps1` mtime 12:35:54 晚于 1230 窗 12:31:55 | `JSON.parse` 6/6 exit 0；mtime 核对 exit 0 | 索引虽写“1155/1230 结果未记录脚本 SHA，当前脚本哈希已更新登记”，但未明确标注“当前脚本晚于证据、并非窗内执行版本”；D-06 期望“每条 PASS 绑定到确切 APK 与脚本版本”，仅 APK 侧满足。W2d/W3/1132 的脚本版本只靠当前文件 mtime 与实现方文档，无窗内哈希 |
| B-01 | PASS | **PASS** | 冻结 APK `F21…`、`12D9…`、`8B7…` 与主清单一致；`cha-chain-test.ps1` `687A…` 一致；当前 `cha-hostops-test.ps1`/`cha-w1-test.ps1` 哈希已登记；FFAE 另清单 `build/e04ui-fix/SHA256SUMS.txt` | 哈希复算 exit 0 | 一致 |
| B-02 | PASS | **PASS** | 主清单 892B `EF338182…3490`；三行 native（`0642F8D2…`、`4B5A38FA…`、`22DAE9CB…`）与当前 jniLibs/symbols 逐字节一致；FFAE/1F4B/3679 内 so 与主清单一致 | 哈希复算 exit 0 | 一致 |
| S-01 | PASS | **PASS** | `AndroidManifest.xml`：`android:allowBackup="false"`、`EngineService android:exported="false"`、仅 MainActivity launcher + SEND（text/plain、x-bittorrent、mpegurl）入口；`MainActivity.kt`/`P1ChainHarness.kt`/`DebugProbes.kt`/`E04UiLegacyProbe.kt` 探针入口均以 `if (!BuildConfig.DEBUG) return` 守卫；引擎包源码无 `net.Listen`/`http.ListenAndServe` 命中 | 静态核对 exit 0 | 当前 P1 候选的 no-listen 设备复验未单列证据；仅 P0 spike 有 `no-listening-ports`。属静态+历史证据，建议后续窗口补一次设备侧端口快照 |
| R-01 | UNVERIFIED | **UNVERIFIED** | 判据表列非 MUST；设备并发、进程重启、长稳与资源曲线未补 | 文档核对 | 保持 UNVERIFIED |
| G-01 | PASS | **PASS** | P0 裁定记录：Android GO、Harmony W-01 NO-GO（本阶段）、R1 退路、W-11/W-12 暂缓；`手机端重构-鸿蒙网关模式说明与迁移-20261220.md` 含 NO-GO 依据、旧网关形态、模式提示 key、旧入口、迁移说明；`p0-report.md` NO-GO 建议与结论 | 文档核对 exit 0 | 一致 |
| G-02 | N/A | **N/A** | 本轮不新建原生 Harmony UI、不申请 CH-B；无 W-11/W-12 产物 | 文档核对 | 与 P0 裁定一致 |
| G-03 | PASS | **FAIL** | 增量文档 `w10-saf-increment.md` §8（222–228 行）列 `close/abort`、`deleteEntry 幂等/权限分支`、`错误码实际触发` 为 UNVERIFIED；但 `p1-review-criteria.md` H-04 行记 PASS、§5“本轮不纳入/UNVERIFIED”表未列这三项；`p1-evidence-index.md` H-04 亦记 PASS 且只提 rename/原子提交未实现 | 文档交叉核对 exit 0 | **口径错误**：未验证项被 PASS 覆盖，且未在 §5 单列。其余失败/ABORT 窗未计入 PASS，H-02 坏信封等已单列 |

---

## 4. 计数与评分

| 统计口径 | 结果 |
|---|---|
| 总条目 | 30（MUST 28；非 MUST 2） |
| MUST 独立复核 | **24 PASS、2 UNVERIFIED（H-04、D-06）、1 FAIL（G-03）、1 DEFERRED（A-04）** |
| 非 MUST | R-01 UNVERIFIED（1）；G-02 N/A（1） |
| 合计 | 24 PASS / 3 UNVERIFIED / 1 FAIL / 1 DEFERRED / 1 N/A |
| 权重（MUST 满分 72） | 通过权重 **64/72**；未通过/未计入：H-04 2、D-06 2、G-03 2、A-04 2 |
| 权重（全部满分 74） | 通过权重 **64/74**；非 MUST 通过 0/2 |
| 条件通过门槛 | 未达：H-04 缺口未获 LEAD 书面接受；G-03 口径未校正；D-06 脚本绑定未补齐或明确标注 |
| 无条件通过门槛 | 未达：MUST 未 28/28 PASS |

---

## 5. DEFERRED 清单（不计入 PASS）

| ID | 延期子项 | 原因 | LEAD 接受记录 | 日期 |
|---|---|---|---|---|
| A-04 | API29/30/33/35 MediaStore 差异；API35 `dataSync` 6h/24h 与 `onTimeout`；开机/FGS 后台限制；旧 URI 重启续写；权限撤销；SAF 权限边界回归等 | 当前仅 CH-A API31/EMUI（Mate 40 Pro，NOH-AN00），设备前提不足 | `coord/inbox/XDownload-重构.md:554-556`：LEAD 裁定“①A-04 口径接受——仅 API31 设备…以「设备前提不足、明确延期」结项（criteria/证据索引写清未验证项与理由，由 LEAD 书面接受，不伪造 PASS）” | 2026-12-20 12:53 |

- A-04 在判据表/证据索引中均保持 `DEFERRED`，未被写成 PASS；已有 API31 证据（1132 首链、1155 MediaStore、1230 W1）单独保留。
- **H-04 的 SAF delete/abort/错误分支不在 A-04 延期范围内**，LEAD 未书面接受其延期，故不得并入 DEFERRED 或 PASS。

---

## 6. 缺陷与风险

### 6.1 阻断项（导致 RETURN）

1. **H-04 过报（MUST，权重 2）——SAF `deleteEntry`、close/abort、错误分支未在设备验证却记 PASS**
   - 期望原文：`saf:` targetRef 的 create/open/write/close/delete 与人工选树、持久授权、跨进程访问、错误分支需真机证据。
   - 实际 1503 证据只覆盖：人工选树（`saf-tree.txt result=ok persisted_flags=3`）、写入/commit（`p1-chain.log` 19 行 PASS）、app 内持久 URI 回读（`saf-verify.log result=ok … sha=d65b…`）、清理（shell `rm -f`）。
   - `cleanup.log` 的 `saf_doc_delete_run_as` 以 `Permission Denial` 失败；`result.json.saf.safDocumentQueryOk=false`，`safDocumentRead` 的 1224B / `DF6278AB…` 是错误文本而非文件内容，不足以作为 URI 侧文件读取证据。跨进程 fd 的写入由主链间接证明，但删除/中止/错误码分支无任何设备证据。
   - 增量文档自身在 `w10-saf-increment.md` §8 明确列这些为 UNVERIFIED（`close/abort`、`deleteEntry 幂等/权限分支`、`错误码实际触发`）；P1 H-04 行却给 PASS，属把未验证项错标 PASS。
   - 补法：在 CH-A 设备窗对 `saf:` 目标执行 (a) `task.action remove {deleteFiles:true}`（`deleteEntrySaf` 内存路径 + 树遍历路径 + 重复 remove 幂等）；(b) 下载中 abort remove / 失败回滚（close commit=0）；(c) 构造失效/撤销授权、非法 targetRef/relPath 触发 -2/-4/-3 错误码；取证落盘 `result.json`/`logcat`/`saf-verify.log`。或由 LEAD 明确书面接受这些子项 DEFERRED，并在 criteria §5 单列（不得记 PASS）。

2. **G-03 缺口清单失实（MUST，权重 2）**
   - 上述 `w10-saf-increment.md` §8 UNVERIFIED 子项未进入 P1 判据 §5 / 证据索引；H-04 仍标 PASS。与“未验证项单列且保持 UNVERIFIED”的期望冲突。
   - 补法：更正 H-04 为 UNVERIFIED（或补齐设备证据后改 PASS）；在 §5 增列“SAF deleteEntry / close-abort / 错误码分支”与未关闭理由。

3. **D-06 脚本版本绑定缺口（MUST，权重 2）**
   - 判据期望“每条 PASS 绑定到确切 APK 与脚本版本”。APK 侧全部满足且分栏正确；但 6 个窗中只有 1647 的 `result.json` 记录 `scriptSha256`。
   - 1132/1155/1230/1503/1528 的 `result.json`/`run.log`/`preflight.txt` 无脚本 SHA；且当前 `cha-hostops-test.ps1`（12:03:26）晚于 1155（11:56:35）、当前 `cha-w1-test.ps1`（12:35:54）晚于 1230（12:31:55），说明当前文件并非这两个窗的受测版本。
   - 证据索引写“1155/1230 证据结果未记录脚本 SHA，当前脚本哈希已更新登记”，但未明确写“当前脚本晚于证据、非窗内版本”；W2d/W3 的“实际执行脚本 SHA 一致”只依赖当前文件与实现方文档，缺窗内证据。
   - 补法：各窗 `result.json` 增加 `scriptSha256` 并在窗内落盘；或在 D-06 注记中明确标注 1155/1230 脚本版本差异、其余窗脚本版本仅当前文件可核；由 LEAD 裁定接受。未重跑时，不应把当前脚本哈希称为“窗内实际执行脚本”。

### 6.2 非阻断但需记录的风险

4. **当前候选 FFAE 只补跑了 E-04 UI + H-03 legacy/reAdd**：D-01～D-04、A-03、H-01 等首链/通知/hostops/W1 的 PASS 仍绑定 F21/8B7 旧 APK；FFAE 与 1F4B6A2C 的 native `libxdengine.so` 相同（`0642F8D2…`），但 APK 字节不同。文档在 D-06/§5 已如实分栏，不构成“旧 PASS 挪到新候选”；但 LEAD 若以当前候选为发布对象，需明确这是“历史分栏 PASS + 当前候选部分补证”的条件通过，不是当前 APK 全链复验。
5. **H-04 的 shell 侧取证失败**：`safDocumentQueryOk=false`、`safDocumentReadSha=DF6278AB…`（错误文本 SHA）与 `shellEvidenceStatus=warn_non_hard`。app 内 `safAppVerify` 通过，物理 SHA 通过；验收报告不应把 shell 侧 1224B 误当文件读取证据。当前索引/报告引用 `saf-verify.log` 正确，但需保留该 WARN 的说明。
6. **`LEGACY_BACKUP present=` 为空**：`contains_plaintext=False` 是因为 bak1..bak3 已被清除（`LEGACY_DB_AFTER out=tasks.json`），属“备份链清除后无明文”；PC 证据 `legacy-seed-bak1.json` 是 seed 副本（含测试占位明文），不是设备备份。建议在报告中把“备份清白”改述为“备份链已清除（无 bak 文件）”，避免歧义。
7. **S-01 no-listen 当前候选复验未单列**：静态源码无 `net.Listen`，P0 spike 有 `no-listening-ports` 证据；当前 P1 候选无设备侧 LISTEN 端口快照。非 MUST 阻断，但按 S-01 “P1 当前候选的 no-listen 复验单列”应在证据索引增列或补一次窗口。
8. **A-04 文档一致性**：判据、证据索引、`cha-w03w04-remaining-plan.md` 均保持 DEFERRED/UNVERIFIED，理由与子项一致，未发现写成 PASS；此点通过。
9. **E-01 计数陈旧**：判据表写“facade 13”，当前实际 23 项全 PASS；建议更新文档计数，避免复审误判。
10. **H-02 残余**：坏信封/密钥失效异常分支仅 JVM/静态覆盖，设备未测，已如实列 UNVERIFIED，未计入 MUST PASS；保持。
11. **失败/ABORT 窗**：0947/0954/1000/1031/1149/1216/1222/W2 1343/W2b 1403/W2c 1500/pre-review 1543/1602/1608/1616 均未被计入任何 PASS；核对通过。

### 6.3 已排除项（证伪记录）

- **哈希不一致**：全部 APK、清单、native、脚本与证据索引一致，排除“冻结件被改/清单过期”。
- **旧 PASS 挪到新候选**：D-06 分栏正确，1132/1155/1230/1503/1528/1647 的 `result.json` APK SHA 与各自窗口对应；未发现把 F21/8B7/1F4B 的 PASS 写成 FFAE 的 PASS。
- **失败窗混入**：失败/ABORT 窗口未进入有效 PASS 统计；未发现“整窗 FAIL 但子项 PASS 被计入”。
- **明文残留**：W3 `tasks.json` 无 headers/proxy 值键、无头名/占位值；`secret-store-prefs.xml` 仅 `v1:` 密文信封；1647 legacy 迁移后 `tasks.json` 无 headers/proxy/ref、备份链清除；`fixture.log`/logcat 无明文值（只出现 ref 名、字节数、头值 SHA）。
- **debug 探针未守卫**：Manifest 与 `BuildConfig.DEBUG` 守卫齐全；候选 APK 未包含本机用户名/工作区路径。
- **C 链/工具链**：契约 39 checks、codegen 9 files、fixture 29/29、MOCK 11/11、adapter 12/12、Go 三包测试、Android 46/46、候选 APK 字节复现均通过。
- **A-04**：文档保持 DEFERRED/UNVERIFIED，未写成 PASS；LEAD 12:53 书面接受有记录。

---

## 7. 对 LEAD 的建议

1. **当前不批准 P1 完成**。实现方自报的 MUST 27 PASS / 1 DEFERRED 中，H-04 的 SAF delete/abort/错误分支缺设备证据、G-03 缺口清单漏列、D-06 脚本版本绑定不完整，按判据 §4.4 属 RETURN。
2. 若要转为 **CONDITIONAL**，最小闭环为：
   - CH-A 窗口补 `saf:` 目标 deleteEntry（成功/幂等）、abort close、错误码 -2/-4/-3 的设备证据；或由 LEAD 书面接受这些子项为 DEFERRED 并写入 criteria §5（不得并入 PASS / A-04）。
   - 把 H-04 状态改为 UNVERIFIED（或在补齐后改 PASS），同步更新 G-03 缺口清单。
   - 为 5 个历史窗补脚本 SHA 绑定，或明确标注“当前脚本晚于证据、窗内脚本版本未记录”，由 LEAD 书面接受 D-06 的脚本侧限制。
   - 其余保持：A-04 DEFERRED、H-02 坏信封残项 UNVERIFIED、R-01 UNVERIFIED、G-02 N/A。
3. 当前候选 FFAE 的发布/交付口径应继续使用“分栏绑定”：当前候选仅 1647 实点 E-04 UI + H-03 legacy/reAdd；首链/通知/hostops/W1 仍为历史候选（F21/8B7）证据，不应表述为 FFAE 全链复验。
4. 本报告未修改任何既有文件；仅新增本报告路径：`XDownload/mobile/docs/p1/p1-lead-review-20261220.md`。

---

## 8. 复审签名与限制

- 复审方式：静态核对 + 主机侧复算（契约/工具链/Go/隔离 Gradle）+ 原始证据逐字段核对；未使用真机，未执行 adb/hdc，未对设备状态作新断言。
- 证据优先级：原始日志/JSON > 构建输出 > 源码 > 实现方文档自述。本次所有 PASS 均有原始文件或复算命令支撑；UNVERIFIED/FAIL 项已在第 3、5、6 节列明缺什么、怎么补。
- 复审报告日期：2026-12-20。
