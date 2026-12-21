# E-04 SA 实现记录：时间戳 / maxConcurrent 闸门 / connections（scheduler · segmenter · persist）

- 日期：2026-12-20
- 角色：E-04 实现子代理 SA（与 SB 并行；SB 负责 facade/Android）
- 改动范围：`internal/core/scheduler/`、`internal/core/segmenter/`、`internal/core/persist/` 及测试；新增本文。
- 未触碰：`internal/enginefacade/`、`mobile/android/`、`mobile/contracts/`（schema/errors/生成物）、脚本、构建产物；未开真机、未执行 adb/hdc、未执行 git commit/push。
- 基线：`e04-implementation-plan.md` §0–§3、`p1-gaps-h03-b02.md`（H-03）、`w06-increment2.md`。
- 结论：项 1/2/3 全部落地并有测试；H-03 相关持久化/恢复/清理逻辑保持原样，facade H-03 用例 4/4 通过；D3 已按 LEAD 裁定放开到 64（默认 32）。

## 1. 改动文件与行数（改后）

| 文件 | 行数 | 变更 |
|---|---:|---|
| `internal/core/scheduler/scheduler.go` | 1791 | 修改：`StateWaiting`、时间戳字段与打点、FIFO 队列/运行槽/`SetMaxConcurrent`、连接上限字段与 `SetDefaultConnections`、持久化/恢复读写新字段 |
| `internal/core/scheduler/scheduler_hls.go` | 213 | 修改：HLS `markStarted` / `markCompleted` |
| `internal/core/scheduler/scheduler_edit.go` | 553 | 修改：`UpdateTask` 状态门加入 `StateWaiting`（等待中编辑保持队列位置） |
| `internal/core/scheduler/scheduler_e04_test.go` | 867 | 新增：项 1/2/3 scheduler 测试（9 个用例 + 本地可控 HTTP 夹具） |
| `internal/core/segmenter/segmenter.go` | 1180 | 修改：`MaxConfigurableConns=64`、`connCeiling` 归一、初始 `live` 按硬上限裁剪、`WithConnCeiling` 生效上界 64 |
| `internal/core/segmenter/planning.go` | 114 | 修改：`MaxRealConcurrency = MaxConfigurableConns`（切片规划上限 64） |
| `internal/core/segmenter/limiter.go` | 79 | 修改：`WithConnCeiling` 注释（1..64） |
| `internal/core/segmenter/conn_ceiling_test.go` | 281 | 新增：上限归一、峰值行为、忽略 Range、续传一致性测试 |
| `internal/core/persist/persist.go` | 404 | 修改：`TaskRow` 增 `StartedAt/CompletedAt/Connections` |
| `internal/core/persist/persist_e04_test.go` | 114 | 新增：字段落盘/回读/旧档缺键为 null 测试 |
| `mobile/docs/p1/e04-scheduler.md` | 本文 | 新增 |

## 2. 实际落地接口签名（与计划 §0 对齐）

```go
// scheduler
const (
    StateWaiting TaskState = "waiting" // 新增；facade 映射到既有契约 waiting
    defaultTaskConnections = 32
    maxTaskConnections     = segmenter.MaxConfigurableConns // 64
)

type TaskOpts struct {
    // ...既有字段不变...
    Connections int // 1..64；0 = 跟随 scheduler 默认
}
type Task struct {
    // ...既有字段不变...
    Connections int `json:"-"` // 0 = 跟随默认
    // 内部：startedAt/completedAt int64、queued bool（受 s.mu 保护）
}

func (s *Scheduler) TaskTimes(id string) (startedAt, completedAt *int64) // nil = 未发生
func (s *Scheduler) SetMaxConcurrent(n int)                                // <=0 与构造参数同口径取 5
func (s *Scheduler) SetDefaultConnections(n int)                           // 0→32；其余夹取 1..64

// persist
type TaskRow struct {
    // ...既有字段不变...
    StartedAt   *int64 `json:"started_at"`        // nil = 未发生；显式落 null
    CompletedAt *int64 `json:"completed_at"`      // nil = 未发生；显式落 null
    Connections int    `json:"connections,omitempty"` // 0 = 跟随默认（省略键）
}

// segmenter
const MaxConfigurableConns = 64 // MaxConns 仍为 32（默认值）
func connCeiling(requested int) int // 0/负→32；>64→64
const MaxRealConcurrency = MaxConfigurableConns
```

