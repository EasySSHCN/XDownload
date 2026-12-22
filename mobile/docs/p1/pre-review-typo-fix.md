# 复审前短窗脚本接线修复与 AST 静态自检（pre-review-typo-fix）

- 日期：2026-12-20
- 角色：`pre-review-typo-fix` 短任务子代理
- 范围：仅改 `mobile/android/scripts/cha-pre-review-test.ps1`（调用拼写与 AST 接线自检）与 `mobile/docs/p1/pre-review-window-execution.md`（脚本元数据），新增本文件；APK、探针、其它脚本零改动；未开真机、未执行 adb 设备命令。
- 上窗证据：`mobile/docs/p1/evidence/cha-pre-review-20261220-1602/`（`run.log`、`result.json`、`preflight.txt`）。

## 1. 根因

1. 旧脚本第 1435 行定义 `function Invoke-SegmentsSafely { param([object[]]$Segments) ... }`；第 1838 行（A 段）与第 2075 行（B 段）调用写成 `Invoke-SegmentSafely -Name ... -Body { ... }`（少一个 `s`）。PowerShell 先解析命令名，preflight 阶段即抛 `CommandNotFoundException`（`run.log` 第 10 行；`result.json.reason` 为 `The_term_'Invoke-SegmentSafely'_is_not_recognized...`），A/B/reAdd 全部 `NOT_RUN`。
2. 上窗 SelfTest 39/39 只覆盖纯函数与用正确 `-Segments` 调用函数本身；设备流程中的两处调用位于脚本主流程，未纳入静态调用接线检查，拼写错误在 SelfTest 阶段未暴露。
3. 同步发现的第二处接线问题：函数只声明 `-Segments`，两处调用却传 `-Name`/`-Body`；仅改函数名会触发参数绑定错误。本次把两处调用改为函数既有契约 `-Segments @([pscustomobject]@{ Name = '...'; Body = { ... } })`。
4. 排除项：全脚本 AST 扫描中，拼写错误之外未发现其它未定义本地函数/命令调用；`run.log` 显示错误发生在 A 段开始前，`Install`、`pm clear`、`pm grant` 已成功，收尾已卸载 dev 包且真实包零操作，故本次修复聚焦命令名与调用参数契约。

## 2. 改动行（修复后脚本 148,289 bytes / 2,417 行 / SHA-256 `E7401B3882C37E6BCEA1569C6176264E3041A31706AE939003733B3DB6C0B4F3`）

- 第 1435 行：函数定义保留 `Invoke-SegmentsSafely -Segments` 契约。
- 第 1455 行：新增 `Test-ScriptCommandWiring -Path <script>`：基于 PowerShell AST 的静态命令接线检查（实现见第 3 节）。
- 第 1897 行 / 第 2134 行：A/B 调用改为 `Invoke-SegmentsSafely -Segments @([pscustomobject]@{ Name = 'e04ui'|'legacy'; Body = { ... } })`；对应 scriptblock 结束行第 2113 / 2326 行同步补 `} })`。
- 第 1633–1643 行：新增 SelfTest 用例 40（当前脚本接线通过）与 41（临时 fixture 故意写少 `s` 的调用，必须报出 `Invoke-SegmentSafely`）。
- 第 1779–1785 行：主机预检入口在执行 APK 校验/aapt/设备动作之前调用 `Test-ScriptCommandWiring -Path $PSCommandPath`；失败即 `throw script_command_wiring_failed: ...`，成功记 `script wiring ok commands=628 defined=75 dynamic=2`。

## 3. AST 自检覆盖范围

