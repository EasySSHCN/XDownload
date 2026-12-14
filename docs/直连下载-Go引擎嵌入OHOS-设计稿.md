# 鸿蒙直连下载（方案 B）设计稿：Go 引擎编 OHOS `.so` + NAPI 接入
> `docs/直连下载-Go引擎嵌入OHOS-设计稿.md` ｜ 2026-12-13 ｜ 状态：**立项（未开工，spike 未跑）** ｜ 关联：`R-20261212-007`（池机密，不入库）｜ 排期：`docs/直连下载-排期.md`
> 边界：只做设计+可行性取证；**未改业务代码、未构建业务产物、未开真机窗**。

## 0 摘要与目标
鸿蒙壳 `harmony/` 现为「网关代下」：ArkWeb 载远端 WebUI，下载在服务器侧跑。方案 B 把**同一个 Go 引擎**编成 OHOS 原生库、进程内 NAPI 调用，手机本地直连（HTTP/FTP/BT），网关保留为可切换降级路径。
**结论：编译层已验证可行（Go `linux/arm64`+OHOS NDK 产出 c-shared `.so`；NAPI C++ 模块可编译链接）；运行期与整条链路待 spike 判定（§11）。**

**目标**：①ArkTS 一次 `engineStart(config)` 起引擎，进程内调 RPC 语义 API；②下载物落 `filesDir/downloads`（与网关模式同目录互见）；③直连为默认，起不来/崩溃即降级网关，用户可见可切回；④BT/magnet、断点续传真机可用，后台短时不中断。
**非目标**：不做 Go 官方 `GOOS=ohos` 端口；手机端不跑 WebUI HTTP 服务；不改桌面/安卓行为与 RPC 协议语义；`yt-dlp`/下载后脚本/自动升级一律关（沙箱禁 `exec`）。

## 1 现状基线（已确认，不再查证）
| 项 | 事实 |
|---|---|
| 鸿蒙壳 | `harmony/` 402,817B，ArkTS+ArkWeb，`Index.ets` 注明「网关代下模式」 |
| 安卓引擎 | `android-shell/app/src/main/jniLibs/arm64-v8a/libxdengine.so` 33,816,872B |
| 该 so 真实形态 | **非可 dlopen 库**：`build-engine.ps1:117-123` 用 `GOOS=android CGO_ENABLED=0 go build -o libxdengine.so .\cmd\XDownload`；`MainActivity.kt:61` 以 `/system/bin/sh -c nativeLibraryDir/libxdengine.so --headless` 拉起，走 127.0.0.1 RPC |
| 引擎入口 | `cmd/XDownload/main.go`（1,375 行，`main()`→`mainRun()`）、`internal/rpc/rpc.go`（aria2 兼容）、`internal/webui`（embed dist） |

**关键分叉**：OHOS 沙箱无 Android `nativeLibraryDir` 那条 `exec` 通道（U5 待实测），故方案 B 不能照抄「改名 .so 再 exec」，必须 **`-buildmode=c-shared` + `dlopen`**。

