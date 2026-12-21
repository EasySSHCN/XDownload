# H-09：本地 Docker 镜像构建包装（CI 构建单列，不占主链）
# 用法：pwsh scripts/build-docker-image.ps1 [-Version 1.4.20] [-Tag xdownload:v1.4.20]
# 行为：docker 不可用 → 打印 SKIP-DOCKER，exit 0（不阻断 CI）。
param(
    [string]$Version = "",
    [string]$Tag = ""
)

$ErrorActionPreference = "Stop"
$repoRoot = Split-Path -Parent $PSScriptRoot

# 版本基线：缺省读 desktop/src-tauri/tauri.conf.json 的 version（与主链同源）
if (-not $Version) {
    $conf = Join-Path $repoRoot "desktop/src-tauri/tauri.conf.json"
    if (Test-Path $conf) {
        $raw = Get-Content $conf -Raw
        if ($raw -match '"version"\s*:\s*"([^"]+)"') { $Version = $Matches[1] }
    }
}
if (-not $Version) { $Version = "0.0.0" }
if (-not $Tag) { $Tag = "xdownload:v$Version" }

# docker 可用性探测：命令不存在 / 守护进程未起 都按 SKIP-DOCKER 处理
$dockerOk = $false
try {
    $null = & docker version --format "{{.Server.Version}}" 2>$null
    if ($LASTEXITCODE -eq 0) { $dockerOk = $true }
} catch { $dockerOk = $false }
if (-not $dockerOk) {
    Write-Output "SKIP-DOCKER (docker unavailable; image build skipped, tag would be $Tag)"
    exit 0
}

Write-Output "BUILD-DOCKER tag=$Tag version=$Version"
Push-Location $repoRoot
try {
    & docker build -t $Tag .
    $code = $LASTEXITCODE
} finally {
    Pop-Location
    $global:LASTEXITCODE = 0   # 跨步骤退出码清零（AGENTS 构建链坑位 10）
}
if ($code -ne 0) { Write-Output "DOCKER-BUILD=FAIL exit=$code"; exit $code }
Write-Output "DOCKER-BUILD=OK tag=$Tag"
exit 0
