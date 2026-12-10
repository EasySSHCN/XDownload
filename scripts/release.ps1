# release.ps1 —— XDownload ???? v2(RELEASE-FLOW v2,2026-12-02 ??)
#
# v1.2.8 ???????????????(????????,?????):
#   1/9 ????(GitHub/Gitee token ??? + SSH ?????——????,????????)
#   2/9 ????????(build-single-portable.ps1)+ ????(smoke-gate.ps1 ?????)
#   3/9 ????:dist ?????(8 ???? dev ??)+ SHA256SUMS(????)+ Ed25519 ?? + ??
#   4/9 OTA ??:versions/latest.json(url=??????,??? 404 ? /v1/update/download/)
#   5/9 ??????:
#       - version.txt = app ??(?????)
#       - bump-site-version.py --ver <???????>(????=?????!X=????/Y=?????/
#         Z=???????,??????????? +1;??????,??/??? --force)
#       - ???????/SHA256 ????/Token ??/hero CTA ???????(???,??????)
#       - ????????????,?????????????
#       - changelog ???(????,??????)
#       - ??????(site-updates.json)= ???????????????,bump ????
#   6/9 ??????-??(verify-site-release.ps1 -Phase Local:??/??/??/???/????/???)
#   7/9 ????(deploy-website.ps1:????????chown)+ OTA ????(regen-ota.ps1:? Manifest+Ed25519 ????,???????? R-20261203-002)
#       + ??????-??(verify-site-release.ps1 -Phase Remote:? OTA check ???????)
#   8/9 ??? Release(GitHub/Gitee,??;?????????????)+ ??????
#   9/9 ??:release-log + ???(?? release-request.json ?)+ ????
#
# v1.2.8 ????????? docs/release/????-v2-????.md(??? ? ???? ? ????)?
#
# ??:
#   .\release.ps1 -Version 1.2.9 -SiteVersion 1.2.2 -Note "??" [-SkipBuild] [-SkipSmoke]
param(
    [Parameter(Mandatory=$true)][string]$Version,       # app ??(?? v)
    [Parameter(Mandatory=$true)][string]$SiteVersion,   # ???????(?? v,? X/Y/Z ????)
    [string]$Note = '',
    [switch]$SkipBuild,
    [switch]$SkipSmoke,
    [switch]$SkipSite,      # ??:??????(???????;????)
    [switch]$SkipPlatform,  # ??:?? GitHub/Gitee(token ???;????)
    # TRANSITION-KEY-20261204 ??????:v1.3.2 ?????????
    # (secrets\keys\private.key.retired-*)??,?????? v1.3.1 ?????
    # ???????????;v1.3.2 ???????????(build ? public.key),
    # ? v1.3.3 ????????????? = ???????(??)?
    [string]$PackageSignKey = "",
    [string]$PrevAppVersion = ''   # ?????(verify G5 ?????,???????)
)
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent   # ??? 2026-12-08: ????? scripts ?=???(????=???????)
$goDir = $root  # ??? 2026-12-08: ?????,???????
$dist  = Join-Path $root "dist\v$Version"
$web   = Join-Path $root 'website'
$py    = 'C:\Users\ZhenAn\.dsh\dsh-runtimes\dsh-primary-runtime\dependencies\python\python.exe'

function RLog([string]$msg) {
    $line = "- $(Get-Date -Format 'yyyy-MM-dd HH:mm:ss') v$Version $msg"
    Add-Content (Join-Path $PSScriptRoot 'release-log.md') $line -Encoding UTF8
    Write-Host $msg
}
function Step([string]$name, [scriptblock]$block) {
    Write-Host ("==> " + $name) -ForegroundColor Cyan
    & $block
    if ($LASTEXITCODE -ne 0 -and $null -ne $LASTEXITCODE) { throw "????: $name" }
}

# ---------- 0/9 ?????? ----------
# TRANSITION-KEY-20261204 ???? v1.3.3/v1.3.4 ??(??????,v1.3.2+ ???
# ????? 3b7bc753;????? TRUE ? ROLLOUT-20261204 §2)?????????
# ??? v1.3.4 ??????????:docs/release/??????-ROLLOUT-20261204.md
# ?«XDownload??????»§12(????????)?
# ?????????:??????????? ROLLOUT §3 ???????????

