# W3 Harness 增量（H-02/H-03 探针、分享探针、R2 探针、W2 修复、W3 脚本与新候选 APK）

- 日期：2026-12-20
- 角色：P1 W3 准备子代理（`w3-harness-plan`）
- 写入范围：`mobile/android/`（源码、脚本、新候选 APK、新清单、构建日志）与新增/更新的 p1 文档（本文件、`cha-w2-execution.md`、`cha-w3-execution.md`）；`mobile/tools/fixture-server/server.mjs`（`--log-header` 与代理绝对 URI 注记，按任务允许的桌面夹具最小改动，已重跑 selftest 29/29）。未开真机、未执行任何 adb 设备命令；未执行 git commit/push。
- 结论：debug-only 探针与 harness 扩展已落地并编译通过；Gradle `:app:assembleDebug :app:testDebugUnitTest` 退出码 0（46 tests / 0 failures / 0 errors / 0 skipped）；新候选 APK `build/apk/XDownload-Mobile-P2-w3-debug.apk`（68,987,242 bytes，SHA-256 `1F4B6A2C55EFAA8440B928098559AEF72CE9A7A5E0B59206D75C467F3519A8CE`）；`cha-w2-test.ps1` 已按 W2 实证修复（默认 serial + app 内 SAF 验证硬判据）；新增 `cha-w3-test.ps1`（SelfTest 74/74）。设备行为均为 UNVERIFIED（零真机）。

## 1. 文件清单（行数按 UTF-8 文本行计）

| 文件（相对 `XDownload/mobile/`） | 行数 | 变更 |
|---|---:|---|
| `android/app/src/main/java/cn/xdownload/mobile/DebugProbes.kt` | 390 | **新增**：`DebugProbes`（`maybeRunSafVerify`/`runSafVerify`、`maybeRunR2`/`runR2`、`runPrivateDelete`、`runAbortRemove`、`ProbeLog`），全入口 `BuildConfig.DEBUG` 守卫 |
| `android/app/src/main/java/cn/xdownload/mobile/MainActivity.kt` | 671 | **修改**（原 631）：`onCreate`/`onNewIntent` debug 分支调用 `DebugProbes.maybeRunSafVerify`/`maybeRunR2`；`handleShareIntent(intent, via)` 增加 debug-only `files/share-probe.log` 记录（`appendShareProbeLog`） |
| `android/app/src/main/java/cn/xdownload/mobile/P1ChainHarness.kt` | 403 | **修改**（原 375）：新增 `EXTRA_HEADERS_REF=xdP1HeadersRef`、`EXTRA_PROXY_REF=xdP1ProxyRef`；ref 按 `^[A-Za-z0-9._-]{1,128}$` 校验（非法写 `FAIL reason=invalid_headers_ref/invalid_proxy_ref`）；`TaskAddOptions(targetRef, headersRef, proxyRef)` 透传；`trigger` detail 记 `headersRef=/proxyRef=`（仅 ref 名） |
| `android/scripts/cha-w2-test.ps1` | 3,679 | **修改**（原 3,556；SHA `B0515B2B…118C7082`）：`Test-AdbDeviceOnline` 的 `$Serial` 增加默认回落（新增纯函数 `Resolve-AdbSerial`，空/空白用 `$script:Serial`）；新增 `ConvertFrom-SafVerifyLogLine/Text`、`Get-SafAppVerifyAssessment`；主流程 SAF 文档侧硬判据改为 app 探针 `files/saf-verify.log`（轮询 20s），shell `content query/read` 降级为 WARN 证据；收尾改为物理 `rm -f` + `test -f` 回读为硬判据（`run-as content delete` 仅尝试记录）；SelfTest 新增 69–71（66/66 通过）；默认 `-Apk` 指向 `XDownload-Mobile-P2-w3-debug.apk`；`-WhatIf` 文案同步 |
| `android/scripts/cha-w3-test.ps1` | 3,951 | **新增**（265,297 bytes，SHA `5841F554…257B5FBE`）：由 cha-w2-test.ps1 复制改造；W3 主流程（见 §5）；新增 W3 纯函数与 SelfTest 72–79（合计 74/74）；保留主机校验/adb 超时/权限弹窗/Quote/收尾/离线短路；无 `--remove-all` |
| `android/build/apk/XDownload-Mobile-P2-w3-debug.apk` | — | **新增候选 APK**（68,987,242 bytes / `1F4B6A2C…519A8CE`），未覆盖任何冻结 APK |
| `android/build/w3/SHA256SUMS.txt` | 1 | **新增清单**（124 bytes / `A060C8EC…C7B7903`）：仅登记上述候选 APK |
| `android/build/w3/gradle-r1.log`、`gradle-final.log`、`check-w2-*`/`check-w3-*` | — | 构建/主机自检日志与临时 OutDir（证据留档） |
| `tools/fixture-server/server.mjs` | 849 | **修改**（原 814）：新增 `--log-header <name[,name...]>`（日志只写请求头值的 SHA-256：`hdr.<lower>=<hex|->`）；请求行为绝对 URI 时给 `note=proxy_absolute_form`（显式 HTTP 代理证据） |
| `docs/p1/cha-w2-execution.md` | — | **修改**：W2 修复轮脚本 SHA/行数/APK/步骤/判据/首轮失败证据与手工收尾引用 |
| `docs/p1/cha-w3-execution.md` | — | **新增**：W3 执行单 |
| `docs/p1/w3-harness-increment.md` | 本文件 | **新增** |

