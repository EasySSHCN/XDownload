#Requires -Version 5.1
<#
.SYNOPSIS
  XDownload 2.0.0 发布门禁只读 dry-run 预检（不构建、不发布、不联网）。

.DESCRIPTION
  按 mobile/docs/p4/beta-to-stable-2.0.0-20261223.md 的 R1-R5 与发布链前置逐项输出
  PASS / WAIT / FAIL 与证据指针。脚本只读仓库；仅 -SelfTest 会在系统临时目录写夹具并清理。

  判定口径：
    PASS = 判据已满足且证据在位
    WAIT = 尚未到窗口/外部材料未到/正式产物未生成（不视为违规）
    FAIL = 必填门禁缺失或状态自相矛盾（阻断发布）

.PARAMETER Root
  可选仓库根目录（默认 = 本脚本父目录）。-SelfTest 使用临时夹具根。

.PARAMETER AsOf
  可选判定时刻（本地时间，字符串）；默认当前时间。

.PARAMETER SelfTest
  构造 PASS / WAIT / FAIL 三套临时夹具，断言三态输出与计数，跑完清理；断言全过 exit 0。
#>
[CmdletBinding()]
param(
    [string]$Root = '',
    [string]$AsOf = '',
    [switch]$SelfTest
)

$ErrorActionPreference = 'Stop'

