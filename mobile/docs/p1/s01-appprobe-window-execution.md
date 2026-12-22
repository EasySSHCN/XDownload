# S-01 app 内探针设备窗口执行单（修订版：组合判据，2026-12-20，待 LEAD 批准窗口）

- 状态：主机侧修订完成（新脚本 `cha-s01-appprobe-test2.ps1`）；未开真机、未执行 adb 设备命令、未占用通道；设备结果待下一窗口实测。
- 依据：LEAD 21:19 原裁定组合口径。上一窗 `evidence/cha-s01-appprobe-20261220-2148/` 已证：app 域 `readSymbolicLink /proc/self/ns/net` 成功（main/engine `netnsInode=4026532039`），shell `netlink` 同 inode（`net:[4026532039]`）；但 app 域读 `/proc/self/net/tcp|tcp6` 4/4 `EACCES`；另 `stage=probe` 抛 StrictMode 异常（根因与修复见 `s01-appprobe-fix.md`）。
- 范围：仅 S-01 no-listen MUST 子项的 app 进程内补证（main + `:engine`）与 shell 域 PID 表证据；不混 H-04、A-04 或其它项；本窗输出只作证据，不自评关闭子项。
- 受测 APK：`mobile/android/build/apk/XDownload-Mobile-P2-s01probe-debug.apk`，**69,240,030 B / SHA-256 `1EB47AADDAAFFC1F589F8E15F5DF9A429B791092683E11E198C9EEE12E903C85`**（未改）；包名 `cn.xdownload.mobile.dev`；绑定 `mobile/android/build/p2s01/SHA256SUMS.txt`（`F585A94F…39ED`）。
- 脚本：`mobile/android/scripts/cha-s01-appprobe-test2.ps1`，**2,053 行 / 118,141 B / SHA-256 `F3219C75D8AB4C064BC6896025C2A519E001A86EB62B21E32363285CB2D23690`**（UTF-8 BOM；PS 5.1 Parser 0 错；SelfTest 46/46 PASS；无整表 reverse 指令；运行期不读 run.log）。旧脚本 `cha-s01-appprobe-test.ps1` 保持 1,520 行 / 87,842 B / SHA-256 `AE411AB4…34CC` 未改。
- 预计窗口：**5–10min**；**无人工**（无选树/点按/授权弹窗；`pm grant` 后普通启动）；不启动 fixture-server、不建立 adb reverse。
- 通道与前置：CH-A `192.168.200.161:5555`；窗口前确认 LEAD 已批准本项目单通道、设备在线且亮屏解锁、无其它 XDownload 设备操作。

## 运行命令（工作区根执行）

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\XDownload\mobile\android\scripts\cha-s01-appprobe-test2.ps1 `
  -Serial 192.168.200.161:5555 `
  -Apk .\XDownload\mobile\android\build\apk\XDownload-Mobile-P2-s01probe-debug.apk `
  -OutDir .\XDownload\mobile\docs\p1\evidence\cha-s01-appprobe-<yyyyMMdd-HHmm>
```

- APK SHA/size 默认从 `build/p2s01/SHA256SUMS.txt` 取；不符即主机侧中止。运行期不读 run.log；只等进程结束/退出码后再读证据。退出码：0=PASS；1=FAIL；2=ABORT（主机/设备预检未过）。

## 自动步骤

