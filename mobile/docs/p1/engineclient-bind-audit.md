# EngineClient 绑定与 W2c 就绪判定只读审计

- 日期：2026-12-20；角色：只读审计子代理（供 W2c 复验与 P2 加固依据）。
- 范围：`XDownload/AGENTS.md`、`mobile/docs/p1/w2c-fix.md`、`w10-increment1.md`、`EngineClient.kt`、`EngineTaskRepository.kt`、`EngineJson.kt`（含 `EngineException`）、`SettingsRepository.kt`、`XdApp.kt`、`MainActivity.kt`、`EngineService.kt`、`EngineHost.kt`、`P1ChainHarness.kt`、W2/W2b 证据目录。
- 方式：只读源码与证据、只读 APK 条目哈希；未开真机、未执行 adb、未产生代码/脚本/APK 改动。仅新建本文档。

## 1. 五问结论

1. **绑定失败/回调未到是否重试**：只有在 `bindService()` 返回 `false` 或抛异常时把 `bindRequested` 复位并写日志，没有自动重试；返回 `true` 后回调未到，`bindRequested` 保持 `true`，后续 `ensureBound()` 直接返回，也没有绑定超时 watchdog。`onServiceDisconnected`/`onBindingDied`/`onNullBinding` 才走 500 ms 的 `scheduleRebind()`（`EngineClient.kt:81-137`）。`awaitService()` 的 8 s 只约束等待，不触发重绑；且 `EngineTaskRepository` 与 `SettingsRepository` 各建一个 `EngineClient`、各自绑定（`SettingsRepository.kt:26-37`），可能一个客户端已起服务而任务仓库客户端仍卡住。
2. **绑定失败后 `ready` 是否永久 false**：初始值为 false；绑定失败或回调未到且无新的 `onServiceConnected` 时，`startInitialSync()` 不会执行，`ready` 保持 false。`P1ChainHarness` 只等待 `ready`，超时路径不调用 `client.call`，因此不会借 `awaitService → ensureBound()` 重试。若已连上但首轮 `task.list` 失败，也只记 warning，`ready` 保持 false，直到下一次连接；若已就绪后断开，`ready` 反而不会被复位（`EngineTaskRepository.kt:99-123`，`P1ChainHarness.kt:130-135`）。
3. **`force-stop` 后普通 `am start -W` 是否必然触发 `ensureBound`**：冷启动路径必然到达调用：`XdApp.onCreate` 构造 `AppContainer`，任务仓库和设置仓库的 `init` 在主进程各调用一次 `ensureBound()`（`XdApp.kt:33-36`、`EngineTaskRepository.kt:65-67`、`SettingsRepository.kt:35-37`）。`ensureBound()` 只把 `bindService` 主线程 post 出去；真正执行、返回值和回调是否成功仍需观测。若进程未被杀而走 `onNewIntent`，`Application.onCreate` 不重跑，`MainActivity` 也没有 `ensureBound` 调用，因此必须先确认 `force-stop` 生效且为冷启动。
4. **以 `files/engine` 出现作为就绪代理是否可靠**：不可靠。`EngineService.onCreate` 顺序为通知渠道/前台服务（异常被捕获）→`EngineHost.registerCallback`（首次触发 native 库加载）→`dataDir.mkdirs()`/`workDir.mkdirs()`→`nativeCreate`→`engine.start`（`EngineService.kt:83-150`）。新目录在本次启动出现只证明 `onCreate` 至少走到 mkdirs，尚不足以证明当前 Binder 已连、`handle!=0`、`engine.start` 成功，更不足以证明首轮 `task.list` 同步完成；`ready` 必须首轮同步成功。另 `force-stop` 保留应用数据，选树启动若已建目录，预热检查会立刻看到旧目录，形成假阳性。
5. **20 s 是否足够；目录出现但 `ready` 仍 false 会怎样**：正常冷启前台路径下，20 s 对“目录创建”通常足够；W2b 是 25 s 连目录都未出现，单纯延长等待并不解决绑定/启动问题。W2c 的 20 s 只卡目录，主链随后仍有 25 s 等待 `ready`，总窗口约 45 s；若目录已出现而 `ready` 仍 false，W2c 会放行主链，最终仍写 `FAIL reason=engine_not_ready,timeoutMs=25000`。旧目录假阳性、任务仓库客户端未连、`task.list` 失败都会呈现这一形态。

## 2. W2（1343）与 W2b（1403）时序对照

