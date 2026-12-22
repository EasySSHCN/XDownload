# W-06 最小契约集 · 第一增量（enginefacade / engineffi / cmd/xdengine）

- 日期：2026-12-20
- 角色：引擎子代理（W-06 第一增量）
- 基线：`docs/手机端重构-P0裁定记录-20261220.md`（Android GO，P1 启动 W-05→W-06→W-07→W-09→W-10）、主方案 v1.1 §4/§5、`mobile/contracts/engine-api.schema.json`（815 行，v1 draft）、`mobile/contracts/README.md`、`mobile/docs/p0/p0-report.md`
- 范围：现有 Go 仓库内新增 `internal/enginefacade`、`internal/engineffi`、`cmd/xdengine`；**未改** Android/Harmony 壳、桌面入口、`mobile/spike/`、`releases/`；未接真机/模拟器；未启动 HTTP RPC/托盘/自升级/WebUI；已用 `gofmt`；`go.mod` 未变（沿用 `github.com/xdownload/xdownload`，内部包放仓库 `internal/`）。

---

## 1. 文件清单（行数）

| 文件 | 行数 | 职责 |
|---|---:|---|
| `internal/enginefacade/errors.go` | 59 | 15 个契约错误码常量、`Error{code,retryable,detail?}`、默认 retryable（对齐 `errors.json`） |
| `internal/enginefacade/types.go` | 181 | 领域模型与 wire 结构：TaskSummary / QueueStats / SettingsValues / 结果结构 / 事件载荷 |
| `internal/enginefacade/settings.go` | 252 | settings 文件（`<dataDir>/db/settings.json`）、默认值/校验、`settings.get/patch`、bps→KB/s 换算 |
| `internal/enginefacade/tasks.go` | 384 | `task.add/list/get/action` 参数校验与调度器接线 |
| `internal/enginefacade/events.go` | 233 | `seq`/`rev`/事件队列与单事件线程、保留窗口、`events.resync`、`queue.stats` 计算 |
| `internal/enginefacade/facade.go` | 622 | `Options`/`Engine`、`New`、`engine.info/start/stop`、`Call` 路由、scheduler 桥接、`observeLocked` diff、`Destroy` |
| `internal/enginefacade/facade_test.go` | 739 | 6 个单测：生命周期/事件 seq、任务全链路（本地 httptest 128KiB 下载）、分页排序、设置持久化、resync/保留窗口、错误与占位 |
| `internal/engineffi/engineffi.go` | 232 | 句柄表、`Create/Call/Subscribe/Unsubscribe/Destroy`、JSON 信封、64KB 上限、并发读写锁 |
| `internal/engineffi/engineffi_test.go` | 283 | 4 个单测：ABI/配置、信封与 64KB、订阅/退订、并发调用 |
| `cmd/xdengine/main.go` | 109 | cgo `//export xd_abi_version/xd_create/xd_call/xd_subscribe/xd_unsubscribe/xd_destroy/xd_free`，回调经 C 函数指针 |
| `cmd/xdengine/main_nocgo.go` | 14 | `//go:build !cgo` 宿主侧构建桩（`CGO_ENABLED=0` 时 `go build ./cmd/xdengine` 可过） |
| `cmd/xdengine/xd_engine.h` | 39 | C ABI v1 本增量子集头文件（供后续 JNI/NAPI 垫片引用） |
| `mobile/docs/p1/w06-increment1.md` | 本文 | 范围/未实现/TODO/字段对应/参数化点/接入说明/测试证据 |

新增代码合计（不含本文）：**3147 行**（含测试 1022 行）。

---

## 2. 实现的方法清单（`xd_call` → `enginefacade.Call`）

