#requires -Version 5.1
<#
.SYNOPSIS
  CH-A S-01 no-listen 设备补证脚本（仅当前冻结候选 FFAE2F8D… / cn.xdownload.mobile.dev）。
  以 adb shell 视角读取 main/engine 进程的 /proc/<pid>/net/tcp 与 tcp6，证明与 shell 网络命名空间同一后按 socket uid 统计 LISTEN。

.DESCRIPTION
  本脚本不启动 fixture-server、不调用网络服务、不建立 adb reverse；仅使用 adb 设备命令。
  流程：主机校验（APK size/SHA、脚本接线）→ 设备在线/亮屏/未锁/前台预检 → 真实包只读基线（1.4.17/vc1041700）
  → dev 包不在机预检 → install -r dev → pm clear → pm grant POST_NOTIFICATIONS 并回读 granted=true
  → 普通启动 MainActivity → 等 dev 前台（仅 permissioncontroller 通知弹窗按「允许」处理）
  → 多信号等引擎就绪（:engine 进程 + files/engine + EngineService 记录）→ 记录 ps -A / dumpsys
  → adb shell（非 run-as）读取每个 app PID 的 /proc/<pid>/net/tcp 与 tcp6；readlink /proc/<pid>/ns/net 与 /proc/self/ns/net 记录 inode 并要求相等
  → 解析 state=0A 的 LISTEN 行、记录 uid/地址/端口/inode；PASS 要求全部读取成功、netns 同一、app uid LISTEN=0、engine 进程存在。
  全局 /proc/net/tcp* 仅作完整性对照，不作判据来源。
  收尾（finally，在线时）：force-stop dev → KEYCODE_HOME → pm clear dev → adb uninstall cn.xdownload.mobile.dev
  → 回读 dev 不存在、xdownload 仅真实包；真实包只读核验。离线记录 cleanup_manual_required（不静默放行）。
  -WhatIf：仅主机校验并打印计划，不调用 adb；exit 0。
  -HostPreflightOnly：仅主机校验，不调用 adb、不启 fixture；exit 0。
  -SelfTest：纯函数单测，不调用 adb；exit 0 表示全部通过。

.NOTES
  运行期 run.log 只写不读；证据全部落 OutDir。
  退出码：0 = PASS；1 = FAIL；2 = ABORT（主机/设备预检未过）。
  本脚本不执行整表清理类 reverse 指令；Port 仅为可选参数（本窗不使用 reverse）。
#>
param(
    [string]$Serial = '192.168.200.161:5555',
    [string]$Adb = 'adb',
    [string]$Apk = '',
    [string]$ExpectedSha256 = 'FFAE2F8DD50B8A66CB539F30B79BC819407F57344F74868D65C08484B3EB58AA',
    [int]$ExpectedSize = 69013246,
    [string]$OutDir = '',
    [int]$Port = 0,
    [int]$EngineTimeoutMs = 30000,
    [int]$ForegroundTimeoutMs = 15000,
    [switch]$WhatIf,
    [switch]$HostPreflightOnly,
    [switch]$SelfTest
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 2.0

$DefaultApkFileName = 'XDownload-Mobile-P2-e04ui-legacy-fix-debug.apk'
$DefaultApkSha256 = 'FFAE2F8DD50B8A66CB539F30B79BC819407F57344F74868D65C08484B3EB58AA'
$Package = 'cn.xdownload.mobile.dev'
$RealPackage = 'cn.xdownload.mobile'
$Activity = 'cn.xdownload.mobile.MainActivity'
$PermissionControllerPackage = 'com.android.permissioncontroller'
$PermDumpRemote = '/sdcard/xd-s01-perm.xml'
$TempFilesRemote = @('/sdcard/xd-s01-perm.xml')
$ExpectedRealVersionName = '1.4.17'
$ExpectedRealVersionCode = 1041700

$script:PlanOnly = [bool]$WhatIf
$script:Serial = $Serial
$script:Adb = $Adb
$script:Started = $false
$script:DeviceOpsStarted = $false
$script:DevOwned = $false
$script:ReverseAdded = $false
$script:DeviceOffline = $false
$script:Stage = 'preflight'
$script:Result = 'ABORT'
$script:Reason = ''
$script:ExitCode = 2
$script:Failures = @()
$script:Resource = [ordered]@{}
$script:NoListen = [ordered]@{}
$script:PidViews = @()
$script:Netns = [ordered]@{}
$script:Processes = @()
$script:Services = [ordered]@{}
$script:Permissions = [ordered]@{}
$script:RealBaseline = [ordered]@{}
$script:ShellNet = [ordered]@{}
$script:Optional = [ordered]@{}
$script:CleanupDecision = ''
$script:CleanupManualRequired = $false
$script:DeviceCleanupPending = $false
$script:RunLogHeaderWritten = $false
$script:ProcReadFailures = @()

function Get-ScriptSelfIdentity {
    param([string]$Path)
    $item = Get-Item -LiteralPath $Path
    $sha = (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash.ToUpperInvariant()
    $lines = @(Get-Content -LiteralPath $Path).Count
    $bytes = [int64]$item.Length
    $line = ("SCRIPT_SHA256={0} SCRIPT_BYTES={1} SCRIPT_LINES={2}" -f $sha, $bytes, $lines)
    return [pscustomobject]@{ sha256 = $sha; bytes = $bytes; lines = $lines; runLogLine = $line }
}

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
        scriptPath = $ScriptPath
        scriptBytes = $ScriptBytes
        scriptLines = $ScriptLines
    }
    foreach ($k in @($Base.Keys)) { $summary[$k] = $Base[$k] }
    return $summary
}

$script:SelfIdentity = Get-ScriptSelfIdentity -Path $PSCommandPath
$ScriptSelfSha256 = [string]$script:SelfIdentity.sha256
$ScriptSelfBytes = [int64]$script:SelfIdentity.bytes
$ScriptSelfLines = [int]$script:SelfIdentity.lines

$ScriptDir = $PSScriptRoot
$AndroidDir = Split-Path -Parent $ScriptDir
$MobileDir = Split-Path -Parent $AndroidDir

if ($SelfTest) {
    if ([string]::IsNullOrWhiteSpace($OutDir)) {
        $OutDir = Join-Path ([System.IO.Path]::GetTempPath()) 'xd-cha-s01-nolisten-selftest'
    }
} elseif ([string]::IsNullOrWhiteSpace($OutDir)) {
    $OutDir = Join-Path (Join-Path (Join-Path $MobileDir 'docs') 'p1\evidence') ('cha-s01-nolisten-' + (Get-Date -Format 'yyyyMMdd-HHmmss'))
}
$OutDir = [System.IO.Path]::GetFullPath($OutDir)
if (-not (Test-Path -LiteralPath $OutDir)) { New-Item -ItemType Directory -Path $OutDir -Force | Out-Null }

if ([string]::IsNullOrWhiteSpace($Apk)) {
    $Apk = Join-Path (Join-Path (Join-Path $AndroidDir 'build') 'apk') $DefaultApkFileName
} elseif (-not [System.IO.Path]::IsPathRooted($Apk)) {
    $Apk = Join-Path (Get-Location).Path $Apk
}
$script:Apk = [System.IO.Path]::GetFullPath($Apk)

$RunLog = Join-Path $OutDir 'run.log'
$PreflightPath = Join-Path $OutDir 'preflight.txt'
$CleanupLog = Join-Path $OutDir 'cleanup.log'
$ResultPath = Join-Path $OutDir 'result.json'

function Write-RunLog {
    param([string]$Message)
    # run.log 首行固定为脚本自身 SHA/字节/行数；本脚本运行期只写不读 run.log。
    if (-not $script:RunLogHeaderWritten) {
        $script:RunLogHeaderWritten = $true
        $headerLine = [string]$script:SelfIdentity.runLogLine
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

function Add-Failure {
    param([string]$Code)
    if ([string]::IsNullOrWhiteSpace($Code)) { return }
    if (-not (@($script:Failures) -contains $Code)) { $script:Failures = @(@($script:Failures) + $Code) }
}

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
        if ($restLower -match '(^|\s)(dumpsys|uiautomator|screencap|logcat)(\s|$)') { return 20000 }
        if ($restLower -match '(^|\s)cat(\s|$)') { return 20000 }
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
        StdOutText = [string]$StdOut; StdErrText = [string]$StdErr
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
        $fullArgs = @('-s', [string]$script:Serial) + @($AdbArgs)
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

function Resolve-AdbProbeSerial {
    param([string]$Serial = '')
    if ([string]::IsNullOrWhiteSpace($Serial)) { return [string]$script:Serial }
    return $Serial.Trim()
}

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
    return [pscustomobject]@{ online = [bool]$online; timedOut = [bool]$timedOut; exitCode = $exitCode; text = $text; serial = $effective }
}

function Test-AdbDeviceOnline {
    param([string]$Serial = $script:Serial, [int]$TimeoutMs = 10000)
    $effective = Resolve-AdbProbeSerial -Serial $Serial
    $r = Invoke-Adb -AdbArgs @('devices') -TimeoutMs $TimeoutMs
    return (Get-AdbDeviceOnlineState -ProbeResult $r -Serial $effective)
}

function Get-CleanupDeviceDecision {
    param([bool]$Online)
    if ($Online) { return 'execute' }
    return 'manual_required'
}

function Get-ManualCleanupCommands {
    param([string]$Serial = '', [int]$Port = 0, [string]$PackageName = 'cn.xdownload.mobile.dev', [bool]$ReverseWasUsed = $false)
    $s = $Serial
    if ([string]::IsNullOrWhiteSpace($s)) { $s = '[SERIAL]' } else { $s = $s.Trim() }
    $commands = @()
    if ($ReverseWasUsed -and $Port -gt 0) { $commands += ("adb -s {0} reverse --remove tcp:{1}" -f $s, $Port) }
    $commands += @(
        ("adb -s {0} shell am force-stop {1}" -f $s, $PackageName),
        ("adb -s {0} shell input keyevent KEYCODE_HOME" -f $s),
        ("adb -s {0} shell pm clear {1}" -f $s, $PackageName),
        ("adb -s {0} uninstall {1}" -f $s, $PackageName),
        ("adb -s {0} shell pm list packages {1}" -f $s, $PackageName),
        ("adb -s {0} shell pm list packages" -f $s),
        ("adb -s {0} shell dumpsys package cn.xdownload.mobile" -f $s),
        ("adb -s {0} shell rm -f /sdcard/xd-s01-perm.xml" -f $s)
    )
    return @($commands)
}

function Get-OutputSummary {
    param([string]$Text, [int]$MaxLength = 200)
    if ($null -eq $Text) { return '' }
    $oneLine = (($Text -replace '[\r\n]+', ' ').Trim())
    if ($oneLine.Length -gt $MaxLength) { return ($oneLine.Substring(0, $MaxLength) + '...') }
    return $oneLine
}

function Quote-RemoteShellPath {
    param([string]$Path)
    if ($null -eq $Path) { $Path = '' }
    return ("'" + $Path.Replace("'", "'\''") + "'")
}

function Quote-DeviceShellArg {
    param([string]$Value)
    if ($null -eq $Value) { $Value = '' }
    return ("'" + $Value.Replace("'", "'\''") + "'")
}

function Test-GrantSuccess {
    param([string]$Text, [int]$ExitCode)
    if ($ExitCode -ne 0) { return $false }
    if ($Text -match '(?i)(Unknown package|not installed|No such package|does not exist|Exception|Error:|Failure|Permission Denial|not a changeable permission)') { return $false }
    return $true
}

function Test-NotificationPermissionGranted {
    param([string]$DumpText)
    if ([string]::IsNullOrWhiteSpace($DumpText)) { return $false }
    return [bool]($DumpText -match 'POST_NOTIFICATIONS:\s*granted=true')
}

function Test-AmStartFailed {
    param([string]$Text, [int]$ExitCode)
    if ($ExitCode -ne 0) { return $true }
    return [bool]($Text -match '(?i)(Error:|Error type|Exception|Permission Denial|unable to resolve Intent|does not exist)')
}

function Test-PackagePathPresent {
    param([string]$Text)
    if ([string]::IsNullOrWhiteSpace($Text)) { return $false }
    return [bool]($Text -match '(?m)^\s*package:\S+')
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

function Get-PackageFacts {
    param([string]$Text)
    $versionName = ''
    $versionCode = -1
    $userId = -1
    $granted = $false
    if (-not [string]::IsNullOrWhiteSpace($Text)) {
        $m = [regex]::Match($Text, '(?m)^\s*versionName=(\S+)')
        if ($m.Success) { $versionName = [string]$m.Groups[1].Value }
        $m = [regex]::Match($Text, '(?m)^\s*versionCode=(\d+)')
        if ($m.Success) { [void][int]::TryParse($m.Groups[1].Value, [ref]$versionCode) }
        $m = [regex]::Match($Text, '(?m)^\s*userId=(\d+)')
        if ($m.Success) { [void][int]::TryParse($m.Groups[1].Value, [ref]$userId) }
        $granted = Test-NotificationPermissionGranted -DumpText $Text
    }
    return [pscustomobject]@{ versionName = $versionName; versionCode = $versionCode; userId = $userId; postNotificationsGranted = [bool]$granted }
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
    $win = Invoke-Adb @('shell', 'dumpsys', 'window') -TimeoutMs 20000
    $pkg = Get-FocusPackageFromWindowDump -Text $win.Text
    $source = 'window'
    $raw = $win.Text
    if ($pkg -eq '') {
        $act = Invoke-Adb @('shell', 'dumpsys', 'activity', 'activities') -TimeoutMs 20000
        $pkg = Get-FocusPackageFromActivityDump -Text $act.Text
        if ($pkg -ne '') { $source = 'activity' } else { $source = 'none' }
        $raw = $raw + "`r`n" + $act.Text
    }
    $focusLines = @($raw -split "`n" | Where-Object { $_ -match 'mCurrentFocus|mFocusedApp|topResumedActivity|mResumedActivity' } | ForEach-Object { $_.Trim() })
    $summary = ("foreground_package={0}`r`nsource={1}`r`n{2}`r`n" -f $pkg, $source, ($focusLines -join "`r`n"))
    return [pscustomobject]@{ package = $pkg; source = $source; summary = $summary }
}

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
        parsed = $false; rootPackage = ''; hasDialog = $false; isNotification = $false
        allowFound = $false; allowClickable = $false; allowBoundsValid = $false
        allowBounds = ''; allowCenterX = 0; allowCenterY = 0; dialogText = ''; status = ''
    }
    try {
        if ([string]::IsNullOrWhiteSpace($XmlText)) { $r.status = 'empty_xml'; return $r }
        $doc = New-Object System.Xml.XmlDocument
        $doc.XmlResolver = $null
        $doc.LoadXml($XmlText.Trim())
        $root = $doc.DocumentElement
        if ($null -eq $root -or $root.Name -ne 'hierarchy') { $r.status = 'not_hierarchy'; return $r }
        $rootNode = $root.SelectSingleNode('node')
        if ($null -eq $rootNode) { $r.status = 'no_root_node'; return $r }
        $r.parsed = $true
        $r.rootPackage = [string]$rootNode.GetAttribute('package')
        if ($r.rootPackage -ne $PermissionControllerPackage) { $r.status = 'not_permissioncontroller'; return $r }
        $r.hasDialog = $true
        $nodes = @($doc.SelectNodes('//node'))
        $texts = New-Object System.Collections.ArrayList
        foreach ($n in $nodes) {
            $t = ([string]$n.GetAttribute('text')).Trim()
            if ($t -ne '') { [void]$texts.Add($t) }
            $d = ([string]$n.GetAttribute('content-desc')).Trim()
            if ($d -ne '') { [void]$texts.Add($d) }
        }
        $joined = ($texts -join "`n")
        $r.dialogText = $joined
        $r.isNotification = [bool](($joined -match '发送通知') -or (($joined -match '通知') -and ($joined -match 'XDownload')))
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
        if ($null -eq $allow) { $r.status = 'present_without_allow'; return $r }
        $r.allowFound = $true
        $b = ConvertFrom-UiBounds -Bounds ([string]$allow.GetAttribute('bounds'))
        if ($null -eq $b) { $r.status = 'allow_bounds_invalid'; return $r }
        $r.allowBoundsValid = $true
        $r.allowBounds = $b.Text
        $r.allowCenterX = $b.CenterX
        $r.allowCenterY = $b.CenterY
        $r.allowClickable = [bool]((([string]$allow.GetAttribute('clickable')) -eq 'true') -and (([string]$allow.GetAttribute('enabled')) -ne 'false'))
        if (-not $r.isNotification) { $r.status = 'non_notification'; return $r }
        if (-not $r.allowClickable) { $r.status = 'allow_not_clickable'; return $r }
        $r.status = 'ready'
        return $r
    } catch {
        $r.parsed = $false
        $r.hasDialog = $false
        $r.status = 'parse_error'
        return $r
    }
}

