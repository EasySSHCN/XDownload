# apply-review.ps1 —— 应用 AI(dsh 会话)复审结论到 XDownload 反馈链路
# 用法: powershell -ExecutionPolicy Bypass -File scripts\apply-review.ps1 -Verdicts <verdicts.json>
# verdicts.json: [ { "fbId": "...", "verdict": "real|spam|reject", "note": "判断理由(可选)", "content": "(仅 real 补录用,可选)", "type": "(仅 real 补录用,可选)" } ]
# 语义(对齐 EasySSH 版):
#   real  → 池条目保持/置「记录」(未入池且带 content 时补录);官网回复「已收录」并公开 TOP10
#   spam  → 池条目移除;官网下架(清回复、public=false、status=spam)
#   reject→ 池条目置「拒绝」(note 留痕);官网回复「暂不纳入开发计划」并下架(public=false)
# 完成后:从 review-queue.json 移除已判定条目;ensure 进 harvest-processed.json 防重复采集;
#         删除 verdicts 文件(仅在全部落库成功后);日志写 reqpool\harvest.log([apply-review] 前缀)。
# 服务端回写:ops JSON(本地生成,scp 上传 /tmp)+ PHP 脚本按 common.php 同款口径
#   (tmp+rename 原子写,保留原属主 www:www 与权限)写 /www/wwwroot/xdownload-data/feedback-db.json;
#   SSH 失败重试 1 次,仍失败则保留 verdicts 文件退出(结论不丢)。
# -DryRun:只解析 verdicts 并打印将执行的动作,不写任何本地/远端状态,不删 verdicts。
#
# BOM 兼容:本文件保存为 UTF-8 with BOM,Windows PowerShell 5.1 与 pwsh 7 均可直接运行。
param(
    [Parameter(Mandatory=$true)][string]$Verdicts,
    [string]$PoolPath = '',
    [string]$QueuePath = '',
    [string]$ProcessedPath = '',
    [string]$LogPath = '',
    [string]$Server = 'root@198.2.231.95',
    [int]$Port = 22,
    [string]$Key = 'P:\Program Files (x86)\EasySSH\keys\id_ed25519_easyssh',
    [string]$RemoteDb = '/www/wwwroot/xdownload-data/feedback-db.json',
    [switch]$DryRun
)
$ScriptRoot = if ($PSScriptRoot) { $PSScriptRoot } else { Split-Path -Parent $MyInvocation.MyCommand.Path }
if (-not $PoolPath)      { $PoolPath = Join-Path $ScriptRoot '..\reqpool\requirements-pool.json' }
if (-not $QueuePath)     { $QueuePath = Join-Path $ScriptRoot '..\reqpool\review-queue.json' }
if (-not $ProcessedPath) { $ProcessedPath = Join-Path $ScriptRoot '..\reqpool\harvest-processed.json' }
if (-not $LogPath)       { $LogPath = Join-Path $ScriptRoot '..\reqpool\harvest.log' }
$ErrorActionPreference = 'Stop'
function Log($m) { Add-Content -Path $LogPath -Value ("- $(Get-Date -Format 'yyyy-MM-dd HH:mm:ss') [apply-review] $m") -Encoding UTF8 }
$now = (Get-Date).ToString('yyyy-MM-ddTHH:mm:ss')

function Write-JsonAtomic($obj, [string]$path, [int]$depth = 12) {
    $tmp = "$path.tmp.$PID"
    $json = ConvertTo-Json -InputObject $obj -Depth $depth
    [IO.File]::WriteAllText($tmp, $json, (New-Object System.Text.UTF8Encoding($false)))
    Move-Item -Force $tmp $path
}
function Read-JsonFile([string]$path) {
    if (Test-Path $path) { try { return Get-Content $path -Raw -Encoding UTF8 | ConvertFrom-Json } catch { return $null } }
    return $null
}
function Get-QueueArray($q) {
    if ($null -eq $q) { return @() }
    if ($q.PSObject.Properties['q']) { return @($q.q) }
    return @($q)
}
function Add-History($item, [string]$status, [string]$at, [string]$note) {
    $h = @()
    if ($item.PSObject.Properties['statusHistory']) { $h = @($item.statusHistory) }
    $h += @(New-Object PSObject -Property @{ status = $status; at = $at; note = $note })
    $item | Add-Member -NotePropertyName statusHistory -NotePropertyValue $h -Force
}
function Invoke-Remote([string]$cmd) {
    for ($attempt = 1; $attempt -le 2; $attempt++) {
        $out = & ssh -i $Key -p $Port -o BatchMode=yes -o ConnectTimeout=20 -o StrictHostKeyChecking=accept-new $Server $cmd 2>&1
        if ($LASTEXITCODE -eq 0) { return @($out) }
        if ($attempt -lt 2) { Start-Sleep -Seconds 2 }
    }
    throw "SSH 命令失败(重试 1 次后仍失败): $cmd :: $(($out | ForEach-Object { [string]$_ }) -join ' | ')"
}
function Push-RemoteFile([string]$local, [string]$remote) {
    for ($attempt = 1; $attempt -le 2; $attempt++) {
        & scp -q -i $Key -P $Port -o BatchMode=yes -o ConnectTimeout=20 -o StrictHostKeyChecking=accept-new $local "${Server}:${remote}" 2>$null
        if ($LASTEXITCODE -eq 0) { return }
        if ($attempt -lt 2) { Start-Sleep -Seconds 2 }
    }
    throw "SCP 上传失败(重试 1 次后仍失败): $local → $remote"
}

