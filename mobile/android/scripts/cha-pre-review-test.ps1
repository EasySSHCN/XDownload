#requires -Version 5.1
<#
.SYNOPSIS
  CH-A 复审前短窗脚本（E-04 Android UI 直接点击验证 + H-03 旧明文迁移/重新 add 设备侧验证），debug 包 cn.xdownload.mobile.dev。
  受测 APK：build/apk/XDownload-Mobile-P2-e04ui-legacy-fix-debug.apk（含 xdE04UiProbe / xdLegacyResume / xdUiOpenNewTask / xdP1Url 调试探针）。

.DESCRIPTION
  流程：主机校验（APK SHA/包名、参数）→ 设备在线/解锁预检 → 启动 fixture-server（仅 127.0.0.1:<Port>）→
  adb reverse 仅本端口 → 安装 dev APK → pm clear → 通知权限授权回读 →
  A. E-04 Android UI 直接点击（独立 try 分段，失败不跳过后续 B 段；Compose 控件真实点击，所有 input 前断言前台包名）：
     A1 设置页 defaultTargetRef：底部「我的」→ 设置「下载」→ 默认保存位置卡片 → 选项文本节点 bounds 中心 input tap
         「公共下载目录（Download/XDownload）」→ xdE04UiProbe 读 settings.get 回读 default_target_ref=mediastore:downloads（硬判据）→
         点击「应用私有」→ 回读 private；dump 的 checkable/checked 仅记录为辅助信息（Compose 实测可能为 unknown），不作门槛/判据。
     A2 冲突 ask 三选一弹窗：run-as 写入 1 字节占位文件 files/downloads/e04ui-conflict.bin →
         调试导航入口 xdUiOpenNewTask 打开真实 NewTaskSheet（预填 http://127.0.0.1:<Port>/files/e04ui-conflict.bin?size=4096&seed=12）→
         点击「询问」chip → 点击「添加任务」→ 轮询 dump 到弹窗「目标文件已存在」→ 点击弹窗「重命名」→
         轮询 xdE04UiProbe 任务列表到 e04ui-conflict (1).bin 为 completed（name/rel_path URL 解码、completed==total==4096、error=-）→ run-as 校验原占位文件内容/大小保留、新文件 4096 字节 →
         再次打开 sheet+询问+添加 → 弹窗点「取消」→ 断言弹窗消失、sheet 仍在、任务数不变、无 (2) 文件。
  B. H-03 旧明文迁移与重新 add（独立 try 分段）：
     pm clear → run-as 写入 legacy tasks.json（含 headers/proxy 明文、无 headers_ref/proxy_ref、state=paused）与 tasks.json.bak1 →
     记录原文件 → 普通启动 app → 轮询 tasks.json 到明文清除且任务行仍在（paused、无 headers/proxy/ref 键）→
     检查备份链（bak 若存在须清白；实现会清除轮换备份）→ 触发 xdLegacyResume <taskId> →
     轮询 files/legacy-probe.log：解析 result.results[0]（ok=false + error.code 才取码；item ok=true 才为 code=OK；
     顶层 ok=true 不等于成功），要求 code=E_STATE 且 detail/raw 含 older engine version →
     再读 tasks.json 确认明文仍无、行仍在 → force-stop → run-as 删除 files/p1-chain.log →
     am start --es xdP1Url '<url>'（URL 经 POSIX 单引号转义，避免设备 sh 在 & 处截断；默认 private）→
     轮询 files/p1-chain.log 至末行 PASS completed 6291456（≤100s；每行 8 列、completed 单调、paused-frozen 冻结 ≥2s、resumed）→ 记录 reAddPass=true。
  两段各自记录 status/failures，最终 verdict 任一失败=FAIL；固定收尾始终执行。
  固定收尾（无论成败）：停 fixture、仅 reverse --remove tcp:<Port>、force-stop、KEYCODE_HOME、pm clear、
  adb uninstall cn.xdownload.mobile.dev、核对 pm list packages 仅真实包 cn.xdownload.mobile（真实包零操作）。
  -WhatIf：仅主机校验并打印计划，不启动服务/不调用 adb。
  -HostPreflightOnly：主机预检子集（APK/参数校验 + fixture-server /healthz + 冲突与 legacy 夹具内容读取 + 运行中共享读 fixture.log），
  之后停 fixture；不调用 adb。
  -SelfTest：纯函数单测（解析/定位/tasks.json/探针日志/权限弹窗/adb 超时/在线判定等）。

.NOTES
  退出码：0 = PASS 且收尾成功；1 = FAIL；2 = ABORT（参数/主机校验/设备预检未过）。
  真机通道审批与 coord_release 由窗口 runner 负责，本脚本不调用 coord。
