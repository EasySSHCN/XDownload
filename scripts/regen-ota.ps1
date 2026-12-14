# regen-ota.ps1 —— 网关 OTA 清单部署（RELEASE-FLOW v2 · 7/9 节点复用 · v3 清单签名）
#
# ROOT-CAUSE-20261202：api.xdownload.cn/v1/* 由 nginx 反代 127.0.0.1:8455
# （xdownload-api systemd 服务）。网关读取清单的路径 = **releases/versions/latest.json**
# （--versions 参数是死参数，勿被误导）；分发包目录 = releases/<ver>/，由
# /v1/update/download/<ver>/<file> 原生分发。清单为**纯 Manifest JSON + Ed25519 清单签名**——
# 服务器 API/update/check.php 的 AES-256-GCM+HMAC 信封层是 v1.2.8 时代遗迹
# （XDownload Go 客户端期望纯 Manifest，信封曾静默解码成空清单 = 永远"无更新"，
# 见 docs/release/发布流程-v2-避坑清单.md #11），勿部署信封。
# R-20261203-002（X-01）起客户端拒收无签名清单；服务器侧 PHP 重封链下线清单：
# docs/release/服务器侧待下线清单-OTA信封遗迹-R-20261203-002.md。
# 网关每次请求实时读文件，无需重启。
#
# v3（R-20261203-002 / X-01）：清单增加顶层 "sig" = Ed25519(规范串) hex（128 字符）。
# 规范串 = {"version":..,"url":..,"sha256":..,"size":..}——四字段固定顺序、紧凑无空格、
# serde_json 语义转义（勿用 PS/Go 的 JSON Marshal 生成，字段字母序会毁掉签名输入，
# R-20261117-008 同款坑）。签名与验签统一走 xd-tools sign-manifest / verify-manifest
# （与客户端共用 internal/update.BuildManifestCanonical 唯一实现，PS 侧零重实现）。
#
# 私钥解析顺序：-ManifestPrivKey 参数 → 环境变量 XDOWNLOAD_OTA_MANIFEST_PRIVKEY
#   → secrets\keys\manifest-ed25519.private.key（gitignored；随 X-03 secrets-vault
#   归档发布凭据库）。禁止把私钥写进本脚本或任何入库文件。
# 公钥内嵌客户端（internal/update.ManifestPubKeyHex）。verify-manifest 不传公钥时
# 用内嵌公钥自检 → 发布前即可暴露"发布机私钥与客户端公钥不配对"。
#
# 用法: .\regen-ota.ps1 -Version 1.2.8
param(
    [Parameter(Mandatory=$true)][string]$Version,
    [string]$KeyPath = 'P:\Program Files (x86)\EasySSH\keys\id_ed25519_easyssh',
    [string]$Remote  = 'root@198.2.231.95',
    [string]$DataDir = '/www/wwwroot/xdownload-api-data',
    [string]$ManifestPrivKey = ''
)
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent   # 甲迁移 2026-12-08: 单仓上提后 scripts 父=仓库根（原两级上=外层根口径作废）
$dist = Join-Path $root "dist\v$Version"

# --- go 工具链（xd-tools sign-manifest / verify-manifest 调用）---
$env:GOTOOLCHAIN = 'auto'
if (Get-Command go -ErrorAction SilentlyContinue) { $go = 'go' }
$xdTools = Join-Path $root 'xd-tools.exe'  # 甲迁移 2026-12-08: 上提后仓根直取
if (-not (Test-Path $xdTools)) { throw '未找到 xd-tools.exe（仓根，先跑 build-single-portable 构建）（先跑 build-single-portable 构建）' }

