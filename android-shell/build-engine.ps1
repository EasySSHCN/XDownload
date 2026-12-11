# XDownload Android 引擎构建：Go → app\src\main\jniLibs\arm64-v8a\libxdengine.so
# 用法：在 android-shell 目录执行  .\build-engine.ps1 [-GoRoot C:\go]
# 注意：每个 pwsh 进程独立，环境变量不跨调用保留；本脚本自带所需的 GOOS/GOARCH/CGO 设置。
# 2026-12-11 修正：默认 $GoRepo 曾拼成 <parent>\XDownload（仓库根就是 <parent>），导致 Push-Location 失败；已改为仓库根。
# 打 APK 前必须重跑本脚本：引擎 so 内嵌 internal/webui/dist，只改 web/dist 不重建 → APK 里仍是旧 WebUI（真机曾显示旧版本号）。
param(
    [string]$GoRoot = "C:\go",
    [string]$GoRepo = (Split-Path $PSScriptRoot -Parent)
)
$ErrorActionPreference = "Stop"
$env:PATH = "$GoRoot\bin;" + $env:PATH

$out = Join-Path $PSScriptRoot "app\src\main\jniLibs\arm64-v8a\libxdengine.so"
New-Item -ItemType Directory -Force -Path (Split-Path $out -Parent) | Out-Null

Push-Location $GoRepo
try {
    $env:GOOS = "android"
    $env:GOARCH = "arm64"
    $env:CGO_ENABLED = "0"
    # -checklinkname=0：github.com/wlynxg/anet（anacrolix/torrent 依赖）在 GOOS=android 下
    # 以 //go:linkname 引用 net.zoneCache；Go 1.23+ 链接器默认拒绝该 pull-linkname。
    $t0 = Get-Date
    go build -trimpath -ldflags "-s -w -checklinkname=0" -o $out .\cmd\XDownload
    if ($LASTEXITCODE -ne 0) { throw "go build (android/arm64) 失败，退出码 $LASTEXITCODE" }
} finally {
    Pop-Location
    Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED -ErrorAction SilentlyContinue
}

$f = Get-Item $out
$sha = (Get-FileHash $out -Algorithm SHA256).Hash.ToLower()
Write-Host ""
Write-Host "引擎产物: $($f.FullName)" -ForegroundColor Green
Write-Host ("大小    : {0:N1} MB ({1} bytes)   耗时 {2:N0}s" -f ($f.Length / 1MB), $f.Length, ((Get-Date) - $t0).TotalSeconds)
Write-Host "SHA-256 : $sha"
