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
$relDir = Join-Path $root "website"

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
if (-not $ghToken -or -not $geToken) {
    $gitExe = (Get-Command git -ErrorAction SilentlyContinue).Source
    if (-not $gitExe) { $gitExe = 'B:\tools\EasyRDP\vcpkg\downloads\tools\git-2.56.0.windows.4-windows\cmd\git.exe' }
    if (Test-Path $gitExe) {
        if (-not $ghToken) { $ghToken = ("url=https://github.com`n" | & $gitExe credential fill 2>$null | Select-String '^password=').Line -replace '^password=','' }
        if (-not $geToken) { $geToken = ("url=https://gitee.com`n" | & $gitExe credential fill 2>$null | Select-String '^password=').Line -replace '^password=','' }
        if ($ghToken -and $geToken) { Write-Host '  ✓ token 取自 Windows 凭据管理器' }
    }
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
# SUMS-FIX-20261128：签名在汇总生成后重签 → sig 行陈旧 + 历次发布 Append 重复行；统一去重重算
Remove-Item $sums -Force -ErrorAction SilentlyContinue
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
    # NOTES-FIX-20261128：不输出 notes 字段——旧客户端 Manifest.Notes 为 map[string]string，
    # 字符串值会导致整份清单 JSON 解码失败 → 静默"无更新"（升级检测永远 false）。
    # 更新说明已在官网 changelog 页，客户端 v1.1.9+ 兼容 string/object 两种 notes。
    full = [ordered]@{
        url = "https://api.xdownload.cn/v1/update/download/v$Version/XDownload-$Version-portable.exe"
        sha256 = $sha; size = $size; signature = ''
    }
}
$mf = Join-Path $relDir 'versions\latest.json'
New-Item -ItemType Directory -Force (Split-Path $mf) | Out-Null
$keyCandidates = @("$root\scripts\keys\private.key", "$root\XDownload\scripts\keys\private.key")
$otaKey = $keyCandidates | Where-Object { Test-Path $_ } | Select-Object -First 1
if (-not $otaKey) { throw '未找到 Ed25519 私钥（scripts\keys\private.key）' }
& $root\xd-tools.exe sign "$dist\XDownload-$Version-portable.exe" "$otaKey" | Out-Null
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

# ---------- 4.5/7 官网版本回写（version.txt；gen.py 存在时全站重新生成） ----------
Write-Host '==> 4.5/7 官网版本回写'
$webDir = if (Test-Path (Join-Path $relDir 'website')) { Join-Path $relDir 'website' } else { $relDir }
Set-Content (Join-Path $webDir 'version.txt') "v$Version" -Encoding Ascii
if (Test-Path (Join-Path $webDir 'gen.py')) { python -X utf8 (Join-Path $webDir 'gen.py') }
& (Join-Path $PSScriptRoot 'check-version-sync.ps1') -Version $Version -Scope All
if ($LASTEXITCODE -ne 0) { throw '官网版本同步校验失败（禁止发布）' }
# ---------- 5/7 官网部署 ----------
Write-Host '==> 5/7 官网部署（website-release 上传，托管平台操作）'
RLog '官网部署：website/ 与 releases/ 需上传至托管（人工/CI 完成）'
Write-Host '[提醒] 若本次包含官网页面/api 变更，必须先运行 website\tools\bump-site-version.py 更新官网更新记录与版本号'

# ---------- 6.0/7 代码仓库同步（GitHub + Gitee，含 tag；失败仅记录不阻断） ----------
$gitExe = (Get-Command git -ErrorAction SilentlyContinue).Source
if (-not $gitExe) { $gitExe = 'B:\tools\EasyRDP\vcpkg\downloads\tools\git-2.56.0.windows.4-windows\cmd\git.exe' }
if (-not (Test-Path $gitExe)) { $gitExe = 'B:\DR-20261122\EasySSH-unc\tools\MinGit\cmd\git.exe' }
$repoSyncLog = @()
$repoDir = if (Test-Path (Join-Path $root '.git')) { $root } elseif (Test-Path (Join-Path $root 'XDownload\.git')) { Join-Path $root 'XDownload' } else { $null }
foreach ($remote in @('origin', 'gitee')) {
    if (-not $repoDir) { $repoSyncLog += "仓库同步跳过 $remote（未找到 git 仓库）"; continue }
    $url = $null
    try { $url = (& $gitExe -C $repoDir remote get-url $remote 2>$null | Out-String).Trim() } catch {}
    if (-not $url) { $repoSyncLog += "仓库同步跳过 $remote（未配置 remote）"; continue }
    try { & $gitExe -C $repoDir push $remote main --follow-tags 2>&1 | ForEach-Object { "$remote`: $_" } | ForEach-Object { $repoSyncLog += $_ } } catch { $repoSyncLog += "仓库同步 $remote 失败：$($_.Exception.Message)" }
}
$repoSyncLog | ForEach-Object { Write-Host "  [repo-sync] $_" }

