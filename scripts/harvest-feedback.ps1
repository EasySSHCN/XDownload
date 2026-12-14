# harvest-feedback.ps1 —— XDownload 官网反馈采集入库(需求池)
# 每日 09:05 / 21:05 由 DSH 定时任务调用(由主会话创建,本脚本不建定时任务)。
#
# 数据链路(2026-12-10 只读探测确认):
#   客户端: cmd/XDownload/fbenvelope.go 加密信封(A256GCM-HS256)
#           POST https://xdownload.cn/api/feedback/submit.php
#   服务端: /www/wwwroot/xdownload.cn/API/feedback/submit.php 解密入库
#           → 反馈库 /www/wwwroot/xdownload-data/feedback-db.json(服务端 common.php
#             FB_DATA_DIR='/www/wwwroot/xdownload-data',webroot 之外,部署不覆盖)
#
# 功能:SSH 只读拉取反馈库 → 垃圾启发式过滤(与 EasySSH/EasyRDP 同款) →
#       新反馈写 reqpool\pending-items\<poolId>.json 经 pool-add.ps1 登记入池(status=记录) →
#       追加待审队列 reqpool\review-queue.json(元素 fbId/poolId/type/content/date) →
#       已处理 fbId 记入 reqpool\harvest-processed.json(防 spam 复审移除后重复采集)。
# 注意:harvest 阶段对服务器只读(不回写官网);reply/public 由 apply-review.ps1 按复审结论写。
# 原子写:本地 JSON 落盘一律 tmp+rename(Write-JsonAtomic);拉取用 scp(二进制精确,无控制台编码损耗)。
# 机密:池文件/队列/processed 含用户反馈内容,禁止外泄/提交(.gitignore 已排除 reqpool\)。
#
# BOM 兼容:本文件保存为 UTF-8 with BOM,Windows PowerShell 5.1 与 pwsh 7 均可直接运行;
#   若编辑后出现中文乱码/解析错误,先转存为 UTF-8 with BOM 再跑。
param(
    [string]$Server = 'root@198.2.231.95',
    [int]$Port = 22,
    [string]$Key = 'P:\Program Files (x86)\EasySSH\keys\id_ed25519_easyssh',
    [string]$PoolPath = '',
    [string]$QueuePath = '',
    [string]$ProcessedPath = '',
    [string]$LogPath = '',
    [string]$RemoteDb = '/www/wwwroot/xdownload-data/feedback-db.json',
    [switch]$DryRun,
    [string]$DryRunPath = ''
)
$ScriptRoot = if ($PSScriptRoot) { $PSScriptRoot } else { Split-Path -Parent $MyInvocation.MyCommand.Path }
if (-not $PoolPath)     { $PoolPath = Join-Path $ScriptRoot '..\reqpool\requirements-pool.json' }
if (-not $QueuePath)    { $QueuePath = Join-Path $ScriptRoot '..\reqpool\review-queue.json' }
if (-not $ProcessedPath){ $ProcessedPath = Join-Path $ScriptRoot '..\reqpool\harvest-processed.json' }
if (-not $LogPath)      { $LogPath = Join-Path $ScriptRoot '..\reqpool\harvest.log' }
if (-not $DryRunPath)   { $DryRunPath = Join-Path $ScriptRoot '..\reqpool\harvest-dryrun.json' }
$ErrorActionPreference = 'Stop'
$LogTag = if ($DryRun) { 'harvest-dryrun' } else { 'harvest' }
function Log($msg) { Add-Content -Path $LogPath -Value ("- $(Get-Date -Format 'yyyy-MM-dd HH:mm:ss') [$LogTag] $msg") -Encoding UTF8 }

