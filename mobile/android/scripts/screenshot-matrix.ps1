<#
.SYNOPSIS
  P2 Alpha screenshot matrix driver (device-confirmation part). Host-only plan/selftest by default.

.DESCRIPTION
  Matrix: 4 languages (zh-CN, zh-TW, en, ko) x 2 themes (light, dark) x 2 screens (tasks, settings)
          = 16 device captures at the device's native width through debug intent extras:
          --es xdUiLang <tag> --es xdUiTheme <light|dark> --es xdUiScreen <tasks|settings>

  The 3-width (360/412/430dp) x 4-language x 2-theme CI renderer matrix is tracked separately
  (Roborazzi / Compose preview renderer is NOT wired in P2 Alpha inc1; see p2-android-alpha-inc1.md).

  Modes:
    (default)   alias of -PlanOnly: prints the 16 planned captures; never touches a device.
    -SelfTest   validates the matrix generator (count, uniqueness, field values) and exits.
    -Execute    device confirmation only. Requires an approved CH-A window, -Serial, -Apk,
                optionally -ExpectedSha256. Refuses the production package id; only the P1/P2
                debug package (.dev) may be force-stopped/installed. Asserts the foreground
                package before every screenshot.

  This script was NOT executed against a device in P2 Alpha inc1.
#>
param(
    [switch]$PlanOnly,
    [switch]$SelfTest,
    [switch]$Execute,
    [string]$Adb = 'adb',
    [string]$Serial = '',
    [string]$Apk = '',
    [string]$ExpectedSha256 = '',
    [string]$OutDir = '',
    [string]$Package = 'cn.xdownload.mobile.dev',
    [int]$WaitMs = 2500,
    [switch]$SkipInstall
)

$ErrorActionPreference = 'Stop'

function Get-Matrix {
    $langs = @('zh-CN', 'zh-TW', 'en', 'ko')
    $themes = @('light', 'dark')
    $screens = @('tasks', 'settings')
    $rows = New-Object System.Collections.Generic.List[object]
    $i = 0
    foreach ($screen in $screens) {
        foreach ($lang in $langs) {
            foreach ($theme in $themes) {
                $i++
                $id = ("{0:d2}-{1}-{2}-{3}" -f $i, $screen, $lang, $theme)
                $rows.Add([pscustomobject]@{
                    Index = $i
                    Id = $id
                    Screen = $screen
                    Lang = $lang
                    Theme = $theme
                    Width = 'native'
                    File = $id + '.png'
                })
            }
        }
    }
    return $rows
}

function Invoke-Adb([string[]]$Arguments) {
    $out = & $Adb -s $Serial @Arguments 2>&1
    $code = $LASTEXITCODE
    return @{ Code = $code; Text = (($out | ForEach-Object { "$_" }) -join "`n") }
}

function Assert-ForegroundPackage([string]$Pkg) {
    $r = Invoke-Adb @('shell', 'dumpsys window windows')
    if ($r.Code -ne 0) { return $false }
    if ($r.Text -notmatch 'mCurrentFocus' -and $r.Text -notmatch 'mFocusedApp') { return $false }
    return ($r.Text -match [regex]::Escape($Pkg + '/'))
}

if ($SelfTest) {
    $pass = 0
    $fail = 0
    $m = Get-Matrix
    if ($m.Count -eq 16) { $pass++ } else { $fail++; Write-Host ("[F] count=" + $m.Count) }
    $ids = @($m | ForEach-Object { $_.Id } | Sort-Object -Unique)
    if ($ids.Count -eq 16) { $pass++ } else { $fail++; Write-Host ("[F] unique ids=" + $ids.Count) }
    $badLang = @($m | Where-Object { @('zh-CN', 'zh-TW', 'en', 'ko') -notcontains $_.Lang })
    if ($badLang.Count -eq 0) { $pass++ } else { $fail++; Write-Host '[F] bad lang rows present' }
    $badTheme = @($m | Where-Object { @('light', 'dark') -notcontains $_.Theme })
    if ($badTheme.Count -eq 0) { $pass++ } else { $fail++; Write-Host '[F] bad theme rows present' }
    $badScreen = @($m | Where-Object { @('tasks', 'settings') -notcontains $_.Screen })
    if ($badScreen.Count -eq 0) { $pass++ } else { $fail++; Write-Host '[F] bad screen rows present' }
    if ($Package -ne 'cn.xdownload.mobile') { $pass++ } else { $fail++; Write-Host '[F] package guard default is production' }
    Write-Host ("SELFTEST result=" + $(if ($fail -eq 0) { 'PASS' } else { 'FAIL' }) + " pass=$pass fail=$fail total=6")
    if ($fail -ne 0) { exit 1 }
    exit 0
}

