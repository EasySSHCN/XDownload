# S-01 no-listen app 内探针增量（2026-12-20，主机侧准备，未开真机）

- 状态：**主机侧准备完成**；未开真机、未执行 adb 设备命令、未占用通道；app 域能否读 `/proc/self/net/tcp|tcp6` 与 `/proc/self/ns/net` **仍未知（待下一可行设备窗口实测）**。本增量不声称设备 PASS，不关闭 S-01 no-listen MUST 子项。
- 依据：`p1-lead-review-round3-20261220.md`（S-01 子项 DEFERRED，下一可行真机窗补证）；上一窗 `evidence/cha-s01-nolisten-20261220-2127/result.json`：`readlink/ls -l /proc/<pid>/ns/net` 对 main/engine 均 `Permission denied`、`netns_proof_failed`，shell 侧视图 4/4 读取成功（appUid LISTEN tcp/tcp6=0，otherUid 对照 16/19 行）。按 LEAD 裁定转 **app 进程内探针** 方案。
- 冻结保护（已核）：`p1-review-criteria.md`、`p1-evidence-index`、P1 证据目录、既有 16 个 APK（含 `5A32A167…`/`BDC56F73…`/`4D6F0047…`/`FFAE2F8D…`）、既有 `cha-s01-nolisten-test.ps1`（`09C5259A…`）、`AndroidManifest.xml`（`4D7AED39…`）均未改；未改 Go 引擎与契约。

## 1. 根因与方案

- 上一窗失败点在 **shell 读 app PID 的 `/proc/<pid>/ns/net` 被 SELinux 拒**（`netns_proof_failed`），而非 proc net 表读取本身。
- 新方案：让 main 与 `:engine` 两个 app 进程各自在**自身域内**读 `/proc/self/ns/net`（readlink 优先，`Os.stat` 取 `st_ino` 兜底）与 `/proc/self/net/tcp|tcp6`，写 app 私有 `files/s01-net-probe-<main|engine>.log`（单行 key=value，`complete=1` 结尾）与原始表 `files/s01-net-probe-<role>-tcp.txt` / `-tcp6.txt`（读失败写 `-tcp.err.txt`）；脚本经 `run-as cn.xdownload.mobile.dev cat files/...` 取证，再由 `adb shell readlink /proc/self/ns/net` 取 shell inode，要求 **main == engine == shell**。
- 触发链：`am start -W -n cn.xdownload.mobile.dev/cn.xdownload.mobile.MainActivity --ez xdS01NetProbe true` → `MainActivity`（onCreate/onNewIntent 的 `BuildConfig.DEBUG` 块）调用 `S01NetProbe.maybeRunMain()` → 子线程跑 main 探针 + 前台 `startService(EngineService.ACTION_S01_NET_PROBE)` → `EngineService.onStartCommand`（`:engine` 进程，`BuildConfig.DEBUG` 守卫）同步跑 engine 探针。服务在引擎就绪后已存在，`startService` 仅投递 action；触发结果写 `files/s01-net-probe-trigger.log`。

## 2. 改动清单（仅 debug 行为）