# ---- 原子写 JSON(同目录 tmp+rename) ----
function Write-JsonAtomic($obj, [string]$path, [int]$depth = 12) {
    $tmp = "$path.tmp.$PID"
    $json = ConvertTo-Json -InputObject $obj -Depth $depth
    [IO.File]::WriteAllText($tmp, $json, (New-Object System.Text.UTF8Encoding($false)))
    Move-Item -Force $tmp $path
}
# ---- JSON 读取与队列宽容解析({q:[...]} 包装或裸数组均兼容,历史文件两形态都能读) ----
function Read-JsonFile([string]$path) {
    if (Test-Path $path) { try { return Get-Content $path -Raw -Encoding UTF8 | ConvertFrom-Json } catch { return $null } }
    return $null
}
function Get-QueueArray($q) {
    if ($null -eq $q) { return @() }
    if ($q.PSObject.Properties['q']) { return @($q.q) }
    return @($q)
}

# ---- 0. 内容质量审核(垃圾/测试内容不入池;启发式与 EasySSH/EasyRDP 保持同款) ----
# 1) 非空白字符<6  2) 单字符连跑≥10  3) 任意6字符片段重复≥3次(复读灌水)
# 4) 平台过滤占位标记  5) 去空白后唯一字符占比<0.2(低信息熵)
function Test-Junk([string]$c) {
    if (-not $c) { return $true }
    $t = ($c -replace '\s+', '')
    if ($t.Length -lt 6) { return $true }
    $run = 1
    for ($i = 1; $i -lt $t.Length; $i++) {
        if ($t[$i] -eq $t[$i-1]) { $run++; if ($run -ge 10) { return $true } } else { $run = 1 }
    }
    if ($t -match '可能含有违规信息') { return $true }
    $grams = @{}
    for ($i = 0; $i + 6 -le $t.Length; $i++) {
        $g = $t.Substring($i, 6)
        $grams[$g] = [int]$grams[$g] + 1
        if ($grams[$g] -ge 3) { return $true }
    }
    $uniq = ($t.ToCharArray() | Select-Object -Unique).Count
    if ($t.Length -ge 20 -and ($uniq / $t.Length) -lt 0.2) { return $true }
    return $false
}

# ---- SSH 只读拉取(scp 二进制精确;失败重试 1 次,仍失败即退出) ----
function Pull-RemoteFile([string]$remote, [string]$local) {
    for ($attempt = 1; $attempt -le 2; $attempt++) {
        & scp -q -i $Key -P $Port -o BatchMode=yes -o ConnectTimeout=20 -o StrictHostKeyChecking=accept-new "${Server}:${remote}" $local 2>$null
        if ($LASTEXITCODE -eq 0 -and (Test-Path $local) -and (Get-Item $local).Length -gt 0) { return $true }
        if ($attempt -lt 2) { Start-Sleep -Seconds 2 }
    }
    return $false
}