| 方法 | 状态 | 接线与语义 |
|---|---|---|
| `engine.info` | 已实现 | `version`（默认 `2.0.0-p1-w06`，可由 `Options.Version` 覆盖）、`abi=1`、`caps`、`sessionSeq`（初值 1；每次 `engine.stop` 后再次 `engine.start` 递增 1）、`contractVersion=1`、`minClientVersion=1` |
| `engine.start` | 已实现 | 幂等（running/starting 时直接返回 `{state:"running"}`）；参数 `dataDir/workDir/logLevel/flags`；`scheduler.NewWithCfg(dataDir, maxConcurrent, nil, "")` 建在 `<dataDir>/db`；`DirOverride=workDir`；`ApplyLimits(bpsToKB(globalLimitBps),0)`；每次成功进入新会话 `sessionSeq++`、`seq` 归 1、事件日志与任务快照重建 |
| `engine.stop` | 已实现 | 幂等；发出 `stopping`→`stopped`；停 tick → `scheduler.Shutdown()`（现有实现固定落盘）→ 清 `sched`。`flush=false` 参数已解析但现有 Shutdown 无拆分入口（见 §8 TODO） |
| `task.add` | 已实现 | `urls` 每项各建一个任务（非镜像）；仅 `http(s)`；`scheduler.AddURI([]string{url}, dir, fileName)` + `Start` 或 `Pause`（`startPaused`）；`relDir` 校验后拼到 `workDir` 下；`fileName` 校验；成功即 `observe` 并返回 `{tasks:[{id,state,name?}]}` |
| `task.list` | 已实现 | `filter`（all/active/waiting/paused/completed/failed；active=connecting/downloading/verifying）、`sort`（createdAt/name/state/completedBytes/speedBps，desc）、`cursor`（不透明串 `o:<offset>`）、`limit`（缺省 50，1..200）；返回 `items/total/rev/nextCursor`（末页 `nextCursor:null`） |
| `task.get` | 已实现 | `id` 必填；`include` 可空/可省略，元素按契约枚举校验后忽略——本增量按 `contracts/README.md §6` 只返回 `TaskSummary` 核心字段（P4 详情字段见 §8） |
| `task.action` | 已实现 | `pause/resume/remove`；逐 id 返回 `{id,ok,error?}`；`pause` 对 paused 幂等、对 completed/failed 返回 `E_STATE`；`resume` 对 running/connecting/verifying 幂等、对 completed 返回 `E_STATE`、对 paused/failed 调 `scheduler.Start`；`remove` 调 `scheduler.Remove`（文件保留）；`deleteFiles=true` 返回 `E_UNSUPPORTED`（待 W-07 宿主 `delete_entry`） |
| `settings.get` | 已实现 | 返回 `{rev, values}`（6 个最小键）；`group` 仅接受省略/null/空串/`all`，其它非空值返回 `E_UNSUPPORTED` |
| `settings.patch` | 已实现 | `rev` 必填且必须等于当前 `settingsRev`（否则 `E_CONFLICT`）；`patch` 至少 1 键；逐键校验类型/范围/枚举；成功先原子写 `<dataDir>/db/settings.json` 再更新内存、`rev+1`、广播 `settings.changed{rev,changed}`（键名排序）；`globalLimitBps` 立即 `scheduler.ApplyLimits` |
| `queue.stats` | 已实现 | 由最新任务快照汇总：`active/speedBps`（connecting+downloading+verifying）、`paused`、`waiting`（现有调度器无 waiting 态，恒 0）、`sessionDown`（本会话各任务 completedBytes 增量累计）、`sessionUp=0` |
| `events.resync` | 已实现 | 参数 `sinceSeq?`/`cursor?`；返回 `{sessionSeq, seq, tasks[], stats, settingsRev, reset}`；`sinceSeq` 省略/null → `reset=true`；`sinceSeq==seq` → `reset=false`；`sinceSeq<seq` 且事件日志覆盖 `sinceSeq+1` 起 → `reset=false`，否则 `reset=true`；`sinceSeq>seq` → `reset=true`；`cursor` 非空返回 `E_UNSUPPORTED` |

**未实现/别名**：`events.subscribe` 是 P4 JSON 方法（P1 订阅走 C ABI `xd_subscribe`/`xd_unsubscribe`）；本增量 C ABI 订阅经 `internal/engineffi.Subscribe` + `enginefacade.Subscribe` 实现。`engine.cancel`/`diag.info`/`task.update`/`task.selectFiles`/`task.reorder`/`task.action.retry` 未加入路由（未知方法返回 `E_INVALID`，`detail` 带 `unknown method: ...`）。

### 2.1 字段对应（TaskSummary ↔ 现有 `scheduler.Task`）

| 契约字段 | 来源 | 说明 |
|---|---|---|
| `id` | `Task.ID` | 调度器既有 gid |
| `rev` | facade 维护 | 会话内首次出现为 1；任意可见字段变化 +1；`task.upsert.changed` 由逐字段 diff 得出 |
| `kind` | `Task.Kind` + `URIs[0]` | `Kind==hls`→`hls`；`magnet:`→`magnet`；`ftp(s)://`→`ftp`；其余 `http` |
| `state` | `Task.State` 映射 | probing→connecting、running→downloading、merging→verifying、paused→paused、error→failed、done→completed |
| `name` | `Task.Out` | 空时回落为 `id`（满足非空约束） |
| `totalBytes` | `Task.Total` | `<=0` → `null`（未探测/未知） |
| `completedBytes` | `Task.Done` | 负数钳到 0 |
| `speedBps` | `Task.Speed` | 负数钳到 0 |
| `etaSec` | 计算 | 仅 downloading 且 total 已知、speed>0 时 `(total-done)/speed`；其余 `null` |
| `connections` | `Task.ConnHub().Latest()` 长度 | 无 hub 为 0 |
| `targetRef` | 常量 `private` | 本增量仅私有目录；其它存储目标的设置/参数返回 `E_UNSUPPORTED` |
| `relPath` | `Task.Dir` 相对 `workDir` + `Task.Out` | 不在 `workDir` 下时回落 `Task.Out`；统一 `/` |
| `error` | `Task.ErrMsg`（仅 failed） | `{code:"E_INTERNAL",retryable:true,detail:ErrMsg}`；非 failed 为 `null` |
| `createdAt` | `Task.Created().Unix()` | epoch 秒 |
| `startedAt` / `completedAt` | `null`（占位） | 现有 scheduler 未公开 started/finished 时间（见 §8 TODO） |

