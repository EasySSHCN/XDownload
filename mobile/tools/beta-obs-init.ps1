<#
.SYNOPSIS
  Beta 观测启动：按 mobile/docs/p2/beta-obs-list-20261222.md O1-O7 生成分类归档目录骨架 + 每项记录模板。
  Host-only，无设备、无网络。默认根：mobile/docs/p2/beta-obs/。已有同名文件不覆盖（追加用 -Force）。

.PARAMETER Root
  归档根目录。默认 <repo>/mobile/docs/p2/beta-obs。

.PARAMETER Force
  覆盖已存在的记录模板文件。

.PARAMETER SelfTest
  在 %TEMP% 沙盘根目录演练：创建 → 断言 7 目录 + 7 模板 + 索引 → 清理，不留残留。exit 0=PASS。

.NOTES
  观测项来源：mobile/docs/p2/beta-obs-list-20261222.md（A-04 降级口径附属件）。
#>
param(
    [string]$Root = '',
    [switch]$Force,
    [switch]$SelfTest
)

$ErrorActionPreference = 'Stop'

$Items = @(
    @{ Id = 'O1'; Diff = 'dataSync 6h/24h 配额';              Api = 'API35';        Method = '用户长任务（>6h）下载场景收集 quota exceeded 反馈/日志'; Criteria = '无功能性中断即过；中断→P1 修复' },
    @{ Id = 'O2'; Diff = 'dataSync onTimeout 行为';            Api = 'API35';        Method = '长任务前台服务 onTimeout 触发时 UI 状态';               Criteria = '降级提示可见、无崩溃' },
    @{ Id = 'O3'; Diff = '开机自启后 FGS 限制';                Api = 'API33+';       Method = '重启后开机续传场景';                                     Criteria = '任务恢复或明确失败文案，无静默丢失' },
    @{ Id = 'O4'; Diff = 'POST_NOTIFICATIONS 运行时授权差异';  Api = 'API33+';       Method = '首启通知权限拒绝/授予两路径';                           Criteria = 'degraded 横幅与设置引导生效' },
    @{ Id = 'O5'; Diff = 'EMUI provider is_pending 静默丢弃';  Api = 'API31/EMUI';   Method = '下载队列 pending 入库路径（已实证）';                   Criteria = '队列不丢任务（壳侧补偿策略生效）' },
    @{ Id = 'O6'; Diff = 'SAF 持久授权撤销';                   Api = '全 API';       Method = '系统设置撤销授权后下载到该目录';                        Criteria = '-2 retryable 映射+重授权引导' },
    @{ Id = 'O7'; Diff = 'fixture 响应异常（A04-4 待修）';     Api = '与 API 无关';  Method = 'P1ChainHarness 修复后复测';                             Criteria = 'harness 全链 PASS' }
)

function New-ObsTemplate([hashtable]$item, [string]$dir, [bool]$overwrite) {
    $path = Join-Path $dir ("{0}-record.md" -f $item.Id)
    if ((Test-Path -LiteralPath $path) -and (-not $overwrite)) {
        return @{ Path = $path; Written = $false }
    }
    $body = @"
# Beta 观测记录 $($item.Id) — $($item.Diff)

- 来源清单：mobile/docs/p2/beta-obs-list-20261222.md
- 关联 API：$($item.Api)
- 观测方法：$($item.Method)
- 通过判据：$($item.Criteria)

## 记录（beta 期间逐条追加，按日期倒序）

| 日期 | 用户/环境（API 级、机型） | 现象/日志路径 | 判定（过/P1/复现中） | 处置 |
|---|---|---|---|---|

## 处置纪律
- 功能级问题 → 修复+回归后才能进 Release（LEAD 降级条件原文，不许带已知 API 缺陷跳过）。
- 证据（截图/logcat/hilog 路径）留在本目录，不放设备。
"@
    [System.IO.File]::WriteAllText($path, $body, (New-Object System.Text.UTF8Encoding($true)))
    return @{ Path = $path; Written = $true }
}

