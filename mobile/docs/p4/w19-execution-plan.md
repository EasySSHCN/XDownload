# W-19 旧 1.x 过渡热修执行单（导出任务列表 JSON + 已完成文件到公共目录）

> 日期：2026-12-20 ｜ 阶段：设计先行（执行单/兼容矩阵/回滚），实现另棒 ｜ 本棒仅新增本目录 3 份文档
> 依据：LEAD 2026-12-20 21:02 裁定 B（`docs/手机端重构-P2-P6执行计划.md:81`）、方案 A 执行单 §5（`docs/手机端重构-签名连续性方案A-执行单-20261219.md:68-133`）、W-14 冻结（`mobile/docs/p4/w14-migration-design.md:14-16`；`mobile/docs/p4/w14-migrate-go-inc1.md:26-31,48,54`）
> 冻结面：P1 criteria/evidence/证据、候选 APK、主清单、契约、Android/Go 源码、旧壳、发布脚本、website 生产、releases/ 全部零改动；零构建、零真机、零 adb/hdc、零 commit。

## 1. 目标版本与查证

- 规则：版本号 = 当前已发布 1.x latest 的下一补丁；构建前以线上 latest 复核。
- 线上查证（2026-12-20 22:44:32 +08:00，只读）：`https://api.xdownload.cn/v1/update/check?channel=stable&os=windows&ver=0.0.1` 返回 `version=1.4.20`；`https://xdownload.cn/version.txt` 返回 `v1.4.20`。
- 本地记录（只读）：`website/version.txt`=v1.4.20；`dist/v1.4.20/`、`website/releases/v1.4.20/` 在盘；`scripts/release-log.md:971-975` 记 2026-12-14 19:24:37 v1.4.20 发布完成。`website/versions/latest.json` 本地副本仍 1.4.19（12-12 21:28），OTA 线上以网关 check 返回 1.4.20 为准。
- **目标版本：1.4.21**。Android：`versionName=1.4.21` / `versionCode=1042100`；Harmony：`versionName=1.4.21` / `versionCode=1042100`；沿用旧签名（Android Debug `77948686…`、Harmony Development `5be864bb…`），versionCode 低于 2.0 的 2000000。
- 现存可复算旧移动包为 `dist/v1.4.10/`（APK/HAP）；旧壳工作树脚本已是 1.4.19（`android-shell/app/build.gradle.kts:23-24`、`harmony/AppScope/app.json5`）。
- 构建前若线上 latest 变化：按同一规则顺延并在本节回写新查证时间/来源/结果。

## 2. 范围

- 两端旧壳一致入口：Android 旧壳（WebView + `XdShell`）与鸿蒙旧 ArkWeb 网关壳（`nxd` 桥），旧版设置页底部新增「迁移到新版」二级页：① 导出任务列表 JSON；② 可选导出已完成文件到同一导出目录 `files/`。
- 导出格式 = 冻结 `xdownload-legacy-export@1`，供 2.0 正式版「从旧版导入」消费（W-14 `internal/migrate`）。
- 独立于 2.0 版本线，走既有 1.x 发布硬序/证据链；排期在 W-14 导入格式冻结后、2.0 前。
- 范围外：2.0 代码、旧引擎 schema、旧壳既有功能、原生鸿蒙 UI（零新增）。

## 3. 冻结格式（以 `internal/migrate/export.go` 为准，改动须 LEAD 批准）

- 顶层白名单（未知字段即 `E_SCHEMA`）：`schema`（必须 `xdownload-legacy-export@1`）、`exportedAt`（epoch 秒）、`appVersion`、`platform`（`android`/`harmony`）、`mode`（`local`/`gateway`）、`settings`、`tasks`（必填数组）。
- 任务字段白名单：`kind/urls/name/status/totalBytes/completedBytes/savePathHint/sha256/etag/lastModified/createdAt/updatedAt/finishedAt`。
- **核对结论**：冻结 schema 任务无 `id`/`state`/`out`/`total`/`completed` 字段（它们是旧 TaskRow/内部 ImportTask 名）。映射：`uris→urls`、`state→status`、`out→name`（或 `savePathHint` 末段）、`total/done→totalBytes/completedBytes`；任务身份=`sha256(kind|排序后的 urls|name)`，导入生成新 `id=mig-<identity 前 16 位>`。导出端按此产出，不得加 `id` 字段。
- 枚举/校验：`kind`∈http/https/hls/magnet/bittorrent（`bt`→`bittorrent`）；`status`∈completed/downloading/paused/error（缺省 paused）；大小非负且 completed≤total；`sha256` 若有须 64 位 hex；`urls` 非空，http(s)/hls 须 http(s)+host，magnet 须 `magnet:`。
- 敏感键：递归扫描整份 JSON（键名忽略大小写与 `_`/`-`/`.`）：headers/header/Cookie(s)/proxy*/auth/authorization/token/password/passwd/secret/credential/apiKey/headers_ref/proxy_ref/gateway_token/rpc_token/engine_token 等；命中任一键整批 `E_SENSITIVE`（发生在备份/预览/暂存/写库之前）。URL 含 userinfo 或敏感 query 参数按条目 fail。
- `settings` 仅白名单 `downloadDir`（安全相对提示）、`maxConcurrent`（1..64）；其余忽略。
- `manifest.json` 为独立文件（tasks.json 严格白名单，不得含 manifest 键）。W-19 建议（实现棒定稿，W-14 inc1 不消费）：`schema:"xdownload-legacy-export-manifest@1"`、`exportedAt/appVersion/platform/mode`、`files:[{path:"files/<out>",size,sha256,taskIndex}]`、`warnings[]`；网关地址（仅 host，不含 token）只进 manifest。

