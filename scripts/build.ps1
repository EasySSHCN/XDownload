# XDownload 一键构建链 v2（固化 2026-11-27 基线全部经验）
# 用法: .\build.ps1 [-Sign] [-Deploy]
# 经验固化:
#   1) 所有非 ASCII 文件操作一律 [IO.File] UTF-8 严格读写（禁 Set-Content）
#   2) 资源引用加时间戳缓存破坏（?v=yyyyMMddHHmmss）
#   3) 核心构建后必须 cargo 重建（嵌入新核心）；目标 exe 被占用时立即报错
#   4) 部署只替换 exe，不清空用户数据目录（config/core/webview2-data）
#   5) 部署前 JS 语法校验 (node --check) + 嵌入标记校验
param(
  [string]$Version = "v1.0.0-beta",
  [switch]$Sign,
  [switch]$Deploy
)
$ErrorActionPreference = "Stop"
$root = Split-Path (Split-Path $PSScriptRoot -Parent) -Parent  # XDownload/
$goDir = Join-Path $root "xdownload"
$tauriDir = Join-Path $root "desktop\src-tauri"
$dest = "P:\Program Files (x86)\XDownload"  # 正式安装路径（原临时目录 Desktop\XDownload 已废弃）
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

Step "1/8 JS 语法校验" {
  node --check (Join-Path $goDir "web\dist\app.js")
  if ($LASTEXITCODE -ne 0) { throw "app.js 语法错误（禁止部署）" }
}

Step "2/8 同步 UI（UTF-8 + 时间戳缓存破坏）" {
  Remove-Item (Join-Path $goDir "internal\webui\dist") -Recurse -Force -ErrorAction SilentlyContinue
  Copy-Item -Recurse (Join-Path $goDir "web\dist") (Join-Path $goDir "internal\webui\dist")
  Copy-Item (Join-Path $goDir "internal\i18n\locales\*.json") (Join-Path $goDir "internal\webui\dist\locales\") -Force
  $idx = Join-Path $goDir "internal\webui\dist\index.html"
  $html = [IO.File]::ReadAllText($idx, [Text.Encoding]::UTF8)
  $html = [regex]::Replace($html, 'app\.(css|js)\?v=[\w.\-]+', ('app.$1?v=' + $Version + '.' + $stamp))
  # 无版本引用（新文件）也统一加上
  $html = $html.Replace('href="app.css"', ('href="app.css?v=' + $Version + '.' + $stamp + '"'))
  $html = $html.Replace('src="app.js"', ('src="app.js?v=' + $Version + '.' + $stamp + '"'))
  [IO.File]::WriteAllText($idx, $html, [Text.UTF8Encoding]::new($false))
}

Step "3/8 版本同步校验（软件端↔官网端，硬门禁）" {
  & (Join-Path $PSScriptRoot "check-version-sync.ps1") -Version $Version -Scope Software
  if ($LASTEXITCODE -ne 0) { throw "版本同步校验失败（禁止构建）" }
}

if (-not $env:SKIP_TESTS) {
  Step "4/8 单元测试" {
    Set-Location $goDir
    go test ./internal/core/scheduler/ ./internal/core/bt/ ./internal/rpc/ ./internal/update/
    if ($LASTEXITCODE -ne 0) { throw "测试失败" }
  }
}

Step "5/8 构建 Go 核心" {
  Set-Location $goDir
  $ld = "-s -w -H=windowsgui -X main.version=$Version"
  if ($pub) { $ld += " -X github.com/xdownload/xdownload/internal/update.PubKeyHex=$pub" }
  go build -trimpath -ldflags $ld -o (Join-Path $tauriDir "binaries\xdownload-core.exe") ./cmd/XDownload
  go build -o (Join-Path $root "xdownload-api.exe") ./cmd/XDownload-api
  go build -o (Join-Path $root "xd-tools.exe") ./cmd/xd-tools
}

Step "6/8 构建 Tauri 壳（嵌入新核心）" {
  Set-Location $tauriDir
  # cargo 把进度信息写 stderr；EAP=Stop 会误杀 → 此段临时降级
  $ErrorActionPreference = 'Continue'
  cargo build --release 2>&1 | Out-Null
  $ErrorActionPreference = 'Stop'
  if ($LASTEXITCODE -ne 0) { throw "cargo 失败（目标 exe 被占用？先关闭运行中的实例）" }
}

Step "7/8 交付校验" {
  $exe = Join-Path $tauriDir "target\release\xdownload-desktop.exe"
  if (-not (Test-Path $exe)) { throw "产物不存在" }
  $bytes = [IO.File]::ReadAllBytes($exe)
  $text = [Text.Encoding]::ASCII.GetString($bytes)
  foreach ($marker in @("xdownload.addUri", "view-settings", "titlebar", "set-dl-dir")) {
    if (-not $text.Contains($marker)) { throw "嵌入校验失败: 缺少 $marker" }
  }
  Write-Host "嵌入标记校验通过 ✓"
  if ($Sign) {
    # P0-SEC-20261203：私钥已移出 git（secrets/ 不入库），旧位置仅作过渡兜底
    $privKey = Join-Path $goDir "secrets\keys\private.key"
    if (-not (Test-Path $privKey)) { $privKey = Join-Path $PSScriptRoot "keys\private.key" }
    if (Test-Path $privKey) {
      & (Join-Path $root "xd-tools.exe") sign $exe $privKey
      Write-Host "Ed25519 签名完成"
    } else {
      Write-Host "未找到 secrets\keys\private.key，跳过签名" -ForegroundColor Yellow
    }
  }
}

if ($Deploy) {
  Step "8/8 部署（保留用户数据）" {
    if (-not (Test-Path $dest)) { New-Item -ItemType Directory -Force $dest | Out-Null }
    Copy-Item (Join-Path $tauriDir "target\release\xdownload-desktop.exe") (Join-Path $dest "xdownload.exe") -Force
    icacls $dest /reset /t /c 2>&1 | Out-Null
    Set-Location $dest
    $h = (Get-FileHash xdownload.exe -Algorithm SHA256).Hash.ToLower()
    "$h  xdownload.exe" | Set-Content xdownload.exe.sha256 -Encoding Ascii
    Write-Host ""
    Write-Host "部署完成: $dest\xdownload.exe" -ForegroundColor Green
    Write-Host "SHA-256 : $h"
    Write-Host "用户数据(config/core/webview2-data)未改动"
  }
}

Write-Host ""
Write-Host "构建完成 ✓  版本: $Version  缓存戳: $stamp" -ForegroundColor Green
