# test-evidence-gate.ps1 —— 「发布证据硬闸」dry-run 证明（EVIDENCE-GATE-20261211 配套自测）
#
# 目的：不触碰真实发布、不写仓库 dist\、不调用任何远端写接口，证明四件事：
#   [A] 证据自洽（正常副本）         → release-evidence.ps1 末行 EVIDENCE=OK（exit 0）
#   [B] 篡改产物字节（清单哈希不符） → 末行 EVIDENCE=FAIL（exit 1）并打印 MISMATCH —— 硬闸「有牙齿」
#   [C] 真实 release.ps1 在 3b/9 硬闸处 throw 中止：退出码≠0、release-log 留痕，
#       且 4/9 OTA 清单 / 5/9 官网回写 / 7/9 官网部署 / 8/9 双仓上传 全部未执行（远端零写入的等价证明）
#   [D] -SkipEvidenceGate 应急口子：只跳过硬闸、必须留痕警告 **且必须带 -SkipEvidenceReason**，
#       release-log 记「证据门禁被跳过；理由：<reason>」，流程能继续走到 9/9（证明确为「闸」而非死结）
#   [F] -SkipEvidenceGate 无 -SkipEvidenceReason → 0/9 立即 throw（用法提示），1/9 起零执行 = 不可隐式绕过
#
# 做法：证据根（release-evidence.ps1 的 -Root）指向 %TEMP%\xd-gate-test-<pid>，在临时目录造最小产物
#   （exe / exe.sig / latest.json / SHA256SUMS.txt），完全不碰仓库 dist\v1.4.14 与 软件端\。
#   [C][D] 建一次性发布沙盘：拷贝真实 release.ps1 + release-evidence.ps1 + 桩脚本（build/smoke/archive/
#   version-sync/site-gate）+ 临时 Ed25519 钥（xd-tools keygen 现生成，不用生产私钥），以
#   -SkipBuild -SkipSite -SkipPlatform 跑真实流程直到硬闸（-SkipSmoke 已废弃，传入即 0/9 throw）。
#   关于 -SkipUpload：release.ps1 没有该参数——上传只发生在 8/9（GitHub/Gitee，由 -SkipPlatform 关闭），
#   7/9 官网部署与 OTA 部署由 -SkipSite 关闭；沙盘的 release.ps1 以 $PSScriptRoot 父目录为根（=临时目录），
#   即使误入也不可能指向真实仓库，故本测试全程零真实远端写入（仅 release-evidence 自身的只读 GET）。
#
# 用法： powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\test-evidence-gate.ps1 [-TestVersion 0.0.1] [-KeepTemp]
# 终局： GATE-SELFTEST=OK / GATE-SELFTEST=FAIL（exit 0/1）；临时目录 0 残留。
#
# ==== 红线与本机闸（LB 2026-12-13 21:41，最高优先级）====
# 红线：禁止在本机运行被测产品的 Windows 端可执行文件（XDownload*.exe / xd-tools.exe / 任何 build 出的 exe）。
# 本脚本会 `xd-tools keygen/sign`（沙盘临时钥）并驱动沙盘 release.ps1，属"起被测 exe"一族。
# 本机闸默认拒绝：不传 -AllowRunOnThisMachine 时，立即打印
#   EVIDENCE-GATE-SELFTEST=UNVERIFIED(本机禁跑Windows端) 并 exit 0（"待环境"，与 OK/FAIL 可区分）。
# 传 -AllowRunOnThisMachine 才走原行为，且输出 WARN 一行；仅限 CH-D 或 LB 明确授权场景。
# 替代路径：① 单测 go test ./...；② 静态校验（脚本存在性/语法 parse）；③ CH-D；④ 线上回读。
param(
    # 临时证据根的伪版本号：刻意选「低于线上」的版本，让 release-evidence 的 [OTA 一致性] 走
    # 「历史版本，只提示不判 FAIL」分支，从而使 A 分支能真正拿到 EVIDENCE=OK。
    [string]$TestVersion = '0.0.1',
    [switch]$KeepTemp,     # 调试用：保留临时目录并打印路径
    [switch]$AllowRunOnThisMachine   # 默认拒绝：不传则本机禁跑被测 Windows exe
)

$ErrorActionPreference = 'Stop'