if (-not $ManifestPrivKey) { $ManifestPrivKey = $env:XDOWNLOAD_OTA_MANIFEST_PRIVKEY }
if (-not $ManifestPrivKey) {
    # PATHFIX-20261204：$root = 项目根（XDownload\），secrets 实际在 Go 仓库
    # $root\XDownload\secrets\（P0-SEC-20261203 移入）——两处候选解析
    $cands = @(
        (Join-Path $root 'XDownload\secrets\keys\manifest-ed25519.private.key'),
        (Join-Path $root 'secrets\keys\manifest-ed25519.private.key')
    )
    $found = $cands | Where-Object { Test-Path $_ } | Select-Object -First 1
    if ($found) { $ManifestPrivKey = $found }
}
if (-not (Test-Path $ManifestPrivKey)) { throw "清单签名私钥不存在: $ManifestPrivKey（从发布凭据库 secrets-vault 取用，或设 XDOWNLOAD_OTA_MANIFEST_PRIVKEY；R-20261203-002）" }
if (-not (Test-Path $KeyPath)) { throw "SSH 私钥不存在: $KeyPath" }
$key = Join-Path $env:TEMP ('xd_ota_' + [guid]::NewGuid().ToString('N'))
Copy-Item $KeyPath $key -Force
icacls $key /inheritance:r /grant:r "${env:USERNAME}:R" | Out-Null
$sshOpts = @('-i', $key, '-o', 'StrictHostKeyChecking=no')

$exe = Join-Path $dist "XDownload-$Version-portable.exe"
$sha = (Get-FileHash $exe -Algorithm SHA256).Hash.ToLower()
$size = (Get-Item $exe).Length
$sig = ([IO.File]::ReadAllText((Join-Path $dist "XDownload-$Version-portable.exe.sig"))).Trim().ToLower() # OTASIG-20261205：exe.sig 文件内容已是 128 字符 hex 文本，ReadAllBytes+BitConverter 曾二次编码成 hex(hex)（len=256）→ 客户端 ed25519 signature mismatch（v1.3.8→v1.3.9 首次存量 OTA 暴露）
$Url = "https://api.xdownload.cn/v1/update/download/v$Version/XDownload-$Version-portable.exe"

# 基础清单（不含 sig；sig 由 xd-tools 对规范串签名后回填）
$mf = @"
{
    "version":  "$Version",
    "channel":  "stable",
    "full":  {
                  "url":  "$Url",
                  "sha256":  "$sha",
                  "size":  $size,
                  "signature":  "$sig"
              }
}
"@
$mfFile = Join-Path $env:TEMP ('xd_gw_manifest_' + [guid]::NewGuid().ToString('N') + '.json')
$liveFile = Join-Path $env:TEMP ('xd_gw_live_' + [guid]::NewGuid().ToString('N') + '.json')
[IO.File]::WriteAllText($mfFile, $mf, [Text.UTF8Encoding]::new($false))

