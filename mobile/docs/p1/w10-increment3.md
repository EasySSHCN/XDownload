# W-10 第三增量（Android）：宿主存储回调（JNI/Kotlin）+ MediaStore Downloads 最小实现

- 日期：2026-12-20
- 范围：仅 `XDownload/mobile/android/` 与本文档；`internal/`、`cmd/`、`mobile/contracts/`、`mobile/spike/`、`releases/` 均零改动。未开真机/模拟器，未执行任何 adb 设备命令。
- 冻结件保护：CH-A 排队待测冻结 APK `mobile/android/build/apk/XDownload-Mobile-P1-W10-debug.apk`（68,547,707 bytes，SHA-256 `F21CF5C3…C3B29`）、`mobile/android/build/SHA256SUMS.txt`、`mobile/android/scripts/cha-chain-test.ps1` 与旧 `mobile/android/build/symbols.txt` 全程未触碰（构建证据改写新路径 `build/hostops/`，见 §5）。
- 结论：`nativeSetHostOps` JNI 导出 + Kotlin `AndroidHostOps`（MediaStore Downloads 的 `openWrite/closeFile/deleteEntry` 与内存 `resolveSecret`）已落地并在 `EngineService.onCreate` 接到 `xd_set_host_ops`；`NewTaskSheet` 增加「应用私有 / 公共下载目录」选择并经 `TaskAddOptions.targetRef = "mediastore:downloads"` 传给引擎。原生构建与 Gradle（含单测）退出码均为 0；真机行为未取证（UNVERIFIED，见 §7）。

## 1. 文件清单（行数）

`mobile/android/` 下改动/新增：

| 文件 | 行数 | 变更 |
|---|---:|---|
| `native/xdhost_jni.cpp` | 625 | **修改**：新增 `nativeSetHostOps` 导出与 host ops 回调桥（`HostOpenWrite/HostCloseFile/HostDeleteEntry/HostResolveSecret`）、`ObtainJniEnv`/`WriteErr`/`HostMethodIds`、全局 ref 表 `g_host_refs`；`nativeDestroy` 在 `xd_destroy` 返回后释放对应全局 ref |
| `app/src/main/java/cn/xdownload/mobile/engine/AndroidHostOps.kt` | 334 | **新增**：`AndroidHostOps`（MediaStore Downloads 写入/提交/删除、私有目标删除、内存密钥读取）、`InMemorySecretStore`、纯路径规则 `MediaStorePaths` |
| `app/src/main/java/cn/xdownload/mobile/engine/EngineHost.kt` | 63 | **修改**（+7）：声明 `external fun nativeSetHostOps(handle: Long, hostOps: AndroidHostOps): Int` 与注释 |
| `app/src/main/java/cn/xdownload/mobile/engine/EngineService.kt` | 445 | **修改**（+20）：字段 `hostOps`；`nativeCreate` 成功后创建 `AndroidHostOps(this, workDir)` 并调 `nativeSetHostOps`，按返回码打日志（`host ops registered rc=0` / `host ops registration failed rc=…`），随后 subscribe/start；`onDestroy` 在 `nativeDestroy` 后 `hostOps?.close()` 并置空 |
| `app/src/main/java/cn/xdownload/mobile/feature/newtask/NewTaskSheet.kt` | 294 | **修改**：保存位置从占位改为两个 FilterChip（应用私有默认 / 公共下载目录），`onSubmit` 增加 `targetRef: String?` 参数；保留冲突策略与原有校验 |
| `app/src/main/java/cn/xdownload/mobile/MainActivity.kt` | 287 | **修改**：`onSubmit` 三参，构造 `TaskAddOptions(conflict = conflict, targetRef = targetRef)` |
| `app/src/main/res/values*/strings.xml`（4 语言） | 各 158 | **修改**（+3/语言）：`m_new_storage_private`、`m_new_storage_public`、`m_new_storage_private_hint` |
| `app/src/test/java/cn/xdownload/mobile/engine/MediaStorePathsTest.kt` | 37 | **新增**：4 个 JVM 单测（根目录/子目录映射、分隔符归一、`..`/NUL/空路径拒绝） |
| `scripts/build-native.ps1` | 210 | **修改**：requiredHost 增加 `nativeSetHostOps` 符号校验；新增可选参数 `-SymbolsFile`/`-SumsFile`（缺省仍为原路径），用于把本轮符号与哈希写入 `build/hostops/` 而保留冻结清单；哈希清单中的 symbols 路径按实际输出计算 |

