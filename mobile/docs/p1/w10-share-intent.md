# W-10 平台能力增量：分享接收 ACTION_SEND → 新建任务

- 日期：2026-12-20
- 范围：仅 `XDownload/mobile/android/` 与本文件；`internal/`、`cmd/`、`mobile/contracts/`、`mobile/spike/`、`releases/` 均零改动。未开真机/模拟器，未执行任何 adb/hdc 命令。
- 冻结件保护：`mobile/android/build/apk/XDownload-Mobile-P1-W10-debug.apk`（68,547,707 bytes，SHA-256 `F21CF5C3…C3B29`）、`XDownload-Mobile-P1-W10-hostops-fixed-debug.apk`（68,617,323 bytes，SHA-256 `8B7AB257…79734`）、其他已有候选 APK、`build/SHA256SUMS.txt`、`scripts/cha-chain-test.ps1`、`P1ChainHarness.kt` 全程保持原样（实测见 §5.4）；新 APK 只写 `app/build/...` 与新建 `build/apk/XDownload-Mobile-P1-W10-share-debug.apk`，新清单为新建 `build/share/SHA256SUMS.txt`。
- 结论：`MainActivity` 已声明 `ACTION_SEND`（text/plain、application/x-bittorrent、application/x-mpegurl、audio/x-mpegurl）并改为 `singleTask`；新增纯 Kotlin 解析核（文本 URL 提取 + 最小 bencode 解析取 `info` 原始字节切片算 SHA-1 生成 magnet）与 Android 侧 `EXTRA_STREAM` 读取（≤10MB）；`onCreate`/`onNewIntent` 解析后先回根再打开 `NewTaskSheet` 预填文本（不自动提交，重复分享替换）。JVM 单测新增 9 项（合计 25 项）全绿，`assembleDebug :app:testDebugUnitTest` 退出码 0。真机分享接收未取证（UNVERIFIED，见 §7）。

## 1. 文件清单（行数）

`mobile/android/` 下改动/新增：

| 文件 | 行数 | 变更 |
|---|---:|---|
| `app/src/main/AndroidManifest.xml` | 47 | **修改**：MainActivity 增加 `android:launchMode="singleTask"`；新增 `ACTION_SEND` + `DEFAULT` intent-filter，`text/plain`、`application/x-bittorrent`、`application/x-mpegurl`、`audio/x-mpegurl`；保留 `exported="true"` 与 `MAIN/LAUNCHER` 过滤器 |
| `app/src/main/java/cn/xdownload/mobile/share/ShareIntentParser.kt` | 257 | **新增**：纯 Kotlin（无 Android 依赖）`ShareLinkExtractor`、`BencodeReader`、`TorrentMagnet`、`readStreamLimited` |
| `app/src/main/java/cn/xdownload/mobile/share/ShareIntentReader.kt` | 110 | **新增**：Android 侧 `ShareIntentParser.parse(intent, contentResolver)`（`EXTRA_TEXT` + `EXTRA_STREAM` 读取、MIME/文件名判断、失败归类 `ShareEmptyReason`） |
| `app/src/main/java/cn/xdownload/mobile/MainActivity.kt` | 395 | **修改**（+96）：`pendingShare`/`shareSeq`；`onCreate` 冷启解析；`onNewIntent` 运行中解析（并保持 debug `P1ChainHarness.maybeStart`）；`XdRoot` 增加 `pendingShare`/`onShareConsumed`：先回根（`popBackStack(Routes.TASKS, false)`）、再开 `NewTaskSheet` 预填、`key(sheetSeed)` 重建实现重复分享替换；解析为空走 snackbar 提示、不弹层 |
| `app/src/main/java/cn/xdownload/mobile/feature/newtask/NewTaskSheet.kt` | 300 | **修改**（+6）：新增参数 `initialText: String = ""`，输入框初值改为 `rememberSaveable { mutableStateOf(initialText) }` |
| `app/src/main/res/values/strings.xml`、`values-en/strings.xml`、`values-ko/strings.xml`、`values-zh-rTW/strings.xml` | 各 192 | **修改**（+3/语言）：`share_no_link`、`share_torrent_invalid`、`share_torrent_too_large` |
| `app/src/test/java/cn/xdownload/mobile/share/SharePayloadParserTest.kt` | 169 | **新增**：9 个 JVM 单测（文本 URL 提取、bencode/info hash/magnet、键序变化、UTF-8 名称、畸形输入、流上限） |

