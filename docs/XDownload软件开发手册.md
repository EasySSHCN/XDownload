# XDownload 下载器软件开发手册
**Windows 单 exe / 绿色便携 / MIT 开源版**

> 版本：v1.0　日期：2026-11-22
> 配套文档：《XDownload设计方案v2.md》　许可：MIT License（代码与文档）

---

## 1. 产品概述

### 1.1 产品定义

XDownload 是一款 Windows 平台的单文件（绿色免安装）多协议下载器：HTTP(S) 动态分段多线程下载（**FTP 规划中**，当前未实现，见 §1.2 注）、BT/磁力、Metalink 多源竞速，内置 WebUI 与 aria2 兼容 RPC，支持多语言（zh-CN/zh-TW/en/ko）、主题皮肤、在线升级，并可扩展至 Linux/Docker/Server 环境。

### 1.2 硬性指标（Definition of Done）

> **2026-12-13 修订（S1，LEAD 批准）**：原表"单 exe ≤20MB"与出货产物（33,912,320B / 32.34MiB）长期冲突、无人处置，等于没有指标。改为**分端指标表 + 当版实测列 + 可执行判据**；超限不再是"硬失败"，而是走「超限需说明」流程（见本节末）。

| 指标 | 目标值 | 当版实测（v1.4.19 / 2026-12-13） | 判据命令 |
|---|---|---|---|
| Windows 单 exe 体积 | ≤ 36 MB | 33,912,320B（32.34 MiB） | `Get-FileHash`/`Get-Item`，或 `scripts/perf-gate.ps1` |
| Android APK 体积 | ≤ 18 MB | 15,928,170B（15.19 MiB） | 同上（产物路径见 `BUILD-MANIFEST.md`） |
| HarmonyOS HAP 体积（网关壳） | ≤ 2 MB | 402,817B（0.38 MiB，不含本地引擎） | 同上 |
| HarmonyOS HAP 体积（R-007 直连版） | ≤ 60 MB（含 `libxdengine.so`+NAPI） | 未开工（spike 未跑） | 产物出现后按 `docs/直连下载-Go引擎嵌入OHOS-设计稿.md` §10 |
| `libxdengine.so` 体积 | ≤ 34 MB | 33,816,872B（32.25 MiB） | 同上 |
| 空闲内存 RSS（常驻口径：无任务、BT 引导完成后 30s） | ≤ 50 MB | **84.0 MB（FAIL）**；早期采样（RPC 就绪 +2s）25.8–81.4 MB 属瞬态，不作判据 | `scripts/perf-gate.ps1`（`PERF rss_resident_mb=`） |
| 启动到 RPC/Tray 可用 | ≤ 500 ms（**不放宽**；如需调整须 LEAD 裁定） | **1651 ms（FAIL）**，另两次实测 1341 / 2137 ms（含启动器开销） | `scripts/perf-gate.ps1`（`PERF ready=True startup_ms=`） |
| 断电丢失进度 | ≤ 5 秒 | 未实测（需掉电/强杀用例） | 待补脚本（见 §11 判据化） |
| 任务吞吐 | 单任务 ≥ 500 MB/min（千兆内网） | 未实测 | 待补 `scripts/thr-gate.ps1`（§11） |
| 支持系统 | **待裁定**：现行为 Win10 1809+ x64 / Win11 / Server 2016+；Win7 无实测与降级实现（代码内 `Win7` grep 0 命中），建议按 Win10+ 收敛 | — | 发布前在目标系统实跑一次并留截图 |
| 语言 | zh-CN、zh-TW、en、ko（可外挂扩展） | 四语言词条在 `internal/i18n/locales` | `internal/i18n` 单测 |
| 开源合规 | 全部依赖 MIT/Apache-2.0/BSD 兼容许可；MPL-2.0 允许引入（R-20261207 裁决 2026-12-07：文件级弱 copyleft，静态链接无整程序义务，不在 GPL/AGPL 禁令内，逐依赖登记 THIRD-PARTY-NOTICES 即可） | — | `go.mod` 依赖清单复核 |

**超限需说明（流程，不是硬失败）**：任一分端体积超过目标值时，发布前须在 `release-prep` 文档写一行「超限项 / 实测 / 原因 / 是否阻塞」；**只有"无说明"才阻塞发布**，有说明则由 LEAD 按版本内容判定。

### 1.3 技术栈总表（2026-12-13 按出货路径重写，S2）

> 修订原因：原表写 `Vue 3 + Vite + Pinia`、`Astro + Cloudflare Pages`，与仓库实际不符——`web/` 下**只有 `dist/`**（`app.js` 首行 `// XDownload WebUI — vanilla JS client over aria2-compatible JSON-RPC.`），无 `package.json`/`vite.config.*`/`.vue`；`website/` 无 `package.json`，为 18 个静态 html；新会话按原表会去找不存在的构建工程。

| 层 | 现状选型（以仓库为准） | 理由/备注 |
|---|---|---|
| 语言 | Go（实测 `go1.26.11`；手册下限 1.22+ 仍然有效） | 单二进制、goroutine 并发、交叉编译、主路径无 CGO |
| GUI / 窗口 | **Go 自绘窗口 + go-webview2**（出货脚本 `scripts/build-single-portable.ps1`，头注释明写"无 Tauri 壳"） | WebUI 复用；Win10/11 依赖 WebView2 运行时 |
| 非出货壳 | `desktop/src-tauri/`（Tauri 2，`Cargo.toml` 在库） | **不是出货路径**，不进发布物；改动前须先定去向（保留/删除），否则会被误当构建入口 |
| UI 前端 | **vanilla JS 单文件 bundle**：`web/dist/{index.html,app.js,app.css,locales}`；`internal/webui/dist` 是其 `go:embed` 副本，由 `build-single-portable.ps1:51-53` 每版复制 | 无 node 构建链；改 UI 直接改 `web/dist`，**不要找 vite 工程** |
| HTTP 客户端 | 标准库 net/http + 自研分段器 | 需要段级控制 |
| BT | anacrolix/torrent | MIT 兼容、纯 Go |
| 存储 | **JSON 快照**（`TaskRow`/`Segments` 序列化，`internal/core/persist`）；SQLite 仅在 `go.mod` 以 indirect 存在，**未落地**（§3.2 的 WAL/DDL 属目标态） | 是否切 SQLite 需先定基座（见核实表 C 类 H-21/H-46/H-50） |
| UPnP | 自实现（`internal/core/natp`） | NAT-PMP + UPnP |
| RPC | net/http + gorilla/websocket（`internal/rpc`） | aria2 JSON-RPC 兼容层 |
| 升级 | 自研 + ed25519（`internal/update`） | 差分 + 签名 |
| i18n | 自研 JSON loader（编译期 embed，`internal/i18n/locales`） | 无重依赖 |
| 官网 | **手写静态 HTML（18 页）+ 自有服务器 scp 部署**（`scripts/deploy-website.ps1`） | 无 Astro / 无 Cloudflare Pages（原表已过时） |
| API 后端 | Go（`cmd/XDownload-api`）+ 自有服务器 | 与引擎同语言；未使用 R2 |