### 2.2 设置键 ↔ 接线

| 键 | 默认 | 校验 | 本增量生效方式 |
|---|---|---|---|
| `defaultTargetRef` | `private` | 非空；非 `private` 返回 `E_UNSUPPORTED` | 只返回/保存；任务实际 `targetRef` 固定 `private`（宿主存储回调待 W-07） |
| `defaultRelDir` | `""` | 相对路径、禁 `..`、统一 `/` | 保存；`task.add` 未传 `relDir` 时仍落 `workDir` 根（接入默认目录为 TODO，见 §8） |
| `conflict` | `rename` | `ask/overwrite/rename/skip` | 保存并回显；现有 scheduler 的 `AddURI` 无冲突策略参数，冲突策略在调度器层未接线（TODO） |
| `maxConcurrent` | `5` | 1..16 | 下次 `engine.start` 构造 scheduler 时传入（`maxConc` 在现有 scheduler 内仅存字段，运行期热更未接线） |
| `connectionsPerTask` | `32` | 1..64 | 仅保存/回显；现有 segmenter 连接上限为固定值（P4 TODO） |
| `globalLimitBps` | `0` | ≥0 | 立即 `scheduler.ApplyLimits(bpsToKB(v),0)`；scheduler 单位为 KB/s，向上取整（<1KB/s 的差异见文档口径） |

---

## 3. 事件模型实现

- 信封：`{v:1, seq, ts, type, data}`，`coalesced` 省略（缺省 false，本增量未产生合并标记为 true 的事件）。
- `seq`：**会话内**全局严格 +1，从 1 起；事件在进入队列/日志时分配 seq；被丢弃的进度事件不占 seq，因而交付序列保持连续。**每次 `engine.stop` 后重新 `engine.start` 开始新会话：`sessionSeq+1`、`seq` 重新从 1 起**（宿主据 `engine.info`/`events.resync` 的 `sessionSeq` 识别）。
- `ts`：Unix epoch 秒。
- `rev`：每任务在 facade 内从 1 起（新会话重建），仅在该任务被 emit 的 `task.upsert` 时按 diff 递增；`changed[]` 为非空去重字段名（`id/kind/state/name/totalBytes/completedBytes/speedBps/etaSec/connections/targetRef/relPath/error/createdAt/startedAt/completedAt`，不含派生字段 `rev`）。
- 事件类型：
  - `engine.state`：`starting`→`running`（start）、`stopping`→`stopped`（stop）；`degraded` 未产生（现有 persist 降级状态未转事件，TODO）。
  - `task.upsert`：新任务首次快照（changed=全部核心字段）；状态类字段变化在 **500ms 巡检**或 **task.* / queue.stats / events.resync 调用时立即** emit；纯进度变化在 **1Hz** 强制 tick emit。进度类 `task.upsert`（无 state/error 变化）可丢。
  - `task.notify`：任务状态由其它态转为 `completed`/`failed` 时 emit `{id, kind:"completed"|"failed"}`（`code` 省略）。
  - `task.removed`：巡检/动作发现任务从 scheduler 消失时 emit `{id}`。
  - `settings.changed`：运行中 `settings.patch` 成功时 emit `{rev, changed[]}`（排序）；停止态 patch 只落盘不 emit。
  - `queue.stats`：1Hz tick，仅当 `active>0 || waiting>0` 时 emit（暂停/空闲不刷 stats，符合“活动时 1 Hz”）；数据含 `sessionDown/sessionUp`。
  - `engine.warning`：仅事件 marshal 失败时以 `W_EVENT_MARSHAL` 兜底；磁盘将满/授权失效等告警源未接线（TODO）。