未触碰：`TasksScreen.kt`、`TasksViewModel.kt`、`XdApp.kt`、`AppPreferences.kt`、`P1ChainHarness.kt`、`scripts/*`、`jniLibs/*`、已有 `build/apk/*` 与 `build/SHA256SUMS.txt`。

## 2. 解析纯函数（`share/ShareIntentParser.kt`）

### 2.1 文本 URL 提取（`ShareLinkExtractor.extract`）

- 候选正则：`(?:https?|ftp)://[A-Za-z0-9\-._~:/?#\[\]@!$&()*+,;=%]+` 与 `magnet:\?[^\s<>"'`\p{Cntrl}，。；：！？、（）【】《》]+`，大小写不敏感；支持多行、一行多个、正文混排。
- 尾标点裁剪：去掉结尾的 `.,;:!?'"` 与全角 `。，；：！？、…`，并按括号/方括号/花括号的配对数量裁掉未配对的尾 `)` `]` `}`（`(https://…zip)。` → `https://…zip`）。
- 合法性：http/https/ftp 要求 `://` 后 authority 非空且含字母数字（`http://`、`https://?` 丢弃）；magnet 要求查询串含非空 `xt=` 参数（`magnet:?`、`magnet:?dn=x` 丢弃）；前一个字符为 ASCII 字母数字或 `:`/`/`/`.` 的候选丢弃（`abchttp://…` 不截出伪链接；中文正文后直接跟链接仍可识别）。
- 去重保序（`LinkedHashSet`），结果以换行符连接交给输入框（每行一个 URL，与 `NewTaskSheet` 现有按行切分一致）。

### 2.2 `.torrent` → magnet（`BencodeReader` + `TorrentMagnet`）

- 最小 bencode 解析器：只扫描并校验边界（字符串长度越界、整数格式、列表/字典闭合、深度上限 64、长度数字 ≤9 位），**记录顶层 `info` 值的原始字节跨度**，用 `copyOfRange` 取原始字节算 SHA-1（**绝不重编码**，外层字典其他键的顺序、额外嵌套结构不影响 info 切片）。
- 顶层必须为字典、`info` 必须为字典且只能出现一次；不合法/截断/空/超过 10MB 返回 `null`（`runCatching` 兜底，不抛异常）。
- 输出：`magnet:?xt=urn:btih:<40位小写hex>`；若 info 字典含 `name.utf-8`（优先）或 `name`，追加 `&dn=<URLEncoder UTF-8 编码，+ → %20>`；空名称或 `.`/`..` 省略 `dn`。
- 流上限：`readStreamLimited(input, maxBytes)` 读取至多 10MB（`TorrentMagnet.MAX_TORRENT_BYTES = 10 * 1024 * 1024`），超过返回 `null`。

## 3. 投递与 UI

### 3.1 Manifest（`AndroidManifest.xml`）

- `MainActivity` 增加 `android:launchMode="singleTask"`：运行中收到分享经 `onNewIntent`（冷启经 `onCreate`）；`exported="true"` 保留（launcher 所需），仅接收 `ACTION_SEND` 的四种只读 MIME，不声明任何危险 action。
- 新增 intent-filter：`action.SEND` + `category.DEFAULT` + `text/plain` / `application/x-bittorrent` / `application/x-mpegurl` / `audio/x-mpegurl`；launcher 的 `MAIN` + `LAUNCHER` 过滤器原样保留。
- 新 APK 内 `aapt2 dump xmltree` 复核：`launchMode=2`（singleTask）、`exported=true`、`MAIN/LAUNCHER`、`ACTION_SEND/DEFAULT` 与四个 `mimeType` 均在（§5.3）。

### 3.2 Activity 解析（`MainActivity.kt`）

- `onCreate`：仅 `savedInstanceState == null` 时调用 `handleShareIntent(intent)`（配置重建不重复消费旧 intent）；`P1ChainHarness.maybeStart` 保持原调用。
- `onNewIntent`：`setIntent(intent)` 后调用 `handleShareIntent`；debug 下同时调用 `P1ChainHarness.maybeStart`（该函数自带 `xdP1Url` extra 判空与进程内 once 守卫，singleTask 不削弱既有调试链路）。
- `handleShareIntent`：仅 `ACTION_SEND` 进入；`shareSeq` 自增并捕获序号，`lifecycleScope.launch { withContext(Dispatchers.IO) { ShareIntentParser.parse(...) } }`，完成时仅当序号仍为最新才写入 `pendingShare`（后到分享覆盖先到，重复分享不叠加）；解析异常收敛为 `ShareParseResult.Empty(TORRENT_INVALID)`，进程不崩溃。
- `ShareIntentReader`：`EXTRA_TEXT` 取 `CharSequence`；`EXTRA_STREAM` 兼容 API 33+ `getParcelableExtra(name, Uri::class.java)`、旧 API 与 `clipData` 首项；流类型由 intent MIME、`ContentResolver.getType`、`OpenableColumns.DISPLAY_NAME` 的 `.torrent` 后缀判定；已有文本链接且流不像种子时跳过读流；流读取失败/非 bencode/超限分别归类。

