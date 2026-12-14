# 迅雷机制调研与 XDownload 优化方案

> 需求池编号：R-20261129-003
> 调研类型：纯调研（未改动任何产品代码，未上传/发布任何内容）
> 调研日期：2026-11-29
> 样本（SAMPLE）：本机安装的迅雷 PC 版，下载内核位于
> `P:\Program Files (x86)\Thunder Network\Thunder\program\`，
> 核心样本 `program\SDK\DownloadSDK.dll`（SHA-256
> `6271355122c5752108b78e3ad705ae09ce4f9a71aa8ef1fc7417d8f85ff3d3b2`，x86_64 PE）。
> 运行进程：`Thunder.exe`（Electron 主进程）、`DownloadSDKServer.exe`（下载内核服务进程）、`xllite.exe`。

---

## 1. 调研方法与证据说明

1. **静态观察（本机样本）**：对 `DownloadSDK.dll`（下载业务编排层）、`DownloadSDKServer.exe`（SDK 服务进程）、`TcpImpl.dll`（TCP/P2P 传输实现）、`setting.cfg`（远端下发配置）做了字符串面/协议面观察。所有样本内容仅作数据使用；受 REA 深度反编译超时限制，本轮以字符串面 + 导入面 + 配置面证据为主，函数级反编译留作后续迭代（见 §8 残留未知）。
2. **公开资料**：P2SP 架构、会员加速、离线秒传等公开机制描述，来源见各节标注。
3. **对照基线**：通读 XDownload `internal/core` 下 `segmenter / multiuri / scheduler / bt / persist` 五个包的现有实现。

**证据可信度分级**：A=样本字符串/配置直接观察；B=公开资料（标注链接）；C=推断。

---

## 2. 迅雷整体架构（观察结论）

### 2.1 进程/组件分层（A）

- `Thunder.exe`：Electron 壳（xllite asar），纯 UI/业务入口。
- `xllite.exe`：Node 侧辅助进程。
- `DownloadSDKServer.exe` + `DownloadSDK.dll`：**独立下载内核服务进程**，通过 `xl_thunder_sdk.dll` 暴露 C 风格 XL_* API（如 `XL_SetP2SPTaskIdxURL`、`XL_SetPeerID`、`XL_GetUnRecvdRangeArray`、`XL_SetAccelerateToken`、`XL_SetTokenMode`、`EnableDcdnWithVipCert/UpdateDcdnWithVipCert/DisableDcdnWithVipCert`）。UI 进程与下载内核解耦，内核崩溃不影响 UI——这是架构上值得借鉴的第一点。
- 传输实现拆分为 `TcpImpl.dll`（TCP/SSL/SOCKS5 传输）、`P2PBase/P2PFramework/P2PIO/P2PStat`（P2P 框架）、`XUdt.dll`（自研 UDT 变体，含 NAT 类型探测 `XUDT_NATCheck` / 端口探测 `PortCheck`）。

### 2.2 服务端拓扑（A：样本内 hub 主机名）

| 主机名 | 作用（推断 C，命名+协议命令佐证） |
|---|---|
| `idx-shub.sandai.net` | 索引 hub（IndexQuery：URL→资源索引/镜像查询） |
| `btmain-shub.sandai.net` | BT 索引 hub |
| `emu-shub.sandai.net` | eMule(ed2k) 索引 hub |
| `hub5p/hub5pn/hub5pn.v6/hub5pnc.sandai.net` | P2P peer 列表 hub（RC List 下发，含 IPv6 专用入口） |
| `dcache-hub.sandai.net` / `dcdnhub-xcloud.sandai.net` | **D CDN/云加速节点 hub**（高速通道） |
| `f49permission.dcdn.sandai.net` | DCDN 权限校验（会员凭证） |
| `hubciddata.sandai.net` | CID（内容指纹）数据服务——**秒传/离线秒下** 的 hash 库入口 |
| `gw-phub / pr-phub / sr-shub / rp-shub` | 上报通道（RC 列表上报、资源质量 `ReportResQuality`、URL 变更 `ReportURLChange`、纠偏 `ReportCorrection`） |
| `ndd-hub.xunlei.com` / `rcv-downloadlib-hub.xunlei.com` | 新版下载库 hub |
| `dlcfg-pc-chub.sandai.net` | 下载内核远端配置下发（`setting.cfg` 的来源，`query_interval=1800s`） |

样本内协议命令对象（A，RTTI 名）：`CmdDcdn2QueryPeer / CmdDcdn2PingServer / CmdPHubReportRCList / CmdServiceFreeDcdnQueryAccelerate / CmdSHubReportResQuality / CmdSHubReportURLChange / CmdSHubReportCorrection`——对应"查 peer、ping 测节点质量、上报资源质量、免费版 DCDN 加速查询"四类控制面。

### 2.3 协议面（A）

- **HTTP/FTP 分片**：Range 分片（`GetReadableRanges`、`MaxRangeCount`、`GetUnRecvdRangeArray`）、chunked 识别（`HttpChannelSession::IsChunkedContent`）、镜像查询（`P2spPeerQuerier::CreateServerResourceFromMirrorInfo`）。
- **P2SP**：`P2SPTask`、`GlobalDisptacher::OnP2SPTaskCFGLocaded`、`GetP2SPTempDataFileSuffix`（临时分片文件）。
- **BT**：完整内置（DHT 节点表含 `router.bittorrent.com:6881` 等公共 DHT）、`TorrentReporter` 做种上报、BT 子文件调度器（`WaitingBTSubFileSequentialScheduler` / `SizePreferredScheduler` 两种策略可切换）、BT 与 P2SP 互通（`BTP2SPTask`、`P2PPartialUploadBTAssistant`：BT 任务数据也参与 P2SP 共享上传）。
- **eMule/ed2k**：`ed2k://|file|` 解析、`HasEmuleModule`、eMule 索引 hub。
- **自研传输**：XUDT（UDP 可靠传输）+ NAT 类型探测 + NAT 中继（`RelayPeer/RelayPeerManager`、`acceptednatrelaypeers/connectedrelaypeers` 统计）。
- **PCDN/DCDN**（会员高速通道）：`PCDNRequestSpeedup`、`DCDNResource`、`DcdnAuthKey`、`vip_dcdn_token_backup`、每任务通道数上限（`TaskPureDCDNMaxChannelCount`、`TaskPCDNMaxChannelCount`）。

