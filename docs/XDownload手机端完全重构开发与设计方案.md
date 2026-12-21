# XDownload 手机端完全重构 · 开发与设计方案

> 版本 v1.1（按 LEAD 评审意见修订）｜ 2026-12-19 ｜ 适用：Android 版 + HarmonyOS 版
> 定位：替代旧手机端（WebView 壳）的主路线方案；旧手机端进入冻结维护，仅修 P0。
> 前置基线：`XDownload` 工作树 v1.4.20 附近；旧手机端 `android-shell/`、`harmony/`。
> **v1.1：按 LEAD 评审意见修订**（意见书：`docs/手机端重构方案评审意见-20261219.md`；含 2026-12-19 LEAD 追加裁定 Q8/Q9 的签名连续性方案 A 回填）。本次修订把风险前置、里程碑切片、签名连续性、鸿蒙量化 spike 与退路、Android 服务生命周期、OTA 统一口径、契约/事件细节、存储迁移、测试门与排期改为工作项估算/依赖图/双周里程碑，并新增第 21 节「项目管理与纪律」。逐条对照见 `docs/手机端重构方案-修订对照表-20261219.md`；P0 执行清单见 `docs/手机端重构-里程碑与P0执行计划.md`。
> 本文是方案稿，不含实施代码；第 20 节为 LEAD 已裁定事项与剩余待确认项。

---

## 0. 摘要（一页读完）

**一句话**：保留并复用 Go 传输引擎，把它从「独立可执行文件 + 本机 HTTP RPC + WebView 页面」改造成「进程内原生库 + 稳定 C ABI + 事件流」；Android 与鸿蒙各写一套**原生 UI**（Compose / ArkUI），三端只共享**契约**（数据模型、方法/事件 schema、i18n 源、设计 token），不再共享 UI 代码。

**五条核心决策**

| # | 决策 | 理由 |
|---|---|---|
| D1 | 传输引擎继续用 Go，不重写 | 调度器/分段/多源/BT/HLS/校验/限速已上线验证，重写等于把已付的学费再交一遍 |
| D2 | 手机端彻底去掉 WebView 与设备内 localhost HTTP/RPC | 去掉本地监听端口与 token、去掉页面桥接、去掉桌面 DOM 的移动补丁层；UI 原生手势/动画/无障碍/虚拟列表一次到位 |
| D3 | UI 层双端原生；共享层只放契约 + 生成物 | Compose/ArkUI 是两家官方一等路线；跨端 UI 框架在鸿蒙 NEXT 上没有官方一等支持，反而是集成风险 |
| D4 | 本地直连是唯一默认形态；网关远程下载降级为可选功能（v2.0 不做） | 旧鸿蒙「网关代下」是引擎尚无本地嵌入通路时的权宜；嵌入库落地后保留它只会让状态、UI、测试矩阵翻倍 |
| D5 | 引擎作为库嵌入：Android 放独立 `:engine` 进程，鸿蒙放应用进程内（若目标 API 支持多进程再评估） | Android 侧隔离 Go runtime 信号/崩溃影响；鸿蒙侧先以验证过的形态落地，多进程属于优化项 |

**关键切片与门禁**（详见 §17、§17.4）：P0 固定 2 周，做「鸿蒙上 Go 运行时能否稳定跑」的量化 go/no-go spike + Android `:engine` 最小闭环 + 存储 fd/后台策略/契约起步/签名与数据基线；P0 未通过，鸿蒙不进入 UI 开发（退路见 §8.6、§17.3）。P1 只做**最小契约集**（任务/队列/设置/事件/存储 fd 回调）并跑通 Android 一条真实链路（新建→下载→暂停→续传→完成→通知）；BT/HLS/代理/校验/连接详情/小组件后置 P4。每 2–3 周必须产出可安装包。排期改为**工作项估算 + 依赖图 + 每 2 周里程碑**，总工时在 P0 实测后确认；不再设固定周期/固定人力硬承诺（详见 §17）。

---

## 1. 现状基线（2026-12-19 工作树）

### 1.1 旧架构

| 端 | UI | 引擎 | 运行形态 |
|---|---|---|---|
| Windows | Tauri 壳 + 引擎内嵌 WebUI（`/ui/`） | Go，单 exe | 进程内 + 本机 HTTP |
| Android (`android-shell/`) | Kotlin WebView，载入引擎内置**桌面 WebUI** | Go 编译的 `libxdengine.so`，以 `/system/bin/sh -c … --headless` **exec 拉起** | 独立引擎进程，`127.0.0.1:16800` + 随机 token + `GET /ui/?probe=1` 就绪探测 |
| HarmonyOS (`harmony/`) | ArkTS + ArkWeb | 旧版为「网关代下」（下载跑在 PC/服务器侧）；直连改造处于立项/编译级验证 | 网关模式或进程内 Go c-shared + NAPI（待完成） |

代码体量（已实测）：

| 位置 | 文件数 | 体量 | 备注 |
|---|---|---|---|
| `android-shell/app/src/main/java/cn/xdownload/mobile/` | 9 | 约 133 KB | `MainActivity.kt` 单独 74.6 KB |
| `harmony/entry/src/main/ets/` | 10 | 约 152 KB | `pages/Index.ets` 单独 58.3 KB；`SpeedCardAbility.ets` 28.3 KB |
| Go 引擎 | — | — | `internal/core/*`（scheduler/segmenter/multiuri/bt/hls/persist/integrity/limit/tlsfp 等）、`internal/rpc`、`internal/webui` |
| 现有 UI 规范 | — | — | `docs/XDownload手机版UI设计方案.md` v1.2（方案 A：WebUI 内置移动布局层） |

### 1.2 问题清单（为什么要「完全重构」）

| # | 问题 | 证据/后果 |
|---|---|---|
| P1 | UI 是在桌面 DOM 上加移动布局层 | 手势、虚拟列表、安全区、键盘/弹层、无障碍、四语言长度差异全部靠 CSS 补丁；页面逻辑与样式混在 Web 资源里，性能与观感的上限低 |
| P2 | 两种运行形态并存（本机引擎 / 网关） | 每个 UI 分支都要判「本机还是网关」；测试矩阵翻倍；用户认知混乱；鸿蒙侧 UI 随网关发版而非随 HAP 发版，版本口径不清 |
| P3 | 壳层业务代码膨胀 | `MainActivity.kt` 74.6 KB、`Index.ets` 58.3 KB，下载、通知、分享、桥接、存储混在一起，改动互相牵连 |
| P4 | 设备内监听 HTTP + token + 就绪探测 | 多出一个本机监听端口与令牌面；启动要有「端口被占、token、probe 超时」状态机；状态更新靠轮询而非事件推送，耗电且有延迟 |
| P5 | 后台/通知/小组件是逐项补丁 | 前台服务、通知、桌面组件、省电守护各有各的态；`WidgetIdleGate` 这类修补说明缺一个统一的状态源 |
| P6 | 存储能力薄 | 默认落应用沙箱；SAF 只做路径映射；导出到公共下载目录、BT 多文件落盘都没有一等设计 |
| P7 | 引擎与 UI 二进制绑定不稳 | 旧流程里 so 内嵌 WebUI dist，改 UI 要重建 so；版本戳会被缓存搞错（历史事故已多次发生） |
| P8 | 升级链路两头空 | 引擎自升级在非 Windows 是 no-op；旧升级页只能诚实写「随包更新」，没有完整检查-下载-校验-安装链路 |
| P9 | 契约靠人肉对齐 | 客户端/引擎靠 HTTP JSON-RPC 隐式约定，字段演进靠脚本与真机试错；mock 形状漂移的教训已有先例 |

### 1.3 可直接沿用的资产（重构不重造）

- Go 传输引擎与全部协议能力（HTTP/HTTPS/FTP、HLS 录制、BT/磁力、动态分段、断点续传、限速、校验、坏块重拉、代理）。
- 品牌色板与语义 token、四语言词条（`internal/webui/dist/locales/*.json`，zh-CN / zh-TW / en / ko）、功能全集与页面映射表（旧 UI 方案 §1.2、§9）。
- 旧 UI 方案里的验收矩阵（分辨率/主题/语言/触控/对比度）与移动端专属功能清单（F1–F9）。
- 发布链经验：单版本源、产物哈希清单、构建脱敏、双仓/官网回读。

---

## 2. 目标与非目标

### 2.1 目标（可验收）

| # | 目标 | 验收口径 |
|---|---|---|
| G1 | 双端原生 UI，功能对齐桌面 WebUI 基线（桌面专属项除外） | §19 功能矩阵逐项在双端真机通过 |
| G2 | 设备上零监听端口、零 WebView、零 token | 静态扫描 + 运行期 `netstat`/`ss` 取证：应用进程无监听端口 |
| G3 | 后台下载与断点可靠 | 杀进程/断网/切换网络/重启后恢复率与数据完整性达到 §13 指标；0 字节损坏 |
| G4 | 一个引擎、一个契约、两份薄壳 | 契约 schema 为唯一来源；Kotlin/ArkTS 类型与校验由生成器产出；契约一致性测试三端同一套 |
| G5 | 四语言、双主题、无障碍达标 | 四语言 × 浅/深 × 360–430dp 截图矩阵通过；TalkBack/屏幕朗读无不可读控件；对比度 AA |
| G6 | 性能与体积达标 | §13 预算表（冷启、滚动、内存、包体），实测后写死 |
| G7 | 升级链路完整且诚实（双端统一自有签名 mobile manifest） | Android：检查→下载→SHA/签名校验→系统安装确认→重启闭环；鸿蒙：应用内检查自有签名 manifest → 提示新版本 → 跳官网/系统确认侧载（`updateManager` 仅预留，商店上架延后，更新页如实写明） |
| G8 | 可运维、可复现、可回滚 | 一条命令出包 + 清单哈希；CI 跑生成物陈旧检查；签名证书核查通过或已选定 Beta 旧签名方案；回滚到旧版有可操作步骤（旧版不认新库，回滚前须在应用内导出任务/数据） |

### 2.2 非目标（v2.0 不做）

- 重写传输引擎算法、换语言；新增协议（ed2k 等）；改桌面 WebUI。
- iOS 端；浏览器扩展。
- 皮肤包 `.xtheme`（原生端 v2.0 只支持内置双主题 + 跟随系统，皮肤包列 v2.x 评估）。
- 远程网关/多设备管理作为新功能（v2.0 不做；旧鸿蒙网关仅作 §8.6 R1 退路的过渡保留形态，v2.0 内收口，不长期双轨；若后续恢复远程下载，单列 v2.x 可选插件）。
- 商店上架材料（备案、隐私政策、软著、应用商店审核）移出 v2.0 关键路径：本期主渠道为官网/双仓分发 + 应用内自有签名 manifest 更新；商店作为 Android 可选 flavor、鸿蒙上架延后。
- yt-dlp 视频嗅探、下载后脚本、Webhook 等依赖外部进程的能力（移动端能力位直接关闭，见 §5.5）。
- 鸿蒙开机自启（系统不开放给普通应用的通路不硬做）。

### 2.3 设计原则

1. **引擎是唯一状态源**：任务、队列、设置、统计只存在引擎里；UI 和小组件只持派生状态，不落第二份任务库。
2. **契约先行**：先定 schema 再写两端和引擎；任何跨边界字段改动都改 schema 并重新生成，生成物陈旧即 CI 红。
3. **平台能力用平台原生写法**：通知、后台、存储选择、分享接收、卡片/小组件、安装更新，各用官方机制，不搞「一套跨平台代办」。
4. **失败可恢复**：进程崩溃/被杀/升级/断电后，任务状态可恢复；存储与迁移都先备份后切换。
5. **诚实原则**：做不到的能力在 UI 不画假按钮、不显示假进度（沿用旧方案 D4 的原则）。
6. **可验证**：每条设计都对应一条可复算的判据（命令 + 输出 + 位置），不接受「看起来正常」。

---

## 3. 技术路线决策

### 3.1 UI 技术路线对比

| 方案 | 说明 | 结论 |
|---|---|---|
| A. 继续 WebView + 移动布局层（旧方案 A） | 一套 dist 双端复用，改 UI 不必重发包——但只对鸿蒙网关模式成立 | ❌ 淘汰：体验上限低、问题 P1–P4 不解决 |
| B. Flutter 双端 | UI 一套代码；但 HarmonyOS NEXT 无官方一等支持（靠社区/OpenHarmony 适配），且通知/后台/卡片/存储这些「手机难点」仍要写原生桥 | ❌ 不选：我们 70% 的难点在平台集成，UI 复用省下的时间抵不过桥接与版本适配风险 |
| C. Kotlin Multiplatform（KMP） | Android 一等；鸿蒙没有官方目标，只有社区 fork | ❌ 不选：同 B，且 ArkTS 是鸿蒙唯一官方语言 |
| D. **双端原生 UI + 契约共享**（Compose / ArkUI） | UI 各写各的，共享 schema/生成物/i18n/token；平台能力全用官方 API | ✅ **采用** |
| E. 鸿蒙仅做 ArkTS Web 壳加载自建 H5 | 相当于把 A 的包袱留给鸿蒙 | ❌ 淘汰：与 G1/G2/G5 的体验目标冲突 |

**判定**：选择 D。双份 UI 的重复成本，用「契约单一来源 + 同一套设计 token/i18n/验收矩阵」压到最低；不试图用跨端 UI 框架去统一两个生态。

### 3.2 引擎形态对比

| 方案 | 说明 | 结论 |
|---|---|---|
| 1. 保持独立可执行文件 + 本机 HTTP RPC | 现状；Android 可行（依赖 `exec` 原生库目录）；鸿蒙沙箱不开放这条路 | ❌ 鸿蒙走不通，且带 P4 问题 |
| 2. **Go 编成 c-shared 库 + 稳定 C ABI，由 JNI / NAPI 桥接** | Android：`:engine` 进程内 dlopen/直链；鸿蒙：`linux/arm64` + OHOS clang 编 c-shared，dlopen。编译级已验证可行（`docs/直连下载-Go引擎嵌入OHOS-设计稿.md` §2） | ✅ **采用**（鸿蒙运行期需 P0 spike 判定） |
| 3. 换 Rust 重写引擎 + UniFFI | 语言级跨端；但重写整个传输内核（分段/BT/HLS/续传）是 10+ 人月量级，且 OHOS 上 Rust 工具链同样非官方一等 | ❌ 不选：投入产出失衡 |
| 4. 鸿蒙保留网关代下，只重写 Android | 少一块风险 | ❌ 只作为 §8.6 / §18 R1 触发时的降级退路，不作为主方案 |

### 3.3 被排除的路线及依据（留档，避免下轮重议）

- **排除「继续用 WebUI + 移动布局」**：旧方案 v1.2 的 D1 前提是「三端 UI 同源是最大杠杆」，但 2026-12-11 之后的实际改动集中在移动专属能力与壳层，且鸿蒙已转直连，同源前提已消失。
- **排除 Flutter/KMP**：二者在 HarmonyOS NEXT 上都拿不到官方一等支持；我们的平台能力清单（前台连续任务、系统卡片、安装器、目录授权）都是原生成分。
- **排除「移动端也启 HTTP RPC，让工具/脚本复用」**：这是桌面能力的惯性。设备端安全性、耗电、状态实时性都劣于进程内调用；远程调试等场景由桌面 RPC 覆盖即可。
- **排除「一次同时上双端」**：Android 先行 4 周，鸿蒙并行做桥与壳但以 Android 的契约为准；避免两端同时改 schema。

---

## 4. 目标架构

### 4.1 分层

```
┌───────────────────────── 表现层（每端独立） ──────────────────────────┐
│ Android: Compose (Material 3 基础 + 品牌 token)                        │
│   screen/组件 → ViewModel(UDF) → TaskRepository（归约引擎事件）        │
│ Harmony: ArkUI (Stage 模型, 状态管理 V2)                               │
│   page/组件 → 可观察 Store → TaskRepository                            │
└───────────────────────────────────────────────────────────────────────┘
              │ 原生调用（Kotlin ↔ AIDL；ArkTS ↔ NAPI）
┌───────────────────────── 引擎宿主（薄） ─────────────────────────────┐
│ Android: EngineService(:engine 进程)                                   │
│   · 加载 libxdengine.so，登记宿主回调（存储/密钥/日志路径）            │
│   · 把引擎事件序列化后 oneway 回调给 UI                                │
│ Harmony: EngineClient（应用进程内）                                    │
│   · import libxdengine（NAPI）· TSFN 回投事件到 ArkTS 线程            │
└───────────────────────────────────────────────────────────────────────┘
              │ 稳定 C ABI（JSON 信封，版本化）
┌───────────────────────── 引擎库（Go，复用） ─────────────────────────┐
│ cmd/xdengine（新）：可嵌入入口，不再自带 HTTP 服务/托盘/自升级          │
│ internal/engineffi（新）：xd_create / xd_call / xd_subscribe / …      │
│ internal/enginefacade（新）：任务/设置/事件/存储/密钥的领域门面         │
│ 既有 internal/core/*、internal/rpc（RPC 仅留给桌面/CLI/远程）          │
│ 既有 config / i18n / update（移动端能力位关闭 update、exec 类能力）    │
└───────────────────────────────────────────────────────────────────────┘
```

