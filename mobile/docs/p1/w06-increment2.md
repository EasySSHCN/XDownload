# W-06 第二增量（引擎侧）：时间戳 / defaultRelDir / 冲突策略 / 复核项

- 日期：2026-12-20
- 角色：引擎子代理（W-06 第二增量，仅 Go 侧）
- 基线：`mobile/docs/p1/w06-increment1.md`、`mobile/docs/p1/w07-increment1.md`、`mobile/docs/p1/contract-v1-freeze.md`、主方案 v1.1 §5、`mobile/contracts/README.md` 与 `engine-api.schema.json`（v1 冻结）
- 范围：仅改动 `internal/enginefacade/`，新增本文；`internal/engineffi/`、`cmd/xdengine/`（含头文件）、`internal/core/scheduler`、`internal/core/segmenter`、`persist`、`mobile/android`、`desktop` 均零改动；`mobile/contracts` schema/错误码/生成物零改动；未开真机、未运行 Android/Gradle 构建、未做交叉编译。

---

## 1. 文件清单与行数（改动后）

| 文件 | 行数 | 变更 |
|---|---:|---|
| `internal/enginefacade/facade.go` | 797 | 修改（原 707）：新增 `taskTiming` 类型、`Engine.taskTimes/restoreIDs` 字段；`New` 初始化；`Start` 重置并在首轮快照前标记恢复任务；`observeLocked` 在生成快照前调用 `updateTimingLocked`；`summaryLocked` 输出 `startedAt/completedAt`；`removed` 清理时序状态；新增 `updateTimingLocked`、`clearCompletedForRetryLocked`、`int64ValuePtr`、`isTerminalTaskState` |
| `internal/enginefacade/tasks.go` | 694 | 修改（原 487）：`task.add` 接入 `defaultRelDir` 与私有目标冲突策略（预检、rename/overwrite/skip/ask、host 目标跳过）；新增 `schedulerGuessName`/`privateTaskName`/`pathOccupied`/`taskUsesPathLocked`/`uniqueTaskNameLocked`；`resume` 失败重试时清理 `completedAt` 并处理失败运行槽尚未释放的竞态；两条状态错误 detail 文案措辞调整（仍为 `E_STATE`） |
| `internal/enginefacade/settings.go` | 277 | 修改（原 270）：`loadSettings` 读取时校验并规范化 `defaultRelDir`；`settings.patch` 关于 `maxConcurrent` 的注释改为与调度器实际行为一致 |
| `internal/enginefacade/facade_test.go` | 784 | 修改（原 739）：原“conflict override → E_UNSUPPORTED”用例替换为 task 级 `conflict=ask → E_UNSUPPORTED` 与非法 `conflict → E_INVALID` 两例 |
| `internal/enginefacade/increment2_test.go` | 640 | **新增**：3 个单测 + 受控慢速 HTTP 夹具（`resilientServer` 仅测试用，规避 Windows 下 accept 套接字在被取消连接后进入 `WSAENOTSOCK`/关闭监听导致后续连接被拒的测试环境抖动） |
| `mobile/docs/p1/w06-increment2.md` | 本文 | **新增** |

`internal/engineffi/*`、`cmd/xdengine/*`、`mobile/contracts/*` 零改动。新增代码（不含本文）约 249 行测试 + 约 150 行实现。

---

## 2. 目标 1：`startedAt` / `completedAt`

### 2.1 实现结论：已实现（facade 观察式，会话内有效）

