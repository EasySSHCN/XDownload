$ErrorActionPreference='Continue'
$hdc='C:\Program Files\Huawei\DevEco Studio\sdk\default\openharmony\toolchains\hdc.exe'
$dev='192.168.200.218:39957'
$dir='B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\.tmp-test\badge5'
$H=@{Authorization='Bearer z9y8x7w6v5u4t3s2r1q0p9o8n7m6l5k4'}
function DumpCard($tag){
  & $hdc -t $dev shell uitest dumpLayout -p "/data/local/tmp/$tag.json" 2>&1 | Out-Null
  $local = Join-Path $dir "$tag.json"
  & $hdc -t $dev file recv "/data/local/tmp/$tag.json" $local 2>&1 | Out-Null
  $raw = Get-Content -Raw -Encoding UTF8 $local
  $out=@()
  foreach($c in ($raw -split '"attributes":\{')){
    if($c -notmatch '"bounds":"([^"]*)"'){ continue }
    $b=$Matches[1]
    $ty=''; $tx=''
    if($c -match '"type":"([^"]*)"'){ $ty=$Matches[1] }
    if($c -match '"text":"([^"]*)"'){ $tx=$Matches[1] }
    if($ty -match 'Text|Progress' -and $tx -ne ''){ $out += "$ty=$tx@$b" }
  }
  return ($out -join ' | ')
}
$o=@{jsonrpc='2.0';id='x2';method='aria2.addUri';params=@(@('http://127.0.0.1:8898/small.bin'),@{dir='C:\Users\ZhenAn\AppData\Local\Temp\xdbadge5'})}
$r=(Invoke-WebRequest 'http://127.0.0.1:16800/jsonrpc' -Method Post -Body ($o|ConvertTo-Json -Depth 6 -Compress) -ContentType 'application/json' -Headers $H -UseBasicParsing -TimeoutSec 15).Content
"ADD=$r t=" + (Get-Date -Format 'HH:mm:ss')
Start-Sleep -Milliseconds 400
& $hdc -t $dev shell uitest uiInput click 403 951 2>&1 | Out-Null
"CLICK-badge t=" + (Get-Date -Format 'HH:mm:ss')
Start-Sleep -Milliseconds 600
"T1 " + (DumpCard 't1') + " t=" + (Get-Date -Format 'HH:mm:ss')
Start-Sleep -Milliseconds 300
& $hdc -t $dev shell uitest uiInput click 403 951 2>&1 | Out-Null
Start-Sleep -Milliseconds 700
"T2 " + (DumpCard 't2') + " t=" + (Get-Date -Format 'HH:mm:ss')
& $hdc -t $dev shell uitest uiInput click 403 951 2>&1 | Out-Null
Start-Sleep -Milliseconds 700
"T3 " + (DumpCard 't3') + " t=" + (Get-Date -Format 'HH:mm:ss')