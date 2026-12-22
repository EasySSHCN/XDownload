# CH-A W3 窗口执行单（设备端到端：H-02 / H-03 / 分享 / R2）

- 日期：2026-12-20；状态：已按只读复核 `w3-review.md` 修复 H1-H3/M1-M4（详见 `w3-fix.md`），脚本与执行单定稿，待 LEAD 审批；未开真机、未执行任何 adb 命令。
- 范围：H-02 SecretStore 设备项（put→密文→重启→get→delete）、H-03 设备端到端（headersRef/proxyRef→下载→tasks.json 无明文+ref→重启重解析）、分享接收（冷启/运行中预填、不自动提交）、R2（defaultTargetRef 合法/非法/恢复、private 删除、下载中 abort remove）、D-06（新候选 APK 与脚本绑定）。
- 不含：W2 SAF 选树（另窗 `cha-w2-test.ps1`）、W3 后台长跑/开机/权限撤销/通知动作（R4/R7，后续窗口）、W1 R6a/R6b。
- 新候选 APK：`mobile/android/build/apk/XDownload-Mobile-P2-w3-debug.apk`（**68,987,242 bytes**，SHA-256 `1F4B6A2C55EFAA8440B928098559AEF72CE9A7A5E0B59206D75C467F3519A8CE`；新清单 `build/w3/SHA256SUMS.txt`）；不覆盖冻结件 `3679C017…F2D8DCD` 与其它 APK。
- 脚本：`mobile/android/scripts/cha-w3-test.ps1`（4,167 行 / 283,869 bytes，SHA-256 `384E97696FBE39BB3B5D9543AFFBFFAFF031444338A2DE20D40D2C2127993D6A`；UTF-8 BOM `EF BB BF`；PS 5.1 Parser 0 错）。
- 脚本自检：`SELFTEST result=PASS pass=81 fail=0 total=81`；`-WhatIf` exit 0（本机 PATH 无 adb，WhatIf 复跑显式传 `-Adb B:\dev\android-sdk\platform-tools\adb.exe` 做主机侧存在性校验，未调用设备）；`-HostPreflightOnly -Adb no-such-adb-should-not-be-called` exit 0（fixture 已停，未调用 adb）。脚本无 `--remove-all`。
- 通道：CH-A（Mate 40 Pro，WiFi adb `192.168.200.161:5555`）；需 `coord_apply CH-A` → LEAD `coord_approve`；**排在 DshMobile 之后**；单项目单通道。
- 预计时长：15–25 min（安装/清理 3 min、H-02/H-03 8–12 min、分享 2–3 min、R2 2–3 min、收尾 2 min）。
- 窗口红线：禁止 `svc wifi disable`（会断 WiFi adb）；禁止 `adb reverse --remove-all`（仅删本脚本端口）；真实包 `cn.xdownload.mobile` 零操作（只读包列表核对）；`cn.xdownload.mobile.dev` 收尾卸载。

## 1. 推荐命令（窗口内以实际 `-OutDir` 为准）

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File `
  mobile/android/scripts/cha-w3-test.ps1 `
  -Serial 192.168.200.161:5555 -Port 18770 `
  -Apk mobile/android/build/apk/XDownload-Mobile-P2-w3-debug.apk `
  -ExpectedSha256 1F4B6A2C55EFAA8440B928098559AEF72CE9A7A5E0B59206D75C467F3519A8CE
