# BT 复验 r2 缺口修复：magnet task.add 误跑 HTTP 探查（bt-probe-fix-20261222）

## 缺口（真机证据）
- mobile/docs/p4/bt-e2e-r2-20261222/：tasks.json id=2d5fbbdc083b7364，error=
  `probe failed on all 1 uri(s): unsupported protocol scheme "magnet"`。
- 定位：`internal/enginefacade/facade.go` engine.start 只建 scheduler（原 :358
  `scheduler.NewWithCfg(dataDir, sv.MaxConcurrent, nil, "")`），**从未注入 BT
  管理器**（桌面 main.go:339 才建）。magnet 任务在 `scheduler.launchRunLocked`
  （scheduler.go:1466 判定 `s.BT != nil && magnet:`）落空 → 默认 `runTask` →
  `segmenter.ProbeHeaders("magnet:…")` → 伪 HTTP 探查错误。

## 修法（S0 裁定：BT magnet-only，探查仅 http/hls/ftp）
1. facade.go：engine.start 注入 `bt.NewManagerWithUpload(<dataDir>/bt, 0, 0, false)`
   （端口 0=随机、UPnP 关；失败不阻断引擎启动，与桌面同口径）；实例记入
   `Engine.btMgr`，stopLocked 在 sched.Shutdown 后 Close；启动被拒路径同样释放。
2. scheduler.go runTask 顶部防御：无 BT 管理器时 magnet 任务直接置明确错误
   `BT subsystem unavailable: …`（不触网、不伪造 probe failed）。
3. bt.go：Manager 增 `Close()`（默认客户端 + dirClients 全释放，幂等）；
   natEnhance 对 client 快照引用（修 Close 并发 nil 解引用 panic）。
4. url.probe 对 magnet:/bt 前缀：**既有实现已正确**（w13_v2.go:477 `isHTTPURL`
   → `E_INVALID "url.probe only supports http/https URLs"`；errors.v2 20 码内
   E_INVALID 最贴切——scheme 不在方法域属参数无效；不新增码）。
5. 观测缺口：EngineCallRouter 增 `route()` 一行 Log.i（`route=v2 envelope|v1
   two-arg method=<m>`，TAG=XdCallRouter）；EngineService binder.call 改调 route()。
   needsV2 保持纯函数，单测不变。

## 单测（新增）
- enginefacade/bt_probe_fix_test.go：TestTaskAddMagnetEntersBTNotHTTPProbe
  （magnet task.add→resume→downloading+metadataState=fetching，无 probe failed）
  + TestUrlProbeMagnetExplicitInvalid（magnet→E_INVALID）。
- scheduler/scheduler_bt_probe_guard_test.go：无 BT 管理器 Start(magnet) →
  明确 BT-subsystem 错误，绝不进 HTTP 探查。

## 证据（构建串行，开工实查无 go/clang/gradle 活动进程）
- `go build ./internal/... ./cmd/xdengine`(CGO_ENABLED=0) exit 0；`go vet` exit 0。
- `go test` ffi/facade/scheduler/bt/persist/limit -count=1：6 包全 ok。
- `gradlew :app:testDebugUnitTest` exit 0；`gradlew :app:assembleDebug` exit 0。
- codegen 双 `--check` PASS files=9；`contract-check.mjs --both` PASS checks=39；
  `ci/w13-v2-regression.mjs` **PASS checks=5 failures=0**。
- build-native.ps1：GO_BUILD_EXIT=0 / JNI_BUILD_EXIT=0 / **NATIVE_BUILD=OK**；
  so 标记抽验（retrigger_publish/url.probe/trackerURLsFromMagnet/engine.warning/
  CallEnvelope + 新增 BT subsystem unavailable）全 True。
- 新 so：libxdengine.so 28,937,288B sha256=457005B7B2FE38DBBFB8DF9B3A93CC84332B8A84C89C4F6E0E811FA97A06E31D；
  libxdhost.so 254,848B sha256=4B5A38FA6759474DAB26F0F89904D59B21B72AED460E542E1DE09A81025F1D2A。
- 新 APK：mobile/android/build/p4-btprobe-20261222/XDownload-Mobile-p4-btprobe-20261222-debug.apk
  80,335,847B sha256=47FBB28C733BCB88A2E3FE75D56E61A8C2688ACBAC19C8C744CC1335D3014128。
- APK 内嵌 so 逐字节一致：lib/arm64-v8a/libxdengine.so=457005B7…31D、libxdhost.so=4B5A38FA…D2A（与 jniLibs 一致）。

## NOT_RUN
- 真机复验（J1-J4）：禁真机（本任务红线），待复验窗用新 APK + logcat
  `XdCallRouter route=` 双证。
- `go build ./...`（c-shared 主机态无 gcc，按既有 CGO_ENABLED=0 口径）；commit/push。

## 监听绑定（LB 2026-12-22 零容忍口径）
- **测试监听一律 127.0.0.1（LB 2026-12-22 零容忍口径）**：bt 包新增
  `NewLoopbackManagerForTest`（peer/UDP 回环、DHT 关、无 NAT/UPnP），
  `Manager.loopback` 使 `clientForDir` 按目录客户端同口径（clientForDir 曾绑
  0.0.0.0 = 09:00 enginefacade.test.exe 防火墙弹窗根因）；enginefacade/engineffi
  测试 init 调 `SetBTLoopbackListenDefault(true)`，xdengine-adapter 默认
  `-bt-listen-loopback=true`。全仓 _test.go 清点：所有 `net.Listen` 显式绑
  127.0.0.1:0（tlsfp/scheduler/increment2 共 3 处）、httptest 恒 127.0.0.1、
  h3_quic_test 显式 127.0.0.1 UDP——无残留 0.0.0.0 测试监听。

## 监听口径区分（LEAD 2026-12-22 09:1x 确认）
- 测试 mock/单测监听：一律 127.0.0.1（LB 零容忍口径，0.0.0.0=违规）。
- xd-seedbox：监听 LAN 网卡=设计内（有源磁力测试依赖 CH-A 手机可达），需 LB 防火墙允许专用网络一次；与测试监听是两类，防混淆。
- enginefacade.test.exe 0.0.0.0 事件：违规已修（clientForDir 回环化+断言固化），4 包逐包复跑全绿零弹窗。
