# 修 contributing.html 的 <pre> 构建块（行尾兼容 CRLF/LF），UTF-8 BOM 保存
$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
$enc = New-Object System.Text.UTF8Encoding($false)
$p = Join-Path $repo 'website\contributing.html'
$s = [System.IO.File]::ReadAllText($p, $enc)
$pattern = '(?s)<pre>git clone &lt;your-fork&gt;\.git.*?</pre>'
$new = "<pre>git clone &lt;your-fork&gt;.git`r`ncd xdownload`r`n# 单测`r`ngo test ./...`r`n# 出货构建（单 exe，含 WebUI；产物在 dist\v&lt;ver&gt;\）`r`npwsh scripts/build-single-portable.ps1 -Version 1.4.19</pre>"
if ([regex]::IsMatch($s, $pattern)) {
  $s = [regex]::Replace($s, $pattern, [System.Text.RegularExpressions.MatchEvaluator]{ param($m) $new })
  [System.IO.File]::WriteAllText($p, $s, $enc)
  Write-Output 'PRE-REPLACED'
} else {
  Write-Output 'PRE-PATTERN-MISS'
}
Write-Output '---- contributing build block now ----'
$lines = [System.IO.File]::ReadAllLines($p, $enc)
for ($i = 80; $i -lt 94; $i++) { Write-Output ("{0}: {1}" -f ($i + 1), $lines[$i]) }
Write-Output '---- pnpm/cargo residue ----'
$hits = Select-String -Path $p -Pattern 'pnpm|cargo tauri|Tauri 2 \+ Go sidecar' -Encoding UTF8
Write-Output ("RESIDUE=" + $hits.Count)
foreach ($h in $hits) { Write-Output ("  {0}: {1}" -f $h.LineNumber, $h.Line.Trim()) }