```

- 可选：`-SkipR2`、`-SkipShare`、`-HeadersRef`/`-ProxyRef`（默认 `xd-probe-headers`/`xd-probe-proxy`，仅 ref 名，非密钥）、`-ChainTimeoutSec 90`。
- 主机预检：APK 大小/SHA 对 `build/w3/SHA256SUMS.txt` 复算；脚本 SHA 复算；`coord_status=active`；不执行设备动作。

## 2. 脚本步骤（按序，全自动，无人工选树）

1. 设备在线/解锁/前台预检 → 启动 fixture-server（`--log-header X-Xd-Probe`，记录请求头值 SHA-256 与 `note=proxy_absolute_form`）→ `adb reverse` 仅本端口（已存在即 ABORT）→ 安装 dev APK → force-stop → `pm clear` → `pm grant POST_NOTIFICATIONS`（最多 3 次，每次回读 `dumpsys package` 的 `POST_NOTIFICATIONS: granted=true` 并记录）。
2. **H-02 put**：`am start -W -n cn.xdownload.mobile.dev/cn.xdownload.mobile.MainActivity --es xdSecretRef xd-probe-headers --es xdSecretValue '{"X-Xd-Probe":"<占位值>"}'`；先轮询 `run-as cat files/secretstore-probe.log` 到 headers 的 `op=put result=ok readback=match`，再发 proxy ref 同法 put（值为 `http://127.0.0.1:<port>`）；再轮询到两 ref 均命中。
3. **密文核对**：`run-as cat shared_prefs/xd_secret_store.xml` 保存为 `secret-store-prefs.xml`；要求含 `secret.<ref>` 两键、≥2 个 `v1:<B64IV>:<B64CT>` 信封；不含占位头值/头名/代理 URL（证据只记计数与 bool，不回显值）。
4. **重启后 get**：force-stop → 无 extra `am start -W` → `--es xdSecretRef <headersRef>`；轮询探针日志要求 `op=get result=ok readback=present`。
5. **引擎预热门（M1）**：H-02 get 后 force-stop → 普通启动（无 extra）→ 500ms 轮询：app 前台且 `run-as ls -d files/engine` 存在，≤20s（`-EnginePrepTimeoutMs`，默认 20000）；日志 `ENGINE_PREP force_stop/normal_start/wait/result=ready`；超时按 `engine_not_initialized` / `engine_prep_foreground_timeout` 失败并留 `engine-timeout-files.txt`。
6. **H-03 主链**：`logcat -c` 并断言 exit=0（M3）→ `am start -W -n ... --es xdP1Url '<http://127.0.0.1:port/files/p1-chain.bin?size=6291456&seed=7&throttleBps=524288>' --es xdP1HeadersRef xd-probe-headers --es xdP1ProxyRef xd-probe-proxy`；处理通知权限弹窗；轮询 `run-as cat files/p1-chain.log` 到 PASS/FAIL（8 列单调、add/downloading/paused-frozen(stableMs≥2000)/resumed/completed、total=6291456）。
7. **H-03 证据**：①`fixture.log` 要求至少 1 条 `REQ` 含 `hdr.x-xd-probe=<SHA256(占位头值)>` 且至少 1 条 `note=proxy_absolute_form`（头部真实注入 + 代理真实生效）；②`run-as cat files/engine/db/tasks.json` 要求含 `"headers_ref": "<ref>"`、`"proxy_ref": "<ref>"`，且不含 `"headers"`/`"proxy"` 值键、不含占位头值/头名（任务 URL 在 `uris` 中属正常态，不作明文误判；`tasks-json.txt` 仅本地证据）；③`logcat -d -s XdAndroidHostOps` 含 `resolveSecret ok key=headers ref=<ref>` 与 `key=proxy ref=<ref>`（清屏后捕获）。
8. **重启重解析**：force-stop → `logcat -c` 并断言 exit=0 → 无 extra `am start -W` → 20s 内轮询 logcat 再出现两条 `resolveSecret ok`（引擎启动 rehydrate 经 SecretStore 重解析成功）；`result.json.w3.restartReresolve=PASS`。
9. **H-02 delete**：`--es xdSecretRef <ref> --ez xdSecretDelete true` → 要求 `op=remove result=ok readback=absent`；随后 `--es xdSecretRef <ref>` 要求 `op=get ... readback=absent`。
10. **分享冷启**：force-stop → `am start -W -a android.intent.action.SEND -t text/plain --es android.intent.extra.TEXT '<...share.bin?size=1024&seed=3>' -n cn.xdownload.mobile.dev/cn.xdownload.mobile.MainActivity` → 探针 `files/share-probe.log` 新行 `via=onCreate result=links text=…seed=3`；`uiautomator dump` 存 `share-cold-dump.xml` 并核对 URL 预填。
11. **分享运行中**：不杀进程，发送 `...seed=4` → 探针 `via=onNewIntent result=links text=…seed=4`；dump 存 `share-warm-dump.xml`；`tasks.json` 不含 `share.bin`（未自动提交）。
12. **R2 探针**（默认执行；`-SkipR2` 可跳过）：`am start -W -n ... --es xdR2Probe true --es xdR2Url '<262144B fixture>' --es xdR2AbortUrl '<2MiB@64KiB/s fixture>'`；轮询 `run-as cat files/r2-probe.log` 到 `step=finish`（上限 90s）；要求 `settings_patch_valid_mediastore`、`settings_patch_invalid_rejected`、`settings_patch_restore`、`task_private_remove`（file_exists=false）、`task_abort_remove` 均 `ok=true` 且 `finish ok=true`；`task_abort_remove_repeat` 记录第二次 remove 结果（ok 或业务错误码均记录为信息项）。
13. **收尾（finally，无论成败）**：停 fixture（按本脚本 PID）→ `adb reverse --remove tcp:<port>`（仅本端口，回读 `reverse --list`）→ force-stop → KEYCODE_HOME（`$HomeKey`）→ `pm clear cn.xdownload.mobile.dev` → `adb uninstall cn.xdownload.mobile.dev` → 回读 `pm list packages` 仅 `cn.xdownload.mobile`；`pm clear` 已清除 app 私有探针日志/密钥 prefs/下载文件，私有测试文件随清数据消失。

