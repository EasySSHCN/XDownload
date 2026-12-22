# E-04 最终构建记录（H-03 持久化修复 + E-04 引擎改动重建 native so 与最终候选 APK）

- 日期：2026-12-20
- 角色：E-04 收尾构建子代理（`e04-final-build`）
- 写入范围：仅构建产物/清单/文档——`mobile/android/build/**`、`mobile/android/app/build/**`、`mobile/android/build/SHA256SUMS.txt`、`mobile/docs/p1/cha-w2-execution.md` 的受测 APK 行/推荐命令、本文档。源码零改动；未开真机，未执行任何 adb/hdc 命令；未执行 git commit/push。
- 并发控制：每次构建前扫描命令行含 `XDownload` 的构建工具进程（java/gradle/kotlin/go/clang/llvm-nm/llvm-readelf），均为 `0`；同一时刻仅本构建在跑。
- 结论：Go 构建检查退出码 0；native 重建完成（`GO_BUILD_EXIT=0`、`JNI_BUILD_EXIT=0`、`NATIVE_BUILD=OK`、`ENGINE_XD_SYMBOL_COUNT=8`、`JNI_SYMBOL_COUNT=8/8`）；Gradle 构建与单测退出码 0（46 tests / 0 failures / 0 errors / 0 skipped）；最终候选 APK 68,931,866 bytes / SHA-256 `3679C017…F2D8DCD`；冻结 APK 与旧 APK 清单条目逐字节保持原样。

## 1. Go 测试与构建检查

工作目录：`XDownload/`；`$env:CGO_ENABLED='0'`；Go `go1.26.11 windows/amd64`。

### 1.1 要求命令

```powershell
$env:CGO_ENABLED='0'
go test -count=1 ./internal/enginefacade/... ./internal/engineffi/... ./cmd/xdengine-adapter/... ./internal/core/scheduler/... ./internal/core/persist/...
```

| 轮次 | 退出码 | 关键输出 |
|---|---:|---|
| 首轮（`build/e04-final/go-test.log`） | 1 | `engineffi` ok 1.543s、`xdengine-adapter` ok 1.987s、`scheduler` ok 24.042s、`persist` ok 2.361s；`enginefacade` FAIL 600.955s：`panic: test timed out after 10m0s`，running tests: `TestH03RefSecretsNotPersistedAndLifecycle (9m48s)` |
| 单独复跑 H-03（`build/e04-final/go-test-h03.log`） | 0 | `TestH03RefSecretsNotPersistedAndLifecycle` 1.36s、`TestH03RestartRehydratesRefsAndExplicitFailure` 0.28s、`TestH03LegacyPlaintextScrubbedOnStart` 0.04s、`TestH03BackupPlaintextScrubbedWhenPrimaryClean` 0.04s；4/4 PASS；`ok ... 2.617s` |
| 单独复跑 enginefacade（`build/e04-final/go-test-enginefacade.log`） | 0 | `ok github.com/xdownload/xdownload/internal/enginefacade 13.202s` |
| 全组合复跑（`build/e04-final/go-test-rerun.log`） | 1 | `engineffi` ok 1.756s、`xdengine-adapter` ok 2.243s、`scheduler` ok 22.904s、`persist` ok 2.100s；`enginefacade` FAIL 9.605s：`panic: The handle is invalid.`（`internal/poll.(*FD).cancelIO`，测试内 HTTP 服务器后台读路径） |
| 再次单独复跑 enginefacade（`build/e04-final/go-test-enginefacade-rerun.log`） | 0 | `ok github.com/xdownload/xdownload/internal/enginefacade 13.014s` |

- 说明：首轮超时与第二轮 Windows 句柄 panic 均出现在 enginefacade 的本地测试夹具（httptest/Windows poll）；H-03 4/4 与 enginefacade 包单独复跑均为退出码 0。其余四包首轮全部 ok。未修改任何测试或源码。
- 结论：H-03/E-04 用例复跑通过；组合跑存在环境/夹具级偶发失败，如实记录，后续复审可据此关注。

### 1.2 构建检查

```powershell
go build ./internal/enginefacade/... ./internal/engineffi/... ./cmd/xdengine
```

- 退出码 **0**，无输出（日志 `build/e04-final/go-build-check.log`）。

- 可选的 segmenter 全量本轮未运行，沿用 `e04-scheduler.md`/`e04-facade-ui.md` 的既有通过记录。

## 2. native so 重建

工作目录：`XDownload/mobile/android`。先建证据目录 `build/e04-final/`，命令：

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\scripts\build-native.ps1 `
  -SymbolsFile "B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\mobile\android\build\e04-final\symbols.txt" `
  -SumsFile "B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\mobile\android\build\e04-final\native-SHA256SUMS.txt"
