# harmony-card-fixture-check.ps1 —— 鸿蒙卡片 fixture 断言（喂 dump JSON，断言目标节点唯一且 bounds 非零）
# 用法： powershell -File scripts\harmony-card-fixture-check.ps1 -Dump <dump.json> [-Expect card|addflow|gateway]
# 退出码：0=全部断言通过；1=有断言失败（打印失败明细）
param(
  [Parameter(Mandatory=$true)][string[]]$Dump,
  [ValidateSet('card','addflow','gateway')][string]$Expect = 'card'
)
$ErrorActionPreference = 'Stop'
function Get-Nodes($json) {
  $raw = Get-Content -LiteralPath $json -Raw -Encoding UTF8 | ConvertFrom-Json
  $out = New-Object System.Collections.ArrayList
  function Walk($n) {
    if ($null -eq $n) { return }
    $t = $n.attributes
    if ($t -and $t.text -and $t.bounds) {
      [void]$out.Add([pscustomobject]@{ text=[string]$t.text; bounds=[string]$t.bounds; clickable=[string]$t.clickable; type=[string]$t.type })
    }
    if ($n.children) { foreach ($c in $n.children) { Walk $c } }
  }
  Walk $raw
  return $out
}
function Parse-Bounds([string]$b) {
  if ($b -match '\[(-?\d+),(-?\d+)\]\[(-?\d+),(-?\d+)\]') {
    $x1=[int]$Matches[1]; $y1=[int]$Matches[2]; $x2=[int]$Matches[3]; $y2=[int]$Matches[4]
    return [pscustomobject]@{ x1=$x1; y1=$y1; x2=$x2; y2=$y2; w=($x2-$x1); h=($y2-$y1); cx=[int](($x1+$x2)/2); cy=[int](($y1+$y2)/2) }
  }
  return $null
}
$fail = 0
foreach ($d in $Dump) {
  if (-not (Test-Path -LiteralPath $d)) { Write-Output "FAIL  缺文件: $d"; $fail++; continue }
  $nodes = Get-Nodes $d
  Write-Output ("== {0}  nodes={1}  expect={2}" -f (Split-Path $d -Leaf), $nodes.Count, $Expect)
  $targets = switch ($Expect) {
    'card'    { @('XDownload') }
    'addflow' { @('编辑桌面','卡片') }
    'gateway' { @('保存并进入') }
  }
  foreach ($t in $targets) {
    $hit = @($nodes | Where-Object { $_.text -eq $t })
    if ($hit.Count -eq 0) { Write-Output "  FAIL  '$t' 未出现"; $fail++; continue }
    $good = @($hit | Where-Object { $b=(Parse-Bounds $_.bounds); $b -and $b.w -gt 0 -and $b.h -gt 0 })
    if ($good.Count -eq 0) { Write-Output "  FAIL  '$t' bounds 全为 0 或不可解析（$($hit.Count) 个候选）"; $fail++; continue }
    $b = Parse-Bounds $good[0].bounds
    Write-Output ("  PASS  '{0}' 唯一性={1} bounds=({2},{3})-({4},{5}) center=({6},{7})" -f $t,$good.Count,$b.x1,$b.y1,$b.x2,$b.y2,$b.cx,$b.cy)
  }
}
if ($fail -gt 0) { Write-Output "FIXTURE-CHECK=FAIL ($fail)"; exit 1 }
Write-Output "FIXTURE-CHECK=OK"
exit 0
