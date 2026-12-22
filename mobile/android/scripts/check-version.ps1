<#
.SYNOPSIS
  P2 single-version-source gate: validate mobile/version.json and optionally read back an APK
  with aapt2 (package / versionName / versionCode). Host-only (no device, no network).

.DESCRIPTION
  Default: validates mobile/version.json.
  -Apk <path>: also runs `aapt2 dump badging` and checks versionName/versionCode against the file.
  -SelfTest: 4 fixture cases under %TEMP% (cleaned up).
  Exit code 0 = OK, 1 = invalid/mismatch.
#>
param(
    [string]$VersionFile = '',
    [string]$Apk = '',
    [string]$Aapt2 = '',
    [string]$ExpectedPackage = '',
    [switch]$SelfTest
)

$ErrorActionPreference = 'Stop'

function Test-VersionMap($map) {
    $errors = New-Object System.Collections.Generic.List[string]
    $required = @('schemaVersion', 'product', 'stage', 'releaseStatus', 'candidate', 'app', 'versionName', 'versionCode', 'formalVersion', 'engine', 'publicRelease')
    foreach ($key in $required) {
        $prop = $map.PSObject.Properties[$key]
        if ($null -eq $prop -or $null -eq $prop.Value -or ([string]$prop.Value).Trim() -eq '') {
            $errors.Add("missing_field $key")
        }
    }
    if ($errors.Count -eq 0) {
        $semver = '^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$'
        foreach ($key in @('app', 'versionName', 'formalVersion')) {
            if (([string]$map.$key) -notmatch $semver) { $errors.Add("bad_semver $key=$($map.$key)") }
        }
        $code = 0
        if (-not [int]::TryParse([string]$map.versionCode, [ref]$code) -or $code -le 0) {
            $errors.Add("bad_versionCode $($map.versionCode)")
        }
        if (([string]$map.versionName -ne [string]$map.app) -and (-not ([string]$map.versionName).StartsWith(([string]$map.app) + '-'))) {
            $errors.Add("versionName_app_mismatch versionName=$($map.versionName) app=$($map.app)")
        }
        if ($map.publicRelease -ne $false) {
            $errors.Add('internal_candidate_must_not_be_public publicRelease=' + [string]$map.publicRelease)
        }
    }
    return $errors
}

function Read-VersionFile([string]$Path) {
    if (-not (Test-Path -LiteralPath $Path)) {
        return @{ Ok = $false; Errors = @("missing_file $Path"); Map = $null }
    }
    try {
        $map = Get-Content -LiteralPath $Path -Encoding UTF8 -Raw | ConvertFrom-Json
    } catch {
        return @{ Ok = $false; Errors = @('parse_error ' + $_.Exception.Message); Map = $null }
    }
    $errors = Test-VersionMap $map
    return @{ Ok = ($errors.Count -eq 0); Errors = @($errors); Map = $map }
}

function Find-Aapt2([string]$ExplicitPath) {
    if ($ExplicitPath) { return $ExplicitPath }
    $roots = @($env:ANDROID_HOME, $env:ANDROID_SDK_ROOT, 'B:\dev\android-sdk') | Where-Object { $_ -and (Test-Path -LiteralPath $_) }
    foreach ($root in $roots) {
        $bt = Join-Path $root 'build-tools'
        if (-not (Test-Path -LiteralPath $bt)) { continue }
        $candidates = Get-ChildItem -LiteralPath $bt -Directory | Sort-Object Name -Descending | ForEach-Object {
            Join-Path $_.FullName 'aapt2.exe'
        } | Where-Object { Test-Path -LiteralPath $_ }
        $first = $candidates | Select-Object -First 1
        if ($first) { return $first }
    }
    return $null
}

