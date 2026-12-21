# E-04 五项实现计划（只读设计，供实现子代理执行）

- 日期：2026-12-20；角色：E-04 只读设计子代理；范围：本文档为唯一写入物，未触碰代码、其它文档、契约与设备。
- 基线：`w06-increment2.md`、`w07-increment1.md`、`w10-saf-increment.md`、`w09-increment2.md`、`contract-v1-freeze.md`、`engine-api.schema.json`、`internal/enginefacade/`、`internal/core/{scheduler,segmenter,persist}`。
- 硬约定：实现若发现与契约冲突，先停手并报告 LEAD，不擅自改 schema；契约变更须 LEAD 批准后同步 schema + 生成物（9 文件）+ contract-check/codegen --check + Kotlin 拷贝哈希（C-04）。

## 0. 总览、工时与关键路径

| 项 | 核心改动文件（行/函数） | 工时（人时） | 依赖 |
|---|---|---:|---|
| 1 时间戳跨会话 | `persist.go` TaskRow；`scheduler.go` Task/persist/restore/终态点；`facade.go` summaryLocked | 3.5 | 无 |
| 2 maxConcurrent 闸门 | `scheduler.go` 状态/队列/Start/endRun/Pause/Remove/新 SetMaxConcurrent；`facade.go` mapTaskState；`settings.go` patch | 5.0 | 1（同文件串行） |
| 3 connections 透传 | `scheduler.go` TaskOpts/Task/persist/runTask；`segmenter.go` Download；`facade.go/tasks.go/settings.go` | 3.5 | 1、2（同文件串行） |
| 4 defaultTargetRef | `settings.go` load/patch；`tasks.go`（默认路径既有）；可选 Android 设置页 | 2.5（+UI 2.5） | 无 |
| 5 conflict=ask | `tasks.go` 预检；可选 Android 新建页/仓库 | 2.0（+UI 1.0） | 无 |

- 引擎总工时 **16.5 人时**；含 Android UI **20.0 人时**。关键路径：SA 的项 2（scheduler 闸门）→ SB 的 facade 接线（项 1/2/3）→ 全量回归；两人并行墙钟约 **9–10 人时**（含 UI 约 11–12）。
- 拆分（并发上限 2）：**SA（scheduler 核心）**只动 `internal/core/scheduler/*`、`internal/core/segmenter/*`、`internal/core/persist/*` 及对应测试；**SB（facade/UI）**只动 `internal/enginefacade/*`（facade.go/tasks.go/settings.go 与测试）及 `mobile/android/**`（若 LEAD 批 UI）。Phase 1 并行：SA 做项 1/2/3 核心，SB 做项 4/5（及 UI）；Phase 2：SA 收尾核心测试，SB 对接口契约接 facade 的项 1/2/3 并跑全量回归。
- 预先冻结的跨包接口（SA 提供，SB 对接）：`scheduler.StateWaiting TaskState = "waiting"`；`func (s *Scheduler) TaskTimes(id string) (startedAt, completedAt *int64)`；`func (s *Scheduler) SetMaxConcurrent(n int)`；`func (s *Scheduler) SetDefaultConnections(n int)`；`TaskOpts.Connections int`；`persist.TaskRow{StartedAt, CompletedAt, Connections int64/int}`。

## 1. 时间戳跨会话

**【现状与证据】** facade 观察式：`facade.go:30-47`（taskTiming）、`:77-78`、`:386-393`（Start 重置/restoreIDs）、`:613`、`:688-731`（updateTimingLocked/clearCompletedForRetryLocked）、`:823-828`（summaryLocked 输出）；`w06-increment2.md:25-45` 记录仅内存、重启终态为 null。scheduler `Task.created/finished` 未导出（`scheduler.go:124,142,148-175`），`persist.TaskRow` 已有 `CreatedAt/UpdatedAt/FinishedAt`（`persist.go:64-66`），但 `finishedAt` 在 Pause 也会冻结（`scheduler.go:1111`），与 completedAt 语义不同。

