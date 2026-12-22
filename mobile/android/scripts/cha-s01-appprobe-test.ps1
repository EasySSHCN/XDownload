#requires -Version 5.1
<#
.SYNOPSIS
  CH-A S-01 app 内探针设备脚本（仅当前 debug 候选 XDownload-Mobile-P2-s01probe-debug.apk / cn.xdownload.mobile.dev）。

.DESCRIPTION
  上一窗 shell 读 /proc/<pid>/ns/net 被 SELinux 拒（netns_proof_failed）。本脚本改为在 app 进程内（main 与 :engine）
  用 debug-only 探针采集 /proc/self/ns/net inode 与 /proc/self/net/tcp|tcp6，经 run-as 读取探针日志与原始表；
  再由 adb shell 读取 shell 自身 /proc/self/ns/net inode，要求 main == engine == shell。
  本脚本不启动 fixture-server、不调用网络服务、不建立 adb reverse；仅使用 adb 设备命令。
  流程：主机校验（APK size/SHA 取自 build/p2s01/SHA256SUMS.txt）→ 设备在线/亮屏/未锁预检 → 真实包只读基线
  （1.4.17/vc1041700）→ dev 包不在机预检 → install -r dev → pm clear → pm grant POST_NOTIFICATIONS 并回读
  → 普通启动 MainActivity → 等 dev 前台 → 多信号等引擎就绪（:engine 进程 + files/engine + EngineService 记录）
  → 用 `am start --ez xdS01NetProbe true` 触发 main 探针与 :engine 探针 → 轮询 run-as cat 两个探针日志完成
  → 读取 shell readlink /proc/self/ns/net inode → 判据：双探针读取成功、netns 三者同 inode、appUid LISTEN tcp/tcp6=0、
  otherUid 对照行存在（表完整）、result=PASS、failures=[]、cleanupIssues=[]。
  收尾（finally，在线时）：force-stop dev → KEYCODE_HOME → pm clear dev → adb uninstall cn.xdownload.mobile.dev
  → 回读 dev 不存在、xdownload 仅真实包；真实包只读核验；清理 /sdcard/xd-s01-perm.xml。
  离线记录 cleanup_manual_required（不静默放行）。
  -WhatIf：仅主机校验并打印计划，不调用 adb；exit 0。
  -HostPreflightOnly：仅主机校验，不调用 adb；exit 0。
  -SelfTest：纯函数单测，不调用 adb；exit 0 表示全部通过。

.NOTES
  运行期 run.log 只写不读；证据全部落 OutDir。退出码：0 = PASS；1 = FAIL；2 = ABORT（主机/设备预检未过）。
  本脚本不执行整表清理类 reverse 指令；未使用 reverse。
