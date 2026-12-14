# 生成 docs/方案逐条核实-20261213.md（合并两份核实片段 + 本会话实测项）
$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
$out  = Join-Path $repo 'docs\方案逐条核实-20261213.md'
$utf8 = New-Object System.Text.UTF8Encoding($false)

function Read-Fragment([string]$path) {
  $lines = [System.IO.File]::ReadAllLines($path, $utf8)
  $kept = @()
  foreach ($l in $lines) {
    if ($l -match '^\s*<!--' -and $l -match '-->\s*$') { continue }
    if ($l -match '^## ') { $kept += ('### ' + $l.Substring(3)); continue }
    $kept += $l
  }
  return ($kept -join "`r`n")
}

$hb = Read-Fragment (Join-Path $repo 'docs\_verify-handbook.md')
$ui = Read-Fragment (Join-Path $repo 'docs\_verify-ui-ohos.md')

function Count-Status([string]$text) {
  $h = [regex]::Matches($text, '\|\s*已落实\s*\|').Count
  $p = [regex]::Matches($text, '\|\s*部分落实\s*\|').Count
  $n = [regex]::Matches($text, '\|\s*未落实\s*\|').Count
  return @{ d = $h; p = $p; n = $n; total = ($h + $p + $n) }
}
$cH = Count-Status $hb
$cU = Count-Status $ui
$tot = @{ d = $cH.d + $cU.d; p = $cH.p + $cU.p; n = $cH.n + $cU.n }
$tot.total = $tot.d + $tot.p + $tot.n

$head = @"
# 方案逐条核实（XDownload · 2026-12-13）

> 核实人：**XDownload项目会话20261213** ｜ 核实时点：2026-12-13 10:55–11:35 ｜ 状态三档：**已落实 / 部分落实 / 未落实**
> 证据规则：只认可复算证据——``文件:行号``（含原文片段）、产物 ``sha256+size``、命令/日志/dump 输出原文；**"已实现/已支持"式表述一律不作为证据**；状态结论当场实测，不沿用文档自述与旧审计。
> 需求池（机密，不入库）只作参考：**102 条 = 完成发布 100 + 待开发 2**（``R-20261212-006`` 引擎 token 双源、``R-20261212-007`` 鸿蒙直连），不代替本核实。

## 0 权威文档与取舍

| 文档 | 体量/时点 | 本核实中的定位 |
|---|---|---|
| ``docs/XDownload软件开发手册.md`` | 439 行 / 23,536B / 2026-12-08 | **工程规范主源**（架构、模块、配置、构建发布、DoD、里程碑）→ 条款号 H-xx |
| ``docs/XDownload手机版UI设计方案.md`` | 463 行 / 35,624B / 2026-12-10 | **移动端 UI 主源**（token/IA/页面/壳端改造/验收清单）→ 条款号 U-xx |
| ``docs/直连下载-Go引擎嵌入OHOS-设计稿.md`` | 199 行 / 18,064B / 2026-12-13 00:28 | **R-007 方案主源**（c-shared + NAPI、接口、沙箱路径、验收/未验证项）→ 条款号 D-xx |

**未纳入权威表的文件与理由**（避免"多份方案各写一套"）：

| 文件 | 判定 | 理由 |
|---|---|---|
| ``docs/XDownload设计方案v2.md``（10KB / 2026-11-22） | 历史总纲 | README 仍引用，但其架构/里程碑已被手册细化并多处变更（如 WebUI 实现栈），不单独作为判据 |
| ``docs/双层迁移方案甲-实施计划-20261208.md``（32KB / 2026-12-08） | 已完成的历史实施计划 | 迁移已落地（``desktop/`` + 单 exe 构建脚本），执行完毕，不再作为在行方案 |
| ``docs/手机版设计符合度审计与修复-20261211.md`` | 历史审计 | 仅作"去查哪里"的线索，结论未沿用（本轮全部重新实测） |

## 1 总览统计

分母口径注：**条款数 = 按"可执行/可验证条款"拆分**，不是原文章节数——同一章节可拆多条（如 §1.1 拆 H-01～H-04），故条款数大于章节数。

