# thr-gate.ps1 - single-task throughput gate (MB/min) for handbook 1.2 "single task >= 500 MB/min (gigabit LAN)".
#
# WHY THIS GATE HAS THREE STATES (read before trusting any number):
#   The handbook target is defined for a GIGABIT LAN loop. This script runs on loopback by
#   default, and loopback is NOT a gigabit LAN: it has no NIC, no switch, no MTU/RTT, and the
#   client/server share one CPU. So the measured value is an UPPER BOUND of what the engine can
#   reach, not evidence for the DoD. The script therefore prints the real number and refuses to
#   grade it: THR=UNVERIFIED(env) unless the operator explicitly declares a real LAN run
#   (-EnvClass gigabit). UNVERIFIED is neither PASS nor FAIL - see handbook 13 "UNVERIFIED 边界".
#
# Exit codes (CI contract):
#   THR-GATE=PASS        exit 0   - EnvClass=gigabit and value >= limit
#   THR-GATE=FAIL        exit 1   - real failure (addUri/complete/timeout) OR EnvClass=gigabit and value < limit
#   THR-GATE=UNVERIFIED  exit 0   - value measured, environment does not satisfy the DoD (loopback)
#   Grep for the exact string "THR-GATE=" and the per-run line "THR mb_per_min=".
#
# What it does:
#   1) builds a throwaway engine exe into a temp dir (dist/ and releases/ untouched)
#   2) creates a 64 MiB random file in the temp dir and serves it on 127.0.0.1
#      default server = tiny Go net/http FileServer (Range/206 capable, so the engine can really
#      split the file into parallel segments); -ServerMode python falls back to
#      "python -m http.server", which does NOT honor Range -> single stream, lower bound only
#   3) starts the engine: -headless -portable -rpc-port <free>, APPDATA redirected to temp,
#      token from the FILE <tmp>\config\rpc.token
#   4) aria2.addUri -> aria2.tellStatus polling to "complete" (or -TimeoutSec, default 120 s)
#   5) thr_mb_per_min = bytes / 1MB / (elapsed_seconds / 60)
#   6) kills ONLY its own engine/server PIDs, then removes the temp dir (retried, Windows locks)
#
# Self test: -NegativeSelfTest corrupts the token on purpose; addUri must be rejected (-32600)
#   and the gate MUST end in THR-GATE=FAIL with exit 1. Default off.
#
# ==== 红线与本机闸（LB 2026-12-13 21:41，最高优先级）====
# 红线：禁止在本机运行被测产品的 Windows 端可执行文件（XDownload*.exe / xd-tools.exe / 任何 build 出的 exe）。
# 本机闸默认拒绝：不传 -AllowRunOnThisMachine 时，本脚本【不做 go build -o、不起 exe、不做吞吐测量】，
#   直接打印 THR-GATE=UNVERIFIED(本机禁跑Windows端) 并以退出码 0 结束（"待环境"，与 PASS 可区分；
#   注意这与既有 THR-GATE=UNVERIFIED(env-not-satisfied) 是两种不同原因，机读串不同）。
# 传 -AllowRunOnThisMachine 才走原行为（会 build 并启动被测 exe = 违反红线），且输出 WARN 一行；仅限
#   CH-D（Win Server 2016 192.168.200.26，走审批）或 LB 明确授权的场景。
# 替代路径：① go test ./...；② 静态校验（体积/SHA256）；③ CH-D 上带 -AllowRunOnThisMachine -EnvClass gigabit；
#   ④ 线上 HTTP 回读。
param(
  [string]$Repo = '',
  [int]$Port = 0,
  [ValidateSet('go', 'python', 'auto')][string]$ServerMode = 'go',
  [int]$SizeMB = 64,
  [double]$LimitMBPerMin = 500,
  [int]$TimeoutSec = 120,
  [ValidateSet('loopback', 'gigabit')][string]$EnvClass = 'loopback',
  [switch]$NegativeSelfTest,
  [switch]$KeepTemp,
  [switch]$AllowRunOnThisMachine   # 默认拒绝：不传则本机禁跑被测 Windows exe
)
$ErrorActionPreference = 'Stop'

