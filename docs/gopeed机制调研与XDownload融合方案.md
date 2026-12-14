# gopeed 机制调研与 XDownload 融合方案

> 调研日期:2026-12-07 · 调研对象:[GopeedLab/gopeed](https://github.com/GopeedLab/gopeed)@main(v1.9.3 后开发线)
> 证据说明:**A = 本地落仓源码图谱证据**(trail 建图 7190 节点/11834 边,引用 文件:行号;仓库快照在 `tmp\oss-study\gopeed`,临时区定期清理,行号以 2026-12-07 快照为准);**B = README/官网/生态资料**。
> 范式:对齐《迅雷机制调研与XDownload优化方案.md》(证据分级/收益成本/入池草稿)与《GhostDownloader改进参考清单.md》(GPL 红线/对照总表)。

---

## 0. 项目速览(B)

| 维度 | 事实 |
|---|---|
| 定位 | Go + Flutter 全平台下载器(HTTP/HTTPS、FTP/FTPS、HLS、BT/磁力、eD2k),桌面/移动/Web/Docker/CLI |
| 热度 | ~15.4k stars,GopeedLab 组织(browser-extension、webview_go 独立仓库),依赖更新持续到 2026-11/12,**活跃** |
| 许可 | **GPLv3**(本体) |
| 技术栈 | Go 1.27 核心 + Flutter 原生 UI(桌面 Dart FFI c-shared、移动 gomobile bind,`bind/` 6 文件);核心与 UI 全协议解耦 |
| 关键依赖 | `anacrolix/torrent`(BT,与 XDownload 同款)、`monkeyWie/goed2k`(eD2k,**MIT**)、`dop251/goja`(JS 扩展运行时)、`modelcontextprotocol/go-sdk`(MCP 官方 SDK)、`tetratelabs/wazero` + `gruf/go-ffmpreg`(FFmpeg WASM,**GPL**)、`go-git`(扩展 Git 安装)、`bbolt`(存储)、`mholt/archives`+`bodgit/sevenzip`(自动解压)——`go.mod:L5-L31`(A) |

## 1. 合规红线(GPLv3 传染隔离,硬性)

gopeed 本体为 **GPLv3**,XDownload 为 MIT 且《软件开发手册》§10 禁 GPL/AGPL 依赖(GD 清单 §0 已确立范式),因此:

1. **零代码移植**:不复制/翻译/改写 gopeed 任何源码、注释、资源;只借鉴"功能思路 + API 形状 + 协议行为 + 架构分层"。
2. **GPL 组件禁入**:`gruf/go-ffmpreg` 的 ffmpeg WASM blob 以 **GPLv3 + libx264/libwebp/libmp3lame/libopus/libvpx** 构建(官方 README 明示 "you will have to publicly acknowledge ... this is GPL ffmpeg")——**禁止引入、禁止随包分发**(红线等同 GD 清单对 FFmpeg 的处置)。
3. **可引入的 MIT/Apache 等价组件**(已核实):
   - `monkeyWie/goed2k` — **MIT**(eD2k 协议库,Kelpie/GD 系亦有引用先例)
   - `dop251/goja` + `goja_nodejs` — MIT(纯 Go ES 引擎,无 CGO)
   - `modelcontextprotocol/go-sdk` — MIT(MCP 官方 SDK)
   - `tetratelabs/wazero` — Apache-2.0(WASM 运行时,若未来引非 GPL wasm 模块可用)
   - `mholt/archives` / `bodgit/sevenzip` — 引入前逐个复核 LICENSE(清单内标注"待核实")
4. gopeed **不进入** XDownload 构建链;本调研产物仅本文档与需求池草稿。

## 2. gopeed 架构与核心机制(A 级证据)

### 2.1 分层架构

```
ui/flutter(375 文件)──FFI/gomobile──bind/(6 文件)
     │ REST/WebSocket
pkg/rest(REST API + Web 会话 + MCP 挂载)
pkg/mcpserver(MCP 工具面)
pkg/download(Downloader 门面 + 任务/存储/扩展宿主/webhook)
internal/protocol/{http,bt,ed2k,ftp,hls}(协议 fetcher 实现)
internal/{httpclient,controller,blob,tempfiles,...}(基础设施)
```

核心热点:`pkg/download/downloader.go` 的 `NewDownloader`(L146-L180,133 入边)与 `Setup`(L182-L430,105 入边)是全引擎装配点;存储可插拔(`pkg/download/storage.go` `NewMemStorage` L54-L59)。

### 2.2 协议 fetcher 统一抽象

以 `internal/protocol/hls/fetcher.go` 骨架为例(A),所有协议实现同一形状:

- `Setup(ctl *controller.Controller)` / `Meta()` / `Resolve(req)` / `Patch(req, opts)` / `Start/Pause/Close` / `Progress()` / `Stats()`
- **`Patch`+`mergeReqExtra`(L331-L365)**:下载途中改 URL/请求头/选项不丢进度——任务参数热改的协议层支撑(与 GD 清单 G-18 同源需求)。
- HLS 内部:`resolvePlanLocked`(L215-L268)解析出分片计划 → `launchWorkers`/`downloadSegment`(L659-L685)并发下分片 → `supervise`(L557)监管运行态。**无转码,TS/fMP4 直拼**——与 XDownload `internal/core/hls/hls.go`(TS 拼接 + fMP4 init+fragments + AES-128)同思路,双方独立验证了"纯 Go 拼接"路线正确。

### 2.3 JS 扩展系统(gopeed 最大差异化,对应 XDownload R-20261205-017)

运行时:`pkg/download/engine/engine.go` `NewEngine`(L215-L286,37 入边)——**单个 goja 运行时 + event loop**(`loop.RunOnLoop`,L226),注入 `gojaurl`/`gojaerror` polyfill;每任务/钩子触发重新执行脚本(无 require,插件必须单文件,B 级:官方商店文档)。

宿主:`pkg/download/extension.go`(A)完整 API 面:

- **安装/升级**:`InstallExtensionByGit(url)`(L50)/`InstallExtensionByFolder(path, devMode)`(L54)/`UpgradeCheckExtension`(L121)/`UpgradeExtension`(L146);Git 安装经 `extension_git_transport.go`(go-git 直连仓库,支持 `#子目录`)。
- **生命周期钩子**:四钩子 `OnResolve`(URL→N 文件资源展开)/`OnStart`(改 URL/补 Header/换 CDN)/`OnError`(可 `Continue()` 重试, L942-L946)/`OnDone`,统一泛型分发 `doTrigger[T]`(L437-L524)。
- **激活规则**:`Script.match(event, req)`(L700-L729)按 URL/事件模式匹配才激活,避免全量执行。
- **声明式配置**:`Setting`/`SettingType`/`parseSettings`(L958-L982)——扩展 manifest 声明设置项,宿主渲染 UI 并持久化。
- **隔离设施**:每扩展独立 `InstanceLogger`(前缀 `[author@name]`,debug 仅 devMode 输出)与 `ContextStorage`(KV 持久化,L984-L1029);启停开关 `SwitchExtension`(L181);manifest 校验 `validate()`(L577)。
- 进阶能力:`extension_webview*.go` 提供扩展内 WebView(登录态/复杂解析场景)、`engine/ffmpeg/runtime.go`(L12-L13)把 go-ffmpreg 以 wasm 形式暴露给扩展做**免转码音轨/视频轨合并**——FFmpeg 能力被隔离在"扩展可选依赖"层,不污染核心(架构思路可借鉴,组件本体 GPL 禁入)。
- 工程质量佐证:扩展域 22 个测试文件(兼容性/取消/UA/匹配/尺寸提示/运行时事件均有专测),B 级:官方扩展商店已有生态(视频站/AI 模型站/网盘解析模板)。

### 2.4 MCP Server(AI 接入面)

`pkg/mcpserver/server.go`(A):`NewServer(downloader)` 用官方 `modelcontextprotocol/go-sdk`;工具 schema 用 **泛型反射生成**(`toolInputSchema[T]`/`toolOutputSchema`,L192-L229);`registerTools`(L353-L545)注册 15 个工具(resolve/create/list/get/status/stats/pause/continue/delete + 扩展管理 6 个);请求携带协议特有 extra(`httpRequestExtra`/`btRequestExtra`,L61-L79)与校验和选项(`checksumOption`)。B 级:README 宣示"自然语言创建/查询/管理下载任务",已对接 Agent 生态。

### 2.5 自动化与安全细节

- REST 面(`pkg/rest/`):api/resolve/task/extension/mirror/**webhook** 全量暴露;`server.go` 中 `constantTimeTokenEqual`(L389-L391)做**常时时间比较防 token 时序攻击**、`webSessionStore`(L43-L92)Web 会话、`isProtectedWebFilePath`/`isMCPPath`(L429-L439)路径防护。
- Webhook + 下载后脚本(`pkg/download/webhook*`,A;B:README"下载后脚本自动化")。
- CLI 三命令统一 `--format json`(成功输出 `{"status":"completed","files":[{"path","size"}...]}`,失败 `{"status":"failed","error"}`,日志走 stderr)——机器可校验的 CLI 输出契约(B)。
- 内置 GitHub 镜像加速(`internal/githubmirror`,A;XDownload `internal/core/accel` 已等价,R-20261205-008 已实施,不立项)。

## 3. 特性对照总表

| # | gopeed 机制 | 实现要点(A 级) | XDownload v1.3.10 现状 | 决策 | 入池 |
|---|---|---|---|---|---|
| P-01 | **JS 扩展系统**(goja 四钩子+manifest+Git 安装+商店生态) | §2.3 全套;单运行时+事件循环;match 激活;声明式 setting;隔离日志/存储 | 无插件架构(GD G-14 记录远期 R-20261205-017) | ✅ **采纳路线评估——gopeed 即 R-017 的最佳参照实现** | R-20261207-001 |
| P-02 | **MCP Server**(官方 go-sdk,15 工具,泛型 jsonschema) | §2.4;直接挂 REST 服务,stdio/HTTP 双形态 | 无 MCP 面;有 aria2 兼容 JSON-RPC + Bearer(可复用 dispatch 层) | ✅ 采纳——XDownload 接 DSH/Agent 生态的最短路径 | R-20261207-002 |
| P-03 | eD2k 协议(`monkeyWie/goed2k` **MIT**) | `internal/protocol/ed2k` fetcher 化接入 | 无(GD G-10 记录远期自研 R-20261205-014) | ✅ **决策反转:MIT 库引入替代自研**,成本从高降中低 | R-20261207-003 |
| P-04 | FFmpeg WASM 音视频合流(`go-ffmpreg`+wazero) | §2.3 末;GPL blob | HLS 已纯 Go 拼接;音视频分离流(DASH)无合流 | ❌ **GPL 红线禁入**;需求侧并入 yt-dlp 外部进程方案(G-11/R-20261205-015) | 并入既有 |
| P-05 | **Webhook + 下载后脚本**(任务完成事件自动化) | `pkg/download/webhook`;REST 触发 | 无任何任务事件外呼钩子 | ✅ 采纳(低成本高联动价值,配合 DSH 生态) | R-20261207-004 |
| P-06 | 自动解压(mholt/archives + 7z) | 任务完成后按选项解包 | 无 | ✅ 采纳(依赖许可证先核实) | R-20261207-005 |
| P-07 | CLI `--format json` 机器输出 + `resolve` 预览 | stdout JSON 契约/日志分流 stderr | xd-tools 子命令族已有(R-20261205-005),无 JSON 契约 | ✅ 采纳(小改动,便于脚本/AI 调用) | R-20261207-006 |
| P-08 | 任务参数热改不丢进度(`Patch`+`mergeReqExtra`) | §2.2;改 URL/头/代理会话迁移 | 仅 changeUri;头/代理编辑无 | 📋 记录(与 GD G-18 同源,依赖任务 Session 重组,远期) | 并入 R-20261205-017 |
| P-09 | REST 安全细节(常时 token 比较/会话存储/路径防护) | §2.5 | rpc.go `authorized` L265-L282 常规比较 | ✅ 采纳安全加固项(低改动) | R-20261207-007 |
| P-10 | 扩展商店(官方中心化) | gopeed.com/store + Git 直装 | — | 📋 随 P-01 二期;初期 GitHub 直装即可 | — |
| P-11 | 浏览器接管扩展(独立仓库) | Chrome/Edge/Firefox 推送到核心 | — | 📋 随 P-01 三期 | — |
| P-12 | bbolt 存储引擎 | KV 嵌入式 | persist 自研已做写放大优化(迅雷方案 O5 已落地) | ❌ 不立项(已有等价) | — |

**已有等价、不立项对照**:HLS 纯 Go 拼接(hls)、GitHub 镜像加速(accel)、BT 引擎(anacrolix 同款 + tracker 同步/元数据落盘)、分段调度(segmenter 动态扩连接/位图直写)、aria2 RPC 兼容。

**XDownload 相对优势保持项**(gopeed 无对应实现,继续强化):①`internal/core/tlsfp` TLS 指纹伪装(gopeed 用 imroc/req 常规栈);②`internal/core/multiuri` P2SP 多源聚合;③`internal/core/natp` UPnP 端口打通与 HTTP/BT 互通;④aria2 生态兼容(AriaNg/Motrix 直接管);⑤单 exe/便携模式。

## 4. 收益/成本排序(迅雷方案范式)

| 项 | 收益 | 成本 | 批次建议 |
|---|---|---|---|
| P-01 扩展系统 | ★★★★★(生态杠杆:视频站/网盘/AI 站解析不进核心代码) | 高(新模块 goja 宿主 + 四钩子 + manifest + 存储隔离) | 先预研 PoC(钩子触发+URL 匹配+设置项跑通),再入池立项 |
| P-02 MCP | ★★★★☆(DSH/Agent 直连,自然语言管下载) | 中(官方 SDK 起步快,复用 rpc dispatch) | v1.5 候选 |
| P-03 eD2k(MIT) | ★★★☆☆(协议面补齐,国内场景) | 中低(库引入 + fetcher 适配 + UI 标识) | 评估后可提前 |
| P-05 Webhook/脚本 | ★★★☆☆ | 低 | v1.4.x 可进 |
| P-07 CLI json | ★★☆☆☆ | 低 | v1.4.x 可进 |
| P-09 安全加固 | ★★☆☆☆ | 低 | 随任意版本 |
| P-06 自动解压 | ★★★☆☆ | 低(依赖许可核实后) | 视依赖结论 |

## 5. 建议入池条目草稿(R-20261207 系列)

> 仅供 pool-add 前评审,登记动作待 lead 确认后走 `scripts/` 流水线。

1. **R-20261207-001** `title: JS 扩展系统预研(gopeed goja 四钩子路线 PoC)`
   `detail:` 新包 `internal/ext`——纯 Go 嵌入 goja(MIT)单运行时+事件循环;manifest.json 声明 name/author/version/match/settings;实现 onResolve(URL→资源列表展开)与 onDone 两个最小钩子;每扩展独立日志前缀与 KV 存储;安装源仅本地目录(devMode);零 GPL 代码移植,API 形状参照 gopeed `pkg/download/extension.go` 行为描述,实现自研;验收=示例扩展(某直链重定向改写)+ 单测覆盖触发顺序。
2. **R-20261207-002** `title: MCP Server 接入(stdio+HTTP,复用 rpc dispatch)`
   `detail:` 官方 `modelcontextprotocol/go-sdk`(MIT);首批工具 resolve_task/create_task/list_tasks/get_task_status/pause/continue/delete 七个;输入输出 schema 用泛型反射生成;鉴权沿用 Bearer token;文档化对接 DSH Agent 示例。
3. **R-20261207-003** `title: eD2k 协议支持(goed2k MIT 引入评估)`
   `detail:` 反转 R-20261205-014"远期自研"结论:goed2k 为 MIT 可引入;评估包体增量(20MB 红线)、ed2k 服务器/KAD 连通性、fetcher 化接入 `internal/core` 与 RPC addUri 识别 `ed2k://`;产出评估报告后再立项实施。
4. **R-20261207-004** `title: 任务 Webhook + 下载后脚本`
   `detail:` config 增 `webhook.url`/`onsuccess`/`onerror` 段;任务终态(成功/失败/做种停止)POST JSON 摘要;失败重试 3 次退避;下载后可选执行本地命令(参数白名单,路径注入防护)。
5. **R-20261207-005** `title: 下载完成自动解压(可选)`
   `detail:` 评估 `mholt/archives`(许可证待核)支持 zip/7z/tar;任务创建时可选"完成后解压";磁盘配额联动 quotaCheck。
6. **R-20261207-006** `title: CLI --format json 机器输出契约`
   `detail:` xd-tools 全子命令支持 `--format json`;成功 `{"status":"completed","files":[{path,size}]}`、失败 `{"status":"failed","error"}`;日志一律 stderr;补 e2e 断言脚本。
7. **R-20261207-007** `title: RPC 鉴权常时时间比较加固`
   `detail:` `internal/rpc/rpc.go` token 比较改 constant-time(subtle.ConstantTimeCompare);补时序回归单测。

## 6. 残留未知

1. gopeed 扩展 WebView 能力(`extension_webview*.go`)对单 exe 体积/依赖的影响未量化(它引入 GopeedLab/webview_go fork)——P-01 二期再评估。
2. `mholt/archives`、`bodgit/sevenzip` 当前版本 LICENSE 待逐个复核(P-06 前置条件)。
3. goed2k 的 KAD 网络现状与国内 eD2k 服务器存活率未实测(影响 P-03 收益判断)。
4. gopeed UI 为 Flutter 与 XDownload(WebView+Tauri)架构不同,UI 层无借鉴面,本方案不涉及前端采纳条目。

## 参考来源

- [gopeed GitHub 仓库](https://github.com/GopeedLab/gopeed) · [中文 README](https://raw.githubusercontent.com/GopeedLab/gopeed/main/README_zh-CN.md)(本地快照 `tmp\oss-study\gopeed\README_zh-CN.md`)
- [pkg.go.dev/go-ffmpreg(GPL 声明)](https://pkg.go.dev/codeberg.org/gruf/go-ffmpreg#1)
- [goed2k MIT 许可(libraries.io)](https://libraries.io/go/github.com%2FmonkeyWie%2Fgoed2k) · [Kelpie NOTICE(MIT 转引)](https://gitcode.com/XiaoYouChR/Kelpie/blob/main/NOTICE#1)
- [Gopeed 扩展开发模板(四钩子/单文件约束)](https://gopeed.com/zh/store/vincent%40gopeed-extension-demo)
- [gopeed browser-extension](https://github.com/GopeedLab/browser-extension)
- 内部:迅雷机制调研与XDownload优化方案.md · GhostDownloader改进参考清单.md · 软件开发手册 §10