| 文件 | 改动 |
|---|---|
| `app/src/main/java/cn/xdownload/mobile/S01NetProbeParser.kt`（新增，纯 Kotlin） | netns inode 解析；`/proc/net/tcp*` 表头校验（local_address / rem(ote)_address / st / uid）+ 数据列固定列解析（local=1、st=3、uid=7、inode=9，与旧脚本口径一致）；key=value 编解码；最终判据 `evaluateGate`。无 Android 依赖，可 JVM 单测。 |
| `app/src/main/java/cn/xdownload/mobile/S01NetProbe.kt`（新增） | `maybeRunMain` / `runProbe`：`BuildConfig.DEBUG` 守卫；采集 self `pid/appUid/processName/model/sdkInt`、netns（`readSymbolicLink` 失败回退 `Os.stat`，记录 method/raw/readlink/stat 错误）、`/proc/self/net/tcp|tcp6` 读取/解析/原始落盘；错误文本（含 `EACCES (Permission denied)` 等 errno 文本）逐项记录；原子写日志（tmp+rename，`complete=1` 最后）。不输出密钥。 |
| `app/src/main/java/cn/xdownload/mobile/MainActivity.kt`（修改） | onCreate 与 onNewIntent 的 debug 块各加一行 `S01NetProbe.maybeRunMain(applicationContext, intent)`；`BuildConfig.DEBUG` 外层守卫 + 探针内部守卫双保险。 |
| `app/src/main/java/cn/xdownload/mobile/engine/EngineService.kt`（修改） | import `BuildConfig`/`S01NetProbe`；`onStartCommand` 首部 `if (BuildConfig.DEBUG && action == ACTION_S01_NET_PROBE) { S01NetProbe.runProbe(applicationContext, "engine"); return START_NOT_STICKY }`；新增常量 `ACTION_S01_NET_PROBE = "cn.xdownload.mobile.action.S01_NET_PROBE"`。release 下该 action 走原 `when` 无分支，零行为。 |
| `app/src/test/java/cn/xdownload/mobile/S01NetProbeParseTest.kt`（新增） | 20 个 JVM 单测：netns 解析/非法值；tcp/tcp6 表（含 LISTEN、无 app 行、`remote_address` 表头、缺表头、仅表头、坏行跳过）；key=value 编解码；`evaluateGate` 通过/各类失败（netns 不等、缺 inode、缺 shell inode、app LISTEN tcp/tcp6、读失败、otherUid 对照缺失、日志缺失/未完成/角色错、uid 不符/非法、计数缺失）。 |

探针日志字段（单行）：`proc`、`time`、`pid`、`appUid`、`processName`、`model`、`sdkInt`、`netnsInode`、`netnsRaw`、`netnsMethod`、`netnsPath`、`netnsReadlinkOk/Raw/Error`、`netnsStatOk/Error`、`tcpReadOk/ReadError/Path/Rows/HeaderOk/ParseOk/ParseReason/TotalListenCount/appUidRows/listenCount/otherUidRows/otherUidListenCount`、`tcp6ReadOk/ReadError/Path/Rows/HeaderOk/ParseOk/ParseReason/TotalListenCount/appUidRows6/tcp6ListenCount/otherUidRows6/otherUidListenCount6`、`error`、`complete=1`。

## 3. 新脚本 `cha-s01-appprobe-test.ps1`