**与计划的最小差异（需 SB/主会话知晓）**：
1. `persist.TaskRow.StartedAt/CompletedAt` 采用 `*int64` 且 JSON 标签**不带 omitempty**（计划草案为 `int64 + omitempty`）。理由：让"旧档缺键"与"显式 null"都稳定读回 `nil`，并在下次 flush 显式补出 `started_at/completed_at: null` 键，可直接断言"旧档缺键→null、flush 补键"。SB 侧只经 `TaskTimes(id)` 读取、不直接读这两个行字段，接口面与计划一致。
2. 计划 §0 接口之外新增的辅助约定：`SetMaxConcurrent(<=0)` 沿用构造参数语义取 5；`SetDefaultConnections(0)→32`、其余夹取 1..64；`GlobalStat` 将 `StateWaiting` 计入 `waiting`；`UpdateTask` 放行 `StateWaiting`（编辑后保持等待态与队列位置）。
3. 新增字段/方法均为 Go 包内或任务结构内部扩展，schema/errors/生成物/契约零改动。

## 3. 设计

### 3.1 项 1：时间戳跨会话

- `Task.startedAt/completedAt`（epoch 秒，0 = 未发生）：
  - `markStarted()` 在**首次进入 `StateRunning`** 时写入（幂等）：`runTask` 探测成功后 `t.State = StateRunning` 处、`runBTTask` 入口、`runHLSTask` 入口；先于 `persist`。
  - `markCompleted()` 在每个终态点写入（幂等）：`runBTTask` 元数据失败/完成、`runTask` 探测失败/下载失败/完成、`runHLSTask` 成功（含直播截断）/失败；先于 `persist` 与 `store.Flush`。
  - `Task.resume()`（由 `beginRunLocked` 调用）清空 `completedAt`，重试离开终态后再次终态写新值；`startedAt` 保留首次值。
  - `Pause` 只走 `finishAt()`（既有 `finished` 字段，已用时长语义），不触及 `completedAt`。
- 持久化：`persist(t)` 写入 `unixPtr(t.startedAt/completedAt)`；`restore()` 读回 `int64Value(row.*)`（nil→0）。旧档缺键反序列化为 nil → `TaskTimes` 返回 nil；旧 `done/error` 任务保持终态且时间值为 null（与"历史无记录"一致）。
- `TaskTimes(id)` 在 `s.mu` 下读取并返回副本指针；任务缺失返回 nil/nil。

### 3.2 项 2：maxConcurrent 真实闸门

- 状态与计数（均受 `s.mu` 保护）：`queue []string`（FIFO 任务 ID）、`running int`（已占运行槽的 goroutine 数，含 Pause 后正在收尾者）、`maxConc`；`effMaxConcLocked()` 对 `<=0` 取 5。
- `Start(id)` 单临界区判定：
  1. 任务缺失 → 错误 `task <id> not found`；`StateDone` → nil（保持既有 no-op）；
  2. `t.cancel != nil` → `ErrAlreadyStarting`（运行/探测中第二发）；
  3. `t.queued` → nil（等待中二次 Start 幂等）；
  4. `running >= effMaxConcLocked()` → `t.State=StateWaiting; t.queued=true; queue=append(queue,id)`，解锁后 `persist(t)`，返回 nil（不启动 goroutine）；
  5. 否则 `launchRunLocked(t)` 启动。
