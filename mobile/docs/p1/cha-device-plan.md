# XDownload 手机端 P1 · CH-A 首轮真机窗口计划

- 日期：2026-12-20
- 通道：CH-A（Mate 40 Pro，`adb -s 192.168.200.161:5555`）；单项目单通道，两窗分别申请、分别释放
- 状态：计划稿，待提交审批；本文件零设备命令执行，仅新建本文件
- 依据：`XDownload/AGENTS.md`、工作区根 `AGENTS.md`、`真机通道监管.md`、`mobile/docs/p0/p0-w0304-device-probe-plan.md`、`mobile/docs/p0/storage-fd/capability-matrix.md`、`mobile/docs/p0/background/android-datasync.md`、`mobile/docs/p1/w06-increment1.md`、`w07-increment1.md`、`w08-increment2.md`、`docs/手机端重构-P0裁定记录-20261220.md`

## 1. 门禁与前提

1. **可安装验证包**：先有 P1 Android dev 验证包（Compose W-09/W-10 产物）；applicationId 必须为 `cn.xdownload.mobile.dev`（debug 后缀，避免覆盖机上真实 `cn.xdownload.mobile`）；提交包路径、SHA256、versionName、当前缺陷清单，确认含引擎与资源（非壳包）且无已知 P0/交互级 bug。
2. **审批链**：提交本计划 → `coord_apply CH-A` → LEAD `coord_approve`；以 `coord_status=active` + 台账批复列为准；`pending` 期间零设备操作；申请与批复摘要写台账申请区。
3. **单项目单通道**：XDownload 项目名下同一时刻只占 CH-A（CH-A/B/C/D 串行）；不与其他会话/项目共用占用；窗口 A、窗口 B 各自独立申请、独立收尾释放，不合并占窗。
4. **开工前检查（每窗）**：设备在线、屏幕已解锁、被测包为前台（`dumpsys window` 的 `mCurrentFocus` 指向被测包）；每次 `input`/点击前断言前台包名；锁屏或前台不符立即 ABORT 并释放，不进任何判据。CH-A 现有防息屏配置保持原状。
5. **窗口纪律**：作业脚本、判据、证据目录在窗口外定稿并做语法/干跑校验；真机只做确认，不试错；异常即停、留证、释放；每 5 分钟在台账申请区记一行进度。
6. **收尾（每窗固定，LB 2026-12-20 更新）**：`adb -s 192.168.200.161:5555 shell am force-stop <被测包>` → `adb -s 192.168.200.161:5555 shell input keyevent KEYCODE_HOME` → `adb -s 192.168.200.161:5555 shell pm clear <被测包>` → **`adb -s 192.168.200.161:5555 uninstall <dev/测试包>`（`cn.xdownload.mobile.dev` 等测试专用包必须卸载，不得留桌面/留机）**；真实产品 `cn.xdownload.mobile` 保持安装与数据原样（只看不动，不启动/不清数据，不卸载）；`adb reverse` 仅按端口单独删：`adb reverse --remove tcp:<port>`（禁止 `adb reverse --remove-all`）。随后 `coord_release` + 台账释放行 + `coord/inbox/XDownload-重构.md` 回执（回执注明已卸载测试包）。

## 2. 窗口 A：W-03/W-04 补测（预计 20–25 分钟）

- 前置：probe APK 或 dev 包内隐藏调试页就绪；日志标签固定（probe 用 `XdStorageProbe`/`XdFgsProbe`，dev 包按工程日志标签）；证据目录 `mobile/docs/p1/evidence/cha-a-<yyyymmdd-hhmm>/`。
- 时间预算：预检 2 min → W-03a 约 8 min → W-03b 约 6 min → W-04b 约 6 min → W-04a 检查 2 min → 收尾 2 min。

