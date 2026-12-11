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
| 1 | `android-shell/app/src/main/jniLibs/arm64-v8a/libxdengine.so` | `df665a0bcb3dfe123a95b3c5458ba36547e1c5cbb829b086f9214e07fb35ce20` | `33,816,872` | `2026-12-12 06:18:32` | `3ce8d2d`（v1.4.17 审核整改后的最终源码提交 C；+ 缓存戳固定 `1.4.17.20261212060346`） | `android-shell/build-engine.ps1` |

**历史值/中间构建（已作废，仅存档，不用于任何发布）**：
1. `sha256=150508499dbee072c96fe21a06812964afc6b59eb2ad7b053efa47cc08956b20` / `size=33816872` / `mtime=2026-12-12 05:33:21` / `源提交=7e52dd2 + 复审 nit 工作树` / `缓存戳=1.4.17.20261212051948` —— **作废原因：v1.4.17 第三方审核整改（卡片 `params.from` 消费）后自最终源码提交 C 重建取代**（同 size、不同 sha：内嵌 dist 的 `?v=` 戳从 `…051948` 换为 `…060346`，字节随之变化）。
2. `sha256=2f59e16ec5486d316fd3393849c0df474ff907e4ba752de1f9113c01b3c01659` / `size=33816872` / `mtime=2026-12-12 05:21:20` / `源提交=7e52dd2 + nit 工作树（首次）` / `缓存戳=1.4.17.20261212051948` —— **作废原因：同一轮内收敛重复赋值后重建取代**（`openSet()` 里那行 `aria-checked` 与 `decoratePhoneRows` 重复，删掉后 app.js 字节变化；**size 相同、sha 已变**）。
3. `sha256=f733bf451e87c68bbd86694b7cb3e92cbe3370c1c9868c982463e01729ed3556` / `size=33816872` / `mtime=2026-12-12 04:58:29` / `源提交=87c86d7` / `缓存戳=1.4.17.20261212045354` —— **作废原因：v1.4.17 复审 nit 修订后重建取代**（WebUI 设置页触觉缓存重读 + 鸿蒙注入重试/module 透传改动进入 `internal/webui/dist`，缓存戳升至 `1.4.17.20261212051948`；**size 相同、sha 已变**）。
4. `sha256=bed398a8f50cb156f53471b8442b406379b5b299c0eca0a3c269fd07837c930d` / `size=33816872` / `mtime=2026-12-12 02:35:48` / `源提交=6b42f0e` / `缓存戳=1.4.16.20261212023021` —— **作废原因：v1.4.17 重建取代**（该次为 v1.4.16 版本串引擎，不含鸿蒙触觉桥与小组件 2 拍确认的 WebUI/壳端改动，指纹不再代表当前入库 so）。
5. `sha256=b466a247333567b34f729f1b49f6169594bcb41a544598901d65ee67c650b0ff` / `size=33816872` / `mtime=2026-12-12 02:16:36` / `源提交=f31bd5e` / `缓存戳=1.4.15.20261212011919` —— **作废原因：v1.4.16 重建取代**（该次为 v1.4.15 版本串下的 M4 引擎，不含 v1.4.16 的 web/dist 与版本串）。
6. `sha256=74ae001399375354934e8186e778c40115295086767346803b497dc94f22978a` / `size=33816872` / `mtime=2026-12-11 23:55:52` / `源提交=ea1707e` / `缓存戳=1.4.15.20261211235532` —— **作废原因：v1.4.15 发布构建**（v1.4.16 重建后字节已变）。
7. `sha256=b9dd7d340a5aedd90b55a3d71859a1505e0b2516bbfb49947f80b5201f64d39d` / `size=33816872` / `mtime=2026-12-12 01:33:44` / `源提交=c0603a6 工作树（未提交）` —— **作废原因：M4 主体实施时的中间构建**（未发布、未入库）。
8. `sha256=69557a58edff6f8f1f85bd8209816b159f2c33218b7279dcc4839230a2a1a6da` / `size=33816872` / `mtime=2026-12-11 23:49:23` / `源提交=ee00093` / `缓存戳=1.4.14.20261211234147` —— 旧版 v1.4.14 引擎，作废。

