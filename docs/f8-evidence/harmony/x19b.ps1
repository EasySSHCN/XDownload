$ErrorActionPreference='Continue'
$dev='192.168.200.218:39957'
$hdc='C:\Program Files\Huawei\DevEco Studio\sdk\default\openharmony\toolchains\hdc.exe'
$E='B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\docs\f8-evidence\harmony'
$tok=(Get-Content "$env:APPDATA\XDownload\rpc.token" -Raw).Trim()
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
function Center($b){
  if($b -match '^\[(\d+),(\d+)\]\[(\d+),(\d+)\]$'){
    return @([int](([int]$Matches[1]+[int]$Matches[3])/2), [int](([int]$Matches[2]+[int]$Matches[4])/2))
  }
  return $null
}
function Rpc($method,$paramsJson){
  $body='{"jsonrpc":"2.0","id":"x19","method":"'+$method+'","params":'+$paramsJson+'}'
  (Invoke-WebRequest 'http://127.0.0.1:16800/jsonrpc' -Method Post -Body $body -ContentType 'application/json' -Headers @{Authorization="Bearer $tok"} -UseBasicParsing -TimeoutSec 15).Content
}

# ---------- step 3: HOME + locate card ----------
Sh "uitest uiInput keyEvent Home" | Out-Null
Start-Sleep -Milliseconds 1400
$card=$null; $page=-1
for($p=0; $p -le 2; $p++){
  $raw = DumpRaw ("x19-home-p{0}" -f $p)
  $nodes = Nodes $raw
  $f = @($nodes | Where-Object { $_.id -match 'FormItem_cn\.xdownload' })
  Log ("PAGE$p FORM-COUNT=" + $f.Count)
  if($f.Count -gt 0){
    $card=$f[0]; $page=$p
    Log ("CARD page=$page id=" + $card.id + " bounds=" + $card.bounds + " type=" + $card.type)
    break
  }
  if($p -lt 2){
    Sh "uitest uiInput swipe 1000 1300 200 1300 300" | Out-Null
    Start-Sleep -Milliseconds 1500
  }
}
if(-not $card){ Log "CARD-NOT-FOUND"; "CARD-NOT-FOUND" | Set-Content (Join-Path $E 'x19-card-locate.txt') -Encoding UTF8 }
else { ("page=$page bounds=" + $card.bounds) | Set-Content (Join-Path $E 'x19-card-locate.txt') -Encoding UTF8 }

# ---------- launch app so Index page polls engine (needed for 'card push finish status=done') ----------
Log "=== aa start cn.xdownload.mobile ==="
Log (Sh "aa start -b cn.xdownload.mobile -a EntryAbility")
Start-Sleep -Milliseconds 2600
$rawA = DumpRaw 'x19-app0'
$na = Nodes $rawA
$cfg = @($na | Where-Object { $_.text -match '网关 WebUI 地址' })
Log ("APP-STATE config-page=" + $cfg.Count)
if($cfg.Count -gt 0){
  $urlIn = @($na | Where-Object { $_.type -eq 'TextInput' })[0]
  $tokIn = @($na | Where-Object { $_.type -eq 'TextInput' })[1]
  $saveBtn = @($na | Where-Object { $_.type -eq 'Button' -and $_.text -match '保存并进入' })[0]
  Log ("FIELDS url=" + $urlIn.bounds + " token=" + $tokIn.bounds + " save=" + $saveBtn.bounds)
  $cu = Center $urlIn.bounds
  Sh ("uitest uiInput click {0} {1}" -f $cu[0],$cu[1]) | Out-Null
  Start-Sleep -Milliseconds 600
  Sh ("uitest uiInput inputText {0} {1} http://127.0.0.1:16800/ui/" -f $cu[0],$cu[1]) | Out-Null
  Start-Sleep -Milliseconds 700
  $ct = Center $tokIn.bounds
  Sh ("uitest uiInput click {0} {1}" -f $ct[0],$ct[1]) | Out-Null
  Start-Sleep -Milliseconds 600
  Sh ("uitest uiInput inputText {0} {1} {2}" -f $ct[0],$ct[1],$tok) | Out-Null
  Start-Sleep -Milliseconds 700
  $cs = Center $saveBtn.bounds
  Log ("CLICK-SAVE " + $cs[0] + "," + $cs[1])
  Sh ("uitest uiInput click {0} {1}" -f $cs[0],$cs[1]) | Out-Null
  Start-Sleep -Milliseconds 3200
  $rawB = DumpRaw 'x19-app1'
  $nb = Nodes $rawB
  $cfg2 = @($nb | Where-Object { $_.text -match '网关 WebUI 地址' }).Count
  Log ("AFTER-SAVE still-config-page=" + $cfg2)
  @($nb | Where-Object { $_.text -ne '' } | Select-Object -First 14 | ForEach-Object { "  TEXT '" + $_.text + "' " + $_.bounds }) | ForEach-Object { Log $_ }
}