未触碰：`internal/`、`cmd/`、`mobile/contracts/`、`releases/`、`native/`、`jniLibs/*.so`、`AndroidManifest.xml`、`build/SHA256SUMS.txt`、既有脚本 `cha-chain-test.ps1`/`cha-hostops-test.ps1`/`cha-w1-test.ps1`、旧 APK 清单文件。

## 2. Harness：headersRef / proxyRef 透传（H-03 设备链）

- `maybeStart` 读取 `xdP1Url` 后读取 `xdP1HeadersRef`/`xdP1ProxyRef`（trim，空串视为缺省）；`started` once 守卫保持不变（每进程仅一次）。
- ref 校验用与 `SecretStoreRules` 相同的字符集/长度；校验发生在 `execute` 前，失败写 `p1-chain.log` 的 `FAIL` 行。
- `execute` 构造 `TaskAddOptions`：三字段全空时 `options=null`（既有默认行为）；否则 `TaskAddOptions(targetRef=…, headersRef=…, proxyRef=…)`。`TaskAddOptions` 字段见 `core/contract/XdModels.kt:76-86`，`EngineJson.buildTaskAddParams` 已透传 `headersRef`/`proxyRef`（`data/EngineJson.kt:111-112`），`EngineTaskRepository.addTasks` 原样传入。
- 注入路径（Go，本轮零改动）：`task.add` → `resolveTaskSecrets` → hostOps `resolveSecret(ref,"headers"|"proxy")` → Android `AndroidSecretStore.get(ref)`（Keystore AES-256/GCM 密文）→ 请求头/代理注入；ref 派生任务的持久化只写 `headers_ref`/`proxy_ref`；重启由 `enginefacade.rehydrateRestoredSecrets` 重解析（`facade.go:136-180`，遍历 `sched.List(nil)` 的全部任务，含 completed）。
- 设备证据设计：fixture-server 以 `--log-header X-Xd-Probe` 记录头值 SHA-256（不落明文头值）；把 `proxyRef` 指向 `http://127.0.0.1:<fixture端口>`，Go 显式 `http.ProxyURL` 会把请求以绝对 URI 发到 fixture，fixture 记录 `note=proxy_absolute_form`，以此同时证明头注入与代理注入。

## 3. App 内 debug 探针（`DebugProbes.kt`）

### 3.1 SAF 验证探针（W2 修复）