# ---- 本机闸（默认拒绝）：沙盘构建/起 exe 全部不发生 ----
if (-not $AllowRunOnThisMachine) {
    Write-Output 'EVIDENCE-GATE-SELFTEST localrun=DENIED(本机禁跑Windows端) sandbox=skipped xd-tools=skipped'
    Write-Output 'EVIDENCE-GATE-SELFTEST=UNVERIFIED(本机禁跑Windows端)'
    Write-Output 'EVIDENCE-GATE-SELFTEST 替代路径: ① go test ./...；② 静态校验（脚本存在性/语法 parse）；③ CH-D 上带 -AllowRunOnThisMachine；④ 线上回读'
    exit 0
}
Write-Output 'WARN: 本机运行违反 LB 2026-12-13 21:41 红线，仅在 CH-D/LB 授权场景使用'

$script:OkAll = $true

$repo  = Split-Path $PSScriptRoot -Parent
$gateScript = Join-Path $PSScriptRoot 'release-evidence.ps1'
$relScript  = Join-Path $PSScriptRoot 'release.ps1'
$psExe = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
if (-not (Test-Path -LiteralPath $psExe)) { $psExe = 'powershell.exe' }

$tmp     = Join-Path ([IO.Path]::GetTempPath()) ("xd-gate-test-" + $PID)
$exeName = "XDownload-$TestVersion-portable.exe"
$sigName = "$exeName.sig"
$logTag  = "xd-gate-test-$PID"

function Check([bool]$cond, [string]$label) {
    if ($cond) { Write-Host ('  [PASS] ' + $label) -ForegroundColor Green }
    else { Write-Host ('  [FAIL] ' + $label) -ForegroundColor Red; $script:OkAll = $false }
}

# 统一子进程调用：stderr 必须落进同一个日志文件，不能在父进程升格为终止错误（否则后续输出被截断）
function Invoke-Cli {
    param([string]$ExePath, [string[]]$ArgList)
    $logPath = Join-Path ([IO.Path]::GetTempPath()) ("xd-gate-cli-" + [guid]::NewGuid().ToString('N') + '.log')
    $code = -1
    $prevEap = $ErrorActionPreference
    try {
        $ErrorActionPreference = 'Continue'
        & $ExePath @ArgList *> $logPath
        $code = $LASTEXITCODE
        if ($null -eq $code) { $code = -1 }
    } catch {
        $code = -1
    } finally {
        $ErrorActionPreference = $prevEap
    }
    $lines = @()
    if (Test-Path -LiteralPath $logPath) {
        try { $lines = @(Get-Content -LiteralPath $logPath) } catch { }
        Remove-Item -LiteralPath $logPath -Force -ErrorAction SilentlyContinue
    }
    $ne = @($lines | Where-Object { $_ -and "$_".Trim() })
    $last = ''
    if ($ne.Count -gt 0) { $last = ([string]$ne[$ne.Count - 1]).Trim() }
    return [pscustomobject]@{ Code = [int]$code; Lines = $lines; Last = $last }
}

function Write-TextNoBom([string]$path, [string[]]$lines) {
    [IO.File]::WriteAllLines($path, $lines, [Text.UTF8Encoding]::new($false))
}
# 含中文的桩脚本必须带 BOM（Windows PowerShell 5.1 无 BOM 按 GBK 解码，含中文的 .ps1 加载阶段即损坏）
function Write-TextBom([string]$path, [string[]]$lines) {
    [IO.File]::WriteAllLines($path, $lines, [Text.UTF8Encoding]::new($true))
}
function Read-LogText([string]$path) {
    if (Test-Path -LiteralPath $path) { return [IO.File]::ReadAllText($path, [Text.Encoding]::UTF8) }
    return ''
}

Write-Output "## 发布证据硬闸 dry-run 自测（$logTag / TestVersion=$TestVersion / $(Get-Date -Format s)）"
Write-Output "   gate : $gateScript"
Write-Output "   root : $tmp"
Write-Output ''