1. 主机：APK size/SHA/manifest 校验；不调 adb 的 `-SelfTest`/`-WhatIf`/`-HostPreflightOnly` 可先复核。
2. 设备预检：`adb devices` 在线；`get-state=device`；`dumpsys power` Awake；`dumpsys window` 无锁屏标志；记录当前前台。
3. 真实包只读基线：`pm path` 在机 + `dumpsys package` 得 `1.4.17/vc1041700`；任何不符 ABORT。真实包全程只读（不 install/uninstall/clear/force-stop）。
4. dev 不在机预检 → `install -r` 新 APK → 等包可见 → `pm clear dev` → `pm grant POST_NOTIFICATIONS` 并回读 `granted=true` → 取 dev uid（`run-as id -u` 与 `dumpsys` 交叉核，不等记失败）。
5. 普通启动 `cn.xdownload.mobile.dev/cn.xdownload.mobile.MainActivity`（无 extra）→ 等 dev 前台（≤15s）→ 等引擎就绪（`:engine` 进程 + `files/engine` + EngineService 记录，≤30s）；超时 FAIL。
6. 触发：`am start -W -n cn.xdownload.mobile.dev/cn.xdownload.mobile.MainActivity --ez xdS01NetProbe true`（main 探针 + `startService` 投递 `ACTION_S01_NET_PROBE` 到 `:engine`）。
7. 采集 app 探针：轮询 `run-as cn.xdownload.mobile.dev cat files/s01-net-probe-main.log` 与 `files/s01-net-probe-engine.log` 至 `complete=1` 且 `proc` 匹配（各 ≤20s）；保存 `probe-main-raw.txt`/`probe-engine-raw.txt`、`probe-trigger-raw.txt`、原始表 `probe-{main,engine}-{tcp,tcp6}.txt` 及 `-tcp.err.txt`（若有）、`ps-A-probe.txt`、`dumpsys-activity-services.txt`。app 域 tcp/tcp6 读取结果（含 EACCES）只作 info 落盘，不进 gate。
8. shell 视角：① `adb shell readlink /proc/self/ns/net` 保存 `netns-shell.txt` 并解析 `net:[inode]`（空/失败回退 `ls -l /proc/self/ns/net`）；② **adb shell 域（不加 run-as）** 对 `ps -A` 得到的 main 与 `:engine` 两个 PID 分别执行 `cat /proc/<pid>/net/tcp` 与 `cat /proc/<pid>/net/tcp6`，原始 stdout/stderr/exit 落盘 `shell-pid-<role>-<pid>-<tcp|tcp6>.txt` / `.stderr.txt` / `.exit.txt`；解析器表头自适配（`rem_address`/`remote_address`）识别 `st=0A` 与 `uid` 列，按 dev appUid 过滤。
9. 判据：`netns` 三者同 inode；shell PID 表读取/解析成功；appUid LISTEN tcp/tcp6=0；每 PID 每表 otherUidRows>0（完整性对照）；appUid 与设备 dev uid 一致；全部满足才 PASS。

## 判据（PASS 必须全部满足）

| 判据 | 期望证据 |
|---|---|
| 探针完成 | main 与 engine 探针日志均存在、`complete=1`、`proc=main`/`proc=engine`；缺失/超时 FAIL `main_probe_log_timeout`/`engine_probe_log_timeout` |
| netns 同一 | app 探针 main/engine `netnsInode`（`readSymbolicLink` 或 `Os.stat`，读取标志为真）与 shell `readlink /proc/self/ns/net` inode 非空且 `main == engine == shell`；否则 FAIL `*_netns_inode_missing` / `*_netns_read_failed` / `shell_netns_inode_missing` / `netns_inode_mismatch` |
| app 域 tcp 仅 info | app 域 `/proc/self/net/tcp|tcp6` 读取结果（本 ROM 为 4/4 `EACCES`）只作 `result.json.probe.*.appDomainTcpRead` info；不参与 gate、不用于补位；探针日志缺失/不完整仍 FAIL |
| shell PID 表 | shell 域对 main 与 `:engine` PID 的 `tcp`、`tcp6` 共 4 次读取：exit 0 且未超时、表头自适配解析成功、行数≥1；读取失败 FAIL `pid_net_read_failed`，解析失败/零行 FAIL `shell_net_parse_failed`；`pidViews` 记录每 PID `ok/source=shell_pid_net/tcp+tcp6` 行数/`appUidRows`/`listenCount`/`tcp6ListenCount`/`stderr` |
| appUid LISTEN=0 | 按 dev appUid 过滤：两 PID 的 tcp 与 tcp6 中 `appUid LISTEN(0A)=0`（`appUidRows` 允许 0）；任一非 0 FAIL `app_listen_found` |
| otherUid 对照 | 两 PID 的 tcp 与 tcp6 表均 `otherUidRows>0`（记录 `otherUidListenCount` 作完整性对照）；缺失 FAIL `other_uid_control_missing` |
| uid 绑定 | app 探针 `appUid` 合法且等于设备 dev uid（`run-as id -u` 优先，与 dumpsys 不一致即失败）；shell PID 表按同一 appUid 过滤 |
| 汇总 | `result=PASS`、`failures=[]`、`cleanupIssues=[]`、`gate.pass=true`、`netns.equal=true`；`result.json.netns` 含 `mainInode/engineInode/shellInode/equal/sources`；`scriptSha256` 与 run.log 首行一致 |
| APK 绑定 | `apkSha256=1EB4…3C85`、`apkSize=69240030` |

