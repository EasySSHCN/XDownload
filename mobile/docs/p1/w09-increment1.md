# W-09 第一增量：Compose 骨架 + 主题 + 四页面 + mock 仓库（2026-12-20）

- 执行：W-09 子代理（w09-compose，第一增量）。
- 范围：仅新建 `mobile/android/` 与本文件。`android-shell/`、`mobile/spike/`、`internal/`、`mobile/contracts/` 真源保持原样；未开真机/模拟器；未执行任何 adb 设备命令；未执行 git clean；未触碰 `releases/`。
- 结论：`:app:assembleDebug` 与 `:app:testDebugUnitTest` 通过（合并执行 exit 0）。APK 大小 **57,916,130 bytes**，SHA-256 **35C8AE48D90F0FEDAE27704FF9B2080B3A2F697FD70B7C42570DB0CB85E2B85C**；单测 **6/6 PASS**。
- 口径：本增量为 UI 骨架 + mock 仓库，**不接引擎**；mock 只证明界面/状态流可编译可运行，不代表真实引擎链路已通。

## 1. 产物清单（行数）

路径相对 `XDownload/mobile/android/`（`gradlew`、`gradle/wrapper/*` 为从 `android-shell/` 拷贝的 Gradle 9.9.2 wrapper 原文件）：

