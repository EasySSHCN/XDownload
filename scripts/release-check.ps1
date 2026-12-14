# release-check.ps1 —— XDownload 需求池每日巡检（移植 EasyRDP 口径）
# 规则: 池中 status ∈ {记录, 待开发} 且无 releaseVersion 的条目 ≥ 3
#   → 计算下一版本（next-version.ps1）→ 写 release-request.json → 邮件通知（未配置则 outbox）
# 里程碑: 池累计需求满 10 条 → 下次发布 minor+1（由发布会话执行）
# 防过期护栏: 带 releaseVersion 的"记录/待开发"条目为脏数据，排除并告警。
param(
    [string]$PoolPath = (Join-Path $PSScriptRoot '..\reqpool\requirements-pool.json'),
    [string]$FlagPath = (Join-Path $PSScriptRoot '..\reqpool\release-request.json'),
    [string]$LogPath  = (Join-Path $PSScriptRoot '..\reqpool\release-check.log'),
    [string]$Outbox   = (Join-Path $PSScriptRoot '..\reqpool\outbox')
)
$ErrorActionPreference = 'Stop'
function Log($msg) { Add-Content -Path $LogPath -Value ("- $(Get-Date -Format 'yyyy-MM-dd HH:mm:ss') $msg") -Encoding UTF8 }
try {
    if (-not (Test-Path $PoolPath)) { Log '需求池不存在，跳过巡检'; exit 0 }
    $pool = Get-Content $PoolPath -Raw -Encoding UTF8 | ConvertFrom-Json
    $stale = @($pool.items | Where-Object { $_.status -in @('记录','待开发') -and $_.PSObject.Properties['releaseVersion'] })
    foreach ($s in $stale) { Log "告警: 条目 $($s.id) 状态「$($s.status)」但已带 releaseVersion=$($s.releaseVersion)，疑脏数据已排除" }
    $pending = @($pool.items | Where-Object { $_.status -in @('记录','待开发') -and -not $_.PSObject.Properties['releaseVersion'] })
    Log "巡检: 待开发 $($pending.Count) 条($(if ($pending.Count) { ($pending | ForEach-Object { $_.id }) -join ', ' } else { '无' }))"

    if (Test-Path $FlagPath) {
        $flag = Get-Content $FlagPath -Raw -Encoding UTF8 | ConvertFrom-Json
        if ($flag.status -eq 'voided') {
            $archive = Join-Path (Split-Path $FlagPath) ("release-request-voided-{0}.json" -f (Get-Date -Format 'yyyyMMdd-HHmmss'))
            Move-Item $FlagPath $archive
            Log "历史请求已作废，归档"
        } else { Log '已有未处理发布请求，跳过'; exit 0 }
    }

    if ($pending.Count -ge 3) {
        # 里程碑: 累计满 10 条 → minor+1
        $minorSwitch = $pool.items.Count -ge 10 -and (($pool.items.Count % 10) -eq 0)
        $cur = '1.0.0'
        $conf = Join-Path $PSScriptRoot '..\desktop\src-tauri\tauri.conf.json'
        if (Test-Path $conf) {
            try { $cur = (([IO.File]::ReadAllText($conf, [Text.Encoding]::UTF8) | ConvertFrom-Json).version -replace '^v','') } catch {}
        }
        $next = & (Join-Path $PSScriptRoot 'next-version.ps1') -Current $cur $(if ($minorSwitch) { '-Minor' })
        $req = [ordered]@{
            status = 'pending'; createdAt = (Get-Date -Format 'yyyy-MM-ddTHH:mm:ss')
            currentVersion = $cur; nextVersion = $next
            pendingIds = ($pending | ForEach-Object { $_.id })
            milestone = [bool]$minorSwitch
        }
        $req | ConvertTo-Json -Depth 6 | Set-Content $FlagPath -Encoding UTF8
        Log "触发发布请求: $cur → $next（待开发 $($pending.Count) 条，里程碑=$minorSwitch）"
        # 邮件通知（未配置邮箱通道时写 outbox）
        New-Item -ItemType Directory -Force $Outbox | Out-Null
        "发布请求: XDownload $cur → $next（待开发 $($pending.Count) 条）" |
            Set-Content (Join-Path $Outbox ("release-request-{0}.txt" -f (Get-Date -Format 'yyyyMMdd-HHmmss'))) -Encoding UTF8
    } else {
        Log '待开发不足 3 条，不触发发布'
    }
} catch {
    Log "巡检异常: $($_.Exception.Message)"
    exit 1
}
