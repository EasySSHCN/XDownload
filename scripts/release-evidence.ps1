# release-evidence.ps1 —— 发布证据一键取证（2026-12-11 定稿；同日 21:5x 证据硬化）
# 用法： powershell -NoProfile -File .\scripts\release-evidence.ps1 -Version 1.4.14
#        powershell -NoProfile -File .\scripts\release-evidence.ps1 -SelfTest   # 自测 FAIL 分支，跑完自动清理临时目录
# 输出：Markdown 证据块（本地哈希/官网/双仓/池）+ 四段硬化检查：
#   1) [清单校验]    dist\v<ver>\SHA256SUMS.txt 逐文件 sha256（尺寸相同不可信的补充判据）
#   2) [rebuilt 判定] dist 与 软件端 同名 exe 的 size+sha 对比（同尺寸不同字节 = 疑似中间构建）
#   3) [BASELINE]    以 GitHub Release 附件 digest 为唯一裁决（GitHub匹配 / 不匹配 / 不可达 / 无记录）
#   4) [OTA 一致性]  线上 /versions/latest.json 与本地 dist latest.json 的 version/full.sha256/full.size
# 终局：EVIDENCE=OK 或 EVIDENCE=FAIL: <原因列表>，并 exit 0/1。
# 裁决原则（2026-12-11 立）：归档位(软件端/)与构建位(dist/)都不能默认可信，唯一裁决 = 文件 size+sha256
#   与发布侧（SHA256SUMS/latest.json + GitHub 附件 digest）双向匹配；仅一侧匹配 = 来源存疑。
param(
  [string]$Version,
  [switch]$SelfTest
)
$ErrorActionPreference = "Continue"
$root = Split-Path $PSScriptRoot -Parent
$script:FailReasons = New-Object System.Collections.ArrayList
$script:WarnReasons = New-Object System.Collections.ArrayList
function Add-Fail([string]$m) { [void]$script:FailReasons.Add($m) }
function Add-Warn([string]$m) { [void]$script:WarnReasons.Add($m) }
function Get-EvFile($p) { if (Test-Path -LiteralPath $p) { "{0:N0} B  {1}  {2}" -f (Get-Item -LiteralPath $p).Length, (Get-Item -LiteralPath $p).LastWriteTime.ToString('yyyy-MM-ddTHH:mm:ss'), (Get-FileHash -LiteralPath $p -Algorithm SHA256).Hash.ToLower() } else { "缺失: $p" } }
function Get-ShaHex([string]$p) { if (Test-Path -LiteralPath $p) { (Get-FileHash -LiteralPath $p -Algorithm SHA256).Hash.ToLower() } else { $null } }
function Get-FileSize([string]$p) { if (Test-Path -LiteralPath $p) { [int64](Get-Item -LiteralPath $p).Length } else { $null } }
function Get-MTimeStr([string]$p) { if (Test-Path -LiteralPath $p) { (Get-Item -LiteralPath $p).LastWriteTime.ToString('yyyy-MM-ddTHH:mm:ss') } else { $null } }

# 逐文件清单校验（可被 -SelfTest 复用）
function Invoke-ManifestCheck {
  param([string]$Dir, [string]$ManifestPath)
  $res = New-Object psobject
  $res | Add-Member NoteProperty HasManifest $false
  $res | Add-Member NoteProperty Total 0
  $res | Add-Member NoteProperty Ok 0
  $res | Add-Member NoteProperty Fail $false
  $res | Add-Member NoteProperty Lines @()
  if (-not (Test-Path -LiteralPath $ManifestPath)) { return $res }
  $res.HasManifest = $true
  $out = New-Object System.Collections.ArrayList
  $rows = 0; $ok = 0
  foreach ($raw in (Get-Content -LiteralPath $ManifestPath -Encoding UTF8)) {
    $ln = "$raw".Trim()
    if ($ln -eq '' -or $ln.StartsWith('#')) { continue }
    $m = [regex]::Match($ln, '^([0-9a-fA-F]{64})\s+\*?(.+)$')
    if (-not $m.Success) { $rows++; $res.Fail = $true; [void]$out.Add("UNPARSED $ln"); continue }
    $want = $m.Groups[1].Value.ToLower()
    $name = $m.Groups[2].Value.Trim()
    $rows++
    $p = Join-Path $Dir $name
    if (-not (Test-Path -LiteralPath $p)) { $res.Fail = $true; [void]$out.Add("MISSING $name 记录=$want"); continue }
    $got = (Get-FileHash -LiteralPath $p -Algorithm SHA256).Hash.ToLower()
    if ($got -eq $want) { $ok++ } else { $res.Fail = $true; [void]$out.Add("MISMATCH $name 记录=$want 实际=$got") }
  }
  $res.Total = $rows; $res.Ok = $ok; $res.Lines = $out.ToArray()
  return $res
}