- 背压：单事件线程（`dispatchLoop`）串行投递；`pending` 软上限 256、硬上限 4096；软上限达到时丢弃 `queue.stats`/纯进度 `task.upsert`（不占 seq），状态类继续入队；硬上限后新事件也丢弃并计数（内部 `evDropped`）。回调内 panic 由 `safeInvoke` 捕获，不终止事件线程。
- 日志保留：最近 **1000 条**且 **5 分钟**，任一上限先到即从队首裁剪（`retentionEvents=1000`、`retentionAge=5m`，测试可缩短）。
- 订阅：`enginefacade.Subscribe(cb)` 返回 ticket；`xd_subscribe` 用 C 函数指针 + `userdata` 经闭包适配；回调在单事件线程、按 seq 顺序串行调用；回调内同步再入引擎会等待锁（宿主侧约定只投递、不阻塞、不同步回调引擎，见头文件注释）。

---

## 4. C ABI（`cmd/xdengine` + `internal/engineffi`）

头文件：`cmd/xdengine/xd_engine.h`（本增量子集）；符号表已用 NDK `llvm-nm -D --defined-only` 验证 7 个 `xd_*` 导出。

| 符号 | 签名要点 | 返回/语义 |
|---|---|---|
| `xd_abi_version` | `uint32_t xd_abi_version(void)` | 当前返回 `1` |
| `xd_create` | `xd_handle xd_create(const char* config_json)` | `config_json` 可为 NULL/空；JSON 对象字段 `dataDir/workDir/logLevel`；非法 JSON/非对象/非法 `logLevel`/`enginefacade.New` 错误 → 返回 0 |
| `xd_call` | `int32_t xd_call(h, method, params_json, char** out_json, char** err_json)` | **rc==0**：调用已执行；成功写 `*out_json = {"v":1,"ok":true,"result":{...}}`；业务错误（`E_INVALID/E_NOT_FOUND/E_STATE` 等）写 `*err_json = {"v":1,"ok":false,"error":{code,retryable,detail?}}`。**rc<0**：协议/句柄错误（`h==0` → `-1`+`E_STATE`；未知句柄 `-1`+`E_STATE`；空 method `-2`+`E_INVALID`；句柄已销毁 `-1`+`E_STATE`），`*err_json` 仍给合法错误信封。`params_json` 为空/NULL/`null` 视为 `{}`；非对象 → `E_INVALID`（rc=0）。结果指针由调用方 `xd_free` 释放 |
| `xd_subscribe` | `int32_t xd_subscribe(h, xd_event_cb cb, void* userdata, uint64_t* out_ticket)` | 成功 0 且写 ticket；`cb==NULL` → `-2`；未知/已关闭句柄 → `-1`。事件字符串为临时 `C.CString`，仅回调期间有效，回调返回后由包装层释放；`userdata` 原样回传 |
| `xd_unsubscribe` | `int32_t xd_unsubscribe(h, ticket)` | 未知 ticket 幂等返回 0；未知句柄 `-1` |
| `xd_destroy` | `void xd_destroy(h)` | 先 `engine.stop`（含 scheduler Shutdown 落盘）→ 等待事件线程排空待发事件（当前订阅者仍可收到 `stopping/stopped`）→ 清订阅 → 释放句柄；幂等 |
| `xd_free` | `void xd_free(void* p)` | `free`；NULL 安全 |

- 信封版本 `v=1`（`internal/engineffi.ContractVersion` 与 `enginefacade.ContractVersion` 均为 1）。
- `xd_call` 路由方法：见 §2；`params_json` 为契约方法 params 对象（`xd_call` 不在 JSON 内再包 Request 信封）。
- 句柄表：`handleEntry` 带 `sync.RWMutex`；`Call/Subscribe/Unsubscribe` 持读锁，`Destroy` 持写锁并置 `closed`，并发调用安全（`TestConcurrentCalls` 8 goroutine×10 轮）。
- 回调路径（C）：Go 事件线程 → `enginefacade.safeInvoke` → `engineffi` 订阅闭包 → `cmd/xdengine` 闭包 `C.CString(event)` → `C.xd_invoke_cb(cb, userdata, cstr)` → `C.free`。C 回调内不得再同步调用 `xd_call`。

### 4.1 参数上限 / 超时 / 取消（本增量口径）

| 项 | 本增量实现 | 备注 |
|---|---|---|
| 请求/响应 64 KB | `engineffi.Call` 校验：`paramsJSON` 长度 >65536 → `E_PAYLOAD_TOO_LARGE`；成功信封序列化后 >65536 → 改返回 `E_PAYLOAD_TOO_LARGE` 错误信封 | 宿主桥接层发送前仍需做同样 64KB 校验（双保险，属 W-07/宿主）；`task.list` 超限时调用方应调小 `limit`/filter |
| 事件队列 | 软 256 / 硬 4096（§3） | 可丢类为 `queue.stats` 与纯进度 `task.upsert`；状态类不丢 |
| 超时 | **未在 C ABI 暴露 `timeoutMs`**；`xd_call` 同步执行（启动/停止外均为内存/短操作）；`engine.stop`/`xd_destroy` 可能等待现有 `scheduler.Shutdown` 最长 10s | TODO：C ABI 以 worker goroutine + 计时器实现 `timeoutMs`（缺省 5000、上限 30000）并返回 `E_TIMEOUT`；当前若宿主需要时限，应在自身线程/超时框架内包一层调用 |
| 取消 | JSON 方法 `engine.cancel` 未实现（P4，未知方法返回 `E_INVALID`）；任务级取消走 `task.action {action:"remove"|"pause"}` | TODO：P4 接入请求 `id`/`requestId` 关联与 `E_CANCELLED` |
| 重入 | C 回调内再调 `xd_call` 未加检测（可能阻塞在 engine 锁，不返 `E_REENTRANT`） | TODO：宿主侧禁止；P4 增加线程局部重入检测与 `E_REENTRANT` 计数 |