# ---- 本机闸（默认拒绝）：起 exe 段整段拦掉，任何 build/进程/token 读取都不发生 ----
if (-not $AllowRunOnThisMachine) {
  Write-Output 'THR localrun=DENIED(本机禁跑Windows端) payload=skipped build=skipped process=skipped'
  Write-Output 'THR-GATE=UNVERIFIED(本机禁跑Windows端)'
  Write-Output 'THR 替代路径: ① go test ./...；② 静态校验 体积/SHA256；③ CH-D 上带 -AllowRunOnThisMachine -EnvClass gigabit；④ 线上 HTTP 回读'
  exit 0
}
Write-Output 'WARN: 本机运行违反 LB 2026-12-13 21:41 红线，仅在 CH-D/LB 授权场景使用'

if (-not $Repo) { $Repo = Split-Path -Parent $PSScriptRoot }
$script:gateFail = $false
$script:err = ''
$script:url = ''

function Trunc([string]$s, [int]$n = 200) {
  if ($null -eq $s) { return '' }
  $s = $s.Trim()
  if ($s.Length -le $n) { return $s }
  return $s.Substring(0, $n)
}

function Get-FreePort([int]$min = 20000, [int]$max = 45000) {
  for ($i = 0; $i -lt 80; $i++) {
    $cand = Get-Random -Minimum $min -Maximum $max
    $sk = New-Object System.Net.Sockets.Socket([System.Net.Sockets.AddressFamily]::InterNetwork, [System.Net.Sockets.SocketType]::Stream, [System.Net.Sockets.ProtocolType]::Tcp)
    try {
      $sk.Bind((New-Object System.Net.IPEndPoint([System.Net.IPAddress]::Loopback, $cand)))
      $sk.Close()
      return $cand
    } catch {
      try { $sk.Close() } catch {}
    }
  }
  throw 'no free loopback port found'
}

# params JSON is composed by helpers below: aria2 wire format needs params[0] to be an ARRAY
# of uris ([[uri,...],{opts}]) and PowerShell array literals flatten nested arrays.
function Invoke-Rpc {
  param([string]$Method, [string]$ParamJson, [string]$Token)
  $payload = '{"jsonrpc":"2.0","id":"1","method":"' + $Method + '","params":' + $ParamJson + '}'
  $bytes = [System.Text.Encoding]::UTF8.GetBytes($payload)
  $req = [System.Net.HttpWebRequest]::Create($script:url)
  $req.Method = 'POST'
  $req.ContentType = 'application/json'
  $req.Timeout = 20000
  $req.ReadWriteTimeout = 20000
  $req.Proxy = $null
  if ($Token) { $req.Headers['Authorization'] = "Bearer $Token" }
  $code = 0
  $text = ''
  try {
    $rs = $req.GetRequestStream()
    $rs.Write($bytes, 0, $bytes.Length)
    $rs.Close()
    $resp = $req.GetResponse()
    $sr = New-Object System.IO.StreamReader($resp.GetResponseStream(), [System.Text.Encoding]::UTF8)
    $text = $sr.ReadToEnd()
    $code = [int]$resp.StatusCode
    $sr.Close()
    $resp.Close()
  } catch [System.Net.WebException] {
    $we = $_.Exception
    if ($we.Response) {
      $code = [int]$we.Response.StatusCode
      try {
        $sr2 = New-Object System.IO.StreamReader($we.Response.GetResponseStream(), [System.Text.Encoding]::UTF8)
        $text = $sr2.ReadToEnd()
        $sr2.Close()
        $we.Response.Close()
      } catch {}
    }
    if (-not $text) { $text = 'TRANSPORT-ERR ' + $we.Message }
  } catch {
    $text = 'TRANSPORT-ERR ' + $_.Exception.Message
  }
  $j = $null
  try { $j = $text | ConvertFrom-Json } catch {}
  return [pscustomobject]@{ http = $code; text = $text; json = $j }
}

