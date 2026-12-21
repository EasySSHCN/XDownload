# W3 只读静态复核（CH-A 窗口前）

- 范围：只读复核；未改源码/脚本/APK；未开真机、未执行 adb；仅写本报告 `mobile/docs/p1/w3-review.md`。
- 输入：项目/工作区 AGENTS、`cha-w3-execution.md`、`w3-harness-increment.md`、`cha-w3-test.ps1`（3,951 行，自检 74/74）、W2d 成功证据 `cha-w2d-20261220-1503/` 与 W2c 修复脚本，以及 H-02/H-03/分享/R2 对应 Kotlin/Go/fixture 实现。
- 结论：**先修后放行**。当前脚本有 3 个 High，正常路径即会触发（收尾误判、H-03 零明文误报、通知授权顺序回退），修前开窗会把窗口耗在脚本自身。Medium 4 项建议同批处理。修后 15–25 min 预算充足，正常路径预计 4–6 min。

## 1. 问题清单（High=3 / Medium=4 / Low=4）

**High（必修，开窗前）**

- **H1** `cha-w3-test.ps1:3072`（异常记录 3074；清理判定 3177；finally 3887-3892）：把 `KEYCODE_HOME` 返回值赋给只读自动变量 `$HOME`，任何设备运行都会在收尾进入 catch，写入 `keyevent_home_error`；该串命中清理失败正则，干净路径也会由 PASS 改为 FAIL。触发：所有 `$script:Started=true` 的窗口。修法：改名 `$HomeKey`（照 `cha-w2-test.ps1:2953`），可移植 W2 的自检 73。窗口影响：修复 0s；不修则整窗结论误判。
- **H2** `cha-w3-test.ps1:3666`（`Get-TasksJsonSecretCheck` 2311-2312；`$proxyValue` 3218）：把 `$proxyValue`（`http://127.0.0.1:<Port>`）整串当“禁用明文”做 `Contains`；但 H-03 任务 URI 本身含同一 origin（`scheduler.go:980-982` 持久化 URIs），`tasks.json` 必命中，`tasksJsonNoPlaintext` 固定 FAIL。SelfTest 75（2916-2919）的 good 样例未含 `uris`，未暴露。触发：H-03 主链完成后的 tasks.json 判据。修法：改为断言 tasks.json 不存在 `"proxy"`/`"headers"` 键（或让 proxy 值与任务 URL 不同串，例如加独立路径）。窗口影响：修复 0s；不修则 H-03 必败。
- **H3** `cha-w3-test.ps1:3412-3429`：`pm grant POST_NOTIFICATIONS` 在 `pm clear` 之前；clear 重置运行期权限，授权随即作废，冷启又会弹通知权限窗。W2c 已有实证并改为 clear→grant（`cha-w2-test.ps1:3285-3308`；`cha-w2-execution.md:13`），本脚本回退到旧顺序。触发：H-02 首次 put、restart get、分享冷启。修法：force-stop→pm clear→grant 重试→`dumpsys package` 读 granted=true。窗口影响：+0~1s；消除弹窗对 dump/intent 的干扰，并省去 H-03 无弹窗时的 10s 空轮询。

**Medium（建议同批修）**

- **M1** `cha-w3-test.ps1:3481-3524`：H-03 前无 W2c 的 `ENGINE_PREP` 门（无前台/`files/engine` 轮询）；H-02 restart get 只提供约 3s 预热，绑定慢时靠 P1ChainHarness 25s ready 等待兜底，期间缺少明确证据。触发：H-02 get 到 H-03 间隔短且 :engine 绑定慢。修法：chain 前 500ms 轮询前台包名与 `run-as ls -d files/engine`，20s 阈值（复用 W2c 逻辑）。窗口影响：就绪时 +0~1s；异常时避免 25s 空等。
- **M2** `cha-w3-test.ps1:3432-3437` + `MainActivity.kt:251-252`：headers/proxy 两次 put 紧邻发出，未等第一次 put 落日志；每次探针新建 `AndroidSecretStore`，锁为实例级（`AndroidSecretStore.kt:41-43,198-229`），首次 Keystore alias 生成/提交存在并发窗口。触发：首装后首次建钥较慢，第二次 am start 追上前一次线程。修法：先轮询到 headers `op=put ... readback=match` 再发 proxy put（+约 0.5s），或 app 探针改用单例 store/共享锁。窗口影响：+0.5s；避免偶发 put/读回失败。
- **M3** `cha-w3-test.ps1:3672-3701`：链中 logcat 前未清屏；重启重解析虽 `logcat -c`，但退出码未纳入判据（3683-3701）。触发：日志缓冲已有历史 `resolveSecret ok`，或 `logcat -c` 未成功/被 ROM 限制。修法：H-03 前与 restart 前各清一次并断言 exit=0，或按本次启动时间戳过滤。窗口影响：+1~2s；否则存在假绿/假红。
- **M4** `cha-w3-test.ps1:3825` 对照 `DebugProbes.kt:207,245,290`：脚本等 R2 `step=finish` 60s，但探针内 ready 15s + private complete 30s + abort active 15s + settings 往返，慢路径可超过 60s，导致 finish 已写而脚本先判超时。触发：任一子等待接近上限。修法：poll 上限改 90s（或内部各超时之和+余量）。窗口影响：正常 0s；失败路径避免误判。

