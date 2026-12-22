# W-10 SAF 增量（Android HostOps SAF 目录树 + debug 目录选择器探针）

- 日期：2026-12-20
- 范围：仅 `mobile/android/` 源码、构建产物与本文档；`internal/`、`cmd/`、`mobile/contracts/`、`releases/` 零改动；未开真机/模拟器，未执行任何 adb/hdc 设备命令。
- 结论：`saf:` targetRef 已接入 `AndroidHostOps` 的 `openWrite/closeFile/deleteEntry`（`DocumentsContract` 目录树遍历 + `createDocument` + `openFileDescriptor("rw").detachFd()` + 中止删除 + 幂等删除）；debug 构建新增 `--ez xdPickSaf true` 目录选择探针，持久读写授权并落盘 `filesDir/saf-tree.txt`；JVM 单测新增 7 条、全套 32 条通过；Gradle `:app:assembleDebug :app:testDebugUnitTest` 最终退出码 0；新候选 APK 另存 `build/apk/XDownload-Mobile-P1-W10-saf-debug.apk`（68,863,166 bytes，SHA-256 `DDDF70A5…C611`）。真机 SAF 行为为 UNVERIFIED（见 §7）。

## 1. 文件清单（行数）

| 文件 | 行数 | 变更 |
|---|---:|---|
| `mobile/android/app/src/main/java/cn/xdownload/mobile/engine/SafTarget.kt` | 195 | **新增**（纯 Kotlin，无 Android 依赖）：`HostErr` 错误码、`HostTargetRouting.classify` 分派、`SafTarget.parse`、`SafUris.percentEncode/percentDecode/treeUri/documentUri`、`SafPaths.parts` 路径安全 |
| `mobile/android/app/src/main/java/cn/xdownload/mobile/engine/AndroidHostOps.kt` | 753 | **修改**（原 383）：`openWrite/closeFile/deleteEntry` 按 `HostTargetRouting` 分派；MediaStore 分支原逻辑保持；新增 SAF 分支（`SafSession`/`findChild`/`findDocumentUnderTree`/`documentExists`/`rollbackCreatedFile`）；`Entry` 增加 `safTreeUri/safCreated` 默认字段（L1 唯一 seq 映射沿用）；错误码改引用 `HostErr` 常量 |
| `mobile/android/app/src/main/java/cn/xdownload/mobile/MainActivity.kt` | 477 | **修改**（原 395）：debug 守卫的 `OpenDocumentTree()` 启动器、`maybePickSafTree`、`handleSafPickResult`、`writeSafTreeResult`、`sanitizeSafLine` 与 companion 常量 |
| `mobile/android/app/src/test/java/cn/xdownload/mobile/engine/SafTargetTest.kt` | 151 | **新增**：7 条 JVM 单测（SAF targetRef 解析、编码、路径安全、URI 构造、分派与 MediaStore 回归） |
| `mobile/android/app/src/main/java/cn/xdownload/mobile/P1ChainHarness.kt` | 353 | 未改动（只读核对：`EXTRA_TARGET="xdP1Target"`、`TaskAddOptions(targetRef=...)` 原样透传） |
| `mobile/android/app/src/main/java/cn/xdownload/mobile/engine/EngineService.kt` | 445 | 未改动（host ops 已在 `nativeCreate` 后、`subscribe/start` 前注册） |
| `mobile/android/app/src/main/java/cn/xdownload/mobile/data/EngineTaskRepository.kt` | 209 | 未改动（`addTasks` 原样传 `options` 给 `EngineJson.buildTaskAddParams`，无 targetRef 校验） |
| `mobile/android/app/src/main/AndroidManifest.xml` | 47 | 未改动（SAF 走 URI 授权，无需新增存储权限） |
| `mobile/android/app/build.gradle.kts` | 93 | 未改动 |
| `mobile/android/build/apk/XDownload-Mobile-P1-W10-saf-debug.apk` | — | **新增候选 APK**（68,863,166 bytes，SHA-256 `DDDF70A51E3A935465C9820DB3C18B2BA21653AB98BA8C43479A55B16B4DC611`） |
| `mobile/android/build/saf/SHA256SUMS.txt` | 1 行 / 130 bytes | **新增**：候选 APK 一行；SHA-256 `89AF9402D354E128AD1947261EA8EB77FE60317CD227810F7BA1F66B451FAECF` |
| `mobile/android/build/w10-saf-gradle-round1.log` | — | 首轮构建日志（含 zipflinger 空洞 APK） |
| `mobile/android/build/w10-saf-gradle-repackage.log` | — | 首次删包重打包日志 |
| `mobile/android/build/w10-saf-gradle-final.log` | — | 最终源码调整后删包重构建日志（先删 `app-debug.apk` 再打包） |
| `mobile/docs/p1/w10-saf-increment.md` | 本文件 | **新增** |

