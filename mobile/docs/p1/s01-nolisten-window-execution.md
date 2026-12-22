# S-01 no-listen 设备快照补证执行单（LEAD 2026-12-20 裁定版）

- 范围：仅 S-01 no-listen MUST 子项（当前候选设备侧 LISTEN 快照）；不混 H-04、A-04 或其它 P1 项。
- 状态：脚本已按 LEAD 新裁定修正并完成主机自检；未开真机、未执行 adb 设备命令、未启动任何构建；窗口获批前保持 DEFERRED/UNVERIFIED。
- 受测 APK：`mobile/android/build/apk/XDownload-Mobile-P2-e04ui-legacy-fix-debug.apk`，69,013,246B，SHA-256 `FFAE2F8DD50B8A66CB539F30B79BC819407F57344F74868D65C08484B3EB58AA`，包名 `cn.xdownload.mobile.dev`（保持原样）。
- 脚本：`mobile/android/scripts/cha-s01-nolisten-test.ps1`，2,226 行 / 128,038B / SHA-256 `09C5259AB32361D5C9A36241D7A0C5B3ADA510C691696ABA5B810B846BF2E064`（UTF-8 BOM `EF BB BF`；PS 5.1 Parser 0 错；SelfTest 26/26 PASS；无整表 reverse 清理指令）。
- 预计窗口：5–10min；无需人工选树；不启动 fixture-server、不建立 adb reverse。

## 背景根因（上一窗 req-mxvvcaj6-0lk6g5）

- EMUI/Android 12 SELinux 下 run-as 进入 `runas_app` domain；读 `/proc/<pid>/net/tcp|tcp6` 被 AVC 拦截（avc denied，`tcontext=u:object_r:proc_net_tcp_udp`），上一窗 4/4 `permission_denied`，`result=FAIL reason=proc_net_read_failed`。
- 本版改用 adb shell domain（非 run-as）读取 app PID 的 proc net 表，并以 netns inode 同一性证明该表与 shell 视图同属一个网络命名空间；全局 shell 表仅作对照。

## 运行命令（工作区根执行；adb 不在 PATH 时传 `-Adb <adb.exe>`）

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\mobile\android\scripts\cha-s01-nolisten-test.ps1 `
  -Serial 192.168.200.161:5555 `
  -Apk .\mobile\android\build\apk\XDownload-Mobile-P2-e04ui-legacy-fix-debug.apk `
  -ExpectedSha256 FFAE2F8DD50B8A66CB539F30B79BC819407F57344F74868D65C08484B3EB58AA `
  -OutDir .\mobile\docs\p1\evidence\cha-s01-nolisten-<yyyyMMdd-HHmm>