## 2 可行性结论（三态 + 依据）
### 2.1 Go 版本与 OHOS 目标 —— **需打补丁**
- `go version` → **go1.26.11 windows/amd64**；`GOROOT=C:\go`。
- `go tool dist list` 共 47 目标，OS 集合 `aix,android,darwin,dragonfly,freebsd,illumos,ios,js,linux,netbsd,openbsd,plan9,solaris,wasip1,windows` —— **无 `ohos`**。
- 源码佐证：`C:\go\src\runtime\os_*.go` 有 `os_android.go`/`os_linux.go`、**无 `os_ohos.go`**；`C:\go\src\syscall\` **无 `*_ohos*.go`**；已知 OS 表在 `C:\go\src\go\build\build.go`（63,650B）。
- 故 `GOOS=ohos` **不存在→不可行**；`GOOS=linux GOARCH=arm64`+OHOS sysroot **编译可行**，实测：
```
CGO_ENABLED=1 GOOS=linux GOARCH=arm64 \
CC="<ndk>/llvm/bin/clang.exe --target=aarch64-linux-ohos --sysroot=<ndk>/sysroot" \
CGO_LDFLAGS="-fuse-ld=lld" go build -buildmode=c-shared -o libhello.so .
→ exit=0；libhello.so 3,375,648B；readelf：ELF64/AArch64/DYN；NEEDED 仅 libc.so；导出 XdHello/XdAdd
```
- 该 `.so` 的 47 个 UND 符号在 OHOS sysroot `libc.so` 桩中**均可解析**（`pthread_create`/`mmap`/`sigaction` 等；`__register_frame_info`/`__deregister_frame_info`/`__at_fini` 为 **WEAK**，缺失不阻断加载）。
- → 三态：**需打补丁**。「能编」已证；「能跑」（OHOS 内核+musl 派生 libc+沙箱 seccomp）属 Go 未支持组合，spike 判定。

### 2.2 鸿蒙 NDK 与 NAPI 头 —— **可行（已实测编译链接）**
- NDK：`C:\Program Files\Huawei\DevEco Studio\sdk\default\openharmony\native`；`oh-uni-package.json`：`apiVersion=26`、`version=26.0.1.130`。
- 编译器 `native/llvm/bin/clang.exe` = `OHOS (dev) clang 15.0.4`；工具链 `native/build/cmake/ohos.toolchain.cmake`（`CMAKE_SYSTEM_NAME OHOS`）。
- NAPI 头 `native/sysroot/usr/include/napi/native_api.h`（154,115B/3,204 行）；TSFN：`:861 napi_create_threadsafe_function`、`:899 napi_call_threadsafe_function`、`:927 napi_release_threadsafe_function`。
- 实测最小 C++ NAPI（`napi_module_register`+`napi_define_properties`）：`clang --target=aarch64-linux-ohos --sysroot=… -fPIC -shared` → **exit=0**，`libxdnapi.so` 13,128B，`NEEDED=libace_napi.z.so,libc.so`，`napi_*` 保持 UND（系统提供）。

### 2.3 HAP 原生库路径 —— **可行（`libs/arm64-v8a/`）**
- hvigor 打包输入：`ProcessLibs.doTaskAction` 取 `path.resolve(getProjectDir(),"libs")` 为 `localLibs`（`…/hvigor-ohos-plugin/src/tasks/process-libs.js`）；ABI 目录常量 `arm64-v8a`（`src/const/cpu-abi-filters.js`）；匹配 `.*\.so(.*[0-9])?$`、目录常量 `CommonConst.LIBS="libs"`（`src/const/common-const.js`）。
- 源码编译 C++ 走 `entry/build-profile.json5` 的 `buildOption.externalNativeOptions{path,abiFilters,arguments,cppFlags,cFlags,targets}`（`res/schemas/ohos-module-build-profile-schema.json:386-434`；`abiFilters` 枚举含 `arm64-v8a`，`:404-415`）。
- `module.json5` **无需** `nativeLibrary` 字段（stage 模型按 `libs` 收集；`nativeLib` 仅 filter/collectAllLibs 选择规则，schema `:503`）。
- 现状对照：`harmony/entry/build-profile.json5` 的 `buildOption` 为空；hvigor 日志明写 **`No native libs.`**（`harmony/.hvigor/outputs/build-logs/build.log:101`）。
- 落地：`harmony/entry/libs/arm64-v8a/{libxdengine.so,libxdengine_napi.so}`，或 C++ 放 `src/main/cpp` 走 CMake。

### 2.4 ArkTS 调用方式 —— **可行（写法属文档口径，M1 编译验证）**
- `import libxd from 'libxdengine.so'`；类型 `harmony/entry/src/main/cpp/types/libxdengine/index.d.ts`，`entry/oh-package.json5` 增 `"libxdengine.so": "file:./src/main/cpp/types/libxdengine"`。
- 路径源：`UIAbilityContext.filesDir`——现有壳已在用：`harmony/entry/src/main/ets/pages/Index.ets:571` → `` `${ctx.filesDir}/downloads` ``（`:539` 注释「保存到 filesDir/downloads/<fileName>」）；目录读写用 `@ohos.file.fs`。
- 路径字符串**整串**透传引擎，TS 侧不拼临时名。

### 2.5 引擎文件系统假设 → 路径参数化点
引擎现**无 dataDir 注入口**（只认 `APPDATA`/portable/`--dir`）；沙箱下 `APPDATA` 为空 → 落 `os.TempDir()` → 不可写。必须新增显式 dataDir 入参（默认行为不变）。

| # | 路径点 | 位置 | 现状 → OHOS 改法 |
|---|---|---|---|
| P1 | dataDir 解析 | `internal/config/config.go:186-195` | portable→exe/config；否则 `%APPDATA%\xdownload`；空→`TempDir/xdownload` → 新增显式入参优先 |
| P2 | 落地/迁移 | `cmd/XDownload/main.go:191-195` | `MkdirAll`+旧布局迁移 → 跳过迁移 |
| P3 | exePath/崩溃日志 | `main.go:127-128`、`:73-92` | `os.Executable()`+`%APPDATA%\…log` → 日志落 `dataDir/engine.log`，exePath 不得用于定位资源 |
| P4 | 调度器根 | `main.go:260`、`scheduler.go:381-399` | `storeDir=dataDir` → 传沙箱 dataDir |
| P5 | 默认下载目录 | `scheduler.go:394-398`、`:500-505`（HLS）、`:1240-1244 DefaultDir` | `dataDir/downloads` → `DirOverride=filesDir/downloads` |
| P6 | 任务持久化 | `internal/core/persist/persist.go:131`、`:173 tasks.json` | `dataDir/db` → 必须落 filesDir（勿 cacheDir，否则丢断点） |
| P7 | BT 目录/端口 | `main.go:276-282`、`internal/core/bt/bt.go:70-89` | `…/bt`+`ListenPort=21301`+DHT `26701` → 目录沙箱化、端口改 0 随机 |
| P8 | 令牌/管理态 | `main.go:304-308`、`:416` | `rpc.token`/`admin-state.json` → 沙箱 dataDir，令牌建议由 ArkTS 传入 |
| P9 | 缓存目录 | `main.go:252-260`、`:548-551` | `cfg.Download.CacheDir`/`dataDir/db` → 置空走默认 |
| P10 | 反馈/计数/升级 | `main.go:476`、`:579`、`:591` | 写文件保留；升级管理器**禁用**（走应用商店） |
| P11 | HLS 段临时 | `internal/core/hls/engine.go:77-79`、`:775-776` | `TempDirFor(dst)` 跟随目标 → 无需改，只要 P5 可写 |
| P12 | 网关浏览根 | `internal/rpc/rpc.go:545-560`、`:549-554` | 非 Windows 根锁/`select_files` 列 home → 钩子指沙箱；`select_files` 返 `E_UNSUPPORTED` |
| P13 | `exec` 位点（必关） | `webhook/cmd.go:43,71`、`ytdlp/ytdlp.go:540`、`main.go:524,1161,1263`、`rpc.go:993`、`update/update.go:420-427`、`sysinfo.go:37` | 能力位统一 `E_UNSUPPORTED`（`//go:build ohos` 或运行期开关） |