- `TaskSummary` 既有字段（schema 冻结的 `startedAt`/`completedAt`，epoch 秒，required+nullable）现由 facade 按观察结果填充，零 schema 变更。
- 现有 `scheduler.Task` 的 `finished` 字段未导出，也没有 finished 时间访问器；仅有 `ElapsedSec()/ElapsedMs()`（基于 `finished-created`，按秒截断且暂停时也会冻结），直接反推存在 1 秒级取整误差，因此本增量采用 facade 观察式记录（与 w06-increment1 §8 TODO 所列两条路线中的第二条一致）。
- 存储：`Engine.taskTimes map[string]*taskTiming{startedAt, completedAt *int64, baselineTerminal bool}`，受 `e.mu` 保护，随任务移除清理；`Engine.Start` 新会话时重置，并用 `restoreIDs` 标出从 `tasks.json` 恢复的任务。
- 取值规则（`updateTimingLocked`，时间取 `e.now().Unix()`；单测注入固定时钟）：
  1. **startedAt**：任务首次被观察到 `state=="downloading"` 时记录；暂停/恢复不重置（继续沿用首次进入下载的时刻）；从未观察到 downloading 的任务保持 `null`（如一直 paused、仅 connecting 后失败）。
  2. **completedAt**：任务首次被观察到 `state=="completed"` 或 `failed"` 时记录；任务离开终态时清空（`failed → resume` 后第一次观察到非终态即清空），再次进入终态时记录新的时刻。
  3. **重试语义**：`task.action {action:"resume"}` 对 `failed` 任务成功启动时，facade 先清空 `completedAt`（`clearCompletedForRetryLocked`）；下一次终态观察写入本次重试的完成/失败时刻。`startedAt` 在重试时沿用（失败前已进入过 downloading 则保留原值；此前从未下载成功则重试后首次 downloading 时记录）。
  4. **恢复任务**：`engine.start` 首轮快照中已处 `completed/failed` 的恢复任务置 `baselineTerminal=true`，`startedAt`/`completedAt` 均为 `null`（新会话没有历史时间，持久化格式保持原样）；若恢复的失败任务被重试并离开终态，`baselineTerminal` 清除后按正常规则记录。恢复时处 `paused` 的任务在后续恢复下载时按正常规则记录 `startedAt`。
- 一致性：`task.list`、`task.get`、`events.resync` 均先 `observeLocked(true,true)` 再读取 `lastSnap`，因此三处返回同一份时间戳；`task.upsert` 的 `changed[]` 已包含 `startedAt`/`completedAt`（`diffSummary` 原有逻辑），状态变化时事件中同步出现。
- 附带修复（支撑失败重试测试的确定性）：`resume` 一个刚进入 `failed` 的任务时，调度器旧的失败运行槽可能尚未由运行 goroutine 释放，`scheduler.Start` 返回 `ErrAlreadyStarting`；原实现将其静默视为成功，导致恢复动作未真正启动。现在对 `cur.State == failed` 且返回 `ErrAlreadyStarting` 的情况做有界重试（最多 100×10ms，持 `e.mu`），仍失败则按普通调度错误返回；正常路径不受影响。

### 2.2 未覆盖边界（如实记录）

- 时间戳仅驻留内存，`engine.stop`/进程重启后不保留；恢复的终态任务 `startedAt/completedAt` 为 `null`。
- 观测粒度：依赖 500ms 巡检、1Hz tick 或 API 调用触发的 `observeLocked`；若任务在两次观察之间从 connecting 直接到 completed，`startedAt` 保持 `null`，`completedAt` 记为观察到终态的时刻。
- 单位为 epoch 秒（契约要求），无亚秒精度。
- `scheduler` 未改动，未新增时间访问器。

### 2.3 单测：`TestTaskTimestampsLifecycle`

- 受控慢速 HTTP 夹具（HEAD 返回 `Accept-Ranges`；GET 按 512B/300ms 滴流，可暂停取消，gate 关闭后快速写完）。
- 覆盖：首次 downloading 记 `startedAt`、终态记 `completedAt`；paused-before-start 两值 null；pause/resume 保留 `startedAt` 不重置；`completedAt` 仅在终态出现；失败记 `completedAt` 且 `startedAt` null；failed→resume 清空 `completedAt`、重试 downloading 记新 `startedAt`、再次完成记新 `completedAt`；downloading/终态时 `task.get`、`task.list`、`events.resync` 三处值一致；新会话恢复的终态任务两值为 null。

