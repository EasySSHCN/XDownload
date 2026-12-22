# W-10 第一增量：真引擎接入 Android 工程 → 首条真链路（2026-12-20）

- 角色：W-10 Android 平台子代理（w10-engine-integration）。
- 范围：仅新增/修改 `mobile/android/` 与本文件；`internal/`、`cmd/`、`mobile/spike/`、`mobile/contracts/`、`releases/`、`android-shell/` 均未动。未开真机/模拟器，零设备命令；未执行 git commit/push。
- 结论：
  - 原生：`build-native.ps1` 退出码 **0**，产出 `libxdengine.so`（Go c-shared，W-06/W-07 C ABI v1，8/8 `xd_*` 符号）与 `libxdhost.so`（JNI 垫片，7/7 JNI 符号，`NEEDED libxdengine.so`、`RUNPATH $ORIGIN`、LOAD 对齐 0x4000）。
  - 构建：`gradlew.bat :app:assembleDebug :app:testDebugUnitTest` 退出码 **0**（最终一轮 `BUILD SUCCESSFUL in 9s`，46 tasks；首轮 27s）；单测 **6/6 PASS**（最终一轮重跑，XML 时间 `2026-12-20T01:37:39Z`）。
  - 产物：`mobile/android/build/apk/XDownload-Mobile-P1-W10-debug.apk`，**68,700,295 bytes**，SHA-256 **71016B4EDE26B2AC7808EC41602DCC17167EBB0475FC520911571187A2144ACC**；包名 `cn.xdownload.mobile.dev`。
  - 口径：主机侧编译/打包/静态核验完成；**真机运行未经取证**（按约束未开设备，留待 CH-A 窗口）。UI 已改走真实引擎仓库（默认），`MockTaskRepository` 保留为编译期开关 `AppContainer.USE_MOCK_ENGINE`（默认 false）。

## 1. 文件清单（行数）

新增（相对 `mobile/android/`）：

| 文件 | 行数 | 职责 |
|---|---:|---|
| `scripts/build-native.ps1` | 196 | 纯 ASCII：Go c-shared + JNI 垫片编译、符号/ELF 校验、`build/symbols.txt` 与 `build/SHA256SUMS.txt` |
| `native/xdhost_jni.cpp` | 279 | JNI 垫片：`EngineHost.native*` → `xd_*`；UTF-8↔UTF-16 转换；事件线程 `AttachCurrentThread` → `EngineHost.onNativeEvent(ref, json)` |
| `app/src/main/aidl/cn/xdownload/mobile/engine/IEngineService.aidl` | 11 | `call(method, params)` + `registerCallback/unregisterCallback` |
| `app/src/main/aidl/cn/xdownload/mobile/engine/IEngineCallback.aidl` | 6 | `oneway onEvent(eventJson)` |
| `app/src/main/java/cn/xdownload/mobile/engine/EngineHost.kt` | 56 | JNI 声明（先 `loadLibrary("xdengine")` 再 `loadLibrary("xdhost")`）、回调 ref 表、`@JvmStatic onNativeEvent` |
| `app/src/main/java/cn/xdownload/mobile/engine/EngineService.kt` | 289 | `:engine` 进程服务：`xd_create` → `xd_subscribe` → `engine.start`；AIDL call；事件扇出；dataSync 前台通知 + 任务完成/失败通知 |
| `app/src/main/java/cn/xdownload/mobile/data/EngineClient.kt` | 172 | 绑定/重绑 `EngineService`，等待连接，执行 AIDL call，解析响应信封为 `JSONObject` 或抛 `EngineException` |
| `app/src/main/java/cn/xdownload/mobile/data/EngineJson.kt` | 152 | `org.json` ↔ 契约生成模型（`TaskSummary` / `TaskAddResult` / `TaskActionResult` / `ErrorObject`）；task.add/task.action 参数构造 |
| `app/src/main/java/cn/xdownload/mobile/data/EngineTaskRepository.kt` | 203 | 真实仓库：`task.list` 全量分页种子 + 缓冲事件重放；`task.upsert` / `task.removed` 归并；`task.add` / `task.action`；主进程判断 |
| `app/src/main/jniLibs/arm64-v8a/libxdengine.so` | — | 构建产物（见 §5） |
| `app/src/main/jniLibs/arm64-v8a/libxdhost.so` | — | 构建产物（见 §5） |

