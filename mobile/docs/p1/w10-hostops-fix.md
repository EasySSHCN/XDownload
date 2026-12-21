# W-10 hostops 修复（Android HostOps 侧）

- 日期：2026-12-20
- 范围：仅 `mobile/android/` 与本文档；`internal/`、`cmd/`、`mobile/contracts/`、`mobile/spike/`、`releases/` 均零改动。未开真机/模拟器，未执行任何 adb/hdc 设备命令。
- 依据：`mobile/docs/p1/w10-hostops-review.md`（H2、L1、L4、M6）、`w10-increment3.md`、`w10-increment4.md`。
- 结论：H2（删除幂等）已修；可选 L1（不覆盖旧 entry）已做；可选 L4（JNI GetMethodID 逐项异常检查）已做并重建 native；M6 按本轮上限实现“commit=true update 返回 0 行时保留可重试 entry + 清楚日志”，启动回收 pending 行留待后续。原生构建、Gradle 构建与单测退出码均为 0；新候选 APK 已另存。真机行为仍为 UNVERIFIED。

## 1. 文件清单（行数）

| 文件 | 行数 | 变更 |
|---|---:|---|
| `mobile/android/app/src/main/java/cn/xdownload/mobile/engine/AndroidHostOps.kt` | 383 | **修改**：H2 删除/中止幂等；L1 entry 使用单调序号唯一键、closeFile 按 `(targetRef, relPath, fd)` 取最早 seq、delete 按 relPath 匹配全部；M6 commit 0 行保留 entry 并输出可重试定位日志 |
| `mobile/android/native/xdhost_jni.cpp` | 645 | **修改**：L4 每个 `GetMethodID` 后立即 `ExceptionCheck`/`ExceptionClear`，任一失败清理四项缓存并返回 -1 |
| `mobile/android/app/src/main/java/cn/xdownload/mobile/engine/EngineService.kt` | 445 | 未修改（已核对：host ops 接线、service 生命周期无需配合本次修复） |
| `mobile/android/build/SHA256SUMS.txt` | 6 行 | 只追加新候选 APK 一行；原 5 行逐行保持原样 |
| `mobile/android/build/apk/XDownload-Mobile-P1-W10-hostops-fixed-debug.apk` | — | 新增候选 APK（68,617,323 bytes，SHA-256 `8B7AB257…A79734`） |
| `mobile/android/build/hostops-fix/symbols.txt` | 1,471 | 新增：本轮 native 符号证据（77,123 bytes，SHA-256 `0A7372F3…32F9FAD`） |
| `mobile/android/build/hostops-fix/SHA256SUMS.txt` | 3 | 新增：本轮 so 与 symbols 哈希（364 bytes，SHA-256 `CE88B611…32E640`） |
| `mobile/android/build/w10-hostops-fix-gradle.log` | — | 首轮 Gradle 构建日志 |
| `mobile/android/build/w10-hostops-fix-gradle-repackage.log` | — | 删除本次 app-debug.apk 后重打包日志 |
| `mobile/docs/p1/w10-hostops-fix.md` | 本文件 | 新增 |

## 2. 修复项结论

### H2 删除幂等（已做）

- `AndroidHostOps.deleteEntry("mediastore:downloads", relPath)`：内存匹配删除后若未删到行，继续按 `RELATIVE_PATH + DISPLAY_NAME` 查询删除；查询无匹配（`rows == 0`）时记录 `deleteEntry no match (idempotent success)` 并返回 `0`。权限/异常仍返回负值。
- `deleteEntry("private", relPath)`：目标不存在时返回 `0`（记录 `deleteEntry private idempotent: absent`）；越界仍 `-4`，目录/删除失败仍 `-1`。
- `closeFile(..., commit=false, ...)`：entry 不存在时返回 `0`（`closeFile abort idempotent: no entry`）；entry 存在但 `resolver.delete` 返回 0 行时也返回 `0` 并移除映射。
- `remove deleteFiles=true` 链路：Go `tasks.go` 先 `abortOpenHostLocked`（`close_file(commit=0)` 删 pending 行并移除 entry），随后 `hostOps.DeleteEntry(cur.TargetRef, cur.RelPath)`；Android 侧内存无 entry、MediaStore 查询无匹配时返回 `0`，Go 侧 `delete_entry` 视为成功，继续执行 `sched.Remove(id)` 并 `delete(e.hostTasks, id)`，任务不再残留。
- Go 侧配合：**无需改动**。`mapHostErr("delete_entry", err, ErrInternal)` 仅在非 0 时映射 `E_INTERNAL`；Android 统一“删除幂等”返回 0 后契约成立。本轮 `internal/` 零改动。

### L1 entry 唯一键与并发保护（已做）