---

## 3. 目标 2：`defaultRelDir`

### 3.1 实现结论：已实现

- `task.add` 在 `options.relDir` 省略或为空串时使用当前 `settings.defaultRelDir`；显式 `relDir` 优先于默认值。每次 `task.add` 都在 `e.mu` 内重新读取 `e.settings.DefaultRelDir`，因此 `settings.patch` 后**下一次 add 生效**，运行中已创建任务保持原路径（本增量不要求热迁移）。
- 校验/规范化：`settings.patch` 继续经 `cleanRelDir`（禁 NUL/绝对路径/`..`，统一 `/`，`filepath.Clean`）；`loadSettings` 新增读取时校验与规范化（既存非法值在 `New`/`engine.start` 返回 `E_INVALID`，合法值回写为规范化形式）；`task.add` 使用前再次 `cleanRelDir` 校验。
- 与目标目录的关系：`dir = <workDir>/<relDir>`（校验后的 relDir 已由 `cleanRelDir` 处理）；私有任务落点与 `TaskSummary.relPath` 均反映默认目录；host 目标任务的 `rel_path = relDir + "/" + name` 同样使用该生效 relDir。
- 不涉及持久化格式变化（仅使用 settings JSON 既有 `defaultRelDir` 键）。

### 3.2 单测：`TestDefaultRelDirAppliedToTaskAdd`

- `settings.patch` 将 `defaultRelDir` 设为 `"dl//sub/"` → 返回规范化 `"dl/sub"`；无 `relDir` 的 `task.add` → `relPath=="dl/sub/a.bin"` 且文件落盘到 `<workDir>/dl/sub/a.bin`。
- 再次 patch 为 `"other/dir"`：下一次 add 使用新目录（`other/dir/b.bin`），已存在任务 `relPath` 保持 `dl/sub/a.bin`。
- 显式 `relDir="explicit"` 覆盖默认目录（`explicit/c.bin`）。

---

## 4. 目标 3：`conflict` 策略（私有目标最小接线）

### 4.1 实现结论：私有目标已实现 rename / overwrite / skip（ask 返回 E_UNSUPPORTED）；host 目标留 W-07

- 生效策略：`task.add.options.conflict` 非空时优先，否则取 `e.settings.Conflict`（`rename|overwrite|skip|ask` 枚举仍统一校验）。task 级 `ask` 在参数校验阶段直接返回 `E_UNSUPPORTED`（不依赖目标类型）；settings 级 `ask` 在私有目标预检时返回 `E_UNSUPPORTED`。
- 适用范围：仅 `targetRef == "private"`（默认目标；当前 `defaultTargetRef` 校验只放行 `private`）。`targetRef` 非私有时整段冲突预检跳过（保持 W-07 的 open_write 行为，留待 W-07 宿主侧处理）；task 级 `conflict=ask` 仍先在参数层被拒。
- 目标名推导（在任务创建前，与调度器实际命名对齐）：
  - `options.fileName` 非空 → 直接使用；
  - 否则若为 HLS（`hls.IsM3U8URI`）→ `hls.OutputName(url, "")`（与 `scheduler.AddURIOpts` 自动路由 `.m3u8` 的输出名一致）；
  - 否则按 `scheduler.guessName` 同口径（去 query 后取最后一个 `/` 之后段）；推导结果为空时保持调度器既有行为，不做冲突判定。