改造量（单人）：P1/P2 半天；P3–P9 各 0.5–1 天（含单测）；P13 半天。**分段/多源/RPC 协议本身不改。**

## 3 架构
```
ArkTS pages/Index.ets · engine.ets
  │ import libxd from 'libxdengine.so'
  │ ①engineStart(cfg) ②addUri/tellStatus/… ③onEvent(cb) ④setMode(direct|gateway)
  ▼
NAPI C++  libxdengine_napi.so   (entry/src/main/cpp/xdengine_napi.cpp)
  │ · 参数/结果走 JSON（单入口 XdCall），避免 ABI 膨胀
  │ · 进度事件经 TSFN 回投 ArkTS 线程（§5）
  ▼
libxdengine.so  (Go, -buildmode=c-shared)  ← 新增 cmd/libxdengine
  ├─ internal/engine   新：从 mainRun 抽出的可嵌入入口（Options 注入路径/端口）
  ├─ internal/rpc      aria2 兼容 RPC（127.0.0.1:16800，可关）
  ├─ internal/core/{scheduler,segmenter,multiuri,bt,hls,persist,integrity,limit,tlsfp}
  └─ internal/webui    embed dist（能力位；OHOS 默认不启 HTTP 服务）
  ▼
沙箱  filesDir/engine（dataDir：tasks.json/rpc.token/engine.log）
      filesDir/downloads（下载物+分段临时，与网关模式共用）   网络 HTTP(S)/FTP（Go net）+ BT（UDP）
```

## 4 接口清单（TS 签名 + 错误码）
约定：返回 `number` 的 0=成功、负=错误；返回对象的**抛 `Error`**（`err.code` 同表）。

```ts
export interface EngineConfig {
  dataDir: string;     // filesDir + '/engine'
  downloadDir: string; // filesDir + '/downloads'
  cacheDir?: string; rpcPort?: number; rpcToken?: string;
  enableBT?: boolean; maxConcurrent?: number; logPath?: string;
}
export function engineStart(cfg: EngineConfig): number;                 // 幂等失败=E_STATE
export function engineStatus(): { running: boolean; version: string; rpcPort: number; btEnabled: boolean };
export function addUri(uris: string[], opts?: { dir?: string; out?: string; header?: Record<string, string> }): string; // gid
export function tellStatus(gid: string, keys?: string[]): TaskStatus;
export function tellActive(keys?: string[]): TaskStatus[];
export function pause(gid: string): number;
export function resume(gid: string): number;
export function remove(gid: string, force?: boolean): number;
export function setGlobalOption(opts: Record<string, string | number | boolean>): number;
export function onEvent(cb: (ev: EngineEvent) => void): number;          // 返回 ticket
export function shutdown(): number;                                      // 幂等
```

