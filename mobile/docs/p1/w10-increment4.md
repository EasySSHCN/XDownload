# W-10 第四增量（Android）：harness targetRef 与 CH-A Public Downloads 持久化取证脚本

- 日期：2026-12-20
- 范围：仅 `XDownload/mobile/android/` 与本文档；`internal/`、`cmd/`、`mobile/contracts/`、`releases/` 均未改动。未开真机/模拟器，未执行任何 adb 设备命令。
- 冻结件：`build/apk/XDownload-Mobile-P1-W10-debug.apk`、`build/apk/XDownload-Mobile-P1-W10-hostops-debug.apk`、`scripts/cha-chain-test.ps1` 保持原样，前两者的清单条目保持原样（清单新增第五行候选 APK）。
- 结论：debug harness 已支持可选 `xdP1Target`（缺省 `options=null`，默认私有路径行为保持原样）；新增独立脚本 `scripts/cha-hostops-test.ps1`，默认对 `mediastore:downloads` 验证公共 Downloads 文件路径、`IS_PENDING`、SHA-256、私有目录无同名文件、可选下载中通知、收尾删除公共测试文件及仅真实包残留核对。Gradle 构建与单测退出码 0；PS 5.1 Parser 0 错、BOM `EF BB BF`、`-SelfTest` 22/22、`-WhatIf` 与 `-HostPreflightOnly` 退出码 0。**真机未执行，相关项为 UNVERIFIED。**

## 1. 文件清单（行数按 ReadAllLines 口径）

| 文件（相对 `XDownload/`） | 行数 | 变更 |
|---|---:|---|
| `mobile/android/app/src/main/java/cn/xdownload/mobile/P1ChainHarness.kt` | 375 | 修改：读 `xdP1Target`、按需构造 `TaskAddOptions(targetRef=...)`、trigger/snapshot detail 增加 `target=` |
| `mobile/android/scripts/cha-hostops-test.ps1` | 1705 | 新增：由 `cha-chain-test.ps1` 复制的独立脚本，加入 targetRef/公共 Downloads 判据/清理/SelfTest |
| `mobile/android/build/apk/XDownload-Mobile-P1-W10-hostops-harness-debug.apk` | — | 新增候选 APK（68,613,095 bytes，SHA-256 `82B13D92…D165`） |
| `mobile/android/build/SHA256SUMS.txt` | 5 | 新增候选 APK 条目；原 4 行逐行保持原样 |
| `mobile/android/build/w10-inc4-gradle.log` | — | 首轮构建日志（含 `:app:testDebugUnitTest` 实际执行） |
| `mobile/android/build/w10-inc4-gradle-repackage.log` | — | 删除本次生成 APK 后重打包日志 |
| `mobile/docs/p1/w10-increment4.md` | 本文件 | 新增 |

`cha-chain-test.ps1` 保持 1,241 行、72,003 bytes、SHA-256 `687ABD8DD7475B9A8ECCCCC5BB1A23B24F1B849CCA3767C1B814B07367301C6A`。

## 2. Harness targetRef 支持

- `P1ChainHarness.EXTRA_TARGET = "xdP1Target"`；`maybeStart` 读取并 trim，空串按缺省处理。
- 缺省（无 extra 或空白）时仍调用 `repository.addTasks(listOf(url), null)`，与改动前一致。
- 存在 extra 时构造 `TaskAddOptions(targetRef = targetRef)`，`conflict` 使用默认 `null`；调用同一 `EngineTaskRepository.addTasks`，经 `EngineJson.buildTaskAddParams` 写入 `task.add.options.targetRef`。
- 读代码确认：`TaskAddOptions` 定义在 `core/contract/XdModels.kt`，字段为 `val targetRef: String? = null`、`val conflict: ConflictPolicy? = null`；`EngineTaskRepository.addTasks(urls, options: TaskAddOptions?)` 原样传入 `buildTaskAddParams`。
- 只读复核 Go 侧 `internal/enginefacade/tasks.go`：`targetRef` 为空时回落 `settings.DefaultTargetRef`/`private`；非 `private` 且 `hostOps == nil` 返回 `E_UNSUPPORTED`；已注册 host ops 时走 `hostOps.OpenWrite(targetRef, relPath, 0)`，`mediastore:downloads` 可直接经 `task.add.options.targetRef` 使用。
- 日志仍为 8 列；`trigger` detail 为 `url=...,expectedSize=...,target=...`，`snapshot` detail 为 `rev=...,target=...`；缺省记 `target=-`，无空白。
- release 入口仍由既有 `MainActivity` 的 `BuildConfig.DEBUG` 守卫控制，本轮未新增 release 入口。