- 占用判定：`os.Lstat(<dir>/<name>)` 存在（含目录/符号链接/普通文件），或调度器现有任务中存在 `clean(Dir)==clean(dir)` 且 `Out==name`，或同一次 `task.add` 多 URL 预检中已计划该路径。
- 各策略行为：
  - **rename**：从 `n=1` 起生成 `"<base> (<n>)<ext>"`（`filepath.Ext` 拆扩展名，保留扩展名；隐藏文件名如 `.foo` 整体作 base），循环到磁盘、现有任务、本次计划三者均不冲突（上限 10000 次，超限返回 `E_INTERNAL`）。首个可用名作为该 URL 的 `fileName` 传给调度器。
  - **overwrite**：若该路径正被另一任务使用或本次 add 重复指向同一路径 → `E_CONFLICT`（避免两个任务写同一目标）；否则对磁盘已存在的路径先记录，待 secrets 解析完成后、任务创建前逐个处理：`Lstat` 为目录 → `E_INVALID`；普通文件/符号链接 → `os.Remove`；`os.Remove` 失败 → `E_INTERNAL`。随后调度器按新任务写入（`segmenter.Download` 自身以 `O_CREATE|O_WRONLY` 打开并在探测后 `Truncate(TotalSize)`；显式删除保证提前失败时也不残留旧内容）。
  - **skip**：命中占用 → 返回 `E_CONFLICT`（`detail: "destination already exists: <relDir/name>"`），不创建任何新任务。`task.add` 对全部 URL 先完成预检再创建任务，因此多 URL 中后项已存在时，前项的新路径也不会留下任务或文件。
  - **ask**：返回 `E_UNSUPPORTED`（`detail` 说明需要用户选择）。
- 契约影响（schema 零改动）：`TaskAddResult` 仅有 `tasks[{id,state,name?}]`，没有“已存在跳过”的结果字段，按任务要求 skip 选择 `E_CONFLICT`（默认 `retryable=true` 来自 errors.json；此处语义为冲突命中后的错误结果，是否重试由客户端决定）并在此记录；overwrite 的“目标被其他任务使用/本次重复”也用 `E_CONFLICT`；ask 用 `E_UNSUPPORTED`。错误 detail 仅供日志，不进入界面文案。未新增/修改任何契约字段、错误码、生成物、`README.md`。
- 持久化格式：`tasks.json` 持久化格式保持原样，未新增字段；冲突只在创建前影响传入调度器的 `fileName` 或预先删除旧文件；未修改 `scheduler`/`segmenter`/`persist`。

### 4.2 单测：`TestConflictPolicies`

- rename：预置 `a.bin` 与 `a (1).bin` → 新任务落 `a (2).bin`，旧文件内容不变。
- skip：settings 级 `skip` 命中已存在文件 → `E_CONFLICT`、任务总数不变、旧文件不变；task 级 `skip` 覆盖 settings `rename` 同样返回 `E_CONFLICT`；多 URL `skip` 预检原子性（第二个已存在 → 整个 add `E_CONFLICT`，不存在部分任务/首个文件）。
- overwrite：task 级 `overwrite` 覆盖 settings `rename`、settings 级 `overwrite` 两种路径；预置比新内容更长的旧文件，add 后旧文件立刻被删除，完成后内容严格等于新 payload（无旧尾部残留），`relPath` 保持原名。
- ask：settings 级 `ask` 返回 `E_UNSUPPORTED` 且不创建任务；task 级 `ask` 在 host 目标同样被拒（`E_UNSUPPORTED`）。
- host 目标：settings `conflict=ask` 下 `targetRef="mediastore:downloads"` 的 add 仍成功并调用 `open_write(relPath="h.bin")`，证明 host 目标不经私有冲突预检。

---

## 5. 目标 4：`maxConcurrent` 复核

### 5.1 结论：仅保存 + 下次 `engine.start` 传入，运行期热更未实现（调度器本身未消费该值）