| 事件 | W2（成功，1343） | W2b（失败，1403） |
|---|---|---|
| 安装完成 | 13:42:09.698 | 14:02:57.371 |
| `xdPickSaf` 启动 | 13:42:11.492（+1.794 s） | 14:02:59.263（+1.892 s） |
| `saf-tree` 就绪 | 13:42:54.357（选择器停留 42.865 s） | 14:03:44.124（44.861 s） |
| 主链 `am start` | 13:42:54.764（+0.407 s） | 14:03:44.407（+0.283 s） |
| `p1-chain.log trigger` | 13:42:56.409（+1.645 s） | 14:03:46.053（+1.646 s） |
| `add` / 终态 | 13:42:56.486 / 13:43:10.998 PASS | 无 add / 14:04:11.058 FAIL（trigger+25.005 s） |
| 通知权限弹窗 | 13:42:58.193 探测、13:43:02.381 allowed | `not_found` |

- 应用侧相对节拍几乎一致：安装→选树约 1.8/1.9 s，选树完成→主链约 0.4/0.3 s，主链→trigger 均约 1.645 s；差异主要是选择器多停留约 2.0 s，以及 W2 多出一次弹窗。
- W2 的 `add` 早于弹窗 allowed；且 `preflight.txt` 为 sdk=31，`MainActivity.kt:101-105` 的 `POST_NOTIFICATIONS` 请求在 API 33+ 才执行。弹窗不是 W2 主链成功的前置条件，W2b 未出现弹窗也不是 `engine_not_ready` 的直接原因；它更可能是引擎已起后的伴随现象。
- W2b 的 `logcat-fail.txt` 从 14:04:09.074 开始、仅 54 行，无 `XdEngineClient`/`XdEngineService`/`XdEngineRepo`/`FATAL EXCEPTION`；其启动阶段日志未保留。因此 `run.log` 只能证明失败点，尚不足以证明“绑定与选择器抢跑”的时序机制。
- 两份 APK 的 `libxdengine.so`（28,757,832 B，`0642F8D2…80F05D`）与 `libxdhost.so`（254,848 B，`4B5A38FA…5F1D2A`）逐字节一致；W3 文档记载的增量在 debug 探针/harness，不涉及绑定实现。W3 native 回归可排除。

## 3. W2c 能否规避；需要观测的信号

- **能规避的部分**：选树后 `force-stop` 再普通前台启动，把“Application 发起绑定”和“DocumentsUI 占前台”拆开，消除了 H1 所述的直接抢跑窗口；若重新冷启后前台绑定成功且首轮同步完成，主链可正常开始。
- **未消除的部分**：绑定客户端仍没有 false/超时重试；`files/engine` 可能是旧目录；任务仓库与设置仓库双客户端绑定并不等价；目录检查丢失了“连接+首轮 task.list”语义。故 W2c 是时序缓解，不是绑定可靠性修复。
- **W2c 成功应看的信号**：`run.log` 有 `ENGINE_PREP force_stop exit=0`、`normal_start` 且启动为冷启/`Status: ok`、`foreground package=cn.xdownload.mobile.dev`、`result=ready ... foreground=True`；`p1-chain.log` 从 `trigger` 到 `PASS all_checks_ok`；`logcat-chain/startup` 出现 `engine service connected`、`initial sync ok`、`EngineService engine created handle=`、`engine.start ->`（ok），且无 `bindService returned false`、`bindService threw`、`initial task.list sync failed`、`FATAL EXCEPTION`。
- **建议同时采集/核对**：logcat 关注 tag `XdEngineClient`、`XdEngineService`、`XdEngineRepo`、`XdEngineHost`、`XdP1Harness`、`AndroidRuntime`，关键词 `bindService returned false`、`bindService threw`、`engine service disconnected`、`engine binding died`、`startForeground unavailable`、`host ops registered`、`subscribed ticket`、`engine.start ->`、`initial task.list sync failed`、`Process: cn.xdownload.mobile.dev`。
- `dumpsys activity services cn.xdownload.mobile.dev` 查 `EngineService` 的 `app=...:engine`、`isForeground`、绑定/创建状态；`ps -A` 查主进程与 `:engine` 两进程；`run-as ... ls -l files/engine files/engine/db files/downloads` 查 `db/tasks.json` 与新目录/文件的 mtime，区分旧目录与新启动产生。

## 4. 加固建议（只设计，未实施）

