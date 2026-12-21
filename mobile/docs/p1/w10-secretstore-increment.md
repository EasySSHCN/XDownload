# W-10 加密 SecretStore 增量（Android Keystore AES-256/GCM + resolveSecret 接线 + debug 注入探针）

- 日期：2026-12-20
- 范围：仅 `mobile/android/` 源码、构建产物与本文档；`internal/`、`cmd/`、`mobile/contracts/`、`releases/` 零改动。未开真机/模拟器，未执行任何 adb/hdc 设备命令。
- 冻结件保护：`build/apk/` 既有 7 个 APK、`build/SHA256SUMS.txt`、`scripts/cha-chain-test.ps1`、`scripts/cha-hostops-test.ps1`、`scripts/cha-w1-test.ps1` 全程未触碰；native 未重建（`native/xdhost_jni.cpp` 未改动，`app/src/main/jniLibs/` 两个 so 的哈希与 mtime 与构建前一致）。
- 结论：`InMemorySecretStore` 占位已删除；新增 `AndroidSecretStore`（Android Keystore 不可导出 AES-256/GCM 密钥 alias `xd_secret_v1`，SharedPreferences 只存 `v1:<B64(IV)>:<B64(ciphertext)>` 信封）；`AndroidHostOps.resolveSecret` 改为查该存储并沿用 JNI 返回码语义；MainActivity 新增 debug-only `xdSecretRef` / `xdSecretValue` / `xdSecretDelete` 注入探针；JVM 纯逻辑单测 +10（全套 42 条全过）；Gradle 最终退出码 0；新候选 APK `build/apk/XDownload-Mobile-P1-W10-secretstore-debug.apk`（68,889,830 bytes，SHA-256 `9D0A977F6056A69ACA6F9E7ADE1B853CF2ED7A9F13E0F3D48F8543CF514E0D54`）。Keystore 生成/解密与端到端行为为 UNVERIFIED（§6）。

## 1. 文件清单（行数）

| 文件 | 行数 | 变更 |
|---|---:|---|
| `mobile/android/app/src/main/java/cn/xdownload/mobile/engine/AndroidSecretStore.kt` | 459 | **新增**：`AndroidSecretStore`（put/get/remove/list）、`SecretStoreException`（显式错误码）、`SecretStoreRules`（ref/key/value 纯规则）、`SecretEnvelope` 与 `SecretEnvelopeResult`（信封编解码，纯函数） |
| `mobile/android/app/src/main/java/cn/xdownload/mobile/engine/AndroidHostOps.kt` | 770 | **修改**（原 753）：构造函数追加默认参数 `secretStore: AndroidSecretStore = AndroidSecretStore(context)`；`resolveSecret(ref, key)` 改查加密存储并校验 key/ref；删除 `InMemorySecretStore` 占位（-20 行） |
| `mobile/android/app/src/main/java/cn/xdownload/mobile/MainActivity.kt` | 622 | **修改**（原 495）：新增 debug-only `maybeHandleSecretProbe`、`runSecretProbe`、`rawIntentExtra`、`sanitizeProbeField`、`appendSecretProbeLog` 与 4 个常量；`onCreate`（`savedInstanceState == null`）与 `onNewIntent` 的 debug 分支各补一处调用；已有 `xdPickSaf`、`xdP1Url` 入口保持原样 |
| `mobile/android/app/src/test/java/cn/xdownload/mobile/engine/SecretStorePureTest.kt` | 194 | **新增**：10 条 JVM 单测（信封往返/布局/损坏/版本、ref 校验、key 白名单、value UTF-8 字节上限、NUL、空值） |
| `mobile/android/app/src/main/java/cn/xdownload/mobile/engine/EngineService.kt` | 445 | 未改动（只读核对：`AndroidHostOps(this, workDir)` 走默认参数构造 `AndroidSecretStore(context)`；`onDestroy` 在 `nativeDestroy` 返回后 `hostOps?.close()`） |
| `mobile/android/native/xdhost_jni.cpp` | 645 | 未改动（只读核对：`HostResolveSecret` 的 null→1、UTF-8 长度超 `out_len-1`→3、JNI 异常→4；`out_len=8192` 来自 Go `HostSecretMaxBytes`） |
| `mobile/android/app/build.gradle.kts` | — | 本轮零修改；未新增依赖 |
| `mobile/android/build/apk/XDownload-Mobile-P1-W10-secretstore-debug.apk` | — | **新增候选 APK**（68,889,830 bytes，SHA-256 `9D0A977F…514E0D54`） |
| `mobile/android/build/secretstore/SHA256SUMS.txt` | 1 行 / 138 bytes | **新增清单**（仅登记本轮候选 APK；SHA-256 `64EFE049777308D3E4418FCEECDE60C706C26384F1C10988B238EF1B1774BA0D`） |
| `mobile/android/build/secretstore/gradle-round1.log`、`gradle-round2.log`、`gradle-final.log` | — | 构建日志（round1 为测试断言自身错误，见 §4） |
| `mobile/docs/p1/w10-secretstore-increment.md` | 本文件 | **新增** |