#>
param(
    [string]$Serial = '192.168.200.161:5555',
    [int]$Port = 18771,
    [string]$Apk = '',
    [string]$OutDir = '',
    [string]$ExpectedSha256 = '',
    [int]$EngineTimeoutMs = 25000,
    [int]$UiTimeoutMs = 12000,
    [int]$TaskDoneTimeoutMs = 30000,
    [int]$ReAddTimeoutMs = 100000,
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
$PermDumpRemote = '/sdcard/xd-perm.xml'
$UiDumpRemote = '/sdcard/xd-e04-ui.xml'

# H-03 legacy 明文夹具（占位值，非真实密钥）
$LegacyTaskId = 'e04a1e6ac0000001'
$LegacyHeaderName = 'X-Legacy-Placeholder'
$LegacyHeaderValue = 'legacy-plaintext-e04ui-header-7f3a'
$LegacyProxyPass = 'legacy-plaintext-e04ui-proxy-7f3a'
$LegacyDir = '/data/user/0/cn.xdownload.mobile.dev/files/downloads'
$TasksJsonRelFile = 'files/engine/db/tasks.json'
$TasksBak1RelFile = 'files/engine/db/tasks.json.bak1'
$DbDirRel = 'files/engine/db'
$E04ProbeRelFile = 'files/e04ui-probe.log'
$LegacyProbeRelFile = 'files/legacy-probe.log'

# E-04 冲突 ask 夹具
$ConflictFileName = 'e04ui-conflict.bin'
$ConflictRenamed = 'e04ui-conflict (1).bin'
$ConflictSize = 4096
$ConflictSeed = 12
$LegacySize = 65536
$LegacySeed = 11

# H-03 重新 add（P1ChainHarness 现成链路）
$ReAddFileName = 'p1-chain.bin'
$ReAddSize = 6291456
$ReAddSeed = 7
$ReAddThrottleBps = 524288
$ReAddLogRelFile = 'files/p1-chain.log'

# UI 文案（zh-CN；与 res/values/strings.xml 对齐）
$TxtNavMine = '我的'
$TxtSettingsDownload = '下载'
$TxtDefaultTargetTitle = '默认保存位置'
$TxtOptionPrivate = '应用私有'
$TxtOptionPublic = '公共下载目录（Download/XDownload）'
$TxtNewTaskTitle = '新建下载'
$TxtChipAsk = '询问'
$TxtChipRename = '重命名'
$TxtChipOverwrite = '覆盖'
$TxtChipSkip = '跳过'
$TxtBtnAdd = '添加任务'
$TxtCancel = '取消'
$TxtDialogTitle = '目标文件已存在'
$TxtDialogMessage = '请选择处理方式：重命名、覆盖或跳过。'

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
$script:Legacy = [ordered]@{
    status = 'NOT_RUN'; failures = @()
    legacyScrub = 'NOT_RUN'; legacyBackupClean = 'NOT_RUN'; legacyRowPreserved = 'NOT_RUN'; legacyResumeEState = 'NOT_RUN'; reAddPass = 'NOT_RUN'
    seedTaskId = $LegacyTaskId; seedUrl = ''; probeRawCode = ''; probeRawStatus = ''; probeEnvOk = ''; probeDetail = ''
    reAddUrl = ''; reAddTaskId = ''; reAddKey = ''
}
$script:E04 = [ordered]@{
    status = 'NOT_RUN'; failures = @()
    settingsTargetUiPublic = 'NOT_RUN'; settingsTargetUiPrivate = 'NOT_RUN'
    askDialogShown = 'NOT_RUN'; askRenameTaskDone = 'NOT_RUN'; askRenameFileBehavior = 'NOT_RUN'; askCancelNoSubmit = 'NOT_RUN'
    conflictUrl = ''; renamedFileName = $ConflictRenamed; renamedTaskId = ''; preCancelTaskCount = ''
}

$ScriptDir = $PSScriptRoot
$AndroidDir = Split-Path -Parent $ScriptDir
$MobileDir = Split-Path -Parent $AndroidDir
$RepoRoot = Split-Path -Parent $MobileDir
$ServerScript = Join-Path (Join-Path $MobileDir 'tools') 'fixture-server\server.mjs'
$FixtureRoot = Join-Path (Join-Path $MobileDir 'contracts') 'examples'
$SumsPathE04 = Join-Path (Join-Path (Join-Path $AndroidDir 'build') 'e04ui-fix') 'SHA256SUMS.txt'

if ([string]::IsNullOrWhiteSpace($OutDir)) {
    if ($SelfTest) {
        $OutDir = Join-Path ([System.IO.Path]::GetTempPath()) 'xd-cha-prereview-selftest'
    } else {
        $OutDir = Join-Path (Join-Path (Join-Path $MobileDir 'docs') 'p1\evidence') ('cha-prereview-' + (Get-Date -Format 'yyyyMMdd-HHmmss'))
    }
}
$OutDir = [System.IO.Path]::GetFullPath($OutDir)
if (-not (Test-Path -LiteralPath $OutDir)) { New-Item -ItemType Directory -Path $OutDir -Force | Out-Null }
if ([string]::IsNullOrWhiteSpace($Apk)) {
    $Apk = Join-Path (Join-Path (Join-Path $AndroidDir 'build') 'apk') 'XDownload-Mobile-P2-e04ui-legacy-fix-debug.apk'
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

$ConflictUrl = ("http://127.0.0.1:{0}/files/{1}?size={2}&seed={3}" -f $Port, $ConflictFileName, $ConflictSize, $ConflictSeed)
$LegacyUrl = ("http://127.0.0.1:{0}/files/e04ui-legacy.bin?size={1}&seed={2}" -f $Port, $LegacySize, $LegacySeed)
$LegacyProxyValue = ("http://legacy-user:{0}@127.0.0.1:{1}" -f $LegacyProxyPass, $Port)
$ReAddUrl = ("http://127.0.0.1:{0}/files/{1}?size={2}&seed={3}&throttleBps={4}" -f $Port, $ReAddFileName, $ReAddSize, $ReAddSeed, $ReAddThrottleBps)
$script:Legacy.seedUrl = $LegacyUrl
$script:Legacy.reAddUrl = $ReAddUrl
$script:E04.conflictUrl = $ConflictUrl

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
    param([string]$Group, [string]$Name, [bool]$Ok, [string]$Reason = '')
    $target = $null
    if ($Group -eq 'legacy') { $target = $script:Legacy }
    elseif ($Group -eq 'e04ui') { $target = $script:E04 }
    if ($null -eq $target) { return }
    if ($Ok) { $target[$Name] = 'PASS'; return }
    $target[$Name] = 'FAIL'
    $why = $Name + '_failed'
    if (-not [string]::IsNullOrWhiteSpace($Reason)) { $why = $Name + ':' + $Reason }
    if (-not (@($target.failures) -contains $why)) { $target.failures = @(@($target.failures) + $why) }
    Add-Failure $why
}

# ===================== 基础工具（自 cha-w3-test.ps1 复用） =====================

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

# adb shell 会把参数拼成一条命令交给设备 sh；含 & ? 括号等的值必须整体单引号包裹（内部单引号转义为 '\''）。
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

function Test-NotificationPermissionGranted {
    param([string]$DumpText)
    if ([string]::IsNullOrWhiteSpace($DumpText)) { return $false }
    return [bool]($DumpText -match 'POST_NOTIFICATIONS:\s*granted=true')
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

# ===================== 前台断言与权限弹窗 =====================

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

function Test-BoundsContainsPoint {
    param($Rect, [int]$X, [int]$Y)
    if ($null -eq $Rect) { return $false }
    return [bool](($X -ge $Rect.Left) -and ($X -le $Rect.Right) -and ($Y -ge $Rect.Top) -and ($Y -le $Rect.Bottom))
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

# 每次 input 前调用：前台包名必须为 dev 包；若为 permissioncontroller 则走既有弹窗点击逻辑后重试；其余一律不点击。
function Assert-ForegroundDev {
    param([int]$Retries = 2)
    $lastPkg = ''
    for ($i = 0; $i -le $Retries; $i++) {
        $fg = Get-ForegroundState
        $lastPkg = $fg.Package
        if ($fg.Package -eq $Package) { return [pscustomobject]@{ Ok = $true; Package = $fg.Package } }
        if ($fg.Package -eq $PermissionControllerPackage) {
            [void](Invoke-PermissionDialogStep -TimeoutMs 4000 -PollMs 400 -MaxAttempts 2)
            continue
        }
        Start-Sleep -Milliseconds 400
    }
    return [pscustomobject]@{ Ok = $false; Package = $lastPkg }
}

function Invoke-SafeTap {
    param([int]$X, [int]$Y, [string]$Label)
    $fg = Assert-ForegroundDev
    if (-not $fg.Ok) { throw ("foreground_assert_failed label={0} focus={1}" -f $Label, $fg.Package) }
    $r = Invoke-Adb @('shell', 'input', 'tap', ("{0}" -f $X), ("{0}" -f $Y)) -TimeoutMs 10000
    Write-RunLog ("UI_TAP label={0} x={1} y={2} focus={3} exit={4}" -f $Label, $X, $Y, $fg.Package, $r.ExitCode)
    if ($r.ExitCode -ne 0) { throw ("tap_failed label={0} exit={1}" -f $Label, $r.ExitCode) }
    Start-Sleep -Milliseconds 350
}

function Invoke-SafeSwipe {
    param([int]$X1, [int]$Y1, [int]$X2, [int]$Y2, [string]$Label)
    $fg = Assert-ForegroundDev
    if (-not $fg.Ok) { throw ("foreground_assert_failed label={0} focus={1}" -f $Label, $fg.Package) }
    $r = Invoke-Adb @('shell', 'input', 'swipe', ("{0}" -f $X1), ("{0}" -f $Y1), ("{0}" -f $X2), ("{0}" -f $Y2), '300') -TimeoutMs 10000
    Write-RunLog ("UI_SWIPE label={0} from={1},{2} to={3},{4} focus={5} exit={6}" -f $Label, $X1, $Y1, $X2, $Y2, $fg.Package, $r.ExitCode)
    if ($r.ExitCode -ne 0) { throw ("swipe_failed label={0}" -f $Label) }
    Start-Sleep -Milliseconds 500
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

# ===================== UI dump 与节点解析 =====================

function ConvertTo-UiDoc {
    param([string]$Xml)
    if ([string]::IsNullOrWhiteSpace($Xml)) { return $null }
    try {
        $doc = New-Object System.Xml.XmlDocument
        $doc.XmlResolver = $null
        $doc.LoadXml($Xml.Trim())
        return $doc
    } catch { return $null }
}

function Get-UiDump {
    param([string]$Tag = 'dump')
    $safeTag = ($Tag -replace '[^A-Za-z0-9_-]', '_')
    $dl = Invoke-Adb @('shell', ("uiautomator dump " + (Quote-RemoteShellPath $UiDumpRemote))) -TimeoutMs 15000
    if (($dl.ExitCode -ne 0) -or ($dl.Text -notmatch 'dumped to')) {
        return [pscustomobject]@{ Ok = $false; Xml = ''; Doc = $null; Detail = (Get-OutputSummary -Text $dl.Text -MaxLength 160) }
    }
    $xml = Invoke-Adb @('shell', ("cat " + (Quote-RemoteShellPath $UiDumpRemote))) -TimeoutMs 15000
    if (($xml.ExitCode -ne 0) -or [string]::IsNullOrWhiteSpace($xml.Text)) {
        return [pscustomobject]@{ Ok = $false; Xml = ''; Doc = $null; Detail = ("cat_exit=" + $xml.ExitCode) }
    }
    $text = [string]$xml.Text
    try {
        [System.IO.File]::WriteAllText((Join-Path $OutDir ("dump-{0}.xml" -f $safeTag)), $text, (New-Object System.Text.UTF8Encoding($false)))
    } catch { }
    return [pscustomobject]@{ Ok = $true; Xml = $text; Doc = (ConvertTo-UiDoc -Xml $text); Detail = '' }
}

function Get-UiTextNodes {
    param($Doc, [string]$Text)
    if ($null -eq $Doc -or [string]::IsNullOrWhiteSpace($Text)) { return @() }
    $out = @()
    foreach ($n in @($Doc.SelectNodes('//node'))) {
        if (([string]$n.GetAttribute('text')) -eq $Text) { $out += $n }
    }
    return @($out)
}

function Get-UiNodeInfo {
    param($Node)
    $boundsText = [string]$Node.GetAttribute('bounds')
    $rect = ConvertFrom-UiBounds -Bounds $boundsText
    $checked = [string]$Node.GetAttribute('checked')
    return [pscustomobject]@{
        Node = $Node; Text = [string]$Node.GetAttribute('text'); Bounds = $boundsText; Rect = $rect
        CenterX = $(if ($null -ne $rect) { $rect.CenterX } else { 0 })
        CenterY = $(if ($null -ne $rect) { $rect.CenterY } else { 0 })
        Checkable = [string]$Node.GetAttribute('checkable'); Checked = $checked
        Clickable = [string]$Node.GetAttribute('clickable'); Enabled = [string]$Node.GetAttribute('enabled')
    }
}

function Get-UiTapPointForNode {
    param($Node)
    if ($null -eq $Node) { return $null }
    $cur = $Node
    for ($depth = 0; $depth -lt 6; $depth++) {
        if ($null -eq $cur) { break }
        if (-not ($cur -is [System.Xml.XmlElement])) { break }
        if (([string]$cur.GetAttribute('clickable')) -eq 'true') {
            $rect = ConvertFrom-UiBounds -Bounds ([string]$cur.GetAttribute('bounds'))
            if ($null -ne $rect) { return $rect }
        }
        $cur = $cur.ParentNode
    }
    return (ConvertFrom-UiBounds -Bounds ([string]$Node.GetAttribute('bounds')))
}

function Test-UiTextPresent {
    param([string]$Xml, [string]$Text)
    $doc = ConvertTo-UiDoc -Xml $Xml
    if ($null -eq $doc) { return $false }
    foreach ($n in @($doc.SelectNodes('//node'))) {
        if (([string]$n.GetAttribute('text')) -eq $Text) { return $true }
        if (([string]$n.GetAttribute('content-desc')) -eq $Text) { return $true }
    }
    return $false
}

function Get-UiNodeInfosByText {
    param($Doc, [string]$Text)
    $list = @()
    foreach ($n in @(Get-UiTextNodes -Doc $Doc -Text $Text)) {
        $info = Get-UiNodeInfo -Node $n
        $tap = Get-UiTapPointForNode -Node $n
        if ($null -ne $tap) {
            $info = [pscustomobject]@{
                Node = $info.Node; Text = $info.Text; Bounds = $info.Bounds; Rect = $info.Rect
                CenterX = $tap.CenterX; CenterY = $tap.CenterY; Checkable = $info.Checkable; Checked = $info.Checked
                Clickable = $info.Clickable; Enabled = $info.Enabled
            }
        }
        $list += $info
    }
    return @($list)
}

function Get-UiOptionState {
    param($Doc, [string]$Text)
    if ($null -eq $Doc) { return [pscustomobject]@{ Found = $false; Checked = 'unknown'; TapX = 0; TapY = 0; Bounds = ''; Rect = $null; TapSource = 'none' } }
    $infos = @(Get-UiNodeInfosByText -Doc $Doc -Text $Text)
    if ($infos.Count -eq 0) { return [pscustomobject]@{ Found = $false; Checked = 'unknown'; TapX = 0; TapY = 0; Bounds = ''; Rect = $null; TapSource = 'none' } }
    $first = $infos[0]
    $checked = 'unknown'
    $cur = $first.Node
    for ($depth = 0; $depth -lt 6; $depth++) {
        if ($null -eq $cur) { break }
        if (-not ($cur -is [System.Xml.XmlElement])) { break }
        if (([string]$cur.GetAttribute('checkable')) -eq 'true') {
            $checked = [string]$cur.GetAttribute('checked')
            break
        }
        $cur = $cur.ParentNode
    }
    if ($checked -eq 'unknown' -and $null -ne $first.Rect) {
        foreach ($n in @($Doc.SelectNodes('//node'))) {
            if (([string]$n.GetAttribute('checkable')) -ne 'true') { continue }
            $b = ConvertFrom-UiBounds -Bounds ([string]$n.GetAttribute('bounds'))
            if (Test-BoundsContainsPoint -Rect $b -X $first.Rect.CenterX -Y $first.Rect.CenterY) {
                $checked = [string]$n.GetAttribute('checked')
                break
            }
        }
    }
    # 兜底：可点击行（如设置页 SettingChoiceRow）内与文本同行的 RadioButton 兄弟节点。
    if ($checked -eq 'unknown' -and $null -ne $first.Rect) {
        $tapRect = Get-UiTapPointForNode -Node $first.Node
        if ($null -ne $tapRect) {
            foreach ($n in @($Doc.SelectNodes('//node'))) {
                if (([string]$n.GetAttribute('checkable')) -ne 'true') { continue }
                $b = ConvertFrom-UiBounds -Bounds ([string]$n.GetAttribute('bounds'))
                if ($null -eq $b) { continue }
                if (Test-BoundsContainsPoint -Rect $tapRect -X $b.CenterX -Y $b.CenterY) {
                    $checked = [string]$n.GetAttribute('checked')
                    break
                }
            }
        }
    }
    # 点击坐标取「选项文本节点」bounds 中心（Compose 华为 dump 的 checkable/checked 不可用，但文本 bounds 有效）。
    $tapX = $first.CenterX
    $tapY = $first.CenterY
    $tapSource = 'clickable_ancestor'
    if ($null -ne $first.Rect) {
        $tapX = $first.Rect.CenterX
        $tapY = $first.Rect.CenterY
        $tapSource = 'text_center'
    }
    return [pscustomobject]@{ Found = $true; Checked = $checked; TapX = $tapX; TapY = $tapY; Bounds = $first.Bounds; Rect = $first.Rect; TapSource = $tapSource }
}

# UI 选项点击决策：只要求文本节点存在且中心点落在文本 bounds 内；checked 仅辅助（unknown 不阻断）。
function Get-UiOptionClickDecision {
    param($State)
    if ($null -eq $State -or (-not $State.Found)) {
        return [pscustomobject]@{ CanTap = $false; Reason = 'not_found'; X = 0; Y = 0; CheckedAux = 'unknown' }
    }
    $checkedAux = 'unknown'
    try { if ($null -ne $State.Checked) { $checkedAux = [string]$State.Checked } } catch { }
    $rect = $null
    try { $rect = $State.Rect } catch { }
    if ($null -eq $rect) {
        $boundsText = ''
        try { $boundsText = [string]$State.Bounds } catch { }
        $rect = ConvertFrom-UiBounds -Bounds $boundsText
    }
    if ($null -eq $rect) {
        return [pscustomobject]@{ CanTap = $false; Reason = 'text_bounds_missing'; X = 0; Y = 0; CheckedAux = $checkedAux }
    }
    $x = [int]$rect.CenterX
    $y = [int]$rect.CenterY
    if (-not (Test-BoundsContainsPoint -Rect $rect -X $x -Y $y)) {
        return [pscustomobject]@{ CanTap = $false; Reason = 'tap_outside_text_bounds'; X = $x; Y = $y; CheckedAux = $checkedAux }
    }
    if (($x -le 0) -or ($y -le 0)) {
        return [pscustomobject]@{ CanTap = $false; Reason = 'tap_not_positive'; X = $x; Y = $y; CheckedAux = $checkedAux }
    }
    return [pscustomobject]@{ CanTap = $true; Reason = 'ok'; X = $x; Y = $y; CheckedAux = $checkedAux }
}

# A1 硬判据：xdE04UiProbe（settings.get）回读的 default_target_ref 必须等于期望值。
function Get-UiTargetSwitchResult {
    param([string]$Tag, [string]$Expected, $Snapshot)
    $actual = ''
    if ($null -ne $Snapshot) {
        if ($Snapshot.Found -and ($null -ne $Snapshot.Settings) -and $Snapshot.Settings.ContainsKey('default_target_ref')) {
            $actual = [string]$Snapshot.Settings['default_target_ref']
        }
    }
    $ok = [bool]((-not [string]::IsNullOrWhiteSpace($Expected)) -and ($actual -eq $Expected))
    return [pscustomobject]@{ Ok = $ok; Tag = $Tag; Expected = $Expected; Actual = $actual; Attempts = 0; ElapsedMs = 0 }
}

function Get-RootRect {
    param($Doc)
    if ($null -eq $Doc) { return $null }
    $first = $Doc.SelectSingleNode('//node')
    if ($null -eq $first) { return $null }
    return (ConvertFrom-UiBounds -Bounds ([string]$first.GetAttribute('bounds')))
}

function Wait-UiText {
    param([string]$Label, [string]$Tag, [int]$TimeoutMs = 10000, [switch]$Scroll, [int]$MaxScrolls = 3)
    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    $scrolls = 0
    $last = $null
    while ($sw.ElapsedMilliseconds -lt $TimeoutMs) {
        $d = Get-UiDump -Tag ($Tag + "-" + $scrolls)
        if ($d.Ok -and (Test-UiTextPresent -Xml $d.Xml -Text $Label)) {
            return [pscustomobject]@{ Ok = $true; Dump = $d; Scrolls = $scrolls }
        }
        $last = $d
        if ($Scroll -and ($scrolls -lt $MaxScrolls)) {
            $root = $null
            if ($d.Ok) { $root = Get-RootRect -Doc $d.Doc }
            if ($null -ne $root) {
                $x = $root.CenterX
                $y1 = [int]($root.Top + ($root.Bottom - $root.Top) * 0.72)
                $y2 = [int]($root.Top + ($root.Bottom - $root.Top) * 0.35)
                try { Invoke-SafeSwipe -X1 $x -Y1 $y1 -X2 $x -Y2 $y2 -Label ("scroll_" + $Tag) } catch { }
            }
            $scrolls++
            Start-Sleep -Milliseconds 500
        } else {
            Start-Sleep -Milliseconds 300
        }
    }
    return [pscustomobject]@{ Ok = $false; Dump = $last; Scrolls = $scrolls }
}

# 点击后轮询 xdE04UiProbe 回读 default_target_ref；每次探测用独立 tag，只认该次新写入的 settings 行。
function Wait-UiDumpContainsAll {
    param([string]$Tag, [string[]]$Needles, [int]$TimeoutMs = 10000, [int]$PollMs = 300)
    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    $last = $null
    while ($sw.ElapsedMilliseconds -lt $TimeoutMs) {
        $d = Get-UiDump -Tag $Tag
        $last = $d
        if ($d.Ok) {
            $all = $true
            foreach ($n in @($Needles)) { if (-not $d.Xml.Contains([string]$n)) { $all = $false; break } }
            if ($all) { return [pscustomobject]@{ Ok = $true; Dump = $d } }
        }
        Start-Sleep -Milliseconds $PollMs
    }
    return [pscustomobject]@{ Ok = $false; Dump = $last }
}

function Wait-E04ProbeTargetRef {
    param([string]$Expected, [string]$Tag, [int]$TimeoutMs = 12000, [int]$AttemptTimeoutMs = 6000, [int]$PollMs = 400)
    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    $attempt = 0
    $lastResult = [pscustomobject]@{ Ok = $false; Tag = $Tag; Expected = $Expected; Actual = ''; Attempts = 0; ElapsedMs = 0 }
    while ($sw.ElapsedMilliseconds -lt $TimeoutMs) {
        $attempt++
        $attemptTag = ("{0}_{1}" -f $Tag, $attempt)
        Invoke-E04Probe -Tag $attemptTag
        $snap = Wait-E04ProbeSnapshot -Tag $attemptTag -TimeoutMs $AttemptTimeoutMs
        $res = Get-UiTargetSwitchResult -Tag $attemptTag -Expected $Expected -Snapshot $snap
        $res.Attempts = $attempt
        $res.ElapsedMs = [int]$sw.ElapsedMilliseconds
        $lastResult = $res
        if ($res.Ok) { return $res }
        Start-Sleep -Milliseconds $PollMs
    }
    $lastResult.ElapsedMs = [int]$sw.ElapsedMilliseconds
    return $lastResult
}

# ===================== 设备文件与探针 =====================

function Invoke-DeviceRunAsCat {
    param([string]$RelPath, [int]$TimeoutMs = 15000)
    $cmd = ("run-as {0} cat {1}" -f $Package, (Quote-RemoteShellPath $RelPath))
    return Invoke-Adb @('shell', $cmd) -TimeoutMs $TimeoutMs
}

function Invoke-DeviceShellScript {
    param([string]$Script, [int]$TimeoutMs = 15000)
    $cmd = ("run-as {0} sh -c {1}" -f $Package, (Quote-RemoteShellPath $Script))
    return Invoke-Adb @('shell', $cmd) -TimeoutMs $TimeoutMs
}

function Invoke-DeviceBase64Write {
    param([string]$RelPath, [string]$Text)
    $b64 = [Convert]::ToBase64String([System.Text.Encoding]::UTF8.GetBytes($Text))
    $dir = $RelPath
    $idx = $RelPath.LastIndexOf('/')
    if ($idx -gt 0) { $dir = $RelPath.Substring(0, $idx) }
    $script = ("mkdir -p {0} && echo {1} | base64 -d > {2}" -f (Quote-RemoteShellPath $dir), $b64, (Quote-RemoteShellPath $RelPath))
    return Invoke-DeviceShellScript -Script $script -TimeoutMs 15000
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

function ConvertFrom-KeyValueLine {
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

function ConvertFrom-ProbeEncodedValue {
    param([string]$Value)
    if ($null -eq $Value) { return '' }
    try { return [System.Uri]::UnescapeDataString([string]$Value) } catch { return [string]$Value }
}

# A2 重命名任务完成判据：name/rel_path URL 解码后等于期望文件名；状态仅接受契约 TaskState.COMPLETED（wire=completed）。
function Test-RenameTaskCompletion {
    param(
        [hashtable]$Fields,
        [string]$ExpectedName,
        [string]$ExpectedRelPath,
        [long]$ExpectedSize
    )
    $r = [pscustomobject]@{ Ok = $false; Reason = ''; Name = ''; RelPath = ''; State = '' }
    if ($null -eq $Fields) { $r.Reason = 'fields_missing'; return $r }
    foreach ($k in @('name', 'rel_path', 'state', 'completed', 'total', 'error')) {
        if (-not $Fields.ContainsKey($k)) { $r.Reason = ('missing_' + $k); return $r }
    }
    $name = ConvertFrom-ProbeEncodedValue -Value ([string]$Fields['name'])
    $relPath = ConvertFrom-ProbeEncodedValue -Value ([string]$Fields['rel_path'])
    $state = [string]$Fields['state']
    $r.Name = $name; $r.RelPath = $relPath; $r.State = $state
    if ($name -ne $ExpectedName) { $r.Reason = 'name_mismatch'; return $r }
    if ($relPath -ne $ExpectedRelPath) { $r.Reason = 'rel_path_mismatch'; return $r }
    if ($state -ne 'completed') { $r.Reason = ('state=' + $state); return $r }
    $completed = [long]-1
    $total = [long]-1
    if (-not [long]::TryParse([string]$Fields['completed'], [ref]$completed)) { $r.Reason = 'bad_completed'; return $r }
    if (-not [long]::TryParse([string]$Fields['total'], [ref]$total)) { $r.Reason = 'bad_total'; return $r }
    if ($completed -ne $ExpectedSize) { $r.Reason = ('completed=' + $completed); return $r }
    if ($total -ne $ExpectedSize) { $r.Reason = ('total=' + $total); return $r }
    if ([string]$Fields['error'] -ne '-') { $r.Reason = 'error_present'; return $r }
    $r.Ok = $true; $r.Reason = 'ok'
    return $r
}

function Get-ProbeLines {
    param([string]$Text)
    $lines = @()
    if ([string]::IsNullOrWhiteSpace($Text)) { return @() }
    foreach ($raw in ($Text -split "`r?`n")) {
        if ([string]::IsNullOrWhiteSpace($raw)) { continue }
        $lines += [pscustomobject]@{ Raw = $raw; Fields = (ConvertFrom-KeyValueLine -Line $raw) }
    }
    return @($lines)
}

function Get-E04ProbeSnapshot {
    param([string]$Text, [string]$Tag)
    $parsed = @(Get-ProbeLines -Text $Text)
    $tagLines = @($parsed | Where-Object { $_.Fields.ContainsKey('tag') -and ($_.Fields['tag'] -eq $Tag) })
    if ($tagLines.Count -eq 0) {
        return [pscustomobject]@{ Found = $false; Settings = $null; Tasks = $null; TaskItems = @(); Seq = '' }
    }
    $maxSeq = [long]0
    foreach ($pl in $tagLines) {
        if ($pl.Fields.ContainsKey('seq')) {
            $n = [long]0
            if ([long]::TryParse($pl.Fields['seq'], [ref]$n)) { if ($n -gt $maxSeq) { $maxSeq = $n } }
        }
    }
    $cur = @($tagLines | Where-Object { $_.Fields.ContainsKey('seq') -and ([long]::TryParse($_.Fields['seq'], [ref]([long]0))) -and ([long]$_.Fields['seq'] -eq $maxSeq) })
    $settings = $null
    $tasks = $null
    $items = @()
    foreach ($pl in $cur) {
        if (-not $pl.Fields.ContainsKey('step')) { continue }
        if ($pl.Fields['step'] -eq 'settings') { $settings = $pl.Fields }
        elseif ($pl.Fields['step'] -eq 'tasks') { $tasks = $pl.Fields }
        elseif ($pl.Fields['step'] -eq 'task') { $items += $pl.Fields }
    }
    return [pscustomobject]@{ Found = $true; Settings = $settings; Tasks = $tasks; TaskItems = @($items); Seq = ([string]$maxSeq) }
}

function Invoke-E04Probe {
    param([string]$Tag)
    $r = Invoke-Adb @('shell', 'am', 'start', '-W', '-n', ("{0}/{1}" -f $Package, $Activity), '--es', 'xdE04UiProbe', 'true', '--es', 'xdE04ProbeTag', (Quote-DeviceShellArg $Tag)) -TimeoutMs 15000
    Write-RunLog ("E04_PROBE_SENT tag={0} exit={1} out={2}" -f $Tag, $r.ExitCode, (Get-OutputSummary -Text $r.Text -MaxLength 160))
    if ($r.ExitCode -ne 0) { throw ("e04_probe_intent_failed tag=" + $Tag) }
}

function Wait-E04ProbeSnapshot {
    param([string]$Tag, [int]$TimeoutMs = 10000)
    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    $last = $null
    while ($sw.ElapsedMilliseconds -lt $TimeoutMs) {
        $r = Invoke-DeviceRunAsCat -RelPath $E04ProbeRelFile
        if ($r.ExitCode -eq 0) {
            $snap = Get-E04ProbeSnapshot -Text $r.Text -Tag $Tag
            $last = $snap
            if ($snap.Found -and $null -ne $snap.Settings -and $null -ne $snap.Tasks) { return $snap }
        }
        Start-Sleep -Milliseconds 300
    }
    return $last
}

function Invoke-LegacyResumeProbe {
    param([string]$TaskId)
    return Invoke-Adb @('shell', 'am', 'start', '-W', '-n', ("{0}/{1}" -f $Package, $Activity), '--es', 'xdLegacyResume', (Quote-DeviceShellArg $TaskId)) -TimeoutMs 15000
}

function Invoke-OpenNewTaskUi {
    param([string]$Url)
    return Invoke-Adb @('shell', 'am', 'start', '-W', '-n', ("{0}/{1}" -f $Package, $Activity), '--es', 'xdUiOpenNewTask', 'true', '--es', 'xdUiPrefillUrl', (Quote-DeviceShellArg $Url)) -TimeoutMs 15000
}

# ===================== H-03 legacy 种子与判定 =====================

function New-LegacyTasksSeed {
    param([int]$PortValue = $Port, [long]$NowEpoch = 0, [string]$HeaderName = $LegacyHeaderName, [string]$HeaderValue = $LegacyHeaderValue, [string]$ProxyValue = '')
    if ($NowEpoch -le 0) { $NowEpoch = [long][DateTimeOffset]::UtcNow.ToUnixTimeSeconds() }
    if ([string]::IsNullOrWhiteSpace($ProxyValue)) { $ProxyValue = ("http://legacy-user:{0}@127.0.0.1:{1}" -f $LegacyProxyPass, $PortValue) }
    $url = ("http://127.0.0.1:{0}/files/e04ui-legacy.bin?size={1}&seed={2}" -f $PortValue, $LegacySize, $LegacySeed)
    $urisJson = ConvertTo-Json -InputObject @($url) -Compress
    $headers = [ordered]@{}
    $headers[$HeaderName] = $HeaderValue
    $row = [ordered]@{
        id = $LegacyTaskId; uris = $urisJson; state = 'paused'; dir = $LegacyDir; out = 'e04ui-legacy.bin'
        total = $LegacySize; done = 0; etag = ''; last_modified = ''
        created_at = $NowEpoch; updated_at = $NowEpoch; finished_at = $NowEpoch
        started_at = $null; completed_at = $null; headers = $headers; proxy = $ProxyValue
    }
    $envObj = [ordered]@{ schemaVersion = 2; rows = @($row) }
    return (ConvertTo-Json -InputObject $envObj -Depth 8)
}

function Get-TasksJsonAssessment {
    param([string]$Text, [string]$TaskId = $LegacyTaskId, [string]$HeaderName = $LegacyHeaderName, [string]$HeaderValue = $LegacyHeaderValue, [string]$ProxyValue = '')
    if ([string]::IsNullOrWhiteSpace($ProxyValue)) { $ProxyValue = ("http://legacy-user:{0}@127.0.0.1:{1}" -f $LegacyProxyPass, $Port) }
    $r = [pscustomobject]@{
        Parsed = $false; HasLegacyRow = $false; RowState = ''; HasHeadersKey = $false; HasProxyKey = $false
        HasRefKeys = $false; ContainsHeaderName = $false; ContainsHeaderValue = $false; ContainsProxyValue = $false
        ContainsAnyPlaintext = $false; Ok = $false; Reason = ''
    }
    if ([string]::IsNullOrWhiteSpace($Text)) { $r.Reason = 'empty'; return $r }
    try { $obj = $Text | ConvertFrom-Json } catch { $r.Reason = 'parse_error'; return $r }
    $r.Parsed = $true
    foreach ($row in @($obj.rows)) {
        if ($null -eq $row) { continue }
        if ([string]$row.id -eq $TaskId) {
            $r.HasLegacyRow = $true
            $r.RowState = [string]$row.state
            $names = @($row.PSObject.Properties | ForEach-Object { $_.Name })
            $r.HasHeadersKey = ($names -contains 'headers')
            $r.HasProxyKey = ($names -contains 'proxy')
            $r.HasRefKeys = (($names -contains 'headers_ref') -or ($names -contains 'proxy_ref'))
        }
    }
    $r.ContainsHeaderName = $Text.Contains($HeaderName)
    $r.ContainsHeaderValue = $Text.Contains($HeaderValue)
    $r.ContainsProxyValue = $Text.Contains($ProxyValue)
    $r.ContainsAnyPlaintext = [bool]($r.ContainsHeaderName -or $r.ContainsHeaderValue -or $r.ContainsProxyValue)
    if (-not $r.HasLegacyRow) { $r.Reason = 'legacy_row_missing'; return $r }
    if ($r.RowState -ne 'paused') { $r.Reason = 'row_not_paused'; return $r }
    if ($r.HasHeadersKey -or $r.HasProxyKey) { $r.Reason = 'value_keys_present'; return $r }
    if ($r.ContainsAnyPlaintext) { $r.Reason = 'plaintext_present'; return $r }
    $r.Ok = $true
    $r.Reason = 'ok'
    return $r
}

function Test-TextContainsLegacyPlaintext {
    param([string]$Text)
    if ([string]::IsNullOrWhiteSpace($Text)) { return $false }
    return [bool]($Text.Contains($LegacyHeaderName) -or $Text.Contains($LegacyHeaderValue) -or $Text.Contains($LegacyProxyPass))
}

# ===================== 授权与等待 =====================

function Grant-NotificationPermission {
    for ($i = 1; $i -le 3; $i++) {
        $g = Invoke-Adb @('shell', 'pm', 'grant', $Package, 'android.permission.POST_NOTIFICATIONS') -TimeoutMs 15000
        Start-Sleep -Milliseconds 500
        $d = Invoke-Adb @('shell', 'dumpsys', 'package', $Package) -TimeoutMs 30000
        $ok = ((Test-GrantSuccess -Text $g.Text -ExitCode $g.ExitCode) -and (Test-NotificationPermissionGranted -DumpText $d.Text))
        Write-RunLog ("GRANT_NOTIFICATION attempt={0} exit={1} granted={2}" -f $i, $g.ExitCode, $ok)
        if ($ok) { return $true }
    }
    return $false
}

function Wait-EngineDir {
    param([int]$TimeoutMs = 20000)
    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    while ($sw.ElapsedMilliseconds -lt $TimeoutMs) {
        $r = Invoke-Adb @('shell', ("run-as {0} ls -d files/engine" -f $Package)) -TimeoutMs 10000
        if ($r.ExitCode -eq 0) { return $true }
        Start-Sleep -Milliseconds 500
    }
    return $false
}

function Start-NormalApp {
    $st = Invoke-Adb @('shell', 'am', 'start', '-W', '-n', ("{0}/{1}" -f $Package, $Activity)) -TimeoutMs 20000
    Write-RunLog ("AM_START exit={0} out={1}" -f $st.ExitCode, (Get-OutputSummary -Text $st.Text -MaxLength 200))
    if ($st.ExitCode -ne 0) { throw 'am_start_failed' }
    if (-not (Wait-ForAppForeground -TimeoutMs 15000)) { throw 'app_foreground_timeout' }
}

# ===================== 新判据纯函数（resume 取码 / 重新 add 链路日志 / 分段执行） =====================

function Test-LegacyResumeProbe {
    param([hashtable]$Fields)
    $r = [pscustomobject]@{
        Ok = $false; Reason = ''; Code = ''; EnvOk = ''; Detail = ''; Raw = ''
        RawHasEState = $false; RawHasDetail = $false; DetailMatch = $false
    }
    if ($null -eq $Fields) { $r.Reason = 'missing_fields'; return $r }
    $result = ''
    if ($Fields.ContainsKey('result')) { $result = [string]$Fields['result'] }
    $code = ''
    if ($Fields.ContainsKey('code')) { $code = [string]$Fields['code'] }
    $envOk = ''
    if ($Fields.ContainsKey('env_ok')) { $envOk = [string]$Fields['env_ok'] }
    $detail = ''
    if ($Fields.ContainsKey('detail')) { $detail = [string]$Fields['detail'] }
    $raw = ''
    if ($Fields.ContainsKey('raw')) { $raw = [string]$Fields['raw'] }
    elseif ($Fields.ContainsKey('raw_json')) { $raw = [string]$Fields['raw_json'] }
    $r.Code = $code
    $r.EnvOk = $envOk
    $r.Detail = $detail
    $r.Raw = $raw
    $rawHasEState = [bool]([regex]::IsMatch($raw, '"code"\s*:\s*"E_STATE"'))
    $rawHasDetail = [bool](($raw -match 'older engine version') -or ($raw -match 'older%20engine%20version') -or ($raw -match 'older\+engine\+version'))
    $detailDecoded = $detail
    try { $detailDecoded = [System.Uri]::UnescapeDataString($detail) } catch { }
    $detailMatch = [bool](($detailDecoded -match 'older engine version') -or ($detail -match 'older engine version') -or ($detail -match 'older%20engine%20version'))
    $r.RawHasEState = $rawHasEState
    $r.RawHasDetail = $rawHasDetail
    $r.DetailMatch = $detailMatch
    if ($result -ne 'raw') { $r.Reason = 'result_not_raw'; return $r }
    if ($code -ne 'E_STATE') {
        if ($code -eq 'OK') { $r.Reason = 'top_ok_not_success' } else { $r.Reason = ('code=' + $code) }
        return $r
    }
    if (-not ($detailMatch -or ($rawHasEState -and $rawHasDetail))) { $r.Reason = 'older_engine_version_missing'; return $r }
    $r.Ok = $true
    $r.Reason = 'ok'
    return $r
}

function Get-P1ChainLogAssessment {
    param([string]$Text, [long]$ExpectedSize = 6291456)
    $r = [pscustomobject]@{
        Ok = $false; Reason = ''; LineCount = 0; TaskId = ''
        ColumnsOk = $false; Monotonic = $false
        AddSeen = $false; DownloadingSeen = $false; PausedFrozenSeen = $false; ResumedSeen = $false; CompletedSeen = $false; PassSeen = $false
        LastPhase = ''; LastLine = ''; LastCompleted = [long]-1; LastTotal = [long]-1; KeyLines = ''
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
    $keyPhases = @('add', 'downloading', 'paused-frozen', 'resumed', 'completed', 'PASS', 'FAIL')
    $key = @()
    foreach ($row in $rows) {
        if ($keyPhases -contains $row.Phase) { $key += $row.Raw }
    }
    $r.KeyLines = ($key -join "`n")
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

# fixture.log 断言：reAdd 的 GET 必须带完整 query（seed + throttleBps）且被限速、206。
function Test-FixtureReAddLog {
    param([string]$Text, [string]$ExpectedPath, [string]$ExpectedRate)
    if ([string]::IsNullOrWhiteSpace($Text) -or [string]::IsNullOrWhiteSpace($ExpectedPath) -or [string]::IsNullOrWhiteSpace($ExpectedRate)) { return $false }
    foreach ($raw in ($Text -split "`r?`n")) {
        $line = [string]$raw
        if ($line -notmatch '\bREQ\b') { continue }
        if ($line -notmatch '\bmethod=GET\b') { continue }
        if ($line -notmatch ('\bpath=' + [regex]::Escape($ExpectedPath) + '(\s|$)')) { continue }
        if ($line -notmatch '\bstatus=206\b') { continue }
        if ($line -notmatch ('\brate=' + [regex]::Escape($ExpectedRate) + '(\s|$)')) { continue }
        return $true
    }
    return $false
}

function Invoke-SegmentsSafely {
    param([object[]]$Segments)
    $results = @()
    foreach ($seg in @($Segments)) {
        $name = [string]$seg.Name
        $body = $seg.Body
        $ok = $false
        $err = ''
        try {
            & $body
            $ok = $true
        } catch {
            $err = [string]$_.Exception.Message
            if ([string]::IsNullOrWhiteSpace($err)) { $err = 'segment_exception' }
        }
        $results += [pscustomobject]@{ Name = $name; Ok = $ok; Error = $err }
    }
    return @($results)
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
        'Add-Content','ConvertFrom-Json','ConvertTo-Json','ForEach-Object','Get-ChildItem','Get-CimInstance',
        'Get-Command','Get-Content','Get-Date','Get-FileHash','Get-Item','Get-Location','Invoke-WebRequest',
        'Join-Path','New-Item','New-Object','Out-Null','Remove-Item','Select-Object','Set-StrictMode','Sort-Object',
        'Split-Path','Start-Process','Start-Sleep','Stop-Process','Test-Path','Wait-Process','Where-Object','Write-Host'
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

# ===================== 自检（-SelfTest，纯函数，无需 adb） =====================

function Invoke-SelfTest {
    $tests = @()
    $samplePerm = @'
<?xml version='1.0' encoding='UTF-8' standalone='yes' ?><hierarchy rotation="0"><node index="0" text="" package="com.android.permissioncontroller" bounds="[0,0][100,200]"><node index="0" text="是否允许“XDownload 下载器”发送通知？" package="com.android.permissioncontroller" bounds="[0,0][100,100]" /><node index="1" text="允许" clickable="true" enabled="true" package="com.android.permissioncontroller" bounds="[10,120][110,160]" /></node></hierarchy>
'@
    $sampleUi = @'
<?xml version='1.0' encoding='UTF-8' standalone='yes' ?><hierarchy rotation="0"><node index="0" text="" package="cn.xdownload.mobile.dev" bounds="[0,0][1152,2256]"><node index="0" text="应用私有" package="cn.xdownload.mobile.dev" bounds="[132,1427][300,1476]" /><node index="1" text="" checkable="true" checked="true" clickable="true" package="cn.xdownload.mobile.dev" bounds="[84,1379][348,1523]" /><node index="2" text="公共下载目录（Download/XDownload）" checkable="false" checked="false" clickable="false" package="cn.xdownload.mobile.dev" bounds="[420,1427][672,1476]" /><node index="3" text="" checkable="true" checked="false" clickable="true" package="cn.xdownload.mobile.dev" bounds="[372,1379][720,1523]" /></node></hierarchy>
'@
    $t1 = ConvertTo-Win32Argument -Value 'a b'; $t2 = ConvertTo-Win32Argument -Value 'a"b'
    $tests += [pscustomobject]@{ Name = '01_win32_quote_space'; Pass = [bool]($t1 -eq '"a b"'); Info = $t1 }
    $tests += [pscustomobject]@{ Name = '02_win32_quote_inner'; Pass = [bool]($t2 -eq '"a\"b"'); Info = $t2 }
    $q = Quote-RemoteShellPath -Path "a'b c"
    $tests += [pscustomobject]@{ Name = '03_remote_shell_quote'; Pass = [bool]($q -eq "'a'\''b c'"); Info = $q }
    $b = ConvertFrom-UiBounds -Bounds '[10,20][110,220]'
    $tests += [pscustomobject]@{ Name = '04_bounds_center'; Pass = [bool](($null -ne $b) -and ($b.CenterX -eq 60) -and ($b.CenterY -eq 120) -and ($null -eq (ConvertFrom-UiBounds -Bounds 'junk'))); Info = ("{0},{1}" -f $b.CenterX, $b.CenterY) }
    $kv = ConvertFrom-KeyValueLine -Line 'time=1 tag=after%20public step=settings default_target_ref=mediastore%3Adownloads detail=a%2520b'
    $tests += [pscustomobject]@{ Name = '05_kv_decode'; Pass = [bool](($kv['tag'] -eq 'after public') -and ($kv['default_target_ref'] -eq 'mediastore:downloads') -and ($kv['detail'] -eq 'a%20b')); Info = $kv['tag'] }
    $doc = ConvertTo-UiDoc -Xml $sampleUi
    $stPriv = Get-UiOptionState -Doc $doc -Text '应用私有'
    $stPub = Get-UiOptionState -Doc $doc -Text '公共下载目录（Download/XDownload）'
    $tests += [pscustomobject]@{ Name = '06_option_checked_true'; Pass = [bool]($stPriv.Found -and ($stPriv.Checked -eq 'true') -and ($stPriv.TapX -eq 216) -and ($stPriv.TapY -eq 1451)); Info = ("checked={0} tap={1},{2}" -f $stPriv.Checked, $stPriv.TapX, $stPriv.TapY) }
    $tests += [pscustomobject]@{ Name = '07_option_checked_false'; Pass = [bool]($stPub.Found -and ($stPub.Checked -eq 'false') -and ($stPub.TapX -eq 546) -and ($stPub.TapY -eq 1451)); Info = ("checked={0} tap={1},{2}" -f $stPub.Checked, $stPub.TapX, $stPub.TapY) }
    $stMissing = Get-UiOptionState -Doc $doc -Text '不存在'
    $tests += [pscustomobject]@{ Name = '08_option_missing'; Pass = [bool]((-not $stMissing.Found) -and ($stMissing.Checked -eq 'unknown')); Info = $stMissing.Checked }
    $tests += [pscustomobject]@{ Name = '09_text_present'; Pass = [bool]((Test-UiTextPresent -Xml $sampleUi -Text '应用私有') -and (-not (Test-UiTextPresent -Xml $sampleUi -Text '不存在'))); Info = 'ok' }
    $seed = New-LegacyTasksSeed -PortValue 18771 -NowEpoch 1700000000
    $seedObj = $null
    try { $seedObj = $seed | ConvertFrom-Json } catch { }
    $seedHasHeaders = $false; $seedHasProxy = $false; $seedHasRefs = $false
    if ($null -ne $seedObj) {
        $names = @($seedObj.rows[0].PSObject.Properties | ForEach-Object { $_.Name })
        $seedHasHeaders = ($names -contains 'headers')
        $seedHasProxy = ($names -contains 'proxy')
        $seedHasRefs = (($names -contains 'headers_ref') -or ($names -contains 'proxy_ref'))
    }
    $tests += [pscustomobject]@{ Name = '10_legacy_seed_shape'; Pass = [bool](($null -ne $seedObj) -and ($seedObj.schemaVersion -eq 2) -and ($seedObj.rows[0].id -eq $LegacyTaskId) -and ($seedObj.rows[0].state -eq 'paused') -and $seedHasHeaders -and $seedHasProxy -and (-not $seedHasRefs) -and $seed.Contains($LegacyHeaderValue) -and $seed.Contains($LegacyProxyPass)); Info = ("headers={0} proxy={1} refs={2}" -f $seedHasHeaders, $seedHasProxy, $seedHasRefs) }
    $assSeed = Get-TasksJsonAssessment -Text $seed
    $tests += [pscustomobject]@{ Name = '11_assess_seed_fails_plaintext'; Pass = [bool]($assSeed.Parsed -and $assSeed.HasLegacyRow -and (-not $assSeed.Ok) -and $assSeed.ContainsAnyPlaintext); Info = $assSeed.Reason }
    $scrubbed = @'
{
  "schemaVersion": 2,
  "rows": [
    { "id": "e04a1e6ac0000001", "uris": "[\"http://127.0.0.1:18771/files/e04ui-legacy.bin\"]", "state": "paused", "dir": "/data/user/0/cn.xdownload.mobile.dev/files/downloads", "out": "e04ui-legacy.bin", "total": 65536, "done": 0, "etag": "", "last_modified": "", "created_at": 1700000000, "updated_at": 1700000000, "finished_at": 1700000000, "started_at": null, "completed_at": null }
  ]
}
'@
    $assClean = Get-TasksJsonAssessment -Text $scrubbed
    $tests += [pscustomobject]@{ Name = '12_assess_scrubbed_ok'; Pass = [bool]($assClean.Ok -and $assClean.Parsed -and $assClean.HasLegacyRow -and (-not $assClean.HasHeadersKey) -and (-not $assClean.ContainsAnyPlaintext)); Info = $assClean.Reason }
    $withKey = $scrubbed.Replace('"started_at": null', '"started_at": null, "headers": null')
    $assKey = Get-TasksJsonAssessment -Text $withKey
    $tests += [pscustomobject]@{ Name = '13_assess_headers_key_fails'; Pass = [bool]((-not $assKey.Ok) -and $assKey.HasHeadersKey -and ($assKey.Reason -eq 'value_keys_present')); Info = $assKey.Reason }
    $withoutRow = '{"schemaVersion":2,"rows":[]}'
    $assMissing = Get-TasksJsonAssessment -Text $withoutRow
    $tests += [pscustomobject]@{ Name = '14_assess_row_missing'; Pass = [bool]((-not $assMissing.Ok) -and (-not $assMissing.HasLegacyRow) -and ($assMissing.Reason -eq 'legacy_row_missing')); Info = $assMissing.Reason }
    $tests += [pscustomobject]@{ Name = '15_backup_plaintext_detector'; Pass = [bool]((Test-TextContainsLegacyPlaintext -Text $seed) -and (-not (Test-TextContainsLegacyPlaintext -Text $scrubbed))); Info = 'ok' }
    $probeText = "time=1 seq=1 tag=p step=settings result=ok default_target_ref=private`ntime=2 seq=2 tag=p step=settings result=ok default_target_ref=mediastore%3Adownloads conflict=ask`ntime=3 seq=2 tag=p step=tasks result=ok count=1`ntime=4 seq=2 tag=p step=task id=abc name=e04ui-conflict%20%281%29.bin state=completed rel_path=e04ui-conflict%20%281%29.bin completed=4096 total=4096 error=-`n"
    $snap = Get-E04ProbeSnapshot -Text $probeText -Tag 'p'
    $taskItem = $null
    if ($snap.TaskItems.Count -gt 0) { $taskItem = $snap.TaskItems[0] }
    $tests += [pscustomobject]@{ Name = '16_probe_snapshot_last_seq'; Pass = [bool]($snap.Found -and ($snap.Seq -eq '2') -and ($snap.Settings['default_target_ref'] -eq 'mediastore:downloads') -and ($null -ne $taskItem) -and ($taskItem['name'] -eq 'e04ui-conflict (1).bin') -and ($taskItem['rel_path'] -eq 'e04ui-conflict (1).bin') -and ($taskItem['state'] -eq 'completed')); Info = ("seq={0} task={1} state={2}" -f $snap.Seq, $taskItem['name'], $taskItem['state']) }
    $winDump = "mCurrentFocus=Window{1 u0 com.example.a/.Main t1}`nmCurrentFocus=Window{a1b2c3d u0 com.android.permissioncontroller/com.android.permissioncontroller.permission.ui.GrantPermissionsActivity}"
    $tests += [pscustomobject]@{ Name = '17_focus_window_last_match'; Pass = [bool]((Get-FocusPackageFromWindowDump -Text $winDump) -eq $PermissionControllerPackage); Info = (Get-FocusPackageFromWindowDump -Text $winDump) }
    $pa = Get-PermissionDialogAnalysis -XmlText $samplePerm
    $pd = Get-PermissionDialogDecision -Analysis $pa -FocusPackage $PermissionControllerPackage
    $tests += [pscustomobject]@{ Name = '18_perm_dialog_allow'; Pass = [bool]($pa.Parsed -and $pa.IsNotification -and ($pa.AllowCenterX -eq 60) -and ($pa.AllowCenterY -eq 140) -and ($pd.Action -eq 'allow')); Info = ("{0} {1},{2}" -f $pd.Status, $pa.AllowCenterX, $pa.AllowCenterY) }
    $pdMismatch = Get-PermissionDialogDecision -Analysis $pa -FocusPackage $Package
    $tests += [pscustomobject]@{ Name = '19_perm_focus_mismatch_skip'; Pass = [bool](($pdMismatch.Action -eq 'skip') -and ($pdMismatch.Status -eq 'foreground_mismatch')); Info = $pdMismatch.Status }
    $nonNotif = Get-PermissionDialogAnalysis -XmlText $samplePerm.Replace('发送通知', '访问您设备上的照片')
    $pdNon = Get-PermissionDialogDecision -Analysis $nonNotif -FocusPackage $PermissionControllerPackage
    $tests += [pscustomobject]@{ Name = '20_perm_non_notification_skip'; Pass = [bool]((-not $nonNotif.IsNotification) -and ($pdNon.Action -eq 'skip') -and ($pdNon.Status -eq 'non_notification')); Info = $pdNon.Status }
    $mal = Get-PermissionDialogAnalysis -XmlText '<hierarchy><node text="允许"'
    $pdMal = Get-PermissionDialogDecision -Analysis $mal -FocusPackage $PermissionControllerPackage
    $tests += [pscustomobject]@{ Name = '21_perm_malformed_skip'; Pass = [bool]((-not $mal.Parsed) -and ($pdMal.Action -eq 'skip') -and ($pdMal.Status -eq 'parse_error')); Info = $pdMal.Status }
    $tests += [pscustomobject]@{ Name = '22_adb_timeout_map'; Pass = [bool]((Get-AdbTimeoutMs @('install')) -eq 60000 -and (Get-AdbTimeoutMs @('logcat')) -eq 15000 -and (Get-AdbTimeoutMs @('shell','cat','x')) -eq 15000 -and (Get-AdbTimeoutMs @('shell','getprop','x')) -eq 60000 -and (Get-AdbTimeoutMs @('devices')) -eq 30000); Info = 'ok' }
    $devText = "List of devices attached`n192.168.200.161:5555`tdevice`n10.0.0.1:5555`toffline"
    $tests += [pscustomobject]@{ Name = '23_online_parse'; Pass = [bool]((Test-AdbDeviceOnlineFromOutput -Text $devText -Serial '192.168.200.161:5555') -and (-not (Test-AdbDeviceOnlineFromOutput -Text $devText -Serial '10.0.0.1:5555')) -and (-not (Test-AdbDeviceOnlineFromOutput -Text $devText -Serial ''))); Info = 'ok' }
    $epReady = Get-EnginePrepDecision -ElapsedMs 1000 -EngineDirPresent $true -AppForeground $true
    $epTo = Get-EnginePrepDecision -ElapsedMs 30000 -TimeoutMs 20000 -EngineDirPresent $false -AppForeground $true
    $epFg = Get-EnginePrepDecision -ElapsedMs 30000 -TimeoutMs 20000 -EngineDirPresent $true -AppForeground $false
    $tests += [pscustomobject]@{ Name = '24_engine_prep_decision'; Pass = [bool](($epReady.State -eq 'ready') -and ($epTo.State -eq 'timeout') -and ($epTo.Reason -eq 'engine_not_initialized') -and ($epFg.Reason -eq 'engine_prep_foreground_timeout')); Info = ("{0}/{1}/{2}" -f $epReady.State, $epTo.Reason, $epFg.Reason) }
    $tests += [pscustomobject]@{ Name = '25_grant_and_permission_parse'; Pass = [bool]((Test-GrantSuccess -Text 'ok' -ExitCode 0) -and (-not (Test-GrantSuccess -Text 'Error: no' -ExitCode 0)) -and (Test-NotificationPermissionGranted -DumpText 'POST_NOTIFICATIONS: granted=true') -and (-not (Test-NotificationPermissionGranted -DumpText 'POST_NOTIFICATIONS: granted=false'))); Info = 'ok' }
    $pkgs = @(Get-XDownloadPackagesFromList -Text "package:cn.xdownload.mobile`npackage:cn.xdownload.mobile.dev`npackage:com.other")
    $tests += [pscustomobject]@{ Name = '26_package_filter'; Pass = [bool]($pkgs.Count -eq 2 -and ($pkgs -contains 'cn.xdownload.mobile') -and ($pkgs -contains 'cn.xdownload.mobile.dev')); Info = ($pkgs -join ',') }
    $tests += [pscustomobject]@{ Name = '27_fixture_preflight_reason'; Pass = [bool]((Get-FixturePreflightAbortReason -PortBusy $true -HealthOk $true -ProcessExited $false) -eq 'port_in_use' -and (Get-FixturePreflightAbortReason -PortBusy $false -HealthOk $true -ProcessExited $false) -eq ''); Info = 'ok' }
    $sp = Get-ProbeLines -Text "a=1 tag=x`nb=2 tag=y"
    $tests += [pscustomobject]@{ Name = '28_probe_lines'; Pass = [bool]($sp.Count -eq 2 -and $sp[0].Fields['tag'] -eq 'x' -and $sp[1].Fields['b'] -eq '2'); Info = $sp.Count }
    $rawErr = '{"v":1,"ok":false,"error":{"code":"E_STATE","retryable":false,"detail":"legacy"}}'
    $errCode = 'PARSE_ERROR'
    try { $o = $rawErr | ConvertFrom-Json; if (-not $o.ok) { $errCode = [string]$o.error.code } } catch { }
    $tests += [pscustomobject]@{ Name = '29_raw_error_code'; Pass = [bool]($errCode -eq 'E_STATE'); Info = $errCode }
    $tests += [pscustomobject]@{ Name = '30_seed_uris_json_string'; Pass = [bool](($seedObj.rows[0].uris -is [string]) -and ($seedObj.rows[0].uris -match 'e04ui-legacy\.bin') -and ($seedObj.rows[0].headers.PSObject.Properties.Name -contains $LegacyHeaderName)); Info = $seedObj.rows[0].uris }
    $tests += [pscustomobject]@{ Name = '31_ui_text_nodes'; Pass = [bool]((@(Get-UiTextNodes -Doc $doc -Text '应用私有')).Count -eq 1 -and (@(Get-UiTextNodes -Doc $doc -Text '不存在')).Count -eq 0); Info = 'ok' }
    $tap = Get-UiTapPointForNode -Node (@(Get-UiTextNodes -Doc $doc -Text '应用私有'))[0]
    $tests += [pscustomobject]@{ Name = '32_tap_point_clickable_ancestor'; Pass = [bool](($null -ne $tap) -and ($tap.CenterX -eq 216) -and ($tap.CenterY -eq 1451)); Info = ("{0},{1}" -f $tap.CenterX, $tap.CenterY) }

    $resumeFields = @{
        result = 'raw'; code = 'E_STATE'; env_ok = 'true'
        detail = 'task secrets from an older engine version were removed from tasks.json; remove and re-add the task with headersRef/proxyRef'
        raw = '{"v":1,"ok":true,"result":{"results":[{"id":"e04a1e6ac0000001","ok":false,"error":{"code":"E_STATE","retryable":false,"detail":"task%20secrets%20from%20an%20older%20engine%20version%20were%20removed%20from%20tasks.json;%20remove%20and%20re-add%20the%20task%20with%20headersRef/proxyRef"}}]}}'
    }
    $rp = Test-LegacyResumeProbe -Fields $resumeFields
    $tests += [pscustomobject]@{ Name = '33_resume_inner_e_state_ok'; Pass = [bool]($rp.Ok -and ($rp.Code -eq 'E_STATE') -and ($rp.EnvOk -eq 'true') -and $rp.DetailMatch -and $rp.RawHasEState); Info = ("ok={0} code={1} env={2}" -f $rp.Ok, $rp.Code, $rp.EnvOk) }
    $rpRaw = Test-LegacyResumeProbe -Fields @{ result = 'raw'; code = 'E_STATE'; env_ok = 'true'; detail = '-'; raw = '{"ok":true,"result":{"results":[{"id":"x","ok":false,"error":{"code":"E_STATE","detail":"task%20secrets%20from%20an%20older%20engine%20version"}}]}}' }
    $tests += [pscustomobject]@{ Name = '34_resume_raw_pct20_variant'; Pass = [bool]($rpRaw.Ok -and (-not $rpRaw.DetailMatch) -and $rpRaw.RawHasEState -and $rpRaw.RawHasDetail); Info = ("{0} detailMatch={1}" -f $rpRaw.Reason, $rpRaw.DetailMatch) }
    $rpOk = Test-LegacyResumeProbe -Fields @{ result = 'raw'; code = 'OK'; env_ok = 'true'; detail = '-'; raw = '{"v":1,"ok":true,"result":{"results":[{"id":"x","ok":true}]}}' }
    $tests += [pscustomobject]@{ Name = '35_resume_top_ok_item_ok_not_success'; Pass = [bool]((-not $rpOk.Ok) -and ($rpOk.Reason -eq 'top_ok_not_success')); Info = $rpOk.Reason }
    $script:SelfTestSegmentHits = New-Object System.Collections.ArrayList
    $segResults = @(Invoke-SegmentsSafely -Segments @(
        [pscustomobject]@{ Name = 'A'; Body = { [void]$script:SelfTestSegmentHits.Add('A'); throw 'seg_a_boom' } },
        [pscustomobject]@{ Name = 'B'; Body = { [void]$script:SelfTestSegmentHits.Add('B') } }
    ))
    $segA = $segResults[0]; $segB = $segResults[1]
    $tests += [pscustomobject]@{ Name = '36_segments_failure_not_skip'; Pass = [bool](($segResults.Count -eq 2) -and (-not $segA.Ok) -and ($segA.Error -eq 'seg_a_boom') -and $segB.Ok -and ($script:SelfTestSegmentHits.Count -eq 2) -and ($script:SelfTestSegmentHits[1] -eq 'B')); Info = ("n={0} A={1} B={2}" -f $segResults.Count, $segA.Ok, $segB.Ok) }
    $chainText = @(
        '1700000000000 trigger - none 0 0 0 url=http://127.0.0.1:18771/files/p1-chain.bin?size=6291456&seed=7&throttleBps=524288,expectedSize=6291456,target=-,headersRef=-,proxyRef=-',
        '1700000000100 add t1 downloading 0 0 0 add_ok,name=p1-chain.bin',
        '1700000000200 downloading t1 downloading 262144 6291456 524288 total=6291456',
        '1700000000300 snapshot t1 paused 524288 6291456 0 rev=1,target=-',
        '1700000002400 paused-frozen t1 paused 524288 6291456 0 stableMs=2000,thresholdMs=2000',
        '1700000002500 resumed t1 downloading 786432 6291456 524288 frozenBytes=524288,delta=262144',
        '1700000012000 snapshot t1 completed 6291456 6291456 0 rev=2,target=-',
        '1700000012001 completed t1 completed 6291456 6291456 0 expectedSize=6291456',
        '1700000012002 PASS t1 completed 6291456 6291456 0 all_checks_ok'
    ) -join "`n"
    $ch = Get-P1ChainLogAssessment -Text $chainText -ExpectedSize $ReAddSize
    $tests += [pscustomobject]@{ Name = '37_readd_chain_pass'; Pass = [bool]($ch.Ok -and $ch.ColumnsOk -and $ch.Monotonic -and $ch.PausedFrozenSeen -and $ch.ResumedSeen -and $ch.CompletedSeen -and $ch.PassSeen -and ($ch.LastCompleted -eq $ReAddSize) -and ($ch.KeyLines -match 'paused-frozen') -and ($ch.KeyLines -match 'resumed') -and ($ch.KeyLines -match 'PASS') -and ($ch.KeyLines -match 'all_checks_ok')); Info = ("ok={0} lines={1} reason={2}" -f $ch.Ok, $ch.LineCount, $ch.Reason) }
    $chFail = Get-P1ChainLogAssessment -Text ($chainText + "`n" + '1700000012003 FAIL t1 failed 100 6291456 0 reason=x') -ExpectedSize $ReAddSize
    $chCols = Get-P1ChainLogAssessment -Text ($chainText -replace 'add_ok,name=p1-chain\.bin', 'add_ok name') -ExpectedSize $ReAddSize
    $chSize = Get-P1ChainLogAssessment -Text ($chainText.Replace('6291456', '6291455')) -ExpectedSize $ReAddSize
    $chNonMono = Get-P1ChainLogAssessment -Text ($chainText.Replace('1700000012000 snapshot t1 completed 6291456 6291456 0 rev=2,target=-', '1700000012000 snapshot t1 completed 100 6291456 0 rev=2,target=-')) -ExpectedSize $ReAddSize
    $tests += [pscustomobject]@{ Name = '38_readd_chain_reject_bad'; Pass = [bool](((-not $chFail.Ok) -and ($chFail.Reason -eq 'fail_phase_present')) -and ((-not $chCols.Ok) -and ($chCols.Reason -eq 'columns=9')) -and ((-not $chSize.Ok)) -and ((-not $chNonMono.Ok) -and ($chNonMono.Reason -eq 'completed_not_monotonic'))); Info = ("{0}/{1}/{2}/{3}" -f $chFail.Reason, $chCols.Reason, $chSize.Reason, $chNonMono.Reason) }
    $escapedRaw = [System.Uri]::EscapeDataString('{"v":1,"ok":true,"result":{"results":[{"id":"e04a1e6ac0000001","ok":false,"error":{"code":"E_STATE","detail":"task%20secrets%20from%20an%20older%20engine%20version"}}]}}')
    $plText = ("time=1 op=resume task=e04a1e6ac0000001 result=raw code=E_STATE detail=task%20secrets%20from%20an%20older%20engine%20version%20were%20removed env_ok=true raw=" + $escapedRaw)
    $plLines = @(Get-ProbeLines -Text $plText)
    $rpLine = Test-LegacyResumeProbe -Fields $plLines[0].Fields
    $tests += [pscustomobject]@{ Name = '39_resume_probe_line_roundtrip'; Pass = [bool]($plLines.Count -eq 1 -and $rpLine.Ok -and ($rpLine.Code -eq 'E_STATE') -and ($rpLine.EnvOk -eq 'true') -and $rpLine.RawHasEState -and $rpLine.RawHasDetail); Info = ("ok={0} reason={1}" -f $rpLine.Ok, $rpLine.Reason) }

    $wire = Test-ScriptCommandWiring -Path $PSCommandPath
    $wireIssueNames = @($wire.Issues | ForEach-Object { $_.Name + '@' + $_.Line })
    $tests += [pscustomobject]@{ Name = '40_script_command_wiring'; Pass = [bool]($wire.Ok -and ($wire.ParseErrors.Count -eq 0) -and ($wire.Issues.Count -eq 0) -and ($wire.CommandCount -gt 0)); Info = ("commands={0} defined={1} dynamic={2} issues={3}" -f $wire.CommandCount, $wire.DefinedCount, $wire.DynamicCount, ($wireIssueNames -join ',')) }
    $wirePath = Join-Path $OutDir 'wiring-typo-fixture.ps1'
    $wireFixture = "function Invoke-SegmentsSafely { param([object[]]`$Segments) return `$Segments }`nInvoke-SegmentSafely -Segments @()`n"
    [System.IO.File]::WriteAllText($wirePath, $wireFixture, (New-Object System.Text.UTF8Encoding($false)))
    $wireBad = Test-ScriptCommandWiring -Path $wirePath
    Remove-Item -LiteralPath $wirePath -Force -ErrorAction SilentlyContinue
    $wireBadName = ''
    if ($wireBad.Issues.Count -gt 0) { $wireBadName = [string]$wireBad.Issues[0].Name }
    $tests += [pscustomobject]@{ Name = '41_script_command_wiring_detects_typo'; Pass = [bool]((-not $wireBad.Ok) -and ($wireBad.Issues.Count -eq 1) -and ($wireBadName -eq 'Invoke-SegmentSafely') -and $wireBad.Issues[0].LocalStyle); Info = ("ok={0} issues={1} name={2}" -f $wireBad.Ok, $wireBad.Issues.Count, $wireBadName) }

    # 42：华为 Compose dump 结构（RadioButton/行 checkable=false、checked=false）→ checked=unknown 仍可点击，坐标=文本节点中心
    $sampleHwUi = @'
<?xml version='1.0' encoding='UTF-8' standalone='yes' ?><hierarchy rotation="0"><node index="0" text="" package="cn.xdownload.mobile.dev" bounds="[0,0][1152,2256]"><node index="0" text="应用私有" package="cn.xdownload.mobile.dev" bounds="[192,605][384,662]" /><node index="1" text="" class="android.widget.RadioButton" checkable="false" checked="false" clickable="false" package="cn.xdownload.mobile.dev" bounds="[96,573][1056,693]" /><node index="2" text="公共下载目录（Download/XDownload）" package="cn.xdownload.mobile.dev" bounds="[192,720][1056,849]" /><node index="3" text="" class="android.widget.RadioButton" checkable="false" checked="false" clickable="false" package="cn.xdownload.mobile.dev" bounds="[96,696][1056,873]" /><node index="4" text="" class="android.view.View" checkable="false" checked="false" clickable="true" package="cn.xdownload.mobile.dev" bounds="[96,696][1056,873]" /></node></hierarchy>
'@
    $hwDoc = ConvertTo-UiDoc -Xml $sampleHwUi
    $hwPriv = Get-UiOptionState -Doc $hwDoc -Text '应用私有'
    $hwPub = Get-UiOptionState -Doc $hwDoc -Text '公共下载目录（Download/XDownload）'
    $hwPrivDec = Get-UiOptionClickDecision -State $hwPriv
    $hwPubDec = Get-UiOptionClickDecision -State $hwPub
    $hwOptOk = [bool]($hwPriv.Found -and ($hwPriv.Checked -eq 'unknown') -and ($hwPriv.TapSource -eq 'text_center') -and $hwPrivDec.CanTap -and ($hwPrivDec.X -eq 288) -and ($hwPrivDec.Y -eq 633) -and (Test-BoundsContainsPoint -Rect $hwPriv.Rect -X $hwPrivDec.X -Y $hwPrivDec.Y) -and $hwPub.Found -and ($hwPub.Checked -eq 'unknown') -and $hwPubDec.CanTap -and ($hwPubDec.X -eq 624) -and ($hwPubDec.Y -eq 784) -and ($hwPubDec.CheckedAux -eq 'unknown'))
    $tests += [pscustomobject]@{ Name = '42_ui_option_unknown_checked_still_tappable_text_center'; Pass = $hwOptOk; Info = ("priv={0},{1} pub={2},{3} aux={4}" -f $hwPrivDec.X, $hwPrivDec.Y, $hwPubDec.X, $hwPubDec.Y, $hwPubDec.CheckedAux) }
    $hwNoBoundsDec = Get-UiOptionClickDecision -State ([pscustomobject]@{ Found = $true; Checked = 'unknown'; Bounds = 'junk'; Rect = $null })
    $tests += [pscustomobject]@{ Name = '43_ui_option_click_decision_rejects_missing_state_or_bounds'; Pass = [bool]((-not (Get-UiOptionClickDecision -State $stMissing).CanTap) -and ((Get-UiOptionClickDecision -State $stMissing).Reason -eq 'not_found') -and (-not $hwNoBoundsDec.CanTap) -and ($hwNoBoundsDec.Reason -eq 'text_bounds_missing')); Info = ("missing={0} nobounds={1}" -f (Get-UiOptionClickDecision -State $stMissing).Reason, $hwNoBoundsDec.Reason) }

    # 44：A1 成功/失败组合（初始 probe private；点公共→mediastore；点私有→private；probe 未变→FAIL）
    $probeTextA1 = @(
        'time=1 seq=1 tag=before step=settings result=ok default_target_ref=private',
        'time=2 seq=1 tag=before step=tasks result=ok count=0',
        'time=3 seq=2 tag=after_public_1 step=settings result=ok default_target_ref=mediastore%3Adownloads',
        'time=4 seq=2 tag=after_public_1 step=tasks result=ok count=0',
        'time=5 seq=3 tag=after_private_1 step=settings result=ok default_target_ref=private',
        'time=6 seq=3 tag=after_private_1 step=tasks result=ok count=0',
        'time=7 seq=4 tag=after_public_2 step=settings result=ok default_target_ref=private',
        'time=8 seq=4 tag=after_public_2 step=tasks result=ok count=0'
    ) -join "`n"
    $rBefore = Get-UiTargetSwitchResult -Tag 'before' -Expected 'private' -Snapshot (Get-E04ProbeSnapshot -Text $probeTextA1 -Tag 'before')
    $rAfterPub = Get-UiTargetSwitchResult -Tag 'after_public_1' -Expected 'mediastore:downloads' -Snapshot (Get-E04ProbeSnapshot -Text $probeTextA1 -Tag 'after_public_1')
    $rAfterPriv = Get-UiTargetSwitchResult -Tag 'after_private_1' -Expected 'private' -Snapshot (Get-E04ProbeSnapshot -Text $probeTextA1 -Tag 'after_private_1')
    $rUnchanged = Get-UiTargetSwitchResult -Tag 'after_public_2' -Expected 'mediastore:downloads' -Snapshot (Get-E04ProbeSnapshot -Text $probeTextA1 -Tag 'after_public_2')
    $rWrong = Get-UiTargetSwitchResult -Tag 'after_public_1' -Expected 'mediastore:documents' -Snapshot (Get-E04ProbeSnapshot -Text $probeTextA1 -Tag 'after_public_1')
    $a1ComboOk = [bool]($rBefore.Ok -and ($rBefore.Actual -eq 'private') -and $rAfterPub.Ok -and ($rAfterPub.Actual -eq 'mediastore:downloads') -and $rAfterPriv.Ok -and ($rAfterPriv.Actual -eq 'private') -and (-not $rUnchanged.Ok) -and ($rUnchanged.Actual -eq 'private') -and (-not $rWrong.Ok) -and ($rWrong.Actual -eq 'mediastore:downloads'))
    $tests += [pscustomobject]@{ Name = '44_a1_target_readback_combos'; Pass = $a1ComboOk; Info = ("private={0} public={1} back={2} unchangedOk={3} wrongOk={4}" -f $rBefore.Ok, $rAfterPub.Ok, $rAfterPriv.Ok, $rUnchanged.Ok, $rWrong.Ok) }

    # 45：adb shell 参数引用（& ? 括号 单引号 空值）
    $urlQuote = Quote-DeviceShellArg -Value 'http://127.0.0.1:18771/files/p1-chain.bin?size=6291456&seed=7&throttleBps=524288'
    $urlSpecial = Quote-DeviceShellArg -Value "http://h/a(1)?x=1&y=2'z"
    $urlEmpty = Quote-DeviceShellArg -Value ''
    $quoteOk = [bool]($urlQuote -eq "'http://127.0.0.1:18771/files/p1-chain.bin?size=6291456&seed=7&throttleBps=524288'" -and $urlQuote.Contains('&seed=7&throttleBps=524288') -and $urlSpecial -eq "'http://h/a(1)?x=1&y=2'\''z'" -and $urlEmpty -eq "''")
    $tests += [pscustomobject]@{ Name = '45_device_shell_arg_quote_special_chars'; Pass = $quoteOk; Info = ("special={0} empty={1}" -f $urlSpecial, $urlEmpty) }

    # 46：reAdd fixture 日志断言（必须 seed+throttleBps 查询、status=206、rate=524288）
    $fxReAddPath = ("/files/{0}?size={1}&seed={2}&throttleBps={3}" -f $ReAddFileName, $ReAddSize, $ReAddSeed, $ReAddThrottleBps)
    $fxGood = ('2026-12-20T08:08:00.372Z REQ ts=2026-12-20T08:08:00.264Z method=GET path=' + $fxReAddPath + ' range=bytes=0-6291455 status=206 bytes=6291456 etag="xd-v1-6291456-seed7" rate=524288')
    $fxOld = '2026-12-20T08:08:00.372Z REQ ts=2026-12-20T08:08:00.264Z method=GET path=/files/p1-chain.bin?size=6291456 range=bytes=0-6291455 status=206 bytes=6291456 etag="xd-v1-6291456-seed0" rate=-'
    $fxOk = Test-FixtureReAddLog -Text $fxGood -ExpectedPath $fxReAddPath -ExpectedRate ([string]$ReAddThrottleBps)
    $fxOldOk = Test-FixtureReAddLog -Text $fxOld -ExpectedPath $fxReAddPath -ExpectedRate ([string]$ReAddThrottleBps)
    $tests += [pscustomobject]@{ Name = '46_readd_fixture_request_seed_throttle_206'; Pass = [bool]($fxOk -and (-not $fxOldOk)); Info = ("good={0} old={1} path={2}" -f $fxOk, $fxOldOk, $fxReAddPath) }

    # 47–49：A2 重命名任务判据（URL 编码 name/rel_path 解码；仅 completed 通过；4096/error 硬校验）
    $renameGood = Test-RenameTaskCompletion -Fields @{
        name = 'e04ui-conflict%20%281%29.bin'; rel_path = 'e04ui-conflict%20%281%29.bin'; state = 'completed'
        completed = '4096'; total = '4096'; error = '-'
    } -ExpectedName $ConflictRenamed -ExpectedRelPath $ConflictRenamed -ExpectedSize $ConflictSize
    $renameRealShape = Test-RenameTaskCompletion -Fields @{
        name = 'e04ui-conflict%20(1).bin'; rel_path = 'e04ui-conflict%20(1).bin'; state = 'completed'
        completed = '4096'; total = '4096'; error = '-'
    } -ExpectedName $ConflictRenamed -ExpectedRelPath $ConflictRenamed -ExpectedSize $ConflictSize
    $tests += [pscustomobject]@{ Name = '47_rename_task_completed_url_decoded_pass'; Pass = [bool]($renameGood.Ok -and ($renameGood.Name -eq 'e04ui-conflict (1).bin') -and ($renameGood.RelPath -eq 'e04ui-conflict (1).bin') -and $renameRealShape.Ok); Info = ("ok={0} name={1} rel={2} reason={3}" -f $renameGood.Ok, $renameGood.Name, $renameGood.RelPath, $renameGood.Reason) }
    $renameDone = Test-RenameTaskCompletion -Fields @{
        name = 'e04ui-conflict%20%281%29.bin'; rel_path = 'e04ui-conflict%20%281%29.bin'; state = 'done'
        completed = '4096'; total = '4096'; error = '-'
    } -ExpectedName $ConflictRenamed -ExpectedRelPath $ConflictRenamed -ExpectedSize $ConflictSize
    $renamePaused = Test-RenameTaskCompletion -Fields @{
        name = 'e04ui-conflict%20%281%29.bin'; rel_path = 'e04ui-conflict%20%281%29.bin'; state = 'paused'
        completed = '4096'; total = '4096'; error = '-'
    } -ExpectedName $ConflictRenamed -ExpectedRelPath $ConflictRenamed -ExpectedSize $ConflictSize
    $tests += [pscustomobject]@{ Name = '48_rename_task_reject_non_completed'; Pass = [bool]((-not $renameDone.Ok) -and ($renameDone.Reason -eq 'state=done') -and (-not $renamePaused.Ok) -and ($renamePaused.Reason -eq 'state=paused')); Info = ("done={0} paused={1}" -f $renameDone.Reason, $renamePaused.Reason) }
    $renameSize = Test-RenameTaskCompletion -Fields @{
        name = 'e04ui-conflict%20%281%29.bin'; rel_path = 'e04ui-conflict%20%281%29.bin'; state = 'completed'
        completed = '4095'; total = '4096'; error = '-'
    } -ExpectedName $ConflictRenamed -ExpectedRelPath $ConflictRenamed -ExpectedSize $ConflictSize
    $renameTotal = Test-RenameTaskCompletion -Fields @{
        name = 'e04ui-conflict%20%281%29.bin'; rel_path = 'e04ui-conflict%20%281%29.bin'; state = 'completed'
        completed = '4096'; total = '4095'; error = '-'
    } -ExpectedName $ConflictRenamed -ExpectedRelPath $ConflictRenamed -ExpectedSize $ConflictSize
    $renameError = Test-RenameTaskCompletion -Fields @{
        name = 'e04ui-conflict%20%281%29.bin'; rel_path = 'e04ui-conflict%20%281%29.bin'; state = 'completed'
        completed = '4096'; total = '4096'; error = 'E_IO'
    } -ExpectedName $ConflictRenamed -ExpectedRelPath $ConflictRenamed -ExpectedSize $ConflictSize
    $renameBadName = Test-RenameTaskCompletion -Fields @{
        name = 'e04ui-conflict.bin'; rel_path = 'e04ui-conflict%20%281%29.bin'; state = 'completed'
        completed = '4096'; total = '4096'; error = '-'
    } -ExpectedName $ConflictRenamed -ExpectedRelPath $ConflictRenamed -ExpectedSize $ConflictSize
    $tests += [pscustomobject]@{ Name = '49_rename_task_reject_size_error_name'; Pass = [bool]((-not $renameSize.Ok) -and ($renameSize.Reason -eq 'completed=4095') -and (-not $renameTotal.Ok) -and ($renameTotal.Reason -eq 'total=4095') -and (-not $renameError.Ok) -and ($renameError.Reason -eq 'error_present') -and (-not $renameBadName.Ok) -and ($renameBadName.Reason -eq 'name_mismatch')); Info = ("size={0} total={1} error={2} name={3}" -f $renameSize.Reason, $renameTotal.Reason, $renameError.Reason, $renameBadName.Reason) }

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

# ===================== 失败取证与收尾 =====================

function Get-FailureExtras {
    param([string]$Tag)
    $dev = Test-AdbDeviceOnline
    if (-not $dev.Online) {
        $script:DeviceOffline = $true
        Write-RunLog ("DEVICE_OFFLINE tag={0} stage=failure_evidence serial={1}" -f $Tag, $Serial)
        return
    }
    $script:DeviceOffline = $false
    try { $d = Get-UiDump -Tag ("fail-" + $Tag); Write-RunLog ("dumpLayout tag={0} ok={1} detail={2}" -f $Tag, $d.Ok, $d.Detail) } catch { Write-RunLog ("dumpLayout threw: " + $_.Exception.Message) }
    try {
        $lc = Invoke-Adb @('logcat', '-d', '-t', '800') -TimeoutMs 15000
        $sel = @($lc.Lines | Where-Object { $_ -match 'XdE04UiLegacyProbe|XdP1Harness|XdEngineRepo|XdEngineClient|XdEngineService|XdAndroidHostOps|cn\.xdownload\.mobile|AndroidRuntime|FATAL EXCEPTION' })
        [System.IO.File]::WriteAllText((Join-Path $OutDir ("logcat-{0}.txt" -f $Tag)), ($sel -join "`r`n") + "`r`n", (New-Object System.Text.UTF8Encoding($false)))
        Write-RunLog ("logcat tag={0} exit={1} matched_lines={2}" -f $Tag, $lc.ExitCode, $sel.Count)
    } catch { Write-RunLog ("logcat threw: " + $_.Exception.Message) }
    try { [void](Copy-DeviceFileToOut -RelPath $E04ProbeRelFile -FileName ("e04ui-probe-{0}.log" -f $Tag)) } catch { }
    try { [void](Copy-DeviceFileToOut -RelPath $LegacyProbeRelFile -FileName ("legacy-probe-{0}.log" -f $Tag)) } catch { }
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
    # 失败留证副本（在 pm clear 之前尝试抓取探针日志与任务文件）
    try { [void](Copy-DeviceFileToOut -RelPath $E04ProbeRelFile -FileName 'e04ui-probe.log') } catch { }
    try { [void](Copy-DeviceFileToOut -RelPath $LegacyProbeRelFile -FileName 'legacy-probe.log') } catch { }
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
    $text = ($lines -join "`r`n") + "`r`n"
    Add-Content -LiteralPath $CleanupLog -Value $text -Encoding UTF8
    Write-RunLog ("cleanup:`n" + $text)
    return @($lines | Where-Object { $_ -match '_error|uninstall_error|still_listed=True|package_present_after_uninstall=True|only_real_package=False' })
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
    if ((-not $HostPreflightOnly -or $script:PlanOnly) -and $null -eq (Get-Command $Adb -ErrorAction SilentlyContinue)) { throw ("adb_missing: " + $Adb) }
    if ($Port -lt 1024 -or $Port -gt 65535) { throw ("port_invalid: " + $Port) }
    if ($EngineTimeoutMs -lt 3000 -or $EngineTimeoutMs -gt 120000) { throw ("engine_timeout_invalid: " + $EngineTimeoutMs) }
    if ($UiTimeoutMs -lt 3000 -or $UiTimeoutMs -gt 60000) { throw ("ui_timeout_invalid: " + $UiTimeoutMs) }
    if ($TaskDoneTimeoutMs -lt 5000 -or $TaskDoneTimeoutMs -gt 120000) { throw ("task_timeout_invalid: " + $TaskDoneTimeoutMs) }
    if ($ReAddTimeoutMs -lt 10000 -or $ReAddTimeoutMs -gt 180000) { throw ("readd_timeout_invalid: " + $ReAddTimeoutMs) }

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
    } elseif (Test-Path -LiteralPath $SumsPathE04) {
        foreach ($ln in (Get-Content -LiteralPath $SumsPathE04)) {
            if ($ln -match '^([0-9A-Fa-f]{64})\s+\S*' + [regex]::Escape($apkName) + '(\s+size=(\d+))?') {
                $baselineSha = $Matches[1].ToUpperInvariant(); break
            }
        }
    }
    if ($baselineSha -eq '') { throw ("apk_sha_baseline_missing: provide -ExpectedSha256 or entry in " + $SumsPathE04) }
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
        Write-RunLog ("[WhatIf] order: A segment (E-04 UI) first -> B segment (H-03 legacy) -> re-add via P1ChainHarness; each segment has its own try/catch, A failure never skips B, any failure => FAIL, cleanup always runs")
        Write-RunLog ("[WhatIf] A1 settings UI: launch dev app -> tap 我的 -> tap 下载 -> dump defaultTargetRef card (checked/checkable only auxiliary) -> tap text-center of 公共下载目录（Download/XDownload） -> xdE04UiProbe settings.get default_target_ref=mediastore:downloads (hard criterion) -> tap text-center of 应用私有 -> probe private (hard criterion)")
        Write-RunLog ("[WhatIf] A2 conflict ask UI: run-as write 1-byte files/downloads/{0}; am start --es xdUiOpenNewTask true --es xdUiPrefillUrl {1}; tap 询问 -> tap 添加任务 -> dump dialog 目标文件已存在 -> tap 重命名 -> probe task {2} completed (URL-decoded name/rel_path, completed==total==4096, error=-) -> run-as verify original intact + new file {3} bytes; repeat add -> dialog -> tap 取消 -> dialog gone, sheet stays, task count unchanged" -f $ConflictFileName, $ConflictUrl, $ConflictRenamed, $ConflictSize)
        Write-RunLog ("[WhatIf] B legacy: force-stop + pm clear + grant; run-as write files/engine/db/tasks.json(+bak1) seed id={0} state=paused headers/proxy plaintext, no refs; normal am start; poll run-as cat tasks.json until plaintext gone, row kept paused, no headers/proxy keys; check bak chain clean/purged; am start --es xdLegacyResume {0}; poll files/legacy-probe.log and parse result.results[0] (item ok=false + error.code=E_STATE, env_ok kept; top-level ok=true is not success); recheck tasks.json; force-stop; run-as rm files/p1-chain.log; am start -W --es xdP1Url {1}; poll p1-chain.log <=100s until PASS completed {2} (8 columns, completed monotonic, paused-frozen, resumed)" -f $LegacyTaskId, $ReAddUrl, $ReAddSize)
        Write-RunLog ("[WhatIf] cleanup: stop fixture; adb reverse --remove tcp:{0} only; force-stop; KEYCODE_HOME; pm clear {1}; adb uninstall {1}; verify pm list packages xdownload only {2}" -f $Port, $Package, $RealPackage)
        $script:Result = 'WHATIF'
        $script:Reason = 'plan_only'
        $script:ExitCode = 0
    } elseif ($HostPreflightOnly) {
        $script:Stage = 'hostpreflight'
        Start-FixtureServerAndWaitHealthy
        $conflictFile = Join-Path $OutDir 'expected-conflict.bin'
        Invoke-WebRequest -UseBasicParsing -Uri $ConflictUrl -OutFile $conflictFile -TimeoutSec 60
        $ci = Get-Item -LiteralPath $conflictFile
        if ($ci.Length -ne $ConflictSize) { throw ("expected_conflict_size_mismatch: {0} != {1}" -f $ci.Length, $ConflictSize) }
        $conflictSha = (Get-FileHash -LiteralPath $conflictFile -Algorithm SHA256).Hash.ToUpperInvariant()
        Remove-Item -LiteralPath $conflictFile -Force
        $legacyFile = Join-Path $OutDir 'expected-legacy.bin'
        Invoke-WebRequest -UseBasicParsing -Uri $LegacyUrl -OutFile $legacyFile -TimeoutSec 60
        $li = Get-Item -LiteralPath $legacyFile
        if ($li.Length -ne $LegacySize) { throw ("expected_legacy_size_mismatch: {0} != {1}" -f $li.Length, $LegacySize) }
        Remove-Item -LiteralPath $legacyFile -Force
        Write-RunLog ("host preflight fixture conflict size={0} sha256={1} legacy size={2}" -f $ConflictSize, $conflictSha, $LegacySize)
        $reAddHead = Invoke-WebRequest -UseBasicParsing -Method Head -Uri $ReAddUrl -TimeoutSec 10
        $reAddHeadLen = ''
        try { $reAddHeadLen = [string]$reAddHead.Headers['Content-Length'] } catch { }
        if (($reAddHead.StatusCode -ne 200) -or ($reAddHeadLen -ne [string]$ReAddSize)) { throw ("fixture_readd_head_mismatch: status=" + $reAddHead.StatusCode + ",len=" + $reAddHeadLen) }
        Write-RunLog ("host preflight fixture readd HEAD status=200 size={0} throttleBps={1}" -f $ReAddSize, $ReAddThrottleBps)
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
        $script:Resource['conflictSha256'] = $conflictSha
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
        if (-not (Grant-NotificationPermission)) { throw 'notification_permission_grant_failed' }

        # ---------- A. E-04 Android UI（先执行；独立 try 分段） ----------
        $segA = Invoke-SegmentsSafely -Segments @([pscustomobject]@{ Name = 'e04ui'; Body = {
        $script:Stage = 'e04_ui'
        Start-NormalApp
        if (-not (Wait-EngineDir -TimeoutMs 20000)) { throw 'engine_not_initialized_ui' }
        Invoke-E04Probe -Tag 'before'
        $snapBefore = Wait-E04ProbeSnapshot -Tag 'before' -TimeoutMs 10000
        if (($null -eq $snapBefore) -or (-not $snapBefore.Found) -or ($null -eq $snapBefore.Settings)) { throw 'e04_probe_before_missing' }
        $baseTarget = [string]$snapBefore.Settings['default_target_ref']
        $baseTasksCount = -1
        if ($null -ne $snapBefore.Tasks -and $snapBefore.Tasks.ContainsKey('count')) { $baseTasksCount = [int]$snapBefore.Tasks['count'] }
        Write-RunLog ("E04_BASELINE default_target_ref={0} tasks_count={1}" -f $baseTarget, $baseTasksCount)
        if ($baseTarget -ne 'private') { throw ("ui_baseline_target_not_private: " + $baseTarget) }

        # 导航：底部「我的」→ 设置「下载」→ 默认保存位置
        $navMine = Wait-UiText -Label $TxtNavMine -Tag 'nav-tasks' -TimeoutMs $UiTimeoutMs
        if (-not $navMine.Ok) { throw 'ui_nav_mine_text_missing' }
        $mineInfos = @(Get-UiNodeInfosByText -Doc $navMine.Dump.Doc -Text $TxtNavMine)
        if ($mineInfos.Count -eq 0) { throw 'ui_nav_mine_node_missing' }
        $mine = $mineInfos[0]
        foreach ($mi in $mineInfos) { if ($mi.CenterY -gt $mine.CenterY) { $mine = $mi } }
        Invoke-SafeTap -X $mine.CenterX -Y $mine.CenterY -Label 'nav_mine'
        $dlRow = Wait-UiText -Label $TxtSettingsDownload -Tag 'settings-root' -TimeoutMs $UiTimeoutMs -Scroll -MaxScrolls 3
        if (-not $dlRow.Ok) { throw 'ui_settings_download_row_missing' }
        $dlInfos = @(Get-UiNodeInfosByText -Doc $dlRow.Dump.Doc -Text $TxtSettingsDownload)
        if ($dlInfos.Count -eq 0) { throw 'ui_settings_download_node_missing' }
        Invoke-SafeTap -X $dlInfos[0].CenterX -Y $dlInfos[0].CenterY -Label 'settings_download'
        $targetCard = Wait-UiText -Label $TxtDefaultTargetTitle -Tag 'settings-download' -TimeoutMs $UiTimeoutMs -Scroll -MaxScrolls 4
        if (-not $targetCard.Ok) { throw 'ui_default_target_card_missing' }
        $optPriv0 = Get-UiOptionState -Doc $targetCard.Dump.Doc -Text $TxtOptionPrivate
        $optPub0 = Get-UiOptionState -Doc $targetCard.Dump.Doc -Text $TxtOptionPublic
        $optPrivDec0 = Get-UiOptionClickDecision -State $optPriv0
        $optPubDec0 = Get-UiOptionClickDecision -State $optPub0
        Write-RunLog ("UI_DEFAULT_TARGET_INITIAL private_found={0} private_checked_aux={1} public_found={2} public_checked_aux={3} baseline_probe={4} private_tappable={5} public_tappable={6}" -f $optPriv0.Found, $optPriv0.Checked, $optPub0.Found, $optPub0.Checked, $baseTarget, $optPrivDec0.CanTap, $optPubDec0.CanTap)
        if (-not $optPub0.Found -or -not $optPriv0.Found) { throw 'ui_target_options_missing' }
        if (-not $optPubDec0.CanTap) { throw ("ui_public_option_not_tappable_reason=" + $optPubDec0.Reason) }
        if (-not $optPrivDec0.CanTap) { throw ("ui_private_option_not_tappable_reason=" + $optPrivDec0.Reason) }
        # 初始选中态以基线探针读到的 default_target_ref=private 为准（上方已校验）；UI dump 的 checkable/checked 仅辅助记录，可为 unknown。

        # A1 切换公共下载目录（点击文本中心 → probe 回读硬判据）
        Invoke-SafeTap -X $optPubDec0.X -Y $optPubDec0.Y -Label 'target_public'
        $readPub = Wait-E04ProbeTargetRef -Expected 'mediastore:downloads' -Tag 'after_public' -TimeoutMs $UiTimeoutMs
        $auxPubChecked = 'unknown'
        $dPubAfter = Get-UiDump -Tag 'after-public'
        if ($dPubAfter.Ok) { $auxPubChecked = [string](Get-UiOptionState -Doc $dPubAfter.Doc -Text $TxtOptionPublic).Checked }
        $a1PubOk = [bool]$readPub.Ok
        Write-RunLog ("UI_TARGET_PUBLIC engineReadback={0} expected=mediastore:downloads ok={1} attempts={2} elapsedMs={3} uiCheckedAux={4}" -f $readPub.Actual, $a1PubOk, $readPub.Attempts, $readPub.ElapsedMs, $auxPubChecked)
        Set-Criterion -Group e04ui -Name 'settingsTargetUiPublic' -Ok $a1PubOk -Reason $(if ($a1PubOk) { '' } else { "engine=" + $readPub.Actual + ",ui_checked_aux=" + $auxPubChecked })
        if (-not $a1PubOk) { throw 'settings_target_public_failed' }

        # 切回应用私有（点击文本中心 → probe 回读硬判据）
        $dPrivNow = Get-UiDump -Tag 'before-private'
        if (-not $dPrivNow.Ok) { throw 'ui_dump_failed_before_private' }
        $optPriv1 = Get-UiOptionState -Doc $dPrivNow.Doc -Text $TxtOptionPrivate
        if (-not $optPriv1.Found) { throw 'ui_private_option_missing' }
        $optPrivDec1 = Get-UiOptionClickDecision -State $optPriv1
        if (-not $optPrivDec1.CanTap) { throw ("ui_private_option_not_tappable_reason=" + $optPrivDec1.Reason) }
        Invoke-SafeTap -X $optPrivDec1.X -Y $optPrivDec1.Y -Label 'target_private'
        $readPriv = Wait-E04ProbeTargetRef -Expected 'private' -Tag 'after_private' -TimeoutMs $UiTimeoutMs
        $auxPrivChecked = 'unknown'
        $dPrivAfter = Get-UiDump -Tag 'after-private'
        if ($dPrivAfter.Ok) { $auxPrivChecked = [string](Get-UiOptionState -Doc $dPrivAfter.Doc -Text $TxtOptionPrivate).Checked }
        $a1PrivOk = [bool]$readPriv.Ok
        Write-RunLog ("UI_TARGET_PRIVATE engineReadback={0} expected=private ok={1} attempts={2} elapsedMs={3} uiCheckedAux={4}" -f $readPriv.Actual, $a1PrivOk, $readPriv.Attempts, $readPriv.ElapsedMs, $auxPrivChecked)
        Set-Criterion -Group e04ui -Name 'settingsTargetUiPrivate' -Ok $a1PrivOk -Reason $(if ($a1PrivOk) { '' } else { "engine=" + $readPriv.Actual + ",ui_checked_aux=" + $auxPrivChecked })
        if (-not $a1PrivOk) { throw 'settings_target_private_failed' }

        # A2 冲突 ask 弹窗：run-as 写占位文件
        $script:Stage = 'e04_ui_ask'
        $seedFileScript = ("mkdir -p 'files/downloads' && printf x > 'files/downloads/{0}'" -f $ConflictFileName)
        $pf = Invoke-DeviceShellScript -Script $seedFileScript
        if ($pf.ExitCode -ne 0) { throw ("placeholder_write_failed exit=" + $pf.ExitCode) }
        $phSize = Invoke-DeviceShellScript -Script ("wc -c < 'files/downloads/{0}'" -f $ConflictFileName)
        $phCnt = Invoke-DeviceShellScript -Script ("cat 'files/downloads/{0}'" -f $ConflictFileName)
        Write-RunLog ("PLACEHOLDER_WRITE size_raw={0} content={1}" -f (Get-OutputSummary -Text $phSize.Text -MaxLength 40), (Get-OutputSummary -Text $phCnt.Text -MaxLength 20))
        if (($phSize.Text.Trim() -ne '1') -or ($phCnt.Text -ne 'x')) { throw 'placeholder_verify_failed' }

        $open1 = Invoke-OpenNewTaskUi -Url $ConflictUrl
        Write-RunLog ("UI_OPEN_NEWTASK_1 exit={0} out={1}" -f $open1.ExitCode, (Get-OutputSummary -Text $open1.Text -MaxLength 160))
        $sheet1 = Wait-UiDumpContainsAll -Tag 'sheet-open' -Needles @($TxtBtnAdd, $ConflictFileName) -TimeoutMs $UiTimeoutMs
        if (-not $sheet1.Ok) {
            if (($null -ne $sheet1.Dump) -and $sheet1.Dump.Ok -and (Test-UiTextPresent -Xml $sheet1.Dump.Xml -Text $TxtBtnAdd)) { throw 'ui_sheet_url_prefill_missing' }
            throw 'ui_sheet_not_open'
        }
        $ask1 = Get-UiOptionState -Doc $sheet1.Dump.Doc -Text $TxtChipAsk
        if (-not $ask1.Found) { throw 'ui_ask_chip_missing' }
        $ask1Dec = Get-UiOptionClickDecision -State $ask1
        if (-not $ask1Dec.CanTap) { throw ("ui_ask_chip_not_tappable_reason=" + $ask1Dec.Reason) }
        Invoke-SafeTap -X $ask1Dec.X -Y $ask1Dec.Y -Label 'chip_ask'
        Write-RunLog ("UI_CHIP_ASK tap={0},{1} uiCheckedAux={2} selected_verification=dialog_after_add" -f $ask1Dec.X, $ask1Dec.Y, $ask1Dec.CheckedAux)
        Start-Sleep -Milliseconds 300
        $dSheetPre = Get-UiDump -Tag 'sheet-before-submit'
        if (-not $dSheetPre.Ok) { throw 'ui_dump_sheet_before_submit_failed' }
        $sheetRenameBounds = @()
        foreach ($x in @(Get-UiNodeInfosByText -Doc $dSheetPre.Doc -Text $TxtChipRename)) { $sheetRenameBounds += $x.Bounds }
        $sheetCancelBounds = @()
        foreach ($x in @(Get-UiNodeInfosByText -Doc $dSheetPre.Doc -Text $TxtCancel)) { $sheetCancelBounds += $x.Bounds }
        $sheetOverwriteBounds = @()
        foreach ($x in @(Get-UiNodeInfosByText -Doc $dSheetPre.Doc -Text $TxtChipOverwrite)) { $sheetOverwriteBounds += $x.Bounds }
        $sheetSkipBounds = @()
        foreach ($x in @(Get-UiNodeInfosByText -Doc $dSheetPre.Doc -Text $TxtChipSkip)) { $sheetSkipBounds += $x.Bounds }
        $addInfos = @(Get-UiNodeInfosByText -Doc $dSheetPre.Doc -Text $TxtBtnAdd)
        if ($addInfos.Count -eq 0) { throw 'ui_add_button_missing' }

        Invoke-E04Probe -Tag 'pre_add'
        $snapPreAdd = Wait-E04ProbeSnapshot -Tag 'pre_add' -TimeoutMs 10000
        $preAddCount = -1
        if ($null -ne $snapPreAdd -and $null -ne $snapPreAdd.Tasks -and $snapPreAdd.Tasks.ContainsKey('count')) { $preAddCount = [int]$snapPreAdd.Tasks['count'] }

        Invoke-SafeTap -X $addInfos[0].CenterX -Y $addInfos[0].CenterY -Label 'add_task_1'
        $dlgSw = [System.Diagnostics.Stopwatch]::StartNew()
        $dlgDump = $null
        while ($dlgSw.ElapsedMilliseconds -lt $UiTimeoutMs) {
            $dd = Get-UiDump -Tag 'ask-dialog'
            if ($dd.Ok -and (Test-UiTextPresent -Xml $dd.Xml -Text $TxtDialogTitle)) { $dlgDump = $dd; break }
            Start-Sleep -Milliseconds 300
        }
        if ($null -eq $dlgDump) { throw 'ask_dialog_not_shown' }
        $dialogShown = [bool]((Test-UiTextPresent -Xml $dlgDump.Xml -Text $TxtDialogTitle) -and (Test-UiTextPresent -Xml $dlgDump.Xml -Text $TxtDialogMessage))
        $dialogRenameInfos = @()
        foreach ($x in @(Get-UiNodeInfosByText -Doc $dlgDump.Doc -Text $TxtChipRename)) { if (-not ($sheetRenameBounds -contains $x.Bounds)) { $dialogRenameInfos += $x } }
        $dialogOverwriteInfos = @()
        foreach ($x in @(Get-UiNodeInfosByText -Doc $dlgDump.Doc -Text $TxtChipOverwrite)) { if (-not ($sheetOverwriteBounds -contains $x.Bounds)) { $dialogOverwriteInfos += $x } }
        $dialogSkipInfos = @()
        foreach ($x in @(Get-UiNodeInfosByText -Doc $dlgDump.Doc -Text $TxtChipSkip)) { if (-not ($sheetSkipBounds -contains $x.Bounds)) { $dialogSkipInfos += $x } }
        $dialogCancelInfos = @()
        foreach ($x in @(Get-UiNodeInfosByText -Doc $dlgDump.Doc -Text $TxtCancel)) { if (-not ($sheetCancelBounds -contains $x.Bounds)) { $dialogCancelInfos += $x } }
        $dialogShown = [bool]($dialogShown -and ($dialogRenameInfos.Count -ge 1) -and ($dialogOverwriteInfos.Count -ge 1) -and ($dialogSkipInfos.Count -ge 1) -and ($dialogCancelInfos.Count -ge 1))
        Write-RunLog ("ASK_DIALOG shown={0} title={1} msg={2} renameCandidates={3} overwriteCandidates={4} skipCandidates={5} cancelCandidates={6}" -f $dialogShown, (Test-UiTextPresent -Xml $dlgDump.Xml -Text $TxtDialogTitle), (Test-UiTextPresent -Xml $dlgDump.Xml -Text $TxtDialogMessage), $dialogRenameInfos.Count, $dialogOverwriteInfos.Count, $dialogSkipInfos.Count, $dialogCancelInfos.Count)
        Set-Criterion -Group e04ui -Name 'askDialogShown' -Ok $dialogShown -Reason $(if ($dialogShown) { '' } else { 'dialog_text_or_buttons_missing' })
        if (-not $dialogShown) { throw 'ask_dialog_incomplete' }
        Invoke-SafeTap -X $dialogRenameInfos[0].CenterX -Y $dialogRenameInfos[0].CenterY -Label 'dialog_rename'

        # 轮询任务完成
        $doneSw = [System.Diagnostics.Stopwatch]::StartNew()
        $renamedTask = $null
        $renameWhy = 'no_task_item'
        $pollTag = 'rename'
        while ($doneSw.ElapsedMilliseconds -lt $TaskDoneTimeoutMs) {
            Invoke-E04Probe -Tag $pollTag
            $snapR = Wait-E04ProbeSnapshot -Tag $pollTag -TimeoutMs 8000
            if ($null -ne $snapR -and $snapR.Found) {
                foreach ($ti in @($snapR.TaskItems)) {
                    $renameCheck = Test-RenameTaskCompletion -Fields $ti -ExpectedName $ConflictRenamed -ExpectedRelPath $ConflictRenamed -ExpectedSize $ConflictSize
                    if ($renameCheck.Ok) { $renamedTask = $ti; $renameWhy = 'ok' }
                    elseif ($renameCheck.Reason -ne 'name_mismatch') { $renameWhy = $renameCheck.Reason }
                }
                if ($null -ne $renamedTask) { break }
            }
            Start-Sleep -Milliseconds 600
        }
        $renameTaskOk = ($null -ne $renamedTask)
        if ($renameTaskOk) { $script:E04.renamedTaskId = [string]$renamedTask['id'] }
        Write-RunLog ("ASK_RENAME_TASK ok={0} id={1} reason={2}" -f $renameTaskOk, $script:E04.renamedTaskId, $renameWhy)
        Set-Criterion -Group e04ui -Name 'askRenameTaskDone' -Ok $renameTaskOk -Reason $(if ($renameTaskOk) { '' } else { 'renamed_task_not_done' })

        # 文件行为：原占位文件保留(1 字节 x)，新文件 4096 字节
        $origSizeR = Invoke-DeviceShellScript -Script ("wc -c < 'files/downloads/{0}'" -f $ConflictFileName)
        $origCntR = Invoke-DeviceShellScript -Script ("cat 'files/downloads/{0}'" -f $ConflictFileName)
        $newSizeR = Invoke-DeviceShellScript -Script ("wc -c < 'files/downloads/{0}'" -f $ConflictRenamed)
        $lsFiles = Invoke-DeviceShellScript -Script "ls -l files/downloads"
        [System.IO.File]::WriteAllText((Join-Path $OutDir 'files-downloads-after-rename.txt'), $lsFiles.Text, (New-Object System.Text.UTF8Encoding($false)))
        $origSizeVal = $origSizeR.Text.Trim()
        $newSizeVal = $newSizeR.Text.Trim()
        $fileBehaviorOk = [bool](($origSizeVal -eq '1') -and ($origCntR.Text -eq 'x') -and ($newSizeVal -eq ([string]$ConflictSize)))
        Write-RunLog ("ASK_RENAME_FILES orig_size={0} orig_content={1} renamed_size={2} expected={3}" -f $origSizeVal, (Get-OutputSummary -Text $origCntR.Text -MaxLength 16), $newSizeVal, $ConflictSize)
        Set-Criterion -Group e04ui -Name 'askRenameFileBehavior' -Ok $fileBehaviorOk -Reason $(if ($fileBehaviorOk) { '' } else { "orig=" + $origSizeVal + ",new=" + $newSizeVal })

        # 取消路径：再次打开 sheet → 询问 → 添加 → 弹窗 → 取消
        $open2 = Invoke-OpenNewTaskUi -Url $ConflictUrl
        Write-RunLog ("UI_OPEN_NEWTASK_2 exit={0} out={1}" -f $open2.ExitCode, (Get-OutputSummary -Text $open2.Text -MaxLength 160))
        $sheet2 = Wait-UiDumpContainsAll -Tag 'sheet-open-2' -Needles @($TxtBtnAdd, $ConflictFileName) -TimeoutMs $UiTimeoutMs
        if (-not $sheet2.Ok) {
            if (($null -ne $sheet2.Dump) -and $sheet2.Dump.Ok -and (Test-UiTextPresent -Xml $sheet2.Dump.Xml -Text $TxtBtnAdd)) { throw 'ui_sheet_url_prefill_missing_2' }
            throw 'ui_sheet_not_open_2'
        }
        $ask2 = Get-UiOptionState -Doc $sheet2.Dump.Doc -Text $TxtChipAsk
        if (-not $ask2.Found) { throw 'ui_ask_chip_missing_2' }
        $ask2Dec = Get-UiOptionClickDecision -State $ask2
        if (-not $ask2Dec.CanTap) { throw ("ui_ask_chip_not_tappable_reason_2=" + $ask2Dec.Reason) }
        Invoke-SafeTap -X $ask2Dec.X -Y $ask2Dec.Y -Label 'chip_ask_2'
        Write-RunLog ("UI_CHIP_ASK_2 tap={0},{1} uiCheckedAux={2} selected_verification=dialog_after_add" -f $ask2Dec.X, $ask2Dec.Y, $ask2Dec.CheckedAux)
        Start-Sleep -Milliseconds 300
        $dSheet2 = Get-UiDump -Tag 'sheet2-before-submit'
        if (-not $dSheet2.Ok) { throw 'ui_dump_sheet2_failed' }
        $sheet2CancelBounds = @()
        foreach ($x in @(Get-UiNodeInfosByText -Doc $dSheet2.Doc -Text $TxtCancel)) { $sheet2CancelBounds += $x.Bounds }
        $sheet2RenameBounds = @()
        foreach ($x in @(Get-UiNodeInfosByText -Doc $dSheet2.Doc -Text $TxtChipRename)) { $sheet2RenameBounds += $x.Bounds }
        $add2 = @(Get-UiNodeInfosByText -Doc $dSheet2.Doc -Text $TxtBtnAdd)
        if ($add2.Count -eq 0) { throw 'ui_add_button_missing_2' }
        Invoke-SafeTap -X $add2[0].CenterX -Y $add2[0].CenterY -Label 'add_task_2'
        $dlg2Sw = [System.Diagnostics.Stopwatch]::StartNew()
        $dlg2 = $null
        while ($dlg2Sw.ElapsedMilliseconds -lt $UiTimeoutMs) {
            $dd = Get-UiDump -Tag 'ask-dialog-2'
            if ($dd.Ok -and (Test-UiTextPresent -Xml $dd.Xml -Text $TxtDialogTitle)) { $dlg2 = $dd; break }
            Start-Sleep -Milliseconds 300
        }
        if ($null -eq $dlg2) { throw 'ask_dialog_not_shown_2' }
        $dlg2CancelInfos = @()
        foreach ($x in @(Get-UiNodeInfosByText -Doc $dlg2.Doc -Text $TxtCancel)) { if (-not ($sheet2CancelBounds -contains $x.Bounds)) { $dlg2CancelInfos += $x } }
        if ($dlg2CancelInfos.Count -eq 0) { throw 'dialog_cancel_button_missing' }
        $script:E04.preCancelTaskCount = ''
        Invoke-E04Probe -Tag 'pre_cancel'
        $snapPreCancel = Wait-E04ProbeSnapshot -Tag 'pre_cancel' -TimeoutMs 10000
        $preCancelCount = -1
        if ($null -ne $snapPreCancel -and $null -ne $snapPreCancel.Tasks -and $snapPreCancel.Tasks.ContainsKey('count')) { $preCancelCount = [int]$snapPreCancel.Tasks['count']; $script:E04.preCancelTaskCount = [string]$preCancelCount }
        Invoke-SafeTap -X $dlg2CancelInfos[0].CenterX -Y $dlg2CancelInfos[0].CenterY -Label 'dialog_cancel'
        # 等弹窗消失
        $cancelSw = [System.Diagnostics.Stopwatch]::StartNew()
        $dialogGone = $false
        while ($cancelSw.ElapsedMilliseconds -lt $UiTimeoutMs) {
            $ad = Get-UiDump -Tag 'after-cancel'
            if ($ad.Ok -and (-not (Test-UiTextPresent -Xml $ad.Xml -Text $TxtDialogTitle))) { $dialogGone = $true; $afterCancelDump = $ad; break }
            Start-Sleep -Milliseconds 300
        }
        $sheetStill = $false
        if ($dialogGone) {
            $sheetStill = [bool]((Test-UiTextPresent -Xml $ad.Xml -Text $TxtNewTaskTitle) -or (Test-UiTextPresent -Xml $ad.Xml -Text $TxtBtnAdd))
        }
        Invoke-E04Probe -Tag 'after_cancel'
        $snapAfterCancel = Wait-E04ProbeSnapshot -Tag 'after_cancel' -TimeoutMs 10000
        $afterCancelCount = -1
        $hasRenamed2 = $false
        if ($null -ne $snapAfterCancel -and $null -ne $snapAfterCancel.Tasks -and $snapAfterCancel.Tasks.ContainsKey('count')) {
            $afterCancelCount = [int]$snapAfterCancel.Tasks['count']
            foreach ($ti in @($snapAfterCancel.TaskItems)) { if ($ti.ContainsKey('name') -and ((ConvertFrom-ProbeEncodedValue -Value ([string]$ti['name'])) -eq 'e04ui-conflict (2).bin')) { $hasRenamed2 = $true } }
        }
        $origSizeC = Invoke-DeviceShellScript -Script ("wc -c < 'files/downloads/{0}'" -f $ConflictFileName)
        $newSizeC = Invoke-DeviceShellScript -Script ("wc -c < 'files/downloads/{0}'" -f $ConflictRenamed)
        $cancelOk = [bool]($dialogGone -and $sheetStill -and ($preCancelCount -ge 0) -and ($afterCancelCount -eq $preCancelCount) -and (-not $hasRenamed2) -and ($origSizeC.Text.Trim() -eq '1') -and ($newSizeC.Text.Trim() -eq ([string]$ConflictSize)))
        Write-RunLog ("ASK_CANCEL dialogGone={0} sheetStill={1} preCount={2} afterCount={3} has2={4} origSize={5} renamedSize={6}" -f $dialogGone, $sheetStill, $preCancelCount, $afterCancelCount, $hasRenamed2, $origSizeC.Text.Trim(), $newSizeC.Text.Trim())
        Set-Criterion -Group e04ui -Name 'askCancelNoSubmit' -Ok $cancelOk -Reason $(if ($cancelOk) { '' } else { 'cancel_state_mismatch' })

        # 关闭 sheet：优先点 sheet 内「取消」，否则按返回键（input 前同样断言前台）
        $dClose = Get-UiDump -Tag 'sheet-close'
        if ($dClose.Ok) {
            $cInfos = @(Get-UiNodeInfosByText -Doc $dClose.Doc -Text $TxtCancel)
            if ($cInfos.Count -gt 0) { Invoke-SafeTap -X $cInfos[0].CenterX -Y $cInfos[0].CenterY -Label 'sheet_cancel' }
        }
        [void](Copy-DeviceFileToOut -RelPath $E04ProbeRelFile -FileName 'e04ui-probe.log')
        [void](Save-Screenshot (Join-Path $OutDir 'screenshot-e04ui-final.png'))
        } })
        $e04Names = @('settingsTargetUiPublic','settingsTargetUiPrivate','askDialogShown','askRenameTaskDone','askRenameFileBehavior','askCancelNoSubmit')
        $e04AllPass = [bool]$segA.Ok
        foreach ($n in $e04Names) { if ($script:E04[$n] -ne 'PASS') { $e04AllPass = $false } }
        if ($e04AllPass) {
            $script:E04.status = 'PASS'; $script:E04.failures = @()
        } else {
            $script:E04.status = 'FAIL'
            if (-not $segA.Ok) {
                $segErrA = ([string]$segA.Error -replace '\s+', '_')
                if ($segErrA -ne '') {
                    Add-Failure $segErrA
                    $segWhyA = 'segment:' + $segErrA
                    if (-not (@($script:E04.failures) -contains $segWhyA)) { $script:E04.failures = @(@($script:E04.failures) + $segWhyA) }
                    try { Get-FailureExtras -Tag 'e04ui_segment' } catch { }
                }
            }
        }
        Write-RunLog ("SEGMENT name=e04ui ok={0} status={1}" -f $segA.Ok, $script:E04.status)

        # ---------- B. H-03 旧明文迁移与重新 add（A 之后执行；独立 try 分段） ----------
        $segB = Invoke-SegmentsSafely -Segments @([pscustomobject]@{ Name = 'legacy'; Body = {
            $script:Stage = 'legacy_prep'
            [void](Invoke-Adb @('shell', 'am', 'force-stop', $Package))
            $clrB = Invoke-Adb @('shell', 'pm', 'clear', $Package) -TimeoutMs 30000
            Write-RunLog ("PM_CLEAR_BEFORE_LEGACY exit={0} out={1}" -f $clrB.ExitCode, (Get-OutputSummary -Text $clrB.Text -MaxLength 80))
            if ($clrB.ExitCode -ne 0) { throw 'pm_clear_before_legacy_failed' }
            if (-not (Grant-NotificationPermission)) { throw 'notification_permission_grant_failed_legacy' }
        $script:Stage = 'legacy_seed'
        $seedJson = New-LegacyTasksSeed -PortValue $Port
        $tmpSeedObj = $seedJson | ConvertFrom-Json
        if (($null -eq $tmpSeedObj) -or ($tmpSeedObj.rows[0].id -ne $LegacyTaskId) -or ($tmpSeedObj.rows[0].state -ne 'paused')) { throw 'legacy_seed_selfcheck_failed' }
        [System.IO.File]::WriteAllText((Join-Path $OutDir 'legacy-seed-tasks.json'), $seedJson, (New-Object System.Text.UTF8Encoding($false)))
        [System.IO.File]::WriteAllText((Join-Path $OutDir 'legacy-seed-bak1.json'), $seedJson, (New-Object System.Text.UTF8Encoding($false)))
        # 记录原有文件（pm clear 后应为空；若有残留则在 OutDir 备份）
        $origList = Invoke-Adb @('shell', ("run-as {0} ls -la {1} 2>/dev/null || true" -f $Package, $DbDirRel)) -TimeoutMs 10000
        Write-RunLog ("LEGACY_DB_BEFORE out={0}" -f (Get-OutputSummary -Text $origList.Text -MaxLength 240))
        $bk = Invoke-AdbBinaryToFile -AdbArgs @('exec-out', ("run-as {0} cat {1}" -f $Package, $TasksJsonRelFile)) -Path (Join-Path $OutDir 'legacy-tasks-original.json') -TimeoutMs 15000
        if ($bk.ExitCode -ne 0) { try { Remove-Item -LiteralPath (Join-Path $OutDir 'legacy-tasks-original.json') -Force -ErrorAction SilentlyContinue } catch { } }
        $wr1 = Invoke-DeviceBase64Write -RelPath $TasksJsonRelFile -Text $seedJson
        $wr2 = Invoke-DeviceBase64Write -RelPath $TasksBak1RelFile -Text $seedJson
        Write-RunLog ("LEGACY_SEED_WRITE tasks_exit={0} bak1_exit={1}" -f $wr1.ExitCode, $wr2.ExitCode)
        if ($wr1.ExitCode -ne 0 -or $wr2.ExitCode -ne 0) { throw ("legacy_seed_write_failed tasks={0} bak1={1}" -f $wr1.ExitCode, $wr2.ExitCode) }
        $rb = Invoke-DeviceRunAsCat -RelPath $TasksJsonRelFile
        $rbAss = Get-TasksJsonAssessment -Text $rb.Text
        if (-not ($rbAss.Parsed -and $rbAss.HasLegacyRow -and $rbAss.ContainsAnyPlaintext -and (-not $rbAss.HasRefKeys))) { throw ("legacy_seed_readback_mismatch reason=" + $rbAss.Reason) }
        Write-RunLog "LEGACY_SEED_READBACK ok plaintext_present=true refs=false"
        $script:Legacy.seedTaskId = $LegacyTaskId

        $script:Stage = 'legacy_scrub'
        Write-RunLog "ENGINE_PREP force_stop=false normal_start=true wait=start"
        Start-NormalApp
        $engineDirOk = Wait-EngineDir -TimeoutMs $EngineTimeoutMs
        Write-RunLog ("ENGINE_PREP force_stop=false normal_start=true wait=result={0}" -f $(if ($engineDirOk) { 'ready' } else { 'timeout' }))
        if (-not $engineDirOk) { throw 'engine_not_initialized' }
        $sw = [System.Diagnostics.Stopwatch]::StartNew()
        $scrubAss = $null
        $scrubText = ''
        while ($sw.ElapsedMilliseconds -lt $EngineTimeoutMs) {
            $r = Invoke-DeviceRunAsCat -RelPath $TasksJsonRelFile
            if ($r.ExitCode -eq 0) {
                $scrubText = $r.Text
                $scrubAss = Get-TasksJsonAssessment -Text $scrubText
                if ($scrubAss.Parsed -and $scrubAss.HasLegacyRow -and (-not $scrubAss.ContainsAnyPlaintext) -and (-not $scrubAss.HasHeadersKey) -and (-not $scrubAss.HasProxyKey)) { break }
            }
            Start-Sleep -Milliseconds 400
        }
        $scrubObserved = ($null -ne $scrubAss) -and $scrubAss.Parsed -and $scrubAss.HasLegacyRow -and (-not $scrubAss.ContainsAnyPlaintext) -and (-not $scrubAss.HasHeadersKey) -and (-not $scrubAss.HasProxyKey)
        if (-not [string]::IsNullOrEmpty($scrubText)) {
            [System.IO.File]::WriteAllText((Join-Path $OutDir 'legacy-tasks-after-scrub.json'), $scrubText, (New-Object System.Text.UTF8Encoding($false)))
        }
        Write-RunLog ("LEGACY_SCRUB observed={0} row={1} state={2} headersKey={3} proxyKey={4} plaintext={5} elapsedMs={6}" -f $scrubObserved, $scrubAss.HasLegacyRow, $scrubAss.RowState, $scrubAss.HasHeadersKey, $scrubAss.HasProxyKey, $scrubAss.ContainsAnyPlaintext, $sw.ElapsedMilliseconds)
        $rowOk = ($null -ne $scrubAss) -and $scrubAss.Parsed -and $scrubAss.HasLegacyRow -and ($scrubAss.RowState -eq 'paused')
        $scrubOk = $scrubObserved -and $rowOk
        Set-Criterion -Group legacy -Name 'legacyScrub' -Ok $scrubOk -Reason $(if ($scrubOk) { '' } else { "observed=$scrubObserved,row=$rowOk" })
        Set-Criterion -Group legacy -Name 'legacyRowPreserved' -Ok $rowOk -Reason $(if ($rowOk) { '' } else { "row_present_or_state=$(if ($null -ne $scrubAss) { [string]$scrubAss.RowState } else { 'none' })" })
        if (-not $scrubOk) { throw 'legacy_scrub_not_observed' }

        # 备份链检查：bak1..bak3 若存在须不含明文；清除轮换备份属实现预期。
        $dbList = Invoke-Adb @('shell', ("run-as {0} ls {1}" -f $Package, $DbDirRel)) -TimeoutMs 10000
        Write-RunLog ("LEGACY_DB_AFTER out={0}" -f (Get-OutputSummary -Text $dbList.Text -MaxLength 240))
        $bakPlain = $true
        $bakPresent = @()
        # 主文件写入与清除轮换备份在同一启动流程内完成，留 4s 重试窗口避免读写时序假失败。
        for ($bakAttempt = 0; $bakAttempt -lt 10; $bakAttempt++) {
            $bakPlain = $false
            $bakPresent = @()
            foreach ($n in 1..3) {
                $rel = ("{0}/tasks.json.bak{1}" -f $DbDirRel, $n)
                $br = Invoke-DeviceRunAsCat -RelPath $rel
                if ($br.ExitCode -eq 0 -and -not [string]::IsNullOrEmpty($br.Text)) {
                    $bakPresent += $n
                    [System.IO.File]::WriteAllText((Join-Path $OutDir ("legacy-tasks-bak{0}-after-scrub.json" -f $n)), $br.Text, (New-Object System.Text.UTF8Encoding($false)))
                    if (Test-TextContainsLegacyPlaintext -Text $br.Text) { $bakPlain = $true }
                }
            }
            if (-not $bakPlain) { break }
            Start-Sleep -Milliseconds 400
        }
        $backupOk = (-not $bakPlain)
        Write-RunLog ("LEGACY_BACKUP present={0} contains_plaintext={1}" -f (($bakPresent -join ',')), $bakPlain)
        Set-Criterion -Group legacy -Name 'legacyBackupClean' -Ok $backupOk -Reason $(if ($backupOk) { '' } else { 'backup_contains_plaintext' })

        # 触发 resume 探针：期望 E_STATE 显式错误
        $script:Stage = 'legacy_resume'
        $rs = Invoke-LegacyResumeProbe -TaskId $LegacyTaskId
        Write-RunLog ("LEGACY_RESUME_SENT exit={0} out={1}" -f $rs.ExitCode, (Get-OutputSummary -Text $rs.Text -MaxLength 160))
        if ($rs.ExitCode -ne 0) { throw 'legacy_resume_intent_failed' }
        $rsw = [System.Diagnostics.Stopwatch]::StartNew()
        $resumeLine = $null
        while ($rsw.ElapsedMilliseconds -lt 12000) {
            $pl = Invoke-DeviceRunAsCat -RelPath $LegacyProbeRelFile
            if ($pl.ExitCode -eq 0) {
                foreach ($line in @(Get-ProbeLines -Text $pl.Text)) {
                    $f = $line.Fields
                    if ($f.ContainsKey('op') -and ($f['op'] -eq 'resume') -and $f.ContainsKey('task') -and ($f['task'] -eq $LegacyTaskId) -and $f.ContainsKey('result')) {
                        $resumeLine = $f
                    }
                }
                if ($null -ne $resumeLine) { break }
            }
            Start-Sleep -Milliseconds 400
        }
        $eStateOk = $false
        $probeAss = $null
        if ($null -ne $resumeLine) {
            $probeAss = Test-LegacyResumeProbe -Fields $resumeLine
            $script:Legacy.probeRawCode = $probeAss.Code
            $script:Legacy.probeEnvOk = $probeAss.EnvOk
            $script:Legacy.probeDetail = $probeAss.Detail
            $script:Legacy.probeRawStatus = [string]$resumeLine['result']
            $eStateOk = [bool]$probeAss.Ok
            Write-RunLog ("LEGACY_RESUME_PROBE result={0} code={1} env_ok={2} detail_match={3} raw_has_E_STATE={4} raw_has_detail={5} raw_len={6} reason={7}" -f $resumeLine['result'], $probeAss.Code, $probeAss.EnvOk, $probeAss.DetailMatch, $probeAss.RawHasEState, $probeAss.RawHasDetail, $probeAss.Raw.Length, $probeAss.Reason)
        }
        [void](Copy-DeviceFileToOut -RelPath $LegacyProbeRelFile -FileName 'legacy-probe.log')
        $probeWhy = 'no_probe_line'
        if ($null -ne $probeAss) { $probeWhy = "code=" + $script:Legacy.probeRawCode + ",reason=" + $probeAss.Reason }
        Set-Criterion -Group legacy -Name 'legacyResumeEState' -Ok $eStateOk -Reason $(if ($eStateOk) { '' } else { $probeWhy })
        if (-not $eStateOk) { throw 'legacy_resume_e_state_not_observed' }

        # resume 后再次核对 tasks.json：明文仍无、任务行仍在 paused
        $afterR = Invoke-DeviceRunAsCat -RelPath $TasksJsonRelFile
        $assAfterR = Get-TasksJsonAssessment -Text $afterR.Text
        if ($afterR.ExitCode -eq 0) { [System.IO.File]::WriteAllText((Join-Path $OutDir 'legacy-tasks-after-resume.json'), $afterR.Text, (New-Object System.Text.UTF8Encoding($false))) }
        if (-not ($assAfterR.Parsed -and $assAfterR.HasLegacyRow -and (-not $assAfterR.ContainsAnyPlaintext) -and (-not $assAfterR.HasHeadersKey) -and (-not $assAfterR.HasProxyKey))) {
            Set-Criterion -Group legacy -Name 'legacyScrub' -Ok $false -Reason 'scrub_lost_after_resume'
            throw 'legacy_tasks_json_changed_after_resume'
        }

        # H-03：resume 返回 E_STATE 且 tasks.json 复核后，用现成 P1ChainHarness 重新 add 并跑完整链路
        $script:Stage = 'legacy_readd'
        [void](Invoke-Adb @('shell', 'am', 'force-stop', $Package))
        $rmLog = Invoke-DeviceShellScript -Script ("rm -f {0}" -f (Quote-RemoteShellPath $ReAddLogRelFile))
        Write-RunLog ("READD_LOG_CLEAR exit={0}" -f $rmLog.ExitCode)
        if ($rmLog.ExitCode -ne 0) {
            Set-Criterion -Group legacy -Name 'reAddPass' -Ok $false -Reason 'readd_log_clear_failed'
            try { Get-FailureExtras -Tag 'readd' } catch { }
            throw 'readd_log_clear_failed'
        }
        $logGone = Invoke-DeviceRunAsCat -RelPath $ReAddLogRelFile
        if ($logGone.ExitCode -eq 0 -and -not [string]::IsNullOrEmpty($logGone.Text)) {
            Set-Criterion -Group legacy -Name 'reAddPass' -Ok $false -Reason 'readd_log_not_removed'
            try { Get-FailureExtras -Tag 'readd' } catch { }
            throw 'readd_log_not_removed'
        }
        Write-RunLog "READD_APP_RESTART force_stop=true cold_start=true target=private"
        $ra = Invoke-Adb @('shell', 'am', 'start', '-W', '-n', ("{0}/{1}" -f $Package, $Activity), '--es', 'xdP1Url', (Quote-DeviceShellArg $ReAddUrl)) -TimeoutMs 20000
        Write-RunLog ("READD_SENT exit={0} out={1}" -f $ra.ExitCode, (Get-OutputSummary -Text $ra.Text -MaxLength 160))
        if ($ra.ExitCode -ne 0) {
            Set-Criterion -Group legacy -Name 'reAddPass' -Ok $false -Reason 'readd_intent_failed'
            [void](Copy-DeviceFileToOut -RelPath $ReAddLogRelFile -FileName 'p1-chain-readd-fail.log')
            try { Get-FailureExtras -Tag 'readd' } catch { }
            throw 'readd_intent_failed'
        }
        $reAddText = ''
        $reAddAss = $null
        $reAddSw = [System.Diagnostics.Stopwatch]::StartNew()
        while ($reAddSw.ElapsedMilliseconds -lt $ReAddTimeoutMs) {
            $lg = Invoke-DeviceRunAsCat -RelPath $ReAddLogRelFile
            if ($lg.ExitCode -eq 0 -and -not [string]::IsNullOrEmpty($lg.Text)) {
                $reAddText = $lg.Text
                $reAddAss = Get-P1ChainLogAssessment -Text $reAddText -ExpectedSize $ReAddSize
                if ($reAddAss.Ok) { break }
                if ($reAddAss.Reason -eq 'fail_phase_present') { break }
            }
            Start-Sleep -Milliseconds 500
        }
        if (-not [string]::IsNullOrEmpty($reAddText)) {
            [System.IO.File]::WriteAllText((Join-Path $OutDir 'p1-chain-readd.log'), $reAddText, (New-Object System.Text.UTF8Encoding($false)))
        }
        $reAddReason = ''
        if ($null -eq $reAddAss) {
            $reAddReason = 'readd_log_missing'
        } elseif (-not $reAddAss.Ok) {
            $reAddReason = ('readd_chain_invalid_' + ([string]$reAddAss.Reason -replace '[^A-Za-z0-9_.-]', '_'))
        }
        if ($reAddReason -eq '') {
            Set-Criterion -Group legacy -Name 'reAddPass' -Ok $true
            $script:Legacy.reAddTaskId = $reAddAss.TaskId
            $script:Legacy.reAddKey = ($reAddAss.KeyLines -replace '\s+', ' ')
            Write-RunLog ("READD_RESULT reAddPass=true task={0} lines={1} completed={2} total={3} elapsedMs={4}" -f $reAddAss.TaskId, $reAddAss.LineCount, $reAddAss.LastCompleted, $reAddAss.LastTotal, $reAddSw.ElapsedMilliseconds)
            foreach ($kl in @($reAddAss.KeyLines -split "`n")) { Write-RunLog ("READD_KEY " + $kl) }
            try {
                $fixtureLogText = ''
                if (Test-Path -LiteralPath $FixtureLog) { $fixtureLogText = Read-TextFileShared -Path $FixtureLog }
                $reAddPath = ("/files/{0}?size={1}&seed={2}&throttleBps={3}" -f $ReAddFileName, $ReAddSize, $ReAddSeed, $ReAddThrottleBps)
                $fxThrottleOk = Test-FixtureReAddLog -Text $fixtureLogText -ExpectedPath $reAddPath -ExpectedRate ([string]$ReAddThrottleBps)
                Write-RunLog ("READD_FIXTURE_REQ throttled_206={0} expectedPath={1} rate={2}" -f $fxThrottleOk, $reAddPath, $ReAddThrottleBps)
            } catch { Write-RunLog ("READD_FIXTURE_REQ read_failed " + $_.Exception.Message) }
            $afterAdd = Invoke-DeviceRunAsCat -RelPath $TasksJsonRelFile
            if ($afterAdd.ExitCode -eq 0) {
                [System.IO.File]::WriteAllText((Join-Path $OutDir 'legacy-tasks-after-readd.json'), $afterAdd.Text, (New-Object System.Text.UTF8Encoding($false)))
            }
        } else {
            Set-Criterion -Group legacy -Name 'reAddPass' -Ok $false -Reason $reAddReason
            [void](Copy-DeviceFileToOut -RelPath $ReAddLogRelFile -FileName 'p1-chain-readd-fail.log')
            Write-RunLog ("READD_FAIL reason={0} elapsedMs={1}" -f $reAddReason, $reAddSw.ElapsedMilliseconds)
            try { Get-FailureExtras -Tag 'readd' } catch { }
            throw $reAddReason
        }
        } })
        $lgNames = @('legacyScrub','legacyBackupClean','legacyRowPreserved','legacyResumeEState','reAddPass')
        $lgAllPass = [bool]$segB.Ok
        foreach ($n in $lgNames) { if ($script:Legacy[$n] -ne 'PASS') { $lgAllPass = $false } }
        if ($lgAllPass) {
            $script:Legacy.status = 'PASS'; $script:Legacy.failures = @()
        } else {
            $script:Legacy.status = 'FAIL'
            if (-not $segB.Ok) {
                $segErrB = ([string]$segB.Error -replace '\s+', '_')
                if ($segErrB -ne '') {
                    Add-Failure $segErrB
                    $segWhyB = 'segment:' + $segErrB
                    if (-not (@($script:Legacy.failures) -contains $segWhyB)) { $script:Legacy.failures = @(@($script:Legacy.failures) + $segWhyB) }
                    if (-not $segErrB.StartsWith('readd_')) {
                        try { Get-FailureExtras -Tag 'legacy_segment' } catch { }
                    }
                }
            }
        }
        Write-RunLog ("SEGMENT name=legacy ok={0} status={1}" -f $segB.Ok, $script:Legacy.status)
        Write-RunLog ("E04_STATUS={0} LEGACY_STATUS={1}" -f $script:E04.status, $script:Legacy.status)
        if (($script:Failures.Count -eq 0) -and ($script:E04.status -eq 'PASS') -and ($script:Legacy.status -eq 'PASS')) {
            $script:Result = 'PASS'; $script:Reason = 'e04ui_and_legacy_criteria_passed'; $script:ExitCode = 0
        } else {
            $script:Stage = 'summary'
            if ($script:Failures.Count -eq 0) { Add-Failure 'criteria_not_all_pass' }
            try { Get-FailureExtras -Tag 'summary' } catch { }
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
    # 最终判定（仅设备运行阶段）
    if (-not $script:PlanOnly -and -not $HostPreflightOnly -and -not $SelfTest) {
        if (($script:Failures.Count -gt 0) -and ($script:Result -eq 'PASS')) { $script:Result = 'FAIL'; $script:Reason = 'criteria_failed'; $script:ExitCode = 1 }
        if ($script:Result -eq 'PASS') {
            $e04NamesF = @('settingsTargetUiPublic','settingsTargetUiPrivate','askDialogShown','askRenameTaskDone','askRenameFileBehavior','askCancelNoSubmit')
            $lgNamesF = @('legacyScrub','legacyBackupClean','legacyRowPreserved','legacyResumeEState','reAddPass')
            foreach ($n in $e04NamesF) { if ($script:E04[$n] -ne 'PASS') { $script:Result = 'FAIL'; $script:Reason = 'criteria_not_all_pass'; $script:ExitCode = 1; Add-Failure ('not_passed:' + $n) } }
            foreach ($n in $lgNamesF) { if ($script:Legacy[$n] -ne 'PASS') { $script:Result = 'FAIL'; $script:Reason = 'criteria_not_all_pass'; $script:ExitCode = 1; Add-Failure ('not_passed:' + $n) } }
            if ($script:E04.status -ne 'PASS') { $script:E04.status = 'FAIL'; $script:Result = 'FAIL'; $script:Reason = 'criteria_not_all_pass'; $script:ExitCode = 1 }
            if ($script:Legacy.status -ne 'PASS') { $script:Legacy.status = 'FAIL'; $script:Result = 'FAIL'; $script:Reason = 'criteria_not_all_pass'; $script:ExitCode = 1 }
        }
    }
    if (-not $SelfTest) {
        $resultObj = [ordered]@{
            result = $script:Result; reason = $script:Reason; timestamp = (Get-Date).ToString('o')
            serial = $Serial; port = $Port; package = $Package; realPackage = $RealPackage
            outDir = $OutDir; stage = $script:Stage
            apk = $Apk; apkSha256 = $script:Resource['apkSha256']; apkSize = $script:Resource['apkSize']
            scriptSha256 = $script:Resource['scriptSha256']
            e04ui = $script:E04
            legacy = $script:Legacy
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