> 上列九条（现行 + 8 条历史）**size 全为 33816872**、sha256 各不相同 → 正是「同尺寸可不同字节」的实例，**禁止凭 size/mtime 反推正本**，只认 sha256 + 构建来源。

### 1.1 本轮（v1.4.17 + 第三方审核整改）构建产物指纹——**未入库**，仅随发布/归档使用

> 本轮源码提交 **C = `3ce8d2dc9191961625a0519fce2ec526c3a92da0`**（`fix(harmony): 消费桌面卡片 want.from…` + `docs(release): v1.4.17 F8 真机证据口径修正…`）。
> 本清单的**构建提交** = `ee8c624`（`chore(build): v1.4.17 可复算重建与出生证明（四件）`，回填值由紧随其后的 docs 提交写入）。
> 约定：`dist\v1.4.17` 为审核 FAIL 后的**旧中间产物**，已**整目录删除后**由 C 重新构建（红线内：仅 `dist/` 下、v1.4.17 未发布）。

| 产物 | sha256 | size (B) | mtime | 构建命令 |
|---|---|---|---|---|
| `dist/v1.4.17/XDownload-1.4.17-portable.exe` | `55ec5fbec932b1269556f92e7428f2764ab31de2e38160b48e4fa4e0087e839e` | `33,912,320` | `2026-12-12 06:57:15` | `powershell -NoProfile -ExecutionPolicy Bypass -File scripts\release.ps1 -Version 1.4.17 -SiteVersion 1.5.17 -PrevAppVersion 1.4.16`（2/9 真实构建，未用 `-SkipBuild`；5 步全绿，`internal/...` 单测全 ok） |
| `dist/v1.4.17/XDownload-1.4.17-portable.exe.sig` | `3f1a45804e562209f1e5c392be48537a8960128c9139ff39b84e453a05fbc05a` | `128` | `2026-12-12 06:58:08` | 3/9 资产定稿 `xd-tools sign`（Ed25519，按上表新 exe 字节） |
| `dist/v1.4.17/latest.json` | `db29ec5f2ae543bbe39c787b414c68c6903f33923e21d818311c154d6972c2c4` | `498` | `2026-12-12 06:58:25` | `release.ps1` 3/9+4/9 的 `Write-OtaManifest`（单一生成点：同时写 `website\versions\latest.json`，url=官网直链） |
| `dist/v1.4.17/SHA256SUMS.txt` | `4d0a93cf139fd46a6f1108d1876281722b508410362d61db9deb8f3ba089b648` | `362` | `2026-12-12 06:58:11` | 3/9 终算（exe / exe.sig / xdownload-api.exe / latest.json 四行；不含自身） |
| `android-shell/app/build/outputs/apk/debug/app-debug.apk` | `533a676582612f02159223be2b8602765185bcb3dc12fe36d93da8c002dfa1a0` | `15,927,926` | `2026-12-12 06:19:06` | `cd android-shell; .\gradlew.bat :app:clean :app:testDebugUnitTest :app:assembleDebug --console=plain`（首建 BUILD SUCCESSFUL in 2m48s；复算重建 17s） |
| `harmony/entry/build/default/outputs/default/entry-default-signed.hap` | `659ae0611609192868383e556fdc09cf6ee4d29c86974aab08ed6ec962edbf7e` | `364,077` | `2026-12-12 06:16:04` | `cd harmony; hvigorw assembleHap --mode module -p product=default -p buildMode=debug --no-daemon`（BUILD SUCCESSFUL in 1min37s825ms，ArkTS 编译 1min6s） |