- 使用 `[System.Management.Automation.Language.Parser]::ParseFile($Path, [ref]$tokens, [ref]$parseErrors)`；`FindAll(..., $true)` 遍历全部 `CommandAst`（含嵌套 scriptblock）。
- 收集全部 `FunctionDefinitionAst` 名称作为已定义集；已知命令白名单（29 个）：`Add-Content`、`ConvertFrom-Json`、`ConvertTo-Json`、`ForEach-Object`、`Get-ChildItem`、`Get-CimInstance`、`Get-Command`、`Get-Content`、`Get-Date`、`Get-FileHash`、`Get-Item`、`Get-Location`、`Invoke-WebRequest`、`Join-Path`、`New-Item`、`New-Object`、`Out-Null`、`Remove-Item`、`Select-Object`、`Set-StrictMode`、`Sort-Object`、`Split-Path`、`Start-Process`、`Start-Sleep`、`Stop-Process`、`Test-Path`、`Wait-Process`、`Where-Object`、`Write-Host`。
- 任一 `CommandAst` 的具名命令既不在定义集也不在白名单 → 记入 `Issues`（含 `Name`/`Line`/`LocalStyle`）；`Invoke-/Get-/Set-/Assert-/Wait-/Test-/New-/Add-/Remove-/ConvertTo-/ConvertFrom-/Read-/Write-/Save-/Start-/Stop-/Grant-/Copy-/Quote-/Join-/Out-` 等本地风格未定义命令必被标记；具名命令数、动态调用数、解析错误数一并返回。
- 本次全量扫描：具名命令 628 条、脚本内定义函数 75 个、动态调用 2 条（`& $body` 第 1444 行、`& $aapt` 第 1811 行，调用目标为变量，静态名称解析跳过）、未定义命令 0、PS 5.1 Parser 错误 0。原脚本同法扫描时仅命中两处 `Invoke-SegmentSafely`（1838/2075），其它未定义本地函数调用 0 条。

## 4. 输出结果

| 项 | 命令/范围 | 结果 |
|---|---|---|
| SelfTest | `powershell.exe -NoProfile -ExecutionPolicy Bypass -File mobile/android/scripts/cha-pre-review-test.ps1 -SelfTest -OutDir <temp>` | `SELFTEST result=PASS pass=41 fail=0 total=41`，exit 0 |
| Parser | PS 5.1 `[Parser]::ParseFile` | `PS51_PARSER_ERRORS=0` |
| BOM | 脚本前 3 字节 | `EF BB BF` |
| WhatIf | `-WhatIf -Adb B:\dev\android-sdk\platform-tools\adb.exe -OutDir <temp>` | exit 0，`RESULT=WHATIF REASON=plan_only`，含 `script wiring ok commands=628 defined=75 dynamic=2`；无设备/fixture 动作 |
| HostPreflightOnly | `-HostPreflightOnly -Adb no-such-adb-should-not-be-called -OutDir <temp>` | exit 0，`RESULT=HOSTPREFLIGHT REASON=fixture_health_ok`；含 `script wiring ok commands=628 defined=75 dynamic=2`、APK SHA ok、aapt ok、fixture healthz、conflict/legacy/readd HEAD、fixture.log shared-read、`fixture_server_stopped pid=11868 verified_cmdline=true` |
| `--remove-all` | 脚本全文 | 0 命中 |
| 禁用词 | 脚本与本文件、execution 文档改动 | 0 命中 |

- WhatIf 首跑时当前 shell 的 PATH 未含 `adb`，入口报 `adb_missing:_adb`（host 预检，未触设备）；改用已存在的 `-Adb B:\dev\android-sdk\platform-tools\adb.exe` 后 exit 0。
- HostPreflightOnly 结束时 fixture 已停（`verified_cmdline=true`），未传真实 adb 路径（传入不存在的 adb 字符串，验证其未被调用）。

## 5. 未决项

- 设备侧仍待验：上窗 `e04ui.status=NOT_RUN`、`legacy.status=NOT_RUN`、`reAddPass=NOT_RUN`；需在下一 CH-A 窗口用新脚本 SHA `E7401B3882C37E6BCEA1569C6176264E3041A31706AE939003733B3DB6C0B4F3` 重跑，当前不将任何设备判据记为 PASS。
- 新脚本已通过 AST 接线自检、SelfTest、WhatIf、HostPreflightOnly；设备行为以窗口实测为准。