### 3.3 导航与弹层（`XdRoot` + `NewTaskSheet`）

- `LaunchedEffect(pendingShare)`：
  - `Links(text)`：若当前路由并非 `tasks`，先 `navController.popBackStack(Routes.TASKS, inclusive = false)` 回到任务根（清掉设置二级页/设置页/详情页；`popBackStack` 返回 false 时 `navigate(TASKS)` 清空回退栈）；随后 `newTaskError = null`、`newTaskInitialText = text`、`sheetSeed += 1`、`showNewTaskSheet = true`。既有弹层在 `key(sheetSeed)` 下重建，内容被新分享替换；**不自动提交**，用户点「添加任务」后照常走 `tasksViewModel.addTasks`（保持原 `conflict`/`targetRef` 逻辑）。
  - `Empty(reason)`：不弹层，用既有 snackbar 显示 `share_no_link` / `share_torrent_invalid` / `share_torrent_too_large`（四语言已补齐）。
  - 处理完调用 `onShareConsumed()` 清空 `pendingShare`。
- 手动入口（FAB、空态按钮）经 `openEmptyNewTaskSheet` 清空预填文本并递增代次；取消/添加成功后同时清空 `newTaskInitialText`。`sheetSeed`/`newTaskInitialText` 为 `rememberSaveable`，配置重建后保持。
- 设计取舍：分享解析为空时**不打开弹层**，仅 snackbar 提示（避免空白弹层误导）；若弹层已打开而收到新分享，则原地替换为新内容（旧内容丢弃）。

## 4. 单元测试（JVM，纯 Kotlin，无 Android 依赖）

测试文件：`app/src/test/java/cn/xdownload/mobile/share/SharePayloadParserTest.kt`（9 项）。种子样本的期望 SHA-1 由独立工具（.NET `SHA1`）预先算出并硬编码：

| 样本 info 原始字节 | 期望 SHA-1 |
|---|---|
| `d4:name8:test.bin6:lengthi100ee` | `39aaa931c7702f7e1f826337a1eda907785e67a6` |
| `d6:lengthi100e4:name8:test.bine`（info 内键序反转） | `869842b5c080b59478479d4589b94257e65cc492` |
| `d4:name10:电影.mp46:lengthi42ee` | `a7b35527c6705a13c1eefc314f44e00e9b0afe5c` |
| `d4:name5:plain10:name.utf-86:测试e` | `98ca6dd86131e4ea95e23a808a73f463cc5a17bb` |
| `d4:name12:my movie.mp46:lengthi42ee` | `fd09fe1150f920458e663cc14ffe666b5a2d9734` |

覆盖用例：

1. `extractsMultilineUrls`：多行 http/https/ftp/magnet/m3u8 链接；
2. `extractsLinksMixedInProseAndTrimsTrailingPunctuation`：中文正文混排、全角标点、括号包裹、`)。` 尾部裁剪、magnet 混排；
3. `deduplicatesAndRejectsNonLinks`：去重保序、空/null、无链接、`http://`/`https://?`/`ftp://`/`magnet:?`/`magnet:?dn=x` 丢弃、`abchttp://` 不截断；
4. `torrentInfoHashMatchesKnownSha1`：最小种子样本 → `magnet:?xt=urn:btih:39aaa931…67a6&dn=test.bin`；
5. `outerDictionaryKeyOrderDoesNotChangeInfoSliceOrHash`：announce 在 info 前/后、额外嵌套字典+列表+整数 → **同一 info 原始切片、同一 hash、同一 magnet**；
6. `infoDictionaryKeyOrderChangesHashAsSpecRequires`：info 字典内部键序变化 → hash 按原始字节变化（`869842b5…c492`），验证未重编码；
7. `utf8DisplayNameIsUrlEncodedAndNameUtf8Wins`：中文名 URL 编码、`name.utf-8` 优先、空格 → `%20`；
8. `malformedTorrentsReturnNullWithoutThrowing`：空/非字典/缺 info/info 非字典/重复 info/长度越界/截断/缺结尾/深层嵌套/超 10MB → 全部 `null` 且不抛异常；
9. `limitedStreamReadEnforcesMaxBytes`：读满上限成功、超 1 字节返回 `null`、0 字节边界。

