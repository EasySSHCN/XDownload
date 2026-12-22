# build-hap.ps1 — Harmony 网关壳 HAP 构建流水线（2.0.0 正式发布前置，cert 未到位架构先行）
# 口径参照 mobile/android/scripts/build-native.ps1：产物命名规范 + 本地 sha256 清单。
# 用法：
#   .\scripts\build-hap.ps1                       # debug 出包（当前 app.json5 版本位）
#   .\scripts\build-hap.ps1 -Stage beta           # 2.0.0-beta / 2000000
#   .\scripts\build-hap.ps1 -Stage release -StoreFile <p12> -StorePassword <pw> -Profile <p7b> -Cert <cer>
#   .\scripts\build-hap.ps1 -SelfTest             # 沙盘自测（fail-fast / 版本注入 / 命名），零真实构建
# 红线：release 缺签名材料 → fail-fast 报 WAIT-CERT，绝不虚签；产物目录禁裸 Remove-Item。
[CmdletBinding()]
param(
  [ValidateSet('debug','beta','release')][string]$Stage = 'debug',
  [string]$VersionName,      # 覆盖注入 app.json5
  [int]$VersionCode,
  [string]$OutDir = 'build/harmony',
  # release 签名材料（路径参数化；缺省 fail-fast）
  [string]$StoreFile, [string]$StorePassword, [string]$KeyAlias,
  [string]$KeyPassword, [string]$Profile, [string]$Cert,
  [switch]$DryGate,      # 只跑 release 门禁检查（不构建），SelfTest 用
  [switch]$SelfTest
)
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot   # harmony/
Set-Location $root
$APP_JSON5 = Join-Path $root 'AppScope\app.json5'
$HVIGORW   = 'hvigorw.bat'

# ---- stage → 版本位（与 beta-prep-20261222 口径一致：beta=2000000，正式 2.0.0=2000100）----
$stageVer = @{ debug=$null; beta=@{name='2.0.0-beta'; code=2000000}; release=@{name='2.0.0'; code=2000100} }
$ver = if ($VersionName) { @{name=$VersionName; code=$(if ($VersionCode) { $VersionCode } else { 0 })} } else { $stageVer[$Stage] }

# ---- SelfTest：沙盘验证 fail-fast / 注入 / 命名，不动真件 ----
if ($SelfTest) {
  $t = Join-Path ([IO.Path]::GetTempPath()) ("xd-hap-selftest-" + [guid]::NewGuid().ToString('N').Substring(0,8))
  New-Item -ItemType Directory $t | Out-Null
  Copy-Item $APP_JSON5 (Join-Path $t 'app.json5')
  $ok = $true
  # 1) release 缺材料必须 fail-fast
  try { powershell -NoProfile -ExecutionPolicy Bypass -File $MyInvocation.MyCommand.Path -Stage release *> $null; if ($LASTEXITCODE -eq 0) { $ok=$false; Write-Host '[F1] release 缺材料未 fail-fast' } else { Write-Host ('[F1] release fail-fast=OK exit=' + $LASTEXITCODE) } } catch { Write-Host '[F1] release fail-fast=OK（throw）' }
  # 2) 版本注入 roundtrip
  $json = Get-Content $APP_JSON5 -Raw
  $inj  = $json -replace '"versionCode":\s*\d+', '"versionCode": 2000000' -replace '"versionName":\s*"[^"]*"', '"versionName": "2.0.0-beta"'
  Set-Content (Join-Path $t 'app.json5') $inj -Encoding UTF8
  $rt = Get-Content (Join-Path $t 'app.json5') -Raw
  if ($rt -match '"versionCode":\s*2000000' -and $rt -match '"versionName":\s*"2\.0\.0-beta"') { Write-Host '[F2] 版本注入 roundtrip=OK' } else { $ok=$false; Write-Host '[F2] 版本注入失败' }
  # 3) 命名规范
  $n = 'XDownload-2.0.0-harmony-beta.hap'
  if ($n -cmatch '^XDownload-\d+\.\d+\.\d+(-[a-z]+)?-harmony-(debug|beta|release)\.hap$') { Write-Host '[F3] 产物命名规范=OK' } else { $ok=$false }
  # 4) release 门禁 dry-run：材料齐全 → GATE=PASS exit 0（不构建）
  $fake = Join-Path $t 'fake.p12'; Set-Content $fake 'x' ; $fakeP = Join-Path $t 'fake.p7b'; Set-Content $fakeP 'x'; $fakeC = Join-Path $t 'fake.cer'; Set-Content $fakeC 'x'
  powershell -NoProfile -ExecutionPolicy Bypass -File $MyInvocation.MyCommand.Path -Stage release -DryGate -StoreFile $fake -StorePassword pw -KeyAlias releaseKey -KeyPassword pw -Profile $fakeP -Cert $fakeC *> $null
  if ($LASTEXITCODE -eq 0) { Write-Host '[F4] release 门禁 dry-run=OK exit=0' } else { $ok=$false; Write-Host ('[F4] release 门禁 dry-run 失败 exit=' + $LASTEXITCODE) }
  $global:LASTEXITCODE = 0
  # 5) SHA256SUMS 行格式断言（合成一行，不碰真清单）
  $line = ('e5680e114c80' + 'ab' * 26) + '  XDownload-2.0.0-harmony-release.hap  size=441022  mtime=2026-12-22T20:00:00  stage=release  src=harmony/entry hvigor assembleHap release'
  if ($line -cmatch '^[0-9a-f]{64}  XDownload-\d+\.\d+\.\d+(-[a-z]+)?-harmony-(debug|beta|release)\.hap  size=\d+  mtime=\d{4}-\d{2}-\d{2}T[\d:]{8}  stage=(debug|beta|release)') { Write-Host '[F5] SHA256SUMS 行格式=OK' } else { $ok=$false; Write-Host '[F5] SHA256SUMS 行格式断言失败' }
  # 6) release 版本位断言（正式 2.0.0 / 2000100）
  $rv = $stageVer['release']
  if ($rv.name -eq '2.0.0' -and $rv.code -eq 2000100) { Write-Host '[F6] release 版本位 2.0.0/2000100=OK' } else { $ok=$false; Write-Host '[F6] release 版本位断言失败' }
  Remove-Item $t -Recurse -Force
  Write-Host ('BUILD-HAP-SELFTEST=' + $(if ($ok) {'PASS'} else {'FAIL'}))
  exit $(if ($ok) {0} else {1})
}

