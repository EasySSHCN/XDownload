# deploy-website.ps1 —— 官网部署节点（RELEASE-FLOW v2 · 5/9）
# 职责：本地站点源 + 发布包 → 服务器（远端先备份被覆盖文件，再上传，再 chown/chmod）。
# 用法: .\deploy-website.ps1 -Version 1.2.8 [-SkipPackages] [-SkipOTA] [-Force] [-DryRun]
# 依赖: ssh/scp（Windows 内置 OpenSSH）、私钥（EasySSH keys，root 登录）。
# 验收: 上传后调用 verify-site-release.ps1 -Remote 做线上门禁（勿在本脚本内重复）。
# RELEASE-LOCK-20261203：版本一致性门禁——reqpool 自动发布后手动以旧 -Version 重推
# 会覆盖 SUMS/version.txt（v1.3.0/v1.3.1 事故）；-Force 显式跳过检查，-DryRun 只跑检查段。
param(
    [Parameter(Mandatory=$true)][string]$Version,
    [string]$KeyPath = 'P:\Program Files (x86)\EasySSH\keys\id_ed25519_easyssh',
    [string]$Remote  = 'root@198.2.231.95',
    [string]$WebRoot = '/www/wwwroot/xdownload.cn',
    [switch]$SkipPackages,
    [switch]$SkipOTA,
    [switch]$Force,
    [switch]$DryRun
)
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent   # 甲迁移 2026-12-08: 单仓上提后 scripts 父=仓库根（原两级上=外层根口径作废）
$web  = Join-Path $root 'website'
$dist = Join-Path $root "dist\v$Version"

function Normalize-Version([string]$v) { return ($v.Trim() -replace '^[vV]', '') }

if (-not (Test-Path $KeyPath)) { throw "SSH 私钥不存在: $KeyPath" }
foreach ($f in @('index.html','download.html','changelog.html','version.txt','versions\latest.json',
                 'assets\img\app-screenshot.webp','assets\data\site-updates.json','assets\js\main.js')) {
    if (-not (Test-Path (Join-Path $web $f))) { throw "站点源缺失: $f（先完成官网内容回写节点）" }
}
$distExe = Join-Path $dist "XDownload-$Version-portable.exe"
if (-not (Test-Path $distExe)) { throw "发布包缺失: $distExe" }

$key = Join-Path $env:TEMP ('xd_deploy_' + [guid]::NewGuid().ToString('N'))
Copy-Item $KeyPath $key -Force
icacls $key /inheritance:r /grant:r "${env:USERNAME}:R" | Out-Null
$sshOpts = @('-i', $key, '-o', 'StrictHostKeyChecking=no')
$TS = Get-Date -Format 'yyyyMMddHHmm'

function Invoke-Remote([string]$cmd) {
    & ssh @sshOpts $Remote $cmd
    if ($LASTEXITCODE -ne 0) { throw "远端命令失败: $cmd" }
}
function Invoke-Scp([string[]]$localFiles, [string]$remoteDir) {
    & scp @sshOpts $localFiles ("${Remote}:$remoteDir")
    if ($LASTEXITCODE -ne 0) { throw "scp 失败 → $remoteDir" }
}