#>
param(
    [string]$Serial = '192.168.200.161:5555',
    [string]$Adb = 'adb',
    [string]$Apk = '',
    [string]$ExpectedSha256 = '',
    [int64]$ExpectedSize = 0,
    [string]$OutDir = '',
    [int]$EngineTimeoutMs = 30000,
    [int]$ProbeTimeoutMs = 20000,
    [int]$ForegroundTimeoutMs = 15000,
    [switch]$WhatIf,
    [switch]$HostPreflightOnly,
    [switch]$SelfTest
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 2.0

$DefaultApkFileName = 'XDownload-Mobile-P2-s01probe-debug.apk'
$ManifestRelPath = 'build/p2s01/SHA256SUMS.txt'
$Package = 'cn.xdownload.mobile.dev'
$RealPackage = 'cn.xdownload.mobile'
$Activity = 'cn.xdownload.mobile.MainActivity'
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
$script:DeviceOffline = $false
$script:Stage = 'preflight'
$script:Result = 'ABORT'
$script:Reason = ''
$script:ExitCode = 2
$script:Failures = @()
$script:Resource = [ordered]@{}
$script:MainProbe = [ordered]@{}
$script:EngineProbe = [ordered]@{}
$script:Trigger = [ordered]@{}
$script:ShellNetns = [ordered]@{}
$script:Netns = [ordered]@{}
$script:Gate = [ordered]@{}
$script:Processes = @()
$script:Services = [ordered]@{}
$script:Permissions = [ordered]@{}
$script:RealBaseline = [ordered]@{}
$script:CleanupDecision = ''
$script:CleanupManualRequired = $false
$script:DeviceCleanupPending = $false
$script:RunLogHeaderWritten = $false
$script:SelfTestPass = 0
$script:SelfTestFail = 0
$script:SelfTestFails = @()

function Get-ScriptSelfIdentity {
    param([string]$Path)
    $item = Get-Item -LiteralPath $Path
    $sha = (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash.ToUpperInvariant()
    $lines = @(Get-Content -LiteralPath $Path).Count
    $bytes = [int64]$item.Length
    $line = ("SCRIPT_SHA256={0} SCRIPT_BYTES={1} SCRIPT_LINES={2}" -f $sha, $bytes, $lines)
    return [pscustomobject]@{ sha256 = $sha; bytes = $bytes; lines = $lines; runLogLine = $line }
}

$script:SelfIdentity = Get-ScriptSelfIdentity -Path $PSCommandPath
$ScriptSelfSha256 = [string]$script:SelfIdentity.sha256
$ScriptSelfBytes = [int64]$script:SelfIdentity.bytes
$ScriptSelfLines = [int]$script:SelfIdentity.lines

$ScriptDir = $PSScriptRoot
$AndroidDir = Split-Path -Parent $ScriptDir
$MobileDir = Split-Path -Parent $AndroidDir
$ManifestPath = Join-Path (Join-Path $AndroidDir 'build') 'p2s01\SHA256SUMS.txt'

if ($SelfTest) {
    if ([string]::IsNullOrWhiteSpace($OutDir)) {
        $OutDir = Join-Path ([System.IO.Path]::GetTempPath()) 'xd-cha-s01-appprobe-selftest'
    }
} elseif ([string]::IsNullOrWhiteSpace($OutDir)) {
    $OutDir = Join-Path (Join-Path (Join-Path $MobileDir 'docs') 'p1\evidence') ('cha-s01-appprobe-' + (Get-Date -Format 'yyyyMMdd-HHmmss'))
}
$OutDir = [System.IO.Path]::GetFullPath($OutDir)
if (-not (Test-Path -LiteralPath $OutDir)) { New-Item -ItemType Directory -Path $OutDir -Force | Out-Null }

if ([string]::IsNullOrWhiteSpace($Apk)) {
    $Apk = Join-Path (Join-Path $AndroidDir 'build\apk') $DefaultApkFileName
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
    if (-not $script:RunLogHeaderWritten) {
        $script:RunLogHeaderWritten = $true
        $stamp = Get-Date -Format 'yyyy-MM-dd HH:mm:ss'
        Add-Content -LiteralPath $RunLog -Value ("[{0}] {1}" -f $stamp, $script:SelfIdentity.runLogLine) -Encoding UTF8
    }
    $stamp = Get-Date -Format 'yyyy-MM-dd HH:mm:ss'
    Add-Content -LiteralPath $RunLog -Value ("[{0}] {1}" -f $stamp, $Message) -Encoding UTF8
}

function Write-Preflight {
    param([string]$Text)
    Add-Content -LiteralPath $PreflightPath -Value $Text -Encoding UTF8
}

function Add-Failure {
    param([string]$Code)
    if ([string]::IsNullOrWhiteSpace($Code)) { return }
    if (@($script:Failures) -notcontains $Code) { $script:Failures = @($script:Failures) + $Code }
}

function Save-RawEvidence {
    param([string]$Name, [string]$Text)
    if ([string]::IsNullOrEmpty($Name)) { return }
    $p = Join-Path $OutDir $Name
    [System.IO.File]::WriteAllText($p, [string]$Text, (New-Object System.Text.UTF8Encoding($false)))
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
    if (($head -eq 'install') -or ($head -eq 'pull')) { return 90000 }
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
    param([string[]]$AdbArgs, [int]$TimeoutMs = 30000)
    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    $timedOut = $false
    $exitCode = -1
    $stdOut = ''
    $stdErr = ''
    $processError = ''
    $proc = $null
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
        $outTask = $proc.StandardOutput.ReadToEndAsync()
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
        try {
            if ($null -ne $outTask) {
                if ($outTask.Wait(3000)) { $stdOut = [string]$outTask.Result } else { $processError = ($processError + ' stdout_read_timeout').Trim() }
            }
        } catch { $processError = ($processError + ' stdout_read_error: ' + $_.Exception.Message).Trim() }
        try {
            if ($null -ne $errTask) {
                if ($errTask.Wait(3000)) { $stdErr = [string]$errTask.Result } else { $processError = ($processError + ' stderr_read_timeout').Trim() }
            }
        } catch { $processError = ($processError + ' stderr_read_error: ' + $_.Exception.Message).Trim() }
    } catch {
        if ($null -eq $proc) { $processError = 'process_start_error: ' + $_.Exception.Message }
        else { $processError = ($processError + ' process_error: ' + $_.Exception.Message).Trim() }
    } finally {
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

function Get-AdbDeviceOnlineState {
    param($ProbeResult, [string]$Serial = '')
    $effective = $Serial
    if ([string]::IsNullOrWhiteSpace($effective)) { $effective = [string]$script:Serial } else { $effective = $effective.Trim() }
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
    $r = Invoke-Adb -AdbArgs @('devices') -TimeoutMs $TimeoutMs
    return (Get-AdbDeviceOnlineState -ProbeResult $r -Serial $Serial)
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
    return [bool]($Text -match '(?i)(Error:|Error type|Exception|Permission Denial|unable\s+to\s+resolve\s+Intent|does not exist)')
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
    $pkg = Get-FocusPackageFromWindowDump -Text ([string]$win.Text)
    $source = 'window'
    $raw = [string]$win.Text
    if ($pkg -eq '') {
        $act = Invoke-Adb @('shell', 'dumpsys', 'activity', 'activities') -TimeoutMs 20000
        $pkg = Get-FocusPackageFromActivityDump -Text ([string]$act.Text)
        if ($pkg -ne '') { $source = 'activity' } else { $source = 'none' }
        $raw = $raw + "`r`n" + [string]$act.Text
    }
    $focusLines = @($raw -split "`n" | Where-Object { $_ -match 'mCurrentFocus|mFocusedApp|topResumedActivity|mResumedActivity' } | ForEach-Object { $_.Trim() })
    $summary = ("foreground_package={0}`r`nsource={1}`r`n{2}`r`n" -f $pkg, $source, ($focusLines -join "`r`n"))
    return [pscustomobject]@{ package = $pkg; source = $source; summary = $summary }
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
        present = [bool]$present; created = [bool]$created; foreground = [bool]$foreground
        component = $component; processName = $processName; matchedLine = $matchedLine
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
    $lastLogMs = -100000
    $serviceText = ''
    $psText = ''
    $processes = @()
    $engineDir = $false
    $serviceAssessment = Get-EngineServiceAssessment -Text ''
    $decision = $null
    while ($true) {
        $ps = Invoke-Adb @('shell', 'ps', '-A') -TimeoutMs 15000
        $psText = [string]$ps.Text
        $processes = @(Get-AppProcessesFromPs -Text $psText)
        $engineNow = @($processes | Where-Object { $_.role -eq 'engine' })
        $ed = Invoke-Adb @('shell', ("run-as {0} ls -d files/engine" -f $Package)) -TimeoutMs 10000
        $engineDir = [bool](($ed.ExitCode -eq 0) -and ($ed.Text -match '(?m)(^|/)files/engine\s*$'))
        $elapsed = [int]$sw.ElapsedMilliseconds
        if (($elapsed - $lastServiceCheckMs) -ge 1500) {
            $svc = Invoke-Adb @('shell', 'dumpsys', 'activity', 'services') -TimeoutMs 20000
            $serviceText = [string]$svc.Text
            $serviceAssessment = Get-EngineServiceAssessment -Text $serviceText
            $lastServiceCheckMs = $elapsed
        }
        $elapsed = [int]$sw.ElapsedMilliseconds
        $decision = Get-EngineReadyDecision -EnginePidPresent ($engineNow.Count -gt 0) -EngineDirPresent $engineDir -ServicePresent ([bool]$serviceAssessment.present) -ElapsedMs $elapsed -TimeoutMs $TimeoutMs -IntervalMs $IntervalMs
        if (($elapsed - $lastLogMs) -ge 2000) {
            Write-RunLog ("ENGINE_WAIT elapsedMs={0} enginePids={1} engineDir={2} servicePresent={3} serviceCreated={4} serviceForeground={5} missing={6}" -f $elapsed, $engineNow.Count, $engineDir, [bool]$serviceAssessment.present, [bool]$serviceAssessment.created, [bool]$serviceAssessment.foreground, $decision.reason)
            $lastLogMs = $elapsed
        }
        if ($decision.state -ne 'wait') { break }
        Start-Sleep -Milliseconds ([Math]::Max(1, [int]$decision.waitMs))
    }
    $sw.Stop()
    if (-not [string]::IsNullOrEmpty($psText)) { Save-RawEvidence -Name 'ps-A-engine-wait.txt' -Text $psText }
    if (-not [string]::IsNullOrEmpty($serviceText)) { Save-RawEvidence -Name 'dumpsys-activity-services-engine-wait.txt' -Text $serviceText }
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
    Save-RawEvidence -Name 'engine-ready.txt' -Text (($summaryLines -join "`r`n") + "`r`n")
    Write-RunLog ("ENGINE_READY state={0} reason={1} elapsedMs={2} engineDir={3} servicePresent={4} serviceCreated={5} serviceForeground={6}" -f $decision.state, $decision.reason, $sw.ElapsedMilliseconds, $engineDir, [bool]$serviceAssessment.present, [bool]$serviceAssessment.created, [bool]$serviceAssessment.foreground)
    return [pscustomobject]@{
        state = $decision.state; reason = $decision.reason; elapsedMs = [int]$sw.ElapsedMilliseconds
        processes = @($processes); service = $serviceAssessment; engineDir = [bool]$engineDir
        psText = $psText; serviceText = $serviceText
    }
}

function Get-AppUidFromRunAs {
    $r = Invoke-Adb @('shell', ("run-as {0} id -u" -f $Package)) -TimeoutMs 10000
    Save-RawEvidence -Name 'app-uid-runas.txt' -Text ([string]$r.Text)
    if ($r.ExitCode -eq 0) {
        $m = [regex]::Match([string]$r.Text, '(?m)^\s*(\d+)\s*$')
        if ($m.Success) {
            $uid = 0
            if ([int]::TryParse($m.Groups[1].Value, [ref]$uid)) { return $uid }
        }
    }
    return -1
}

function ConvertFrom-NetnsInode {
    param([string]$Text)
    if ([string]::IsNullOrWhiteSpace($Text)) { return '' }
    $m = [regex]::Match($Text, 'net:\[(\d+)\]')
    if ($m.Success) { return [string]$m.Groups[1].Value }
    return ''
}

function ConvertFrom-ProbeLog {
    param([string]$Text)
    $map = [ordered]@{}
    if ([string]::IsNullOrWhiteSpace($Text)) { return ,$map }
    $line = ''
    foreach ($raw in ($Text -split "`r?`n")) {
        if ($raw.Trim() -ne '') { $line = $raw.Trim(); break }
    }
    if ($line -eq '') { return ,$map }
    foreach ($tok in ($line -split '\s+')) {
        $eq = $tok.IndexOf('=')
        if ($eq -le 0) { continue }
        $k = $tok.Substring(0, $eq)
        $v = $tok.Substring($eq + 1)
        $v = $v.Replace('%0A', "`n").Replace('%0D', "`r").Replace('%09', "`t").Replace('%20', ' ').Replace('%25', '%')
        $map[$k] = $v
    }
    return ,$map
}

function ConvertFrom-ProcNetTable {
    param([string]$Text, [string]$Family = 'tcp', [int]$AppUid = 0)
    $rows = @()
    $headerOk = $false
    if (-not [string]::IsNullOrWhiteSpace($Text)) {
        foreach ($raw in ($Text -split "`r?`n")) {
            $line = [string]$raw
            if (-not $headerOk) {
                if ($line -match 'local_address\s+rem(?:ote)?_address\s+st\b') {
                    $hdr = @($line.Trim() -split '\s+')
                    $hasLocal = $false; $hasSt = $false; $hasUid = $false
                    foreach ($tok in $hdr) {
                        $t = ([string]$tok).ToLowerInvariant()
                        if ($t -eq 'local_address') { $hasLocal = $true }
                        elseif ($t -eq 'st') { $hasSt = $true }
                        elseif ($t -eq 'uid') { $hasUid = $true }
                    }
                    if ($hasLocal -and $hasSt -and $hasUid) { $headerOk = $true }
                }
                continue
            }
            $trim = $line.Trim()
            if ($trim -eq '') { continue }
            $parts = @($trim -split '\s+')
            if ($parts.Count -lt 8) { continue }
            $local = [string]$parts[1]
            $state = ([string]$parts[3]).ToUpperInvariant()
            $uidText = [string]$parts[7]
            if ($local -notmatch '^[0-9A-Fa-f]+:[0-9A-Fa-f]+$') { continue }
            if ($state -notmatch '^[0-9A-F]{2}$') { continue }
            $uid = -1
            if (-not [int]::TryParse($uidText, [ref]$uid)) { continue }
            $inode = ''
            if ($parts.Count -gt 9) { $inode = [string]$parts[9] }
            $rows += [pscustomobject]@{ family = $Family; localAddress = $local; state = $state; uid = $uid; inode = $inode; rawLine = $trim }
        }
    }
    $appRows = 0; $appListen = 0; $otherRows = 0; $otherListen = 0; $totalListen = 0
    foreach ($r in $rows) {
        $isL = ($r.state -eq '0A')
        if ($isL) { $totalListen++ }
        if ($AppUid -gt 0) {
            if ($r.uid -eq $AppUid) { $appRows++; if ($isL) { $appListen++ } }
            else { $otherRows++; if ($isL) { $otherListen++ } }
        }
    }
    return [pscustomobject]@{
        headerOk = [bool]$headerOk; family = $Family; rows = @($rows); rowCount = @($rows).Count
        appUidRows = $appRows; appUidListenCount = $appListen
        otherUidRows = $otherRows; otherUidListenCount = $otherListen; totalListenCount = $totalListen
    }
}

function Get-ProbeGateDecision {
    param($Main, $Engine, [string]$ShellInode = '', [int]$ExpectedUid = 0)
    $failures = @()
    $mainInode = ''
    $engineInode = ''
    $probes = @(
        [pscustomobject]@{ role = 'main'; map = $Main },
        [pscustomobject]@{ role = 'engine'; map = $Engine }
    )
    foreach ($p in $probes) {
        $role = [string]$p.role
        $m = $p.map
        if (($null -eq $m) -or ($m.Count -eq 0)) { $failures += ($role + '_probe_log_missing'); continue }
        if ([string]$m['proc'] -ne $role) { $failures += ($role + '_probe_role_mismatch') }
        if ([string]$m['complete'] -ne '1') { $failures += ($role + '_probe_incomplete') }
        if ([string]::IsNullOrEmpty([string]$m['netnsInode'])) { $failures += ($role + '_netns_inode_missing') }
        if ([string]$m['tcpReadOk'] -ne 'true') { $failures += ($role + '_tcp_read_failed') }
        if ([string]$m['tcp6ReadOk'] -ne 'true') { $failures += ($role + '_tcp6_read_failed') }
        if ([string]$m['tcpParseOk'] -ne 'true') { $failures += ($role + '_tcp_parse_failed') }
        if ([string]$m['tcp6ParseOk'] -ne 'true') { $failures += ($role + '_tcp6_parse_failed') }
        $v = -1
        if (-not [int]::TryParse([string]$m['listenCount'], [ref]$v)) { $failures += ($role + '_tcp_listen_count_missing') } elseif ($v -ne 0) { $failures += ($role + '_app_listen_found_tcp') }
        $v = -1
        if (-not [int]::TryParse([string]$m['tcp6ListenCount'], [ref]$v)) { $failures += ($role + '_tcp6_listen_count_missing') } elseif ($v -ne 0) { $failures += ($role + '_app_listen_found_tcp6') }
        $v = -1
        if ((-not [int]::TryParse([string]$m['otherUidRows'], [ref]$v)) -or ($v -le 0)) { $failures += ($role + '_other_uid_control_missing_tcp') }
        $v = -1
        if ((-not [int]::TryParse([string]$m['otherUidRows6'], [ref]$v)) -or ($v -le 0)) { $failures += ($role + '_other_uid_control_missing_tcp6') }
        $v = -1
        if ((-not [int]::TryParse([string]$m['appUid'], [ref]$v)) -or ($v -le 0)) { $failures += ($role + '_app_uid_invalid') } elseif (($ExpectedUid -gt 0) -and ($v -ne $ExpectedUid)) { $failures += ($role + '_app_uid_mismatch') }
        if ($role -eq 'main') { $mainInode = [string]$m['netnsInode'] } else { $engineInode = [string]$m['netnsInode'] }
    }
    $shell = ([string]$ShellInode).Trim()
    if ($shell -eq '') { $failures += 'shell_netns_inode_missing' }
    $netnsEqual = [bool](($mainInode -ne '') -and ($mainInode -eq $engineInode) -and ($mainInode -eq $shell))
    if (($shell -ne '') -and (-not $netnsEqual)) { $failures += 'netns_inode_mismatch' }
    $unique = @($failures | Select-Object -Unique)
    return [pscustomobject]@{
        pass = [bool]($unique.Count -eq 0); failures = @($unique); netnsEqual = [bool]$netnsEqual
        mainInode = $mainInode; engineInode = $engineInode; shellInode = $shell
    }
}

function ConvertFrom-ManifestLine {
    param([string]$Line)
    if ([string]::IsNullOrWhiteSpace($Line)) { return $null }
    $m = [regex]::Match($Line.Trim(), '^([0-9A-Fa-f]{64})\s+(\d+)\s+(\S.*)$')
    if (-not $m.Success) { return $null }
    $size = [int64]0
    if (-not [int64]::TryParse($m.Groups[2].Value, [ref]$size)) { return $null }
    return [pscustomobject]@{ sha256 = $m.Groups[1].Value.ToUpperInvariant(); size = $size; name = $m.Groups[3].Value.Trim() }
}

function Resolve-ExpectedApkBinding {
    param([string]$ApkPath, [string]$ManifestFilePath, [string]$ShaOverride, [int64]$SizeOverride)
    $fileName = [System.IO.Path]::GetFileName($ApkPath)
    $manifestRow = $null
    if (Test-Path -LiteralPath $ManifestFilePath) {
        foreach ($line in @(Get-Content -LiteralPath $ManifestFilePath)) {
            $trim = ([string]$line).Trim()
            if (($trim -eq '') -or $trim.StartsWith('#')) { continue }
            $row = ConvertFrom-ManifestLine -Line $trim
            if (($null -ne $row) -and ($row.name -eq $fileName)) { $manifestRow = $row; break }
        }
    }
    $sha = ''
    $size = [int64]0
    if (($ShaOverride -ne '') -or ($SizeOverride -gt 0)) {
        if (($ShaOverride -eq '') -or ($SizeOverride -le 0)) {
            if ($null -eq $manifestRow) { throw 'expected_apk_binding_missing: partial override without manifest row' }
        }
        if ($ShaOverride -ne '') { $sha = $ShaOverride.Trim().ToUpperInvariant() } elseif ($null -ne $manifestRow) { $sha = [string]$manifestRow.sha256 }
        if ($SizeOverride -gt 0) { $size = [int64]$SizeOverride } elseif ($null -ne $manifestRow) { $size = [int64]$manifestRow.size }
    } else {
        if ($null -eq $manifestRow) { throw ('expected_apk_binding_missing: manifest=' + $ManifestFilePath + ' name=' + $fileName) }
        $sha = [string]$manifestRow.sha256
        $size = [int64]$manifestRow.size
    }
    return [pscustomobject]@{ sha256 = $sha; size = $size; manifestRow = $manifestRow; manifestPath = $ManifestFilePath }
}

function Get-RunAsFileEvidence {
    param([string]$RemoteRel, [string]$LocalName)
    $r = Invoke-Adb @('shell', ("run-as {0} cat {1}" -f $Package, $RemoteRel)) -TimeoutMs 10000
    if (($r.ExitCode -eq 0) -and (-not $r.TimedOut)) {
        Save-RawEvidence -Name $LocalName -Text ([string]$r.Text)
        return $true
    }
    return $false
}

function Wait-ProbeLog {
    param([string]$Role, [string]$LogName, [int]$TimeoutMs = 20000, [int]$IntervalMs = 400)
    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    $lastRaw = ''
    $parsed = [ordered]@{}
    $lastError = ''
    $ok = $false
    while ($true) {
        $r = Invoke-Adb @('shell', ("run-as {0} cat files/{1}" -f $Package, $LogName)) -TimeoutMs 10000
        if (($r.ExitCode -eq 0) -and (-not $r.TimedOut) -and ([string]$r.Text).Trim() -ne '') {
            $lastRaw = [string]$r.Text
            $parsed = ConvertFrom-ProbeLog -Text $lastRaw
            if (($parsed.Count -gt 0) -and ([string]$parsed['complete'] -eq '1') -and ([string]$parsed['proc'] -eq $Role)) { $ok = $true; break }
        } else {
            $lastError = Get-OutputSummary -Text ([string]$r.Text) -MaxLength 160
        }
        if ($sw.ElapsedMilliseconds -ge $TimeoutMs) { break }
        Start-Sleep -Milliseconds $IntervalMs
    }
    $sw.Stop()
    Save-RawEvidence -Name ("probe-{0}-raw.txt" -f $Role) -Text $lastRaw
    return [pscustomobject]@{ ok = [bool]$ok; parsed = $parsed; raw = $lastRaw; elapsedMs = [int]$sw.ElapsedMilliseconds; lastError = $lastError }
}

function Invoke-Cleanup {
    $lines = @()
    $dev = Test-AdbDeviceOnline -Serial $Serial
    if ([bool]$dev.online) { $script:CleanupDecision = 'execute' } else { $script:CleanupDecision = 'manual_required' }
    $script:Resource['cleanupDecision'] = $script:CleanupDecision
    if ($script:CleanupDecision -ne 'execute') {
        $script:DeviceOffline = $true
        $script:Resource['deviceOffline'] = $true
        $script:Resource['cleanupDeviceSkipped'] = $true
        $script:Resource['cleanupManualRequired'] = $true
        $script:Resource['deviceCleanupPending'] = $true
        $script:CleanupManualRequired = $true
        $script:DeviceCleanupPending = $true
        $lines += ("DEVICE_OFFLINE serial={0} stage=cleanup devices={1}" -f $Serial, (($dev.text -replace '\s+', ' ').Trim()))
        $lines += ("device_online_probe serial={0} timed_out={1} exit={2}" -f $dev.serial, [bool]$dev.timedOut, $dev.exitCode)
        $lines += 'cleanup_decision=manual_required'
        $lines += 'device_cleanup_not_executed reason=DEVICE_OFFLINE'
        $lines += 'cleanup_manual_required=true'
        $lines += 'device_cleanup_pending=true'
        $lines += ("manual_cleanup_cmd=adb -s {0} shell am force-stop {1}" -f $Serial, $Package)
        $lines += ("manual_cleanup_cmd=adb -s {0} shell input keyevent KEYCODE_HOME" -f $Serial)
        $lines += ("manual_cleanup_cmd=adb -s {0} shell pm clear {1}" -f $Serial, $Package)
        $lines += ("manual_cleanup_cmd=adb -s {0} uninstall {1}" -f $Serial, $Package)
        $lines += ("manual_cleanup_cmd=adb -s {0} shell pm list packages {1}" -f $Serial, $Package)
        $lines += ("manual_cleanup_cmd=adb -s {0} shell dumpsys package {1}" -f $Serial, $RealPackage)
        $lines += ("manual_cleanup_cmd=adb -s {0} shell rm -f /sdcard/xd-s01-perm.xml" -f $Serial)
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
    $lines += 'cleanup_decision=execute'
    $lines += 'reverse_not_used=true'

    $pkBefore = Invoke-Adb @('shell', 'pm', 'path', $Package) -TimeoutMs 10000
    $devPresentBefore = [bool](Test-PackagePathPresent -Text ([string]$pkBefore.Text))
    if ($devPresentBefore) {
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
                $outOne = (($r.Text -replace '\s+', ' ').Trim())
                $lines += ("{0}_exit={1} out={2}" -f $stepNames[$i], $r.ExitCode, $outOne)
                if ($r.ExitCode -ne 0 -or $r.TimedOut) { $lines += ($stepNames[$i] + '_error') }
                if (($stepNames[$i] -eq 'pm_clear') -and ($r.Text -notmatch '(?m)^\s*Success\s*$')) { $lines += 'pm_clear_error' }
                if (($stepNames[$i] -eq 'uninstall') -and ($r.Text -notmatch '(?m)^\s*Success\s*$')) { $lines += 'uninstall_error' }
            } catch {
                $lines += ($stepNames[$i] + '_error ' + $_.Exception.Message)
            }
        }
    } else {
        $lines += 'dev_teardown_skipped reason=dev_absent'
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
            if (-not $onlyReal) { $lines += 'only_real_package=False' }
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
    return @($lines | Where-Object { $_ -match 'uninstall_error|pm_clear_error|package_present_after_uninstall=True|only_real_package=False|remaining=True|real_package_baseline_error|package_check_error|package_list_check_error|real_package_check_error|temp_cleanup_error|force_stop_error|keyevent_home_error|dev_absent_check_error' })
}

function Get-FailureExtras {
    param([string]$Tag)
    $dev = Test-AdbDeviceOnline -Serial $Serial
    if (-not $dev.online) {
        $script:DeviceOffline = $true
        Write-RunLog ("DEVICE_OFFLINE tag={0} stage=failure_evidence serial={1}" -f $Tag, $Serial)
        return
    }
    try {
        $ps = Invoke-Adb @('shell', 'ps', '-A') -TimeoutMs 15000
        Save-RawEvidence -Name ("ps-A-{0}.txt" -f $Tag) -Text ([string]$ps.Text)
    } catch { }
    try {
        $svc = Invoke-Adb @('shell', 'dumpsys', 'activity', 'services') -TimeoutMs 20000
        Save-RawEvidence -Name ("dumpsys-activity-services-{0}.txt" -f $Tag) -Text ([string]$svc.Text)
    } catch { }
    try {
        $pkg = Invoke-Adb @('shell', 'dumpsys', 'package', $Package) -TimeoutMs 30000
        Save-RawEvidence -Name ("dumpsys-package-dev-{0}.txt" -f $Tag) -Text ([string]$pkg.Text)
    } catch { }
    try {
        [void](Get-RunAsFileEvidence -RemoteRel 'files/s01-net-probe-main.log' -LocalName ("probe-main-{0}.txt" -f $Tag))
        [void](Get-RunAsFileEvidence -RemoteRel 'files/s01-net-probe-engine.log' -LocalName ("probe-engine-{0}.txt" -f $Tag))
        [void](Get-RunAsFileEvidence -RemoteRel 'files/s01-net-probe-trigger.log' -LocalName ("probe-trigger-{0}.txt" -f $Tag))
        [void](Get-RunAsFileEvidence -RemoteRel 'files/s01-net-probe-main-tcp.err.txt' -LocalName ("probe-main-tcp-err-{0}.txt" -f $Tag))
        [void](Get-RunAsFileEvidence -RemoteRel 'files/s01-net-probe-engine-tcp.err.txt' -LocalName ("probe-engine-tcp-err-{0}.txt" -f $Tag))
        [void](Get-RunAsFileEvidence -RemoteRel 'files/s01-net-probe-main-tcp6.err.txt' -LocalName ("probe-main-tcp6-err-{0}.txt" -f $Tag))
        [void](Get-RunAsFileEvidence -RemoteRel 'files/s01-net-probe-engine-tcp6.err.txt' -LocalName ("probe-engine-tcp6-err-{0}.txt" -f $Tag))
    } catch { }
    try {
        $lc = Invoke-Adb @('logcat', '-d', '-t', '1200') -TimeoutMs 15000
        Save-RawEvidence -Name ("logcat-raw-{0}.txt" -f $Tag) -Text ([string]$lc.Text)
        $sel = @($lc.Lines | Where-Object { $_ -match 'XdS01NetProbe|XdEngineService|XdEngineClient|XdEngineRepo|XdP1Harness|cn\.xdownload\.mobile|AndroidRuntime|FATAL EXCEPTION|EngineService|S01NetProbe' })
        Save-RawEvidence -Name ("logcat-{0}.txt" -f $Tag) -Text (($sel -join "`r`n") + "`r`n")
        Write-RunLog ("logcat tag={0} exit={1} matched_lines={2}" -f $Tag, $lc.ExitCode, $sel.Count)
    } catch { Write-RunLog ("logcat threw: " + $_.Exception.Message) }
}

# ------------------------------------------------------------------ SelfTest helpers

function New-SelfProbeLog {
    param(
        [string]$Role, [string]$Inode = '4026532039', [int]$Uid = 10362,
        [bool]$TcpOk = $true, [bool]$Tcp6Ok = $true, [int]$Listen = 0, [int]$Listen6 = 0,
        [int]$Other = 16, [int]$Other6 = 19, [string]$Complete = '1', [string]$Proc = '', [string]$AppUidText = ''
    )
    if ($Proc -eq '') { $Proc = $Role }
    if ($AppUidText -eq '') { $AppUidText = [string]$Uid }
    $map = [ordered]@{
        proc = $Proc; complete = $Complete; netnsInode = $Inode; appUid = $AppUidText
        tcpReadOk = ([string]$TcpOk).ToLowerInvariant(); tcpParseOk = ([string]$TcpOk).ToLowerInvariant()
        tcp6ReadOk = ([string]$Tcp6Ok).ToLowerInvariant(); tcp6ParseOk = ([string]$Tcp6Ok).ToLowerInvariant()
        listenCount = [string]$Listen; tcp6ListenCount = [string]$Listen6
        otherUidRows = [string]$Other; otherUidRows6 = [string]$Other6
    }
    return ,$map
}

function New-SelfTcpText {
    param([string]$Header, [string[]]$Rows)
    return ((@($Header) + @($Rows)) -join "`n") + "`n"
}

function Assert-SelfTest {
    param([string]$Name, [bool]$Condition, [string]$Detail = '')
    if ($Condition) { $script:SelfTestPass++; return }
    $script:SelfTestFail++
    $script:SelfTestFails += ($Name + ':' + $Detail)
    throw ('assert_failed:' + $Name + ':' + $Detail)
}

function Invoke-SelfTest {
    $script:SelfTestPass = 0
    $script:SelfTestFail = 0
    $script:SelfTestFails = @()
    $hdr = '  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode'
    $hdr6 = '  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode'
    $rListenApp = '   0: 00000000:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000 10362        0 111 1 0000000000000000 100 0 0 10 0'
    $rListenOther = '   1: 00000000:0016 00000000:0000 0A 00000000:00000000 00:00000000 00000000 1000        0 112 1 0000000000000000 100 0 0 10 0'
    $rEstabApp = '   2: 00000000:1F91 00000000:0000 01 00000000:00000000 00:00000000 00000000 10362        0 113 1 0000000000000000 100 0 0 10 0'
    $rEstabOther = '   3: 00000000:1F92 00000000:0000 08 00000000:00000000 00:00000000 00000000 5525        0 114 1 0000000000000000 100 0 0 10 0'
    $sampleTcp = New-SelfTcpText -Header $hdr -Rows @($rListenApp, $rListenOther, $rEstabApp, $rEstabOther)
    $sampleTcpNoApp = New-SelfTcpText -Header $hdr -Rows @($rListenOther, $rEstabOther, $rListenOther, $rEstabOther)
    $sampleTcp6 = New-SelfTcpText -Header $hdr6 -Rows @($rListenOther, $rListenApp)
    $manifestLine = (('A' * 64) + '  69123456  XDownload-Mobile-P2-s01probe-debug.apk')
    $factsText = "Packages:`n  Package [cn.xdownload.mobile.dev] (abc):`n    userId=10362`n    versionName=2.0.0-dev`n    versionCode=2000000`n    runtime permissions:`n      android.permission.POST_NOTIFICATIONS: granted=true"
    $winText = "  mCurrentFocus=Window{1234 u0 cn.xdownload.mobile.dev/cn.xdownload.mobile.MainActivity}`n  mFocusedApp=ActivityRecord{5678 u0 cn.xdownload.mobile.dev/.MainActivity t12}"
    $scriptPath = $PSCommandPath
    $bytes = [System.IO.File]::ReadAllBytes($scriptPath)
    $bomOk = [bool](($bytes.Length -ge 3) -and ($bytes[0] -eq 0xEF) -and ($bytes[1] -eq 0xBB) -and ($bytes[2] -eq 0xBF))
    $tokens = $null
    $parseErrors = $null
    [void][System.Management.Automation.Language.Parser]::ParseFile($scriptPath, [ref]$tokens, [ref]$parseErrors)
    $ast = [System.Management.Automation.Language.Parser]::ParseFile($scriptPath, [ref]$tokens, [ref]$parseErrors)
    $reverseCmds = @($ast.FindAll({ param($n) ($n -is [System.Management.Automation.Language.CommandAst]) -and ($n.GetCommandName() -eq 'reverse') }, $true))
    $removeAllLits = @($ast.FindAll({ param($n) ($n -is [System.Management.Automation.Language.StringConstantExpressionAst]) -and ($n.Value -eq ('--remove' + '-all')) }, $true))

    $tests = @(
        [pscustomobject]@{ name = 'netns_inode_readlink'; body = { Assert-SelfTest 'netns_inode_readlink' ((ConvertFrom-NetnsInode -Text 'net:[4026532039]') -eq '4026532039') } }
        [pscustomobject]@{ name = 'netns_inode_invalid'; body = { Assert-SelfTest 'netns_inode_invalid' (((ConvertFrom-NetnsInode -Text 'abc') -eq '') -and ((ConvertFrom-NetnsInode -Text 'stat:st_ino=1') -eq '') -and ((ConvertFrom-NetnsInode -Text '') -eq '')) } }
        [pscustomobject]@{ name = 'probe_log_encode_decode'; body = {
            $line = 'proc=main netnsRaw=net:[4026532039] err=open%20failed%20EACCES%20(x) complete=1'
            $p = ConvertFrom-ProbeLog -Text $line
            Assert-SelfTest 'probe_log_encode_decode' (([string]$p['proc'] -eq 'main') -and ([string]$p['err'] -eq 'open failed EACCES (x)') -and ([string]$p['complete'] -eq '1'))
        } }
        [pscustomobject]@{ name = 'tcp_table_counts'; body = {
            $t = ConvertFrom-ProcNetTable -Text $sampleTcp -Family 'tcp' -AppUid 10362
            Assert-SelfTest 'tcp_table_counts' (($t.headerOk) -and ($t.rowCount -eq 4) -and ($t.appUidRows -eq 2) -and ($t.appUidListenCount -eq 1) -and ($t.otherUidRows -eq 2) -and ($t.otherUidListenCount -eq 1) -and ($t.totalListenCount -eq 2))
        } }
        [pscustomobject]@{ name = 'tcp_table_no_app_rows'; body = {
            $t = ConvertFrom-ProcNetTable -Text $sampleTcpNoApp -Family 'tcp' -AppUid 10362
            Assert-SelfTest 'tcp_table_no_app_rows' (($t.headerOk) -and ($t.rowCount -eq 4) -and ($t.appUidRows -eq 0) -and ($t.appUidListenCount -eq 0) -and ($t.otherUidRows -eq 4) -and ($t.otherUidListenCount -eq 2))
        } }
        [pscustomobject]@{ name = 'tcp6_remote_address_header'; body = {
            $t = ConvertFrom-ProcNetTable -Text $sampleTcp6 -Family 'tcp6' -AppUid 10362
            Assert-SelfTest 'tcp6_remote_address_header' (($t.headerOk) -and ($t.rowCount -eq 2) -and ($t.appUidListenCount -eq 1) -and ($t.otherUidListenCount -eq 1))
        } }
        [pscustomobject]@{ name = 'tcp_table_missing_header'; body = {
            $t = ConvertFrom-ProcNetTable -Text ("garbage`n" + $rListenApp) -Family 'tcp' -AppUid 10362
            Assert-SelfTest 'tcp_table_missing_header' ((-not $t.headerOk) -and ($t.rowCount -eq 0))
        } }
        [pscustomobject]@{ name = 'tcp_table_header_only'; body = {
            $t = ConvertFrom-ProcNetTable -Text ($hdr + "`n") -Family 'tcp' -AppUid 10362
            Assert-SelfTest 'tcp_table_header_only' (($t.headerOk) -and ($t.rowCount -eq 0) -and ($t.otherUidRows -eq 0))
        } }
        [pscustomobject]@{ name = 'tcp_table_skips_malformed'; body = {
            $bad = '   9: zzzz 00000000:0000 0A 00000000:00000000 00:00000000 00000000 10362 0 1'
            $t = ConvertFrom-ProcNetTable -Text (New-SelfTcpText -Header $hdr -Rows @($rListenOther, $bad, $rEstabApp)) -Family 'tcp' -AppUid 10362
            Assert-SelfTest 'tcp_table_skips_malformed' (($t.rowCount -eq 2) -and ($t.appUidRows -eq 1) -and ($t.otherUidRows -eq 1))
        } }
        [pscustomobject]@{ name = 'gate_pass'; body = {
            $g = Get-ProbeGateDecision -Main (New-SelfProbeLog -Role 'main') -Engine (New-SelfProbeLog -Role 'engine') -ShellInode '4026532039' -ExpectedUid 10362
            Assert-SelfTest 'gate_pass' (($g.pass) -and ($g.failures.Count -eq 0) -and ($g.netnsEqual))
        } }
        [pscustomobject]@{ name = 'gate_pass_real_shape'; body = {
            $g = Get-ProbeGateDecision -Main (New-SelfProbeLog -Role 'main' -Inode '4026532039') -Engine (New-SelfProbeLog -Role 'engine' -Inode '4026532039') -ShellInode '4026532039' -ExpectedUid 10362
            Assert-SelfTest 'gate_pass_real_shape' (($g.pass) -and ([string]$script:SelfTestPass -ne ''))
        } }
        [pscustomobject]@{ name = 'gate_fail_netns_mismatch'; body = {
            $g = Get-ProbeGateDecision -Main (New-SelfProbeLog -Role 'main') -Engine (New-SelfProbeLog -Role 'engine' -Inode '4026532040') -ShellInode '4026532039' -ExpectedUid 10362
            Assert-SelfTest 'gate_fail_netns_mismatch' ((-not $g.pass) -and (-not $g.netnsEqual) -and (@($g.failures) -contains 'netns_inode_mismatch'))
        } }
        [pscustomobject]@{ name = 'gate_fail_main_inode_missing'; body = {
            $g = Get-ProbeGateDecision -Main (New-SelfProbeLog -Role 'main' -Inode '') -Engine (New-SelfProbeLog -Role 'engine') -ShellInode '4026532039' -ExpectedUid 10362
            Assert-SelfTest 'gate_fail_main_inode_missing' (@($g.failures) -contains 'main_netns_inode_missing')
        } }
        [pscustomobject]@{ name = 'gate_fail_shell_inode_missing'; body = {
            $g = Get-ProbeGateDecision -Main (New-SelfProbeLog -Role 'main') -Engine (New-SelfProbeLog -Role 'engine') -ShellInode '' -ExpectedUid 10362
            Assert-SelfTest 'gate_fail_shell_inode_missing' ((-not $g.pass) -and (@($g.failures) -contains 'shell_netns_inode_missing'))
        } }
        [pscustomobject]@{ name = 'gate_fail_app_listen_tcp'; body = {
            $g = Get-ProbeGateDecision -Main (New-SelfProbeLog -Role 'main' -Listen 1) -Engine (New-SelfProbeLog -Role 'engine') -ShellInode '4026532039' -ExpectedUid 10362
            Assert-SelfTest 'gate_fail_app_listen_tcp' (@($g.failures) -contains 'main_app_listen_found_tcp')
        } }
        [pscustomobject]@{ name = 'gate_fail_app_listen_tcp6'; body = {
            $g = Get-ProbeGateDecision -Main (New-SelfProbeLog -Role 'main') -Engine (New-SelfProbeLog -Role 'engine' -Listen6 2) -ShellInode '4026532039' -ExpectedUid 10362
            Assert-SelfTest 'gate_fail_app_listen_tcp6' (@($g.failures) -contains 'engine_app_listen_found_tcp6')
        } }
        [pscustomobject]@{ name = 'gate_fail_read_tcp'; body = {
            $g = Get-ProbeGateDecision -Main (New-SelfProbeLog -Role 'main' -TcpOk $false -Other 0) -Engine (New-SelfProbeLog -Role 'engine') -ShellInode '4026532039' -ExpectedUid 10362
            Assert-SelfTest 'gate_fail_read_tcp' ((@($g.failures) -contains 'main_tcp_read_failed') -and (@($g.failures) -contains 'main_tcp_parse_failed'))
        } }
        [pscustomobject]@{ name = 'gate_fail_read_tcp6'; body = {
            $g = Get-ProbeGateDecision -Main (New-SelfProbeLog -Role 'main') -Engine (New-SelfProbeLog -Role 'engine' -Tcp6Ok $false -Other6 0) -ShellInode '4026532039' -ExpectedUid 10362
            Assert-SelfTest 'gate_fail_read_tcp6' ((@($g.failures) -contains 'engine_tcp6_read_failed') -and (@($g.failures) -contains 'engine_other_uid_control_missing_tcp6'))
        } }
        [pscustomobject]@{ name = 'gate_fail_other_control_tcp'; body = {
            $g = Get-ProbeGateDecision -Main (New-SelfProbeLog -Role 'main' -Other 0) -Engine (New-SelfProbeLog -Role 'engine') -ShellInode '4026532039' -ExpectedUid 10362
            Assert-SelfTest 'gate_fail_other_control_tcp' (@($g.failures) -contains 'main_other_uid_control_missing_tcp')
        } }
        [pscustomobject]@{ name = 'gate_fail_other_control_tcp6'; body = {
            $g = Get-ProbeGateDecision -Main (New-SelfProbeLog -Role 'main') -Engine (New-SelfProbeLog -Role 'engine' -Other6 0) -ShellInode '4026532039' -ExpectedUid 10362
            Assert-SelfTest 'gate_fail_other_control_tcp6' (@($g.failures) -contains 'engine_other_uid_control_missing_tcp6')
        } }
        [pscustomobject]@{ name = 'gate_fail_engine_log_missing'; body = {
            $g = Get-ProbeGateDecision -Main (New-SelfProbeLog -Role 'main') -Engine ([ordered]@{}) -ShellInode '4026532039' -ExpectedUid 10362
            Assert-SelfTest 'gate_fail_engine_log_missing' (@($g.failures) -contains 'engine_probe_log_missing')
        } }
        [pscustomobject]@{ name = 'gate_fail_incomplete'; body = {
            $g = Get-ProbeGateDecision -Main (New-SelfProbeLog -Role 'main' -Complete '0') -Engine (New-SelfProbeLog -Role 'engine') -ShellInode '4026532039' -ExpectedUid 10362
            Assert-SelfTest 'gate_fail_incomplete' (@($g.failures) -contains 'main_probe_incomplete')
        } }
        [pscustomobject]@{ name = 'gate_fail_role_mismatch'; body = {
            $g = Get-ProbeGateDecision -Main (New-SelfProbeLog -Role 'main' -Proc 'engine') -Engine (New-SelfProbeLog -Role 'engine') -ShellInode '4026532039' -ExpectedUid 10362
            Assert-SelfTest 'gate_fail_role_mismatch' (@($g.failures) -contains 'main_probe_role_mismatch')
        } }
        [pscustomobject]@{ name = 'gate_fail_uid_mismatch'; body = {
            $g = Get-ProbeGateDecision -Main (New-SelfProbeLog -Role 'main') -Engine (New-SelfProbeLog -Role 'engine') -ShellInode '4026532039' -ExpectedUid 10363
            Assert-SelfTest 'gate_fail_uid_mismatch' ((@($g.failures) -contains 'main_app_uid_mismatch') -and (@($g.failures) -contains 'engine_app_uid_mismatch'))
        } }
        [pscustomobject]@{ name = 'gate_fail_uid_invalid'; body = {
            $g = Get-ProbeGateDecision -Main (New-SelfProbeLog -Role 'main' -AppUidText 'x') -Engine (New-SelfProbeLog -Role 'engine') -ShellInode '4026532039' -ExpectedUid 10362
            Assert-SelfTest 'gate_fail_uid_invalid' (@($g.failures) -contains 'main_app_uid_invalid')
        } }
        [pscustomobject]@{ name = 'gate_fail_listen_count_missing'; body = {
            $m = New-SelfProbeLog -Role 'main'
            $m.Remove('listenCount')
            $m.Remove('tcp6ListenCount')
            $g = Get-ProbeGateDecision -Main $m -Engine (New-SelfProbeLog -Role 'engine') -ShellInode '4026532039' -ExpectedUid 10362
            Assert-SelfTest 'gate_fail_listen_count_missing' ((@($g.failures) -contains 'main_tcp_listen_count_missing') -and (@($g.failures) -contains 'main_tcp6_listen_count_missing'))
        } }
        [pscustomobject]@{ name = 'manifest_line_parse'; body = {
            $row = ConvertFrom-ManifestLine -Line $manifestLine
            Assert-SelfTest 'manifest_line_parse' (($null -ne $row) -and ($row.sha256 -eq ('A' * 64)) -and ([int64]$row.size -eq 69123456) -and ($row.name -eq 'XDownload-Mobile-P2-s01probe-debug.apk'))
        } }
        [pscustomobject]@{ name = 'manifest_line_reject'; body = {
            Assert-SelfTest 'manifest_line_reject' (($null -eq (ConvertFrom-ManifestLine -Line 'not a manifest line')) -and ($null -eq (ConvertFrom-ManifestLine -Line ('zz' * 32 + ' 12 x.apk'))))
        } }
        [pscustomobject]@{ name = 'package_facts_parse'; body = {
            $f = Get-PackageFacts -Text $factsText
            Assert-SelfTest 'package_facts_parse' (($f.userId -eq 10362) -and ($f.versionName -eq '2.0.0-dev') -and ($f.versionCode -eq 2000000) -and ($f.postNotificationsGranted))
        } }
        [pscustomobject]@{ name = 'foreground_parse'; body = {
            $pkg = Get-FocusPackageFromWindowDump -Text $winText
            Assert-SelfTest 'foreground_parse' ($pkg -eq 'cn.xdownload.mobile.dev')
        } }
        [pscustomobject]@{ name = 'script_ast_parse_no_errors'; body = {
            Assert-SelfTest 'script_ast_parse_no_errors' (($parseErrors.Count -eq 0) -and ($tokens.Count -gt 0))
        } }
        [pscustomobject]@{ name = 'script_no_reverse_command'; body = {
            Assert-SelfTest 'script_no_reverse_command' (($reverseCmds.Count -eq 0) -and ($removeAllLits.Count -eq 0))
        } }
        [pscustomobject]@{ name = 'script_bom_utf8'; body = {
            Assert-SelfTest 'script_bom_utf8' $bomOk
        } }
        [pscustomobject]@{ name = 'script_self_identity'; body = {
            Assert-SelfTest 'script_self_identity' (($ScriptSelfSha256 -match '^[0-9A-F]{64}$') -and ($ScriptSelfBytes -gt 0) -and ($ScriptSelfLines -gt 0))
        } }
    )

    foreach ($t in $tests) {
        try { & $t.body } catch { }
    }
    $total = $script:SelfTestPass + $script:SelfTestFail
    $verdict = 'PASS'
    if ($script:SelfTestFail -gt 0) { $verdict = 'FAIL' }
    Write-Host ("SELFTEST result={0} pass={1} fail={2} total={3}" -f $verdict, $script:SelfTestPass, $script:SelfTestFail, $total)
    if ($script:SelfTestFail -gt 0) { Write-Host ("SELFTEST failures=" + ($script:SelfTestFails -join ',')) }
    if ($verdict -eq 'PASS') { return 0 }
    return 1
}

if ($SelfTest) {
    $selfCode = Invoke-SelfTest
    exit $selfCode
}

# ------------------------------------------------------------------ main flow

$cleanupIssues = @()
try {
    Write-RunLog ("start outDir={0} serial={1} package={2}" -f $OutDir, $Serial, $Package)
    if ($Package -ne 'cn.xdownload.mobile.dev') { throw 'package_guard_mismatch' }
    if ([string]::IsNullOrWhiteSpace($Serial)) { throw 'serial_empty' }
    if ($EngineTimeoutMs -lt 3000 -or $EngineTimeoutMs -gt 120000) { throw ("engine_timeout_invalid: " + $EngineTimeoutMs) }
    if ($ProbeTimeoutMs -lt 3000 -or $ProbeTimeoutMs -gt 120000) { throw ("probe_timeout_invalid: " + $ProbeTimeoutMs) }
    if ($ForegroundTimeoutMs -lt 3000 -or $ForegroundTimeoutMs -gt 60000) { throw ("foreground_timeout_invalid: " + $ForegroundTimeoutMs) }
    if (-not (Test-Path -LiteralPath $Apk)) { throw ("apk_missing: " + $Apk) }

    $binding = Resolve-ExpectedApkBinding -ApkPath $Apk -ManifestFilePath $ManifestPath -ShaOverride $ExpectedSha256 -SizeOverride $ExpectedSize
    if ([string]::IsNullOrWhiteSpace($binding.sha256) -or ($binding.sha256 -notmatch '^[0-9A-F]{64}$')) { throw 'expected_sha256_format_invalid' }
    if ([int64]$binding.size -le 0) { throw 'expected_size_invalid' }
    $apkItem = Get-Item -LiteralPath $Apk
    if ([int64]$apkItem.Length -ne [int64]$binding.size) { throw ("apk_size_mismatch: file=" + $apkItem.Length + " expected=" + $binding.size) }
    $apkSha = (Get-FileHash -LiteralPath $Apk -Algorithm SHA256).Hash.ToUpperInvariant()
    if ($apkSha -ne $binding.sha256) { throw ("apk_sha_mismatch: file=" + $apkSha + " expected=" + $binding.sha256) }
    Write-RunLog ("apk ok name={0} size={1} sha256={2} binding={3}" -f $apkItem.Name, $apkItem.Length, $apkSha, $binding.manifestPath)
    $script:Resource['apk'] = $Apk
    $script:Resource['apkSha256'] = $apkSha
    $script:Resource['apkSize'] = [int64]$apkItem.Length
    $script:Resource['scriptSha256'] = $ScriptSelfSha256
    $script:Resource['scriptPath'] = $PSCommandPath
    $script:Resource['scriptBytes'] = $ScriptSelfBytes
    $script:Resource['scriptLines'] = $ScriptSelfLines
    $script:Resource['runLog'] = $RunLog

    if ($script:PlanOnly) {
        Write-RunLog "[WhatIf] host-side validation passed; no device action executed"
        Write-RunLog ("[WhatIf] device precheck: adb -s {0} devices; awake/unlocked; real {1} read-only baseline 1.4.17/vc1041700; dev {2} absent" -f $Serial, $RealPackage, $Package)
        Write-RunLog ("[WhatIf] install: adb -s {0} install -r {1}; pm clear {2}; pm grant POST_NOTIFICATIONS (readback granted=true)" -f $Serial, $Apk, $Package)
        Write-RunLog ("[WhatIf] launch: am start -W -n {0}/{1}; wait foreground; engine ready (:engine pid + files/engine + EngineService) <= {2}ms" -f $Package, $Activity, $EngineTimeoutMs)
        Write-RunLog ("[WhatIf] probe: am start -W -n {0}/{1} --ez xdS01NetProbe true; poll run-as cat files/s01-net-probe-main.log and files/s01-net-probe-engine.log until complete=1 (<= {2}ms each)" -f $Package, $Activity, $ProbeTimeoutMs)
        Write-RunLog "[WhatIf] shell: adb shell readlink /proc/self/ns/net (fallback ls -l) parse net:[inode]"
        Write-RunLog "[WhatIf] PASS: main+engine probes complete, tcp/tcp6 read+parse ok, main netns inode == engine inode == shell inode, appUid LISTEN tcp=0 tcp6=0, otherUid control rows present in both tables, failures=[] cleanupIssues=[]"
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
        if (Test-PackagePathPresent -Text ([string]$devPathBefore.Text)) { throw 'dev_package_already_present' }
        Write-Preflight 'dev_package_absent_before_install=true'

        $script:Stage = 'install'
        $script:DeviceOpsStarted = $true
        $inst = Invoke-Adb @('install', '-r', $Apk) -TimeoutMs 90000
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
        $devDump = Invoke-Adb @('shell', 'dumpsys', 'package', $Package) -TimeoutMs 30000
        Save-RawEvidence -Name 'dumpsys-package-dev.txt' -Text ([string]$devDump.Text)
        $devFacts = Get-PackageFacts -Text ([string]$devDump.Text)
        $uidRunAs = Get-AppUidFromRunAs
        $uidDump = [int]$devFacts.userId
        $appUid = $uidRunAs
        if ($appUid -le 0) { $appUid = $uidDump }
        if (($uidRunAs -gt 0) -and ($uidDump -gt 0) -and ($uidRunAs -ne $uidDump)) {
            Add-Failure 'app_uid_source_mismatch'
            Write-RunLog ("APP_UID_MISMATCH runAs={0} dumpsys={1}" -f $uidRunAs, $uidDump)
        }
        Write-RunLog ("APP_UID runAs={0} dumpsys={1} used={2}" -f $uidRunAs, $uidDump, $appUid)
        $script:Permissions['versionName'] = $devFacts.versionName
        $script:Permissions['versionCode'] = $devFacts.versionCode
        $script:Permissions['userId'] = $devFacts.userId

        $script:Stage = 'launch'
        $st = Invoke-Adb @('shell', 'am', 'start', '-W', '-n', ("{0}/{1}" -f $Package, $Activity)) -TimeoutMs 20000
        Save-RawEvidence -Name 'am-start.txt' -Text ([string]$st.Text)
        Write-RunLog ("AM_START exit={0} out={1}" -f $st.ExitCode, (Get-OutputSummary -Text ([string]$st.Text) -MaxLength 200))
        if (Test-AmStartFailed -Text ([string]$st.Text) -ExitCode $st.ExitCode) { throw ("am_start_failed: " + (Get-OutputSummary -Text ([string]$st.Text) -MaxLength 160)) }
        $fgOk = $false
        $fgSw = [System.Diagnostics.Stopwatch]::StartNew()
        $lastFg = $null
        while ($fgSw.ElapsedMilliseconds -lt $ForegroundTimeoutMs) {
            $lastFg = Get-ForegroundState
            if ($lastFg.package -eq $Package) { $fgOk = $true; break }
            Start-Sleep -Milliseconds 500
        }
        Save-RawEvidence -Name 'foreground-launch.txt' -Text ([string]$lastFg.summary)
        if (-not $fgOk) { throw ("app_foreground_timeout: " + [string]$lastFg.package) }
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

        $script:Stage = 'probe'
        $trig = Invoke-Adb @('shell', 'am', 'start', '-W', '-n', ("{0}/{1}" -f $Package, $Activity), '--ez', 'xdS01NetProbe', 'true') -TimeoutMs 20000
        Save-RawEvidence -Name 'am-start-probe-trigger.txt' -Text ([string]$trig.Text)
        Write-RunLog ("PROBE_TRIGGER exit={0} out={1}" -f $trig.ExitCode, (Get-OutputSummary -Text ([string]$trig.Text) -MaxLength 200))
        if (Test-AmStartFailed -Text ([string]$trig.Text) -ExitCode $trig.ExitCode) { Add-Failure 'probe_trigger_failed' }
        $fgAfterTrig = Get-ForegroundState
        Save-RawEvidence -Name 'foreground-probe-trigger.txt' -Text ([string]$fgAfterTrig.summary)
        if ($fgAfterTrig.package -ne $Package) { Write-RunLog ("PROBE_TRIGGER_NOTE foreground={0} expected={1}" -f $fgAfterTrig.package, $Package) }

        $mainWait = Wait-ProbeLog -Role 'main' -LogName 's01-net-probe-main.log' -TimeoutMs $ProbeTimeoutMs -IntervalMs 400
        $script:MainProbe = [ordered]@{ ok = [bool]$mainWait.ok; rawFile = 'probe-main-raw.txt'; elapsedMs = $mainWait.elapsedMs; lastError = $mainWait.lastError; parsed = $mainWait.parsed }
        if (-not $mainWait.ok) {
            Add-Failure 'main_probe_log_timeout'
            Write-RunLog ("PROBE_MAIN_NOT_OK elapsedMs={0} lastError={1}" -f $mainWait.elapsedMs, $mainWait.lastError)
        }
        $engWait = Wait-ProbeLog -Role 'engine' -LogName 's01-net-probe-engine.log' -TimeoutMs $ProbeTimeoutMs -IntervalMs 400
        $script:EngineProbe = [ordered]@{ ok = [bool]$engWait.ok; rawFile = 'probe-engine-raw.txt'; elapsedMs = $engWait.elapsedMs; lastError = $engWait.lastError; parsed = $engWait.parsed }
        if (-not $engWait.ok) {
            Add-Failure 'engine_probe_log_timeout'
            Write-RunLog ("PROBE_ENGINE_NOT_OK elapsedMs={0} lastError={1}" -f $engWait.elapsedMs, $engWait.lastError)
        }
        $trigLog = Invoke-Adb @('shell', ("run-as {0} cat files/s01-net-probe-trigger.log" -f $Package)) -TimeoutMs 10000
        if ($trigLog.ExitCode -eq 0) {
            Save-RawEvidence -Name 'probe-trigger-raw.txt' -Text ([string]$trigLog.Text)
            $script:Trigger = [ordered]@{ rawFile = 'probe-trigger-raw.txt'; parsed = (ConvertFrom-ProbeLog -Text ([string]$trigLog.Text)) }
            Write-RunLog ("PROBE_TRIGGER_LOG " + (Get-OutputSummary -Text ([string]$trigLog.Text) -MaxLength 200))
        } else {
            $script:Trigger = [ordered]@{ rawFile = ''; parsed = [ordered]@{}; lastError = (Get-OutputSummary -Text ([string]$trigLog.Text) -MaxLength 120) }
        }

        [void](Get-RunAsFileEvidence -RemoteRel 'files/s01-net-probe-main-tcp.txt' -LocalName 'probe-main-tcp.txt')
        [void](Get-RunAsFileEvidence -RemoteRel 'files/s01-net-probe-main-tcp6.txt' -LocalName 'probe-main-tcp6.txt')
        [void](Get-RunAsFileEvidence -RemoteRel 'files/s01-net-probe-engine-tcp.txt' -LocalName 'probe-engine-tcp.txt')
        [void](Get-RunAsFileEvidence -RemoteRel 'files/s01-net-probe-engine-tcp6.txt' -LocalName 'probe-engine-tcp6.txt')
        foreach ($errName in @('s01-net-probe-main-tcp.err.txt', 's01-net-probe-main-tcp6.err.txt', 's01-net-probe-engine-tcp.err.txt', 's01-net-probe-engine-tcp6.err.txt')) {
            [void](Get-RunAsFileEvidence -RemoteRel ('files/' + $errName) -LocalName ('probe-' + $errName))
        }

        $psNow = Invoke-Adb @('shell', 'ps', '-A') -TimeoutMs 15000
        Save-RawEvidence -Name 'ps-A-probe.txt' -Text ([string]$psNow.Text)
        $procsNow = @(Get-AppProcessesFromPs -Text ([string]$psNow.Text))
        Save-RawEvidence -Name 'processes-probe.txt' -Text ((@($procsNow | ForEach-Object { ("{0}:{1}:{2}" -f $_.role, $_.name, $_.pid) }) -join "`r`n") + "`r`n")
        $svcNow = Invoke-Adb @('shell', 'dumpsys', 'activity', 'services') -TimeoutMs 20000
        Save-RawEvidence -Name 'dumpsys-activity-services.txt' -Text ([string]$svcNow.Text)

        $shellRead = Invoke-Adb @('shell', 'readlink', '/proc/self/ns/net') -TimeoutMs 10000
        Save-RawEvidence -Name 'netns-shell.txt' -Text ([string]$shellRead.Text)
        $shellMethod = 'readlink'
        $shellInode = ConvertFrom-NetnsInode -Text ([string]$shellRead.Text)
        if (($shellInode -eq '') -and (($shellRead.ExitCode -ne 0) -or ([string]$shellRead.Text).Trim() -eq '')) {
            $shellLs = Invoke-Adb @('shell', 'ls', '-l', '/proc/self/ns/net') -TimeoutMs 10000
            Save-RawEvidence -Name 'netns-shell-ls.txt' -Text ([string]$shellLs.Text)
            $shellInode = ConvertFrom-NetnsInode -Text ([string]$shellLs.Text)
            $shellMethod = 'ls_l'
            if ($shellInode -ne '') { $shellRead = $shellLs }
        }
        $script:ShellNetns = [ordered]@{ raw = [string]$shellRead.Text; inode = $shellInode; method = $shellMethod; exitCode = [int]$shellRead.ExitCode; timedOut = [bool]$shellRead.TimedOut }
        Write-RunLog ("SHELL_NETNS inode={0} method={1} exit={2}" -f $shellInode, $shellMethod, $shellRead.ExitCode)

        if ($appUid -le 0) { Add-Failure 'app_uid_unavailable' }
        $gate = Get-ProbeGateDecision -Main $mainWait.parsed -Engine $engWait.parsed -ShellInode $shellInode -ExpectedUid $appUid
        foreach ($gf in @($gate.failures)) { Add-Failure ([string]$gf) }
        $script:Gate = [ordered]@{
            pass = [bool]$gate.pass; failures = @($gate.failures); proxyExpectedUid = $appUid
        }
        $script:Netns = [ordered]@{
            mainInode = $gate.mainInode; engineInode = $gate.engineInode; shellInode = $gate.shellInode
            equal = [bool]$gate.netnsEqual; mainEqualShell = [bool](($gate.mainInode -ne '') -and ($gate.mainInode -eq $gate.shellInode))
            engineEqualShell = [bool](($gate.engineInode -ne '') -and ($gate.engineInode -eq $gate.shellInode))
        }
        Write-RunLog ("GATE pass={0} netnsEqual={1} mainInode={2} engineInode={3} shellInode={4} failures={5}" -f [bool]$gate.pass, [bool]$gate.netnsEqual, $gate.mainInode, $gate.engineInode, $gate.shellInode, (@($gate.failures) -join ','))

        if (@($script:Failures).Count -ne 0) {
            $script:Reason = [string]@($script:Failures)[0]
            throw $script:Reason
        }
        if (-not $gate.pass) {
            $script:Reason = 'probe_gate_failed'
            throw 'probe_gate_failed'
        }
        $script:Result = 'PASS'
        $script:Reason = 's01_app_probe_passed'
        $script:ExitCode = 0
        Write-RunLog ("APP_PROBE_PASS appUid={0} mainInode={1} engineInode={2} shellInode={3}" -f $appUid, $gate.mainInode, $gate.engineInode, $gate.shellInode)
    }
} catch {
    $msg = $_.Exception.Message
    Write-RunLog ("ERROR stage={0} message={1}" -f $script:Stage, $msg)
    if ($script:Started) {
        if ($script:Result -ne 'PASS') {
            if ((-not $script:DeviceOpsStarted) -or ($msg -match '^ABORT:DEVICE_OFFLINE')) {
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
        if (($script:Result -eq 'PASS') -and ((@($script:Failures).Count -ne 0) -or ($cleanupIssues.Count -ne 0) -or (-not [bool]$script:Gate.pass))) {
            $script:Result = 'FAIL'
            $script:Reason = 'final_guard_failed'
            $script:ExitCode = 1
            if (-not [bool]$script:Gate.pass) { Add-Failure 'probe_gate_not_passed' }
        }
    }
    if (-not $SelfTest) {
        try {
            $baseSummary = [ordered]@{
                result = $script:Result
                reason = $script:Reason
                timestamp = (Get-Date).ToString('o')
                serial = $Serial
                package = $Package
                realPackage = $RealPackage
                outDir = $OutDir
                stage = $script:Stage
                apk = $Apk
                apkSha256 = $script:Resource['apkSha256']
                apkSize = $script:Resource['apkSize']
                mainProbe = $script:MainProbe
                engineProbe = $script:EngineProbe
                probeTrigger = $script:Trigger
                shellNetns = $script:ShellNetns
                netns = $script:Netns
                gate = $script:Gate
                processes = @($script:Processes)
                services = $script:Services
                permissions = $script:Permissions
                realPackageBaseline = $script:RealBaseline
                cleanupIssues = @($cleanupIssues)
                cleanupDecision = $script:CleanupDecision
                cleanupManualRequired = [bool]$script:CleanupManualRequired
                deviceCleanupPending = [bool]$script:DeviceCleanupPending
                failures = @($script:Failures)
                resources = $script:Resource
            }
            $summary = [ordered]@{
                scriptSha256 = $ScriptSelfSha256
                scriptPath = $PSCommandPath
                scriptBytes = $ScriptSelfBytes
                scriptLines = $ScriptSelfLines
            }
            foreach ($k in @($baseSummary.Keys)) { $summary[$k] = $baseSummary[$k] }
            [System.IO.File]::WriteAllText($ResultPath, ($summary | ConvertTo-Json -Depth 14), (New-Object System.Text.UTF8Encoding($false)))
        } catch { Write-RunLog ("result.json write failed: " + $_.Exception.Message) }
        Write-RunLog ("RESULT={0} REASON={1} EXIT={2}" -f $script:Result, $script:Reason, $script:ExitCode)
    }
}
exit $script:ExitCode