未改文件说明：`data/EngineTaskRepository.kt`、`data/EngineJson.kt`、`data/TaskRepository.kt`、`feature/tasks/TasksViewModel.kt` 已能透传 `TaskAddOptions.targetRef`（`buildTaskAddParams` 原样写入 `options.targetRef`，`addTasks` 原样传 `options`），本轮无需改动；`AndroidManifest.xml` 已有 `INTERNET`/`FOREGROUND_SERVICE*` 等，MediaStore Downloads 写入到自有 `Download/XDownload/` 目录在 API 29+ 无需新增存储权限。

## 2. targetRef 支持核查（Go 侧，结论 + 依据）

- `internal/enginefacade/tasks.go` `handleTaskAdd`：`targetRef := strings.TrimSpace(opts.TargetRef)`；为空时取 `settings.DefaultTargetRef`，再空回落 `private`。**没有白名单**：只要 `targetRef != "private"`，在已注册 host ops 时直接走 `hostOps.OpenWrite(targetRef, relPath, 0)`；未注册时返回 `E_UNSUPPORTED`。因此 `"mediastore:downloads"` 可直接经 `task.add.options.targetRef` 使用。
- `settings.defaultTargetRef` 的校验仍在 `internal/enginefacade/settings.go`（仅 `private`）；本轮未改 Go 侧，设置页/设置项仍只能存 `private`，但任务级 `options.targetRef` 不受此限。
- `TaskSummary.targetRef/relPath` 对宿主任务输出宿主目标与相对路径（`facade.go` `summaryLocked`），`relPath = relDir + "/" + name`，`name` 取 `options.fileName`，缺省由 URL 推导。
- 结论：Android 侧按钮映射为 `targetRef = "mediastore:downloads"`（公共下载目录）或省略（走默认 `private`），与 Go 侧实际行为一致，无需改 Go。

## 3. JNI 与 Kotlin 接线要点

### 3.1 `xd_host_ops` 映射（`native/xdhost_jni.cpp`）

- 导出符号：`Java_cn_xdownload_mobile_engine_EngineHost_nativeSetHostOps(JNIEnv*, jobject, jlong handle, jobject hostOps)`；`llvm-readelf -s --dyn-syms libxdhost.so` 显示已定义且引用未定义符号 `xd_set_host_ops`。
- 首次调用时缓存方法 ID（在同一把 `g_host_mu` 下，只解析一次，失败则清空并返回 -1）：
  - `openWrite(String, String, long): int` → `(Ljava/lang/String;Ljava/lang/String;J)I`
  - `closeFile(String, String, int, boolean, long): int` → `(Ljava/lang/String;Ljava/lang/String;IZJ)I`
  - `deleteEntry(String, String): int` → `(Ljava/lang/String;Ljava/lang/String;)I`
  - `resolveSecret(String, String): String?` → `(Ljava/lang/String;Ljava/lang/String;)Ljava/lang/String;`
