# test-release-guards.ps1 —— 「冒烟门禁不可跳过」守卫生效证明（SMOKE-NOSKIP-20261212 配套自测）
#
# LEAD 指令（2026-12-12）：跳过冒烟门禁 = 发布中止；「冒烟门禁: SKIPPED — 应急发布」分支必须消失。
# 本测试用**沙盘**（拷贝真实 release.ps1 / smoke-gate.ps1 + 其余桩脚本 + 临时 Ed25519 钥，
#   零远端写入、不碰仓库 dist\ 与 软件端\）证明四条：
#   [A] 传 -SkipSmoke → 0/9（任何节点执行之前）立即 throw：错误文案逐字命中、exit≠0、
#       **无任何节点横幅（==>）执行**、release-log 留拒绝痕迹、冒烟桩一次都没被调用、无产物落盘。
#   [B] 不传 -SkipSmoke → 走正常路径：进 1/9、2/9 真实调用冒烟桩、release-log 记
#       「2/9 冒烟门禁 PASS（真实执行，非跳过）」，并一路走到 9/9（exit 0）。
#   [C] 冒烟「未 PASS」（桩模拟旧 SKIPPED 行为：exit 0 但输出「已跳过」）→ 2/9 红字 +
#       release-log「冒烟门禁未通过，发布中止」+ throw：3/9 起零执行。
#   [D] 真实 smoke-gate.ps1 传 -SkipSmoke → throw（不再写 SKIPPED 放行行）；release-log 出现
#       FAIL/ABORT 与「冒烟门禁未通过，发布中止」，**不出现 SKIPPED**（旧应急分支已移除）。
#   [E] 沙盘用完即删，0 残留；仓库 dist\v<TestVersion> 与 软件端 未被创建。
#   [G] MUTEX-PRECHECK-20261212 回归：伪造一个**占用 Local\XDownload.SingleInstance 的同名 exe 进程**
#       （把 powershell.exe 复制成 XDownload-<TestVersion>-portable.exe 并持有该互斥体）→ 真实
#       smoke-gate.ps1 必须输出 SMOKE-PRECHECK=EXISTING-INSTANCE 且 FAIL，**不得**落到「进程数=0」
#       式误判（该输出是互斥体导致假阴性的指纹）；断言后立即清理伪实例。
#
# 用法： powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\test-release-guards.ps1 [-TestVersion 0.0.1] [-KeepTemp]
# 终局： GUARD-SELFTEST=OK / GUARD-SELFTEST=FAIL（exit 0/1）；可 grep 审计。
#
# ==== 红线与本机闸（LB 2026-12-13 21:41，最高优先级）====
# 红线：禁止在本机运行被测产品的 Windows 端可执行文件（XDownload*.exe / xd-tools.exe / 任何 build 出的 exe）。
# 本脚本会 `xd-tools keygen/sign`（沙盘临时钥）、驱动沙盘 release.ps1、在 [D]/[G] 调真实 smoke-gate.ps1
# （其启动冒烟会起被测 exe），属"起被测 exe"一族。
# 本机闸默认拒绝：不传 -AllowRunOnThisMachine 时，立即打印
#   GUARD-SELFTEST=UNVERIFIED(本机禁跑Windows端) 并 exit 0（"待环境"，与 OK/FAIL 可区分）。
# 传 -AllowRunOnThisMachine 才走原行为（并把该开关透传给被调用的真实 smoke-gate.ps1，使 [D]/[G] 语义不变），
#   且输出 WARN 一行；仅限 CH-D 或 LB 明确授权场景。
# 替代路径：① 单测 go test ./...；② 静态校验（脚本存在性/语法 parse）；③ CH-D；④ 线上回读。
param(
    [string]$TestVersion = '0.0.1',
    [switch]$KeepTemp,
    [switch]$AllowRunOnThisMachine   # 默认拒绝：不传则本机禁跑被测 Windows exe
)

$ErrorActionPreference = 'Stop'

