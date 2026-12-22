#requires -Version 5.1
<#
.SYNOPSIS
  CH-A H-04 SAF ops 短窗脚本：saf: 目标的 deleteEntry / close(abort) / 错误码 -2/-4/-3 / H2 幂等 / 内存与树遍历路径设备证据。
  受测 APK：build/apk/XDownload-Mobile-P2-safops-debug.apk（含 xdSafOpsProbe / xdSafVerify / xdP1Url 调试探针，debug 包 cn.xdownload.mobile.dev）。

.DESCRIPTION
  流程：主机校验（APK SHA/清单/参数/脚本接线）→ 设备在线预检 → 启动 fixture-server（仅 127.0.0.1:<Port>）→
  adb reverse 仅本端口 → 安装 dev APK → pm clear → 授予通知权限 →
  ① SAF 选树：am start --ez xdPickSaf true → 由 LEAD/操作员在手机系统选择器选择 内部存储/Download/XDownload → 使用此文件夹 → 允许
     （脚本不点击系统选树 UI；仅当 permissioncontroller 通知权限弹窗出现时点「允许」）→ 轮询 run-as cat files/saf-tree.txt ≤180s，
     校验 result=ok、uri=content://.../tree/primary%3ADownload%2FXDownload、persisted_flags=3、requested_flags=3。
  ② 引擎预热：force-stop（保留数据/持久 SAF 授权）→ 普通启动（无 extras）→ 前台 + files/engine 出现 ≤20s。
  ③ 主链：P1ChainHarness（--es xdP1Url <6MiB 限速 URL> --es xdP1Target saf:<uri>）→ 等 files/p1-chain.log PASS。
     （引擎内 AndroidHostOps 完成 openWrite/写入/close(commit=1)，内存 entry 在 close 时移除）
  ④ 探针 xdSafOpsProbe（app 进程内直调 AndroidHostOps + EngineClient.callRaw）：
     - 错误码：未授权 tree URI → -2；非法 targetRef/relPath → -4；bogus:foo → -3；closeFile 未命中 commit=false→0 / true→-1；deleteEntry 未命中→0；
     - 直调 abort：openWrite → closeFile(commit=false) → 文档不存在 → 重复 close(commit=false)=0；
     - 直调 commit=true → deleteEntry 树遍历路径删除 → 不存在 → 重复 deleteEntry=0；
     - 直调内存 entry 路径：openWrite（不 closeFile）→ deleteEntry 命中内存 map → 不存在；
     - 引擎路径（已完成任务）：task.action remove {deleteFiles:true} → 原始响应落日志 → 文档不存在 → 再次 remove 记录契约结果（期望 item.ok=false + E_NOT_FOUND）；
     - 引擎路径（下载中任务）：task.add 8MiB 慢速 SAF 任务（throttleBps=262144）→ downloading 且 completedBytes>0 → remove {deleteFiles:true}
       （Go abortOpenHostLocked → closeFile(commit=false) → deleteEntry）→ 原始响应落日志 → 文档不存在 → 再次 remove 记录契约结果。
     探针日志 files/saf-ops-probe.log（每行 key=value，值 URL 编码，raw= 引擎原始响应）。
  ⑤ 物理路径补充核对：adb shell ls -l <SAF 物理目录> 确认测试文件均不在（ls 不可用记 WARN，不阻断；存在则 FAIL）。
  ⑥ 收尾（无论成败）：停 fixture、仅 reverse --remove tcp:<Port>、force-stop、KEYCODE_HOME、pm clear、
     adb uninstall cn.xdownload.mobile.dev（会撤销 SAF 授权；不卸载/不清真实包 cn.xdownload.mobile）、
     清理本轮 /sdcard/xd-safops-*.xml 临时文件、核对 pm list packages 仅剩真实包。
  -WhatIf：仅主机校验并打印计划，不启动服务/不调用 adb（exit 0）。
  -HostPreflightOnly：主机预检（APK/参数/夹具 main 完整性 + abort 头信息 + fixture.log 共享读），随后停 fixture；不调用 adb（exit 0）。
  -SelfTest：纯函数单测（无 adb）。

.NOTES
  运行期不读 run.log（runner 约束见 mobile/docs/p1/saf-ops-window-execution.md）。
  退出码：0 = PASS 且收尾成功；1 = FAIL；2 = ABORT（参数/主机校验/设备预检未过）。
  真机通道审批与 coord_release 由窗口 runner 负责，本脚本不调用 coord。
#>
param(
    [string]$Serial = '192.168.200.161:5555',
    [int]$Port = 18773,
    [string]$Apk = '',
    [string]$OutDir = '',
    [string]$ExpectedSha256 = '',
    [int]$EnginePrepTimeoutMs = 20000,
    [int]$SafPickTimeoutMs = 180000,
    [int]$ChainTimeoutMs = 110000,
    [int]$ProbeTimeoutMs = 90000,
    [int]$PermTimeoutMs = 10000,
    [string]$SafTreeDocIdContains = 'Download/XDownload',
    [int]$MainSize = 6291456,
    [int]$MainSeed = 7,
    [int]$AbortSize = 8388608,
    [int]$AbortSeed = 9,
    [int]$AbortThrottleBps = 262144,
    [string]$Adb = 'adb',
    [string]$Node = 'node',
    [switch]$WhatIf,
    [switch]$HostPreflightOnly,
    [switch]$SelfTest
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 2.0
$script:PlanOnly = [bool]$WhatIf
$script:Serial = $Serial

# 固定测试专用包；真实包 cn.xdownload.mobile 只出现在只读包列表核对，绝不参与任何命令。
$Package = 'cn.xdownload.mobile.dev'
$RealPackage = 'cn.xdownload.mobile'
$Activity = 'cn.xdownload.mobile.MainActivity'
$PermissionControllerPackage = 'com.android.permissioncontroller'
$PermDumpRemote = '/sdcard/xd-safops-perm.xml'
$TempFilesRemote = @('/sdcard/xd-safops-perm.xml')

$SafProviderAuthority = 'com.android.externalstorage.documents'
$SafTreeRelFile = 'files/saf-tree.txt'
$ProbeLogRelFile = 'files/saf-ops-probe.log'
$ChainLogRelFile = 'files/p1-chain.log'
$TasksJsonRelFile = 'files/engine/db/tasks.json'
$MainFileName = 'p1-chain.bin'
$AbortFileName = 'h04-saf-abort.bin'
$DirectProbeFiles = @('h04-abort-direct.bin', 'h04-commit-tree.bin', 'h04-mem-delete.bin')

# UI 文案（zh-CN；仅用于 permissioncontroller 通知权限弹窗识别）
$TxtAllow = '允许'

$script:Started = $false
$script:Stage = 'preflight'
$script:Result = 'ABORT'
$script:Reason = ''
$script:ExitCode = 2
$script:FixtureProc = $null
$script:ReverseAdded = $false
$script:DeviceOffline = $false
$script:Resource = [ordered]@{}
$script:Failures = @()
$script:Apk = $Apk
$script:SafOps = [ordered]@{
    status = 'NOT_RUN'; failures = @()
    pickOutcome = 'not_run'; safTreeRaw = ''; safTreeResult = ''; safTreeUri = ''; safTreePersistedFlags = ''
    safTreeRequestedFlags = ''; safTreeError = ''; safTreeDocId = ''; safTreeRelPath = ''; physicalDir = ''
    targetRef = ''; chainTaskId = ''; chainPass = 'NOT_RUN'
    probeAssessment = 'NOT_RUN'; probePassed = -1; probeFailed = -1; probeTotal = 0
    deleteEntryEngineCompleted = 'NOT_RUN'; deleteEntryRepeat = 'NOT_RUN'
    abortEngineActive = 'NOT_RUN'; abortEngineClose = 'NOT_RUN'; abortEngineRepeat = 'NOT_RUN'
    directAbortClose = 'NOT_RUN'; directAbortDeleted = 'NOT_RUN'
    errorMinus2 = 'NOT_RUN'; errorMinus4 = 'NOT_RUN'; errorMinus3 = 'NOT_RUN'; idempotencyH2 = 'NOT_RUN'
    deleteEntryMemoryPath = 'NOT_RUN'; deleteEntryTreePath = 'NOT_RUN'
    physicalMainAbsent = 'NOT_RUN'; physicalAbortAbsent = 'NOT_RUN'; physicalDirectResidueAbsent = 'NOT_RUN'
    probeLogCopied = $false
}

$ScriptDir = $PSScriptRoot
$AndroidDir = Split-Path -Parent $ScriptDir
$MobileDir = Split-Path -Parent $AndroidDir
$ServerScript = Join-Path (Join-Path $MobileDir 'tools') 'fixture-server\server.mjs'
$FixtureRoot = Join-Path (Join-Path $MobileDir 'contracts') 'examples'
$SumsPathSafOps = Join-Path (Join-Path (Join-Path $AndroidDir 'build') 'safops') 'SHA256SUMS.txt'

if ([string]::IsNullOrWhiteSpace($OutDir)) {
    if ($SelfTest) {
        $OutDir = Join-Path ([System.IO.Path]::GetTempPath()) 'xd-cha-safops-selftest'
    } else {
        $OutDir = Join-Path (Join-Path (Join-Path $MobileDir 'docs') 'p1\evidence') ('cha-safops-' + (Get-Date -Format 'yyyyMMdd-HHmmss'))
    }
}
$OutDir = [System.IO.Path]::GetFullPath($OutDir)
if (-not (Test-Path -LiteralPath $OutDir)) { New-Item -ItemType Directory -Path $OutDir -Force | Out-Null }
if ([string]::IsNullOrWhiteSpace($Apk)) {
    $Apk = Join-Path (Join-Path (Join-Path $AndroidDir 'build') 'apk') 'XDownload-Mobile-P2-safops-debug.apk'
} elseif (-not [System.IO.Path]::IsPathRooted($Apk)) {
    $Apk = Join-Path (Get-Location).Path $Apk
}
$script:Apk = [System.IO.Path]::GetFullPath($Apk)

$RunLog = Join-Path $OutDir 'run.log'
$FixtureLog = Join-Path $OutDir 'fixture.log'
$FixtureOut = Join-Path $OutDir 'fixture-stdout.raw.log'
$FixtureErr = Join-Path $OutDir 'fixture-stderr.raw.log'
$PreflightPath = Join-Path $OutDir 'preflight.txt'
$CleanupLog = Join-Path $OutDir 'cleanup.log'
$ResultPath = Join-Path $OutDir 'result.json'

$MainUrl = ("http://127.0.0.1:{0}/files/{1}?size={2}&seed={3}&throttleBps=524288" -f $Port, $MainFileName, $MainSize, $MainSeed)
$AbortUrl = ("http://127.0.0.1:{0}/files/{1}?size={2}&seed={3}&throttleBps={4}" -f $Port, $AbortFileName, $AbortSize, $AbortSeed, $AbortThrottleBps)

function Write-RunLog {
    param([string]$Message)
    $line = ('[{0}] {1}' -f (Get-Date -Format 'HH:mm:ss.fff'), $Message)
    Write-Host $line
    Add-Content -LiteralPath $RunLog -Value $line -Encoding UTF8
}

function Write-Preflight {
    param([string]$Text)
    Add-Content -LiteralPath $PreflightPath -Value $Text -Encoding UTF8
}

function Add-Failure {
    param([string]$Code)
    if ([string]::IsNullOrWhiteSpace($Code)) { return }
    if (-not ($script:Failures -contains $Code)) { $script:Failures += $Code }
}

function Set-Criterion {
    param([string]$Name, [bool]$Ok, [string]$Reason = '')
    if ($Ok) { $script:SafOps[$Name] = 'PASS'; return }
    $script:SafOps[$Name] = 'FAIL'
    $why = $Name + '_failed'
    if (-not [string]::IsNullOrWhiteSpace($Reason)) { $why = $Name + ':' + $Reason }
    if (-not (@($script:SafOps.failures) -contains $why)) { $script:SafOps.failures = @(@($script:SafOps.failures) + $why) }
    Add-Failure $why
}

# ===================== 基础工具（自 cha-pre-review-test.ps1 复用） =====================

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
        if ($restLower -match '(^|\s)pm\s+(list|path)(\s|$)') { return 60000 }
        if ($restLower -match '(^|\s)getprop(\s|$)') { return 60000 }
        return 30000
    }
    return 30000
}

function New-AdbResultObject {
    param(
        [string]$StdOut = '', [string]$StdErr = '', [int]$ExitCode = 0, [bool]$TimedOut = $false,
        [int]$TimeoutMs = 30000, [int]$ElapsedMs = 0, [string]$ProcessError = '', [string]$CommandSummary = ''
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
        Lines = $arr; Text = ($arr -join "`n"); ExitCode = $code
        TimedOut = [bool]$TimedOut; TimeoutMs = $TimeoutMs; ElapsedMs = $ElapsedMs
    }
}

function Invoke-AdbProcessCore {
    param([string[]]$AdbArgs, [int]$TimeoutMs = 30000, [string]$BinaryOutPath = '')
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
    if ($timedOut) { $exitCode = 124 }
    elseif (($processError -ne '') -and ($exitCode -eq 0)) { $exitCode = -1 }
    return [pscustomobject]@{ TimedOut = $timedOut; ExitCode = $exitCode; StdOut = $stdOut; StdErr = $stdErr; ProcessError = $processError; ElapsedMs = [int]$sw.ElapsedMilliseconds }
}

function Invoke-Adb {
    param([string[]]$AdbArgs, [int]$TimeoutMs = 30000)
    if (-not $PSBoundParameters.ContainsKey('TimeoutMs')) { $TimeoutMs = Get-AdbTimeoutMs -AdbArgs $AdbArgs }
    if ($TimeoutMs -le 0) { $TimeoutMs = 30000 }
    $core = Invoke-AdbProcessCore -AdbArgs $AdbArgs -TimeoutMs $TimeoutMs
    $summary = ((@($AdbArgs) | ForEach-Object { [string]$_ }) -join ' ')
    if ($summary.Length -gt 160) { $summary = $summary.Substring(0, 160) + '...' }
    return (New-AdbResultObject -StdOut ([string]$core.StdOut) -StdErr ([string]$core.StdErr) -ExitCode ([int]$core.ExitCode) -TimedOut ([bool]$core.TimedOut) -TimeoutMs $TimeoutMs -ElapsedMs ([int]$core.ElapsedMs) -ProcessError ([string]$core.ProcessError) -CommandSummary $summary)
}

function Invoke-AdbBinaryToFile {
    param([string[]]$AdbArgs, [string]$Path, [int]$TimeoutMs = 15000)
    if ($TimeoutMs -le 0) { $TimeoutMs = Get-AdbTimeoutMs -AdbArgs $AdbArgs }
    $core = Invoke-AdbProcessCore -AdbArgs $AdbArgs -TimeoutMs $TimeoutMs -BinaryOutPath $Path
    $summary = ((@($AdbArgs) | ForEach-Object { [string]$_ }) -join ' ')
    if ($summary.Length -gt 160) { $summary = $summary.Substring(0, 160) + '...' }
    return (New-AdbResultObject -StdOut '' -StdErr ([string]$core.StdErr) -ExitCode ([int]$core.ExitCode) -TimedOut ([bool]$core.TimedOut) -TimeoutMs $TimeoutMs -ElapsedMs ([int]$core.ElapsedMs) -ProcessError ([string]$core.ProcessError) -CommandSummary $summary)
}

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

