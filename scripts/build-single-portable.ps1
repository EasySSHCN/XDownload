# R-20261129-001 真单进程便携版构建：
# 产物 = XDownload-<ver>-portable.exe（Go 引擎本体，含 WebUI/WebView2 窗口/托盘，
# 无 Tauri 壳、无 xdownload-core.exe 子进程），输出到 ..\dist\v<ver>\。
# 用法: .\build-single-portable.ps1 [-Version 1.1.10] [-SkipTests] [-ExtraPubKeysHex "hex;hex"]
param(
  [string]$Version = "1.1.10",
  [switch]$SkipTests,
  # R-20261208-001 换钥双验过渡：手动追加包签名验签公钥（分号分隔 hex，可多个）。
  # 缺省时自动检测 secrets\keys\public.key（新钥，gitignored）与 scripts\keys\public.key
  # （旧钥）双键齐备则自动注入 PubKeysHex="旧;新"。
  [string]$ExtraPubKeysHex = "",
  # R-20261205-016 瘦身评估（默认关）：UPX --best --lzma 压缩主 exe。
  # 实测 30.26MB → 7.92MB（26%），但 UPX 壳易触发杀软启发式误报，
  # 是否随正式发布启用属产品决策；打包发生在 Ed25519 签名之前（签字按压缩后字节）。
  [switch]$Pack,
  [string]$UpxPath = ""
)
$ErrorActionPreference = "Stop"
$root = Split-Path $PSScriptRoot -Parent   # 甲迁移 2026-12-08: 单仓上提后 scripts 父=仓库根（原两级上=外层根口径作废）        # XDownload/
$goDir = Split-Path $PSScriptRoot -Parent                            # 本仓库根（Go）
$distDir = Join-Path $root "dist\v$Version"
$env:Path = "C:\Users\dev\sdk\go1.25.0\bin;" + $env:Path
$env:GOTOOLCHAIN = "auto"
$env:CGO_ENABLED = "0"
$stamp = Get-Date -Format "yyyyMMddHHmmss"
$pub = ""
$pubFile = Join-Path $PSScriptRoot "keys\public.key"
if (Test-Path $pubFile) { $pub = ([IO.File]::ReadAllText($pubFile)).Trim() }

# R-20261208-001 包签名换钥双验过渡（LB 2026-12-08 批复）：
# 旧公钥 = scripts\keys\public.key（git 跟踪）；新公钥 = secrets\keys\public.key（gitignored）。
# 两键齐备 → 注入 PubKeysHex="旧;新"（客户端任一通过即 PASS，新旧签名包并存窗口）；
# 新钥缺失 → 维持现状单值注入（向后兼容，存量构建零破坏）。
# -ExtraPubKeysHex 可手动叠加/覆盖缺失钥（分号分隔 hex，去重后参与拼接）。
$newPub = ""
$newPubFile = Join-Path $goDir "secrets\keys\public.key"
if (Test-Path $newPubFile) { $newPub = ([IO.File]::ReadAllText($newPubFile)).Trim() }
$allPubKeys = @()
foreach ($k in @($pub, $newPub) + @(($ExtraPubKeysHex -split ';') | ForEach-Object { $_.Trim() } | Where-Object { $_ })) {
  if ($k -and $allPubKeys -notcontains $k) { $allPubKeys += $k }
}
$pubKeys = ""
if ($allPubKeys.Count -gt 1) { $pubKeys = ($allPubKeys -join ';') }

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
  # R-20261208-001：多钥注入 PubKeysHex（客户端多公钥任一通过即 PASS）；
  # 单钥回退 PubKeyHex 注入（现状行为不变）。
  if ($pubKeys) {
    $ld += " -X github.com/xdownload/xdownload/internal/update.PubKeysHex=$pubKeys"
    Write-Host "注入多公钥验签 PubKeysHex（$($allPubKeys.Count) 把钥，双验过渡）"
  } elseif ($allPubKeys.Count -eq 1) {
    $ld += " -X github.com/xdownload/xdownload/internal/update.PubKeyHex=$($allPubKeys[0])"
  }
  New-Item -ItemType Directory -Force $distDir | Out-Null
  $out = Join-Path $distDir ("XDownload-$Version-portable.exe")
  go build -trimpath -ldflags $ld -o $out ./cmd/XDownload
  go build -trimpath -ldflags "-s -w" -o (Join-Path $distDir "xdownload-api.exe") ./cmd/XDownload-api
  go build -trimpath -ldflags "-s -w" -o (Join-Path $goDir "xd-tools.exe") ./cmd/xd-tools
}

# R-20261205-016 瘦身评估（-Pack 显式开启）：先压缩后签名，签名覆盖压缩后字节。
if ($Pack) {
  Step "4b/5 UPX 压缩主 exe（--best --lzma）" {
    Set-Location $goDir
    $exe0 = Join-Path $distDir ("XDownload-$Version-portable.exe")
    $upx = $UpxPath
    if (-not $upx -or -not (Test-Path $upx)) {
      $cand = Join-Path $goDir "tools\upx.exe"
      if (Test-Path $cand) { $upx = $cand } else {
        $cmd = Get-Command upx -ErrorAction SilentlyContinue
        if ($cmd) { $upx = $cmd.Source }
      }
    }
    if (-not $upx -or -not (Test-Path $upx)) { throw "UPX 未找到：放 tools\upx.exe、装 PATH，或用 -UpxPath 指定" }
    $before = (Get-Item $exe0).Length
    & $upx --best --lzma $exe0 | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "UPX 压缩失败" }
    $after = (Get-Item $exe0).Length
    Write-Host ("UPX: {0:N2} MB → {1:N2} MB（{2:N1}%）" -f ($before/1MB), ($after/1MB), ($after*100.0/$before))
  }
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
