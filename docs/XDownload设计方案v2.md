# XDownload 设计方案 v2（完善版）

> **历史档案（不追改）**：文中技术栈/体积指标/部署方式（Vue3+Vite、SQLite、≤20MB、Astro/Cloudflare Pages 等）为当时方案，**现行口径见《XDownload软件开发手册》§1.2/§1.3**。
—— 单 exe 下载器 + 官网 + 在线升级 + 多语言 + 换肤 + 跨环境

> 版本：v2.0　日期：2026-11-22　状态：设计定稿待评审

---

## 〇、方案总览（新增五大模块标 ★）

```
┌───────────────────── 客户端 xdownload.exe ─────────────────────┐
│ Core: 动态分段 / BT / 多源竞速 / SQLite 续传 (v1 方案不变)        │
│ ★ i18n 引擎: zh-CN / zh-TW / en / ko                            │
│ ★ Theme 引擎: 内置主题 + 外部 .xtheme 皮肤包                     │
│ ★ Auto-Update: 差分升级 + 签名校验 (连官网 API)                  │
│ ★ 跨环境: Win7~11 / x64+arm64 / 便携+服务+容器                   │
└──────────────────────────┬─────────────────────────────────────┘
                           → HTTPS
┌────────────────────── ★ 官网 xdownload.cn ──────────────────────┐
│ 产品页 / 下载分发 / 更新 API / 遥测开关 / 文档                    │
└─────────────────────────────────────────────────────────────────┘
```

---

## 一、★ 多语言系统（i18n）

**借鉴对象**：VS Code（JSON 资源 + 语言包可热插）、Motrix（i18next 全量打包）。

- **格式**：扁平 key JSON（`task.new_download`），编译期嵌入 4 种语言 → **单 exe 依然成立**；
- **范围**：v1.0 首发 `简体中文 zh-CN`、`繁體中文 zh-TW`、`English en`、`한국어 ko`；
- **架构留口**：`locales/` 目录可放额外 `.json` 语言包，运行时合并 → 社区翻译不用改二进制；
- **切换**：语言随 UI 设置即时生效，无需重启；首次启动按系统 locale 自动选择，缺失回退 en；
- **质量配套**：`%s` 占位符校验脚本（CI 阻断漏译）、复数规则按 CLDR（韩文无复数、英文有）、RTL 结构预留（表意文字四种语言不需要，但 CSS 用逻辑属性写法留后路）；
- WebUI 与原生托盘菜单共用同一份语言资源文件。

## 二、★ 外观皮肤系统

**借鉴对象**：AriaNg（纯 CSS 变量）、VS Code 主题包、qBittorrent 深色模式。

- **双层皮肤架构**：
  1. **内置主题**：Light / Dark / Follow-System（CSS 变量实现，零成本切换）+ 若干彩色主题（如"深海""樱花"）；
  2. **外部皮肤包 `.xtheme`**：本质是 zip（改名），内含 `theme.json`（元数据：名称、配色 token、背景图）+ CSS 覆盖层 + 可选 logo/字体；拖入 WebUI 即装 → **不触碰 exe → 保持单文件纯度与安全**；
- **配色令牌**：主色/强调色/圆角/密度（紧凑/舒适）/字体缩放，皮肤包只允许覆盖 token，禁止执行脚本（安全边界）；
- 每皮肤声明 `minAppVersion`，不兼容时禁用并提示。

## 三、★ 在线升级系统（重点，安全设计）

**借鉴对象**：Electron Updater（签名链）、Squirrel（差分）、Motrix 的教训（update.yml 装 GitHub 直链）。

**升级通道**：`stable` / `beta`，用户可切；默认**仅检查提醒，确认后升级**（下载器工具不适合静默重启——正在下载任务会被打断）。

**协议**（官网提供）：

```
GET https://api.xdownload.cn/v1/update/check
    ?channel=stable&arch=x64&os=windows&ver=1.0.0&lang=zh-CN
→ 200 {
  "version": "1.1.0",
  "release_date": "...",
  "notes": { "zh-CN": "...", "en": "...", "ko": "...", "zh-TW": "..." },
  "full":  { "url": ".../xdownload-1.1.0-windows-x64.exe", "sha256": "...", "size": 15873024 },
  "delta": { "url": ".../xd-1.0.0_1.1.0-win64.xdelta",  "sha256": "...", "size": 1900000 },
  "min_supported": "0.9.0"
}
```

- **差分升级**：exe 约 15MB，全量下载也快，但保留 xdelta 通道给弱网；
- **完整性**：更新包 Ed25519 签名（公钥硬编码在客户端），SHA-256 双校验；下载升级包本身也走自家分段引擎；
- **升级流程**：下载新版到 `%LOCALAPPDATA%\xdownload\update\` → 校验 → 提示"重启并升级" → 旧 exe 把新 exe 原子替换至自己（Windows：改名旧→`.old` 再覆盖，重启清理）——**单文件自更新，无需安装器服务**；
- **任务保护**：升级前自动 pause 全部任务并落盘位图，升级后 resume；
- **强制升级线**：低于 `min_supported`（含安全修复）时阻断继续使用并强推更新；
- 客户端每 24h 检查一次，可关。

## 四、★ 产品官网（含更新接口）

```
xdownload.cn
 ├─ /                  产品主页（动效 + 特性对比表，四语言站点）
 ├─ /download          稳定版/测试版下载（含便携版、arm64、SHA-256 校验值展示）
 ├─ /changelog         版本历史（与更新 API 同源数据）
 ├─ /docs              使用文档 + REST/RPC API 文档 + 皮肤包规范
 └─ /themes            社区皮肤市场（人工审核后上架）

