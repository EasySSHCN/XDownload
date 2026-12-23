# BUILD-MANIFEST —— 入库二进制「出生证明」

> **硬规则（本文件是它的落地点）：入库二进制必须给出生证明。**
> 任何二进制（`.so` / `.exe` / `.apk` / `.hap` / `.dll`）进入本仓库前，必须在提交信息或等价清单里给出**三要素**：
> ① `sha256` ② `size` + `mtime` ③ 构建来源（构建脚本 + 命令原文 + 环境变量 + 源提交 hash）。
> 缺任一项 → 该二进制不得入库；已入库但缺证明的，先补齐再改它，不许"先改了再说"。
> 理由来自 `AGENTS.md` §构建链坑位的**可信度原则**：归档位（`软件端/`）与构建位（`dist/`）都不能默认可信，
> 同尺寸可不同字节、mtime 更新也可能是中间构建；**唯一可复算的裁决只有哈希 + 明确的构建来源**。

---

## 1. 入库二进制清单

| # | 产物 | sha256 | size (B) | mtime | 源提交 | 构建脚本 |
|---|---|---|---|---|---|---|
| 1 | `android-shell/app/src/main/jniLibs/arm64-v8a/libxdengine.so` | `1d2c907b4080f9edb5a42ef97c82e29c962994619cdc2b9b234f2b2139a54d2c` | `34,144,552` | `2026-12-21 22:54:15` | 工作树（r4 重建：内嵌 WebUI dist 含 W-19 r4 空任务导出加固——collect RPC 逐项带 method 名错误 + exportLegacy 10s 结果看门狗；SO-STAMP=OK ver=1.4.21，版本注入沿用 r3 单一来源） | `android-shell/build-engine.ps1` |
| 2 | `mobile/android/app/src/main/jniLibs/arm64-v8a/libxdengine.so`（+ 配套 `libxdhost.so` = `4b5a38fa6759474dab26f0f89904d59b21b72aed460e542e1de09a81025f1d2a` / 254,848 B） | `5df88d7bfb7625717109383615ae69c7bd6256b916f6d66f97a688e7b3269d42` | `28,897,704` | `2026-12-21 23:15:56` | 工作树（r5 重建：J4 第 3 次修复——facade.go summaryLocked probe-failed→E_PROBE_FAILED **去 v2Mode 门控**（v1 两参 Engine.Call 真机路径生效）+ 单测 TestProbeAllFailedMapsToEProbeFailedLegacyCallPath；CGO_LDFLAGS=`-static-libstdc++ -Wl,-z,max-page-size=16384`；NATIVE_BUILD=OK，XD_ENGINE_H `FFC4283F…`；APK 内 so 逐字节一致核验通过） | `mobile/android/scripts/build-native.ps1`（powershell -File 执行） |
| 3 | `mobile/android/app/src/main/jniLibs/arm64-v8a/libxdengine.so`（p4-hs2；配套 `libxdhost.so` 未动 = `4b5a38fa…`）+ APK `mobile/android/build/p4-hs2-20261222/xdownload-mobile-p4-hs2-20261222-debug.apk` = `954fe2a8827a2a348c715c805edf29d7e63baaa72aff25e2357ec8a2f499ac1e` / 80,341,323 B | `6d492a65122cafa2f5d11cb02a93414a950e5dfcd65c367adb601fb540c4cb29` | `28,953,416` | `2026-12-22 12:36:xx` | 工作树（HS-ADAPTER-20261222 重编：facade/bt 增加 DEBUG-ONLY BTNoDHT/BTDebug 旋钮 + NewManagerWithUpload 可选 cfgTweaks（生产默认零变化）+ cmd/xd-seedbox size 循环优先级 bug 修复（见 mobile/docs/p4/hs-adapter-20261222.md）；NATIVE_BUILD=OK，XD_ENGINE_H `FFC4283F…`，symbols.txt ENGINE_XD_SYMBOLS 八符号齐，so 内标记 BTNoDHT/applyDiagClientTweaks/retrigger_publish 全命中；APK 内 so 逐字节一致 MATCH） | `mobile/android/scripts/build-native.ps1`（powershell -File 执行）+ gradle assembleDebug |
| 4 | `mobile/tools/gwrun/gwrun2.exe`（GW-DATADIR-FIX-20261223 重编：gwrun2 装配面启动即对 `-datadir` 与 `<datadir>/bt` 执行 `os.MkdirAll(0755)`（失败 `log.Fatalf("datadir: mkdir ...")` 明确退出，修复 enginefacade 内 BT manager 创建失败被静默忽略、`task.add` 才报 E_INTERNAL「BT subsystem unavailable」的偏差）+ 在 `<datadir>/bt` 写/删探针 `.gwrun2-write-probe` 验证可写（失败明确退出，不留探针）+ `eng.Start(nil)` 后校验 `eng.State()==enginefacade.StateRunning`；启动日志增 `DATADIR_READY=<datadir> bt=<datadir>/bt`、`ENGINE_STARTED state=running`；`CGO_ENABLED=0 go vet ./mobile/tools/gwrun` exit 0、`go build` exit 0；本机回环冒烟（不存在嵌套 datadir 自动创建、`POST /gw/pair` 无 token→401、`Authorization: Bearer <token>`→200 paired、`-datadir <已有文件路径>/sub`→exit 1；见 `mobile/docs/p4/gw-datadir-fix-20261223.md`） | `E77D8B801FE6B2E174482D87ADDB498ADFEBB63EA49D3F8E7C3AB8C578F0A190` | `38,535,168` | `2026-12-23 14:56:58` | 工作树（GW-DATADIR-FIX-20261223；构建命令 `CGO_ENABLED=0 go build -o mobile/tools/gwrun/gwrun2.exe ./mobile/tools/gwrun`；gwrun2.exe 本地留存不入库——.gitignore *.exe；旧 4BE9E646…C9FE 作废） | `go build`（mobile/tools/gwrun） |

