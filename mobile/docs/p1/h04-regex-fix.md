# H-04 probeFinish 轮询正则修复（短任务）

- 日期：2026-12-20
- 范围：仅 `mobile/android/scripts/cha-saf-ops-test.ps1`、`mobile/docs/p1/saf-ops-window-execution.md`、新建本文件。APK、探针、其它脚本、证据文件保持原样；未开设备、未执行 adb 设备命令。
- 结论：根因已修复，SelfTest 32/32 PASS；PS5.1 Parser 0 错、BOM 正确、`-WhatIf` 与 `-HostPreflightOnly -Adb no-such-adb-should-not-be-called` 均 exit 0。设备复跑待窗口。

## 1. 根因行与现场证据

- 修复前脚本第 1987 行：`if ($probeText -match '(?m)^\d+ op=finish ') { $probeFinished = $true; break }`。
- 该正则假设行首为纯数字时间戳（`^\d+ `），实际探针行首为 `time=<ms>`；因此 `finished` 一直为 `False`。
- 窗口证据 `mobile/docs/p1/evidence/cha-safops-20261220-1737/saf-ops-probe.log` 共 53 行：全部 53 行以 `time=<ms>` 开头；`ok=false` 行 0 条；末行为 `time=1797759516213 op=finish ok=true passed=52 failed=0`。
- `run.log` 第 31 行：`SAF_OPS_PROBE finished=False ok=True passed=52 failed=0 total=52 elapsedMs=91114 reason=ok`。
- `result.json`：`probePassed=52`、`probeFailed=0`、`probeTotal=52`；`failures` 仅 `probeFinish:ok`、`not_passed:probeFinish` 及其汇总；产品分项 17 项中 16 项 PASS。

## 2. 改动

1. 新增共享判定函数 `Test-ProbeFinishLine`（新脚本第 481 行）：
   - 实际格式：`^time=\d+\s+op=finish\s+ok=(true|false)\b`
   - 兼容旧格式：`^\d+\s+op=finish(?:\s|$)`
2. 轮询（第 2019 行）改用 `Test-ProbeFinishLine -Text $probeText`，实际 `time=<ms>` 可识别。
3. `Get-SafOpsProbeAssessment`（第 1100–1106 行）只在 `op=finish` 原始行通过 `Test-ProbeFinishLine` 时选取 finish 行并置 `Finished`；`finish` 行缺失或前缀格式不符时记 `finish_line_missing`。
4. `probeFinish` 判据（第 2036 行）统一为 `$probeFinished -and $probeAssess.Finished -and $probeAssess.Ok`。
5. 全部 53 行解析路径排查：`ConvertFrom-ProbeKeyValues`/`Get-ProbeLines` 按空白拆分 `key=value`，不依赖 `^\d+ ` 前缀，`time=<ms>` 直接成为字段；`ok=`、`passed=`、`failed=`、`op=`、`raw=` 均由同一键值解析读取。第 1991 行 `^\d+ (PASS|FAIL) ` 只用于 `p1-chain.log`，该文件时间戳为纯数字格式，保持原样。
6. 自检样本末行改为实际 `time=1797759516213 ...`；新增用例 29–32：
   - 29：真实成功行识别、`passed=52/failed=0/total=52`；
   - 30：`time=... op=finish ok=false passed=51 failed=1` 判否且 `finish_failed=1`；
   - 31：旧格式 `1797759516213 op=finish ok=true passed=52 failed=0` 兼容；
   - 32：53 行全量解析，每行含 `time`/`op`，11 条 `engine_*` 行无前缀误判，末行 `op=finish`。

## 3. 自检输出

- 脚本：2149 行，135334 bytes，SHA-256 `2CAF8FDFFB42D2453A8886D1B91B2FC39DA12D5FAE10B04604FB36529C1F7C59`。
- SelfTest：`SELFTEST result=PASS pass=32 fail=0 total=32`，`EXIT=0`（原 28 项全 PASS，总 32）。
- 真实 53 行日志复算（同源函数）：`ACTUAL_LOG finished=True ok=True passed=52 failed=0 total=52 reason=ok finish_detected=True`，`EXIT=0`。
- PS5.1 Parser：`PSVER=5.1.19041.7940 PARSE_ERRORS=0`，`EXIT=0`。
- BOM：`EF BB BF`。
- `-WhatIf`：`RESULT=WHATIF REASON=plan_only EXIT=0`；脚本字面量 `--remove-all` 命中 0。
- `-HostPreflightOnly -Adb no-such-adb-should-not-be-called`：`RESULT=HOSTPREFLIGHT REASON=fixture_health_ok EXIT=0`；退出后 `fixture_processes_after=0`。
- 禁用词自检：按任务给定 14 词表对修改文件与本文档做字面量检索，0 命中（范围：脚本、执行单、本文档全文；维度：字面量）。

## 4. 未决与证据口径

- 设备复跑待窗口：本轮只改主机脚本并完成主机自检，H-04 设备判据仍需下一窗口按执行单复跑确认。
- 本窗产品分项证据仍以原始 probe 日志为准；`result.json` 的 verdict 未改判，原证据目录不覆写。