**【契约边界】** `TaskSummary.startedAt/completedAt` 已冻结为 required+nullable EpochSec（`engine-api.schema.json:189-200`）；无需 schema/生成物变更。

**【建议实现】**
- `persist.go:54-104` TaskRow 增 `StartedAt int64 json:"started_at,omitempty"`、`CompletedAt int64 json:"completed_at,omitempty"`（单位 epoch 秒；快照 schemaVersion 保持，无迁移 pass；旧档缺键反序列化为 0 → facade 输出 null，下次 flush 自然写入新键）。
- `scheduler.go` Task 增 `startedAt, completedAt int64`（受 `s.mu` 保护）。辅助 `markStarted()`（仅 startedAt==0 时写 now.Unix）、`markCompleted()`（仅 completedAt==0 时写）、`clearCompleted()`。
- 打点：`markStarted` 放在进入 StateRunning 的 `runTask`（`:1242` 前）、`runBTTask`（`:661` 前）、`runHLSTask`（`scheduler_hls.go:63` 后，persist 前），并先于 `s.persist`。`markCompleted` 放在每个终态点 `finishAt` 处：`scheduler.go:672,720,1218,1299,1303`、`scheduler_hls.go:133,147`；`clearCompleted` 放进 `Task.resume()`（`:175`，由 `beginRun:1058` 调用）；Pause 只走 finishAt，不置 completedAt。
- `persist(t)`（`:824-851`）写两字段；`restore()`（`:451-497`）读回 0/非 0；新增 `TaskTimes(id)` 在 `s.mu` 下读并返回 `*int64`（0→nil）。
- facade：`summaryLocked:823-828` 改读 `e.sched.TaskTimes(t.ID)`；删除 `taskTiming/updateTimingLocked/clearCompletedForRetryLocked/taskTimes/restoreIDs` 及 `:613`、`:386-392` 相关维护（保留 `diffSummary` 对两字段比较）。`list/get/resync` 都经 `observeLocked → lastSnap`，天然同源一致。
- 语义：startedAt=首次进入 downloading 的 epoch 秒，暂停/恢复/重试保持原值、从未进入 running 则 null；completedAt=首次进入 completed/failed 的 epoch 秒，暂停不置位，离开终态（resume）清空，再次终态写新值；恢复后直接返回持久值（旧档为 null）；`pause` 命令造成的 frozen 时长仍走 `finishedAt`，与 completedAt 分离。

**【测试清单】** 既有 `increment2_test.go:209 TestTaskTimestampsLifecycle` 中注入 `e.now` 的精确时刻断言改为真实时钟区间断言（scheduler 用 time.Now）；新增 `TestTaskTimesRestart`（completed/failed/paused 重启后 startedAt/completedAt 与停前一致；paused 保留 startedAt、completedAt=null）、`TestTaskTimesLegacyRow`（手工写无新键 tasks.json → 两值 null，flush 后补键）、`TestTaskTimesRetryReset`（failed→resume 清 completedAt，新终态刷新）、get/list/resync 一致性断言。

**【工时】** 3.5 人时（SA 核心 2.0，SB facade+测试 1.5）。

**【风险/兼容/回滚】** 风险：并发读字段（用 `TaskTimes` 加锁化解）、旧测试时钟注入失效（同步改测试）。兼容：新增 JSON 键旧二进制忽略；旧档 null 符合契约？是（nullable 明确允许）。回滚：回退字段与 facade 读取即可，已写 JSON 多键无副作用。

**【并行切分】** SA：persist/scheduler/task 打点与 scheduler 测试（不触碰 facade.go）；SB：Phase 2 改 facade.go 与 facade 测试；两者以 `TaskTimes` 签名衔接。

## 2. maxConcurrent 真实闸门

