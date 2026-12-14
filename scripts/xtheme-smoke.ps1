<#
.SYNOPSIS
  xtheme-smoke.ps1 - 皮肤包安装冒烟判据（《XDownload 软件开发手册》§11 M3 / §13 判据项）。

.DESCRIPTION
  用**真实 API**（internal/ui/xtheme 的 Install/List/Remove）跑一遍完整生命周期，不复制实现：
    1) 造包：临时 zip = theme.json（13 键白名单内的 4 个 token）+ assets/dot.png（生成的真 1x1 PNG）
    2) install        装包应成功
    3) list           枚举里应出现该 id
    4) reinstall      同 id 再装应被拒（ErrAlreadyInstalled）
    5) remove         卸载应成功
    6) list-empty     卸载后 themes/ 应为空

  驱动器是 internal/ui/xtheme/smoke_helper_test.go 的 TestXthemeSmokeHelper：
  internal 包不允许仓库外（%TEMP% 临时程序）import，故用一次性测试调用真实 API；
  参数经环境变量传入，只在脚本设置时执行，常规 `go test ./...` 直接 Skip。

  输出（只认 stdout 标记串 + 退出码）：
    XTHEME step=<install|list|reinstall|remove|list-empty> result=PASS|FAIL <reason>
    XTHEME-SMOKE=PASS  exit 0  五步全 PASS 且 go test 退出码 0
    XTHEME-SMOKE=FAIL  exit 1  任一步 FAIL / 驱动器未跑通

.PARAMETER DataDir
  临时 dataDir（皮肤包落位 <DataDir>\themes\<id>）。省略则自建于 %TEMP%\xd-xtheme-smoke-<guid>\data
  并在退出前删除；显式传入时只清理本脚本写入的 themes/ 与 zip，不删用户目录本身。

.PARAMETER SelfTest
  造一个缺 theme.json 的非法包，断言冒烟给出 FAIL（XTHEME-SMOKE=FAIL + exit 1），验证负向分支与清理。

.NOTES
  离线：go test 只依赖标准库与仓库内包，不联网、不装工具、不碰真机（禁 adb/hdc）、不改生产代码；
  进程只等/杀自己起的 go 进程（WaitForExit 超时才 Kill），临时目录按自身 guid 精确清理。
#>
param(
  [string]$DataDir = '',
  [switch]$SelfTest
)

$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
$pkgPath = './internal/ui/xtheme/'

$order = @('install', 'list', 'reinstall', 'remove', 'list-empty')

function Invoke-Captured {
  <#
    运行外部命令并同时拿 stdout/stderr 与退出码。
    不用 2>&1（EAP=Stop 下原生命令 stderr 会变成 ErrorRecord 抛异常），
    也不用 Start-Process -PassThru 的 ExitCode（必须先 WaitForExit 才可靠）。
  #>
  param([string]$File, [string]$ArgLine, [string]$WorkDir, [hashtable]$Env, [int]$TimeoutMs = 300000)

  $psi = New-Object System.Diagnostics.ProcessStartInfo
  $psi.FileName = $File
  $psi.Arguments = $ArgLine
  $psi.WorkingDirectory = $WorkDir
  $psi.UseShellExecute = $false
  $psi.RedirectStandardOutput = $true
  $psi.RedirectStandardError = $true
  $psi.CreateNoWindow = $true
  if ($Env) { foreach ($k in $Env.Keys) { $psi.EnvironmentVariables[$k] = [string]$Env[$k] } }
  $p = New-Object System.Diagnostics.Process
  $p.StartInfo = $psi
  [void]$p.Start()
  $so = $p.StandardOutput.ReadToEndAsync()
  $se = $p.StandardError.ReadToEndAsync()
  if (-not $p.WaitForExit($TimeoutMs)) {
    try { $p.Kill() } catch { }
    try { [void]$p.WaitForExit(5000) } catch { }
    return [pscustomobject]@{ ExitCode = -1; StdOut = ''; StdErr = 'timeout'; TimedOut = $true }
  }
  $p.WaitForExit()
  return [pscustomobject]@{ ExitCode = $p.ExitCode; StdOut = $so.Result; StdErr = $se.Result; TimedOut = $false }
}

function New-Png1x1 {
  # 生成真正的 1x1 PNG（不依赖仓库资产，也不联网）。
  Add-Type -AssemblyName System.Drawing -ErrorAction Stop
  $bmp = New-Object System.Drawing.Bitmap 1, 1
  try {
    $bmp.SetPixel(0, 0, [System.Drawing.Color]::FromArgb(255, 139, 92, 246))
    $ms = New-Object System.IO.MemoryStream
    try {
      $bmp.Save($ms, [System.Drawing.Imaging.ImageFormat]::Png)
      return , $ms.ToArray()
    } finally { $ms.Dispose() }
  } finally { $bmp.Dispose() }
}