---

## 5. 数据目录 / 路径参数化点

| 项 | 来源/路径 | 说明 |
|---|---|---|
| `dataDir` | `Options.DataDir`；`xd_create` config `dataDir`；或 `engine.start.params.dataDir`（停止态覆盖） | 必需（创建时未给则 `engine.start` 必须给，否则 `E_INVALID`）；无桌面 `APPDATA`/portable 路径逻辑 |
| `workDir` | `Options.WorkDir`；config `workDir`；`engine.start.params.workDir` | 缺省 `<dataDir>/work`；赋给 `scheduler.DirOverride`，作为未显式 `relDir` 任务的默认目录/暂存根 |
| 任务库 | `<dataDir>/db/tasks.json`（现有 `persist.Open(filepath.Join(dataDir,"db"))`，含 bak1..bakN 轮转） | 直接复用现有 persist 实现，未改其格式 |
| 设置库 | `<dataDir>/db/settings.json` | 新增；`{schemaVersion:1, rev, values}`；原子写（`.tmp`→rename）；读取时做范围校验 |
| 下载落点 | `<workDir>/<relDir>/<fileName>` | `task.add` 的 `relDir` 校验（禁绝对路径/`..`/NUL，统一 `/`），`fileName` 禁分隔符/`..`；`TaskSummary.relPath` 相对 `workDir` |
| 日志 | 未落盘（`logLevel` 仅接受校验，未接日志 sink） | TODO：`<dataDir>/logs/engine.log` 滚动 4×1MB 待接（不启桌面日志路径） |
| 启用的子系统 | 仅 `internal/core/scheduler`（经 `NewWithCfg`）+ `persist`（scheduler 内部） | **未导入/未启动** `internal/rpc`、WebUI、托盘、自升级、yt-dlp、webhook（scheduler.Notifier 保持 nil）、exec 类能力；未 `net.Listen` |

---

## 6. 移动端能力位与关闭项

- `engine.info.caps` 当前返回：`http`、`task.add/list/get/action`、`settings.get/patch`、`queue.stats`、`events.resync`、`events.subscribe`、`storage:private`。
- 关闭/未启用（caps 中不出现）：`exec`、`yt-dlp`、`webhook`、`update`、`rpc-server`、托盘/WebUI/自升级；本增量代码路径不 import 这些子系统，`engine.start` 也不会启动 HTTP 监听（无 `net.Listen` 调用）。
- 移动端 P1 范围约束：`task.add` 仅 `http(s)`；显式 `kind=ftp/hls/bt/magnet` 返回 `E_UNSUPPORTED`（`kind` 省略时仅按 http(s) 校验，未知 scheme 同样 `E_UNSUPPORTED`）。`settings` 的 `defaultTargetRef` 仅 `private`；非私有存储目标/密钥引用/删除文件等返回 `E_UNSUPPORTED`（待 W-07 宿主回调）。

---

## 7. 后续接 Android JNI / 宿主回调

