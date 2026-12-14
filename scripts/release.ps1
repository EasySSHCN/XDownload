# release.ps1 —— XDownload 一键发布 v2（RELEASE-FLOW v2，2026-12-02 定稿）
#
# v1.2.8 发布实战后全面改版。九节点流程（每个节点都有门禁，失败即终止）：
#   1/9 凭据预检（GitHub/Gitee token 可用性 + SSH 私钥存在性——提前暴露，避免发布中段卡死）
#   2/9 构建单进程便携版（build-single-portable.ps1）+ 冒烟门禁（smoke-gate.ps1 单进程口径）
#   3/9 资产定稿：dist 白名单校验（8 件套、无 dev 残留）+ SHA256SUMS（不含自身）+ Ed25519 签名 + 归档
#   4/9 OTA 清单：versions/latest.json（url=官网实测直链，不再是 404 的 /v1/update/download/）
#   5/9 官网内容回写：
#       - version.txt = app 版本（产品版本线）
#       - bump-site-version.py --ver <官网语义化版本>（官网版本=独立版本线！X=架构改版/Y=新功能模块/
#         Z=文案与缺陷微调，每次官网更新只递增一位 +1；工具内置校验，跨档/跳变需 --force）
#       - 下载卡片文件名/SHA256 示例命令/Token 链接/hero CTA 全部对齐新版本（模板化，禁止手抄旧版）
#       - 历史版本表只保留最新三版，历史行链接指向各自历史文件
#       - changelog 新条目（整页结构，勿用片段覆盖）
#       - 官网更新记录（site-updates.json）= 后台管理「官网更新记录」数据源，bump 后即同步
#   6/9 官网发布门禁-本地（verify-site-release.ps1 -Phase Local：骨架/残留/卡片/历史行/版本三线/缓存戳）
#   7/9 官网部署（deploy-website.ps1：远端备份→上传→chown）+ OTA 清单部署（regen-ota.ps1：纯 Manifest+Ed25519 清单签名，信封重密封已废弃 R-20261203-002）
#       + 官网发布门禁-线上（verify-site-release.ps1 -Phase Remote：含 OTA check 与下载直链实测）
#   8/9 双平台 Release（GitHub/Gitee，幂等；凭据预检失败自动跳过并留痕）+ 仓库同步提示
#   9/9 回写：release-log + 需求池（标志缺失时按池中「已完成开发/已开发」自动生成并回写；无可回写条目记跳过）+ 归档校验
#
#   3b/9 发布证据硬闸（EVIDENCE-GATE-20261211）：位置在 3/9 资产定稿之后、4/9~9/9 之前，子进程跑
#       scripts/release-evidence.ps1；末行非 EVIDENCE=OK 或 exit≠0 → 红字 + RLog + throw，此时
#       4/9 OTA 清单、7/9 官网部署/OTA 部署、8/9 双仓上传、tag 全部尚未执行。
#       **OTA 首发豁免（OTA-LOOP-20261211）**：当且仅当失败项**唯一**为「线上 OTA 未推进」时放行
#       （OTA 只能由 7/9 部署推进，部署前结构上不可证），但必须**打印并 RLog 精确串
#       `GATE=WARN(ota-pending)`** 供 grep 审计；其余任何失败项仍 throw。该豁免不是放行结论，须由
#       7b/9 复验闭环。应急可用 -SkipEvidenceGate（默认 false，留痕警告）；
#       -StrictEvidenceGate 关闭该豁免（连「线上 OTA 未推进」也判失败）。
#
#   7b/9 发布后复验（OTA-LOOP-20261211）：7/9 官网部署（含 OTA 清单部署）成功后**再次**调用
#       scripts/release-evidence.ps1，此时**不再豁免**（OTA 应已推进）：
#         · EVIDENCE=OK  → 打印 `7b/9 发布后复验通过（EVIDENCE=OK）` 并 RLog；
#         · 非 OK        → 红字 + RLog `✗ 发布后复验失败` + throw，**阻止 8/9 双仓发布与 9/9 回写**。
#       -SkipEvidenceGate 同时跳过 3b/9 与 7b/9（留痕「两处证据检查均被跳过」「证据门禁被跳过；理由：<reason>」）；
#       -SkipSite 时 7/9 未部署、线上 OTA 不会推进，7b/9 跳过并留痕（不误判为发布失败）。
#
#   0/9 证据跳过理由必填（SKIP-REASON-20261211）：-SkipEvidenceGate **必须**同时给 -SkipEvidenceReason
#       <非空理由>，否则在 0/9（任何节点执行之前）立即 throw 并打印用法；跳过时 release-log 记
#       「证据门禁被跳过；理由：<reason>」供事后审计（grep 口径）。本脚本**不读任何环境变量**做放行默认值，
#       不存在隐式绕过：跳过只能由命令行显式 switch + 显式理由触发。
#
#   2/9 冒烟门禁不可跳过（SMOKE-NOSKIP-20261212，LEAD 指令）：-SkipSmoke 参数仅为兼容旧调用而保留，
#       传入即在 0/9（任何节点执行之前）立即 throw，报错文案固定：
#       「禁止跳过冒烟门禁（-SkipSmoke 已废弃）；必须真实执行 smoke-gate 并 PASS，SKIPPED 即中止发布」。
#       2/9 只在 smoke-gate 输出「冒烟门禁 PASS」且退出码 0 时继续；任何非 PASS（含 SKIPPED/跳过/异常/
#       非零退出）一律打印红字 + RLog「冒烟门禁未通过，发布中止」+ throw，不再有「应急发布」分支。
#       冒烟是「产物真能起来」的唯一证据，跳过 = 发布中止（与证据硬闸同等级，不可豁免、不可环境变量绕过）。
#
# v1.2.8 实战教训对照表详见 docs/release/发布流程-v2-避坑清单.md（每一坑 → 修正措施 → 预防节点）。
# 
# 用法:
#   .\release.ps1 -Version 1.2.9 -SiteVersion 1.2.2 -Note "说明" [-SkipBuild]
#   .\release.ps1 ... -SkipEvidenceGate -SkipEvidenceReason "<跳过证据门禁的具体理由>"   # 理由必填
#   注意：-SkipSmoke 已废弃（传入即 0/9 throw）；冒烟门禁必须真实执行并 PASS。
param(
    [Parameter(Mandatory=$true)][string]$Version,       # app 版本（不带 v）
    [Parameter(Mandatory=$true)][string]$SiteVersion,   # 官网语义化版本（不带 v，按 X/Y/Z 规则递增）
    [string]$Note = '',
    [switch]$SkipBuild,
    [switch]$SkipSmoke,          # 【已废弃 SMOKE-NOSKIP-20261212】仅为兼容旧调用保留；传入即 0/9 throw，禁止跳过冒烟门禁
    [switch]$SkipEvidenceGate,   # 应急：跳过 3b/9「发布证据硬闸」（默认 false；启用时写 release-log 警告）
    [string]$SkipEvidenceReason = '',  # SKIP-REASON-20261211：-SkipEvidenceGate 的**必填**非空理由（缺则 0/9 throw，无隐式绕过）
    [switch]$StrictEvidenceGate, # 证据硬闸严格模式：连「线上 OTA 尚未推进」也判失败（默认把该条视为预发布预期并放行）
    [switch]$SkipSite,      # 应急：跳过官网节点（仅引擎产物发布；必须留痕）
    [switch]$SkipPlatform,  # 应急：跳过 GitHub/Gitee（token 失效等；自动留痕）
    [switch]$SmokeOnTestMachine, # LB四通道授权(2026-12-13)：CH-A/B/C/D 测试机执行时传给 smoke-gate -AllowRunOnThisMachine；本机禁跑红线不适用测试机，须台账留痕
    # TRANSITION-KEY-20261204 密钥轮换过渡：v1.3.2 发布时传留档旧私钥
    # （secrets\keys\private.key.retired-*）签包，让烧旧公钥的 v1.3.1 存量客户端
    # 验签通过、无感自动升级；v1.3.2 客户端构建时已烧新公钥（build 读 public.key），
    # 自 v1.3.3 起恢复默认新私钥签包。缺省 = 当前包签名私钥（新钥）。
    [string]$PackageSignKey = "",
    [string]$PrevAppVersion = ''   # 上一代版本（verify G5 历史行判据，随版本滚动传入）
)
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent   # 甲迁移 2026-12-08: 单仓上提后 scripts 父=仓库根（原两级上=外层根口径作废）
$goDir = $root  # 甲迁移 2026-12-08: 内层仓上提，仓库根即源码根
$dist  = Join-Path $root "dist\v$Version"
$web   = Join-Path $root 'website'
$py    = 'C:\Users\dev\.dsh\dsh-runtimes\dsh-primary-runtime\dependencies\python\python.exe'

