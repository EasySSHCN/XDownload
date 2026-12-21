# 复审前短窗脚本/探针修复（H-03 resume 取码假阴性 + A 段跳过 + 重新 add）

- 日期：2026-12-20
- 角色：`e04ui-legacy-fix` 子代理
- 范围：修复复审前短窗（A=E-04 Android UI 点击，B=H-03 旧明文迁移）脚本与探针；**未开真机、未执行 adb 设备命令**。
- 写入范围：`mobile/android/app/src/main/java/cn/xdownload/mobile/E04UiLegacyProbe.kt`、`mobile/android/scripts/cha-pre-review-test.ps1`、`mobile/android/build/apk/XDownload-Mobile-P2-e04ui-legacy-fix-debug.apk`（新）、`mobile/android/build/e04ui-fix/*`（新清单/日志）、`mobile/docs/p1/pre-review-window-execution.md`、本文件。
- 零改动：既有 `build/apk/*.apk`、主清单 `build/SHA256SUMS.txt`、既有 `scripts/cha-*.ps1`、`MainActivity.kt`、`P1ChainHarness.kt`、`EngineClient.kt`、`fixture-server/server.mjs`、Go/native 源码与 so。未重编 native。

## 1. 根因（复核上窗 `req-mxvjez5h-vp21br` 证据）

证据目录：`mobile/docs/p1/evidence/cha-pre-review-20261220-1543/`（`legacy-probe.log`、`result.json`、`run.log`、`legacy-seed-tasks.json`、`legacy-tasks-after-scrub.json`、`tasks-final.json`、fixture 日志）。

1. **探针取顶层 envelope 导致取码错误**：旧 `E04UiLegacyProbe.runLegacyResume` 读取 `JSONObject(raw).optBoolean("ok")`；`task.action` 顶层 `ok:true` 而 `result.results[0]` 为 `ok:false, error.code=E_STATE`（detail 含 `%20older%20engine%20version%20...`）。旧探针因此写 `code=OK`（证据 `legacy-probe.log` 第 1 行）。
2. **脚本判据假阴性**：旧脚本要求 `code=E_STATE` 且 raw 含 `older engine version`；拿到 `code=OK` 判 `legacyResumeEState=FAIL`，随后 `throw 'legacy_resume_e_state_not_observed'`（`result.json` failures 有 `legacyResumeEState:code=OK`）。
3. **A 段被跳过**：设备流程旧顺序 B → 收尾 → A，B 段 throw 直接进入外层 catch，`e04ui.status=NOT_RUN`（`result.json`），E-04 UI 判据全未执行。
4. **重新 add 缺步骤**：旧脚本在 resume E_STATE 后只复核 tasks.json 并结束，未验证“移除旧任务/凭据后重新 add 可成功”的 H-03 闭环（旧增量文档曾将重新 add 列为可选，本窗按 LEAD 要求纳入判据）。

## 2. 修法

### 2.1 探针（`E04UiLegacyProbe.kt`）

- `runLegacyResume` 解析 `task.action` 响应：
  - 取 `result.results[0]`；item `ok=false` 且有 `error.code` → `code=<error.code>`，`detail=<URL 解码后的 detail，截断 300 字符>`；
  - item `ok=true` → `code=OK`；
  - 顶层 envelope `ok` 单独记为 `env_ok=<true|false>`，**不作为成功依据**；顶层 `ok=false` 时仍按顶层 `error.code` 兜底；
  - 保留 `raw=<整行 JSON>`（经 `enc()` 处理换行/空格/%），binder/异常路径照旧记录 `result=binder_error/exception` 与 `env_ok=false`。
- 日志行保持 key=value 单行：`time=... op=resume task=... result=raw code=... detail=... env_ok=... raw=...`；脚本按空白切分 + 一次 URL 解码。日志仅含任务 id、错误码/文案与响应信封，无真实密钥。

### 2.2 脚本判据（`cha-pre-review-test.ps1`）

- 新增纯函数 `Test-LegacyResumeProbe -Fields <hashtable>`：
  - 要求 `result=raw`、`code=E_STATE`；`code=OK`（顶层 ok=true + item ok=true）判 `top_ok_not_success`，顶层 `env_ok=true` 不作成功；
  - detail 解码后含 `older engine version`，**或** raw 同时匹配 `"code"\s*:\s*"E_STATE"` 与 `older engine version` / `older%20engine%20version` / `older+engine+version`；
  - 兼容旧 `raw_json` 键，优先新 `raw` 键。