---

## 2. 代码仓库结构

```
xdownload/
├─ cmd/
│  ├─ xdownload/          # 主程序入口 (main.go)
│  └─ xdctl/              # CLI 控制工具 (可选)
├─ internal/
│  ├─ core/
│  │  ├─ segmenter/       # 动态分段调度器 ★核心
│  │  ├─ multiuri/        # 多源竞速, EWMA 评分
│  │  ├─ bt/              # BT/磁力封装
│  │  ├─ persist/         # SQLite WAL 位图持久化
│  │  └─ scheduler/       # 全局任务队列/限速
│  ├─ rpc/                # aria2 兼容 JSON-RPC + WS
│  ├─ upnp/               # UPnP/NAT-PMP 端口映射
│  ├─ tracker/            # tracker 同步+健康度评分
│  ├─ sniffer/            # 视频直链嗅探
│  ├─ update/             # 在线升级(检查/差分/自替换)
│  ├─ i18n/               # 多语言引擎
│  ├─ ui/
│  │  ├─ tray/            # 系统托盘(平台抽象)
│  │  ├─ webview/         # WebView2 承载
│  │  └─ theme/           # 主题引擎(.xtheme)
│  ├─ platform/           # 平台抽象(win7/win10/server)
│  └─ config/             # 配置管理(三层: defaults/user/cli)
├─ web/                   # WebUI 前端
│  ├─ src/
│  │  ├─ locales/         # zh-CN.json zh-TW.json en.json ko.json
│  │  ├─ themes/          # 内置主题 CSS tokens
│  │  └─ components/
│  └─ dist/               # 构建产物 → go:embed
├─ locales/               # 客户端原生 i18n 资源(同结构)
├─ docs/                  # 协议规范/皮肤规范/API 文档
├─ website/               # 官网（手写静态 HTML，18 页；scp 部署）
│  ├─ {index,download,changelog,faq,docs,features,…}.html
│  ├─ assets/             # css/js/img（`assets/js/main.js` 内含 SOFTWARE_VERSION）
│  └─ versions/latest.json# OTA 清单（由 scripts/regen-ota.ps1 单一生成点产出）
├─ extension/             # Chromium 接管扩展 (Native Messaging)
├─ scripts/               # 构建/发布/翻译检查
├─ .github/workflows/     # CI: 构建+测试+发布+签名
├─ LICENSE                # MIT
└─ go.mod
```

---

## 3. 核心模块设计规范

### 3.1 动态分段调度器（internal/core/segmenter）

**职责**：单 HTTP(S) 任务的多连接分段下载（FTP 规划中），IDM 式自适应分割。

**数据结构**：

```go
type Segment struct {
    ID      int64
    Start   int64  // 文件偏移
    End     int64  // 含
    Done    int64  // 已收字节
    Conn    int    // 承载连接编号, -1=未分配
}

type Task struct {
    URIs       []URIStat   // 多源, 含 EWMA 速度评分
    Segments   []Segment
    MaxConns   int         // 自适应上限
    State      TaskState   // probing/running/merging/paused/error/done
    Resume     *ResumeMeta // ETag/Last-Modified/TotalSize 校验链
}
```

**调度循环（伪代码规范）**：

```
1. PROBE: 单连接 GET (Range: bytes=0-) 或 HEAD;
   记录 Accept-Ranges / ETag / Content-Length / 速度 s0
2. SPLIT: 若 Accept-Ranges=bytes 且 size > 8MB:
   初始 4 段, 每 tick(5s):
     - 若最慢段速度 < 全局均值×0.6 且段长 > minSeg(4MB): 二分最慢段
     - 若总速度 < 期望带宽×0.8 且 conns < MaxConns: 从尾部取空闲区分裂新段
     - MaxConns = min(32, ceil(estBandwidth / 2Mbps))
3. TAIL: 剩余 < 2×minSeg 时不再分裂, 各段自然收尾
4. FAIL: 段连接失败 → 指数退避 2s×2^n (封顶 300s, 总上限 20 次)
   重试换下一个 URI(按 EWMA 排序)
5. INTEGRITY: 若服务器给 Content-Length, 逐段落位图;
   任务结束可选强校验(用户配置)
```

**验收用例**：
- [ ] 8MB 以下文件不分割
- [ ] 不支持 Range 的服务器自动退化为单连接（`Accept-Ranges` 缺失）
- [ ] 中途拔网线 30s 后自愈续传，位图无丢失
- [ ] 服务器 502/503 时退避重试且不崩
- [ ] ETag 变化（源文件更新）时拒续并重下

### 3.2 持久化层（internal/core/persist）

> **2026-12-13 修订（C3 裁定，LEAD）**：**保持 JSON 快照，不引入 SQLite**，但加四条硬化。理由：①体积——exe 已 32.34 MiB（分端上限 36 MB），`modernc.org/sqlite` 约 +8~12 MB、`mattn/go-sqlite3` 需 cgo；②交叉编译——cgo 一开，Windows→Linux/ARM 链复杂化，而项目有 Linux/容器路线（H-09）；③场景——单用户桌面、任务数 10²~10³，瓶颈在下载引擎不在状态文件。

- 落盘形态：`<dataDir>/db/tasks.json`，**v2 envelope**：`{"schemaVersion":2,"rows":[...]}`（v1 裸数组仍可读，读入即标记迁移，下次 flush 落 v2）；
- 每 5s 统一节拍合并落盘（写放大治理 `R-20261129-010`），关键事件（终态/暂停/删除/关停）走 `Flush()`；
- 崩溃恢复：加载所有非 done 任务 → 校验 `ResumeMeta`（HEAD 比对 ETag/大小）→ 匹配按位图 resume，不匹配问用户；
- `.xd` sidecar（可选导出）：JSON 头 + base64 位图，跨机器迁移用（导出同样是原子写）。