**【现状与证据】** `scheduler.go:37-44` 无排队态；`:223` maxConc 仅 `:421` 赋值、全包无读取；`settings.go:266-272` 仅 ApplyLimits；`facade.go:733-750` mapTaskState 对未知态回落 failed；`events.go:234-250` 统计已认 TaskWaiting；`w06-increment2.md:100-106` 确认未消费。契约 `TaskState` 已含 `waiting`（schema `:79-83`），`QueueStats.waiting` 已冻结（`:206-210`）。

**【契约边界】** 不新增状态值/字段：内部新增调度器状态映射到既有 `waiting`，`task.add` 结果/`task.list`/`queue.stats` 全用既有 schema。

**【建议实现】**
- `scheduler.go`：新增 `StateWaiting TaskState = "waiting"`；Scheduler 增 `queue []string`（FIFO）、`running int`（已占运行槽数，含正在收尾的 goroutine）、`maxConc` 统一由 `s.mu` 保护；`effMaxConcLocked()` 对 ≤0 取 5。
- 把 `beginRun` 拆为 `beginRunLocked`（登录已有逻辑，不自行加锁）+ 原签名的包装。`Start(id)` 在 `s.mu` 下：not found 报错；StateDone 返回 nil（保持）；`t.cancel != nil` → `ErrAlreadyStarting`（保持）；`t.queued` → nil（幂等）；`running >= effMaxConcLocked()` → `t.State=StateWaiting; t.queued=true; queue=append(queue,id); persist; return nil`；否则走既有 HTTP/HLS/BT 分支起 goroutine。`AddURIOpts` 的 magnet 自动启动（`:596-612`）复用同一抢槽判定。
- 槽释放：`endRun`（`:1035-1041`）在 `t.runDone==runDone` 时清 cancel、`running--`，随后调用 `scheduleQueuedLocked()`：按 FIFO 取出首个仍在 `StateWaiting` 且存在的任务，`queued=false`，用 `beginRunLocked` 置 probing 并起对应 goroutine（按 t.Kind/magnet 分派），可连续补位到 running==上限。`Pause`（`:1090-1119`）：queued 任务直接移出队列并置 paused/finishAt；运行任务照旧清 cancel/置 paused，槽在 goroutine 退出（endRun）时释放并补位。`Remove`（`:1122-1155`）：queued 任务移出队列；运行任务 cancel 后由 endRun 补位；补位 helper 会跳过已删除 id。新增 `SetMaxConcurrent(n int)`：锁内更新；若新值 > running 调用 `scheduleQueuedLocked()`；降低时运行中任务继续（不抢占），后续只在 running<新上限时补位。
- `persist(t)` 照旧写 `State`；`restore()` 的 switch 将 `waiting` 落回 `StatePaused`（重启后不自动起，队列仅在内存）；`Shutdown` 取消 ctx，queued 保持 waiting 被持久化，重启后变 paused。
- facade：`mapTaskState` 增 `scheduler.StateWaiting → TaskWaiting`；`settings.go` `handleSettingsPatch` 在 `e.sched != nil` 时对 `maxConcurrent` 调 `sched.SetMaxConcurrent(cand.MaxConcurrent)`（保留 ApplyLimits）；`Start` 后 `NewWithCfg` 传入既有 `sv.MaxConcurrent` 不变。`task.add` 多 URL 逐任务过闸：前 N 个立即跑，其余 waiting，均返回 `{id,state,name?}`。

**【测试清单】** 新增 `scheduler_gate_test.go`（慢速 HTTP fixture + gate）：`New(dir,1)` 三任务 Start → 1 个 running/probing、2 个 StateWaiting；完成首个 → 自动补位；Pause 活动任务（等 goroutine 退出）→ 补位；Remove 活动任务 → 补位；`SetMaxConcurrent(3)` 立即补位全部，`SetMaxConcurrent(1)` 后旧活动继续、淘汰至 1 再补位；running 态二次 Start 返回 ErrAlreadyStarting、waiting 态二次 Start 幂等 nil；重启后 waiting→paused；HLS/BT 走同一闸门（至少一个 HLS/纯逻辑用例）。facade 新增 `TestMaxConcurrentGate`：settings.patch maxConcurrent=1 后 add 3 URL → list 中 1 downloading/2 waiting，`queue.stats.waiting==2`，pause 首个后补位，热更到 3 后全部 active；settings.changed 已含键。回归 `TestSettingsGetPatchPersistence`、`TestEventsResyncAndRetention`。

