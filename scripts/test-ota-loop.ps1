# test-ota-loop.ps1 —— 「OTA 首发豁免 → 发布后复验闭环」dry-run 证明（OTA-LOOP-20261211 配套自测）
#
# 证明 LEAD 批准口径全部落地：
#   「保留 OTA 首发放行，但豁免仅限『唯一不成立项 = OTA 未推进』；须留痕 GATE=WARN(ota-pending)；
#     OTA 推进后重跑 evidence 必须 EVIDENCE=OK。」
#
#   [A] 3b/9 仅「线上 OTA 未推进」→ 放行，且 stdout 与 release-log 均含精确串 GATE=WARN(ota-pending)；
#       7/9 部署（桩）成功后 7b/9 复验 EVIDENCE=OK → 打印「7b/9 发布后复验通过（EVIDENCE=OK）」
#       → 流程继续走到 9/9。
#   [B] 3b/9 同上放行，但 7b/9 复验非 OK → 红字 + release-log「✗ 发布后复验失败」+ throw：
#       8/9 双仓发布与 9/9 回写**均未执行**（输出无 ==> 8/9、==> 9/9 横幅，无「发布流程完成」）。
#   [C] 双 OK（3b 与 7b 均 EVIDENCE=OK）→ 无 GATE=WARN 留痕，7b 通过，流程到 9/9（豁免非必需路径）。
#   [D] -SkipEvidenceGate **+ -SkipEvidenceReason**（SKIP-REASON-20261211）→ 3b/9 与 7b/9「两处证据检查均被
#       跳过」留痕、两处均写「证据门禁被跳过；理由：<reason>」，且 release-evidence **一次都没被
#       调用**（不伪造通过、不静默跳过），流程仍能走到 9/9。
#   [F] -SkipEvidenceGate 但**缺** -SkipEvidenceReason → 0/9 立即 throw（打印用法）：evidence 0 次调用、
#       4/9 起零执行 —— 证明「跳过证据门禁」不存在隐式绕过路径。
#   [E] 全部沙盘用完即删，0 残留；仓库 dist\v<TestVersion> 与 软件端 未被创建。
#
# 做法（沙盘 + 桩；零远端写入，不碰仓库 dist\ 与 软件端\）：
#   每个用例在 %TEMP%\xd-ota-loop-<pid>\<case>\ 造**独立**发布沙盘：拷贝真实 release.ps1，其余同级脚本
#   全部用桩；其中 **release-evidence.ps1 也是桩**——按 .evidence-plan.txt 的第 n 行决定第 n 次调用
#   的输出（ota-pending / fail-other / ok）。因此能精确模拟真实时序「3b 时线上 OTA 仍停在上一版 →
#   7/9 部署推进 OTA → 7b 复验」，而不需要任何网络（真实 release-evidence 会访问 xdownload.cn）。
#   桩调用次数写入 .evidence-calls.txt，用于断言 7b/9 **确实重跑了一次** evidence（而不是复用 3b 结果）。
#   沙盘 release.ps1 以 $PSScriptRoot 的父目录（沙盘根）为仓库根，7/9 官网部署与 8/9 上传分别由
#   deploy-website.ps1 桩与 -SkipPlatform 关闭——即使误入也不可能触及真实仓库或真实远端。
#
# 用法： powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\test-ota-loop.ps1 [-TestVersion 1.0.1] [-KeepTemp]
# 终局： OTA-LOOP-SELFTEST=OK 与 GATE-SELFTEST=OK 同时打印（两串均可 grep）；exit 0/1；临时目录 0 残留。
#
# ==== 红线与本机闸（LB 2026-12-13 21:41，最高优先级）====
# 红线：禁止在本机运行被测产品的 Windows 端可执行文件（XDownload*.exe / xd-tools.exe / 任何 build 出的 exe）。
# 本脚本会 `xd-tools keygen/sign`（沙盘临时钥）并驱动沙盘 release.ps1，属"起被测 exe"一族。
# 本机闸默认拒绝：不传 -AllowRunOnThisMachine 时，立即打印
#   OTA-LOOP-SELFTEST=UNVERIFIED(本机禁跑Windows端) 并 exit 0（"待环境"，与 OK/FAIL 可区分）。
# 传 -AllowRunOnThisMachine 才走原行为，且输出 WARN 一行；仅限 CH-D 或 LB 明确授权场景。
# 替代路径：① 单测 go test ./...；② 静态校验（脚本存在性/语法 parse）；③ CH-D；④ 线上回读。
param(
    # 沙盘伪版本号（只用于沙盘目录与桩输出，绝不指向真实发布版本）。刻意选 dist\ 与 软件端\ 下
    # **不存在**的版本号，使「仓库真实产物位未被触碰」的残留断言能真正生效（1.0.x 等历史版本已存在）。
    [string]$TestVersion = '0.0.1',
    [switch]$KeepTemp,     # 调试用：保留临时目录并打印路径
    [switch]$AllowRunOnThisMachine   # 默认拒绝：不传则本机禁跑被测 Windows exe
)

