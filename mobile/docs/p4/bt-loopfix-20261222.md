# BT-LOOPFIX-20261222：xdengine-adapter `-bt-listen-loopback` 默认值回滚（真机零拨号单行修复）

## 真因链（mobile/docs/p4/bt-diag-ch-a-20261222/confirm.md DIAG-FORM=①）
1. 真机 BT 恒零拨号；diag 钩子全程未落盘 ⇒ 引擎走的是 `NewLoopbackManagerForTest`（bt.go，127.0.0.1、NoDHT、无 diag）。
2. 静态根因：昨晚 0.0.0.0 改绑批次把 `cmd/xdengine-adapter/main.go:255` flag 默认误置 true；宿主侧（mobile/android 全树）不传该参数 ⇒ 真机恒 loopback。

## 修复（单行默认值 + 调用点显式回环）
- `cmd/xdengine-adapter/main.go`：`bt-listen-loopback` 默认 **true→false**（恢复真实端口语义，Android 生产路径恢复 NewManagerWithUpload + diag 落盘）。
- 测试夹具/contract-runner 调用点**显式传 true**（保住改绑成果：测试监听仍恒回环）：
  1. `mobile/tools/contract-runner/adapters/xdengine-adapter.selftest.mjs:149`（positive）
  2. `mobile/tools/ci/p4-regression.mjs:139`
  3. `mobile/tools/ci/adapter-regression.mjs:131`（positive）、`:141`（negative）
  4. `mobile/tools/ci/w13-v2-regression.mjs:161、:173`（正/负两处，replace_all）
  5. `cmd/xdengine-adapter/main_test.go:134` newTestAdapter 显式 `BTLoopbackListen: true`
  - 全仓 grep 复核：`xdengine-adapter` 二进制仅上述 6 个命令行调用点 + main_test 一处 Options；facade/engineffi 测试 init 既有 `SetBTLoopbackListenDefault(true)` 未动。
- 可观测：`internal/core/bt/bt.go:167` `NewLoopbackManagerForTest` 构造器入口恒记一行 `BT-LOOPBACK-MODE constructor=... datadir=...`（桌面/测试进程都记，无 GOOS 门槛）——生产路径再静默落进 loopback 即有日志信号。

## 验证
- `go build`/`go vet`（adapter/bt/facade/ffi）exit 0；`go test -count=1` bt 4.8s / facade 35.4s / ffi 2.8s / adapter 3.1s 全 ok，exit 0，未触发防火墙弹窗（监听口径仍 127.0.0.1）。
- `node mobile/tools/contract-check.mjs --both` exit 0：v1 `CONTRACT-CHECK PASS checks=39 examples=9`（基线零差异）+ `V2-CHECK PASS 80/12` + `v2=PASS`。
- `xdengine-adapter.selftest.mjs` PASS checks=12 failures=0（stderr 可见 `--bt-listen-loopback=true` 与 BT-LOOPBACK-MODE 行）。
- `mobile/android/scripts/build-native.ps1`：GO/JNI exit 0，NATIVE_BUILD=OK；so 内标记抽验：`BT-LOOPBACK-MODE`/`retrigger_publish`/`url.probe` 均命中，ENGINE_XD_SYMBOLS 八符号齐全。
- Gradle `:app:assembleDebug` exit 0（壳未改，无需单测重跑）。

## 产物
- libxdengine.so `6DC7A4DB06795F20F939FDFC4C144B3316F0436A7087E88123262B0A9B10FFCA`（28950728B）；libxdhost.so `4B5A38FA6759474DAB26F0F89904D59B21B72AED460E542E1DE09A81025F1D2A`（254848B）。
- APK：`mobile/android/build/p4-btloop-20261222/xdownload-p4-btloop-debug.apk` sha256 `6681923F1277D3E2ADF8FF689DABAE8BF6A75D8609E8F8593EBD8DBDB91DF667`（80341569B）；APK 内两 so 与 jniLibs 入库件逐字节一致（哈希复核）。
- 构建日志：`build/native-loopfix-20261222-build.log`、`mobile/android/build/p4-btloop-20261222-gradle.log`。

## 教训
- **夹具默认值 vs 全局默认**：adapter 是「生产入口 + 测试夹具」双重身份，夹具安全默认绝不能写在全局 flag 默认里——测试要回环就由调用点显式声明（`-bt-listen-loopback=true`），全局默认必须等于生产语义（false）。改绑批次为省事把两口径合一，宿主侧不传参即被劫持。防线 = 关键路径构造器恒记一行模式日志（BT-LOOPBACK-MODE），默认值回归立刻可从日志定位。
