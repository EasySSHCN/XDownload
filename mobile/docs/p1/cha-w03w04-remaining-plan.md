# XDownload 手机端 P1 · W-03/W-04 剩余真机探测计划

- 日期：2026-12-20；通道：CH-A（Mate 40 Pro，`adb -s 192.168.200.161:5555`，serial `PQY0221128016894`，API 31 / EMUI，model `NOH-AN00`）；状态：计划稿，待审批
- 依据：`XDownload/AGENTS.md`、工作区根 `AGENTS.md`、`cha-device-plan.md`、`p0-w0304-device-probe-plan.md`、`capability-matrix.md`、`android-datasync.md`、`harmony-continuous-task.md`、两条 CH-A 窗口证据与 `w10-increment2/3/4`、`w10-hostops-fix2`、`w10-progress-notify-diag`。
- 本计划不执行：本文件仅登记计划；未开真机、未执行 adb/hdc、未申请/占用通道；通道获批前设备零操作。

## 1. 覆盖对照（截至 2026-12-20 两条 CH-A 窗口）

| 项 | 状态 | 证据 / 说明 |
|---|---|---|
| W-03a MediaStore Downloads（insert、IS_PENDING、PFD detachFd 写、查询、删除、公共文件 sha） | 已覆盖 PASS | `evidence/cha-hostops-20261220-1155/result.json`：`result=PASS`，`hostops_criteria.status=PASS`；API31/EMUI；`publicIsPending=0`、`size=6291456`、`publicSha256=D65B…B7BB`、`privateTargetFilePresent=false`、清理后行/物理文件均 0；受测 APK `8B7AB257…A79734` |
| W-04 EngineService 绑定、AIDB/AIDL 调用与事件链 | 已覆盖 PASS | `evidence/cha-chain-20261220-1132/result.json`：`result=PASS`，`deviceSha256` 与预期一致，`range206Seen=true`；受测 APK `F21CF5C3…C3B29` |
| FGS 静态通知、通知权限弹窗→允许、完成通知 | 已覆盖 PASS | 同首链窗口：`permissionDialog=allowed`（attempts=1）、`notificationFound=true`；hostops 窗口 `completion_notification.status=PASS`（`posted=4`、`blocked=2`、未授权证据 false） |
| 应用私有默认目标下载 + sha | 已覆盖 PASS | 首链窗口 `deviceFile=files/downloads/p1-chain.bin`，设备 sha 与主机预期一致 |
| SAF 目录树 fd / rename / 原子提交 | 未覆盖 | 需 `ACTION_OPEN_DOCUMENT_TREE` 人工选择器；当前 `AndroidHostOps` 仅支持 `mediastore:downloads` 与 `private`，SAF 返回 `E_UNSUPPORTED` |
| `defaultTargetRef` / private 删除 | 部分覆盖 | 私有下载已证；`settings.defaultTargetRef` 仍只接受 `private`（任务级 `options.targetRef` 无此限制）；private 删除、幂等、abort 清理未取证 |
| FGS dataSync 6h/24h/onTimeout | 未覆盖（UNVERIFIED） | 需 API35+ 设备与 targetSdk35 包；当前 CH-A API31 不触发 Android15 的 dataSync 新规 |
| 后台启动 FGS / 开机自启限制 | 未覆盖 | 需后台触发入口/probe；开机项需重启且须单独批准；Android15 BOOT_COMPLETED 限制另需 API35 设备 |
| 进度通知正文 | 未覆盖（抓取时机） | `w10-progress-notify-diag`：11:56:19 抓取时 NMS 无 dev 记录，FGS 记录 11:56:23.641 才首次登记；脚本已改为 downloading 期间最多重试 12 次，非硬判据 |
| 其它重要未验证项 | 未覆盖 | API29/30/33/35 差异；pending 期默认查询不可见（`publicPendingQueryAttempted=false`）；同名冲突；进程重启旧 URI 续写；通知权限撤销态；`am kill`/force-stop 恢复；`onTimeout` 回调处理；`resolveSecret` 端到端；commit 失败/强杀遗留 pending 行启动回收；Compose 新建页保存位置点击路径 |
| 鸿蒙 W-03c/W-04c | N/A | W-01 鸿蒙 NO-GO；鸿蒙连续任务探测不再需要 |

## 2. 统一收尾 C（每项结束必须执行）

