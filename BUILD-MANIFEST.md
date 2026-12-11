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
| 1 | `android-shell/app/src/main/jniLibs/arm64-v8a/libxdengine.so` | `bed398a8f50cb156f53471b8442b406379b5b299c0eca0a3c269fd07837c930d` | `33,816,872` | `2026-12-12 02:35:48` | `6b42f0e`（chore(build): 重建 libxdengine.so 与出生证明（v1.4.16）） | `android-shell/build-engine.ps1` |

**历史值/中间构建（已作废，仅存档，不用于任何发布）**：
1. `sha256=b466a247333567b34f729f1b49f6169594bcb41a544598901d65ee67c650b0ff` / `size=33816872` / `mtime=2026-12-12 02:16:36` / `源提交=f31bd5e` / `缓存戳=1.4.15.20261212011919` —— **作废原因：v1.4.16 重建取代**（该次为 v1.4.15 版本串下的 M4 引擎，不含 v1.4.16 的 web/dist 与版本串，指纹不再代表当前入库 so）。
2. `sha256=74ae001399375354934e8186e778c40115295086767346803b497dc94f22978a` / `size=33816872` / `mtime=2026-12-11 23:55:52` / `源提交=ea1707e` / `缓存戳=1.4.15.20261211235532` —— **作废原因：v1.4.15 发布构建**（该次构建的引擎随 v1.4.15 APK 发布；本轮 M4 重建后字节已变，指纹不再代表当前入库 so）。
3. `sha256=b9dd7d340a5aedd90b55a3d71859a1505e0b2516bbfb49947f80b5201f64d39d` / `size=33816872` / `mtime=2026-12-12 01:33:44` / `源提交=c0603a6 工作树（未提交）` —— **作废原因：M4 主体实施时的中间构建**（仅用于当时 release-evidence 预检，未发布、未入库，已被 02:16:36 重建取代）。
4. `sha256=69557a58edff6f8f1f85bd8209816b159f2c33218b7279dcc4839230a2a1a6da` / `size=33816872` / `mtime=2026-12-11 23:49:23` / `源提交=ee00093` / `缓存戳=1.4.14.20261211234147` —— 旧版 v1.4.14 引擎，作废。

> 上列五条（现行 + 4 条历史）**size 全为 33816872**、sha256 各不相同 → 正是「同尺寸可不同字节」的实例，**禁止凭 size/mtime 反推正本**，只认 sha256 + 构建来源。

### 1.1 本轮（v1.4.16）构建产物指纹——**未入库**，仅随发布/归档使用

| 产物 | sha256 | size (B) | mtime | 构建命令 |
|---|---|---|---|---|
| `android-shell/app/build/outputs/apk/debug/app-debug.apk` | `b027a4cd6f2fd9435730b2393cc3cbb65cbe8721ae921b9c9fe9f47d23c47361` | `15,924,458` | `2026-12-12 02:38:03` | `cd android-shell; .\gradlew.bat :app:testDebugUnitTest :app:assembleDebug --console=plain` |
| `harmony/entry/build/default/outputs/default/entry-default-signed.hap` | `4346ea59ee6277f54ca85c5adb1bd5bb7d151f3dd934d8228905898cfeeacf82` | `344,252` | `2026-12-12 02:39:20` | `hvigorw assembleHap --mode module -p product=default -p buildMode=debug --no-daemon` |