### 4.2 运行时（两端）

**Android**

```
UI 进程 (:main)                        引擎进程 (:engine)
┌──────────────────────┐   bind/AIDL   ┌───────────────────────────────┐
│ MainActivity         │ ────────────▶ │ EngineService (Foreground)     │
│ Compose 页面          │ ◀──────────── │  └ EngineHost (JNI 桥)         │
│ TaskRepository       │  oneway 事件   │       └ libxdengine.so (Go)    │
│ 通知点击/分享/深链    │               │ 存储解析 ContentResolver/SAF   │
└──────────────────────┘               │ 通知 & 小组件快照               │
                                       │ SQLite/文件: filesDir/xdownload │
                                       └───────────────────────────────┘
App 进程内另有：AppWidgetProvider(Glance 读取服务快照)、BootReceiver(投递，不做重活)
```

- 独立 `:engine` 进程：Go runtime 自带信号处理，与 ART 崩溃处理、调试器同进程有冲突风险；拆进程后引擎崩溃只重启服务，UI 不陪葬；也便于「服务活、界面关」的后台下载形态。
- 服务同时是 **Foreground Service**（type `dataSync`）与 Binder 宿主；**停止条件以 §5.6 为准**（无活动任务、无前台 Activity/UI 绑定、空闲宽限 60 秒到期 → 刷盘后 `stopSelf()`；暂停态不算活动）。新任务、用户打开 App 或通知动作重新拉起并恢复队列。
- 小组件**不**直接调引擎：只读服务维护的一份快照（速度 + 前 2 个活动任务），由服务节流推送更新。

**HarmonyOS**

```
应用进程
┌──────────────────────────────────────────────────────┐
│ EntryAbility（UI）                                    │
│   ArkUI 页面 → TaskRepository(可观察)                 │
├──────────────────────────────────────────────────────┤
│ EngineClient (ArkTS)                                 │
│   import libxdengine.so (NAPI) → xd_call/xd_subscribe │
│   事件经 TSFN 回 ArkTS 主线程                          │
├──────────────────────────────────────────────────────┤
│ 平台服务：后台任务(连续任务/数据传输)、通知、卡片、      │
│ 分享 Want、文件选择器授权 URI、计量网络监听             │
└──────────────────────────────────────────────────────┘
```

- 目标平台允许多进程时（按构建时的 API 能力确认），可把引擎放独立进程做隔离；基线先同进程，崩溃/重启用「引擎心跳 + 自动拉起 + 任务恢复」兜底。
- 后台保活走系统「连续任务/数据传输」类型并显示常驻通知；系统收紧时按回调保存状态、停止后台并通知用户。队列为空时主动结束后台任务与通知。

### 4.3 模块与依赖规则

- 依赖方向：`feature → core（contract/data/design/ui）→ platform 接口`；`feature` 之间不互相依赖；`platform` 的实现在 `platform-impl` 里按端各自提供。
- 引擎只认契约，不 import 任何平台代码；平台差异通过**宿主回调**（存储、密钥、路径）注入。
- 共享物只有三类：`contracts/`（schema）、`locales/`（词条源）、`tokens/`（设计 token）。UI 代码零共享。

### 4.4 线程、事件与契约边界

- `xd_call`：引擎侧线程安全；同步返回小结果（**载荷上限 64 KB**；> 64 KB 一律分页或走事件，接口对超限载荷返回 `E_LIMIT`/`E_PAYLOAD_TOO_LARGE`）；列表分页（`cursor` + `limit`，默认 50）。
- **超时/取消语义**：`xd_call` 带 `timeoutMs`（默认 5 s，上限 30 s；长任务只做「提交 + 立即返回任务 id」）；超时返回 `E_TIMEOUT`，引擎侧操作若已开始须可通过任务 id 查询/取消；请求带 `requestId`，支持 `engine.cancel(requestId)` 取消排队/进行中的调用（取消返回 `E_CANCELLED`，幂等）。
- 订阅回调在引擎的**单一事件线程**上串行投递；宿主桥接不得在回调里再同步调用引擎（防重入/死锁），只做投递；回调内抛错/阻塞不得反压引擎调度线程。
- **事件序号与补拉**：事件带全局单调递增 `seq`（会话内从 1 开始；引擎重启后新会话 `sessionSeq`+1）与每任务 `rev`。宿主发现 `seq` 断档或重连后，以 `events.resync {sinceSeq}`（或分页 `cursor`）补拉；引擎返回 `{sessionSeq, seq, tasks, stats, settingsRev, reset:boolean}`——`sinceSeq` 早于保留窗口或会话已变时 `reset=true`，客户端整表重建。事件日志至少保留最近 1000 条或 5 分钟（以先到者为准）。
- **背压/合并**：状态变化立即发；进度/速度按 1 Hz 汇总；宿主侧可合批（UI 不可见时降为 5 Hz 或暂停投递，只保留状态变化）；事件队列超过上限（默认 256 条）时丢弃可合并的进度类事件并置 `coalesced=true`，状态类事件不得丢；必要时客户端 resync。
- **AIDL binder 限制与 JSON 成本**：Binder 单事务上限约 1 MB；AIDL 同步调用只传小信封（目标 ≤ 64 KB），列表/详情/日志等大载荷必须分页或事件推送，不在 binder 里传 fd（fd 只在 `:engine` 进程内使用）。JSON 序列化放引擎侧单线程批量/节流（进度 1 Hz），避免每次 tick 全量序列化；> 64 KB 的响应一律分页，禁止以「先序列化再看大小」的方式赌下限。
- **解析失败/未知字段/版本兼容**：客户端对未知字段**忽略并保留**、对未知事件类型忽略并记录计数、对未知错误码回落到 `E_INTERNAL` 文案；JSON 解析失败记诊断日志并触发一次 resync，连续 3 次失败进入 `degraded`。契约版本 `v` 只增；加字段保持 `v` 不变，语义破坏才升版；引擎对旧客户端 `minApi` 做能力协商（`engine.info.caps` + `contractVersion`）。
- 契约变更流程：改 `engine-api.schema.json` → 运行生成器重生成 Kotlin/ArkTS/Go 生成物 → 提交生成物 → CI 执行 `codegen --check`（陈旧即红）与 schema 兼容性检查；生成物与用例表同提交。
- UI 线程只做快照替换/差量归约，不做 I/O。

### 4.5 去掉本机 HTTP 后的变化

| 项 | 旧 | 新 |
|---|---|---|
| 启动就绪 | 端口 + token + probe 轮询（15s 上限） | `xd_create` 返回值；失败直接带错误码 |
| 状态同步 | UI 轮询 RPC | 推送事件 + 断档 resync |
| 安全面 | 设备内监听端口、token 落盘 | 无监听端口；进程内/进程间 Binder |
| 调试 | WebView DevTools | 引擎日志文件 + 桌面 RPC（远程场景）+ 诊断导出 |
| 引擎 RPC | 核心依赖 | 仅桌面/CLI/远程模式保留，移动端默认不启 |

---

## 5. 引擎嵌入式改造

### 5.1 改造点清单（对 Go 引擎）

| # | 改造 | 内容 |
|---|---|---|
| E1 | 新入口 `cmd/xdengine` | 从 `cmd/XDownload/mainRun` 抽出可嵌入的 `engine` 包：Options 注入 dataDir/workDir/logPath；不启 HTTP 服务、不装托盘、不跑自升级 |
| E2 | 新包 `internal/engineffi` | c-shared 导出：句柄、方法调用、订阅、释放；内部把方法路由到 `enginefacade` |
| E3 | 新包 `internal/enginefacade` | 领域门面：task/settings/queue/stats/events；与 aria2 RPC 解耦（RPC 继续做薄包装） |
| E4 | 路径参数化 | 全部落盘点在 `dataDir` 之下（配置、令牌、任务库、断点、日志、缓存）；禁用旧布局迁移逻辑（`docs/直连下载-Go引擎嵌入OHOS-设计稿.md` §2.5 的 P1–P12 清单即工作项） |
| E5 | 存储注入 | 引擎 I/O 走宿主回调 `open_write/close_file/delete_entry`（见 §6）；无回调时退回私有目录 |
| E6 | 密钥外置 | 请求头/Cookie/代理口令不落引擎明文；只存 `headersRef`，运行时通过宿主 `resolve_secret` 取（内存驻留） |
| E7 | 能力位 | 启动时按平台注入 capabilities；关闭 `exec` 类能力（yt-dlp、脚本、webhook、自升级、RPC 服务） |
| E8 | 事件层 | 1 Hz 进度合并、状态即时、每任务 rev、会话 seq、快照 resync；BT 详情（peers/files/connections/分片热力）按需拉取 |
| E9 | 关闭项清单 | 移动端：HTTP RPC（默认关，可开仅用于调试）、自升级、外部命令、托盘、旧 WebUI 服务；桌面行为不变 |
| E10 | 可测试性 | 契约一致性测试运行器（桌面跑 Go 直调，设备跑 JNI/NAPI），与 schema 校验同一套用例 |

**P1 只做最小契约集**：`engine.info/start/stop`、`task.add/list/get/action`、`queue.stats`、`settings.get/patch`、`events.subscribe/resync`、宿主存储 fd 回调（`open_write/close_file/delete_entry/commit_dir`）、最小事件集（`engine.state`、`queue.stats`、`task.upsert`、`task.removed`、`task.notify`、`settings.changed`），跑通 Android 一条真实链路（新建→下载→暂停→续传→完成→通知）。E1–E10 中与 BT/HLS/代理/校验/连接详情/小组件相关的部分（E6 完整密钥面、E8 BT 详情/分片热力/peers、`task.selectFiles`/`task.reorder`、HLS/代理/校验设置项、连接列表）后置 P4，不阻塞 P1 与 Alpha（见 §17.1、§17.4）。

### 5.2 C ABI（v1 草案）

```c
// xd_engine.h — 稳定 C ABI，只增不删；变更走 xd_abi_version
typedef uint64_t xd_handle;
typedef void (*xd_event_cb)(void* userdata, const char* event_json);

uint32_t    xd_abi_version(void);                 // 1
const char* xd_build_info(void);                  // 静态 JSON：引擎版本、commit、构建时间
xd_handle   xd_create(const char* config_json, const xd_host_ops* host_ops);
int32_t     xd_call(xd_handle h, const char* method, const char* params_json,
                    char** out_json, char** err_json);   // 0=成功；<0=传输/协议错
int32_t     xd_subscribe(xd_handle h, xd_event_cb cb, void* userdata, uint64_t* out_ticket);
int32_t     xd_unsubscribe(xd_handle h, uint64_t ticket);
void        xd_free(char* p);
void        xd_destroy(xd_handle h);              // 异步刷盘，宿主最多等 10s
```

```c
// 宿主回调（引擎调用；实现在 Android 的 EngineHost(JNI) / Harmony 的 C++ NAPI 垫片）
typedef struct xd_host_ops {
    void* userdata;
    int (*open_write)(void* ud, const char* target_ref, const char* rel_path,
                      int64_t size_hint, int* out_fd, char* err, size_t errlen);
    int (*close_file)(void* ud, const char* target_ref, const char* rel_path,
                      int fd, int commit, int64_t final_size);
    int (*delete_entry)(void* ud, const char* target_ref, const char* rel_path);
    int (*resolve_secret)(void* ud, const char* ref, const char* key,
                          char* out_value, size_t out_len);
} xd_host_ops;
```

约定：

- 所有 JSON 一律 UTF-8；响应信封：

  ```json
  { "v": 1, "ok": true,  "result": { } }
  { "v": 1, "ok": false, "error": { "code": "E_STORAGE_CAPABILITY", "retryable": false, "detail": "seek" } }
  ```

- 客户端**只按 `code` 做提示与分支**；`detail` 仅进日志；错误文案由客户端词条表映射（引擎不产 UI 文案）。
- `userdata` 必须原样回传；回调可在任意引擎线程被调用，宿主实现须线程安全。
- `xd_create` 失败返回 0；`xd_call` 在 `h==0` 时返回 `E_STATE`。
- ABI 稳定性：结构体只追加字段（带 size 参数），方法名保持稳定；破坏性变更升 `xd_abi_version`。
- **载荷上限**：`xd_call` 请求与响应 JSON 均 ≤ 64 KB；超过必须改为分页参数（`cursor`/`limit`）或订阅事件；引擎对超限返回 `E_PAYLOAD_TOO_LARGE`，宿主桥接层在发送前也做同样校验（双保险）。
- **超时/取消**：每个请求可带 `timeoutMs`（缺省 5000，上限 30000）与 `requestId`；超时返回 `E_TIMEOUT`；`engine.cancel {requestId}` 取消尚未完成的调用（返回 `E_CANCELLED`）；长操作（添加 BT 元数据、校验、导入导出）一律异步化：调用立即返回 id，进度走事件，结果走事件/轮询查询。
- **解析与兼容**：解析失败返回 `E_BAD_RESPONSE`（错误信封仍为最小合法 JSON）；未知字段忽略、未知事件类型计数；字段只增不删，删除/改义需升 `v`/`xd_abi_version`，引擎在 `engine.info` 报告 `contractVersion` 与 `minClientVersion`。
- **C ABI 测试**：`xd_call` 上限、超时、取消、重入、并发 8 线程调用、回调内重入（返回 `E_REENTRANT` 并计数）均进入桌面契约测试用例表（§13）。

### 5.3 方法与事件契约

**方法**

| 方法 | 参数要点 | 返回要点 |
|---|---|---|
| `engine.info` | — | `{version, abi, caps:[…], sessionSeq}` |
| `engine.start` | `{dataDir, workDir, logLevel, flags?}`（也可在 `xd_create` 配置里给） | `{state:"running"}`；幂等 |
| `engine.stop` | `{flush:true}` | `{state:"stopped"}`；幂等 |
| `task.add` | `{urls:[{url, kind?}], options:{targetRef?, relDir?, fileName?, headersRef?, proxyRef?, checksum?, conflict, startPaused?, connections?}}` | `{tasks:[{id, state, name?}]}` |
| `task.list` | `{filter:"all"|"active"|"waiting"|"paused"|"completed"|"failed", sort:{key,desc}, cursor?, limit?}` | `{items:[TaskSummary], total, rev}` |
| `task.get` | `{id, include:["files","peers","connections","segments","trackers"]}` | `TaskDetail` |
| `task.action` | `{ids:[…], action:"pause"|"resume"|"retry"|"remove", deleteFiles?:true}` | `{results:[{id, ok, error?}]}` |
| `task.update` | `{id, patch:{fileName?, headersRef?, proxyRef?, limitBps?, checksum?}}` | `{task}` |
| `task.selectFiles` | `{id, selected:[1,2,…]}`（BT 文件序号） | `{task}` |
| `task.reorder` | `{id, toIndex}` | `{ok}` |
| `settings.get` | `{group?}` | `{rev, values:{…}}` |
| `settings.patch` | `{rev, patch:{…}}`（rev 冲突 → `E_CONFLICT`） | `{rev, values}` |
| `queue.stats` | — | `{active, waiting, paused, speedBps, sessionDown, sessionUp}` |
| `events.resync` | `{sinceSeq?}` | `{seq, tasks:[TaskSummary], stats, settingsRev}` |
| `diag.info` | — | `{logPath, dataDir, diskFree, diskTotal}` |

**事件**

| 事件 | 载荷 | 频率 |
|---|---|---|
| `engine.state` | `{state:"starting"｜"running"｜"degraded"｜"stopping"｜"stopped"}` | 变化时 |
| `queue.stats` | `{active, waiting, paused, speedBps, upBps?}` | 活动时 1 Hz |
| `task.upsert` | `{task:{…}, changed:[字段名…]}` | 状态变化即时；进度 1 Hz |
| `task.removed` | `{id}` | 变化时 |
| `task.notify` | `{id, kind:"completed"｜"failed"｜"attention", code?}` | 变化时（宿主据此发通知，不驱动 UI 状态） |
| `settings.changed` | `{rev, changed:[key…]}` | 变化时 |
| `engine.warning` | `{code, detail?}`（磁盘将满、存储授权失效等） | 变化时 |

**领域模型（摘要）**

