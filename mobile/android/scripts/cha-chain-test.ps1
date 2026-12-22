#requires -Version 5.1
<#
.SYNOPSIS
  CH-A 窗口脚本：XDownload 手机端 P1 首条真链路自动验证（debug 包 cn.xdownload.mobile.dev）。

.DESCRIPTION
  流程：主机侧校验（APK SHA/包名、参数）→ 设备在线/解锁/前台预检 → 启动 fixture-server →
  adb reverse（仅本脚本端口）→ 安装 dev APK → 等待包可见 → pm grant → pm clear → am start 带 --es xdP1Url 触发
  P1ChainHarness → 通知权限弹窗处理（最多轮询 10s；仅当 dump 根包与前台焦点均为 com.android.permissioncontroller、
  文案为通知权限且存在可点击的精确「允许」按钮时点击，最多 2 次；否则只记录 PERMISSION_DIALOG=... 不点击）→
  轮询 files/p1-chain.log 直到 PASS/FAIL 或超时 → 校验日志序列、下载文件
  SHA-256（与 fixture 同参数预期内容比对）、完成通知 → 截图/取证 → 无论成败固定收尾：
  停本脚本 fixture 进程、reverse --remove tcp:<P>、force-stop、回桌面、pm clear、
  adb uninstall cn.xdownload.mobile.dev。全程不触碰真实包 cn.xdownload.mobile。

  证据目录默认 mobile/docs/p1/evidence/cha-chain-<yyyyMMdd-HHmmss>/，可用 -OutDir 指定。
  -WhatIf：只做主机侧校验并打印计划执行的设备/服务操作，不启动服务、不执行任何设备命令。
  -HostPreflightOnly：主机侧预检子集（APK/参数校验 + 启动 fixture-server + HTTP /healthz +
  预期内容哈希 + 运行中只读共享方式读取 fixture.log），之后停掉 fixture-server；不调用 adb/不碰设备。
  -SelfTest：主机侧解析单测（通知权限弹窗 XML 解析/根包校验/允许按钮 bounds 与中心点/异常不点击），
  默认样例为窗口 4 证据 dump-layout-fail.xml（可用 -SelfTestXml 指定）；不调用 adb/不碰设备/不启动服务。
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
    [string]$ExpectedSha256 = '',
    [int]$TimeoutSec = 90,
    [string]$Adb = 'adb',
    [string]$Node = 'node',
    [switch]$WhatIf,
    [switch]$HostPreflightOnly,
    [switch]$SelfTest,
    [string]$SelfTestXml = ''
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 2.0
$script:PlanOnly = [bool]$WhatIf

# 固定测试专用包；真实包 cn.xdownload.mobile 在本脚本中绝不出现于任何命令。
$Package = 'cn.xdownload.mobile.dev'
$Activity = 'cn.xdownload.mobile.MainActivity'
$ChainLogRel = 'files/p1-chain.log'
$Seed = 7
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

if ([string]::IsNullOrWhiteSpace($OutDir)) {
    if ($SelfTest) {
        # 解析单测为纯主机动作，不污染证据目录。
        $OutDir = Join-Path ([System.IO.Path]::GetTempPath()) 'xd-cha-selftest'
    } else {
        $OutDir = Join-Path (Join-Path (Join-Path $MobileDir 'docs') 'p1\evidence') ('cha-chain-' + (Get-Date -Format 'yyyyMMdd-HHmmss'))
    }
}
$OutDir = [System.IO.Path]::GetFullPath($OutDir)
if (-not (Test-Path -LiteralPath $OutDir)) { New-Item -ItemType Directory -Path $OutDir -Force | Out-Null }

