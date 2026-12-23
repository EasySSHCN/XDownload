# Beta → Stable 判据对照（XDownload 2.0.0，2026-12-23）

> 对照：`coord/inbox/XDownload-重构.md` 2026-12-22 15:4x 报审稿段（Beta 判据五项 + Release 判据五项）。当前时点：2026-12-23 08:0x；Beta 分发上线：2026-12-22 19:1x。
> 状态口径：已达成 / 待 beta 期 / 等 LB / 未达成（待发布执行）。证据路径相对仓库根 `XDownload/`（`coord/` 为工作区根相对）。

## A. Beta 判据五项（对照 15:4x 报审稿）

| # | 判据 | 当前状态 | 证据指针 |
|---|---|---|---|
| B1 | P1 DEFERRED 清零（A-04、H-04-D1/D2、S-01-no-listen） | **已达成（按 LEAD 降级口径，待 beta 观测）**：H-04 D1/D2 JVM mock 已清；S-01-no-listen 已 closed；A-04 仍 STILL-DEFERRED，按 LEAD 16:1x 口径转 O1–O7 beta 观测，非 PASS | `mobile/docs/p2/beta-gate1-20261222.md:1-3,13-29`；`mobile/docs/p2/beta-obs-list-20261222.md:1-19`；`coord/inbox/XDownload-重构.md:1541,1603` |
| B2 | 需求池遗留三项：tracker UI / 真实 announce 通路 / 重试发布 UI | **已达成（代码侧；真机复验归 beta 期）**：tracker UI 与 retry 入口完成；announce 数据通路完备、真实 announce NOT_RUN（见 R3） | `mobile/docs/p4/leftovers-20261222.md:5-22`；`mobile/docs/p4/s2b2-retry-publish-20261222.md:7-10,19-30`；`coord/inbox/XDownload-重构.md:1606` |
| B3 | webhook 偶发测试加固 | **已达成**：根因在测试侧轮询（空文件瞬态），改内容出现判定；`-count=5` 三轮全 PASS，生产零改动 | `mobile/docs/p2/t3-webhook-harden-20261222.md:1-16` |
| B4 | Harmony 架构设计 + 接口先行（T4） | **已达成**：分层架构、nxd 桥接口、20 码/单测等价执行器、debug HAP、E2E7 P1–P5 PASS | `mobile/docs/p4/t4-harm-arch-20261222.md:1-30`；`mobile/docs/p4/t4-exec-cert-ready-20261222.md:8-13`；`mobile/docs/p4/e2e7-ch-b-20261223/confirm.md:1-7`；`coord/inbox/XDownload-重构.md:1624` |
| B5 | Beta 产物/证据入库（含 manifest.beta 实签件） | **已达成**：c1073ed/98cc469 打码入库；后续 003f79e/e58b553/3e44945、6600bce 入库；Beta APK f80256f0… 上线 | `coord/inbox/XDownload-重构.md:1605,1615,1624`；`docs/release/beta-2.0.0-20261222.md:8-28` |

**Beta 段结论**：5/5 已清（B1 为降级口径、B2 真机面待 beta 期），Beta 已上线；`ota/mobile/manifest.beta.json` + `.sig` 在盘，官网 beta 段已部署并回读，O1–O7 模板已初始化（无 LB 报障归档）。

## B. Release 判据五项

| # | 判据 | 当前状态 | 证据指针 |
|---|---|---|---|
| R1 | Beta 观测 ≥ 2 周 | **待 beta 期**。计时起点＝Beta 线上回读通过 2026-12-22 19:1x；最早到期 2027-01-05 19:1x | `docs/release/beta-2.0.0-20261222.md:20-28`；`coord/inbox/XDownload-重构.md:1607` |
| R2 | 累计 30+ 设备日 | **待 beta 期**。计时起点＝Beta 分发日 2026-12-22；按 1 设备日/日最早 2027-01-21；N 台并行按 30/N 天提前；当前无归档设备日数据 | `mobile/docs/p2/beta-obs/INDEX.md:6-19`；`coord/inbox/XDownload-重构.md:1626` |
| R3 | Beta 期问题清零：O1–O7 无功能级问题 + 遗留真机复验关闭 | **待 beta 期**。O1–O7 记录均为空模板（无 LB 上报）；announce/tracker UI/retry 真机复验、P3 终态通知有源复验列 beta 期；任一功能级问题修复+回归后才能 Release | `mobile/docs/p2/beta-obs-list-20261222.md:1-19`；`mobile/docs/p2/beta-obs/INDEX.md:6-12`；`coord/inbox/XDownload-重构.md:1624-1626` |
| R4 | 正式版发布链与证据：stable 构建/签名/OTA manifest/官网/双仓 Release/EVIDENCE=OK/回滚点 | **未达成（前置部分就绪）**：Android stable pin 已 pinned（6cc9197c…，release）；Harmony stable pin 仍 pending；仅有 beta manifest，无 stable APK/manifest；`version.json` 仍 stage=beta；官网 stable 段、双仓 Release、发布证据均未执行 | `ota/mobile/trust.json:5-18`；`ota/mobile/`（仅 manifest.beta*）；`mobile/version.json:3-13`；`mobile/docs/p4/w15-ota-inc3.md:45-56` |
| R5 | Harmony release cert / W-20 AGC 回填 + LEAD/LB 发布审批 | **等 LB**：AGC release profile 仍 version-code=2（旧 p7b），W-20 P1–P8 全未回填；release 证书指纹 f899f425… 已知但新 profile 未产出；发布需 LEAD/LB 批准 | `docs/手机端重构-AGC-profile变更核对清单-20261219.md:58-67`；`harmony/AppScope/app.json5:5-8`；`harmony/build-profile.json5:17-28`；`ota/mobile/trust.json:12-18,28-34`；`mobile/docs/p4/t4-exec-cert-ready-20261222.md:15-30` |

## C. 剩余硬门槛与时间线

**剩余硬门槛＝5 项（R1–R5）**。

- **R1（2 周）**：起点 2026-12-22 19:1x → 最早 2027-01-05 19:1x；之前不得提前宣称稳定版观测完成。
- **R2（30+ 设备日）**：起点 2026-12-22；1 台设备每日使用 1 日最早 2027-01-21；多台设备并行按实际累计（30 设备日）。
- **R3（问题清零）**：beta 全期持续；O1–O7 出现功能级问题即修复+回归；announce/tracker UI/retry/P3 终态通知真机复验关闭。
- **R4（发布链）**：R1–R3 满足后执行 stable 构建/签名 → manifest 实签 → 官网/双仓发布 → `release-evidence` 终局 `EVIDENCE=OK`；回滚点按 `rollback-2.0.0-20261223.md` 留存。
- **R5（证书/审批）**：关键路径在 LB——AGC release profile（versionCode 口径需先定）、p12/p7b/cer 回传、W-20 回填、LEAD/LB 发布批准。

> 口径提示：W-20 清单目标是 stable versionCode `2000000`，而 `harm-hap-prep-20261222.md:25` 采用 stable `2000100`（beta 占 2000000、预留 2000001–2000099）；R5 开工前须由 LEAD/LB 定版并同步清单/构建/OTA。