**四条硬化（实现见 `internal/core/persist/snapshot.go`，回归见 `snapshot_test.go`）**：

| # | 要求 | 实现要点 | 判据 |
|---|---|---|---|
| 1 | **原子写** | 同目录 `CreateTemp` → `Write` → `f.Sync()` → `Close` → `Rename` 覆盖 → `fsync(dir)`（Windows 目录句柄打不开则跳过，rename 本身原子）；**禁止直接覆盖写** | `TestFlushWritesVersionedEnvelopeAtomically`（无残留 tmp、内容为 v2） |
| 2 | **schemaVersion** | v2 envelope 带 `schemaVersion`；低版本自动迁移并回写；**高版本拒绝启动**（`ErrSchemaTooNew`，提示"请升级 XDownload 后再启动"） | `TestSchemaTooNewRefusesOpen` / `TestLegacyArrayMigratesToVersioned` |
| 3 | **有界备份** | 覆盖前把**可解析**的主文件推进 `tasks.json.bak1`（旧备份顺延），最多 3 份；主文件损坏时按 `主→bak1→bak2→bak3` 回退首个可解析快照 | `TestCorruptPrimaryFallsBackToBackup` / `TestBackupsBounded` |
| 4 | **决策点入条款** | 见下 | 本条即条款 |

**决策点（4）**：若出现以下任一情况，**再评估切换 SQLite**（届时按 v2→v3 迁移，仍走 `schemaVersion` 机制）：
① 需要多实例/多进程共享同一份任务状态（当前单实例互斥）；② 单机任务数 >10^4 或状态文件 >10 MB（实测当前规模：任务数百条时文件 <1 MB）；③ 需要跨任务的复杂查询/统计（当前为全量加载）。

**未来若切 SQLite 的目标表结构**（现行 JSON 的 `TaskRow` 已按此 shape 定义，切换不影响调用方）：

```sql
CREATE TABLE task (
  id TEXT PRIMARY KEY,          -- uuid
  uris TEXT,                    -- json array
  state TEXT, dir TEXT, out TEXT,
  total INTEGER, done INTEGER,
  etag TEXT, last_modified TEXT,
  created_at INTEGER, updated_at INTEGER
);
CREATE TABLE segment (
  task_id TEXT, seg_id INTEGER,
  start INTEGER, end INTEGER, done INTEGER,
  PRIMARY KEY(task_id, seg_id)
);
```

### 3.3 BT 子系统（internal/core/bt）

- 包装 anacrolix/torrent.Client，配置映射见 §5.4；
- Tracker 同步：多 CDN 源 `allSettled` 合并去重（上限 6144 字符）→ 存 SQLite；
- Tracker 健康度：每 tracker 记录 `宣告成功率/平均建联延迟`，每周评分，连续 3 次失败移除；
- 磁力：`bt-load-saved-metadata` 等价逻辑（元数据落盘）；
- 端口：UPnP 映射 listen 21301 / dht 26701（沿用成熟值，可改）。

### 3.4 aria2 兼容 RPC（internal/rpc）

- 端口默认 16800，`--rpc-listen-port` 可改；默认只绑 127.0.0.1；
- 鉴权：随机 token（首次启动生成，存配置），Header `Authorization: Bearer` + 兼容 aria2 的 `?token=` 参数；
- 实现 `addUri / remove / pause / unpause / tellStatus / tellActive / tellWaiting / tellStopped / getGlobalStat / changeGlobalOption / changeUri / shutdown` 方法子集；
- 兼容动机：AriaNg、Motrix 浏览器扩展等现成前端可直接接管本程序。

### 3.5 在线升级（internal/update）

流程状态机：`idle → checking → available → downloading → verified → ready → applied`

- 检查：24h 周期 + 手动；请求参数含 channel/arch/ver/lang；
- 下载：升级包走自家分段引擎；
- 校验：SHA-256 → Ed25519 签名（公钥 `internal/update/pubkey.go` 硬编码）；
- 应用：pause 全任务 → 写 `%LOCALAPPDATA%\xdownload\update\new.exe` → 提示重启；
- 自替换（Windows）：
  1. 旧 exe → `xdownload.old`（此时文件可覆盖）
  2. new.exe → 原 exe 路径
  3. 启动新 exe → 新版首启删除 `.old`
  4. 任一步失败：恢复 `.old` 回滚
- `min_supported` 低于当前版本 → 强制升级模式（只显示升级界面）。

### 3.6 i18n（internal/i18n + web/src/locales）

- 编译期：`go:embed locales/*.json`；运行期合并 `locales/` 外挂目录；
- API：`i18n.T("task.new_download")`；WebUI 用同一 JSON 文件；
- 切换即时生效：前端 reactive store + 托盘菜单重建；
- 回退链：请求语言 → 语言族（ko→en）→ en；
- CI 校验：`scripts/i18n-check.js` 对比 en.json 键集，漏译/多余键/坏占位符即失败。

### 3.7 主题引擎（internal/ui/theme + web）

- 内置主题 = WebUI 里的 CSS 自定义属性组：

```css
:root[data-theme=dark] {
  --xd-primary: #4f8cff; --xd-accent: #22c55e;
  --xd-bg: #0f1115; --xd-radius: 8px; --xd-density: 1;
}
```

- `.xtheme` 包规范（权威文本 `docs/xtheme-spec.md`，实现 `internal/ui/xtheme`）：

```
theme.json    { schemaVersion:1, id, name{zh-CN,zh-TW,en,ko}, author,
                version, minAppVersion, tokens{--xd-*}, assets:[*.png|jpg|webp] }
assets/       仅 png/jpg/webp，单文件 ≤2MB、总数 ≤20
```

- 安装：RPC `xdownload.installTheme(zipPath, {force})` → 解包到临时目录 → 全量校验
  （token 白名单 = `web/dist/app.css` 的 `:root` 区 13 键、值仅 `#rgb/#rrggbb/rgb()/rgba()/var()`、
  禁 `..`/绝对路径/符号链接、`minAppVersion` 门槛）→ 原子移动到 `<dataDir>/themes/<id>/`；
  卸载 `xdownload.removeTheme(id)`。
- 安全：包内脚本/二进制**不执行、不落盘**（忽略并告警）；`override.css` 由 tokens 生成，
  皮肤包不得自带任意 CSS（杜绝 `<script>`、`@import`、`url(http` 注入面）。

