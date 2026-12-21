param(
    [string]$OutDir = ''
)
$ErrorActionPreference = 'Stop'
$repoRoot = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '..\..\..')).Path
if (-not $OutDir) {
    $OutDir = Join-Path $repoRoot 'build\ci'
} elseif (-not [System.IO.Path]::IsPathRooted($OutDir)) {
    $OutDir = Join-Path $repoRoot $OutDir
}
if (-not (Test-Path -LiteralPath $OutDir)) {
    New-Item -ItemType Directory -Path $OutDir -Force | Out-Null
}
$OutDir = (Resolve-Path -LiteralPath $OutDir).Path
$selftestLog = Join-Path $OutDir 'ota-selftest.log'
$tool = Join-Path $repoRoot 'mobile\tools\ota\ota-tool.mjs'
$trust = Join-Path $repoRoot 'ota\mobile\trust.json'

Push-Location -LiteralPath $repoRoot
try {
    Write-Host 'OTACI step: node mobile/tools/ota/ota-tool.mjs selftest --log <out>/ota-selftest.log'
    & node $tool selftest --log $selftestLog
    $selftestExit = $LASTEXITCODE
    Write-Host ('OTACI selftest exit=' + $selftestExit)

    Write-Host 'OTACI step: node mobile/tools/ota/ota-tool.mjs check-trust --trust ota/mobile/trust.json'
    $checkOut = & node $tool check-trust --trust $trust 2>&1 | Out-String
    $checkExit = $LASTEXITCODE
    if ($checkOut) {
        foreach ($line in ($checkOut -split "`r?`n")) {
            if ($line -ne '') { Write-Host ('OTACI check-trust: ' + $line) }
        }
    }
    Write-Host ('OTACI check-trust exit=' + $checkExit)

    if ($selftestExit -ne 0 -or $checkExit -ne 0) {
        Write-Host ('OTA-TRUST-GATE=FAIL selftest_exit=' + $selftestExit + ' check_trust_exit=' + $checkExit)
        exit 1
    }
    if (-not (Test-Path -LiteralPath $selftestLog)) {
        Write-Host 'OTA-TRUST-GATE=FAIL selftest log missing'
        exit 1
    }
    Write-Host ('OTA-TRUST-GATE=PASS selftest_exit=0 check_trust_exit=0 log=' + $selftestLog)
    exit 0
} finally {
    Pop-Location
}