# ---- 本机闸（默认拒绝）：沙盘构建/起 exe 全部不发生 ----
if (-not $AllowRunOnThisMachine) {
    Write-Output 'GUARD-SELFTEST localrun=DENIED(本机禁跑Windows端) sandbox=skipped xd-tools=skipped'
    Write-Output 'GUARD-SELFTEST=UNVERIFIED(本机禁跑Windows端)'
    Write-Output 'GUARD-SELFTEST 替代路径: ① go test ./...；② 静态校验（脚本存在性/语法 parse）；③ CH-D 上带 -AllowRunOnThisMachine；④ 线上回读'
    exit 0
}
Write-Output 'WARN: 本机运行违反 LB 2026-12-13 21:41 红线，仅在 CH-D/LB 授权场景使用'
# 透传开关：被调用的真实 smoke-gate.ps1 同样默认拒绝，不传则 [D]/[G] 会得到 UNVERIFIED 而非原语义
$allowArg = @(); if ($AllowRunOnThisMachine) { $allowArg = @('-AllowRunOnThisMachine') }

$script:OkAll = $true
$script:FakeInstances = @()   # [G] 伪造实例的 pid，finally 兜底清理

$repo       = Split-Path $PSScriptRoot -Parent
$relScript  = Join-Path $PSScriptRoot 'release.ps1'
$smokeScript = Join-Path $PSScriptRoot 'smoke-gate.ps1'
$psExe = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
if (-not (Test-Path -LiteralPath $psExe)) { $psExe = 'powershell.exe' }

$tmp     = Join-Path ([IO.Path]::GetTempPath()) ("xd-guards-" + $PID)
$exeName = "XDownload-$TestVersion-portable.exe"
$logTag  = "xd-guards-$PID"
$expectMsg = '禁止跳过冒烟门禁（-SkipSmoke 已废弃）；必须真实执行 smoke-gate 并 PASS，SKIPPED 即中止发布'