try {
    # RELEASE-LOCK-20261203 版本一致性门禁（与远端交互模式对称：ssh cat 读官网
    # versions/latest.json）：官网当前 version ≠ -Version 即中止，防手动旧版本
    # 覆盖 reqpool 自动发布产物；-Force 显式跳过。
    Write-Host '==> 版本一致性检查（官网 latest.json vs -Version 参数）'
    $latestRaw  = (Invoke-Remote ("cat '{0}/versions/latest.json'" -f $WebRoot) | Out-String).Trim()
    $latestJson = $latestRaw | ConvertFrom-Json
    $remoteVer  = Normalize-Version ([string]$latestJson.version)
    $localVer   = Normalize-Version $Version
    Write-Host ("    官网当前: v{0}    请求部署: v{1}" -f $remoteVer, $localVer)
    if ($remoteVer -ne $localVer) {
        if ($Force) {
            Write-Host '    [FORCE] 版本不一致，-Force 已显式跳过检查，继续部署'
        } else {
            throw ("官网当前 v{0}，请求部署 v{1}，版本不一致——确认 reqpool 状态或使用 -Force 跳过" -f $remoteVer, $localVer)
        }
    } else {
        Write-Host '    版本一致 ✓'
    }
    if ($DryRun) {
        Write-Host '==> DryRun：门禁检查通过，未执行任何部署动作（远端零变更）'
        return
    }

    Write-Host '==> 备份远端将被覆盖的文件'
    # RE-BACKUP-FIX：v1.2.8 发布时此处引号被 PowerShell 吞掉导致备份未生效——
    # 改为单引号字面量 + 令牌替换，绝不用双引号内插。
    $targets = @('index.html','download.html','changelog.html','version.txt',
                 'versions/latest.json','downloads/SHA256SUMS.txt',
                 'assets/img/app-screenshot.webp','assets/img/app-screenshot.png',
                 'assets/data/site-updates.json','assets/js/main.js',
                 'API/update/check') -join ' '
    $cmd = 'cd WEBROOT; for f in LIST; do if [ -f "$f" ]; then cp -a "$f" "$f.bak-TS" && echo "backup: $f"; fi; done'
    $cmd = $cmd.Replace('WEBROOT', $WebRoot).Replace('LIST', $targets).Replace('TS', $TS)
    Invoke-Remote ($cmd + ' ; echo backup-done')

    Write-Host '==> 上传站点页面与资产'
    Invoke-Scp @((Join-Path $web 'index.html'), (Join-Path $web 'download.html'),
                 (Join-Path $web 'changelog.html'), (Join-Path $web 'version.txt')) "$WebRoot/"
    Invoke-Scp @((Join-Path $web 'versions\latest.json')) "$WebRoot/versions/"
    Invoke-Scp @((Join-Path $web 'assets\img\app-screenshot.webp'),
                 (Join-Path $web 'assets\img\app-screenshot.png')) "$WebRoot/assets/img/"
    Invoke-Scp @((Join-Path $web 'assets\data\site-updates.json')) "$WebRoot/assets/data/"
    Invoke-Scp @((Join-Path $web 'assets\js\main.js')) "$WebRoot/assets/js/"
    # 四语言下载页/首页（存在才传）
    foreach ($lang in @('en','ko','tw','zh')) {
        $dl = Join-Path $web "$lang\download.html"
        if (Test-Path $dl) { Invoke-Scp @($dl) "$WebRoot/$lang/" }
        $ix = Join-Path $web "$lang\index.html"
        if (Test-Path $ix) { Invoke-Scp @($ix) "$WebRoot/$lang/" }
    }

    if (-not $SkipPackages) {
        Write-Host '==> 上传发布包（downloads/）'
        # PKG-ONLY-20261207:REL-20261205 起发布批次仅产出 portable.exe——
        # 必需 4 件 = exe + sig + latest.json + SHA256SUMS.txt;zip/src 可选(存在即传,兼容源码包惯例)
        $pkgs = @("XDownload-$Version-portable.exe", "XDownload-$Version-portable.exe.sig",
                  'latest.json', 'SHA256SUMS.txt')
        $locals = @(); foreach ($p in $pkgs) { $f = Join-Path $dist $p; if (-not (Test-Path $f)) { throw "包缺失: $p" }; $locals += $f }
        foreach ($opt in @("XDownload-$Version-win32-x64-portable.zip", "XDownload-src-$Version.tar.gz")) {
            $f = Join-Path $dist $opt; if (Test-Path $f) { $locals += $f }
        }
        Invoke-Scp $locals "$WebRoot/downloads/"
    }

    if (-not $SkipOTA) {
        Write-Host '==> OTA 清单部署（regen-ota.ps1：纯 Manifest+Ed25519 清单签名；信封重密封已废弃 R-20261203-002）'
        # OTA-CALLFIX-20261202：regen-ota.ps1 重写后（ROOT-CAUSE-20261202 纯 Manifest 化）
        # 参数表收窄为 -Version/-KeyPath/-Remote/-DataDir，sha/size/sig 由其自算，勿再传旧参数
        & (Join-Path $PSScriptRoot 'regen-ota.ps1') -Version $Version -KeyPath $KeyPath -Remote $Remote
        if ($LASTEXITCODE -ne 0) { throw 'OTA 清单部署失败' }
    }

    Write-Host '==> 权限收尾（chown www:www + 644）'
    $own = @('index.html','download.html','changelog.html','version.txt',
             'versions/latest.json','downloads/SHA256SUMS.txt',
             "downloads/XDownload-$Version-portable.exe","downloads/XDownload-$Version-portable.exe.sig",
             'assets/img/app-screenshot.webp','assets/img/app-screenshot.png',
             'assets/data/site-updates.json','assets/js/main.js')
    # PKG-ONLY-20261207:zip/src 存在才列入 chown(可选产物)
    foreach ($opt in @("downloads/XDownload-$Version-win32-x64-portable.zip","downloads/XDownload-src-$Version.tar.gz")) {
        $f = Join-Path $WebRoot $opt; if (Test-Path $f) { $own += $opt }
    }
    $own = $own -join ' '
    # R-20261203-002：chown 列表移除服务器侧 PHP 遗迹路径 API/update/check（信封重封链，
    # 下线步骤见 docs/release/服务器侧待下线清单-OTA信封遗迹-R-20261203-002.md）
    $cmd = 'cd WEBROOT; chown www:www OWN; chmod 644 OWN'
    $cmd = $cmd.Replace('WEBROOT', $WebRoot).Replace('OWN', $own)
    Invoke-Remote $cmd

    Write-Host '官网部署完成 ✓ —— 请立即执行 verify-site-release.ps1 -Remote 做线上门禁'
    Add-Content (Join-Path $PSScriptRoot 'release-log.md') "- $(Get-Date -Format 'yyyy-MM-dd HH:mm:ss') v$Version 官网部署节点完成（远端备份后缀 .bak-$TS）" -Encoding UTF8
}
finally {
    Remove-Item $key -Force -ErrorAction SilentlyContinue
}