- `entries` 的键改为进程内单调递增序号 `entry:<seq>`（`AtomicLong`），Entry 保存 `seq` 与 `key`；相同 `(targetRef, relPath, fd)` 的并发/复用 fd 场景各占独立 map 项，新 entry 不会覆盖旧 entry。
- `closeFile` 用 `findEntryForClose(targetRef, relPath, fd)` 按完整键筛选，多个候选取最小 `seq`（最早创建），成功后按 `entries.remove(entry.key, entry)` 精准移除；旧任务先闭环，新任务保留给自身 closeFile。
- `deleteEntry` 用 `targetRef + relPath` 匹配全部在内存 entry（按 `seq` 排序处理）；某条删除异常时保留该 entry，返回负值供重试。`closeFile` 参数仍旧四元组签名，JNI 接口不变。

### L4 JNI GetMethodID 异常处理（已做，需重建 native）

- `nativeSetHostOps` 内四个 `GetMethodID` 逐个解析，**每个之后立刻** `if (env->ExceptionCheck() || mid == nullptr) { ClearPendingException(env); return fail(); }`。
- 失败路径 `fail()`：`DeleteLocalRef(cls)`、清空四个缓存 method ID（`open_write/close_file/delete_entry/resolve_secret`）、返回 `-1`；仅在四个全部成功后一次性写入缓存，避免部分缓存残留。
- 已重建 `libxdhost.so`（254,848 bytes，SHA-256 `4B5A38FA…5F1D2A`）。

### M6 commit 失败 pending 行（本轮上限已做，启动回收留文档）

- `closeFile(commit=true)`：`resolver.update` 返回 `0` 行时**不删除 entry**，记录日志：`closeFile commit updated 0 rows; keeping retryable entry uri=… relPath=… relativePath=… displayName=… fd=… size=… key=…`，返回 `-1`；不把 0 行更新当成功。
- `resolver.update` 抛异常时同样保留 entry（失败前未移除映射），返回负值。
- 启动回收 pending 行（服务启动时查询/清理本应用 `Download/XDownload/` 下 `IS_PENDING=1` 行）**本轮未实现**：按任务约定避免引入复杂查询；建议后续增量单独实现并补仪器/真机取证。
- `EngineService.kt` 未改动；强杀进程期间 openWrite 到 closeFile 之间的 pending 行仍属于既有未决项。

## 3. 构建与验证证据

环境：Windows x64；工作目录 `XDownload/mobile/android`。构建前进程检查 `PRE_BUILD_XDOWNLOAD_PROCS=0`（按命令行含 `XDownload` 且可执行文件为 java/go/clang/gradle/cmd 过滤，排除当前 shell）；构建后为 `POST_BUILD_XDOWNLOAD_PROCS=0`。

### 3.1 原生构建（改了 JNI，已重建）

命令（新证据路径，旧 `build/symbols.txt` 与 `build/SHA256SUMS.txt` 保持不变）：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\build-native.ps1 `
  -SymbolsFile "<android>\build\hostops-fix\symbols.txt" `
  -SumsFile "<android>\build\hostops-fix\SHA256SUMS.txt"