| 来源 | 条款数 | 已落实 | 部分落实 | 未落实 |
|---|---:|---:|---:|---:|
| 软件开发手册（H-01…） | $($cH.total) | $($cH.d) | $($cH.p) | $($cH.n) |
| UI 设计方案（U-01…）+ 直连设计稿（D-01…） | $($cU.total) | $($cU.d) | $($cU.p) | $($cU.n) |
| **合计** | **$($tot.total)** | **$($tot.d)** | **$($tot.p)** | **$($tot.n)** |

## 2 软件开发手册条款（H-xx）

$hb

## 3 UI 方案与鸿蒙直连设计稿条款（U-xx / D-xx）

$ui

## 4 未落实/部分落实的处置

### 4.1 本轮已动手（不需真机、不需审批）

| 项 | 动作 | 结果（可复算） |
|---|---|---|
| H-10/H-11/H-12 DoD 三项指标 | 新增 ``scripts/perf-gate.ps1``：把出货 exe 复制到临时目录跑 ``-headless -portable``，量体积、RPC 就绪耗时、RSS | ``PERF size_exe_mb=32.34 limit=36 PASS``、``apk 15.19/18 PASS``、``hap 0.38/2 PASS``、``so 32.25/34 PASS``；``startup_ms=1651 limit=500 STARTUP=FAIL``（三次 1341/1651/2137）；``rss_resident_mb=84.0 limit=50 RSS=FAIL``（常驻口径：无任务+BT 引导完成后 30s；早期采样 25.8–81.4MB 属瞬态不作判据）→ ``PERF-GATE=FAIL`` |
| H-02 FTP 下载能力 | 新增 ``scripts/probe-ftp.ps1``：真起引擎 → ``aria2.addUri ftp://…`` → ``aria2.tellStatus`` | 建任务成功（gid 返回），4s 后 ``status=error``，``errorMessage="probe failed on all 1 uri(s): Get \"ftp://127.0.0.1:2121/probe.bin\": unsupported protocol scheme \"ftp\""``。代码侧一致：``go.mod`` 无 ftp 依赖、``internal/core/scheduler/scheduler_edit.go:76`` 仅把 ftp 列入"可编辑 scheme"白名单，无 FTP 客户端 |
| R-006 token（池内待开发项） | 复核前一轮提交 ``0d321c1`` 的日志口径，发现批量替换吞掉格式动词（``%!(EXTRA string=xxxx)``），本轮修复并复验 | ``token-prefix=8375...`` 正常输出；沙盘 ``R006-E2E=PASS``（两文件同值 / 401 带 source / 401 日志含路径+前 4 位）；提交 ``d45ed69`` |

> **口径已处置（LEAD 2026-12-13 裁定）**：FTP 对外口径已下调（README + 官网 6 处 + 手册 2 处统一为"FTP 规划中"），实现已立项入池 `R-20261213-008`（待开发，3–5 人日，排下一版）。原风险描述：H-02 说明"FTP"目前是**对外宣称但未实现**（``README.md:3``、``website/index.html:7/42/48/97/195`` 均写 FTP）。要么排期实现 FTP 客户端，要么在下次发布时同步下调 README/官网/手册口径；**不建议继续维持现状**（用户按宣称构造 ftp:// 任务会直接 error）。

### 4.2 需真机窗口（CH-B 已关闭，按令不申请）

| 依赖项 | 说明 | 恢复后动作 |
|---|---|---|
| U-xx 中依赖真机取证的分辨率/主题/语言矩阵（§11 验收清单） | 现仅能用 ``docs/f8-evidence/harmony/`` 历史留档（2026-12-13 00:05–00:08），不能代替新包复验 | CH-B 恢复后 1 窗（≤45min）跑 §11 矩阵 + 收尾三样 |
| D-xx 19 条未落实（M1–M4） | 设计稿自述的 ``libhello.so``/``libxdnapi.so`` 全仓 0 命中 → spike 未开工，产物无留档 | 先离线补 spike 留档（不需真机），真机验收按设计稿 §10 一次窗口跑 7 条 |

### 4.3 需排期（不需真机，但属开发任务）