function RLog([string]$msg) {
    $line = "- $(Get-Date -Format 'yyyy-MM-dd HH:mm:ss') v$Version $msg"
    Add-Content (Join-Path $PSScriptRoot 'release-log.md') $line -Encoding UTF8
    Write-Host $msg
}
function Step([string]$name, [scriptblock]$block) {
    Write-Host ("==> " + $name) -ForegroundColor Cyan
    & $block
    if ($LASTEXITCODE -ne 0 -and $null -ne $LASTEXITCODE) { throw "节点失败: $name" }
}

# ---------- OTA 清单唯一生成口径（OTA-MANIFEST-BEFORE-GATE-20261211） ----------
# 实证问题（v1.4.15 首次发布，2026-12-11）：3b/9 证据硬闸要求 `dist\v<v>\latest.json` 存在
#   （release-evidence 判 NOT-BASELINE reason=file-missing → EVIDENCE=FAIL），而旧流程只在 **4/9**
#   生成该文件 —— 4/9 在 3b/9 之后，故"新版本首次发布"结构上必然 FAIL，只能靠 -SkipEvidenceGate
#   或重跑上一版残留文件绕过，属真 bug。
# 修法：把 OTA 清单生成下沉到 **3/9 资产定稿内**（签名之后、SHA256SUMS 终算之前），4/9 保留为
#   幂等重写。清单内容只由 exe 的 sha256 / size / signature 决定、**不含任何时间戳** → 4/9 重写后
#   字节完全相同，3/9 终算的 SHA256SUMS.txt 不失效（7b/9 复验 local-sums=match）。
# 本函数是唯一模板来源（3/9 与 4/9 共用），避免两处 JSON 漂移。
function Write-OtaManifest([string]$Version, [string]$dist, [string]$web, [string]$root) {
    $exe = Join-Path $dist "XDownload-$Version-portable.exe"
    if (-not (Test-Path -LiteralPath $exe)) { throw "OTA 清单生成失败：exe 缺失 $exe" }
    $sigFile = Join-Path $dist "XDownload-$Version-portable.exe.sig"
    if (-not (Test-Path -LiteralPath $sigFile)) { throw "OTA 清单生成失败：签名缺失 $sigFile（必须先签名再生成清单）" }
    $sha = (Get-FileHash $exe -Algorithm SHA256).Hash.ToLower()
    $size = (Get-Item $exe).Length
    $sigHex = ([IO.File]::ReadAllText($sigFile)).Trim().ToLower() # OTASIG-20261205：exe.sig 已是 hex 文本，勿再 BitConverter 二次编码（曾致 hex(hex) len=256 → 客户端 ed25519 mismatch）
    $mf = @"
{
    "version":  "$Version",
    "channel":  "stable",
    "full":  {
                 "url":  "https://api.xdownload.cn/v1/update/download/v$Version/XDownload-$Version-portable.exe",
                 "sha256":  "$sha",
                 "size":  $size,
                 "signature":  "$sigHex"
             }
}
"@
    New-Item -ItemType Directory -Force (Join-Path $web 'versions') | Out-Null
    [IO.File]::WriteAllText((Join-Path $web 'versions\latest.json'), $mf, [Text.UTF8Encoding]::new($false))
    Copy-Item (Join-Path $web 'versions\latest.json') (Join-Path $dist 'latest.json') -Force
    $archDest = Join-Path $root "软件端\v$Version\产物"
    if (Test-Path -LiteralPath $archDest) { Copy-Item (Join-Path $web 'versions\latest.json') (Join-Path $archDest 'latest.json') -Force }
    return $sha
}

# ---------- 0/9 密钥轮换状态 ----------
# TRANSITION-KEY-20261204 轮换已于 v1.3.3/v1.3.4 完成（默认新钥签包，v1.3.2+ 客户端
# 烧录新公钥 3b7bc753；决定性验签 TRUE 见 ROLLOUT-20261204 §2）。过渡横幅按操作者
# 指令于 v1.3.4 发布后移除。历史档案：docs/release/密钥轮换过渡-ROLLOUT-20261204.md
# 与《XDownload软件开发手册》§12（钥身份表长期有效）。
# 若未来再次轮换密钥：发布包签名钥变化时参考 ROLLOUT §3 方法论做存量兼容过渡。

# ---------- 0/9 冒烟门禁不可跳过（SMOKE-NOSKIP-20261212） ----------
# 规则（LEAD 2026-12-12 指令）：-SkipSmoke 已废弃。保留该参数只为让旧脚本/旧习惯**显式失败**，
#   而不是被静默接受；传入即在 0/9（任何节点执行之前）立即 throw —— 凭据预检/构建/冒烟/签名/
#   归档/证据闸/OTA/官网部署/双仓上传/tag 一次性全未执行，不存在"跳过冒烟先发出去"的半截发布。
# 反绕过：与 SKIP-REASON 同口径——本脚本**不读任何环境变量**决定是否冒烟；唯一放行路径是
#   smoke-gate 真实执行并输出「冒烟门禁 PASS」（见 2/9）。
$SmokeSkipMsg = '禁止跳过冒烟门禁（-SkipSmoke 已废弃）；必须真实执行 smoke-gate 并 PASS，SKIPPED 即中止发布'
if ($SkipSmoke) {
    Write-Host ('  ✗ ' + $SmokeSkipMsg) -ForegroundColor red
    Write-Host '  用法: .\scripts\release.ps1 -Version <v> -SiteVersion <sv> [-SkipBuild]   # 冒烟必须真实执行且 PASS' -ForegroundColor yellow
    RLog ('✗ ' + $SmokeSkipMsg + '（0/9 参数校验拒绝，1/9~9/9 全部未执行）')
    throw $SmokeSkipMsg
}

