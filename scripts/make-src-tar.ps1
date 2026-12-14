# make-src-tar.ps1 —— 源码包固化补产（替代人工 tar 口径）
# 用法: powershell -ExecutionPolicy Bypass -File scripts\make-src-tar.ps1 [-Version 1.2.9]
# 口径来源: 人工补产习惯（tar=工作区打包排除 .git/bin/desktop/releases/reqpool/顶层exe/*.bak-*）
# 新增排除: graft/（Trail-Code 图谱本地缓存，2026-12-05 接入）、.trail/（learnings）
# 产物: <root>\dist\v<Version>\XDownload-src-<Version>.tar.gz（对齐 release.ps1 白名单 8 件套命名）
param(
    [string]$Version = ""
)

$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent   # 甲迁移 2026-12-08: 单仓上提后 scripts 父=仓库根（原两级上=外层根口径作废）   # XDownload\ 外层工作区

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
    '--exclude', './reqpool',
    '--exclude', './.git',
    '--exclude', './graft',
    '--exclude', './.trail',
    '--exclude', '*/node_modules',
    '--exclude', '*/target',
    '--exclude', '*.bak-*',
    '--exclude', './secrets',
    '--exclude', '*/.idea',
    '--exclude', '*/.vscode',
      '--exclude', './android-shell/build',
      '--exclude', './android-shell/.gradle',
      '--exclude', './android-shell/.kotlin',
      '--exclude', './harmony/.hvigor',
      '--exclude', './harmony/.idea',
      '--exclude', './harmony/.sign',
      '--exclude', './软件端',
      '--exclude', './网关端',
      '--exclude', './网站端',
      '--exclude', './harmony/verify',
      '--exclude', './android-shell/verify',
      '--exclude', 'private.key'   # P0-SEC: 签名私钥禁入发布物（public.key 保留入库）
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
$leak = $tar | Where-Object { $_ -match '(^|/)(graft|\.trail|reqpool|secrets)/|private\.key' };
if ($leak) { throw "LEAK GATE FAILED: 源码包混入禁入目录/私钥: $($leak | Select-Object -First 5)" }
Write-Host "  泄漏门禁: graft/.trail/reqpool 零混入 ✓" -ForegroundColor Green