function New-Xtheme {
  <#
    造 .xtheme（zip）。$ThemeJson 为 $null 时造"缺 theme.json"的非法包（-SelfTest 用）。
    只写根 theme.json 与平铺 assets/<name>，与 docs/xtheme-spec.md §1/§5 一致。
  #>
  param([string]$Path, [string]$ThemeJson, [byte[]]$Png, [string]$PngName = 'dot.png')

  Add-Type -AssemblyName System.IO.Compression -ErrorAction Stop
  if (Test-Path -LiteralPath $Path) { Remove-Item -LiteralPath $Path -Force }
  $fs = [System.IO.File]::Open($Path, [System.IO.FileMode]::CreateNew)
  try {
    $az = New-Object System.IO.Compression.ZipArchive($fs, [System.IO.Compression.ZipArchiveMode]::Create)
    try {
      if ($PSBoundParameters.ContainsKey('ThemeJson') -and $ThemeJson) {
        $bytes = (New-Object System.Text.UTF8Encoding($false)).GetBytes($ThemeJson)
        $e = $az.CreateEntry('theme.json', [System.IO.Compression.CompressionLevel]::Optimal)
        $s = $e.Open()
        try { $s.Write($bytes, 0, $bytes.Length) } finally { $s.Dispose() }
      }
      if ($null -ne $Png) {
        $e2 = $az.CreateEntry(('assets/' + $PngName), [System.IO.Compression.CompressionLevel]::Optimal)
        $s2 = $e2.Open()
        try { $s2.Write($Png, 0, $Png.Length) } finally { $s2.Dispose() }
      }
    } finally { $az.Dispose() }
  } finally { $fs.Dispose() }
}

# ---------------------------------------------------------------------------
# 1) 工作目录与造包
# ---------------------------------------------------------------------------
$autoTemp = $false
if ([string]::IsNullOrWhiteSpace($DataDir)) {
  $work = Join-Path $env:TEMP ('xd-xtheme-smoke-' + [guid]::NewGuid().ToString('N'))
  New-Item -ItemType Directory -Path $work -Force | Out-Null
  $dataRoot = Join-Path $work 'data'
  $autoTemp = $true
} else {
  $dataRoot = if ([System.IO.Path]::IsPathRooted($DataDir)) { $DataDir } else { Join-Path $repo $DataDir }
  $work = $dataRoot
  New-Item -ItemType Directory -Path $dataRoot -Force | Out-Null
}
New-Item -ItemType Directory -Path $dataRoot -Force | Out-Null

$themeID = 'smoke-aurora'
$zipPath = Join-Path $work ($(if ($SelfTest) { 'bad.xtheme' } else { 'smoke.xtheme' }))
$png = New-Png1x1
$themeJson = $null
if (-not $SelfTest) {
  $themeJson = @'
{"schemaVersion":1,"id":"smoke-aurora","name":{"zh-CN":"冒烟极光","zh-TW":"冒煙極光","en":"Smoke Aurora","ko":"스모크 오로라"},"author":"xtheme-smoke","version":"1.0.0","minAppVersion":"1.4.0","tokens":{"--xd-primary":"#8b5cf6","--xd-accent":"rgb(34,197,94)","--xd-bg":"#0f1115","--xd-surface":"rgba(23,26,32,0.92)"},"assets":["dot.png"]}
'@
}
New-Xtheme -Path $zipPath -ThemeJson $themeJson -Png $png
$zipBytes = [System.IO.File]::ReadAllBytes($zipPath)
$zipSha = (Get-FileHash -LiteralPath $zipPath -Algorithm SHA256).Hash.ToLower()
Write-Output ("XTHEME pkg={0} bytes={1} sha256={2} theme_json={3} assets={4} selftest={5}" -f (Split-Path -Leaf $zipPath), $zipBytes.Length, $zipSha, (-not [bool]$SelfTest), ($png.Count -gt 0), [bool]$SelfTest)