$matrix = Get-Matrix
if (-not $Execute) {
    Write-Host ("PLAN matrix=device-confirm langs=4 themes=2 screens=2 total=" + $matrix.Count + " width=native")
    Write-Host ("PLAN extras=xdUiLang,xdUiTheme,xdUiScreen package=" + $Package)
    foreach ($row in $matrix) {
        Write-Host ("plan " + $row.Id + " lang=" + $row.Lang + " theme=" + $row.Theme + " screen=" + $row.Screen + " width=" + $row.Width)
    }
    Write-Host ("PLAN ai-renderer=roborazzi-pending widths=360,412,430dp lanes=48 note=not-wired-in-inc1")
    Write-Host ("PLAN result=PLAN_ONLY total=" + $matrix.Count + " device_commands=0")
    exit 0
}

# -Execute path (device confirmation; requires an approved CH-A window). Not run in inc1.
if ($Package -eq 'cn.xdownload.mobile') {
    Write-Host 'ABORT package_guard: production package id is not used for P2 alpha confirmations'
    exit 2
}
if (-not $Serial -or -not $Apk -or -not $OutDir) {
    Write-Host 'ABORT missing_required_args -Serial/-Apk/-OutDir'
    exit 2
}
if (-not (Test-Path -LiteralPath $Apk)) {
    Write-Host ('ABORT apk_missing path=' + $Apk)
    exit 2
}
if ($ExpectedSha256) {
    $sha = (Get-FileHash -LiteralPath $Apk -Algorithm SHA256).Hash
    if ($sha.ToUpperInvariant() -ne $ExpectedSha256.ToUpperInvariant()) {
        Write-Host ('ABORT apk_sha_mismatch expected=' + $ExpectedSha256 + ' actual=' + $sha)
        exit 2
    }
}
if (-not (Test-Path -LiteralPath $OutDir)) { New-Item -ItemType Directory -Path $OutDir -Force | Out-Null }
if (-not $SkipInstall) {
    $ir = Invoke-Adb @('install', '-r', $Apk)
    Write-Host ('install exit=' + $ir.Code)
    if ($ir.Code -ne 0) { Write-Host 'ABORT install_failed'; exit 2 }
}
$failCount = 0
foreach ($row in $matrix) {
    $null = Invoke-Adb @('shell', 'am', 'force-stop', $Package)
    $argsStart = @(
        'shell', 'am', 'start', '-W', '-n', ($Package + '/cn.xdownload.mobile.MainActivity'),
        '--es', 'xdUiLang', $row.Lang,
        '--es', 'xdUiTheme', $row.Theme,
        '--es', 'xdUiScreen', $row.Screen
    )
    $sr = Invoke-Adb $argsStart
    Start-Sleep -Milliseconds $WaitMs
    if (-not (Assert-ForegroundPackage $Package)) {
        Write-Host ('FAIL foreground_package_mismatch id=' + $row.Id)
        $failCount++
        continue
    }
    $dest = Join-Path $OutDir $row.File
    & $Adb -s $Serial exec-out screencap -p > $dest
    if ($LASTEXITCODE -ne 0 -or -not (Test-Path -LiteralPath $dest)) {
        Write-Host ('FAIL capture id=' + $row.Id)
        $failCount++
        continue
    }
    $len = (Get-Item -LiteralPath $dest).Length
    if ($len -lt 10000) {
        Write-Host ('FAIL capture_too_small id=' + $row.Id + ' bytes=' + $len)
        $failCount++
        continue
    }
    Write-Host ('ok ' + $row.Id + ' bytes=' + $len + ' start_exit=' + $sr.Code)
}
$null = Invoke-Adb @('shell', 'am', 'force-stop', $Package)
Write-Host ('RESULT result=' + $(if ($failCount -eq 0) { 'PASS' } else { 'FAIL' }) + ' captured=' + ($matrix.Count - $failCount) + ' failed=' + $failCount)
Write-Host ('CLEANUP required at window end: adb -s ' + $Serial + ' uninstall ' + $Package + ' (test-only package)')
if ($failCount -ne 0) { exit 1 }
exit 0
