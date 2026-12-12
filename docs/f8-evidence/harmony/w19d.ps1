$ErrorActionPreference='Continue'
$hdc='C:\Program Files\Huawei\DevEco Studio\sdk\default\openharmony\toolchains\hdc.exe'
$dev='192.168.200.218:39957'
$E='B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\docs\f8-evidence\harmony'
$tok='b17824a48d5b7e147813b60d57ab543c'
function Log($m){ Write-Output ("[{0}] {1}" -f (Get-Date -Format 'HH:mm:ss'), $m) }
function Sh($cmd){ return (& $hdc -t $dev shell $cmd 2>&1 | Out-String).Trim() }
function Rpc($method,$paramsJson){
  $body='{"jsonrpc":"2.0","id":"w19","method":"'+$method+'","params":'+$paramsJson+'}'
  (Invoke-WebRequest 'http://127.0.0.1:16800/jsonrpc' -Method Post -Body $body -ContentType 'application/json' -Headers @{Authorization="Bearer $tok"} -UseBasicParsing -TimeoutSec 15).Content
}
function DumpRaw($tag){
  Sh "uitest dumpLayout -p /data/local/tmp/$tag.json" | Out-Null
  $local = Join-Path $E "$tag.json"
  if(Test-Path $local){ Remove-Item $local -Force }
  & $hdc -t $dev file recv "/data/local/tmp/$tag.json" $local 2>&1 | Out-Null
  return (Get-Content -Raw -Encoding UTF8 $local)
}
$gid='597e870470fe0074'
$t=[datetime]::Now.AddSeconds(40); $st=''
while(([datetime]::Now) -lt $t){
  $j=(Rpc 'aria2.tellStatus' ('["'+$gid+'"]')) | ConvertFrom-Json
  Log ("STATUS=" + $j.result.status + " " + $j.result.completedLength + "/" + $j.result.totalLength)
  $st=$j.result.status
  if($st -eq 'complete' -or $st -eq 'error'){ break }
  Start-Sleep -Seconds 2
}
(Rpc 'aria2.tellStatus' ('["'+$gid+'",["status","completedLength","totalLength","dir","files","errorMessage"]]')) | Set-Content (Join-Path $E 'w19-task.txt') -Encoding UTF8
Log ("TASK-FINAL=" + ((Rpc 'aria2.tellStatus' ('["'+$gid+'"]')) -replace "`n",' '))

Start-Sleep -Seconds 8
$raw = (& $hdc -t $dev shell "hilog -x" 2>&1 | Out-String)
$raw | Set-Content (Join-Path $E 'w19-hilog-raw.txt') -Encoding UTF8
$lines = @($raw -split "`r?`n")
$cpf = @($lines | Where-Object { $_ -match 'card push finish' })
$doneAll = @($lines | Where-Object { $_ -match 'status=done' })
$cpfdone = @($cpf | Where-Object { $_ -match 'card push finish status=done' })
$out=@()
$out += ("== w19 hilog $(Get-Date -Format 's') ==")
$out += ("raw-lines=" + $lines.Count)
$out += ("count 'card push finish status=done' = " + $cpfdone.Count)
$out += ("count 'status=done' (any) = " + $doneAll.Count)
$out += "-- raw lines 'card push finish' --"
if($cpf.Count -eq 0){ $out += "(none)" } else { $out += ($cpf | ForEach-Object { $_.Trim() }) }
$out += "-- raw lines 'status=done' (last 10) --"
if($doneAll.Count -eq 0){ $out += "(none)" } else { $out += ($doneAll | Select-Object -Last 10 | ForEach-Object { $_.Trim() }) }
$out | Set-Content (Join-Path $E 'w19-hilog.txt') -Encoding UTF8
$out | ForEach-Object { Log $_ }

$raw2 = DumpRaw 'w19-card'
$nodes = @()
foreach($c in ($raw2 -split '"attributes":\{')){
  if($c -notmatch '"bounds":"([^"]*)"'){ continue }
  $b=$Matches[1]; $ty=''; $id=''; $tx=''; $clk=''
  if($c -match '"type":"([^"]*)"'){ $ty=$Matches[1] }
  if($c -match '(?<![\w])"id":"([^"]*)"'){ $id=$Matches[1] }
  if($c -match '"text":"([^"]*)"'){ $tx=$Matches[1] }
  if($c -match '"clickable":"([^"]*)"'){ $clk=$Matches[1] }
  $nodes += [pscustomobject]@{type=$ty;id=$id;text=$tx;bounds=$b;clickable=$clk}
}
Log "--- card nodes ---"
foreach($n in $nodes){
  if($n.bounds -match '^\[(\d+),(\d+)\]\[(\d+),(\d+)\]$'){
    $x1=[int]$Matches[1]; $y1=[int]$Matches[2]; $x2=[int]$Matches[3]; $y2=[int]$Matches[4]
    if($x1 -ge 16 -and $y1 -ge 800 -and $x2 -le 520 -and $y2 -le 1310){
      Log ("  NODE type=$($n.type) id=$($n.id) text='$($n.text)' bounds=$($n.bounds) clickable=$($n.clickable)")
    }
  }
}
Sh "snapshot_display -f /data/local/tmp/w19-card.jpeg" | Out-Null
$cj = Join-Path $E 'w19-card.jpeg'
if(Test-Path $cj){ Remove-Item $cj -Force }
& $hdc -t $dev file recv "/data/local/tmp/w19-card.jpeg" $cj 2>&1 | Out-Null
Log ("SHOT w19-card.jpeg bytes=" + (Get-Item $cj -ErrorAction SilentlyContinue).Length + " sha=" + (Get-FileHash $cj -Algorithm SHA256).Hash.Substring(0,16))
