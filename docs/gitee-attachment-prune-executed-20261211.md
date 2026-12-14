# Gitee 附件清理执行记录（2026-12-11）

> 授权：LEAD「准删」+ LB 21:00 批准。前置清单见 `docs/gitee-attachment-prune-plan-20261211.md`。

## 执行前

- 仓库 `easyssh/XDownload` 共 35 个 Release，附件总量 **1,070,857,050 B ≈ 1.07 GB**（配额 1 GB，已满）。

- 21 个拟删项逐项校验本地备份：**local_backed = 21/21**（均在 `软件端/` 归档），无“无备份硬删”。

## 实际删除（21/21 HTTP 204）

| tag | 附件 | 字节 |
|---|---|---:|
| v1.2.6 | `XDownload-1.2.6-win32-x64-portable.zip` | 8,313,449 |
| v1.2.6 | `XDownload-src-1.2.6.tar.gz` | 8,536,184 |
| v1.2.8 | `XDownload-1.2.8-win32-x64-portable.zip` | 8,382,415 |
| v1.2.9 | `XDownload-1.2.9-win32-x64-portable.zip` | 8,382,778 |
| v1.2.10 | `XDownload-1.2.10-win32-x64-portable.zip` | 8,385,336 |
| v1.3.0 | `XDownload-1.3.0-win32-x64-portable.zip` | 8,401,266 |
| v1.3.1 | `XDownload-1.3.1-win32-x64-portable.zip` | 8,422,848 |
| v1.3.2 | `XDownload-1.3.2-win32-x64-portable.zip` | 8,439,719 |
| v1.3.3 | `XDownload-1.3.3-win32-x64-portable.zip` | 8,440,686 |
| v1.3.4 | `XDownload-1.3.4-win32-x64-portable.zip` | 8,440,993 |
| v1.3.8 | `XDownload-1.3.8-win32-x64-portable.zip` | 8,444,530 |
| v1.3.9 | `XDownload-1.3.9-win32-x64-portable.zip` | 8,449,179 |
| v1.3.10 | `XDownload-1.3.10-win32-x64-portable.zip` | 8,449,384 |
| v1.4.0 | `XDownload-1.4.0-win32-x64-portable.zip` | 9,321,115 |
| v1.4.1 | `XDownload-src-1.4.1.tar.gz` | 81,286,585 |
| v1.4.3 | `XDownload-1.4.3-portable.exe（重复副本）` | 31,545,856 |
| v1.4.3 | `XDownload-1.4.3-portable.exe.sig（重复副本）` | 128 |
| v1.4.3 | `XDownload-src-1.4.3.tar.gz` | 81,448,912 |
| v1.4.6 | `XDownload-1.4.6-win32-x64-portable.zip` | 11,409,356 |
| v1.4.6 | `XDownload-src-1.4.6.tar.gz` | 48,915,860 |
| v1.4.7 | `XDownload-1.4.7-win32-x64-portable.zip` | 11,409,239 |

**释放合计：384,825,818 B ≈ 367.0 MiB**；删除后总量 **686,031,232 B ≈ 654 MiB**。

红线遵守：未删除任何 tag、未删除 Release 记录、未改动仓库代码/历史；v1.4.10 及更早版本的 **exe + sig 全部保留**。

## 补传与校验（顺序 exe → SHA256SUMS → latest.json，全部 HTTP 201）

| Release | 附件 | 字节 | 回读 |
|---|---|---:|---|
| v1.4.13（id 1438333） | `XDownload-1.4.13-portable.exe` | 33,892,352 | API attach_files 命中 |
| v1.4.13（id 1438333） | `SHA256SUMS.txt` | 283 | API attach_files 命中 |
| v1.4.13（id 1438333） | `latest.json` | 498 | API attach_files 命中 |
| v1.4.14（id 1438666） | `XDownload-1.4.14-portable.exe` | 33,892,864 | API attach_files 命中 |
| v1.4.14（id 1438666） | `SHA256SUMS.txt` | 283 | API attach_files 命中 |
| v1.4.14（id 1438666） | `latest.json` | 498 | API attach_files 命中 |

**下载复算**：v1.4.14 exe 33,892,864B `d9bdfd0d…4bf2`；v1.4.13 SUMS `139d55c4…`、latest `a8b25bba…`；v1.4.14 SUMS `b9119a16…`、latest `16f2d391…` —— 均与本地一致。

**清理后**：总量 **753,818,010 B ≈ 718.9 MiB**，配额余量 ≈ 304 MiB。

## 回退

- 被删 21 件均有本地备份（`软件端/` 归档），可原样重传；
- tag 与 Release 记录未动，Gitee Release 正文保留“完整下载以官网/GitHub 为准”声明。

## 删除日志（attach id 可追溯，全部 HTTP 204）

