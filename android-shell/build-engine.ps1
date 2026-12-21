# XDownload Android 引擎构建：Go → app\src\main\jniLibs\arm64-v8a\libxdengine.so
# 用法：在 android-shell 目录执行  .\build-engine.ps1 [-GoRoot C:\go]
#       只校验「so 内嵌 WebUI 缓存戳」（不编译、不重写 so）： .\build-engine.ps1 -StampCheckOnly
# 注意：每个 pwsh 进程独立，环境变量不跨调用保留；本脚本自带所需的 GOOS/GOARCH/CGO 设置。
# 2026-12-11 修正：默认 $GoRepo 曾拼成 <parent>\XDownload（仓库根就是 <parent>），导致 Push-Location 失败；已改为仓库根。
# 打 APK 前必须重跑本脚本：引擎 so 内嵌 internal/webui/dist，只改 web/dist 不重建 → APK 里仍是旧 WebUI（真机曾显示旧版本号）。
# SO-STAMP-20261211（构建后自检，硬失败）：so 内嵌 index.html 里 app.css?v=<ver>.<stamp> 的 ver 段必须等于
#   desktop/src-tauri/tauri.conf.json 的 version；且 so 字节里必须真能找到 ?v=<ver>.（证明 embed 已是新 dist）。
#   不一致 → 打印 SO-STAMP=MISMATCH so=… webui=… + throw（防止「包是新的、WebUI 是旧的」再次入库）。
param(
    [string]$GoRoot = "C:\go",
    [string]$GoRepo = (Split-Path $PSScriptRoot -Parent),
    [switch]$StampCheckOnly,      # 只跑 SO-STAMP 检查：不执行 go build、不重写 so（发布前/排障用）
    [string]$WebuiIndexPath = '', # 可覆盖被测 WebUI dist 的 index.html（默认 <仓库>\internal\webui\dist\index.html）
    [string]$TauriConfPath = '',  # 可覆盖 tauri.conf.json（默认 <仓库>\desktop\src-tauri\tauri.conf.json）
    [string]$SoPath = ''          # 可覆盖被检 so（默认构建输出位 app\src\main\jniLibs\arm64-v8a\libxdengine.so）
)
$ErrorActionPreference = "Stop"

$out         = Join-Path $PSScriptRoot "app\src\main\jniLibs\arm64-v8a\libxdengine.so"
$idxPath     = if ($WebuiIndexPath) { $WebuiIndexPath } else { Join-Path $GoRepo 'internal\webui\dist\index.html' }
$confPath    = if ($TauriConfPath)  { $TauriConfPath }  else { Join-Path $GoRepo 'desktop\src-tauri\tauri.conf.json' }
$soCheckPath = if ($SoPath) { $SoPath } else { $out }

# ---------------------------------------------------------------- SO-STAMP 检查原语
function Get-WebuiStampVer {
    param([string]$IndexPath)
    if (-not (Test-Path -LiteralPath $IndexPath)) { return $null }
    $html = [IO.File]::ReadAllText($IndexPath, [Text.Encoding]::UTF8)
    # 第一个 ?v=<ver>.<stamp>：ver = 语义化 x.y.z 段，stamp = 其后 8+ 位时间戳（20261211203408）
    $m = [regex]::Match($html, '\?v=(\d+\.\d+\.\d+)\.')
    if ($m.Success) { return $m.Groups[1].Value }
    return $null
}

function Get-TauriVersion {
    param([string]$ConfPath)
    if (-not (Test-Path -LiteralPath $ConfPath)) { return $null }
    try {
        $obj = [IO.File]::ReadAllText($ConfPath, [Text.Encoding]::UTF8) | ConvertFrom-Json
        if ($obj -and $obj.version) { return [string]$obj.version }
    } catch { }
    return $null
}

function Get-SoEmbeddedStamp {
    # 从 so 里做字节搜索（Latin-1 1byte↔1char，二进制安全）：取第一个 ?v=<x.y.z>，并判定是否含目标 ?v=<ver>.
    param([string]$SoFile, [string]$TargetVer)
    $info = [pscustomobject]@{ Exists = $false; Size = 0; Ver = $null; HasTarget = $false; Error = '' }
    if (-not (Test-Path -LiteralPath $SoFile)) { $info.Error = 'so 不存在'; return $info }
    try {
        $info.Exists = $true
        $info.Size = (Get-Item -LiteralPath $SoFile).Length
        $L1 = [Text.Encoding]::GetEncoding(28591)
        $txt = $L1.GetString([IO.File]::ReadAllBytes($SoFile))
        $i = $txt.IndexOf('?v=')
        if ($i -ge 0) {
            $seg = $txt.Substring($i, [Math]::Min(40, $txt.Length - $i))
            if ($seg -match '^\?v=(\d+\.\d+\.\d+)') { $info.Ver = $Matches[1] }
        }
        if ($TargetVer) { $info.HasTarget = ($txt.IndexOf('?v=' + $TargetVer + '.') -ge 0) }
    } catch {
        $info.Error = $_.Exception.Message
    }
    return $info
}

