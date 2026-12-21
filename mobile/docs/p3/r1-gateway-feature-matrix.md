# XDownload 手机端重构 · P3 R1 鸿蒙网关形态功能矩阵与回归清单

> 日期：2026-12-20 ｜ 非真机 ｜ 依据：方案 §19/§5/§8.6、P1《鸿蒙网关模式说明与迁移》、旧壳代码（`harmony/entry/src/main/ets/pages/Index.ets`、`common/*`、`module.json5`）、本轮 `r1-gateway-inc1.md`
> 口径：Android = v2.0 原生 Compose + 本机 `:engine`；鸿蒙 R1 = 旧 ArkWeb 网关壳 + 网关服务器执行。「等价」指用户可完成同类结果，执行位置/交互壳不同；「部分」= 仅部分子项成立；「缺失/延期」= 当前形态不具备。

## 1. 功能矩阵（对照 §19 验收清单 / §5 引擎能力）

| # | 功能（§19/§5） | Android 原生 | 鸿蒙 R1 网关形态 | 判定与依据 |
|---|---|---|---|---|
| 1 | 任务列表/筛选/计数/排序/刷新 | Compose + `:engine` | 网关 WebUI 任务页（ArkWeb 加载网关地址） | 等价；任务与队列在网关侧（Index.ets `applyGateway`→web 态） |
| 2 | 任务卡片：进度/速度/ETA/大小/状态/错误 | 原生卡片组件 | 网关 WebUI 卡片；速度另由壳 `enginewatch` 轮询 | 等价（以旧网关 WebUI 为准） |
| 3 | 新建：多 URL/保存位置/重名/请求头/代理/校验/稍后 | 原生新建页接引擎 | 旧网关 WebUI 新建；保存位置=网关服务器 | 部分；旧网关能力子集未逐项复验（本轮无 CH-B） |
| 4 | 下载执行位置 | 本机 `:engine` 进程 | 网关服务器（PC/服务器） | 形态差异；R1 退路核心（P0 裁定，无本地引擎） |
| 5 | 暂停/继续/重试/删除/批量 | 原生→引擎 RPC | 网关 WebUI→网关 RPC | 等价；作用对象为网关任务 |
| 6 | 任务详情：速度曲线/分片/连接/Peer/Tracker | 原生详情 + `task.get include`（P4 扩展） | 旧网关 WebUI 详情 | 部分；以旧网关版本为准，未逐项复验 |
| 7 | 通知：进度/完成/失败/暂停继续动作 | FGS 通知 + 动作 | 旧壳常驻进度 + 完成/失败通知（`dlnotify`+`enginewatch`） | 部分；通知内暂停/继续动作未在壳侧实现 |
| 8 | 后台/杀进程恢复/断网/切网 | FGS + 引擎续传 | 下载在网关侧持续；手机仅控制面，重开刷新 | 部分；手机侧后台存活/断网恢复以系统策略与旧壳实测为准，未复验 |
| 9 | 存储：默认目录/SAF/权限撤销/盘满 | SAF + 目录选择 + 盘满提示 | 回传固定写入应用目录 `filesDir/downloads`（`nxd.downloadTask`） | 缺失（手机侧目录选择/盘满提示）；网关侧磁盘配额由网关管理 |
| 10 | 完成后打开/导出 | 原生打开/导出 | 回传文件落应用目录；系统分享接收已有（F2） | 部分；选择器导出/公共目录导出无 |
| 11 | 分享接收：链接/文本→新建 | `ACTION_SEND`→新建页 | 旧壳 `sharebridge`：http/https/magnet + text/plain | 等价；`.torrent` 文件类型未在 module.json5 声明 |
| 12 | 设置：下载/网络/BT/通知/外观/存储/关于 | 原生设置接引擎 | 壳配置页=网关地址+Token；其余在网关 WebUI | 部分；旧壳无原生设置/关于页 |
| 13 | 外观深浅 + 四语言 | Compose 主题 + 语言源 | 壳同步系统深浅到 `xd-theme`；壳 i18n 四语言 | 等价；本轮补 `m.gateway.*` 四语言 |
| 14 | F1 仅 WiFi / 计费网络确认 | 原生设置 + 确认 | 壳 `netmeter` 回推 WebUI | 部分；确认弹层/开关由网关 WebUI 承载 |
| 15 | F4 SAF / SD 卡 | 原生 SAF | 无手机本地下载，无 SAF | 不适用（R1 形态） |
| 16 | F5 开机自启服务 | Android 自启 + FGS | 无本地服务；W-11/W-12 暂缓 | 不适用/延期 |
| 17 | F6 剪贴板智能提示 | 原生新建页 | 网关 WebUI 内 | 部分；未复验 |
| 18 | F7 电量/存储守护 | 原生守护提示 | 手机侧无；网关磁盘配额在网关侧 | 延期（手机侧） |
| 19 | F8 桌面卡片 | Android 小组件 | 旧壳 `SpeedCardAbility` + App 主动推送 | 等价（已有能力，未在本轮改） |
| 20 | F9 深色跟随系统 | 原生主题 | 壳 `syncTheme` 写 `xd-theme` | 等价 |
| 21 | R1 模式提示/离线提示 | 不适用 | 配置页提示块 + Web 态顶部常驻条；离线/主帧失败切离线提示 | 本轮落地（`r1-gateway-inc1.md`；含网关主机与连接状态） |
| 22 | 迁移说明入口 | 不适用 | 配置页入口 + Web 态提示条按钮 → 内置四语言面板 | 本轮落地（旧壳无设置/关于页的可行位置） |
| 23 | 旧网关入口可见 | 不适用 | 配置页=网关配置；Web 态提示条常驻「网关配置」；任务/回传入口在网关 WebUI 既有路径 | 等价；未隐藏、不只靠深链 |
| 24 | 旧任务导出（W-19 JSON） | 旧 Android 热修属 P4-5 | 未实现（P4-5） | 延期；迁移说明当前给重填口径 |
| 25 | 更新引导 | W-15 应用内 OTA（P4，未实现） | 无应用内更新；官网侧载旧包；无假按钮/无商店更新文案 | 部分（仅迁移说明文案与侧载口径） |
| 26 | 签名与发布边界 | v2.0 release 证书 + mobile manifest（P6） | 旧 HAP 沿用旧签名与旧发布链；v2.0 不出新鸿蒙原生包；本轮 debug HAP 仅本地构建 | 边界明确；未写公共 latest/OTA/渠道 |
| 27 | 无本机监听 | S-01 运行期取证（P1 DEFERRED 子项） | 旧壳只有 ArkWeb + 出站 HTTP/WS，无本地服务 | 代码级成立；真机取证未做 |

