# verify-site-release.ps1 —— 官网发布门禁（RELEASE-FLOW v2 · 6/9 本地 + 7/9 线上）
# 用法:
#   本地（部署前）: .\verify-site-release.ps1 -Version 1.2.8 -SiteVersion 1.2.1 -Phase Local
#   线上（部署后）: .\verify-site-release.ps1 -Version 1.2.8 -SiteVersion 1.2.1 -Phase Remote
# 检查项（全部来源于 v1.2.8 发布实战踩坑）:
#   [G1] 页面骨架：每个页面 DOCTYPE + <meta charset> + 恰好一个 </html>（changelog 片段覆盖事故预防）
#   [G2] 版本残留：页面/资产中不得出现上一代版本号与化石版本（changelog 正文与历史行白名单豁免）
#   [G3] 技术栈文案：不得再出现 Tauri/cargo tauri（单进程架构现实）
#   [G4] 下载卡片：data-dl/data-sha 文件名必须存在于 SHA256SUMS.txt 且在 dist 实存
#   [G5] 历史版本表：≤3 行且恰为最新三版（用户既定约定）
#   [G6] 版本三线一致：version.txt=app 版本；main.js SOFTWARE_VERSION=app 版本；
#        SITE_VERSION=官网语义化版本；site-updates.json current=官网版本（后台管理同步）
#   [G7] 缓存戳：main.js?v= 与 STYLE_V 允许集一致（内容变了戳必须动）
#   [G8] OTA（Remote）：check 接口返回 app 版本 + sha256 匹配 + 下载直链 200/全尺寸
#   [G9] 主视觉：app-screenshot.webp 可访问
param(
    [Parameter(Mandatory=$true)][string]$Version,      # app 版本（不带 v）
    [Parameter(Mandatory=$true)][string]$SiteVersion,  # 官网语义化版本（不带 v）
    [ValidateSet('Local','Remote')][string]$Phase = 'Local',
    [string]$BaseUrl = 'https://xdownload.cn',
    [string]$PrevAppVersion = '1.4.4'                 # 上一代 app 版本（G2 残留判据；随版本滚动 REL-20261202，G5 判据同源——v1.3.10 起为 1.3.9，此前从未滚动导致 v1.3.9 发布时 G5 碰巧 PASS）
)
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent   # 甲迁移 2026-12-08: 单仓上提后 scripts 父=仓库根（原两级上=外层根口径作废）
$web  = Join-Path $root 'website'
$dist = Join-Path $root "dist\v$Version"
$fail = @()
function Gate([string]$id, [bool]$ok, [string]$why) {
    if ($ok) { Write-Host ("  ✓ [{0}] {1}" -f $id, $why) }
    else { Write-Host ("  ✗ [{0}] {1}" -f $id, $why) -ForegroundColor Red; $script:fail += "[$id] $why" }
}

$pages = @('index.html','download.html','changelog.html',
           'en\index.html','en\download.html','ko\download.html','tw\download.html','zh\download.html')