| attach_id | tag | 文件名 |
|---:|---|---|
| 3881672 | v1.2.6 | `XDownload-1.2.6-win32-x64-portable.zip` |
| 3881673 | v1.2.6 | `XDownload-src-1.2.6.tar.gz` |
| 3933139 | v1.2.8 | `XDownload-1.2.8-win32-x64-portable.zip` |
| 3938135 | v1.2.9 | `XDownload-1.2.9-win32-x64-portable.zip` |
| 3944434 | v1.2.10 | `XDownload-1.2.10-win32-x64-portable.zip` |
| 3945203 | v1.3.0 | `XDownload-1.3.0-win32-x64-portable.zip` |
| 3956590 | v1.3.1 | `XDownload-1.3.1-win32-x64-portable.zip` |
| 3967880 | v1.3.2 | `XDownload-1.3.2-win32-x64-portable.zip` |
| 3968102 | v1.3.3 | `XDownload-1.3.3-win32-x64-portable.zip` |
| 3968223 | v1.3.4 | `XDownload-1.3.4-win32-x64-portable.zip` |
| 3979176 | v1.3.8 | `XDownload-1.3.8-win32-x64-portable.zip` |
| 3985867 | v1.3.9 | `XDownload-1.3.9-win32-x64-portable.zip` |
| 3986231 | v1.3.10 | `XDownload-1.3.10-win32-x64-portable.zip` |
| 3999509 | v1.4.0 | `XDownload-1.4.0-win32-x64-portable.zip` |
| 4029289 | v1.4.1 | `XDownload-src-1.4.1.tar.gz` |
| 4042731 | v1.4.3 | `XDownload-1.4.3-portable.exe（重复副本）` |
| 4042732 | v1.4.3 | `XDownload-1.4.3-portable.exe.sig（重复副本）` |
| 4042840 | v1.4.3 | `XDownload-src-1.4.3.tar.gz` |
| 4054601 | v1.4.6 | `XDownload-1.4.6-win32-x64-portable.zip` |
| 4054561 | v1.4.6 | `XDownload-src-1.4.6.tar.gz` |
| 4057455 | v1.4.7 | `XDownload-1.4.7-win32-x64-portable.zip` |

