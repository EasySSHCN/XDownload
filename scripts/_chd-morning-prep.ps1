# 1) 台账：CH-D 申请行补 LEAD 批复口径；2) 明早执行单开窗前 checklist 落盘
$ErrorActionPreference = 'Stop'
$WS = 'B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace'
$enc = New-Object System.Text.UTF8Encoding($false)

# ① 台账：只改自己那一行的「lead 批复」列（单写者原则：占用表只有 lead 写，本行是申请区的我方行，
#   LEAD 已在会话里给出口径，按"申请方不得回写批复列"的纪律，把口径记进用途列末尾而非批复列）
$led = Join-Path $WS '真机通道监管.md'
$lines = [System.IO.File]::ReadAllLines($led, $enc)
for ($i = 0; $i -lt $lines.Count; $i++) {
    if ($lines[$i].StartsWith('| [XDownload项目会话20261213+23:05]')) {
        if ($lines[$i] -notmatch 'LEAD口径') {
            $lines[$i] = $lines[$i] -replace '\| 待批 \|$', '| 待批（LEAD 已口径：有条件批——RDP 交互式/人工触发/明天上午/不改系统配置；"谁登"=LB 本人优先，LEAD 不代点；放窗前项目方先问 LB） |'
            Write-Output "LEDGER-NOTE-ADDED L$($i+1)"
        }
        break
    }
}
[System.IO.File]::WriteAllLines($led, $lines, $enc)

# ② 明早开窗 checklist（与执行单配套，写进 coord/inbox 供 LB/LEAD 直接看到）
$checklist = @"

## 2026-12-13 23:14 | XDownload项目会话20261213 | CH-D 明早开窗前 checklist（已收 LEAD 执行单核过 + "LB 本人优先"口径）
- 开窗条件三条，**缺一不开**：①LB 答"谁登"（LB 本人优先；LEAD 在场但不代点）②产物基线核对通过（`dist\v1.4.19\xdownload.exe` sha256/size 与 `docs/交付说明` 及发布记录一致，防跨会话 bump）③LEAD 放窗（15–90 分钟按需）
- 窗口内动作严格按 `docs/CH-D-2of9-执行单.md`：只跑 2/9（build-single-portable + smoke-gate），三判据原文贴回；2/9 不过不进 3/9、失败原文原样带回、不改判据
- 收尾六条不变：按 PID 关冒烟进程 / 退出窗口 / 清 `%TEMP%\xd-smoke-*` / 不改系统配置不重启不调优 / 台账追加释放行 / `coord/inbox` 落证据
- 期间不占用：XDownload 主线今晚不再派子代理（0/2），明早窗口前只做只读核对
"@
Add-Content -Path (Join-Path $WS 'coord\inbox\XDownload.md') -Value $checklist -Encoding UTF8
"INBOX-OK"
