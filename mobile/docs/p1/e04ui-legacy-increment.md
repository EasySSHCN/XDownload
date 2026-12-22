# E-04 UI / H-03 旧明文迁移短窗准备增量（复审前）

- 日期：2026-12-20
- 角色：复审前 CH-A 短窗准备子代理（`e04ui-legacy-prep`）
- 范围：为 LEAD 审批的 CH-A 15–20 min 短窗准备 A（E-04 Android UI 直接点击验证）与 B（H-03 旧明文迁移设备侧验证）；**仅准备，未开真机/模拟器、未执行任何 adb 设备命令**。
- 写入范围：`mobile/android/app/src/main/java/cn/xdownload/mobile/{E04UiLegacyProbe.kt(新),MainActivity.kt,data/EngineClient.kt}`、`mobile/android/scripts/cha-pre-review-test.ps1(新)`、`mobile/android/build/apk/XDownload-Mobile-P2-e04ui-legacy-debug.apk(新)`、`mobile/android/build/e04ui/*(新)`、本文件与 `pre-review-window-execution.md`。
- 零改动：既有 `build/apk/*.apk`、`build/SHA256SUMS.txt`、既有 `scripts/cha-*.ps1`、`internal/**`、`cmd/**`、`mobile/contracts/**`、`p1-review-criteria.md`、`p1-evidence-index.md`；未重编 native so。

## 1. 代码与探针改动

| 文件 | 行数/改动 | 说明 |
|---|---|---|
| `mobile/android/app/src/main/java/cn/xdownload/mobile/E04UiLegacyProbe.kt` | 新增 148 行 | 仅 debug 探针（`BuildConfig.DEBUG` 守卫，release 无入口）。`xdE04UiProbe=true`（可选 `xdE04ProbeTag`）：读 `settings.get`（SettingsRepository）与当前任务列表摘要（EngineTaskRepository ready 后 observeTasks），逐行 key=value 追加 `files/e04ui-probe.log`；字段值将空格/换行编码为 `%20/%0A`。`xdLegacyResume=<taskId>`：用独立 `EngineClient` 发 `task.action {ids:[taskId],action:"resume"}`，把**引擎原始响应 JSON** 追加 `files/legacy-probe.log`（`op=resume task=… result=raw code=… raw_json=…`）。不输出密钥明文。 |
| `mobile/android/app/src/main/java/cn/xdownload/mobile/data/EngineClient.kt` | 172→176 行（`call` 复用 `callRaw`；新增 `callRaw`） | `callRaw(method, params)` 返回契约原始 envelope 字符串；binder 失败仍映射 `EngineException`。仅探针调用。 |
| `mobile/android/app/src/main/java/cn/xdownload/mobile/MainActivity.kt` | 671→692 行（+21 行） | ① debug 块（onCreate/onNewIntent）调用 `E04UiLegacyProbe.maybeRun` 与 `maybeHandleUiDebugNav`；② 调试导航入口 `--ez xdUiOpenNewTask true [--es xdUiPrefillUrl <url>]`：设置 `debugNewTaskRequest` 状态，XdRoot 的 `LaunchedEffect` 回任务根页并用 `NewTaskSheet(initialText=url)` 打开**真实**新建弹层（仍由真实点击「询问」chip /「添加任务」/弹窗按钮提交，没有直接调用提交 API）；③ 新增 `DebugNewTaskRequest` 数据类与两个 extra 常量。 |

- 未改任何 UI 文案、布局、业务提交路径、NewTaskSheet/EngineSettingsContent/SettingsViewModel；X-04 冲突 ask 弹窗与 defaultTargetRef 单选均沿用当前 UI 实现。
- 探针数据流：UI 真实点击 → `SettingsViewModel.setDefaultTargetRef` / `NewTaskSheet.submit` → `SettingsRepository.patch` / `EngineTaskRepository.addTasks` → 引擎；探针只读 `settings.get` 与任务列表，不代替点击。

## 2. 构建与单测

- 构建前确认：无其它 XDownload gradle 构建进程（`Get-CimInstance Win32_Process` 过滤 `XDownload` + `gradle`，仅见历史 gradle daemon 与本次无活跃 gradlew）。
- 命令（工作目录 `XDownload/mobile/android`）：
  `gradlew.bat :app:assembleDebug :app:testDebugUnitTest --console=plain`（首轮 21s，exit 0；增量 APK 检出 zipflinger 空洞 `classes5.dex 51842`，删除本轮 `app/build/outputs/apk/debug/app-debug.apk` 后重打 3s，exit 0，`ZIP_ENTRIES 120` / `HOLES_GT4096 0 []`）。