## 2. 实现

### 2.1 AndroidSecretStore（`engine/AndroidSecretStore.kt`）

- **密钥**：provider `AndroidKeyStore`，alias `xd_secret_v1`；`KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore")`，`KeyGenParameterSpec.Builder(alias, PURPOSE_ENCRYPT or PURPOSE_DECRYPT)` + `setBlockModes(BLOCK_MODE_GCM)` + `setEncryptionPaddings(ENCRYPTION_PADDING_NONE)` + `setKeySize(256)` + `setRandomizedEncryptionRequired(true)`。`put` 路径 alias 缺失时生成，已存在则复用；`get` 路径只取现有 alias，缺失抛 `KEY_UNAVAILABLE`（不自动生成新 key，避免把损坏/失效误当成功）。密钥材料由 Keystore 持有，不可导出。
- **加密**：`Cipher.getInstance("AES/GCM/NoPadding")`，`init(ENCRYPT_MODE, key)` 不传 IV，由 Keystore 生成随机 12 字节 IV，`cipher.iv` 取出写入信封；GCM tag 128 bit（16 字节），`doFinal` 输出含 tag 的密文。
- **解密**：`init(DECRYPT_MODE, key, GCMParameterSpec(128, iv))` + `doFinal(ciphertext)`；AEAD tag 失败、密钥失效、Provider 异常等均抛 `DECRYPT_FAILED`。
- **持久化**：SharedPreferences 文件 `xd_secret_store`，条目 key 为 `secret.<ref>`，值仅为信封字符串 `v1:<Base64(IV)>:<Base64(ciphertext)>`；明文 value 不落盘。写入用 `commit()` 并检查返回值（false → `STORAGE_WRITE_FAILED`）。`list()` 只返回 `secret.` 前缀下通过 ref 校验的名字（按字典序）。
- **错误模型**：所有失败抛 `SecretStoreException(code, message, cause)`；损坏/解密失败/Keystore 错误不返回 null、不静默回退内存、字段值不入日志；`get` 仅在 prefs 无该条目时返回 null（对应“找不到”）。
- **线程安全**：`put` / `get` / `remove` / `list` 全部 `synchronized(lock)`（每实例一把锁）；`AndroidHostOps.resolveSecret` 由引擎线程经 JNI 调用时同样受锁保护。
- **跨进程**：`EngineService` 运行在 `:engine` 进程，debug 探针在 UI 进程；`getSharedPreferences(PREFS_NAME, MODE_PRIVATE or MODE_MULTI_PROCESS)` 让 AOSP `SharedPreferencesImpl` 每次获取时按文件 stat 判断并 reload 其它进程的提交；两进程共享同一 app 的 Keystore alias。该机制为 UNVERIFIED（§6）。
- **日志**：`XdSecretStore` 只输出 ref、明文字节数、信封长度、错误码与异常类名；不输出 value、不输出任何密钥/IV/密文细节。

### 2.2 校验规则（`SecretStoreRules`）

| 项 | 规则 |
|---|---|
| ref | 长度 1..128，正则 `^[A-Za-z0-9._-]{1,128}$`（非空；仅 ASCII 字母、数字、点、下划线、连字符） |
| key | 只接受 `"headers"` 与 `"proxy"`（与 `internal/enginefacade/hostops.go` 的 `HostKeyHeaders` / `HostKeyProxy` 一致） |
| value | UTF-8 字节数 ≤ 65536（64 KiB）；含 NUL 判 `INVALID_VALUE`；空串允许（Go 将其视为无 headers / 无 proxy） |
| 信封 | 三段 `v1:<ivB64>:<ctB64>`；标准 Base64 严格解码；IV 必须 12 字节；密文长度 16..(65536+16) 字节；tag 不是 `v1` 时：`v<数字>` 判 `UNSUPPORTED_ENVELOPE_VERSION`，其它判 `CORRUPT_ENVELOPE` |