# ---------------------------------------------------------------- SelfTest
if ($SelfTest) {
  Write-Output "## release-evidence.ps1 自测（FAIL 分支验证，$(Get-Date -Format s)）"
  $tmp = Join-Path ([System.IO.Path]::GetTempPath()) ("xd-evidence-selftest-" + [guid]::NewGuid().ToString('N'))
  $okAll = $true
  try {
    New-Item -ItemType Directory -Path $tmp -Force | Out-Null
    Set-Content -LiteralPath (Join-Path $tmp 'alpha.bin') -Value 'alpha-payload-1.4.14' -Encoding ASCII
    Set-Content -LiteralPath (Join-Path $tmp 'beta.bin') -Value 'beta-payload-1.4.14' -Encoding ASCII
    $aSha = (Get-FileHash -LiteralPath (Join-Path $tmp 'alpha.bin') -Algorithm SHA256).Hash.ToLower()
    $bSha = (Get-FileHash -LiteralPath (Join-Path $tmp 'beta.bin') -Algorithm SHA256).Hash.ToLower()
    $fake = ('0' * 64)

    # A) 正确清单 → 必须 OK
    $goodMf = Join-Path $tmp 'GOOD-SHA256SUMS.txt'
    Set-Content -LiteralPath $goodMf -Value @("$aSha  alpha.bin", "$bSha  beta.bin") -Encoding ASCII
    $g = Invoke-ManifestCheck -Dir $tmp -ManifestPath $goodMf
    Write-Output ("- GOOD 清单: HasManifest={0} OK={1}/{2} Fail={3}" -f $g.HasManifest, $g.Ok, $g.Total, $g.Fail)
    if (-not ($g.HasManifest -and $g.Ok -eq 2 -and $g.Total -eq 2 -and -not $g.Fail)) { $okAll = $false; Write-Output "- ASSERT 失败: 正确清单未判 OK" }

    # B) 篡改一行记录 → 必须 FAIL 且输出 MISMATCH
    $badMf = Join-Path $tmp 'BAD-SHA256SUMS.txt'
    Set-Content -LiteralPath $badMf -Value @("$aSha  alpha.bin", "$fake  beta.bin") -Encoding ASCII
    $b = Invoke-ManifestCheck -Dir $tmp -ManifestPath $badMf
    Write-Output ("- BAD  清单: OK={0}/{1} Fail={2}" -f $b.Ok, $b.Total, $b.Fail)
    foreach ($l in $b.Lines) { Write-Output "  $l" }
    if (-not ($b.Fail -and $b.Ok -eq 1 -and $b.Total -eq 2)) { $okAll = $false; Write-Output "- ASSERT 失败: 篡改清单未判 FAIL" }
    $hit = @($b.Lines | Where-Object { $_ -match ('^MISMATCH beta\.bin 记录=' + $fake + ' 实际=[0-9a-f]{64}$') })
    if ($hit.Count -ne 1) { $okAll = $false; Write-Output "- ASSERT 失败: 未输出规定的 MISMATCH 行" } else { Write-Output "- ASSERT OK: FAIL 分支命中 → 主流程将 exit 1（EVIDENCE=FAIL）" }

    # C) 缺文件 → 必须 FAIL(MISSING)
    $missMf = Join-Path $tmp 'MISS-SHA256SUMS.txt'
    Set-Content -LiteralPath $missMf -Value @("$aSha  ghost.bin") -Encoding ASCII
    $mf = Invoke-ManifestCheck -Dir $tmp -ManifestPath $missMf
    Write-Output ("- MISS 清单: Fail={0} 行={1}" -f $mf.Fail, (@($mf.Lines) -join ' | '))
    if (-not $mf.Fail) { $okAll = $false; Write-Output "- ASSERT 失败: 缺文件未判 FAIL" }

    # D) 无清单 → 必须 HasManifest=$false（不误判）
    $none = Invoke-ManifestCheck -Dir $tmp -ManifestPath (Join-Path $tmp 'NOPE.txt')
    if ($none.HasManifest) { $okAll = $false; Write-Output "- ASSERT 失败: 无清单被误判为有清单" } else { Write-Output "- ASSERT OK: 无清单时跳过校验，不误判" }
  }
  catch {
    $okAll = $false
    Write-Output ("- 自测异常: " + $_.Exception.Message)
  }
  finally {
    if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue }
    if (Test-Path -LiteralPath $tmp) { Write-Output "- 清理失败，残留: $tmp"; $okAll = $false } else { Write-Output "- 清理: 临时目录已删除，无残留" }
  }
  if ($okAll) { Write-Output "`nSELFTEST=OK"; exit 0 } else { Write-Output "`nSELFTEST=FAIL"; exit 1 }
}