function New-AddUriParams([string]$url, [string]$dir, [string]$out) {
  $uris = ConvertTo-Json -InputObject @($url) -Compress
  $opts = ConvertTo-Json -InputObject @{ dir = $dir; out = $out } -Compress
  return '[' + $uris + ',' + $opts + ']'
}

function New-GidParams([string]$gid) {
  return '["' + $gid + '"]'
}

function Wait-Http([string]$u, [int]$sec) {
  $deadline = (Get-Date).AddSeconds($sec)
  while ((Get-Date) -lt $deadline) {
    $req = [System.Net.HttpWebRequest]::Create($u)
    $req.Method = 'HEAD'
    $req.Proxy = $null
    $req.Timeout = 3000
    try {
      $r = $req.GetResponse()
      $c = [int]$r.StatusCode
      $r.Close()
      if ($c -eq 200) { return $true }
    } catch {}
    Start-Sleep -Milliseconds 100
  }
  return $false
}

function Get-PortListening([int]$p) {
  $sk = New-Object System.Net.Sockets.Socket([System.Net.Sockets.AddressFamily]::InterNetwork, [System.Net.Sockets.SocketType]::Stream, [System.Net.Sockets.ProtocolType]::Tcp)
  $ep = New-Object System.Net.IPEndPoint([System.Net.IPAddress]::Loopback, $p)
  try { $sk.Connect($ep); return $true } catch { return $false } finally { try { $sk.Close() } catch {} }
}

# kill ONLY our own PID tree - never a process-name sweep (other sessions share this desktop).
function Stop-OwnedProcess($proc) {
  if ($null -eq $proc) { return }
  try { if (-not $proc.HasExited) { $proc.Kill() } } catch {}
  try { $proc.WaitForExit(5000) | Out-Null } catch {}
  if ($proc.Id -gt 0) { try { & taskkill /PID $proc.Id /T /F 2>&1 | Out-Null } catch {} }
}

# Windows keeps handles on a just-killed process (exe scan, BT db, part file), so retry generously
# and clear the read-only attribute that Remove-Item -Force still refuses on some volumes.
function Remove-TempDir([string]$dir) {
  for ($i = 0; $i -lt 40; $i++) {
    if (-not (Test-Path -LiteralPath $dir)) { return $true }
    try { Get-ChildItem -LiteralPath $dir -Recurse -Force -ErrorAction SilentlyContinue | ForEach-Object { try { $_.Attributes = 'Normal' } catch {} } } catch {}
    try {
      Remove-Item -LiteralPath $dir -Recurse -Force -ErrorAction Stop
      return $true
    } catch {
      $script:cleanErr = $_.Exception.Message
      if ($i % 10 -eq 9) { Start-Sleep -Seconds 1 } else { Start-Sleep -Milliseconds 250 }
    }
  }
  return (-not (Test-Path -LiteralPath $dir))
}

$GO_SERVER = @'
package main

import (
	"net/http"
	"os"
)

func main() {
	root, port := os.Args[1], os.Args[2]
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.Dir(root)))
	if err := http.ListenAndServe("127.0.0.1:"+port, mux); err != nil {
		os.Exit(1)
	}
}
'@

$t = Join-Path $env:TEMP ('xd-thr-' + [guid]::NewGuid().ToString('N'))
$appdata = Join-Path $t 'appdata'
$dlDir = Join-Path $t 'dl'
$srvRoot = Join-Path $t 'srv'
$exe = Join-Path $t 'XDownload-portable.exe'
$tokFile = Join-Path $t 'config\rpc.token'
$sampleName = 'thr-' + $SizeMB + 'mb.bin'
$samplePath = Join-Path $srvRoot $sampleName
$payloadBytes = [int64]$SizeMB * 1MB

$engine = $null
$server = $null
$srvModeUsed = ''
$verdict = ''
$thrValue = 0.0
$elapsedS = 0.0
$doneBytes = 0

