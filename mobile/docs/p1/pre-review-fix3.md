# 复审前短窗脚本修复 3（pre-review-fix3）

- 日期：2026-12-20
- 角色：`pre-review-fix3` 短任务子代理
- 范围：仅修改 `mobile/android/scripts/cha-pre-review-test.ps1` 与 `mobile/docs/p1/pre-review-window-execution.md`，新增本文件；APK、探针、其它脚本与既有 fixture 均未改动；未开真机、未执行 adb 设备命令。
- 本窗证据：`mobile/docs/p1/evidence/cha-pre-review-20261220-1616/`（`result.json`、`run.log`、`e04ui-probe.log`、`fixture.log`、`p1-chain-readd.log`、`dump-*`、`screenshot-*`）；本窗 req-mxvkmusf-d6c2sg，APK SHA-256 `FFAE2F8D…`，旧脚本 SHA-256 `3A5A5A52…`。

## 1. 根因

1. 旧脚本第 2181 行（A2 重命名任务轮询）把探针任务状态与字面 `done` 比较：
   `if ($ti.ContainsKey('name') -and ($ti['name'] -eq $ConflictRenamed) -and $ti.ContainsKey('state') -and ($ti['state'] -eq 'done')) { $renamedTask = $ti }`。
2. 客户端契约 `core/contract/XdEnums.kt` 的 `TaskState` 实际 wire 值为 `waiting/connecting/downloading/paused/verifying/completed/failed`；完成态是 `completed`，不存在 `done`。探针 `e04ui-probe.log` seq19–36 实测：
   `tag=rename step=task id=881b15cfb80a85ab name=e04ui-conflict%20(1).bin state=completed rel_path=e04ui-conflict%20(1).bin target_ref=private completed=4096 total=4096 error=-`。
   任务已完成（4096/4096），脚本误报 `askRenameTaskDone` FAIL（`renamed_task_not_done`），导致 `E04_STATUS=FAIL`；B 段与 reAdd 均已 PASS。
3. 探针字段由 `E04UiLegacyProbe.kt` 的 `enc()` 把空格等编码为 `%20`；旧脚本 `ConvertFrom-KeyValueLine` 第 1205 行已统一做 `[System.Uri]::UnescapeDataString`，因此 name 字符串实际已解码，本窗判否的唯一直接原因是状态字面量错配。为满足显式判据并把校验补全，本轮新增纯函数对 name/rel_path 再做 URL 解码、仅接受 `completed`、校验 `completed==total==4096` 与 `error=-`。
4. 同源扫描：旧脚本第 2263 行取消路径的任务名比较 `e04ui-conflict (2).bin` 依赖通用字段解码；本轮一并改为显式 `ConvertFrom-ProbeEncodedValue`。A1 的 `default_target_ref`、reAdd 链路的 `state=completed`、B 的 legacy 判据经核对与契约一致，且本窗已 PASS，保持原逻辑。
5. 排除项：本窗 `ASK_RENAME_FILES orig_size=1 orig_content=x renamed_size=4096 expected=4096`、`ASK_CANCEL dialogGone=True sheetStill=True preCount=1 afterCount=1 has2=False` 均 PASS，文件行为/取消路径无异常；`fixture.log` 显示冲突文件仅一次 HEAD 200 与一次 GET 206（4096 bytes），无重试异常；因此问题限定在脚本对探针任务行的判据格式，与 APK/探针/网络链路无关。

## 2. 改动摘要

新脚本：**169,534 bytes / 2,667 行 / SHA-256 `07B9DDE7BC5EEFCB5480E8D5CBE2A264E6FDD887046238918C8AB768B48FA222`**（UTF-8 BOM `EF BB BF`）。

