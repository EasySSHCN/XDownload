#requires -Version 5.1
<#
  build-native.ps1 - W-10 increment 1: build the real Go engine and the JNI shim for
  the XDownload Android app (mobile/android).

  Outputs:
    app/src/main/jniLibs/arm64-v8a/libxdengine.so  (Go c-shared, W-06/W-07 C ABI v1)
    app/src/main/jniLibs/arm64-v8a/libxdhost.so    (JNI shim, links -lxdengine, rpath $ORIGIN)
    build/native/*.log, build/native/libxdengine.so, build/native/libxdhost.so
    build/symbols.txt, build/SHA256SUMS.txt

  Only ASCII is used in this file (PowerShell 5.1 encoding safety).
  No device commands are executed.
#>
[CmdletBinding()]
param(
  [string]$AndroidHome = '',
  [string]$NdkHome = '',
  [switch]$SkipGo,
  # Optional non-default evidence paths (used to keep a frozen SHA256SUMS.txt / symbols.txt intact).
  [string]$SymbolsFile = '',
  [string]$SumsFile = ''
)
$ErrorActionPreference = 'Stop'
$ScriptDir = $PSScriptRoot
$AndroidRoot = Split-Path -Parent $ScriptDir          # mobile/android
$RepoRoot = Split-Path -Parent (Split-Path -Parent $AndroidRoot)  # XDownload
$Stage = Join-Path $AndroidRoot 'build\native'
$JniDir = Join-Path $AndroidRoot 'app\src\main\jniLibs\arm64-v8a'
$NativeSrc = Join-Path $AndroidRoot 'native\xdhost_jni.cpp'
$HeaderDir = Join-Path $RepoRoot 'cmd\xdengine'
if (-not $SymbolsFile) { $SymbolsFile = Join-Path $AndroidRoot 'build\symbols.txt' }
if (-not $SumsFile) { $SumsFile = Join-Path $AndroidRoot 'build\SHA256SUMS.txt' }
$SymbolsFile = [System.IO.Path]::GetFullPath($SymbolsFile)
$SumsFile = [System.IO.Path]::GetFullPath($SumsFile)
New-Item -ItemType Directory -Force -Path $Stage, $JniDir, (Split-Path -Parent $SymbolsFile), (Split-Path -Parent $SumsFile) | Out-Null

if (-not $AndroidHome) {
  if ($env:ANDROID_HOME) { $AndroidHome = $env:ANDROID_HOME }
  elseif (Test-Path "$env:LOCALAPPDATA\Android\Sdk") { $AndroidHome = "$env:LOCALAPPDATA\Android\Sdk" }
}
if (-not $NdkHome) {
  if ($env:ANDROID_NDK_HOME) { $NdkHome = $env:ANDROID_NDK_HOME }
  else { $NdkHome = Join-Path $AndroidHome 'ndk\android-ndk-r27c' }
}
$toolBin = Join-Path $NdkHome 'toolchains\llvm\prebuilt\windows-x86_64\bin'
$clangGo = Join-Path $toolBin 'aarch64-linux-android24-clang.cmd'
$clangxx = Join-Path $toolBin 'aarch64-linux-android24-clang++.cmd'
$clangxxExe = Join-Path $toolBin 'clang++.exe'
$llvmNm = Join-Path $toolBin 'llvm-nm.exe'
$llvmReadelf = Join-Path $toolBin 'llvm-readelf.exe'
foreach ($p in @($clangGo, $clangxx, $clangxxExe, $llvmNm, $llvmReadelf)) {
  if (-not (Test-Path -LiteralPath $p)) { throw "NDK tool missing: $p (NdkHome=$NdkHome)" }
}
if (-not (Test-Path -LiteralPath $NativeSrc)) { throw "JNI source missing: $NativeSrc" }
if (-not (Test-Path -LiteralPath (Join-Path $HeaderDir 'xd_engine.h'))) { throw "xd_engine.h missing under $HeaderDir" }
$goExe = (Get-Command go -ErrorAction SilentlyContinue)
if (-not $goExe) { throw 'go executable not found in PATH' }
Write-Host "REPO_ROOT=$RepoRoot"
Write-Host "ANDROID_HOME=$AndroidHome"
Write-Host "NDK=$NdkHome"

function Invoke-Logged {
  param([string]$Exe, [string[]]$ArgList, [string]$LogFile, [string]$WorkDir)
  "=== EXE: $Exe" | Out-File -FilePath $LogFile -Append -Encoding utf8
  "=== ARGS: $($ArgList -join ' ')" | Out-File -FilePath $LogFile -Append -Encoding utf8
  $prevEap = $ErrorActionPreference
  $ErrorActionPreference = 'Continue'
  Push-Location $WorkDir
  try {
    $output = & $Exe @ArgList 2>&1 | ForEach-Object { "$_" }
    $code = $LASTEXITCODE
  } finally {
    Pop-Location
    $ErrorActionPreference = $prevEap
  }
  $output | Out-File -FilePath $LogFile -Append -Encoding utf8
  "=== EXIT: $code" | Out-File -FilePath $LogFile -Append -Encoding utf8
  $output | ForEach-Object { Write-Host $_ }
  return $code
}

$goOut = Join-Path $Stage 'libxdengine.so'

# 1) Go c-shared -> libxdengine.so (run in repository root)
if (-not $SkipGo) {
  $env:CGO_ENABLED = '1'
  $env:GOOS = 'android'
  $env:GOARCH = 'arm64'
  $env:CC = $clangGo
  $env:CXX = $clangxx
  # -static-libstdc++ avoids a DT_NEEDED on libc++_shared.so (not packaged in the APK);
  # max-page-size keeps the library 16 KB page aligned.
  $env:CGO_LDFLAGS = '-static-libstdc++ -Wl,-z,max-page-size=16384'
  $goArgs = @(
    'build', '-buildmode=c-shared', '-trimpath',
    '-ldflags', '-s -w -checklinkname=0',
    '-o', $goOut, './cmd/xdengine'
  )
  $goLog = Join-Path $Stage 'go-build.log'
  if (Test-Path -LiteralPath $goLog) { Remove-Item -LiteralPath $goLog -Force }
  $srcHashBefore = (Get-FileHash -Algorithm SHA256 -LiteralPath (Join-Path $HeaderDir 'xd_engine.h')).Hash
  $code = Invoke-Logged -Exe 'go' -ArgList $goArgs -LogFile $goLog -WorkDir $RepoRoot
  Write-Host "GO_BUILD_EXIT=$code"
  if ($code -ne 0) { throw "go build failed exit=$code (log: $goLog)" }
  if (-not (Test-Path -LiteralPath $goOut)) { throw "go build produced no output: $goOut" }
  # go writes <name>.h next to the output; it is not needed in the APK.
  $genHeader = Join-Path $Stage 'libxdengine.h'
  if (Test-Path -LiteralPath $genHeader) { Remove-Item -LiteralPath $genHeader -Force }
  Write-Host "XD_ENGINE_H_SHA256=$srcHashBefore"
} else {
  if (-not (Test-Path -LiteralPath $goOut)) { throw "-SkipGo set but $goOut missing" }
  Write-Host 'GO_BUILD_EXIT=skipped'
}

# 2) JNI shim -> libxdhost.so (links libxdengine, static libc++, 16 KB page aligned)
$hostOut = Join-Path $Stage 'libxdhost.so'
$hostArgs = @(
  '--target=aarch64-linux-android24',
  '-fPIC', '-shared', '-std=c++17', '-O2',
  "-I$HeaderDir",
  "-L$Stage",
  '-lxdengine',
  '-static-libstdc++',
  '-Wl,-soname,libxdhost.so',
  '-Wl,-z,max-page-size=16384',
  '-Wl,-rpath,$ORIGIN',
  '-o', $hostOut,
  $NativeSrc
)
$jniLog = Join-Path $Stage 'jni-build.log'
if (Test-Path -LiteralPath $jniLog) { Remove-Item -LiteralPath $jniLog -Force }
$code = Invoke-Logged -Exe $clangxxExe -ArgList $hostArgs -LogFile $jniLog -WorkDir $AndroidRoot
Write-Host "JNI_BUILD_EXIT=$code"
if ($code -ne 0) { throw "JNI shim build failed exit=$code (log: $jniLog)" }
if (-not (Test-Path -LiteralPath $hostOut)) { throw "JNI build produced no output: $hostOut" }

# 3) Symbol / ELF checks
$symFile = $SymbolsFile
if (Test-Path -LiteralPath $symFile) { Remove-Item -LiteralPath $symFile -Force }
function Add-SymSection {
  param([string]$Title, [string]$Exe, [string[]]$ExeArgs)
  "## $Title" | Out-File -FilePath $symFile -Append -Encoding utf8
  $out = & $Exe @ExeArgs 2>&1 | ForEach-Object { "$_" }
  $c = $LASTEXITCODE
  $out | Out-File -FilePath $symFile -Append -Encoding utf8
  "## EXIT=$c" | Out-File -FilePath $symFile -Append -Encoding utf8
  return $out
}
$nmEngine = Add-SymSection -Title 'llvm-nm -D --defined-only libxdengine.so' -Exe $llvmNm -ExeArgs @('-D', '--defined-only', $goOut)
$engineSyms = @($nmEngine | Where-Object { $_ -match '\s[TtDdWw]\s+xd_' } | ForEach-Object {
  if ($_ -match '(xd_[A-Za-z0-9_]+)$') { $Matches[1] }
})
$requiredEngine = @('xd_abi_version', 'xd_create', 'xd_call', 'xd_subscribe', 'xd_unsubscribe', 'xd_destroy', 'xd_free', 'xd_set_host_ops')
$missingEngine = @($requiredEngine | Where-Object { $engineSyms -notcontains $_ })
"ENGINE_XD_SYMBOLS=$($engineSyms -join ',')" | Out-File -FilePath $symFile -Append -Encoding utf8
"ENGINE_XD_SYMBOL_COUNT=$($engineSyms.Count)" | Out-File -FilePath $symFile -Append -Encoding utf8
if ($missingEngine.Count -gt 0) {
  Write-Host "ENGINE_MISSING_SYMBOLS=$($missingEngine -join ',')"
  throw "libxdengine.so is missing required symbols: $($missingEngine -join ',')"
}

$nmHost = Add-SymSection -Title 'llvm-nm -D --defined-only libxdhost.so' -Exe $llvmNm -ExeArgs @('-D', '--defined-only', $hostOut)
$hostText = ($nmHost -join "`n")
$requiredHost = @(
  'JNI_OnLoad',
  'Java_cn_xdownload_mobile_engine_EngineHost_nativeAbiVersion',
  'Java_cn_xdownload_mobile_engine_EngineHost_nativeCreate',
  'Java_cn_xdownload_mobile_engine_EngineHost_nativeSetHostOps',
  'Java_cn_xdownload_mobile_engine_EngineHost_nativeCall',
  'Java_cn_xdownload_mobile_engine_EngineHost_nativeSubscribe',
  'Java_cn_xdownload_mobile_engine_EngineHost_nativeUnsubscribe',
  'Java_cn_xdownload_mobile_engine_EngineHost_nativeDestroy'
)
$missingHost = @($requiredHost | Where-Object { $hostText -notmatch [regex]::Escape($_) })
"JNI_SYMBOL_COUNT=$(@($requiredHost | Where-Object { $hostText -match [regex]::Escape($_) }).Count)/$($requiredHost.Count)" | Out-File -FilePath $symFile -Append -Encoding utf8
if ($missingHost.Count -gt 0) {
  Write-Host "HOST_MISSING_SYMBOLS=$($missingHost -join ',')"
  throw "libxdhost.so is missing required JNI symbols: $($missingHost -join ',')"
}

$needed = Add-SymSection -Title 'llvm-readelf -d libxdhost.so (NEEDED/SONAME/RUNPATH)' -Exe $llvmReadelf -ExeArgs @('-d', $hostOut)
$neededText = ($needed -join "`n")
if ($neededText -notmatch 'libxdengine\.so') { throw 'libxdhost.so does not link libxdengine.so' }
if ($neededText -notmatch '\$ORIGIN') { throw 'libxdhost.so has no $ORIGIN runpath' }
Add-SymSection -Title 'llvm-readelf -d libxdengine.so (NEEDED/SONAME)' -Exe $llvmReadelf -ExeArgs @('-d', $goOut) | Out-Null

# 4) Copy into jniLibs and record hashes
Copy-Item -LiteralPath $goOut -Destination (Join-Path $JniDir 'libxdengine.so') -Force
Copy-Item -LiteralPath $hostOut -Destination (Join-Path $JniDir 'libxdhost.so') -Force
$symRel = $symFile
if ($symFile.StartsWith($AndroidRoot, [System.StringComparison]::OrdinalIgnoreCase)) {
  $symRel = $symFile.Substring($AndroidRoot.Length).TrimStart('\', '/').Replace('\', '/')
} else {
  $symRel = Split-Path -Leaf $symFile
}
$items = @(
  @{ Path = (Join-Path $JniDir 'libxdengine.so'); Name = 'app/src/main/jniLibs/arm64-v8a/libxdengine.so' },
  @{ Path = (Join-Path $JniDir 'libxdhost.so'); Name = 'app/src/main/jniLibs/arm64-v8a/libxdhost.so' },
  @{ Path = $symFile; Name = $symRel }
)
$sums = foreach ($item in $items) {
  $h = (Get-FileHash -LiteralPath $item.Path -Algorithm SHA256).Hash
  $s = (Get-Item -LiteralPath $item.Path).Length
  "$h  $($item.Name)  size=$s"
}
$sums | Out-File -FilePath $SumsFile -Encoding utf8
$sums | ForEach-Object { Write-Host $_ }
Write-Host "ENGINE_SO_SIZE=$((Get-Item -LiteralPath $goOut).Length) HOST_SO_SIZE=$((Get-Item -LiteralPath $hostOut).Length)"
Write-Host 'NATIVE_BUILD=OK'
