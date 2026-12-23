# XDownload 2.0.0 回滚预案（2026-12-23）

> 性质：发布前预案，未执行；回滚决策归 LEAD/LB，操作留痕 `scripts/release-log.md` 与 `coord/inbox/XDownload-重构.md`。参照 `mobile/docs/p4/w19-rollback.md`、`docs/release/release-1.4.21-20261221.md:47-50` 回滚点格式。

## 1. 发布链回滚点（发布前必须留存）

- **官网**：`scripts/deploy-website.ps1` 对被覆盖文件逐个备份 `*.bak-<TS>`（1.4.21 实测 `/www/wwwroot/xdownload.cn/*.bak-202612220006` 10 件；beta 段备份 `download.html.bak-beta-20261222-185315`）。回滚＝按 `.bak-<TS>` 还原 `version.txt`、`versions/latest.json`、`changelog.html`、下载页；重跑 6/9、7/9 门禁与线上五要素回读；新文件移入回滚归档，不静默删除。
- **OTA（桌面网关 + 移动）**：`scripts/regen-ota.ps1` 备份 `releases/versions/latest.json.bak-<TS>`；移动 `ota/mobile/manifest.json` + `.sig` 发布前备份为 `.bak-<TS>`（首次 stable 无旧件则记录“无旧 stable”）。回滚＝还原上一版已签 manifest/.sig，或撤下 stable manifest 保留 beta；重跑 verify/readback。
- **双仓 Release**：先停官网下载与 stable manifest，再经 LEAD/LB 批准撤回 GitHub/Gitee Release（`gh release delete v2.0.0 --repo EasySSHCN/XDownload --yes`；Gitee 按 release id 删除）并删除双端 tag；`dist/v2.0.0`、`软件端/v2.0.0`、`releases-backup/v2.0.0-pre/` 保留不删；写 release-log。
- **本地留存**：`releases/`、`软件端/` 一律不删；清理前复制到 `releases-backup/`，逐文件登记 size/SHA-256/来源；旧 1.x APK/HAP、`SHA256SUMS.txt`、证书指纹、versionCode 归档 `releases-backup/v2.0.0-pre/`，保留至少 30 天。

## 2. 客户端降级策略

- **Android Beta（`cn.xdownload.mobile.dev`，Debug 签名，独立包名）**：直接卸载 beta；正式 1.x/2.0 包不受影响；beta 私有数据随卸载清除，公共下载文件保留。
- **Android 2.0 stable → 1.x**：包名相同但 release 证书 `6cc9197c…` 与旧 Debug `77948686…` 不同，系统按签名冲突中止安装。路径＝记录任务/保存位置（保留 1.x/W-19 导出包）→ 卸载 2.0 → 安装 1.4.21/1.x 旧包（旧签名）→ 空库启动 → 按导出 JSON 的链接/保存位置手工重新添加；旧版不读 2.0 新库；2.0 私有任务库/断点/迁移备份随卸载丢失，公共目录已完成文件保留。
- **Android 2.0 Beta 内部回滚（同签名）**：`migrate.Rollback` 恢复迁移前活动库（`internal/migrate/rollback.go`；要求活动库未被改动，否则 `E_CONFLICT_WITH_NEW_STORE`；备份/导出目录保留）。
- **Harmony**：2.0 release HAP 与旧 1.x 签名不同，回滚需卸载重装旧 1.x HAP（网关壳）；旧版不读 2.0 私有数据，重填网关地址/RPC Token，公共下载文件保留，旧导出包保留。
- **OTA 降级**：客户端按已装最大 versionCode 防降级；服务端下发更低版本不会提示。回退只能人工安装旧包，不依赖 OTA。

## 3. 触发条件与责任

| 条件 | 动作 | 责任/审批 |
|---|---|---|
| 覆盖安装丢数据/崩溃/入口异常/导出含凭据或不可解析 | 立即停发并回滚 | 项目提议；LEAD/LB 审批 |
| `EVIDENCE=FAIL`、证书/版本不符、OTA 回读不一致 | 中止发布，恢复上一版并重跑证据 | 发布执行方；LEAD 复核 |
| Beta 期 O1–O7 或真机复验出现功能级问题 | 停在 beta，修复+回归后再评估 Release | 项目；LEAD 决策 |
| 回滚完成 | 记录触发人/时间/原因/影响面/保留物路径 | 发布执行方；更新 release-log 与 inbox |

## 4. 测试验证回滚点清单

- [ ] 备份校验：官网 `.bak-*`、OTA `latest.json.bak-*`、移动 manifest `.bak-*`、双仓 Release/tag 记录逐件 SHA-256 与回读。
- [ ] `go test -count=1 -run 'Test[CG]' ./internal/migrate/`（成功回退/失败回退）。
- [ ] 迁移 A–E 夹具：正常/损坏/空间不足/中断/回滚；导出目录逐字节不变（`w14-migrate-go-inc1.md` §7）。
- [ ] 损坏导出/敏感键注入：逐条失败、原导出目录哈希一致、无静默丢任务。
- [ ] OTA 回滚演练：低版本 manifest verify 被 DOWNGRADE 拦截（exit 10）；还原旧 manifest+.sig 后 verify/readback exit 0。
- [ ] 发布链回滚演练（主机侧合成）：还原官网备份→门禁 PASS→恢复 stable manifest 前件→证据 `EVIDENCE=OK`。
- [ ] 真机回滚点（另批窗，禁真机）：1.4.21 覆盖→导出→2.0 导入→回滚旧包；CH-A/CH-B 收尾按 AGENTS 规范。
- [ ] 每次发布前留存：旧 1.x 包、SHA256SUMS、证书指纹、versionCode、官网/OTA 备份文件名与时间戳。