**历史值/中间构建（已作废，仅存档，不用于任何发布）**：
4d. `sha256=4BE9E646A990D473B0520FF553BDE7D81C1614FC0195331C9A8BA9CB6268C9FE` / `size=38532608` / `mtime=2026-12-23 14:34:59` —— **作废原因：GW-DATADIR-FIX-20261223 重编取代（2026-12-23）**（gwrun2 装配面新增 `-datadir` 与 `<datadir>/bt` 自动创建、可写探针及 `eng.State()` 启动校验后重建，size 38,532,608 → 38,535,168，sha 变更）。
4c. `sha256=1B05D112DFE813A1DD432B17E02E30E7D1BD3196B7C4945F1928C886E7B348F2` / `size=38529536` / `mtime=2026-12-23 12:16:56` —— **作废原因：GW-BADGE-FIX-20261223 重编取代（2026-12-23）**（legacy `aria2.getGlobalStat` 的 `numStopped` 错取 `queue.stats.Paused`（完成徽标恒 0）、`numWaiting` 漏算 paused；修为 `numStopped=completed+failed`、`numWaiting=waiting+paused` 后重建，size 38,529,536 → 38,532,608，sha 变更）。
4b. `sha256=8946753731C2C2F166268AF9C26D85F4CDE608F579DC49CEDB163FD1E277CEFB` / `size=38524928` / `mtime=2026-12-23 03:49:15` —— **作废原因：GW-LIST-FIX-20261223 重编取代（2026-12-23）**（旧网关 `ariaStatusOf` 把 completed 映射为 `"done"`，WebUI 完成页签按 `["complete","error"]` 过滤整体丢弃 → 完成列表 0；改为 `"complete"` 后重建，size 38,524,928 → 38,529,536，sha 变更）。
0a. `sha256=7e064922d48c3b14f1604b01e953d3e4fafe7895a6ba03699e4f4946c13d196d` / `size=28897736` / `mtime=2026-12-21 22:57:36` —— **作废原因：W-19 r5 重建取代（2026-12-21）**（该 so 的 E_PROBE_FAILED 映射仍带 v2Mode 门控，Android 两参 Engine.Call 真机路径恒走 E_INTERNAL——J4 r4 真机复验 FAIL 实证；r5 去 v2Mode 门控后重建，size 28,897,736 → 28,897,704）。
0. `sha256=1d2c907b4080f9edb5a42ef97c82e29c962994619cdc2b9b234f2b2139a54d2c` 前一版 `sha256=107701cc86cfc7f8c3a77b398c64c502978bb9af143fe22a7e52a809615b4216` / `size=34144552` / `mtime=2026-12-21 22:28:15` —— **作废原因：W-19 r4 重建取代（2026-12-21）**（内嵌 WebUI 缺 r4 加固：collect RPC 失败无 method 名、无结果看门狗；CH-A r3 复验空任务导出 FAIL 后双侧加固）。
0b. `sha256=500e5817018387af5446d0dc54ef32d5ecd0eaf81fe09bd883d90a84e519fef9` / `size=28897480` / `mtime=2026-12-21 22:05:30` —— **作废原因：W-19 r3 重建取代（2026-12-21）**（mobile so 未含 E_PROBE_FAILED v2 映射，size 28,897,480 → 28,897,736；r3 so 与 r4 APK 内 so 逐字节一致）。
0. `sha256=00f190f340fcb7a841e512615d315d02ed3f13d3ebfa3846123f06eec84f6b90` / `size=34144552` / `mtime=2026-12-21 21:59:55` / `源提交=76d63bd 工作树` / `缓存戳=1.4.21.20261221220000` —— **作废原因：W-19 r3 重建取代（2026-12-21）**（缺陷②：该 so 未注入 `-X main.version`，引擎自报 VCS 伪版本 `v1.4.20-0.20261221135343-76d63bd06122`；r3 so 同 size、sha 已变，且内嵌 app.js 空任务导出修正与版本注入）。
1. `sha256=1336fbe2504570c4e6decc2f5da1a4f7189f0e058cde56d5c4ca2d926f849e38` / `size=33816872` / `mtime=2026-12-12 09:04:49` / `源提交=76f36bb` / `缓存戳=1.4.18.20261212085721` —— **作废原因：v1.4.19 重建取代**（版本串 1.4.18→1.4.19、dist 缓存戳换为 `1.4.19.20261212203517`，**size 相同、sha 已变**）。
2. `sha256=df665a0bcb3dfe123a95b3c5458ba36547e1c5cbb829b086f9214e07fb35ce20` / `size=33816872` / `mtime=2026-12-12 06:18:32` / `源提交=3ce8d2d` / `缓存戳=1.4.17.20261212060346` —— **作废原因：v1.4.18 重建取代**（版本串 1.4.17→1.4.18、dist 缓存戳换为 `1.4.18.20261212085721`，**size 相同、sha 已变**）。
3. `sha256=150508499dbee072c96fe21a06812964afc6b59eb2ad7b053efa47cc08956b20` / `size=33816872` / `mtime=2026-12-12 05:33:21` / `源提交=7e52dd2 + 复审 nit 工作树` / `缓存戳=1.4.17.20261212051948` —— **作废原因：v1.4.17 第三方审核整改（卡片 `params.from` 消费）后自最终源码提交 C 重建取代**（同 size、不同 sha：内嵌 dist 的 `?v=` 戳从 `…051948` 换为 `…060346`，字节随之变化）。
4. `sha256=2f59e16ec5486d316fd3393849c0df474ff907e4ba752de1f9113c01b3c01659` / `size=33816872` / `mtime=2026-12-12 05:21:20` / `源提交=7e52dd2 + nit 工作树（首次）` / `缓存戳=1.4.17.20261212051948` —— **作废原因：同一轮内收敛重复赋值后重建取代**（`openSet()` 里那行 `aria-checked` 与 `decoratePhoneRows` 重复，删掉后 app.js 字节变化；**size 相同、sha 已变**）。
5. `sha256=f733bf451e87c68bbd86694b7cb3e92cbe3370c1c9868c982463e01729ed3556` / `size=33816872` / `mtime=2026-12-12 04:58:29` / `源提交=87c86d7` / `缓存戳=1.4.17.20261212045354` —— **作废原因：v1.4.17 复审 nit 修订后重建取代**（WebUI 设置页触觉缓存重读 + 鸿蒙注入重试/module 透传改动进入 `internal/webui/dist`，缓存戳升至 `1.4.17.20261212051948`；**size 相同、sha 已变**）。
6. `sha256=bed398a8f50cb156f53471b8442b406379b5b299c0eca0a3c269fd07837c930d` / `size=33816872` / `mtime=2026-12-12 02:35:48` / `源提交=6b42f0e` / `缓存戳=1.4.16.20261212023021` —— **作废原因：v1.4.17 重建取代**（该次为 v1.4.16 版本串引擎，不含鸿蒙触觉桥与小组件 2 拍确认的 WebUI/壳端改动，指纹不再代表当前入库 so）。
7. `sha256=b466a247333567b34f729f1b49f6169594bcb41a544598901d65ee67c650b0ff` / `size=33816872` / `mtime=2026-12-12 02:16:36` / `源提交=f31bd5e` / `缓存戳=1.4.15.20261212011919` —— **作废原因：v1.4.16 重建取代**（该次为 v1.4.15 版本串下的 M4 引擎，不含 v1.4.16 的 web/dist 与版本串）。
8. `sha256=74ae001399375354934e8186e778c40115295086767346803b497dc94f22978a` / `size=33816872` / `mtime=2026-12-11 23:55:52` / `源提交=ea1707e` / `缓存戳=1.4.15.20261211235532` —— **作废原因：v1.4.15 发布构建**（v1.4.16 重建后字节已变）。
9. `sha256=b9dd7d340a5aedd90b55a3d71859a1505e0b2516bbfb49947f80b5201f64d39d` / `size=33816872` / `mtime=2026-12-12 01:33:44` / `源提交=c0603a6 工作树（未提交）` —— **作废原因：M4 主体实施时的中间构建**（未发布、未入库）。
10. `sha256=69557a58edff6f8f1f85bd8209816b159f2c33218b7279dcc4839230a2a1a6da` / `size=33816872` / `mtime=2026-12-11 23:49:23` / `源提交=ee00093` / `缓存戳=1.4.14.20261211234147` —— 旧版 v1.4.14 引擎，作废。
11. `sha256=1b4a7fdd3f9d590eb00a2e1f890efe933af2a7a803654d0a062a5e0a92d8544b` / `size=33816872` / `mtime=2026-12-12 20:41:56` / `源提交=2f3ac3e` / `缓存戳=1.4.19.20261212203517` —— **作废原因：P4 r2 重建取代（2026-12-21）**（内嵌 WebUI dist 升级：migrate 分组/m.mig.* 四语言词条/迁移入口；缓存戳换为 `1.4.21.20261221220000`，size 变为 34,144,552）。

