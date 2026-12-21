<#
.SYNOPSIS
  XDownload Mobile CI (host only: no device, no adb/hdc, no Gradle build).

.DESCRIPTION
  Runs the P2/W-08 host pipeline in a fixed order and stops at the first failure:
    contract-check -> codegen --check -> fixture selftest -> mock runner -> unknown-event selftest
    -> real Go adapter selftest -> real Go adapter p1-chain-real positive/negative
    -> real Go adapter p4-*.cases.json (HLS/checksum/limit/429/stall/redirect/refs)
    -> check-i18n -> check-version -> check-i18n -SelfTest -> check-version -SelfTest
    -> cha-s01 / cha-d06 / cha-saf-ops / cha-pre-review -SelfTest
    -> ota-trust-gate (OTA selftest --log + default trust.json stable/android release pin check)
    -> i18n-lint -> tokens-check -> i18n-lint -SelfTest -> tokens-check -SelfTest
  Total: 22 steps (the original 16 steps keep their order; p4-adapter-cases added by the P4 CI work; w13-v2-cases added by the W-13 schema v2 S4 work;
  4 P2 design-source steps appended at the end).
  Every step has a timeout; on timeout the process tree is terminated. fixture-server
  processes newly started during a step are detected, killed and reported as a step failure.
  Runner JSON results are archived in OutDir; the combined transcript goes to LogFile.

.PARAMETER SkipGo
  Skip all real Go adapter steps (Go toolchain not required then).

.PARAMETER Fast
  Skip the real Go adapter steps and the four large cha-* -SelfTest steps.

.PARAMETER OutDir
  Artifact directory (default: build/ci/<timestamp> relative to repo root).

.PARAMETER LogFile
  Combined transcript file (default: <OutDir>/ci.log).

.PARAMETER StepTimeoutSec
  Default per-step timeout in seconds (default 240).

.PARAMETER GoTimeoutSec
  Timeout for each Go adapter step in seconds (default 600).

.EXAMPLE
  powershell -NoProfile -ExecutionPolicy Bypass -File mobile/tools/ci/run-mobile-ci.ps1

.EXAMPLE
  powershell -NoProfile -ExecutionPolicy Bypass -File mobile/tools/ci/run-mobile-ci.ps1 -SkipGo -Fast
#>
[CmdletBinding()]
param(
    [switch]$SkipGo,
    [switch]$Fast,
    [string]$OutDir = '',
    [string]$LogFile = '',
    [int]$StepTimeoutSec = 240,
    [int]$GoTimeoutSec = 600
)

$ErrorActionPreference = 'Stop'
$script:repoRoot = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '..\..\..')).Path
$script:stamp = Get-Date -Format 'yyyyMMdd-HHmmss'