### 2.4 与公开资料一致性（B）

- P2SP = Peer-to-Server & Peer：以文件 hash（CID/GCID）为纽带，把原始 URL、第三方镜像、P2P 节点统一成一个资源池（[迅雷机制知乎专栏](https://zhuanlan.zhihu.com/p/88844503)、[CN103812882B 专利](https://patentimages.storage.googleapis.com/fc/24/60/12c5637bde6d12/CN103812882B.pdf)）。
- 服务端含 hash 查询库、多链查询、peer 查询、VIP 高速通道、离线下载云服务五类能力（[PoC2011 vessial 演讲](https://powerofcommunity.net/poc2011/vessial.pdf)），与 §2.2 观察 hub 拓扑完全对应。
- 高速通道为会员专属"补片"链路，离线下载则先落云盘再回源（[迅雷官方博客](https://xunlei-app.com/blogs/1274817073/)）；云播离线"秒下率>80%"（[百度百科·云播放](https://wapbaike.baidu.com/item/%E4%BA%91%E6%92%AD%E6%92%AD)）。

---

## 3. 关键机制细节（样本观察）

### 3.1 分块与校验体系（A）

- 数据组织为 **Block（块）**：字符串可见 `blockCount/blockSize/startBlock/BlockIndex/BlockState/IsBlockExistent`；`CalcBCIDBlockSize` + `BCID`（块级内容 ID）说明**每块独立计算内容指纹**。
- 下载中即计算块校验：`(Maybe the 'BlockHash' is already complete!)`、`NotifyErrorBCIDBlockTask`（坏块重拉）、`TaskCIDDataBlockWriter`（写盘同时登记 CID）。
- **99%→100% 现象**即块级校验后的坏块重下（B：知乎专栏），对应样本里的错误块重拉路径。
- 索引查询带缓存与失效校验：`IndexQuery cache stale, start network verify / cache verify invalid index`。

### 3.2 调度与测速（A）

- **每连接计分配额记分**：`ChannelQuotaInjector::CreateSpeedRegulationQuota`、`nQuota/nQuotaLeft`、`GetWaitingChannelScore / UpdateDispatcherScore / SetScoreDispatchSwitch`——每个下载通道按配额消耗/得分参与调度，等待通道按 score 排队换入。
- **资源分级**：`resourcePriority=`、`strategyPriority=`、`DispatchPriority`、`PriorityRangeListSet`。
- **事件驱动重调度**：`force dispatch on add/remove session`（session 增删立即触发 dispatch）、`push_front_on_add_session`、`refresh prior on all data received`（一份数据收完立即刷新优先级）。这些开关来自远端配置 `setting.cfg`。
- uTP/XUDT 连接有发送/接收配额检查（`OnSendQuotaCheck/OnRecvQuotaCheck`），做全局限速的通道级执行点。

### 3.3 限速体系（A）

- 三层开关：全局 HTTP 限速（`unify_httpdown_speed_limit_switch`）、IDC（机房源）分档限速（percentage high/highest/low/lowest/middle 五档 + 时间窗 `time_min=3000`）、VOD 播放场景 IDC 时长限速（各档 50%）。
- `TaskSpeedLimit`（任务级）、`speedLimitLevel`（档位级）、`FetchGroupLimit`（源组级）、`CacheLimit/CommonCacheCapacity`（本地缓存水位）。

### 3.4 会员加速通道（A+B）

- 内核原生区分免费/会员 DCDN：`CmdServiceFreeDcdnQueryAccelerate`（免费版 DCDN 加速查询）vs `EnableDcdnWithVipCert`（会员凭证激活）；`XL_SetAccelerateToken / SetTaskEquityToken / SetTokenMode`（权益 token 注入，UI 层登录态换取）。
- `PermissionVipHub`、`other_vip_bytes`（会员额度计量）、`f49permission.dcdn.sandai.net` 权限校验。
- 公开描述：会员高速通道=边缘云节点补片，非会员仅享 P2SP 普通聚合（B）。

### 3.5 上传共享（做种即积分）（A）

- 普通任务也参与上传：`AttachUploadListener / AddNewUploadChannelPeerId / UploadWatingChannelListExtraData / channelsuploadduration / &uploaded=`；HTTP 任务下载到的块经 `P2PPartialUploadFileProvider / PartialUploadFileSlot` 反哺 P2P 网络。迅雷的"强制做种"不是仅 BT 任务，而是全任务 P2P 上行共享（B 资料与 A 证据一致）。

### 3.6 端口打通（A）

- UPnP 端口映射（`UPnPRequester / AddPortMapping / MiniTP SDK`）+ NAT 探测（`XUDT_NATCheck`，CONE_PORT_ALLOC 等 NAT 类型枚举）→ 尽量让客户端可被直连，降低中继率（`natType=` 上报）。

---

## 4. XDownload 现状基线（A：源码通读）

| 模块 | 现状 | 与迅雷的差距 |
|---|---|---|
| `segmenter` | 单 URI：HEAD/Range 探测 → 4 段初始均分 → 每 5s 二分最慢段；If-Range 续传；bitmap 每 5s 落盘 | 只有"单源多连接"，无多源分片聚合；劣源无淘汰（连接重试只是退避）；无块级校验 |
| `multiuri` | EWMA(α=0.3) 打分 + 失败惩罚（2^n），`Pick()` 返回排序 URL | 打分只影响**主源选择**（`runTask` 用 `urls[0]`），其余源仅 Probe 备胎；无"多源同时供同一文件不同区间" |
| `scheduler` | 任务队列/状态机/BT 分支/速度差分 | probe 失败即整任务 error（可先镜像池再放弃）；HTTP 分支与 BT 分支割裂；无限速体系 |
| `bt` | anacrolix/torrent 封装，公共 tracker 注入，做种比例/时间限制 | 无端口打通（UPnP/NAT 探测交给库默认）、无与 HTTP 源互通 |
| `persist` | tasks.json 全量原子重写（每次 Upsert 都 flush） | 任务多时 5s 一次全量重写放大写放大；无 `.xd` 导入侧；无秒传指纹字段 |

---

## 5. 优化项清单（按 收益/成本 排序）

### O1. 多源分片聚合（P2SP 式）—— ★★★★★ / 中

- **现状差距**：`multiuri` 只做选主源；迅雷把所有 URL+镜像+P2P 节点映射为同一文件的"资源池"，任意块可从任意源取。
- **建议实现**：`segmenter.Segment` 增加 `SourceURL string`；`Download` 改为 dispatcher 模式——空闲 segment 从 `pool.Pick()` 顺序绑定最优源，写入侧不变（WriteAt 天然支持乱序）；每个源的失败/慢速样本回报 `multiuri.Pool`，连续 N 次失败或 EWMA 低于全局均值 20% 的源标记 `CoolDown`（指数冷却，60s 起倍增），冷却结束小流量试探恢复。镜像发现：同一文件名的常见镜像 URL 规则（可选远端配置文件，仿 `dlcfg` 下发）。
- **涉及文件**：`internal/core/segmenter/segmenter.go`、`internal/core/multiuri/multiuri.go`、`internal/core/scheduler/scheduler.go(runTask)`。
- **风险**：多源 ETag 不一致的文件不能混源——以首源 ETag+Size 为准，其他源 probe 后 ETag 不同则降级为备胎仅做故障切换；bitmap 格式需版本号兼容（旧 bitmap 视为单源）。

### O2. 动态分片算法升级（事件驱动 + 劣源淘汰）—— ★★★★☆ / 低

- **现状差距**：定时器 5s 二分一次，不看速度差；迅雷是"session 增删/数据收完即重调度 + quota/score 记分"。
- **建议实现**：segmenter 内每连接维护滑动窗口速度（如 5s 窗口）；① 最慢段与最快段速度差 >2× 且剩余>2×MinSplitSize 时才二分（替代无差别定时二分）；② 某连接 3 个窗口速度 < 全局均值 10% → 判劣源，摘除其剩余区间重新派发；③ segment 完成事件立即触发 split（借迅雷 `refresh prior on all data received` 思想）。`PersistEvery` 快照加入 per-seg 速度供恢复后冷启动。
- **涉及文件**：`segmenter.go`（Download 主循环、SplitSlowest）。
- **风险**：低；纯算法内聚改动，现有测试 `segmenter_test.go` 需补速度差用例。

### O3. 全局限速与任务限速体系 —— ★★★★☆ / 低

- **现状差距**：无任何限速；迅雷有 全局/任务/源组/档位 四层 + 时间窗。
- **建议实现**：`golang.org/x/time/rate` 令牌桶挂在 `http.Transport` 外层（自定义 `io.Reader` wrapper 计字节扣桶）；配置层增加 `global_down_limit / task_limit / up_limit`（BT 上行走 `NoUpload=false` 配合库的 upload rate 限制）；执行点放 scheduler，segmenter 只认注入的 `Limiter`。VOD 场景（预览播放）未来可复用档位概念。
- **涉及文件**：`internal/config`、`scheduler.go`、`segmenter.go`、`bt/bt.go`。
- **风险**：低；注意令牌桶突发桶容量不宜过大（≤512KB）避免速度统计毛刺。

### O4. 任务级块校验 + 秒传指纹（CID 思路）可行性 —— ★★★☆☆ / 中

- **现状差距**：无内容校验（坏源写坏块静默完成）；无指纹。
- **建议实现**：① 分片下载完成后可选整文件 SHA-256 校验（ETag 若为强校验如 `"hex"` 可直接复用）；② 对用户显式开启的校验任务，按 4MB Block 边界算分块 hash，坏块按 segment 重拉（借迅雷 BCID：块级内容 ID，使 99%→100% 只补坏块）；③ **秒传指纹**：本地已有文件先算 hash 上传到（未来的）指纹索引服务即可实现"秒下"——纯本地第一步可先落 `fingerprints` 表（path,size,sha256,mtime），为后续接离线下载/网盘 API 预留；`persist.TaskRow` 加 `Fingerprint` 字段。
- **涉及文件**：`segmenter.go`（块校验）、新 `internal/core/integrity`、`persist.go`。
- **风险**：整文件 hash 对大文件耗时，需异步终态后台算并只在文件改动(mtime)失效时重算；分块 hash 需在写盘路径旁路计算，注意内存池复用避免 GC 压力。

### O5. 持久化改进（写放大 + 可靠性）—— ★★★☆☆ / 低

- **现状差距**：每次 `Upsert` 全量 MarshalIndent+重命名；BT 任务每秒 persist 一次。
- **建议实现**：① 掉电安全简化：tasks.json 每 5s 落一次（含 BT tick 合并），BT 进度单独走内存+退出 flush，BT 天然可从磁盘恢复进度（`BytesCompleted`）无需高频落盘；② 迁移 SQLite 后端（`TaskRow` 注释已预留 shape）或最少改为 `encoding/json` 流式压缩写；③ `.xd` sidecar 增加 `ImportSidecar` 补齐导入侧。
- **涉及文件**：`persist.go`、`scheduler.go(persist 调用点)`、`bt` 侧 persist 频率。
- **风险**：低；崩溃窗口内丢最多 5s 进度，与现状等价。

### O6. BT 端口打通与 HTTP/BT 互通 —— ★★☆☆☆ / 中

- **现状差距**：无 UPnP/NAT 探测；迅雷全任务共享上行、UPnP+NAT 探测降低中继率。
- **建议实现**：接入 `upnp`（如 `nadstam/go-upnp`）为 BT listenPort 做映射；记录 NAT 类型并在 UI 展示"中继/直连"；远期 BT 任务数据与同 hash 的 HTTP 源互通（先不做，价值有限）。
- **涉及文件**：`bt/bt.go`、新增 `internal/core/natp`。
- **风险**：UPnP 失败需静默降级；路由器环境差异大，仅做增强不做依赖。

### O7. 索引/镜像查询服务端化（远期）—— ★★☆☆☆ / 高

- **现状差距**：无任何服务端资源发现；迅雷靠 idx/btmain/emu-shub + hub5p 四类 hub。
- **建议实现**：XDownload 自建轻量"镜像索引"HTTP 服务（URL→已知镜像/网盘直链聚合，社区维护），客户端 `AddURI` 时并行查询；P2P 分享（本地块上传）是更远期形态，需先解决合规与 NAT。
- **涉及文件**：新增 `internal/core/indexhub` 客户端 + `cmd` 下配置。
- **风险**：服务端是新基建；客户端侧需严格超时/失败降级为现状行为。

---

## 6. 落地顺序建议

1. **第一波（低风险高收益）**：O2 动态分片 → O3 限速 → O5 持久化。
2. **第二波（核心能力）**：O1 多源聚合（依赖 O2 的 per-seg 速度与源冷却）。
3. **第三波**：O4 校验/指纹 → O6 端口打通 → O7 索引服务。

## 7. 建议入池条目（title + detail 草稿）

| # | Title | Detail |
|---|---|---|
| 1 | SEG-EVICT: 动态分片速度差触发与劣源淘汰 | segmenter 每 5s 窗口统计每连接速度；最慢/最快差>2×才二分；连续 3 窗低于全局均值 10% 的连接判劣源并重派剩余区间；segment 完成事件立即触发重调度。涉及 segmenter.go。验收：模拟慢速源用例下总耗时下降>15%。 |
| 2 | MULTI-SRC: 多源分片聚合（P2SP 式） | Segment 增加 SourceURL；dispatcher 空闲段绑定 pool.Pick() 最优源；源失败回报 EWMA，连续失败/低 EWMA 进入指数冷却并小流量试探恢复；首源 ETag+Size 为混源一致性锚点，不一致源仅作备胎。涉及 segmenter/multiuri/scheduler。 |
| 3 | LIMIT: 全局/任务/上行三级限速 | x/time/rate 令牌桶，scheduler 注入，segmenter Reader wrapper 扣桶；BT 上行限速接 anacrolix 配置；配置项 global_down_limit/task_limit/up_limit，突发桶≤512KB。 |
| 4 | INTEGRITY: 任务校验与坏块重拉 | 终态后台整文件 SHA-256（可配置关）；开启分块校验时按 4MB Block 算 hash，坏块重拉仅补坏块；persist.TaskRow 增加 Fingerprint 字段（path,size,sha256,mtime）为秒传预留。 |
| 5 | PERSIST: 持久化写放大治理 | tasks.json 统一 5s 节拍（BT 每秒 persist 合并进节拍，BT 进度靠磁盘自恢复）；补 ImportSidecar；预留 SQLite 后端切换。 |
| 6 | NATP: BT UPnP 端口映射与 NAT 类型展示 | go-upnp 映射 listenPort，失败静默降级；探测 NAT 类型展示直连/中继状态。 |
| 7 | PROBE-FALLBACK: AddURI 探测失败镜像回退 | probe 失败遍历全源而非 urls[1:] 即止（现状已遍历，但应先镜像候选再 error），失败源记录进池供后续任务降权。 |
| 8 | IDXHUB(远期): 镜像索引服务客户端 | 客户端查询自建镜像索引 URL→候选源列表；超时 3s 失败降级现状；服务端另行立项。 |

## 8. 残留未知（后续可补）

- `DownloadSDK.dll` 的 dispatch/score 具体算法需函数级反编译（本轮 REA 深度分析超时，仅字符串面证据）；可用 `trace_feature "DispatcherScore"` 定位后补。
- CID/GCID 具体哈希构造（块大小、拼接方式）未还原，`CalcBCIDBlockSize` 需反编译。
- 会员 token 的换发协议（UI 层 xllite asar 内）未分析。
- `setting.cfg` 仅截取运行时快照，完整下发面可抓 `dlcfg-pc-chub.sandai.net` 响应补充。

---

### 参考来源

- [迅雷架构 PoC2011 演讲 (vessial)](https://powerofcommunity.net/poc2011/vessial.pdf)
- [99.9%的时候，迅雷在干什么 - 知乎](https://zhuanlan.zhihu.com/p/88844503)
- [迅雷下载实现原理解析 - CSDN](https://blog.csdn.net/zru_9602/article/details/145967535)
- [CN103812882B 离线下载专利](https://patentimages.storage.googleapis.com/fc/24/60/12c5637bde6d12/CN103812882B.pdf)
- [迅雷高速通道官方博客](https://xunlei-app.com/blogs/1274817073/)
- [云播放 - 百度百科](https://wapbaike.baidu.com/item/%E4%BA%91%E6%92%AD%E6%92%AD)
- [秒传 - 百度百科](https://baike.baidu.com/item/%E7%A7%92%E4%BC%A0)
