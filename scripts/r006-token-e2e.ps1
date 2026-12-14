# R-20261212-006 end-to-end sandbox check (ASCII only).
#
# ==== 红线与本机闸（LB 2026-12-13 21:41，最高优先级）====
# 红线：禁止在本机运行被测产品的 Windows 端可执行文件（XDownload*.exe / xd-tools.exe / 任何 build 出的 exe）。
# 本机闸默认拒绝：不传 -AllowRunOnThisMachine 时，本脚本【不做 go build -o、不起 exe、不读临时 token】，
#   直接打印 R006-E2E=UNVERIFIED(本机禁跑Windows端) 并以退出码 0 结束（"待环境"，与 PASS 可区分）。
# 传 -AllowRunOnThisMachine 才走原行为（会 build 并启动被测 exe = 违反红线），且输出 WARN 一行；仅限
#   CH-D（Win Server 2016 192.168.200.26，走审批）或 LB 明确授权的场景。
# 替代路径：① go test ./internal/config/... ./internal/rpc/...（token_test.go / rpc_401_source_test.go）；
#   ② 静态校验（strings 查 token-source=/token-file= 文案）；③ CH-D 上带 -AllowRunOnThisMachine；④ 线上回读。
param(
  [switch]$AllowRunOnThisMachine   # 默认拒绝：不传则本机禁跑被测 Windows exe
)
$ErrorActionPreference = 'Stop'

# ---- 本机闸（默认拒绝）：build/起进程/读 token 全部不发生 ----
if (-not $AllowRunOnThisMachine) {
  Write-Output 'R006 localrun=DENIED(本机禁跑Windows端) build=skipped process=skipped token=skipped'
  Write-Output 'R006-E2E=UNVERIFIED(本机禁跑Windows端)'
  Write-Output 'R006 替代路径: ① go test ./internal/config/... ./internal/rpc/...；② 静态校验 strings token-source=；③ CH-D 上带 -AllowRunOnThisMachine；④ 线上回读'
  exit 0
}
Write-Output 'WARN: 本机运行违反 LB 2026-12-13 21:41 红线，仅在 CH-D/LB 授权场景使用'

$repo = '<WORKSPACE>\XDownload'
$t = Join-Path $env:TEMP ('xd-r006-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $t | Out-Null
$exe = Join-Path $t 'XDownload-1.4.19-portable.exe'
$appdata = Join-Path $t 'appdata'
$port = 16977

Push-Location $repo
$env:CGO_ENABLED = '0'
go build -o $exe ./cmd/XDownload
$buildExit = $LASTEXITCODE
Pop-Location
Write-Output "BUILD-EXIT=$buildExit"
if ($buildExit -ne 0) { Write-Output "R006-E2E=FAIL(build)"; exit 1 }

$psi = New-Object System.Diagnostics.ProcessStartInfo
$psi.FileName = $exe
$psi.Arguments = "-headless -rpc-port $port"
$psi.WorkingDirectory = $t
$psi.UseShellExecute = $false
$psi.RedirectStandardOutput = $false
$psi.RedirectStandardError = $false
$psi.EnvironmentVariables['APPDATA'] = $appdata
$p = [System.Diagnostics.Process]::Start($psi)

Start-Sleep -Seconds 4
$logPath = Join-Path $appdata 'xdownload\xdownload.log'
$log = if (Test-Path $logPath) { Get-Content $logPath -Raw } else { '' }
$hasSource = $log -match 'token-source='
Write-Output "LOG-token-source=$hasSource"
($log -split "`n" | Where-Object { $_ -match 'token-source=|token-file=' }) | ForEach-Object { "  LOG> $($_.Trim())" }

$primary = Join-Path $t 'config\rpc.token'
$mirror = Join-Path $appdata 'xdownload\rpc.token'
$pOk = Test-Path $primary
$mOk = Test-Path $mirror
$pTok = if ($pOk) { (Get-Content $primary -Raw).Trim() } else { '' }
$mTok = if ($mOk) { (Get-Content $mirror -Raw).Trim() } else { '' }
Write-Output "PRIMARY-EXISTS=$pOk MIRROR-EXISTS=$mOk SAME=$($pTok -eq $mTok) LEN=$($pTok.Length)"

$url = "http://127.0.0.1:$port/jsonrpc"
function Invoke-Rpc([string]$token) {
  $body = '{"jsonrpc":"2.0","id":"1","method":"aria2.purgeDownloadResult","params":[]}'
  try {
    return (Invoke-WebRequest -Uri $url -Method Post -Body $body -ContentType 'application/json' `
      -Headers @{ Authorization = "Bearer $token" } -UseBasicParsing -TimeoutSec 10).Content
  } catch { return "HTTP-ERR $($_.Exception.Message)" }
}

$wrong = Invoke-Rpc 'wrong-token-000000000000000000000000'
Write-Output "WRONG-RESP=$wrong"
$right = Invoke-Rpc $pTok
Write-Output "RIGHT-RESP=$right"

Start-Sleep -Milliseconds 500
$log2 = if (Test-Path $logPath) { Get-Content $logPath -Raw } else { '' }
$has401 = $log2 -match 'RPC 401'
$hasFile = $log2 -match 'token-file='
$hasExpect = $log2 -match 'expect='
Write-Output "LOG-401=$has401 LOG-token-file=$hasFile LOG-expect=$hasExpect"
($log2 -split "`n" | Where-Object { $_ -match 'RPC 401' }) | ForEach-Object { "  LOG> $($_.Trim())" }

$ok = $pOk -and $mOk -and ($pTok -eq $mTok) -and $hasSource -and
      ($wrong -match 'token-source=') -and ($wrong -match '-32600') -and
      ($right -notmatch 'unauthorized') -and $has401 -and $hasExpect
Write-Output "R006-E2E=$(if ($ok) { 'PASS' } else { 'FAIL' })"

try { if (-not $p.HasExited) { $p.Kill() } } catch {}
Start-Sleep -Milliseconds 500
try { Remove-Item -Recurse -Force $t } catch { Write-Output "CLEANUP-WARN=$($_.Exception.Message)" }
Write-Output "TMP-CLEANED=$(-not (Test-Path $t))"