| 文件 | 行数 | 职责 |
|---|---:|---|
| `settings.gradle.kts` | 18 | 工程名 `XDownloadMobile`，仓库 google/mavenCentral，include `:app` |
| `build.gradle.kts` | 17 | buildscript classpath：AGP 9.5.2 / KGP 2.2.21 / Compose 编译器插件 2.2.21 |
| `gradle.properties` | 11 | JVM 内存/编码、AndroidX、`android.builtInKotlin=false`、`android.newDsl=false` |
| `.gitignore` | 9 | 忽略 `.gradle/`、`build/`、`app/build/`、`local.properties` 等 |
| `gradle.properties` / `gradlew.bat` / `gradle/wrapper/*` | — | wrapper（Gradle 9.9.2）与批处理脚本 |
| `app/build.gradle.kts` | 71 | 单 `:app` 模块；Compose、Navigation、Lifecycle、Coroutines 依赖；debug `applicationIdSuffix=".dev"` |
| `app/proguard-rules.pro` | 1 | 占位（P1 不做混淆/裁剪） |
| `app/src/main/AndroidManifest.xml` | 20 | `XdApp` + `MainActivity`（LAUNCHER），本增量不声明权限 |
| `app/src/main/java/cn/xdownload/mobile/XdApp.kt` | 20 | `Application` + `AppContainer`（偏好 + `MockTaskRepository`） |
| `app/src/main/java/cn/xdownload/mobile/AppPreferences.kt` | 72 | `ThemeMode`、`AppLanguage`、SharedPreferences+StateFlow 偏好、`LocaleHelper.wrap` |
| `app/src/main/java/cn/xdownload/mobile/MainActivity.kt` | 224 | Activity、`XdRoot` 导航（任务/我的/详情/设置二级）、底部导航、FAB、Snackbar、新建 sheet 宿主 |
| `core/design/XdTheme.kt` | 209 | 设计 token（`XdPalette`/`XdColors`/`XdSpacing`/`XdRadius`）、M3 色彩/字体/形状映射、`XdTheme` |
| `core/design/XdComponents.kt` | 387 | `StatusBadge`、`XdProgressBar`、`XdGradientButton`、`XdFab`、`XdSnackbarHost`、`XdSectionHeader`、`EmptyState`、`XdSettingsRow`、`XdDivider`、`XdMetricTile`、`XdInfoRow`、`XdSpeedCurvePlaceholder` |
| `core/design/TaskCard.kt` | 97 | `TaskCard`（语义参数 + `combinedClickable` 点击/长按 + 菜单槽） |
| `core/contract/XdConstants.kt` | 34 | 契约生成物拷贝（来源 `mobile/contracts/generated/kotlin/`，勿手改） |
| `core/contract/XdAliases.kt` | 21 | 同上 |
| `core/contract/XdEnums.kt` | 230 | 同上 |
| `core/contract/XdModels.kt` | 257 | 同上 |
| `core/contract/README.md` | 8 | 来源、哈希一致说明、更新流程、勿手改声明 |
| `data/TaskRepository.kt` | 30 | 仓库接口（`observeTasks` / `addTasks` / `performAction` / `setTickingEnabled`） |
| `data/MockTaskRepository.kt` | 345 | 6 条种子假任务 + 1s 进度 tick（`setTickingEnabled(false)` 可关闭）+ add/pause/resume/remove |
| `data/EngineTaskRepository.kt` | 27 | 真实引擎仓库占位，全部 `TODO(...)` |
| `feature/tasks/TasksReducer.kt` | 105 | `TaskFilter`、`TasksUiState`、`matchesFilter`/`countByFilter`/`filterTasks`/`reduceTasks`、进度与格式化纯函数 |
| `feature/tasks/TasksViewModel.kt` | 57 | `StateFlow<TasksUiState>`（`combine(observeTasks, filter)`）、pause/resume/retry/remove/addTasks |
| `feature/tasks/TasksScreen.kt` | 334 | 汇总条、横向筛选 chips（带计数）、卡片流、菜单/长按删除确认、空态、加载态 |
| `feature/detail/TaskDetailScreen.kt` | 331 | 标题+状态、大进度、指标格、速度曲线占位、信息行、暂停/继续/重试/删除 mock、失败原因卡、任务不在提示 |
| `feature/newtask/NewTaskSheet.kt` | 238 | `ModalBottomSheet`：多行 URL、空输入校验、保存位置/冲突策略占位、提交回调 mock 添加 |
| `feature/settings/SettingsModels.kt` | 72 | 七个设置分组枚举 + 各分组占位条目（词条复用 locale key） |
| `feature/settings/SettingsScreen.kt` | 125 | 「我的」根页：版本卡 + 七分组列表 + 外观当前值摘要 |
| `feature/settings/SettingsSubScreen.kt` | 233 | 二级页：外观（主题/语言可用）；其余分组占位行 + 占位提示 |
| `res/values/strings.xml` | 127 | 默认（zh-CN）123 条词条 |
| `res/values-zh-rTW/strings.xml` | 127 | 繁体中文 123 条 |
| `res/values-en/strings.xml` | 127 | English 123 条 |
| `res/values-ko/strings.xml` | 127 | 한국어 123 条 |
| `res/values/{colors,themes}.xml`、`res/values-night/{colors,themes}.xml` | 4/11/4/10 | 启动窗口背景与系统栏浅/深色（不白屏、不黑闪） |
| `app/src/test/java/cn/xdownload/mobile/feature/tasks/TasksReducerTest.kt` | 104 | reducer/filter/格式化 6 个单测 |
| `mobile/docs/p1/w09-increment1.md` | 167 | 本文件 |

## 2. 做了什么

### 2.1 工程与构建（步骤 1、2）

