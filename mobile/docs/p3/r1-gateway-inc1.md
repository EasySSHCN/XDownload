# XDownload 手机端重构 · P3 R1 旧鸿蒙网关壳最小增量（inc1）

> 日期：2026-12-20 ｜ 性质：P3-1 旧壳最小例外落地（LEAD 21:02 裁定 A）｜ 非真机、未发布
> 依据：`docs/手机端重构-P0裁定记录-20261220.md`、`docs/手机端重构-鸿蒙网关模式说明与迁移-20261220.md`、`docs/手机端重构-P2-P6执行计划.md` §2/§附、`XDownload/AGENTS.md`
> 结论：旧 `harmony/` ArkWeb 网关壳新增 R1 模式提示/离线提示/网关配置入口/迁移说明入口/四语言词条；WebUI 三份 locale 同步；旧壳 debug 构建 exit 0；无新原生 UI、未申请 CH-B、未发布。
> 追加（LEAD 2026-12-20 22:1x 裁定①–③）：按实际加载/打包源同步 locale（见 §1.1）；入口接受「配置页+顶部常驻条」；debug HAP 仅本地证据。

## 1. 旧壳现状盘点（只读）

- 形态：Stage 模型 ArkTS 单页 `harmony/entry/src/main/ets/pages/Index.ets`（改前 1416 行），两态：`config`（网关地址 + 可选 RPC Token，保存进 preferences/Asset）→ `web`（全屏 ArkWeb 加载网关 WebUI；非网关域外跳系统浏览器；主帧加载失败显示错误页）。
- 能力（既有）：`nxd.downloadTask` 回传到 `filesDir/downloads`、进度/完成/失败通知（`common/dlnotify.ets`、`common/enginewatch.ets`）、计费网络提示（`common/netmeter.ets`）、系统分享接收（`common/sharebridge.ets`，http/https/magnet + text/plain）、桌面服务卡片（`form/SpeedCardAbility.ets`）、深浅色同步、返回栈。
- 词条：壳侧 `common/i18n.ets` 自带四语言表（zh-CN/zh-TW/en/ko，改前 36 键）；WebUI 侧三份同源副本 `web/dist/locales`、`internal/i18n/locales`、`internal/webui/dist/locales`（HEAD 同一 blob，改前各 299 键，旧鸿蒙页已有 `gw.note` 静态提示）。
- 构建：DevEco Studio hvigor 6.26.22，`assembleHap --mode module -p product=default -p buildMode=debug --no-daemon`；旧发布链归档在 `releases/`、`website/releases/`（本轮未碰）。
- R1 载体：旧壳原生层（配置页 + Web 态顶部提示条）。网关 WebUI 仍由网关服务器提供，本轮未改其 `app.js`/`index.html`。
- 排除项（代码级）：旧壳无原生设置页/关于页/任务列表页——任务、设置、回传入口均在网关 WebUI 内；未在 WebUI 内新增渲染代码；未改 `internal/i18n/*.go`、未改 `internal/webui/webui.go`；网站生产页面未改。

### 1.1 实际加载/打包源与同步结论（LEAD 裁定①）

- 运行时加载：网关 WebUI 的 `app.js` 执行 `fetch(UI_BASE + "locales/" + key + ".json")`（`web/dist/app.js:25`，`internal/webui/dist/app.js` 同字节），即页面从网关服务端同源 `locales/` 取词条，不读壳内资源；壳内 `i18n.ets` 只服务原生提示条/面板。
- 打包链：`scripts/build-single-portable.ps1` Step 1/5（51–54 行）先 `web\dist → internal\webui\dist`，再用 `internal\i18n\locales\*.json` 覆盖 `internal\webui\dist\locales\`；随后 `go build ./cmd/XDownload-api` 把 `internal/webui/dist` 经 `internal/webui/webui.go:17` `//go:embed dist/*` 嵌入网关引擎二进制。`docs/gateway/deploy-gateway-linux.md` 明确网关静态页由引擎内嵌、无需单独部署。
- 结论：实际被服务/嵌入的 locale = `internal/webui/dist/locales`（生成物）；其打包源 = `internal/i18n/locales`（权威源）；`web/dist/locales` 为同源并行副本。
- 本轮同步：`internal/i18n/locales/*.json` additive 新增同组 8 键（源）→ 按 Step 1 第 54 行把 `internal/i18n/locales/*.json` 复制到 `internal/webui/dist/locales/` 重生成（同批只刷新 4 份 locale；`index.html` 缓存戳等其它生成物未动）→ `web/dist/locales` 保持已同步。三份四语言文件逐字节一致（SHA-256 前 12 位：zh-CN `8aa889911408`、zh-TW `3e74ca5b22c9`、en `367b44b268e3`、ko `76b0d010acf4`）。
- 未同步副本（R1 范围外）：`dist/v1.2.x`、`dist/_pack-1.1.2` 历史归档（冻结，未动）；`mobile/spike/harmony-go/.../i18n` 旧 spike 资源（未动）；`releases/`、`website/releases/` 已发布产物未动。
- 额外构建需要：本轮未运行 Go/hvigor 构建；下次旧发布链重出 `xdownload-api` 包时自动嵌入新词条；已部署/在跑的网关服务端二进制属发布侧，另批处理。