# ---------- step 4: PC create task ----------
$tmp='C:\Users\ZhenAn\AppData\Local\Temp\xdx19'
if(-not (Test-Path $tmp)){ New-Item -ItemType Directory -Path $tmp | Out-Null }
$add = Rpc 'aria2.addUri' ('[["http://127.0.0.1:8898/small.bin"],{"dir":"C:\\Users\\ZhenAn\\AppData\\Local\\Temp\\xdx19"}]')
$add | Set-Content (Join-Path $E 'x19-adduri.txt') -Encoding UTF8
Log ("ADDURI=" + ($add -replace "`n",' ').Trim())
$gid=$null; try{ $gid=($add|ConvertFrom-Json).result }catch{}
Log ("GID=" + $gid)
if(-not $gid){ Log 'ABORT: no gid (unauthorized?)'; exit 2 }

$t=[datetime]::Now.AddSeconds(40); $st=''
while(([datetime]::Now) -lt $t){
  Start-Sleep -Milliseconds 1500
  try{ $j=(Rpc 'aria2.tellStatus' ('["'+$gid+'"]'))|ConvertFrom-Json }catch{ continue }
  $st=$j.result.status
  Log ("STATUS=" + $st + " " + $j.result.completedLength + "/" + $j.result.totalLength)
  if($st -eq 'complete' -or $st -eq 'error'){ break }
}
(Rpc 'aria2.tellStatus' ('["'+$gid+'",["status","completedLength","totalLength","dir","files","integrity","errorMessage"]]')) | Set-Content (Join-Path $E 'x19-task.txt') -Encoding UTF8
Log ("TASK-FINAL=" + ((Get-Content (Join-Path $E 'x19-task.txt') -Raw) -replace "`n",' ').Trim())

# let the app poll (2s cycle) so the done frame is pushed from Index page
Start-Sleep -Seconds 4

# ---------- step 6: hilog ----------
$hl = (& $hdc -t $dev shell "hilog -x" 2>&1 | Out-String)
$hl | Set-Content (Join-Path $E 'x19-hilog-raw.txt') -Encoding UTF8
$lines = @($hl -split "`r?`n")
$cpf   = @($lines | Where-Object { $_ -match 'card push finish' })
$cpfd  = @($lines | Where-Object { $_ -match 'card push finish status=done' })
$anyD  = @($lines | Where-Object { $_ -match 'status=done' })
$out=@()
$out += ("== x19 hilog " + (Get-Date -Format 's') + " ==")
$out += 'CMD: hdc -t 192.168.200.218:39957 shell "hilog -x" | findstr /c:"card push finish status=done"'
$out += ("raw-lines=" + $lines.Count)
$out += ("count 'card push finish status=done' = " + $cpfd.Count)
$out += ("count 'card push finish' (any) = " + $cpf.Count)
$out += ("count 'status=done' (any) = " + $anyD.Count)
$out += "-- lines 'card push finish status=done' --"
if($cpfd.Count -eq 0){ $out += "(none)" } else { $out += ($cpfd | ForEach-Object { $_.Trim() }) }
$out += "-- lines 'card push finish' (last 6) --"
if($cpf.Count -eq 0){ $out += "(none)" } else { $out += ($cpf | Select-Object -Last 6 | ForEach-Object { $_.Trim() }) }
$out += "-- lines 'status=done' (last 6) --"
if($anyD.Count -eq 0){ $out += "(none)" } else { $out += ($anyD | Select-Object -Last 6 | ForEach-Object { $_.Trim() }) }
$out | Set-Content (Join-Path $E 'x19-hilog.txt') -Encoding UTF8
$out | ForEach-Object { Log $_ }