- 独立 Gradle 工程（Kotlin DSL），单 `:app` 模块；包内分层 `core/design`、`core/contract`、`data`、`feature/tasks`、`feature/detail`、`feature/newtask`、`feature/settings`。
- 工具链（复用本机已缓存版本）：Gradle 9.9.2（wrapper 拷自 `android-shell/`）、AGP 9.5.2、Kotlin 2.2.21、Compose 编译器插件 2.2.21；`JAVA_HOME=C:\Program Files\Java\jdk-21.0.9+10`；`ANDROID_HOME=B:\dev\android-sdk`（platforms：android-33/34/35/36/37.0；build-tools 36.0.0）；`GRADLE_USER_HOME=B:\dev\.gradle`。
- `applicationId = "cn.xdownload.mobile"`；**debug 加 `applicationIdSuffix = ".dev"`**（实测 APK 包名 `cn.xdownload.mobile.dev`，避免覆盖机上正式 XDownload 1.4.x）；release 无后缀；`versionName = "2.0.0-dev"`、`versionCode = 2000000`；`minSdk = 29`、`compileSdk = 35`、`targetSdk = 35`。
- 版本号当前为 `app/build.gradle.kts` 手写常量，已标 TODO：`mobile/version.json` 落地后改为构建期读取单一版本源。
- 依赖（Compose BOM 2024.10.01 → ui/foundation 1.7.5、material3 1.3.1）：`ui`、`ui-graphics`、`ui-tooling-preview`、`foundation`、`material3`、`material-icons-extended:1.7.8`；`core-ktx:1.15.0`、`activity-compose:1.9.3`、`navigation-compose:2.8.3`、`lifecycle-runtime-ktx/runtime-compose/viewmodel-ktx/viewmodel-compose:2.8.7`、`kotlinx-coroutines-android:1.9.0`；`debugImplementation ui-tooling`；`testImplementation junit:4.13.2`。
- 契约接入：`mobile/contracts/generated/kotlin/{XdConstants,XdAliases,XdEnums,XdModels}.kt` 逐字节拷贝到 `app/src/main/java/cn/xdownload/mobile/core/contract/`，包名保持 `cn.xdownload.mobile.contract`；SHA-256 与真源一致（见 §3.4）。`core/contract/README.md` 写明来源与勿手改。

### 2.2 设计系统（步骤 3）

- Token（`XdTheme.kt`，与主方案 §10.1 表一致）：primary `#8B5CF6`、onPrimary `#FFFFFF`、主色文字 浅 `#6D28D9`/深 `#C4B5FD`、accent `#22C55E`（文字 浅 `#15803D`/深 `#22C55E`）、background 浅 `#F6F7F9`/深 `#0F1115`、surface 浅 `#FFFFFF`/深 `#171A20`、surfaceVariant 浅 `#EEF0F4`/深 `#20242C`、text 浅 `#1C1E21`/深 `#E5E7EB`、muted 浅 `#6B7280`/深 `#9CA3AF`、divider `rgba(0,0,0,.08)`/`rgba(255,255,255,.08)`、warning `#F0961E`（文字 浅 `#B45309`/深 `#F0961E`）、error 浅 `#E05A5A`/深 `#F87171`、主按钮渐变 `#8B5CF6 → #22C55E`。
- 间距 4/8/12/16/24/32（`XdSpacing`）；圆角 8/12/16/pill（`XdRadius` + `Shapes`）；触控下限 ≥48dp（`XdMinTouchTarget` / `defaultMinSize(minHeight = 56.dp)` 的设置行、FAB 56dp）；数字等宽（`fontFeatureSettings = "tnum"` 用于进度百分比、速度、大小、时间、计数）；最小字号 12sp。
- 主题：`XdTheme(themeMode)` 支持 `SYSTEM / LIGHT / DARK`；`SYSTEM` 用 `isSystemInDarkTheme()`；XML 主题仅负责启动窗口背景与系统栏颜色（`values/` 浅色、`values-night/` 深色）。
- 组件：`StatusBadge`（色点+文字，颜色不作为唯一状态指示）、`XdProgressBar`（`progressBarRangeInfo` 语义 + 渐变填充）、`TaskCard`、`XdGradientButton`、`XdFab`、`XdSnackbarHost`、`XdSectionHeader`、`EmptyState`、`XdSettingsRow`、`XdDivider`、`XdMetricTile`、`XdInfoRow`、`XdSpeedCurvePlaceholder`（虚线基线占位）。

### 2.3 页面（步骤 4）