# O1-O7 HarmonyOS 侧映射（harm-eng2 2026-12-22 扩展；来源同清单，按平台差异项口径重排）
$HarmonyMap = @(
    @{ Id='O1'; H='Harmony 无 dataSync 6h/24h 配额；对应后台长时任务（backgroundTaskManager continuousTask）被系统挂起/资源回收的窗口行为'; Probe='连续 >6h 下载任务期间观察任务是否被挂起、通知条是否持续' },
    @{ Id='O2'; H='Harmony 无 dataSync onTimeout；对应 continuousTask 撤销/系统回收时 UI 降级提示'; Probe='长任务被系统回收时观察 UI 状态与通知文案' },
    @{ Id='O3'; H='Harmony 开机自启（应用侧无 boot receiver，需系统设置允许自启动）；续传依赖 RPC 连引擎恢复'; Probe='重启后观察开机续传是否恢复或给出明确失败文案' },
    @{ Id='O4'; H='Harmony 通知授权 notificationManager.requestEnableNotification 拒绝/授予两路径'; Probe='首启拒绝通知权限后观察 degraded 横幅与设置引导' },
    @{ Id='O5'; H='N/A（EMUI provider 为安卓侧差异，Harmony 无此 provider）'; Probe='记录 N/A，壳侧队列补偿不触发' },
    @{ Id='O6'; H='Harmony 用户目录/媒体库授权（photo picker / 安全组件）持久授权被系统撤销'; Probe='系统设置撤销授权后下载到该目录，观察 -2 retryable 映射与重授权引导' },
    @{ Id='O7'; H='与平台无关：P1ChainHarness fixture 修复后复测'; Probe='harness 全链 PASS' }
)

$HarmonyTemplateBody = @"
# HarmonyOS 侧观测差异项映射 + hilog 采集模板（harm-eng2 2026-12-22）

- 来源：mobile/docs/p2/beta-obs-list-20261222.md O1-O7（本文件为其 Harmony 侧映射，非替代）。
- CH-B 通道：hdc tconn <ip:port 实测为准>；红线下仅真机窗口采集，证据落本目录。

## hilog 采集模板（真机窗口内）
``````powershell
hdc list targets
hdc shell hilog -r                       # 清缓冲
hdc shell hilog --buffer-size 4M
# 复现场景后导出（-x 结束即退出）：
hdc shell hilog -x > harm-hilog-<日期>-<场景>.log
# 关键过滤（PC 侧）：
Select-String -Path harm-hilog-*.log -Pattern 'JSAPP|ArkWeb|backgroundtaskmanager|continuous|notification|NetStack|CdfsAccess' 
# 设备侧文件快照（下载目录/权限状态）：
hdc shell ls -l /data/storage/el2/base/
``````
- 采集纪律：每次关键步骤后截图（hdc shell snapshot_display -f /data/local/tmp/s.png → hdc file recv）并检查非纯色。

## O1-O7 → Harmony 侧映射
| # | Harmony 侧差异口径 | 观测探针 |
|---|---|---|
"@
foreach ($m in $HarmonyMap) { $HarmonyTemplateBody += "| $($m.Id) | $($m.H) | $($m.Probe) |`n" }

if ($SelfTest) {
    $tmp = Join-Path $env:TEMP ("xd-beta-obs-selftest-" + [guid]::NewGuid().ToString('N'))
    $fail = 0
    try {
        $r = & $PSCommandPath -Root $tmp
        if (-not $r.Ok) { $fail++; Write-Host ("[F] init failed: " + ($r.Errors -join '; ')) }
        if ($r.Dirs.Count -ne 7) { $fail++; Write-Host ("[F] expected 7 dirs, got " + $r.Dirs.Count) }
        $missing = $r.Templates | Where-Object { -not (Test-Path -LiteralPath $_) }
        if ($missing.Count -gt 0) { $fail++; Write-Host ("[F] missing templates: " + ($missing -join ', ')) }
        # 模板渲染断言：O5 模板含差异名与判据
        $o5 = Get-Content -LiteralPath (Join-Path (Join-Path $tmp 'O5') 'O5-record.md') -Raw -Encoding UTF8
        if (($o5 -notmatch 'is_pending') -or ($o5 -notmatch '壳侧补偿策略')) { $fail++; Write-Host '[F] O5 template render assertion failed' }
        # 幂等：重跑不覆盖
        $before = (Get-Item (Join-Path (Join-Path $tmp 'O1') 'O1-record.md')).LastWriteTimeUtc
        Start-Sleep -Milliseconds 20
        $r2 = & $PSCommandPath -Root $tmp
        if (-not $r2.Ok) { $fail++; Write-Host '[F] rerun failed' }
        $after = (Get-Item (Join-Path (Join-Path $tmp 'O1') 'O1-record.md')).LastWriteTimeUtc
        if ($after -ne $before) { $fail++; Write-Host '[F] rerun overwrote existing template' }
        if ($r2.TemplatesWritten.Count -ne 0) { $fail++; Write-Host ('[F] rerun wrote ' + $r2.TemplatesWritten.Count + ' files, expected 0') }
        # 首行索引存在
        if (-not (Test-Path -LiteralPath (Join-Path $tmp 'INDEX.md'))) { $fail++; Write-Host '[F] INDEX.md missing' }
        # harmony 段存在且含 hilog 模板与 O5 N/A 口径
        $harm = Get-Content -LiteralPath (Join-Path $tmp 'HARMONY.md') -Raw -Encoding UTF8
        if (($harm -notmatch 'hilog') -or ($harm -notmatch 'N/A') -or ($harm -notmatch 'backgroundtaskmanager')) { $fail++; Write-Host '[F] HARMONY.md harmony segment assertion failed' }
        # 幂等：harmony 模板重跑不覆盖
        $hbefore = (Get-Item (Join-Path $tmp 'HARMONY.md')).LastWriteTimeUtc
        Start-Sleep -Milliseconds 20
        $r3 = & $PSCommandPath -Root $tmp
        if ((Get-Item (Join-Path $tmp 'HARMONY.md')).LastWriteTimeUtc -ne $hbefore) { $fail++; Write-Host '[F] HARMONY.md rerun overwrote' }
    } finally {
        if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp -Recurse -Force }
    }
    Write-Host ("BETA-OBS-SELFTEST result=" + $(if ($fail -eq 0) { 'PASS' } else { 'FAIL' }) + " fail=$fail")
    if ($fail -ne 0) { exit 1 }
    exit 0
}