## 3. CH-A 脚本副本新增内容

### 3.1 参数与启动

- 新增 `-TargetRef 'mediastore:downloads'`（默认）与 `-PublicDirName 'p1-chain.bin'`（默认）。
- 默认 APK 改为 `build/apk/XDownload-Mobile-P1-W10-hostops-harness-debug.apk`；基线由 `build/SHA256SUMS.txt` 读取，也支持 `-ExpectedSha256`。
- `am start` 通过纯函数 `Get-HarnessStartArgs` 追加 `--es xdP1Target '<TargetRef>'`；`-TargetRef ''` 时缺省该 extra，保留私有默认路径测试能力。
- URL 与时长保持 `size=6291456&seed=7&throttleBps=524288`（默认约 12s）；原脚本 SHA/包名/参数、包可见性轮询、通知权限弹窗处理、通知判定、截图与失败取证设施均保留。
- 公共目标为 `mediastore:downloads` 时启用 Public Downloads 判据；其它 targetRef 时记录 `public Download criteria not_applicable targetRef=...` 并沿用私有文件哈希判据。

### 3.2 公共 Downloads 判据（默认目标）

1. 轮询到 `downloading` 后抓一次 `dumpsys notification --noredact`，仅活动 `NotificationRecord` 块且含 `下载中` 记 `progress_notification=hit`；否则 `miss/error`，**非硬判据**，资源字段 `progressNotification`。
2. 完成后执行 `content query --uri content://media/external/downloads --projection _id:_display_name:relative_path:size:_data:is_pending`；解析 `Row:` 行，按 `_display_name=p1-chain.bin` 与 `relative_path=Download/XDownload/` 选中候选。该 projection 非 0 退出时退回不含 `is_pending` 的查询，由文件可见性兜底。
3. 物理路径优先取 `_data`（必须匹配 `/Download/XDownload/<PublicDirName>` 结尾），并回退 `/sdcard/Download/XDownload/<name>` 与 `/storage/emulated/0/Download/XDownload/<name>`；`ls -l` 确认可见。
4. 计算哈希：优先 `adb shell sha256sum <path>`；失败时用 `adb exec-out cat` 经 `cmd` 重定向到主机临时文件再算，临时文件随后删除。哈希须等于主机预期（默认参数固定绑定 `D65B2C1DF3CB7C8B5AAB9C61646E781A0EC1C80EF6762D3C9D793C7C6BF8B7BB`，并与实拉 fixture 内容复算一致）。
5. `IS_PENDING`：查询到列时须为 `0`；为 `1` 判失败；列缺失但公共路径文件可见且哈希匹配时以文件可见性兜底，并记录 `isPendingConfirmedBy=file_visibility`。MediaStore 行存在时同时核对 `size == SizeBytes`。
6. `run-as ... find files -type f` 全量结果与 `ls -l files/downloads/<name>` 确认私有目录没有同名文件；存在则判 `private_dir_contains_public_file`。
7. 证据文件：`public-download.txt`（查询原文与候选 ls）、`sha256-public-device.txt`、`dumpsys-notification-progress*.txt`；结果资源字段包含 `publicMediaRowCount`、`publicMediaRowFound`、`publicFile`、`publicSha256`、`publicSha256Method`、`publicIsPending`、`privateTargetFilePresent`。

### 3.3 清理与收尾

- 开跑前先做一次同名公共测试文件预清理，避免旧文件冒充本轮产物；预清理查询或删除异常即 ABORT。
- `finally` 保留：按 PID 停 fixture、`adb reverse --remove tcp:<Port>`、`am force-stop`、`KEYCODE_HOME`、`pm clear`、`adb uninstall cn.xdownload.mobile.dev`、包已卸载核对。
- 新增公共清理：先按 MediaStore 行 `_id` 执行 `content delete --uri content://media/external/downloads/<id>`，再对候选路径执行 `adb shell rm -f`；回读查询与 `ls` 判定 `public_test_file_remaining`。
- 新增包列表核对：读取 `pm list packages` 后过滤含 `xdownload` 的条目，要求仅为 `cn.xdownload.mobile`（`only_real_package=True`）；真实包只出现在只读列表数据中，未作为任何 adb 命令的包参数。
- 清理项进入 `cleanup.log` 与 `result.json.resources.cleanupIssues`；清理问题会把 PASS 降为 FAIL/退出码 1。