备份核验：删除前 21/21 本地有副本；删除后另存异盘 `O:\XDownload-archive\gitee-pruned-20261211\`（逐文件 sha256 双向比对 21/21 一致）。

## 备份保真复核（字节级）

> **如实结论（2026-12-11 21:5x）**：本地备份与 Gitee 附件**不是逐字节同一批**（4 件大小不同：src-1.2.6 −8,223,248B、1.2.6-zip +47,718B、1.2.8-zip −18,298B、1.3.0-zip +21,482B）——**回退只保证“文件存在/可重传”，不保证与已删原附件逐字节相同**；其中 `XDownload-src-1.2.6.tar.gz` 本地为完整 slim 重打包（312,936B，非截断）、远端为 fat 包（8,536,184B），且 GitHub 无该资产 → **该件字节级回退不可用**。

> **⚠ 可信度原则（2026-12-11 立，本节及本节全部结论的最高判据）**
> **归档位（`软件端/`）与构建位（`dist/`）都不能默认可信——两者都可能是重建/中间产物（实证：v1.4.3 exe 同尺寸不同字节，`dist` 为中间构建；v1.2.8 zip `软件端` 被覆盖而 `dist` 才是正本）。唯一裁决 = 与发布侧双向匹配：文件 size+sha256 必须同时匹配 (a) 已发布清单 `SHA256SUMS.txt`/`latest.json` 与 (b) 远端 Release 附件 digest（GitHub 用 API digest，Gitee 用下载复算）。两侧仅一侧匹配 → 判"来源存疑"，不得作为重传/发布源。**
> 落地实现：`scripts/release-evidence.ps1` 已内置 `[清单校验]`/`[rebuilt 判定]`/`[rebuilt-after-release 标记]`/`[BASELINE-OK·NOT-BASELINE 显式判定]`/`[OTA 一致性]` 与 `EVIDENCE=OK|FAIL` 终局，`EVIDENCE=FAIL` 视为发布未完成。

### 两个反例（同一条原则的两个方向，缺一即判错）

| 反例 | 被推翻的错误假设 | 实证 | 正确取法 |
|---|---|---|---|
| `v1.2.8` `*-portable.zip` | 「**归档位一定对**」 | `软件端\v1.2.8\产物\` 与由它克隆的 `O:\` 副本为 8,364,117 B / `41209c9a36de…`，**与 Gitee 申报 8,382,415 B 及 GitHub digest `c1849267edfb…` 双不符**；且该目录自身 `SHA256SUMS.txt` 写的是 `c1849267…`（自相矛盾，说明被后续重建覆盖过） | 取 `dist\v1.2.8\` 的 **8,382,415 B / `c1849267…d1719`**（Gitee 申报字节 + GitHub digest 双匹配） |
| `v1.4.3` `-portable.exe` / `.exe.sig` | 「**构建位一定新、一定对**」 | `dist\v1.4.3\` 与 `软件端\` **同尺寸不同字节**：`dist` = `c95dce04…` / `54335797…`，mtime **2026-12-08 14:58** 晚于发布 **12:07** —— 纯 size 判据分不出、纯 mtime 判据还会误选 | 取 `软件端\v1.4.3\产物\` 的 **`abc9e684…` / `6674725b…`**（= GitHub digest，正式发布版） |

> **结论一句话：归档位与构建位都不能默认可信，唯一裁决者是「与发布侧 digest/申报字节双向匹配」。**

> 复核时间 2026-12-11 21:15–21:45。只读复核（未删任何文件、未 commit、未碰 Gitee）。触发原因：LEAD 复算 `O:\XDownload-archive\gitee-pruned-20261211\` 合计 **376,653,472 B** ≠ 远端申报 **384,825,818 B**，差 **-8,172,346 B**。

### 复核方法

- 远端字节：Gitee 删除前 API 申报值（本文「实际删除」表，无 digest 留存）；
- 远端 sha 交叉依据：GitHub `EasySSHCN/XDownload` 同名资产 `digest`（41 个 release 全量枚举，21 个名字中 **19 个**在 GitHub 仍有同名资产并提供 sha256）；
- 本地：`dist\<tag>\`、`软件端\<tag>\产物\`、`O:\...\` 三处逐文件 `Get-FileHash -Algorithm SHA256` + `Length`；
- 判据：**size 相等 且（有远端 sha 时）sha 相等**；`1.2.6` 两项无远端 sha，只能按 size 判。

### 结论一：`local_backed=21/21` 是文件名级，不是字节级

| 判定口径 | 字节级一致 | 不一致 |
|---|---:|---:|
| 以 `O:\` 异盘原始副本为准（即 LEAD 复算口径） | **17/21** | 4（1.2.6 zip、src-1.2.6、1.2.8、1.3.0） |
| 以本地全部归档择优（`dist\` + `软件端\`） | **18/21** | 3（1.2.6 zip、src-1.2.6、1.3.0） |

差额来源可完全对上：`-8,172,346 = -8,223,248（src-1.2.6） + 47,718（1.2.6 zip） - 18,298（1.2.8） + 21,482（1.3.0）`。

**先前「4 个不一致项」中的 `XDownload-1.2.8-win32-x64-portable.zip` 实为误判**：`dist\v1.2.8\` 那份 = 8,382,415 B / `c1849267…d1719`，与远端申报字节数 **且** 与 GitHub digest **完全一致**；错误副本只在 `软件端\v1.2.8\产物\`（8,364,117 B / `41209c9a…`）和由它克隆的 `O:\`。证据：`软件端\v1.2.8\产物\SHA256SUMS.txt` 自己写着 `c1849267…` 对应 zip，却与同目录 zip 实际 sha 不符 —— 该目录被后续重建覆盖过。

### 结论二：21 件的全量归档在 `dist\`，`软件端\` 仅有 6 件

| 位置 | 含 21 件中的件数 | 合计字节 |
|---|---:|---:|
| `dist\<tag>\` | **21 / 21** | 376,671,770 |
| `软件端\<tag>\产物\` | 6 / 21（1.2.6 zip、src-1.2.6、1.2.8、1.3.0、1.4.3 exe、1.4.3 sig） | 57,006,952 |
| `O:\XDownload-archive\gitee-pruned-20261211\` | 21 / 21（原始副本） | 376,653,472 |

本文「执行前」写「均在 `软件端/` 归档」不准确：`dist\` 才是全量归档，`软件端\` 是部分归档 + 已被后续重建覆盖的部分。

### 逐项对账表（21 行）

远端 sha 依据列中 `GH` = GitHub 同名资产 digest；`—` = 该位置无此文件。sha 前缀缩写 12 位，完整值见本节末「完整 sha256 清单」。

**新增两列说明**：`来源` = 重传时应取的唯一正确位置（取值域 `dist` / `软件端` / `O:` / `GitHub 恢复`，带括号者为该件的特殊性质）；`匹配依据` = 支撑该判定的证据项（`Gitee 申报字节` / `GH digest` / `本地 SUMS` / `tar-gzip 校验`，**至少两项**，缺失写 `—`）。`SUMS(dist)` = `dist\v<tag>\SHA256SUMS.txt`、`SUMS(软件端)` = `软件端\v<tag>\产物\SHA256SUMS.txt` 中该文件名对应记录。

| # | tag | 附件 | 远端申报 B | 远端 sha 依据 | B: `dist\` 字节 | B: `dist\` sha256 | B: `软件端\` 字节 | B: `软件端\` sha256 | O: 副本 字节 | O: sha256 | 字节级判定 | 来源 | 匹配依据（≥2 项） |
|---:|---|---|---:|---|---:|---|---:|---|---:|---|---|---|---|
| 1 | v1.2.6 | `XDownload-1.2.6-win32-x64-portable.zip` | 8,313,449 | 无（Gitee 未留 digest） | 8,361,167 | `e9e9733a6206…` | 8,361,167 | `e9e9733a6206…` | 8,361,167 | `e9e9733a6206…` | ❌ 不一致（Δ+47,718） | `dist`（发布后重建版） | Gitee 申报字节 ✗（8,313,449≠8,361,167）；GH digest —；SUMS(dist) 命中 |
| 2 | v1.2.6 | `XDownload-src-1.2.6.tar.gz` | 8,536,184 | 无（Gitee 未留 digest） | 312,936 | `12e160a42a29…` | 312,936 | `12e160a42a29…` | 312,936 | `12e160a42a29…` | ❌ 不一致（Δ-8,223,248） | `dist`（slim 重打包） | Gitee 申报字节 ✗（Δ-8,223,248）；GH digest —；SUMS(dist) 命中；tar -tzf exit 0 / 136 条目 |
| 3 | v1.2.8 | `XDownload-1.2.8-win32-x64-portable.zip` | 8,382,415 | GH `c1849267edfb…` | **8,382,415** | **`c1849267edfb…`** | 8,364,117 | `41209c9a36de…` | 8,364,117 | `41209c9a36de…` | ✅ 一致（dist） | `dist`（软件端被覆盖） | Gitee 申报字节 ✓；GH digest ✓；SUMS(dist) 命中；软件端 SUMS 自相矛盾（记 `c1849267…`／文件 `41209c9a…`） |
| 4 | v1.2.9 | `XDownload-1.2.9-win32-x64-portable.zip` | 8,382,778 | GH `ebd935a00a0f…` | 8,382,778 | `ebd935a00a0f…` | — | — | 8,382,778 | `ebd935a00a0f…` | ✅ 一致（dist） | `dist` | Gitee 申报字节 ✓；GH digest ✓；SUMS(dist) 命中 |
| 5 | v1.2.10 | `XDownload-1.2.10-win32-x64-portable.zip` | 8,385,336 | GH `97cf621e87d2…` | 8,385,336 | `97cf621e87d2…` | — | — | 8,385,336 | `97cf621e87d2…` | ✅ 一致（dist） | `dist` | Gitee 申报字节 ✓；GH digest ✓；SUMS(dist) 命中 |
| 6 | v1.3.0 | `XDownload-1.3.0-win32-x64-portable.zip` | 8,401,266 | GH `7b083684368c…` | 8,422,748 | `1634e190622e…` | 8,422,748 | `1634e190622e…` | 8,422,748 | `1634e190622e…` | ❌ 本地不一致（Δ+21,482）；恢复件一致 | `GitHub 恢复` | Gitee 申报字节 ✓（恢复件 8,401,266）；GH digest ✓ `7b083684368c…`；SUMS(dist) ✗（记 `1634e190…`） |
| 7 | v1.3.1 | `XDownload-1.3.1-win32-x64-portable.zip` | 8,422,848 | GH `a59ed9611af3…` | 8,422,848 | `a59ed9611af3…` | — | — | 8,422,848 | `a59ed9611af3…` | ✅ 一致（dist） | `dist` | Gitee 申报字节 ✓；GH digest ✓；SUMS(dist) 命中 |
| 8 | v1.3.2 | `XDownload-1.3.2-win32-x64-portable.zip` | 8,439,719 | GH `6481f0698c31…` | 8,439,719 | `6481f0698c31…` | — | — | 8,439,719 | `6481f0698c31…` | ✅ 一致（dist） | `dist` | Gitee 申报字节 ✓；GH digest ✓；SUMS(dist) 命中 |
| 9 | v1.3.3 | `XDownload-1.3.3-win32-x64-portable.zip` | 8,440,686 | GH `595ccbfb5c3f…` | 8,440,686 | `595ccbfb5c3f…` | — | — | 8,440,686 | `595ccbfb5c3f…` | ✅ 一致（dist） | `dist` | Gitee 申报字节 ✓；GH digest ✓；SUMS(dist) 命中 |
| 10 | v1.3.4 | `XDownload-1.3.4-win32-x64-portable.zip` | 8,440,993 | GH `4426ac876817…` | 8,440,993 | `4426ac876817…` | — | — | 8,440,993 | `4426ac876817…` | ✅ 一致（dist） | `dist` | Gitee 申报字节 ✓；GH digest ✓；SUMS(dist) 命中 |
| 11 | v1.3.8 | `XDownload-1.3.8-win32-x64-portable.zip` | 8,444,530 | GH `28c973cb4648…` | 8,444,530 | `28c973cb4648…` | — | — | 8,444,530 | `28c973cb4648…` | ✅ 一致（dist） | `dist` | Gitee 申报字节 ✓；GH digest ✓；SUMS(dist) 命中 |
| 12 | v1.3.9 | `XDownload-1.3.9-win32-x64-portable.zip` | 8,449,179 | GH `4e5589466ce7…` | 8,449,179 | `4e5589466ce7…` | — | — | 8,449,179 | `4e5589466ce7…` | ✅ 一致（dist） | `dist` | Gitee 申报字节 ✓；GH digest ✓；SUMS(dist) 命中 |
| 13 | v1.3.10 | `XDownload-1.3.10-win32-x64-portable.zip` | 8,449,384 | GH `7732dbe66fa7…` | 8,449,384 | `7732dbe66fa7…` | — | — | 8,449,384 | `7732dbe66fa7…` | ✅ 一致（dist） | `dist` | Gitee 申报字节 ✓；GH digest ✓；SUMS(dist) 命中 |
| 14 | v1.4.0 | `XDownload-1.4.0-win32-x64-portable.zip` | 9,321,115 | GH `09cfba6af350…` | 9,321,115 | `09cfba6af350…` | — | — | 9,321,115 | `09cfba6af350…` | ✅ 一致（dist） | `dist` | Gitee 申报字节 ✓；GH digest ✓；SUMS(dist) 未收录该 zip（清单只列 exe/sig/api/apk） |
| 15 | v1.4.1 | `XDownload-src-1.4.1.tar.gz` | 81,286,585 | GH `a5f2f12773ac…` | 81,286,585 | `a5f2f12773ac…` | — | — | 81,286,585 | `a5f2f12773ac…` | ✅ 一致（dist） | `dist` | Gitee 申报字节 ✓；GH digest ✓；SUMS(dist) 命中；tar -tzf exit 0 / 2048 条目 |
| 16 | v1.4.3 | `XDownload-1.4.3-portable.exe` | 31,545,856 | GH `abc9e684168e…` | 31,545,856 | `c95dce0440a6…` | **31,545,856** | **`abc9e684168e…`** | 31,545,856 | `abc9e684168e…` | ✅ 一致（软件端） | `软件端`（`dist` 为同尺寸中间构建） | Gitee 申报字节 ✓；GH digest ✓ `abc9e684168e…`；SUMS(软件端) 命中；dist SUMS 记 `c95dce04…`（≠GH） |
| 17 | v1.4.3 | `XDownload-1.4.3-portable.exe.sig` | 128 | GH `6674725bab17…` | 128 | `543357971657…` | **128** | **`6674725bab17…`** | 128 | `6674725bab17…` | ✅ 一致（软件端） | `软件端`（`dist` 为同尺寸中间构建） | Gitee 申报字节 ✓（128）；GH digest ✓ `6674725bab17…`；SUMS(软件端) 命中；dist SUMS 记 `54335797…`（≠GH） |
| 18 | v1.4.3 | `XDownload-src-1.4.3.tar.gz` | 81,448,912 | GH `ce1a7c7f6b93…` | 81,448,912 | `ce1a7c7f6b93…` | — | — | 81,448,912 | `ce1a7c7f6b93…` | ✅ 一致（dist） | `dist` | Gitee 申报字节 ✓；GH digest ✓；SUMS(dist) 命中；tar -tzf exit 0 / 2095 条目 |
| 19 | v1.4.6 | `XDownload-1.4.6-win32-x64-portable.zip` | 11,409,356 | GH `efb1d45853c3…` | 11,409,356 | `efb1d45853c3…` | — | — | 11,409,356 | `efb1d45853c3…` | ✅ 一致（dist） | `dist` | Gitee 申报字节 ✓；GH digest ✓；SUMS(dist) 未收录该 zip |
| 20 | v1.4.6 | `XDownload-src-1.4.6.tar.gz` | 48,915,860 | GH `00d29167f26d…` | 48,915,860 | `00d29167f26d…` | — | — | 48,915,860 | `00d29167f26d…` | ✅ 一致（dist） | `dist` | Gitee 申报字节 ✓；GH digest ✓；SUMS(dist) 未收录；tar -tzf exit 0 / 1677 条目 |
| 21 | v1.4.7 | `XDownload-1.4.7-win32-x64-portable.zip` | 11,409,239 | GH `be083eb0e918…` | 11,409,239 | `be083eb0e918…` | — | — | 11,409,239 | `be083eb0e918…` | ✅ 一致（dist） | `dist` | Gitee 申报字节 ✓；GH digest ✓；SUMS(dist) 未收录该 zip |

补充陷阱（第 16/17 行）：`XDownload-1.4.3-portable.exe` 与 `.sig` 在 `dist\` 与 `软件端\` **尺寸完全相同但字节不同**。`软件端\` 那份（`abc9e684…` / `6674725b…`）经 GitHub digest 证明是**正式发布版**；`dist\` 那份（`c95dce04…` / `54335797…`，mtime 2026-12-08 14:58，晚于发布的 12:07）是**同尺寸中间构建**。若按「按 dist 重传」操作，会把尺寸合规但内容错误的 exe 静默传回 Release —— 这是纯 size 判据无法发现的一类保真缺陷。

### 4 个不一致项的性质与差额（逐项 ±）

| 项 | 远端 B | 本地 B | Δ | 性质（证据） |
|---|---:|---:|---:|---|
| `XDownload-src-1.2.6.tar.gz` | 8,536,184 | 312,936 | **-8,223,248** | **另一种打包，非截断**。本地为 136 条目的 slim 包（仅 Go 应用：`internal/`63、`docs/`24、`scripts/`15、`cmd/`13、`web/`10；**无 `desktop/`**），gzip 完整可解（ISIZE=961,536 = 实测解压字节数，CRC 通过）。远端 8.5 MB 属「fat 打包」家族：同族实证 v1.2.1 src=8,500,499 B 含 `desktop/` 29 条目 + 预编译二进制；v1.2.8 src=9,265,252 B。本次上传的是 fat 包，本地 15:08:50 之后重打成 slim 包（gzip MTIME=2026-11-29 15:08:50 UTC+8，晚于 v1.2.6 发布 09:45） |
| `XDownload-1.2.6-win32-x64-portable.zip` | 8,313,449 | 8,361,167 | **+47,718** | **本地是发布后重建版**。本地 zip 内嵌 exe=22,912,512 B，而 GitHub v1.2.6 发布 exe=22,752,768 B；本地 mtime 18:49 晚于发布 09:45，对应 `scripts/release-log.md` 记的「17:46:14 v1.2.6 最终版」重建 |
| `XDownload-1.3.0-win32-x64-portable.zip` | 8,401,266 | 8,422,748 | **+21,482** | **本地是发布后重建版**。本地 `SHA256SUMS.txt` 记 `1634e190…` ≠ 远端 `7b083684…`；本地 zip 内嵌 exe=23,032,320 B ≠ GitHub 发布版 exe=22,971,392 B；本地 mtime 12-03 11:11 晚于发布 12-02 19:21 |
| `XDownload-1.2.8-win32-x64-portable.zip` | 8,382,415 | 8,364,117（`软件端\`/O:） | **-18,298** | **误判，非缺口**。`dist\` 那份 8,382,415 B / `c1849267…` 与远端字节数及 GitHub digest 完全一致；`软件端\`/O: 那份是覆盖过的另一构建，且与自身 `SHA256SUMS.txt` 矛盾 |

净差：`O:\` 口径 **-8,172,346 B**（=376,653,472-384,825,818）；`dist\` 口径 **-8,154,048 B**（=376,671,770-384,825,818）。

### 可恢复性结论（GitHub GET 实测）

| 项 | 结论 | 证据 |
|---|---|---|
| `v1.2.8` zip | ✅ **已恢复（且本地本来就有）** | GitHub `v1.2.8` 有同名资产 8,382,415 B / `c1849267…d1719`；`O:\...\github_restore_XDownload-1.2.8-win32-x64-portable.zip` 实测 size=8,382,415、sha256=`c1849267…` **完全一致**；`dist\v1.2.8\` 原件亦为此字节 |
| `v1.3.0` zip | ✅ **已从 GitHub 恢复** | 同名资产 8,401,266 B / `7b083684…3392b`。`github.com/releases/download/...` 直连失败（curl 52 Empty reply，github.com:443）；改走 `api.github.com/repos/.../releases/assets/821920466` + `Accept: application/octet-stream` 可达但限速 ~48 KB/s，120 s 只收到 5,780,864 B；用 `curl -C -` 断点续传 2 轮补齐。落盘 `O:\...\github_restore_XDownload-1.3.0-win32-x64-portable.zip` 实测 **size=8,401,266、sha256=`7b083684…3392b` 双匹配**，zip 结构有效（3 条目，内层 exe=22,971,392 B 与 GitHub 发布 exe 尺寸一致） |
| `v1.2.6` zip | ❌ **不可字节级恢复** | GitHub 全部 41 个 release 枚举，`1.2.6` 相关资产**只有** `XDownload-1.2.6-portable.exe`（22,752,768 B / `a6ff187e…`），无任何 tag 提供 `XDownload-1.2.6-win32-x64-portable.zip`；Gitee 原件已删。本地仅存发布后重建版（Δ+47,718） |
| `XDownload-src-1.2.6.tar.gz` | ❌ **不可字节级恢复** | GitHub 任何 tag 均无 `XDownload-src-1.2.6.tar.gz`（src 序列从 `1.2.8` 起才有）；Gitee 原件已删；本地只有 slim 重打包版。可从 tag `v1.2.6` 重新打包，但打包器/时间戳/条目集不同，**结果不会是同一字节流** |

### 回退边界（分层结论：重传/恢复时的强制约束）

> 分层依据 = 本节开头的**可信度原则**。不再按"目录位置"默认来源可信，只认**与发布侧双向匹配（本地 `SHA256SUMS.txt`/`latest.json` + 远端 digest）成立的字节**。21 件拆三层：**18 件可原样重传 / 1 件凭 GitHub 恢复件原样重传 / 2 件只能标"重建·slim 重打包"**。

> **⚠ 1.4.3 exe/sig 同尺寸两份，择优只认 GitHub digest，不要按 mtime 挑**：`软件端\v1.4.3\产物\` = `abc9e684…` / `6674725b…`（= GitHub digest）→ **正本**；`dist\v1.4.3\` = `c95dce04…`（完整 `c95dce0440a6…`，任务口径短写 `c95ce4…`）/ `54335797…`，同尺寸不同字节、mtime `2026-12-08 14:58` 晚于发布 `12:07` → **中间构建，禁用**。mtime 更晚 ≠ 更正确（详见本节「两个反例」）。

#### 层 A｜18 件：可原样重传（字节级保真，直接复用本地归档）

来源分派（唯一正确路径；`dist` 16 件 + `软件端` 2 件 = 18）：

| 来源 | 件数 | 覆盖附件 |
|---|---:|---|
| `dist\<tag>\` | **16** | v1.2.8 zip（**特例：`软件端` 被覆盖，`dist` 才是正本**）、v1.2.9、v1.2.10、v1.3.1、v1.3.2、v1.3.3、v1.3.4、v1.3.8、v1.3.9、v1.3.10、v1.4.0 的 `*-win32-x64-portable.zip`（11 件）；`XDownload-src-1.4.1.tar.gz`、`XDownload-src-1.4.3.tar.gz`、`XDownload-src-1.4.6.tar.gz`（3 件）；v1.4.6 zip、v1.4.7 zip（2 件） |
| `软件端\v1.4.3\产物\` | **2** | `XDownload-1.4.3-portable.exe`、`XDownload-1.4.3-portable.exe.sig`（**特例：`dist\v1.4.3\` 为同尺寸中间构建，禁用**） |

层 A 中仅以下 2 组需要特别指路（其余 16 件一律取 `dist\<tag>\`，sha256 直接对照本节末「完整 sha256 清单」，不再另行开表）：

| 版本/件 | 重传来源（唯一正确路径） | 必须匹配的 sha256 |
|---|---|---|
| v1.2.8 zip | `dist\v1.2.8\XDownload-1.2.8-win32-x64-portable.zip`（勿用 `软件端\`/`O:\` 原始件） | `c1849267edfbc1fa5a101e4fe84a41289906d7084276a67dc7a3b9ddea5d1719` |
| v1.4.3 exe / .sig | `软件端\v1.4.3\产物\`（`dist\` 为同尺寸中间构建，禁用） | `abc9e684168ef0b19711a32a337668dc2fb5b79ea1ab9b68aa010f0f001ba9a5` / `6674725bab17167acbb91f1200c2c6ac9e0cc6f6f37a27bef4b58d660b58e78f` |

#### 层 B｜1 件：凭 GitHub 恢复件原样重传（唯一正确源不在本地归档位）

| 版本/件 | 重传来源（唯一正确路径） | 必须匹配的 sha256 |
|---|---|---|
| v1.3.0 zip | `O:\XDownload-archive\gitee-pruned-20261211\github_restore_XDownload-1.3.0-win32-x64-portable.zip`（`dist\`、`软件端\`、`O:\` 原始副本三处均为本地重建版，不可用） | `7b083684368cbafdcfe8c1313fc784e3f1f9baf4398ba6f9ce0653b82303392b` |

性质：该件已实测 size=8,401,266 且 sha256 与 GitHub digest 双匹配，**字节级可原样重传**；但来源必须指向恢复件，**不得指向本地归档位**（本地重建版 `1634e190…` 尺寸差 +21,482 B）。

#### 层 C｜2 件：只能标"重建 / slim 重打包"（无字节级原件）

| 版本/件 | 现状（字节与来源） | 允许的重传标注 |
|---|---|---|
| v1.2.6 `XDownload-1.2.6-win32-x64-portable.zip` | 本地 `dist\v1.2.6\` 8,361,167 B / `e9e9733a62061d7f28932df3868788fc6fa64a0a055571b6f0f0913228cffaa3`，为**发布后重建版**（Δ+47,718）；GitHub 41 个 release 无同名资产，Gitee 原件已删 | 必须标「**重建版，非 2026-11-29 09:45 上传原件**」，不得冒充原件 |
| `XDownload-src-1.2.6.tar.gz` | 本地 312,936 B / `12e160a42a298b65b28f8edf426f2bb84e79606cf8330e8858d66ab626aa59fd`，为**slim 重打包**（136 条目、仅 Go 应用、无 `desktop/`；gzip MTIME 晚于发布；Δ-8,223,248=2026-11-29 15:08:50 UTC+8 的超载 slim 打包，非 8,536,184 B fat 包） | 必须标「**slim 重打包，非 8,536,184 B 原件**」；可按 tag `v1.2.6` 重新打包，但**结果不会是同一字节流** |

**层间合计**：18（层 A）+ 1（层 B）+ 2（层 C）= **21 件**，与「实际删除（21/21 HTTP 204）」逐件对齐。

**硬约束**：① 重传 v1.3.0 / v1.2.8 时，必须同步替换该 Release 的 `SHA256SUMS.txt`（现本地 SUMS 里的 `1634e190…`、`c1849267…` 与恢复件的对应关系不同 — v1.2.8 原本就写 `c1849267…` 可直接复用，v1.3.0 必须改用 `7b083684…`）；② 层 C 两件若重传，必须在 Release 正文标注「重建版 / slim 重打包，非 2026-11-29 09:45 上传原件」；③ 不得以 `dist\v1.4.3\` 覆盖已发布 exe；④ **任何重传/恢复动作前先跑 `scripts/release-evidence.ps1 -Version <v>`：出现 `EVIDENCE=FAIL`（清单不符 / `BASELINE=不匹配` / OTA 不一致）即禁止重传，先定位来源**。

### GitHub release 资产下载绕法（下次照用）

> 背景：本次 v1.3.0 zip 需从 GitHub 原样取回，`github.com/.../releases/download/...` 直连不通，改走 API asset 端点成功。下次恢复/取证直接照此流程。

**症状**：直连 `https://github.com/EasySSHCN/XDownload/releases/download/v<ver>/<asset>` → `curl: (52) Empty reply from server`（`github.com:443` TCP 可连、`time_connect` 约 0.10 s，但响应体为空）；`objects.githubusercontent.com` / `release-assets.githubusercontent.com` 可解析但同样不可用；重试 3 次（间隔 5 s）均失败。`api.github.com` 正常。

