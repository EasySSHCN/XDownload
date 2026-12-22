# W-10 hostops 脚本修复 2：MediaStore `_size` 投影兼容

- 日期：2026-12-20
- 范围：仅 `mobile/android/scripts/cha-hostops-test.ps1` 与本文件。冻结的 `scripts/cha-chain-test.ps1`、任何 APK、`P1ChainHarness.kt` 均保持原样；未开真机、未执行 adb 设备命令。
- 事实依据：窗口 `req-mxvakw67-53qsf1`（证据 `mobile/docs/p1/evidence/cha-hostops-20261220-1149/`）在 preflight 预清理执行含裸 `size` 的投影时，MediaProvider 返回 `Error while accessing provider:media` / `java.lang.IllegalArgumentException: Invalid column size`，脚本判 `preclean_public_cleanup_error` ABORT（设备零副作用、已释放）。同设备去掉 `size` 的查询 exit=0 返回既有行（`post-abort-verification.txt` §6）；加回 `size` 复现同错且进程 exit=0（§7）。本 ROM Downloads 集合列名为 `_size`。

## 1. 修改摘要（脚本最终 2,286 行 / 147,428 bytes / SHA-256 `6A8E89E2B64EB4D508D7D74D67CB4BF5E0ABC4AD6373234809300E7A603724FD`）

| 行号 | 修改 |
|---|---|
| 133-151 | `Invoke-Adb`：局部把 `$ErrorActionPreference` 降为 `Continue`（try/finally 恢复），native stderr 进入 `Lines/Text` 并由 `ExitCode` 与文本判定。修复 PS 5.1 下 `2>&1` + Stop 把 stderr 当终止错误抛出的问题；preclean 失败窗口的 `public_cleanup_error` 即由此异常路径产生，且无行/无目录时 `ls` 的 stderr 也不再触发 ABORT。 |
| 193-220 | `ConvertFrom-MediaStoreRows`：按实证格式解析 `Row: N key=...`；同时接受 `_size=` 与旧式 `size=`，双向补齐 `size`/`_size` 规范字段。 |
| 223-227 | 新增 `Get-MediaStoreRowSize`：优先取 `size`，缺失回退 `_size`。 |
| 231-236 | 新增 `Get-MediaStoreDownloadsProjection`（投影单一生成点）：带 pending 为 `_id:_display_name:relative_path:_size:_data:is_pending`，不带 pending 为 `_id:_display_name:relative_path:_size:_data`。 |
| 239-247 | 新增 `Test-MediaStoreProjectionValid`：裸 `size` 列判非法；含 `_display_name` 的 Downloads 投影须含 `_size`；含 `is_pending` 须含 `_id`（`_id:is_pending` 单列补查合法）。 |
| 250-261 | 新增 `Get-MediaStoreProjectionDecision`：主投影成功即止；主投影报错才用不含 `is_pending` 的回退投影；两者均失败保留失败态（明确分步）。 |
| 263-282 | 新增 `Get-MediaStoreQueryFailureReason`：退出码非 0，或输出含 provider/`Invalid column`/`java.lang.*Exception` 文本即判查询失败（覆盖本 ROM provider 报错仍 exit=0 的实证）。 |
| 348-398 | `Get-PublicTargetCriteriaResult` 输出 `PendingVerification`：有行且 `is_pending=0/1` 为 `CONFIRMED`；有行但未知为 `UNVERIFIED`（同时保留 `public_is_pending_unverified` 失败项，按 M1 不静默 PASS）；无行为 `UNKNOWN`。 |
| 735-762 | `Get-MediaStorePublicQuery` 查询前校验投影（裸 `size` 直接抛 `media_projection_invalid`，不会进入 adb），返回 `QueryOk`/`FailureDetail`；`Get-PublicMediaRowsLive` 用 `QueryOk` 决定回退到无 `is_pending` 投影。 |
| 832-950 | `Get-PublicTargetSnapshot`：主查询用带 `_size` 的完整投影；`QueryOk=false` 时按 `Get-MediaStoreProjectionDecision` 回退到不含 `is_pending` 的投影（仍用 `_size`）；选行用 `Get-MediaStoreRowSize`；`_id:is_pending` 补查按 `QueryOk` 判定；证据文本记录每次投影、退出码、ok、失败原因；返回 `QueryOk`/`ProjectionStep`/`PendingVerification`。 |
| 953-1000 | `Invoke-PublicArtifactCleanup`：查询失败按 `QueryOk/FailureDetail` 记 `public_cleanup_query_error`；无行时跳过 `content delete`，`rm -f` 与 `ls` 在缺目录/缺文件时正常返回（不再抛异常）；清理后复核同样按 `QueryOk`。 |
| 1374-1384 | SelfTest 样例 18/19 改为实证 `_size=` 行格式，并断言 `size` 与 `_size` 映射。 |
| 1519-1554 | 新增 SelfTest 39-43：`_size` 解析（含旧 `size=` 兼容）；投影固定 `_size` 且旧 `size` 投影判非法；空结果无报错 + provider 错误文本（exit=0）判失败；`is_pending` 未知 → `UNVERIFIED` 且不 PASS；主投影→无 `is_pending` 回退分步决策。 |
| 2104-2130 | 公共判据取 `size` 用 `Get-MediaStoreRowSize`；查询文本失败但设备 exit=0 时以 -1 传入判据；新增资源字段 `publicQueryOk`、`publicQueryFailureDetail`、`publicProjectionStep`、`isPendingVerification`、`publicSizeField`；证据日志行记录投影/步骤/失败原因/UNVERIFIED。 |