### 2.3 ref 与 key 语义（依据 Go 源码）

`internal/enginefacade/hostops.go`：

- `HostOps.ResolveSecret(ref, key)` 注释：`ref+key` 选出密钥；key `"headers"` 的值为 HTTP headers 的 JSON 对象字符串，key `"proxy"` 的值为 proxy URL 字符串。
- `resolveTaskSecrets(headersRef, proxyRef)`：`headersRef != ""` → `ResolveSecret(headersRef, HostKeyHeaders)`，返回值交 `parseHeadersSecret`（空串或 `null` 视为无 headers，否则须为 JSON 字符串 map 且头名/头值合法）；`proxyRef != ""` → `ResolveSecret(proxyRef, HostKeyProxy)`，返回值 trim 后为空或须通过 `validProxySecret`（http/https/socks5/socks5h 且 host 非空）。
- **结论：ref 就是任务里的 `headersRef`/`proxyRef` 字符串本身，是存储主键；key 只是用途判别（`"headers"` | `"proxy"`），不参与存储键。** `AndroidHostOps.resolveSecret` 先用 `SecretStoreRules.isValidKey` 检查 key，再用 ref 调 `AndroidSecretStore.get(ref)`。同一 ref 名对应同一份存储值；若把 headers ref 复用为 proxyRef，会取到同一字符串并由 Go 的形状校验判 `E_INVALID`。
- 找不到（prefs 无该 ref）→ `get` 返回 null → `resolveSecret` 返回 null → JNI `rc=1` → Go `E_NOT_FOUND`。
- 长度：存储上限 64 KiB；JNI `HostResolveSecret` 用 `value.size() + 1 > out_len`（`out_len = 8192`）判 `rc=3` → Go `E_LIMIT`。因此 8192..65536 字节的值可写入并在 debug 探针中读回成功，但走引擎 `resolve_secret` 时返回 3；≤8191 字节正常 `rc=0`。
- `InMemorySecretStore` 已删除（APK dex 检索 `InMemorySecretStore` 0 命中），不存在内存 fallback。

### 2.4 返回码 / 错误码对照

| `SecretStoreException.Code` | 触发点 | `resolveSecret` 行为 | JNI `rc` | Go 侧 |
|---|---|---|---|---|
| `INVALID_REF` | put/get/remove 时 ref 校验失败 | 抛异常 | 4 | `E_INTERNAL` |
| `UNSUPPORTED_KEY` | resolveSecret 的 key 非 headers/proxy | 抛异常 | 4 | `E_INTERNAL` |
| `INVALID_VALUE` | value 含 NUL | put 抛异常（探针记录 code） | — | — |
| `VALUE_TOO_LARGE` | value UTF-8 > 65536 字节 | put 抛异常（探针记录 code） | — | — |
| `KEYSTORE_UNAVAILABLE` | Keystore 加载/取键/生成失败 | 抛异常 | 4 | `E_INTERNAL` |
| `KEY_UNAVAILABLE` | get 时 alias 不存在 | 抛异常 | 4 | `E_INTERNAL` |
| `ENCRYPT_FAILED` | put 加密失败 | 抛异常 | — | — |
| `DECRYPT_FAILED` | GCM tag 校验失败/密钥失效/解密异常 | 抛异常 | 4 | `E_INTERNAL` |
| `CORRUPT_ENVELOPE` | 信封格式、Base64、IV 长度、密文长度或 UTF-8 明文损坏 | 抛异常 | 4 | `E_INTERNAL` |
| `UNSUPPORTED_ENVELOPE_VERSION` | 信封 tag 为 `v<数字>` 且非 `v1` | 抛异常 | 4 | `E_INTERNAL` |
| `STORAGE_READ_FAILED` | prefs 读取/列举异常 | 抛异常 | 4 | `E_INTERNAL` |
| `STORAGE_WRITE_FAILED` | prefs 写入异常或 `commit()` 返回 false | put/remove 抛异常 | — | — |