if ([string]::IsNullOrWhiteSpace($Version)) {
  Write-Output "用法: powershell -NoProfile -File scripts\release-evidence.ps1 -Version <x.y.z> [-SelfTest]"
  exit 2
}

$distDir  = Join-Path $root "dist\v$Version"
$swDir    = Join-Path $root ("软件端\v" + $Version + "\产物")
$distExe  = Join-Path $distDir "XDownload-$Version-portable.exe"

Write-Output "## 发布证据 v$Version（生成 $(Get-Date -Format s)）`n"
Write-Output "### 本地产物（含 mtime，便于识别中间构建）"
Write-Output ('- exe: `' + $distExe + '` -> ' + (Get-EvFile $distExe))
Write-Output ('- apk: `' + (Join-Path $root "android-shell\app\build\outputs\apk\debug\app-debug.apk") + '` -> ' + (Get-EvFile (Join-Path $root "android-shell\app\build\outputs\apk\debug\app-debug.apk")))
Write-Output ('- so : `' + (Join-Path $root "android-shell\app\src\main\jniLibs\arm64-v8a\libxdengine.so") + '` -> ' + (Get-EvFile (Join-Path $root "android-shell\app\src\main\jniLibs\arm64-v8a\libxdengine.so")))

Write-Output "`n### 线上（curl 回读）"
foreach ($u in @("https://xdownload.cn/version.txt","https://xdownload.cn/versions/latest.json")) {
  try { $r = Invoke-WebRequest $u -TimeoutSec 20 -UseBasicParsing; Write-Output ("- {0} -> HTTP {1} / {2}B" -f $u, $r.StatusCode, $r.RawContentLength); if ($u -match 'latest.json') { Write-Output '```'; Write-Output $r.Content; Write-Output '```' } else { Write-Output ("  " + $r.Content.Trim()) } }
  catch { Write-Output ("- {0} -> ERROR {1}" -f $u, $_.Exception.Message) }
}
try { $m=(Invoke-WebRequest "https://xdownload.cn/assets/js/main.js" -TimeoutSec 20 -UseBasicParsing).Content; $m -split "`n" | Select-String 'SOFTWARE_VERSION|SITE_VERSION' | ForEach-Object { Write-Output ("- main.js: " + $_.Line.Trim()) } } catch {}