---

## 4. 官网与更新 API（website/）

### 4.1 静态站

> 2026-12-13 修订（过时词清扫）：原写"Astro + Content Collections / Cloudflare Pages + wrangler"，与仓库不符——`website/` 无 `package.json`、无构建链，是 18 页手写静态 HTML，经 `scripts/deploy-website.ps1` 用 scp 推到自有服务器；`assets/js/main.js` 内维护 `SOFTWARE_VERSION`/`SITE_VERSION`。

- 页面：首页（特性 + 对比 IDM/FDM/Motrix 表）、download（含 SHA-256 展示）、changelog（由版本清单渲染）、faq、docs（含 RPC、xtheme 规范）、themes 市场等，共 18 页；
- 多语言：同一 HTML 内按四语言词条切换（无独立 `/zh/`、`/tw/` 路由目录）；
- 部署：`scripts/deploy-website.ps1`（scp 到自有服务器，含版本一致性检查与 OTA 清单上传）；
- 更新 API：见 §4.2（Go 服务 `cmd/XDownload-api`，非 Pages Functions）。

### 4.2 更新 API（Go 服务 `cmd/XDownload-api`）

> 2026-12-13 修订：原写"Pages Functions + R2 回源"，实际由 Go 服务 `xdownload-api`（systemd）在 `127.0.0.1:8455` 提供，nginx 把 `api.xdownload.cn/v1/*` 反代过来；下载走服务器 `releases/` 目录。

```
GET /v1/update/check?channel=&arch=&os=&ver=&lang=
  200 → 升级描述(见设计方案第三节协议)
  304 → 无更新
GET /v1/update/download/{version}/{filename}
  → 服务端 releases/ 目录直出, 附 Content-Length 供分段
GET /v1/trackers/all
  → 服务端聚合的 tracker 列表(客户端兜底源)
POST /v1/telemetry (opt-in only)
  → { ver, os, arch, task_count_sum } 匿名计数
```

**版本发布流程**（scripts/release.sh）：
1. CI 跑测试 → 交叉编译 `windows-x64 / windows-arm64 / linux-x64 / windows-x64-win7`
2. 生成 SHA-256 → 私钥签名（签名机离线，仅发布官触发）
3. 上传 R2 → 更新 `latest.json`（原子写）→ 官网 changelog 自动生成
4. 冒烟：脚本从官网 API 走完整 检查→下载→验签→自替换 链路

---

## 5. 配置规范（internal/config）

### 5.1 配置文件位置