function Check([bool]$cond, [string]$label) {
    if ($cond) { Write-Host ('  [PASS] ' + $label) -ForegroundColor Green }
    else { Write-Host ('  [FAIL] ' + $label) -ForegroundColor Red; $script:OkAll = $false }
}
function Invoke-Cli {
    param([string]$ExePath, [string[]]$ArgList)
    $logPath = Join-Path ([IO.Path]::GetTempPath()) ("xd-guards-cli-" + [guid]::NewGuid().ToString('N') + '.log')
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
# 含中文的桩脚本必须带 BOM（PS 5.1 无 BOM 会按 GBK 解码，中文桩加载阶段即损坏）
function Write-TextBom([string]$path, [string[]]$lines) {
    [IO.File]::WriteAllLines($path, $lines, [Text.UTF8Encoding]::new($true))
}
function Read-LogText([string]$path) {
    if (Test-Path -LiteralPath $path) { return [IO.File]::ReadAllText($path, [Text.Encoding]::UTF8) }
    return ''
}

# release-evidence.ps1 桩：恒 EVIDENCE=OK（本测试只关心冒烟守卫，不关心证据闸时序）
$stubEvidence = @(
    'param([string]$Version, [switch]$SelfTest, [string]$Root = '''')',
    'Write-Output ''EVIDENCE=OK''',
    'exit 0'
)

# 造沙盘：真实 release.ps1 + 真实 smoke-gate.ps1（[D] 用）+ 其余全桩 + 临时 Ed25519 钥
function New-Sandbox([string]$h) {
    $hScr  = Join-Path $h 'scripts'
    $hDist = Join-Path $h ("dist\v" + $TestVersion)
    foreach ($d in @($hScr, $hDist, (Join-Path $h 'reqpool'), (Join-Path $h 'secrets\keys'),
                     (Join-Path $h 'website\versions'), (Join-Path $h ('软件端\v' + $TestVersion + '\产物')))) {
        New-Item -ItemType Directory -Path $d -Force | Out-Null
    }
    Copy-Item -LiteralPath $relScript -Destination (Join-Path $hScr 'release.ps1') -Force
    Write-TextNoBom (Join-Path $hScr 'release-evidence.ps1') $stubEvidence
    Write-TextNoBom (Join-Path $hScr 'build-single-portable.ps1') @('param([string]$Version)', 'exit 0')
    Write-TextNoBom (Join-Path $hScr 'check-version-sync.ps1') @('param([string]$Version)', 'exit 0')
    Write-TextNoBom (Join-Path $hScr 'verify-site-release.ps1') @('param([string]$Version, [string]$SiteVersion, [string]$Phase, [string]$PrevAppVersion)', 'exit 0')
    Write-TextNoBom (Join-Path $hScr 'archive-release.ps1') @('param([string]$Version)', 'exit 0')
    Write-TextNoBom (Join-Path $hScr 'deploy-website.ps1') @('param([string]$Version, [switch]$Force)', 'exit 0')
    Write-TextNoBom (Join-Path $hDist $exeName) @(('XD-GUARD-' + $TestVersion) * 8)
    Write-TextNoBom (Join-Path $h 'reqpool\requirements-pool.json') @('{ "items": [] }')
    Copy-Item -LiteralPath (Join-Path $repo 'xd-tools.exe') -Destination (Join-Path $h 'xd-tools.exe') -Force
    Push-Location (Join-Path $h 'secrets\keys')
    $kg = Invoke-Cli (Join-Path $h 'xd-tools.exe') @('keygen')
    Pop-Location
    return [pscustomobject]@{ Root = $h; Scripts = $hScr; Dist = $hDist; KeygenCode = $kg.Code }
}

# 冒烟桩（可切换行为）：
#   ok      = 真实 PASS（Write-Output 机器标记）
#   hostpass= 仅用 Write-Host 打印机器标记（SMOKE-CAPTURE-20261212 回归：父进程必须用 *>&1 才看得到）
#   skipped = 旧 SKIPPED 行为（exit 0 但无 PASS 标记）
function Set-SmokeStub([string]$h, [string]$mode) {
    $marker = Join-Path $h '.smoke-called.txt'
    Remove-Item -LiteralPath $marker -Force -ErrorAction SilentlyContinue
    $lines = @(
        'param([string]$Version, [string]$Exe, [switch]$SkipSmoke)',
        ('$mode = ''' + $mode + ''''),
        ('$marker = ''' + $marker + ''''),
        '$n = 0; if (Test-Path -LiteralPath $marker) { try { $n = [int](((Get-Content -LiteralPath $marker -Raw) -replace ''\s'','''')) } catch { $n = 0 } }',
        'Set-Content -LiteralPath $marker -Value ($n + 1) -Encoding ASCII',
        'if ($mode -eq ''skipped'') { Write-Host ''冒烟门禁已跳过（旧 SKIPPED 行为）''; exit 0 }',
        'if ($mode -eq ''hostpass'') { Write-Host ''SMOKE-RESULT=PASS''; exit 0 }',
        'Write-Output ''SMOKE-RESULT=PASS''',
        'exit 0'
    )
    Write-TextBom (Join-Path $h 'scripts\smoke-gate.ps1') $lines
}
function Get-SmokeCalls([string]$h) {
    $f = Join-Path $h '.smoke-called.txt'
    if (-not (Test-Path -LiteralPath $f)) { return 0 }
    try { return [int](((Get-Content -LiteralPath $f -Raw) -replace '\s', '')) } catch { return -1 }
}

Write-Output "## 冒烟门禁「不可跳过」守卫自测（$logTag / TestVersion=$TestVersion / $(Get-Date -Format s)）"
Write-Output "   release.ps1    : $relScript"
Write-Output "   smoke-gate.ps1 : $smokeScript"
Write-Output "   sandbox root   : $tmp"
Write-Output ''

try {
    if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp -Recurse -Force }

    # ================================================================ [A] 传 -SkipSmoke → 0/9 throw，零节点执行
    Write-Output '[A] 传已废弃的 -SkipSmoke → 期望 0/9 立即 throw、错误文案逐字命中、任何节点均未执行'
    $hA = Join-Path $tmp 'A'
    $sbA = New-Sandbox $hA
    Set-SmokeStub $hA 'ok'
    Check ($sbA.KeygenCode -eq 0) ("A1 沙盘临时 Ed25519 钥已生成（keygen exit={0}，未使用生产私钥）" -f $sbA.KeygenCode)
    $rA = Invoke-Cli $psExe @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', (Join-Path $sbA.Scripts 'release.ps1'),
                             '-Version', $TestVersion, '-SiteVersion', '9.9.9',
                             '-SkipBuild', '-SkipSmoke', '-SkipPlatform', '-PrevAppVersion', $TestVersion,
                             '-Note', 'guard case A')
    $logA = Read-LogText (Join-Path $sbA.Scripts 'release-log.md')
    Write-Output ('   exit=' + $rA.Code + '  末行=' + $rA.Last)
    Check ($rA.Code -ne 0) ("A2 退出码≠0（实际 {0}）" -f $rA.Code)
    Check (@($rA.Lines | Where-Object { "$_" -match [regex]::Escape($expectMsg) }).Count -ge 1) 'A3 错误文案逐字命中（禁止跳过冒烟门禁（-SkipSmoke 已废弃）…SKIPPED 即中止发布）'
    Check (@($rA.Lines | Where-Object { "$_" -match '==> ' }).Count -eq 0) 'A4 无任何节点横幅（没有任何节点被执行，含 1/9）'
    Check (-not ($logA -match 'PREFLIGHT')) 'A5 release-log 无 0b/9 preflight 条目（0/9 即中止）'
    Check ((Get-SmokeCalls $hA) -eq 0) 'A6 冒烟桩一次都没被调用（不存在"先跳过再发"的路径）'
    Check (-not (Test-Path -LiteralPath (Join-Path $sbA.Dist 'SHA256SUMS.txt'))) 'A7 3/9 未执行（dist 无 SHA256SUMS.txt）'
    Check (-not (Test-Path -LiteralPath (Join-Path $sbA.Dist 'latest.json'))) 'A8 4/9 未执行（dist 无 latest.json）'
    Check ($logA -match [regex]::Escape('✗ ' + $expectMsg)) 'A9 release-log 留拒绝痕迹（可 grep 审计）'
    Write-Output ''

    # ================================================================ [B] 不传 -SkipSmoke → 正常路径走到 9/9
    Write-Output '[B] 不传 -SkipSmoke → 期望 2/9 真实调用冒烟并 PASS，流程走到 9/9'
    $hB = Join-Path $tmp 'B'
    $sbB = New-Sandbox $hB
    Set-SmokeStub $hB 'ok'
    $rB = Invoke-Cli $psExe @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', (Join-Path $sbB.Scripts 'release.ps1'),
                             '-Version', $TestVersion, '-SiteVersion', '9.9.9',
                             '-SkipBuild', '-SkipSite', '-SkipPlatform', '-PrevAppVersion', $TestVersion,
                             '-Note', 'guard case B')
    $logB = Read-LogText (Join-Path $sbB.Scripts 'release-log.md')
    Write-Output ('   exit=' + $rB.Code + '  smoke调用=' + (Get-SmokeCalls $hB) + '  末行=' + $rB.Last)
    Check ($rB.Code -eq 0) ("B1 全流程 exit=0（实际 {0}）" -f $rB.Code)
    Check ((Get-SmokeCalls $hB) -ge 1) 'B2 冒烟门禁确实被真实调用（沙盘桩被调用 ≥1 次）'
    Check (@($rB.Lines | Where-Object { "$_" -match '==> 1/9' }).Count -ge 1) 'B3 进入 1/9 凭据预检（正常路径未被误杀）'
    Check (@($rB.Lines | Where-Object { "$_" -match '==> 2/9' }).Count -ge 1) 'B4 进入 2/9 构建+冒烟节点'
    Check ($logB -match '2/9 冒烟门禁 PASS（真实执行，非跳过') 'B5 release-log 记「2/9 冒烟门禁 PASS（真实执行，非跳过…）」'
    Check ($logB -match '3b/9|证据门禁通过') 'B6 冒烟通过后进入证据闸（3b/9 未被冒烟守卫误杀）'
    Check ($logB -match '发布流程完成') 'B7 流程走到 9/9（release-log 出现「发布流程完成」）'
    Check (-not ($logB -match '冒烟门禁未通过')) 'B8 正常路径不出现「冒烟门禁未通过」'
    Write-Output ''

    # ================================================================ [C] 冒烟未 PASS（旧 SKIPPED 行为）→ 2/9 中止
    Write-Output '[C] 冒烟「未 PASS」（桩模拟旧 SKIPPED：exit 0 但输出已跳过）→ 期望 2/9 红字+RLog+throw，3/9 起零执行'
    $hC = Join-Path $tmp 'C'
    $sbC = New-Sandbox $hC
    Set-SmokeStub $hC 'skipped'
    $rC = Invoke-Cli $psExe @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', (Join-Path $sbC.Scripts 'release.ps1'),
                             '-Version', $TestVersion, '-SiteVersion', '9.9.9',
                             '-SkipBuild', '-SkipSite', '-SkipPlatform', '-PrevAppVersion', $TestVersion,
                             '-Note', 'guard case C')
    $logC = Read-LogText (Join-Path $sbC.Scripts 'release-log.md')
    Write-Output ('   exit=' + $rC.Code + '  smoke调用=' + (Get-SmokeCalls $hC) + '  末行=' + $rC.Last)
    Check ($rC.Code -ne 0) ("C1 退出码≠0（实际 {0}）" -f $rC.Code)
    Check ($rC.Last -match '冒烟门禁未通过') 'C2 抛错信息为「冒烟门禁未通过」（终止原因可判读）'
    Check (@($rC.Lines | Where-Object { "$_" -match '==> 2/9' }).Count -ge 1) 'C3 已进入 2/9（失败点确在冒烟）'
    Check (-not ($logC -match '2/9 冒烟门禁 PASS')) 'C4 不伪造「冒烟门禁 PASS」（不得假绿）'
    Check ($logC -match '冒烟门禁未通过，发布中止') 'C5 release-log 记「冒烟门禁未通过，发布中止」'
    Check (@($rC.Lines | Where-Object { "$_" -match '==> 3/9|==> 4/9|==> 7/9|==> 8/9' }).Count -eq 0) 'C6 3/9~8/9 均未执行（无节点横幅）'
    Check (-not ($logC -match '发布流程完成')) 'C7 release-log 无「发布流程完成」'
    Write-Output ''

    # ================================================================ [D] 真实 smoke-gate.ps1 传 -SkipSmoke → throw，无 SKIPPED 行
    Write-Output '[D] 真实 smoke-gate.ps1 传 -SkipSmoke → 期望 throw（旧「SKIPPED — 应急发布」分支已移除）'
    Copy-Item -LiteralPath $smokeScript -Destination (Join-Path $sbC.Scripts 'smoke-gate-real.ps1') -Force
    $rD = Invoke-Cli $psExe (@('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', (Join-Path $sbC.Scripts 'smoke-gate-real.ps1'),
                              '-Version', $TestVersion, '-SkipSmoke') + $allowArg)
    $logD = Read-LogText (Join-Path $sbC.Scripts 'release-log.md')
    Write-Output ('   exit=' + $rD.Code + '  末行=' + $rD.Last)
    Check ($rD.Code -ne 0) ("D1 exit≠0（实际 {0}）" -f $rD.Code)
    Check ($rD.Last -match '冒烟门禁未通过') 'D2 抛错信息含「冒烟门禁未通过」'
    Check (@($rD.Lines | Where-Object { "$_" -match '禁止跳过冒烟门禁' }).Count -ge 1) 'D3 输出含「禁止跳过冒烟门禁」（-SkipSmoke 已废弃）'
    Check (-not ($logD -match 'SKIPPED')) 'D4 release-log 不再出现 SKIPPED（旧应急分支已移除）'
    Check ($logD -match '冒烟门禁未通过，发布中止') 'D5 release-log 记「冒烟门禁未通过，发布中止」'
    Write-Output ''

    # ================================================================ [F] Write-Host 输出的 PASS 也必须被捕获
    Write-Output '[F] 冒烟桩仅用 Write-Host 输出 SMOKE-RESULT=PASS（SMOKE-CAPTURE-20261212 回归）→ 期望仍判 PASS'
    $hF = Join-Path $tmp 'F'
    $sbF = New-Sandbox $hF
    Set-SmokeStub $hF 'hostpass'
    $rF = Invoke-Cli $psExe @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', (Join-Path $sbF.Scripts 'release.ps1'),
                             '-Version', $TestVersion, '-SiteVersion', '9.9.9',
                             '-SkipBuild', '-SkipSite', '-SkipPlatform', '-PrevAppVersion', $TestVersion,
                             '-Note', 'guard case F')
    $logF = Read-LogText (Join-Path $sbF.Scripts 'release-log.md')
    Write-Output ('   exit=' + $rF.Code + '  末行=' + $rF.Last)
    Check ($rF.Code -eq 0) ("F1 Write-Host 来源的 PASS 未被误判（exit=0，实际 {0}）" -f $rF.Code)
    Check ($logF -match '2/9 冒烟门禁 PASS') 'F2 release-log 记为 PASS（*>&1 已合并信息流，不再漏判）'
    Check (-not ($logF -match '冒烟门禁未通过')) 'F3 不再出现「冒烟门禁未通过」误拦'
    Check ($logF -match '发布流程完成') 'F4 流程走到 9/9（正常发布不会被门禁永久拦死）'
    Write-Output ''

    # ================================================================ [G] 既有实例（占互斥体）→ 前置检查 FAIL，不得误判「进程数=0」
    Write-Output '[G] 伪造既有实例（同名 exe 持有 Local\XDownload.SingleInstance）→ 期望 SMOKE-PRECHECK=EXISTING-INSTANCE + FAIL，且不进启动冒烟'
    $hG = Join-Path $tmp 'G'
    New-Item -ItemType Directory -Path $hG -Force | Out-Null
    $smokeRealG = Join-Path $hG 'smoke-gate-real.ps1'
    Copy-Item -LiteralPath $smokeScript -Destination $smokeRealG -Force
    # 同名 exe = 复制 powershell.exe 成 XDownload-<ver>-portable.exe（ProcessName 即命中前置检查口径）
    $fakeExe = Join-Path $hG ("XDownload-" + $TestVersion + "-portable.exe")
    Copy-Item -LiteralPath $psExe -Destination $fakeExe -Force
    # 持有真实单实例互斥体（与 cmd\XDownload\singleinstance_windows.go 同名），复现「已有实例在跑」
    $holdScript = Join-Path $hG 'hold-mutex.ps1'
    Write-TextBom $holdScript @(
        '$m = New-Object System.Threading.Mutex($false, ''Local\XDownload.SingleInstance'')',
        '$null = $m.Handle',
        'Start-Sleep -Seconds 240'
    )
    $fake = Start-Process -FilePath $fakeExe -ArgumentList @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', $holdScript) -PassThru -WindowStyle Hidden
    if ($fake) { $script:FakeInstances += @($fake.Id) }
    # 等互斥体真被占用（最多 ~15s）：OpenExisting 成功即证同名内核对象已存在
    $held = $false
    for ($i = 0; $i -lt 60 -and -not $held; $i++) {
        try { $probe = [System.Threading.Mutex]::OpenExisting('Local\XDownload.SingleInstance'); $probe.Dispose(); $held = $true }
        catch { Start-Sleep -Milliseconds 250 }
    }
    Check ($null -ne $fake) 'G1 伪既有实例已启动（同名 exe：XDownload-<ver>-portable）'
    Check $held 'G2 互斥体 Local\XDownload.SingleInstance 确被占用（复现真实单实例语义）'
    $rG = Invoke-Cli $psExe (@('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', $smokeRealG,
                              '-Version', $TestVersion, '-Exe', $fakeExe) + $allowArg)
    Write-Output ('   exit=' + $rG.Code + '  末行=' + $rG.Last)
    Check ($rG.Code -ne 0) ("G3 出口非 0（实际 {0}）" -f $rG.Code)
    Check (@($rG.Lines | Where-Object { "$_" -match 'SMOKE-PRECHECK=EXISTING-INSTANCE' }).Count -ge 1) 'G4 输出 SMOKE-PRECHECK=EXISTING-INSTANCE（前置检查生效）'
    Check (@($rG.Lines | Where-Object { "$_" -match ('pid=' + $fake.Id) }).Count -ge 1) ('G5 判据行含真实 pid={0}（可直接定位去关）' -f $fake.Id)
    Check (@($rG.Lines | Where-Object { "$_" -match 'path=' + [regex]::Escape($fakeExe) }).Count -ge 1) 'G6 判据行含实例路径'
    Check (@($rG.Lines | Where-Object { "$_" -match 'SMOKE-RESULT=FAIL' }).Count -ge 1) 'G7 输出 SMOKE-RESULT=FAIL'
    Check (@($rG.Lines | Where-Object { "$_" -match '进程数=' }).Count -eq 0) 'G8 不再出现「进程数=0」式误判（前置检查在任何启动动作之前中止）'
    Check (@($rG.Lines | Where-Object { "$_" -match 'SMOKE-RESULT=PASS' }).Count -eq 0) 'G9 不得假绿（无 SMOKE-RESULT=PASS）'
    Check (@($rG.Lines | Where-Object { "$_" -match '已存在同版本实例' }).Count -ge 1) 'G10 同版本实例给出「先关闭该实例/上一次冒烟残留」提示'
    $logG = Read-LogText (Join-Path $hG 'release-log.md')
    Check ($logG -match '冒烟门禁未通过，发布中止') 'G11 release-log 记「冒烟门禁未通过，发布中止」（留痕可审计）'
    # 断言后立即清理伪实例（不依赖 finally，便于 G12 当场取证）
    try { Stop-Process -Id $fake.Id -Force -ErrorAction Stop } catch { }
    $gone = $false
    for ($i = 0; $i -lt 20 -and -not $gone; $i++) {
        Start-Sleep -Milliseconds 250
        if (-not (Get-Process -Id $fake.Id -ErrorAction SilentlyContinue)) { $gone = $true }
    }
    Check $gone ('G12 伪实例已清理（pid={0} 已退出）' -f $fake.Id)
    Write-Output ''
}
catch {
    Write-Host ('  [FAIL] 自测异常: ' + $_.Exception.Message) -ForegroundColor Red
    Write-Host ($_.ScriptStackTrace)
    $script:OkAll = $false
}
finally {
    # [G] 兜底清理：任何路径下都不留伪造实例
    foreach ($fp in @($script:FakeInstances)) {
        try { Stop-Process -Id $fp -Force -ErrorAction Stop } catch { }
    }
    Write-Host ''
    if ($KeepTemp) {
        Write-Host ('  [INFO] -KeepTemp：保留 ' + $tmp + '（不做残留断言）')
    } else {
        if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue }
        Write-Host '[E] 清理临时目录'
        Check (-not (Test-Path -LiteralPath $tmp)) ('E1 临时目录 0 残留（已删除 ' + $tmp + '）')
        Check (-not (Test-Path -LiteralPath (Join-Path $repo ('dist\v' + $TestVersion)))) ('E2 仓库 dist\v{0} 未被创建（真实产物位未触碰）' -f $TestVersion)
        Check (-not (Test-Path -LiteralPath (Join-Path $repo ('软件端\v' + $TestVersion)))) ('E3 仓库 软件端\v{0} 未被创建' -f $TestVersion)
    }
}

Write-Output ''
if ($script:OkAll) {
    Write-Output 'GUARD-SELFTEST=OK'
    exit 0
} else {
    Write-Output 'GUARD-SELFTEST=FAIL'
    exit 1
}
