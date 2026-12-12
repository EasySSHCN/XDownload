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

## 11 未验证项（spike 必答，不得当作已结论）
U1 沙箱 syscall 可用性（R1，**生死项**）｜U2 c-shared TLS/信号/`getrandom`（R2）｜U3 纯 Go DNS（R3）｜U4 BT UDP/DHT（R4）｜U5 沙箱是否允许 `exec`（决定安卓式路线是否可选）｜U6 `libs/arm64-v8a` 的 `.so` 装包后能否 `dlopen`｜U7 `import …so`+`d.ts`+`oh-package` 确切写法｜U8 c-shared 后引擎/HAP 体积｜U9 长时任务权限 `KEEP_BACKGROUND_RUNNING` 授予路径｜U10 200MB 直链与 magnet 测试素材。

## 附录 影响面
- **新增**：`cmd/libxdengine/`（c-shared 入口）、`internal/engine/`（从 `mainRun` 抽出）、`harmony/entry/src/main/cpp/`（NAPI）、`harmony/entry/libs/arm64-v8a/`（产物）。
- **修改**：`internal/config`（P1）、`cmd/XDownload/main.go`（抽离+日志，桌面行为不变）、`harmony/entry`（`build-profile.json5`/`oh-package.json5`/`Index.ets` 模式开关）。
- **不动**：`internal/rpc` 协议、`internal/core/*` 算法、桌面端、安卓壳。