# ---------- 0/9 证据跳过理由必填（SKIP-REASON-20261211） ----------
# 规则：-SkipEvidenceGate 是应急口子，**必须**同时给 -SkipEvidenceReason <非空理由>；缺理由立即 throw
#   （位于 1/9 之前 → 凭据预检/构建/上传/官网部署一次性全未执行，不存在半截跳过）。
# 反隐式绕过：本脚本**不读任何环境变量**当放行默认值；跳过只能由命令行显式 switch + 显式理由触发，
#   理由写入 release-log（「证据门禁被跳过；理由：<reason>」）供事后 grep 审计。
if ($SkipEvidenceGate -and [string]::IsNullOrWhiteSpace($SkipEvidenceReason)) {
    $skipUsage = '用法: .\scripts\release.ps1 -Version <v> -SiteVersion <sv> [-SkipBuild] -SkipEvidenceGate -SkipEvidenceReason "<跳过证据门禁的具体理由>"'
    Write-Host '  ✗ -SkipEvidenceGate 必须同时提供非空 -SkipEvidenceReason（不允许无理由跳过证据门禁）' -ForegroundColor red
    Write-Host ('  ' + $skipUsage) -ForegroundColor yellow
    RLog '✗ -SkipEvidenceGate 缺少 -SkipEvidenceReason（无理由跳过被拒绝，发布中止；1/9~9/9 全部未执行）'
    throw ('证据门禁跳过必须给出理由：-SkipEvidenceGate 需同时提供 -SkipEvidenceReason "<理由>"。' + $skipUsage)
}
if ((-not $SkipEvidenceGate) -and (-not [string]::IsNullOrWhiteSpace($SkipEvidenceReason))) {
    Write-Host '  ⚠ 已给 -SkipEvidenceReason 但未启用 -SkipEvidenceGate（理由不生效，证据门禁照常执行）' -ForegroundColor yellow
}

# ---------- 0b/9 so 内嵌 WebUI 缓存戳 preflight（SO-STAMP-PREFLIGHT-20261211，警告级、不阻断 exe 发布） ----------
# 背景：APK 的 WebUI 来自引擎 so 内嵌的 internal/webui/dist（不是 APK 内的独立 web 资源，见
#   docs/build-provenance-20261211.md §4/§5）。若入库 so 里的 app.css?v=<ver>.<stamp> 仍停在旧版本号，
#   打出来的 APK 就是「新包 + 旧 WebUI」（真机曾出现「我的」页版本号显示 v1.4.10 的事故）。
# 口径：**只警告、不 throw** —— exe/OTA 发布链不依赖 so，so 陈旧不得阻断本次 exe 发布；
#   但打 APK 前必须重跑 android-shell/build-engine.ps1（该脚本构建后有 SO-STAMP 硬失败自检）。
# 判定：已入库 so 字节里是否含 `?v=<Version>.`（= 本次发布版本对应的缓存戳）。
$soPreflight = 'SKIP'
$soPreflightDetail = ''
try {
    $soPreflightFile = Join-Path $root 'android-shell\app\src\main\jniLibs\arm64-v8a\libxdengine.so'
    if (-not (Test-Path -LiteralPath $soPreflightFile)) {
        $soPreflight = 'SKIP'
        $soPreflightDetail = '未找到入库 so: ' + $soPreflightFile
    } else {
        $soL1  = [Text.Encoding]::GetEncoding(28591)   # 1byte ↔ 1char（Latin-1），对 so 做二进制安全的字节搜索
        $soTxt = $soL1.GetString([IO.File]::ReadAllBytes($soPreflightFile))
        if ($soTxt.IndexOf('?v=' + $Version + '.') -ge 0) {
            $soPreflight = 'OK'
            $soPreflightDetail = 'so 含 ?v=' + $Version + '.'
        } else {
            $soStampVer = 'none'
            $soIdx = $soTxt.IndexOf('?v=')
            if ($soIdx -ge 0) {
                $soSeg = $soTxt.Substring($soIdx, [Math]::Min(40, $soTxt.Length - $soIdx))
                if ($soSeg -match '^\?v=(\d+\.\d+\.\d+)') { $soStampVer = $Matches[1] }
            }
            $soPreflight = 'STALE'
            $soPreflightDetail = ('so 内戳版本=' + $soStampVer + '，目标版本=' + $Version)
        }
    }
} catch {
    $soPreflight = 'SKIP'
    $soPreflightDetail = '读取 so 失败: ' + $_.Exception.Message
}
if ($soPreflight -eq 'OK') {
    Write-Host ('  PREFLIGHT so-stamp=OK（' + $soPreflightDetail + '）') -ForegroundColor Green
    RLog ('PREFLIGHT so-stamp=OK（' + $soPreflightDetail + '）')
} elseif ($soPreflight -eq 'STALE') {
    Write-Host '  PREFLIGHT so-stamp=STALE（APK 会是新包旧 WebUI；打 APK 前请重跑 android-shell/build-engine.ps1）' -ForegroundColor Yellow
    Write-Host ('    ' + $soPreflightDetail + '（不阻断 exe 发布）') -ForegroundColor Yellow
    RLog ('PREFLIGHT so-stamp=STALE（APK 会是新包旧 WebUI；打 APK 前请重跑 android-shell/build-engine.ps1）—— ' + $soPreflightDetail)
} else {
    Write-Host ('  PREFLIGHT so-stamp=SKIP（' + $soPreflightDetail + '）') -ForegroundColor DarkYellow
    RLog ('PREFLIGHT so-stamp=SKIP（' + $soPreflightDetail + '）')
}

# ---------- 1/9 凭据预检（提前暴露，防发布中段失败） ----------
Write-Host '==> 1/9 凭据预检'
$ghOk = $false; $geOk = $false
$gitExe = (Get-Command git -ErrorAction SilentlyContinue).Source
if (-not $gitExe) { $gitExe = 'B:\tools\EasyRDP\vcpkg\downloads\tools\git-2.56.0.windows.4-windows\cmd\git.exe' }
if (Test-Path $gitExe) {
    try {
        $gh = (("url=https://github.com`n" | & $gitExe credential fill 2>$null | Select-String '^password=').Line -replace '^password=','')
        if ($gh) {
            $code = & curl.exe -s -o NUL -w "%{http_code}" -H "Authorization: Bearer $gh" -H 'User-Agent: xd' https://api.github.com/user
            $ghOk = ($code -eq '200')
            if (-not $ghOk) { Write-Host "  ⚠ GitHub token 失效（HTTP $code）→ 8/9 将跳过；请刷新凭据管理器" -ForegroundColor Yellow }
        }
    } catch { Write-Host '  ⚠ GitHub 凭据读取失败' -ForegroundColor Yellow }
    try {
        $ge = (("url=https://gitee.com`n" | & $gitExe credential fill 2>$null | Select-String '^password=').Line -replace '^password=','')
        if ($ge) {
            $code = & curl.exe -s -o NUL -w "%{http_code}" "https://gitee.com/api/v5/user?access_token=$ge"
            $geOk = ($code -eq '200')
            if (-not $geOk) { Write-Host "  ⚠ Gitee token 失效（HTTP $code）→ 8/9 将跳过" -ForegroundColor Yellow }
        }
    } catch { Write-Host '  ⚠ Gitee 凭据读取失败' -ForegroundColor Yellow }
} else { Write-Host '  ⚠ git 不可用 → 无法读取平台凭据' -ForegroundColor Yellow }
if (-not (Test-Path 'P:\Program Files (x86)\EasySSH\keys\id_ed25519_easyssh')) {
    Write-Host '  ⚠ SSH 私钥缺失 → 7/9 官网部署将失败' -ForegroundColor Yellow
}
Write-Host ("  凭据状态: GitHub={0} Gitee={1}" -f $(if ($ghOk) {'OK'} else {'BLOCKED'}), $(if ($geOk) {'OK'} else {'BLOCKED'}))

