# W-13 ⑤ Android 新任务选项 + p4 真实 adapter 用例（非真机）

> 日期：2026-12-20 ｜ 子代理：w13-android-options-cases ｜ 范围：`mobile/android/app/**`、`mobile/contracts/cases/p4-*.cases.json`、`mobile/tools/ci/{p4-regression.mjs,run-mobile-ci.ps1}`、`mobile/tools/fixture-server/{server.mjs,selftest.mjs,README.md}`、本文件与 `mobile/android/build/w13/**`。
> 约束执行：未开真机/模拟器，未执行 adb/hdc，未提交 git，未改本次冻结面（P1 criteria/evidence/证据、既有 APK、主清单、既有 cha-* 脚本、契约 v1 schema/errors/生成物、Go 引擎源码）。

## 1. Android 新任务选项（只用 v1 现有字段）

| UI 项 | 契约 v1 字段 | 行为 |
|---|---|---|
| 期望校验算法：不校验(默认)/MD5/SHA1/SHA256/SHA512 | `options.checksum.algo` | 不校验时不发送 `checksum`；选择后生成 `ChecksumSpec` |
| 期望值输入 | `options.checksum.expected` | 去首尾空白并转小写（引擎同样归一化）；长度按算法 32/40/64/128 且只允许 0-9/a-f（大小写不敏感） |
| 校验非法提示 | 无新字段 | 输入框 `isError` + 提示「需为 N 位十六进制字符」；「添加任务」按钮禁用；`submit()` 再拦截一次 |
| 链接类型：自动(默认)/HLS 清单（强制） | `urls[].kind` | 自动：省略 `kind`，由引擎按 `.m3u8` 后缀识别；强制：每个 URL 写 `kind="hls"`；不做无后缀 Content-Type 探测 |

- 字段映射实现：`NewTaskPolicy.kt` 新增 `CHECKSUM_CHOICES`、`checksumHexLength`、`isValidChecksumHex`、`normalizeChecksumHex`、`buildChecksumSpec`、`taskUrlKind`；`NewTaskSheet.kt` 新增链接类型 Chips + 校验算法 Chips + 期望值输入框，`onSubmit` 增加 `checksum: ChecksumSpec?` 与 `forceHls: Boolean`；`MainActivity.kt` 组装 `TaskAddOptions(checksum=..., conflict=..., targetRef=...)` 并传 `taskUrlKind(forceHls)`；`TasksViewModel` → `TaskRepository`（接口默认参数 `urlKind: TaskKind? = null`）→ `EngineTaskRepository` → `EngineJson.buildTaskAddParams(urls, options, urlKind)`；`MockTaskRepository` 同步签名（`urlKind ?: kindOf(url)`）。
- JSON 构造：`EngineJson` 新增纯函数 `taskAddParamsMap`（`buildTaskAddParams` = `JSONObject(map)` 1:1 包装），字段名与 v1 一致：`urls[].{url,kind}`、`options.{targetRef,relDir,fileName,headersRef,proxyRef,conflict,startPaused,connections,checksum:{algo,expected}}`，空值仍省略；单测覆盖避免 org.json 在 JVM 单测中为空桩。
- 错误展示走现有 `error.detail`：新建提交失败仍走 `formatActionError`（错误码本地化 + code + detail≤160），详情页 `TaskDetailScreen` 展示 `task.error.detail`；未改错误码/errors.json/契约。校验不一致由引擎返回 `state=failed`、`error.code=E_INTERNAL`、`retryable=true`、`detail="checksum mismatch (algo): expected X got Y"`，UI 原样呈现。
- 4 语言词条：`values/-en/-ko/-zh-rTW` 新增 7 个键（`new_kind_title/new_kind_auto/new_kind_hls/new_checksum_title/new_checksum_none/new_checksum_hint/new_checksum_expected_ph`）并改写 `new_options_placeholder`；`check-i18n.ps1` → `I18N result=OK keys=233 locales=4`（exit 0）。
- 单测：**106 total / 0 failures / 0 errors / 0 skipped**（基线 98 + 新增 8：`NewTaskOptionsTest` 4、`EngineJsonTaskAddTest` 4）。覆盖校验（长度/字符集/大小写/trim/非法）、`ChecksumSpec` 归一化与未选为 null、强制 HLS kind、JSON 构造（最小/强制 HLS/全字段/仅 checksum）。命令：`mobile/android: gradlew.bat :app:assembleDebug :app:testDebugUnitTest --console=plain --no-daemon` → exit 0（`build/w13/gradle-build2.log`；首轮因 `TasksViewModel.addTasks` 未加 `urlKind` 参数编译失败，补齐后通过）；测试断言调整后仅重跑 `:app:testDebugUnitTest` → exit 0（`build/w13/gradle-test2.log`，106/0/0/0）。

