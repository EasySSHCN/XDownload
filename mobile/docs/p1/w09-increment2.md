# W-09 第二增量：设置页真实接线到引擎 settings.get / settings.patch（2026-12-20）

- 角色：W-09 子代理（w09-settings-wiring）。
- 范围：仅修改 `XDownload/mobile/android/` 并新增本文件；`internal/`、`cmd/`、`mobile/contracts/`、`mobile/spike/`、`releases/` 零改动；未开真机/模拟器，零 adb/hdc 设备命令；未执行 git commit/push。
- 冻结件保护：`build/apk/XDownload-Mobile-P1-W10-debug.apk`（F21CF5C3…）、`build/apk/XDownload-Mobile-P1-W10-hostops-debug.apk`（12D94718…）、`build/apk/XDownload-Mobile-P1-W10-hostops-fixed-debug.apk`（8B7AB257…）、`build/SHA256SUMS.txt`、`scripts/cha-chain-test.ps1`、`scripts/cha-hostops-test.ps1`、`P1ChainHarness.kt` 均未触碰；新候选写 `app/build/...` 并另存新文件 `build/apk/XDownload-Mobile-P1-W09-settings-debug.apk`，新清单另建 `build/settings/SHA256SUMS.txt`。
- 结论：下载分组已通过独立 `SettingsRepository` 绑定同一 `:engine` 服务调用 `settings.get` 加载当前值、`settings.patch` 提交更新；加载态/失败重试/失败回滚/E_CONFLICT 重拉提示均已接入；Gradle 构建与单测退出码 0；真机行为未取证（UNVERIFIED）。

## 1. 文件清单与行数

相对 `XDownload/`：

| 文件 | 行数 | 变更 |
|---|---:|---|
| `mobile/android/app/src/main/java/cn/xdownload/mobile/data/SettingsRepository.kt` | 75 | **新增**：独立 `EngineClient` 绑定 `:engine`；`load()` 调 `settings.get`；`patch(rev, patch)` 调 `settings.patch`；响应解析失败映射 `E_BAD_RESPONSE`；非主进程不绑定。 |
| `mobile/android/app/src/main/java/cn/xdownload/mobile/data/EngineJson.kt` | 203 | 修改（152→203）：新增 `parseSettingsResult` / `parseSettingsValues`（严格校验 6 个 required 键、conflict 枚举、数值范围）与 `buildSettingsPatchParams`（null 字段省略、空 patch 报错）。 |
| `mobile/android/app/src/main/java/cn/xdownload/mobile/feature/settings/SettingsFormat.kt` | 55 | **新增**：纯函数 `normalizeRelDir`（镜像 `cleanRelDir`）、`kbToBps`/`bpsToKbCeil`（KB/s↔B/s，向上取整）、`SettingsPatch.applyTo`（乐观 UI 与回滚）、conflict 文案映射。 |
| `mobile/android/app/src/main/java/cn/xdownload/mobile/feature/settings/SettingsViewModel.kt` | 193 | **新增**：加载/重试；乐观提交并在失败时还原旧 values/rev；`E_CONFLICT` 时重新 `settings.get` 再发事件；一次性 `SettingsEvent`（Saved / SaveFailed / ReloadedAfterConflict）。 |
| `mobile/android/app/src/main/java/cn/xdownload/mobile/feature/settings/EngineSettingsContent.kt` | 591 | **新增**：下载分组真实设置 UI：加载态、失败态+重试、只读项、文本/单选/stepper/滑杆/数值输入、提交中禁用与进度、Snackbar 反馈。 |
| `mobile/android/app/src/main/java/cn/xdownload/mobile/feature/settings/SettingsModels.kt` | 118 | 修改（77→118）：新增 `EngineSettingField`（6 个键的标题/说明/可编辑标记，顺序与 schema 一致）；移除 DOWNLOAD 分组的占位条目；其余分组占位保持原样。 |
| `mobile/android/app/src/main/java/cn/xdownload/mobile/feature/settings/SettingsSubScreen.kt` | 251 | 修改（243→251）：新增 `settingsViewModel` 参数；`DOWNLOAD` 分支渲染 `EngineSettingsContent`；外观分支（本地 AppPreferences）与其他分组占位保持原样。 |
| `mobile/android/app/src/main/java/cn/xdownload/mobile/MainActivity.kt` | 292 | 修改（294→292）：根组合创建 `SettingsViewModel` 并传入设置二级页。 |
| `mobile/android/app/src/main/java/cn/xdownload/mobile/XdApp.kt` | 34 | 修改（33→34）：`AppContainer` 新增 `settingsRepository`。 |
| `mobile/android/app/src/test/java/cn/xdownload/mobile/feature/settings/SettingsFormatTest.kt` | 73 | **新增**：4 个 JVM 单测（键集与可编辑标记、子目录归一/越界、KB/s 向上取整与溢出、patch 局部应用）。 |
| `mobile/android/app/src/main/res/values{,-zh-rTW,-en,-ko}/strings.xml` | 各 189 | 修改（各 158→189）：4 语言各新增 31 条设置页文案；同步更新下载分组摘要与版本文案（移除旧的 mock 字样）。 |
| `mobile/android/build/apk/XDownload-Mobile-P1-W09-settings-debug.apk` | — | **新增候选**（与 `app/build/.../app-debug.apk` 同字节）。 |
| `mobile/android/build/settings/SHA256SUMS.txt` | 2 行 | **新增**：仅登记本轮候选与 `app-debug.apk` 哈希/大小；现有 `build/SHA256SUMS.txt` 零改动。 |
| `mobile/docs/p1/w09-increment2.md` | 本文件 | 新增。 |

