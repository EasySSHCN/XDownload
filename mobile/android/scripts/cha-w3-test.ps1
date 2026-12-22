#requires -Version 5.1
<#
.SYNOPSIS
  CH-A W3 窗口脚本（由 cha-w2-test.ps1 复制改造）：XDownload 手机端 P1 设备端到端加密探针（H-02 / H-03）
  + 分享接收（冷启/运行中预填）+ R2（defaultTargetRef 合法/非法/恢复、private 删除/abort remove）
  （debug 包 cn.xdownload.mobile.dev）。受测 APK：build/apk/XDownload-Mobile-P2-w3-debug.apk
  （含 xdSecretRef 注入、xdP1HeadersRef/xdP1ProxyRef 透传、xdSafVerify、xdR2Probe、share-probe.log）。
  不依赖人工选树（SAF 属 W2 窗口）；W3 后台限制/开机/权限撤销（R4/R7）不在本脚本范围。

.DESCRIPTION
  流程：主机侧校验（APK SHA/包名、参数）→ 设备在线/解锁/前台预检 → 启动 fixture-server（--log-header X-Xd-Probe）→
  安装 dev APK → 等待包可见 → force-stop → pm clear → pm grant POST_NOTIFICATIONS（回读 dumpsys package granted=true）→
  H-02 SecretStore 探针：先 put headersRef 并轮询 op=put result=ok readback=match，再 put proxyRef（am start --es xdSecretRef/--es xdSecretValue）→
  run-as cat files/secretstore-probe.log 要求两 ref 均 op=put result=ok readback=match；run-as cat shared_prefs/xd_secret_store.xml
  核对仅 v1:… 密文信封、不含明文占位值 → 重启后 get 探针 result=ok readback=present →
  引擎预热：force-stop → 普通启动 → 前台 + files/engine ≤20s（ENGINE_PREP 日志）→
  H-03 主链：logcat -c（断言 exit=0）→ am start --es xdP1Url '<deviceUrl>' --es xdP1HeadersRef <ref> --es xdP1ProxyRef <ref> →
  轮询 files/p1-chain.log 直到 PASS/FAIL → fixture.log 核对 hdr.x-xd-probe=<SHA256(占位值)> 与 note=proxy_absolute_form →
  run-as cat files/engine/db/tasks.json 核对含 headers_ref/proxy_ref、无 headers/proxy 值键与占位明文（任务 URL 在 uris 中属正常态）→
  force-stop + logcat -c（断言 exit=0）+ 无 extra 重开 → logcat 核对重启后 resolveSecret ok（headers/proxy）→
  H-02 删除探针：remove result=ok readback=absent，随后 get readback=absent →
  分享：force-stop 冷启 ACTION_SEND（share-probe.log via=onCreate + uiautomator dump 预填）→ 运行中再发（via=onNewIntent），
  不自动提交（tasks.json 不含分享 URL）→ R2 探针（xdR2Probe，可选 -SkipR2，轮询上限 90s）→
  无论成败固定收尾：停 fixture、仅 reverse --remove tcp:<port>、force-stop、回桌面、pm clear、
  adb uninstall cn.xdownload.mobile.dev、核对 pm list packages 仅真实包。全程不触碰真实包 cn.xdownload.mobile。
  -WhatIf：只做主机侧校验并打印计划执行的设备/服务操作，不启动服务、不执行任何设备命令。
  -HostPreflightOnly：主机侧预检子集（APK/参数校验 + 启动 fixture-server + HTTP /healthz +
  预期内容哈希 + 运行中只读共享方式读取 fixture.log），之后停掉 fixture-server；不调用 adb/不碰设备。
  -SelfTest：主机侧纯函数单测（权限弹窗/通知/超时/引号 + W2 SAF helper 回归 + W3 探针日志/tasks.json/夹具注入/R2 判定）。
  fixture-server 的重定向文件 fixture-stdout.raw.log / fixture-stderr.raw.log 在运行期绝不读取；
  就绪判定只走 HTTP GET /healthz（最多等 10s）。

.NOTES
  退出码：0 = PASS 且收尾成功；1 = FAIL（含收尾失败/SAF 选树失败或超时）；2 = ABORT（参数/主机校验/设备预检未通过）。
  真机通道审批与 coord_release 由窗口 runner 负责，本脚本不调用 coord。