- 入口：debug 下 `xdSafVerify=true`（boolean 或字符串 true），可选 `xdSafRelPath`（默认 `p1-chain.bin`，仅允许 `[A-Za-z0-9._-]`，1..160）。
- 逻辑：读取 `files/saf-tree.txt`（`result=`/`uri=` 等 key=value）→ 要求 `result=ok` 且 `uri` 非空 → `DocumentsContract.getTreeDocumentId(treeUri)` + `"/"+relPath` 组成 docId → `buildDocumentUriUsingTree` → `contentResolver.query` 取 `_display_name`/`_size` → `openInputStream` 逐块 SHA-256 并计数字节。
- 日志：追加 `files/saf-verify.log`，单行 `time=<ms> result=ok|fail exists=true|false display_name=… size=<n> sha256=<hex|-> docId=… reason=<token>`；`SecurityException` → `reason=security_exception`，其它异常 → `reason=exception_<Class>`。不依赖 shell 的 `content` 命令（W2 实测 uid=2000/run-as 均 Permission Denial）。

### 3.2 R2 探针

- 入口：debug 下 `xdR2Probe=true`；可选 `xdR2Url`（private 完成后删除）、`xdR2AbortUrl`（下载中 abort remove）。
- 流程（协程 IO）：`settings.get` 基线 → `settings.patch(defaultTargetRef="mediastore:downloads")`（合法，期望成功）→ `settings.get` 回读 → `settings.patch(defaultTargetRef="bogus:target")`（期望 `E_INVALID`/`E_UNSUPPORTED`，探针记 `ok=true`）→ `settings.patch` 恢复基线 → `EngineTaskRepository.ready` → 可选 `task.add(private, fileName=r2-probe-private.bin, conflict=overwrite)` → 等 completed（30s）→ `task.action remove {deleteFiles:true}` → 核对 `files/downloads/r2-probe-private.bin` 不存在 → 可选 abort：`task.add(private, fileName=r2-probe-abort.bin)` → 等 downloading/connecting 且 completedBytes>0（15s）→ `remove deleteFiles:true` → 第二次 remove 仅记录结果（`task_abort_remove_repeat`，ok 或业务错误码均记为通过，信息项）。
- 日志：追加 `files/r2-probe.log`，每行 `time=<ms> step=<name> ok=<true|false> code=<Code|-> detail=<token>`，末行 `step=finish ok=<bool> succeeded=<n> failed=<m>`。

### 3.3 分享探针日志

- `handleShareIntent(intent, via)` 在解析结果落 `pendingShare` 后（debug）追加 `files/share-probe.log`：`time=<ms> via=onCreate|onNewIntent seq=<n> result=links|empty_<reason> text=<换行/空格替换，≤300>`；release 分支不执行。主流程与单测行为不变。

## 4. Fixture server 最小扩展（`mobile/tools/fixture-server/server.mjs`）

- `--log-header <names>`（逗号分隔，`[a-z0-9_-]{1,64}`，可多次）：每个请求对指定头计算 SHA-256，日志行追加 `hdr.<lower>=<hex|->`；未带该头记 `-`。
- 请求目标为绝对 URI（`http://...`/`https://...`，只出现在经 HTTP 代理的请求行）时，`meta.notes` 增加 `proxy_absolute_form`，日志行出现 `note=proxy_absolute_form`。
- 兼容性：默认为空，不影响旧日志形状与既有脚本；`node mobile/tools/fixture-server/selftest.mjs` → `FIXTURE-SELFTEST PASS checks=29 failures=0`（退出码 0）。
- 手工验证（主机侧，非设备）：start server `--log-header X-Xd-Probe` → 直连与 `curl -x http://127.0.0.1:18799` 各取 1024B；日志直连行含 `hdr.x-xd-probe=3f8dc099…f49d8`，代理行追加 `note=proxy_absolute_form`；该 SHA-256 与 `"xd-probe-token-7f3a"` 的 UTF-8 SHA-256 一致（占位测试值，非真实密钥）。

## 5. `cha-w3-test.ps1` 主流程与判据