## 4. 导出内容与映射（由 WebUI 经既有 RPC 汇总；壳只负责写文件）

- 现有 RPC 足够列表与详情：`aria2.tellActive/tellWaiting/tellStopped` → 状态列表；`xdownload.getTaskDetail` → `uris/out/dir/sha256/isBT/bt.files/created/totalLength/completedLength`；`aria2.tellStatus` → HLS 的 `pieces_total/pieces_done`。
- 状态：complete→completed；active/probing/running→downloading；paused/waiting→paused；error→error；其它→paused 并在 `manifest.warnings` 记原值。
- `kind`：magnet→magnet；`isBT`→bittorrent；HLS（`pieces_total` 存在或 URL 路径以 `.m3u8` 结尾）→hls；其余按 scheme http/https。
- `name`=`out`（缺则 URL basename）；`savePathHint`：已导出完成文件用 `files/<out>`，其余用 `downloads/<out>`（导入只取 basename，剥路径穿越）；`sha256`：导出完成文件时对导出副本实算，未导出则用引擎指纹（无则省略）；`etag/lastModified/updatedAt/finishedAt` 旧 RPC 未透出 → 省略（可选字段），不得臆造。
- `createdAt` 取 `created`（秒）；`totalBytes/completedBytes` 取 `totalLength/completedLength`。

## 5. 两壳与 WebUI 最小改动（实现棒；本棒只列清单）

| 位置 | 最小改动 | 复用 |
|---|---|---|
| Android `MainActivity.kt` | 新增 `XdShell.exportLegacy(optionsJson)` 桥方法（写 tasks/manifest/files，回调 `nxdOnExportProgress`/`nxdOnExportResult`） | `runJs` 回调模式、`SafPathMapper.isWithin`、`requestAllFilesAccess` |
| Android `DownloadStore.kt` | 写入子目录 `Downloads/XDownload-export/<ts>/files/`（现有 `openWrite` 只平铺 `Downloads/XDownload/`）；保留 `IS_PENDING` 原子可见 | MediaStore 写入、API 26–28 私有回退 |
| Android WebUI（`web/dist/app.js` + `internal/webui/dist`，经 `build-engine.ps1` 重嵌 so） | 移动端「我的」追加唯一分组 `migrate`（`ALL_GROUPS` 之后，桌面设置页零改动）；二级页两按钮 + 进度/结果/取消；按 §3 白名单构造 JSON；四语言词条 `m.mig.*` | 现有移动设置框架（`openSet`/`buildSet`/`mRow`）、`mToast`、`rpc()`、`getTaskDetail` |
| Harmony `Index.ets` | `nxd` 桥新增 `exportLegacy`（`methodList` 增补）；用 `@kit.CoreFileKit` 的 `picker.DocumentViewPicker` 选目录，流式写三件套，进度回推 `window.nxdOnExportProgress` | 现有 `nxd` 单对象注册、`http` 流式写入范式、`fs`、`hilog` |
| Harmony WebUI 入口 | 旧壳加载网关远端 WebUI（`Index.ets:942` `Web({src:this.webUrl})`），HAP 热修不改变远端页面。选项 A：网关部署同版 WebUI（影响网关用户，需网关发布）；选项 B：壳 `runJavaScript` 注入入口与桥调用（自包含在 HAP，零原生 UI）。**建议 B，待 LEAD 定** | 现有 `controller.runJavaScript` 注入 |

- 不新增存储权限：Android 用 MediaStore/SAF；Harmony 用 picker 用户授权（`module.json5` 现仅 INTERNET/GET_NETWORK_INFO/VIBRATE）。
- 旧壳能力不足（实证，详见兼容矩阵 §6）：Android 旧壳现无导出桥、无文件复制/哈希/进度；Harmony 旧壳现仅 `downloadTask`，无 picker/公共目录写入；两端均需新增最小桥方法。

