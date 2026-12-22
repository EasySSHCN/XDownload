# 1) 交付说明补三处口径；2) 台账申请区追加 CH-D 申请行（只动自己那一行）
$ErrorActionPreference = 'Stop'
$WS = 'B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace'
$doc = Join-Path $WS 'XDownload\docs\交付说明-本机禁跑段.md'
$enc = New-Object System.Text.UTF8Encoding($false)

$t = [System.IO.File]::ReadAllText($doc, $enc)

# ① 修正 §3 补齐路径：只有 CH-D；本机例外只能 LB 亲自裁定
$old3 = @'
1. **CH-D（Win Server 2016 `192.168.200.26`，走台账申请 + LEAD 批）**：在 CH-D 上跑 `release.ps1` 全流程，或至少跑 2/9（`build-single-portable.ps1` + `smoke-gate.ps1`）拿到 `SMOKE-RESULT=PASS`；
2. **LB 明确授权本机例外**：`-AllowRunOnThisMachine`（脚本已支持，会打印红线 WARN），授权须留痕于台账；
3. **线上回读**不能替代冒烟：它只能证明“已发的产物在线上可取”，不能证明“产物能起来”。
'@
$new3 = @'
1. **唯一正路：CH-D（Win Server 2016 `192.168.200.26`）**——按台账「待审批登记（申请区）」写四要素（使用方/通道/用途/预计时长）并直投 LEAD，获批后在 CH-D 上跑 `release.ps1` 2/9（`build-single-portable.ps1` + `smoke-gate.ps1`）拿到 `SMOKE-RESULT=PASS`，通过后再跑 3/9~9/9；
2. **本机例外只能由 LB 本人裁定**：`-AllowRunOnThisMachine` 开关虽在脚本里，但红线是 LB 下的，**LEAD 无权豁免**；任何豁免须 LB 亲口同意并留台账（含批准轮次/理由/时长）；
3. **三层证据不可互相冒充**：**①可取**（线上 HTTP 回读 200 + 哈希）≠ **②能起来**（冒烟：进程起、RPC 应答、窗口/接口可用）≠ **③点得通**（真实操作链路，如添加任务/暂停继续/删除）。**线上回读只能证明 ①**，不能替代 ②③。
'@
if ($t.Contains($old3)) { $t = $t.Replace($old3, $new3); Write-Output 'PATCHED-3' } else { Write-Output 'MISS-3' }

# ② 新增「UNVERIFIED 两类 exit 语义」
$anchor = '## 4 复现命令（本机，均不启动 exe）'
$add = @'
## 3.5 `UNVERIFIED` 的两类语义（exit 码不要混用）

| 类别 | 含义 | 退出码 | 例 |
|---|---|---|---|
| **外部约束** | 规则不许跑（红线/无设备/无环境），**不是失败** | **0** | 本文件的 10 个脚本：红线禁跑 Windows 端 |
| **内部缺口** | 该测却没测到（样本缺失/基线缺数据），**要让人看见** | **2** | EasySSH `PERF-BASELINE=NO-SAMPLE` |

判据：**“我按规则没跑”用 0；“我没测到本该有的东西”用 2**。CI 与发布脚本据此区分 `UNVERIFIED`（0）和 `NO-SAMPLE/异常`（2），不得把两者折成同一个非零码。

'@
if (-not $t.Contains('UNVERIFIED` 的两类语义')) { $t = $t.Replace($anchor, $add + $anchor); Write-Output 'ADDED-3.5' } else { Write-Output 'HAS-3.5' }
[System.IO.File]::WriteAllText($doc, $t, $enc)

# ③ 台账申请区追加 CH-D 行（只追加自己一行，不动占用表/他人行）
$led = Join-Path $WS '真机通道监管.md'
$lines = [System.IO.File]::ReadAllLines($led, $enc)
$row = '| [XDownload项目会话20261213+23:05] | XDownload 项目会话（本会话 root agent 名 "lead"，会话 id session-c7f55f41-8e8a-4772-8b01-9df7bb1fedaa） | CH-D | **新申请**：在本机禁跑红线（LB 2026-12-13 21:41）下补齐发布闸门——在 Win Server 2016 上跑 `scripts\release.ps1` 2/9（`build-single-portable.ps1` + `smoke-gate.ps1`，判据 `SMOKE-RESULT=PASS`），通过后再跑 3/9~9/9 | 60–90 分钟 | 待批 |'
$last = -1
for ($i = 0; $i -lt $lines.Count; $i++) { if ($lines[$i].StartsWith('| [')) { $last = $i } }
if ($last -ge 0 -and -not (($lines -join "`n").Contains('XDownload项目会话20261213+23:05'))) {
    $out = New-Object System.Collections.Generic.List[string]
    for ($i = 0; $i -lt $lines.Count; $i++) {
        $out.Add($lines[$i])
        if ($i -eq $last) { $out.Add($row) }
    }
    [System.IO.File]::WriteAllLines($led, $out, $enc)
    Write-Output "LEDGER-APPENDED after line $($last+1)"
} else { Write-Output 'LEDGER-SKIP' }