- 单测 XML：46 tests / 0 failures / 0 errors / 0 skipped（MediaStorePaths 4、SafTarget 7、SecretStorePure 10、NewTaskPolicy 3、SettingsFormat 5、TaskErrorText 2、TasksReducer 6、SharePayloadParser 9；本轮无新增 JVM 单测）。
- 未重编 native：APK 内 `libxdengine.so`/`libxdhost.so` 沿用当前 jniLibs（与主清单一致）。

| 产物（相对 `mobile/android/`） | 大小 (bytes) | SHA-256 |
|---|---:|---|
| `build/apk/XDownload-Mobile-P2-e04ui-legacy-debug.apk` | 69,011,174 | `CEDD4B1D73E53774140DAD8D0CDDAA8B608D69DD154366EA2500F185F0B1CB10` |
| `app/build/outputs/apk/debug/app-debug.apk`（同字节） | 69,011,174 | 同上 |
| `build/e04ui/SHA256SUMS.txt`（2 行，新清单） | — | `F9A0A9CA021FA17193DE81FCE926AB1A6429A856FCB1AA115C1902BA7C5CB4C1` |

## 3. 脚本与自检

- 新增 `mobile/android/scripts/cha-pre-review-test.ps1`（122,284 bytes / 2,038 行，UTF-8 BOM `EF BB BF`，SHA-256 `B2C15CEB686229F5626EF529DE005A02B06F516CE0FF9B74C49481D10C7B8142`）。保留：主机校验、adb 进程级超时（默认 30s/install 60s/logcat+dump 15s，超时 Kill → ExitCode 124）、设备离线短路、Win32/远程 shell 引号、通知权限弹窗点击（仅精确「允许」）、`finally` 收尾、禁止整表 reverse 清理（只 `reverse --remove tcp:<Port>`）、禁止关闭 WiFi、真实包零操作。
- 自检输出（均记录于 `build/e04ui/`）：
  - `-SelfTest`：`SELFTEST result=PASS pass=32 fail=0 total=32`（exit 0；`build/e04ui/selftest.txt`）。覆盖 Win32 引号、远程 shell 引号、bounds/中心、key=value 解码、Compose checked 解析（含 checkable 祖先）、UI 文本定位、legacy seed 结构（paused/headers/proxy/无 ref）、tasks.json 明文/清除/行缺失/键残留判定、备份明文检测、探针快照取最新 seq、焦点包解析、权限弹窗 allow/mismatch/non-notification/malformed、adb 超时映射、在线判定、EnginePrep 决策、授权/权限回读、包过滤、fixture preflight reason、原始错误码解析、可点击祖先命中点。
  - PS 5.1 Parser：`PS51_PARSER_ERRORS=0`；BOM 首 3 字节 `EF BB BF`（`build/e04ui/selfcheck.txt`）。
  - `-WhatIf -Adb B:\dev\android-sdk\platform-tools\adb.exe`：exit 0，`result=WHATIF`（`build/e04ui/check-whatif/`），设备/fixture 零动作。
  - `-HostPreflightOnly -Adb no-such-adb-should-not-be-called`：exit 0，`result=HOSTPREFLIGHT`（`build/e04ui/check-hostpreflight/`），fixture `/healthz` 就绪、冲突夹具 4096B（SHA-256 `EDEC6B4D…17FC67`）与 legacy 夹具 65536B 读取成功、运行中共享读 `fixture.log` 含 `REQ`+`status=200`、fixture 已停止。
- 判据与窗口步骤见 `pre-review-window-execution.md`（≤100 行）；A1/A2/B 的 PASS 字段与失败原因码均在脚本 `result.json.e04ui` / `result.json.legacy`。

## 4. 冻结件核对（实测，未触碰）