| 模式 | 位置 |
|---|---|
| 默认 | `%APPDATA%\xdownload\` |
| 便携 | exe 同目录 `config/`（存在 `portable.flag` 时） |
| 服务 | `C:\ProgramData\xdownload\` |

### 5.2 默认参数表

```json
{
  "download": { "max_concurrent": 5, "max_conns_per_task": 32, "min_split_size_mb": 4,
                "max_tries": 20, "retry_backoff_max_sec": 300, "persist_interval_sec": 5 },
  "bt":       { "listen_port": 21301, "dht_port": 26701, "enable_dht": true,
                "enable_lpd": true, "enable_pex": true, "upnp": true,
                "seed_ratio": 1.0, "seed_time_min": 60, "tracker_sync_hours": 12 },
  "rpc":      { "listen": "127.0.0.1", "port": 16800, "token_auth": true },
  "ui":       { "language": "auto", "theme": "follow-system", "tray_speedometer": true },
  "update":   { "channel": "stable", "auto_check": true, "auto_download": false },
  "net":      { "proxy": "", "proxy_backup": "", "verify_tls": true }
}
```

### 5.3 命令行接口

```
xdownload.exe                    # 启动 GUI
xdownload.exe --headless         # 无 UI 服务模式
xdownload.exe --add <url>        # 添加任务(单实例唤醒)
xdownload.exe --dir <path>       # 指定下载目录
xdownload.exe --portable         # 便携模式
xdownload.exe service install|uninstall   # Windows 服务
xdownload.exe --rpc-port N --config <file>
```

### 5.4 与 Motrix/aria2 默认值对照

| 参数 | Motrix/aria2 | XDownload | 说明 |
|---|---|---|---|
| split | 64 固定 | 动态 4→32 | §3.1 |
| min-split-size | 1M | 4M | 减请求数 |
| max-tries | 0 无限 | 20 + 指数退避 | 防封 |
| check-certificate | false | true（任务级豁免） | 安全 |
| 断点落盘 | 10s | 5s | 更小损失 |
| rpc-secret | 随机 | token + Origin 校验 | 防网页打 RPC |

---

## 6. 平台兼容层（internal/platform）

```go
type Platform interface {
    NewTray(cfg TrayConfig) (Tray, error)
    Notify(title, body string) error
    SetAutoLaunch(enable bool) error
    SingleInstance() (Lock, error)
    PortMapper() upnp.Mapper
}
// 实现: platform_windows.go (win7 分支 + win10 分支, build tag)
//       platform_server.go (--headless 零 GUI)
//       platform_linux.go (交叉编译, 后期)
```

- Win7：无 WebView2 → 降级为纯 Tray + 自动打开默认浏览器访问 WebUI；
- arm64：纯 Go 无 CGO，`GOARCH=arm64` 直接产出；
- 服务模式：`golang.org/x/sys/windows/svc` 注册，日志写 EventLog。

---

## 7. WebUI 设计规范（web/）

- 页面：任务列表（active/waiting/stopped 三栏）、新建任务（URL/磁力/种子/多 URI）、设置（下载/BT/网络/界面/升级）、关于；
- 组件约束：移动端可用（局域网手机管理场景）、键盘可达、i18n 全覆盖、主题 token 全引用；
- 实时：WebSocket 订阅任务进度（推送节流 500ms）；
- 构建产物 `dist/` 经 `go:embed` 进 exe，另支持 `--webui-dir` 外挂调试。

## 8. 浏览器接管扩展（extension/）

- Chromium MV3 扩展：拦截下载 → Native Messaging 发给本机 exe（`xdownload.exe --add`）；
> 2026-12-14 LEAD 裁定：本节 Firefox 扩展条款已删除（H-106 删条款），不再纳入版本规划
- Firefox 版本复用同一 Native Host 清单脚本；
- 嗅探：监听 media 请求（video/audio mime + 大小阈值）→ 悬浮"用 XDownload 下载"。

---

## 9. 构建与发布

### 9.1 本地构建

> 2026-12-13 修订（过时词清扫）：原写 `Node 20+ / pnpm --filter web build / go generate`，仓库无前端工程、无 go generate 目标。现行出货构建只有一条路径：

```
# 依赖：Go 1.22+（实测 go1.26.11）、PowerShell 7/5.1；不需要 Node/pnpm
pwsh scripts/build-single-portable.ps1 -Version 1.4.19
#   1/5 复制 web\dist → internal\webui\dist（缓存戳）
#   2/5 go build ./... 校验
#   3-5/5 go build -trimpath -ldflags "-s -w -X main.version=<ver>" -o dist\v<ver>\XDownload-<ver>-portable.exe ./cmd/XDownload
#         （同一脚本产出 xdownload-api.exe）
```

### 9.2 CI/CD（现状：无 CI，手工发布）

> 2026-12-13 修订：原写 `.github/workflows/ci.yml`/`release.yml` 与"R2 上传 → Pages 部署"，仓库内**无任何 workflow**（核实表 H-31/H-110，E 类待补）。现行发布为**人工单实例执行** `scripts/release.ps1`（9 步：冒烟 → 证据门禁 → 归档 → 官网部署 → 发布后复验 → 双仓 Release → 池回写），带 `EVIDENCE=OK`/`BASELINE-OK` 机读标记。
>
> 规划（未落地）：`ci.yml` = lint + 单测 + i18n 检查；`release.yml` = tag → 编译 → 冒烟 → 签名 → 服务器产物上传 → 双仓 Release。落地前不得在文档中当作既有能力。

### 9.3 测试策略

| 层 | 工具 | 重点 |
|---|---|---|
| 单元 | go test | 分段分割数学、位图序列化、EWMA 评分 |
| 集成 | httptest 本地慢速服务器 | Range/ETag/503/断线重试矩阵 |
| 断点 | kill -9 注入 | 任意时刻杀进程 → 位图完整 |
| BT | 本地种子盒 | 磁力→元数据→下载→校验 |
| 升级 | 双版本互更 | 自替换成功/回滚/强制升级线 |
| UI | Playwright | WebUI 四语言 × 主题冒烟 |

---

## 10. 开源合规（MIT）

- `LICENSE`：MIT，版权人 XDownload Contributors；
- 依赖审计:`python tools/gen-notices.py` 生成 `THIRD-PARTY-NOTICES`(PKG-ONLY-20261208 替代 go-licenses,构建闭包 89 模块口径,UTF-8 强制/精确模块匹配/幂等自检),禁 GPL/AGPL 依赖(anacrolix/torrent 为 MIT ✅);
- 官网/文档同样 MIT；皮肤市场声明第三方皮肤各自许可；
- 商标：名称/logo 可另加商标声明（MIT 不含商标授权），`docs/TRADEMARK.md` 说明。

## 11. 里程碑与验收（对照设计方案 §九）

| 里程碑 | 交付物 | 验收标准 | 判据命令 | 期望输出（机读标记） |
|---|---|---|---|---|
| M1 | 分段器+续传+WebUI 骨架 | DoD 表前 5 项达标 | `pwsh scripts/perf-gate.ps1 -Version <ver>`；`go test ./internal/core/...` | `PERF-GATE=PASS`（含 `PERF size_exe_mb=`／`size_apk_mb=`／`size_hap_mb=`／`size_so_mb=`／`ready=`／`rss_resident_mb=` 行）；`ok  internal/core/...` 全绿且 exit 0 |
| M2 | BT + aria2 RPC + 扩展 | AriaNg 实测可接管 | `go test ./internal/rpc/... ./internal/core/bt/...`；`pwsh scripts/xd-tools-json-e2e.ps1`；AriaNg 实机接管 待补 `scripts/aria2-takeover-check.ps1` | `ok  internal/rpc`、`ok  internal/core/bt`；`xd-tools --format json e2e PASS (7/7 组)` 且 exit 0；待补项须出 `TAKEOVER=PASS`（附 AriaNg 页面截图 + `getGlobalStat` 响应原文） |
| M3 | 四语言 + 皮肤 + 官网更新 API | i18n CI 全绿；xtheme 安装冒烟通过 | `node scripts/i18n-check.js`；`pwsh scripts/check-android-locale-sync.ps1`；`pwsh scripts/check-version-sync.ps1 -Version <ver>`；xtheme 安装冒烟 待补 `scripts/xtheme-smoke.ps1` | `i18n check OK`（exit 0）；`LOCALE-SYNC=PASS`；`check-version-sync` exit 0（四线一致）；待补项须出 `XTHEME-SMOKE=PASS` |
| M4 | 在线升级 + Win7/Server/arm64 | 双版本自替换+回滚用例通过 | `pwsh scripts/release-evidence.ps1 -Version <ver>`；双版本自替换/回滚 待补 `scripts/upgrade-selfreplace-e2e.ps1` | `EVIDENCE=OK`（附 `BASELINE-OK=n / NOT-BASELINE=m / rebuilt-after-release=k` 计数行）；待补项须出 `SELFREPLACE=PASS`（含回滚分支留痕） |
| M5 | 嗅探 + tracker 评分 + 1.0 发布 | 官网完整发布演练一次 | `pwsh scripts/release-evidence.ps1 -Version <ver>`；`pwsh scripts/verify-site-release.ps1 -Version <ver> -SiteVersion <sv> -Phase Remote`；嗅探/tracker 评分 待补 `scripts/sniff-tracker-gate.ps1` | `EVIDENCE=OK`；官网线上门禁 exit 0（`scripts/release-log.md` 追加 PASS 行）；待补项须出 `SNIFF-TRACKER=PASS` |

> 2026-12-13 新增（S3/S4，LEAD 批准）：§11 补「判据命令 / 期望输出」两列，**原 5 行与里程碑编号不动**；写「待补 <脚本名>」者表示仓库内暂无该脚本，不得代填命令、不得据此声称已验收。

---

*本手册与《XDownload设计方案v2.md》共同构成开发基线；实现与手册冲突时，先改手册评审，再改代码。*
- 2026-11-28 v1.1.3 发布：R-20261128-002/003/006/009/010（BT 保存目录按任务目录分流、BT 任务删除连带清数据、已用时长冻结 elapsed 全链路、设置页桌面/快捷启动栏快捷方式、检查更新文案修复）；OTA 链路打通（latest.json 去 BOM 后 /v1/update/check 正常返回 v1.1.3，下载直链 206 验证通过）。
- 2026-11-28 v1.1.4/v1.1.5 发布：R-20261128-011（快捷启动栏→固定到任务栏，动词本地化匹配+Quick Launch 回退）/R-20261128-012（检查更新去弹窗化：升级页内提示 + 顶部升级横幅，参照 EasySSH updateBanner）/R-20261128-013（历史终态任务时长冻结：无 finished_at 用 UpdatedAt）；OTA v1.1.4→v1.1.5 全链路验证通过。
- 2026-11-28 v1.1.6 发布：R-20261128-014（任务列表底部平均/汇总统计行，≥2 任务自动显示）；发布基建：新增 archive-release.ps1 自动归档（软件端\vX\产物，已补 v1.1.3-1.1.6）、SHA256SUMS 去重重算修复。
- 2026-11-28 v1.1.7/v1.1.8 发布：R-20261128-015（平均/汇总行底色区分：浅 #eef2ff / 深品牌蓝弱高亮 + 顶部分隔线 + 加粗）/R-20261128-016（任务行悬停变色 var(--hover)，聚合行不受影响）。
- 2026-11-29 v1.1.9 发布：R-20261128-017（OTA 升级检测永远『无更新』根因修复：服务器 latest.json 去掉字符串型 notes 字段（旧客户端 Manifest.Notes map[string]string 解码失败静默 false），客户端 Notes 改 json.RawMessage 宽容解析；≤v1.1.8 老客户端经服务器侧修复实测恢复检测）。发布基建：release.ps1 编辑后必须补 UTF-8 BOM（工具链多次洗掉）。
- 2026-12-02 v1.2.10 发布：R-20261202-003（任务栏图标空白修复：applyWindowIcon 的 LoadImage 误传 HRSRC+IMAGE_BITMAP 且窗口类 HIcon/HIconSm=0，任务栏/Alt-Tab 无品牌图标；改 MAKEINTRESOURCE+IMAGE_ICON 加载、WM_SETICON 三路齐发、类注册带图标双兜底，v1.2.9 A/B 实测复现→修复对照通过）；官网同步 v1.3.3（下载卡片/历史表/changelog/缓存戳），OTA check + 下载直链线上门禁 PASS，GitHub/Gitee Release 完成。
- 2026-12-02 v1.3.0 发布：R-20261202-004（任务详情连接面板：segmenter WithConnHub 每秒连接快照 + httptrace 真实对端 IP + BT PeerSnapshot 统一 ConnInfo + 0-100 健康度评估五级徽章 + 详情面板 2s 轮询；真机 HTTP/BT 双路 e2e 通过）+ R-20261129-026 关闭（P 盘干净环境实测现行架构完整启动，确认已解决）+ R-20261202-002 跟随制对齐（三端配置 1.3.0/1030000）。附带根治：BT peer 速率 NaN 致 RPC 响应 200 空体（SanitizeFloat 消毒），RPC dispatch panic/Encode 错误落盘 xdownload.log（LogfPanic）。官网同步 v1.3.4，OTA/双平台 Release 全门禁 PASS。

---

## 12. 签名密钥体系（2026-12-04 轮换已完成，存档）

> 轮换过渡已于 v1.3.2→v1.3.4 完成：v1.3.2 用留档旧钥签包（存量无感升级），v1.3.3/v1.3.4 起默认新钥签包。
> **2026-12-13 更正（安全相关）**：`3b7bc753` 已于 2026-12-08 因泄漏列入作废清单；**现行注入 = `7bcfa9d8`**（`scripts/keys/public.key` 实测 `7bcfa9d841c04197e11a54ad0749ec103992cc610b142d77a5992a2ad31b98c8`）。历史轮换记录见 `docs/release/密钥轮换过渡-ROLLOUT-20261204.md`，换钥处置见 `docs/泄漏核验与换钥实施计划-20261208.md`。

### 12.1 密钥身份表（2026-12-13 更新）

| 公钥（前缀） | 身份 | 配对私钥 | 状态 |
|---|---|---|---|
| `7bcfa9d8` | **当前包签名公钥**（2026-12-08 起） | `secrets/keys/private.key` | 默认（构建读 `scripts/keys/public.key` 注入） |
| `3b7bc753` | v1.3.3–v1.4.x 早期包签名公钥（**已泄漏→作废**） | —（已撤销） | **作废，勿再用于新包**；仅用于解释历史签名 |
| `ce60c03c` | v1.3.1 客户端包公钥（历史） | `secrets/keys/private.key.retired-20261204` | 留档勿删（v1.3.1 历史签名解释） |
| `52b86516` | beta-archive 一代（历史） | `secrets/keys/beta-archive-20261127/private.key` | deploy 脚本旧硬编码已修正 |
| `7543b50b` | OTA 清单签名公钥（独立体系） | `secrets/keys/manifest-ed25519.private.key` | 独立未轮换，健康 |

### 12.2 发布须知（长期有效）

1. 包签名默认 `secrets/keys/private.key`；**未来再换钥时**参考 ROLLOUT §3 排查方法论 + overlap 过渡（新旧钥各签一期）；
2. `verify-site-release.ps1` 的 **`-PrevAppVersion` 默认值随版本滚动**（当前 `1.3.4`，v1.3.5 发布时改 `1.3.5 前一版`）；
3. **中文 PowerShell 脚本编辑后必须补 UTF-8 BOM**（PS 5.1 按 GBK 误解码必 ParserError；本轮 4+ 次踩坑）；
4. 官网空清单（已是最新版）在客户端先于验签返回（91209aa），勿再改回"先验签"。

### 12.3 遗留观察项

- segmenter 17s monitor tick 空洞（mu 长期被占，嫌疑写盘+杀软扫描交互；P2 观察项，冒烟日志留痕）。
---

**2026-12-04 编年**：
- 2026-12-04 v1.3.2 发布：**GeZi 对照改进批次**（×8 工作窃取切片 + worker 池解耦 + 并发爬山器 + 慢连接防风暴三件套 + 写合并器/内存背压 + 写盘失败终局分类 + 升级验签 fail-closed + min_supported 强制升级线，对照档案 docs/GeZi改进参考清单.md）；**密钥轮换过渡发布**（v1.3.2 包用留档旧钥签、客户端烧新公钥，§12）；真机冒烟抓 3 引擎缺陷并修复（×8 后起步顶格 32 连接 / 扩容绕过爬山器 / connHub 幽灵槽位）；升级下载器空清单误报修复（91209aa）。官网同步 v1.3.6，OTA check + 线上 sig 验签 + 双平台 Release 全门禁 PASS。

**2026-12-05 编年**：
- 2026-12-05 v1.4.0 发布：**Ghost Downloader 3 对照融合批次**（GD 系列 9 条，对照档案 docs/GhostDownloader改进参考清单.md，GPL 合规隔离零代码移植）：CLI 命令行族（ghd 对标 add/tasks/wait/probe 等 + 纯 gid 脚本行）/ 浏览器 TLS 指纹（utls，internal/core/tlsfp，默认 go 零变化）/ M3U8-HLS 引擎（internal/core/hls 纯 Go：AES-128+EXT-X-MAP+直播上限 30min+file:// 本地清单）/ GitHub·HF 镜像加速（internal/core/accel 域命中测速注入）/ 同名冲突三策略（xd-conflict + -32001 file-exists 契约）/ 分段进度条 / 校验粘贴对比（taskStatus 暴露 sha256）/ 更新日志 Markdown / 文件关联双击接管（--add RPC 转发主实例）。**内测实测拦截 6 缺陷全部修复**（报告 docs/release/内测测试报告-GD批次-20261205.md）：prepareAdd 空out误判目录[高危]、全局ask两级断裂、TLS配置注入时序（sched client 固化，新增 SetNetClient 热更）、aria2 token 形态参数污染（读方法未剥 token: 前缀）、taskStatus 缺 sha256 源、--add 不转发主实例[高危]；+config BOM 容错。OTA 链三重修复（R-20261203-002）随版生效。多模型并行开发（GLM-5.4×1 + Flash×5 worker + 官网/重派 2）。官网同步 v1.5.0，OTA check + 下载直链 206 + 线上门禁 + GitHub(470451145)/Gitee(1412681) Release 全门禁 PASS。发布补产：zip/src.tar.gz（v1.3.10 同口径，源码包脱敏排除 secrets/reqpool/graft）。观察项：changeGlobalOption 限速键未生效（键映射待核）、--add 转发仍初始化 sched（P3）。

---

## 13. 四端交付与验收（2026-12-13 新增，S3）

> 2026-12-13 新增（S3/S4，LEAD 批准）：本章把散落在《XDownload手机版 UI 设计方案》《直连下载-Go引擎嵌入OHOS-设计稿》§10 与各发布脚本里的判据**收敛成一张表**，作为「某端是否可以交付」的唯一口径；判据命令一律取自仓库内已有脚本，未落地者标 `待补 <脚本名>`。

| 端 | 交付物（路径占位 + 版本） | 判据命令 | 期望输出（机读标记） | 证据落盘路径 | 当前状态 |
|---|---|---|---|---|---|
| **Windows**（单 exe 绿色版） | `dist\v<ver>\XDownload-<ver>-portable.exe` + `.sig` + `latest.json` + `SHA256SUMS.txt` + `xdownload-api.exe`；归档位 `软件端\v<ver>\` | ① `pwsh scripts/perf-gate.ps1 -Version <ver>`（本机需 -AllowRunOnThisMachine；默认 UNVERIFIED）；② `pwsh scripts/smoke-gate.ps1 -Version <ver>`（本机需 -AllowRunOnThisMachine；默认 UNVERIFIED）；③ `pwsh scripts/release-evidence.ps1 -Version <ver>`；④ `pwsh scripts/r006-token-e2e.ps1`（本机需 -AllowRunOnThisMachine；默认 UNVERIFIED）；⑤ `pwsh scripts/xd-tools-json-e2e.ps1`（本机需 -AllowRunOnThisMachine；默认 UNVERIFIED）；⑥ `go test ./...` | ① `PERF-GATE=PASS`（附 `PERF size_exe_mb=`／`PERF ready=True startup_ms=`／`PERF rss_resident_mb=` 三行）；② `SMOKE-RESULT=PASS`；③ `EVIDENCE=OK`（附 `BASELINE-OK=n` 计数行）；④ `R006-E2E=PASS`；⑤ `xd-tools --format json e2e PASS (7/7 组)` 且 exit 0；⑥ 全部 `ok` 且 exit 0 | `dist\v<ver>\`（产物 + `SHA256SUMS.txt`）、`scripts\release-log.md`、`releases\`、`docs\release-prep-v<ver>.md` | v1.4.19 已发布；体积/冒烟/证据链齐；但 §1.2 记 `RSS 84.0MB > 50`、`startup 1651ms > 500` 两项 **FAIL**——按「超限需说明」流程处置，不得隐藏 |
| **Android**（壳 + 引擎 so） | `android-shell\app\build\outputs\apk\debug\app-debug.apk`（当版 15,928,170B）与 `android-shell\app\src\main\jniLibs\arm64-v8a\libxdengine.so`（当版 33,816,872B） | ① `pwsh scripts/perf-gate.ps1 -Version <ver>`（本机需 -AllowRunOnThisMachine；默认 UNVERIFIED，但 size_apk/size_so 静态段照常输出）；② `pwsh android-shell\build-engine.ps1 -StampCheckOnly`；③ `pwsh scripts/check-android-locale-sync.ps1`；④ 真机冒烟（install → am start → 前台包名断言 → 截图 → logcat）待补 `scripts/android-smoke.ps1` | ① `PERF size_apk_mb=` 且 `APK=PASS`、`PERF size_so_mb=` 且 `SO=PASS`；② `SO-STAMP=OK ver=<ver>`；③ `LOCALE-SYNC=PASS`；④ 待补脚本须出 `ANDROID-SMOKE=PASS`（含 `cn.xdownload.mobile` 前台断言与 logcat 原文） | `android-shell\verify\*.png`、`BUILD-MANIFEST.md`（sha256/size/mtime 出生证明）、`scripts\release-log.md`、`docs\release-prep-v<ver>.md` | 体积 PASS（15.19 MB ≤18、32.25 MB ≤34）；`SO-STAMP=OK ver=1.4.19`、`LOCALE-SYNC=PASS`、`i18n check OK`（2026-12-13 12:25 实跑）；真机冒烟 **UNVERIFIED（脚本待补 + 无设备）** |
| **HarmonyOS（网关壳）** | `harmony\entry\build\default\outputs\default\entry-default-signed.hap`（当版 402,817B，不含本地引擎） | ① `pwsh scripts/perf-gate.ps1 -Version <ver>`（本机需 -AllowRunOnThisMachine；默认 UNVERIFIED，但 size_hap 静态段照常输出）；② `pwsh scripts/harmony-card-fixture-check.ps1 -Dump <dump.json> -Expect gateway`；③ 签名与包内 `libs/arm64-v8a` 清单校验 待补 `scripts/hap-verify.ps1` | ① `PERF size_hap_mb=` 且 `HAP=PASS`；② `FIXTURE-CHECK=OK`；③ 待补脚本须出 `HAP-VERIFY=OK`（签名证书链 + 包内 so 清单） | `harmony\verify\*.jpeg`、`docs\真机旋转验收清单-HarmonyOS.md`、`docs\真机窗口SOP-CHB.md`、`scripts\release-log.md` | 体积 PASS（0.38 MB ≤2）；②③ 及真机项 **UNVERIFIED（CH-B 已关闭、按令禁止 adb/hdc；脚本待补）** |
| **HarmonyOS（R-007 直连版）** | 目标产物：含 `libs/arm64-v8a/libxdengine.so` + NAPI 绑定的同款 HAP（≤60 MB）；**尚未开工** | ① 体积与包内清单 待补 `scripts/r007-direct-check.ps1`；② `readelf` NEEDED/UNDEF 表 + NAPI 符号导出（设计稿 §10）待补同脚本 `-Elf` 分支 | ① `R007-DIRECT=OK`（附 `hap_mb=` 与 `libs/arm64-v8a` 清单）；② `R007-ELF=OK`（NEEDED 仅 OHOS 系统库、NAPI 导出齐全） | `docs\直连下载-Go引擎嵌入OHOS-设计稿.md` §10/§11、`docs\直连下载-排期.md`、`BUILD-MANIFEST.md` | **UNVERIFIED（spike 未跑；M1 3d 未起）**——按 M1/M2/M3/M4 排期推进，不得以「设计稿已实测」代替产物证据 |
| **官网与 OTA** | `website\versions\latest.json` + `website\version.txt` + 线上 `https://xdownload.cn/versions/latest.json`（随 <ver> 发布） | ① `pwsh scripts/verify-site-release.ps1 -Version <ver> -SiteVersion <sv> -Phase Remote`；② `pwsh scripts/release-evidence.ps1 -Version <ver>` 的 `[OTA 一致性]` 段；③ `pwsh scripts/regen-ota.ps1 -Version <ver>`（清单签名，失败即 throw） | ① exit 0 且 `scripts\release-log.md` 追加「官网门禁(Remote) PASS」行；② `EVIDENCE=OK` 且 OTA 段 `version`／`full.sha256`／`full.size` 三线一致；③ 无 throw（清单验签通过、`mfSig` 长度 128） | `scripts\release-log.md`、`docs\官网更新历史记录.md`、`website\versions\latest.json`、`dist\v<ver>\latest.json` | v1.4.19 已上线；**本次文档任务未复跑线上门禁**——按 7b/9 纪律，正式发版时必须以 `EVIDENCE=OK` 复验一次 |