# ---------- 1/9 ????(????,???????) ----------
Write-Host '==> 1/9 ????'
$ghOk = $false; $geOk = $false
$gitExe = (Get-Command git -ErrorAction SilentlyContinue).Source
if (-not $gitExe) { $gitExe = 'B:\tools\EasyRDP\vcpkg\downloads\tools\git-2.56.0.windows.4-windows\cmd\git.exe' }
if (Test-Path $gitExe) {
    try {
        $gh = (("url=https://github.com`n" | & $gitExe credential fill 2>$null | Select-String '^password=').Line -replace '^password=','')
        if ($gh) {
            $code = & curl.exe -s -o NUL -w "%{http_code}" -H "Authorization: Bearer $gh" -H 'User-Agent: xd' https://api.github.com/user
            $ghOk = ($code -eq '200')
            if (-not $ghOk) { Write-Host "  ? GitHub token ??(HTTP $code)? 8/9 ???;????????" -ForegroundColor Yellow }
        }
    } catch { Write-Host '  ? GitHub ??????' -ForegroundColor Yellow }
    try {
        $ge = (("url=https://gitee.com`n" | & $gitExe credential fill 2>$null | Select-String '^password=').Line -replace '^password=','')
        if ($ge) {
            $code = & curl.exe -s -o NUL -w "%{http_code}" "https://gitee.com/api/v5/user?access_token=$ge"
            $geOk = ($code -eq '200')
            if (-not $geOk) { Write-Host "  ? Gitee token ??(HTTP $code)? 8/9 ???" -ForegroundColor Yellow }
        }
    } catch { Write-Host '  ? Gitee ??????' -ForegroundColor Yellow }
} else { Write-Host '  ? git ??? ? ????????' -ForegroundColor Yellow }
if (-not (Test-Path 'P:\Program Files (x86)\EasySSH\keys\id_ed25519_easyssh')) {
    Write-Host '  ? SSH ???? ? 7/9 ???????' -ForegroundColor Yellow
}
Write-Host ("  ????: GitHub={0} Gitee={1}" -f $(if ($ghOk) {'OK'} else {'BLOCKED'}), $(if ($geOk) {'OK'} else {'BLOCKED'}))

# ---------- 2/9 ?? + ?? ----------
Step '2/9 ??(build-single-portable.ps1)+ ????' {
    if (-not $SkipBuild) {
        & (Join-Path $PSScriptRoot 'build-single-portable.ps1') -Version $Version
        if ($LASTEXITCODE -ne 0) { throw '????' }
    }
    & (Join-Path $PSScriptRoot 'smoke-gate.ps1') -Version $Version -SkipSmoke:$SkipSmoke
    if ($LASTEXITCODE -ne 0) { throw '??????' }
}

# ---------- 3/9 ???? ----------
Step '3/9 ????(??? 8 ?? + SUMS + ?? + ??)' {
    $allowed = @("XDownload-$Version-portable.exe", "XDownload-$Version-portable.exe.sig",
                 "XDownload-$Version-win32-x64-portable.zip", "XDownload-src-$Version.tar.gz",
                 'xdownload-api.exe', 'latest.json', 'SHA256SUMS.txt', '????.txt')
    $stray = @(Get-ChildItem $dist | Where-Object { $allowed -notcontains $_.Name })
    if ($stray.Count) {
        Write-Host "  dist ???????(?? media-dev\v$Version\):" -ForegroundColor Yellow
        New-Item -ItemType Directory -Force (Join-Path $root "media-dev\v$Version") | Out-Null
        foreach ($s in $stray) { Move-Item $s.FullName (Join-Path $root "media-dev\v$Version\$($s.Name)") -Force; Write-Host ("    - " + $s.Name) }
    }
    $exe = Join-Path $dist "XDownload-$Version-portable.exe"
    if (-not (Test-Path $exe)) { throw "????: $exe" }
    Set-Location $dist
    $lines = Get-ChildItem -File | Where-Object { $_.Name -ne 'SHA256SUMS.txt' } |
        ForEach-Object { "$((Get-FileHash $_.FullName -Algorithm SHA256).Hash.ToLower())  $($_.Name)" }
    [IO.File]::WriteAllLines((Join-Path $dist 'SHA256SUMS.txt'), $lines, [Text.UTF8Encoding]::new($false))
    # P0-SEC-20261203:????? git(secrets/ ???),?????????
    $privKey = Join-Path $goDir 'secrets\keys\private.key'
    if (-not (Test-Path $privKey)) { $privKey = Join-Path $PSScriptRoot 'keys\private.key' }
    if ($PackageSignKey) {
        if (-not (Test-Path $PackageSignKey)) { throw "?????????: $PackageSignKey" }
        $privKey = $PackageSignKey
        RLog "?????????(???? overlap):$PackageSignKey"
    }
    & (Join-Path $goDir 'xd-tools.exe') sign $exe $privKey
    if ($LASTEXITCODE -ne 0) { throw '????' }
    & (Join-Path $PSScriptRoot 'archive-release.ps1') -Version $Version
    if ($LASTEXITCODE -ne 0) { throw '????' }
}