# ---------- step 5: card face after complete ----------
Sh "uitest uiInput keyEvent Home" | Out-Null
Start-Sleep -Milliseconds 2600
$rawC = DumpRaw 'x19-card'
$nc = Nodes $rawC
$txt = @($nc | Where-Object { $_.text -ne '' })
Log "--- card-area texts ---"
foreach($n in $txt){
  if($n.bounds -match '^\[(\d+),(\d+)\]\[(\d+),(\d+)\]$'){
    $x1=[int]$Matches[1]; $y1=[int]$Matches[2]; $x2=[int]$Matches[3]; $y2=[int]$Matches[4]
    if($x1 -ge 0 -and $y1 -ge 700 -and $x2 -le 1300 -and $y2 -le 1400){ Log ("  TEXT '" + $n.text + "' " + $n.bounds + " clk=" + $n.clickable) }
  }
}
$done = @($txt | Where-Object { $_.text -match '已完成' })
$pct  = @($txt | Where-Object { $_.text -match '100%' })
Log ("JUDGE1 已完成=" + $done.Count + " 100%=" + $pct.Count)
Sh "snapshot_display -f /data/local/tmp/x19-card.jpeg" | Out-Null
$cj = Join-Path $E 'x19-card.jpeg'
if(Test-Path $cj){ Remove-Item $cj -Force }
& $hdc -t $dev file recv "/data/local/tmp/x19-card.jpeg" $cj 2>&1 | Out-Null
Log ("SHOT x19-card.jpeg bytes=" + (Get-Item $cj -ErrorAction SilentlyContinue).Length)

# ---------- step 7: tap badge/status -> dump again ----------
$target = $done[0]
if(-not $target){ $target = $pct[0] }
if($target){
  $c = Center $target.bounds
  Log ("TAP-STATUS '" + $target.text + "' at " + $c[0] + "," + $c[1])
  Sh ("uitest uiInput click {0} {1}" -f $c[0],$c[1]) | Out-Null
} else { Log "NO-TAP-TARGET" }
Start-Sleep -Milliseconds 2600
$rawD = DumpRaw 'x19-after-tap'
$nd = Nodes $rawD
$txt2 = @($nd | Where-Object { $_.text -ne '' })
$done2 = @($txt2 | Where-Object { $_.text -match '已完成' })
$pct2  = @($txt2 | Where-Object { $_.text -match '100%' })
$idle2 = @($txt2 | Where-Object { $_.text -match '暂无活动任务|空闲' })
Log ("AFTER-TAP 已完成=" + $done2.Count + " 100%=" + $pct2.Count + " idle=" + $idle2.Count)
foreach($n in $txt2){ if($n.text -match '已完成|100%|暂无|空闲|small'){ Log ("  AFTER-TEXT '" + $n.text + "' " + $n.bounds) } }
Sh "snapshot_display -f /data/local/tmp/x19-after-tap.jpeg" | Out-Null
$aj = Join-Path $E 'x19-after-tap.jpeg'
if(Test-Path $aj){ Remove-Item $aj -Force }
& $hdc -t $dev file recv "/data/local/tmp/x19-after-tap.jpeg" $aj 2>&1 | Out-Null
Log ("SHOT x19-after-tap.jpeg bytes=" + (Get-Item $aj -ErrorAction SilentlyContinue).Length)