> **红线引用（LB 2026-12-13 21:41）**：**禁止在本机运行被测产品的 Windows 端可执行文件**（`XDownload*.exe` / `xd-tools.exe` / 任何 build 出的 exe）做测试；不禁止单测、构建、静态检查、哈希与线上 HTTP 回读。上表判据中所有"会起 exe"的脚本（`perf-gate.ps1`、`smoke-gate.ps1`、`r006-token-e2e.ps1`、`xd-tools-json-e2e.ps1`、`aria2-takeover-check.ps1`、`thr-gate.ps1`、`probe-ftp.ps1`、`test-evidence-gate.ps1`、`test-ota-loop.ps1`、`test-release-guards.ps1`）已统一加**默认拒绝**本机闸：不带 `-AllowRunOnThisMachine` 时只跑静态段并输出 `<标记>=UNVERIFIED(本机禁跑Windows端)`、**退出码 0**（"待环境"，与 PASS 可区分）；静/动态清单与替代判据见 `docs\本机运行红线与替代判据.md`。**因此本表任何 PASS/FAIL 均不得在本机取证**——须在 CH-D（Win Server 2016 `192.168.200.26`，走审批）或 LB 明确授权的环境跑，或改走单测/静态校验/线上回读。

**发布闸门唯一口径**：四端证据齐 **且** `EVIDENCE=OK` 才可发版（与 `scripts/release.ps1` 3b/9、7b/9 同一判据，`-SkipEvidenceGate` 属应急口子且必须带 `-SkipEvidenceReason`）；**单端缺证据 → 该端在交付清单标 `UNVERIFIED` 并单列一行**（写阻塞原因：`脚本待补` 或 `无设备`），不得折进 PASS 计数；判据已跑出失败值者一律记 `FAIL` 并进缺陷清单，不得改写成 `UNVERIFIED`。