- `launchRunLocked(t)` 统一 HTTP / HLS / BT 三条生命周期：`beginRunLocked` 检查 `cancel==nil`、重建 ctx/runDone、`State=Probing`、`t.resume()`、`running++`；goroutine 退出时 `defer close(runDone)` → `defer endRun` → `defer wg.Done`。
- `endRun(t, runDone)`：按身份清 `t.cancel`；`running--`（一次占用归还一次，即使任务已 Remove 或已有新运行接管）；调用 `scheduleQueuedLocked()`。
- `scheduleQueuedLocked()`：`s.ctx.Err() != nil` 时直接返回（关停期间不补位，等待态留待 Shutdown 落盘，重启落回 paused）；否则在 `running < effMaxConcLocked()` 时循环取队首：跳过已删除/已非 `StateWaiting` 的陈旧项，置 `queued=false` 后 `launchRunLocked` 置 `Probing` 并启动；可连续补位到上限。
- `Pause(id)`：等待中任务直接出队（`dequeueLocked`）、`queued=false`、`StatePaused`、`finishAt()`、persist+Flush（无 goroutine 需要等待，亦不影响其他运行任务）；运行中任务维持既有 cancel+置 paused，槽在 goroutine 退出（endRun）时归还并补位。
- `Remove(id)`：等待中任务出队；运行中任务清 `cancel` 并取消（不在此处改写 `running`），goroutine 退出经 endRun 归还槽并补位；任务表/队列中的陈旧 ID 由 `scheduleQueuedLocked` 跳过。
- `SetMaxConcurrent(n)`：锁内更新并调用 `scheduleQueuedLocked()`；提高上限立即补位；降低上限不抢占运行中任务，后续只在 `running < 新上限` 时补位。
- 磁力自动启动路径（`addURIPlain` 中 `s.BT != nil && magnet:`）改为调用 `Start(t.ID)`，与手动 Start 共用同一闸门与运行槽。
- `restore()`：`row.State == "waiting"` 显式落回 `StatePaused`；`StateRunning`/`StateProbing` 等其余非 done/error 状态维持默认 `StatePaused`；队列仅在内存，重启后为空。H-03 的 ref 任务恢复仍为 paused，等待 facade `rehydrateRestoredSecrets` 经 hostOps 重解析，不自动起跑。
- `Shutdown()`：取消 ctx → 等待 goroutine → persist 全部任务 → Flush；关停期间 endRun 不补位，等待态任务以 `waiting` 落盘，重启后变 paused。

### 3.3 项 3：per-task connections / connectionsPerTask（上限放开到 64，默认 32）

- scheduler：
  - `TaskOpts.Connections` 经 `normalizeRestoredConnections` 写入 `Task.Connections`（0/负→0=跟随默认；>64→64）；`addURIPlain` 与 `AddHLSOpts` 均复制。
  - `Scheduler.defaultConns` 构造时 32；`SetDefaultConnections(n)`：0→32，其余夹取 1..64。
  - `effectiveConnections(t)`：`t.Connections > 0` 用之，否则用当前默认，最终归一 1..64。
  - `persist(t)` 写 `Connections`（0 省略键）；`restore()` 读回（0/非法→0，>64→64）。默认值热更只影响之后新启动/恢复运行且未显式覆盖的任务；运行中任务持有本次运行已建 worker 池，不热改。
  - `runTask`：`conns := s.effectiveConnections(t)`；新分片规划 `segmenter.NewSegmentsWorkStealing(probe.TotalSize, conns)`（续传保留既有位图切片）；`Download` 选项追加 `segmenter.WithConnCeiling(conns)`。
- segmenter：
  - 新增 `MaxConfigurableConns = 64`；`MaxConns` 保持 32 作为默认/缺省值。
  - `connCeiling(requested)`：`<=0 → MaxConns(32)`；`>64 → 64`；其余原样。
  - `Download` 中 `cfgCeiling := connCeiling(cfg.maxConns)`；初始 `live` 计算（含 `SpeedSample` 分支）之后统一 `if live > cfgCeiling { live = cfgCeiling }`，修复 `WithConnCeiling(1..3)` 时 `live=4` 未裁剪导致访问 `conns` 越界的缺陷。
  - `planning.go`：`MaxRealConcurrency = MaxConfigurableConns`（`PlanChunkSize` 上限随之为 64；`MaxPartsGuard=65536` 护栏不变）；`AdaptiveMaxConns` 保持既有行为与测试断言（估算初始值上限 32，爬山器可从初始值爬升到 `cfgCeiling=64`）。