## 2. targetRef 分派与 SAF 语义

### 2.1 targetRef 解析（`SafTarget.kt`）

- 语法：`saf:content://<authority>/tree/<percent-encoded tree document id>`，例：`saf:content://com.android.externalstorage.documents/tree/primary%3ADownload%2FXDownload`。
- 校验：必须带 `saf:` 前缀；内容段必须是 `content://`；authority 匹配 `[A-Za-z0-9._-]+`；路径必须是 `/tree/<单个段>`（`/document/...` 后缀、尾斜杠、query、fragment、空白/控制字符均判非法）；tree 段做严格百分号解码（`%` 后需两位 hex，字节须为合法 UTF-8），解码结果须非空、无控制字符。
- 输出 `SafTarget(treeUri, authority, treeDocumentId)`，其中 `treeUri` 规范化为 `content://<authority>/tree/<percentEncode(treeDocumentId)>`。非法 `saf:` 返回 `HostErr.INVALID`（-4）。
- 生产路径另用 `DocumentsContract.getTreeDocumentId(Uri.parse(treeUri))` 取 root documentId（`SafSession`），解析异常由外层 `IllegalArgumentException` 分支映射 -4。

### 2.2 分派表（`HostTargetRouting.classify`，纯函数）

| targetRef | classify | openWrite | closeFile | deleteEntry |
|---|---|---|---|---|
| `mediastore:downloads` | `MEDIASTORE_DOWNLOADS` | 原 MediaStore 分支（行为不变） | 原分支 | 原分支 |
| `saf:` 前缀（含空/非法） | `SAF_TREE` | `openWriteSaf`：解析失败 -4 | `closeFileSaf` | `deleteEntrySaf`：解析失败 -4 |
| `private` | `PRIVATE` | -3（与之前一致） | -3（与之前一致） | `deletePrivate` |
| 其它 | `UNSUPPORTED` | -3 | -3 | -3 |

`resolveSecret` 维持现状：`InMemorySecretStore.get(ref, key)`，未改。

### 2.3 路径安全（`SafPaths.parts`）

`relPath` 以 `'/'` 分段（Go 侧 `hostRelPath(relDir, name)` 产出 `name` 或 `relDir/name`）。判非法：空串、绝对路径（前导 `/`）、尾随 `/`、空段（`//`）、`.`、`..`、反斜杠、FAT 非法字符 `: * ? " < > |`、ASCII 控制字符（含 NUL）、单段 >255 字符、总长 >4096。非法返回 -4。目录/文件名以纯函数结果传给 `createDocument` 的 `displayName`。

### 2.4 openWrite（SAF）

1. `SafTarget.parse` + `SafPaths.parts` 校验（失败 -4）。
2. `SafSession`：`treeUri = Uri.parse(target.treeUri)`，`rootDocumentId = DocumentsContract.getTreeDocumentId(treeUri)`。
3. 目录段逐级：`findChild` 用 `DocumentsContract.buildChildDocumentsUriUsingTree(treeUri, parentDocId)` 查询投影 `COLUMN_DOCUMENT_ID/COLUMN_DISPLAY_NAME/COLUMN_MIME_TYPE`，按 `displayName` 精确匹配；命中须 `MIME_TYPE_DIR`（同名文件 → -4）并复用；未命中 `DocumentsContract.createDocument(resolver, parentUri, Document.MIME_TYPE_DIR, dirName)`，返回 null → -1。
4. 末段文件：同名子项未命中 → `createDocument(parentUri, mimeTypeFor(name), displayName)`；命中且非目录 → 复用该文档 URI（避免 provider 自动改名导致 `deleteEntry` 按 relPath 回查失配）；命中且为目录 → -4。
5. `resolver.openFileDescriptor(docUri, "rw")` → `detachFd()` 返回 fd；PFD 为 null/`detachFd` 异常 → 回滚本次创建的文档（`deleteDocument`，仅 `createdFile=true` 时）并返回负码。
6. 记录 `Entry(targetRef, relPath, fd, uri, displayName, relativePath=dirs, seq, key, safTreeUri=target.treeUri, safCreated=createdFile)` 到 `entries["entry:<seq>"]`（沿用 L1 单调 seq 唯一键）。
7. 已创建的上级目录在后续失败时不回滚（保留空目录；已知取舍，见 §7）。