## 2. 新 APK、清单、回读

- 构建：上述 Gradle（`assembleDebug` + `testDebugUnitTest`，`--no-daemon`）exit 0，`BUILD SUCCESSFUL in 2m 11s`；APK zip 复核 `ZIP_ENTRIES 120`、`HOLES_GT4096 0 []`（无 zipflinger 空洞，未删包重打）。
- 新 APK（另存，未覆盖任何既有 APK）：`mobile/android/build/apk/XDownload-Mobile-P2-w13-debug.apk`，size **69,271,778**，SHA-256 **931f17801acd0d60ccf3a646a5c87275afa2f8368f7bb4f6f47ca6b2ea69ca19**。
- 新清单：`mobile/android/build/w13/SHA256SUMS.txt`（1 行，SHA-256 `6852b32bcca19f51f64fb73d85b902d3b7308f8958c073dbb2fff402e46e927c`）：`931f1780…ca19  build/apk/XDownload-Mobile-P2-w13-debug.apk  size=69271778`。
- aapt2 回读（`B:\dev\android-sdk\build-tools\36.0.0\aapt2.exe`）：`package: name='cn.xdownload.mobile.dev' versionCode='2000000' versionName='2.0.0-dev' compileSdkVersion='35'`；`minSdkVersion:'29'`；`targetSdkVersion:'35'`；`native-code: 'arm64-v8a'`；`application-label:'XDownload 下载器'`。资源表含 7 个新键（`new_checksum_expected_ph/hint/none/title`、`new_kind_auto/hls/title`）；`check-version.ps1 -Apk …` → `APK-VERSION result=OK`（exit 0）。
- 冻结核对：既有 APK 哈希未变（P2-close `5a32a167…a562`/69,211,266；P2-s01probe `1eb47aad…3c85`/69,240,030；P2-alpha `bdc56f73…8263`；P2-safops `4d6f0047…d4d3`；P2-e04-final `3679c017…8dcd`；P2-e04ui-legacy-fix `ffae2f8d…58aa`）；主清单 `mobile/android/build/SHA256SUMS.txt` 仍 7 行、SHA-256 `ef338182…3490`；v1 `engine-api.schema.json`（`5415f007…`）、`errors.json`（`1acfef51…`）与 `contracts/generated/**` mtime 仍 08:50–08:51；`mobile/docs/p1/**` 最新 mtime 21:59（早于本棒开工 22:22），本棒未写入。

## 3. p4-*.cases.json 与真实 adapter 运行

- 夹具增强：`fixture-server` 的 HLS 清单路由新增无后缀别名 `/hls/<name>/playlist`（与 `index.m3u8` 同体；分片相对路径解析仍为 `/hls/<name>/seg-i.ts`），供显式 `kind=hls` 用例使用；selftest 增加 1 项 → **39 checks / 0 failures**（exit 0）；README 同步。
- 新增用例（均为**真实 Go adapter** `cmd/xdengine-adapter` + fixture-server，不使用 mock 顶替）：
  1. `mobile/contracts/cases/p4-hls-checksum.cases.json`（17 步）：显式 `kind=hls` 下载 `/hls/w13-explicit/playlist`（12 段×2048=24576B，同时带 sha256 大写期望校验）→ `.m3u8` 后缀自动识别（6 段=12288B）→ HTTP 文件 4096B 的 md5/sha1/sha512 正确完成 → sha256 错误期望 → `failed`、`error.code=E_INTERNAL`、`retryable=true`、detail 正则 `^checksum mismatch \(sha256\): expected 0{64} got 4dd90d…5f4$` + `task.notify failed` → 非法 checksum（短 hex）`allowError` 断言 `E_INVALID`（detail 含 `checksum.expected must be hex...`）。
  2. `mobile/contracts/cases/p4-transport.cases.json`（17 步）：`engine.info` caps 含 `hls`、`contractVersion=1` → `settings.get` → `settings.patch globalLimitBps=65536` → 262144B 下载完成（p4-regression 额外断言该等待步 `durationMs≥2500`，实测 3506ms）→ 复位 `globalLimitBps=0` → `fault=429&retryAfter=1` 下载 `failed`、detail 含 `429`、notify failed → `stallAfter=1024&stallMs=600` 仍完成 4096B → `/redirect?hops=2&code=301` 链完成 2048B → `headersRef` / `proxyRef`（真实 adapter 无 host ops）`E_UNSUPPORTED`（detail 指明需要 `host resolve_secret callback`）。