未修改：`data/EngineClient.kt`、`data/EngineTaskRepository.kt`、`core/contract/*`（生成物）、`P1ChainHarness.kt`、`scripts/*`、`AndroidManifest.xml`、Gradle 依赖/版本配置。

## 2. 接线方式与界面行为

### 2.1 仓库与调用链

```text
SettingsSubScreen(DOWNLOAD)
  → EngineSettingsContent
      → SettingsViewModel(StateFlow<SettingsUiState> + SharedFlow<SettingsEvent>)
          → SettingsRepository
              → EngineClient（独立绑定同一 :engine 服务，AIDL call）
                  → EngineService → xd_call("settings.get" / "settings.patch")
```

- 加载：进入「下载」设置页触发 `load(force=true)`；成功取 `rev + values` 写入状态；首次失败显示「读取引擎设置失败」+ 本地化错误 + 重试按钮；已有值时刷新失败在内容顶部显示错误条+重试，保留上次已确认值并标注失败。
- 提交：编辑后立即或点「保存」调用 `settings.patch { rev, patch }`；提交期间禁用控件并显示「正在保存…」；引擎确认后以返回的 `values/rev` 覆盖 UI 并提示「设置已保存」。
- 失败回滚：提交前先保存 `baseValues/baseRev`，乐观更新只用于界面反馈；非冲突错误时恢复旧 `values/rev`，并弹出「保存失败，已恢复原值：<本地化错误>」。
- rev 冲突：收到 `E_CONFLICT` 后调用 `settings.get` 重拉最新 `rev/values`，覆盖页面状态并提示「设置已在别处更新，已重新读取，请确认后再保存」；本轮不自动重放原 patch，由用户确认后重新提交。若重拉也失败，则恢复旧值并显示重拉错误。
- 错误文案：使用现有 `formatActionError`（`TaskErrorText.kt`，按 `ErrorObject.code` 映射 18 码 + detail 诊断截断），任务错误映射保持原样。

### 2.2 已接键清单（以 `engine-api.schema.json` / `settings.go` 为准）

