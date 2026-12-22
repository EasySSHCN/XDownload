# 1) 台账核销（申请行标 2/9 PASS）；2) inbox 补记两个决策与结果
$ErrorActionPreference = 'Stop'
$WS = 'B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace'
$enc = New-Object System.Text.UTF8Encoding($false)

# ① 台账：只改自己申请行的"用途"列尾（不动批复列——那是 lead 的列）
$led = Join-Path $WS '真机通道监管.md'
$lines = [System.IO.File]::ReadAllLines($led, $enc)
for ($i = 0; $i -lt $lines.Count; $i++) {
    if ($lines[$i].StartsWith('| [XDownload项目会话20261213+23:05]')) {
        if ($lines[$i] -notmatch '2/9 PASS') {
            $lines[$i] = $lines[$i] -replace '\| 待批（LEAD 已口径[^|]*） \|$', '| 【结果回执】CH-D 2/9=PASS（LEAD 复核签字）：三判据 exit0/PASS 原文/FAIL 0 命中；产物哈希 3ADFD7E3… 与开发机逐字节一致；路由唯一默认 192.168.200.250（内网）；收尾 PROC-AFTER=0/TEMP-LEFTOVER=0/cmdkey 已删/RDP 已断；台账由 LEAD 侧释放。3/9~9/9 需另窗另申请。 |'
            Write-Output "LEDGER-RESULT-APPENDED L$($i+1)"
        }
        break
    }
}
[System.IO.File]::WriteAllLines($led, $lines, $enc)

# ② inbox：两个决策补记（LEAD 要求的"决策要补记"）
$entry = @"

## 2026-12-13 23:50 | XDownload项目会话20261213 | CH-D 2/9=PASS 收讫 + 两个执行决策补记（LEAD 指名要记）
- **结果**：三判据 exit0 / SMOKE-RESULT=PASS 原文 / FAILHIT=0 PASSHIT=1；产物哈希 ``3ADFD7E3…F99D19``（34,234,368B）与开发机逐字节一致；路由唯一默认 NextHop=192.168.200.250（内网）；收尾 PROC-AFTER=0 / TEMP-LEFTOVER=0 / cmdkey 已删 / RDP 已断。LEAD 复核签字，CH-D 已释放。
- **决策①（跳过 CH-D 构建，改产物最小同步）**：理由=CH-D 装 Go/Rust 工具链违反 LB"只测项目本身/不装别的"；替代=RDP 驱动器重定向→X: 映射→最小同步→**CH-D 侧哈希绑定**，保住"验的是发布物"。我方认定：**正确取舍**——构建非发布判据（构建只产生字节，冒烟只验字节能否起来），产物绑定靠哈希不靠"现场重编"。
- **决策②（smoke-gate 带 ``-AllowRunOnThisMachine``）**：依据=LB 23:1x 四通道按钮授权（AGENTS.md「测试机按钮操作授权」）＝该开关的授权依据；证据文件含 WARN 行（红线开关设计如此）。我方认定：**合规**——开关+WARN+授权依据三件齐。
- **执行单泛称差异**：执行单写 ``xdownload.exe`` 为泛称，``smoke-gate.ps1`` 实际口径 ``dist\v<ver>\XDownload-<ver>-portable.exe``——执行人按脚本口径跑，记入案例候选（"读懂再执行，不照字面执行"）。
- **遗留**：3/9~9/9（资产定稿/签名/OTA/官网部署）需另窗，何时跑另行申请；标注口径"人工触发（RDP 交互式）+ LEAD 子代理执行、非无人值守"。
"@
Add-Content -Path (Join-Path $WS 'coord\inbox\XDownload.md') -Value $entry -Encoding UTF8
"INBOX-OK"
