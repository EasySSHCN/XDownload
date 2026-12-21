# W-19 兼容矩阵（旧 1.x 过渡热修导出 ↔ 2.0 / W-14 导入）

> 日期：2026-12-20 ｜ 性质：盘点/设计，不改代码 ｜ 依据：旧壳源码（`android-shell/`、`harmony/`）、`web/dist/`、`internal/webui/`、`internal/migrate/`、`internal/rpc/rpc.go`、P0 数据基线 §B、W-14 设计/inc1。

## 1. 版本范围（1.x 侧）

| 项 | Android 旧壳 | Harmony 旧网关壳 |
|---|---|---|
| 现网/归档可复算包 | `dist/v1.4.10/XDownload-1.4.10-android-arm64.apk`（versionName 1.4.10 / versionCode 1041000） | `dist/v1.4.10/XDownload-1.4.10-harmony.hap`（网关壳，WebUI 由网关提供） |
| 旧壳工作树 | `android-shell/app/build.gradle.kts:23-24` 已是 1.4.19 / 1041900 | `harmony/AppScope/app.json5` 已是 1.4.19 / 1041900 |
| W-19 热修目标 | 1.4.21 / 1042100（构建前线上复核 latest） | 1.4.21 / 1042100（同上） |
| 签名（覆盖安装前提） | 旧 Debug 证书 `77948686…a8d0`（v2 单方案） | 旧 Development 证书 `5be864bb…ac7dc` |
| 与 2.0 关系 | 独立版本线；1.4.21 < 2.0 Beta 2000000，同旧签名可覆盖到 Beta | 独立版本线；v2.0 鸿蒙保留网关模式（W-01 NO-GO），不新建原生 UI |

## 2. Android / EMUI API 与存储

| 维度 | 现状（代码实证） | W-19 口径 |
|---|---|---|
| minSdk / targetSdk / compileSdk | 26 / 34 / 35（`app/build.gradle.kts:15-20`） | 不变 |
| 引擎数据目录 | `filesDir/xdownload/`（`APPDATA=filesDir`），任务库 `db/tasks.json`（v2 envelope，兼容 v1 裸数组），下载默认 `downloads/` | 只读；导出经 WebUI RPC 取任务，不直接读文件 |
| 应用私有下载目录 | `filesDir/downloads/`（回传/私有落盘） | 已完成文件复制到 `<exportDir>/files/`；原文件保留 |
| 公共目录写入 | `DownloadStore` 走 MediaStore `Download/XDownload/`（API 29+，IS_PENDING），API 26–28 回退私有；**当前仅工具类，未接 UI，只平铺单层** | 扩展子目录 `Download/XDownload-export/<ts>/files/`；失败回退用户选择目录 |
| SAF / Picker | `XdShell.pickDownloadDir()` → `ACTION_OPEN_DOCUMENT_TREE` → `SafPathMapper` 映射为绝对路径；不申请读写权限；API 30+ 非 Download 目录写入探测失败时转 `MANAGE_EXTERNAL_STORAGE` 授权（`hasAllFilesAccess`/`requestAllFilesAccess`） | 复用 SAF 目录作为备选导出位置；`isWithin(treeRoot, target)` 校验；导出桥新增 |
| 已有导出能力 | **缺口**：无 tasks.json 导出、无文件复制/哈希/进度、无导出回调 | 新增最小桥方法（见执行单 §5） |
| WebView / WebUI | 加载本机引擎 `http://127.0.0.1:PORT/ui/`，WebUI 来自 so 内嵌 `internal/webui/dist`；改 WebUI 必须重跑 `build-engine.ps1` 再打包 | 新 WebUI（含 `migrate` 分组）随 so 进 APK；SO-STAMP 硬检 |

## 3. Harmony 旧壳（网关模式）

| 维度 | 现状（代码实证） | W-19 口径 |
|---|---|---|
| 形态 | ArkWeb 加载网关远端 WebUI（`Index.ets:942` `Web({src:this.webUrl})`）；无本地引擎、无本地任务库 | 任务/文件在网关；任务列表经网关 RPC（WebUI 既有 `aria2.tell*`/`getTaskDetail`）导出 |
| 本机数据 | 偏好 `xdownload_gateway`（gateway_url、rpc_token/secure_fallback）、`filesDir/downloads/`（回传文件） | 仅导出本机回传文件 + 任务 JSON；token/Asset/偏好不导出 |
| 桥能力 | `nxd.downloadTask/vibrate/getHaptic/setHaptic`（`Index.ets:958`）；仅写 `filesDir/downloads` | 需新增 `exportLegacy` 类桥方法 + `DocumentViewPicker`（`@kit.CoreFileKit`） |
| 存储权限 | `module.json5` 仅 INTERNET / GET_NETWORK_INFO / VIBRATE | 以 picker 用户授权写目录；直接写公共 Download 目录缺权限 → 缺口 |
| WebUI 入口 | 远端网关 WebUI；HAP 热修不改变远端页面 | 方案 A：网关部署同版 WebUI（需网关发布）；方案 B：壳 `runJavaScript` 注入入口（自包含，零原生 UI）。**待 LEAD 定** |
| 未配置网关时 | 显示原生网关配置页（cfgUrl + token），无 WebUI | 无网关任务可取；导出入口在 WebUI 内，未配置时不显示（任务在网关侧，属合理限制，需文案说明） |
| CH-B | W-01 NO-GO 后不再为 Go 嵌入申请 CH-B | W-19 默认零 CH-B 申请；真机确认是否另批由 LEAD 定 |

