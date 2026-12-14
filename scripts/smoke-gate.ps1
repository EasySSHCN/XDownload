# smoke-gate.ps1 —— XDownload 发版冒烟门禁（移植 EasySSH F-P-02，push/release 前强制执行）
# 门禁项:
#   0) 前置检查：既有实例（MUTEX-PRECHECK-20261212）—— 见下方 §0 注释，同版本/异版本一律 FAIL 且不启动
#   1) 产物存在性（dist\v<ver>\XDownload-<ver>-portable.exe）
#   2) 嵌入标记校验（xdownload.addUri / view-settings / titlebar / set-dl-dir）
#   3) 启动冒烟（隔离目录，单进程口径：进程数=1 + 16800 监听 + WebUI 200 → 强制结束）
# 任一失败 → 中止发布并写入 release-log.md。
# SMOKE-NOSKIP-20261212：**不再有「应急发布 SKIPPED」分支**。任何原因导致未 PASS（含传入已废弃的
#   -SkipSmoke、产物缺失、标记缺失、启动冒烟失败）一律打印红字 + 留痕「冒烟门禁未通过，发布中止」+ throw。
#   -SkipSmoke 参数仅为兼容旧调用而保留，传入即失败（门禁不可跳过）。
#
# ==== 红线与本机闸（LB 2026-12-13 21:41，最高优先级）====
# 红线（LB 2026-12-13 21:41，复审 ④ 裁定口径）：禁止在本机运行**被测产品的运行件**——XDownload*-portable.exe 等；xd-tools.exe 属构建/签名工具链，不在禁令内（build-single-portable/release/regen-ota 调它不计违规）。
# 本机闸默认拒绝：不传 -AllowRunOnThisMachine 时，本脚本【只做静态段】（产物存在性 / 体积 / 嵌入标记只读校验），
#   不复制 exe、不 Start-Process、不做进程与 WebUI 探测；末行打印
#   SMOKE-GATE=UNVERIFIED(本机禁跑Windows端) 并以退出码 0 结束（"待环境"，与 PASS 可区分）。
# 传 -AllowRunOnThisMachine 才走原行为（会启动被测 exe = 违反红线），且输出 WARN 一行；仅限
#   CH-D（Win Server 2016 192.168.200.26，走审批）或 LB 明确授权的场景。
# 替代路径：① 静态段（static_exe/static_marker 行）；② go test ./...；③ CH-D 上带 -AllowRunOnThisMachine；
#   ④ 线上 HTTP 回读。**注意**：release.ps1 2/9 调本脚本时若未传开关，会得到 UNVERIFIED（exit 0 但非 PASS），
#   发布链路因此在本机不成立——这正是红线的预期效果。
param(
    [Parameter(Mandatory=$true)][string]$Version,
    [string]$Exe,
    [switch]$SkipSmoke,   # 【已废弃】传入即视为「冒烟门禁未通过」并 throw，不再写 SKIPPED 放行
    [switch]$AllowRunOnThisMachine   # 默认拒绝：不传则本机禁跑被测 Windows exe
)
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent   # 甲迁移 2026-12-08: 单仓上提后 scripts 父=仓库根（原两级上=外层根口径作废）
if (-not $Exe) { $Exe = Join-Path $root "dist\v$Version\XDownload-$Version-portable.exe" }

# ---- 本机闸（默认拒绝）：只跑静态段（只读文件），不复制 exe / 不起进程 ----
# 静态段刻意**不走 Fail()**：避免在默认（待环境）分支里写 release-log 或 throw，保证默认退出码 0。
if (-not $AllowRunOnThisMachine) {
    $staticOk = $true
    if (-not (Test-Path $Exe)) {
        Write-Output ("SMOKE static=exe-missing path=" + $Exe)
        $staticOk = $false
    } else {
        $len = (Get-Item $Exe).Length
        Write-Output ("SMOKE static_exe=OK path={0} bytes={1} mb={2}" -f $Exe, $len, [math]::Round($len / 1MB, 2))
        $txt = [Text.Encoding]::ASCII.GetString([IO.File]::ReadAllBytes($Exe))
        foreach ($m in @('xdownload.addUri', 'view-settings', 'titlebar', 'set-dl-dir')) {
            if ($txt.Contains($m)) { Write-Output ("SMOKE static_marker={0}:OK" -f $m) }
            else { Write-Output ("SMOKE static_marker={0}:MISSING" -f $m); $staticOk = $false }
        }
    }
    Write-Output 'SMOKE localrun=DENIED(本机禁跑Windows端) copy=skipped start=skipped probe=skipped'
    Write-Output ("SMOKE-GATE=UNVERIFIED(本机禁跑Windows端) static_ok={0}" -f $staticOk)
    Write-Output 'SMOKE 替代路径: ① 静态段（上方 static_* 行）；② go test ./...；③ CH-D 上带 -AllowRunOnThisMachine 跑启动冒烟；④ 线上 HTTP 回读'
    exit 0
}
Write-Output 'WARN: 本机运行违反 LB 2026-12-13 21:41 红线，仅在 CH-D/LB 授权场景使用'