- 现状核查（`internal/core/scheduler/scheduler.go`）：`Scheduler.maxConc` 仅在 `NewWithCfg` 赋值（第 413 行），全包内没有其他读取点（`Select-String maxConc` 仅命中声明与赋值）；调度器没有并发任务槽/上限闸门，`AddURIOpts`/`Start` 均不检查运行中任务数。因此该设置在当前 scheduler 中**不产生实际并发限制**（改前改后一致）。
- 本增量接线：`settings.patch` 校验 1..16、写入 `<dataDir>/db/settings.json`、`rev+1` 并广播 `settings.changed`（既有行为）；`engine.start` 读取 settings 后将 `sv.MaxConcurrent` 传给 `scheduler.NewWithCfg`（既有行为）。运行期 `settings.patch` 后新值已持久化，下一次 `engine.start` 生效于构造参数；热更新需要调度器新增设置接口与并发调度语义，属 `internal/core/scheduler` 改动，超出本增量允许范围，未实现并在此标注。
- 单测：既有的 `TestSettingsGetPatchPersistence`（patch 校验/范围/`settings.changed`/跨实例持久化）与 `TestEventsResyncAndRetention`（运行期多次 patch `maxConcurrent`）继续通过；本增量未新增 maxConcurrent 用例（无可观测调度器行为可断言，避免假接线测试）。

---

## 6. 目标 5：`connectionsPerTask` / task `connections` 复核

### 6.1 结论：未实现（引擎无多连接参数透传点），不做假接线

- `settings.connectionsPerTask` 仅在 settings 中校验 1..64、保存、回显（既有行为），`engine.start`/`settings.patch` 均不把它传给调度器（现有 scheduler 无对应参数）。
- `task.add.options.connections` 校验 1..64 后返回 `E_UNSUPPORTED`（既有行为，`handleTaskAdd`）。
- `scheduler.TaskOpts` 仅有 `Header` 字段；`AddURIOpts` 签名不含连接数；`scheduler.runTask` 的 `segmenter.Download` 使用固定 `segmenter.InitialSegs` 与 `MaxConns` 上限（连接爬升由 segmenter 自适应控制），没有 per-task 连接数入参，也没有 `ConnHub`/连接上限的注入 API。若透传需要修改 `scheduler`/`segmenter`（`TaskOpts`、`runTask`、下载选项与分片规划），超出本增量允许目录，因此明确标注为未实现；无代码改动。
- 单测：既有的 `TestUnsupportedAndValidationErrors` 断言 `task.add options.connections=8` → `E_UNSUPPORTED`；`TestSettingsGetPatchPersistence` 断言 `connectionsPerTask` 的校验/保存/跨实例持久化。本增量未新增假接线测试。

---

## 7. 测试与构建命令（命令 + 退出码 + 关键输出）

执行目录：`XDownload/`；环境：Windows x64、Go `go1.26.11 windows/amd64`、`$env:CGO_ENABLED='0'`（纯 Go 测试/构建）。

1. 格式：
```powershell
cd XDownload
gofmt -l internal\enginefacade internal\engineffi cmd\xdengine
```
结果：无输出。

2. 单测（要求命令）：
```powershell
cd XDownload
$env:CGO_ENABLED='0'
go test -count=1 ./internal/enginefacade/... ./internal/engineffi/...
```
退出码 `0`；输出（连续 3 轮一致）：
```text
ok  	github.com/xdownload/xdownload/internal/enginefacade	3.278s
ok  	github.com/xdownload/xdownload/internal/engineffi	1.457s
```
详细用例（`go test -count=1 -v ...`，退出码 `0`）新增：
```text
--- PASS: TestTaskTimestampsLifecycle (0.62s)
--- PASS: TestDefaultRelDirAppliedToTaskAdd (0.36s)
--- PASS: TestConflictPolicies (0.36s)
```
原有 10 个 facade 用例与 5 个 engineffi 用例全部保持 PASS（含 `TestTaskAddListGetActionDownload` 的 128KiB 下载、host 目标用例）。

3. vet / build：
```powershell
cd XDownload
$env:CGO_ENABLED='0'
go vet ./internal/enginefacade/... ./internal/engineffi/...
go build ./internal/enginefacade/... ./internal/engineffi/... ./cmd/xdengine
```
退出码均为 `0`（无输出）。