- APK 元数据（本轮实测）：`versionCode=1041600` / `versionName=1.4.16` / `applicationId=cn.xdownload.mobile`（`aapt2 dump badging` 与 `build/outputs/apk/debug/output-metadata.json` 双向一致）。
- APK 内 `lib/arm64-v8a/libxdengine.so` 与入库 so **逐字节一致**（P04 校验：`sha256=bed398a8…930d` 双侧相等，entry size=33816872 / compressed=12454055）。
- **WebUI 已进 so 的双证据（本轮实测）**：① APK 内 `classes3.dex` 含 `nxdOpenTasks`（3 处，file offset `0x15837`/`0x1CC8A`/`0x1CC9F`）；② **so 内含 `nxdOpenTasks` 字符串 2 处** → 引擎内嵌 WebUI dist，非旧 dist。
- 单测：`:app:testDebugUnitTest` **21/0**（`SafPathMapperTest` 17 + `WidgetProgressTest` 4，failures=0 errors=0 skipped=0，取自 `app/build/test-results/testDebugUnitTest/*.xml`）。
- HAP 本轮**已重建**（`hvigorw assembleHap` → BUILD SUCCESSFUL，32s745ms）；HAP 内 `module.json` 实测 `app.versionCode=1041600` / `app.versionName=1.4.16` / `bundleName=cn.xdownload.mobile`，且 `extensionAbilities` 含 `SpeedCardAbility`（`type=form`，metadata `resource=$profile:form_config`），HAP 内实体 `resources/base/profile/form_config.json`（312 B，form `speed_card`）存在。
- APK/HAP 位于 `build/` 输出位（`.gitignore` 忽略），**不入库**，无需 §1 出生证明；指纹在此留档以便与发布侧双向核对。
- APK 历史值（**已作废，仅存档**）：
  1. `sha256=8192c3a786564bef021de29bd5bc0536273a2d96c125543787b6fff45e2098f7` / `size=16,191,812` / `mtime=2026-12-12 02:26:00` —— **作废原因：v1.4.15 版本串下的构建**（含旧 so `b466a247…b0ff`）；本轮 v1.4.16 重建后 size 与 sha 均已变，指纹不再代表当前 APK。
  2. `sha256=bfefe9308114d313a5b90b8de84dacfd0c26e73eab2c399f47f37515ec9bdb78` / `size=16,191,812` / `mtime=2026-12-12 02:16:59` —— 作废原因：**M4 小组件空闲回落最小修复**（仅改 `DownloadForegroundService.kt` 一个文件，补「活动→空闲」边沿小组件补刷）后重建；size 相同但字节不同（再次印证「同尺寸可不同字节」），so 未重建（`sha256=b466a247…b0ff` 前后一致，APK 内 entry 亦一致）。
- HAP 历史值（**已作废，仅存档**）：`sha256=6dce2e64d47a85709451cc5141e102ee6fb8435971e0a3fd842ca4f04c564e77` / `size=270,745` / `mtime=2026-12-11 23:57:26` —— **作废原因：v1.4.15 版本串下的 HAP**；本轮 v1.4.16 重建后含 F8 卡片完整资源，size 变大、sha 全变，指纹不再代表当前 HAP。

---

## 2. `libxdengine.so` 出生证明（Android 引擎，arm64-v8a）

### 2.1 三要素（逐字可复算）

```text
path    = android-shell/app/src/main/jniLibs/arm64-v8a/libxdengine.so
sha256  = bed398a8f50cb156f53471b8442b406379b5b299c0eca0a3c269fd07837c930d
size    = 33816872 B  (32.25 MiB)
mtime   = 2026-12-12 02:35:48
source  = 6b42f0e (chore(build): 重建 libxdengine.so 与出生证明（v1.4.16）；构建自 999abec 工作树 = v1.4.16 版本串提交)；由 build-engine.ps1 重建（改动含 web/dist 与 internal/webui/dist，缓存戳 1.4.16.20261212023021）；构建自检 SO-STAMP=OK ver=1.4.16
```

> 历史值/中间构建（**全部作废，仅存档**）：
> ① `sha256=b466a247333567b34f729f1b49f6169594bcb41a544598901d65ee67c650b0ff` / `mtime=2026-12-12 02:16:36` / `源提交=f31bd5e` / `缓存戳=1.4.15.20261212011919`（v1.4.15 版本串下的 M4 引擎，已被 v1.4.16 重建取代）；
> ② `sha256=74ae001399375354934e8186e778c40115295086767346803b497dc94f22978a` / `mtime=2026-12-11 23:55:52` / `源提交=ea1707e` / `缓存戳=1.4.15.20261211235532`（v1.4.15 发布构建）；
> ③ `sha256=b9dd7d340a5aedd90b55a3d71859a1505e0b2516bbfb49947f80b5201f64d39d` / `mtime=2026-12-12 01:33:44`（M4 主体实施时的中间构建，未发布）；
> ④ `sha256=69557a58…a6da` / `mtime=2026-12-11 23:49:23` / `源提交=ee00093` / `缓存戳=1.4.14.20261211234147`（旧版 v1.4.14）。

