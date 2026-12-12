$ErrorActionPreference='Continue'
$dev='192.168.200.218:39957'
$hdc='C:\Program Files\Huawei\DevEco Studio\sdk\default\openharmony\toolchains\hdc.exe'
$E='B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\docs\f8-evidence\harmony'
$tokP=(Get-Content 'B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\dist\v1.4.19\config\rpc.token' -Raw).Trim()
function Log($m){ Write-Output ("[{0}] {1}" -f (Get-Date -Format 'HH:mm:ss'), $m) }
function Sh($c){ return (& $hdc -t $dev shell $c 2>&1 | Out-String).Trim() }
function DumpRaw($tag){
  Sh "uitest dumpLayout -p /data/local/tmp/$tag.json" | Out-Null
  $local = Join-Path $E "$tag.json"
  if(Test-Path $local){ Remove-Item $local -Force }
  & $hdc -t $dev file recv "/data/local/tmp/$tag.json" $local 2>&1 | Out-Null
  if(-not (Test-Path $local)){ Log "DUMP-FAIL $tag"; return '' }
  return (Get-Content -Raw -Encoding UTF8 $local)
}
function Nodes($raw){
  $list=@()
  foreach($c in ($raw -split '"attributes":\{')){
    if($c -notmatch '"bounds":"([^"]*)"'){ continue }
    $b=$Matches[1]; $ty=''; $id=''; $tx=''; $clk=''
    if($c -match '"type":"([^"]*)"'){ $ty=$Matches[1] }
    if($c -match '(?<![\w])"id":"([^"]*)"'){ $id=$Matches[1] }
    if($c -match '"text":"([^"]*)"'){ $tx=$Matches[1] }
    if($c -match '"clickable":"([^"]*)"'){ $clk=$Matches[1] }
    $list += [pscustomobject]@{type=$ty;id=$id;text=$tx;bounds=$b;clickable=$clk}
  }
  return $list
}
function Center($b){ if($b -match '^\[(\d+),(\d+)\]\[(\d+),(\d+)\]$'){ return @([int](([int]$Matches[1]+[int]$Matches[3])/2),[int](([int]$Matches[2]+[int]$Matches[4])/2)) } return $null }
function RpcP($m,$p){ $body='{"jsonrpc":"2.0","id":"x19","method":"'+$m+'","params":'+$p+'}'; (Invoke-WebRequest 'http://127.0.0.1:16800/jsonrpc' -Method Post -Body $body -ContentType 'application/json' -Headers @{Authorization="Bearer $tokP"} -UseBasicParsing -TimeoutSec 8).Content }

$gid='779f739fb91953ef'
Log ("TOKEN-PROC first8=" + $tokP.Substring(0,8) + " len=" + $tokP.Length)
$s = RpcP 'aria2.tellStatus' ('["'+$gid+'",["status","completedLength","totalLength","dir","files","integrity","errorMessage"]]')
$s | Set-Content (Join-Path $E 'x19-task.txt') -Encoding UTF8
Log ("TASK-FINAL=" + ($s -replace "`n",' ').Trim())

Start-Sleep -Seconds 3

# hilog
$hl = (& $hdc -t $dev shell "hilog -x" 2>&1 | Out-String)
$hl | Set-Content (Join-Path $E 'x19-hilog-raw.txt') -Encoding UTF8
$lines = @($hl -split "`r?`n")
$cpfd = @($lines | Where-Object { $_ -match 'card push finish status=done' })
$cpf  = @($lines | Where-Object { $_ -match 'card push finish' })
$anyD = @($lines | Where-Object { $_ -match 'status=done' })
$out=@()
$out += ("== x19 hilog " + (Get-Date -Format 's') + " ==")
$out += 'CMD: hdc -t 192.168.200.218:39957 shell "hilog -x"  (then findstr /c:"card push finish status=done")'
$out += ("raw-lines=" + $lines.Count)
$out += ("count 'card push finish status=done' = " + $cpfd.Count)
$out += ("count 'card push finish' (any) = " + $cpf.Count)
$out += ("count 'status=done' (any) = " + $anyD.Count)
$out += "-- lines 'card push finish status=done' --"
if($cpfd.Count -eq 0){ $out += "(none)" } else { $out += ($cpfd | ForEach-Object { $_.Trim() }) }
$out += "-- lines 'card push finish' (last 8) --"
if($cpf.Count -eq 0){ $out += "(none)" } else { $out += ($cpf | Select-Object -Last 8 | ForEach-Object { $_.Trim() }) }
$out += "-- lines 'status=done' (last 8) --"
if($anyD.Count -eq 0){ $out += "(none)" } else { $out += ($anyD | Select-Object -Last 8 | ForEach-Object { $_.Trim() }) }
$out | Set-Content (Join-Path $E 'x19-hilog.txt') -Encoding UTF8
$out | ForEach-Object { Log $_ }