### 3.4 SelfTest（主机侧、无 adb）

新增 8 项（原 14 项保留），共 22 项：

- 15/16：`xdP1Target` 传参与空值缺省；
- 17：默认期望内容哈希字符串与长度/格式；
- 18/19：MediaStore `Row:` 解析、名称/相对目录选择、`is_pending=0/1/unknown`；
- 20：`_data` 优先与 `/sdcard`、`/storage/emulated/0` 回退、非公共路径排除判定；
- 21：下载中通知仅认活动块，排除 AppSettings 假阳性；
- 22：`pm list packages` 的 xdownload 包过滤。

## 4. 构建与验证证据

环境：Windows x64；构建前进程检查 `XDOWNLOAD_BUILD_PROCS=0`；工作目录 `XDownload/mobile/android`。

### 4.1 Gradle（统一命令，未 clean）

```powershell
.\gradlew.bat :app:assembleDebug :app:testDebugUnitTest --console=plain
```

- 首轮（日志 `build/w10-inc4-gradle.log`）退出码 **0**：`BUILD SUCCESSFUL in 6s`，`46 actionable tasks: 8 executed, 38 up-to-date`；`:app:compileDebugKotlin`、`:app:packageDebug`、`:app:testDebugUnitTest` 均实际执行。
- 首轮 APK 为 68,912,423 bytes，zip 检查发现 `classes4.dex` 前有 299,330 bytes 空洞（zipflinger 增量打包）。仅删除本次生成的 `app/build/outputs/apk/debug/app-debug.apk`（路径已校验）后重跑同一命令，日志 `build/w10-inc4-gradle-repackage.log`，退出码 **0**：`BUILD SUCCESSFUL in 3s`，`46 actionable tasks: 1 executed, 45 up-to-date`。
- 末轮 APK 68,613,095 bytes；zip 119 个条目，>4096 bytes 的空洞 0；`classes3.dex` 含 `xdP1Target`、`xdP1Url`，`classes3.dex/classes8.dex` 含 `mediastore:downloads`。
- 单测 XML：`MediaStorePathsTest` 4、`TaskErrorTextTest` 2、`TasksReducerTest` 6，合计 12；`failures=0 errors=0 skipped=0`。

### 4.2 新候选 APK

| 路径 | 大小 (bytes) | SHA-256 |
|---|---:|---|
| `mobile/android/app/build/outputs/apk/debug/app-debug.apk` | 68,613,095 | `82B13D92BA1564DCA1C4B2B4DC4D55A2917BD7029919DBBB9BF58ABF6B1BD165` |
| `mobile/android/build/apk/XDownload-Mobile-P1-W10-hostops-harness-debug.apk`（复制） | 68,613,095 | `82B13D92BA1564DCA1C4B2B4DC4D55A2917BD7029919DBBB9BF58ABF6B1BD165` |
| `mobile/android/build/SHA256SUMS.txt` 新增条目 | 清单 612 bytes / 5 行 | 与上列一致 |

`-HostPreflightOnly` 的 aapt 校验输出：`apk sha ok name=XDownload-Mobile-P1-W10-hostops-harness-debug.apk size=68613095 sha256=82B13D92…D165`、`aapt ok package=cn.xdownload.mobile.dev`。

### 4.3 冻结件复核

| 文件 | 大小 (bytes) | SHA-256 |
|---|---:|---|
| `mobile/android/build/apk/XDownload-Mobile-P1-W10-debug.apk` | 68,547,707 | `F21CF5C35967FC3A6CA96218CBE9E06BE9B61EEBF6D47936757D853CD59C3B29` |
| `mobile/android/build/apk/XDownload-Mobile-P1-W10-hostops-debug.apk` | 68,611,291 | `12D9471898F2EC23E0A713BF13BD0AF48E5F5FBE1538E3BA39BFC5F9AE9DC15B` |
| `mobile/android/scripts/cha-chain-test.ps1` | 72,003 | `687ABD8DD7475B9A8ECCCCC5BB1A23B24F1B849CCA3767C1B814B07367301C6A` |

`build/SHA256SUMS.txt` 原 4 行与修改前逐行比对一致；本轮只追加候选 APK 一行。两个冻结 APK 的大小/哈希与任务给定值一致。

