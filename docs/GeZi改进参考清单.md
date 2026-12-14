# GeZi-downloader 改进参考清单（对照分析）

> **历史档案（不追改）**：文中技术栈/体积指标/部署方式（Vue3+Vite、SQLite、≤20MB、Astro/Cloudflare Pages 等）为当时方案，**现行口径见《XDownload软件开发手册》§1.2/§1.3**。

> 分析日期：2026-12-03
> 对照对象：[huaotem-bot/GeZi-downloader](https://github.com/huaotem-bot/GeZi-downloader) v2.4.4（AGPL-3.0，.NET Framework 4.8 + WPF 四网盘下载器）
> 分析方式：全量 clone 源码（临时副本 `工作区根/_tmp_gezi/`，用完可删）+ 三个子代理分别深读引擎层、协议/产品层，并与本项目 `internal/` 现状盘点对照。
> 结论一句话：**GeZi 最大的资产不是某个单点功能，而是"每条实测事故换来的常量与状态机 + 面向失败的设计习惯"；可直接搬参数与判据，协议层与本项目路线不同只取思想，UI 层巨石是反面教材不要学。**

---

## 〇、两个项目的定位差异（先说清楚哪些能抄）

| | XDownload（本项目） | GeZi-downloader |
|---|---|---|
| 定位 | 通用下载器（HTTP/FTP/BT/磁力 + aria2 兼容 RPC） | 四网盘（夸克/UC/阿里/迅雷）分享链接下载器 |
| 技术栈 | Go 单 exe + WebView2 + Vue3 WebUI | C#/WPF，引擎+Providers 分层 |
| 核心引擎 | 自研动态分段（段池+worker=段数，上限 32 连接） | bezzad 调度壳 + 自研零件（分片×8 工作窃取，上限 4096 连接） |
| 协议层 | 无网盘协议 | IPanProvider 四网盘 + TLS 指纹对抗 |
| 许可 | MIT | AGPL-3.0（**只学思想与参数，不搬代码**，否则 MIT 项目被传染） |

**法律边界：GeZi 是 AGPL-3.0。本文档只记录行为、参数、状态机与设计思想，禁止复制其源码到本项目。**

---

## 一、P0：安全与正确性（对照 GeZi 直接修）

### 1. 私钥/令牌入库（对应 GeZi SecretProtector 的 fail-closed 思想）
- **现状**：`scripts/keys/private.key`（Ed25519 私钥）、`releases/config/rpc.token` 明文入库；官网 API `fbenvelope.go` 硬编码对称密钥。
- **GeZi 做法**：`SecretProtector.cs` —— DPAPI(CurrentUser) + 独立熵文件（32 字节随机数 + ACL 收紧）+ `enc:v1:` 版本前缀平滑迁移 + **加密失败必须抛异常拒绝保存（fail-closed），解密失败返回空按未登录处理**。
- **动作**：私钥移出 git（CI 用 secret 注入公钥）；RPC token 启动时生成落本地受 ACL 保护文件；密钥相关代码一律 fail-closed。

### 2. 升级链路的两个放行漏洞（对应 GeZi 更新检查的保守判据）
- **现状**：`update.go:270` 公钥为空时 `Verify` 直接放行；`min_supported` 强制升级线收下后无阻断逻辑。
- **GeZi 对照**：更新 tag 必须解析成合法三段版本否则当"没有更新"（不误报）；assets 命名不匹配导致 Size 恒 0 的教训（打包名与校验名双认）；登录判据"宁可失败不可伪装成功"。
- **动作**：公钥为空 → 拒绝升级（fail-closed）；min_supported 命中 → 阻断使用并强推；版本/资产解析失败 → 判"无更新"而非"有更新"。

### 3. 失败终局判据缺失（对应 GeZi RetryPolicy 的分类思想）
- **现状**：XDownload 统一 `MaxTries=20 + 退避 2s→300s`，磁盘满/权限拒绝也会重试 20 次；无"终局 vs 可重试"分类。
- **GeZi 做法**：`RetryPolicy.cs` 集中回答两问——①异常是传输层断开还是磁盘错误（16GB 文件 91% 处被误报"写盘失败"的教训）；②该失败值不值得重试（内容校验失败/磁盘空间/无权限/已不存在 → 终局，其余 → 重试）。
- **动作**：Go 侧定义错误分类（`errors.As` + 哨兵错误，**不学它的字符串匹配文案**——它自己踩过中英文消息变体导致判据失效）；写盘类错误直接终局，网络类才进退避。

---

## 二、P1：引擎吞吐与韧性（GeZi 实测参数直接可用）

### 4. worker 池与段池解耦 + 工作窃取深度 ×8（本项目最大的引擎升级点）
- **现状**：XDownload worker 数 = 初始段数（4，上限 32），二分只重新分配现有连接，**并发连接数永不增长**；`AdaptiveMaxConns()` 只被测试调用。
- **GeZi 做法**（`ChunkSplitter.cs`）：片数 = 覆盖关系自然得出，片大小 `seg = clamp(total/(并发×8), minSeg, maxSeg)`；worker 池恒等于目标并发（**刻意不夹到片数**）。窃取深度 8 是"全项目唯一被反复验证的比例"——片少时一条慢连接攥着大块啃、其余连接干等（静态 32 片 1.00 MB/s vs 4096 片 2.69 MB/s 实测）。
- **参数**：minSeg 三档 <8MB→512KB / 8~64MB→256KB / ≥64MB→128KB（128KB 是硬底线：单片 64KB 在 13KB/s 连接只要 4.7s，TLS 握手 0.3~0.6s 吃掉 6~13%）；maxSeg 分档 <32MB→1MB / <256MB→2MB / <2GB→8MB / ≥2GB→16MB（防尾部塌缩）。
- **动作**：重构 segmenter——目标并发 C（初始 4，可爬升到 min(32, ceil(bw/2Mbps))），切片数 = ceil(total/seg)、seg 按 ×8 公式；worker 从段池窃取。**切片必须是纯函数**：每次重算要与续传位图逐字节一致，禁止时钟/随机数（GeZi 因 plan 不一致丢过全部进度）。

### 5. 自适应并发爬升状态机（把 AdaptiveMaxConns 真正接上）
- **GeZi 做法**（`ConnectionClimber.cs`）：30 秒节流最多调一次 → 总速度没降就 +25% 步进 → 总量降 >15% 判"加错了"回退并**记拐点**（5 分钟过期，防 CDN 抖动把当天钉死在低位）→ 总速度连续 20 秒为 0 立即减半重开（不受节流限制）。
- **实测数据**（GeZi 日志）：512→5.96 / 2048→20.16 / 3000→24.20 / 4096→23.09 MB/s——连接数存在真实拐点，静态公式不如带反馈的爬山。
- **GeZi 反向教训**：它的 climber 最终被关闭（实测零收益），且"收尾期降并发"被证实是尾部骤降真凶。
- **动作**：XDownload 接 AdaptiveMaxConns 时用爬升状态机替代静态公式；**收尾阶段（剩余 < 2×minSeg）绝不降并发**。

### 6. 慢连接判据：中位数相对阈值 + 三重节流（防重连风暴）
- **现状**：XDownload 劣源淘汰 = 连续 3 窗 < 均值×10%，无全局节流。
- **GeZi 做法**（`SlowWatchdog.cs` + `OverallSlowGate.cs` + `SpeedReconnectGovernor.cs`）：
  - 判慢线 = 同飞连接速度**中位数 × 0.5**（均值会被少数快连接拉高——它实测过"170/254 路被均值误判"）+ 4KB/s 死亡底线；动态线有效时**绝不** max 绝对线（修过"全员 13.5KB/s 被绝对线 16KB/s 全判慢 → 747 次重连风暴"）；
  - 0 字节窗口 = 死连接，立即换不等超时；其余"剩余字节/速度 > 重连成本(1000ms)"才换；
  - 整体限速判定：慢连接数×2 ≥ 样本数 → 服务端按 IP 整体配额低，粘滞 30 秒不抢占；
  - 全局"因慢重连"10 秒窗口最多 4 次；
  - **换连接 ≠ 真失败**：换连接零退避、不占重试预算、不放大 Timeout。
- **动作**：XDownload 的劣源淘汰判据换中位数；补整体限速粘滞判定与全局重连节流；把"换连接"从退避重试里拆出来。

### 7. Range 降级容忍闸门
- **GeZi 做法**（`RangeDowngradeGate.cs`）：某 CDN 节点偶发"要 Range 回 200"，60 秒窗口容忍 3 次，第 4 次才判"真不支持 Range"；窗口过期重置计数；**每任务独立实例**。
- **动作**：XDownload 下载中途遇 200 时先容忍再判死，防止几百 MB 下到 90% 一夜作废。

### 8. 续传强化四件
- 半截片安全余量：非完整片 Position 回退 64KB 再对齐 4KB；第一个未完成片整片归 0（否则顺序校验前缀永远推不动）。
- 小洞吃掉：续传表 ≤16MB 的空洞并入前片，别让 178MB 因 512KB 竞态洞作废。
- **SourceKey 源指纹**：resume 校验三道——TotalBytes + If-Range Validator + 本地源指纹（`总长|源标识`），兜住 ETag 拿不到的空档。XDownload 的 persist 记录直接带上源指纹（multiuri anchor 或 host+path+length），避免 GeZi"按路径定位 resume"的结构弱点。
- 快照与切分互斥：保存位图期间暂停切分一轮，防"改原段 End + 登记新段"与快照竞态。

### 9. 磁盘感知落盘（XDownload 完全没有的一层）
- **写合并器**：一次攒 N 个写包 → **按偏移排序 → 相邻合并成连续段一次写**。SSD 默认 64 包/16MB，机械盘放大到 512 包/64MB（512 连接每批 64 个孤立段 = 每 4MB 64 次寻道 ≈ 上限 6 MB/s）。
- **内存缓冲上限 + 背压**：HDD 512MB / SSD 256MB，超限暂停生产端，下载速度自动降到磁盘速度（无上限时机械盘场景 100 秒堆 1.8GB 内存——对 XDownload 的 ≤50MB RSS 硬指标是直接威胁）。
- **机械盘探测**：IOCTL_STORAGE_QUERY_PROPERTY + SeekPenaltyProperty（Go 可 syscall 实现，失败按 HDD 保守处理）；**按盘符聚合**多任务并发预算（3 任务×128 路同一块 HDD 比单任务 512 路还糟，磁头物理限制）。
- 预分配整文件（`f.Truncate(size)`）作为任务选项：边下边播成立的前提，代价是立刻占盘。
- 打开参数：大缓冲 + RandomAccess 语义（Go 的 os.File 天然随机写，主要学"写合并 + 背压 + 按盘聚合"三件）。

### 10. 慢启动闸门 + 预检测速
- **GeZi 做法**（`SlowStartGate.cs` + `PreflightProbe.cs`）：平方放行 1→2→4→16→256→封顶，判据"已真正领到活的 worker ≥ 已放行数"，10 秒硬超时兜底，退出路径无条件全放行防死锁，片数 ≤8 豁免；前 8 条连接错峰 `min(i,8)×25ms` 削 TLS 握手山峰（瞬时开满 256 连接同步 DNS，DNS 抖动 1 秒全灭的教训）。
- **动作**：XDownload 起任务时加慢启动；现有 probe（HEAD→Range GET）把 `SpeedSample` 字段接上（目前声明了从未赋值——设计稿"阶段1 探测测速"实际缺失），测速值喂给并发爬升。

---

## 三、P2：调度与产品功能

### 11. 全局任务并发闸门 + 真排队
- **现状**：`maxConc` 赋值后从未使用，AddURI→立即 Start，无排队；RPC `tellWaiting` 返回的其实是 paused 任务（语义失真）。
- **GeZi 对照**：调度器默认并发 3，任务级并发 + "排队中"状态 + 阻塞下限防饿死（两个迅雷任务各阻塞等 16 条连接 → 第二个假死"排队中 0 B/s"的修复：阻塞下限 = min(预算÷在跑任务数, 16)）。
- **动作**：接上 maxConc 做任务池+排队，tellWaiting 变真排队；多任务并发预算参考"预算÷任务数×2 软上限"模式。

### 12. 失败语义化与自愈分类
- **GeZi 做法**：401/403/410/412 → 触发"重取直链续传"而非失败；"200 + 几十字节错误页"靠长度识别（LinkLengthMismatch）；刷新上限按 `total/(实测速度×TTL×0.75)` 动态算；任务失败原因给"人话"（探测失败/DNS 失败/Range 不支持/服务端 503 分开说）；**"网络故障 ≠ 资源失效"三态语义**（断网时整列变红是骗人的）。
- **动作**：XDownload 失败原因结构化（probe 失败/鉴权失败/Range 不支持/校验失败各自成错误码）；mirror 源轮换时区分"该源坏了"与"文件没了"。

### 13. 边下边播（可选特性，GeZi 参数全可抄）
- moov 位置纯字节探测（头部 64KB 走链 / 尾部只读 16 字节拿 box 头，TailProbe 128KB）；主下载开始前、连接空闲时 64 路并行抓 moov，预算 30s + 超时转后台 60s 补抓；**播放优先级窗口**：拖进度条 → 窗口内未开始片提入优先队列。
- XDownload 落点：WebUI 内置播放器 + segmenter 段池加优先级重排（现有 cond 调度已支持段完成即重调度，加优先级队列即可）。

### 14. 取消/暂停语义二分 + 残留清理
- **GeZi 语义**：取消 = 彻底放弃立刻清理（后台 12 轮×250ms 重试删除，绕 Windows 句柄占用）；暂停 = 保留一切进度；UI 立即置 Cancelling 中间态。
- **动作**：XDownload RPC remove/unpause 已分开，补上"取消任务的临时文件清理策略 + 删除失败重试"，`.xd` sidecar 与临时分片目录在取消终态后清扫（参考"先分片后元数据"顺序，防"几 GB 分片还在、记账没了"）。

### 15. 日志脱敏（直接可移植成 Go 包）
- **GeZi 做法**（`LogRedactor.cs`）：纯函数；签名参数（Signature/sign/token/…）按 `(?<![A-Za-z0-9])name=` 精确形态匹配（防误伤"设计/签收"）；Cookie/Authorization 整值打码；JWT 三段式整串打码；值保留前 4 位便于比对；幂等。
- **动作**：XDownload 日志会包含带 RPC token 的 URL 与任务 URI——写一个 `internal/logredact`，panic 落盘、错误日志、反馈信封统一过一遍。

### 16. 直链导出（可选）
- GeZi 导出 aria2c/curl/Motrix 格式时**必须同时给匹配的 UA+Cookie+Referer**（裸链粘到 aria2/IDM 必 403）。XDownload 的任务可加"导出为 aria2c/curl 命令"功能（含本项目需要的 header），与 aria2 兼容 RPC 形成双向。

---

## 四、P3：工程组织（GeZi 的教训正好治 XDownload 的病）

### 17. 常量单一权威点（治"配置→引擎接线断裂"）
- **现状**：`config.go` 里 MaxConnsPerTask/MinSplitSizeMB/MaxTries/RetryBackoffMaxS/PersistIntervalS/TrackerSyncHours/DHTPort 定义后无人读取，引擎用硬编码常量（数值巧合相同）。
- **GeZi 教训**：同一默认值在 UI 层与引擎层各写一份、注释写 256KB 实际 64KB——它自己记录过"这行写错把上游修复整个覆盖掉"。解法是常量集中到 Core 纯函数 + 自测钉死。
- **动作**：segmenter/scheduler 常量改读 config，补"配置值→引擎行为"映射单测；每个常量只有一个定义点。

### 18. 诊断日志配对
- GeZi 的"请求值/实得值"日志配对（要 512 条只租到 37 → 服务端配额；要 512 租到 512 却跑不满 → 客户端卡预算）定位"吃不满线程"一击必杀。XDownload 的连接健康面板（conninfo 0-100 分）已经不错，补"目标并发 vs 实际在飞 vs 每连接速度分布"三元组日志。

### 19. 发布件与仓库卫生
- GeZi：打包白名单 + SHA256SUMS + SBOM + CI 门禁（0 警告 + 自测全过 + 可打包）+ 零依赖自测宿主。
- XDownload 已有 71 个测试（核心算法层覆盖好），补：rpc/bt/config/webui 裸奔包的最小测试（尤其 webui 的 ThemeCSS 白名单是安全面）；清掉 `.bak-v128`、嵌套 `target/` 构建残留、`debug.log`。

### 20. 顺带自查项（非来自 GeZi，盘点时发现的自家缺口）
- FTP 宣传与实现不符（零实现）——要么实现要么从文案撤下。
- aria2 标准 WebSocket RPC（`ws://host/jsonrpc`）不受支持，AriaNg 默认模式接不上——当前 `/rpc` 是 HTTP handler。
- SQLite 只是接口占位（实际原子 JSON）；i18n 引擎孤儿（`i18n.T` 零调用）；tracker 健康度评分未实现（7 条硬编码，服务端还返回已停运 tracker）；NAT-PMP 未实现；差分升级字段解析但未实现；`.torrent` 文件任务无入口；BT 无 per-task 限速。

---

## 五、反面教材（明确不要学）

1. **巨石类**：`MainWindow.Download.cs` ≈139KB/2690 行、`DownloadService.cs` 3324 行 God class——业务机制寄生在视图层，无法单测。XDownload 现有 core/rpc/ui 分层是正确方向，保持。
2. **字符串匹配当判据**：错误分类靠匹配中英文文案，上游改文案判据全失效。Go 用 `errors.As` + 哨兵错误。
3. **机制加了又关、尸体留代码**：ConnectionClimber→EndgameCap→EndgameNow 三代实验全注释关闭，死代码读三遍才知哪个开关是活的。参数化实验要有"实验→结论→删代码"闭环。
4. **静态全局可变状态**：网盘租约/运行计数/重连窗口全是 static，单进程可用，多实例即翻车。
5. **resume 按目标路径定位**：同名不同源串进度，被迫叠 Validator+SourceKey 两道补丁。XDownload 从一开始就把源指纹放进 persist 记录。
6. **夹取链过长且分散**：UI→网盘预算→服务端上限→磁盘→网盘软上限→阻塞下限→租约→慢启动→档位→物理上限，每层都产过 bug。要么合成一个可单测的"预算计算器"纯函数，要么接受这是最常出 bug 的区域。

---

## 六、建议落地顺序

1. **本周可做（P0）**：私钥/token 出库 + 验签 fail-closed + min_supported 阻断 + 错误终局分类。
2. **下个迭代（P1 核心）**：worker 池与段池解耦（×8 窃取）→ 接 AdaptiveMaxConns + 爬升状态机 → 中位数判慢 + 重连节流 → 写合并器 + 内存背压。
3. **再往后（P1/P2）**：续传四件强化 → 慢启动 + 预检测速 → 任务排队 → Range 降级闸门 → 日志脱敏。
4. **按需（P2/P3）**：边下边播、直链导出、配置接线收尾、自查项清单逐项清。

> 参数速查（抄 GeZi 实测值）：窃取深度 8；minSeg 512/256/128KB；maxSeg 1/2/8/16MB；爬升 30s 节流/+25%/回退阈值-15%/拐点记忆 5min/停滞 20s 减半；判慢 中位数×0.5 + 死亡底线 4KB/s；换连接成本 1000ms（收尾 5000ms）；重连节流 10s/4 次；整体限速粘滞 30s；Range 容忍 60s/3 次；写合并 SSD 64包/16MB、HDD 512包/64MB；内存背压 HDD 512MB/SSD 256MB；慢启动 1→2→4→16→256、错峰 25ms。