**Low（记录/可选）**

- **L1** `cha-w3-test.ps1:2149-2234`（调用 3524）：无弹窗时也跑满 10s 再返回 `not_found`；授权顺序修正后，H-03 会固定多花约 10s。修法：TimeoutMs 调至 2500-3000ms，或发现前台回到 app 即提前结束。影响：-8~10s。
- **L2** `cha-w3-test.ps1:45`：`-TimeoutSec` 声明后未被消费，主流程只用 `-ChainTimeoutSec`（3536），全局窗口上限缺失。触发：多步各自超时叠加。修法：删除该参数或用于总截止；单条 adb 已限 30s/60s，异常路径仍会收敛。影响：0s（仅口径）。
- **L3** `cha-w3-test.ps1:3808-3813`：warm share 后立即读 tasks.json 判未自动提交；`task.add` 只 `persist`、不立即 Flush（`scheduler.go:764`；5s 心跳），若将来存在自动提交，负向判据有约 5s 盲窗。当前代码无自动提交（`MainActivity.kt:344-363,466-493`），不构成本版缺陷。修法：如需强化，等待 >5s 或改查 task.list/内存列表。影响：+5s（可不做）。
- **L4** `DebugProbes.kt:300-316`：abort remove 只判 `ok`，未查 `files/downloads/r2-probe-abort.bin` 已删；第二次 remove 的 `ok=true` 无条件写，结果仅进 detail，不构成幂等硬断言（执行单定位为信息项）。触发：删除回调未删部分文件或第二次行为异常。修法：按 private remove 同口径加 `file_exists=false`，并单独记录第二次结果。影响：0s（证据增强）。

## 2. 已排除项（核对无误）

- **启动/选树**：W3 无 SAF picker；探针均用显式组件 `-n cn.xdownload.mobile.dev/cn.xdownload.mobile.MainActivity`；P1ChainHarness 有进程内 `AtomicBoolean` once 守卫和 25s `repository.ready` 等待（`P1ChainHarness.kt:67,77,131`）；不存在选树抢跑。
- **SecretStore 路径与值**：脚本 `shared_prefs/xd_secret_store.xml`、`secret.<ref>` 与实际 `PREFS_NAME=xd_secret_store`、`PREF_PREFIX=secret.` 一致（`AndroidSecretStore.kt:296,299`；脚本 86、3467-3475）；ref 正则脚本 2240-2243 与 `SecretStoreRules` 一致；headers JSON 与 proxy URL 均满足 Go 校验。
- **SecretStore 零明文（XML）**：Base64 字母表不含 `-`、`:`、`/`，`$HeaderName`/`$HeaderProbeValue`/`$proxyValue` 与密文偶合的概率可忽略；probe 日志只写 ref/长度/字节数（`MainActivity.kt:306-319`）。
- **H-02 重启/删除**：force-stop→重开→仅带 ref 的 get 断言 `readback=present`；remove→get 断言 `absent`，均取对应 op/ref 的最后一条完整记录。重启只 get headers 与执行单一致；proxy 由 H-03 的 :engine resolve 覆盖。
- **跨进程 resolveSecret**：EngineService 在 `:engine` 构造 `AndroidHostOps` 并注册（`EngineService.kt:122-144`）；成功日志 tag `XdAndroidHostOps`（`AndroidHostOps.kt:669,729`）；W2d logcat 已证 app 日志可见（service pid 21418 / UI pid 21371），脚本 `logcat -d -v time -s XdAndroidHostOps` 与 tag/格式匹配。
- **H-03 契约**：`TaskAddOptions(headersRef,proxyRef)` 字段与 `XdModels.kt:80-81`、`EngineJson.kt:111-112`、`P1ChainHarness.kt:140-143` 一致；Go `resolveTaskSecretsWith`（`hostops.go:230-265`）解析并校验，proxy 经 `http.ProxyURL` 注入（`scheduler_edit.go:530`）。
- **fixture 契约**：`--log-header` 先转小写并校验（`server.mjs:138-145`），按 UTF-8 头值算 SHA-256（747-750）；请求行为绝对 URI 时加 `note=proxy_absolute_form`（743）；脚本头值哈希与判定串（3216-3217、2319-2336）一致；同源 fixture 充当 HTTP 代理可行。
- **tasks.json 路径/时序**：EngineService 的 dataDir 为 `files/engine`（96-104），持久化文件为 `<dataDir>/db/tasks.json`（`persist.go:213`）；W2d `device-files.txt:1-4` 已证该路径实际存在；终态先 persist/Flush 再通知（`scheduler.go:1538-1549`），链后再读有余量。
- **分享**：Manifest 的 `singleTask`/`exported`/`ACTION_SEND`/`text/plain` 均在（`AndroidManifest.xml:20-38`）；冷启 `onCreate`、运行中 `onNewIntent`；probe 日志按 via 取最后一条并校验对应片段；`pendingShare` 只预填、不自动提交，弹层以 `sheetSeed` 重建替换（`MainActivity.kt:344-363,466-493`）；dump 为证据项。
- **R2**：`mediastore:downloads` 为合法默认目标，`bogus:target` 返回 E_UNSUPPORTED，baseline 可恢复（`settings.go:26,294-299`）；private remove 检查 `files/downloads/r2-probe-private.bin` 不存在；abort 等 `completedBytes>0` 后 remove；第二次 remove 作为信息项；探针有 `BuildConfig.DEBUG` 且要求 `xdR2Probe`。
- **收尾/包边界**：reverse 只删本端口（3048-3058），全文无整表清理参数；force-stop→KEYCODE_HOME→pm clear→uninstall（3068-3129）；真实包只出现在只读包列表核对（3148-3169）；`Test-AdbDeviceOnline` 的默认 serial 已修（413-430）；自动变量扫描仅 H1 一处。
- **未覆盖边界**：W3 为 fresh install + pm clear，旧明文迁移未在设备触发（仅主机 Go 测试覆盖）；“重启”是 force-stop 后的进程重启，不是设备重启；H-02 设备重启持久性不在本窗。

