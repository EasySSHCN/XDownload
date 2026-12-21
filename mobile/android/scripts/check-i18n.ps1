<#
.SYNOPSIS
  P2 Alpha i18n gate: four locale string resources must have identical key sets, identical
  format placeholders per key, and non-empty values. Host-only (no device, no network).

.DESCRIPTION
  Default checks app/src/main/res/values{,-zh-rTW,-en,-ko}/strings.xml.
  Exit code 0 = OK, 1 = mismatch/parse error.
  -SelfTest builds throwaway fixture trees under %TEMP% and cleans them up.
#>
param(
    [string]$ResDir = '',
    [switch]$SelfTest
)

$ErrorActionPreference = 'Stop'

function Get-StringsMap([string]$Path) {
    [xml]$doc = Get-Content -LiteralPath $Path -Encoding UTF8 -Raw
    $map = @{}
    foreach ($node in $doc.resources.string) {
        if ($node.name) {
            $map[$node.name] = [string]$node.InnerText
        }
    }
    return $map
}

function Get-PlaceholderSignature([string]$Value) {
    $found = New-Object System.Collections.Generic.List[string]
    foreach ($m in [regex]::Matches($Value, '%(?:\d+\$)?[sd]')) {
        $found.Add($m.Value)
    }
    $found.Sort()
    return ($found -join ',')
}

function Test-I18nDir([string]$Dir) {
    $locales = @('values', 'values-zh-rTW', 'values-en', 'values-ko')
    $errors = New-Object System.Collections.Generic.List[string]
    $maps = @{}
    foreach ($loc in $locales) {
        $path = Join-Path (Join-Path $Dir $loc) 'strings.xml'
        if (-not (Test-Path -LiteralPath $path)) {
            $errors.Add("missing_file locale=$loc")
            continue
        }
        try {
            $maps[$loc] = Get-StringsMap $path
        } catch {
            $errors.Add("parse_error locale=$loc detail=$($_.Exception.Message)")
        }
    }
    if ($maps.Count -eq 0) {
        return @{ Ok = $false; Errors = $errors; Keys = 0 }
    }
    $base = $maps['values']
    if ($null -eq $base) {
        return @{ Ok = $false; Errors = $errors; Keys = 0 }
    }
    $baseKeys = @($base.Keys) | Sort-Object
    foreach ($loc in $locales) {
        $map = $maps[$loc]
        if ($null -eq $map) { continue }
        foreach ($k in $baseKeys) {
            if (-not $map.ContainsKey($k)) {
                $errors.Add("missing_key locale=$loc key=$k")
            }
        }
        foreach ($k in $map.Keys) {
            if (-not $base.ContainsKey($k)) {
                $errors.Add("extra_key locale=$loc key=$k")
            }
        }
        foreach ($k in $map.Keys) {
            if (-not $base.ContainsKey($k)) { continue }
            if ([string]::IsNullOrWhiteSpace($map[$k])) {
                $errors.Add("empty_value locale=$loc key=$k")
            }
            $a = Get-PlaceholderSignature $base[$k]
            $b = Get-PlaceholderSignature $map[$k]
            if ($a -ne $b) {
                $errors.Add("placeholder_mismatch locale=$loc key=$k base=[$a] actual=[$b]")
            }
        }
    }
    return @{ Ok = ($errors.Count -eq 0); Errors = $errors; Keys = $baseKeys.Count }
}

function Write-Fixture([string]$Root, [string[]]$Keys, [hashtable]$Overrides) {
    $locales = @('values', 'values-zh-rTW', 'values-en', 'values-ko')
    foreach ($loc in $locales) {
        $dir = Join-Path $Root $loc
        New-Item -ItemType Directory -Path $dir -Force | Out-Null
        $lines = New-Object System.Collections.Generic.List[string]
        $lines.Add('<?xml version="1.0" encoding="utf-8"?>')
        $lines.Add('<resources>')
        foreach ($k in $Keys) {
            $val = "text_$k %1`$s"
            if ($Overrides.ContainsKey($loc + '|' + $k)) { $val = $Overrides[$loc + '|' + $k] }
            if ($val -eq '__SKIP__') { continue }
            $lines.Add('    <string name="' + $k + '">' + $val + '</string>')
        }
        $lines.Add('</resources>')
        $utf8Bom = New-Object System.Text.UTF8Encoding($true)
        [System.IO.File]::WriteAllLines((Join-Path $dir 'strings.xml'), $lines, $utf8Bom)
    }
}

if ($SelfTest) {
    $pass = 0
    $fail = 0
    $tmp = Join-Path $env:TEMP ("xd-i18n-selftest-" + [guid]::NewGuid().ToString('N'))
    try {
        New-Item -ItemType Directory -Path $tmp -Force | Out-Null
        # 1) identical trees pass
        Write-Fixture $tmp @('a', 'b') @{}
        $r = Test-I18nDir $tmp
        if ($r.Ok) { $pass++ } else { $fail++; Write-Host ("[F] identical tree rejected: " + ($r.Errors -join '; ')) }
        # 2) missing key in one locale fails
        Write-Fixture $tmp @('a', 'b') @{ 'values-en|b' = '__SKIP__' }
        $r = Test-I18nDir $tmp
        if (-not $r.Ok -and (($r.Errors -join '; ') -match 'missing_key locale=values-en key=b')) { $pass++ } else { $fail++; Write-Host '[F] missing key not detected' }
        # 3) placeholder mismatch fails
        Write-Fixture $tmp @('a', 'b') @{ 'values-ko|a' = 'text_a' }
        $r = Test-I18nDir $tmp
        if (-not $r.Ok -and (($r.Errors -join '; ') -match 'placeholder_mismatch locale=values-ko key=a')) { $pass++ } else { $fail++; Write-Host '[F] placeholder mismatch not detected' }
    } finally {
        if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp -Recurse -Force }
    }
    Write-Host ("SELFTEST result=" + $(if ($fail -eq 0) { 'PASS' } else { 'FAIL' }) + " pass=$pass fail=$fail total=3")
    if ($fail -ne 0) { exit 1 }
    exit 0
}

if (-not $ResDir) {
    $ResDir = Join-Path $PSScriptRoot '..\app\src\main\res'
}
$res = Test-I18nDir $ResDir
if ($res.Ok) {
    Write-Host ("I18N result=OK keys=" + $res.Keys + " locales=4")
    exit 0
}
foreach ($e in $res.Errors) { Write-Host ("I18N-ERROR " + $e) }
Write-Host ("I18N result=FAIL errors=" + $res.Errors.Count)
exit 1
