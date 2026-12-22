# S2b2 遗留项 · task.action「重试发布」入口（s2b2-retry-publish）

> 日期：2026-12-22 ｜ 状态：完成 ｜ 范围：Go（enginefacade）+ v2 契约增量（codegen）+ Android 壳；无 commit、无真机、零外发网络。实现 w13-v2-s2b2.md 一.3 遗留项（BT 多文件发布失败 E_STORAGE_COMMIT 后私有 staging 保留可重试）。

## 一、设计

1. **命名与契约（只增不改）**：新增 `TaskAction.RETRIGGER_PUBLISH`（wire=`retrigger_publish`，与既有 pause/resume/remove/retry 小写惯例一致）；`TaskDetail` 追加 optional `publishRetryable: boolean`（发布失败收口且私有 staging 目录存在时 true，其余缺席）。v2 schema 仅追加枚举值/可选字段/能力位描述（`task.action:retrigger_publish`、`task.get:publishRetryable`）；v1 39 checks 零差异保持；v2 生成物经 `codegen --v2` 重生成（kotlin/arkts/markdown 双 profile --check 零差异）。
2. **引擎语义**（`internal/enginefacade/tasks.go` + `hostops.go`）：重试=对 `dirPublish`、发布已收口（done）、上次发布失败（`closeErr=E_STORAGE_COMMIT`）的任务复用既有 `publishHostDir` 逐文件 commit 链（open_write→拷贝→close_file(commit=true)），不重下、不加锁跨文件原子；成功后 `publishedFiles` 重建、`closeErr` 清空、`publishRetryable` 回落缺席；发布再失败仍按 S2b2 口径收口（staging 保留 + W_HOST_WRITE）。不满足条件显式报错不静默：非目录发布任务/非失败终态/发布进行中 → `E_STATE`；staging 缺失 → `E_NOT_FOUND`；未知 id → `E_NOT_FOUND`；v1 envelope 拒绝该 action（`E_INVALID`）。任务自身 state 不变（completed），动作结果与发布结果解耦（后者经既有 engine.warning 呈现）。
3. **资格面**：`task.get`（v2）新增 `publishRetryable` 判定（`hostPublishRetryableLocked`：dirPublish+done+closeErr!=nil+staging os.Stat 通过）。
4. **Android 壳**：`TaskDetailScreen` 经 `detailProvider` 读 `publishRetryable`，true 且任务在详情页时显示「重试发布」按钮（四语言 `detail_retry_publish`）；`TasksViewModel.retryPublish` → `TaskAction.RE_TRIGGER_PUBLISH` → `task.action`；逐项错误沿用 `TaskErrorText.formatActionError(s)` 映射（E_STATE/E_NOT_FOUND 均在 20 码内）。`MockTaskRepository` 补枚举分支（mock 无 staging，状态不变）。

## 二、证据（命令/exit，仓库根，CGO_ENABLED=0，构建串行；开工实测无 go/gradle 进程）

| 命令 | exit | 结果 |
|---|---|---|
| `go build ./internal/... ./cmd/xdengine` / `go vet`（ffi/facade/core） | 0 / 0 | 全绿 |
| `go test` ffi/facade/bt/scheduler/persist/limit/segmenter -count=1 | 0 | 7 包 ok（facade 19.9s / scheduler 25.3s / segmenter 96s） |
| 新增 `go test -run TestRetrigger`（enginefacade，3 用例） | 0 | 成功发布（publishedFiles 重建+资格面回落）/ 二次发布失败（E_STORAGE_COMMIT 收口+staging 保留+资格面保持）/ 非法状态五点（未知 id E_NOT_FOUND、closeErr nil E_STATE、staging 缺失 E_NOT_FOUND、publishing E_STATE、v1 envelope E_INVALID） |
| `gradlew :app:testDebugUnitTest`（EngineJsonV2Test/TaskErrorTextTest/BTPublishPolicyTest/MediaStorePathsTest） | 0 | BUILD SUCCESSFUL 2m15s；EngineJsonV2Test 10/10（含新增 `retrigger_publish` wire 用例） |
| `codegen generate.mjs`（v1 / v2 重生成 + 双 `--check`） | 0 / 0 | v1 profile UNCHANGED（零差异）；v2 9 文件重生成后 CHECK PASS |
| `contract-check.mjs --both` | 0 | v1 `PASS checks=39 examples=9`（零差异基线）+ v2 PASS |
| `contract-check-v2.mjs` | 0 | PASS checks=80（含新增 `TaskAction enum = v1 + retry + retrigger_publish`、`TaskDetail.publishRetryable optional bool`） |
| `ci/w13-v2-regression.mjs` | 0 | **PASS checks=5 failures=0**（mock chain 14/14、negative 15/15、real chain 17/17、real negative 18/18、go build） |

改动文件：`mobile/contracts/v2/engine-api.v2.schema.json`（只增）、`mobile/tools/contract-check-v2.mjs`（2 项检查扩预期）、`mobile/tools/codegen/lib/emit-markdown.mjs`（文档段追加）、v2 生成物 9 文件（重生成）、`internal/enginefacade/{tasks,hostops,types}.go`、`internal/enginefacade/s2b2_retry_publish_test.go`（新增）、app 侧 `XdEnums/XdModelsV2/EngineJson/MockTaskRepository/TasksViewModel/TaskDetailScreen/MainActivity`、四语言 strings.xml、`EngineJsonV2Test`。

## 三、NOT_RUN（如实）

1. 真机端到端「重试发布」UI 验证（禁真机约束）：资格面/按钮条件仅 JVM 单测与引擎单测覆盖。
2. 真实 BT 多文件任务完成→发布失败→重试发布全链（本轮复用 fakeHost 直摆发布失败终态；真实失败注入归 S4 集成点）。
3. `-buildmode=c-shared` so 与 abi=1 未动（xd_engine.h 零 diff，无 C ABI 变更）。

## 四、合规留痕

开工实测无 XDownload go/gradle 构建进程；go/gradle/node 全程串行；未 commit/push、未碰 website/coord、未动 v1 冻结文件与既有脏改动。