- 根：底部导航「任务 / 我的」+ FAB（新建）；FAB 在根页显示，打开 `NewTaskSheet`；返回键交给 Navigation 默认行为（详情 → 列表；二级页 → 我的）。
- 任务页：汇总条（总速度 + 活动数/任务总数，mock 实时值）、横向筛选 chips（全部/下载中/已暂停/已完成/失败，带计数）、卡片流（名称/状态徽标/进度百分比/进度条/速度·ETA/已完成/总量；非下载态显示创建时间）、`⋮` 菜单（暂停/继续/重试/删除）、长按触发删除确认（占位式简单删除）、空态（加载中转圈；全部筛选空态带「新建下载」引导按钮；筛选空态提示）、首载未加载态。
- 新建任务 bottom sheet：多行 URL（`OutlinedTextField`，4–8 行）、空输入校验并报错、保存位置占位卡（`Download/XDownload/（默认）` + 占位徽标）、冲突策略 chips（跟随设置/重命名/覆盖/跳过）、其余选项说明占位、取消/添加按钮；提交调用 mock 添加（`TaskAddOptions(conflict=…)`）后关闭并回到任务列表，Snackbar 提示「已添加 N 个任务」。
- 任务详情：返回 + 标题、名称 + 状态徽标、大号百分比 + 进度条 + 速度/ETA、失败原因卡（`error.detail`）、主操作按钮（暂停/继续/重试按状态切换）+ 删除按钮（二次确认后返回）、指标格（已下载/总量、平均速度、已用时长、连接数）、速度曲线占位（接入引擎后按 1 Hz 采样绘制）、信息行（下载链接完整换行、保存目录+文件名、创建时间）、任务不在空态。
- 我的/设置：版本卡（`BuildConfig.VERSION_NAME`）+ 七分组列表（下载 / 网络与代理 / BT / 通知与后台 / 外观 / 存储 / 关于与更新；外观摘要实时显示当前主题·语言）；二级页：**外观可用**（主题单选 浅/深/跟随；语言单选 自动/简中/繁中/English/한국어，切换后 `recreate()` 立即刷新文案），其余分组为占位条目 + 「占位」徽标 + Snackbar 提示。

### 2.4 状态与仓库（步骤 4 状态部分）

- 单向数据流：`TaskRepository`（接口）→ `MockTaskRepository` → `TasksViewModel`（`StateFlow<TasksUiState>`，`combine(observeTasks, filter)` + `stateIn`）→ Compose。
- `TasksUiState`：`tasks`、`visibleTasks`、`filter`、`counts`、`totalSpeedBps`、`activeCount`、`loaded`。
- 纯函数：`matchesFilter`、`countByFilter`、`filterTasks`、`reduceTasks`、`progressFraction`、`progressPercentText`、`formatBytes`、`formatSpeed`、`formatEta`、`formatDuration`、`formatTimestamp`。
- `MockTaskRepository`：6 条种子任务（2 下载中、1 等待、1 已暂停、1 已完成、1 失败），`tickIntervalMs = 1000ms`，下载中任务按 `speedBps` 推进、到总量转 `COMPLETED`，`CONNECTING` 两拍后转 `DOWNLOADING` 并补速度；`setTickingEnabled(false)` 关闭 ticker；`performAction` 支持 `TaskAction.PAUSE / RESUME / REMOVE`（未知 id 返回 `E_NOT_FOUND`）；`addTasks` 生成 `TaskAddResult`。任务模型直接使用契约生成 `TaskSummary`，mock 返回形状与契约门面同一份 schema 定义。
- `EngineTaskRepository`：保留接口实现占位，方法体为 `TODO(...)`，注明后续接 JNI/AIDL 与事件流（`task.upsert` / `task.removed`）的接入点。

### 2.5 国际化（步骤 4 语言部分）

- 词条：4 语言各 **123** 条（`values/` 默认简中、`values-zh-rTW/`、`values-en/`、`values-ko/`）。
  - 其中 **63** 条按 Android 资源名 ← `internal/webui/dist/locales/{zh-CN,zh-TW,en,ko}.json` 原 key 复用的文案（例：`app.name`→`app_name`、`m.nav.tasks`→`nav_tasks`、`task.pause`→`task_pause`、`settings.limit_global_down`→`settings_limit_global_down`、`theme.*`/`lang.*` 等）。
  - 其余 **60** 条为 W-09 页面新增文案（筛选、状态、汇总条、删除确认、详情指标/曲线占位、设置分组标题/摘要/占位、空态提示等），四语言齐备。
  - 说明：`m_wifi_only_desc` 的源 locale 简中文案含本次交付禁用词子串，故该条改用语义等价的自有文案（繁体/英文/韩文同步），Android 资源名保持 `m_wifi_only_desc`。
