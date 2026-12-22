# BT 拨号回归排查（bt-regress-20261222）

## 回归根因
- **引擎拨号链路健康，回归不在 hs2 旋钮/接线**：hs2（BTNoDHT/BTDebug + applyDiagClientTweaks）逐行审 + PC 复跑实证生产构造器 NewManagerWithUpload 路径 dial 正常。
- **真根因 = xd-seedbox fixture 缺陷**（cmd/xd-seedbox/main.go）：`-dataDir` 缺省临时目录，与 `-payload`（build\btfin-payload.bin）分离 ⇒ VerifyData 读 `<temp>/btfin-payload.bin` 不存在 ⇒ **全部 piece correct=false**（本机 159 块全错；真机窗 build/seedbox-btfin.log 320 次 correct=false）⇒ 种子端自身数据不完整，accept 后立即 `rejecting accepted conn: don't want conns right now`（client.go:721）拒连。
- **真机「零拨号」= 假阴性链**：seedbox 拒连发生在 BT 握手前（accept→RST，socket 存续毫秒级）⇒ 205s×12 拍 netstat 采不到 SYN_SENT、seedbox 侧零握手；diag3 窗「TCP 拨通但 EOF」同一根因（RST 读成 EOF/reset）。

## 证据链（PC 生产腿同源复跑）
1. hs2 源构建 adapter（CGO_ENABLED=0）+ 旧 seedbox：任务卡 downloading、零入站——复现。
2. seedbox err 日志 14 次 `rejecting accepted conn`（12:55 起）⇒ 引擎在拨号（生产腿拨号实证）。
3. 直接探针：`inited with remoteAddr 127.0.0.1:22345 outgoing true` → 被拒（wsarecv reset）。
4. facade 生产腿单测 TestBTProductionManagerLegViaFacade（in-process 种子端）PASS ⇒ 引擎全链无回归。

## 修法（cmd/xd-seedbox/main.go，BT-REGRESS-20261222）
1. payload 给出时 `-dataDir` 缺省改为 payload 所在目录（数据与做种客户端同位）。
2. `SEEDBOX_READY` 前等待 VerifyData 全部 piece 完成（120s 超时 fail）——READY=数据可服务，不做假源。

## PC 生产腿 PASS（修复后同源构建）
- 修复版 seedbox：correct=false=0，SEEDBOX_READY，btih c8488276… 与原窗一致。
- adapter（hs2 后源码）drive.mjs：engine.start→task.add magnet(x.pe=127.0.0.1:22345)→**4 秒 completed**，5,242,880B 完整，relPath=btfin-payload.bin。
- go test -count=1：internal/core/bt、internal/enginefacade、cmd/xdengine-adapter、internal/engineffi 全 ok。

## 产物（同源构建核验）
- libxdengine.so 重编两次逐字节一致（确定性）：`6d492a65122cafa2f5d11cb02a93414a950e5dfcd65c367adb601fb540c4cb29` / 28,953,416B；NATIVE_BUILD=OK，ENGINE_XD_SYMBOLS 八符号齐；与 jniLibs、p4-hs2 APK 内嵌 so 三方逐字节一致。**BUILD-MANIFEST 原 `…afaf…` 为笔误，已改 `…afa2…`**。
- APK：`mobile/android/build/p4-btreg-20261222/xdownload-mobile-p4-btreg-20261222-debug.apk` SHA256=954fe2a8827a2a348c715c805edf29d7e63baaa72aff25e2357ec8a2f499ac1e / 80,341,323B（与 bt-v 窗装包值一致）。

## 教训
1. **同源构建口径**：fixture（seedbox）与被测引擎必须同窗构建并留哈希；「SEEDBOX_READY」过去只证进程活，不证数据可服务——本轮已把校验完成纳入 READY 语义。
2. **netstat 抽样不能证伪毫秒级连接**：真机「零拨号」结论必须配 seedbox 侧 debug 日志（rejecting/握手）双证；拒连发生在握手前时，两侧均静默。
3. DEBUG 旋钮（BTNoDHT/BTDebug）确认仅日志/离线口径，无生产行为面；真机 so 与 PC 复跑同源一致。
