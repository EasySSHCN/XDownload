# S-01 no-listen 设备补证准备说明（仅准备件）

- 日期：2026-12-20（Asia/Shanghai）；性质：设备窗准备与脚本自检，未开真机、未执行 adb 设备命令、未启动 Android/Gradle/Go 构建。
- 依据：`p1-lead-review-round3-20261220.md` §6/§7 与 `p1-review-criteria.md` §5/§5.1——S-01 主体 PASS（附注），其 no-listen MUST 子项经 LEAD 第三轮 CONDITIONAL 条件完成书面接受为 DEFERRED，关闭条件为下一可行真机窗补证，含 0.2.2 正式发布前若有可行窗；不阻塞 P1 条件完成，状态页/交付清单须明列未验。
- 范围：仅当前冻结候选的 S-01 no-listen MUST 子项；不混 H-04、A-04 或其它 P1 项；不覆盖既有证据/PASS。

## 1. 取证对象与产物

- APK：`mobile/android/build/apk/XDownload-Mobile-P2-e04ui-legacy-fix-debug.apk`，69,013,246B，SHA-256 `FFAE2F8DD50B8A66CB539F30B79BC819407F57344F74868D65C08484B3EB58AA`，包名 `cn.xdownload.mobile.dev`；核对与 `build/e04ui-fix/SHA256SUMS.txt` 一致。
- 新脚本：`mobile/android/scripts/cha-s01-nolisten-test.ps1`，1,886 行 / 105,756B / SHA-256 `26C2A49481C5D56F593525A46AF02587E98767C519B49966F8159557EC83C065`；UTF-8 BOM `EF BB BF`；PS 5.1 Parser 0 错；SelfTest 19/19 PASS；脚本内无整表 reverse 清理指令；运行期 run.log 只写不读。
- 新执行单：`mobile/docs/p1/s01-nolisten-window-execution.md`，30 行（≤80）——范围、命令、窗口时长、逐项判据、收尾、失败留证、冻结保护。
- 产物隔离：未变更任何 APK/探针代码/既有脚本/证据/P1 criteria/evidence-index/主清单；未创建证据目录的窗内文件；OutDir 默认 `mobile/docs/p1/evidence/cha-s01-nolisten-<yyyyMMdd-HHmmss>`（显式传入即可）。

## 2. 取证思路与口径

- 目标：对当前候选 APK 的 dev 包，普通启动后枚举 `cn.xdownload.mobile.dev` 主进程与 `:engine` 等 app PID；以 `run-as` 读 `/proc/<pid>/net/tcp` 与 `tcp6`，解析第 4 列 `0A` 为 LISTEN，记录行号、本地地址/端口、uid、inode；要求各 app PID 读取成功且 app uid LISTEN 计数为 0，同时 `:engine` 进程存在。
- 引擎就绪：多信号等待 `:engine` 进程、`files/engine` 目录、`dumpsys activity services` EngineService 记录，超时明确 FAIL；记录 created/foreground（空闲绑定态 foreground 可为 false，仅记录不作硬门槛）。
- 权限/归属：`pm grant POST_NOTIFICATIONS` 后回读 `granted=true`；仅在 permissioncontroller 通知弹窗按精确文案「允许」点击，点击前断言前台包名；真实包 `cn.xdownload.mobile` 只读核验 `1.4.17/vc1041700`，不施加 install/uninstall/pm clear/force-stop。
- 计数口径：`/proc/<pid>/net/tcp*` 是网络命名空间视图，可能含其它 uid 的系统 socket；脚本以 socket 行 uid=`appUid` 过滤 app 自持 socket，并记录 `totalListenCount`/`otherUidListenCount`；shell 视角 `/proc/net/tcp*` 仅作参考不作硬判。
- 失败保守：读取权限受限、空表/无表头、超时、退出码非 0 均记 `proc_net_read_failed` 并 FAIL；`failures` 与 `result.json.pids.readFailures`、原始 stdout/stderr 文件均留证，不存在静默 PASS 分支。

## 3. 主机侧自检输出（Actual）

- `-SelfTest`：`SELFTEST result=PASS pass=19 fail=0 total=19`，exit 0；覆盖 LISTEN（`0A`）、tcp6、uid 过滤、读取失败必须 FAIL、engine/service 解析与多信号、serial 默认/在线判定、清理决策/手工指令、自记 SHA 与 result 顶层字段、脚本接线/源码扫描。
- PS 5.1 Parser：`PARSE_ERRORS=0`；BOM：`EF BB BF`。
- `-WhatIf -OutDir <temp>`：exit 0；`RESULT=WHATIF`、`REASON=plan_only`；run.log 首行与 result 顶层 `scriptSha256` 均为上述 SHA。
- `-HostPreflightOnly -Adb no-such-adb-should-not-be-called -OutDir <temp>`：exit 0；`RESULT=HOSTPREFLIGHT`、`REASON=host_validation_ok`，产物 `host-preflight.txt`/`result.json`/`run.log`；未调用 adb、未启 fixture、未建 reverse。
- 主机 APK 复算：size=69,013,246B、SHA=`FFAE2F8D…58AA`；脚本规格与 SHA 如上（文档写入前最终复算）。

## 4. 未决风险、限制与替代路径

- **最高优先未决项：`run-as` 读取 `/proc/<pid>/net/tcp*` 的实际权限未知**。Android 版本、SELinux/EMUI 可能限制 app uid 读自身 proc net；脚本主路径失败时回退 `run-as ... /proc/self/net` 同 uid 路径，两条均失败即 `proc_net_read_failed` FAIL，不用 shell 视角或静态推断补位。
- 若主路径失败、仅同 uid 回退成功，`source=run_as_self_net` 的可复核性弱于 pid 路径（同 uid 进程的网络命名空间可能不同）；证据表将逐条标出来源，由 LEAD 判定是否足以关闭子项。
- 若 `run-as` 整体受限，按 LEAD 指导改用 `dumpsys`/`ss` 或新增 app 内探针（app 内探针属于新改动/新候选，须另批与重建；本准备件不预造）；在取得可绑定到 FFAE APK 的设备证据前，子项维持 DEFERRED。
- 其它风险：EMUI 的 `dumpsys activity services`/`ps -A` 字段差异可能使引擎多信号等待超时（保守 FAIL）；APK 后台/权限弹窗文案差异仅按精确「允许」处理；真实包版本基线不符会直接 ABORT。均以 `result.json`/原始输出留证，不重试冒充。
- 设备并发：本子代理自身 1；未派生子代理、未启动后台任务；本任务未启动任何 Android/Gradle/Go 构建、未调用 adb 设备命令；另一子代理可能正做 Gradle 构建，本任务不触碰构建目录与产物。
- 窗口收尾：dev 包必须 `adb uninstall cn.xdownload.mobile.dev` 并回读不存在；真实包只读保留；清理本窗 `/sdcard/xd-s01-perm.xml`；离线记 `cleanup_manual_required` 并输出可执行手工收尾指令。