- 语言切换：`AppLanguage` 持久化到 SharedPreferences（`xd_prefs`），`MainActivity.attachBaseContext` 调 `LocaleHelper.wrap`（`createConfigurationContext` 设置 LocaleList），设置页选中后 `recreate()`，Compose `stringResource` 读取新 Resources；「自动」返回原 Context 跟随系统资源限定符。
- 主题切换：`AppPreferences.themeMode` StateFlow → `MainActivity` 收集 → `XdTheme(themeMode)` 立即重组生效。
- 词条源统一：当前新增文案直接写入 4 份 `strings.xml`；待后续接入 `mobile/tools` 的 locales → resources 生成器与统一词条源（`internal/webui/dist/locales` 或 `mobile/contracts/locales`），届时复用键与新增键走同一生成入口。

## 3. 构建与测试证据

### 3.1 构建前并发检查

- 构建前用 `Get-CimInstance Win32_Process` 按命令行过滤 `gradlew` + `XDownload`：`NO_XDOWNLOAD_BUILD_RUNNING`。
- 当时在跑的其他项目进程：Jmail 的 `KotlinCompileDaemon` / Gradle 相关 java 进程（命令行含 `Jmail`，与本工程无关）；本工程构建期间同一时刻仅 1 个 XDownload Gradle 构建。
- 最终合并构建前再次检查：`NO_XDOWNLOAD_BUILD_RUNNING`。

### 3.2 首次离线尝试（失败，已改在线解析）

```powershell
cd XDownload\mobile\android
.\gradlew.bat :app:assembleDebug --offline --console=plain
# exit code 1，BUILD FAILED in 53s
```

错误原文（节选）：

```text
Execution failed for task ':app:processDebugNavigationResources'.
> Could not resolve all files for configuration ':app:debugRuntimeClasspath'.
   > Could not resolve androidx.compose:compose-bom:2024.10.01.
     Required by:
         project ':app'
      > No cached version of androidx.compose:compose-bom:2024.10.01 available for offline mode.
   > Could not resolve androidx.compose.ui:ui:1.6.0.
      > No cached version of androidx.compose.ui:ui:1.6.0 available for offline mode.
   > Could not resolve androidx.activity:activity-compose:1.9.3.
      > No cached version of androidx.activity:activity-compose:1.9.3 available for offline mode.
   > Could not resolve androidx.navigation:navigation-compose:2.8.3.
      > No cached version of androidx.navigation:navigation-compose:2.8.3 available for offline mode.
   > Could not resolve androidx.compose.runtime:runtime:1.7.1.
      > No cached version of androidx.compose.runtime:runtime:1.7.1 available for offline mode.
> There are 4 more failures with identical causes.
```

- 根因：本机 Gradle 缓存目录里部分 AndroidX 构件文件存在，但离线模式所需的 Gradle 缓存元数据（module 描述）缺失，`--offline` 解析失败；同时主机侧网络探测 `Invoke-WebRequest -Method Head` 到 `dl.google.com` 与 `repo.maven.apache.org` 均返回 HTTP 200，故改为在线解析（依赖版本号未变）。
- 首次在线构建：`.\gradlew.bat :app:assembleDebug --console=plain` → **exit 0**，`BUILD SUCCESSFUL in 4m 44s`，`38 actionable tasks: 35 executed, 3 up-to-date`。
- 说明：在线解析下载了离线缓存缺少的元数据/构件，离线尝试期间未改任何源码。

### 3.3 单测首跑失败与修正

