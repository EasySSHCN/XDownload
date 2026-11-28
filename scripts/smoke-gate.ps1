# smoke-gate.ps1 —— XDownload 发版冒烟门禁（移植 EasySSH F-P-02，push/release 前强制执行）
# 门禁项:
#   1) 产物存在性（xdownload.exe 在交付目录）
#   2) 嵌入标记校验（xdownload.addUri / settings-view / titlebar 三标记）
#   3) 启动冒烟（分离启动 → 8 秒内 shell+core 双进程存活 + 16800 监听 → 强制结束）
# 任一失败 → 中止发布并写入 release-log.md。
# 应急绕过：-SkipSmoke（仅限应急发布，自动留痕）。
param(
    [Parameter(Mandatory=$true)][string]$Version,
    [string]$Exe,
    [switch]$SkipSmoke
)
$ErrorActionPreference = 'Stop'
$root = Split-Path (Split-Path $PSScriptRoot -Parent) -Parent
if (-not $Exe) { $Exe = Join-Path $root "desktop\src-tauri\target\release\xdownload-desktop.exe" }

function Write-GateLog([string]$Stage, [string]$Result, [string]$Reason = '') {
    $stamp = (Get-Date).ToString('yyyy-MM-dd HH:mm:ss')
    $r = ($Reason -replace '\r?\n', ' / ').Trim()
    if ($r.Length -gt 200) { $r = $r.Substring(0, 200) + '…' }
    $line = "- $stamp [dev-machine] v$Version $Stage`: $Result" + $(if ($r) { " — 原因: $r" } else { '' })
    Add-Content (Join-Path $PSScriptRoot 'release-log.md') $line -Encoding UTF8
}
function Fail([string]$why) {
    Write-GateLog '冒烟门禁' 'FAIL' $why
    throw "冒烟门禁失败: $why"
}

if ($SkipSmoke) {
    Write-GateLog '冒烟门禁' 'SKIPPED' '应急发布，人工负责'
    Write-Host '⚠ 冒烟门禁已跳过（已留痕）' -ForegroundColor Yellow
    exit 0
}

# 1) 产物存在
if (-not (Test-Path $Exe)) { Fail "产物不存在: $Exe" }
Write-Host "  ✓ 产物存在: $Exe ($([math]::Round((Get-Item $Exe).Length/1MB,1)) MB)"

# 2) 嵌入标记校验
$bytes = [IO.File]::ReadAllBytes($Exe)
$text = [Text.Encoding]::ASCII.GetString($bytes)
foreach ($m in @("xdownload.addUri", "view-settings", "titlebar", "set-dl-dir")) {
    if (-not $text.Contains($m)) { Fail "嵌入标记缺失: $m" }
}
Write-Host '  ✓ 嵌入标记校验通过（addUri/view-settings/titlebar/set-dl-dir）'

# 3) 启动冒烟（隔离目录，不碰用户数据）
$tmp = Join-Path $env:TEMP "xd-smoke-$PID"
Remove-Item $tmp -Recurse -Force -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Force $tmp | Out-Null
Copy-Item $Exe (Join-Path $tmp 'xdownload.exe') -Force
Start-Process (Join-Path $tmp 'xdownload.exe') -WorkingDirectory $tmp
Start-Sleep 8
$shellOk = Get-Process | Where-Object { $_.Path -like "$tmp*" -and $_.Name -eq 'xdownload' }
$coreOk  = Get-Process | Where-Object { $_.Path -like "$tmp*" -and $_.Name -eq 'xdownload-core' }
$portOk  = netstat -ano | Select-String ':16800\s.*LISTENING'
Get-Process | Where-Object { $_.Path -like "$tmp*" } | Stop-Process -Force -ErrorAction SilentlyContinue
Start-Sleep 1
Remove-Item $tmp -Recurse -Force -ErrorAction SilentlyContinue

if (-not $shellOk)  { Fail '冒烟: shell 进程未存活' }
if (-not $coreOk)   { Fail '冒烟: core 进程未存活' }
if (-not $portOk)   { Fail '冒烟: 16800 未监听' }
Write-Host '  ✓ 启动冒烟通过（shell+core 双进程 + 16800 监听，已清理）'

Write-GateLog '冒烟门禁' 'PASS'
Write-Host "冒烟门禁 PASS ✓ (v$Version)" -ForegroundColor Green