Write-Output "`n### 双仓 Release"
Write-Output ("- GitHub: https://github.com/EasySSHCN/XDownload/releases/tag/v{0}" -f $Version)
Write-Output ("- Gitee : https://gitee.com/easyssh/XDownload/releases/tag/v{0}" -f $Version)
$script:GhOk = $false
$script:GhAssets = @{}
try {
  $gh = Invoke-RestMethod "https://api.github.com/repos/EasySSHCN/XDownload/releases/tags/v$Version" -TimeoutSec 20 -Headers @{'User-Agent'='xd-release-evidence'}
  foreach($a in $gh.assets){
    Write-Output ("  - GH {0} {1:N0}B {2}" -f $a.name,$a.size,$a.digest)
    $dg = [string]$a.digest
    if ($dg -match '^sha256:([0-9a-fA-F]{64})$') { $script:GhAssets[$a.name] = $Matches[1].ToLower() } else { $script:GhAssets[$a.name] = $null }
  }
  $script:GhOk = $true
} catch { Write-Output "  - GH API 读取失败: $($_.Exception.Message)" }
Write-Output ("- tag->commit: " + (git -C $root rev-parse --short "v$Version^{}" 2>$null))

Write-Output "`n### 需求池"
$j = Get-Content (Join-Path $root "reqpool\requirements-pool.json") -Raw -Encoding UTF8 | ConvertFrom-Json
Write-Output ("- total={0}" -f $j.items.Count)
$j.items | Group-Object status | ForEach-Object { Write-Output ("  - {0}={1}" -f $_.Name,$_.Count) }

# ============================================================ 1) 清单逐文件哈希
Write-Output "`n### 清单逐文件哈希校验（dist\v$Version\SHA256SUMS.txt）"
$sumsPath = Join-Path $distDir "SHA256SUMS.txt"
$mc = Invoke-ManifestCheck -Dir $distDir -ManifestPath $sumsPath
if (-not $mc.HasManifest) {
  Write-Output ("- 无清单，跳过逐文件校验（{0}）" -f $sumsPath)
} else {
  foreach ($l in $mc.Lines) { Write-Output $l }
  if ($mc.Fail) {
    $bad = $mc.Total - $mc.Ok
    Write-Output ("[清单校验] FAIL {0}/{1} 项不符" -f $bad, $mc.Total)
    Add-Fail ("清单校验 {0}/{1} 项不符" -f $bad, $mc.Total)
  } else {
    Write-Output ("[清单校验] OK {0}/{0}" -f $mc.Total)
  }
  # 清单 vs GitHub 附件 digest 双向匹配（仅统计两侧均有记录者）
  if ($script:GhOk) {
    $both = 0; $agree = 0; $skip = New-Object System.Collections.ArrayList
    foreach ($n in @($script:GhAssets.Keys)) {
      if ($null -eq $script:GhAssets[$n]) { continue }
      if (-not (Test-Path -LiteralPath (Join-Path $distDir $n))) { continue }
      $rec = $null
      foreach ($raw in (Get-Content -LiteralPath $sumsPath -Encoding UTF8)) {
        $mm = [regex]::Match("$raw".Trim(), '^([0-9a-fA-F]{64})\s+\*?(.+)$')
        if ($mm.Success -and $mm.Groups[2].Value.Trim() -eq $n) { $rec = $mm.Groups[1].Value.ToLower() }
      }
      if (-not $rec) { [void]$skip.Add($n); continue }   # 清单未收录者无从配对，不计入分母
      $both++
      if ($rec -eq $script:GhAssets[$n]) { $agree++ }
      else { Write-Output ("MISMATCH-HANDSHAKE {0} 清单={1} GitHub={2}" -f $n, $rec, $script:GhAssets[$n]); Add-Fail ("清单与 GitHub digest 不符: $n") }
    }
    Write-Output ("- 双向匹配（清单↔GitHub）: OK {0}/{1}" -f $agree, $both)
    if ($skip.Count -gt 0) { Write-Output ("- 清单未收录（不计入双向匹配）: " + ($skip -join ', ')) }
  }
}

