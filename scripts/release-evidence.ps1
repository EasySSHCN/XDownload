# release-evidence.ps1 —— 发布证据一键取证（2026-12-11 定稿；同日 21:5x 证据硬化；22:1x 二轮加强）
# 用法： powershell -NoProfile -File .\scripts\release-evidence.ps1 -Version 1.4.14
#        powershell -NoProfile -File .\scripts\release-evidence.ps1 -SelfTest   # 自测 FAIL 分支，跑完自动清理临时目录
#        powershell -NoProfile -File .\scripts\release-evidence.ps1 -Version 1.4.14 -Root D:\tmp\xd   # 指定证据根（dry-run/自测专用）
# 输出：Markdown 证据块（本地哈希/官网/双仓/池）+ 五段硬化检查：
#   1) [清单校验]              dist\v<ver>\SHA256SUMS.txt 逐文件 sha256（尺寸相同不可信的补充判据）
#   2) [rebuilt 判定]          dist 与 软件端 同名 exe 的 size+sha 对比（同尺寸不同字节 = 疑似中间构建）
#   3) [rebuilt-after-release] dist 产物 mtime 晚于"该版本发布时刻" → 逐文件 ⚠ rebuilt-after-release 标记
#                              发布时刻优先级：① GitHub published_at ② 线上 latest.json 的 pub_date（须版本相符）
#                              ③ 都取不到 → release-time=unknown（照常标注，**不判 FAIL**）
#   4) [BASELINE 显式判定]     exe/sig/latest.json/SHA256SUMS 每个产物显式输出
#                              `BASELINE-OK <file>` 或 `NOT-BASELINE <file> reason=<...>`
#                              依据 = GitHub 附件 digest 与 dist\v<ver>\SHA256SUMS.txt **双向匹配**
#   5) [OTA 一致性]            线上 /versions/latest.json 与本地 dist latest.json 的 version/full.sha256/full.size
# 终局：EVIDENCE=OK 或 EVIDENCE=FAIL: <原因列表>，附带计数
#       `BASELINE-OK=n / NOT-BASELINE=m / rebuilt-after-release=k`，并 exit 0/1。
# 裁决原则（2026-12-11 立）：归档位(软件端/)与构建位(dist/)都不能默认可信，唯一裁决 = 文件 size+sha256
#   与发布侧（SHA256SUMS/latest.json + GitHub 附件 digest）双向匹配；仅一侧匹配 = 来源存疑。
param(
  [string]$Version,
  [switch]$SelfTest,
  # -Root：可选「证据根目录」（默认 = 本脚本父目录，即仓库根）。
  # 唯一用途：dry-run/自测把证据根指向临时目录（scripts\test-evidence-gate.ps1）；
  # 发布流程 release.ps1 3b/9 硬闸显式传 -Root <仓库根>，与缺省行为完全等价。
  [string]$Root = ''
)
$ErrorActionPreference = "Continue"
$root = if ([string]::IsNullOrWhiteSpace($Root)) { Split-Path $PSScriptRoot -Parent } else { [IO.Path]::GetFullPath($Root).TrimEnd([char[]]@('\', '/')) }
$script:FailReasons = New-Object System.Collections.ArrayList
$script:WarnReasons = New-Object System.Collections.ArrayList
function Add-Fail([string]$m) { [void]$script:FailReasons.Add($m) }
function Add-Warn([string]$m) { [void]$script:WarnReasons.Add($m) }
function Get-EvFile($p) { if (Test-Path -LiteralPath $p) { "{0:N0} B  {1}  {2}" -f (Get-Item -LiteralPath $p).Length, (Get-Item -LiteralPath $p).LastWriteTime.ToString('yyyy-MM-ddTHH:mm:ss'), (Get-FileHash -LiteralPath $p -Algorithm SHA256).Hash.ToLower() } else { "缺失: $p" } }
function Get-ShaHex([string]$p) { if (Test-Path -LiteralPath $p) { (Get-FileHash -LiteralPath $p -Algorithm SHA256).Hash.ToLower() } else { $null } }
function Get-FileSize([string]$p) { if (Test-Path -LiteralPath $p) { [int64](Get-Item -LiteralPath $p).Length } else { $null } }
function Get-MTimeStr([string]$p) { if (Test-Path -LiteralPath $p) { (Get-Item -LiteralPath $p).LastWriteTime.ToString('yyyy-MM-ddTHH:mm:ss') } else { $null } }

# --- 二轮加强用：发布时刻解析 / rebuilt-after-release 判定（可被 -SelfTest 复用）---
$script:BaselineOk   = 0
$script:BaselineNot  = 0
$script:RebuiltCount = 0
$script:GhPublished  = $null
$script:OnlineLatest      = $null
$script:OnlineLatestErr   = $null
$script:OnlineLatestTried = $false

# 线上 latest.json 只取一次（OTA 段与本段共用，避免重复请求）
function Get-CachedOnlineLatest {
  if (-not $script:OnlineLatestTried) {
    $script:OnlineLatestTried = $true
    try { $script:OnlineLatest = ((Invoke-WebRequest 'https://xdownload.cn/versions/latest.json' -TimeoutSec 20 -UseBasicParsing).Content | ConvertFrom-Json) }
    catch { $script:OnlineLatestErr = $_.Exception.Message }
  }
  return $script:OnlineLatest
}

# 发布时刻：① GitHub published_at → ② 线上 latest.json.pub_date（须版本相符）→ ③ unknown
function Get-ReleaseTime([string]$Ver) {
  $o = [pscustomobject]@{ Time = $null; Source = 'unknown'; Detail = '' }
  if ($null -ne $script:GhPublished) { $o.Time = $script:GhPublished; $o.Source = 'github-published_at'; return $o }
  $ol = Get-CachedOnlineLatest
  if ($null -eq $ol) {
    $o.Detail = ('GitHub 不可用且线上 latest.json 不可达: {0}' -f $script:OnlineLatestErr)
    return $o
  }
  if ("$($ol.version)" -ne "$Ver") {
    $o.Detail = ('线上版本 {0} ≠ 目标 {1}，其 pub_date 不适用' -f $ol.version, $Ver)
    return $o
  }
  $pd = $null
  if ($ol.PSObject.Properties.Name -contains 'pub_date') { $pd = $ol.pub_date }
  if ([string]::IsNullOrWhiteSpace("$pd")) { $o.Detail = '线上 latest.json 无 pub_date 字段'; return $o }
  try { $o.Time = [DateTimeOffset]::Parse([string]$pd).ToLocalTime(); $o.Source = 'online-latest.pub_date' }
  catch { $o.Detail = ('pub_date 解析失败: {0}' -f $pd) }
  return $o
}

# mtime 是否晚于发布时刻（发布时刻未知 → 恒 false，绝不据此判 FAIL）
function Test-RebuiltAfterRelease([string]$Path, $ReleaseTime) {
  if ($null -eq $ReleaseTime) { return $false }
  if (-not (Test-Path -LiteralPath $Path)) { return $false }
  return ((Get-Item -LiteralPath $Path).LastWriteTime -gt $ReleaseTime.LocalDateTime)
}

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

    # E) rebuilt-after-release 判定：mtime 晚于发布 → True；早于 → False；发布时刻未知/文件缺失 → False（不误判 FAIL）
    $rel = [DateTimeOffset]::Parse('2026-12-08T12:07:00+08:00')
    $oldF = Join-Path $tmp 'old.bin'; $newF = Join-Path $tmp 'new.bin'
    Set-Content -LiteralPath $oldF -Value 'old-payload' -Encoding ASCII
    Set-Content -LiteralPath $newF -Value 'new-payload' -Encoding ASCII
    (Get-Item -LiteralPath $oldF).LastWriteTime = $rel.LocalDateTime.AddMinutes(-30)
    (Get-Item -LiteralPath $newF).LastWriteTime = $rel.LocalDateTime.AddMinutes(90)
    $rOld = Test-RebuiltAfterRelease $oldF $rel
    $rNew = Test-RebuiltAfterRelease $newF $rel
    $rUnk = Test-RebuiltAfterRelease $newF $null
    $rGone = Test-RebuiltAfterRelease (Join-Path $tmp 'ghost.bin') $rel
    Write-Output ("- after-release: old={0} new={1} release-unknown={2} missing={3}" -f $rOld, $rNew, $rUnk, $rGone)
    if ((-not $rOld) -and $rNew -and (-not $rUnk) -and (-not $rGone)) {
      Write-Output "- ASSERT OK: rebuilt-after-release 判定正确（release-time 未知 → 不判 FAIL）"
    } else { $okAll = $false; Write-Output "- ASSERT 失败: rebuilt-after-release 判定不符（期望 False/True/False/False）" }

    # F) release-time 优先级：GitHub published_at 在时优先取它
    $savedPub = $script:GhPublished
    $script:GhPublished = $rel
    $rtT = Get-ReleaseTime '1.2.3'
    $script:GhPublished = $savedPub
    Write-Output ("- release-time: source={0} time={1}" -f $rtT.Source, $rtT.Time)
    if ($rtT.Source -eq 'github-published_at') { Write-Output "- ASSERT OK: 发布时刻优先取 GitHub published_at" }
    else { $okAll = $false; Write-Output "- ASSERT 失败: 发布时刻未优先取 GitHub published_at" }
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
  Write-Output "用法: powershell -NoProfile -File scripts\release-evidence.ps1 -Version <x.y.z> [-SelfTest] [-Root <dir>]"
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
  if ($gh.published_at) {
    try { $script:GhPublished = [DateTimeOffset]::Parse([string]$gh.published_at).ToLocalTime() } catch { $script:GhPublished = $null }
  }
  if ($null -ne $script:GhPublished) {
    Write-Output ("  - GH published_at: {0}（本地 {1}）" -f $gh.published_at, $script:GhPublished.ToString('yyyy-MM-ddTHH:mm:sszzz'))
  } else {
    Write-Output ("  - GH published_at: 缺失/不可解析（release-time 将回退线上 pub_date 或 unknown）")
  }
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

# ============================================================ 3) rebuilt-after-release 标记
$evidenceNames = @("XDownload-$Version-portable.exe","XDownload-$Version-portable.exe.sig","latest.json","SHA256SUMS.txt")
Write-Output "`n### rebuilt-after-release 标记（dist\v$Version 产物 mtime vs 该版本发布时刻）"
$rt = Get-ReleaseTime $Version
if ($null -ne $rt.Time) {
  Write-Output ("- release-time = {0}（来源: {1}）" -f $rt.Time.ToString('yyyy-MM-ddTHH:mm:sszzz'), $rt.Source)
} else {
  Write-Output ("- release-time=unknown（{0}）→ 仅标注 mtime，不判 FAIL" -f $rt.Detail)
}
foreach ($n in $evidenceNames) {
  $p = Join-Path $distDir $n
  if (-not (Test-Path -LiteralPath $p)) { Write-Output ("- 跳过（文件缺失）: {0}" -f $n); continue }
  if ($null -eq $rt.Time) {
    Write-Output ("- 无法判定（release-time=unknown）: {0} mtime={1}" -f $n, (Get-MTimeStr $p))
    continue
  }
  if (Test-RebuiltAfterRelease $p $rt.Time) {
    $script:RebuiltCount++
    Write-Output ("⚠ rebuilt-after-release {0} mtime={1} release={2}  ← 该产物在发布之后被重写/重建；mtime 不得再作为「最终构建」依据" -f $n, (Get-MTimeStr $p), $rt.Time.ToString('yyyy-MM-ddTHH:mm:ss'))
  } else {
    Write-Output ("- mtime-ok {0} mtime={1} <= release={2}" -f $n, (Get-MTimeStr $p), $rt.Time.ToString('yyyy-MM-ddTHH:mm:ss'))
  }
}
Write-Output ("- rebuilt-after-release 计数: {0}" -f $script:RebuiltCount)

# ============================================================ 4) BASELINE 显式判定
Write-Output "`n### BASELINE 判定（GitHub 附件 digest ↔ dist\v$Version\SHA256SUMS.txt 双向匹配，逐产物显式判定）"
if (-not $script:GhOk) { Write-Output "- GitHub API 不可达：BASELINE 降级为仅本地清单裁决，不判 FAIL" }
$sumRecords = @{}
if (Test-Path -LiteralPath $sumsPath) {
  foreach ($raw in (Get-Content -LiteralPath $sumsPath -Encoding UTF8)) {
    $mm = [regex]::Match("$raw".Trim(), '^([0-9a-fA-F]{64})\s+\*?(.+)$')
    if ($mm.Success) { $sumRecords[$mm.Groups[2].Value.Trim()] = $mm.Groups[1].Value.ToLower() }
  }
}
foreach ($n in $evidenceNames) {
  $p = Join-Path $distDir $n
  if (-not (Test-Path -LiteralPath $p)) {
    $script:BaselineNot++
    Add-Fail ("BASELINE 不匹配: {0}（reason=file-missing）" -f $n)
    Write-Output ("NOT-BASELINE {0} size=缺失 sha256=缺失 local-sums=缺失 github=缺失 reason=file-missing" -f $n)
    continue
  }
  $sz = Get-FileSize $p; $sh = Get-ShaHex $p
  # 本地清单一侧
  $inSums = $sumRecords.ContainsKey($n)
  $rec = $null; if ($inSums) { $rec = $sumRecords[$n] }
  $sumState = '未收录'; $sumBad = $false
  if ($inSums) { if ($rec -eq $sh) { $sumState = 'match' } else { $sumState = 'mismatch'; $sumBad = $true } }
  # GitHub 一侧
  $ghState = 'unreachable'; $ghSha = $null
  if ($script:GhOk) {
    if (-not $script:GhAssets.ContainsKey($n) -or $null -eq $script:GhAssets[$n]) { $ghState = '无记录' }
    else { $ghSha = $script:GhAssets[$n]; if ($ghSha -eq $sh) { $ghState = 'match' } else { $ghState = 'mismatch' } }
  }
  $reasons = New-Object System.Collections.ArrayList
  if ($sumBad) { [void]$reasons.Add('local-sums-mismatch') }
  if ($ghState -eq 'mismatch') { [void]$reasons.Add('github-digest-mismatch') }
  if ($reasons.Count -eq 0) {
    $script:BaselineOk++
    $extra = ''
    if ($ghState -eq 'unreachable') { $extra = '（GitHub 不可达：仅本地 SUMS 裁决，降级不判 FAIL）' }
    elseif ($ghState -eq '无记录') { $extra = '（GitHub 无该资产 digest：单侧匹配，来源存疑）' }
    elseif ($sumState -eq '未收录') { $extra = '（本地清单未收录：仅 GitHub digest 单侧匹配）' }
    Write-Output ("BASELINE-OK {0} size={1} sha256={2} local-sums={3} github={4}{5}" -f $n, $sz, $sh, $sumState, $ghState, $extra)
  } else {
    $script:BaselineNot++
    $rs = ($reasons -join ',')
    Write-Output ("NOT-BASELINE {0} size={1} sha256={2} local-sums={3} github={4} reason={5}" -f $n, $sz, $sh, $sumState, $ghState, $rs)
    Write-Output ("  - 对照: GitHub digest={0} / 本地清单记录={1}（勿作重传/发布源）" -f $(if ($ghSha) { $ghSha } else { '—' }), $(if ($inSums) { $rec } else { '—' }))
    Add-Fail ("BASELINE 不匹配: {0}（reason={1}，勿作重传源）" -f $n, $rs)
  }
}
Write-Output ("- 计数: BASELINE-OK={0} / NOT-BASELINE={1}" -f $script:BaselineOk, $script:BaselineNot)

# ============================================================ 5) OTA 一致性
Write-Output "`n### OTA 一致性（线上 /versions/latest.json vs 本地）"
$otaUrl = "https://xdownload.cn/versions/latest.json"
$localLatest = Join-Path $distDir "latest.json"
$online = Get-CachedOnlineLatest
$onlineErr = $script:OnlineLatestErr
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

# ============================================================ 5b) 移动包段（W-19 LEAD 2026-12-20 22:56 裁定③）
# dist\mobile\v<ver>\ 3 件套（Android APK / Harmony HAP / 导出 JSON 样本）+ MOBILE-ARTIFACTS.md + SHA256SUMS.txt；
# 与桌面段同口径：文件 sha256 ↔ dist\mobile\v<ver>\SHA256SUMS.txt 逐件比对；目录缺失=本轮未归档移动包（提示跳过，不判 FAIL）。
Write-Output "`n### 移动包段（dist\mobile\v$Version\）"
$mobileDir = Join-Path $root "dist\mobile\v$Version"
$mobileNames = @("XDownload-$Version-android-arm64.apk", "XDownload-$Version-harmony.hap",
                 "xdownload-legacy-export-sample-$Version.json", "MOBILE-ARTIFACTS.md", "SHA256SUMS.txt")
if (-not (Test-Path -LiteralPath $mobileDir)) {
  Write-Output ("- dist\mobile\v$Version\ 不存在：移动段跳过（本轮未归档移动包，不判 FAIL；历史版本无此目录属正常）")
} else {
  $mSums = Join-Path $mobileDir "SHA256SUMS.txt"
  $mRecords = @{}
  if (Test-Path -LiteralPath $mSums) {
    foreach ($raw in (Get-Content -LiteralPath $mSums -Encoding UTF8)) {
      $mm = [regex]::Match("$raw".Trim(), '^([0-9a-fA-F]{64})\s+\*?(.+)$')
      if ($mm.Success) { $mRecords[$mm.Groups[2].Value.Trim()] = $mm.Groups[1].Value.ToLower() }
    }
  } else {
    Write-Output "- 移动清单缺失: $mSums"
    Add-Fail "移动包段: SHA256SUMS.txt 缺失（dist\mobile\v$Version）"
  }
  foreach ($n in $mobileNames) {
    if ($n -eq 'SHA256SUMS.txt') { continue }
    $p = Join-Path $mobileDir $n
    if (-not (Test-Path -LiteralPath $p)) {
      Write-Output ("NOT-MOBILE {0} reason=file-missing（dist\mobile\v{1}\）" -f $n, $Version)
      Add-Fail ("移动包段: {0} 缺失（dist\mobile\v{1}）" -f $n, $Version)
      continue
    }
    $sz = Get-FileSize $p; $sh = Get-ShaHex $p
    $mState = '未收录'; $mBad = $false
    if ($mRecords.ContainsKey($n)) { if ($mRecords[$n] -eq $sh) { $mState = 'match' } else { $mState = 'mismatch'; $mBad = $true } }
    if ($mBad) {
      Write-Output ("NOT-MOBILE {0} size={1} sha256={2} local-sums=mismatch（对照记录={3}）" -f $n, $sz, $sh, $mRecords[$n])
      Add-Fail ("移动包段: {0} 与 dist\mobile\v{1}\SHA256SUMS.txt 不符" -f $n, $Version)
    } else {
      Write-Output ("MOBILE-OK {0} size={1} sha256={2} local-sums={3}" -f $n, $sz, $sh, $mState)
    }
  }
}

Write-Output "`n### 中间构建检查（固定步骤）"
Write-Output "- 若以上任何哈希与发布记录不一致：以**最终落盘文件**为准，历史值标注「中间构建作废」；"
Write-Output "- 判据：mtime 必须是最后一次构建时间；APK 版本号须等于 exe 版本号。"
Write-Output "- 已自动化：清单逐文件哈希 / rebuilt 判定 / **rebuilt-after-release 标记** / **BASELINE-OK·NOT-BASELINE 显式判定** / OTA 一致性——**EVIDENCE=FAIL 视为发布未完成**。"
Write-Output "- 注：「rebuilt-after-release」 只说明「发布之后该文件被重写」，若字节仍与 GitHub digest 一致则内容无误；**不得再用 mtime 反推哪份是正本**（同尺寸不同字节的正本判定只认 BASELINE）。"

# ============================================================ 6) 结论行
Write-Output "`n### 结论"
foreach ($w in $script:WarnReasons) { Write-Output ("- WARN: " + $w) }
Write-Output ("- 计数: BASELINE-OK={0} / NOT-BASELINE={1} / rebuilt-after-release={2}" -f $script:BaselineOk, $script:BaselineNot, $script:RebuiltCount)
if ($script:FailReasons.Count -eq 0) {
  Write-Output "EVIDENCE=OK"
  exit 0
} else {
  Write-Output ("EVIDENCE=FAIL: " + ($script:FailReasons -join '；'))
  exit 1
}