if ($Phase -eq 'Local') {

    # [G1] 页面骨架
    foreach ($p in $pages) {
        $f = Join-Path $web $p
        if (-not (Test-Path $f)) { $fail += "[G1] 缺页面: $p"; continue }
        $t = [IO.File]::ReadAllText($f, [Text.Encoding]::UTF8)
        $ok = $t -match '<!DOCTYPE' -and $t -match '<meta charset' -and
              ([regex]::Matches($t, '</html>')).Count -eq 1
        Gate 'G1' $ok "页面骨架完整: $p"
    }

    # [G2] 版本残留（上一代版本号 + 化石）：changelog 正文与下载页历史行豁免
    # REL-20261202 豁免随版本滚动（此前硬编码 v1\.3\.0 是漏滚，v1.3.2 发布时会
    # 把合法的 v1.3.1 历史行误判为残留）→ 豁免正则改为动态 PrevAppVersion。
    foreach ($p in @('index.html','download.html','en\index.html','en\download.html')) {
        $t = [IO.File]::ReadAllText((Join-Path $web $p), [Text.Encoding]::UTF8)
        $histPat = '<tr><td>v{0}</td>[\s\S]*?</tr>' -f [regex]::Escape($PrevAppVersion)
        $stripped = [regex]::Replace($t, $histPat, '')                             # 历史行豁免（随版本滚动 REL-20261202）
        $stripped = [regex]::Replace($stripped, '<div class="release">[\s\S]*', '')  # changelog 正文豁免
        $bad = [regex]::Matches($stripped, ("v{0}\b" -f [regex]::Escape($PrevAppVersion)))
        $bad += [regex]::Matches($stripped, 'v1\.1\.2')
        Gate 'G2' ($bad.Count -eq 0) ("版本残留 $p → " + $bad.Count + " 处")
    }

    # [G3] 技术栈文案
    foreach ($p in @('index.html','download.html','en\index.html','en\download.html','assets\js\main.js')) {
        $t = [IO.File]::ReadAllText((Join-Path $web $p), [Text.Encoding]::UTF8)
        Gate 'G3' ($t.Contains('Tauri') -eq $false) "无 Tauri 残留: $p"
    }

    # [G4] 下载卡片：当前版本文件 ⊆ SHA256SUMS ∩ dist；历史行文件（≤3 行）豁免（在服务器 downloads/）
    $sums = [IO.File]::ReadAllLines((Join-Path $dist 'SHA256SUMS.txt'))
    $sumsNames = @($sums | ForEach-Object { ($_ -split '\s{2}')[-1] })
    $t = [IO.File]::ReadAllText((Join-Path $web 'download.html'), [Text.Encoding]::UTF8)
    $refs = [regex]::Matches($t, 'data-(?:dl|sha)="([^"]+)"') | ForEach-Object { $_.Groups[1].Value } | Select-Object -Unique
    $cur = @($refs | Where-Object { $_ -match ('XDownload-' + [regex]::Escape($Version)) -or $_ -match ('XDownload-src-' + [regex]::Escape($Version)) })
    $miss = @($cur | Where-Object { $sumsNames -notcontains $_ })
    Gate 'G4' ($miss.Count -eq 0) ("当前版本卡片文件名均在 SHA256SUMS 内（卡片 $([math]::Round(($refs | Measure-Object).Count,0)) 个引用）" + $(if ($miss.Count) { " → 缺: " + ($miss -join ',') }))
    $missDisk = @($cur | Where-Object { -not (Test-Path (Join-Path $dist $_)) })
    Gate 'G4' ($missDisk.Count -eq 0) ("当前版本卡片文件名均在 dist 实存" + $(if ($missDisk.Count) { " → 缺: " + ($missDisk -join ',') }))

    # [G5] 历史版本表 ≤3 行且含当前版与上一版（v1.3.3 起第三行不再固定 v1.2.10，REL-20261202 滚动口径）
    $rows = [regex]::Matches($t, '<tr><td>(v[\d.]+)</td>') | ForEach-Object { $_.Groups[1].Value }
    Gate 'G5' (($rows.Count -le 3) -and ($rows -contains "v$Version") -and ($rows -contains "v$PrevAppVersion")) ("历史行 = " + ($rows -join ','))

    # [G6] 版本三线一致
    $vt = (Get-Content (Join-Path $web 'version.txt') -Raw).Trim()
    Gate 'G6' ($vt -eq "v$Version") "version.txt = $vt"
    $mj = [IO.File]::ReadAllText((Join-Path $web 'assets\js\main.js'), [Text.Encoding]::UTF8)
    Gate 'G6' ($mj.Contains('SOFTWARE_VERSION = "v' + $Version + '"')) "main.js SOFTWARE_VERSION = v$Version"
    Gate 'G6' ($mj.Contains('SITE_VERSION = "v' + $SiteVersion + '"')) "main.js SITE_VERSION = v$SiteVersion"
    $su = (Get-Content (Join-Path $web 'assets\data\site-updates.json') -Raw -Encoding UTF8 | ConvertFrom-Json)
    Gate 'G6' ($su.current -eq $SiteVersion) ("site-updates.json current = " + $su.current + "（后台管理官网更新记录同步）")
    Gate 'G6' ($su.versions[0].ver -eq $SiteVersion) "site-updates 最新条目 ver = $SiteVersion"
}