1. **构建 c-shared（已验证编译链）**：NDK r27c，`GOOS=android GOARCH=arm64 CGO_ENABLED=1`，`CC=aarch64-linux-android24-clang.cmd`，`CXX=aarch64-linux-android24-clang++.cmd`，`go build -buildmode=c-shared -trimpath -ldflags '-s -w -checklinkname=0' -o <out>/libxdengine.so ./cmd/xdengine`。
   - `-checklinkname=0` 是 Android 构建必需：传递依赖 `github.com/wlynxg/anet v0.0.5` 的 `interface_android.go` 使用 `//go:linkname zoneCache net.zoneCache`，Go 1.26 链接器默认报错；桌面构建不编译该文件，故桌面行为未受影响。
   - 产物仅在 `%TEMP%\xd-w06-cshared\` 用于验证，未入仓库/releases；SHA-256 `58FDB4EE6000D0C879329479D82900BEF8BAB3DC3D264C8CB7F6F484DBAF9413`（构建环境相关，仅作本次编译证据，不作为发布物）。
2. **JNI 垫片**：沿用 `mobile/spike/android-engine/native/xdhost_jni.cpp` 的骨架（**未改 spike**）：`EngineHost.nativeCall(handle, method, params)` → `xd_call(...)`，`rc==0` 取 `out`（成功信封）或 `err`（业务错误信封），`rc<0` 取 `err`，返回字符串后对两个指针 `xd_free`；`nativeSubscribe` 以静态 C 回调 `OnEngineEvent` 在事件线程 `AttachCurrentThread` 后调 Kotlin `onNativeEvent(callbackRef, json)`，回调内只做投递、不回调 `xd_call`。
3. **配置注入**：`xd_create` 的 JSON 传 `{"dataDir":"<filesDir>/engine","workDir":"<filesDir>/engine/work","logLevel":"info"}`；`xd_call` 调 `engine.start` 可覆盖 `dataDir/workDir`（仅停止态生效）。
4. **宿主回调（W-07 待接）**：现有 C ABI 无 `xd_host_ops`（`open_write/close_file/delete_entry/commit_dir/resolve_secret`）；后续按主方案 §5.2 增加带 `size` 的 struct 版本（只追加、升 `xd_abi_version` 或保持 v1 追加），JNI 侧把 `target_ref/rel_path` 映射到 `ContentResolver`/SAF fd；在接入前相关入口返回 `E_UNSUPPORTED`：
   - `task.options.headersRef/proxyRef` → `E_UNSUPPORTED`
   - `task.options.targetRef != private`、`settings.defaultTargetRef != private` → `E_UNSUPPORTED`
   - `task.action deleteFiles=true` → 逐项 `ok:false` + `E_UNSUPPORTED`
5. **事件线程约定**：订阅回调只在 `enginefacade` 的单一事件 goroutine 上串行触发；JNI 的 `OnEngineEvent` 需 `AttachCurrentThread`（按 spike 实现已在首次附加后 `DetachCurrentThread`，实现方按宿主线程模型复核）；回调不得阻塞或同步回呼引擎。
6. **服务/进程**：引擎生命周期由 `:engine` 服务持有句柄；进程退出由宿主 `xd_destroy` 或进程终止（任务库已在停止/5s 节拍落盘，重启后 `scheduler.restore` 恢复为 paused/done/error）。

---

## 8. 未实现 / 占位 / TODO（明确标注）

| 项 | 现状 | 后续 |
|---|---|---|
| 宿主存储 fd 回调（`xd_host_ops` / `open_write/close_file/delete_entry/commit_dir`） | 未加入 C ABI；非私有 `targetRef`、`deleteFiles=true` 返回 `E_UNSUPPORTED` | W-07；需同时改 `xd_create` 签名/追加函数并保持 ABI 版本规则 |
| 密钥外置（`resolve_secret`、`headersRef`/`proxyRef`） | 参数出现即 `E_UNSUPPORTED` | W-07；请求头/Cookie 仍由调度器 `Task.Header` 内存/落盘机制处理（本增量未接手机端外置） |
| 冲突策略（`conflict` 设置与 `task.add.options.conflict`） | 设置可存/回显；`task.add` 仅接受等于当前默认值，覆盖值 `E_UNSUPPORTED`；调度器层实际冲突处理未接 | P1 后续：复用现有 rpc `prepareAdd` 的冲突处理逻辑（抽到共享包）或调度器接入 |
| `defaultRelDir` 实际生效 | 仅设置项保存/回显；`task.add` 未自动拼接该默认目录 | P1 后续接入 `task.add` 默认目录逻辑 |
| `connectionsPerTask` / `task.add.options.connections` | 设置仅保存；任务级 `connections` 返回 `E_UNSUPPORTED` | P4（segmenter 连接上限改造） |
| `maxConcurrent` 热更 | 仅下次 `engine.start` 传入；现有 scheduler `maxConc` 字段未参与并发限制 | 调度器侧改造留项目主线决策 |
| `startedAt` / `completedAt` | 恒 `null` | 需 scheduler 暴露 `started/finished` 访问器（本增量未改既有包）；或由 facade 自行记录状态转换时刻（重启恢复无值） |
| `flush=false` | 已解析；`scheduler.Shutdown` 固定落盘，未区分 | 现有 scheduler API 未拆分；如需严格语义需改 scheduler |
| 超时/取消 | 见 §4.1；`E_TIMEOUT`/`E_CANCELLED` 当前不由 C ABI 产生 | P4/增量 2：`timeoutMs` worker + `engine.cancel` |
| `events.resync.cursor` 分页 | `cursor` 非空 `E_UNSUPPORTED`；一次返回全量快照（受 64KB 响应上限约束，超限返回 `E_PAYLOAD_TOO_LARGE`） | P1 后续按契约未定项定游标协议 |
| `task.get.include` 详情（files/peers/connections/segments/trackers） | 只返回 TaskSummary 核心字段（`include` 仅枚举校验） | P4 |
| `engine.warning` 真实告警源 | 未产生（仅 marshal 兜底） | P1 后续接 persist 降级/磁盘/授权告警 |
| `degraded` 状态 | 未进入（`engine.state` 仅 starting/running/stopping/stopped） | 待接入 persist 健康/连续解析失败 |
| 日志 sink / `logLevel` | 仅校验保存；未安装日志输出（无 `<dataDir>/logs/` 文件） | P1 后续 |
| `xd_build_info` / `xd_create` 的 `xd_host_ops` 参数（主方案 §5.2 全量签名） | 本增量未加入；保持 spike 的 `xd_create(config_json)` 与 7 个符号子集 | 按主方案增量追加；破坏性变更升 `xd_abi_version` |
| `task.add` 多 URL / metalink / HLS 自动路由 | 每个 URL 各建一任务；仅 http(s) URL 放行；HLS 自动识别与 metalink 展开未在本增量的契约能力中承诺 | P4 |
| `download` 校验（checksum）、BT/HLS/代理/限速任务级 | `checksum` `E_UNSUPPORTED`；其余 P4 | P4 |

**既有 scheduler 行为复用说明（不会改桌面行为）**：本增量没有修改 `internal/core/scheduler`、`persist`、`config`、`rpc` 或桌面入口；仅通过 `scheduler.NewWithCfg/AddURI/Start/Pause/Remove/List/Get/Shutdown/ApplyLimits/DirOverride/ConnHub/Created` 等既有导出面接线。

---

## 9. 测试与构建命令（原始命令 + 退出码 + 关键输出）

执行目录：`XDownload/`；环境：Windows 10 x64、Go `go1.26.11 windows/amd64`；宿主无 gcc/clang（默认 `CGO_ENABLED=1` 时 `runtime/cgo` 报 `C compiler "gcc" not found`），故纯 Go 包与 `cmd/xdengine` 走 `CGO_ENABLED=0`（`main_nocgo.go` 桩）；c-shared 用 NDK clang 交叉编译验证。

1. 格式：
```powershell
cd XDownload
gofmt -l internal\enginefacade internal\engineffi cmd\xdengine
gofmt -w internal\enginefacade internal\engineffi cmd\xdengine
```
结果：`gofmt -l` 首次列出 5 个文件（已 `gofmt -w`）；无退出码输出（0）。

2. 单测（要求命令）：
```powershell
cd XDownload
$env:CGO_ENABLED='0'
go test ./internal/enginefacade/... ./internal/engineffi/...
```
退出码：`0`。输出：
```text
ok  	github.com/xdownload/xdownload/internal/enginefacade	2.540s
ok  	github.com/xdownload/xdownload/internal/engineffi	1.221s
```
详细用例（`go test -count=1 -v ./internal/enginefacade/... ./internal/engineffi/...`，退出码 `0`）：
```text
--- PASS: TestLifecycleInfoStartStopEvents (0.02s)
--- PASS: TestTaskAddListGetActionDownload (0.23s)
--- PASS: TestTaskListPaginationAndSort (0.06s)
--- PASS: TestSettingsGetPatchPersistence (0.01s)
--- PASS: TestEventsResyncAndRetention (0.01s)
--- PASS: TestUnsupportedAndValidationErrors (0.03s)
ok  	github.com/xdownload/xdownload/internal/enginefacade	1.358s
--- PASS: TestAbiAndCreateConfig (0.00s)
--- PASS: TestCallEnvelopesAndPayloadLimit (0.03s)
--- PASS: TestSubscribeEventsAndUnsubscribe (0.21s)
--- PASS: TestConcurrentCalls (0.00s)
ok  	github.com/xdownload/xdownload/internal/engineffi	1.231s
```
测试覆盖摘要：生命周期与 `engine.state` 会话内 seq=1..4×2 会话、sessionSeq=2；本地 httptest 128KiB 文件 新建(paused)→恢复→完成→读取落盘文件→通知事件→逐任务 rev 严格递增→remove(保留文件) 与 `deleteFiles` 的 `E_UNSUPPORTED`、`sessionDown=131072`；分页/排序/非法参数；settings 默认值/patch/过期 rev/边界/持久化/`settings.changed`；resync `reset` 规则与保留窗口裁剪；占位/校验错误；FFI 信封/64KB/订阅退订/并发。

3. 构建验证（要求命令）：
```powershell
cd XDownload
$env:CGO_ENABLED='0'
go build ./internal/enginefacade/... ./internal/engineffi/... ./cmd/xdengine
```
退出码：`0`（无输出）。
补充：`CGO_ENABLED=0 go vet ./internal/enginefacade/... ./internal/engineffi/...` 退出码 `0`。

4. c-shared 交叉编译验证（Android arm64，NDK r27c；产物写 `%TEMP%`，未入仓库）：
```powershell
cd XDownload
$env:CC='C:\Users\ZhenAn\AppData\Local\Android\Sdk\ndk\android-ndk-r27c\toolchains\llvm\prebuilt\windows-x86_64\bin\aarch64-linux-android24-clang.cmd'
$env:CXX='C:\Users\ZhenAn\AppData\Local\Android\Sdk\ndk\android-ndk-r27c\toolchains\llvm\prebuilt\windows-x86_64\bin\aarch64-linux-android24-clang++.cmd'
$env:CGO_ENABLED='1'; $env:GOOS='android'; $env:GOARCH='arm64'
go build -buildmode=c-shared -trimpath -ldflags '-s -w -checklinkname=0' -o "$env:TEMP\xd-w06-cshared\libxdengine.so" ./cmd/xdengine
```
退出码：`0`；产物 `libxdengine.so` 28,412,464 字节 + 自动生成 `libxdengine.h` 2,660 字节；SHA-256 `58FDB4EE6000D0C879329479D82900BEF8BAB3DC3D264C8CB7F6F484DBAF9413`。首次尝试（未设 CXX）退出 1：`exec: "g++": executable file not found`；第二次（未加 `-checklinkname=0`）退出 1：`link: github.com/wlynxg/anet: invalid reference to net.zoneCache`；加 CXX 与 `-checklinkname=0` 后退出 0。`llvm-nm -D --defined-only` 命中：`xd_abi_version`、`xd_create`、`xd_call`、`xd_subscribe`、`xd_unsubscribe`、`xd_destroy`、`xd_free`。

5. 未执行：真机/模拟器命令、设备通道、全仓库长测试、`go clean`、任何 `releases/` 操作。

---

## 10. 排除项（本次未采用/未改动的方向，含依据）

- 未复用 `internal/rpc` 作为门面：RPC 包 66KB 且内含 HTTP/WebSocket/yt-dlp/配置/主题/自升级等桌面方法路由（`rpc.go` 内 `case "xdownload.ytdlpInstall"`/`checkUpdate`/`installTheme` 等），移动端关闭这些能力；选择直接接 `internal/core/scheduler`（`scheduler.go` 导出面）而把 HTTP 层留在桌面。
- 未新建独立 Go module：`mobile/engine/` 规划目录未创建；因 `enginefacade` 必须 import 仓库既有 `internal/core/scheduler` 等内部包，独立 module 会受 Go 内部包 import 规则限制（`internal/` 规则）并使 `go.mod` 依赖难以共享；当前把新包放仓库根 `internal/`、入口放 `cmd/xdengine`。
- 未把 `mobile/spike/android-engine/go/main.go` 直接拷贝为 `cmd/xdengine`：spike 的 Go 部分无 scheduler/契约，只有桩 `engine.info/start/stop` 与 500ms `queue.stats`，且 `xd_call` 错误码用 `E_BAD_REQUEST`/`E_UNKNOWN_METHOD`（不在 `errors.json` 15 码内）；本增量用 `enginefacade` 实际实现，并只保留其 7 符号签名与事件回调思路。
- 未改 `mobile/contracts/engine-api.schema.json` / `README.md`：W-05 语义冻结并行进行中；本增量按已读取的当前 schema/README 字段实现，超时/取消口径写在本文件 §4.1（避免与 W-05 并发改同一文件产生冲突）。当前 schema TaskListResult 的 `nextCursor` 非 required，本实现始终输出该键（末页 null），属兼容的“字段恒在”序列化。
- 未在 `task.add` 放行 `ftp/hls/bt/magnet`：主方案 §5.3/README §6.1 明确 P1 仅打通 http，其余为预留枚举；显式传入这些 kind 返回 `E_UNSUPPORTED`，避免界面提前暴露不可用能力。
- 未改桌面 `cmd/XDownload`：其入口/mainRun 未动；移动端入口独立 `cmd/xdengine`（`main.go` 仅 exports + 空 `main()`），不启 HTTP RPC/托盘/自升级/WebUI。

---

## 11. 自检

- 禁用词自检：对全部新增文件（`internal/enginefacade/*.go`、`internal/engineffi/*.go`、`cmd/xdengine/*`、本文）逐词 grep 任务给定禁用词表；结果见回执（0 命中，范围：上述新增文件全文；维度：给定禁用词表）。
- 未修改路径核对：`git status --short` 仅显示本增量新增文件（以及仓库既有/其他会话改动，不属本增量）。