注：首轮曾因测试样本自带的两处笔误（`3:list` 应为 `4:list`、测试期望把 `magnet:?dn=x` 当非链接）与 URL 正则把中文正文吞进链接而失败 4 项；修正样本/收紧正则为 ASCII URL 字符集后全绿。

## 5. 构建与验证证据

环境：Windows x64、`JAVA_HOME=C:\Program Files\Java\jdk-21.0.9+10`、`ANDROID_HOME=B:\dev\android-sdk`、`GRADLE_USER_HOME=B:\dev\.gradle`。构建前实测 XDownload 相关 java/gradle/kotlin 进程 = 0（`PRE_BUILD_XDOWNLOAD_PROCS=0`）。

### 5.1 Gradle 命令

工作目录 `XDownload/mobile/android`：

```powershell
.\gradlew.bat :app:assembleDebug :app:testDebugUnitTest --console=plain
```

- 首轮（含测试失败）：exit **1**，`BUILD FAILED in 10s`，25 tests completed, 4 failed（原因见 §4 注；`assembleDebug` 本身已通过）。
- 修正后：exit **0**，`BUILD SUCCESSFUL in 7s`，`46 actionable tasks: 8 executed, 38 up-to-date`；25 项单测 `failures=0 errors=0 skipped=0`。
- 打包处理：首次产出 `app-debug.apk` 为 69,140,758 bytes（zipflinger 增量打包含约 0.3MB 对齐/空洞余量）；仅删除本次生成的 `app/build/outputs/apk/debug/app-debug.apk`（路径已校验，非冻结件）后重跑同一命令 → exit **0**，`BUILD SUCCESSFUL in 3s`，产物 68,823,478 bytes。
- 最终重建（源码补丁后，日志 `%TEMP%\w10-share-gradle-final.log`）：先删除上次 `app-debug.apk`，同一命令 exit **0**，`BUILD SUCCESSFUL in 8s`，`46 actionable tasks: 8 executed, 38 up-to-date`。

### 5.2 单测结果（`app/build/test-results/testDebugUnitTest/*.xml`，最终重建后）

| 测试类 | tests | failures | errors | skipped |
|---|---:|---:|---:|---:|
| `cn.xdownload.mobile.engine.MediaStorePathsTest` | 4 | 0 | 0 | 0 |
| `cn.xdownload.mobile.feature.settings.SettingsFormatTest` | 4 | 0 | 0 | 0 |
| `cn.xdownload.mobile.feature.tasks.TaskErrorTextTest` | 2 | 0 | 0 | 0 |
| `cn.xdownload.mobile.feature.tasks.TasksReducerTest` | 6 | 0 | 0 | 0 |
| `cn.xdownload.mobile.share.SharePayloadParserTest`（本轮新增） | 9 | 0 | 0 | 0 |
| **合计** | **25** | **0** | **0** | **0** |

### 5.3 新候选 APK（未覆盖冻结件）

| 路径 | 大小 (bytes) | SHA-256 |
|---|---:|---|
| `mobile/android/app/build/outputs/apk/debug/app-debug.apk` | 68,823,506 | `2414B6A9C9DC01D378C6E2F507E6E5E8E0FE40270DE84C9694A7F4A0641E1BAD` |
| `mobile/android/build/apk/XDownload-Mobile-P1-W10-share-debug.apk`（新建，与 app-debug 同字节复制） | 68,823,506 | `2414B6A9C9DC01D378C6E2F507E6E5E8E0FE40270DE84C9694A7F4A0641E1BAD` |
| `mobile/android/build/share/SHA256SUMS.txt`（新建，仅登记本次两份 APK） | — | 见文件内两行（两行 SHA 同上） |