- **四件哈希（本轮实测，报告口径）**：exe `55ec5fbe…839e` / so `df665a0b…ce20` / APK `533a6765…a1a0` / HAP `659ae061…bf7e`。
- **作废（发布链 2/9 重建取代）**：上一轮预发布构建 exe `43951fde…b3b3` / `33,912,320` / mtime `06:07:11`；release.ps1 2/9 以同一命令重建后 **size 相同、sha 不同**，以本表新值为唯一正本（与 GitHub 附件 digest、线上 OTA `full.sha256` 三方一致，见 `EVIDENCE=OK`）。同名旧值一并作废：`.sig` `7dbe0732…53a5`、`latest.json` `1842e7c4…1e474`（489B）、`SHA256SUMS.txt` `9b1e4ef8…c0ec`（358B）。
- APK 元数据：`versionCode=1041700` / `versionName=1.4.17` / `applicationId=cn.xdownload.mobile`（沿用上轮 aapt2 实测，本轮未改 manifest）。
- APK 内 `lib/arm64-v8a/libxdengine.so` 与入库 so **逐字节一致**（本轮实测：解包后 `sha256=df665a0b…ce20` = 仓库 so，entry size=33816872）。
- **HAP 内证（本轮新增，审核整改项 1）**：解包 `ets/modules.abc` 字节检索命中 `xd_open_task` / `xd_open_task_pulse` / `handleOpenTaskWant` / `speed_card` → 卡片 `want.parameters.from` 消费链（EntryAbility → AppStorage → Index drain → `window.nxdAndroidBack`）**确实进了包**；`ets/widgets.abc` 亦含 `speed_card`（卡片侧来源标记）。
- 单测：`:app:testDebugUnitTest` **26/0**（`SafPathMapperTest` 17 + `WidgetIdleGateTest` 5 + `WidgetProgressTest` 4，failures=0 errors=0 skipped=0）。
- **打包必须带 `:app:clean`（留档）**：so 换新后直接增量 `:app:assembleDebug` 曾产出 **28,382,661 B** 的脏 APK（zip 内 191 个孤儿 local header）；`:app:clean` 后恢复正常体量。**判据：APK 体量 ≈28 MB 即增量打包脏**。
- `hvigorw` 退出码提示：本机 hvigorw 在 `BUILD SUCCESSFUL` 之后仍返回 exit=1（stderr 有 `WARN: A configuration with the same name 'default' exists in sign-config.json5` + PowerShell `NativeCommandError`）；产物 `entry-default-signed.hap` 已生成且 mtime/size 正常，**判定以 BUILD SUCCESSFUL + 产物实测为准**，不按退出码判失败。
- APK/HAP 位于 `build/` 输出位（`.gitignore` 忽略），**不入库**，无需 §1 出生证明；指纹在此留档以便与发布侧双向核对。
- **可复算性自证（本轮实测，判据：戳固定后两次构建 sha 相同）**：
  1. 首建（缓存戳 `1.4.17.20261212060346`，由 `build-single-portable.ps1` 1/5 步生成）：so `df665a0b…ce20` / mtime 06:10:11；APK `533a6765…a1a0` / mtime 06:13:07。
  2. 把 **`web\dist\index.html` 与 `internal\webui\dist\index.html` 的 `?v=` 戳固定为同一值** `1.4.17.20261212060346`（两文件 sha 同为 `7505182c150cffbd6afe01c7d098cee364fc5eaa209d4ac7c12a97b5b24a141d`）后，重建 so/APK：so `df665a0b…ce20`（mtime 06:18:32）、APK `533a6765…a1a0`（mtime 06:19:06）。
  3. **结论：可复算** —— so 与 APK 的 sha256 **两次完全相同**（仅 mtime 变化）；APK 亦逐字节稳定（AGP 对 zip 条目时间做归一，未因 so mtime 变化而漂移）。