# ---------- 4/9 OTA ?? ----------
Step '4/9 OTA ??(url=????)' {
    $exe = Join-Path $dist "XDownload-$Version-portable.exe"
    $sha = (Get-FileHash $exe -Algorithm SHA256).Hash.ToLower()
    $size = (Get-Item $exe).Length
    $sigHex = ([IO.File]::ReadAllText((Join-Path $dist "XDownload-$Version-portable.exe.sig"))).Trim().ToLower() # OTASIG-20261205:exe.sig ?? hex ??,?? BitConverter ????(?? hex(hex) len=256 ? ??? ed25519 mismatch)
    $mf = @"
{
    "version":  "$Version",
    "channel":  "stable",
    "full":  {
                 "url":  "https://api.xdownload.cn/v1/update/download/v$Version/XDownload-$Version-portable.exe",
                 "sha256":  "$sha",
                 "size":  $size,
                 "signature":  "$sigHex"
             }
}
"@
    [IO.File]::WriteAllText((Join-Path $web 'versions\latest.json'), $mf, [Text.UTF8Encoding]::new($false))
    Copy-Item (Join-Path $web 'versions\latest.json') (Join-Path $dist 'latest.json') -Force
    Copy-Item (Join-Path $web 'versions\latest.json') (Join-Path $root "???\v$Version\??\latest.json") -Force
    RLog ("OTA ????(sha256=" + $sha.Substring(0,12) + "…,url=????)")
}

# ---------- 5/9 ?????? ----------
Step '5/9 ??????(version.txt / bump ?? / ???? / ??? / changelog)' {
    Set-Content (Join-Path $web 'version.txt') "v$Version" -Encoding Ascii
    Write-Host '  ? version.txt = app ??'
    Write-Host '  ? ??/?????(??????????,?????):' -ForegroundColor Yellow
    Write-Host ('    a) ?????????: python tools/bump-site-version.py --ver ' + $SiteVersion +
                ' --date <yyyy-MM-dd> --summary "…" --item "??|??"(???;???? X/Y/Z ??+1 ??)')
    Write-Host ('    b) download.html/index.html(en) ???????+data-dl+data-sha+???? ? ' + $Version)
    Write-Host ('    c) ????????????(???),?????????????')
    Write-Host '    d) changelog.html ???????(????,?????????)'
    Write-Host '    e) ???????:main.js?v= / app-screenshot.webp?v='
    Write-Host '  ???????? verify-site-release.ps1 -Phase Local ???'
    if ($Note) { RLog ("????????: " + $Note) }
}

# ---------- 5b/9 version-sync gate (VERSYNC-20261210) ----------
Step '5b/9 version-sync gate (check-version-sync)' {
  & (Join-Path $PSScriptRoot 'check-version-sync.ps1') -Version $Version
  if ($LASTEXITCODE -ne 0) { throw 'version-sync check failed (release blocked)' }
}

# ---------- 6/9 ????-?? ----------
Step '6/9 ??????-??' {
  & (Join-Path $PSScriptRoot 'verify-site-release.ps1') -Version $Version -SiteVersion $SiteVersion -Phase Local -PrevAppVersion $(if ($PrevAppVersion) { $PrevAppVersion } else { (try { (Get-Content (Join-Path (Split-Path $PSScriptRoot -Parent) 'reqpool\release-request.json') -Raw -Encoding UTF8 | ConvertFrom-Json).currentVersion } catch { '1.4.8' }) })   # R-20261208-001: ????(splatting ????)
    if ($LASTEXITCODE -ne 0) { throw '????????(????)' }
}

# ---------- 7/9 ???? + OTA + ???? ----------
Step '7/9 ????(deploy-website.ps1:??????OTA ???????)' {
    if ($SkipSite) { RLog '??????(-SkipSite ??,??????)'; return }
    # RELEASE-LOCK-20261203:???????? version ????(v1.3.1 ? v1.3.2),
    # -Force ????"?????"????(???? reqpool ????????????);
    # ????????????+???????
    & (Join-Path $PSScriptRoot 'deploy-website.ps1') -Version $Version -Force
    if ($LASTEXITCODE -ne 0) { throw '??????' }
    & (Join-Path $PSScriptRoot 'verify-site-release.ps1') -Version $Version -SiteVersion $SiteVersion -Phase Remote
    if ($LASTEXITCODE -ne 0) { throw '????????(?????? .bak-*)' }
}

