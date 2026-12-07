# make-src-tar.ps1 —— 源码包固化补产（替代人工 tar 口径）
# 用法: powershell -ExecutionPolicy Bypass -File scripts\make-src-tar.ps1 [-Version 1.2.9]
# 口径来源: 人工补产习惯（tar=工作区打包排除 .git/bin/desktop/releases/reqpool/顶层exe/*.bak-*）
# 新增排除: graft/（Trail-Code 图谱本地缓存，2026-12-05 接入）、.trail/（learnings）
# 产物: <root>\dist\v<Version>\XDownload-src-<Version>.tar.gz（对齐 release.ps1 白名单 8 件套命名）
param(
    [string]$Version = ""
)

$ErrorActionPreference = 'Stop'
$root = Split-Path (Split-Path $PSScriptRoot -Parent) -Parent   # XDownload\ 外层工作区

# 版本默认读 desktop\src-tauri\tauri.conf.json（与 release-check.ps1 同源）
if (-not $Version) {
    $conf = Join-Path $root "desktop\src-tauri\tauri.conf.json"
    if (-not (Test-Path $conf)) { throw "未找到 $conf，请用 -Version 显式指定" }
    $j = Get-Content $conf -Raw -Encoding UTF8 | ConvertFrom-Json
    $Version = $j.version
    Write-Host "  版本自 tauri.conf.json 读取: $Version"
}

$outDir = Join-Path $root "dist\v$Version"
New-Item -ItemType Directory -Force $outDir | Out-Null
$out = Join-Path $outDir "XDownload-src-$Version.tar.gz"
if (Test-Path $out) { Remove-Item $out -Force }

# 排除清单（相对打包根）。graft/ 与 .trail/ 是 Trail-Code 本地缓存/学习库，禁入发布物。
$ex = @(
    '--exclude', 'desktop',
    '--exclude', 'bin',
    '--exclude', 'releases',
    '--exclude', 'media-dev',
    '--exclude', 'dist',
    '--exclude', 'backups',
    '--exclude', 'backup-*',
    '--exclude', '*.zip',
    '--exclude', 'XDownload/reqpool',
    '--exclude', 'XDownload/.git',
    '--exclude', 'XDownload/graft',
    '--exclude', 'XDownload/.trail',
    '--exclude', '*/node_modules',
    '--exclude', '*/target',
    '--exclude', '*.bak-*',
    '--exclude', 'XDownload/secrets',
    '--exclude', '*/.idea',
    '--exclude', '*/.vscode'
)
$topExe = @(Get-ChildItem $root -File -Filter "*.exe" -ErrorAction SilentlyContinue)
if ($topExe.Count) {
    Write-Host "  顶层 exe 将被 --exclude *.exe 排除: $($topExe.Name -join ', ')"
    $ex += @('--exclude', '*.exe')
}

Write-Host "  打包根: $root"
tar -czf $out -C $root @ex .
if ($LASTEXITCODE -ne 0) { throw "tar 失败 (exit $LASTEXITCODE)" }

# 体积硬门禁（Gitee/OTA 附件体量护栏）
$szMB = [math]::Round((Get-Item $out).Length / 1MB, 1)
if ($szMB -gt 200) { throw "源码包 ${szMB}MB 超 200MB 上限——检查排除清单是否漏了新增大目录" }

$entries = (tar -tzf $out | Measure-Object).Count
Write-Host ""
Write-Host "  产物: $out ($szMB MB, $entries 条目)" -ForegroundColor Green
Write-Host "  前几条目抽查（确认 graft/.trail/desktop 未混入）:" 
tar -tzf $out | Select-Object -First 8 | ForEach-Object { Write-Host "    $_" }
$leak = tar -tzf $out | Where-Object { $_ -match '(^|/)(graft|\.trail|reqpool)/' }
if ($leak) { throw "LEAK GATE FAILED: 源码包混入禁入目录: $($leak | Select-Object -First 5)" }
Write-Host "  泄漏门禁: graft/.trail/reqpool 零混入 ✓" -ForegroundColor Green