- JNI 既有语义保持：Kotlin 返回 null → `rc=1`；值超 `out_len-1` → `rc=3`；Kotlin 抛异常 → JNI `ExceptionClear()` 后 `rc=4`。`rc=2`（permission）本轮未新增使用路径。
- Go `mapHostErr("resolve_secret(headers)", err, ErrStoragePermission)` 对携带契约码的 `*Error` 原样返回；C 适配器把 `rc=4` 映射为 `E_INTERNAL`、`rc=1` 映射为 `E_NOT_FOUND`、`rc=3` 映射为 `E_LIMIT`（`cmd/xdengine/main.go` 只读核对）。

### 2.5 AndroidHostOps 改动

- 构造函数：`class AndroidHostOps(context, workDir = File(..., "downloads"), secretStore: AndroidSecretStore = AndroidSecretStore(context))`；`EngineService` 现有调用 `AndroidHostOps(this, workDir)` 原样编译。
- `resolveSecret(ref, key): String?`：key 非法 → `UNSUPPORTED_KEY`；ref 非法 → `INVALID_REF`；`secretStore.get(ref)` 的 `SecretStoreException` 原样抛出（JNI 4）；null → 返回 null（JNI 1）；成功 → 记 `resolveSecret ok key=… ref=… bytes=…` 并返回原值。
- 删除 `object InMemorySecretStore`；其它 `openWrite/closeFile/deleteEntry` 逻辑与 SAF/MediaStore 分支未改动。

### 2.6 debug-only 测试注入入口（MainActivity）

- 入口：`BuildConfig.DEBUG` 守卫；`onCreate`（`savedInstanceState == null`）与 `onNewIntent` 均调用 `maybeHandleSecretProbe(intent)`；Intent 未带 `xdSecretRef` 时立即返回（普通启动零副作用）。已有 `xdPickSaf`、`xdP1Url` 逻辑保持原样。
- extras：
  - `xdSecretRef`（String，触发条件）：ref 名；
  - `xdSecretValue`（String）：存在则 `put(ref, value)`，随后 `get(ref)` 读回比对；
  - `xdSecretDelete`（Boolean `true` 或 String `"true"`，可选）：存在则 `remove(ref)`，随后 `get(ref)` 确认已不存在；与 `xdSecretValue` 同时出现时 remove 优先。
  - 仅带 ref 时执行 `get(ref)` 探针。`xdSecretValue` 存在但类型不是 String 时记 `code=VALUE_NOT_STRING`。
- 线程：`Thread("xd-secret-probe")` 执行 Keystore/SharedPreferences 操作，不占主线程。
- 日志：追加写 `filesDir/secretstore-probe.log`（UTF-8，每行 key=value，写后关闭）：
  ```text
  time=<epochMs> op=<put|remove|get> result=<ok|fail> code=<Code|-> ref=<safeName> ref_len=<n> value_len=<utf8Bytes|-1> readback=<match|mismatch|present|absent|missing|none> [removed=<true|false>]
  ```
  - 只记录 ref 名（非安全字符替换为 `_`，截断到 160 字符）、ref 原始长度、value 的 UTF-8 字节数；value 明文不入日志文件、不入 Logcat。
  - 结果判定：put 读回与写入相等 → `result=ok readback=match`；remove 后 get 为 null → `result=ok readback=absent`；异常 → `result=fail code=<SecretStoreException.Code 或 UNEXPECTED_<类名>>`。
- 示例（仅文档说明，本轮未执行任何 adb/hdc 命令；未来窗口使用测试占位值，非真实密钥/口令）：
  ```text
  adb -s <SERIAL> shell am start -n cn.xdownload.mobile.dev/cn.xdownload.mobile.MainActivity \
    --es xdSecretRef probe-headers --es xdSecretValue '{"X-Probe":"test"}'
  adb -s <SERIAL> shell am start -n cn.xdownload.mobile.dev/cn.xdownload.mobile.MainActivity \
    --es xdSecretRef probe-headers --ez xdSecretDelete true
  adb -s <SERIAL> shell run-as cn.xdownload.mobile.dev cat files/secretstore-probe.log
  ```
- Release 构建：`if (!BuildConfig.DEBUG) return`，无新增组件/权限/Manifest 改动。