## 2. 改动清单（最小、可回滚）

| 文件 | 行数变化 | 内容 |
|---|---|---|
| `harmony/entry/src/main/ets/common/i18n.ets` | 251 → 313 行（+62） | 四语言各新增 14 个 `m.gateway.*` 词条 + 文件头注释 |
| `harmony/entry/src/main/ets/pages/Index.ets` | +207/−3 → 1620 行 | `GatewayWebView.modeBanner()` 顶部提示条；`Index` 配置页模式提示块与迁移说明入口；内置迁移说明面板 `migrateGuide()`；返回键先关面板 |
| `web/dist/locales/zh-CN.json` 等 4 个 | 各 +9/−1 → 307 键 | 同源并行副本：新增 8 个 `m.gateway.*` 词条（P1 迁移文档表），占位符沿用 `%s` |
| `internal/i18n/locales/zh-CN.json` 等 4 个 | 各 +9/−1 → 307 键 | 打包权威词条源（Go i18n embed + Step 1 覆盖源）：同组 8 键 additive 同步 |
| `internal/webui/dist/locales/zh-CN.json` 等 4 个 | 各 +9/−1 → 307 键 | `go:embed` 实际被服务的生成物：按 `build-single-portable.ps1:54` 由 `internal/i18n/locales` 重生成，与源码逐字节一致 |
| `mobile/docs/p3/r1-gateway-inc1.md` | 新增 | 本文 |
| `mobile/docs/p3/r1-gateway-feature-matrix.md` | 新增 | R1 功能矩阵 + 回归清单 |

关键 diff（语义）：
- 配置页：标题区下方新增提示块——`cfgUrl` 为空显示 `m.gateway.mode_offline`，否则显示 `m.gateway.mode_notice` + `m.gateway.mode_server`（主机:端口 + 未连接）；配置卡片下方新增可点「网关模式迁移说明」入口（`m.gateway.migrate_title`，副文案 `m.gateway.migrate_hint`）。
- Web 态：`Column { modeBanner(); Stack { Web(); 错误页 } .layoutWeight(1) }`；提示条首行 `mode_offline`（`webError` 为真）或 `mode_notice`；次行 `mode_server`（`gatewayHost` + 已连接/未连接）+「网关配置」（`onReconfigure` 回配置页）+「网关模式迁移说明」按钮。
- 默认行为保持：Web 加载、`nxd` 桥、通知、计费、分享、卡片、主题、错误页重试/回配置路径均未改。

## 3. 设计：提示 / 入口 / 迁移说明 / 四语言

- 模式提示：启动即配置页可见；进入网关 WebUI 后为任务页顶部常驻条。文案含「任务在网关服务器执行」；第二行显示网关主机:端口与连接状态，不显示 RPC Token。
- 离线提示：`webError=true`（主帧加载失败或离线）时提示条与错误页同步显示 `m.gateway.mode_offline`，连接状态为「未连接」。
- 入口：配置页即「网关配置」入口（含地址/Token/连接测试/保存并进入）；Web 态提示条常驻「网关配置」按钮；网关任务与「回传到手机」入口由网关 WebUI 既有页面承载，保持原路径、未隐藏。旧壳无独立设置/关于页，迁移说明入口落在配置页与 Web 态提示条两处常驻可见。
- 迁移说明：内置面板（覆盖配置态/Web 态）展示 `m.gateway.migrate_body_1..5`：R1 模式定位、配置与回传用法、离线限制、换机/重装重填、版本与分发口径；返回键或「关闭」收起。内容与 P1 迁移文档 §3/§4 一致。
- 四语言键（壳侧 14 个，4 份字典键集全等）：`m.gateway.mode_notice`、`mode_offline`、`mode_server`、`status_online`、`status_offline`、`entry_config`、`migrate_title`、`migrate_hint`、`migrate_body_1..5`、`close`。`web/dist/locales` 8 个：`mode_notice`、`mode_offline`、`mode_server`、`entry_config`、`entry_tasks`、`entry_back`、`migrate_title`、`migrate_hint`（供后续 WebUI/网关页引用，本轮无渲染代码引用）。
- 与 Android / W-15 边界：Android 走本机 Go 引擎与 v2.0 原生 UI；鸿蒙 R1 仅旧网关壳维护，不新建原生鸿蒙 UI、不接入 Android 契约/FFI。更新口径：Android 应用内 OTA 属 W-15（P4）；鸿蒙为官网侧载旧包，旧壳无应用内更新按钮与假提示；本增量只给「当前无新原生版、官网侧载」文案。

