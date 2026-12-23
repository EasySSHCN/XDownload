# chb-finish-check.ps1 — E2E8 CH-B 收尾判据 / PC 本机回环预演
# 链路：seedbox(127.0.0.1:22346) → gwrun2(127.0.0.1:22345) task.add(magnet x.pe)
#       → 等 completed → SSE task.notify completed → 产物 SHA256 对账 → 收尾清零。
# gwrun2 以回环/无 DHT/不注入公共 tracker 的 DEBUG-ONLY 标志运行；仅本机回环，
# 不接触真机、不访问外网；token 不写入证据。
# 用法：
#   .\mobile\tools\chb-finish-check.ps1 [-EvidenceDir build\chb-finish-20261223] [-TimeoutSec 120]
# 退出码：0=全部判据 PASS 且收尾清零；1=判据 FAIL；2=参数/环境前置失败。
[CmdletBinding()]
param(
    [string]$EvidenceDir,
    [ValidateRange(1024, 65535)][int]$GwPort = 22345,
    [ValidateRange(1024, 65535)][int]$SeedPort = 22346,
    [ValidateRange(10, 600)][int]$TimeoutSec = 120,
    [string]$GwExe = "",
    [string]$SeedExe = "",
    [switch]$BuildTools
)
$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
if (-not $EvidenceDir) { $EvidenceDir = Join-Path $repo 'build\chb-finish-20261223' }
if (-not $GwExe) { $GwExe = Join-Path $repo 'build\chb-finish-20261223\bin\gwrun2.exe' }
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

# ── 预演工具准备（仅本机离线构建） ──
if ($BuildTools -or -not (Test-Path $GwExe) -or -not (Test-Path $SeedExe)) {
    $binDir = Split-Path $GwExe -Parent
    New-Item -ItemType Directory -Force -Path $binDir | Out-Null
    Push-Location $repo
    try {
        $env:CGO_ENABLED = '0'
        & go build -o $GwExe .\mobile\tools\gwrun
        if ($LASTEXITCODE -ne 0) { throw 'go build gwrun2 failed' }
        & go build -o $SeedExe .\cmd\xd-seedbox
        if ($LASTEXITCODE -ne 0) { throw 'go build xd-seedbox failed' }
    } finally { Pop-Location }
}

$procs = @{}
$token = $null
$base = "http://127.0.0.1:$GwPort"

