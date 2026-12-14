# archive-release.ps1 —— 发布物归档：dist\v<ver> → 软件端\v<ver>\产物（ARCH-20261128）
# 用法: powershell -File scripts\archive-release.ps1 -Version 1.1.5
# 行为: 复制 portable exe / sig / SHA256SUMS.txt / xdownload-api.exe / latest.json 到
#       XDownload\软件端\v<ver>\产物\；已存在则覆盖（产物以 dist 为权威源）。
param(
    [Parameter(Mandatory=$true)][string]$Version
)
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent   # 甲迁移 2026-12-08: 单仓上提后 scripts 父=仓库根（原两级上=外层根口径作废）   # XDownload\
$dist = Join-Path $root "dist\v$Version"
$dest = Join-Path $root "软件端\v$Version\产物"
if (-not (Test-Path $dist)) { throw "未找到构建产物目录: $dist" }
New-Item -ItemType Directory -Force $dest | Out-Null

$exe    = Join-Path $dist "XDownload-$Version-portable.exe"
$sig    = Join-Path $dist "XDownload-$Version-portable.exe.sig"
$sums   = Join-Path $dist "SHA256SUMS.txt"
$api    = Join-Path $dist "xdownload-api.exe"
$latest = Join-Path $root "website\versions\latest.json"

foreach ($f in @($exe, $sig, $sums)) {
    if (Test-Path $f) { Copy-Item $f $dest -Force } else { Write-Host "  [跳过] 缺失: $f" }
}
if (Test-Path $api)   { Copy-Item $api $dest -Force }
if (Test-Path $latest){ Copy-Item $latest (Join-Path $dest 'latest.json') -Force }

Write-Host "✅ v$Version 发布物已归档 → $dest"
Get-ChildItem $dest | ForEach-Object { Write-Host ("  - {0}  {1:N0} B" -f $_.Name, $_.Length) }