`TaskStatus` 与 `aria2.tellStatus` 对齐（`gid/status/totalLength/completedLength/downloadSpeed/errorCode/errorMessage/dir/files[]`）；`EngineEvent={type:'progress'|'complete'|'error'|'state',gid?,snapshot?}`。

| 码 | 名 | 含义 | 触发 |
|---|---|---|---|
| 0 | OK | 成功 | — |
| -1 | E_NOT_INIT | 引擎未启动 | 未 `engineStart` 即调用 |
| -2 | E_INVAL | 参数非法 | 空 uris/空 gid/JSON 解析失败 |
| -3 | E_STATE | 状态不允许 | 已完成任务 `pause`、重复 `engineStart` |
| -4 | E_IO | 文件系统失败 | `MkdirAll`/写 `tasks.json` 失败（权限/配额） |
| -5 | E_PATH | 路径越界 | 入参不在 `filesDir`/`cacheDir` 前缀（防穿越） |
| -6 | E_UNSUPPORTED | 能力关闭 | BT 关、`select_files`、yt-dlp、后置脚本、升级 |
| -7 | E_RPC | 内部 RPC 失败 | 无更具体码时的兜底 |
| -8 | E_BUSY | 并发超限 | 超 `maxConcurrent`（或改为排队） |
| -9 | E_TIMEOUT | 超时 | 探测/DNS 超时 |

## 5 线程 / 回调模型（NAPI TSFN）
1. **JS→引擎**：ArkTS 线程直接调 NAPI，C++ 把 method+JSON 交 Go 导出函数（cgo 自动挂线程）。**禁止**在 JS 线程同步等网络：`addUri` 入队即返 gid，探测/下载全在 goroutine。
2. **引擎→JS**：Go 侧**串行 sender goroutine** 调 C 回调 `xd_emit(json)` → `napi_call_threadsafe_function(…, napi_tsfn_nonblocking)`。进度队列满**丢旧保新**；`complete/error` 走第二条有界队列（满则阻塞 ≤200ms 后合并）。
3. **节流**：进度按 500ms 合并为一条快照；状态跃迁（`waiting→active→complete/error`）立即发。
4. **生命周期**：`engineStart` 建 TSFN（`initial_thread_count=1`）；`shutdown`/Ability `onDestroy` 先 `napi_release_threadsafe_function(napi_tsfn_release)` 再停引擎，否则回调打到已销毁 env → 崩。
5. **单实例**：进程内仅一个引擎；重复 `engineStart` 返 `-3`（不重启）。

## 6 沙箱路径策略
| 用途 | 路径 | 说明 |
|---|---|---|
| dataDir | `filesDir/engine` | 持久：`tasks.json`/`rpc.token`/`engine.log`/`config.json` |
| 下载目录 | `filesDir/downloads` | 与网关模式同目录（`Index.ets:571`），两模式互见 |
| 分段临时 | 与目标同目录（P11） | 命名由引擎定，壳侧不猜 |
| 缓存 | `cacheDir/engine`（可选） | 只放可重建缓存；断点状态绝不放 |
| 禁止 | `/tmp`、相对路径、`APPDATA` 派生 | 命中即 `E_PATH` |

规则：入参路径 `Abs`+`EvalSymlinks` 后须命中白名单前缀；下载目录仅 `filesDir/downloads` 子树；RPC 开启时 `DownloadsDir` 钩子锁死沙箱（沿用 `rpc.go:545-560` 根锁）。

## 7 与网关模式并存开关
- `@ohos.data.preferences` 存 `engine.mode='direct'|'gateway'`，**默认 direct**。
- 启动：direct → 试 `engineStart`，成功直连；失败按 §8 降级并记 `engine.lastError`。
- UI：设置页「下载引擎」单选 + 当前生效态/上次失败原因（可复制）；`engineStatus()` 驱动能力位（BT 不可用时灰化）。
- 能力位 `window.XdDirectEngine={mode,version}`（沿用 `window.XdShell` 习惯）。
- 切模式**不迁移**文件（同目录天然共用）；切换先 `pause` 全部 + `shutdown` 再重建，避免两套写同一 `tasks.json`。

## 8 失败降级
| 层 | 现象 | 动作 | 用户可见 |
|---|---|---|---|
| L0 | `import …so` 抛错（未打进 HAP/ABI 不符） | 直接用网关 | 设置页「本机不支持直连」 |
| L1 | `engineStart` 返负码 | 清 `filesDir/engine` 临时态→网关 | toast+失败码 |
| L2 | 进程内 panic/崩溃 | 启动读崩溃标记→网关，留日志待上报 | 「上次直连异常，已切网关」 |
| L3 | BT 起不来 | `enableBT=false` 继续跑 HTTP | BT 入口灰化+原因 |
| L4 | 后台被冻结/杀 | 长时任务（dataTransfer）；未获批→前台保活+通知栏进度 | 通知栏说明 |
| L5 | 磁盘满/配额 | `E_IO`，任务置 error 不删除 | 任务卡显示错误码 |