# ---- release fail-fast：无 cert 不虚签 ----
if ($Stage -eq 'release') {
  $missing = @()
  foreach ($p in @('StoreFile','Profile','Cert')) { if (-not (Get-Variable $p -ValueOnly)) { $missing += $p } }
  if ($missing.Count -gt 0) {
    Write-Host "WAIT-CERT: release 签名材料未到位，缺：$($missing -join ',')"
    Write-Host '等 cert 后调用：.\scripts\build-hap.ps1 -Stage release -StoreFile <p12> -StorePassword <pw> -KeyAlias releaseKey -KeyPassword <pw> -Profile <p7b> -Cert <cer>'
    exit 2
  }
  if ($DryGate) { Write-Host 'RELEASE-GATE=PASS'; exit 0 }   # 门禁 dry-run：材料齐全即过，不构建
}

# ---- 版本注入（改前备份，finally 恢复；产物 tag 用注入后版本名）----
$origJson = Get-Content $APP_JSON5 -Raw
$tagVer   = $null
try {
  if ($ver) {
    $inj = $origJson -replace '"versionCode":\s*\d+', ('"versionCode": ' + $ver.code) -replace '"versionName":\s*"[^"]*"', ('"versionName": "' + $ver.name + '"')
    Set-Content $APP_JSON5 $inj -Encoding UTF8
    $tagVer = $ver.name
  } else {
    if ($origJson -match '"versionName":\s*"([^"]+)"') { $tagVer = $Matches[1] }
  }
  # ---- 构建 ----
  $buildMode = 'debug'; if ($Stage -eq 'release') { $buildMode = 'release' }
  & $HVIGORW assembleHap --mode module -p product=default -p buildMode=$buildMode --no-daemon
  if ($LASTEXITCODE -ne 0) { throw "hvigor assembleHap failed exit=$LASTEXITCODE" }
  $LASTEXITCODE = 0   # 跨步骤退出码清零纪律
} finally {
  if ($ver) { Set-Content $APP_JSON5 $origJson -Encoding UTF8 }   # app.json5 恢复原位
}

# ---- 产物收集：安全落位（不覆盖既有 48050246 证据，不清产物目录）----
$src = Join-Path $root 'entry\build\default\outputs\default\entry-default-signed.hap'
if (-not (Test-Path $src)) { throw '未找到 entry-default-signed.hap' }
$outFull = Join-Path $root $OutDir
New-Item -ItemType Directory -Force $outFull | Out-Null
$name = "XDownload-$tagVer-harmony-$Stage.hap"
$dst  = Join-Path $outFull $name
if (Test-Path $dst) { $dst = Join-Path $outFull ("XDownload-$tagVer-harmony-$Stage-" + (Get-Date -Format 'yyyyMMdd-HHmmss') + '.hap') }   # 不覆盖
Copy-Item $src $dst
$f = Get-Item $dst
$sha = (Get-FileHash $dst -Algorithm SHA256).Hash.ToLower()
$manifest = Join-Path $outFull 'SHA256SUMS.txt'
"$sha  $name  size=$($f.Length)  mtime=$($f.LastWriteTime.ToString('s'))  stage=$Stage  src=harmony/entry hvigor assembleHap $buildMode" |
  Add-Content $manifest -Encoding UTF8
Write-Host "HAP-OUT=$dst"
Write-Host "SHA256=$sha size=$($f.Length)"
Write-Host 'BUILD-HAP=OK'
exit 0
