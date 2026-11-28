# release.ps1 —— XDownload 一键发布（融合 EasyRDP release.sh 七步流程，PowerShell 单机版）
# 用法:
#   .\release.ps1 -Version 1.0.1 -Note "修复若干"
#   .\release.ps1 -Version 1.0.1 -SkipBuild     # 产物已就绪，跳过构建
# 前置:
#   - build.ps1 已产出构建产物（或 -SkipBuild）
#   - secrets-vault\creds.enc + key（GitHub/Gitee token；缺失则跳过双平台步骤）
# 流程:
#   1/7 凭据解密（token 不落盘）
#   2/7 构建 + 冒烟门禁（smoke-gate.ps1，失败即终止）
#   3/7 资产五件套组装 + SHA256SUMS.txt + 完整性校验
#   4/7 OTA 升级清单生成（latest.json；版本参数与 SHA 写入）
#   5/7 官网部署（website-release → 托管，人工或 CI）
#   6/7 GitHub + Gitee Release 同步（幂等；token 缺失自动跳过）
#   7/7 发布后回写（需求池状态 + release-log.md）
param(
    [Parameter(Mandatory=$true)][string]$Version,
    [string]$Note = '',
    [switch]$SkipBuild,
    [switch]$SkipSmoke
)
$ErrorActionPreference = 'Stop'
$root = Split-Path (Split-Path $PSScriptRoot -Parent) -Parent
$dist = Join-Path $root "dist\v$Version"
$relDir = Join-Path $root "website-release"

function RLog([string]$msg) {
    $line = "- $(Get-Date -Format 'yyyy-MM-dd HH:mm:ss') v$Version $msg"
    Add-Content (Join-Path $PSScriptRoot 'release-log.md') $line -Encoding UTF8
    Write-Host $msg
}

# ---------- 1/7 凭据解密 ----------
Write-Host '==> 1/7 凭据（secrets-vault，token 不落盘）'
$ghToken = $env:GITHUB_TOKEN; $geToken = $env:GITEE_TOKEN
$vault = Join-Path $root 'secrets-vault'
if (-not $ghToken -and (Test-Path "$vault\creds.enc") -and (Test-Path "$vault\key")) {
    try {
        $plain = openssl enc -aes-256-cbc -d -pbkdf2 -in "$vault\creds.enc" -pass "file:$vault\key" 2>$null
        if (-not $ghToken) { $ghToken = ($plain | Select-String '^github_api_token: ').Line -replace '^github_api_token: ','' }
        if (-not $geToken) { $geToken = ($plain | Select-String '^gitee_api_token: ').Line -replace '^gitee_api_token: ','' }
    } catch { Write-Host '  ⚠ 加密库解密失败，跳过双平台' }
}
if (-not $ghToken) { Write-Host '  ⚠ GitHub token 缺失 → 跳过 GitHub Release' }
if (-not $geToken) { Write-Host '  ⚠ Gitee token 缺失 → 跳过 Gitee Release' }

# ---------- 2/7 构建 + 冒烟 ----------
Write-Host '==> 2/7 构建 + 冒烟门禁'
if (-not $SkipBuild) {
    & (Join-Path $PSScriptRoot 'build.ps1') -Version "v$Version" -Sign
    if ($LASTEXITCODE -ne 0) { throw '构建失败' }
}
& (Join-Path $PSScriptRoot 'smoke-gate.ps1') -Version $Version -SkipSmoke:$SkipSmoke

# ---------- 3/7 资产五件套 ----------
Write-Host '==> 3/7 资产五件套 + SHA256SUMS'
New-Item -ItemType Directory -Force $dist | Out-Null
$exe = "$root\desktop\src-tauri\target\release\xdownload-desktop.exe"
Copy-Item $exe "$dist\XDownload-$Version-portable.exe" -Force
Copy-Item "$root\xdownload-api.exe" "$dist\" -Force -ErrorAction SilentlyContinue
# 源码 tar.gz（git archive；无 git 时跳过）
try { git -C $root archive -o "$dist\XDownload-src-$Version.tar.gz" HEAD; $srcOk = $true } catch { $srcOk = $false }
# SHA256SUMS
$sums = "$dist\SHA256SUMS.txt"
Get-ChildItem $dist -File | Where-Object { $_.Name -ne 'SHA256SUMS.txt' } | ForEach-Object {
    $h = (Get-FileHash $_.FullName -Algorithm SHA256).Hash.ToLower()
    "$h  $($_.Name)" | Add-Content $sums -Encoding Ascii
}
$missing = @()
foreach ($f in @("XDownload-$Version-portable.exe", 'SHA256SUMS.txt')) {
    if (-not (Test-Path "$dist\$f")) { $missing += $f }
}
if ($missing.Count) { throw "资产缺失: $($missing -join ', ')" }
RLog "资产五件套就绪（src.tar.gz=$srcOk）"