### 2.5 closeFile（SAF）

- 用 `findEntryForClose(targetRef, relPath, fd)` 取最早 seq 的匹配 entry（与 MediaStore 相同）。
- entry 缺失：`commit=false` 返回 0（H2 幂等）；`commit=true` 返回 -1。
- `commit=true`：SAF 无 `IS_PENDING`；锁定 `entry.fd` 已由 Go 侧关闭（`publishHostTask` 先 `f.Close()` 再调 `close_file`），仅移除内存 entry、记 `closeFile saf committed` 日志、返回 0（不做额外查询）。
- `commit=false`：对 `entry.uri` 调 `DocumentsContract.deleteDocument`；`FileNotFoundException`、`SecurityException`、`IllegalArgumentException` 及其它异常全部记日志，移除 entry，返回 0（abort 幂等；Go 侧 `commit=0` 失败只映射 `E_INTERNAL`）。

### 2.6 deleteEntry（SAF）

1. 解析 targetRef / relPath（失败 -4）。
2. 先匹配内存 `entries`（`targetRef+relPath`，按 seq 升序）：逐条 `deleteDocument`；返回 false 时用 `documentExists(uri)` 复查（仍存在则保留 entry 并记失败，-1）；`FileNotFoundException` 视为已删；`SecurityException` → -2；`IllegalArgumentException` → -4。
3. 内存无匹配则遍历树：从 root documentId 起逐目录段 `findChild`（须目录），末段按 displayName 查文件；任一目录段/末段缺失 → 记 `deleteEntry saf no match (idempotent success)` 返回 0（H2）；末段为目录 → -4；命中则 `deleteDocument`，返回 true → 0；返回 false 时复查存在性，已消失 → 0，仍在 → -1。
4. `SecurityException` → -2，`IllegalArgumentException` → -4，`UnsupportedOperationException` → -3，`FileNotFoundException` → 0，其它 → -1。

### 2.7 错误码映射（Kotlin → JNI `xdhost_jni.cpp` → Go）

| 场景 | Kotlin 返回 | JNI 文本（`HostOpenWrite`） | 契约码 |
|---|---:|---|---|
| `openWrite` SecurityException | -2 | `E_STORAGE_PERMISSION: openWrite denied by MediaStore` | `E_STORAGE_PERMISSION` |
| `openWrite` UnsupportedOperationException | -3 | `E_UNSUPPORTED: openWrite targetRef not supported` | `E_UNSUPPORTED` |
| `openWrite` IllegalArgumentException / 非法 saf targetRef / 非法 relPath | -4 | `E_INVALID: openWrite invalid relPath` | `E_INVALID` |
| `openWrite` FileNotFoundException / 其它 Throwable / provider 返回 null | -1 | `openWrite failed (MediaStore insert/open failed)`（无前缀） | `E_INTERNAL` |

- JNI 文本里保留的 “MediaStore” 措辞是第 3 增量既有文案，Go `NewHostError` 只按冒号前 `E_XXX` 前缀选码，映射结果正确；本轮未动 `xdhost_jni.cpp`（native 零重建）。
- `close_file`：JNI 原样返回 Kotlin int；Go 侧 `commit=true` 非 0 → `E_STORAGE_COMMIT` + `engine.warning W_HOST_WRITE`，`commit=0` 非 0 → `E_INTERNAL`。
- `delete_entry`：JNI 原样返回 Kotlin int；Go 侧非 0 → `E_INTERNAL` 且该项 `ok:false`。
- `resolveSecret`：源码未改动（JNI 返回码 0/1/2/3/4 语义沿用）。

