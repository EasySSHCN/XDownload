# XDownload 2.0.0 发布说明（草案）

> 状态：草案（2026-12-23），未发布。适用 Android 2.0 原生壳与 HarmonyOS R1 网关壳；内容均据仓库文档（w13/w14/w15/s2b2/leftovers/p2 等），stable 证书与 Beta 观测尚未收口。

## 新增

- **Android 原生 2.0 壳**：Compose + Material 3、minSdk 29；任务列表/详情/新建/设置、四语言、浅色/深色/跟随系统；前台服务与 onTimeout、通知动作、通知权限引导、开机续传、空态/错误态/重试、引擎降级横幅与恢复、空闲退出、UI 绑定。
- **引擎 v2 契约**：schema v2 硬切 fail-closed（v1 请求回 v1 信封，非 v2 返回 `E_VERSION`）；20 个错误码；校验状态与 `E_CHECKSUM_MISMATCH`、任务级限速、`url.probe`、BT/magnet/FTP 接线、`selectFiles/update/reorder/retry`、详情连接/Tracker、`publishRetryable`。
- **任务导出与迁移**：1.x 过渡热修（1.4.21）导出 `xdownload-legacy-export@1` 任务 JSON 与已完成文件（只读、无凭据）；2.0 导入按预览→备份→暂存→原子切换→校验→`migrated` 执行；敏感键整批中止；导入默认 paused；冲突支持 ask/skip/rename；失败或成功后均可 Rollback；备份保留最近 2 份或 30 天内（取较大范围）。
- **OTA 更新链路**：Ed25519 签名 manifest + `.sig`、公钥指纹 pin、渠道 trust pin（stable release / beta debug/development）、防降级（versionCode ≤ 已装最大不提示）、`minVersion`、`rolloutPercent`、URL/主机/路径白名单与发布回读；OTA 工具 selftest 86/86。
- **多语言与主题**：zh-CN / zh-TW / en / ko 四语言词条；设计 tokens（26 色彩板、Light/Dark 各 16 语义色、间距/圆角/字型、48dp 触控下限），Android 资源与设计源零差异门禁。
- **Tracker 状态面**：任务详情新增 Tracker 状态区，状态取 `idle/working/error/disabled` 闭集并附聚合 hint；magnet `tr=` 作为静态兜底；无 per-tracker announce 统计时如实标注。
- **BT 多文件发布**：host target 多文件逐文件发布（私有 staging → open_write/拷贝/close_file 提交）；失败保留私有 staging、报 `E_STORAGE_COMMIT`、可“重试发布”；SAF 多文件降级为 MediaStore 相对路径或私有目录回退。
- **重试发布入口**：`task.action retrigger_publish` + `publishRetryable`；失败任务 retry 走 v2；动作进行中暂停/继续/重试/重试发布/删除统一禁用。
- **HarmonyOS R1 网关壳**：网关配对、RPC v2 信封、SSE resync/重连退避、WebUI 页面加载、分享/通知/旧版导出桥；E2E7 P1–P5 全 PASS（终态通知子项 PARTIAL，待 beta 期复验）。

## 变更

- **版本口径**：移动端版本单源 `mobile/version.json`；Beta 为 `2.0.0-beta` / `2000000`；正式版计划 `2.0.0` / `2000100`（预留 beta 迭代号段；需与 W-20 清单 `2000000` 口径最终对齐）。
- **签名策略**：Beta Android 沿用旧 Debug 证书 `77948686…`；正式版 Android 使用项目自建 release 证书 `6cc9197c…`；Harmony 正式版使用 release 证书 `f899f425…`（AGC profile 待 LB 更新）。1.x→2.0 正式版需卸载重装 + 导出/导入。
- **数据兼容**：导入/迁移后默认 paused；v2 增量键（`limitBps`/校验/元数据状态）旧版不识别；降级仅丢 v2 语义、不丢任务记录；迁移备份与导出目录只读保留。
- **构建口径**：Android 壳 `libxdengine.so` 仅由 `mobile/android/scripts/build-native.ps1` 产出（ENGINE_XD_SYMBOLS 八符号）；Harmony 由 `harmony/scripts/build-hap.ps1` 注入版本，release 缺材料 fail-fast `WAIT-CERT`。
- **架构变化**：Android 从旧 WebView 壳切到原生 Compose 壳；Harmony 保留网关壳路线（R1），不建原生本地引擎 UI。

## 修复

- BT magnet `task.add` 误走 HTTP 探查（改为 BT 分支；无 BT 管理器时返回明确错误，不再伪报 probe failed）。
- BT 监听默认值被误置 loopback（恢复生产端口语义；构造器记录 `BT-LOOPBACK-MODE` 以便发现回归）。
- UI “重试”误发 `resume`（改为 `task.action retry`，v2 路由）。
- BT 保存目录显示重复拼接（`saveDirDisplay` 去重，容器目录只显示 relPath）。
- webhook 偶发测试假阴性（测试侧改为内容出现才判定；生产代码零改动）。
- Tracker/重试发布 UI 与错误文案：20 码映射、动作中禁用、失败/空态提示。

## 已知限制

- **Harmony 证书未就绪**：`stable/harmony` 与 `beta/harmony` 证书 DER 均 pending（trust fail-closed），AGC release profile 仍 version-code=2，release HAP 未产出；Harmony 正式/内测渠道尚未开放。
- **Android 正式发布件未出**：stable APK、公共 `manifest.json` + `.sig`、官网 stable 段、双仓 Release 均未执行；Beta 包名为 `cn.xdownload.mobile.dev`，独立数据，不读取正式版数据。
- **API 差异未真机全覆盖**：A-04（API29/30/33/35、dataSync 6h/24h、onTimeout、开机/FGS、旧 URI 续写、权限撤销）转 beta 期 O1–O7 观测；出现功能级问题须修复+回归后才能 Release。
- **真机复验余项**：真实 announce 观测、tracker UI 真机、retry/retry_publish 真机、P3 终态通知有源下载；H-04 D1/D2 仅 JVM mock，设备 provider 异常路径待窗。
- **BT 限制**：多文件跨文件无原子性；SAF 多文件走降级路由；`retrigger_publish` 需手动触发；per-tracker announce 真实统计受上游 API 限制。
- **降级限制**：1.x 旧版不识别 2.0 新库；2.0 卸载回 1.x 后应用私有任务/断点/迁移备份随卸载丢失，公共目录已完成文件保留，旧任务需按导出 JSON 的链接/保存位置手工重建。
- **迁移限制**：迁移器不复制已完成文件到 `workDir`（仅按大小/SHA 校验关联）；旧导出不含凭据与续传分段，导入后需重新建立连接；旧真机样本（E-02/E-03/E-09）仍待补。
- **发布前提**：正式 stable 需满足 Beta 观测 2 周/30+ 设备日、O1–O7 无功能级问题、Harmony 证书与 W-20 回填、发布证据 `EVIDENCE=OK`、回滚演练与 LEAD/LB 批准；本草案不构成发布声明。