| 文件（相对 `mobile/android/`） | 大小/哈希 | 结论 |
|---|---|---|
| `build/SHA256SUMS.txt` | 892 bytes / `EF338182F44F6C100DEB980E96C5E6B97C60FD2F99B307882E067BB65A343490` | 与 B-02 记录一致；7 行逐项复算 ok=True |
| `build/apk/XDownload-Mobile-P2-e04-final-debug.apk` | 68,931,866 / `3679C01770BA45DC801802BE9B6C1FE29AA0067D520BB3965D18A82E5F2D8DCD` | 未变 |
| `build/apk/XDownload-Mobile-P2-e04-ui-debug.apk` | 68,925,834 / `372BCC9536C2C742712026108A52A39E6ADAD597C0883202B173A10C0ACED3DE` | 未变 |
| `build/apk/XDownload-Mobile-P2-w3-debug.apk` | 68,987,242 / `1F4B6A2C55EFAA8440B928098559AEF72CE9A7A5E0B59206D75C467F3519A8CE` | 未变 |
| `scripts/cha-chain-test.ps1` | `687ABD8DD7475B9A8ECCCCC5BB1A23B24F1B849CCA3767C1B814B07367301C6A` | 未变 |
| `scripts/cha-w3-test.ps1` | `384E97696FBE39BB3B5D9543AFFBFFAFF031444338A2DE20D40D2C2127993D6A` | 未变 |

- 新 APK 另存为新文件名，未覆盖任何已存在 APK；新清单只写在 `build/e04ui/SHA256SUMS.txt`。
- `internal/`、`cmd/`、`mobile/contracts/` 本轮零改动；native so 哈希与主清单前三行一致（复算 ok）。

## 5. 排除项（避免窗口重复试错）

- **不通过 UI 直接写任务/设置**：脚本对 A1 点击真实 RadioButton 行，对 A2 点击真实 FilterChip/按钮/AlertDialog；仅新增两个 debug-only 入口（打开新建 sheet 并预填 URL、读取 settings/tasks/原响应），没有 substitute 提交路径。
- **A2 的「重命名」「取消」定位**不使用固定坐标：先记录弹窗出现前 sheet 内同名文本节点 bounds，再从弹窗 dump 候选中排除，要求唯一候选；找不到即失败留 dump，不盲点。
- **A2 第二路径选「取消」而非「跳过」**：取消路径可同时验证「弹窗消失 + sheet 保留 + 无新任务/文件」，与重命名路径互补；「跳过」返回的是一般 `E_CONFLICT` 错误文案（非三选一弹窗），本轮短窗不覆盖，避免增加不稳定分支。
- **B 旧明文「重新 add 成功」不设为本窗判据**：旧行会保留为 paused（引擎语义），直接 add 同 URL 会命中 `in_use_by_task`/on_disk 冲突路径；本窗聚焦已裁定的「启动清明文 + resume 返回 `E_STATE` + 行保留 + 备份清白」，重新 add 属后续可选验证，避免窗口内引入额外清理分支。
- **B 迁移备份断言采用 4s 重试窗口**：主文件重写与 `PurgeBackups` 在启动流程中先后执行，轮询可能命中两者之间的瞬间；重试后仍发现明文才判 FAIL。
- **未改 H-03 Go 语义**：`rehydrateRestoredSecrets`/`ScrubPersistedSecrets`/`PurgePersistedBackups` 只按现有实现验证；只读代码核对错误文案为 `older engine version`、错误码 `E_STATE`。
- **A1 初始态依赖 `pm clear` 后默认 `private`**：B 完成后脚本执行 `pm clear` 再进入 A；若基线读回非 `private` 直接以 `ui_baseline_target_not_private` 中止，不猜测历史数据。

## 6. 未决风险与窗口提示

1. 设备侧尚未执行：所有 PASS 判据待 CH-A 窗口实测，本文件不将任何设备项记为 PASS。
2. Compose uiautomator dump 对设置页 RadioButton 的 checked 暴露方式以实机为准；脚本优先取 checkable 祖先，再取同行可点击容器内 checkable 兄弟节点，若仍为 `unknown` 会判 FAIL 并留 dump（不静默放行）。
3. 冲突下载完成后探针任务名依赖引擎 `TaskSummary.name == out`（Go `summaryLocked` 实测字段为 `Name: t.Out`，已代码核对）；若任务状态轮询超时（默认 30s）会留最后一次探针日志与 `files/downloads` 清单。
4. `adb reverse` 预检要求端口未被占用，冲突即 ABORT；窗口前后端口 `18771` 可能被其它会话占用时改用 `-Port` 并同步脚本参数（脚本按 `$Port` 生成全部 URL）。
5. 旧明文占位值为测试夹具（`legacy-plaintext-e04ui-*`），出现在 seed 文件与设备 tasks.json 中属预期；证据副本只留工作区。
6. 禁用词自检：本文件、`pre-review-window-execution.md`、新增脚本、探针 Kotlin、MainActivity/EngineClient 改动按任务给定词表做字面检索，0 命中（范围：上述文件全文；维度：字面子串匹配）。