Push-Location $root
try {
    Write-Host '==> 清单 Ed25519 签名（xd-tools sign-manifest，规范串与客户端同源实现）'
    $mfSig = (& $xdTools sign-manifest $mfFile $ManifestPrivKey 2>$null | Select-Object -Last 1)
    if ($LASTEXITCODE -ne 0 -or -not $mfSig -or $mfSig.Length -ne 128) { throw "清单签名失败（exit=$LASTEXITCODE）" }
    # 回填 sig：去掉清单结尾的 }（其前一成员为 full 对象），补逗号 + sig 行 + 收尾
    $trimmed = $mf.TrimEnd()
    $mfSigned = $trimmed.Substring(0, $trimmed.Length - 1) + ",`n    `"sig`":  `"$mfSig`"`n}"
    [IO.File]::WriteAllText($mfFile, $mfSigned, [Text.UTF8Encoding]::new($false))
    Get-Content $mfFile -Raw | ConvertFrom-Json | Out-Null   # JSON 自检

    Write-Host '==> 清单验签回环（xd-tools verify-manifest · 内嵌公钥自检=发布机私钥与客户端公钥配对检查）'
    & $xdTools verify-manifest $mfFile 2>$null
    if ($LASTEXITCODE -ne 0) { throw '清单验签失败：发布机私钥与客户端内嵌公钥不配对或清单被改——禁止部署' }

    Write-Host '==> 上传发布包到网关 releases/<ver>/'
    # PKG-ONLY-20261207:必需 exe+sig;zip/src 可选(存在即传)
    $pkgs = @("XDownload-$Version-portable.exe", "XDownload-$Version-portable.exe.sig")
    $locals = @(); foreach ($p in $pkgs) { $f = Join-Path $dist $p; if (-not (Test-Path $f)) { throw "包缺失: $p" }; $locals += $f }
    foreach ($opt in @("XDownload-$Version-win32-x64-portable.zip", "XDownload-src-$Version.tar.gz")) {
        $f = Join-Path $dist $opt; if (Test-Path $f) { $locals += $f }
    }
    & scp @sshOpts $locals ("${Remote}:$DataDir/releases/v$Version/")
    if ($LASTEXITCODE -ne 0) { throw '包上传失败' }

    Write-Host '==> 部署网关清单（原子替换 releases/versions/latest.json）'
    & scp @sshOpts $mfFile "${Remote}:/tmp/xd_gw_manifest.json"
    if ($LASTEXITCODE -ne 0) { throw 'scp 清单失败' }
    $cmd = 'cd DATADIR/releases/versions; cp -a latest.json latest.json.bak-TS 2>/dev/null; mv /tmp/xd_gw_manifest.json latest.json; chmod 644 latest.json; echo swapped'
    & ssh @sshOpts $Remote ($cmd.Replace('DATADIR', $DataDir).Replace('TS', (Get-Date -Format 'yyyyMMddHHmm')))
    if ($LASTEXITCODE -ne 0) { throw '清单替换失败' }

    Write-Host '==> 线上校验 /v1/update/check（网关实时读文件，无需重启）'
    Start-Sleep -Seconds 1
    $resp = (& curl.exe -s ("https://api.xdownload.cn/v1/update/check?channel=stable&os=windows&ver=0.0.1")) -join "`n"
    $j = $resp | ConvertFrom-Json
    if ($j.version -ne "$Version") { throw ("check 版本不符: " + $j.version) }
    # OTA-VARFIX-20261202：校验引用自算变量 $sha/$size（旧参数名 $Sha256/$Size 已随参数表收窄移除）
    if ($j.full.sha256 -ne $sha) { throw 'check sha256 不符' }
    if ($j.full.size -ne $size) { throw 'check size 不符' }
    # R-20261203-002：线上响应必须带 sig 且通过客户端同源验签（验收标准：篡改任一字节 → 验签拒绝）
    if (-not $j.sig) { throw 'check 响应缺少 sig 字段（客户端将拒收无签名清单）' }
    [IO.File]::WriteAllText($liveFile, $resp, [Text.UTF8Encoding]::new($false))
    & $xdTools verify-manifest $liveFile 2>$null
    if ($LASTEXITCODE -ne 0) { throw '线上清单验签失败：部署内容与签名不一致——立即回滚 latest.json.bak-TS' }
    Write-Host ("check 已返回 v{0}（sha256 {1}…，size={2}，url={3}，sig 验证通过 ✓）" -f $Version, $sha.Substring(0,12), $size, $Url)
    Add-Content (Join-Path $PSScriptRoot 'release-log.md') "- $(Get-Date -Format 'yyyy-MM-dd HH:mm:ss') v$Version 网关 OTA 清单部署完成（releases/versions/latest.json，纯 Manifest+Ed25519 清单签名，sig 线上验签通过）" -Encoding UTF8
}
finally {
    Pop-Location
    Remove-Item $key, $mfFile, $liveFile -Force -ErrorAction SilentlyContinue
    & ssh @sshOpts $Remote 'rm -f /tmp/xd_gw_manifest.json' 2>$null
}