**【工时】** 5.0 人时（SA 4.0，SB facade/测试 1.0）。

**【风险/兼容/回滚】** 风险：锁内起 goroutine/重入死锁（统一用 `*Locked` 版本，scheduler 锁内不回调 facade；facade 持 e.mu 调 scheduler 的顺序不变）；Pause 后槽延至 goroutine 退出才释放（测试用等待上限）；持久化 waiting 的旧版本兼容（旧二进制 restore 默认 paused）。回滚：移除 StateWaiting 映射与 `SetMaxConcurrent` 调用即可，settings 文件不受影响。

**【并行切分】** SA 仅 scheduler（scheduler.go/新增 scheduler_gate_test.go）；SB 在 Phase 2 改 facade.go mapTaskState 与 settings.go patch、写 facade 测试。

## 3. per-task connections / connectionsPerTask

**【现状与证据】** `TaskOpts` 无连接字段（`scheduler.go:509-522`）；`runTask` 调 `segmenter.Download` 仅注入 limiter/pool/headers/connHub（`:1271-1291`）；segmenter 已有 `WithConnCeiling`（`limiter.go:51-56`）但 `Download` 将 >MaxConns(32) 回夹（`segmenter.go:37,479-482`），且初始 `live=InitialSegs(4)` 未按 ceiling 夹（`:488-508`，SpeedSample 分支才夹）；`AdaptiveMaxConns` 上限 32（`:211-222`）；`planning.go:17-18,59-65` 上限 `MaxRealConcurrency=MaxConns`；settings 默认 32（`settings.go:27`、schema `:251-255` 范围 1..64）；task 级 connections 校验后 E_UNSUPPORTED（`tasks.go:89-94`）；`w06-increment2.md:110-117`。

**【契约边界】** `TaskAddOptions.connections` 1..64 与 `settings.connectionsPerTask` 1..64 已冻结（schema `:251-255,295`）；无字段变更。有效连接数作用于 HTTP 分片链路；BT/HLS 引擎无连接数参数，接口接受但语义为不影响（在文档写明）。

**【建议实现】**
- segmenter：新增 `const MaxConfigurableConns = 64`（`MaxConns=32` 仍为默认值）。`segmenter.go:479-482` 改为 `cfgCeiling<=0 → MaxConns；>MaxConfigurableConns → MaxConfigurableConns`；在 `live` 计算后（含 SpeedSample 分支之后）加 `if live > cfgCeiling { live = cfgCeiling }`（修 1..3 上限失效）；`planning.go` 的 `PlanChunkSize`/`NewSegmentsWorkStealing` 夹取改 `MaxConfigurableConns`（`MaxRealConcurrency` 注释同步，值可保持 32 或新增常量；避免改 `AdaptiveMaxConns` 既有断言）。
- scheduler：`TaskOpts` 增 `Connections int`；`Task` 增 `Connections int`（0=跟随默认）；`addURIPlain`/`AddHLSOpts` 复制字段；`persist.TaskRow` 增 `Connections int json:"connections,omitempty"`，persist/restore 读写（旧档 0=跟随默认）。Scheduler 增 `defaultConns int` + `SetDefaultConnections(n int)`（锁内夹 1..64，0→32）。`runTask` 取 `conns := t.Connections; if conns<=0 { conns=s.defaultConnsLocked() }; clamp 1..64`；新分片规划 `NewSegmentsWorkStealing(probe.TotalSize, conns)`（续传时保留旧位图切片）；`Download` opts 追加 `segmenter.WithConnCeiling(conns)`。
- facade：`handleTaskAdd` 移除 `:93` 的 E_UNSUPPORTED，保留 1..64 校验，`TaskOpts{Connections: conns}`（nil→0）；`settings.go` `Start` 在 `NewWithCfg` 后调 `sched.SetDefaultConnections(sv.ConnectionsPerTask)`，`settings.patch` 调 `sched.SetDefaultConnections(cand.ConnectionsPerTask)`。热更语义：默认值改动影响之后新建/恢复运行的任务，正在运行的任务保持已建 worker 上限。
- 默认值：沿用 settings 现有默认 **32**（`InitialSegs=4` 只是起步在飞数，不是默认天花板）。