> 上列十一条（现行 + 10 条历史）**size 全为 33816872**、sha256 各不相同 → 正是「同尺寸可不同字节」的实例，**禁止凭 size/mtime 反推正本**，只认 sha256 + 构建来源。

### 1.1 本轮（v1.4.19 卡片完成态收尾 + done 帧日志留痕）构建产物指纹——**APK/HAP 未入库**（`build/` 忽略），so 已入库

> 本轮源码提交 **C = `2f3ac3e`**（`chore(release): bump v1.4.19`：app/官网/双端版本串 + 双 dist 缓存戳 `1.4.19.20261212203517`）。
> HAP 另含未进 bump 提交的一处复审 NIT 代码改动（工作树，随本清单的构建提交入库）：`harmony/entry/src/main/ets/pages/Index.ets` 的 `sendCardFrame` 在 done 分支加 `hilog.info(0,TAG,'card push finish status=done active=%{public}d lastDone=%{public}s', …)`，供真机 `grep "card push finish status=done"` 复验。
> 构建提交 = `chore(build): v1.4.19 重建与出生证明`；`exe`/`.sig`/`latest.json`/`SHA256SUMS.txt` 四行待发布流水线（`release.ps1`）回填，本轮**未发布**。

| 产物 | sha256 | size (B) | mtime | 构建命令 |
|---|---|---|---|---|
| `android-shell/app/src/main/jniLibs/arm64-v8a/libxdengine.so` | `1b4a7fdd3f9d590eb00a2e1f890efe933af2a7a803654d0a062a5e0a92d8544b` | `33,816,872` | `2026-12-12 20:41:56` | `cd android-shell; .\build-engine.ps1`（输出 `SO-STAMP=OK ver=1.4.19`；耗时 232 s；tauri 1.4.19 / webui 戳 1.4.19 / so 内嵌戳 1.4.19） |
| `android-shell/app/build/outputs/apk/debug/app-debug.apk` | `1207784a41da4f26c8df06ac263a3b3a40e5aa7e76e15d1ce00866e0ce252b07` | `15,928,170` | `2026-12-12 20:54:02` | `cd android-shell; .\gradlew.bat :app:clean :app:testDebugUnitTest :app:assembleDebug --console=plain`（BUILD SUCCESSFUL in 10m18s，46 tasks） |
| `harmony/entry/build/default/outputs/default/entry-default-signed.hap` | `19f74b4c4099b555bb15219d8713c2c43b2cc601352d974f2bd078c764753df4` | `402,817` | `2026-12-12 20:59:19` | `cd harmony; hvigorw assembleHap --mode module -p product=default -p buildMode=debug --no-daemon`（BUILD SUCCESSFUL in 3m42s，exit=0，33 tasks） |
| `web/dist/index.html` = `internal/webui/dist/index.html`（so 的**输入指纹**，两份逐字节一致） | `fc11964b397e441d5780603315039e13078039d9945bd6c7b2b8e81be0dfd541` | `34,312` | `2026-12-12 20:36:10` | bump 提交 `2f3ac3e`；`?v=1.4.19.20261212203517` 两处（app.css / app.js）逐字一致 |