| 项 | 操作要点 | 判定输出 | 失败处置 |
|---|---|---|---|
| W-03a MediaStore Downloads fd 随机写 / IS_PENDING / 删除（约 6–8 min） | `ContentResolver.insert` Downloads（`RELATIVE_PATH=Download/XDownload-probe`、`DISPLAY_NAME=probe-a.bin`、`IS_PENDING=1`）；`openFileDescriptor(uri,"rw")`；`Os.pwrite` 偏移 4096 写 4 字节、`lseek`、`ftruncate`；关闭后同 URI 重开读回；`update(IS_PENDING=0)`；`content query` 对照 pending 前后；`resolver.delete` 删自家条目。 | 各步返回值/errno；最终长度、偏移字节、重开可读；pending 时默认查询 0 行、发布后可见且 size 一致；delete 返回行数与物理文件状态；logcat + 截图 + 采样 csv。 | 任一步抛 `EACCES/EINVAL/EBADF/UnsupportedOperationException`：记录 API、provider、errno、步骤，立即停该项，不塌窗重试；归 `FAIL` 或 `UNVERIFIED`，保留日志并继续下一项或收尾。 |
| W-03b SAF 目录树 fd / rename / 原子提交（约 5–7 min） | `ACTION_OPEN_DOCUMENT_TREE` 选目录并 `takePersistableUriPermission(READ\|WRITE)`；`createDocument` 建 `probe.tmp`；`openFileDescriptor("rw")` 做 pwrite/lseek/ftruncate，`fsync` 后关闭；`renameDocument` 改 `probe.bin`；核对目录树与 flags；注入一次失败观察临时文件清理/保留（按探针页）；可选进程重启后复核持久授权（不重启设备）。 | 选树/授权结果；fd 操作返回值与 size；rename 返回 Uri、旧/新 Uri 可读性；最终文件名、flags、残留临时文件清单；截图/dumpLayout/logcat。 | provider 不支持 rename/随机写：记录 provider authority、flags、异常类；提交策略回退“暂存→临时名→改名补偿”，标 `FAIL` 或 `UNVERIFIED`，保留 work/ 证据。 |
| W-04a dataSync 前台服务限额 / onTimeout（窗口内检查 3–4 min；正式配额记 UNVERIFIED） | 记录设备 API、targetSdk、服务是否覆写 `onTimeout(int,int)`；启动 dataSync FGS 后按 Home，抓 `dumpsys activity services` 的 `isForeground/foregroundServiceType` 与 logcat（`onTimeout` 仅 API 35+ 且 targetSdk 35 触发）。**6h/24h 正式配额短窗内记 `UNVERIFIED`**。 | API/targetSdk/服务声明；`isForeground=true`、type 含 dataSync(1)；回调声明与日志落点；结果标 `UNVERIFIED(短窗)`，不冒充实测时长。 | API<35 或服务未覆写：标 `UNVERIFIED(设备/构建前提不足)`，不重复试；记录原因与需要的构建/设备条件。 |
| W-04b 绑定/解绑/开机限制/通知可达性（本窗可测项，约 5–7 min） | ① `bindService(BIND_AUTO_CREATE)` 与启动 FGS 后解绑，观察服务存活；② `stopForeground(STOP_FOREGROUND_REMOVE)` 不 `stopSelf`，观察进程优先级与存活；③ 后台尝试启动 FGS，记录异常类；④ 通知权限已授/撤销两态下核对 `dumpsys notification --noredact` 与通知栏截图。**开机限制需重启设备，本窗记 `UNVERIFIED(未重启)`**。 | 客户端数、`isForeground`、服务存活/销毁、进程 `curProcState`；异常类（如 `ForegroundServiceStartNotAllowedException`）；通知出现/消失与权限态；截图/日志。 | 记录异常类、时刻、进程状态；立即停该项，不重试；若进程崩溃/fault 则停窗、收尾并释放，结果标 `FAIL`。 |