**【测试清单】** 既有 `segmenter_test.go:64 TestAdaptiveMaxConns` 与连接测试保持；新增 `TestConnCeilingHonored`（限速/闸门 HTTP 源，WithConnCeiling(2)/(1)/(64)：服务端峰值为 ≤N、最终文件字节/哈希正确；0/缺省=32；服务器无视 Range（返回 200）时仍正确）；新增 `TestDownloadConnectionsResume`（ceiling=2 下载中取消→位图续传→Range 206→最终一致）；scheduler/facade 新增 `TestConnectionsWiring`（settings=3 下无覆盖任务 ConnHub 峰值 ≤3；options.connections=1 覆盖峰值 ≤1；persist/restart 后任务覆盖值仍在；settings.patch 默认值后新建任务采用新默认；ConnHub.Latest 长度上限断言）；`TestUnsupportedAndValidationErrors` 删除 connections=8 的 E_UNSUPPORTED 例，增 0/65 → E_INVALID。

**【工时】** 3.5 人时（SA segmenter/scheduler 2.5，SB facade/测试 1.0）。

**【风险/兼容/回滚】** 风险：上限放宽到 64 增加瞬时连接/内存（conns/cstats 切片按 cfgCeiling 分配，64 规模可接受）；分片数随并发变化（×8，64→512 片，护栏 65536 内）；`PlanChunkSize` 上限改动影响桌面默认极端并发（仅显式传 >32 时生效）。兼容：新增字段 omitempty 旧二进制忽略；旧档 connections 缺失=跟随默认。回滚：把 `MaxConfigurableConns` 收紧回 32 并把 facade 恢复为拒收即回原语义，tasks.json 多键无影响。