- 参数：新增 `-HeadersRef`（默认 `xd-probe-headers`）、`-ProxyRef`（`xd-probe-proxy`）、`-HeaderName`（`X-Xd-Probe`）、`-HeaderProbeValue`（`xd-probe-token-7f3a`，占位测试值）、`-ChainTimeoutSec`（90）、`-SkipShare`、`-SkipR2`；保留 `-Serial/-Port/-Apk/-OutDir/-SizeBytes/-ThrottleBps/-ExpectedSha256/-TimeoutSec/-Adb/-Node/-WhatIf/-HostPreflightOnly/-SelfTest`。
- 流程：主机校验（APK SHA 对主清单/`build/w3/SHA256SUMS.txt`、aapt 包名、ref/头名/占位值校验）→ 设备预检 → fixture（`--log-header`）→ 预期内容 SHA-256 → 仅本端口 reverse → 安装/授权/pm clear → H-02 put（headers+proxy）→ prefs 密文检查 → 重启后 get → H-03 主链（headersRef+proxyRef）→ 链日志 8 列解析 → fixture 注入检查 → tasks.json ref/零明文检查 → logcat resolveSecret（链中）→ force-stop+logcat -c+无 extra 重开 → logcat 重解析（重启）→ H-02 delete + get absent → 分享冷启/运行中 + 未自动提交 → R2 探针 → 汇总判定。
- 硬判据写入 `result.json.w3`：`secretPutHeaders/Proxy`、`secretPrefsEnvelope/NoPlaintext`、`secretGetAfterRestart`、`secretDelete`、`secretGetAfterDelete`、`chainTerminal`、`fixtureHeaderInjected/ProxyInjected`、`tasksJsonRefs/NoPlaintext`、`restartReresolve`、`shareCold/shareWarm/shareNotSubmitted`、`r2`；失败项汇总在 `hostops_criteria.failures`（前缀如 `secret_probe_*`、`tasks_json_*`、`fixture_*`、`share_*`、`r2_*`）。
- 收尾（复用 W2 `Invoke-Cleanup`，Saf 字段为空时跳过 SAF 清理）：按 PID 停 fixture → `reverse --remove tcp:<port>` 仅本端口 → force-stop → KEYCODE_HOME → `pm clear cn.xdownload.mobile.dev` → `adb uninstall cn.xdownload.mobile.dev` → `pm list packages` 仅 `cn.xdownload.mobile`；`cleanup.log`/`result.json.cleanupIssues` 留档。
- 自检：PS 5.1 Parser 0 错、BOM `EF BB BF`；`-SelfTest` → `SELFTEST result=PASS pass=74 fail=0 total=74`（W2 保留 66 + W3 新增 8：ref 校验、W3 extras、SecretStore 探针日志判定、tasks.json H-03 判定、fixture 注入判定、分享 dump 判定、share-probe 判定、R2 判定）；`-WhatIf` → `VERDICT result=WHATIF exit=0 reason=plan_only`；`-HostPreflightOnly -Adb no-such-adb-should-not-be-called` → `VERDICT result=HOSTPREFLIGHT exit=0 reason=fixture_health_ok`（fixture 已停）。

## 6. 构建与验证证据