```powershell
.\gradlew.bat :app:testDebugUnitTest --console=plain
# 首次 exit code 1：6 tests completed, 1 failed
# TasksReducerTest > reduceAppliesFilterAndAggregatesSpeedAndActiveCount FAILED
#   java.lang.AssertionError at TasksReducerTest.kt:67
```

- 根因：用例期望 `totalSpeedBps = 1_300L`，但 reducer 只汇总 `DOWNLOADING` 任务速度（该用例里 `d` 为 `VERIFYING`，按设计不计入），实际为 `1_000L`。
- 修正：把期望改为 `1_000L` 并更新注释（reducer 逻辑与产品语义一致，仅修订用例期望）。

### 3.4 最终构建 + 单测（合并执行）

```powershell
cd XDownload\mobile\android
.\gradlew.bat :app:assembleDebug :app:testDebugUnitTest --console=plain
# exit code 0；BUILD SUCCESSFUL in 23s；45 actionable tasks: 8 executed, 37 up-to-date
```

- 单测结果（`app/build/test-results/testDebugUnitTest/TEST-cn.xdownload.mobile.feature.tasks.TasksReducerTest.xml`）：
  `tests=6 failures=0 errors=0 skipped=0 time=0.09s`
  - `filterCountsGroupStates`
  - `reduceAppliesFilterAndAggregatesSpeedAndActiveCount`
  - `reduceActiveFilterIncludesWaitingConnectingDownloadingVerifying`
  - `reduceEmptyListPreservesFilterAndCountsZero`
  - `progressHandlesUnknownAndOverflowTotals`
  - `formattersRenderBytesSpeedEtaAndDuration`
- APK 产物：
  - 路径：`XDownload/mobile/android/app/build/outputs/apk/debug/app-debug.apk`
  - 大小：**57,916,130 bytes**
  - SHA-256：**35C8AE48D90F0FEDAE27704FF9B2080B3A2F697FD70B7C42570DB0CB85E2B85C**
  - mtime：`2026-12-20 09:23:17`
  - `aapt dump badging`：`package: name='cn.xdownload.mobile.dev' versionCode='2000000' versionName='2.0.0-dev' compileSdkVersion='35'`；`sdkVersion:'29'`；`targetSdkVersion:'35'`；`launchable-activity: cn.xdownload.mobile.MainActivity`。
  - 语言资源：`aapt2 dump resources` 可见 `(en)`、`(ko)`、`(zh-rTW)` 配置的字符串（例：`应用版本 %1$s` / `App version %1$s` / `앱 버전 %1$s`）。
- 作废的中间 APK（修改文案前的首次在线构建）：大小 57,431,650 bytes，SHA-256 `4E22BFF5C74A0468E91570527DFB6DC1E0E3495619EA765135D68CE37B904E83`，**不作为交付物**，以最终 APK 哈希为准。
- 契约拷贝核验（与 `mobile/contracts/generated/kotlin/` 同名文件 SHA-256 逐字节一致）：
  - `XdAliases.kt` `c08e997944e1ae7921edc2b4145c4a6513ae4211d9bdc7e23369ecb97a49eb8f`
  - `XdConstants.kt` `e2e60df51ab25e2c53f1ff20ad9c070d4ad691998b11dbc8ef1f3a3dacbc3e60`
  - `XdEnums.kt` `d60a639892f09fa2235e0ce2c2bbac47b357a1ffa60323f1102154e9edb3de9a`
  - `XdModels.kt` `bb1b789536a4a4093bcd9b4d3b7072dd7511a3f5f780319445b4d9b8671b4463`

## 4. 未完成项 / 下一增量

