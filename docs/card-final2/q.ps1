param([string]$File,[string]$Text,[int]$Limit=30)
$j=[System.IO.File]::ReadAllText($File,[System.Text.Encoding]::UTF8)
$pat='"bounds":"([^"]+)"[^}]*?"text":"([^"]*)"'
$out=@()
foreach($m in [regex]::Matches($j,$pat)){
  if($Text -ne '' -and $m.Groups[2].Value -notmatch [regex]::Escape($Text)){ continue }
  if($m.Groups[2].Value -eq ''){ continue }
  $out += ($m.Groups[2].Value + ' -> ' + $m.Groups[1].Value)
}
$out | Select-Object -First $Limit