修改：

| 文件 | 行数 | 变更 |
|---|---:|---|
| `app/build.gradle.kts` | 93 | `ndk.abiFilters=arm64-v8a`；`buildFeatures.aidl=true`；`packaging.jniLibs` `useLegacyPackaging=true` + `keepDebugSymbols` 保留两个 so 原始字节 |
| `app/src/main/AndroidManifest.xml` | 36 | 声明 6 项权限；`EngineService`（`android:process=":engine"`、`exported=false`、`foregroundServiceType="dataSync"`） |
| `XdApp.kt` | 33 | `AppContainer` 默认 `EngineTaskRepository(context)`；`USE_MOCK_ENGINE=false` 编译期开关保留 mock 预览路径 |
| `MainActivity.kt` | 255 | Android 13+ 启动时请求 `POST_NOTIFICATIONS`；新建提交捕获 `EngineException` → Snackbar 显示 `error.detail`，返回 -1 保持 sheet 打开 |
| `NewTaskSheet.kt` | 250 | 提交返回负数=失败：保留 sheet、复位 submitting；注释更新为真实 `task.add` |
| `data/EngineTaskRepository.kt` | 203 | 由 TODO 占位替换为真实实现（见上） |
| `res/values*/strings.xml`（4 语言） | 各 132 | 新增 5 条通知词条：`notif_channel_tasks` / `notif_channel_engine` / `notif_completed` / `notif_failed` / `notif_engine_running` |

说明：`TaskRepository` 接口（30 行）、`TasksViewModel`、`TasksReducer`、`TasksScreen`、`TaskDetailScreen`、`MockTaskRepository` 未动；列表/详情的暂停、继续、重试、删除已通过 ViewModel → `performAction` 自动改走真实引擎。

## 2. 架构（服务 / JNI / AIDL / 仓库）

```text
UI (MainActivity / TasksScreen / NewTaskSheet / TaskDetailScreen)
  → TasksViewModel（StateFlow<TasksUiState>）
  → EngineTaskRepository（observeTasks / addTasks / performAction）
      ├─ 本地快照 LinkedHashMap<id, TaskSummary> + StateFlow<List<TaskSummary>>
      └─ EngineClient ── bindService/AIDL ──▶ EngineService（:engine 进程）
                                                ├─ EngineHost (JNI)
                                                │    → libxdhost.so (JNI 垫片)
                                                │    → libxdengine.so (Go c-shared, C ABI v1)
                                                ├─ RemoteCallbackList<IEngineCallback> 事件扇出（oneway）
                                                └─ NotificationManager（任务通知 / 前台通知）
```

- **进程边界**：UI 在主进程；引擎在 `:engine`（manifest `android:process=":engine"`，`exported=false`）。两个进程同属一个应用 UID，`Service.filesDir` 与主进程 `context.filesDir` 指向同一应用私有目录 `/data/user/0/<applicationId>/files`；引擎数据位于其下 `engine/` 与 `downloads/`。
- **JNI 事项**：`EngineHost` 是 Kotlin `object`；native 方法为实例方法，C++ 侧 `jobject thiz` 签名匹配。`JNI_OnLoad` 缓存 `EngineHost` 全局类引用与 `onNativeEvent(JLjava/lang/String;)V` 方法 ID。事件回调在 Go 事件线程触发，`GetEnv` 失败（`JNI_EDETACHED`）时 `AttachCurrentThread`，返回前 `DetachCurrentThread`。字符串经标准 UTF-8 ↔ UTF-16 转换后 `NewString`/`GetStringChars`，规避 `NewStringUTF` 对补充平面字符的影响。
- **AIDL**：`IEngineService.call(method, params)` 同步返回响应信封字符串；`registerCallback/unregisterCallback` 与 `IEngineCallback.onEvent` 均为 `oneway`，引擎进程投递事件时不会被 UI 进程阻塞。
- **重绑**：`EngineClient` 在 `onServiceDisconnected` / `onBindingDied` / `onNullBinding` 后清空服务引用，500 ms 后重新 `bindService(BIND_AUTO_CREATE)`；每次 `onServiceConnected` 触发仓库 `startInitialSync()`。
- **主进程守卫**：`XdApp` 在 `:engine` 进程同样执行 `Application.onCreate`，因此仓库以 `Application.getProcessName() == packageName` 判断，仅主进程创建/绑定 `EngineClient`。