## 6. UI 入口 / 文案 / 四语言

- 入口：移动端「我的」底部新增「迁移到新版」行（仅 `platform()==android` 或 `window.XdShell`/`nxd` 桥存在时显示），二级页标题「迁移到新版」。
- 页面元素：说明（凭据不导出，需在新版重填）、按钮「导出任务列表（JSON）」、「选择已完成文件并导出」、进度条/已导出大小/取消、结果区（目标路径、任务数、文件数、失败条目原因）。
- 词条（四语言 `zh-CN/zh-TW/en/ko`，落 `web/dist/locales/*.json`，key 建议）：`m.mig.title`、`m.mig.desc`、`m.mig.export_tasks`、`m.mig.export_files`、`m.mig.cred_hint`（凭据需在新版重填）、`m.mig.progress`（%s/%s）、`m.mig.done`、`m.mig.fail`、`m.mig.cancel`、`m.mig.pick_dir`、`m.mig.space_low`、`m.mig.no_tasks`、`m.mig.rename`。
- 旧壳原生字符串（Android `strings.xml`、Harmony `i18n.ets`）仅在桥内部需要用户可见提示时补最小 key（同四语言；Harmony 侧已有 i18n 框架）。

## 7. 导出目录 / 命名 / 权限 / 重复 / 中断 / 空间

- Android 首选：`Download/XDownload-export/<yyyyMMdd-HHmmss>/`（MediaStore `RELATIVE_PATH`，API 29+ 免权限）；API 26–28 回退 `filesDir/downloads/export-<ts>/` 并在 UI 显示实际路径；或 SAF 选择目录（映射绝对路径，须 `isWithin(treeRoot, target)`，API 30+ 非 Download 目录写入依赖 `MANAGE_EXTERNAL_STORAGE` 授权）。公共目录写入失败 → 退回用户选择目录（方案 A §5.1）。
- Harmony：`DocumentViewPicker` 选目录；默认在选定目录下建 `XDownload-export-<yyyyMMdd-HHmmss>/`；直接写公共 Download 目录依赖系统权限，当前权限表不含 → 以 picker 为准。
- 文件：`tasks.json`（UTF-8 无 BOM、严格白名单）、`manifest.json`、`files/<out>`。
- 原子性：先写临时件（`*.part` / `IS_PENDING=1`）→ 写完校验可解析/大小/SHA → 改名/置可见；中断后正式名不出现半成品。
- 重复导出：允许，新时间戳目录，重名追加 `-2`；不覆盖既有导出目录。
- 空间预检：目标可用空间 ≥ 选中文件总大小 + 32 MiB + JSON 估算；不足则开始前提示并允许调整选择。
- 中断恢复：不保留全局断点；未完成目录无 `tasks.json`（或 manifest 标 `complete:false`），用户可删除后重导；`files/` 中已完整复制且校验通过的文件可留作下次复用（按大小+SHA）。
- 完成文件：**复制**到 `<exportDir>/files/<out>`（不移动；私有目录原文件保留）；复制后复算大小+SHA 与任务 sha 比对，不符则不写入该文件并在 manifest 记原因，该条按未导出文件处理（导入降级 paused）。导出目录只读保留，2.0 导入只按 size/SHA 关联并复制到新 workDir（W-14 设计 §2）。

## 8. 敏感信息排除与验证清单

- 导出 JSON 由白名单字段**重新构造**，不整份复制旧任务行/配置对象。
- 排除项：`rpc.token`、网关 token/Asset/`secure_fallback`、`xd-shell` 的 `engine_token`、任务行 `headers/proxy/headers_ref/proxy_ref`、Cookie、登录口令、日志、`gateway_url` 的 token 部分（host 仅入 manifest）。
- URL 校验：含 userinfo 或敏感 query（如 `token`）的条目不入 tasks.json，manifest.warnings 记 `url-sensitive`（不静默丢弃：结果页显示条数与原因）。
- 验证：① 单测断言导出对象键集合 = 白名单；② 用 `go test -count=1 ./internal/migrate/`（现 40 PASS/0 FAIL）对新导出样本复核，且注入敏感键夹具仍整批 `E_SENSITIVE`；③ 产物级扫描（grep 敏感键名）0 命中；④ 真机导出文件人工核对网关 host 无 token。

## 9. 测试 / 证据 / 验收