try {
    # ---------------------------------------------------------------- 构造最小产物（临时证据根）
    if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp -Recurse -Force }
    $distA = Join-Path $tmp ("dist\v" + $TestVersion)
    New-Item -ItemType Directory -Path $distA -Force | Out-Null
    New-Item -ItemType Directory -Path (Join-Path $tmp 'reqpool') -Force | Out-Null

    $exeA = Join-Path $distA $exeName
    $sigA = Join-Path $distA $sigName
    $latA = Join-Path $distA 'latest.json'
    Write-TextNoBom $exeA @(('XD-GATE-DRYRUN-EXE-' + $TestVersion) * 8)
    Write-TextNoBom $sigA @(('ab' * 64))
    $shaA  = (Get-FileHash -LiteralPath $exeA -Algorithm SHA256).Hash.ToLower()
    $sizeA = (Get-Item -LiteralPath $exeA).Length
    Write-TextNoBom $latA @(
        '{',
        '  "version":  "' + $TestVersion + '",',
        '  "channel":  "stable",',
        '  "full":  {',
        '    "url":  "https://example.invalid/v' + $TestVersion + '/' + $exeName + '",',
        '    "sha256":  "' + $shaA + '",',
        '    "size":  ' + $sizeA + ',',
        '    "signature":  "' + (('cd' * 64)) + '"',
        '  }',
        '}'
    )
    $sumLines = @()
    foreach ($n in @($exeName, $sigName, 'latest.json')) {
        $p = Join-Path $distA $n
        $sumLines += ((Get-FileHash -LiteralPath $p -Algorithm SHA256).Hash.ToLower() + '  ' + $n)
    }
    Write-TextNoBom (Join-Path $distA 'SHA256SUMS.txt') $sumLines
    # 证据脚本会读需求池统计（缺失不致命，但补齐可让输出干净、等价于真实根结构）
    Write-TextNoBom (Join-Path $tmp 'reqpool\requirements-pool.json') @('{ "items": [] }')
    Write-Host ('   临时产物: ' + $distA + '（exe/sig/latest.json/SHA256SUMS.txt）')
    Write-Host ('   仓库 dist 参与情况: ' + (Test-Path -LiteralPath (Join-Path $repo ('dist\v' + $TestVersion))))
    Write-Host ''

    # ---------------------------------------------------------------- A) 正常副本 → EVIDENCE=OK
    Write-Output '[A] 正常副本（清单与产物自洽）→ 期望 EVIDENCE=OK / exit 0'
    $rA = Invoke-Cli $psExe @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', $gateScript, '-Version', $TestVersion, '-Root', $tmp)
    Write-Output ('   exit=' + $rA.Code + '  末行=' + $rA.Last)
    Check ($rA.Code -eq 0) ("A1 exit=0（实际 {0}）" -f $rA.Code)
    Check ($rA.Last -eq 'EVIDENCE=OK') ("A2 末行=EVIDENCE=OK（实际 '{0}'）" -f $rA.Last)
    Check (@($rA.Lines | Where-Object { "$_" -match 'MISMATCH|MISSING' }).Count -eq 0) 'A3 输出无 MISMATCH/MISSING'
    Check (@($rA.Lines | Where-Object { "$_" -match 'BASELINE-OK ' }).Count -ge 1) 'A4 输出含 BASELINE-OK 显式判定'
    Write-Output ''

    # ---------------------------------------------------------------- B) 篡改副本 → EVIDENCE=FAIL
    Write-Output '[B] 篡改副本（exe 追加字节，清单哈希不再匹配）→ 期望 EVIDENCE=FAIL / exit 1'
    Add-Content -LiteralPath $exeA -Value 'TAMPERED-AFTER-MANIFEST' -Encoding ASCII
    $shaBad = (Get-FileHash -LiteralPath $exeA -Algorithm SHA256).Hash.ToLower()
    $rB = Invoke-Cli $psExe @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', $gateScript, '-Version', $TestVersion, '-Root', $tmp)
    Write-Output ('   exit=' + $rB.Code + '  末行=' + $rB.Last)
    Check ($rB.Code -eq 1) ("B1 exit=1（实际 {0}）" -f $rB.Code)
    Check ($rB.Last -match '^EVIDENCE=FAIL') ("B2 末行=EVIDENCE=FAIL…（实际 '{0}'）" -f $rB.Last)
    Check (@($rB.Lines | Where-Object { "$_" -match ('MISMATCH ' + [regex]::Escape($exeName)) }).Count -ge 1) ("B3 输出含 MISMATCH {0}" -f $exeName)
    Check (@($rB.Lines | Where-Object { "$_" -match [regex]::Escape($shaA) }).Count -ge 1) 'B4 MISMATCH 行回显「清单记录值」（篡改前 sha256）'
    Check (@($rB.Lines | Where-Object { "$_" -match [regex]::Escape($shaBad) }).Count -ge 1) 'B5 MISMATCH 行回显「实际值」（篡改后 sha256）'
    Check ($rB.Last -match '清单校验') 'B6 FAIL 原因含「清单校验」（中文判据，管道捕获无乱码）'
    Write-Output ''

    # ---------------------------------------------------------------- 沙盘准备（C/D 共用）
    Write-Output '[C] 真实 release.ps1 跑一次沙盘（archive 桩在 3/9 末尾篡改 exe）→ 期望硬闸抛错中止'
    $h     = Join-Path $tmp 'rl-harness'
    $hScr  = Join-Path $h 'scripts'
    $hDist = Join-Path $h ("dist\v" + $TestVersion)
    New-Item -ItemType Directory -Path $hScr   -Force | Out-Null
    New-Item -ItemType Directory -Path $hDist  -Force | Out-Null
    New-Item -ItemType Directory -Path (Join-Path $h 'reqpool') -Force | Out-Null
    New-Item -ItemType Directory -Path (Join-Path $h 'secrets\keys') -Force | Out-Null
    New-Item -ItemType Directory -Path (Join-Path $h 'website\versions') -Force | Out-Null
    New-Item -ItemType Directory -Path (Join-Path $h ('软件端\v' + $TestVersion + '\产物')) -Force | Out-Null
    Copy-Item -LiteralPath $relScript  -Destination (Join-Path $hScr 'release.ps1') -Force
    Copy-Item -LiteralPath $gateScript -Destination (Join-Path $hScr 'release-evidence.ps1') -Force
    # 桩：构建/冒烟/版本同步/官网本地门禁 恒过；归档在 3/9 末尾篡改产物（模拟「定稿后产物被改」这一真实风险）
    Write-TextNoBom (Join-Path $hScr 'build-single-portable.ps1') @('param([string]$Version)', 'exit 0')
    # SMOKE-NOSKIP-20261212 / SMOKE-CAPTURE-20261212：冒烟桩输出**机器判据** SMOKE-RESULT=PASS
    #   （stdout；release.ps1 2/9 用 *>&1 捕获），且不再接受 -SkipSmoke；含中文 → Write-TextBom。
    Write-TextBom (Join-Path $hScr 'smoke-gate.ps1') @('param([string]$Version, [switch]$SkipSmoke)',
        'if ($SkipSmoke) { throw "冒烟门禁未通过，发布中止（-SkipSmoke 已废弃）" }',
        'Write-Output "SMOKE-RESULT=PASS"',
        'exit 0')
    Write-TextNoBom (Join-Path $hScr 'check-version-sync.ps1') @('param([string]$Version)', 'exit 0')
    Write-TextNoBom (Join-Path $hScr 'verify-site-release.ps1') @('param([string]$Version, [string]$SiteVersion, [string]$Phase, [string]$PrevAppVersion)', 'exit 0')
    Write-TextNoBom (Join-Path $hScr 'archive-release.ps1') @(
        'param([string]$Version)',
        '$root = Split-Path $PSScriptRoot -Parent',
        '$p = Join-Path $root ("dist\v" + $Version + "\XDownload-" + $Version + "-portable.exe")',
        'Add-Content -LiteralPath $p -Value "TAMPERED-BY-ARCHIVE-STUB" -Encoding ASCII',
        'exit 0'
    )
    $hExe = Join-Path $hDist $exeName
    Write-TextNoBom $hExe @(('XD-GATE-HARNESS-EXE-' + $TestVersion) * 8)
    Write-TextNoBom (Join-Path $h 'reqpool\requirements-pool.json') @('{ "items": [] }')
    Copy-Item -LiteralPath (Join-Path $repo 'xd-tools.exe') -Destination (Join-Path $h 'xd-tools.exe') -Force
    Push-Location (Join-Path $h 'secrets\keys')
    $kg = Invoke-Cli (Join-Path $h 'xd-tools.exe') @('keygen')
    Pop-Location
    Check ($kg.Code -eq 0) ("C1 临时 Ed25519 钥已生成（keygen exit={0}，未使用生产私钥）" -f $kg.Code)
    # 预签名一次：Ed25519 签名确定性，3/9 内重复签名产生相同 .sig 字节，
    # 使沙盘里唯一的清单失配原因就是「归档桩篡改 exe」，判据干净。
    $pre = Invoke-Cli (Join-Path $h 'xd-tools.exe') @('sign', $hExe, (Join-Path $h 'secrets\keys\private.key'))
    Check ($pre.Code -eq 0) ("C2 预签名成功（sign exit={0}）" -f $pre.Code)

    $rC = Invoke-Cli $psExe @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', (Join-Path $hScr 'release.ps1'),
                             '-Version', $TestVersion, '-SiteVersion', '9.9.9',
                             '-SkipBuild', '-SkipSite', '-SkipPlatform', '-PrevAppVersion', $TestVersion, '-Note', 'gate dry-run')
    Write-Output ('   exit=' + $rC.Code + '  末行=' + $rC.Last)
    Check ($rC.Code -ne 0) ("C3 release.ps1 退出码≠0（实际 {0}）" -f $rC.Code)
    Check (@($rC.Lines | Where-Object { "$_" -match '3b/9' }).Count -ge 1) 'C4 输出经过 3b/9 硬闸节点'
    Check (@($rC.Lines | Where-Object { "$_" -match 'EVIDENCE=FAIL' }).Count -ge 1) 'C5 硬闸子进程证据末行被回显（EVIDENCE=FAIL）'
    $hLog = Join-Path $hScr 'release-log.md'
    $logC = Read-LogText $hLog
    Check (Test-Path -LiteralPath $hLog) 'C6 release-log.md 已生成'
    Check ($logC -match '证据门禁失败，发布中止（未上传任何远端）') 'C7 release-log 记录「✗ 证据门禁失败，发布中止（未上传任何远端）」'
    Check ($logC -match 'exit=1') 'C8 release-log 记录证据退出码 exit=1'
    Check (-not ($logC -match '证据门禁通过')) 'C9 release-log 未出现「证据门禁通过」（不得假绿）'
    # 后续节点零执行 = 远端零写入
    # OTA-MANIFEST-BEFORE-GATE-20261211：3/9 资产定稿现已落盘 latest.json（3b/9 取证需要），
    #   「沙盘 dist 无 latest.json」不再是 4/9 未执行的判据 → 改用 4/9 独有的 RLog 标记「OTA 清单生成」。
    Check (-not ($logC -match 'OTA 清单生成')) 'C10 4/9 OTA 清单未执行（release-log 无「OTA 清单生成」条目）'
    Check (-not (Test-Path -LiteralPath (Join-Path $h 'website\version.txt'))) 'C11 5/9 官网回写未执行（无 website\version.txt）'
    Check (@($rC.Lines | Where-Object { "$_" -match '==> 4/9|==> 5/9|==> 7/9|==> 8/9' }).Count -eq 0) 'C12 输出无 4/9~8/9 节点横幅'
    Check (-not (Test-Path -LiteralPath (Join-Path $h 'releases'))) 'C13 无 releases 归档/上传写入'
    Write-Output ''

    # ---------------------------------------------------------------- D) -SkipEvidenceGate 留痕 + 流程可继续
    Write-Output '[D] 同一沙盘加 -SkipEvidenceGate -SkipEvidenceReason（SKIP-REASON-20261211）再跑 → 期望留痕警告+理由、不伪造通过、流程走到 9/9'
    Remove-Item -LiteralPath $hLog -Force -ErrorAction SilentlyContinue
    $skipReasonD = '自测：验证 -SkipEvidenceGate 留痕（dry-run 沙盘，无真实发布）'
    $rD = Invoke-Cli $psExe @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', (Join-Path $hScr 'release.ps1'),
                             '-Version', $TestVersion, '-SiteVersion', '9.9.9',
                             '-SkipBuild', '-SkipSite', '-SkipPlatform', '-PrevAppVersion', $TestVersion, '-SkipEvidenceGate',
                             '-SkipEvidenceReason', $skipReasonD,
                             '-Note', 'gate skip dry-run')
    $logD = Read-LogText $hLog
    Write-Output ('   exit=' + $rD.Code + '  末行=' + $rD.Last)
    Check ($logD -match '证据硬闸被 -SkipEvidenceGate 跳过') 'D1 -SkipEvidenceGate 时 release-log 留痕警告'
    Check (-not ($logD -match '证据门禁通过')) 'D2 -SkipEvidenceGate 时不伪造「门禁通过」记录'
    Check ($rD.Code -eq 0) ("D3 跳闸后流程正常走完，exit=0（实际 {0}）" -f $rD.Code)
    Check ($logD -match 'OTA 清单生成') 'D4 跳闸后 4/9 OTA 清单确实执行（对照 C10：release-log 出现「OTA 清单生成」）'
    Check ($logD -match '发布流程完成') 'D5 流程走到 9/9（release-log 出现「发布流程完成」）'
    Check ($logD -match ('证据门禁被跳过；理由：' + [regex]::Escape($skipReasonD))) 'D6 release-log 记录「证据门禁被跳过；理由：<reason>」（理由逐字留痕，可 grep 审计）'
    Check ($logD -match '两处证据检查均被跳过') 'D7 仍保留「两处证据检查均被跳过」留痕'
    Check (@($rD.Lines | Where-Object { "$_" -match '证据门禁被跳过；理由：' }).Count -ge 1) 'D8 stdout 同样打印跳过理由'
    Write-Output ''

    # ---------------------------------------------------------------- F) 无理由跳过 → throw（不可隐式绕过）
    Write-Output '[F] 同沙盘 -SkipEvidenceGate 但不给 -SkipEvidenceReason → 期望 0/9 立即 throw、1/9 起零执行'
    Remove-Item -LiteralPath $hLog -Force -ErrorAction SilentlyContinue
    $rF = Invoke-Cli $psExe @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', (Join-Path $hScr 'release.ps1'),
                             '-Version', $TestVersion, '-SiteVersion', '9.9.9',
                             '-SkipBuild', '-SkipSite', '-SkipPlatform', '-PrevAppVersion', $TestVersion, '-SkipEvidenceGate',
                             '-Note', 'gate skip no-reason dry-run')
    $logF = Read-LogText $hLog
    Write-Output ('   exit=' + $rF.Code + '  末行=' + $rF.Last)
    Check ($rF.Code -ne 0) ("F1 无理由跳过退出码≠0（实际 {0}）" -f $rF.Code)
    Check (@($rF.Lines | Where-Object { "$_" -match '证据门禁跳过必须给出理由' }).Count -ge 1) 'F2 抛错信息含「证据门禁跳过必须给出理由」（多行错误回显，按整段输出判定）'
    Check (@($rF.Lines | Where-Object { "$_" -match 'SkipEvidenceReason' }).Count -ge 1) 'F3 抛错带用法提示（含参数名 -SkipEvidenceReason）'
    Check (@($rF.Lines | Where-Object { "$_" -match '==> 1/9' }).Count -eq 0) 'F4 1/9 凭据预检未执行（0/9 即中止，不存在隐式绕过前的任何节点）'
    Check (@($rF.Lines | Where-Object { "$_" -match '==> 3b/9|==> 4/9' }).Count -eq 0) 'F5 3b/9 与 4/9 均未执行（证据闸未被"静默跳过"）'
    Check ($logF -match '-SkipEvidenceGate 缺少 -SkipEvidenceReason') 'F6 release-log 记录无理由跳过被拒绝'
    Check (-not ($logF -match '证据门禁被跳过；理由：')) 'F7 release-log 无「证据门禁被跳过；理由：」（拒绝时不产生跳过留痕）'
    Write-Output ''
}
catch {
    Write-Host ('  [FAIL] 自测异常: ' + $_.Exception.Message) -ForegroundColor Red
    Write-Host ($_.ScriptStackTrace)
    $script:OkAll = $false
}
finally {
    # ---------------------------------------------------------------- 清理 + 0 残留断言
    Write-Host ''
    if ($KeepTemp) {
        Write-Host ('  [INFO] -KeepTemp：保留 ' + $tmp + '（不做残留断言）')
    } else {
        if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue }
        Write-Host '[E] 清理临时目录'
        Check (-not (Test-Path -LiteralPath $tmp)) ('E1 临时目录 0 残留（已删除 ' + $tmp + '）')
        Check (-not (Test-Path -LiteralPath (Join-Path $repo ('dist\v' + $TestVersion)))) ('E2 仓库 dist\v{0} 未被创建（真实产物位未触碰）' -f $TestVersion)
    }
}

Write-Output ''
if ($script:OkAll) {
    Write-Output 'GATE-SELFTEST=OK'
    if ($KeepTemp) { Write-Output '(临时目录已按 -KeepTemp 保留，残留断言跳过)' }
    exit 0
} else {
    Write-Output 'GATE-SELFTEST=FAIL'
    exit 1
}