**绕法（三步）**：

1. **先取 asset_id**（不要拼 download 直链）：
   ```powershell
   Invoke-RestMethod 'https://api.github.com/repos/EasySSHCN/XDownload/releases/tags/v1.3.0' -Headers @{'User-Agent'='xd-audit'} |
     Select-Object -ExpandProperty assets | Select-Object name,size,digest,id
   ```
2. **走 API asset 端点 + `Accept: application/octet-stream`**（同一请求头同时拿到重定向与二进制）：
   ```powershell
   curl.exe -sS -L -C - --connect-timeout 20 --max-time 240 `
     -H "Accept: application/octet-stream" -H "User-Agent: xd-audit" `
     -o 'O:\XDownload-archive\gitee-pruned-20261211\github_restore_<asset>' `
     'https://api.github.com/repos/EasySSHCN/XDownload/releases/assets/<asset_id>'
   ```
3. **`-C -` 断点续传补齐 + digest 复核**：反复执行第 2 步直到 size 不再增长，再与 API `digest` 比对：
   ```powershell
   (Get-Item 'O:\...\github_restore_<asset>').Length
   (Get-FileHash 'O:\...\github_restore_<asset>' -Algorithm SHA256).Hash.ToLower()   # 必须等于 API digest
   ```

**本次 v1.3.0 实测记录（2026-12-11）**：

| 项 | 实测值 |
|---|---|
| asset_id | `821920466`（`XDownload-1.3.0-win32-x64-portable.zip`，8,401,266 B） |
| 速率 | 约 **48 KB/s**（限速明显，非本地带宽问题） |
| 首轮 | `--max-time 120` 仅收到 **5,780,864 B** 后超时，文件已落盘可续 |
| 续传 | `curl -C -` 共 **2 轮**补齐至 **8,401,266 B** |
| 校验 | sha256 = `7b083684368cbafdcfe8c1313fc784e3f1f9baf4398ba6f9ce0653b82303392b` **与 GitHub digest 完全一致**；zip 结构有效（3 条目，内层 exe = 22,971,392 B 与 GitHub 发布 exe 尺寸一致） |

**注意**：未认证调用有速率限制且可能被截断，务必用 `-C -` 续传而不是重下；落盘后必须做 digest 复核，`size` 相同不代表字节相同（本次 1.4.3 已实证）。

### 复核命令（可复现）

```powershell
# 1) 三处字节+sha
Get-ChildItem 'B:\...\XDownload\dist','B:\...\XDownload\软件端','O:\XDownload-archive\gitee-pruned-20261211' -Recurse -File |
  Where-Object { $names -contains $_.Name } |
  ForEach-Object { [pscustomobject]@{P=$_.FullName;Len=$_.Length;Sha=(Get-FileHash $_.FullName -Algorithm SHA256).Hash.ToLower()} }