## 3. JVM 单测（`SecretStorePureTest`，10 条）

纯逻辑（Android Keystore 路径不在 JVM 单测内）：

| 用例 | 覆盖 |
|---|---|
| `envelopeRoundTrip` | `encode`→`decode` 版本、IV、密文逐字节一致 |
| `envelopeLayoutIsVersionBase64IvBase64Ciphertext` | 编码布局与手工 Base64 对照，三段可拆 |
| `emptyPlaintextIsOnlyTheTagAndIsAccepted` | 空明文=仅 16 字节 tag，可解码 |
| `corruptedOrMalformedEnvelopesAreRejected` | 18 种损坏输入（null、空串、段数错、坏版本、坏 Base64、空/短/长 IV、15 字节密文、空白、尾随字符等）均报 `CORRUPT_ENVELOPE` |
| `unknownVersionTagIsReportedSeparately` | `v2`/`v10` 报 `UNSUPPORTED_ENVELOPE_VERSION`，`vx` 报 `CORRUPT_ENVELOPE` |
| `ciphertextLengthBounds` | 密文上界 65552 字节可解码，65553 判损坏 |
| `refValidation` | 6 个合法边界（含 128 字符上限、点/下划线/连字符）与 20 个非法样例（空、129 字符、空格、斜杠、冒号、@、+、换行、NUL、中文、非 ASCII 等） |
| `onlyHeadersAndProxyKeysAreAccepted` | 仅 `headers`/`proxy` 合法 |
| `valueLimitIsMeasuredInUtf8Bytes` | 65536 字节 ASCII 合法、65537 失败；`中`×21845=65535 合法、×21846=65538 判 `VALUE_TOO_LARGE` |
| `emptyValueIsAllowedAndNulIsRejected` | 空值合法；含 NUL 判 `INVALID_VALUE` |

全套结果（`app/build/test-results/testDebugUnitTest/*.xml`，均 skipped=0 failures=0 errors=0）：

| 测试类 | tests |
|---|---:|
| `cn.xdownload.mobile.engine.SecretStorePureTest`（本轮新增） | 10 |
| `cn.xdownload.mobile.engine.MediaStorePathsTest` | 4 |
| `cn.xdownload.mobile.engine.SafTargetTest` | 7 |
| `cn.xdownload.mobile.feature.settings.SettingsFormatTest` | 4 |
| `cn.xdownload.mobile.feature.tasks.TaskErrorTextTest` | 2 |
| `cn.xdownload.mobile.feature.tasks.TasksReducerTest` | 6 |
| `cn.xdownload.mobile.share.SharePayloadParserTest` | 9 |
| 合计 | 42 |

## 4. 构建与验证

环境：Windows x64；工作目录 `XDownload/mobile/android`。每次构建前按命令行含 `XDownload` 且含 `gradlew|GradleWrapperMain|GradleMain|assembleDebug|testDebugUnitTest` 过滤进程，结果均为 `PRE_BUILD_ACTIVE_XDOWNLOAD_BUILDS=0`（空闲 Gradle/Kotlin daemon 未计入执行中的构建）。

### 4.1 构建轮次

命令（日志在 `build/secretstore/`）：

```powershell
.\gradlew.bat :app:assembleDebug :app:testDebugUnitTest --console=plain
```

| 轮次 | 日志 | 退出码 | 结果 / 原因 |
|---|---|---:|---|
| round1 | `build/secretstore/gradle-round1.log` | 1 | `SecretStorePureTest > refValidation FAILED`：测试误把合法 ref `secret.ref`（点属于允许字符）列入非法样例；`42 tests completed, 1 failed`。另出现 6 条 `Bundle.get` deprecated 编译告警（MainActivity 探针）。属测试断言错误与告警，随后修正。 |
| round2 | `build/secretstore/gradle-round2.log` | 0 | 修正测试样例（删除 `secret.ref`，补 `ref:name`、`ref .x`），MainActivity 改用 `@Suppress("DEPRECATION")` 的 `rawIntentExtra` 读取 extra；`BUILD SUCCESSFUL in 10s`，`46 actionable tasks: 8 executed, 38 up-to-date`，无编译告警；APK 68,889,830 bytes、SHA-256 `561DC32E…83C1270`（中间产物，已被 final 取代）。 |
| final | `build/secretstore/gradle-final.log` | 0 | 修正 MainActivity 注释措辞后，仅删除本次构建的 `app/build/outputs/apk/debug/app-debug.apk` 再跑；`BUILD SUCCESSFUL in 13s`，`46 actionable tasks: 7 executed, 39 up-to-date`；日志无 `w:`/`e:` 行；`compileDebugKotlin`、`testDebugUnitTest`、`packageDebug`、`assembleDebug` 均实际执行。 |