$ErrorActionPreference = 'Stop'

# ---- 本机闸（默认拒绝）：沙盘构建/起 exe 全部不发生 ----
if (-not $AllowRunOnThisMachine) {
    Write-Output 'OTA-LOOP-SELFTEST localrun=DENIED(本机禁跑Windows端) sandbox=skipped xd-tools=skipped'
    Write-Output 'OTA-LOOP-SELFTEST=UNVERIFIED(本机禁跑Windows端)'
    Write-Output 'OTA-LOOP-SELFTEST 替代路径: ① go test ./...；② 静态校验（脚本存在性/语法 parse）；③ CH-D 上带 -AllowRunOnThisMachine；④ 线上回读'
    exit 0
}
Write-Output 'WARN: 本机运行违反 LB 2026-12-13 21:41 红线，仅在 CH-D/LB 授权场景使用'

$script:OkAll = $true

$repo       = Split-Path $PSScriptRoot -Parent
$relScript  = Join-Path $PSScriptRoot 'release.ps1'
$psExe = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
if (-not (Test-Path -LiteralPath $psExe)) { $psExe = 'powershell.exe' }

$tmp     = Join-Path ([IO.Path]::GetTempPath()) ("xd-ota-loop-" + $PID)
$exeName = "XDownload-$TestVersion-portable.exe"
$tagLog  = "xd-ota-loop-$PID"

function Check([bool]$cond, [string]$label) {
    if ($cond) { Write-Host ('  [PASS] ' + $label) -ForegroundColor Green }
    else { Write-Host ('  [FAIL] ' + $label) -ForegroundColor Red; $script:OkAll = $false }
}