降级**单向一次**：失败即切网关并保持到用户手动切回（禁止自动重试，避免抖动）。

## 9 风险清单
| # | 风险 | 判据 | 缓解 |
|---|---|---|---|
| R1 | Go runtime 在 OHOS 沙箱被 seccomp 拒（`clone/futex/epoll/getrandom`） | `engineStart` 后建线程+取时钟 | M1 最小复现；不行则方案 B 判死退回网关 |
| R2 | musl TLS/cgo 互操作（`pthread_setspecific`/`TPIDR_EL0`） | TSFN 回调 1 万次压测 | 只在主线程调 Go，避免回调嵌套 |
| R3 | cgo DNS 无 `/etc/resolv.conf` | 解析 3 个域名 | 强制 `netdns=go` |
| R4 | BT UDP 入站/DHT 被限 | magnet+已知 peer | 定位「有 tracker/peer 才可下」并 UI 说明 |
| R5 | 包体增大（so 33.8MB） | 实测 HAP | 内控 ≤60MB；`-ldflags "-s -w"`、裁 webui dist |
| R6 | 后台被杀 | 后台 5 分钟存活率 | 长时任务+断点续传兜底 |
| R7 | c-shared 与 `anet`/`-checklinkname` 冲突 | 链接全量引擎 | 试 `-checklinkname=0`；不行裁 android 专用依赖 |
| R8 | c-shared 下 `os.Executable()`/相对路径语义变化 | 单测 | 全改显式路径（§2.5） |
| R9 | 引擎内嵌 dist 与 HAP 资源双份、版本漂移 | SO-STAMP 检查 | 复用 `build-engine.ps1` 判据 |

## 10 验收判据（真机 CH-B，M4）
1. **直链**：200MB 下载 `complete`，`sha256` 与源一致（记录 expected/actual+耗时）。
2. **BT**：magnet（有 peer）能建连并完成，记录 peer/seed 与 DHT 状态。
3. **断点续传**：50% 时 `shutdown`→重启 `resume`，从既有偏移续传，**总下行 < 1.2× 文件大小**。
4. **后台**：退后台 5 分钟仍推进（hilog 有进度行）；长时任务未批时有通知栏进度。
5. **体积/启动**：HAP ≤60MB；冷启动到 `running=true` ≤1.5s。
6. **模式回归**：切 gateway 后网关链路仍可用，两模式互不污染。
7. **失败可见**：删 `libxdengine.so` 重打包 → 走 L0 降级且设置页显示原因。

### 10.1 离线判据（无设备期能验到哪一步）

> 2026-12-13 新增（S5，LEAD 批准）

**目的**：§10 的 7 条判据全依赖真机 CH-B，通道关闭期间无法推进任何「可验证进度」，恢复后也容易多开窗试错。本小节把每条判据拆成「离线可验部分 → 只能真机的部分」；离线结论级别一律记 **`UNVERIFIED(无设备)`**（按手册 §13 口径：`UNVERIFIED` 既不是 PASS 也不是 FAIL，须单列并写阻塞原因；判据一旦可执行并给出数值，只有 PASS 或 FAIL，没有中间态）。

**前置事实（2026-12-13 实测，勿再假设）**

| 项 | 实测结论 |
|---|---|
| 直连产物 | `cmd/libxdengine/`、`internal/engine/`、`harmony/entry/libs/`、`harmony/entry/src/main/cpp/` **均不存在**（M1–M3 未开工，`go list` 与 `Test-Path` 均 0） |
| 现版 HAP | `harmony/entry/build/default/outputs/default/entry-default-signed.hap` = 402,817B；`tar -tf` 列 13 项，**无 `libs/` 条目**（未含本地引擎） |
| 现版 so | `android-shell/app/src/main/jniLibs/arm64-v8a/libxdengine.so` = 33,816,872B；`llvm-readelf -d` → `Dynamic section … contains 12 entries` 且**无 NEEDED**；`llvm-nm -D` 仅 1 行 `main.main`（**无任何 NAPI 导出**）——它是 `GOOS=android CGO_ENABLED=0` 静态产物，**不是**直连版 c-shared 产物 |
| 工具链 | `readelf`/`nm`/`unzip` **不在 PATH**。须用 NDK：`<NDK_BIN>` = `C:\Program Files\Huawei\DevEco Studio\sdk\default\openharmony\native\llvm\bin`（`llvm-readelf.exe`/`llvm-nm.exe`/`clang.exe` 均存在）；HAP 本质是 zip，用系统 `tar -tf` 列清单（实测可用） |
| 判据脚本 | `scripts/r007-direct-check.ps1` **待补**（仓库无此文件）；手册 §13 已约定其标记串 `R007-DIRECT=OK`（体积+包内清单）/`R007-ELF=OK`（NEEDED+NAPI 导出） |