# ---------- 8/9 ??? Release ----------
Step '8/9 GitHub + Gitee Release(??)' {
    if ($SkipPlatform -or -not ($ghOk -or $geOk)) {
        RLog '??? Release ??(??????? / -SkipPlatform)——???????'
        Write-Host '  ? ?????(???)' -ForegroundColor Yellow
        return
    }
    $exe = Join-Path $dist "XDownload-$Version-portable.exe"
    $tag = "v$Version"
    $body = if ($Note) { $Note } else { "XDownload v$Version ?????? changelog?" }
    if ($ghOk) {
        $gh = (("url=https://github.com`n" | & $gitExe credential fill 2>$null | Select-String '^password=').Line -replace '^password=','')
        $h = @{ Authorization = "Bearer $gh"; 'User-Agent' = 'xd-release' }
        $rel = $null
        try { $rel = Invoke-RestMethod -Uri "https://api.github.com/repos/EasySSHCN/XDownload/releases/tags/$tag" -Headers $h } catch {}
        if (-not $rel) {
            $payload = @{ tag_name = $tag; name = "XDownload $tag"; body = $body; draft = $false } | ConvertTo-Json
            $rel = Invoke-RestMethod -Uri 'https://api.github.com/repos/EasySSHCN/XDownload/releases' -Method Post -Headers $h -ContentType 'application/json; charset=utf-8' -Body ([Text.Encoding]::UTF8.GetBytes($payload))
        }
        $have = @($rel.assets | ForEach-Object { $_.name })
        # PKG-ONLY-20261207:?????(zip ???,src ??)
        foreach ($f in @("XDownload-$Version-portable.exe", "XDownload-$Version-portable.exe.sig",
                         'latest.json', 'SHA256SUMS.txt', "XDownload-src-$Version.tar.gz",
                         "XDownload-$Version-win32-x64-portable.zip")) {
            if ($have -contains $f) { continue }
            $lf = Join-Path $dist $f
            if (-not (Test-Path $lf)) { Write-Host "    - ??(???): $f"; continue }
            $up = ($rel.upload_url -replace '\{\?.*','') + "?name=$f"
            Invoke-RestMethod -Uri $up -Method Post -Headers $h -ContentType 'application/octet-stream' -InFile $lf | Out-Null
        }
        RLog 'GitHub Release ??/????'
    } else { RLog 'GitHub Release ??(token ??)' }
    if ($geOk) {
        $ge = (("url=https://gitee.com`n" | & $gitExe credential fill 2>$null | Select-String '^password=').Line -replace '^password=','')
        $gr = $null
        try { $gr = Invoke-RestMethod -Uri "https://gitee.com/api/v5/repos/easyssh/XDownload/releases/tags/$tag`?access_token=$ge" } catch {}
        if (-not $gr -or -not $gr.id) {
            $gb = @{ access_token = $ge; tag_name = $tag; target_commitish = 'main'; name = "XDownload $tag"; body = $body } | ConvertTo-Json
            $gr = Invoke-RestMethod -Uri 'https://gitee.com/api/v5/repos/easyssh/XDownload/releases' -Method Post -Headers @{ 'Content-Type'='application/json; charset=utf-8' } -Body ([Text.Encoding]::UTF8.GetBytes($gb))
        }
        # PKG-ONLY-20261207:?????(zip ???,src ??)
        foreach ($f in @("XDownload-$Version-portable.exe", "XDownload-$Version-portable.exe.sig",
                         "XDownload-src-$Version.tar.gz", "XDownload-$Version-win32-x64-portable.zip")) {
            $lf = Join-Path $dist $f
            if (-not (Test-Path $lf)) { Write-Host "    - ??(???): $f"; continue }
            & curl.exe -s -X POST -F "access_token=$ge" -F "file=@$lf" "https://gitee.com/api/v5/repos/easyssh/XDownload/releases/$($gr.id)/attach_files" | Out-Null
        }
        RLog ("Gitee Release ????(id=$($gr.id))")
    } else { RLog 'Gitee Release ??(token ??)' }
}

# ---------- 9/9 ?? ----------
Step '9/9 ?????' {
    $flagPath = Join-Path $root 'reqpool\release-request.json'
    if (Test-Path $flagPath) { & $py (Join-Path $PSScriptRoot 'pool-close.py') -v $Version }
    else { RLog '???????(release-request.json ???)' }
    RLog "?????? ?(v$Version / ?? v$SiteVersion)"
}

Write-Host "`n???? ? v$Version(?? v$SiteVersion)" -ForegroundColor Green