# ---------------------------------------------------------------------------
# 2) 驱动真实 API（go test -run TestXthemeSmokeHelper）
# ---------------------------------------------------------------------------
$verdicts = @{}
$reasons = @{}
$notes = New-Object System.Collections.Generic.List[string]
$goCmd = Get-Command 'go' -ErrorAction SilentlyContinue
$goExit = -1
if ($null -eq $goCmd) {
  Write-Output 'XTHEME driver=MISSING reason=go-not-found'
} else {
  $envMap = @{
    'XTHEME_SMOKE_ZIP'     = $zipPath
    'XTHEME_SMOKE_DATADIR' = $dataRoot
    'XTHEME_SMOKE_APPVER'  = '1.4.19'
    'XTHEME_SMOKE_ID'      = $themeID
  }
  $argLine = ('test -run TestXthemeSmokeHelper -count=1 -v ' + $pkgPath)
  $r = Invoke-Captured -File $goCmd.Source -ArgLine $argLine -WorkDir $repo -Env $envMap -TimeoutMs 300000
  $goExit = $r.ExitCode
  $merged = @()
  $merged += ($r.StdOut -split "`r?`n")
  $merged += ($r.StdErr -split "`r?`n")
  foreach ($line in $merged) {
    if (-not $line) { continue }
    if ($line -match '^XTHEME-STEP=(\S+)\s+result=(PASS|FAIL)(?:\s+reason=(.*))?$') {
      $verdicts[$Matches[1]] = $Matches[2]
      if ($Matches.Count -ge 4) { $reasons[$Matches[1]] = $Matches[3] }
      continue
    }
    if ($line -match '^XTHEME-NOTE=(.*)$') { $notes.Add($Matches[1]); continue }
    if ($line -match '^(--- FAIL|FAIL\s|panic:|#\s)') { $notes.Add($line.Trim()) }
  }
}

# ---------------------------------------------------------------------------
# 3) 输出与判定
# ---------------------------------------------------------------------------
$allPass = ($goExit -eq 0)
foreach ($name in $order) {
  $v = $verdicts[$name]
  if (-not $v) { $v = 'FAIL' }
  $reason = $reasons[$name]
  if ($v -eq 'PASS') {
    Write-Output ("XTHEME step={0} result=PASS" -f $name)
  } else {
    if (-not $reason) { $reason = if ($goExit -eq 0) { 'not-reported' } else { ("driver-exit=" + $goExit) } }
    Write-Output ("XTHEME step={0} result=FAIL reason={1}" -f $name, $reason)
    $allPass = $false
  }
}
foreach ($n in $notes) { Write-Output ("XTHEME note={0}" -f $n) }
Write-Output ("XTHEME driver=go-test run=TestXthemeSmokeHelper exit={0}" -f $goExit)

$pass = ($allPass -and $goExit -eq 0)

# ---------------------------------------------------------------------------
# 4) 清理（只按自身 guid 精确路径）
# ---------------------------------------------------------------------------
$cleanTarget = if ($autoTemp) { $work } else { $null }
if ($null -ne $cleanTarget -and (Test-Path -LiteralPath $cleanTarget)) {
  for ($i = 0; $i -lt 5; $i++) {
    try { Remove-Item -LiteralPath $cleanTarget -Recurse -Force -ErrorAction Stop; break }
    catch { Start-Sleep -Milliseconds 200 }
  }
}
$themesDir = Join-Path $dataRoot 'themes'
if ($null -eq $cleanTarget) {
  # 显式 -DataDir：只回收本脚本写入的 zip 与（空）themes/，不删用户目录本身
  if (Test-Path -LiteralPath $zipPath) { Remove-Item -LiteralPath $zipPath -Force -ErrorAction SilentlyContinue }
  if (Test-Path -LiteralPath $themesDir) {
    $left = @(Get-ChildItem -LiteralPath $themesDir -Force -ErrorAction SilentlyContinue)
    if ($left.Count -eq 0) { Remove-Item -LiteralPath $themesDir -Force -ErrorAction SilentlyContinue }
  }
}
$cleanupOk = if ($null -ne $cleanTarget) {
  -not (Test-Path -LiteralPath $cleanTarget)
} else {
  (-not (Test-Path -LiteralPath $zipPath)) -and (-not (Test-Path -LiteralPath $themesDir))
}
Write-Output ("XTHEME cleanup={0} temp={1}" -f $(if ($cleanupOk) { 'OK' } else { 'FAIL' }), $(if ($null -ne $cleanTarget) { $cleanTarget } else { $dataRoot }))

if ($SelfTest) {
  if (-not $pass) {
    Write-Output 'XTHEME-SELFTEST=OK reason=invalid-package-detected-as-FAIL'
  } else {
    Write-Output 'XTHEME-SELFTEST=FAIL reason=invalid-package-not-rejected'
  }
  Write-Output 'XTHEME-SMOKE=FAIL'
  exit 1
}

if ($pass) {
  Write-Output 'XTHEME-SMOKE=PASS'
  exit 0
}
Write-Output 'XTHEME-SMOKE=FAIL'
exit 1