**A. §10 七条判据的离线映射**

| 判据（§10 条号） | 离线可验部分 | 命令 | 期望输出 | 无设备时的结论级别 |
|---|---|---|---|---|
| 1 直链 200MB + `sha256` 一致 | 仅能验「同源引擎具备直链能力」（引擎源码同一份；鸿蒙侧无产物可验） | `pwsh scripts/xd-tools-json-e2e.ps1` | `xd-tools --format json e2e PASS (7/7 组)` 且 exit 0 | `UNVERIFIED(无设备)` |
| 2 BT magnet 建连完成 | 验「BT 代码进了构建闭包」（证明功能非空壳） | `go list -deps ./cmd/XDownload \| Select-String 'anacrolix/(torrent\|dht)'` | 命中 `github.com/anacrolix/torrent` 与 `github.com/anacrolix/dht/v2/*`（闭包共 585 行，实测已命中） | `UNVERIFIED(无设备)` |
| 3 断点续传 <1.2× | 验「任务持久化基座可用」（`tasks.json` 快照读写回归） | `go test ./internal/core/persist/` | `ok  github.com/xdownload/xdownload/internal/core/persist` | `UNVERIFIED(无设备)` |
| 4 后台 5min 仍推进 | 验「长时任务权限已声明」——纯清单静态项，**当前 0 命中即静态判 FAIL** | `Select-String harmony/entry/src/main/module.json5 -Pattern 'KEEP_BACKGROUND_RUNNING'` | ≥1 命中 `ohos.permission.KEEP_BACKGROUND_RUNNING`（现仅 INTERNET/GET_NETWORK_INFO/VIBRATE 三条，M4 前须补） | `UNVERIFIED(无设备)` |
| 5 HAP ≤60MB、冷启动 ≤1.5s | 体积可静态判（启动耗时不可） | `(Get-Item <HAP>).Length`；`(Get-Item <SO>).Length` | `402817`（0.38MB，PASS）；`33816872`（32.25MB，PASS）；冷启动项无设备无值 | `UNVERIFIED(无设备)` |
| 6 切 gateway 后网关链路可用、两模式互不污染 | 验「网关侧未被直连改造破坏」（卡片 fixture 走 gateway 分支） | `pwsh scripts/harmony-card-fixture-check.ps1 -Dump <dump.json> -Expect gateway` | `FIXTURE-CHECK=OK`；注意 `engine.mode` 开关尚未实现（`Index.ets` 1317 行内 0 命中），「互不污染」离线无对象 | `UNVERIFIED(无设备)` |
| 7 删 so 重打包 → L0 降级且显示原因 | 验「无 so 包」形态已存在（现版 HAP 天然无 `libs/`，等价于「删 so」态）；UI 文案与降级动作不可验 | `tar -tf <HAP> \| Select-String 'libs/arm64-v8a'` | 0 命中 = 已处 L0 前提态（要判降级是否生效仍须真机） | `UNVERIFIED(无设备)` |

**B. 产物级离线可验项（直连产物成形后逐项跑，P1–P6 全绿才准进窗）**