try {
    if (-not (Test-LoopbackPortFree $GwPort)) { Write-Host "前置失败：127.0.0.1:$GwPort 已有监听"; exit 2 }
    if (-not (Test-LoopbackPortFree $SeedPort)) { Write-Host "前置失败：127.0.0.1:$SeedPort 已有监听"; exit 2 }

    $payload = Join-Path $runDir 'payload.bin'
    $bytes = New-Object byte[] (2 * 1024 * 1024)
    $rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
    $rng.GetBytes($bytes); $rng.Dispose()
    [System.IO.File]::WriteAllBytes($payload, $bytes)
    $payloadSha = (Get-FileHash -Path $payload -Algorithm SHA256).Hash.ToLower()
    Set-Content -Path (Join-Path $runDir 'payload-sha256.txt') -Value $payloadSha -Encoding ascii

    $seedData = Join-Path $runDir 'seed-data'
    New-Item -ItemType Directory -Force -Path $seedData | Out-Null
    $seedPayload = Join-Path $seedData 'payload.bin'
    Move-Item -Path $payload -Destination $seedPayload
    $payload = $seedPayload
    $magnetPath = Join-Path $runDir 'seed-magnet.txt'
    $seedOut = Join-Path $runDir 'seedbox.out.log'
    $seedErr = Join-Path $runDir 'seedbox.err.log'
    $seedArgs = "-payload `"$payload`" -name chb-e2e8 -host 127.0.0.1 -port $SeedPort -dataDir `"$seedData`" -magnet-out `"$magnetPath`" -debug-handshake"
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

    # SSE listener starts before task.add to capture terminal task.notify.
    $sseArgs = "-sS -N --max-time $(($TimeoutSec + 15)) -H `"Authorization: Bearer $token`" $base/gw/events"
    $sseProc = Start-Process -FilePath 'curl.exe' -ArgumentList $sseArgs -PassThru -NoNewWindow -RedirectStandardOutput (Join-Path $runDir 'sse-notify-data.txt') -RedirectStandardError (Join-Path $runDir 'sse-notify.err.log')
    $procs.sse = $sseProc
    Start-Sleep -Milliseconds 500

    $addBody = @{ v = 2; id = 'e2e8-add'; method = 'task.add'; params = @{ urls = @(@{ url = $magnet; kind = 'bt' }) } } | ConvertTo-Json -Depth 12 -Compress
    $addResp = Invoke-RestMethod -Method Post -Uri "$base/gw/rpc" -Headers $headers -ContentType 'application/json' -Body $addBody
    $addResp | ConvertTo-Json -Depth 20 | Set-Content -Path (Join-Path $runDir 'taskadd.json') -Encoding utf8
    $taskId = $null
    if ($addResp.result -and $addResp.result.tasks) { $taskId = $addResp.result.tasks[0].id }
    Step 'task-add-magnet-xpe' ([bool]$taskId) "id=$taskId"

    $deadline = (Get-Date).AddSeconds($TimeoutSec)
    $detail = $null
    while ((Get-Date) -lt $deadline) {
        $getBody = @{ v = 2; id = 'e2e8-get'; method = 'task.get'; params = @{ id = $taskId; include = @('trackers') } } | ConvertTo-Json -Depth 12 -Compress
        $getResp = Invoke-RestMethod -Method Post -Uri "$base/gw/rpc" -Headers $headers -ContentType 'application/json' -Body $getBody
        if ($getResp.result) {
            $detail = $getResp.result
            if ($detail.state -eq 'completed') { break }
            if ($detail.state -eq 'failed') { break }
        }
        Start-Sleep -Milliseconds 500
    }
    if ($detail) { $detail | ConvertTo-Json -Depth 20 | Set-Content -Path (Join-Path $runDir 'taskdetail-completed.json') -Encoding utf8 }
    Step 'download-completed' ($detail -and $detail.state -eq 'completed') "state=$($detail.state) bytes=$($detail.completedBytes) relPath=$($detail.relPath)"

    $listBody = @{ v = 2; id = 'e2e8-list'; method = 'task.list'; params = @{ include = @('completed') } } | ConvertTo-Json -Depth 12 -Compress
    $listResp = Invoke-RestMethod -Method Post -Uri "$base/gw/rpc" -Headers $headers -ContentType 'application/json' -Body $listBody
    $listResp | ConvertTo-Json -Depth 20 | Set-Content -Path (Join-Path $runDir 'tasklist-completed.json') -Encoding utf8
    $listed = @($listResp.result.items | Where-Object { $_.id -eq $taskId -and $_.state -eq 'completed' }).Count
    Step 'task-list-completed' ($listed -eq 1) "matched=$listed"

    $trackerCount = 0
    if ($detail -and $null -ne $detail.trackers) { $trackerCount = @($detail.trackers).Count }
    Step 'no-tracker-face-empty' ($trackerCount -eq 0) "trackers=$trackerCount (announce=NOT_RUN)"
    $gwLog = Get-Content -Path (Join-Path $runDir 'gw2-err.log') -Raw -ErrorAction SilentlyContinue
    Step 'offline-no-external-discovery' (-not ($gwLog -match 'tracker-source=') -and -not ($gwLog -match 'AddPortMapping')) "noPublicTrackers=true noUPnP=true"

    # 终态 upsert 已到；等 task.notify 落盘后停止 SSE 流释放文件句柄，再做断言。
    Start-Sleep -Milliseconds 800
    Stop-Owned $procs.sse
    Start-Sleep -Milliseconds 300
    $sseText = ''
    if (Test-Path (Join-Path $runDir 'sse-notify-data.txt')) { $sseText = Get-Content -Path (Join-Path $runDir 'sse-notify-data.txt') -Raw -ErrorAction SilentlyContinue }
    $notifyOk = $sseText -match '"type":"task\.notify"' -and $sseText -match '"kind":"completed"' -and $sseText.Contains($taskId)
    if ($sseText) { $sseText | Set-Content -Path (Join-Path $runDir 'notify-completed.txt') -Encoding utf8 }
    Step 'terminal-notify-source' $notifyOk ("file=" + (Join-Path $runDir 'sse-notify-data.txt'))

    # 产物 sha 对账（task.get 无 sha 字段，PC 侧直接复算 relPath）
    $artifact = ''
    if ($detail -and $detail.relPath) { $artifact = Join-Path (Join-Path $gwData 'work') $detail.relPath }
    $artifactDeadline = (Get-Date).AddSeconds(10)
    while ((Get-Date) -lt $artifactDeadline -and (-not (Test-Path $artifact -PathType Leaf))) { Start-Sleep -Milliseconds 300 }
    $gotSha = ''
    if (Test-Path $artifact -PathType Leaf) { $gotSha = (Get-FileHash -Path $artifact -Algorithm SHA256).Hash.ToLower() }
    $shaFile = Join-Path $runDir 'sha-check.txt'
    @("artifact=$artifact", "payload_sha256=$payloadSha", "artifact_sha256=$gotSha", "match=$($gotSha -eq $payloadSha)") | Set-Content -Path $shaFile -Encoding utf8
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
    foreach ($k in @('sse','gw','seed')) {
        $p = $procs[$k]
        if ($null -ne $p) { try { $p.Refresh(); if (-not $p.HasExited) { $alive += "$k=$($p.Id)" } } catch {} }
    }
    $gwFree = Test-LoopbackPortFree $GwPort
    $seedFree = Test-LoopbackPortFree $SeedPort
    $cleanupLines = @(
        "owned_alive=$($alive.Count) $(($alive -join ','))",
        "gw_pid=$($procs.gw.Id) gw_alive=$(if ($procs.gw) { -not $procs.gw.HasExited } else { $false })",
        "seed_pid=$($procs.seed.Id) seed_alive=$(if ($procs.seed) { -not $procs.seed.HasExited } else { $false })",
        "sse_pid=$($procs.sse.Id) sse_alive=$(if ($procs.sse) { -not $procs.sse.HasExited } else { $false })",
        "port_$GwPort=free:$gwFree",
        "port_$SeedPort=free:$seedFree"
    )
    $cleanupLines | Set-Content -Path (Join-Path $runDir 'cleanup.txt') -Encoding utf8
    Step 'cleanup-zero-residue' ($alive.Count -eq 0 -and $gwFree -and $seedFree) "alive=$($alive.Count) portsFree=$gwFree/$seedFree"
    $verdict = if ($fails -eq 0) { 'CHB-FINISH-CHECK=OK' } else { "CHB-FINISH-CHECK=FAIL fails=$fails" }
    Write-Host $verdict
    Add-Content -Path $resultLog -Value $verdict -Encoding utf8
    Write-Host "EVIDENCE_DIR=$runDir"
    if ($fails -ne 0) { exit 1 }
}
exit 0