```json
TaskSummary {
  "id": "01J…", "rev": 42, "kind": "http|ftp|hls|bt|magnet",
  "state": "waiting|connecting|downloading|paused|verifying|completed|failed",
  "name": "ubuntu-24.04.iso", "totalBytes": 1932735283, "completedBytes": 1313671168,
  "speedBps": 2202009, "etaSec": 281, "connections": 8,
  "targetRef": "mediastore:downloads", "relPath": "XDownload/ubuntu-24.04.iso",
  "error": null, "verified": null,
  "createdAt": 1766000000, "startedAt": 1766000012, "completedAt": null
}
```

`TaskDetail` 追加：`files[]`（BT 文件列表/勾选）、`peers[]`、`connections[]`、`segments`（分片进度，用于热力条）、`trackers[]`、`avgSpeedBps`、`elapsedSec`、`sourceUrls[]`、`checksum{algo, expected, actual, status}`。字段口径与桌面详情页逐项对齐（旧 UI 方案 §1.2「任务详情」），不裁剪。

### 5.4 错误码（初始集合）

| code | 含义 | 客户端动作 |
|---|---|---|
| `E_STATE` | 状态不允许当前操作 | 刷新状态 |
| `E_NOT_FOUND` | 任务/设置项不存在 | 从列表移除 |
| `E_INVALID` | 参数不合法 | 表单定位 |
| `E_STORAGE_PERMISSION` | 目录授权失效/被撤销 | 引导重新选择目录 |
| `E_STORAGE_CAPABILITY` | 目标不支持随机写，已转暂存或需换目录 | 切换目标或走暂存 |
| `E_STORAGE_COMMIT` | BT 多文件目录提交失败（部分文件未公开，`work/` 保留） | 重试提交，不重下 |
| `E_STORAGE_EXPORT` | 导出到用户目录失败 | 保留源文件并提示重试/换目标 |
| `E_DISK_FULL` | 空间不足 | 腾空间提示 |
| `E_NETWORK` | 网络错误（可重试） | 显示可重试 |
| `E_LIMIT` | 并发/速度等受限 | 提示设置项 |
| `E_CANCELLED` | 用户取消或调用被取消 | 静默 |
| `E_TIMEOUT` | 调用超时 | 可重试提示 |
| `E_PAYLOAD_TOO_LARGE` | 载荷超过 64 KB 上限 | 改分页/事件（调用方缺陷，记日志） |
| `E_BAD_RESPONSE` | 响应解析失败 | 触发一次 resync，连续失败进 `degraded` |
| `E_UNSUPPORTED` | 当前平台关闭的能力 | 设置项隐藏 |
| `E_CONFLICT` | 版本冲突（settings rev 等） | 重拉后重试 |
| `E_INTERNAL` | 内部错误 | 日志 + 重试入口 |

### 5.5 能力位（移动端）

| 能力 | Android | Harmony | 说明 |
|---|---|---|---|
| http/https/ftp/hls/bt/magnet | ✅ | ✅ | 全保留 |
| 代理（http/socks5）、限速、校验 | ✅ | ✅ | 全保留 |
| 本机 HTTP RPC | 默认关 | 默认关 | 仅调试构建可显式开 |
| 自升级 | 关（应用层负责） | 关 | 见 §15 |
| yt-dlp/外部命令/下载后脚本/webhook | 关 | 关 | 沙箱与商店口径都不适合；设置项隐藏 |
| 托盘/桌面快捷方式/文件关联 | 关 | 关 | 以移动端形态替代（分享接收、通知） |
| 皮肤包 `.xtheme` | 关 | 关 | v2.x 评估 |

> 上表是 v2.0 最终能力面；交付切片以 §17.4 为准：P1/首个 Alpha 只交付 HTTP 单任务最小链路，BT/HLS/代理/校验/连接详情/小组件在 P4 补齐，但契约与能力位从 P0 起预留，避免二次改 schema。

### 5.6 生命周期与崩溃恢复（v1.1 明确停止条件）

**定义**：活动任务 = 处于 `waiting / connecting / downloading / verifying` 的任务；**`paused` 不算活动**；`completed / failed` 不算活动。

**Android 服务停止条件（替换 v1.0「全部暂停不杀引擎 + 空闲 60s 仍含糊」的表述）**

| 条件 | 判据 |
|---|---|
| 无活动任务 | 活动任务计数 == 0（含 `paused` 也不计） |
| 无前台绑定 | 没有处于 `started` 的 Activity 绑定（`Binder` 客户端计数 == 0 且 `startForeground` 已撤销） |
| 无用户即时操作 | 没有进行中的添加/删除/重试/安装等短操作（有则从操作结束重新计时） |
| 空闲宽限 | 以上三项同时满足并持续 60 s（新事件/新绑定立即取消计时）；到时 `stopForeground(REMOVE)` → 引擎刷盘（≤ 10 s）→ `stopSelf()` |
| 用户「全部暂停」 | 暂停态不计活动：若用户仍停留在 UI，绑定使服务继续存活；离开 UI 60 s 后服务停止、引擎刷盘退出；再次打开/继续时重新拉起并恢复暂停态任务 |
| 有任务但被系统回收 | 任务库已落盘（每 5 s 状态位图 + 状态变化即落盘）；下次拉起后按库恢复，不依赖服务常驻 |

**验收判据（A-LC）**：
- A-LC-1 活动任务为 0、无 UI 绑定，60 s（±5 s）后服务进程退出、通知撤销、日志出现 `stopSelf(reason=idle)`；60 s 内新任务到达则不退出。
- A-LC-2 用户点击「全部暂停」后停留在任务页：服务保持运行 ≥ 5 min（UI 绑定计数 >0）；按 Home 退出 UI 后 60 s 内服务停止；重新打开 App 后任务仍为暂停态，点继续可续传且校验一致。
- A-LC-3 正在下载时按 Home：前台通知保留、服务继续；绑定数归零但活动任务 >0，不触发空闲退出。
- A-LC-4 杀 `:engine` 进程：10 s 内自动重启 ≤ 2 次；第 3 次转 `degraded` 并出现「后台下载已中断，点此恢复」通知/横幅；点按后服务重启并续传。

**启动/崩溃/恢复/退出**：
- 启动：借 `filesDir` 下的 dataDir 拉起引擎 → 读库 → 恢复任务（有活动任务则进入调度）→ `engine.state=running`。
- 崩溃：Android `:engine` 服务进程崩溃由系统回收，服务 `onCreate` 内置重启策略（10 秒内最多 2 次，超过则转 `degraded` 并通知用户「后台下载已中断，点此恢复」）；进程死亡不丢任务库。
- 被系统杀（Android 后台限制/厂商省电）：回到前台或通过通知/小组件/重新打开应用时，恢复服务并从库里续跑；设置页与通知文案如实写明「系统可能随时停止后台下载，届时点按通知或重新打开应用即可继续」。
- 引擎 tick：事件推送频率与调度 tick 解耦；UI 侧对速度做 EWMA 平滑，避免数字抖动。

**Android FGS `dataSync` 限额（targetSdk 35 / Android 15+）**：
- 应用进入后台后 `dataSync` 前台服务在 24 小时窗口内有 6 小时累计运行上限（系统按实现版本执行，P0 W-04 在 CH-A 实测记录实际值）；到限时系统调用 `Service.onTimeout(startId, fgsType)`（`Service.onTimeout`，必须在该回调内处理，超时未停会被系统强停）。
- `onTimeout` 流程：立即落盘任务位图 → `stopForeground` → 置引擎为 `paused_by_system`（不丢任务）→ 发低优先级通知「系统已暂停后台下载，点此继续」（PendingIntent 指向 MainActivity 并携带 `ACTION_RESUME_FROM_TIMEOUT`）→ 服务退出（不触发崩溃重启）。用户点按后打开 App、重新 `startForeground` 并从断点续传；若用户已在 App 前台，则恢复时直接继续。
- 绑定/解绑：`MainActivity.onStart` 绑定并 `startService`（仅当有活动任务/恢复动作），`onStop` 解绑；绑定不自动把服务提升为前台；前台化只在活动任务存在或用户触发下载时调用 `startForeground`，无活动任务且无绑定时不驻留前台。
- **验收判据**：A-FGS-1 用 P0 实测的限额值做缩短模拟/仪器测试：触发 `onTimeout` 后 3 s 内任务落盘、通知出现且含「继续」按钮、服务停止、无 crash；点按通知 10 s 内恢复前台服务并续传（校验通过）。A-FGS-2 用户从通知/设置页手动暂停或全部完成后通知与前台服务撤销。A-FGS-3 24 h 窗口重置后（或用户重新前台后）可再次进入下载。
- **开机续传 UX**：`BOOT_COMPLETED` 只登记待续传并投递通知；**须用户打开 App 后才续传**（新系统限制从后台启动 `dataSync` FGS）。设置项文案固定为：「开机后需打开 XDownload 才能继续下载（系统限制后台自启）」，通知正文「有未完成下载，点此打开应用继续」，按钮「打开应用」。判据：重启设备后 5 min 内无自动 FGS 启动、通知可见；点按后 10 s 内开始续传。

**HarmonyOS 连续任务/后台限制（P0 W-04 实测后写死）**：
- 同一套口径：活动任务 >0 才申请连续任务/数据传输后台任务并显示常驻通知；无活动任务（暂停不计）且无 UI 前台时主动结束后台任务与通知。
- 系统回调取消/配额到期时：落盘 → `paused_by_system` → 通知「系统已暂停后台下载，点此继续」→ 用户点按后恢复。
- **实测结论口径**（§8.6、§13.5）：记录目标 API 版本、连续任务类型、是否允许后台长跑、单次/累计可运行时长、系统回调名称与触发时刻、杀进程后恢复行为；P0 给出数值表并锁定。P0 实测前，对外文案只写「支持后台下载，系统可能因省电策略暂停，重新打开应用可继续」，不承诺永久后台。

### 5.7 数据目录（示例）

```
filesDir/
  engine/                 # dataDir（引擎独占）
    db/                   # 任务库、断点位图、设置（格式由引擎持有，客户端只读契约）
    logs/engine.log       # 滚动（默认 4×1MB）
    work/                 # 暂存与未发布文件
  downloads/              # 旧版遗留（仅迁移读取）
  shared/                 # 共享暂存 → 发布（当目标为公共目录时）
```

- 客户端不解析引擎库文件；迁移只在引擎内部做（读取旧布局 → 转新布局，先备份）。
- 缓存与日志可一键清理；清理不影响任务续传状态。

---

## 6. 存储设计

### 6.1 抽象：StorageTarget

```
StorageTarget {
  ref: string            // "private" | "mediastore:downloads" | "saf:<tree-uri>" | "picker:<uri>"
  display: string        // 设置页展示（本地化名称由宿主翻译）
  caps: { seekableRandomWrite, rename, mkdir, multiFile, publicExport, commitDir, deletePublic }
}
```

- 引擎不认识 SAF/MediaStore/系统选择器，只认 `targetRef + relPath`，通过宿主回调拿到 fd。
- 宿主职责：解析 `targetRef` → 打开/创建文件 → 返回 fd（可 `pwrite`/`ftruncate`）→ 完成时提交元数据（MediaStore `IS_PENDING=0`）、失败时清理半成品。
- 能力探测：宿主打开后对 fd 做 `lseek`/`ftruncate(当前大小)` 探测；不支持随机写则返回 `E_STORAGE_CAPABILITY`，由任务层决定**转暂存**（下载到 `work/`，完成后由宿主导入目标）还是要求用户换目录。
- **BT 多文件目录原子提交**：多文件任务先写入 `work/<taskId>/`；全部文件完成且校验通过后，调用宿主 `commit_dir(target_ref, relDir, fileList)`——Android：私有目录内先写齐，再按目标（私有目录 rename / SAF 逐文件复制后校验 / MediaStore 逐文件 `IS_PENDING` 提交）执行；SAF/选择器无目录事务时按「先写临时名 → 全部成功后改名 → 失败删除临时名」的补偿事务，失败保留 `work/` 并置 `E_STORAGE_COMMIT` + 任务 `degraded`（可重试提交，不重下）。宿主返回已提交文件清单与失败清单，引擎据此更新任务状态；**不得**出现部分文件已公开、部分仍在暂存的「半完成但状态为完成」。

### 6.2 双端落点

| 场景 | Android | Harmony |
|---|---|---|
| 默认 HTTP 保存 | MediaStore Downloads（API 29+，`Download/XDownload/`），直接 fd 写入 | 应用私有 `filesDir/downloads/`；完成后「保存到文件」走系统文件选择器导出 |
| 用户选目录 | SAF 目录树（`ACTION_OPEN_DOCUMENT_TREE` + persistable 授权）；目录树内建文件 | 系统文件选择器（DocumentViewPicker）授权 URI + 持久化授权；按能力走直写或暂存 |
| BT 多文件 | 私有目录（`filesDir/downloads/<任务名>/`），完成后可整体导出到 SAF 目录 | 私有目录；完成后逐文件或整目录导出 |
| 旧版文件 | 迁移器读取 `filesDir/downloads`、`filesDir/xdownload` | 迁移器读取旧 `filesDir/downloads`、旧引擎数据 |

要点：

- 默认往公共目录写时，**下载过程中**文件对相册/文件管理器不可见（MediaStore `IS_PENDING=1`），完成后原子提交；避免半成品被别的应用读到。
- 权限最小化：不申请广泛存储权限（Android 走 MediaStore/SAF；鸿蒙走选择器）。授权被撤销/失效 → `E_STORAGE_PERMISSION`，任务转「需重新选择目录」的 paused 态，不静默失败。
- 文件名：引擎做清洗（禁 `..`、路径分隔符、控制字符、保留名），冲突策略在 schema 里枚举 `rename | overwrite | skip | ask`；`ask` 由宿主在开始前弹窗决定。
- 断点续传需要可定位的 fd：重开目标后校验已有长度/校验和元数据（ETag/If-Range 由引擎负责）；目标 fd 不支持随机访问时走暂存。
- **公共目录删除/导出判据**：删除任务时默认只删任务记录（`deleteFiles=false`）；用户勾选删除文件时，Android 通过 MediaStore `createDeleteRequest`（API 30+）或 SAF `DocumentsContract.deleteDocument` 删除自己创建的文件，宿主在系统确认后回传结果；无删除权限的文件列为 `skipped` 并提示用户手动处理，不把任务状态置为成功删除。导出：单文件走 `ACTION_CREATE_DOCUMENT`/SAF 复制（流式，不整文件进内存），多文件目录导出逐文件复制并校验大小/哈希；导出完成后目标文件必须在文件管理器可见；导出失败保留源文件并返回 `E_STORAGE_EXPORT`。
- **P0 数据基线核对**：写迁移器前先在 CH-A/CH-B 用只读命令核对旧版真实数据目录、DB 文件名/格式/版本（含 `filesDir/downloads`、`filesDir/xdownload`、旧引擎 dataDir/断点位图/设置/任务库），输出「旧数据基线表」并入库；未核对前迁移器只做原型，不进入 Beta。

### 6.3 直写 vs 暂存（决策表）

| 条件 | 策略 |
|---|---|
| 目标 fd 可随机写（lseek/ftruncate/pwrite 均通） | 直写目标 |
| 目标 fd 是流式（管道/云盘选择器）或权限只读 | 暂存 `work/` → 完成后宿主导入 |
| BT/多文件任务 | 先暂存私有目录；完成/暂停均可导出 |
| 磁盘剩余 < 预计大小 × 1.1（暂存需 ×2.1） | 提前 `E_DISK_FULL` 提示，不开始 |

### 6.4 旧数据迁移（先核对 → 整备份 → 校验 → 标记 → 失败回退）

- **前置**：P0 完成「旧数据基线表」（§6.2）；迁移器按实测格式实现，格式不明或校验不通过时直接转「保留旧数据 + 空库启动」，不做猜测式解析。
- 旧任务元数据：读旧任务库 → 生成新库条目（历史记录保留；可续传者若数据文件仍可定位、分片/校验信息可读则接续，否则置「已中断」，提供「重新添加」按钮并保留原链接）。
- 旧下载物：原地不动，或登记进新索引（`filesDir/downloads` 下文件列表展示）。
- **迁移流程（每步可验收）**：
  1. `backup`：迁移前对旧数据目录做**整目录备份**（含 DB、设置、任务库、断点文件；记录文件数、总字节、逐文件 SHA-256 清单），备份完成并回读校验一致才进入下一步；备份未完成保持原样退出。
  2. `migrate`：写新库并接续可续传文件；记录 `migration_id`、源/目标版本、开始/结束时间。
  3. `verify`：校验任务条数、可续传任务的文件长度与分片位图、设置项映射、历史记录条数；全部通过才写 `migrated` 标记（新库内 `meta.migration` + 文件 `migration.done`，含 `migration_id` 与源清单哈希）。
  4. `rollback`：任一步失败或用户回滚 → 删除/隔离新库与标记 → 用备份恢复旧目录（按备份清单逐文件校验 SHA-256）→ 清除迁移状态 → 以旧版可读形态退出；界面提示「旧数据仍在，已回退到迁移前状态」；回滚完成后复算备份清单，一致才算成功。