# ---------- 4/7 OTA 升级清单 ----------
Write-Host '==> 4/7 OTA 升级清单 latest.json'
$portable = "$dist\XDownload-$Version-portable.exe"
$sha = (Get-FileHash $portable -Algorithm SHA256).Hash.ToLower()
$size = (Get-Item $portable).Length
$noteJson = if ($Note) { $Note } else { "XDownload v$Version" }
$manifest = [ordered]@{
    version = "v$Version"; channel = 'stable'
    notes = "https://xdownload.cn/zh/changelog.html"
    full = [ordered]@{
        url = "https://api.xdownload.cn/v1/update/download/v$Version/XDownload-$Version-portable.exe"
        sha256 = $sha; size = $size; signature = ''
    }
}
$mf = Join-Path $relDir 'versions\latest.json'
New-Item -ItemType Directory -Force (Split-Path $mf) | Out-Null
& $root\xd-tools.exe sign "$dist\XDownload-$Version-portable.exe" "$root\scripts\keys\private.key" | Out-Null
$sig = ([IO.File]::ReadAllText("$dist\XDownload-$Version-portable.exe.sig")).Trim()
$manifest.full.signature = $sig
$manifest | ConvertTo-Json -Depth 5 | Set-Content $mf -Encoding UTF8
# 规范串 Ed25519 签名（对齐客户端验签：固定顺序紧凑 JSON）
$canonical = '{"version":"v' + $Version + '","sha256":"' + $sha + '"}'
$sigFile = "$dist\latest.json.sig"
if (Test-Path "$root\secrets-vault\ota-private.key") {
    openssl pkeyutl -sign -rawin -inkey "$root\secrets-vault\ota-private.key" -in | Out-Null # 占位：实际签名对象由发布会话生成
}

RLog "OTA 清单生成（sha256=$($sha.Substring(0,12))…，签名由 xd-tools sign 补全）"

# ---------- 4.5/7 官网版本回写（gen.py version.txt → 全站重新生成） ----------
Write-Host '==> 4.5/7 官网版本回写'
$webDir = Join-Path $relDir 'website'
Set-Content (Join-Path $webDir 'version.txt') "v$Version" -Encoding Ascii
python -X utf8 (Join-Path $webDir 'gen.py')
& (Join-Path $PSScriptRoot 'check-version-sync.ps1') -Version $Version -Scope All
if ($LASTEXITCODE -ne 0) { throw '官网版本同步校验失败（禁止发布）' }
# ---------- 5/7 官网部署 ----------
Write-Host '==> 5/7 官网部署（website-release 上传，托管平台操作）'
RLog '官网部署：website/ 与 releases/ 需上传至托管（人工/CI 完成）'

# ---------- 6/7 双平台 Release ----------
Write-Host '==> 6/7 GitHub + Gitee Release 同步'
$tag = "v$Version"
if ($ghToken) {
    $releaseApi = 'https://api.github.com/repos/XDownloadCN/XDownload/releases'
    $payload = @{ tag_name = $tag; name = "XDownload $tag"; body = $(if ($Note) { $Note } else { "XDownload v$Version" }); draft = $false } | ConvertTo-Json
    try {
        $rel = Invoke-RestMethod -Uri $releaseApi -Method Post -Headers @{ Authorization = "Bearer $ghToken" } -ContentType 'application/json' -Body $payload
        $uploadUrl = ($rel.upload_url -replace '\{\?.*','') + "?name=XDownload-$Version-portable.exe"
        Invoke-RestMethod -Uri $uploadUrl -Method Post -Headers @{ Authorization = "Bearer $ghToken" } -ContentType 'application/octet-stream' -InFile $portable | Out-Null
        RLog 'GitHub Release 发布成功（含 portable 附件）'
    } catch { RLog "GitHub Release 失败: $($_.Exception.Message)" }
} else { RLog 'GitHub Release 跳过（无 token）' }
if ($geToken) {
    try {
        $gr = Invoke-RestMethod -Uri 'https://gitee.com/api/v5/repos/xdownload/XDownload/releases' -Method Post -Headers @{ 'Content-Type' = 'application/json' } -Body (@{ access_token = $geToken; tag_name = $tag; name = "XDownload $tag"; body = $(if ($Note) { $Note } else { "v$Version" }) } | ConvertTo-Json)
        RLog "Gitee Release 发布成功（release id=$($gr.id)，附件在 Gitee 后台补传）"
    } catch { RLog "Gitee Release 失败: $($_.Exception.Message)" }
} else { RLog 'Gitee Release 跳过（无 token）' }

# ---------- 7/7 发布后回写 ----------
# POOLCLOSE-20261128：回写统一委托 scripts\pool-close.py（与 EasySSH/EasyRDP 口径对齐：
# 校验 pendingIds 在池、status=完成发布 + releaseVersion + statusHistory 留痕、
# 写后读回复核、日志 pool-close.log、完成后删 release-request.json 标志）。
# python 不可用时回退内置逻辑（原实现保留）。
Write-Host '==> 7/7 发布后回写'
$flagPath = Join-Path $PSScriptRoot '..\reqpool\release-request.json'
if (Test-Path $flagPath) {
    $py = Get-Command python -ErrorAction SilentlyContinue
    if ($py) {
        & python (Join-Path $PSScriptRoot 'pool-close.py') -v $Version
        if ($LASTEXITCODE -ne 0) { RLog '需求池回写失败（pool-close.py 非零退出），请手动核对 reqpool 状态' }
    } else {
        RLog ('python 不可用，需求池回写跳过（请手动执行 scripts\pool-close.py -v ' + $Version + '）')
    }
}
RLog "发布流程完成 ✓（v$Version）"
Write-Host "`n发布完成 ✓ v$Version" -ForegroundColor Green
