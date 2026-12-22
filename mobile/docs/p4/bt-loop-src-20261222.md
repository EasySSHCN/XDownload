# BT-LOOP-SRC-20261222：真机链路 loopback 追查 + 假阴性修复

## 结论：源树零生产泄漏；BT-END「diag 未生成 ⇒ loopback」系 mkdir 假阴性

1. 全仓 grep（排除 _test.go）证据链：
   - `SetBTLoopbackListenDefault(true)` 仅 `internal/enginefacade/facade_test.go:62`、`internal/engineffi/engineffi_test.go:42`（测试 init，不编入 so/adapter）；
   - `cmd/xdengine-adapter/main.go:257` flag 默认已 false（BT-LOOPFIX 批次已修，无泄漏回归）；
   - `facade.go`（今 400）：`btLoopback := e.opts.BTLoopbackListen || btLoopbackDefault.Load()`——真机链路两变量生产恒 false。
2. 真机 BT 创建实际入口：壳 JNI（EngineHost）→ `xd_create` → `engineffi.Create`（engineffi.go:106，Options 不含 BT 字段）→ `facade.Start`（facade.go:395-406 分支）。Android 构建下无任何 GOOS 条件、无 ldflags 注入、壳/gradle/build-native.ps1 全树零 loopback 传参。
3. 假阴性根因（本次修复）：`diag.go openDiag` 在 `<DataDir>/bt` 不存在时 `os.OpenFile` 静默失败 ⇒ 真机走 `NewManagerWithUpload` 也不会生成 bt-diag.log；BT-END 窗「diag 未生成 ⇒ 走 loopback 构造器」推断不成立。so SHA 6DC7A4DB… 与当日 10:35 构建一致（源树已干净）。
4. 修复（BT-LOOP2-20261222）：
   - `diag.go`：openDiag 前置 `os.MkdirAll(dataDir)`；
   - `bt.go NewManagerWithUpload`：`os.MkdirAll(dataDir)`（diag 与 torrent 持久化共需）；
   - `facade.go SetBTLoopbackListenDefault`：`v && testing.Testing()` 硬化（先例 metalink guard.go:325）——未来任何生产 init 误调不再影响真实引擎；显式 Options（夹具/contract-runner `-bt-listen-loopback=true`）不受影响，测试面 init 回环保留。
5. 复核：非测试 SetBTLoopbackListenDefault 调用=仅 facade.go:41 定义本身；NewLoopbackManagerForTest 调用=仅 facade.go:403 分支与定义处；生产泄漏=0。
6. 测试：`go test -count=1` bt/enginefacade/engineffi/xdengine-adapter 全 PASS（127.0.0.1 回环，无防火墙弹窗）。
7. 构建：`build-native.ps1` NATIVE_BUILD=OK；libxdengine.so `3CEE70BC179D…`（28,951,080B，内含 BT-LOOPBACK-MODE/bt-diag/manager-init 标记抽验通过）；libxdhost.so `4B5A38FA…` 不变。
8. APK：`mobile/android/build/p4-btloop2-20261222/xdownload-2.0.0-dev-p4-btloop2-debug.apk` SHA `58E3A1A5AC92…`，与 build/outputs 同源逐字节一致（APK 内 libxdengine.so 哈希=jniLibs 一致）。
9. 遗留风险：`android-shell/app/src/main/jniLibs/arm64-v8a/libxdengine.so`（07:55 旧桌面链产物，34MB、无 diag/loopback 标记）仍陈旧——按 AGENTS 坑位 15 属 desktop 链，不被 mobile APK 引用，未动；建议后续清理前先留证。
10. 复跑判据：真机窗若仍零拨号，先 pull `<dataDir>/bt/bt-diag.log`（本次修复后必落盘）区分形态，勿再以「diag 缺失」推 loopback。