### 4.2 最终 APK 与清单

| 路径 | 大小 (bytes) | SHA-256 |
|---|---:|---|
| `mobile/android/app/build/outputs/apk/debug/app-debug.apk` | 68,889,830 | `9D0A977F6056A69ACA6F9E7ADE1B853CF2ED7A9F13E0F3D48F8543CF514E0D54` |
| `mobile/android/build/apk/XDownload-Mobile-P1-W10-secretstore-debug.apk`（与 app-debug 同字节复制，**新文件**） | 68,889,830 | `9D0A977F6056A69ACA6F9E7ADE1B853CF2ED7A9F13E0F3D48F8543CF514E0D54` |
| `mobile/android/build/secretstore/SHA256SUMS.txt`（1 行 / 138 bytes，SHA-256 `64EFE049…1774BA0D`） | 138 | 登记上表候选 APK 一行（`size=68889830`） |

- zip 结构复核：120 个条目，`TOTAL_GAP=0`、`BIG_GAP=0`（final 构建前已删除本次 `app-debug.apk`，未出现 zipflinger 空洞，本轮无“删除重打”步骤）。
- APK 内 `lib/arm64-v8a/libxdengine.so`：28,742,120 bytes，SHA-256 `DA2513092569A773B714F40285D7E8483840E5D9BBF61D6A8E2E690C8302811D`；`lib/arm64-v8a/libxdhost.so`：254,848 bytes，SHA-256 `4B5A38FA6759474DAB26F0F89904D59B21B72AED460E542E1DE09A81025F1D2A`，与 `app/src/main/jniLibs/arm64-v8a/` 本地文件一致。
- APK dex 字符串检索：`xd_secret_v1`=1、`xd_secret_store`=1、`secretstore-probe.log`=1、`xdSecretRef`=1、`xdSecretDelete`=1、`InMemorySecretStore`=0。
- `javap` 复核：`AndroidHostOps.resolveSecret(java.lang.String, java.lang.String) -> java.lang.String` 签名保留；`AndroidSecretStore` 公共 API 为 `put(String,String)`、`get(String): String?`、`remove(String): boolean`、`list(): List<String>`。
- native 未重建：`native/xdhost_jni.cpp` 未改动；`jniLibs` 两个 so 的 mtime 仍为 2026-12-20 11:08:20 / 11:08:22。

### 4.3 冻结件未变复核（任务开始基线 = 任务结束）

| 文件 | 大小 (bytes) | SHA-256 | 结论 |
|---|---:|---|---|
| `build/apk/XDownload-Mobile-P1-W09-settings-debug.apk` | 69,138,819 | `3BEA3ED527827D057CDE0BA66A43CA44B53C1F3F816068B14CE2023C9C7008D8` | 未变 |
| `build/apk/XDownload-Mobile-P1-W10-debug.apk` | 68,547,707 | `F21CF5C35967FC3A6CA96218CBE9E06BE9B61EEBF6D47936757D853CD59C3B29` | 未变 |
| `build/apk/XDownload-Mobile-P1-W10-hostops-debug.apk` | 68,611,291 | `12D9471898F2EC23E0A713BF13BD0AF48E5F5FBE1538E3BA39BFC5F9AE9DC15B` | 未变 |
| `build/apk/XDownload-Mobile-P1-W10-hostops-fixed-debug.apk` | 68,617,323 | `8B7AB2572A744806C34055F96A4E5AC197A356F4B471E9D63D5ED940B5A79734` | 未变 |
| `build/apk/XDownload-Mobile-P1-W10-hostops-harness-debug.apk` | 68,613,095 | `82B13D92BA1564DCA1C4B2B4DC4D55A2917BD7029919DBBB9BF58ABF6B1BD165` | 未变 |
| `build/apk/XDownload-Mobile-P1-W10-saf-debug.apk` | 68,863,166 | `DDDF70A51E3A935465C9820DB3C18B2BA21653AB98BA8C43479A55B16B4DC611` | 未变 |
| `build/apk/XDownload-Mobile-P1-W10-share-debug.apk` | 68,823,506 | `2414B6A9C9DC01D378C6E2F507E6E5E8E0FE40270DE84C9694A7F4A0641E1BAD` | 未变 |
| `build/SHA256SUMS.txt` | 751 | `9BCA85F11755BE33221AD52FF8964B33409FC81CD60805B4614E4CAA33CACB7E` | 未变（mtime 仍为 2026-12-20 11:09:00） |
| `scripts/cha-chain-test.ps1` | 72,003 | `687ABD8DD7475B9A8ECCCCC5BB1A23B24F1B849CCA3767C1B814B07367301C6A` | 未变 |
| `scripts/cha-hostops-test.ps1` | 156,015 | `446A9B9C1921B6B14DED4F8BDB4F04C28177144B53CF41CA22DE83D21F922810` | 未变 |
| `scripts/cha-w1-test.ps1` | 225,677 | `6ED3EE5054D1F8E246C6BEC4FF615C34E55645551C894B6AB830C3F72970633B` | 未变 |

