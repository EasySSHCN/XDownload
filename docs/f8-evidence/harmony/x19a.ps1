$ErrorActionPreference='Continue'
$dev='192.168.200.218:39957'
$hdc='C:\Program Files\Huawei\DevEco Studio\sdk\default\openharmony\toolchains\hdc.exe'
$E='B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\docs\f8-evidence\harmony'
$hap='B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\harmony\entry\build\default\outputs\default\entry-default-signed.hap'
$tok=(Get-Content "$env:APPDATA\XDownload\rpc.token" -Raw).Trim()
function Log($m){ Write-Output ("[{0}] {1}" -f (Get-Date -Format 'HH:mm:ss'), $m) }
function Sh($c){ return (& $hdc -t $dev shell $c 2>&1 | Out-String).Trim() }

$L=@(); $ok=$true
$L += "== x19 preflight $(Get-Date -Format 'yyyy-MM-dd HH:mm:ss') dev=$dev =="
$L += "--- [1] cmd /c `"netstat -ano | findstr :16800`" ---"
$n1=(& cmd /c "netstat -ano | findstr :16800" 2>&1)
$L += $n1
$p1 = ($n1 | Out-String) -match 'LISTENING'
$L += ("[1] RESULT=" + $(if($p1){'PASS (LISTENING)'}else{'FAIL'}))
if(-not $p1){ $ok=$false }

$L += "--- [2] hdc -t $dev fport ls ---"
$f0=(& $hdc -t $dev fport ls 2>&1)
$L += $f0
$p2 = ($f0 -ne $null)
$L += ("[2] RESULT=" + $(if($p2){'OK (readable)'}else{'FAIL'}))
if(-not $p2){ $ok=$false }

$L += "--- [3] aria2.getGlobalStat with FILE token (first8=" + $tok.Substring(0,8) + ", len=" + $tok.Length + ") ---"
$p3=$false; $code=''
$o=@{jsonrpc='2.0';id='x19pre';method='aria2.getGlobalStat';params=@()}
try{
  $r=Invoke-WebRequest 'http://127.0.0.1:16800/jsonrpc' -Method Post -Body ($o|ConvertTo-Json -Depth 6 -Compress) -ContentType 'application/json' -Headers @{Authorization="Bearer $tok"} -UseBasicParsing -TimeoutSec 10
  $code=[int]$r.StatusCode; $L += ("HTTP=" + $code); $L += $r.Content
  $p3 = ($code -eq 200 -and $r.Content -match '"result"')
}catch{
  $L += ("ERR=" + $_.Exception.Message)
  if($_.Exception.Response){ $code=[int]$_.Exception.Response.StatusCode; $L += ("HTTP=" + $code) }
}
$L += ("[3] RESULT=" + $(if($p3){'PASS (HTTP 200 + result)'}else{'FAIL'}))
if(-not $p3){ $ok=$false }

$L += "--- [4] hap ---"
$i=Get-Item $hap
$sha=(Get-FileHash $hap -Algorithm SHA256).Hash
$L += ("size={0} mtime={1} sha256={2}" -f $i.Length,$i.LastWriteTime.ToString('s'),$sha)
$p4 = ($i.Length -eq 402817 -and $sha -like '19F74B4C*')
$L += ("[4] RESULT=" + $(if($p4){'PASS (402817 / 19f74b4c...)'}else{'FAIL'}))
if(-not $p4){ $ok=$false }
$L += ("PREFLIGHT=" + $(if($ok){'PASS'}else{'FAIL'}))
$L | Set-Content -Path (Join-Path $E 'x19-preflight.txt') -Encoding UTF8
$L | ForEach-Object { Log $_ }
if(-not $ok){ Log 'ABORT: preflight FAIL'; exit 3 }

Log "=== rport ==="
Log (((& $hdc -t $dev rport tcp:16800 tcp:16800 2>&1) | Out-String).Trim())
Log ("fport ls: " + ((& $hdc -t $dev fport ls 2>&1 | Out-String).Trim()))

Log "=== install -r ==="
$ins=(& $hdc -t $dev install -r $hap 2>&1 | Out-String).Trim()
$ins | Set-Content (Join-Path $E 'x19-install.txt') -Encoding UTF8
Log $ins

Log "=== bm dump version ==="
$d=(& $hdc -t $dev shell "bm dump -n cn.xdownload.mobile" 2>&1 | Out-String)
$d | Set-Content (Join-Path $E 'x19-bmdump-raw.txt') -Encoding UTF8
$v=@($d -split "`r?`n" | Where-Object { $_ -match 'versionName|versionCode' })
$v | Set-Content (Join-Path $E 'x19-version.txt') -Encoding UTF8
$v | ForEach-Object { Log ("VER: " + $_.Trim()) }
$vn = @($v | Where-Object { $_ -match '"versionName":\s*"1\.4\.19"' }).Count
$vc = @($v | Where-Object { $_ -match '"versionCode":\s*1041900' }).Count
Log ("VERSION-CHECK 1.4.19 hits=$vn 1041900 hits=$vc")
