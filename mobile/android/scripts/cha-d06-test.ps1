#requires -Version 5.1
<#
.SYNOPSIS
  D-06 合并重跑窗口脚本（由 cha-w1-test.ps1 复制改造，判据不变）：在最终候选 APK 上重跑 hostops 主链 +
  W1（R5 进度通知 + R6a pending 可见性观测 + R6b 同名冲突第二次运行；debug 包 cn.xdownload.mobile.dev）。
  默认受测 APK 为 build/apk/XDownload-Mobile-P2-e04ui-legacy-fix-debug.apk
  （FFAE2F8DD50B8A66CB539F30B79BC819407F57344F74868D65C08484B3EB58AA / 69,013,246B），
  可通过 -Apk / -ExpectedSha256 显式传入；APK SHA 校验始终按参数/清单执行，不绑定旧 8B7 候选。
  开头自记本脚本 SHA（SCRIPT_SHA256/SCRIPT_BYTES/SCRIPT_LINES 写入 run.log 首行；
  result.json 顶层写 scriptSha256/scriptPath/scriptBytes/scriptLines）。
  W1 不含 R2：当前 APK 未接线 settings UI，R2 留待含 W-09 设置接线的下一 APK。

.DESCRIPTION
  流程：主机侧校验（APK SHA/包名、参数）→ 设备在线/解锁/前台预检 → 启动 fixture-server →
  adb reverse（仅本脚本端口）→ 安装 dev APK → 等待包可见 → pm grant → pm clear → am start 带 --es xdP1Url 与
  --es xdP1Target 触发 P1ChainHarness → 通知权限弹窗处理（最多轮询 10s；仅当 dump 根包与前台焦点均为
  com.android.permissioncontroller、文案为通知权限且存在可点击的精确「允许」按钮时点击，最多 2 次；否则只记录
  PERMISSION_DIALOG=... 不点击）→ 轮询 files/p1-chain.log 直到 PASS/FAIL 或超时；
  R6a：轮询中首次出现 downloading 行且未到终态时，执行一次 content query（投影 _id:_display_name:relative_path:
  _size:_data:is_pending，按 QueryOk 判查询失败）与 ls -l /sdcard/Download/XDownload/，记录
  pendingVisibilityDuringDownload（rows/visible/queryOk/pendingSeen 等；观测证据，非硬判据，查询失败不静默 PASS）；
  R5：当最后一条链状态行的 state 为 downloading 时重试抓取可选进度通知（dumpsys notification --noredact；
  活动 dev NotificationRecord 含「下载中」/「Downloading」即 hit 并停止，miss 在 downloading 持续期间重试，
  单窗口最多 12 次；命中时把正文文本与记录 id 写入 result.json；非硬判据）→
  校验日志序列、public Downloads 文件（MediaStore 查询/路径、IS_PENDING、SHA-256 与 fixture 同参数预期内容比对）、
  私有目录无同名文件、完成通知 →
  R6b：首次链路 PASS 且公共三证通过后（默认开启，-SkipSecondRun 或 -SameNameSecondRun $false 跳过），保留第一个
  公共文件，am force-stop dev → 清 files/p1-chain.log（P1ChainHarness 为 append 写；清失败时按首轮行数取尾部）→
  以同 URL/同 target 再 am start（新进程重置 once 守卫）→ 等第二次 PASS → 等待公共查询出现 2 行（原文件 + 系统
  改名文件，如 p1-chain (1).bin），记录两行字段与 sha256；成功/失败按实际记录；随后清理两条公共文件并核对 0 行/无文件 →
  截图/取证 → 无论成败固定收尾：
  停本脚本 fixture 进程、reverse --remove tcp:<P>、force-stop、回桌面、pm clear、
  adb uninstall cn.xdownload.mobile.dev、清理公共 Download 下的测试文件（含同名变体）并核对仅真实包留在机。
  全程不触碰真实包 cn.xdownload.mobile（仅最终包列表读取核对存在）。

  证据目录默认 mobile/docs/p1/evidence/cha-d06-<yyyyMMdd-HHmmss>/，可用 -OutDir 指定。
  -WhatIf：只做主机侧校验并打印计划执行的设备/服务操作，不启动服务、不执行任何设备命令。
  -HostPreflightOnly：主机侧预检子集（APK/参数校验 + 启动 fixture-server + HTTP /healthz +
  预期内容哈希 + 运行中只读共享方式读取 fixture.log），之后停掉 fixture-server；不调用 adb/不碰设备。
  -SelfTest：主机侧纯函数单测（通知权限弹窗 XML 解析/根包校验/允许按钮 bounds 与中心点/异常不点击，
  以及 xdP1Target 传参、默认期望内容哈希、MediaStore 查询解析/is_pending、公共路径解析、下载中通知
  （含重试决策/最新链状态/观察结果/正文与记录 id 提取）、xdownload 包列表过滤、R6a pending 观测字段、
  R6b 同名变体行判定/评估/两次启动日志行范围/两条清理目标），默认样例为窗口 4 证据 dump-layout-fail.xml（可用 -SelfTestXml 指定）；
  不调用 adb/不碰设备/不启动服务。
  fixture-server 的重定向文件 fixture-stdout.raw.log / fixture-stderr.raw.log 在运行期绝不读取；
  就绪判定只走 HTTP GET /healthz（最多等 10s）。

.NOTES
  退出码：0 = PASS 且收尾成功；1 = FAIL（含收尾失败）；2 = ABORT（参数/主机校验/设备预检未通过）。
  真机通道审批与 coord_release 由窗口 runner 负责，本脚本不调用 coord。
#>
param(
    [string]$Serial = '192.168.200.161:5555',
    [int]$Port = 18766,
    [string]$Apk = '',
    [string]$OutDir = '',
    [int]$SizeBytes = 6291456,
    [int]$ThrottleBps = 524288,
    [string]$TargetRef = 'mediastore:downloads',
    [string]$PublicDirName = 'p1-chain.bin',
    [string]$ExpectedSha256 = 'FFAE2F8DD50B8A66CB539F30B79BC819407F57344F74868D65C08484B3EB58AA',
    [int]$TimeoutSec = 90,
    [bool]$SameNameSecondRun = $true,
    [switch]$SkipSecondRun,
    [string]$Adb = 'adb',
    [string]$Node = 'node',
    [switch]$WhatIf,
    [switch]$HostPreflightOnly,
    [switch]$SelfTest,
    [string]$SelfTestXml = ''
)