try {
  New-Item -ItemType Directory -Path $t -Force | Out-Null
  New-Item -ItemType Directory -Path $appdata -Force | Out-Null
  New-Item -ItemType Directory -Path $dlDir -Force | Out-Null
  New-Item -ItemType Directory -Path $srvRoot -Force | Out-Null

  # 64 MiB random payload (random so an OS/file cache cannot turn this into a memcpy of zeros)
  $fs = [System.IO.File]::Create($samplePath)
  try {
    $rnd = New-Object System.Random 20261213
    $chunk = New-Object byte[] (1MB)
    for ($i = 0; $i -lt $SizeMB; $i++) {
      $rnd.NextBytes($chunk)
      $fs.Write($chunk, 0, $chunk.Length)
    }
  } finally { $fs.Close() }
  $madeLen = (Get-Item -LiteralPath $samplePath).Length
  Write-Output ("THR payload=PASS path={0} bytes={1}" -f $samplePath, $madeLen)

  # ---- build throwaway engine exe (never overwrites dist/ or releases/) ----
  Push-Location $Repo
  $env:CGO_ENABLED = '0'
  $buildOut = & go build -o $exe ./cmd/XDownload 2>&1
  $buildExit = $LASTEXITCODE
  $LASTEXITCODE = 0
  Pop-Location
  if ($buildExit -ne 0 -or -not (Test-Path $exe)) {
    Write-Output ("THR build=FAIL exit={0} raw={1}" -f $buildExit, (Trunc (($buildOut | Out-String))))
    throw 'build-failed'
  }
  Write-Output ("THR build=PASS exe={0} bytes={1}" -f $exe, (Get-Item $exe).Length)

  # ---- local file server ----
  $srvPort = Get-FreePort 18000 28000
  $pyCmd = Get-Command python -ErrorAction SilentlyContinue
  $useGo = $false
  if ($ServerMode -eq 'go') { $useGo = $true }
  elseif ($ServerMode -eq 'python' -and -not $pyCmd) { throw 'python-not-found' }
  elseif ($ServerMode -eq 'auto' -and -not $pyCmd) { $useGo = $true }

  if ($useGo) {
    $srvSrc = Join-Path $t 'filesrv'
    New-Item -ItemType Directory -Path $srvSrc -Force | Out-Null
    Set-Content -LiteralPath (Join-Path $srvSrc 'main.go') -Value $GO_SERVER -Encoding ASCII
    # a bare temp dir has no go.mod; give the helper its own module so `go build` never needs the repo or the network
    Set-Content -LiteralPath (Join-Path $srvSrc 'go.mod') -Value ("module filesrv`n`ngo 1.21`n") -Encoding ASCII
    $srvExe = Join-Path $t 'filesrv.exe'
    Push-Location $srvSrc
    $env:CGO_ENABLED = '0'
    $gOut = & go build -o $srvExe . 2>&1
    $gExit = $LASTEXITCODE
    $LASTEXITCODE = 0
    Pop-Location
    if ($gExit -ne 0 -or -not (Test-Path $srvExe)) { throw ('filesrv-build-failed ' + (Trunc (($gOut | Out-String)))) }
    $server = Start-Process -FilePath $srvExe -ArgumentList @($srvRoot, "$srvPort") -PassThru -WindowStyle Hidden `
      -RedirectStandardOutput (Join-Path $t 'srv-out.log') -RedirectStandardError (Join-Path $t 'srv-err.log')
    $srvModeUsed = 'go-range(Range+206)'
  } else {
    $server = Start-Process -FilePath $pyCmd.Source -ArgumentList @('-m', 'http.server', "$srvPort", '--bind', '127.0.0.1', '--directory', $srvRoot) -PassThru -WindowStyle Hidden `
      -RedirectStandardOutput (Join-Path $t 'srv-out.log') -RedirectStandardError (Join-Path $t 'srv-err.log')
    $srvModeUsed = 'python-http.server(NO-Range,single-stream)'
  }

  $srvUrl = "http://127.0.0.1:$srvPort/$sampleName"
  if (-not (Wait-Http $srvUrl 20)) { throw ("file-server-not-ready mode=$srvModeUsed port=$srvPort") }
  Write-Output ("THR server=PASS mode={0} url={1}" -f $srvModeUsed, $srvUrl)

  # ---- engine ----
  $enginePort = if ($Port -gt 0) { $Port } else { Get-FreePort 20000 45000 }
  $psi = New-Object System.Diagnostics.ProcessStartInfo
  $psi.FileName = $exe
  $psi.Arguments = "-headless -portable -rpc-port $enginePort"
  $psi.WorkingDirectory = $t
  $psi.UseShellExecute = $false
  $psi.EnvironmentVariables['APPDATA'] = $appdata
  $engine = [System.Diagnostics.Process]::Start($psi)

  $token = ''
  $deadline = (Get-Date).AddSeconds(45)
  while ((Get-Date) -lt $deadline) {
    if ($engine.HasExited) { break }
    if (Test-Path -LiteralPath $tokFile) {
      $token = (Get-Content -LiteralPath $tokFile -Raw).Trim()
      if ($token.Length -ge 16) { break }
    }
    Start-Sleep -Milliseconds 100
  }
  if ($engine.HasExited) {
    $logP = Join-Path $t 'config\xdownload.log'
    $tail = if (Test-Path $logP) { (Get-Content $logP -Tail 3) -join ' | ' } else { '' }
    throw ("engine-exited code={0} log={1}" -f $engine.ExitCode, (Trunc $tail))
  }
  if ($token.Length -lt 16) { throw ("token-file-missing-or-short path=$tokFile") }

  $found = $false
  $probe = $null
  foreach ($cand in ($enginePort..($enginePort + 9))) {
    if (-not (Get-PortListening $cand)) { continue }
    $script:url = "http://127.0.0.1:$cand/jsonrpc"
    $probe = Invoke-Rpc 'aria2.getGlobalStat' '[]' $token
    if ($probe.json -and -not $probe.json.error) { $found = $true; break }
  }
  if (-not $found) { throw ("rpc-not-ready base_port=$enginePort last_raw=" + (Trunc $probe.text)) }
  Write-Output ("THR engine=PASS url={0} token=file:{1}" -f $script:url, $tokFile)

  $useToken = $token
  if ($NegativeSelfTest) {
    $useToken = 'ffffffff' + $token.Substring(8)
    Write-Output 'THR selftest=negative(mutated-token) prefix=ffffffff...'
  }

  # ---- addUri + measure ----
  $wall = [System.Diagnostics.Stopwatch]::StartNew()
  $r = Invoke-Rpc 'aria2.addUri' (New-AddUriParams $srvUrl $dlDir $sampleName) $useToken
  if ($null -eq $r.json -or $r.json.error) {
    Write-Output ("THR addUri=FAIL raw={0}" -f (Trunc $r.text))
    throw 'step-fail addUri'
  }
  $gid = [string]$r.json.result
  Write-Output ("THR addUri=PASS gid={0}" -f $gid)

  $status = ''
  $ts = $null
  $deadline = (Get-Date).AddSeconds($TimeoutSec)
  while ((Get-Date) -lt $deadline) {
    $ts = Invoke-Rpc 'aria2.tellStatus' (New-GidParams $gid) $useToken
    if ($null -eq $ts.json -or $ts.json.error) { break }
    $status = [string]$ts.json.result.status
    if ($status -eq 'complete' -or $status -eq 'error') { break }
    Start-Sleep -Milliseconds 200
  }
  $wall.Stop()
  $elapsedS = $wall.Elapsed.TotalSeconds

  if ($status -eq 'error') {
    Write-Output ("THR status=error raw={0}" -f (Trunc $ts.text))
    throw 'task-error'
  }
  if ($status -ne 'complete') {
    Write-Output ("THR status=timeout last={0} elapsed_s={1} raw={2}" -f $status, [math]::Round($elapsedS, 2), (Trunc $ts.text))
    throw 'timeout'
  }

  $doneBytes = [int64]$ts.json.result.totalLength
  if ($doneBytes -le 0) { $doneBytes = [int64]$ts.json.result.completedLength }
  if ($doneBytes -le 0) { $doneBytes = $payloadBytes }
  $engineElapsed = [int64]$ts.json.result.elapsed
  if ($elapsedS -le 0) { throw 'elapsed-zero' }

  $thrValue = [math]::Round((($doneBytes / 1MB) / ($elapsedS / 60)), 1)
  Write-Output ("THR status=complete bytes={0} elapsed_s={1} engine_elapsed_s={2}" -f $doneBytes, [math]::Round($elapsedS, 2), $engineElapsed)

  $onDisk = Join-Path $dlDir $sampleName
  $diskLen = if (Test-Path -LiteralPath $onDisk) { (Get-Item -LiteralPath $onDisk).Length } else { -1 }
  Write-Output ("THR file=PASS path={0} bytes={1}" -f $onDisk, $diskLen)

  # ---- verdict ----
  # loopback is NOT the gigabit LAN the DoD talks about: report the number, refuse to grade it.
  if ($EnvClass -eq 'gigabit') {
    $verdict = if ($thrValue -ge $LimitMBPerMin) { 'PASS' } else { 'FAIL' }
  } else {
    $verdict = 'UNVERIFIED'
  }
  Write-Output ("THR mb_per_min={0} limit={1} THR={2}" -f $thrValue, $LimitMBPerMin, $verdict)
  # transparency: the engine's own elapsed (download phase only) vs our wall clock (addUri -> complete,
  # includes probe + merge + hash verify + 200 ms polling). Both are printed; the gate grades on wall.
  if ($engineElapsed -gt 0) {
    $engThr = [math]::Round((($doneBytes / 1MB) / ($engineElapsed / 60.0)), 1)
    Write-Output ("THR mb_per_min_engine={0} engine_elapsed_s={1} mb_per_min_wall={2} wall_elapsed_s={3}" -f $engThr, $engineElapsed, $thrValue, [math]::Round($elapsedS, 2))
  }
  if ($EnvClass -ne 'gigabit') {
    Write-Output ("THR note=env_class=loopback -> loopback is not a gigabit LAN; value is an informational upper bound, not DoD evidence (re-run with -EnvClass gigabit on a real LAN to grade)")
  } else {
    Write-Output ("THR note=env_class=gigabit -> graded against limit {0} MB/min" -f $LimitMBPerMin)
  }
} catch {
  if (-not $script:err) { $script:err = $_.Exception.Message }
  $script:gateFail = $true
} finally {
  Stop-OwnedProcess $engine
  Stop-OwnedProcess $server
  if ($script:gateFail -and (Test-Path -LiteralPath (Join-Path $t 'config\xdownload.log'))) {
    (Get-Content -LiteralPath (Join-Path $t 'config\xdownload.log') -Tail 4) | ForEach-Object { Write-Output ("THR log=" + (Trunc $_ 200)) }
  }
  if ($KeepTemp) {
    Write-Output ("THR temp=kept path=" + $t)
  } else {
    $cleaned = Remove-TempDir $t
    if ($cleaned) { Write-Output ("THR temp=cleaned:{0} path={1}" -f $cleaned, $t) } else { Write-Output ("THR temp=cleaned:{0} path={1} err={2}" -f $cleaned, $t, (Trunc $script:cleanErr 120)) }
  }
}

if ($script:gateFail) {
  Write-Output ("THR-GATE=FAIL reason=" + (Trunc $script:err 200))
  exit 1
}
if ($verdict -eq 'PASS') {
  Write-Output ("THR-GATE=PASS mb_per_min={0} limit={1}" -f $thrValue, $LimitMBPerMin)
  exit 0
}
if ($verdict -eq 'FAIL') {
  Write-Output ("THR-GATE=FAIL reason=below-limit mb_per_min={0} limit={1} env_class=gigabit" -f $thrValue, $LimitMBPerMin)
  exit 1
}
Write-Output ("THR-GATE=UNVERIFIED mb_per_min={0} limit={1} reason=env-not-satisfied(loopback)" -f $thrValue, $LimitMBPerMin)
exit 0
