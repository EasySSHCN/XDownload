# 把复审两条阻断从「待开发」推到「已开发」（代码已修并验证，等发布 9/9 回写完成发布）
$repo = Split-Path -Parent $PSScriptRoot
Set-Location $repo
python .\scripts\pool-setstatus.py -i R-20261213-009 -s 已开发 -n "已修：Flush 写成功后才清 dirty，失败保持脏待重试；LoadDegraded/LastError 已由调度器 PersistHealth 转出并在启动日志打印（fix-review-a 9d9d9dc / fix-review-b 2a7b3fa）"
python .\scripts\pool-setstatus.py -i R-20261213-010 -s 已开发 -n "已修：新增 TestSchedulerHLSPauseStartRace（Pause→并发 Start×20）并做负向验证（短路 awaitPrevRun 必红），提交 2a7b3fa"
$j = Get-Content reqpool\requirements-pool.json -Raw -Encoding UTF8 | ConvertFrom-Json
"TOTAL=$($j.items.Count)"
$j.items | Group-Object status | ForEach-Object { "  $($_.Name)=$($_.Count)" }