#>
param(
    [string]$Serial = '192.168.200.161:5555',
    [int]$Port = 18766,
    [string]$Apk = '',
    [string]$OutDir = '',
    [int]$SizeBytes = 6291456,
    [int]$ThrottleBps = 524288,
    [string]$PublicDirName = 'p1-chain.bin',
    [string]$ExpectedSha256 = '',
    [int]$TimeoutSec = 90,
    [int]$EnginePrepTimeoutMs = 20000,
    [string]$SafTreeDocIdContains = 'Download/XDownload',
    [string]$Adb = 'adb',
    [string]$Node = 'node',
    [string]$HeadersRef = 'xd-probe-headers',
    [string]$ProxyRef = 'xd-probe-proxy',
    [string]$HeaderName = 'X-Xd-Probe',
    [string]$HeaderProbeValue = 'xd-probe-token-7f3a',
    [int]$ChainTimeoutSec = 90,
    [switch]$SkipShare,
    [switch]$SkipR2,
    [switch]$WhatIf,
    [switch]$HostPreflightOnly,
    [switch]$SelfTest,
    [string]$SelfTestXml = ''
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 2.0
$script:PlanOnly = [bool]$WhatIf
$script:Serial = $Serial

# 固定测试专用包；真实包 cn.xdownload.mobile 在本脚本中绝不出现于任何命令。
$Package = 'cn.xdownload.mobile.dev'
$Activity = 'cn.xdownload.mobile.MainActivity'
$ChainLogRel = 'files/p1-chain.log'
$Seed = 7
$PublicDirName = $PublicDirName.Trim()
$SafTreeDocIdContains = $SafTreeDocIdContains.Trim()
# 默认夹具（6291456 bytes / seed=7）的主机预期内容哈希；仅作默认参数下的常量绑定与 SelfTest 校验。
$DefaultExpectedContentSha256 = 'D65B2C1DF3CB7C8B5AAB9C61646E781A0EC1C80EF6762D3C9D793C7C6BF8B7BB'
# W1 MediaStore 公共目录常量保留作既有 helper/SelfTest 回归；W2 主判据走 SAF 文档。
$PublicRelDir = 'Download/XDownload'
$MediaDownloadsUri = 'content://media/external/downloads'
# SAF（ExternalStorageProvider）常量；saf-tree.txt 的 persisted_flags 由 MainActivity 按 isReadPermission/isWritePermission 汇总为数值位图（READ=1, WRITE=2）。
$SafProviderAuthority = 'com.android.externalstorage.documents'
$SafTreeRelFile = 'files/saf-tree.txt'
$SafPickTimeoutMs = 180000
$SafWaitLogIntervalMs = 5000
# W3 探针与设备证据文件（run-as cat 读取）
$SecretProbeRelFile = 'files/secretstore-probe.log'
$SecretPrefsRelFile = 'shared_prefs/xd_secret_store.xml'
$ShareProbeRelFile = 'files/share-probe.log'
$R2ProbeRelFile = 'files/r2-probe.log'
$TasksJsonRelFile = 'files/engine/db/tasks.json'
# M4：R2 探针内部 ready 15s + private complete 30s + abort active 15s + settings 往返，轮询上限取 90s。
$R2PollTimeoutSec = 90
$W3ShareUrl1 = ''
$W3ShareUrl2 = ''
$W3HeaderSha = ''
$script:W3 = [ordered]@{
    status = 'NOT_RUN'; failures = @()
    secretPutHeaders = 'NOT_RUN'; secretPutProxy = 'NOT_RUN'; secretPrefsNoPlaintext = 'NOT_RUN'; secretPrefsEnvelope = 'NOT_RUN'
    secretGetAfterRestart = 'NOT_RUN'; secretDelete = 'NOT_RUN'; secretGetAfterDelete = 'NOT_RUN'
    chainTerminal = 'NOT_RUN'; fixtureHeaderInjected = 'NOT_RUN'; fixtureProxyInjected = 'NOT_RUN'
    tasksJsonRefs = 'NOT_RUN'; tasksJsonNoPlaintext = 'NOT_RUN'; restartReresolve = 'NOT_RUN'
    shareCold = 'NOT_RUN'; shareWarm = 'NOT_RUN'; shareNotSubmitted = 'NOT_RUN'; r2 = 'NOT_RUN'
}
# 系统通知权限弹窗（Android 12/EMUI：GrantPermissionsActivity）；只认该包名下发的弹窗。
$PermissionControllerPackage = 'com.android.permissioncontroller'
$PermDumpRemote = '/sdcard/xd-perm.xml'

$ScriptDir = $PSScriptRoot
$AndroidDir = Split-Path -Parent $ScriptDir
$MobileDir = Split-Path -Parent $AndroidDir
$RepoRoot = Split-Path -Parent $MobileDir
$ServerScript = Join-Path (Join-Path $MobileDir 'tools') 'fixture-server\server.mjs'
$FixtureRoot = Join-Path (Join-Path $MobileDir 'contracts') 'examples'
$SumsPath = Join-Path (Join-Path $AndroidDir 'build') 'SHA256SUMS.txt'
$SumsPathSaf = Join-Path (Join-Path (Join-Path $AndroidDir 'build') 'saf') 'SHA256SUMS.txt'
$SumsPathW3 = Join-Path (Join-Path (Join-Path $AndroidDir 'build') 'w3') 'SHA256SUMS.txt'

if ([string]::IsNullOrWhiteSpace($OutDir)) {
    if ($SelfTest) {
        # 解析单测为纯主机动作，不污染证据目录。
        $OutDir = Join-Path ([System.IO.Path]::GetTempPath()) 'xd-cha-selftest'
    } else {
        $OutDir = Join-Path (Join-Path (Join-Path $MobileDir 'docs') 'p1\evidence') ('cha-w3-' + (Get-Date -Format 'yyyyMMdd-HHmmss'))
    }
}
$OutDir = [System.IO.Path]::GetFullPath($OutDir)
if (-not (Test-Path -LiteralPath $OutDir)) { New-Item -ItemType Directory -Path $OutDir -Force | Out-Null }

if ([string]::IsNullOrWhiteSpace($Apk)) {
    $Apk = Join-Path (Join-Path (Join-Path $AndroidDir 'build') 'apk') 'XDownload-Mobile-P2-w3-debug.apk'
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
$script:FixtureLogNeedPostStopRead = $false
$script:Resource = [ordered]@{}
$script:HostopsCriteria = [ordered]@{ status = 'NOT_EVALUATED'; failures = @() }
$script:CompletionNotification = [ordered]@{ status = 'NOT_EVALUATED'; reason = 'not_evaluated' }
$script:ProgressNotification = [ordered]@{ status = 'not_captured'; attempts = 0; record_id = ''; text = ''; hit_file = '' }
$script:Saf = [ordered]@{
    status = 'NOT_RUN'; pickOutcome = 'not_run'; safTreeRaw = ''; safTreeResult = ''; safTreeUri = ''; safTreePersistedFlags = '';
    safTreeRequestedFlags = ''; safTreeError = ''; safTargetRef = ''; safPickerElapsedMs = 0; safTreeDocId = '';
    safDocumentUri = ''; safDocId = ''; safDocumentQueryOk = $false; safDocumentQueryFailure = ''; safDocumentDisplayName = '';
    safDocumentSize = ''; safDocumentSha = ''; safDocumentReadExit = -1; physicalPath = ''; physicalSha = '';
    physicalLsExit = -1; cleanupDocDelete = 'not_attempted'; cleanupPhysicalDelete = 'not_attempted';
    cleanupDocumentAbsent = $false; cleanupPhysicalAbsent = $false
}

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

# 在线检测的 serial 归一化（纯函数）：空/空白时回落到脚本全局 serial，兼容无参调用（W2 实证：无参曾恒判 offline）。
function Resolve-AdbSerial {
    param([string]$Serial = '', [string]$DefaultSerial = '')
    if ([string]::IsNullOrWhiteSpace($Serial)) { return ([string]$DefaultSerial).Trim() }
    return $Serial.Trim()
}

# 设备在线检测：adb devices（10s 超时）；命令失败或超时均按离线处理。
# Serial 省略或为空时使用脚本全局 serial（失败取证/清理的无参调用不再误判离线）。
function Test-AdbDeviceOnline {
    param([string]$Serial = '', [int]$TimeoutMs = 10000)
    $effectiveSerial = Resolve-AdbSerial -Serial $Serial -DefaultSerial ([string]$script:Serial)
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

# Android /system/bin/sh 安全引用（纯函数）：单引号串内空格、括号、反斜杠、中文均按字面处理；
# 路径内单引号按 POSIX sh 规则写成 '\''（闭合-转义-重开），返回值可直接拼进 adb shell 远程命令串。
function Quote-RemoteShellPath {
    param([string]$Path)
    if ($null -eq $Path) { $Path = '' }
    return ("'" + $Path.Replace("'", "'\''") + "'")
}

# ===================== W2 SAF 纯函数（-SelfTest 直接调用，无需 adb） =====================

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

# 严格百分号解码：每个 % 后必须两位 hex，字节流必须是合法 UTF-8（与 SafTarget.percentDecode 对齐）。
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

# 解析 files/saf-tree.txt（UTF-8，每行 key=value；实际字段见 w10-saf-increment.md §3）。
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

# 解析 ExternalStorageProvider tree URI：content://<authority>/tree/<percent-encoded docId>。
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

# persisted_flags 位图：READ=1, WRITE=2（MainActivity 由 isReadPermission/isWritePermission 汇总）；数值 3 即满足。
# 文档字段为数值；此处兼容 read|write 文本写法仅用于解析稳健性，设备预期仍为数值 3。
function Test-SafPersistedFlags {
    param([string]$PersistedFlags)
    if ([string]::IsNullOrWhiteSpace($PersistedFlags)) { return $false }
    $s = $PersistedFlags.Trim()
    $n = 0
    if ([int]::TryParse($s, [ref]$n)) { return (($n -band 3) -eq 3) }
    $tokens = @($s.ToLowerInvariant() -split '[|,\s]+' | Where-Object { $_ -ne '' })
    return (($tokens -contains 'read') -and ($tokens -contains 'write'))
}

# 选树整体判定：saf-tree.txt result=ok + URI 结构 + primary + docId 包含参数 + persisted READ|WRITE。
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
    $r.Ok = $true
    $r.SafTreeUri = $parsed.Uri
    $r.TargetRef = 'saf:' + $parsed.Uri
    $r.TreeDocId = $tree.TreeDocId
    $r.RelPath = $tree.RelPath
    $r.PhysicalDir = $tree.PhysicalDir
    return $r
}

function Get-SafDocumentUris {
    param($Tree, [string]$FileName)
    $r = [pscustomobject]@{ DocId = ''; DocumentUri = ''; QueryCommand = ''; ReadCommand = ''; PhysicalPath = '' }
    if ($null -eq $Tree -or (-not $Tree.Valid) -or [string]::IsNullOrWhiteSpace($FileName)) { return $r }
    if (($FileName -match '/') -or ($FileName -match '[\\:*?"<>|\x00-\x1F\x7F]')) { return $r }
    $treeEnc = ConvertTo-SafPercentEncoded -Value $Tree.TreeDocId
    $docId = $Tree.TreeDocId.TrimEnd('/') + '/' + $FileName
    $docEnc = ConvertTo-SafPercentEncoded -Value $docId
    $docUri = ("content://{0}/tree/{1}/document/{2}" -f $Tree.Authority, $treeEnc, $docEnc)
    $r.DocId = $docId
    $r.DocumentUri = $docUri
    $r.QueryCommand = 'content query --uri ' + (Quote-RemoteShellPath $docUri)
    $r.ReadCommand = 'content read --uri ' + (Quote-RemoteShellPath $docUri)
    if ($Tree.IsPrimary) { $r.PhysicalPath = $Tree.PhysicalDir.TrimEnd('/') + '/' + $FileName }
    return $r
}

# SAF 文档 URI 查询结果判定（content query 输出与 MediaStore 同为 Row: N key=value, ... 形状）。
# QueryOk=True 仅当 provider 查询成功、存在行、_display_name 与 _size 均匹配；失败原因逐项保留。
function Get-SafDocumentQueryAssessment {
    param([string]$Text, [int]$ExitCode, [string]$ExpectedDisplayName, [int]$ExpectedSize)
    $r = [pscustomobject]@{
        QueryOk = $false; ProviderQueryOk = $false; RowFound = $false; DisplayName = ''; Size = ''; Reason = ''; Rows = 0
    }
    $failure = Get-MediaStoreQueryFailureReason -Text $Text -ExitCode $ExitCode -Projection ''
    if ($failure -ne '') { $r.Reason = ('saf_document_query_failed:' + $failure); return $r }
    $r.ProviderQueryOk = $true
    $rows = @(ConvertFrom-MediaStoreRows -Text $Text)
    $r.Rows = $rows.Count
    if ($rows.Count -eq 0) { $r.Reason = 'saf_document_row_missing'; return $r }
    $chosen = $null
    foreach ($row in $rows) {
        if ((Get-RecordField $row '_display_name') -eq $ExpectedDisplayName) { $chosen = $row; break }
    }
    if ($null -eq $chosen) { $r.DisplayName = (Get-RecordField $rows[0] '_display_name'); $r.Reason = 'saf_document_name_mismatch'; return $r }
    $r.RowFound = $true
    $r.DisplayName = (Get-RecordField $chosen '_display_name')
    $size = (Get-RecordField $chosen '_size')
    if ($size -eq '') { $size = (Get-RecordField $chosen 'size') }
    $r.Size = $size
    if ($size -ne ([string]$ExpectedSize)) { $r.Reason = ('saf_document_size_mismatch:' + $size); return $r }
    $r.QueryOk = $true
    return $r
}

# SAF 文档侧联合判定：至少一个 URI 侧证据（query 元数据 或 content read 哈希）；物理路径仅补充。
# 显式元数据/哈希不一致直接判失败；查询 provider 报错但 read 哈希相符时按 content read 证据放行。
function Get-SafDocumentVerification {
    param($DocQuery, [string]$DocumentSha, [string]$ExpectedSha, [string]$PhysicalSha, [int]$PhysicalLsExit = -1)
    $failures = @()
    $queryOk = $false
    $qReason = ''
    if ($null -ne $DocQuery) { $queryOk = [bool]$DocQuery.QueryOk; $qReason = [string]$DocQuery.Reason }
    $readOk = (($DocumentSha -ne '') -and ($DocumentSha -eq $ExpectedSha))
    $uriSide = [bool]($queryOk -or $readOk)
    if (-not $uriSide) {
        $failures += 'saf_document_uri_verification_missing'
        if ($qReason -ne '') {
            if ($qReason.StartsWith('saf_document_')) { $failures += $qReason } else { $failures += ('saf_document_' + $qReason) }
        }
    }
    if (($qReason -eq 'saf_document_name_mismatch') -or ($qReason -match '^saf_document_size_mismatch')) { $failures += $qReason }
    if (($DocumentSha -ne '') -and ($DocumentSha -ne $ExpectedSha)) { $failures += 'saf_document_content_sha256_mismatch' }
    if (($PhysicalSha -ne '') -and ($PhysicalSha -ne $ExpectedSha)) { $failures += 'saf_physical_sha256_mismatch' }
    $r = [pscustomobject]@{
        Pass = ($failures.Count -eq 0); UriSideVerified = $uriSide; QueryVerified = [bool]$queryOk; ContentReadVerified = [bool]$readOk
        PhysicalVerified = (($PhysicalSha -ne '') -and ($PhysicalSha -eq $ExpectedSha)); Failures = @($failures)
    }
    return $r
}

# 解析 app 内 SAF 验证探针日志行（files/saf-verify.log）：空格分隔 key=value。
function ConvertFrom-SafVerifyLogLine {
    param([string]$Line)
    $r = [pscustomobject]@{ Valid = $false; Time = [long]0; Result = ''; Exists = ''; DisplayName = ''; Size = ''; Sha256 = ''; DocId = ''; Reason = '' }
    if ([string]::IsNullOrWhiteSpace($Line)) { return $r }
    foreach ($tok in ($Line.Trim() -split '\s+')) {
        $eq = $tok.IndexOf('=')
        if ($eq -le 0) { continue }
        $k = $tok.Substring(0, $eq)
        $v = $tok.Substring($eq + 1)
        switch ($k) {
            'time' { $n = [long]0; if ([long]::TryParse($v, [ref]$n)) { $r.Time = $n } }
            'result' { $r.Result = $v }
            'exists' { $r.Exists = $v }
            'display_name' { $r.DisplayName = $v }
            'size' { $r.Size = $v }
            'sha256' { $r.Sha256 = $v }
            'docId' { $r.DocId = $v }
            'reason' { $r.Reason = $v }
        }
    }
    $r.Valid = [bool](($r.Result -eq 'ok') -or ($r.Result -eq 'fail'))
    return $r
}

# 从 saf-verify.log 全文中取最后一条有效记录（追加写，后写的为本次探针结果）。
function ConvertFrom-SafVerifyLogText {
    param([string]$Text)
    if ([string]::IsNullOrWhiteSpace($Text)) { return $null }
    $last = $null
    foreach ($raw in ($Text -split "`r?`n")) {
        if ([string]::IsNullOrWhiteSpace($raw)) { continue }
        $p = ConvertFrom-SafVerifyLogLine -Line $raw
        if ($p.Valid) { $last = $p }
    }
    return $last
}

# app 内 SAF 文档验证判定（硬判据）：result=ok、exists=true、display_name/size/sha256 全匹配。
function Get-SafAppVerifyAssessment {
    param($Parsed, [string]$ExpectedName, [int]$ExpectedSize, [string]$ExpectedSha)
    $failures = @()
    if ($null -eq $Parsed) {
        $failures += 'saf_app_verify_missing'
    } else {
        if ($Parsed.Result -ne 'ok') { $failures += ('saf_app_verify_failed:' + $(if ($Parsed.Reason -ne '') { $Parsed.Reason } else { 'unknown' })) }
        if ($Parsed.Exists -ne 'true') { $failures += ('saf_app_verify_exists_' + $(if ($Parsed.Exists -ne '') { $Parsed.Exists } else { 'unknown' })) }
        if ($Parsed.DisplayName -ne $ExpectedName) { $failures += 'saf_app_verify_name_mismatch' }
        if ($Parsed.Size -ne [string]$ExpectedSize) { $failures += ('saf_app_verify_size_mismatch:' + $Parsed.Size) }
        if ($Parsed.Sha256.ToUpperInvariant() -ne $ExpectedSha.ToUpperInvariant()) { $failures += 'saf_app_verify_sha256_mismatch' }
    }
    return [pscustomobject]@{ Pass = ($failures.Count -eq 0); Failures = @($failures); Parsed = $Parsed }
}

# 选树等待限时状态机（120s / 5s 日志）：返回 wait/ready/failed/timeout 与下次 WaitMs。
function Get-SafPickWaitDecision {
    param([int]$ElapsedMs, [int]$IntervalMs = 5000, [int]$TimeoutMs = 120000, [bool]$FilePresent = $false, [string]$Text = '')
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

# ===================== hostops 新增纯函数（-SelfTest 直接调用，无需 adb） =====================

# 生成 am start 的 harness extras；TargetRef 为空时不传 xdP1Target，保持既有默认行为。
function Get-HarnessStartArgs {
    param([string]$DeviceUrl, [string]$TargetRef = '')
    $extras = @('--es', 'xdP1Url', ("'" + $DeviceUrl + "'"))
    if (-not [string]::IsNullOrWhiteSpace($TargetRef)) {
        $extras += @('--es', 'xdP1Target', ("'" + $TargetRef.Trim() + "'"))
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

# H3：pm clear 之后的授权回读（dumpsys package 中 POST_NOTIFICATIONS 必须 granted=true）。
function Test-NotificationPermissionGranted {
    param([string]$DumpText)
    if ([string]::IsNullOrWhiteSpace($DumpText)) { return $false }
    return [bool]($DumpText -match 'POST_NOTIFICATIONS:\s*granted=true')
}

# M1：普通启动参数（不带 extras），用于引擎预热。
function Get-AppNormalStartArgs {
    param([string]$PackageName, [string]$ActivityName)
    return @('shell', 'am', 'start', '-W', '-n', ("{0}/{1}" -f $PackageName, $ActivityName))
}

# M1：引擎预热等待状态机（照 W2c）：500ms 轮询，最多 20s；同时要求 app 在前台与 files/engine 目录出现。
function Get-EnginePrepDecision {
    param(
        [int]$ElapsedMs,
        [int]$IntervalMs = 500,
        [int]$TimeoutMs = 20000,
        [bool]$EngineDirPresent = $false,
        [bool]$AppForeground = $false
    )
    if ($EngineDirPresent -and $AppForeground) {
        return [pscustomobject]@{ State = 'ready'; Reason = ''; WaitMs = 0 }
    }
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
        '--log-file', (Quote-Arg $FixtureLog),
        '--log-header', $HeaderName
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
    $appForegroundPolls = 0

    while (-not $finished -and $sw.ElapsedMilliseconds -lt $TimeoutMs) {
        $dump = Get-PermWindowDump
        if (-not $dump.Ok) { Start-Sleep -Milliseconds $PollMs; continue }
        $analysis = Get-PermissionDialogAnalysis -XmlText $dump.Xml
        # 解析失败（瞬时/残缺 dump）或当前窗口不是 permissioncontroller（例如应用界面）：继续轮询等待，不保存、不点击。
        if (-not $analysis.Parsed -or -not $analysis.HasDialog) {
            # L1：无弹窗且前台已回到 app（连续 2 次，且至少 2s）时提前结束，避免固定等满超时。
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

# ===================== W3 纯函数（-SelfTest 直接调用，无需 adb） =====================

# SecretStore ref 规则（与 Android SecretStoreRules / P1ChainHarness 一致）。
function Test-SecretRefValid {
    param([string]$Ref)
    if ([string]::IsNullOrEmpty($Ref)) { return $false }
    return [bool]($Ref -match '^[A-Za-z0-9._-]{1,128}$')
}

# 生成 W3 主链 am start extras（xdP1Url + 可选 xdP1HeadersRef/xdP1ProxyRef/xdP1Target，值按既有约定加单引号）。
function Get-W3HarnessStartArgs {
    param([string]$DeviceUrl, [string]$HeadersRef = '', [string]$ProxyRef = '', [string]$TargetRef = '')
    $extras = @('--es', 'xdP1Url', ("'" + $DeviceUrl + "'"))
    if (-not [string]::IsNullOrWhiteSpace($TargetRef)) { $extras += @('--es', 'xdP1Target', ("'" + $TargetRef.Trim() + "'")) }
    if (-not [string]::IsNullOrWhiteSpace($HeadersRef)) { $extras += @('--es', 'xdP1HeadersRef', ("'" + $HeadersRef.Trim() + "'")) }
    if (-not [string]::IsNullOrWhiteSpace($ProxyRef)) { $extras += @('--es', 'xdP1ProxyRef', ("'" + $ProxyRef.Trim() + "'")) }
    return @($extras)
}

# UTF-8 字符串 SHA-256（小写 hex）；用于核对 fixture --log-header 记录的请求头值哈希。
function Get-Sha256Hex {
    param([string]$Text)
    $sha = [System.Security.Cryptography.SHA256]::Create()
    try {
        $h = $sha.ComputeHash([System.Text.Encoding]::UTF8.GetBytes($Text))
        return (($h | ForEach-Object { $_.ToString('x2') }) -join '')
    } finally { $sha.Dispose() }
}

# 解析探针日志行（空格分隔 key=value）为哈希表；仅取第一个 '='。
function ConvertFrom-ProbeLogLine {
    param([string]$Line)
    $map = @{}
    if ([string]::IsNullOrWhiteSpace($Line)) { return $map }
    foreach ($tok in ($Line.Trim() -split '\s+')) {
        $eq = $tok.IndexOf('=')
        if ($eq -gt 0) { $map[$tok.Substring(0, $eq)] = $tok.Substring($eq + 1) }
    }
    return $map
}

# SecretStore 探针日志判定：取最后一个 ref 匹配（且 op 匹配，若指定）的记录，核对 result/readback。
function Get-SecretProbeLogAssessment {
    param([string]$Text, [string]$Ref, [string]$Op = '', [string]$ExpectResult = 'ok', [string]$ExpectReadback = '')
    $matched = $null
    if (-not [string]::IsNullOrWhiteSpace($Text)) {
        foreach ($raw in ($Text -split "`r?`n")) {
            if ([string]::IsNullOrWhiteSpace($raw)) { continue }
            $m = ConvertFrom-ProbeLogLine -Line $raw
            if ((-not $m.ContainsKey('op')) -or (-not $m.ContainsKey('result'))) { continue }
            if ($m['ref'] -ne $Ref) { continue }
            if (($Op -ne '') -and ($m['op'] -ne $Op)) { continue }
            $matched = $m
        }
    }
    $failures = @()
    if ($null -eq $matched) {
        $failures += 'secret_probe_line_missing'
    } else {
        if ($matched['result'] -ne $ExpectResult) { $failures += ('secret_probe_result=' + $matched['result'] + ',code=' + $matched['code']) }
        if (($ExpectReadback -ne '') -and ($matched['readback'] -ne $ExpectReadback)) { $failures += ('secret_probe_readback=' + $matched['readback']) }
    }
    return [pscustomobject]@{ Pass = ($failures.Count -eq 0); Failures = @($failures); Line = $matched }
}

# tasks.json H-03 判据：含 headers_ref/proxy_ref；不含 "headers"/"proxy" 敏感值键；禁用明文（占位头值/头名等）不出现。
# 注意：tasks.json 的 "uris" 必然包含任务 URL（与代理同 origin），因此任务 URL/origin 不作为禁用明文传入。
function Get-TasksJsonSecretCheck {
    param([string]$Text, [string]$HeadersRef, [string]$ProxyRef, [string[]]$Forbidden = @())
    $failures = @()
    if ([string]::IsNullOrWhiteSpace($Text)) {
        return [pscustomobject]@{ Pass = $false; Failures = @('tasks_json_missing'); RefsOk = $false; NoPlaintext = $false }
    }
    if (($HeadersRef -ne '') -and ($Text -notmatch ('"headers_ref"\s*:\s*"' + [regex]::Escape($HeadersRef) + '"'))) { $failures += 'tasks_json_headers_ref_missing' }
    if (($ProxyRef -ne '') -and ($Text -notmatch ('"proxy_ref"\s*:\s*"' + [regex]::Escape($ProxyRef) + '"'))) { $failures += 'tasks_json_proxy_ref_missing' }
    if ($Text -match '"headers"\s*:') { $failures += 'tasks_json_headers_key_present' }
    if ($Text -match '"proxy"\s*:') { $failures += 'tasks_json_proxy_key_present' }
    foreach ($f in @($Forbidden)) {
        if (($f -ne '') -and $Text.Contains($f)) { $failures += 'tasks_json_forbidden_plaintext' }
    }
    $refsOk = -not (($failures -contains 'tasks_json_headers_ref_missing') -or ($failures -contains 'tasks_json_proxy_ref_missing'))
    $noPlain = -not (($failures -contains 'tasks_json_forbidden_plaintext') -or ($failures -contains 'tasks_json_headers_key_present') -or ($failures -contains 'tasks_json_proxy_key_present'))
    return [pscustomobject]@{ Pass = ($failures.Count -eq 0); Failures = @($failures); RefsOk = $refsOk; NoPlaintext = $noPlain }
}

# fixture.log 注入判据：若指定 HeaderSha，要求至少 MinHeaderHits 条 REQ 含 hdr.<name>=<sha>；
# 若 ExpectProxyNote 非空，要求至少 MinProxyHits 条 REQ 的 note= 含该标记。
function Get-FixtureInjectionCheck {
    param([string]$Text, [string]$HeaderName = 'x-xd-probe', [string]$HeaderSha = '', [string]$ExpectProxyNote = '', [int]$MinHeaderHits = 1, [int]$MinProxyHits = 0)
    $failures = @()
    $headerHits = 0
    $proxyHits = 0
    $hName = if ([string]::IsNullOrWhiteSpace($HeaderName)) { '' } else { $HeaderName.ToLowerInvariant() }
    if (-not [string]::IsNullOrWhiteSpace($Text)) {
        foreach ($ln in ($Text -split "`r?`n")) {
            if ($ln -notmatch ' REQ ') { continue }
            if (($HeaderSha -ne '') -and ($hName -ne '') -and ($ln -match ('hdr\.' + [regex]::Escape($hName) + '=' + [regex]::Escape($HeaderSha.ToLowerInvariant())))) { $headerHits++ }
            if (($ExpectProxyNote -ne '') -and ($ln -match ('note=[^\s]*' + [regex]::Escape($ExpectProxyNote)))) { $proxyHits++ }
        }
    }
    if (($HeaderSha -ne '') -and ($headerHits -lt $MinHeaderHits)) { $failures += 'fixture_header_hash_missing' }
    if (($ExpectProxyNote -ne '') -and ($proxyHits -lt $MinProxyHits)) { $failures += 'fixture_proxy_absolute_form_missing' }
    return [pscustomobject]@{ Pass = ($failures.Count -eq 0); Failures = @($failures); HeaderHits = $headerHits; ProxyHits = $proxyHits }
}

# uiautomator dump 预填判据：XML 原文或 & 转义形式包含目标 URL 片段。
function Test-SharePrefillDump {
    param([string]$DumpXml, [string]$UrlFragment)
    if ([string]::IsNullOrWhiteSpace($DumpXml) -or [string]::IsNullOrWhiteSpace($UrlFragment)) { return $false }
    if ($DumpXml.Contains($UrlFragment)) { return $true }
    $esc = $UrlFragment.Replace('&', '&amp;')
    if ($esc -ne $UrlFragment -and $DumpXml.Contains($esc)) { return $true }
    return $false
}

# share-probe.log 判据：取最后一条 via 匹配的记录，核对 result=links 且 text 含期望 URL 片段。
function Get-ShareProbeAssessment {
    param([string]$Text, [string]$Via, [string]$ExpectedFragment)
    $matched = $null
    if (-not [string]::IsNullOrWhiteSpace($Text)) {
        foreach ($raw in ($Text -split "`r?`n")) {
            if ([string]::IsNullOrWhiteSpace($raw)) { continue }
            $m = ConvertFrom-ProbeLogLine -Line $raw
            if (-not $m.ContainsKey('via')) { continue }
            if ($m['via'] -ne $Via) { continue }
            $matched = $m
        }
    }
    $failures = @()
    if ($null -eq $matched) { $failures += ('share_probe_line_missing:' + $Via) }
    else {
        if ($matched['result'] -ne 'links') { $failures += ('share_probe_result=' + $matched['result']) }
        if (($ExpectedFragment -ne '') -and (-not ([string]$matched['text']).Contains($ExpectedFragment))) { $failures += 'share_probe_text_mismatch' }
    }
    return [pscustomobject]@{ Pass = ($failures.Count -eq 0); Failures = @($failures); Line = $matched }
}

# R2 探针日志判定：必需 step 均 ok=true 且 finish 行 ok=true。
function Get-R2ProbeAssessment {
    param([string]$Text, [string[]]$RequiredSteps = @('settings_patch_valid_mediastore', 'settings_patch_invalid_rejected', 'settings_patch_restore', 'task_private_remove', 'task_abort_remove'))
    $failures = @()
    $steps = @{}
    $finish = $null
    if (-not [string]::IsNullOrWhiteSpace($Text)) {
        foreach ($raw in ($Text -split "`r?`n")) {
            if ([string]::IsNullOrWhiteSpace($raw)) { continue }
            $m = ConvertFrom-ProbeLogLine -Line $raw
            if (-not $m.ContainsKey('step')) { continue }
            $steps[$m['step']] = $m
            if ($m['step'] -eq 'finish') { $finish = $m }
        }
    }
    foreach ($s in @($RequiredSteps)) {
        if (-not $steps.ContainsKey($s)) { $failures += ('r2_step_missing:' + $s) }
        elseif ($steps[$s]['ok'] -ne 'true') { $failures += ('r2_step_failed:' + $s + ':' + $steps[$s]['code']) }
    }
    if ($null -eq $finish) { $failures += 'r2_finish_missing' }
    elseif ($finish['ok'] -ne 'true') { $failures += 'r2_finish_ok_false' }
    return [pscustomobject]@{ Pass = ($failures.Count -eq 0); Failures = @($failures); Finish = $finish; Steps = $steps }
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

    # -------- 59: W2 saf-tree.txt 字段解析（result/uri/flags/error/time） --------
    $safTreeSample = @'
result=ok
uri=content://com.android.externalstorage.documents/tree/primary%3ADownload%2FXDownload
requested_flags=3
persisted_flags=3
time=1797740000000
'@
    $safParsed = ConvertFrom-SafTreeText -Text $safTreeSample
    $safParsePass = [bool](($safParsed.Result -eq 'ok') -and ($safParsed.Uri -eq 'content://com.android.externalstorage.documents/tree/primary%3ADownload%2FXDownload') -and ($safParsed.RequestedFlags -eq '3') -and ($safParsed.PersistedFlags -eq '3') -and ($safParsed.Time -eq '1797740000000') -and $safParsed.HasResult -and $safParsed.HasUri)
    $tests += [pscustomobject]@{ Name = '59_saf_tree_text_fields'; Pass = $safParsePass; Info = ("result={0} flags={1}/{2} fields={3}" -f $safParsed.Result, $safParsed.RequestedFlags, $safParsed.PersistedFlags, $safParsed.FieldCount) }

    # -------- 60: tree URI -> tree docId -> primary 物理路径 / targetRef --------
    $safTreeInfo = ConvertFrom-SafTreeUri -Uri $safParsed.Uri
    $safSel = Get-SafSelectionAssessment -Text $safTreeSample -DocIdContains 'Download/XDownload'
    $safTreePass = [bool]($safTreeInfo.Valid -and $safTreeInfo.IsPrimary -and ($safTreeInfo.TreeDocId -eq 'primary:Download/XDownload') -and ($safTreeInfo.RelPath -eq 'Download/XDownload') -and ($safTreeInfo.PhysicalDir -eq '/storage/emulated/0/Download/XDownload') -and ($safTreeInfo.NormalizedUri -eq $safParsed.Uri) -and $safSel.Ok -and ($safSel.TargetRef -eq ('saf:' + $safParsed.Uri)))
    $tests += [pscustomobject]@{ Name = '60_saf_tree_uri_docid_physical_path'; Pass = $safTreePass; Info = ("valid={0} docId={1} physDir={2} targetRef={3}" -f $safTreeInfo.Valid, $safTreeInfo.TreeDocId, $safTreeInfo.PhysicalDir, $safSel.TargetRef) }

    # -------- 61: 非法 tree URI（authority/尾段/query/百分号/遍历/非 primary） --------
    $safUriBadDoc = ConvertFrom-SafTreeUri -Uri 'content://com.android.externalstorage.documents/tree/primary%3ADownload%2FXDownload/document/primary%3ADownload%2FXDownload%2Fp1-chain.bin'
    $safUriBadQuery = ConvertFrom-SafTreeUri -Uri 'content://com.android.externalstorage.documents/tree/primary%3ADownload%2FXDownload?x=1'
    $safUriBadPct = ConvertFrom-SafTreeUri -Uri 'content://com.android.externalstorage.documents/tree/primary%3ADownload%ZZXDownload'
    $safUriBadTrav = ConvertFrom-SafTreeUri -Uri 'content://com.android.externalstorage.documents/tree/primary%3ADownload%2F..%2Fetc'
    $safUriBadAuth = ConvertFrom-SafTreeUri -Uri 'content://com.android.providers.downloads.documents/tree/primary%3ADownload%2FXDownload'
    $safUriSecondary = ConvertFrom-SafTreeUri -Uri 'content://com.android.externalstorage.documents/tree/secondary%3ADownload%2FXDownload'
    $safUriPass = [bool]((-not $safUriBadDoc.Valid) -and (-not $safUriBadQuery.Valid) -and (-not $safUriBadPct.Valid) -and (-not $safUriBadTrav.Valid) -and (-not $safUriBadAuth.Valid) -and $safUriSecondary.Valid -and (-not $safUriSecondary.IsPrimary))
    $tests += [pscustomobject]@{ Name = '61_saf_tree_uri_rejects_bad_inputs'; Pass = $safUriPass; Info = ("doc={0} query={1} pct={2} trav={3} auth={4} secondaryValid={5}/primary={6}" -f $safUriBadDoc.Valid, $safUriBadQuery.Valid, $safUriBadPct.Valid, $safUriBadTrav.Valid, $safUriBadAuth.Valid, $safUriSecondary.Valid, $safUriSecondary.IsPrimary) }

    # -------- 62: persisted flags 位图（3=READ|WRITE；1/2/0/空 均不满足） --------
    $safFlagsPass = [bool]((Test-SafPersistedFlags '3') -and (-not (Test-SafPersistedFlags '2')) -and (-not (Test-SafPersistedFlags '1')) -and (-not (Test-SafPersistedFlags '0')) -and (-not (Test-SafPersistedFlags '')) -and (Test-SafPersistedFlags 'read|write') -and (-not (Test-SafPersistedFlags 'READ')))
    $tests += [pscustomobject]@{ Name = '62_saf_persisted_flags_read_write'; Pass = $safFlagsPass; Info = ("3={0} 2={1} 1={2} empty={3} token={4}" -f (Test-SafPersistedFlags '3'), (Test-SafPersistedFlags '2'), (Test-SafPersistedFlags '1'), (Test-SafPersistedFlags ''), (Test-SafPersistedFlags 'read|write')) }

    # -------- 63: Download/XDownload 限制判定与失败 reason --------
    $safTextOther = "result=ok`nuri=content://com.android.externalstorage.documents/tree/primary%3ADownload%2FOther`nrequested_flags=3`npersisted_flags=3"
    $safTextFlag = $safTreeSample.Replace('persisted_flags=3', 'persisted_flags=1')
    $safTextSecondary = "result=ok`nuri=content://com.android.externalstorage.documents/tree/secondary%3ADownload%2FXDownload`nrequested_flags=3`npersisted_flags=3"
    $safTextCancel = "result=cancel`nuri=`nrequested_flags=3`npersisted_flags=0"
    $selOther = Get-SafSelectionAssessment -Text $safTextOther
    $selFlagDenied = Get-SafSelectionAssessment -Text $safTextFlag
    $selSecondary = Get-SafSelectionAssessment -Text $safTextSecondary
    $selCancel = Get-SafSelectionAssessment -Text $safTextCancel
    $selWrongContains = Get-SafSelectionAssessment -Text $safTreeSample -DocIdContains 'Download/Other'
    $safLimitPass = [bool](((-not $selOther.Ok) -and ($selOther.Reason -eq 'saf_tree_not_download_xdownload')) -and ((-not $selFlagDenied.Ok) -and ($selFlagDenied.Reason -eq 'saf_persist_denied')) -and ((-not $selSecondary.Ok) -and ($selSecondary.Reason -eq 'saf_tree_not_primary')) -and ((-not $selCancel.Ok) -and ($selCancel.Reason -eq 'saf_tree_result_cancel')) -and ((-not $selWrongContains.Ok) -and ($selWrongContains.Reason -eq 'saf_tree_not_download_xdownload')))
    $tests += [pscustomobject]@{ Name = '63_saf_selection_limits_and_reasons'; Pass = $safLimitPass; Info = ("other={0} flag={1} secondary={2} cancel={3} contains={4}" -f $selOther.Reason, $selFlagDenied.Reason, $selSecondary.Reason, $selCancel.Reason, $selWrongContains.Reason) }

    # -------- 64: SAF 文档 URI 构造（tree + document 双段百分号编码） --------
    $safDocInfo = Get-SafDocumentUris -Tree $safTreeInfo -FileName 'p1-chain.bin'
    $safDocUriExpected = 'content://com.android.externalstorage.documents/tree/primary%3ADownload%2FXDownload/document/primary%3ADownload%2FXDownload%2Fp1-chain.bin'
    $safDocPass = [bool](($safDocInfo.DocId -eq 'primary:Download/XDownload/p1-chain.bin') -and ($safDocInfo.DocumentUri -eq $safDocUriExpected) -and ($safDocInfo.PhysicalPath -eq '/storage/emulated/0/Download/XDownload/p1-chain.bin') -and ($safDocInfo.QueryCommand -eq ("content query --uri '" + $safDocUriExpected + "'")) -and ($safDocInfo.ReadCommand -eq ("content read --uri '" + $safDocUriExpected + "'")))
    $tests += [pscustomobject]@{ Name = '64_saf_document_uri_construction'; Pass = $safDocPass; Info = ("docId={0} uri={1}" -f $safDocInfo.DocId, $safDocInfo.DocumentUri) }

    # -------- 65: SAF 文档查询结果判定（匹配/无行/名字错/大小错/provider 报错 exit=0） --------
    $safQGood = Get-SafDocumentQueryAssessment -Text 'Row: 0 _display_name=p1-chain.bin, _size=6291456, document_id=primary:Download/XDownload/p1-chain.bin' -ExitCode 0 -ExpectedDisplayName 'p1-chain.bin' -ExpectedSize 6291456
    $safQNoRow = Get-SafDocumentQueryAssessment -Text 'No result found.' -ExitCode 0 -ExpectedDisplayName 'p1-chain.bin' -ExpectedSize 6291456
    $safQName = Get-SafDocumentQueryAssessment -Text 'Row: 0 _display_name=other.bin, _size=6291456' -ExitCode 0 -ExpectedDisplayName 'p1-chain.bin' -ExpectedSize 6291456
    $safQSize = Get-SafDocumentQueryAssessment -Text 'Row: 0 _display_name=p1-chain.bin, _size=10' -ExitCode 0 -ExpectedDisplayName 'p1-chain.bin' -ExpectedSize 6291456
    $safQErr = Get-SafDocumentQueryAssessment -Text "Error while accessing provider:com.android.externalstorage.documents`njava.lang.SecurityException: Permission Denial" -ExitCode 0 -ExpectedDisplayName 'p1-chain.bin' -ExpectedSize 6291456
    $safQueryPass = [bool]($safQGood.QueryOk -and ($safQGood.Size -eq '6291456') -and ((-not $safQNoRow.QueryOk) -and ($safQNoRow.Reason -eq 'saf_document_row_missing')) -and ((-not $safQName.QueryOk) -and ($safQName.Reason -eq 'saf_document_name_mismatch')) -and ((-not $safQSize.QueryOk) -and ($safQSize.Reason -eq 'saf_document_size_mismatch:10')) -and ((-not $safQErr.QueryOk) -and ($safQErr.Reason -match 'saf_document_query_failed')))
    $tests += [pscustomobject]@{ Name = '65_saf_document_query_assessment'; Pass = $safQueryPass; Info = ("good={0}/{1} noRow={2} name={3} size={4} err={5}" -f $safQGood.QueryOk, $safQGood.Size, $safQNoRow.Reason, $safQName.Reason, $safQSize.Reason, $safQErr.Reason) }

    # -------- 66: SAF 文档联合判定（URI 侧至少一项；仅物理不放行；哈希/元数据错误失败） --------
    $safExpected = $DefaultExpectedContentSha256
    $safVQuery = Get-SafDocumentVerification -DocQuery $safQGood -DocumentSha '' -ExpectedSha $safExpected -PhysicalSha '' -PhysicalLsExit 1
    $safVRead = Get-SafDocumentVerification -DocQuery $safQErr -DocumentSha $safExpected -ExpectedSha $safExpected -PhysicalSha $safExpected -PhysicalLsExit 0
    $safVPhysOnly = Get-SafDocumentVerification -DocQuery $safQErr -DocumentSha '' -ExpectedSha $safExpected -PhysicalSha $safExpected -PhysicalLsExit 0
    $safVReadBad = Get-SafDocumentVerification -DocQuery $safQGood -DocumentSha ('0' * 64) -ExpectedSha $safExpected -PhysicalSha $safExpected -PhysicalLsExit 0
    $safVPhysBad = Get-SafDocumentVerification -DocQuery $safQGood -DocumentSha $safExpected -ExpectedSha $safExpected -PhysicalSha ('0' * 64) -PhysicalLsExit 0
    $safVNameBad = Get-SafDocumentVerification -DocQuery $safQName -DocumentSha $safExpected -ExpectedSha $safExpected -PhysicalSha $safExpected -PhysicalLsExit 0
    $safVerifyPass = [bool]($safVQuery.Pass -and (-not $safVQuery.PhysicalVerified) -and $safVRead.Pass -and (-not $safVPhysOnly.Pass) -and (@($safVPhysOnly.Failures) -contains 'saf_document_uri_verification_missing') -and ((-not $safVReadBad.Pass) -and (@($safVReadBad.Failures) -contains 'saf_document_content_sha256_mismatch')) -and ((-not $safVPhysBad.Pass) -and (@($safVPhysBad.Failures) -contains 'saf_physical_sha256_mismatch')) -and ((-not $safVNameBad.Pass) -and (@($safVNameBad.Failures) -contains 'saf_document_name_mismatch')))
    $tests += [pscustomobject]@{ Name = '66_saf_document_verification_combined'; Pass = $safVerifyPass; Info = ("query={0} read={1} physOnly={2} readBad={3} physBad={4} nameBad={5}" -f $safVQuery.Pass, $safVRead.Pass, $safVPhysOnly.Pass, $safVReadBad.Pass, $safVPhysBad.Pass, $safVNameBad.Pass) }

    # -------- 67: 选树限时等待状态机（等待/就绪/取消/超时/有 result 缺 uri） --------
    $safWait0 = Get-SafPickWaitDecision -ElapsedMs 0 -IntervalMs 5000 -TimeoutMs 120000 -FilePresent $false -Text ''
    $safWaitReady = Get-SafPickWaitDecision -ElapsedMs 30000 -IntervalMs 5000 -TimeoutMs 120000 -FilePresent $true -Text $safTreeSample
    $safWaitCancel = Get-SafPickWaitDecision -ElapsedMs 4000 -IntervalMs 5000 -TimeoutMs 120000 -FilePresent $true -Text $safTextCancel
    $safWaitTimeout = Get-SafPickWaitDecision -ElapsedMs 120000 -IntervalMs 5000 -TimeoutMs 120000 -FilePresent $false -Text ''
    $safWaitNoUri = Get-SafPickWaitDecision -ElapsedMs 120000 -IntervalMs 5000 -TimeoutMs 120000 -FilePresent $true -Text "result=ok`nuri="
    $safWaitPartial = Get-SafPickWaitDecision -ElapsedMs 119999 -IntervalMs 5000 -TimeoutMs 120000 -FilePresent $true -Text 'result=ok'
    $safWaitPass = [bool](($safWait0.State -eq 'wait') -and ($safWait0.WaitMs -eq 5000) -and ($safWait0.Reason -eq 'waiting_for_saf_tree_file') -and ($safWaitReady.State -eq 'ready') -and ($safWaitCancel.State -eq 'failed') -and ($safWaitCancel.Reason -eq 'saf_tree_result_cancel') -and ($safWaitTimeout.State -eq 'timeout') -and ($safWaitTimeout.Reason -eq 'saf_tree_pick_timeout') -and ($safWaitNoUri.State -eq 'timeout') -and ($safWaitNoUri.Reason -eq 'saf_tree_uri_missing') -and ($safWaitPartial.State -eq 'wait') -and ($safWaitPartial.WaitMs -eq 1))
    $tests += [pscustomobject]@{ Name = '67_saf_pick_wait_state_machine'; Pass = $safWaitPass; Info = ("start={0}/{1} ready={2} cancel={3}/{4} timeout={5}/{6} noUri={7} partial={8}/{9}" -f $safWait0.State, $safWait0.WaitMs, $safWaitReady.State, $safWaitCancel.State, $safWaitCancel.Reason, $safWaitTimeout.State, $safWaitTimeout.Reason, $safWaitNoUri.Reason, $safWaitPartial.State, $safWaitPartial.WaitMs) }

    # -------- 68: saf targetRef 通过 adb 数组/单引号传入 xdP1Target --------
    $safArgs = @(Get-HarnessStartArgs -DeviceUrl $sampleUrl -TargetRef $safSel.TargetRef)
    $safArgsText = ($safArgs -join ' ')
    $safArgsPass = [bool]($safArgsText.Contains("--es xdP1Target 'saf:content://com.android.externalstorage.documents/tree/primary%3ADownload%2FXDownload'") -and ($safArgs[1] -eq 'xdP1Url') -and ($safArgs[4] -eq 'xdP1Target') -and ($safArgs[5] -eq "'saf:content://com.android.externalstorage.documents/tree/primary%3ADownload%2FXDownload'"))
    $tests += [pscustomobject]@{ Name = '68_saf_target_ref_extra_quoting'; Pass = $safArgsPass; Info = ("args={0}" -f $safArgsText) }

    # -------- 69: W2 修复 - adb serial 归一化（无参/空串回落脚本全局 serial） --------
    $eff1 = Resolve-AdbSerial -Serial '' -DefaultSerial '192.168.200.161:5555'
    $eff2 = Resolve-AdbSerial -Serial 'OTHER:5555' -DefaultSerial '192.168.200.161:5555'
    $eff3 = Resolve-AdbSerial -Serial '  ' -DefaultSerial '192.168.200.161:5555'
    $effPass = [bool](($eff1 -eq '192.168.200.161:5555') -and ($eff2 -eq 'OTHER:5555') -and ($eff3 -eq '192.168.200.161:5555'))
    $tests += [pscustomobject]@{ Name = '69_adb_device_online_default_serial_resolution'; Pass = $effPass; Info = ("empty={0} other={1} blank={2}" -f $eff1, $eff2, $eff3) }

    # -------- 70: app 内 SAF 验证探针日志解析（取最后一条有效记录；ok/fail/噪声） --------
    $svText = "time=1797739000000 result=fail exists=false display_name=- size=-1 sha256=- docId=- reason=saf_tree_missing_or_not_ok`ntime=1797739005000 result=ok exists=true display_name=p1-chain.bin size=6291456 sha256=$($DefaultExpectedContentSha256.ToLowerInvariant()) docId=primary:Download/XDownload/p1-chain.bin reason=-`n"
    $svParsed = ConvertFrom-SafVerifyLogText -Text $svText
    $svFail = ConvertFrom-SafVerifyLogText -Text 'time=1797739000000 result=fail exists=false display_name=- size=-1 sha256=- docId=- reason=security_exception'
    $svEmpty = ConvertFrom-SafVerifyLogText -Text 'noise'
    $svParsePass = [bool](($null -ne $svParsed) -and ($svParsed.Result -eq 'ok') -and ($svParsed.Exists -eq 'true') -and ($svParsed.DisplayName -eq 'p1-chain.bin') -and ($svParsed.Size -eq '6291456') -and ($svParsed.Sha256 -eq $DefaultExpectedContentSha256.ToLowerInvariant()) -and ($svParsed.DocId -eq 'primary:Download/XDownload/p1-chain.bin') -and ($null -ne $svFail) -and ($svFail.Result -eq 'fail') -and ($svFail.Reason -eq 'security_exception') -and ($null -eq $svEmpty))
    $tests += [pscustomobject]@{ Name = '70_saf_verify_log_parse_last_line'; Pass = $svParsePass; Info = ("parsed={0}/{1}/{2} fail={3}/{4} empty={5}" -f $svParsed.Result, $svParsed.DisplayName, $svParsed.Size, $svFail.Result, $svFail.Reason, ($null -eq $svEmpty)) }

    # -------- 71: app 内 SAF 校验判定（通过/缺失/fail/sha 不符） --------
    $svaOk = Get-SafAppVerifyAssessment -Parsed $svParsed -ExpectedName 'p1-chain.bin' -ExpectedSize 6291456 -ExpectedSha $DefaultExpectedContentSha256
    $svaMissing = Get-SafAppVerifyAssessment -Parsed $null -ExpectedName 'p1-chain.bin' -ExpectedSize 6291456 -ExpectedSha $DefaultExpectedContentSha256
    $svaFail = Get-SafAppVerifyAssessment -Parsed $svFail -ExpectedName 'p1-chain.bin' -ExpectedSize 6291456 -ExpectedSha $DefaultExpectedContentSha256
    $svFailSha = ConvertFrom-SafVerifyLogText -Text ("time=1797739005000 result=ok exists=true display_name=p1-chain.bin size=6291456 sha256=" + ('0' * 64) + " docId=x reason=-")
    $svaBad = Get-SafAppVerifyAssessment -Parsed $svFailSha -ExpectedName 'p1-chain.bin' -ExpectedSize 6291456 -ExpectedSha $DefaultExpectedContentSha256
    $svaPass = [bool]($svaOk.Pass -and (-not $svaMissing.Pass) -and (@($svaMissing.Failures) -contains 'saf_app_verify_missing') -and (-not $svaFail.Pass) -and (-not $svaBad.Pass) -and (@($svaBad.Failures) -contains 'saf_app_verify_sha256_mismatch'))
    $tests += [pscustomobject]@{ Name = '71_saf_app_verify_assessment'; Pass = $svaPass; Info = ("ok={0} missing={1} fail={2} badSha={3}" -f $svaOk.Pass, (@($svaMissing.Failures) -join ','), (@($svaFail.Failures) -join ','), (@($svaBad.Failures) -join ',')) }

    # ===== W3 新增用例（72..79） =====
    $selfPath = $PSCommandPath
    $selfText = ''
    if (-not [string]::IsNullOrWhiteSpace($selfPath) -and (Test-Path -LiteralPath $selfPath)) {
        $selfText = [System.IO.File]::ReadAllText($selfPath)
    }

    # -------- 72: SecretStore ref 规则（合法字符集/长度；排除斜杠冒号空格中文） --------
    $refValid = @((Test-SecretRefValid 'xd-probe-headers'), (Test-SecretRefValid 'a.b_c-1'), (Test-SecretRefValid ('a' * 128)))
    $refInvalid = @((Test-SecretRefValid ''), (Test-SecretRefValid 'a/b'), (Test-SecretRefValid 'a:b'), (Test-SecretRefValid 'a b'), (Test-SecretRefValid '中文'), (Test-SecretRefValid ('a' * 129)))
    $refPass = [bool](($refValid -notcontains $false) -and ($refInvalid -notcontains $true))
    $tests += [pscustomobject]@{ Name = '72_secret_ref_validation'; Pass = $refPass; Info = ("valid={0} invalid={1}" -f ($refValid -join ','), ($refInvalid -join ',')) }

    # -------- 73: W3 harness extras（headersRef/proxyRef 透传与单引号） --------
    $w3Args = @(Get-W3HarnessStartArgs -DeviceUrl $sampleUrl -HeadersRef 'xd-probe-headers' -ProxyRef 'xd-probe-proxy')
    $w3ArgsText = ($w3Args -join ' ')
    $w3ArgsPass = [bool](($w3Args.Count -eq 9) -and ($w3Args[1] -eq 'xdP1Url') -and ($w3Args[4] -eq 'xdP1HeadersRef') -and ($w3Args[5] -eq "'xd-probe-headers'") -and ($w3Args[7] -eq 'xdP1ProxyRef') -and ($w3Args[8] -eq "'xd-probe-proxy'") -and ($w3ArgsText.Contains("--es xdP1Url '$sampleUrl'")) -and ($w3ArgsText -notmatch 'xdP1Target'))
    $tests += [pscustomobject]@{ Name = '73_w3_harness_extras_refs'; Pass = $w3ArgsPass; Info = ("args={0}" -f $w3ArgsText) }

    # -------- 74: SecretStore 探针日志判定（put ok/match、remove ok/absent、get present、缺行失败） --------
    $secLog = "time=1 op=put result=ok code=- ref=xd-probe-headers ref_len=16 value_len=34 readback=match`ntime=2 op=put result=ok code=- ref=xd-probe-proxy ref_len=14 value_len=26 readback=match`ntime=3 op=remove result=ok code=- ref=xd-probe-headers ref_len=16 value_len=-1 readback=absent removed=true`ntime=4 op=get result=ok code=- ref=xd-probe-proxy ref_len=14 value_len=26 readback=present`n"
    $secPut = Get-SecretProbeLogAssessment -Text $secLog -Ref 'xd-probe-headers' -Op 'put' -ExpectResult 'ok' -ExpectReadback 'match'
    $secRm = Get-SecretProbeLogAssessment -Text $secLog -Ref 'xd-probe-headers' -Op 'remove' -ExpectResult 'ok' -ExpectReadback 'absent'
    $secGet = Get-SecretProbeLogAssessment -Text $secLog -Ref 'xd-probe-proxy' -Op 'get' -ExpectResult 'ok' -ExpectReadback 'present'
    $secMiss = Get-SecretProbeLogAssessment -Text $secLog -Ref 'nope' -Op 'put' -ExpectResult 'ok' -ExpectReadback 'match'
    $secBad = Get-SecretProbeLogAssessment -Text 'time=1 op=put result=fail code=DECRYPT_FAILED ref=xd-probe-headers readback=mismatch' -Ref 'xd-probe-headers' -Op 'put' -ExpectResult 'ok' -ExpectReadback 'match'
    $secPass = [bool]($secPut.Pass -and $secRm.Pass -and $secGet.Pass -and (-not $secMiss.Pass) -and (-not $secBad.Pass) -and (@($secBad.Failures) -contains 'secret_probe_result=fail,code=DECRYPT_FAILED'))
    $tests += [pscustomobject]@{ Name = '74_secret_probe_log_assessment'; Pass = $secPass; Info = ("put={0} remove={1} get={2} missing={3} bad={4}" -f $secPut.Pass, $secRm.Pass, $secGet.Pass, (@($secMiss.Failures) -join ','), (@($secBad.Failures) -join ',')) }

    # -------- 75: tasks.json H-03 判据（refs 存在 + 无 headers/proxy 键 + 无明文；任务 URL 不再误报） --------
    $taskUriValue = 'http://127.0.0.1:18766/files/p1-chain.bin?size=6291456&seed=7&throttleBps=524288'
    $tasksGood = '{"tasks":[{"id":"t1","uris":"[\"' + $taskUriValue + '\"]","headers_ref":"xd-probe-headers","proxy_ref":"xd-probe-proxy"}]}'
    $tasksLeak = '{"tasks":[{"id":"t1","uris":"[\"' + $taskUriValue + '\"]","headers_ref":"xd-probe-headers","proxy_ref":"xd-probe-proxy","headers":{"X-Xd-Probe":"xd-probe-token-7f3a"}}]}'
    $tasksProxyKey = '{"tasks":[{"id":"t1","uris":"[\"' + $taskUriValue + '\"]","headers_ref":"xd-probe-headers","proxy_ref":"xd-probe-proxy","proxy":"http://127.0.0.1:18766"}]}'
    $tasksMissing = '{"tasks":[{"id":"t1","uris":"[\"' + $taskUriValue + '\"]"}]}'
    $tjForbidden = @('xd-probe-token-7f3a', 'X-Xd-Probe', '{"X-Xd-Probe":"xd-probe-token-7f3a"}')
    $tjGood = Get-TasksJsonSecretCheck -Text $tasksGood -HeadersRef 'xd-probe-headers' -ProxyRef 'xd-probe-proxy' -Forbidden $tjForbidden
    $tjLeak = Get-TasksJsonSecretCheck -Text $tasksLeak -HeadersRef 'xd-probe-headers' -ProxyRef 'xd-probe-proxy' -Forbidden $tjForbidden
    $tjProxyKey = Get-TasksJsonSecretCheck -Text $tasksProxyKey -HeadersRef 'xd-probe-headers' -ProxyRef 'xd-probe-proxy' -Forbidden $tjForbidden
    $tjMissing = Get-TasksJsonSecretCheck -Text $tasksMissing -HeadersRef 'xd-probe-headers' -ProxyRef 'xd-probe-proxy' -Forbidden $tjForbidden
    $tjPass = [bool]($tjGood.Pass -and (@($tjGood.Failures).Count -eq 0) -and (-not $tjLeak.Pass) -and (@($tjLeak.Failures) -contains 'tasks_json_forbidden_plaintext') -and (@($tjLeak.Failures) -contains 'tasks_json_headers_key_present') -and (-not $tjProxyKey.Pass) -and (@($tjProxyKey.Failures) -contains 'tasks_json_proxy_key_present') -and (-not $tjProxyKey.NoPlaintext) -and (-not $tjMissing.Pass))
    $tests += [pscustomobject]@{ Name = '75_tasks_json_secret_check'; Pass = $tjPass; Info = ("good={0} leak={1} proxyKey={2} missing={3}" -f $tjGood.Pass, (@($tjLeak.Failures) -join ','), (@($tjProxyKey.Failures) -join ','), (@($tjMissing.Failures) -join ',')) }

    # -------- 76: fixture 注入判据（hdr.<name>=sha + note=proxy_absolute_form；缺哈希/缺 note 失败） --------
    $hdrSha = Get-Sha256Hex -Text 'xd-probe-token-7f3a'
    $fxGood = "2026-01-01T00:00:00Z REQ ts=t method=GET path=/files/p1-chain.bin?size=1&seed=7 range=bytes=0- status=206 bytes=10 etag=e rate=- hdr.x-xd-probe=$hdrSha note=proxy_absolute_form`n"
    $fxNoHdr = "REQ ts=t method=GET path=/files/p1-chain.bin range=- status=200 bytes=10`n"
    $fxNoProxy = "REQ ts=t method=GET path=/files/p1-chain.bin range=- status=200 bytes=10 hdr.x-xd-probe=$hdrSha`n"
    $fiGood = Get-FixtureInjectionCheck -Text $fxGood -HeaderName 'X-Xd-Probe' -HeaderSha $hdrSha -ExpectProxyNote 'proxy_absolute_form' -MinHeaderHits 1 -MinProxyHits 1
    $fiNoHdr = Get-FixtureInjectionCheck -Text $fxNoHdr -HeaderName 'x-xd-probe' -HeaderSha $hdrSha -ExpectProxyNote 'proxy_absolute_form' -MinProxyHits 1
    $fiNoProxy = Get-FixtureInjectionCheck -Text $fxNoProxy -HeaderName 'x-xd-probe' -HeaderSha $hdrSha -ExpectProxyNote 'proxy_absolute_form' -MinProxyHits 1
    $fiPass = [bool]($fiGood.Pass -and (-not $fiNoHdr.Pass) -and (@($fiNoHdr.Failures) -contains 'fixture_header_hash_missing') -and (-not $fiNoProxy.Pass) -and (@($fiNoProxy.Failures) -contains 'fixture_proxy_absolute_form_missing') -and ($fiGood.HeaderHits -eq 1) -and ($fiGood.ProxyHits -eq 1))
    $tests += [pscustomobject]@{ Name = '76_fixture_injection_check'; Pass = $fiPass; Info = ("sha={0} goodHits={1}/{2} noHdr={3} noProxy={4}" -f $hdrSha.Substring(0, 12), $fiGood.HeaderHits, $fiGood.ProxyHits, (@($fiNoHdr.Failures) -join ','), (@($fiNoProxy.Failures) -join ',')) }

    # -------- 77: 分享预填 dump 判定（原文/XML & 转义；缺失为 false） --------
    $dumpA = '<node text="http://127.0.0.1:18766/files/share.bin?size=1024&amp;seed=3" />'
    $dumpRaw = '<node text="http://127.0.0.1:18766/files/share.bin?size=1024&seed=3" />'
    $dumpB = '<node text="nothing" />'
    $spPass = [bool]((Test-SharePrefillDump -DumpXml $dumpA -UrlFragment 'share.bin?size=1024&seed=3') -and (Test-SharePrefillDump -DumpXml $dumpRaw -UrlFragment 'share.bin?size=1024&seed=3') -and (-not (Test-SharePrefillDump -DumpXml $dumpB -UrlFragment 'share.bin?size=1024&seed=3')))
    $tests += [pscustomobject]@{ Name = '77_share_prefill_dump'; Pass = $spPass; Info = ("escaped={0} raw={1} missing={2}" -f (Test-SharePrefillDump -DumpXml $dumpA -UrlFragment 'share.bin?size=1024&seed=3'), (Test-SharePrefillDump -DumpXml $dumpRaw -UrlFragment 'share.bin?size=1024&seed=3'), (Test-SharePrefillDump -DumpXml $dumpB -UrlFragment 'share.bin?size=1024&seed=3')) }

    # -------- 78: share-probe.log 判定（via=onCreate/onNewIntent 取最后一条；缺行/结果不符失败） --------
    $shLog = "time=1 via=onCreate seq=1 result=links text=http://127.0.0.1:18766/files/share.bin?size=1024&seed=3`ntime=2 via=onNewIntent seq=2 result=links text=http://127.0.0.1:18766/files/share.bin?size=1024&seed=4`n"
    $shCold = Get-ShareProbeAssessment -Text $shLog -Via 'onCreate' -ExpectedFragment 'share.bin?size=1024&seed=3'
    $shWarm = Get-ShareProbeAssessment -Text $shLog -Via 'onNewIntent' -ExpectedFragment 'share.bin?size=1024&seed=4'
    $shWarmBad = Get-ShareProbeAssessment -Text $shLog -Via 'onNewIntent' -ExpectedFragment 'share.bin?size=1024&seed=3'
    $shMiss = Get-ShareProbeAssessment -Text $shLog -Via 'onResume' -ExpectedFragment 'x'
    $shPass = [bool]($shCold.Pass -and $shWarm.Pass -and (-not $shWarmBad.Pass) -and (@($shWarmBad.Failures) -contains 'share_probe_text_mismatch') -and (-not $shMiss.Pass))
    $tests += [pscustomobject]@{ Name = '78_share_probe_log_assessment'; Pass = $shPass; Info = ("cold={0} warm={1} warmBad={2} miss={3}" -f $shCold.Pass, $shWarm.Pass, (@($shWarmBad.Failures) -join ','), (@($shMiss.Failures) -join ',')) }

    # -------- 79: R2 探针日志判定（必需步骤 ok + finish ok；缺步骤/步骤失败失败） --------
    $r2Log = "time=1 step=settings_patch_valid_mediastore ok=true code=- detail=x`ntime=2 step=settings_patch_invalid_rejected ok=true code=E_UNSUPPORTED detail=x`ntime=3 step=settings_patch_restore ok=true code=- detail=x`ntime=4 step=task_private_remove ok=true code=- detail=x`ntime=5 step=task_abort_remove ok=true code=- detail=x`ntime=6 step=finish ok=true succeeded=10 failed=0`n"
    $r2Good = Get-R2ProbeAssessment -Text $r2Log
    $r2Missing = Get-R2ProbeAssessment -Text 'time=1 step=settings_patch_valid_mediastore ok=true`ntime=2 step=finish ok=true succeeded=1 failed=0'
    $r2StepFail = Get-R2ProbeAssessment -Text ($r2Log -replace 'step=task_private_remove ok=true', 'step=task_private_remove ok=false')
    $r2FinishFail = Get-R2ProbeAssessment -Text ($r2Log -replace 'step=finish ok=true', 'step=finish ok=false')
    $r2Pass = [bool]($r2Good.Pass -and (-not $r2Missing.Pass) -and (-not $r2StepFail.Pass) -and (-not $r2FinishFail.Pass))
    $tests += [pscustomobject]@{ Name = '79_r2_probe_assessment'; Pass = $r2Pass; Info = ("good={0} missing={1} stepFail={2} finishFail={3}" -f $r2Good.Pass, (@($r2Missing.Failures) -join ','), (@($r2StepFail.Failures) -join ','), (@($r2FinishFail.Failures) -join ',')) }

    # -------- 80: H1 收尾 KEYCODE_HOME 不使用只读自动变量；无整表 reverse 清理参数 --------
    $homeAssignment = [regex]::IsMatch($selfText, ('(?im)^\s*\$' + 'home\s*='))
    $homeStandalone = [regex]::IsMatch($selfText, ('(?i)\$' + 'home(?!\w)'))
    $homeKeyUsed = [bool]($selfText -match '\$HomeKey\s*=\s*Invoke-Adb')
    $removeAllHit = [bool]($selfText -match ('--remove' + '-all'))
    $h1Pass = [bool]((-not $homeAssignment) -and (-not $homeStandalone) -and $homeKeyUsed -and (-not $removeAllHit))
    $tests += [pscustomobject]@{ Name = '80_home_variable_renamed_no_remove_all'; Pass = $h1Pass; Info = ("homeAssign={0} homeStandalone={1} HomeKey={2} removeAll={3}" -f $homeAssignment, $homeStandalone, $homeKeyUsed, $removeAllHit) }

    # -------- 81: H3 pm clear 之后 grant + dumpsys package granted=true 回读 --------
    $grantDumpTrue = "runtime permissions:`r`n  android.permission.POST_NOTIFICATIONS: granted=true, flags=[]"
    $grantDumpFalse = "runtime permissions:`r`n  android.permission.POST_NOTIFICATIONS: granted=false, flags=[]"
    $grantReadTrue = Test-NotificationPermissionGranted -DumpText $grantDumpTrue
    $grantReadFalse = Test-NotificationPermissionGranted -DumpText $grantDumpFalse
    $grantReadEmpty = Test-NotificationPermissionGranted -DumpText ''
    $clearLogIdx = $selfText.IndexOf(('pm clear exit={0}' + ' out={1}'))
    $grantLogIdx = $selfText.IndexOf(('pm grant POST_NOTIFICATIONS attempt=' + '{0}/{1}'))
    $grantReadbackMarker = $selfText.Contains(('pm grant POST_NOTIFICATIONS ' + 'readback attempt='))
    $h3Pass = [bool]($grantReadTrue -and (-not $grantReadFalse) -and (-not $grantReadEmpty) -and $grantReadbackMarker -and ($clearLogIdx -gt 0) -and ($grantLogIdx -gt $clearLogIdx))
    $tests += [pscustomobject]@{ Name = '81_clear_before_grant_and_granted_readback'; Pass = $h3Pass; Info = ("granted={0}/{1}/{2} readbackMarker={3} clearIdx={4} grantIdx={5}" -f $grantReadTrue, $grantReadFalse, $grantReadEmpty, $grantReadbackMarker, $clearLogIdx, $grantLogIdx) }

    # -------- 82: M1 引擎预热 - 普通启动参数 + 等待状态机 + 脚本门标记 --------
    $normalStartArgs = @(Get-AppNormalStartArgs -PackageName 'cn.xdownload.mobile.dev' -ActivityName 'cn.xdownload.mobile.MainActivity')
    $normalStartText = ($normalStartArgs -join ' ')
    $prepWait = Get-EnginePrepDecision -ElapsedMs 0 -IntervalMs 500 -TimeoutMs 20000 -EngineDirPresent $false -AppForeground $true
    $prepReady = Get-EnginePrepDecision -ElapsedMs 1500 -IntervalMs 500 -TimeoutMs 20000 -EngineDirPresent $true -AppForeground $true
    $prepTimeout = Get-EnginePrepDecision -ElapsedMs 20000 -IntervalMs 500 -TimeoutMs 20000 -EngineDirPresent $false -AppForeground $true
    $prepFgTimeout = Get-EnginePrepDecision -ElapsedMs 20000 -IntervalMs 500 -TimeoutMs 20000 -EngineDirPresent $true -AppForeground $false
    $m1NeedleForceStop = ('ENGINE_PREP ' + 'force_stop')
    $m1NeedleEngineDir = ('ls -d ' + 'files/engine')
    $m1Pass = [bool](($normalStartText -eq 'shell am start -W -n cn.xdownload.mobile.dev/cn.xdownload.mobile.MainActivity') -and ($prepWait.State -eq 'wait') -and ($prepWait.Reason -eq 'waiting_for_engine_dir') -and ($prepReady.State -eq 'ready') -and ($prepTimeout.State -eq 'timeout') -and ($prepTimeout.Reason -eq 'engine_not_initialized') -and ($prepFgTimeout.State -eq 'timeout') -and ($prepFgTimeout.Reason -eq 'engine_prep_foreground_timeout') -and $selfText.Contains($m1NeedleForceStop) -and $selfText.Contains($m1NeedleEngineDir))
    $tests += [pscustomobject]@{ Name = '82_engine_prep_restart_wait_state_machine'; Pass = $m1Pass; Info = ("args={0} wait={1}/{2} ready={3} timeout={4}/{5} fgTimeout={6}" -f $normalStartText, $prepWait.State, $prepWait.Reason, $prepReady.State, $prepTimeout.State, $prepTimeout.Reason, $prepFgTimeout.Reason) }

    # -------- 83: M2 headers put 落日志后才发 proxy put（顺序等待判据） --------
    $m2HdrOnly = "time=1 op=put result=ok code=- ref=xd-probe-headers ref_len=16 value_len=34 readback=match`n"
    $m2Both = $m2HdrOnly + "time=2 op=put result=ok code=- ref=xd-probe-proxy ref_len=14 value_len=26 readback=match`n"
    $m2HdrAssess = Get-SecretProbeLogAssessment -Text $m2HdrOnly -Ref 'xd-probe-headers' -Op 'put' -ExpectResult 'ok' -ExpectReadback 'match'
    $m2ProxyBefore = Get-SecretProbeLogAssessment -Text $m2HdrOnly -Ref 'xd-probe-proxy' -Op 'put' -ExpectResult 'ok' -ExpectReadback 'match'
    $m2ProxyAfter = Get-SecretProbeLogAssessment -Text $m2Both -Ref 'xd-probe-proxy' -Op 'put' -ExpectResult 'ok' -ExpectReadback 'match'
    $m2Marker = ('SECRET_PUT_HEADERS_' + 'WAIT')
    $m2Pass = [bool]($m2HdrAssess.Pass -and (-not $m2ProxyBefore.Pass) -and $m2ProxyAfter.Pass -and $selfText.Contains($m2Marker))
    $tests += [pscustomobject]@{ Name = '83_secret_put_sequential_wait'; Pass = $m2Pass; Info = ("headersReady={0} proxyBefore={1} proxyAfter={2} marker={3}" -f $m2HdrAssess.Pass, $m2ProxyBefore.Pass, $m2ProxyAfter.Pass, $selfText.Contains($m2Marker)) }

    # -------- 84: M3 两处 logcat 判据前清屏并断言 exit=0 --------
    $m3ClearCount = ([regex]::Matches($selfText, "Invoke-Adb @\('logcat', '-c'\)")).Count
    $m3NeedleChainCrit = ('logcat_clear_before_' + 'chain_failed')
    $m3NeedleRestartCrit = ('logcat_clear_before_' + 'restart_failed')
    $m3NeedleChainLog = ('logcat -c before ' + 'chain exit=')
    $m3Pass = [bool](($m3ClearCount -ge 2) -and $selfText.Contains($m3NeedleChainCrit) -and $selfText.Contains($m3NeedleRestartCrit) -and $selfText.Contains($m3NeedleChainLog))
    $tests += [pscustomobject]@{ Name = '84_logcat_clear_before_both_checks'; Pass = $m3Pass; Info = ("clearCount={0} chainCrit={1} restartCrit={2}" -f $m3ClearCount, $selfText.Contains($m3NeedleChainCrit), $selfText.Contains($m3NeedleRestartCrit)) }

    # -------- 85: M4 R2 轮询上限 90s --------
    $m4Needle = ('(Get-Date).AddSeconds(' + '$R2PollTimeoutSec)')
    $m4Pass = [bool](($R2PollTimeoutSec -eq 90) -and $selfText.Contains($m4Needle))
    $tests += [pscustomobject]@{ Name = '85_r2_poll_timeout_90s'; Pass = $m4Pass; Info = ("timeoutSec={0} usedInDeadline={1}" -f $R2PollTimeoutSec, $selfText.Contains($m4Needle)) }

    # -------- 86: H2 主流程 tasks.json 禁用明文不再传 proxyValue（任务 URL origin 误报防护） --------
    $h2MainSafe = [bool](($selfText -match '-Forbidden @\(\$HeaderProbeValue, \$HeaderName, \$headerJsonValue\)') -and (-not ($selfText -match '-Forbidden @\([^\r\n]*\$proxyValue')))
    $h2KeyTokens = [bool]($selfText.Contains(('tasks_json_headers_' + 'key_present')) -and $selfText.Contains(('tasks_json_proxy_' + 'key_present')))
    $h2MainPass = [bool]($h2MainSafe -and $h2KeyTokens)
    $tests += [pscustomobject]@{ Name = '86_tasks_json_forbidden_excludes_task_url'; Pass = $h2MainPass; Info = ("mainForbiddenSafe={0} keyTokens={1}" -f $h2MainSafe, $h2KeyTokens) }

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
    $dev = Test-AdbDeviceOnline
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
    foreach ($tmpName in @('expected.bin')) {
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
    # 设备离线短路：先探测 adb devices；目标 serial 缺失或 state 非 device 时跳过全部设备侧清理。
    $dev = Test-AdbDeviceOnline
    if (-not $dev.Online) {
        $script:DeviceOffline = $true
        $script:Resource['deviceOffline'] = $true
        $script:Resource['cleanupDeviceSkipped'] = $true
        $devText = (($dev.Text -replace '\s+', ' ').Trim())
        $lines += ("DEVICE_OFFLINE serial={0} stage=cleanup devices={1}" -f $Serial, $devText)
        $lines += 'device_cleanup_not_executed reason=DEVICE_OFFLINE'
        if ($null -ne $script:Saf) {
            $script:Saf.cleanupDeviceSkipped = $true
            $script:Saf.cleanupDocDelete = 'skipped_device_offline'
            $script:Saf.cleanupPhysicalDelete = 'skipped_device_offline'
        }
        $text = ($lines -join "`r`n") + "`r`n"
        Add-Content -LiteralPath $CleanupLog -Value $text -Encoding UTF8
        Write-RunLog ("DEVICE_OFFLINE stage=cleanup serial={0} devices={1}" -f $Serial, $devText)
        Write-RunLog ("cleanup:`n" + $text)
        $bad = @($lines | Where-Object { $_ -match '_error|still_listed=True|package_present_after_uninstall=True|only_real_package=False|saf_document_still_present=True|saf_physical_file_still_present=True|saf_cleanup_document_unverified=True' })
        return $bad
    }
    $script:DeviceOffline = $false
    $script:Resource['deviceOffline'] = $false
    $script:Resource['cleanupDeviceSkipped'] = $false
    try {
        if ($script:ReverseAdded) {
            $rr = Invoke-Adb @('reverse', '--remove', ("tcp:{0}" -f $Port))
            $list = Invoke-Adb @('reverse', '--list')
            $still = ($list.Text -match ("tcp:" + $Port + '\s+tcp:' + $Port))
            $lines += ("reverse_remove_port={0} exit={1} still_listed={2}" -f $Port, $rr.ExitCode, $still)
            if ($still -or $rr.ExitCode -ne 0) { $lines += 'reverse_remove_error' }
        }
    } catch {
        $lines += ("reverse_remove_error " + $_.Exception.Message)
    }
    if ($script:ReverseAdded) { $script:ReverseAdded = $false }

    $docUri = ''
    $physPath = ''
    if ($null -ne $script:Saf) {
        $docUri = [string]$script:Saf.safDocumentUri
        $physPath = [string]$script:Saf.physicalPath
    }

    try {
        $fs = Invoke-Adb @('shell', 'am', 'force-stop', $Package)
        $lines += ("adb shell am force-stop {0} -> exit={1} out={2}" -f $Package, $fs.ExitCode, (($fs.Text -replace '\s+', ' ').Trim()))
    } catch { $lines += ("force_stop_error " + $_.Exception.Message) }
    try {
        $HomeKey = Invoke-Adb @('shell', 'input', 'keyevent', 'KEYCODE_HOME')
        $lines += ("adb shell input keyevent KEYCODE_HOME -> exit={0} out={1}" -f $HomeKey.ExitCode, (($HomeKey.Text -replace '\s+', ' ').Trim()))
    } catch { $lines += ("keyevent_home_error " + $_.Exception.Message) }

    # SAF 测试文件清理：物理 rm -f + 回读 test -f 为硬判据；文档 URI 删除命令仅作尝试记录
    # （W2 实证：shell/run-as 的 content 命令访问 SAF 文档均报 Permission Denial，不作为判据；
    # ExternalStorageProvider 直读文件系统，物理文件删除即文档消失）。
    if (($docUri -ne '') -or ($physPath -ne '')) {
        $docAbsent = $false
        $docDeleteMethod = 'not_attempted'
        if ($docUri -ne '') {
            try {
                $delCmd = ("run-as {0} content delete --uri {1}" -f $Package, (Quote-RemoteShellPath $docUri))
                $del = Invoke-Adb @('shell', $delCmd) -TimeoutMs 30000
                $docDeleteMethod = 'run_as_content_delete_attempted_non_hard'
                $lines += ("saf_doc_delete_run_as attempt=1 exit={0} hard=false out={1}" -f $del.ExitCode, (($del.Text -replace '\s+', ' ').Trim()))
            } catch {
                $lines += 'saf_doc_delete_run_as attempt=1 exit=-1 hard=false'
            }
        }
        if ($physPath -ne '') {
            $rmCmd = ("rm -f " + (Quote-RemoteShellPath $physPath))
            $rm = Invoke-Adb @('shell', $rmCmd)
            $lines += ("saf_physical_rm -> exit={0} out={1}" -f $rm.ExitCode, (($rm.Text -replace '\s+', ' ').Trim()))
            $testCmd = ("test -f " + (Quote-RemoteShellPath $physPath) + " && echo yes || echo no")
            $t = Invoke-Adb @('shell', $testCmd)
            $physAbsent = [bool](($t.ExitCode -eq 0) -and ($t.Text -match '(?m)^\s*no\s*$'))
            if (-not $physAbsent) { $lines += 'saf_physical_file_still_present=True' }
            else { $lines += 'saf_physical_absent=True' }
            $docAbsent = $physAbsent
            $script:Saf.cleanupPhysicalDelete = 'rm_f'
            $script:Saf.cleanupDocDelete = $(if ($docDeleteMethod -eq 'not_attempted') { 'implied_by_physical_rm_f_non_hard' } else { $docDeleteMethod })
        } else {
            $physAbsent = $true
            $docAbsent = $true
            $script:Saf.cleanupPhysicalDelete = 'not_available_no_physical_path'
            $script:Saf.cleanupDocDelete = $(if ($docDeleteMethod -eq 'not_attempted') { 'not_available_no_doc_uri' } else { $docDeleteMethod })
        }
        $script:Saf.cleanupDocumentAbsent = [bool]$docAbsent
        $script:Saf.cleanupPhysicalAbsent = [bool]$physAbsent
        if (($docUri -ne '') -and (-not $docAbsent)) { $lines += 'saf_cleanup_document_unverified=True' }
    }

    $steps = @(
        @('shell', 'pm', 'clear', $Package),
        @('uninstall', $Package)
    )
    foreach ($step in $steps) {
        try {
            $r = Invoke-Adb $step
            $lines += (("adb " + ($step -join ' ') + " -> exit=" + $r.ExitCode + " out=" + (($r.Text -replace '\s+', ' ').Trim())))
            if (($step[0] -eq 'shell') -and ($r.ExitCode -ne 0)) { $lines += 'pm_clear_error' }
            if (($step[0] -eq 'uninstall') -and (($r.ExitCode -ne 0) -or ($r.Text -notmatch '(?m)^\s*Success\s*$'))) { $lines += 'uninstall_error' }
        } catch {
            $lines += (("adb " + ($step -join ' ') + " -> threw " + $_.Exception.Message))
            if ($step[0] -eq 'uninstall') { $lines += 'uninstall_error' }
        }
    }

    # uninstall 后再做一次 SAF 测试文件清理与回读（此时应用持久化 SAF 授权随卸载移除，物理 rm 仍可执行）。
    if ($physPath -ne '') {
        try {
            $rm2 = Invoke-Adb @('shell', ("rm -f " + (Quote-RemoteShellPath $physPath)))
            $lines += ("adb shell rm -f (post-uninstall) -> exit={0} out={1}" -f $rm2.ExitCode, (($rm2.Text -replace '\s+', ' ').Trim()))
            $t2 = Invoke-Adb @('shell', ("test -f " + (Quote-RemoteShellPath $physPath) + " && echo yes || echo no"))
            if (($t2.ExitCode -eq 0) -and ($t2.Text -match '(?m)^\s*no\s*$')) {
                $lines += 'saf_physical_absent_post_uninstall=True'
                $script:Saf.cleanupPhysicalAbsent = $true
            } else {
                $lines += 'saf_physical_file_still_present=True'
                $script:Saf.cleanupPhysicalAbsent = $false
            }
        } catch { $lines += ("post_uninstall_saf_cleanup_error " + $_.Exception.Message) }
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
    $text = ($lines -join "`r`n") + "`r`n"
    Add-Content -LiteralPath $CleanupLog -Value $text -Encoding UTF8
    Write-RunLog ("cleanup:`n" + $text)
    $bad = @($lines | Where-Object { $_ -match '_error|uninstall_error|still_listed=True|package_present_after_uninstall=True|only_real_package=False|saf_document_still_present=True|saf_physical_file_still_present=True|saf_cleanup_document_unverified=True' })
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
    if (($PublicDirName -notmatch '^[A-Za-z0-9._-]+$') -or ($PublicDirName -eq '.') -or ($PublicDirName -eq '..')) { throw ("public_dir_name_invalid: " + $PublicDirName) }
    if (-not (Test-SecretRefValid $HeadersRef)) { throw ("headers_ref_invalid: " + $HeadersRef) }
    if (-not (Test-SecretRefValid $ProxyRef)) { throw ("proxy_ref_invalid: " + $ProxyRef) }
    if ($HeadersRef -eq $ProxyRef) { throw 'secret_refs_must_differ' }
    if ($HeaderName -notmatch '^[A-Za-z0-9_-]{1,64}$') { throw ("header_name_invalid: " + $HeaderName) }
    if ($HeaderProbeValue -notmatch '^[A-Za-z0-9._-]{1,128}$') { throw 'header_probe_value_invalid' }
    if ($ChainTimeoutSec -lt 20 -or $ChainTimeoutSec -gt 180) { throw ("chain_timeout_invalid: " + $ChainTimeoutSec) }
    if ($EnginePrepTimeoutMs -lt 2000 -or $EnginePrepTimeoutMs -gt 120000) { throw ("engine_prep_timeout_invalid: " + $EnginePrepTimeoutMs) }
    $expectedDuration = [double]$SizeBytes / [double]$ThrottleBps
    if ($expectedDuration -lt 9.0 -or $expectedDuration -gt 22.0) { throw ("size/throttle gives {0:N1}s outside 10-20s target window" -f $expectedDuration) }

    $headerJsonValue = '{"' + $HeaderName + '":"' + $HeaderProbeValue + '"}'
    $headerSha = Get-Sha256Hex -Text $HeaderProbeValue
    $proxyValue = ("http://127.0.0.1:{0}" -f $Port)
    $script:W3HeaderSha = $headerSha

    $apkItem = Get-Item -LiteralPath $Apk
    $apkSha = (Get-FileHash -LiteralPath $Apk -Algorithm SHA256).Hash.ToUpperInvariant()
    $apkName = $apkItem.Name
    $baselineSha = ''
    if (-not [string]::IsNullOrWhiteSpace($ExpectedSha256)) {
        $baselineSha = $ExpectedSha256.Trim().ToUpperInvariant()
        if ($baselineSha -notmatch '^[0-9A-F]{64}$') { throw 'expected_sha256_format_invalid' }
    } else {
        foreach ($sumsFile in @($SumsPath, $SumsPathW3)) {
            if (-not (Test-Path -LiteralPath $sumsFile)) { continue }
            foreach ($ln in (Get-Content -LiteralPath $sumsFile)) {
                if ($ln -match '^([0-9A-Fa-f]{64})\s+\S*' + [regex]::Escape($apkName) + '(\s+size=(\d+))?') {
                    $baselineSha = $Matches[1].ToUpperInvariant()
                    break
                }
            }
            if ($baselineSha -ne '') { break }
        }
    }
    if ($baselineSha -eq '') { throw ("apk_sha_baseline_missing: provide -ExpectedSha256 or entry in " + $SumsPath + ' / ' + $SumsPathW3) }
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
    $script:Resource['headersRef'] = $HeadersRef
    $script:Resource['proxyRef'] = $ProxyRef
    $script:Resource['headerName'] = $HeaderName
    $script:Resource['headerValueSha256'] = $headerSha
    $script:Resource['publicDirName'] = $PublicDirName

    $expectedUrl = ("http://127.0.0.1:{0}/files/p1-chain.bin?size={1}&seed={2}" -f $Port, $SizeBytes, $Seed)
    $deviceUrl = ("http://127.0.0.1:{0}/files/p1-chain.bin?size={1}&seed={2}&throttleBps={3}" -f $Port, $SizeBytes, $Seed, $ThrottleBps)
    $shareUrl1 = ("http://127.0.0.1:{0}/files/share.bin?size=1024&seed=3" -f $Port)
    $shareUrl2 = ("http://127.0.0.1:{0}/files/share.bin?size=1024&seed=4" -f $Port)
    $r2Url = ("http://127.0.0.1:{0}/files/r2-probe.bin?size=262144&seed=5" -f $Port)
    $r2AbortUrl = ("http://127.0.0.1:{0}/files/r2-abort.bin?size=2097152&seed=6&throttleBps=65536" -f $Port)
    $script:W3ShareUrl1 = $shareUrl1
    $script:W3ShareUrl2 = $shareUrl2
    $expectedDuration = [double]$SizeBytes / [double]$ThrottleBps
    Write-RunLog ("plan deviceUrl={0} expectedDuration={1:N1}s shareUrl1={2} headersRef={3} proxyRef={4} headerSha={5}" -f $deviceUrl, $expectedDuration, $shareUrl1, $HeadersRef, $ProxyRef, $headerSha)

    $crit = @()

    if ($script:PlanOnly) {
        Write-RunLog "[WhatIf] host-side validation passed; no device or fixture-server action executed"
        Write-RunLog ("[WhatIf] node {0} --host 127.0.0.1 --port {1} --root {2} --log-file {3} --log-header {4}" -f $ServerScript, $Port, $FixtureRoot, $FixtureLog, $HeaderName)
        Write-RunLog ("[WhatIf] adb -s {0} reverse --list (ABORT if tcp:{1} already present); adb -s {0} reverse tcp:{1} tcp:{1}" -f $Serial, $Port)
        Write-RunLog ("[WhatIf] adb -s {0} install -r {1}; am force-stop; pm clear; pm grant POST_NOTIFICATIONS (retry 3x500ms, then dumpsys package readback granted=true)" -f $Serial, $Apk)
        Write-RunLog ("[WhatIf] H-02: am start -W -n {0}/{1} --es xdSecretRef {2} --es xdSecretValue '<headers JSON>'; poll run-as cat files/secretstore-probe.log -> op=put result=ok readback=match BEFORE proxy put; then proxy ref {3} put + poll; run-as cat shared_prefs/xd_secret_store.xml -> v1: envelope only, no plaintext; force-stop + reopen; get probe readback=present; delete probe (--ez xdSecretDelete true) -> op=remove result=ok readback=absent; get probe readback=absent" -f $Package, $Activity, $HeadersRef, $ProxyRef)
        Write-RunLog ("[WhatIf] engine prep: after H-02 get, am force-stop; am start -W -n {0}/{1} (normal, no extras); poll run-as ls -d files/engine every 500ms up to {2}ms while requiring foreground {0}; log ENGINE_PREP; timeout reason=engine_not_initialized" -f $Package, $Activity, $EnginePrepTimeoutMs)
        Write-RunLog ("[WhatIf] H-03: logcat -c assert exit=0; am start --es xdP1Url '<deviceUrl>' --es xdP1HeadersRef {0} --es xdP1ProxyRef {1}; poll run-as cat files/p1-chain.log until PASS/FAIL; fixture.log require hdr.{2}=<sha256> at least once and note=proxy_absolute_form at least once; run-as cat files/engine/db/tasks.json require headers_ref/proxy_ref and NO headers/proxy value keys, forbidden header value/name absent (task URL in uris is expected, not plaintext); logcat -s XdAndroidHostOps require resolveSecret ok headers/proxy; force-stop + logcat -c assert exit=0 + am start (no extras) -> logcat require resolveSecret ok again (restart re-resolve)" -f $HeadersRef, $ProxyRef, $HeaderName.ToLowerInvariant())
        Write-RunLog ("[WhatIf] share: force-stop; am start -W -a android.intent.action.SEND -t text/plain --es android.intent.extra.TEXT '<shareUrl1>' -n {0}/{1}; poll files/share-probe.log via=onCreate result=links text contains share URL; uiautomator dump contains URL; running send shareUrl2 -> via=onNewIntent; tasks.json does not contain share.bin (not auto-submitted)" -f $Package, $Activity)
        Write-RunLog ("[WhatIf] R2 (unless -SkipR2): am start --es xdR2Probe true --es xdR2Url '<r2Url>' --es xdR2AbortUrl '<r2AbortUrl>'; poll files/r2-probe.log up to {0}s -> settings_patch_valid_mediastore/invalid_rejected/restore + task_private_remove + task_abort_remove ok and step=finish ok=true" -f $R2PollTimeoutSec)
        Write-RunLog ("[WhatIf] cleanup: stop fixture pid; adb reverse --remove tcp:{0} only; force-stop; KEYCODE_HOME; pm clear {1}; adb uninstall {1}; verify pm list packages xdownload only cn.xdownload.mobile" -f $Port, $Package)
        Write-RunLog "[WhatIf] adb timeouts: default 30000ms; install/pull/query 60000ms; logcat/dump/screencap 15000ms; on timeout Kill child, TimedOut=true, ExitCode=124; failure evidence/cleanup probe adb devices first (serial defaults to script serial) and skip device-side commands with DEVICE_OFFLINE"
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
        Write-RunLog ("host preflight expected content size={0} sha256={1} headerSha={2}" -f $SizeBytes, $expectedSha, $headerSha)
        $script:Resource['expectedSha256'] = $expectedSha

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
        Write-RunLog ("host preflight fixture.log shared-read ok bytes={0} status_200={1} redirect_present={2} logHeader={3}" -f $fixtureLogText.Length, ($fixtureLogText -match 'status=200'), (Test-Path -LiteralPath $FixtureOut), $HeaderName)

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

        # ---------- fixture-server ----------
        Start-FixtureServerAndWaitHealthy

        # 预期内容哈希：同 size+seed 不限速取一次（主机直连，不带测试头/代理）。
        $expectedFile = Join-Path $OutDir 'expected.bin'
        Invoke-WebRequest -UseBasicParsing -Uri $expectedUrl -OutFile $expectedFile -TimeoutSec 60
        $expectedItem = Get-Item -LiteralPath $expectedFile
        if ($expectedItem.Length -ne $SizeBytes) { throw ("expected_size_mismatch: {0} != {1}" -f $expectedItem.Length, $SizeBytes) }
        $expectedSha = (Get-FileHash -LiteralPath $expectedFile -Algorithm SHA256).Hash.ToUpperInvariant()
        $requiredSha = Get-ExpectedContentSha256Requirement -SizeBytes $SizeBytes -SeedValue $Seed
        if (($requiredSha -ne '') -and ($expectedSha -ne $requiredSha)) {
            throw ("expected_content_sha_mismatch_default: computed=" + $expectedSha + " expected=" + $requiredSha)
        }
        [System.IO.File]::WriteAllText((Join-Path $OutDir 'expected.sha256'), ("{0}  size={1}  seed={2}  target=private  url={3}`r`n" -f $expectedSha, $SizeBytes, $Seed, $expectedUrl), (New-Object System.Text.UTF8Encoding($false)))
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

        $script:Stage = 'run'

        # ---------- 安装 / 权限 / 清数据 ----------
        $install = Invoke-Adb @('install', '-r', $Apk) -TimeoutMs 60000
        Write-RunLog ("install exit={0} timed_out={1} out={2}" -f $install.ExitCode, [bool]$install.TimedOut, ($install.Text -replace '\s+', ' '))
        [System.IO.File]::WriteAllText((Join-Path $OutDir 'install.txt'), $install.Text, (New-Object System.Text.UTF8Encoding($false)))
        $installOk = ($install.ExitCode -eq 0 -and (-not $install.TimedOut) -and $install.Text -match '(?m)^\s*Success\s*$')
        if (-not $installOk) {
            $installDev = Test-AdbDeviceOnline
            if (-not $installDev.Online) {
                $script:DeviceOffline = $true
                $script:Resource['deviceOffline'] = $true
                Write-RunLog ("ABORT:DEVICE_OFFLINE stage=run reason=install_failed serial={0} install_exit={1} install_timed_out={2} devices={3}" -f $Serial, $install.ExitCode, [bool]$install.TimedOut, (($installDev.Text -replace '\s+', ' ').Trim()))
                throw ("ABORT:DEVICE_OFFLINE: install_failed_device_offline serial={0} install_exit={1} install_timed_out={2}" -f $Serial, $install.ExitCode, [bool]$install.TimedOut)
            }
            throw ("install_failed: " + ($install.Text -replace '\s+', ' '))
        }

        $pmPath = Wait-PackageVisible -TimeoutMs 15000 -IntervalMs 500
        $script:Resource['packageVisibleAttempt'] = $pmPath.Attempt
        $script:Resource['packageVisibleMs'] = $pmPath.ElapsedMs
        Write-Preflight ("installed: exit={0} output={1}" -f $pmPath.Result.ExitCode, $pmPath.OutputSummary)
        if (-not $pmPath.Visible) { throw 'package_not_present_after_install' }

        $fs = Invoke-Adb @('shell', 'am', 'force-stop', $Package)
        Write-RunLog ("force-stop exit={0} out={1}" -f $fs.ExitCode, ($fs.Text -replace '\s+', ' '))
        $clr = Invoke-Adb @('shell', 'pm', 'clear', $Package)
        Write-RunLog ("pm clear exit={0} out={1}" -f $clr.ExitCode, ($clr.Text -replace '\s+', ' '))
        $clearOk = ($clr.ExitCode -eq 0 -and $clr.Text -match '(?m)^\s*Success\s*$')
        if (-not $clearOk) { throw ("pm_clear_failed: " + ($clr.Text -replace '\s+', ' ')) }

        # H3：pm clear 会重置运行期权限；授权必须在 clear 之后（照 W2c），并回读 dumpsys package 的 granted=true。
        $grant = $null
        $grantMaxAttempts = 3
        $pkgGrantedInitial = $false
        for ($grantAttempt = 1; $grantAttempt -le $grantMaxAttempts; $grantAttempt++) {
            $grant = Invoke-Adb @('shell', 'pm', 'grant', $Package, 'android.permission.POST_NOTIFICATIONS')
            Write-RunLog ("pm grant POST_NOTIFICATIONS attempt={0}/{1} exit={2} out={3}" -f $grantAttempt, $grantMaxAttempts, $grant.ExitCode, ($grant.Text -replace '\s+', ' '))
            $grantOk = Test-GrantSuccess -Text $grant.Text -ExitCode $grant.ExitCode
            $pkgDump = Invoke-Adb @('shell', 'dumpsys', 'package', $Package)
            $pkgGrantedInitial = Test-NotificationPermissionGranted -DumpText $pkgDump.Text
            Write-RunLog ("pm grant POST_NOTIFICATIONS readback attempt={0}/{1} grantOk={2} dumpExit={3} granted={4}" -f $grantAttempt, $grantMaxAttempts, $grantOk, $pkgDump.ExitCode, $pkgGrantedInitial)
            if ($grantOk -and $pkgGrantedInitial) { break }
            if ($grantAttempt -lt $grantMaxAttempts) {
                Start-Sleep -Milliseconds 500
                $pmPath = Wait-PackageVisible -TimeoutMs 5000 -IntervalMs 500
                if (-not $pmPath.Visible) { throw 'package_not_present_after_install' }
            }
        }
        $script:Resource['notificationPackageGrantedInitial'] = [bool]$pkgGrantedInitial
        if (-not $pkgGrantedInitial) { Write-RunLog 'WARN notification_grant_not_confirmed_after_retries' }

        # ================= H-02：SecretStore put 探针 =================
        $putHArgs = @('shell', 'am', 'start', '-W', '-n', ("{0}/{1}" -f $Package, $Activity), '--es', 'xdSecretRef', $HeadersRef, '--es', 'xdSecretValue', ("'" + $headerJsonValue + "'"))
        $putH = Invoke-Adb $putHArgs
        Write-RunLog ("secret put headers ref={0} exit={1} out={2}" -f $HeadersRef, $putH.ExitCode, (($putH.Text -replace '\s+', ' ').Trim()))

        # M2：等 headers put 落日志（op=put result=ok readback=match）后再发 proxy put，避免两次 put 乱序/覆盖。
        $secPutOk = $false
        $secPutText = ''
        $secPutHeadersOk = $false
        $secHdrDeadline = (Get-Date).AddSeconds(20)
        while ((Get-Date) -lt $secHdrDeadline) {
            $sr = Invoke-Adb @('shell', ("run-as {0} cat {1}" -f $Package, (Quote-RemoteShellPath $SecretProbeRelFile)))
            if (($sr.ExitCode -eq 0) -and (-not [string]::IsNullOrWhiteSpace($sr.Text))) {
                $secPutText = ($sr.Text -replace "`r", '')
                $assessHNow = Get-SecretProbeLogAssessment -Text $secPutText -Ref $HeadersRef -Op 'put' -ExpectResult 'ok' -ExpectReadback 'match'
                if ($assessHNow.Pass) { $secPutHeadersOk = $true; break }
            }
            Start-Sleep -Milliseconds 500
        }
        Write-RunLog ("SECRET_PUT_HEADERS_WAIT pass={0}" -f $secPutHeadersOk)

        $putPArgs = @('shell', 'am', 'start', '-W', '-n', ("{0}/{1}" -f $Package, $Activity), '--es', 'xdSecretRef', $ProxyRef, '--es', 'xdSecretValue', ("'" + $proxyValue + "'"))
        $putP = Invoke-Adb $putPArgs
        Write-RunLog ("secret put proxy ref={0} exit={1} out={2}" -f $ProxyRef, $putP.ExitCode, (($putP.Text -replace '\s+', ' ').Trim()))

        $secDeadline = (Get-Date).AddSeconds(20)
        while ((Get-Date) -lt $secDeadline) {
            $sr = Invoke-Adb @('shell', ("run-as {0} cat {1}" -f $Package, (Quote-RemoteShellPath $SecretProbeRelFile)))
            if (($sr.ExitCode -eq 0) -and (-not [string]::IsNullOrWhiteSpace($sr.Text))) {
                $secPutText = ($sr.Text -replace "`r", '')
                $assessH = Get-SecretProbeLogAssessment -Text $secPutText -Ref $HeadersRef -Op 'put' -ExpectResult 'ok' -ExpectReadback 'match'
                $assessP = Get-SecretProbeLogAssessment -Text $secPutText -Ref $ProxyRef -Op 'put' -ExpectResult 'ok' -ExpectReadback 'match'
                if ($assessH.Pass -and $assessP.Pass) { $secPutOk = $true; break }
            }
            Start-Sleep -Milliseconds 500
        }
        if ($secPutText -ne '') {
            [System.IO.File]::WriteAllText((Join-Path $OutDir 'secretstore-probe-put.log'), $secPutText, (New-Object System.Text.UTF8Encoding($false)))
        }
        $assessPutH = Get-SecretProbeLogAssessment -Text $secPutText -Ref $HeadersRef -Op 'put' -ExpectResult 'ok' -ExpectReadback 'match'
        $assessPutP = Get-SecretProbeLogAssessment -Text $secPutText -Ref $ProxyRef -Op 'put' -ExpectResult 'ok' -ExpectReadback 'match'
        $script:W3.secretPutHeaders = $(if ($assessPutH.Pass) { 'PASS' } else { 'FAIL' })
        $script:W3.secretPutProxy = $(if ($assessPutP.Pass) { 'PASS' } else { 'FAIL' })
        if (-not $assessPutH.Pass) { $crit += @($assessPutH.Failures | ForEach-Object { 'headers_' + $_ }) }
        if (-not $assessPutP.Pass) { $crit += @($assessPutP.Failures | ForEach-Object { 'proxy_' + $_ }) }
        Write-RunLog ("SECRET_PUT headersPass={0} proxyPass={1}" -f $assessPutH.Pass, $assessPutP.Pass)

        # ---------- SharedPreferences 密文核对（不落明文） ----------
        $prefs = Invoke-Adb @('shell', ("run-as {0} cat {1}" -f $Package, (Quote-RemoteShellPath $SecretPrefsRelFile)))
        $prefsText = if ($prefs.ExitCode -eq 0) { ($prefs.Text -replace "`r", '') } else { '' }
        [System.IO.File]::WriteAllText((Join-Path $OutDir 'secret-store-prefs.xml'), $prefsText, (New-Object System.Text.UTF8Encoding($false)))
        $envRe = 'v1:[A-Za-z0-9+/=]+:[A-Za-z0-9+/=]+'
        $envMatches = @([regex]::Matches($prefsText, $envRe))
        $hasHeaderKey = [bool]($prefsText -match ('secret\.' + [regex]::Escape($HeadersRef) + '"'))
        $hasProxyKey = [bool]($prefsText -match ('secret\.' + [regex]::Escape($ProxyRef) + '"'))
        $plainLeak = [bool](($prefsText.Contains($HeaderProbeValue)) -or ($prefsText.Contains($HeaderName)) -or ($prefsText.Contains($proxyValue)))

        # 判据行仅记录计数与前缀，不回显任何值。
        Write-RunLog ("SECRET_PREFS exit={0} keysHeader={1} keysProxy={2} envelopeCount={3} plaintextLeak={4}" -f $prefs.ExitCode, $hasHeaderKey, $hasProxyKey, $envMatches.Count, $plainLeak)
        $prefsEnvOk = ($prefs.ExitCode -eq 0 -and $hasHeaderKey -and $hasProxyKey -and ($envMatches.Count -ge 2))
        $script:W3.secretPrefsEnvelope = $(if ($prefsEnvOk) { 'PASS' } else { 'FAIL' })
        $script:W3.secretPrefsNoPlaintext = $(if ($prefs.ExitCode -eq 0 -and (-not $plainLeak)) { 'PASS' } else { 'FAIL' })
        if (-not $prefsEnvOk) { $crit += 'secret_prefs_envelope_missing' }
        if ($plainLeak) { $crit += 'secret_prefs_plaintext_leak' }

        # ================= H-02：重启后 get 探针 =================
        $fs2 = Invoke-Adb @('shell', 'am', 'force-stop', $Package)
        Write-RunLog ("force-stop before secret restart exit={0}" -f $fs2.ExitCode)
        $reopen1 = Invoke-Adb @('shell', 'am', 'start', '-W', '-n', ("{0}/{1}" -f $Package, $Activity))
        Write-RunLog ("reopen (no extras) exit={0} out={1}" -f $reopen1.ExitCode, (($reopen1.Text -replace '\s+', ' ').Trim()))
        Start-Sleep -Seconds 2
        $getH = Invoke-Adb @('shell', 'am', 'start', '-W', '-n', ("{0}/{1}" -f $Package, $Activity), '--es', 'xdSecretRef', $HeadersRef)
        Write-RunLog ("secret get after restart ref={0} exit={1} out={2}" -f $HeadersRef, $getH.ExitCode, (($getH.Text -replace '\s+', ' ').Trim()))
        $secGetOk = $false
        $secGetText = ''
        $secGetDeadline = (Get-Date).AddSeconds(15)
        while ((Get-Date) -lt $secGetDeadline) {
            $sr = Invoke-Adb @('shell', ("run-as {0} cat {1}" -f $Package, (Quote-RemoteShellPath $SecretProbeRelFile)))
            if (($sr.ExitCode -eq 0) -and (-not [string]::IsNullOrWhiteSpace($sr.Text))) {
                $secGetText = ($sr.Text -replace "`r", '')
                $assessGet = Get-SecretProbeLogAssessment -Text $secGetText -Ref $HeadersRef -Op 'get' -ExpectResult 'ok' -ExpectReadback 'present'
                if ($assessGet.Pass) { $secGetOk = $true; break }
            }
            Start-Sleep -Milliseconds 500
        }
        $assessGet = Get-SecretProbeLogAssessment -Text $secGetText -Ref $HeadersRef -Op 'get' -ExpectResult 'ok' -ExpectReadback 'present'
        if ($secGetText -ne '') {
            [System.IO.File]::WriteAllText((Join-Path $OutDir 'secretstore-probe-get-restart.log'), $secGetText, (New-Object System.Text.UTF8Encoding($false)))
        }
        $script:W3.secretGetAfterRestart = $(if ($assessGet.Pass) { 'PASS' } else { 'FAIL' })
        if (-not $assessGet.Pass) { $crit += @($assessGet.Failures | ForEach-Object { 'get_after_restart_' + $_ }) }
        Write-RunLog ("SECRET_GET_AFTER_RESTART pass={0}" -f $assessGet.Pass)

        # ================= M1：引擎预热门（force-stop → 普通启动 → 前台 + files/engine ≤20s） =================
        $prepFs = Invoke-Adb @('shell', 'am', 'force-stop', $Package)
        Write-RunLog ("ENGINE_PREP force_stop exit={0} out={1}" -f $prepFs.ExitCode, ($prepFs.Text -replace '\s+', ' '))
        $prepStartArgs = @(Get-AppNormalStartArgs -PackageName $Package -ActivityName $Activity)
        $prepStart = Invoke-Adb $prepStartArgs
        Write-RunLog ("ENGINE_PREP normal_start exit={0} out={1}" -f $prepStart.ExitCode, ($prepStart.Text -replace '\s+', ' '))
        [System.IO.File]::WriteAllText((Join-Path $OutDir 'am-start-engine-prep.txt'), $prepStart.Text, (New-Object System.Text.UTF8Encoding($false)))
        if (Test-AmStartFailed -Text $prepStart.Text -ExitCode $prepStart.ExitCode) { throw ("engine_prep_normal_start_failed: " + ($prepStart.Text -replace '\s+', ' ')) }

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
        $prepElapsed = [int]$prepSw.ElapsedMilliseconds
        if ($prepDecision.State -ne 'ready') {
            Write-RunLog ("ENGINE_PREP result=timeout reason={0} elapsedMs={1} engineDir={2} foreground={3}" -f $prepDecision.Reason, $prepElapsed, $engineDirPresent, $prepForeground)
            try {
                $ef = Invoke-Adb @('shell', ("run-as {0} find files -type f" -f $Package))
                $el = Invoke-Adb @('shell', ("run-as {0} ls -l files" -f $Package))
                $diagText = "find files -type f:`r`n" + $ef.Text + "`r`n--- run-as ls -l files ---`r`n" + $el.Text + "`r`n"
                [System.IO.File]::WriteAllText((Join-Path $OutDir 'engine-timeout-files.txt'), $diagText, (New-Object System.Text.UTF8Encoding($false)))
            } catch { }
            throw $prepDecision.Reason
        }
        Write-RunLog ("ENGINE_PREP result=ready elapsedMs={0} engineDir=files/engine foreground={1}" -f $prepElapsed, $prepForeground)

        # ================= H-03：主链（headersRef + proxyRef → fixture 直通代理 + 头注入） =================
        # M3：链中 resolveSecret 判据前清屏，避免历史日志假绿。
        $lcClearChain = Invoke-Adb @('logcat', '-c') -TimeoutMs 15000
        Write-RunLog ("logcat -c before chain exit={0}" -f $lcClearChain.ExitCode)
        if ($lcClearChain.ExitCode -ne 0) { $crit += 'logcat_clear_before_chain_failed' }
        Start-Sleep -Milliseconds 300
        $startArgs = @('shell', 'am', 'start', '-W', '-n', ("{0}/{1}" -f $Package, $Activity)) + @(Get-W3HarnessStartArgs -DeviceUrl $deviceUrl -HeadersRef $HeadersRef -ProxyRef $ProxyRef)
        $start = Invoke-Adb $startArgs
        Write-RunLog ("am start chain attempt=1 exit={0} out={1}" -f $start.ExitCode, ($start.Text -replace '\s+', ' '))
        if (Test-AmStartFailed -Text $start.Text -ExitCode $start.ExitCode) {
            Write-RunLog 'am start chain attempt=1 returned error; retrying once after 500ms'
            Start-Sleep -Milliseconds 500
            $start = Invoke-Adb $startArgs
            Write-RunLog ("am start chain attempt=2 exit={0} out={1}" -f $start.ExitCode, ($start.Text -replace '\s+', ' '))
        }
        [System.IO.File]::WriteAllText((Join-Path $OutDir 'am-start-chain.txt'), $start.Text, (New-Object System.Text.UTF8Encoding($false)))
        if (Test-AmStartFailed -Text $start.Text -ExitCode $start.ExitCode) { throw ("am_start_chain_failed: " + ($start.Text -replace '\s+', ' ')) }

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

        # 轮询 files/p1-chain.log
        $logText = ''
        $deadline = (Get-Date).AddSeconds($ChainTimeoutSec)
        $shotRunning = $false
        $logEverRead = $false
        while ((Get-Date) -lt $deadline) {
            $r = Invoke-Adb @('shell', ("run-as {0} cat {1}" -f $Package, (Quote-RemoteShellPath $ChainLogRel)))
            if (($r.ExitCode -eq 0) -and (-not [string]::IsNullOrWhiteSpace($r.Text))) {
                $logText = ($r.Text -replace "`r", '')
                $logEverRead = $true
                $isTerminal = [bool]($logText -match '(?m)^\d+ (PASS|FAIL) ')
                if ((-not $shotRunning) -and ($logText -match '(?m)^\d+ downloading ')) {
                    Save-Screenshot (Join-Path $OutDir 'screenshot-01-running.png') | Out-Null
                    $shotRunning = $true
                }
                if ($isTerminal) { break }
            }
            Start-Sleep -Milliseconds 1000
        }
        if ($logEverRead) {
            [System.IO.File]::WriteAllText($DeviceLogPath, $logText, (New-Object System.Text.UTF8Encoding($false)))
        }
        Write-RunLog ("chain log poll finished lines={0} pass_or_fail_seen={1}" -f (($logText -split "`n").Count), [bool]($logText -match '(?m)^\d+ (PASS|FAIL) '))
        if (-not $logEverRead) {
            Get-FailureExtras 'nolog'
            $crit += 'p1_chain_log_missing'
            throw ("p1_chain_log_missing: run-as cat {0} returned nothing within {1}s" -f $ChainLogRel, $ChainTimeoutSec)
        }
        $finalShot = Save-Screenshot (Join-Path $OutDir 'screenshot-02-final.png')

        # 主链日志解析（8 列单调；pause/frozen/resume/completed）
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
                    Ts = [long]$Matches[1]; Phase = [string]$Matches[2]; TaskId = [string]$Matches[3]; State = [string]$Matches[4]
                    Completed = [long]$Matches[5]; Total = [long]$Matches[6]; Speed = [long]$Matches[7]; Detail = [string]$Matches[8]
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
            $crit += 'chain_no_terminal_line'
            $script:W3.chainTerminal = 'TIMEOUT'
            throw ("log_no_terminal_line_within_timeout={0}s" -f $ChainTimeoutSec)
        }
        $taskId = $term.TaskId
        $script:Resource['taskId'] = $taskId
        $script:W3.chainTerminal = [string]$term.Phase
        $taskEntries = @($entries | Where-Object { $_.TaskId -eq $taskId })
        $add = $taskEntries | Where-Object { $_.Phase -eq 'add' } | Select-Object -First 1
        $dl = $taskEntries | Where-Object { $_.Phase -eq 'downloading' } | Select-Object -First 1
        $frozen = $taskEntries | Where-Object { $_.Phase -eq 'paused-frozen' } | Select-Object -First 1
        $resumed = $taskEntries | Where-Object { $_.Phase -eq 'resumed' } | Select-Object -First 1
        $completed = $taskEntries | Where-Object { $_.Phase -eq 'completed' } | Select-Object -First 1
        if ($term.Phase -eq 'FAIL') { $crit += ("harness_terminal=FAIL:" + $term.Detail) }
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
            if ($completed.Completed -le $resumed.Completed) { $crit += 'completed_not_after_resumed_bytes' }
        }

        # ---------- fixture.log：请求头哈希 + 代理绝对 URI 证据 ----------
        $fixtureText = ''
        $fixtureReadOk = $false
        $fixtureDeadline = (Get-Date).AddSeconds(5)
        while ((Get-Date) -lt $fixtureDeadline) {
            try {
                if (Test-Path -LiteralPath $FixtureLog) {
                    $fixtureText = Read-TextFileShared -Path $FixtureLog
                    $fixtureReadOk = $true
                    if ($fixtureText -match 'hdr\.' -and $fixtureText -match 'proxy_absolute_form') { break }
                }
            } catch { }
            Start-Sleep -Milliseconds 250
        }
        if ($fixtureReadOk) {
            [System.IO.File]::WriteAllText((Join-Path $OutDir 'fixture-w3.log'), $fixtureText, (New-Object System.Text.UTF8Encoding($false)))
        } else {
            $script:FixtureLogNeedPostStopRead = $true
        }
        $fixtureCheck = Get-FixtureInjectionCheck -Text $fixtureText -HeaderName $HeaderName -HeaderSha $headerSha -ExpectProxyNote 'proxy_absolute_form' -MinHeaderHits 1 -MinProxyHits 1
        $script:W3.fixtureHeaderInjected = $(if ($fixtureCheck.HeaderHits -ge 1) { 'PASS' } else { 'FAIL' })
        $script:W3.fixtureProxyInjected = $(if ($fixtureCheck.ProxyHits -ge 1) { 'PASS' } else { 'FAIL' })
        foreach ($ff in @($fixtureCheck.Failures)) { $crit += [string]$ff }
        Write-RunLog ("FIXTURE_INJECTION pass={0} headerHits={1} proxyHits={2} failures={3}" -f $fixtureCheck.Pass, $fixtureCheck.HeaderHits, $fixtureCheck.ProxyHits, (@($fixtureCheck.Failures) -join ','))

        # ---------- tasks.json：ref 存在 + 无明文 ----------
        $tasksRead = Invoke-Adb @('shell', ("run-as {0} cat {1}" -f $Package, (Quote-RemoteShellPath $TasksJsonRelFile)))
        $tasksText = if ($tasksRead.ExitCode -eq 0) { ($tasksRead.Text -replace "`r", '') } else { '' }
        [System.IO.File]::WriteAllText((Join-Path $OutDir 'tasks.json'), $tasksText, (New-Object System.Text.UTF8Encoding($false)))
        # H2：tasks.json 的 uris 必然包含任务 URL（与代理同 origin），不传 $proxyValue 当禁用明文；改为检查 "headers"/"proxy" 值键不存在。
        $tasksCheck = Get-TasksJsonSecretCheck -Text $tasksText -HeadersRef $HeadersRef -ProxyRef $ProxyRef -Forbidden @($HeaderProbeValue, $HeaderName, $headerJsonValue)
        $script:W3.tasksJsonRefs = $(if ($tasksCheck.RefsOk) { 'PASS' } else { 'FAIL' })
        $script:W3.tasksJsonNoPlaintext = $(if ($tasksCheck.NoPlaintext) { 'PASS' } else { 'FAIL' })
        foreach ($tf in @($tasksCheck.Failures)) { $crit += [string]$tf }
        Write-RunLog ("TASKS_JSON checkPass={0} refsOk={1} noPlaintext={2} failures={3} bytes={4}" -f $tasksCheck.Pass, $tasksCheck.RefsOk, $tasksCheck.NoPlaintext, (@($tasksCheck.Failures) -join ','), $tasksText.Length)

        # ---------- logcat：resolveSecret ok（链中） ----------
        $lcBefore = Invoke-Adb @('logcat', '-d', '-v', 'time', '-s', 'XdAndroidHostOps') -TimeoutMs 15000
        [System.IO.File]::WriteAllText((Join-Path $OutDir 'logcat-hostops-chain.txt'), $lcBefore.Text, (New-Object System.Text.UTF8Encoding($false)))
        $hasHdrBefore = [bool]($lcBefore.Text -match ('resolveSecret ok key=headers ref=' + [regex]::Escape($HeadersRef) + ' '))
        $hasProxyBefore = [bool]($lcBefore.Text -match ('resolveSecret ok key=proxy ref=' + [regex]::Escape($ProxyRef) + ' '))
        Write-RunLog ("LOGCAT_CHAIN resolveHeaders={0} resolveProxy={1}" -f $hasHdrBefore, $hasProxyBefore)
        if (-not ($hasHdrBefore -and $hasProxyBefore)) { $crit += 'logcat_resolve_secret_missing' }

        # ---------- 重启重解析：force-stop + logcat -c + 无 extra 重开 ----------
        $fs3 = Invoke-Adb @('shell', 'am', 'force-stop', $Package)
        Write-RunLog ("force-stop before restart re-resolve exit={0}" -f $fs3.ExitCode)
        $lcClear = Invoke-Adb @('logcat', '-c') -TimeoutMs 15000
        Write-RunLog ("logcat -c before restart exit={0}" -f $lcClear.ExitCode)
        if ($lcClear.ExitCode -ne 0) { $crit += 'logcat_clear_before_restart_failed' }
        Start-Sleep -Milliseconds 500
        $reopen2 = Invoke-Adb @('shell', 'am', 'start', '-W', '-n', ("{0}/{1}" -f $Package, $Activity))
        Write-RunLog ("reopen for restart re-resolve exit={0} out={1}" -f $reopen2.ExitCode, (($reopen2.Text -replace '\s+', ' ').Trim()))
        $hasHdrAfter = $false
        $hasProxyAfter = $false
        $lcAfterText = ''
        $lcDeadline = (Get-Date).AddSeconds(20)
        while ((Get-Date) -lt $lcDeadline) {
            $lcAfter = Invoke-Adb @('logcat', '-d', '-v', 'time', '-s', 'XdAndroidHostOps') -TimeoutMs 15000
            $lcAfterText = $lcAfter.Text
            $hasHdrAfter = [bool]($lcAfterText -match ('resolveSecret ok key=headers ref=' + [regex]::Escape($HeadersRef) + ' '))
            $hasProxyAfter = [bool]($lcAfterText -match ('resolveSecret ok key=proxy ref=' + [regex]::Escape($ProxyRef) + ' '))
            if ($hasHdrAfter -and $hasProxyAfter) { break }
            Start-Sleep -Milliseconds 750
        }
        [System.IO.File]::WriteAllText((Join-Path $OutDir 'logcat-hostops-restart.txt'), $lcAfterText, (New-Object System.Text.UTF8Encoding($false)))
        $restartOk = ($hasHdrAfter -and $hasProxyAfter)
        $script:W3.restartReresolve = $(if ($restartOk) { 'PASS' } else { 'FAIL' })
        if (-not $restartOk) { $crit += 'restart_reresolve_missing' }
        Write-RunLog ("RESTART_RERESOLVE headers={0} proxy={1}" -f $hasHdrAfter, $hasProxyAfter)

        # ================= H-02：删除探针 =================
        $delH = Invoke-Adb @('shell', 'am', 'start', '-W', '-n', ("{0}/{1}" -f $Package, $Activity), '--es', 'xdSecretRef', $HeadersRef, '--ez', 'xdSecretDelete', 'true')
        Write-RunLog ("secret delete ref={0} exit={1} out={2}" -f $HeadersRef, $delH.ExitCode, (($delH.Text -replace '\s+', ' ').Trim()))
        $secDelOk = $false
        $secDelText = ''
        $secDelDeadline = (Get-Date).AddSeconds(15)
        while ((Get-Date) -lt $secDelDeadline) {
            $sr = Invoke-Adb @('shell', ("run-as {0} cat {1}" -f $Package, (Quote-RemoteShellPath $SecretProbeRelFile)))
            if (($sr.ExitCode -eq 0) -and (-not [string]::IsNullOrWhiteSpace($sr.Text))) {
                $secDelText = ($sr.Text -replace "`r", '')
                $assessDel = Get-SecretProbeLogAssessment -Text $secDelText -Ref $HeadersRef -Op 'remove' -ExpectResult 'ok' -ExpectReadback 'absent'
                if ($assessDel.Pass) { $secDelOk = $true; break }
            }
            Start-Sleep -Milliseconds 500
        }
        $assessDel = Get-SecretProbeLogAssessment -Text $secDelText -Ref $HeadersRef -Op 'remove' -ExpectResult 'ok' -ExpectReadback 'absent'
        $script:W3.secretDelete = $(if ($assessDel.Pass) { 'PASS' } else { 'FAIL' })
        if (-not $assessDel.Pass) { $crit += @($assessDel.Failures | ForEach-Object { 'delete_' + $_ }) }
        $delGet = Invoke-Adb @('shell', 'am', 'start', '-W', '-n', ("{0}/{1}" -f $Package, $Activity), '--es', 'xdSecretRef', $HeadersRef)
        Write-RunLog ("secret get after delete ref={0} exit={1}" -f $HeadersRef, $delGet.ExitCode)
        $secAfterDelOk = $false
        $secAfterDelText = ''
        $secAfterDelDeadline = (Get-Date).AddSeconds(15)
        while ((Get-Date) -lt $secAfterDelDeadline) {
            $sr = Invoke-Adb @('shell', ("run-as {0} cat {1}" -f $Package, (Quote-RemoteShellPath $SecretProbeRelFile)))
            if (($sr.ExitCode -eq 0) -and (-not [string]::IsNullOrWhiteSpace($sr.Text))) {
                $secAfterDelText = ($sr.Text -replace "`r", '')
                $assessAfter = Get-SecretProbeLogAssessment -Text $secAfterDelText -Ref $HeadersRef -Op 'get' -ExpectResult 'ok' -ExpectReadback 'absent'
                if ($assessAfter.Pass) { $secAfterDelOk = $true; break }
            }
            Start-Sleep -Milliseconds 500
        }
        $assessAfter = Get-SecretProbeLogAssessment -Text $secAfterDelText -Ref $HeadersRef -Op 'get' -ExpectResult 'ok' -ExpectReadback 'absent'
        if ($secAfterDelText -ne '') {
            [System.IO.File]::WriteAllText((Join-Path $OutDir 'secretstore-probe-delete.log'), $secAfterDelText, (New-Object System.Text.UTF8Encoding($false)))
        }
        $script:W3.secretGetAfterDelete = $(if ($assessAfter.Pass) { 'PASS' } else { 'FAIL' })
        if (-not $assessAfter.Pass) { $crit += @($assessAfter.Failures | ForEach-Object { 'get_after_delete_' + $_ }) }
        Write-RunLog ("SECRET_DELETE removePass={0} getAfterDeletePass={1}" -f $assessDel.Pass, $assessAfter.Pass)

        # ================= 分享接收：冷启（onCreate）与运行中（onNewIntent） =================
        if (-not $SkipShare) {
            $shareFrag1 = ('share.bin?size=1024&seed=3')
            $shareFrag2 = ('share.bin?size=1024&seed=4')
            $fsShare = Invoke-Adb @('shell', 'am', 'force-stop', $Package)
            Write-RunLog ("force-stop before share cold exit={0}" -f $fsShare.ExitCode)
            Start-Sleep -Milliseconds 600
            $shareColdStart = Invoke-Adb @('shell', 'am', 'start', '-W', '-a', 'android.intent.action.SEND', '-t', 'text/plain', '--es', 'android.intent.extra.TEXT', ("'" + $shareUrl1 + "'"), '-n', ("{0}/{1}" -f $Package, $Activity))
            Write-RunLog ("share cold am start exit={0} out={1}" -f $shareColdStart.ExitCode, (($shareColdStart.Text -replace '\s+', ' ').Trim()))
            $shareText = ''
            $shareColdOk = $false
            $shareColdDeadline = (Get-Date).AddSeconds(15)
            while ((Get-Date) -lt $shareColdDeadline) {
                $sr = Invoke-Adb @('shell', ("run-as {0} cat {1}" -f $Package, (Quote-RemoteShellPath $ShareProbeRelFile)))
                if (($sr.ExitCode -eq 0) -and (-not [string]::IsNullOrWhiteSpace($sr.Text))) {
                    $shareText = ($sr.Text -replace "`r", '')
                    $asCold = Get-ShareProbeAssessment -Text $shareText -Via 'onCreate' -ExpectedFragment $shareFrag1
                    if ($asCold.Pass) { $shareColdOk = $true; break }
                }
                Start-Sleep -Milliseconds 500
            }
            $asCold = Get-ShareProbeAssessment -Text $shareText -Via 'onCreate' -ExpectedFragment $shareFrag1
            $script:W3.shareCold = $(if ($asCold.Pass) { 'PASS' } else { 'FAIL' })
            if (-not $asCold.Pass) { $crit += @($asCold.Failures | ForEach-Object { 'share_cold_' + $_ }) }
            Start-Sleep -Milliseconds 1200
            $dumpCold = Invoke-Adb @('shell', ("uiautomator dump " + (Quote-RemoteShellPath '/sdcard/xd-w3-share.xml'))) -TimeoutMs 15000
            if ($dumpCold.Text -match 'dumped to') {
                $xmlCold = Invoke-Adb @('shell', ("cat " + (Quote-RemoteShellPath '/sdcard/xd-w3-share.xml'))) -TimeoutMs 15000
                [System.IO.File]::WriteAllText((Join-Path $OutDir 'share-cold-dump.xml'), $xmlCold.Text, (New-Object System.Text.UTF8Encoding($false)))
                $dumpColdOk = Test-SharePrefillDump -DumpXml $xmlCold.Text -UrlFragment $shareFrag1
            } else { $dumpColdOk = $false }
            $script:Resource['shareColdDumpPrefill'] = [bool]$dumpColdOk
            Write-RunLog ("SHARE_COLD probePass={0} dumpPrefill={1}" -f $asCold.Pass, $dumpColdOk)

            # 运行中再次分享（singleTask -> onNewIntent）
            $shareWarmStart = Invoke-Adb @('shell', 'am', 'start', '-W', '-a', 'android.intent.action.SEND', '-t', 'text/plain', '--es', 'android.intent.extra.TEXT', ("'" + $shareUrl2 + "'"), '-n', ("{0}/{1}" -f $Package, $Activity))
            Write-RunLog ("share warm am start exit={0} out={1}" -f $shareWarmStart.ExitCode, (($shareWarmStart.Text -replace '\s+', ' ').Trim()))
            $shareWarmOk = $false
            $shareWarmDeadline = (Get-Date).AddSeconds(15)
            while ((Get-Date) -lt $shareWarmDeadline) {
                $sr = Invoke-Adb @('shell', ("run-as {0} cat {1}" -f $Package, (Quote-RemoteShellPath $ShareProbeRelFile)))
                if (($sr.ExitCode -eq 0) -and (-not [string]::IsNullOrWhiteSpace($sr.Text))) {
                    $shareText = ($sr.Text -replace "`r", '')
                    $asWarm = Get-ShareProbeAssessment -Text $shareText -Via 'onNewIntent' -ExpectedFragment $shareFrag2
                    if ($asWarm.Pass) { $shareWarmOk = $true; break }
                }
                Start-Sleep -Milliseconds 500
            }
            $asWarm = Get-ShareProbeAssessment -Text $shareText -Via 'onNewIntent' -ExpectedFragment $shareFrag2
            [System.IO.File]::WriteAllText((Join-Path $OutDir 'share-probe.log'), $shareText, (New-Object System.Text.UTF8Encoding($false)))
            $script:W3.shareWarm = $(if ($asWarm.Pass) { 'PASS' } else { 'FAIL' })
            if (-not $asWarm.Pass) { $crit += @($asWarm.Failures | ForEach-Object { 'share_warm_' + $_ }) }
            Start-Sleep -Milliseconds 1200
            $dumpWarm = Invoke-Adb @('shell', ("uiautomator dump " + (Quote-RemoteShellPath '/sdcard/xd-w3-share.xml'))) -TimeoutMs 15000
            if ($dumpWarm.Text -match 'dumped to') {
                $xmlWarm = Invoke-Adb @('shell', ("cat " + (Quote-RemoteShellPath '/sdcard/xd-w3-share.xml'))) -TimeoutMs 15000
                [System.IO.File]::WriteAllText((Join-Path $OutDir 'share-warm-dump.xml'), $xmlWarm.Text, (New-Object System.Text.UTF8Encoding($false)))
                $dumpWarmOk = Test-SharePrefillDump -DumpXml $xmlWarm.Text -UrlFragment $shareFrag2
            } else { $dumpWarmOk = $false }
            $script:Resource['shareWarmDumpPrefill'] = [bool]$dumpWarmOk
            Write-RunLog ("SHARE_WARM probePass={0} dumpPrefill={1}" -f $asWarm.Pass, $dumpWarmOk)

            # 不自动提交：tasks.json 不含 share.bin
            $tasksAfterShare = Invoke-Adb @('shell', ("run-as {0} cat {1}" -f $Package, (Quote-RemoteShellPath $TasksJsonRelFile)))
            $tasksAfterShareText = if ($tasksAfterShare.ExitCode -eq 0) { $tasksAfterShare.Text } else { '' }
            $notSubmitted = ($tasksAfterShare.ExitCode -eq 0) -and (-not $tasksAfterShareText.Contains('share.bin'))
            $script:W3.shareNotSubmitted = $(if ($notSubmitted) { 'PASS' } else { 'FAIL' })
            if (-not $notSubmitted) { $crit += 'share_auto_submitted' }
            Write-RunLog ("SHARE_NOT_SUBMITTED pass={0}" -f $notSubmitted)
        } else {
            Write-RunLog 'SHARE skipped by -SkipShare'
        }

        # ================= R2：settings defaultTargetRef + private remove / abort =================
        if (-not $SkipR2) {
            $r2Start = Invoke-Adb @('shell', 'am', 'start', '-W', '-n', ("{0}/{1}" -f $Package, $Activity), '--es', 'xdR2Probe', 'true', '--es', 'xdR2Url', ("'" + $r2Url + "'"), '--es', 'xdR2AbortUrl', ("'" + $r2AbortUrl + "'"))
            Write-RunLog ("r2 probe am start exit={0} out={1}" -f $r2Start.ExitCode, (($r2Start.Text -replace '\s+', ' ').Trim()))
            $r2Text = ''
            $r2Assess = $null
            $r2Deadline = (Get-Date).AddSeconds($R2PollTimeoutSec)
            while ((Get-Date) -lt $r2Deadline) {
                $sr = Invoke-Adb @('shell', ("run-as {0} cat {1}" -f $Package, (Quote-RemoteShellPath $R2ProbeRelFile)))
                if (($sr.ExitCode -eq 0) -and (-not [string]::IsNullOrWhiteSpace($sr.Text))) {
                    $r2Text = ($sr.Text -replace "`r", '')
                    if ($r2Text -match 'step=finish ') { break }
                }
                Start-Sleep -Milliseconds 750
            }
            if ($r2Text -ne '') {
                [System.IO.File]::WriteAllText((Join-Path $OutDir 'r2-probe.log'), $r2Text, (New-Object System.Text.UTF8Encoding($false)))
            }
            $r2Assess = Get-R2ProbeAssessment -Text $r2Text
            $script:W3.r2 = $(if ($r2Assess.Pass) { 'PASS' } else { 'FAIL' })
            if (-not $r2Assess.Pass) { $crit += @($r2Assess.Failures | ForEach-Object { [string]$_ }) }
            Write-RunLog ("R2_PROBE pass={0} failures={1}" -f $r2Assess.Pass, (@($r2Assess.Failures) -join ','))
        } else {
            Write-RunLog 'R2 skipped by -SkipR2'
        }

        # ---------- 收尾判定（汇总） ----------
        $script:W3.failures = @($crit)
        $script:W3.status = $(if ($crit.Count -eq 0) { 'PASS' } else { 'FAIL' })
        $script:HostopsCriteria = [ordered]@{
            status = $script:W3.status
            failures = @($crit)
            harness_terminal_phase = $term.Phase
            harness_terminal_detail = $term.Detail
            w3 = $script:W3
        }
        if ($crit.Count -gt 0) {
            Get-FailureExtras 'fail'
            throw ("criteria_failed: " + ($crit -join '; '))
        }
        $script:Result = 'PASS'
        $script:Reason = 'w3_criteria_passed'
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
        if ($script:W3.status -eq 'NOT_RUN') { $script:W3.status = $script:Result }
        if ($script:W3.failures.Count -eq 0 -and $script:Result -eq 'FAIL') { $script:W3.failures = @($script:Reason) }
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
            $fxPost = Get-FixtureInjectionCheck -Text $flTextPost -HeaderName $HeaderName -HeaderSha $script:W3HeaderSha -ExpectProxyNote 'proxy_absolute_form' -MinHeaderHits 1 -MinProxyHits 1
            $script:Resource['fixtureHeaderHitsPostStop'] = $fxPost.HeaderHits
            $script:Resource['fixtureProxyHitsPostStop'] = $fxPost.ProxyHits
        } catch {
            Write-RunLog ("fixture log post-stop read failed: " + $_.Exception.Message)
        }
    }
    try {
        $summary = [ordered]@{
            result      = $script:Result
            reason      = $script:Reason
            timestamp   = (Get-Date).ToString('o')
            serial      = $Serial
            port        = $Port
            package       = $Package
            headersRef    = $HeadersRef
            proxyRef      = $ProxyRef
            headerName    = $HeaderName
            headerSha256  = $script:W3HeaderSha
            sizeBytes     = $SizeBytes
            throttleBps   = $ThrottleBps
            chainTimeoutSec = $ChainTimeoutSec
            outDir      = $OutDir
            terminal    = $terminalSeen
            hostops_criteria = $script:HostopsCriteria
            w3          = $script:W3
            saf         = $script:Saf
            completion_notification = $script:CompletionNotification
            cleanupIssues = @($script:Resource['cleanupIssues'])
            resources   = $script:Resource
        }
        [System.IO.File]::WriteAllText($ResultPath, ($summary | ConvertTo-Json -Depth 8), (New-Object System.Text.UTF8Encoding($false)))
    } catch {
        Write-Host ("result.json write failed: " + $_.Exception.Message)
    }
    Write-Host ("VERDICT result={0} exit={1} reason={2}" -f $script:Result, $script:ExitCode, $script:Reason)
}
exit $script:ExitCode