# 2) GitHub 远端 sha（41 release 全枚举）
Invoke-RestMethod 'https://api.github.com/repos/EasySSHCN/XDownload/releases?per_page=100&page=1' -Headers @{'User-Agent'='xd-audit'}

# 3) v1.3.0 恢复（直连 github.com 失败，走 API asset 端点 + 断点续传）
curl.exe -sS -L -C - --connect-timeout 20 --max-time 240 `
  -H "Accept: application/octet-stream" -H "User-Agent: xd-audit" `
  -o 'O:\...\github_restore_XDownload-1.3.0-win32-x64-portable.zip" `
  'https://api.github.com/repos/EasySSHCN/XDownload/releases/assets/821920466'

# 4) src-1.2.6 完整性
tar.exe -tzf 'B:\...\dist\v1.2.6\XDownload-src-1.2.6.tar.gz'   # 136 条目，exit 0
# gzip 头 1f 8b 08 00，flags=0x00，MTIME=1795936130 (2026-11-29 15:08:50 UTC+8)，trailer ISIZE=961536 = 实测解压长度
```

**网络记录**：`github.com:443` TCP 可连（time_connect 0.10 s）但返回空响应（curl exit 52），重试 3 次（间隔 5 s）均失败；`objects.githubusercontent.com` / `release-assets.githubusercontent.com` 可解析但同样不可用；`api.github.com` 正常。故恢复走 API asset 端点续传。

### 完整 sha256 清单（本次复核计算值）

```text
e9e9733a62061d7f28932df3868788fc6fa64a0a055571b6f0f0913228cffaa3  XDownload-1.2.6-win32-x64-portable.zip   (8,361,167)
12e160a42a298b65b28f8edf426f2bb84e79606cf8330e8858d66ab626aa59fd  XDownload-src-1.2.6.tar.gz                (312,936)
c1849267edfbc1fa5a101e4fe84a41289906d7084276a67dc7a3b9ddea5d1719  XDownload-1.2.8-win32-x64-portable.zip   (8,382,415)  dist/ + GitHub 恢复件
41209c9a36dee9867baba27d2df22108a30b8f5beb893b1c07f4b6f12c4cb0ed  XDownload-1.2.8-win32-x64-portable.zip   (8,364,117)  软件端/ + O: 原始件（错误副本）
ebd935a00a0f4d3f9d6bb7ee5d3e4fb757ec7ad20656f63ef28921974d23429e  XDownload-1.2.9-win32-x64-portable.zip   (8,382,778)
97cf621e87d2f15d6551fb6653397cd1488a23cffd4cb70507f6fa9ec4b56c0c  XDownload-1.2.10-win32-x64-portable.zip  (8,385,336)
1634e190622ebf772fd16f92f004815ff9c6c67e10112f479d5af61ce40f0379  XDownload-1.3.0-win32-x64-portable.zip   (8,422,748)  本地重建版
7b083684368cbafdcfe8c1313fc784e3f1f9baf4398ba6f9ce0653b82303392b  XDownload-1.3.0-win32-x64-portable.zip   (8,401,266)  GitHub 恢复件（正确字节）
a59ed9611af3d1e5f7a855d04d8676835acfcfe5b1110773317b200f2247e98c  XDownload-1.3.1-win32-x64-portable.zip   (8,422,848)
6481f0698c319385b82247678816c2bcde4b058e785543df6db894e1864e56f5  XDownload-1.3.2-win32-x64-portable.zip   (8,439,719)
595ccbfb5c3f4cf46ab8bd1520a6c01d0c7a7a1c54e15859f1962240ecfd3419  XDownload-1.3.3-win32-x64-portable.zip   (8,440,686)
4426ac87681784255ec2c33874cc33676e1a8eeacf2eb4ebc98144f0fc1c918a  XDownload-1.3.4-win32-x64-portable.zip   (8,440,993)
28c973cb464885377385dc1a9237e795dbc259a8aebcca4b70a512ce0a62e2cb  XDownload-1.3.8-win32-x64-portable.zip   (8,444,530)
4e5589466ce732cd0b764de1acfb09338a969bb6a3b417b7ee454cecbc7c17f0  XDownload-1.3.9-win32-x64-portable.zip   (8,449,179)
7732dbe66fa7eac682003888c97ccf1d42adf3e908806eb7ccc470852b3ed86e  XDownload-1.3.10-win32-x64-portable.zip  (8,449,384)
09cfba6af350afec1618edaffeda7834456db81c89159400babfa80a65d0eb7d  XDownload-1.4.0-win32-x64-portable.zip   (9,321,115)
a5f2f12773ac70d16de57076df8319b76472d74eab2607a435ead2dbd1f868e4  XDownload-src-1.4.1.tar.gz                (81,286,585)
abc9e684168ef0b19711a32a337668dc2fb5b79ea1ab9b68aa010f0f001ba9a5  XDownload-1.4.3-portable.exe             (31,545,856) 软件端/ + O:（正式发布版）
c95dce0440a60c29a81f21ed5d3b76c592656b53689bd5a35a9254719af0da36  XDownload-1.4.3-portable.exe             (31,545,856) dist/（同尺寸中间构建，禁用）
6674725bab17167acbb91f1200c2c6ac9e0cc6f6f37a27bef4b58d660b58e78f  XDownload-1.4.3-portable.exe.sig              (128) 软件端/ + O:（正式发布版）
543357971657d6f32058c01e8acb5bdf8e702266a8513ebed98b1c2411ead495  XDownload-1.4.3-portable.exe.sig              (128) dist/（中间构建，禁用）
ce1a7c7f6b93d0e85e553ee504a734a2ab5000eb584f2c049d3f0ae81304c35c  XDownload-src-1.4.3.tar.gz                (81,448,912)
efb1d45853c31aec3a51a36a05bdbb4599b8b997c5abfcb1a8d7f9ccfe9674db  XDownload-1.4.6-win32-x64-portable.zip   (11,409,356)
00d29167f26d7fa068e825170f5a47868030a1e411215c14f54efef85299f4a8  XDownload-src-1.4.6.tar.gz                (48,915,860)
be083eb0e9183beb1f951fb4a0bd02467e6a5cc164cae39cf0bc8fb17494d1b0  XDownload-1.4.7-win32-x64-portable.zip   (11,409,239)
```

### 本次复核新增/未改动

- 新增（O: 目录内，未删任何原文件）：`github_restore_XDownload-1.2.8-win32-x64-portable.zip`（8,382,415 / `c1849267…`，复核通过）、`github_restore_XDownload-1.3.0-win32-x64-portable.zip`（8,401,266 / `7b083684…`，本次下载并复核通过）。
- 未改动：`dist\`、`软件端\` 下任何文件；未删 `O:\` 内任何原始副本；未 commit；未访问 Gitee 写接口。
- `O:\` 目录现状：21 件原始副本 + 2 件 `github_restore_*` = 23 个文件；**原始副本口径合计仍为 376,653,472 B**（含 restore 后目录合计变大，勿混算）。

---

## 结论：备份保真 = 18/21 可原样重传；2/21 只能近似（重建/slim 重打包）；0 件丢失。

> 口径补充（避免误读 21 件合计）：**18 件**取自本地归档原样重传（`dist` 16 件 + `软件端` 2 件，其中 1.2.8 取 `dist`、1.4.3 exe/sig 取 `软件端`）；**另 1 件**（v1.3.0 zip）凭 GitHub 恢复件原样重传，故"原样可重传"实际合计 **19/21**；**2 件**（`XDownload-1.2.6-win32-x64-portable.zip`、`XDownload-src-1.2.6.tar.gz`）只能标"重建 / slim 重打包"近似重传；**0 件丢失**（21 件均有可用副本或恢复来源）。