try {
    if (-not (Test-Path $Verdicts)) { throw "verdicts 文件不存在: $Verdicts" }
    $vdRaw = Get-Content $Verdicts -Raw -Encoding UTF8 | ConvertFrom-Json
    $vd = @()
    if ($vdRaw -is [array]) { $vd = @($vdRaw) }
    elseif ($vdRaw.PSObject.Properties['v']) { $vd = @($vdRaw.v) }
    else { $vd = @($vdRaw) }

    $pool = Read-JsonFile $PoolPath
    if ($null -eq $pool) { throw "需求池读取失败: $PoolPath" }
    $queue = Get-QueueArray (Read-JsonFile $QueuePath)
    $procObj = Read-JsonFile $ProcessedPath
    $processedItems = @()
    if ($procObj -and $procObj.PSObject.Properties['items']) { $processedItems = @($procObj.items) }

    $ops = @()          # 官网状态回写动作: publish / unpublish-silent / unpublish-replied
    $applied = 0
    $plans = @()

    foreach ($v in $vd) {
        $fbId = [string]$v.fbId
        $ver = [string]$v.verdict
        if (-not $fbId -or -not $ver) { Log "verdict 记录缺 fbId/verdict,跳过"; continue }
        $poolItem = @($pool.items | Where-Object { [string]$_.sourceRef -eq $fbId }) | Select-Object -First 1
        switch ($ver) {
            'real' {
                $rid = ''
                if ($poolItem) {
                    $rid = [string]$poolItem.id
                    if ([string]$poolItem.status -ne '记录') {
                        $old = [string]$poolItem.status
                        $poolItem.status = '记录'
                        Add-History $poolItem '记录' $now "AI 复审恢复为记录(原状态 $old)$(if ($v.note) { " · $($v.note)" })"
                        Log "real: 池条目 $rid 状态 $old → 记录(反馈 $fbId)"
                    } else {
                        Log "real: 池条目 $rid 保持「记录」公开(反馈 $fbId)$(if ($v.note) { " · $($v.note)" })"
                    }
                } elseif ($v.PSObject.Properties['content'] -and [string]$v.content) {
                    # 未入池(被启发式拦截但 AI 判定真实)→ 补录
                    $content = [string]$v.content
                    $today = Get-Date -Format 'yyyyMMdd'
                    $seq = 1 + @($pool.items | Where-Object { $_.id -like "R-$today-*" }).Count
                    do { $rid = 'R-{0}-{1:D3}' -f $today, $seq; $seq++ } while ($pool.items | Where-Object { $_.id -eq $rid })
                    $fbType = if ($v.PSObject.Properties['type'] -and [string]$v.type) { [string]$v.type } else { '其他' }
                    $title = ($content -replace '\s+', ' ')
                    if ($title.Length -gt 60) { $title = $title.Substring(0, 60) + '…' }
                    $newItem = [ordered]@{
                        id = $rid; type = $fbType; title = "官网反馈[$fbType] $title"
                        source = '官网反馈'; sourceRef = $fbId
                        detail = "【用户反馈】$content`n【来源】xdownload.cn 软件端反馈,AI 复审补录(采集阶段被启发式拦截)"
                        createdAt = $now; status = '记录'
                        statusHistory = @(@{ status = '记录'; at = $now; note = "AI 复审补录$(if ($v.note) { " · $($v.note)" })" })
                    }
                    $pool.items = @($pool.items) + (New-Object PSObject -Property $newItem)
                    Log "real: 未入池,已补录 $rid(反馈 $fbId)"
                } else {
                    Log "real: 反馈 $fbId 无池条目且无 content,仅回写官网公开态"
                }
                $ridPart = if ($rid) { "(编号 $rid)" } else { '' }
                $ops += [ordered]@{ fbId = $fbId; op = 'publish'; poolId = $rid
                    reply = "感谢反馈!该内容已收录至需求与反馈记录池$ridPart,将按优先级评估并安排开发,处理进展会随版本发布同步,感谢对 XDownload 的支持。(自动回复)" }
                $plans += "real:$fbId → 池=$rid 保持/入池公开,官网回复已收录"
                $applied++
            }
            'spam' {
                if ($poolItem) {
                    $pool.items = @($pool.items | Where-Object { $_.id -ne $poolItem.id })
                    Log "spam: 移除池条目 $($poolItem.id)(反馈 $fbId)$(if ($v.note) { " · $($v.note)" })"
                } else { Log "spam: 反馈 $fbId 无池条目(可能采集时已被垃圾过滤)" }
                $ops += [ordered]@{ fbId = $fbId; op = 'unpublish-silent'; poolId = ''
                    reply = '感谢您的反馈!经评估,该内容暂不纳入开发计划,已停止公开展示。感谢对 XDownload 的支持。' }
                $plans += "spam:$fbId → 池条目移除,官网下架(清回复,不公开)"
                $applied++
            }
            'reject' {
                if ($poolItem) {
                    $poolItem.status = '拒绝'
                    Add-History $poolItem '拒绝' $now "AI 复审判定不纳入开发$(if ($v.note) { " · $($v.note)" })"
                    Log "reject: 池条目 $($poolItem.id) 置「拒绝」(反馈 $fbId)$(if ($v.note) { " · $($v.note)" })"
                } else { Log "reject: 反馈 $fbId 无池条目,仅官网回复不纳入" }
                $ops += [ordered]@{ fbId = $fbId; op = 'unpublish-replied'; poolId = ''
                    reply = '感谢您的反馈!经评估,该内容暂不纳入开发计划,已停止公开展示。感谢对 XDownload 的支持。' }
                $plans += "reject:$fbId → 池条目置「拒绝」,官网回复不纳入并下架"
                $applied++
            }
            default { Log "未知 verdict '$ver'(反馈 $fbId),跳过" }
        }
    }

    if ($DryRun) {
        $report = [ordered]@{ mode = 'dry-run'; verdicts = $Verdicts; applied = $applied
            poolCount = @($pool.items).Count; queueCount = $queue.Count; plans = $plans }
        Write-Host (ConvertTo-Json -InputObject $report -Depth 6)
        Log "dry-run 完成:将应用 $applied 条(池 $(@($pool.items).Count) 条,队列 $($queue.Count) 条,官网 ops $($ops.Count) 条)——未写任何状态"
        exit 0
    }

    # ---- 1. 池回写(原子写+写后读回复核) ----
    if ($applied -gt 0) {
        Write-JsonAtomic $pool $PoolPath 12
        $chk = Get-Content $PoolPath -Raw -Encoding UTF8 | ConvertFrom-Json
        if ($null -eq $chk) { throw '池回写复核失败:JSON 解析失败' }
        $pending = @($chk.items | Where-Object { ($_.'status' -in @('记录','待开发')) -and -not $_.PSObject.Properties['releaseVersion'] })
        Log "池回写复核成功:池共 $($chk.items.Count) 条,待处理 $($pending.Count) 条"
    }

    # ---- 2. 官网状态回写(ops → /tmp PHP 脚本,保留属主/权限,原子写;失败保留 verdicts 退出) ----
    if ($ops.Count -gt 0) {
        $stamp = Get-Date -Format 'yyyyMMddHHmmss'
        $opsPath = Join-Path $env:TEMP "xd-fb-apply-$stamp.json"
        $phpLocal = Join-Path $env:TEMP "xd-fb-apply-$stamp.php"
        Write-JsonAtomic @($ops) $opsPath 6
        # PHP 脚本:读 ops 文件 → 逐条改反馈库 → tmp+rename 原子写,保留原 uid/gid/mode
        # (root 经 SSH 落盘会变 root 属主,必须还原 www:www 664,否则 submit.php 以 www 身份写入会被拒)
        $php = @'
<?php
$opsFile = isset($argv[1]) ? $argv[1] : '';
if ($opsFile === '' || !is_readable($opsFile)) { fwrite(STDERR, "ops file missing\n"); exit(1); }
$ops = json_decode((string)file_get_contents($opsFile), true);
if (!is_array($ops)) { fwrite(STDERR, "ops invalid\n"); exit(1); }
if (isset($ops['u']) && is_array($ops['u'])) { $ops = $ops['u']; }  // 兼容旧的 {u:[...]} 包装
$f = '/www/wwwroot/xdownload-data/feedback-db.json';
$db = json_decode((string)file_get_contents($f), true);
if (!is_array($db) || !isset($db['items']) || !is_array($db['items']) || count($db['items']) === 0) {
  fwrite(STDERR, "db empty or invalid; abort to avoid wipe\n"); exit(1);
}
$owner = fileowner($f); $group = filegroup($f); $mode = fileperms($f) & 0777;
$byId = [];
foreach ($db['items'] as $i => $it) { $byId[(string)($it['id'] ?? '')] = $i; }
$nowMs = (int)(microtime(true) * 1000);
$upd = 0; $miss = 0;
foreach ($ops as $op) {
  $id = (string)($op['fbId'] ?? '');
  if ($id === '' || !isset($byId[$id])) { $miss++; continue; }
  $i = $byId[$id];
  $kind = (string)($op['op'] ?? '');
  if ($kind === 'publish') {
    $db['items'][$i]['reply'] = (string)($op['reply'] ?? '');
    $db['items'][$i]['replyAt'] = $nowMs;
    $db['items'][$i]['public'] = true;
    $db['items'][$i]['status'] = 'replied';
    $upd++;
  } elseif ($kind === 'unpublish-silent') {
    $db['items'][$i]['reply'] = '';
    $db['items'][$i]['replyAt'] = 0;
    $db['items'][$i]['public'] = false;
    $db['items'][$i]['status'] = 'spam';
    $upd++;
  } elseif ($kind === 'unpublish-replied') {
    $db['items'][$i]['reply'] = (string)($op['reply'] ?? '');
    $db['items'][$i]['replyAt'] = $nowMs;
    $db['items'][$i]['public'] = false;
    $db['items'][$i]['status'] = 'replied';
    $upd++;
  }
}
$tmp = $f . '.tmp.apply.' . getmypid();
file_put_contents($tmp, json_encode($db, JSON_PRETTY_PRINT | JSON_UNESCAPED_UNICODE), LOCK_EX);
chmod($tmp, $mode); chown($tmp, $owner); chgrp($tmp, $group);
if (!rename($tmp, $f)) { @unlink($tmp); fwrite(STDERR, "rename failed\n"); exit(1); }
echo "updated=$upd miss=$miss\n";
'@
        [IO.File]::WriteAllText($phpLocal, $php, (New-Object System.Text.UTF8Encoding($false)))
        Push-RemoteFile $phpLocal "/tmp/xd-fb-apply-$stamp.php"
        Push-RemoteFile $opsPath "/tmp/xd-fb-apply-$stamp.json"
        $out = Invoke-Remote "php /tmp/xd-fb-apply-$stamp.php /tmp/xd-fb-apply-$stamp.json; rc=`$?; rm -f /tmp/xd-fb-apply-$stamp.php /tmp/xd-fb-apply-$stamp.json; exit `$rc"
        $outLine = ($out | ForEach-Object { [string]$_ }) -join ' '
        Log "官网状态回写: $outLine(ops $($ops.Count) 条)"
        Remove-Item $opsPath -Force -ErrorAction SilentlyContinue
        Remove-Item $phpLocal -Force -ErrorAction SilentlyContinue
    }

    # ---- 3. 队列移除已判定条目;processed 确保收录;删除 verdicts ----
    $doneIds = @($vd | ForEach-Object { [string]$_.fbId })
    $queue = @($queue | Where-Object { $doneIds -notcontains [string]$_.fbId })
    Write-JsonAtomic @{ q = $queue } $QueuePath 6
    $procIds = @{}; foreach ($p in $processedItems) { $procIds[[string]$p.fbId] = $true }
    foreach ($v in $vd) {
        $fbId = [string]$v.fbId
        if (-not $fbId -or $procIds.ContainsKey($fbId)) { continue }
        $processedItems += [ordered]@{ fbId = $fbId; date = ''; verdict = [string]$v.verdict
            note = "AI 复审 $(if ($v.note) { $v.note } else { $v.verdict })"; processedAt = $now }
    }
    Write-JsonAtomic @{ items = $processedItems } $ProcessedPath 8
    Remove-Item $Verdicts -Force
    Log "复审完成:应用 $applied 条,队列剩余 $($queue.Count) 条,processed 共 $($processedItems.Count) 条,verdicts 已删除"
    Write-Host "✅ 复审结论已应用 $applied 条,队列剩余 $($queue.Count) 条(verdicts 文件已删除)"
    exit 0
} catch {
    Log "复审异常: $($_.Exception.Message)(verdicts 文件保留待重试)"
    Write-Host "✗ 复审异常: $($_.Exception.Message)" -ForegroundColor Red
    exit 1
}
