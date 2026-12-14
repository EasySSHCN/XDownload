# CH-D 装 OpenSSH 的路径排除记录（2026-12-14 03:2x–03:3x 实测）

> 目的：把"哪些路走不通、为什么"留档，避免下个会话重新试错（案例库规则：**排除项要进文档，不要只留在会话里**）。
> 结论先行：**装 OpenSSH Server 必须先有一次 RDP 交互式会话**（或 CH-D 本机操作）；WinRM 不可行。

## 1 已排除的三条路（LEAD 实测，证据原文照录）

| # | 路径 | 实测结果 | 排除依据 |
|---|---|---|---|
| ① | **WinRM 5985 跑 `Start-Process`** | 内部 cmdlet（`whoami` / `Get-Service` / `Get-WindowsCapability`）**全 OK**；`Start-Process` → **「拒绝访问」** | 与 DoCert 2026-12-13 12:31 实证一致：WinRM 会话禁建子进程 |
| ② | **WinRM 走 FOD（`Add-WindowsCapability`）** | 命令返回 `ADD-OK`，但 `State` 仍 **`NotPresent`**；`dism /get-features` **无 OpenSSH 项** | **Win Server 2016（14393）不提供 OpenSSH 的 FOD** |
| ③ | **手工装 Win32-OpenSSH** | 下载 4.63MB ✓、解压 ✓；`Install-sshd.ps1` 第一步 `sc.exe sdset` → **「程序 sc.exe 无法运行: 拒绝访问」**；`New-Service` 同样不可用 | **WinRM 会话禁"创建服务"**（服务安装是系统级操作） |

**试探物清理**：`C:\Windows\Temp\openssh-bootstrap` 已删、`sshd` 无残留 —— 测试机零足迹。

## 2 由此得到的执行约束（写进执行单）

1. **RDP 窗口的唯一必要动作** = 在交互式会话里创建服务（`Install-sshd.ps1` 或 `Add-WindowsCapability`（若系统支持））；
2. **所有非服务类验证可留在 WinRM/SSH 侧**：`Get-Service sshd`、`Get-NetFirewallRule *ssh*`、`ssh xmmaster@…` 连通性——**WinRM 能跑 cmdlet 就跑 cmdlet，不必占用 RDP 窗口时间**；
3. **窗口最小化**：RDP 只用于 `Install-sshd.ps1`（约 1–2 分钟），装完立即关闭并断言 `mstsc=0`（`scripts/chd-ssh-bootstrap.ps1` 的 `finally` 已保证）；
4. **若 LB 不允许开任何 RDP**：装 SSH 这件事在夜间无法完成——需 LB/项目方在 CH-D 本机操作，或改回 RDP 跑冒烟（执行单已含"RDP 两端关闭"双侧证据）。

## 3 待 LB 决策项

- **A**：批准一次 ≤10 分钟 RDP（只跑 `Install-sshd.ps1`），守卫脚本保证开完必关 + `mstsc=0` 断言 + 证据落盘；
- **B**：不批 RDP ⇒ 装 SSH 押后，v1.4.20 发布链改用 RDP 交互式执行（执行单已支持，含两端关闭证据）。

## 4 复算命令（可复核）

```powershell
# 本机侧（守卫脚本，-DryRun 不开窗）
pwsh -NoProfile -File .\scripts\chd-ssh-bootstrap.ps1 -DryRun
# 期望：PRE mstsc_count=0 / rdp3389_reachable=True / cmdkey_has_target=True / DRYRUN-OK
```