function Get-PermissionDialogDecision {
    param($Analysis, [string]$FocusPackage)
    if ($null -eq $Analysis) { return [pscustomobject]@{ action = 'skip'; status = 'parse_error' } }
    if (-not $Analysis.parsed) {
        $st = [string]$Analysis.status
        if ($st -eq '') { $st = 'parse_error' }
        return [pscustomobject]@{ action = 'skip'; status = $st }
    }
    if (-not $Analysis.hasDialog) { return [pscustomobject]@{ action = 'skip'; status = 'no_permissioncontroller_dialog' } }
    if (-not $Analysis.isNotification) { return [pscustomobject]@{ action = 'skip'; status = 'non_notification' } }
    if (-not $Analysis.allowFound) { return [pscustomobject]@{ action = 'skip'; status = 'present_without_allow' } }
    if (-not $Analysis.allowBoundsValid) { return [pscustomobject]@{ action = 'skip'; status = 'allow_bounds_invalid' } }
    if (-not $Analysis.allowClickable) { return [pscustomobject]@{ action = 'skip'; status = 'allow_not_clickable' } }
    if ([string]::IsNullOrWhiteSpace($FocusPackage) -or ($FocusPackage -ne $PermissionControllerPackage)) {
        return [pscustomobject]@{ action = 'skip'; status = 'foreground_mismatch' }
    }
    return [pscustomobject]@{ action = 'allow'; status = 'ready' }
}

function Get-PermWindowDump {
    $dl = Invoke-Adb @('shell', ("uiautomator dump " + (Quote-RemoteShellPath $PermDumpRemote))) -TimeoutMs 15000
    $ok = ($dl.ExitCode -eq 0 -and $dl.Text -match 'dumped to')
    if (-not $ok) { return [pscustomobject]@{ ok = $false; xml = ''; detail = (Get-OutputSummary -Text $dl.Text -MaxLength 160) } }
    $xml = Invoke-Adb @('shell', ("cat " + (Quote-RemoteShellPath $PermDumpRemote))) -TimeoutMs 15000
    if ($xml.ExitCode -ne 0 -or [string]::IsNullOrWhiteSpace($xml.Text)) {
        return [pscustomobject]@{ ok = $false; xml = ''; detail = ("cat_exit=" + $xml.ExitCode) }
    }
    return [pscustomobject]@{ ok = $true; xml = $xml.Text; detail = '' }
}