if (-not $Root) {
    $Root = Join-Path $PSScriptRoot '..\docs\p2\beta-obs'
}
$errors = New-Object System.Collections.Generic.List[string]
$dirs = New-Object System.Collections.Generic.List[string]
$templates = New-Object System.Collections.Generic.List[string]
$templatesWritten = New-Object System.Collections.Generic.List[string]

if (-not (Test-Path -LiteralPath $Root)) {
    try { New-Item -ItemType Directory -Path $Root -Force | Out-Null } catch { $errors.Add("mkdir_failed $Root") }
}

foreach ($item in $Items) {
    $dir = Join-Path $Root $item.Id
    if (-not (Test-Path -LiteralPath $dir)) {
        try { New-Item -ItemType Directory -Path $dir -Force | Out-Null } catch { $errors.Add("mkdir_failed $dir"); continue }
    }
    $dirs.Add($dir)
    $t = New-ObsTemplate $item $dir ([bool]$Force)
    $templates.Add($t.Path)
    if ($t.Written) { $templatesWritten.Add($t.Path) }
}

$indexPath = Join-Path $Root 'INDEX.md'
if ((-not (Test-Path -LiteralPath $indexPath)) -or $Force) {
    $idx = New-Object System.Collections.Generic.List[string]
    $idx.Add('# Beta 期 API 差异观测归档（O1-O7）')
    $idx.Add('')
    $idx.Add('- 来源：mobile/docs/p2/beta-obs-list-20261222.md（A-04 降级口径）')
    $idx.Add('- 用法：用户报障按观测项归类进 O*/；每项记录模板见 O*-record.md；功能级问题→修复+回归后才能进 Release。')
    $idx.Add('')
    foreach ($item in $Items) {
        $idx.Add("| $($item.Id) | $($item.Diff) | $($item.Api) | $($item.Criteria) | O$($item.Id.Substring(1))/$($item.Id)-record.md |")
    }
    [System.IO.File]::WriteAllText($indexPath, ($idx -join "`r`n") + "`r`n", (New-Object System.Text.UTF8Encoding($true)))
    $templatesWritten.Add($indexPath)
}

# harmony 段：O1-O7 → HarmonyOS 侧映射 + hilog 采集模板（幂等，已有不覆盖，追加用 -Force）
$harmonyPath = Join-Path $Root 'HARMONY.md'
if ((-not (Test-Path -LiteralPath $harmonyPath)) -or $Force) {
    [System.IO.File]::WriteAllText($harmonyPath, $HarmonyTemplateBody + "`r`n", (New-Object System.Text.UTF8Encoding($true)))
    $templatesWritten.Add($harmonyPath)
}

$result = [pscustomobject]@{
    Ok = ($errors.Count -eq 0)
    Errors = @($errors)
    Root = (Resolve-Path -LiteralPath $Root).Path
    Dirs = @($dirs)
    Templates = @($templates)
    TemplatesWritten = @($templatesWritten)
}
return $result