| 设置键（schema 精确名） | 类型/范围 | UI 控件 | 真实行为与生效时机（本轮实读 `internal/enginefacade/settings.go` 与 W-06 文档） |
|---|---|---|---|
| `defaultTargetRef` | string，非空 | 只读文本 + 「只读」标记 | 引擎仅接受 `private`；非 private 返回 `E_UNSUPPORTED`（需宿主存储回调）。UI 不提交此键。 |
| `defaultRelDir` | string，可空串 | 文本框 + 「保存」；本地校验镜像引擎（反斜杠归一、去 `.`/空段、过滤 `..`/NUL/绝对路径） | 保存并回显，引擎会归一化；W-06 记录 `task.add` 尚未自动套用默认子目录，因此副文案标明「保存后仅记录，新建任务暂未套用」。 |
| `conflict` | enum：`ask/overwrite/rename/skip` | 单选（4 项） | 保存并回显；W-06 记录调度器同名冲突处理尚未接线，`task.add` 仅接受等于当前默认值的覆盖值，其他覆盖值返回 `E_UNSUPPORTED`；副文案说明尚未接入同名冲突处理。 |
| `maxConcurrent` | integer，1..16 | 数值 stepper（− / 值 / ＋），边界禁用 | 保存后下次 `engine.start` 构造调度器时传入；现有调度器 `maxConc` 字段未参与运行期并发门控，副文案如实说明「下次引擎启动传入调度器，当前调度器尚未启用并发门控」。 |
| `connectionsPerTask` | integer，1..64 | 滑杆（1..64 离散 64 档，松手提交）+ 当前数值 | 仅保存/回显；W-06 记录分段器连接上限为固定值、任务级 connections 尚未接线；副文案说明当前仅保存并回显。 |
| `globalLimitBps` | integer，≥0，单位 bytes/second | 文本框（整数 KB/s，0=不限速）+ 「保存」；下方显示当前精确引擎值 `%d B/s` | 保存后立即调用 `scheduler.ApplyLimits(bpsToKB(v),0)`；调度器单位为 KB/s，非零值向上取整。副文案说明立即应用与 KB/s 取整；UI 将 KB/s×1024 提交，显示时按向上取整换算。 |

- 布尔键：schema `SettingKeys/SettingsValues` 中 6 个键均非 bool，本轮未渲染开关控件。
- 未知/不支持键：`SettingsPatch` 使用生成类型（仅 6 个键），UI 仅暴露 5 个可编辑键，没有提交任何未知键的路径；`defaultTargetRef` 保持只读，避免触发 `E_UNSUPPORTED`。
- 外观（主题/语言）继续走本地 `AppPreferences`，本轮未改；网络/BT/通知/存储/关于分组继续占位，未扩大改动面。

## 3. 构建与测试证据

环境：Windows x64；工作目录 `XDownload/mobile/android`；`JAVA_HOME=C:\Program Files\Java\jdk-21.0.9+10`、`ANDROID_HOME=B:\dev\android-sdk`、`GRADLE_USER_HOME=B:\dev\.gradle`。

### 3.1 构建前并发检查

- `Get-CimInstance Win32_Process` 按命令行含 `XDownload[\\/]mobile[\\/]android` 且进程名为 `java/gradle/go` 过滤：`XDOWNLOAD_BUILD_PROCS=0`；构建期间仅 1 个 XDownload Gradle 构建。

### 3.2 命令与退出码

```powershell
.\gradlew.bat :app:assembleDebug :app:testDebugUnitTest --console=plain
```

- 第 1 轮（新增代码后）：`GRADLE_EXIT=0`，`BUILD SUCCESSFUL in 11s`，`46 actionable tasks: 18 executed, 28 up-to-date`；`:app:compileDebugKotlin`、`:app:packageDebug`、`:app:testDebugUnitTest` 均实际执行。日志：`%TEMP%\w09-settings-gradle.log`。
- 第 2 轮（更新 4 语言摘要/版本字符串后）：`GRADLE_EXIT=0`，`BUILD SUCCESSFUL in 5s`，`46 actionable tasks: 8 executed, 38 up-to-date`；`:app:testDebugUnitTest UP-TO-DATE`（测试结果沿用第 1 轮）。日志：`%TEMP%\w09-settings-gradle2.log`。
- 第 3 轮（`load()` 增加 `saving` 并发守卫后，最终交付轮）：`GRADLE_EXIT=0`，`BUILD SUCCESSFUL in 5s`，`46 actionable tasks: 7 executed, 39 up-to-date`；`:app:compileDebugKotlin`、`:app:packageDebug`、`:app:testDebugUnitTest` 均实际执行。日志：`%TEMP%\w09-settings-gradle3.log`。
- 构建警告仅为既有 AGP 9 弃用选项（`android.builtInKotlin=false`、`android.newDsl=false`、`applicationVariants` 等）与 Kotlin `@StringRes` 目标提示，无编译错误。

### 3.3 单测

`app/build/test-results/testDebugUnitTest/*.xml`（均 failures=0 errors=0 skipped=0）：