# ============================================================ 2) rebuilt 判定
Write-Output "`n### rebuilt 判定（dist vs 软件端，同尺寸不同字节检测）"
$swExe = Join-Path $swDir "XDownload-$Version-portable.exe"
if (-not (Test-Path -LiteralPath $distExe)) {
  Write-Output ("- dist exe 缺失，无法判定（{0}）" -f $distExe)
  Add-Fail "dist exe 缺失"
}
if (-not (Test-Path -LiteralPath $swExe)) {
  Write-Output ("- 软件端无该版本 exe，跳过对比（{0}）" -f $swExe)
} elseif (Test-Path -LiteralPath $distExe) {
  $ds = Get-FileSize $distExe; $ws = Get-FileSize $swExe
  $dh = Get-ShaHex $distExe;    $wh = Get-ShaHex $swExe
  if ($ds -eq $ws -and $dh -eq $wh) {
    Write-Output ("- SAME  size={0:N0} sha={1}（dist 与 软件端 字节一致）" -f $ds, $dh)
  } elseif ($ds -eq $ws -and $dh -ne $wh) {
    Write-Output ("- REBUILT? 同尺寸不同字节，疑似中间构建")
    Write-Output ("  - dist  : size={0:N0} mtime={1} sha={2}" -f $ds, (Get-MTimeStr $distExe), $dh)
    Write-Output ("  - 软件端: size={0:N0} mtime={1} sha={2}" -f $ws, (Get-MTimeStr $swExe), $wh)
    Write-Output "  - 仅比 size 无法识别此类保真缺陷；裁决以下方 BASELINE(GitHub digest) 为准。"
    Add-Warn ("rebuilt? dist 与 软件端 同尺寸不同字节（dist={0} / 软件端={1}）" -f $dh.Substring(0,12), $wh.Substring(0,12))
  } else {
    Write-Output ("- SIZE-DIFF dist={0:N0} / 软件端={1:N0}（尺寸不同，非同类构建）" -f $ds, $ws)
    Write-Output ("  - dist  sha={0} mtime={1}" -f $dh, (Get-MTimeStr $distExe))
    Write-Output ("  - 软件端 sha={0} mtime={1}" -f $wh, (Get-MTimeStr $swExe))
  }
}

# ============================================================ 3) BASELINE 判定
Write-Output "`n### BASELINE 判定（以 GitHub Release 附件 digest 为唯一裁决）"
if (-not $script:GhOk) { Write-Output "- GitHub API 不可达：本次 BASELINE 全部标注「不可达」，不作裁决" }
foreach ($n in @("XDownload-$Version-portable.exe","XDownload-$Version-portable.exe.sig","latest.json","SHA256SUMS.txt")) {
  $p = Join-Path $distDir $n
  if (-not (Test-Path -LiteralPath $p)) { Write-Output ("- {0} size=缺失 sha=缺失 baseline=无记录" -f $n); continue }
  $sz = Get-FileSize $p; $sh = Get-ShaHex $p
  if (-not $script:GhOk) { $bl = '不可达' }
  elseif (-not $script:GhAssets.ContainsKey($n)) { $bl = '无记录' }
  elseif ($null -eq $script:GhAssets[$n]) { $bl = '无记录' }
  elseif ($script:GhAssets[$n] -eq $sh) { $bl = 'GitHub匹配' }
  else { $bl = '不匹配'; Add-Fail ("BASELINE 不匹配: {0}（dist={1} GitHub={2}，勿作重传源）" -f $n, $sh.Substring(0,12), $script:GhAssets[$n].Substring(0,12)) }
  Write-Output ("- {0} size={1} sha={2} baseline={3}" -f $n, $sz, $sh, $bl)
}