- `adb -s 192.168.200.161:5555 shell am force-stop cn.xdownload.mobile.dev` → `input keyevent KEYCODE_HOME` → `pm clear cn.xdownload.mobile.dev` → **`adb uninstall cn.xdownload.mobile.dev`** → 清理本轮测试文件（MediaStore 行 `content delete --uri content://media/external/downloads/<id>`；`rm -f /sdcard/Download/XDownload/<name>` 与 `/storage/emulated/0/Download/XDownload/<name>`；fixture 进程按 PID 停并复验命令行）→ 仅 `adb reverse --remove tcp:<port>` 删本轮端口（先 `adb reverse --list` 核对；脚本内无 `--remove-all`）→ 回读 `pm list packages` 仅剩 `cn.xdownload.mobile`。
- 真实包 `cn.xdownload.mobile` 零操作（不启动、不清数据、不卸载）；证据写入 `evidence/cha-<type>-<yyyymmdd-hhmm>/`，`cleanup.log`/`result.json` 记清理问题；异常即停留证、释放通道。

## 3. 未覆盖项探测单（通道均为 CH-A）

| 项 | 目的 | 预计时长 | 前置（包/脚本） | 操作要点 | 判定输出 | 收尾 |
|---|---|---|---|---|---|---|
| R1 SAF 目录树 fd/rename/原子提交 | 验证选树授权、createDocument/随机写/fsync/rename/失败补偿与进程重启后授权保留 | 12–15 min（含人工点选） | 需新 APK（SAF targetRef 接入或隐藏探针入口）+ 半自动脚本；操作员在场点选目录；当前 APK 不支持 SAF | 探针发 `ACTION_OPEN_DOCUMENT_TREE`，人工选 `Download/XDownload` 或专用测试目录；`takePersistableUriPermission(READ\|WRITE)`；`createDocument(...,"probe.tmp")`→`openFileDescriptor("rw")`→pwrite/lseek/ftruncate/fsync→close→`renameDocument("probe.bin")`→重开读回→`deleteDocument`；注入第 2 个文件失败观察 mkdir/临时件清理；`am force-stop` 后重开进程核对 `persistedUriPermissions` | 授权 flags、fd 返回值/errno、最终文件名/大小/哈希、tmp 残留清单、rename 前后 Uri 可读性、provider flags、异常类、截图+logcat；provider 不支持时记 FAIL/UNVERIFIED 及 authority | C（含 uninstall dev、清测试文件、仅 reverse --remove 本端口、真实包零操作） |
| R2 `defaultTargetRef` / private 删除（补齐部分） | 验证默认目标设置读写校验、private 任务删除/幂等/中止清理 | 5–6 min | 当前 dev APK `8B7AB257…`（含 settings AIDL 与 hostops 删除修复）+ 扩展脚本；无需新 APK | AIDL `settings.get` 记 `defaultTargetRef`；`settings.patch` 试写 `private` 与非法值（如 `mediastore:downloads`）记录响应/错误码/rev；新建 private 任务完成后 `task.action remove {deleteFiles:true}` 核对任务消失、`ok:true`、`files/downloads/<name>` 不存在；下载中 abort 后 remove 复核幂等；重复 remove 核对无残留 | 设置响应/rev/错误码、任务列表、`test -f files/downloads/<name>` 直系探针、logcat `deleteEntry private idempotent`；非法值按实际返回记录，不预设 PASS | C（同上四项） |
| R3 FGS dataSync 6h/24h/onTimeout | 验证 Android15 dataSync 配额、系统回调与应用停止动作 | 长跑 6–24h（不可短窗实测）；缩短配置回调测试 ≥5 min | 需 API35+ 设备与 targetSdk35 包（`onTimeout(int,int)` 落盘日志）；当前 CH-A API31 不触发该新规；短窗仅记 UNVERIFIED | API35 设备上：先记录 `device_config get activity_manager data_sync_fgs_timeout_duration` 与 `am compat` 原值；`am compat enable FGS_INTRODUCE_TIME_LIMITS cn.xdownload.mobile.dev`；可用 `device_config put activity_manager data_sync_fgs_timeout_duration 60000` 缩短复现；启动 dataSync FGS 后 Home，抓 `logcat -b all`、心跳与 dumpsys；未缩短条件按 60s 采样跑满 6h/24h；主机侧单测可直接调 `onTimeout(startId,fgsType)`，仅证应用侧逻辑 | 回调时刻（PC+设备时钟）、startId、fgsType、到 fault 的宽限秒数、`stopForeground(STOP_FOREGROUND_REMOVE)`/`stopSelf` 后通知撤销、无 fault 或有 fault 名称；API31/短窗记 `UNVERIFIED(设备前提不足)`，6h/24h 数值未实测记 `UNVERIFIED(仅官方口径)` | C（另恢复 device_config/am compat 原值） |
| R4 后台启动 FGS / 开机自启限制 | 验证后台 `startForegroundService` 限制、通知动作豁免与 BootReceiver→dataSync 限制 | 8–10 min；开机重启项另计 12 min+ | 需新 probe APK 或调试入口（后台定时/广播触发 FGS、BootReceiver 记录；当前包开机接收器声明待构建确认）+ 脚本；重启设备须单独报 LEAD 批准 | 分支 1：Home 后无前台 Activity，probe 定时触发 `startForegroundService`，抓 `ForegroundServiceStartNotAllowedException` 与 `curProcState`；分支 2：点通知 `PendingIntent` 启动应允许；分支 3：shell `am start-foreground-service` 仅作对照并注明非应用等价；开机分支：获批后 `am compat enable FGS_BOOT_COMPLETED_RESTRICTIONS` 再重启，抓 BootReceiver 日志、通知与恢复动作 | 异常类、调用路径、当时进程状态、通知动作成功与否；开机后 5 min 内无自动 FGS、点通知 10s 内恢复；未重启记 `UNVERIFIED(未重启)`，API<35 的 Android15 专项限制记 `UNVERIFIED(设备前提不足)` | C（另恢复 compat/配置；重启项单列） |
| R5 进度通知正文 | 取得下载中 FGS 通知正文的直接 dumpsys 快照 | 3–4 min（并入脚本回归窗） | 当前 dev APK `8B7AB257…` 已含进度实现 + 最新 `cha-hostops-test.ps1`（`446A9B9C…`，downloading 期间重试抓取 ≤12 次）；无需新 APK | 运行 `cha-hostops-test.ps1`（默认 `-TargetRef mediastore:downloads`，6 MiB / 512 KiB/s）；看 `run.log` 的 `progress_notification=… attempt=N dev_records=X keyword=Y`；命中取 `dumpsys-notification-progress-hit.txt`；miss 但 `dev_records>=1` 时抓正文文本与 logcat `NotificationManagerService` 复核首次登记延迟 | 活动 `NotificationRecord` 中 dev 包 `xd_engine` 通道（id 1480851457）正文含「下载中 · N 个任务 · X」或 `Downloading ·`；记录 attempts、正文原文、时间戳；仍 miss 记 UNVERIFIED 并保留 `attempt1`/最近快照 | C（同上四项） |
| R6 MediaStore pending 可见性 / 同名冲突 / 进程重启续写 | 补齐 W3-A03/A04/A05 | 8–10 min | 当前 dev APK + 脚本扩展（下载中采样 content query）；同名冲突可脚本连发两任务；重启旧 URI 续写需 probe 新 APK | 慢速下载中执行 `content query --uri content://media/external/downloads --projection _id:_display_name:relative_path:_size:is_pending`（默认查询，核对本应用 pending 行 0 行、第三方不可见）与 `ls -l /sdcard/Download/XDownload/<name>`；发布后复查询为 1 行 `is_pending=0`；连发同名 `p1-chain.bin` 记录系统改名/报错；probe 重启后按旧 URI 重开 `"rw"` 续写 | pending 期可见性、发布后行数/size、同名最终 `_display_name`、重启后长度保留与续写字节；异常记 errno/API；旧 URI 分支无 probe 时记 UNVERIFIED | C（同上四项） |
| R7 通知权限撤销态 / FGS 生命周期 / 强杀恢复 | 补齐 W4-A06/A09/A10 | 8–10 min | 当前 dev APK + 脚本扩展（`pm revoke POST_NOTIFICATIONS`、`am kill`/`force-stop`、dumpsys services/processes） | 安装后先撤销通知权限，启动 FGS 查 `dumpsys notification --noredact`/`cmd notification list`/截图，再授权重测；窗口内测 unbind、`stopForeground(STOP_FOREGROUND_REMOVE)` 不 `stopSelf`、Home 后服务存活与 `curProcState`；`am kill` 与 `force-stop` 后看服务重拉、通知残留、点通知恢复时间 | 未授权时 FGS 是否运行/通知栏与任务管理器是否出现/授权后恢复；客户端数、isForeground、服务存活/销毁、进程重要性；kill 后重拉与通知残留；记录异常类与时刻 | C（同上四项） |
| R8 其它未验证项 | 风险收口与范围登记 | 按项另排 | 视项而定（API 差异需另设备；resolveSecret 可调试注入；M6 启动回收待实现；UI 路径需人工/脚本点击） | API29/30/33/35 MediaStore 差异另设备复测；`resolveSecret` 内存注入后 headersRef/proxyRef 透传；强杀后 pending 行启动回收（当前实现不覆盖）；Compose 新建页「应用私有/公共下载目录」真实点击；公共目标 `task.action remove deleteFiles` 真实链 | 每项独立判据；当前全部记 UNVERIFIED，不并入已 PASS 项 | C（同上四项） |