# HOME -> card
Sh "uitest uiInput keyEvent Home" | Out-Null
Start-Sleep -Milliseconds 2500
$rawC = DumpRaw 'x19-card'
$nc = Nodes $rawC
$txt = @($nc | Where-Object { $_.text -ne '' })
foreach($n in $txt){
  if($n.bounds -match '^\[(\d+),(\d+)\]\[(\d+),(\d+)\]$'){
    $x1=[int]$Matches[1]; $y1=[int]$Matches[2]; $x2=[int]$Matches[3]; $y2=[int]$Matches[4]
    if($y1 -ge 700 -and $y1 -le 1400 -and $x2 -le 1300){ Log ("  CARD-TEXT '" + $n.text + "' " + $n.bounds + " clk=" + $n.clickable) }
  }
}
$done = @($txt | Where-Object { $_.text -match '已完成' })
$pct  = @($txt | Where-Object { $_.text -match '100%' })
$idle = @($txt | Where-Object { $_.text -match '暂无活动任务|空闲' })
$fi   = @($nc | Where-Object { $_.id -match 'FormItem_cn\.xdownload' })
Log ("JUDGE1 已完成=" + $done.Count + " 100%=" + $pct.Count + " idle=" + $idle.Count + " FormItem=" + $fi.Count)
if($fi.Count -gt 0){ Log ("CARD-BOUNDS " + $fi[0].id + " " + $fi[0].bounds) }
Sh "snapshot_display -f /data/local/tmp/x19-card.jpeg" | Out-Null
$cj = Join-Path $E 'x19-card.jpeg'
if(Test-Path $cj){ Remove-Item $cj -Force }
& $hdc -t $dev file recv "/data/local/tmp/x19-card.jpeg" $cj 2>&1 | Out-Null
Log ("SHOT x19-card.jpeg bytes=" + (Get-Item $cj -ErrorAction SilentlyContinue).Length)

# tap status/badge
$target = $done[0]
if(-not $target){ $target = $pct[0] }
if($target){
  $c = Center $target.bounds
  Log ("TAP-STATUS '" + $target.text + "' at " + $c[0] + "," + $c[1])
  Sh ("uitest uiInput click {0} {1}" -f $c[0],$c[1]) | Out-Null
} else { Log "NO-TAP-TARGET" }
Start-Sleep -Milliseconds 2400
$rawD = DumpRaw 'x19-after-tap'
$nd = Nodes $rawD
$txt2 = @($nd | Where-Object { $_.text -ne '' })
$d2 = @($txt2 | Where-Object { $_.text -match '已完成' })
$p2 = @($txt2 | Where-Object { $_.text -match '100%' })
$i2 = @($txt2 | Where-Object { $_.text -match '暂无活动任务|空闲' })
Log ("AFTER-TAP 已完成=" + $d2.Count + " 100%=" + $p2.Count + " idle=" + $i2.Count)
foreach($n in $txt2){ if($n.bounds -match '^\[\d+,\d+\]\[\d+,\d+\]$'){ $y1=[int](($n.bounds -split ',')[1] -replace '\]',''); if($n.text -match '已完成|100%|暂无|空闲|small'){ Log ("  AFTER-TEXT '" + $n.text + "' " + $n.bounds) } } }
Sh "snapshot_display -f /data/local/tmp/x19-after-tap.jpeg" | Out-Null
$aj = Join-Path $E 'x19-after-tap.jpeg'
if(Test-Path $aj){ Remove-Item $aj -Force }
& $hdc -t $dev file recv "/data/local/tmp/x19-after-tap.jpeg" $aj 2>&1 | Out-Null
Log ("SHOT x19-after-tap.jpeg bytes=" + (Get-Item $aj -ErrorAction SilentlyContinue).Length)