## 4. 回滚方案

1. 源码回滚（未提交场景）：`git checkout -- harmony/entry/src/main/ets/common/i18n.ets harmony/entry/src/main/ets/pages/Index.ets web/dist/locales internal/i18n/locales internal/webui/dist/locales`；新增两份 p3 文档直接移出目录。
2. 已提交场景：`git revert <inc1 提交>`。
3. 回滚后按 §5 重跑 debug 构建复验 exit 0。
4. `harmony/entry/build/` 为本地构建输出（已忽略、未入库、未发布），回滚源码即可重建；`releases/`、`website/releases/`、公共 latest/OTA 均未写入，无发布侧回滚动作。

## 5. 测试 / 回归方法与结果

- 词条自检：Node 解析三份副本各 4 份 locale JSON 成功、各 307 键、`m.gateway.*` 各 8 键；对照 HEAD：每语言 added=8 / removed=0 / changed=0（仅 additive）；三份逐字节一致；脚本解析 `i18n.ets` 四字典各 50 键、新增 14 键、跨语言差异 0。
- locale 门禁：`node scripts/i18n-check.js` → `i18n check OK`，exit 0；`node scripts/test-mobile-i18n.js` → `PASS 30 / FAIL 1`（唯一失败=`index.html` 三副本一致；`HEAD:web/dist/index.html` 与 `HEAD:internal/webui/dist/index.html` 本即不同 blob 的缓存戳差异，改前既有、与 locale 无关）。
- 静态自检：新增行禁用词扫描 0 命中；提示条只读取 `gatewayHost`，未拼接 `cfgToken`/`rpcToken`；迁移面板内容仅来自词条表。
- 运行页缺键检查：`internal/webui/dist/index.html` 的 51 个 `data-i18n` 键在嵌入 locale 四语言缺失均 0；8 个 `m.gateway.*` 键在嵌入 locale 四语言均存在；旧网关 WebUI 代码暂无对 `m.gateway.*` 的引用（R1 提示由旧壳原生层渲染），运行页既有键不缺。
- 构建：`cd harmony; hvigorw.bat assembleHap --mode module -p product=default -p buildMode=debug --no-daemon` → `BUILD SUCCESSFUL`，exit 0（ArkTS 类型检查通过；告警均为改前既有：EntryAbility 2in1 API、`notification` 弃用、`matchMediaSync` 弃用、sign-config 同名配置优先）。产物：`harmony/entry/build/default/outputs/default/entry-default-signed.hap`（441022 B，sha256 `48050246…`，本地调试签名，未发布、未入 releases）；首轮构建 37s，最终词条修正后复跑 exit 0（25s）。
- 未运行项：旧壳无 node/ohpm 单测脚本（无 unit/lint 配置），单测/lint 未运行；真机确认未运行（本轮不申请 CH-B、未执行 adb/hdc）。
- 并发：构建前后实查进程表，无其它 XDownload Go/Gradle/hvigor/kotlin/java/node 构建；`p4-engine-align` 的 Go 改动为进入本任务前的既有未提交改动，本轮未触碰。
- 真机窗口（后续可选、非本轮）：配置页首启见 `mode_notice`/空地址 `mode_offline`；进入 WebUI 见顶部提示条与主机状态；断开网关见离线提示；「网关配置」可回配置页；迁移说明面板四语言可开可关、返回键先关面板；四语言/深浅色无截断。

## 6. 未决

1. （已按 LEAD 裁定① 处理）locale 三副本已同步一致（`internal/i18n/locales` 源 → `internal/webui/dist/locales` 内嵌生成物，`web/dist/locales` 并行副本）；后续旧发布链重出网关包时自动携带，无需再改源码。旧 WebUI 代码未引用 `m.gateway.*`，属后续 WebUI 侧范围。
2. 入口位置：LEAD 已接受「配置页+顶部常驻条」；不新增原生设置/关于页，设置/关于内入口若需要由网关 WebUI 侧承载，另立范围。
3. debug HAP `48050246…`/441,022B 仅为本地证据；同签名正式出包（旧发布链）与 CH-B 真机确认属后续批准事项，本轮未做。
4. W-19「导出任务列表 JSON」未实现（P4-5），迁移说明当前只给换机重填口径。
5. 已部署/在跑的网关服务端二进制未重出、未部署（未改生产）；新词条随下次旧发布链构建进入内嵌资源。