function Get-RelPath {
    param([string]$Base, [string]$Path)
    $b = [IO.Path]::GetFullPath($Base).TrimEnd([char[]]@('\', '/'))
    $p = [IO.Path]::GetFullPath($Path)
    if ($p.StartsWith($b, [StringComparison]::OrdinalIgnoreCase)) {
        return ($p.Substring($b.Length).TrimStart([char[]]@('\', '/')) -replace '\\', '/')
    }
    return ($p -replace '\\', '/')
}

function Get-Text {
    param([string]$Path)
    if (-not (Test-Path -LiteralPath $Path)) { return $null }
    try { return [IO.File]::ReadAllText($Path, [Text.Encoding]::UTF8) } catch { return $null }
}

function Get-Prop {
    param($Object, [string]$Name)
    if ($null -eq $Object) { return $null }
    $p = $Object.PSObject.Properties[$Name]
    if ($null -eq $p) { return $null }
    return $p.Value
}

function Short-Hash {
    param([string]$Hash)
    if ([string]::IsNullOrWhiteSpace($Hash)) { return '(none)' }
    if ($Hash.Length -ge 16) { return ($Hash.Substring(0, 8) + '…' + $Hash.Substring($Hash.Length - 4)) }
    return $Hash
}

function Write-Utf8NoBom {
    param([string]$Path, [string]$Text)
    $dir = Split-Path -Parent $Path
    if ($dir -and -not (Test-Path -LiteralPath $dir)) { New-Item -ItemType Directory -Path $dir -Force | Out-Null }
    [IO.File]::WriteAllText($Path, $Text, (New-Object Text.UTF8Encoding($false)))
}

$script:Results = New-Object System.Collections.ArrayList

function Add-Check {
    param(
        [string]$Id,
        [string]$Criterion,
        [string]$Status,
        [string]$Detail,
        [string]$Evidence,
        [string]$Logic
    )
    if (@('PASS', 'WAIT', 'FAIL') -notcontains $Status) { throw "unknown status: $Status" }
    [void]$script:Results.Add([pscustomobject]@{
        Id        = $Id
        Criterion = $Criterion
        Status    = $Status
        Detail    = $Detail
        Evidence  = $Evidence
        Logic     = $Logic
    })
}

function Get-TrustEntry {
    param($Trust, [string]$Channel, [string]$Platform)
    $channels = Get-Prop $Trust 'channels'
    $ch = Get-Prop $channels $Channel
    return Get-Prop $ch $Platform
}

function Test-PinShape {
    param(
        $Entry,
        [string[]]$CertTypes,
        [bool]$DebugOnly,
        [switch]$AllowPending
    )
    if ($null -eq $Entry) { return @{ Ok = $false; Pending = $false; Why = 'entry-missing'; Sha = '' } }
    $status = [string](Get-Prop $Entry 'status')
    if ($AllowPending -and $status -like 'pending*') {
        return @{ Ok = $false; Pending = $true; Why = ('pending:' + $status); Sha = '' }
    }
    if ($status -ne 'pinned') { return @{ Ok = $false; Pending = $false; Why = ('status=' + $status); Sha = '' } }
    $sha = [string](Get-Prop $Entry 'certSha256')
    if ($sha -notmatch '^[a-f0-9]{64}$') { return @{ Ok = $false; Pending = $false; Why = 'certSha256-not-lowercase-64hex'; Sha = $sha } }
    $certType = [string](Get-Prop $Entry 'certType')
    if ($CertTypes -notcontains $certType) { return @{ Ok = $false; Pending = $false; Why = ('certType=' + $certType); Sha = $sha } }
    $dbg = Get-Prop $Entry 'debugOnly'
    if ($dbg -isnot [bool]) { return @{ Ok = $false; Pending = $false; Why = 'debugOnly-not-bool'; Sha = $sha } }
    if ([bool]$dbg -ne $DebugOnly) { return @{ Ok = $false; Pending = $false; Why = ('debugOnly=' + [string]$dbg); Sha = $sha } }
    return @{ Ok = $true; Pending = $false; Why = 'ok'; Sha = $sha }
}

function Check-R1 {
    param([string]$RepoRoot, [datetime]$Now)
    $rel = 'docs/release/beta-2.0.0-20261222.md'
    $p = Join-Path $RepoRoot $rel
    $txt = Get-Text $p
    if ($null -eq $txt) {
        Add-Check 'R1' 'Beta 观测 >= 2 周' 'FAIL' 'beta 发布记录缺失，无法读取计时起点' $rel `
            '记录可读且 start+14d <= now => PASS；缺记录/无时间戳 => FAIL；未到期 => WAIT'
        return $null
    }
    $m = [regex]::Match($txt, '线上回读[^\r\n（(]{0,40}[（(]\s*(\d{4}-\d{2}-\d{2})\s+(\d{1,2}):(\d{1,2})([xX])?')
    if (-not $m.Success) {
        Add-Check 'R1' 'Beta 观测 >= 2 周' 'FAIL' 'beta 发布记录中未找到“线上回读（YYYY-MM-DD HH:mm）”时间戳' $rel `
            '记录可读且 start+14d <= now => PASS；缺记录/无时间戳 => FAIL；未到期 => WAIT'
        return $null
    }
    $minuteDigits = $m.Groups[3].Value
    $wild = $m.Groups[4].Success
    if ($wild) { $minuteDigits = $minuteDigits + '9' }  # 19:1x 取区间上限 19:19，避免提前放行
    try {
        $minute = [int]$minuteDigits
        if ($minute -gt 59) { throw 'minute-out-of-range' }
        $stamp = '{0} {1:00}:{2:00}' -f $m.Groups[1].Value, [int]$m.Groups[2].Value, $minute
        $start = [datetime]::ParseExact($stamp, 'yyyy-MM-dd HH:mm', [Globalization.CultureInfo]::InvariantCulture, [Globalization.DateTimeStyles]::AssumeLocal)
    } catch {
        Add-Check 'R1' 'Beta 观测 >= 2 周' 'FAIL' ('beta 发布记录时间戳不可解析: ' + $m.Value) $rel `
            '记录可读且 start+14d <= now => PASS；缺记录/无时间戳 => FAIL；未到期 => WAIT'
        return $null
    }
    $due = $start.AddDays(14)
    $elapsed = ($Now - $start).TotalDays
    $note = if ($wild) { '；19:1x 按 19:19 上限保守计' } else { '' }
    if ($Now -ge $due) {
        Add-Check 'R1' 'Beta 观测 >= 2 周' 'PASS' ("起点={0:yyyy-MM-dd HH:mm}；已过 {1:N2} 天；到期={2:yyyy-MM-dd HH:mm}{3}" -f $start, $elapsed, $due, $note) `
            ($rel + ':23') '记录可读且 start+14d <= now => PASS；缺记录/无时间戳 => FAIL；未到期 => WAIT'
    } else {
        Add-Check 'R1' 'Beta 观测 >= 2 周' 'WAIT' ("起点={0:yyyy-MM-dd HH:mm}；已过 {1:N2} 天；到期={2:yyyy-MM-dd HH:mm}；尚余 {3:N2} 天{4}" -f $start, [math]::Max([double]0, [double]$elapsed), $due, [math]::Max([double]0, [double](($due - $Now).TotalDays)), $note) `
            ($rel + ':23') '记录可读且 start+14d <= now => PASS；缺记录/无时间戳 => FAIL；未到期 => WAIT'
    }
    return $start
}

function Get-DeviceDayTotal {
    param([string]$Path)
    if (-not (Test-Path -LiteralPath $Path)) { return $null }
    $txt = Get-Text $Path
    if ($null -eq $txt) { throw 'device-days.json 不可读' }
    $j = $txt | ConvertFrom-Json
    $total = Get-Prop $j 'total'
    if ($null -ne $total) { return [double]$total }
    $dd = Get-Prop $j 'deviceDays'
    if ($null -ne $dd) { return [double]$dd }
    $entries = Get-Prop $j 'entries'
    if ($null -ne $entries) {
        $sum = 0.0
        foreach ($e in @($entries)) {
            $ed = Get-Prop $e 'deviceDays'
            if ($null -ne $ed) { $sum += [double]$ed; continue }
            $days = Get-Prop $e 'days'
            $devices = Get-Prop $e 'devices'
            if ($null -ne $days -and $null -ne $devices) { $sum += ([double]$days * [double]$devices); continue }
            throw 'entries 项缺少 deviceDays 或 days*devices'
        }
        return $sum
    }
    throw '缺少 total/deviceDays/entries'
}

function Check-R2 {
    param([string]$RepoRoot, [datetime]$Now, $BetaStart)
    $ledgerRel = 'mobile/docs/p2/beta-obs/device-days.json'
    $indexRel = 'mobile/docs/p2/beta-obs/INDEX.md'
    $logic = '归档 device-days 合计 >=30 => PASS；无归档或 <30 => WAIT；账本损坏 => FAIL'
    $ledger = Join-Path $RepoRoot $ledgerRel
    $total = $null
    try { $total = Get-DeviceDayTotal $ledger }
    catch {
        Add-Check 'R2' '累计 30+ 设备日' 'FAIL' ('设备日账本不可用: ' + $_.Exception.Message) $ledgerRel $logic
        return
    }
    if ($null -ne $total) {
        if ($total -ge 30) {
            Add-Check 'R2' '累计 30+ 设备日' 'PASS' ("归档设备日={0:N1}（>=30）" -f $total) $ledgerRel $logic
        } else {
            Add-Check 'R2' '累计 30+ 设备日' 'WAIT' ("归档设备日={0:N1}；尚差 {1:N1} 设备日" -f $total, (30 - $total)) $ledgerRel $logic
        }
        return
    }
    if ($null -ne $BetaStart) {
        $elapsed = [math]::Max([double]0, [double](($Now - $BetaStart).TotalDays))
        $baseline = [math]::Floor($elapsed)
        $earliest = $BetaStart.AddDays(30)
        Add-Check 'R2' '累计 30+ 设备日' 'WAIT' ("无设备日归档；按 1 台/日保守计时已过 {0:N2} 天（约 {1} 设备日）<30；单台最早 {2:yyyy-MM-dd HH:mm}" -f $elapsed, $baseline, $earliest) `
            ($indexRel + ':6-19；' + $ledgerRel + '（未建）') $logic
    } else {
        Add-Check 'R2' '累计 30+ 设备日' 'WAIT' '无设备日归档且 beta 起点不可用，无法计算' $indexRel $logic
    }
}

function Get-TableDataRows {
    param([string]$Text)
    $rows = New-Object System.Collections.ArrayList
    if ($null -eq $Text) { return @() }
    foreach ($line in ($Text -split "\r?\n")) {
        $t = $line.Trim()
        if (-not $t.StartsWith('|')) { continue }
        $cells = @($t.Trim('|') -split '\|' | ForEach-Object { $_.Trim() })
        if ($cells.Count -lt 2) { continue }
        $isSep = $true
        foreach ($c in $cells) { if ($c -notmatch '^:?-{3,}:?$') { $isSep = $false; break } }
        if ($isSep) { continue }
        if ($cells[0] -match '^(日期|Date|date)$' -or $cells[0] -eq '') { continue }
        [void]$rows.Add($cells)
    }
    return @($rows.ToArray())
}

function Check-R3 {
    param([string]$RepoRoot)
    $missing = New-Object System.Collections.ArrayList
    $rows = 0
    $unresolved = 0
    for ($i = 1; $i -le 7; $i++) {
        $rel = "mobile/docs/p2/beta-obs/O$i/O$i-record.md"
        $p = Join-Path $RepoRoot $rel
        $txt = Get-Text $p
        if ($null -eq $txt) { [void]$missing.Add($rel); continue }
        foreach ($cells in (Get-TableDataRows $txt)) {
            $rows++
            $verdict = if ($cells.Count -ge 4) { $cells[3] } else { $cells[$cells.Count - 1] }
            if ($verdict -match 'P1|复现中|未修|待修|FAIL|失败') { $unresolved++ }
        }
    }
    $leftRel = 'mobile/docs/p4/leftovers-20261222.md'
    $leftTxt = Get-Text (Join-Path $RepoRoot $leftRel)
    if ($null -eq $leftTxt) { [void]$missing.Add($leftRel) }
    $leftPending = ($null -ne $leftTxt) -and ($leftTxt -match 'NOT_RUN|待下窗')
    $e2e7Rel = 'mobile/docs/p4/e2e7-ch-b-20261223/confirm.md'
    $e2e7Txt = Get-Text (Join-Path $RepoRoot $e2e7Rel)
    $e2e7Partial = ($null -eq $e2e7Txt) -or ($e2e7Txt -match 'PARTIAL')
    $logic = 'O 记录缺失/有未决功能项 => FAIL；NOT_RUN/PARTIAL 或 O1-O7 无归档行 => WAIT；否则 PASS'
    $detail = "O1-O7 rows=$rows unresolved=$unresolved；leftovers.NOT_RUN=$leftPending；e2e7.PARTIAL=$e2e7Partial；missing=" + $(if ($missing.Count) { $missing -join ',' } else { 'none' })
    $ev = 'mobile/docs/p2/beta-obs/O*-record.md；' + $leftRel + ':56-61；' + $e2e7Rel + ':4'
    if ($missing.Count -gt 0 -or $unresolved -gt 0) {
        Add-Check 'R3' 'Beta 问题清零 + 遗留真机复验关闭' 'FAIL' $detail $ev $logic
    } elseif ($rows -eq 0 -or $leftPending -or $e2e7Partial) {
        Add-Check 'R3' 'Beta 问题清零 + 遗留真机复验关闭' 'WAIT' $detail $ev $logic
    } else {
        Add-Check 'R3' 'Beta 问题清零 + 遗留真机复验关闭' 'PASS' $detail $ev $logic
    }
}

function Check-Trust {
    param([string]$RepoRoot)
    $rel = 'ota/mobile/trust.json'
    $p = Join-Path $RepoRoot $rel
    $trust = $null
    $err = ''
    try {
        $txt = Get-Text $p
        if ($null -eq $txt) { throw 'trust.json 缺失/不可读' }
        $trust = $txt | ConvertFrom-Json
    } catch { $err = $_.Exception.Message }

    $androidLogic = 'stable/android: pinned + release + debugOnly=false + 64hex + 与 beta/android pin 不同 => PASS；否则 FAIL'
    if ($null -eq $trust) {
        Add-Check 'R4-TRUST-ANDROID' 'stable/android release pin 且不等于 beta pin' 'FAIL' $err ($rel + '#/channels/stable/android') $androidLogic
        Add-Check 'R4-TRUST-HARMONY-STABLE' 'stable/harmony 证书 pin' 'FAIL' $err ($rel + '#/channels/stable/harmony') 'pending* => WAIT；pinned 且合法 => PASS；否则 FAIL'
        Add-Check 'R4-TRUST-HARMONY-BETA' 'beta/harmony 证书 pin' 'FAIL' $err ($rel + '#/channels/beta/harmony') 'pending* => WAIT；pinned 且合法 => PASS；否则 FAIL'
        return
    }

    $stableA = Get-TrustEntry $trust 'stable' 'android'
    $betaA = Get-TrustEntry $trust 'beta' 'android'
    $aVal = Test-PinShape $stableA @('release') $false
    $bVal = Test-PinShape $betaA @('debug') $true
    $different = ($aVal.Sha.Length -eq 64 -and $bVal.Sha.Length -eq 64 -and $aVal.Sha -ne $bVal.Sha)
    if ($aVal.Ok -and $bVal.Ok -and $different) {
        Add-Check 'R4-TRUST-ANDROID' 'stable/android release pin 且不等于 beta pin' 'PASS' ("stable={0} release/debugOnly=false；beta={1}；pin 不同" -f (Short-Hash $aVal.Sha), (Short-Hash $bVal.Sha)) `
            ($rel + '#/channels/stable/android,beta/android') $androidLogic
    } else {
        $why = "stableWhy=$($aVal.Why)；betaWhy=$($bVal.Why)；different=$different"
        Add-Check 'R4-TRUST-ANDROID' 'stable/android release pin 且不等于 beta pin' 'FAIL' $why `
            ($rel + '#/channels/stable/android,beta/android') $androidLogic
    }

    $harmonyLogic = 'pending* => WAIT（等 LB W-20 证书）；pinned 且 certType/debugOnly/64hex 合法 => PASS；其他 => FAIL'
    $pairs = @(
        @{ Id = 'R4-TRUST-HARMONY-STABLE'; Name = 'stable/harmony 证书 pin'; Channel = 'stable'; CertTypes = @('release'); DebugOnly = $false },
        @{ Id = 'R4-TRUST-HARMONY-BETA'; Name = 'beta/harmony 证书 pin'; Channel = 'beta'; CertTypes = @('development', 'debug'); DebugOnly = $true }
    )
    foreach ($pair in $pairs) {
        $entry = Get-TrustEntry $trust $pair.Channel 'harmony'
        $v = Test-PinShape $entry $pair.CertTypes ([bool]$pair.DebugOnly) -AllowPending
        $ev = ($rel + '#/channels/' + $pair.Channel + '/harmony；mobile/docs/p4/cert-ready-20261223.md:35-42')
        if ($v.Pending) {
            Add-Check $pair.Id $pair.Name 'WAIT' ("status=$(Get-Prop $entry 'status')；等 LB W-20 回填 release/development 证书") $ev $harmonyLogic
        } elseif ($v.Ok) {
            Add-Check $pair.Id $pair.Name 'PASS' ("pinned cert={0}" -f (Short-Hash $v.Sha)) $ev $harmonyLogic
        } else {
            Add-Check $pair.Id $pair.Name 'FAIL' ("pin 不合法: $($v.Why)") $ev $harmonyLogic
        }
    }
}

function Check-Version {
    param([string]$RepoRoot)
    $rel = 'mobile/version.json'
    $logic = 'stage=stable 且 publicRelease=true => PASS；stage=beta 且 publicRelease=false => WAIT(待切)；不一致/未知 => FAIL'
    $txt = Get-Text (Join-Path $RepoRoot $rel)
    if ($null -eq $txt) {
        Add-Check 'R4-VERSION' 'mobile/version.json 正式切版状态' 'FAIL' 'version.json 缺失/不可读' $rel $logic
        return
    }
    try { $j = $txt | ConvertFrom-Json } catch {
        Add-Check 'R4-VERSION' 'mobile/version.json 正式切版状态' 'FAIL' ('JSON 解析失败: ' + $_.Exception.Message) $rel $logic
        return
    }
    $stage = [string](Get-Prop $j 'stage')
    $pub = Get-Prop $j 'publicRelease'
    if ($stage -eq 'stable' -and $pub -eq $true) {
        Add-Check 'R4-VERSION' 'mobile/version.json 正式切版状态' 'PASS' 'stage=stable；publicRelease=true' ($rel + '#/stage,/publicRelease') $logic
    } elseif ($stage -eq 'beta' -and $pub -eq $false) {
        Add-Check 'R4-VERSION' 'mobile/version.json 正式切版状态' 'WAIT' '待切：stage=beta；publicRelease=false（正式切版前预期）' ($rel + '#/stage,/publicRelease') $logic
    } else {
        Add-Check 'R4-VERSION' 'mobile/version.json 正式切版状态' 'FAIL' ("状态不一致/未知: stage=$stage；publicRelease=$pub") ($rel + '#/stage,/publicRelease') $logic
    }
}

function Check-CI {
    param([string]$RepoRoot)
    $logic = '无 run-mobile-ci 日志 => WAIT；最新日志最后 RESULT=FAIL => FAIL；最后 RESULT=PASS 且 fail=0 => PASS'
    $logs = New-Object System.Collections.ArrayList
    foreach ($base in @((Join-Path $RepoRoot 'build\ci'), (Join-Path $RepoRoot 'mobile\android\build'))) {
        if (Test-Path -LiteralPath $base) {
            foreach ($f in @(Get-ChildItem -LiteralPath $base -Recurse -Filter 'ci.log' -File -ErrorAction SilentlyContinue)) {
                [void]$logs.Add($f)
            }
        }
    }
    $sorted = @($logs | Sort-Object LastWriteTime -Descending)
    $chosen = $null
    $chosenText = $null
    foreach ($f in $sorted) {
        $txt = Get-Text $f.FullName
        if ($null -ne $txt -and $txt -match '===== XDownload Mobile CI =====') { $chosen = $f; $chosenText = $txt; break }
    }
    if ($null -eq $chosen) {
        Add-Check 'R4-CI' 'run-mobile-ci 最新日志存在且最后 PASS' 'WAIT' '未找到 run-mobile-ci 的 ci.log' 'build/ci/*/ci.log；mobile/android/build/*/ci-full/ci.log' $logic
        return
    }
    $rel = Get-RelPath $RepoRoot $chosen.FullName
    $lines = @($chosenText -split "\r?\n")
    $resultIndex = -1
    $resultStatus = ''
    $resultRest = ''
    for ($i = $lines.Count - 1; $i -ge 0; $i--) {
        $m = [regex]::Match($lines[$i], '^RESULT:\s*(PASS|FAIL)\b(.*)$')
        if ($m.Success) { $resultIndex = $i; $resultStatus = $m.Groups[1].Value; $resultRest = $m.Groups[2].Value.Trim(); break }
    }
    $mtime = $chosen.LastWriteTime.ToString('yyyy-MM-ddTHH:mm:ss')
    if ($resultIndex -lt 0) {
        Add-Check 'R4-CI' 'run-mobile-ci 最新日志存在且最后 PASS' 'WAIT' ("最新日志无 RESULT 行（可能未完成）：{0} mtime={1}" -f $rel, $mtime) $rel $logic
        return
    }
    $kv = @{}
    foreach ($mm in [regex]::Matches($resultRest, '([A-Za-z]+)=([^\s]+)')) { $kv[$mm.Groups[1].Value] = $mm.Groups[2].Value }
    $fail = 0
    if ($kv.ContainsKey('fail')) { [void][int]::TryParse($kv['fail'], [ref]$fail) }
    $detail = "mtime=$mtime；last=RESULT: $resultStatus $resultRest"
    if ($resultStatus -eq 'PASS' -and $fail -eq 0) {
        Add-Check 'R4-CI' 'run-mobile-ci 最新日志存在且最后 PASS' 'PASS' $detail ($rel + ':' + ($resultIndex + 1)) $logic
    } else {
        Add-Check 'R4-CI' 'run-mobile-ci 最新日志存在且最后 PASS' 'FAIL' $detail ($rel + ':' + ($resultIndex + 1)) $logic
    }
}

function Check-Dist {
    param([string]$RepoRoot)
    $expected = @(
        'dist/v2.0.0/XDownload-2.0.0-portable.exe',
        'dist/v2.0.0/XDownload-2.0.0-portable.exe.sig',
        'dist/v2.0.0/latest.json',
        'dist/v2.0.0/SHA256SUMS.txt',
        'dist/mobile/v2.0.0/XDownload-2.0.0-android-arm64.apk',
        'dist/mobile/v2.0.0/XDownload-2.0.0-harmony.hap',
        'dist/mobile/v2.0.0/xdownload-legacy-export-sample-2.0.0.json',
        'dist/mobile/v2.0.0/MOBILE-ARTIFACTS.md',
        'dist/mobile/v2.0.0/SHA256SUMS.txt'
    )
    $missing = New-Object System.Collections.ArrayList
    foreach ($rel in $expected) {
        if (-not (Test-Path -LiteralPath (Join-Path $RepoRoot $rel))) { [void]$missing.Add($rel) }
    }
    $logic = 'release-evidence 所需 dist/ 产物全部在位 => PASS；任一缺失 => WAIT'
    $present = $expected.Count - $missing.Count
    if ($missing.Count -eq 0) {
        Add-Check 'R4-DIST' 'release-evidence 所需 dist/ 产物存在' 'PASS' ("{0}/{1} 在位" -f $present, $expected.Count) 'dist/v2.0.0；dist/mobile/v2.0.0' $logic
    } else {
        Add-Check 'R4-DIST' 'release-evidence 所需 dist/ 产物存在' 'WAIT' ("{0}/{1} 在位；缺 {2} 件：{3}" -f $present, $expected.Count, $missing.Count, ($missing -join '；')) `
            'dist/v2.0.0；dist/mobile/v2.0.0' $logic
    }
}

function Check-OtaManifest {
    param([string]$RepoRoot)
    $manifestRel = 'ota/mobile/manifest.json'
    $sigRel = 'ota/mobile/manifest.json.sig'
    $mp = Join-Path $RepoRoot $manifestRel
    $sp = Join-Path $RepoRoot $sigRel
    $logic = 'stable manifest + sig 在位且 channel=stable => PASS；缺失 => WAIT；解析失败/channel 非 stable => FAIL'
    if (-not (Test-Path -LiteralPath $mp) -or -not (Test-Path -LiteralPath $sp)) {
        Add-Check 'R4-OTA-MANIFEST' 'stable OTA manifest + sig 在位' 'WAIT' 'stable manifest/.sig 未生成（当前仅 beta manifest）' ($manifestRel + '；' + $sigRel) $logic
        return
    }
    $sigLen = (Get-Item -LiteralPath $sp).Length
    if ($sigLen -le 0) {
        Add-Check 'R4-OTA-MANIFEST' 'stable OTA manifest + sig 在位' 'FAIL' 'manifest.json.sig 为空' $sigRel $logic
        return
    }
    $txt = Get-Text $mp
    try { $j = $txt | ConvertFrom-Json } catch {
        Add-Check 'R4-OTA-MANIFEST' 'stable OTA manifest + sig 在位' 'FAIL' ('manifest.json 解析失败: ' + $_.Exception.Message) $manifestRel $logic
        return
    }
    $channel = [string](Get-Prop $j 'channel')
    if ($channel -eq 'stable') {
        Add-Check 'R4-OTA-MANIFEST' 'stable OTA manifest + sig 在位' 'PASS' ("channel=stable；sig={0} B" -f $sigLen) ($manifestRel + '；' + $sigRel) $logic
    } else {
        Add-Check 'R4-OTA-MANIFEST' 'stable OTA manifest + sig 在位' 'FAIL' ("channel=$channel（期望 stable）") ($manifestRel + '；' + $sigRel) $logic
    }
}

function Check-Rollback {
    param([string]$RepoRoot)
    $rel = 'mobile/docs/p4/rollback-2.0.0-20261223.md'
    $logic = '回滚预案文件存在、非空且含回滚内容 => PASS；否则 FAIL'
    $txt = Get-Text (Join-Path $RepoRoot $rel)
    if ($null -eq $txt) {
        Add-Check 'R4-ROLLBACK' '2.0.0 回滚预案在位' 'FAIL' '回滚预案缺失' $rel $logic
    } elseif ($txt.Length -lt 200 -or $txt -notmatch '回滚') {
        Add-Check 'R4-ROLLBACK' '2.0.0 回滚预案在位' 'FAIL' ("内容异常/过短 length=$($txt.Length)") $rel $logic
    } else {
        Add-Check 'R4-ROLLBACK' '2.0.0 回滚预案在位' 'PASS' ("length=$($txt.Length)") $rel $logic
    }
}

function Check-Desensitize {
    param([string]$RepoRoot)
    $logic = 'scripts/check-desensitize.ps1（工作区根或仓库）或 scripts/desensitize-exe.ps1 任一在位 => PASS；均缺失 => FAIL'
    $workspaceRoot = Split-Path -Parent $RepoRoot
    $candidates = @(
        @{ Label = '工作区根 scripts/check-desensitize.ps1'; Pointer = '../scripts/check-desensitize.ps1'; Path = (Join-Path $workspaceRoot 'scripts\check-desensitize.ps1') },
        @{ Label = 'scripts/desensitize-exe.ps1'; Pointer = 'scripts/desensitize-exe.ps1'; Path = (Join-Path $RepoRoot 'scripts\desensitize-exe.ps1') },
        @{ Label = '仓库 scripts/check-desensitize.ps1'; Pointer = 'scripts/check-desensitize.ps1'; Path = (Join-Path $RepoRoot 'scripts\check-desensitize.ps1') }
    )
    foreach ($c in $candidates) {
        if (Test-Path -LiteralPath $c.Path) {
            $len = (Get-Item -LiteralPath $c.Path).Length
            Add-Check 'R4-DESENSITIZE' '脱敏政策门禁脚本在位' 'PASS' ("命中={0}；length={1} B" -f $c.Label, $len) $c.Pointer $logic
            return
        }
    }
    Add-Check 'R4-DESENSITIZE' '脱敏政策门禁脚本在位' 'FAIL' '两路径均缺失（工作区根/仓库 scripts/check-desensitize.ps1 与 scripts/desensitize-exe.ps1）' `
        '../scripts/check-desensitize.ps1；scripts/desensitize-exe.ps1' $logic
}

function Check-Approval {
    param([string]$RepoRoot)
    $logic = '发现 APPROVED/批准=YES => PASS；发现 REJECTED/批准=NO => FAIL；无批准记录 => WAIT'
    $candidates = @('mobile/docs/p4/release-approval-2.0.0.md', 'docs/release/release-approval-2.0.0.md')
    $found = $null
    $foundRel = ''
    $text = $null
    foreach ($rel in $candidates) {
        $p = Join-Path $RepoRoot $rel
        if (Test-Path -LiteralPath $p) { $found = $p; $foundRel = $rel; $text = Get-Text $p; break }
    }
    if ($null -eq $found) {
        Add-Check 'R5-APPROVAL' 'LEAD/LB 发布批准证据' 'WAIT' '未找到发布批准记录（expected mobile/docs/p4/release-approval-2.0.0.md）' ($candidates -join '；') $logic
        return
    }
    $hasNo = ($null -ne $text) -and ($text -match 'REJECTED|批准=NO|驳回')
    $hasYes = ($null -ne $text) -and ($text -match 'APPROVED|批准=YES|批准发布[:：]\s*通过')
    if ($hasNo) {
        Add-Check 'R5-APPROVAL' 'LEAD/LB 发布批准证据' 'FAIL' '批准记录为拒绝/驳回' $foundRel $logic
    } elseif ($hasYes) {
        Add-Check 'R5-APPROVAL' 'LEAD/LB 发布批准证据' 'PASS' '发现批准标记' $foundRel $logic
    } else {
        Add-Check 'R5-APPROVAL' 'LEAD/LB 发布批准证据' 'WAIT' '批准记录存在但未见 APPROVED/批准=YES 标记' $foundRel $logic
    }
}

function Invoke-Preflight {
    param([string]$RepoRoot, [datetime]$AsOfTime)
    $script:Results = New-Object System.Collections.ArrayList
    $betaStart = Check-R1 -RepoRoot $RepoRoot -Now $AsOfTime
    Check-R2 -RepoRoot $RepoRoot -Now $AsOfTime -BetaStart $betaStart
    Check-R3 -RepoRoot $RepoRoot
    Check-Trust -RepoRoot $RepoRoot
    Check-Version -RepoRoot $RepoRoot
    Check-CI -RepoRoot $RepoRoot
    Check-Dist -RepoRoot $RepoRoot
    Check-OtaManifest -RepoRoot $RepoRoot
    Check-Rollback -RepoRoot $RepoRoot
    Check-Desensitize -RepoRoot $RepoRoot
    Check-Approval -RepoRoot $RepoRoot
    return @($script:Results.ToArray())
}

function Write-Report {
    param([object[]]$Results, [string]$RepoRoot, [datetime]$AsOfTime)
    $pass = @($Results | Where-Object { $_.Status -eq 'PASS' }).Count
    $wait = @($Results | Where-Object { $_.Status -eq 'WAIT' }).Count
    $fail = @($Results | Where-Object { $_.Status -eq 'FAIL' }).Count
    Write-Output '# XDownload 2.0.0 Release Preflight (read-only dry-run)'
    Write-Output ("ASOF={0}" -f $AsOfTime.ToString('yyyy-MM-ddTHH:mm:sszzz'))
    Write-Output ("ROOT={0}" -f $RepoRoot)
    Write-Output ''
    foreach ($r in $Results) {
        Write-Output ("{0,-8} [{1}] {2}" -f $r.Id, $r.Status, $r.Criterion)
        Write-Output ("  detail  : {0}" -f $r.Detail)
        Write-Output ("  evidence: {0}" -f $r.Evidence)
        Write-Output ("  logic   : {0}" -f $r.Logic)
    }
    Write-Output ''
    Write-Output ("SUMMARY: PASS={0} WAIT={1} FAIL={2} TOTAL={3}" -f $pass, $wait, $fail, $Results.Count)
    $gate = if ($wait -eq 0 -and $fail -eq 0) { 'READY' } else { 'NOT_READY' }
    Write-Output ("GATE={0}" -f $gate)
}

function Write-Fixture {
    param([string]$RepoRoot)
    $asof = [datetime]::Parse('2026-12-23 10:00:00', [Globalization.CultureInfo]::InvariantCulture, [Globalization.DateTimeStyles]::AssumeLocal)

    # beta 发布记录（不同场景由调用方覆盖）
    $betaDoc = @"
# beta release fixture
线上回读五要素（2026-12-08 10:00 实测）
"@
    Write-Utf8NoBom (Join-Path $RepoRoot 'docs\release\beta-2.0.0-20261222.md') $betaDoc
    Write-Utf8NoBom (Join-Path $RepoRoot 'mobile\docs\p2\beta-obs\INDEX.md') "# Beta obs`n"
    Write-Utf8NoBom (Join-Path $RepoRoot 'mobile\docs\p2\beta-obs\device-days.json') '{"total":31}'
    for ($i = 1; $i -le 7; $i++) {
        $rec = @"
# O$i record
| 日期 | 用户/环境 | 现象/日志 | 判定（过/P1/复现中） | 处置 |
|---|---|---|---|---|
| 2026-12-22 | CH-A API31 | none | 过 | archived |
"@
        Write-Utf8NoBom (Join-Path $RepoRoot "mobile\docs\p2\beta-obs\O$i\O$i-record.md") $rec
    }
    Write-Utf8NoBom (Join-Path $RepoRoot 'mobile\docs\p4\leftovers-20261222.md') "# leftovers`nannounce/tracker/retry 真机复验=PASS`n"
    Write-Utf8NoBom (Join-Path $RepoRoot 'mobile\docs\p4\e2e7-ch-b-20261223\confirm.md') "E2E7=PASS`nP3=PASS`n"
    Write-Utf8NoBom (Join-Path $RepoRoot 'mobile\docs\p4\rollback-2.0.0-20261223.md') ("# Rollback`n\n" + ('回滚预案内容 ' * 80))

    $alpha = ('a' * 64); $beta = ('b' * 64); $gamma = ('c' * 64); $delta = ('d' * 64)
    $trust = [ordered]@{
        schemaVersion = 1
        channels = [ordered]@{
            stable = [ordered]@{
                android = [ordered]@{ status = 'pinned'; certSha256 = $alpha; certType = 'release'; debugOnly = $false }
                harmony = [ordered]@{ status = 'pinned'; certSha256 = $gamma; certType = 'release'; debugOnly = $false }
            }
            beta = [ordered]@{
                android = [ordered]@{ status = 'pinned'; certSha256 = $beta; certType = 'debug'; debugOnly = $true }
                harmony = [ordered]@{ status = 'pinned'; certSha256 = $delta; certType = 'development'; debugOnly = $true }
            }
        }
    }
    Write-Utf8NoBom (Join-Path $RepoRoot 'ota\mobile\trust.json') ($trust | ConvertTo-Json -Depth 8)
    Write-Utf8NoBom (Join-Path $RepoRoot 'ota\mobile\manifest.json') '{"channel":"stable","version":"2.0.0"}'
    Write-Utf8NoBom (Join-Path $RepoRoot 'ota\mobile\manifest.json.sig') 'sig-fixture'

    $version = [ordered]@{ schemaVersion = 1; stage = 'stable'; publicRelease = $true }
    Write-Utf8NoBom (Join-Path $RepoRoot 'mobile\version.json') ($version | ConvertTo-Json -Depth 5)

    $ci = @"
===== XDownload Mobile CI =====
STARTED: 2026-12-23 00:00:00 +08:00
RESULT: PASS run=22 pass=22 fail=0 skip=0 notrun=0 elapsed=1s
"@
    Write-Utf8NoBom (Join-Path $RepoRoot 'build\ci\fixture\ci.log') $ci

    foreach ($rel in @(
        'dist/v2.0.0/XDownload-2.0.0-portable.exe',
        'dist/v2.0.0/XDownload-2.0.0-portable.exe.sig',
        'dist/v2.0.0/latest.json',
        'dist/v2.0.0/SHA256SUMS.txt',
        'dist/mobile/v2.0.0/XDownload-2.0.0-android-arm64.apk',
        'dist/mobile/v2.0.0/XDownload-2.0.0-harmony.hap',
        'dist/mobile/v2.0.0/xdownload-legacy-export-sample-2.0.0.json',
        'dist/mobile/v2.0.0/MOBILE-ARTIFACTS.md',
        'dist/mobile/v2.0.0/SHA256SUMS.txt'
    )) { Write-Utf8NoBom (Join-Path $RepoRoot $rel) 'fixture' }

    Write-Utf8NoBom (Join-Path $RepoRoot 'scripts\desensitize-exe.ps1') '# fixture gate'
    Write-Utf8NoBom (Join-Path $RepoRoot 'mobile\docs\p4\release-approval-2.0.0.md') 'APPROVED'
    return $asof
}

function Invoke-SelfTest {
    $tmp = Join-Path ([IO.Path]::GetTempPath()) ('xd-preflight-selftest-' + [guid]::NewGuid().ToString('N'))
    $ok = $true
    Write-Output '## release-preflight-2.0.0.ps1 SelfTest'
    try {
        New-Item -ItemType Directory -Path $tmp -Force | Out-Null

        # ---- PASS fixture
        $passRoot = Join-Path $tmp 'pass'
        $asof = Write-Fixture $passRoot
        $r = Invoke-Preflight $passRoot $asof
        $pc = @($r | Where-Object { $_.Status -eq 'PASS' }).Count
        $wc = @($r | Where-Object { $_.Status -eq 'WAIT' }).Count
        $fc = @($r | Where-Object { $_.Status -eq 'FAIL' }).Count
        Write-Output ("- fixture-pass: PASS={0} WAIT={1} FAIL={2} TOTAL={3}" -f $pc, $wc, $fc, $r.Count)
        if ($r.Count -ne 13 -or $wc -ne 0 -or $fc -ne 0 -or $pc -ne 13) {
            $ok = $false; Write-Output '- ASSERT FAIL: PASS fixture 未全绿'
        } else { Write-Output '- ASSERT OK: PASS fixture 全绿（13/13）' }

        # ---- WAIT fixture
        $waitRoot = Join-Path $tmp 'wait'
        $asof2 = Write-Fixture $waitRoot
        Write-Utf8NoBom (Join-Path $waitRoot 'docs\release\beta-2.0.0-20261222.md') "线上回读五要素（2026-12-22 10:00 实测）`n"
        Remove-Item -LiteralPath (Join-Path $waitRoot 'mobile\docs\p2\beta-obs\device-days.json') -Force
        for ($i = 1; $i -le 7; $i++) {
            Write-Utf8NoBom (Join-Path $waitRoot "mobile\docs\p2\beta-obs\O$i\O$i-record.md") "# O$i`n| 日期 | 环境 | 现象 | 判定 | 处置 |`n|---|---|---|---|---|`n"
        }
        Write-Utf8NoBom (Join-Path $waitRoot 'mobile\docs\p4\leftovers-20261222.md') "真机 announce 实测 **NOT_RUN**`n"
        Write-Utf8NoBom (Join-Path $waitRoot 'mobile\docs\p4\e2e7-ch-b-20261223\confirm.md') "E2E7=PASS`nP3=PARTIAL`n"
        $trustWait = [ordered]@{
            schemaVersion = 1
            channels = [ordered]@{
                stable = [ordered]@{
                    android = [ordered]@{ status = 'pinned'; certSha256 = ('a' * 64); certType = 'release'; debugOnly = $false }
                    harmony = [ordered]@{ status = 'pending-release-cert'; certSha256 = $null; certType = 'release'; debugOnly = $false }
                }
                beta = [ordered]@{
                    android = [ordered]@{ status = 'pinned'; certSha256 = ('b' * 64); certType = 'debug'; debugOnly = $true }
                    harmony = [ordered]@{ status = 'pending-development-cert'; certSha256 = $null; certType = 'development'; debugOnly = $true }
                }
            }
        }
        Write-Utf8NoBom (Join-Path $waitRoot 'ota\mobile\trust.json') ($trustWait | ConvertTo-Json -Depth 8)
        Write-Utf8NoBom (Join-Path $waitRoot 'mobile\version.json') '{"stage":"beta","publicRelease":false}'
        Remove-Item -LiteralPath (Join-Path $waitRoot 'build\ci') -Recurse -Force
        Remove-Item -LiteralPath (Join-Path $waitRoot 'dist') -Recurse -Force
        Remove-Item -LiteralPath (Join-Path $waitRoot 'ota\mobile\manifest.json') -Force
        Remove-Item -LiteralPath (Join-Path $waitRoot 'ota\mobile\manifest.json.sig') -Force
        Remove-Item -LiteralPath (Join-Path $waitRoot 'mobile\docs\p4\release-approval-2.0.0.md') -Force
        $rw = Invoke-Preflight $waitRoot $asof2
        $pc2 = @($rw | Where-Object { $_.Status -eq 'PASS' }).Count
        $wc2 = @($rw | Where-Object { $_.Status -eq 'WAIT' }).Count
        $fc2 = @($rw | Where-Object { $_.Status -eq 'FAIL' }).Count
        Write-Output ("- fixture-wait: PASS={0} WAIT={1} FAIL={2} TOTAL={3}" -f $pc2, $wc2, $fc2, $rw.Count)
        if ($wc2 -lt 1 -or $fc2 -ne 0 -or $wc2 -le $pc2) {
            $ok = $false; Write-Output '- ASSERT FAIL: WAIT fixture 未呈 WAIT 为主或出现 FAIL'
        } else { Write-Output '- ASSERT OK: WAIT fixture WAIT 为主且 FAIL=0' }

        # ---- FAIL fixture
        $failRoot = Join-Path $tmp 'fail'
        $asof3 = Write-Fixture $failRoot
        Write-Utf8NoBom (Join-Path $failRoot 'mobile\docs\p2\beta-obs\O1\O1-record.md') "| 日期 | 环境 | 现象 | 判定 | 处置 |`n|---|---|---|---|---|`n| 2026-12-22 | CH-A | issue | 复现中 | open |`n"
        $trustFail = [ordered]@{
            schemaVersion = 1
            channels = [ordered]@{
                stable = [ordered]@{
                    android = [ordered]@{ status = 'pinned'; certSha256 = ('a' * 64); certType = 'debug'; debugOnly = $true }
                    harmony = [ordered]@{ status = 'pending-release-cert'; certSha256 = $null; certType = 'release'; debugOnly = $false }
                }
                beta = [ordered]@{
                    android = [ordered]@{ status = 'pinned'; certSha256 = ('a' * 64); certType = 'debug'; debugOnly = $true }
                    harmony = [ordered]@{ status = 'pending-development-cert'; certSha256 = $null; certType = 'development'; debugOnly = $true }
                }
            }
        }
        Write-Utf8NoBom (Join-Path $failRoot 'ota\mobile\trust.json') ($trustFail | ConvertTo-Json -Depth 8)
        Write-Utf8NoBom (Join-Path $failRoot 'mobile\version.json') '{"stage":"stable","publicRelease":false}'
        Write-Utf8NoBom (Join-Path $failRoot 'build\ci\fixture\ci.log') "===== XDownload Mobile CI =====`nRESULT: FAIL run=22 pass=21 fail=1 skip=0 notrun=0`n"
        Write-Utf8NoBom (Join-Path $failRoot 'ota\mobile\manifest.json') '{"channel":"beta"}'
        Remove-Item -LiteralPath (Join-Path $failRoot 'mobile\docs\p4\rollback-2.0.0-20261223.md') -Force
        Remove-Item -LiteralPath (Join-Path $failRoot 'scripts\desensitize-exe.ps1') -Force
        Write-Utf8NoBom (Join-Path $failRoot 'mobile\docs\p4\release-approval-2.0.0.md') 'REJECTED'
        $rf = Invoke-Preflight $failRoot $asof3
        $pc3 = @($rf | Where-Object { $_.Status -eq 'PASS' }).Count
        $wc3 = @($rf | Where-Object { $_.Status -eq 'WAIT' }).Count
        $fc3 = @($rf | Where-Object { $_.Status -eq 'FAIL' }).Count
        Write-Output ("- fixture-fail: PASS={0} WAIT={1} FAIL={2} TOTAL={3}" -f $pc3, $wc3, $fc3, $rf.Count)
        if ($fc3 -lt 1 -or $pc3 -lt 1 -or $wc3 -lt 1) {
            $ok = $false; Write-Output '- ASSERT FAIL: FAIL fixture 未覆盖三态或未产生 FAIL'
        } else { Write-Output '- ASSERT OK: FAIL fixture 产生 FAIL 且三态均出现' }

        # 输出格式/计数一致性
        $report = @(Write-Report -Results $r -RepoRoot $passRoot -AsOfTime $asof)
        if (-not ($report -match '^SUMMARY: PASS=13 WAIT=0 FAIL=0 TOTAL=13$')) {
            $ok = $false; Write-Output '- ASSERT FAIL: 报告 SUMMARY 行与计数不一致'
        } else { Write-Output '- ASSERT OK: 报告 SUMMARY 行与计数一致' }
    } catch {
        $ok = $false
        Write-Output ('- 自测异常: ' + $_.Exception.Message)
    } finally {
        if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue }
        if (Test-Path -LiteralPath $tmp) { $ok = $false; Write-Output ('- 清理失败，残留: ' + $tmp) } else { Write-Output '- 清理: 临时夹具已删除，无残留' }
    }
    if ($ok) { Write-Output 'SELFTEST=OK'; exit 0 }
    Write-Output 'SELFTEST=FAIL'; exit 1
}

if ($SelfTest) { Invoke-SelfTest }

$repoRoot = if ([string]::IsNullOrWhiteSpace($Root)) {
    (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '..')).Path
} else {
    (Resolve-Path -LiteralPath $Root).Path
}
$asOfTime = if ([string]::IsNullOrWhiteSpace($AsOf)) {
    Get-Date
} else {
    [datetime]::Parse($AsOf, [Globalization.CultureInfo]::InvariantCulture, [Globalization.DateTimeStyles]::AssumeLocal)
}

$results = Invoke-Preflight -RepoRoot $repoRoot -AsOfTime $asOfTime
Write-Report -Results $results -RepoRoot $repoRoot -AsOfTime $asOfTime
exit 0