| 项 | 预计 |
|---|---|
| D-03/D-04 等 spike 复跑并留档（c-shared 产物 + ``readelf`` UND/NEEDED 表 + NAPI 符号表） | 2026-12-16 前（1 人日） |
| H-11/H-12 指标门禁接入 CI（现为手工脚本） | 随下一版发布脚本接入，0.5 人日 |
| H-02 FTP：实现（``internal/core/ftp`` + scheduler 分支）或口径下调 | 待 LEAD 定；实现约 3–5 人日 |

### 4.4 未落实 57 条按性质分类与排期汇总（LEAD 2026-12-13 追加要求）

> 分类原则：**"方案条款本身过时或与现状矛盾"直接进 A 类改方案，不按缺陷排期**；G 类按里程碑排期，不逐条排；真正需要逐条消化的是 C/D/E/F 共 30 条。

| 类别 | 条数 | 条款 | 处置 | 计划（预计时刻） |
|---|---:|---|---|---|
| **A 应删/应改**（方案过时/矛盾，修方案即消失） | 11 | H-10 体积指标失真；H-20 Vue3+Vite+Pinia；H-26·H-78 Astro；H-81 Cloudflare Pages；H-30 `web/src/locales` 路径；H-108 `pnpm build`+`go generate`；H-126 签名公钥 3b7bc753 已作废（现行 7bcfa9d8）；U-33 指名的 `build.ps1` 不存在；D-01 自述"未开工"与"已实测"矛盾；D-26 把 HAP 包体积当壳目录体积 | 直接改方案，**不排期** | §1.2/§1.3 **本轮已改**；其余 2026-12-13 18:00 前 |
| **C 缺实现** | 18 | FTP(H-02)、Metalink(H-04)、Linux/Docker(H-09)、5 个设计模块目录(H-29)、tracker 多 CDN 合并(H-52)、tracker 健康度(H-53)、磁力元数据落盘(H-54)、xtheme 规范/安装(H-75/H-76)、Windows 服务(H-91)、Platform 抽象(H-95)、服务模式+EventLog(H-98)、`--webui-dir`(H-102)、Firefox 扩展(H-106)、媒体嗅探(H-107)；另 H-21/H-46/H-50 = 持久化基座（JSON 快照 vs SQLite） | 分三批：C1 小件（H-54/75/76/91/98/102）6 人日；C2 大件（FTP/Metalink/tracker/嗅探/Firefox/Platform/容器）15–20 人日；C3 基座已裁定保持 JSON + 四条硬化（2026-12-13 已落地 `internal/core/persist/snapshot.go`，回归 `snapshot_test.go`；手册 §3.2 已回写决策点） | C1 2026-12-16 前；C2 12 月底；C3 待 LEAD 定 |
| **D 缺判据/门禁** | 6 | H-11 RSS、H-12 启动、H-14 吞吐、H-113 BT 种子盒 e2e、H-115 UI Playwright、U-50 验收截图包 | 脚本化，接入发布闸门 | `perf-gate.ps1` 已覆盖 H-11/H-12（2026-12-13）；吞吐/UI/BT 2026-12-17 前 |
| **E 缺文档/流程** | 4 | H-31·H-110（无 CI workflow）、H-119 商标声明、H-120 第三方许可声明 | 一次补齐 | 2026-12-16 前，1.5 人日 |
| **F 外部依赖/需真机** | 2 | H-122 M2 AriaNg 实机接管取证、D-22 真机 7 条验收 | 等窗口，串行 | CH-B 恢复后 1 窗 ≤45min（先做离线可验项） |
| **G 方案整体未开工（R-007）** | 16 | D-03…D-25（除已归 A 的 D-01/D-26 与已归 F 的 D-22） | **按里程碑排期，不按条** | M1 3d / M2 5d / M3 5d / M4 4d（`docs/直连下载-排期.md`） |
| **合计** | **57** | — | — | — |

**A 类逐条理由（可直接照改）**

