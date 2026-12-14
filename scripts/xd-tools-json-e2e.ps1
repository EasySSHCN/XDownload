# xd-tools-json-e2e.ps1 —— xd-tools --format json 机器输出契约端到端断言
# (R-20261207-006 入池草稿验收项"补 e2e 断言脚本"; 终审补齐)
#
# 真实进程级冒烟, 覆盖单测够不到的 main() 参数解析与进程退出码:
#   1) 前置形态: --format json sha256 <file>     -> stdout 单行 completed JSON, exit 0
#   2) 尾随形态: sha256 <file> --format json     -> 同上 (回归线: 此前被静默忽略, 仍按 text 输出)
#   3) 失败形态: sha256 <missing> --format json  -> {"status":"failed","error":...}, exit 1, stderr 空
#   4) 实例未运行: add <url> --format json       -> failed 形状且 error 含"实例未运行", exit 1
#      (用 --rpc-endpoint 指向必不通的回环端口, 不依赖也不触碰本机真实实例/数据)
#   5) 缺少子命令: --format json                 -> stdout 仅单行 failed JSON, 用法走 stderr, exit 1
#   6) 非法取值: --format yaml sha256 <file>     -> exit 1, stdout 空
#   7) text 零差异: sha256 <file>                -> stdout 仅 64 位 hex 一行
#
# 用法: powershell -File scripts/xd-tools-json-e2e.ps1 [-Exe <xd-tools.exe>] [-NoBuild]
#   (Windows PowerShell 5.1 与 pwsh 7 均可; 文件保持 UTF-8 BOM — PS5.1 解析中文脚本的前提)
#   默认现场构建到临时目录 (CGO_ENABLED=0); 退出码 0=全过, 1=有断言失败。
#
# ==== 红线与本机闸（LB 2026-12-13 21:41，最高优先级）====
# 红线：禁止在本机运行被测产品的 Windows 端可执行文件（XDownload*.exe / xd-tools.exe / 任何 build 出的 exe）。
# 本机闸默认拒绝：不传 -AllowRunOnThisMachine 时，本脚本【不 go build xd-tools、不起任何 xd-tools 进程】，
#   直接打印 XD-TOOLS-E2E=UNVERIFIED(本机禁跑Windows端) 并以退出码 0 结束（"待环境"，与 PASS 可区分）。
# 传 -AllowRunOnThisMachine 才走原行为（会 build 并运行 xd-tools.exe = 违反红线），且输出 WARN 一行；仅限
#   CH-D（Win Server 2016 192.168.200.26，走审批）或 LB 明确授权的场景。
# 替代路径：① go test ./cmd/xd-tools/... ./internal/...（JSON 契约已由单测覆盖）；② 静态校验（strings/体积/SHA256）；
#   ③ CH-D 上带 -AllowRunOnThisMachine；④ 线上 HTTP 回读。
param(
    [string]$Exe,
    [switch]$NoBuild,
    [switch]$AllowRunOnThisMachine   # 默认拒绝：不传则本机禁跑被测 Windows exe
)
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent

# ---- 本机闸（默认拒绝）：build/起进程全部不发生 ----
if (-not $AllowRunOnThisMachine) {
    Write-Output 'XD-TOOLS-E2E localrun=DENIED(本机禁跑Windows端) build=skipped process=skipped'
    Write-Output 'XD-TOOLS-E2E=UNVERIFIED(本机禁跑Windows端)'
    Write-Output 'XD-TOOLS-E2E 替代路径: ① go test ./cmd/xd-tools/... ./internal/...；② 静态校验 strings/体积/SHA256；③ CH-D 上带 -AllowRunOnThisMachine；④ 线上 HTTP 回读'
    exit 0
}
Write-Output 'WARN: 本机运行违反 LB 2026-12-13 21:41 红线，仅在 CH-D/LB 授权场景使用'

$script:fails = 0
$script:builtHere = $false
function Assert([bool]$Cond, [string]$Msg) {
    if ($Cond) { Write-Host "  OK   $Msg" -ForegroundColor Green }
    else { Write-Host "  FAIL $Msg" -ForegroundColor Red; $script:fails++ }
}
# 机器契约: stdout 恰为单行合法 JSON (无多余行/前缀噪音)
function Out-SingleJson([string]$Out) {
    $t = $Out.Trim()
    if (-not $t -or $t.Contains("`n")) { return $null }
    try { return ($t | ConvertFrom-Json) } catch { return $null }
}
# Windows 命令行引号规则 (CommandLineToArgvW): 含空白/引号的参数用 " 包裹,
# 内部 " 前的反斜杠翻倍, 结尾反斜杠翻倍。.NET Framework 无 ArgumentList, 手工拼。
function Quote-Arg([string]$a) {
    if ($a -ne '' -and $a -notmatch '[\s"]') { return $a }
    return '"' + (($a -replace '(\\*)"', '$1$1\"') -replace '(\\+)$', '$1$1') + '"'
}
# 跑真实进程, stdout/stderr 分流捕获 (stderr 异步读防管道阻塞), 返回 Out/Err/Code。
# 兼容 Windows PowerShell 5.1 (DSH 工具链实际宿主) 与 pwsh 7。
function Invoke-Xd([string[]]$Argv) {
    $psi = New-Object System.Diagnostics.ProcessStartInfo
    $psi.FileName = $script:Exe
    $psi.Arguments = (($Argv | ForEach-Object { Quote-Arg $_ }) -join ' ')
    $psi.RedirectStandardOutput = $true
    $psi.RedirectStandardError = $true
    $psi.UseShellExecute = $false
    $psi.StandardOutputEncoding = New-Object System.Text.UTF8Encoding($false)
    $psi.StandardErrorEncoding = New-Object System.Text.UTF8Encoding($false)
    $p = [System.Diagnostics.Process]::Start($psi)
    $errTask = $p.StandardError.ReadToEndAsync()
    $so = $p.StandardOutput.ReadToEnd()
    $se = $errTask.Result
    if (-not $p.WaitForExit(60000)) { $p.Kill(); throw "xd-tools 超时未退出: $($Argv -join ' ')" }
    return [pscustomobject]@{ Out = $so; Err = $se; Code = $p.ExitCode }
}

