# XDownload Android 壳（Kotlin WebView）

壳只做三件事：拉起 Go 引擎（`--headless`）、等 RPC 端口就绪、用 WebView 加载引擎内置 WebUI。
UI / 下载逻辑全部在引擎里；壳不含任何业务代码。

## 目录

```
android-shell/
├── settings.gradle.kts / build.gradle.kts / gradle.properties
├── gradlew, gradlew.bat, gradle/wrapper/            # wrapper → Gradle 9.9.2（本机已缓存）
├── build-engine.ps1                                 # 一键：Go 引擎 → jniLibs（含 -checklinkname=0）
└── app/
    ├── build.gradle.kts                             # AGP 9.5.2 · compileSdk 35 · minSdk 26 · targetSdk 34
    └── src/main/
        ├── AndroidManifest.xml                      # INTERNET · networkSecurityConfig · extractNativeLibs=true
        ├── jniLibs/arm64-v8a/libxdengine.so         # Go 引擎（go build 产物，勿手改；22.6 MB）
        ├── java/cn/xdownload/mobile/MainActivity.kt
        └── res/
            ├── xml/network_security_config.xml     # 仅 127.0.0.1 放行明文，其余 HTTPS-only
            ├── values/{themes,colors,strings}.xml
            └── mipmap-xxxhdpi/ic_launcher.png
```

## 构建

```powershell
# 0) 每个新 pwsh 进程都要先设置环境
$env:ANDROID_HOME="$env:LOCALAPPDATA\Android\Sdk"; $env:ANDROID_SDK_ROOT=$env:ANDROID_HOME
$env:NDK_HOME="$env:ANDROID_HOME\ndk\android-ndk-r27c"; $env:JAVA_HOME="C:\Program Files\Java\jdk-21.0.9+10"
$env:PATH="$env:JAVA_HOME\bin;C:\go\bin;$env:PATH"

# 1) Go 引擎 → app\src\main\jniLibs\arm64-v8a\libxdengine.so（约 1-2 分钟首编）
.\build-engine.ps1

# 2) APK
.\gradlew.bat assembleDebug
# 产物：app\build\outputs\apk\debug\app-debug.apk
```

`build-engine.ps1` 等价于（在 `XDownload\XDownload` 仓库内）：

```powershell
$env:GOOS="android"; $env:GOARCH="arm64"; $env:CGO_ENABLED="0"
go build -trimpath -ldflags "-s -w -checklinkname=0" -o <jniLibs>\libxdengine.so .\cmd\XDownload
```

`-checklinkname=0` 必需：`github.com/wlynxg/anet`（anacrolix/torrent → go-libutp 依赖）的
`interface_android.go` 用 `//go:linkname zoneCache net.zoneCache`，Go 1.23+ 链接器默认拒绝
对标准库私有符号的 pull-linkname（报 `invalid reference to net.zoneCache`）。

## 运行时要点

| 项 | 决策 |
|---|---|
| 引擎可执行位置 | `applicationInfo.nativeLibraryDir/libxdengine.so`（APK jniLibs，系统允许 exec）。需 `extractNativeLibs=true` + `useLegacyPackaging=true`，否则 .so 留在 APK 内不可执行 |
| 数据目录 | 壳注入环境变量 `APPDATA=<filesDir>` → 引擎 `config.DataDir` = `<filesDir>/xdownload`（config.json / rpc.token / db / downloads / xdownload.log 全在此） |
| 临时目录 | `TMPDIR=<cacheDir>`、`HOME=<filesDir>`（Android 无 `/tmp`） |
| 语言 | `LANG=<Locale.toLanguageTag()>` → 引擎 `i18n.Detect` 子串匹配（zh-Hans-CN→zh-CN，zh-Hant-TW→zh-TW，ko→ko，其余 en） |
| 端口 / 令牌 | `--rpc-port 16800 --rpc-token <SecureRandom 32hex>`，每次启动随机；WebView URL `http://127.0.0.1:16800/ui/?token=…` |
| 就绪探测 | `GET /ui/?probe=1 == 200`，30 × 500ms = 15s（对齐桌面 Tauri 壳）；引擎 stdout 的 `on http://127.0.0.1:PORT/` 行用于捕获端口后移（16800 被占时引擎自动 16801…） |
| 单实例 | 引擎在非 Windows 目标无互斥体（no-op）；壳 spawn 前按 `filesDir/xd/engine.pid` 清扫残留引擎（同 UID `killProcess`） |
| 退出 | onDestroy：`POST /jsonrpc aria2.shutdown`（Bearer token，调度器落盘）→ ≤1.5s → `Process.destroy()` |
| 外链 | `shouldOverrideUrlLoading`：host ∈ {127.0.0.1, localhost} 且端口匹配 → WebView；其余 → `ACTION_VIEW` 系统浏览器 |
| 返回键 | `onBackPressedDispatcher`：`webView.canGoBack()` → 后退；否则 finish（触发 onDestroy 杀引擎） |
| 日志 | 引擎 stdout/stderr → `filesDir/xd/engine.log`（2 MB 滚动）；壳 logcat tag `XdShell`；debug 构建开启 `WebView.setWebContentsDebuggingEnabled` |
| 升级 | 引擎内置 exe 自替换在非 Windows 短路（`selfUpdateSupported()==false`）：CheckUpdate 恒"无更新"，UpdateNow 返回错误；APK 升级由下一阶段处理 |