| 条款 | 原文要求 | 现状/矛盾 | 改法 |
|---|---|---|---|
| H-10 | 单 exe ≤20MB | 实测 32.34MiB | 改为分端指标表 + 超限说明流程（**已改 §1.2**） |
| H-20/H-26/H-78/H-81 | Vue3+Vite+Pinia；Astro+Cloudflare Pages | `web/` 仅 `dist/`（vanilla JS）；`website/` 18 个静态 html、scp 部署 | 按出货路径重写技术栈（**已改 §1.3**） |
| H-30 | `web/src/locales` | 词条在 `internal/i18n/locales` | 路径更正 |
| H-108 | `pnpm --filter web build` + `go generate` | 无前端工程；`build-single-portable.ps1:51-53` 复制 `web/dist` | 构建步骤改为"复制 dist + go build" |
| H-126 | 包签名公钥 3b7bc753 | 现行注入 7bcfa9d8，旧钥已作废 | 更新密钥身份表 |
| U-33 | 由 `build.ps1` 校验 `m.*` 长度 | 该脚本不存在 | 改名到现有构建脚本或在 §1.3 说明校验入口 |
| D-01 | 文件头"立项（未开工）" vs 正文"已实测" | 自相矛盾 | 统一为"编译层已现场验证、产物未留档；运行期未验证" |
| D-26 | `harmony/` 402,817B 视为壳体积 | 402,817B 是 HAP 包体积 | 基线改为"HAP 包 402,817B（不含引擎）" |

## 5 方案升级建议（5 条，针对方案本身）

> 状态（2026-12-13 11:5x，LEAD 批复"全部采纳、S2 提前"）：**S2 / S1 已落地**（手册 §1.3 按出货路径重写、§1.2 改分端指标表+超限说明流程）；S3/S4/S5 待办（见下）。

**S1 DoD 体积指标与产物脱节**
- 现状：手册 §1.2 写 ``单 exe 体积 ≤ 20 MB``；实测出货 exe = 33,912,320B（32.34MiB）。
- 问题：DoD 从 v1.x 起就不成立，却仍被当成"红线指标"，导致每次核实都要判 FAIL 但无人处置，指标失效。
- 建议改法：改为**分端指标表**（exe ≤36MB / APK ≤16MB / HAP ≤60MB / ``libxdengine.so`` ≤34MB），并列出当版实测值；把"超限需说明"写成流程而不是硬失败。
- 代价：手册一处修订（0.5h），无需改代码；附带把 ``scripts/perf-gate.ps1`` 纳入发布闸门。

**S2 技术栈表与仓库实际不一致，误导新会话**
- 现状：§1.3 写 ``UI 前端 Vue 3 + Vite + Pinia``、``官网 Astro + Cloudflare Pages``；实际 ``web/`` 只有 ``dist/``（``app.js`` 首行 ``// XDownload WebUI — vanilla JS client over aria2-compatible JSON-RPC.``），无 ``package.json``/``vite.config.*``/``.vue`` 文件；``website/`` 无 ``package.json``，为 18 个静态 html；仓库同时存在 ``desktop/src-tauri``（Tauri 2），但出货路径是 ``scripts/build-single-portable.ps1`` 注释写明的"无 Tauri 壳"。
- 问题：按手册找 ``vite`` 工程会 0 命中，按 Astro 构建官网会无从下手；``desktop/src-tauri`` 的定位（历史壳/可选壳）未在手册说明，容易被当成出货路径。
- 建议改法：按"出货路径优先"重写 §1.3，并新增一行"非出货壳"说明（``desktop/src-tauri`` 现状与保留理由）；§7 WebUI 规范改为以 ``web/dist`` 为唯一实现位。
- 代价：0.5 天文档；收益是少一次"按错栈动手"的返工（本轮核实已为此多花约 20min 排除歧义）。

**S3 手册缺"四端交付与验收"章**
- 现状：439 行覆盖 Windows 端架构/构建/发布，移动端与鸿蒙只有各自子方案，无统一 DoD、无统一证据格式；四端体积/启动/体积门槛分散在 UI 方案与直连设计稿。
- 问题：LEAD 判"方案是否落实"缺少单一出处；每端各写一套判据，口径易漂移（如 HAP ≤60MB 只在设计稿 §10）。
- 建议改法：手册新增 §13「四端交付与验收」，引用两份子方案并把判据统一成三列（**判据命令 / 期望输出 / 证据落盘路径**），作为发布闸门的唯一口径。
- 代价：1 天（撰写+评审），此后每次发布省一次口径对齐。

