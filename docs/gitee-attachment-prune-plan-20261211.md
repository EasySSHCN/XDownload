# Gitee 附件清理清单（v1.4.15 发布前）

> 依据：Gitee 返回 `{"message":"验证失败：文件大小已超出仓库附件配额：1 GB"}`；当前附件总量 **1,070,857,050 B ≈ 1.07 GB**（35 个 Release 全量盘点）。本清单只删**非当前版本、非 exe 主体**的历史归档（zip/src/重复副本），保留全部 exe+sig 以便审计。**删除不可逆**，执行前需 lead/LB 确认。

| tag | release id | 附件 | 字节 | attach id |
|---|---|---|---:|---|
| v1.2.10 | 1397442 | `XDownload-1.2.10-win32-x64-portable.zip` | 8,385,336 | 3944434 |
| v1.2.6 | 1382265 | `XDownload-1.2.6-win32-x64-portable.zip` | 8,313,449 | 3881672 |
| v1.2.6 | 1382265 | `XDownload-src-1.2.6.tar.gz` | 8,536,184 | 3881673 |
| v1.2.8 | 1394460 | `XDownload-1.2.8-win32-x64-portable.zip` | 8,382,415 | 3933139 |
| v1.2.9 | 1395432 | `XDownload-1.2.9-win32-x64-portable.zip` | 8,382,778 | 3938135 |
| v1.3.0 | 1397699 | `XDownload-1.3.0-win32-x64-portable.zip` | 8,401,266 | 3945203 |
| v1.3.1 | 1400776 | `XDownload-1.3.1-win32-x64-portable.zip` | 8,422,848 | 3956590 |
| v1.3.10 | 1409240 | `XDownload-1.3.10-win32-x64-portable.zip` | 8,449,384 | 3986231 |
| v1.3.2 | 1403882 | `XDownload-1.3.2-win32-x64-portable.zip` | 8,439,719 | 3967880 |
| v1.3.3 | 1403926 | `XDownload-1.3.3-win32-x64-portable.zip` | 8,440,686 | 3968102 |
| v1.3.4 | 1403950 | `XDownload-1.3.4-win32-x64-portable.zip` | 8,440,993 | 3968223 |
| v1.3.8 | 1407192 | `XDownload-1.3.8-win32-x64-portable.zip` | 8,444,530 | 3979176 |
| v1.3.9 | 1409128 | `XDownload-1.3.9-win32-x64-portable.zip` | 8,449,179 | 3985867 |
| v1.4.0 | 1412681 | `XDownload-1.4.0-win32-x64-portable.zip` | 9,321,115 | 3999509 |
| v1.4.1 | 1418593 | `XDownload-src-1.4.1.tar.gz` | 81,286,585 | 4029289 |
| v1.4.3 | 1422412 | `XDownload-1.4.3-portable.exe` | 31,545,856 | 4042731 |
| v1.4.3 | 1422412 | `XDownload-1.4.3-portable.exe.sig` | 128 | 4042732 |
| v1.4.3 | 1422412 | `XDownload-src-1.4.3.tar.gz` | 81,448,912 | 4042840 |
| v1.4.6 | 1425488 | `XDownload-1.4.6-win32-x64-portable.zip` | 11,409,356 | 4054601 |
| v1.4.6 | 1425488 | `XDownload-src-1.4.6.tar.gz` | 48,915,860 | 4054561 |
| v1.4.7 | 1426272 | `XDownload-1.4.7-win32-x64-portable.zip` | 11,409,239 | 4057455 |

**拟删合计：384,825,818 B ≈ 367.0 MiB**

## 为什么删这些

- `*-win32-x64-portable.zip`：旧版 zip 分发包，v1.4.6 起已停产（发布只出单 exe）；15 个文件 ≈ 133 MiB。

- `XDownload-src-*.tar.gz`：源码包，v1.4.6 起不再单独发布；4 个文件 ≈ 220 MiB，其中一个 81 MB。

- `v1.4.3` 的 exe/exe.sig 重复上传（同 release 各两份）→ 删一份，保留一份；≈ 31.5 MiB。

- **不删**：任何版本的 `*-portable.exe`（除重复副本）与 `*.sig`，保留可校验历史。

## 删除后计划

1. 删完复算总量，目标 ≤ 0.9 GB，留 ≥150 MB 余量；

2. 补传 v1.4.13：`XDownload-1.4.13-portable.exe`（33,892,352 B，sha `bbcccde8…`）+ `SHA256SUMS.txt` + `latest.json`；

3. 补传 v1.4.14：`XDownload-1.4.14-portable.exe`（33,892,864 B，sha `d9bdfd0d…`）+ `SHA256SUMS.txt` + `latest.json`；

4. API 回读两 release 附件清单，核 name/size 与本地 `dist/v1.4.13|v1.4.14` 一致；

5. Gitee Release 正文保留「完整下载以官网/GitHub 为准」声明（已写入 v1.4.13/v1.4.14）。

## 回退方案

- 本地保留：`软件端/v<ver>/产物/`（exe/sig/SHA256SUMS/latest.json 全量）；

- GitHub Release 对应版本仍保留 exe+sig+SUMS+latest.json（v1.4.6 之后版本）；

- 若需恢复被删旧包：优先从本地归档重传；无本地副本的历史 zip/src 不可恢复（这也是只删"停产产物"的原因）。