## 4. 建议窗口拆分、顺序与门禁

- **门禁**：先 `coord_apply CH-A` → LEAD `coord_approve`；以 `coord_status=active` + 台账批复列为准；当前 DshMobile 的 CH-A 重申请优先，本项目排队；`pending` 期间设备零操作；单项目单通道；每窗独立申请、独立收尾释放；窗口内每 5 分钟台账进度一行。
- **W1 脚本回归窗（15–20 min）**：R5（4 min）→ R2（6 min）→ R6 可脚本部分（8 min），合计约 18 min；统一使用当前 dev APK `8B7AB257…` 与窗口外定稿脚本，无需新 APK；旧 R6 进程重启分支留待 W2。
- **W2 SAF 半自动窗（15–20 min）**：R1（12–15 min）→ 余时 R7（5–8 min，R1 超时则 R7 后移）；需新 APK（SAF 接入 + 探针钩子）与半自动脚本，操作员在场；新 APK 登记 SHA256 并更新 `build/SHA256SUMS.txt` 候选项。
- **W3 后台限制窗（10–15 min）**：R4 当前设备可测分支（后台启动 + 通知动作 + 生命周期观察）；开机重启分支不并入，需 LEAD 另行批准重启，且 Android15 专项需 API35 设备。
- **长跑窗（独立排期，不占 15–20 min 窗）**：R3 需 API35 设备、6–24h 采样或官方缩短配置复现；当前 CH-A API31 只能记 UNVERIFIED，设备条件具备后再排。R8 按项另排。
- **顺序原则**：最小优先 W1 → W2 → W3；每窗只引入一个新变量；能脚本化且同包验证的合并进 W1，涉及人工选择器/新 APK 的归 W2，涉及重启或长时观测的独立排。