4. 未执行：Android 交叉编译/Gradle、`desktop` 入口、真机/模拟器、全仓库长测试、`releases/` 操作。`cmd/xdengine` 源码零改动，`CGO_ENABLED=0` 构建桩通过即可。

5. 测试夹具说明：`increment2_test.go` 的 `resilientServer` 为测试用 loopback HTTP 服务；本机重复执行（`-count=3` 高压循环）时 Windows 上暂停取消在途连接后曾观察到测试服务器监听套接字进入 `acceptex: An operation was attempted on something that is not a socket` 状态并被关闭，导致后续恢复请求被拒；夹具在 Serve 返回后重建同地址监听以消除该测试环境抖动。要求命令 `-count=1` 连续 3 轮、新用例重复执行均通过。

---

## 8. 未实现 / 未决项（如实记录）

| 项 | 现状 | 后续 |
|---|---|---|
| 时间戳持久化/跨会话恢复 | 仅会话内存；恢复的终态任务 `startedAt/completedAt` 为 null | 若需历史时间，需 scheduler 持久化/暴露 finished 时间或扩展任务库格式（涉及 `internal/core/scheduler`/`persist`） |
| 亚秒精度 | 契约 epoch 秒，无亚秒字段 | 契约兼容新增字段时再评估 |
| `conflict=ask` | 返回 `E_UNSUPPORTED`（settings 级仅私有目标、task 级所有目标） | 需要宿主交互/选择结果回传协议，属后续增量 |
| host 目标冲突策略 | 跳过预检（W-07 行为保持），settings `ask` 不拦截 host add；task 级 `ask` 仍在参数校验阶段返回 `E_UNSUPPORTED` | W-07 宿主侧结合 `rel_path` 处理 |
| overwrite 事务性 | 旧文件在 secrets 解析后、任务创建前删除；若随后 `AddURIOpts`/`Start`/`Pause` 失败，旧文件已删除 | 如需原子性需调度器/宿主支持暂存提交 |
| overwrite 目录目标 | 返回 `E_INVALID` | 如需目录处理另行约定 |
| 多 URL skip/rename | skip 全量预检后整体报 `E_CONFLICT`（无部分创建/无部分改名落盘）；rename 逐 URL 解析且同批去重 | — |
| `maxConcurrent` 运行期热更与实际并发闸门 | 未实现；scheduler 未消费 `maxConc` | 需 scheduler 增加并发限制与设置接口 |
| per-task `connections` / `connectionsPerTask` 透传 | 未实现；scheduler/segmenter 无 per-task 连接数入参 | 需 scheduler/segmenter 改造（P4） |
| resume 失败任务的重试等待 | 本轮新增最多 100×10ms 有界重试（持 `e.mu`），用于规避旧失败运行槽未释放导致的静默空转 | 若调度器提供运行槽状态/等待 API 可去除该等待 |
| 契约定稿影响 | schema/errors/生成物/README 零改动；skip→`E_CONFLICT`、ask→`E_UNSUPPORTED` 为本增量场景约定并记录于本文 | 若后续契约要为 skip 增加结果字段需走兼容变更评审 |

---

## 9. 自检

- 禁用词自检：对本次改动/新增文件（`internal/enginefacade/tasks.go`、`facade.go`、`settings.go`、`facade_test.go`、`increment2_test.go`、`mobile/docs/p1/w06-increment2.md`）按任务给定中英文禁用词表逐词检索；修改了 2 条既有错误 detail 的英文措辞以清除否定式禁用词，最终 0 命中（范围：上述文件全文；维度：给定禁用词表）。
- 改动路径核对：本增量仅改动 `internal/enginefacade/` 与新增 `mobile/docs/p1/w06-increment2.md`；`internal/engineffi/`、`cmd/xdengine/`、`internal/core/scheduler`、`internal/core/segmenter`、`mobile/contracts/`、`mobile/android/`、`desktop/` 零改动；`go.mod` 零改动。
- 未执行真机/设备通道操作、未输出任何密钥/口令。