if (-not $Exe) {
    $Exe = Join-Path $env:TEMP "xd-tools-json-e2e-$PID\xd-tools.exe"
    New-Item -ItemType Directory -Force (Split-Path $Exe -Parent) | Out-Null
    $env:CGO_ENABLED = '0'
    Push-Location $root
    try {
        if ($NoBuild -and (Test-Path $Exe)) { Write-Host "复用已构建产物: $Exe" }
        else {
            Write-Host '==> go build ./cmd/xd-tools'
            & go build -o $Exe ./cmd/xd-tools
            if ($LASTEXITCODE -ne 0) { throw 'xd-tools 构建失败' }
            $script:builtHere = $true
        }
    } finally { Pop-Location }
}
$script:Exe = $Exe

$work = Split-Path $Exe -Parent
# 含空格文件名: 顺带验证参数透传 (path 作为单个 argv 不被拆开)
$dataFile = Join-Path $work 'my data.bin'
[IO.File]::WriteAllText($dataFile, 'x')
$wantSha = (Get-FileHash $dataFile -Algorithm SHA256).Hash.ToLowerInvariant()
$missing = Join-Path $work 'missing.bin'

Write-Host "==> 1) 前置 --format json sha256"
$r = Invoke-Xd @('--format', 'json', 'sha256', $dataFile)
$j = Out-SingleJson $r.Out
Assert ($r.Code -eq 0) "exit 0 (got $($r.Code))"
Assert ($null -ne $j -and $j.status -eq 'completed' -and $j.sha256 -eq $wantSha) "stdout 单行 completed JSON 且 sha256 与 Get-FileHash 一致 (got $($r.Out.Trim()))"
Assert ($r.Err -eq '') "stderr 为空 (got '$($r.Err.Trim())')"

Write-Host "==> 2) 尾随 sha256 <file> --format json (终审修复回归线)"
$r2 = Invoke-Xd @('sha256', $dataFile, '--format', 'json')
$j2 = Out-SingleJson $r2.Out
Assert ($r2.Code -eq 0) "exit 0 (got $($r2.Code))"
Assert ($null -ne $j2 -and $j2.status -eq 'completed' -and $j2.sha256 -eq $wantSha) "尾随 --format json 生效: 单行 completed JSON (got '$($r2.Out.Trim())')"

Write-Host "==> 3) 失败 sha256 <missing> --format json"
$r3 = Invoke-Xd @('sha256', $missing, '--format', 'json')
$j3 = Out-SingleJson $r3.Out
Assert ($r3.Code -eq 1) "exit 1 (got $($r3.Code))"
Assert ($null -ne $j3 -and $j3.status -eq 'failed' -and $j3.error) "单行 failed JSON 且 error 非空 (got '$($r3.Out.Trim())')"
Assert ($r3.Err -eq '') "stderr 为空 (错误只进 error 字段, got '$($r3.Err.Trim())')"

Write-Host "==> 4) 实例未运行 add <url> --format json"
$r4 = Invoke-Xd @('add', 'https://example.invalid/x.bin', '--format', 'json', '--rpc-endpoint', 'http://127.0.0.1:1/jsonrpc')
$j4 = Out-SingleJson $r4.Out
Assert ($r4.Code -eq 1) "exit 1 (got $($r4.Code))"
Assert ($null -ne $j4 -and $j4.status -eq 'failed' -and $j4.error -like '*实例未运行*') "failed 形状且 error 含'实例未运行' (got '$($r4.Out.Trim())')"

Write-Host "==> 5) 缺少子命令 --format json"
$r5 = Invoke-Xd @('--format', 'json')
$j5 = Out-SingleJson $r5.Out
Assert ($r5.Code -eq 1) "exit 1 (got $($r5.Code))"
Assert ($null -ne $j5 -and $j5.status -eq 'failed' -and $j5.error -like '*缺少子命令*') "stdout 仅单行 failed JSON (got '$($r5.Out.Trim())')"
Assert ($r5.Err -ne '') "用法走 stderr"

Write-Host "==> 6) 非法 --format yaml"
$r6 = Invoke-Xd @('--format', 'yaml', 'sha256', $dataFile)
Assert ($r6.Code -ne 0) "exit 非 0 (got $($r6.Code))"
Assert ($r6.Out.Trim() -eq '') "stdout 为空 (错误走 stderr)"

Write-Host "==> 7) text 零差异 sha256 <file>"
$r7 = Invoke-Xd @('sha256', $dataFile)
Assert ($r7.Code -eq 0 -and $r7.Out.Trim() -eq $wantSha -and -not $r7.Out.Trim().Contains("`n")) "stdout 仅 64 位 hex 一行 (got '$($r7.Out.Trim())')"

if ($script:fails -gt 0) {
    Write-Host "xd-tools --format json e2e FAIL ($script:fails 项断言失败)" -ForegroundColor Red
    exit 1
}
if ($script:builtHere) {
    # 现场构建的临时产物：全过才清理 (失败保留现场供排查)
    Remove-Item (Split-Path $Exe -Parent) -Recurse -Force -ErrorAction SilentlyContinue
}
Write-Host 'xd-tools --format json e2e PASS (7/7 组)' -ForegroundColor Green
exit 0