## 5. 风险与避免浪费窗口的预检

- **脚本**：PS 5.1 Parser `PARSE_ERRORS=0`；含中文 `.ps1` 回读前 3 字节 `EF BB BF`；跑 `-SelfTest`（最新脚本 46/46）、`-WhatIf`、`-HostPreflightOnly`；APK SHA256 与 `build/SHA256SUMS.txt` 逐字节一致；判据与取证脚本窗口外定稿，窗口内只确认不试错。
- **设备 serial 与状态**：开工以 `adb devices` 与 `adb -s 192.168.200.161:5555 getprop ro.serialno` 实测 `PQY0221128016894`，核对 API `31`、model `NOH-AN00`；锁屏/前台逐次断言：每次 `input` 前 `dumpsys window` 的 `mCurrentFocus` 指向 `cn.xdownload.mobile.dev`（历史 preflight 曾见 `com.dshmobile.app` ANR 窗，须等其消失，否则 ABORT）。
- **媒体列名**：Downloads 投影固定用 `_size`；裸 `size` 会让 MediaProvider 报 `Invalid column size` 且进程 exit=0；查询须按 `QueryOk` + 输出文本判失败；`is_pending` 未知走 `UNVERIFIED` 分支，不静默 PASS（已踩坑，见 `w10-hostops-fix2`）。
- **权限弹窗**：`pm grant POST_NOTIFICATIONS` 后仍可能弹 permissioncontroller 对话框（历史 attempts=1、耗时 5.8–6.7s）；按 bounds 点「允许」并回读 `PERMISSION_DIALOG=allowed`；未授权/受限分支不预设 PASS，按实际记录。
- **端口映射**：先 `adb reverse --list` 预检，端口已存在即 ABORT；收尾只执行 `adb reverse --remove tcp:<port>` 删本轮端口，脚本内禁止 `--remove-all`。
- **进度通知**：抓取早于 NMS 登记会 miss；重试仅在最后链状态为 `downloading` 且最多 12 次；仍 miss 记 UNVERIFIED；升级为硬判据须先取得窗口内直接命中证据并经 LEAD 裁定。
- **预检门禁**：设备在线/解锁/前台/权限/端口/APK 哈希逐项过；异常即停留证+收尾+释放；剩余不足 4 min 即收尾，不新开探测项；API31 上的 Android15 项直接标 `UNVERIFIED(设备前提不足)`。

## 6. 状态口径

- 本计划不执行：本子代理仅新建本文件，未开真机、未执行 adb/hdc、未申请/占用通道。
- 未覆盖项在 P1 状态中一律记 `UNVERIFIED`（附原因与前提），不是 `PASS`；部分覆盖项拆分记录：已证子项按证据记 PASS，未证子项记 UNVERIFIED。
- 鸿蒙 W-03c/W-04c 记 `N/A（W-01 NO-GO）`；已覆盖项沿用两条 CH-A 窗口证据，不因本计划重复计分。
- 自检：本文件按任务禁用词表做字面扫描，0 命中（范围：本文件全文；维度：字面量）；本文件未改动其它文件、未执行设备命令。