- 读取/解析失败、日志缺失、netns 缺失/不等、app LISTEN 非 0、otherUid 对照缺失均保守 FAIL；不用 shell 全局表/静态推断补位；不伪造设备结果。
- app 域 `/proc/self/net/tcp*` 的 EACCES 属 ROM SELinux 限制，按 LEAD 21:19 裁定仅作 info；PASS 依据组合 = app 探针 netns（main+engine）+ shell inode + shell 域 app PID 表（main+engine）。

## 失败留证

- FAIL 时保留：`probe-main-raw.txt`/`probe-engine-raw.txt`/`probe-trigger-raw.txt`、原始 app tcp/tcp6 表与 err 文件、`shell-pid-*.txt/.stderr.txt/.exit.txt`、`ps-A-*.txt`、`dumpsys-activity-services-*.txt`、`dumpsys-package-dev-*.txt`、`logcat-raw-*.txt`、`logcat-*.txt`、`am-start*.txt`、`foreground-*.txt`、`result.json`、`run.log`。
- 证据全部留工作区 OutDir；设备侧不留测试包。

## 收尾（finally，在线执行；离线记 manual_required）

1. 未建 reverse，无 reverse 删除动作；不启动/不停止 fixture。
2. 若 dev 在机：`am force-stop cn.xdownload.mobile.dev` → `input keyevent KEYCODE_HOME` → `pm clear cn.xdownload.mobile.dev` → `adb uninstall cn.xdownload.mobile.dev`（测试专用包卸载，不得留机）。
3. 回读：`pm list packages cn.xdownload.mobile.dev` 为空；xdownload 包仅 `cn.xdownload.mobile`；真实包只读核 `1.4.17/vc1041700` 且基线保持。
4. 清理 `/sdcard/xd-s01-perm.xml` 并回读 absent。
5. 收尾异常写 `cleanup.log`/`cleanupIssues`；在线收尾缺失/异常使最终结果记 FAIL；离线 ABORT 保持 exit 2 + `cleanup_manual_required=true`。

## 回执与 rollback/说明

- 回执注明：是否已卸载测试包、设备结果（PASS/FAIL/ABORT + failures/reason）、OutDir、脚本/APK 自记哈希、是否留证；窗口结束按项目规范释放通道并写台账/inbox。
- rollback：本窗只装 dev 测试包并在收尾卸载；真实包只读保留；新 APK（`1EB47AAD…`）与旧脚本均未改；本次仅新增 `cha-s01-appprobe-test2.ps1`、更新本执行单与 `s01-appprobe-fix.md`；既有 16 个 APK、主清单、P1 criteria/evidence 与旧 `cha-s01-nolisten-test.ps1` 未动。
- 本修订不再以 app 域 `/proc/self/net/tcp*` 成功为判据；若下一窗口 shell 域读 app PID 表失败或对照缺失，仍按上表保守 FAIL 并留证，不自行放宽。
