$ErrorActionPreference = 'Stop'
$T = 'token:a1b2c3d4e5f60718293a4b5c6d7e8f90'
function Rpc($m, $p) {
    $o = @{ jsonrpc = '2.0'; id = 'x'; method = $m; params = $p } | ConvertTo-Json -Compress -Depth 8
    try { (Invoke-WebRequest -Uri 'http://127.0.0.1:16800/jsonrpc' -Method POST -Body $o -ContentType 'application/json' -TimeoutSec 8 -UseBasicParsing).Content }
    catch { "ERR $($_.Exception.Message)" }
}
Start-Sleep -Seconds 3
Write-Output ("listen8898=" + ((Get-NetTCPConnection -State Listen | Where-Object { $_.LocalPort -eq 8898 } | Measure-Object).Count))
# drop everything left over so exactly one fresh 0% task is running
$act = Rpc 'aria2.tellActive' @($T, @('gid'))
Write-Output ("active-before: " + $act)
foreach ($m in [regex]::Matches($act, '"gid":"([0-9a-f]{16})"')) {
    Write-Output ("remove " + $m.Groups[1].Value + ": " + (Rpc 'aria2.remove' @($T, $m.Groups[1].Value)))
}
Start-Sleep -Seconds 1
$opts = @{
    dir                         = 'C:\Users\ZhenAn\AppData\Local\Temp\xdseed6'
    split                       = '1'
    'max-connection-per-server' = '1'
}
Write-Output ("add: " + (Rpc 'aria2.addUri' @($T, @('http://127.0.0.1:8898/big2.bin'), $opts)))
Start-Sleep -Seconds 5
1..4 | ForEach-Object {
    Write-Output ("t{0}: {1}" -f $_, (Rpc 'aria2.tellActive' @($T, @('gid', 'completedLength', 'downloadSpeed', 'status', 'files'))))
    Start-Sleep -Seconds 3
}
