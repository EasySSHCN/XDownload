# P0-1 引擎 BT 零拨号定位与修复（bt-dial-fix，2026-12-22）

> 子代理：bt-dial-fix。禁 commit/push、未真机（复验归另窗）、未碰 website/coord。

## 定位链（每步有实证）

1. 真机证据 `mobile/docs/p4/bt-final-ch-a-20261222/confirm.md`：magnet(x.pe) 任务 180s 元数据超时、设备 netstat 全程零外发 TCP socket、logcat 被压制（引擎日志不可观测）。
2. 静态链（anacrolix v1.63 源码核验）：x.pe → `TorrentSpecFromMagnetUri(spec.PeerAddrs)` → `AddTorrentSpec→MergeSpec→addPeers→dial`，拨号路径无接口枚举/scope 过滤（peer-addr-scope.go 仅限 PEX/打洞源）；`DialForPeerConns=true` 默认开。壳侧 v2 信封原样传 magnet（EngineCallRouterTest 用例覆盖）。x.pe 注入链路无缺失。
3. PC 回环实证 A（纯 Go，CGO_ENABLED=0）：`internal/core/bt` e2e_local PASS——seed→magnet→metadata→下载 724ms，sha256 一致。
4. PC 回环实证 B（facade 全链，与 so 同调用链）：新增 `TestBTDialLoopbackViaFacade`（internal/enginefacade/bt_dial_e2e_test.go）PASS——127.0.0.1 x.pe 回环 1.29s 完整下载。
5. **结论：引擎 Go 代码拨号链路无罪；根因锁定 so/Android 运行环境差异**（c-shared 加载环境/系统侧拨号层），真机窗才能进一步收窄。

## 根因（当前判据）

引擎代码层排除后，剩余差异只有 so 运行环境（Android c-shared）。原窗口因 logcat 压制 + 零落盘日志，无法区分四形态：①x.pe 未到达引擎 ②listen 未建立 ③dial 未发起 ④dial 被拒/立即失败——本轮以可观测化修复收口。

## 修法（BT 诊断落盘，internal/core/bt/diag.go + bt.go 钩子）

- 仅 `GOOS=android` 自动启用（桌面零差异、单测零写盘）；诊断文件 `<btDataDir>/bt-diag.log`（追加式，KB 级）。
- 覆盖四形态证据：a) 客户端初始化记 `manager-init/dir-client-init listen=…`（listen 是否建立）；b) `add-magnet hash=… x.pe=… trackers=N`（x.pe 是否到达引擎）；c) anacrolix 内部 listen/dial/announce 错误经 `cfg.Slogger` 桥接进诊断文件；d) `metadata-timeout … seeds/peers/listen` 终态快照。
- 单测：`internal/core/bt/diag_test.go`（落盘+幂等+桌面禁用断言）；修复过程中实证并避开 diagMu 同锁重入死锁。
- 回归：`TestBTDialLoopbackViaFacade` 防拨号链路退化。

## 验证

- go test：`internal/core/bt` 全量 PASS（一次 Windows UDP 端口瞬时排除致 Loopback 单测 flake，复跑通过）；`internal/enginefacade` 全量 PASS（含新回环用例）。
- so 重编：`mobile/android/scripts/build-native.ps1` → `NATIVE_BUILD=OK`（GO_BUILD_EXIT=0 / JNI_BUILD_EXIT=0）。
- **diag 标记入 so 显式抽验**（防假嵌，ASCII 串扫描 libxdengine.so）：`bt-diag-open`/`metadata-timeout`/`add-magnet hash=`/`dir-client-init`/`manager-init listen=` 全部 True；`bt-metadata-hit` True（既有钩子仍在）。

## 产物与哈希（sha256）

- libxdengine.so（jniLibs=APK 内逐字节一致）：`DB8FE9C143CC501E82806BE7DDB3E77FE05147BE329DC883A1175EA4B6AC3897`，28,950,280 B（旧版 457005B7…，含 diag 增强）
- libxdhost.so：`4B5A38FA6759474DAB26F0F89904D59B21B72AED460E542E1DE09A81025F1D2A`（未动）
- APK：`mobile/android/build/p4-btdial-20261222/xdownload-mobile-p4-btdial-20261222-debug.apk` `4443FD953753081B23AEAF25F6295CAFB983644631BEB9B94416F1C9E4378062`，80,341,330 B；APK 内 `lib/arm64-v8a/libxdengine.so|libxdhost.so` 哈希与 jniLibs 一致（MATCH）。

## NOT_RUN / 待办

- NOT_RUN 真机复验（禁真机窗）：下一诊断窗用本 APK，任务失败后 `adb pull /data/data/cn.xdownload.mobile.dev/files(引擎 dataDir)/bt/bt-diag.log` 即可判四形态（S0 已批 -port 22345 口径：seedbox 显式 `-port 22345` 复用 LB 防火墙规则；seedbox 本身默认端口为 0 随机，22345 非默认）。
- NOT_RUN P0-2 PC 入站属环境侧（LEAD 已加 22345 TCP+UDP 规则），不在本棒范围。