- 旧数据保留至少一个版本周期，由用户在设置页确认后才清理；清理前再次校验 `migrated` 标记。
- 验收判据：正常迁移（任务数/文件大小/断点一致 + `migrated` 标记）；构造损坏 DB/空间不足/中断三类故障，均能回退到旧数据且备份校验一致；回退后旧版可正常读取（Beta 前用旧安装包验证一次）。

---

## 7. Android 平台能力设计

### 7.1 工程与 SDK 基线（建议）

- Kotlin + Jetpack Compose + Material 3；`minSdk 29`（Android 10，Scoped Storage 标准形态，去掉 legacy 存储分支）；`compileSdk`/`targetSdk` 取构建时最新稳定版并逐项适配行为变更。
- 依赖：Compose BOM、Navigation Compose、Lifecycle/ViewModel、DataStore（仅 UI 偏好）、Glance（小组件）、Coroutines/Flow、Hilt（或手写 DI，规模不大时手写亦可）、Robolectric + Roborazzi（截图测试）、JUnit。
- 应用 ID 不变：`cn.xdownload.mobile`；版本号见 §15。

### 7.2 进程与服务

| 组件 | 职责 |
|---|---|
| `MainActivity` | 单 Activity + Compose 导航；处理分享 Intent、单实例 `onNewIntent` |
| `EngineService`（`:engine` 进程） | 绑定服务 + 前台服务；持有 EngineHost；数据中枢（快照、事件分发、通知、小组件推送） |
| `EngineHost`（JNI 垫片） | 加载 `libxdengine.so`（Go c-shared）；实现 `xd_host_ops`（存储、密钥）；事件 `AttachCurrentThread` 后回调到 Kotlin |
| `StorageResolver` | MediaStore/SAF 打开文件得到 PFD；提交/回滚；授权持久化 |
| `DownloadNotifier` | 进度/完成/失败通知，动作按钮直达服务 |
| `SpeedWidgetProvider` | Glance 小组件；读服务快照，不调引擎 |
| `ShareReceiver`/intent-filter | 接收 `ACTION_SEND` text/plain、`application/x-bittorrent`、m3u8 文本；转给 `MainActivity` |
| `BootReceiver` | 仅用户开启「开机续传」且存在未完成任务时投递；不直接拉前台服务（见 7.4） |

- AIDL 接口（草案）：`connect(IEngineEvents cb) → EngineInfo`、`call(method, params) → responseJson`（小载荷同步，**单次请求/响应 ≤ 64 KB**；大载荷走事件/分页，**Binder 事务上限约 1 MB，>64 KB 在桥接层即拦下并转分页**）、`subscribe()`/`unsubscribe()`。回调 `oneway`；跨进程 fd 用 `ParcelFileDescriptor` 只在服务内部使用（解析在本进程完成），不经 AIDL 传给 UI。JSON 序列化在 `:engine` 侧按事件批量/1 Hz 节流，避免高频全量序列化；AIDL 层不做业务解析，只转发信封。
- 绑定生命周期：`MainActivity` 前台 `bindService`（`BIND_AUTO_CREATE` 不拉起前台）；活动任务才 `startForeground`；`unbind` 后按 §5.6 停止条件判定退出。

### 7.3 通知

- 渠道：`progress`（低重要性、常驻、可静音）、`complete`（默认）、`error`（高）。
- 进度通知：整体速度 + 前 3 个任务合并进度 + 「暂停全部/继续」动作；任务数为 0 且服务将退出时撤销。
- 完成/失败通知：每任务一条（分组摘要），点击进详情；Android 13+ 在首次有活动任务时申请 `POST_NOTIFICATIONS`（先说明用途再弹系统框）。
- 前台服务类型：`dataSync`（需 `FOREGROUND_SERVICE_DATA_SYNC`）。适配 Android 15+ 的「dataSync 前台服务 6 小时/24 小时上限」：实现 `Service.onTimeout`，到限时落盘、停止前台并降级为 `paused_by_system`，通知提供「继续下载」按钮（用户动作触发重新前台化）；完整流程与验收判据 A-FGS-1/2/3 见 §5.6。P0 W-04 在 CH-A 记录系统实际限额与回调参数，用实测值更新本节。

### 7.4 后台与保活

- 前台服务在用户发起下载（添加/继续/通知动作）时启动；电量优化、厂商后台限制通过设置页「后台下载提示」引导用户手动设置，不强行跳白名单页。
- 开机续传：`BOOT_COMPLETED` 广播里只做轻量记录/投递通知，不直接启动 `dataSync` 前台服务（新系统对开机拉 FGS 有限制）；**需用户打开 App 后**才续跑。设置项文案固定为「开机后需打开 XDownload 才能继续下载（系统限制后台自启）」，通知为「有未完成下载，点此打开应用继续」+「打开应用」按钮；判据见 §5.6（重启后无自动 FGS、通知可见、点按后 10 s 内续传）。
- 断网/切网：监听 `ConnectivityManager`；仅 WiFi 模式下切到计费网络 → 暂停新连接并通知；网络恢复 → 按设置自动/询问继续。
- 低电量（<15% 未充电）提示暂停大任务；存储将满在开始前与下载中各提示一次。
- 锁屏/Doze：前台服务 + 下载必需的网络唤醒即可；不依赖定时轮询唤醒。

### 7.5 分享接收与深链

- `ACTION_SEND`（text/plain、x-bittorrent、m3u8 文本）→ 解析 URL/magnet/种子（种子文件内容在壳侧算 info-hash 转磁力，沿用旧经验）→ 打开「新建任务」底部弹层预填。
- 若 Activity 正在二级页/设置页：先回到根再弹层（旧事故：sheet 被二级页压住）。
- 剪贴板提示：仅当页面处于新建弹层时显示「检测到链接，点此填入」；用户点击才读取，不静默读。

### 7.6 权限清单（最小集）

`INTERNET`、`ACCESS_NETWORK_STATE`、`FOREGROUND_SERVICE`、`FOREGROUND_SERVICE_DATA_SYNC`、`POST_NOTIFICATIONS`、`WAKE_LOCK`、`VIBRATE`、`RECEIVE_BOOT_COMPLETED`（仅当实现开机续传）、`REQUEST_INSTALL_PACKAGES`（仅当启用应用内 APK 更新；自有站点分发时）。存储不申请宽权限。

---

## 8. HarmonyOS 平台能力设计

### 8.1 工程基线

- Stage 模型，ArkTS 严格模式（禁 `any`/`as any`），ArkUI 声明式 UI + 状态管理 V2（目标 API 版本对应写法）。
- 应用标识沿用：`bundleName = cn.xdownload.mobile`（与旧版一致才能原地升级）。
- SDK 与 API 基线在 P0 锁定：取当前真机（Mate 60 Pro）系统版本对应的最低可用 API；下文能力名按平台概念写，最终以锁定 API 的官方接口核对（P0 输出一页「API 对照表」）。

### 8.2 引擎与桥

- 引擎库 `libxdengine.so`（Go c-shared，OHOS 工具链编）+ NAPI 垫片 `libxdengine_napi.so`；`entry/libs/arm64-v8a/` 或 CMake 产出（按 hvigor 能力选定一个方式并在 P0 固化）。
- NAPI 桥：`engineStart(config)`、`call(method, params)`、`subscribe(cb)`、`unsubscribe(ticket)`；事件用 `napi_threadsafe_function` 回投 ArkTS 线程（编译级可行性已验，运行期 P0 验证）。
- 是否可用「独立引擎进程」：P0 W-01 评估（锁定 API 的 ChildProcess/原生子进程能力、独立沙箱/信号隔离、跨进程事件通道成本、崩溃恢复与安装包增量），输出可行性结论与 PoC；可行则采用与 Android `:engine` 同构的独立进程，不可行则同进程 + 心跳/重启恢复并把风险写入 §18 R1。

### 8.3 后台与通知

- 下载期间申请**连续任务/数据传输类后台任务**并显示常驻通知（权限 `ohos.permission.KEEP_BACKGROUND_RUNNING` 等按 API 核对）；系统回调取消/资源受限时保存状态并提示。
- 与 Android 统一停止口径（§5.6）：活动任务（waiting/connecting/downloading/verifying）> 0 才保活；暂停不计活动；无活动任务且无 UI 前台 → 结束后台任务与通知。
- 通知：进度通知（合并），完成/失败通知（WantAgent 点按直达详情）；通知权限在首次开始下载时申请。
- 后台被系统终止后：任务库保留，重新打开应用自动恢复。
- **系统限制实测口径**：P0 W-04 在 CH-B 记录连续任务类型/配额、后台可运行时长、系统回调名称与触发时刻、杀进程后恢复行为、低电量/锁屏影响；结果写入本节「实测结论表」并锁定 §5.6 文案与 §13.5 混沌判据。实测前只承诺「可恢复」，不承诺永久后台。

### 8.4 存储与分享

- 默认私有目录 `filesDir/downloads`；「保存到文件」用系统文件选择器导出；如需长期目录授权（用户选中目录后持续写入），使用可持久化授权的 URI 并做随机写能力探测（§6）。
- 分享接收：EntryAbility `onCreate`/`onNewWant` 读 Want 参数（文本链接、文件），转「新建任务」弹层；后台冷启路径同样覆盖。
- 卡片：FormExtensionAbility 2×2 速度/进度卡；数据来源与 Android 同构（服务快照），刷新受系统周期限制（30 分钟级别）时用应用侧推送补充，节流不触发频繁刷新。
- 无开机自启、无后台拉起任意组件。

### 8.5 权限（最小集）

`ohos.permission.INTERNET`、`ohos.permission.GET_NETWORK_INFO`、`ohos.permission.KEEP_BACKGROUND_RUNNING`、`ohos.permission.VIBRATE`、通知相关权限（按 API 名称核对），以及文件选择器所需的系统能力（不申请广泛文件权限）。

---

### 8.6 鸿蒙运行时 R1 量化 spike（P0 W-01，go/no-go）

**目标**：在目标真机（CH-B，锁定 API）上验证 Go c-shared 引擎（`libxdengine.so` + NAPI 垫片）运行期是否满足 v2.0 的可靠性与稳定性要求。P0 固定 2 周，先跑功能/恢复项，再跑长稳项；任何一项在 P0 内未完成按不通过处理，不默认放行。

**测试项与阈值（初值；标注「待 P0 首轮实测后锁定」——首轮测完后由 LEAD 确认锁定值并回写本表与 §13.3，锁定前不据此对外承诺）**

| # | 测试项 | 方法/夹具 | 量化判据（初值） | 性质 |
|---|---|---|---|---|
| H-01 | `xd_create`/`engine.start` | 冷启 + 热启各 20 次；本地 fixture | 成功率 20/20；冷启 `create` p95 ≤ 1.0 s、热启 ≤ 300 ms；无 native crash/异常信号；`engine.info` 可读 `abi/caps/version` | 必须 |
| H-02 | 多任务并发 | 4 个 HTTP 任务（Range 夹具），持续 5 min | 4/4 完成且 SHA-256 校验一致；无崩溃；总吞吐 ≥ 单任务基线的 1.5×（基线现场记录） | 必须 |
| H-03 | BT/磁力 | 本地多文件种子（fixture），下载完成 | 元数据获取 ≤ 60 s（局域网 fixture）；文件完整、校验一致；`paused/resumed` 后仍一致 | 必须（功能可达） |
| H-04 | HLS | 本地 m3u8（≥10 段） | 分段全部下载并合并，输出与源一致；耗时 ≤ 2× 媒体时长（本地 fixture） | 必须 |
| H-05 | 暂停/续传 | 单任务 20 次暂停/续传（每次 3–8 s） | 20/20 续传成功；累计下载字节不重复计数；最终 SHA-256 一致；无整文件重下 | 必须 |
| H-06 | 杀进程恢复 | `hdc shell aa force-stop`（或等效 kill）10 次，间隔 3 s 重启 App | 10/10 拉起成功；任务恢复率 ≥ 9/10（未恢复项可在 UI 重试）；已下载数据校验 0 损坏；恢复耗时 ≤ 3 s | 必须 |
| H-07 | 1 GB 下载 | 本地 fixture 1 GB 文件，单任务 | 完成且 SHA-256 一致；耗时 ≤ 8 min（即 ≥ 2.1 MB/s 下限，现场记录实测值）；峰值 RSS ≤ 220 MB；无崩溃/ANR | 必须 |
| H-08 | ≥30 min 长稳 | 降速/循环下载 30 min（可多任务交替） | 连续运行 ≥ 30 min 无崩溃、无系统强杀；RSS 增长 ≤ 15%；线程数峰值 ≤ 64 且结束时回落至基线 ±10%；fd 无单调增长（结束 ≤ 起始 + 2） | 必须 |
| H-09 | 内存与线程 | 空闲 / 1 任务 / 4 任务三态各 5 min | 空闲 RSS ≤ 40 MB；1 任务 ≤ 150 MB；4 任务 ≤ 220 MB；线程峰值 ≤ 64；无 native 内存持续增长 | 必须（阈值可调） |
| H-10 | `engine.stop`/重启 | 20 次 stop→start 循环 | 20/20 成功；单次 stop 落盘 ≤ 2 s、start ≤ 1.5 s；重启后任务/设置一致；无残留线程/句柄 | 必须 |
| H-11 | 独立进程隔离可行性 | 评估 ChildProcess/原生子进程 API | 能建立独立进程并完成 H-01+事件通道；若可行给 PoC 与增量包体/内存/延迟数据；不可行给代码/API 依据 | 评估项（决定 D5 鸿蒙形态） |
| H-12 | 后台/连续任务限制 | 见 §8.3（W-04） | 数值实测结论表（可后台时长/回调/恢复），锁定 §5.6 文案 | 必须 |

**go/no-go 判定**：
- **GO**：H-01–H-10 全部「必须」项通过（长稳 H-08 必须完整跑满 30 min），且无未定位的 native crash/系统沙箱强杀；H-11 有明确结论（可行/不可行均可 GO，但形态按结论定）；H-12 有实测数值。
- **NO-GO**：任一必须项在 P0 内出现崩溃/系统限制导致主链路不可用（如 `xd_create` 失败、kill 后未能恢复、长稳 < 30 min、1 GB 下载数据损坏），或在 P0 结束时必须项仍未完成。
- P0 结束时把原始数据（命令、日志、时间、RSS/线程采样、校验值）归档到 `mobile/docs/p0/harmony-r1/`，由 LEAD 评审后给 go/no-go 结论；**P0 未过不硬推双端 UI**。
- **阈值锁定**：上表初值为评审基线；P0 首轮实测后按「实测值 ± 裕量」锁定一次，锁定记录附在归档目录 `thresholds.json`，同时回写 §13.3。

**不达标时的退路（R1 触发）**：
1. **仅鸿蒙保留旧「网关代下」形态**：Android 按本方案继续；鸿蒙 v2.0 期间保留旧网关远程下载能力，不新造第二套引擎。
2. **不长期双轨、v2.0 内收口**：退路只到 v2.0 收口；v2.0 发布说明写明鸿蒙形态、限制与后续计划（等平台运行期能力或新方案），不在 v2.0 之后无限期并行维护两套下载栈。
3. **新 UI 不隐藏旧网关页**：若鸿蒙仍提供新 UI 外壳，必须在任务页顶部/设置页提供常驻「网关模式」提示（当前由哪台电脑/服务器代下、连接状态）、旧网关入口在设置中可见、首次进入给迁移说明（如何切换/导入旧任务）；不得把旧网关页做成隐藏页或仅供深链进入。
4. **P0 未过不硬推双端 UI**：鸿蒙 UI 工作暂停在桥接/验证层，不并行投入完整 ArkUI 页面；Android 单端优先出可用包。

## 9. 信息架构与页面设计

### 9.1 导航

```
根：底部 Tab（任务 | 我的） + 中央 FAB（新建下载）
任务 → 任务详情 → 连接列表 / Peer 列表 / 分片热力
FAB → 新建任务（bottom sheet）→ [BT] 选文件（sheet）
我的 → 设置分组 → 二级页：下载 / 网络与代理 / BT / 通知与后台 / 外观 / 存储 / 关于与更新
      → 反馈 / 许可证
```

返回键/手势的统一规则：弹层开 → 关弹层；选择态 → 退出选择；详情 → 列表；根页面双击退出/交给系统。

### 9.2 任务页（默认 Tab）