- APK 结构：120 个条目，压缩条目总长 68,799,485 bytes，与文件大小差约 24KB（zip 头/中央目录），无大段空洞。
- `aapt2 dump xmltree --file AndroidManifest.xml`：`MainActivity` `launchMode=2`（singleTask）、`exported=true`、`MAIN/LAUNCHER`、`ACTION_SEND` + `DEFAULT` + 四个 `mimeType`（`text/plain`、`application/x-bittorrent`、`application/x-mpegurl`、`audio/x-mpegurl`）均存在（`application/x-mpegurl`、`audio/x-mpegurl` 为小写，Android MIME 匹配大小写不敏感）。
- `aapt2 dump badging`：`package name='cn.xdownload.mobile.dev' versionCode='2000000' versionName='2.0.0-dev'`、`minSdkVersion 29`、`targetSdkVersion 35`。
- APK 内原生库（与 `app/src/main/jniLibs/` 本地文件逐字节一致，本轮未重建原生库）：`libxdengine.so` 28,742,120 bytes `DA251309…2811D`、`libxdhost.so` 254,848 bytes `4B5A38FA6759474DAB26F0F89904D59B21B72AED460E542E1DE09A81025F1D2A`。

### 5.4 冻结件未变复核（收尾实测）

| 文件 | 大小 | SHA-256 | mtime |
|---|---:|---|---|
| `build/apk/XDownload-Mobile-P1-W10-debug.apk` | 68,547,707 | `F21CF5C35967FC3A6CA96218CBE9E06BE9B61EEBF6D47936757D853CD59C3B29` | 2026-12-20 09:43:02 |
| `build/apk/XDownload-Mobile-P1-W10-hostops-fixed-debug.apk` | 68,617,323 | `8B7AB2572A744806C34055F96A4E5AC197A356F4B471E9D63D5ED940B5A79734` | 2026-12-20 11:08:47 |
| `build/apk/XDownload-Mobile-P1-W10-hostops-harness-debug.apk` | 68,613,095 | `82B13D92BA1564DCA1C4B2B4DC4D55A2917BD7029919DBBB9BF58ABF6B1BD165` | 2026-12-20 10:57:39 |
| `build/apk/XDownload-Mobile-P1-W10-hostops-debug.apk` | 68,611,291 | `12D9471898F2EC23E0A713BF13BD0AF48E5F5FBE1538E3BA39BFC5F9AE9DC15B` | 2026-12-20 10:52:49 |
| `build/apk/XDownload-Mobile-P1-W09-settings-debug.apk` | 69,138,819 | `3BEA3ED527827D057CDE0BA66A43CA44B53C1F3F816068B14CE2023C9C7008D8` | 2026-12-20 11:39:53 |
| `build/SHA256SUMS.txt` | 751 | `9BCA85F11755BE33221AD52FF8964B33409FC81CD60805B4614E4CAA33CACB7E` | 2026-12-20 11:09:00 |
| `build/symbols.txt` | 76,141 | `A11D07AF7BF3576E59B09B6CABE110C7CBFFDB36B2C8A14EF32BAA142F42601D` | 2026-12-20 09:33:50 |
| `scripts/cha-chain-test.ps1` | 72,003 | `687ABD8DD7475B9A8ECCCCC5BB1A23B24F1B849CCA3767C1B814B07367301C6A` | 2026-12-20 10:36:08 |
| `app/src/main/java/cn/xdownload/mobile/P1ChainHarness.kt` | 17,897 | `746EA0B30A8F3E33A8DE7A7D3F64DFE8E4C0746CC93C08CD44372AB10B3EDD02` | 2026-12-20 10:55:27 |

- 上述文件与开工时实测基线（11:58 左右）逐一一致；本会话全程未打开写句柄。
- **并发变更说明**：`scripts/cha-hostops-test.ps1` 在开工实测为 147,428 bytes / SHA `6A8E89E2B64EB4D508D7D74D67CB4BF5E0ABC4AD6373234809300E7A603724FD` / mtime 11:54:15，收尾实测变为 156,015 bytes / SHA `446A9B9C1921B6B14DED4F8BDB4F04C28177144B53CF41CA22DE83D21F922810` / mtime 12:03:26。该文件在本会话中只被读取哈希，未被任何命令写入；变更来自并发会话（时间落在本会话 Gradle 构建期间），记录在此供 LEAD 核对。

## 6. 排除项与取舍依据