## 3. 判据（全部满足才 PASS；exit 0）

| 项 | 判据（`result.json.w3` / `hostops_criteria.failures`） |
|---|---|
| H-02 put | `secretPutHeaders=PASS`、`secretPutProxy=PASS`（probe 日志 `op=put result=ok readback=match`） |
| H-02 密文 | `secretPrefsEnvelope=PASS`（≥2 个 `v1:` 信封）、`secretPrefsNoPlaintext=PASS`（无占位头值/头名/代理 URL） |
| H-02 重启 | `secretGetAfterRestart=PASS`（`op=get result=ok readback=present`） |
| H-02 删除 | `secretDelete=PASS`（`op=remove result=ok readback=absent`）、`secretGetAfterDelete=PASS`（`op=get readback=absent`） |
| H-03 链 | `chainTerminal=PASS`；8 列单调；paused-frozen stableMs≥2000；completed=6291456；p1-chain.log 原样留档 |
| H-03 注入 | `fixtureHeaderInjected=PASS`（`hdr.x-xd-probe=<sha>`）、`fixtureProxyInjected=PASS`（`note=proxy_absolute_form`） |
| H-03 零明文 | `tasksJsonRefs=PASS`（headers_ref+proxy_ref）、`tasksJsonNoPlaintext=PASS`（无 `"headers"`/`"proxy"` 值键、无占位头值/头名；任务 URL 在 `uris` 中属正常态） |
| H-03 重启 | `restartReresolve=PASS`（logcat 重启后再现两条 `resolveSecret ok`） |
| 分享 | `shareCold=PASS`、`shareWarm=PASS`（探针日志 `via=onCreate`/`via=onNewIntent` + `result=links` + 对应 URL 文本）；dump 预填结果记 `shareColdDumpPrefill`/`shareWarmDumpPrefill`（证据项）；`shareNotSubmitted=PASS` |
| R2（未跳过时） | `r2=PASS`（五个必需 step 全 `ok=true` + `finish ok=true`）；跳过时记 `NOT_RUN` 并在回执注明 |
| 收尾 | `cleanupIssues` 为空：仅本端口 reverse 已删、dev 包已卸载、`pm list packages` 仅真实包；`cleanup.log` 留档 |

- 说明：H-03 的明文检查范围为 `files/engine/db/tasks.json`、SharedPreferences `xd_secret_store.xml`、`secretstore-probe.log`（只含 ref/字节数/readback）与 fixture 日志（只含头值 SHA-256）；fixture 运行期被重定向的 `fixture-stdout.raw.log` 不进判据。

## 4. 失败留证与回执

- 失败时 `Get-FailureExtras` 抓 uiautomator dump、logcat（含 `XdP1Harness|XdEngineRepo|XdEngineClient|XdEngineService|XdAndroidHostOps|XdDebugProbe|XdSafVerify`）、通知与截图；`finally` 仍执行收尾；`result.json` 记 `result=FAIL/ABORT`、`reason`、`w3.failures`、`cleanupIssues`。
- 离线短路：`Test-AdbDeviceOnline` 无参回落脚本全局 serial；真实离线时停 fixture、跳过设备侧清理并记 `DEVICE_OFFLINE`。
- 回执须注明：APK SHA、脚本 SHA、`result.json` 路径、`w3` 各项状态、是否已卸载 `cn.xdownload.mobile.dev`、真实包零操作确认、CH-A 已释放。
- 已知设备前提风险：若 ROM 的 logcat 过滤/`-s` 标签行为异常导致 `restartReresolve` 无行，先保留 `logcat-hostops-*.txt` 与 `tasks.json`，按 FAIL 记录原因，不在窗口内反复重启试错。

## 5. 与 W2 的边界

- W2（`cha-w2-test.ps1`）：SAF 选树、`saf:` 落盘、`files/saf-verify.log` 硬判据；W3 不选树、不碰 SAF。
- W3 的 H-02/H-03/R2/分享与 W2 互不替代：W2 首轮证据不转移为 W3 PASS；W3 结果与 W2 历史候选绑定分别记录（D-06）。
- W3 不覆盖冻结 APK/旧脚本/主清单：新增 `build/apk/XDownload-Mobile-P2-w3-debug.apk` 与 `build/w3/SHA256SUMS.txt`；W2 脚本修复以新 SHA 单列，旧 SHA `2113FB…92371` 作为历史记录保留。