function Invoke-PermissionDialogStep {
    param([int]$TimeoutMs = 6000, [int]$PollMs = 400, [int]$MaxAttempts = 2)
    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    $attempts = 0
    $outcome = 'not_found'
    $detail = ''
    $finished = $false
    while (-not $finished -and $sw.ElapsedMilliseconds -lt $TimeoutMs) {
        $dump = Get-PermWindowDump
        if (-not $dump.ok) { Start-Sleep -Milliseconds $PollMs; continue }
        $analysis = Get-PermissionDialogAnalysis -XmlText $dump.xml
        if (-not $analysis.parsed -or -not $analysis.hasDialog) { Start-Sleep -Milliseconds $PollMs; continue }
        while (-not $finished -and $attempts -lt $MaxAttempts) {
            $attempts++
            $suffix = ''
            if ($attempts -gt 1) { $suffix = ("-{0}" -f $attempts) }
            [System.IO.File]::WriteAllText((Join-Path $OutDir ("perm-dialog-before{0}.xml" -f $suffix)), $dump.xml, (New-Object System.Text.UTF8Encoding($false)))
            $fg = Get-ForegroundState
            [System.IO.File]::WriteAllText((Join-Path $OutDir ("perm-foreground-before{0}.txt" -f $suffix)), $fg.summary, (New-Object System.Text.UTF8Encoding($false)))
            $decision = Get-PermissionDialogDecision -Analysis $analysis -FocusPackage $fg.package
            Write-RunLog ("PERMISSION_DIALOG_PROBE attempt={0} root={1} focus={2} decision={3}" -f $attempts, $analysis.rootPackage, $fg.package, $decision.status)
            if ($decision.action -ne 'allow') { $outcome = $decision.status; $detail = ("root={0} focus={1}" -f $analysis.rootPackage, $fg.package); $finished = $true; break }
            if ($fg.package -ne $PermissionControllerPackage) { $outcome = 'foreground_mismatch'; $finished = $true; break }
            $tap = Invoke-Adb @('shell', 'input', 'tap', ("{0}" -f [int]$analysis.allowCenterX), ("{0}" -f [int]$analysis.allowCenterY)) -TimeoutMs 10000
            Write-RunLog ("PERMISSION_DIALOG_TAP attempt={0} x={1} y={2} exit={3}" -f $attempts, $analysis.allowCenterX, $analysis.allowCenterY, $tap.ExitCode)
            if ($tap.ExitCode -ne 0) { $outcome = 'tap_failed'; $finished = $true; break }
            Start-Sleep -Milliseconds 600
            $afterDump = Get-PermWindowDump
            if (-not $afterDump.ok) { $outcome = 'allowed_after_state_unknown'; $finished = $true; break }
            [System.IO.File]::WriteAllText((Join-Path $OutDir ("perm-dialog-after{0}.xml" -f $suffix)), $afterDump.xml, (New-Object System.Text.UTF8Encoding($false)))
            $afterAnalysis = Get-PermissionDialogAnalysis -XmlText $afterDump.xml
            if ($afterAnalysis.parsed -and (-not $afterAnalysis.hasDialog)) { $outcome = 'allowed'; $finished = $true; break }
            if ($afterAnalysis.parsed -and $afterAnalysis.hasDialog) {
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
    return [pscustomobject]@{ outcome = $outcome; attempts = $attempts; elapsedMs = $sw.ElapsedMilliseconds }
}

function Wait-ForAppForeground {
    param([int]$TimeoutMs = 15000)
    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    while ($sw.ElapsedMilliseconds -lt $TimeoutMs) {
        $fg = Get-ForegroundState
        if ($fg.package -eq $Package) { return $true }
        if ($fg.package -eq $PermissionControllerPackage) { [void](Invoke-PermissionDialogStep -TimeoutMs 6000 -PollMs 400 -MaxAttempts 2) }
        Start-Sleep -Milliseconds 400
    }
    return $false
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

function Get-AppProcessesFromPs {
    param([string]$Text)
    $list = @()
    if ([string]::IsNullOrWhiteSpace($Text)) { return @() }
    foreach ($raw in ($Text -split "`r?`n")) {
        $line = $raw.Trim()
        if ($line -eq '') { continue }
        $m = [regex]::Match($line, '^\S+\s+(\d+)\s+(\d+)\s+.*\s(\S+)\s*$')
        if (-not $m.Success) { continue }
        $name = [string]$m.Groups[3].Value
        if (($name -ne $Package) -and (-not $name.StartsWith($Package + ':'))) { continue }
        $role = 'other'
        if ($name -eq $Package) { $role = 'main' }
        elseif ($name -eq ($Package + ':engine')) { $role = 'engine' }
        $list += [pscustomobject]@{ pid = [int]$m.Groups[1].Value; name = $name; role = $role }
    }
    return @($list)
}

function ConvertFrom-ProcNetAddress {
    param([string]$Hex, [string]$Family = 'tcp')
    if ([string]::IsNullOrWhiteSpace($Hex)) { return '' }
    $value = $Hex.Trim().ToUpperInvariant()
    if ($value -notmatch '^[0-9A-F]+$' -or (($value.Length % 8) -ne 0)) { return $Hex }
    $bytes = New-Object System.Collections.Generic.List[byte]
    for ($offset = 0; $offset -lt $value.Length; $offset += 8) {
        $word = $value.Substring($offset, 8)
        $wordBytes = New-Object byte[] 4
        for ($i = 0; $i -lt 4; $i++) {
            $wordBytes[3 - $i] = [Convert]::ToByte($word.Substring($i * 2, 2), 16)
        }
        for ($i = 0; $i -lt 4; $i++) { $bytes.Add($wordBytes[$i]) }
    }
    try {
        $addr = New-Object System.Net.IPAddress -ArgumentList (,$bytes.ToArray())
        if ($Family -eq 'tcp') {
            if ($bytes.Count -ne 4) { return $Hex }
            return $addr.ToString()
        }
        if ($Family -eq 'tcp6') {
            if ($bytes.Count -ne 16) { return $Hex }
            return $addr.ToString()
        }
    } catch { return $Hex }
    return $Hex
}

function ConvertFrom-ProcNetTable {
    param([string]$Text, [string]$Family = 'tcp', [int]$AppUid = 0)
    $rows = @()
    $listenRows = @()
    $appListenRows = @()
    $appUidRows = 0
    $otherUidRows = 0
    $headerSeen = $false
    $lineNo = 0
    $localIdx = 1
    $stateIdx = 3
    $uidIdx = 7
    $inodeIdx = 9
    if (-not [string]::IsNullOrWhiteSpace($Text)) {
        foreach ($raw in ($Text -split "`r?`n")) {
            $lineNo++
            $line = [string]$raw
            if (-not $headerSeen) {
                if ($line -match 'local_address\s+rem(?:ote)?_address\s+st\b') {
                    $hdr = @($line.Trim() -split '\s+')
                    $li = -1; $si = -1; $ui = -1; $ii = -1
                    $hi = 0
                    while ($hi -lt $hdr.Count) {
                        $tok = ([string]$hdr[$hi]).ToLowerInvariant()
                        if ($tok -eq 'local_address') { $li = 1; $hi++ }
                        elseif (($tok -eq 'rem_address') -or ($tok -eq 'remote_address')) { $hi++ }
                        elseif ($tok -eq 'st') { $si = 3; $hi++ }
                        elseif ($tok -eq 'tx_queue') {
                            $hi++
                            if (($hi -lt $hdr.Count) -and (([string]$hdr[$hi]).ToLowerInvariant() -eq 'rx_queue')) { $hi++ }
                        }
                        elseif ($tok -eq 'tr') {
                            $hi++
                            if (($hi -lt $hdr.Count) -and (([string]$hdr[$hi]).ToLowerInvariant() -eq 'tm->when')) { $hi++ }
                        }
                        elseif ($tok -eq 'uid') { $ui = 7; $hi++ }
                        elseif ($tok -eq 'inode') { $ii = 9; $hi++ }
                        else { $hi++ }
                    }
                    if (($li -ge 0) -and ($si -ge 0) -and ($ui -ge 0)) {
                        $headerSeen = $true
                        $localIdx = $li
                        $stateIdx = $si
                        $uidIdx = $ui
                        if ($ii -ge 0) { $inodeIdx = $ii }
                    }
                }
                continue
            }
            $trim = $line.Trim()
            if ($trim -eq '') { continue }
            $parts = @($trim -split '\s+')
            $needCols = [Math]::Max([Math]::Max($localIdx, $stateIdx), $uidIdx) + 1
            if ($parts.Count -lt $needCols) { continue }
            $localField = [string]$parts[$localIdx]
            $state = ([string]$parts[$stateIdx]).ToUpperInvariant()
            $uidText = [string]$parts[$uidIdx]
            $inode = ''
            if ($parts.Count -gt $inodeIdx) { $inode = [string]$parts[$inodeIdx] }
            if ($localField -notmatch '^([0-9A-Fa-f]+):([0-9A-Fa-f]+)$') { continue }
            $localHex = [string]$Matches[1]
            $portHex = [string]$Matches[2]
            if ($state -notmatch '^[0-9A-F]{2}$') { continue }
            $uid = -1
            if (-not [int]::TryParse($uidText, [ref]$uid)) { continue }
            $port = [Convert]::ToInt32($portHex, 16)
            $stateIsListen = ($state -eq '0A')
            if ($AppUid -gt 0) {
                if ($uid -eq $AppUid) { $appUidRows++ } else { $otherUidRows++ }
            }
            $row = [pscustomobject]@{
                lineNumber = $lineNo
                family = $Family
                state = $state
                isListen = [bool]$stateIsListen
                uid = $uid
                localHex = $localHex
                localAddress = (ConvertFrom-ProcNetAddress -Hex $localHex -Family $Family)
                localPort = $port
                inode = $inode
                socketKey = ("{0}|{1}|{2}|{3}|{4}|{5}" -f $Family, $localHex, $port, $uid, $inode, $state)
                rawLine = $trim
            }
            $rows += $row
            if ($stateIsListen) {
                $listenRows += $row
                if (($AppUid -gt 0) -and ($uid -eq $AppUid)) { $appListenRows += $row }
            }
        }
    }
    $totalListen = @($listenRows).Count
    $appListen = @($appListenRows).Count
    $otherListen = $totalListen - $appListen
    return [pscustomobject]@{
        tableOk = [bool]$headerSeen
        family = $Family
        lineCount = $rows.Count
        rows = @($rows)
        listenRows = @($listenRows)
        appListenRows = @($appListenRows)
        listenCount = $totalListen
        appListenCount = $appListen
        otherUidListenCount = $otherListen
        appUidRows = $appUidRows
        otherUidRows = $otherUidRows
        appSocketCount = $appUidRows
        stateColumn = $stateIdx + 1
        uidColumn = $uidIdx + 1
        localColumn = $localIdx + 1
    }
}

function Get-ProcNetReadAssessment {
    param([string]$Text, [string]$Family = 'tcp', [int]$AppUid = 0, [int]$ExitCode = 0, [bool]$TimedOut = $false)
    $table = ConvertFrom-ProcNetTable -Text $Text -Family $Family -AppUid $AppUid
    $ok = $false
    $reason = 'ok'
    if ($TimedOut) { $reason = 'timed_out' }
    elseif ($ExitCode -ne 0) {
        if ($Text -match '(?i)permission denied|operation not permitted') { $reason = 'permission_denied' }
        else { $reason = ('exit_' + $ExitCode) }
    } elseif (-not $table.tableOk) {
        if ($Text -match '(?i)permission denied|operation not permitted') { $reason = 'permission_denied' }
        elseif ($Text -match '(?i)no such file|not found') { $reason = 'not_found' }
        else { $reason = 'invalid_table_output' }
    } else {
        $ok = $true
    }
    return [pscustomobject]@{
        ok = [bool]$ok
        reason = $reason
        table = $table
    }
}

function Get-NoListenAssessment {
    param([object[]]$Reads, [object[]]$MainProcesses, [object[]]$EngineProcesses, [int]$AppUid)
    $failureCodes = @()
    $readFailures = @()
    $readsArr = @($Reads)
    $mainArr = @($MainProcesses)
    $engineArr = @($EngineProcesses)
    if ($AppUid -le 0) { $failureCodes += 'app_uid_unknown' }
    if ($mainArr.Count -eq 0) { $failureCodes += 'main_process_missing' }
    if ($engineArr.Count -eq 0) { $failureCodes += 'engine_process_missing' }
    $totalRows = 0
    $totalOtherUidRows = 0
    foreach ($rd in $readsArr) {
        if ($null -eq $rd) {
            $failureCodes += 'pid_net_read_failed'
            continue
        }
        $totalRows += [int]$rd.rows
        $totalOtherUidRows += [int]$rd.otherUidRows
        if (-not [bool]$rd.ok) {
            if ([string]$rd.reason -eq 'invalid_table_output') { $failureCodes += 'shell_net_parse_failed' }
            else { $failureCodes += 'pid_net_read_failed' }
            $readFailures += [pscustomobject]@{ pid = $rd.pid; role = $rd.role; family = $rd.family; reason = $rd.reason; rawFile = $rd.rawFile }
        } elseif ([int]$rd.rows -lt 1) {
            $failureCodes += 'shell_net_parse_failed'
        }
    }
    $tcpOk = @($readsArr | Where-Object { ($null -ne $_) -and ([string]$_.family -eq 'tcp') -and [bool]$_.ok })
    $tcp6Ok = @($readsArr | Where-Object { ($null -ne $_) -and ([string]$_.family -eq 'tcp6') -and [bool]$_.ok })
    if (($readsArr.Count -eq 0) -or ($tcpOk.Count -eq 0) -or ($tcp6Ok.Count -eq 0)) { $failureCodes += 'pid_net_read_failed' }
    if ($totalOtherUidRows -lt 1) { $failureCodes += 'shell_net_completeness_unverified' }
    $uniqueTcp = @{}
    $uniqueTcp6 = @{}
    $uniqueRows = @()
    foreach ($rd in @($tcpOk + $tcp6Ok)) {
        foreach ($lr in @($rd.listenRows)) {
            $key = [string]$lr.socketKey
            if ($lr.family -eq 'tcp6') {
                if (-not $uniqueTcp6.ContainsKey($key)) { $uniqueTcp6[$key] = $true; $uniqueRows += $lr }
            } else {
                if (-not $uniqueTcp.ContainsKey($key)) { $uniqueTcp[$key] = $true; $uniqueRows += $lr }
            }
        }
    }
    $tcpListen = [int]$uniqueTcp.Count
    $tcp6Listen = [int]$uniqueTcp6.Count
    if (($tcpListen -gt 0) -or ($tcp6Listen -gt 0)) { $failureCodes += 'app_listen_found' }
    $failureCodes = @($failureCodes | Select-Object -Unique)
    $noListenPass = [bool](($failureCodes.Count -eq 0) -and ($readsArr.Count -gt 0) -and ($tcpOk.Count -gt 0) -and ($tcp6Ok.Count -gt 0) -and ($tcpListen -eq 0) -and ($tcp6Listen -eq 0) -and ($AppUid -gt 0) -and ($mainArr.Count -gt 0) -and ($engineArr.Count -gt 0))
    return [pscustomobject]@{
        noListenPass = [bool]$noListenPass
        listenCount = $tcpListen
        tcp6ListenCount = $tcp6Listen
        failureCodes = @($failureCodes)
        readFailures = @($readFailures)
        listenRows = @($uniqueRows)
        totalRows = [int]$totalRows
        otherUidRows = [int]$totalOtherUidRows
    }
}

function ConvertFrom-NetnsReadlinkOutput {
    param([string]$Text)
    if ([string]::IsNullOrWhiteSpace($Text)) { return '' }
    $m = [regex]::Match($Text, 'net:\[(\d+)\]')
    if ($m.Success) { return [string]$m.Groups[1].Value }
    return ''
}

function Get-NetnsProofAssessment {
    param([string]$MainInode, [string]$EngineInode, [string]$ShellInode)
    $m = [string]$MainInode
    $e = [string]$EngineInode
    $s = [string]$ShellInode
    $okMain = [bool]($m -match '^\d+$')
    $okEngine = [bool]($e -match '^\d+$')
    $okShell = [bool]($s -match '^\d+$')
    $mainEqual = [bool]($okMain -and $okShell -and ($m -eq $s))
    $engineEqual = [bool]($okEngine -and $okShell -and ($e -eq $s))
    $pass = [bool]($mainEqual -and $engineEqual)
    $failureCodes = @()
    if (-not $pass) { $failureCodes += 'netns_proof_failed' }
    return [pscustomobject]@{
        pass = [bool]$pass
        equal = [bool]$pass
        mainInode = $m
        engineInode = $e
        shellInode = $s
        mainReadOk = [bool]$okMain
        engineReadOk = [bool]$okEngine
        shellReadOk = [bool]$okShell
        mainEqualShell = [bool]$mainEqual
        engineEqualShell = [bool]$engineEqual
        failureCodes = @($failureCodes)
    }
}

function Get-FinalNoListenDecision {
    param([object]$PidAgg, [object]$NetnsAssessment)
    $codes = @()
    foreach ($c in @($PidAgg.failureCodes)) { $codes += [string]$c }
    $netnsOk = [bool](($null -ne $NetnsAssessment) -and [bool]$NetnsAssessment.pass)
    if (-not $netnsOk) { $codes += 'netns_proof_failed' }
    $codes = @($codes | Select-Object -Unique)
    $pass = [bool]([bool]$PidAgg.noListenPass -and $netnsOk -and ($codes.Count -eq 0))
    $reason = 's01_no_listen_evidence_passed'
    if (-not $pass) {
        foreach ($pref in @('netns_proof_failed', 'pid_net_read_failed', 'shell_net_parse_failed', 'app_listen_found', 'shell_net_completeness_unverified', 'main_process_missing', 'engine_process_missing', 'app_uid_unknown')) {
            if (@($codes) -contains $pref) { $reason = $pref; break }
        }
        if (($reason -eq 's01_no_listen_evidence_passed') -and ($codes.Count -gt 0)) { $reason = [string]$codes[0] }
        if ($reason -eq 's01_no_listen_evidence_passed') { $reason = 'no_listen_criteria_failed' }
    }
    return [pscustomobject]@{
        noListenPass = [bool]$pass
        source = 'shell_pid_net'
        failureCodes = @($codes)
        failureReason = $reason
        pidNoListenPass = [bool]$PidAgg.noListenPass
        netnsPass = [bool]$netnsOk
        listenCount = [int]$PidAgg.listenCount
        tcp6ListenCount = [int]$PidAgg.tcp6ListenCount
        listenRows = @($PidAgg.listenRows)
        readFailures = @($PidAgg.readFailures)
    }
}

function Get-EngineServiceAssessment {
    param([string]$Text)
    $present = $false
    $created = $false
    $foreground = $false
    $component = ''
    $processName = ''
    $matchedLine = ''
    if (-not [string]::IsNullOrWhiteSpace($Text)) {
        $lines = @($Text -split "`r?`n")
        for ($i = 0; $i -lt $lines.Count; $i++) {
            $line = [string]$lines[$i]
            if (($line -match 'EngineService') -and ($line -match 'cn\.xdownload\.mobile\.dev/')) {
                $present = $true
                $matchedLine = $line.Trim()
                $m = [regex]::Match($line, 'cn\.xdownload\.mobile\.dev/[^\s}]*EngineService')
                if ($m.Success) { $component = $m.Value }
                $segment = @($lines[$i..([Math]::Min($i + 24, $lines.Count - 1))])
                $segText = ($segment -join "`n")
                $m = [regex]::Match($segText, 'processName=([^\s]+)')
                if ($m.Success) { $processName = $m.Groups[1].Value }
                else {
                    $m = [regex]::Match($segText, 'app=ProcessRecord\{[^\r\n]*?\s(\d+):([^\s/]+)')
                    if ($m.Success) { $processName = $m.Groups[2].Value }
                }
                $created = [bool](($segText -match 'app=ProcessRecord') -or ($segText -match 'isCreated=true') -or ($segText -match 'createTime=(?!-)'))
                $foreground = [bool]($segText -match '\bisForeground=true\b')
                break
            }
        }
    }
    return [pscustomobject]@{
        present = [bool]$present
        created = [bool]$created
        foreground = [bool]$foreground
        component = $component
        processName = $processName
        matchedLine = $matchedLine
    }
}

function Get-EngineReadyDecision {
    param(
        [bool]$EnginePidPresent, [bool]$EngineDirPresent, [bool]$ServicePresent,
        [int]$ElapsedMs, [int]$TimeoutMs, [int]$IntervalMs = 600
    )
    $missing = @()
    if (-not $EnginePidPresent) { $missing += 'engine_process_missing' }
    if (-not $EngineDirPresent) { $missing += 'engine_dir_missing' }
    if (-not $ServicePresent) { $missing += 'engine_service_missing' }
    if ($missing.Count -eq 0) { return [pscustomobject]@{ state = 'ready'; reason = ''; waitMs = 0; missingSignals = @() } }
    if ($ElapsedMs -ge $TimeoutMs) {
        return [pscustomobject]@{ state = 'timeout'; reason = ($missing -join ','); waitMs = 0; missingSignals = @($missing) }
    }
    $remaining = $TimeoutMs - $ElapsedMs
    $waitMs = [int][Math]::Min($IntervalMs, $remaining)
    if ($waitMs -lt 0) { $waitMs = 0 }
    return [pscustomobject]@{ state = 'wait'; reason = ($missing -join ','); waitMs = $waitMs; missingSignals = @($missing) }
}

function Wait-EngineReady {
    param([int]$TimeoutMs = 30000, [int]$IntervalMs = 600)
    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    $lastServiceCheckMs = -100000
    $lastFgCheckMs = -100000
    $lastLogMs = -100000
    $serviceText = ''
    $psText = ''
    $processes = @()
    $engineDir = $false
    $serviceAssessment = Get-EngineServiceAssessment -Text ''
    $decision = $null
    while ($true) {
        $ps = Invoke-Adb @('shell', 'ps', '-A') -TimeoutMs 15000
        $psText = $ps.Text
        $processes = @(Get-AppProcessesFromPs -Text $ps.Text)
        $mainNow = @($processes | Where-Object { $_.role -eq 'main' })
        $engineNow = @($processes | Where-Object { $_.role -eq 'engine' })
        $ed = Invoke-Adb @('shell', ("run-as {0} ls -d files/engine" -f $Package)) -TimeoutMs 10000
        $engineDir = [bool](($ed.ExitCode -eq 0) -and ($ed.Text -match '(?m)(^|/)files/engine\s*$'))
        $elapsed = [int]$sw.ElapsedMilliseconds
        if (($elapsed - $lastServiceCheckMs) -ge 1500) {
            $svc = Invoke-Adb @('shell', 'dumpsys', 'activity', 'services') -TimeoutMs 20000
            $serviceText = $svc.Text
            $serviceAssessment = Get-EngineServiceAssessment -Text $serviceText
            $lastServiceCheckMs = $elapsed
        }
        if (($elapsed - $lastFgCheckMs) -ge 2000) {
            try {
                $fg = Get-ForegroundState
                if ($fg.package -eq $PermissionControllerPackage) { [void](Invoke-PermissionDialogStep -TimeoutMs 5000 -PollMs 400 -MaxAttempts 2) }
            } catch { }
            $lastFgCheckMs = $elapsed
        }
        $elapsed = [int]$sw.ElapsedMilliseconds
        $decision = Get-EngineReadyDecision -EnginePidPresent ($engineNow.Count -gt 0) -EngineDirPresent $engineDir -ServicePresent ([bool]$serviceAssessment.present) -ElapsedMs $elapsed -TimeoutMs $TimeoutMs -IntervalMs $IntervalMs
        if (($elapsed - $lastLogMs) -ge 2000) {
            Write-RunLog ("ENGINE_WAIT elapsedMs={0} mainPids={1} enginePids={2} engineDir={3} servicePresent={4} serviceCreated={5} serviceForeground={6} missing={7}" -f $elapsed, $mainNow.Count, $engineNow.Count, $engineDir, [bool]$serviceAssessment.present, [bool]$serviceAssessment.created, [bool]$serviceAssessment.foreground, $decision.reason)
            $lastLogMs = $elapsed
        }
        if ($decision.state -ne 'wait') { break }
        Start-Sleep -Milliseconds ([Math]::Max(1, [int]$decision.waitMs))
    }
    $sw.Stop()
    if (-not [string]::IsNullOrEmpty($psText)) { [System.IO.File]::WriteAllText((Join-Path $OutDir 'ps-A-engine-wait.txt'), $psText, (New-Object System.Text.UTF8Encoding($false))) }
    if (-not [string]::IsNullOrEmpty($serviceText)) { [System.IO.File]::WriteAllText((Join-Path $OutDir 'dumpsys-activity-services-engine-wait.txt'), $serviceText, (New-Object System.Text.UTF8Encoding($false))) }
    $summaryLines = @(
        ("state={0}" -f $decision.state),
        ("reason={0}" -f $decision.reason),
        ("elapsedMs={0}" -f $sw.ElapsedMilliseconds),
        ("engineDir={0}" -f $engineDir),
        ("servicePresent={0}" -f [bool]$serviceAssessment.present),
        ("serviceCreated={0}" -f [bool]$serviceAssessment.created),
        ("serviceForeground={0}" -f [bool]$serviceAssessment.foreground),
        ("processes={0}" -f (@($processes | ForEach-Object { ("{0}:{1}:{2}" -f $_.role, $_.name, $_.pid) }) -join ';'))
    )
    [System.IO.File]::WriteAllText((Join-Path $OutDir 'engine-ready.txt'), (($summaryLines -join "`r`n") + "`r`n"), (New-Object System.Text.UTF8Encoding($false)))
    Write-RunLog ("ENGINE_READY state={0} reason={1} elapsedMs={2} engineDir={3} servicePresent={4} serviceCreated={5} serviceForeground={6}" -f $decision.state, $decision.reason, $sw.ElapsedMilliseconds, $engineDir, [bool]$serviceAssessment.present, [bool]$serviceAssessment.created, [bool]$serviceAssessment.foreground)
    return [pscustomobject]@{
        state = $decision.state; reason = $decision.reason; elapsedMs = [int]$sw.ElapsedMilliseconds
        processes = @($processes); service = $serviceAssessment; engineDir = [bool]$engineDir
        psText = $psText; serviceText = $serviceText
    }
}

function Get-AppUidFromRunAs {
    $r = Invoke-Adb @('shell', ("run-as {0} id -u" -f $Package)) -TimeoutMs 10000
    [System.IO.File]::WriteAllText((Join-Path $OutDir 'app-uid.txt'), $r.Text, (New-Object System.Text.UTF8Encoding($false)))
    if ($r.ExitCode -eq 0) {
        $m = [regex]::Match($r.Text, '(?m)^\s*(\d+)\s*$')
        if ($m.Success) {
            $uid = 0
            if ([int]::TryParse($m.Groups[1].Value, [ref]$uid)) { return $uid }
        }
    }
    return -1
}

function Save-RawEvidence {
    param([string]$Name, [string]$Text)
    if ($null -eq $Text) { $Text = '' }
    [System.IO.File]::WriteAllText((Join-Path $OutDir $Name), $Text, (New-Object System.Text.UTF8Encoding($false)))
}

function Invoke-PidNetRead {
    param([int]$PidValue, [string]$Role, [string]$Name, [string]$Family, [int]$AppUid)
    $fileName = 'tcp'
    if ($Family -eq 'tcp6') { $fileName = 'tcp6' }
    $baseName = ("shell-pid-{0}-{1}-{2}" -f $Role, $PidValue, $Family)
    $cmd = ("cat /proc/{0}/net/{1}" -f $PidValue, $fileName)
    $r = Invoke-Adb @('shell', $cmd) -TimeoutMs 15000
    $stdoutText = [string]$r.StdOutText
    $stderrText = [string]$r.StdErrText
    Save-RawEvidence -Name ($baseName + '.txt') -Text $stdoutText
    Save-RawEvidence -Name ($baseName + '.stderr.txt') -Text $stderrText
    $assess = Get-ProcNetReadAssessment -Text ([string]$r.Text) -Family $Family -AppUid $AppUid -ExitCode $r.ExitCode -TimedOut ([bool]$r.TimedOut)
    $table = $assess.table
    $read = [pscustomobject]@{
        pid = [int]$PidValue
        role = $Role
        name = $Name
        family = $Family
        ok = [bool]$assess.ok
        reason = [string]$assess.reason
        source = 'shell_pid_net'
        exitCode = [int]$r.ExitCode
        timedOut = [bool]$r.TimedOut
        command = ("adb -s {0} shell {1}" -f $Serial, $cmd)
        rawFile = ($baseName + '.txt')
        stderrFile = ($baseName + '.stderr.txt')
        stderr = $stderrText
        stderrSummary = (Get-OutputSummary -Text $stderrText -MaxLength 200)
        rows = [int]$table.lineCount
        listenCount = [int]$table.appListenCount
        totalListenCount = [int]$table.listenCount
        otherUidListenCount = [int]$table.otherUidListenCount
        otherUidRows = [int]$table.otherUidRows
        appUidRows = [int]$table.appUidRows
        appSocketCount = [int]$table.appSocketCount
        listenRows = @($table.appListenRows)
    }
    Write-RunLog ("PID_NET_READ role={0} pid={1} family={2} ok={3} source=shell_pid_net reason={4} exit={5} rows={6} appListen={7} totalListen={8} otherUidListen={9}" -f $Role, $PidValue, $Family, $read.ok, $read.reason, $read.exitCode, $read.rows, $read.listenCount, $read.totalListenCount, $read.otherUidListenCount)
    return $read
}

function Invoke-NetnsRead {
    param([string]$Role, [int]$PidValue, [string]$ProcPath)
    $readlinkCmd = ("readlink {0}" -f $ProcPath)
    $r = Invoke-Adb @('shell', $readlinkCmd) -TimeoutMs 10000
    $stdoutText = [string]$r.StdOutText
    $stderrText = [string]$r.StdErrText
    $inode = ConvertFrom-NetnsReadlinkOutput -Text $stdoutText
    $method = 'readlink'
    $exitCode = [int]$r.ExitCode
    $rawText = $stdoutText
    if (($inode -eq '') -or ($r.ExitCode -ne 0)) {
        $lsCmd = ("ls -l {0}" -f $ProcPath)
        $r2 = Invoke-Adb @('shell', $lsCmd) -TimeoutMs 10000
        $inode2 = ConvertFrom-NetnsReadlinkOutput -Text ([string]$r2.Text)
        $rawText = ($rawText + "`n--- ls -l ---`n" + [string]$r2.Text)
        if ($inode2 -ne '') {
            $inode = $inode2
            $method = 'ls_l'
            $exitCode = [int]$r2.ExitCode
            $stderrText = [string]$r2.StdErrText
        } else {
            $stderrText = ($stderrText + "`n" + [string]$r2.StdErrText).Trim()
        }
    }
    $rawName = ("netns-{0}.txt" -f $Role)
    Save-RawEvidence -Name $rawName -Text $rawText
    $ok = [bool]($inode -match '^\d+$')
    Write-RunLog ("NETNS_READ role={0} pid={1} path={2} ok={3} method={4} inode={5}" -f $Role, $PidValue, $ProcPath, $ok, $method, $inode)
    return [pscustomobject]@{
        role = $Role
        pid = [int]$PidValue
        path = $ProcPath
        inode = $inode
        ok = [bool]$ok
        method = $method
        exitCode = $exitCode
        timedOut = [bool]$r.TimedOut
        stderr = $stderrText
        rawFile = $rawName
    }
}

function Invoke-ShellNetReference {
    param([int]$AppUid)
    $result = [ordered]@{
        source = 'shell_net_view_reference'
        note = 'reference_only_not_gate'
        tcpOk = $false
        tcp6Ok = $false
        readOk = $false
        listenCount = 0
        tcp6ListenCount = 0
        tcpRows = 0
        tcp6Rows = 0
        appUidRows = 0
        otherUidRows = 0
        otherUidListenCount = 0
        tcpReason = ''
        tcp6Reason = ''
    }
    foreach ($family in @('tcp', 'tcp6')) {
        $cmd = ("cat /proc/net/{0}" -f $family)
        $r = Invoke-Adb @('shell', $cmd) -TimeoutMs 15000
        Save-RawEvidence -Name ("shell-proc-net-{0}.txt" -f $family) -Text ([string]$r.StdOutText)
        Save-RawEvidence -Name ("shell-proc-net-{0}.stderr.txt" -f $family) -Text ([string]$r.StdErrText)
        $assess = Get-ProcNetReadAssessment -Text ([string]$r.Text) -Family $family -AppUid $AppUid -ExitCode $r.ExitCode -TimedOut ([bool]$r.TimedOut)
        if ($family -eq 'tcp') {
            $result.tcpOk = [bool]$assess.ok
            $result.listenCount = [int]$assess.table.appListenCount
            $result.tcpRows = [int]$assess.table.lineCount
            $result.tcpReason = [string]$assess.reason
        } else {
            $result.tcp6Ok = [bool]$assess.ok
            $result.tcp6ListenCount = [int]$assess.table.appListenCount
            $result.tcp6Rows = [int]$assess.table.lineCount
            $result.tcp6Reason = [string]$assess.reason
        }
        $result.appUidRows = [int]$result.appUidRows + [int]$assess.table.appUidRows
        $result.otherUidRows = [int]$result.otherUidRows + [int]$assess.table.otherUidRows
        $result.otherUidListenCount = [int]$result.otherUidListenCount + [int]$assess.table.otherUidListenCount
    }
    $result.readOk = [bool]([bool]$result.tcpOk -and [bool]$result.tcp6Ok)
    return $result
}

function Invoke-OptionalNetworkEvidence {
    param([object[]]$Processes)
    $opt = [ordered]@{ netstatSaved = $false; ssSaved = $false; fdSaved = @(); unixSaved = @(); notes = @() }
    try {
        $ns = Invoke-Adb @('shell', 'dumpsys', 'netstat') -TimeoutMs 20000
        Save-RawEvidence -Name 'optional-dumpsys-netstat.txt' -Text ([string]$ns.Text)
        $opt.netstatSaved = $true
    } catch { $opt.notes += ('dumpsys_netstat_error:' + $_.Exception.Message) }
    try {
        $ss = Invoke-Adb @('shell', "sh -c 'ss -ltn 2>&1 || true'") -TimeoutMs 15000
        Save-RawEvidence -Name 'optional-ss-ltn.txt' -Text ([string]$ss.Text)
        $opt.ssSaved = $true
    } catch { $opt.notes += ('ss_error:' + $_.Exception.Message) }
    foreach ($p in @($Processes)) {
        if ($null -eq $p) { continue }
        try {
            $fd = Invoke-Adb @('shell', ("run-as {0} sh -c 'ls -l /proc/{1}/fd 2>&1 || true'" -f $Package, $p.pid)) -TimeoutMs 15000
            Save-RawEvidence -Name ("optional-fd-{0}-{1}.txt" -f $p.role, $p.pid) -Text ([string]$fd.Text)
            $opt.fdSaved += ("{0}:{1}" -f $p.role, $p.pid)
        } catch { $opt.notes += ("fd_error:{0}:{1}" -f $p.pid, $_.Exception.Message) }
        try {
            $ux = Invoke-Adb @('shell', ("run-as {0} sh -c 'cat /proc/{1}/net/unix 2>&1 || true'" -f $Package, $p.pid)) -TimeoutMs 15000
            Save-RawEvidence -Name ("optional-unix-{0}-{1}.txt" -f $p.role, $p.pid) -Text ([string]$ux.Text)
            $opt.unixSaved += ("{0}:{1}" -f $p.role, $p.pid)
        } catch { $opt.notes += ("unix_error:{0}:{1}" -f $p.pid, $_.Exception.Message) }
    }
    return $opt
}

function Invoke-NoListenEvidence {
    $noListen = [ordered]@{
        status = 'RUNNING'
        appUid = 0
        noListenPass = $false
        source = 'shell_pid_net'
        listenCount = 0
        tcp6ListenCount = 0
        main = @()
        engine = @()
        all = @()
        tcpReads = @()
        reads = @()
        failureCodes = @()
        readFailures = @()
        listenRows = @()
        reason = ''
        pidViews = @()
    }
    $script:PidViews = @()
    $script:Netns = [ordered]@{}
    $script:Stage = 'evidence'
    $ps = Invoke-Adb @('shell', 'ps', '-A') -TimeoutMs 15000
    Save-RawEvidence -Name 'ps-A.txt' -Text ([string]$ps.Text)
    $processes = @()
    if ($ps.ExitCode -eq 0 -and -not $ps.TimedOut) {
        $processes = @(Get-AppProcessesFromPs -Text ([string]$ps.Text))
    } else {
        Add-Failure 'process_list_failed'
        Write-RunLog ("PROCESS_LIST_FAILED exit={0} timedOut={1}" -f $ps.ExitCode, [bool]$ps.TimedOut)
    }
    $mainProcesses = @($processes | Where-Object { $_.role -eq 'main' })
    $engineProcesses = @($processes | Where-Object { $_.role -eq 'engine' })
    $script:Processes = @($processes)

    $pkgDump = Invoke-Adb @('shell', 'dumpsys', 'package', $Package) -TimeoutMs 30000
    Save-RawEvidence -Name 'dumpsys-package-dev.txt' -Text ([string]$pkgDump.Text)
    $pkgFacts = Get-PackageFacts -Text ([string]$pkgDump.Text)
    $script:Permissions = [ordered]@{
        versionName = $pkgFacts.versionName
        versionCode = $pkgFacts.versionCode
        userId = $pkgFacts.userId
        postNotificationsGranted = [bool]$pkgFacts.postNotificationsGranted
    }

    $appUid = Get-AppUidFromRunAs
    if ($appUid -le 0) { $appUid = [int]$pkgFacts.userId }
    if ($appUid -le 0) { Add-Failure 'app_uid_unknown' }
    $noListen.appUid = $appUid

    $reads = @()
    $grouped = @()
    $pidViews = @()
    foreach ($p in @($processes)) {
        if ($null -eq $p) { continue }
        $rTcp = Invoke-PidNetRead -PidValue ([int]$p.pid) -Role ([string]$p.role) -Name ([string]$p.name) -Family 'tcp' -AppUid $appUid
        $rTcp6 = Invoke-PidNetRead -PidValue ([int]$p.pid) -Role ([string]$p.role) -Name ([string]$p.name) -Family 'tcp6' -AppUid $appUid
        $reads += $rTcp
        $reads += $rTcp6
        $bothOk = [bool]($rTcp.ok -and $rTcp6.ok)
        $grouped += [pscustomobject]@{
            pid = [int]$p.pid
            role = [string]$p.role
            name = [string]$p.name
            ok = $bothOk
            source = 'shell_pid_net'
            listenCount = [int]$rTcp.listenCount
            tcp6ListenCount = [int]$rTcp6.listenCount
            noListenPass = [bool]($bothOk -and ([int]$rTcp.listenCount -eq 0) -and ([int]$rTcp6.listenCount -eq 0))
            tcpRead = $rTcp
            tcp6Read = $rTcp6
        }
        $stderrJoined = (@([string]$rTcp.stderrSummary, [string]$rTcp6.stderrSummary) | Where-Object { $_ -ne '' }) -join ' | '
        $pidViews += [ordered]@{
            pid = [int]$p.pid
            role = [string]$p.role
            name = [string]$p.name
            appUid = [int]$appUid
            ok = $bothOk
            source = 'shell_pid_net'
            listenCount = [int]$rTcp.listenCount
            tcp6ListenCount = [int]$rTcp6.listenCount
            appListenCount = ([int]$rTcp.listenCount + [int]$rTcp6.listenCount)
            rows = [int]$rTcp.rows
            tcp6Rows = [int]$rTcp6.rows
            otherUidRows = ([int]$rTcp.otherUidRows + [int]$rTcp6.otherUidRows)
            otherUidListenCount = ([int]$rTcp.otherUidListenCount + [int]$rTcp6.otherUidListenCount)
            stderr = $stderrJoined
            tcp = $rTcp
            tcp6 = $rTcp6
        }
    }

    $mainPid = 0
    if ($mainProcesses.Count -gt 0) { $mainPid = [int]$mainProcesses[0].pid }
    $enginePid = 0
    if ($engineProcesses.Count -gt 0) { $enginePid = [int]$engineProcesses[0].pid }
    $shellNs = Invoke-NetnsRead -Role 'shell' -PidValue 0 -ProcPath '/proc/self/ns/net'
    $mainNs = $null
    $engineNs = $null
    if ($mainPid -gt 0) { $mainNs = Invoke-NetnsRead -Role 'main' -PidValue $mainPid -ProcPath ("/proc/{0}/ns/net" -f $mainPid) }
    if ($enginePid -gt 0) { $engineNs = Invoke-NetnsRead -Role 'engine' -PidValue $enginePid -ProcPath ("/proc/{0}/ns/net" -f $enginePid) }
    $mainInode = ''
    if ($null -ne $mainNs) { $mainInode = [string]$mainNs.inode }
    $engineInode = ''
    if ($null -ne $engineNs) { $engineInode = [string]$engineNs.inode }
    $shellInode = [string]$shellNs.inode
    $netnsAssess = Get-NetnsProofAssessment -MainInode $mainInode -EngineInode $engineInode -ShellInode $shellInode
    $mainNsOut = [ordered]@{ pid = $mainPid; path = ("/proc/{0}/ns/net" -f $mainPid); inode = $mainInode; ok = $false; method = 'not_run'; exitCode = -1; stderr = ''; rawFile = '' }
    if ($null -ne $mainNs) { $mainNsOut.ok = [bool]$mainNs.ok; $mainNsOut.method = [string]$mainNs.method; $mainNsOut.exitCode = [int]$mainNs.exitCode; $mainNsOut.stderr = [string]$mainNs.stderr; $mainNsOut.rawFile = [string]$mainNs.rawFile }
    $engineNsOut = [ordered]@{ pid = $enginePid; path = ("/proc/{0}/ns/net" -f $enginePid); inode = $engineInode; ok = $false; method = 'not_run'; exitCode = -1; stderr = ''; rawFile = '' }
    if ($null -ne $engineNs) { $engineNsOut.ok = [bool]$engineNs.ok; $engineNsOut.method = [string]$engineNs.method; $engineNsOut.exitCode = [int]$engineNs.exitCode; $engineNsOut.stderr = [string]$engineNs.stderr; $engineNsOut.rawFile = [string]$engineNs.rawFile }
    $shellNsOut = [ordered]@{ pid = 0; path = '/proc/self/ns/net'; inode = $shellInode; ok = [bool]$shellNs.ok; method = [string]$shellNs.method; exitCode = [int]$shellNs.exitCode; stderr = [string]$shellNs.stderr; rawFile = [string]$shellNs.rawFile }
    $script:Netns = [ordered]@{
        source = 'shell_readlink_ns_net'
        pass = [bool]$netnsAssess.pass
        equal = [bool]$netnsAssess.equal
        mainInode = $mainInode
        engineInode = $engineInode
        shellInode = $shellInode
        mainEqualShell = [bool]$netnsAssess.mainEqualShell
        engineEqualShell = [bool]$netnsAssess.engineEqualShell
        main = $mainNsOut
        engine = $engineNsOut
        shell = $shellNsOut
        failureCodes = @($netnsAssess.failureCodes)
    }

    $aggregate = Get-NoListenAssessment -Reads @($reads) -MainProcesses @($mainProcesses) -EngineProcesses @($engineProcesses) -AppUid $appUid
    $final = Get-FinalNoListenDecision -PidAgg $aggregate -NetnsAssessment $netnsAssess
    foreach ($fc in @($final.failureCodes)) { Add-Failure ([string]$fc) }
    $noListen.listenCount = [int]$final.listenCount
    $noListen.tcp6ListenCount = [int]$final.tcp6ListenCount
    $noListen.noListenPass = [bool]$final.noListenPass
    $noListen.reason = [string]$final.failureReason
    $noListen.source = [string]$final.source
    $noListen.pidNoListenPass = [bool]$aggregate.noListenPass
    $noListen.pidFailureCodes = @($aggregate.failureCodes)
    $noListen.netnsPass = [bool]$netnsAssess.pass
    $noListen.main = @($mainProcesses)
    $noListen.engine = @($engineProcesses)
    $noListen.all = @($processes)
    $noListen.tcpReads = @($grouped)
    $noListen.reads = @($reads)
    $noListen.failureCodes = @($final.failureCodes)
    $noListen.readFailures = @($aggregate.readFailures)
    $noListen.listenRows = @($final.listenRows)
    $noListen.pidViews = @($pidViews)
    if (-not $final.noListenPass) { $noListen.status = 'FAIL' } else { $noListen.status = 'PASS' }
    $script:PidViews = @($pidViews)

    $svc = Invoke-Adb @('shell', 'dumpsys', 'activity', 'services') -TimeoutMs 20000
    Save-RawEvidence -Name 'dumpsys-activity-services.txt' -Text ([string]$svc.Text)
    $svcAssess = Get-EngineServiceAssessment -Text ([string]$svc.Text)
    $script:Services = [ordered]@{
        present = [bool]$svcAssess.present
        created = [bool]$svcAssess.created
        foreground = [bool]$svcAssess.foreground
        component = $svcAssess.component
        processName = $svcAssess.processName
        matchedLine = $svcAssess.matchedLine
        rawFile = 'dumpsys-activity-services.txt'
    }
    if (-not $svcAssess.present) { Add-Failure 'engine_service_record_missing' }

    $script:ShellNet = Invoke-ShellNetReference -AppUid $appUid
    $script:Optional = Invoke-OptionalNetworkEvidence -Processes @($processes)

    $script:NoListen = $noListen
    Write-RunLog ("NO_LISTEN_EVIDENCE appUid={0} processes={1} main={2} engine={3} reads={4} tcpListen={5} tcp6Listen={6} pass={7} source={8} netnsPass={9} failures={10}" -f $appUid, @($processes).Count, @($mainProcesses).Count, @($engineProcesses).Count, @($reads).Count, $noListen.listenCount, $noListen.tcp6ListenCount, $noListen.noListenPass, $noListen.source, $noListen.netnsPass, (@($final.failureCodes) -join ','))
    return $script:NoListen
}

function Get-FailureExtras {
    param([string]$Tag)
    $dev = Test-AdbDeviceOnline -Serial $Serial
    if (-not $dev.online) {
        $script:DeviceOffline = $true
        Write-RunLog ("DEVICE_OFFLINE tag={0} stage=failure_evidence serial={1} devices={2}" -f $Tag, $Serial, (($dev.text -replace '\s+', ' ').Trim()))
        return
    }
    try {
        $ps = Invoke-Adb @('shell', 'ps', '-A') -TimeoutMs 15000
        Save-RawEvidence -Name ("ps-A-{0}.txt" -f $Tag) -Text ([string]$ps.Text)
        $procs = @(Get-AppProcessesFromPs -Text ([string]$ps.Text))
        foreach ($p in $procs) {
            foreach ($family in @('tcp', 'tcp6')) {
                $fn = 'tcp'
                if ($family -eq 'tcp6') { $fn = 'tcp6' }
                try {
                    $rr = Invoke-Adb @('shell', ("cat /proc/{0}/net/{1}" -f $p.pid, $fn)) -TimeoutMs 15000
                    Save-RawEvidence -Name ("fail-proc-{0}-{1}-{2}.txt" -f $p.role, $p.pid, $family) -Text ([string]$rr.Text)
                } catch { }
            }
        }
    } catch { Write-RunLog ("failure ps/proc threw: " + $_.Exception.Message) }
    try {
        $svc = Invoke-Adb @('shell', 'dumpsys', 'activity', 'services') -TimeoutMs 20000
        Save-RawEvidence -Name ("dumpsys-activity-services-{0}.txt" -f $Tag) -Text ([string]$svc.Text)
    } catch { }
    try {
        $pkg = Invoke-Adb @('shell', 'dumpsys', 'package', $Package) -TimeoutMs 30000
        Save-RawEvidence -Name ("dumpsys-package-dev-{0}.txt" -f $Tag) -Text ([string]$pkg.Text)
    } catch { }
    try {
        $lc = Invoke-Adb @('logcat', '-d', '-t', '1200') -TimeoutMs 15000
        Save-RawEvidence -Name ("logcat-raw-{0}.txt" -f $Tag) -Text ([string]$lc.Text)
        $sel = @($lc.Lines | Where-Object { $_ -match 'XdEngineService|XdEngineClient|XdEngineRepo|XdP1Harness|cn\.xdownload\.mobile|AndroidRuntime|FATAL EXCEPTION|EngineService' })
        Save-RawEvidence -Name ("logcat-{0}.txt" -f $Tag) -Text (($sel -join "`r`n") + "`r`n")
        Write-RunLog ("logcat tag={0} exit={1} matched_lines={2}" -f $Tag, $lc.ExitCode, $sel.Count)
    } catch { Write-RunLog ("logcat threw: " + $_.Exception.Message) }
    try { [void](Save-Screenshot (Join-Path $OutDir ("screenshot-{0}.png" -f $Tag))) } catch { }
}

function Invoke-Cleanup {
    $lines = @()
    $dev = Test-AdbDeviceOnline -Serial $Serial
    $decision = Get-CleanupDeviceDecision -Online ([bool]$dev.online)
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
        $lines += ("DEVICE_OFFLINE serial={0} stage=cleanup devices={1}" -f $Serial, (($dev.text -replace '\s+', ' ').Trim()))
        $lines += ("device_online_probe serial={0} timed_out={1} exit={2}" -f $dev.serial, [bool]$dev.timedOut, $dev.exitCode)
        $lines += ("cleanup_decision={0}" -f $decision)
        $lines += 'device_cleanup_not_executed reason=DEVICE_OFFLINE'
        $lines += 'cleanup_manual_required=true'
        $lines += 'device_cleanup_pending=true'
        foreach ($mc in @(Get-ManualCleanupCommands -Serial $Serial -Port $Port -PackageName $Package -ReverseWasUsed $script:ReverseAdded)) {
            $lines += ("manual_cleanup_cmd=" + $mc)
        }
        $lines += 'manual_cleanup_note=runner must execute manual_cleanup_cmd lines and read back dev package absent / real package intact / sdcard temp absent before release'
        $text = ($lines -join "`r`n") + "`r`n"
        Add-Content -LiteralPath $CleanupLog -Value $text -Encoding UTF8
        Write-RunLog ("cleanup:`n" + $text)
        return @('cleanup_manual_required')
    }
    $script:DeviceOffline = $false
    $script:Resource['deviceOffline'] = $false
    $script:Resource['cleanupDeviceSkipped'] = $false
    $script:Resource['cleanupManualRequired'] = $false
    $script:Resource['deviceCleanupPending'] = $false
    $script:CleanupManualRequired = $false
    $script:DeviceCleanupPending = $false
    $lines += ("cleanup_decision={0}" -f $decision)
    if ($script:ReverseAdded) {
        try {
            $rr = Invoke-Adb @('reverse', '--remove', ("tcp:{0}" -f $Port))
            $list = Invoke-Adb @('reverse', '--list')
            $still = ($list.Text -match ("tcp:" + $Port + '\s'))
            $lines += ("reverse_remove_port={0} exit={1} still_listed={2}" -f $Port, $rr.ExitCode, $still)
            if ($still -or $rr.ExitCode -ne 0) { $lines += 'reverse_remove_error' }
        } catch { $lines += ("reverse_remove_error " + $_.Exception.Message) }
        $script:ReverseAdded = $false
    } else {
        $lines += 'reverse_not_used=true'
    }
    if ($script:DevOwned) {
        $teardownSteps = @(
            @('shell', 'am', 'force-stop', $Package),
            @('shell', 'input', 'keyevent', 'KEYCODE_HOME'),
            @('shell', 'pm', 'clear', $Package),
            @('uninstall', $Package)
        )
        $stepNames = @('force_stop', 'keyevent_home', 'pm_clear', 'uninstall')
        for ($i = 0; $i -lt $teardownSteps.Count; $i++) {
            $step = $teardownSteps[$i]
            try {
                $r = Invoke-Adb $step
                $lines += ("{0}_exit={1} out={2}" -f $stepNames[$i], $r.ExitCode, (($r.Text -replace '\s+', ' ').Trim()))
                if ($r.ExitCode -ne 0 -or $r.TimedOut) { $lines += ($stepNames[$i] + '_error') }
                if (($stepNames[$i] -eq 'pm_clear') -and ($r.Text -notmatch '(?m)^\s*Success\s*$')) { $lines += 'pm_clear_error' }
                if (($stepNames[$i] -eq 'uninstall') -and ($r.Text -notmatch '(?m)^\s*Success\s*$')) { $lines += 'uninstall_error' }
            } catch {
                $lines += ($stepNames[$i] + '_error ' + $_.Exception.Message)
            }
        }
    } else {
        $lines += 'dev_teardown_skipped reason=dev_not_installed_by_script'
    }
    try {
        $pk = Invoke-Adb @('shell', 'pm', 'list', 'packages', $Package)
        if ($pk.ExitCode -ne 0) {
            $lines += ("package_check_error exit=" + $pk.ExitCode)
            $script:Resource['uninstalled'] = $false
        } else {
            $present = [bool]($pk.Text -match ('package:' + [regex]::Escape($Package) + '(\s|$)'))
            $lines += ("package_present_after_uninstall={0}" -f $present)
            $script:Resource['uninstalled'] = (-not $present)
            if ($present) { $lines += 'package_present_after_uninstall_error' }
        }
    } catch { $lines += ("package_check_error " + $_.Exception.Message); $script:Resource['uninstalled'] = $false }
    try {
        $allPkgs = Invoke-Adb @('shell', 'pm', 'list', 'packages') -TimeoutMs 60000
        if ($allPkgs.ExitCode -ne 0) {
            $lines += ("package_list_check_error exit=" + $allPkgs.ExitCode)
        } else {
            $xpkgs = @(Get-XDownloadPackagesFromList -Text ([string]$allPkgs.Text))
            $onlyReal = (($xpkgs.Count -eq 1) -and ($xpkgs[0] -eq $RealPackage))
            $lines += ("xdownload_packages_after_cleanup={0} only_real_package={1}" -f ($xpkgs -join ','), $onlyReal)
            $script:Resource['xdownloadPackagesAfterCleanup'] = @($xpkgs)
            if (-not $onlyReal) { $lines += 'only_real_package_false' }
        }
    } catch { $lines += ("package_list_check_error " + $_.Exception.Message) }
    try {
        $realPath = Invoke-Adb @('shell', 'pm', 'path', $RealPackage)
        $realDump = Invoke-Adb @('shell', 'dumpsys', 'package', $RealPackage) -TimeoutMs 30000
        Save-RawEvidence -Name 'real-package-after.txt' -Text ([string]$realDump.Text)
        $rf = Get-PackageFacts -Text ([string]$realDump.Text)
        $realPresent = [bool]((Test-PackagePathPresent -Text ([string]$realPath.Text)) -and ($realPath.ExitCode -eq 0))
        $realSame = [bool]($realPresent -and ($rf.versionName -eq $ExpectedRealVersionName) -and ($rf.versionCode -eq $ExpectedRealVersionCode))
        $lines += ("real_package_present={0} versionName={1} versionCode={2} preserved={3}" -f $realPresent, $rf.versionName, $rf.versionCode, $realSame)
        if (-not $realSame) { $lines += 'real_package_baseline_error' }
        $script:RealBaseline['after'] = [ordered]@{ present = $realPresent; versionName = $rf.versionName; versionCode = $rf.versionCode; preserved = $realSame }
    } catch { $lines += ("real_package_check_error " + $_.Exception.Message) }
    try {
        foreach ($tf in $TempFilesRemote) {
            $rm = Invoke-Adb @('shell', ("rm -f " + (Quote-RemoteShellPath $tf))) -TimeoutMs 10000
            $chk = Invoke-Adb @('shell', ("test -e " + (Quote-RemoteShellPath $tf) + " && echo present || echo absent")) -TimeoutMs 10000
            $remaining = [bool]($chk.Text -match 'present')
            $lines += ("temp_cleanup file={0} rm_exit={1} remaining={2}" -f $tf, $rm.ExitCode, $remaining)
            if ($remaining) { $lines += 'temp_cleanup_error' }
        }
    } catch { $lines += ("temp_cleanup_error " + $_.Exception.Message) }
    $text = ($lines -join "`r`n") + "`r`n"
    Add-Content -LiteralPath $CleanupLog -Value $text -Encoding UTF8
    Write-RunLog ("cleanup:`n" + $text)
    return @($lines | Where-Object { $_ -match '_error|uninstall_error|still_listed=True|package_present_after_uninstall=True|only_real_package=False|remaining=True|only_real_package_false|real_package_baseline_error|dev_teardown_skipped|package_check_error|package_list_check_error|pm_clear_error' })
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
        'Add-Content','ConvertFrom-Json','ConvertTo-Json','Copy-Item','ForEach-Object','Get-Command','Get-Content',
        'Get-Date','Get-FileHash','Get-Item','Get-Location','Join-Path','New-Item','New-Object','Out-Null','Remove-Item',
        'Select-Object','Set-StrictMode','Sort-Object','Split-Path','Start-Sleep','Stop-Process','Test-Path',
        'Where-Object','Write-Host'
    )
    $allowed = @{}
    foreach ($w in $whitelist) { $allowed[$w.ToLowerInvariant()] = $true }
    $issues = @()
    $commandCount = 0
    $dynamicCount = 0
    foreach ($cmd in @($ast.FindAll({ param($n) $n -is [System.Management.Automation.Language.CommandAst] }, $true))) {
        $name = $cmd.GetCommandName()
        if ([string]::IsNullOrWhiteSpace($name)) { $dynamicCount++; continue }
        $commandCount++
        $key = $name.ToLowerInvariant()
        if ($defined.ContainsKey($key) -or $allowed.ContainsKey($key)) { continue }
        $issues += [pscustomobject]@{ name = $name; line = $cmd.Extent.StartLineNumber }
    }
    return [pscustomobject]@{
        ok = [bool](($parseErrors.Count -eq 0) -and ($issues.Count -eq 0))
        parseErrors = @($parseErrors | ForEach-Object { $_.Message })
        issues = @($issues)
        commandCount = $commandCount
        dynamicCount = $dynamicCount
        definedCount = $defined.Count
    }
}

function Invoke-SelfTest {
    $tests = @()
    $tcpText = @(
        '  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode',
        '   0: 0100007F:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000 10123 0 111 1 0000000000000000 100 0 0 10 0',
        '   1: 0100007F:1F91 00000000:0000 0A 00000000:00000000 00:00000000 00000000 10124 0 112 1 0000000000000000 100 0 0 10 0',
        '   2: 0100007F:1F92 0100007F:1F90 01 00000000:00000000 00:00000000 00000000 10123 0 113 1 0000000000000000 100 0 0 10 0'
    ) -join "`n"
    $tcp6Text = @(
        '  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode',
        '   0: 00000000000000000000000001000000:1F90 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000 10123 0 222 1 0000000000000000 100 0 0 10 0'
    ) -join "`n"
    $tcpAssess = ConvertFrom-ProcNetTable -Text $tcpText -Family 'tcp' -AppUid 10123
    $tcp6Assess = ConvertFrom-ProcNetTable -Text $tcp6Text -Family 'tcp6' -AppUid 10123
    $tests += [pscustomobject]@{ name = '01_tcp_listen_parsed'; pass = [bool]($tcpAssess.tableOk -and ($tcpAssess.listenCount -eq 2) -and ($tcpAssess.appListenCount -eq 1) -and ($tcpAssess.otherUidListenCount -eq 1) -and ($tcpAssess.listenRows[0].state -eq '0A')); info = ("listen={0} app={1} other={2}" -f $tcpAssess.listenCount, $tcpAssess.appListenCount, $tcpAssess.otherUidListenCount) }
    $tests += [pscustomobject]@{ name = '02_tcp_uid_filter_and_port'; pass = [bool](($tcpAssess.appListenRows[0].uid -eq 10123) -and ($tcpAssess.appListenRows[0].localPort -eq 8080) -and ($tcpAssess.appListenRows[0].localAddress -eq '127.0.0.1')); info = ("uid={0} port={1} addr={2}" -f $tcpAssess.appListenRows[0].uid, $tcpAssess.appListenRows[0].localPort, $tcpAssess.appListenRows[0].localAddress) }
    $tests += [pscustomobject]@{ name = '03_tcp6_listen_parsed'; pass = [bool]($tcp6Assess.tableOk -and ($tcp6Assess.appListenCount -eq 1) -and ($tcp6Assess.appListenRows[0].localPort -eq 8080) -and ($tcp6Assess.appListenRows[0].localAddress -eq '::1')); info = ("tcp6Listen={0} addr={1}" -f $tcp6Assess.appListenCount, $tcp6Assess.appListenRows[0].localAddress) }
    $okRead = Get-ProcNetReadAssessment -Text $tcpText -Family 'tcp' -AppUid 10123 -ExitCode 0 -TimedOut $false
    $deniedRead = Get-ProcNetReadAssessment -Text 'cat: /proc/12/net/tcp: Permission denied' -Family 'tcp' -AppUid 10123 -ExitCode 1 -TimedOut $false
    $missingHeader = Get-ProcNetReadAssessment -Text 'garbage output' -Family 'tcp' -AppUid 10123 -ExitCode 0 -TimedOut $false
    $timeoutRead = Get-ProcNetReadAssessment -Text $tcpText -Family 'tcp' -AppUid 10123 -ExitCode 124 -TimedOut $true
    $tests += [pscustomobject]@{ name = '04_read_assessment_ok_and_fail'; pass = [bool]($okRead.ok -and (-not $deniedRead.ok) -and ($deniedRead.reason -eq 'permission_denied') -and (-not $missingHeader.ok) -and ($missingHeader.reason -eq 'invalid_table_output') -and (-not $timeoutRead.ok) -and ($timeoutRead.reason -eq 'timed_out')); info = ("ok={0} denied={1} missing={2} timeout={3}" -f $okRead.ok, $deniedRead.reason, $missingHeader.reason, $timeoutRead.reason) }

    $mainProc = [pscustomobject]@{ pid = 100; name = $Package; role = 'main' }
    $engineProc = [pscustomobject]@{ pid = 200; name = ($Package + ':engine'); role = 'engine' }
    $emptyTcp = @(
        '  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode'
    ) -join "`n"
    $emptyTcp6 = @(
        '  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode'
    ) -join "`n"
    $readTcpOk = [pscustomobject]@{ pid = 100; role = 'main'; family = 'tcp'; ok = $true; reason = 'ok'; source = 'shell_pid_net'; rows = 10; otherUidRows = 5; otherUidListenCount = 1; listenCount = 0; listenRows = @(); rawFile = 'a' }
    $readTcp6Ok = [pscustomobject]@{ pid = 100; role = 'main'; family = 'tcp6'; ok = $true; reason = 'ok'; source = 'shell_pid_net'; rows = 10; otherUidRows = 5; otherUidListenCount = 1; listenCount = 0; listenRows = @(); rawFile = 'b' }
    $passAgg = Get-NoListenAssessment -Reads @($readTcpOk, $readTcp6Ok) -MainProcesses @($mainProc) -EngineProcesses @($engineProc) -AppUid 10123
    $tests += [pscustomobject]@{ name = '05_no_listen_pass_all_reads_ok_zero'; pass = [bool]($passAgg.noListenPass -and ($passAgg.listenCount -eq 0) -and ($passAgg.tcp6ListenCount -eq 0) -and (@($passAgg.failureCodes).Count -eq 0)); info = ("pass={0} failures={1}" -f $passAgg.noListenPass, (@($passAgg.failureCodes) -join ',')) }
    $readTcpFail = [pscustomobject]@{ pid = 100; role = 'main'; family = 'tcp'; ok = $false; reason = 'permission_denied'; source = 'shell_pid_net'; rows = 0; otherUidRows = 0; otherUidListenCount = 0; listenCount = 0; listenRows = @(); rawFile = 'c' }
    $readTcp6Fail = [pscustomobject]@{ pid = 100; role = 'main'; family = 'tcp6'; ok = $false; reason = 'permission_denied'; source = 'shell_pid_net'; rows = 0; otherUidRows = 0; otherUidListenCount = 0; listenCount = 0; listenRows = @(); rawFile = 'c6' }
    $failAgg = Get-NoListenAssessment -Reads @($readTcpFail, $readTcp6Ok) -MainProcesses @($mainProc) -EngineProcesses @($engineProc) -AppUid 10123
    $tests += [pscustomobject]@{ name = '06_read_failure_fails'; pass = [bool]((-not $failAgg.noListenPass) -and (@($failAgg.failureCodes) -contains 'pid_net_read_failed') -and (@($failAgg.readFailures).Count -ge 1)); info = (@($failAgg.failureCodes) -join ',') }
    $listenRow = [pscustomobject]@{ pid = 100; role = 'main'; family = 'tcp'; ok = $true; reason = 'ok'; source = 'shell_pid_net'; rows = 10; otherUidRows = 5; otherUidListenCount = 1; listenCount = 1; listenRows = @([pscustomobject]@{ socketKey = 'tcp|0100007F|8080|10123|333|0A'; family = 'tcp'; uid = 10123; localHex = '0100007F'; localPort = 8080; inode = '333'; state = '0A'; isListen = $true; lineNumber = 2; localAddress = '127.0.0.1'; rawLine = 'x' }); rawFile = 'd' }
    $listenAgg = Get-NoListenAssessment -Reads @($listenRow, $readTcp6Ok) -MainProcesses @($mainProc) -EngineProcesses @($engineProc) -AppUid 10123
    $tests += [pscustomobject]@{ name = '07_app_listen_found_fails'; pass = [bool]((-not $listenAgg.noListenPass) -and ($listenAgg.listenCount -eq 1) -and (@($listenAgg.failureCodes) -contains 'app_listen_found')); info = ("listen={0} failures={1}" -f $listenAgg.listenCount, (@($listenAgg.failureCodes) -join ',')) }
    $noEngineAgg = Get-NoListenAssessment -Reads @($readTcpOk, $readTcp6Ok) -MainProcesses @($mainProc) -EngineProcesses @() -AppUid 10123
    $tests += [pscustomobject]@{ name = '08_engine_process_missing_fails'; pass = [bool]((-not $noEngineAgg.noListenPass) -and (@($noEngineAgg.failureCodes) -contains 'engine_process_missing')); info = (@($noEngineAgg.failureCodes) -join ',') }

    $psText = @(
        'USER           PID  PPID     VSZ    RSS WCHAN            ADDR S NAME',
        'u0_a123       4567  1234  123456  12345 0                   0 S cn.xdownload.mobile.dev',
        'u0_a123       7890  1234  123456  12345 0                   0 S cn.xdownload.mobile.dev:engine',
        'u0_a999       1111  1234  123456  12345 0                   0 S com.other.cn.xdownload.mobile.dev:fake',
        'root             1     0  123456  12345 0                   0 S init'
    ) -join "`n"
    $procs = @(Get-AppProcessesFromPs -Text $psText)
    $tests += [pscustomobject]@{ name = '09_ps_main_engine_parse'; pass = [bool](($procs.Count -eq 2) -and ($procs[0].role -eq 'main') -and ($procs[0].pid -eq 4567) -and ($procs[1].role -eq 'engine') -and ($procs[1].pid -eq 7890)); info = (($procs | ForEach-Object { ("{0}:{1}:{2}" -f $_.role, $_.pid, $_.name) }) -join ';') }

    $svcText = @(
        'ACTIVITY MANAGER SERVICES (dumpsys activity services)',
        '  User 0 active services:',
        '  * ServiceRecord{abc u0 cn.xdownload.mobile.dev/cn.xdownload.mobile.engine.EngineService}',
        '    intent={cmp=cn.xdownload.mobile.dev/cn.xdownload.mobile.engine.EngineService}',
        '    processName=cn.xdownload.mobile.dev:engine',
        '    app=ProcessRecord{def 7890:cn.xdownload.mobile.dev:engine/u0a123}',
        '    isForeground=false',
        '    createTime=-1s123ms'
    ) -join "`n"
    $svc = Get-EngineServiceAssessment -Text $svcText
    $svcFg = Get-EngineServiceAssessment -Text ($svcText.Replace('isForeground=false', 'isForeground=true'))
    $svcNone = Get-EngineServiceAssessment -Text 'User 0 active services: none'
    $tests += [pscustomobject]@{ name = '10_service_record_parse'; pass = [bool]($svc.present -and $svc.created -and (-not $svc.foreground) -and ($svc.processName -eq 'cn.xdownload.mobile.dev:engine') -and $svcFg.foreground -and (-not $svcNone.present)); info = ("present={0} created={1} fg={2} fg2={3}" -f $svc.present, $svc.created, $svc.foreground, $svcFg.foreground) }

    $ready = Get-EngineReadyDecision -EnginePidPresent $true -EngineDirPresent $true -ServicePresent $true -ElapsedMs 100 -TimeoutMs 30000
    $wait = Get-EngineReadyDecision -EnginePidPresent $false -EngineDirPresent $true -ServicePresent $false -ElapsedMs 100 -TimeoutMs 30000 -IntervalMs 600
    $to = Get-EngineReadyDecision -EnginePidPresent $false -EngineDirPresent $true -ServicePresent $false -ElapsedMs 30000 -TimeoutMs 30000 -IntervalMs 600
    $tests += [pscustomobject]@{ name = '11_engine_ready_multisignal'; pass = [bool](($ready.state -eq 'ready') -and ($wait.state -eq 'wait') -and ($wait.waitMs -eq 600) -and ($to.state -eq 'timeout') -and (@($to.missingSignals) -contains 'engine_process_missing') -and (@($to.missingSignals) -contains 'engine_service_missing')); info = ("ready={0} wait={1} timeout={2}" -f $ready.state, $wait.state, $to.state) }

    $pkgText = @(
        'Packages:',
        '  Package [cn.xdownload.mobile] (abcdef):',
        '    userId=10123',
        '    versionCode=1041700 minSdk=29 targetSdk=35',
        '    versionName=1.4.17',
        '    android.permission.POST_NOTIFICATIONS: granted=true, flags=[ USER_SET ]'
    ) -join "`n"
    $pf = Get-PackageFacts -Text $pkgText
    $tests += [pscustomobject]@{ name = '12_package_facts_parse'; pass = [bool](($pf.versionCode -eq 1041700) -and ($pf.versionName -eq '1.4.17') -and ($pf.userId -eq 10123) -and $pf.postNotificationsGranted); info = ("vc={0} vn={1} uid={2} granted={3}" -f $pf.versionCode, $pf.versionName, $pf.userId, $pf.postNotificationsGranted) }

    $devText = "List of devices attached`n192.168.200.161:5555`tdevice`n10.0.0.1:5555`toffline"
    $onlineOk = Get-AdbDeviceOnlineState -ProbeResult ([pscustomobject]@{ TimedOut = $false; ExitCode = 0; Text = $devText }) -Serial '192.168.200.161:5555'
    $offline = Get-AdbDeviceOnlineState -ProbeResult ([pscustomobject]@{ TimedOut = $false; ExitCode = 0; Text = $devText }) -Serial '10.0.0.1:5555'
    $timeoutOnline = Get-AdbDeviceOnlineState -ProbeResult ([pscustomobject]@{ TimedOut = $true; ExitCode = 124; Text = $devText }) -Serial '192.168.200.161:5555'
    $defaultSerial = Resolve-AdbProbeSerial -Serial ''
    $explicitSerial = Resolve-AdbProbeSerial -Serial ' 1.2.3.4:5555 '
    $tests += [pscustomobject]@{ name = '13_adb_online_and_serial_default'; pass = [bool]($onlineOk.online -and (-not $offline.online) -and (-not $timeoutOnline.online) -and ($defaultSerial -eq $script:Serial) -and ($explicitSerial -eq '1.2.3.4:5555') -and (Test-AdbDeviceOnlineFromOutput -Text $devText -Serial '192.168.200.161:5555') -and (-not (Test-AdbDeviceOnlineFromOutput -Text $devText -Serial ''))); info = ("online={0} offline={1} timeout={2} default={3}" -f $onlineOk.online, $offline.online, $timeoutOnline.online, $defaultSerial) }

    $onlineDecision = Get-CleanupDeviceDecision -Online $true
    $offlineDecision = Get-CleanupDeviceDecision -Online $false
    $manual = @(Get-ManualCleanupCommands -Serial $Serial -Port 18774 -PackageName $Package -ReverseWasUsed $false)
    $manualText = ($manual -join "`n")
    $manualTouchesRealMutating = [bool](($manualText -match 'uninstall cn\.xdownload\.mobile(\s|$)') -or ($manualText -match 'pm clear cn\.xdownload\.mobile(\s|$)') -or ($manualText -match 'force-stop cn\.xdownload\.mobile(\s|$)'))
    $tests += [pscustomobject]@{ name = '14_cleanup_decisions_and_manual_commands'; pass = [bool](($onlineDecision -eq 'execute') -and ($offlineDecision -eq 'manual_required') -and ($manualText -match 'uninstall cn\.xdownload\.mobile\.dev') -and (-not $manualTouchesRealMutating) -and ($manual.Count -ge 7)); info = ("online={0} offline={1} cmds={2}" -f $onlineDecision, $offlineDecision, $manual.Count) }

    $selfNow = Get-ScriptSelfIdentity -Path $PSCommandPath
    $actualSha = (Get-FileHash -LiteralPath $PSCommandPath -Algorithm SHA256).Hash.ToUpperInvariant()
    $actualBytes = [int64](Get-Item -LiteralPath $PSCommandPath).Length
    $actualLines = @(Get-Content -LiteralPath $PSCommandPath).Count
    $expectedHeader = ("SCRIPT_SHA256={0} SCRIPT_BYTES={1} SCRIPT_LINES={2}" -f $actualSha, $actualBytes, $actualLines)
    $summaryProbe = New-ResultSummaryObject -Base ([ordered]@{ result = 'SELFTEST'; failures = @() }) -ScriptSha256 $selfNow.sha256 -ScriptPath $PSCommandPath -ScriptBytes $selfNow.bytes -ScriptLines $selfNow.lines
    $summaryJson = $summaryProbe | ConvertTo-Json -Depth 6
    $reparsed = $summaryJson | ConvertFrom-Json
    $topProp = $reparsed.PSObject.Properties['scriptSha256']
    $tests += [pscustomobject]@{ name = '15_self_sha_and_result_top_field'; pass = [bool](($selfNow.sha256 -eq $actualSha) -and ($selfNow.sha256 -match '^[0-9A-F]{64}$') -and ($selfNow.bytes -eq $actualBytes) -and ($selfNow.lines -eq $actualLines) -and ($selfNow.runLogLine -eq $expectedHeader) -and ($null -ne $topProp) -and ([string]$topProp.Value -eq $selfNow.sha256) -and ([string]$reparsed.scriptPath -eq $PSCommandPath) -and ($summaryJson -match '"scriptSha256"')); info = ("sha={0} bytes={1} lines={2}" -f $selfNow.sha256, $selfNow.bytes, $selfNow.lines) }
    $tests += [pscustomobject]@{ name = '16_default_apk_expectation_ffae'; pass = [bool](($DefaultApkSha256 -eq 'FFAE2F8DD50B8A66CB539F30B79BC819407F57344F74868D65C08484B3EB58AA') -and ($ExpectedSha256.Trim().ToUpperInvariant() -eq $DefaultApkSha256) -and ($ExpectedSize -eq 69013246) -and ((Split-Path -Leaf $Apk) -eq $DefaultApkFileName)); info = ("apk={0} sha={1} size={2}" -f (Split-Path -Leaf $Apk), $ExpectedSha256, $ExpectedSize) }

    $permXml = @'
<?xml version='1.0' encoding='UTF-8' standalone='yes' ?><hierarchy rotation="0"><node index="0" text="" package="com.android.permissioncontroller" bounds="[0,0][100,200]"><node index="0" text="是否允许“XDownload 下载器”发送通知？" package="com.android.permissioncontroller" bounds="[0,0][100,100]" /><node index="1" text="允许" clickable="true" enabled="true" package="com.android.permissioncontroller" bounds="[10,120][110,160]" /></node></hierarchy>
'@
    $pa = Get-PermissionDialogAnalysis -XmlText $permXml
    $pd = Get-PermissionDialogDecision -Analysis $pa -FocusPackage $PermissionControllerPackage
    $pdbad = Get-PermissionDialogDecision -Analysis $pa -FocusPackage $Package
    $tests += [pscustomobject]@{ name = '17_permission_dialog_allow_only'; pass = [bool]($pa.parsed -and $pa.isNotification -and ($pa.allowCenterX -eq 60) -and ($pa.allowCenterY -eq 140) -and ($pd.action -eq 'allow') -and ($pdbad.action -eq 'skip') -and ($pdbad.status -eq 'foreground_mismatch')); info = ("allow={0} mismatch={1}" -f $pd.action, $pdbad.status) }

    $wire = Test-ScriptCommandWiring -Path $PSCommandPath
    $wireInfo = (@($wire.issues | ForEach-Object { $_.name + '@' + $_.line }) -join ',')
    $tests += [pscustomobject]@{ name = '18_script_command_wiring_and_parser'; pass = [bool]($wire.ok -and ($wire.parseErrors.Count -eq 0) -and ($wire.issues.Count -eq 0) -and ($wire.commandCount -gt 0)); info = ("commands={0} defined={1} dynamic={2} issues={3}" -f $wire.commandCount, $wire.definedCount, $wire.dynamicCount, $wireInfo) }

    $scriptText = [System.IO.File]::ReadAllText($PSCommandPath)
    $forbiddenReverseFlag = '--' + 'remove' + '-all'
    $noForbidden = [bool](-not $scriptText.Contains($forbiddenReverseFlag))
    $tests += [pscustomobject]@{ name = '19_no_remove_all_literal'; pass = $noForbidden; info = 'script source scan' }

    $realShellTcp = @(
        '  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode',
        '   0: A1C8A8C0:86D7 00000000:0000 0A 00000000:00000000 00:00000000 00000000  5525        0 12439647 1 0000000000000000 100 0 0 10 0',
        '   1: A1C8A8C0:F29E 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 12439722 1 0000000000000000 100 0 0 10 0',
        '   2: 0100007F:CD6B 00000000:0000 0A 00000000:00000000 00:00000000 00000000 10226        0 4509878 1 0000000000000000 100 0 0 10 0',
        '   5: A1C8A8C0:C2E2 28FDFB24:01BB 08 00000000:00000040 00:00000000 00000000 10226        0 14233007 1 0000000000000000 21 4 30 10 1400'
    ) -join "`n"
    $realShellTcp6 = @(
        '  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode',
        '   0: 00000000000000000000000000000000:15B3 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  2000        0 7723633 1 0000000000000000 100 0 0 10 0',
        '   1: 0000000000000000FFFF0000A1C8A8C0:D36C 0000000000000000FFFF000088130431:01BB 01 00000000:00000000 00:00000000 00000000 10106        0 14238775 1 0000000000000000 25 4 28 10 1400',
        '  10: 0000000000000000FFFF0000A1C8A8C0:D64E 0000000000000000FFFF00000FD934D2:01BB 06 00000000:00000000 03:00001745 00000000     0        0 0 3 0000000000000000'
    ) -join "`n"
    $realTcpAssess = Get-ProcNetReadAssessment -Text $realShellTcp -Family 'tcp' -AppUid 10361 -ExitCode 0 -TimedOut $false
    $realTcp6Assess = Get-ProcNetReadAssessment -Text $realShellTcp6 -Family 'tcp6' -AppUid 10361 -ExitCode 0 -TimedOut $false
    $mkRealRead = {
        param($p, $r, $f, $as)
        [pscustomobject]@{ pid = $p; role = $r; family = $f; ok = [bool]$as.ok; reason = [string]$as.reason; source = 'shell_pid_net'; rows = [int]$as.table.lineCount; otherUidRows = [int]$as.table.otherUidRows; otherUidListenCount = [int]$as.table.otherUidListenCount; listenCount = [int]$as.table.appListenCount; listenRows = @($as.table.appListenRows); appUidRows = [int]$as.table.appUidRows; rawFile = ('real-' + $r + '-' + $f) }
    }
    $realReads = @(
        (& $mkRealRead 100 'main' 'tcp' $realTcpAssess),
        (& $mkRealRead 100 'main' 'tcp6' $realTcp6Assess),
        (& $mkRealRead 200 'engine' 'tcp' $realTcpAssess),
        (& $mkRealRead 200 'engine' 'tcp6' $realTcp6Assess)
    )
    $realAgg = Get-NoListenAssessment -Reads @($realReads) -MainProcesses @($mainProc) -EngineProcesses @($engineProc) -AppUid 10361
    $nsSame = Get-NetnsProofAssessment -MainInode '4026531840' -EngineInode '4026531840' -ShellInode '4026531840'
    $realFinal = Get-FinalNoListenDecision -PidAgg $realAgg -NetnsAssessment $nsSame
    $tests += [pscustomobject]@{ name = '20_shell_pid_real_sample_appuid_zero_pass'; pass = [bool]($realAgg.noListenPass -and ($realTcpAssess.table.appUidRows -eq 0) -and ($realTcpAssess.table.otherUidListenCount -eq 3) -and ($realTcp6Assess.table.otherUidListenCount -eq 1) -and $nsSame.pass -and $realFinal.noListenPass -and ($realFinal.source -eq 'shell_pid_net') -and (@($realFinal.failureCodes).Count -eq 0) -and ($realFinal.listenCount -eq 0) -and ($realFinal.tcp6ListenCount -eq 0)); info = ("pass={0} appRows={1} otherListen={2}/{3}" -f $realFinal.noListenPass, $realTcpAssess.table.appUidRows, $realTcpAssess.table.otherUidListenCount, $realTcp6Assess.table.otherUidListenCount) }

    $appListenTcp = $realShellTcp + "`n" + '  99: 0100007F:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000 10361        0 999 1 0000000000000000 100 0 0 10 0'
    $alTcpAssess = Get-ProcNetReadAssessment -Text $appListenTcp -Family 'tcp' -AppUid 10361 -ExitCode 0 -TimedOut $false
    $alReads = @(
        (& $mkRealRead 100 'main' 'tcp' $alTcpAssess),
        (& $mkRealRead 100 'main' 'tcp6' $realTcp6Assess),
        (& $mkRealRead 200 'engine' 'tcp' $alTcpAssess),
        (& $mkRealRead 200 'engine' 'tcp6' $realTcp6Assess)
    )
    $alAgg = Get-NoListenAssessment -Reads @($alReads) -MainProcesses @($mainProc) -EngineProcesses @($engineProc) -AppUid 10361
    $alFinal = Get-FinalNoListenDecision -PidAgg $alAgg -NetnsAssessment $nsSame
    $tests += [pscustomobject]@{ name = '21_shell_pid_appuid_listen_fails'; pass = [bool]((-not $alFinal.noListenPass) -and (@($alFinal.failureCodes) -contains 'app_listen_found') -and ($alFinal.failureReason -eq 'app_listen_found') -and ($alFinal.listenCount -eq 1) -and ($alTcpAssess.table.appUidRows -eq 1)); info = ("pass={0} reason={1} listen={2}" -f $alFinal.noListenPass, $alFinal.failureReason, $alFinal.listenCount) }

    $nsParsed = ConvertFrom-NetnsReadlinkOutput -Text 'net:[4026531840]'
    $lsParsed = ConvertFrom-NetnsReadlinkOutput -Text 'lrwxrwxrwx 1 root root 0 2026-12-20 /proc/100/ns/net -> net:[4026531840]'
    $nsDiff = Get-NetnsProofAssessment -MainInode '4026531840' -EngineInode '4026531840' -ShellInode '4026539999'
    $diffFinal = Get-FinalNoListenDecision -PidAgg $realAgg -NetnsAssessment $nsDiff
    $tests += [pscustomobject]@{ name = '22_netns_inode_mismatch_fails'; pass = [bool](($nsParsed -eq '4026531840') -and ($lsParsed -eq '4026531840') -and (-not $nsDiff.pass) -and (@($nsDiff.failureCodes) -contains 'netns_proof_failed') -and (-not $diffFinal.noListenPass) -and ($diffFinal.failureReason -eq 'netns_proof_failed')); info = ("parsed={0} diff={1} reason={2}" -f $nsParsed, $nsDiff.pass, $diffFinal.failureReason) }

    $nsMissing = Get-NetnsProofAssessment -MainInode '4026531840' -EngineInode '' -ShellInode '4026531840'
    $missingFinal = Get-FinalNoListenDecision -PidAgg $realAgg -NetnsAssessment $nsMissing
    $tests += [pscustomobject]@{ name = '23_netns_read_missing_fails'; pass = [bool]((-not $nsMissing.pass) -and (-not $nsMissing.engineReadOk) -and (-not $missingFinal.noListenPass) -and (@($missingFinal.failureCodes) -contains 'netns_proof_failed')); info = ("pass={0} reason={1}" -f $nsMissing.pass, $missingFinal.failureReason) }

    $deniedTcpAssess = Get-ProcNetReadAssessment -Text 'cat: /proc/100/net/tcp: Permission denied' -Family 'tcp' -AppUid 10361 -ExitCode 1 -TimedOut $false
    $deniedTcp6Assess = Get-ProcNetReadAssessment -Text 'cat: /proc/100/net/tcp6: Permission denied' -Family 'tcp6' -AppUid 10361 -ExitCode 1 -TimedOut $false
    $mkDeniedRead = {
        param($p, $r, $f, $as)
        [pscustomobject]@{ pid = $p; role = $r; family = $f; ok = [bool]$as.ok; reason = [string]$as.reason; source = 'shell_pid_net'; rows = 0; otherUidRows = 0; otherUidListenCount = 0; listenCount = 0; listenRows = @(); rawFile = ('denied-' + $r + '-' + $f) }
    }
    $deniedReads = @(
        (& $mkDeniedRead 100 'main' 'tcp' $deniedTcpAssess),
        (& $mkDeniedRead 100 'main' 'tcp6' $deniedTcp6Assess),
        (& $mkDeniedRead 200 'engine' 'tcp' $deniedTcpAssess),
        (& $mkDeniedRead 200 'engine' 'tcp6' $deniedTcp6Assess)
    )
    $deniedAgg = Get-NoListenAssessment -Reads @($deniedReads) -MainProcesses @($mainProc) -EngineProcesses @($engineProc) -AppUid 10361
    $deniedFinal = Get-FinalNoListenDecision -PidAgg $deniedAgg -NetnsAssessment $nsSame
    $tests += [pscustomobject]@{ name = '24_shell_pid_read_denied_fails'; pass = [bool]((-not $deniedFinal.noListenPass) -and (@($deniedAgg.failureCodes) -contains 'pid_net_read_failed') -and (@($deniedAgg.readFailures).Count -ge 1) -and ($deniedFinal.failureReason -eq 'pid_net_read_failed')); info = ("reason={0} readFailures={1}" -f $deniedFinal.failureReason, @($deniedAgg.readFailures).Count) }

    $onlyAppTcp = @(
        '  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode',
        '   0: 0100007F:1F90 0100007F:1F91 01 00000000:00000000 00:00000000 00000000 10361        0 111 1 0000000000000000 100 0 0 10 0'
    ) -join "`n"
    $onlyAppTcp6 = @(
        '  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode',
        '   0: 00000000000000000000000001000000:1F90 00000000000000000000000000000000:0000 01 00000000:00000000 00:00000000 00000000 10361        0 222 1 0000000000000000 100 0 0 10 0'
    ) -join "`n"
    $onlyAppTcpAssess = Get-ProcNetReadAssessment -Text $onlyAppTcp -Family 'tcp' -AppUid 10361 -ExitCode 0 -TimedOut $false
    $onlyAppTcp6Assess = Get-ProcNetReadAssessment -Text $onlyAppTcp6 -Family 'tcp6' -AppUid 10361 -ExitCode 0 -TimedOut $false
    $onlyAppReads = @(
        (& $mkRealRead 100 'main' 'tcp' $onlyAppTcpAssess),
        (& $mkRealRead 100 'main' 'tcp6' $onlyAppTcp6Assess),
        (& $mkRealRead 200 'engine' 'tcp' $onlyAppTcpAssess),
        (& $mkRealRead 200 'engine' 'tcp6' $onlyAppTcp6Assess)
    )
    $onlyAppAgg = Get-NoListenAssessment -Reads @($onlyAppReads) -MainProcesses @($mainProc) -EngineProcesses @($engineProc) -AppUid 10361
    $onlyAppFinal = Get-FinalNoListenDecision -PidAgg $onlyAppAgg -NetnsAssessment $nsSame
    $tests += [pscustomobject]@{ name = '25_other_uid_completeness_required'; pass = [bool]((-not $onlyAppFinal.noListenPass) -and (@($onlyAppFinal.failureCodes) -contains 'shell_net_completeness_unverified') -and ($onlyAppFinal.failureReason -eq 'shell_net_completeness_unverified') -and ($onlyAppTcpAssess.table.otherUidRows -eq 0) -and ($onlyAppTcpAssess.table.appUidRows -eq 1)); info = ("reason={0} otherRows={1}" -f $onlyAppFinal.failureReason, $onlyAppTcpAssess.table.otherUidRows) }

    $emptyTcpAssess = Get-ProcNetReadAssessment -Text $emptyTcp -Family 'tcp' -AppUid 10361 -ExitCode 0 -TimedOut $false
    $emptyTcp6Assess = Get-ProcNetReadAssessment -Text $emptyTcp6 -Family 'tcp6' -AppUid 10361 -ExitCode 0 -TimedOut $false
    $emptyReads = @(
        (& $mkRealRead 100 'main' 'tcp' $emptyTcpAssess),
        (& $mkRealRead 100 'main' 'tcp6' $emptyTcp6Assess),
        (& $mkRealRead 200 'engine' 'tcp' $emptyTcpAssess),
        (& $mkRealRead 200 'engine' 'tcp6' $emptyTcp6Assess)
    )
    $emptyAgg = Get-NoListenAssessment -Reads @($emptyReads) -MainProcesses @($mainProc) -EngineProcesses @($engineProc) -AppUid 10361
    $emptyFinal = Get-FinalNoListenDecision -PidAgg $emptyAgg -NetnsAssessment $nsSame
    $tests += [pscustomobject]@{ name = '26_empty_table_parse_failed'; pass = [bool]((-not $emptyFinal.noListenPass) -and (@($emptyFinal.failureCodes) -contains 'shell_net_parse_failed') -and ($emptyFinal.failureReason -eq 'shell_net_parse_failed')); info = ("reason={0} failures={1}" -f $emptyFinal.failureReason, (@($emptyFinal.failureCodes) -join ',')) }

    $passCount = 0
    $fails = @()
    foreach ($t in $tests) {
        if ($t.pass) { $passCount++ } else { $fails += $t.name }
    }
    $failCount = $tests.Count - $passCount
    $verdict = 'FAIL'
    if ($failCount -eq 0) { $verdict = 'PASS' }
    Write-Host ("SELFTEST result={0} pass={1} fail={2} total={3}" -f $verdict, $passCount, $failCount, $tests.Count)
    if ($failCount -gt 0) { Write-Host ("SELFTEST failures=" + ($fails -join ',')) }
    if ($failCount -eq 0) { return 0 }
    return 1
}

if ($SelfTest) {
    $selfCode = Invoke-SelfTest
    exit $selfCode
}

$cleanupIssues = @()
try {
    Write-RunLog ("start outDir={0} serial={1} port={2} package={3}" -f $OutDir, $Serial, $Port, $Package)
    if ($Package -ne 'cn.xdownload.mobile.dev') { throw 'package_guard_mismatch' }
    if ([string]::IsNullOrWhiteSpace($Serial)) { throw 'serial_empty' }
    if (($Port -ne 0) -and (($Port -lt 1024) -or ($Port -gt 65535))) { throw ("port_invalid: " + $Port) }
    if ($ExpectedSize -le 0) { throw ("expected_size_invalid: " + $ExpectedSize) }
    if ([string]::IsNullOrWhiteSpace($ExpectedSha256) -or ($ExpectedSha256.Trim() -notmatch '^[0-9A-Fa-f]{64}$')) { throw 'expected_sha256_format_invalid' }
    if ($EngineTimeoutMs -lt 3000 -or $EngineTimeoutMs -gt 120000) { throw ("engine_timeout_invalid: " + $EngineTimeoutMs) }
    if ($ForegroundTimeoutMs -lt 3000 -or $ForegroundTimeoutMs -gt 60000) { throw ("foreground_timeout_invalid: " + $ForegroundTimeoutMs) }
    if (-not (Test-Path -LiteralPath $Apk)) { throw ("apk_missing: " + $Apk) }

    $wiring = Test-ScriptCommandWiring -Path $PSCommandPath
    if (-not $wiring.ok) {
        $w = (@($wiring.issues | ForEach-Object { $_.name + '@' + $_.line }) -join ',')
        throw ("script_command_wiring_failed: " + $w + " parse_errors=" + $wiring.parseErrors.Count)
    }
    Write-RunLog ("script wiring ok commands={0} defined={1} dynamic={2}" -f $wiring.commandCount, $wiring.definedCount, $wiring.dynamicCount)

    $apkItem = Get-Item -LiteralPath $Apk
    if ([int64]$apkItem.Length -ne [int64]$ExpectedSize) { throw ("apk_size_mismatch: file=" + $apkItem.Length + " expected=" + $ExpectedSize) }
    $apkSha = (Get-FileHash -LiteralPath $Apk -Algorithm SHA256).Hash.ToUpperInvariant()
    $expectedShaUpper = $ExpectedSha256.Trim().ToUpperInvariant()
    if ($apkSha -ne $expectedShaUpper) { throw ("apk_sha_mismatch: file=" + $apkSha + " expected=" + $expectedShaUpper) }
    Write-RunLog ("apk ok name={0} size={1} sha256={2}" -f $apkItem.Name, $apkItem.Length, $apkSha)
    $script:Resource['apk'] = $Apk
    $script:Resource['apkSha256'] = $apkSha
    $script:Resource['apkSize'] = [int64]$apkItem.Length
    $script:Resource['scriptSha256'] = $ScriptSelfSha256
    $script:Resource['scriptPath'] = $PSCommandPath
    $script:Resource['scriptBytes'] = $ScriptSelfBytes
    $script:Resource['scriptLines'] = $ScriptSelfLines
    $script:Resource['portUsed'] = $false
    $script:Resource['runLog'] = $RunLog

    if ($script:PlanOnly) {
        Write-RunLog "[WhatIf] host-side validation passed; no device action executed"
        Write-RunLog ("[WhatIf] device precheck: adb -s {0} devices; unlocked/awake; real {1} read-only baseline 1.4.17/vc1041700; dev {2} absent" -f $Serial, $RealPackage, $Package)
        Write-RunLog ("[WhatIf] install: adb -s {0} install -r {1}; pm clear {2}; pm grant {2} android.permission.POST_NOTIFICATIONS (readback granted=true)" -f $Serial, $Apk, $Package)
        Write-RunLog ("[WhatIf] launch: adb -s {0} shell am start -W -n {2}/{3}; wait foreground {2}; engine ready requires :engine PID + files/engine + EngineService record <= {1}ms" -f $Serial, $EngineTimeoutMs, $Package, $Activity)
        Write-RunLog ("[WhatIf] evidence: ps -A; dumpsys activity services; dumpsys package; for each app PID adb shell cat /proc/<pid>/net/tcp|tcp6 (shell domain, no run-as); adb shell readlink /proc/<pid>/ns/net and /proc/self/ns/net must give equal inodes; parse state=0A, filter socket uid; global /proc/net reference only")
        Write-RunLog ("[WhatIf] PASS: main/engine tcp+tcp6 shell reads ok, netns proof equal, app uid tcp LISTEN=0, tcp6 LISTEN=0, other uid rows present, EngineService record present, failures=[] and cleanupIssues=[]")
        Write-RunLog ("[WhatIf] cleanup: force-stop dev; KEYCODE_HOME; pm clear dev; adb uninstall {0}; readback dev absent and xdownload only {1}; real package read-only; rm -f /sdcard/xd-s01-perm.xml" -f $Package, $RealPackage)
        $script:Result = 'WHATIF'
        $script:Reason = 'plan_only'
        $script:ExitCode = 0
    } elseif ($HostPreflightOnly) {
        Write-RunLog ("host preflight ok apkSize={0} apkSha256={1} scriptSha256={2} adbInvoked=false fixtureUsed=false reverseUsed=false" -f $apkItem.Length, $apkSha, $ScriptSelfSha256)
        Save-RawEvidence -Name 'host-preflight.txt' -Text ("result=HOSTPREFLIGHT`r`napkSize={0}`r`napkSha256={1}`r`nscriptSha256={2}`r`nadbInvoked=false`r`nfixtureUsed=false`r`nreverseUsed=false`r`n" -f $apkItem.Length, $apkSha, $ScriptSelfSha256)
        $script:Result = 'HOSTPREFLIGHT'
        $script:Reason = 'host_validation_ok'
        $script:ExitCode = 0
    } else {
        if ($null -eq (Get-Command $Adb -ErrorAction SilentlyContinue)) { throw ("adb_missing: " + $Adb) }
        $script:Started = $true
        $script:Stage = 'preflight'
        $devState = Test-AdbDeviceOnline -Serial $Serial
        Write-Preflight ("adb_devices: " + (($devState.text -replace '\s+', ' ').Trim()))
        if (-not $devState.online) {
            $script:DeviceOffline = $true
            $script:Resource['deviceOffline'] = $true
            throw ("ABORT:DEVICE_OFFLINE serial=" + $Serial + " timed_out=" + [bool]$devState.timedOut + " exit=" + $devState.exitCode)
        }
        $state = Invoke-Adb @('get-state') -TimeoutMs 10000
        Write-Preflight ("get-state: " + $state.Text.Trim())
        if ($state.Text.Trim() -ne 'device') { throw ("device_offline: " + (Get-OutputSummary -Text $state.Text -MaxLength 120)) }
        $sdkText = (Invoke-Adb @('shell', 'getprop', 'ro.build.version.sdk')).Text.Trim()
        $sdk = 0
        [void][int]::TryParse($sdkText, [ref]$sdk)
        $model = (Invoke-Adb @('shell', 'getprop', 'ro.product.model')).Text.Trim()
        $release = (Invoke-Adb @('shell', 'getprop', 'ro.build.version.release')).Text.Trim()
        $powerText = (Invoke-Adb @('shell', 'dumpsys', 'power')).Text
        $awake = [bool]($powerText -match 'mWakefulness=Awake')
        $winText = (Invoke-Adb @('shell', 'dumpsys', 'window') -TimeoutMs 20000).Text
        $locked = [bool]($winText -match '(mDreamingLockscreen|mShowingLockscreen|mKeyguardShowing|mKeyguardOccluded|isStatusBarKeyguard)=true')
        $fg0 = Get-ForegroundState
        Write-Preflight ("sdk={0} release={1} model={2}" -f $sdk, $release, $model)
        Write-Preflight ("awake={0} locked={1} initial_foreground={2} source={3}" -f $awake, $locked, $fg0.package, $fg0.source)
        if (-not $awake) { throw 'device_screen_off_or_asleep' }
        if ($locked) { throw 'device_locked' }
        Write-RunLog ("preflight ok serial={0} sdk={1} model={2} foreground={3}" -f $Serial, $sdk, $model, $fg0.package)

        $realPath = Invoke-Adb @('shell', 'pm', 'path', $RealPackage)
        $realDump = Invoke-Adb @('shell', 'dumpsys', 'package', $RealPackage) -TimeoutMs 30000
        Save-RawEvidence -Name 'real-package-before.txt' -Text ([string]$realDump.Text)
        $realFacts = Get-PackageFacts -Text ([string]$realDump.Text)
        $realPresent = [bool]((Test-PackagePathPresent -Text ([string]$realPath.Text)) -and ($realPath.ExitCode -eq 0))
        $realSame = [bool]($realPresent -and ($realFacts.versionName -eq $ExpectedRealVersionName) -and ($realFacts.versionCode -eq $ExpectedRealVersionCode))
        $script:RealBaseline = [ordered]@{
            before = [ordered]@{ present = $realPresent; versionName = $realFacts.versionName; versionCode = $realFacts.versionCode }
        }
        Write-Preflight ("real_package_present={0} versionName={1} versionCode={2}" -f $realPresent, $realFacts.versionName, $realFacts.versionCode)
        if (-not $realPresent) { throw 'real_package_missing' }
        if (-not $realSame) { throw ("real_package_baseline_mismatch: versionName=" + $realFacts.versionName + " versionCode=" + $realFacts.versionCode) }

        $devPathBefore = Invoke-Adb @('shell', 'pm', 'path', $Package)
        Save-RawEvidence -Name 'dev-package-before.txt' -Text ([string]$devPathBefore.Text)
        if (Test-PackagePathPresent -Text ([string]$devPathBefore.Text)) {
            throw 'dev_package_already_present'
        }
        Write-Preflight 'dev_package_absent_before_install=true'

        $script:Stage = 'install'
        $script:DeviceOpsStarted = $true
        $inst = Invoke-Adb @('install', '-r', $Apk) -TimeoutMs 60000
        Write-RunLog ("INSTALL exit={0} timedOut={1} out={2}" -f $inst.ExitCode, [bool]$inst.TimedOut, (Get-OutputSummary -Text $inst.Text -MaxLength 200))
        if ($inst.ExitCode -ne 0 -or $inst.TimedOut -or ($inst.Text -notmatch '(?m)^\s*Success\s*$')) {
            $afterFail = Test-AdbDeviceOnline -Serial $Serial
            if (-not $afterFail.online) {
                $script:DeviceOffline = $true
                throw ("ABORT:DEVICE_OFFLINE: install_failed serial=" + $Serial)
            }
            throw ("install_failed: exit=" + $inst.ExitCode + " timedOut=" + [bool]$inst.TimedOut)
        }
        $script:DevOwned = $true

        $visible = $false
        $visSw = [System.Diagnostics.Stopwatch]::StartNew()
        while ($visSw.ElapsedMilliseconds -lt 15000) {
            $pv = Invoke-Adb @('shell', 'pm', 'path', $Package) -TimeoutMs 10000
            if ($pv.ExitCode -eq 0 -and (Test-PackagePathPresent -Text ([string]$pv.Text))) { $visible = $true; break }
            Start-Sleep -Milliseconds 500
        }
        if (-not $visible) { throw 'package_not_visible_after_install' }
        Write-RunLog ("PACKAGE_VISIBLE ms={0}" -f $visSw.ElapsedMilliseconds)

        [void](Invoke-Adb @('shell', 'am', 'force-stop', $Package))
        $clr = Invoke-Adb @('shell', 'pm', 'clear', $Package) -TimeoutMs 30000
        Write-RunLog ("PM_CLEAR exit={0} out={1}" -f $clr.ExitCode, (Get-OutputSummary -Text $clr.Text -MaxLength 80))
        if ($clr.ExitCode -ne 0 -or ($clr.Text -notmatch '(?m)^\s*Success\s*$')) { throw 'pm_clear_failed' }

        $granted = $false
        for ($ga = 1; $ga -le 3; $ga++) {
            $g = Invoke-Adb @('shell', 'pm', 'grant', $Package, 'android.permission.POST_NOTIFICATIONS') -TimeoutMs 15000
            Start-Sleep -Milliseconds 500
            $dg = Invoke-Adb @('shell', 'dumpsys', 'package', $Package) -TimeoutMs 30000
            $gOk = [bool]((Test-GrantSuccess -Text ([string]$g.Text) -ExitCode $g.ExitCode) -and (Test-NotificationPermissionGranted -DumpText ([string]$dg.Text)))
            Write-RunLog ("GRANT_NOTIFICATION attempt={0} exit={1} granted={2} out={3}" -f $ga, $g.ExitCode, $gOk, (Get-OutputSummary -Text ([string]$g.Text) -MaxLength 100))
            if ($gOk) { $granted = $true; $script:Permissions = [ordered]@{ postNotificationsGranted = $true }; break }
            Start-Sleep -Milliseconds 300
        }
        if (-not $granted) { throw 'notification_permission_grant_failed' }

        $script:Stage = 'launch'
        $st = Invoke-Adb @('shell', 'am', 'start', '-W', '-n', ("{0}/{1}" -f $Package, $Activity)) -TimeoutMs 20000
        Save-RawEvidence -Name 'am-start.txt' -Text ([string]$st.Text)
        Write-RunLog ("AM_START exit={0} out={1}" -f $st.ExitCode, (Get-OutputSummary -Text ([string]$st.Text) -MaxLength 200))
        if (Test-AmStartFailed -Text ([string]$st.Text) -ExitCode $st.ExitCode) { throw ("am_start_failed: " + (Get-OutputSummary -Text ([string]$st.Text) -MaxLength 160)) }
        if (-not (Wait-ForAppForeground -TimeoutMs $ForegroundTimeoutMs)) { throw 'app_foreground_timeout' }
        Write-RunLog ("FOREGROUND_OK package={0} serial={1}" -f $Package, $Serial)

        $script:Stage = 'engine_ready'
        $ready = Wait-EngineReady -TimeoutMs $EngineTimeoutMs -IntervalMs 600
        $script:Resource['engineReady'] = [ordered]@{
            state = $ready.state; reason = $ready.reason; elapsedMs = $ready.elapsedMs; engineDir = [bool]$ready.engineDir
            service = [ordered]@{ present = [bool]$ready.service.present; created = [bool]$ready.service.created; foreground = [bool]$ready.service.foreground; processName = $ready.service.processName }
        }
        $script:Services = [ordered]@{
            present = [bool]$ready.service.present; created = [bool]$ready.service.created; foreground = [bool]$ready.service.foreground
            component = $ready.service.component; processName = $ready.service.processName; matchedLine = $ready.service.matchedLine
        }
        $script:Processes = @($ready.processes)
        if ($ready.state -ne 'ready') {
            Add-Failure 'engine_ready_timeout'
            throw ("engine_ready_timeout: " + $ready.reason)
        }

        $script:Stage = 'evidence'
        $noListen = Invoke-NoListenEvidence
        $script:Resource['noListen'] = [ordered]@{ listenCount = $noListen.listenCount; tcp6ListenCount = $noListen.tcp6ListenCount; noListenPass = $noListen.noListenPass; appUid = $noListen.appUid; source = [string]$noListen.source; netnsPass = [bool]$noListen.netnsPass }

        if (-not $noListen.noListenPass) {
            $reasonNow = [string]$noListen.reason
            if ([string]::IsNullOrWhiteSpace($reasonNow)) {
                if (@($noListen.failureCodes).Count -gt 0) { $reasonNow = [string]@($noListen.failureCodes)[0] }
                else { $reasonNow = 'no_listen_criteria_failed' }
            }
            $script:Reason = $reasonNow
            throw $reasonNow
        }
        if (@($script:Failures).Count -ne 0) {
            $script:Reason = [string]@($script:Failures)[0]
            throw $script:Reason
        }
        $script:Result = 'PASS'
        $script:Reason = 's01_no_listen_evidence_passed'
        $script:ExitCode = 0
        Write-RunLog ("NO_LISTEN_PASS appUid={0} source={1} tcpListen=0 tcp6Listen=0 enginePids={2} reads={3}" -f $noListen.appUid, $noListen.source, @($noListen.engine).Count, @($noListen.reads).Count)
    }
} catch {
    $msg = $_.Exception.Message
    Write-RunLog ("ERROR stage={0} message={1}" -f $script:Stage, $msg)
    if ($script:Started) {
        if ($script:Result -ne 'PASS') {
            if ((-not $script:DeviceOpsStarted) -and ($msg -notmatch '^ABORT:DEVICE_OFFLINE')) {
                $script:Result = 'ABORT'
                $script:ExitCode = 2
            } elseif ($msg -match '^ABORT:DEVICE_OFFLINE') {
                $script:Result = 'ABORT'
                $script:ExitCode = 2
            } else {
                $script:Result = 'FAIL'
                $script:ExitCode = 1
            }
            if ([string]::IsNullOrWhiteSpace($script:Reason)) { $script:Reason = ($msg -replace '\s+', ' ') }
            if ($script:Stage -ne 'summary') {
                try { Get-FailureExtras -Tag $script:Stage } catch { Write-RunLog ("failure extras threw: " + $_.Exception.Message) }
            }
        }
    } else {
        $script:Result = 'ABORT'
        $script:ExitCode = 2
        $script:Reason = ($msg -replace '\s+', ' ')
    }
    Add-Failure ($msg -replace '\s+', ' ')
} finally {
    if (-not $script:PlanOnly -and -not $HostPreflightOnly -and -not $SelfTest -and $script:Started) {
        try {
            $cleanupIssues = @(Invoke-Cleanup)
            if ($cleanupIssues.Count -gt 0) {
                if ($script:Result -eq 'PASS') { $script:Result = 'FAIL'; $script:Reason = 'cleanup_issues'; $script:ExitCode = 1 }
                elseif ($script:ExitCode -eq 0) { $script:Result = 'FAIL'; $script:Reason = 'cleanup_issues'; $script:ExitCode = 1 }
                foreach ($ci in $cleanupIssues) { Add-Failure ("cleanup:" + $ci) }
            }
        } catch {
            Write-RunLog ("cleanup threw: " + $_.Exception.Message)
            Add-Failure 'cleanup_exception'
        }
    }
    if (-not $script:PlanOnly -and -not $HostPreflightOnly -and -not $SelfTest) {
        if (($script:Result -eq 'PASS') -and ((@($script:Failures).Count -ne 0) -or ($cleanupIssues.Count -ne 0) -or (-not [bool]$script:NoListen.noListenPass))) {
            $script:Result = 'FAIL'
            $script:Reason = 'final_guard_failed'
            $script:ExitCode = 1
            if (-not [bool]$script:NoListen.noListenPass) { Add-Failure 'no_listen_not_passed' }
        }
    }
    if (-not $SelfTest) {
        try {
            $baseSummary = [ordered]@{
                result = $script:Result
                reason = $script:Reason
                timestamp = (Get-Date).ToString('o')
                serial = $Serial
                port = $Port
                portUsed = $false
                package = $Package
                realPackage = $RealPackage
                outDir = $OutDir
                stage = $script:Stage
                apk = $Apk
                apkSha256 = $script:Resource['apkSha256']
                apkSize = $script:Resource['apkSize']
                pids = $script:NoListen
                pidViews = @($script:PidViews)
                netns = $script:Netns
                processes = @($script:Processes)
                services = $script:Services
                permissions = $script:Permissions
                realPackageBaseline = $script:RealBaseline
                shellNet = $script:ShellNet
                optionalEvidence = $script:Optional
                cleanupIssues = @($cleanupIssues)
                cleanupDecision = $script:CleanupDecision
                cleanupManualRequired = [bool]$script:CleanupManualRequired
                deviceCleanupPending = [bool]$script:DeviceCleanupPending
                failures = @($script:Failures)
                resources = $script:Resource
            }
            $summary = New-ResultSummaryObject -Base $baseSummary -ScriptSha256 $ScriptSelfSha256 -ScriptPath $PSCommandPath -ScriptBytes $ScriptSelfBytes -ScriptLines $ScriptSelfLines
            [System.IO.File]::WriteAllText($ResultPath, ($summary | ConvertTo-Json -Depth 12), (New-Object System.Text.UTF8Encoding($false)))
        } catch { Write-RunLog ("result.json write failed: " + $_.Exception.Message) }
        Write-RunLog ("RESULT={0} REASON={1} EXIT={2}" -f $script:Result, $script:Reason, $script:ExitCode)
    }
}
exit $script:ExitCode