- 位置：`mobile/android/scripts/cha-s01-appprobe-test.ps1`；**1,520 行 / 87,842 B / SHA-256 `AE411AB418FDAFE4B9D05A14E099C8FEBC1FCF94EB67E68EEB94A6097A6234CC`**；UTF-8 BOM `EF BB BF`；PS 5.1 Parser 0 错；旧脚本 `cha-s01-nolisten-test.ps1` 保持 `09C5259A…` 未动。
- APK 绑定：默认 `build/apk/XDownload-Mobile-P2-s01probe-debug.apk`，默认期望 SHA/size 从 `build/p2s01/SHA256SUMS.txt` 取；可用 `-ExpectedSha256` / `-ExpectedSize` 覆盖；不符即主机侧失败。
- 主流程：主机校验（APK size/SHA、manifest、脚本接线）→ `adb devices` 在线 → 亮屏/未锁 → 真实包只读基线 `1.4.17/vc1041700` → dev 不在机预检 → `install -r` → 包可见 → `pm clear` → `pm grant POST_NOTIFICATIONS` 回读 `granted=true` → dev uid（`run-as id -u` + `dumpsys` 交叉核）→ 普通启动 → 等 dev 前台 → 等引擎就绪（`:engine` 进程 + `files/engine` + `EngineService` 记录，≤30s）→ 触发探针 → 轮询 `run-as cat files/s01-net-probe-main.log` / `engine.log` 至 `complete=1` 且 `proc` 匹配（各 ≤20s）→ 取触发日志/原始 tcp/tcp6 表/err 文件 → `readlink /proc/self/ns/net`（空/失败回退 `ls -l`）→ 判据。
- 判据（全部满足才 PASS）：main 与 engine 探针日志均 `complete=1` 且 `proc` 正确；两者 `netnsInode` 非空且 **main == engine == shell inode**；两探针 `tcpReadOk=tcp6ReadOk=true`、`tcpParseOk=tcp6ParseOk=true`；`listenCount=0` 且 `tcp6ListenCount=0`；`otherUidRows>0` 且 `otherUidRows6>0`（表完整对照）；`appUid` 合法且等于设备 dev uid；`result=PASS`、`failures=[]`、`cleanupIssues=[]`。
- 失败兜底：探针日志缺失/超时、读取/解析失败、netns 不等、app LISTEN 非 0、otherUid 对照缺失、uid 不符 → `result=FAIL` 并保留日志/原始表/err/logcat/ps/dumpsys 原样；不补位、不用 shell 全局表替代判据。
- 收尾（finally，在线）：`am force-stop cn.xdownload.mobile.dev` → `input keyevent KEYCODE_HOME` → `pm clear` → `adb uninstall cn.xdownload.mobile.dev`（清理前若 dev 在机就执行）→ 回读 dev 不在机、xdownload 仅 `cn.xdownload.mobile`、真实包 `1.4.17/vc1041700` 保持 → `rm -f /sdcard/xd-s01-perm.xml` 并回读 absent。真实包全程只读；不启 fixture、不建 reverse、无整表 reverse 清理。
- 离线安全开关：`-WhatIf`（exit 0，`RESULT=WHATIF REASON=plan_only`）、`-HostPreflightOnly`（exit 0，`adbInvoked=false`）、`-SelfTest`（exit 0，34/34 PASS）。运行期 run.log 只写不读。

## 4. 构建与自检（Actual）

- 构建前检查：`DshMobile/apps/android` 的 Gradle 8.10.2 构建已于 21:33 结束；XDownload Android 无其它构建进程。随后执行 `.\gradlew.bat :app:assembleDebug :app:testDebugUnitTest --console=plain --no-daemon`（`--no-daemon`），BUILD SUCCESSFUL。
- 首次 `packageDebug` 产物在 `classes4.dex` 前出现 **zipflinger 空洞（577,030 B）**；已删除本次 `app/build/outputs/apk/debug/app-debug.apk` 后重跑 `:app:assembleDebug :app:testDebugUnitTest` → BUILD SUCCESSFUL（`packageDebug` 实际执行），复检 `zipfile.testzip()=None`、120 条目、无空洞（最大间隙为 EOCD 4096 对齐）。
- 单测：`TEST-*.xml` 汇总 **98 tests / 0 failures / 0 errors / 0 skipped（13 个测试类）**；新增 `S01NetProbeParseTest` **20/0/0/0**（21:43 最终 XML 统计；单测任务在重打时 UP-TO-DATE）。
- 新 APK（另存，不覆盖任何既有 APK）：`mobile/android/build/apk/XDownload-Mobile-P2-s01probe-debug.apk`，**69,240,030 B / SHA-256 `1EB47AADDAAFFC1F589F8E15F5DF9A429B791092683E11E198C9EEE12E903C85`**；`classes3.dex` 内命中 `S01NetProbe`/`xdS01NetProbe`/`ACTION_S01_NET_PROBE`/`s01-net-probe-main.log`。
- 新清单：`mobile/android/build/p2s01/SHA256SUMS.txt`（`1EB4…3C85  69240030  XDownload-Mobile-P2-s01probe-debug.apk`，SHA-256 `F585A94F321C75C7A6D0894B1EA3D11BF3BBAAF8292033B4229FA41ABFED39ED`）；构建记录 `build/p2s01/BUILD-INFO.txt`、日志 `build/p2s01/gradle-build*.log`。
- 脚本自检：`-SelfTest` → `SELFTEST result=PASS pass=34 fail=0 total=34`，exit 0；`-WhatIf` → exit 0、`result=WHATIF reason=plan_only failures=0`；`-HostPreflightOnly -Adb no-such-adb-should-not-be-called` → exit 0、`result=HOSTPREFLIGHT`、`adbInvoked=false fixtureUsed=false reverseUsed=false`（未调用 adb）。
- 冻结复核：16 个既有 APK 前/后哈希逐行一致；`p1-review-criteria.md` `2D8B75DB…`、`s01-nolisten-window-execution.md` `1B40D8AE…`、上一窗 `result.json` `186DDE0E…`、旧脚本 `09C5259A…`、`AndroidManifest.xml` `4D7AED39…` 均未变。