```
┌───────────────────────────────┐
│ XDownload        [⏸全部] [⋮]  │
│ 总速度 2.4 MB/s · 3 个任务     │  ← 汇总条（可点击进活动详情）
│ [全部][进行中 3][已暂停 1][已完成 12][失败] ← 横向筛选 chips（带计数）
│ ┌───────────────────────────┐ │
│ │ ▓▓▓▓▓▓░░░░ 68%   file.zip │ │  ← 卡片：名称/进度/速度/ETA/大小
│ │ 2.1 MB/s · 剩余 4:32   ⋮  │ │
│ └───────────────────────────┘ │
│ …                             │
│                              ＋ │  ← FAB 新建
│  [任务]            [我的]      │
└───────────────────────────────┘
```

- 卡片信息层级：名称（最多两行）→ 进度条/百分比 → 速度、ETA、已完成/总量（等宽数字）；状态徽标（等待/校验中/已暂停/失败/已完成）。
- 操作：点击进详情；`⋮` 菜单（暂停/继续、复制链接、重试、删除）；左滑快捷操作（暂停/继续 + 删除，删除二次确认）；长按进入多选态（全选、暂停、继续、删除、摘要条显示总速度/总大小）。
- 排序：名称/创建时间/进度/大小/速度；下拉刷新触发 resync；空态简插画 + 引导按钮；首载骨架屏。
- 大数据量：列表分段取数（cursor），UI 虚拟化，避免一次 1000 条进内存。

### 9.3 任务详情

- 头部：名称 + 状态徽标；大进度（百分比 + 进度条 + 速度/ETA）；主操作按钮（暂停/继续/重试）+ 溢出菜单（删除、复制链接、分享）。
- 指标格：已下载/总量、平均速度、已用时长、连接数（BT 再加 种子/Peer 数）。
- 速度曲线：最近 60 次采样（1 Hz）折线，无数据时占位态。
- BT：文件列表（可勾选，`task.selectFiles`）、Peer 列表、Tracker 列表。
- 分片：热力条（段完成度）；连接列表：健康度色点 + 地址 + 下行速度，点开看来源/上下行/状态。
- 信息行：下载链接（长按复制，完整换行不截断）、保存位置（点按打开/定位）、创建时间、校验状态。
- 错误态：错误码映射的本地化文案 + 「重试」「查看日志」入口。

### 9.4 新建任务（bottom sheet）

- 输入：多行 URL（每行一个；支持 http/https/ftp/magnet/.torrent 链接）；粘贴自动识别；剪贴板提示条。
- 选项（默认折叠）：保存位置（默认展示当前目标，点击选）、重命名、请求头、代理、校验值、同名冲突（重命名/覆盖/跳过/询问）、立即开始/稍后开始。
- BT/磁力：提交后进入元数据获取 → 打开文件选择列表（全选/全不选/按大小筛选），确认后开始。
- 提交结果：部分成功/部分失败逐行提示，失败原因映射错误码；成功则关闭弹层回到任务页并滚动定位新任务。

### 9.5 我的 / 设置

| 分组 | 字段（首版） |
|---|---|
| 下载 | 默认保存位置、同名冲突策略、同时下载数、单任务连接数、最小分段大小、全局限速、单任务限速、自动校验、坏块重拉 |
| 网络与代理 | 仅 WiFi 下载（开关 + 计费网络确认）、代理（类型/地址/端口/认证）、TLS 证书校验（严格默认；任务级豁免需显式开启并警示） |
| BT | DHT、监听端口（自动/固定）、做种开关、分享率/做种时长上限、上传限速 |
| 通知与后台 | 进度通知、完成通知、失败通知、震动反馈、开机续传（Android）、后台下载提示/电池优化引导 |
| 外观 | 主题（浅/深/跟随系统）、语言（自动/简中/繁中/English/한국어）、字号跟随系统 |
| 存储 | 已用/可用空间、清理缓存、清理日志、打开保存目录（平台允许时） |
| 关于与更新 | 版本（应用+引擎）、检查更新（平台口径见 §15）、官网/反馈/许可证 |

- 每个设置项：标题 + 当前值摘要 + 说明副文案（词条化）；控件按类型：switch、stepper、slider+数字、单选、选择器、只读态。只读时刻（如「开机续传由系统限制，当前为手动恢复」）照实写。
- 平台差异项在另一端隐藏（由能力位/平台判断驱动，不画空项）。

### 9.6 启动、引导与边界态

- 启动页：品牌光晕 + 就绪进度；引擎起不来 → 错误页（重试 / 查看日志 / 导出诊断）。
- 首次运行：简要说明（本地引擎、存储位置选择、通知权限时机说明）→ 直接可用（不设强制登录）。
- 权限被拒：功能降级说明 + 去设置入口。
- 全局异常页：引擎 `degraded` 时的持续横幅（「后台下载已中断，点击恢复」）。

---

## 10. 设计系统

### 10.1 Token（单一来源 → 生成 Compose Theme / ArkTS Token）

品牌主色与关键 token 沿用旧手机版规范（`docs/XDownload手机版UI设计方案.md` §4.1）：

| 语义 | 浅色 | 深色 |
|---|---|---|
| primary（品牌紫，主按钮/进度/选中） | `#8B5CF6` | `#8B5CF6` |
| onPrimary | `#FFFFFF` | `#FFFFFF` |
| 主色文字（浅底强调） | `#6D28D9` | `#C4B5FD` |
| accent（成功/进度底座，强调绿） | `#22C55E`（文字档 `#15803D`） | `#22C55E` |
| background | `#F6F7F9` | `#0F1115` |
| surface | `#FFFFFF` | `#171A20` |
| surfaceVariant（次级面/输入底） | `#EEF0F4` | `#20242C` |
| text | `#1C1E21` | `#E5E7EB` |
| muted | `#6B7280` | `#9CA3AF` |
| divider | `rgba(0,0,0,.08)` | `rgba(255,255,255,.08)` |
| warning | `#F0961E`（文字档 `#B45309`） | `#F0961E` |
| error | `#E05A5A`（文字档按 AA 核验） | `#F87171` |
| 主按钮渐变 | `linear-gradient(135deg,#8B5CF6,#22C55E)` | 同左 |

- 生成物：`XdColors.kt` / `XdTokens.ets` 等由 `tokens.json` 生成；实现期用脚本核验正文对比度 ≥ 4.5:1、大字号与图形 ≥ 3:1。
- 尺寸/间距：4 的倍数（4/8/12/16/24/32）；圆角 8/12/16/pill；触控目标 ≥ 48dp（Android）/ ≥ 44vp（鸿蒙）；最小字号 12。
- 字体：系统默认（Roboto / HarmonyOS Sans），数字等宽（`tabular-nums`/`fontFeatureSettings`）；字号缩放跟随系统，布局不破。
- 动效：标准 200–300ms；进度条不重排；尊重「减弱动效」设置。
- 形状/图标：线性图标集，同一套 SVG 源导出两端资源；应用图标沿用同源品牌资产（旧规范 §4.4）。

### 10.2 组件清单（两端同名同语义）

`XdAppBar`、`XdSegmentedFilter`（可滚动 chips）、`TaskCard`、`ProgressBar`、`SpeedSparkline`、`StatusBadge`、`XdBottomSheet`、`XdSettingsRow`、`XdSwitchRow`、`XdStepperRow`、`XdListSection`、`EmptyState`、`SkeletonCard`、`XdToast/Snackbar`、`XdConfirmDialog`、`XdErrorState`、`XdFab`、`XdNavBar`。

组件只接收语义参数，不接收业务实体；页面通过 ViewModel/Store 把领域模型映射为 UI 状态。

### 10.3 主题

浅色 / 深色 / 跟随系统；系统主题变更即时生效（Android `isSystemInDarkTheme`；鸿蒙按配置变化回调）；`force-dark` 不做。启动不白屏/不黑闪：启动页背景跟随主题（主题从 DataStore/preferences 同步读取，异步读完成前不闪错色）。

---

## 11. 国际化、无障碍与适配

### 11.1 语言

- 词条源：`locales/{zh-CN,zh-TW,en,ko}.json`（与桌面词条库同源维护或从桌面词条合并，键集合全等门禁）。
- 生成：Android `strings.xml` + 运行时格式化；鸿蒙 `string.json`（对应资源目录）+ 格式化函数。占位符 `{name}` 统一语法；复数用各平台 plurals 生成（仅 en 需要时）。
- 仅 `code` → 文案的映射表放 `errors.json`（四语言）。
- 长度预算 lint：按钮/标签/标题的字符数上限（en 标题 ≤ 32、按钮 ≤ 16 起步，实测后收紧）；四语言截图矩阵验收。
- 截断规则：文件名/地址允许单行省略；URL、错误详情、日志必须完整可滚动；数值禁止截断。

### 11.2 无障碍

- 所有可点元素带语义标签（Android `contentDescription`/`semantics`；鸿蒙 `accessibilityText`）；进度控件报告百分比与状态；开关报告开关态。
- 焦点顺序 = 视觉顺序；弹层焦点陷阱与关闭后焦点恢复。
- 支持系统字体放大到 200%：关键页面（任务列表、详情、设置、新建）逐项走查；超长文本可滚动。
- 触控目标、对比度、颜色不作为唯一状态指示（状态另有文字/图标）。

### 11.3 适配矩阵

- 宽度：360 / 412 / 430 dp；折叠屏展开（793×1287 类）走两栏详情（任务列表 + 详情）可选增强，首版按单栏自适应即可。
- 横竖屏：竖屏为主；横屏不崩、不丢状态；详情页允许横屏。
- 语言 × 主题 × 字体缩放：自动化截图矩阵（§13）。

---

## 12. 工程结构与规范

### 12.1 仓库建议

```
XDownload/
  mobile/                              # 新手机端全部代码（不动旧壳目录，旧壳冻结）
    contracts/
      engine-api.schema.json           # 方法/事件/领域模型 JSON Schema（2020-12）
      errors.json                      # 错误码 → 四语言 key
      tokens.json                      # 设计 token
      locales/{zh-CN,zh-TW,en,ko}.json # 词条源（或指向桌面源并合并）
      generated/                       # 生成物（Kotlin/ArkTS/Go 结构），CI 校验不陈旧
    engine/                            # Go：cmd/xdengine、internal/engineffi、internal/enginefacade
    android/
      app/                             # Application、MainActivity、导航
      core/{contract,engine,data,design,ui,testing}/
      feature/{tasks,taskdetail,addtask,settings,about,widget}/
      platform/{storage,notify,background,share,update,connectivity}/
    harmony/
      entry/ 、 commons/{contract,engine,data,design}/ 、 features/{…}/ 、 platform/{…}/
    tools/
      codegen/                         # schema → Kotlin/ArkTS；locales → resources；tokens → theme
      fixture-server/                  # 本地 HTTP/FTP/BT 测试夹具（桌面跑）
      contract-runner/                 # 契约一致性用例（桌面 + 端上）
    docs/                              # ADR、API 对照表、测试记录
  internal/…                           # 既有 Go 引擎（E1–E10 在此改造）
  scripts/                             # 构建、发布与旧流程脚本（保持不动或新增 mobile 专用）
```

### 12.2 契约与生成

- `engine-api.schema.json` 为唯一真源：方法（request/response）、事件、错误码、字段可空性与单位（字节/秒/毫秒/SI 或二进制单位写死）。
- 生成器：Kotlin（kotlinx.serialization data class + sealed 事件）、ArkTS（interface + 类型守卫）、Go（可选：结构体用于自测）。生成物入库，CI `codegen --check` 校验**陈旧即红**；任何 schema 改动必须同提交重生成产物与用例表。
- 校验：契约测试用例（同一份 JSON 用例表）在桌面直调 Go、Android 经 JNI、鸿蒙经 NAPI 三处跑；返回结果按 schema 校验。**验证替身的形状由同一 schema 生成**，避免手工 mock 漂移（工作区已有实证教训：桩形状与真实门面不一致会制造假绿）。
- 兼容/容错策略详见 §4.4/§5.2：未知字段忽略、未知事件计数、解析失败触发 resync 并进诊断日志、`v`/`xd_abi_version` 只增、`engine.info` 报告 `contractVersion/minClientVersion`；桥接层对 >64 KB 载荷在发送前拦下。
- CI 检查项：schema 合法性、四语言错误码键集合、生成物 diff（`--check`）、旧 schema 到新 schema 的兼容性（字段删除/类型变更/枚举收窄即红）。

### 12.3 编码与工程规范

- Android：ktlint + detekt（或 Android Lint 必选项）；包结构按功能，不按层堆类；ViewModel 不持有 Context；禁止在主线程 I/O；协程作用域与生命周期绑定。
- Harmony：ArkTS 严格模式；单文件 ≤ 400 行（旧 `Index.ets` 58KB 的反面教材）；逻辑放 store/service，页面只做渲染与事件转发。
- 两端共同的红线：UI 不解析引擎文件、不直连引擎的 HTTP RPC、不各自持久化任务状态、不各自定义错误码、不硬编码文案。
- 日志：统一 logger（端侧 tag + 级别），隐私字段脱敏；诊断导出一键打包（脱敏后的引擎日志 + 应用版本 + 设备信息）。

---

## 13. 测试与质量门

### 13.1 测试金字塔

| 层 | 内容 | 运行位置 |
|---|---|---|
| 契约 | schema 校验 + 同一用例表三端跑 + 载荷上限/超时/取消/未知字段/版本兼容用例 | CI 桌面 + 模拟器（真机只做最终确认） |
| 引擎单测 | 既有的 Go 单测 + 新增 facade/存储/事件测试 | CI |
| 端侧单测 | Kotlin JVM（归约、格式化、错误映射、状态派生）；ArkTS localTest | CI |
| 组件/截图 | Compose + Roborazzi；ArkUI 截图/布局测试；四语言 × 双主题 × 360/412/430dp 矩阵入 CI（Roborazzi + ArkUI 截图任务，基线图入库） | **CI（模拟器/预览渲染）**；真机只抽查确认 |
| 存储集成 | MediaStore/SAF/Picker 用例（授权撤销、空间不足、fd 能力、暂存回退、BT 目录原子提交、公共目录删除/导出） | 桌面模型测试 + 模拟器先覆盖；真机确认 |
| 端到端 | 从 UI 添加 → 下载 → 暂停/继续 → 完成 → 通知 → 打开文件；双端同一套验收脚本与功能矩阵（对齐旧 UI 方案 F1–F9） | 模拟器/夹具先跑；真机确认 |
| 混沌 | 杀进程、断网/切网、存储满、后台被杀、重启续传（次数与判据见 §13.5） | 桌面/模拟器先演练；真机按窗口确认 |
| 安全 | 导出组件检查、日志脱敏、明文存储扫描、依赖审计 | CI + 人工复核 |

**测试原则（v1.1）**：①真机窗口只做**确认**，不做试错——判据、脚本、预期值在窗口外写死并先在桌面契约/夹具/模拟器跑通；②双端共用一份功能矩阵与验收脚本（脚本参数化通道/包名），F1–F9 映射见 §19；③任何测试结果记录命令原文、设备/模拟器、版本/哈希、开始结束时间与退出码。

### 13.2 夹具

- `fixture-server`：可配置 HTTP 服务（Range 支持/不支持、分片限速、偶发 500、ETag 变化、重定向、Content-Length 缺失、HLS 切片），FTP 小样本、BT 种子（含多文件）、HLS 10 段样例、1 GB 大文件生成器。桌面 CI 与模拟器直连；真机通过局域网/SDK 端口转发访问（真机走通道审批，遵守工作区真机规则）。
- 所有夹具返回的真实结构必须与 schema 一致；夹具数据只作为数据。
- 夹具版本与用例表一同入库，契约 runner 同时产出 JSON 结果（机器可比对），供 CI 与双端共用。

### 13.3 性能与可靠性预算（初始目标，P0 实测后锁定）

**测量规则（强制）**：所有性能基准先**丢弃前 N 次（warmup，N ≥ 2）**再统计；报告必须记录 `Runs`、`Warmup`、采样环境（设备/模拟器、CPU 负载、有无并行构建/编译进程）、每次原始值与中位数/p95；不满足则结果不作锁定依据。波动 > 20% 时先加 warmup 复测，再查测量机负载，最后查被测端。

| 指标 | 目标（P0 实测后锁定） | 测量口径 |
|---|---|---|
| 冷启动（桌面图标 → 任务列表可交互） | 中端机 ≤ 1.0 s（引擎就绪 ≤ 0.6 s，列表骨架先出） | `Runs≥10, Warmup=2`，取 p95 |
| 1000 任务列表滚动 | 掉帧率 < 1%，内存增量 < 30 MB | 自动滚动脚本，`Runs=5, Warmup=1`（UI 基准 warmup 记 1 次冷启另计） |
| 4 个并发任务稳态内存（RSS） | ≤ 220 MB（与 §8.6 H-09 同口径；10 任务另测不设硬门槛） | 5 min 稳态采样，`Runs=3, Warmup=1` |
| 崩溃无感率（崩溃会话占比） | < 0.5% | Beta 崩溃统计 + 混沌样本 |
| 断点可靠性 | 杀进程/断网各 100 次：任务恢复率 ≥ 99%，校验 0 损坏 | 见 §13.5 混沌矩阵（自动化 + 模拟器先跑） |
| 下载体积 | arm64 单 ABI APK ≤ 30 MB；安装后 ≤ 60 MB；HAP 增量在 P0 后定 | 构建产物体积记录 |
| 空闲耗电 | 无活动任务时无后台进程/无定时唤醒（Android 服务按 §5.6 空闲宽限退出） | 空闲 10 min 的进程/唤醒/电量采样 |

