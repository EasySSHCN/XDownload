# W-19 回滚 / 失败恢复（1.x 过渡热修）

> 日期：2026-12-20 ｜ 性质：设计/演练清单，本棒不改代码、不发布 ｜ 依据：`XDownload/AGENTS.md` 构建产物保护红线、`scripts/release.ps1` 证据链、W-14 回退设计（`w14-migration-design.md:27-35`、`w14-migrate-go-inc1.md:38-39,50,61`）。

## 1. 变更前备份 / 旧包留存策略

- `releases/`、`软件端/` 一律不删；清理旧版本前先复制到 `XDownload/releases-backup/`（不存在则新建）或外部受控备份目录，逐文件登记 size/SHA-256/来源版本。
- W-19 代码改动前：记录基线提交（`git -C XDownload rev-parse HEAD`）与工作树状态；对将改文件（`android-shell/.../MainActivity.kt`、`DownloadStore.kt`、`harmony/.../Index.ets`、`web/dist/app.js`、`web/dist/locales/*.json`、`android-shell/.../libxdengine.so`、`BUILD-MANIFEST.md`）留存只读副本到受控备份目录；本棒零改动基线即当前工作树。
- 发布前留存旧包：上一已发布 1.x APK/HAP（同签名、可覆盖回退）与 `SHA256SUMS.txt`/`MOBILE-ARTIFACTS.md` 副本，路径建议 `XDownload/releases-backup/v1.4.21-pre/`，记录证书指纹与 versionCode。
- 构建产物：先构造新目录再切换；构建 APK 必须带 `:app:clean`（防 so 换新后的脏 APK）；新 so 入库前登记 `BUILD-MANIFEST.md`（sha256+size+mtime+命令+源提交）。
- 发布后回滚包保留期：至少覆盖到 2.0 正式版发布后 30 天（与 W-14 备份保留口径对齐）。

## 2. 导出目录 / 临时状态 / 标记

- 导出目录（用户数据）：`Download/XDownload-export/<yyyyMMdd-HHmmss>/`（Android MediaStore/SAF）或 picker 选定目录下 `XDownload-export-<ts>/`（Harmony）；内含 `tasks.json`、`manifest.json`、`files/<out>`。
- 临时标记：写入用 `*.part` / MediaStore `IS_PENDING=1`；正式名只在写完校验后出现；未完成导出目录无 `tasks.json` 或 `manifest.json` 标 `complete:false`。回滚/清理只清临时件，保留已完成导出目录。
- 迁移标记（2.0 侧）：`filesDir/engine/migration/state.json`（`phase: preflight/backed-up/staging/committing/verifying/migrated/failed/rolled-back`）；`backups/<id>/backup-manifest.json`、`backups/<id>/active/tasks.json`、`history/state-*.json`。
- 回滚/恢复时只操作：应用包、应用私有迁移库/标记、备份；**用户导出目录只读保留**，不删除、不改写。

## 3. 失败回滚路径

### 3.1 构建/发布前失败（未上线）
- 中止发布；删除/隔离本次新构建中间产物（releases 既有归档保留）；`dist/mobile/v1.4.21` 未完成则整目录移到 `media-dev/` 或受控临时目录；源码回退到基线提交（逐文件反向应用本次 diff，或 `git checkout <基线> -- <改动文件>`，不动 ignored 产物）。
- 旧 `main`/tag/线上 latest 未变，无需用户侧动作。

### 3.2 发布后发现问题（已上线 1.4.21）
- **触发即停**：停止后续节点/下线新包下载链接；`release-log.md` 追加回滚记录（时间/版本/原因/证据）。
- 用户侧回滚：在官网/发布说明给出上一 1.x 包（同旧签名、versionCode 低于 1042100）供覆盖安装；覆盖安装后旧任务库/配置/下载文件保留，导出目录保留；1.4.21 新入口消失。
- 线上：恢复上一版 `website/releases` 下载与 `version.txt`/OTA 清单（按旧发布链回读验证）；`dist/mobile/v1.4.21` 与 `website/releases/v1.4.21` 移至回滚归档目录，不静默删除。
- 已完成导出：用户已导出的 `tasks.json`/`files/` 保持原样，仍可被 2.0 导入（格式冻结向前兼容）；导出文件损坏/缺文件时导入侧逐条报错，原文件保留。