```

- `-Port` 可选：本窗无 fixture/reverse，未使用该参数时默认 0；`result.json.portUsed=false`，cleanup 记 `reverse_not_used=true`。
- 通道：CH-A（`192.168.200.161:5555`）；开窗前由 runner 确认已获 LEAD 批准、设备在线/解锁/亮屏、项目级单通道额度可用。
- 运行期不读 run.log 或 OutDir 内正在写的文件；只等进程结束/退出码后再读证据。脚本运行期对 run.log 只写不读。
- 退出码：0 = PASS；1 = FAIL；2 = ABORT（主机/设备预检未过）。

## 前置与步骤（脚本自动）

1. 主机：核 APK size/SHA、脚本接线；不调用 adb 的快速预检可先跑 `-WhatIf` 与 `-HostPreflightOnly`。
2. 设备预检：`adb devices` 实时确认 `-Serial` 为 `device`；`dumpsys power` 为 Awake；`dumpsys window` 无锁屏标志；记录当前前台。
3. 真实包只读基线：`pm path cn.xdownload.mobile` 在机，`dumpsys package` 读得 `versionName=1.4.17`、`versionCode=1041700`；任一项不符即 ABORT。真实包只读，不施加 install/uninstall/pm clear/force-stop。
4. dev 包不在机预检；`adb install -r` 冻结 APK → `pm clear cn.xdownload.mobile.dev` → `pm grant POST_NOTIFICATIONS` 并回读 `granted=true`。
5. 普通启动 `cn.xdownload.mobile.dev/cn.xdownload.mobile.MainActivity`（`am start -W`，无调试 extra）→ 等 dev 前台；仅 `com.android.permissioncontroller` 通知弹窗按精确文案「允许」点击（点击前断言前台包名）。
6. 多信号等引擎就绪（≤30s）：`:engine` 进程 + `files/engine` 目录 + `dumpsys activity services` EngineService 记录；超时即 FAIL，`reason` 明示缺失信号。
7. 取证（LEAD 新判据，分层）：
   - **app PID 视角（shell domain，非 run-as）**：`adb -s <serial> shell cat /proc/<mainPid>/net/tcp` 与 `tcp6`；`:engine` 同法。保存原始 stdout/stderr/exit，`source=shell_pid_net`；被拒/超时/非 0 记 `pid_net_read_failed`，表头/空表解析失败记 `shell_net_parse_failed`，不用全局表替代。
   - **netns 同一性证明**：`adb -s <serial> shell readlink /proc/<mainPid>/ns/net`、`/proc/<enginePid>/ns/net`、`/proc/self/ns/net`（readlink 为空时回退 `ls -l` 解析 `net:[inode]`）；必须 main inode == shell inode 且 engine inode == shell inode；任一读不到/不同 → FAIL `netns_proof_failed`，转 app 内探针方案另报（本脚本不自行改 APK）。
   - **表解析**：按表头字段自适配校验第 4 列 state（`0A`=LISTEN）与第 8 列 uid；按 `uid==appUid` 过滤；记录 tcp/tcp6 行数、`appUidRows`（允许 0 且记录）、`otherUidRows`、`otherUidListenCount`。
   - **对照**：pid 表内 otherUid LISTEN 计数与总行数存在（`otherUid` 对照）；全局 `/proc/net/tcp|tcp6` 仅作参考（`shellNet`，不作判据）。
8. 辅助记录：`dumpsys activity services`、`dumpsys package`、可选 `dumpsys netstat`/`ss -ltn`/fd 与 net/unix。

## 逐项判据（PASS 必须全部满足）

| 判据 | 期望证据 |
|---|---|
| 读取成功 | main 与 :engine 两 PID 的 tcp 与 tcp6 shell 读取均 `ok=true`、`source=shell_pid_net`；失败 FAIL `pid_net_read_failed`；解析失败 FAIL `shell_net_parse_failed` |
| netns 同一 | main/engine/shell 的 `/proc/*/ns/net` inode 全相等，`result.json.netns.equal=true`；否则 FAIL `netns_proof_failed` |
| appUid LISTEN=0 | 按 `uid=appUid` 过滤，tcp 与 tcp6 第 4 列 `0A` 均=0；appUid 行数允许=0 且记录；有 LISTEN 即 FAIL `app_listen_found` |
| 对照完整 | otherUidRows / otherUidListenCount 与总行数记录且存在；表为空/解析失败 FAIL `shell_net_parse_failed`（对照缺失 `shell_net_completeness_unverified`） |
| engine 存在 | `pids.engine` 至少 1 个 `cn.xdownload.mobile.dev:engine`；`pids.main` 至少 1 个主进程 PID |
| service 记录 | `services.present=true`、`services.created` 与 `services.foreground` 已记录；`dumpsys-activity-services.txt` 原样留存 |
| 汇总 | `result=PASS`、`failures=[]`、`cleanupIssues=[]`；`scriptSha256` 与 run.log 首行 `SCRIPT_SHA256=` 一致 |
| 绑定 | `apkSha256=FFAE…58AA`、`apkSize=69013246`；`pids.appUid>0`；`pids.noListenPass=true` |

- result.json 结构：`pids`（汇总，保留）、`pidViews`（每 PID 的 tcp/tcp6 读取 ok/source/appUid/listenCount/tcp6ListenCount/行数/stderr）、`netns`（main/engine/shell inode 与 equal）、`shellNet`（全局对照）。
- 读取/解析失败保守 FAIL：权限受限、超时、退出码非 0、空表、表头异常均不补位；netns 证明失败时不用全局表/跨 uid 过滤替代。

## 证据文件

- `shell-pid-<role>-<pid>-<tcp|tcp6>.txt` 与 `.stderr.txt`；`netns-main.txt` / `netns-engine.txt` / `netns-shell.txt`；`shell-proc-net-tcp.txt` / `shell-proc-net-tcp6.txt`（全局对照）；
- `result.json`、`logcat-*`、`ps-A*`、`dumpsys-*`、`am-start.txt`、`cleanup.log`；失败时 `fail-proc-*`、`screenshot-*`。

## 保守失败分支

- `pid_net_read_failed`：app PID 的 shell 读取被拒/超时/exit!=0；保留原始 stdout/stderr/exit。
- `shell_net_parse_failed`：表头/空表解析失败或行数为 0。
- `netns_proof_failed`：netns inode 缺失或与 shell inode 不等；转 app 内探针方案另报。
- `app_listen_found`：appUid 存在 `0A` LISTEN 行（tcp 或 tcp6）。
- `shell_net_completeness_unverified`：otherUid 对照缺失。

## 收尾（finally，在线执行；离线记 manual_required）

1. 不启动/不停止 fixture；本窗未建 reverse，无 reverse 删除动作；若未来显式使用，仅执行 `adb reverse --remove tcp:<本端口>`。
2. `am force-stop cn.xdownload.mobile.dev` → `input keyevent KEYCODE_HOME` → `pm clear cn.xdownload.mobile.dev` → `adb uninstall cn.xdownload.mobile.dev`。
3. 回读 `pm list packages cn.xdownload.mobile.dev`：dev 包不存在；`pm list packages` 过滤 xdownload 仅 `cn.xdownload.mobile`。
4. 真实包只读核验 `1.4.17/vc1041700` 且基线保持；本窗未写入真实包。
5. 清理本窗临时文件 `/sdcard/xd-s01-perm.xml` 并回读 absent；证据全部留工作区 OutDir。
6. 收尾异常写入 `cleanup.log` 与 `cleanupIssues`；在线收尾缺失、离线未收尾均使最终 `result` 记为 FAIL（离线 ABORT 保留 exit 2 + `cleanup_manual_required`）。

## 待 LEAD 裁定与下一步

- 本脚本只提供设备证据并给出判据结果，不自评关闭 S-01 子项；请 LEAD 确认「app PID shell 视角 + netns inode 同一性证明」是否足以关闭 S-01 no-listen 子项。
- 若 netns 证明失败或 LEAD 判定仍需 app 内探针：另立新候选/新窗口/新批准，APK 维持 FFAE2F8D…（69,013,246B）不变。