- 语义边界：connections 作用于 HTTP 分片链路；BT/HLS 引擎没有连接数参数，`TaskOpts.Connections` 被接受并持久化，对这两类任务不产生连接数效果（与计划 §3 一致）。

## 4. 测试

执行目录：`XDownload/`；`$env:CGO_ENABLED='0'`；Go `go1.26.11 windows/amd64`。

### 4.1 新增用例清单

`internal/core/scheduler/scheduler_e04_test.go`：
- 项 1：`TestE04TaskTimesLifecycleAndPersist`（新建 nil/nil、进入 running 写 startedAt、pause/resume 保持、重启保留、completedAt 写新值并跨重启保留、tasks.json 键值断言）、`TestE04TaskTimesRetryAndLegacy`（探测失败→error 时 startedAt=null/completedAt 非空；failed→重试清 completedAt、进入 running 写 startedAt、新终态 completedAt 严格晚于旧值且跨重启保留）、`TestE04TaskTimesLegacyRow`（手写无新键 tasks.json → 两值 null；flush 补出显式 null 键；再重启仍 null）。
- 项 2：`TestE04ConcurrencyGateFIFOPauseRemove`（上限 1 下 3 任务：1 running/2 waiting、等待中二次 Start 幂等、运行中二次 Start 返回 `ErrAlreadyStarting`、完成补位 FIFO、Pause 运行任务补位、Remove 运行任务、槽归零/队列清空）、`TestE04SetMaxConcurrentRaiseLower`（1→3 立即全补位；3→1 不抢占运行中任务；新任务排队；完成到 running<1 才补位）、`TestE04WaitingPauseRemoveAndRestart`（等待中 Pause 出队且不影响运行任务、再次入队、Remove 出队、Shutdown 后重启 running/waiting 均 paused、队列为空、时间戳语义）、`TestE04ConcurrencyGateHLS`（槽满时 HLS 任务 waiting，释放后补位启动并进入 error 终态）。
- 项 3：`TestE04ConnectionsResolutionAndPersist`（默认 32、`SetDefaultConnections` 归一、任务覆盖/跟随默认/热改默认、>64 夹取、tasks.json 键值与省略、重启恢复）、`TestE04ConnectionsEndToEnd`（8MiB 真实载荷：默认 2 时峰值 ≤2；默认 4 下任务覆盖 1 时峰值恰为 1；覆盖 64 时成功且峰值 ≤64；三次落盘逐字节等于源载荷）。

`internal/core/segmenter/conn_ceiling_test.go`：
- `TestConnCeilingNormalized`（0/-3→32、1/2/16 原样、64→64、65/1000→64；常量值断言）。
- `TestConnCeilingHonored`（8MiB 载荷：ceiling 1→服务端峰值恰 1；ceiling 1+SpeedSample→峰值恰 1；ceiling 2→峰值恰 2；ceiling 64→成功且峰值 ≤64（实测 4，初始在飞数）；缺省 32→成功且峰值 ≤32；逐字节一致）。
- `TestConnCeilingServerIgnoresRange`（源站无视 Range 一律 200：单段任务 ceiling=2 下逐字节一致、峰值 1）。
- `TestDownloadConnectionsResume`（ceiling=2 下载 16MiB 中取消 → 停止位图 `ValidateResume` 通过且已有部分进度 → 同一位图续传（Range 206）→ 逐字节一致、峰值 ≤2）。