if (-not $OutDir) {
    $OutDir = Join-Path $script:repoRoot ('build\ci\' + $script:stamp)
} elseif (-not [System.IO.Path]::IsPathRooted($OutDir)) {
    $OutDir = Join-Path $script:repoRoot $OutDir
}
if (-not (Test-Path -LiteralPath $OutDir)) {
    New-Item -ItemType Directory -Path $OutDir -Force | Out-Null
}
$OutDir = (Resolve-Path -LiteralPath $OutDir).Path

if (-not $LogFile) {
    $LogFile = Join-Path $OutDir 'ci.log'
} elseif (-not [System.IO.Path]::IsPathRooted($LogFile)) {
    $LogFile = Join-Path $script:repoRoot $LogFile
}
$logParent = Split-Path -Parent $LogFile
if ($logParent -and -not (Test-Path -LiteralPath $logParent)) {
    New-Item -ItemType Directory -Path $logParent -Force | Out-Null
}

$script:logLines = New-Object System.Collections.Generic.List[string]
$script:results = New-Object System.Collections.Generic.List[object]

function Add-Log {
    param([string]$Text)
    $script:logLines.Add($Text)
    Write-Host $Text
}

function Save-Log {
    $enc = New-Object System.Text.UTF8Encoding($false)
    [System.IO.File]::WriteAllLines($LogFile, $script:logLines, $enc)
}

function ConvertTo-ArgString {
    param([string[]]$Argv)
    $parts = New-Object System.Collections.Generic.List[string]
    foreach ($a in $Argv) {
        if ($a -match '[\s"]') {
            $parts.Add('"' + ($a -replace '"', '\"') + '"')
        } else {
            $parts.Add($a)
        }
    }
    return ($parts -join ' ')
}

function Read-TextFile {
    param([string]$Path)
    if (-not (Test-Path -LiteralPath $Path)) { return '' }
    $bytes = [System.IO.File]::ReadAllBytes($Path)
    if ($bytes.Length -eq 0) { return '' }
    try {
        $strict = New-Object System.Text.UTF8Encoding($false, $true)
        $text = $strict.GetString($bytes)
    } catch {
        $text = [System.Text.Encoding]::Default.GetString($bytes)
    }
    return $text.TrimStart([char]0xFEFF)
}

function Get-FixturePids {
    $found = New-Object System.Collections.Generic.List[int]
    try {
        $procs = Get-CimInstance Win32_Process -Filter "Name='node.exe'" -ErrorAction SilentlyContinue
        foreach ($p in $procs) {
            $cl = [string]$p.CommandLine
            if ($cl -match 'fixture-server[\\/]server\.mjs') {
                $found.Add([int]$p.ProcessId)
            }
        }
    } catch {
        # process enumeration is best effort
    }
    return @($found.ToArray())
}

function Stop-FixtureLeftovers {
    param([int[]]$Before, [string]$StepName)
    $killed = New-Object System.Collections.Generic.List[int]
    Start-Sleep -Milliseconds 600
    $after = @(Get-FixturePids)
    $new = @($after | Where-Object { $Before -notcontains $_ })
    if ($new.Count -eq 0) { return @() }
    Start-Sleep -Milliseconds 2000
    $after2 = @(Get-FixturePids)
    $new = @($after2 | Where-Object { $Before -notcontains $_ -and $new -contains $_ })
    foreach ($fp in $new) {
        try {
            & taskkill.exe /PID $fp /T /F 2>&1 | Out-Null
            $killed.Add([int]$fp)
        } catch {
            # recorded below even when taskkill reports an error
            $killed.Add([int]$fp)
        }
    }
    if ($killed.Count -gt 0) {
        Add-Log ("  LEFTOVER fixture-server pid(s) after step " + $StepName + ": " + ($killed -join ',') + " (killed)")
    }
    return @($killed.ToArray())
}

function Invoke-CiStep {
    param([hashtable]$Step)

    $name = [string]$Step.Name
    $argString = ConvertTo-ArgString -Argv ([string[]]$Step.Args)
    $displayExe = $Step.DisplayExe
    $display = $displayExe + ' ' + $argString
    $timeoutSec = [int]$Step.TimeoutSec
    $stepOut = Join-Path $OutDir ('step-' + $name + '.out.log')
    $stepErr = Join-Path $OutDir ('step-' + $name + '.err.log')
    $checkFixture = [bool]$Step.CheckFixture
    $beforeFixture = @()
    if ($checkFixture) { $beforeFixture = @(Get-FixturePids) }

    Add-Log ''
    Add-Log ('===== STEP ' + $name + ' =====')
    Add-Log ('CMD: ' + $display)
    Add-Log ('TIMEOUT: ' + $timeoutSec + 's')

    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    $code = $null
    $timedOut = $false
    $launchError = $null

    try {
        $p = Start-Process -FilePath ([string]$Step.Exe) -ArgumentList $argString -WorkingDirectory $script:repoRoot `
            -RedirectStandardOutput $stepOut -RedirectStandardError $stepErr -NoNewWindow -PassThru
        $null = $p.Handle
        $finished = $p.WaitForExit($timeoutSec * 1000)
        if ($finished) {
            $p.WaitForExit()
            $code = [int]$p.ExitCode
        } else {
            $timedOut = $true
            try { & taskkill.exe /PID $p.Id /T /F 2>&1 | Out-Null } catch { }
            try { if (-not $p.HasExited) { $p.Kill() } } catch { }
            try { $null = $p.WaitForExit(5000) } catch { }
            $code = 'TIMEOUT'
        }
    } catch {
        $launchError = $_.Exception.Message
        $code = 'LAUNCH_ERROR'
    }
    $sw.Stop()

    $leftover = @()
    if ($checkFixture) {
        try { $leftover = @(Stop-FixtureLeftovers -Before $beforeFixture -StepName $name) } catch { }
    }

    $outText = Read-TextFile -Path $stepOut
    $errText = Read-TextFile -Path $stepErr
    if ($outText) {
        Add-Log '--- stdout ---'
        foreach ($line in ($outText -split "`r?`n")) { Add-Log ('  ' + $line) }
    }
    if ($errText) {
        Add-Log '--- stderr ---'
        foreach ($line in ($errText -split "`r?`n")) { Add-Log ('  ' + $line) }
    }

    $ok = ($code -is [int]) -and ($code -eq 0)
    if ($leftover.Count -gt 0) { $ok = $false }
    if ($launchError) { $ok = $false }

    $elapsed = [math]::Round($sw.Elapsed.TotalSeconds, 1)
    $status = if ($ok) { 'PASS' } else { 'FAIL' }
    $detail = 'exit=' + [string]$code + ' elapsed=' + [string]$elapsed + 's'
    if ($timedOut) { $detail += ' timeout=true' }
    if ($launchError) { $detail += ' launchError=' + $launchError }
    if ($leftover.Count -gt 0) { $detail += ' fixtureLeftover=' + ($leftover -join ',') }
    Add-Log ('RESULT: ' + $status + ' ' + $name + ' ' + $detail)

    $script:results.Add([pscustomobject]@{
        name = $name
        status = $status
        exit = $code
        elapsedSec = $elapsed
        command = $display
        detail = $detail
    })
    return $ok
}

$nodeExe = 'node.exe'
$psExe = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
if (-not (Test-Path -LiteralPath $psExe)) { $psExe = 'powershell.exe' }
$mockJson = Join-Path $OutDir 'mock-runner.json'

$stepDefs = @(
    @{ Name = 'contract-check';            Exe = $nodeExe; DisplayExe = 'node';       Args = @('mobile/tools/contract-check.mjs', '--both');                                                    TimeoutSec = $StepTimeoutSec; Skip = $false; SkipReason = '' },
    @{ Name = 'codegen-check';             Exe = $nodeExe; DisplayExe = 'node';       Args = @('mobile/tools/codegen/generate.mjs', '--check');                                                  TimeoutSec = $StepTimeoutSec; Skip = $false; SkipReason = '' },
    @{ Name = 'fixture-selftest';          Exe = $nodeExe; DisplayExe = 'node';       Args = @('mobile/tools/fixture-server/selftest.mjs');                                                      TimeoutSec = $StepTimeoutSec; Skip = $false; SkipReason = ''; CheckFixture = $true },
    @{ Name = 'runner-mock';               Exe = $nodeExe; DisplayExe = 'node';       Args = @('mobile/tools/contract-runner/runner.mjs', '--cases', 'mobile/contracts/cases/p1-chain.cases.json', '--adapter', 'mock', '--json-out', $mockJson); TimeoutSec = $StepTimeoutSec; Skip = $false; SkipReason = '' },
    @{ Name = 'unknown-event-selftest';    Exe = $nodeExe; DisplayExe = 'node';       Args = @('mobile/tools/contract-runner/unknown-event.selftest.mjs');                                       TimeoutSec = $StepTimeoutSec; Skip = $false; SkipReason = '' },
    @{ Name = 'real-adapter-selftest';     Exe = $nodeExe; DisplayExe = 'node';       Args = @('mobile/tools/contract-runner/adapters/xdengine-adapter.selftest.mjs');                          TimeoutSec = $GoTimeoutSec;   Skip = ($SkipGo -or $Fast); SkipReason = 'SkipGo/Fast'; CheckFixture = $true },
    @{ Name = 'real-adapter-cases';        Exe = $nodeExe; DisplayExe = 'node';       Args = @('mobile/tools/ci/adapter-regression.mjs', '--out-dir', $OutDir);                                 TimeoutSec = $GoTimeoutSec;   Skip = ($SkipGo -or $Fast); SkipReason = 'SkipGo/Fast'; CheckFixture = $true },
    @{ Name = 'p4-adapter-cases';          Exe = $nodeExe; DisplayExe = 'node';       Args = @('mobile/tools/ci/p4-regression.mjs', '--out-dir', $OutDir);                                      TimeoutSec = $GoTimeoutSec;   Skip = ($SkipGo -or $Fast); SkipReason = 'SkipGo/Fast'; CheckFixture = $true },
@{ Name = 'w13-v2-cases';              Exe = $nodeExe; DisplayExe = 'node';       Args = @('mobile/tools/ci/w13-v2-regression.mjs', '--out-dir', $OutDir);                                  TimeoutSec = $GoTimeoutSec;   Skip = ($SkipGo -or $Fast); SkipReason = 'SkipGo/Fast'; CheckFixture = $true },
    @{ Name = 'check-i18n';                Exe = $psExe;   DisplayExe = 'powershell'; Args = @('-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', 'mobile/android/scripts/check-i18n.ps1');                     TimeoutSec = $StepTimeoutSec; Skip = $false; SkipReason = '' },
    @{ Name = 'check-version';             Exe = $psExe;   DisplayExe = 'powershell'; Args = @('-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', 'mobile/android/scripts/check-version.ps1');                  TimeoutSec = $StepTimeoutSec; Skip = $false; SkipReason = '' },
    @{ Name = 'check-i18n-selftest';       Exe = $psExe;   DisplayExe = 'powershell'; Args = @('-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', 'mobile/android/scripts/check-i18n.ps1', '-SelfTest');          TimeoutSec = $StepTimeoutSec; Skip = $false; SkipReason = '' },
    @{ Name = 'check-version-selftest';    Exe = $psExe;   DisplayExe = 'powershell'; Args = @('-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', 'mobile/android/scripts/check-version.ps1', '-SelfTest');       TimeoutSec = $StepTimeoutSec; Skip = $false; SkipReason = '' },
    @{ Name = 'cha-s01-selftest';          Exe = $psExe;   DisplayExe = 'powershell'; Args = @('-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', 'mobile/android/scripts/cha-s01-nolisten-test.ps1', '-SelfTest');   TimeoutSec = $StepTimeoutSec; Skip = $Fast; SkipReason = 'Fast' },
    @{ Name = 'cha-d06-selftest';          Exe = $psExe;   DisplayExe = 'powershell'; Args = @('-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', 'mobile/android/scripts/cha-d06-test.ps1', '-SelfTest');         TimeoutSec = $StepTimeoutSec; Skip = $Fast; SkipReason = 'Fast' },
    @{ Name = 'cha-saf-ops-selftest';      Exe = $psExe;   DisplayExe = 'powershell'; Args = @('-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', 'mobile/android/scripts/cha-saf-ops-test.ps1', '-SelfTest');      TimeoutSec = $StepTimeoutSec; Skip = $Fast; SkipReason = 'Fast' },
    @{ Name = 'cha-pre-review-selftest';   Exe = $psExe;   DisplayExe = 'powershell'; Args = @('-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', 'mobile/android/scripts/cha-pre-review-test.ps1', '-SelfTest');     TimeoutSec = $StepTimeoutSec; Skip = $Fast; SkipReason = 'Fast' },
    @{ Name = 'ota-trust-gate';            Exe = $psExe;   DisplayExe = 'powershell'; Args = @('-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', 'mobile/tools/ci/ota-trust-gate.ps1', '-OutDir', $OutDir); TimeoutSec = $StepTimeoutSec; Skip = $false; SkipReason = '' },
    @{ Name = 'i18n-lint';                 Exe = $nodeExe; DisplayExe = 'node';       Args = @('mobile/tools/i18n-lint.mjs');                                                                   TimeoutSec = $StepTimeoutSec; Skip = $false; SkipReason = '' },
    @{ Name = 'tokens-check';              Exe = $nodeExe; DisplayExe = 'node';       Args = @('mobile/tools/design-tokens-check.mjs');                                                         TimeoutSec = $StepTimeoutSec; Skip = $false; SkipReason = '' },
    @{ Name = 'i18n-lint-selftest';        Exe = $nodeExe; DisplayExe = 'node';       Args = @('mobile/tools/i18n-lint.mjs', '--self-test');                                                    TimeoutSec = $StepTimeoutSec; Skip = $false; SkipReason = '' },
    @{ Name = 'tokens-check-selftest';     Exe = $nodeExe; DisplayExe = 'node';       Args = @('mobile/tools/design-tokens-check.mjs', '--self-test');                                          TimeoutSec = $StepTimeoutSec; Skip = $false; SkipReason = '' }
)

$startedAt = Get-Date
Add-Log ('===== XDownload Mobile CI =====')
Add-Log ('STARTED: ' + $startedAt.ToString('yyyy-MM-dd HH:mm:ss zzz'))
Add-Log ('REPO: ' + $script:repoRoot)
Add-Log ('OUTDIR: ' + $OutDir)
Add-Log ('LOG: ' + $LogFile)
Add-Log ('FLAGS: SkipGo=' + [bool]$SkipGo + ' Fast=' + [bool]$Fast + ' StepTimeoutSec=' + $StepTimeoutSec + ' GoTimeoutSec=' + $GoTimeoutSec)
try { $nodeVer = (& node --version 2>$null | Out-String).Trim(); Add-Log ('NODE: ' + $nodeVer) } catch { Add-Log 'NODE: unavailable' }
try { $goVer = (& go version 2>$null | Out-String).Trim(); if ($goVer) { Add-Log ('GO: ' + $goVer) } else { Add-Log 'GO: unavailable' } } catch { Add-Log 'GO: unavailable' }
Add-Log ('BASELINE fixture-server pids: ' + ((@(Get-FixturePids)) -join ','))

$failedStep = ''
$notRun = New-Object System.Collections.Generic.List[string]

for ($i = 0; $i -lt $stepDefs.Count; $i++) {
    $step = $stepDefs[$i]
    if ($step.Skip) {
        $script:results.Add([pscustomobject]@{
            name = $step.Name
            status = 'SKIP'
            exit = $null
            elapsedSec = 0
            command = $step.DisplayExe + ' ' + (ConvertTo-ArgString -Argv ([string[]]$step.Args))
            detail = 'reason=' + $step.SkipReason
        })
        continue
    }
    if ($failedStep) {
        $notRun.Add($step.Name)
        $script:results.Add([pscustomobject]@{
            name = $step.Name
            status = 'NOTRUN'
            exit = $null
            elapsedSec = 0
            command = $step.DisplayExe + ' ' + (ConvertTo-ArgString -Argv ([string[]]$step.Args))
            detail = 'after failure of ' + $failedStep
        })
        continue
    }
    $ok = Invoke-CiStep -Step $step
    Save-Log
    if (-not $ok) { $failedStep = [string]$step.Name }
}

$finishedAt = Get-Date
$totalSec = [math]::Round(($finishedAt - $startedAt).TotalSeconds, 1)
$runCount = @($script:results | Where-Object { $_.status -eq 'PASS' -or $_.status -eq 'FAIL' }).Count
$passCount = @($script:results | Where-Object { $_.status -eq 'PASS' }).Count
$failCount = @($script:results | Where-Object { $_.status -eq 'FAIL' }).Count
$skipCount = @($script:results | Where-Object { $_.status -eq 'SKIP' }).Count
$notRunCount = @($script:results | Where-Object { $_.status -eq 'NOTRUN' }).Count

Add-Log ''
Add-Log '===== CI SUMMARY ====='
foreach ($r in $script:results) {
    $line = '{0,-7} {1,-26} {2}' -f $r.status, $r.name, $r.detail
    Add-Log $line
}
if ($failedStep) {
    Add-Log ('FAILED-STEP: ' + $failedStep)
}
if ($notRunCount -gt 0) {
    Add-Log ('NOTRUN: ' + ($notRun -join ','))
}
$verdict = if ($failCount -eq 0) { 'PASS' } else { 'FAIL' }
Add-Log ('RESULT: ' + $verdict + ' run=' + $runCount + ' pass=' + $passCount + ' fail=' + $failCount + ' skip=' + $skipCount + ' notrun=' + $notRunCount + ' elapsed=' + $totalSec + 's')
Add-Log ('FINISHED: ' + $finishedAt.ToString('yyyy-MM-dd HH:mm:ss zzz'))
Save-Log

$summaryPath = Join-Path $OutDir 'summary.json'
try {
    $exitCodeValue = 1
    if ($failCount -eq 0) { $exitCodeValue = 0 }
    $summary = [pscustomobject]@{
        startedAt = $startedAt.ToString('o')
        finishedAt = $finishedAt.ToString('o')
        result = $verdict
        exitCode = $exitCodeValue
        skipGo = [bool]$SkipGo
        fast = [bool]$Fast
        steps = $script:results.ToArray()
    }
    $json = $summary | ConvertTo-Json -Depth 5
    [System.IO.File]::WriteAllText($summaryPath, $json, (New-Object System.Text.UTF8Encoding($false)))
} catch {
    Add-Log ('WARN summary.json write failed: ' + $_.Exception.Message)
    Save-Log
}

if ($failCount -ne 0) { exit 1 }
exit 0
