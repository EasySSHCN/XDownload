# XDownload 2.0.0 正式发布准备包（2026-12-23）

> 范围：全离线文档/SOP；未 commit/push、未真机、未发布、未碰 website/coord、零外发网络。当前时点 2026-12-23 08:0x。

## 四件产物索引

| # | 产物 | 路径 | 结论/用途 |
|---|---|---|---|
| 1 | Beta→Stable 判据对照表 | `mobile/docs/p4/beta-to-stable-2.0.0-20261223.md` | Beta 五项 5/5 已清（含降级口径）；Release 五项 0/5；剩余硬门槛 5；2 周/30 设备日起点与到期日 |
| 2 | 2.0.0 发布说明/变更日志草案 | `mobile/docs/p4/release-notes-2.0.0-draft.md` | 自 1.x 重构主变更（原生壳/引擎 v2/迁移/OTA/多语言/主题/Tracker/BT 多文件/重试发布），分新增/变更/修复/已知限制 |
| 3 | 2.0.0 回滚预案 | `mobile/docs/p4/rollback-2.0.0-20261223.md` | 官网 `.bak-*`/OTA manifest/双仓 Release 撤回/客户端降级与数据口径 + 回滚演练清单 |
| 4 | W-20 / Harmony cert 就绪核对 | `mobile/docs/p4/cert-ready-20261223.md` | 清单逐项已填/仍空、trust 双 pending 对应、pin 一条命令、cert 到位后 ≤5 步 |

## 核心结论

- **发布就绪度：50%**（按 Beta 5 项 + Release 5 项等权：Beta 5/5、Release 0/5；Android release pin、OTA 工具 86/86、beta 出包与官网 beta 段等工程前置已就绪，但不构成 Release 判据达成）。
- **剩余硬门槛：5 项**（R1–R5，见判据对照表）：R1 Beta≥2 周；R2 30+ 设备日；R3 Beta 问题/遗留真机复验清零；R4 stable 产物/签名/OTA/官网/双仓/EVIDENCE=OK；R5 Harmony cert/W-20 回填 + LEAD/LB 发布批准。
- **时间线**：Beta 起点 2026-12-22 19:1x → R1 最早 2027-01-05 19:1x；R2 按 1 设备日/日最早 2027-01-21（N 台并行 30/N 天）；R3 持续至发布；R4 在 R1–R3 后执行；R5 为当前关键路径（等 LB）。
- **当前阻塞/口径**：Harmony `stable/harmony`、`beta/harmony` 均 pending（`ota/mobile/trust.json`，fail-closed）；W-20 P1–P8 全未回填；stable versionCode 在 W-20 为 `2000000`、在 harm-hap 为 `2000100`，需 LEAD/LB 先定版；`mobile/version.json` 仍 stage=beta。
- **下一步（按序）**：① LB 回填 AGC profile/p12/p7b/cer 并定 versionCode 口径；② beta 期按 O1–O7 归档报障、补真机复验（announce/tracker UI/retry/P3 终态通知）；③ R1/R2/R3 满足后执行 stable 构建/签名/OTA/官网/双仓发布与回滚演练，终局 `EVIDENCE=OK`。