## 4. 任务类型 / 状态 / 已完成文件 / SHA 关联

| 项 | 旧任务 | 导出 `xdownload-legacy-export@1` | 2.0 导入（W-14 inc1） |
|---|---|---|---|
| 类型 | HTTP/HTTPS、FTP、HLS、BT/磁力、本地 `.torrent` | `kind` 仅 http/https/hls/magnet/bittorrent；**FTP 无枚举**、本地 `.torrent` 路径非合法 URL | `normalizeKind` 拒绝其他值（条目 fail）；BT`http(s)`/magnet 可；本地 `.torrent` 需先转 magnet（否则失败） |
| 状态 | 存储 `done/running/probing/merging/paused/error`；RPC 透出 `complete/active/paused/error` | `completed/downloading/paused/error`（缺省 paused） | 导入行一律 `paused`（`sourceStatus` 仅预览记录）；`downloading/paused` 无分段时标“无断点” |
| 链接 | `uris`（JSON 数组字符串） | `urls`（非空数组） | `uris`=URL JSON 数组；URL 含 userinfo/敏感 query → 条目 fail |
| 名称/输出 | `out` | `name`（必填）+ `savePathHint` | `out` 取 `savePathHint`/`name` 的 basename，剥 `..`/绝对路径/分隔符 |
| 大小/进度 | `total`/`done` | `totalBytes`/`completedBytes` | 非负且 completed≤total；`downloading` 仅保留进度信息，不自动续传 |
| 校验 | `fingerprint.sha256`（部分任务有） | `sha256`（64 hex，可省略） | 完成文件须在 `<exportDir>/files/<out>`、大小匹配且 SHA 一致才 `CompletedFileLinked`；**无 sha 即 `completed-sha-missing` → 降级 paused** |
| 其它字段 | `etag/last_modified/created_at/updated_at/finished_at/segments/selected_files` | 白名单含 `etag/lastModified/createdAt/updatedAt/finishedAt`；**不含 segments/selected_files/headers/proxy/指纹表** | 分段/BT 文件选择不随导出迁移（inc1 未实现）；`etag/lastModified` 保留（旧 RPC 未透出者省略） |
| 完成文件关联 | 私有目录原文件 | 复制到 `files/<out>` 并实算 SHA 写入 tasks.json；原文件/导出目录保留 | 只按 size/SHA 关联；不复制到 workDir（inc1 未实现，后续棒）；导出目录只读保留 |

## 5. 旧 `tasks.json` v1/v2 与导出格式差异（只读适配 vs 用户导入）

| 旧引擎 `tasks.json`（Android 内部） | `xdownload-legacy-export@1`（用户导入冻结契约） |
|---|---|
| v2 envelope `{schemaVersion:2,rows:[TaskRow]}`；兼容 v1 裸数组；`bak1..3` 回退 | 顶层 `{schema:"xdownload-legacy-export@1",exportedAt,appVersion,platform,mode,settings,tasks}`；未知字段拒绝 |
| 行字段：`id/uris/state/dir/out/total/done/etag/last_modified/created_at/updated_at/finished_at/segments/type/errorMessage/fingerprint/headers/proxy/headers_ref/proxy_ref/selected_files/...` | 任务白名单：`kind/urls/name/status/totalBytes/completedBytes/savePathHint/sha256/etag/lastModified/createdAt/updatedAt/finishedAt`；**无 id/dir/state/out/total/done/segments/headers/proxy** |
| 同签名覆盖安装由 2.0 内部只读适配器读（W-14 后续棒；设计 §1/§6 已定） | 卸载重装正式版后由用户经「从旧版导入」选择 `tasks.json`（W-14 `internal/migrate` 已实现解析/备份/暂存/切换/回退） |
| 可能含 headers/proxy/headers_ref/proxy_ref（H-03 已清明文） | 敏感键整批拒绝；导出端白名单构造，天然排除 |

## 6. 凭据排除（两端一致）

- 排除：请求头、Cookie、代理（含口令）、`auth/authorization`、登录 token、`rpc_token`/`gateway_token`/`engine_token`、`headers_ref`/`proxy_ref`、Asset/`secure_fallback`、`xd-shell.xml`、日志、网关 URL 的 token 参数。
- 允许：URL 本身（不含 userinfo/敏感 query）、文件名/大小/进度/SHA、`mode`、网关 host（仅 manifest.json）。
- 校验：W-14 递归敏感键扫描（规范键名）；导出端单测断言；导出 JSON 命中任一敏感键即整批失败（`E_SENSITIVE`）。