- 排除“直接投裸路径/裸种子给引擎”：引擎 BT 分支只认 `magnet:`（AGENTS 旧经验），因此必须在本机取 info 原始字节算 SHA-1。
- 排除“重编码 info 字典后算 hash”：重编码会改变字节并使 hash 与真实种子不一致，BT 网络按原始 info 字节的 SHA-1 识别种子；本实现只取原始切片（单测第 5、6 项验证）。
- 排除“在同一 intent-filter 中匹配 `*/*`”：过宽会接收图片/联系人等无关分享；本轮精确声明 4 种 MIME，`text/plain` 已覆盖 m3u8 文本分享。
- 排除“空结果也打开空白弹层”：无预填内容的弹层会让用户误以为分享内容已填入；改为 snackbar 提示且不弹层。
- 排除“分享自动提交任务”：需求明确需用户确认后照常走 add；本实现只预填。
- 排除“修改 `P1ChainHarness.kt`”：冻结件；在 `onNewIntent` 复用其 `maybeStart`（自带 extra 判空 + `AtomicBoolean` once 守卫）。

## 7. 未完成项 / UNVERIFIED

| 项 | 现状 | 后续 / 验证方式 |
|---|---|---|
| 真机分享接收（UNVERIFIED） | 冷启 (`onCreate`) 与运行中 (`onNewIntent`, singleTask) 两条路径仅编译与静态核对，未在设备上实测 | CH-A 窗口：浏览器/聊天应用分享 `text/plain` 链接 → 预填弹层；在设置二级页/详情页时分享 → 先回任务页再弹层；文件管理器分享 `.torrent` → 预填 `magnet:?xt=urn:btih:…&dn=…`；确认未自动提交、手动「添加任务」后进入列表 |
| `.torrent` 真机流读取（UNVERIFIED） | `ContentResolver` 读取、`OpenableColumns.DISPLAY_NAME` 查询、`getType` 仅代码路径覆盖；不同文件管理器提供的 MIME/URI（`content://`、`file://` 经 FileProvider）未实测 | CH-A 窗口从系统文件管理器/浏览器下载项分享 `.torrent`，检查 logcat 与弹层文本 |
| 10MB 上限与坏种子（UNVERIFIED） | `readStreamLimited` 与 `TorrentMagnet` 畸形输入有 JVM 单测；真机 >10MB 流提示 `share_torrent_too_large` 未实测 | 构造 >10MB 假种子分享，确认弹 snackbar、不崩溃 |
| 多 URL 合并与重复分享（UNVERIFIED） | 行为由代码与 JVM 提取单测支撑；运行中连续两次分享的替换效果未上机 | 连续分享两次不同链接，确认弹层内容为后一次且无叠加 |
| 其他 MIME（未实现） | 仅覆盖 `text/plain`、`application/x-bittorrent`、`application/x-mpegurl`、`audio/x-mpegurl`；`application/octet-stream` 且拿不到 `.torrent` 文件名的流（会被读取并按 bencode 判定，判定通过仍可解析）、`EXTRA_STREAM` 为 `ArrayList<Uri>` 多文件、`ACTION_SEND_MULTIPLE`、`ACTION_VIEW` 深链均未接入 | 按需求增量扩展 |
| 剪贴板提示（未实现） | 主方案 §7.5 的「新建弹层内检测到链接点此填入」提示条未实现 | 后续增量补剪贴板提示（用户点击才读取） |
| 静态 `magnet` 分享的 `EXTRA_TEXT` 为 `Spanned`（已按 `CharSequence.toString()` 处理，未实测） | 代码处理所有 `CharSequence`；富文本样式被忽略 | 真机分享带样式文本验证 |
| 进程被回收后分享恢复 | `pendingShare` 在 Activity 内存；解析中重建 Activity 会丢弃尚未投递的解析结果 | 后续可迁移到 ViewModel/SavedState；当前窗口期风险低 |

## 8. 自检

- 禁用词自检：对 §1 全部 10 个改动/新增源码与资源文件及本文档按任务给定 14 词表逐词检索（范围：上述文件；维度：字面量），结果 0 命中。
- 未触碰路径：`internal/`、`cmd/`、`mobile/contracts/`、`mobile/spike/`、`releases/`、冻结 APK、`build/SHA256SUMS.txt`、`scripts/cha-chain-test.ps1`、`P1ChainHarness.kt` 均保持原样；未执行 git commit/push；未运行 adb/hdc/模拟器。
- 构建日志（已复制留档到 `mobile/android/build/share/`）：`w10-share-gradle.log`（首轮失败）、`w10-share-gradle2.log`（修正后通过）、`w10-share-gradle-repackage.log`、`w10-share-gradle-final.log`（最终）。
