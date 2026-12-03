# R-20261129-001 真单进程便携版构建：
# 产物 = XDownload-<ver>-portable.exe（Go 引擎本体，含 WebUI/WebView2 窗口/托盘，
# 无 Tauri 壳、无 xdownload-core.exe 子进程），输出到 ..\dist\v<ver>\。
# 用法: .\build-single-portable.ps1 [-Version 1.1.10] [-SkipTests]
param(
  [string]$Version = "1.1.10",
  [switch]$SkipTests
)
$ErrorActionPreference = "Stop"
$root = Split-Path (Split-Path $PSScriptRoot -Parent) -Parent        # XDownload/
$goDir = Split-Path $PSScriptRoot -Parent                            # 本仓库根（Go）
$distDir = Join-Path $root "dist\v$Version"
$env:Path = "C:\Users\ZhenAn\sdk\go1.25.0\bin;" + $env:Path
$env:GOTOOLCHAIN = "auto"
$env:CGO_ENABLED = "0"
$stamp = Get-Date -Format "yyyyMMddHHmmss"
$pub = ""
$pubFile = Join-Path $PSScriptRoot "keys\public.key"
if (Test-Path $pubFile) { $pub = ([IO.File]::ReadAllText($pubFile)).Trim() }

function Step($name, $block) {
  Write-Host "==> $name" -ForegroundColor Cyan
  & $block
  if ($LASTEXITCODE -ne 0 -and $null -ne $LASTEXITCODE) { throw "步骤失败: $name" }
}

Step "1/5 同步 UI（web\dist → internal\webui\dist，缓存戳）" {
  Remove-Item (Join-Path $goDir "internal\webui\dist") -Recurse -Force -ErrorAction SilentlyContinue
  Copy-Item -Recurse (Join-Path $goDir "web\dist") (Join-Path $goDir "internal\webui\dist")
  Copy-Item (Join-Path $goDir "internal\i18n\locales\*.json") (Join-Path $goDir "internal\webui\dist\locales\") -Force
  $idx = Join-Path $goDir "internal\webui\dist\index.html"
  $html = [IO.File]::ReadAllText($idx, [Text.Encoding]::UTF8)
  $html = [regex]::Replace($html, 'app\.(css|js)\?v=[\w.\-]+', ('app.$1?v=' + $Version + '.' + $stamp))
  $html = $html.Replace('href="app.css"', ('href="app.css?v=' + $Version + '.' + $stamp + '"'))
  $html = $html.Replace('src="app.js"', ('src="app.js?v=' + $Version + '.' + $stamp + '"'))
  [IO.File]::WriteAllText($idx, $html, [Text.UTF8Encoding]::new($false))
}

Step "2/5 构建校验 go build ./..." {
  Set-Location $goDir
  go build ./...
}

if (-not $SkipTests) {
  Step "3/5 单元测试 internal/..." {
    Set-Location $goDir
    go test ./internal/...
  }
}

Step "4/5 构建单进程便携 exe" {
  Set-Location $goDir
  $ld = "-s -w -H=windowsgui -X main.version=v$Version"
  if ($pub) { $ld += " -X github.com/xdownload/xdownload/internal/update.PubKeyHex=$pub" }
  New-Item -ItemType Directory -Force $distDir | Out-Null
  $out = Join-Path $distDir ("XDownload-$Version-portable.exe")
  go build -trimpath -ldflags $ld -o $out ./cmd/XDownload
  go build -trimpath -ldflags "-s -w" -o (Join-Path $distDir "xdownload-api.exe") ./cmd/XDownload-api
  go build -trimpath -ldflags "-s -w" -o (Join-Path $goDir "xd-tools.exe") ./cmd/xd-tools
}

Step "5/5 签名 + SHA256SUMS" {
  $exe = Join-Path $distDir ("XDownload-$Version-portable.exe")
  if (-not (Test-Path $exe)) { throw "产物不存在" }
  # P0-SEC-20261203：私钥已移出 git（secrets/ 不入库），旧位置仅作过渡兜底
  $privKey = Join-Path $goDir "secrets\keys\private.key"
  if (-not (Test-Path $privKey)) { $privKey = Join-Path $PSScriptRoot "keys\private.key" }
  if ((Test-Path $privKey) -and (Test-Path (Join-Path $goDir "xd-tools.exe"))) {
    & (Join-Path $goDir "xd-tools.exe") sign $exe $privKey
    if ($LASTEXITCODE -ne 0) { throw "签名失败" }
    Write-Host "Ed25519 签名完成"
  } else {
    Write-Host "无 secrets/keys/private.key，跳过签名" -ForegroundColor Yellow
  }
  Set-Location $distDir
  # SUMS-FIX-20261202：不含自身（自引用哈希无意义，v1.2.8 前曾误包含）
  $lines = Get-ChildItem -File | Where-Object { $_.Name -ne 'SHA256SUMS.txt' } | ForEach-Object {
    $h = (Get-FileHash $_.FullName -Algorithm SHA256).Hash.ToLower()
    "$h  $($_.Name)"
  }
  [IO.File]::WriteAllLines((Join-Path $distDir "SHA256SUMS.txt"), $lines, [Text.UTF8Encoding]::new($false))
}

Write-Host ""
Write-Host "单进程便携版构建完成 ✓ v$Version → $distDir" -ForegroundColor Green