function Test-AdbDeviceOnline {
    param([string]$SerialArg = '', [int]$TimeoutMs = 10000)
    $effectiveSerial = $script:Serial
    if (-not [string]::IsNullOrWhiteSpace($SerialArg)) { $effectiveSerial = $SerialArg.Trim() }
    $r = Invoke-Adb -AdbArgs @('devices') -TimeoutMs $TimeoutMs
    $online = $false
    if ((-not $r.TimedOut) -and ($r.ExitCode -eq 0)) {
        $online = Test-AdbDeviceOnlineFromOutput -Text $r.Text -Serial $effectiveSerial
    }
    return [pscustomobject]@{ Online = [bool]$online; TimedOut = [bool]$r.TimedOut; ExitCode = $r.ExitCode; Text = $r.Text }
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

function Quote-RemoteShellPath {
    param([string]$Path)
    if ($null -eq $Path) { $Path = '' }
    return ("'" + $Path.Replace("'", "'\''") + "'")
}

# adb shell 会把参数拼成一条命令交给设备 sh；含 & ? % 括号等的值必须整体单引号包裹（内部单引号转义为 '\''）。
function Quote-DeviceShellArg {
    param([string]$Value)
    if ($null -eq $Value) { $Value = '' }
    return ("'" + $Value.Replace("'", "'\''") + "'")
}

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

function Get-JsonProperty {
    param($Obj, [string]$Name)
    if ($null -eq $Obj) { return $null }
    $p = $Obj.PSObject.Properties[$Name]
    if ($null -eq $p) { return $null }
    return $p.Value
}

function ConvertFrom-ProbeKeyValues {
    param([string]$Line)
    $map = @{}
    if ([string]::IsNullOrWhiteSpace($Line)) { return $map }
    foreach ($tok in ($Line.Trim() -split '\s+')) {
        $i = $tok.IndexOf('=')
        if ($i -gt 0) {
            $k = $tok.Substring(0, $i)
            $v = $tok.Substring($i + 1)
            try { $v = [System.Uri]::UnescapeDataString($v) } catch { }
            $map[$k] = $v
        }
    }
    return $map
}

function Get-ProbeLines {
    param([string]$Text)
    $lines = @()
    if ([string]::IsNullOrWhiteSpace($Text)) { return @() }
    foreach ($raw in ($Text -split "`r?`n")) {
        if ([string]::IsNullOrWhiteSpace($raw)) { continue }
        $lines += [pscustomobject]@{ Raw = $raw; Fields = (ConvertFrom-ProbeKeyValues -Line $raw) }
    }
    return @($lines)
}

function Test-ProbeFinishLine {
    param([string]$Text)
    if ([string]::IsNullOrWhiteSpace($Text)) { return $false }
    return [bool]($Text -match '(?m)^(?:time=\d+\s+op=finish\s+ok=(?:true|false)\b|\d+\s+op=finish(?:\s|$))')
}

function ConvertTo-ProbeEncodedValue {
    param([string]$Value)
    if ($null -eq $Value) { return '' }
    return ($Value.Replace('%', '%25').Replace(' ', '%20').Replace("`t", '%09').Replace("`r", '%0D').Replace("`n", '%0A'))
}

function Get-EnginePrepDecision {
    param([int]$ElapsedMs, [int]$IntervalMs = 500, [int]$TimeoutMs = 20000, [bool]$EngineDirPresent = $false, [bool]$AppForeground = $false)
    if ($EngineDirPresent -and $AppForeground) { return [pscustomobject]@{ State = 'ready'; Reason = ''; WaitMs = 0 } }
    if ($ElapsedMs -ge $TimeoutMs) {
        $reason = 'engine_not_initialized'
        if ($EngineDirPresent -and (-not $AppForeground)) { $reason = 'engine_prep_foreground_timeout' }
        return [pscustomobject]@{ State = 'timeout'; Reason = $reason; WaitMs = 0 }
    }
    $remaining = $TimeoutMs - $ElapsedMs
    $waitMs = [int][Math]::Min($IntervalMs, $remaining)
    if ($waitMs -lt 0) { $waitMs = 0 }
    $reason = 'waiting_for_engine_dir'
    if ($EngineDirPresent -and (-not $AppForeground)) { $reason = 'waiting_for_foreground' }
    return [pscustomobject]@{ State = 'wait'; Reason = $reason; WaitMs = $waitMs }
}

function Get-FixturePreflightAbortReason {
    param([bool]$PortBusy, [bool]$HealthOk, [bool]$ProcessExited)
    if ($PortBusy) { return 'port_in_use' }
    if ($ProcessExited) { return 'fixture_process_exited' }
    if (-not $HealthOk) { return 'fixture_server_not_ready' }
    return ''
}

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
    } catch { $portBusy = $false }
    if ($portBusy) { throw ("port_in_use: 127.0.0.1:{0} already listening" -f $Port) }
    $serverArgs = @(
        (Quote-Arg $ServerScript), '--host', '127.0.0.1', '--port', ("{0}" -f $Port),
        '--root', (Quote-Arg $FixtureRoot), '--log-file', (Quote-Arg $FixtureLog)
    )
    $script:FixtureProc = Start-Process -FilePath $Node -ArgumentList $serverArgs -RedirectStandardOutput $FixtureOut -RedirectStandardError $FixtureErr -PassThru -WindowStyle Hidden
    Write-RunLog ("fixture server started pid={0} port={1}" -f $script:FixtureProc.Id, $Port)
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
    $abortReason = Get-FixturePreflightAbortReason -PortBusy $false -HealthOk $healthOk -ProcessExited $exited
    if ($abortReason -ne '') { throw ("fixture_server_not_ready: {0}" -f $abortReason) }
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