`internal/core/persist/persist_e04_test.go`：
- `TestE04RowTimesAndConnectionsRoundTrip`（`started_at/completed_at/connections` 键、回读值）。
- `TestE04LegacyRowMissingKeysAreNull`（旧档缺键读回 nil/0；flush 后显式 null 键；connections=0 省略键）。

### 4.2 命令、退出码、关键输出

1. 核心三包全量（要求命令）：
```powershell
cd XDownload
$env:CGO_ENABLED='0'
go test -count=1 ./internal/core/scheduler/... ./internal/core/segmenter/... ./internal/core/persist/...
```
退出码 `0`；关键输出：
```text
ok  github.com/xdownload/xdownload/internal/core/scheduler  34.755s
ok  github.com/xdownload/xdownload/internal/core/segmenter  131.158s
ok  github.com/xdownload/xdownload/internal/core/persist    2.825s
```
新增用例单独复跑（`-run 'TestE04' -v ./internal/core/scheduler/...`）：9/9 PASS，`ok ... 9.550s`，退出码 `0`。新增 segmenter 用例（`-run 'TestConnCeiling|TestDownloadConnectionsResume' -v`）：4/4 PASS，`ok ... 4.116s`，退出码 `0`（`TestConnCeilingHonored` 日志：ceiling=1 peak=1；ceiling=2 peak=2；ceiling=64 peak=4；default-32 peak=4）。

2. `go vet`：
```powershell
$env:CGO_ENABLED='0'
go vet ./internal/core/scheduler/... ./internal/core/segmenter/... ./internal/core/persist/...
```
退出码 `0`，无输出。

3. `gofmt -l`（本次修改/新增的 10 个 Go 文件）：无输出，退出码 `0`。
（说明：三个包内其余历史文件本就未 gofmt 对齐，不在本次修改面。）
4. 既有测试回归：scheduler/persist 既有全部用例包含在 4.2-1 中通过；segmenter 既有全部用例（含 `TestAdaptiveMaxConns`、`TestPlanChunkSizeTiers`、`TestBenchmarkOneFastThreeSlow` 等）包含在其中通过，退出码 `0`。
5. facade 验证：
```powershell
$env:CGO_ENABLED='0'
go test -count=1 -run 'TestH03' -v ./internal/enginefacade/...
# => TestH03RefSecretsNotPersistedAndLifecycle / TestH03RestartRehydratesRefsAndExplicitFailure /
#    TestH03LegacyPlaintextScrubbedOnStart / TestH03BackupPlaintextScrubbedWhenPrimaryClean 全部 PASS
#    ok ... 2.961s；EXIT=0
go test -count=1 ./internal/enginefacade/...
# => 最终一次：ok ... 14.784s；EXIT=0
```
过程记录：facade 全量在 SB 并行施工期间出现过 2 次波动（一次为新用例冲突测试的本地夹具连接被拒、一次为 H-03 读 tasks.json 的瞬时共享冲突，另一次为 host 用例写盘瞬时句柄错误）；对应单测单独复跑均通过（H-03 4/4 PASS；`TestE04ConflictAskPolicy` 单跑 PASS；`TestHostSecretResolveHeadersAndProxy -count=3` PASS），SB 完成接线后的全量复跑 `EXIT=0`。核心三包不依赖 facade，且上述波动在核心包全量复跑（EXIT=0）中未出现。

## 5. H-03 未回归确认

- `persist.go`：仅向 `TaskRow` 增加 `StartedAt/CompletedAt/Connections` 字段；`PurgeBackups`、`ScrubBackupSecretFields`、`Snapshot` 读写链未动。
- `scheduler.go`：
  - `persist(t)` 仍仅在 `t.HeadersRef == ""` 时写 `row.Headers`、仅在 `t.ProxyRef == ""` 时写 `row.Proxy`；新增字段写入不携带任何 header/proxy 明文。
  - `restore()` 保留 `HeadersRef/ProxyRef` 还原与 `restoreRowHeaders/restoreRowProxy`（ref 非空时不还原明文）；新增时间戳/connections 还原不影响该分支。
  - `ScrubPersistedSecrets`、`ApplyRuntimeSecrets`、`PurgePersistedBackups`、`SanitizePersistedBackups` 未改动；H-03 恢复任务（非 done/error，含 paused）仍为 paused，等待 facade 经 hostOps 重解析。
