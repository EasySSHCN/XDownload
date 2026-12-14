# Ghost Downloader 3 改进参考清单（GD 系列）

> **历史档案（不追改）**：文中技术栈/体积指标/部署方式（Vue3+Vite、SQLite、≤20MB、Astro/Cloudflare Pages 等）为当时方案，**现行口径见《XDownload软件开发手册》§1.2/§1.3**。

> 调研日期：2026-12-05　参考对象：[XiaoYouChR/Ghost-Downloader-3](https://github.com/XiaoYouChR/Ghost-Downloader-3)（v4.5.11，GPL v3.0，Python + PySide6，Windows/macOS/Linux/Android 四平台，GPL v3 分发）
> 对照基线：XDownload v1.3.10（Go 1.22+ 单 exe / MIT / 手册禁 GPL 依赖）
> 用途：功能思路与交互设计借鉴。开发条目以需求池 R-20261205-005~017 为准，本文件为对照档案。

---

## 0. 合规红线（GPL 传染隔离，硬性）

Ghost Downloader 3 为 **GPL v3.0**。XDownload 为 MIT 且《软件开发手册》§10 明确禁 GPL/AGPL 依赖。因此：

1. **零代码移植**：不复制/翻译/改写 GD 任何源码、注释、资源；只借鉴"功能思路 + 交互设计 + 协议行为"。
2. **零 GPL 引擎引入**：GD 的实现依赖中 N_m3u8DL-RE（GPL）、FFmpeg（LGPL/GPL）、Kelpie eD2k 引擎（GPL）一律禁止引入。
3. XDownload 自研替代：HLS/M3U8 引擎用纯 Go 自研（解析 + AES-128 解密 + TS 拼接）；eD2k 远期若做也须自研协议实现。
4. 可引入的等价 MIT/BSD/Apache 组件：utls（BSD-3，TLS 指纹）、quic-go（MIT，远期）、yt-dlp（Unlicense，**仅作为可选外部进程**集成，不链接、不打包进 exe）。

## 1. 特性对照总表

| # | Ghost Downloader 特性 | GD 实现要点 | XDownload v1.3.10 现状 | 决策 |
|---|---|---|---|---|
| G-01 | `ghd` CLI 命令行族（probe/add/tasks/task/pause/start/remove/wait） | 设置页一键安装 ghd，CLI 走 RPC 控制桌面端 | 仅 `--add <url>` 单命令，无任务查询/等待子命令 | ✅ 采纳 → **R-20261205-005** |
| G-02 | 真实浏览器 TLS 指纹（wreq 模拟 Chrome/Firefox，防 CDN 风控） | 拨号层 TLS ClientHello 指纹模拟 | Go 原生 net/http 栈，指纹特征明显，风控 CDN（如部分网盘/CF 盾站）易断流 | ✅ 采纳 → **R-20261205-006**（utls 自研适配） |
| G-03 | M3U8/HLS 下载（AES-128 解密、直播流、合并） | N_m3u8DL-RE(GPL)+FFmpeg 外部引擎 | 无 HLS 能力 | ✅ 采纳 → **R-20261205-007**（纯 Go 自研，GPL 引擎零引入） |
| G-04 | GitHub/HuggingFace 镜像加速（自动测速选优） | 加速功能包，测速选最快镜像 | indexhub 骨架已有（默认禁用），无加速镜像注入 | ✅ 采纳 → **R-20261205-008** |
| G-05 | 同名文件冲突策略：保留两者/覆盖/询问（v4.4.0） | 任务创建时全局+单任务选择 | 固定行为（沿用现有命名策略），无策略可选 | ✅ 采纳 → **R-20261205-009** |
| G-06 | HTTP 任务卡片分段进度条（v3.10.2） | 卡片上直观显示各分段区间进度 | 详情面板有连接级明细（R-20261202-004），列表卡片无分段可视化 | ✅ 采纳 → **R-20261205-010** |
| G-07 | 校验和随任务保存 + 粘贴对比（v4.4.0） | 任务保存 checksum，可粘贴期望值比对 | INTEGRITY 已有 SHA-256/分块校验（R-20261129-012），无"粘贴对比"交互 | ✅ 采纳 → **R-20261205-011** |
| G-08 | 更新日志 Markdown 富文本展示（v3.10.2） | 更新弹窗渲染 MD | OTA notes 为 RawMessage，升级页纯文本展示 | ✅ 采纳 → **R-20261205-012** |
| G-09 | 双击 .torrent/.m3u8 文件直接创建任务（v3.10.2） | 文件关联 + 命令行接管 | `--add` 可收 URL，未注册 Windows 文件关联 | ✅ 采纳 → **R-20261205-013** |
| G-10 | eD2k 协议（Kelpie 引擎，GPL） | Python 绑定 GPL 引擎 | 无 | 📋 记录 → **R-20261205-014**（远期自研评估） |
| G-11 | YouTube/Bilibili 视频站解析（yt-dlp + 框选片段/画质/字幕） | yt-dlp 外部引擎 | 无 | 📋 记录 → **R-20261205-015** |
| G-12 | 直播录制（Android 端/桌面 FFmpeg） | FFmpeg 外部引擎 | 无 | 📋 记录 → 并入 R-20261205-015 detail |
| G-13 | QUIC (HTTP/3) 全面支持（v3.6） | QUIC 传输 | net/http 无 h3（quic-go MIT 可引入，+3~5MB 体积） | 📋 记录 → **R-20261205-016**（受 20MB 体积红线约束评估） |
| G-14 | 功能包/插件体系（逐步开放插件 API） | Python 功能包机制 | 无插件架构 | 📋 记录 → **R-20261205-017**（远期架构评估） |
| G-15 | 智能分块无需合并 + 自动带宽适配 + 稀疏文件 | 分块直写、按带宽估算扩连接 | segmenter 已等价实现（动态 4→32 连接、位图直写 5s 落盘、带宽估算扩容、写合并器） | ✅ 已有，不立项 |
| G-16 | aria2 RPC 兼容（第三方工具直推） | 兼容子集 | internal/rpc 已实现 aria2 兼容子集（AriaNg/Motrix 可接管） | ✅ 已有，不立项 |
| G-17 | Tracker 列表自动更新 | 多源聚合+自动同步 | BT tracker 12h 自动同步 + 健康度评分已有 | ✅ 已有，不立项 |
| G-18 | 下载途中改链接/请求头/代理进度不丢失 | 任务编辑（Session 迁移） | changeUri（RPC）已有；请求头/代理编辑 UI 无 | 📋 记录 → 并入 R-20261205-017（远期架构，涉及任务 Session 重组） |
| G-19 | 磁力解析保存 .torrent 文件（v3.7.3 可选项） | 元数据落盘 | 已有（R-20261202-001 元数据落盘 + 死种提示） | ✅ 已有，不立项 |
| G-20 | 任务详情面板 + 点击文件直达（v4.4.0） | 详情侧栏 | 已有任务详情连接面板（R-20261202-004） | ✅ 已有，不立项 |
| G-21 | 原生系统通知（v3.6） | 四平台原生通知 | Windows Toast/托盘通知已有 | ✅ 已有，不立项 |
| G-22 | 单 Peer 加速 / 分片校验失败修复（v4.4.2） | BT 引擎调优 | anacrolix 引擎已有 peer 级连接管理 | ✅ 已有等价，不立项 |

## 2. 本期采纳批次（R-20261205-005 ~ 013，9 条，目标版本 v1.4.0 内测包）

| 条目 | Worker | 模型 | 主要落点 |
|---|---|---|---|
| R-005 CLI 子命令族 | gd-cli | GLM-5.3-Flash | `cmd/XDownload`（cli.go 新增）+ `internal/rpc/client`（新包）+ `internal/sysutil` 关联注册 |
| R-013 .torrent/.m3u8 文件关联 | gd-cli（同批） | GLM-5.3-Flash | 同上（关联注册与 CLI 同域，合并避免撞文件） |
| R-006 浏览器 TLS 指纹 | gd-tls | **GLM-5.4**（引擎级复杂改造） | 新包 `internal/core/tlsfp`（utls）+ segmenter transport 接线；禁改 multiuri.go |
| R-007 M3U8/HLS 引擎 | gd-hls | GLM-5.3-Flash | 新包 `internal/core/hls` + rpc.go（独占）addUri 识别 + persist task_type |
| R-008 GitHub/HF 镜像加速 | gd-accel | GLM-5.3-Flash | 新包 `internal/core/accel` + multiuri.go（独占）镜像注入；不新增 RPC 方法 |
| R-009 冲突策略 | gd-frontend | GLM-5.3-Flash | web/dist 前端（独占）+ scheduler 落盘行为 |
| R-010 分段进度条 | gd-frontend | 同上 | web/dist（详情/卡片复用现有 segments 数据） |
| R-011 校验和粘贴对比 | gd-frontend | 同上 | web/dist 详情面板 + integrity 结果展示 |
| R-012 更新日志 Markdown | gd-frontend | 同上 | web/dist 升级横幅/弹窗 MD 渲染（自研轻量渲染器，禁外链脚本） |

## 3. 文件边界契约（并行防撞）

- `internal/config/config.go`：**契约键已由 lead 预先落好**（`download.conflict_policy` / `net.tls_fingerprint` / `accel` 段），worker **禁改**此文件，只读。
- `internal/core/multiuri/multiuri.go`：gd-accel **独占**。
- `internal/core/segmenter/segmenter.go`：gd-tls **独占**（TLS 接线点只动 transport 构建处）。
- `internal/rpc/rpc.go`：gd-hls **独占**。
- `web/dist/*`（app.js / index.html / app.css / locales）：gd-frontend **独占**。
- `cmd/XDownload/main.go`：gd-cli 改动收敛到新文件（cli.go / fileassoc_windows.go），main.go 只加最小接线（--add 已有入口扩展 + 关联参数解析两处调用点）。
- 各 worker 新增文件优先放自己的新包目录；集成由 lead 统一构建验证。

## 4. 远期记录（不参与本期计数）

- R-20261205-014 eD2k：GPL 引擎不可引入，须自研 eD2k 协议客户端（低优先，社区需求少时降级）。
- R-20261205-015 视频站解析+直播录制：yt-dlp（Unlicense）作为可选外部进程集成（探测 PATH/内置下载器下载 yt-dlp.exe 到数据目录），UI 提供"视频站解析"入口；直播录制依赖 HLS 引擎成熟后评估。
- R-20261205-016 QUIC/H3：quic-go（MIT）引入评估，须验证单 exe ≤20MB 红线（当前包体 ~23MB 需先做瘦身或接受超限决策）。
- R-20261205-017 插件体系 + 任务中途编辑（headers/proxy/URL 热更）：涉及任务 Session 重组架构，远期。

## 5. 决策依据摘录

- GD 官网/README 四大宣传点：快在刀刃（TLS 指纹+智能分块）、合而不同（全协议）、一触即发（扩展嗅探接管）、尽在掌控（aria2 兼容+中途编辑）。
- XDownload 差距最大且用户价值最高：**TLS 指纹（烂网/风控站）+ HLS（视频场景）+ 镜像加速（GitHub/HF 大文件）**——三者构成 v1.4.0 主打卖点。
- 前端小功能（冲突策略/分段进度/校验对比/MD 日志）为体验补齐批次。
- 浏览器扩展嗅探（GD "一触即发"）对应 XDownload 手册 §8 extension/，属 M5 里程碑既有规划，不在本批（另行推进）。

---
*维护：lead 会话（2026-12-05）。GD 特性如后续版本演进（v4.6+），增量调研后在此追加，不修改已发布结论。*