# ---------- 2/9 构建 + 冒烟 ----------
# SMOKE-NOSKIP-20261212：冒烟门禁**必须真实执行并 PASS**，不接受任何形式的跳过。
#   捕获口径（SMOKE-CAPTURE-20261212 修正）：用 `*>&1` 合并**全部输出流**。PS 5.1 里
#     Write-Host 走信息流(6)，`2>&1` 只并错误流 → 旧写法把 smoke-gate 的 PASS 行漏掉，
#     导致「实际 PASS 却判未通过」把正常发布永久拦死（本次实测踩中）。
#   判定（三条同时成立才算 PASS）：① 退出码 0；② 输出含显式机器标记 `SMOKE-RESULT=PASS`；
#     ③ 输出不含 `SMOKE-RESULT=FAIL`。任一不成立 → 红字 + RLog「冒烟门禁未通过，发布中止」+
#     throw，3/9~9/9 全部未执行（资产定稿/签名/归档/证据闸/OTA/官网部署/双仓上传/tag 均未发生）。
Step '2/9 构建（build-single-portable.ps1）+ 冒烟门禁' {
    if (-not $SkipBuild) {
        & (Join-Path $PSScriptRoot 'build-single-portable.ps1') -Version $Version
        if ($LASTEXITCODE -ne 0) { throw '构建失败' }
        $LASTEXITCODE = 0   # 坑位 10：构建退出码已判定，立即清零防污染后续判定
    }
    # 注意：这里**不再传递 -SkipSmoke**（该参数已废弃，传入即 0/9 throw；2/9 恒为真实冒烟）。
    $smokeOut = @(); $smokeCode = -1
    try {
        # RED-LINE-20261213：smoke-gate 默认 UNVERIFIED(本机禁跑)；测试机(CH-A/B/C/D，LB 四通道授权)须传 -AllowRunOnThisMachine
        $smokeArgs = @('-NoProfile','-ExecutionPolicy','Bypass','-File',(Join-Path $PSScriptRoot 'smoke-gate.ps1'),'-Version',$Version)
        if ($SmokeOnTestMachine) { $smokeArgs += '-AllowRunOnThisMachine' }
        $smokeOut  = @(& powershell @smokeArgs *>&1 | ForEach-Object { "$_" })
        $smokeCode = $LASTEXITCODE
        if ($null -eq $smokeCode) { $smokeCode = -1 }
    } catch {
        $smokeOut  = @($_.Exception.Message)
        $smokeCode = -1
    }
    $LASTEXITCODE = 0   # 冒烟退出码已落入 $smokeCode，立即清零（坑位 10）
    $smokeText = ($smokeOut -join "`n")
    $smokePass = ($smokeCode -eq 0) -and ($smokeText -match 'SMOKE-RESULT=PASS') -and ($smokeText -notmatch 'SMOKE-RESULT=FAIL')
    if (-not $smokePass) {
        Write-Host '  ---------- smoke-gate 输出（末 40 行） ----------' -ForegroundColor DarkGray
        foreach ($sm in @($smokeOut | Select-Object -Last 40)) { Write-Host ('  | ' + $sm) -ForegroundColor DarkGray }
        Write-Host ('  ✗ 冒烟门禁未通过（smoke-gate exit=' + $smokeCode + '）：发布中止') -ForegroundColor red
        Write-Host '    冒烟是「产物真能起来」的唯一证据；不得跳过、不得以 -SkipSmoke 绕过。' -ForegroundColor red
        RLog ('冒烟门禁未通过，发布中止（exit=' + $smokeCode + '；未取得 SMOKE-RESULT=PASS 或出现 SMOKE-RESULT=FAIL）')
        throw ('冒烟门禁未通过（smoke-gate exit=' + $smokeCode + '），发布中止；3/9~9/9 均未执行')
    }
    Write-Host '  ✓ 2/9 冒烟门禁 PASS（真实执行，非跳过；判据 SMOKE-RESULT=PASS）' -ForegroundColor Green
    RLog '2/9 冒烟门禁 PASS（真实执行，非跳过；判据 SMOKE-RESULT=PASS）'
}

# ---------- 3/9 资产定稿 ----------
Step '3/9 资产定稿（白名单 8 件套 + SUMS + 签名 + 归档）' {
    $allowed = @("XDownload-$Version-portable.exe", "XDownload-$Version-portable.exe.sig",
                 "XDownload-$Version-win32-x64-portable.zip", "XDownload-src-$Version.tar.gz",
                 'xdownload-api.exe', 'latest.json', 'SHA256SUMS.txt', '使用说明.txt')
    $stray = @(Get-ChildItem $dist | Where-Object { $allowed -notcontains $_.Name })
    if ($stray.Count) {
        Write-Host "  dist 存在非发布文件（移至 media-dev\v$Version\）:" -ForegroundColor Yellow
        New-Item -ItemType Directory -Force (Join-Path $root "media-dev\v$Version") | Out-Null
        foreach ($s in $stray) { Move-Item $s.FullName (Join-Path $root "media-dev\v$Version\$($s.Name)") -Force; Write-Host ("    - " + $s.Name) }
    }
    $exe = Join-Path $dist "XDownload-$Version-portable.exe"
    if (-not (Test-Path $exe)) { throw "产物缺失: $exe" }
    Set-Location $dist
    $lines = Get-ChildItem -File | Where-Object { $_.Name -ne 'SHA256SUMS.txt' } |
        ForEach-Object { "$((Get-FileHash $_.FullName -Algorithm SHA256).Hash.ToLower())  $($_.Name)" }
    [IO.File]::WriteAllLines((Join-Path $dist 'SHA256SUMS.txt'), $lines, [Text.UTF8Encoding]::new($false))
    # P0-SEC-20261203：私钥已移出 git（secrets/ 不入库），旧位置仅作过渡兜底
    $privKey = Join-Path $goDir 'secrets\keys\private.key'
    if (-not (Test-Path $privKey)) { $privKey = Join-Path $PSScriptRoot 'keys\private.key' }
    if ($PackageSignKey) {
        if (-not (Test-Path $PackageSignKey)) { throw "过渡签名私钥不存在: $PackageSignKey" }
        $privKey = $PackageSignKey
        RLog "包签名使用过渡私钥（密钥轮换 overlap）：$PackageSignKey"
    }
    & (Join-Path $goDir 'xd-tools.exe') sign $exe $privKey
    if ($LASTEXITCODE -ne 0) { throw '签名失败' }
    $LASTEXITCODE = 0   # 坑位 10：判定完立即清零，防残留退出码污染后续 Step 判定
    # OTA-MANIFEST-BEFORE-GATE-20261211：清单必须在 3b/9 证据硬闸之前落盘（见 Write-OtaManifest 注释）
    $otaSha = Write-OtaManifest -Version $Version -dist $dist -web $web -root $root
    Write-Host ('  ✓ OTA 清单已落盘（3b/9 取证用）sha256=' + ([string]$otaSha).Substring(0,12) + '…')
    # SUMS 终算：必须在 .sig 与 latest.json 都落盘之后，否则证据脚本按 local-sums 判 mismatch/未收录
    $lines = Get-ChildItem -File | Where-Object { $_.Name -ne 'SHA256SUMS.txt' } |
        ForEach-Object { "$((Get-FileHash $_.FullName -Algorithm SHA256).Hash.ToLower())  $($_.Name)" }
    [IO.File]::WriteAllLines((Join-Path $dist 'SHA256SUMS.txt'), $lines, [Text.UTF8Encoding]::new($false))
    & (Join-Path $PSScriptRoot 'archive-release.ps1') -Version $Version
    if ($LASTEXITCODE -ne 0) { throw '归档失败' }
}