## 2. 回归清单

- 静态（已跑，2026-12-20）：
  1. `node` 解析 4 份 `web/dist/locales/*.json`：各 307 键、`m.gateway.*` 各 8 键、键集一致 → PASS；
  2. `node` 解析 `harmony/.../common/i18n.ets` 四字典：各 50 键、新增 14 个 `m.gateway.*`、跨语言 missing/extra = 0 → PASS；
  3. 新增行禁用词扫描（6 个改动文件 diff 的 `+` 行）→ 0 命中；
  4. 提示条/迁移面板代码复核：仅用 `gatewayHost` 与词条表，未拼接 `cfgToken`/`rpcToken`。
- 构建（已跑）：`cd harmony; hvigorw.bat assembleHap --mode module -p product=default -p buildMode=debug --no-daemon` → `BUILD SUCCESSFUL`，exit 0（首轮 37s；最终词条修正后复跑 25s 同结果）；产物 `harmony/entry/build/default/outputs/default/entry-default-signed.hap`（441022 B，sha256 `48050246…`，本地调试签名，未发布）；告警均为改前既有（EntryAbility 2in1 API、notification/matchMediaSync 弃用、sign-config 同名优先）。
- 单测/lint：旧壳无 npm/ohpm 单测脚本与 lint 配置 → 未运行（原因：无可用配置）。
- 真机：未运行（本轮不申请 CH-B，未执行 adb/hdc）。
- 后续真机窗口检查点（需另报 LEAD，非本轮）：配置页首启提示/空地址离线提示；进入网关后顶部条与主机状态；断网/网关离线切换离线提示；「网关配置」返回配置页；迁移面板四语言开/关与返回键；四语言与深浅色无截断；网关 WebUI 任务/回传入口可见。窗口守则按 `XDownload/AGENTS.md`。

## 3. 证据与未决

- 证据：`mobile/docs/p3/r1-gateway-inc1.md`（含 §1.1 加载/打包源与 locale 同步）；构建输出在 `harmony/entry/build/`（未入库、未发布）。
- locale 同步（LEAD 裁定①）：运行时加载 `app.js` `fetch(UI_BASE+"locales/"+key+".json")`；打包链 `internal/i18n/locales` →（build-single-portable Step 1）`internal/webui/dist/locales`（`go:embed` 被服务）；三份副本（含 `web/dist/locales`）四语言逐字节一致、各 307 键、新增 8 键/删 0/改 0；`i18n-check.js` OK；嵌入 locale 覆盖 index.html 51 个 data-i18n 键缺失 0。
- 未决：网关 WebUI 侧是否补 `m.gateway.*` 实际渲染（另立范围）；旧发布链同签名出包与 CH-B 真机确认（另批）；W-19 导出（P4）；已部署网关服务端重出/部署（发布侧）。