if ([string]::IsNullOrWhiteSpace($Apk)) {
    $Apk = Join-Path (Join-Path (Join-Path $AndroidDir 'build') 'apk') 'XDownload-Mobile-P1-W10-debug.apk'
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
$script:FixtureLogNeedPostStopRead = $false
$script:Resource = [ordered]@{}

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

function Invoke-Adb {
    param([string[]]$AdbArgs)
    $lines = @()
    $lines += (& $script:Adb -s $Serial @AdbArgs 2>&1 | ForEach-Object { "$_" })
    $code = $LASTEXITCODE
    return [pscustomobject]@{ Lines = @($lines); Text = ($lines -join "`n"); ExitCode = $code }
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
        $r = Invoke-Adb @('shell', 'pm', 'path', $Package)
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
    $cmdLine = '"' + $script:Adb + '" -s ' + $Serial + ' exec-out screencap -p > "' + $Path + '"'
    & cmd.exe /c $cmdLine | Out-Null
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
    $dl = Invoke-Adb @('shell', 'uiautomator', 'dump', $PermDumpRemote)
    $ok = ($dl.ExitCode -eq 0 -and $dl.Text -match 'dumped to')
    if (-not $ok) { return [pscustomobject]@{ Ok = $false; Xml = ''; Detail = (Get-OutputSummary -Text $dl.Text -MaxLength 160) } }
    $xml = Invoke-Adb @('shell', 'cat', $PermDumpRemote)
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
    try {
        $dl = Invoke-Adb @('shell', 'uiautomator', 'dump', '/sdcard/xd-p1-ui.xml')
        Write-RunLog ("dumpLayout tag={0} exit={1} text={2}" -f $Tag, $dl.ExitCode, ($dl.Text -replace '\s+', ' '))
        if ($dl.Text -match 'dumped to') {
            $xml = Invoke-Adb @('shell', 'cat', '/sdcard/xd-p1-ui.xml')
            [System.IO.File]::WriteAllText((Join-Path $OutDir "dump-layout-$Tag.xml"), $xml.Text, (New-Object System.Text.UTF8Encoding($false)))
        }
    } catch {
        Write-RunLog ("dumpLayout threw: {0}" -f $_.Exception.Message)
    }
    try {
        $lc = Invoke-Adb @('logcat', '-d', '-t', '600')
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
    $text = ($lines -join "`r`n") + "`r`n"
    Add-Content -LiteralPath $CleanupLog -Value $text -Encoding UTF8
    Write-RunLog ("cleanup:`n" + $text)
    $bad = @($lines | Where-Object { $_ -match '_error|skip|still_listed=True|package_present_after_uninstall=True|-> exit=[1-9]' })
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

    $expectedUrl = ("http://127.0.0.1:{0}/files/p1-chain.bin?size={1}&seed={2}" -f $Port, $SizeBytes, $Seed)
    $deviceUrl = ("http://127.0.0.1:{0}/files/p1-chain.bin?size={1}&seed={2}&throttleBps={3}" -f $Port, $SizeBytes, $Seed, $ThrottleBps)
    $expectedDuration = [double]$SizeBytes / [double]$ThrottleBps
    Write-RunLog ("plan deviceUrl={0} expectedDuration={1:N1}s expectedUrl={2}" -f $deviceUrl, $expectedDuration, $expectedUrl)

    if ($script:PlanOnly) {
        Write-RunLog "[WhatIf] host-side validation passed; no device or fixture-server action executed"
        Write-RunLog ("[WhatIf] node {0} --host 127.0.0.1 --port {1} --root {2} --log-file {3}" -f $ServerScript, $Port, $FixtureRoot, $FixtureLog)
        Write-RunLog ("[WhatIf] adb -s {0} reverse tcp:{1} tcp:{1}" -f $Serial, $Port)
        Write-RunLog ("[WhatIf] adb -s {0} install -r {1}" -f $Serial, $Apk)
        Write-RunLog ("[WhatIf] adb -s {0} shell pm path {1} every 500ms up to 15000ms (PACKAGE_VISIBLE)" -f $Serial, $Package)
        Write-RunLog ("[WhatIf] adb -s {0} shell pm grant {1} android.permission.POST_NOTIFICATIONS (retry 3x500ms if not ready)" -f $Serial, $Package)
        Write-RunLog ("[WhatIf] adb -s {0} shell am force-stop {1}; pm clear {1}" -f $Serial, $Package)
        Write-RunLog ("[WhatIf] adb -s {0} shell am start -W -n {1}/{2} --es xdP1Url '<deviceUrl>' (retry once on Error/Exception)" -f $Serial, $Package, $Activity)
        Write-RunLog ("[WhatIf] permission dialog: poll up to 10000ms: adb -s {0} shell uiautomator dump /sdcard/xd-perm.xml + cat; require root package and dumpsys window/activity focus == com.android.permissioncontroller, notification text, exact clickable '允许' node; tap its bounds center (max 2 attempts); save perm-dialog-before/after.xml + perm-foreground-before/after.txt; otherwise record PERMISSION_DIALOG=not_found/<skip> and click nothing" -f $Serial)
        Write-RunLog ("[WhatIf] poll {0} via run-as; hash files/downloads/*; dumpsys notification; screencap" -f $ChainLogRel)
        Write-RunLog ("[WhatIf] cleanup: stop fixture pid; adb reverse --remove tcp:{0}; am force-stop; KEYCODE_HOME; pm clear; adb uninstall {1}" -f $Port, $Package)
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
        $state = Invoke-Adb @('get-state')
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

        $script:Stage = 'run'

        # ---------- fixture-server ----------
        Start-FixtureServerAndWaitHealthy

        # 预期内容哈希：同 size+seed 不限速取一次（与设备 URL 相同的合成内容，仅省略限速参数）。
        $expectedFile = Join-Path $OutDir 'expected.bin'
        Invoke-WebRequest -UseBasicParsing -Uri $expectedUrl -OutFile $expectedFile -TimeoutSec 60
        $expectedItem = Get-Item -LiteralPath $expectedFile
        if ($expectedItem.Length -ne $SizeBytes) { throw ("expected_size_mismatch: {0} != {1}" -f $expectedItem.Length, $SizeBytes) }
        $expectedSha = (Get-FileHash -LiteralPath $expectedFile -Algorithm SHA256).Hash.ToUpperInvariant()
        [System.IO.File]::WriteAllText((Join-Path $OutDir 'expected.sha256'), ("{0}  size={1}  seed={2}  url={3}`r`n" -f $expectedSha, $SizeBytes, $Seed, $expectedUrl), (New-Object System.Text.UTF8Encoding($false)))
        Remove-Item -LiteralPath $expectedFile -Force
        Write-RunLog ("expected content size={0} sha256={1}" -f $SizeBytes, $expectedSha)
        $script:Resource['expectedSha256'] = $expectedSha

        # ---------- adb reverse（仅本脚本端口） ----------
        $rev = Invoke-Adb @('reverse', ("tcp:{0}" -f $Port), ("tcp:{0}" -f $Port))
        Write-RunLog ("reverse add exit={0} out={1}" -f $rev.ExitCode, ($rev.Text -replace '\s+', ' '))
        if ($rev.ExitCode -ne 0) { throw ("reverse_add_failed: " + ($rev.Text -replace '\s+', ' ')) }
        $script:ReverseAdded = $true
        $revList = Invoke-Adb @('reverse', '--list')
        if ($revList.Text -notmatch ("tcp:" + $Port + '\s+tcp:' + $Port)) { throw 'reverse_not_listed' }

        # ---------- 安装 / 权限 / 清数据 / 启动 ----------
        $install = Invoke-Adb @('install', '-r', $Apk)
        Write-RunLog ("install exit={0} out={1}" -f $install.ExitCode, ($install.Text -replace '\s+', ' '))
        [System.IO.File]::WriteAllText((Join-Path $OutDir 'install.txt'), $install.Text, (New-Object System.Text.UTF8Encoding($false)))
        $installOk = ($install.ExitCode -eq 0 -and $install.Text -match '(?m)^\s*Success\s*$')
        if (-not $installOk) { throw ("install_failed: " + ($install.Text -replace '\s+', ' ')) }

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
        $notifGranted = ($pkgDump.Text -match 'android\.permission\.POST_NOTIFICATIONS: granted=true')
        $notifExpected = ($sdk -lt 33) -or $notifGranted
        Write-RunLog ("notification expected={0} (sdk={1} granted={2})" -f $notifExpected, $sdk, $notifGranted)
        $script:Resource['notificationExpected'] = $notifExpected

        $fs = Invoke-Adb @('shell', 'am', 'force-stop', $Package)
        Write-RunLog ("force-stop exit={0} out={1}" -f $fs.ExitCode, ($fs.Text -replace '\s+', ' '))
        $clr = Invoke-Adb @('shell', 'pm', 'clear', $Package)
        Write-RunLog ("pm clear exit={0} out={1}" -f $clr.ExitCode, ($clr.Text -replace '\s+', ' '))
        $clearOk = ($clr.ExitCode -eq 0 -and $clr.Text -match '(?m)^\s*Success\s*$')
        if (-not $clearOk) { throw ("pm_clear_failed: " + ($clr.Text -replace '\s+', ' ')) }

        # 启动前沿用最新可见性结果；am start 因刚安装尚未就绪报错时短重试一次并记录。
        if (-not $pmPath.Visible) { throw 'package_not_present_after_install' }
        $startArgs = @('shell', 'am', 'start', '-W', '-n', ("{0}/{1}" -f $Package, $Activity), '--es', 'xdP1Url', ("'" + $deviceUrl + "'"))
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
        try {
            $perm = Invoke-PermissionDialogStep -TimeoutMs 10000 -PollMs 500 -MaxAttempts 2
            $script:Resource['permissionDialog'] = $perm.Outcome
            $script:Resource['permissionDialogAttempts'] = $perm.Attempts
        } catch {
            Write-RunLog ("PERMISSION_DIALOG=error detail={0}" -f ($_.Exception.Message -replace '\s+', ' '))
            $script:Resource['permissionDialog'] = 'error'
            $script:Resource['permissionDialogAttempts'] = 0
        }

        # ---------- 轮询 p1-chain.log ----------
        $logText = ''
        $deadline = (Get-Date).AddSeconds($TimeoutSec)
        $shotRunning = $false
        $logEverRead = $false
        while ((Get-Date) -lt $deadline) {
            $r = Invoke-Adb @('shell', 'run-as', $Package, 'cat', $ChainLogRel)
            if ($r.ExitCode -eq 0 -and -not [string]::IsNullOrWhiteSpace($r.Text)) {
                $logText = ($r.Text -replace "`r", '')
                $logEverRead = $true
                if ((-not $shotRunning) -and ($logText -match '(?m)^\d+ downloading ')) {
                    Save-Screenshot (Join-Path $OutDir 'screenshot-01-running.png') | Out-Null
                    $shotRunning = $true
                }
                if ($logText -match '(?m)^\d+ (PASS|FAIL) ') { break }
            }
            Start-Sleep -Milliseconds 1000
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

        # ---------- 设备侧文件定位与 SHA-256 ----------
        $find = Invoke-Adb @('shell', 'run-as', $Package, 'find', 'files', '-type', 'f')
        $lsDl = Invoke-Adb @('shell', 'run-as', $Package, 'ls', '-l', 'files/downloads')
        [System.IO.File]::WriteAllText((Join-Path $OutDir 'device-files.txt'), ($find.Text + "`r`n--- ls -l files/downloads ---`r`n" + $lsDl.Text), (New-Object System.Text.UTF8Encoding($false)))
        $cands = @($find.Text -split "`n" | ForEach-Object { $_.Trim() } | Where-Object { $_ -match '^files/downloads/.+' })
        $deviceSha = ''
        $deviceFile = ''
        $shaLines = @()
        foreach ($c in $cands) {
            $sh = Invoke-Adb @('shell', 'run-as', $Package, 'sha256sum', $c)
            $outLine = $sh.Text.Trim()
            $shaLines += ("{0}  (exit={1})" -f $outLine, $sh.ExitCode)
            if ($outLine -match '^([0-9A-Fa-f]{64})\s+') {
                $h = $Matches[1].ToUpperInvariant()
                if ($h -eq $expectedSha -and $deviceFile -eq '') { $deviceSha = $h; $deviceFile = $c }
            }
        }
        [System.IO.File]::WriteAllText((Join-Path $OutDir 'sha256-device.txt'), ($shaLines -join "`r`n") + "`r`n", (New-Object System.Text.UTF8Encoding($false)))
        Write-RunLog ("device file candidates={0} matched={1} file={2} sha256={3}" -f $cands.Count, ($deviceSha -ne ''), $deviceFile, $deviceSha)
        $script:Resource['deviceSha256'] = $deviceSha
        $script:Resource['deviceFile'] = $deviceFile
        if ($deviceSha -eq '') { $crit += 'device_file_sha256_not_matched' } elseif ($deviceSha -ne $expectedSha) { $crit += 'device_sha_ne_expected' }

        # ---------- 通知检查 ----------
        $notifText = Get-NotificationDump
        $nameMatch = ''
        if ($null -ne $add -and $add.Detail -match 'name=([^,]+)') { $nameMatch = $Matches[1] }
        $notifFound = Test-TaskNotificationPresent -DumpText $notifText -PackageName $Package -TaskName $nameMatch
        Write-RunLog ("notification found={0} expected={1} taskName={2}" -f $notifFound, $notifExpected, $nameMatch)
        $script:Resource['notificationFound'] = $notifFound
        if ($notifExpected -and (-not $notifFound)) { $crit += 'completion_notification_not_found' }
        if (-not $notifExpected) { Write-RunLog 'WARN notification permission not granted on API33+; notification check recorded as warning only' }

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

        if ($crit.Count -gt 0) {
            Get-FailureExtras 'fail'
            throw ("criteria_failed: " + ($crit -join '; '))
        }
        $script:Result = 'PASS'
        $script:Reason = 'all_criteria_passed'
        $script:ExitCode = 0
        $terminalSeen = $true
    }
} catch {
    $msg = $_.Exception.Message
    if ($script:Result -ne 'WHATIF') {
        if ($script:Stage -eq 'run') {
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
        $summary = [ordered]@{
            result      = $script:Result
            reason      = $script:Reason
            timestamp   = (Get-Date).ToString('o')
            serial      = $Serial
            port        = $Port
            package     = $Package
            sizeBytes   = $SizeBytes
            throttleBps = $ThrottleBps
            timeoutSec  = $TimeoutSec
            outDir      = $OutDir
            terminal    = $terminalSeen
            resources   = $script:Resource
        }
        [System.IO.File]::WriteAllText($ResultPath, ($summary | ConvertTo-Json -Depth 6), (New-Object System.Text.UTF8Encoding($false)))
    } catch {
        Write-Host ("result.json write failed: " + $_.Exception.Message)
    }
    Write-Host ("VERDICT result={0} exit={1} reason={2}" -f $script:Result, $script:ExitCode, $script:Reason)
}
exit $script:ExitCode