| # | 项 | 命令 | 期望输出 | 现版基线（2026-12-13） |
|---|---|---|---|---|
| P1 | `libxdengine.so` 产物体积 | `(Get-Item <SO>).Length` | ≤34MB（35,651,584B）；超限触发 R5 裁剪任务 | 安卓现版 `33816872`（PASS，但非直连版产物） |
| P2 | `readelf -d` 的 NEEDED 与 UND 表 | `<NDK_BIN>\llvm-readelf.exe -d <SO>`；`<NDK_BIN>\llvm-readelf.exe --dyn-syms <SO> \| Select-String 'UND'` | NEEDED 仅 OHOS 系统库（`libc.so` 等，**不含** `liblog.so`/`libandroid.so` 等安卓专有库）；UND 表符号均可在 OHOS sysroot 解析；3 个 WEAK（`__register_frame_info`/`__deregister_frame_info`/`__at_fini`）缺失不阻断 | 安卓现版 `contains 12 entries`、**NEEDED 0 条**（静态，非直连形态） |
| P3 | NAPI 符号导出 | `<NDK_BIN>\llvm-nm.exe -D --defined-only <SO>` | ≥1 个 `napi_module_register` 入口与 `Xd*` 导出（`XdStart`/`XdCall`/`XdStop` 等） | 安卓现版仅 `main.main` 1 行 → **P3 现为 FAIL 形态**（预期，直连版未建） |
| P4 | HAP 内 `libs/arm64-v8a/*.so` 清单 | `tar -tf <HAP> \| Select-String 'libs/arm64-v8a/'` | 命中 `libs/arm64-v8a/libxdengine.so` 与 `libxdengine_napi.so`（≥2 行） | 现版 0 命中（未含本地引擎） |
| P5 | SO-STAMP 复用 `build-engine.ps1` 判据 | `pwsh android-shell\build-engine.ps1 -StampCheckOnly` | `SO-STAMP=OK ver=<ver>`；不一致时打印 `SO-STAMP=MISMATCH so=… webui=… target=…` 并 `throw` | `SO-STAMP=OK ver=1.4.19`（2026-12-12 20:41 入库记录，见 `BUILD-MANIFEST.md`） |
| P6 | 构建脚本 `harmony/rust/build-ohos.ps1` 是否存在 | `Test-Path harmony\rust\build-ohos.ps1` | `True` —— **待补**：该脚本与 `harmony/rust/` 目录当前**均不存在**；排期 M1-1 计划位为 `tools/ohos-spike/build-ohos.ps1`，该目录同样**不存在** | `False`（两项均缺） |

> 说明：P5 的判据脚本实际位在 `android-shell\build-engine.ps1`（139 行，SO-STAMP 原语在 `:25`、`-StampCheckOnly` 分支在 `:104-107`；仓库根**无** `scripts/build-engine.ps1`）。直连版 so 是否沿用同一戳口径，取决于 §2.5 P3 的日志/资源定位改造，M3 定稿。
>
> 本小节的机读入口 **待补 `scripts/r007-direct-check.ps1`**：落地后一条命令输出 P1–P6 的 `R007-DIRECT=OK`（含 `hap_mb=` 与 `libs/arm64-v8a` 清单）与 `R007-ELF=OK`（NEEDED/NAPI 导出），未落地前按上表逐条手跑、逐条留输出原文。

### 10.2 单窗最小动作集（一窗 ≤45min 走完 §10 七条）

> 2026-12-13 新增（S5，LEAD 批准）

**前置条件（硬门槛，缺一不入窗）**

1. §10.1 的 P1–P6 全绿，且 `R007-DIRECT=OK` / `R007-ELF=OK` 两行都在——判据没过就进窗，等于用真机窗口做产物调试。
2. 产物出生证明齐：HAP 与 so 的 `sha256`/`size`/`mtime`/构建来源已登记 `BUILD-MANIFEST.md`（AGENTS「构建链坑位」第 9 条：缺任一项不得入库）。
3. 通道已批、设备已解锁且无遮挡（锁屏态 `aa start` 报 `10106102 The device screen is locked`，且顶部遮挡触发防误触 → UI 自动化全阻断）；端口以 `hdc list targets` 现取，**不套用历史端口**。
4. 预置两个包：主包（含 so）+「无 so」包（验 L0 降级），避免窗内重打包。
5. **窗口只用于确认，不用于试错**：窗内只做「动作 → 取证据 → 判 PASS/FAIL」；一旦判 FAIL 立即记录、执行收尾三样并释放通道，修复回离线阶段，不在窗内改代码重打。

**动作表（有序，分钟为累计预算）**