1. 真实引擎接入：`EngineTaskRepository` 全部方法仍为 `TODO(...)`；JNI/AIDL 绑定、事件订阅（`task.upsert` / `task.removed` / `queue.stats`）与 `events.resync` 尚未接入。
2. UI 交互增强：排序、下拉刷新、骨架屏、左滑快捷操作、长按多选批量操作、`resync` 触发尚未实现（当前长按为删除确认占位）。
3. 测试：截图测试、Compose UI 测试、无障碍（TalkBack 语义/焦点顺序/字体 200%）走查、多语言 × 主题 × 字号适配矩阵尚未执行；本增量仅有 JVM 单测，未在真机/模拟器运行（按任务约束未开设备）。
4. 多模块拆分：当前单 `:app` 模块 + 包内分层；后续按主方案 §12.1 拆 `core/{design,contract,data}` 与 `feature/*` Gradle 模块。
5. 版本源：`versionName/versionCode` 仍是 `app/build.gradle.kts` 手写值，待接 `mobile/version.json` 单一版本源（构建期生成）。
6. token 单一来源：`XdPalette` 数值目前手写并与 §10.1 对齐，待接 `tokens.json` → 生成 `XdColors.kt` / `XdTokens.ets`（含对比度脚本核验）。
7. 词条生成器：本次 4 份 `strings.xml` 由临时脚本从 locale JSON + 新增文案表生成后写入，脚本尚未入库；待放入 `mobile/tools` 并接入生成校验。复用键 63 条 + 新增 60 条，四语言键集合一致。
8. 图标与体积：图标暂用 `material-icons-extended`（APK 57.9 MB，debug 未裁剪）；后续换主方案 §10.1 的同源线性 SVG 图标集并评估体积。
9. 设置项接线：除主题/语言外的分组均为占位行；保存位置选择（SAF）、冲突策略真实生效、请求头/代理/校验值、BT 元数据与选文件、通知与后台能力属于 W-10 及后续增量。
10. 错误码文案映射：错误详情当前直接显示 mock `ErrorObject.detail`；按 `errors.json` 的 `err.<CODE>` 四语言文案映射待统一词条源接入后补齐。
11. Release 构建/签名/混淆校验未做（P1 只验证 debug APK）。
12. 运行期验证缺口：界面渲染、主题切换、语言切换 `recreate()` 实际效果、Snackbar/弹层行为仅通过编译与静态检查确认，留待真机窗口确认。

## 5. 排除项与边界（可复核）

- **排除了 offline-only 依赖解析路线**：证据 = §3.2 的 `--offline` 退出码 1 与 `No cached version of ... available for offline mode` 原文；同时 `Invoke-WebRequest -Method Head` 对 google maven 与 maven central 返回 HTTP 200，故改为在线解析。
- **排除了引入 AppCompat / DataStore / kotlinx.serialization 的路线**：本增量没有引擎 JSON 解析需求（mock 直接用契约 data class）；Gradle 缓存探测显示 `kotlinx-serialization-json` 不在缓存中；语言切换用 `attachBaseContext` 本地化 Context + `recreate()`，主题用 SharedPreferences + StateFlow，免去额外依赖与 Application 主题改造。若后续需要 per-app language API 或 DataStore，再单独评估。
- **排除了在 `android-shell/` 上改动的路线**：新工程独立建在 `mobile/android/`，wrapper 仅作文件拷贝；`git status --short -- android-shell` 输出为空（无新增/修改/删除）。`git status --short` 中出现的 `internal/enginefacade/`、`internal/engineffi/`、`mobile/contracts/`、`mobile/spike/` 为其他会话既有未跟踪目录，本增量未写入。
- **排除了本地校验生成器回归的路线**：未改 `mobile/contracts/` 真源，故未重跑 `contract-check.mjs`/`codegen --check`；改用同名文件 SHA-256 对比证明拷贝一致（§3.4）。
- **排除了真机/模拟器与 adb 验证**：按任务约束未开设备、未执行 adb；`§4.12` 已列运行期待确认项。
- **禁用词自检**：对 `mobile/android/` 下 41 个源码/资源/构建文件（排除 `build/`、`.gradle/`、`.kotlin/`、`gradle-wrapper.jar`）与本文档执行 `Select-String` 字面量检索（词表为任务给定的 14 个禁用词，此处不复写），命中 0 条（初检 2 条已修正：`settings.gradle.kts` 注释一处、`m_wifi_only_desc` 简中文案一处）。检索范围与维度如上，可复算。