try {
    # ---- 1. 拉取反馈库 ----
    $tmpFile = Join-Path $env:TEMP ("xd-fb-db-{0}.json" -f (Get-Date -Format 'yyyyMMddHHmmss'))
    if (-not (Pull-RemoteFile $RemoteDb $tmpFile)) {
        Log '采集失败:远端反馈库拉取失败(SSH 重试 1 次后仍失败)'; Remove-Item $tmpFile -Force -ErrorAction SilentlyContinue; exit 1
    }
    $fb = $null
    try { $fb = Get-Content $tmpFile -Raw -Encoding UTF8 | ConvertFrom-Json } catch {}
    if ($null -eq $fb -or -not $fb.PSObject.Properties['items']) {
        Log '采集失败:远端反馈库 JSON 解析失败(格式异常)'; Remove-Item $tmpFile -Force -ErrorAction SilentlyContinue; exit 1
    }
    $items = @($fb.items)

    if ($DryRun) {
        # ---- DRY-RUN:原始库落盘 harvest-dryrun.json,只验证解析+过滤,不写池/队列/processed ----
        Move-Item -Force $tmpFile $DryRunPath
        $pool = Read-JsonFile $PoolPath
        $known = @{}
        if ($pool) { foreach ($p in @($pool.items)) { $known[[string]$p.sourceRef] = $true } }
        $proc = Read-JsonFile $ProcessedPath
        if ($proc -and $proc.PSObject.Properties['items']) { foreach ($p in @($proc.items)) { $known[[string]$p.fbId] = $true } }
        $new = 0; $junked = 0; $samples = @()
        foreach ($it in $items) {
            $fid = [string]$it.id
            if (-not $fid -or $known.ContainsKey($fid)) { continue }
            $content = ([string]$it.content).Trim()
            $junk = Test-Junk $content
            if ($junk) { $junked++ } else { $new++ }
            if ($samples.Count -lt 5) {
                $prev = ($content -replace '\s+', ' ')
                if ($prev.Length -gt 60) { $prev = $prev.Substring(0, 60) + '…' }
                $ct = [string]$it.contact
                $masked = if ($ct) { "***masked(len=$($ct.Length))***" } else { '' }
                $samples += [ordered]@{ fbId = $fid; type = [string]$it.type; date = [string]$it.date
                    appVersion = [string]$it.appVersion; contact = $masked; junk = $junk; contentPreview = $prev }
            }
        }
        $report = [ordered]@{ mode = 'dry-run'; remote = $RemoteDb; pulled = $items.Count; newWouldAdd = $new
            junkWouldSkip = $junked; alreadyKnown = ($items.Count - $new - $junked); samples = $samples }
        Write-Host (ConvertTo-Json -InputObject $report -Depth 6)
        Log "dry-run 完成:拉取 $($items.Count) 条,新反馈(拟入池) $new 条,垃圾(拟拦截) $junked 条,已知 $($items.Count - $new - $junked) 条"
        exit 0
    }

    # ---- 2. 读池/队列/processed,找新反馈 ----
    $pool = Read-JsonFile $PoolPath
    if ($null -eq $pool) { Log "采集失败:需求池读取失败 $PoolPath"; exit 1 }
    $known = @{}
    foreach ($p in @($pool.items)) { $known[[string]$p.sourceRef] = $true }
    $procObj = Read-JsonFile $ProcessedPath
    $processedItems = @()
    if ($procObj -and $procObj.PSObject.Properties['items']) { $processedItems = @($procObj.items) }
    foreach ($p in $processedItems) { $known[[string]$p.fbId] = $true }
    $queue = Get-QueueArray (Read-JsonFile $QueuePath)
    $inQueue = @{}; foreach ($qit in $queue) { $inQueue[[string]$qit.fbId] = $true }
    $poolItems = @($pool.items)

    $pendingDir = Join-Path $ScriptRoot '..\reqpool\pending-items'
    New-Item -ItemType Directory -Force $pendingDir | Out-Null
    # pool-add.ps1 内部用 exit 语句,必须以子进程方式调用(否则 exit 会连带终止本脚本)
    $hostExe = "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe"
    if (-not (Test-Path $hostExe)) { $hostExe = 'pwsh' }
    $poolAdd = Join-Path $ScriptRoot 'pool-add.ps1'

    $added = 0; $junked = 0
    foreach ($it in $items) {
        $fid = [string]$it.id
        if (-not $fid -or $known.ContainsKey($fid)) { continue }
        $content = ([string]$it.content).Trim()
        if (Test-Junk $content) {
            $processedItems += [ordered]@{ fbId = $fid; date = [string]$it.date; verdict = 'junk'
                note = '垃圾启发式过滤命中,不入池不回复'; processedAt = (Get-Date -Format 'yyyy-MM-ddTHH:mm:ss') }
            $junked++
            Log "垃圾过滤: $fid(长度不足/低熵/复读类),不入池不回复"
            continue
        }
        # ---- 登记入池(status=记录,待 AI 复审) ----
        $today = Get-Date -Format 'yyyyMMdd'
        $seq = 1 + @($poolItems | Where-Object { $_.id -like "R-$today-*" }).Count
        do { $poolId = 'R-{0}-{1:D3}' -f $today, $seq; $seq++ } while ($poolItems | Where-Object { $_.id -eq $poolId })
        $createdAt = (Get-Date -Format 'yyyy-MM-ddTHH:mm:ss')
        $fbType = [string]$it.type
        if ($fbType -notin @('功能建议','问题反馈','其他')) { $fbType = '其他' }
        $title = "官网反馈[$fbType] " + (($content -replace '\s+', ' '))
        if ($title.Length -gt 60) { $title = $title.Substring(0, 60) + '…' }
        $siJson = if ($null -ne $it.PSObject.Properties['systemInfo'] -and $null -ne $it.systemInfo) {
            (ConvertTo-Json -InputObject $it.systemInfo -Compress -Depth 3) } else { '-' }
        $item = [ordered]@{
            id = $poolId
            type = $fbType
            title = $title
            source = '官网反馈'
            sourceRef = $fid
            detail = "【用户反馈】$content`n【环境】版本=$([string]$it.appVersion) 联系方式=$([string]$it.contact) 提交时间=$([string]$it.date)`n【系统信息】$siJson`n【来源】xdownload.cn 软件端反馈(/api/feedback/submit.php),垃圾启发式过滤通过;待 AI 复审"
            createdAt = $createdAt
            status = '记录'
            statusHistory = @(@{ status = '记录'; at = $createdAt; note = "官网反馈采集入库(feedback-db $fid,提交于 $([string]$it.date));待 AI 复审" })
        }
        $itemFile = Join-Path $pendingDir "$poolId.json"
        Write-JsonAtomic $item $itemFile 8
        & $hostExe -NoProfile -ExecutionPolicy Bypass -File $poolAdd -ItemFile $itemFile *> $null
        if ($LASTEXITCODE -ne 0) {
            Log "登记失败: $poolId(反馈 $fid),pool-add 校验未过,跳过(文件保留待人工排查)"
            continue
        }
        $poolItems = @($poolItems) + $item
        $known[$fid] = $true
        $processedItems += [ordered]@{ fbId = $fid; date = [string]$it.date; verdict = 'pooled'; poolId = $poolId
            note = '已登记入池,待 AI 复审'; processedAt = $createdAt }
        if (-not $inQueue.ContainsKey($fid)) {
            $queue = @($queue) + @([ordered]@{ fbId = $fid; poolId = $poolId; type = $fbType; content = $content
                date = [string]$it.date; queuedAt = $createdAt })
            $inQueue[$fid] = $true
        }
        $added++
        Log "入池: $poolId ← 反馈 $fid「$(($title -replace '^官网反馈\[[^\]]*\] ','').Substring(0, [Math]::Min(30, ($title -replace '^官网反馈\[[^\]]*\] ','').Length)))」"
    }

    # ---- 3. 写队列与 processed(原子写) ----
    Write-JsonAtomic @{ q = $queue } $QueuePath 6
    Write-JsonAtomic @{ items = $processedItems } $ProcessedPath 8
    if ($added -gt 0) {
        Log "采集完成:新增入池 $added 条,垃圾拦截 $junked 条,待审队列 $($queue.Count) 条(池共 $($poolItems.Count) 条)"
    } elseif ($junked -gt 0) {
        Log "采集完成:无新增真实反馈,垃圾拦截 $junked 条,待审队列 $($queue.Count) 条"
    } else {
        Log "采集完成:无新增反馈(远端共 $($items.Count) 条)"
    }
    Write-Host "✅ 采集完成:新增 $added 条,垃圾拦截 $junked 条,待审队列 $($queue.Count) 条"
    exit 0
} catch {
    Log "采集异常: $($_.Exception.Message)"
    Write-Host "✗ 采集异常: $($_.Exception.Message)" -ForegroundColor Red
    exit 1
}