## 3. 窗口预算与超时

- 正常路径约 4–6 min：安装/清理 1–2 min，H-02+H-03 2–3 min，分享 1–2 min，R2 1 min，收尾 1 min；15–25 min 余量充足。H-03 关键路径约 18–25s（12s 限速 + 冻结 2s + 启停开销）。
- 串行即可，无有意义的并行缩短点；修 H3 后弹窗消除，L1 可再省约 10s；M2 串行首 put 只加约 0.5s。
- 所有 adb 调用经超时封装（276-381），throw 进入 finally 收尾（3885-3896），轮询有截止时间，异常路径能快速收敛；单条 adb 可能让轮询检查晚一个 timeout，但不挂死。`-TimeoutSec` 未接入，见 L2。

## 4. 给 W3 runner

- **运行期不读 `run.log`**；只看脚本 stdout/控制台。`fixture-stdout.raw.log`/`fixture-stderr.raw.log` 同样不要运行期读；脚本对 `fixture.log` 的共享读是设计内行为。结束后再读 `run.log`、`result.json`。
- 关注行：`SECRET_PUT`、`SECRET_GET_AFTER_RESTART`、`SECRET_DELETE`、`FIXTURE_INJECTION`、`TASKS_JSON`、`LOGCAT_CHAIN`、`RESTART_RERESOLVE`、`SHARE_COLD`、`SHARE_WARM`、`SHARE_NOT_SUBMITTED`、`R2_PROBE`、`PERMISSION_DIALOG`、`cleanup`、`VERDICT`；若采纳 M1，另看 `ENGINE_PREP`。
- 判定看 `result.json.w3` 逐项；`-SkipShare`/`-SkipR2` 时对应项为 `NOT_RUN`，而 `w3.status` 仍可能为 PASS，不可只看总状态。
- 开窗前核对脚本 SHA 与执行单一致（当前 `5841F554…7B5FBE`，3,951 行）；修 H1-H3 后 SHA 会变化，须重跑 SelfTest/WhatIf 并更新执行单，旧 SHA 不再作窗口基线。
- 失败一次即让脚本走 finally 收尾；随后由 runner 释放 CH-A，同窗不反复重跑。权限窗若意外出现，让脚本按前台包名断言处理并记录 `PERMISSION_DIALOG`，不手动点。

## 5. 禁用词自检

- 按任务给定 14 词表（不复写词面）对 `w3-review.md` 全文做字面扫描：0 命中；范围=本报告全文；维度=字面量子串（含中英文对应词）。
- 本次仅写本报告；源码、脚本、APK 保持原样；未执行 adb 或设备命令。
