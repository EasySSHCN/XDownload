# aria2-takeover-check.ps1 - OFFLINE proof that an aria2-compatible client can take over the engine.
# This is the executable form of milestone M2 "AriaNg can take over" (handbook 11) - no browser needed.
#
# What it proves (all local, no device, no browser, no network beyond 127.0.0.1):
#   1) a throwaway engine exe is built into a temp dir (dist/ and releases/ are never touched)
#   2) a local file server publishes a 1 MiB test file (python -m http.server by default)
#   3) the engine runs as: -headless -portable -rpc-port <free port>, APPDATA redirected to temp
#   4) EVERY aria2 call uses ONE endpoint + ONE token, token read from the FILE <tmp>\config\rpc.token
#      (portable dataDir = <exeDir>\config, see internal/config/config.go DataDir)
#   5) methods covered: aria2.getGlobalStat / addUri / tellStatus (poll to complete) /
#      tellActive / pause / unpause / remove
#   6) takeover surface assertion: an unauthorized MUTATING call must be rejected with -32600
#
# Markers (machine-readable, one per method, then the final line):
#   TAKEOVER <method>=PASS|FAIL <detail>
#   TAKEOVER=PASS            -> exit 0
#   TAKEOVER=FAIL reason=... -> exit 1
# Failure lines always carry the raw JSON-RPC response text (truncated to 200 chars).
#
# Notes that matter when reading a FAIL:
#   * Reads (aria2.tell* / getGlobalStat) only require a token when --rpc-token is passed
#     explicitly (AUTH-READ-20261202). We use the token FILE, so AuthRead is off and the
#     unauthorized probe therefore targets a mutating method (aria2.addUri).
#   * tellActive only lists running/probing tasks; a 1 MiB loopback download can finish before
#     the first poll. The gate asserts the array shape and reports active_seen=0|1 as detail.
#   * Windows file locks: temp dir removal is retried; only our own PIDs are killed.
#
# Self test: -NegativeSelfTest corrupts the token on purpose. The gate MUST then go
#   TAKEOVER=FAIL (exit 1) - it proves the gate is not vacuous. Default off.
#
# ==== 红线与本机闸（LB 2026-12-13 21:41，最高优先级）====
# 红线：禁止在本机运行被测产品的 Windows 端可执行文件（XDownload*.exe / xd-tools.exe / 任何 build 出的 exe）。
# 本机闸默认拒绝：不传 -AllowRunOnThisMachine 时，本脚本【不做 go build -o、不起 exe、不读临时 token】，
#   直接打印 TAKEOVER=UNVERIFIED(本机禁跑Windows端) 并以退出码 0 结束（"待环境"，与 PASS 可区分）。
# 传 -AllowRunOnThisMachine 才走原行为（会 build 并启动被测 exe = 违反红线），且输出 WARN 一行；仅限
#   CH-D（Win Server 2016 192.168.200.26，走审批）或 LB 明确授权的场景。
# 替代路径：① go test ./internal/rpc/... ./internal/core/bt/...；② 静态校验（strings/体积/SHA256）；
#   ③ CH-D 上带 -AllowRunOnThisMachine 全量跑；④ 线上 HTTP 回读（/jsonrpc 契约）。
param(
  [string]$Repo = '',
  [int]$Port = 0,
  [ValidateSet('auto', 'python', 'go')][string]$ServerMode = 'auto',
  [int]$CompleteTimeoutSec = 90,
  [switch]$NegativeSelfTest,
  [switch]$KeepTemp,
  [switch]$AllowRunOnThisMachine   # 默认拒绝：不传则本机禁跑被测 Windows exe
)
$ErrorActionPreference = 'Stop'