### 13.4 发布门（红测试不发版）

1. 契约 schema 校验 + 生成物陈旧检查（`codegen --check`）+ 兼容性检查通过；
2. 引擎单测 + 契约一致性（三端）+ 载荷上限/超时/取消/未知字段用例通过；
3. 端侧单测 + 截图矩阵（4 语言 × 2 主题 × 360/412/430dp）**在 CI 中通过**（Roborazzi / ArkUI 截图任务，基线图入库）；
4. 双端同一套验收脚本与功能矩阵（对齐 F1–F9）通过；真机确认矩阵（Android CH-A / 鸿蒙 CH-B，走通道审批与收尾规定）全过；
5. 混沌用例（§13.5 次数）通过并留记录；
6. 构建产物哈希清单 + 脱敏检查（编译期路径不得带用户名/工作区名，依据工作区既有规则）通过；
7. 签名连续性核查完成（旧包证书对照 + 覆盖安装实测）；OTA 清单 `manifest.json` + `.sig` 回读通过、防降级用例通过；迁移/回滚演练至少 1 次；
8. 性能基准带 warmup/Runs 原始记录；§13.3 指标已锁定（或单项单列未验证并说明）；
9. 未验证项单列文件，不混入「已通过」。

### 13.5 混沌用例（次数与判据）

| 场景 | 次数 | 注入方式 | 判据 |
|---|---|---|---|
| 杀引擎进程（Android `:engine` / 鸿蒙同进程模拟） | 100 次（真机确认抽 10 次，其余模拟器/桌面） | 随机时刻 SIGKILL/force-stop 后重启 | 恢复率 ≥ 99%；已下载数据校验 0 损坏；重启 ≤ 2 次自动拉起，超过进 `degraded` 且可手动恢复 |
| 断网/恢复 | 100 次（真机确认 10 次） | 关闭/打开网络接口或夹具断连 | 恢复率 ≥ 99%；不出现错误计数/重复写入；校验一致 |
| 切网（WiFi↔蜂窝） | 20 次 | 设置切换开关触发 | 遵循「仅 WiFi」策略：不泄漏蜂窝流量；按设置自动/询问继续；任务状态正确 |
| 磁盘满 | 10 次 | 夹具限容或填充文件至剩余 < 任务大小 | 提前 `E_DISK_FULL` 或开始后安全停止；已写数据可清理；无半成品标记为完成；重启后不损坏 DB |
| 后台被杀（系统回收/强停 App） | 20 次 | 退后台后 `am force-stop` / `aa force-stop` 或系统回收模拟 | 任务库完整；重开续传校验一致；通知文案与恢复路径正确 |
| 重启续传 | 10 次 | 重启设备 | 无自动 FGS（Android/鸿蒙限制遵循）；用户打开 App 后续传；数据一致 |
| 权限撤销 | 10 次 | 撤销 SAF/选择器/通知授权 | 任务转「需重新选择目录/暂停」，不崩溃；重新授权可恢复 |
| 应用升级/迁移中断 | 每版本 5 次 | 在备份/迁移/校验各阶段强杀 | 回退到旧数据且备份清单校验一致；`migrated` 标记不误写 |

**混沌通则**：每次记录时间、注入点、前后状态、校验值、恢复耗时；真机只做「确认」窗口（判据写死），模拟器/桌面先跑通；任何一次数据损坏即红，不计「偶发」。

### 13.6 真机窗口纪律

- 真机只用于确认已在桌面/模拟器通过的项目；窗口内不调参、不试错、不现场改判据。
- 申请走 `coord_apply` → LEAD `coord_approve`；同一项目同一时刻只占一条通道；收尾按项目 AGENTS（退出 App、清数据、保留 App、释放通道、写台账）。
- 窗口前检查锁屏/遮挡/前台包名；失败按 `ABORT` 记录，不带病继续。

---

## 14. 安全与隐私设计

| 面 | 设计 |
|---|---|
| 本机服务面 | 设备上不监听任何端口；无 token、无 probe 接口、无 WebView 调试端口（release 关闭 WebContentsDebugging） |
| 进程边界 | Android 引擎在独立进程；AIDL 不导出（除有意开放的入口），UI 侧不暴露可被第三方调用的 `exported=true` 组件（分享接收 Activity/Intent 过滤按最小范围声明） |
| 凭据 | 请求头/Cookie/代理口令由宿主加密存放（Android：Keystore 保护的存储；鸿蒙：系统密钥库），引擎只拿 `ref` 并在内存取用；日志、崩溃报告、导出诊断脱敏 |
| 传输 | TLS 校验默认开启；任务级豁免必须显式打开并在详情页可见；重定向跟随限制协议与主机策略；不自动执行外来脚本 |
| 文件 | 文件名清洗与目标目录逃逸防护；只写授权目标；覆盖需确认（按策略）；BT 路径穿越在引擎侧拦截 |
| 应用更新 | 应用内检查的是**自有签名** `ota/mobile/manifest.json`（Ed25519 `.sig` 验签）+ 包体 SHA-256；安装前校验包名/版本单调/签名一致；Android 经 FileProvider + `REQUEST_INSTALL_PACKAGES` 调系统安装器或 `PackageInstaller.Session` 系统确认；鸿蒙只引导官网/系统确认侧载，不静默自装 |
| 隐私 | 无默认遥测；用户主动反馈才上传且明示内容；备份排除密钥与任务库（`allowBackup` 配规则或关闭） |
| 依赖 | 依赖清单锁定 + 审计；端侧引入的第三方库最少化 |
| 日志 | 默认 info；敏感参数不进日志；日志滚动上限与一键清理 |

---

## 15. 构建、版本与发布

### 15.1 单一版本源

- `mobile/version.json`：`{ "app": "2.0.0", "engine": "1.4.x", "versionCode": 2000000 }` → 生成 Android `versionName/versionCode`、鸿蒙 `versionName/versionCode`、`xd_build_info`。
- 版本编码沿用：`MAJOR*1000000 + MINOR*10000 + PATCH*100`（2.0.0 → 2000000），保证原地覆盖安装。engine 版本独立，自 `engine.info` 暴露给 UI「关于页」。

### 15.2 CI 流水（建议）

1. `contracts validate` + `codegen --check`；
2. `go test ./engine/...`（桌面）+ 交叉编译 Android arm64 c-shared + OHOS arm64 c-shared（校验产物符号表、`NEEDED`、导出 `xd_*` 符号）；
3. Android：`assembleDebug` 单测 + 截图测试；`assembleRelease`（R8 开启、裁剪规则校验）；产物 `mapping.txt` 归档；
4. Harmony：`hvigor assembleHap`（release 签名由 CI 凭据注入，不落库）+ 端侧测试；
5. 产物清单：sha256 + size + 构建命令 + 源提交（沿用 `BUILD-MANIFEST` 思路）；
6. 脱敏复扫：产物与日志扫用户名/工作区名/内网路径；
7. 打 tag / 发布候选，双仓与官网附件由发布脚本走既有证据门槛。

### 15.3 应用内更新（统一口径：自有签名 mobile manifest）

**总原则**：双端统一「应用内检查**自有签名** `ota/mobile/manifest.json` → 验签 → 提示新版本 → 下载/跳转 → 系统确认安装」。Android 下载后系统安装器确认；鸿蒙只跳官网/系统确认侧载，**文案统一为官网/系统确认侧载，不承诺商店更新**。`updateManager`（鸿蒙系统更新能力）只在未来上架后启用，本期仅预留接口与开关（默认关）。

**清单与签名**：
- 路径：站点 `ota/mobile/manifest.json` 与同名 `.sig`（Ed25519 签名，签名为对 `manifest.json` 原始字节的签名，base64 存放）；另有 `ota/mobile/manifest.json.sha256`（或由发布脚本生成）用于下载校验。
- 字段（统一 schema，JSON）：

  | 字段 | 类型 | 说明 |
  |---|---|---|
  | `platform` | string | `android` / `harmony` |
  | `abi` | string | `arm64-v8a`（按构建产物） |
  | `version` | string | 展示版本，如 `2.0.0` |
  | `versionCode` | int | 单调递增，2.0.0 = 2000000 |
  | `url` | string | 包体 URL（APK/HAP 或官网落地页；鸿蒙可为官网详情页） |
  | `sha256` | string | 包体 SHA-256（小写 hex） |
  | `size` | int | 包体字节数 |
  | `channel` | string | `stable` / `beta` / `internal` |
  | `minVersion` | string | 可升级的最低当前版本（低于则提示先升级到中间版本/走完整包） |
  | `notes` | string/object | 更新说明（可含四语言键或纯文本，按平台约定） |
  | `rolloutPercent` | int | 0–100 灰度比例；按安装 id 稳定哈希判定是否命中，未命中不提示 |
  | `sigVersion` | int | 签名算法版本（当前 1 = Ed25519） |
  | `certSha256` | string | 包体签名证书 SHA-256（小写 hex）；Beta（旧签名）与正式版（release 签名）各自登记，客户端按 channel 校验对应证书（LEAD 2026-12-19 签名裁定补充） |

- **密钥**：私钥由 **LB 离线保管**（不入库、不上 CI、不落构建机持久盘）；公钥内置 APP（`ota/mobile/pubkey.ed25519`）并在**发布前与 LB 确认指纹**。签名由离线流程执行，CI 只拿公钥验签；私钥泄露/轮换需升 `sigVersion` 并发布内置新公钥的版本（旧版本不信任新钥）。
- **发布回读与防降级**：发布脚本部署 manifest/.sig 后回读线上字节，校验 SHA、签名、字段完整；客户端检查时：验签失败/字段缺失/`platform`/`abi` 不符 → 忽略该清单并提示「更新信息校验失败」；`versionCode` ≤ 当前（或低于已安装最大 `versionCode` 记录）→ 不提示（防降级）；`minVersion` 不满足 → 提示先升中间版本或跳官网；`rolloutPercent` 未命中 → 不提示。
- **Android 安装流程**：关于页「检查更新」→ 拉取并验签 manifest → 比较版本 → 显示新版本与说明 → 用户确认 → 引擎下载 APK 到私有缓存（WiFi/流量策略与活跃任务提示；下载期间可暂停/取消）→ 校验 SHA-256、签名证书（与当前安装包一致）、包名一致、`versionCode` 单调 → 通过 `FileProvider` 暴露 URI + `REQUEST_INSTALL_PACKAGES` 调系统安装器确认（或 `PackageInstaller.Session` 提交系统确认页，二者按目标 API 选定并记录）→ 用户确认安装 → 进程重启后 `versionCode` 读回校验。全程不静默安装。
- **Harmony 流程**：关于页「检查更新」→ 拉取并验签 manifest → 有新版本则展示版本/说明 → 用户点按跳到官网下载页（或由系统文件/浏览器确认侧载）；APP 内不设自装按钮、不承诺商店更新；`updateManager` 仅保留接口与设置项占位（显式标注「上架后启用」或直接隐藏）。
- **检查频率**：默认手动 + 每 24 小时一次（可关）；自动检查仅 WiFi；灰度命中按稳定哈希（安装 id）计算。
- **验收判据**：OTA-1 正常升级：检查→下载→校验→系统确认→重启→版本号更新；OTA-2 篡改 manifest/APK：验签或 SHA 失败即中止并提示；OTA-3 降级：服务端放低版本清单，客户端不提示；OTA-4 签名不一致：下载后校验失败，提示走官网/卸载重装说明；OTA-5 rolloutPercent=0/50/100 行为符合哈希命中；OTA-6 离线/无更新提示正确、无假按钮；OTA-7 发布回读脚本对 manifest/.sig/APK 三件校验一致。
- **W-15 延期项纳入 v2.0**：XDownload 原 OTA 链路因本次重构延期，v2.0 的 W-15 一并在 P4 完成（清单/签名/回读/防降级/Android 安装/鸿蒙侧载引导），不推到 v2.x。

### 15.4 分发与安装

- **主渠道（v2.0）**：官网 xdownload.cn + GitHub/Gitee Release 分发 APK/HAP 与校验清单；OTA 走自有签名 `ota/mobile/manifest.json`。
- **Android**：自有站点为主；应用商店作为**可选 flavor**（渠道构建期注入；若启用商店更新则改走商店内更新，`REQUEST_INSTALL_PACKAGES` 与更新实现按 flavor 开关；版本号/签名策略需与渠道核对）。
- **Harmony**：**上架延后**（LB 已定，备案耗时长）；v2.0 走官网分发 + 应用内自有签名清单提示 + 官网/系统确认侧载；商店材料（备案/隐私政策/软著）移出关键路径，不阻塞 v2.0；`updateManager` 预留，待上架后启用。
- 渠道差异集中在 `platform/update` 与少量 About 文案，构建期常量注入；每个产物记录签名证书指纹与 SHA-256 到发布证据。

---

## 16. 迁移与切换

0. **签名连续性核查（P0 W-18，先于一切覆盖安装设计）**：在 CH-A/CH-B 读取已安装旧包（`cn.xdownload.mobile`，Android 用 `apksigner verify --print-certs` / `adb shell dumpsys package` 的签名摘要；鸿蒙用签名工具/安装包签名信息）的证书指纹，与旧安装包产物（`android-shell` 旧 APK、`harmony` 旧 HAP）的签名证书逐项对照，输出「旧签名基线表」（证书 SHA-256、签名方案 v1/v2/v3、debug/正式、包名、versionCode）。新 2.0 的 release 签名**必须与旧包一致**才可原地覆盖。
   - **LEAD 2026-12-19 裁定：选方案 A**（详见 `docs/手机端重构-签名连续性方案A-执行单-20261219.md`）：
     - ① **Beta 沿用旧签名**（Android Debug `77948686…`；鸿蒙 Development `5be864bb…`），在真机验证「旧 1.x 覆盖安装 → 2.0 启动 → 数据迁移」；旧签名证书按机密管理，仅限 Beta/内测分发。
     - ② **v2.0 正式版切正式 release 签名**（鸿蒙 `f899f425…`；Android 正式 release 证书在 P0 产出并登记指纹）；切换走「卸载重装 + 导出导入」路径。
     - ③ **旧 1.x 过渡热修**（与旧签名一致，可覆盖安装）：升级前提供「导出任务列表 JSON 到公共目录」（并支持把已完成文件导出到公共目录，避免卸载清私有目录时丢文件）；流程：导出 → 卸载旧版 → 安装正式版 → 2.0 导入；鸿蒙旧版为网关模式、本地数据少，同样给导出入口后卸载重装。
     - ④ **两套签名产物各自清单、哈希、证书指纹**（Beta vs 正式版分开命名、分开 manifest/channel，不得混用；清单校验按 channel 校验对应证书）；**正式版需独立验收「全新安装 release 证书 + 导入」**路径；迁移失败不得静默丢数据（保留旧导出包与旧数据、逐条报错、可回退）。
     - ⑤ **过渡热修 1.x 的导出功能**由项目排进任务并验证（W-19）；**profile version-code 对齐责任方 = XDownload-重构 项目会话**负责对齐并提交材料（versionName `2.0.0` / versionCode `2000000` / bundleName `cn.xdownload.mobile`），AGC/签名账号侧实际操作由 LB（账号持有人）执行；项目在 P0 把清单/输入交 LEAD 转 LB；不得用非正式签名冒充 release。
   - 覆盖安装验收：同签名下 `adb install -r`/`hdc install` 成功、数据保留、首启迁移成功；不同签名下系统明确报签名冲突且安装失败（作为负例记录）。
1. **并行期**：旧壳冻结（只修 P0），新代码在 `mobile/` 独立演进；双端旧版仍可发 hotfix。
2. **安装覆盖**：同一 `applicationId`/`bundleName`、版本号更大、**签名一致**时可原地覆盖；签名不一致按上条方案 A/B 执行，发布说明与关于页更新提示必须写明「卸载重装」步骤与数据导出方式。
3. **数据迁移**：首启检测旧数据 → 整备份（含清单哈希，§6.4）→ 迁移 → 校验 → 写 `migrated` 标记；迁移失败回退旧备份并保留旧数据、提示、以空库启动；旧数据清理放在至少一个版本周期后、由用户在设置页确认。
4. **回滚（旧版不认新库，步骤必须可操作）**：
   - 回滚前（新版仍可用时）：设置 → 关于/存储 → 「导出任务与设置」（JSON，含任务链接、保存位置、设置项；不含凭据），保存到用户可见目录；记录当前 `versionCode`。
   - 卸载/降级：卸载 2.0 → 安装旧版（需旧签名对应的旧包；Android 同签名可 `adb install -d` 降级，鸿蒙按系统确认）→ 首次打开以空库启动。
   - 恢复：旧版不支持导入 2.0 导出包时，旧任务按导出 JSON 的链接/保存位置由用户手动重新添加（发布说明给操作步骤）；新库文件保留在 `filesDir/engine/` 不被旧版读取，用户确认后再清理。
   - 回滚演练：Beta 前至少演练 1 次，记录命令、结果、耗时；回滚指引随发布说明发布。
