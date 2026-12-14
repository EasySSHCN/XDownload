param([string]$File,[string]$TypeLike='',[string]$Flag='',[int]$Limit=40)
$j=[System.IO.File]::ReadAllText($File,[System.Text.Encoding]::UTF8)
$ms=[regex]::Matches($j,'\{"(?:accessibilityId|abilityName)":.*?\}')
$rows=@()
foreach($m in $ms){
  $v=$m.Value
  $b=[regex]::Match($v,'"bounds":"([^"]+)"').Groups[1].Value
  if($b -eq ''){ continue }
  $t=[regex]::Match($v,'"text":"([^"]*)"').Groups[1].Value
  $ty=[regex]::Match($v,'"type":"([^"]*)"').Groups[1].Value
  $cl=[regex]::Match($v,'"clickable":"([^"]*)"').Groups[1].Value
  $id=[regex]::Match($v,'"accessibilityId":"([^"]*)"').Groups[1].Value
  if($TypeLike -ne '' -and $ty -notlike "*$TypeLike*"){ continue }
  if($Flag -eq 'click' -and $cl -ne 'true'){ continue }
  $txt = if($t -ne ''){ $t } else { [regex]::Match($v,'"description":"([^"]*)"').Groups[1].Value }
  $rows += ("{0} | {1} | {2} | id={3} | {4}" -f $ty,$b,$cl,$id,$txt)
}
$rows | Select-Object -First $Limit