- `legacy` 结果新增 `probeEnvOk`、`probeDetail`、`reAddUrl`、`reAddTaskId`、`reAddKey`、`reAddPass`；run.log 增加 `LEGACY_RESUME_PROBE result=... code=... env_ok=... detail_match=... raw_has_E_STATE=... raw_has_detail=... reason=...`。

### 2.3 分段执行

- 新增纯函数 `Invoke-SegmentsSafely -Segments`：顺序执行每段 scriptblock，逐段 try/catch 记录 `{Name, Ok, Error}`，前段 throw 后继续执行后段。
- 设备流程改为 **A 段（E-04 UI）先执行 → B 段（H-03 legacy + 重新 add）**；两段各自用 `Invoke-SegmentsSafely`，分别汇总 `e04ui.status` / `legacy.status` 与 `failures`；A 段失败不跳过 B，B 段失败不影响已完成的 A 判据；最终 `Failures.Count>0` 或任一组 status 非 PASS 即 `FAIL`；`finally` 收尾照旧执行。A 段原判据（A1 defaultTargetRef 点击/回读，A2 冲突 ask 弹窗重命名/取消）逐字保留。
- B 段开始前增加 force-stop + `pm clear` + 通知权限授权，确保 A 的 UI 数据不污染 legacy seed；原“B 后 pm clear 为 A 准备状态”的次序调整到段间。

### 2.4 重新 add（H-03）

- 在 resume 判据 `E_STATE` 成立且再次 `run-as cat tasks.json` 复核（可解析、旧行仍在 paused、无 headers/proxy 键、无明文）之后执行：
  1. `am force-stop cn.xdownload.mobile.dev`（冷启新进程，避开 `P1ChainHarness.started` once 守卫）；
  2. `run-as` 执行 `rm -f files/p1-chain.log`，并以 `run-as cat` 复核文件已不存在；
  3. `am start -W -n cn.xdownload.mobile.dev/cn.xdownload.mobile.MainActivity --es xdP1Url "http://127.0.0.1:<Port>/files/p1-chain.bin?size=6291456&seed=7&throttleBps=524288"`（默认 private 目标，沿用同一 fixture 与 reverse 端口）；
  4. 轮询 `files/p1-chain.log` ≤100s（`-ReAddTimeoutMs` 默认 100000）。
- 新增纯函数 `Get-P1ChainLogAssessment -Text <log> -ExpectedSize 6291456`：
  - 每行 8 列（epoch phase taskId state completed total speed detail），epoch/completed 单调非降；
  - 必含 `add`、`downloading`、`paused-frozen`（`stableMs>=2000`）、`resumed`、`completed`、`PASS`；同一 taskId；无 `FAIL` 行；
  - 末行 `PASS` + state `completed` + completed=total=6291456 + `all_checks_ok`；`completed` 行字节数一致。
- 通过：`reAddPass=PASS`，run.log 写 `READD_RESULT reAddPass=true task=... lines=... completed=6291456 total=6291456 elapsedMs=...` 与 `READD_KEY <关键行>`（add/downloading/paused-frozen/resumed/completed/PASS），输出 `p1-chain-readd.log` 与 `legacy-tasks-after-readd.json`；结果字段 `reAddKey` 保存关键行摘要。
- 失败：`reAddPass=FAIL`，reason 以 `readd_*` 记录（`readd_log_clear_failed` / `readd_log_not_removed` / `readd_intent_failed` / `readd_log_missing` / `readd_chain_invalid_<reason>`），自动留存 `p1-chain-readd-fail.log`、`dump-fail-readd.xml`、`logcat-readd.txt`、截图、探针/任务副本。
- 脚本默认 APK 与清单路径切到新产物：`build/apk/XDownload-Mobile-P2-e04ui-legacy-fix-debug.apk`、`build/e04ui-fix/SHA256SUMS.txt`；`-HostPreflightOnly` 增加对 `/files/p1-chain.bin?size=6291456&seed=7&throttleBps=524288` 的 HEAD 预检（200 且 Content-Length=6291456）。
- `fixture-server/server.mjs` 已核对：`/files/<name>` 支持 `size&seed&throttleBps`（`queryInt(search, ['rate','throttleBps'], ...)`，synthetic 分支按 `size` 流式生成，无需 root 下实体文件）。