- 环境：Windows x64；工作目录 `XDownload/mobile/android`；构建前扫描 `XDownload` 相关 Gradle 构建进程 = 0（Gradle/Kotlin 空闲 daemon 不计）。
- 命令：`.\gradlew.bat :app:assembleDebug :app:testDebugUnitTest --console=plain`（先删除本次 `app/build/outputs/apk/debug/app-debug.apk`）。
- 首轮（`build/w3/gradle-r1.log`）：退出码 0，`BUILD SUCCESSFUL in 14s`，46 actionable tasks: 8 executed；46 tests / 0 failures / 0 errors / 0 skipped；APK 68,987,174 bytes / `56C640C8…B56B4B`（中间件，已被 final 取代）。
- 最终（`build/w3/gradle-final.log`）：退出码 0，`BUILD SUCCESSFUL in 9s`，46 actionable tasks: 7 executed；无 `w:`/`e:` 行；测试 XML 合计 46/0/0/0（MediaStorePathsTest 4、SafTargetTest 7、SecretStorePureTest 10、NewTaskPolicyTest 3、SettingsFormatTest 5、TaskErrorTextTest 2、TasksReducerTest 6、SharePayloadParserTest 9）。
- 最终 APK：`app/build/outputs/apk/debug/app-debug.apk` 与 `build/apk/XDownload-Mobile-P2-w3-debug.apk` 同字节：**68,987,242 bytes**，SHA-256 `1F4B6A2C55EFAA8440B928098559AEF72CE9A7A5E0B59206D75C467F3519A8CE`；zip 120 条目；aapt `package: name='cn.xdownload.mobile.dev' versionCode='2000000' versionName='2.0.0-dev'`，minSdk 29 / targetSdk 35；dex 字符串检索 `xdSafVerify`/`xdR2Probe`/`xdP1HeadersRef`/`xdP1ProxyRef`/`share-probe.log`/`r2-probe.log`/`saf-verify.log`/`xdSecretRef` 均命中。
- 新清单：`build/w3/SHA256SUMS.txt` 124 bytes / SHA-256 `A060C8ECE989FD1252C3227DB64E61D6FAD84BF215EBB65415C58E4B1C7B7903`（仅一行候选 APK）。

### 6.1 脚本主机侧自检

| 脚本 | 行数 / bytes / SHA-256 | SelfTest | WhatIf | HostPreflightOnly |
|---|---|---|---|---|
| `cha-w2-test.ps1` | 3,679 / 240,403 / `B0515B2BD76368F2F7FA906EEA62A4EE4A8AC911063DA3D9B52599E5118C7082` | PASS 66/66 exit 0 | exit 0 `plan_only` | exit 0 `fixture_health_ok` |
| `cha-w3-test.ps1` | 3,951 / 265,297 / `5841F55454326AC26C8A113EDF78BC75FD5552446F2C7383B53C0950257B5FBE` | PASS 74/74 exit 0 | exit 0 `plan_only` | exit 0 `fixture_health_ok` |

- 两脚本 BOM 均为 `EF BB BF`，PS 5.1 Parser 0 错；`WhatIf`/`HostPreflightOnly` 均使用最终 APK 路径与 SHA、独立临时 OutDir（`build/w3/check-*`）；`HostPreflightOnly` 传 `-Adb no-such-adb-should-not-be-called`，退出码 0 证明未调用 adb；fixture 已停（无残留 node fixture-server 进程）。
- `HostPreflightOnly` 实测预期内容 SHA-256 `D65B2C1DF3CB7C8B5AAB9C61646E781A0EC1C80EF6762D3C9D793C7C6BF8B7BB`（size=6291456, seed=7），fixture 日志共享读通过；W3 预检日志记录 `headerSha=3f8dc0998db21e2ad59443ff29a996dde1f633a12f3201a2ae9e91b6ae6f49d8`、`logHeader=X-Xd-Probe`。

### 6.2 冻结件未变（最终实测）