# ---- 本机闸（默认拒绝）：起 exe 段整段拦掉，任何 build/进程/token 读取都不发生 ----
if (-not $AllowRunOnThisMachine) {
  Write-Output 'TAKEOVER localrun=DENIED(本机禁跑Windows端) build=skipped process=skipped token=skipped'
  Write-Output 'TAKEOVER=UNVERIFIED(本机禁跑Windows端)'
  Write-Output 'TAKEOVER 替代路径: ① go test ./internal/rpc/... ./internal/core/bt/...；② 静态校验 strings/体积/SHA256；③ CH-D 上带 -AllowRunOnThisMachine；④ 线上 HTTP 回读'
  exit 0
}
Write-Output 'WARN: 本机运行违反 LB 2026-12-13 21:41 红线，仅在 CH-D/LB 授权场景使用'

if (-not $Repo) { $Repo = Split-Path -Parent $PSScriptRoot }
$script:gateFail = $false
$script:err = ''
$script:url = ''
$dlBytes = 1048576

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

# Invoke-Rpc returns a plain object { http; text; json } - transport problems never throw.
function Invoke-Rpc {
  param([string]$Method, [string]$ParamJson, [string]$Token)
  # params JSON is composed by the helpers below: aria2 wire format needs params[0] to be an
  # ARRAY of uris ([[uri,...],{opts}]) and PowerShell array literals flatten nested arrays.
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

function Report([string]$name, [bool]$ok, [string]$detail) {
  $v = if ($ok) { 'PASS' } else { 'FAIL' }
  Write-Output ("TAKEOVER {0}={1} {2}" -f $name, $v, $detail)
  if (-not $ok) { $script:gateFail = $true }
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

function Stop-OwnedProcess($proc) {
  if ($null -eq $proc) { return }
  try { if (-not $proc.HasExited) { $proc.Kill() } } catch {}
  try { $proc.WaitForExit(5000) | Out-Null } catch {}
  if ($proc.Id -gt 0) {
    try { & taskkill /PID $proc.Id /T /F 2>&1 | Out-Null } catch {}
  }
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

$t = Join-Path $env:TEMP ('xd-takeover-' + [guid]::NewGuid().ToString('N'))
$appdata = Join-Path $t 'appdata'
$dlDir = Join-Path $t 'dl'
$srvRoot = Join-Path $t 'srv'
$exe = Join-Path $t 'XDownload-portable.exe'
$tokFile = Join-Path $t 'config\rpc.token'
$sampleName = 'takeover-1mb.bin'
$samplePath = Join-Path $srvRoot $sampleName

$engine = $null
$server = $null
$srvModeUsed = ''
$srvPort = 0
$enginePort = 0

try {
  New-Item -ItemType Directory -Path $t -Force | Out-Null
  New-Item -ItemType Directory -Path $appdata -Force | Out-Null
  New-Item -ItemType Directory -Path $dlDir -Force | Out-Null
  New-Item -ItemType Directory -Path $srvRoot -Force | Out-Null

  # 1 MiB payload (content is irrelevant for a takeover check; keeps the transfer short)
  $buf = New-Object byte[] $dlBytes
  (New-Object System.Random 20261213).NextBytes($buf)
  [System.IO.File]::WriteAllBytes($samplePath, $buf)

  # ---- build throwaway engine exe (never overwrites dist/ or releases/) ----
  Push-Location $Repo
  $env:CGO_ENABLED = '0'
  $buildOut = & go build -o $exe ./cmd/XDownload 2>&1
  $buildExit = $LASTEXITCODE
  $LASTEXITCODE = 0
  Pop-Location
  if ($buildExit -ne 0 -or -not (Test-Path $exe)) {
    Write-Output ("TAKEOVER build=FAIL exit={0} exe_exists={1}" -f $buildExit, (Test-Path $exe))
    $n = 0
    foreach ($ln in @($buildOut)) {
      $n++
      if ($n -gt 12) { break }
      Write-Output ("TAKEOVER build-line=" + (Trunc ([string]$ln) 240))
    }
    $script:gateFail = $true
    throw 'build-failed'
  }
  Write-Output ("TAKEOVER build=PASS exit=0 exe={0} bytes={1}" -f $exe, (Get-Item $exe).Length)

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
    $srvModeUsed = 'go-range'
  } else {
    $server = Start-Process -FilePath $pyCmd.Source -ArgumentList @('-m', 'http.server', "$srvPort", '--bind', '127.0.0.1', '--directory', $srvRoot) -PassThru -WindowStyle Hidden `
      -RedirectStandardOutput (Join-Path $t 'srv-out.log') -RedirectStandardError (Join-Path $t 'srv-err.log')
    $srvModeUsed = 'python'
  }

  $srvUrl = "http://127.0.0.1:$srvPort/$sampleName"
  if (-not (Wait-Http $srvUrl 20)) { throw ("file-server-not-ready mode=$srvModeUsed port=$srvPort") }
  Write-Output ("TAKEOVER server=PASS mode={0} port={1} url={2}" -f $srvModeUsed, $srvPort, $srvUrl)

  # ---- start engine (headless, portable, temp dataDir via exe location + -portable) ----
  $enginePort = if ($Port -gt 0) { $Port } else { Get-FreePort 20000 45000 }
  $psi = New-Object System.Diagnostics.ProcessStartInfo
  $psi.FileName = $exe
  $psi.Arguments = "-headless -portable -rpc-port $enginePort"
  $psi.WorkingDirectory = $t
  $psi.UseShellExecute = $false
  $psi.EnvironmentVariables['APPDATA'] = $appdata
  $engine = [System.Diagnostics.Process]::Start($psi)

  # token comes from the FILE (portable dataDir), never from --rpc-token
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
  if ($token.Length -lt 16) { throw ("token-file-missing-or-short path=$tokFile len=$($token.Length)") }
  Write-Output ("TAKEOVER token=PASS source=file:{0} len={1} prefix={2}..." -f $tokFile, $token.Length, $token.Substring(0, 4))

  # ---- locate the REAL rpc endpoint (engine retries port..port+9 on bind failure) ----
  $found = $false
  foreach ($cand in ($enginePort..($enginePort + 9))) {
    if (-not (Get-PortListening $cand)) { continue }
    $script:url = "http://127.0.0.1:$cand/jsonrpc"
    $probe = Invoke-Rpc 'aria2.getGlobalStat' '[]' $token
    if ($probe.json -and -not $probe.json.error) { $found = $true; break }
  }
  if (-not $found) { throw ("rpc-not-ready base_port=$enginePort last_raw=" + (Trunc $probe.text)) }
  Write-Output ("TAKEOVER endpoint=PASS url={0}" -f $script:url)

  # negative self test: same flow, corrupted token, gate must go red at the first mutating call
  $useToken = $token
  if ($NegativeSelfTest) {
    $useToken = 'ffffffff' + $token.Substring(8)
    Write-Output "TAKEOVER selftest=negative(mutated-token) prefix=ffffffff..."
  }

  # ---- step 1: getGlobalStat ----
  $r = Invoke-Rpc 'aria2.getGlobalStat' '[]' $useToken
  $ok = ($null -ne $r.json -and $null -eq $r.json.error -and $null -ne $r.json.result)
  $detail = if ($ok) { 'raw=' + (Trunc $r.text 120) } else { 'raw=' + (Trunc $r.text) }
  Report 'getGlobalStat' $ok $detail
  if ($script:gateFail) { throw 'step-fail getGlobalStat' }

  # ---- step 2: unauthorized mutating call must be -32600 ----
  $badToken = 'ffffffff' + $token.Substring(8)
  $rb = Invoke-Rpc 'aria2.addUri' (New-AddUriParams $srvUrl $dlDir 'unauthorized.bin') $badToken
  $codeBad = if ($rb.json -and $rb.json.error) { [int]$rb.json.error.code } else { 0 }
  $ok = ($codeBad -eq -32600)
  $detail = if ($ok) { 'code=-32600 raw=' + (Trunc $rb.text 120) } else { ("code={0} raw={1}" -f $codeBad, (Trunc $rb.text)) }
  Report 'auth_guard' $ok $detail
  if ($script:gateFail) { throw 'step-fail auth_guard' }

  # ---- step 3: addUri (same endpoint, same token) ----
  $r = Invoke-Rpc 'aria2.addUri' (New-AddUriParams $srvUrl $dlDir $sampleName) $useToken
  $ok = ($null -ne $r.json -and $null -eq $r.json.error -and $r.json.result)
  $gid = if ($ok) { [string]$r.json.result } else { '' }
  $detail = if ($ok) { "gid=$gid raw=" + (Trunc $r.text 120) } else { 'raw=' + (Trunc $r.text) }
  Report 'addUri' $ok $detail
  if ($script:gateFail) { throw 'step-fail addUri' }

  # ---- step 4: tellActive (sample while it may still be running) ----
  $shapeOk = $false
  $seen = 0
  $samples = 0
  $items = 0
  $deadline = (Get-Date).AddSeconds(5)
  while ((Get-Date) -lt $deadline) {
    $ta = Invoke-Rpc 'aria2.tellActive' '[]' $useToken
    if ($ta.json -and -not $ta.json.error -and $ta.json.result -is [array]) {
      $shapeOk = $true
      $samples++
      $items = @($ta.json.result).Count
      if (@($ta.json.result | Where-Object { $_.gid -eq $gid }).Count -gt 0) { $seen = 1 }
    } else { $taBad = $ta; break }
    if ($seen -eq 1) { break }
    Start-Sleep -Milliseconds 25
  }
  $detail = ("active_seen={0} samples={1} items={2}" -f $seen, $samples, $items)
  if (-not $shapeOk) { $detail = 'raw=' + (Trunc $taBad.text) }
  Report 'tellActive' $shapeOk $detail
  if ($script:gateFail) { throw 'step-fail tellActive' }

  # ---- step 5: tellStatus poll to complete ----
  $status = ''
  $ts = $null
  $deadline = (Get-Date).AddSeconds($CompleteTimeoutSec)
  while ((Get-Date) -lt $deadline) {
    $ts = Invoke-Rpc 'aria2.tellStatus' (New-GidParams $gid) $useToken
    if ($null -eq $ts.json -or $ts.json.error) { break }
    $status = [string]$ts.json.result.status
    if ($status -eq 'complete' -or $status -eq 'error') { break }
    Start-Sleep -Milliseconds 100
  }
  $ok = ($null -ne $ts.json -and $null -eq $ts.json.error -and $status -eq 'complete')
  if ($ok) {
    $total = [int64]$ts.json.result.totalLength
    $done = [int64]$ts.json.result.completedLength
    $ok = ($total -eq $dlBytes -and $done -eq $dlBytes)
    $detail = ("status={0} total={1} completed={2}" -f $status, $total, $done)
  } else {
    $detail = ("status={0} raw={1}" -f $status, (Trunc $ts.text))
  }
  Report 'tellStatus' $ok $detail
  if ($script:gateFail) { throw 'step-fail tellStatus' }

  # ---- step 6: bytes really landed (same dir we asked for) ----
  $outPath = Join-Path $dlDir $sampleName
  $fileOk = (Test-Path -LiteralPath $outPath) -and ((Get-Item -LiteralPath $outPath).Length -eq $dlBytes)
  $fileLen = if (Test-Path -LiteralPath $outPath) { (Get-Item -LiteralPath $outPath).Length } else { -1 }
  Report 'payload' $fileOk ("path={0} bytes={1}" -f $outPath, $fileLen)
  if ($script:gateFail) { throw 'step-fail payload' }

  # ---- step 7: pause semantics ----
  $r = Invoke-Rpc 'aria2.pause' (New-GidParams $gid) $useToken
  $st = Invoke-Rpc 'aria2.tellStatus' (New-GidParams $gid) $useToken
  $stNow = if ($st.json -and -not $st.json.error) { [string]$st.json.result.status } else { '' }
  $ok = ($r.json -and -not $r.json.error -and $stNow -eq 'paused')
  Report 'pause' $ok ("status={0} raw={1}" -f $stNow, (Trunc $r.text 120))
  if ($script:gateFail) { throw 'step-fail pause' }

  # ---- step 8: unpause semantics (task must leave 'paused') ----
  $r = Invoke-Rpc 'aria2.unpause' (New-GidParams $gid) $useToken
  $ok = ($r.json -and -not $r.json.error)
  $stNow = ''
  $deadline = (Get-Date).AddSeconds(20)
  while ($ok -and (Get-Date) -lt $deadline) {
    $st = Invoke-Rpc 'aria2.tellStatus' (New-GidParams $gid) $useToken
    if ($st.json -and -not $st.json.error) {
      $stNow = [string]$st.json.result.status
      if ($stNow -ne 'paused') { break }
    }
    Start-Sleep -Milliseconds 100
  }
  $ok = ($ok -and $stNow -ne '' -and $stNow -ne 'paused')
  $detail = if ($ok) { "status=$stNow" } else { ("status=$stNow raw=" + (Trunc $r.text)) }
  Report 'unpause' $ok $detail
  if ($script:gateFail) { throw 'step-fail unpause' }

  # ---- step 9: remove semantics (record must be gone afterwards) ----
  $r = Invoke-Rpc 'aria2.remove' (New-GidParams $gid) $useToken
  $rmOk = ($r.json -and -not $r.json.error)
  Start-Sleep -Milliseconds 200
  $st = Invoke-Rpc 'aria2.tellStatus' (New-GidParams $gid) $useToken
  $gone = ($st.json -and $st.json.error -and ([int]$st.json.error.code -ne 0))
  $ok = ($rmOk -and $gone)
  $detail = if ($ok) { "removed=$gid tellStatus=error($($st.json.error.message))" } else { 'raw=' + (Trunc "$($r.text) || $($st.text)") }
  Report 'remove' $ok $detail
  if ($script:gateFail) { throw 'step-fail remove' }

  # ---- takeaway surface summary: every call above used one endpoint + one token ----
  Report 'surface' $true ("one_endpoint=" + $script:url + " one_token=file:" + $tokFile)
} catch {
  if (-not $script:err) { $script:err = $_.Exception.Message }
  if ($script:err -and $script:err -notmatch '^step-fail') {
    Write-Output ("TAKEOVER fatal=FAIL reason=" + (Trunc $script:err))
  }
  $script:gateFail = $true
} finally {
  Stop-OwnedProcess $engine
  Stop-OwnedProcess $server
  if ($script:gateFail -and (Test-Path -LiteralPath (Join-Path $t 'config\xdownload.log'))) {
    (Get-Content -LiteralPath (Join-Path $t 'config\xdownload.log') -Tail 4) | ForEach-Object { Write-Output ("TAKEOVER log=" + (Trunc $_ 200)) }
  }
  if ($KeepTemp) {
    Write-Output ("TAKEOVER temp=kept path=" + $t)
  } else {
    $cleaned = Remove-TempDir $t
    if ($cleaned) { Write-Output ("TAKEOVER temp=cleaned:{0} path={1}" -f $cleaned, $t) } else { Write-Output ("TAKEOVER temp=cleaned:{0} path={1} err={2}" -f $cleaned, $t, (Trunc $script:cleanErr 120)) }
  }
}

if ($script:gateFail) {
  Write-Output ("TAKEOVER=FAIL reason=" + (Trunc $script:err 200))
  exit 1
}
Write-Output 'TAKEOVER=PASS'
exit 0