**【并行切分】** SA 仅 segmenter/* 与 scheduler.go/persist.go；SB 在 Phase 2 改 tasks.go/settings.go 与 facade 测试；注意与项 2 共享 scheduler.go，必须 SA 内串行（项 2 先、项 3 后）。

## 4. settings.defaultTargetRef 非 private

**【现状与证据】** `settings.go:21-30` 默认 private；`:57-87` load 仅空值回填，无 targetRef 白名单校验；`:203-211` patch 只放行 private、其余 E_UNSUPPORTED；`tasks.go:122-131` task.add 省略 targetRef 取 settings 默认，非 private 且 hostOps==nil 返回 E_UNSUPPORTED；hostOps 由 `SetHostOps` 注册（`hostops.go:105-111`），open_write 走 `HostOps.OpenWrite`（`:30`）；SAF 目标语法 `saf:content://<auth>/tree/<id>`（`w10-saf-increment.md:31-33`，Android 侧 `SafTarget.parse` 校验）；`w07-increment1.md:79-80,214` 记录现状与后续；UI `EngineSettingsContent.kt:64,132,293-314` 只读卡片、`SettingsModels.kt:53-58 editable=false`、`w09-increment2.md:54` 记录只读。

**【契约边界】** `defaultTargetRef` 为非空 string（schema `:235-239,268`），`mediastore:downloads` 已作为示例（README `:185`）；schema 保持原样。SAF URI 是否入设置：允许字符串（格式校验收口到 `saf:content://…/tree/…`），持久授权由宿主 UID 持有（`takePersistableUriPermission`），引擎只存字符串，不存授权。

**【建议实现】**
- `settings.go` 新增 `validDefaultTargetRef(s string) bool`：接受 `private`、`mediastore:downloads`、`saf:content://.../tree/...`（基本格式：前缀 `saf:content://`、含 `/tree/`、无空白/控制字符；细粒度语法留给宿主 `SafTarget.parse`，失败由宿主错误码回传）。其它值在 patch 返回 `E_UNSUPPORTED`（detail 说明不支持的 targetRef）。
- `handleSettingsPatch` `defaultTargetRef` 分支：trim 后空串 → E_INVALID；格式非法 → E_UNSUPPORTED（或 E_INVALID，测试锁定其一：建议未知格式 E_UNSUPPORTED 以区分类型错误）；非 private 且 `e.hostOps==nil` → `E_UNSUPPORTED("host storage callbacks (xd_host_ops) not registered")`；通过则写入 cand。`loadSettings` 对既有值做同样格式校验（非法值返回 E_INVALID，空值回填 private），不在 load 阶段要求 hostOps。
- `tasks.go` 既有省略默认/显式覆盖/无 hostOps 报错逻辑保持（`:122-131`）；host 目标 OpenWrite 失败映射保持（宿主可回 E_UNSUPPORTED/E_STORAGE_PERMISSION/E_INVALID）。SAF 首任务 open_write 若授权缺失返回 E_STORAGE_PERMISSION；跨进程持久授权真机项仍 UNVERIFIED（H-04/W2 口径，不在本项测试内伪造）。
- UI（LEAD 裁定是否本轮）：`SettingsModels.kt` DEFAULT_TARGET_REF 改 `editable=true`；`EngineSettingsContent.kt` 把 `ReadOnlyTargetCard` 换成三选一单选/下拉（`private`、`mediastore:downloads`、以及当前值若为 `saf:` 则保留显示并可选）+ `SettingsViewModel.updateDefaultTargetRef` → `settings.patch`（rev 冲突沿用现有重拉逻辑）；4 语言 strings 更新并移除只读副文案。SAF 目录选择器（OpenDocumentTree）另立 W2 联动，本轮 UI 不新增系统选择器。

**【测试清单】** 既有 `TestSettingsGetPatchPersistence:583-586` 无 hostOps 时 mediastore → E_UNSUPPORTED 保持；新增：注册 fake HostOps 后 patch `mediastore:downloads` 成功、get 回显、settings.changed、重启后 load 保留；patch 未知 target（如 `foo:bar`）→ E_UNSUPPORTED；`saf:content://.../tree/...` 在 fake hostOps 下 patch 成功且 task.add 缺省走 OpenWrite(targetRef=该 saf, relPath=relDir/name)；省略 targetRef 时 task.add 走 settings 默认并调用 fake OpenWrite；显式 `options.targetRef="private"` 覆盖 settings 默认且不调 OpenWrite；预置 settings 默认 mediastore 而 hostOps=nil 时 task.add 返回 E_UNSUPPORTED；fake OpenWrite 返回 `E_STORAGE_PERMISSION` 时 task.add 原样透出。Android（若做 UI）：SettingsFormatTest 增可编辑标记断言、EngineJson 不变、Gradle 单测+assembleDebug 回归；真机 SAF 仍归 W2。

**【工时】** 2.5 人时引擎（含测试）；UI 2.5 人时（可选）。

**【风险/兼容/回滚】** 风险：宿主注册了 hostOps 但默认目标权限已失效 → 首个 task.add 明确失败（无静默回退 private，行为可预期）；patch 时 hostOps 已注册但未真正授权 SAF 时也会接受（授权错误延后到 OpenWrite）；load 校验可能让手工写入的未知默认值启动报错（按 E_INVALID 处理，可手改 settings.json 回滚）。回滚：恢复 patch 白名单 private 与 load 宽松校验；已持久化的非 private 值在旧逻辑下 task.add 走 hostOps 或 E_UNSUPPORTED。UI 改动独立，可单独回退。

**【并行切分】** SB 在 Phase 1 独占 settings.go/tasks.go（与 SA 文件无交集）；UI 文件在 `mobile/android` 内，和 SA 零交集，可同 Phase 1 由 SB 串行完成。

## 5. conflict=ask

**【现状与证据】** `tasks.go:83-88` task 级 ask 在参数校验直接 E_UNSUPPORTED；`:142-149` settings 级 ask 在私有预检返回 E_UNSUPPORTED；`:150-198` rename/overwrite/skip 预检（全部在 secrets 解析与 overwrite 删除 `:203-222` 之前）；`:239-266` host 目标跳过冲突策略直接 OpenWrite。`w06-increment2.md:73-88,172` 记录契约结论：`TaskAddResult` 仅有 `tasks[{id,state,name?}]`（schema `:317-334`、`types.go:107-115`），无“待确认”字段；D-05 响应 `result` 为开放对象（`engine-api.schema.json:765-787`、freeze D-05）但生成模型不承载未知字段；`E_CONFLICT` 已存在且 retryable=true（`errors.json:115-121`、README `:143`）。

**【契约边界】** 方案 A（推荐，零契约变更）：`task.add` 对命中冲突且策略 ask 返回既有 `E_CONFLICT`；`detail` 仅诊断文本（如 `E04_ASK rel_path=<relDir/name> reason=on_disk|in_use_by_task|duplicate_in_batch`），不新增字段/错误码。调用方/UI 依据自身已知的 `settings.conflict==ask`（settings.get）识别“需弹窗”，收到 E_CONFLICT 后弹三选一并带显式 `conflict=rename|overwrite|skip` 重提；detail 解析仅作可选增强。该方案保持 `TaskAddResult`、生成物、contract-check 39 项不变。方案 B（仅当 LEAD 要求结构化）：在 `TaskAddResult` 增可选 `conflicts:[{index?,relPath,reason}]`（tasks 仍必填、可为空），需 LEAD 批准并更新 schema、生成 9 文件、Kotlin 拷贝、contract-check 计数与 README/CHANGELOG，再改 Android `EngineJson` 解析；未获批准前维持方案 A。

**【建议实现（方案 A）】**
- 删除 `tasks.go:86-88` 的参数层 ask 拦截；删除 `:147-149` 的预检 ask 拦截。
- 在私有目标预检循环（`:150-198`）内：`policy=="ask"` 时仅判定 `onDisk || byTask || planned[key]`，命中即 `return nil, errConflict(...)`（带 `E04_ASK …` detail，第一个命中即返回；之前零写盘、零新建任务、零改名）；无冲突则按普通路径 `planned[key]=true` 继续。host 目标（`targetRef != private`）：若有效策略（opts.Conflict 或 settings.Conflict）为 `ask`，在 `OpenWrite` 前返回 `E_UNSUPPORTED("host target conflict=ask requires host-side conflict resolution")`（避免宿主 open_write 复用/覆盖同名条目的静默改写）；host 目标 rename/overwrite/skip 维持 W-07 现状。
- 显式 `conflict=rename/overwrite/skip` 行为保持；`skip` 命中仍返回 `E_CONFLICT`（无 `E04_ASK` 前缀）；overwrite 仍在预检通过后、secrets 解析后、建任务前删除旧文件（`:203-222`）。
- UI（可选，1.0 人时）：新建任务提交收到 E_CONFLICT 且当前设置的 conflict==ask（或本次提交 conflict==ask）时弹三选一：rename/overwrite → 以显式 conflict 重提；skip → 本地按跳过处理（不重提，或重提接受 E_CONFLICT 后提示已跳过，二选一写死在 UI 测试）；不自动重试、不默认选 overwrite。

**【测试清单】** 改既有 `facade_test.go:736`（task 级 ask 不再 E_UNSUPPORTED：改为无冲突时成功，冲突见新增用例）；`increment2_test.go:448 TestConflictPolicies` 调整：settings ask 命中已存在 → E_CONFLICT、任务总数不变、旧文件字节不变、无 `a (1).bin` 生成；task ask 覆盖 settings rename 同样返回 E_CONFLICT；ask 无冲突时正常建任务；多 URL 中后项冲突 → 整次 add E_CONFLICT、零任务零文件；host 目标 settings/task ask → E_UNSUPPORTED 且 fake OpenWrite 零调用（替换原 host success 断言）。新增 `TestConflictAskReSubmitFlow`：ask 首次 E_CONFLICT → 带 rename 重提成功生成 `a (1).bin` 且原文不变；带 overwrite 重提替换且无旧尾部；带 skip 重提 E_CONFLICT 且文件/任务不变；`settings.get` 确认默认值未变。契约回归：`node mobile/tools/contract-check.mjs`、`node mobile/tools/codegen/generate.mjs --check`（方案 A 应保持 39/9 输出）。

**【工时】** 2.0 人时引擎（含测试）；UI 1.0 人时（可选）。

**【风险/兼容/回滚】** 风险：调用方把任意 E_CONFLICT 当 ask（需 UI 用 settings.conflict/请求的 conflict 判定；settings rev 冲突也返回 E_CONFLICT）；host ask 从“可建任务”变为 E_UNSUPPORTED（有既有测试变更，需 LEAD 认可该语义：宁可显式失败也不静默覆盖/改名）；detail 文本非冻结契约，仅诊断。回滚：恢复参数层/预检的 ask E_UNSUPPORTED 两处即可；无持久化格式变化。

**【并行切分】** SB 在 Phase 1 独占 tasks.go 与 facade 冲突测试（与项 4 同文件，SB 内先项 4 后项 5 或按函数局部提交）；SA 文件零交集。UI 文件可选独立。

## 6. 统一测试门禁与交付顺序

1. 先跑 SA 单测：`CGO_ENABLED=0 go test -count=1 ./internal/core/scheduler/... ./internal/core/segmenter/... ./internal/core/persist/...`。
2. 合并后全量：`CGO_ENABLED=0 go test -count=1 ./internal/enginefacade/... ./internal/engineffi/... ./cmd/xdengine-adapter/...`、`go vet ./internal/... ./cmd/xdengine`（按既有 E-01 范围收窄到改动包）、`go build ./internal/enginefacade/... ./internal/engineffi/... ./cmd/xdengine`。
3. 契约：`node mobile/tools/contract-check.mjs`、`node mobile/tools/codegen/generate.mjs --check`（预期 39/9；若数字变化说明动了契约，立即停手报告 LEAD）。
4. 若做 Android UI：`gradlew.bat :app:testDebugUnitTest :app:assembleDebug --console=plain`（隔离副本/构建流程遵守项目规范），不做真机/adb/hdc。
5. 交付物：代码改动 + 新测试 + 更新 `w06-increment2.md` 未完成表（或另写增量说明），不得改动冻结 APK/清单/证据目录。

## 7. 需 LEAD 决策点

- D1 `conflict=ask` 采用方案 A（零契约变更，E_CONFLICT + UI 按已知策略弹窗）还是方案 B（TaskAddResult 增可选字段，需 LEAD 批准 schema/生成物/contract-check 全链）；本计划默认 A。
- D2 host 目标 `conflict=ask` 是否接受返回 E_UNSUPPORTED（改变既有 host ask 成功用例）；本计划建议接受，保证不静默覆盖/改名。
- D3 connections 上限 64 是否本轮真正放开（segmenter MaxConfigurableConns=64，默认 32），还是保持有效上限 32 并只做透传；本计划建议放开到 64 以匹配已冻结 schema/settings 范围。
- D4 本轮是否包含 Android 设置页 defaultTargetRef 可编辑（+2.5h）与新建页冲突三选一弹窗（+1.0h）；引擎侧 E-04 判据可在不含 UI 的情况下完成。

## 8. 自检

- 写入范围：仅本文档；未运行 git commit/push；未执行 adb/hdc；未触碰代码、契约、冻结件。
- 禁用词自检：按任务给定中英文词表对本文档全文做字面子串检索，0 命中（范围：本文件；维度：字面量匹配；命令与结果随回报附上）。