5. **移除清单**：WebView 相关代码、`nxd*` 桥、网关配置页与相关存储、`ActionSend` 的 JS 桥接、旧移动 WebUI 资源引用。旧目录在切换版本后保留一个周期再归档。**R1 退路例外**：若鸿蒙触发 §8.6 退路，旧网关页与入口按 §8.6 保留（可见、带模式提示与迁移说明），不按本条移除。
6. **发布节奏**：内测（团队 + 测试机）→ Beta（公开渠道）→ 稳定版；每个阶段出「已验证矩阵 + 未验证项」，每阶段向 LEAD 报告（`coord/inbox/XDownload-重构.md`，审批/阻塞/决策直投 LEAD）。
7. **旧鸿蒙网关用户迁移说明**：官网与关于页提供《网关模式迁移说明》：说明本机下载与网关代下的差异、当前处于哪种模式（顶部模式提示）、如何从网关模式导出旧任务/记录、何时切换为 v2.0 本机引擎（R1 通过时）或继续使用网关（R1 退路时）；新 UI 中模式提示与旧入口位置见 §8.6。

---

## 17. 里程碑与排期（v1.1：工作项估算 + 依赖 + 双周里程碑，不设硬承诺）

> **排期口径**：不再设固定周期/固定人力硬承诺。本节给出工作项估算区间、依赖图和每 2 周里程碑；**总工时在 P0 实测后由 LEAD 确认**；每个阶段结束向 LEAD 报告（进度写 `coord/inbox/XDownload-重构.md`，审批/阻塞/决策直投 LEAD）。表中的 W 为相对周估算，仅用于排里程碑，不构成对外承诺。

### 17.1 切片原则

1. **P0 固定 2 周**：只做 go/no-go spike（鸿蒙 R1、Android `:engine` 最小闭环、存储 fd、后台策略、契约 schema v1 起步、签名/数据基线），出口即 M0。
2. **P1 只做最小契约集**：任务/队列/设置/事件/存储 fd 回调；跑通 Android 一条真实链路（新建→下载→暂停→续传→完成→通知）。P1 出口 M1/M2。
3. **后置 P4**：BT（含选文件/详情/分片/peers）、HLS、代理、校验、连接详情、小组件、批量/排序、仅 WiFi/电量守护；这些仍属 v2.0 范围，但不阻塞首个可安装包与 Alpha。
4. **每 2–3 周必须出可安装包**：M0–M8 每个里程碑交付可安装 APK/HAP（内部验证包即可）并附构建哈希、已知问题、验收记录。
5. **P2/P3 Alpha 提前**：Android Alpha 目标 W6（原 W10 前移）；Harmony Alpha 目标 W8（仅在 P0 GO 时启动，原 W12 前移）。
6. **P0 NO-GO**：鸿蒙不进入 UI 阶段，Android 继续；退路按 §8.6 执行，不硬推双端 UI。

### 17.2 工作项估算与依赖

| 编号 | 工作项 | 估算（人周） | 依赖 | 阶段 |
|---|---|---|---|---|
| W-01 | 鸿蒙 Go c-shared 运行时 spike（含 kill/长跑/BT/HLS/独立进程评估） | 2.0–3.0 | 无 | P0 |
| W-02 | Android `:engine` 进程 + JNI 桥最小闭环 | 1.5–2.5 | 无 | P0 |
| W-03 | 存储 fd 能力调研（MediaStore/SAF/OHOS 选择器）与原型 | 1.0–1.5 | 无 | P0 |
| W-04 | 后台策略调研（Android dataSync 限额/绑定；鸿蒙连续任务） | 1.0–1.5 | 无 | P0 |
| W-05 | 契约 schema v1 + 生成器 + CI `--check` 起步 | 1.0–1.5 | 无 | P0–P1 |
| W-06 | `cmd/xdengine` + enginefacade + 最小契约集（E1–E10 最小子集） | 3.0–4.0 | W-01,W-02,W-05 | P1 |
| W-07 | 宿主回调实现（双端存储 fd/密钥最小集） | 2.0–3.0 | W-03,W-06 | P1 |
| W-08 | fixture-server + 契约 runner（桌面/端） | 2.0–3.0 | W-05 | P1 |
| W-09 | Android Compose 骨架（导航/设计系统/列表/详情/新建/设置） | 3.0–4.0 | W-06,W-07 | P1–P2 |
| W-10 | Android 平台能力（服务/通知/FGS/存储/分享/权限/最小链路） | 2.0–3.0 | W-09 | P2 |
| W-11 | Harmony ArkUI 骨架（P0 GO 后启动） | 3.0–4.0 | W-01,W-05,W-06 | P2–P3 |
| W-12 | Harmony 平台能力（后台/通知/选择器/分享/卡片） | 2.0–3.0 | W-11 | P3 |
| W-13 | 功能对齐（BT/HLS/批量、代理、校验、连接、小组件、仅 WiFi 等） | 4.0–6.0 | W-09–W-12 | P4 |
| W-14 | 迁移器 + 备份/回退（按旧数据基线） | 2.0–3.0 | W-06,W-07,W-18 | P4 |
| W-15 | 更新链路（mobile manifest/.sig、Android 应用内、鸿蒙侧载引导） | 2.0–3.0 | W-05,W-10,W-11,W-18 | P4 |
| W-16 | 硬化（性能/内存/耗电、a11y、i18n、混沌、安全） | 3.0–4.0 | W-09–W-15 | P5 |
| W-17 | 发布（清单、脱敏、说明、回滚演练、发布回读） | 1.0–2.0 | W-16 | P6 |
| W-18 | 签名连续性 + 旧数据格式基线核查（双端） | 0.5–1.0 | 无 | P0 |

**合计（区间，不含 P0 后重估与返工）**：约 36–54 人周，仅作资源讨论；**总工时与日历周期在 P0 结束后按实测重新估算并报 LEAD 确认**，不纳入对外计划。

**依赖图（Mermaid）**：

```mermaid
flowchart LR
  W01[W-01 鸿蒙 spike] --> W06[W-06 引擎最小契约集]
  W02[W-02 Android 最小闭环] --> W06
  W03[W-03 存储 fd] --> W07[W-07 宿主回调]
  W05[W-05 schema v1] --> W06
  W05 --> W08[W-08 夹具/契约 runner]
  W06 --> W07
  W06 --> W09[W-09 Android UI]
  W07 --> W09
  W09 --> W10[W-10 Android 平台]
  W01 --> W11[W-11 Harmony UI]
  W05 --> W11
  W06 --> W11
  W11 --> W12[W-12 Harmony 平台]
  W09 --> W13[W-13 功能对齐]
  W10 --> W13
  W12 --> W13
  W18[W-18 签名/数据基线] --> W14[W-14 迁移]
  W18 --> W15[W-15 OTA]
  W06 --> W14
  W10 --> W15
  W13 --> W16[W-16 硬化]
  W14 --> W16
  W15 --> W16
  W16 --> W17[W-17 发布]
  W01 -. NO-GO .-> R1[退路：仅鸿蒙旧网关，v2.0 收口]
```

### 17.3 每 2 周里程碑

| 里程碑 | 周（相对估算） | 阶段 | 内容 | 出口判据 / 可安装包 |
|---|---|---|---|---|
| **M0** | W1–W2 | P0 | 鸿蒙 R1 量化 spike（H-01–H-12）、Android `:engine` 最小闭环、存储 fd 原型、后台策略实测、schema v1 初稿、签名/数据基线（W-01–W-05 起步、W-18） | **go/no-go 报告**（§8.6）+ 内部验证包（APK/HAP 原型，含构建哈希与原始数据）；P0 未过按 §8.6 退路 |
| **M1** | W3–W4 | P1 | 最小契约集（任务/队列/设置/事件/存储 fd 回调）+ Android 一条真实链路：新建→下载→暂停→续传→完成→通知；夹具/契约 runner 起步 | **可安装内测 APK**：一条真实链路 E2E 通过（命令/日志/校验证据）；契约用例三端跑通 |
| **M2** | W5–W6 | P1/P2 | Android Alpha：任务列表/详情/新建/设置/通知/FGS/存储/分享/权限引导/空态错误态；四语言；鸿蒙桥接最小链路（GO 时） | **Android Alpha 内测包**；双端契约一致；截图矩阵第一轮（CI） |
| **M3** | W7–W8 | P3 | Harmony Alpha（仅 P0 GO）：ArkUI 最小页面 + 后台/通知/选择器/分享；Android 修复 | **Harmony Alpha 内测包**（P0 NO-GO 时出退路说明，不出新 UI 包）；主链路 E2E |
| **M4** | W9–W10 | Alpha 收口 | 双端 Alpha 收口：后台/生命周期判据 A-LC/A-FGS、性能基线首轮（warmup 记录）、混沌首轮 | 可安装包 + A-LC/A-FGS 判据记录；性能基线初值 |
| **M5** | W11–W12 | P4 | 功能对齐第一批：BT（选文件/文件列表/peers）、HLS、代理与限速、校验；更新/迁移原型 | 可安装包；§19 对应项勾选；迁移原型测试通过 |
| **M6** | W13–W14 | P4 | 功能对齐收口：连接详情/分片热力、小组件、批量/排序、仅 WiFi/电量/存储守护、OTA manifest/.sig 与 Android 安装链路、迁移/回滚完整 | 可安装包；功能矩阵（除声明项）双端勾满；OTA-1–7、迁移/回滚用例通过 |
| **M7** | W15–W16 | P5 | 硬化：性能/内存/耗电锁定、无障碍、i18n 长度、混沌（§13.5 次数）、安全复核、日志诊断、截图矩阵全量入 CI | **Beta 候选包**；§13.4 红测试清零；§13.3 锁定值；未验证项单列 |
| **M8** | W17–W18+ | P6 | Beta 公开分发、反馈修复、签名覆盖安装实测、产物清单/脱敏/出生证明、发布说明与回滚指引、回滚演练、稳定版 | **稳定版发布**；发布证据齐全；回滚演练记录；LEAD 批准 |

> M8 之后的收尾与返工按 P0 后重估结果调整；每个里程碑结束向 LEAD 报告一次（含产物路径、SHA-256、验收证据、未决问题）。

### 17.4 v2.0 必做 / 可后置清单

| 类别 | 条目 | 切片 |
|---|---|---|
| **v2.0 必做** | 最小契约集（任务/队列/设置/事件/存储 fd 回调）+ 生成器/CI 陈旧检查 | P1 |
| **v2.0 必做** | Android `:engine` 独立进程 + Compose 原生 UI（任务列表/详情/新建/设置/关于） | P1–P2 |
| **v2.0 必做** | 一条真实链路（新建→下载→暂停→续传→完成→通知）+ 前台服务/onTimeout/绑定生命周期/开机续传 UX | P1–P2 |
| **v2.0 必做** | 存储：MediaStore `IS_PENDING`、SAF/选择器、能力探测、暂存回退、公共目录删除/导出、BT 多文件目录原子提交 | P1–P4 |
| **v2.0 必做** | 鸿蒙引擎嵌入（P0 GO：原生 UI + 连续任务 + 通知 + 选择器 + 分享；P0 NO-GO：退路网关形态 + 模式提示/迁移说明） | P0/P3（取决于 go/no-go） |
| **v2.0 必做** | BT、HLS、代理、校验、连接详情、分片热力、小组件、批量/排序、仅 WiFi/电量/存储守护 | **P4** |
| **v2.0 必做** | 签名连续性（选 A：Beta 沿用旧签名验证覆盖安装与迁移；正式版切 release 签名 + 卸载重装 + 导出导入；两套签名产物清单/哈希/指纹分开；正式版独立验「全新安装 release 证书 + 导入」）+ 旧数据迁移/备份/回退 + 回滚指引 | P0 基线、P4 实现 |
| **v2.0 必做** | 旧 1.x 过渡热修：导出任务列表 JSON（+已完成文件导出到公共目录）到公共目录，供正式版导入（W-19） | P0 设计、正式版发布前实现 |
| **v2.0 必做** | AGC release profile 对齐（2.0.0 / 2000000）材料与核对清单；LB 账号侧执行后回填验证（W-20） | P0 清单 |
| **v2.0 必做** | OTA：`ota/mobile/manifest.json` + `.sig`（Ed25519）、发布回读、防降级、Android 应用内安装、鸿蒙官网/系统侧载引导（W-15 延期项并入本期） | P4 |
| **v2.0 必做** | 测试门：契约/fixture/模拟器先行、双端同一验收脚本与功能矩阵（F1–F9）、性能 warmup、混沌次数、Roborazzi/ArkUI 截图矩阵入 CI | 全程 |
| **v2.0 必做** | 四语言、浅/深主题、无障碍、日志诊断、构建产物哈希/脱敏/出生证明 | P1–P6 |
| **可后置（v2.x / 非本期）** | `.xtheme` 皮肤包 | v2.x |
| **可后置（v2.x / 非本期）** | 远程网关/多设备管理**新功能**（旧鸿蒙网关仅为 R1 退路） | v2.x |
| **可后置（v2.x / 非本期）** | iOS、浏览器扩展、桌面 WebUI 改版 | v2.x |
| **可后置（v2.x / 非本期）** | yt-dlp/外部命令/下载后脚本/Webhook | 能力位关闭 |
| **可后置（v2.x / 非本期）** | 鸿蒙应用商店上架（含备案/隐私政策/软著材料）、`updateManager` 启用 | 上架后 |
| **可后置（v2.x / 非本期）** | Android 商店 flavor 实发、折叠屏两栏增强、鸿蒙开机自启 | v2.x |

**切边规则**：需求若不属于上表「v2.0 必做」，统一进需求池排 v2.x；不得以「顺手做」为由插队阻塞 M1–M3 的可安装包节奏。

---

## 18. 风险登记

| # | 风险 | 级别 | 缓解/触发条件 |
|---|---|---|---|
| R1 | 鸿蒙上 Go runtime（`linux/arm64` 产物 + OHOS 沙箱/信号/线程）运行期不稳定 | 高 | P0 W-01 按 §8.6 H-01–H-12 量化判据先行；不达标触发 §8.6 退路（仅鸿蒙保留旧网关、v2.0 收口、不硬推双端 UI） |
| R2 | Go runtime 与 Android ART 信号/崩溃处理冲突 | 中 | 引擎放 `:engine` 独立进程；崩溃重启限次；按 §5.6 A-LC-4 与 §13.5 混沌验证 |
| R3 | 后台保活政策（Android 15+ FGS 6h/24h、厂商省电；鸿蒙连续任务限制） | 高 | 按 §5.6 明确停止条件、`onTimeout` 恢复、绑定/解绑、开机续传需用户打开 App 的 UX；W-04 真机实测数值；P0 后按实测锁定文案 |
| R4 | SAF/MediaStore/选择器 fd 语义差异（非随机写、权限撤销、BT 目录原子提交、公共目录删除/导出） | 中 | 能力探测 + 暂存回退 + §6 判据 + 明确错误码；P0 W-03 原型 + 真机确认 |
| R5 | 双端 UI 重复开发造成功能漂移 | 中 | 契约 + 同一功能矩阵（F1–F9）+ 双端同一验收脚本；P4 专门对齐 |
| R6 | 范围膨胀（皮肤包、网关、iOS、新协议） | 中 | §2.2 非目标写死 + §17.4 必做/可后置表；新需求只进需求池排 v2.x |
| R7 | 迁移失败或回滚不可逆 | 中 | 先核对旧数据基线（W-18）→ 备份（含哈希清单）→ 迁移 → 校验 → `migrated` 标记 → 失败回退；Beta 周期 + 导出/导入；回滚演练 |
| R8 | 构建链/签名连续性/商店审核延误 | 中 | P0 W-18 核查旧签名并裁定 A/B 方案；商店材料移出关键路径；自有站点分发不受审核阻塞 |
| R9 | 引擎改造波及桌面行为回归 | 中 | E1–E3 只增入口，RPC 语义保持原样；桌面构建与单测在 CI 同跑；回归清单（桌面 UI 关键路径） |
| R10 | 真机窗口稀缺拖慢验证 | 中 | 桌面契约/fixture/模拟器先覆盖；真机窗口只做「确认」不做「试错」（§13.6） |
| R11 | OTA 私钥保管/签名清单被篡改或降级 | 中 | 私钥 LB 离线保管、公钥内置并发布前确认；Ed25519 验签 + SHA-256 + 防降级 + 发布回读（§15.3） |

