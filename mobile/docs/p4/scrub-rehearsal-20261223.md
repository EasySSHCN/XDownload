# 公开件路径清洗预演（2026-12-23，离线干跑）

- 工具：`scripts/scrub-paths.ps1`（支持 `-DryRun`，已实测；只读预演，未改被扫文件、未 commit/push、未连真机/未碰 website 与 coord、零外发）。
- 范围：`docs/`（.md 125、.txt 65）、`mobile/docs/p4/`（.md 87，其中 12-22 起 md 58；.txt 153）、`AGENTS.md` 1。
- 扫描：文本文件 377 个（.md 213 + .txt 164）；.txt 跳过 53 个（含 NUL 或 >8MB），1 个被占用未扫（`mobile/docs/p4/bt-e2e-r3-20261222/logcat-tracker.txt`，设备日志，非文档）。
- 命中：**19 文件 / 28 行 / 31 处**（.md 12 文件·21 行·21 处；.txt 7 文件·7 行·10 处）；dry-run 报 `SCRUB=FAIL residue=45/18` 属预期（未落盘替换，复扫见原文）。
- 分布：`docs/` 18 文件；`mobile/docs/p4/` 1 文件（`w15-ota-inc3.md` 旧文档）；58 个新 md 0 命中；`AGENTS.md` 0 命中。

## 命中清单（文件:命中行数 [行号]，不含原文）
- docs/dev/R-20261128-017-实施报告.md:1 [41]；docs/dev/R-20261129-006-实施报告.md:1 [54]；docs/release/push-inc-20261222.md:2 [6,13]；docs/release/push-inc2-20261222.md:1 [2]
- docs/release/release-1.4.21-20261221.md:2 [16,36]；docs/release-prep-v1.4.19.md:1 [14]；docs/RELEASE-v0.2.0-beta.md:1 [7]；docs/RELEASE-v1.0.0-beta.md:1 [4]
- docs/release-v1420-执行单-20261214.md:3 [131,136,139]；docs/status-20261212-night.md:1 [15]；docs/手机端重构-P0证据-签名与数据基线-20261219.md:6 [16,39,41,42,52,53]
- mobile/docs/p4/w15-ota-inc3.md:1 [27]
- docs/chd-smoke-20261213/smoke-run1.txt:1 [10]；docs/f8-evidence/harmony/0-sha.txt:1 [4]；docs/f8-evidence/harmony/d1-pre-sha.txt:1 [1]；docs/f8-evidence/harmony/d3-tellstopped.txt:1 [1]；docs/f8-evidence/harmony/w19-task.txt:1 [1]；docs/f8-evidence/harmony/x19-install.txt:1 [1]；docs/f8-evidence/harmony/x19-task.txt:1 [1]

## 建议处理（真实用户名只经环境变量，不落盘）
```powershell
$env:XD_SCRUB_USER = Read-Host 'local user token'   # 仅当前会话；不写脚本/文档/仓库
$files = @(Get-ChildItem docs -Recurse -File -Filter *.md) + @(Get-ChildItem mobile/docs/p4 -Recurse -File -Filter *.md) + @(Get-Item AGENTS.md)
.\scripts\scrub-paths.ps1 -Paths $files.FullName -DryRun   # 预演：残留属预期，exit 1
.\scripts\scrub-paths.ps1 -Paths $files.FullName           # 去 -DryRun 回写；要求 SCRUB=OK (exit 0)
```

- 若 .txt 也作公开件：同法把 `-Filter *.txt` 清单一并传入；`logcat-tracker.txt` 需先停写；回写前后保留差异复核，之后复跑 dry-run 应 0 命中。
- 工具差异：支持 `-DryRun`，但仅输出每文件替换数、无行号；本表行号由只读等效扫描（同 3 条模式）取得，全程未打印敏感原文。
