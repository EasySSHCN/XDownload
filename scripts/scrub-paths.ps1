#Requires -Version 5.1
<#
.SYNOPSIS
  Public-artifact path scrubber (rel-1421 clean-tree lesson): rewrite local absolute paths /
  username tokens into placeholders in a caller-specified file set, then rescan and assert
  zero residue. -SelfTest proves the whole chain (incl. the FAIL branch) in a temp dir.

.DESCRIPTION
  Default replacement plans (longest pattern first):
    <X>:\Users\<User>\   ->  <LOCAL_HOME>\
    <X>:\Users\<User>    ->  <LOCAL_HOME>
    <User> (default = env XD_SCRUB_USER, override with -UserToken)  ->  <LOCAL_USER>
  Extra literal patterns via -ExtraPatterns 'a','b' (case-sensitive) -> <EXTRA_n>.

  - Text files only (UTF-8 with/without BOM; NUL bytes or >8MB -> SKIP);
  - BOM state preserved; file rewritten only when replacements happened;
  - After scrub, every file is rescanned for ALL patterns (case-insensitive where configured);
    any residue -> SCRUB=FAIL exit 1;
  - -DryRun reports without rewriting (residue is expected in dry-run mode).

.EXAMPLE
  .\scripts\scrub-paths.ps1 -Paths docs\p4\report.md,logs\run.log
  .\scripts\scrub-paths.ps1 -Paths docs -Recurse -DryRun
  .\scripts\scrub-paths.ps1 -SelfTest

.NOTES
  Build-artifact protection: this script only touches explicitly passed paths; it never
  recurses into releases/, build/, dist/ on its own initiative.
#>
[CmdletBinding()]
param(
    [string[]]$Paths = @(),
    # Local username must not be hardcoded in repo: pass -UserToken or set env XD_SCRUB_USER.
    [string]$UserToken = $(if ([string]::IsNullOrEmpty($env:XD_SCRUB_USER)) { throw 'scrub-paths: -UserToken not set and env XD_SCRUB_USER is empty (local username must stay out of the repo)' } else { $env:XD_SCRUB_USER }),
    [string[]]$ExtraPatterns = @(),
    [switch]$Recurse,
    [switch]$DryRun,
    [switch]$SelfTest
)

$ErrorActionPreference = 'Stop'
$repoRoot = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '..')).Path
$MaxFileBytes = 8MB

