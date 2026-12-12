param([string]$Phase='probe')
$ErrorActionPreference='Stop'
$hdc='C:\Program Files\Huawei\DevEco Studio\sdk\default\openharmony\toolchains\hdc.exe'
$dev='192.168.200.218:39957'
$dir='B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\.tmp-test\badge5'
$script:t0 = Get-Date

function U($s){ return [regex]::Unescape($s) }

function Log($m){ Write-Output ("[{0}] {1}" -f (Get-Date -Format 'HH:mm:ss'), $m) }

function Sh($cmd){
  $out = & $hdc -t $dev shell $cmd 2>&1 | Out-String
  return $out.Trim()
}

function DumpRaw($tag){
  Sh "uitest dumpLayout -p /data/local/tmp/$tag.json" | Out-Null
  $local = Join-Path $dir "$tag.json"
  if(Test-Path $local){ Remove-Item $local -Force }
  & $hdc -t $dev file recv "/data/local/tmp/$tag.json" $local 2>&1 | Out-Null
  if(-not (Test-Path $local)){ throw "dump pull failed: $tag" }
  return (Get-Content -Raw -Encoding UTF8 $local)
}

function Nodes($raw){
  $list = New-Object System.Collections.ArrayList
  foreach($c in ($raw -split '"attributes":\{')){
    if($c -notmatch '"bounds":"([^"]*)"'){ continue }
    $b=$Matches[1]
    $ty=''; $id=''; $tx=''; $bn=''; $clk=''
    if($c -match '"type":"([^"]*)"'){ $ty=$Matches[1] }
    if($c -match '(?<![\w])"id":"([^"]*)"'){ $id=$Matches[1] }
    if($c -match '"text":"([^"]*)"'){ $tx=$Matches[1] }
    if($c -match '"bundleName":"([^"]*)"'){ $bn=$Matches[1] }
    if($c -match '"clickable":"([^"]*)"'){ $clk=$Matches[1] }
    [void]$list.Add([pscustomobject]@{type=$ty;id=$id;text=$tx;bounds=$b;bundle=$bn;clickable=$clk})
  }
  return $list
}

function Center($bounds){
  if($bounds -match '^\[(-?\d+),(-?\d+)\]\[(-?\d+),(-?\d+)\]$'){
    $x1=[int]$Matches[1]; $y1=[int]$Matches[2]; $x2=[int]$Matches[3]; $y2=[int]$Matches[4]
    return @([int](($x1+$x2)/2), [int](($y1+$y2)/2))
  }
  return $null
}

function FindNode($nodes, $pattern, $clickableOnly=$false){
  foreach($n in $nodes){
    if($clickableOnly -and $n.clickable -ne 'true'){ continue }
    if($n.text -match $pattern -or $n.id -match $pattern){ return $n }
  }
  return $null
}

function ClickNode($n, $label){
  $c = Center $n.bounds
  if(-not $c){ throw "bad bounds for $label : $($n.bounds)" }
  Sh ("uitest uiInput click {0} {1}" -f $c[0], $c[1]) | Out-Null
  Log ("CLICK $label text='$($n.text)' id='$($n.id)' bounds=$($n.bounds) -> ($($c[0]),$($c[1]))")
}

function DumpTexts($nodes, $n){
  $nodes | Where-Object { $_.text -ne '' } | Select-Object -First $n | ForEach-Object { Log ("  see: " + $_.text + ' | ' + $_.bounds + ' | ' + $_.type) }
}

function Shot($name){
  Sh "snapshot_display -f /data/local/tmp/$name.jpeg" | Out-Null
  $local = Join-Path $dir "$name.jpeg"
  if(Test-Path $local){ Remove-Item $local -Force }
  & $hdc -t $dev file recv "/data/local/tmp/$name.jpeg" $local 2>&1 | Out-Null
  if(Test-Path $local){ Log ("SHOT $name bytes=" + (Get-Item $local).Length) } else { Log "SHOT-FAIL $name" }
}

