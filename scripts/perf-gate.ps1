# perf-gate.ps1 - DoD gates for XDownload (per-end size / startup / resident RSS). ASCII only.
# Size limits follow handbook 1.2 per-end table (2026-12-13, LEAD approved).
# Startup keeps the original 500 ms DoD: do NOT re-baseline to make it green.
# RSS sampling definitions (must stay explicit, they differ by ~3x):
#   rss_early_mb  = right after RPC ready (transient, BT bootstrap may not have started) -> INFO only
#   rss_resident  = no task, after BT/DHT/UPnP bootstrap settles (30 s) -> this one gates <=50 MB
#
# ==== 红线与本机闸（LB 2026-12-13 21:41，最高优先级）====
# 红线：禁止在本机运行被测产品的 Windows 端可执行文件（XDownload*.exe / xd-tools.exe / 任何 build 出的 exe）。
# 本机闸默认拒绝：不传 -AllowRunOnThisMachine 时，本脚本【只跑静态体积段】（size_exe/apk/hap/so），
#   不复制 exe 到临时目录、不起进程、不量 startup/RSS；末行打印
#   PERF-GATE=UNVERIFIED(本机禁跑Windows端) 并以退出码 0 结束（"待环境"，与 PASS 可区分）。
# 传 -AllowRunOnThisMachine 才走原行为（会启动被测 exe = 违反红线），且输出 WARN 一行；仅限
#   CH-D（Win Server 2016 192.168.200.26，走审批）或 LB 明确授权的场景。
# 替代路径：① go test ./... 单测；② 静态校验（体积/SHA256/strings）；③ CH-D 上量 startup/RSS；④ 线上 HTTP 回读。
param(
  [string]$Version = '1.4.19',
  [int]$Port = 16979,
  [double]$ExeLimitMB = 36,
  [double]$ApkLimitMB = 18,
  [double]$HapGatewayLimitMB = 2,
  [double]$SoLimitMB = 34,
  [double]$RssLimitMB = 50,
  [int]$StartupLimitMs = 500,
  [int]$SettleSeconds = 30,
  [switch]$AllowRunOnThisMachine   # 默认拒绝：不传则本机禁跑被测 Windows exe
)
$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot

function Get-SizeInfo([string]$relPath, [double]$limitMB) {
  $p = Join-Path $repo $relPath
  if (-not (Test-Path $p)) { return [pscustomobject]@{ mb = -1; limit = $limitMB; ok = $false; missing = $true } }
  $mb = [math]::Round((Get-Item $p).Length / 1MB, 2)
  return [pscustomobject]@{ mb = $mb; limit = $limitMB; ok = ($mb -le $limitMB); missing = $false }
}

$sizeOk = $true
$targets = @(
  @{ label = 'exe'; path = ("dist\v{0}\XDownload-{0}-portable.exe" -f $Version); limit = $ExeLimitMB },
  @{ label = 'apk'; path = 'android-shell\app\build\outputs\apk\debug\app-debug.apk'; limit = $ApkLimitMB },
  @{ label = 'hap'; path = 'harmony\entry\build\default\outputs\default\entry-default-signed.hap'; limit = $HapGatewayLimitMB },
  @{ label = 'so';  path = 'android-shell\app\src\main\jniLibs\arm64-v8a\libxdengine.so'; limit = $SoLimitMB }
)
foreach ($tg in $targets) {
  $info = Get-SizeInfo $tg.path $tg.limit
  if ($info.missing) {
    Write-Output ("PERF size_{0}=MISSING path={1}" -f $tg.label, $tg.path)
    $sizeOk = $false
    continue
  }
  $verdict = if ($info.ok) { 'PASS' } else { 'FAIL' }
  Write-Output ("PERF size_{0}_mb={1} limit_mb={2} {3}={4}" -f $tg.label, $info.mb, $info.limit, $tg.label.ToUpper(), $verdict)
  if (-not $info.ok) { $sizeOk = $false }
}

# ---- 本机闸（默认拒绝）：静态体积段已跑完；以下"复制 exe + 起进程 + 量 startup/RSS"段本机不执行 ----
if (-not $AllowRunOnThisMachine) {
  Write-Output 'PERF localrun=DENIED(本机禁跑Windows端) 静态段=已执行（上方 size 行） start/rss=未执行'
  Write-Output ("PERF-GATE=UNVERIFIED(本机禁跑Windows端) size_ok={0} startup=UNVERIFIED rss=UNVERIFIED" -f $sizeOk)
  Write-Output 'PERF 替代路径: ① 静态: 上方 size 行 + Get-FileHash；② 单测 go test ./...；③ CH-D 上带 -AllowRunOnThisMachine 量 startup/RSS；④ 线上 HTTP 回读'
  exit 0
}
Write-Output 'WARN: 本机运行违反 LB 2026-12-13 21:41 红线，仅在 CH-D/LB 授权场景使用'