### 4.4 脚本主机侧校验

- PS 5.1 Parser：`PARSE_ERRORS=0`；文件前 3 字节 `EF BB BF`。
- `-SelfTest`：`SELFTEST result=PASS pass=22 fail=0 total=22`，退出码 0。
- `-WhatIf -Adb B:\dev\android-sdk\platform-tools\adb.exe`：`VERDICT result=WHATIF exit=0 reason=plan_only`；未启动 fixture、未调用设备。
- `-HostPreflightOnly -Port 18767 -Adb no-such-adb-should-not-be-called`：`VERDICT result=HOSTPREFLIGHT exit=0 reason=fixture_health_ok`；实际 fixture 内容哈希为 `D65B2C1DF3CB7C8B5AAB9C61646E781A0EC1C80EF6762D3C9D793C7C6BF8B7BB`，fixture `status=200`、`fixture.log` 共享读通过，fixture 进程已停。
- 本机 PATH 未含 adb；`-WhatIf` 使用默认 `-Adb adb` 时在主机校验阶段 ABORT（退出码 2），窗口 runner 需显式传 `-Adb` 或在 PATH 提供 adb。该路径未调用设备。

## 5. 排除项与取舍

- **原脚本零改动**：`cha-chain-test.ps1` 是待测窗口冻结件；本轮仅复制为 `cha-hostops-test.ps1` 并在副本修改。
- **未执行 adb 设备命令**：构建、单测、Parser、SelfTest、WhatIf、HostPreflightOnly 均在主机侧；未安装/清理/查询任何设备。
- **未在脚本中加 `--where` 过滤**：直接查询 Downloads 集合并由 PowerShell 按名称/相对目录筛选，避免设备 shell 引号差异；输出规模由样本目录现状决定。
- **IS_PENDING 兜底**：content 查询不接受 `is_pending` 列时退回无该列查询，再用共享路径文件可见性 + 哈希匹配佐证；查询接受该列时以列值 `0` 为硬判据。
- **进度通知非硬判据**：仅在轮询已见 `downloading` 行后抓一次，权限弹窗处理后时序到达即记录；缺失不影响 PASS/FAIL。
- **中间 APK 作废**：首轮 68,912,423 bytes APK 含 zip 空洞，仅删除本轮生成的 `app-debug.apk` 后重打包；未 clean，冻结 APK 未触碰。
- **私有目标兼容**：`-TargetRef ''` 或非 `mediastore:downloads` 时保留原私有文件哈希判据，并记录公共判据不适用。

## 6. 未完成项 / UNVERIFIED

| 项 | 现状 | 后续窗口验证 |
|---|---|---|
| 真机公共 Downloads 落盘（UNVERIFIED） | `AndroidHostOps` + harness targetRef + 脚本判据仅经编译/主机单测；真机未执行 | CH-A 窗口运行 `cha-hostops-test.ps1`，核对 `public-download.txt`、`public_file`、`publicSha256` 与 `privateTargetFilePresent=False` |
| EMUI content query / `is_pending` 列（UNVERIFIED） | 投影/输出解析仅在 SelfTest 样例验证；设备实际列名、退出码、路径映射未取证 | 窗口记录 `public-download.txt`；必要时按设备输出修订解析 |
| 下载中进度通知（UNVERIFIED） | 纯函数与样例验证；实际 FGS 通知文本与时序未取证 | 窗口查看 `progress_notification=...` 与 `dumpsys-notification-progress*.txt` |
| 清理 `content delete` / `rm -f` 与包列表（UNVERIFIED） | 函数已编译/解析；设备上 MediaStore 删除权限、残留查询、仅真实包断言未实测 | 窗口核对 `cleanup.log`、`public_test_file_remaining=False`、`only_real_package=True` |
| `exec-out cat` 哈希回退（UNVERIFIED） | 主机代码路径已写；设备缺少 `sha256sum` 的分支未实测 | 窗口按 `publicSha256Method` 记录；必要时构造无 sha256sum 环境 |
| 私有目标（`-TargetRef ''`）新脚本兼容（UNVERIFIED） | 仅静态保留原判据；未真机跑新副本的私有链路 | 后续窗口可选跑一次，与原脚本结果对照 |
| 真机弹窗/通知/截图/续传全链路（既有 UNVERIFIED） | 原脚本窗口 4 之后仍待 CH-A 复验；本轮未改动其逻辑 | 随本轮 CH-A 窗口一起取证 |