# ---------- 3b/9 发布证据硬闸（EVIDENCE-GATE-20261211） ----------
# 位置：紧随 3/9 资产定稿（白名单 + SUMS + 签名 + 归档）之后，4/9 OTA 清单 / 7/9 官网部署 /
#   8/9 双仓上传之前——本仓「证据已可取证」的最靠前位置。失败即 throw：4/9~9/9 全部未进入，
#   官网部署、OTA 部署、GitHub/Gitee 上传、tag 一律尚未执行（不存在半截发布）。
# 判定：子进程调用 scripts/release-evidence.ps1，捕获退出码与末行；末行非 EVIDENCE=OK 或 exit≠0
#   → 红字 ✗ 证据门禁失败 + RLog + throw。
# 唯一例外（-StrictEvidenceGate 可关）：新版本首次发布时线上 OTA 必然仍停在上一版（只有 7/9 才会
#   推进），release-evidence 的 [OTA 一致性] 因此报「线上 OTA 未推进」——该条在部署前结构上不可证，
#   降级为 WARN 并留痕；其余任何 FAIL 理由（清单不符 / dist exe 缺失 / BASELINE 不匹配 / 本地
#   latest.json 缺失 / 执行异常）一律中止发布。
# OTA-LOOP-20261211：该豁免必须同时「打印并 RLog 精确串 GATE=WARN(ota-pending)」供 grep 审计（豁免
#   是留痕的 WARN，不是静默放行），并必须由 7b/9 复验闭环——7/9 部署成功后重跑 evidence 时不再豁免，
#   非 EVIDENCE=OK 即中止发布。
$evScript = Join-Path $PSScriptRoot 'release-evidence.ps1'
$evPsExe  = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
if (-not (Test-Path -LiteralPath $evPsExe)) { $evPsExe = 'powershell.exe' }
if ($SkipEvidenceGate) {
    Write-Host ('  ⚠⚠ 3b/9 证据硬闸被 -SkipEvidenceGate 跳过（应急模式：本次发布物未经证据取证）；理由：' + $SkipEvidenceReason) -ForegroundColor red
    RLog '⚠⚠ 3b/9 证据硬闸被 -SkipEvidenceGate 跳过（应急模式；发布物未经 release-evidence 取证，须事后补跑并归档；7b/9 复验同样跳过——两处证据检查均被跳过）'
    RLog ('证据门禁被跳过；理由：' + $SkipEvidenceReason)   # SKIP-REASON-20261211：理由必留痕，供 grep 审计
} elseif (-not (Test-Path -LiteralPath $evScript)) {
    Write-Host ('  ✗ 证据门禁脚本缺失，发布中止（未上传任何远端）: ' + $evScript) -ForegroundColor red
    RLog ('✗ 证据门禁脚本缺失，发布中止（未上传任何远端）: ' + $evScript)
    throw '证据门禁脚本缺失，发布中止'
} else {
    Write-Host '==> 3b/9 发布证据硬闸（release-evidence.ps1）'
    $evOut = @(); $evCode = -1
    try {
        $evOut  = @(& $evPsExe -NoProfile -ExecutionPolicy Bypass -File $evScript -Version $Version -Root $root 2>&1 | ForEach-Object { "$_" })
        $evCode = $LASTEXITCODE
    } catch {
        $evOut  = @($_.Exception.Message)
        $evCode = -1
    }
    # OTA-LOOP-20261211：证据子进程退出码已落入 $evCode，必须清掉 $LASTEXITCODE——
    #   否则「豁免放行」时子进程 exit=1 会残留，导致紧随其后的 Step('4/9 …') 误判节点失败而中止发布。
    $LASTEXITCODE = 0
    $evLastRaw = @($evOut | Where-Object { $_ -and "$_".Trim() } | Select-Object -Last 1)
    $evLast = if ($evLastRaw.Count -gt 0) { [string]$evLastRaw[0] } else { '' }
    $evLast = $evLast.Trim()
    # 预发布预期判定：末行 FAIL 且「唯一」不成立项 = 线上 OTA 未推进（7/9 才推进）
    $evOtaOnly = $false
    if ($evLast -match '^EVIDENCE=FAIL:\s*(.+)$') {
        $evReasons = @(($Matches[1] -split '；') | Where-Object { $_ -and "$_".Trim() })
        if ($evReasons.Count -gt 0) {
            $evOtaOnly = $true
            foreach ($evR in $evReasons) { if ($evR.Trim() -notmatch '^线上 OTA 未推进到 v') { $evOtaOnly = $false } }
        }
    }
    $evFailed = ($evCode -ne 0) -or ($evLast -notmatch '^EVIDENCE=OK$')
    if ($evFailed -and $evOtaOnly -and (-not $StrictEvidenceGate)) {
        $evFailed = $false
        Write-Host '  ⚠ 证据门禁：仅「线上 OTA 尚未推进」不成立（预发布预期，OTA 只能由 7/9 部署推进）→ 放行；其余证据项全部通过' -ForegroundColor Yellow
        # OTA-WARN-ETA-20261211：stdout 仍保留精确串 `GATE=WARN(ota-pending)`（grep 审计口径不变）；
        #   release-log 条目改为带「发布时刻 + 复验 ETA」，让事后复盘能一眼看出这次 WARN 由哪次发布在何时产生、
        #   以及闭环责任落在 7b/9（≤30min 内）。
        $otaPublishedAt = ([DateTimeOffset]::Now).ToOffset([TimeSpan]::FromHours(8)).ToString("yyyy-MM-dd'T'HH:mm:ss'+08:00'")
        $otaWarnLine = 'GATE=WARN(ota-pending) 发布于 ' + $otaPublishedAt + '，预计 ≤30min 内由 7b/9 复验闭环'
        Write-Host '  GATE=WARN(ota-pending)' -ForegroundColor Yellow
        Write-Host ('  ' + $otaWarnLine) -ForegroundColor Yellow
        RLog ('⚠ 证据门禁放行（唯一不成立项=线上 OTA 未推进，属预发布预期）: ' + $evLast)
        RLog $otaWarnLine
    }
    if ($evFailed) {
        Write-Host '  ---------- release-evidence 输出（末 40 行） ----------' -ForegroundColor DarkGray
        foreach ($evLine in @($evOut | Select-Object -Last 40)) { Write-Host ('  | ' + $evLine) -ForegroundColor DarkGray }
        Write-Host '  ✗ 证据门禁失败，发布中止（未上传任何远端）' -ForegroundColor red
        RLog ('✗ 证据门禁失败，发布中止（未上传任何远端）: ' + $evLast + ' exit=' + $evCode)
        throw ("证据门禁失败（exit={0}；{1}）：发布中止，官网部署/OTA 部署/GitHub 与 Gitee 上传/tag 均未执行" -f $evCode, $evLast)
    }
    Write-Host ('  ✓ 证据门禁通过: ' + $evLast) -ForegroundColor Green
    RLog ('证据门禁通过: ' + $evLast)
}
Write-Host ''

