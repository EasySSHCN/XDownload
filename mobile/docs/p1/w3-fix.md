# W3 脚本修复记录（按 w3-review.md 只读复核）

- 日期：2026-12-20；角色：短任务子代理（`w3-script-fix`）。
- 改动范围：仅 `mobile/android/scripts/cha-w3-test.ps1`、`mobile/docs/p1/cha-w3-execution.md`、新增本文件。未改 APK、其它脚本、Go/Kotlin 源码；未开真机、未执行 adb 设备命令；fixture 已停；未执行 git commit/push。
- 结论：H1-H3、M1-M4 全部修复；Low L1 已做，L2/L3/L4 留记；SelfTest 81/81 PASS，Parser 0 错，BOM `EF BB BF`，WhatIf/HostPreflight exit 0。

## 1. 脚本基线

- 文件：`mobile/android/scripts/cha-w3-test.ps1`
- 行数 / bytes：4,167 行 / 283,869 bytes
- SHA-256：`384E97696FBE39BB3B5D9543AFFBFFAFF031444338A2DE20D40D2C2127993D6A`
- 旧基线：3,951 行 / 265,297 bytes / `5841F55454326AC26C8A113EDF78BC75FD5552446F2C7383B53C0950257B5FBE`（作废，不再作为窗口基线）。

## 2. High 逐项修法

### H1 收尾 KEYCODE_HOME 变量（`cha-w3-test.ps1:3202`）

- 现象：KEYCODE_HOME 赋值给只读自动变量（大小写不敏感），进入 catch 写 `keyevent_home_error`，命中清理失败正则。
- 修法：改名为 `$HomeKey`，两处引用同步；全脚本扫描只读变量用法 0 命中。
- 自检：`80_home_variable_renamed_no_remove_all` 检查脚本无该赋值/独立引用、`$HomeKey = Invoke-Adb` 存在、无 `--remove-all`。

### H2 tasks.json 明文误报（`Get-TasksJsonSecretCheck` 2360；主调用 3881）

- 现象：`$proxyValue` 是 `http://127.0.0.1:<Port>`，H-03 任务 URI 本身含同一 origin；`tasks.json` 的 `"uris"` 必然命中，导致 `tasksJsonNoPlaintext` 固定 FAIL。
- 核对 Go 源码：`persist.TaskRow` 的 `headers`/`proxy` 为 `omitempty`，`headers_ref`/`proxy_ref` 为 ref 字段；`scheduler.persist()` 仅在对应 ref 为空时写明文（`scheduler.go` persist 分支），ref 派生任务只落 ref；`uris` 是 JSON 数组字符串，包含完整任务 URL。
- 修法：
  - 判据新增 persisted JSON 中 `"headers"\s*:` / `"proxy"\s*:` 敏感值键检查，命中记 `tasks_json_headers_key_present` / `tasks_json_proxy_key_present`，并计入 `NoPlaintext=false`；
  - 保留 ref 存在检查（`headers_ref`/`proxy_ref`）与字面明文检查（占位头值、头名、headers JSON 整串）；
  - 主调用不再把 `$proxyValue` 传入 `-Forbidden`，避免任务 URL 误报；
  - 任务 URL 仍由 refs 与敏感键判据共同约束，未放松。
- 自检：`75_tasks_json_secret_check` 的 good 样例加入 `"uris"` 与完整任务 URL（含 origin 与 throttle 参数）并断言 0 failure；leak/proxyKey/missing 样例分别断言敏感键与明文失败；`86_tasks_json_forbidden_excludes_task_url` 静态核对主调用 `-Forbidden` 不含 `$proxyValue`、敏感键 token 存在。

### H3 pm clear 与 grant 顺序（`cha-w3-test.ps1:3544-3570`）

- 现象：`pm grant POST_NOTIFICATIONS` 在 `pm clear` 之前，clear 重置运行期权限导致授权失效。
- 修法：按 W2c 顺序改为 force-stop → `pm clear`（校验 Success）→ `pm grant` 最多 3 次（每次 500ms 间隔并复查包可见）→ 每次 `dumpsys package` 回读 `POST_NOTIFICATIONS:\s*granted=true`；记录 `notificationPackageGrantedInitial` 与 WARN（若未确认）；EMUI 通知权限弹窗既有处理逻辑保留。
- 自检：`81_clear_before_grant_and_granted_readback` 覆盖 granted=true/false/空解析、脚本内 clear 日志早于 grant 日志、回读标记存在。

## 3. Medium 逐项修法

### M1 引擎预热门（`cha-w3-test.ps1:3666-3716`）

- 新增 `Get-AppNormalStartArgs`、`Get-EnginePrepDecision`（照 W2c，500ms 轮询，默认 20s，`-EnginePrepTimeoutMs` 参数校验 2000..120000）。
- 位置：H-02 get 之后、H-03 主链之前。force-stop → 普通启动（无 extras）→ 轮询前台包名与 `run-as ls -d files/engine` → 日志 `ENGINE_PREP force_stop/normal_start/start/foreground/wait/result=ready`；超时分别以 `engine_not_initialized` / `engine_prep_foreground_timeout` 失败，并留 `engine-timeout-files.txt`。
- 自检：`82_engine_prep_restart_wait_state_machine` 覆盖普通启动参数、wait/ready/timeout/foreground_timeout 与脚本标记。

