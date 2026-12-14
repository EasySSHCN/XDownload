# 修 website/en/contributing.html 的英文构建说明（Tauri/pnpm → Go 单进程），UTF-8 BOM 保存
$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
$enc = New-Object System.Text.UTF8Encoding($false)
$p = Join-Path $repo 'website\en\contributing.html'
$s = [System.IO.File]::ReadAllText($p, $enc)

$pairs = @(
  @('Tauri 2 + Go sidecar 开发环境搭建', 'Go engine + WebUI dev setup'),
  @('Tauri 2 + Go sidecar architecture, with the frontend built separately', 'Go engine + WebUI dev setup'),
  @('a stable Go toolchain, Node.js (frontend build) and a stable Rust toolchain (Tauri packaging)',
    'Go 1.22+ (verified with go1.26.11) and PowerShell 7/5.1; no Node/pnpm or Rust needed (edit web/dist directly)'),
  @('<p>XDownload uses a <strong>Tauri 2 + Go sidecar</strong> architecture (route B since v0.2.0), with the frontend built separately:</p>',
    '<p>XDownload uses a <strong>single-process Go architecture</strong> (WebUI embedded in the exe; vanilla JS bundle, no frontend build step):</p>')
)
foreach ($pr in $pairs) {
  if ($s.Contains($pr[0])) { $s = $s.Replace($pr[0], $pr[1]); Write-Output "OK en :: $($pr[0].Substring(0,[Math]::Min(44,$pr[0].Length)))" }
  else { Write-Output "MISS en :: $($pr[0].Substring(0,[Math]::Min(60,$pr[0].Length)))" }
}

$pattern = '(?s)<pre>git clone &lt;your-fork&gt;\.git.*?</pre>'
$new = "<pre>git clone &lt;your-fork&gt;.git`r`ncd xdownload`r`n# Unit tests`r`ngo test ./...`r`n# Ship build (single exe with embedded WebUI; output in dist\v&lt;ver&gt;\)`r`npwsh scripts/build-single-portable.ps1 -Version 1.4.19</pre>"
if ([regex]::IsMatch($s, $pattern)) {
  $s = [regex]::Replace($s, $pattern, [System.Text.RegularExpressions.MatchEvaluator]{ param($m) $new })
  Write-Output 'PRE-REPLACED-EN'
} else { Write-Output 'PRE-PATTERN-MISS-EN' }
[System.IO.File]::WriteAllText($p, $s, $enc)

Write-Output '---- verify en ----'
$hits = Select-String -Path $p -Pattern 'pnpm|cargo tauri|Tauri 2 \+ Go sidecar|Tauri packaging' -Encoding UTF8
Write-Output ("EN_RESIDUE=" + $hits.Count)
foreach ($h in $hits) { Write-Output ("  {0}: {1}" -f $h.LineNumber, $h.Line.Trim()) }
