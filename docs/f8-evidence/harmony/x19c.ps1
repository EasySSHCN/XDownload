$ErrorActionPreference='Continue'
$dev='192.168.200.218:39957'
$hdc='C:\Program Files\Huawei\DevEco Studio\sdk\default\openharmony\toolchains\hdc.exe'
$E='B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\docs\f8-evidence\harmony'
function Log($m){ Write-Output ("[{0}] {1}" -f (Get-Date -Format 'HH:mm:ss'), $m) }
function Sh($c){ return (& $hdc -t $dev shell $c 2>&1 | Out-String).Trim() }
function Rpc($m,$p){ $body='{"jsonrpc":"2.0","id":"x19","method":"'+$m+'","params":'+$p+'}'; $t=(Get-Content "$env:APPDATA\XDownload\rpc.token" -Raw).Trim(); (Invoke-WebRequest 'http://127.0.0.1:16800/jsonrpc' -Method Post -Body $body -ContentType 'application/json' -Headers @{Authorization="Bearer $t"} -UseBasicParsing -TimeoutSec 10).Content }

$L=@()
$L += ("== x19 cleanup " + (Get-Date -Format 'yyyy-MM-dd HH:mm:ss') + " ==")

# 1) record card page position before cleanup
Sh "uitest uiInput keyEvent Home" | Out-Null
Start-Sleep -Milliseconds 1500
$pageInfo=''
for($p=0; $p -le 2; $p++){
  Sh "uitest dumpLayout -p /data/local/tmp/x19-fin-p$p.json" | Out-Null
  $lp = Join-Path $E "x19-fin-p$p.json"
  if(Test-Path $lp){ Remove-Item $lp -Force }
  & $hdc -t $dev file recv "/data/local/tmp/x19-fin-p$p.json" $lp 2>&1 | Out-Null
  $raw = Get-Content -Raw -Encoding UTF8 $lp -ErrorAction SilentlyContinue
  $hit=@()
  foreach($c in ($raw -split '"attributes":\{')){
    if($c -notmatch '"bounds":"([^"]*)"'){ continue }
    $bd=$Matches[1]
    if($c -match '(?<![\w])"id":"(FormItem_cn\.xdownload[^"]*)"'){ $hit += ($Matches[1] + " bounds=" + $bd) }
  }
  $L += ("FINAL page$p FormItem=" + $hit.Count + " " + ($hit -join '; '))
  if($hit.Count -gt 0 -and $pageInfo -eq ''){ $pageInfo = "page=$p " + $hit[0] }
  if($hit.Count -eq 0 -and $p -lt 2){ Sh "uitest uiInput swipe 1000 1300 200 1300 300" | Out-Null; Start-Sleep -Milliseconds 1400 }
}
$L += ("CARD-PAGE-BEFORE-CLEAN: " + $(if($pageInfo){$pageInfo}else{'not found (0/0/0)'}))

# 2) stop app -> HOME
$L += "--- aa force-stop cn.xdownload.mobile ---"
$L += (Sh "aa force-stop cn.xdownload.mobile")
$L += (Sh "uitest uiInput keyEvent Home")

# 3) bm clean -c / -d
$L += "--- bm clean -n cn.xdownload.mobile -c ---"
$L += (Sh "bm clean -n cn.xdownload.mobile -c")
$L += "--- bm clean -n cn.xdownload.mobile -d ---"
$L += (Sh "bm clean -n cn.xdownload.mobile -d")

# 4) fport rm (own port only)
$L += "--- hdc -t $dev fport rm tcp:16800 tcp:16800 ---"
$L += (((& $hdc -t $dev fport rm tcp:16800 tcp:16800 2>&1) | Out-String).Trim())

Start-Sleep -Seconds 8

# 5) readbacks
$L += "=== readback after 8s " + (Get-Date -Format 'HH:mm:ss') + " ==="
$L += "--- [R1] hdc -t $dev fport ls ---"
$L += (((& $hdc -t $dev fport ls 2>&1) | Out-String).Trim())
$L += "--- [R2] pidof cn.xdownload.mobile ---"
$pidOut = Sh "pidof cn.xdownload.mobile"
$L += $(if([string]::IsNullOrWhiteSpace($pidOut)){'<empty = no process>'}else{$pidOut})
$L += "--- [R3] bm dump -n cn.xdownload.mobile | findstr version ---"
$L += (((& $hdc -t $dev shell "bm dump -n cn.xdownload.mobile" 2>&1) | Select-String -Pattern "version" | ForEach-Object { $_.Line.Trim() }) -join "`n")
$L += "--- [R4] bm dump -a | findstr xdownload (installed?) ---"
$L += (((& $hdc -t $dev shell "bm dump -a" 2>&1) | Select-String -Pattern "xdownload" | ForEach-Object { $_.Line.Trim() }) -join "`n")

$L | Set-Content (Join-Path $E 'x19-cleanup.txt') -Encoding UTF8
$L | ForEach-Object { Log $_ }