## 5. 已排除（代码/实测依据）

- 排除“继续用 shell 读 app PID 的 `ns/net`”：上一窗两 PID 均 `Permission denied`，同路径重试无新证据。
- 排除“用 shell 全局 `/proc/net/tcp` 直接当判据”：LEAD 裁定其不构成 app 进程视图，仅可作对照。
- 排除“run-as 读 `/proc/<pid>/net`”：更早窗口 4/4 被 `proc_net_tcp_udp` AVC 拒（runas_app 域），本方案改在 app 自身域。
- 排除 release 行为变化：两处入口均 `BuildConfig.DEBUG` 守卫，`ACTION_S01_NET_PROBE` 在非 debug 构建不进入探针分支。

## 6. 未决风险与替代（app 域读取结果未知，待设备）

- **风险 A**：app 域（`untrusted_app`）读 `/proc/self/net/tcp|tcp6` 可能被 SELinux 拒（`EACCES`）。探针会如实写 `tcpReadOk=false`、`tcpReadError` 与 `-tcp.err.txt`，脚本判 FAIL（`main_tcp_read_failed` 等）并留证；本轮主机侧不预判为 PASS。
- **风险 B**：app 域 `readlink`/`Os.stat` `/proc/self/ns/net` 亦被拒时，探针记录 `netnsInode` 空 + 两路错误，脚本判 FAIL（`*_netns_inode_missing`）。
- **风险 C**：`startService(ACTION_S01_NET_PROBE)` 在厂商 ROM 上被拦（尽管 app 前台）→ `engineStartService=fail`、engine 日志缺失 → FAIL `engine_probe_log_timeout`；备选是改由 `bindService` 调 AIDL 新方法或前台 `startForegroundService`，需另裁。
- **替代方案（若 app 域同样被拒，需 LEAD 另裁）**：
  1. 接受“shell 读 app PID `/proc/<pid>/net/tcp|tcp6` + 按 uid 过滤 + otherUid 对照”，但不要求 netns inode 同一性（放宽 S-01 子项证明口径）；需 LEAD 书面裁定并更新 criteria。
  2. API 方案：在 app 内用 `TrafficStats`/`NetworkStatsManager` 或 `Os`/native `getifaddrs`/`/proc/self/fd` 枚举 socket inode 的替代证明（覆盖范围有限，需另立候选与判据）。
  3. 若仅 `readlink` 被拒而 `Os.stat` 可用，本探针已自动走 `netnsMethod=Os.stat`，无需改码。

## 7. 下一步

- 待 LEAD 批准下一可行 CH-A 窗口后，用新脚本 + 新 APK 执行 `s01-appprobe-window-execution.md`；窗口前确认设备在线/解锁/亮屏、项目级单通道额度。
- 按判据出 PASS/FAIL；无论结果，失败留证并单列未决项，不把本增量写成设备 PASS。