# 统一子进程调用：stderr 必须落进同一个日志文件，不能在父进程升格为终止错误（否则后续输出被截断）
function Invoke-Cli {
    param([string]$ExePath, [string[]]$ArgList)
    $logPath = Join-Path ([IO.Path]::GetTempPath()) ("xd-ota-cli-" + [guid]::NewGuid().ToString('N') + '.log')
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
# 含中文的桩脚本必须带 BOM：Windows PowerShell 5.1 对无 BOM 的 UTF-8 会按 ANSI(GBK) 解读，
# 中文注释/字符串会变乱码并导致解析错误（沙盘里表现为桩脚本一行都跑不对）。
function Write-TextBom([string]$path, [string[]]$lines) {
    [IO.File]::WriteAllLines($path, $lines, [Text.UTF8Encoding]::new($true))
}
function Read-LogText([string]$path) {
    if (Test-Path -LiteralPath $path) { return [IO.File]::ReadAllText($path, [Text.Encoding]::UTF8) }
    return ''
}

# release-evidence.ps1 的**桩**：按 .evidence-plan.txt 第 n 行决定第 n 次调用的输出
$stubEvidence = @(
    'param([string]$Version, [switch]$SelfTest, [string]$Root = '''')',
    '# OTA-LOOP 自测桩：零网络；第 n 次调用读 .evidence-plan.txt 第 n 行（ota-pending / fail-other / ok）',
    '$r = if ([string]::IsNullOrWhiteSpace($Root)) { Split-Path $PSScriptRoot -Parent } else { $Root }',
    '$planFile  = Join-Path $r ''.evidence-plan.txt''',
    '$callsFile = Join-Path $r ''.evidence-calls.txt''',
    '$plan = @()',
    'if (Test-Path -LiteralPath $planFile) { $plan = @(Get-Content -LiteralPath $planFile | Where-Object { "$_".Trim() }) }',
    '$n = 0',
    'if (Test-Path -LiteralPath $callsFile) { try { $n = [int](("" + (Get-Content -LiteralPath $callsFile -Raw)).Trim()) } catch { $n = 0 } }',
    '$n++',
    'Set-Content -LiteralPath $callsFile -Value $n -Encoding ASCII',
    '$mode = ''ok''',
    'if (($n - 1) -lt $plan.Count) { $mode = ([string]$plan[$n - 1]).Trim() }',
    'Write-Output ("[evidence-stub] 第 {0} 次调用 mode={1} version={2}" -f $n, $mode, $Version)',
    'switch ($mode) {',
    '  ''ota-pending'' { Write-Output ("EVIDENCE=FAIL: 线上 OTA 未推进到 v" + $Version + "（线上=1.0.0）"); exit 1 }',
    '  ''fail-other''  { Write-Output ''EVIDENCE=FAIL: 清单校验 1/2 项不符''; exit 1 }',
    '  default         { Write-Output ''EVIDENCE=OK''; exit 0 }',
    '}'
)

# 造一个独立发布沙盘（真实 release.ps1 + 其余全桩 + 临时 Ed25519 钥，不用生产私钥）
function New-Sandbox([string]$h) {
    $hScr  = Join-Path $h 'scripts'
    $hDist = Join-Path $h ("dist\v" + $TestVersion)
    foreach ($d in @($hScr, $hDist, (Join-Path $h 'reqpool'), (Join-Path $h 'secrets\keys'),
                     (Join-Path $h 'website\versions'), (Join-Path $h ('软件端\v' + $TestVersion + '\产物')))) {
        New-Item -ItemType Directory -Path $d -Force | Out-Null
    }
    Copy-Item -LiteralPath $relScript -Destination (Join-Path $hScr 'release.ps1') -Force
    Write-TextBom  (Join-Path $hScr 'release-evidence.ps1') $stubEvidence
    # 桩：构建/冒烟/版本同步/官网门禁（本地+线上）/归档/官网部署 恒过（本测试只关心证据闸与复验时序）
    Write-TextNoBom (Join-Path $hScr 'build-single-portable.ps1') @('param([string]$Version)', 'exit 0')
    # SMOKE-NOSKIP-20261212 / SMOKE-CAPTURE-20261212：冒烟桩必须输出**机器判据** SMOKE-RESULT=PASS
    #   （走 stdout；release.ps1 2/9 用 *>&1 捕获后逐字匹配），且不再接受 -SkipSmoke；含中文 → BOM。
    Write-TextBom (Join-Path $hScr 'smoke-gate.ps1') @('param([string]$Version, [switch]$SkipSmoke)',
        'if ($SkipSmoke) { throw "冒烟门禁未通过，发布中止（-SkipSmoke 已废弃）" }',
        'Write-Output "SMOKE-RESULT=PASS"',
        'exit 0')
    Write-TextNoBom (Join-Path $hScr 'check-version-sync.ps1') @('param([string]$Version)', 'exit 0')
    Write-TextNoBom (Join-Path $hScr 'verify-site-release.ps1') @('param([string]$Version, [string]$SiteVersion, [string]$Phase, [string]$PrevAppVersion)', 'exit 0')
    Write-TextNoBom (Join-Path $hScr 'archive-release.ps1') @('param([string]$Version)', 'exit 0')
    Write-TextNoBom (Join-Path $hScr 'deploy-website.ps1') @('param([string]$Version, [switch]$Force)', 'exit 0')
    Write-TextNoBom (Join-Path $hDist $exeName) @(('XD-OTA-LOOP-' + $TestVersion) * 8)
    Write-TextNoBom (Join-Path $h 'reqpool\requirements-pool.json') @('{ "items": [] }')
    Copy-Item -LiteralPath (Join-Path $repo 'xd-tools.exe') -Destination (Join-Path $h 'xd-tools.exe') -Force
    Push-Location (Join-Path $h 'secrets\keys')
    $kg = Invoke-Cli (Join-Path $h 'xd-tools.exe') @('keygen')
    Pop-Location
    return [pscustomobject]@{ Root = $h; Scripts = $hScr; Dist = $hDist; KeygenCode = $kg.Code }
}

function Set-EvidencePlan([string]$h, [string[]]$plan) {
    Write-TextNoBom (Join-Path $h '.evidence-plan.txt') $plan
    Remove-Item -LiteralPath (Join-Path $h '.evidence-calls.txt') -Force -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath (Join-Path $h 'scripts\release-log.md') -Force -ErrorAction SilentlyContinue
}
function Get-EvidenceCalls([string]$h) {
    $f = Join-Path $h '.evidence-calls.txt'
    if (-not (Test-Path -LiteralPath $f)) { return 0 }
    try { return [int](((Get-Content -LiteralPath $f -Raw) -replace '\s', '')) } catch { return -1 }
}

Write-Output "## OTA 首发豁免 → 发布后复验闭环 dry-run 自测（$tagLog / TestVersion=$TestVersion / $(Get-Date -Format s)）"
Write-Output "   release.ps1 : $relScript"
Write-Output "   sandbox root: $tmp"
Write-Output ''

try {
    if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp -Recurse -Force }

    # ================================================================ [A] 3b 豁免留痕 + 7b 复验通过 → 9/9
    Write-Output '[A] 3b/9 仅 OTA 未推进（放行，须留痕 GATE=WARN）→ 7/9 部署 → 7b/9 复验 EVIDENCE=OK → 9/9'
    $hA = Join-Path $tmp 'A'
    $sbA = New-Sandbox $hA
    Check ($sbA.KeygenCode -eq 0) ("A1 沙盘临时 Ed25519 钥已生成（keygen exit={0}，未使用生产私钥）" -f $sbA.KeygenCode)
    Set-EvidencePlan $hA @('ota-pending', 'ok')
    $rA = Invoke-Cli $psExe @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', (Join-Path $sbA.Scripts 'release.ps1'),
                             '-Version', $TestVersion, '-SiteVersion', '9.9.9',
                             '-SkipBuild', '-SkipPlatform', '-PrevAppVersion', $TestVersion,
                             '-Note', 'ota-loop case A')
    $logA = Read-LogText (Join-Path $sbA.Scripts 'release-log.md')
    Write-Output ('   exit=' + $rA.Code + '  evidence调用=' + (Get-EvidenceCalls $hA) + '  末行=' + $rA.Last)
    Check ($rA.Code -eq 0) ("A2 全流程 exit=0（实际 {0}）" -f $rA.Code)
    Check (@($rA.Lines | Where-Object { "$_" -match 'GATE=WARN\(ota-pending\)' }).Count -ge 1) 'A3 stdout 打印精确串 GATE=WARN(ota-pending)'
    Check ($logA -match 'GATE=WARN\(ota-pending\)') 'A4 release-log 留痕精确串 GATE=WARN(ota-pending)（可 grep 审计）'
    Check (-not ($logA -match '证据门禁失败')) 'A5 豁免分支未记录「✗ 证据门禁失败」（不是静默失败被吞）'
    Check (@($rA.Lines | Where-Object { "$_" -match '==> 4/9' }).Count -ge 1) 'A6 3b/9 放行后确实进入 4/9（未在硬闸中止）'
    Check ($logA -match '7b/9 发布后复验通过（EVIDENCE=OK）') 'A7 release-log 记录「7b/9 发布后复验通过（EVIDENCE=OK）」'
    Check (@($rA.Lines | Where-Object { "$_" -match '7b/9 发布后复验通过（EVIDENCE=OK）' }).Count -ge 1) 'A8 stdout 打印「7b/9 发布后复验通过（EVIDENCE=OK）」'
    Check ((Get-EvidenceCalls $hA) -eq 2) 'A9 7b/9 确实**重跑**了 release-evidence（桩被调用 2 次：3b + 7b）'
    Check ($logA -match '发布流程完成') 'A10 流程走到 9/9（release-log 出现「发布流程完成」）'
    $iWarn = $logA.IndexOf('GATE=WARN(ota-pending)'); $iRev = $logA.IndexOf('7b/9 发布后复验通过')
    Check ($iWarn -ge 0 -and $iRev -gt $iWarn) 'A11 留痕顺序正确：GATE=WARN(3b) 在前，7b 复验通过在后（闭环成立）'
    Write-Output ''

    # ================================================================ [B] 7b 复验非 OK → throw，8/9 不执行
    Write-Output '[B] 3b/9 同样放行 → 7/9 部署 → 7b/9 复验非 OK（清单校验不符）→ 期望 throw 且 8/9~9/9 未执行'
    $hB = Join-Path $tmp 'B'
    $sbB = New-Sandbox $hB
    Set-EvidencePlan $hB @('ota-pending', 'fail-other')
    $rB = Invoke-Cli $psExe @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', (Join-Path $sbB.Scripts 'release.ps1'),
                             '-Version', $TestVersion, '-SiteVersion', '9.9.9',
                             '-SkipBuild', '-SkipPlatform', '-PrevAppVersion', $TestVersion,
                             '-Note', 'ota-loop case B')
    $logB = Read-LogText (Join-Path $sbB.Scripts 'release-log.md')
    Write-Output ('   exit=' + $rB.Code + '  evidence调用=' + (Get-EvidenceCalls $hB) + '  末行=' + $rB.Last)
    Check ($rB.Code -ne 0) ("B1 release.ps1 退出码≠0（实际 {0}）" -f $rB.Code)
    Check ($logB -match 'GATE=WARN\(ota-pending\)') 'B2 3b/9 豁免仍留痕（证明失败发生在 7b 而非 3b）'
    Check (@($rB.Lines | Where-Object { "$_" -match '==> 7/9' }).Count -ge 1) 'B3 已进入并完成 7/9 官网部署节点'
    Check (@($rB.Lines | Where-Object { "$_" -match '==> 7b/9' }).Count -ge 1) 'B4 已进入 7b/9 发布后复验节点'
    Check ($logB -match '✗ 发布后复验失败') 'B5 release-log 记录「✗ 发布后复验失败」'
    Check ($rB.Last -match '发布后复验失败') 'B6 抛错信息为「发布后复验失败」（终止原因可判读）'
    Check (@($rB.Lines | Where-Object { "$_" -match '==> 8/9' }).Count -eq 0) 'B7 8/9 双仓发布未执行（无 ==> 8/9 横幅）'
    Check (@($rB.Lines | Where-Object { "$_" -match '==> 9/9' }).Count -eq 0) 'B8 9/9 回写未执行（无 ==> 9/9 横幅）'
    Check (-not ($logB -match '发布流程完成')) 'B9 release-log 无「发布流程完成」（不得假绿）'
    Check (Test-Path -LiteralPath (Join-Path $sbB.Dist 'latest.json')) 'B10 对照：4/9 OTA 清单已执行（失败点确在 7b，而非更早）'
    Check ((Get-EvidenceCalls $hB) -eq 2) 'B11 复验用的是第 2 次 evidence 调用（非 3b 结果复用）'
    Write-Output ''

    # ================================================================ [C] 双 OK → 9/9
    Write-Output '[C] 3b/9 与 7b/9 双 OK（无豁免）→ 期望无 GATE=WARN 留痕、7b 通过、流程到 9/9'
    $hC = Join-Path $tmp 'C'
    $sbC = New-Sandbox $hC
    Set-EvidencePlan $hC @('ok', 'ok')
    $rC = Invoke-Cli $psExe @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', (Join-Path $sbC.Scripts 'release.ps1'),
                             '-Version', $TestVersion, '-SiteVersion', '9.9.9',
                             '-SkipBuild', '-SkipPlatform', '-PrevAppVersion', $TestVersion,
                             '-Note', 'ota-loop case C')
    $logC = Read-LogText (Join-Path $sbC.Scripts 'release-log.md')
    Write-Output ('   exit=' + $rC.Code + '  evidence调用=' + (Get-EvidenceCalls $hC) + '  末行=' + $rC.Last)
    Check ($rC.Code -eq 0) ("C1 全流程 exit=0（实际 {0}）" -f $rC.Code)
    Check (-not ($logC -match 'GATE=WARN')) 'C2 双 OK 时不留 GATE=WARN（豁免未被误触发）'
    Check ($logC -match '7b/9 发布后复验通过（EVIDENCE=OK）') 'C3 7b/9 复验通过并留痕'
    Check ((Get-EvidenceCalls $hC) -eq 2) 'C4 evidence 仍被调用 2 次（3b 预检 + 7b 复验）'
    Check ($logC -match '发布流程完成') 'C5 流程走到 9/9'
    Write-Output ''

    # ================================================================ [D] -SkipEvidenceGate + 理由 → 两处均跳过
    Write-Output '[D] -SkipEvidenceGate -SkipEvidenceReason（SKIP-REASON-20261211）→ 期望「两处证据检查均被跳过」+ 理由留痕、evidence 0 次调用、流程仍到 9/9'
    $hD = Join-Path $tmp 'D'
    $sbD = New-Sandbox $hD
    Set-EvidencePlan $hD @('ok', 'ok')
    $skipReasonD = '自测：OTA-LOOP -SkipEvidenceGate 理由留痕（沙盘，无真实发布）'
    $rD = Invoke-Cli $psExe @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', (Join-Path $sbD.Scripts 'release.ps1'),
                             '-Version', $TestVersion, '-SiteVersion', '9.9.9',
                             '-SkipBuild', '-SkipPlatform', '-PrevAppVersion', $TestVersion, '-SkipEvidenceGate',
                             '-SkipEvidenceReason', $skipReasonD,
                             '-Note', 'ota-loop case D')
    $logD = Read-LogText (Join-Path $sbD.Scripts 'release-log.md')
    Write-Output ('   exit=' + $rD.Code + '  evidence调用=' + (Get-EvidenceCalls $hD) + '  末行=' + $rD.Last)
    Check ((Get-EvidenceCalls $hD) -eq 0) 'D1 两处证据检查均未调用 release-evidence（真跳过，非假跳过）'
    Check ($logD -match '3b/9 证据硬闸被 -SkipEvidenceGate 跳过') 'D2 3b/9 跳过留痕'
    Check ($logD -match '7b/9 发布后复验被 -SkipEvidenceGate 跳过') 'D3 7b/9 跳过留痕'
    Check ($logD -match '两处证据检查均被跳过') 'D4 留痕含「两处证据检查均被跳过」精确表述'
    Check (-not ($logD -match '证据门禁通过')) 'D5 不伪造「证据门禁通过」记录'
    Check ($rD.Code -eq 0) ("D6 跳闸后流程可继续，exit=0（实际 {0}）" -f $rD.Code)
    Check ($logD -match '发布流程完成') 'D7 流程走到 9/9（证明确为「闸」而非死结）'
    Check (@($logD -split "`n" | Where-Object { $_ -match ('证据门禁被跳过；理由：' + [regex]::Escape($skipReasonD)) }).Count -ge 2) 'D8 3b/9 与 7b/9 两处均逐字留痕理由（证据门禁被跳过；理由：<reason>）'
    Write-Output ''

    # ================================================================ [F] 无理由跳过 → throw，零执行
    Write-Output '[F] -SkipEvidenceGate 但缺 -SkipEvidenceReason → 期望 0/9 立即 throw、evidence 0 次调用、4/9 起零执行'
    $hF = Join-Path $tmp 'F'
    $sbF = New-Sandbox $hF
    Set-EvidencePlan $hF @('ok', 'ok')
    $rF = Invoke-Cli $psExe @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', (Join-Path $sbF.Scripts 'release.ps1'),
                             '-Version', $TestVersion, '-SiteVersion', '9.9.9',
                             '-SkipBuild', '-SkipPlatform', '-PrevAppVersion', $TestVersion, '-SkipEvidenceGate',
                             '-Note', 'ota-loop case F')
    $logF = Read-LogText (Join-Path $sbF.Scripts 'release-log.md')
    Write-Output ('   exit=' + $rF.Code + '  evidence调用=' + (Get-EvidenceCalls $hF) + '  末行=' + $rF.Last)
    Check ($rF.Code -ne 0) ("F1 无理由跳过退出码≠0（实际 {0}）" -f $rF.Code)
    Check (@($rF.Lines | Where-Object { "$_" -match '证据门禁跳过必须给出理由' }).Count -ge 1) 'F2 抛错信息含「证据门禁跳过必须给出理由」（多行错误回显，按整段输出判定）'
    Check ((Get-EvidenceCalls $hF) -eq 0) 'F3 release-evidence 0 次调用（既未放行也未假执行）'
    Check (@($rF.Lines | Where-Object { "$_" -match '==> 4/9' }).Count -eq 0) 'F4 4/9 OTA 清单未执行（0/9 即中止）'
    Check (@($rF.Lines | Where-Object { "$_" -match '==> 8/9' }).Count -eq 0) 'F5 8/9 双仓发布未执行'
    Check ($logF -match '-SkipEvidenceGate 缺少 -SkipEvidenceReason') 'F6 release-log 记录无理由跳过被拒绝'
    Check (-not ($logF -match '证据门禁被跳过；理由：')) 'F7 拒绝时不产生跳过留痕（无隐式绕过残留）'
    Write-Output ''
}
catch {
    Write-Host ('  [FAIL] 自测异常: ' + $_.Exception.Message) -ForegroundColor Red
    Write-Host ($_.ScriptStackTrace)
    $script:OkAll = $false
}
finally {
    Write-Host ''
    if ($KeepTemp) {
        Write-Host ('  [INFO] -KeepTemp：保留 ' + $tmp + '（不做残留断言）')
    } else {
        if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue }
        Write-Host '[E] 清理临时目录'
        Check (-not (Test-Path -LiteralPath $tmp)) ('E1 临时目录 0 残留（已删除 ' + $tmp + '）')
        Check (-not (Test-Path -LiteralPath (Join-Path $repo ('dist\v' + $TestVersion)))) ('E2 仓库 dist\v{0} 未被创建（真实产物位未触碰）' -f $TestVersion)
        Check (-not (Test-Path -LiteralPath (Join-Path $repo ('软件端\v' + $TestVersion)))) ('E3 仓库 软件端\v{0} 未被创建（归档位未触碰）' -f $TestVersion)
    }
}

Write-Output ''
if ($script:OkAll) {
    Write-Output 'OTA-LOOP-SELFTEST=OK'
    Write-Output 'GATE-SELFTEST=OK'
    if ($KeepTemp) { Write-Output '(临时目录已按 -KeepTemp 保留，残留断言跳过)' }
    exit 0
} else {
    Write-Output 'OTA-LOOP-SELFTEST=FAIL'
    Write-Output 'GATE-SELFTEST=FAIL'
    exit 1
}