## 3. 窗口流程与预计时长（15–20 min）

A → B → 重新 add（同一窗口内顺序执行；每段独立 try，失败留证后继续下一段）：

1. 预检/安装（2–3 min）：设备/端口/fixture/APK SHA/包名 → reverse 本端口 → install → pm clear → 通知权限。
2. A. E-04 UI（6–8 min）：A1 defaultTargetRef 公共/私有切换 + 探针回读；A2 冲突 ask 弹窗重命名/取消。
3. B. H-03（6–8 min）：pm clear → 写 legacy tasks.json(+bak1) → 启动 scrub/备份检查 → resume 探针（E_STATE，解析内层 item）→ tasks.json 复核 → force-stop → 清 p1-chain.log → 冷启 `xdP1Url` 重新 add → 轮询 p1-chain.log 至 PASS completed 6291456（≤100s）。
4. 收尾（1–2 min）：停 fixture → reverse 只删本端口 → force-stop → HOME → pm clear → uninstall dev → 核对仅真实包 `cn.xdownload.mobile`。

详细执行单见 `pre-review-window-execution.md`。

## 4. 构建与产物

- 构建前确认：无活跃 XDownload gradlew/assembleDebug/GradleWrapperMain 进程；仅有历史 Gradle daemon。
- 命令（工作目录 `XDownload/mobile/android`，timeout 20min）：
  `gradlew.bat :app:assembleDebug :app:testDebugUnitTest --console=plain`
  - 构建前删除本轮 `app/build/outputs/apk/debug/app-debug.apk`（路径已校验），避免 zipflinger 增量空洞；
  - exit 0，`BUILD SUCCESSFUL in 5s`，日志 `build/e04ui-fix/gradle.log`；
  - APK zip 复核：`ZIP_ENTRIES 120`、`HOLES_GT4096 0 []`（`build/e04_zipcheck.py`）。
- Android JVM 单测：`46 tests / 0 failures / 0 errors / 0 skipped`（8 个 XML：MediaStorePaths 4、SafTarget 7、SecretStorePure 10、NewTaskPolicy 3、SettingsFormat 5、TaskErrorText 2、TasksReducer 6、SharePayloadParser 9；本轮未新增 JVM 单测）。

| 产物（相对 `mobile/android/`） | 大小 (bytes) | SHA-256 |
|---|---:|---|
| `build/apk/XDownload-Mobile-P2-e04ui-legacy-fix-debug.apk` | 69,013,246 | `FFAE2F8DD50B8A66CB539F30B79BC819407F57344F74868D65C08484B3EB58AA` |
| `app/build/outputs/apk/debug/app-debug.apk`（同字节） | 69,013,246 | 同上 |
| `build/e04ui-fix/SHA256SUMS.txt`（2 行，新清单） | — | `672CB5D96DA99928505A178E91D3F8D602F2E2DD7C4ED3D0C0486C19882D472C` |

## 5. 脚本自检与冻结件复核

| 项 | 结果 / 证据 |
|---|---|
| 脚本 | 144,243 bytes / 2,358 行 / SHA-256 `95BF67B10CC0AD650C309DC7E2CC04D25277A23EC325DB26C1CEE2739E621DBC` |
| BOM / Parser | 首 3 字节 `EF BB BF`；PS 5.1 Parser `PS51_PARSER_ERRORS=0`（`build/e04ui-fix/selfcheck.txt`） |
| `-SelfTest` | `SELFTEST result=PASS pass=39 fail=0 total=39`，exit 0（`build/e04ui-fix/selftest.txt`） |
| `-WhatIf` | exit 0，`RESULT=WHATIF REASON=plan_only`（`build/e04ui-fix/whatif.txt`、`check-whatif/result.json`），无设备/fixture 动作 |
| `-HostPreflightOnly` | exit 0，`RESULT=HOSTPREFLIGHT REASON=fixture_health_ok`（`build/e04ui-fix/hostpreflight.txt`、`check-hostpreflight/result.json`）；fixture 已停（`fixture_server_stopped pid=... verified_cmdline=true`），18771 端口关闭；使用不存在 adb 路径验证零 adb 调用；新增 p1-chain HEAD 200/size=6291456 |
| 禁用写法检查 | 脚本/探针/文档中给定禁用词表 0 命中；脚本 `--remove-all` 0 命中 |
| 既有 APK | `XDownload-Mobile-P2-e04ui-legacy-debug.apk` `CEDD4B1D...CB10` 未变；`XDownload-Mobile-P2-e04-final-debug.apk` `3679C017...CDCD` 未变；`XDownload-Mobile-P2-w3-debug.apk` `1F4B6A2C...8CE` 未变；`XDownload-Mobile-P2-e04-ui-debug.apk` `372BCC95...D3DE` 未变 |
| 主清单 / 既有脚本 | `build/SHA256SUMS.txt`、`scripts/cha-chain-test.ps1`、`scripts/cha-w3-test.ps1` 哈希复核与既有记录一致（见下） |