function Assert-SoEmbeddedStamp {
    # 判据（任一不成立即硬失败）：
    #   ① internal/webui/dist/index.html 的 ?v=<ver>.<stamp> 的 ver == desktop/src-tauri/tauri.conf.json 的 version
    #   ② so 字节里能找到 ?v=<tauri version>.（证明这份 so 确实内嵌了新 dist，而不是旧 embed）
    param([string]$IndexPath, [string]$ConfPath, [string]$SoFile)
    $targetVer = Get-TauriVersion $ConfPath
    $webuiVer  = Get-WebuiStampVer $IndexPath
    $soInfo    = Get-SoEmbeddedStamp $SoFile $targetVer
    $soTxt     = if ($soInfo.Ver) { $soInfo.Ver } else { 'none' }
    $webuiTxt  = if ($webuiVer)  { $webuiVer }  else { 'none' }
    $targetTxt = if ($targetVer) { $targetVer } else { 'none' }
    $fixHint   = '先同步 web/dist → internal/webui/dist 再重建（powershell -NoProfile -File android-shell/build-engine.ps1）'

    Write-Host ("  tauri version   : {0}   ({1})" -f $targetTxt, $ConfPath)
    Write-Host ("  webui dist 戳   : {0}   ({1})" -f $webuiTxt, $IndexPath)
    Write-Host ("  so 内嵌戳       : {0}   ({1} bytes; {2})" -f $soTxt, $soInfo.Size, $SoFile)

    $why = ''
    if (-not $targetVer) {
        $why = ('无法读取 tauri.conf.json 的 version: ' + $ConfPath)
    } elseif (-not $webuiVer) {
        $why = ('WebUI dist 里找不到 ?v=<ver>.<stamp> 缓存戳: ' + $IndexPath)
    } elseif ($webuiVer -ne $targetVer) {
        $why = ('WebUI dist 缓存戳版本 {0} ≠ tauri 版本 {1}（dist 与 tauri 未同步）' -f $webuiVer, $targetVer)
    } elseif (-not $soInfo.HasTarget) {
        $why = ('so 字节里找不到 ?v={0}.（so 内嵌 WebUI 仍是旧版本戳 {1}，或 embed 未更新）' -f $targetVer, $soTxt)
    } else {
        Write-Host ("SO-STAMP=OK ver={0}" -f $targetVer) -ForegroundColor Green
        return   # 不返回值：避免调用处把布尔值打到 stdout（污染日志 grep 口径）
    }

    Write-Host ("SO-STAMP=MISMATCH so={0} webui={1} target={2}" -f $soTxt, $webuiTxt, $targetTxt) -ForegroundColor Red
    throw ("SO-STAMP 校验失败：{0}。修复：{1}" -f $why, $fixHint)
}

# ---------------------------------------------------------------- StampCheckOnly：只比对，不编译
if ($StampCheckOnly) {
    Write-Host '==> SO-STAMP 检查（-StampCheckOnly：只比对，不编译、不重写 so）' -ForegroundColor Cyan
    Assert-SoEmbeddedStamp -IndexPath $idxPath -ConfPath $confPath -SoFile $soCheckPath
    Write-Host '  （-StampCheckOnly 模式：未执行 go build，so 未被改写）' -ForegroundColor DarkGray
    exit 0
}

# ---------------------------------------------------------------- 正式构建
$env:PATH = "$GoRoot\bin;" + $env:PATH
New-Item -ItemType Directory -Force -Path (Split-Path $out -Parent) | Out-Null

Push-Location $GoRepo
try {
    $env:GOOS = "android"
    $env:GOARCH = "arm64"
    $env:CGO_ENABLED = "0"
    # -checklinkname=0：github.com/wlynxg/anet（anacrolix/torrent 依赖）在 GOOS=android 下
    # 以 //go:linkname 引用 net.zoneCache；Go 1.23+ 链接器默认拒绝该 pull-linkname。
    # W-19 r3（缺陷②单一来源修复，2026-12-21）：未注入 -X main.version 时 resolveVersion
    # 回退 VCS 伪版本（真机自报 v1.4.20-0.<ts>-<hash>）。版本唯一来源 = tauri.conf.json
    # 的 version（与 SO-STAMP 闸同源），此处强制注入，禁双写。
    $buildVer = Get-TauriVersion $confPath
    if (-not $buildVer) { throw "无法读取版本单一来源 $confPath（version 注入必需）" }
    $t0 = Get-Date
    go build -trimpath -ldflags "-s -w -checklinkname=0 -X main.version=v$buildVer" -o $out .\cmd\XDownload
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

# ---------------------------------------------------------------- 构建后自检（硬失败）
Write-Host '==> SO-STAMP 自检（内嵌 WebUI 缓存戳 vs tauri 版本）' -ForegroundColor Cyan
Assert-SoEmbeddedStamp -IndexPath $idxPath -ConfPath $confPath -SoFile $soCheckPath