---

## 19. 验收清单（发布前逐项勾）

**功能矩阵（双端均须勾）**
- [ ] 任务列表：全部/进行中/已暂停/已完成/失败筛选、计数、排序、下拉刷新
- [ ] 任务卡片：进度、速度、ETA、大小、状态、错误提示
- [ ] 任务操作：暂停/继续/重试/删除（含删文件）、复制链接、批量操作、多选
- [ ] 新建任务：多 URL、BT 磁力/torrent、保存位置、重名策略、请求头、代理、校验值、稍后开始
- [ ] BT：元数据获取、文件勾选、文件列表、Peer、Tracker、做种设置
- [ ] 任务详情：速度曲线、分片、连接列表、指标、信息行、错误详情
- [ ] 设置：下载/网络与代理/BT/通知与后台/外观/存储/关于，逐项读写生效
- [ ] 通知：进度（含暂停/继续动作）、完成、失败、通知权限流程
- [ ] 后台：退到后台继续、杀进程恢复、断网恢复、切网策略、空闲退出
- [ ] 存储：默认目录、SAF/选择器目录、权限撤销提示、磁盘不足提示、完成后可打开/导出
- [ ] 分享接收：从浏览器/聊天应用分享链接与种子进入新建弹层
- [ ] 桌面组件/卡片：速度与任务展示、点击直达
- [ ] 外观：浅/深/跟随系统；四语言切换即时生效
- [ ] 更新：Android 检查→下载→SHA/签名校验→系统安装确认→重启；鸿蒙应用内检查自有签名 manifest→提示→官网/系统确认侧载（无假按钮、无商店更新假文案）
- [ ] 更新负例：篡改清单/包体、签名不一致、降级、rolloutPercent 未命中、minVersion 不足
- [ ] 迁移：旧数据基线核对、整备份（哈希清单）、迁移、校验、`migrated` 标记、失败回退；签名不一致时的卸载重装 + 导出导入；旧版回滚步骤实测
- [ ] 生命周期：A-LC-1–4、A-FGS-1–3、开机续传 UX 文案与判据（§5.6）；鸿蒙后台实测结论表
- [ ] R1 退路（若触发）：鸿蒙网关模式提示、旧网关入口可见、迁移说明、v2.0 收口说明
- [ ] 功能矩阵与旧 UI 方案 F1–F9 逐项映射并双端共用同一验收脚本

**质量矩阵**
- [ ] 四语言 × 双主题 × 360/412/430dp 截图矩阵在 CI 通过（Roborazzi / ArkUI 截图任务，基线图入库）
- [ ] 字体缩放 200% 关键页可用；无障碍朗读走查通过；对比度核验通过
- [ ] 性能/内存/包体达到 §13.3 锁定值，原始记录含 `Runs/Warmup` 与逐次采样
- [ ] 混沌用例（§13.5 次数）通过并留记录（命令、结果、时间、校验值）
- [ ] 无本机监听端口（运行期取证）
- [ ] 构建产物哈希清单 + 脱敏复扫 + 出生证明通过
- [ ] 红测试清零；未验证项单列

---

## 20. 已定（LEAD 2026-12-19 裁定）与剩余待确认项

### 20.1 已定（LEAD 2026-12-19 裁定）

| # | 事项 | 裁定 | 落地位置 |
|---|---|---|---|
| Q1 | Android 分发渠道 | **自有站点 + 应用内更新为主**；商店作为可选 flavor；启用应用内更新时使用 `REQUEST_INSTALL_PACKAGES`（或 PackageInstaller 系统确认） | §15.3/§15.4 |
| Q2 | 鸿蒙上架渠道与时间点 | **上架延后**（LB 已定，备案耗时长）→ 阶段 A：自有签名 mobile manifest + 官网/系统确认侧载；`updateManager` 仅预留；商店更新口径不再使用 | §15.3/§15.4 |
| Q3 | 最低系统基线 | Android **minSdk 29** 接受；鸿蒙最低 API 以当前真机系统对应的最低可用 API 为准，**P0 输出「API 对照表」** | §7.1/§8.1 |
| Q4 | 版本号 | **2.0.0 / versionCode 2000000**，同包名覆盖安装（签名连续性按 §16 核查） | §15.1/§16 |
| Q5 | 皮肤包与远程网关 | v2.0 **不做** `.xtheme` 与远程网关新功能；网关仅作 R1 退路；皮肤列 v2.x 评估 | §2.2/§8.6 |
| Q6 | 旧数据迁移 | **历史记录 + 可续传者接续**，其余提示重新添加；先整备份后迁移、校验后写 `migrated`，失败回退 | §6.4/§16 |
| Q7 | 排期 | 按 §1/§17 切片重估，先做 P0；**不按固定周期硬承诺**；总工时 P0 后确认 | §17 |
| Q8 | 签名连续性（LEAD 2026-12-19 追加裁定） | **选方案 A**：① Beta 沿用旧签名（Android Debug `77948686…`；鸿蒙 Development `5be864bb…`）验证「旧 1.x 覆盖安装 → 2.0 → 数据迁移」；② v2.0 正式版切正式 release 签名（鸿蒙 `f899f425…`），旧 1.x 过渡热修（同旧签名）提供「导出任务列表 JSON 到公共目录」→ 卸载重装正式版 → 2.0 导入（鸿蒙旧版网关模式、本地数据少，同样给导出）；③ 两套签名产物各自清单/哈希/证书指纹，不得混用；正式版独立验收「全新安装 release 证书 + 导入」；迁移失败不得静默丢数据；④ 过渡热修导出功能排进任务并验证（W-19） | §16 第 0 条、§15.1/§15.3、`docs/手机端重构-签名连续性方案A-执行单-20261219.md` |
| Q9 | profile version-code 责任方 | **XDownload-重构 项目会话**负责对齐并提交材料（versionName `2.0.0` / versionCode `2000000` / bundleName `cn.xdownload.mobile`），AGC/签名账号侧实际操作由 **LB（账号持有人）**执行；项目在 P0 把清单/输入交 LEAD 转 LB；不得用非正式签名冒充 release | `docs/手机端重构-AGC-profile变更核对清单-20261219.md`、W-20 |

### 20.2 剩余待确认项（仅保留 P0 实测后才能定的）

| # | 事项 | 由谁/何时定 | 产出 |
|---|---|---|---|
| U1 | 鸿蒙原生 UI 运行期是否可行（R1 go/no-go）及阈值锁定值 | P0 W-01 实测 → LEAD 评审 | §8.6 原始数据 + `thresholds.json` + go/no-go 结论 |
| U2 | 鸿蒙最低 API 基线与 API 对照表 | P0 W-01/W-04（CH-B 真机版本） | 「API 对照表」（一页，入 `mobile/docs/p0/`） |
| U3 | 鸿蒙独立引擎进程隔离是否可行 | P0 W-01（H-11） | 可行性结论 + PoC 或 API/代码依据 |
| U5 | 旧版真实数据目录/DB 格式（双端） | P0 W-18 只读核对 | 「旧数据基线表」，迁移器实现依据 |
| U6 | Android `dataSync` 限额/`onTimeout` 行为、鸿蒙连续任务限制与后台可运行时长 | P0 W-04（CH-A/CH-B 实测） | 实测结论表 + 锁定的 UX 文案/判据 |
| U7 | 存储 fd 能力矩阵与 BT 目录原子提交可行性（MediaStore/SAF/OHOS 选择器） | P0 W-03 原型 + 真机确认 | 能力矩阵 + 原型记录 + 选定的提交策略 |
| U8 | 总工时、里程碑周数与资源（P0 后重估） | P0 结束 → LEAD 确认 | §17 重排版本 + 报 LEAD 的回执 |
| U9 | 正式版 release 签名材料与 AGC profile 更新（LB 账号侧执行；含 `app-distribution-type=app_gallery` 对官网侧载的影响确认） | 项目交清单（W-20）→ LEAD 转 LB → 回填 | 新 p7b/profile + 证书指纹核对记录 + 侧载安装确认 |

---

## 21. 项目管理与纪律（v1.1 新增，纳入 LEAD 管理）

1. **主会话只调度**：拆任务、派子代理、收结果、做决策、向 LEAD 汇报；不开长构建/长测试占主线，保持 LEAD 消息 1–2 分钟内可回。实现/测试/审计/构建/文档/调研优先分派子代理。
2. **子代理并发 ≤ 2**：同一会话最多同时运行 2 个活子代理；排队后再派，报告写明「当前在跑 N / 并发上限 2」；子代理 brief 必须含目标、约束、验收判据、产物路径，并要求其先读 `XDownload/AGENTS.md`。
3. **汇报分流**：进度/回执/交付说明写 `coord/inbox/XDownload-重构.md`（一行标题 + 证据路径/哈希/时间 + 是否阻塞）；**仅审批、阻塞、需决策**三类直投 LEAD（先读 `coord/LEAD-SESSION.md` 取最新会话 ID，用点对点消息，不用定时任务代发）。每个阶段（M0–M8）结束向 LEAD 报告一次。
4. **真机通道**：`coord_apply` → LEAD `coord_approve`；**同一项目同一时刻只占一条通道**（CH-A/CH-B/CH-C/CH-D 共享项目级额度，多端串行）；开工前查 `coord_status`/台账批复；用完立即 `coord_release` 并写台账。收尾严格按项目 AGENTS：退出 App 返回桌面、清除测试数据（`pm clear`/`bm clean`）、保留干净 App 在机不卸载、释放通道并留痕。
5. **真机窗口只确认不试错**：判据、脚本、预期值在窗口外写死；桌面契约/fixture/模拟器先跑通；窗口内不调参、不现场改判据；异常立即停止、留证、报 LEAD。
6. **红线**：不在本机运行被测 Windows 端可执行文件（含会拉起 Windows 窗口的开发态启动）；不执行 `git clean -x/-X/-fdx`；不动 `releases/`（不删/不清空/不覆盖）；不做长构建占用主线；不绕过通道审批；不把未验证项写成已通过。
7. **DSH 重启纪律**：若需重启 DSH Host，先向 LEAD 提交重启申请——写明「命令/脚本 + 参数、预计中断时长、成功判据、回滚方案」→ 只等 LEAD 通知；由 LEAD 挂自唤醒并亲自执行重启，LEAD 被唤醒后唤醒本会话；**不得擅自重启**（LB 直接指示除外）。首次回报 LEAD 时确认本条已写入项目规矩。
8. **变更与冻结**：方案冻结后，切片/契约/OTA/签名等关键决策变更须报 LEAD；日常实现细节由项目自行推进并写收件箱。
9. **阻塞处理**：阻塞进入 inbox 并直投 LEAD（含阻塞对象、已尝试路径、需要谁在何时给什么结论）；不因等审批/窗口停摆，先做不依赖真机的活。
10. **不与旧壳/旧文档冲突写入**：本方案改动只落在 `XDownload/docs/` 与后续 `mobile/`；旧壳代码、`XDownload/AGENTS.md` 的修改走项目主会话统一处理（子代理保持原样）。

## 附录 A：契约信封示例

```json
// task.add 请求
{ "urls": [{ "url": "https://example.com/ubuntu.iso" }],
  "options": { "targetRef": "mediastore:downloads", "relDir": "XDownload",
               "conflict": "rename", "startPaused": false } }

// 响应
{ "v": 1, "ok": true, "result": { "tasks": [{ "id": "01J9Z…", "state": "connecting", "name": "ubuntu.iso" }] } }

// 事件 task.upsert
{ "v": 1, "seq": 1042, "ts": 1766112345, "type": "task.upsert",
  "data": { "task": { "id": "01J9Z…", "rev": 7, "state": "downloading",
                      "completedBytes": 1313671168, "totalBytes": 1932735283,
                      "speedBps": 2202009, "etaSec": 281 },
            "changed": ["state", "completedBytes", "speedBps", "etaSec"] } }
```

## 附录 B：工作项编号（用于拆子代理/派活）

| 编号 | 工作项 | 阶段（v1.1 切片） | 估算（人周） | 依赖 |
|---|---|---|---|---|
| W-01 | 鸿蒙 Go c-shared 运行时 spike（含 kill/长跑/BT/HLS/1GB/独立进程评估，§8.6 H-01–H-12） | P0（M0） | 2.0–3.0 | — |
| W-02 | Android `:engine` 进程 + JNI 桥最小闭环 | P0（M0） | 1.5–2.5 | — |
| W-03 | 存储 fd 能力调研（MediaStore/SAF/OHOS 选择器）与原型 | P0（M0） | 1.0–1.5 | — |
| W-04 | 后台策略调研（Android dataSync 限额/绑定/onTimeout；鸿蒙连续任务） | P0（M0） | 1.0–1.5 | — |
| W-05 | 契约 schema v1 + 生成器 + CI `--check` 起步 | P0–P1（M0–M1） | 1.0–1.5 | — |
| W-06 | `cmd/xdengine` + enginefacade + **最小契约集**（E1–E10 最小子集，其余 P4） | P1（M1–M2） | 3.0–4.0 | W-01,W-02,W-05 |
| W-07 | 宿主回调实现（双端存储 fd/密钥最小集） | P1（M1–M2） | 2.0–3.0 | W-03,W-06 |
| W-08 | fixture-server + 契约 runner（桌面/端） | P1（M1） | 2.0–3.0 | W-05 |
| W-09 | Android Compose 骨架（导航、设计系统、列表/详情/新建/设置） | P1–P2（M1–M2） | 3.0–4.0 | W-06,W-07 |
| W-10 | Android 平台能力（服务、通知、FGS/onTimeout、存储、分享、权限、最小链路） | P2（M2，提前） | 2.0–3.0 | W-09 |
| W-11 | Harmony ArkUI 骨架（P0 GO 后启动） | P2–P3（M2–M3，提前） | 3.0–4.0 | W-01,W-05,W-06 |
| W-12 | Harmony 平台能力（后台、通知、选择器、分享、卡片） | P3（M3，提前） | 2.0–3.0 | W-11 |
| W-13 | 功能对齐（批量、BT/HLS、连接、代理、校验、小组件、仅 WiFi 等，**后置 P4**） | P4（M5–M6） | 4.0–6.0 | W-09–W-12 |
| W-14 | 迁移器 + 备份/回退（按旧数据基线） | P4（M5–M6） | 2.0–3.0 | W-06,W-07,W-18 |
| W-15 | 更新链路（mobile manifest/.sig + Android 应用内 + 鸿蒙官网/系统侧载引导；原延期 OTA 并入本期） | P4（M6） | 2.0–3.0 | W-05,W-10,W-11,W-18 |
| W-16 | 硬化（性能、a11y、i18n、混沌、安全、截图矩阵入 CI） | P5（M7） | 3.0–4.0 | W-09–W-15 |
| W-17 | 发布（清单、脱敏、说明、回滚演练、发布回读；商店材料移出关键路径） | P6（M8） | 1.0–2.0 | W-16 |
| W-18 | 签名连续性 + 旧数据格式基线核查（双端，P0 新增） | P0（M0） | 0.5–1.0 | — |
| W-19 | 旧 1.x 过渡热修：设置页「导出任务列表 JSON」+ 已完成文件导出到公共目录（Android 旧壳/鸿蒙网关壳两端口径一致），供 2.0 导入；发版前验证 | P0 设计、正式版发布前实现 | 0.5–1.0 | W-18 |
| W-20 | AGC release profile 版本对齐材料与核对清单（project 侧提交；LB 账号侧执行 AGC 操作后回填与核对） | P0（M0） | 0.5 | W-18 |

## 附录 C：与既有文档的关系

- 取代：`docs/XDownload手机版UI设计方案.md` v1.2 中「方案 A（WebUI 内置移动布局层）」作为手机端主路线；该文档的 §4（品牌/i18n 规则）、§1.2（功能基线）、§7（F1–F9 手机功能）、§11（验收矩阵）继续作为本方案的设计输入。
- 衔接：`docs/直连下载-Go引擎嵌入OHOS-设计稿.md` 的 §2.5 路径清单与 §4 接口清单，由本方案 §5、§6 吸收并升级为正式契约。
- 沿用：`AGENTS.md` 的真机通道规则、发布证据链、构建产物脱敏与出生证明要求。
- v1.1 配套：`docs/手机端重构方案评审意见-20261219.md`（LEAD 评审意见）、`docs/手机端重构方案-修订对照表-20261219.md`（逐条对照）、`docs/手机端重构-里程碑与P0执行计划.md`（工作项/依赖/双周里程碑/P0 判据与分工）。