## 2. 主机侧验证（最终脚本）

- PS 5.1 Parser：`PARSE_ERRORS=0`；文件前 3 字节 `EF BB BF`。
- `-SelfTest`（powershell.exe 5.1）：`SELFTEST result=PASS pass=43 fail=0 total=43`，退出码 0。
- `-WhatIf -Adb B:\dev\android-sdk\platform-tools\adb.exe`：`VERDICT result=WHATIF exit=0 reason=plan_only`；未启动 fixture、未执行设备命令。
- `-HostPreflightOnly -Port 18767 -Adb no-such-adb-should-not-be-called`：`VERDICT result=HOSTPREFLIGHT exit=0 reason=fixture_health_ok`；fixture pid 7572 已停（`fixture_server_stopped ... verified_cmdline=true`），18767 监听数 0；未调用 adb。
- PS 5.1 原生 stderr 行为单测（cmd.exe 模拟，非 adb）：stderr 两行进入 `Lines`，`ExitCode=0` 正常返回，provider/Exception 两正则均命中。

## 3. 排除项

- 已排除“仅改投影字符串即可”：窗口错误在 `Invoke-Adb` 内被 PS 5.1 转成终止异常（`preclean_public public_cleanup_error Error while accessing provider:media`），且无行/无目录时 `ls` 的 stderr 会走同一异常路径；因此同时修正 `Invoke-Adb` 的 stderr 处理。
- 已排除“只看退出码判断查询成功”：`post-abort-verification.txt` §6/§7 实证该 ROM provider 报错时进程 exit=0；因此加入输出文本失败检测。
- 已排除“`relative_path`/`is_pending` 列问题”：§6 查询含这两列 exit=0 且返回行，故保留；`is_pending` 回退分支按 UNVERIFIED + M1 判失败处理。
- 已排除修改冻结件/APK/P1ChainHarness：未触碰；未执行任何设备命令。

## 4. 未决项 / UNVERIFIED

- 真机复验（CH-A 下一窗口）：`_size` 投影在设备上的真实输出（含 `_size=` 数值）、预清理空目录路径、公共发布后的 `is_pending=0` 与 `_size=6291456`、回退分支是否触发，均待窗口取证。
- `is_pending` 列若在该 ROM 不可用：脚本会走回退投影并把 `isPendingVerification=UNVERIFIED` / `public_is_pending_unverified` 记入判据（FAIL，非静默 PASS）；该弱证据分支的实际触发仍待设备验证。
- 禁用词自检：脚本与本文件按任务给定 14 词表字面扫描，0 命中（范围：脚本全文 + 本文件；维度：字面量）。
