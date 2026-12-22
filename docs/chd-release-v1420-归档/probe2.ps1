$ev='\\tsclient\B\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\docs\chd-release-v1420'
function L([string]$s){ Add-Content (Join-Path $ev 'probe2-out.txt') $s -Encoding UTF8 }
"=== PROBE2 START $(Get-Date -Format o) ===" | Set-Content (Join-Path $ev 'probe2-out.txt') -Encoding UTF8
L ("ROUTE-BELOW")
Get-NetRoute -DestinationPrefix 0.0.0.0/0 | Format-Table -AutoSize ifIndex,DestinationPrefix,NextHop,RouteMetric | Out-String | ForEach-Object { L $_.TrimEnd() }
L ("PSVERSION=" + $PSVersionTable.PSVersion.ToString())
L ("USERNAME=" + $env:USERNAME + " MACHINE=" + $env:COMPUTERNAME)
L ("--- tools ---")
foreach($c in 'python','py','git','ssh','scp','curl','tar','icacls','xd-tools'){
  $cmd = Get-Command $c -ErrorAction SilentlyContinue
  if($cmd){ L ("TOOL $c => " + $cmd.Source) } else { L ("TOOL $c => MISSING") }
}
L ("--- paths ---")
foreach($p in 'C:\Users\xmmaster\XDownload','C:\Users\xmmaster\XD-2of9','P:\Program Files (x86)\EasySSH\keys\id_ed25519_easyssh','C:\Users\ZhenAn\.dsh\dsh-runtimes\dsh-primary-runtime\dependencies\python\python.exe','B:\tools\EasyRDP\vcpkg\downloads\tools\git-2.56.0.windows.4-windows\cmd\git.exe','\\tsclient\B\'){
  L ("PATH " + $p + " => " + (Test-Path $p))
}
L ("--- python candidates ---")
foreach($p in 'C:\Python*\python.exe','C:\Program Files\Python*\python.exe'){
  Get-Item $p -ErrorAction SilentlyContinue | ForEach-Object { L ("PYCAND " + $_.FullName) }
}
L ("--- XDownload processes ---")
$p = @(Get-Process -Name XDownload* -ErrorAction SilentlyContinue)
L ("PROC-COUNT=" + $p.Count)
L ("--- mstsc/rdp session ---")
L ("RDPCOUNT=" + @((quser) -join ';'))
"=== PROBE2 END ===" | Add-Content (Join-Path $ev 'probe2-out.txt') -Encoding UTF8