- 主机：WebUI 导出序列化逻辑 Node 单测（白名单/映射/敏感 URL/空任务/大列表/文件名清洗）；Android 新增 JVM 单测（导出写文件、子目录、原子改名、空间不足、取消清理）；Go 迁移器原 40 测试保持通过并用新样本复跑。
- 旧壳构建：`android-shell/build-engine.ps1`（so 内嵌新 WebUI，SO-STAMP 硬检）→ `gradlew.bat :app:clean :app:assembleDebug`（带 clean，防脏 APK）；Harmony `hvigor` 构建 HAP + `scripts/hap-verify.ps1`。
- 模拟/静态：无真机条件下验证入口出现（四语言）、tasks.json 过 W-14 解析、manifest、文件复制（模拟 RPC 桩形状须与真实 `getTaskDetail`/`tellStatus` 一致，否则结论作废）。
- CH-A：仅「覆盖安装保留数据 + 导出落地 + 2.0 导入识别」确认，另批窗口；不申请 CH-B（真机确认是否另批由 LEAD 定；默认主机侧+静态）。
- 1.x 发布硬序：`scripts/release.ps1` 0/9..9/9（3b/9 证据硬闸、7b/9 复验 `EVIDENCE=OK`、冒烟不可跳过）+ 仅移动包的发布补充步骤；证据脚本 `scripts/release-evidence.ps1 -Version 1.4.21` 末行 `EVIDENCE=OK`，`verify-site-release.ps1` 本地/线上门禁 PASS。
- **发布链缺口**：`release.ps1` 3/9 白名单为 8 件桌面件，`dist/v1.4.21` 顶层 APK/HAP 会被移入 `media-dev/`（`release.ps1:286-294`）。建议移动包归档到 `dist/mobile/v1.4.21/` + `website/releases/v1.4.21/`（APK/HAP/`MOBILE-ARTIFACTS.md`/`SHA256SUMS.txt`），登记 `BUILD-MANIFEST.md`；是否扩展白名单/证据脚本覆盖移动包，待 LEAD/发布审批。
- 验收：两端导出口径一致；JSON 无凭据；完成文件按 size/SHA 关联或明确失败；原导出目录保留；逐条结果无静默丢失；覆盖安装旧数据保留；证据链 `EVIDENCE=OK`；线上 latest 推进到 1.4.21。

## 10. 实施阶段 / 工时 / 依赖

| 阶段 | 内容 | 工时（估） | 依赖 |
|---|---|---|---|
| P0（本棒） | 执行单/兼容矩阵/回滚 | 已完成 | W-14 冻结、裁定 B |
| P1 | WebUI 导出器（纯函数+单测+入口+四语言） | 0.5–0.75 d | LEAD 批旧壳/WebUI 改动范围 |
| P2 | Android 壳导出桥 + DownloadStore 子目录 + 单测 | 0.5–0.75 d | P1、构建环境 |
| P3 | Harmony 壳导出桥 + picker + 注入入口选项 | 0.5–0.75 d | LEAD 定选项 A/B |
| P4 | 主机验证 + 构建 + 包归档 | 0.25–0.5 d | 发布审批 |
| P5 | CH-A 确认（如需）+ 1.x 发布硬序 + 回读 | 0.25 d + 窗 | 另批 CH-A、LEAD/LB 发布批准 |

- 依赖：W-14 格式已冻结（`w14-migrate-go-inc1.md:26,48,54`）；CH-A 审批；LEAD 批准版本号/发布窗口/旧壳改动例外/移动包归档口径。

## 11. 回滚 / 回退入口

- 热修回退：旧签名覆盖安装上一已发布 1.x 包（1.4.20 或 1.4.19 同签名旧包），用户数据与导出目录保留；旧包留存与触发条件见 `mobile/docs/p4/w19-rollback.md`。
- 2.0 迁移回退：`internal/migrate` 的 `Rollback` API（成功/失败两态，恢复迁移前活动库，导出目录与备份保留）；详见 `w14-migrate-go-inc1.md:39,50,61`。

## 12. 待 LEAD 决策 / 审批 / 未决

1. 版本号确认：1.4.21（构建前线上复核，若线上推进则顺延）。
2. 旧壳冻结例外范围：Android `MainActivity.kt`/`DownloadStore.kt`、WebUI `web/dist`（含 so 内嵌 dist）、Harmony `Index.ets`；是否允许网关 WebUI 变更（默认选项 B，零网关变更）。
3. 发布窗口与移动包归档/证据链口径（`dist/mobile/v1.4.21` + `website/releases/v1.4.21`；是否扩展 `release.ps1` 白名单/证据脚本）。
4. CH-A 窗口（覆盖安装+导出确认）与 CH-B 真机是否另批（默认不申请 CH-B）。
5. 未决/缺口：`manifest.json` schema 与网关 host 只入 manifest；FTP 任务（冻结 kind 枚举无 ftp）；本地 `.torrent` 路径任务（需转 magnet 或在结果页标失败）；旧 RPC 未透出 `etag/lastModified/updatedAt/finishedAt`；无 SHA 的完成任务按 paused 降级；Harmony 入口选项 A/B；Android API 30+ 非 Download 目录 SAF 写入依赖全文件访问授权。