# ---------- 4/9 OTA 清单 ----------
Step '4/9 OTA 清单（url=官网直链）' {
    # OTA-MANIFEST-BEFORE-GATE-20261211：清单已在 3/9 落盘（3b/9 证据硬闸取证要求），此处幂等重写。
    #   内容仅由 exe 的 sha256/size/signature 决定、无时间戳 → 与 3/9 落盘字节相同，
    #   3/9 终算的 SHA256SUMS.txt 不会因本次重写而失效（7b/9 复验 local-sums=match）。
    $sha = Write-OtaManifest -Version $Version -dist $dist -web $web -root $root
    RLog ("OTA 清单生成（sha256=" + ([string]$sha).Substring(0,12) + "…，url=官网直链）")
}

# ---------- 5/9 官网内容回写 ----------
Step '5/9 官网内容回写（version.txt / bump 工具 / 下载卡片 / 历史表 / changelog）' {
    Set-Content (Join-Path $web 'version.txt') "v$Version" -Encoding Ascii
    Write-Host '  ✓ version.txt = app 版本'
    Write-Host '  ⚠ 人工/脚本确认项（本节点不自动改内容页，防止误覆盖）:' -ForegroundColor Yellow
    Write-Host ('    a) 官网语义化版本递增: python tools/bump-site-version.py --ver ' + $SiteVersion +
                ' --date <yyyy-MM-dd> --summary "…" --item "标题|说明"（可重复；工具内置 X/Y/Z 单档+1 校验）')
    Write-Host ('    b) download.html/index.html(en) 下载卡片文件名+data-dl+data-sha+示例命令 → ' + $Version)
    Write-Host ('    c) 历史版本表只保留最新三版（含本版），历史行链接指向各自历史文件')
    Write-Host '    d) changelog.html 追加新版本条目（整页结构，勿用片段覆盖完整页）'
    Write-Host '    e) 资源缓存戳递增：main.js?v= / app-screenshot.webp?v='
    Write-Host '  完成上述项后运行 verify-site-release.ps1 -Phase Local 校验。'
    if ($Note) { RLog ("官网内容回写提示: " + $Note) }
}

# ---------- 5b/9 version-sync gate (VERSYNC-20261210) ----------
Step '5b/9 version-sync gate (check-version-sync)' {
  & (Join-Path $PSScriptRoot 'check-version-sync.ps1') -Version $Version
  if ($LASTEXITCODE -ne 0) { throw 'version-sync check failed (release blocked)' }
}

# ---------- 6/9 官网门禁-本地 ----------
# BUGFIX-20261211: 原先此处写成 -PrevAppVersion $(if (..) {..} else { (try { .. } catch { .. }) })。
#   try/catch 是「语句」而非「表达式」，`(try { .. } catch { .. })` 不是合法 PowerShell 表达式：
#   当「未传 -PrevAppVersion 且 reqpool\release-request.json 不存在」时会抛
#   "The term 'try' is not recognized as the name of a cmdlet..."，在 6/9 直接中断发布。
#   修正：先解析出有效上一版本再引用（等价语义：显式参数 > reqpool\release-request.json 的
#   currentVersion > 兜底 '1.4.8'），并且对空值也回落到兜底，避免把空串传给门禁脚本。
$prevAppVerEff = $PrevAppVersion
if (-not $prevAppVerEff) {
    try {
        $reqFile = Join-Path (Split-Path $PSScriptRoot -Parent) 'reqpool\release-request.json'
        if (Test-Path -LiteralPath $reqFile) {
            $prevAppVerEff = [string]((Get-Content $reqFile -Raw -Encoding UTF8 | ConvertFrom-Json).currentVersion)
        }
    } catch {
        $prevAppVerEff = ''
    }
}
if (-not $prevAppVerEff) { $prevAppVerEff = '1.4.8' }

Step '6/9 官网发布门禁-本地' {
  & (Join-Path $PSScriptRoot 'verify-site-release.ps1') -Version $Version -SiteVersion $SiteVersion -Phase Local -PrevAppVersion $prevAppVerEff   # R-20261208-001: 显式参数（splatting 错位规避）；BUGFIX-20261211 try 表达式已修正
    if ($LASTEXITCODE -ne 0) { throw '官网本地门禁失败（禁止部署）' }
}

# ---------- 7/9 官网部署 + OTA + 线上门禁 ----------
Step '7/9 官网部署（deploy-website.ps1：备份→上传→OTA 清单部署→权限）' {
    if ($SkipSite) { RLog '官网节点跳过（-SkipSite 应急，须人工补部署）'; return }
    # RELEASE-LOCK-20261203：正常新版发布官网 version 必然前移（v1.3.1 → v1.3.2），
    # -Force 只是跳过"防旧版重推"一致性锁（该锁针对 reqpool 自动发布后的手动旧版重推）；
    # 部署脚本自身仍有远端备份+线上门禁兜底。
    & (Join-Path $PSScriptRoot 'deploy-website.ps1') -Version $Version -Force
    if ($LASTEXITCODE -ne 0) { throw '官网部署失败' }
    & (Join-Path $PSScriptRoot 'verify-site-release.ps1') -Version $Version -SiteVersion $SiteVersion -Phase Remote
    if ($LASTEXITCODE -ne 0) { throw '官网上线门禁失败（检查回滚备份 .bak-*）' }
}

