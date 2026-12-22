# 需求池遗留四项实施回执（推进令③④，2026-12-22）

> 本轮禁 commit/push、禁真机、禁碰 website/coord、零外发网络；验证全绿项均在本机实测（构建串行实查）。

## ① tracker UI 区 — DONE

- **数据通路**：`MainActivity.kt` 详情页 `detailProvider` include 由 `[connections]` 扩为 `[connections, trackers]`（`TaskInclude.TRACKERS`，v2-route 已接线）。
- **解析**：`EngineJson.kt` 新增 `parseTrackerEntry`（state 严格落在 v2 TrackerState 闭集 idle/working/error/disabled，未知 → JSONException 走 E_BAD_RESPONSE；peers/seeds/lastError optional）+ `TRACKER_STATES` 常量；`parseTaskDetail` 补 `trackers` 块映射进 `TaskDetail`。
- **UI**：`TaskDetailScreen.kt` 连接区之后新增「Tracker 状态」区（Surface 卡片）：每行 url + S:/P: 统计（聚合面才有值）+ 状态标签（working=accent、error=error 色）+ lastError 诊断小字；空态/无数据如实展示。
- **上游限制如实呈现**：区顶固定 `detail_tracker_hint` 文案——聚合闭集观测面（TrackerFace 聚合）：working=发现链路在产出；disabled=健康度移除；**无 per-tracker announce 统计**（引擎侧 API 缺失，S2b2 遗留，UI 不冒造假面）。
- **四语言词条**：`res/values|values-en|values-ko|values-zh-rTW` 各 +7（title/hint/empty/state×4）；`design/locales/{zh-CN,zh-TW,en,ko}.json` messages 各 +7 同步。`design-tokens-check` PASS；`i18n-lint` 与基线完全一致（8 个 pre-existing 错误：4×android_bom_present + 4×detail_retry_publish extra_key，本轮零新增——tracker 七键 android/design 双侧已同步）。

## ② 真实 announce 观测 — 代码侧 DONE / 真机 NOT_RUN

- 代码侧=数据通路完备：UI 消费 include=trackers 聚合面（TrackerFace 聚合闭集），真机观测面打通即出。
- 真机 announce 实测 **NOT_RUN**（禁真机约束，归下窗）：判据建议沿用 `bt-final-ch-a-20261222/confirm.md`——任务达 metadata-ready 后详情页 Tracker 区出现、状态/统计随会话更新。

## ③ 任务重试入口 UI 完善 — DONE

- **入口语义**：retry 仅 `state=FAILED` 出现（契约 task.action retry 仅 failed 有效）；retrigger_publish 入口仅 `publishRetryable==true`（engine 侧资格判定）出现，维持 S2b2 语义。
- **禁用语义**：`TasksViewModel` 新增 `actionBusy: StateFlow<Boolean>`（runAction try/finally 置位/复位）；`MainActivity` 经 `collectAsStateWithLifecycle` 传入 `TaskDetailScreen(actionBusy=…)`；**动作进行中暂停/继续/重试/重试发布/删除全部禁用**（XdGradientButton enabled 灰化 + OutlinedButton enabled），防并发重复动作。
- **错误文案**：沿用既有链路——`TasksEvent.ActionFailed(errors)` → `formatActionErrors`（`TaskErrorText.effectiveDisplayCode` 20 码映射 + detail 诊断截断），retrigger_publish 的 E_STATE/E_NOT_FOUND/E_STORAGE_COMMIT 均覆盖。

## ④ 公开件路径清洗 scripts/scrub-paths.ps1 — DONE