- 本轮仅新增 `build/apk/XDownload-Mobile-P1-W10-secretstore-debug.apk` 与 `build/secretstore/` 目录下三份日志及 `SHA256SUMS.txt`；既有 APK、清单与三个脚本的字节哈希与 mtime 均未变化。

## 5. 排除项与取舍依据

- **未改 JNI / native**：`HostResolveSecret` 已有 null→1、超长→3、异常→4 的映射，Kotlin 侧只需返回原值/null 或抛异常；重建 native 无额外收益，故 native 零改动、未重建。
- **未引入 `androidx.security:security-crypto`**：直接使用 Android Keystore + SharedPreferences，保持零新增依赖；其 `EncryptedSharedPreferences` 同样以 Keystore 为根信任，本轮自行封装信封便于 JVM 测试与显式错误码。
- **未保留内存 fallback**：按“真实加密存储为准、明文零落盘”的要求删除 `InMemorySecretStore`；默认无条目返回 `E_NOT_FOUND`，避免“本次成功、重启丢失”的不一致。
- **跨进程方案取舍**：探针在 UI 进程写、引擎在 `:engine` 进程读，故 SharedPreferences 同时带 `MODE_MULTI_PROCESS` 以触发 AOSP `SharedPreferencesImpl` 的 stat 重载检查；该 flag 自 API 23 起标为 deprecated 但 AOSP 实现保留重载逻辑，EMUI 实际表现待真机验证。备选“由 :engine 进程代写或独立文件+文件锁”未采用，保持探针在 MainActivity 内直接调用 SecretStore 的约定。
- **ref 字符集收窄**：Go 侧 `headersRef`/`proxyRef` 未校验字符，任意字符串均可传入；本存储要求 `[A-Za-z0-9._-]{1,128}`，含 `:`、`/`、空格、非 ASCII 等字符的 ref 在 `put` 阶段失败（探针 `result=fail code=INVALID_REF`），在 `resolveSecret` 阶段抛 `INVALID_REF`（JNI 4 / `E_INTERNAL`）。测试 ref 约定使用安全字符集。
- **value 两级上限**：存储上限 64 KiB（`SecretStoreRules.MAX_VALUE_BYTES`），引擎输出缓冲 8192（Go `HostSecretMaxBytes`）；8192..65536 字节的值可写入并读回，但引擎取用时按 JNI 3 → `E_LIMIT` 返回。未把存储上限压到 8191，保留通用性并在 §2.3 明示。
- **同 ref 共享存储**：`put(ref, value)` 接口只有 ref 维度的键，key 仅作用途判别；依据 Go 实际调用，headersRef 与 proxyRef 是任务的两个独立字段，正常不会同名；同名复用时由 Go 的形状校验判 `E_INVALID`。
- **debug 注入明文途径**：`am start --es` 的测试占位值会进入 Intent/shell 历史；仅 debug 构建存在该入口，测试值非真实密钥/口令，release 构建无该分支。
- **首轮/次轮 APK 作废**：round1 未产出最终包；round2 的 `561DC32E…` 中间 APK 被 final 覆盖（仅覆盖本轮新建的 `app-debug.apk` 与候选 APK），未触碰任何冻结件。