# ===================== D-06 新脚本自记 SHA（纯主机函数，SelfTest 直接调用） =====================
# 返回本脚本自身的 SHA256（大写十六进制，与 1647 的 scriptSha256 口径一致）、字节数、行数与 run.log 首行。
function Get-ScriptSelfIdentity {
    param([string]$Path)
    $item = Get-Item -LiteralPath $Path
    $sha = (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash.ToUpperInvariant()
    $lines = @(Get-Content -LiteralPath $Path).Count
    $bytes = [int64]$item.Length
    $line = ("SCRIPT_SHA256={0} SCRIPT_BYTES={1} SCRIPT_LINES={2}" -f $sha, $bytes, $lines)
    return [pscustomobject]@{ Sha256 = $sha; Bytes = $bytes; Lines = $lines; RunLogLine = $line }
}

# 构造 result.json 顶层对象：先写 scriptSha256/scriptPath/scriptBytes/scriptLines，再并入既有字段。
function New-ResultSummaryObject {
    param(
        [System.Collections.IDictionary]$Base,
        [string]$ScriptSha256,
        [string]$ScriptPath,
        [int64]$ScriptBytes,
        [int]$ScriptLines
    )
    $summary = [ordered]@{
        scriptSha256 = $ScriptSha256
        scriptPath   = $ScriptPath
        scriptBytes  = $ScriptBytes
        scriptLines  = $ScriptLines
    }
    foreach ($k in @($Base.Keys)) { $summary[$k] = $Base[$k] }
    return $summary
}

$script:SelfIdentity = Get-ScriptSelfIdentity -Path $PSCommandPath
$ScriptSelfSha256 = $script:SelfIdentity.Sha256
$ScriptSelfBytes = $script:SelfIdentity.Bytes
$ScriptSelfLines = $script:SelfIdentity.Lines
$script:RunLogHeaderWritten = $false
$DefaultApkFileName = 'XDownload-Mobile-P2-e04ui-legacy-fix-debug.apk'
$DefaultExpectedApkSha256 = 'FFAE2F8DD50B8A66CB539F30B79BC819407F57344F74868D65C08484B3EB58AA'

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 2.0
$script:PlanOnly = [bool]$WhatIf

# 固定测试专用包；真实包 cn.xdownload.mobile 在本脚本中绝不出现于任何命令。
$Package = 'cn.xdownload.mobile.dev'
$Activity = 'cn.xdownload.mobile.MainActivity'
$ChainLogRel = 'files/p1-chain.log'
$Seed = 7
$TargetRef = $TargetRef.Trim()
$PublicDirName = $PublicDirName.Trim()
$PublicTarget = ($TargetRef -eq 'mediastore:downloads')
# 默认夹具（6291456 bytes / seed=7）的主机预期内容哈希；仅作默认参数下的常量绑定与 SelfTest 校验。
$DefaultExpectedContentSha256 = 'D65B2C1DF3CB7C8B5AAB9C61646E781A0EC1C80EF6762D3C9D793C7C6BF8B7BB'
# AndroidHostOps.openWrite 的 MediaStore 相对目录（Download/XDownload/），物理路径按卷映射解析。
$PublicRelDir = 'Download/XDownload'
$MediaDownloadsUri = 'content://media/external/downloads'
# 系统通知权限弹窗（Android 12/EMUI：GrantPermissionsActivity）；只认该包名下发的弹窗。
$PermissionControllerPackage = 'com.android.permissioncontroller'
$PermDumpRemote = '/sdcard/xd-perm.xml'
# 可选进度通知抓取上限（仅在 downloading 持续期间重试；命中/达到上限即停；非硬判据）。
$ProgressCaptureMaxAttempts = 12

$ScriptDir = $PSScriptRoot
$AndroidDir = Split-Path -Parent $ScriptDir
$MobileDir = Split-Path -Parent $AndroidDir
$RepoRoot = Split-Path -Parent $MobileDir
$ServerScript = Join-Path (Join-Path $MobileDir 'tools') 'fixture-server\server.mjs'
$FixtureRoot = Join-Path (Join-Path $MobileDir 'contracts') 'examples'
$SumsPath = Join-Path (Join-Path $AndroidDir 'build') 'SHA256SUMS.txt'

if ([string]::IsNullOrWhiteSpace($OutDir)) {
    if ($SelfTest) {
        # 解析单测为纯主机动作，不污染证据目录。
        $OutDir = Join-Path ([System.IO.Path]::GetTempPath()) 'xd-cha-selftest'
    } else {
        $OutDir = Join-Path (Join-Path (Join-Path $MobileDir 'docs') 'p1\evidence') ('cha-d06-' + (Get-Date -Format 'yyyyMMdd-HHmmss'))
    }
}
$OutDir = [System.IO.Path]::GetFullPath($OutDir)
if (-not (Test-Path -LiteralPath $OutDir)) { New-Item -ItemType Directory -Path $OutDir -Force | Out-Null }

if ([string]::IsNullOrWhiteSpace($Apk)) {
    $Apk = Join-Path (Join-Path (Join-Path $AndroidDir 'build') 'apk') $DefaultApkFileName
} elseif (-not [System.IO.Path]::IsPathRooted($Apk)) {
    $Apk = Join-Path (Get-Location).Path $Apk
}
$Apk = [System.IO.Path]::GetFullPath($Apk)

$RunLog = Join-Path $OutDir 'run.log'
$FixtureLog = Join-Path $OutDir 'fixture.log'
# Start-Process 重定向目标由子进程持有写句柄；运行期绝不读取这两个文件（仅作为事后原始证据保留）。
$FixtureOut = Join-Path $OutDir 'fixture-stdout.raw.log'
$FixtureErr = Join-Path $OutDir 'fixture-stderr.raw.log'
$PreflightPath = Join-Path $OutDir 'preflight.txt'
$CleanupLog = Join-Path $OutDir 'cleanup.log'
$DeviceLogPath = Join-Path $OutDir 'p1-chain.log'
$ResultPath = Join-Path $OutDir 'result.json'

$script:Stage = 'preflight'
$script:Result = 'ABORT'
$script:Reason = ''
$script:ExitCode = 2
$script:FixtureProc = $null
$script:ReverseAdded = $false
$script:Started = $false
$script:DeviceOffline = $false
$script:CleanupDecision = 'not_run'
$script:CleanupManualRequired = $false
$script:DeviceCleanupPending = $false
$script:FixtureLogNeedPostStopRead = $false
$script:Resource = [ordered]@{}
$script:HostopsCriteria = [ordered]@{ status = 'NOT_EVALUATED'; failures = @() }
$script:CompletionNotification = [ordered]@{ status = 'NOT_EVALUATED'; reason = 'not_evaluated' }
$script:ProgressNotification = [ordered]@{ status = 'not_captured'; attempts = 0; record_id = ''; text = ''; hit_file = '' }
$script:SameName = [ordered]@{ status = 'NOT_RUN'; enabled = [bool]$SameNameSecondRun; rowsBefore = $null; rowsAfter = $null; names = @(); secondPass = $null; reason = 'not_run'; rows = @(); cleanup = $null }
$script:SecondRunEnabled = [bool]$SameNameSecondRun -and (-not [bool]$SkipSecondRun)

function Write-RunLog {
    param([string]$Message)
    # run.log 首行固定为脚本自身 SHA/字节/行数（无论首个日志调用点在哪）。
    if (-not $script:RunLogHeaderWritten) {
        $script:RunLogHeaderWritten = $true
        $headerLine = $script:SelfIdentity.RunLogLine
        Write-Host $headerLine
        Add-Content -LiteralPath $RunLog -Value $headerLine -Encoding UTF8
    }
    $line = ('[{0}] {1}' -f (Get-Date -Format 'HH:mm:ss.fff'), $Message)
    Write-Host $line
    Add-Content -LiteralPath $RunLog -Value $line -Encoding UTF8
}

function Write-Preflight {
    param([string]$Text)
    Add-Content -LiteralPath $PreflightPath -Value $Text -Encoding UTF8
}

# Windows 命令行参数转义（纯函数，CommandLineToArgvW/CRT 规则）；保证 shell 远程命令串、含空格路径不被拆参。
function ConvertTo-Win32Argument {
    param([string]$Value)
    if ($null -eq $Value) { $Value = '' }
    if ($Value -eq '') { return '""' }
    if ($Value -notmatch '[\s"]') { return $Value }
    $sb = New-Object System.Text.StringBuilder
    [void]$sb.Append('"')
    $backslashes = 0
    foreach ($ch in $Value.ToCharArray()) {
        if ($ch -eq '\') {
            $backslashes++
        } elseif ($ch -eq '"') {
            [void]$sb.Append(('\' * (($backslashes * 2) + 1)))
            [void]$sb.Append('"')
            $backslashes = 0
        } else {
            if ($backslashes -gt 0) { [void]$sb.Append(('\' * $backslashes)); $backslashes = 0 }
            [void]$sb.Append($ch)
        }
    }
    if ($backslashes -gt 0) { [void]$sb.Append(('\' * ($backslashes * 2))) }
    [void]$sb.Append('"')
    return $sb.ToString()
}

function ConvertTo-Win32ArgumentLine {
    param([string[]]$Arguments)
    $parts = @()
    foreach ($a in @($Arguments)) { $parts += (ConvertTo-Win32Argument -Value ([string]$a)) }
    return ($parts -join ' ')
}

# 按 adb 命令类别给出默认超时（纯函数）：默认 30s；安装/拉文件/查询类按需 60s；logcat/dump 类 <=20s。
function Get-AdbTimeoutMs {
    param([string[]]$AdbArgs)
    $a = @($AdbArgs)
    if ($a.Count -eq 0) { return 30000 }
    $head = ([string]$a[0]).ToLowerInvariant()
    if (($head -eq 'install') -or ($head -eq 'pull')) { return 60000 }
    if ($head -eq 'logcat') { return 15000 }
    if ($head -eq 'exec-out') { return 15000 }
    if ($head -eq 'shell') {
        $rest = ''
        if ($a.Count -gt 1) { $rest = ((@($a[1..($a.Count - 1)]) | ForEach-Object { [string]$_ }) -join ' ') }
        $restLower = $rest.ToLowerInvariant()
        if ($restLower -match '(^|\s)(dumpsys|uiautomator|screencap|logcat)(\s|$)') { return 15000 }
        if ($restLower -match '(^|\s)cat(\s|$)') { return 15000 }
        if ($restLower -match '(^|\s)content\s+query(\s|$)') { return 60000 }
        if ($restLower -match '(^|\s)pm\s+(list|path)(\s|$)') { return 60000 }
        if ($restLower -match '(^|\s)getprop(\s|$)') { return 60000 }
        return 30000
    }
    return 30000
}

# 结果对象构造（纯函数）：保持既有 .Lines/.Text/.ExitCode 返回形状，并附带 TimedOut/TimeoutMs/ElapsedMs。
# 超时：ExitCode=124（非 0）、Text/Lines 含 TIMEOUT；启动失败：ExitCode=-1、Text 含 ADB_ERROR。
function New-AdbResultObject {
    param(
        [string]$StdOut = '',
        [string]$StdErr = '',
        [int]$ExitCode = 0,
        [bool]$TimedOut = $false,
        [int]$TimeoutMs = 30000,
        [int]$ElapsedMs = 0,
        [string]$ProcessError = '',
        [string]$CommandSummary = ''
    )
    $lines = New-Object System.Collections.ArrayList
    foreach ($chunk in @($StdOut, $StdErr)) {
        if (-not [string]::IsNullOrEmpty($chunk)) {
            $norm = ($chunk -replace "`r`n", "`n")
            $norm = ($norm -replace "`r", "`n")
            if ($norm.EndsWith("`n")) { $norm = $norm.Substring(0, $norm.Length - 1) }
            foreach ($ln in ($norm -split "`n")) { [void]$lines.Add([string]$ln) }
        }
    }
    if (-not [string]::IsNullOrEmpty($ProcessError)) { [void]$lines.Add("ADB_ERROR: " + $ProcessError) }
    $code = $ExitCode
    if ($TimedOut) {
        [void]$lines.Add(("TIMEOUT: adb {0} exceeded {1}ms; process killed" -f $CommandSummary, $TimeoutMs))
        $code = 124
    } elseif (($ProcessError -ne '') -and ($code -eq 0)) {
        $code = -1
    }
    $arr = @($lines.ToArray())
    return [pscustomobject]@{
        Lines     = $arr
        Text      = ($arr -join "`n")
        ExitCode  = $code
        TimedOut  = [bool]$TimedOut
        TimeoutMs = $TimeoutMs
        ElapsedMs = $ElapsedMs
    }
}

# 统一 adb 进程执行（PS 5.1）：System.Diagnostics.Process 异步读流 + WaitForExit(ms)，超时 Kill。
# PS 5.1 的 `& adb` 没有超时，设备掉线时 adb logcat/install 会长期阻塞；此封装确保任何调用都在界内返回。
function Invoke-AdbProcessCore {
    param(
        [string[]]$AdbArgs,
        [int]$TimeoutMs = 30000,
        [string]$BinaryOutPath = ''
    )
    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    $timedOut = $false
    $exitCode = -1
    $stdOut = ''
    $stdErr = ''
    $processError = ''
    $proc = $null
    $fs = $null
    try {
        $psi = New-Object System.Diagnostics.ProcessStartInfo
        $psi.FileName = [string]$script:Adb
        $fullArgs = @('-s', [string]$Serial) + @($AdbArgs)
        $psi.Arguments = ConvertTo-Win32ArgumentLine -Arguments $fullArgs
        $psi.UseShellExecute = $false
        $psi.CreateNoWindow = $true
        $psi.RedirectStandardOutput = $true
        $psi.RedirectStandardError = $true
        try { $psi.StandardOutputEncoding = New-Object System.Text.UTF8Encoding($false) } catch { }
        try { $psi.StandardErrorEncoding = New-Object System.Text.UTF8Encoding($false) } catch { }
        $proc = New-Object System.Diagnostics.Process
        $proc.StartInfo = $psi
        if (-not $proc.Start()) {
            $processError = 'process_start_returned_false'
            return [pscustomobject]@{ TimedOut = $false; ExitCode = -1; StdOut = ''; StdErr = ''; ProcessError = $processError; ElapsedMs = [int]$sw.ElapsedMilliseconds }
        }
        $outTask = $null
        $copyTask = $null
        if ($BinaryOutPath -ne '') {
            $fs = [System.IO.File]::Open($BinaryOutPath, [System.IO.FileMode]::Create, [System.IO.FileAccess]::Write, [System.IO.FileShare]::None)
            $copyTask = $proc.StandardOutput.BaseStream.CopyToAsync($fs)
        } else {
            $outTask = $proc.StandardOutput.ReadToEndAsync()
        }
        $errTask = $proc.StandardError.ReadToEndAsync()
        $exited = $false
        try { $exited = $proc.WaitForExit($TimeoutMs) } catch { $processError = 'wait_error: ' + $_.Exception.Message }
        if (-not $exited) {
            $timedOut = $true
            try { $proc.Kill() } catch { }
            try { [void]$proc.WaitForExit(5000) } catch { }
            try {
                if (-not $proc.HasExited) { Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue }
            } catch { }
        } else {
            try { $proc.WaitForExit() } catch { }
        }
        if ($proc.HasExited) {
            try { $exitCode = [int]$proc.ExitCode } catch { $exitCode = -1 }
        } else {
            $processError = ($processError + ' process_not_exited_after_kill').Trim()
        }
        if ($BinaryOutPath -eq '') {
            try {
                if ($null -ne $outTask) {
                    if ($outTask.Wait(3000)) { $stdOut = [string]$outTask.Result } else { $processError = ($processError + ' stdout_read_timeout').Trim() }
                }
            } catch { $processError = ($processError + ' stdout_read_error: ' + $_.Exception.Message).Trim() }
        } else {
            try {
                if ($null -ne $copyTask) {
                    if (-not $copyTask.Wait(3000)) { $processError = ($processError + ' binary_copy_timeout').Trim() }
                }
            } catch { $processError = ($processError + ' binary_copy_error: ' + $_.Exception.Message).Trim() }
        }
        try {
            if ($null -ne $errTask) {
                if ($errTask.Wait(3000)) { $stdErr = [string]$errTask.Result } else { $processError = ($processError + ' stderr_read_timeout').Trim() }
            }
        } catch { $processError = ($processError + ' stderr_read_error: ' + $_.Exception.Message).Trim() }
    } catch {
        if ($null -eq $proc) { $processError = 'process_start_error: ' + $_.Exception.Message }
        else { $processError = ($processError + ' process_error: ' + $_.Exception.Message).Trim() }
    } finally {
        try { if ($null -ne $fs) { $fs.Dispose() } } catch { }
        try {
            if (($null -ne $proc) -and (-not $proc.HasExited)) { try { $proc.Kill() } catch { } }
        } catch { }
        try { if ($null -ne $proc) { $proc.Dispose() } } catch { }
        $sw.Stop()
    }
    if ($timedOut) {
        $exitCode = 124
    } elseif (($processError -ne '') -and ($exitCode -eq 0)) {
        $exitCode = -1
    }
    return [pscustomobject]@{ TimedOut = $timedOut; ExitCode = $exitCode; StdOut = $stdOut; StdErr = $stdErr; ProcessError = $processError; ElapsedMs = [int]$sw.ElapsedMilliseconds }
}

# 保留既有调用形状 .Lines/.Text/.ExitCode；新增 .TimedOut 等字段。超时后进程已被 Kill，调用方可按失败处理。
function Invoke-Adb {
    param(
        [string[]]$AdbArgs,
        [int]$TimeoutMs = 30000
    )
    if (-not $PSBoundParameters.ContainsKey('TimeoutMs')) { $TimeoutMs = Get-AdbTimeoutMs -AdbArgs $AdbArgs }
    if ($TimeoutMs -le 0) { $TimeoutMs = 30000 }
    $core = Invoke-AdbProcessCore -AdbArgs $AdbArgs -TimeoutMs $TimeoutMs
    $summary = ((@($AdbArgs) | ForEach-Object { [string]$_ }) -join ' ')
    if ($summary.Length -gt 160) { $summary = $summary.Substring(0, 160) + '...' }
    return (New-AdbResultObject -StdOut ([string]$core.StdOut) -StdErr ([string]$core.StdErr) -ExitCode ([int]$core.ExitCode) -TimedOut ([bool]$core.TimedOut) -TimeoutMs $TimeoutMs -ElapsedMs ([int]$core.ElapsedMs) -ProcessError ([string]$core.ProcessError) -CommandSummary $summary)
}

# 二进制 stdout 落盘（截屏/exec-out cat）同样走统一超时与 Kill，避免 cmd.exe 重定向无超时挂起。
function Invoke-AdbBinaryToFile {
    param(
        [string[]]$AdbArgs,
        [string]$Path,
        [int]$TimeoutMs = 15000
    )
    if ($TimeoutMs -le 0) { $TimeoutMs = Get-AdbTimeoutMs -AdbArgs $AdbArgs }
    $core = Invoke-AdbProcessCore -AdbArgs $AdbArgs -TimeoutMs $TimeoutMs -BinaryOutPath $Path
    $summary = ((@($AdbArgs) | ForEach-Object { [string]$_ }) -join ' ')
    if ($summary.Length -gt 160) { $summary = $summary.Substring(0, 160) + '...' }
    return (New-AdbResultObject -StdOut '' -StdErr ([string]$core.StdErr) -ExitCode ([int]$core.ExitCode) -TimedOut ([bool]$core.TimedOut) -TimeoutMs $TimeoutMs -ElapsedMs ([int]$core.ElapsedMs) -ProcessError ([string]$core.ProcessError) -CommandSummary $summary)
}

# adb devices 输出解析（纯函数）：仅当目标 serial 行存在且 state 精确为 device 才算在线。
function Test-AdbDeviceOnlineFromOutput {
    param([string]$Text, [string]$Serial)
    if ([string]::IsNullOrWhiteSpace($Text) -or [string]::IsNullOrWhiteSpace($Serial)) { return $false }
    $target = $Serial.Trim()
    foreach ($raw in ($Text -split "`r?`n")) {
        $line = $raw.Trim()
        if ($line -eq '' -or ($line -match '^List of devices attached') -or $line.StartsWith('*')) { continue }
        $parts = @($line -split '\s+')
        if (($parts.Count -ge 2) -and ($parts[0] -eq $target) -and ($parts[1] -eq 'device')) { return $true }
    }
    return $false
}

# 解析实际用于在线探测的 serial（纯函数）：未显式传参（空/空白）时继承脚本级 $Serial，避免清理/失败取证读出未赋值变量。
function Resolve-AdbProbeSerial {
    param([string]$Serial = '')
    if ([string]::IsNullOrWhiteSpace($Serial)) { return [string]$script:Serial }
    return $Serial.Trim()
}

# 设备在线判定（纯函数）：仅当 adb devices 未超时、退出码 0、且目标 serial 行 state 精确为 device 才算在线；
# 命令失败/超时/输出为空或状态非 device 均按离线（未知）处理，不把在线误判离线。
function Get-AdbDeviceOnlineState {
    param($ProbeResult, [string]$Serial = '')
    $effective = Resolve-AdbProbeSerial -Serial $Serial
    $online = $false
    $timedOut = $false
    $exitCode = -1
    $text = ''
    if ($null -ne $ProbeResult) {
        $timedOut = [bool]$ProbeResult.TimedOut
        $exitCode = [int]$ProbeResult.ExitCode
        $text = [string]$ProbeResult.Text
        if ((-not $timedOut) -and ($exitCode -eq 0)) {
            $online = Test-AdbDeviceOnlineFromOutput -Text $text -Serial $effective
        }
    }
    return [pscustomobject]@{ Online = [bool]$online; TimedOut = [bool]$timedOut; ExitCode = $exitCode; Text = $text; Serial = $effective }
}

# 设备在线检测：adb devices（10s 超时）；默认 serial 继承脚本级 $Serial；命令失败或超时按离线/未知处理。
function Test-AdbDeviceOnline {
    param([string]$Serial = $script:Serial, [int]$TimeoutMs = 10000)
    $effective = Resolve-AdbProbeSerial -Serial $Serial
    $r = Invoke-Adb -AdbArgs @('devices') -TimeoutMs $TimeoutMs
    return (Get-AdbDeviceOnlineState -ProbeResult $r -Serial $effective)
}

# 清理决策（纯函数）：在线 → execute（执行设备收尾）；离线/未知 → manual_required（留痕 + 手工收尾指令，不静默跳过）。
function Get-CleanupDeviceDecision {
    param([bool]$Online)
    if ($Online) { return 'execute' }
    return 'manual_required'
}

# 离线时保留的可执行手工收尾指令（由 runner 在窗口外补做；只清本脚本端口/dev 包/测试产物）。
function Get-ManualCleanupCommands {
    param(
        [string]$Serial = '',
        [int]$Port = 18766,
        [string]$PackageName = 'cn.xdownload.mobile.dev',
        [string]$RealPackage = 'cn.xdownload.mobile'
    )
    $s = $Serial
    if ([string]::IsNullOrWhiteSpace($s)) { $s = '[SERIAL]' } else { $s = $s.Trim() }
    return @(
        ("adb -s {0} reverse --remove tcp:{1}" -f $s, $Port),
        ("adb -s {0} shell am force-stop {1}" -f $s, $PackageName),
        ("adb -s {0} shell input keyevent KEYCODE_HOME" -f $s),
        ("adb -s {0} shell pm clear {1}" -f $s, $PackageName),
        ("adb -s {0} uninstall {1}" -f $s, $PackageName),
        ("adb -s {0} shell pm list packages {1}" -f $s, $PackageName),
        ("adb -s {0} shell pm list packages" -f $s),
        ("adb -s {0} shell content query --uri content://media/external/downloads --projection _id:_display_name:relative_path:_size:_data:is_pending" -f $s),
        ("adb -s {0} shell rm -f /sdcard/xd-perm.xml /sdcard/xd-p1-ui.xml" -f $s),
        ("adb -s {0} shell pm path {1}" -f $s, $RealPackage)
    )
}

function Get-OutputSummary {
    param([string]$Text, [int]$MaxLength = 200)
    if ($null -eq $Text) { return '' }
    $oneLine = (($Text -replace '[\r\n]+', ' ').Trim())
    if ($oneLine.Length -gt $MaxLength) { return ($oneLine.Substring(0, $MaxLength) + '...') }
    return $oneLine
}

function Quote-Arg {
    param([string]$Value)
    if ($Value -match '\s') { return '"' + $Value + '"' }
    return $Value
}

# Android /system/bin/sh 安全引用（纯函数）：单引号串内空格、括号、反斜杠、中文均按字面处理；
# 路径内单引号按 POSIX sh 规则写成 '\''（闭合-转义-重开），返回值可直接拼进 adb shell 远程命令串。
function Quote-RemoteShellPath {
    param([string]$Path)
    if ($null -eq $Path) { $Path = '' }
    return ("'" + $Path.Replace("'", "'\''") + "'")
}

# adb shell 会把参数拼成一条命令交给设备 sh；含 & ? 括号等的值必须整体单引号包裹（内部单引号转义为 '\''）。
# 自 cha-pre-review-test.ps1 合并的已验证 helper（与 Quote-RemoteShellPath 同规则，供 URL/extras 等通用参数使用）。
function Quote-DeviceShellArg {
    param([string]$Value)
    if ($null -eq $Value) { $Value = '' }
    return ("'" + $Value.Replace("'", "'\''") + "'")
}

# ===================== hostops 新增纯函数（-SelfTest 直接调用，无需 adb） =====================

# 生成 am start 的 harness extras；TargetRef 为空时不传 xdP1Target，保持既有默认行为。
function Get-HarnessStartArgs {
    param([string]$DeviceUrl, [string]$TargetRef = '')
    $extras = @('--es', 'xdP1Url', (Quote-DeviceShellArg -Value $DeviceUrl))
    if (-not [string]::IsNullOrWhiteSpace($TargetRef)) {
        $extras += @('--es', 'xdP1Target', (Quote-DeviceShellArg -Value $TargetRef.Trim()))
    }
    return @($extras)
}

# 默认夹具参数（6 MiB / seed=7）对应的主机预期内容哈希要求；其它参数返回空串（仍由主机现算）。
function Get-ExpectedContentSha256Requirement {
    param([int]$SizeBytes, [int]$SeedValue = 7)
    if (($SizeBytes -eq 6291456) -and ($SeedValue -eq 7)) { return $DefaultExpectedContentSha256 }
    return ''
}

function Get-RecordField {
    param($Record, [string]$Name)
    if ($null -eq $Record) { return '' }
    $p = $Record.PSObject.Properties[$Name]
    if ($null -eq $p -or $null -eq $p.Value) { return '' }
    return [string]$p.Value
}

# 解析 `adb shell content query` 的 `Row: N key=value, key=value` 输出；缺失列补空串，便于判据区分 unknown。
function ConvertFrom-MediaStoreRows {
    param([string]$Text)
    $rows = @()
    if ([string]::IsNullOrWhiteSpace($Text)) { return @() }
    foreach ($line in ($Text -split "`r?`n")) {
        $m = [regex]::Match($line, '^\s*Row:\s*(\d+)\s+(.*?)\s*$')
        if (-not $m.Success) { continue }
        $fields = [ordered]@{ Row = [int]$m.Groups[1].Value }
        foreach ($kv in [regex]::Matches($m.Groups[2].Value, '(?:^|,\s*)([A-Za-z_][A-Za-z0-9_]*)=([^,]*)')) {
            $fields[[string]$kv.Groups[1].Value] = ([string]$kv.Groups[2].Value).Trim()
        }
        # 该 ROM 的 Downloads 集合列名是 _size（窗口 cha-hostops-20261220-1149 实证：size 报 Invalid column）。
        # 解析时同时接受 `_size=` 与旧式 `size=`，统一映射到规范字段 size 并保留 _size 别名。
        $hasSize = $fields.Contains('size')
        $hasUnderscoreSize = $fields.Contains('_size')
        if ($hasUnderscoreSize -and ((-not $hasSize) -or ([string]$fields['size']).Trim() -eq '')) {
            $fields['size'] = [string]$fields['_size']
        }
        if ($hasSize -and ((-not $hasUnderscoreSize) -or ([string]$fields['_size']).Trim() -eq '')) {
            $fields['_size'] = [string]$fields['size']
        }
        foreach ($k in @('_id', '_display_name', 'relative_path', 'size', '_size', '_data', 'is_pending')) {
            if (-not $fields.Contains($k)) { $fields[$k] = '' }
        }
        $rows += [pscustomobject]$fields
    }
    return @($rows)
}

# 实际列名映射：优先规范 size，缺失时回退 _size（兼容两代输出）。
function Get-MediaStoreRowSize {
    param($Row)
    $v = (Get-RecordField $Row 'size').Trim()
    if ($v -eq '') { $v = (Get-RecordField $Row '_size').Trim() }
    return $v
}

# MediaStore Downloads 查询投影（单一生成点）：列名固定为 _size，避免任何调用点再写裸 size。
function Get-MediaStoreDownloadsProjection {
    param([switch]$WithoutPending)
    $columns = @('_id', '_display_name', 'relative_path', '_size', '_data')
    if (-not $WithoutPending) { $columns += 'is_pending' }
    return ($columns -join ':')
}

# 投影合法性（纯函数）：裸 size 列判为非法；带 _display_name 的 Downloads 投影须带 _size；带 is_pending 须带 _id。
function Test-MediaStoreProjectionValid {
    param([string]$Projection)
    if ([string]::IsNullOrWhiteSpace($Projection)) { return $false }
    $cols = @($Projection.Split(':') | ForEach-Object { $_.Trim() })
    if ($cols -contains 'size') { return $false }
    if (($cols -contains '_display_name') -and (-not ($cols -contains '_size'))) { return $false }
    if (($cols -contains 'is_pending') -and (-not ($cols -contains '_id'))) { return $false }
    return $true
}

# 明确分步投影决策（纯函数）：主投影成功即止；主投影报错才用不含 is_pending 的回退投影，并保留失败态。
function Get-MediaStoreProjectionDecision {
    param([bool]$PrimaryQueryOk, [bool]$FallbackQueryOk = $false)
    if ($PrimaryQueryOk) {
        return [pscustomobject]@{ UseFallback = $false; ProjectionStep = 'primary'; QueryOk = $true }
    }
    if ($FallbackQueryOk) {
        return [pscustomobject]@{ UseFallback = $true; ProjectionStep = 'fallback_without_is_pending'; QueryOk = $true }
    }
    return [pscustomobject]@{ UseFallback = $true; ProjectionStep = 'fallback_without_is_pending_failed'; QueryOk = $false }
}

# content query 失败判定（纯函数）：设备在本 ROM 上 provider 报错仍可能 exit=0（实证 post-abort §7），
# 因此必须同时检查输出文本中的 provider/列错误，不只检查退出码。
function Get-MediaStoreQueryFailureReason {
    param([string]$Text, [int]$ExitCode, [string]$Projection = '')
    $suffix = ''
    if (-not [string]::IsNullOrWhiteSpace($Projection)) { $suffix = (" projection=" + $Projection) }
    if ($ExitCode -ne 0) { return ("query_exit=" + $ExitCode + $suffix) }
    if ([string]::IsNullOrWhiteSpace($Text)) { return '' }
    if ($Text -match '(?im)^\s*(?:java\.lang\.)?([A-Za-z0-9_$.]*Exception):\s*([^\r\n]+)') {
        return ("provider_error=" + $Matches[1] + ": " + $Matches[2].Trim() + $suffix)
    }
    if ($Text -match '(?im)^\s*(Error while accessing provider[^\r\n]*)') {
        return ("provider_error=" + $Matches[1].Trim() + $suffix)
    }
    if ($Text -match '(?i)(Invalid column[^\r\n]*)') {
        return ("provider_error=" + $Matches[1].Trim() + $suffix)
    }
    return ''
}

function Resolve-PublicDownloadCandidates {
    param(
        [string]$DataPath = '',
        [string]$PublicDirName = 'p1-chain.bin',
        [string]$RelDir = 'Download/XDownload'
    )
    $all = @()
    if (-not [string]::IsNullOrWhiteSpace($DataPath)) {
        $all += (($DataPath.Trim()) -replace '\\', '/')
    }
    $trimRel = $RelDir.Trim('/')
    $all += ("/sdcard/{0}/{1}" -f $trimRel, $PublicDirName)
    $all += ("/storage/emulated/0/{0}/{1}" -f $trimRel, $PublicDirName)
    return @($all | Where-Object { $_ -ne '' } | Select-Object -Unique)
}

# _data 必须确实落在共享存储的 Download/XDownload/<PublicDirName>，避免把任意路径当公共文件证据。
function Test-PublicDataPath {
    param(
        [string]$DataPath,
        [string]$PublicDirName = 'p1-chain.bin',
        [string]$RelDir = 'Download/XDownload'
    )
    if ([string]::IsNullOrWhiteSpace($DataPath)) { return $false }
    $p = ($DataPath.Trim()) -replace '\\', '/'
    $rel = [regex]::Escape($RelDir.Trim('/'))
    $name = [regex]::Escape($PublicDirName.Trim('/'))
    return [bool]($p -match ('(?i)/' + $rel + '/' + $name + '$'))
}

# 同名变体匹配（R6b）：原始名 p1-chain.bin 或系统自动改名 p1-chain (N).bin（扩展名前加 " (N)"）。
function Get-SameNameVariantRegex {
    param([string]$PublicDirName = 'p1-chain.bin')
    $name = $PublicDirName.Trim()
    $dot = $name.LastIndexOf('.')
    if ($dot -gt 0) {
        $stem = $name.Substring(0, $dot)
        $ext = $name.Substring($dot)
    } else {
        $stem = $name
        $ext = ''
    }
    return ('^' + [regex]::Escape($stem) + '( \(\d+\))?' + [regex]::Escape($ext) + '$')
}

function Test-SameNameVariant {
    param([string]$Name, [string]$PublicDirName = 'p1-chain.bin')
    if ([string]::IsNullOrWhiteSpace($Name)) { return $false }
    return [regex]::IsMatch($Name.Trim(), (Get-SameNameVariantRegex -PublicDirName $PublicDirName))
}

function Select-PublicMediaRows {
    param($Rows, [string]$PublicDirName = 'p1-chain.bin', [string]$RelDir = 'Download/XDownload', [switch]$IncludeSameNameVariants)
    $targetRel = $RelDir.Trim('/')
    return @($Rows | Where-Object {
            $name = (Get-RecordField $_ '_display_name')
            $rel = ((Get-RecordField $_ 'relative_path') -replace '\\', '/').Trim('/')
            $nameOk = ($name -eq $PublicDirName)
            if ($IncludeSameNameVariants) { $nameOk = Test-SameNameVariant -Name $name -PublicDirName $PublicDirName }
            ($nameOk -and ($rel -eq $targetRel))
        })
}

# R6b 清理/证据用：_data 必须位于共享 Download/XDownload/<原始名或同名变体>。
function Test-PublicSameNameDataPath {
    param(
        [string]$DataPath = '',
        [string]$PublicDirName = 'p1-chain.bin',
        [string]$RelDir = 'Download/XDownload'
    )
    if ([string]::IsNullOrWhiteSpace($DataPath)) { return $false }
    $p = ($DataPath.Trim()) -replace '\\', '/'
    $rel = [regex]::Escape($RelDir.Trim('/'))
    $m = [regex]::Match($p, '(?i)/' + $rel + '/([^/]+)$')
    if (-not $m.Success) { return $false }
    return (Test-SameNameVariant -Name $m.Groups[1].Value -PublicDirName $PublicDirName)
}

# R6b 清理计划（纯函数）：两条（或更多）同名行各自的 _id 与 _data 路径；只收合法公共目录内的同名变体。
function Get-PublicCleanupPlan {
    param($Rows, [string]$PublicDirName = 'p1-chain.bin', [string]$RelDir = 'Download/XDownload')
    $ids = @()
    $paths = @()
    $names = @()
    foreach ($row in @($Rows)) {
        $id = (Get-RecordField $row '_id').Trim()
        if ($id -match '^\d+$') { $ids += $id }
        $name = (Get-RecordField $row '_display_name').Trim()
        if ($name -ne '') { $names += $name }
        $dp = Get-RecordField $row '_data'
        if (Test-PublicSameNameDataPath -DataPath $dp -PublicDirName $PublicDirName -RelDir $RelDir) { $paths += $dp }
    }
    return [pscustomobject]@{
        Ids   = @($ids | Select-Object -Unique)
        Paths = @($paths | Select-Object -Unique)
        Names = @($names | Select-Object -Unique)
    }
}

function Get-PublicMediaPendingState {
    param($Row)
    $v = (Get-RecordField $Row 'is_pending').Trim().ToLowerInvariant()
    if (($v -eq '0') -or ($v -eq 'false')) { return '0' }
    if (($v -eq '1') -or ($v -eq 'true')) { return '1' }
    if ($v -eq '') { return 'unknown' }
    return $v
}

# H1: 私有目标落点只认直系 files/downloads/<PublicDirName>，不接受 .host-stage 或任意子树叶子名。
function Test-PrivateTargetDirectPath {
    param([string]$Path, [string]$PublicDirName = 'p1-chain.bin')
    if ([string]::IsNullOrWhiteSpace($Path)) { return $false }
    $p = ($Path.Trim() -replace '\\', '/')
    while ($p.StartsWith('./')) { $p = $p.Substring(2) }
    $expected = 'files/downloads/' + $PublicDirName.Trim('/')
    return ($p -ceq $expected)
}

function Test-PrivateTargetProbeResult {
    param([string]$Text, [int]$ExitCode, [string]$PublicDirName = 'p1-chain.bin')
    if ($ExitCode -ne 0) { return $false }
    if ($null -eq $Text) { return $false }
    return (($Text -replace "`r", '').Trim() -eq 'yes')
}

# M1: 公共目标三证齐全（query 成功 + 行存在 + is_pending=0 + 文件存在 + 设备 SHA == 主机预期）；任一缺失即失败。
function Get-PublicTargetCriteriaResult {
    param(
        [int]$QueryExitCode,
        [int]$RowCount,
        [string]$PendingState,
        [string]$PendingConfirmedBy = '',
        [string]$FileSha256 = '',
        [string]$FileShaMethod = '',
        [string]$ExpectedSha256 = '',
        [string]$VisiblePath = '',
        [string]$SizeField = '',
        [int]$ExpectedSize = 0,
        [bool]$PrivatePresent = $false
    )
    $crit = @()
    if ($QueryExitCode -ne 0) { $crit += ("public_media_query_failed_exit=" + $QueryExitCode) }
    if ($RowCount -le 0) {
        $crit += 'public_media_row_missing'
    } else {
        if ($PendingState -eq '1') { $crit += 'public_media_is_pending_1' }
        elseif ($PendingState -ne '0') { $crit += 'public_is_pending_unverified' }
        if (($PendingState -eq '0') -and ($PendingConfirmedBy -ne '') -and ($PendingConfirmedBy -ne 'content_query') -and ($PendingConfirmedBy -ne 'pending_query')) {
            $crit += 'public_is_pending_unverified'
        }
    }
    if (($RowCount -gt 0) -and ($SizeField -ne '') -and ($ExpectedSize -gt 0) -and ($SizeField -ne ([string]$ExpectedSize))) {
        $crit += ("public_media_size_mismatch=" + $SizeField)
    }
    if ([string]::IsNullOrWhiteSpace($VisiblePath)) {
        $crit += 'public_file_not_found'
    } else {
        if ([string]::IsNullOrWhiteSpace($FileSha256)) {
            if ($FileShaMethod -ne '') { $crit += ("public_file_sha256_unreadable_method=" + $FileShaMethod) }
            else { $crit += 'public_file_sha256_unreadable' }
        } elseif ($FileSha256 -ne $ExpectedSha256) {
            $crit += 'public_file_sha256_mismatch'
        }
    }
    if ($PrivatePresent) { $crit += 'private_dir_contains_public_file' }
    # is_pending 未知（列不支持/回退投影不含该列）→ 明确记 UNVERIFIED，并且按 M1 仍判失败，不做静默 PASS。
    $pendingVerification = 'UNKNOWN'
    if ($RowCount -gt 0) {
        if (($PendingState -eq '0') -or ($PendingState -eq '1')) { $pendingVerification = 'CONFIRMED' }
        else { $pendingVerification = 'UNVERIFIED' }
    }
    return [pscustomobject]@{
        Pass                = ($crit.Count -eq 0)
        Status              = $(if ($crit.Count -eq 0) { 'PASS' } else { 'FAIL' })
        Criteria            = @($crit)
        PendingVerification = $pendingVerification
    }
}

# M2: 公共发布异步完成判据与轮询节奏（纯函数）。
function Get-PublicPublishObservationStatus {
    param(
        [bool]$RowFound,
        [string]$PendingState,
        [string]$FileSha256 = '',
        [string]$ExpectedSha256 = '',
        [bool]$FileVisible = $true
    )
    if (-not $RowFound) { return [pscustomobject]@{ Complete = $false; Reason = 'public_media_row_missing' } }
    if ($PendingState -eq '1') { return [pscustomobject]@{ Complete = $false; Reason = 'public_media_is_pending_1' } }
    if ($PendingState -ne '0') { return [pscustomobject]@{ Complete = $false; Reason = 'public_is_pending_unverified' } }
    if (-not $FileVisible) { return [pscustomobject]@{ Complete = $false; Reason = 'public_file_not_found' } }
    if ([string]::IsNullOrWhiteSpace($FileSha256)) { return [pscustomobject]@{ Complete = $false; Reason = 'public_file_sha256_unreadable' } }
    if ($FileSha256 -ne $ExpectedSha256) { return [pscustomobject]@{ Complete = $false; Reason = 'public_file_sha256_mismatch' } }
    return [pscustomobject]@{ Complete = $true; Reason = 'ready' }
}

function Get-PublicPollAttemptDecision {
    param([int]$ElapsedMs, [int]$IntervalMs = 500, [int]$TimeoutMs = 15000, [bool]$Complete = $false)
    if ($Complete) { return [pscustomobject]@{ Done = $true; TimedOut = $false; WaitMs = 0 } }
    if ($ElapsedMs -ge $TimeoutMs) { return [pscustomobject]@{ Done = $true; TimedOut = $true; WaitMs = 0 } }
    $wait = [Math]::Min($IntervalMs, ($TimeoutMs - $ElapsedMs))
    if ($wait -lt 0) { $wait = 0 }
    return [pscustomobject]@{ Done = $false; TimedOut = $false; WaitMs = [int]$wait }
}

# M3: 失败归因只看 Stage；fixture/预检类异常必须 ABORT（exit 2），只有 run 阶段才 FAIL（exit 1）。
function Get-FailureOutcome {
    param([string]$Stage)
    if ($Stage -eq 'run') { return [pscustomobject]@{ Result = 'FAIL'; ExitCode = 1 } }
    return [pscustomobject]@{ Result = 'ABORT'; ExitCode = 2 }
}

function Get-FixturePreflightAbortReason {
    param([bool]$PortBusy, [bool]$HealthOk, [bool]$ProcessExited = $false)
    if ($PortBusy) { return 'port_in_use' }
    if ($ProcessExited) { return 'fixture_process_exited' }
    if (-not $HealthOk) { return 'fixture_server_not_ready' }
    return ''
}

# M4: reverse 预检；已有同端口映射时禁止添加/覆盖，避免删除其他会话的映射。
function Test-ReversePortPresent {
    param([string]$ListText, [int]$Port)
    if ([string]::IsNullOrWhiteSpace($ListText)) { return $false }
    foreach ($line in ($ListText -split "`r?`n")) {
        foreach ($m in [regex]::Matches($line, '(?i)\btcp:(\d+)\b')) {
            if ([int]$m.Groups[1].Value -eq $Port) { return $true }
        }
    }
    return $false
}

function Get-ReverseAddPrecheck {
    param([string]$ListText, [int]$Port, [int]$ListExitCode = 0)
    if ($ListExitCode -ne 0) { return [pscustomobject]@{ Allowed = $false; Reason = ("reverse_list_failed_exit=" + $ListExitCode) } }
    if (Test-ReversePortPresent -ListText $ListText -Port $Port) { return [pscustomobject]@{ Allowed = $false; Reason = ("reverse_port_in_use:tcp:" + $Port) } }
    return [pscustomobject]@{ Allowed = $true; Reason = 'ok' }
}

# M5: 通知权限/通知结论与 hostops 主链分离；优先用 dumpsys package 与通知 blocked 计数判定有效授权。
function Get-NotificationAggregatedCounters {
    param([string]$DumpText, [string]$PackageName)
    $info = [pscustomobject]@{ Found = $false; PostedByApp = 0; Blocked = 0 }
    if ([string]::IsNullOrWhiteSpace($DumpText) -or [string]::IsNullOrWhiteSpace($PackageName)) { return $info }
    $pattern = "(?ms)AggregatedStats\{\s*key='" + [regex]::Escape($PackageName) + "'\s*,(.*?)\}"
    $m = [regex]::Match($DumpText, $pattern)
    if (-not $m.Success) { return $info }
    $block = $m.Groups[1].Value
    $posted = 0
    $blocked = 0
    $gotPosted = $false
    $gotBlocked = $false
    $mp = [regex]::Match($block, 'numPostedByApp\s*=\s*(\d+)')
    if ($mp.Success) { $posted = [int]$mp.Groups[1].Value; $gotPosted = $true }
    $mb = [regex]::Match($block, 'numBlocked\s*=\s*(\d+)')
    if ($mb.Success) { $blocked = [int]$mb.Groups[1].Value; $gotBlocked = $true }
    if ($gotPosted -or $gotBlocked) {
        return [pscustomobject]@{ Found = $true; PostedByApp = $posted; Blocked = $blocked }
    }
    return $info
}

function Get-NotificationPermissionAssessment {
    param(
        [int]$Sdk,
        [string]$PackageDumpText,
        [string]$NotificationDumpText,
        [string]$PermissionDialogOutcome,
        [string]$PackageName
    )
    $pkgState = 'unknown'
    if (-not [string]::IsNullOrWhiteSpace($PackageDumpText)) {
        $m = [regex]::Match($PackageDumpText, 'POST_NOTIFICATIONS:\s*granted=(true|false)')
        if ($m.Success) { $pkgState = $m.Groups[1].Value.ToLowerInvariant() }
    }
    $stats = Get-NotificationAggregatedCounters -DumpText $NotificationDumpText -PackageName $PackageName
    $dialogAllowed = ($PermissionDialogOutcome -eq 'allowed')
    $blockedEvidence = [bool]($stats.Found -and ($stats.Blocked -gt 0) -and ($stats.PostedByApp -eq 0))
    $effective = $false
    if ($dialogAllowed) { $effective = $true }
    elseif ($blockedEvidence) { $effective = $false }
    elseif ($pkgState -eq 'false') { $effective = $false }
    elseif ($pkgState -eq 'true') { $effective = $true }
    elseif ($Sdk -lt 33) { $effective = $true }
    else { $effective = $false }
    return [pscustomobject]@{
        EffectiveGranted = $effective
        PackageGranted   = $pkgState
        StatsFound       = $stats.Found
        BlockedCount     = $stats.Blocked
        PostedByApp      = $stats.PostedByApp
        BlockedEvidence  = $blockedEvidence
        DialogAllowed    = $dialogAllowed
    }
}

function Get-CompletionNotificationStatus {
    param([bool]$Found, [bool]$PermissionGranted)
    if ($Found) { return [pscustomobject]@{ Status = 'PASS'; IsFailure = $false; Reason = 'completion_notification_found' } }
    if (-not $PermissionGranted) { return [pscustomobject]@{ Status = 'UNVERIFIED(permission)'; IsFailure = $false; Reason = 'notification_permission_not_granted' } }
    return [pscustomobject]@{ Status = 'FAIL'; IsFailure = $true; Reason = 'completion_notification_not_found' }
}

# 只在当前活动 Notification List 的 NotificationRecord 块中观察 dev 包通知；排除 AppSettings 的 channel 定义。
# 关键字：简中「下载中」或英文「Downloading」（静态文案「下载引擎运行中」/「下载完成」/「Download engine running」均不含）。
function Get-ProgressNotificationObservation {
    param([string]$DumpText, [string]$PackageName)
    $obs = [pscustomobject]@{ DevRecordCount = 0; HasKeyword = $false; Hit = $false; RecordId = ''; Text = ''; Title = '' }
    if ([string]::IsNullOrWhiteSpace($DumpText)) { return $obs }
    $section = [regex]::Match($DumpText, '(?ms)^[ \t]*Notification List:[ \t]*\r?\n(.*?)(?=^[ \t]*(?:Lights List:|Snoozed notifications:|Ranking Config:|Notification Preferences:|PackagePreferences:)|\z)')
    if (-not $section.Success) { return $obs }
    $blocks = [regex]::Split($section.Groups[1].Value, '(?m)(?=^[ \t]*NotificationRecord\()')
    $pkgPattern = '(?m)^[ \t]*NotificationRecord\([^\r\n]*\bpkg=' + [regex]::Escape($PackageName) + '\b'
    foreach ($block in $blocks) {
        if ($block -notmatch $pkgPattern) { continue }
        $obs.DevRecordCount++
        $blockHit = $block.Contains('下载中') -or $block.Contains('Downloading')
        if ($blockHit) {
            $obs.HasKeyword = $true
            if ($obs.RecordId -eq '' -and $obs.Text -eq '') {
                $idm = [regex]::Match($block, 'NotificationRecord\([^\r\n]*?\bid=(\d+)')
                if ($idm.Success) { $obs.RecordId = $idm.Groups[1].Value }
                $tm = [regex]::Match($block, '(?m)^\s*android\.text=String \((.*)\)\s*$')
                if ($tm.Success) { $obs.Text = $tm.Groups[1].Value.Trim() }
                $tt = [regex]::Match($block, '(?m)^\s*android\.title=String \((.*)\)\s*$')
                if ($tt.Success) { $obs.Title = $tt.Groups[1].Value.Trim() }
            }
        }
    }
    $obs.Hit = [bool](($obs.DevRecordCount -gt 0) -and $obs.HasKeyword)
    return $obs
}

function Test-ProgressNotificationPresent {
    param([string]$DumpText, [string]$PackageName)
    $obs = Get-ProgressNotificationObservation -DumpText $DumpText -PackageName $PackageName
    return [bool]$obs.Hit
}

# 取 p1-chain.log 最后一条时间戳状态行的 state 列（第 4 列）；空文本/无匹配返回空串。
# 用于只在「最后状态 = downloading」时抓进度通知，避免日志里历史 downloading 行在 paused/connecting 阶段误导抓取。
function Get-LastChainTaskState {
    param([string]$Text)
    if ([string]::IsNullOrWhiteSpace($Text)) { return '' }
    $last = ''
    foreach ($raw in ($Text -split "`r?`n")) {
        $m = [regex]::Match($raw, '^\s*\d+\s+\S+\s+\S+\s+(\S+)\s+')
        if ($m.Success) { $last = $m.Groups[1].Value }
    }
    return $last
}

# 可选进度通知抓取的重试决策（纯函数）：命中即停；达到上限或已离开 downloading 即停；否则在 downloading 内继续重试。
function Get-ProgressCaptureDecision {
    param([bool]$Hit, [int]$Attempt = 1, [int]$MaxAttempts = 12, [bool]$StillDownloading = $true)
    if ($Hit) { return [pscustomobject]@{ Status = 'hit'; Continue = $false; Reason = 'progress_notification_found' } }
    if ($Attempt -ge $MaxAttempts) { return [pscustomobject]@{ Status = 'miss'; Continue = $false; Reason = 'attempt_limit' } }
    if (-not $StillDownloading) { return [pscustomobject]@{ Status = 'miss'; Continue = $false; Reason = 'download_phase_ended' } }
    return [pscustomobject]@{ Status = 'miss'; Continue = $true; Reason = 'retry_within_downloading' }
}

# 链日志行数（非空行）；R6b 第二次运行前清日志失败时，用它按首轮行数取第二段。
function Get-ChainLogLineCount {
    param([string]$Text)
    if ([string]::IsNullOrWhiteSpace($Text)) { return 0 }
    $n = 0
    foreach ($raw in ($Text -split "`r?`n")) { if ($raw.Trim() -ne '') { $n++ } }
    return $n
}

# 取日志跳过前 SkipLineCount 个非空行后的尾部（纯函数；P1ChainHarness 以 append 写文件）。
function Select-ChainLogTailLines {
    param([string]$Text, [int]$SkipLineCount = 0)
    if ([string]::IsNullOrWhiteSpace($Text)) { return '' }
    $lines = @()
    $seen = 0
    foreach ($raw in ($Text -split "`r?`n")) {
        if ($raw.Trim() -eq '') { continue }
        $seen++
        if ($seen -gt $SkipLineCount) { $lines += $raw }
    }
    return ($lines -join "`n")
}

# R6b 第二次运行的链日志取段（纯函数）：日志已清则整段为第二段；未清（append）则按首轮行数取尾部。
function Select-ChainLogRunSegment {
    param([string]$Text, [int]$FirstLineCount = 0, [bool]$Reset = $true)
    if ([string]::IsNullOrWhiteSpace($Text)) { return '' }
    if ($Reset) { return $Text }
    return (Select-ChainLogTailLines -Text $Text -SkipLineCount $FirstLineCount)
}

# R6a: downloading 期间 pending 可见性观测（纯函数）。QueryOk=false 明确记 query_failed，不静默 PASS。
function Get-PendingVisibilityObservation {
    param(
        [bool]$QueryOk,
        [int]$QueryExitCode = 0,
        [string]$FailureDetail = '',
        $Rows = @(),
        [string]$Projection = '',
        [int]$LsExitCode = 0,
        [string]$LsText = '',
        [string]$PublicDirName = 'p1-chain.bin',
        [string]$RelDir = 'Download/XDownload',
        [string]$ObservedAt = ''
    )
    $rowList = @($Rows)
    $matched = @(Select-PublicMediaRows -Rows $rowList -PublicDirName $PublicDirName -RelDir $RelDir -IncludeSameNameVariants)
    $pendingSeen = $false
    $matchedNames = @()
    $matchedSizes = @()
    foreach ($r in $matched) {
        if ((Get-PublicMediaPendingState -Row $r) -eq '1') { $pendingSeen = $true }
        $matchedNames += (Get-RecordField $r '_display_name')
        $matchedSizes += (Get-MediaStoreRowSize $r)
    }
    $visible = $false
    if (($LsExitCode -eq 0) -and (-not [string]::IsNullOrWhiteSpace($LsText))) {
        $variantBody = (Get-SameNameVariantRegex -PublicDirName $PublicDirName).TrimStart('^').TrimEnd('$')
        foreach ($ln in ($LsText -split "`r?`n")) {
            if ([regex]::IsMatch($ln, $variantBody)) { $visible = $true; break }
        }
    }
    $status = 'no_p1_chain_row'
    if (-not $QueryOk) { $status = 'query_failed' }
    elseif ($matched.Count -gt 0) { $status = 'p1_chain_row_visible' }
    return [pscustomobject]@{
        observedAt    = $ObservedAt
        queryOk       = [bool]$QueryOk
        queryExitCode = $QueryExitCode
        failureDetail = $FailureDetail
        projection    = $Projection
        rows          = $rowList.Count
        p1ChainRows   = $matched.Count
        pendingSeen   = $pendingSeen
        visible       = $visible
        lsExitCode    = $LsExitCode
        names         = @($matchedNames)
        sizes         = @($matchedSizes)
        status        = $status
    }
}

# R6b 单行判据（纯函数）：is_pending=0、size 等于预期、sha256 等于预期、路径可见。
function Get-SameNameRowCriteria {
    param(
        $Row,
        [string]$Role,
        [string]$ExpectedSha256 = '',
        [int]$ExpectedSize = 0
    )
    $crit = @()
    $pending = (Get-RecordField $Row 'is_pending')
    if ($pending -ne '0') { $crit += ("same_name_" + $Role + "_is_pending_" + $pending) }
    if ($ExpectedSize -gt 0) {
        $size = (Get-RecordField $Row 'size')
        if ($size -eq '') { $crit += ("same_name_" + $Role + "_size_missing") }
        elseif ($size -ne ([string]$ExpectedSize)) { $crit += ("same_name_" + $Role + "_size_mismatch=" + $size) }
    }
    $sha = (Get-RecordField $Row 'sha256')
    if ([string]::IsNullOrWhiteSpace($sha)) { $crit += ("same_name_" + $Role + "_sha256_missing") }
    elseif ($sha -ne $ExpectedSha256) { $crit += ("same_name_" + $Role + "_sha256_mismatch") }
    $path = (Get-RecordField $Row 'path')
    if ([string]::IsNullOrWhiteSpace($path)) { $crit += ("same_name_" + $Role + "_path_missing") }
    return @($crit)
}

# R6b 判据汇总（纯函数）：首次公共行为 1，第二次后应为 2（原文件 + 同名改名文件），两条都完整。
function Get-SameNameRowsAssessment {
    param(
        [bool]$QueryOk = $true,
        [string]$QueryFailureDetail = '',
        [int]$RowsBefore = 0,
        [int]$RowsAfter = 0,
        [bool]$SecondPass = $false,
        $Rows = @(),
        [string]$ExpectedSha256 = '',
        [int]$ExpectedSize = 0,
        [string]$PublicDirName = 'p1-chain.bin'
    )
    $crit = @()
    if (-not $QueryOk) { $crit += ("same_name_query_failed:" + $QueryFailureDetail) }
    if ($RowsBefore -ne 1) { $crit += ("same_name_rows_before_not_1=" + $RowsBefore) }
    if (-not $SecondPass) { $crit += 'same_name_second_run_not_pass' }
    if ($RowsAfter -ne 2) { $crit += ("same_name_rows_after_not_2=" + $RowsAfter) }
    $rowList = @($Rows)
    $names = @()
    foreach ($r in $rowList) { $names += (Get-RecordField $r 'display_name') }
    $orig = @($rowList | Where-Object { (Get-RecordField $_ 'display_name') -eq $PublicDirName } | Select-Object -First 1)
    $ren = @($rowList | Where-Object {
            $n = (Get-RecordField $_ 'display_name')
            ($n -ne $PublicDirName) -and (Test-SameNameVariant -Name $n -PublicDirName $PublicDirName)
        } | Select-Object -First 1)
    $originalName = ''
    $renamedName = ''
    if ($orig.Count -eq 0) { $crit += 'same_name_original_row_missing' }
    else {
        $originalName = (Get-RecordField $orig[0] 'display_name')
        $crit += @(Get-SameNameRowCriteria -Row $orig[0] -Role 'original' -ExpectedSha256 $ExpectedSha256 -ExpectedSize $ExpectedSize)
    }
    if ($ren.Count -eq 0) { $crit += 'same_name_renamed_row_missing' }
    else {
        $renamedName = (Get-RecordField $ren[0] 'display_name')
        $crit += @(Get-SameNameRowCriteria -Row $ren[0] -Role 'renamed' -ExpectedSha256 $ExpectedSha256 -ExpectedSize $ExpectedSize)
    }
    return [pscustomobject]@{
        Pass         = ($crit.Count -eq 0)
        Status       = $(if ($crit.Count -eq 0) { 'PASS' } else { 'FAIL' })
        Criteria     = @($crit)
        Names        = @($names)
        OriginalName = $originalName
        RenamedName  = $renamedName
    }
}

# 从 `pm list packages` 输出过滤出包名含 xdownload 的条目（清理核对只读列表，不操作真实包）。
function Get-XDownloadPackagesFromList {
    param([string]$Text)
    $pkgs = @()
    if ([string]::IsNullOrWhiteSpace($Text)) { return @() }
    foreach ($line in ($Text -split "`r?`n")) {
        $m = [regex]::Match($line, '^\s*package:(\S+)\s*$')
        if ($m.Success -and ($m.Groups[1].Value -match 'xdownload')) { $pkgs += [string]$m.Groups[1].Value }
    }
    return @($pkgs | Select-Object -Unique)
}

# pm path 输出形如 package:/data/app/.../base.apk：package: 后是 APK 路径，不是包名。
# 因此按行首 package: 后接非空白路径判定可见（旧写法拼接包名会永不匹配）。
function Wait-PackageVisible {
    param(
        [int]$TimeoutMs = 15000,
        [int]$IntervalMs = 500
    )
    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    $attempt = 0
    while ($true) {
        $attempt++
        $r = Invoke-Adb @('shell', 'pm', 'path', $Package) -TimeoutMs 10000
        $visible = ($r.ExitCode -eq 0 -and $r.Text -match '(?m)^package:\S+')
        $elapsed = [int]$sw.ElapsedMilliseconds
        $outSummary = Get-OutputSummary -Text $r.Text -MaxLength 200
        if ($visible) {
            $sw.Stop()
            Write-RunLog ("PACKAGE_VISIBLE attempt={0} ms={1} visible=true package={2} exit={3} output={4}" -f $attempt, $elapsed, $Package, $r.ExitCode, $outSummary)
            Write-Preflight ("package_visible attempt={0} ms={1} visible=true exit={2} output={3}" -f $attempt, $elapsed, $r.ExitCode, $outSummary)
            return [pscustomobject]@{ Visible = $true; Attempt = $attempt; ElapsedMs = $elapsed; Result = $r; OutputSummary = $outSummary }
        }
        if ($elapsed -ge $TimeoutMs) {
            $sw.Stop()
            Write-RunLog ("PACKAGE_VISIBLE attempt={0} ms={1} visible=false package={2} exit={3} output={4}" -f $attempt, $elapsed, $Package, $r.ExitCode, $outSummary)
            Write-Preflight ("package_visible attempt={0} ms={1} visible=false exit={2} output={3}" -f $attempt, $elapsed, $r.ExitCode, $outSummary)
            return [pscustomobject]@{ Visible = $false; Attempt = $attempt; ElapsedMs = $elapsed; Result = $r; OutputSummary = $outSummary }
        }
        $sleepMs = [Math]::Min($IntervalMs, ($TimeoutMs - $elapsed))
        if ($sleepMs -gt 0) { Start-Sleep -Milliseconds $sleepMs }
    }
}

function Test-GrantSuccess {
    param([string]$Text, [int]$ExitCode)
    if ($ExitCode -ne 0) { return $false }
    if ($Text -match '(?i)(Unknown package|not installed|No such package|does not exist|Exception|Error:|Failure|Permission Denial|not a changeable permission)') { return $false }
    return $true
}

function Test-AmStartFailed {
    param([string]$Text, [int]$ExitCode)
    if ($ExitCode -ne 0) { return $true }
    return [bool]($Text -match '(?i)(Error:|Error type|Exception|Permission Denial|unable to resolve Intent|does not exist)')
}

# 共享读：以 FileShare.ReadWrite|Delete 打开，允许与正在追加写日志的进程并存；IOException 时短暂重试。
function Read-TextFileShared {
    param([string]$Path, [int]$Retries = 6)
    $share = [System.IO.FileShare]([int][System.IO.FileShare]::ReadWrite -bor [int][System.IO.FileShare]::Delete)
    for ($attempt = 0; $attempt -lt $Retries; $attempt++) {
        try {
            $fs = [System.IO.File]::Open($Path, [System.IO.FileMode]::Open, [System.IO.FileAccess]::Read, $share)
            try {
                $sr = New-Object System.IO.StreamReader($fs, (New-Object System.Text.UTF8Encoding($false)), $true)
                try { return $sr.ReadToEnd() } finally { $sr.Dispose() }
            } finally { $fs.Dispose() }
        } catch [System.IO.IOException] {
            if ($attempt -ge ($Retries - 1)) { throw }
            Start-Sleep -Milliseconds 150
        }
    }
    return ''
}

# 仅按本脚本 PID + 命令行（含 fixture-server 与 --port <P>）精确停止 fixture-server。
function Stop-FixtureServer {
    $lines = @()
    try {
        if ($null -ne $script:FixtureProc) {
            $pidValue = $script:FixtureProc.Id
            $proc = Get-CimInstance Win32_Process -Filter ("ProcessId={0}" -f $pidValue) -ErrorAction SilentlyContinue
            if ($null -ne $proc) {
                $cmdText = [string]$proc.CommandLine
                if (($cmdText -match 'fixture-server') -and ($cmdText -match ("--port\s+" + $Port + '(\s|$)'))) {
                    Stop-Process -Id $pidValue -Force -ErrorAction SilentlyContinue
                    try { Wait-Process -Id $pidValue -Timeout 5 -ErrorAction SilentlyContinue } catch { }
                    $lines += ("fixture_server_stopped pid={0} verified_cmdline=true" -f $pidValue)
                } else {
                    $lines += ("fixture_server_skip pid={0} cmdline_mismatch" -f $pidValue)
                }
            } else {
                $lines += ("fixture_server_already_exited pid={0}" -f $pidValue)
            }
            $script:FixtureProc = $null
        }
    } catch {
        $lines += ("fixture_server_stop_error " + $_.Exception.Message)
    }
    return $lines
}

# 启动 fixture-server，就绪判定只走 HTTP GET /healthz（最多 10s）；运行期不读取被重定向文件。
function Start-FixtureServerAndWaitHealthy {
    $portBusy = $false
    try {
        $tcp = New-Object System.Net.Sockets.TcpClient
        $iar = $tcp.BeginConnect('127.0.0.1', $Port, $null, $null)
        if ($iar.AsyncWaitHandle.WaitOne(300, $false)) {
            $tcp.EndConnect($iar)
            $portBusy = $true
        }
        $tcp.Close()
    } catch {
        $portBusy = $false
    }
    if ($portBusy) { throw ("port_in_use: 127.0.0.1:{0} already listening" -f $Port) }

    $serverArgs = @(
        (Quote-Arg $ServerScript),
        '--host', '127.0.0.1',
        '--port', ("{0}" -f $Port),
        '--root', (Quote-Arg $FixtureRoot),
        '--log-file', (Quote-Arg $FixtureLog)
    )
    $script:FixtureProc = Start-Process -FilePath $Node -ArgumentList $serverArgs -RedirectStandardOutput $FixtureOut -RedirectStandardError $FixtureErr -PassThru -WindowStyle Hidden
    Write-RunLog ("fixture server started pid={0} port={1} stdout_redirect={2} stderr_redirect={3}" -f $script:FixtureProc.Id, $Port, $FixtureOut, $FixtureErr)
    $script:Resource['fixturePid'] = $script:FixtureProc.Id

    $healthOk = $false
    $healthDeadline = (Get-Date).AddSeconds(10)
    $exited = $false
    while ((Get-Date) -lt $healthDeadline) {
        try { if ($script:FixtureProc.HasExited) { $exited = $true; break } } catch { }
        try {
            $h = Invoke-WebRequest -UseBasicParsing -Uri ("http://127.0.0.1:{0}/healthz" -f $Port) -TimeoutSec 2
            if ($h.StatusCode -eq 200 -and $h.Content -match 'ok') { $healthOk = $true; break }
        } catch { }
        Start-Sleep -Milliseconds 250
    }
    if (-not $healthOk) {
        throw ("fixture_server_not_ready: healthz failed within 10s (process_exited={0})" -f $exited)
    }
    Write-RunLog ("fixture healthz ok via http port={0} (redirect logs not read while running)" -f $Port)
}

function Get-AaptPath {
    $candidates = @()
    if (-not [string]::IsNullOrWhiteSpace($env:ANDROID_HOME)) {
        $bt = Join-Path $env:ANDROID_HOME 'build-tools'
        if (Test-Path -LiteralPath $bt) {
            $candidates += Get-ChildItem -LiteralPath $bt -Directory | Sort-Object Name -Descending | ForEach-Object {
                $p = Join-Path $_.FullName 'aapt.exe'
                if (Test-Path -LiteralPath $p) { $p }
            }
        }
    }
    $cmd = Get-Command 'aapt.exe' -ErrorAction SilentlyContinue
    if ($null -ne $cmd) { $candidates += $cmd.Source }
    if ($candidates.Count -eq 0) { return '' }
    return $candidates[0]
}

function Save-Screenshot {
    param([string]$Path)
    if ($script:PlanOnly) { Write-RunLog "[WhatIf] screenshot -> $Path"; return $false }
    $shot = Invoke-AdbBinaryToFile -AdbArgs @('exec-out', 'screencap', '-p') -Path $Path -TimeoutMs 15000
    if ($shot.TimedOut) {
        if (Test-Path -LiteralPath $Path) { Remove-Item -LiteralPath $Path -Force -ErrorAction SilentlyContinue }
        Write-RunLog ("screenshot FAILED path={0} reason=TIMEOUT" -f $Path)
        return $false
    }
    if ($shot.ExitCode -ne 0) {
        Write-RunLog ("screenshot FAILED path={0} exit={1} out={2}" -f $Path, $shot.ExitCode, (($shot.Text -replace '\s+', ' ').Trim()))
        return $false
    }
    if ((Test-Path -LiteralPath $Path) -and ((Get-Item -LiteralPath $Path).Length -gt 1024)) {
        $bytes = [System.IO.File]::ReadAllBytes($Path)
        if ($bytes.Length -ge 8 -and $bytes[0] -eq 0x89 -and $bytes[1] -eq 0x50 -and $bytes[2] -eq 0x4E -and $bytes[3] -eq 0x47) {
            Write-RunLog ("screenshot ok path={0} size={1}" -f $Path, $bytes.Length)
            return $true
        }
    }
    Write-RunLog ("screenshot FAILED path={0}" -f $Path)
    return $false
}

function Get-NotificationDump {
    $r = Invoke-Adb @('shell', 'dumpsys', 'notification', '--noredact')
    $dumpPath = Join-Path $OutDir 'dumpsys-notification.txt'
    [System.IO.File]::WriteAllText($dumpPath, $r.Text, (New-Object System.Text.UTF8Encoding($false)))
    $filtered = @($r.Lines | Where-Object {
            $_ -match 'cn\.xdownload\.mobile\.dev|xd_tasks|xd_engine|p1-chain|notif_channel'
        })
    $filteredPath = Join-Path $OutDir 'dumpsys-notification-filtered.txt'
    [System.IO.File]::WriteAllText($filteredPath, ($filtered -join "`r`n") + "`r`n", (New-Object System.Text.UTF8Encoding($false)))
    return $r.Text
}

# MediaStore Downloads 查询包装：返回原始结果、解析行、实际 projection 与 QueryOk/FailureDetail。
# 查询前先做投影校验：裸 size 投影（旧写法）直接判非法，保证任何调用点都走 _size。
function Get-MediaStorePublicQuery {
    param([string]$Projection = '')
    if ([string]::IsNullOrWhiteSpace($Projection)) { $Projection = Get-MediaStoreDownloadsProjection }
    if (-not (Test-MediaStoreProjectionValid -Projection $Projection)) {
        throw ("media_projection_invalid: " + $Projection)
    }
    $r = Invoke-Adb @('shell', 'content', 'query', '--uri', $MediaDownloadsUri, '--projection', $Projection)
    $rows = @(ConvertFrom-MediaStoreRows -Text $r.Text)
    $failureDetail = Get-MediaStoreQueryFailureReason -Text $r.Text -ExitCode $r.ExitCode -Projection $Projection
    return [pscustomobject]@{
        Result        = $r
        Rows          = $rows
        Projection    = $Projection
        QueryOk       = ($failureDetail -eq '')
        FailureDetail = $failureDetail
    }
}

# 清理/预清理用查询（优先带 is_pending，报错时明确退回无 is_pending 查询）；PASS 判据走 Get-PublicTargetSnapshot，不用文件可见性兜底 is_pending。
function Get-PublicMediaRowsLive {
    param([switch]$WithoutPending)
    if (-not $WithoutPending) {
        $q = Get-MediaStorePublicQuery -Projection (Get-MediaStoreDownloadsProjection)
        if ($q.QueryOk) { return $q }
        return (Get-MediaStorePublicQuery -Projection (Get-MediaStoreDownloadsProjection -WithoutPending))
    }
    return (Get-MediaStorePublicQuery -Projection (Get-MediaStoreDownloadsProjection -WithoutPending))
}

# 下载中阶段的可选证据（非硬判据）：在最后链状态为 downloading 时重试抓取，命中即停（见 Get-ProgressCaptureDecision）。
# 每次尝试写 run.log（attempt/ dev_records / keyword）；首次抓取另存 dumpsys-notification-progress-attempt1.txt，
# 命中时另存 dumpsys-notification-progress-hit.txt，规范文件名 dumpsys-notification-progress.txt 始终为最近一次抓取。
function Invoke-ProgressNotificationCapture {
    param([int]$Attempt = 0)
    try {
        $r = Invoke-Adb @('shell', 'dumpsys', 'notification', '--noredact')
        $obs = Get-ProgressNotificationObservation -DumpText $r.Text -PackageName $Package
        $dumpPath = Join-Path $OutDir 'dumpsys-notification-progress.txt'
        [System.IO.File]::WriteAllText($dumpPath, $r.Text, (New-Object System.Text.UTF8Encoding($false)))
        if ($Attempt -eq 1) {
            [System.IO.File]::WriteAllText((Join-Path $OutDir 'dumpsys-notification-progress-attempt1.txt'), $r.Text, (New-Object System.Text.UTF8Encoding($false)))
        }
        $filtered = @($r.Lines | Where-Object {
                $_ -match 'cn\.xdownload\.mobile\.dev|xd_tasks|xd_engine|p1-chain|notif_channel|下载中|Downloading'
            })
        $filteredPath = Join-Path $OutDir 'dumpsys-notification-progress-filtered.txt'
        [System.IO.File]::WriteAllText($filteredPath, ($filtered -join "`r`n") + "`r`n", (New-Object System.Text.UTF8Encoding($false)))
        if ($obs.Hit) {
            $status = 'hit'
            [System.IO.File]::WriteAllText((Join-Path $OutDir 'dumpsys-notification-progress-hit.txt'), $r.Text, (New-Object System.Text.UTF8Encoding($false)))
        } else {
            $status = 'miss'
        }
        Write-RunLog ("progress_notification={0} capture_exit={1} attempt={2} dev_records={3} keyword={4}" -f $status, $r.ExitCode, $Attempt, $obs.DevRecordCount, $obs.HasKeyword)
        if ($obs.Hit) {
            Write-RunLog ("progress_notification_detail record_id={0} title={1} text={2}" -f $obs.RecordId, ($obs.Title -replace '\s+', ' '), ($obs.Text -replace '\s+', ' '))
        }
        return [pscustomobject]@{ Status = $status; Hit = [bool]$obs.Hit; ExitCode = $r.ExitCode; DevRecordCount = $obs.DevRecordCount; HasKeyword = [bool]$obs.HasKeyword; RecordId = [string]$obs.RecordId; Text = [string]$obs.Text; Title = [string]$obs.Title }
    } catch {
        Write-RunLog ("progress_notification=miss detail={0} attempt={1}" -f ($_.Exception.Message -replace '\s+', ' '), $Attempt)
        return [pscustomobject]@{ Status = 'miss'; Hit = $false; ExitCode = -1; DevRecordCount = 0; HasKeyword = $false; RecordId = ''; Text = ''; Title = '' }
    }
}

# 读公共 Download 文件并算 SHA-256：优先设备 sha256sum；失败或缺失时用 adb exec-out cat 经 cmd 重定向到主机临时文件再算。
function Get-DevicePublicFileSha256 {
    param([string]$DevicePath)
    $sh = Invoke-Adb @('shell', ("sha256sum " + (Quote-RemoteShellPath $DevicePath)))
    $outLine = $sh.Text.Trim()
    if ($sh.ExitCode -eq 0 -and $outLine -match '^([0-9A-Fa-f]{64})\s+') {
        return [pscustomobject]@{
            Sha256   = $Matches[1].ToUpperInvariant()
            Method   = 'sha256sum'
            ExitCode = $sh.ExitCode
            Detail   = $outLine
        }
    }
    $tmp = Join-Path $OutDir 'public-read.tmp'
    try {
        $remoteCat = "cat " + (Quote-RemoteShellPath $DevicePath)
        $cat = Invoke-AdbBinaryToFile -AdbArgs @('exec-out', $remoteCat) -Path $tmp -TimeoutMs 15000
        if ($cat.TimedOut) {
            return [pscustomobject]@{
                Sha256   = ''
                Method   = 'exec-out-cat'
                ExitCode = 124
                Detail   = 'TIMEOUT'
            }
        }
        if ($cat.ExitCode -ne 0) {
            return [pscustomobject]@{
                Sha256   = ''
                Method   = 'exec-out-cat'
                ExitCode = $cat.ExitCode
                Detail   = ("exec_out_exit={0}" -f $cat.ExitCode)
            }
        }
        if (Test-Path -LiteralPath $tmp) {
            $tmpItem = Get-Item -LiteralPath $tmp
            if ($tmpItem.Length -eq $SizeBytes) {
                $h = (Get-FileHash -LiteralPath $tmp -Algorithm SHA256).Hash.ToUpperInvariant()
                return [pscustomobject]@{
                    Sha256   = $h
                    Method   = 'exec-out-cat'
                    ExitCode = 0
                    Detail   = ("size={0}" -f $tmpItem.Length)
                }
            }
            return [pscustomobject]@{
                Sha256   = ''
                Method   = 'exec-out-cat'
                ExitCode = $sh.ExitCode
                Detail   = ("size_mismatch={0}" -f $tmpItem.Length)
            }
        }
        return [pscustomobject]@{
            Sha256   = ''
            Method   = 'none'
            ExitCode = $sh.ExitCode
            Detail   = ("sha256sum_exit={0}; no_cat_output" -f $sh.ExitCode)
        }
    } finally {
        if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp -Force -ErrorAction SilentlyContinue }
    }
}

# M1/M2: 一次公共目标完整观测：主查询/回退查询/按 _id:is_pending 再查一次，选行、读 pending、定位文件与哈希。
function Get-PublicTargetSnapshot {
    param(
        [string]$PublicDirName = 'p1-chain.bin',
        [string]$RelDir = 'Download/XDownload',
        [int]$ExpectedSize = 6291456,
        [string]$ExpectedSha256 = '',
        [switch]$SkipShaUnlessReady
    )
    # 明确分步投影：主投影带 is_pending；主投影报错（退出码非 0 或 provider/列错误文本）才退回不含 is_pending 的投影。
    $primary = Get-MediaStorePublicQuery -Projection (Get-MediaStoreDownloadsProjection)
    $fallback = $null
    $pendingQuery = $null
    $pendingAttempted = $false
    $effective = $primary
    $effectiveSource = 'content_query'
    $projectionStep = 'primary'
    if ($primary.QueryOk) {
        $projDecision = Get-MediaStoreProjectionDecision -PrimaryQueryOk $true
    } else {
        $fallback = Get-MediaStorePublicQuery -Projection (Get-MediaStoreDownloadsProjection -WithoutPending)
        $effective = $fallback
        $effectiveSource = 'fallback_query'
        $projDecision = Get-MediaStoreProjectionDecision -PrimaryQueryOk $false -FallbackQueryOk $fallback.QueryOk
    }
    $projectionStep = $projDecision.ProjectionStep
    $matchedRows = @(Select-PublicMediaRows -Rows $effective.Rows -PublicDirName $PublicDirName -RelDir $RelDir)
    $row = $null
    if ($matchedRows.Count -gt 0) {
        $rowWithSize = @($matchedRows | Where-Object { (Get-MediaStoreRowSize $_) -eq ([string]$ExpectedSize) } | Select-Object -First 1)
        if ($rowWithSize.Count -gt 0) { $row = $rowWithSize[0] } else { $row = $matchedRows[0] }
    }
    $pending = 'unknown'
    $pendingConfirmedBy = ''
    if ($null -ne $row) {
        if ($primary.QueryOk) {
            $pending = Get-PublicMediaPendingState -Row $row
            if (($pending -eq '0') -or ($pending -eq '1')) { $pendingConfirmedBy = 'content_query' }
        }
        if ($pending -eq 'unknown') {
            $pendingAttempted = $true
            $pendingQuery = Get-MediaStorePublicQuery -Projection '_id:is_pending'
            if ($pendingQuery.QueryOk) {
                $rowId = (Get-RecordField $row '_id').Trim()
                if ($rowId -ne '') {
                    $pendingRow = @($pendingQuery.Rows | Where-Object { (Get-RecordField $_ '_id').Trim() -eq $rowId } | Select-Object -First 1)
                    if ($pendingRow.Count -gt 0) {
                        $pending = Get-PublicMediaPendingState -Row $pendingRow[0]
                        if (($pending -eq '0') -or ($pending -eq '1')) { $pendingConfirmedBy = 'pending_query' }
                    }
                }
            }
        }
    }
    $pendingVerification = 'UNVERIFIED'
    if (($pending -eq '0') -or ($pending -eq '1')) { $pendingVerification = 'CONFIRMED' }
    $dataPath = ''
    if ($null -ne $row) {
        $rowDataPath = Get-RecordField $row '_data'
        if (Test-PublicDataPath -DataPath $rowDataPath -PublicDirName $PublicDirName -RelDir $RelDir) { $dataPath = $rowDataPath }
    }
    $candidates = @(Resolve-PublicDownloadCandidates -DataPath $dataPath -PublicDirName $PublicDirName -RelDir $RelDir)
    $lsLines = @()
    $visiblePath = ''
    foreach ($p in $candidates) {
        $ls = Invoke-Adb @('shell', ("ls -l " + (Quote-RemoteShellPath $p)))
        $lsLines += ("path={0} exit={1} out={2}" -f $p, $ls.ExitCode, (($ls.Text -replace '\s+', ' ').Trim()))
        if (($visiblePath -eq '') -and ($ls.ExitCode -eq 0) -and ($ls.Text -match [regex]::Escape($PublicDirName))) { $visiblePath = $p }
    }
    $fileSha = ''
    $fileShaMethod = ''
    $fileShaLine = ''
    $computeSha = ($visiblePath -ne '')
    if ($computeSha -and $SkipShaUnlessReady) {
        $computeSha = (($null -ne $row) -and ($pending -eq '0'))
    }
    if ($computeSha) {
        $hres = Get-DevicePublicFileSha256 -DevicePath $visiblePath
        $fileSha = $hres.Sha256
        $fileShaMethod = $hres.Method
        $fileShaLine = ("{0}  {1}  method={2} exit={3} detail={4}" -f $fileSha, $visiblePath, $fileShaMethod, $hres.ExitCode, $hres.Detail)
    }
    $evidence = New-Object System.Text.StringBuilder
    [void]$evidence.AppendLine(("--- content query projection={0} exit={1} ok={2} failure={3} ---" -f $primary.Projection, $primary.Result.ExitCode, $primary.QueryOk, $primary.FailureDetail))
    [void]$evidence.AppendLine($primary.Result.Text)
    if ($null -ne $fallback) {
        [void]$evidence.AppendLine(("--- fallback query projection={0} exit={1} ok={2} failure={3} ---" -f $fallback.Projection, $fallback.Result.ExitCode, $fallback.QueryOk, $fallback.FailureDetail))
        [void]$evidence.AppendLine($fallback.Result.Text)
    }
    if ($null -ne $pendingQuery) {
        [void]$evidence.AppendLine(("--- pending query projection={0} exit={1} ok={2} failure={3} ---" -f $pendingQuery.Projection, $pendingQuery.Result.ExitCode, $pendingQuery.QueryOk, $pendingQuery.FailureDetail))
        [void]$evidence.AppendLine($pendingQuery.Result.Text)
    }
    [void]$evidence.AppendLine('--- ls public candidates ---')
    [void]$evidence.AppendLine(($lsLines -join "`r`n"))
    return [pscustomobject]@{
        PrimaryQuery          = $primary
        FallbackQuery         = $fallback
        PendingQuery          = $pendingQuery
        PendingQueryAttempted = $pendingAttempted
        EffectiveQuery        = $effective
        EffectiveSource       = $effectiveSource
        QueryOk               = $effective.QueryOk
        ProjectionStep        = $projectionStep
        MatchedRows           = $matchedRows
        Row                   = $row
        RowCount              = $matchedRows.Count
        PendingState          = $pending
        PendingConfirmedBy    = $pendingConfirmedBy
        PendingVerification   = $pendingVerification
        DataPath              = $dataPath
        Candidates            = $candidates
        LsLines               = $lsLines
        VisiblePath           = $visiblePath
        FileSha256            = $fileSha
        FileShaMethod         = $fileShaMethod
        FileShaLine           = $fileShaLine
        EvidenceText          = $evidence.ToString()
    }
}

# R6b 公共行快照：查询原始名与同名变体（p1-chain (N).bin）行，逐行定位路径并算 SHA-256。
function Get-SameNamePublicSnapshot {
    param(
        [string]$PublicDirName = 'p1-chain.bin',
        [string]$RelDir = 'Download/XDownload',
        [int]$ExpectedSize = 0,
        [string]$ExpectedSha256 = '',
        [switch]$SkipShaUnlessReady
    )
    $primary = Get-MediaStorePublicQuery -Projection (Get-MediaStoreDownloadsProjection)
    $fallback = $null
    $effective = $primary
    $effectiveSource = 'content_query'
    if (-not $primary.QueryOk) {
        $fallback = Get-MediaStorePublicQuery -Projection (Get-MediaStoreDownloadsProjection -WithoutPending)
        $effective = $fallback
        $effectiveSource = 'fallback_query'
    }
    $matched = @(Select-PublicMediaRows -Rows $effective.Rows -PublicDirName $PublicDirName -RelDir $RelDir -IncludeSameNameVariants)
    $rowInfos = @()
    $lsLines = @()
    $shaLines = @()
    $trimRel = $RelDir.Trim('/')
    foreach ($row in $matched) {
        $name = (Get-RecordField $row '_display_name').Trim()
        if ($name -eq '') { continue }
        $pending = Get-PublicMediaPendingState -Row $row
        $size = Get-MediaStoreRowSize $row
        $data = Get-RecordField $row '_data'
        $cands = @()
        if (Test-PublicSameNameDataPath -DataPath $data -PublicDirName $PublicDirName -RelDir $RelDir) { $cands += $data }
        $cands += ("/sdcard/{0}/{1}" -f $trimRel, $name)
        $cands += ("/storage/emulated/0/{0}/{1}" -f $trimRel, $name)
        $cands = @($cands | Select-Object -Unique)
        $visiblePath = ''
        foreach ($p in $cands) {
            $ls = Invoke-Adb @('shell', ("ls -l " + (Quote-RemoteShellPath $p)))
            $lsLines += ("path={0} exit={1} out={2}" -f $p, $ls.ExitCode, (($ls.Text -replace '\s+', ' ').Trim()))
            if (($visiblePath -eq '') -and ($ls.ExitCode -eq 0) -and $ls.Text.Contains($name)) { $visiblePath = $p }
        }
        $fileSha = ''
        $fileShaMethod = ''
        $computeSha = ($visiblePath -ne '')
        if ($computeSha -and $SkipShaUnlessReady) { $computeSha = ($pending -eq '0') }
        if ($computeSha) {
            $hres = Get-DevicePublicFileSha256 -DevicePath $visiblePath
            $fileSha = $hres.Sha256
            $fileShaMethod = $hres.Method
            $shaLines += ("{0}  {1}  method={2} exit={3} detail={4}" -f $fileSha, $visiblePath, $fileShaMethod, $hres.ExitCode, $hres.Detail)
        }
        $rowInfos += [pscustomobject]@{
            id           = (Get-RecordField $row '_id')
            display_name = $name
            is_pending   = $pending
            size         = $size
            data         = $data
            path         = $visiblePath
            sha256       = $fileSha
            sha256Method = $fileShaMethod
        }
    }
    $evidence = New-Object System.Text.StringBuilder
    [void]$evidence.AppendLine(("--- same-name content query projection={0} exit={1} ok={2} failure={3} source={4} ---" -f $effective.Projection, $effective.Result.ExitCode, $effective.QueryOk, $effective.FailureDetail, $effectiveSource))
    [void]$evidence.AppendLine($effective.Result.Text)
    if ($null -ne $fallback) {
        [void]$evidence.AppendLine(("--- fallback query projection={0} exit={1} ok={2} failure={3} ---" -f $fallback.Projection, $fallback.Result.ExitCode, $fallback.QueryOk, $fallback.FailureDetail))
        [void]$evidence.AppendLine($fallback.Result.Text)
    }
    [void]$evidence.AppendLine('--- ls same-name candidates ---')
    [void]$evidence.AppendLine(($lsLines -join "`r`n"))
    [void]$evidence.AppendLine('--- sha256 same-name rows ---')
    [void]$evidence.AppendLine(($shaLines -join "`r`n"))
    return [pscustomobject]@{
        QueryOk        = $effective.QueryOk
        FailureDetail  = $effective.FailureDetail
        EffectiveQuery = $effective
        EffectiveSource = $effectiveSource
        Rows           = @($rowInfos)
        RowCount       = @($rowInfos).Count
        QueryRowCount  = @($matched).Count
        EvidenceText   = $evidence.ToString()
        LsLines        = @($lsLines)
        ShaLines       = @($shaLines)
    }
}

# R6b 第二次运行（纯设备流程）：force-stop（不清数据）→ 清链日志 → 同 URL/同 target 再启动 → 等第二次 PASS →
# 等待公共行 2 条并逐行校 size/sha256 → 记录 sameName → 立即清理两条公共文件并回读。
function Invoke-SameNameSecondRun {
    param(
        [string]$ExpectedSha256,
        [int]$ExpectedSize,
        [string]$DeviceUrl,
        [string]$TargetRef,
        [int]$FirstRows = 0,
        [int]$FirstLineCount = 0,
        [int]$TimeoutSec = 90
    )
    $result = [ordered]@{
        enabled = $true; status = 'FAIL'; rowsBefore = $FirstRows; rowsAfter = $null; names = @();
        secondPass = $false; reason = 'not_finished'; rows = @(); queryOk = $null; queryFailureDetail = '';
        cleanup = @(); cleanupRemaining = $null; terminal = ''; logReset = $false; logLines = 0; criteria = @()
    }
    $force = Invoke-Adb @('shell', 'am', 'force-stop', $Package)
    Write-RunLog ("same_name force-stop exit={0} out={1}" -f $force.ExitCode, (($force.Text -replace '\s+', ' ').Trim()))
    Start-Sleep -Milliseconds 400
    $pidCheck = Invoke-Adb @('shell', 'pidof', $Package)
    if (($pidCheck.ExitCode -eq 0) -and (-not [string]::IsNullOrWhiteSpace($pidCheck.Text))) {
        Write-RunLog ("same_name process still present pids={0}; force-stop retry after 500ms" -f (($pidCheck.Text -replace '\s+', ' ').Trim()))
        Start-Sleep -Milliseconds 500
        $force = Invoke-Adb @('shell', 'am', 'force-stop', $Package)
        Write-RunLog ("same_name force-stop retry exit={0} out={1}" -f $force.ExitCode, (($force.Text -replace '\s+', ' ').Trim()))
        $pidCheck = Invoke-Adb @('shell', 'pidof', $Package)
    }
    Write-RunLog ("same_name process_after_force_stop pidof_exit={0} pids={1}" -f $pidCheck.ExitCode, (($pidCheck.Text -replace '\s+', ' ').Trim()))

    # P1ChainHarness.kt:339-344 以 FileOutputStream(file, true) 追加写；这里先删日志再启动（失败时按首轮行数取尾部）。
    $clear = Invoke-Adb @('shell', ("run-as {0} rm -f {1}" -f $Package, (Quote-RemoteShellPath $ChainLogRel)))
    Write-RunLog ("same_name clear_chain_log exit={0} out={1}" -f $clear.ExitCode, (($clear.Text -replace '\s+', ' ').Trim()))
    $chk = Invoke-Adb @('shell', ("run-as {0} cat {1}" -f $Package, (Quote-RemoteShellPath $ChainLogRel)))
    $logReset = ($chk.ExitCode -ne 0 -or [string]::IsNullOrWhiteSpace($chk.Text))
    $result.logReset = [bool]$logReset
    Write-RunLog ("same_name chain_log_reset={0} check_exit={1}" -f $logReset, $chk.ExitCode)

    # 新进程重置 P1ChainHarness.kt:62 的 started AtomicBoolean（once 守卫按进程生效）。
    $startArgs = @('shell', 'am', 'start', '-W', '-n', ("{0}/{1}" -f $Package, $Activity)) + @(Get-HarnessStartArgs -DeviceUrl $DeviceUrl -TargetRef $TargetRef)
    $start = Invoke-Adb $startArgs
    Write-RunLog ("same_name am start attempt=1 exit={0} out={1}" -f $start.ExitCode, (($start.Text -replace '\s+', ' ').Trim()))
    if (Test-AmStartFailed -Text $start.Text -ExitCode $start.ExitCode) {
        Write-RunLog 'same_name am start attempt=1 returned error; retrying once after 500ms'
        Start-Sleep -Milliseconds 500
        $start = Invoke-Adb $startArgs
        Write-RunLog ("same_name am start attempt=2 exit={0} out={1}" -f $start.ExitCode, (($start.Text -replace '\s+', ' ').Trim()))
    }
    [System.IO.File]::WriteAllText((Join-Path $OutDir 'am-start-second.txt'), $start.Text, (New-Object System.Text.UTF8Encoding($false)))
    $startFailed = Test-AmStartFailed -Text $start.Text -ExitCode $start.ExitCode

    $segment = ''
    $terminal = ''
    $terminalLine = ''
    if (-not $startFailed) {
        $deadline = (Get-Date).AddSeconds($TimeoutSec)
        while ((Get-Date) -lt $deadline) {
            $r = Invoke-Adb @('shell', ("run-as {0} cat {1}" -f $Package, (Quote-RemoteShellPath $ChainLogRel)))
            if ($r.ExitCode -eq 0 -and -not [string]::IsNullOrWhiteSpace($r.Text)) {
                $raw = ($r.Text -replace "`r", '')
                $segment = Select-ChainLogRunSegment -Text $raw -FirstLineCount $FirstLineCount -Reset ([bool]$logReset)
                $tmatch = [regex]::Match($segment, '(?m)^\d+ (PASS|FAIL) ')
                if ($tmatch.Success) { $terminal = $tmatch.Groups[1].Value; $terminalLine = $tmatch.Value.Trim(); break }
            }
            Start-Sleep -Milliseconds 1000
        }
    }
    [System.IO.File]::WriteAllText((Join-Path $OutDir 'p1-chain-second.log'), $segment, (New-Object System.Text.UTF8Encoding($false)))
    $result.logLines = Get-ChainLogLineCount -Text $segment
    $result.terminal = $terminal
    $secondPass = ($terminal -eq 'PASS')
    $result.secondPass = [bool]$secondPass
    Write-RunLog ("same_name second_run start_failed={0} terminal={1} pass={2} log_lines={3} log_reset={4}" -f $startFailed, $(if ($terminal -eq '') { 'none' } else { $terminal }), $secondPass, $result.logLines, $logReset)

    # 第二次 PASS 后发布异步：每 500ms 最多 15s 等到 2 行且 is_pending=0/size/sha 全就绪；非 PASS 时只取一次现场。
    $snap = $null
    if ($secondPass) {
        $sw = [System.Diagnostics.Stopwatch]::StartNew()
        while ($true) {
            $snap = Get-SameNamePublicSnapshot -PublicDirName $PublicDirName -RelDir $PublicRelDir -ExpectedSize $ExpectedSize -ExpectedSha256 $ExpectedSha256 -SkipShaUnlessReady
            $rowsNow = @($snap.Rows)
            $complete = [bool]($snap.QueryOk -and ($rowsNow.Count -eq 2))
            if ($complete) {
                foreach ($ri in $rowsNow) {
                    if (($ri.is_pending -ne '0') -or ($ri.size -ne ([string]$ExpectedSize)) -or ($ri.sha256 -ne $ExpectedSha256)) { $complete = $false; break }
                }
            }
            Write-RunLog ("same_name public wait ms={0} queryOk={1} rows={2} complete={3}" -f [int]$sw.ElapsedMilliseconds, $snap.QueryOk, $rowsNow.Count, $complete)
            if ($complete -or ($sw.ElapsedMilliseconds -ge 15000)) { break }
            Start-Sleep -Milliseconds 500
        }
        $sw.Stop()
    } else {
        $snap = Get-SameNamePublicSnapshot -PublicDirName $PublicDirName -RelDir $PublicRelDir -ExpectedSize $ExpectedSize -ExpectedSha256 $ExpectedSha256 -SkipShaUnlessReady
    }
    [System.IO.File]::WriteAllText((Join-Path $OutDir 'same-name-public.txt'), $snap.EvidenceText, (New-Object System.Text.UTF8Encoding($false)))
    $rowsFinal = @($snap.Rows)
    $assessment = Get-SameNameRowsAssessment -QueryOk ([bool]$snap.QueryOk) -QueryFailureDetail ([string]$snap.FailureDetail) -RowsBefore $FirstRows -RowsAfter $rowsFinal.Count -SecondPass $secondPass -Rows $rowsFinal -ExpectedSha256 $ExpectedSha256 -ExpectedSize $ExpectedSize -PublicDirName $PublicDirName
    $result.queryOk = [bool]$snap.QueryOk
    $result.queryFailureDetail = [string]$snap.FailureDetail
    $result.rowsAfter = $rowsFinal.Count
    $result.names = @($assessment.Names)
    $result.rows = @($rowsFinal | ForEach-Object {
            [ordered]@{
                id = $_.id; _id = $_.id; display_name = $_.display_name; _display_name = $_.display_name;
                is_pending = $_.is_pending; size = $_.size; _size = $_.size; data = $_.data; _data = $_.data;
                path = $_.path; sha256 = $_.sha256; sha256Method = $_.sha256Method
            }
        })
    $result.status = $assessment.Status
    $result.criteria = @($assessment.Criteria)
    if ($startFailed) {
        $result.reason = 'am_start_failed'
    } elseif ($terminal -eq '') {
        $result.reason = 'second_run_log_timeout'
    } elseif (-not $secondPass) {
        if ($terminalLine -ne '') { $result.reason = ('second_run_terminal_' + $terminalLine) } else { $result.reason = 'second_run_not_pass' }
    } elseif ($assessment.Pass) {
        $result.reason = 'same_name_second_run_pass_two_rows'
    } else {
        $result.reason = (@($assessment.Criteria) -join '; ')
    }
    Write-RunLog ("same_name assessment status={0} rowsBefore={1} rowsAfter={2} names={3} secondPass={4} queryOk={5} reason={6}" -f $result.status, $FirstRows, $result.rowsAfter, ($result.names -join ','), $secondPass, $snap.QueryOk, $result.reason)

    # 两条公共文件（原始 + 系统改名）按 _id content delete + rm 实际路径清理，并回读 0 行/无文件。
    $cleanLines = @(Invoke-PublicArtifactCleanup)
    foreach ($cl in $cleanLines) { Write-RunLog ("same_name cleanup " + $cl) }
    $result.cleanup = @($cleanLines)
    $result.cleanupRemaining = [bool]$script:Resource['publicCleanupRemaining']
    return $result
}

# 清理公共 Download 下的测试文件（原始名与同名变体）并回读验证；只删除 p1-chain.bin 及其系统改名，绝不触碰真实包数据。
function Invoke-PublicArtifactCleanup {
    $lines = @()
    try {
        $q = Get-PublicMediaRowsLive -WithoutPending
        $rows = @(Select-PublicMediaRows -Rows $q.Rows -PublicDirName $PublicDirName -RelDir $PublicRelDir -IncludeSameNameVariants)
        $lines += ("public_cleanup_media_rows_before={0} query_exit={1} query_ok={2}" -f $rows.Count, $q.Result.ExitCode, $q.QueryOk)
        if (-not $q.QueryOk) { $lines += ("public_cleanup_query_error " + $q.FailureDetail) }
        $plan = Get-PublicCleanupPlan -Rows $rows -PublicDirName $PublicDirName -RelDir $PublicRelDir
        $lines += ("public_cleanup_names=" + (@($plan.Names) -join ','))

        $paths = @($plan.Paths)
        $defaults = Resolve-PublicDownloadCandidates -DataPath '' -PublicDirName $PublicDirName -RelDir $PublicRelDir
        $candidates = @($paths + @($defaults) | Select-Object -Unique)
        $variantBody = (Get-SameNameVariantRegex -PublicDirName $PublicDirName).TrimStart([char]'^').TrimEnd([char]'$')
        $dirPath = "/sdcard/{0}/" -f $PublicRelDir.Trim('/')
        $dirLs = Invoke-Adb @('shell', ("ls -l " + (Quote-RemoteShellPath $dirPath)))
        if ($dirLs.ExitCode -eq 0 -and -not [string]::IsNullOrWhiteSpace($dirLs.Text)) {
            foreach ($ln in ($dirLs.Text -split "`r?`n")) {
                $dm = [regex]::Match($ln, ($variantBody + '\s*$'))
                if ($dm.Success) {
                    $fn = $dm.Value.Trim()
                    $candidates += ("/sdcard/{0}/{1}" -f $PublicRelDir.Trim('/'), $fn)
                    $candidates += ("/storage/emulated/0/{0}/{1}" -f $PublicRelDir.Trim('/'), $fn)
                }
            }
        }
        $candidates = @($candidates | Select-Object -Unique)

        foreach ($id in @($plan.Ids)) {
            $del = Invoke-Adb @('shell', 'content', 'delete', '--uri', ($MediaDownloadsUri + '/' + $id))
            $suffix = ''
            if ($del.ExitCode -ne 0) { $suffix = ' public_cleanup_error' }
            $lines += ("public_cleanup_content_delete id={0} exit={1} out={2}{3}" -f $id, $del.ExitCode, (($del.Text -replace '\s+', ' ').Trim()), $suffix)
        }
        foreach ($p in $candidates) {
            $rm = Invoke-Adb @('shell', ("rm -f " + (Quote-RemoteShellPath $p)))
            $suffix = ''
            if ($rm.ExitCode -ne 0) { $suffix = ' public_cleanup_error' }
            $lines += ("public_cleanup_rm path={0} exit={1} out={2}{3}" -f $p, $rm.ExitCode, (($rm.Text -replace '\s+', ' ').Trim()), $suffix)
        }

        $q2 = Get-PublicMediaRowsLive -WithoutPending
        if (-not $q2.QueryOk) { $lines += ("public_cleanup_query_error " + $q2.FailureDetail) }
        $leftRows = @(Select-PublicMediaRows -Rows $q2.Rows -PublicDirName $PublicDirName -RelDir $PublicRelDir -IncludeSameNameVariants)
        $presentPaths = @()
        foreach ($p in $candidates) {
            $ls = Invoke-Adb @('shell', ("ls -l " + (Quote-RemoteShellPath $p)))
            $leaf = ($p -split '/')[-1]
            if ($ls.ExitCode -eq 0 -and $ls.Text.Contains($leaf)) { $presentPaths += $p }
        }
        $dirVariantCount = 0
        $dirLs2 = Invoke-Adb @('shell', ("ls -l " + (Quote-RemoteShellPath $dirPath)))
        if ($dirLs2.ExitCode -eq 0 -and -not [string]::IsNullOrWhiteSpace($dirLs2.Text)) {
            foreach ($ln in ($dirLs2.Text -split "`r?`n")) {
                if ([regex]::IsMatch($ln, ($variantBody + '\s*$'))) { $dirVariantCount++ }
            }
        }
        $remaining = (($leftRows.Count -gt 0) -or ($presentPaths.Count -gt 0) -or ($dirVariantCount -gt 0))
        $lines += ("public_test_file_remaining={0} media_rows_after={1} physical_paths_after={2} dir_variant_files_after={3} dir_ls_exit={4}" -f $remaining, $leftRows.Count, $presentPaths.Count, $dirVariantCount, $dirLs2.ExitCode)
        $script:Resource['publicCleanupRemaining'] = $remaining
        $script:Resource['publicCleanupPaths'] = @($candidates)
        $script:Resource['publicCleanupNamesAfter'] = @($leftRows | ForEach-Object { Get-RecordField $_ '_display_name' })
        return @($lines)
    } catch {
        $lines += ("public_cleanup_error " + $_.Exception.Message)
        $script:Resource['publicCleanupRemaining'] = $true
        return @($lines)
    }
}

# 只在当前活动通知（Notification List 的 NotificationRecord 块）中匹配。
# dumpsys 后面的 AppSettings 会列出已安装包及其 channel（含 xd_tasks），仅作配置记录，非“已完成通知已发布”证据。
function Test-TaskNotificationPresent {
    param(
        [string]$DumpText,
        [string]$PackageName,
        [string]$TaskName
    )
    if ([string]::IsNullOrWhiteSpace($DumpText)) { return $false }
    $section = [regex]::Match($DumpText, '(?ms)^[ \t]*Notification List:[ \t]*\r?\n(.*?)(?=^[ \t]*(?:Lights List:|Snoozed notifications:|Ranking Config:|Notification Preferences:|PackagePreferences:)|\z)')
    if (-not $section.Success) { return $false }
    $blocks = [regex]::Split($section.Groups[1].Value, '(?m)(?=^[ \t]*NotificationRecord\()')
    $pkgPattern = '(?m)^[ \t]*NotificationRecord\([^\r\n]*\bpkg=' + [regex]::Escape($PackageName) + '\b'
    foreach ($block in $blocks) {
        if ($block -notmatch $pkgPattern) { continue }
        if ($block -match '\bxd_tasks\b') { return $true }
        if (-not [string]::IsNullOrWhiteSpace($TaskName) -and $block.Contains($TaskName)) { return $true }
    }
    return $false
}

# ===================== 通知权限弹窗处理（仅当 permissioncontroller 通知权限弹窗在前台时点击「允许」） =====================
# 解析/判定为纯函数（主机 -SelfTest 直接调用）；点击只发生在以下条件全部成立时：
#   dump 根包 = com.android.permissioncontroller、前台焦点包 = com.android.permissioncontroller、
#   文案为通知权限（含「发送通知」或「通知」+「XDownload」）、存在 enabled+clickable 的精确文本「允许」按钮且 bounds 合法。
# 任何条件不满足都只记录 PERMISSION_DIALOG=<状态> 并不点击（尤其绝不点击「禁止」或其它按钮）。

function ConvertFrom-UiBounds {
    param([string]$Bounds)
    if ([string]::IsNullOrWhiteSpace($Bounds)) { return $null }
    $m = [regex]::Match($Bounds.Trim(), '^\[(-?\d+),(-?\d+)\]\[(-?\d+),(-?\d+)\]$')
    if (-not $m.Success) { return $null }
    $l = [int]$m.Groups[1].Value
    $t = [int]$m.Groups[2].Value
    $r = [int]$m.Groups[3].Value
    $b = [int]$m.Groups[4].Value
    if ($r -le $l -or $b -le $t) { return $null }
    return [pscustomobject]@{
        Left    = $l
        Top     = $t
        Right   = $r
        Bottom  = $b
        CenterX = [int][Math]::Floor((($l + $r) / 2.0))
        CenterY = [int][Math]::Floor((($t + $b) / 2.0))
        Text    = ("[{0},{1}][{2},{3}]" -f $l, $t, $r, $b)
    }
}

function Get-PermissionDialogAnalysis {
    param([string]$XmlText)
    $r = [pscustomobject]@{
        Parsed           = $false
        RootPackage      = ''
        HasDialog        = $false
        IsNotification   = $false
        AllowFound       = $false
        AllowClickable   = $false
        AllowBoundsValid = $false
        AllowBounds      = ''
        AllowCenterX     = 0
        AllowCenterY     = 0
        DialogText       = ''
        Status           = ''
    }
    try {
        if ([string]::IsNullOrWhiteSpace($XmlText)) { $r.Status = 'empty_xml'; return $r }
        $doc = New-Object System.Xml.XmlDocument
        $doc.XmlResolver = $null
        $doc.LoadXml($XmlText.Trim())
        $root = $doc.DocumentElement
        if ($null -eq $root -or $root.Name -ne 'hierarchy') { $r.Status = 'not_hierarchy'; return $r }
        $rootNode = $root.SelectSingleNode('node')
        if ($null -eq $rootNode) { $r.Status = 'no_root_node'; return $r }
        $r.Parsed = $true
        $r.RootPackage = [string]$rootNode.GetAttribute('package')
        if ($r.RootPackage -ne $PermissionControllerPackage) { $r.Status = 'not_permissioncontroller'; return $r }
        $r.HasDialog = $true

        $nodes = @($doc.SelectNodes('//node'))
        $texts = New-Object System.Collections.ArrayList
        foreach ($n in $nodes) {
            $t = ([string]$n.GetAttribute('text')).Trim()
            if ($t -ne '') { [void]$texts.Add($t) }
            $d = ([string]$n.GetAttribute('content-desc')).Trim()
            if ($d -ne '') { [void]$texts.Add($d) }
        }
        $joined = ($texts -join "`n")
        $r.DialogText = $joined
        $r.IsNotification = [bool](($joined -match '发送通知') -or (($joined -match '通知') -and ($joined -match 'XDownload')))

        # 只认精确文本「允许」的节点（不可用子串匹配：标题「是否允许…」也含“允许”），且节点包名必须是 permissioncontroller。
        $allow = $null
        foreach ($n in $nodes) {
            if ([string]$n.GetAttribute('package') -ne $PermissionControllerPackage) { continue }
            if (([string]$n.GetAttribute('text')).Trim() -eq '允许') {
                if ($null -eq $allow -or ([string]$n.GetAttribute('clickable') -eq 'true')) { $allow = $n }
                if ([string]$n.GetAttribute('clickable') -eq 'true') { break }
            }
        }
        if ($null -eq $allow) {
            foreach ($n in $nodes) {
                if ([string]$n.GetAttribute('package') -ne $PermissionControllerPackage) { continue }
                if (([string]$n.GetAttribute('content-desc')).Trim() -eq '允许') { $allow = $n; break }
            }
        }
        if ($null -eq $allow) { $r.Status = 'present_without_allow'; return $r }
        $r.AllowFound = $true
        $b = ConvertFrom-UiBounds -Bounds ([string]$allow.GetAttribute('bounds'))
        if ($null -eq $b) { $r.Status = 'allow_bounds_invalid'; return $r }
        $r.AllowBoundsValid = $true
        $r.AllowBounds = $b.Text
        $r.AllowCenterX = $b.CenterX
        $r.AllowCenterY = $b.CenterY
        $r.AllowClickable = [bool]((([string]$allow.GetAttribute('clickable')) -eq 'true') -and (([string]$allow.GetAttribute('enabled')) -ne 'false'))
        if (-not $r.IsNotification) { $r.Status = 'non_notification'; return $r }
        if (-not $r.AllowClickable) { $r.Status = 'allow_not_clickable'; return $r }
        $r.Status = 'ready'
        return $r
    } catch {
        $r.Parsed = $false
        $r.HasDialog = $false
        $r.Status = 'parse_error'
        return $r
    }
}

function Get-PermissionDialogDecision {
    param($Analysis, [string]$FocusPackage)
    if ($null -eq $Analysis) { return [pscustomobject]@{ Action = 'skip'; Status = 'parse_error' } }
    if (-not $Analysis.Parsed) {
        $st = [string]$Analysis.Status
        if ($st -eq '') { $st = 'parse_error' }
        return [pscustomobject]@{ Action = 'skip'; Status = $st }
    }
    if (-not $Analysis.HasDialog) { return [pscustomobject]@{ Action = 'skip'; Status = 'no_permissioncontroller_dialog' } }
    if (-not $Analysis.IsNotification) { return [pscustomobject]@{ Action = 'skip'; Status = 'non_notification' } }
    if (-not $Analysis.AllowFound) { return [pscustomobject]@{ Action = 'skip'; Status = 'present_without_allow' } }
    if (-not $Analysis.AllowBoundsValid) { return [pscustomobject]@{ Action = 'skip'; Status = 'allow_bounds_invalid' } }
    if (-not $Analysis.AllowClickable) { return [pscustomobject]@{ Action = 'skip'; Status = 'allow_not_clickable' } }
    if ([string]::IsNullOrWhiteSpace($FocusPackage) -or ($FocusPackage -ne $PermissionControllerPackage)) {
        return [pscustomobject]@{ Action = 'skip'; Status = 'foreground_mismatch' }
    }
    return [pscustomobject]@{ Action = 'allow'; Status = 'ready' }
}

# dumpsys window 可能先输出 LAST ANR 段再输出当前焦点（窗口 4 preflight 即如此）：取最后一个带 activity 的 mCurrentFocus 包名。
function Get-FocusPackageFromWindowDump {
    param([string]$Text)
    if ([string]::IsNullOrWhiteSpace($Text)) { return '' }
    $pkg = ''
    foreach ($m in [regex]::Matches($Text, '(?m)mCurrentFocus=Window\{[^\r\n}]*?\s([A-Za-z][A-Za-z0-9_.]*)\/')) {
        $pkg = $m.Groups[1].Value
    }
    return $pkg
}

function Get-FocusPackageFromActivityDump {
    param([string]$Text)
    if ([string]::IsNullOrWhiteSpace($Text)) { return '' }
    $pkg = ''
    foreach ($m in [regex]::Matches($Text, '(?m)(?:topResumedActivity|mResumedActivity)=[^\r\n]*?\s([A-Za-z][A-Za-z0-9_.]*)\/')) {
        $pkg = $m.Groups[1].Value
    }
    return $pkg
}

function Get-ForegroundState {
    $win = Invoke-Adb @('shell', 'dumpsys', 'window')
    $pkg = Get-FocusPackageFromWindowDump -Text $win.Text
    $source = 'window'
    $raw = $win.Text
    if ($pkg -eq '') {
        $act = Invoke-Adb @('shell', 'dumpsys', 'activity', 'activities')
        $pkg = Get-FocusPackageFromActivityDump -Text $act.Text
        if ($pkg -ne '') { $source = 'activity' } else { $source = 'none' }
        $raw = $raw + "`r`n" + $act.Text
    }
    $focusLines = @($raw -split "`n" | Where-Object { $_ -match 'mCurrentFocus|mFocusedApp|topResumedActivity|mResumedActivity' } | ForEach-Object { $_.Trim() })
    $summary = ("foreground_package={0}`r`nsource={1}`r`n{2}`r`n" -f $pkg, $source, ($focusLines -join "`r`n"))
    return [pscustomobject]@{ Package = $pkg; Source = $source; Summary = $summary }
}

function Get-PermWindowDump {
    $dl = Invoke-Adb @('shell', ("uiautomator dump " + (Quote-RemoteShellPath $PermDumpRemote)))
    $ok = ($dl.ExitCode -eq 0 -and $dl.Text -match 'dumped to')
    if (-not $ok) { return [pscustomobject]@{ Ok = $false; Xml = ''; Detail = (Get-OutputSummary -Text $dl.Text -MaxLength 160) } }
    $xml = Invoke-Adb @('shell', ("cat " + (Quote-RemoteShellPath $PermDumpRemote)))
    if ($xml.ExitCode -ne 0 -or [string]::IsNullOrWhiteSpace($xml.Text)) {
        return [pscustomobject]@{ Ok = $false; Xml = ''; Detail = ("cat_exit=" + $xml.ExitCode) }
    }
    return [pscustomobject]@{ Ok = $true; Xml = $xml.Text; Detail = '' }
}

function Invoke-PermissionDialogStep {
    param([int]$TimeoutMs = 10000, [int]$PollMs = 500, [int]$MaxAttempts = 2)
    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    $attempts = 0
    $outcome = 'not_found'
    $detail = ''
    $finished = $false

    while (-not $finished -and $sw.ElapsedMilliseconds -lt $TimeoutMs) {
        $dump = Get-PermWindowDump
        if (-not $dump.Ok) { Start-Sleep -Milliseconds $PollMs; continue }
        $analysis = Get-PermissionDialogAnalysis -XmlText $dump.Xml
        # 解析失败（瞬时/残缺 dump）或当前窗口不是 permissioncontroller（例如应用界面）：继续轮询等待，不保存、不点击。
        if (-not $analysis.Parsed -or -not $analysis.HasDialog) { Start-Sleep -Milliseconds $PollMs; continue }

        # 弹窗出现：最多 MaxAttempts 次（每次点击前都重新断言前台；点击后重新 dump 取证）。
        while (-not $finished -and $attempts -lt $MaxAttempts) {
            $attempts++
            $suffix = ''
            if ($attempts -gt 1) { $suffix = ("-{0}" -f $attempts) }
            [System.IO.File]::WriteAllText((Join-Path $OutDir ("perm-dialog-before{0}.xml" -f $suffix)), $dump.Xml, (New-Object System.Text.UTF8Encoding($false)))
            $fg = Get-ForegroundState
            [System.IO.File]::WriteAllText((Join-Path $OutDir ("perm-foreground-before{0}.txt" -f $suffix)), $fg.Summary, (New-Object System.Text.UTF8Encoding($false)))
            $decision = Get-PermissionDialogDecision -Analysis $analysis -FocusPackage $fg.Package
            Write-RunLog ("PERMISSION_DIALOG_PROBE attempt={0} root={1} focus={2} focusSource={3} isNotification={4} allowFound={5} allowClickable={6} allowBounds={7} decision={8}" -f $attempts, $analysis.RootPackage, $fg.Package, $fg.Source, $analysis.IsNotification, $analysis.AllowFound, $analysis.AllowClickable, $analysis.AllowBounds, $decision.Status)
            if ($decision.Action -ne 'allow') {
                $outcome = $decision.Status
                $detail = ("root={0} focus={1}" -f $analysis.RootPackage, $fg.Package)
                $finished = $true
                break
            }
            # 点击前最终断言：dump 根包与前台焦点包必须同为 permissioncontroller（真机红线）。
            if (($analysis.RootPackage -ne $PermissionControllerPackage) -or ($fg.Package -ne $PermissionControllerPackage)) {
                $outcome = 'foreground_mismatch'
                $detail = ("root={0} focus={1}" -f $analysis.RootPackage, $fg.Package)
                $finished = $true
                break
            }
            $tap = Invoke-Adb @('shell', 'input', 'tap', ("{0}" -f [int]$analysis.AllowCenterX), ("{0}" -f [int]$analysis.AllowCenterY))
            Write-RunLog ("PERMISSION_DIALOG_TAP attempt={0} x={1} y={2} bounds={3} exit={4}" -f $attempts, $analysis.AllowCenterX, $analysis.AllowCenterY, $analysis.AllowBounds, $tap.ExitCode)
            if ($tap.ExitCode -ne 0) {
                $outcome = 'tap_failed'
                $detail = ("tap_exit=" + $tap.ExitCode)
                $finished = $true
                break
            }
            Start-Sleep -Milliseconds 600
            $afterDump = Get-PermWindowDump
            $fgAfter = Get-ForegroundState
            [System.IO.File]::WriteAllText((Join-Path $OutDir ("perm-foreground-after{0}.txt" -f $suffix)), $fgAfter.Summary, (New-Object System.Text.UTF8Encoding($false)))
            if (-not $afterDump.Ok) {
                # 点击已执行；未能确认点击后状态时只记录，不再重复点击。
                $outcome = 'allowed_after_state_unknown'
                $detail = ("after_dump=" + $afterDump.Detail)
                $finished = $true
                break
            }
            [System.IO.File]::WriteAllText((Join-Path $OutDir ("perm-dialog-after{0}.xml" -f $suffix)), $afterDump.Xml, (New-Object System.Text.UTF8Encoding($false)))
            $afterAnalysis = Get-PermissionDialogAnalysis -XmlText $afterDump.Xml
            if ($afterAnalysis.Parsed -and (-not $afterAnalysis.HasDialog)) {
                $outcome = 'allowed'
                $finished = $true
                break
            }
            if ($afterAnalysis.Parsed -and $afterAnalysis.HasDialog) {
                if ($attempts -ge $MaxAttempts) {
                    $outcome = 'allowed_dialog_still_present'
                    $finished = $true
                    break
                }
                # 弹窗仍在：以点击后的 dump 作为下一次尝试的「点击前 XML」，重新断言前台后再点一次。
                $dump = $afterDump
                $analysis = $afterAnalysis
                continue
            }
            $outcome = 'allowed_after_state_unknown'
            $detail = ("after_parse=" + $afterAnalysis.Status)
            $finished = $true
            break
        }
    }
    $sw.Stop()
    $logLine = ("PERMISSION_DIALOG={0} attempts={1} elapsedMs={2}" -f $outcome, $attempts, $sw.ElapsedMilliseconds)
    if ($detail -ne '') { $logLine = $logLine + (" detail=" + $detail) }
    Write-RunLog $logLine
    return [pscustomobject]@{ Outcome = $outcome; Attempts = $attempts; ElapsedMs = $sw.ElapsedMilliseconds }
}

function Invoke-PermissionDialogSelfTest {
    param([string]$SampleXmlPath)
    if (-not (Test-Path -LiteralPath $SampleXmlPath)) {
        Write-Host ("SELFTEST result=FAIL reason=sample_missing path=" + $SampleXmlPath)
        return 1
    }
    $sample = [System.IO.File]::ReadAllText($SampleXmlPath)
    $s = Get-PermissionDialogAnalysis -XmlText $sample
    $pc = 'com.android.permissioncontroller'
    $appPkg = 'cn.xdownload.mobile.dev'

    $dAllow = Get-PermissionDialogDecision -Analysis $s -FocusPackage $pc
    $dMismatch = Get-PermissionDialogDecision -Analysis $s -FocusPackage $appPkg

    $noAllowXml = $sample -replace 'text="允许"', 'text="确定"'
    $sNoAllow = Get-PermissionDialogAnalysis -XmlText $noAllowXml
    $dNoAllow = Get-PermissionDialogDecision -Analysis $sNoAllow -FocusPackage $pc

    $otherXml = @'
<?xml version='1.0' encoding='UTF-8' standalone='yes' ?><hierarchy rotation="0"><node index="0" text="" package="com.android.permissioncontroller" bounds="[0,0][100,200]"><node index="0" text="是否允许“XDownload 下载器”访问您设备上的照片和视频？" package="com.android.permissioncontroller" bounds="[0,0][100,100]" /><node index="1" text="允许" clickable="true" enabled="true" package="com.android.permissioncontroller" bounds="[10,120][110,160]" /></node></hierarchy>
'@
    $sOther = Get-PermissionDialogAnalysis -XmlText $otherXml
    $dOther = Get-PermissionDialogDecision -Analysis $sOther -FocusPackage $pc

    $wrongRootXml = @'
<?xml version='1.0' encoding='UTF-8' standalone='yes' ?><hierarchy rotation="0"><node index="0" text="" package="cn.xdownload.mobile.dev" bounds="[0,0][100,200]"><node index="0" text="是否允许“XDownload 下载器”发送通知？" package="cn.xdownload.mobile.dev" bounds="[0,0][100,100]" /><node index="1" text="允许" clickable="true" enabled="true" package="cn.xdownload.mobile.dev" bounds="[10,120][110,160]" /></node></hierarchy>
'@
    $sWrongRoot = Get-PermissionDialogAnalysis -XmlText $wrongRootXml
    $dWrongRoot = Get-PermissionDialogDecision -Analysis $sWrongRoot -FocusPackage $pc

    $sMalformed = Get-PermissionDialogAnalysis -XmlText '<hierarchy><node text="允许"'
    $dMalformed = Get-PermissionDialogDecision -Analysis $sMalformed -FocusPackage $pc

    $sEmpty = Get-PermissionDialogAnalysis -XmlText ''
    $dEmpty = Get-PermissionDialogDecision -Analysis $sEmpty -FocusPackage $pc

    $badBoundsXml = @'
<?xml version='1.0' encoding='UTF-8' standalone='yes' ?><hierarchy rotation="0"><node index="0" text="" package="com.android.permissioncontroller" bounds="[0,0][100,200]"><node index="0" text="是否允许“XDownload 下载器”发送通知？" package="com.android.permissioncontroller" bounds="[0,0][100,100]" /><node index="1" text="允许" clickable="true" enabled="true" package="com.android.permissioncontroller" bounds="junk" /></node></hierarchy>
'@
    $sBadBounds = Get-PermissionDialogAnalysis -XmlText $badBoundsXml
    $dBadBounds = Get-PermissionDialogDecision -Analysis $sBadBounds -FocusPackage $pc

    $disabledXml = @'
<?xml version='1.0' encoding='UTF-8' standalone='yes' ?><hierarchy rotation="0"><node index="0" text="" package="com.android.permissioncontroller" bounds="[0,0][100,200]"><node index="0" text="是否允许“XDownload 下载器”发送通知？" package="com.android.permissioncontroller" bounds="[0,0][100,100]" /><node index="1" text="允许" clickable="true" enabled="false" package="com.android.permissioncontroller" bounds="[10,120][110,160]" /></node></hierarchy>
'@
    $sDisabled = Get-PermissionDialogAnalysis -XmlText $disabledXml
    $dDisabled = Get-PermissionDialogDecision -Analysis $sDisabled -FocusPackage $pc

    $winDump = @'
mCurrentFocus=Window{88bd792 u0 Application Not Responding: com.dshmobile.app}
mFocusedApp=ActivityRecord{1876b40 u0 com.dshmobile.app/.MainActivity t419}
mCurrentFocus=Window{4f5d27e u0 com.huawei.android.launcher/com.huawei.android.launcher.unihome.UniHomeLauncher}
mFocusedApp=ActivityRecord{3a91ae7 u0 com.huawei.android.launcher/.unihome.UniHomeLauncher t5}
'@
    $winPcDump = 'mCurrentFocus=Window{a1b2c3d u0 com.android.permissioncontroller/com.android.permissioncontroller.permission.ui.GrantPermissionsActivity}'
    $actDump = 'topResumedActivity=ActivityRecord{abc123 u0 com.android.permissioncontroller/.permission.ui.GrantPermissionsActivity t77}'

    $tests = @()
    $tests += [pscustomobject]@{ Name = '01_sample_parse_root_package'; Pass = [bool]($s.Parsed -and ($s.RootPackage -eq $pc) -and $s.HasDialog); Info = ("parsed={0} root={1} hasDialog={2}" -f $s.Parsed, $s.RootPackage, $s.HasDialog) }
    $tests += [pscustomobject]@{ Name = '02_sample_notification_ready'; Pass = [bool]($s.IsNotification -and ($s.Status -eq 'ready')); Info = ("isNotification={0} status={1}" -f $s.IsNotification, $s.Status) }
    $tests += [pscustomobject]@{ Name = '03_sample_allow_bounds_center'; Pass = [bool]($s.AllowFound -and $s.AllowBoundsValid -and ($s.AllowBounds -eq '[589,2184][1068,2256]') -and ($s.AllowCenterX -eq 828) -and ($s.AllowCenterY -eq 2220)); Info = ("allowFound={0} bounds={1} center=({2},{3})" -f $s.AllowFound, $s.AllowBounds, $s.AllowCenterX, $s.AllowCenterY) }
    $tests += [pscustomobject]@{ Name = '04_sample_decision_allow'; Pass = [bool](($dAllow.Action -eq 'allow') -and ($dAllow.Status -eq 'ready')); Info = ("action={0} status={1}" -f $dAllow.Action, $dAllow.Status) }
    $tests += [pscustomobject]@{ Name = '05_foreground_mismatch_skip'; Pass = [bool](($dMismatch.Action -eq 'skip') -and ($dMismatch.Status -eq 'foreground_mismatch')); Info = ("action={0} status={1}" -f $dMismatch.Action, $dMismatch.Status) }
    $tests += [pscustomobject]@{ Name = '06_dialog_without_allow_skip'; Pass = [bool]((-not $sNoAllow.AllowFound) -and ($dNoAllow.Action -eq 'skip') -and ($dNoAllow.Status -eq 'present_without_allow')); Info = ("allowFound={0} action={1} status={2}" -f $sNoAllow.AllowFound, $dNoAllow.Action, $dNoAllow.Status) }
    $tests += [pscustomobject]@{ Name = '07_non_notification_permission_skip'; Pass = [bool]((-not $sOther.IsNotification) -and ($dOther.Action -eq 'skip') -and ($dOther.Status -eq 'non_notification')); Info = ("isNotification={0} action={1} status={2}" -f $sOther.IsNotification, $dOther.Action, $dOther.Status) }
    $tests += [pscustomobject]@{ Name = '08_root_package_mismatch_skip'; Pass = [bool]((-not $sWrongRoot.HasDialog) -and ($dWrongRoot.Action -eq 'skip') -and ($dWrongRoot.Status -eq 'no_permissioncontroller_dialog')); Info = ("root={0} hasDialog={1} action={2} status={3}" -f $sWrongRoot.RootPackage, $sWrongRoot.HasDialog, $dWrongRoot.Action, $dWrongRoot.Status) }
    $tests += [pscustomobject]@{ Name = '09_malformed_xml_skip'; Pass = [bool]((-not $sMalformed.Parsed) -and ($dMalformed.Action -eq 'skip') -and ($dMalformed.Status -eq 'parse_error') -and $dMalformed.Action -ne 'allow'); Info = ("parsed={0} action={1} status={2}" -f $sMalformed.Parsed, $dMalformed.Action, $dMalformed.Status) }
    $tests += [pscustomobject]@{ Name = '10_empty_xml_skip'; Pass = [bool]((-not $sEmpty.Parsed) -and ($dEmpty.Action -eq 'skip') -and ($dEmpty.Status -eq 'empty_xml')); Info = ("parsed={0} action={1} status={2}" -f $sEmpty.Parsed, $dEmpty.Action, $dEmpty.Status) }
    $tests += [pscustomobject]@{ Name = '11_allow_bounds_invalid_skip'; Pass = [bool]($sBadBounds.AllowFound -and (-not $sBadBounds.AllowBoundsValid) -and ($dBadBounds.Action -eq 'skip') -and ($dBadBounds.Status -eq 'allow_bounds_invalid')); Info = ("allowFound={0} boundsValid={1} action={2} status={3}" -f $sBadBounds.AllowFound, $sBadBounds.AllowBoundsValid, $dBadBounds.Action, $dBadBounds.Status) }
    $tests += [pscustomobject]@{ Name = '12_allow_disabled_skip'; Pass = [bool]((-not $sDisabled.AllowClickable) -and ($dDisabled.Action -eq 'skip') -and ($dDisabled.Status -eq 'allow_not_clickable')); Info = ("clickable={0} action={1} status={2}" -f $sDisabled.AllowClickable, $dDisabled.Action, $dDisabled.Status) }
    $fw1 = Get-FocusPackageFromWindowDump -Text $winDump
    $fw2 = Get-FocusPackageFromWindowDump -Text $winPcDump
    $tests += [pscustomobject]@{ Name = '13_focus_window_dump_last_match'; Pass = [bool](($fw1 -eq 'com.huawei.android.launcher') -and ($fw2 -eq $pc)); Info = ("anr_then_launcher={0} permissioncontroller={1}" -f $fw1, $fw2) }
    $fa = Get-FocusPackageFromActivityDump -Text $actDump
    $tests += [pscustomobject]@{ Name = '14_focus_activity_dump_parse'; Pass = [bool]($fa -eq $pc); Info = ("activity_focus={0}" -f $fa) }

    $sampleUrl = 'http://127.0.0.1:18766/files/p1-chain.bin?size=6291456&seed=7'
    $saTarget = @(Get-HarnessStartArgs -DeviceUrl $sampleUrl -TargetRef 'mediastore:downloads')
    $saTargetText = ($saTarget -join ' ')
    $saDefault = @(Get-HarnessStartArgs -DeviceUrl $sampleUrl -TargetRef '')
    $saDefaultText = ($saDefault -join ' ')
    $tests += [pscustomobject]@{ Name = '15_target_ref_extra_passed'; Pass = [bool](($saTargetText -match "--es xdP1Url 'http://127\.0\.0\.1:18766/files/p1-chain\.bin\?size=6291456&seed=7'") -and $saTargetText.Contains("--es xdP1Target 'mediastore:downloads'")); Info = ("args={0}" -f $saTargetText) }
    $tests += [pscustomobject]@{ Name = '16_target_ref_extra_omitted_when_empty'; Pass = [bool](($saDefaultText -match '--es xdP1Url') -and (-not $saDefaultText.Contains('xdP1Target'))); Info = ("args={0}" -f $saDefaultText) }

    $hashReqDefault = Get-ExpectedContentSha256Requirement -SizeBytes 6291456 -SeedValue 7
    $hashReqOther = Get-ExpectedContentSha256Requirement -SizeBytes 4194304 -SeedValue 7
    $tests += [pscustomobject]@{ Name = '17_default_expected_hash_string'; Pass = [bool](($hashReqDefault -eq $DefaultExpectedContentSha256) -and ($hashReqDefault -match '^[0-9A-F]{64}$') -and ($hashReqDefault -eq 'D65B2C1DF3CB7C8B5AAB9C61646E781A0EC1C80EF6762D3C9D793C7C6BF8B7BB') -and ($hashReqOther -eq '')); Info = ("hash={0}" -f $hashReqDefault) }

    $querySample = @'
Row: 0 _id=42, _display_name=p1-chain.bin, relative_path=Download/XDownload/, _size=6291456, _data=/storage/emulated/0/Download/XDownload/p1-chain.bin, is_pending=0
Row: 1 _id=43, _display_name=other.bin, relative_path=Download/XDownload/, _size=10, _data=/storage/emulated/0/Download/XDownload/other.bin, is_pending=0
'@
    $parsedRows = @(ConvertFrom-MediaStoreRows -Text $querySample)
    $selectedRows = @(Select-PublicMediaRows -Rows $parsedRows -PublicDirName 'p1-chain.bin' -RelDir 'Download/XDownload')
    $row0 = $selectedRows[0]
    $tests += [pscustomobject]@{ Name = '18_mediastore_query_parse_select'; Pass = [bool](($parsedRows.Count -eq 2) -and ($selectedRows.Count -eq 1) -and ((Get-RecordField $row0 '_id') -eq '42') -and ((Get-RecordField $row0 '_display_name') -eq 'p1-chain.bin') -and ((Get-RecordField $row0 'relative_path') -eq 'Download/XDownload/') -and ((Get-RecordField $row0 'size') -eq '6291456') -and ((Get-RecordField $row0 '_size') -eq '6291456') -and ((Get-RecordField $row0 '_data') -eq '/storage/emulated/0/Download/XDownload/p1-chain.bin')); Info = ("parsed={0} selected={1} row={2}" -f $parsedRows.Count, $selectedRows.Count, (Get-RecordField $row0 '_display_name')) }

    $pendingZero = Get-PublicMediaPendingState -Row $row0
    $pendingOneRow = @(ConvertFrom-MediaStoreRows -Text 'Row: 0 _id=44, _display_name=p1-chain.bin, relative_path=Download/XDownload/, _size=6291456, _data=/storage/emulated/0/Download/XDownload/p1-chain.bin, is_pending=1')[0]
    $pendingOne = Get-PublicMediaPendingState -Row $pendingOneRow
    $pendingUnknownRow = @(ConvertFrom-MediaStoreRows -Text 'Row: 0 _display_name=p1-chain.bin, relative_path=Download/XDownload/')[0]
    $pendingUnknown = Get-PublicMediaPendingState -Row $pendingUnknownRow
    $tests += [pscustomobject]@{ Name = '19_pending_state_parse'; Pass = [bool](($pendingZero -eq '0') -and ($pendingOne -eq '1') -and ($pendingUnknown -eq 'unknown')); Info = ("zero={0} one={1} unknown={2}" -f $pendingZero, $pendingOne, $pendingUnknown) }

    $dataPathGood = '/storage/emulated/0/Download/XDownload/p1-chain.bin'
    $candWithData = @(Resolve-PublicDownloadCandidates -DataPath $dataPathGood -PublicDirName 'p1-chain.bin' -RelDir 'Download/XDownload')
    $candNoData = @(Resolve-PublicDownloadCandidates -DataPath '' -PublicDirName 'p1-chain.bin' -RelDir 'Download/XDownload')
    $dataPathOk = Test-PublicDataPath -DataPath $dataPathGood -PublicDirName 'p1-chain.bin' -RelDir 'Download/XDownload'
    $dataPathBad = Test-PublicDataPath -DataPath '/data/user/0/cn.xdownload.mobile.dev/files/p1-chain.bin' -PublicDirName 'p1-chain.bin' -RelDir 'Download/XDownload'
    $tests += [pscustomobject]@{ Name = '20_public_path_resolution'; Pass = [bool](($candWithData.Count -eq 2) -and ($candWithData[0] -eq $dataPathGood) -and ($candWithData -contains '/sdcard/Download/XDownload/p1-chain.bin') -and ($candNoData.Count -eq 2) -and $dataPathOk -and (-not $dataPathBad)); Info = ("withData={0} noData={1} good={2} bad={3}" -f $candWithData.Count, $candNoData.Count, $dataPathOk, $dataPathBad) }

    $progressDump = @'
Notification List:
  NotificationRecord(0xabc pkg=cn.xdownload.mobile.dev user=UserHandle{0} id=1)
    android.title=下载中
    android.text=正在下载
Lights List:
'@
    $progressDumpNoHit = $progressDump.Replace('下载中', '已完成')
    $progressDumpSettingsOnly = @'
Notification List:
  NotificationRecord(0xabc pkg=com.example.other user=UserHandle{0} id=1)
    android.title=other
Lights List:
AppSettings:
  NotificationRecord(0xdef pkg=cn.xdownload.mobile.dev id=2)
    下载中
'@
    $progHit = Test-ProgressNotificationPresent -DumpText $progressDump -PackageName $appPkg
    $progMiss = Test-ProgressNotificationPresent -DumpText $progressDumpNoHit -PackageName $appPkg
    $progSettings = Test-ProgressNotificationPresent -DumpText $progressDumpSettingsOnly -PackageName $appPkg
    $tests += [pscustomobject]@{ Name = '21_progress_notification_active_only'; Pass = [bool]($progHit -and (-not $progMiss) -and (-not $progSettings)); Info = ("hit={0} miss={1} settingsOnly={2}" -f $progHit, $progMiss, $progSettings) }

    $pkgListSample = "package:cn.xdownload.mobile`r`npackage:cn.xdownload.mobile.dev`r`npackage:com.example.other`r`n"
    $xpkgs = @(Get-XDownloadPackagesFromList -Text $pkgListSample)
    $tests += [pscustomobject]@{ Name = '22_xdownload_package_filter'; Pass = [bool](($xpkgs.Count -eq 2) -and ($xpkgs -contains 'cn.xdownload.mobile') -and ($xpkgs -contains 'cn.xdownload.mobile.dev') -and (-not ($xpkgs -contains 'com.example.other'))); Info = ("packages={0}" -f ($xpkgs -join ',')) }

    # -------- H1: 私有落点只认直系 files/downloads/<name> --------
    $directPathHit = Test-PrivateTargetDirectPath -Path 'files/downloads/p1-chain.bin' -PublicDirName 'p1-chain.bin'
    $hostStagePathHit = Test-PrivateTargetDirectPath -Path 'files/downloads/.host-stage/stage-abc/p1-chain.bin' -PublicDirName 'p1-chain.bin'
    $nestedPathHit = Test-PrivateTargetDirectPath -Path 'files/downloads/sub/p1-chain.bin' -PublicDirName 'p1-chain.bin'
    $otherPathHit = Test-PrivateTargetDirectPath -Path 'files/other/p1-chain.bin' -PublicDirName 'p1-chain.bin'
    $probeYes = Test-PrivateTargetProbeResult -Text "yes`r`n" -ExitCode 0 -PublicDirName 'p1-chain.bin'
    $probeNo = Test-PrivateTargetProbeResult -Text "no`r`n" -ExitCode 0 -PublicDirName 'p1-chain.bin'
    $probeExit = Test-PrivateTargetProbeResult -Text "yes`r`n" -ExitCode 1 -PublicDirName 'p1-chain.bin'
    $tests += [pscustomobject]@{ Name = '23_private_direct_path_hit'; Pass = [bool]($directPathHit -and $probeYes -and (-not $probeExit)); Info = ("direct={0} probeYes={1} probeExit={2}" -f $directPathHit, $probeYes, $probeExit) }
    $tests += [pscustomobject]@{ Name = '24_private_host_stage_not_hit'; Pass = [bool]((-not $hostStagePathHit) -and (-not $nestedPathHit) -and (-not $otherPathHit) -and (-not $probeNo)); Info = ("hostStage={0} nested={1} other={2} probeNo={3}" -f $hostStagePathHit, $nestedPathHit, $otherPathHit, $probeNo) }

    # -------- M1: 公共目标三证齐全，缺失/未知/非 0 均不 PASS --------
    $expectedTestSha = $DefaultExpectedContentSha256
    $pubValid = Get-PublicTargetCriteriaResult -QueryExitCode 0 -RowCount 1 -PendingState '0' -PendingConfirmedBy 'content_query' -FileSha256 $expectedTestSha -FileShaMethod 'sha256sum' -ExpectedSha256 $expectedTestSha -VisiblePath '/sdcard/Download/XDownload/p1-chain.bin' -SizeField '6291456' -ExpectedSize 6291456 -PrivatePresent $false
    $pubRowMissing = Get-PublicTargetCriteriaResult -QueryExitCode 0 -RowCount 0 -PendingState 'unknown' -ExpectedSha256 $expectedTestSha -VisiblePath '' -SizeField '' -ExpectedSize 6291456 -PrivatePresent $false
    $pubQueryFailed = Get-PublicTargetCriteriaResult -QueryExitCode 7 -RowCount 0 -PendingState 'unknown' -ExpectedSha256 $expectedTestSha -VisiblePath '/sdcard/Download/XDownload/p1-chain.bin' -FileSha256 $expectedTestSha -FileShaMethod 'sha256sum' -SizeField '' -ExpectedSize 6291456 -PrivatePresent $false
    $pubPendingOne = Get-PublicTargetCriteriaResult -QueryExitCode 0 -RowCount 1 -PendingState '1' -PendingConfirmedBy 'content_query' -FileSha256 $expectedTestSha -FileShaMethod 'sha256sum' -ExpectedSha256 $expectedTestSha -VisiblePath '/sdcard/Download/XDownload/p1-chain.bin' -SizeField '6291456' -ExpectedSize 6291456 -PrivatePresent $false
    $pubPendingUnknown = Get-PublicTargetCriteriaResult -QueryExitCode 0 -RowCount 1 -PendingState 'unknown' -FileSha256 $expectedTestSha -FileShaMethod 'sha256sum' -ExpectedSha256 $expectedTestSha -VisiblePath '/sdcard/Download/XDownload/p1-chain.bin' -SizeField '6291456' -ExpectedSize 6291456 -PrivatePresent $false
    $pubShaBad = Get-PublicTargetCriteriaResult -QueryExitCode 0 -RowCount 1 -PendingState '0' -PendingConfirmedBy 'content_query' -FileSha256 ('0' * 64) -FileShaMethod 'sha256sum' -ExpectedSha256 $expectedTestSha -VisiblePath '/sdcard/Download/XDownload/p1-chain.bin' -SizeField '6291456' -ExpectedSize 6291456 -PrivatePresent $false
    $pubPrivateHit = Get-PublicTargetCriteriaResult -QueryExitCode 0 -RowCount 1 -PendingState '0' -PendingConfirmedBy 'content_query' -FileSha256 $expectedTestSha -FileShaMethod 'sha256sum' -ExpectedSha256 $expectedTestSha -VisiblePath '/sdcard/Download/XDownload/p1-chain.bin' -SizeField '6291456' -ExpectedSize 6291456 -PrivatePresent $true
    $tests += [pscustomobject]@{ Name = '25_public_criteria_valid_three_proofs'; Pass = [bool]($pubValid.Pass -and ($pubValid.Status -eq 'PASS') -and ($pubValid.Criteria.Count -eq 0)); Info = ("pass={0} status={1}" -f $pubValid.Pass, $pubValid.Status) }
    $tests += [pscustomobject]@{ Name = '26_public_criteria_row_missing_fails'; Pass = [bool](((-not $pubRowMissing.Pass) -and ($pubRowMissing.Criteria -contains 'public_media_row_missing'))); Info = ("pass={0} criteria={1}" -f $pubRowMissing.Pass, ($pubRowMissing.Criteria -join ',')) }
    $tests += [pscustomobject]@{ Name = '27_public_criteria_query_failed_fails'; Pass = [bool](((-not $pubQueryFailed.Pass) -and ($pubQueryFailed.Criteria -contains 'public_media_query_failed_exit=7') -and ($pubQueryFailed.Criteria -contains 'public_media_row_missing'))); Info = ("pass={0} criteria={1}" -f $pubQueryFailed.Pass, ($pubQueryFailed.Criteria -join ',')) }
    $tests += [pscustomobject]@{ Name = '28_public_criteria_pending_nonzero_fails'; Pass = [bool](((-not $pubPendingOne.Pass) -and ($pubPendingOne.Criteria -contains 'public_media_is_pending_1'))); Info = ("pass={0} criteria={1}" -f $pubPendingOne.Pass, ($pubPendingOne.Criteria -join ',')) }
    $tests += [pscustomobject]@{ Name = '29_public_criteria_pending_unknown_fails'; Pass = [bool](((-not $pubPendingUnknown.Pass) -and ($pubPendingUnknown.Criteria -contains 'public_is_pending_unverified'))); Info = ("pass={0} criteria={1}" -f $pubPendingUnknown.Pass, ($pubPendingUnknown.Criteria -join ',')) }
    $tests += [pscustomobject]@{ Name = '30_public_criteria_sha_mismatch_fails'; Pass = [bool](((-not $pubShaBad.Pass) -and ($pubShaBad.Criteria -contains 'public_file_sha256_mismatch'))); Info = ("pass={0} criteria={1}" -f $pubShaBad.Pass, ($pubShaBad.Criteria -join ',')) }
    $tests += [pscustomobject]@{ Name = '31_public_criteria_private_hit_fails'; Pass = [bool](((-not $pubPrivateHit.Pass) -and ($pubPrivateHit.Criteria -contains 'private_dir_contains_public_file'))); Info = ("pass={0} criteria={1}" -f $pubPrivateHit.Pass, ($pubPrivateHit.Criteria -join ',')) }

    # -------- M2: 公共行等待观察状态与轮询节奏 --------
    $waitRowMissing = Get-PublicPublishObservationStatus -RowFound $false -PendingState 'unknown' -FileSha256 '' -ExpectedSha256 $expectedTestSha -FileVisible $false
    $waitPendingOne = Get-PublicPublishObservationStatus -RowFound $true -PendingState '1' -FileSha256 $expectedTestSha -ExpectedSha256 $expectedTestSha -FileVisible $true
    $waitPendingUnknown = Get-PublicPublishObservationStatus -RowFound $true -PendingState 'unknown' -FileSha256 $expectedTestSha -ExpectedSha256 $expectedTestSha -FileVisible $true
    $waitShaBad = Get-PublicPublishObservationStatus -RowFound $true -PendingState '0' -FileSha256 ('0' * 64) -ExpectedSha256 $expectedTestSha -FileVisible $true
    $waitReady = Get-PublicPublishObservationStatus -RowFound $true -PendingState '0' -FileSha256 $expectedTestSha -ExpectedSha256 $expectedTestSha -FileVisible $true
    $tests += [pscustomobject]@{ Name = '32_public_wait_observation_states'; Pass = [bool](((-not $waitRowMissing.Complete) -and ($waitRowMissing.Reason -eq 'public_media_row_missing')) -and ((-not $waitPendingOne.Complete) -and ($waitPendingOne.Reason -eq 'public_media_is_pending_1')) -and ((-not $waitPendingUnknown.Complete) -and ($waitPendingUnknown.Reason -eq 'public_is_pending_unverified')) -and ((-not $waitShaBad.Complete) -and ($waitShaBad.Reason -eq 'public_file_sha256_mismatch')) -and $waitReady.Complete -and ($waitReady.Reason -eq 'ready')); Info = ("missing={0} pending1={1} unknown={2} shaBad={3} ready={4}" -f $waitRowMissing.Reason, $waitPendingOne.Reason, $waitPendingUnknown.Reason, $waitShaBad.Reason, $waitReady.Reason) }
    $pollStart = Get-PublicPollAttemptDecision -ElapsedMs 0 -IntervalMs 500 -TimeoutMs 15000 -Complete $false
    $pollDone = Get-PublicPollAttemptDecision -ElapsedMs 1000 -IntervalMs 500 -TimeoutMs 15000 -Complete $true
    $pollNear = Get-PublicPollAttemptDecision -ElapsedMs 14900 -IntervalMs 500 -TimeoutMs 15000 -Complete $false
    $pollTimeout = Get-PublicPollAttemptDecision -ElapsedMs 15000 -IntervalMs 500 -TimeoutMs 15000 -Complete $false
    $tests += [pscustomobject]@{ Name = '33_public_poll_interval_timeout'; Pass = [bool](((-not $pollStart.Done) -and ($pollStart.WaitMs -eq 500)) -and $pollDone.Done -and (-not $pollDone.TimedOut) -and ((-not $pollNear.Done) -and ($pollNear.WaitMs -eq 100)) -and ($pollTimeout.Done -and $pollTimeout.TimedOut)); Info = ("start={0}/{1} done={2} near={3}/{4} timeout={5}/{6}" -f $pollStart.Done, $pollStart.WaitMs, $pollDone.Done, $pollNear.Done, $pollNear.WaitMs, $pollTimeout.Done, $pollTimeout.TimedOut) }

    # -------- M3/M4: 预检失败归因与 reverse 预存映射判断 --------
    $outPre = Get-FailureOutcome -Stage 'preflight'
    $outHostPre = Get-FailureOutcome -Stage 'hostpreflight'
    $outRun = Get-FailureOutcome -Stage 'run'
    $fixPort = Get-FixturePreflightAbortReason -PortBusy $true -HealthOk $true -ProcessExited $false
    $fixExit = Get-FixturePreflightAbortReason -PortBusy $false -HealthOk $false -ProcessExited $true
    $fixHealth = Get-FixturePreflightAbortReason -PortBusy $false -HealthOk $false -ProcessExited $false
    $fixOk = Get-FixturePreflightAbortReason -PortBusy $false -HealthOk $true -ProcessExited $false
    $tests += [pscustomobject]@{ Name = '34_preflight_failure_outcome_abort'; Pass = [bool](($outPre.Result -eq 'ABORT') -and ($outPre.ExitCode -eq 2) -and ($outHostPre.Result -eq 'ABORT') -and ($outHostPre.ExitCode -eq 2) -and ($outRun.Result -eq 'FAIL') -and ($outRun.ExitCode -eq 1) -and ($fixPort -eq 'port_in_use') -and ($fixExit -eq 'fixture_process_exited') -and ($fixHealth -eq 'fixture_server_not_ready') -and ($fixOk -eq '')); Info = ("pre={0}/{1} hostpre={2}/{3} run={4}/{5} fix={6},{7},{8},{9}" -f $outPre.Result, $outPre.ExitCode, $outHostPre.Result, $outHostPre.ExitCode, $outRun.Result, $outRun.ExitCode, $fixPort, $fixExit, $fixHealth, $fixOk) }
    $revListSample = "host-17 tcp:18766 tcp:18766`r`nhost-18 tcp:18767 tcp:18767"
    $revExisting = Test-ReversePortPresent -ListText $revListSample -Port 18766
    $revOther = Test-ReversePortPresent -ListText $revListSample -Port 18768
    $revEmpty = Test-ReversePortPresent -ListText '' -Port 18766
    $revPreBlock = Get-ReverseAddPrecheck -ListText $revListSample -Port 18766 -ListExitCode 0
    $revPreAllow = Get-ReverseAddPrecheck -ListText $revListSample -Port 18768 -ListExitCode 0
    $revPreErr = Get-ReverseAddPrecheck -ListText '' -Port 18766 -ListExitCode 1
    $tests += [pscustomobject]@{ Name = '35_reverse_port_precheck'; Pass = [bool]($revExisting -and (-not $revOther) -and (-not $revEmpty) -and ((-not $revPreBlock.Allowed) -and ($revPreBlock.Reason -eq 'reverse_port_in_use:tcp:18766')) -and $revPreAllow.Allowed -and ((-not $revPreErr.Allowed) -and ($revPreErr.Reason -eq 'reverse_list_failed_exit=1'))); Info = ("existing={0} other={1} empty={2} block={3}/{4} allow={5} err={6}/{7}" -f $revExisting, $revOther, $revEmpty, $revPreBlock.Allowed, $revPreBlock.Reason, $revPreAllow.Allowed, $revPreErr.Allowed, $revPreErr.Reason) }

    # -------- M5: 通知权限与 hostops 主链分离 --------
    $pkgGrantedDump = "android.permission.POST_NOTIFICATIONS: granted=true`r`n"
    $pkgDeniedDump = "android.permission.POST_NOTIFICATIONS: granted=false`r`n"
    $notifBlockedDump = @'
AggregatedStats{
  key='cn.xdownload.mobile.dev',
  numEnqueuedByApp=2,
  numPostedByApp=0,
  numUpdatedByApp=0,
  numRemovedByApp=0,
  numBlocked=2,
  numWithActions=0
}
'@
    $notifClearDump = $notifBlockedDump.Replace('numBlocked=2', 'numBlocked=0')
    $permBlocked = Get-NotificationPermissionAssessment -Sdk 31 -PackageDumpText $pkgGrantedDump -NotificationDumpText $notifBlockedDump -PermissionDialogOutcome 'not_found' -PackageName $appPkg
    $permAllowed = Get-NotificationPermissionAssessment -Sdk 31 -PackageDumpText $pkgGrantedDump -NotificationDumpText $notifBlockedDump -PermissionDialogOutcome 'allowed' -PackageName $appPkg
    $permDenied = Get-NotificationPermissionAssessment -Sdk 33 -PackageDumpText $pkgDeniedDump -NotificationDumpText '' -PermissionDialogOutcome 'not_found' -PackageName $appPkg
    $permClear = Get-NotificationPermissionAssessment -Sdk 31 -PackageDumpText $pkgGrantedDump -NotificationDumpText $notifClearDump -PermissionDialogOutcome 'not_found' -PackageName $appPkg
    $notifUnverified = Get-CompletionNotificationStatus -Found $false -PermissionGranted $permBlocked.EffectiveGranted
    $notifFail = Get-CompletionNotificationStatus -Found $false -PermissionGranted $permAllowed.EffectiveGranted
    $notifPass = Get-CompletionNotificationStatus -Found $true -PermissionGranted $permDenied.EffectiveGranted
    $tests += [pscustomobject]@{ Name = '36_notification_permission_blocked_unverified'; Pass = [bool](((-not $permBlocked.EffectiveGranted) -and $permBlocked.BlockedEvidence -and ($notifUnverified.Status -eq 'UNVERIFIED(permission)') -and (-not $notifUnverified.IsFailure))); Info = ("effective={0} blocked={1} status={2} failure={3}" -f $permBlocked.EffectiveGranted, $permBlocked.BlockedEvidence, $notifUnverified.Status, $notifUnverified.IsFailure) }
    $tests += [pscustomobject]@{ Name = '37_notification_permission_granted_missing_fails'; Pass = [bool]($permAllowed.EffectiveGranted -and $permClear.EffectiveGranted -and ($notifFail.Status -eq 'FAIL') -and $notifFail.IsFailure -and ($notifPass.Status -eq 'PASS')); Info = ("allowed={0} clear={1} missingStatus={2} failure={3} foundStatus={4}" -f $permAllowed.EffectiveGranted, $permClear.EffectiveGranted, $notifFail.Status, $notifFail.IsFailure, $notifPass.Status) }
    $tests += [pscustomobject]@{ Name = '38_notification_permission_pkg_denied_unverified'; Pass = [bool](((-not $permDenied.EffectiveGranted) -and ($permDenied.PackageGranted -eq 'false'))); Info = ("effective={0} packageGranted={1}" -f $permDenied.EffectiveGranted, $permDenied.PackageGranted) }

    # -------- 39: 设备实证格式（_size=）解析 + size/_size 互映射 --------
    $sizeSample = @'
Row: 0 _id=800, _display_name=p1-chain.bin, relative_path=Download/XDownload/, _size=6291456, _data=/storage/emulated/0/Download/XDownload/p1-chain.bin, is_pending=0
Row: 1 _id=802, _display_name=other (1).apk, relative_path=Download/XDownload/, _size=10, _data=/storage/emulated/0/Download/XDownload/other (1).apk, is_pending=0
'@
    $sizeRows = @(ConvertFrom-MediaStoreRows -Text $sizeSample)
    $sizeSel = @(Select-PublicMediaRows -Rows $sizeRows -PublicDirName 'p1-chain.bin' -RelDir 'Download/XDownload')
    $sizeRow0 = $sizeSel[0]
    $sizeOk = [bool](($sizeRows.Count -eq 2) -and ($sizeSel.Count -eq 1) -and ((Get-RecordField $sizeRow0 '_size') -eq '6291456') -and ((Get-RecordField $sizeRow0 'size') -eq '6291456') -and ((Get-MediaStoreRowSize $sizeRow0) -eq '6291456') -and ((Get-RecordField $sizeRow0 '_id') -eq '800') -and ((Get-RecordField $sizeRow0 '_display_name') -eq 'p1-chain.bin') -and ((Get-RecordField $sizeRow0 'relative_path') -eq 'Download/XDownload/') -and ((Get-RecordField $sizeRow0 '_data') -eq '/storage/emulated/0/Download/XDownload/p1-chain.bin') -and ((Get-PublicMediaPendingState -Row $sizeRow0) -eq '0'))
    $legacyRow = @(ConvertFrom-MediaStoreRows -Text 'Row: 0 _id=45, _display_name=p1-chain.bin, relative_path=Download/XDownload/, size=6291456, _data=/storage/emulated/0/Download/XDownload/p1-chain.bin, is_pending=0')[0]
    $legacyOk = [bool](((Get-RecordField $legacyRow 'size') -eq '6291456') -and ((Get-RecordField $legacyRow '_size') -eq '6291456') -and ((Get-MediaStoreRowSize $legacyRow) -eq '6291456'))
    $tests += [pscustomobject]@{ Name = '39_mediastore_underscore_size_parse'; Pass = [bool]($sizeOk -and $legacyOk); Info = ("rows={0} selected={1} size={2} _size={3} legacy={4}" -f $sizeRows.Count, $sizeSel.Count, (Get-RecordField $sizeRow0 'size'), (Get-RecordField $sizeRow0 '_size'), $legacyOk) }

    # -------- 40: 投影固定 _size；旧 size 投影不合法/不用于查询 --------
    $projWith = Get-MediaStoreDownloadsProjection
    $projWithout = Get-MediaStoreDownloadsProjection -WithoutPending
    $projWithOk = Test-MediaStoreProjectionValid -Projection $projWith
    $projWithoutOk = Test-MediaStoreProjectionValid -Projection $projWithout
    $oldProjOk = Test-MediaStoreProjectionValid -Projection '_id:_display_name:relative_path:size:_data:is_pending'
    $oldProjNoPendingOk = Test-MediaStoreProjectionValid -Projection '_id:_display_name:relative_path:size:_data'
    $pendingOnlyOk = Test-MediaStoreProjectionValid -Projection '_id:is_pending'
    $projPass = [bool](($projWith -eq '_id:_display_name:relative_path:_size:_data:is_pending') -and ($projWithout -eq '_id:_display_name:relative_path:_size:_data') -and $projWithOk -and $projWithoutOk -and (-not $oldProjOk) -and (-not $oldProjNoPendingOk) -and $pendingOnlyOk)
    $tests += [pscustomobject]@{ Name = '40_projection_uses_underscore_size_rejects_legacy'; Pass = $projPass; Info = ("with={0} without={1} valid={2}/{3} oldValid={4}/{5} pendingOnly={6}" -f $projWith, $projWithout, $projWithOk, $projWithoutOk, $oldProjOk, $oldProjNoPendingOk, $pendingOnlyOk) }

    # -------- 41: 无行/空结果不报错；provider 错误文本即使 exit=0 仍判失败 --------
    $emptyFailure = Get-MediaStoreQueryFailureReason -Text '' -ExitCode 0 -Projection $projWithout
    $blankFailure = Get-MediaStoreQueryFailureReason -Text "`r`n" -ExitCode 0 -Projection $projWithout
    $sampleFailure = Get-MediaStoreQueryFailureReason -Text $sizeSample -ExitCode 0 -Projection $projWithout
    $providerErrText = "Error while accessing provider:media`njava.lang.IllegalArgumentException: Invalid column size`n"
    $providerFailure = Get-MediaStoreQueryFailureReason -Text $providerErrText -ExitCode 0 -Projection $projWithout
    $exitFailure = Get-MediaStoreQueryFailureReason -Text $sizeSample -ExitCode 7 -Projection $projWithout
    $emptyRows = @(ConvertFrom-MediaStoreRows -Text '')
    $emptySelected = @(Select-PublicMediaRows -Rows $emptyRows -PublicDirName 'p1-chain.bin' -RelDir 'Download/XDownload')
    $queryFailPass = [bool](($emptyFailure -eq '') -and ($blankFailure -eq '') -and ($sampleFailure -eq '') -and ($providerFailure -match 'Invalid column size') -and ($exitFailure -match '^query_exit=7') -and ($emptyRows.Count -eq 0) -and ($emptySelected.Count -eq 0))
    $tests += [pscustomobject]@{ Name = '41_preclean_empty_query_no_error_provider_error_detected'; Pass = $queryFailPass; Info = ("empty={0} blank={1} sample={2} provider={3} exit={4} rows={5}" -f $emptyFailure, $blankFailure, $sampleFailure, $providerFailure, $exitFailure, $emptyRows.Count) }

    # -------- 42: is_pending 未知 -> UNVERIFIED（仍不 PASS） --------
    $pendingUnknownView = $pubPendingUnknown
    $pendingUnknownPass = [bool](((-not $pendingUnknownView.Pass) -and ($pendingUnknownView.Criteria -contains 'public_is_pending_unverified') -and ($pendingUnknownView.PendingVerification -eq 'UNVERIFIED')) -and ($pubPendingOne.PendingVerification -eq 'CONFIRMED') -and ($pubValid.PendingVerification -eq 'CONFIRMED'))
    $tests += [pscustomobject]@{ Name = '42_pending_unknown_unverified_not_pass'; Pass = $pendingUnknownPass; Info = ("pass={0} criteria={1} pendingVerification={2} validVerification={3}" -f $pendingUnknownView.Pass, ($pendingUnknownView.Criteria -join ','), $pendingUnknownView.PendingVerification, $pubValid.PendingVerification) }

    # -------- 43: 主投影 -> 无 is_pending 回退的明确分步 --------
    $decPrimary = Get-MediaStoreProjectionDecision -PrimaryQueryOk $true
    $decFallback = Get-MediaStoreProjectionDecision -PrimaryQueryOk $false -FallbackQueryOk $true
    $decFailed = Get-MediaStoreProjectionDecision -PrimaryQueryOk $false -FallbackQueryOk $false
    $decPass = [bool](((-not $decPrimary.UseFallback) -and ($decPrimary.ProjectionStep -eq 'primary') -and $decPrimary.QueryOk) -and ($decFallback.UseFallback -and ($decFallback.ProjectionStep -eq 'fallback_without_is_pending') -and $decFallback.QueryOk) -and ($decFailed.UseFallback -and ($decFailed.ProjectionStep -eq 'fallback_without_is_pending_failed') -and (-not $decFailed.QueryOk)))
    $tests += [pscustomobject]@{ Name = '43_projection_stepwise_fallback_decision'; Pass = $decPass; Info = ("primary={0}/{1}/{2} fallback={3}/{4}/{5} failed={6}/{7}/{8}" -f $decPrimary.UseFallback, $decPrimary.ProjectionStep, $decPrimary.QueryOk, $decFallback.UseFallback, $decFallback.ProjectionStep, $decFallback.QueryOk, $decFailed.UseFallback, $decFailed.ProjectionStep, $decFailed.QueryOk) }

    # -------- 44: 最新链状态解析（仅 downloading 才尝试抓进度通知） --------
    $chainSample1 = "1797738973223 trigger - none 0 0 0 url=x`n1797738974167 snapshot c677598f28f90430 downloading 0 6291456 0 rev=2`n1797738975691 snapshot c677598f28f90430 paused 490207 6291456 490207 rev=4`n"
    $chainSample2 = "1797738973223 trigger - none 0 0 0 url=x`n1797738978175 snapshot c677598f28f90430 downloading 490207 6291456 490207 rev=6`n"
    $chainSample3 = "1797738988189 PASS c677598f28f90430 completed 6291456 6291456 0 all_checks_ok`n"
    $st1 = Get-LastChainTaskState -Text $chainSample1
    $st2 = Get-LastChainTaskState -Text $chainSample2
    $st3 = Get-LastChainTaskState -Text $chainSample3
    $stEmpty = Get-LastChainTaskState -Text ''
    $tests += [pscustomobject]@{ Name = '44_last_chain_state_parse'; Pass = [bool](($st1 -eq 'paused') -and ($st2 -eq 'downloading') -and ($st3 -eq 'completed') -and ($stEmpty -eq '')); Info = ("paused={0} downloading={1} terminal={2} empty={3}" -f $st1, $st2, $st3, $stEmpty) }

    # -------- 45: 进度通知重试决策（命中停；上限停；离开 downloading 停；其余继续） --------
    $pdHit = Get-ProgressCaptureDecision -Hit $true -Attempt 2 -MaxAttempts 12 -StillDownloading $true
    $pdRetry = Get-ProgressCaptureDecision -Hit $false -Attempt 1 -MaxAttempts 12 -StillDownloading $true
    $pdMax = Get-ProgressCaptureDecision -Hit $false -Attempt 12 -MaxAttempts 12 -StillDownloading $true
    $pdEnded = Get-ProgressCaptureDecision -Hit $false -Attempt 3 -MaxAttempts 12 -StillDownloading $false
    $pdPass = [bool](((-not $pdHit.Continue) -and ($pdHit.Status -eq 'hit')) -and ($pdRetry.Continue -and ($pdRetry.Reason -eq 'retry_within_downloading')) -and ((-not $pdMax.Continue) -and ($pdMax.Reason -eq 'attempt_limit')) -and ((-not $pdEnded.Continue) -and ($pdEnded.Reason -eq 'download_phase_ended')))
    $tests += [pscustomobject]@{ Name = '45_progress_capture_retry_decision'; Pass = $pdPass; Info = ("hit={0} retry={1} max={2} ended={3}" -f $pdHit.Reason, $pdRetry.Reason, $pdMax.Reason, $pdEnded.Reason) }

    # -------- 46: 进度通知观察（活动 dev 记录 + 关键字；静态文案/仅 AppSettings/无 dev 记录不命中） --------
    $progStaticDump = @'
Notification List:
  NotificationRecord(0xabc: pkg=cn.xdownload.mobile.dev user=UserHandle{0} id=1: Notification(channel=xd_engine))
    android.text=String (下载引擎运行中)
  NotificationRecord(0xabd: pkg=cn.xdownload.mobile.dev user=UserHandle{0} id=2: Notification(channel=xd_tasks))
    android.title=String (p1-chain.bin)
    android.text=String (下载完成)
Lights List:
'@
    $progEnDump = @'
Notification List:
  NotificationRecord(0xabc: pkg=cn.xdownload.mobile.dev user=UserHandle{0} id=1: Notification(channel=xd_engine))
    android.text=String (Downloading · 1 tasks · 512 KB/s)
Lights List:
'@
    $obsHit = Get-ProgressNotificationObservation -DumpText $progressDump -PackageName $appPkg
    $obsNoDev = Get-ProgressNotificationObservation -DumpText $progressDumpNoHit -PackageName $appPkg
    $obsStatic = Get-ProgressNotificationObservation -DumpText $progStaticDump -PackageName $appPkg
    $obsEn = Get-ProgressNotificationObservation -DumpText $progEnDump -PackageName $appPkg
    $obsSettings = Get-ProgressNotificationObservation -DumpText $progressDumpSettingsOnly -PackageName $appPkg
    $obsPass = [bool]($obsHit.Hit -and ($obsHit.DevRecordCount -eq 1) -and $obsHit.HasKeyword -and (-not $obsNoDev.Hit) -and (-not $obsStatic.Hit) -and ($obsStatic.DevRecordCount -eq 2) -and $obsEn.Hit -and (-not $obsSettings.Hit) -and ($obsSettings.DevRecordCount -eq 0))
    $tests += [pscustomobject]@{ Name = '46_progress_observation_active_dev_keyword'; Pass = $obsPass; Info = ("hit={0}/{1} noKeyword={2} static={3}/{4} en={5} settings={6}/{7}" -f $obsHit.Hit, $obsHit.DevRecordCount, $obsNoDev.Hit, $obsStatic.Hit, $obsStatic.DevRecordCount, $obsEn.Hit, $obsSettings.Hit, $obsSettings.DevRecordCount) }

    # -------- 47: R5 进度通知命中时提取正文文本与记录 id --------
    $progDetailDump = @'
Notification List:
  NotificationRecord(0x01a6a23e: pkg=cn.xdownload.mobile.dev user=UserHandle{0} id=1480851457 tag=null importance=2 key=0|cn.xdownload.mobile.dev|1480851457|null|10345: Notification(channel=xd_engine))
      extras={
        android.title=String (XDownload 下载器)
        android.text=String (下载中 · 1 个任务 · 512 KB/s)
      }
Lights List:
'@
    $obsDetail = Get-ProgressNotificationObservation -DumpText $progDetailDump -PackageName $appPkg
    $obsDetailPass = [bool]($obsDetail.Hit -and ($obsDetail.RecordId -eq '1480851457') -and ($obsDetail.Text -eq '下载中 · 1 个任务 · 512 KB/s') -and ($obsDetail.Title -eq 'XDownload 下载器') -and ($obsStatic.RecordId -eq '') -and ($obsStatic.Text -eq ''))
    $tests += [pscustomobject]@{ Name = '47_progress_observation_extracts_text_and_id'; Pass = $obsDetailPass; Info = ("hit={0} record_id={1} text={2} title={3}" -f $obsDetail.Hit, $obsDetail.RecordId, $obsDetail.Text, $obsDetail.Title) }

    # -------- 48: R6a pending 可见性观测字段（0 行/查询失败/pending 行可见） --------
    $lsPendingSample = "-rw-rw---- 1 u0_a123 media_rw 6291456 2026-12-20 12:00 p1-chain.bin`r`n"
    $pendingRowSample = @'
Row: 0 _id=900, _display_name=p1-chain.bin, relative_path=Download/XDownload/, _size=6291456, _data=/storage/emulated/0/Download/XDownload/p1-chain.bin, is_pending=1
'@
    $pvEmpty = Get-PendingVisibilityObservation -QueryOk $true -QueryExitCode 0 -Rows @() -Projection (Get-MediaStoreDownloadsProjection) -LsExitCode 0 -LsText $lsPendingSample -PublicDirName 'p1-chain.bin' -RelDir 'Download/XDownload' -ObservedAt 't0'
    $pvFail = Get-PendingVisibilityObservation -QueryOk $false -QueryExitCode 0 -FailureDetail 'provider_error=java.lang.IllegalArgumentException: Invalid column x' -Rows @() -Projection (Get-MediaStoreDownloadsProjection) -LsExitCode 1 -LsText '' -PublicDirName 'p1-chain.bin' -RelDir 'Download/XDownload' -ObservedAt 't1'
    $pvPending = Get-PendingVisibilityObservation -QueryOk $true -QueryExitCode 0 -Rows @(ConvertFrom-MediaStoreRows -Text $pendingRowSample) -Projection (Get-MediaStoreDownloadsProjection) -LsExitCode 0 -LsText $lsPendingSample -PublicDirName 'p1-chain.bin' -RelDir 'Download/XDownload' -ObservedAt 't2'
    $pvPass = [bool](($pvEmpty.queryOk -and ($pvEmpty.status -eq 'no_p1_chain_row') -and ($pvEmpty.rows -eq 0) -and ($pvEmpty.p1ChainRows -eq 0) -and (-not $pvEmpty.pendingSeen) -and $pvEmpty.visible -and ($pvEmpty.projection -eq '_id:_display_name:relative_path:_size:_data:is_pending')) -and ((-not $pvFail.queryOk) -and ($pvFail.status -eq 'query_failed') -and ($pvFail.failureDetail -match 'Invalid column')) -and (($pvPending.p1ChainRows -eq 1) -and $pvPending.pendingSeen -and ($pvPending.status -eq 'p1_chain_row_visible')))
    $tests += [pscustomobject]@{ Name = '48_r6a_pending_visibility_observation_fields'; Pass = $pvPass; Info = ("empty={0}/{1}/visible={2} fail={3}/{4} pending={5}/pendingSeen={6}" -f $pvEmpty.status, $pvEmpty.rows, $pvEmpty.visible, $pvFail.status, (-not $pvFail.queryOk), $pvPending.p1ChainRows, $pvPending.pendingSeen) }

    # -------- 49: R6b 同名变体行判定（原始名/系统改名 (N)/排除其它名与其它目录） --------
    $variantSample = @'
Row: 0 _id=800, _display_name=p1-chain.bin, relative_path=Download/XDownload/, _size=6291456, _data=/storage/emulated/0/Download/XDownload/p1-chain.bin, is_pending=0
Row: 1 _id=805, _display_name=p1-chain (1).bin, relative_path=Download/XDownload/, _size=6291456, _data=/storage/emulated/0/Download/XDownload/p1-chain (1).bin, is_pending=0
Row: 2 _id=806, _display_name=p1-chain (12).bin, relative_path=Download/XDownload/, _size=6291456, _data=/storage/emulated/0/Download/XDownload/p1-chain (12).bin, is_pending=0
Row: 3 _id=807, _display_name=other.bin, relative_path=Download/XDownload/, _size=10, _data=/storage/emulated/0/Download/XDownload/other.bin, is_pending=0
Row: 4 _id=808, _display_name=p1-chain (1).apk, relative_path=Download/XDownload/, _size=10, _data=/storage/emulated/0/Download/XDownload/p1-chain (1).apk, is_pending=0
Row: 5 _id=809, _display_name=p1-chain.bin, relative_path=Download/Other/, _size=10, _data=/storage/emulated/0/Download/Other/p1-chain.bin, is_pending=0
'@
    $variantRows = @(ConvertFrom-MediaStoreRows -Text $variantSample)
    $variantSel = @(Select-PublicMediaRows -Rows $variantRows -PublicDirName 'p1-chain.bin' -RelDir 'Download/XDownload' -IncludeSameNameVariants)
    $variantExactSel = @(Select-PublicMediaRows -Rows $variantRows -PublicDirName 'p1-chain.bin' -RelDir 'Download/XDownload')
    $variantPass = [bool](($variantSel.Count -eq 3) -and ($variantExactSel.Count -eq 1) -and (Test-SameNameVariant -Name 'p1-chain (1).bin' -PublicDirName 'p1-chain.bin') -and (Test-SameNameVariant -Name 'p1-chain (12).bin' -PublicDirName 'p1-chain.bin') -and (-not (Test-SameNameVariant -Name 'p1-chain (x).bin' -PublicDirName 'p1-chain.bin')) -and (-not (Test-SameNameVariant -Name 'p1-chain (1).apk' -PublicDirName 'p1-chain.bin')) -and (-not (Test-SameNameVariant -Name 'prefix-p1-chain (1).bin' -PublicDirName 'p1-chain.bin')))
    $tests += [pscustomobject]@{ Name = '49_r6b_same_name_variant_row_matching'; Pass = $variantPass; Info = ("variants={0} exact={1} names={2}" -f $variantSel.Count, $variantExactSel.Count, (@($variantSel | ForEach-Object { Get-RecordField $_ '_display_name' }) -join ',')) }

    # -------- 50: R6b 同名第二次运行判据（PASS 与各类 FAIL） --------
    $snOrig = [pscustomobject]@{ id = '800'; display_name = 'p1-chain.bin'; is_pending = '0'; size = '6291456'; data = '/storage/emulated/0/Download/XDownload/p1-chain.bin'; path = '/storage/emulated/0/Download/XDownload/p1-chain.bin'; sha256 = $expectedTestSha; sha256Method = 'sha256sum' }
    $snRen = [pscustomobject]@{ id = '805'; display_name = 'p1-chain (1).bin'; is_pending = '0'; size = '6291456'; data = '/storage/emulated/0/Download/XDownload/p1-chain (1).bin'; path = '/storage/emulated/0/Download/XDownload/p1-chain (1).bin'; sha256 = $expectedTestSha; sha256Method = 'sha256sum' }
    $snRenBad = [pscustomobject]@{ id = '805'; display_name = 'p1-chain (1).bin'; is_pending = '0'; size = '6291456'; data = '/storage/emulated/0/Download/XDownload/p1-chain (1).bin'; path = '/storage/emulated/0/Download/XDownload/p1-chain (1).bin'; sha256 = ('0' * 64); sha256Method = 'sha256sum' }
    $snPass = Get-SameNameRowsAssessment -QueryOk $true -RowsBefore 1 -RowsAfter 2 -SecondPass $true -Rows @($snOrig, $snRen) -ExpectedSha256 $expectedTestSha -ExpectedSize 6291456 -PublicDirName 'p1-chain.bin'
    $snShaFail = Get-SameNameRowsAssessment -QueryOk $true -RowsBefore 1 -RowsAfter 2 -SecondPass $true -Rows @($snOrig, $snRenBad) -ExpectedSha256 $expectedTestSha -ExpectedSize 6291456 -PublicDirName 'p1-chain.bin'
    $snOneRow = Get-SameNameRowsAssessment -QueryOk $true -RowsBefore 1 -RowsAfter 1 -SecondPass $true -Rows @($snOrig) -ExpectedSha256 $expectedTestSha -ExpectedSize 6291456 -PublicDirName 'p1-chain.bin'
    $snNoPass = Get-SameNameRowsAssessment -QueryOk $true -RowsBefore 1 -RowsAfter 2 -SecondPass $false -Rows @($snOrig, $snRen) -ExpectedSha256 $expectedTestSha -ExpectedSize 6291456 -PublicDirName 'p1-chain.bin'
    $snQueryFail = Get-SameNameRowsAssessment -QueryOk $false -QueryFailureDetail 'provider_error=Invalid column' -RowsBefore 1 -RowsAfter 0 -SecondPass $false -Rows @() -ExpectedSha256 $expectedTestSha -ExpectedSize 6291456 -PublicDirName 'p1-chain.bin'
    $snAssessPass = [bool](($snPass.Pass -and ($snPass.Status -eq 'PASS') -and ($snPass.Names.Count -eq 2) -and ($snPass.OriginalName -eq 'p1-chain.bin') -and ($snPass.RenamedName -eq 'p1-chain (1).bin')) -and (($snShaFail.Criteria -contains 'same_name_renamed_sha256_mismatch')) -and (($snOneRow.Criteria -contains 'same_name_rows_after_not_2=1') -and ($snOneRow.Criteria -contains 'same_name_renamed_row_missing')) -and ($snNoPass.Criteria -contains 'same_name_second_run_not_pass') -and (($snQueryFail.Criteria -join ' ') -match 'same_name_query_failed'))
    $tests += [pscustomobject]@{ Name = '50_r6b_same_name_assessment_pass_and_fail'; Pass = $snAssessPass; Info = ("pass={0}/{1} shaFail={2} oneRow={3} noPass={4} queryFail={5}" -f $snPass.Status, ($snPass.Names -join ','), ($snShaFail.Criteria -join ','), ($snOneRow.Criteria -join ','), ($snNoPass.Criteria -join ','), ($snQueryFail.Criteria -join ',')) }

    # -------- 51: R6b 二次启动日志取段（重置=整段；追加=按首轮行数取尾部） --------
    $run1Log = "1000 trigger - none 0 0 0 url=x`n1001 PASS t1 completed 1 1 0 all_checks_ok"
    $run2Log = "2000 trigger - none 0 0 0 url=x`n2001 add t2 queued 0 0 0 add_ok`n2002 downloading t2 downloading 1 1 0 total=1`n2003 PASS t2 completed 1 1 0 all_checks_ok"
    $firstLineCount = Get-ChainLogLineCount -Text $run1Log
    $tailSeg = Select-ChainLogRunSegment -Text ($run1Log + "`n" + $run2Log) -FirstLineCount $firstLineCount -Reset $false
    $resetSeg = Select-ChainLogRunSegment -Text $run2Log -FirstLineCount $firstLineCount -Reset $true
    $noTailSeg = Select-ChainLogRunSegment -Text $run1Log -FirstLineCount $firstLineCount -Reset $false
    $tailPass = [bool](($firstLineCount -eq 2) -and ((Get-ChainLogLineCount -Text $tailSeg) -eq 4) -and ($tailSeg -match '(?m)^2000 trigger ') -and ($tailSeg -notmatch '(?m)^1000 ') -and ($resetSeg -eq $run2Log) -and ($noTailSeg -eq ''))
    $tests += [pscustomobject]@{ Name = '51_r6b_second_run_chain_log_segment'; Pass = $tailPass; Info = ("firstLines={0} tailLines={1} starts2000={2} resetEquals={3} emptyTail={4}" -f $firstLineCount, (Get-ChainLogLineCount -Text $tailSeg), ($tailSeg -match '(?m)^2000 trigger '), ($resetSeg -eq $run2Log), ($noTailSeg -eq '')) }

    # -------- 52: R6b 两条公共文件清理目标（_id + _data 路径；排除其它名） --------
    $twoRowSample = @'
Row: 0 _id=800, _display_name=p1-chain.bin, relative_path=Download/XDownload/, _size=6291456, _data=/storage/emulated/0/Download/XDownload/p1-chain.bin, is_pending=0
Row: 1 _id=805, _display_name=p1-chain (1).bin, relative_path=Download/XDownload/, _size=6291456, _data=/storage/emulated/0/Download/XDownload/p1-chain (1).bin, is_pending=0
Row: 2 _id=807, _display_name=other.bin, relative_path=Download/XDownload/, _size=10, _data=/storage/emulated/0/Download/XDownload/other.bin, is_pending=0
'@
    $twoRows = @(Select-PublicMediaRows -Rows @(ConvertFrom-MediaStoreRows -Text $twoRowSample) -PublicDirName 'p1-chain.bin' -RelDir 'Download/XDownload' -IncludeSameNameVariants)
    $cleanupPlan = Get-PublicCleanupPlan -Rows $twoRows -PublicDirName 'p1-chain.bin' -RelDir 'Download/XDownload'
    $cleanupPass = [bool](($twoRows.Count -eq 2) -and ($cleanupPlan.Ids.Count -eq 2) -and ($cleanupPlan.Ids -contains '800') -and ($cleanupPlan.Ids -contains '805') -and ($cleanupPlan.Paths.Count -eq 2) -and ($cleanupPlan.Paths -contains '/storage/emulated/0/Download/XDownload/p1-chain.bin') -and ($cleanupPlan.Paths -contains '/storage/emulated/0/Download/XDownload/p1-chain (1).bin') -and ($cleanupPlan.Names.Count -eq 2) -and (Test-PublicSameNameDataPath -DataPath '/storage/emulated/0/Download/XDownload/p1-chain (1).bin' -PublicDirName 'p1-chain.bin' -RelDir 'Download/XDownload') -and (-not (Test-PublicSameNameDataPath -DataPath '/storage/emulated/0/Download/XDownload/other.bin' -PublicDirName 'p1-chain.bin' -RelDir 'Download/XDownload')))
    $tests += [pscustomobject]@{ Name = '52_r6b_cleanup_targets_two_files'; Pass = $cleanupPass; Info = ("ids={0} paths={1} names={2}" -f ($cleanupPlan.Ids -join ','), ($cleanupPlan.Paths -join '|'), ($cleanupPlan.Names -join ',')) }

    # -------- 53: Quote-RemoteShellPath（普通名/括号/空格/单引号） --------
    $qPlain = Quote-RemoteShellPath 'p1-chain.bin'
    $qParen = Quote-RemoteShellPath 'p1-chain (1).bin'
    $qSpace = Quote-RemoteShellPath 'my file (2).bin'
    $qQuote = Quote-RemoteShellPath "it's.bin"
    $quoteBasicPass = [bool](($qPlain -eq "'p1-chain.bin'") -and ($qParen -eq "'p1-chain (1).bin'") -and ($qSpace -eq "'my file (2).bin'") -and ($qQuote -eq "'it'\''s.bin'"))
    $tests += [pscustomobject]@{ Name = '53_quote_remote_shell_path_variants'; Pass = $quoteBasicPass; Info = ("plain={0} paren={1} space={2} quote={3}" -f $qPlain, $qParen, $qSpace, $qQuote) }

    # -------- 54: Quote-RemoteShellPath（设备路径样例 + 反斜杠/中文 + 命令拼接） --------
    $qDevParen = Quote-RemoteShellPath '/storage/emulated/0/Download/XDownload/p1-chain (1).bin'
    $qDevSd = Quote-RemoteShellPath '/sdcard/Download/XDownload/p1-chain (1).bin'
    $qDevUni = Quote-RemoteShellPath '/sdcard/Download/XDownload/中文 目录/a\b (1).bin'
    $qCmd = "sha256sum " + $qDevParen
    $qRm = "rm -f " + $qDevSd
    $qLs = "ls -l " + $qDevParen
    $quoteDevPass = [bool](($qDevParen -eq "'/storage/emulated/0/Download/XDownload/p1-chain (1).bin'") -and ($qDevSd -eq "'/sdcard/Download/XDownload/p1-chain (1).bin'") -and ($qDevUni -eq "'/sdcard/Download/XDownload/中文 目录/a\b (1).bin'") -and ($qCmd -eq "sha256sum '/storage/emulated/0/Download/XDownload/p1-chain (1).bin'") -and ($qRm -eq "rm -f '/sdcard/Download/XDownload/p1-chain (1).bin'") -and ($qLs -eq "ls -l '/storage/emulated/0/Download/XDownload/p1-chain (1).bin'"))
    $tests += [pscustomobject]@{ Name = '54_quote_remote_shell_path_device_paths'; Pass = $quoteDevPass; Info = ("sha={0} rm={1} ls={2} uni={3}" -f $qCmd, $qRm, $qLs, $qDevUni) }

    # -------- 55: Invoke-Adb 超时参数解析（纯函数；默认 30s / 安装拉取查询 60s / logcat dump <=20s） --------
    $toutDefault = Get-AdbTimeoutMs -AdbArgs @('shell', 'ls', '-l', '/sdcard')
    $toutInstall = Get-AdbTimeoutMs -AdbArgs @('install', '-r', 'app.apk')
    $toutPull = Get-AdbTimeoutMs -AdbArgs @('pull', '/sdcard/a', 'C:\tmp\a')
    $toutQuery = Get-AdbTimeoutMs -AdbArgs @('shell', 'content', 'query', '--uri', 'content://media/external/downloads', '--projection', '_id')
    $toutPmPath = Get-AdbTimeoutMs -AdbArgs @('shell', 'pm', 'path', $appPkg)
    $toutGetprop = Get-AdbTimeoutMs -AdbArgs @('shell', 'getprop', 'ro.build.version.sdk')
    $toutLogcat = Get-AdbTimeoutMs -AdbArgs @('logcat', '-d', '-t', '600')
    $toutDump = Get-AdbTimeoutMs -AdbArgs @('shell', 'uiautomator', 'dump', '/sdcard/xd-p1-ui.xml')
    $toutDumpsys = Get-AdbTimeoutMs -AdbArgs @('shell', 'dumpsys', 'notification', '--noredact')
    $toutScreencap = Get-AdbTimeoutMs -AdbArgs @('exec-out', 'screencap', '-p')
    $toutPass = [bool](($toutDefault -eq 30000) -and ($toutInstall -eq 60000) -and ($toutPull -eq 60000) -and ($toutQuery -eq 60000) -and ($toutPmPath -eq 60000) -and ($toutGetprop -eq 60000) -and ($toutLogcat -gt 0) -and ($toutLogcat -le 20000) -and ($toutDump -gt 0) -and ($toutDump -le 20000) -and ($toutDumpsys -gt 0) -and ($toutDumpsys -le 20000) -and ($toutScreencap -gt 0) -and ($toutScreencap -le 20000))
    $tests += [pscustomobject]@{ Name = '55_adb_timeout_parameter_parsing'; Pass = $toutPass; Info = ("default={0} install={1} pull={2} query={3} pmPath={4} getprop={5} logcat={6} dump={7} dumpsys={8} screencap={9}" -f $toutDefault, $toutInstall, $toutPull, $toutQuery, $toutPmPath, $toutGetprop, $toutLogcat, $toutDump, $toutDumpsys, $toutScreencap) }

    # -------- 56: Invoke-Adb 超时结果对象（纯逻辑构造；不调用 adb） --------
    $toutRes = New-AdbResultObject -StdOut "partial-out`r`nline2`r`n" -StdErr "err-line`r`n" -ExitCode 0 -TimedOut $true -TimeoutMs 15000 -ElapsedMs 15020 -CommandSummary 'logcat -d -t 600'
    $okRes = New-AdbResultObject -StdOut "Success`r`n" -StdErr '' -ExitCode 0 -TimedOut $false -TimeoutMs 60000 -ElapsedMs 123 -CommandSummary 'install -r app.apk'
    $errRes = New-AdbResultObject -StdOut '' -StdErr '' -ExitCode 0 -TimedOut $false -TimeoutMs 30000 -ElapsedMs 1 -ProcessError 'process_start_error: missing' -CommandSummary 'devices'
    $resPass = [bool](($toutRes.TimedOut -eq $true) -and ($toutRes.ExitCode -ne 0) -and ($toutRes.Text -match 'TIMEOUT') -and ($toutRes.Lines -contains 'partial-out') -and ($toutRes.Text -match 'err-line') -and (($okRes.TimedOut -eq $false) -and ($okRes.ExitCode -eq 0) -and ($okRes.Text -eq 'Success') -and ($okRes.Lines.Count -eq 1)) -and ($errRes.ExitCode -ne 0) -and ($errRes.Text -match 'ADB_ERROR'))
    $tests += [pscustomobject]@{ Name = '56_adb_timeout_result_shape_and_text'; Pass = $resPass; Info = ("timeout={0}/{1}/hasTIMEOUT={2} normal={3}/{4}/lines={5} startErr={6}" -f $toutRes.TimedOut, $toutRes.ExitCode, ($toutRes.Text -match 'TIMEOUT'), $okRes.TimedOut, $okRes.ExitCode, $okRes.Lines.Count, $errRes.ExitCode) }

    # -------- 57: 设备离线短路判定（devices 输出：无 serial / offline / unauthorized 均判离线） --------
    $devOk = Test-AdbDeviceOnlineFromOutput -Text "List of devices attached`r`nPQY0221128016894`tdevice product:NOH-AN00 model:NOH_AN00 device:NOH-AN00 transport_id:5`r`n" -Serial 'PQY0221128016894'
    $devMissing = Test-AdbDeviceOnlineFromOutput -Text "List of devices attached`r`n" -Serial 'PQY0221128016894'
    $devOther = Test-AdbDeviceOnlineFromOutput -Text "List of devices attached`r`nOTHER123`tdevice`r`n" -Serial 'PQY0221128016894'
    $devOffline = Test-AdbDeviceOnlineFromOutput -Text "List of devices attached`r`nPQY0221128016894`toffline`r`n" -Serial 'PQY0221128016894'
    $devUnauth = Test-AdbDeviceOnlineFromOutput -Text "List of devices attached`r`nPQY0221128016894`tunauthorized`r`n" -Serial 'PQY0221128016894'
    $devEmpty = Test-AdbDeviceOnlineFromOutput -Text '' -Serial 'PQY0221128016894'
    $devPass = [bool]($devOk -and (-not $devMissing) -and (-not $devOther) -and (-not $devOffline) -and (-not $devUnauth) -and (-not $devEmpty))
    $tests += [pscustomobject]@{ Name = '57_device_offline_short_circuit_decision'; Pass = $devPass; Info = ("online={0} missing={1} other={2} offline={3} unauthorized={4} empty={5}" -f $devOk, $devMissing, $devOther, $devOffline, $devUnauth, $devEmpty) }

    # -------- 58: Windows 参数转义（保证 shell 远程命令串/空格路径不被拆参） --------
    $wq1 = ConvertTo-Win32Argument -Value '-s'
    $wq2 = ConvertTo-Win32Argument -Value 'p1-chain (1).bin'
    $wq3 = ConvertTo-Win32Argument -Value 'a b'
    $wq4 = ConvertTo-Win32Argument -Value 'x"y'
    $wq5 = ConvertTo-Win32Argument -Value 'C:\dir with space\'
    $wqLine = ConvertTo-Win32ArgumentLine -Arguments @('-s', 'SERIAL', 'shell', "ls -l '/sdcard/Download/XDownload/p1-chain (1).bin'")
    $wqExpectedLine = '-s SERIAL shell "' + "ls -l '/sdcard/Download/XDownload/p1-chain (1).bin'" + '"'
    $winQuotePass = [bool](($wq1 -eq '-s') -and ($wq2 -eq '"p1-chain (1).bin"') -and ($wq3 -eq '"a b"') -and ($wq4 -eq '"x\"y"') -and ($wq5 -eq '"C:\dir with space\\"') -and ($wqLine -eq $wqExpectedLine))
    $tests += [pscustomobject]@{ Name = '58_win32_adb_argument_quoting'; Pass = $winQuotePass; Info = ("one={0} two={1} three={2} four={3} five={4} line={5}" -f $wq1, $wq2, $wq3, $wq4, $wq5, $wqLine) }

    # -------- 59: D-06 脚本自记 SHA（真实文件哈希/字节/行数 + run.log 首行格式 + 初始化常量一致） --------
    $selfNow = Get-ScriptSelfIdentity -Path $PSCommandPath
    $actualSha = (Get-FileHash -LiteralPath $PSCommandPath -Algorithm SHA256).Hash.ToUpperInvariant()
    $actualBytes = [int64](Get-Item -LiteralPath $PSCommandPath).Length
    $actualLines = @(Get-Content -LiteralPath $PSCommandPath).Count
    $expectedHeaderLine = ("SCRIPT_SHA256={0} SCRIPT_BYTES={1} SCRIPT_LINES={2}" -f $actualSha, $actualBytes, $actualLines)
    $shaPass = [bool](($selfNow.Sha256 -eq $actualSha) -and ($selfNow.Sha256 -match '^[0-9A-F]{64}$') -and ($selfNow.Bytes -eq $actualBytes) -and ($selfNow.Lines -eq $actualLines) -and ($selfNow.RunLogLine -eq $expectedHeaderLine) -and ($ScriptSelfSha256 -eq $actualSha) -and ($ScriptSelfBytes -eq $actualBytes) -and ($ScriptSelfLines -eq $actualLines) -and ($script:SelfIdentity.RunLogLine -eq $expectedHeaderLine))
    $tests += [pscustomobject]@{ Name = '59_script_self_sha_identity'; Pass = $shaPass; Info = ("sha={0} bytes={1} lines={2}" -f $selfNow.Sha256, $selfNow.Bytes, $selfNow.Lines) }

    # -------- 60: D-06 result.json 顶层 scriptSha256 字段实际写入 + run.log 首行实际落盘 --------
    $probeSummary = New-ResultSummaryObject -Base ([ordered]@{ result = 'SELFTEST'; reason = 'probe'; resources = [ordered]@{ apkSha256 = 'X' } }) -ScriptSha256 $ScriptSelfSha256 -ScriptPath $PSCommandPath -ScriptBytes $ScriptSelfBytes -ScriptLines $ScriptSelfLines
    $probeJson = $probeSummary | ConvertTo-Json -Depth 6
    $probeJsonPath = Join-Path $OutDir 'selftest-result-probe.json'
    [System.IO.File]::WriteAllText($probeJsonPath, $probeJson, (New-Object System.Text.UTF8Encoding($false)))
    $reparsed = [System.IO.File]::ReadAllText($probeJsonPath) | ConvertFrom-Json
    $topProp = $reparsed.PSObject.Properties['scriptSha256']
    $topOk = [bool](($null -ne $topProp) -and ([string]$topProp.Value -eq $ScriptSelfSha256) -and ([string]$reparsed.scriptPath -eq $PSCommandPath) -and ([int64]$reparsed.scriptBytes -eq $ScriptSelfBytes) -and ([int]$reparsed.scriptLines -eq $ScriptSelfLines) -and ($probeJson -match '"scriptSha256"'))
    if (Test-Path -LiteralPath $RunLog) { Remove-Item -LiteralPath $RunLog -Force }
    $script:RunLogHeaderWritten = $false
    Write-RunLog 'selftest-header-probe'
    $firstRunLogLine = @(Get-Content -LiteralPath $RunLog -TotalCount 1)[0]
    $headerWriteOk = [bool]($firstRunLogLine -eq $expectedHeaderLine)
    Remove-Item -LiteralPath $RunLog -Force
    $tests += [pscustomobject]@{ Name = '60_result_summary_script_sha256_fields'; Pass = [bool]($topOk -and $headerWriteOk); Info = ("jsonField={0} scriptPath={1} bytes={2} lines={3} firstRunLogLine={4}" -f $topOk, ([string]$reparsed.scriptPath), ([int64]$reparsed.scriptBytes), ([int]$reparsed.scriptLines), $firstRunLogLine) }

    # -------- 61: D-06 参数化 APK 期望（默认指向 FFAE 候选，不保留旧 8B7 硬编码） --------
    $defaultApkOk = [bool](($ExpectedSha256.Trim().ToUpperInvariant() -eq $DefaultExpectedApkSha256) -and ($DefaultExpectedApkSha256 -match '^[0-9A-F]{64}$') -and ((Split-Path -Leaf $Apk) -eq $DefaultApkFileName))
    $tests += [pscustomobject]@{ Name = '61_default_apk_expectation_ffae'; Pass = $defaultApkOk; Info = ("apk={0} expected={1}" -f (Split-Path -Leaf $Apk), $ExpectedSha256) }

    # -------- 62: Quote-DeviceShellArg（自 cha-pre-review-test.ps1 合并的 helper） --------
    $qda1 = Quote-DeviceShellArg -Value 'http://127.0.0.1:18766/files/p1-chain.bin?size=6291456&seed=7'
    $qda2 = Quote-DeviceShellArg -Value "it's a (1).bin"
    $qda3 = Quote-DeviceShellArg -Value ''
    $qdaPass = [bool](($qda1 -eq "'http://127.0.0.1:18766/files/p1-chain.bin?size=6291456&seed=7'") -and ($qda2 -eq "'it'\''s a (1).bin'") -and ($qda3 -eq "''"))
    $tests += [pscustomobject]@{ Name = '62_quote_device_shell_arg'; Pass = $qdaPass; Info = ("url={0} quote={1} empty={2}" -f $qda1, $qda2, $qda3) }

    # -------- 63: 设备在线状态判定（在线状态串→true；离线/未知/超时/命令失败→false） --------
    $fixedSerial = '192.168.200.161:5555'
    $devOkNew = Get-AdbDeviceOnlineState -ProbeResult (New-AdbResultObject -StdOut "List of devices attached`r`n192.168.200.161:5555`tdevice product:NOH-AN00 model:NOH_AN00 device:NOH-AN00 transport_id:5`r`n" -ExitCode 0) -Serial $fixedSerial
    $devOffNew = Get-AdbDeviceOnlineState -ProbeResult (New-AdbResultObject -StdOut "List of devices attached`r`n192.168.200.161:5555`toffline`r`n" -ExitCode 0) -Serial $fixedSerial
    $devUnknownNew = Get-AdbDeviceOnlineState -ProbeResult (New-AdbResultObject -StdOut "List of devices attached`r`n" -ExitCode 0) -Serial $fixedSerial
    $devTimeoutNew = Get-AdbDeviceOnlineState -ProbeResult (New-AdbResultObject -StdOut "List of devices attached`r`n192.168.200.161:5555`tdevice`r`n" -ExitCode 0 -TimedOut $true -TimeoutMs 10000 -CommandSummary 'devices') -Serial $fixedSerial
    $devFailNew = Get-AdbDeviceOnlineState -ProbeResult (New-AdbResultObject -StdOut '' -StdErr 'adb: device offline' -ExitCode 1) -Serial $fixedSerial
    $onlineStatePass = [bool]($devOkNew.Online -and (-not $devOffNew.Online) -and (-not $devUnknownNew.Online) -and (-not $devTimeoutNew.Online) -and (-not $devFailNew.Online) -and $devFailNew.ExitCode -ne 0)
    $tests += [pscustomobject]@{ Name = '63_device_online_state_parse'; Pass = $onlineStatePass; Info = ("online={0} offline={1} unknown={2} timeout={3} fail={4}" -f $devOkNew.Online, $devOffNew.Online, $devUnknownNew.Online, $devTimeoutNew.Online, $devFailNew.Online) }

    # -------- 64: 探测 Serial 默认继承脚本级 $Serial；显式值时去空白覆盖 --------
    $probeDefault = Resolve-AdbProbeSerial
    $probeBlank = Resolve-AdbProbeSerial -Serial ''
    $probeExplicit = Resolve-AdbProbeSerial -Serial '  OTHER:5555 '
    $serialInheritPass = [bool](((-not [string]::IsNullOrWhiteSpace($Serial)) -and ($probeDefault -eq $Serial) -and ($probeBlank -eq $Serial) -and ($probeExplicit -eq 'OTHER:5555')))
    $tests += [pscustomobject]@{ Name = '64_device_probe_serial_default_inherit'; Pass = $serialInheritPass; Info = ("scriptSerial={0} default={1} blank={2} explicit={3}" -f $Serial, $probeDefault, $probeBlank, $probeExplicit) }

    # -------- 65: 清理决策（online→execute；offline→manual_required，不静默） --------
    $decOnline = Get-CleanupDeviceDecision -Online $true
    $decOffline = Get-CleanupDeviceDecision -Online $false
    $cleanupDecisionPass = [bool](($decOnline -eq 'execute') -and ($decOffline -eq 'manual_required'))
    $tests += [pscustomobject]@{ Name = '65_cleanup_decision_online_offline'; Pass = $cleanupDecisionPass; Info = ("online={0} offline={1}" -f $decOnline, $decOffline) }

    # -------- 66: 模拟 1752 cleanup 条件（devices 含 serial device）→ 走 execute；手工指令完整且仅移除本端口 --------
    $ev1752Text = "List of devices attached`r`n192.168.200.161:5555`tdevice`r`n"
    $probe1752 = Get-AdbDeviceOnlineState -ProbeResult (New-AdbResultObject -StdOut $ev1752Text -ExitCode 0) -Serial (Resolve-AdbProbeSerial)
    $decision1752 = Get-CleanupDeviceDecision -Online ([bool]$probe1752.Online)
    $manualCmds = @(Get-ManualCleanupCommands -Serial '192.168.200.161:5555' -Port 18766 -PackageName 'cn.xdownload.mobile.dev')
    $manualJoined = ($manualCmds -join "`n")
    $manualHasAll = [bool](($manualJoined -match 'reverse --remove tcp:18766') -and ($manualJoined -match 'am force-stop cn\.xdownload\.mobile\.dev') -and ($manualJoined -match 'KEYCODE_HOME') -and ($manualJoined -match 'pm clear cn\.xdownload\.mobile\.dev') -and ($manualJoined -match 'uninstall cn\.xdownload\.mobile\.dev') -and ($manualJoined -match 'content query') -and ($manualJoined -match 'xd-perm\.xml') -and ($manualJoined -match 'pm path cn\.xdownload\.mobile'))
    $sim1752Pass = [bool]($probe1752.Online -and ($decision1752 -eq 'execute') -and ($probe1752.Serial -eq '192.168.200.161:5555') -and $manualHasAll)
    $tests += [pscustomobject]@{ Name = '66_simulated_1752_cleanup_executes'; Pass = $sim1752Pass; Info = ("online={0} serial={1} decision={2} manualCmds={3} manualComplete={4}" -f $probe1752.Online, $probe1752.Serial, $decision1752, $manualCmds.Count, $manualHasAll) }

    $passCount = 0
    foreach ($t in $tests) {
        if ($t.Pass) { $passCount++; Write-Host ("[PASS] {0} :: {1}" -f $t.Name, $t.Info) }
        else { Write-Host ("[FAIL] {0} :: {1}" -f $t.Name, $t.Info) }
    }
    $failCount = $tests.Count - $passCount
    $verdict = 'FAIL'
    if ($failCount -eq 0) { $verdict = 'PASS' }
    Write-Host ("SELFTEST result={0} pass={1} fail={2} total={3} sample={4}" -f $verdict, $passCount, $failCount, $tests.Count, $SampleXmlPath)
    if ($failCount -eq 0) { return 0 }
    return 1
}

function Get-FailureExtras {
    param([string]$Tag)
    $dev = Test-AdbDeviceOnline -Serial $Serial
    if (-not $dev.Online) {
        $script:DeviceOffline = $true
        $script:Resource['deviceOffline'] = $true
        Write-RunLog ("DEVICE_OFFLINE tag={0} stage=failure_evidence serial={1} devices={2}" -f $Tag, $Serial, (($dev.Text -replace '\s+', ' ').Trim()))
        return
    }
    $script:DeviceOffline = $false
    try {
        $dl = Invoke-Adb @('shell', ("uiautomator dump " + (Quote-RemoteShellPath '/sdcard/xd-p1-ui.xml'))) -TimeoutMs 15000
        Write-RunLog ("dumpLayout tag={0} exit={1} text={2}" -f $Tag, $dl.ExitCode, ($dl.Text -replace '\s+', ' '))
        if ($dl.Text -match 'dumped to') {
            $xml = Invoke-Adb @('shell', ("cat " + (Quote-RemoteShellPath '/sdcard/xd-p1-ui.xml'))) -TimeoutMs 15000
            [System.IO.File]::WriteAllText((Join-Path $OutDir "dump-layout-$Tag.xml"), $xml.Text, (New-Object System.Text.UTF8Encoding($false)))
        }
    } catch {
        Write-RunLog ("dumpLayout threw: {0}" -f $_.Exception.Message)
    }
    try {
        $lc = Invoke-Adb @('logcat', '-d', '-t', '600') -TimeoutMs 15000
        $sel = @($lc.Lines | Where-Object {
                $_ -match 'XdP1Harness|XdEngineRepo|XdEngineClient|XdEngineService|cn\.xdownload\.mobile|AndroidRuntime|FATAL EXCEPTION|libc\s'
            })
        [System.IO.File]::WriteAllText((Join-Path $OutDir "logcat-$Tag.txt"), ($sel -join "`r`n") + "`r`n", (New-Object System.Text.UTF8Encoding($false)))
        Write-RunLog ("logcat tag={0} exit={1} matched_lines={2}" -f $Tag, $lc.ExitCode, $sel.Count)
    } catch {
        Write-RunLog ("logcat threw: {0}" -f $_.Exception.Message)
    }
    try { Get-NotificationDump | Out-Null } catch { Write-RunLog ("notification dump threw: {0}" -f $_.Exception.Message) }
    Save-Screenshot (Join-Path $OutDir "screenshot-$Tag.png") | Out-Null
}

function Invoke-Cleanup {
    $lines = @()
    $lines += @(Stop-FixtureServer)
    # 本地临时文件清理（不依赖设备，离线时也可执行）。
    foreach ($tmpName in @('public-read.tmp', 'expected.bin')) {
        $tmpPath = Join-Path $OutDir $tmpName
        try {
            if (Test-Path -LiteralPath $tmpPath) {
                Remove-Item -LiteralPath $tmpPath -Force -ErrorAction Stop
                $lines += ("local_temp_removed file=" + $tmpName)
            }
        } catch {
            $lines += ("local_temp_cleanup_error file=" + $tmpName + " " + $_.Exception.Message)
        }
    }
    # 清理决策：显式把已解析的 $Serial 传给在线探测；在线 → execute（执行设备收尾）；
    # 确实离线/未知 → manual_required（写入 pending 证据 + 可执行手工收尾指令，不静默跳过）。
    $dev = Test-AdbDeviceOnline -Serial $Serial
    $decision = Get-CleanupDeviceDecision -Online ([bool]$dev.Online)
    $script:CleanupDecision = $decision
    $script:Resource['cleanupDecision'] = $decision
    if ($decision -ne 'execute') {
        $script:DeviceOffline = $true
        $script:Resource['deviceOffline'] = $true
        $script:Resource['cleanupDeviceSkipped'] = $true
        $script:Resource['cleanupManualRequired'] = $true
        $script:Resource['deviceCleanupPending'] = $true
        $script:CleanupManualRequired = $true
        $script:DeviceCleanupPending = $true
        $devText = (($dev.Text -replace '\s+', ' ').Trim())
        $lines += ("DEVICE_OFFLINE serial={0} stage=cleanup devices={1}" -f $Serial, $devText)
        $lines += ("device_online_probe serial={0} timed_out={1} exit={2}" -f $dev.Serial, [bool]$dev.TimedOut, $dev.ExitCode)
        $lines += ("cleanup_decision={0}" -f $decision)
        $lines += 'device_cleanup_not_executed reason=DEVICE_OFFLINE'
        $lines += 'cleanup_manual_required=true'
        $lines += 'device_cleanup_pending=true'
        foreach ($mc in @(Get-ManualCleanupCommands -Serial $Serial -Port $Port -PackageName $Package)) {
            $lines += ("manual_cleanup_cmd=" + $mc)
        }
        $lines += 'manual_cleanup_note=runner must execute manual_cleanup_cmd lines and read back dev package absent / public media rows 0 / sdcard xd temp files absent / real package untouched before release'
        $text = ($lines -join "`r`n") + "`r`n"
        Add-Content -LiteralPath $CleanupLog -Value $text -Encoding UTF8
        Write-RunLog ("DEVICE_OFFLINE stage=cleanup serial={0} devices={1}" -f $Serial, $devText)
        Write-RunLog ("cleanup:`n" + $text)
        $bad = @($lines | Where-Object { $_ -match '_error|still_listed=True|package_present_after_uninstall=True|only_real_package=False|public_test_file_remaining=True|sdcard_xd_tmp_remaining=True|-> exit=[1-9]' })
        $bad += 'cleanup_manual_required'
        return $bad
    }
    $script:DeviceOffline = $false
    $script:Resource['deviceOffline'] = $false
    $script:Resource['cleanupDeviceSkipped'] = $false
    $script:Resource['cleanupManualRequired'] = $false
    $script:Resource['deviceCleanupPending'] = $false
    $script:CleanupManualRequired = $false
    $script:DeviceCleanupPending = $false
    $lines += ("cleanup_decision={0}" -f $decision)
    try {
        if ($script:ReverseAdded) {
            $rr = Invoke-Adb @('reverse', '--remove', ("tcp:{0}" -f $Port))
            $list = Invoke-Adb @('reverse', '--list')
            $still = ($list.Text -match ("tcp:" + $Port + '\s+tcp:' + $Port))
            $lines += ("reverse_remove_port={0} exit={1} still_listed={2}" -f $Port, $rr.ExitCode, $still)
        }
    } catch {
        $lines += ("reverse_remove_error " + $_.Exception.Message)
    }
    $steps = @(
        @('shell', 'am', 'force-stop', $Package),
        @('shell', 'input', 'keyevent', 'KEYCODE_HOME'),
        @('shell', 'pm', 'clear', $Package),
        @('uninstall', $Package)
    )
    foreach ($step in $steps) {
        try {
            $r = Invoke-Adb $step
            $lines += (("adb " + ($step -join ' ') + " -> exit=" + $r.ExitCode + " out=" + (($r.Text -replace '\s+', ' ').Trim())))
        } catch {
            $lines += (("adb " + ($step -join ' ') + " -> threw " + $_.Exception.Message))
        }
    }
    try {
        $pk = Invoke-Adb @('shell', 'pm', 'list', 'packages', $Package)
        if ($pk.ExitCode -ne 0) {
            $lines += ("package_check_error exit=" + $pk.ExitCode)
            $script:Resource['uninstalled'] = $false
        } else {
            $present = ($pk.Text -match ('package:' + [regex]::Escape($Package) + '(\s|$)'))
            $lines += ("package_present_after_uninstall={0}" -f $present)
            $script:Resource['uninstalled'] = (-not $present)
        }
    } catch {
        $lines += ("package_check_error " + $_.Exception.Message)
        $script:Resource['uninstalled'] = $false
    }
    try {
        $allPkgs = Invoke-Adb @('shell', 'pm', 'list', 'packages')
        if ($allPkgs.ExitCode -ne 0) {
            $lines += ("package_list_check_error exit=" + $allPkgs.ExitCode)
        } else {
            $xpkgs = @(Get-XDownloadPackagesFromList -Text $allPkgs.Text)
            $onlyReal = (($xpkgs.Count -eq 1) -and ($xpkgs[0] -eq 'cn.xdownload.mobile'))
            $lines += ("xdownload_packages_after_cleanup={0} only_real_package={1}" -f ($xpkgs -join ','), $onlyReal)
            $script:Resource['xdownloadPackagesAfterCleanup'] = @($xpkgs)
        }
    } catch {
        $lines += ("package_list_check_error " + $_.Exception.Message)
    }
    $lines += @(Invoke-PublicArtifactCleanup)
    try {
        $xdTmpPaths = @('/sdcard/xd-perm.xml', '/sdcard/xd-p1-ui.xml')
        $xdTmpJoined = (($xdTmpPaths | ForEach-Object { Quote-RemoteShellPath $_ }) -join ' ')
        $rmTmp = Invoke-Adb @('shell', ("rm -f " + $xdTmpJoined))
        $lines += ("sdcard_xd_tmp_cleanup paths={0} exit={1} out={2}" -f ($xdTmpPaths -join ','), $rmTmp.ExitCode, (($rmTmp.Text -replace '\s+', ' ').Trim()))
        if ($rmTmp.ExitCode -ne 0) { $lines += ("sdcard_xd_tmp_cleanup_error exit=" + $rmTmp.ExitCode) }
        $lsTmp = Invoke-Adb @('shell', ("ls " + $xdTmpJoined + " 2>/dev/null; true"))
        $tmpLeft = [bool]($lsTmp.Text -match 'xd-(perm|p1-ui)\.xml')
        $lines += ("sdcard_xd_tmp_remaining={0} ls_exit={1}" -f $tmpLeft, $lsTmp.ExitCode)
        $script:Resource['sdcardXdTmpRemaining'] = $tmpLeft
    } catch {
        $lines += ("sdcard_xd_tmp_cleanup_error " + $_.Exception.Message)
        $script:Resource['sdcardXdTmpRemaining'] = $true
    }
    $text = ($lines -join "`r`n") + "`r`n"
    Add-Content -LiteralPath $CleanupLog -Value $text -Encoding UTF8
    Write-RunLog ("cleanup:`n" + $text)
    $bad = @($lines | Where-Object { $_ -match '_error|skip|still_listed=True|package_present_after_uninstall=True|only_real_package=False|public_test_file_remaining=True|sdcard_xd_tmp_remaining=True|-> exit=[1-9]' })
    return $bad
}

if ($SelfTest) {
    # 主机侧解析单测：纯函数调用，不调用 adb、不启动 fixture-server、不碰设备。
    $samplePath = $SelfTestXml
    if ([string]::IsNullOrWhiteSpace($samplePath)) {
        $samplePath = Join-Path (Join-Path (Join-Path (Join-Path (Join-Path $MobileDir 'docs') 'p1') 'evidence') 'cha-chain-20261220-1031') 'dump-layout-fail.xml'
    } elseif (-not [System.IO.Path]::IsPathRooted($samplePath)) {
        $samplePath = Join-Path (Get-Location).Path $samplePath
    }
    $selfTestCode = Invoke-PermissionDialogSelfTest -SampleXmlPath $samplePath
    exit $selfTestCode
}

$terminalSeen = $false
try {
    # ---------- 主机侧校验（不执行设备命令） ----------
    Write-RunLog ("start outDir={0}" -f $OutDir)
    if ($Package -ne 'cn.xdownload.mobile.dev') { throw 'package_guard_mismatch' }
    if (-not (Test-Path -LiteralPath $Apk)) { throw ("apk_missing: " + $Apk) }
    if (-not (Test-Path -LiteralPath $ServerScript)) { throw ("fixture_server_missing: " + $ServerScript) }
    if (-not (Test-Path -LiteralPath $FixtureRoot)) { throw ("fixture_root_missing: " + $FixtureRoot) }
    if ($null -eq (Get-Command $Node -ErrorAction SilentlyContinue)) { throw ("node_missing: " + $Node) }
    if ((-not $HostPreflightOnly -or $script:PlanOnly) -and $null -eq (Get-Command $Adb -ErrorAction SilentlyContinue)) { throw ("adb_missing: " + $Adb) }
    if ($Port -lt 1024 -or $Port -gt 65535) { throw ("port_invalid: " + $Port) }
    if ($SizeBytes -lt 4194304 -or $SizeBytes -gt 8388608) { throw ("size_out_of_range_4MiB_to_8MiB: " + $SizeBytes) }
    if ($ThrottleBps -le 0) { throw ("throttle_invalid: " + $ThrottleBps) }
    if (($TargetRef -ne '') -and ($TargetRef -notmatch '^[A-Za-z0-9:_.-]+$')) { throw ("target_ref_invalid: " + $TargetRef) }
    if (($PublicDirName -notmatch '^[A-Za-z0-9._-]+$') -or ($PublicDirName -eq '.') -or ($PublicDirName -eq '..')) { throw ("public_dir_name_invalid: " + $PublicDirName) }
    $expectedDuration = [double]$SizeBytes / [double]$ThrottleBps
    if ($expectedDuration -lt 9.0 -or $expectedDuration -gt 22.0) {
        throw ("size/throttle gives {0:N1}s outside 10-20s target window" -f $expectedDuration)
    }

    $apkItem = Get-Item -LiteralPath $Apk
    $apkSha = (Get-FileHash -LiteralPath $Apk -Algorithm SHA256).Hash.ToUpperInvariant()
    $apkName = $apkItem.Name
    $baselineSha = ''
    if (-not [string]::IsNullOrWhiteSpace($ExpectedSha256)) {
        $baselineSha = $ExpectedSha256.Trim().ToUpperInvariant()
        if ($baselineSha -notmatch '^[0-9A-F]{64}$') { throw 'expected_sha256_format_invalid' }
    } elseif (Test-Path -LiteralPath $SumsPath) {
        foreach ($ln in (Get-Content -LiteralPath $SumsPath)) {
            if ($ln -match '^([0-9A-Fa-f]{64})\s+\S*' + [regex]::Escape($apkName) + '(\s+size=(\d+))?') {
                $baselineSha = $Matches[1].ToUpperInvariant()
                break
            }
        }
    }
    if ($baselineSha -eq '') { throw ("apk_sha_baseline_missing: provide -ExpectedSha256 or entry in " + $SumsPath) }
    if ($apkSha -ne $baselineSha) {
        throw ("apk_sha_mismatch: file=" + $apkSha + " baseline=" + $baselineSha)
    }
    Write-RunLog ("apk sha ok name={0} size={1} sha256={2}" -f $apkName, $apkItem.Length, $apkSha)

    $aapt = Get-AaptPath
    if ($aapt -eq '') { throw 'aapt_missing' }
    $badging = @(& $aapt dump badging $Apk 2>&1 | ForEach-Object { "$_" })
    $badgingExit = $LASTEXITCODE
    [System.IO.File]::WriteAllText((Join-Path $OutDir 'apk-info.txt'), ($badging -join "`r`n") + "`r`n", (New-Object System.Text.UTF8Encoding($false)))
    $badgingText = $badging -join "`n"
    if ($badgingExit -ne 0 -or $badgingText -notmatch "package: name='cn\.xdownload\.mobile\.dev'") {
        throw ("apk_package_mismatch: expected cn.xdownload.mobile.dev (aapt exit=" + $badgingExit + ")")
    }
    if ($badgingText -notmatch "launchable-activity: name='cn\.xdownload\.mobile\.MainActivity'") {
        throw 'apk_launchable_activity_mismatch'
    }
    Write-RunLog ("aapt ok package={0}" -f $Package)
    $script:Resource['apk'] = $Apk
    $script:Resource['apkSha256'] = $apkSha
    $script:Resource['apkSize'] = $apkItem.Length
    $script:Resource['targetRef'] = $TargetRef
    $script:Resource['publicDirName'] = $PublicDirName

    $expectedUrl = ("http://127.0.0.1:{0}/files/p1-chain.bin?size={1}&seed={2}" -f $Port, $SizeBytes, $Seed)
    $deviceUrl = ("http://127.0.0.1:{0}/files/p1-chain.bin?size={1}&seed={2}&throttleBps={3}" -f $Port, $SizeBytes, $Seed, $ThrottleBps)
    $expectedDuration = [double]$SizeBytes / [double]$ThrottleBps
    Write-RunLog ("plan deviceUrl={0} expectedDuration={1:N1}s expectedUrl={2} targetRef={3} publicFile={4}" -f $deviceUrl, $expectedDuration, $expectedUrl, ($(if ($TargetRef -eq '') { 'default' } else { $TargetRef })), $PublicDirName)

    if ($script:PlanOnly) {
        Write-RunLog "[WhatIf] host-side validation passed; no device or fixture-server action executed"
        Write-RunLog ("[WhatIf] node {0} --host 127.0.0.1 --port {1} --root {2} --log-file {3}" -f $ServerScript, $Port, $FixtureRoot, $FixtureLog)
        Write-RunLog ("[WhatIf] adb -s {0} reverse --list (ABORT if tcp:{1} already present); adb -s {0} reverse tcp:{1} tcp:{1}" -f $Serial, $Port)
        Write-RunLog ("[WhatIf] adb -s {0} install -r {1}" -f $Serial, $Apk)
        Write-RunLog ("[WhatIf] adb -s {0} shell pm path {1} every 500ms up to 15000ms (PACKAGE_VISIBLE)" -f $Serial, $Package)
        Write-RunLog ("[WhatIf] adb -s {0} shell pm grant {1} android.permission.POST_NOTIFICATIONS (retry 3x500ms if not ready)" -f $Serial, $Package)
        Write-RunLog ("[WhatIf] adb -s {0} shell am force-stop {1}; pm clear {1}" -f $Serial, $Package)
        Write-RunLog ("[WhatIf] adb -s {0} shell am start -W -n {1}/{2} --es xdP1Url '<deviceUrl>' --es xdP1Target '<targetRef>' (retry once on Error/Exception)" -f $Serial, $Package, $Activity)
        Write-RunLog ("[WhatIf] permission dialog: poll up to 10000ms: adb -s {0} shell uiautomator dump /sdcard/xd-perm.xml + cat; require root package and dumpsys window/activity focus == com.android.permissioncontroller, notification text, exact clickable '允许' node; tap its bounds center (max 2 attempts); save perm-dialog-before/after.xml + perm-foreground-before/after.txt; otherwise record PERMISSION_DIALOG=not_found/<skip> and click nothing" -f $Serial)
        Write-RunLog ("[WhatIf] R6a: on first downloading line (non-terminal) run content query --projection {1} (QueryOk judged; failure recorded, non-hard) + adb shell ls -l /sdcard/Download/XDownload/ -> resources.pendingVisibilityDuringDownload" -f $ChainLogRel, (Get-MediaStoreDownloadsProjection))
        Write-RunLog ("[WhatIf] R5: optional progress notification dumpsys retried while last chain state == downloading (hit stops; max {3} attempts; non-hard); on hit write record_id + text to result.json; on harness PASS wait public row/is_pending=0/SHA every 500ms up to 15000ms; public Downloads content query {1}, path ls, three-proof criteria (row exists, IS_PENDING=0, SHA-256 == expected); private direct files/downloads/{2} only (not .host-stage); completion notification separate from hostops criteria; screencap" -f $ChainLogRel, $MediaDownloadsUri, $PublicDirName, $ProgressCaptureMaxAttempts)
        Write-RunLog ("[WhatIf] R6b: enabled={0} SkipSecondRun={1}: after first PASS + public three proofs, keep first public file, am force-stop dev, rm files/p1-chain.log via run-as (append log; tail-select fallback by first line count), am start -W same URL/target, wait second PASS, expect 2 MediaStore rows (original + auto-renamed e.g. p1-chain (1).bin), verify both is_pending=0/size/SHA, record sameName, cleanup both via content delete + rm and verify 0 rows/no files" -f $script:SecondRunEnabled, [bool]$SkipSecondRun)
        Write-RunLog ("[WhatIf] cleanup: stop fixture pid; probe adb devices with resolved Serial (online=execute / offline=manual_required); adb reverse --remove tcp:{0}; am force-stop; KEYCODE_HOME; pm clear; adb uninstall {1}; rm -f public {2} and same-name variants under Download/XDownload; rm -f /sdcard/xd-perm.xml /sdcard/xd-p1-ui.xml; verify xdownload packages only cn.xdownload.mobile" -f $Port, $Package, $PublicDirName)
        Write-RunLog "[WhatIf] adb timeouts: default 30000ms; install/pull/query 60000ms; logcat/dump/screencap 15000ms; on timeout Kill child, TimedOut=true, ExitCode=124, Text contains TIMEOUT; failure evidence/cleanup probe adb devices with resolved Serial first; cleanup online executes device cleanup, offline marks cleanup_manual_required=true / device_cleanup_pending=true with manual commands (never silent skip); install failure while offline records ABORT:DEVICE_OFFLINE exit 2"
        $script:Result = 'WHATIF'
        $script:Reason = 'plan_only'
        $script:ExitCode = 0
    } elseif ($HostPreflightOnly) {
        # ---------- 主机侧预检子集（fixture-server + HTTP /healthz + 预期内容哈希；不调用 adb） ----------
        $script:Stage = 'hostpreflight'
        Start-FixtureServerAndWaitHealthy

        $expectedFile = Join-Path $OutDir 'expected.bin'
        Invoke-WebRequest -UseBasicParsing -Uri $expectedUrl -OutFile $expectedFile -TimeoutSec 60
        $expectedItem = Get-Item -LiteralPath $expectedFile
        if ($expectedItem.Length -ne $SizeBytes) { throw ("expected_size_mismatch: {0} != {1}" -f $expectedItem.Length, $SizeBytes) }
        $expectedSha = (Get-FileHash -LiteralPath $expectedFile -Algorithm SHA256).Hash.ToUpperInvariant()
        Remove-Item -LiteralPath $expectedFile -Force
        $requiredSha = Get-ExpectedContentSha256Requirement -SizeBytes $SizeBytes -SeedValue $Seed
        if (($requiredSha -ne '') -and ($expectedSha -ne $requiredSha)) {
            throw ("expected_content_sha_mismatch_default: computed=" + $expectedSha + " expected=" + $requiredSha)
        }
        Write-RunLog ("host preflight expected content size={0} sha256={1}" -f $SizeBytes, $expectedSha)
        $script:Resource['expectedSha256'] = $expectedSha

        # 运行期读取 fixture.log（Node appendFileSync 追加写；用共享读方式打开，验证不被锁）。
        $fixtureLogText = ''
        $logDeadline = (Get-Date).AddSeconds(3)
        do {
            try {
                if (Test-Path -LiteralPath $FixtureLog) { $fixtureLogText = Read-TextFileShared -Path $FixtureLog }
            } catch {
                $fixtureLogText = ''
            }
            if ($fixtureLogText -match 'REQ ') { break }
            Start-Sleep -Milliseconds 150
        } while ((Get-Date) -lt $logDeadline)
        if ($fixtureLogText -notmatch 'REQ ') { throw 'fixture_log_not_readable_while_running' }
        if ($fixtureLogText -notmatch 'status=200') { throw 'fixture_log_missing_status_200' }
        if (-not (Test-Path -LiteralPath $FixtureOut)) { throw 'fixture_stdout_redirect_missing' }
        $script:Resource['range206Seen'] = (($fixtureLogText -match 'status=206') -and ($fixtureLogText -match 'range=bytes='))
        Write-RunLog ("host preflight fixture.log shared-read ok bytes={0} status_200={1} redirect_present={2}" -f $fixtureLogText.Length, ($fixtureLogText -match 'status=200'), (Test-Path -LiteralPath $FixtureOut))

        $script:Result = 'HOSTPREFLIGHT'
        $script:Reason = 'fixture_health_ok'
        $script:ExitCode = 0
    } else {
        # ---------- 设备预检 ----------
        $script:Started = $true
        $script:Stage = 'preflight'
        $state = Invoke-Adb @('get-state') -TimeoutMs 10000
        Write-Preflight ("get-state: " + $state.Text.Trim())
        if ($state.Text.Trim() -ne 'device') { throw ("device_offline: " + ($state.Text -replace '\s+', ' ')) }
        $sdkText = (Invoke-Adb @('shell', 'getprop', 'ro.build.version.sdk')).Text.Trim()
        $sdk = 0
        [void][int]::TryParse($sdkText, [ref]$sdk)
        $model = (Invoke-Adb @('shell', 'getprop', 'ro.product.model')).Text.Trim()
        $release = (Invoke-Adb @('shell', 'getprop', 'ro.build.version.release')).Text.Trim()
        Write-Preflight ("sdk={0} release={1} model={2}" -f $sdk, $release, $model)
        $powerText = (Invoke-Adb @('shell', 'dumpsys', 'power')).Text
        $awake = ($powerText -match 'mWakefulness=Awake')
        Write-Preflight ("wakefulness_awake={0}" -f $awake)
        $winText = (Invoke-Adb @('shell', 'dumpsys', 'window')).Text
        $focusLines = @($winText -split "`n" | Where-Object { $_ -match 'mCurrentFocus|mFocusedApp' } | ForEach-Object { $_.Trim() })
        foreach ($fl in $focusLines) { Write-Preflight ("focus: " + $fl) }
        $locked = ($winText -match '(mDreamingLockscreen|mShowingLockscreen|mKeyguardShowing|mKeyguardOccluded|isStatusBarKeyguard)=true')
        Write-Preflight ("locked={0}" -f $locked)
        if (-not $awake) { throw 'device_screen_off_or_asleep' }
        if ($locked) { throw 'device_locked' }
        Write-RunLog ("preflight ok serial={0} sdk={1} model={2} focus={3}" -f $Serial, $sdk, $model, ($focusLines -join ' | '))

        # 开跑前清掉上一窗可能残留的同名公共测试文件，避免旧文件冒充本轮产物。
        $preCleanLines = @(Invoke-PublicArtifactCleanup)
        foreach ($pl in $preCleanLines) { Write-RunLog ("preclean_public " + $pl) }
        if (($preCleanLines -join ' ') -match 'public_cleanup_error|public_cleanup_query_error') { throw 'preclean_public_cleanup_error' }
        if ([bool]$script:Resource['publicCleanupRemaining']) { throw 'preclean_public_test_file_remaining' }

        # fixture-server / 预期内容 / reverse 预检都留在 preflight 阶段：失败必须 ABORT（exit 2）。

        # ---------- fixture-server ----------
        Start-FixtureServerAndWaitHealthy

        # 预期内容哈希：同 size+seed 不限速取一次（与设备 URL 相同的合成内容，仅省略限速参数）。
        $expectedFile = Join-Path $OutDir 'expected.bin'
        Invoke-WebRequest -UseBasicParsing -Uri $expectedUrl -OutFile $expectedFile -TimeoutSec 60
        $expectedItem = Get-Item -LiteralPath $expectedFile
        if ($expectedItem.Length -ne $SizeBytes) { throw ("expected_size_mismatch: {0} != {1}" -f $expectedItem.Length, $SizeBytes) }
        $expectedSha = (Get-FileHash -LiteralPath $expectedFile -Algorithm SHA256).Hash.ToUpperInvariant()
        $requiredSha = Get-ExpectedContentSha256Requirement -SizeBytes $SizeBytes -SeedValue $Seed
        if (($requiredSha -ne '') -and ($expectedSha -ne $requiredSha)) {
            throw ("expected_content_sha_mismatch_default: computed=" + $expectedSha + " expected=" + $requiredSha)
        }
        [System.IO.File]::WriteAllText((Join-Path $OutDir 'expected.sha256'), ("{0}  size={1}  seed={2}  target={3}  url={4}`r`n" -f $expectedSha, $SizeBytes, $Seed, $TargetRef, $expectedUrl), (New-Object System.Text.UTF8Encoding($false)))
        Remove-Item -LiteralPath $expectedFile -Force
        Write-RunLog ("expected content size={0} sha256={1}" -f $SizeBytes, $expectedSha)
        $script:Resource['expectedSha256'] = $expectedSha

        # ---------- adb reverse（仅本脚本端口） ----------
        $revPreList = Invoke-Adb @('reverse', '--list')
        Write-RunLog ("reverse pre-list exit={0} out={1}" -f $revPreList.ExitCode, ($revPreList.Text -replace '\s+', ' '))
        $revPre = Get-ReverseAddPrecheck -ListText $revPreList.Text -Port $Port -ListExitCode $revPreList.ExitCode
        if (-not $revPre.Allowed) { throw $revPre.Reason }
        $rev = Invoke-Adb @('reverse', ("tcp:{0}" -f $Port), ("tcp:{0}" -f $Port))
        Write-RunLog ("reverse add exit={0} out={1}" -f $rev.ExitCode, ($rev.Text -replace '\s+', ' '))
        if ($rev.ExitCode -ne 0) { throw ("reverse_add_failed: " + ($rev.Text -replace '\s+', ' ')) }
        $script:ReverseAdded = $true
        $revList = Invoke-Adb @('reverse', '--list')
        if (-not (Test-ReversePortPresent -ListText $revList.Text -Port $Port)) { throw 'reverse_not_listed' }

        # reverse 已由本轮成功建立并核对，后续安装/启动/下载失败归 run 阶段。
        $script:Stage = 'run'

        # ---------- 安装 / 权限 / 清数据 / 启动 ----------
        $install = Invoke-Adb @('install', '-r', $Apk) -TimeoutMs 60000
        Write-RunLog ("install exit={0} timed_out={1} out={2}" -f $install.ExitCode, [bool]$install.TimedOut, ($install.Text -replace '\s+', ' '))
        [System.IO.File]::WriteAllText((Join-Path $OutDir 'install.txt'), $install.Text, (New-Object System.Text.UTF8Encoding($false)))
        $installOk = ($install.ExitCode -eq 0 -and (-not $install.TimedOut) -and $install.Text -match '(?m)^\s*Success\s*$')
        if (-not $installOk) {
            # 安装失败先探测设备在线/离线：离线立即 ABORT exit 2，不再进入设备取证/设备清理等待。
            $installDev = Test-AdbDeviceOnline -Serial $Serial
            if (-not $installDev.Online) {
                $script:DeviceOffline = $true
                $script:Resource['deviceOffline'] = $true
                Write-RunLog ("ABORT:DEVICE_OFFLINE stage=run reason=install_failed serial={0} install_exit={1} install_timed_out={2} devices={3}" -f $Serial, $install.ExitCode, [bool]$install.TimedOut, (($installDev.Text -replace '\s+', ' ').Trim()))
                throw ("ABORT:DEVICE_OFFLINE: install_failed_device_offline serial={0} install_exit={1} install_timed_out={2}" -f $Serial, $install.ExitCode, [bool]$install.TimedOut)
            }
            throw ("install_failed: " + ($install.Text -replace '\s+', ' '))
        }

        # 安装成功后轮询 pm path（每 500ms，最多 15s）；判到即返回，后续步骤沿用该结果。
        $pmPath = Wait-PackageVisible -TimeoutMs 15000 -IntervalMs 500
        $script:Resource['packageVisibleAttempt'] = $pmPath.Attempt
        $script:Resource['packageVisibleMs'] = $pmPath.ElapsedMs
        Write-Preflight ("installed: exit={0} output={1}" -f $pmPath.Result.ExitCode, $pmPath.OutputSummary)
        if (-not $pmPath.Visible) { throw 'package_not_present_after_install' }

        # 确认等待结果可见后再 grant；若包尚未就绪，短重试 3 次 x 500ms（best-effort，通知判据保持原样）。
        $grant = $null
        $grantMaxAttempts = 3
        for ($grantAttempt = 1; $grantAttempt -le $grantMaxAttempts; $grantAttempt++) {
            $grant = Invoke-Adb @('shell', 'pm', 'grant', $Package, 'android.permission.POST_NOTIFICATIONS')
            Write-RunLog ("pm grant POST_NOTIFICATIONS attempt={0}/{1} exit={2} out={3}" -f $grantAttempt, $grantMaxAttempts, $grant.ExitCode, ($grant.Text -replace '\s+', ' '))
            if (Test-GrantSuccess -Text $grant.Text -ExitCode $grant.ExitCode) { break }
            if ($grantAttempt -lt $grantMaxAttempts) {
                Start-Sleep -Milliseconds 500
                $pmPath = Wait-PackageVisible -TimeoutMs 5000 -IntervalMs 500
                if (-not $pmPath.Visible) { throw 'package_not_present_after_install' }
            }
        }
        $pkgDump = Invoke-Adb @('shell', 'dumpsys', 'package', $Package)
        $pkgGrantedInitial = ($pkgDump.Text -match 'POST_NOTIFICATIONS:\s*granted=true')
        Write-RunLog ("notification package grant after pm grant sdk={0} package_granted={1}" -f $sdk, $pkgGrantedInitial)
        $script:Resource['notificationPackageGrantedInitial'] = $pkgGrantedInitial

        $fs = Invoke-Adb @('shell', 'am', 'force-stop', $Package)
        Write-RunLog ("force-stop exit={0} out={1}" -f $fs.ExitCode, ($fs.Text -replace '\s+', ' '))
        $clr = Invoke-Adb @('shell', 'pm', 'clear', $Package)
        Write-RunLog ("pm clear exit={0} out={1}" -f $clr.ExitCode, ($clr.Text -replace '\s+', ' '))
        $clearOk = ($clr.ExitCode -eq 0 -and $clr.Text -match '(?m)^\s*Success\s*$')
        if (-not $clearOk) { throw ("pm_clear_failed: " + ($clr.Text -replace '\s+', ' ')) }

        # 启动前沿用最新可见性结果；am start 因刚安装尚未就绪报错时短重试一次并记录。
        if (-not $pmPath.Visible) { throw 'package_not_present_after_install' }
        $startArgs = @('shell', 'am', 'start', '-W', '-n', ("{0}/{1}" -f $Package, $Activity)) + @(Get-HarnessStartArgs -DeviceUrl $deviceUrl -TargetRef $TargetRef)
        $script:Resource['targetRef'] = $TargetRef
        $start = Invoke-Adb $startArgs
        Write-RunLog ("am start attempt=1 exit={0} out={1}" -f $start.ExitCode, ($start.Text -replace '\s+', ' '))
        if (Test-AmStartFailed -Text $start.Text -ExitCode $start.ExitCode) {
            Write-RunLog 'am start attempt=1 returned error; retrying once after 500ms'
            Start-Sleep -Milliseconds 500
            $start = Invoke-Adb $startArgs
            Write-RunLog ("am start attempt=2 exit={0} out={1}" -f $start.ExitCode, ($start.Text -replace '\s+', ' '))
        }
        [System.IO.File]::WriteAllText((Join-Path $OutDir 'am-start.txt'), $start.Text, (New-Object System.Text.UTF8Encoding($false)))
        if (Test-AmStartFailed -Text $start.Text -ExitCode $start.ExitCode) { throw ("am_start_failed: " + ($start.Text -replace '\s+', ' ')) }

        # ---------- 通知权限弹窗处理（Android 12/EMUI 首次启动；仅在前台为 permissioncontroller 通知权限弹窗时点「允许」） ----------
        # pm grant 在该 ROM 上可能不生效（窗口 4 实证：numPostedByApp=0/numBlocked=2，弹窗停留前台）。
        # 弹窗未出现（权限已授予/系统无此弹窗）→ PERMISSION_DIALOG=not_found 并继续后续原判据；
        # 弹窗出现但前台不匹配/非通知权限/找不到可点击「允许」→ 记录并绝不点击。
        $permOutcome = 'error'
        try {
            $perm = Invoke-PermissionDialogStep -TimeoutMs 10000 -PollMs 500 -MaxAttempts 2
            $permOutcome = $perm.Outcome
            $script:Resource['permissionDialog'] = $perm.Outcome
            $script:Resource['permissionDialogAttempts'] = $perm.Attempts
        } catch {
            Write-RunLog ("PERMISSION_DIALOG=error detail={0}" -f ($_.Exception.Message -replace '\s+', ' '))
            $script:Resource['permissionDialog'] = 'error'
            $script:Resource['permissionDialogAttempts'] = 0
        }
        $pkgDumpAfter = Invoke-Adb @('shell', 'dumpsys', 'package', $Package)
        [System.IO.File]::WriteAllText((Join-Path $OutDir 'package-notification.txt'), $pkgDumpAfter.Text, (New-Object System.Text.UTF8Encoding($false)))

        # ---------- 轮询 p1-chain.log ----------
        $logText = ''
        $deadline = (Get-Date).AddSeconds($TimeoutSec)
        $shotRunning = $false
        $progressCaptured = $false
        $progressAttempts = 0
        $pendingVisibilityDone = $false
        $script:Resource['progressNotification'] = 'not_captured'
        $script:Resource['progressNotificationAttempts'] = 0
        $script:Resource['progressNotificationRecordId'] = ''
        $script:Resource['progressNotificationText'] = ''
        $script:Resource['pendingVisibilityDuringDownload'] = [ordered]@{ status = 'not_observed' }
        $logEverRead = $false
        while ((Get-Date) -lt $deadline) {
            $r = Invoke-Adb @('shell', ("run-as {0} cat {1}" -f $Package, (Quote-RemoteShellPath $ChainLogRel)))
            if ($r.ExitCode -eq 0 -and -not [string]::IsNullOrWhiteSpace($r.Text)) {
                $logText = ($r.Text -replace "`r", '')
                $logEverRead = $true
                $isTerminal = [bool]($logText -match '(?m)^\d+ (PASS|FAIL) ')
                if ((-not $shotRunning) -and ($logText -match '(?m)^\d+ downloading ')) {
                    Save-Screenshot (Join-Path $OutDir 'screenshot-01-running.png') | Out-Null
                    $shotRunning = $true
                }
                # R6a: 首次进入 downloading 且尚未到终态时观测 pending 可见性（仅一次；观测证据，非硬判据）。
                if ((-not $pendingVisibilityDone) -and (-not $isTerminal) -and ($logText -match '(?m)^\d+ downloading ')) {
                    $pendingVisibilityDone = $true
                    $obsAt = (Get-Date).ToString('o')
                    $pvQuery = Get-MediaStorePublicQuery -Projection (Get-MediaStoreDownloadsProjection)
                    $pvLs = Invoke-Adb @('shell', ("ls -l " + (Quote-RemoteShellPath ("/sdcard/{0}/" -f $PublicRelDir.Trim('/')))))
                    $pvObs = Get-PendingVisibilityObservation -QueryOk ([bool]$pvQuery.QueryOk) -QueryExitCode $pvQuery.Result.ExitCode -FailureDetail ([string]$pvQuery.FailureDetail) -Rows $pvQuery.Rows -Projection $pvQuery.Projection -LsExitCode $pvLs.ExitCode -LsText $pvLs.Text -PublicDirName $PublicDirName -RelDir $PublicRelDir -ObservedAt $obsAt
                    $script:Resource['pendingVisibilityDuringDownload'] = [ordered]@{
                        observedAt    = $pvObs.observedAt
                        status        = $pvObs.status
                        queryOk       = [bool]$pvObs.queryOk
                        queryExitCode = $pvObs.queryExitCode
                        failureDetail = $pvObs.failureDetail
                        projection    = $pvObs.projection
                        rows          = $pvObs.rows
                        p1ChainRows   = $pvObs.p1ChainRows
                        pendingSeen   = [bool]$pvObs.pendingSeen
                        visible       = [bool]$pvObs.visible
                        lsExitCode    = $pvObs.lsExitCode
                        names         = @($pvObs.names)
                        sizes         = @($pvObs.sizes)
                    }
                    $pvText = @(
                        ("observedAt={0}" -f $obsAt)
                        ("query projection={0} exit={1} ok={2} failure={3}" -f $pvQuery.Projection, $pvQuery.Result.ExitCode, $pvQuery.QueryOk, $pvQuery.FailureDetail)
                        $pvQuery.Result.Text
                        ("ls_exit={0}" -f $pvLs.ExitCode)
                        $pvLs.Text
                        ("summary status={0} rows={1} p1ChainRows={2} pendingSeen={3} visible={4} names={5}" -f $pvObs.status, $pvObs.rows, $pvObs.p1ChainRows, $pvObs.pendingSeen, $pvObs.visible, (@($pvObs.names) -join ','))
                    ) -join "`r`n"
                    [System.IO.File]::WriteAllText((Join-Path $OutDir 'pending-visibility-during-download.txt'), $pvText, (New-Object System.Text.UTF8Encoding($false)))
                    Write-RunLog ("pending_visibility_during_download status={0} queryOk={1} queryExit={2} failure={3} rows={4} p1ChainRows={5} pendingSeen={6} visible={7} lsExit={8}" -f $pvObs.status, $pvObs.queryOk, $pvObs.queryExitCode, ($pvObs.failureDetail -replace '\s+', ' '), $pvObs.rows, $pvObs.p1ChainRows, $pvObs.pendingSeen, $pvObs.visible, $pvObs.lsExitCode)
                }
                # 可选进度通知：只在最后一条链状态为 downloading（且未 PASS/FAIL）时尝试；命中即停，miss 在 downloading 持续期间重试。
                # 上一窗口实证单次抓取可能早于系统登记 FGS 通知（见 docs/p1/w10-progress-notify-diag.md），故改为窗口内重试。
                if ((-not $progressCaptured) -and (-not $isTerminal) -and $shotRunning -and
                    ($progressAttempts -lt $ProgressCaptureMaxAttempts) -and
                    ((Get-LastChainTaskState -Text $logText) -eq 'downloading')) {
                    $progressAttempts++
                    $progress = Invoke-ProgressNotificationCapture -Attempt $progressAttempts
                    $script:Resource['progressNotification'] = $progress.Status
                    $script:Resource['progressNotificationAttempts'] = $progressAttempts
                    if ($progress.Status -eq 'hit') {
                        $script:Resource['progressNotificationRecordId'] = [string]$progress.RecordId
                        $script:Resource['progressNotificationText'] = [string]$progress.Text
                        $script:ProgressNotification = [ordered]@{
                            status = 'hit'; attempts = $progressAttempts; record_id = [string]$progress.RecordId;
                            text = [string]$progress.Text; title = [string]$progress.Title; hit_file = (Join-Path $OutDir 'dumpsys-notification-progress-hit.txt')
                        }
                    } else {
                        $script:ProgressNotification = [ordered]@{
                            status = [string]$progress.Status; attempts = $progressAttempts; record_id = '';
                            text = ''; title = ''; hit_file = ''
                        }
                    }
                    $progressDecision = Get-ProgressCaptureDecision -Hit $progress.Hit -Attempt $progressAttempts -MaxAttempts $ProgressCaptureMaxAttempts -StillDownloading $true
                    if (-not $progressDecision.Continue) { $progressCaptured = $true }
                }
                if ($isTerminal) { break }
            }
            Start-Sleep -Milliseconds 1000
        }
        if (-not $progressCaptured -and $script:Resource['progressNotification'] -eq 'not_captured') {
            $script:ProgressNotification = [ordered]@{ status = 'miss'; attempts = $progressAttempts; record_id = ''; text = ''; title = ''; hit_file = '' }
        }
        if ($logEverRead) {
            [System.IO.File]::WriteAllText($DeviceLogPath, $logText, (New-Object System.Text.UTF8Encoding($false)))
        }
        Write-RunLog ("log poll finished lines={0} pass_or_fail_seen={1}" -f (($logText -split "`n").Count), ($logText -match '(?m)^\d+ (PASS|FAIL) '))
        if (-not $logEverRead) {
            Get-FailureExtras 'nolog'
            throw ("p1_chain_log_missing: run-as cat {0} returned nothing within {1}s" -f $ChainLogRel, $TimeoutSec)
        }
        $finalShot = Save-Screenshot (Join-Path $OutDir 'screenshot-02-final.png')

        # ---------- 解析与判据 ----------
        $crit = @()
        $linePat = '^(\d+)\s+(\S+)\s+(\S+)\s+(\S+)\s+(-?\d+)\s+(-?\d+)\s+(-?\d+)\s+(\S+)$'
        $entries = @()
        $badLines = @()
        $prevTs = [long]0
        $tsMonotonic = $true
        foreach ($raw in ($logText -split "`n")) {
            $ln = $raw.Trim()
            if ($ln -eq '') { continue }
            if ($ln -match $linePat) {
                $e = [pscustomobject]@{
                    Ts        = [long]$Matches[1]
                    Phase     = [string]$Matches[2]
                    TaskId    = [string]$Matches[3]
                    State     = [string]$Matches[4]
                    Completed = [long]$Matches[5]
                    Total     = [long]$Matches[6]
                    Speed     = [long]$Matches[7]
                    Detail    = [string]$Matches[8]
                }
                if ($e.Ts -lt $prevTs) { $tsMonotonic = $false }
                $prevTs = $e.Ts
                $entries += $e
            } else {
                $badLines += $ln
            }
        }
        if ($badLines.Count -gt 0) { $crit += ("malformed_log_lines=" + $badLines.Count) }
        if (-not $tsMonotonic) { $crit += 'timestamps_not_monotonic' }
        $term = $entries | Where-Object { $_.Phase -eq 'PASS' -or $_.Phase -eq 'FAIL' } | Select-Object -Last 1
        if ($null -eq $term) {
            Get-FailureExtras 'timeout'
            throw ("log_no_terminal_line_within_timeout={0}s" -f $TimeoutSec)
        }
        $taskId = $term.TaskId
        $script:Resource['taskId'] = $taskId
        $taskEntries = @($entries | Where-Object { $_.TaskId -eq $taskId })
        $add = $taskEntries | Where-Object { $_.Phase -eq 'add' } | Select-Object -First 1
        $dl = $taskEntries | Where-Object { $_.Phase -eq 'downloading' } | Select-Object -First 1
        $frozen = $taskEntries | Where-Object { $_.Phase -eq 'paused-frozen' } | Select-Object -First 1
        $resumed = $taskEntries | Where-Object { $_.Phase -eq 'resumed' } | Select-Object -First 1
        $completed = $taskEntries | Where-Object { $_.Phase -eq 'completed' } | Select-Object -First 1
        if ($term.Phase -eq 'FAIL') {
            $crit += ("harness_terminal=FAIL:" + $term.Detail)
        }
        if ($null -eq $add) { $crit += 'missing_phase_add' }
        if ($null -eq $dl) { $crit += 'missing_phase_downloading' } else {
            if ($dl.State -ne 'downloading') { $crit += 'downloading_state_mismatch' }
            if ($dl.Completed -le 0) { $crit += 'downloading_bytes_not_positive' }
        }
        if ($null -eq $frozen) { $crit += 'missing_phase_paused-frozen' } else {
            if ($frozen.State -ne 'paused') { $crit += 'frozen_state_not_paused' }
            if ($frozen.Completed -le 0) { $crit += 'frozen_bytes_not_positive' }
            if ($frozen.Total -gt 0 -and $frozen.Completed -ge $frozen.Total) { $crit += 'frozen_at_total' }
            if ($frozen.Detail -match 'stableMs=(\d+)') {
                if ([long]$Matches[1] -lt 2000) { $crit += 'frozen_stableMs_lt_2000' }
            } else {
                $crit += 'frozen_stableMs_missing'
            }
        }
        if ($null -eq $resumed) { $crit += 'missing_phase_resumed' } else {
            if ($resumed.State -ne 'downloading') { $crit += 'resumed_state_not_downloading' }
            if ($null -ne $frozen -and $resumed.Completed -le $frozen.Completed) { $crit += 'resumed_bytes_not_growing' }
        }
        if ($null -eq $completed) { $crit += 'missing_phase_completed' } else {
            if ($completed.State -ne 'completed') { $crit += 'completed_state_mismatch' }
            if ($completed.Total -ne $SizeBytes) { $crit += ("completed_total_mismatch=" + $completed.Total) }
            if ($completed.Completed -ne $completed.Total) { $crit += 'completed_bytes_ne_total' }
        }
        if ($null -ne $add -and $null -ne $dl -and $null -ne $frozen -and $null -ne $resumed -and $null -ne $completed) {
            if (-not (($add.Ts -le $dl.Ts) -and ($dl.Ts -le $frozen.Ts) -and ($frozen.Ts -le $resumed.Ts) -and ($resumed.Ts -le $completed.Ts))) {
                $crit += 'phase_order_invalid'
            }
        }
        if ($null -ne $frozen -and $null -ne $resumed -and $null -ne $completed) {
            if ($completed.Completed -gt $resumed.Completed) { } else { $crit += 'completed_not_after_resumed_bytes' }
        }

        # ---------- 设备侧文件定位与 SHA-256（private 目标保留原判据；public 目标走公共 Download 判据） ----------
        $find = Invoke-Adb @('shell', ("run-as {0} find {1} -type f" -f $Package, (Quote-RemoteShellPath 'files')))
        $lsDl = Invoke-Adb @('shell', ("run-as {0} ls -l {1}" -f $Package, (Quote-RemoteShellPath 'files/downloads')))
        # H1: 只用直系 test -f 判定私有落点；绝不按 find 全树叶子名判定（.host-stage 属公共目标暂存）。
        $privRelPath = "files/downloads/" + $PublicDirName
        $privProbeCmd = "test -f " + (Quote-RemoteShellPath $privRelPath) + " && echo yes || echo no"
        $privProbe = Invoke-Adb @('shell', ("run-as {0} sh -c {1}" -f $Package, (Quote-RemoteShellPath $privProbeCmd)))
        $deviceFilesText = $find.Text + "`r`n--- ls -l files/downloads ---`r`n" + $lsDl.Text +
            "`r`n--- direct private probe files/downloads/$PublicDirName ---`r`n" + $privProbe.Text
        [System.IO.File]::WriteAllText((Join-Path $OutDir 'device-files.txt'), $deviceFilesText, (New-Object System.Text.UTF8Encoding($false)))
        $allPrivatePaths = @($find.Text -split "`n" | ForEach-Object { $_.Trim() } | Where-Object { $_ -match '^files/.+' })
        $cands = @($allPrivatePaths | Where-Object { ($_ -match '^files/downloads/.+') -and ($_ -notmatch '^files/downloads/\.host-stage/') })
        $deviceSha = ''
        $deviceFile = ''
        $shaLines = @()
        foreach ($c in $cands) {
            $sh = Invoke-Adb @('shell', ("run-as {0} sha256sum {1}" -f $Package, (Quote-RemoteShellPath $c)))
            $outLine = $sh.Text.Trim()
            $shaLines += ("{0}  (exit={1})" -f $outLine, $sh.ExitCode)
            if ($outLine -match '^([0-9A-Fa-f]{64})\s+') {
                $h = $Matches[1].ToUpperInvariant()
                if ($h -eq $expectedSha -and $deviceFile -eq '') { $deviceSha = $h; $deviceFile = $c }
            }
        }
        [System.IO.File]::WriteAllText((Join-Path $OutDir 'sha256-device.txt'), ($shaLines -join "`r`n") + "`r`n", (New-Object System.Text.UTF8Encoding($false)))
        Write-RunLog ("private device file candidates={0} matched={1} file={2} sha256={3}" -f $cands.Count, ($deviceSha -ne ''), $deviceFile, $deviceSha)
        $script:Resource['deviceSha256'] = $deviceSha
        $script:Resource['deviceFile'] = $deviceFile
        $privatePresent = Test-PrivateTargetProbeResult -Text $privProbe.Text -ExitCode $privProbe.ExitCode -PublicDirName $PublicDirName
        $script:Resource['privateTargetFilePresent'] = $privatePresent

        $publicCriteriaSummary = $null
        $publicPublishTimedOut = $false
        $publicPublishLastReason = ''
        if ($PublicTarget -and ($term.Phase -eq 'PASS')) {
            # M2: harness PASS 后宿主发布是异步的；每 500ms 最多 15s 等公共行/is_pending/SHA 全部就绪。
            $pubSw = [System.Diagnostics.Stopwatch]::StartNew()
            $pubAttempts = 0
            while ($true) {
                $pubAttempts++
                $pubSnap = Get-PublicTargetSnapshot -PublicDirName $PublicDirName -RelDir $PublicRelDir -ExpectedSize $SizeBytes -ExpectedSha256 $expectedSha -SkipShaUnlessReady
                $pubObs = Get-PublicPublishObservationStatus -RowFound ($null -ne $pubSnap.Row) -PendingState $pubSnap.PendingState -FileSha256 $pubSnap.FileSha256 -ExpectedSha256 $expectedSha -FileVisible ($pubSnap.VisiblePath -ne '')
                $publicPublishLastReason = $pubObs.Reason
                Write-RunLog ("public publish wait attempt={0} ms={1} rowFound={2} isPending={3} fileVisible={4} shaReady={5} complete={6} reason={7}" -f $pubAttempts, [int]$pubSw.ElapsedMilliseconds, ($null -ne $pubSnap.Row), $pubSnap.PendingState, ($pubSnap.VisiblePath -ne ''), ($pubSnap.FileSha256 -ne ''), $pubObs.Complete, $pubObs.Reason)
                $pubDecision = Get-PublicPollAttemptDecision -ElapsedMs ([int]$pubSw.ElapsedMilliseconds) -IntervalMs 500 -TimeoutMs 15000 -Complete $pubObs.Complete
                if ($pubDecision.Done) {
                    $publicPublishTimedOut = [bool]$pubDecision.TimedOut
                    break
                }
                Start-Sleep -Milliseconds $pubDecision.WaitMs
            }
            $pubSw.Stop()
            $script:Resource['publicPublishWaitAttempts'] = $pubAttempts
            $script:Resource['publicPublishWaitMs'] = [int]$pubSw.ElapsedMilliseconds
            $script:Resource['publicPublishWaitTimedOut'] = $publicPublishTimedOut
            $script:Resource['publicPublishWaitLastReason'] = $publicPublishLastReason
            Write-RunLog ("public publish wait finished attempts={0} elapsedMs={1} timedOut={2} lastReason={3}" -f $pubAttempts, [int]$pubSw.ElapsedMilliseconds, $publicPublishTimedOut, $publicPublishLastReason)
        }

        if (-not $PublicTarget) {
            Write-RunLog ("public Download criteria not_applicable targetRef={0} (private file criterion retained)" -f $(if ($TargetRef -eq '') { 'default/private' } else { $TargetRef }))
            if ($deviceSha -eq '') { $crit += 'device_file_sha256_not_matched' } elseif ($deviceSha -ne $expectedSha) { $crit += 'device_sha_ne_expected' }
        } else {
            $publicSnapshot = Get-PublicTargetSnapshot -PublicDirName $PublicDirName -RelDir $PublicRelDir -ExpectedSize $SizeBytes -ExpectedSha256 $expectedSha
            [System.IO.File]::WriteAllText((Join-Path $OutDir 'public-download.txt'), $publicSnapshot.EvidenceText, (New-Object System.Text.UTF8Encoding($false)))
            [System.IO.File]::WriteAllText((Join-Path $OutDir 'sha256-public-device.txt'), ($publicSnapshot.FileShaLine + "`r`n"), (New-Object System.Text.UTF8Encoding($false)))
            $sizeField = ''
            if ($null -ne $publicSnapshot.Row) { $sizeField = Get-MediaStoreRowSize $publicSnapshot.Row }
            $effectiveQueryExit = $publicSnapshot.EffectiveQuery.Result.ExitCode
            if ((-not $publicSnapshot.QueryOk) -and ($effectiveQueryExit -eq 0)) { $effectiveQueryExit = -1 }
            $publicCriteria = Get-PublicTargetCriteriaResult -QueryExitCode $effectiveQueryExit -RowCount $publicSnapshot.RowCount -PendingState $publicSnapshot.PendingState -PendingConfirmedBy $publicSnapshot.PendingConfirmedBy -FileSha256 $publicSnapshot.FileSha256 -FileShaMethod $publicSnapshot.FileShaMethod -ExpectedSha256 $expectedSha -VisiblePath $publicSnapshot.VisiblePath -SizeField $sizeField -ExpectedSize $SizeBytes -PrivatePresent $privatePresent
            foreach ($pc in $publicCriteria.Criteria) { $crit += [string]$pc }
            if ($publicPublishTimedOut) {
                $timeoutReason = $publicPublishLastReason
                if ([string]::IsNullOrWhiteSpace($timeoutReason)) { $timeoutReason = 'unknown' }
                $crit += ("public_publish_wait_timeout:" + $timeoutReason)
            }
            $confirmedBy = 'unverified'
            if (($publicSnapshot.PendingState -eq '0') -and ($publicSnapshot.PendingConfirmedBy -ne '')) { $confirmedBy = $publicSnapshot.PendingConfirmedBy }
            Write-RunLog ("public evidence queryExit={0} queryOk={1} queryFailure={2} projection={3} projectionStep={4} source={5} rows={6} rowFound={7} path={8} sha256={9} method={10} isPending={11} pendingBy={12} pendingVerification={13} sizeField={14} criteria={15}" -f $publicSnapshot.EffectiveQuery.Result.ExitCode, $publicSnapshot.QueryOk, $publicSnapshot.EffectiveQuery.FailureDetail, $publicSnapshot.EffectiveQuery.Projection, $publicSnapshot.ProjectionStep, $publicSnapshot.EffectiveSource, $publicSnapshot.RowCount, ($null -ne $publicSnapshot.Row), $publicSnapshot.VisiblePath, $publicSnapshot.FileSha256, $publicSnapshot.FileShaMethod, $publicSnapshot.PendingState, $confirmedBy, $publicSnapshot.PendingVerification, $sizeField, ($publicCriteria.Criteria -join ','))
            $script:Resource['publicMediaRowCount'] = $publicSnapshot.RowCount
            $script:Resource['publicMediaRowFound'] = ($null -ne $publicSnapshot.Row)
            $script:Resource['publicFile'] = $publicSnapshot.VisiblePath
            $script:Resource['publicSha256'] = $publicSnapshot.FileSha256
            $script:Resource['publicSha256Method'] = $publicSnapshot.FileShaMethod
            $script:Resource['publicIsPending'] = $publicSnapshot.PendingState
            $script:Resource['isPendingConfirmedBy'] = $confirmedBy
            $script:Resource['publicQueryProjection'] = $publicSnapshot.EffectiveQuery.Projection
            $script:Resource['publicQueryExitCode'] = $publicSnapshot.EffectiveQuery.Result.ExitCode
            $script:Resource['publicQueryOk'] = [bool]$publicSnapshot.QueryOk
            $script:Resource['publicQueryFailureDetail'] = [string]$publicSnapshot.EffectiveQuery.FailureDetail
            $script:Resource['publicProjectionStep'] = [string]$publicSnapshot.ProjectionStep
            $script:Resource['isPendingVerification'] = [string]$publicSnapshot.PendingVerification
            $script:Resource['publicSizeField'] = [string]$sizeField
            $script:Resource['publicPendingQueryAttempted'] = $publicSnapshot.PendingQueryAttempted
            $publicCriteriaSummary = [ordered]@{
                status   = $publicCriteria.Status
                failures = @($publicCriteria.Criteria)
            }
            $script:Resource['publicCriteria'] = $publicCriteriaSummary
        }

        # ---------- R6b 同名冲突（第二次运行；默认开启；-SkipSecondRun / -SameNameSecondRun $false 跳过） ----------
        $script:SameName = [ordered]@{
            enabled = [bool]$script:SecondRunEnabled; status = 'NOT_RUN'; rowsBefore = $null; rowsAfter = $null;
            names = @(); secondPass = $null; reason = 'not_run'; rows = @(); cleanup = $null
        }
        if (-not $script:SecondRunEnabled) {
            $script:SameName.status = 'SKIPPED'
            if ([bool]$SkipSecondRun) { $script:SameName.reason = 'skipped_by_SkipSecondRun' }
            else { $script:SameName.reason = 'disabled_by_SameNameSecondRun_false' }
        } elseif (-not $PublicTarget) {
            $script:SameName.status = 'SKIPPED'
            $script:SameName.reason = 'not_applicable_public_target'
        } elseif ($crit.Count -gt 0) {
            $script:SameName.status = 'SKIPPED'
            $script:SameName.reason = 'first_run_criteria_failed'
        } else {
            $firstRows = 0
            if ($null -ne $publicSnapshot) { $firstRows = [int]$publicSnapshot.RowCount }
            $firstLineCount = Get-ChainLogLineCount -Text $logText
            $script:SameName.rowsBefore = $firstRows
            $sameNameResult = Invoke-SameNameSecondRun -ExpectedSha256 $expectedSha -ExpectedSize $SizeBytes -DeviceUrl $deviceUrl -TargetRef $TargetRef -FirstRows $firstRows -FirstLineCount $firstLineCount -TimeoutSec $TimeoutSec
            $script:SameName = [ordered]@{
                enabled = $true
                status = $sameNameResult.status
                rowsBefore = $sameNameResult.rowsBefore
                rowsAfter = $sameNameResult.rowsAfter
                names = @($sameNameResult.names)
                secondPass = [bool]$sameNameResult.secondPass
                reason = $sameNameResult.reason
                rows = @($sameNameResult.rows)
                queryOk = $sameNameResult.queryOk
                queryFailureDetail = $sameNameResult.queryFailureDetail
                terminal = $sameNameResult.terminal
                logReset = $sameNameResult.logReset
                logLines = $sameNameResult.logLines
                criteria = @($sameNameResult.criteria)
                cleanup = [ordered]@{ remaining = $sameNameResult.cleanupRemaining; lines = @($sameNameResult.cleanup) }
            }
            if (@($sameNameResult.criteria).Count -gt 0) { $crit += @($sameNameResult.criteria) }
        }
        $script:Resource['sameName'] = $script:SameName

        # ---------- 通知检查（M5: 与 hostops 主链分开记录/判定） ----------
        $notifText = Get-NotificationDump
        $nameMatch = ''
        if ($null -ne $add -and $add.Detail -match 'name=([^,]+)') { $nameMatch = $Matches[1] }
        $notifFound = Test-TaskNotificationPresent -DumpText $notifText -PackageName $Package -TaskName $nameMatch
        $notifPerm = Get-NotificationPermissionAssessment -Sdk $sdk -PackageDumpText $pkgDumpAfter.Text -NotificationDumpText $notifText -PermissionDialogOutcome $permOutcome -PackageName $Package
        $notifStatus = Get-CompletionNotificationStatus -Found $notifFound -PermissionGranted $notifPerm.EffectiveGranted
        Write-RunLog ("completion_notification status={0} found={1} permission_granted={2} package_granted={3} dialog={4} stats_found={5} posted={6} blocked={7} blocked_evidence={8} taskName={9}" -f $notifStatus.Status, $notifFound, $notifPerm.EffectiveGranted, $notifPerm.PackageGranted, $permOutcome, $notifPerm.StatsFound, $notifPerm.PostedByApp, $notifPerm.BlockedCount, $notifPerm.BlockedEvidence, $nameMatch)
        $script:Resource['notificationFound'] = $notifFound
        $script:Resource['notificationPermissionGranted'] = [bool]$notifPerm.EffectiveGranted
        $script:Resource['notificationPermissionPackageGranted'] = $notifPerm.PackageGranted
        $script:Resource['notificationBlockedCount'] = $notifPerm.BlockedCount
        $script:Resource['notificationPostedByApp'] = $notifPerm.PostedByApp
        $script:Resource['notificationBlockedEvidence'] = [bool]$notifPerm.BlockedEvidence
        $script:CompletionNotification = [ordered]@{
            status                    = $notifStatus.Status
            found                     = $notifFound
            permission_granted        = [bool]$notifPerm.EffectiveGranted
            package_granted           = $notifPerm.PackageGranted
            permission_dialog         = $permOutcome
            notification_blocked_count = $notifPerm.BlockedCount
            notification_posted_by_app = $notifPerm.PostedByApp
            notification_stats_found  = [bool]$notifPerm.StatsFound
            blocked_evidence          = [bool]$notifPerm.BlockedEvidence
            reason                    = $notifStatus.Reason
        }

        # ---------- fixture 请求日志补充证据（非硬判据） ----------
        # fixture.log 由 fixture-server 以 appendFileSync 追加写；用共享读打开，若仍遇 IOException 则停服后补读。
        $range206 = $false
        $script:Resource['range206Seen'] = $false
        if (Test-Path -LiteralPath $FixtureLog) {
            try {
                $flText = Read-TextFileShared -Path $FixtureLog
                $range206 = (($flText -match 'status=206') -and ($flText -match 'range=bytes='))
                Write-RunLog ("fixture range206_seen={0}" -f $range206)
                $script:Resource['range206Seen'] = $range206
            } catch {
                $script:FixtureLogNeedPostStopRead = $true
                Write-RunLog ("fixture log busy while server running; will re-read after stop: " + $_.Exception.Message)
            }
        } else {
            Write-RunLog 'fixture range206_seen=False (fixture.log absent)'
        }

        $script:HostopsCriteria = [ordered]@{
            status                    = $(if ($crit.Count -eq 0) { 'PASS' } else { 'FAIL' })
            failures                  = @($crit)
            harness_terminal_phase    = $term.Phase
            harness_terminal_detail   = $term.Detail
            private_target_file_present = [bool]$privatePresent
            public                    = $publicCriteriaSummary
        }
        if ($crit.Count -gt 0) {
            Get-FailureExtras 'fail'
            throw ("criteria_failed: " + ($crit -join '; '))
        }
        if ($notifStatus.Status -eq 'FAIL') {
            Get-FailureExtras 'fail'
            throw ("criteria_failed: " + $notifStatus.Reason)
        }
        $script:Result = 'PASS'
        if ($notifStatus.Status -eq 'UNVERIFIED(permission)') {
            $script:Reason = 'hostops_criteria_passed; completion_notification=UNVERIFIED(permission)'
        } else {
            $script:Reason = 'all_criteria_passed'
        }
        $script:ExitCode = 0
        $terminalSeen = $true
    }
} catch {
    $msg = $_.Exception.Message
    if ($script:Result -ne 'WHATIF') {
        $outcome = Get-FailureOutcome -Stage $script:Stage
        $offlineAbort = [bool]($msg -match '^ABORT:DEVICE_OFFLINE')
        if (($outcome.Result -eq 'FAIL') -and (-not $offlineAbort)) {
            $script:Result = 'FAIL'
            $script:ExitCode = 1
            if ($msg -notmatch '^criteria_failed:') {
                try { Get-FailureExtras 'exception' } catch { }
            }
            Write-RunLog ("FAIL stage=run reason={0}" -f ($msg -replace '\s+', ' '))
        } else {
            $script:Result = 'ABORT'
            $script:ExitCode = 2
            Write-RunLog ("ABORT stage={0} reason={1}" -f $script:Stage, ($msg -replace '\s+', ' '))
        }
        $script:Reason = ($msg -replace '\s+', ' ')
    }
} finally {
    if (-not $script:PlanOnly -and $script:Started) {
        $cleanupBad = @(Invoke-Cleanup)
        $script:Resource['cleanupIssues'] = @($cleanupBad)
        if ($cleanupBad.Count -gt 0 -and $script:ExitCode -eq 0) {
            $script:Result = 'FAIL'
            $script:Reason = 'cleanup_failed: ' + ($cleanupBad -join '; ')
            $script:ExitCode = 1
        } elseif ($cleanupBad.Count -gt 0) {
            $script:Reason = $script:Reason + ' | cleanup_failed: ' + ($cleanupBad -join '; ')
        }
    }
    if (-not $script:PlanOnly -and $HostPreflightOnly -and $null -ne $script:FixtureProc) {
        try {
            $stopLines = @(Stop-FixtureServer)
            if ($stopLines.Count -gt 0) {
                Add-Content -LiteralPath $CleanupLog -Value (($stopLines -join "`r`n") + "`r`n") -Encoding UTF8
                Write-RunLog ("host preflight cleanup:`n" + ($stopLines -join "`r`n"))
            }
        } catch {
            Write-RunLog ("host preflight cleanup error: " + $_.Exception.Message)
        }
    }
    if ($script:FixtureLogNeedPostStopRead -and (Test-Path -LiteralPath $FixtureLog)) {
        try {
            $flTextPost = [System.IO.File]::ReadAllText($FixtureLog)
            $r206 = (($flTextPost -match 'status=206') -and ($flTextPost -match 'range=bytes='))
            $script:Resource['range206Seen'] = $r206
            Write-RunLog ("fixture range206_seen={0} (post-stop read)" -f $r206)
        } catch {
            Write-RunLog ("fixture log post-stop read failed: " + $_.Exception.Message)
        }
    }
    try {
        $baseSummary = [ordered]@{
            result      = $script:Result
            reason      = $script:Reason
            timestamp   = (Get-Date).ToString('o')
            serial      = $Serial
            port        = $Port
            package       = $Package
            targetRef     = $TargetRef
            publicDirName = $PublicDirName
            sizeBytes     = $SizeBytes
            throttleBps   = $ThrottleBps
            timeoutSec  = $TimeoutSec
            outDir      = $OutDir
            terminal    = $terminalSeen
            hostops_criteria = $script:HostopsCriteria
            completion_notification = $script:CompletionNotification
            progress_notification = $script:ProgressNotification
            sameName    = $script:SameName
            cleanupIssues = @($script:Resource['cleanupIssues'])
            cleanupDecision = [string]$script:CleanupDecision
            cleanupManualRequired = [bool]$script:CleanupManualRequired
            deviceCleanupPending = [bool]$script:DeviceCleanupPending
            resources   = $script:Resource
        }
        $summary = New-ResultSummaryObject -Base $baseSummary -ScriptSha256 $ScriptSelfSha256 -ScriptPath $PSCommandPath -ScriptBytes $ScriptSelfBytes -ScriptLines $ScriptSelfLines
        [System.IO.File]::WriteAllText($ResultPath, ($summary | ConvertTo-Json -Depth 6), (New-Object System.Text.UTF8Encoding($false)))
    } catch {
        Write-Host ("result.json write failed: " + $_.Exception.Message)
    }
    Write-Host ("VERDICT result={0} exit={1} reason={2}" -f $script:Result, $script:ExitCode, $script:Reason)
}
exit $script:ExitCode