## 3. debug 目录选择器探针（MainActivity）

- 入口：`BuildConfig.DEBUG` 守卫；`onCreate`（`savedInstanceState==null`）与 `onNewIntent` 均调用 `maybePickSafTree(intent)`，仅当 `intent.getBooleanExtra("xdPickSaf", false) == true` 时执行；release 构建该分支为常量假，未新增 release 入口或 manifest 组件。
- 选择器：`registerForActivityResult(ActivityResultContracts.OpenDocumentTree())`，`launch(null)`（系统根目录起步，操作员导航到 `Download/XDownload`）；启动异常写 `result=fail`。
- 回调 `handleSafPickResult(uri)`：
  - `uri == null` → 写 `result=cancel`；
  - 否则 `contentResolver.takePersistableUriPermission(uri, READ|WRITE)`（flags 3），再查 `persistedUriPermissions` 中同 URI 项的 `isReadPermission/isWritePermission` 汇总 `persisted_flags`；
  - `ok = error.isEmpty() && persistedFlags == 3`；写文件、`Log.i("XdMainActivity", "xdPickSaf result …")`、Toast（成功 `SAF tree saved` / 失败 `SAF pick failed: <error>`）。
- 落盘 `filesDir/saf-tree.txt`（UTF-8，覆盖写，每行 `key=value`）：
  ```text
  result=ok|fail|cancel
  uri=content://com.android.externalstorage.documents/tree/primary%3ADownload%2FXDownload
  requested_flags=3
  persisted_flags=3
  error=<异常类: 消息，仅失败时>   # 空格/换行替换为 '_'
  time=<epochMs>
  ```
- 读取：W2 用 `adb shell run-as cn.xdownload.mobile.dev cat files/saf-tree.txt` 取 `uri=` 行；`targetRef = "saf:" + uri`。

## 4. Harness / 仓库 / Go 侧核对（只读）

- `P1ChainHarness.maybeStart`：`xdP1Url` 为空直接返回；`xdP1Target` `trim()` 后空串按缺省（`options=null`）；否则 `TaskAddOptions(targetRef = targetRef)`。`trigger`/`snapshot` 日志 `target=` 记录原串。
- `EngineTaskRepository.addTasks` → `EngineJson.buildTaskAddParams`：`options.targetRef?.let { opt.put("targetRef", it) }` 原样写入；Kotlin 侧无白名单/格式校验。
- Go `internal/enginefacade/tasks.go`：`targetRef := strings.TrimSpace(opts.TargetRef)`（`saf:content://…` 原样保留）；空则取 `settings.DefaultTargetRef`，再空回落 `private`；非 `private` 且 `hostOps != nil` 直接 `e.hostOps.OpenWrite(targetRef, hostRelPath(relDir, name), 0)`，无白名单。`relPath = relDir + "/" + name`，`name` 取 `options.fileName`，缺省由 URL 推导（`deriveFileName`）。
- `EngineService.onCreate`：`AndroidHostOps` 在 `nativeCreate` 后、`nativeSubscribe`/`engine.start` 前经 `nativeSetHostOps` 注册，故 `task.add` 时 `hostOps` 已就绪。
- `settings.defaultTargetRef` 仍只接受 `private`（Go `settings.go` 既有规则），本轮未改；本任务走任务级 `options.targetRef`，不经过该设置校验。
- SAF 持久 URI 授权按应用 UID 保存，`:engine` 进程与该应用共享 UID/`ContentResolver` 授权存储；真机跨进程可用性列入 UNVERIFIED。
- 结论：`P1ChainHarness.kt`、`EngineTaskRepository.kt`、`EngineJson.kt`、`EngineService.kt`、`AndroidManifest.xml`、Go 侧全部零改动。

## 5. 测试与构建证据

环境：Windows x64、`JAVA_HOME=C:\Program Files\Java\jdk-21.0.9+10`、`ANDROID_HOME=B:\dev\android-sdk`、`GRADLE_USER_HOME=B:\dev\.gradle`；工作目录 `XDownload/mobile/android`。构建前进程扫描 `PRE_BUILD_XDOWNLOAD_PROCS=0`。

### 5.1 JVM 单测（`app/build/test-results/testDebugUnitTest/*.xml`，均 skipped=0 failures=0 errors=0）