**S4 里程碑验收缺可执行判据**
- 现状：§11 里程碑写 ``AriaNg 实测可接管``、``DoD 表前 5 项达标``、``双版本自替换+回滚用例通过`` 等自然语言；M1–M5 无一给命令与期望输出。
- 问题：无法机器判定，也无法被第三方复算；与 ``release-evidence.ps1`` 的显式标记风格不一致。
- 建议改法：每条里程碑补 ``判据命令``（如 ``pwsh scripts/perf-gate.ps1``、``xd-tools rpc --method aria2.getGlobalStat``）+ ``期望行``（``PERF-GATE=PASS``）+ 证据路径。
- 代价：每条 0.5h、合计约 1 天；与 S3 同批做可省一半。

**S5 直连设计稿把真机当唯一验收载体，缺"无真机期"分界**
- 现状：§10 七条验收全标"真机 CH-B，M4"；§11 列 U1–U10 未验证项，但未写哪些可离线判、哪些必须真机；当前 CH-B 已关闭（``state\CH-B-CLOSED.lock``）。
- 问题：通道关闭期间方案无法推进"可验证进度"，也无法在恢复后一次性收敛（容易多开窗）。
- 建议改法：补 §10.1「离线判据」（产物 hash/``readelf`` NEEDED+UNDEF/HAP 内 ``libs/arm64-v8a/*.so`` 清单/NAPI 符号导出表）与 §10.2「单窗最小动作集」（一窗 7 条、≤45min、含收尾三样），并标注每条在无真机时的结论级别（``UNVERIFIED(无设备)``）。
- 代价：0.5 天文档；恢复窗口后预计省 1–2 个窗口。

## 6 复算命令（第三方可直接重跑）

``````powershell
# 1) DoD 三项指标（出货 exe，不写 dist/）
pwsh -NoProfile -File scripts/perf-gate.ps1
# 期望：PERF size_mb=… / startup_ms=… / rss_mb=… 三行 + PERF-GATE=PASS|FAIL

# 2) token 单源化（R-006）
pwsh -NoProfile -File scripts/r006-token-e2e.ps1
# 期望：R006-E2E=PASS

# 3) FTP 能力（当前应复现 status=error）
pwsh -NoProfile -File scripts/probe-ftp.ps1
# 期望（现状）：STATUS-RESP 含 unsupported protocol scheme "ftp"

# 4) 条款表工具链复算
go vet ./... ; go test ./internal/config ./internal/rpc ./cmd/XDownload
Get-FileHash dist/v1.4.19/XDownload-1.4.19-portable.exe -Algorithm SHA256
``````

## 7 本轮产物与提交

| 产物 | 说明 |
|---|---|
| ``docs/方案逐条核实-20261213.md`` | 本文件（合并 H/U/D 三表 + 处置 + 建议） |
| ``docs/_verify-handbook.md`` / ``docs/_verify-ui-ohos.md`` | 两份原始核实片段（保留供复核） |
| ``scripts/perf-gate.ps1`` | H-10/H-11/H-12 判据脚本（Size/RSS/启动） |
| ``scripts/probe-ftp.ps1`` | H-02 FTP 能力探针（建任务 + tellStatus） |
| ``scripts/r006-token-e2e.ps1`` | R-006 沙盘回归（token 双形态 + 401 来源） |
| 提交 | ``d45ed69``（日志格式修复 + 两个判据脚本），基于 ``0d321c1``（R-006 主体） |

> 发布纪律：本轮**未发版、未动真机（CH-B 按令不申请）、未做长构建**；R-006 仍待 LEAD 判定后随版本发布。
"@

[System.IO.File]::WriteAllText($out, $head, $utf8)
$lines = (Get-Content $out -Encoding UTF8).Count
Write-Output "WROTE=$out lines=$lines bytes=$((Get-Item $out).Length)"
Write-Output "COUNTS H=$($cH.total)($($cH.d)/$($cH.p)/$($cH.n)) U+D=$($cU.total)($($cU.d)/$($cU.p)/$($cU.n)) TOTAL=$($tot.total)($($tot.d)/$($tot.p)/$($tot.n))"
