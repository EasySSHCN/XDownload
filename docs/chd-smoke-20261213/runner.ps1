$ErrorActionPreference='Continue'
$root='C:\Users\xmmaster\XD-2of9'
$ev='X:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\docs\chd-smoke-20261213'
$log=Join-Path $ev 'smoke-run2.txt'
Set-Content $log "=== CH-D smoke-run1 $(Get-Date -Format 'yyyy-MM-dd HH:mm:ss') ==="
function L([string]$s){ Add-Content $log $s }
Set-Location $root
L '== PROC SNAPSHOT BEFORE =='
L ((Get-Process -Name 'XDownload*','xdownload*' -ErrorAction SilentlyContinue | Format-Table Id,ProcessName,Path -AutoSize | Out-String))
$exe=Join-Path $root 'dist\v1.4.19\XDownload-1.4.19-portable.exe'
L '== ARTIFACT BINDING =='
L ('SHA256=' + (Get-FileHash $exe -Algorithm SHA256).Hash)
L ('LENGTH=' + (Get-Item $exe).Length)
L '== SMOKE RUN =='
$out = & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $root 'scripts\smoke-gate.ps1') -Version 1.4.19 -AllowRunOnThisMachine *>&1
$outText = ($out | Out-String)
$outText
Add-Content $log $outText
$ec = $LASTEXITCODE
L '== CRITERIA =='
L ('EXIT=' + $ec)
$passHit = ($outText -split "`n" | Select-String -SimpleMatch 'SMOKE-RESULT=PASS').Count
$failHit = ($outText -split "`n" | Select-String -SimpleMatch 'SMOKE-RESULT=FAIL').Count
$passLine = (($outText -split "`n" | Select-String -SimpleMatch 'SMOKE-RESULT=PASS') | Select-Object -First 1).ToString().Trim()
L ('PASSCOUNT=' + $passHit)
L ('PASSLINE=' + $passLine)
L ('FAILCOUNT=' + $failHit)
$global:LASTEXITCODE = 0
Start-Sleep -Seconds 2
L '== PROC SNAPSHOT AFTER =='
L ((Get-Process -Name 'XDownload*','xdownload*' -ErrorAction SilentlyContinue | Format-Table Id,ProcessName,Path -AutoSize | Out-String))
L '== TEMP xd-smoke LEFTOVER =='
L ((Get-ChildItem (Join-Path $env:TEMP 'xd-smoke-*') -ErrorAction SilentlyContinue | Format-Table Name -AutoSize | Out-String))
L '== END =='
'runner done'