| 测试类 | tests | 新增覆盖 |
|---|---:|---|
| `cn.xdownload.mobile.engine.SafTargetTest` | 7 | `validSafTargetParsesTreeUri`、`invalidSafTargetsMapToInvalidCode`（空/缺 tree/非 content/坏 authority/非法编码 `%ZZ`/`%2`/`%FF`/query/fragment/尾随空格/无前缀）、`documentUriConstructionMatchesDocumentsContractLayout`（tree/document URI 编码、UTF-8/空格、严格解码）、`safeRelPathsAreAccepted`、`unsafeRelPathsAreRejected`（`..`、`.`、空段、绝对、反斜杠、FAT 非法字符、控制字符、超长）、`targetRefDispatchKeepsMediaStoreAndAddsSaf`、`mediaStorePathBehaviourUnchanged` |
| `cn.xdownload.mobile.engine.MediaStorePathsTest` | 4 | 回归 |
| `cn.xdownload.mobile.feature.settings.SettingsFormatTest` | 4 | 回归 |
| `cn.xdownload.mobile.feature.tasks.TaskErrorTextTest` | 2 | 回归 |
| `cn.xdownload.mobile.feature.tasks.TasksReducerTest` | 6 | 回归 |
| `cn.xdownload.mobile.share.SharePayloadParserTest` | 9 | 回归 |
| 合计 | 32 | — |

### 5.2 构建命令与退出码

命令（工作目录 `XDownload/mobile/android`）：

```powershell
.\gradlew.bat :app:assembleDebug :app:testDebugUnitTest --console=plain
```

| 轮次 | 日志 | 退出码 | 关键输出 |
|---|---|---:|---|
| 第 1 轮（首版源码） | `build/w10-saf-gradle.log`（同 `w10-saf-gradle-round1.log`） | 0 | `BUILD SUCCESSFUL in 21s`，`46 actionable tasks: 8 executed, 38 up-to-date`；`compileDebugKotlin`/`compileDebugUnitTestKotlin`/`testDebugUnitTest`/`packageDebug` 均执行；APK 69,183,842 bytes，zip `TOTAL_GAP=321297`、`BIG_GAP=321262`（`classes4.dex` 前空洞） |
| 第 2 轮（删除本次 `app-debug.apk` 后重打包） | `build/w10-saf-gradle-repackage.log` | 0 | `BUILD SUCCESSFUL in 4s`，`46 actionable tasks: 1 executed, 45 up-to-date`；APK 68,862,582 bytes，`TOTAL_GAP=39`、`BIG_GAP=0` |
| 第 3 轮（`deleteEntrySaf` 内存分支补 `documentExists` 复查后，先删本次 `app-debug.apk` 再构建） | `build/w10-saf-gradle-final.log` | 0 | `BUILD SUCCESSFUL in 8s`，`46 actionable tasks: 8 executed, 38 up-to-date`；`compileDebugKotlin`、`compileDebugUnitTestKotlin`、`testDebugUnitTest`、`packageDebug` 均实际执行；APK 68,863,166 bytes，zip 120 个条目、`TOTAL_GAP=39`、`BIG_GAP=0` |

- 第 1 轮带空洞 APK 已作废：只删除本次生成的 `app/build/outputs/apk/debug/app-debug.apk`（路径已校验）后重打包，未触碰任何既有 APK。
- 最终候选：`app/build/outputs/apk/debug/app-debug.apk` 与 `build/apk/XDownload-Mobile-P1-W10-saf-debug.apk` 同尺寸同哈希：**68,863,166 bytes / SHA-256 `DDDF70A51E3A935465C9820DB3C18B2BA21653AB98BA8C43479A55B16B4DC611`**。
- 新清单 `build/saf/SHA256SUMS.txt`（130 bytes，SHA-256 `89AF9402D354E128AD1947261EA8EB77FE60317CD227810F7BA1F66B451FAECF`）：
  ```text
  DDDF70A51E3A935465C9820DB3C18B2BA21653AB98BA8C43479A55B16B4DC611  build/apk/XDownload-Mobile-P1-W10-saf-debug.apk  size=68863166
  ```