- `userdata` = `NewGlobalRef(hostOps)`；按 handle 存入 `g_host_refs`，**直到 `nativeDestroy` 内 `xd_destroy` 返回后**才 `DeleteGlobalRef`（与 `xd_engine.h` 的「userdata 存活到 xd_destroy 返回」约定一致；重复注册时旧 ref 也保留到 destroy，避免在途回调悬空）。`nativeSetHostOps` 调用 `xd_set_host_ops` 时不持 `g_host_mu`，避免与持引擎锁的回调在锁顺序上互锁。
- `EngineService.onCreate`：`nativeCreate` 成功后立即创建 `AndroidHostOps(this, workDir)`（`workDir = filesDir/downloads`），调用 `nativeSetHostOps(handle, ops)` 并记录返回码日志，然后才 `nativeSubscribe` + `engine.start`；`onDestroy` 在 `nativeDestroy` 后清理 Kotlin 侧映射。
- 返回值：`xd_set_host_ops` 0 成功、非 0 时 JNI 释放新全局 ref 并原样返回（`-1` 句柄/JNI 初始化失败）。

### 3.2 回调线程与返回码约定

- 线程：`open_write/delete_entry/resolve_secret` 在 `task.add`/`task.action` 调用线程执行（facade 持锁）；`close_file` 在 Go 发布 worker goroutine 执行（见 `internal/enginefacade/hostops.go`）。每个回调经 `ObtainJniEnv`：`GetEnv` 失败（`JNI_EDETACHED`）时 `AttachCurrentThread`，返回前 `DetachCurrentThread`；回调内只用 JNI 调 Kotlin，不回调 `xd_call`。
- 异常：Kotlin 抛异常时 JNI `ExceptionClear()` 并映射为失败（`open_write` 写 `E_INTERNAL: openWrite threw` 并返回 -1；`close_file`/`delete_entry` 返回 -1；`resolve_secret` 返回 4）。
- `open_write`：Kotlin 返回值 `>= 0` 即 fd → `*out_fd = value` 且 JNI 返回 0；负值映射到 `err` 缓冲区文本（Go `NewHostError` 以前缀 `E_XXX` 选择契约码）：
  - `-2` → `E_STORAGE_PERMISSION: openWrite denied by MediaStore`
  - `-3` → `E_UNSUPPORTED: openWrite targetRef not supported`
  - `-4` → `E_INVALID: openWrite invalid relPath`
  - 其它负值 → `openWrite failed (MediaStore insert/open failed)`（无已知前缀 → `E_INTERNAL`）
- `close_file`：JNI 原样返回 Kotlin 的 int（0 成功，非 0 失败）；Go 侧 `commit=1` 失败映射 `E_STORAGE_COMMIT` 并发 `engine.warning W_HOST_WRITE`，`commit=0` 失败映射 `E_INTERNAL`。
- `delete_entry`：JNI 原样返回 Kotlin int；Go 侧非 0 → `E_INTERNAL` 且该项 `ok:false`。
- `resolve_secret`：Kotlin 返回 `null` → JNI 返回 1（`E_NOT_FOUND`）；值超过 `out_len-1` → 返回 3（`E_LIMIT`）；成功写 NUL 结尾 UTF-8 返回 0；其它失败返回 4（`E_INTERNAL`）。

### 3.3 `AndroidHostOps`（`engine/AndroidHostOps.kt`）

- `openWrite(targetRef, relPath, sizeHint): Int`
  - 仅支持 `targetRef == "mediastore:downloads"`；其它返回 `-3`（`private` 由 Go 侧走私有暂存，不会调用 open_write）。
  - 路径规则（`MediaStorePaths`，纯 Kotlin 可做 JVM 单测）：`relPath` 归一化 `/` 分隔；`RELATIVE_PATH = "Download/XDownload/" + <子目录>/`；`DISPLAY_NAME` = basename；`MIME_TYPE` 按扩展名经 `MimeTypeMap` 推断，未知回落 `application/octet-stream`。
  - `ContentResolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values{RELATIVE_PATH, DISPLAY_NAME, MIME_TYPE, IS_PENDING=1})` → `openFileDescriptor(uri, "rw")` → `detachFd()` 把 fd 所有权交给引擎；`ConcurrentHashMap` 以 `targetRef\0relPath\0fd` 记录 `(uri, displayName, relativePath, fd)`。insert/open 失败时清理已插入的 pending 行；`SecurityException` 返回 `-2`，其余失败 `-1`，非法路径 `-4`。