- 第 1212 行新增 `ConvertFrom-ProbeEncodedValue`：`[System.Uri]::UnescapeDataString` 的纯函数包装，异常时原样返回。
- 第 1219 行新增 `Test-RenameTaskCompletion`：纯函数判据，要求：
  - `name` 解码后 == `e04ui-conflict (1).bin`；
  - `rel_path` 解码后 == `e04ui-conflict (1).bin`；
  - `state` 仅接受 `completed`（`done`、`paused` 等均判否）；
  - `completed` 与 `total` 均可解析为整数且均等于 4096；
  - `error` == `-`；字段缺失或结果不符时返回具体 `Reason`。
- 第 2252–2266 行 A2 轮询改为调用 `Test-RenameTaskCompletion`（传 `ConflictRenamed`/`ConflictSize`），成功时记录任务行，日志增加 `reason=`。
- 第 2340 行取消路径的 `(2)` 文件检查改用 `ConvertFrom-ProbeEncodedValue` 解码任务名。
- 第 17 行 synopsis 与第 2041 行 `-WhatIf` 文案由 `done` 更新为 `completed` 及完整判据说明。
- SelfTest：原用例 16 改为 `state=completed` 并补 `rel_path`；新增 47（`%20%281%29` 与真实形态 `%20(1)` 解码后 completed 通过）、48（`done`/`paused` 判否）、49（completed/total 4095、error 非 `-`、name 不符均判否）。
- B（H-03 legacy 四项）与 reAdd 已过逻辑未改动。

## 3. 自检输出

| 项 | 命令/范围 | 结果 |
|---|---|---|
| SelfTest | `powershell.exe -NoProfile -ExecutionPolicy Bypass -File mobile/android/scripts/cha-pre-review-test.ps1 -SelfTest -OutDir <temp>` | `SELFTEST result=PASS pass=49 fail=0 total=49`，exit 0 |
| Parser | PS 5.1 `[System.Management.Automation.Language.Parser]::ParseFile` | `PS51_PARSER_ERRORS=0` |
| BOM | 脚本前 3 字节 | `EF BB BF` |
| WhatIf | `-WhatIf -Adb C:\Users\ZhenAn\AppData\Local\Android\Sdk\platform-tools\adb.exe -OutDir <temp>` | exit 0，`RESULT=WHATIF REASON=plan_only EXIT=0`；`script wiring ok commands=690 defined=82 dynamic=2`；未启动 fixture、未调用 adb 设备命令 |
| HostPreflightOnly | `-HostPreflightOnly -Adb no-such-adb-should-not-be-called -OutDir <temp>` | exit 0，`RESULT=HOSTPREFLIGHT REASON=fixture_health_ok EXIT=0`；`fixture_server_stopped pid=15948 verified_cmdline=true`；`script wiring ok commands=690 defined=82 dynamic=2`；fixture.log 共享读 667 bytes、reAdd HEAD status=200 size=6291456 |
| `--remove-all` | 脚本全文 | 0 命中 |
| 禁用词 | 脚本与本文档 | 0 命中 |
| 产物冻结 | APK SHA-256 | `FFAE2F8DD50B8A66CB539F30B79BC819407F57344F74868D65C08484B3EB58AA`（与本窗一致） |

## 4. 未决项

- 设备侧复验待下一次 CH-A 短窗：新脚本 SHA `07B9DDE7BC5EEFCB5480E8D5CBE2A264E6FDD887046238918C8AB768B48FA222` 需在同一候选 APK（`FFAE2F8D…`）上重跑 A2 与全链路；本轮未改判既有 `result.json`（本窗 verdict 仍为 FAIL，原因仅 `askRenameTaskDone:renamed_task_not_done`）。
- 本窗产品行为已由原始证据证明：探针任务 `state=completed`、`completed=4096 total=4096 error=-`、`ASK_RENAME_FILES` 原文件 1B `x` 保留且新文件 4096B；脚本判据修正后应可通过，待下一窗由设备原始输出确认。
- 若下一窗探针任务行的 `rel_path` 语义发生变化（例如带目录前缀），需按实际输出调整 `ExpectedRelPath` 并同步 SelfTest；本窗证据为纯文件名，当前按纯文件名判据。