- **APK 元数据**：`versionCode=1041900` / `versionName=1.4.19` / `applicationId=cn.xdownload.mobile`（`aapt2 dump badging` 实测）。
- **P04 校验（APK 内 so vs 入库 so）**：解包 `lib/arm64-v8a/libxdengine.so` → `sha256=1b4a7fdd…544b` / `size=33816872`，与仓库入库 so **逐字节一致** → **P04=OK**。
- **单测**：`:app:testDebugUnitTest` **26/0**（tests=26 failures=0 errors=0 skipped=0，聚合自 3 个 `build/test-results/testDebugUnitTest/*.xml`）。
- **HAP 内证（2026-12-12 20:59 解包实测）**：`module.json` → `app.versionCode=1041900` / `app.versionName=1.4.19` / `module=entry` / `requestPermissions=3`（INTERNET / GET_NETWORK_INFO / VIBRATE）；`ets/widgets.abc` 含 `statusDone`×1、`card-status-`×1；`ets/modules.abc` 含 `statusDone`×1、`tellStopped`×2、`lastDone`×9、`card push finish status=done`×1（本轮新加日志）；`resources/base/profile/form_config.json` → `isDynamic:true` / `updateDuration:1` / `updateEnabled:true` / `scheduledUpdateTime:"00:30"`。
- **打包必须带 `:app:clean`**（留档）：so 换新后增量打包曾产出 ~28 MB 脏 APK（zip 孤儿 local header）；本轮带 `:app:clean`，体量 15.93 MB 正常。
- `hvigorw` 本轮 exit=0（既有 `sign-config.json5` 同名 `default` 告警仍在，`sign-config.json5` 优先，不影响产物）。
- **同 size 不同字节（本轮实例）**：so `1336fbe2…9e38`（v1.4.18 戳 …085721）→ `1b4a7fdd…544b`（v1.4.19 戳 …203517），**size 同为 33,816,872**；HAP `2e63ceda…3fa1`（403,044）→ `19f74b4c…3df4`（402,817）——版本串 + done 日志改动共同体现。
- APK 历史值（**已作废，仅存档**）：`sha256=31ca18d34e1b841578cbe005b30d54c71717e279808731c1cc97158907e381e1` / `size=15,928,174` / `mtime=2026-12-12 09:07:20` —— 作废原因：v1.4.19 重建取代（换新 so + 版本串 1.4.19）。
- HAP 历史值（**已作废，仅存档**）：`sha256=2e63cedaead8939ea45c97a939aa4b5b5de233ffdd05859b62fadc96a4da3fa1` / `size=403,044` / `mtime=2026-12-12 20:31:02` —— 作废原因：bump 后重打（版本串 1.4.19 + done 帧日志）。