# ---------- 7b/9 发布后复验（OTA-LOOP-20261211：OTA 推进必须闭合，不再豁免） ----------
# 位置：紧随 7/9 官网部署（deploy-website.ps1）+ OTA 清单部署（regen-ota.ps1）+ 线上门禁之后，
#   8/9 双仓 Release 与 9/9 回写之前——「OTA 已推进，证据必须自洽」的最靠后、最关键时刻。
# 理由：3b/9 的「线上 OTA 未推进」豁免只是预发布期预期，不是终局结论。7/9 部署完成后线上 OTA
#   必然已推进到 v<ver>，此刻重跑 release-evidence.ps1 必须得到 EVIDENCE=OK；若不成立即说明
#   「官网/OTA 部署没真正生效」或「产物与清单/基线不自洽」，必须立刻中止——此时 8/9 双仓上传
#   与 9/9 回写均未执行，不存在把未生效版本发出去或写错发布记录的半截发布。
# -SkipEvidenceGate：3b/9 预检与 7b/9 复验「两处证据检查均被跳过」并留痕，两处均写「证据门禁被跳过；理由：<reason>」。
# -SkipSite：7/9 未部署、线上 OTA 不会推进，7b/9 结构上不可成立 → 跳过并留痕（不误判为发布失败）。
if ($SkipEvidenceGate) {
    Write-Host ('  ⚠⚠ 7b/9 发布后复验被 -SkipEvidenceGate 跳过（两处证据检查均被跳过：3b/9 预检 + 7b/9 复验）；理由：' + $SkipEvidenceReason) -ForegroundColor red
    RLog '⚠⚠ 7b/9 发布后复验被 -SkipEvidenceGate 跳过（两处证据检查均被跳过：3b/9 预检 + 7b/9 复验；须事后补跑 release-evidence 并归档）'
    RLog ('证据门禁被跳过；理由：' + $SkipEvidenceReason)   # SKIP-REASON-20261211：两处跳过均留理由
} elseif ($SkipSite) {
    Write-Host '  ⚠ 7b/9 发布后复验跳过（-SkipSite：7/9 官网/OTA 未部署，线上 OTA 不会推进，复验结构上不可成立）' -ForegroundColor Yellow
    # OTA-CLOSURE-SKIPSITE-20261211：-SkipSite 时 OTA 必然未推进，必须把「闭环未完成」写成明确待办，
    #   不允许留一条「跳过」了事（否则发布日志看起来像闭环了，实际线上仍是旧版）。
    Write-Host '    本次未部署站点，OTA 未推进；发布闭环需在部署后手动补跑 release-evidence 并追加 release-log' -ForegroundColor Yellow
    RLog '⚠ 7b/9 发布后复验跳过（-SkipSite）：本次未部署站点，OTA 未推进；发布闭环需在部署后手动补跑 release-evidence 并追加 release-log'
} elseif (-not (Test-Path -LiteralPath $evScript)) {
    Write-Host ('  ✗ 7b/9 复验脚本缺失，发布中止（未上传双仓）: ' + $evScript) -ForegroundColor red
    RLog ('✗ 7b/9 复验脚本缺失，发布中止（未上传双仓）: ' + $evScript)
    throw '复验脚本缺失，发布中止'
} else {
    Write-Host '==> 7b/9 发布后复验（OTA 已推进，重跑 release-evidence.ps1，不再豁免）'
    $rvOut = @(); $rvCode = -1
    try {
        $rvOut  = @(& $evPsExe -NoProfile -ExecutionPolicy Bypass -File $evScript -Version $Version -Root $root 2>&1 | ForEach-Object { "$_" })
        $rvCode = $LASTEXITCODE
    } catch {
        $rvOut  = @($_.Exception.Message)
        $rvCode = -1
    }
    $LASTEXITCODE = 0   # 复验退出码已落入 $rvCode，勿让子进程退出码污染后续 Step 判定
    $rvLastRaw = @($rvOut | Where-Object { $_ -and "$_".Trim() } | Select-Object -Last 1)
    $rvLast = if ($rvLastRaw.Count -gt 0) { [string]$rvLastRaw[0] } else { '' }
    $rvLast = $rvLast.Trim()
    if ($rvCode -eq 0 -and $rvLast -eq 'EVIDENCE=OK') {
        # OTA-EVIDENCE-KEYS-20261211：不只记「通过」——把本次 release-evidence 的关键行（计数行 + 终局 OK）
        #   原样追加进 release-log，使发布日志自身即可复算「哪一次复验、基线几件、重算几件」，无需再翻终端输出。
        $rvCountLine = @($rvOut | Where-Object { "$_" -match 'BASELINE-OK=\d+' } | Select-Object -Last 1)
        if ($rvCountLine.Count -gt 0) {
            $rvCountTxt = (([string]$rvCountLine[0]).Trim()) -replace '^[-|\s]+', ''
            RLog ('7b/9 复验关键行: ' + $rvCountTxt)
        } else {
            RLog '7b/9 复验关键行: BASELINE-OK 计数行缺失（本次 evidence 输出未提供计数行；终局仍为 EVIDENCE=OK）'
        }
        RLog '7b/9 复验关键行: EVIDENCE=OK'
        Write-Host '  7b/9 发布后复验通过（EVIDENCE=OK）' -ForegroundColor Green
        RLog '7b/9 发布后复验通过（EVIDENCE=OK）'
    } else {
        Write-Host '  ---------- release-evidence 输出（末 40 行） ----------' -ForegroundColor DarkGray
        foreach ($rvLine in @($rvOut | Select-Object -Last 40)) { Write-Host ('  | ' + $rvLine) -ForegroundColor DarkGray }
        Write-Host '  ✗ 发布后复验失败（OTA 已推进但证据仍不成立 → 中止；8/9 双仓上传与 9/9 回写均未执行）' -ForegroundColor red
        RLog ('✗ 发布后复验失败: ' + $rvLast + ' exit=' + $rvCode + '（8/9 双仓发布与 9/9 回写已阻止）')
        throw ("发布后复验失败（exit={0}；{1}）：8/9 双仓发布与 9/9 回写中止" -f $rvCode, $rvLast)
    }
}
Write-Host ''