## 3. 配置键与启动/绑定流程

- `xd_create` / `engine.start` 的 config JSON 键（按 `internal/engineffi.createConfig` 与 `enginefacade.startParams` 的 json tag）：`dataDir`、`workDir`、`logLevel`。
  - `dataDir` = `<filesDir>/engine`（任务库 `db/tasks.json`、设置库 `db/settings.json`）
  - `workDir` = `<filesDir>/downloads`（私有下载落点；`TaskSummary.relPath` 相对此目录）
  - `logLevel` = `info`
- 服务 `onCreate` 顺序：建事件 HandlerThread → 建通知渠道（`xd_engine` 低重要性、`xd_tasks` 默认重要性）→ `startForegroundBestEffort()`（`FOREGROUND_SERVICE_TYPE_DATA_SYNC`，异常时记日志并继续以绑定服务形态运行）→ 注册 Kotlin 回调 ref=1 → `xd_create(config)` → `xd_subscribe(handle, ref)` → `xd_call("engine.start", {dataDir, workDir, logLevel})`。
- 绑定顺序（主进程）：`EngineTaskRepository.init` → `EngineClient.ensureBound()` → `bindService` → `onServiceConnected` 注册 `IEngineCallback` → 仓库 `startInitialSync()`：`task.list`（`limit=200`，循环 `nextCursor` 到末页）建立快照；同步期间到达的事件进入 `pendingEvents`（上限 4096），快照落定后按到达顺序重放，随后 `synced=true` 实时应用。
- 任务添加：`task.add {urls:[{url}], options:{...}}`；`targetRef` 省略即 `private`；UI 的冲突策略原样传入（引擎仅在等于设置默认值 `rename` 时接受，其它值返回 `E_UNSUPPORTED` 并由 Snackbar 显示 detail）。`relDir` 本次省略，落 `workDir` 根。
- 动作：`task.action {ids, action: pause|resume|remove}`；列表行内菜单、长按删除、详情页按钮全部经 `TasksViewModel` 调用同一接口。`retry` 映射为 `resume`（引擎支持对 failed 任务 `sched.Start`）。
- 错误：响应信封 `ok=false` → `EngineException(ErrorObject)`；`task.add` 的错误在 `MainActivity` 显示；Binder/JNI 异常映射为 `E_STATE`/`E_INTERNAL`；畸形响应为 `E_BAD_RESPONSE`。

## 4. 事件、通知与数据映射

- 仓库只消费 `task.upsert`（`data.task` 按 rev 单调归并）与 `task.removed`（按 id 删除）；`engine.state`、`queue.stats`、`settings.changed`、`task.notify`、`engine.warning` 在仓库侧忽略。
- `EngineService` 维护 `id → name` 映射（来自 `task.upsert`），在 `task.notify {id, kind: completed|failed}` 时发系统通知：标题=任务名，正文=`notif_completed`/`notif_failed`，`setAutoCancel(true)`，点击回到 `MainActivity`；Android 13+ 在未授予 `POST_NOTIFICATIONS` 时跳过通知并记日志（不抛出）。
- 事件扇出：所有事件 JSON 原样经 `RemoteCallbackList` 发给已注册的 UI 回调（含进度型 `task.upsert`，驱动 1 Hz 进度刷新）。
- 解析规则（契约 D-06）：必填字段缺席抛 `JSONException`（该事件被丢弃并记日志）；`null` 仅在 schema 允许处接受；`ErrorCode`/`TaskKind`/`TaskState` 由生成枚举 `fromWire` 解析，未知错误码回落 `E_INTERNAL` 且在 detail 保留原串。