- 本轮 so/APK 相对上轮**同 size 不同字节**的成因：源码语义未变（Go 引擎源码未改），差异来自内嵌 dist 的 `?v=` 缓存戳重生成（`…051948` → `…060346`）——**戳即输入，输入变则字节变**，这也正是"可复算"判据要先把戳固定的原因。
- APK 历史值（**已作废，仅存档**）：
  1. `sha256=efb4cf27015c24e60eff5ff13051e7cb47eb0fe37a3d13c08fadfa2c74ddd6f3` / `size=15,927,898` / `mtime=2026-12-12 05:33:48` —— **作废原因：审核整改后自 C 重建取代**（含旧 so `15050849…6b20` 与旧戳 `…051948`）。
  2. `sha256=0f853fed01142737cbe022a1fd90f7c0b3258b7e642248b6a50a23bea105ec21` / `size=15,928,002` / `mtime=2026-12-12 05:28:25` —— **作废原因：同一轮内 app.js 收敛重复赋值后重建取代**。
  3. `sha256=7d6301ab0f8428e5bcebf78250307d054e6d917f06a918e3cd327fcd8903f94f` / `size=15,927,250` / `mtime=2026-12-12 05:01:27` —— **作废原因：v1.4.17 复审 nit 修订后重建取代**（含旧 so `f733bf45…3556` + 旧 dist 戳 `…045354`）。
  4. `sha256=b027a4cd6f2fd9435730b2393cc3cbb65cbe8721ae921b9c9fe9f47d23c47361` / `size=15,924,458` / `mtime=2026-12-12 02:38:03` —— **作废原因：v1.4.16 版本串下的构建**（含旧 so `bed398a8…930d`）。
  5. `sha256=8192c3a786564bef021de29bd5bc0536273a2d96c125543787b6fff45e2098f7` / `size=16,191,812` / `mtime=2026-12-12 02:26:00` —— 作废原因：v1.4.15 版本串下的构建。
  6. `sha256=bfefe9308114d313a5b90b8de84dacfd0c26e73eab2c399f47f37515ec9bdb78` / `size=16,191,812` / `mtime=2026-12-12 02:16:59` —— 作废原因：M4 小组件空闲回落最小修复时的中间构建（size 相同但字节不同）。
- HAP 历史值（**已作废，仅存档**）：
  1. `sha256=51071ef4e60d132031cb9c4e93bbe183bc1cf713fb432261921b57792044d8f4` / `size=356,278` / `mtime=2026-12-12 05:16:05` —— **作废原因：审核整改（卡片 `params.from` 消费，EntryAbility/Index/sharebridge 三处 ArkTS 改动）后自 C 重建取代**（+7,799 B）。
  2. `sha256=7c96862c5a87748e305d764cfe28245ad578074c72de4caa99ea101d5e456b96` / `size=349,634` / `mtime=2026-12-12 05:02:48` —— **作废原因：v1.4.17 复审 nit 修订后重建取代**（不含 `Index.ets` 的 setHaptic 透传/注入重试改动）。
  3. `sha256=4346ea59ee6277f54ca85c5adb1bd5bb7d151f3dd934d8228905898cfeeacf82` / `size=344,252` / `mtime=2026-12-12 02:39:20` —— **作废原因：v1.4.16 版本串下的 HAP**；v1.4.17 新增 VIBRATE 权限与触觉桥后 size/sha 已变。
  4. `sha256=6dce2e64d47a85709451cc5141e102ee6fb8435971e0a3fd842ca4f04c564e77` / `size=270,745` / `mtime=2026-12-11 23:57:26` —— 作废原因：v1.4.15 版本串下的 HAP（无 F8 卡片完整资源）。

---

## 2. `libxdengine.so` 出生证明（Android 引擎，arm64-v8a）

### 2.1 三要素（逐字可复算）

```text
path    = android-shell/app/src/main/jniLibs/arm64-v8a/libxdengine.so
sha256  = df665a0bcb3dfe123a95b3c5458ba36547e1c5cbb829b086f9214e07fb35ce20
size    = 33816872 B  (32.25 MiB)
mtime   = 2026-12-12 06:18:32
source  = 3ce8d2d（C = fix(harmony) 卡片 params.from 消费 + docs(release) F8 真机证据口径；Go 引擎源码与 dist 资产未改），
          内嵌 WebUI 缓存戳固定 1.4.17.20261212060346（web/dist 与 internal/webui/dist 两处 ?v= 逐字一致）
```

### 2.2 一条命令复算（PowerShell，直接粘贴即可）

```powershell
$so = 'android-shell\app\src\main\jniLibs\arm64-v8a\libxdengine.so'
(Get-FileHash $so -Algorithm SHA256).Hash.ToLower()   # 期望 df665a0bcb3dfe123a95b3c5458ba36547e1c5cbb829b086f9214e07fb35ce20
(Get-Item $so).Length                                 # 期望 33816872
(Get-Item $so).LastWriteTime.ToString('yyyy-MM-dd HH:mm:ss')  # 期望 2026-12-12 06:18:32
```