### 1.2 上一轮（v1.4.18 鸿蒙动态卡 + 实时推送）构建产物指纹——已发布，存档

> 上一轮源码提交 **C = `76f36bb`**（`chore(release): bump v1.4.18`：app/官网/双端版本串 + 双 dist 缓存戳固定。**Go 引擎源码与 ArkTS 业务逻辑在该版未改**——差异全部来自版本串与内嵌 dist 缓存戳）。
> 本清单的**构建提交** = `chore(build): v1.4.18 重建与出生证明`（so/APK/HAP 三件本轮填实；exe/`.sig`/`latest.json`/`SHA256SUMS.txt` 四行由紧随其后的发布提交回填）。
> 约定：`dist\v1.4.18` 由 `scripts\release.ps1` 2/9 **真实构建**（未用 `-SkipBuild`），与 APK/HAP 同一源码提交。

| 产物 | sha256 | size (B) | mtime | 构建命令 |
|---|---|---|---|---|
| `dist/v1.4.18/XDownload-1.4.18-portable.exe` | `18718f962215011680e6047fc9d13ab01c0518e9bfabe218aaf26259c6ba6ee8` | `33,912,320` | `2026-12-12 09:13:44` | `powershell -NoProfile -ExecutionPolicy Bypass -File scripts\release.ps1 -Version 1.4.18 -SiteVersion 1.5.18 -PrevAppVersion 1.4.17 -Note "…"`（2/9 真实构建+冒烟，未用 `-SkipBuild`/`-SkipSmoke`） |
| `dist/v1.4.18/XDownload-1.4.18-portable.exe.sig` | `109e332a9c01ae3b4f3d3b152bedb460d9bcdb231c5e9613e0f74df11be5d042` | `128` | `2026-12-12 09:14:11` | 3/9 资产定稿 `xd-tools sign`（Ed25519，按上表 exe 字节） |
| `dist/v1.4.18/latest.json` | `aff1d271a9c312f7e73e84a91ef6d53d2e3772a316077f54bc51b64c0b1d90db` | `489` | `2026-12-12 09:14:21` | `release.ps1` 3/9+4/9 的 `Write-OtaManifest`（单一生成点：同时写 `website\versions\latest.json`，url=官网直链） |
| `dist/v1.4.18/SHA256SUMS.txt` | `6d043c71a7dc769404f84cda2d0ffbba67b2ec167c5ba20a6f8a411fa6790236` | `362` | `2026-12-12 09:14:12` | 3/9 终算（exe / exe.sig / xdownload-api.exe / latest.json 四行；不含自身） |
| `android-shell/app/build/outputs/apk/debug/app-debug.apk` | `31ca18d34e1b841578cbe005b30d54c71717e279808731c1cc97158907e381e1` | `15,928,174` | `2026-12-12 09:07:20` | `cd android-shell; .\gradlew.bat :app:clean :app:testDebugUnitTest :app:assembleDebug --console=plain`（BUILD SUCCESSFUL in 2m23s，46 tasks） |
| `harmony/entry/build/default/outputs/default/entry-default-signed.hap` | `2e63cedaead8939ea45c97a939aa4b5b5de233ffdd05859b62fadc96a4da3fa1` | `403,044` | `2026-12-12 20:31:02` | `cd harmony; hvigorw assembleHap --mode module -p product=default -p buildMode=debug --no-daemon`（**R-20261212-005 卡片完成态重建**：BUILD SUCCESSFUL in 31 s 3 ms，CompileArkTS 15 s 196 ms，CompileResource 627 ms；版本串仍 1.4.18，**主会话统一 bump**） |