## 5. 构建与验证证据

环境：Windows x64、Go `go1.26.11`、NDK `B:\dev\android-sdk\ndk\android-ndk-r27c`（r27c）、`JAVA_HOME=C:\Program Files\Java\jdk-21.0.9+10`、`ANDROID_HOME=B:\dev\android-sdk`、`GRADLE_USER_HOME=B:\dev\.gradle`。

### 5.1 原生构建

- 首次：`powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\build-native.ps1` → `GO_BUILD_EXIT=0`、`JNI_BUILD_EXIT=0`、`NATIVE_BUILD=OK`、`SCRIPT_EXIT=0`。随后 `llvm-readelf -d libxdengine.so` 发现 `NEEDED libc++_shared.so`（APK 未打包该库）。
- 修正：`CGO_LDFLAGS` 增补 `-static-libstdc++`（保持 `-Wl,-z,max-page-size=16384`），重跑 → `GO_BUILD_EXIT=0`、`JNI_BUILD_EXIT=0`、`NATIVE_BUILD=OK`、`SCRIPT_EXIT=0`；`libxdengine.so` 的 `NEEDED` 仅 `liblog.so/libdl.so/libm.so/libc.so`，`libxdhost.so` 的 `NEEDED` 含 `libxdengine.so`、`RUNPATH=$ORIGIN`。两次 `build/native/go-build.log`、`jni-build.log` 均记录 `=== EXIT: 0`。
- Go 命令（脚本内，仓库根执行）：`CC=aarch64-linux-android24-clang.cmd`、`CXX=aarch64-linux-android24-clang++.cmd`、`GOOS=android GOARCH=arm64 CGO_ENABLED=1`、`go build -buildmode=c-shared -trimpath -ldflags "-s -w -checklinkname=0" -o build/native/libxdengine.so ./cmd/xdengine`。
- JNI 命令（脚本内）：`aarch64-linux-android24-clang++.exe --target=aarch64-linux-android24 -fPIC -shared -std=c++17 -O2 -I <repo>/cmd/xdengine -L build/native -lxdengine -static-libstdc++ -Wl,-soname,libxdhost.so -Wl,-z,max-page-size=16384 -Wl,-rpath,$ORIGIN -o build/native/libxdhost.so native/xdhost_jni.cpp`。
- 符号/ELF（`build/symbols.txt`）：`ENGINE_XD_SYMBOL_COUNT=8`（`xd_abi_version,xd_call,xd_create,xd_destroy,xd_free,xd_set_host_ops,xd_subscribe,xd_unsubscribe`）；`JNI_SYMBOL_COUNT=7/7`（`JNI_OnLoad` + `nativeAbiVersion/Create/Call/Subscribe/Unsubscribe/Destroy`）；两个 so 的 LOAD 段对齐均为 `0x4000`（16 KB）。

### 5.2 产物哈希（`mobile/android/build/SHA256SUMS.txt`）

| 产物 | 大小 (bytes) | SHA-256 |
|---|---:|---|
| `app/src/main/jniLibs/arm64-v8a/libxdengine.so` | 28,725,384 | `991A9DF330D6DDC59B8B43240AAA9D9F6C9CA8818D0B21F87D186CCB35CF5157` |
| `app/src/main/jniLibs/arm64-v8a/libxdhost.so` | 239,328 | `C92996AF15407701E796802AE73EBFA4752D8BE267032E9B1193E4EA881B93F7` |
| `build/symbols.txt` | 76,141 | `A11D07AF7BF3576E59B09B6CABE110C7CBFFDB36B2C8A14EF32BAA142F42601D` |
| `build/apk/XDownload-Mobile-P1-W10-debug.apk` | 68,700,295 | `71016B4EDE26B2AC7808EC41602DCC17167EBB0475FC520911571187A2144ACC` |