## 6. 未完成项 / UNVERIFIED

| 项 | 现状 | 后续 / 验证方式 |
|---|---|---|
| Android Keystore 生成/取用（UNVERIFIED） | `xd_secret_v1` alias 的 AES-256/GCM 密钥生成、`cipher.iv` 12 字节随机 IV、加解密只在主机侧编译通过；未在设备执行 | CH-A 窗口：debug 探针 put 后检查 `secretstore-probe.log` 的 `readback=match`；logcat 搜 `XdSecretStore` |
| SharedPreferences 只存密文（UNVERIFIED） | 代码路径写入 `secret.<ref>` 信封；未在设备上读取 `shared_prefs/xd_secret_store.xml` | 窗口内 `run-as cn.xdownload.mobile.dev cat shared_prefs/xd_secret_store.xml`，核对值仅为 `v1:` 开头信封且无明文占位值 |
| 跨进程 SharedPreferences 可见性（UNVERIFIED） | UI 进程写、`:engine` 进程读依赖 `MODE_MULTI_PROCESS` 重载；未在设备实测 | 窗口内先启动引擎进程再注入，触发 `headersRef` 任务核对 `resolveSecret ok`；若出现陈旧读取，改由 `:engine` 进程代写或独立文件方案 |
| 设备重启后解密（UNVERIFIED） | Keystore 密钥与 prefs 跨重启保留为 Android 平台语义；未实测 | 窗口内注入后 `am force-stop` 重开/重启设备再 get 探针 |
| 密钥失效处理（UNVERIFIED） | 删 alias/清 Keystore 后 `get` 预期 `KEY_UNAVAILABLE`/`DECRYPT_FAILED` → JNI 4；未构造 | 设备上清除应用数据或替换 alias 后验证 `resolveSecret` 报 `E_INTERNAL` 而非 `E_NOT_FOUND` |
| 信封损坏识别（UNVERIFIED，仅纯函数已测） | 纯逻辑单测覆盖 18 种坏信封；设备上编辑 prefs 注入坏信封未做 | 窗口内改 prefs 值为坏 Base64 后 get 探针应记 `code=CORRUPT_ENVELOPE` |
| `headersRef` / `proxyRef` 端到端（UNVERIFIED） | Go 侧解析/校验逻辑只读核对；Kotlin 侧未在真机注入验证头/代理生效 | 窗口内 debug 注入测试 headers JSON / proxy URL，`task.add` 带 `headersRef`/`proxyRef` 观察服务端收到的头或代理连接；验证 `resolveSecret` 返回码 |
| 超长值返回码 3（UNVERIFIED） | JNI `out_len=8192` 判定逻辑只读核对；未在设备注入 >8191 字节值 | 窗口内注入 ≥8192 字节测试值，`task.add` 预期 `E_LIMIT`（rc 3） |
| debug 探针实际执行（UNVERIFIED） | `maybeHandleSecretProbe` 只在 debug 构建编译进逻辑；未执行 am start | 窗口内按 §2.6 示例执行，读取 `files/secretstore-probe.log`；确认 `xdPickSaf`/`xdP1Url` 回归无影响 |
| 多线程并发 resolveSecret（UNVERIFIED） | 单实例 `synchronized`；JNI 附着线程并发调用未在设备压测 | 设备上并发多任务带 headersRef/proxyRef 触发 |

## 7. 自检

- 禁用词自检：对本文件与本轮新增/修改源文件（`AndroidSecretStore.kt`、`AndroidHostOps.kt`、`MainActivity.kt`、`SecretStorePureTest.kt`）按任务给定词表做字面子串检索（范围：上述 5 个文件；维度：字面量），0 命中。
- 未触碰：`internal/`、`cmd/`、`mobile/contracts/`、`releases/`、`native/xdhost_jni.cpp`、既有冻结 APK/清单/三个脚本均未改动；未执行 git commit/push；未运行 adb/hdc/模拟器/设备命令；native 未重建。
- 产物路径：新候选 APK 仅新增 `build/apk/XDownload-Mobile-P1-W10-secretstore-debug.apk`，新清单仅新增 `build/secretstore/SHA256SUMS.txt`。