- 清洗规则：`<盘>:\\Users\\<User>\\` → `<LOCAL_HOME>\`；`<User>`（默认取环境变量 XD_SCRUB_USER（本机用户名不入库），大小写不敏感）→ `<LOCAL_USER>`；`-ExtraPatterns` 字面追加 → `<EXTRA_n>`（长模式优先）。
- 文本文件判定（NUL/超 8MB SKIP）、BOM 状态保留、仅变化回写、`-DryRun`、清洗后**复扫断言 0 残留**（任何残留 `SCRUB=FAIL` exit 1）。
- `-SelfTest`：临时夹具自证 OK（占位符替换+BOM 保留+SKIP）/DryRun/FAIL 三分支，结束清理：`SCRUB-SELFTEST=OK` exit 0；实文件 demo：`SCRUB=OK files=1 replacements=2 residue=0`。
- 红线遵守：只处理显式传入路径，绝不自行递归 releases//build//dist/。

## ⑤ Harmony cert pin 准备工作（推进令④）— DONE（证书 DER 到位即接）

- **pin 逻辑**：`mobile/tools/ota/ota-tool.mjs` 新增 `pinCert()`（导出纯函数）+ CLI `pin` 命令（HELP 已更新）：
  - 只允许 `pending-*` → `pinned` 回填；已 pinned 且指纹不同 → **拒绝覆盖**（exit 16 TRUST）；同指纹幂等 no-op（changed=false）；
  - `certSha256` 必须小写 64-hex（大写显式拒绝并提示 apksigner --print-certs 为小写口径，exit 8 CERT）；
  - **来源断言 apksigner 同款 DER 口径**：`--source` 必须写明 DER/apksigner 派生来源（否则 exit 16）；`--cert-der FILE`（推荐）对 DER 字节重算 SHA-256 并要求与 `--cert-sha256` 精确一致（mismatch exit 8）；
  - 回填后 `validateTrustStore` 全量复验（含 stable/beta 指纹交叉校验）；落盘原子（.tmp+rename）。
- **CI trust 步适配**：`ota-trust-gate.ps1`（selftest + check-trust 两步）无需改动即覆盖——新用例随 selftest 进入第 16 步；`check-trust` 输出已含 stableHarmony/betaHarmony 摘要，harmony 回填 pinned 后即时可见。
- **单测**：`selftest.mjs` 新增 73–80 共 8 例：stable/harmony 回填正例（含 check-trust 复核）、beta/harmony development 回填、坏 hex/大写 hex/DER 失配（exit 8）、source 无 DER 声明（exit 16）、异证书覆盖拒绝、同证书幂等。
- **实跑**：`OTA-SELFTEST=PASS total=80 pass=80 failed=0` exit 0；`check-trust` exit 0（harmony 仍 pending——不虚填，DER 到位后一条命令即接：`node mobile/tools/ota/ota-tool.mjs pin --channel stable --platform harmony --cert-sha256 <hex> --cert-der <der> --source "apksigner verify --print-certs …（DER certificate SHA-256）"`）。

## 验证矩阵（本机串行实查，全部实跑）

| 项 | 结果 |
|---|---|
| `go test ./...`（CGO_ENABLED=0） | 除 `internal/webhook TestNotifyFailTriggersOnErrorCmd` 外全 ok；该 FAIL 为**仓库既有**（本轮未改任何 Go 代码，工作树 Go 文件与 HEAD 一致；带 gcc 缺失环境以 CGO_ENABLED=0 口径复跑）。带 cgo 的包在无 gcc 环境以 CGO_ENABLED=0 口径验证 |
| `go vet ./...`（CGO_ENABLED=0） | exit 0 |
| gradle `:app:testDebugUnitTest` | BUILD SUCCESSFUL exit 0；**148 tests / 0 failures / 0 errors / 0 skipped**（19 套件；新增 EngineJsonV2Test TrackerState 闭集用例） |
| codegen 双 `--check`（v1+v2） | 两个 `CODEGEN-CHECK PASS files=9` exit 0 |
| `contract-check.mjs --both` | v1 `CONTRACT-CHECK PASS checks=39`（零差异）+ `CONTRACT-CHECK v2=PASS`（80 checks）exit 0 |
| `w13-v2-regression.mjs` | `W13-V2-REGRESSION PASS checks=5 failures=0` exit 0（mock 14/15 步 + real adapter 17/18 步，listen 127.0.0.1 loopback，构建串行实跑） |
| OTA selftest + check-trust | 80/80 PASS exit 0；check-trust exit 0 |
| design-tokens-check | PASS exit 0 |
| scrub-paths SelfTest | `SCRUB-SELFTEST=OK` exit 0 + 实文件 demo residue=0 |

## NOT_RUN / 遗留

1. **真机 announce 观测**（①②真机面）：禁真机归下窗；判据见 ②。
2. 新 APK 不出（UI 改动随下轮统一构建；如需验证构建另存新名）。
3. `i18n-lint` 8 个 pre-existing 错误（bom/detail_retry_publish）留待既有责任人收口，本轮未动。
4. `internal/webhook` 既有失败用例转仓库侧缺陷清单（非本轮引入）。

## 改动文件清单

- `mobile/android/app/src/main/java/cn/xdownload/mobile/MainActivity.kt`
- `mobile/android/app/src/main/java/cn/xdownload/mobile/data/EngineJson.kt`
- `mobile/android/app/src/main/java/cn/xdownload/mobile/feature/detail/TaskDetailScreen.kt`
- `mobile/android/app/src/main/java/cn/xdownload/mobile/feature/tasks/TasksViewModel.kt`
- `mobile/android/app/src/main/res/{values,values-en,values-ko,values-zh-rTW}/strings.xml`（各 +7）
- `mobile/design/locales/{zh-CN,zh-TW,en,ko}.json`（messages 各 +7）
- `mobile/android/app/src/test/java/cn/xdownload/mobile/data/EngineJsonV2Test.kt`（+1 用例）
- `mobile/tools/ota/ota-tool.mjs`（pinCert + pin CLI + HELP）
- `mobile/tools/ota/selftest.mjs`（+8 用例 73–80）
- `scripts/scrub-paths.ps1`（新增）
- `mobile/docs/p4/leftovers-20261222.md`（本文件）