### 5.3 APK 静态核对（aapt2 `B:\dev\android-sdk\build-tools\36.0.0\aapt2.exe`）

- `aapt2 dump badging`：`package: name='cn.xdownload.mobile.dev' versionCode='2000000' versionName='2.0.0-dev'`；`minSdkVersion:'29'`、`targetSdkVersion:'35'`。
- 权限（与上一候选一致，未新增）：`INTERNET`、`ACCESS_NETWORK_STATE`、`WAKE_LOCK`、`POST_NOTIFICATIONS`、`FOREGROUND_SERVICE`、`FOREGROUND_SERVICE_DATA_SYNC`，以及 AGP 自动生成的 `cn.xdownload.mobile.dev.DYNAMIC_RECEIVER_NOT_EXPORTED_PERMISSION`。
- dex 标记扫描（逐 dex 读字节）：`xdPickSaf`、`saf-tree.txt`、`saf:`、`missing_saf_prefix`、`takePersistableUriPermission`、`xdP1Target` 均在 `classes3.dex`；`OpenDocumentTree` 在 `classes.dex`/`classes3.dex`。`saf:content://` 连续串未出现属正常：Kotlin 拆成 `"saf:"` 与 `"content://"` 两个常量。
- 原生 `.so` 未重建（`xdhost_jni.cpp`、Go 侧零改动），APK 由既有 `jniLibs` 合并。

## 6. 冻结件未变确认（任务期间实测）

| 文件 | 大小 (bytes) | SHA-256 | mtime | 结论 |
|---|---:|---|---|---|
| `build/apk/XDownload-Mobile-P1-W10-debug.apk` | 68,547,707 | `F21CF5C35967FC3A6CA96218CBE9E06BE9B61EEBF6D47936757D853CD59C3B29` | 2026-12-20 09:43:02 | 未变（与 increment3/4 给定值一致） |
| `build/apk/XDownload-Mobile-P1-W10-hostops-debug.apk` | 68,611,291 | `12D9471898F2EC23E0A713BF13BD0AF48E5F5FBE1538E3BA39BFC5F9AE9DC15B` | 2026-12-20 10:52:49 | 未变 |
| `build/apk/XDownload-Mobile-P1-W10-hostops-fixed-debug.apk` | 68,617,323 | `8B7AB2572A744806C34055F96A4E5AC197A356F4B471E9D63D5ED940B5A79734` | 2026-12-20 11:08:47 | 未变 |
| `build/apk/XDownload-Mobile-P1-W10-hostops-harness-debug.apk` | 68,613,095 | `82B13D92BA1564DCA1C4B2B4DC4D55A2917BD7029919DBBB9BF58ABF6B1BD165` | 2026-12-20 10:57:39 | 未变 |
| `build/apk/XDownload-Mobile-P1-W10-share-debug.apk` | 68,823,506 | `2414B6A9C9DC01D378C6E2F507E6E5E8E0FE40270DE84C9694A7F4A0641E1BAD` | 2026-12-20 12:04:40 | 未变 |
| `build/apk/XDownload-Mobile-P1-W09-settings-debug.apk` | 69,138,819 | `3BEA3ED527827D057CDE0BA66A43CA44B53C1F3F816068B14CE2023C9C7008D8` | 2026-12-20 11:39:53 | 未变 |
| `build/SHA256SUMS.txt` | 751 | `9BCA85F11755BE33221AD52FF8964B33409FC81CD60805B4614E4CAA33CACB7E` | 2026-12-20 11:09:00 | 未变（6 行原样） |
| `scripts/cha-chain-test.ps1` | 72,003 | `687ABD8DD7475B9A8ECCCCC5BB1A23B24F1B849CCA3767C1B814B07367301C6A` | 2026-12-20 10:36:08 | 未变 |
| `scripts/cha-hostops-test.ps1` | 156,015 | `446A9B9C1921B6B14DED4F8BDB4F04C28177144B53CF41CA22DE83D21F922810` | 2026-12-20 12:03:26 | 任务开始前已为此值（与计划文档 `446A9B9C…` 一致），本任务零写入 |
| `scripts/cha-w1-test.ps1` | 225,677 | `6ED3EE5054D1F8E246C6BEC4FF615C34E55645551C894B6AB830C3F72970633B` | 2026-12-20 12:35:54 | **本任务期间被外部进程改动**（本任务全部命令均未以该脚本为写入目标），需 lead 与并发脚本任务核对 |