| 文件（相对 `XDownload/mobile/android/`） | bytes | SHA-256 |
|---|---:|---|
| `build/apk/XDownload-Mobile-P1-W09-settings-debug.apk` | 69,138,819 | `3BEA3ED527827D057CDE0BA66A43CA44B53C1F3F816068B14CE2023C9C7008D8` |
| `build/apk/XDownload-Mobile-P1-W10-debug.apk` | 68,547,707 | `F21CF5C35967FC3A6CA96218CBE9E06BE9B61EEBF6D47936757D853CD59C3B29` |
| `build/apk/XDownload-Mobile-P1-W10-hostops-debug.apk` | 68,611,291 | `12D9471898F2EC23E0A713BF13BD0AF48E5F5FBE1538E3BA39BFC5F9AE9DC15B` |
| `build/apk/XDownload-Mobile-P1-W10-hostops-fixed-debug.apk` | 68,617,323 | `8B7AB2572A744806C34055F96A4E5AC197A356F4B471E9D63D5ED940B5A79734` |
| `build/apk/XDownload-Mobile-P1-W10-hostops-harness-debug.apk` | 68,613,095 | `82B13D92BA1564DCA1C4B2B4DC4D55A2917BD7029919DBBB9BF58ABF6B1BD165` |
| `build/apk/XDownload-Mobile-P1-W10-saf-debug.apk` | 68,863,166 | `DDDF70A51E3A935465C9820DB3C18B2BA21653AB98BA8C43479A55B16B4DC611` |
| `build/apk/XDownload-Mobile-P1-W10-secretstore-debug.apk` | 68,889,830 | `9D0A977F6056A69ACA6F9E7ADE1B853CF2ED7A9F13E0F3D48F8543CF514E0D54` |
| `build/apk/XDownload-Mobile-P1-W10-share-debug.apk` | 68,823,506 | `2414B6A9C9DC01D378C6E2F507E6E5E8E0FE40270DE84C9694A7F4A0641E1BAD` |
| `build/apk/XDownload-Mobile-P2-e04-ui-debug.apk` | 68,925,834 | `372BCC9536C2C742712026108A52A39E6ADAD597C0883202B173A10C0ACED3DE` |
| `build/apk/XDownload-Mobile-P2-e04-final-debug.apk` | 68,931,866 | `3679C01770BA45DC801802BE9B6C1FE29AA0067D520BB3965D18A82E5F2D8DCD` |
| `build/SHA256SUMS.txt` | 892 | `EF338182F44F6C100DEB980E96C5E6B97C60FD2F99B307882E067BB65A343490` |
| `scripts/cha-chain-test.ps1` | 72,003 | `687ABD8DD7475B9A8ECCCCC5BB1A23B24F1B849CCA3767C1B814B07367301C6A` |
| `scripts/cha-hostops-test.ps1` | 156,015 | `446A9B9C1921B6B14DED4F8BDB4F04C28177144B53CF41CA22DE83D21F922810` |
| `scripts/cha-w1-test.ps1` | 225,677 | `6ED3EE5054D1F8E246C6BEC4FF615C34E55645551C894B6AB830C3F72970633B` |

- 主清单 `build/SHA256SUMS.txt` 未新增条目（W3 候选登记在 `build/w3/SHA256SUMS.txt`）；`cha-w2-test.ps1` 是本轮唯一改动的既有脚本（W2 修复，新 SHA 单列；旧 SHA `2113FBF9…492371` 作历史记录）。

## 7. 未完成项 / UNVERIFIED / 风险