| 测试类 | tests |
|---|---:|
| `cn.xdownload.mobile.engine.MediaStorePathsTest` | 4 |
| `cn.xdownload.mobile.feature.settings.SettingsFormatTest`（本轮新增） | 4 |
| `cn.xdownload.mobile.feature.tasks.TaskErrorTextTest` | 2 |
| `cn.xdownload.mobile.feature.tasks.TasksReducerTest` | 6 |
| **合计** | **16** |

新增 4 项：`engineFieldsMatchFrozenSettingKeys`、`relativeDirectoryNormalizationMirrorsEngineRules`、`limitKbConversionRoundsUpAndRejectsOverflow`、`patchAppliesOnlyProvidedKeys`。

### 3.4 新候选 APK

| 路径（相对 `XDownload/mobile/android/`） | 大小 (bytes) | SHA-256 |
|---|---:|---|
| `app/build/outputs/apk/debug/app-debug.apk` | 69,138,819 | `3BEA3ED527827D057CDE0BA66A43CA44B53C1F3F816068B14CE2023C9C7008D8` |
| `build/apk/XDownload-Mobile-P1-W09-settings-debug.apk`（新文件，同字节复制） | 69,138,819 | `3BEA3ED527827D057CDE0BA66A43CA44B53C1F3F816068B14CE2023C9C7008D8` |

- APK mtime：2026-12-20 11:39:53；zip 条目 119 个；>4096 bytes 的空洞 0（未出现 zipflinger 增量空洞，无需删除重打）。
- 作废的中间候选（同一路径的旧字节，非交付物）：大小 69,138,819，SHA-256 `215748546E14CB80B9351175BF5E66F6B8DCD7A48AE0BB39FFB127BEE404B9DE`；已由第 3 轮产物覆盖。
- `aapt2 dump badging`：`package: name='cn.xdownload.mobile.dev' versionCode='2000000' versionName='2.0.0-dev' compileSdkVersion='35'`；`minSdkVersion:'29'`；`targetSdkVersion:'35'`；`native-code: 'arm64-v8a'`。
- `aapt2 dump resources` 可回读本轮新增字符串资源（例：`string/settings_engine_loading`、`string/settings_global_limit` 等）。
- `build/settings/SHA256SUMS.txt`：2 行，SHA-256 `26105CE7AA3865DF0FBC3960B714C53C8ED06BACCD6B3B8DBED1284A62188EA5`；只登记上述两个路径的 69,138,819 / `3BEA3ED5…7008D8`。

### 3.5 冻结件未变（实测）

| 文件（相对 `XDownload/mobile/android/`） | 大小 (bytes) | SHA-256 | mtime |
|---|---:|---|---|
| `build/apk/XDownload-Mobile-P1-W10-debug.apk` | 68,547,707 | `F21CF5C35967FC3A6CA96218CBE9E06BE9B61EEBF6D47936757D853CD59C3B29` | 2026-12-20 09:43:02 |
| `build/apk/XDownload-Mobile-P1-W10-hostops-debug.apk` | 68,611,291 | `12D9471898F2EC23E0A713BF13BD0AF48E5F5FBE1538E3BA39BFC5F9AE9DC15B` | 2026-12-20 10:52:49 |
| `build/apk/XDownload-Mobile-P1-W10-hostops-fixed-debug.apk` | 68,617,323 | `8B7AB2572A744806C34055F96A4E5AC197A356F4B471E9D63D5ED940B5A79734` | 2026-12-20 11:08:47 |
| `build/SHA256SUMS.txt` | 751 | `9BCA85F11755BE33221AD52FF8964B33409FC81CD60805B4614E4CAA33CACB7E` | 2026-12-20 11:09:00 |
| `scripts/cha-chain-test.ps1` | 72,003 | `687ABD8DD7475B9A8ECCCCC5BB1A23B24F1B849CCA3767C1B814B07367301C6A` | 2026-12-20 10:36:08 |
| `scripts/cha-hostops-test.ps1` | 133,841 | `1E6011DE80BA594CEA265DD715D18C235C914976C428A3B01A65FCD5AFDD7EDA` | 2026-12-20 11:10:33 |
| `app/src/main/java/cn/xdownload/mobile/P1ChainHarness.kt` | 17,897 | `746EA0B30A8F3E33A8DE7A7D3F64DFE8E4C0746CC93C08CD44372AB10B3EDD02` | 2026-12-20 10:55:27 |