# ============================================================ 4) OTA 一致性
Write-Output "`n### OTA 一致性（线上 /versions/latest.json vs 本地）"
$otaUrl = "https://xdownload.cn/versions/latest.json"
$localLatest = Join-Path $distDir "latest.json"
$online = $null; $onlineErr = $null
try {
  $lr = Invoke-WebRequest $otaUrl -TimeoutSec 20 -UseBasicParsing
  $online = ($lr.Content | ConvertFrom-Json)
} catch { $onlineErr = $_.Exception.Message }
if ($null -eq $online) {
  Write-Output ("- 线上不可达，OTA 一致性跳过（{0}）" -f $onlineErr)
  $onlineOk = $false
} else {
  $onlineOk = $true
  Write-Output ("- 线上: version={0} full.sha256={1} full.size={2}" -f $online.version, $online.full.sha256, $online.full.size)
  # 历史版本保护：线上已推进到更高版本时，本地该 tag 的 latest.json 必然≠线上，不能据此判证据不成立
  $tv = $null; $ov = $null
  [void][version]::TryParse(("$Version" -replace '[^0-9.]', ''), [ref]$tv)
  [void][version]::TryParse(("$($online.version)" -replace '[^0-9.]', ''), [ref]$ov)
  if ($null -ne $tv -and $null -ne $ov -and $ov -gt $tv) {
    Write-Output ("- 线上 OTA 已推进到 v{0}（> 目标 v{1}）：历史版本不做 OTA 硬校验，**以线上为准**" -f $online.version, $Version)
    Write-Output ("- 本地 latest.json（{0}）仅作归档参照，不计入 FAIL" -f $(if (Test-Path -LiteralPath $localLatest) { "{0:N0}B" -f (Get-FileSize $localLatest) } else { '缺失' }))
  } elseif ($null -ne $tv -and $null -ne $ov -and $ov -lt $tv) {
    Write-Output ("- 线上 OTA 落后：线上 v{0} < 目标 v{1}（OTA 未生效）" -f $online.version, $Version)
    Add-Fail ("线上 OTA 未推进到 v{0}（线上={1}）" -f $Version, $online.version)
  } elseif (-not (Test-Path -LiteralPath $localLatest)) {
    Write-Output ("- 本地 latest.json 缺失（{0}）" -f $localLatest)
    Add-Fail "本地 latest.json 缺失（OTA 无法一致性校验）"
  } else {
    $local = $null
    try { $local = (Get-Content -LiteralPath $localLatest -Raw -Encoding UTF8 | ConvertFrom-Json) } catch { Write-Output ("- 本地 latest.json 解析失败: " + $_.Exception.Message); Add-Fail "本地 latest.json 解析失败" }
    if ($null -ne $local) {
      $lsz = Get-FileSize $localLatest
      Write-Output ("- 本地: version={0} full.sha256={1} full.size={2}（文件 {3:N0}B）" -f $local.version, $local.full.sha256, $local.full.size, $lsz)
      $diffs = New-Object System.Collections.ArrayList
      if ("$($local.version)" -ne "$($online.version)") { [void]$diffs.Add(("version 线上={0} 本地={1}" -f $online.version, $local.version)) }
      if ("$($local.full.sha256)".ToLower() -ne "$($online.full.sha256)".ToLower()) { [void]$diffs.Add(("full.sha256 线上={0} 本地={1}" -f $online.full.sha256, $local.full.sha256)) }
      if ([int64]$local.full.size -ne [int64]$online.full.size) { [void]$diffs.Add(("full.size 线上={0} 本地={1}" -f $online.full.size, $local.full.size)) }
      if ($diffs.Count -eq 0) { Write-Output "- 结论: 一致（version/full.sha256/full.size 三项全等）" }
      else {
        Write-Output ("- 结论: 不一致 → " + ($diffs -join '; '))
        Write-Output "- 注: 本地 latest.json 可能是发布中间件产物（含 full.url 指向官网直链），**以线上为准**。"
        Add-Fail ("OTA 不一致: " + ($diffs -join '; '))
      }
    }
  }
}

Write-Output "`n### 中间构建检查（固定步骤）"
Write-Output "- 若以上任何哈希与发布记录不一致：以**最终落盘文件**为准，历史值标注「中间构建作废」；"
Write-Output "- 判据：mtime 必须是最后一次构建时间；APK 版本号须等于 exe 版本号。"
Write-Output "- 已自动化：清单逐文件哈希 / rebuilt 判定 / BASELINE(GitHub digest) / OTA 一致性——**EVIDENCE=FAIL 视为发布未完成**。"

# ============================================================ 5) 结论行
Write-Output "`n### 结论"
foreach ($w in $script:WarnReasons) { Write-Output ("- WARN: " + $w) }
if ($script:FailReasons.Count -eq 0) {
  Write-Output "EVIDENCE=OK"
  exit 0
} else {
  Write-Output ("EVIDENCE=FAIL: " + ($script:FailReasons -join '；'))
  exit 1
}