| # | 分钟 | 动作 | 期望证据 | 失败判据 |
|---|---|---|---|---|
| 1 | 0–3 | 装主包：`hdc install -r <HAP>` | 设备侧 `install success`；包名与版本串正确 | 签名/ABI 报错；装上的版本串 ≠ 目标版本 |
| 2 | 3–5 | 起前台并断言包名：`hdc shell aa start -a EntryAbility -b <bundleName>` → `hdc shell aa dump -l` / `dump` | 最上层为本包 bundleName；`hilog` 出现进程启动行 | 报 `10106102`（锁屏/遮挡）或前台非本包 → **立即中止**（多会话共用真机，「独占」假设不成立） |
| 3 | 5–8 | 冷启动计时到 `engineStatus().running=true`（页面可见即记秒） | 文件时间戳或手工秒表 ≤1.5s + `hilog` 对应行原文 | >1.5s（记实测值，判 FAIL 不折算） |
| 4 | 8–10 | 判据 1 起跑：`addUri` 提交 200MB 直链 | `tellStatus` 返回 `active`；`hilog` 有首条进度 | 无进度行 / 直接 `error` |
| 5 | 10–20 | 判据 1 收口：完成后校验 `sha256` | 落盘文件 `sha256` = 源端 expected（记 expected/actual/耗时三值） | `sha256` 不一致或文件长度不符 |
| 6 | 20–24 | 判据 3 断点：50% 时 `shutdown` → 重启 → `resume` | 续传起点 = 既有偏移；总下行 < 1.2× 文件大小 | 从 0 重下；总下行 ≥1.2× |
| 7 | 24–30 | 判据 2 BT：提交有 peer 的 magnet | 建连 peer/seed 数与 DHT 状态行；任务 `complete` | 6 分钟内零 peer 且无「等待 peer」提示（挂死） |
| 8 | 30–36 | 判据 4 后台：退回后台 5 分钟 | 5 分钟内 `hilog` 进度行持续出现；未批长时任务时通知栏有进度 | 进度停滞且无通知栏提示 |
| 9 | 36–39 | 判据 6 模式回归：切 `gateway` 后跑一次下载 | 网关链路可用；`filesDir/downloads` 两模式互见且无同名冲突 | 网关链路失效 / 目录互不可见 / `tasks.json` 互相覆盖 |
| 10 | 39–42 | 判据 7 L0 降级：换装「无 so」包 → 启动 | 设置页显示「本机不支持直连」及原因；进程不崩 | 启动崩溃 / 无任何提示 / 静默走直连 |
| 11 | 42–44 | 证据落盘：截图 + `hilog` 原文 + `dump` JSON 存 PC 侧 | `docs/直连下载-验收-<日期>.md` 逐条对应 §10 条号，含复算命令与文件路径 | 只有截图无 `hilog`/`dump` 原文（截图只算线索，不算验收） |
| 12 | 44–45 | 收尾三样 + 释放通道 | 见下「收尾三样」输出；台账追加释放行 | 卸载 APP / 残留测试进程 / 未释放通道 |

**收尾三样（AGENTS「测试收尾规范」，缺一即违规）**

| 顺序 | 命令 | 说明 |
|---|---|---|
| 1 | `hdc shell aa force-stop <bundleName>` | 退出测试 APP 回桌面，确认无残留测试进程 |
| 2 | `hdc shell bm clean -n <bundleName>` | 只清数据（`bm clean -c/-d` 可能连带清桌面卡片实例，收尾前先 dump 记录卡片页位与 `FormItem` bounds） |
| 3 | — | **保留 APP 不卸载**，供 LB 使用（LB 打开即首次运行状态）；Android 侧类比 `am force-stop` + `pm clear`，同样不 uninstall |

**窗内红线（会静默破坏同机其他会话，犯即裁撤）**

- 禁止整表清理端口映射：CH-B `hdc fport rm` 只能删本会话自己的端口；CH-A 禁止 `adb reverse --remove-all`。
- 每次 `input`/`uitest` 点击前必须断言前台包名（见动作 2），不符立即中止。
- 窗口结束/被收回后停脚本与看门狗，待设备回桌面、无测试进程后才算释放完成。

**双窗兜底**：若动作 7（BT）用满 6 分钟仍无 peer，按「有 tracker/peer 才可下」记 FAIL + UI 需说明（R4），**不追加窗口**；BT 与动作 8 可交换顺序，但都必须在动作 5 的直链基线上做。

## 11 未验证项（spike 必答，不得当作已结论）
U1 沙箱 syscall 可用性（R1，**生死项**）｜U2 c-shared TLS/信号/`getrandom`（R2）｜U3 纯 Go DNS（R3）｜U4 BT UDP/DHT（R4）｜U5 沙箱是否允许 `exec`（决定安卓式路线是否可选）｜U6 `libs/arm64-v8a` 的 `.so` 装包后能否 `dlopen`｜U7 `import …so`+`d.ts`+`oh-package` 确切写法｜U8 c-shared 后引擎/HAP 体积｜U9 长时任务权限 `KEEP_BACKGROUND_RUNNING` 授予路径｜U10 200MB 直链与 magnet 测试素材。

## 附录 影响面
- **新增**：`cmd/libxdengine/`（c-shared 入口）、`internal/engine/`（从 `mainRun` 抽出）、`harmony/entry/src/main/cpp/`（NAPI）、`harmony/entry/libs/arm64-v8a/`（产物）。
- **修改**：`internal/config`（P1）、`cmd/XDownload/main.go`（抽离+日志，桌面行为不变）、`harmony/entry`（`build-profile.json5`/`oh-package.json5`/`Index.ets` 模式开关）。
- **不动**：`internal/rpc` 协议、`internal/core/*` 算法、桌面端、安卓壳。