switch($Phase){
 'fg' {
   $nodes = Nodes (DumpRaw 'fg')
   Log ("BUNDLES=" + (($nodes | Where-Object { $_.bundle } | Select-Object -ExpandProperty bundle -Unique) -join ','))
 }
 'home' {
   Sh "uitest uiInput keyEvent Home" | Out-Null
   Start-Sleep -Milliseconds 1200
   $nodes = Nodes (DumpRaw 'home')
   Log ("HOME BUNDLES=" + (($nodes | Where-Object { $_.bundle } | Select-Object -ExpandProperty bundle -Unique) -join ','))
   $f = $nodes | Where-Object { $_.id -match 'FormItem_cn\.xdownload' }
   Log ("PRE-EXISTING-FORM=" + (($f | Measure-Object).Count))
 }
 'step1' {
   Sh "uinput -T -m 700 2400 700 2400 900" | Out-Null
   Start-Sleep -Milliseconds 1500
   $nodes = Nodes (DumpRaw 's1')
   $hit = FindNode $nodes (U '\u7F16\u8F91\u684C\u9762|\u7F16\u8F91')
   if($hit){ Log ("FOUND menu text='$($hit.text)' bounds=$($hit.bounds)"); ClickNode $hit 'edit-desktop' }
   else { Log 'STEP1-FAIL no edit-desktop menu'; DumpTexts $nodes 15; exit 2 }
 }
 'step2' {
   Start-Sleep -Milliseconds 900
   $nodes = Nodes (DumpRaw 's2')
   $hit = FindNode $nodes (U '\u5361\u7247')
   if($hit){ Log ("FOUND card-entry text='$($hit.text)' bounds=$($hit.bounds)"); ClickNode $hit 'cards' }
   else { Log 'STEP2-FAIL no cards entry'; DumpTexts $nodes 15; exit 3 }
 }
 'step3' {
   Start-Sleep -Milliseconds 1100
   $nodes = Nodes (DumpRaw 's3')
   $box = FindNode $nodes (U '\u641C\u7D22|Search|SearchBox')
   if(-not $box){ Log 'STEP3-FAIL no search box'; DumpTexts $nodes 15; exit 4 }
   Log ("FOUND searchbox id='$($box.id)' type=$($box.type) bounds=$($box.bounds) text='$($box.text)'")
   ClickNode $box 'searchbox'
   Start-Sleep -Milliseconds 800
   $nodes2 = Nodes (DumpRaw 's3b')
   $ti = $nodes2 | Where-Object { $_.type -match 'TextInput|TextArea' } | Select-Object -First 1
   if($ti){ ClickNode $ti 'input-focus' } else { Log 'NO-TextInput-node (will input at box center)' }
   $c = Center $box.bounds
   Sh ("uitest uiInput inputText {0} {1} XDownload" -f $c[0], $c[1]) | Out-Null
   Start-Sleep -Milliseconds 1500
   Log 'INPUT sent: XDownload'
 }
 'step4' {
   $nodes = Nodes (DumpRaw 's4')
   $hit = FindNode $nodes 'xdownload|XDownload'
   if($hit){ Log ("FOUND result text='$($hit.text)' id='$($hit.id)' bounds=$($hit.bounds)"); ClickNode $hit 'result' }
   else { Log 'STEP4-FAIL no result'; DumpTexts $nodes 20; exit 5 }
 }
 'step5' {
   Start-Sleep -Milliseconds 1300
   $nodes = Nodes (DumpRaw 's5')
   $hit = FindNode $nodes (U '\u6DFB\u52A0\u81F3\u684C\u9762|\u6DFB\u52A0\u5230\u684C\u9762|\u6DFB\u52A0')
   if($hit){ Log ("FOUND add text='$($hit.text)' bounds=$($hit.bounds)"); ClickNode $hit 'add-to-desktop' }
   else { Log 'STEP5-FAIL no add-to-desktop'; DumpTexts $nodes 20; exit 6 }
 }
 'verify' {
   Start-Sleep -Milliseconds 2200
   $nodes = Nodes (DumpRaw 's6')
   Log ("BUNDLES=" + (($nodes | Where-Object { $_.bundle } | Select-Object -ExpandProperty bundle -Unique) -join ','))
   $f = $nodes | Where-Object { $_.id -match 'FormItem_cn\.xdownload\.mobile' }
   if($f){
     $fx = @($f)
     for($i=0;$i -lt $fx.Count;$i++){ Log ("FORM[{0}] id={1} type={2} bounds={3}" -f $i,$fx[$i].id,$fx[$i].type,$fx[$i].bounds) }
     $zero = $fx | Where-Object { $_.bounds -match '^\[0,0\]\[0,0\]$' -or $_.bounds -eq '' }
     if($zero){ Log 'VERIFY-FAIL form bounds zero'; exit 7 }
     Log 'VERIFY-OK form present nonzero bounds'
     Shot 'h3-card-added'
   } else {
     Log 'VERIFY-FAIL no FormItem_cn.xdownload.mobile'
     DumpTexts $nodes 20
     exit 8
   }
 }
}