# ---------- 8/9 双平台 Release ----------
Step '8/9 GitHub + Gitee Release（幂等）' {
    if ($SkipPlatform -or -not ($ghOk -or $geOk)) {
        RLog '双平台 Release 跳过（凭据预检未通过 / -SkipPlatform）——凭据恢复后补发'
        Write-Host '  ⚠ 跳过双平台（已留痕）' -ForegroundColor Yellow
        return
    }
    $exe = Join-Path $dist "XDownload-$Version-portable.exe"
    $tag = "v$Version"
    $body = if ($Note) { $Note } else { "XDownload v$Version 正式版。详见 changelog。" }
    if ($ghOk) {
        $gh = (("url=https://github.com`n" | & $gitExe credential fill 2>$null | Select-String '^password=').Line -replace '^password=','')
        $h = @{ Authorization = "Bearer $gh"; 'User-Agent' = 'xd-release' }
        $rel = $null
        try { $rel = Invoke-RestMethod -Uri "https://api.github.com/repos/EasySSHCN/XDownload/releases/tags/$tag" -Headers $h } catch {}
        if (-not $rel) {
            $payload = @{ tag_name = $tag; name = "XDownload $tag"; body = $body; draft = $false } | ConvertTo-Json
            $rel = Invoke-RestMethod -Uri 'https://api.github.com/repos/EasySSHCN/XDownload/releases' -Method Post -Headers $h -ContentType 'application/json; charset=utf-8' -Body ([Text.Encoding]::UTF8.GetBytes($payload))
        }
        $have = @($rel.assets | ForEach-Object { $_.name })
        # PKG-ONLY-20261207:存在才上传(zip 已停产,src 可选)
        foreach ($f in @("XDownload-$Version-portable.exe", "XDownload-$Version-portable.exe.sig",
                         'latest.json', 'SHA256SUMS.txt', "XDownload-src-$Version.tar.gz",
                         "XDownload-$Version-win32-x64-portable.zip")) {
            if ($have -contains $f) { continue }
            $lf = Join-Path $dist $f
            if (-not (Test-Path $lf)) { Write-Host "    - 跳过(未产出): $f"; continue }
            $up = ($rel.upload_url -replace '\{\?.*','') + "?name=$f"
            Invoke-RestMethod -Uri $up -Method Post -Headers $h -ContentType 'application/octet-stream' -InFile $lf | Out-Null
        }
        RLog 'GitHub Release 发布/补传完成'
    } else { RLog 'GitHub Release 跳过（token 失效）' }
    if ($geOk) {
        $ge = (("url=https://gitee.com`n" | & $gitExe credential fill 2>$null | Select-String '^password=').Line -replace '^password=','')
        $gr = $null
        try { $gr = Invoke-RestMethod -Uri "https://gitee.com/api/v5/repos/easyssh/XDownload/releases/tags/$tag`?access_token=$ge" } catch {}
        if (-not $gr -or -not $gr.id) {
            $gb = @{ access_token = $ge; tag_name = $tag; target_commitish = 'main'; name = "XDownload $tag"; body = $body } | ConvertTo-Json
            $gr = Invoke-RestMethod -Uri 'https://gitee.com/api/v5/repos/easyssh/XDownload/releases' -Method Post -Headers @{ 'Content-Type'='application/json; charset=utf-8' } -Body ([Text.Encoding]::UTF8.GetBytes($gb))
        }
        # PKG-ONLY-20261207:存在才上传(zip 已停产,src 可选)
        foreach ($f in @("XDownload-$Version-portable.exe", "XDownload-$Version-portable.exe.sig",
                         "XDownload-src-$Version.tar.gz", "XDownload-$Version-win32-x64-portable.zip")) {
            $lf = Join-Path $dist $f
            if (-not (Test-Path $lf)) { Write-Host "    - 跳过(未产出): $f"; continue }
            # 2026-12-11（P0）：Gitee 上传此前 `| Out-Null` 吞掉失败（「附件配额 1GB 已满」导致 exe 从未上传）。
            # 现同时捕获 HTTP 状态与响应体：非 2xx 或响应含 message → 打印原因并 fail（禁止假绿）。
            $gresp = & curl.exe -sS -X POST -w "`n%{http_code}" -F "access_token=$ge" -F "file=@$lf" "https://gitee.com/api/v5/repos/easyssh/XDownload/releases/$($gr.id)/attach_files" 2>&1
            $gcode = ""
            $gbody = ""
            if ($gresp.Count -gt 0) {
                $gcode = ([string]$gresp[-1]).Trim()
                if ($gresp.Count -gt 1) { $gbody = (($gresp[0..($gresp.Count-2)]) -join "`n").Trim() }
            }
            $gok = ($gcode -match '^2[0-9][0-9]$') -and ($gbody -notmatch '"message"')
            if (-not $gok) {
                $why = if ($gbody) { $gbody } else { "HTTP $gcode" }
                Write-Host ("    ✗ Gitee 上传失败 {0}: {1}" -f $f, $why) -ForegroundColor Red
                RLog ("Gitee 上传失败 $f : HTTP $gcode $why")
                throw "Gitee 附件上传失败（$f）：HTTP $gcode $why"
            }
            Write-Host "    ✓ Gitee 附件 $f（HTTP $gcode）"
        }
        RLog ("Gitee Release 发布完成（id=$($gr.id)）")
    } else { RLog 'Gitee Release 跳过（token 失效）' }
}

# ---------- 9/9 回写 ----------
# POOL-AUTOWRITE-20261212：此前 9/9 在 release-request.json 缺失时只打一行「需求池回写跳过」，
#   产物已发布但需求池没被回写，却没有任何失败信号（发布日志里 9 次发布全是静默跳过）。
#   现改为：标志缺失 → 自动生成（字段名以 scripts\pool-close.py:46 读取 pendingIds 为准），
#   再走 pool-close.py -v <Version>（不带 -ids，由标志文件驱动）；池中无可回写条目 → 明确记一行跳过，不算失败。
Step '9/9 发布后回写' {
    $flagPath = Join-Path $root 'reqpool\release-request.json'
    $poolPath = Join-Path $root 'reqpool\requirements-pool.json'
    $closer   = Join-Path $PSScriptRoot 'pool-close.py'

    if (-not (Test-Path -LiteralPath $flagPath)) {
        $pendingIds = @()
        try {
            $poolObj = Get-Content -LiteralPath $poolPath -Raw -Encoding UTF8 | ConvertFrom-Json
            $pendingIds = @($poolObj.items | Where-Object { $_.status -in @('已完成开发', '已开发') } |
                            ForEach-Object { [string]$_.id })
        } catch {
            RLog ('✗ 9/9 需求池读取失败，无法自动生成回写标志: ' + $_.Exception.Message)
            throw ('需求池读取失败：' + $_.Exception.Message)
        }

        if ($pendingIds.Count -eq 0) {
            RLog '9/9 需求池回写：无待回写条目（跳过）'
        } else {
            $flag = [ordered]@{
                currentVersion = [string]$prevAppVerEff
                version        = [string]$Version
                pendingIds     = $pendingIds
            }
            $flag | ConvertTo-Json -Depth 6 | Set-Content -LiteralPath $flagPath -Encoding UTF8
            RLog ('9/9 需求池回写：自动生成 release-request.json（currentVersion=' + $prevAppVerEff + '，待回写 ' + $pendingIds.Count + ' 条）')
            & $py $closer -v $Version
            $closeCode = $LASTEXITCODE
            $LASTEXITCODE = 0
            if ($closeCode -ne 0) {
                RLog ('✗ 9/9 需求池回写失败（pool-close exit=' + $closeCode + '；标志文件保留以便重试）')
                throw ("需求池回写失败（pool-close exit={0}）" -f $closeCode)
            }
            RLog ('9/9 需求池回写：自动生成标志并回写 ' + $pendingIds.Count + ' 条')
        }
    } else {
        & $py $closer -v $Version
        $closeCode = $LASTEXITCODE
        $LASTEXITCODE = 0
        if ($closeCode -ne 0) {
            RLog ('✗ 9/9 需求池回写失败（pool-close exit=' + $closeCode + '）')
            throw ("需求池回写失败（pool-close exit={0}）" -f $closeCode)
        }
        RLog '9/9 需求池回写：按既有标志回写完成'
    }
    RLog "发布流程完成 ✓（v$Version / 官网 v$SiteVersion）"
}

Write-Host "`n发布完成 ✓ v$Version（官网 v$SiteVersion）" -ForegroundColor Green
