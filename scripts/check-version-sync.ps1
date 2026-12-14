# check-version-sync.ps1 —— 软件端 ↔ 官网端 版本号同步校验（硬门禁）
# 规则:
#   1) tauri.conf.json 的 version 必须与本次构建版本一致（数值比较，忽略 v 前缀与后缀）
#   2) UI 文件（index.html/app.js）中所有 vX.Y.Z 版本串，除本次版本外不得有其他版本
#   3) [All] versions/latest.json 的 version 必须等于本次发布版本
#   4) [All] 官网下载页（*/download.html）必须包含本次版本串
# 任一失败 → 退出码 1（构建/发布终止）
param(
    [Parameter(Mandatory=$true)][string]$Version,
    [string]$GoDir,
    [string]$TauriDir,
    [string]$WebRoot,
    [string]$ReleaseRoot,
    [ValidateSet("Software","All")][string]$Scope = "All"
)
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent   # 甲迁移 2026-12-08: 单仓上提后 scripts 父=仓库根（原两级上=外层根口径作废）
if (-not $GoDir)      { $GoDir      = $root }  # 甲迁移 2026-12-08: 上提后仓根即源码根
if (-not $TauriDir)   { $TauriDir   = Join-Path $root "desktop\src-tauri" }
if (-not $WebRoot)    { $WebRoot    = Join-Path $root "website" }
if (-not $ReleaseRoot){ $ReleaseRoot = Join-Path $root "website" }

$numeric = ($Version -replace '^v','' -replace '-.*$','')
$fails = @()

# ---- 1) tauri.conf.json ----
$confPath = Join-Path $TauriDir "tauri.conf.json"
$conf = ([IO.File]::ReadAllText($confPath, [Text.Encoding]::UTF8) | ConvertFrom-Json)
$confNum = ($conf.version -replace '^v','' -replace '-.*$','')
if ($confNum -ne $numeric) {
    $fails += "tauri.conf.json version=$($conf.version) 与构建版本 $Version 不一致"
} else {
    Write-Host "  ✓ tauri.conf.json = $($conf.version)"
}

# ---- 2) UI 文件版本串扫描（剔除缓存参数 ?v= 后扫描） ----
$uiFiles = @((Join-Path $GoDir "web\dist\index.html"), (Join-Path $GoDir "web\dist\app.js"))
foreach ($ui in $uiFiles) {
    if (-not (Test-Path $ui)) { continue }
    $c = [IO.File]::ReadAllText($ui, [Text.Encoding]::UTF8)
    $c = $c -replace '\?v=[\w.\-]+', ''
    $found = [regex]::Matches($c, 'v\d+\.\d+(?:\.\d+)?(?:-[\w.\-]+)?') | ForEach-Object { $_.Value } | Sort-Object -Unique
    $allowed = @($Version, ($Version -replace '-.*$',''), "v$numeric")
    $foreign = @($found | Where-Object { $_ -notin $allowed })
    if ($foreign.Count) {
        $fails += "$([IO.Path]::GetFileName($ui)) 含异版本串: $($foreign -join ', ')（应统一为 $Version）"
    } else {
        Write-Host "  ✓ $([IO.Path]::GetFileName($ui)) 版本串统一"
    }
}

# ---- 3) versions/latest.json（All 范围） ----
if ($Scope -eq "All") {
    $latest = Join-Path $ReleaseRoot "versions\latest.json"
    if (Test-Path $latest) {
        $j = ([IO.File]::ReadAllText($latest, [Text.Encoding]::UTF8) | ConvertFrom-Json)
        if ($j.version -ne "v$numeric" -and $j.version -ne $Version) {
            $fails += "versions/latest.json version=$($j.version) 与发布版本 $Version 不一致"
        } else {
            Write-Host "  ✓ latest.json = $($j.version)"
        }
    }
}

# ---- 4) 官网下载页（All 范围） ----
if ($Scope -eq "All" -and (Test-Path $WebRoot)) {
    $dlPages = Get-ChildItem $WebRoot -Recurse -Filter "download.html"
    $missPages = @()
    foreach ($p in $dlPages) {
        $c = [IO.File]::ReadAllText($p.FullName, [Text.Encoding]::UTF8)
        if (-not $c.Contains("v$numeric")) { $missPages += $p.Directory.Name }
    }
    if ($missPages.Count) {
        $fails += "下载页缺本次版本 v${numeric}: $($missPages -join ', ')"
    } else {
        Write-Host "  ✓ 官网 $($dlPages.Count) 个下载页均含 v$numeric"
    }
}

# ---- 结果 ----
if ($fails.Count) {
    Write-Host ""
    Write-Host "✗ 版本同步校验失败:" -ForegroundColor Red
    $fails | ForEach-Object { Write-Host "  - $_" -ForegroundColor Red }
    exit 1
}
Write-Host "✓ 版本同步校验 PASS（范围=$Scope，版本: v$numeric）" -ForegroundColor Green