## MOBUI M3/M4 壳端能力（2026-12-11）

对应《XDownload手机版UI设计方案》§7 F2/F4/F5/F7 与 §8 Android 表；WebUI 侧按右列契约接入。

| 项 | 壳端实现 | JS 契约 |
|---|---|---|
| F4 SAF 目录选择（+ 所有文件访问权限兜底） | `ActivityResultContracts.OpenDocumentTree` → `DocumentsContract.getTreeDocumentId` 映射裸路径（`primary:Download/x` → `/storage/emulated/0/Download/x`；`1A2B-3C4D:foo` → `/storage/1A2B-3C4D/foo`，UUID 卷由 `getExternalFilesDirs` 反查挂载点），`takePersistableUriPermission`，随后做**写探测**（`.xd-write-probe` create→delete）。探测失败 → 回传 `need_all_files`，WebUI 引导授予 `MANAGE_EXTERNAL_STORAGE`（Android 11+），授权返回后 `onResume` 复查授权并自动重试该目录。不申请 READ/WRITE_EXTERNAL_STORAGE | 调 `XdShell.pickDownloadDir()` → 成功 `window.nxdOnDirPicked(path)`；映射失败/取消 `window.nxdOnDirPickFailed(本地化文案)`；**裸路径不可写 `window.nxdOnDirPickFailed("need_all_files")`**。查询/申请权限：`XdShell.hasAllFilesAccess() -> boolean`、`XdShell.requestAllFilesAccess()`。无该权限时只有 App 专属目录（`/storage/emulated/0/Android/data/cn.xdownload.mobile/…`）可裸路径写 |
| F5 开机自启 | `RECEIVE_BOOT_COMPLETED` + `BootReceiver`（exported、directBootAware，收 `BOOT_COMPLETED` / `LOCKED_BOOT_COMPLETED`）读 SharedPreferences 开关 `boot_autostart`（**默认 false**）→ `DownloadForegroundService`（action=BOOT）发「后台下载服务已启动，点按打开」通知；不直接 `startActivity`（Android 10+ 后台启动 Activity 受限） | `XdShell.setBootAutostart(true|false) -> boolean`（写 prefs，返回落盘值）；`XdShell.getBootAutostart() -> boolean` |
| F7 电量/存储守护 | 30s（`Handler`）读 `BatteryManager`（百分比/充电）+ `StatFs(Environment.getDataDirectory())` 可用字节；**仅事实变化时**投递，阈值判定全在 WebUI | `window.nxdOnDeviceState({battery:Int,charging:Boolean,freeBytes:Long})`（页面就绪/回前台各补投一次） |
| F2 分享扩展 | SEND `text/*` 与 `application/x-bittorrent`；VIEW `content://`/`file://` 的 `.torrent` → 复制到 `cacheDir/torrents/`（≤20 MB） | `window.nxdOpenNewTask(<http(s)/magnet URL>)`；`.torrent` 分享投递本地绝对路径 |

## 验证（本机已做）


```
aapt dump badging app-debug.apk
  package: name='cn.xdownload.mobile' versionCode='1' versionName='1.2.9' compileSdkVersion='35'
  sdkVersion:'26'  targetSdkVersion:'34'
  uses-permission: name='android.permission.INTERNET'
  launchable-activity: name='cn.xdownload.mobile.MainActivity'
  native-code: 'arm64-v8a'
aapt dump xmltree … AndroidManifest.xml
  android:extractNativeLibs = true   android:networkSecurityConfig = @xml/network_security_config
aapt dump xmltree … res/xml/network_security_config.xml
  domain-config cleartextTrafficPermitted=true → domain includeSubdomains=false "127.0.0.1"
apksigner verify → v2 scheme OK
APK 内 lib/arm64-v8a/libxdengine.so SHA-256 == go build 产物 SHA-256（keepDebugSymbols 保证未被 strip）
```

未做：真机/模拟器安装与运行冒烟（本机无 adb 设备与 AVD）。
