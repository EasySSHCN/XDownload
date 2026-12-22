$ErrorActionPreference='Continue'
$hdc='C:\Program Files\Huawei\DevEco Studio\sdk\default\openharmony\toolchains\hdc.exe'
$dev='192.168.200.218:39957'
$E='B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\docs\f8-evidence\harmony'
$tokPortable = (Get-Content 'B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\dist\v1.4.19\config\rpc.token' -Raw).Trim()
$tokAppData   = (Get-Content "$env:APPDATA\XDownload\rpc.token" -Raw).Trim()
function Log($m){ Write-Output ("[{0}] {1}" -f (Get-Date -Format 'HH:mm:ss'), $m) }
function Sh($cmd){ return (& $hdc -t $dev shell $cmd 2>&1 | Out-String).Trim() }
function DumpRaw($tag){
  Sh "uitest dumpLayout -p /data/local/tmp/$tag.json" | Out-Null
  $local = Join-Path $E "$tag.json"
  if(Test-Path $local){ Remove-Item $local -Force }
  & $hdc -t $dev file recv "/data/local/tmp/$tag.json" $local 2>&1 | Out-Null
  if(-not (Test-Path $local)){ Log "DUMP-FAIL $tag"; return '' }
  return (Get-Content -Raw -Encoding UTF8 $local)
}
function Nodes($raw){
  $list = New-Object System.Collections.ArrayList
  foreach($c in ($raw -split '"attributes":\{')){
    if($c -notmatch '"bounds":"([^"]*)"'){ continue }
    $b=$Matches[1]; $ty=''; $id=''; $tx=''; $clk=''
    if($c -match '"type":"([^"]*)"'){ $ty=$Matches[1] }
    if($c -match '(?<![\w])"id":"([^"]*)"'){ $id=$Matches[1] }
    if($c -match '"text":"([^"]*)"'){ $tx=$Matches[1] }
    if($c -match '"clickable":"([^"]*)"'){ $clk=$Matches[1] }
    [void]$list.Add([pscustomobject]@{type=$ty;id=$id;text=$tx;bounds=$b;clickable=$clk})
  }
  return $list
}
function Rpc($method,$params,$tok){
  $o=@{jsonrpc='2.0';id='w19';method=$method;params=$params}
  $r=Invoke-WebRequest 'http://127.0.0.1:16800/jsonrpc' -Method Post -Body ($o|ConvertTo-Json -Depth 8 -Compress) -ContentType 'application/json' -Headers @{Authorization="Bearer $tok"} -UseBasicParsing -TimeoutSec 15
  return $r.Content
}

# --- token probe: both tokens, record which works ---
$probe = @()
foreach($t in @(@('appdata',$tokAppData), @('portable',$tokPortable))){
  $c = Rpc 'xdownload.getTaskDetail' @('__probe__') $t[1]
  $probe += ("AUTH-PROBE {0} token={1}... -> {2}" -f $t[0], $t[1].Substring(0,8), $c.Replace("`n",' ').Trim())
}
$probe | ForEach-Object { Log $_ }
$probe | Set-Content (Join-Path $E 'w19-token-probe.txt') -Encoding UTF8

# --- add task with portable token ---
$tmp='C:\Users\ZhenAn\AppData\Local\Temp\xdw19'
if(-not (Test-Path $tmp)){ New-Item -ItemType Directory -Path $tmp | Out-Null }
$add = Rpc 'aria2.addUri' @(,@('http://127.0.0.1:8898/small.bin'), @{dir=$tmp}) $tokPortable
$add | Set-Content (Join-Path $E 'w19-adduri.txt') -Encoding UTF8
Log ("ADDURI=" + ($add -replace "`n",' '))
$gid=$null
try{ $gid = ($add | ConvertFrom-Json).result }catch{}
Log ("GID=" + $gid)
if(-not $gid){ Log 'ABORT no gid'; exit 2 }

# --- wait complete ---
$t=[datetime]::Now.AddSeconds(45); $st=''
while(([datetime]::Now) -lt $t){
  Start-Sleep -Seconds 3
  $s = Rpc 'aria2.tellStatus' @($gid) $tokPortable
  try{ $j = $s | ConvertFrom-Json }catch{ continue }
  $st = $j.result.status
  Log ("STATUS=" + $st + " " + $j.result.completedLength + "/" + $j.result.totalLength)
  if($st -eq 'complete'){ break }
}
$s = Rpc 'aria2.tellStatus' @($gid, @('status','completedLength','totalLength','dir','files')) $tokPortable
$s | Set-Content (Join-Path $E 'w19-task.txt') -Encoding UTF8
Log ("TASK-FINAL=" + ($s -replace "`n",' ').Trim())

# --- hilog dump (full buffer) ---
$raw = (& $hdc -t $dev shell "hilog -x" 2>&1 | Out-String)
$raw | Set-Content (Join-Path $E 'w19-hilog-raw.txt') -Encoding UTF8
$lines = @($raw -split "`r?`n")
$doneLines = @($lines | Where-Object { $_ -match 'card push finish' })
$doneAll   = @($lines | Where-Object { $_ -match 'status=done' })
Log ("HILOG-RAW-LINES=" + $lines.Count + " card-push-finish=" + $doneLines.Count + " status=done-count=" + $doneAll.Count)
$doneLines | Select-Object -Last 5 | ForEach-Object { Log ("DONELINE: " + $_.Trim()) }
$out = @()
$out += "== w19 hilog filtered $(Get-Date -Format 's') =="
$out += ("raw-lines=" + $lines.Count)
$out += ("match 'card push finish status=done' = " + (@($doneLines | Where-Object { $_ -match 'card push finish status=done' })).Count)
$out += ("match 'status=done' total = " + $doneAll.Count)
$out += "-- lines matching 'card push finish' --"
$out += ($doneLines | ForEach-Object { $_.Trim() })
$doneFiltered = @($doneLines | Where-Object { $_ -match 'card push finish status=done' })
if($doneFiltered.Count -eq 0){ $out += "(none)" }
$out | Set-Content (Join-Path $E 'w19-hilog.txt') -Encoding UTF8

# --- card state after complete ---
Start-Sleep -Seconds 6
$raw2 = DumpRaw 'w19-card'
$nodes = Nodes $raw2
$txt = @($nodes | Where-Object { $_.text -ne '' })
$txt | ForEach-Object { Log ("  TEXT '" + $_.text + "' " + $_.bounds + " " + $_.type) }
Log "--- nodes inside card bounds [16,813][508,1299] ---"
foreach($n in $nodes){
  if($n.bounds -match '^\[(\d+),(\d+)\]\[(\d+),(\d+)\]$'){
    $x1=[int]$Matches[1]; $y1=[int]$Matches[2]; $x2=[int]$Matches[3]; $y2=[int]$Matches[4]
    if($x1 -ge 16 -and $y1 -ge 813 -and $x2 -le 508 -and $y2 -le 1299){ Log ("  NODE type=$($n.type) id=$($n.id) text='$($n.text)' bounds=$($n.bounds) clickable=$($n.clickable)") }
  }
}
Sh "snapshot_display -f /data/local/tmp/w19-card.jpeg" | Out-Null
$cj = Join-Path $E 'w19-card.jpeg'
if(Test-Path $cj){ Remove-Item $cj -Force }
& $hdc -t $dev file recv "/data/local/tmp/w19-card.jpeg" $cj 2>&1 | Out-Null
Log ("SHOT w19-card.jpeg bytes=" + (Get-Item $cj -ErrorAction SilentlyContinue).Length)