## 7. W2 SAF 半自动窗口操作草案（未执行）

> 通道获批后才执行；测试专用包 `cn.xdownload.mobile.dev` 窗口收尾必须卸载；正式包 `cn.xdownload.mobile` 零操作。

1. **窗口外预检**：候选 APK SHA-256 与 `build/saf/SHA256SUMS.txt` 一致；`coord_status=active`；`adb devices`/serial/API31/NOH-AN00；`adb reverse --list` 记录现有端口（避免 `--remove-all`）。
2. **安装与权限**：`adb -s <SERIAL> install -r build/apk/XDownload-Mobile-P1-W10-saf-debug.apk`；核对 `pm path cn.xdownload.mobile.dev`；通知权限按既有窗口流程处理。
3. **选树（人工在场）**：
   ```powershell
   adb -s <SERIAL> shell am start -n cn.xdownload.mobile.dev/cn.xdownload.mobile.MainActivity --ez xdPickSaf true
   ```
   操作员在系统选择器中导航到 `Download/XDownload`（或专用测试目录）→「使用此文件夹」→「允许」。截图留证。
4. **取 URI / flags**：
   ```powershell
   adb -s <SERIAL> shell run-as cn.xdownload.mobile.dev cat files/saf-tree.txt
   ```
   期望 `result=ok`、`requested_flags=3`、`persisted_flags=3`、`uri=content://…/tree/…`；`result=fail` 时记录 `error=` 并停在该步取证。
5. **构造 targetRef**：`saf:<uri>`（无空格，PowerShell 参数与 adb shell 双引号包裹）。
6. **主链**：主机 fixture 服务器（已知 `size=`，满足 harness 暂停→续传判据）→ `adb -s <SERIAL> reverse tcp:<PORT> tcp:<PORT>`（仅新增本端口）→
   ```powershell
   adb -s <SERIAL> shell am start -n cn.xdownload.mobile.dev/cn.xdownload.mobile.MainActivity `
     --es xdP1Url "http://127.0.0.1:<PORT>/p1-chain.bin?size=<BYTES>" `
     --es xdP1Target "saf:<uri>"
   ```
   轮询 `run-as cn.xdownload.mobile.dev cat files/p1-chain.log`，判 `PASS` 行；失败记 `FAIL` 的 `reason=`。
7. **落盘校验**：`adb shell ls -l /sdcard/Download/XDownload/` 与 `sha256sum`（若树选在其它目录按实际树路径）；比对主机 fixture SHA-256 与大小；`run-as ls files/downloads` 确认私有目录无同名文件。
8. **可选删除回归**：对已完成任务 `task.action remove {deleteFiles:true}`（经 UI 或现有脚本入口）→ 核对 `/sdcard/Download/XDownload/<name>` 消失、任务列表移除；或直接以引擎调用走 `DeleteEntry(targetRef, relPath)`。
9. **授权保持观察（可选）**：`am force-stop cn.xdownload.mobile.dev` 后重开进程，重跑第 6 步或读 `dumpsys activity uri-permissions`，核对持久授权仍在（跨进程/重启为 UNVERIFIED）。
10. **收尾（按 `XDownload/AGENTS.md`）**：
    ```powershell
    adb -s <SERIAL> shell am force-stop cn.xdownload.mobile.dev
    adb -s <SERIAL> shell input keyevent KEYCODE_HOME
    adb -s <SERIAL> shell pm clear cn.xdownload.mobile.dev
    adb -s <SERIAL> uninstall cn.xdownload.mobile.dev
    adb -s <SERIAL> shell rm -f /sdcard/Download/XDownload/<test-name>
    adb -s <SERIAL> reverse --remove tcp:<PORT>
    ```
    回读 `pm list packages` 确认仅剩 `cn.xdownload.mobile`；证据写入工作区；回执注明「已卸载测试包」。

## 8. 未实现 / UNVERIFIED 与已知取舍