function Write-GateLog([string]$Stage, [string]$Result, [string]$Reason = '') {
    $stamp = (Get-Date).ToString('yyyy-MM-dd HH:mm:ss')
    $r = ($Reason -replace '\r?\n', ' / ').Trim()
    if ($r.Length -gt 200) { $r = $r.Substring(0, 200) + '…' }
    $line = "- $stamp [dev-machine] v$Version $Stage`: $Result" + $(if ($r) { " — 原因: $r" } else { '' })
    Add-Content (Join-Path $PSScriptRoot 'release-log.md') $line -Encoding UTF8
}
function Fail([string]$why) {
    # SMOKE-NOSKIP-20261212：失败口径统一 —— 红字 + 留痕「冒烟门禁未通过，发布中止」+ throw
    Write-GateLog '冒烟门禁' 'FAIL' $why
    Write-GateLog '冒烟门禁' 'ABORT' '冒烟门禁未通过，发布中止'
    Write-Output 'SMOKE-RESULT=FAIL'
    Write-Host ('  ✗ 冒烟门禁未通过：' + $why) -ForegroundColor red
    Write-Host '冒烟门禁未通过，发布中止' -ForegroundColor red
    throw "冒烟门禁未通过，发布中止: $why"
}

# SMOKE-NOSKIP-20261212：-SkipSmoke 已废弃 —— 传入即判定「冒烟门禁未通过」（不再写 SKIPPED 放行）。
# 判据与其它失败一致：红字 + 留痕 + throw；调用方（release.ps1 0/9）另有同名参数级拒绝。
if ($SkipSmoke) {
    Write-Host '  ✗ 禁止跳过冒烟门禁（-SkipSmoke 已废弃）；必须真实执行 smoke-gate 并 PASS，SKIPPED 即中止发布' -ForegroundColor red
    Write-GateLog '冒烟门禁' 'FAIL' '禁止跳过冒烟门禁（-SkipSmoke 已废弃）'
    Write-Output 'SMOKE-RESULT=FAIL'
    Write-Host '冒烟门禁未通过，发布中止' -ForegroundColor red
    throw '冒烟门禁未通过，发布中止（-SkipSmoke 已废弃：必须真实执行 smoke-gate 并 PASS，SKIPPED 即中止发布）'
}

# 0) 前置检查：既有实例（MUTEX-PRECHECK-20261212）
# 假阴性根因（2026-12-12 自测暴露）：真单进程语义靠命名互斥体 `Local\XDownload.SingleInstance`
#   （cmd\XDownload\singleinstance_windows.go）。**已有实例在跑时**，本脚本复制出来的新实例在 main 早期
#   acquireSingleInstance() 得到 existed=true 就**直接退出**，于是 §3 的「进程数=1」口径数到 0 →
#   输出 SMOKE-RESULT=FAIL 进程数=0，把「环境里有实例」误报成「冒烟失败」，误导排查方向。
# 修法：**起进程之前**先枚举同名实例，只要存在任何 XDownload 实例即 FAIL 且不启动：
#   - 同版本 v<Version> → 提示先关闭该实例（它可能正是上一次冒烟的残留）；
#   - 其它版本 → 互斥体同样冲突（单实例互斥体不带版本），也需要先关闭。
# 机器判据（stdout，父进程 *>&1 捕获）：
#   SMOKE-PRECHECK=EXISTING-INSTANCE pid=<pid> path=<path>   ← 命中既有实例（随后 SMOKE-RESULT=FAIL）
#   SMOKE-PRECHECK=CLEAN                                     ← 无既有实例，继续常规门禁
function Get-XdRunningInstances {
    $found = @()
    $cands = @()
    try { $cands = @(Get-Process -ErrorAction SilentlyContinue) } catch { $cands = @() }
    foreach ($p in $cands) {
        $nm = ''
        try { $nm = [string]$p.ProcessName } catch { continue }
        # 只认 XDownload 本体与绿色版命名 XDownload-<ver>-portable（ProcessName 不含 .exe；-match 本身不区分大小写）
        if ($nm -notmatch '^XDownload(-[0-9][0-9A-Za-z\.\-]*-portable)?$') { continue }
        $pp = ''
        try { $pp = [string]$p.Path } catch { $pp = '' }
        $pi = 0
        try { $pi = [int]$p.Id } catch { continue }
        # 版本判定：优先 exe 名（XDownload-<ver>-portable），其次仓库 dist\v<ver>\ 路径；都取不到记「未知」
        $ver = ''
        if ($nm -match '^XDownload-([0-9][0-9A-Za-z\.\-]*)-portable$') { $ver = $Matches[1] }
        if (-not $ver -and $pp -match '\\dist\\v([0-9][0-9A-Za-z\.\-]*)\\') { $ver = $Matches[1] }
        $found += [pscustomobject]@{ Pid = $pi; Name = $nm; Path = $pp; Version = $ver.TrimEnd('.') }
    }
    return $found
}
$targetVer = ([string]$Version).Trim().TrimStart('v', 'V')
$instances = @(Get-XdRunningInstances)
if ($instances.Count -gt 0) {
    foreach ($i in $instances) {
        # 判据行：pid/path 原样给出，便于人直接去关那个进程
        Write-Output ("SMOKE-PRECHECK=EXISTING-INSTANCE pid=" + $i.Pid + " path=" + $i.Path)
    }
    $sameVer = @($instances | Where-Object { $_.Version -and ($_.Version -eq $targetVer) })
    $detail = (@($instances | ForEach-Object {
        $v = if ($_.Version) { 'v' + $_.Version } else { '版本未知' }
        "$v pid=$($_.Pid) path=$($_.Path)"
    }) -join '；')
    if ($sameVer.Count -gt 0) {
        Fail ("冒烟前置检查: 已存在同版本实例（v$targetVer）—— $detail。请先关闭该实例再重跑；若该实例即上一次冒烟的残留，同样需要结束它（互斥体 Local\XDownload.SingleInstance 未释放时新实例会直接退出，旧口径会把这种环境误判为「进程数为 0」的冒烟失败）")
    } else {
        Fail ("冒烟前置检查: 已存在其他版本实例—— $detail。单实例互斥体 Local\XDownload.SingleInstance 不带版本，请先关闭这些实例再跑 v$targetVer 冒烟")
    }
}
Write-Output 'SMOKE-PRECHECK=CLEAN'