api.xdownload.cn  (后端)
    ├─ /v1/update/check      → 第三节协议
    ├─ /v1/update/download/  → 升级包分发（CDN 回源）
    ├─ /v1/trackers          → BT tracker 服务端聚合（替代/兜底第三方列表）
    └─ /v1/telemetry         → 匿名统计（默认关闭，opt-in）
```

**技术栈建议**（轻量、低成本）：
- 前台：Astro 静态站 + 四语言路由（`/zh/` `/en/` `/ko/` `/tw/`），托管 Cloudflare Pages（免费、全球、抗打）；
- API：Go 小服务（同一套代码复用客户端的更新逻辑模块），SQLite/Postgres，托管任意 VPS/Cloudflare Workers；
- 分发：更新包推 R2/OSS + CDN；`latest.json` 短缓存（60s），安装包长缓存；
- **防劫持**：官网全端 HTTPS + 更新包签名校验双保险（CDN 被污染时签名仍兜底）；
- 官网与客户端语言联动：下载页按客户端上报 lang 返回对应语言说明。

## 五、★ 多运行环境兼容

**借鉴对象**：aria2（全平台单二进制）、Motrix（只做桌面）。

| 环境 | 支持方式 |
|---|---|
| Windows 10/11 x64 | 主形态，单 exe |
| Windows 10/11 arm64 | 同源交叉编译 ARM64 版 |
| Windows 7/8.1 x64 | Go 1.20 工具链产 Win7 可用二进制（旧 WinRT 依赖），降级 UI |
| Windows Server | `--headless`：无 Tray，纯 RPC + WebUI，可注册为 Windows 服务 |
| 便携环境 | exe 同目录放 `portable.flag` → 配置写本地目录，U 盘即插即用 |
| Docker/Linux | 同一代码库交叉编译 `xdownload-linux-x64`，官方镜像 `xdownload/server` |
| macOS（远期） | 代码库本身跨平台，v1.x 补签名公证 |

**实现要点**：
- GUI 抽象层隔离平台调用（Tray/通知/自启用接口注入），核心引擎零平台依赖；
- Windows API 直调 syscalls，**不引 CGO** → 交叉编译无障碍；
- 多显示器 DPI、深浅色跟随系统、HiDPI 全适配。

---

## 六、核心传输引擎（继承自 v1，摘要）

### 动态分段调度器（IDM 之长 + Motrix 之异）

```
阶段1 探测: 1 连接测速 (T0)
阶段2 分割: 单连接 < 带宽估计且支持 Range → 分割 4 段
          每 5s 将最慢段二分, 上限 min(32, ceil(带宽/2Mbps))
阶段3 收尾: 剩余 < 2×分段粒度时合并, 防尾部拖移
多源: URI 按 EWMA 速度评分排序, 慢源降权, 失败自动补源,
      段级独立重试(指数退避+抖动, 上限 20 次)
```

### 续传持久化

- SQLite WAL + 每 5 秒落盘段位图；`.xd` sidecar 位图文件（人可读校验点）；
- `If-Range` + ETag 双确认，服务器内容变更自动拒绝，防串文件。

### BT 子系统

- DHT 双栈 / LPD / PEX / UPnP 全默认可用；
- Tracker 列表：多 CDN 并行抓取去重 + **健康度评分**（延迟/宣告成功率）淘汰死 tracker；
- 首尾块优先、sequential 边下边看开关、做种比例/时间可设。

## 七、参数默认值（对比 Motrix）

| 参数 | Motrix | XDownload | 理由 |
|---|---|---|---|
| split/连接数 | 64 固定 | 动态 4→32 | 礼貌+效率平衡 |
| min-split-size | 1M | 4M（尾部自动收缩） | 减少请求数 |
| max-tries | 0（无限） | 20 | 防封 |
| retry-wait | 10s | 指数 2s→300s | 退避 |
| 断点落盘 | 10s | 5s | 更小损失 |
| 证书校验 | 无 | 开+任务级豁免 | 安全 |
| 内存 | ~200MB | <50MB | Go |

## 八、功能清单

**MVP**：HTTP/HTTPS/FTP + 动态分段 + 断点续传、Tray + WebUI、aria2 兼容 RPC、SQLite 持久化、Chromium 扩展接管。
**v1.0**：BT/磁力、Metalink/多 URI 竞速、视频嗅探、UPnP/NAT-PMP、剪贴板/Thunder 监听、批量任务、i18n 四语言、内置主题。
**v1.x**：Ed2k 插件、RSS 订阅、局域网远程管理、皮肤市场、差分升级、Win7/Server/arm64。

## 九、里程碑

| 阶段 | 内容 | 周期 |
|---|---|---|
| M1 | 核心引擎 + 续传 + WebUI 骨架（内置 Light/Dark/Follow） | 2 周 |
| M2 | BT + aria2 兼容 RPC + 浏览器扩展 | 2 周 |
| M3 | i18n 四语言 + 皮肤包规范 + 官网上线（含更新 API） | 2 周 |
| M4 | 在线升级全链路（差分+签名+自替换）+ Win7/Server/arm64 适配 | 2 周 |
| M5 | 嗅探、tracker 评分、社区皮肤市场、发布 1.0 | 2 周 |

## 十、风险清单

1. Win7 适配拖累开发 → M1-M3 只保 Win10/11，M4 降级构建单独验证；
2. 更新通道是安全命门 → 签名私钥离线，CI 只持公钥验签；
3. 皮肤包审核 → 沙箱加载（只读 CSS token，无 JS），官网市场人工上架；
4. 官网冷启动带宽 → 安装包走免费 CDN，主站零成本起步。
