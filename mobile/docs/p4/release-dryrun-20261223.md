# 2.0.0 发布门禁 dry-run 预演（2026-12-23）

> 性质：只读预演，不构建/不发布/不写 website/releases；脚本无外发网络。证据目录：`build/release-preflight-20261223/`。

## 脚本与用法
- `scripts/release-preflight-2.0.0.ps1`：按 R1–R5 与发布链前置逐项输出 PASS/WAIT/FAIL+判定逻辑+证据指针；正常 dry-run 恒 exit 0（只读）。
- 用法：`powershell -NoProfile -ExecutionPolicy Bypass -File scripts\release-preflight-2.0.0.ps1 [-AsOf "2026-12-23 10:39"] [-Root <仓库根>]`
- 自测：`... -SelfTest`（临时夹具覆盖 PASS/WAIT/FAIL 三态；本机 `SELFTEST=OK`，exit 0）。

## 当前输出摘要（2026-12-23 10:39，ASOF 以 preflight.txt 为准）
- `SUMMARY: PASS=4 WAIT=9 FAIL=0 TOTAL=13`；`GATE=NOT_READY`；dry-run exit 0。
- PASS(4)：stable/android pin（6cc9197c…，release，debugOnly=false，≠beta 77948686…）；CI 最新日志全绿（2026-12-21 22/22）；回滚预案在位；脱敏门禁命中工作区根 `scripts/check-desensitize.ps1`。
- WAIT(9)：R1 beta 计时（起点 2026-12-22 19:19，到期 2027-01-05 19:19）；R2 30+ 设备日（无归档，单台最早 2027-01-21）；R3 问题清零/真机复验（O1–O7 无归档行、announce NOT_RUN、E2E7 P3 PARTIAL）；stable/harmony 与 beta/harmony 证书 pending；version.json 仍 stage=beta/publicRelease=false；dist 产物 0/9；stable OTA manifest 未生成；LEAD/LB 批准记录未见。
- FAIL：无（第⑧项兼容 `scripts/check-desensitize.ps1` 与 `scripts/desensitize-exe.ps1` 两路径，任一在位即 PASS）。

## WAIT 解除条件
- R1：到 2027-01-05 19:19（按 19:1x 上限）后重跑；R2：归档 ≥30 设备日到 `mobile/docs/p2/beta-obs/device-days.json`（按单台/日保守基线最早 2027-01-21，仍须留档）。
- R3：O1–O7 按项归档观测、关闭 announce/tracker/retry 真机复验与 E2E7 P3 PARTIAL，无未决功能问题。
- Harmony：LB 回填 W-20 release/development 证书并 pin，待 trust 两项 pinned 后转 PASS。
- version：正式切版置 stage=stable、publicRelease=true；dist：补齐 `dist/v2.0.0` 4 件与 `dist/mobile/v2.0.0` 5 件；OTA：生成 stable manifest.json + .sig。
- 批准：落档 `mobile/docs/p4/release-approval-2.0.0.md`（APPROVED）或 `docs/release/` 同名记录；脱敏：已 PASS（命中工作区根 `scripts/check-desensitize.ps1`）。
- 每项判定逻辑见脚本输出 `logic:` 行；完整输出 `build/release-preflight-20261223/preflight.txt`、`summary.json`。

## 证据留存
- `build/release-preflight-20261223/`（preflight.txt / preflight.exit.txt / selftest.txt / selftest.exit.txt / summary.json / origin-check.txt / origin-check.json）按 build 产物口径**不入库、本地留存**；复现：`powershell -NoProfile -ExecutionPolicy Bypass -File scripts\release-preflight-2.0.0.ps1 -AsOf "2026-12-23 10:39" | Out-File -Encoding utf8 build\release-preflight-20261223\preflight.txt`（dry-run exit 0；`-SelfTest` 输出 `SELFTEST=OK` exit 0）。

## 附：origin 复核（2026-12-23，ls-remote exit 0）
- `git ls-remote origin main` = `63dd1a3f73ef236e106ac96987a79b17798802ee`；与本地 `HEAD` `370e78fc73c05ed16bec7b1f32511509a206d53b` 不一致（分支 ahead 243/behind 20）；与本地 `refs/remotes/origin/main` 一致。证据：`build/release-preflight-20261223/origin-check.txt`。
