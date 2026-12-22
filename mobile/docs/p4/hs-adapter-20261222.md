# HS-ADAPTER-20261222：生产引擎↔xd-seedbox 握手矩阵补腿 + seedbox 真缺陷修复

> 子代理 hs-adapter。结论先行：**PC 生产腿不复现 diag3 的握手 EOF**——生产构造器（NewManagerWithUpload，与真机 so 同 Go 代码）↔ xd-seedbox 127.0.0.1:22345 全链 1s 完成下载；EOF 的机制在 PC 上以**infohash 错配**方式复现同型（seedbox unloaded torrent 短应答后关连接）。

## 复现结论（矩阵补腿）

1. 生产腿 PASS：`xdengine-adapter`（CLI 默认 = 生产路径，`--bt-no-dht --bt-debug` 为 DEBUG-ONLY 取证旋钮）→ engine.start → task.add v2 magnet(x.pe=127.0.0.1:22345) → **1s 完成**（completed 1048576B，connections 32）。证据 build/hs2-adapter-20261222/repro-run/good2-*。
2. 缺口定位：此前 PASS 的 `TestBTDialLoopbackViaFacade` 走 `NewLoopbackManagerForTest`；真机走 `NewManagerWithUpload`（NoDHT=false、默认监听）。本棒新增生产构造器腿回归 `internal/enginefacade/bt_prod_leg_test.go::TestBTProductionManagerLegViaFacade`（生产构造器 + BTNoDHT 离线口径）PASS 1.27s。
3. EOF 机制复现（错配 ih）：拨号侧握手 btih 与 seedbox 做种不符 ⇒ seedbox 侧 `received handshake for unloaded torrent`（client.go:1281）+ uTP 形态 `error receiving handshakes …: EOF network=udp`（client.go:1264）⇒ 连接终止，拨号侧停在 downloading。真机 diag3 的 `bittorrent protocol handshake: while reading: EOF` 即 seedbox 读/写侧终止同型；底层 err 已由 `-debug-handshake` 可在下一真机窗直接取证。

## 根因（两层）

1. **机制层**：HANDSHAKE-ERR=EOF = seedbox 对「未加载 infohash 的握手」终止连接。diag3 手机 magnet（seed-magnet4.txt btih=3d3e44…）与当时在跑的 seedbox 实例 infohash 错配即可触发；xd-seedbox 合成 payload 为**随机内容，每次重启 infohash 全变**，旧 magnet 必然错配。
2. **工具层（真 bug，已修）**：`cmd/xd-seedbox` 合成 payload 循环 `*size/1<<20` 优先级错误 = `(*size/1)<<20`，默认 2MB ⇒ ≈2.2e12 次 1MB rand.Read ⇒ **seedbox 默认参数永远卡不到 SEEDBOX_READY/不监听**（复现窗口实证：旧构建卡死、无监听、无输出）。现场因此被迫沿用旧实例/旧 magnet → 错配 EOF。修复：`mb := (*size + (1<<20) - 1) / (1<<20)`（ceil MB 段数）。

## 修法与产物

- `cmd/xd-seedbox/main.go`：size 循环 bug 修复 + DEBUG-ONLY `-debug-handshake`（握手期读写 err 透 stderr）。
- `internal/core/bt/bt.go`：`NewManagerWithUpload` 加可选 `cfgTweaks ...func(*torrent.ClientConfig)`（生产调用点不传 = 语义零变化）。
- `internal/enginefacade/facade.go`：`Options.BTNoDHT/BTDebug`（DEBUG-ONLY：NoDHT+回环监听 / Debug+stderr，仅离线复现与回归用例）。
- `cmd/xdengine-adapter/main.go`：`--bt-no-dht` / `--bt-debug`（DEBUG-ONLY）。
- 回归：`internal/core/bt/hs_adapter_regress_test.go::TestBTSeedboxUnknownInfohashClosesConn`（错配 ih ⇒ 连接被 seedbox 关闭；匹配 ih ⇒ 正常应答）、`bt_prod_leg_test.go`（生产构造器腿端到端）。go test：bt 2.9s / facade 40.1s / adapter 4.5s 全 ok，go vet=0。
- so/APK：引擎代码有改 ⇒ `build-native.ps1` 重编 **NATIVE_BUILD=OK**（build/native-hs2-20261222-build.log）：libxdengine.so `6d492a65122cafaf2f5d11cb02a93414a950e5dfcd65c367adb601fb540c4cb29`（28,953,416 B，XD_ENGINE_H `FFC4283F…`，libxdhost.so 未动 `4b5a38fa…`）；APK `mobile/android/build/p4-hs2-20261222/xdownload-mobile-p4-hs2-20261222-debug.apk` SHA256 `954fe2a8827a2a348c715c805edf29d7e63baaa72aff25e2357ec8a2f499ac1e`（80,341,323 B；APK 内 so 与 jniLibs 逐字节一致 MATCH）。

## 下一真机窗判据

seedbox 用**当窗实例的 `SEEDBOX_MAGNET`**（重启必换 ih）+ `-debug-handshake`；grep seedbox stderr：`unloaded torrent`/`error receiving handshakes` ⇒ 错配/中断形态；手机侧 bt-diag.log 底层 err 分支照 bt-hs-fix-20261222.md。

## 红线遵守

未 commit/push、未碰真机与 website/coord；监听一律 127.0.0.1（PC 复现窗口 UPnP SSDP 组播为 anacrolix 默认端口转发的 LAN 本地噪声，未越网关——生产同口径，非本链路因素）。
