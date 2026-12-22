$ErrorActionPreference='Continue'
$hdc='C:\Program Files\Huawei\DevEco Studio\sdk\default\openharmony\toolchains\hdc.exe'
$dev='192.168.200.218:39957'
$E='B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\docs\f8-evidence\harmony'
$tok='a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6'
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
    $b=$Matches[1]; $ty=''; $id=''; $tx=''
    if($c -match '"type":"([^"]*)"'){ $ty=$Matches[1] }
    if($c -match '(?<![\w])"id":"([^"]*)"'){ $id=$Matches[1] }
    if($c -match '"text":"([^"]*)"'){ $tx=$Matches[1] }
    [void]$list.Add([pscustomobject]@{type=$ty;id=$id;text=$tx;bounds=$b})
  }
  return $list
}
function Rpc($method,$params){
  $o=@{jsonrpc='2.0';id='w19';method=$method;params=$params}
  $r=Invoke-WebRequest 'http://127.0.0.1:16800/jsonrpc' -Method Post -Body ($o|ConvertTo-Json -Depth 8 -Compress) -ContentType 'application/json' -Headers @{Authorization="Bearer $tok"} -UseBasicParsing -TimeoutSec 15
  return $r.Content
}

# --- step 3: home + locate card ---
Sh "uitest uiInput keyEvent Home" | Out-Null
Start-Sleep -Milliseconds 1300
$found=$null; $page=-1
for($p=0; $p -le 2; $p++){
  $raw = DumpRaw ("w19-home-p{0}" -f $p)
  $nodes = Nodes $raw
  $f = @($nodes | Where-Object { $_.id -match 'FormItem_cn\.xdownload' })
  $bundles = (($nodes | Where-Object { $_.text -ne '' } | Select-Object -ExpandProperty text) -join ' | ')
  Log ("PAGE$p FORM-COUNT=" + $f.Count)
  if($f.Count -gt 0){ $found=$f[0]; $page=$p; break }
  if($p -lt 2){
    Sh "uitest uiInput swipe 1000 1300 200 1300 300" | Out-Null
    Start-Sleep -Milliseconds 1500
  }
}
if($found){
  Log ("CARD page=$page id=" + $found.id + " bounds=" + $found.bounds + " type=" + $found.type)
} else {
  Log "CARD-NOT-FOUND"
}

# --- step 4: create PC task ---
$tmp='C:\Users\ZhenAn\AppData\Local\Temp\xdw19'
if(-not (Test-Path $tmp)){ New-Item -ItemType Directory -Path $tmp | Out-Null }
$add = Rpc 'aria2.addUri' @(,@('http://127.0.0.1:8898/small.bin'), @{dir=$tmp})
$add | Set-Content (Join-Path $E 'w19-adduri.txt') -Encoding UTF8
Log ("ADDURI=" + $add)
$gid=$null
try{ $gid = ($add | ConvertFrom-Json).result }catch{}
if(-not $gid -or $gid -eq ''){ Log 'GID-EMPTY (unauthorized?)' }
Log ("GID=" + $gid)

# --- wait for complete ---
$t=[datetime]::Now.AddSeconds(45); $st=''
while(([datetime]::Now) -lt $t){
  Start-Sleep -Seconds 3
  $s = Rpc 'aria2.tellStatus' @($gid)
  try{ $j = $s | ConvertFrom-Json }catch{ continue }
  $st = $j.result.status
  Log ("STATUS=" + $st + " done=" + $j.result.completedLength + "/" + $j.result.totalLength)
  if($st -eq 'complete'){ break }
}
$s = Rpc 'aria2.tellStatus' @($gid, @('status','completedLength','totalLength','dir','files'))
$s | Set-Content (Join-Path $E 'w19-task.txt') -Encoding UTF8
Log ("TASK-FINAL=" + $s)

# --- card after complete ---
Start-Sleep -Seconds 7
$raw = DumpRaw 'w19-card'
$nodes = Nodes $raw
$txt = @($nodes | Where-Object { $_.text -ne '' })
$txt | ForEach-Object { Log ("  TEXT '" + $_.text + "' " + $_.bounds) } | Out-Null
$sel = $txt | Where-Object { $_.text -match '已完成|100%|下载|暂无|small' }
$sel | ForEach-Object { Log ("CARD-TEXT '" + $_.text + "' " + $_.bounds) }
Sh "snapshot_display -f /data/local/tmp/w19-card.jpeg" | Out-Null
$cj = Join-Path $E 'w19-card.jpeg'
if(Test-Path $cj){ Remove-Item $cj -Force }
& $hdc -t $dev file recv "/data/local/tmp/w19-card.jpeg" $cj 2>&1 | Out-Null
Log ("SHOT w19-card.jpeg bytes=" + (Get-Item $cj -ErrorAction SilentlyContinue).Length)
$f2 = @($nodes | Where-Object { $_.id -match 'FormItem_cn\.xdownload' })
if($f2){ Log ("CARD-AFTER page=$page bounds=" + $f2[0].bounds) }
