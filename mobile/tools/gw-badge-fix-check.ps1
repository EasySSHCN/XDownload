# gw-badge-fix-check.ps1 — GW-BADGE-FIX-20261223 本机全链回环预演
# 链路：seedbox(127.0.0.1:22346) → gwrun2(127.0.0.1:22345) task.add(magnet x.pe)
#       → 等 completed → 模拟 WebUI 拉取：
#         legacy aria2.tellActive/tellWaiting/tellStopped（列表条数）
#         legacy aria2.getGlobalStat（顶栏页签徽标：numActive/numWaiting/numStopped）
#         /gw/rpc task.list{filter:"completed"}（state=completed）
#       断言：完成徽标 numStopped == tellStopped 条数 == 1，其余徽标同口径一致。
# 仅本机回环；不访问外网；token 不写入证据。
# 用法：.\mobile\tools\gw-badge-fix-check.ps1 [-EvidenceDir build\gw-badge-fix-20261223]
[CmdletBinding()]
param(
    [string]$EvidenceDir,
    [ValidateRange(1024, 65535)][int]$GwPort = 22345,
    [ValidateRange(1024, 65535)][int]$SeedPort = 22346,
    [ValidateRange(10, 600)][int]$TimeoutSec = 120,
    [string]$GwExe = "",
    [string]$SeedExe = ""
)
$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
if (-not $EvidenceDir) { $EvidenceDir = Join-Path $repo 'build\gw-badge-fix-20261223' }
if (-not $GwExe) { $GwExe = Join-Path $repo 'mobile\tools\gwrun\gwrun2.exe' }
if (-not $SeedExe) { $SeedExe = Join-Path $repo 'build\chb-finish-20261223\bin\xd-seedbox.exe' }
$EvidenceDir = [System.IO.Path]::GetFullPath($EvidenceDir)
$runDir = Join-Path $EvidenceDir ('run-' + (Get-Date -Format 'yyyyMMdd-HHmmss'))
New-Item -ItemType Directory -Force -Path $runDir | Out-Null
$resultLog = Join-Path $runDir 'result.log'
$fails = 0
function Step([string]$Name, [bool]$Ok, [string]$Detail = '') {
    $line = '{0} {1}{2}' -f $(if ($Ok) { 'PASS' } else { 'FAIL' }), $Name, $(if ($Detail) { ' ' + $Detail } else { '' })
    Write-Host $line
    Add-Content -Path $resultLog -Value $line -Encoding utf8
    if (-not $Ok) { $script:fails++ }
}
function Test-LoopbackPortFree([int]$Port) {
    $listener = [System.Net.Sockets.TcpListener]::new([System.Net.IPAddress]::Loopback, $Port)
    try { $listener.Start(); return $true } catch { return $false } finally { try { $listener.Stop() } catch {} }
}
function Wait-LogMarker([string]$Path, [string]$Marker, [int]$Ms) {
    $deadline = (Get-Date).AddMilliseconds($Ms)
    while ((Get-Date) -lt $deadline) {
        if (Test-Path $Path) {
            $text = Get-Content -Path $Path -Raw -ErrorAction SilentlyContinue
            if ($text -and $text.Contains($Marker)) { return $true }
        }
        Start-Sleep -Milliseconds 200
    }
    return $false
}
function Stop-Owned($Proc) {
    if ($null -ne $Proc) {
        try { $Proc.Refresh(); if (-not $Proc.HasExited) { Stop-Process -Id $Proc.Id -Force -ErrorAction SilentlyContinue } } catch {}
    }
}
$procs = @{}
$token = $null
$base = "http://127.0.0.1:$GwPort"
try {
    if (-not (Test-Path $GwExe)) { throw "gwrun2 missing: $GwExe" }
    if (-not (Test-Path $SeedExe)) { throw "seedbox missing: $SeedExe" }
    if (-not (Test-LoopbackPortFree $GwPort)) { Write-Host "前置失败：127.0.0.1:$GwPort 已有监听"; exit 2 }
    if (-not (Test-LoopbackPortFree $SeedPort)) { Write-Host "前置失败：127.0.0.1:$SeedPort 已有监听"; exit 2 }

    $seedData = Join-Path $runDir 'seed-data'
    New-Item -ItemType Directory -Force -Path $seedData | Out-Null
    $payload = Join-Path $seedData 'payload.bin'
    $bytes = New-Object byte[] (2 * 1024 * 1024)
    $rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
    $rng.GetBytes($bytes); $rng.Dispose()
    [System.IO.File]::WriteAllBytes($payload, $bytes)
    $payloadSha = (Get-FileHash -Path $payload -Algorithm SHA256).Hash.ToLower()
    $magnetPath = Join-Path $runDir 'seed-magnet.txt'
    $seedOut = Join-Path $runDir 'seedbox.out.log'
    $seedErr = Join-Path $runDir 'seedbox.err.log'
    $seedArgs = "-payload `"$payload`" -name gwbadgefix -host 127.0.0.1 -port $SeedPort -dataDir `"$seedData`" -magnet-out `"$magnetPath`" -debug-handshake"
    $seedProc = Start-Process -FilePath $SeedExe -ArgumentList $seedArgs -PassThru -NoNewWindow -RedirectStandardOutput $seedOut -RedirectStandardError $seedErr
    $procs.seed = $seedProc
    if (-not (Wait-LogMarker $seedOut 'SEEDBOX_READY' ([Math]::Min(30000, $TimeoutSec * 1000)))) { throw 'seedbox 未在超时内 READY' }
    $magnet = (Get-Content -Path $magnetPath -Raw).Trim()
    Step 'seedbox-magnet-xpe' ($magnet -match '^magnet:\?.*x\.pe=127\.0\.0\.1:' + $SeedPort) "port=$SeedPort"

    $gwData = Join-Path $runDir 'gw-data'
    New-Item -ItemType Directory -Force -Path $gwData | Out-Null
    $tokBytes = New-Object byte[] 16
    $rngTok = [System.Security.Cryptography.RandomNumberGenerator]::Create()
    $rngTok.GetBytes($tokBytes); $rngTok.Dispose()
    $token = ([BitConverter]::ToString($tokBytes) -replace '-', '').ToLower()
    $gwOut = Join-Path $runDir 'gw2-out.log'
    $gwErr = Join-Path $runDir 'gw2-err.log'
    $gwArgs = "-gateway 127.0.0.1:$GwPort -token $token -datadir `"$gwData`" -bt-loopback -bt-nodht -bt-no-public-trackers -bt-debug"
    $gwProc = Start-Process -FilePath $GwExe -ArgumentList $gwArgs -PassThru -NoNewWindow -RedirectStandardOutput $gwOut -RedirectStandardError $gwErr
    $procs.gw = $gwProc
    if (-not (Wait-LogMarker $gwErr 'GWRUN2_READY' 30000)) { throw 'gwrun2 未在超时内 READY' }
    $headers = @{ Authorization = "Bearer $token" }
    $pairResp = Invoke-RestMethod -Method Post -Uri "$base/gw/pair" -Headers $headers -ContentType 'application/json' -Body '{}'
    Step 'gw-pair-v2' ($pairResp.paired -eq $true -and $pairResp.v -eq 2) "pair=$($pairResp.paired)"

    # SSE listener before task.add → terminal task.notify completed.
    $sseArgs = "-sS -N --max-time $(($TimeoutSec + 15)) -H `"Authorization: Bearer $token`" $base/gw/events"
    $sseProc = Start-Process -FilePath 'curl.exe' -ArgumentList $sseArgs -PassThru -NoNewWindow -RedirectStandardOutput (Join-Path $runDir 'sse-notify-data.txt') -RedirectStandardError (Join-Path $runDir 'sse-notify.err.log')
    $procs.sse = $sseProc
    Start-Sleep -Milliseconds 500

    $addBody = @{ v = 2; id = 'gwbadge-add'; method = 'task.add'; params = @{ urls = @(@{ url = $magnet; kind = 'bt' }) } } | ConvertTo-Json -Depth 12 -Compress
    $addResp = Invoke-RestMethod -Method Post -Uri "$base/gw/rpc" -Headers $headers -ContentType 'application/json' -Body $addBody
    $taskId = $null
    if ($addResp.result -and $addResp.result.tasks) { $taskId = $addResp.result.tasks[0].id }
    Step 'task-add-magnet-xpe' ([bool]$taskId) "id=$taskId"

    $deadline = (Get-Date).AddSeconds($TimeoutSec)
    $detail = $null
    while ((Get-Date) -lt $deadline) {
        $getBody = @{ v = 2; id = 'gwbadge-get'; method = 'task.get'; params = @{ id = $taskId } } | ConvertTo-Json -Depth 12 -Compress
        $getResp = Invoke-RestMethod -Method Post -Uri "$base/gw/rpc" -Headers $headers -ContentType 'application/json' -Body $getBody
        if ($getResp.result) {
            $detail = $getResp.result
            if ($detail.state -eq 'completed' -or $detail.state -eq 'failed') { break }
        }
        Start-Sleep -Milliseconds 500
    }
    if ($detail) { $detail | ConvertTo-Json -Depth 20 | Set-Content -Path (Join-Path $runDir 'taskdetail-completed.json') -Encoding utf8 }
    Step 'download-completed' ($detail -and $detail.state -eq 'completed') "state=$($detail.state) bytes=$($detail.completedBytes) relPath=$($detail.relPath)"

    # ── 模拟 WebUI 拉取（legacy jsonrpc 双口径）：三个页签列表 + 顶栏徽标 getGlobalStat ──
    function Invoke-Legacy([string]$Ep, [string]$Method) {
        $lp = @{ jsonrpc = '2.0'; id = "webui-$Method"; method = $Method; params = @() } | ConvertTo-Json -Compress
        return Invoke-RestMethod -Method Post -Uri "$base$Ep" -Headers $headers -ContentType 'application/json' -Body $lp
    }
    foreach ($ep in @('/jsonrpc', '/gw/jsonrpc')) {
        $lr = Invoke-Legacy $ep 'aria2.tellStopped'
        $la = Invoke-Legacy $ep 'aria2.tellActive'
        $lw = Invoke-Legacy $ep 'aria2.tellWaiting'
        $gs = Invoke-Legacy $ep 'aria2.getGlobalStat'
        $tag = $ep.Trim('/') -replace '/', '-'
        if ($ep -eq '/jsonrpc') {
            $lr | ConvertTo-Json -Depth 20 | Set-Content -Path (Join-Path $runDir 'legacy-tellstopped.json') -Encoding utf8
            $gs | ConvertTo-Json -Depth 20 | Set-Content -Path (Join-Path $runDir 'legacy-globalstat.json') -Encoding utf8
        }
        $hit = @($lr.result | Where-Object { $_.gid -eq $taskId })
        $st = if ($hit.Count -eq 1) { [string]$hit[0].status } else { '' }
        $tabStatuses = @('complete', 'error')   # web/dist/app.js:165 tabStatuses.stopped
        Step "legacy-tellStopped-$tag" ($hit.Count -eq 1 -and $st -eq 'complete' -and $tabStatuses -contains $st -and [string]$hit[0].completedLength -eq [string]$detail.completedBytes -and [string]$hit[0].totalLength -eq [string]$detail.totalBytes) "status=$st gid=$taskId completedLength=$($hit[0].completedLength) totalLength=$($hit[0].totalLength)"

        # 徽标计数（app.js tabCounts 取 getGlobalStat 的 numActive/numWaiting/numStopped）
        $nActive = [string]$gs.result.numActive
        $nWaiting = [string]$gs.result.numWaiting
        $nStopped = [string]$gs.result.numStopped
        $lActive = @($la.result).Count
        $lWaiting = @($lw.result).Count
        $lStopped = @($lr.result).Count
        $badgeOk = ($nActive -eq [string]$lActive) -and ($nWaiting -eq [string]$lWaiting) -and ($nStopped -eq [string]$lStopped) -and ($nStopped -eq '1') -and ($lStopped -eq '1')
        Step "webui-badge-vs-list-$tag" $badgeOk "badge(active/waiting/stopped)=$nActive/$nWaiting/$nStopped list=$lActive/$lWaiting/$lStopped"
    }

    # ── /gw/rpc task.list{filter:"completed"} ──
    $listBody = @{ v = 2; id = 'gwbadge-list'; method = 'task.list'; params = @{ filter = 'completed'; limit = 50 } } | ConvertTo-Json -Depth 12 -Compress
    $listResp = Invoke-RestMethod -Method Post -Uri "$base/gw/rpc" -Headers $headers -ContentType 'application/json' -Body $listBody
    $listResp | ConvertTo-Json -Depth 20 | Set-Content -Path (Join-Path $runDir 'tasklist-completed.json') -Encoding utf8
    $listed = @($listResp.result.items | Where-Object { $_.id -eq $taskId -and $_.state -eq 'completed' }).Count
    Step 'rpc-task-list-filter-completed' ($listed -eq 1 -and [int]$listResp.result.total -ge 1) "matched=$listed total=$($listResp.result.total)"

    # ── SSE 终态 ──
    Start-Sleep -Milliseconds 800
    Stop-Owned $procs.sse
    Start-Sleep -Milliseconds 300
    $sseText = ''
    if (Test-Path (Join-Path $runDir 'sse-notify-data.txt')) { $sseText = Get-Content -Path (Join-Path $runDir 'sse-notify-data.txt') -Raw -ErrorAction SilentlyContinue }
    $notifyOk = $sseText -match '"type":"task\.notify"' -and $sseText -match '"kind":"completed"' -and $sseText.Contains($taskId)
    if ($sseText) { $sseText | Set-Content -Path (Join-Path $runDir 'notify-completed.txt') -Encoding utf8 }
    Step 'sse-task-notify-completed' $notifyOk ("file=" + (Join-Path $runDir 'sse-notify-data.txt'))

    # ── 产物 sha 对账 ──
    $artifact = ''
    if ($detail -and $detail.relPath) { $artifact = Join-Path (Join-Path $gwData 'work') $detail.relPath }
    $ad = (Get-Date).AddSeconds(10)
    while ((Get-Date) -lt $ad -and (-not (Test-Path $artifact -PathType Leaf))) { Start-Sleep -Milliseconds 300 }
    $gotSha = ''
    if (Test-Path $artifact -PathType Leaf) { $gotSha = (Get-FileHash -Path $artifact -Algorithm SHA256).Hash.ToLower() }
    @("artifact=$artifact", "payload_sha256=$payloadSha", "artifact_sha256=$gotSha", "match=$($gotSha -eq $payloadSha)") | Set-Content -Path (Join-Path $runDir 'sha-check.txt') -Encoding utf8
    Step 'artifact-sha256-match' ($gotSha -ne '' -and $gotSha -eq $payloadSha) "sha=$gotSha"
}
catch {
    Step 'exception' $false ($_.Exception.Message + ' @ ' + $_.InvocationInfo.PositionMessage)
}
finally {
    Stop-Owned $procs.sse
    Stop-Owned $procs.gw
    Stop-Owned $procs.seed
    Start-Sleep -Milliseconds 800
    $alive = @()
    foreach ($k in @('sse', 'gw', 'seed')) {
        $p = $procs[$k]
        if ($null -ne $p) { try { $p.Refresh(); if (-not $p.HasExited) { $alive += "$k=$($p.Id)" } } catch {} }
    }
    $gwFree = Test-LoopbackPortFree $GwPort
    $seedFree = Test-LoopbackPortFree $SeedPort
    @("owned_alive=$($alive.Count) $(($alive -join ','))", "port_$GwPort=free:$gwFree", "port_$SeedPort=free:$seedFree") | Set-Content -Path (Join-Path $runDir 'cleanup.txt') -Encoding utf8
    Step 'cleanup-zero-residue' ($alive.Count -eq 0 -and $gwFree -and $seedFree) "alive=$($alive.Count) portsFree=$gwFree/$seedFree"
    $verdict = if ($fails -eq 0) { 'GW-BADGE-FIX-CHECK=OK' } else { "GW-BADGE-FIX-CHECK=FAIL fails=$fails" }
    Write-Host $verdict
    Add-Content -Path $resultLog -Value $verdict -Encoding utf8
    Write-Host "EVIDENCE_DIR=$runDir"
    if ($fails -ne 0) { exit 1 }
}
exit 0