- **四件哈希（v1.4.18 发布态，报告口径）**：exe `18718f96…6ee8` / so `1336fbe2…9e38` / APK `31ca18d3…e1e1` / HAP（发布态）`d6222361…00f5`（`release-evidence.ps1 -Version 1.4.18` 终局 `EVIDENCE=OK`，计数 BASELINE-OK=4 / NOT-BASELINE=0 / rebuilt-after-release=0）。**注**：HAP 已于 2026-12-12 20:31 因 R-20261212-005 重建为 `2e63ceda…3fa1`（见上表），三件 exe/so/APK 未变。
- **P04 校验（APK 内 so vs 入库 so）**：解包 `lib/arm64-v8a/libxdengine.so` → `sha256=1336fbe2504570c4e6decc2f5da1a4f7189f0e058cde56d5c4ca2d926f849e38`，与仓库入库 so **逐字节一致**（entry size=33816872）→ **P04=OK**。
- **双 dist 缓存戳（构建期漂移留档）**：`release.ps1` 2/9 的 `build-single-portable.ps1` 1/5 步按当前时间重写 `internal/webui/dist/index.html` 的 `?v=` 戳（本轮 → `1.4.18.20261212091128`，即 exe 内嵌值）；发布后已把 `web/dist/index.html` 对齐为同一戳，两文件 sha256 相同 → 两份一致恢复（下次 bump 再随版本滚动）。
- APK 元数据：`versionCode=1041800` / `versionName=1.4.18` / `applicationId=cn.xdownload.mobile`。
- HAP 内证：解包 `module.json` → `app.versionCode=1041800` / `app.versionName=1.4.18` / `module=entry` / `requestPermissions=3`（含 VIBRATE）；`ets/widgets.abc` 仍含 `speed_card`（卡片侧来源标记），`ets/modules.abc` 含 `handleOpenTaskWant` / `xd_open_task`（卡片点击消费链）。
- **HAP 内证（R-20261212-005 卡片完成态，2026-12-12 20:31 实测，v1.4.18 串）**：解包后 `ets/widgets.abc` 含 `statusDone`×1、`form_status_ok`×1、`card-status-`×1；`ets/modules.abc` 含 `statusDone`×1、`tellStopped`×2、`lastDone`×8；`resources/base/profile/form_config.json` 仍 `isDynamic:true` / `updateDuration:1` / `updateEnabled:true`；`module.json` 版本串未动（`versionName=1.4.18`，主会话统一 bump）。
- 单测：`:app:testDebugUnitTest` **26/0**（failures=0 errors=0 skipped=0，聚合自 `build/test-results/testDebugUnitTest/*.xml`）。
- **打包必须带 `:app:clean`**（留档）：so 换新后直接增量 `:app:assembleDebug` 曾产出 ~28 MB 脏 APK（zip 孤儿 local header）；本轮已带 `:app:clean`，体量 15.93 MB 正常。
- `hvigorw` 退出码提示：本机 hvigorw 在 `BUILD SUCCESSFUL` 之后仍返回 exit=1（stderr 有 `WARN: A configuration with the same name 'default' exists in sign-config.json5`）；**判定以 BUILD SUCCESSFUL + 产物实测为准**。
- APK/HAP 位于 `build/` 输出位（`.gitignore` 忽略），**不入库**，无需 §1 出生证明；指纹在此留档以便与发布侧双向核对。
- **同 size 不同字节（本轮实例）**：so `df665a0b…ce20`（v1.4.17）→ `1336fbe2…9e38`（v1.4.18），**size 同为 33,816,872**，差异仅内嵌 dist 的 `?v=` 戳（`1.4.17.20261212060346` → `1.4.18.20261212085721`）与页面版本串 —— 再次印证「戳即输入，输入变则字节变」，禁止凭 size/mtime 反推正本。
- APK 历史值（**已作废，仅存档**）：
  1. `sha256=533a676582612f02159223be2b8602765185bcb3dc12fe36d93da8c002dfa1a0` / `size=15,927,926` / `mtime=2026-12-12 06:19:06` —— **作废原因：v1.4.18 重建取代**（含旧 so `df665a0b…ce20` + 旧戳 `1.4.17.…060346`）。
  2. `sha256=efb4cf27015c24e60eff5ff13051e7cb47eb0fe37a3d13c08fadfa2c74ddd6f3` / `size=15,927,898` / `mtime=2026-12-12 05:33:48` —— 作废原因：v1.4.17 审核整改后重建取代。
  3. `sha256=7d6301ab0f8428e5bcebf78250307d054e6d917f06a918e3cd327fcd8903f94f` / `size=15,927,250` / `mtime=2026-12-12 05:01:27` —— 作废原因：v1.4.17 复审 nit 修订后重建取代。
