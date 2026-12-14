# probe-ftp.ps1 - FTP capability probe (build engine into temp -> aria2.addUri ftp:// -> tellStatus).
#
# ==== 红线与本机闸（LB 2026-12-13 21:41，最高优先级）====
# 红线：禁止在本机运行被测产品的 Windows 端可执行文件（XDownload*.exe / xd-tools.exe / 任何 build 出的 exe）。
# 本机闸默认拒绝：不传 -AllowRunOnThisMachine 时，本脚本【不做 go build -o、不起 exe、不读临时 token】，
#   直接打印 FTP-PROBE=UNVERIFIED(本机禁跑Windows端) 并以退出码 0 结束（"待环境"，与 PASS 可区分）。
# 传 -AllowRunOnThisMachine 才走原行为（会 build 并启动被测 exe = 违反红线），且输出 WARN 一行；仅限
#   CH-D（Win Server 2016 192.168.200.26，走审批）或 LB 明确授权的场景。
# 替代路径：① go test ./internal/... 覆盖 ftp scheme 解析；② 静态校验（strings 查 ftp 支持）；
#   ③ CH-D 上带 -AllowRunOnThisMachine 跑真 FTP；④ 线上回读。
param(
  [switch]$AllowRunOnThisMachine   # 默认拒绝：不传则本机禁跑被测 Windows exe
)
$ErrorActionPreference = 'Stop'

# ---- 本机闸（默认拒绝）：build/起进程/读 token 全部不发生 ----
if (-not $AllowRunOnThisMachine) {
  Write-Output 'FTP-PROBE localrun=DENIED(本机禁跑Windows端) build=skipped process=skipped token=skipped'
  Write-Output 'FTP-PROBE=UNVERIFIED(本机禁跑Windows端)'
  Write-Output 'FTP-PROBE 替代路径: ① go test ./internal/...；② 静态校验 strings ftp://；③ CH-D 上带 -AllowRunOnThisMachine；④ 线上回读'
  exit 0
}
Write-Output 'WARN: 本机运行违反 LB 2026-12-13 21:41 红线，仅在 CH-D/LB 授权场景使用'

$repo = '<WORKSPACE>\XDownload'
$t = Join-Path $env:TEMP ('xd-ftp-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $t | Out-Null
$exe = Join-Path $t 'XDownload-probe.exe'
Push-Location $repo
$env:CGO_ENABLED = '0'
go build -o $exe ./cmd/XDownload
$buildExit = $LASTEXITCODE
Pop-Location
Write-Output "BUILD-EXIT=$buildExit"
if ($buildExit -ne 0) { exit 1 }

$psi = New-Object System.Diagnostics.ProcessStartInfo
$psi.FileName = $exe
$psi.Arguments = '-headless -portable -rpc-port 16978'
$psi.WorkingDirectory = $t
$psi.UseShellExecute = $false
$psi.RedirectStandardOutput = $false
$psi.RedirectStandardError = $false
$psi.EnvironmentVariables['APPDATA'] = (Join-Path $t 'appdata')
$p = [System.Diagnostics.Process]::Start($psi)
trap { try { if ($p -and -not $p.HasExited) { $p.Kill() } } catch {}; Write-Output "PROBE-FAIL=$($_.Exception.Message)"; exit 3 }
Start-Sleep -Seconds 4

$tokPath = Join-Path $t 'config\rpc.token'
if (-not (Test-Path $tokPath)) { Write-Output "TOKEN-MISSING=$tokPath"; try { $p.Kill() } catch {}; exit 2 }
$tok = (Get-Content $tokPath -Raw).Trim()
$body = '{"jsonrpc":"2.0","id":"1","method":"aria2.addUri","params":[["ftp://127.0.0.1:2121/probe.bin"]]}'
try {
  $r = (Invoke-WebRequest -Uri 'http://127.0.0.1:16978/jsonrpc' -Method Post -Body $body -ContentType 'application/json' -Headers @{ Authorization = "Bearer $tok" } -UseBasicParsing -TimeoutSec 15).Content
} catch { $r = "HTTP-ERR $($_.Exception.Message)" }
Write-Output "ADDFTP-RESP=$r"
$gid = $null
try { $gid = ($r | ConvertFrom-Json).result } catch {}
if ($gid) {
  Start-Sleep -Seconds 4
  $body2 = '{"jsonrpc":"2.0","id":"2","method":"aria2.tellStatus","params":["' + $gid + '"]}'
  try { $r2 = (Invoke-WebRequest -Uri 'http://127.0.0.1:16978/jsonrpc' -Method Post -Body $body2 -ContentType 'application/json' -Headers @{ Authorization = "Bearer $tok" } -UseBasicParsing -TimeoutSec 15).Content } catch { $r2 = "HTTP-ERR $($_.Exception.Message)" }
  Write-Output "STATUS-RESP=$r2"
}
Start-Sleep -Seconds 2
$log = Join-Path $t 'appdata\xdownload\xdownload.log'
if (Test-Path $log) {
  Get-Content $log -Encoding UTF8 | Where-Object { $_ -match 'ftp|protocol|scheme|error' } | Select-Object -Last 6 | ForEach-Object { "  LOG> $_" }
}
try { if (-not $p.HasExited) { $p.Kill() } } catch {}
Start-Sleep -Milliseconds 500
try { Remove-Item -Recurse -Force $t } catch {}
Write-Output "TMP-CLEANED=$(-not (Test-Path $t))"
