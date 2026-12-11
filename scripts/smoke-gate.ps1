# smoke-gate.ps1 —— XDownload 发版冒烟门禁（移植 EasySSH F-P-02，push/release 前强制执行）
# 门禁项:
#   1) 产物存在性（dist\v<ver>\XDownload-<ver>-portable.exe）
#   2) 嵌入标记校验（xdownload.addUri / view-settings / titlebar / set-dl-dir）
#   3) 启动冒烟（隔离目录，单进程口径：进程数=1 + 16800 监听 + WebUI 200 → 强制结束）
# 任一失败 → 中止发布并写入 release-log.md。
# SMOKE-NOSKIP-20261212：**不再有「应急发布 SKIPPED」分支**。任何原因导致未 PASS（含传入已废弃的
#   -SkipSmoke、产物缺失、标记缺失、启动冒烟失败）一律打印红字 + 留痕「冒烟门禁未通过，发布中止」+ throw。
#   -SkipSmoke 参数仅为兼容旧调用而保留，传入即失败（门禁不可跳过）。
param(
    [Parameter(Mandatory=$true)][string]$Version,
    [string]$Exe,
    [switch]$SkipSmoke   # 【已废弃】传入即视为「冒烟门禁未通过」并 throw，不再写 SKIPPED 放行
)
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent   # 甲迁移 2026-12-08: 单仓上提后 scripts 父=仓库根（原两级上=外层根口径作废）
if (-not $Exe) { $Exe = Join-Path $root "dist\v$Version\XDownload-$Version-portable.exe" }

function Write-GateLog([string]$Stage, [string]$Result, [string]$Reason = '') {
    $stamp = (Get-Date).ToString('yyyy-MM-dd HH:mm:ss')
    $r = ($Reason -replace '\r?\n', ' / ').Trim()
    if ($r.Length -gt 200) { $r = $r.Substring(0, 200) + '…' }
    $line = "- $stamp [dev-machine] v$Version $Stage`: $Result" + $(if ($r) { " — 原因: $r" } else { '' })
    Add-Content (Join-Path $PSScriptRoot 'release-log.md') $line -Encoding UTF8
}
function Fail([string]$why) {
    # SMOKE-NOSKIP-20261212：失败口径统一 —— 红字 + 留痕「冒烟门禁未通过，发布中止」+ throw
    Write-GateLog '冒烟门禁' 'FAIL' $why
    Write-GateLog '冒烟门禁' 'ABORT' '冒烟门禁未通过，发布中止'
    Write-Output 'SMOKE-RESULT=FAIL'
    Write-Host ('  ✗ 冒烟门禁未通过：' + $why) -ForegroundColor red
    Write-Host '冒烟门禁未通过，发布中止' -ForegroundColor red
    throw "冒烟门禁未通过，发布中止: $why"
}

# SMOKE-NOSKIP-20261212：-SkipSmoke 已废弃 —— 传入即判定「冒烟门禁未通过」（不再写 SKIPPED 放行）。
# 判据与其它失败一致：红字 + 留痕 + throw；调用方（release.ps1 0/9）另有同名参数级拒绝。
if ($SkipSmoke) {
    Write-Host '  ✗ 禁止跳过冒烟门禁（-SkipSmoke 已废弃）；必须真实执行 smoke-gate 并 PASS，SKIPPED 即中止发布' -ForegroundColor red
    Write-GateLog '冒烟门禁' 'FAIL' '禁止跳过冒烟门禁（-SkipSmoke 已废弃）'
    Write-Output 'SMOKE-RESULT=FAIL'
    Write-Host '冒烟门禁未通过，发布中止' -ForegroundColor red
    throw '冒烟门禁未通过，发布中止（-SkipSmoke 已废弃：必须真实执行 smoke-gate 并 PASS，SKIPPED 即中止发布）'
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
# SINGLE-PROCESS-20261202：R-20261129-001 起为真单进程（无 xdownload-core 子进程），
# 旧双进程口径在此必假阴性 → 门禁改为：进程数=1 + 16800 监听 + WebUI 200。
$procs = @(Get-Process | Where-Object { $_.Path -like "$tmp*" })
$portOk  = netstat -ano | Select-String ':16800\s+.*LISTENING'
$uiOk    = $false
try { $r = Invoke-WebRequest -Uri 'http://127.0.0.1:16800/ui/?probe=1' -UseBasicParsing -TimeoutSec 5; $uiOk = ($r.StatusCode -eq 200) } catch {}
Get-Process | Where-Object { $_.Path -like "$tmp*" } | Stop-Process -Force -ErrorAction SilentlyContinue
Start-Sleep 1
Remove-Item $tmp -Recurse -Force -ErrorAction SilentlyContinue

if ($procs.Count -ne 1) { Fail ("冒烟: 进程数=" + $procs.Count + "（单进程口径应为 1）") }
if (-not $portOk)   { Fail '冒烟: 16800 未监听' }
if (-not $uiOk)     { Fail '冒烟: WebUI 非 200' }
Write-Host '  ✓ 启动冒烟通过（单进程 + 16800 监听 + WebUI 200，已清理）'

# SMOKE-RESULT=PASS 是**机器判据**（走 stdout，父进程 release.ps1 用 *>&1 捕获后逐字匹配）；
# 下面那句 Write-Host 只是人看的界面文字 —— 切勿把判据写成 Write-Host（PS 5.1 信息流不经管道）。
Write-Output 'SMOKE-RESULT=PASS'
Write-GateLog '冒烟门禁' 'PASS'
Write-Host "冒烟门禁 PASS ✓ (v$Version)" -ForegroundColor Green