- HAP 历史值（**已作废，仅存档**）：
  1. `sha256=d622236108d330816807f46aebf92ab7ba1b6592853774288ff9f0496b2000f5` / `size=379,537` / `mtime=2026-12-12 09:09:29` —— **作废原因：R-20261212-005 卡片完成态（tellStopped→done）重建取代**（size +23,507 B，增量全部落在 `modules.abc` +8,096 / `sourceMaps.map` +6,513 / `widgets.abc` +1,168 / `resources.index` +215，无新增条目）。
  2. `sha256=3f89df0e8db61ce509deb70649ad5cb121119b446e9c559b33583f0f2717fcb5` / `size=379,504` / `mtime=2026-12-12 06:16:04` —— **作废原因：v1.4.18 重建取代**（版本串 1.4.18，size +33 B）。
  3. `sha256=51071ef4e60d132031cb9c4e93bbe183bc1cf713fb432261921b57792044d8f4` / `size=356,278` / `mtime=2026-12-12 05:16:05` —— 作废原因：v1.4.17 审核整改后重建取代。

---

## 2. `libxdengine.so` 出生证明（Android 引擎，arm64-v8a）

### 2.1 三要素（逐字可复算）

```text
path    = android-shell/app/src/main/jniLibs/arm64-v8a/libxdengine.so
sha256  = 1b4a7fdd3f9d590eb00a2e1f890efe933af2a7a803654d0a062a5e0a92d8544b
size    = 33816872 B  (32.25 MiB)
mtime   = 2026-12-12 20:41:56
source  = 2f3ac3e（v1.4.19 bump：版本串 1.4.19 + 双 dist 缓存戳 1.4.19.20261212203517；Go 引擎源码未改），
          内嵌 WebUI 缓存戳固定 1.4.19.20261212203517（web/dist 与 internal/webui/dist 两处 ?v= 逐字一致）
```

### 2.2 一条命令复算（PowerShell，直接粘贴即可）

```powershell
$so = 'android-shell\app\src\main\jniLibs\arm64-v8a\libxdengine.so'
(Get-FileHash $so -Algorithm SHA256).Hash.ToLower()   # 期望 1b4a7fdd3f9d590eb00a2e1f890efe933af2a7a803654d0a062a5e0a92d8544b
(Get-Item $so).Length                                 # 期望 33816872
(Get-Item $so).LastWriteTime.ToString('yyyy-MM-dd HH:mm:ss')  # 期望 2026-12-12 20:41:56
```

三行输出与上表逐项相等 → 出生证明成立；任一不等 → 不入库/不打包，按 `docs/build-provenance-20261211.md` §5 重跑构建并更新本表（**历史值保留并标注「旧构建」**，不覆盖）。

### 2.3 构建来源（命令原文）

本轮实际调用（仓库根执行 `powershell -File android-shell\build-engine.ps1`，退出码 0）：

```powershell
powershell -File android-shell\build-engine.ps1
# 期望输出末行：SO-STAMP=OK ver=1.4.19
# 实测（v1.4.19，戳 …203517）：size=33816872 / sha256=1b4a7fdd…544b / mtime=2026-12-12 20:41:56 / 耗时 232s
# 自检：tauri version 1.4.19 / webui dist 戳 1.4.19 / so 内嵌戳 1.4.19 → SO-STAMP=OK ver=1.4.19
```