function Get-ReplacePlans {
    # RawRegex plans use '[A-Za-z]:' for any drive letter; Literal plans are regex-Escaped.
    $plans = @(
        @{ Pattern = $UserToken; Placeholder = '<LOCAL_USER>'; IgnoreCase = $true; Literal = $true },
        @{ Pattern = ('[A-Za-z]:\\Users\\' + $UserToken + '\\'); Placeholder = '<LOCAL_HOME>\'; IgnoreCase = $true; Literal = $false },
        @{ Pattern = ('[A-Za-z]:\\Users\\' + $UserToken); Placeholder = '<LOCAL_HOME>'; IgnoreCase = $true; Literal = $false }
    )
    $i = 0
    foreach ($p in $ExtraPatterns) {
        if ([string]::IsNullOrEmpty($p)) { continue }
        $i += 1
        $plans += @{ Pattern = $p; Placeholder = ('<EXTRA_' + $i + '>'); IgnoreCase = $false; Literal = $true }
    }
    return ($plans | Sort-Object { $_.Pattern.Length } -Descending)
}

function Get-PlanRegex {
    param([object]$Plan)
    $opt = [System.Text.RegularExpressions.RegexOptions]::None
    if ($Plan.IgnoreCase) { $opt = [System.Text.RegularExpressions.RegexOptions]::IgnoreCase }
    $src = $Plan.Pattern
    if ($Plan.Literal) { $src = [regex]::Escape($src) }
    return [regex]::new($src, $opt)
}

function Test-TextFile {
    param([byte[]]$Bytes)
    if ($Bytes.Length -eq 0) { return $true }
    if ($Bytes.Length -gt $MaxFileBytes) { return $false }
    $probe = [Math]::Min($Bytes.Length, 8192)
    for ($i = 0; $i -lt $probe; $i++) { if ($Bytes[$i] -eq 0) { return $false } }
    return $true
}

function Read-TextLoose {
    # Returns @{ Text = string-without-BOM; HadBom = bool }; non-text -> $null.
    param([string]$FilePath)
    $bytes = [System.IO.File]::ReadAllBytes($FilePath)
    if (-not (Test-TextFile $bytes)) { return $null }
    $hadBom = $bytes.Length -ge 3 -and $bytes[0] -eq 0xEF -and $bytes[1] -eq 0xBB -and $bytes[2] -eq 0xBF
    $text = [System.Text.Encoding]::UTF8.GetString($bytes)
    if ($hadBom -and $text.Length -gt 0 -and $text[0] -eq [char]0xFEFF) { $text = $text.Substring(1) }
    return @{ Text = $text; HadBom = $hadBom }
}

function Invoke-ScrubFile {
    param([string]$FilePath, [object[]]$Plans)
    $loose = Read-TextLoose -FilePath $FilePath
    if ($null -eq $loose) {
        return @{ Changed = $false; Skipped = $true; Replacements = 0; HadBom = $false }
    }
    $text = $loose.Text
    $count = 0
    foreach ($plan in $Plans) {
        $rx = Get-PlanRegex $plan
        $count += $rx.Matches($text).Count
        $text = $rx.Replace($text, $plan.Placeholder)
    }
    return @{ Changed = ($count -gt 0); Skipped = $false; Replacements = $count; HadBom = $loose.HadBom; NewText = $text }
}

function Assert-NoResidue {
    param([string]$FilePath, [object[]]$Plans)
    $loose = Read-TextLoose -FilePath $FilePath
    if ($null -eq $loose) { return 0 }
    $hits = 0
    foreach ($plan in $Plans) {
        $rx = Get-PlanRegex $plan
        $hits += $rx.Matches($loose.Text).Count
    }
    return $hits
}

function Invoke-ScrubCore {
    param([string[]]$Targets, [object[]]$Plans, [bool]$IsDryRun)
    $files = @()
    foreach ($t in $Targets) {
        $full = if ([System.IO.Path]::IsPathRooted($t)) { $t } else { Join-Path $repoRoot $t }
        if (-not (Test-Path -LiteralPath $full)) { throw ('scrub-paths: path not found: ' + $t) }
        $item = Get-Item -LiteralPath $full
        if ($item.PSIsContainer) {
            $files += @(Get-ChildItem -LiteralPath $full -File -Recurse:$Recurse | ForEach-Object { $_.FullName })
        } else {
            $files += @($item.FullName)
        }
    }
    $files = @($files | Sort-Object -Unique)
    $result = [ordered]@{ Files = 0; Skipped = 0; Changed = 0; Replacements = 0; Residue = 0; ResidueFiles = @() }
    foreach ($f in $files) {
        $r = Invoke-ScrubFile -FilePath $f -Plans $Plans
        if ($r.Skipped) {
            $result.Skipped += 1
            Write-Host ('SKIP  ' + $f + ' (non-text or oversized)')
            continue
        }
        $result.Files += 1
        $result.Replacements += $r.Replacements
        if ($r.Replacements -gt 0) {
            $verb = 'WASH'
            if ($IsDryRun) { $verb = 'DRY' }
            Write-Host ($verb + ' ' + $f + ' (' + $r.Replacements + ' replacement(s))')
            if (-not $IsDryRun) {
                $outText = $r.NewText
                if ($r.HadBom) { $outText = [string][char]0xFEFF + $outText }
                [System.IO.File]::WriteAllText($f, $outText, (New-Object System.Text.UTF8Encoding $false))
                $result.Changed += 1
            }
        }
        $residue = Assert-NoResidue -FilePath $f -Plans $Plans
        if ($residue -gt 0) {
            $result.Residue += $residue
            $result.ResidueFiles += $f
        }
    }
    return $result
}

# ---------- SelfTest: temp-dir fixture, proves OK / DryRun / FAIL branches, cleans up ----------
if ($SelfTest) {
    if ($Paths.Count -gt 0) { throw 'scrub-paths: -SelfTest takes no -Paths' }
    $tmp = Join-Path ([System.IO.Path]::GetTempPath()) ('xd-scrub-selftest-' + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $tmp | Out-Null
    try {
        $plans = @(Get-ReplacePlans) + @{ Pattern = 'FOO-SECRET-123'; Placeholder = '<EXTRA_1>'; IgnoreCase = $false }
        $fixture = 'Log generated under B:\Users\' + $UserToken + '\Documents\deepseek-harness.' + "`r`n" +
            'Operator <LOCAL_USER> session record.' + "`r`n" +
            'custom token FOO-SECRET-123.' + "`r`n"
        $f1 = Join-Path $tmp 'a.md'
        [System.IO.File]::WriteAllText($f1, $fixture, (New-Object System.Text.UTF8Encoding $true))
        $f2 = Join-Path $tmp 'b.log'
        [System.IO.File]::WriteAllText($f2, "clean file, nothing to wash`r`n", (New-Object System.Text.UTF8Encoding $false))
        $f3 = Join-Path $tmp 'c.bin'
        [System.IO.File]::WriteAllBytes($f3, [byte[]]@(0x00, 0x01, 0x02))  # NUL -> SKIP

        $r = Invoke-ScrubCore -Targets @($tmp) -Plans $plans -IsDryRun $false
        if ($r.Skipped -ne 1) { throw ('SELFTEST FAIL: expected SKIP=1 got ' + $r.Skipped) }
        $aText = [System.IO.File]::ReadAllText($f1)
        if ($aText.Contains($UserToken) -or $aText.Contains('FOO-SECRET-123') -or $aText.Contains($UserToken.ToUpperInvariant())) {
            throw 'SELFTEST FAIL: fixture residue not scrubbed'
        }
        if (-not $aText.Contains('<LOCAL_HOME>\Documents\deepseek-harness')) {
            throw ('SELFTEST FAIL: <LOCAL_HOME> placeholder missing: ' + $aText)
        }
        if (-not $aText.Contains('<LOCAL_USER>')) { throw 'SELFTEST FAIL: <LOCAL_USER> placeholder missing' }
        if (-not $aText.Contains('<EXTRA_1>')) { throw 'SELFTEST FAIL: <EXTRA_1> placeholder missing' }
        if ($r.Residue -ne 0) { throw ('SELFTEST FAIL: rescan residue ' + $r.Residue) }
        $bom = [System.IO.File]::ReadAllBytes($f1)
        if (-not ($bom[0] -eq 0xEF -and $bom[1] -eq 0xBB -and $bom[2] -eq 0xBF)) { throw 'SELFTEST FAIL: BOM state lost' }
        # DryRun branch: already-clean file -> 0 replacements, 0 residue, file untouched.
        $r2 = Invoke-ScrubCore -Targets @($tmp) -Plans $plans -IsDryRun $true
        if ($r2.Replacements -ne 0 -or $r2.Residue -ne 0) { throw 'SELFTEST FAIL: clean file must show 0 replacements / 0 residue in DryRun' }
        # FAIL branch: a file with residue must be caught by the rescan.
        $f4 = Join-Path $tmp 'd.md'
        [System.IO.File]::WriteAllText($f4, 'residue check B:\Users\' + $UserToken + '\x', (New-Object System.Text.UTF8Encoding $false))
        $r3 = Invoke-ScrubCore -Targets @($f4) -Plans $plans -IsDryRun $true
        if ($r3.Residue -eq 0) { throw 'SELFTEST FAIL: FAIL-branch rescan missed residue' }
        Write-Host ('SCRUB-SELFTEST=OK files=' + $r.Files + ' replacements=' + $r.Replacements + ' residue=0 skip=1 dryrun_ok=1 failbranch_ok=1')
        Write-Host 'SCRUB-SELFTEST=OK'
        exit 0
    } catch {
        Write-Host ('SCRUB-SELFTEST=FAIL ' + $_.Exception.Message)
        exit 1
    } finally {
        if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp -Recurse -Force }
    }
}

# ---------- Main ----------
if ($Paths.Count -eq 0) { throw 'scrub-paths: -Paths (file/dir list) or -SelfTest is required' }
$plans = Get-ReplacePlans
$r = Invoke-ScrubCore -Targets $Paths -Plans $plans -IsDryRun ([bool]$DryRun)
if ($r.Residue -gt 0) {
    Write-Host ('SCRUB=FAIL residue=' + $r.Residue + ' files=' + $r.Files)
    foreach ($rf in $r.ResidueFiles) { Write-Host ('  RESIDUE ' + $rf) }
    exit 1
}
$suffix = ''
if ($DryRun) { $suffix = ' (dryrun)' }
Write-Host ('SCRUB=OK files=' + $r.Files + ' changed=' + $r.Changed + ' replacements=' + $r.Replacements + ' skipped=' + $r.Skipped + ' residue=0' + $suffix)
exit 0
