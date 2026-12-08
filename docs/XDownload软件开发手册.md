# XDownload 下载器软件开发手册
**Windows 单 exe / 绿色便携 / MIT 开源版**

> 版本：v1.0　日期：2026-11-22
> 配套文档：《XDownload设计方案v2.md》　许可：MIT License（代码与文档）

---

## 1. 产品概述

### 1.1 产品定义

XDownload 是一款 Windows 平台的单文件（绿色免安装）多协议下载器：HTTP(S)/FTP 动态分段多线程下载、BT/磁力、Metalink 多源竞速，内置 WebUI 与 aria2 兼容 RPC，支持多语言（zh-CN/zh-TW/en/ko）、主题皮肤、在线升级，并可扩展至 Linux/Docker/Server 环境。

### 1.2 硬性指标（Definition of Done）

| 指标 | 目标值 |
|---|---|
| 单 exe 体积 | ≤ 20 MB（x64） |
| 空闲内存 RSS | ≤ 50 MB |
| 启动到 Tray 可用 | ≤ 500 ms |
| 断电丢失进度 | ≤ 5 秒 |
| 任务吞吐 | 单任务 ≥ 500 MB/min（千兆内网环境） |
| 支持系统 | Win7 SP1 x64 ~ Win11、Win10/11 arm64、Server 2016+ |
| 语言 | zh-CN、zh-TW、en、ko（可外挂扩展） |
| 开源合规 | 全部依赖 MIT/Apache-2.0/BSD 兼容许可；MPL-2.0 允许引入（R-20261207 裁决 2026-12-07：文件级弱 copyleft，静态链接无整程序义务，不在 GPL/AGPL 禁令内，逐依赖登记 THIRD-PARTY-NOTICES 即可） |

### 1.3 技术栈总表

| 层 | 选型 | 理由 |
|---|---|---|
| 语言 | Go 1.22+ | 单二进制、goroutine 并发、交叉编译、无 CGO |
| GUI | go-webview2 (Win10/11) + 降级纯系统 Tray (Win7) | WebUI 复用，旧系统降级 |
| UI 前端 | Vue 3 + Vite + Pinia | 产物 bundle 内嵌 exe（go:embed） |
| HTTP 客户端 | 标准库 net/http + 自研分段器 | 需要段级控制 |
| BT | anacrolix/torrent | MIT 兼容、纯 Go |
| 存储 | modernc.org/sqlite（纯 Go SQLite） | 无 CGO 保证交叉编译 |
| UPnP | 自实现 | NAT-PMP + UPnP |
| RPC | net/http + gorilla/websocket | aria2 JSON-RPC 兼容层 |
| 升级 | 自研 + ed25519 | 差分 + 签名 |
| i18n | 自研 JSON loader（编译期 embed） | 无重依赖 |
| 官网 | Astro 静态站 + Cloudflare Pages | 零成本 |
| API 后端 | Go + SQLite + R2 | 同语言复用 |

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
├─ website/               # 官网 (Astro)
│  ├─ src/pages/{zh,en,ko,tw}/
│  ├─ functions/api/      # 更新 API (Pages Functions)
│  └─ wrangler.toml       # R2/Pages 部署配置
├─ extension/             # Chromium 接管扩展 (Native Messaging)
├─ scripts/               # 构建/发布/翻译检查
├─ .github/workflows/     # CI: 构建+测试+发布+签名
├─ LICENSE                # MIT
└─ go.mod
```

---

## 3. 核心模块设计规范

### 3.1 动态分段调度器（internal/core/segmenter）

**职责**：单 HTTP(S)/FTP 任务的多连接分段下载，IDM 式自适应分割。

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

- SQLite（modernc 纯 Go 驱动），WAL 模式，`busy_timeout=5000`；
- 每 5s 事务落盘：任务行 + 段位图（`[]Segment` 序列化）；
- 崩溃恢复：启动时加载所有非 done 任务 → 校验 `ResumeMeta`（HEAD 请求比对 ETag/大小）→ 匹配则按位图 resume，不匹配则问用户；
- `.xd` sidecar（可选导出）：JSON 头 + base64 位图，跨机器迁移用。

**表结构**：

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

- `.xtheme` 包规范（`docs/xtheme-spec.md`）：

```
theme.json    { name, version, minAppVersion, tokens: {...}, assets: {...} }
override.css  仅允许引用 var(--xd-*) 的规则
assets/       logo.png background.jpg fonts/*.woff2
```

- 安装：拖入 WebUI → 解压校验 → 存 `themes/` → 动态注入；
- 安全：`override.css` 不得含 `<script>`、`@import`、`url(http` 外链（解析时白名单校验，违规拒绝安装）。

---

## 4. 官网与更新 API（website/）

### 4.1 静态站

- Astro + Content Collections；路由 `/zh/ /tw/ /en/ /ko/`；
- 页面：首页（特性 + 对比 IDM/FDM/Motrix 表）、download（含 SHA-256 展示）、changelog（API 同源 JSON 渲染）、docs（含 RPC、xtheme 规范）、themes 市场；
- 部署：Cloudflare Pages，`wrangler pages deploy`。

### 4.2 更新 API（Pages Functions / Go 服务）

```
GET /v1/update/check?channel=&arch=&os=&ver=&lang=
  200 → 升级描述(见设计方案第三节协议)
  304 → 无更新
GET /v1/update/download/{version}/{filename}
  → R2 回源, 附 Content-Length 供分段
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
- Firefox 版本复用同一 Native Host 清单脚本；
- 嗅探：监听 media 请求（video/audio mime + 大小阈值）→ 悬浮"用 XDownload 下载"。

---

## 9. 构建与发布

### 9.1 本地构建

```
# 依赖: Go 1.22+, Node 20+, pnpm
pnpm --filter web build           # 前端产物
go generate ./...                 # embed 资源
go build -trimpath -ldflags "-s -w -X main.version=1.0.0" \
         -o bin/xdownload.exe ./cmd/xdownload
```

### 9.2 CI/CD（.github/workflows）

- `ci.yml`：lint (golangci-lint) + 单测 + i18n 检查 + 前端构建；
- `release.yml`：打 tag → 四目标编译 → 冒烟（API 全链路）→ 签名 → R2 上传 → Pages 部署 → GitHub Release 附件。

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

| 里程碑 | 交付物 | 验收标准 |
|---|---|---|
| M1 | 分段器+续传+WebUI 骨架 | DoD 表前 5 项达标 |
| M2 | BT + aria2 RPC + 扩展 | AriaNg 实测可接管 |
| M3 | 四语言 + 皮肤 + 官网更新 API | i18n CI 全绿；xtheme 安装冒烟通过 |
| M4 | 在线升级 + Win7/Server/arm64 | 双版本自替换+回滚用例通过 |
| M5 | 嗅探 + tracker 评分 + 1.0 发布 | 官网完整发布演练一次 |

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
> 决定性验证：v1.3.4 包 × 线上清单 signature × 新公钥 3b7bc753 验签 TRUE。
> 完整档案（钥身份排查方法论可复用）：`XDownload/docs/release/密钥轮换过渡-ROLLOUT-20261204.md`。

### 12.1 密钥身份表（长期有效）

| 公钥（前缀） | 身份 | 配对私钥 | 状态 |
|---|---|---|---|
| `3b7bc753` | **当前包签名公钥**（v1.3.3+ 客户端烧录） | `XDownload/XDownload/secrets/keys/private.key` | 默认（build.ps1 读 `scripts/keys/public.key` 注入） |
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