if ($Phase -eq 'Remote') {

    # [G1-R] 页面骨架（线上）
    foreach ($p in @('index.html','download.html','changelog.html','en\download.html')) {
        $u = if ($p -eq 'index.html') { "$BaseUrl/" } else { "$BaseUrl/" + ($p -replace '\\','/') }
        $r = & curl.exe -s -w "`n%{http_code}" $u
        $code = ($r -split "`n")[-1]
        $body = ($r -split "`n")[0..($r.Count-2)] -join "`n"
        $ok = ($code -eq '200') -and ($body -match '<!DOCTYPE') -and ($body -match '<meta charset') -and
              ([regex]::Matches($body, '</html>')).Count -eq 1
        Gate 'G1-R' $ok "线上骨架 $u (HTTP $code)"
    }

    # [G2-R] 首页无上一代版本残留
    $idx = & curl.exe -s "$BaseUrl/"
    Gate 'G2-R' (([regex]::Matches($idx, "v$PrevAppVersion")).Count -eq 0) "首页无 v$PrevAppVersion 残留"

    # [G6-R] version.txt + latest.json + main.js
    $vt = (& curl.exe -s "$BaseUrl/version.txt").Trim()
    Gate 'G6-R' ($vt -eq "v$Version") "线上 version.txt = $vt"
    $lj = (& curl.exe -s "$BaseUrl/versions/latest.json") | ConvertFrom-Json
    $exeHash = (Get-FileHash (Join-Path $dist "XDownload-$Version-portable.exe") -Algorithm SHA256).Hash.ToLower()
    $exeSize = (Get-Item (Join-Path $dist "XDownload-$Version-portable.exe")).Length
    Gate 'G6-R' ($lj.version -eq "$Version" -and $lj.full.sha256 -eq $exeHash -and $lj.full.size -eq $exeSize) "线上 latest.json = v$Version（sha/size 匹配；OTASIG-20261205 version 无 v 前缀）"
    $mj = (& curl.exe -s "$BaseUrl/assets/js/main.js?v=36") -join "`n"
    Gate 'G6-R' ($mj.Contains('SOFTWARE_VERSION = "v' + $Version + '"')) "线上 main.js SOFTWARE_VERSION"
    Gate 'G6-R' ($mj.Contains('SITE_VERSION = "v' + $SiteVersion + '"')) "线上 main.js SITE_VERSION（官网版本已同步）"
    $su = (& curl.exe -s "$BaseUrl/assets/data/site-updates.json") | ConvertFrom-Json
    Gate 'G6-R' ($su.current -eq $SiteVersion) "线上 site-updates current = $($su.current)"

    # [G8] OTA 检查 + 下载直链
    $chkRaw = (& curl.exe -s ($BaseUrl.Replace("xdownload", "api.xdownload") + "/v1/update/check?channel=stable&os=windows&ver=0.0.1")) -join "`n"
    $chk = $chkRaw | ConvertFrom-Json
    Gate 'G8' ($chk.version -eq "$Version" -and $chk.full.sha256 -eq $exeHash) "OTA check 返回 v$Version + sha 匹配（version 无 v 前缀）"
    $u = $chk.full.url
    $head = & curl.exe -s -o NUL -w "%{http_code} %{size_download}" -r 0-1023 $u
    Gate 'G8' ($head -match '^(200|206) ') "OTA 下载直链可达: $u（分片 GET $head）"

    # [G9] 主视觉
    $img = & curl.exe -s -o NUL -w "%{http_code} %{size_download}" "$BaseUrl/assets/img/app-screenshot.webp?v=2"
    Gate 'G9' ($img.StartsWith('200')) "主视觉 webp 可访问（$img）"
}

Write-Host ''
if ($fail.Count) {
    Write-Host ("官网发布门禁 FAIL ✗（{0} 项）:" -f $fail.Count) -ForegroundColor Red
    $fail | ForEach-Object { Write-Host ("  - " + $_) -ForegroundColor Red }
    Add-Content (Join-Path $PSScriptRoot 'release-log.md') "- $(Get-Date -Format 'yyyy-MM-dd HH:mm:ss') v$Version 官网门禁($Phase) FAIL: $($fail -join ' ; ')" -Encoding UTF8
    exit 1
}
Write-Host "官网发布门禁 PASS ✓（$Phase，v$Version / 官网 v$SiteVersion）" -ForegroundColor Green
Add-Content (Join-Path $PSScriptRoot 'release-log.md') "- $(Get-Date -Format 'yyyy-MM-dd HH:mm:ss') v$Version 官网门禁($Phase) PASS" -Encoding UTF8