- **W-04a 长跑/系统回调复现步骤（后续窗，不占本窗）**：
  1. 准备 Android 15+（API 35+）、targetSdk 35 的 probe/dev 包，dataSync 服务覆写 `onTimeout(int,int)`，并将 `startId/fgsType/elapsedRealtime/PC 时间` 写入应用文件日志；
  2. `am start` 启动后按 Home 保持后台，PC 脚本每 60s 采样 `dumpsys activity services`、心跳文件与 `logcat -b all -v time`（含 `ActivityManager/ForegroundServiceManager/onTimeout`）；
  3. 连续观测 6h 累计运行与 24h 滚动窗口；到限时记录 `onTimeout` 时刻、参数、到 fault 的宽限秒数，以及 `stopSelf`/`stopForeground(STOP_FOREGROUND_REMOVE)` 后通知撤销、无 fault 的结果；
  4. 系统回调分支可在主机侧单测直接以 `onTimeout(startId,fgsType)` 驱动服务实例，断言落盘与停止调用序列（仅证明应用侧回调处理，不代表系统时限）；设备长跑结论以真实回调证据为准。
- **最小优先项**：时间不足时只做 **W-03a → W-03b → W-04b 可测项**；W-04a 长跑/onTimeout 与开机限制列后续窗；剩余不足 4 min 即收尾，不新开探测项。
- 释放条件：完成最小优先项或到达时长上限即收尾；单窗完成立即 `coord_release`，不等待窗口 B。

## 3. 窗口 B：首条真链路（预计 15–20 分钟）

- 前置：Android dev 包（Compose W-09/W-10 产物，`cn.xdownload.mobile.dev`）可安装；W-06/W-07/W-08 结果只作主机侧前置依据，真机结论以本窗证据为准。
- 夹具（PC）：
  1. 小样本：在 `<fixture-root>`（`mobile/contracts/examples` 或 `RESULT_DIR/fixture-root/`）准备 `sample.bin`（64–256 KiB 小文件），PC 侧 `Get-FileHash -Algorithm SHA256` 记 `expectedSha256` 与 size；
  2. 启动 `node mobile/tools/fixture-server/server.mjs --root <fixture-root> --port 0 --throttle-bps 32768 --log-file <RESULT_DIR>/fixture.log`；从 stdout 读取 `FIXTURE_LISTENING port=<P>` 并记录实际端口 `P`；
  3. 手机任务 URL：`http://127.0.0.1:<P>/files/sample.bin?throttleBps=32768&slowStart=120`（或 `?size=<N>&seed=<S>&...` 合成样本；记录完整 URL 与参数）；**不连 192.168.200.25**（含任何重定向/通知链接）。
  4. 设备端口转发：`adb -s 192.168.200.161:5555 reverse tcp:<P> tcp:<P>`，`adb reverse --list` 核对仅本窗映射；收尾 `adb reverse --remove tcp:<P>`（只删本端口）。