构建脚本 `android-shell/build-engine.ps1`（默认 `$GoRepo = 仓库根`，无需额外参数）内部的 go 构建原文：

```powershell
$env:GOOS = "android"; $env:GOARCH = "arm64"; $env:CGO_ENABLED = "0"
go build -trimpath -ldflags "-s -w -checklinkname=0" -o <android-shell>\app\src\main\jniLibs\arm64-v8a\libxdengine.so .\cmd\XDownload
```

- `GOOS=android` `GOARCH=arm64` `CGO_ENABLED=0` → 纯静态、无 libc 依赖，可直接作为 Android 壳的子进程运行；
- `-trimpath`：去本机绝对路径，保证跨机可复现；
- `-ldflags "-s -w"`：去符号表/DWARF（体积压到 33.8 MB 量级）；
- `-checklinkname=0`：`anacrolix/torrent → github.com/wlynxg/anet` 在 `GOOS=android` 下用 `//go:linkname` 引 `net.zoneCache`，Go 1.23+ 链接器默认拒绝，必须关闭；
- **so 内嵌 `internal/webui/dist`**：只改 `web/dist` 不重建 so → APK 里仍是旧 WebUI。打 APK 前必须重跑本脚本；
- **复算实证（v1.4.17 轮已验证）**：输入（dist 字节 + 戳）不变时，两次 go build 产出 **sha 完全相同**（仅 mtime 变）→ `-trimpath` 起的可复现性成立。

### 2.4 复现 + 校验（完整口径见 `docs/build-provenance-20261211.md`）

```powershell
cd XDownload
git checkout 2f3ac3e                                  # C：v1.4.19 bump（版本串 + 缓存戳）
# 可选：确认两处缓存戳一致（期望两行同值 1.4.19.20261212203517）
Select-String -Path web\dist\index.html,internal\webui\dist\index.html -Pattern '\?v=[^"]+' -AllMatches
powershell -NoProfile -ExecutionPolicy Bypass -File .\android-shell\build-engine.ps1
(Get-FileHash .\android-shell\app\src\main\jniLibs\arm64-v8a\libxdengine.so -Algorithm SHA256).Hash.ToLower()
# 期望 1b4a7fdd3f9d590eb00a2e1f890efe933af2a7a803654d0a062a5e0a92d8544b（= 2.1 的 sha256）
```

- **注意**：`internal/webui/dist/index.html` 的 `?v=` 戳由构建流程写入（`build-single-portable.ps1` 1/5 步按当前时间重新生成）。**要得到与本表逐字节相同的 so，必须先把两处戳固定为 `1.4.18.20261212085721`**；换戳则是另一份合法二进制（size 相同、sha 不同），须在 §1 另行登记。
- 复现/校验/embed 一致性判定全文：**[docs/build-provenance-20261211.md](docs/build-provenance-20261211.md)**
  （§1 产物身份 · §2 构建来源 · §3 复现方式 · §5 与源码一致性判定及当前实测结论 · §6 与发布流程的关系）。
- so **不在**发布物白名单（`dist\v<v>\SHA256SUMS.txt` / `latest.json` 均不含它），`release-evidence.ps1` 只打印其 size/mtime/sha 供人读，**不参与** `EVIDENCE=OK/FAIL` 判定；so 只随 APK 走。

---
## 3. 维护约定

1. **新增二进制**：在本文件 §1 表格追加一行，并在提交信息里带上 sha256 与构建命令；三要素不全不予提交。
2. **重构建同一产物**：更新 §1 对应行的 sha256/size/mtime/源提交，旧值移入"历史值（旧构建）"备注，禁止静默覆盖。
3. **判定顺序**：`Get-FileHash` 复算 → 比 §1 → 不等即按 `docs/build-provenance-20261211.md` §5 处置（重跑构建 + 更新指纹）。
4. **禁止**用"尺寸相同/时间更新"推断正本（`AGENTS.md` 可信度原则）；只认哈希 + 构建来源。

_建立：2026-12-11（v1.4.14 收尾）；源文档：`docs/build-provenance-20261211.md`。最近更新：2026-12-12（v1.4.18：so/APK/HAP 自 76f36bb 重建，四件指纹重测；exe/.sig/latest.json/SHA256SUMS 由发布节点回填）；2026-12-12 20:31（R-20261212-005 卡片完成态：仅 HAP 重建并换新指纹，版本串待主会话统一 bump）。_