| 项 | 现状 | 验证方式 |
|---|---|---|
| H-02 设备项（Keystore put/get/密文/重启/删除） | UNVERIFIED；探针与脚本已就绪 | CH-A W3：`secretstore-probe.log`、`secret-store-prefs.xml`、`secretGetAfterRestart`、`secretDelete/GetAfterDelete` |
| H-03 设备端到端（headersRef/proxyRef 注入、tasks.json 零明文、重启重解析） | UNVERIFIED；主机侧 Go 测试已过（p1-gaps-h03-b02.md），设备链路待跑 | CH-A W3：`fixture-w3.log` 的 `hdr.x-xd-probe=<sha>`+`note=proxy_absolute_form`、`tasks.json`、`logcat-hostops-chain/restart.txt` |
| 分享冷启/运行中预填与未自动提交 | UNVERIFIED；代码路径与解析单测已有 | CH-A W3：`share-probe.log`、`share-cold-dump.xml`/`share-warm-dump.xml`、`tasks.json` 无 `share.bin`；dump 预填为证据项，探针日志为硬判据 |
| R2（defaultTargetRef 设置、private 删除、abort remove 幂等） | UNVERIFIED；探针代码编译通过，未在设备运行 | CH-A W3：`r2-probe.log` 五个必需 step + `finish ok=true`；`-SkipR2` 时记 `NOT_RUN` |
| W2 修复轮复跑（xdSafVerify + cleanup 修复） | UNVERIFIED；需在 CH-A 用 `cha-w2-test.ps1` + 新 APK 重跑 | 新窗口：`saf-verify.log`（result=ok/sha 匹配）、`cleanup.log` 无 `DEVICE_OFFLINE` 误判、dev 包卸载 |
| W3 后台限制（R4/R7：后台启动/开机/权限撤销/FGS 长跑） | 未做（按任务不在本窗口） | 后续另窗 |
| `restartReresolve` 依赖 logcat `-s XdAndroidHostOps` 可见性 | 设备未验证；若 ROM 过滤导致无行，按 FAIL 记录并留存 `logcat-hostops-restart.txt`，可后续用引擎日志/再 resume 补证 | CH-A 窗口按执行单记录 |
| 链中 `resolveSecret` 日志（链中） | 依赖 `task.add` 时 hostOps 日志；若被 logcat 环形缓冲冲掉，`logcat-hostops-chain.txt` 可能缺行（W3 硬判据要求链中与重启均有）；可在失败留证中复核 | CH-A 窗口观察；如需可在 add 后立即抓取 logcat（脚本目前仅在链完成后抓取） |
| 分享探针文本记录测试 URL | `share-probe.log` 记录分享链接文本（仅测试夹具 URL，非密钥）；`pm clear` 收尾清除 | 无 |
| 新 APK 设备安装/行为 | 仅主机编译与静态核对 | CH-A W3/W2 修复轮 |
| 冻结脚本 `cha-w2-test.ps1` 被修改的说明 | LEAD 追加指令要求；原 W2 首轮证据仍绑定旧 SHA `2113FB…`，不迁移为修复轮 PASS | 回执/复审按新 SHA 记录 |

## 8. 排除项与取舍

- 未改 Go/native：H-03 服务端修复与 rehydrate 已在当前 so 中（`3679C017` 及本候选内嵌 so 未变，本轮仅 Kotlin/Java 变化，Gradle 未重建 native）；不重编 so。
- SAF 文档侧以 app 内探针为硬判据：W2 实证 shell/run-as 的 `content` 命令无 SAF 持久授权；app 进程持持久 URI 授权，`DocumentsContract` 读取可代表真实使用路径。
- `proxyRef` 用 fixture 自身充当最简 HTTP 代理：Go `http.ProxyURL` 对 HTTP 请求发绝对 URI，Node `new URL(req.url, base)` 可正常解析路径；仅用于证明代理值被解析并注入，不代表产品代理功能测试（P4）。
- 状态判定不依赖 UI 点击：W3 全部通过 Intent extras 触发探针/主链/分享，避免 uiautomator 坐标风险；分享预填以探针日志为主判据、dump 为证据项。
- R2 abort 第二次 remove 的结果仅作信息记录：契约未定义 remove 幂等返回形状，探针不把第二次结果作为失败条件，仅确认进程不崩溃且结果可判定。
- 未给 `xdP1Hold`/`xdP1PauseMs`：重启重解析改用「已完成任务仍被 rehydrate 遍历」+ logcat 证据完成，不新增暂停保持参数。
- fixture-server 改动保持默认行为不变（新选项缺省为空），避免影响既有脚本；已重跑官方 selftest。

## 9. 自检

- 禁用词扫描：对本轮新增/修改的源码、脚本、fixture-server 与本文档/执行单，按任务原文给定的 14 词表做字面检索，0 命中（范围：全部新增/改动文件全文；维度：字面量子串；词表以任务原文为准，此处不复写）。
- 未触碰：冻结 APK（上表逐项哈希复算一致）、`build/SHA256SUMS.txt`、旧脚本 `cha-chain/hostops/w1`、`native/`、`internal/`、`cmd/`、`contracts/`；未执行 git commit/push；未开真机、未执行 adb 设备命令。
- 控制台输出/文档不含真实密钥；占位测试值 `xd-probe-token-7f3a` 仅用于夹具头注入证明，其 SHA-256 记录在 fixture 日志。
