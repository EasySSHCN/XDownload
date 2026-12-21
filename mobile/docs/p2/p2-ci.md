# P2 CI 收口：一条命令 + 真实 Go adapter 回归（2026-12-20）

- 角色：p2-tools-ci（执行子代理，非真机）。范围：新增 `mobile/tools/ci/run-mobile-ci.ps1`、`mobile/tools/ci/adapter-regression.mjs`、本文件与 `p2-ci-run-20261220-213337.txt`，产物归档 `build/ci/20261220-213337/`。
- 冻结核对：未改契约 schema v1/既有用例/生成物、P1 criteria/证据/APK/主清单、既有 `cha-*` 脚本、Go 引擎与 Android 源码；未执行 adb/hdc；未启动 Gradle；APK 与 `mobile/android/build/SHA256SUMS.txt` 哈希与开工前一致。

## 1. 一条命令（仓库根 `XDownload/`）

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File mobile/tools/ci/run-mobile-ci.ps1
# 可选参数示例
powershell -NoProfile -ExecutionPolicy Bypass -File mobile/tools/ci/run-mobile-ci.ps1 -SkipGo -Fast
powershell -NoProfile -ExecutionPolicy Bypass -File mobile/tools/ci/run-mobile-ci.ps1 -OutDir build/ci/20261220-213337 -LogFile mobile/docs/p2/p2-ci-run-20261220-213337.txt
```

## 2. 参数与失败/超时/清理语义

| 参数 | 默认 | 说明 |
|---|---|---|
| `-SkipGo` | 关 | 跳过两步真实 Go adapter（无 Go 工具链时用） |
| `-Fast` | 关 | 跳过真实 Go adapter 两步与 4 个 `cha-*` 自检 |
| `-OutDir` | `build/ci/<时间戳>` | 归档目录：每步 out/err 日志、runner JSON、`summary.json` |
| `-LogFile` | `<OutDir>/ci.log` | 合并日志（含每步命令/exit/耗时/输出/总结） |
| `-StepTimeoutSec` | 240 | 普通单步超时（秒） |
| `-GoTimeoutSec` | 600 | 单个 Go adapter 步超时（秒） |

- 失败即退：首个非 0 / TIMEOUT / LAUNCH_ERROR / 遗留 fixture 进程的步骤记为 FAIL，后续标 NOTRUN，终局 `RESULT: FAIL` 并 exit 1；全部通过 exit 0。
- 超时：`taskkill /PID <pid> /T /F` 终止该步进程树后记 `exit=TIMEOUT`。
- 清理：对可能启动 fixture 的 3 步（fixture-selftest、real-adapter-selftest、real-adapter-cases）做前后 `node.exe` 命令行匹配 `fixture-server[\\/]server.mjs` 的 pid 快照；新增残留 600ms+2s 后仍在则杀并判该步 FAIL。adapter 脚本 finally 停 fixture 并删 `os.tmpdir` 临时目录。
- 兼容：Windows PowerShell 5.1，脚本纯 ASCII + UTF-8 BOM（EF BB BF）；不调用 Gradle/adb/hdc。

## 3. 步骤与关键断言（固定顺序，全量 15 步）

| # | 步骤 | 命令要点 | 通过判据（本次实测） |
|---:|---|---|---|
| 1 | contract-check | `node mobile/tools/contract-check.mjs` | `CONTRACT-CHECK PASS checks=39 examples=9 (6 valid, 3 invalid)` |
| 2 | codegen-check | `node mobile/tools/codegen/generate.mjs --check` | `CODEGEN-CHECK PASS files=9 out=mobile/contracts/generated` |
| 3 | fixture-selftest | `node mobile/tools/fixture-server/selftest.mjs` | `FIXTURE-SELFTEST PASS checks=38 failures=0` |
| 4 | runner-mock | `node mobile/tools/contract-runner/runner.mjs --cases mobile/contracts/cases/p1-chain.cases.json --adapter mock --json-out <OutDir>/mock-runner.json` | `RUNNER PASS steps=11/11 validations=45 events=9 seq=1..9` |
| 5 | unknown-event-selftest | `node mobile/tools/contract-runner/unknown-event.selftest.mjs` | `UNKNOWN-EVENT-SELFTEST PASS checks=4 failures=0` |
| 6 | real-adapter-selftest | `node mobile/tools/contract-runner/adapters/xdengine-adapter.selftest.mjs` | `XDENGINE-ADAPTER-SELFTEST PASS checks=12 failures=0` |
| 7 | real-adapter-cases | `node mobile/tools/ci/adapter-regression.mjs --out-dir <OutDir>` | `REAL-ADAPTER-REGRESSION PASS checks=8 failures=0` |
| 8 | check-i18n | `powershell -File mobile/android/scripts/check-i18n.ps1` | `I18N result=OK keys=226 locales=4` |
| 9 | check-version | `powershell -File mobile/android/scripts/check-version.ps1` | `VERSION result=OK versionName=2.0.0-dev versionCode=2000000 candidate=0.2.2` |
| 10 | check-i18n-selftest | 同上 `-SelfTest` | `SELFTEST result=PASS pass=3 fail=0 total=3` |
| 11 | check-version-selftest | 同上 `-SelfTest` | `SELFTEST result=PASS pass=4 fail=0 total=4` |
| 12 | cha-s01-selftest | `mobile/android/scripts/cha-s01-nolisten-test.ps1 -SelfTest` | `SELFTEST result=PASS pass=26 fail=0 total=26` |
| 13 | cha-d06-selftest | `mobile/android/scripts/cha-d06-test.ps1 -SelfTest` | `SELFTEST result=PASS pass=66 fail=0 total=66` |
| 14 | cha-saf-ops-selftest | `mobile/android/scripts/cha-saf-ops-test.ps1 -SelfTest` | `SELFTEST result=PASS pass=32 fail=0 total=32` |
| 15 | cha-pre-review-selftest | `mobile/android/scripts/cha-pre-review-test.ps1 -SelfTest` | `SELFTEST result=PASS pass=49 fail=0 total=49` |

## 4. 真实 Go adapter 回归

- 前置：Go 1.26.11 windows/amd64；`CGO_ENABLED=0`；`GOCACHE`/`GOMODCACHE` 可写；确认无其它 XDownload Gradle/Go 构建（同一项目同一时刻单构建）；产物仅写 `os.tmpdir`，不覆盖仓库产物/冻结件。
- 单独命令（仓库根）：`node mobile/tools/contract-runner/adapters/xdengine-adapter.selftest.mjs`；`node mobile/tools/ci/adapter-regression.mjs --out-dir build/ci/<时间戳>`。
- selftest（2026-12-20 21:34）：`PASS 12/12`；go build exit=0；positive `RUNNER PASS case=p1-chain-real steps=11/11 validations=53 events=13 seq=1..13`，exit=0；negative-A `fault=503` → `RUNNER FAIL steps=3/11 validations=18 events=5`，s04 等 `downloading` 事件 10000ms 超时，exit=1（预期）；raw JSONL：engine.start ok、engine.info caps、task.add(ftp)→`E_UNSUPPORTED`、bad json→error 行、shutdown exit=0。
- adapter-regression（归档正/负 JSON）：positive `ok=true exitCode=0 steps=11/11 validations=51 events=12 seq=1..12`；negative `ok=false exitCode=1 steps=3/11 validations=18 failures=1`；脚本 exit=0（两例均符合预期）。
- 说明：positive 的 events 12/13 波动来自 `queue.stats`/进度事件时序，11 步断言全过；negative 走真实引擎错误路径（非 schema 错误）。

## 5. 本次全量运行证据（2026-12-20 21:33:37–21:35:16）

- 命令：`powershell -NoProfile -ExecutionPolicy Bypass -File mobile/tools/ci/run-mobile-ci.ps1 -OutDir build/ci/20261220-213337 -LogFile mobile/docs/p2/p2-ci-run-20261220-213337.txt`。
- 结果：exit=0；`RESULT: PASS run=15 pass=15 fail=0 skip=0 notrun=0 elapsed=96.5s`（Go 步 23.9s/23.6s，warm cache）。
- 归档：`build/ci/20261220-213337/`（15 步 out/err 日志、`mock-runner.json`、`p1-chain-real-positive.json`、`p1-chain-real-negative.json`、`summary.json`）。
- 哈希：`run-mobile-ci.ps1` 314 行 / 16345 B / SHA-256 `A878B0EAB7E0E51E44BDE2FFDD1C05046A7A9FD705CAF7453D030DD8318F739B`；`adapter-regression.mjs` 147 行 / 6738 B / SHA-256 `2BB0897E7ADB7FCCFBB5887382AAB50BFE75CE8BDA47DC029741DF74E3231665`；日志 324 行 / 27237 B / SHA-256 `A1DA9BEEFA81F788DC5BEED3F5778AB69629E77435EBC6CA2D94C0545001B228`。
- 冻结：`XDownload-Mobile-P2-close-debug.apk` 69211266 B / `5A32A16730CCE0365C6FAFBA44DD2E877CD19347A5D0D0288DD137C81AC1A562`；`mobile/android/build/SHA256SUMS.txt` `EF338182F44F6C100DEB980E96C5E6B97C60FD2F99B307882E067BB65A343490`（均与开工前一致）。
- 清理：结束后 `fixture-server` node 进程=0；无 `xd-adapter-*` 临时目录；Android 单测 78 引用 `p2-android-close-inc1.md` §4 既有构建结果，本次未重编。

## 6. 当前已知缺口

- 夹具：BT（tracker/bencode/多文件）、FTP、缺 Content-Length（chunked）、磁盘满/限容夹具未补（P4 W-13 / P5 混沌前置）。
- 用例：HLS/redirect/stall/429 尚无用例表经真实 adapter 跑通（待 P4 接线后补 `p4-*.cases.json`）；E_TIMEOUT/E_CANCELLED/校验失败/代理/限速未覆盖。
- 真机门禁待 CH-A：S-01 no-listen 补证、A-LC-4/通知/截图确认；本 CI 不涉设备。
- Go 构建环境：go 在 PATH、`CGO_ENABLED=0` 可构建、缓存目录可写；无 Go 用 `-SkipGo`；冷缓存首次构建约 2–3 分钟（本次首跑 157.9s，warm 8.8–37s）。
- P2 剩余：`tokens.json`/`locales` 源（P2-5）、i18n 长度 lint、截图矩阵 CI（P2-4，需 Gradle 串行）未在本棒实现。
- `cha-d06-test.ps1 -SelfTest` 复用固定目录 `%TEMP%\xd-cha-selftest`（既有脚本行为，本 CI 未改）；Windows PowerShell 5.1 的 `ConvertFrom-Json` 读大 runner JSON 会报参数错误，复核归档 JSON 用 Node/jq。

## 7. 与下一棒接口

- P3 R1 旧壳最小例外（LEAD 已批）：旧 `harmony/` ArkWeb 网关壳加模式提示/入口/迁移说明/四语言词条 + R1 功能矩阵；本 CI 未覆盖旧壳，交付后可在 CI 增挂词条/静态检查（无 CH-B）。
- P4 engine align（W-13）：先 HLS 接线 + `p4-*.cases.json`，复用 fixture HLS/redirect/stall/429 与 `adapter-regression.mjs` 的归档模式；改 facade 后重跑本 CI 与真实 adapter 正/负例。
- P4 migrate/ota：迁移器/OTA 工具置于 `mobile/tools/{migrate,ota}`，在 CI 增挂其 Node 自测与验签回放（非真机项）；真机安装/迁移窗仍走 CH-A。
- P2 剩余：tokens/locales 源 + i18n-lint + 截图矩阵（Gradle 串行）。

## 8. 禁用词与排除项

- 禁用词：对新增文件（`run-mobile-ci.ps1`、`adapter-regression.mjs`、本文件、运行日志）做任务给定中文禁用词字面扫描，0 命中（范围：4 文件全文；维度：字面子串）。
- 排除项：未把“mock 11/11”当真实链路证据（真实 adapter 单独两步）；未用 Go 构建产物覆盖仓库任何文件；未以 `start`/`wait` 之外的假绿替代超时清理（每步有 `WaitForExit` + `taskkill /T` 兜底）。

## 9. 后续追加（2026-12-20 P2-5 / P4 CI）

- 原 16 步顺序保留；并行 P4 CI 增加 `p4-adapter-cases`（`mobile/tools/ci/p4-regression.mjs`）；P2-5 在末尾追加 `i18n-lint`、`tokens-check`、`i18n-lint-selftest`、`tokens-check-selftest` 4 步，当前共 21 步。
  - 【数字口径更正 2026-12-21 LEAD 审核】两次运行须分列，禁止混用：**P2 收口基线**=2026-12-20 21:33:37–21:35:16，`RESULT: PASS run=15 pass=15 fail=0 skip=0 notrun=0 elapsed=96.5s`（`p2-ci-run-20261220-213337.txt:339`，当时步数 15）；此后 22:37 追加 4 步（-SkipGo 下 run=18 skip=3）、22:43 W-13 增量补 `p4-adapter-cases` 后**全量 21 步 run=21 pass=21 elapsed=119.7s**（`mobile/android/build/w13/ci-full/ci.log`）。「21=配置步数上限」只对全量口径成立。历史报告中把 W-13 的 run=21/119.7s 数据套进 P2 收口行却引用 P2 基线日志，属**口径混用（两次运行合并成一句）**——今后进度报告一律「数字与日志指针成对出现、同一次运行」，估算口径须标注。
- P2-5 以 `-SkipGo` 运行（跳过 3 个 Go adapter 步，零 Go/Gradle 构建）：`RESULT: PASS run=18 pass=18 fail=0 skip=3 notrun=0`，详见 `mobile/docs/p2/p2-tokens-locales.md`。