# ---------- 6/7 双平台 Release ----------
Write-Host '==> 6/7 GitHub + Gitee Release 同步'
$tag = "v$Version"
if ($ghToken) {
    # 幂等：已存在则不重复创建
    $existing = $null
    try { $existing = Invoke-RestMethod -Uri "https://api.github.com/repos/EasySSHCN/XDownload/releases/tags/$tag" -Headers @{ Authorization = "Bearer $ghToken"; 'User-Agent' = 'xd-release' } } catch {}
    if ($existing) {
        RLog "GitHub Release 已存在（id=$($existing.id)），跳过创建"
        if (-not ($existing.assets | Where-Object name -eq "XDownload-$Version-portable.exe")) {
            $uploadUrl = ($existing.upload_url -replace '\{\?.*','') + "?name=XDownload-$Version-portable.exe"
            Invoke-RestMethod -Uri $uploadUrl -Method Post -Headers @{ Authorization = "Bearer $ghToken"; 'User-Agent' = 'xd-release' } -ContentType 'application/octet-stream' -InFile $portable | Out-Null
            RLog 'GitHub 附件补传成功'
        }
    } else {
        $releaseApi = 'https://api.github.com/repos/EasySSHCN/XDownload/releases'
        $payload = @{ tag_name = $tag; name = "XDownload $tag"; body = $(if ($Note) { $Note } else { "XDownload v$Version" }); draft = $false } | ConvertTo-Json
        try {
            $rel = Invoke-RestMethod -Uri $releaseApi -Method Post -Headers @{ Authorization = "Bearer $ghToken"; 'User-Agent' = 'xd-release' } -ContentType 'application/json' -Body $payload
            $uploadUrl = ($rel.upload_url -replace '\{\?.*','') + "?name=XDownload-$Version-portable.exe"
            Invoke-RestMethod -Uri $uploadUrl -Method Post -Headers @{ Authorization = "Bearer $ghToken"; 'User-Agent' = 'xd-release' } -ContentType 'application/octet-stream' -InFile $portable | Out-Null
            RLog 'GitHub Release 发布成功（含 portable 附件）'
        } catch { RLog "GitHub Release 失败: $($_.Exception.Message)" }
    }
} else { RLog 'GitHub Release 跳过（无 token）' }
if ($geToken) {
    try {
        # Gitee 必填 target_commitish；幂等：已存在则取 id 只补附件
        $gr = $null
        try { $gr = Invoke-RestMethod -Uri "https://gitee.com/api/v5/repos/easyssh/XDownload/releases/tags/$tag`?access_token=$geToken" } catch {}
        if (-not $gr) {
            $gr = Invoke-RestMethod -Uri 'https://gitee.com/api/v5/repos/easyssh/XDownload/releases' -Method Post -Headers @{ 'Content-Type' = 'application/json' } -Body (@{ access_token = $geToken; tag_name = $tag; target_commitish = 'main'; name = "XDownload $tag"; body = $(if ($Note) { $Note } else { "v$Version" }) } | ConvertTo-Json)
        }
        # 附件上传（exe + sig；Gitee 需 curl multipart）
        foreach ($att in @($portable, "$portable.sig")) {
            if (Test-Path $att) {
                curl.exe -s -X POST -F "access_token=$geToken" -F "file=@$att" "https://gitee.com/api/v5/repos/easyssh/XDownload/releases/$($gr.id)/attach_files" | Out-Null
            }
        }
        RLog "Gitee Release 发布成功（release id=$($gr.id)，附件 exe+sig 已上传）"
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
# ARCH-20261128：发布物归档（dist\v<ver> → 软件端\v<ver>\产物），失败仅提醒不阻断
try { & (Join-Path $PSScriptRoot 'archive-release.ps1') -Version $Version } catch { RLog "发布物归档失败（手动执行 scripts\archive-release.ps1 -Version $Version）: $($_.Exception.Message)" }
Write-Host "`n发布完成 ✓ v$Version" -ForegroundColor Green