### 3.3 2.0 导入失败/迁移后回滚（W-14 已实现）
- 迁移任一步失败：活动库恢复迁移前字节并校验 SHA；迁移前无活动库则移除新库；写 `state.json` `failed`（含 stage/errorCode/restored）；备份与导出目录保留；`failed` 可重跑。
- 迁移成功后回滚：`migrate.Rollback`（`internal/migrate/rollback.go`）恢复 `backups/<id>/active/tasks.json` 并校验 `previousStoreSha256`；活动库已被改动则报 `E_CONFLICT_WITH_NEW_STORE` 并保持原样；旧 state 归档到 `history/`，写 `rolled-back`；备份与导出目录保留。
- 导出端回滚（W-19）：入口/桥方法为增量改动，回退=安装上一版旧壳；已导出文件不受影响（只读保留）。

## 4. 验证与演练清单

- 备份校验：旧包/旧 so/清单副本逐文件 SHA-256 与原件一致；备份清单回读通过。
- 回滚演练（主机侧，合成数据）：
  1. 模拟发布后回滚：安装 1.4.21 → 覆盖安装 1.4.20/1.4.19 旧包 → 旧任务/设置/文件保留、入口消失；
  2. 导出目录保留验证：回滚前后 `tasks.json`/`manifest.json`/`files/` 逐字节一致；
  3. W-14 `Rollback` 单测复跑：`go test -count=1 -run 'Test[CG]' ./internal/migrate/`（成功回退/失败回退）；
  4. 损坏导出：截断 JSON/缺文件/敏感键注入 → 导入逐条失败、原导出目录哈希一致；
  5. 空间不足：目标空间不足开始前提示，零半成品正式文件。
- 真机演练（CH-A 另批；本棒不申请）：
  - 覆盖安装保数据 → 导出 → 卸载 → 2.0 导入 → 回滚到旧包；窗口收尾按 `XDownload/AGENTS.md`（正式包 `pm clear` 保留，测试包卸载，回桌面，释放通道）。
  - CH-B 真机演练是否另批由 LEAD 定（默认零 CH-B）。

## 5. 发布前 / 发布后回读

- 发布前：`git status` 确认改动文件清单与基线；`SHA256SUMS.txt` 复算逐文件匹配；APK 用 `apksigner verify --print-certs` 核对旧 Debug 证书 `77948686…` 与 versionName/versionCode；HAP 用 `scripts/hap-verify.ps1` + 证书指纹 `5be864bb…`；APK 内 `lib/arm64-v8a/libxdengine.so` 与入库 so 哈希一致；WebUI 版本戳与 1.4.21 一致。
- 发布后：`scripts/release-evidence.ps1 -Version 1.4.21` 末行 `EVIDENCE=OK`；`scripts/verify-site-release.ps1` 本地/线上 PASS；线上 `version.txt`、`/v1/update/check`、`website/releases/v1.4.21` 下载回读大小+SHA 一致；`release-log.md` 记录完整；`dist/mobile/v1.4.21`、`MOBILE-ARTIFACTS.md`、`BUILD-MANIFEST.md` 三处哈希一致。
- 回滚后：同上回读上一版本；回滚记录含触发人/时间/原因/影响面/保留物路径。

## 6. 回滚触发条件 / 责任人

| 条件 | 动作 | 责任/审批 |
|---|---|---|
| 覆盖安装丢数据/崩溃/入口异常/导出 JSON 含凭据或不可解析 | 立即停止发布并回滚 | 项目负责人提议；**LEAD/LB 发布审批** |
| 1.x 证据链任一 `EVIDENCE=FAIL`、证书/版本不符 | 中止发布，不进入 8/9/9/9 | 发布执行方；LEAD 复核 |
| 2.0 导入大面积失败/文件错配/活动库损坏 | 停 2.0 导入，`Rollback` 恢复 | 项目负责人；LEAD 决策 |
| 线上下载/OTA 回读不一致 | 回退线上版本并重跑证据 | 发布执行方；LEAD 审批 |
| 导出目录损坏/空间不足（用户侧） | 提示重导；原目录保留 | 用户；产品文案引导 |

- 责任人：W-19 实现棒负责回滚脚本/清单与演练证据；发布审批与对外回滚决策归 **LEAD/LB**；任何回滚操作留痕 `scripts/release-log.md` 与 `coord/inbox/XDownload-重构.md`。
