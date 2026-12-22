$ErrorActionPreference='Continue'
$ev='X:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\docs\chd-smoke-20261213'
$log=Join-Path $ev 'cleanup1.txt'
Set-Content $log "=== CH-D cleanup $(Get-Date -Format 'yyyy-MM-dd HH:mm:ss') ==="
function L([string]$s){ Add-Content $log $s }
$procs = @(Get-Process -Name 'XDownload*','xdownload*' -ErrorAction SilentlyContinue)
L ('PROC-COUNT=' + $procs.Count)
foreach($p in $procs){ L ('STOP PID=' + $p.Id + ' PATH=' + $p.Path); Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue }
Remove-Item (Join-Path $env:TEMP 'xd-smoke-*') -Recurse -Force -ErrorAction SilentlyContinue
$left = @(Get-ChildItem (Join-Path $env:TEMP 'xd-smoke-*') -ErrorAction SilentlyContinue)
L ('TEMP-LEFTOVER=' + $left.Count)
$after = @(Get-Process -Name 'XDownload*','xdownload*' -ErrorAction SilentlyContinue)
L ('PROC-AFTER=' + $after.Count)
'net use X: /delete /y | Out-Null' | Out-Null
net use X: /delete /y 2>&1 | Out-String | ForEach-Object { L ('XMAP=' + $_) }
L '== END =='
'done'