## 7. hostops 脚本独立复核修复（H1/M1–M5，2026-12-20）

- 依据：`mobile/docs/p1/w10-hostops-review.md`；范围仅 `mobile/android/scripts/cha-hostops-test.ps1` 与本文件。未开真机、未执行 adb 设备命令；未触碰冻结的 `cha-chain-test.ps1`、`P1ChainHarness.kt`、任何 APK。
- 脚本：2,123 行，133,841 bytes，SHA-256 `1E6011DE80BA594CEA265DD715D18C235C914976C428A3B01A65FCD5AFDD7EDA`。
- 修改摘要：
  - H1：私有落点改为直系 `run-as ... sh -c 'test -f files/downloads/<name> && echo yes || echo no'`，配合纯函数 `Test-PrivateTargetDirectPath`/`Test-PrivateTargetProbeResult`；`privateTargetFilePresent` 仅取直系探针结果。`find files -type f` 仅用于私有目标哈希定位，且排除 `.host-stage/`；不再按全树叶子名判定。
  - M1：新增 `Get-PublicTargetSnapshot` 与 `Get-PublicTargetCriteriaResult`；公共 PASS 必须同时满足有效 MediaStore 查询 exit=0、匹配行存在、`is_pending=0`（主查询或按 `_id:is_pending` 再查一次）、文件存在、设备 sha256 等于主机预期。查询失败/行缺失/`is_pending` 非 0 或 unknown 均写具体失败原因（`public_media_row_missing`、`public_is_pending_unverified` 等）；`file_visibility` 兜底已取消。
  - M2：harness 终态 PASS 后进入公共发布等待：每 500ms、上限 15s，直到行存在、`is_pending=0`、文件存在且 sha256 匹配；超时写 `public_publish_wait_timeout:<lastReason>` 并记录 `publicPublishWait*` 资源字段。等待判定与轮询节奏为纯函数 `Get-PublicPublishObservationStatus`/`Get-PublicPollAttemptDecision`。
  - M3：fixture 启动、预期内容哈希、reverse 预检/建立均留在 `preflight` 阶段；端口占用/启动失败/healthz 失败由 `Get-FailureOutcome` 归为 ABORT（exit 2）。`Stage='run'` 移到 reverse 核对完成之后、安装之前。
  - M4：新增 `adb reverse --list` 预检与纯函数 `Test-ReversePortPresent`/`Get-ReverseAddPrecheck`；`tcp:<Port>` 已存在即 ABORT（exit 2）且不覆盖；`ReverseAdded` 仅在本轮 `reverse` 命令成功 exit=0 后置 true；收尾只删本轮端口，脚本中无 `--remove-all`。
  - M5：新增 `Get-NotificationAggregatedCounters`/`Get-NotificationPermissionAssessment`/`Get-CompletionNotificationStatus`；权限弹窗非 `allowed` 且 `dumpsys package`/通知 blocked 计数判定未授权时，`completion_notification=UNVERIFIED(permission)`，不影响 hostops 主链；权限已授予但通知缺失仍为 `FAIL`。`result.json` 顶层分别写 `hostops_criteria` 与 `completion_notification`；总 verdict：hostops 任一失败→FAIL；hostops PASS + 通知 FAIL→FAIL；hostops PASS + 通知 PASS/UNVERIFIED(permission)→PASS（UNVERIFIED 写入 reason 与 completion_notification）。
  - L3 保持非硬判据，其余判据维持。
- SelfTest：新增 23–38 共 16 项（H1 2、M1 7、M2 2、M3 1、M4 1、M5 3），原 22 项保留；输出 `SELFTEST result=PASS pass=38 fail=0 total=38`，退出码 0。
- 主机校验：PS 5.1 Parser `PARSE_ERRORS=0`；前 3 字节 `EF BB BF`；`-WhatIf` → `VERDICT result=WHATIF exit=0 reason=plan_only`；`-HostPreflightOnly -Port 18767` → `VERDICT result=HOSTPREFLIGHT exit=0 reason=fixture_health_ok`，fixture 已停。
- 禁用词自检：对脚本与本文件字面量检索 14 词表，0 命中。
- 未决/UNVERIFIED：真机 `is_pending`/blocked 计数/直系探针行为尚未设备取证，CH-A 窗口复验；H2/M6/L1/L2/L4 属复核报告其它条目，本轮脚本任务未改。
