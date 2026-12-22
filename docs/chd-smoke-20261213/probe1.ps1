$ErrorActionPreference='Continue'
$ev='\\tsclient\B\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\docs\chd-smoke-20261213'
$log=Join-Path $ev 'probe1.txt'
function L($s){ Add-Content -Path $log -Value $s -Encoding UTF8 }
Set-Content $log "=== CH-D probe1 $(Get-Date -Format 'yyyy-MM-dd HH:mm:ss') ===" -Encoding UTF8
L '== ROUTE 0.0.0.0/0 =='
L ((Get-NetRoute -DestinationPrefix 0.0.0.0/0 | Format-Table ifIndex,DestinationPrefix,NextHop,RouteMetric -AutoSize | Out-String))
L '== PUBLIC-NET-ADAPTERS =='
L ((Get-NetAdapter | Where-Object {$_.Status -eq 'Up'} | Format-Table Name,InterfaceDescription,Status -AutoSize | Out-String))
L '== CANDIDATE PATHS =='
foreach($p in 'C:\Users\xmmaster\XDownload','D:\XDownload','C:\XDownload','C:\Users\xmmaster\Desktop\XDownload'){ L ("$p => " + (Test-Path $p)) }
L '== GIT =='
try { L (git --version 2>&1 | Out-String) } catch { L "git: $($_.Exception.Message)" }
L '== WHOAMI/PSVERSION =='
L (whoami)
L ($PSVersionTable.PSVersion.ToString())
L '== TSCLIENT CHECK =='
L ("tsclient B exists => " + (Test-Path '\\tsclient\B\'))
L '== RUNNING XD PROC BEFORE =='
L ((Get-Process -Name 'XDownload*','xdownload*' -ErrorAction SilentlyContinue | Format-Table Id,ProcessName,Path -AutoSize | Out-String))
L '== END probe1 =='