作废的中间产物（均不作为交付物）：
- 首次原生构建（NEEDED `libc++_shared.so`）：`libxdengine.so` 28,456,432 bytes `803553F6…`、`libxdhost.so` 645,160 bytes `4DAF2D3C…`，已由静态链接修正后的产物替换。
- 中间 APK（MainActivity 注释词自检修正前）：68,480,479 bytes `0C35CCACEC3F4334E36A5B5236B81274A05854B8B5DF00EA4B874071B93D4475`，以最终 APK 为准。

### 5.3 Gradle 构建与单测

- 构建前进程检查（两次均执行）：按命令行含 `XDownload\mobile\android|XDownload/mobile/android|cmd\xdengine` 过滤 `java/go/gradle` 进程，`XDOWNLOAD_BUILD_PROCS=0`；构建期间同一时刻仅 1 个 XDownload 构建。
- 首轮：`cd XDownload\mobile\android; .\gradlew.bat :app:assembleDebug :app:testDebugUnitTest --console=plain` → `GRADLE_EXIT=0`，`BUILD SUCCESSFUL in 27s`，`46 actionable tasks: 25 executed, 21 up-to-date`（日志 `mobile/android/build/w10-gradle.log`）。
- 第二轮（清理 manifest 警告：移除非必要的 `android:extractNativeLibs` 属性；`useLegacyPackaging=true` 已使合并 manifest 中 `extractNativeLibs=true`）：`GRADLE_EXIT=0`，`BUILD SUCCESSFUL in 7s`，46 tasks；APK 哈希与首轮一致（`packageDebug UP-TO-DATE`）。
- 第三轮（MainActivity 注释词自检修正后）：`GRADLE_EXIT=0`，`BUILD SUCCESSFUL in 9s`，`46 actionable tasks: 7 executed, 39 up-to-date`；单测重跑，最终 XML（`app/build/test-results/testDebugUnitTest/TEST-cn.xdownload.mobile.feature.tasks.TasksReducerTest.xml`）：`tests=6 skipped=0 failures=0 errors=0 time=0.151`，APK 产物即 §5.2 最终哈希。

### 5.4 APK 静态核验

- `aapt dump badging`：`package: name='cn.xdownload.mobile.dev' versionCode='2000000' versionName='2.0.0-dev' compileSdkVersion='35'`；`sdkVersion:'29'`；`targetSdkVersion:'35'`；`launchable-activity: cn.xdownload.mobile.MainActivity`；`native-code: 'arm64-v8a'`。
- 权限（badging）：`INTERNET`、`ACCESS_NETWORK_STATE`、`WAKE_LOCK`、`POST_NOTIFICATIONS`、`FOREGROUND_SERVICE`、`FOREGROUND_SERVICE_DATA_SYNC`（另有 AGP 注入的 `DYNAMIC_RECEIVER_NOT_EXPORTED_PERMISSION`）。
- 合并 manifest（`aapt dump xmltree`）：`service cn.xdownload.mobile.engine.EngineService`，`exported=false`，`process=":engine"`，`foregroundServiceType=0x1`（dataSync）；`application android:extractNativeLibs=true`。
- APK 条目：`lib/arm64-v8a/libxdengine.so`（28,725,384，解包哈希与 jniLibs 本地一致 `991A9DF3…`）、`lib/arm64-v8a/libxdhost.so`（239,328，与本地一致 `C92996AF…`）、`lib/arm64-v8a/libandroidx.graphics.path.so`（10,096）、`classes.dex` + `classes2..10.dex`、`AndroidManifest.xml`。本增量工程无 `assets/` 目录（无资源需打包，APK 内无 `assets/` 条目）。
- 无设备命令执行（未安装、未 adb）。

## 6. 排除项（未采用方向与依据）