三行输出与上表逐项相等 → 出生证明成立；任一不等 → 不入库/不打包，按 `docs/build-provenance-20261211.md` §5 重跑构建并更新本表（**历史值保留并标注「旧构建」**，不覆盖）。

### 2.3 构建来源（命令原文）

本轮实际调用（仓库根执行 `powershell -File android-shell\build-engine.ps1`，退出码 0）：

```powershell
powershell -File android-shell\build-engine.ps1
# 期望输出末行：SO-STAMP=OK ver=1.4.17
# 实测（首建，戳 …060346）：size=33816872 / sha256=df665a0b…ce20 / mtime=2026-12-12 06:10:11 / 耗时 102s
# 实测（复算重建，同戳）  ：size=33816872 / sha256=df665a0b…ce20 / mtime=2026-12-12 06:18:32 / 耗时 11s
# 自检：tauri version 1.4.17 / webui dist 戳 1.4.17 / so 内嵌戳 1.4.17 → SO-STAMP=OK ver=1.4.17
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
- **so 内嵌 `internal/webui/dist`**：只改 `web/dist` 不重建 so → APK 里仍是旧 WebUI（真机曾出现「我的」页显示 v1.4.10 的事故）。打 APK 前必须重跑本脚本；
- **本轮复算实证**：输入（dist 字节 + 戳）不变时，两次 go build 产出 **sha 完全相同**（仅 mtime 变）→ `-trimpath` 起的可复现性成立。

### 2.4 复现 + 校验（完整口径见 `docs/build-provenance-20261211.md`）

```powershell
cd XDownload
git checkout 3ce8d2d                                 # C：审核整改后的最终源码提交
# 可选：确认两处缓存戳一致（期望两行同值 1.4.17.20261212060346）
Select-String -Path web\dist\index.html,internal\webui\dist\index.html -Pattern '\?v=[^"]+' -AllMatches
powershell -NoProfile -ExecutionPolicy Bypass -File .\android-shell\build-engine.ps1
(Get-FileHash .\android-shell\app\src\main\jniLibs\arm64-v8a\libxdengine.so -Algorithm SHA256).Hash.ToLower()
# 期望 df665a0bcb3dfe123a95b3c5458ba36547e1c5cbb829b086f9214e07fb35ce20（= 2.1 的 sha256）
```

- **注意**：`internal/webui/dist/index.html` 的 `?v=` 戳由构建流程写入（`build-single-portable.ps1` 1/5 步按当前时间重新生成）。**要得到与本表逐字节相同的 so，必须先把两处戳固定为 `1.4.17.20261212060346`**；换戳则是另一份合法二进制（size 相同、sha 不同），须在 §1 另行登记。
- 复现/校验/embed 一致性判定全文：**[docs/build-provenance-20261211.md](docs/build-provenance-20261211.md)**
  （§1 产物身份 · §2 构建来源 · §3 复现方式 · §5 与源码一致性判定及当前实测结论 · §6 与发布流程的关系）。
- so **不在**发布物白名单（`dist\v<v>\SHA256SUMS.txt` / `latest.json` 均不含它），`release-evidence.ps1` 只打印其 size/mtime/sha 供人读，**不参与** `EVIDENCE=OK/FAIL` 判定；so 只随 APK 走。

---
## 3. 维护约定

1. **新增二进制**：在本文件 §1 表格追加一行，并在提交信息里带上 sha256 与构建命令；三要素不全不予提交。
2. **重构建同一产物**：更新 §1 对应行的 sha256/size/mtime/源提交，旧值移入"历史值（旧构建）"备注，禁止静默覆盖。
3. **判定顺序**：`Get-FileHash` 复算 → 比 §1 → 不等即按 `docs/build-provenance-20261211.md` §5 处置（重跑构建 + 更新指纹）。
4. **禁止**用"尺寸相同/时间更新"推断正本（`AGENTS.md` 可信度原则）；只认哈希 + 构建来源。

_建立：2026-12-11（v1.4.14 收尾）；源文档：`docs/build-provenance-20261211.md`。最近更新：2026-12-12（v1.4.17 第三方审核整改后自 C 重建，四件指纹重测 + 可复算自证）。_
