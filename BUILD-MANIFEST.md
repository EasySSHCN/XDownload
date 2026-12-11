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
| 1 | `android-shell/app/src/main/jniLibs/arm64-v8a/libxdengine.so` | `74ae001399375354934e8186e778c40115295086767346803b497dc94f22978a` | `33,816,872` | `2026-12-11 23:55:52` | `ea1707e` | `android-shell/build-engine.ps1` |

**历史值（旧构建，已被上表 v1.4.15 重建取代，仅存档不用于任何发布）**：
`sha256=69557a58edff6f8f1f85bd8209816b159f2c33218b7279dcc4839230a2a1a6da` / `size=33816872` / `mtime=2026-12-11 23:49:23` / `源提交=ee00093` / `缓存戳=1.4.14.20261211234147`（旧版 v1.4.14 引擎，**尺寸与新版相同但字节不同** → 正是"同尺寸可不同字节"的实例，禁止凭 size/mtime 反推正本）。

### 1.1 本轮（v1.4.15）构建产物指纹——**未入库**，仅随发布/归档使用

| 产物 | sha256 | size (B) | mtime | 构建命令 |
|---|---|---|---|---|
| `android-shell/app/build/outputs/apk/debug/app-debug.apk` | `b2fca1986223a0a79467d24c1d42bd2df83372844c63e14deccee7348e090372` | `15,906,286` | `2026-12-11 23:56:39` | `.\gradlew.bat :app:assembleDebug --console=plain` |
| `harmony/entry/build/default/outputs/default/entry-default-signed.hap` | `6dce2e64d47a85709451cc5141e102ee6fb8435971e0a3fd842ca4f04c564e77` | `270,745` | `2026-12-11 23:57:26` | `hvigorw assembleHap --mode module -p product=default -p buildMode=debug --no-daemon` |

- APK 内 `lib/arm64-v8a/libxdengine.so` 与入库 so **逐字节一致**（P04 校验：`sha256=74ae0013…978a` 双侧相等，entry size=33816872 / compressed=12452745）。
- APK/HAP 位于 `build/` 输出位（`.gitignore` 忽略），**不入库**，无需 §1 出生证明；指纹在此留档以便与发布侧双向核对。

---

## 2. `libxdengine.so` 出生证明（Android 引擎，arm64-v8a）

### 2.1 三要素（逐字可复算）

```text
path    = android-shell/app/src/main/jniLibs/arm64-v8a/libxdengine.so
sha256  = 74ae001399375354934e8186e778c40115295086767346803b497dc94f22978a
size    = 33816872 B  (32.25 MiB)
mtime   = 2026-12-11 23:55:52
source  = ea1707e (v1.4.15 版本串 bump 提交) 之后由 build-engine.ps1 重建；改动含 web/dist 与 internal/webui/dist（缓存戳 1.4.15.20261211235532）；构建自检 SO-STAMP=OK ver=1.4.15
```

> 旧构建（v1.4.14）：`sha256=69557a58…a6da` / `mtime=2026-12-11 23:49:23` / `源提交=ee00093` / `缓存戳=1.4.14.20261211234147` —— 已被本轮重建取代，**仅存档**。

### 2.2 一条命令复算（PowerShell，直接粘贴即可）

```powershell
$so = 'android-shell\app\src\main\jniLibs\arm64-v8a\libxdengine.so'
(Get-FileHash $so -Algorithm SHA256).Hash.ToLower()   # 期望 74ae001399375354934e8186e778c40115295086767346803b497dc94f22978a
(Get-Item $so).Length                                 # 期望 33816872
(Get-Item $so).LastWriteTime.ToString('yyyy-MM-dd HH:mm:ss')  # 期望 2026-12-11 23:55:52
```

三行输出与上表逐项相等 → 出生证明成立；任一不等 → 不入库/不打包，按 `docs/build-provenance-20261211.md` §5 重跑构建并更新本表（**历史值保留并标注「旧构建」**，不覆盖）。

### 2.3 构建来源（命令原文）

构建脚本 `android-shell/build-engine.ps1`（默认 `$GoRepo = 仓库根`，无需额外参数）：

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
git checkout ea1707e                                   # 严格复现当初源树（仅验证一致性时工作树干净即可）
powershell -NoProfile -ExecutionPolicy Bypass -File .\android-shell\build-engine.ps1
(Get-FileHash .\android-shell\app\src\main\jniLibs\arm64-v8a\libxdengine.so -Algorithm SHA256).Hash.ToLower()
# 与 2.1 的 sha256 相等 → 入库 so 与源提交一致（-trimpath 保证可复现）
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