| 项目 | 最小改动 | 估算/风险 | 契约与冻结 APK 影响 | 阶段 |
|---|---|---|---|---|
| 绑定可靠性 | `EngineClient` 对 `bindService=false/异常` 做有上限退避重试；增加绑定 watchdog（超时解除旧 connection/复位 `bindRequested` 后重绑）；向 repository 回调绑定失败/断开状态 | 约 35–50 行；中风险（需防重复 connection 泄漏） | AIDL/JSON 契约保持原样；需新 APK 才能生效 | **仅当 W2c 仍失败才做本轮条件项** |
| `ready` 状态机 | 绑定失败/断开时把 `_ready` 复位 false；首轮 `task.list` 失败按退避重试（单飞，避免并发同步） | 约 15–25 行；中风险 | 契约保持原样；需新 APK | 同上；P2 保留 |
| harness 可观测性 | 等待 `ready` 时输出绑定/同步阶段与最后状态；超时区分 `bind_timeout`/`sync_failed`（由仓库状态提供） | 约 10–15 行；低风险 | 仅 debug harness；不影响发布契约 | 同上；P2 保留 |
| 客户端收敛 | `AppContainer` 创建一个共享 `EngineClient`，注入任务/设置仓库，消除双绑定 | 约 40–60 行；中风险（构造签名与生命周期） | AIDL/JSON 契约保持原样 | **P2**，不阻断 P1 |
| harness/脚本诊断 | 从“目录存在”升级为“新启动后的目录/文件 mtime + logcat 连接/同步信号”；超时立即落盘 services/ps/logcat | 约 15–30 行脚本；低风险 | 不影响 APK/契约 | **P2**；W2c 失败时先用于取证 |

- **本轮（W2c）**：保持当前冻结候选 APK 与脚本不变，先跑 W2c；只有失败且失败形态指向绑定/就绪时，才实施上表前三项的最小 app 修复（需重建候选 APK 并重新取证，原冻结 APK 保持原样）。
- **P2（不阻断 P1）**：共享 `EngineClient`、显式绑定/同步状态、断线后 `ready` 复位、`task.list` 单飞重试、debug 就绪标记（如 `files/engine-ready`）与对应 JVM/设备用例。

## 5. 已排除假设、未决项与下一步

- **已排除（代码/证据级）**：`onNewIntent` 未触发（W2b `am-start.txt` 投递到 top-most，`p1-chain.log` 有 trigger）；SAF 选树失败（`saf-tree.txt` 为 ok、persisted_flags=3）；W3 native 回归（两 APK 的 so 逐字节一致）；W2b 的 H3 首轮同步失败（服务一旦过 mkdirs 就会有两目录，W2b 两者均无）；通知弹窗阻塞主链（W2 add 早于弹窗 allowed，且 sdk=31 不执行 API 33+ 请求分支）；`MainActivity` 未调用 `ensureBound`（绑定由 `Application.onCreate → AppContainer` 触发，W2 已证该路径可用）。
- **未决**：H1 绑定/选择器抢跑仍为候选根因，缺启动阶段 logcat/服务记录直接证据；H2 `:engine` 在 `EngineService.onCreate` 的 mkdirs 前崩溃未彻底排除（`EngineHost.registerCallback` 首次加载 native 库在 mkdirs 前）；W2c 目录若为旧目录会制造假阳性；`w2c-fix.md` 的脚本 SHA 有两个值（第 110 行 `0166…`、第 124 行 `F8D8…`），W2c 回执需记录实际执行 SHA 并消歧。
- **若 W2c 仍失败，下一步诊断清单**：① 保全并读取 `logcat-startup.txt`、`logcat-engine-timeout.txt`、`logcat-chain.txt`，按上文 tag/关键词定位绑定调用、服务创建、崩溃；② 核对 `dumpsys-activity-services.txt` 与 `ps-xdownload.txt` 是否出现 `:engine`；③ 用 `ls -l`/`stat` 记录 `files/engine`、`files/engine/db/tasks.json` 的 mtime，判断是否旧目录；④ 分类：无目录且无 `:engine` 进程 → 绑定未执行/返回 false/回调未到/早崩；目录在但服务/进程不在 → 建目录后退出或被杀；目录和服务均在但 `ready` false → 任务客户端未连或 `task.list` 失败；`ready` true 后失败 → 下游下载状态机；⑤ 仅在前两类证据成立时实施 `EngineClient` 有界重绑与 `ready` 复位，构建新候选 APK 复验，不覆盖冻结件。
- **自检**：对本文全文按任务给定 14 词表做字面检索，命中 0；审计过程保持只读，未开真机、未执行 adb，仅新建本文档。