```

关键输出（退出码 **0**）：

```text
GO_BUILD_EXIT=0
XD_ENGINE_H_SHA256=FFC4283F117BB4EE897B7D8123C2D3CB699329EA7B27B2B7B358523FDFCA33CE
JNI_BUILD_EXIT=0
DA2513092569A773B714F40285D7E8483840E5D9BBF61D6A8E2E690C8302811D  app/src/main/jniLibs/arm64-v8a/libxdengine.so  size=28742120
4B5A38FA6759474DAB26F0F89904D59B21B72AED460E542E1DE09A81025F1D2A  app/src/main/jniLibs/arm64-v8a/libxdhost.so  size=254848
0A7372F3F055341366845986527FBC025744B153461E38B9792CAA86932F9FAD  build/hostops-fix/symbols.txt  size=77123
ENGINE_SO_SIZE=28742120 HOST_SO_SIZE=254848
NATIVE_BUILD=OK
SCRIPT_EXIT=0
```

符号复核（`build/hostops-fix/symbols.txt`）：

- `ENGINE_XD_SYMBOLS=xd_abi_version,xd_call,xd_create,xd_destroy,xd_free,xd_set_host_ops,xd_subscribe,xd_unsubscribe`，`ENGINE_XD_SYMBOL_COUNT=8`。
- `JNI_SYMBOL_COUNT=8/8`；`llvm-nm -D --defined-only` 显示 `0x192b4 T Java_cn_xdownload_mobile_engine_EngineHost_nativeSetHostOps`，`JNI_OnLoad` 亦在。
- `libxdhost.so` 大小 254,848 bytes、SHA-256 `4B5A38FA6759474DAB26F0F89904D59B21B72AED460E542E1DE09A81025F1D2A`；`libxdengine.so` 28,742,120 bytes、SHA-256 `DA2513092569A773B714F40285D7E8483840E5D9BBF61D6A8E2E690C8302811D`。

### 3.2 Gradle 构建与单测

首轮命令（日志 `build/w10-hostops-fix-gradle.log`）：

```powershell
.\gradlew.bat :app:assembleDebug :app:testDebugUnitTest --console=plain
```

- 退出码 **0**：`BUILD SUCCESSFUL in 5s`，`46 actionable tasks: 11 executed, 35 up-to-date`；`compileDebugKotlin`、`testDebugUnitTest`、`packageDebug` 均实际执行。
- 首轮 APK 68,918,231 bytes，SHA-256 `7729B025…2859A3E`；zip 检查发现 `TOTAL_GAP=300946`、`BIG_GAP=300908`（`classes4.dex` 前 212,673 bytes、`AndroidManifest.xml` 前 88,235 bytes 空洞，zipflinger 增量打包）。
- 处理：只删除本次生成的 `app/build/outputs/apk/debug/app-debug.apk`（路径已校验为期望路径），重跑同一命令（日志 `build/w10-hostops-fix-gradle-repackage.log`），退出码 **0**：`BUILD SUCCESSFUL in 2s`，`46 actionable tasks: 1 executed, 45 up-to-date`；`:app:testDebugUnitTest` UP-TO-DATE。
- 末轮 APK：68,617,323 bytes，SHA-256 `8B7AB2572A744806C34055F96A4E5AC197A356F4B471E9D63D5ED940B5A79734`；zip 119 个条目、`TOTAL_GAP=40`、`BIG_GAP=0`、`testzip=None`。
- APK 内 `lib/arm64-v8a/libxdengine.so` 与 `lib/arm64-v8a/libxdhost.so` 字节哈希与 `jniLibs/` 本地文件一致（分别为 `DA251309…2811D`、`4B5A38FA…5F1D2A`）。
- `aapt2 dump badging`：`package: name='cn.xdownload.mobile.dev' versionCode='2000000' versionName='2.0.0-dev'`，`minSdkVersion:'29'`、`targetSdkVersion:'35'`（该命令管道截断时出现 exit 1，前 4 行已取到，属管道提前关闭所致，不影响构建结论）。

单测结果（`app/build/test-results/testDebugUnitTest/*.xml`，均 skipped=0 failures=0 errors=0）：

| 测试类 | tests |
|---|---:|
| `cn.xdownload.mobile.engine.MediaStorePathsTest` | 4 |
| `cn.xdownload.mobile.feature.tasks.TaskErrorTextTest` | 2 |
| `cn.xdownload.mobile.feature.tasks.TasksReducerTest` | 6 |
| 合计 | 12 |

### 3.3 新候选 APK 与清单

| 路径 | 大小 (bytes) | SHA-256 |
|---|---:|---|
| `mobile/android/app/build/outputs/apk/debug/app-debug.apk` | 68,617,323 | `8B7AB2572A744806C34055F96A4E5AC197A356F4B471E9D63D5ED940B5A79734` |
| `mobile/android/build/apk/XDownload-Mobile-P1-W10-hostops-fixed-debug.apk`（复制） | 68,617,323 | `8B7AB2572A744806C34055F96A4E5AC197A356F4B471E9D63D5ED940B5A79734` |
| `mobile/android/build/SHA256SUMS.txt` 新增行 | 清单 751 bytes / 6 行 | 与上列一致 |

`build/SHA256SUMS.txt` 追加前 612 bytes / 5 行，追加后 751 bytes / 6 行；原 5 行逐行保持原样，仅追加 `XDownload-Mobile-P1-W10-hostops-fixed-debug.apk` 一行。

### 3.4 冻结件复核

| 文件 | 大小 (bytes) | SHA-256 | 结论 |
|---|---:|---|---|
| `build/apk/XDownload-Mobile-P1-W10-debug.apk` | 68,547,707 | `F21CF5C35967FC3A6CA96218CBE9E06BE9B61EEBF6D47936757D853CD59C3B29` | 与给定冻结值一致，未变 |
| `build/apk/XDownload-Mobile-P1-W10-hostops-debug.apk` | 68,611,291 | `12D9471898F2EC23E0A713BF13BD0AF48E5F5FBE1538E3BA39BFC5F9AE9DC15B` | 与给定冻结值一致，未变 |
| `build/apk/XDownload-Mobile-P1-W10-hostops-harness-debug.apk` | 68,613,095 | `82B13D92BA1564DCA1C4B2B4DC4D55A2917BD7029919DBBB9BF58ABF6B1BD165` | 与给定冻结值一致，未变 |
| `scripts/cha-chain-test.ps1` | 72,003 | `687ABD8DD7475B9A8ECCCCC5BB1A23B24F1B849CCA3767C1B814B07367301C6A` | 未变（与 increment4 一致） |
| `scripts/cha-hostops-test.ps1` | 133,603 | `05AC9E20494B5BFD55E3F0221AA8CD384219DB29F8F50DF1098160FD5636BECE` | **任务期间被外部进程多次改动**：任务开始列目录为 100,918 bytes；11:08:53 观测到 115,394 bytes；最终检查为 133,603 bytes（mtime 2026-12-20 11:09:45）。本任务全部命令均未以该脚本为写入目标，需 lead 与并发的脚本修复任务核对 |

- `build/symbols.txt`（旧清单内条目）保持 76,141 bytes、`A11D07AF7BF3576E59B09B6CABE110C7CBFFDB36B2C8A14EF32BAA142F42601D`、mtime 09:33:50 未变。
- 本轮 native 证据写入 `build/hostops-fix/`，未覆盖旧符号表与旧 so 清单。

## 4. 排除项与取舍依据

- **未改 Go 侧**：`internal/enginefacade/tasks.go` 的 `remove` 分支、`hostops.go` 的 `mapHostErr` 均已只读复核；删除幂等由 Android 返回 0 实现，Go 侧非 0→`E_INTERNAL` 映射保持原样，无需配合修改。
- **未在 EngineService 增加启动回收**：M6 本轮上限只要求 commit 0 行日志与可重试映射；启动查询清理 pending 行会引入额外 MediaStore 查询与权限/语义风险，留后续增量。
- **未新增 JVM 测试覆盖 AndroidHostOps 的 ContentResolver 调用**：该路径依赖 Android framework，现有单测仅覆盖 `MediaStorePaths` 纯函数；H2/L1/M6 通过编译、代码走查与既有单测回归，真机行为列 UNVERIFIED。
- **首轮带空洞 APK 作废**：只删除本次生成的 `app-debug.apk` 后重打包，未触碰冻结 APK、`releases/` 与 `build/SHA256SUMS.txt` 原有条目。
- **未运行设备命令**：所有操作均在主机侧；没有打开真机/模拟器，没有执行 adb/hdc。

## 5. 未完成项 / UNVERIFIED

| 项 | 现状 | 后续验证 |
|---|---|---|
| 真机 MediaStore 行为（UNVERIFIED） | H2 幂等删除、L1 fd 复用竞争、M6 commit 0 行保留映射均只在主机侧编译/走查；EMUI 实际 `update`/`delete`/`query` 行数未取证 | CH-A 窗口：公开 Downloads 下载完成后删除任务（deleteFiles=true）核对任务消失且动作 `ok:true`；中途 abort 后移除；logcat 搜 `closeFile commit updated 0 rows; keeping retryable entry` |
| `remove deleteFiles=true` 任务残留回归（UNVERIFIED） | 代码链已核对为 abort→delete_entry→sched.Remove，真机未跑 | CH-A 窗口按 `cha-hostops-test.ps1` 主链与删除回归取证 |
| 启动回收强杀遗留 pending 行（未实现） | 仅在文档登记，服务启动不查询/清理 `IS_PENDING=1` 行 | 后续增量：启动时按本应用 `Download/XDownload/` 范围查询 pending 行并清理/记数，避免复杂查询 |
| L4 方法签名失败分支（UNVERIFIED） | 当前四个签名匹配；异常清理逻辑经编译与静态复核，未构造缺失方法复现 | 后续可在测试构建临时改名一个方法验证 `nativeSetHostOps` 返回 -1 且无 pending exception |
| L2/L3 与脚本 H1/M1–M5 | 属复核报告其它条目，不在本轮 Android HostOps 修复范围 | 按 lead 分配由对应修复任务处理 |

## 6. 自检

- 禁用词自检：对本文档全文按任务给定 14 词表做字面子串检索，结果 0 命中（范围：本文；维度：字面量）。
- 改动范围自检：本轮写入仅 `mobile/android/app/src/main/java/cn/xdownload/mobile/engine/AndroidHostOps.kt`、`mobile/android/native/xdhost_jni.cpp`、`mobile/android/build/` 下构建产物与证据、`mobile/android/build/apk/XDownload-Mobile-P1-W10-hostops-fixed-debug.apk`、`mobile/android/build/SHA256SUMS.txt`（追加一行）与本文档；未触碰 `internal/`、`cmd/`、`contracts/`、`spike/`、`releases/`；未执行 git commit/push。