- 运行方式：`node mobile/tools/ci/p4-regression.mjs --out-dir mobile/android/build/w13`（内部 `CGO_ENABLED=0 go build ./cmd/xdengine-adapter` 到临时目录；fixture-server `--port 0` 自选端口；每个 cases 文件独立 data-dir，结束停服并清理临时目录）。等价单跑：`node mobile/tools/contract-runner/runner.mjs --cases mobile/contracts/cases/p4-hls-checksum.cases.json --adapter "<adapter.exe> --data-dir <dir>" --var base=http://127.0.0.1:<port> --json-out <out.json> --timeout-ms 10000`。
- 结果（exit 0）：`P4-REGRESSION PASS checks=10 failures=0`（`build/w13/p4-regression-run1.log`、`build/w13/*.result.json`）；`p4-hls-checksum` `RUNNER PASS steps=17/17 validations=84 events=21 seq=1..21 contiguous=true`；`p4-transport` `RUNNER PASS steps=17/17 validations=96 events=26 seq=1..26 contiguous=true`（多次运行 validations 92–96 / events 24–26，进度 upsert 数不同，seq 始终连续；限速等待 3492–3506ms）。
- 能力归属与限制：HLS/校验/全局限速/429/stall/redirect 均为真实 adapter 实跑；`headersRef`/`proxyRef` 的宿主 `resolve_secret` 透传依赖 host ops，桌面 adapter 未注册 host ops，故正例 **NOT_RUN**（记限制；负例 E_UNSUPPORTED 已实跑）；Android 侧这两字段的 JSON 序列化由单测覆盖。`Retry-After` 在 fixture 仅作为响应头，本棒未改 Go 引擎，429 仅验证失败呈现；mock 结果仅用于既有 `p1-chain` 链路，不作为 p4 能力证据。

## 4. CI 更新与验证结果

- `run-mobile-ci.ps1`：原步骤逐条保留，仅在 `real-adapter-cases` 后新增 `p4-adapter-cases`（`node mobile/tools/ci/p4-regression.mjs --out-dir <OutDir>`，受 `-SkipGo/-Fast` 跳过，`CheckFixture=$true`）。运行期另一并行会话已在该脚本追加 4 步（i18n-lint/tokens-check 等），故本次全量共 **21 步**。
- 全量 CI：`powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File mobile/tools/ci/run-mobile-ci.ps1 -OutDir mobile/android/build/w13/ci-full` → **exit 0**；`FLAGS: SkipGo=False Fast=False`；摘要 `RESULT: PASS run=21 pass=21 fail=0 skip=0 notrun=0 elapsed=119.7s`（日志 `build/w13/ci-full/ci.log`、`summary.json`）；其中 `p4-adapter-cases` PASS exit=0 elapsed=16.6s。
- 独立复核：`contract-check.mjs` → `CONTRACT-CHECK PASS checks=39` exit 0；`codegen/generate.mjs --check` → `CODEGEN-CHECK PASS files=9` exit 0；`fixture-server/selftest.mjs` → PASS checks=39 exit 0；`runner --adapter mock` → PASS steps=11/11 validations=45 exit 0；`unknown-event.selftest.mjs` → PASS checks=4 exit 0；真实 adapter selftest 与 p1 正/负例由 CI 两步 PASS。

## 5. 排除项、并发与剩余 W-13

- 排除（依据）：未做无后缀 HLS 的 Content-Type 探测（引擎 `task.add` 无网络探测；显式 kind 已覆盖）；未伪造 BT/magnet/FTP 用例或 UI（契约/门面仍 `E_UNSUPPORTED`）；未实现任务级限速与 `task.update`（v1 无字段/方法）；未改 v1 schema/errors/生成物；未跑真机（本棒不申请通道）；`headersRef/proxyRef` 正例未以 mock 冒充通过；未使用 `--mock-mutate` 冒充真实 adapter 负例（真实负例由不存在 429/错误校验覆盖）。
- 并发：Gradle 前实查 `XDownload` 相关 java/gradle/kotlin/go/node 进程 = 0；本棒仅 1 个 Gradle 进程（`--no-daemon`）、Go 构建在 p4/CI 内串行；未发现 w15-release-pin-site 的构建进程干扰。并行会话的 `contracts/v2/**`、contract-check v2 断言与 CI 新增 4 步不是本棒产物。
- 剩余 W-13（未定项保持原状，不伪造）：BT/magnet 创建与 `task.selectFiles`、BT 详情（files/peers/trackers）、`task.update`、`retry/reorder`、FTP 接入、任务级限速、校验状态字段/专用错误码（`task.get include` 详情）、设置分组/BT 设置、HLS 探测接口形态 —— 均待 schema v2 评审/LEAD 裁定（见 `w13-v1-gap-list.md`）。
- 下一增量建议：先评审 v2 的 BT 详情/选文件与校验状态字段；Android 新任务页补「开始暂停/连接数」等 v1 已有字段的 UI（当前仅核心三组）；把 `p4-regression` 的限速时长断言扩展为可配置带宽对比；真机窗口再确认新建页 4 语言/错误 detail 展示（本棒未开真机）。