| 步骤 | 操作要点 | 判定输出 |
|---|---|---|
| s01 新建 | dev 包前台断言后进新建页，填 URL 与私有默认保存目标，提交； | `task.add` 响应 `ok=true`、返回 `task.id`；列表出现任务；响应/事件/页面文本/截图。 |
| s02 下载中 | 观察状态与进度，采样 csv：`ts,seq,state,completedBytes,speedBps`； | 出现 `downloading`；事件 `seq` 严格单调（从 1 起、连续）；`completedBytes` 增长；fixture 日志出现 GET 200/206。 |
| s03 暂停 | 点暂停，保持 3–5s； | 状态 `paused`；暂停时刻与之后 3–5s 的 `completedBytes` 相同（字节冻结）；fixture 无新增大块写入/连接结束记录。 |
| s04 续传 | 点恢复； | 状态回 `downloading`；fixture 日志出现 `Range: bytes=<offset>-` 且响应 `206`；`completedBytes` 从暂停值继续增长；seq 仍单调。 |
| s05 完成/哈希 | 等待终态；PC 复算样本哈希；取私有默认目标下文件（`run-as cn.xdownload.mobile.dev` 或应用内导出）比对； | 状态 `completed`；完成字节 == fixture size；文件 SHA256 == `expectedSha256`；保存目录为私有默认目标（不出现 SAF/MediaStore 路径）；文件列表/日志/截图。 |
| s06 通知 | 下拉通知栏并查 `dumpsys notification --noredact`，截图； | 完成通知出现（标题/任务名/完成态可辨）；通知权限未授予时记录权限态并按现象标 `UNVERIFIED` 或 `FAIL`。 |
| s07 无监听端口 | 记录应用及 `:engine` 进程 pid，检查其 TCP LISTEN（`/proc/<pid>/net/tcp` 或可用系统工具），对照进程列表； | 引擎进程无 LISTEN 端口；命令原文与进程快照入证据。 |
| s08 日志取证 | `adb logcat -d -v time` 按被测包/工程标签过滤（EMU 可能过滤应用日志）；主证据用应用内文件日志、`dumpLayout`/`uiautomator dump` 页面文本； | 日志/页面文本含任务状态、seq 与完成记录；与 UI 截图互证；记录应用内日志路径与拉取方式。 |

- 时间预算：预检/安装 3 min → 夹具与 reverse 2 min → s01–s02 4 min → s03–s04 4 min → s05–s06 3 min → s07–s08 2 min → 收尾 2 min。
- 收尾与证据目录：按 §1.6 停止 dev 包、回桌面、`pm clear cn.xdownload.mobile.dev`、**`adb uninstall cn.xdownload.mobile.dev` 卸载测试包（不得留机）**，真实包保持原样；`adb reverse --remove tcp:<P>`；停本窗 fixture 进程（按 PID）；`coord_release` + 台账释放行。证据目录 `mobile/docs/p1/evidence/cha-b-<yyyymmdd-hhmm>/`：`preflight.txt`、`fixture.log`、`expected.sha256`、`run.log`、`events.csv`、`logcat-app.txt`、`dump-*.txt`、`screenshot-*.png`、`result.json`。
- 异常处置：任一步 `FAIL`/UI 卡死/进程崩溃，立即停当前步骤、保留现场证据、执行收尾与释放，结果标 `FAIL` 并转项目侧定位，不在本窗重复试错。

## 4. 证据与回执

1. 证据文件：每项至少包含原始 logcat（或应用内文件日志）、`dumpLayout`/页面文本、关键步骤截图、采样 csv（下载/暂停/续传/完成）及命令原文；双时间戳记录（PC 与设备 `date`/`elapsedRealtime`）。
2. 结果口径：每项显式记 `PASS` / `FAIL` / `UNVERIFIED`（附原因与前提），不得用“现象描述”替代判据；`UNVERIFIED` 须列复现所需条件与后续窗口。
3. 回执：每窗结束后追加写入 `coord/inbox/XDownload-重构.md`（事项/结果/证据路径/是否释放/是否阻塞），仅审批、阻塞、需决策直投 LEAD。
4. 窗口异常：异常即停留证、收尾（含 `adb reverse --remove tcp:<port>`）、释放通道并在台账记释放行；结果与证据路径写入 inbox。

## 5. 本计划不含

- 不运行真实 XDownload 1.4.x（只看不动；`cn.xdownload.mobile` 保持安装与数据原样）
- 不测 Harmony/HAP（不申请、不占用 CH-B；W-01/W-11/W-12 不在本计划）
- 不测 release 签名、正式包或发布流程
- 不连接 192.168.200.25（手机 APP、夹具、通知链接均不指向该地址）
- 不安装驱动、系统设置保持原状
- BT/HLS/FTP/代理/校验/连接详情/小组件等 P4 项不在本计划
- 本文件只是计划；未申请/未占用通道、未执行任何设备命令
