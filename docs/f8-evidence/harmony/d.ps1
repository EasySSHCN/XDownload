param([Parameter(Mandatory=$true)][string]$Tag)
$ErrorActionPreference='Stop'
$hdc='C:\Program Files\Huawei\DevEco Studio\sdk\default\openharmony\toolchains\hdc.exe'
$dev='192.168.200.218:39957'
$dir='B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\.tmp-test\badge5'
if(-not (Test-Path $dir)){ New-Item -ItemType Directory -Path $dir | Out-Null }
$remote="/data/local/tmp/$Tag.json"
& $hdc -t $dev shell uitest dumpLayout -p $remote 2>&1 | Out-Null
$local = Join-Path $dir "$Tag.json"
if(Test-Path $local){ Remove-Item $local -Force }
& $hdc -t $dev file recv $remote $local 2>&1 | Out-Null
if(-not (Test-Path $local)){ Write-Output "DUMP-FAIL $Tag"; exit 1 }
[xml]$x = Get-Content -Raw -Encoding UTF8 $local
$i=0
foreach($n in $x.SelectNodes('//*')){
  $t=$n.GetAttribute('text'); $id=$n.GetAttribute('id'); $b=$n.GetAttribute('bounds'); $ty=$n.GetAttribute('type')
  if($t -ne '' -or ($id -ne '' -and $id -ne $null)){
    if($t -ne ''){ Write-Output ("[{0}] type={1} id={2} bounds={3} text={4}" -f $i,$ty,$id,$b,$t) }
    else { Write-Output ("[{0}] type={1} id={2} bounds={3}" -f $i,$ty,$id,$b) }
  }
  $i++
}
Write-Output "TOTAL-NODES=$i"