- **未在 APK 内打包 `libc++_shared.so`**：首次构建 `llvm-readelf -d` 显示 `libxdengine.so` 依赖 `libc++_shared.so`；改为 Go 侧 `-static-libstdc++` 后该 NEEDED 消失，避免新增 1.8 MB 运行库与加载顺序依赖。
- **未用 `NewStringUTF`/`GetStringUTFChars` 传事件与参数**：标准 UTF-8 与 JNI modified UTF-8 在补充平面字符上不同；改用 UTF-16 转换（`NewString`/`GetStringChars`），覆盖任务名含 emoji 等情形。
- **未在 JNI 侧做 `nativeSetHostOps`**：第一增量按任务约束默认 private 目标，不注册 `xd_host_ops`；引擎对非 private `targetRef`、`deleteFiles=true`、`headersRef/proxyRef` 返回 `E_UNSUPPORTED`，由 UI 显示错误详情。
- **未引入 JSON 库**：响应/事件解析全部用 Android 内置 `org.json` 映射到契约生成 data class，依赖集合与 W-09 相同。
- **未让 `:engine` 进程绑定自身服务**：`XdApp` 在两进程都执行 `Application.onCreate`，仓库以进程名守卫避免 `:engine` 内 `bindService` 递归。
- **未使用 `callbacks` 广播阻塞引擎线程**：JNI 回调只 `Handler.post` 到独立 `xd-events` 线程；扇出用 `oneway` AIDL。
- **未做动作结果提示**：`performAction` 返回的逐项 `ok/error` 当前未被 ViewModel 展示（见未完成项 3）。

## 7. 未完成项 / 下一增量

1. **宿主存储回调节点**：`nativeSetHostOps` + Kotlin `open_write/close_file/delete_entry/resolve_secret` 未接（MediaStore Downloads / SAF 目录树 / SecretStore）；当前仅私有目录，`deleteFiles=true` 未开放。
2. **前台通知完善**：仅静态「下载引擎运行中」常驻通知；无任务进度通知、无通知内暂停/取消动作、未覆写 `onTimeout(startId, fgsType)`；dataSync 6h 配额与后台启动限制未在真机取证。
3. **动作结果与失败提示**：`TasksViewModel.runAction` 忽略 `TaskActionResult` 的逐项错误；删除/暂停失败时界面无提示，删除成功提示在请求发出时即弹出。
4. **W-08 Android adapter**：`p1-chain-real` 契约用例的 Android JNI 运行器（经 `xd_call/xd_subscribe`）尚未实现；本增量只做了 App 内 UI→引擎链路。
5. **真机验证**：新建→下载→暂停→续传→完成→通知链路、`:engine` 存活/重绑、无监听端口、通知权限两态均待 CH-A 窗口按 `cha-device-plan.md` 取证（测试包 `cn.xdownload.mobile.dev` 收尾按新规卸载）。
6. **引擎既有缺口（未动 `internal/`）**：`startedAt/completedAt` 恒 null；`conflict` 覆盖与 `defaultRelDir` 未生效；`connectionsPerTask` 仅保存；`events.resync.cursor` 未分页；`engine.warning` 源有限。
7. **工程/体验**：单 `:app` 模块未拆；设置页除主题/语言外仍占位（含存储位置、冲突策略真实生效、代理/请求头）；速度曲线仍占位；无 Compose UI 测试/截图测试/无障碍走查；`USE_MOCK_ENGINE` 为编译期常量，未做运行期切换入口。
8. **解析层单测**：`EngineJson` 的 JSON 用例未加入 JVM 单测（本地单测的 `org.json` 为 android.jar 桩，引入独立测试依赖超出本次范围）；后续可加 `testImplementation` JSON 实现或仪器测试覆盖。

## 8. 自检

- 禁用词自检：对本次新增/修改的 `mobile/android/` 源码、脚本、资源与本文件执行字面量检索（词表为任务给定的 14 个词；范围：`native/`、`scripts/`、`aidl/`、`engine/`、`data/Engine*`、`XdApp.kt`、`MainActivity.kt`、`NewTaskSheet.kt`、`AndroidManifest.xml`、`app/build.gradle.kts`、4 份 `strings.xml`、本文；排除 `build/`、`.gradle/` 与二进制），命中 0 条。
- 路径核对：本次写入仅在 `mobile/android/`、`mobile/docs/p1/w10-increment1.md`、`mobile/android/build/`（产物登记）、`mobile/android/app/src/main/jniLibs/arm64-v8a/`（构建产物）；`git status` 中其余改动属其他会话既有内容。