function Wait-PackageVisible {
    param([int]$TimeoutMs = 15000, [int]$IntervalMs = 500)
    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    while ($true) {
        $r = Invoke-Adb @('shell', 'pm', 'path', $Package) -TimeoutMs 10000
        $visible = ($r.ExitCode -eq 0 -and $r.Text -match '(?m)^package:\S+')
        if ($visible) { $sw.Stop(); Write-RunLog ("PACKAGE_VISIBLE ms={0} visible=true" -f $sw.ElapsedMilliseconds); return $true }
        if ($sw.ElapsedMilliseconds -ge $TimeoutMs) { $sw.Stop(); Write-RunLog ("PACKAGE_VISIBLE ms={0} visible=false" -f $sw.ElapsedMilliseconds); return $false }
        Start-Sleep -Milliseconds $IntervalMs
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

function Save-Screenshot {
    param([string]$Path)
    if ($script:PlanOnly) { Write-RunLog "[WhatIf] screenshot -> $Path"; return $false }
    $shot = Invoke-AdbBinaryToFile -AdbArgs @('exec-out', 'screencap', '-p') -Path $Path -TimeoutMs 15000
    if ($shot.TimedOut -or $shot.ExitCode -ne 0) { return $false }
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

# ===================== 前台断言与权限弹窗（仅 permissioncontroller 通知权限） =====================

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
        Left = $l; Top = $t; Right = $r; Bottom = $b
        CenterX = [int][Math]::Floor((($l + $r) / 2.0)); CenterY = [int][Math]::Floor((($t + $b) / 2.0))
        Text = ("[{0},{1}][{2},{3}]" -f $l, $t, $r, $b)
    }
}

function Get-PermissionDialogAnalysis {
    param([string]$XmlText)
    $r = [pscustomobject]@{
        Parsed = $false; RootPackage = ''; HasDialog = $false; IsNotification = $false
        AllowFound = $false; AllowClickable = $false; AllowBoundsValid = $false
        AllowBounds = ''; AllowCenterX = 0; AllowCenterY = 0; DialogText = ''; Status = ''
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
        $allow = $null
        foreach ($n in $nodes) {
            if ([string]$n.GetAttribute('package') -ne $PermissionControllerPackage) { continue }
            if (([string]$n.GetAttribute('text')).Trim() -eq $TxtAllow) {
                if ($null -eq $allow -or ([string]$n.GetAttribute('clickable') -eq 'true')) { $allow = $n }
                if ([string]$n.GetAttribute('clickable') -eq 'true') { break }
            }
        }
        if ($null -eq $allow) {
            foreach ($n in $nodes) {
                if ([string]$n.GetAttribute('package') -ne $PermissionControllerPackage) { continue }
                if (([string]$n.GetAttribute('content-desc')).Trim() -eq $TxtAllow) { $allow = $n; break }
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

function Get-FocusPackageFromWindowDump {
    param([string]$Text)
    if ([string]::IsNullOrWhiteSpace($Text)) { return '' }
    $pkg = ''
    foreach ($m in [regex]::Matches($Text, '(?m)mCurrentFocus=Window\{[^\r\n}]*?\s([A-Za-z][A-Za-z0-9_.]*)\/')) { $pkg = $m.Groups[1].Value }
    return $pkg
}

function Get-FocusPackageFromActivityDump {
    param([string]$Text)
    if ([string]::IsNullOrWhiteSpace($Text)) { return '' }
    $pkg = ''
    foreach ($m in [regex]::Matches($Text, '(?m)(?:topResumedActivity|mResumedActivity)=[^\r\n]*?\s([A-Za-z][A-Za-z0-9_.]*)\/')) { $pkg = $m.Groups[1].Value }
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
    $appForegroundPolls = 0
    while (-not $finished -and $sw.ElapsedMilliseconds -lt $TimeoutMs) {
        $dump = Get-PermWindowDump
        if (-not $dump.Ok) { Start-Sleep -Milliseconds $PollMs; continue }
        $analysis = Get-PermissionDialogAnalysis -XmlText $dump.Xml
        if (-not $analysis.Parsed -or -not $analysis.HasDialog) {
            if ($analysis.Parsed -and (-not $analysis.HasDialog) -and ($sw.ElapsedMilliseconds -ge 2000)) {
                try {
                    $fgNoDialog = Get-ForegroundState
                    if ($fgNoDialog.Package -eq $Package) { $appForegroundPolls++ } else { $appForegroundPolls = 0 }
                } catch { $appForegroundPolls = 0 }
                if ($appForegroundPolls -ge 2) { $outcome = 'not_found'; $detail = 'app_foreground'; $finished = $true; break }
            } else {
                $appForegroundPolls = 0
            }
            Start-Sleep -Milliseconds $PollMs
            continue
        }
        while (-not $finished -and $attempts -lt $MaxAttempts) {
            $attempts++
            $suffix = ''
            if ($attempts -gt 1) { $suffix = ("-{0}" -f $attempts) }
            [System.IO.File]::WriteAllText((Join-Path $OutDir ("perm-dialog-before{0}.xml" -f $suffix)), $dump.Xml, (New-Object System.Text.UTF8Encoding($false)))
            $fg = Get-ForegroundState
            [System.IO.File]::WriteAllText((Join-Path $OutDir ("perm-foreground-before{0}.txt" -f $suffix)), $fg.Summary, (New-Object System.Text.UTF8Encoding($false)))
            $decision = Get-PermissionDialogDecision -Analysis $analysis -FocusPackage $fg.Package
            Write-RunLog ("PERMISSION_DIALOG_PROBE attempt={0} root={1} focus={2} decision={3}" -f $attempts, $analysis.RootPackage, $fg.Package, $decision.Status)
            if ($decision.Action -ne 'allow') { $outcome = $decision.Status; $detail = ("root={0} focus={1}" -f $analysis.RootPackage, $fg.Package); $finished = $true; break }
            if (($analysis.RootPackage -ne $PermissionControllerPackage) -or ($fg.Package -ne $PermissionControllerPackage)) {
                $outcome = 'foreground_mismatch'; $detail = ("root={0} focus={1}" -f $analysis.RootPackage, $fg.Package); $finished = $true; break
            }
            $tap = Invoke-Adb @('shell', 'input', 'tap', ("{0}" -f [int]$analysis.AllowCenterX), ("{0}" -f [int]$analysis.AllowCenterY))
            Write-RunLog ("PERMISSION_DIALOG_TAP attempt={0} x={1} y={2} exit={3}" -f $attempts, $analysis.AllowCenterX, $analysis.AllowCenterY, $tap.ExitCode)
            if ($tap.ExitCode -ne 0) { $outcome = 'tap_failed'; $finished = $true; break }
            Start-Sleep -Milliseconds 600
            $afterDump = Get-PermWindowDump
            $fgAfter = Get-ForegroundState
            [System.IO.File]::WriteAllText((Join-Path $OutDir ("perm-foreground-after{0}.txt" -f $suffix)), $fgAfter.Summary, (New-Object System.Text.UTF8Encoding($false)))
            if (-not $afterDump.Ok) { $outcome = 'allowed_after_state_unknown'; $finished = $true; break }
            [System.IO.File]::WriteAllText((Join-Path $OutDir ("perm-dialog-after{0}.xml" -f $suffix)), $afterDump.Xml, (New-Object System.Text.UTF8Encoding($false)))
            $afterAnalysis = Get-PermissionDialogAnalysis -XmlText $afterDump.Xml
            if ($afterAnalysis.Parsed -and (-not $afterAnalysis.HasDialog)) { $outcome = 'allowed'; $finished = $true; break }
            if ($afterAnalysis.Parsed -and $afterAnalysis.HasDialog) {
                if ($attempts -ge $MaxAttempts) { $outcome = 'allowed_dialog_still_present'; $finished = $true; break }
                $dump = $afterDump; $analysis = $afterAnalysis; continue
            }
            $outcome = 'allowed_after_state_unknown'; $finished = $true; break
        }
    }
    $sw.Stop()
    $logLine = ("PERMISSION_DIALOG={0} attempts={1} elapsedMs={2}" -f $outcome, $attempts, $sw.ElapsedMilliseconds)
    if ($detail -ne '') { $logLine = $logLine + (" detail=" + $detail) }
    Write-RunLog $logLine
    return [pscustomobject]@{ Outcome = $outcome; Attempts = $attempts; ElapsedMs = $sw.ElapsedMilliseconds }
}

function Wait-ForAppForeground {
    param([int]$TimeoutMs = 15000)
    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    while ($sw.ElapsedMilliseconds -lt $TimeoutMs) {
        $fg = Get-ForegroundState
        if ($fg.Package -eq $Package) { return $true }
        if ($fg.Package -eq $PermissionControllerPackage) { [void](Invoke-PermissionDialogStep -TimeoutMs 4000 -PollMs 400 -MaxAttempts 2) }
        Start-Sleep -Milliseconds 400
    }
    return $false
}

# ===================== SAF / 探针纯函数 =====================

function ConvertTo-SafPercentEncoded {
    param([string]$Value)
    if ($null -eq $Value) { $Value = '' }
    $sb = New-Object System.Text.StringBuilder
    foreach ($b in [System.Text.Encoding]::UTF8.GetBytes($Value)) {
        $c = [int]$b
        $unreserved = (($c -ge 65 -and $c -le 90) -or ($c -ge 97 -and $c -le 122) -or ($c -ge 48 -and $c -le 57) -or ($c -eq 45) -or ($c -eq 95) -or ($c -eq 46) -or ($c -eq 126))
        if ($unreserved) { [void]$sb.Append([char]$c) }
        else { [void]$sb.Append(('%{0:X2}' -f $c)) }
    }
    return $sb.ToString()
}

function ConvertFrom-SafPercentEncoded {
    param([string]$Value)
    if ($null -eq $Value) { $Value = '' }
    if ($Value -match '%(?![0-9A-Fa-f]{2})') {
        return [pscustomobject]@{ Ok = $false; Value = ''; Reason = 'invalid_percent_escape' }
    }
    $bytes = New-Object 'System.Collections.Generic.List[byte]'
    $i = 0
    while ($i -lt $Value.Length) {
        $ch = $Value[$i]
        if ($ch -eq '%') {
            $h = $Value.Substring($i + 1, 2)
            $bytes.Add([Convert]::ToByte($h, 16))
            $i += 3
        } else {
            $take = 1
            if ([char]::IsHighSurrogate($ch) -and ($i + 1 -lt $Value.Length) -and [char]::IsLowSurrogate($Value[$i + 1])) { $take = 2 }
            $literal = $Value.Substring($i, $take)
            foreach ($lb in [System.Text.Encoding]::UTF8.GetBytes($literal)) { $bytes.Add($lb) }
            $i += $take
        }
    }
    try {
        $strict = New-Object System.Text.UTF8Encoding($false, $true)
        $decoded = $strict.GetString($bytes.ToArray())
        return [pscustomobject]@{ Ok = $true; Value = $decoded; Reason = '' }
    } catch {
        return [pscustomobject]@{ Ok = $false; Value = ''; Reason = 'invalid_utf8' }
    }
}

function ConvertFrom-SafTreeText {
    param([string]$Text)
    $fields = @{}
    if ($null -ne $Text) {
        $clean = $Text.TrimStart([char]0xFEFF)
        foreach ($raw in ($clean -split "`r?`n")) {
            $line = $raw.Trim()
            if ($line -eq '') { continue }
            $idx = $line.IndexOf('=')
            if ($idx -le 0) { continue }
            $k = $line.Substring(0, $idx).Trim().ToLowerInvariant()
            $v = $line.Substring($idx + 1).Trim()
            if ($k -ne '') { $fields[$k] = $v }
        }
    }
    $result = ''; if ($fields.ContainsKey('result')) { $result = [string]$fields['result'] }
    $uri = ''; if ($fields.ContainsKey('uri')) { $uri = [string]$fields['uri'] }
    $pf = ''; if ($fields.ContainsKey('persisted_flags')) { $pf = [string]$fields['persisted_flags'] }
    $rf = ''; if ($fields.ContainsKey('requested_flags')) { $rf = [string]$fields['requested_flags'] }
    $err = ''; if ($fields.ContainsKey('error')) { $err = [string]$fields['error'] }
    $time = ''; if ($fields.ContainsKey('time')) { $time = [string]$fields['time'] }
    return [pscustomobject]@{
        Raw = $Text; Result = $result; Uri = $uri; PersistedFlags = $pf; RequestedFlags = $rf; Error = $err; Time = $time
        HasResult = $fields.ContainsKey('result'); HasUri = $fields.ContainsKey('uri'); FieldCount = $fields.Count
    }
}

function ConvertFrom-SafTreeUri {
    param([string]$Uri)
    $r = [pscustomobject]@{
        Valid = $false; Reason = ''; Authority = ''; EncodedTreeDocId = ''; TreeDocId = ''; Volume = ''; RelPath = ''
        IsPrimary = $false; PhysicalDir = ''; NormalizedUri = ''
    }
    if ([string]::IsNullOrWhiteSpace($Uri)) { $r.Reason = 'saf_tree_uri_missing'; return $r }
    $raw = $Uri.Trim()
    $m = [regex]::Match($raw, '^content://([A-Za-z0-9._-]+)/tree/([^/?#]+)$')
    if (-not $m.Success) { $r.Reason = 'saf_tree_uri_invalid'; return $r }
    $authority = $m.Groups[1].Value
    if ($authority -ne $SafProviderAuthority) { $r.Reason = 'saf_tree_authority_unexpected'; return $r }
    $enc = $m.Groups[2].Value
    $dec = ConvertFrom-SafPercentEncoded -Value $enc
    if (-not $dec.Ok) { $r.Reason = ('saf_tree_uri_invalid:' + $dec.Reason); return $r }
    $docId = $dec.Value
    if (($docId -eq '') -or ($docId -match '[\x00-\x1F\x7F]')) { $r.Reason = 'saf_tree_uri_invalid'; return $r }
    $colon = $docId.IndexOf(':')
    if ($colon -le 0) { $r.Reason = 'saf_tree_uri_invalid'; return $r }
    $volume = $docId.Substring(0, $colon)
    $rel = $docId.Substring($colon + 1).Trim('/')
    if ($rel -ne '') {
        foreach ($seg in ($rel -split '/')) {
            if (($seg -eq '') -or ($seg -eq '.') -or ($seg -eq '..') -or ($seg -match '[\\:*?"<>|\x00-\x1F\x7F]')) {
                $r.Reason = 'saf_tree_uri_invalid'; return $r
            }
        }
    }
    $r.Valid = $true
    $r.Authority = $authority
    $r.EncodedTreeDocId = $enc
    $r.TreeDocId = $docId
    $r.Volume = $volume
    $r.RelPath = $rel
    $r.IsPrimary = ($volume -eq 'primary')
    if ($r.IsPrimary) {
        if ($rel -eq '') { $r.PhysicalDir = '/storage/emulated/0' }
        else { $r.PhysicalDir = '/storage/emulated/0/' + $rel }
    }
    $r.NormalizedUri = ("content://{0}/tree/{1}" -f $authority, (ConvertTo-SafPercentEncoded -Value $docId))
    return $r
}

function Test-SafPersistedFlags {
    param([string]$PersistedFlags)
    if ([string]::IsNullOrWhiteSpace($PersistedFlags)) { return $false }
    $s = $PersistedFlags.Trim()
    $n = 0
    if ([int]::TryParse($s, [ref]$n)) { return (($n -band 3) -eq 3) }
    $tokens = @($s.ToLowerInvariant() -split '[|,\s]+' | Where-Object { $_ -ne '' })
    return (($tokens -contains 'read') -and ($tokens -contains 'write'))
}

function Get-SafSelectionAssessment {
    param([string]$Text, [string]$DocIdContains = 'Download/XDownload')
    $parsed = ConvertFrom-SafTreeText -Text $Text
    $tree = ConvertFrom-SafTreeUri -Uri $parsed.Uri
    $contains = ''
    if ($null -ne $DocIdContains) { $contains = $DocIdContains.Trim() }
    $r = [pscustomobject]@{
        Ok = $false; Reason = ''; Parsed = $parsed; Tree = $tree; SafTreeUri = ''; TargetRef = ''
        TreeDocId = ''; RelPath = ''; PhysicalDir = ''; PersistedFlags = $parsed.PersistedFlags; RequestedFlags = $parsed.RequestedFlags
    }
    if ($parsed.Result -ne 'ok') {
        if ($parsed.Result -eq '') { $r.Reason = 'saf_tree_result_missing' } else { $r.Reason = ('saf_tree_result_' + $parsed.Result) }
        return $r
    }
    if ([string]::IsNullOrWhiteSpace($parsed.Uri)) { $r.Reason = 'saf_tree_uri_missing'; return $r }
    if (-not $tree.Valid) { $r.Reason = $tree.Reason; return $r }
    if (-not $tree.IsPrimary) { $r.Reason = 'saf_tree_not_primary'; return $r }
    if (($contains -ne '') -and (-not $tree.TreeDocId.Contains($contains))) { $r.Reason = 'saf_tree_not_download_xdownload'; return $r }
    if (-not (Test-SafPersistedFlags -PersistedFlags $parsed.PersistedFlags)) { $r.Reason = 'saf_persist_denied'; return $r }
    if ($parsed.RequestedFlags -ne '3') { $r.Reason = 'saf_requested_flags_not_3'; return $r }
    $r.Ok = $true
    $r.SafTreeUri = $parsed.Uri
    $r.TargetRef = 'saf:' + $parsed.Uri
    $r.TreeDocId = $tree.TreeDocId
    $r.RelPath = $tree.RelPath
    $r.PhysicalDir = $tree.PhysicalDir
    return $r
}

function Get-SafPickWaitDecision {
    param([int]$ElapsedMs, [int]$IntervalMs = 5000, [int]$TimeoutMs = 180000, [bool]$FilePresent = $false, [string]$Text = '')
    $r = [pscustomobject]@{ State = 'wait'; Reason = ''; WaitMs = 0; Parsed = $null }
    $parsed = $null
    if ($FilePresent) {
        $parsed = ConvertFrom-SafTreeText -Text $Text
        $r.Parsed = $parsed
        if ($parsed.Result -eq 'ok' -and (-not [string]::IsNullOrWhiteSpace($parsed.Uri))) {
            $r.State = 'ready'; $r.WaitMs = 0; return $r
        }
        if (($parsed.Result -eq 'fail') -or ($parsed.Result -eq 'cancel')) {
            $r.State = 'failed'; $r.Reason = ('saf_tree_result_' + $parsed.Result); $r.WaitMs = 0; return $r
        }
    }
    if ($ElapsedMs -ge $TimeoutMs) {
        $r.State = 'timeout'; $r.WaitMs = 0
        if ($FilePresent -and $null -ne $parsed -and $parsed.Result -eq 'ok' -and [string]::IsNullOrWhiteSpace($parsed.Uri)) { $r.Reason = 'saf_tree_uri_missing' }
        else { $r.Reason = 'saf_tree_pick_timeout' }
        return $r
    }
    $remaining = $TimeoutMs - $ElapsedMs
    $r.WaitMs = [int][Math]::Min($IntervalMs, $remaining)
    if (-not $FilePresent) { $r.Reason = 'waiting_for_saf_tree_file' }
    elseif ($null -ne $parsed -and $parsed.Result -eq 'ok') { $r.Reason = 'waiting_for_saf_tree_uri' }
    else { $r.Reason = 'waiting_for_saf_tree_result' }
    return $r
}

function Test-SafEngineRawResponse {
    param([string]$Raw, [bool]$ExpectItemOk = $true, [string]$ExpectCode = '')
    $r = [pscustomobject]@{ Ok = $false; Reason = ''; ItemOk = $null; Code = ''; EnvOk = $false }
    if ([string]::IsNullOrWhiteSpace($Raw)) { $r.Reason = 'raw_empty'; return $r }
    $obj = $null
    try { $obj = $Raw | ConvertFrom-Json } catch { $r.Reason = 'raw_not_json'; return $r }
    if ($null -eq $obj) { $r.Reason = 'raw_null'; return $r }
    $envOkValue = Get-JsonProperty -Obj $obj -Name 'ok'
    $envOk = $false
    if ($null -ne $envOkValue) { $envOk = [bool]$envOkValue }
    $r.EnvOk = $envOk
    if (-not $envOk) { $r.Reason = 'envelope_not_ok'; return $r }
    $result = Get-JsonProperty -Obj $obj -Name 'result'
    $results = Get-JsonProperty -Obj $result -Name 'results'
    if ($null -eq $results) { $r.Reason = 'result_item_missing'; return $r }
    $items = @($results)
    if ($items.Count -eq 0) { $r.Reason = 'result_item_missing'; return $r }
    $item = $items[0]
    $itemOk = [bool](Get-JsonProperty -Obj $item -Name 'ok')
    $r.ItemOk = $itemOk
    $code = 'OK'
    if (-not $itemOk) {
        $err = Get-JsonProperty -Obj $item -Name 'error'
        $c = Get-JsonProperty -Obj $err -Name 'code'
        if ($null -ne $c -and ([string]$c -ne '')) { $code = [string]$c } else { $code = '-' }
    }
    $r.Code = $code
    if ($itemOk -ne $ExpectItemOk) { $r.Reason = 'item_ok=' + $itemOk; return $r }
    if (($ExpectCode -ne '') -and ($code -ne $ExpectCode)) { $r.Reason = 'code=' + $code; return $r }
    $r.Ok = $true; $r.Reason = 'ok'
    return $r
}

function Test-ProbeOpValues {
    param([hashtable]$Ops, [string]$Op, [string]$Key, [string]$Value, [int]$MinCount = 1)
    if ($null -eq $Ops -or (-not $Ops.ContainsKey($Op))) { return $false }
    $rows = @($Ops[$Op])
    if ($rows.Count -lt $MinCount) { return $false }
    foreach ($row in $rows) {
        if (-not $row.ContainsKey($Key)) { return $false }
        if ([string]$row[$Key] -ne $Value) { return $false }
    }
    return $true
}

function Get-SafOpsProbeAssessment {
    param([string]$Text)
    $r = [pscustomobject]@{ Ok = $false; Reason = ''; Finished = $false; Passed = 0; Failed = 0; Total = 0; Missing = @(); Mismatch = @(); FailLines = @(); Ops = @{} }
    if ([string]::IsNullOrWhiteSpace($Text)) { $r.Reason = 'empty_probe_log'; return $r }
    $lines = @(Get-ProbeLines -Text $Text)
    $ops = @{}
    foreach ($pl in $lines) {
        if (-not $pl.Fields.ContainsKey('op')) { continue }
        $op = [string]$pl.Fields['op']
        if (-not $ops.ContainsKey($op)) { $ops[$op] = @() }
        $ops[$op] = @($ops[$op] + $pl.Fields)
        if ($pl.Fields['ok'] -ne 'true') { $r.FailLines = @($r.FailLines + $op) }
    }
    $r.Ops = $ops
    $fin = $null
    foreach ($pl in $lines) {
        if ($pl.Fields.ContainsKey('op') -and ([string]$pl.Fields['op'] -eq 'finish') -and (Test-ProbeFinishLine -Text $pl.Raw)) {
            $fin = $pl.Fields
        }
    }
    if ($null -eq $fin) { $r.Reason = 'finish_line_missing'; return $r }
    $r.Finished = $true
    $passed = -1; $failed = -1
    if ($fin.ContainsKey('passed')) { [void][int]::TryParse([string]$fin['passed'], [ref]$passed) }
    if ($fin.ContainsKey('failed')) { [void][int]::TryParse([string]$fin['failed'], [ref]$failed) }
    $r.Passed = $passed; $r.Failed = $failed
    $total = 0
    foreach ($k in $ops.Keys) { if ($k -ne 'finish') { $total += @($ops[$k]).Count } }
    $r.Total = $total
    $missing = @(); $mismatch = @()
    $checks = @(
        @('openWrite_unauth', 'code', '-2', 1),
        @('deleteEntry_unauth', 'code', '-2', 1),
        @('openWrite_invalid_rel', 'code', '-4', 7),
        @('deleteEntry_invalid_rel', 'code', '-4', 7),
        @('openWrite_invalid_target', 'code', '-4', 1),
        @('deleteEntry_invalid_target', 'code', '-4', 1),
        @('openWrite_unsupported', 'code', '-3', 1),
        @('deleteEntry_unsupported', 'code', '-3', 1),
        @('closeFile_unsupported_commit', 'code', '-3', 1),
        @('closeFile_unsupported_abort', 'code', '-3', 1),
        @('closeFile_absent_abort', 'code', '0', 1),
        @('closeFile_absent_commit', 'code', '-1', 1),
        @('deleteEntry_absent_tree', 'code', '0', 1),
        @('abort_direct_exists_before', 'exists', 'true', 1),
        @('abort_direct_close', 'code', '0', 1),
        @('abort_direct_exists_after', 'exists', 'false', 1),
        @('abort_direct_close_repeat', 'code', '0', 1),
        @('commit_direct_close', 'code', '0', 1),
        @('commit_direct_exists_after_commit', 'exists', 'true', 1),
        @('deleteEntry_tree_direct', 'code', '0', 1),
        @('deleteEntry_tree_direct_exists_after', 'exists', 'false', 1),
        @('deleteEntry_tree_direct_repeat', 'code', '0', 1),
        @('deleteEntry_memory_direct', 'code', '0', 1),
        @('deleteEntry_memory_direct_exists_after', 'exists', 'false', 1),
        @('deleteEntry_memory_direct_repeat', 'code', '0', 1),
        @('engine_completed_found', 'ok', 'true', 1),
        @('engine_completed_doc_before', 'exists', 'true', 1),
        @('engine_completed_remove', 'item_ok', 'true', 1),
        @('engine_completed_doc_after', 'exists', 'false', 1),
        @('engine_completed_remove_repeat', 'code', 'E_NOT_FOUND', 1),
        @('engine_abort_add', 'ok', 'true', 1),
        @('engine_abort_active', 'state', 'downloading', 1),
        @('engine_abort_doc_before', 'exists', 'true', 1),
        @('engine_abort_remove', 'item_ok', 'true', 1),
        @('engine_abort_doc_after', 'exists', 'false', 1),
        @('engine_abort_remove_repeat', 'code', 'E_NOT_FOUND', 1),
        @('finish', 'ok', 'true', 1)
    )
    foreach ($c in $checks) {
        $op = [string]$c[0]; $key = [string]$c[1]; $want = [string]$c[2]; $min = [int]$c[3]
        if (-not (Test-ProbeOpValues -Ops $ops -Op $op -Key $key -Value $want -MinCount $min)) {
            if (-not $ops.ContainsKey($op)) { $missing = @($missing + $op) }
            else { $mismatch = @($mismatch + ($op + ':' + $key + '!=' + $want)) }
        }
    }
    $rawSpecs = @(
        @('engine_completed_remove', $true, ''),
        @('engine_completed_remove_repeat', $false, 'E_NOT_FOUND'),
        @('engine_abort_remove', $true, ''),
        @('engine_abort_remove_repeat', $false, 'E_NOT_FOUND')
    )
    foreach ($spec in $rawSpecs) {
        $op = [string]$spec[0]
        if (-not $ops.ContainsKey($op)) { if ($missing -notcontains $op) { $missing = @($missing + $op) }; continue }
        $rows = @($ops[$op])
        $row = $rows[0]
        $raw = ''
        if ($row.ContainsKey('raw')) { $raw = [string]$row['raw'] }
        $rr = Test-SafEngineRawResponse -Raw $raw -ExpectItemOk ([bool]$spec[1]) -ExpectCode ([string]$spec[2])
        if (-not $rr.Ok) { $mismatch = @($mismatch + ($op + ':raw_' + $rr.Reason)) }
    }
    if (@($r.FailLines).Count -gt 0) { $mismatch = @($mismatch + ('ok_false_lines=' + (@($r.FailLines) -join ','))) }
    $finOk = ''
    if ($fin.ContainsKey('ok')) { $finOk = [string]$fin['ok'] }
    if (($failed -ne 0) -or ($finOk -ne 'true')) { $mismatch = @($mismatch + ('finish_failed=' + $failed)) }
    if ($total -le 0) { $mismatch = @($mismatch + 'no_assertions') }
    if ($failed -ge 0 -and $passed -ge 0 -and (($passed + $failed) -ne $total)) { $mismatch = @($mismatch + ('count_mismatch=' + $passed + '+' + $failed + '!=' + $total)) }
    $r.Missing = @($missing); $r.Mismatch = @($mismatch)
    if (($missing.Count -eq 0) -and ($mismatch.Count -eq 0)) { $r.Ok = $true; $r.Reason = 'ok'; return $r }
    $r.Reason = 'missing=' + ($missing -join ',') + ';mismatch=' + ($mismatch -join ',')
    return $r
}

function Get-PhysicalAbsenceAssessment {
    param([string]$ListText, [int]$ListExit, [string]$FileName)
    if ([string]::IsNullOrWhiteSpace($FileName)) { return [pscustomobject]@{ Ok = $false; Absent = $false; Known = $false; Reason = 'file_name_missing' } }
    if ($ListExit -ne 0) {
        if ($ListText -match '(?i)(No such file or directory|No such file)') {
            return [pscustomobject]@{ Ok = $true; Absent = $true; Known = $true; Reason = 'dir_or_file_absent' }
        }
        return [pscustomobject]@{ Ok = $false; Absent = $false; Known = $false; Reason = ('ls_failed_exit=' + $ListExit) }
    }
    if ($ListText -match '(?i)(Permission denied|Operation not permitted)') {
        return [pscustomobject]@{ Ok = $false; Absent = $false; Known = $false; Reason = 'ls_permission_denied' }
    }
    $present = $false
    foreach ($raw in ($ListText -split "`r?`n")) {
        $line = $raw.Trim()
        if ($line -eq '') { continue }
        $cols = @($line -split '\s+')
        $last = [string]$cols[$cols.Count - 1]
        if ($last -eq $FileName) { $present = $true; break }
    }
    if ($present) { return [pscustomobject]@{ Ok = $false; Absent = $false; Known = $true; Reason = 'file_present' } }
    return [pscustomobject]@{ Ok = $true; Absent = $true; Known = $true; Reason = 'absent_in_listing' }
}

function Test-ScriptCommandWiring {
    param([string]$Path)
    $tokens = $null
    $parseErrors = $null
    $ast = [System.Management.Automation.Language.Parser]::ParseFile($Path, [ref]$tokens, [ref]$parseErrors)
    $defined = @{}
    foreach ($fn in @($ast.FindAll({ param($n) $n -is [System.Management.Automation.Language.FunctionDefinitionAst] }, $true))) {
        $defined[$fn.Name.ToLowerInvariant()] = $true
    }
    $whitelist = @(
        'Add-Content', 'ConvertFrom-Json', 'ConvertTo-Json', 'ForEach-Object', 'Get-ChildItem', 'Get-CimInstance',
        'Get-Command', 'Get-Content', 'Get-Date', 'Get-FileHash', 'Get-Item', 'Get-Location', 'Invoke-WebRequest',
        'Join-Path', 'New-Item', 'New-Object', 'Out-Null', 'Remove-Item', 'Select-Object', 'Set-StrictMode', 'Sort-Object',
        'Split-Path', 'Start-Process', 'Start-Sleep', 'Stop-Process', 'Test-Path', 'Wait-Process', 'Where-Object', 'Write-Host'
    )
    $allowed = @{}
    foreach ($w in $whitelist) { $allowed[$w.ToLowerInvariant()] = $true }
    $localPattern = '^(Invoke|Get|Set|Assert|Wait|Test|New|Add|Remove|ConvertTo|ConvertFrom|Read|Write|Save|Start|Stop|Grant|Copy|Quote|Join|Out)-'
    $issues = @()
    $commandCount = 0
    $dynamicCount = 0
    foreach ($cmd in @($ast.FindAll({ param($n) $n -is [System.Management.Automation.Language.CommandAst] }, $true))) {
        $name = $cmd.GetCommandName()
        if ([string]::IsNullOrWhiteSpace($name)) { $dynamicCount++; continue }
        $commandCount++
        $key = $name.ToLowerInvariant()
        if ($defined.ContainsKey($key) -or $allowed.ContainsKey($key)) { continue }
        $issues += [pscustomobject]@{ Name = $name; Line = $cmd.Extent.StartLineNumber; LocalStyle = [bool]($name -match $localPattern) }
    }
    return [pscustomobject]@{
        Ok = [bool](($parseErrors.Count -eq 0) -and ($issues.Count -eq 0))
        ParseErrors = @($parseErrors | ForEach-Object { $_.Message })
        Issues = @($issues)
        CommandCount = $commandCount
        DynamicCount = $dynamicCount
        DefinedCount = $defined.Count
    }
}

function Test-ScriptStaticPolicies {
    param([string]$Path)
    $r = [pscustomobject]@{ Ok = $false; Reason = ''; HasRemoveAll = $false; RealPkgCommand = $false; HasDevUninstall = $false; HasBom = $false }
    if (-not (Test-Path -LiteralPath $Path)) { $r.Reason = 'script_missing'; return $r }
    $text = [System.IO.File]::ReadAllText($Path)
    $removeAllMarker = '--' + 'remove-all'
    $r.HasRemoveAll = [bool]($text.Contains($removeAllMarker))
    $r.RealPkgCommand = [bool]($text -match "(?i)(uninstall|pm\s+clear|force-stop)\s+['""]?cn\.xdownload\.mobile['""]?(?!\.dev)")
    $devUninstallMarker = "'uninstall', " + '$Package'
    $r.HasDevUninstall = [bool]($text.Contains($devUninstallMarker))
    $bytes = [System.IO.File]::ReadAllBytes($Path)
    $r.HasBom = [bool](($bytes.Length -ge 3) -and ($bytes[0] -eq 0xEF) -and ($bytes[1] -eq 0xBB) -and ($bytes[2] -eq 0xBF))
    if ($r.HasRemoveAll) { $r.Reason = 'remove_all_present'; return $r }
    if ($r.RealPkgCommand) { $r.Reason = 'real_package_command_present'; return $r }
    if (-not $r.HasDevUninstall) { $r.Reason = 'dev_uninstall_missing'; return $r }
    $r.Ok = $true; $r.Reason = 'ok'
    return $r
}

# ===================== 自检（-SelfTest，纯函数，无需 adb） =====================

function New-SampleSafOpsProbe {
    $encOk = ConvertTo-ProbeEncodedValue -Value '{"v":1,"ok":true,"result":{"results":[{"id":"t1","ok":true}]}}'
    $encFail = ConvertTo-ProbeEncodedValue -Value '{"v":1,"ok":true,"result":{"results":[{"id":"t1","ok":false,"error":{"code":"E_NOT_FOUND","retryable":false,"detail":"task not found: t1"}}]}}'
    $lines = New-Object System.Collections.ArrayList
    [void]$lines.Add('time=1 op=saf_tree ok=true result=ok persisted_flags=3 uri=content%3A%2F%2Fcom.android.externalstorage.documents%2Ftree%2Fprimary%253ADownload%252FXDownload')
    [void]$lines.Add('time=2 op=openWrite_unauth ok=true code=-2 expect=-2')
    [void]$lines.Add('time=3 op=deleteEntry_unauth ok=true code=-2 expect=-2')
    $rels = @('../escape.bin', '/abs.bin', 'a//b.bin', 'a/./b.bin', 'bad:name.bin', 'trail/', '')
    $i = 0
    foreach ($rel in $rels) {
        $e = ConvertTo-ProbeEncodedValue -Value $rel
        [void]$lines.Add(('time=10 op=openWrite_invalid_rel ok=true code=-4 expect=-4 rel={0}' -f $e))
        [void]$lines.Add(('time=11 op=deleteEntry_invalid_rel ok=true code=-4 expect=-4 rel={0}' -f $e))
        $i++
    }
    [void]$lines.Add('time=20 op=openWrite_invalid_target ok=true code=-4 expect=-4')
    [void]$lines.Add('time=21 op=deleteEntry_invalid_target ok=true code=-4 expect=-4')
    [void]$lines.Add('time=22 op=openWrite_unsupported ok=true code=-3 expect=-3')
    [void]$lines.Add('time=23 op=deleteEntry_unsupported ok=true code=-3 expect=-3')
    [void]$lines.Add('time=24 op=closeFile_unsupported_commit ok=true code=-3 expect=-3')
    [void]$lines.Add('time=25 op=closeFile_unsupported_abort ok=true code=-3 expect=-3')
    [void]$lines.Add('time=26 op=closeFile_absent_abort ok=true code=0 expect=0')
    [void]$lines.Add('time=27 op=closeFile_absent_commit ok=true code=-1 expect=-1')
    [void]$lines.Add('time=28 op=deleteEntry_absent_tree ok=true code=0 expect=0')
    [void]$lines.Add('time=30 op=abort_direct_open ok=true code=12')
    [void]$lines.Add('time=31 op=abort_direct_exists_before ok=true exists=true reason=-')
    [void]$lines.Add('time=32 op=abort_direct_close ok=true code=0 expect=0')
    [void]$lines.Add('time=33 op=abort_direct_exists_after ok=true exists=false reason=-')
    [void]$lines.Add('time=34 op=abort_direct_close_repeat ok=true code=0 expect=0')
    [void]$lines.Add('time=40 op=commit_direct_open ok=true code=13')
    [void]$lines.Add('time=41 op=commit_direct_close ok=true code=0 expect=0')
    [void]$lines.Add('time=42 op=commit_direct_exists_after_commit ok=true exists=true reason=-')
    [void]$lines.Add('time=43 op=deleteEntry_tree_direct ok=true code=0 expect=0')
    [void]$lines.Add('time=44 op=deleteEntry_tree_direct_exists_after ok=true exists=false reason=-')
    [void]$lines.Add('time=45 op=deleteEntry_tree_direct_repeat ok=true code=0 expect=0')
    [void]$lines.Add('time=50 op=deleteEntry_memory_direct_open ok=true code=14')
    [void]$lines.Add('time=51 op=deleteEntry_memory_direct ok=true code=0 expect=0')
    [void]$lines.Add('time=52 op=deleteEntry_memory_direct_exists_after ok=true exists=false reason=-')
    [void]$lines.Add('time=53 op=deleteEntry_memory_direct_repeat ok=true code=0 expect=0')
    [void]$lines.Add('time=60 op=engine_completed_found ok=true id=t1 name=p1-chain.bin')
    [void]$lines.Add('time=61 op=engine_completed_doc_before ok=true exists=true reason=-')
    [void]$lines.Add(('time=62 op=engine_completed_remove ok=true id=t1 item_ok=true code=OK raw={0}' -f $encOk))
    [void]$lines.Add('time=63 op=engine_completed_doc_after ok=true exists=false reason=-')
    [void]$lines.Add(('time=64 op=engine_completed_remove_repeat ok=true id=t1 item_ok=false code=E_NOT_FOUND raw={0}' -f $encFail))
    [void]$lines.Add(('time=70 op=engine_abort_add ok=true id=t2 raw={0}' -f $encOk))
    [void]$lines.Add('time=71 op=engine_abort_active ok=true id=t2 state=downloading completed=131072 total=8388608')
    [void]$lines.Add('time=72 op=engine_abort_doc_before ok=true exists=true reason=-')
    [void]$lines.Add(('time=73 op=engine_abort_remove ok=true id=t2 item_ok=true code=OK raw={0}' -f $encOk))
    [void]$lines.Add('time=74 op=engine_abort_doc_after ok=true exists=false reason=-')
    [void]$lines.Add(('time=75 op=engine_abort_remove_repeat ok=true id=t2 item_ok=false code=E_NOT_FOUND raw={0}' -f $encFail))
    $passed = $lines.Count
    [void]$lines.Add(('time=1797759516213 op=finish ok=true passed={0} failed=0' -f $passed))
    return ($lines -join "`n")
}

function Invoke-SelfTest {
    $tests = @()
    $t1 = ConvertTo-Win32Argument -Value 'a b'; $t2 = ConvertTo-Win32Argument -Value 'a"b'
    $tests += [pscustomobject]@{ Name = '01_win32_quote_space'; Pass = [bool]($t1 -eq '"a b"'); Info = $t1 }
    $tests += [pscustomobject]@{ Name = '02_win32_quote_inner'; Pass = [bool]($t2 -eq '"a\"b"'); Info = $t2 }
    $q = Quote-RemoteShellPath -Path "a'b c"
    $tests += [pscustomobject]@{ Name = '03_remote_shell_quote'; Pass = [bool]($q -eq "'a'\''b c'"); Info = $q }

    $urlPlain = 'http://127.0.0.1:18773/files/p1-chain.bin?size=6291456&seed=7&throttleBps=524288'
    $qUrl = Quote-DeviceShellArg -Value $urlPlain
    $qSpec = Quote-DeviceShellArg -Value "http://h/a(1)?x=1&y=2'z"
    $qEmpty = Quote-DeviceShellArg -Value ''
    $safRef = 'saf:content://com.android.externalstorage.documents/tree/primary%3ADownload%2FXDownload'
    $qSaf = Quote-DeviceShellArg -Value $safRef
    $quoteOk = [bool](($qUrl -eq "'$urlPlain'") -and $qUrl.Contains('&seed=7&throttleBps=524288') -and ($qSpec -eq "'http://h/a(1)?x=1&y=2'\''z'") -and ($qEmpty -eq "''") -and $qSaf.Contains('%3ADownload%2FXDownload'))
    $tests += [pscustomobject]@{ Name = '04_device_shell_arg_quote_url'; Pass = $quoteOk; Info = ("url={0} saf={1}" -f $qUrl, $qSaf) }

    $decOk = ConvertFrom-SafPercentEncoded -Value 'primary%3ADownload%2FXDownload'
    $decUtf = ConvertFrom-SafPercentEncoded -Value '%E4%B8%AD%E6%96%87'
    $decBad = ConvertFrom-SafPercentEncoded -Value '%ZZ'
    $encBack = ConvertTo-SafPercentEncoded -Value 'primary:Download/XDownload'
    $tests += [pscustomobject]@{ Name = '05_saf_percent_codec'; Pass = [bool]($decOk.Ok -and ($decOk.Value -eq 'primary:Download/XDownload') -and $decUtf.Ok -and ($decUtf.Value -eq '中文') -and (-not $decBad.Ok) -and ($encBack -eq 'primary%3ADownload%2FXDownload')); Info = $decOk.Value }

    $treeOkText = "result=ok`nuri=content://com.android.externalstorage.documents/tree/primary%3ADownload%2FXDownload`nrequested_flags=3`npersisted_flags=3`ntime=1`n"
    $tp = ConvertFrom-SafTreeText -Text $treeOkText
    $tests += [pscustomobject]@{ Name = '06_saf_tree_text_parse'; Pass = [bool](($tp.Result -eq 'ok') -and ($tp.Uri -eq 'content://com.android.externalstorage.documents/tree/primary%3ADownload%2FXDownload') -and ($tp.PersistedFlags -eq '3') -and ($tp.RequestedFlags -eq '3')); Info = ("{0} {1}" -f $tp.Result, $tp.PersistedFlags) }

    $sel = Get-SafSelectionAssessment -Text $treeOkText -DocIdContains 'Download/XDownload'
    $treeOther = ConvertFrom-SafTreeUri -Uri 'content://com.android.externalstorage.documents/tree/primary%3ADownload%2FOther'
    $selFlags1 = Get-SafSelectionAssessment -Text ($treeOkText.Replace('persisted_flags=3', 'persisted_flags=1')) -DocIdContains 'Download/XDownload'
    $selReq0 = Get-SafSelectionAssessment -Text ($treeOkText.Replace('requested_flags=3', 'requested_flags=0')) -DocIdContains 'Download/XDownload'
    $selOther = Get-SafSelectionAssessment -Text ($treeOkText.Replace('XDownload', 'Other')) -DocIdContains 'Download/XDownload'
    $tests += [pscustomobject]@{ Name = '07_saf_selection_accept'; Pass = [bool]($sel.Ok -and ($sel.TargetRef -eq ('saf:' + $tp.Uri)) -and ($sel.TreeDocId -eq 'primary:Download/XDownload') -and ($sel.PhysicalDir -eq '/storage/emulated/0/Download/XDownload')); Info = ("{0} {1}" -f $sel.TargetRef, $sel.PhysicalDir) }
    $tests += [pscustomobject]@{ Name = '08_saf_selection_reject'; Pass = [bool]((-not $selFlags1.Ok) -and ($selFlags1.Reason -eq 'saf_persist_denied') -and (-not $selReq0.Ok) -and ($selReq0.Reason -eq 'saf_requested_flags_not_3') -and (-not $selOther.Ok) -and ($selOther.Reason -eq 'saf_tree_not_download_xdownload') -and $treeOther.Valid -and ($treeOther.IsPrimary -eq $true)); Info = ("{0}/{1}/{2}" -f $selFlags1.Reason, $selReq0.Reason, $selOther.Reason) }

    $w0 = Get-SafPickWaitDecision -ElapsedMs 0 -IntervalMs 5000 -TimeoutMs 180000 -FilePresent $false -Text ''
    $wReady = Get-SafPickWaitDecision -ElapsedMs 30000 -IntervalMs 5000 -TimeoutMs 180000 -FilePresent $true -Text $treeOkText
    $wCancel = Get-SafPickWaitDecision -ElapsedMs 4000 -IntervalMs 5000 -TimeoutMs 180000 -FilePresent $true -Text "result=cancel`n"
    $wTimeout = Get-SafPickWaitDecision -ElapsedMs 180000 -IntervalMs 5000 -TimeoutMs 180000 -FilePresent $false -Text ''
    $wPartial = Get-SafPickWaitDecision -ElapsedMs 179999 -IntervalMs 5000 -TimeoutMs 180000 -FilePresent $true -Text 'result=ok'
    $tests += [pscustomobject]@{ Name = '09_saf_pick_wait_decisions'; Pass = [bool](($w0.State -eq 'wait') -and ($w0.WaitMs -eq 5000) -and ($wReady.State -eq 'ready') -and ($wCancel.State -eq 'failed') -and ($wCancel.Reason -eq 'saf_tree_result_cancel') -and ($wTimeout.State -eq 'timeout') -and ($wPartial.State -eq 'wait') -and ($wPartial.WaitMs -eq 1)); Info = ("{0}/{1}/{2}/{3}" -f $w0.State, $wReady.State, $wCancel.State, $wTimeout.State) }

    $f1 = Get-FixturePreflightAbortReason -PortBusy $true -HealthOk $true -ProcessExited $false
    $f2 = Get-FixturePreflightAbortReason -PortBusy $false -HealthOk $true -ProcessExited $true
    $f3 = Get-FixturePreflightAbortReason -PortBusy $false -HealthOk $false -ProcessExited $false
    $f4 = Get-FixturePreflightAbortReason -PortBusy $false -HealthOk $true -ProcessExited $false
    $tests += [pscustomobject]@{ Name = '10_fixture_preflight_reason'; Pass = [bool](($f1 -eq 'port_in_use') -and ($f2 -eq 'fixture_process_exited') -and ($f3 -eq 'fixture_server_not_ready') -and ($f4 -eq '')); Info = ("{0}/{1}/{2}" -f $f1, $f2, $f3) }

    $eWait = Get-EnginePrepDecision -ElapsedMs 1000 -IntervalMs 500 -TimeoutMs 20000 -EngineDirPresent $false -AppForeground $true
    $eFg = Get-EnginePrepDecision -ElapsedMs 1000 -IntervalMs 500 -TimeoutMs 20000 -EngineDirPresent $true -AppForeground $false
    $eReady = Get-EnginePrepDecision -ElapsedMs 1000 -IntervalMs 500 -TimeoutMs 20000 -EngineDirPresent $true -AppForeground $true
    $eTimeout = Get-EnginePrepDecision -ElapsedMs 20000 -IntervalMs 500 -TimeoutMs 20000 -EngineDirPresent $false -AppForeground $true
    $eFgTimeout = Get-EnginePrepDecision -ElapsedMs 20000 -IntervalMs 500 -TimeoutMs 20000 -EngineDirPresent $true -AppForeground $false
    $tests += [pscustomobject]@{ Name = '11_engine_prep_decision'; Pass = [bool](($eWait.State -eq 'wait') -and ($eWait.Reason -eq 'waiting_for_engine_dir') -and ($eFg.State -eq 'wait') -and ($eFg.Reason -eq 'waiting_for_foreground') -and ($eReady.State -eq 'ready') -and ($eTimeout.State -eq 'timeout') -and ($eTimeout.Reason -eq 'engine_not_initialized') -and ($eFgTimeout.Reason -eq 'engine_prep_foreground_timeout')); Info = ("{0}/{1}/{2}" -f $eReady.State, $eTimeout.Reason, $eFgTimeout.Reason) }

    $rawOk = '{"v":1,"ok":true,"result":{"results":[{"id":"t1","ok":true}]}}'
    $rawNotFound = '{"v":1,"ok":true,"result":{"results":[{"id":"t1","ok":false,"error":{"code":"E_NOT_FOUND","retryable":false,"detail":"task not found: t1"}}]}}'
    $rawEnvBad = '{"v":1,"ok":false,"error":{"code":"E_INTERNAL","retryable":true,"detail":"x"}}'
    $rrOk = Test-SafEngineRawResponse -Raw $rawOk -ExpectItemOk $true
    $rrNf = Test-SafEngineRawResponse -Raw $rawNotFound -ExpectItemOk $false -ExpectCode 'E_NOT_FOUND'
    $rrBad = Test-SafEngineRawResponse -Raw $rawEnvBad -ExpectItemOk $true
    $rrWrongCode = Test-SafEngineRawResponse -Raw $rawNotFound -ExpectItemOk $false -ExpectCode 'E_STATE'
    $tests += [pscustomobject]@{ Name = '12_engine_raw_remove_ok'; Pass = [bool]($rrOk.Ok -and ($rrOk.Code -eq 'OK') -and $rrOk.EnvOk); Info = ("{0} {1}" -f $rrOk.Ok, $rrOk.Code) }
    $tests += [pscustomobject]@{ Name = '13_engine_raw_repeat_not_found'; Pass = [bool]($rrNf.Ok -and ($rrNf.ItemOk -eq $false) -and ($rrNf.Code -eq 'E_NOT_FOUND') -and (-not $rrWrongCode.Ok)); Info = ("{0} {1}" -f $rrNf.Ok, $rrNf.Code) }
    $tests += [pscustomobject]@{ Name = '14_engine_raw_bad_envelope'; Pass = [bool]((-not $rrBad.Ok) -and ($rrBad.Reason -eq 'envelope_not_ok')); Info = $rrBad.Reason }

    $good = New-SampleSafOpsProbe
    $assGood = Get-SafOpsProbeAssessment -Text $good
    $tests += [pscustomobject]@{ Name = '15_probe_assessment_good'; Pass = [bool]($assGood.Ok -and $assGood.Finished -and ($assGood.Failed -eq 0) -and ($assGood.Total -gt 30) -and ($assGood.Passed -eq $assGood.Total)); Info = ("ok={0} total={1} reason={2}" -f $assGood.Ok, $assGood.Total, $assGood.Reason) }

    $noOp = @($good -split "`n" | Where-Object { $_ -notmatch ' op=deleteEntry_unauth ' }) -join "`n"
    $assMissing = Get-SafOpsProbeAssessment -Text $noOp
    $tests += [pscustomobject]@{ Name = '16_probe_assessment_missing_op'; Pass = [bool]((-not $assMissing.Ok) -and (@($assMissing.Missing) -contains 'deleteEntry_unauth')); Info = $assMissing.Reason }

    $wrongCode = $good.Replace('op=openWrite_unauth ok=true code=-2', 'op=openWrite_unauth ok=true code=-1')
    $assWrong = Get-SafOpsProbeAssessment -Text $wrongCode
    $tests += [pscustomobject]@{ Name = '17_probe_assessment_wrong_code'; Pass = [bool]((-not $assWrong.Ok) -and (@($assWrong.Mismatch) -contains 'openWrite_unauth:code!=-2')); Info = $assWrong.Reason }

    $okFalse = $good + "`ntime=100 op=extra_probe ok=false code=0"
    $assOkFalse = Get-SafOpsProbeAssessment -Text $okFalse
    $tests += [pscustomobject]@{ Name = '18_probe_assessment_ok_false_line'; Pass = [bool]((-not $assOkFalse.Ok) -and (@($assOkFalse.FailLines) -contains 'extra_probe')); Info = $assOkFalse.Reason }

    $finishFailed = $good.Replace('op=finish ok=true', 'op=finish ok=false').Replace('failed=0', 'failed=1')
    $assFin = Get-SafOpsProbeAssessment -Text $finishFailed
    $tests += [pscustomobject]@{ Name = '19_probe_assessment_finish_failed'; Pass = [bool]((-not $assFin.Ok) -and (@($assFin.Mismatch) -contains 'finish_failed=1')); Info = $assFin.Reason }

    $encRaw = ConvertTo-ProbeEncodedValue -Value $rawNotFound
    $lines = @(Get-ProbeLines -Text ("time=1 op=engine_completed_remove_repeat ok=true item_ok=false code=E_NOT_FOUND raw=" + $encRaw))
    $row0 = $lines[0].Fields
    $rawDecoded = [string]$row0['raw']
    $rrDecoded = Test-SafEngineRawResponse -Raw $rawDecoded -ExpectItemOk $false -ExpectCode 'E_NOT_FOUND'
    $tests += [pscustomobject]@{ Name = '20_probe_kv_decode_raw'; Pass = [bool]($lines.Count -eq 1 -and ($row0['op'] -eq 'engine_completed_remove_repeat') -and ($row0['code'] -eq 'E_NOT_FOUND') -and $rrDecoded.Ok -and $rawDecoded.Contains('task not found: t1')); Info = ("ok={0} code={1}" -f $rrDecoded.Ok, $row0['code']) }

    $pAbsent = Get-PhysicalAbsenceAssessment -ListText "total 0`n-rw-rw---- 1 u0_a200 9999 10 2026-12-20 10:00 other.bin" -ListExit 0 -FileName 'p1-chain.bin'
    $pPresent = Get-PhysicalAbsenceAssessment -ListText "-rw-rw---- 1 u0_a200 9999 6291456 2026-12-20 10:00 p1-chain.bin" -ListExit 0 -FileName 'p1-chain.bin'
    $pDenied = Get-PhysicalAbsenceAssessment -ListText "ls: /storage/emulated/0/Download/XDownload: Permission denied" -ListExit 1 -FileName 'p1-chain.bin'
    $pNoDir = Get-PhysicalAbsenceAssessment -ListText "ls: /storage/emulated/0/Download/NoDir: No such file or directory" -ListExit 1 -FileName 'p1-chain.bin'
    $tests += [pscustomobject]@{ Name = '21_physical_absence_assessment'; Pass = [bool]($pAbsent.Ok -and $pAbsent.Absent -and (-not $pPresent.Ok) -and $pPresent.Known -and ($pPresent.Reason -eq 'file_present') -and (-not $pDenied.Ok) -and (-not $pDenied.Known) -and $pNoDir.Ok -and $pNoDir.Absent); Info = ("{0}/{1}/{2}/{3}" -f $pAbsent.Reason, $pPresent.Reason, $pDenied.Reason, $pNoDir.Reason) }

    $winDump = "mCurrentFocus=Window{1 u0 com.example.a/.Main t1}`nmCurrentFocus=Window{a1b2c3d u0 com.android.permissioncontroller/com.android.permissioncontroller.permission.ui.GrantPermissionsActivity}"
    $tests += [pscustomobject]@{ Name = '22_focus_window_last_match'; Pass = [bool]((Get-FocusPackageFromWindowDump -Text $winDump) -eq $PermissionControllerPackage); Info = (Get-FocusPackageFromWindowDump -Text $winDump) }

    $samplePerm = @'
<?xml version='1.0' encoding='UTF-8' standalone='yes' ?><hierarchy rotation="0"><node index="0" text="" package="com.android.permissioncontroller" bounds="[0,0][100,200]"><node index="0" text="是否允许“XDownload 下载器”发送通知？" package="com.android.permissioncontroller" bounds="[0,0][100,100]" /><node index="1" text="允许" clickable="true" enabled="true" package="com.android.permissioncontroller" bounds="[10,120][110,160]" /></node></hierarchy>
'@
    $pa = Get-PermissionDialogAnalysis -XmlText $samplePerm
    $pd = Get-PermissionDialogDecision -Analysis $pa -FocusPackage $PermissionControllerPackage
    $pdMismatch = Get-PermissionDialogDecision -Analysis $pa -FocusPackage $Package
    $nonNotif = Get-PermissionDialogAnalysis -XmlText $samplePerm.Replace('发送通知', '访问您设备上的照片')
    $pdNonNotif = Get-PermissionDialogDecision -Analysis $nonNotif -FocusPackage $PermissionControllerPackage
    $tests += [pscustomobject]@{ Name = '23_perm_dialog_allow'; Pass = [bool]($pa.Parsed -and $pa.IsNotification -and ($pa.AllowCenterX -eq 60) -and ($pa.AllowCenterY -eq 140) -and ($pd.Action -eq 'allow')); Info = ("{0} {1},{2}" -f $pd.Status, $pa.AllowCenterX, $pa.AllowCenterY) }
    $tests += [pscustomobject]@{ Name = '24_perm_dialog_skip_non_notification_or_focus'; Pass = [bool](($pdMismatch.Action -eq 'skip') -and ($pdMismatch.Status -eq 'foreground_mismatch') -and ($pdNonNotif.Action -eq 'skip') -and ($pdNonNotif.Status -eq 'non_notification')); Info = ("{0}/{1}" -f $pdMismatch.Status, $pdNonNotif.Status) }

    $wire = Test-ScriptCommandWiring -Path $PSCommandPath
    $wireIssueNames = @($wire.Issues | ForEach-Object { $_.Name + '@' + $_.Line })
    $tests += [pscustomobject]@{ Name = '25_script_command_wiring'; Pass = [bool]($wire.Ok -and ($wire.ParseErrors.Count -eq 0) -and ($wire.Issues.Count -eq 0) -and ($wire.CommandCount -gt 0)); Info = ("commands={0} defined={1} dynamic={2} issues={3}" -f $wire.CommandCount, $wire.DefinedCount, $wire.DynamicCount, ($wireIssueNames -join ',')) }
    $wirePath = Join-Path $OutDir 'wiring-typo-fixture.ps1'
    $wireFixture = "function Invoke-SegmentsSafely { param([object[]]`$Segments) return `$Segments }`nInvoke-SegmentSafely -Segments @()`n"
    [System.IO.File]::WriteAllText($wirePath, $wireFixture, (New-Object System.Text.UTF8Encoding($false)))
    $wireBad = Test-ScriptCommandWiring -Path $wirePath
    Remove-Item -LiteralPath $wirePath -Force -ErrorAction SilentlyContinue
    $wireBadName = ''
    if ($wireBad.Issues.Count -gt 0) { $wireBadName = [string]$wireBad.Issues[0].Name }
    $tests += [pscustomobject]@{ Name = '26_script_command_wiring_detects_typo'; Pass = [bool]((-not $wireBad.Ok) -and ($wireBad.Issues.Count -eq 1) -and ($wireBadName -eq 'Invoke-SegmentSafely') -and $wireBad.Issues[0].LocalStyle); Info = ("ok={0} issues={1} name={2}" -f $wireBad.Ok, $wireBad.Issues.Count, $wireBadName) }

    $policy = Test-ScriptStaticPolicies -Path $PSCommandPath
    $tests += [pscustomobject]@{ Name = '27_script_static_policies_no_remove_all_dev_uninstall_bom'; Pass = [bool]($policy.Ok -and (-not $policy.HasRemoveAll) -and (-not $policy.RealPkgCommand) -and $policy.HasDevUninstall -and $policy.HasBom); Info = ("ok={0} reason={1} bom={2} devUninstall={3}" -f $policy.Ok, $policy.Reason, $policy.HasBom, $policy.HasDevUninstall) }

    $shortRels = @($good -split "`n" | Where-Object { $_ -notmatch ' op=(openWrite|deleteEntry)_invalid_rel ' }) -join "`n"
    $assShort = Get-SafOpsProbeAssessment -Text $shortRels
    $tests += [pscustomobject]@{ Name = '28_probe_invalid_rel_min_count'; Pass = [bool]((-not $assShort.Ok) -and (@($assShort.Missing) -contains 'openWrite_invalid_rel') -and (@($assShort.Missing) -contains 'deleteEntry_invalid_rel')); Info = $assShort.Reason }

    $realFinishLine = 'time=1797759516213 op=finish ok=true passed=52 failed=0'
    $assRealFinish = Get-SafOpsProbeAssessment -Text $good
    $tests += [pscustomobject]@{ Name = '29_probe_finish_time_prefix_true'; Pass = [bool]((Test-ProbeFinishLine -Text $realFinishLine) -and $assRealFinish.Finished -and $assRealFinish.Ok -and ($assRealFinish.Passed -eq 52) -and ($assRealFinish.Failed -eq 0) -and ($assRealFinish.Total -eq 52)); Info = ("finished={0} passed={1} failed={2} total={3}" -f $assRealFinish.Finished, $assRealFinish.Passed, $assRealFinish.Failed, $assRealFinish.Total) }

    $failedFinishLine = 'time=1797759516213 op=finish ok=false passed=51 failed=1'
    $failedFinishText = $good.Replace($realFinishLine, $failedFinishLine)
    $assTimeFail = Get-SafOpsProbeAssessment -Text $failedFinishText
    $tests += [pscustomobject]@{ Name = '30_probe_finish_time_prefix_false'; Pass = [bool]((Test-ProbeFinishLine -Text $failedFinishLine) -and $assTimeFail.Finished -and (-not $assTimeFail.Ok) -and ($assTimeFail.Passed -eq 51) -and ($assTimeFail.Failed -eq 1) -and ($assTimeFail.Total -eq 52) -and (@($assTimeFail.Mismatch) -contains 'finish_failed=1')); Info = ("finished={0} ok={1} passed={2} failed={3} total={4}" -f $assTimeFail.Finished, $assTimeFail.Ok, $assTimeFail.Passed, $assTimeFail.Failed, $assTimeFail.Total) }

    $legacyFinishLine = '1797759516213 op=finish ok=true passed=52 failed=0'
    $legacyFinishText = $good.Replace($realFinishLine, $legacyFinishLine)
    $assLegacyFinish = Get-SafOpsProbeAssessment -Text $legacyFinishText
    $tests += [pscustomobject]@{ Name = '31_probe_finish_legacy_prefix'; Pass = [bool]((Test-ProbeFinishLine -Text $legacyFinishLine) -and $assLegacyFinish.Finished -and $assLegacyFinish.Ok -and ($assLegacyFinish.Passed -eq 52) -and ($assLegacyFinish.Failed -eq 0) -and ($assLegacyFinish.Total -eq 52)); Info = ("finished={0} ok={1} total={2}" -f $assLegacyFinish.Finished, $assLegacyFinish.Ok, $assLegacyFinish.Total) }

    $allProbeRows = @(Get-ProbeLines -Text $good)
    $allTimeFields = $true
    foreach ($row in $allProbeRows) {
        if ((-not $row.Fields.ContainsKey('time')) -or (-not $row.Fields.ContainsKey('op'))) { $allTimeFields = $false; break }
    }
    $engineRows = @($allProbeRows | Where-Object { [string]$_.Fields['op'] -like 'engine_*' })
    $tests += [pscustomobject]@{ Name = '32_probe_all_rows_time_prefix'; Pass = [bool](($allProbeRows.Count -eq 53) -and $allTimeFields -and ($engineRows.Count -eq 11) -and ($allProbeRows[52].Fields['op'] -eq 'finish')); Info = ("rows={0} engine={1} allTime={2}" -f $allProbeRows.Count, $engineRows.Count, $allTimeFields) }

    $passCount = 0
    $fails = @()
    foreach ($t in $tests) {
        if ($t.Pass) { $passCount++ } else { $fails += $t.Name }
    }
    $failCount = $tests.Count - $passCount
    $verdict = 'FAIL'
    if ($failCount -eq 0) { $verdict = 'PASS' }
    Write-Host ("SELFTEST result={0} pass={1} fail={2} total={3}" -f $verdict, $passCount, $failCount, $tests.Count)
    if ($failCount -gt 0) { Write-Host ("SELFTEST failures=" + ($fails -join ',')) }
    if ($failCount -eq 0) { return 0 }
    return 1
}

function Get-P1ChainLogAssessment {
    param([string]$Text, [long]$ExpectedSize = 6291456)
    $r = [pscustomobject]@{
        Ok = $false; Reason = ''; LineCount = 0; TaskId = ''
        ColumnsOk = $false; Monotonic = $false
        AddSeen = $false; DownloadingSeen = $false; PausedFrozenSeen = $false; ResumedSeen = $false; CompletedSeen = $false; PassSeen = $false
        LastPhase = ''; LastLine = ''; LastCompleted = [long]-1; LastTotal = [long]-1
    }
    if ([string]::IsNullOrWhiteSpace($Text)) { $r.Reason = 'empty'; return $r }
    $rows = @()
    foreach ($raw in ($Text -split "`r?`n")) {
        if ([string]::IsNullOrWhiteSpace($raw)) { continue }
        $cols = @($raw.Trim() -split '\s+')
        if ($cols.Count -ne 8) { $r.Reason = ('columns=' + $cols.Count); return $r }
        $epoch = [long]0
        if (-not [long]::TryParse($cols[0], [ref]$epoch)) { $r.Reason = 'bad_epoch'; return $r }
        $completed = [long]0
        if (-not [long]::TryParse($cols[4], [ref]$completed)) { $r.Reason = 'bad_completed'; return $r }
        $total = [long]0
        if (-not [long]::TryParse($cols[5], [ref]$total)) { $r.Reason = 'bad_total'; return $r }
        $speed = [long]0
        if (-not [long]::TryParse($cols[6], [ref]$speed)) { $r.Reason = 'bad_speed'; return $r }
        $rows += [pscustomobject]@{
            Raw = $raw.Trim(); Epoch = $epoch; Phase = $cols[1]; TaskId = $cols[2]; State = $cols[3]
            Completed = $completed; Total = $total; Speed = $speed; Detail = $cols[7]
        }
    }
    if ($rows.Count -eq 0) { $r.Reason = 'no_rows'; return $r }
    $r.LineCount = $rows.Count
    $r.ColumnsOk = $true
    $taskId = ''
    $badTask = $false
    $mono = $true
    $epochMono = $true
    $failSeen = $false
    $freezeOk = $false
    $prevCompleted = [long]-1
    $prevEpoch = [long]-1
    foreach ($row in $rows) {
        if ($prevEpoch -ge 0 -and $row.Epoch -lt $prevEpoch) { $epochMono = $false }
        $prevEpoch = $row.Epoch
        if ($row.Phase -eq 'FAIL') { $failSeen = $true }
        if ($row.Phase -eq 'trigger' -and $row.TaskId -eq '-') { continue }
        if ($taskId -eq '' -and $row.TaskId -ne '-') { $taskId = $row.TaskId }
        if ($row.TaskId -eq '-' -or $row.TaskId -ne $taskId) { $badTask = $true }
        if ($prevCompleted -ge 0 -and $row.Completed -lt $prevCompleted) { $mono = $false }
        $prevCompleted = $row.Completed
        if ($row.Phase -eq 'add') { $r.AddSeen = $true }
        elseif ($row.Phase -eq 'downloading') { $r.DownloadingSeen = $true }
        elseif ($row.Phase -eq 'paused-frozen') {
            $r.PausedFrozenSeen = $true
            if ($row.Detail -match 'stableMs=(\d+)') {
                if ([int]$Matches[1] -ge 2000) { $freezeOk = $true }
            }
        }
        elseif ($row.Phase -eq 'resumed') { $r.ResumedSeen = $true }
        elseif ($row.Phase -eq 'completed') { $r.CompletedSeen = $true }
        elseif ($row.Phase -eq 'PASS') { $r.PassSeen = $true }
    }
    $r.TaskId = $taskId
    $r.Monotonic = [bool]($mono -and $epochMono)
    $last = $rows[$rows.Count - 1]
    $r.LastPhase = $last.Phase
    $r.LastLine = $last.Raw
    $r.LastCompleted = $last.Completed
    $r.LastTotal = $last.Total
    if ($failSeen) { $r.Reason = 'fail_phase_present'; return $r }
    if ($badTask) { $r.Reason = 'mixed_task_ids'; return $r }
    if (-not $mono) { $r.Reason = 'completed_not_monotonic'; return $r }
    if (-not $epochMono) { $r.Reason = 'epoch_not_monotonic'; return $r }
    if (-not $r.AddSeen) { $r.Reason = 'add_missing'; return $r }
    if (-not $r.DownloadingSeen) { $r.Reason = 'downloading_missing'; return $r }
    if (-not $r.PausedFrozenSeen) { $r.Reason = 'paused_frozen_missing'; return $r }
    if (-not $freezeOk) { $r.Reason = 'paused_frozen_not_confirmed'; return $r }
    if (-not $r.ResumedSeen) { $r.Reason = 'resumed_missing'; return $r }
    if (-not $r.CompletedSeen) { $r.Reason = 'completed_missing'; return $r }
    if ($last.Phase -ne 'PASS') { $r.Reason = ('last_phase=' + $last.Phase); return $r }
    if ($last.State -ne 'completed') { $r.Reason = ('last_state=' + $last.State); return $r }
    if (($last.Completed -ne $ExpectedSize) -or ($last.Total -ne $ExpectedSize)) { $r.Reason = ('last_size=' + $last.Completed + '/' + $last.Total); return $r }
    if ($last.Detail -notmatch 'all_checks_ok') { $r.Reason = 'pass_detail_mismatch'; return $r }
    $comp = @($rows | Where-Object { $_.Phase -eq 'completed' })
    if ($comp.Count -eq 0) { $r.Reason = 'completed_missing'; return $r }
    $c = $comp[$comp.Count - 1]
    if (($c.State -ne 'completed') -or ($c.Completed -ne $ExpectedSize) -or ($c.Total -ne $ExpectedSize)) { $r.Reason = 'completed_line_mismatch'; return $r }
    $r.Ok = $true
    $r.Reason = 'ok'
    return $r
}

# ===================== 设备文件、失败取证与收尾 =====================

function Invoke-DeviceRunAsCat {
    param([string]$RelPath, [int]$TimeoutMs = 15000)
    $cmd = ("run-as {0} cat {1}" -f $Package, (Quote-RemoteShellPath $RelPath))
    return Invoke-Adb @('shell', $cmd) -TimeoutMs $TimeoutMs
}

function Copy-DeviceFileToOut {
    param([string]$RelPath, [string]$FileName)
    try {
        $r = Invoke-DeviceRunAsCat -RelPath $RelPath
        if ($r.ExitCode -eq 0 -and -not [string]::IsNullOrEmpty($r.Text)) {
            [System.IO.File]::WriteAllText((Join-Path $OutDir $FileName), $r.Text, (New-Object System.Text.UTF8Encoding($false)))
            return $true
        }
    } catch { }
    return $false
}

function Get-FailureExtras {
    param([string]$Tag)
    $dev = Test-AdbDeviceOnline
    if (-not $dev.Online) {
        $script:DeviceOffline = $true
        Write-RunLog ("DEVICE_OFFLINE tag={0} stage=failure_evidence serial={1}" -f $Tag, $Serial)
        return
    }
    $script:DeviceOffline = $false
    try {
        $lc = Invoke-Adb @('logcat', '-d', '-t', '1200') -TimeoutMs 15000
        $sel = @($lc.Lines | Where-Object { $_ -match 'XdDebugProbe|XdP1Harness|XdEngineRepo|XdEngineClient|XdEngineService|XdAndroidHostOps|XdMainActivity|cn\.xdownload\.mobile|AndroidRuntime|FATAL EXCEPTION' })
        [System.IO.File]::WriteAllText((Join-Path $OutDir ("logcat-{0}.txt" -f $Tag)), ($sel -join "`r`n") + "`r`n", (New-Object System.Text.UTF8Encoding($false)))
        Write-RunLog ("logcat tag={0} exit={1} matched_lines={2}" -f $Tag, $lc.ExitCode, $sel.Count)
    } catch { Write-RunLog ("logcat threw: " + $_.Exception.Message) }
    try { [void](Copy-DeviceFileToOut -RelPath $ProbeLogRelFile -FileName ("saf-ops-probe-{0}.log" -f $Tag)) } catch { }
    try { [void](Copy-DeviceFileToOut -RelPath $SafTreeRelFile -FileName ("saf-tree-{0}.txt" -f $Tag)) } catch { }
    try { [void](Copy-DeviceFileToOut -RelPath $ChainLogRelFile -FileName ("p1-chain-{0}.log" -f $Tag)) } catch { }
    try { [void](Copy-DeviceFileToOut -RelPath $TasksJsonRelFile -FileName ("tasks-{0}.json" -f $Tag)) } catch { }
    try { [void](Save-Screenshot (Join-Path $OutDir ("screenshot-{0}.png" -f $Tag))) } catch { }
}

function Invoke-Cleanup {
    $lines = @()
    $lines += @(Stop-FixtureServer)
    $dev = Test-AdbDeviceOnline
    if (-not $dev.Online) {
        $script:DeviceOffline = $true
        $script:Resource['deviceOffline'] = $true
        $lines += ("DEVICE_OFFLINE serial={0} stage=cleanup" -f $Serial)
        $lines += 'device_cleanup_not_executed reason=DEVICE_OFFLINE'
        $text = ($lines -join "`r`n") + "`r`n"
        Add-Content -LiteralPath $CleanupLog -Value $text -Encoding UTF8
        Write-RunLog ("DEVICE_OFFLINE stage=cleanup`n" + $text)
        return @($lines | Where-Object { $_ -match '_error|uninstall_error|still_listed=True|package_present_after_uninstall=True|only_real_package=False' })
    }
    $script:DeviceOffline = $false
    $script:Resource['deviceOffline'] = $false
    # 失败留证副本（在 pm clear 之前抓取探针日志与任务文件）
    try { if (Copy-DeviceFileToOut -RelPath $ProbeLogRelFile -FileName 'saf-ops-probe.log') { $script:SafOps.probeLogCopied = $true } } catch { }
    try { [void](Copy-DeviceFileToOut -RelPath $SafTreeRelFile -FileName 'saf-tree.txt') } catch { }
    try { [void](Copy-DeviceFileToOut -RelPath $ChainLogRelFile -FileName 'p1-chain.log') } catch { }
    try { [void](Copy-DeviceFileToOut -RelPath $TasksJsonRelFile -FileName 'tasks-final.json') } catch { }
    if ($script:ReverseAdded) {
        try {
            $rr = Invoke-Adb @('reverse', '--remove', ("tcp:{0}" -f $Port))
            $list = Invoke-Adb @('reverse', '--list')
            $still = ($list.Text -match ("tcp:" + $Port + '\s'))
            $lines += ("reverse_remove_port={0} exit={1} still_listed={2}" -f $Port, $rr.ExitCode, $still)
            if ($still -or $rr.ExitCode -ne 0) { $lines += 'reverse_remove_error' }
        } catch { $lines += ("reverse_remove_error " + $_.Exception.Message) }
        $script:ReverseAdded = $false
    }
    try {
        $fs = Invoke-Adb @('shell', 'am', 'force-stop', $Package)
        $lines += ("adb shell am force-stop {0} -> exit={1}" -f $Package, $fs.ExitCode)
    } catch { $lines += ("force_stop_error " + $_.Exception.Message) }
    try {
        $hk = Invoke-Adb @('shell', 'input', 'keyevent', 'KEYCODE_HOME')
        $lines += ("adb shell input keyevent KEYCODE_HOME -> exit={0}" -f $hk.ExitCode)
    } catch { $lines += ("keyevent_home_error " + $_.Exception.Message) }
    $steps = @(@('shell', 'pm', 'clear', $Package), @('uninstall', $Package))
    foreach ($step in $steps) {
        try {
            $r = Invoke-Adb $step
            $lines += (("adb " + ($step -join ' ') + " -> exit=" + $r.ExitCode + " out=" + (Get-OutputSummary -Text $r.Text -MaxLength 120)))
            if (($step[0] -eq 'shell') -and ($r.ExitCode -ne 0)) { $lines += 'pm_clear_error' }
            if (($step[0] -eq 'uninstall') -and (($r.ExitCode -ne 0) -or ($r.Text -notmatch '(?m)^\s*Success\s*$'))) { $lines += 'uninstall_error' }
        } catch {
            $lines += (("adb " + ($step -join ' ') + " -> threw " + $_.Exception.Message))
            if ($step[0] -eq 'uninstall') { $lines += 'uninstall_error' }
        }
    }
    try {
        $pk = Invoke-Adb @('shell', 'pm', 'list', 'packages', $Package)
        $present = ($pk.ExitCode -eq 0) -and ($pk.Text -match ('package:' + [regex]::Escape($Package) + '(\s|$)'))
        $lines += ("package_present_after_uninstall={0}" -f $present)
        $script:Resource['uninstalled'] = (-not $present)
    } catch { $lines += ("package_check_error " + $_.Exception.Message); $script:Resource['uninstalled'] = $false }
    try {
        $allPkgs = Invoke-Adb @('shell', 'pm', 'list', 'packages')
        if ($allPkgs.ExitCode -ne 0) {
            $lines += ("package_list_check_error exit=" + $allPkgs.ExitCode)
        } else {
            $xpkgs = @(Get-XDownloadPackagesFromList -Text $allPkgs.Text)
            $onlyReal = (($xpkgs.Count -eq 1) -and ($xpkgs[0] -eq $RealPackage))
            $lines += ("xdownload_packages_after_cleanup={0} only_real_package={1}" -f ($xpkgs -join ','), $onlyReal)
            $script:Resource['xdownloadPackagesAfterCleanup'] = @($xpkgs)
        }
    } catch { $lines += ("package_list_check_error " + $_.Exception.Message) }
    foreach ($tf in $TempFilesRemote) {
        try {
            $rm = Invoke-Adb @('shell', ("rm -f " + (Quote-RemoteShellPath $tf)))
            $chk = Invoke-Adb @('shell', ("test -e " + (Quote-RemoteShellPath $tf) + " && echo present || echo absent"))
            $remaining = [bool]($chk.Text -match 'present')
            $lines += ("temp_cleanup file={0} rm_exit={1} remaining={2}" -f $tf, $rm.ExitCode, $remaining)
            if ($remaining) { $lines += 'temp_cleanup_error' }
        } catch { $lines += ("temp_cleanup_error " + $_.Exception.Message) }
    }
    $text = ($lines -join "`r`n") + "`r`n"
    Add-Content -LiteralPath $CleanupLog -Value $text -Encoding UTF8
    Write-RunLog ("cleanup:`n" + $text)
    return @($lines | Where-Object { $_ -match '_error|uninstall_error|still_listed=True|package_present_after_uninstall=True|only_real_package=False|remaining=True' })
}

# ===================== 入口 =====================

if ($SelfTest) {
    $code = Invoke-SelfTest
    exit $code
}

$script:Stage = 'preflight'
$cleanupIssues = @()
try {
    Write-RunLog ("start outDir={0} serial={1} port={2}" -f $OutDir, $Serial, $Port)
    if ($Package -ne 'cn.xdownload.mobile.dev') { throw 'package_guard_mismatch' }
    if (-not (Test-Path -LiteralPath $Apk)) { throw ("apk_missing: " + $Apk) }
    if (-not (Test-Path -LiteralPath $ServerScript)) { throw ("fixture_server_missing: " + $ServerScript) }
    if (-not (Test-Path -LiteralPath $FixtureRoot)) { throw ("fixture_root_missing: " + $FixtureRoot) }
    if ($null -eq (Get-Command $Node -ErrorAction SilentlyContinue)) { throw ("node_missing: " + $Node) }
    if ((-not $script:PlanOnly) -and (-not $HostPreflightOnly) -and $null -eq (Get-Command $Adb -ErrorAction SilentlyContinue)) { throw ("adb_missing: " + $Adb) }
    if ($Port -lt 1024 -or $Port -gt 65535) { throw ("port_invalid: " + $Port) }
    if ($EnginePrepTimeoutMs -lt 3000 -or $EnginePrepTimeoutMs -gt 120000) { throw ("engine_prep_timeout_invalid: " + $EnginePrepTimeoutMs) }
    if ($SafPickTimeoutMs -lt 10000 -or $SafPickTimeoutMs -gt 300000) { throw ("saf_pick_timeout_invalid: " + $SafPickTimeoutMs) }
    if ($ChainTimeoutMs -lt 10000 -or $ChainTimeoutMs -gt 180000) { throw ("chain_timeout_invalid: " + $ChainTimeoutMs) }
    if ($ProbeTimeoutMs -lt 10000 -or $ProbeTimeoutMs -gt 180000) { throw ("probe_timeout_invalid: " + $ProbeTimeoutMs) }
    if ($MainSize -lt 1048576 -or $MainSize -gt 16777216) { throw ("main_size_invalid: " + $MainSize) }
    if ($AbortSize -lt 1048576 -or $AbortSize -gt 33554432) { throw ("abort_size_invalid: " + $AbortSize) }
    if ($AbortThrottleBps -lt 1024 -or $AbortThrottleBps -gt 4194304) { throw ("abort_throttle_invalid: " + $AbortThrottleBps) }

    $wiring = Test-ScriptCommandWiring -Path $PSCommandPath
    if (-not $wiring.Ok) {
        $wiringIssueText = (@($wiring.Issues | ForEach-Object { $_.Name + '@' + $_.Line }) -join ',')
        if ($wiring.ParseErrors.Count -gt 0) { $wiringIssueText = 'parse_errors=' + $wiring.ParseErrors.Count + ';' + $wiringIssueText }
        throw ("script_command_wiring_failed: " + $wiringIssueText)
    }
    Write-RunLog ("script wiring ok commands={0} defined={1} dynamic={2}" -f $wiring.CommandCount, $wiring.DefinedCount, $wiring.DynamicCount)

    $apkItem = Get-Item -LiteralPath $Apk
    $apkSha = (Get-FileHash -LiteralPath $Apk -Algorithm SHA256).Hash.ToUpperInvariant()
    $apkName = $apkItem.Name
    $baselineSha = ''
    if (-not [string]::IsNullOrWhiteSpace($ExpectedSha256)) {
        $baselineSha = $ExpectedSha256.Trim().ToUpperInvariant()
        if ($baselineSha -notmatch '^[0-9A-F]{64}$') { throw 'expected_sha256_format_invalid' }
    } elseif (Test-Path -LiteralPath $SumsPathSafOps) {
        foreach ($ln in (Get-Content -LiteralPath $SumsPathSafOps)) {
            if ($ln -match '^([0-9A-Fa-f]{64})\s+\S*' + [regex]::Escape($apkName) + '(\s+size=(\d+))?') {
                $baselineSha = $Matches[1].ToUpperInvariant(); break
            }
        }
    }
    if ($baselineSha -eq '') { throw ("apk_sha_baseline_missing: provide -ExpectedSha256 or entry in " + $SumsPathSafOps) }
    if ($apkSha -ne $baselineSha) { throw ("apk_sha_mismatch: file=" + $apkSha + " baseline=" + $baselineSha) }
    Write-RunLog ("apk sha ok name={0} size={1} sha256={2}" -f $apkName, $apkItem.Length, $apkSha)
    $script:Resource['apk'] = $Apk
    $script:Resource['apkSha256'] = $apkSha
    $script:Resource['apkSize'] = $apkItem.Length
    $script:Resource['scriptSha256'] = (Get-FileHash -LiteralPath $PSCommandPath -Algorithm SHA256).Hash.ToUpperInvariant()

    $aapt = Get-AaptPath
    if ($aapt -eq '') { throw 'aapt_missing' }
    $badging = @(& $aapt dump badging $Apk 2>&1 | ForEach-Object { "$_" })
    $badgingExit = $LASTEXITCODE
    [System.IO.File]::WriteAllText((Join-Path $OutDir 'apk-info.txt'), ($badging -join "`r`n") + "`r`n", (New-Object System.Text.UTF8Encoding($false)))
    $badgingText = $badging -join "`n"
    if ($badgingExit -ne 0 -or $badgingText -notmatch "package: name='cn\.xdownload\.mobile\.dev'") { throw ("apk_package_mismatch: aapt exit=" + $badgingExit) }
    if ($badgingText -notmatch "launchable-activity: name='cn\.xdownload\.mobile\.MainActivity'") { throw 'apk_launchable_activity_mismatch' }
    Write-RunLog ("aapt ok package={0}" -f $Package)

    if ($script:PlanOnly) {
        Write-RunLog "[WhatIf] host-side validation passed; no device or fixture-server action executed"
        Write-RunLog ("[WhatIf] node {0} --host 127.0.0.1 --port {1} --root {2} --log-file {3}" -f $ServerScript, $Port, $FixtureRoot, $FixtureLog)
        Write-RunLog ("[WhatIf] mainUrl={0} abortUrl={1}" -f $MainUrl, $AbortUrl)
        Write-RunLog ("[WhatIf] order: install dev APK -> pm clear -> pm grant POST_NOTIFICATIONS -> am start --ez xdPickSaf true -> LEAD/operator picks 内部存储/Download/XDownload -> 使用此文件夹 -> 允许 (script waits <= {0}ms, never taps picker UI; only permissioncontroller notification prompt may be tapped) -> saf-tree.txt result=ok/uri/persisted_flags=3/requested_flags=3" -f $SafPickTimeoutMs)
        Write-RunLog ("[WhatIf] engine prep: force-stop (keeps data+SAF grant) -> normal start -> foreground + files/engine <= {0}ms" -f $EnginePrepTimeoutMs)
        Write-RunLog ("[WhatIf] main chain: am start --es xdP1Url '{0}' --es xdP1Target 'saf:<uri>' -> wait files/p1-chain.log PASS completed {1} <= {2}ms" -f $MainUrl, $MainSize, $ChainTimeoutMs)
        Write-RunLog ("[WhatIf] probe: am start --ez xdSafOpsProbe true --es xdSafOpsSlowUrl '{0}' --es xdSafOpsDoneName 'p1-chain.bin' -> wait files/saf-ops-probe.log op=finish <= {1}ms; asserts -2/-4/-3, H2 idempotency, direct abort(commit=false), direct memory/tree deleteEntry, engine completed remove+repeat, engine downloading abort remove+repeat" -f $AbortUrl, $ProbeTimeoutMs)
        Write-RunLog ("[WhatIf] physical absence: adb shell ls -l /storage/emulated/0/Download/XDownload; files {0}, {1}, {2} expected absent (ls unavailable -> WARN)" -f $MainFileName, $AbortFileName, ($DirectProbeFiles -join ','))
        Write-RunLog ("[WhatIf] cleanup: stop fixture; adb reverse --remove tcp:{0} only; force-stop; KEYCODE_HOME; pm clear {1}; adb uninstall {1}; remove /sdcard/xd-safops-*.xml; verify pm list packages xdownload only {2} (real package untouched)" -f $Port, $Package, $RealPackage)
        $script:Result = 'WHATIF'
        $script:Reason = 'plan_only'
        $script:ExitCode = 0
    } elseif ($HostPreflightOnly) {
        $script:Stage = 'hostpreflight'
        Start-FixtureServerAndWaitHealthy
        $mainFile = Join-Path $OutDir 'expected-p1-chain.bin'
        Invoke-WebRequest -UseBasicParsing -Uri $MainUrl -OutFile $mainFile -TimeoutSec 120
        $mi = Get-Item -LiteralPath $mainFile
        if ($mi.Length -ne $MainSize) { throw ("expected_main_size_mismatch: {0} != {1}" -f $mi.Length, $MainSize) }
        $mainSha = (Get-FileHash -LiteralPath $mainFile -Algorithm SHA256).Hash.ToUpperInvariant()
        Remove-Item -LiteralPath $mainFile -Force
        $abortHead = Invoke-WebRequest -UseBasicParsing -Method Head -Uri $AbortUrl -TimeoutSec 10
        $abortLen = ''
        try { $abortLen = [string]$abortHead.Headers['Content-Length'] } catch { }
        if (($abortHead.StatusCode -ne 200) -or ($abortLen -ne [string]$AbortSize)) { throw ("fixture_abort_head_mismatch: status=" + $abortHead.StatusCode + ",len=" + $abortLen) }
        Write-RunLog ("host preflight fixture main size={0} sha256={1} abortHead status=200 size={2} throttleBps={3}" -f $MainSize, $mainSha, $AbortSize, $AbortThrottleBps)
        $fixtureLogText = ''
        $logDeadline = (Get-Date).AddSeconds(3)
        do {
            try { if (Test-Path -LiteralPath $FixtureLog) { $fixtureLogText = Read-TextFileShared -Path $FixtureLog } } catch { $fixtureLogText = '' }
            if ($fixtureLogText -match 'REQ ') { break }
            Start-Sleep -Milliseconds 150
        } while ((Get-Date) -lt $logDeadline)
        if ($fixtureLogText -notmatch 'REQ ') { throw 'fixture_log_not_readable_while_running' }
        if ($fixtureLogText -notmatch 'status=200') { throw 'fixture_log_missing_status_200' }
        if (-not (Test-Path -LiteralPath $FixtureOut)) { throw 'fixture_stdout_redirect_missing' }
        Write-RunLog ("host preflight fixture.log shared-read ok bytes={0}" -f $fixtureLogText.Length)
        $script:Resource['mainSha256'] = $mainSha
        $script:Result = 'HOSTPREFLIGHT'
        $script:Reason = 'fixture_health_ok'
        $script:ExitCode = 0
    } else {
        # ===================== 设备侧流程 =====================
        $script:Started = $true
        $script:Stage = 'preflight'
        $state = Invoke-Adb @('get-state') -TimeoutMs 10000
        Write-Preflight ("get-state: " + $state.Text.Trim())
        if ($state.Text.Trim() -ne 'device') { throw ("device_offline: " + (Get-OutputSummary -Text $state.Text -MaxLength 120)) }
        $sdkText = (Invoke-Adb @('shell', 'getprop', 'ro.build.version.sdk')).Text.Trim()
        $sdk = 0; [void][int]::TryParse($sdkText, [ref]$sdk)
        $propText = (Invoke-Adb @('shell', 'getprop', 'ro.product.model')).Text.Trim()
        Write-Preflight ("sdk={0} model={1}" -f $sdk, $propText)
        $disp = Invoke-Adb @('shell', 'dumpsys', 'window') -TimeoutMs 15000
        $focusNow = Get-FocusPackageFromWindowDump -Text $disp.Text
        Write-Preflight ("initial_focus={0}" -f $focusNow)
        Write-RunLog ("DEVICE serial={0} sdk={1} model={2} initial_focus={3}" -f $Serial, $sdk, $propText, $focusNow)

        Start-FixtureServerAndWaitHealthy
        $revList = Invoke-Adb @('reverse', '--list')
        if ($revList.Text -match ("tcp:" + $Port + '\s')) { throw ("reverse_port_already_present: " + $Port) }
        $rev = Invoke-Adb @('reverse', ("tcp:{0}" -f $Port), ("tcp:{0}" -f $Port))
        if ($rev.ExitCode -ne 0) { throw ("reverse_add_failed exit=" + $rev.ExitCode) }
        $script:ReverseAdded = $true

        $inst = Invoke-Adb @('install', '-r', $Apk) -TimeoutMs 60000
        Write-RunLog ("INSTALL exit={0} out={1}" -f $inst.ExitCode, (Get-OutputSummary -Text $inst.Text -MaxLength 160))
        if ($inst.ExitCode -ne 0 -or $inst.Text -notmatch '(?i)Success') { throw ("install_failed exit=" + $inst.ExitCode) }
        if (-not (Wait-PackageVisible -TimeoutMs 15000)) { throw 'package_not_visible_after_install' }
        [void](Invoke-Adb @('shell', 'am', 'force-stop', $Package))
        $clr = Invoke-Adb @('shell', 'pm', 'clear', $Package) -TimeoutMs 30000
        Write-RunLog ("PM_CLEAR exit={0} out={1}" -f $clr.ExitCode, (Get-OutputSummary -Text $clr.Text -MaxLength 80))
        if ($clr.ExitCode -ne 0 -or $clr.Text -notmatch '(?m)^\s*Success\s*$') { throw ("pm_clear_failed: " + (Get-OutputSummary -Text $clr.Text -MaxLength 120)) }
        $grant = $null
        for ($ga = 1; $ga -le 3; $ga++) {
            $grant = Invoke-Adb @('shell', 'pm', 'grant', $Package, 'android.permission.POST_NOTIFICATIONS')
            Write-RunLog ("pm grant POST_NOTIFICATIONS attempt={0}/3 exit={1} out={2}" -f $ga, $grant.ExitCode, (Get-OutputSummary -Text $grant.Text -MaxLength 120))
            if (Test-GrantSuccess -Text $grant.Text -ExitCode $grant.ExitCode) { break }
            Start-Sleep -Milliseconds 500
        }
        $pkgDump = Invoke-Adb @('shell', 'dumpsys', 'package', $Package)
        $pkgGrantedInitial = [bool]($pkgDump.Text -match 'POST_NOTIFICATIONS:\s*granted=true')
        Write-RunLog ("NOTIFICATION_GRANT package_granted={0}" -f $pkgGrantedInitial)
        $script:Resource['notificationPackageGrantedInitial'] = $pkgGrantedInitial

        # ---------- ① SAF 选树（LEAD/操作员在手机上操作；脚本只等待并读 saf-tree.txt） ----------
        $script:Stage = 'saf_pick'
        $pickStart = Invoke-Adb @('shell', 'am', 'start', '-W', '-n', ("{0}/{1}" -f $Package, $Activity), '--ez', 'xdPickSaf', 'true') -TimeoutMs 15000
        Write-RunLog ("am start xdPickSaf exit={0} out={1}" -f $pickStart.ExitCode, (Get-OutputSummary -Text $pickStart.Text -MaxLength 160))
        [System.IO.File]::WriteAllText((Join-Path $OutDir 'am-start-pick-saf.txt'), $pickStart.Text, (New-Object System.Text.UTF8Encoding($false)))
        if (Test-AmStartFailed -Text $pickStart.Text -ExitCode $pickStart.ExitCode) { throw ("am_start_pick_saf_failed: " + (Get-OutputSummary -Text $pickStart.Text -MaxLength 160)) }
        $pickSw = [System.Diagnostics.Stopwatch]::StartNew()
        $pickOutcome = 'timeout'
        $pickReason = ''
        $safRaw = ''
        $safFilePresent = $false
        $lastWaitLogMs = -100000
        $lastPermCheckMs = -100000
        Write-RunLog ("SAF_PICK_START timeoutMs={0} contains={1}" -f $SafPickTimeoutMs, $SafTreeDocIdContains)
        while ($true) {
            $elapsed = [int]$pickSw.ElapsedMilliseconds
            if (($lastPermCheckMs -lt 0) -or (($elapsed - $lastPermCheckMs) -ge 5000)) {
                try {
                    $permPick = Invoke-PermissionDialogStep -TimeoutMs 2500 -PollMs 300 -MaxAttempts 2
                    $script:Resource['permissionDialogPick'] = $permPick.Outcome
                } catch {
                    $script:Resource['permissionDialogPick'] = 'error'
                }
                $lastPermCheckMs = [int]$pickSw.ElapsedMilliseconds
            }
            $sr = Invoke-DeviceRunAsCat -RelPath $SafTreeRelFile
            $safFilePresent = [bool](($sr.ExitCode -eq 0) -and (-not [string]::IsNullOrWhiteSpace($sr.Text)))
            if ($safFilePresent) { $safRaw = ($sr.Text -replace "`r", '') } else { $safRaw = '' }
            $elapsed = [int]$pickSw.ElapsedMilliseconds
            $pickDecision = Get-SafPickWaitDecision -ElapsedMs $elapsed -IntervalMs 5000 -TimeoutMs $SafPickTimeoutMs -FilePresent $safFilePresent -Text $safRaw
            if ($pickDecision.State -ne 'wait') {
                $pickOutcome = $pickDecision.State
                $pickReason = $pickDecision.Reason
                break
            }
            if (($lastWaitLogMs -lt 0) -or (($elapsed - $lastWaitLogMs) -ge 5000)) {
                Write-RunLog ("WAITING_FOR_SAF_PICK elapsedMs={0} filePresent={1} reason={2}" -f $elapsed, $safFilePresent, $pickDecision.Reason)
                Write-RunLog "SAF_PICK_PROMPT 请 LEAD 或操作员在手机系统选择器中选择 内部存储/Download/XDownload → 使用此文件夹 → 允许（脚本不点击选树 UI）"
                $script:Resource['safPickElapsedMs'] = $elapsed
                $lastWaitLogMs = $elapsed
            }
            Start-Sleep -Milliseconds 1000
        }
        $pickSw.Stop()
        $script:SafOps.pickOutcome = $pickOutcome
        if ($safFilePresent) { [System.IO.File]::WriteAllText((Join-Path $OutDir 'saf-tree.txt'), $safRaw, (New-Object System.Text.UTF8Encoding($false))) }
        $safParsed = ConvertFrom-SafTreeText -Text $safRaw
        Write-RunLog ("SAF_TREE_READ outcome={0} filePresent={1} result={2} uri={3} persisted_flags={4} requested_flags={5} error={6} time={7}" -f $pickOutcome, $safFilePresent, $safParsed.Result, $safParsed.Uri, $safParsed.PersistedFlags, $safParsed.RequestedFlags, $safParsed.Error, $safParsed.Time)
        $script:SafOps.safTreeRaw = $safRaw
        $script:SafOps.safTreeResult = $safParsed.Result
        $script:SafOps.safTreeUri = $safParsed.Uri
        $script:SafOps.safTreePersistedFlags = $safParsed.PersistedFlags
        $script:SafOps.safTreeRequestedFlags = $safParsed.RequestedFlags
        $script:SafOps.safTreeError = $safParsed.Error
        if ($pickOutcome -ne 'ready') { throw ("saf_tree_pick_failed: " + $pickReason) }
        $safSel = Get-SafSelectionAssessment -Text $safRaw -DocIdContains $SafTreeDocIdContains
        Write-RunLog ("SAF_TREE_ASSESS ok={0} reason={1} docId={2} relPath={3} persisted_flags={4} requested_flags={5}" -f $safSel.Ok, $safSel.Reason, $safSel.TreeDocId, $safSel.RelPath, $safParsed.PersistedFlags, $safParsed.RequestedFlags)
        Set-Criterion 'pickOk' $safSel.Ok $safSel.Reason
        Set-Criterion 'flagsOk' (($safParsed.PersistedFlags -eq '3') -and ($safParsed.RequestedFlags -eq '3')) 'persisted_or_requested_flags_not_3'
        if (-not $safSel.Ok) { throw ("saf_tree_rejected: " + $safSel.Reason) }
        $safTargetRef = $safSel.TargetRef
        if ($safTargetRef -match "[\r\n']") { throw 'saf_target_ref_unsafe' }
        $script:SafOps.targetRef = $safTargetRef
        $script:SafOps.safTreeDocId = $safSel.TreeDocId
        $script:SafOps.safTreeRelPath = $safSel.RelPath
        $script:SafOps.physicalDir = $safSel.PhysicalDir
        $script:Resource['safTargetRef'] = $safTargetRef
        $script:Resource['safPhysicalDir'] = $safSel.PhysicalDir
        Write-RunLog ("SAF_TARGET_BOUND target={0} physicalDir={1}" -f $safTargetRef, $safSel.PhysicalDir)

        # ---------- ② 引擎预热：force-stop（保留数据/持久 SAF 授权）→ 普通启动 → 等 files/engine ----------
        $script:Stage = 'engine_prep'
        $prepFs = Invoke-Adb @('shell', 'am', 'force-stop', $Package)
        Write-RunLog ("ENGINE_PREP force_stop exit={0} out={1}" -f $prepFs.ExitCode, (Get-OutputSummary -Text $prepFs.Text -MaxLength 80))
        $prepStart = Invoke-Adb @('shell', 'am', 'start', '-W', '-n', ("{0}/{1}" -f $Package, $Activity)) -TimeoutMs 15000
        Write-RunLog ("ENGINE_PREP normal_start exit={0} out={1}" -f $prepStart.ExitCode, (Get-OutputSummary -Text $prepStart.Text -MaxLength 160))
        [System.IO.File]::WriteAllText((Join-Path $OutDir 'am-start-engine-prep.txt'), $prepStart.Text, (New-Object System.Text.UTF8Encoding($false)))
        if (Test-AmStartFailed -Text $prepStart.Text -ExitCode $prepStart.ExitCode) { throw ("engine_prep_normal_start_failed: " + (Get-OutputSummary -Text $prepStart.Text -MaxLength 160)) }
        $prepSw = [System.Diagnostics.Stopwatch]::StartNew()
        $prepDecision = $null
        $prepForeground = $false
        $engineDirPresent = $false
        $prepLastFgMs = -100000
        $prepLastLogMs = -100000
        Write-RunLog ("ENGINE_PREP start timeoutMs={0} intervalMs=500" -f $EnginePrepTimeoutMs)
        while ($true) {
            $ed = Invoke-Adb @('shell', ("run-as {0} ls -d files/engine" -f $Package))
            $engineDirPresent = [bool](($ed.ExitCode -eq 0) -and ($ed.Text -match '(?m)(^|/)files/engine\s*$'))
            $prepElapsed = [int]$prepSw.ElapsedMilliseconds
            if ((-not $prepForeground) -and ($prepElapsed -ge 1000) -and (($prepElapsed - $prepLastFgMs) -ge 2000)) {
                try {
                    $prepFg = Get-ForegroundState
                    if ($prepFg.Package -eq $PermissionControllerPackage) {
                        [void](Invoke-PermissionDialogStep -TimeoutMs 4000 -PollMs 400 -MaxAttempts 2)
                    }
                    $prepForeground = ($prepFg.Package -eq $Package)
                    Write-RunLog ("ENGINE_PREP foreground package={0} expected={1} source={2}" -f $prepFg.Package, $Package, $prepFg.Source)
                } catch {
                    Write-RunLog ("ENGINE_PREP foreground error={0}" -f ($_.Exception.Message -replace '\s+', ' '))
                }
                $prepLastFgMs = [int]$prepSw.ElapsedMilliseconds
            }
            $prepElapsed = [int]$prepSw.ElapsedMilliseconds
            $prepDecision = Get-EnginePrepDecision -ElapsedMs $prepElapsed -IntervalMs 500 -TimeoutMs $EnginePrepTimeoutMs -EngineDirPresent $engineDirPresent -AppForeground $prepForeground
            if (($prepDecision.State -eq 'wait') -and (($prepLastLogMs -lt 0) -or (($prepElapsed - $prepLastLogMs) -ge 2000))) {
                Write-RunLog ("ENGINE_PREP wait elapsedMs={0} engineDir={1} foreground={2} reason={3}" -f $prepElapsed, $engineDirPresent, $prepForeground, $prepDecision.Reason)
                $prepLastLogMs = $prepElapsed
            }
            if ($prepDecision.State -ne 'wait') { break }
            Start-Sleep -Milliseconds ([Math]::Max(1, [int]$prepDecision.WaitMs))
        }
        $prepSw.Stop()
        Write-RunLog ("ENGINE_PREP result={0} reason={1} elapsedMs={2} engineDir={3} foreground={4}" -f $prepDecision.State, $prepDecision.Reason, $prepSw.ElapsedMilliseconds, $engineDirPresent, $prepForeground)
        if ($prepDecision.State -ne 'ready') { throw ("engine_prep_failed: " + $prepDecision.Reason) }

        # ---------- ③ SAF 主链：P1ChainHarness（6MiB 限速，pause→frozen→resume→completed/PASS） ----------
        $script:Stage = 'main_chain'
        [void](Invoke-Adb @('shell', ("run-as {0} rm -f {1}" -f $Package, $ChainLogRelFile)))
        $chainStart = Invoke-Adb @('shell', 'am', 'start', '-W', '-n', ("{0}/{1}" -f $Package, $Activity), '--es', 'xdP1Url', (Quote-DeviceShellArg $MainUrl), '--es', 'xdP1Target', (Quote-DeviceShellArg $safTargetRef)) -TimeoutMs 15000
        Write-RunLog ("am start main chain exit={0} out={1}" -f $chainStart.ExitCode, (Get-OutputSummary -Text $chainStart.Text -MaxLength 160))
        [System.IO.File]::WriteAllText((Join-Path $OutDir 'am-start-chain.txt'), $chainStart.Text, (New-Object System.Text.UTF8Encoding($false)))
        if (Test-AmStartFailed -Text $chainStart.Text -ExitCode $chainStart.ExitCode) { throw ("am_start_chain_failed: " + (Get-OutputSummary -Text $chainStart.Text -MaxLength 160)) }
        $chainSw = [System.Diagnostics.Stopwatch]::StartNew()
        $chainText = ''
        $chainTerminal = $false
        while ($chainSw.ElapsedMilliseconds -lt $ChainTimeoutMs) {
            $cr = Invoke-DeviceRunAsCat -RelPath $ChainLogRelFile
            if ($cr.ExitCode -eq 0 -and -not [string]::IsNullOrWhiteSpace($cr.Text)) {
                $chainText = ($cr.Text -replace "`r", '')
                if ($chainText -match '(?m)^\d+ (PASS|FAIL) ') { $chainTerminal = $true; break }
            }
            Start-Sleep -Milliseconds 1000
        }
        $chainSw.Stop()
        if (-not [string]::IsNullOrEmpty($chainText)) {
            [System.IO.File]::WriteAllText((Join-Path $OutDir 'p1-chain.log'), $chainText, (New-Object System.Text.UTF8Encoding($false)))
        }
        $chainAssess = Get-P1ChainLogAssessment -Text $chainText -ExpectedSize $MainSize
        Write-RunLog ("MAIN_CHAIN terminal={0} ok={1} reason={2} taskId={3} elapsedMs={4} lines={5}" -f $chainTerminal, $chainAssess.Ok, $chainAssess.Reason, $chainAssess.TaskId, $chainSw.ElapsedMilliseconds, $chainAssess.LineCount)
        $script:SafOps.chainTaskId = $chainAssess.TaskId
        Set-Criterion 'chainPass' ($chainTerminal -and $chainAssess.Ok) $chainAssess.Reason
        if (-not ($chainTerminal -and $chainAssess.Ok)) { throw ("main_chain_failed: " + $chainAssess.Reason) }

        # ---------- ④ H-04 SAF ops 探针（直调 + 引擎路径） ----------
        $script:Stage = 'saf_ops_probe'
        [void](Invoke-Adb @('shell', ("run-as {0} rm -f {1}" -f $Package, $ProbeLogRelFile)))
        $probeStart = Invoke-Adb @('shell', 'am', 'start', '-W', '-n', ("{0}/{1}" -f $Package, $Activity), '--ez', 'xdSafOpsProbe', 'true', '--es', 'xdSafOpsSlowUrl', (Quote-DeviceShellArg $AbortUrl), '--es', 'xdSafOpsDoneName', 'p1-chain.bin') -TimeoutMs 15000
        Write-RunLog ("am start saf-ops-probe exit={0} out={1}" -f $probeStart.ExitCode, (Get-OutputSummary -Text $probeStart.Text -MaxLength 160))
        [System.IO.File]::WriteAllText((Join-Path $OutDir 'am-start-safops-probe.txt'), $probeStart.Text, (New-Object System.Text.UTF8Encoding($false)))
        if (Test-AmStartFailed -Text $probeStart.Text -ExitCode $probeStart.ExitCode) { throw ("am_start_safops_probe_failed: " + (Get-OutputSummary -Text $probeStart.Text -MaxLength 160)) }
        $probeSw = [System.Diagnostics.Stopwatch]::StartNew()
        $probeText = ''
        $probeFinished = $false
        while ($probeSw.ElapsedMilliseconds -lt $ProbeTimeoutMs) {
            $pr = Invoke-DeviceRunAsCat -RelPath $ProbeLogRelFile
            if ($pr.ExitCode -eq 0 -and -not [string]::IsNullOrWhiteSpace($pr.Text)) {
                $probeText = ($pr.Text -replace "`r", '')
                if (Test-ProbeFinishLine -Text $probeText) { $probeFinished = $true; break }
            }
            Start-Sleep -Milliseconds 1000
        }
        $probeSw.Stop()
        if (-not [string]::IsNullOrEmpty($probeText)) {
            [System.IO.File]::WriteAllText((Join-Path $OutDir 'saf-ops-probe.log'), $probeText, (New-Object System.Text.UTF8Encoding($false)))
            $script:SafOps.probeLogCopied = $true
        }
        $probeAssess = Get-SafOpsProbeAssessment -Text $probeText
        $ops = $probeAssess.Ops
        $script:SafOps.probePassed = [int]$probeAssess.Passed
        $script:SafOps.probeFailed = [int]$probeAssess.Failed
        $script:SafOps.probeTotal = [int]$probeAssess.Total
        $script:SafOps.probeAssessment = 'FAIL'
        if ($probeFinished -and $probeAssess.Ok) { $script:SafOps.probeAssessment = 'PASS' }
        Write-RunLog ("SAF_OPS_PROBE finished={0} ok={1} passed={2} failed={3} total={4} elapsedMs={5} reason={6}" -f $probeFinished, $probeAssess.Ok, $probeAssess.Passed, $probeAssess.Failed, $probeAssess.Total, $probeSw.ElapsedMilliseconds, $probeAssess.Reason)
        Set-Criterion 'probeFinish' ($probeFinished -and $probeAssess.Finished -and $probeAssess.Ok) $probeAssess.Reason
        Set-Criterion 'deleteEntryEngineCompleted' ((Test-ProbeOpValues -Ops $ops -Op 'engine_completed_remove' -Key 'item_ok' -Value 'true') -and (Test-ProbeOpValues -Ops $ops -Op 'engine_completed_doc_after' -Key 'exists' -Value 'false'))
        Set-Criterion 'deleteEntryRepeat' (Test-ProbeOpValues -Ops $ops -Op 'engine_completed_remove_repeat' -Key 'code' -Value 'E_NOT_FOUND')
        Set-Criterion 'abortEngineActive' (Test-ProbeOpValues -Ops $ops -Op 'engine_abort_active' -Key 'state' -Value 'downloading')
        Set-Criterion 'abortEngineClose' ((Test-ProbeOpValues -Ops $ops -Op 'engine_abort_remove' -Key 'item_ok' -Value 'true') -and (Test-ProbeOpValues -Ops $ops -Op 'engine_abort_doc_after' -Key 'exists' -Value 'false'))
        Set-Criterion 'abortEngineRepeat' (Test-ProbeOpValues -Ops $ops -Op 'engine_abort_remove_repeat' -Key 'code' -Value 'E_NOT_FOUND')
        Set-Criterion 'directAbortClose' ((Test-ProbeOpValues -Ops $ops -Op 'abort_direct_close' -Key 'code' -Value '0') -and (Test-ProbeOpValues -Ops $ops -Op 'abort_direct_close_repeat' -Key 'code' -Value '0'))
        Set-Criterion 'directAbortDeleted' ((Test-ProbeOpValues -Ops $ops -Op 'abort_direct_exists_before' -Key 'exists' -Value 'true') -and (Test-ProbeOpValues -Ops $ops -Op 'abort_direct_exists_after' -Key 'exists' -Value 'false'))
        Set-Criterion 'errorMinus2' ((Test-ProbeOpValues -Ops $ops -Op 'openWrite_unauth' -Key 'code' -Value '-2') -and (Test-ProbeOpValues -Ops $ops -Op 'deleteEntry_unauth' -Key 'code' -Value '-2'))
        Set-Criterion 'errorMinus4' ((Test-ProbeOpValues -Ops $ops -Op 'openWrite_invalid_rel' -Key 'code' -Value '-4' -MinCount 7) -and (Test-ProbeOpValues -Ops $ops -Op 'deleteEntry_invalid_rel' -Key 'code' -Value '-4' -MinCount 7) -and (Test-ProbeOpValues -Ops $ops -Op 'openWrite_invalid_target' -Key 'code' -Value '-4') -and (Test-ProbeOpValues -Ops $ops -Op 'deleteEntry_invalid_target' -Key 'code' -Value '-4'))
        Set-Criterion 'errorMinus3' ((Test-ProbeOpValues -Ops $ops -Op 'openWrite_unsupported' -Key 'code' -Value '-3') -and (Test-ProbeOpValues -Ops $ops -Op 'deleteEntry_unsupported' -Key 'code' -Value '-3') -and (Test-ProbeOpValues -Ops $ops -Op 'closeFile_unsupported_commit' -Key 'code' -Value '-3') -and (Test-ProbeOpValues -Ops $ops -Op 'closeFile_unsupported_abort' -Key 'code' -Value '-3'))
        Set-Criterion 'idempotencyH2' ((Test-ProbeOpValues -Ops $ops -Op 'closeFile_absent_abort' -Key 'code' -Value '0') -and (Test-ProbeOpValues -Ops $ops -Op 'closeFile_absent_commit' -Key 'code' -Value '-1') -and (Test-ProbeOpValues -Ops $ops -Op 'deleteEntry_absent_tree' -Key 'code' -Value '0') -and (Test-ProbeOpValues -Ops $ops -Op 'abort_direct_close_repeat' -Key 'code' -Value '0') -and (Test-ProbeOpValues -Ops $ops -Op 'deleteEntry_tree_direct_repeat' -Key 'code' -Value '0') -and (Test-ProbeOpValues -Ops $ops -Op 'deleteEntry_memory_direct_repeat' -Key 'code' -Value '0'))
        Set-Criterion 'deleteEntryMemoryPath' ((Test-ProbeOpValues -Ops $ops -Op 'deleteEntry_memory_direct' -Key 'code' -Value '0') -and (Test-ProbeOpValues -Ops $ops -Op 'deleteEntry_memory_direct_exists_after' -Key 'exists' -Value 'false'))
        Set-Criterion 'deleteEntryTreePath' ((Test-ProbeOpValues -Ops $ops -Op 'deleteEntry_tree_direct' -Key 'code' -Value '0') -and (Test-ProbeOpValues -Ops $ops -Op 'deleteEntry_tree_direct_exists_after' -Key 'exists' -Value 'false') -and (Test-ProbeOpValues -Ops $ops -Op 'commit_direct_exists_after_commit' -Key 'exists' -Value 'true'))

        # ---------- ⑤ 物理路径补充核对（ls 不可用记 WARN；列出且存在记 FAIL） ----------
        $script:Stage = 'physical_check'
        $physDir = '/storage/emulated/0/Download/XDownload'
        if (-not [string]::IsNullOrWhiteSpace($script:SafOps.physicalDir)) { $physDir = [string]$script:SafOps.physicalDir }
        $ls = Invoke-Adb @('shell', ("ls -l " + (Quote-RemoteShellPath $physDir)))
        Write-RunLog ("PHYSICAL_LS dir={0} exit={1} out={2}" -f $physDir, $ls.ExitCode, (Get-OutputSummary -Text $ls.Text -MaxLength 200))
        $pa1 = Get-PhysicalAbsenceAssessment -ListText $ls.Text -ListExit $ls.ExitCode -FileName $MainFileName
        $pa2 = Get-PhysicalAbsenceAssessment -ListText $ls.Text -ListExit $ls.ExitCode -FileName $AbortFileName
        $dirKnownAbsent = $true
        $dirAnyPresent = $false
        $dirReasons = @()
        foreach ($df in $DirectProbeFiles) {
            $pd = Get-PhysicalAbsenceAssessment -ListText $ls.Text -ListExit $ls.ExitCode -FileName $df
            if (-not $pd.Known) { $dirKnownAbsent = $false; $dirReasons += ($df + ':' + $pd.Reason) }
            elseif (-not $pd.Absent) { $dirAnyPresent = $true; $dirReasons += ($df + ':present') }
        }
        $script:SafOps.physicalMainAbsent = 'WARN'; $script:SafOps.physicalAbortAbsent = 'WARN'; $script:SafOps.physicalDirectResidueAbsent = 'WARN'
        if ($pa1.Known) { if ($pa1.Absent) { $script:SafOps.physicalMainAbsent = 'PASS' } else { $script:SafOps.physicalMainAbsent = 'FAIL'; Add-Failure ('physicalMainAbsent:' + $pa1.Reason) } } else { Write-RunLog ("PHYSICAL_CHECK warn file={0} reason={1}" -f $MainFileName, $pa1.Reason) }
        if ($pa2.Known) { if ($pa2.Absent) { $script:SafOps.physicalAbortAbsent = 'PASS' } else { $script:SafOps.physicalAbortAbsent = 'FAIL'; Add-Failure ('physicalAbortAbsent:' + $pa2.Reason) } } else { Write-RunLog ("PHYSICAL_CHECK warn file={0} reason={1}" -f $AbortFileName, $pa2.Reason) }
        if ($dirKnownAbsent -and (-not $dirAnyPresent)) { $script:SafOps.physicalDirectResidueAbsent = 'PASS' }
        elseif ($dirAnyPresent) { $script:SafOps.physicalDirectResidueAbsent = 'FAIL'; Add-Failure ('physicalDirectResidueAbsent:' + ($dirReasons -join ',')) }
        else { Write-RunLog ("PHYSICAL_CHECK warn direct_residue reason={0}" -f ($dirReasons -join ',')) }
        Write-RunLog ("PHYSICAL_ABSENCE main={0} abort={1} direct={2}" -f $script:SafOps.physicalMainAbsent, $script:SafOps.physicalAbortAbsent, $script:SafOps.physicalDirectResidueAbsent)
        try { [void](Save-Screenshot (Join-Path $OutDir 'screenshot-01-final.png')) } catch { }

        # ---------- 判定 ----------
        $critNames = @('pickOk', 'flagsOk', 'chainPass', 'probeFinish', 'deleteEntryEngineCompleted', 'deleteEntryRepeat', 'abortEngineActive', 'abortEngineClose', 'abortEngineRepeat', 'directAbortClose', 'directAbortDeleted', 'errorMinus2', 'errorMinus4', 'errorMinus3', 'idempotencyH2', 'deleteEntryMemoryPath', 'deleteEntryTreePath')
        $allPass = $true
        foreach ($cn in $critNames) {
            if ($script:SafOps[$cn] -ne 'PASS') { $allPass = $false; Add-Failure ('not_passed:' + $cn) }
        }
        if ($allPass -and ($script:Failures.Count -eq 0)) {
            $script:SafOps.status = 'PASS'
            $script:Result = 'PASS'; $script:Reason = 'h04_saf_ops_criteria_passed'; $script:ExitCode = 0
        } else {
            $script:SafOps.status = 'FAIL'
            if (@($script:SafOps.failures).Count -eq 0) { $script:SafOps.failures = @('criteria_not_all_pass') }
            $script:Stage = 'summary'
            throw ("criteria_failed: " + ($script:Failures -join ','))
        }
    }
} catch {
    $msg = $_.Exception.Message
    Write-RunLog ("ERROR stage={0} message={1}" -f $script:Stage, $msg)
    if ($script:Started) {
        if ($script:Result -ne 'PASS') {
            $script:Result = 'FAIL'
            $script:ExitCode = 1
            if ([string]::IsNullOrWhiteSpace($script:Reason)) { $script:Reason = ($msg -replace '\s+', '_') }
            if ($script:Stage -ne 'summary') { try { Get-FailureExtras -Tag $script:Stage } catch { } }
        }
    } else {
        $script:Result = 'ABORT'
        $script:ExitCode = 2
        $script:Reason = ($msg -replace '\s+', '_')
    }
    if ($script:Stage -ne 'hostpreflight') { Add-Failure ($msg -replace '\s+', '_') }
} finally {
    if (-not $script:PlanOnly -and -not $HostPreflightOnly -and -not $SelfTest) {
        try {
            $cleanupIssues = @(Invoke-Cleanup)
            if ($cleanupIssues.Count -gt 0) {
                if ($script:Result -eq 'PASS') { $script:Result = 'FAIL'; $script:Reason = 'cleanup_issues'; $script:ExitCode = 1 }
                foreach ($ci in $cleanupIssues) { Add-Failure ("cleanup:" + $ci) }
            }
        } catch { Write-RunLog ("cleanup threw: " + $_.Exception.Message); Add-Failure 'cleanup_exception' }
    } elseif ($script:PlanOnly -or $HostPreflightOnly) {
        $fl = @(Stop-FixtureServer)
        if ($fl.Count -gt 0) { Write-RunLog ($fl -join '; ') }
    }
    if (-not $script:PlanOnly -and -not $HostPreflightOnly -and -not $SelfTest) {
        if (($script:Failures.Count -gt 0) -and ($script:Result -eq 'PASS')) { $script:Result = 'FAIL'; $script:Reason = 'criteria_failed'; $script:ExitCode = 1 }
        if ($script:Result -eq 'PASS') {
            $critNamesF = @('pickOk', 'flagsOk', 'chainPass', 'probeFinish', 'deleteEntryEngineCompleted', 'deleteEntryRepeat', 'abortEngineActive', 'abortEngineClose', 'abortEngineRepeat', 'directAbortClose', 'directAbortDeleted', 'errorMinus2', 'errorMinus4', 'errorMinus3', 'idempotencyH2', 'deleteEntryMemoryPath', 'deleteEntryTreePath')
            foreach ($cn in $critNamesF) {
                if ($script:SafOps[$cn] -ne 'PASS') { $script:Result = 'FAIL'; $script:Reason = 'criteria_not_all_pass'; $script:ExitCode = 1; Add-Failure ('not_passed:' + $cn) }
            }
            if ($script:SafOps.status -ne 'PASS') { $script:SafOps.status = 'FAIL'; $script:Result = 'FAIL'; $script:Reason = 'criteria_not_all_pass'; $script:ExitCode = 1 }
        }
    }
    if (-not $SelfTest) {
        $resultObj = [ordered]@{
            result = $script:Result; reason = $script:Reason; timestamp = (Get-Date).ToString('o')
            serial = $Serial; port = $Port; package = $Package; realPackage = $RealPackage
            outDir = $OutDir; stage = $script:Stage
            apk = $Apk; apkSha256 = $script:Resource['apkSha256']; apkSize = $script:Resource['apkSize']
            scriptSha256 = $script:Resource['scriptSha256']
            safops = $script:SafOps
            failures = @($script:Failures)
            cleanupIssues = @($cleanupIssues)
            resources = $script:Resource
        }
        try {
            [System.IO.File]::WriteAllText($ResultPath, (ConvertTo-Json -InputObject $resultObj -Depth 8), (New-Object System.Text.UTF8Encoding($false)))
        } catch { Write-RunLog ("result.json write failed: " + $_.Exception.Message) }
        Write-RunLog ("RESULT={0} REASON={1} EXIT={2}" -f $script:Result, $script:Reason, $script:ExitCode)
    }
}
exit $script:ExitCode