- `closeFile(targetRef, relPath, fd, commit, finalSize): Int`
  - 以 `targetRef+relPath+fd` 取回并移除记录；记录缺失返回 `-1`。
  - `commit=true`：`ContentResolver.update(uri, ContentValues{IS_PENDING=0}, null, null)`，更新行数 >0 返回 0，否则 `-1`（不把 0 行更新当成功）；`fd` 仅作标识，未再读写/关闭（Go 在调用前已关闭 fd）。
  - `commit=false`：`ContentResolver.delete(uri, null, null)` 清理半成品行并返回 0。
- `deleteEntry(targetRef, relPath): Int`
  - `mediastore:downloads`：先查内存记录（按 `targetRef+relPath` 匹配）删除对应 uri 并移除记录；删除行数 >0 返回 0，否则再按 `RELATIVE_PATH + DISPLAY_NAME` 查询 `MediaStore.Downloads.EXTERNAL_CONTENT_URI` 的 `_ID` 逐条删除；删到 ≥1 行返回 0，未命中返回 1，权限异常返回负值。
  - `private`：额外支持（W-07 `task.action remove deleteFiles=true` 在已注册 host ops 时会以 `targetRef="private"` 调 `delete_entry`）：在 `workDir` 内做 canonical 路径越界校验后删除文件；成功 0 / 不存在 1 / 越界 `-4` / 失败 `-1`。
  - 其它 targetRef 返回 `-3`。
- `resolveSecret(ref, key): String?`：读取 `InMemorySecretStore`（内存 `ConcurrentHashMap`，按 `ref\0key` 存值，无任何落盘）；默认空表 → 返回 `null` → JNI 1 → `E_NOT_FOUND`（带 `headersRef`/`proxyRef` 的 `task.add` 会以 `E_NOT_FOUND` 明确失败）。未写明文到磁盘。

## 4. UI / 任务参数

- `NewTaskSheet`：保存位置区域改为「应用私有（默认，保存位置 targetRef 省略）/ 公共下载目录（`mediastore:downloads`）」两个 `FilterChip`；选择公共下载目录时副文案显示 `Download/XDownload/`，选私有显示本地化提示「仅本应用可见，卸载时清除」。
- `MainActivity`：`onSubmit(urls, conflict, targetRef)` → `TaskAddOptions(conflict = conflict, targetRef = targetRef)`；`EngineJson.buildTaskAddParams` 已把非空 `targetRef` 写入 `task.add.options.targetRef`。
- 四语言新增文案：简中/繁中/English/한국어 各 3 条（`m_new_storage_private`、`m_new_storage_public`、`m_new_storage_private_hint`）。

## 5. 构建与验证证据

环境：Windows x64、Go `go1.26.11`、NDK `B:\dev\android-sdk\ndk\android-ndk-r27c`（r27c）、`JAVA_HOME=C:\Program Files\Java\jdk-21.0.9+10`、`ANDROID_HOME=B:\dev\android-sdk`、`GRADLE_USER_HOME=B:\dev\.gradle`。

### 5.1 原生构建（构建前 XDownload 构建进程 = 0）

命令（工作目录 `XDownload/mobile/android`；刻意传新证据路径，旧 `build/symbols.txt` 与 `build/SHA256SUMS.txt` 保持原样）：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\build-native.ps1 `
  -SymbolsFile "<android>\build\hostops\symbols.txt" `
  -SumsFile "<android>\build\hostops\SHA256SUMS.txt"