## 7. 导入 2.0 / W-14 兼容行为（`internal/migrate`）

- 默认：所有导入行 `state:"paused"`，不自动开始；用户显式选择才入队。
- 去重：批内 identity=`sha256(kind|排序 urls|name)` 取首条，其余 `skip-duplicate`；与活动库相同 identity 默认 `conflict`（`ask`），`skip`/`rename` 可选；无自动覆盖。
- 冲突：默认 `ask`，活动库字节不变并返回 `needs-decision`；`rename` 生成 `名称 (n)`/`out (n)`。
- 备份/标记：`DataDir/migration/backups/<id>/`、`staging/`、`state.json`（`migrated`/`failed`/`rolled-back`）；备份保留最近 2 份或 30 天内；导出目录逐字节只读保留。
- 失败：任一步失败恢复迁移前活动库字节；导出目录/备份保留；`failed` 可重跑。

## 8. 升级 / 覆盖安装 / 回滚路径

| 路径 | 步骤 | 验收 |
|---|---|---|
| 1.x → W-19 热修 | 同签名覆盖安装 1.4.21（versionCode 1042100 > 1041900/1041000） | 旧任务库/配置/下载文件保留；设置页出现迁移入口 |
| 1.x 热修 → 2.0 Beta | 同旧签名覆盖安装 Beta（versionCode 2000000） | 启动迁移（内部适配器读 v1/v2）；旧库备份保留；可 Rollback |
| 1.x 热修 → 2.0 正式版 | 导出 tasks.json+可选 files → 卸载旧版 → 安装 release 签名 2.0 → 从旧版导入 | 逐条预览/结果；无凭据；文件按 size/SHA 关联或明确失败；导出目录保留 |
| 回滚（热修） | 同签名覆盖回上一 1.x 包（旧包留存，releases 不删） | 旧数据与导出目录可用；入口消失；见 `w19-rollback.md` |
| 回滚（导入） | `migrate.Rollback`（成功/失败两态） | 活动库恢复为迁移前 SHA；备份与导出目录保留 |

## 9. 已知缺口 / 不支持项（如实，不假设）

1. Android 旧壳零现成导出能力（`MainActivity.kt` 无导出桥、无复制/哈希/进度）；`DownloadStore` 仅工具类未接 UI，且只平铺 `Download/XDownload/`。
2. Android API 30+ 写 SAF 非 Download 目录依赖 `MANAGE_EXTERNAL_STORAGE` 授权；MediaStore 路径仅 `Download/` 树。Harmony 旧壳零 picker/公共目录导出能力；`module.json5` 无存储权限；回传目录仅 `filesDir/downloads/`。
4. Harmony WebUI 由网关远端提供，热修 HAP 本身不更新远端页面；入口依赖选项 A（网关 WebUI 发布）或 B（壳注入 JS）。
5. 旧 RPC（`taskDetail`/`taskStatus`）未透出 `etag/lastModified/updatedAt/finishedAt`、HLS 类型字段；导出端按 `pieces_total`/URL 推断并省略缺失字段。
6. 完成文件关联要求任务 `sha256` 非空且导出 `files/<out>` 大小+SHA 一致；无 SHA 的完成任务降级 paused（预览会有 issue）。
7. 分段/BT 文件选择/断点续传不随导出格式迁移（inc1 边界）；`downloading` 任务导入后为 paused 的“无断点”待重加链接。
8. FTP 任务与本地 `.torrent` 路径任务不在冻结 kind 合法集合：FTP 条目 fail；`.torrent` 需先转 magnet，否则条目 fail（需 LEAD/W-14 口径确认）。
9. 鸿蒙未配置网关时不显示 WebUI 入口（无网关任务可取）；配置页无导出项。旧 1.x 发布脚本 `release.ps1` 白名单为桌面 8 件套，移动包不在内（见执行单 §9）。

## 10. 证据索引（只读核对）

- 冻结：`w14-migration-design.md:14-16`；`w14-migrate-go-inc1.md:26-31,48,54`；夹具 `fixtures/legacy-export-sample.TEST-ONLY.json`。
- 实现/旧壳/RPC：`internal/migrate/export.go:20-44,199-224,282-385,462-513`、`migrate.go`、`rollback.go`；`android-shell/.../MainActivity.kt:88-105,521-542,1077+`、`DownloadStore.kt:24-108`、`SafPathMapper.kt:48-96`；`harmony/.../Index.ets:536-650,775-790,942-958`、`module.json5`；`internal/rpc/rpc.go:542-560,1580-1727`。
- 版本：线上 check/version.txt 2026-12-20 22:44:32 +08:00；GitHub Release `v1.4.20`（id 481525537，published 2026-12-14T11:19:55Z，22:58 独立复核）；本地 `website/version.txt`、`dist/v1.4.20/`、`scripts/release-log.md:971-975`。
