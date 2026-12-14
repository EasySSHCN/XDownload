# R-006 结项（代码已修+已验证，未发布）：待开发 → 已开发
$repo = Split-Path -Parent $PSScriptRoot
Set-Location $repo
python .\scripts\pool-setstatus.py -i R-20261212-006 -s 已开发 -n "代码已修并复验（0d321c1 主体 / d45ed69 修日志动词）：token.go:104/108/129/135/145/159/163 全双写；main.go:365/368 打 token-source=；rpc.go:1207 401 体带来源、:402 日志带绝对路径+前4位；21:25 重跑 scripts/r006-token-e2e.ps1 → R006-E2E=PASS。未发布，待版本 9/9 转完成发布"
$j = Get-Content reqpool\requirements-pool.json -Raw -Encoding UTF8 | ConvertFrom-Json
"TOTAL=$($j.items.Count)"
$j.items | Group-Object status | ForEach-Object { "  $($_.Name)=$($_.Count)" }