```

关键输出（退出码 0）：

```text
PRE_BUILD_XDOWNLOAD_PROCS=0
GO_BUILD_EXIT=0
XD_ENGINE_H_SHA256=FFC4283F117BB4EE897B7D8123C2D3CB699329EA7B27B2B7B358523FDFCA33CE
JNI_BUILD_EXIT=0
DA2513092569A773B714F40285D7E8483840E5D9BBF61D6A8E2E690C8302811D  app/src/main/jniLibs/arm64-v8a/libxdengine.so  size=28742120
1EEC30C010090A022C2B0EF9C98FF727715C26843DFDD9267022796935E4C9C1  app/src/main/jniLibs/arm64-v8a/libxdhost.so  size=254480
15FB0224D4BC72D918C8BF390ECE9A0A72A5D3E793B5816A7B38FD55079E31B9  build/hostops/symbols.txt  size=77123
ENGINE_SO_SIZE=28742120 HOST_SO_SIZE=254480
NATIVE_BUILD=OK
SCRIPT_EXIT=0
```

符号/ELF 复核（`build/hostops/symbols.txt`）：

- `ENGINE_XD_SYMBOLS=xd_abi_version,xd_call,xd_create,xd_destroy,xd_free,xd_set_host_ops,xd_subscribe,xd_unsubscribe`，`ENGINE_XD_SYMBOL_COUNT=8`。
- `JNI_SYMBOL_COUNT=8/8`（`JNI_OnLoad` + 7 个 `Java_cn_xdownload_mobile_engine_EngineHost_native*`，含 `nativeSetHostOps`，`llvm-nm` 地址 `0x19274`，符号大小 1096）。
- `llvm-readelf -s --dyn-syms libxdhost.so`：`Java_…_nativeSetHostOps` 为已定义全局函数，`xd_set_host_ops` 为 `UND` 动态引用。
- `libxdhost.so`：`NEEDED libxdengine.so`（另 `libm/libdl/libc`）、`RUNPATH [$ORIGIN]`、`SONAME libxdhost.so`；`libxdengine.so`：`NEEDED liblog.so/libdl.so/libm.so/libc.so`（无 `libc++_shared.so`）；LOAD 16 KB 对齐校验沿用脚本断言（通过）。
- 构建日志：`build/native/go-build.log`、`build/native/jni-build.log` 均 `=== EXIT: 0`。

### 5.2 Gradle 构建与单测（构建前 XDownload Gradle 进程 = 0）

命令（工作目录 `XDownload/mobile/android`，日志 `%TEMP%\w10-inc3-gradle.log`）：

```powershell
.\gradlew.bat :app:assembleDebug :app:testDebugUnitTest --console=plain
```

- 首轮退出码 **0**：`BUILD SUCCESSFUL in 8s`、`46 actionable tasks: 20 executed, 26 up-to-date`；编译通过、单测执行 12 项全部通过（4+2+6，见下）。
- 首轮产物 `app/build/outputs/apk/debug/app-debug.apk` 为 79,529,329 bytes，检查 zip 发现有约 10.25 MB 零填充空洞（zipflinger 增量打包：旧 `libxdengine.so` 位置被改写为新位置后的空洞；缺失内容 0，可安装但体积失真）。
- 处理：仅删除本次在 `app/build/outputs/apk/debug/` 生成的 `app-debug.apk`（属本次构建输出，路径已校验），重跑同一命令（`%TEMP%\w10-inc3-gradle-repackage.log`）→ 退出码 **0**：`BUILD SUCCESSFUL in 3s`、`46 actionable tasks: 1 executed, 45 up-to-date`；产物体积回到 68,611,291 bytes（无空洞）；单测结果沿用首轮（`:app:testDebugUnitTest` UP-TO-DATE，XML 未变）。

单测结果（`app/build/test-results/testDebugUnitTest/*.xml`，均 skipped=0 failures=0 errors=0）：

| 测试类 | tests |
|---|---:|
| `cn.xdownload.mobile.engine.MediaStorePathsTest`（本轮新增） | 4 |
| `cn.xdownload.mobile.feature.tasks.TaskErrorTextTest` | 2 |
| `cn.xdownload.mobile.feature.tasks.TasksReducerTest` | 6 |

### 5.3 新候选 APK（未覆盖冻结件）

| 路径 | 大小 (bytes) | SHA-256 |
|---|---:|---|
| `mobile/android/app/build/outputs/apk/debug/app-debug.apk` | 68,611,291 | `12D9471898F2EC23E0A713BF13BD0AF48E5F5FBE1538E3BA39BFC5F9AE9DC15B` |
| `mobile/android/build/apk/XDownload-Mobile-P1-W10-hostops-debug.apk`（**新文件**，与 app-debug 同字节复制） | 68,611,291 | `12D9471898F2EC23E0A713BF13BD0AF48E5F5FBE1538E3BA39BFC5F9AE9DC15B` |

- APK 内条目复核：`lib/arm64-v8a/libxdengine.so` 28,742,120 bytes SHA `DA251309…2811D`、`lib/arm64-v8a/libxdhost.so` 254,480 bytes SHA `1EEC30C0…E4C9C1`，与 `jniLibs/` 本地文件逐字节一致；共 119 个条目。
- `aapt2 dump badging`：`package: name='cn.xdownload.mobile.dev' versionCode='2000000' versionName='2.0.0-dev'`，`minSdkVersion:'29'`，`targetSdkVersion:'35'`，`native-code: 'arm64-v8a'`。

### 5.4 冻结件未变复核

| 文件 | 大小 | SHA-256 | mtime |
|---|---:|---|---|
| `build/apk/XDownload-Mobile-P1-W10-debug.apk` | 68,547,707 | `F21CF5C35967FC3A6CA96218CBE9E06BE9B61EEBF6D47936757D853CD59C3B29` | 2026-12-20 09:43:02 |
| `build/SHA256SUMS.txt` | 471 | `9D5BD518853DB95A87A0A0DE357D64F900E17A91A8A3747369392CE87C426994` | 2026-12-20 09:43:25 |
| `build/symbols.txt`（旧清单内条目） | 76,141 | `A11D07AF7BF3576E59B09B6CABE110C7CBFFDB36B2C8A14EF32BAA142F42601D` | 2026-12-20 09:33:50 |

- 与任务给定排队值一致（`F21CF5C3…C3B29`、68,547,707 bytes），清单与旧符号表哈希/mtime 与第二增量记录一致；`scripts/cha-chain-test.ps1` 未触碰。
- 本轮新增证据：`build/hostops/symbols.txt`、`build/hostops/SHA256SUMS.txt`（仅登记新 so 与新符号表）。

## 6. 排除项与取舍依据

- **未改 Go 侧**：`tasks.go` 对非 `private` targetRef 已无白名单限制，`settings.defaultTargetRef` 仍限 `private` 属设置项现状（任务级 targetRef 已足够满足本轮用户选择公共下载目录）。
- **未改 `EngineTaskRepository`/`EngineJson`**：已支持 `TaskAddOptions.targetRef` 透传；改动集中在 UI 与参数传递。
- **未实现 SAF**：`saf:<tree-uri>`/`picker:<uri>` 的 targetRef 未加入本轮 Kotlin 分派（返回 `E_UNSUPPORTED`）；`AndroidHostOps.openWrite` 只接受 `mediastore:downloads`。
- **未把密钥写盘**：`resolveSecret` 仅接内存 map 占位，默认空表；安全存储（Keystore/EncryptedSharedPreferences）留待后续增量。
- **未扩展 `deleteEntry` 的 SAF/ queried 其他集合**：仅 `mediastore:downloads` 与 `private`。
- **未新增存储权限**：公共下载目录写自有子目录 `Download/XDownload/` 在 API 29+ 走 MediaStore 自有条目，不需 `WRITE_EXTERNAL_STORAGE`；Manifest 保持原样。
- **未运行设备命令/未做真机验证**：遵守本轮约束，真机项列 UNVERIFIED。
- **repackage 处理**：删除的仅是本次生成的 `app/build/outputs/apk/debug/app-debug.apk`（非 `releases/`、非冻结件），用于消除 zipflinger 增量空洞；其余 build 目录与 Gradle 缓存保持不动。

## 7. 未完成项 / UNVERIFIED

| 项 | 现状 | 后续 / 验证方式 |
|---|---|---|
| 真机 MediaStore 写入链路（UNVERIFIED） | `openWrite` insert/openFileDescriptor/detachFd、`closeFile` IS_PENDING=0、`deleteEntry` 查询删除均只经过编译与 JVM 纯路径单测；未在设备上实测 | CH-A 窗口：选择「公共下载目录」新建 HTTP 任务，完成后在系统「文件 → 下载 → XDownload」可见且可打开；删除任务带 deleteFiles 后条目消失；检查 logcat `XdAndroidHostOps` |
| API 29–35 行为差异（UNVERIFIED） | `MediaStore.Downloads.EXTERNAL_CONTENT_URI`/`RELATIVE_PATH`/`IS_PENDING` 为 API 29+；`compileSdk 35`，minSdk 29。不同厂商 ROM 的 MediaStore 行为未实测 | 真机窗口取证；若某 ROM `update` 返回 0 行需查 pending 条目归属 |
| 存储权限拒绝路径（UNVERIFIED） | `SecurityException` 映射 `-2` → `E_STORAGE_PERMISSION`，未在设备上复现 | 真机拒绝/受限场景或后续仪器测试 |
| SAF target（未实现） | `saf:<tree-uri>` 等未接入，返回 `E_UNSUPPORTED` | 后续增量：`DocumentsContract.createDocument`/`openFileDescriptor`/`deleteDocument` + 持久 URI 授权 |
| 加密 SecretStore（未实现） | `InMemorySecretStore` 仅当前进程内存；默认空表，`headersRef`/`proxyRef` 任务以 `E_NOT_FOUND` 失败；明文不落盘 | 后续增量：Keystore + EncryptedSharedPreferences（或等价）实现 `resolveSecret`；当前会话测试可通过 `InMemorySecretStore.put` 注入（仅内存） |
| 宿主任务 `closeFile(commit=true)` 失败后的 pending 行 | update 返回 0 行时返回 -1，MediaStore 中该行保持 `IS_PENDING=1`（其他应用不可见），未自动清理 | 后续在 commit 失败分支评估删除 pending 行或保留重试（需 engine 侧配合 `E_STORAGE_COMMIT` 语义） |
| 宿主任务同一 relPath 并发/重复添加 | MediaStore 会各自 insert 生成条目，映射按 `fd` 区分；冲突策略对宿主目标仍未生效（W-07 现状） | 后续按 W-07 未完成项统一处理 host 目标冲突 |
| 进程重启后宿主任务恢复 | 既有 W-07 限制：`hostTasks` 仅内存，恢复任务按 private 处理；本轮未涉及 | 后续任务库持久化 targetRef/relPath |
| 真机全链路与通知 | 属 W-10 第二增量既有未完成项，本轮未涉及 | CH-A 窗口按既有计划取证 |
| `resolveSecret` 的 `headersRef`/`proxyRef` 端到端 | 仅静态/JVM 覆盖，未在真机注入内存密钥验证头/代理生效 | 后续仪器测试或真机调试入口（仅测试会话） |

## 8. 自检

- 禁用词自检：对本轮修改/新增源码、脚本、4 份 `strings.xml` 与本文档按任务给定 14 词表逐词检索（范围：§1 列表全部源文件 + 本文；维度：字面量），结果 0 命中。
- 未触碰路径：`internal/`、`cmd/`、`mobile/contracts/`、`mobile/spike/`、`releases/`、`mobile/android/scripts/cha-chain-test.ps1`、冻结 APK 与 `build/SHA256SUMS.txt` 均保持原样；未执行 git commit/push；未运行 adb/hdc/模拟器。