### 2.2 一条命令复算（PowerShell，直接粘贴即可）

```powershell
$so = 'android-shell\app\src\main\jniLibs\arm64-v8a\libxdengine.so'
(Get-FileHash $so -Algorithm SHA256).Hash.ToLower()   # 期望 bed398a8f50cb156f53471b8442b406379b5b299c0eca0a3c269fd07837c930d
(Get-Item $so).Length                                 # 期望 33816872
(Get-Item $so).LastWriteTime.ToString('yyyy-MM-dd HH:mm:ss')  # 期望 2026-12-12 02:35:48
```

三行输出与上表逐项相等 → 出生证明成立；任一不等 → 不入库/不打包，按 `docs/build-provenance-20261211.md` §5 重跑构建并更新本表（**历史值保留并标注「旧构建」**，不覆盖）。

### 2.3 构建来源（命令原文）

本轮实际调用（仓库根执行，耗时 118s，退出码 0）：

```powershell
powershell -File android-shell\build-engine.ps1
# 期望输出末行：SO-STAMP=OK ver=1.4.16
# 实测：size=33816872 / sha256=bed398a8f50cb156f53471b8442b406379b5b299c0eca0a3c269fd07837c930d / mtime=2026-12-12 02:35:48
# 自检：tauri version 1.4.16 / webui dist 戳 1.4.16 / so 内嵌戳 1.4.16 → SO-STAMP=OK ver=1.4.16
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
- **so 内嵌 `internal/webui/dist`**：只改 `web/dist` 不重建 so → APK 里仍是旧 WebUI（真机曾出现「我的」页显示 v1.4.10 的事故）。打 APK 前必须重跑本脚本。

### 2.4 复现 + 校验（完整口径见 `docs/build-provenance-20261211.md`）

```powershell
cd XDownload
git checkout 6b42f0e                                   # 源提交 = 本轮 v1.4.16 重建提交（chore(build): 重建 libxdengine.so 与出生证明）
powershell -NoProfile -ExecutionPolicy Bypass -File .\android-shell\build-engine.ps1
(Get-FileHash .\android-shell\app\src\main\jniLibs\arm64-v8a\libxdengine.so -Algorithm SHA256).Hash.ToLower()
# 期望 bed398a8f50cb156f53471b8442b406379b5b299c0eca0a3c269fd07837c930d（= 2.1 的 sha256）→ 入库 so 与源一致（-trimpath 保证可复现）
```

- 复现/校验/embed 一致性判定全文：**[docs/build-provenance-20261211.md](docs/build-provenance-20261211.md)**
  （§1 产物身份 · §2 构建来源 · §3 复现方式 · §5 与源码一致性判定及当前实测结论 · §6 与发布流程的关系）。
- so **不在**发布物白名单（`dist\v<v>\SHA256SUMS.txt` / `latest.json` 均不含它），`release-evidence.ps1` 只打印其 size/mtime/sha 供人读，**不参与** `EVIDENCE=OK/FAIL` 判定；so 只随 APK 走。

---

## 3. 维护约定

1. **新增二进制**：在本文件 §1 表格追加一行，并在提交信息里带上 sha256 与构建命令；三要素不全不予提交。
2. **重构建同一产物**：更新 §1 对应行的 sha256/size/mtime/源提交，旧值移入"历史值（旧构建）"备注，禁止静默覆盖。
3. **判定顺序**：`Get-FileHash` 复算 → 比 §1 → 不等即按 `docs/build-provenance-20261211.md` §5 处置（重跑构建 + 更新指纹）。
4. **禁止**用"尺寸相同/时间更新"推断正本（`AGENTS.md` 可信度原则）；只认哈希 + 构建来源。

_建立：2026-12-11（v1.4.14 收尾）；源文档：`docs/build-provenance-20261211.md`。_
