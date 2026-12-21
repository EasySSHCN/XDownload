# S-01 no-listen 脚本修复记录（2026-12-20）

- 性质：仅脚本/执行单/文档修复；未开真机、未执行 adb 设备命令、未启动构建；APK 保持 `FFAE2F8DD50B8A66CB539F30B79BC819407F57344F74868D65C08484B3EB58AA` / 69,013,246B。
- 依据：LEAD 2026-12-20 裁定（app PID shell 视角 + netns 同一性证明；覆盖早先 shell 全局表回退方案）。

## 1. 根因（窗口 req-mxvvcaj6-0lk6g5）

- 窗口事实：install/启动/引擎就绪均成功（main PID 25593、`:engine` PID 25649、appUid=10361、engine ready 707ms、EngineService present/created/foreground=true）。
- 但 run-as（`runas_app` domain）读 `/proc/<pid>/net/tcp|tcp6` 以及 `/proc/self/net` 回退 4/4 全部 `permission_denied`；SELinux AVC：`avc: denied { read } ... scontext=u:r:runas_app:... tcontext=u:object_r:proc_net_tcp_udp:... app=cn.xdownload.mobile.dev`。
- 上一窗 `result=FAIL reason=proc_net_read_failed`，`listenCount=0` 来自空结果，`noListenPass=false`；收尾合规（dev 卸载、真实包零操作、release、台账/inbox）。
- 同窗 shell domain 读 `/proc/net/tcp|tcp6` 成功（uid=10361 行数 0、LISTEN=0；其它 uid LISTEN 若干，可作表完整性对照）；`ss -ltn` 部分成功；`dumpsys netstat` 服务不存在。
- 已排除：run-as 路径（AVC 明确 denied `proc_net_tcp_udp`，`/proc/self/net` 同域仍被拒）；全局 shell 表直接作为判据（LEAD 裁定不作判据，须 app PID 视角 + netns 同一性证明）。

## 2. 改动摘要（仅 `cha-s01-nolisten-test.ps1` + 执行单 + 本记录）

- 证据读取改为 adb shell domain（非 run-as）读取 app PID 的 `/proc/<pid>/net/tcp|tcp6`（main 与 `:engine`），保存原始 stdout/stderr/exit，`source=shell_pid_net`；被拒/超时/非 0 记 `pid_net_read_failed`，表头/空表解析失败记 `shell_net_parse_failed`；不用全局表替代。
- 新增 netns 同一性证明：`readlink /proc/<pid>/ns/net`（main、engine）与 `/proc/self/ns/net`（为空时回退 `ls -l`），解析 `net:[inode]`；要求两侧 inode 均等于 shell inode；空/失败/不等 → FAIL `netns_proof_failed`，不用全局表/跨 uid 过滤补位。
- 表解析自适配并校验表头字段位置（第 4 列 state=`0A`、第 8 列 uid），按 `uid==appUid` 过滤；记录 tcp/tcp6 行数、`appUidRows`（允许 0）、`otherUidRows`、`otherUidListenCount`。
- 判据：main/engine 两 PID 的 tcp/tcp6 shell 读取 ok；netns 同一；appUid LISTEN tcp+tcp6=0；otherUid 对照存在；engine/service 记录；`result=PASS`、`failures=[]`、`cleanupIssues=[]`；收尾不变。
- `result.json`：保留 `pids` 汇总，新增顶层 `pidViews`（每 PID 的 tcp/tcp6 读取 ok/source/appUid/listenCount/tcp6ListenCount/行数/stderr）、`netns`（main/engine/shell inode 与 equal）、`shellNet`（全局参考对照，not gate）；`failures`/`reason` 反映最终判据；`scriptSha256` 自记保留。
- 失败 reason：`pid_net_read_failed`、`netns_proof_failed`、`app_listen_found`、`shell_net_parse_failed`（对照缺失另记 `shell_net_completeness_unverified`）。
- APK、探针、其它脚本、P1 criteria、evidence 保持原样；无整表 reverse 清理；运行期 run.log 只写不读。

## 3. 新脚本规格与自检（Actual）

- 脚本：`mobile/android/scripts/cha-s01-nolisten-test.ps1`，**2,226 行 / 128,038B / SHA-256 `09C5259AB32361D5C9A36241D7A0C5B3ADA510C691696ABA5B810B846BF2E064`**；BOM `EF BB BF`。
- PS 5.1 Parser：`PARSE_ERRORS=0`。
- `-SelfTest`：`SELFTEST result=PASS pass=26 fail=0 total=26`，exit 0。
- 覆盖：LISTEN 解析/uid 过滤/tcp6/读取失败；真实 shell 表样本（uid 10361 行数 0、LISTEN 0）→ PASS；构造 appUid LISTEN 1 → FAIL `app_listen_found`；netns inode 不同/读失败 → FAIL `netns_proof_failed`；pid 读取被拒 → FAIL `pid_net_read_failed` 并留 `readFailures`；otherUid 对照缺失 → FAIL `shell_net_completeness_unverified`；空表 → FAIL `shell_net_parse_failed`；`scriptSha256` 自记一致；命令接线/无整表 reverse 字面量。
- `-WhatIf -OutDir <temp>`：exit 0，`RESULT=WHATIF REASON=plan_only EXIT=0`。
- `-HostPreflightOnly -Adb no-such-adb-should-not-be-called -OutDir <temp>`：exit 0，`RESULT=HOSTPREFLIGHT REASON=host_validation_ok EXIT=0`，`adbInvoked=false fixtureUsed=false reverseUsed=false`。
- APK 复算：69,013,246B / SHA `FFAE2F8DD50B8A66CB539F30B79BC819407F57344F74868D65C08484B3EB58AA`（保持原样）。

## 4. 限制与保守口径

- shell domain 读取 app PID proc net 表仍受 EMUI SELinux 约束；若被拒，按 `pid_net_read_failed` 保守 FAIL 并留原始 stdout/stderr/exit。
- netns inode 同一性是 shell 视角表可用于该 PID 网络命名空间的前提；任一缺失或不等即 `netns_proof_failed`，本脚本不用全局表、静态推断或代码结论补位。
- appUid 行数=0 允许且记录（无 socket），但表本身必须有行且存在 otherUid 行作完整性对照；空表判 `shell_net_parse_failed`。
- 本脚本只取证与判定，不自评关闭 S-01 子项；若 netns 证明失败，按 LEAD 裁定转 app 内探针方案另报，APK 保持 FFAE…。

## 5. 待决与下一步

- 待 LEAD 确认：app PID shell 视角 + netns inode 同一性证明是否足以关闭 S-01 no-listen 子项。
- 下一步窗口：重新申请/获批 CH-A 窗口 → 以新脚本跑同候选 APK（FFAE…）→ 采集 `pidViews`/`netns`/`shellNet` 与原始证据 → 收尾卸载 dev、真实包只读保留 → 回执并提交 LEAD 裁定。
- 执行单已同步更新：`mobile/docs/p1/s01-nolisten-window-execution.md`。