if ($SelfTest) {
    $pass = 0
    $fail = 0
    $tmp = Join-Path $env:TEMP ("xd-version-selftest-" + [guid]::NewGuid().ToString('N'))
    try {
        New-Item -ItemType Directory -Path $tmp -Force | Out-Null
        $base = '{"schemaVersion":1,"product":"XDownload Mobile","stage":"internal-alpha","releaseStatus":"internal-candidate","candidate":"0.2.2","app":"2.0.0","versionName":"2.0.0-dev","versionCode":2000000,"formalVersion":"2.0.0","engine":"1.4.x","publicRelease":false}'
        $valid = Join-Path $tmp 'valid.json'
        [System.IO.File]::WriteAllText($valid, $base, (New-Object System.Text.UTF8Encoding($false)))
        $r = Read-VersionFile $valid
        if ($r.Ok) { $pass++ } else { $fail++; Write-Host ("[F] valid fixture rejected: " + ($r.Errors -join '; ')) }

        $missing = Join-Path $tmp 'missing.json'
        [System.IO.File]::WriteAllText($missing, ($base -replace '"versionName":"2.0.0-dev",', ''), (New-Object System.Text.UTF8Encoding($false)))
        $r = Read-VersionFile $missing
        if (-not $r.Ok -and (($r.Errors -join '; ') -match 'missing_field versionName')) { $pass++ } else { $fail++; Write-Host '[F] missing versionName not detected' }

        $mismatch = Join-Path $tmp 'mismatch.json'
        [System.IO.File]::WriteAllText($mismatch, ($base -replace '"versionName":"2.0.0-dev"', '"versionName":"1.9.0-dev"'), (New-Object System.Text.UTF8Encoding($false)))
        $r = Read-VersionFile $mismatch
        if (-not $r.Ok -and (($r.Errors -join '; ') -match 'versionName_app_mismatch')) { $pass++ } else { $fail++; Write-Host '[F] versionName/app mismatch not detected' }

        $badcode = Join-Path $tmp 'badcode.json'
        [System.IO.File]::WriteAllText($badcode, ($base -replace '"versionCode":2000000', '"versionCode":0'), (New-Object System.Text.UTF8Encoding($false)))
        $r = Read-VersionFile $badcode
        if (-not $r.Ok -and (($r.Errors -join '; ') -match 'bad_versionCode')) { $pass++ } else { $fail++; Write-Host '[F] non-positive versionCode not detected' }
    } finally {
        if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp -Recurse -Force }
    }
    Write-Host ("SELFTEST result=" + $(if ($fail -eq 0) { 'PASS' } else { 'FAIL' }) + " pass=$pass fail=$fail total=4")
    if ($fail -ne 0) { exit 1 }
    exit 0
}

if (-not $VersionFile) {
    $VersionFile = Join-Path $PSScriptRoot '..\..\version.json'
}
$res = Read-VersionFile $VersionFile
if (-not $res.Ok) {
    foreach ($e in $res.Errors) { Write-Host ("VERSION-ERROR " + $e) }
    Write-Host ("VERSION result=FAIL errors=" + $res.Errors.Count)
    exit 1
}
$v = $res.Map
Write-Host ("VERSION result=OK versionName=$($v.versionName) versionCode=$($v.versionCode) app=$($v.app) formal=$($v.formalVersion) candidate=$($v.candidate) stage=$($v.stage) publicRelease=$($v.publicRelease)")

if ($Apk) {
    if (-not (Test-Path -LiteralPath $Apk)) {
        Write-Host ("APK-VERSION result=FAIL missing_apk $Apk")
        exit 1
    }
    $aapt = Find-Aapt2 $Aapt2
    if (-not $aapt -or -not (Test-Path -LiteralPath $aapt)) {
        Write-Host 'APK-VERSION result=FAIL aapt2_not_found'
        exit 1
    }
    $lines = & $aapt dump badging $Apk 2>&1
    $pkgLine = $lines | Where-Object { ([string]$_) -like 'package:*' } | Select-Object -First 1
    if (-not $pkgLine) {
        Write-Host 'APK-VERSION result=FAIL package_line_missing'
        exit 1
    }
    $m = [regex]::Match([string]$pkgLine, "name='([^']+)' versionCode='([^']+)' versionName='([^']+)'")
    if (-not $m.Success) {
        Write-Host 'APK-VERSION result=FAIL package_line_unparsed'
        exit 1
    }
    $pkg = $m.Groups[1].Value
    $code = $m.Groups[2].Value
    $name = $m.Groups[3].Value
    $errors = New-Object System.Collections.Generic.List[string]
    if ($code -ne [string]$v.versionCode) { $errors.Add("versionCode mismatch apk=$code file=$($v.versionCode)") }
    if ($name -ne [string]$v.versionName) { $errors.Add("versionName mismatch apk=$name file=$($v.versionName)") }
    if ($ExpectedPackage) {
        if ($pkg -ne $ExpectedPackage) { $errors.Add("package mismatch apk=$pkg expected=$ExpectedPackage") }
    } elseif (($pkg -ne 'cn.xdownload.mobile') -and ($pkg -ne 'cn.xdownload.mobile.dev')) {
        $errors.Add("unexpected package=$pkg")
    }
    if ($errors.Count -ne 0) {
        foreach ($e in $errors) { Write-Host ("APK-VERSION-ERROR " + $e) }
        Write-Host ("APK-VERSION result=FAIL package=$pkg versionName=$name versionCode=$code")
        exit 1
    }
    Write-Host ("APK-VERSION result=OK package=$pkg versionName=$name versionCode=$code aapt2=$aapt")
}
exit 0
