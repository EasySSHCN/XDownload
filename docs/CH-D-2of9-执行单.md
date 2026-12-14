# CH-D 2/9 执行单（RDP 交互式 · 人工触发 · 明天上午）

> 批复：LEAD 2026-12-13 23:02 **有条件批准**；**LB 23:1x 二次确认：按钮授权适用 CH-A/B/C/D 全部四通道**（已写入工作区 `AGENTS.md`「测试机按钮操作授权」），CH-D 按钮测试 LEAD 可自己点；四条边界照旧（见 §0），并新增 **§1.5 跑前确认路由**。
> 目的：在红线（LB 2026-12-13 21:41 禁本机跑 Windows 端）下，补齐 `release.ps1` 2/9 的冒烟判据 `SMOKE-RESULT=PASS`。

## 0 LB 四条边界（23:1x 裁定，**执行纪律，逐条可验证**）

| # | 边界 | 具体化（在执行单内的落点） |
|---|---|---|
| ① | **出了问题及时汇报** | 冒烟中任何异常（进程崩/超时/非预期输出）⇒ **立即停止 + 留证（截图/日志原文）+ 当场报 LEAD 与 LB**；**禁止“再试一次看看”** |
| ② | **别把测试机整挂** | 只跑执行单清单（`release.ps1` 2/9）；**不装驱动/不改服务/不动注册表/不重启**；**同一时刻只允许一个冒烟进程**（跑前跑后各取一次 `Get-Process xdownload*` 快照比对） |
| ③ | **别往外乱发数据** | **跑前 `Get-NetRoute -DestinationPrefix 0.0.0.0/0` 确认默认网关指向内网**；`smoke-gate` 只打回环/CH-D 内网；**脚本若有外呼段（OTA/官网），跳过并标注**；发现公网路由 ⇒ 先报 LB 再动 |
| ④ | **只测项目本身** | 只跑 XDownload 冒烟相关；不装别的软件、不点无关按钮、不顺手试其他功能 |

**与既有规则的关系（三条不变）**：21:41 本机红线不变（授权的是**测试机**，非本机）；CH-A/B `coord_apply` 审批制不变（授权的是"批了之后按钮可 LEAD 自己点"，不是"不用批"）；收尾规范不变（保留干净 APP 在机、不得卸载）。

## 1.5 跑前必做：确认路由只指向测试目标（LB"别往外乱发数据"落地）

```powershell
Get-NetRoute -DestinationPrefix 0.0.0.0/0 | Format-Table -AutoSize ifIndex,DestinationPrefix,NextHop,RouteMetric
```

- **判据**：默认网关 `NextHop` 必须指向 CH-D 内网网段（`192.168.200.*`）；**发现公网路由/多默认路由 ⇒ 先报 LB，不开跑**；
- 跑前把该命令输出原文贴进台账（与三判据一并归档）；
- `smoke-gate` 只打回环/CH-D 内网；脚本外呼段（OTA/官网/远端仓库）**跳过并标注**。

## 1 入口与登录人（**待定，明天上午前确认**）

| 项 | 结论 |
|---|---|
| 入口 | **RDP 3389 交互式**（`192.168.200.26`，用户 `xmmaster`）。**WinRM 5985 不通**：禁建子进程，`Start-Process` 会被拒（DoCert 2026-12-13 12:31 已实证） |
| 登录人 | **LB 23:1x 已授权：LEAD 可自己执行**（含按钮测试）；若 LB 明早改口"LB 本人"，以 LB 现场为准。**放窗前仍需 LB 一句话确认"谁登"** |
| 标记口径 | 结果标注 **`人工触发、非无人值守`**（不许写成“无人执行”） |

## 2 最小执行步骤（人工，约 2–3 分钟）

在 RDP 会话里的 PowerShell（工作目录 = XDownload 仓库根）：

```powershell
# 1) 构建单进程便携版（若仓库已有 dist\v1.4.19 产物可跳过，由执行人决定）
pwsh -NoProfile -File .\scripts\build-single-portable.ps1 -Version 1.4.19

# 2) 只跑冒烟（= release.ps1 2/9 的实质），必须由它自己打印机读标记
pwsh -NoProfile -File .\scripts\smoke-gate.ps1 -Version 1.4.19
```

**通过判据（三条同时成立，逐一留证）**

| # | 判据 | 采集方式 |
|---|---|---|
| ① | `smoke-gate` 退出码 = 0 | `$LASTEXITCODE` 原值贴出 |
| ② | 输出**含** `SMOKE-RESULT=PASS` | 复制该行原文 |
| ③ | 输出**不含** `SMOKE-RESULT=FAIL` | `Select-String -Pattern 'SMOKE-RESULT=FAIL'` 必须 0 命中 |

**产物绑定（防“验的不是发布物”）**

```powershell
Get-FileHash .\dist\v1.4.19\xdownload.exe -Algorithm SHA256
(Get-Item .\dist\v1.4.19\xdownload.exe).Length
```

## 3 收尾（无论通过与否）

1. 关掉冒烟起的进程：`Get-Process xdownload -ErrorAction SilentlyContinue | Stop-Process -Id $_.Id`（只按 PID，不按名批量杀其他会话的进程）；
2. 退出被测程序窗口、清理 `%TEMP%\xd-smoke-*`；
3. **不改 CH-D 系统配置、不重启、不做环境调优**（批复红线）；
4. **关闭 RDP 的两端**（LB 2026-12-14 00:4x 事故更正）：远端会话 logoff **且** 本机 `mstsc` 客户端窗口关闭（`Get-Process mstsc` 计数=0；或由操作人手动叉掉）——**"断开连接 ≠ 关闭客户端"，收尾证据必须双侧**（远端 logoff 事件/输出 + 本机进程计数）；
5. 台账追加释放行 `[XDownload项目会话20261213+HH:mm] 释放 CH-D`，并把三条判据原文写进 `coord/inbox/XDownload.md`。

## 4 通过之后

- 在 CH-D 上继续 `pwsh -File .\scripts\release.ps1 -Version 1.4.19 -SiteVersion <sv>` 走 3/9~9/9（同一交互式会话内，仍是人工触发）；
- 若 2/9 未拿到 `SMOKE-RESULT=PASS`，**不进入 3/9**，把失败原文（末 40 行）原样带回，按失败处置，**不得改判据**。