- **分母口径**：以「端的判据项」计，**不以文件数计**——Windows 6 项、Android 4 项、鸿蒙网关壳 3 项、R-007 直连 2 项、官网与 OTA 3 项，合计 18 项；同一脚本覆盖多端时按端分别计项（如 `perf-gate.ps1` 在 Windows/Android/网关壳各计 1～2 项），不得因「一个脚本跑过」就把四端都算通过。
- **`UNVERIFIED` 不等于 FAIL 的适用边界**：仅限「判据脚本未落地（表中标 `待补`）」或「判据依赖真机通道而通道未开」两种情形；`UNVERIFIED` 既不是 PASS 也不是 FAIL，须单列并写阻塞原因；一旦判据可执行并给出数值，只有 PASS 或 FAIL，没有中间态。
- **真机判据必须给 dump／hilog 原文**：截图只算线索、不算验收——须附 `dump` JSON 或 `hilog`/`logcat` 片段**原文**（含前台包名断言与关键行），并给出复算命令与文件路径；「进程活着 + 日志干净 + 画面静止」是已知的假通过形态（AGENTS「测试中截图自检」实证）。
- **`待补` 与标记串纪律**：标 `待补 <脚本名>` 的位置仓库内**暂无脚本**，不得代填命令或声称已验收；脚本落地后本章表格须同步替换为真实命令与标记串；判据一律**只认 stdout 标记串 + 退出码**（`SMOKE-RESULT`／`EVIDENCE` 等走 `Write-Output`，`Write-Host` 的界面文字不作判据）。
