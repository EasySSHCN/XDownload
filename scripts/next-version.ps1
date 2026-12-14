# next-version.ps1 —— XDownload 版本号三级递进规则（移植自 EasyRDP，规则口径 2026-11-16）
# 【三级递进规则全文（不得违反）】
#   1) 一级版本号（major）：minor 满 10 次更新 → major+1，minor/patch 归零
#   2) 二级版本号（minor）：patch 满 10 次更新 → minor+1，patch 归零
#   3) 三级版本号（patch）：需求池每 3 个可开发需求推进一次；或用户会话指定
#   4) 里程碑规则：需求池累计满 10 条 → 本次发布 minor+1、patch 归零
# 用法: powershell -File scripts\next-version.ps1 -Current 1.0.0        → 1.0.1
#       powershell -File scripts\next-version.ps1 -Current 1.0.4 -Minor → 1.1.0
param(
    [Parameter(Mandatory=$true)][string]$Current,
    [switch]$Minor
)
$v = [version]$Current
$maj = $v.Major; $min = $v.Minor
$pat = if ($v.Build -lt 0) { 0 } else { $v.Build }
if ($Minor) { "$maj.$($min + 1).0"; exit }
if ($min -ge 10) { "$($maj + 1).0.0"; exit }
$pat++
if ($pat -gt 10) { $pat = 0; $min++ }
"$maj.$min.$pat"
