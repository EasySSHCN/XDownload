# 下调 FTP 对外口径（LEAD 裁定：本版发布前置）。只改"宣称"，不改能力。
$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
$utf8 = New-Object System.Text.UTF8Encoding($false)
$edits = @(
  @{ f = 'README.md'; a = 'HTTP/HTTPS/FTP 动态分段'; b = 'HTTP/HTTPS 动态分段（FTP 规划中）' },
  @{ f = 'website\index.html'; a = 'HTTP(S)/FTP 动态分段'; b = 'HTTP(S) 动态分段' },
  @{ f = 'website\index.html'; a = '支持 HTTP(S) / FTP / BT / 磁力'; b = '支持 HTTP(S) / BT / 磁力（FTP 规划中）' },
  @{ f = 'website\index.html'; a = '粘贴 HTTP(S) / FTP 链接或磁力链接'; b = '粘贴 HTTP(S) 链接或磁力链接（FTP 规划中）' },
  @{ f = 'website\docs.html'; a = 'HTTP(S) / FTP 链接'; b = 'HTTP(S) 链接' },
  @{ f = 'website\features.html'; a = 'HTTP(S) / FTP 任务采用'; b = 'HTTP(S) 任务采用' },
  @{ f = 'website\faq.html'; a = '当前支持 HTTP(S)、FTP（动态分段多线程 + 断点续传）'; b = '当前支持 HTTP(S)（动态分段多线程 + 断点续传；FTP 规划中，见路线图）' },
  @{ f = 'website\contributing.html'; a = '任务类型（HTTP / FTP / BT / 磁力）'; b = '任务类型（HTTP(S) / BT / 磁力）' },
  @{ f = 'docs\XDownload软件开发手册.md'; a = '多协议下载器：HTTP(S)/FTP 动态分段多线程下载'; b = '多协议下载器：HTTP(S) 动态分段多线程下载（**FTP 规划中**，当前未实现，见 §1.2 注）' },
  @{ f = 'docs\XDownload软件开发手册.md'; a = '单 HTTP(S)/FTP 任务的多连接分段下载'; b = '单 HTTP(S) 任务的多连接分段下载（FTP 规划中）' }
)
foreach ($e in $edits) {
  $p = Join-Path $repo $e.f
  $s = [System.IO.File]::ReadAllText($p, $utf8)
  $n = [regex]::Matches($s, [regex]::Escape($e.a)).Count
  if ($n -eq 0) { Write-Output "MISS $($e.f) :: $($e.a)"; continue }
  $s = $s.Replace($e.a, $e.b)
  [System.IO.File]::WriteAllText($p, $s, $utf8)
  Write-Output "OK $($e.f) replaced=$n"
}
Write-Output '---- 残留 FTP 宣称检查 ----'
$hits = Get-ChildItem (Join-Path $repo 'README.md'), (Join-Path $repo 'docs\XDownload软件开发手册.md') -File | Select-String -Pattern 'FTP'
$hits += Get-ChildItem (Join-Path $repo 'website') -Filter *.html | Select-String -Pattern 'FTP'
foreach ($h in $hits) { Write-Output ("{0}:{1}: {2}" -f (Split-Path $h.Path -Leaf), $h.LineNumber, $h.Line.Trim()) }
