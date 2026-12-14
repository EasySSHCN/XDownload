# chd-ssh-bootstrap.ps1 —— CH-D 一次性装 OpenSSH Server 的「窗口生命周期守卫」
#
# 背景（2026-12-14）：v1.4.20 发布链需要在 CH-D 上跑被测 exe；WinRM 禁子进程、RDP 有窗口且
# 昨晚因 mstsc 残留被 LB 点名。LB 已批准在 CH-D 装 OpenSSH Server（装完后续全走 SSH 无窗口）。
#
# 本脚本只做「本地这一侧的守卫」：
#   1) 前置：mstsc 计数必须为 0（不许叠加窗口）；3389 可达；cmdkey 凭据就绪（不落明文）
#   2) 启动唯一一个 mstsc，并把「必须关闭」写进 finally —— 任何异常/中断都强制关闭
#   3) 关闭后断言 mstsc 计数 = 0，并把 pre/post 快照写入台账证据目录
#   4) 远端命令（Add-WindowsCapability / sshd / 验证）在 RDP 会话内执行，脚本打印成块供粘贴或自动化
#
# 用法：
#   .\scripts\chd-ssh-bootstrap.ps1 -DryRun            # 只做前置检查与命令打印，不开窗口
#   .\scripts\chd-ssh-bootstrap.ps1 -ConfirmRdpWindow  # 真正开窗口（须 LB/LEAD 明示批准后）
param(
    [string]$HostIp = '192.168.200.26',
    [string]$User   = 'xmmaster',
    [int]$WindowMinutes = 10,
    [switch]$ConfirmRdpWindow,
    [switch]$DryRun
)
$ErrorActionPreference = 'Stop'
$stamp = Get-Date -Format 'yyyyMMdd-HHmmss'
$evDir = Join-Path (Split-Path -Parent $PSScriptRoot) 'docs\chd-ssh-bootstrap'
New-Item -ItemType Directory -Force -Path $evDir | Out-Null
$ev = Join-Path $evDir "bootstrap-$stamp.txt"
function Log([string]$m) { $line = "[{0}] {1}" -f (Get-Date -Format 'HH:mm:ss'), $m; Write-Output $line; Add-Content -Path $ev -Value $line -Encoding UTF8 }

# ---------- 1) 前置 ----------
$mstscBefore = @(Get-Process mstsc -ErrorAction SilentlyContinue)
Log "PRE mstsc_count=$($mstscBefore.Count) host=$HostIp user=$User window_minutes=$WindowMinutes dry_run=$DryRun"
if ($mstscBefore.Count -gt 0) {
    Log 'ABORT 已有 mstsc 进程在跑（不允许叠加窗口；先关闭再重试）'
    exit 2
}
$tcp = Test-NetConnection -ComputerName $HostIp -Port 3389 -InformationLevel Quiet -WarningAction SilentlyContinue
Log "PRE rdp3389_reachable=$tcp"
if (-not $tcp) { Log 'ABORT 3389 不可达'; exit 2 }
$cred = cmdkey /list 2>&1 | Select-String -Pattern $HostIp
Log "PRE cmdkey_has_target=$([bool]$cred)"
if (-not $cred) { Log 'WARN 未发现该目标的存储凭据；mstsc 会弹凭据框（禁止手输明文，改用 cmdkey /generic 预存）' }

# ---------- 2) 远端命令块（在 RDP 会话内执行）----------
$remoteBlock = @"
# —— 在 CH-D 的 RDP 会话里以管理员 PowerShell 执行 ——
# 依据 docs/chd-openssh-install-paths-20261214.md：WinRM 可跑 cmdlet 但禁"创建服务"，
# 故 RDP 窗口的唯一必要动作就是装服务；验证类命令可留给 WinRM/SSH。

# [A] 先查该系统的 capability 是否存在（Win Server 2016/14393 实测 NotPresent，不提供 FOD）
Get-WindowsCapability -Online | Where-Object Name -like 'OpenSSH.Server*' | Select-Object Name,State

# [B] 若 [A] 有可安装项（Server 2019+ / 需 Internet 时的 FOD）：
# Add-WindowsCapability -Online -Name OpenSSH.Server~~~~0.0.1.0
# 否则（Server 2016）用 Win32-OpenSSH 包内的 Install-sshd.ps1（本步必须交互式，WinRM 会「拒绝访问」）

# [C] 启动与自启
Start-Service sshd
Set-Service -Name sshd -StartupType Automatic
Get-Service sshd | Select-Object Name,Status,StartType

# [D] 防火墙（若规则未随包创建）
Get-NetFirewallRule -Name *ssh* -ErrorAction SilentlyContinue | Select-Object Name,Enabled,Direction,Direction

# 记录：把 [A][C][D] 输出原文贴回台账
"@
Log 'REMOTE_BLOCK_BEGIN'
Write-Output $remoteBlock
Log 'REMOTE_BLOCK_END'

if ($DryRun) {
    Log 'DRYRUN 结束：未开窗口、未改 CH-D 任何配置'
    $after = @(Get-Process mstsc -ErrorAction SilentlyContinue)
    Log "POST mstsc_count=$($after.Count)"
    "DRYRUN-OK evidence=$ev"
    exit 0
}

if (-not $ConfirmRdpWindow) {
    Log 'ABORT 需要 -ConfirmRdpWindow 且须 LB/LEAD 明示批准（本机禁跑红线 + mstsc 残留事故）'
    exit 2
}

# ---------- 3) 开窗口 + 强制关闭 ----------
$rdpFile = Join-Path $env:TEMP "chd-$stamp.rdp"
@(
    "full address:s:$HostIp",
    "username:s:$User",
    "screen mode id:i:2",
    "desktopwidth:i:1280",
    "desktopheight:i:800",
    "authentication level:i:0",
    "prompt for credentials:i:0",
    "promptcredentialonce:i:1"
) | Set-Content -Path $rdpFile -Encoding ASCII

$proc = $null
try {
    Log 'RDP_LAUNCH'
    $proc = Start-Process mstsc.exe -ArgumentList @($rdpFile) -PassThru
    $deadline = (Get-Date).AddMinutes($WindowMinutes)
    Log "RDP_STARTED pid=$($proc.Id) deadline=$($deadline.ToString('HH:mm:ss'))"
    while ((Get-Date) -lt $deadline) {
        Start-Sleep -Seconds 5
        if ($proc.HasExited) { Log 'RDP_EXITED_EARLY'; break }
    }
    Log 'RDP_WINDOW_TIME_UP'
}
finally {
    # 无论成功/异常/中断，都强制关闭本脚本启动的窗口
    try {
        if ($proc -and -not $proc.HasExited) { Stop-Process -Id $proc.Id -Force -ErrorAction Stop; Log "RDP_KILLED pid=$($proc.Id)" }
    } catch { Log "RDP_KILL_FAILED err=$($_.Exception.Message)" }
    Start-Sleep -Seconds 2
    $after = @(Get-Process mstsc -ErrorAction SilentlyContinue)
    Log "POST mstsc_count=$($after.Count)"
    if ($after.Count -ne 0) { Log 'POST_WARN 仍有 mstsc 残留（非本脚本启动？人工核查）' }
    Remove-Item $rdpFile -Force -ErrorAction SilentlyContinue
    Log "POST rdpfile_removed=$(-not (Test-Path $rdpFile))"
}
"BOOTSTRAP-DONE evidence=$ev"