- 三个冻结 APK 哈希与任务给定 `F21CF5C3…` / `12D94718…` / `8B7AB257…` 一致；`build/SHA256SUMS.txt` 现执行 `build/w10-inc4-gradle.log` 后状态未动（本轮只读）。

## 4. 未完成项 / UNVERIFIED

1. **真机验证 UNVERIFIED**：真机打开设置页后的加载/失败重试/编辑提交/失败回滚/rev 冲突重拉提示均未在设备执行（本轮零 adb/hdc 设备命令）；`settings.get/patch` 在 `:engine` AIDL 上的实际往返仅通过编译/静态链路与主机单测覆盖，未做设备级联调。
2. **rev 冲突细节**：`E_CONFLICT` 重拉后不自动重放原 patch，由用户重新确认；重拉本身失败时的错误提示已实现但未在真机/集成测试中复现；`settings.changed` 事件未订阅，外部修改将在进入页面重载或 patch 冲突重拉时体现。
3. **其余分组接线**：网络与代理、BT/磁力、通知与后台、存储、关于与更新仍为占位；外观（主题/语言）继续本地 `AppPreferences`，本轮保持原行为。
4. **引擎侧既有边界（本轮只读确认，未改 `internal/`）**：`defaultRelDir` 未自动套用到 `task.add`；同名冲突处理未接入调度器；`maxConcurrent` 仅在下次 `engine.start` 传入且现有调度器无运行期并发门控；`connectionsPerTask` 仅保存/回显；`defaultTargetRef` 仅 `private`；`globalLimitBps` 需按 KB/s 向上取整。UI 已按这些真实行为加副文案，未宣称热生效。
5. **测试缺口**：新增单测只覆盖纯映射/归一/换算/局部 patch；`EngineJson` 的 settings 解析依赖 `org.json`（当前 JVM 单测使用 android.jar 桩，未加独立 JSON 测试依赖），未写 Compose UI/仪器测试，也未对真实引擎做主机侧集成调用。
6. **全局限速显示口径**：输入框以整数 KB/s 编辑并提交 `KB×1024 B/s`；若外部写入非 1024 倍数的 B/s 值，页面显示向上取整后的 KB/s 与精确 B/s，用户点保存会按整数 KB/s 向上对齐（副文案已说明取整）。

## 5. 排除项与自检

- **排除了改 Go 引擎设置实现的路线**：以 schema 与 `internal/enginefacade/settings.go`、W-06 文档为真源；本轮仅改 Android 客户端，`internal/` 零改动。排除 `defaultTargetRef` 编辑与未知键透传：引擎对非 `private` 返回 `E_UNSUPPORTED`、未知键返回 `E_INVALID`；UI 只读/不暴露未知键。
- **排除了把 `maxConcurrent`/`connectionsPerTask` 标为热生效的文案**：依据 `settings.go` 注释与 W-06 §settings 表（`maxConcurrent` 仅下次启动传入且调度器无并发门控、`connectionsPerTask` 仅保存）；UI 使用明确的生效时机副文案。
- **排除了在本轮接入 `settings.changed` 事件流**：SettingsRepository 只做按需 get/patch；避免新增第二套事件消费与生命周期协调，页面进入时强制重拉 + 冲突重拉已覆盖本轮需要。
- **排除了在 `EngineClient`/`EngineTaskRepository` 上改共用实现**：新增独立 `SettingsRepository` 绑定同一 `:engine` 服务，保持任务仓库与 W-10 harness 路径零改动，降低回归面。
- **排除了新增 bool 开关**：6 键无 bool 类型；`conflict` 用单选，数值用 stepper/滑杆，路径/限速用文本输入。
- **禁用词自检**：对第 1 节全部改动/新增源码、4 份 `strings.xml` 与本文件按任务给定 14 词表逐词字面量检索（范围：上述文件全文；维度：字面量匹配），命中 0 条。
- **路径核对**：写入仅位于 `XDownload/mobile/android/` 与 `XDownload/mobile/docs/p1/w09-increment2.md`；三个冻结 APK、既有 `build/SHA256SUMS.txt`、两份 CH-A 脚本与 `P1ChainHarness.kt` 扫描哈希与 mtime 均保持上表值。
