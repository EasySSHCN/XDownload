$ErrorActionPreference='Continue'
$hdc='C:\Program Files\Huawei\DevEco Studio\sdk\default\openharmony\toolchains\hdc.exe'
$dev='192.168.200.218:39957'
$dir='B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\.tmp-test\badge5'
$H=@{Authorization='Bearer z9y8x7w6v5u4t3s2r1q0p9o8n7m6l5k4'}
function Rpc($m,$p){
  $o=@{jsonrpc='2.0';id='r';method=$m;params=$p}
  try{ return (Invoke-WebRequest 'http://127.0.0.1:16800/jsonrpc' -Method Post -Body ($o|ConvertTo-Json -Depth 6 -Compress) -ContentType 'application/json' -Headers $H -UseBasicParsing -TimeoutSec 10).Content }catch{ return ("ERR " + $_.Exception.Message) }
}
Rpc 'aria2.changeGlobalOption' @( @{ 'max-overall-download-limit'='300K' } ) | Out-Null
$add = Rpc 'aria2.addUri' @( @('http://127.0.0.1:8898/small.bin'), @{dir='C:\Users\ZhenAn\AppData\Local\Temp\xdbadge5'} )
Write-Output ("ADD=" + $add + " t=" + (Get-Date -Format 'HH:mm:ss'))
for($i=1;$i -le 4;$i++){
  Start-Sleep -Milliseconds 1100
  & $hdc -t $dev shell uitest uiInput click 403 951 2>&1 | Out-Null
  Start-Sleep -Milliseconds 350
  & $hdc -t $dev shell uitest dumpLayout -p ("/data/local/tmp/c" + $i + ".json") 2>&1 | Out-Null
  $l = Join-Path $dir ("c" + $i + ".json")
  & $hdc -t $dev file recv ("/data/local/tmp/c" + $i + ".json") $l 2>&1 | Out-Null
  $raw = Get-Content -Raw -Encoding UTF8 $l
  $texts = @()
  foreach($c in ($raw -split '"attributes":\{')){
    if($c -match '"type":"(Text|Progress)"' -and $c -match '"text":"([^"]*)"'){
      $t=$Matches[1]
      if($t -ne '' -and $t -match 'XDownload|Idle|Download|%|B/s|\u00C2|Engine'){ $texts += $t }
    }
  }
  Write-Output ("C" + $i + " card: " + ($texts -join ' | ') + "  t=" + (Get-Date -Format 'HH:mm:ss'))
}
Rpc 'aria2.changeGlobalOption' @( @{ 'max-overall-download-limit'='0' } ) | Out-Null
Write-Output ("restored limit t=" + (Get-Date -Format 'HH:mm:ss'))
