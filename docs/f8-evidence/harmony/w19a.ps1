$ErrorActionPreference='Continue'
$dev='192.168.200.218:39957'
$hdc='C:\Program Files\Huawei\DevEco Studio\sdk\default\openharmony\toolchains\hdc.exe'
$E='B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\docs\f8-evidence\harmony'
$hap='B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\harmony\entry\build\default\outputs\default\entry-default-signed.hap'
$tok='a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6'
$pf = Join-Path $E 'w19-preflight.txt'
$L=@()
$L += "== w19 preflight $(Get-Date -Format 'yyyy-MM-dd HH:mm:ss') dev=$dev =="
$L += "--- [1] netstat -ano | findstr :16800 ---"
$L += (& cmd /c "netstat -ano | findstr :16800" 2>&1)
$L += "--- [2] hdc -t $dev fport ls ---"
$L += (& $hdc -t $dev fport ls 2>&1)
$L += "--- [3] aria2.getGlobalStat with token a1b2..f6 (expect HTTP 200) ---"
$o=@{jsonrpc='2.0';id='pre';method='aria2.getGlobalStat';params=@()}
try{
  $r=Invoke-WebRequest 'http://127.0.0.1:16800/jsonrpc' -Method Post -Body ($o|ConvertTo-Json -Depth 6 -Compress) -ContentType 'application/json' -Headers @{Authorization="Bearer $tok"} -UseBasicParsing -TimeoutSec 10
  $L += "HTTP=" + $r.StatusCode
  $L += $r.Content
}catch{
  $L += "ERR=" + $_.Exception.Message
  if($_.Exception.Response){ $L += "STATUS=" + [int]$_.Exception.Response.StatusCode }
}
$L += "--- [4] hap ---"
$i=Get-Item $hap
$L += ("{0} bytes  {1}  sha256={2}" -f $i.Length,$i.LastWriteTime.ToString('s'),(Get-FileHash $hap -Algorithm SHA256).Hash)
$L | Set-Content -Path $pf -Encoding UTF8
Get-Content $pf

"=== rport ==="
& $hdc -t $dev rport tcp:16800 tcp:16800 2>&1
& $hdc -t $dev fport ls 2>&1

"=== install ==="
& $hdc -t $dev install -r $hap 2>&1

"=== bm dump version ==="
$d = & $hdc -t $dev shell "bm dump -n cn.xdownload.mobile" 2>&1
$d | Set-Content -Path (Join-Path $E 'w19-bmdump-raw.txt') -Encoding UTF8
$v = $d | Select-String -Pattern 'version' -CaseSensitive:$false
$v | Set-Content -Path (Join-Path $E 'w19-version.txt') -Encoding UTF8
$v | ForEach-Object { $_.Line.Trim() }
"COUNT=" + @($v).Count