### M2 headers/proxy put 顺序（`cha-w3-test.ps1:3577-3607`）

- 修法：先发 headers put，轮询 `files/secretstore-probe.log` 到 headers 的 `op=put result=ok readback=match`（20s 上限），记录 `SECRET_PUT_HEADERS_WAIT` 后再发 proxy put，随后轮询两 ref 均命中；最终判据保持两 ref 均 `result=ok readback=match`。
- 自检：`83_secret_put_sequential_wait` 用仅 headers 日志断言 headers ready、proxy not ready；补 proxy 行后两者 ready；核对脚本 marker。

### M3 logcat 判据前清屏（`cha-w3-test.ps1:3720-3724`、`3898-3900`）

- 修法：H-03 主链启动前 `logcat -c` 并记录 exit，非 0 记 `logcat_clear_before_chain_failed`；重启重解析前 force-stop 后 `logcat -c` 并记录 exit，非 0 记 `logcat_clear_before_restart_failed`；两处仍保留各自 resolveSecret 判据与落盘文件。
- 自检：`84_logcat_clear_before_both_checks` 断言脚本内两次清屏调用、两个失败 token 与 chain 清屏日志标记。

### M4 R2 轮询上限（`cha-w3-test.ps1:93`、`4041`）

- 修法：新增 `$R2PollTimeoutSec = 90`，R2 轮询截止改用 `AddSeconds($R2PollTimeoutSec)`；其余 R2 判据不变。
- 自检：`85_r2_poll_timeout_90s` 断言常量 90 与轮询引用。

## 4. Low 处理与留项

- **L1（已做）**：`Invoke-PermissionDialogStep` 在无弹窗且前台连续 2 次回到 app、且已过 2s 时提前返回 `not_found`（detail=`app_foreground`），保留 10s 上限与 permissioncontroller 弹窗点击逻辑。
- **L2（留项）**：`-TimeoutSec` 仍为未消费参数；窗口异常路径由各单条 adb 超时与 `ChainTimeoutSec` 收敛；若后续要作为总截止，需独立设计累计预算。
- **L3（留项）**：warm share 后立即读 tasks.json；当前代码无自动提交（`task.add` 仅 persist、5s 心跳 Flush），若后续引入自动提交，负向判据需等待 >5s 或改查 task.list；本轮保持时间预算。
- **L4（留项）**：abort remove 的 `file_exists=false` 与第二次 remove 独立断言需改 `DebugProbes.kt`，超出本轮只改脚本/文档范围；当前按执行单作为信息项记录。

## 5. 验证证据

环境：Windows x64；目录 `XDownload/mobile/android`；未调用 adb 设备命令；fixture 仅在 HostPreflightOnly 内启动并已停止，当前无残留监听/进程。

| 项 | 命令/范围 | 结果 |
|---|---|---|
| UTF-8 BOM | 读脚本前 3 字节 | `EF BB BF` |
| PS 5.1 Parser | `powershell.exe` ParseFile 脚本 | `ParserErrors=0` |
| SelfTest | `powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\scripts\cha-w3-test.ps1 -SelfTest` | `SELFTEST result=PASS pass=81 fail=0 total=81`，exit 0 |
| WhatIf | 同脚本 `-Apk build\apk\XDownload-Mobile-P2-w3-debug.apk -OutDir build\w3\check-w3fix-whatif4 -WhatIf -Adb B:\dev\android-sdk\platform-tools\adb.exe` | `VERDICT result=WHATIF exit=0 reason=plan_only` |
| HostPreflightOnly | 同脚本 `-HostPreflightOnly -Adb no-such-adb-should-not-be-called`（APK SHA `1F4B6A2C…519A8CE`） | `VERDICT result=HOSTPREFLIGHT exit=0 reason=fixture_health_ok`，fixture 已停止 |
| 明文/整表清理 | 脚本全文 `--remove-all` 字面扫描 | 0 命中 |
| 禁用词 | 本文件、`cha-w3-execution.md`、`cha-w3-test.ps1` 全文按任务给定 14 词表字面扫描 | 0 命中 |

- 说明：本机 PATH 无 adb，WhatIf 复跑显式传 `-Adb` 仅做主机侧存在性校验；WhatIf 分支不调用设备。HostPreflightOnly 用不存在的 adb 名，退出 0 证明未调用 adb。
- 证据目录：`mobile/android/build/w3/check-w3fix-whatif4/`、`mobile/android/build/w3/check-w3fix-hostpreflight3/`（主机侧临时输出，未改 APK）。

## 6. 未决/剩留

- Low L2/L3/L4 见 §4；均不构成开窗前 Hard/Medium 阻塞。
- 设备侧行为仍为 UNVERIFIED：真实窗口需按更新后的 `cha-w3-execution.md` 复跑并留 `result.json`、`secretstore-probe*.log`、`tasks.json`、`fixture-w3.log`、`logcat-hostops-*.txt`、`ENGINE_PREP` 日志。
- 旧脚本 SHA `5841F554…` 仅作历史记录；窗口基线使用 `384E9769…`。