| 项 | 现状 | 后续验证 |
|---|---|---|
| 真机 SAF 树授权与引擎进程访问（UNVERIFIED） | 仅编译+JVM 纯函数单测；EMUI API31 的 `takePersistableUriPermission` 实际 flags、`:engine` 进程经 UID 共享授权能否打开 fd 未取证 | W2：选树→`saf-tree.txt`→主链；失败抓 `SecurityException`/logcat |
| `createDocument`/`listDocuments` 行为（UNVERIFIED） | 目录逐级查找/创建、同名文件复用+Go 侧 `Truncate(0)` 覆盖、provider 自动改名均未真机验证 | W2：主链 + 重复名场景观察最终文件名 |
| `openFileDescriptor("rw").detachFd()` 全链（UNVERIFIED） | Go 发布 worker 的 `Truncate/Copy/Sync/Close` 对 SAF fd 的行为未在设备取证 | W2：落盘大小/SHA 对比 |
| close/abort 语义（UNVERIFIED） | `commit=true` 只清 entry、不做存在性查询；`commit=false` 的 `deleteDocument` 异常一律记日志返回 0（abort 幂等，异常仅日志可查）；权限撤销时 abort 文档残留未覆盖 | W2：失败/abort 后核对测试目录残留与 logcat `closeFile saf abort` |
| deleteEntry 幂等/权限分支（UNVERIFIED） | 内存匹配与树遍历两条路径仅静态/单测走查；provider `deleteDocument=false` 复查分支未真机触发 | W2：删除回归 + 重复 remove |
| rename/原子提交（未实现） | 本轮只做 create/open/write/close/delete；`renameDocument`、临时文件→终名原子切换、`fsync` 由 Go 侧 `f.Sync()` 覆盖；SAF 无 `IS_PENDING`/原子 rename 保证 | 后续增量（W2 计划 R1 的 rename/原子提交子项）或单独探针 |
| 目录创建失败回滚（已知取舍） | 文件创建/打开失败只删除本次创建的文件，已建空目录保留 | 如 W2 要求严格清理再补递归清理 |
| 选树 UI 自动化 | 系统选择器由人工点击；Toast 仅提示；未加设置页按钮 | W2 按 §7 操作 |
| release 构建验证 | debug 入口由 `BuildConfig.DEBUG` 守卫；未构建 release | 发布前静态/构建核对 |
| 错误码实际触发（UNVERIFIED） | `SecurityException→-2`、`IllegalArgumentException→-4`、`UnsupportedOperationException→-3`、其余→-1 未在设备构造 | W2 异常/撤销授权分支按实际记录 |

## 9. 排除项（证伪/取舍依据）

- **排除改 `P1ChainHarness`/`EngineTaskRepository`/`EngineJson`**：只读核对三者均原样透传 `targetRef`（`EXTRA_TARGET`→`TaskAddOptions`→`options.targetRef`），`saf:` 前缀无任何校验拦截。
- **排除改 Go 侧**：`tasks.go` 对任务级 `targetRef` 无白名单；仅 `settings.defaultTargetRef` 限 `private`，本路径不经过它。
- **排除改 `xdhost_jni.cpp`**：既有返回码映射（-2/-3/-4/其它）已覆盖 SAF 分支需求；`-1` 的 `E_INTERNAL` 回落与 `close_file/delete_entry` 原样返回语义足够。
- **排除新增存储权限**：SAF 使用系统选择器授予的 URI 权限，`AndroidManifest.xml` 未新增权限；aapt2 复核权限集与上一候选一致。
- **排除改 `EngineService`**：host ops 在 `engine.start` 前注册；`AndroidHostOps` 构造仅需 `Context` 与 `workDir`，SAF 使用同一 `ContentResolver`。
- **排除自定义 URI 拼接依赖 Android `Uri` 做单测**：URI 构造/解析/编码拆为纯函数 `SafUris`/`SafTarget`/`SafPaths`，JVM 单测直接覆盖并与 `DocumentsContract` 的 `/tree/<id>/document/<id>` 布局对齐。

## 10. 自检

- 改动范围：仅 `mobile/android/`（源码、单测、构建产物）与本文档；`internal/`、`cmd/`、`mobile/contracts/`、`releases/` 未触碰；未执行 git commit/push；未执行 adb/hdc。
- 禁用词自检：对本文档全文按任务给定 14 词表做字面子串检索，0 命中（范围：本文件；维度：字面量）。
