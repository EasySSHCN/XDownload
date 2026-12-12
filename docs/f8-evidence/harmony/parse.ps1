param([Parameter(Mandatory=$true)][string]$Path, [string]$Filter='')
$ErrorActionPreference='Stop'
$raw = Get-Content -Raw -Encoding UTF8 $Path
$chunks = $raw -split '"attributes":\{'
$i=0
foreach($c in $chunks){
  $i++
  if($c -notmatch '"bounds":"([^"]*)"'){ continue }
  $b=$Matches[1]
  $ty=''; $id=''; $tx=''
  if($c -match '"type":"([^"]*)"'){ $ty=$Matches[1] }
  if($c -match '"id":"([^"]*)"'){ $id=$Matches[1] }
  if($c -match '"text":"([^"]*)"'){ $tx=$Matches[1] }
  if($tx -eq '' -and $id -eq ''){ continue }
  if($Filter -ne '' -and ("$ty $id $tx" -notmatch $Filter)){ continue }
  Write-Output ("n{0} type={1} id={2} bounds={3} text={4}" -f $i,$ty,$id,$b,$tx)
}
Write-Output ("CHUNKS=" + $chunks.Count)