- 新增 SelfTest 用例（33–39）：顶层 ok=true + 内层 E_STATE 识别；raw 仅含 `%20older%20engine%20version` 识别；顶层 OK + item ok=true 判失败；分段执行前段 throw 后段不跳过；p1-chain 日志 PASS 判定与关键行提取；p1-chain 日志对 FAIL 行/9 列/尺寸不符/字节回退判 FAIL；探针 key=value 行 URL 编码往返。
- 冻结件哈希：`build/SHA256SUMS.txt` = `EF338182F44F6C100DEB980E96C5E6B97C60FD2F99B307882E067BB65A343490`（与 B-02 记录一致）；`scripts/cha-chain-test.ps1` = `687ABD8DD7475B9A8ECCCCC5BB1A23B24F1B849CCA3767C1B814B07367301C6A`；`scripts/cha-w3-test.ps1` = `384E97696FBE39BB3B5D9543AFFBFFAFF031444338A2DE20D40D2C2127993D6A`。上表四个 APK 哈希均与既有记录一致（本轮只读复核，未写入）。

## 6. 排除项与未决项

- **排除项**：
  - 探针并非取不到内层错误：证据 `legacy-probe.log` 的 `raw_json` 已含 `"code":"E_STATE"` 与 `%20older%20engine%20version`，问题只在旧探针把顶层 `ok:true` 当成功（已由新探针解析 `result.results[0]` 修正）。
  - 旧脚本 `raw_json.Contains('older engine version')` 对 `%20` 编码形式也会假阴性；新判据同时接受解码后 detail 与 raw 的 `%20`/明文等价形式。
  - A 段代码本身未发现判据缺陷：上窗 `e04ui.status=NOT_RUN` 由 B 段 throw 中止流程导致；本轮仅调整执行顺序/分段隔离，A 判据保持原样。
  - `fixture-server` 路由已代码核对（`server.mjs:485-500`），`throttleBps` 为 `rate` 的别名，`size` 存在走合成流、不依赖 `contracts/examples` 下实体文件。
- **未决项/窗口注意**：
  1. 设备侧尚未执行：所有 A/B/reAdd 的 PASS 仍待 CH-A 窗口实测，本文件不将任何设备判据记为 PASS。
  2. 重新 add 依赖 `P1ChainHarness` 现成链路（READY 25s、OVERALL 90s）；脚本轮询上限 100s。若设备侧异常，按 `readd_*` 记录并留 `p1-chain-readd-fail.log`、`dump-fail-readd.xml`、`logcat-readd.txt`。re-add 前已 force-stop 冷启，`P1ChainHarness.started` 为 false；`MainActivity.onNewIntent` 亦已支持 `xdP1Url`，本段采用冷启路径。
  3. 预期下载耗时：6,291,456 bytes @ 524,288 B/s ≈ 12s（含暂停 2s 冻结确认与续传），总耗时约 15–25s，低于 90s/100s 上限。
  4. A1 基线仍依赖安装后 `pm clear` 的默认 `private`；若基线回读非 `private` 记 `ui_baseline_target_not_private` 留证，不做猜测。
  5. 探针 detail 截断 300 字符但 raw 保留整行 JSON；日志中无真实密钥，legacy 夹具仍为占位明文（`legacy-plaintext-e04ui-*`）。
  6. 上窗 `e04ui-legacy-increment.md` 中“重新 add 可选”的口径已被本窗 LEAD 要求覆盖，执行以 `pre-review-window-execution.md` 为准。