$src = Join-Path $repo ("dist\v{0}\XDownload-{0}-portable.exe" -f $Version)
if (-not (Test-Path $src)) { Write-Output "PERF-GATE=FAIL reason=exe-missing"; exit 1 }

$t = Join-Path $env:TEMP ('xd-perf-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $t | Out-Null
$run = Join-Path $t (Split-Path $src -Leaf)
Copy-Item $src $run -Force

$psi = New-Object System.Diagnostics.ProcessStartInfo
$psi.FileName = $run
$psi.Arguments = "-headless -portable -rpc-port $Port"
$psi.WorkingDirectory = $t
$psi.UseShellExecute = $false
$psi.EnvironmentVariables['APPDATA'] = (Join-Path $t 'appdata')
$sw = [System.Diagnostics.Stopwatch]::StartNew()
$p = [System.Diagnostics.Process]::Start($psi)
trap { try { if ($p -and -not $p.HasExited) { $p.Kill() } } catch {}; Write-Output "PERF-GATE=FAIL reason=$($_.Exception.Message)"; exit 1 }

$ready = $false
$deadline = (Get-Date).AddSeconds(30)
$ep = New-Object System.Net.IPEndPoint([System.Net.IPAddress]::Loopback, $Port)
while ((Get-Date) -lt $deadline) {
  $sk = New-Object System.Net.Sockets.Socket([System.Net.Sockets.AddressFamily]::InterNetwork, [System.Net.Sockets.SocketType]::Stream, [System.Net.Sockets.ProtocolType]::Tcp)
  try { $sk.Connect($ep); $ready = $true } catch { } finally { try { $sk.Close() } catch {} }
  if ($ready) { break }
  if ($p.HasExited) { break }
  Start-Sleep -Milliseconds 20
}
$sw.Stop()
$startupMs = if ($ready) { [int]$sw.Elapsed.TotalMilliseconds } else { -1 }
$startupOk = ($ready -and $startupMs -le $StartupLimitMs)
$startupVerdict = if ($startupOk) { 'PASS' } else { 'FAIL' }
Write-Output ("PERF ready={0} startup_ms={1} startup_limit_ms={2} STARTUP={3}" -f $ready, $startupMs, $StartupLimitMs, $startupVerdict)

Start-Sleep -Seconds 2
$p.Refresh()
$rssEarly = if ($p.HasExited) { -1 } else { [math]::Round($p.WorkingSet64 / 1MB, 1) }
Write-Output ("PERF rss_early_mb={0} rss_mode=ready+2s(transient) RSS_EARLY=INFO" -f $rssEarly)

Start-Sleep -Seconds $SettleSeconds
$p.Refresh()
$rssResident = if ($p.HasExited) { -1 } else { [math]::Round($p.WorkingSet64 / 1MB, 1) }
$rssOk = ($rssResident -gt 0 -and $rssResident -le $RssLimitMB)
$rssVerdict = if ($rssOk) { 'PASS' } else { 'FAIL' }
Write-Output ("PERF rss_resident_mb={0} rss_limit_mb={1} rss_mode=no-task-after-{2}s(BT bootstrap settled) RSS={3}" -f $rssResident, $RssLimitMB, $SettleSeconds, $rssVerdict)
Write-Output "PERF note=RSS gates on rss_resident (stable); rss_early is transient and must not be used for DoD"

try { if (-not $p.HasExited) { $p.Kill() } } catch {}
$p.WaitForExit(5000) | Out-Null
$deadline2 = (Get-Date).AddSeconds(5)
while ((Get-Date) -lt $deadline2) {
  try { Remove-Item -Recurse -Force $t -ErrorAction Stop; break } catch { Start-Sleep -Milliseconds 200 }
}

$overall = ($sizeOk -and $startupOk -and $rssOk)
$overallText = if ($overall) { 'PASS' } else { 'FAIL' }
Write-Output ("PERF-GATE={0}" -f $overallText)
if (-not $overall) { exit 1 }