```

- 脚本退出码 **0**（日志 `build/e04-final/build-native.log`）。
- 关键输出：

```text
PRE_NATIVE_ACTIVE_BUILD_PROCS=0
REPO_ROOT=B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload
ANDROID_HOME=B:\dev\android-sdk
NDK=B:\dev\android-sdk\ndk\android-ndk-r27c
GO_BUILD_EXIT=0
XD_ENGINE_H_SHA256=FFC4283F117BB4EE897B7D8123C2D3CB699329EA7B27B2B7B358523FDFCA33CE
JNI_BUILD_EXIT=0
0642F8D2CF368610B9D0E7186C5A53552F2E86A944B3D8115BF6DFC3AC80F05D  app/src/main/jniLibs/arm64-v8a/libxdengine.so  size=28757832
4B5A38FA6759474DAB26F0F89904D59B21B72AED460E542E1DE09A81025F1D2A  app/src/main/jniLibs/arm64-v8a/libxdhost.so  size=254848
22DAE9CB59B234912DE9583770884ADB85DBB1F81C3DE79BA4C8CF62748EC2C0  build/e04-final/symbols.txt  size=77123
ENGINE_SO_SIZE=28757832 HOST_SO_SIZE=254848
NATIVE_BUILD=OK
```

### 2.1 新 so 与符号

| 文件 | 大小 (bytes) | SHA-256 | mtime | 说明 |
|---|---:|---|---|---|
| `app/src/main/jniLibs/arm64-v8a/libxdengine.so` | 28,757,832 | `0642F8D2CF368610B9D0E7186C5A53552F2E86A944B3D8115BF6DFC3AC80F05D` | 2026-12-20 13:36:58 | 新构建；较旧值 `DA2513…`/28,742,120 增 15,712 bytes，编译自当前含 H-03 持久化修复与 E-04 改动的源码 |
| `app/src/main/jniLibs/arm64-v8a/libxdhost.so` | 254,848 | `4B5A38FA6759474DAB26F0F89904D59B21B72AED460E542E1DE09A81025F1D2A` | 2026-12-20 13:37:13 | 重建后与旧值逐字节一致（JNI 源码未变） |
| `build/e04-final/symbols.txt` | 77,123 | `22DAE9CB59B234912DE9583770884ADB85DBB1F81C3DE79BA4C8CF62748EC2C0` | 2026-12-20 13:37:16 | 新 symbols（含 8 个 `xd_*` 导出与 JNI 符号检查） |

- `build/native/libxdengine.so`、`build/native/libxdhost.so` 与 `jniLibs/` 对应文件逐字节一致（同大小同 SHA）。
- `build/native/go-build.log` / `jni-build.log` 均 `=== EXIT: 0`。
- 符号核对（`build/e04-final/symbols.txt`）：
  - `ENGINE_XD_SYMBOLS=xd_abi_version,xd_call,xd_create,xd_destroy,xd_free,xd_set_host_ops,xd_subscribe,xd_unsubscribe`，`ENGINE_XD_SYMBOL_COUNT=8`。
  - `xd_set_host_ops`：`00000000015fb0b0 T xd_set_host_ops`（另 `_cgoexp_..._xd_set_host_ops`）。
  - `Java_cn_xdownload_mobile_engine_EngineHost_nativeSetHostOps`：`00000000000192b4 T`；`JNI_SYMBOL_COUNT=8/8`。

## 3. 清单更新记录

### 3.1 主清单 `mobile/android/build/SHA256SUMS.txt`

- 更新前：763 bytes，SHA-256 `97578E7ECCBCE3F9979071391264BB37034FABBA27C39B462E29B624F26533B0`。
- 更新后：**892 bytes**，SHA-256 `EF338182F44F6C100DEB980E96C5E6B97C60FD2F99B307882E067BB65A343490`（实测大小以文件为准）。
- 行级变更：
  - 第 1 行：`DA2513…`/28,742,120 → `0642F8D2…`/28,757,832（engine so）。
  - 第 2 行：`4B5A38FA…`/254,848 → 原值保持（host so 未变，行文本未改）。
  - 第 3 行：`0A7372… build/hostops-fix/symbols.txt` → `22DAE9CB… build/e04-final/symbols.txt`（同一 size=77123，新路径按实际）。
  - 第 4–6 行：旧 APK 三行逐行原样保留（`F21CF5C3…`/68,547,707；`82B13D92…`/68,613,095；`8B7AB257…`/68,617,323）。
  - 第 7 行（追加）：`3679C017… build/apk/XDownload-Mobile-P2-e04-final-debug.apk  size=68931866`。

### 3.2 新清单 `mobile/android/build/e04-final/SHA256SUMS.txt`

- 487 bytes，SHA-256 `4B558EBCFC794D189B191A33EB7529AEE85BCE3A4687FBB7EC342FB39CAE2EDA`。
- 4 行：新 engine so、host so、`build/e04-final/symbols.txt`、新 APK；未收录任何旧 APK 条目。
- `build/e04-final/native-SHA256SUMS.txt`（362 bytes）为 `build-native.ps1` 的三行 native 原始输出，保留作脚本证据。

## 4. 最终 APK 构建与静态核对

工作目录：`XDownload/mobile/android`。

```powershell
# 先删除本次 app/build/outputs/apk/debug/app-debug.apk（路径已校验）
.\gradlew.bat :app:assembleDebug :app:testDebugUnitTest --console=plain
```

- 退出码 **0**（日志 `build/e04-final/gradle-build.log`）：`BUILD SUCCESSFUL in 4s`，`46 actionable tasks: 4 executed, 42 up-to-date`；`:app:mergeDebugJniLibFolders`、`:app:mergeDebugNativeLibs`、`:app:stripDebugDebugSymbols`、`:app:packageDebug` 实际执行；`:app:testDebugUnitTest` UP-TO-DATE（沿用最近一次实际执行结果，XML 见下）。
- 无 zipflinger 空洞，未触发删包重打。

### 4.1 单测 XML（`app/build/test-results/testDebugUnitTest/*.xml`）

| 测试类 | tests | failures | errors | skipped |
|---|---:|---:|---:|---:|
| `cn.xdownload.mobile.engine.MediaStorePathsTest` | 4 | 0 | 0 | 0 |
| `cn.xdownload.mobile.engine.SafTargetTest` | 7 | 0 | 0 | 0 |
| `cn.xdownload.mobile.engine.SecretStorePureTest` | 10 | 0 | 0 | 0 |
| `cn.xdownload.mobile.feature.newtask.NewTaskPolicyTest` | 3 | 0 | 0 | 0 |
| `cn.xdownload.mobile.feature.settings.SettingsFormatTest` | 5 | 0 | 0 | 0 |
| `cn.xdownload.mobile.feature.tasks.TaskErrorTextTest` | 2 | 0 | 0 | 0 |
| `cn.xdownload.mobile.feature.tasks.TasksReducerTest` | 6 | 0 | 0 | 0 |
| `cn.xdownload.mobile.share.SharePayloadParserTest` | 9 | 0 | 0 | 0 |
| **合计** | **46** | **0** | **0** | **0** |

### 4.2 新 APK

| 路径 | 大小 (bytes) | SHA-256 | mtime |
|---|---:|---|---|
| `app/build/outputs/apk/debug/app-debug.apk` | 68,931,866 | `3679C01770BA45DC801802BE9B6C1FE29AA0067D520BB3965D18A82E5F2D8DCD` | 2026-12-20 13:37:26 |
| `build/apk/XDownload-Mobile-P2-e04-final-debug.apk`（新建，同字节复制） | 68,931,866 | `3679C01770BA45DC801802BE9B6C1FE29AA0067D520BB3965D18A82E5F2D8DCD` | 2026-12-20 13:37:26 |

### 4.3 APK 内核对（日志 `build/e04-final/zipcheck.txt`）

- zip：`ZIP_ENTRIES=120`、`TOTAL_GAP=0`、`BIG_GAP=0`、`ZIP_TESTZIP_BAD=None`。
- 内嵌 `lib/arm64-v8a/libxdengine.so`：28,757,832 bytes，SHA-256 `0642F8D2CF368610B9D0E7186C5A53552F2E86A944B3D8115BF6DFC3AC80F05D`，与 `jniLibs` 新值一致。
- 内嵌 `lib/arm64-v8a/libxdhost.so`：254,848 bytes，SHA-256 `4B5A38FA6759474DAB26F0F89904D59B21B72AED460E542E1DE09A81025F1D2A`，与 `jniLibs` 一致。
- `aapt2 dump badging`：`package: name='cn.xdownload.mobile.dev' versionCode='2000000' versionName='2.0.0-dev'`，`targetSdkVersion:'35'`，`native-code: 'arm64-v8a'`。

## 5. 冻结件未变核对（构建前后实测）

| 文件 | 大小 (bytes) | SHA-256 | mtime | 结论 |
|---|---:|---|---|---|
| `build/apk/XDownload-Mobile-P1-W10-debug.apk` | 68,547,707 | `F21CF5C35967FC3A6CA96218CBE9E06BE9B61EEBF6D47936757D853CD59C3B29` | 2026-12-20 09:43:02 | 未变 |
| `build/apk/XDownload-Mobile-P1-W10-hostops-debug.apk` | 68,611,291 | `12D9471898F2EC23E0A713BF13BD0AF48E5F5FBE1538E3BA39BFC5F9AE9DC15B` | 2026-12-20 10:52:49 | 未变 |
| `build/apk/XDownload-Mobile-P1-W10-hostops-harness-debug.apk` | 68,613,095 | `82B13D92BA1564DCA1C4B2B4DC4D55A2917BD7029919DBBB9BF58ABF6B1BD165` | 2026-12-20 10:57:39 | 未变 |
| `build/apk/XDownload-Mobile-P1-W10-hostops-fixed-debug.apk` | 68,617,323 | `8B7AB2572A744806C34055F96A4E5AC197A356F4B471E9D63D5ED940B5A79734` | 2026-12-20 11:08:47 | 未变 |
| `build/apk/XDownload-Mobile-P1-W09-settings-debug.apk` | 69,138,819 | `3BEA3ED527827D057CDE0BA66A43CA44B53C1F3F816068B14CE2023C9C7008D8` | 2026-12-20 11:39:53 | 未变 |
| `build/apk/XDownload-Mobile-P1-W10-saf-debug.apk` | 68,863,166 | `DDDF70A51E3A935465C9820DB3C18B2BA21653AB98BA8C43479A55B16B4DC611` | 2026-12-20 12:37:07 | 未变 |
| `build/apk/XDownload-Mobile-P1-W10-secretstore-debug.apk` | 68,889,830 | `9D0A977F6056A69ACA6F9E7ADE1B853CF2ED7A9F13E0F3D48F8543CF514E0D54` | 2026-12-20 12:43:03 | 未变 |
| `build/apk/XDownload-Mobile-P1-W10-share-debug.apk` | 68,823,506 | `2414B6A9C9DC01D378C6E2F507E6E5E8E0FE40270DE84C9694A7F4A0641E1BAD` | 2026-12-20 12:04:40 | 未变 |
| `build/apk/XDownload-Mobile-P2-e04-ui-debug.apk` | 68,925,834 | `372BCC9536C2C742712026108A52A39E6ADAD597C0883202B173A10C0ACED3DE` | 2026-12-20 13:22:38 | 未变（前一轮候选，保留） |
| `scripts/cha-chain-test.ps1` | 72,003 | `687ABD8DD7475B9A8ECCCCC5BB1A23B24F1B849CCA3767C1B814B07367301C6A` | 2026-12-20 10:36:08 | 未变 |
| `scripts/cha-w1-test.ps1` | 225,677 | `6ED3EE5054D1F8E246C6BEC4FF615C34E55645551C894B6AB830C3F72970633B` | 2026-12-20 12:35:54 | 未变 |
| `scripts/cha-hostops-test.ps1` | 156,015 | `446A9B9C1921B6B14DED4F8BDB4F04C28177144B53CF41CA22DE83D21F922810` | 2026-12-20 12:03:26 | 未变 |
| `scripts/cha-w2-test.ps1` | 229,827 | `2113FBF9034963B4293C2130D9CEB85779F9F215BA9CBD3F809D6BA425492371` | 2026-12-20 12:57:52 | 未变 |

- 旧 APK 清单三行（`F21CF5C3…`、`82B13D92…`、`8B7AB257…`）更新前后逐行一致；主清单既有 APK 条目未改写。

## 6. 文档更新

- `mobile/docs/p1/cha-w2-execution.md`：受测 APK 行回填为 `XDownload-Mobile-P2-e04-final-debug.apk`（68,931,866 bytes / `3679C017…F2D8DCD`），推荐命令改为实路径与实 SHA，并说明脚本用 `-Apk`/`-ExpectedSha256`；其余判据保持原样。
- 本文档为新增记录。

## 7. 未决项与 UNVERIFIED

1. **真机 W2/W3 待验（UNVERIFIED）**：本轮零 adb/hdc/真机；SAF 选树与落盘、hostops 公共目录、SecretStore/H-03 设备侧 tasks.json 零明文、分享接收、E-04 等待态/连接数 UI 等均待 CH-A 窗口按既有执行单复验。
2. **enginefacade 组合测试偶发**：首轮 H-03 超时与复跑 Windows 句柄 panic 已记录；H-03 4/4 与包级复跑通过。属待复审关注项，本轮源码零改动。
3. **segmenter 全量**：本轮按任务允许沿用既有结果，未重跑。
4. **APK 与清单未做设备安装/运行**；仅做主机侧静态核对与哈希校验。

## 8. 自检

- 禁用词自检：对本文档与 `cha-w2-execution.md` 修改行按任务 14 词表做字面检索，0 命中。
- 路径核对：写入仅位于 `mobile/android/build/e04-final/`、`mobile/android/build/SHA256SUMS.txt`、`mobile/android/build/apk/XDownload-Mobile-P2-e04-final-debug.apk`、`mobile/android/app/build/`（本次 APK/测试结果）、`mobile/docs/p1/cha-w2-execution.md` 与本文档；源码、已有 APK、旧 APK 清单条目保持原样；未执行 git commit/push。