# 1) 产物存在
if (-not (Test-Path $Exe)) { Fail "产物不存在: $Exe" }
Write-Host "  ✓ 产物存在: $Exe ($([math]::Round((Get-Item $Exe).Length/1MB,1)) MB)"

# 2) 嵌入标记校验
$bytes = [IO.File]::ReadAllBytes($Exe)
$text = [Text.Encoding]::ASCII.GetString($bytes)
foreach ($m in @("xdownload.addUri", "view-settings", "titlebar", "set-dl-dir")) {
    if (-not $text.Contains($m)) { Fail "嵌入标记缺失: $m" }
}
Write-Host '  ✓ 嵌入标记校验通过（addUri/view-settings/titlebar/set-dl-dir）'

# 3) 启动冒烟（隔离目录，不碰用户数据）
$tmp = Join-Path $env:TEMP "xd-smoke-$PID"
Remove-Item $tmp -Recurse -Force -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Force $tmp | Out-Null
Copy-Item $Exe (Join-Path $tmp 'xdownload.exe') -Force
Start-Process (Join-Path $tmp 'xdownload.exe') -WorkingDirectory $tmp
Start-Sleep 8
# SINGLE-PROCESS-20261202：R-20261129-001 起为真单进程（无 xdownload-core 子进程），
# 旧双进程口径在此必假阴性 → 门禁改为：进程数=1 + 16800 监听 + WebUI 200。
$procs = @(Get-Process | Where-Object { $_.Path -like "$tmp*" })
$portOk  = netstat -ano | Select-String ':16800\s+.*LISTENING'
$uiOk    = $false
try { $r = Invoke-WebRequest -Uri 'http://127.0.0.1:16800/ui/?probe=1' -UseBasicParsing -TimeoutSec 5; $uiOk = ($r.StatusCode -eq 200) } catch {}
Get-Process | Where-Object { $_.Path -like "$tmp*" } | Stop-Process -Force -ErrorAction SilentlyContinue
Start-Sleep 1
Remove-Item $tmp -Recurse -Force -ErrorAction SilentlyContinue

if ($procs.Count -ne 1) { Fail ("冒烟: 进程数=" + $procs.Count + "（单进程口径应为 1）") }
if (-not $portOk)   { Fail '冒烟: 16800 未监听' }
if (-not $uiOk)     { Fail '冒烟: WebUI 非 200' }
Write-Host '  ✓ 启动冒烟通过（单进程 + 16800 监听 + WebUI 200，已清理）'

# SMOKE-RESULT=PASS 是**机器判据**（走 stdout，父进程 release.ps1 用 *>&1 捕获后逐字匹配）；
# 下面那句 Write-Host 只是人看的界面文字 —— 切勿把判据写成 Write-Host（PS 5.1 信息流不经管道）。
Write-Output 'SMOKE-RESULT=PASS'
Write-GateLog '冒烟门禁' 'PASS'
Write-Host "冒烟门禁 PASS ✓ (v$Version)" -ForegroundColor Green