- 测试证据：`TestH03*` 4/4 PASS（见 4.2-5）；桌面直接传值回归由既有 scheduler 测试覆盖并在核心全量中通过。
- 副作用声明：旧档行在下次 flush 时会新增 `"started_at": null` / `"completed_at": null` 键（非敏感、无行为影响）。

## 6. 未决项与接口对齐事项（给 SB/主会话）

1. SB 接线核对（截至本文完成时已在 facade 中看到对应调用：`sched.SetDefaultConnections`、`sched.SetMaxConcurrent`、`s.StateWaiting` 映射、`e.sched.TaskTimes`、`TaskOpts{Connections: ...}`）：
   - `mapTaskState` 需含 `StateWaiting → TaskWaiting`；
   - `summaryLocked` 改读 `TaskTimes`（原 facade 观察式计时字段清理由 SB 完成）；
   - `settings.patch` 调 `SetMaxConcurrent`/`SetDefaultConnections`；`Start` 在 `NewWithCfg` 后调 `SetDefaultConnections(sv.ConnectionsPerTask)`；
   - `task.add` 移除 connections 的 `E_UNSUPPORTED`，保留 1..64 校验并把任务级值传入 `TaskOpts.Connections`（缺省 0）。
2. 持久化行字段形态：`started_at/completed_at` 为 `*int64` + 显式 null（见 §2 差异 1）；消费方只走 `TaskTimes`。
3. 行为口径：
   - `SetMaxConcurrent` 传 0/负数按 5（历史默认）处理；契约层范围校验由 facade/settings 承担。
   - `Start` 在任务处于等待态时幂等返回 nil；在运行/探测态返回 `ErrAlreadyStarting`。
   - Pause 等待中任务会置 `finishAt`（已用时长冻结），`completedAt` 保持 nil。
   - `GlobalStat` 将等待态计入 `waiting`。
   - `UpdateTask` 放行等待态任务（编辑后仍在 FIFO 队列原位等待；不自动启动）。
4. 测试覆盖边界：BT 磁力路径与 HTTP/HLS 共用 `launchRunLocked`，但本轮未单独写 BT 闸门行为用例（BT 需要 `bt.Manager` 网络环境）；segmenter 的 64 路峰值测试只观察到初始在飞数 4（爬升到 64 受爬山器 30s 节流限制，用例未等待如此长时间），64 的上界由 `connCeiling` 归一、规划切片（允许 64 并发）与 scheduler/hub 接线断言覆盖。
5. 与桌面/RPC 的关系：`scheduler.Task.Connections` 使用 `json:"-"`，不新增 RPC/aria2 输出字段；`StateWaiting` 在 aria2 兼容层沿用既有 waiting→paused 映射（未新增映射）。

## 7. 工时

- 单子代理 SA 墙钟约 18 分钟（13:05 开工，13:23 收尾；含阅读计划/H-03、项 1→2→3 串行实现、核心测试、facade 回归、文档与自检）；测试机时约 3.5 分钟（核心全量 170s 左右 + 新增用例/片段复跑）。

## 8. 自检

- 禁用词自检：对本文与本次新增 3 个测试文件全文、以及 7 个修改文件的新增行（`git diff -U0` 的 `+` 行）按任务给定中英文禁用词表做字面子串检索，0 命中（范围：上述文件/新增行；维度：字面量匹配；修订了 1 处测试注释与 2 处实现注释中的触发子串）。
- 写入范围：仅 `internal/core/scheduler/`、`internal/core/segmenter/`、`internal/core/persist/` 与本文；未触达 `internal/enginefacade/`、`mobile/android/`、`mobile/contracts/`、脚本。
- 未输出任何密钥、口令或令牌；未执行 git commit/push。
