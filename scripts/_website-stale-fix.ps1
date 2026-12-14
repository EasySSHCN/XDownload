# 网站侧过时词修正：contributing.html 构建说明 + DEPLOY.md 部署形态（UTF-8 BOM 保存）
$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
$enc = New-Object System.Text.UTF8Encoding($false)

$p = Join-Path $repo 'website\contributing.html'
$s = [System.IO.File]::ReadAllText($p, $enc)
$pairs = @(
  @('Tauri 2 + Go sidecar 开发环境搭建', 'Go 引擎 + WebUI 开发环境搭建'),
  @('<p>XDownload 采用 <strong>Tauri 2 + Go sidecar</strong> 架构（v0.2.0 起路线 B），前端资源独立构建：</p>',
    '<p>XDownload 采用 <strong>Go 单进程架构</strong>（exe 内嵌 WebUI；vanilla JS 单文件 bundle，无前端构建工程）：</p>'),
  @("<pre>git clone &lt;your-fork&gt;.git`r`ncd xdownload`r`n# 前端资源`r`npnpm install && pnpm build`r`n# Tauri 桌面打包（需 Rust 稳定工具链）`r`ncargo tauri build`r`n# Go sidecar（下载引擎）`r`ngo build ./...</pre>",
    "<pre>git clone &lt;your-fork&gt;.git`r`ncd xdownload`r`n# 单测`r`ngo test ./...`r`n# 出货构建（单 exe，含 WebUI；产物在 dist\v&lt;ver&gt;\）`r`npwsh scripts/build-single-portable.ps1 -Version 1.4.19</pre>"),
  @('<p>环境要求：Go 稳定工具链、Node.js（前端资源构建）、Rust 稳定工具链（Tauri 打包）。</p>',
    '<p>环境要求：Go 1.22+（实测 go1.26.11）与 PowerShell 7/5.1；不需要 Node/pnpm 或 Rust（WebUI 直接改 <code>web/dist</code>）。</p>')
)
foreach ($pr in $pairs) {
  if ($s.Contains($pr[0])) { $s = $s.Replace($pr[0], $pr[1]); Write-Output "OK html :: $($pr[0].Substring(0,[Math]::Min(36,$pr[0].Length)))" }
  else { Write-Output "MISS html :: $($pr[0].Substring(0,[Math]::Min(48,$pr[0].Length)))" }
}
[System.IO.File]::WriteAllText($p, $s, $enc)

$dp = Join-Path $repo 'website\DEPLOY.md'
$d = [System.IO.File]::ReadAllText($dp, $enc)
$d = $d.Replace('├── website/            # 静态官网（部署到 Cloudflare Pages / 任意静态托管）',
                '├── website/            # 静态官网（18 页手写 HTML，scp 部署到自有服务器）')
if (-not $d.Contains('2026-12-13 更正')) {
  $banner = "`r`n`r`n> **2026-12-13 更正**：原写的 Cloudflare Pages 与四语言子目录（zh-CN/…）+ style.css 属历史打包形态；现行官网为 website/ 下 18 页平铺 HTML + assets/，由 scripts/deploy-website.ps1 scp 到自有服务器（详见手册 §4.1）。"
  $d = $d.Replace('# XDownload 官网部署包说明（xdownload.cn）', '# XDownload 官网部署包说明（xdownload.cn）' + $banner)
}
[System.IO.File]::WriteAllText($dp, $d, $enc)

Write-Output '---- rescan website ----'
$pat = 'Astro|Cloudflare|pnpm|Vue|Vite|wrangler'
$hits = Get-ChildItem (Join-Path $repo 'website') -Recurse -File | Where-Object { $_.Extension -in '.html', '.js', '.css', '.json', '.txt', '.md', '.xml' } | Select-String -Pattern $pat -Encoding UTF8
Write-Output ("WEBSITE_HITS_AFTER=" + $hits.Count)
foreach ($h in $hits) { Write-Output ("  {0}:{1}: {2}" -f $h.Filename, $h.LineNumber, $h.Line.Trim()) }
