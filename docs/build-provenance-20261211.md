# 二进制来源证明：`libxdengine.so`（2026-12-11 入库）

> 目的：给「已入库的二进制」留下可复算的来源档案——**谁构建的、用什么命令、对应哪次提交、怎么复现、怎么判定它与源码是否一致**。
> 依据：`XDownload/AGENTS.md` §构建链坑位「可信度原则」（归档位/构建位都不能默认可信，只认可复算证据）+ 第 1 条（改 web 资源不重建 so，APK 里仍是旧 WebUI）。
> 本文件只描述**已入库**产物与判定方法，不含私钥、不含可执行内容。
> 统一登记表（三要素 + 一条命令复算 + 「入库二进制必须给出生证明」规则）：仓库根 **[BUILD-MANIFEST.md](../BUILD-MANIFEST.md)**；本文件提供完整判定与复现口径。

---

## 1. 产物身份（实测，2026-12-11 22:2x 复算）

| 项 | 值 |
|---|---|
| 路径 | `android-shell/app/src/main/jniLibs/arm64-v8a/libxdengine.so` |
| SHA-256 | `e38344b5298b95db54dc2f688d0f15d3513fb1c5e5273eea4f7f55a516c99084` |
| 大小 | `33,816,872` B（32.25 MiB） |
| mtime | `2026-12-11 20:31:51` |
| 目标平台 | Android / arm64-v8a（`GOOS=android` `GOARCH=arm64` `CGO_ENABLED=0`，纯静态、无 libc 依赖） |
| 入库状态 | 已入库（`git log -1 --format=%h -- android-shell/app/src/main/jniLibs` → `ee00093`） |

复算命令：

```powershell
$so = 'XDownload\android-shell\app\src\main\jniLibs\arm64-v8a\libxdengine.so'
Get-FileHash $so -Algorithm SHA256            # 期望 e38344b5…c99084
(Get-Item $so).Length                          # 期望 33816872
(Get-Item $so).LastWriteTime                   # 期望 2026-12-11 20:31:51
```

---

## 2. 构建来源

- **构建脚本**：`android-shell/build-engine.ps1`（脚本头注释：Go → `app\src\main\jniLibs\arm64-v8a\libxdengine.so`）
- **构建环境**（脚本第 18-20 行，`Push-Location $GoRepo` 后设置，构建完即清理）：

  ```powershell
  $env:GOOS        = "android"
  $env:GOARCH      = "arm64"
  $env:CGO_ENABLED = "0"
  ```

- **构建命令**（脚本第 24 行，逐字）：

  ```powershell
  go build -trimpath -ldflags "-s -w -checklinkname=0" -o $out .\cmd\XDownload
  ```

  - `-trimpath`：去掉本机绝对路径，保证不同机器构建可复现；
  - `-ldflags "-s -w"`：去符号表/DWARF（体积从 ~40MB 降到 33.8MB 量级）；
  - `-checklinkname=0`：`anacrolix/torrent` 依赖链上的 `github.com/wlynxg/anet` 在 `GOOS=android` 下会触发 `//go:linkname` 检查，必须关闭（脚本第 21-23 行有同样说明）。
- **源树提交**：

  ```powershell
  git -C XDownload log -1 --format='%h %H %ad' --date=iso -- cmd internal
  # ee00093 ee00093541ae9141b39760061ee9278708933eec 2026-12-11 22:03:49 +0800  feat(mobile): M3/M4 手机能力与引擎能力补齐
  ```

  即引擎源码（`cmd/`、`internal/`）最后落在 **`ee00093`**（完整 `ee00093541ae9141b39760061ee9278708933eec`）。
  注：仓库 HEAD 更靠后（`c6cbe78`，2026-12-11 22:07，只动发布脚本与站点），**未触及 `cmd/`、`internal/`**，so 的源码基线与 `ee00093` 等价。
  再注：`internal/webui/dist` 最后提交同样是 `ee00093`；该目录**被 embed 进 so**（Go `embed`），所以它是 so 身份的一部分（见 §5）。

---

## 3. 复现方式（从源码重建同一份 so）

```powershell
cd XDownload
git checkout ee00093            # 严格复现「当初的源树」；若只为验证一致性，工作树干净即可省此步
powershell -NoProfile -ExecutionPolicy Bypass -File .\android-shell\build-engine.ps1
# 脚本内部：Push-Location <仓库根> → 设 GOOS/GOARCH/CGO_ENABLED → go build … -o android-shell\app\src\main\jniLibs\arm64-v8a\libxdengine.so
Get-FileHash .\android-shell\app\src\main\jniLibs\arm64-v8a\libxdengine.so -Algorithm SHA256
```

`build-engine.ps1` 的 `-GoRepo` 默认值已是**仓库根**（2026-12-11 修正；此前会拼成 `XDownload\XDownload` 导致 `Push-Location` 失败、需手传 `-GoRepo`），因此不需要额外参数。

---

## 4. 用途与约束

1. **用途**：Android 壳（`android-shell`）内嵌的引擎可执行体。APK 打包时随 `jniLibs/arm64-v8a/` 进包，壳以子进程方式运行它（与 Windows/鸿蒙侧同一份 `cmd/XDownload` 实现），并**内嵌 `internal/webui/dist`**——即 APK 里的 WebUI 来自这份 so，不来自 APK 内的独立 web 资源。
2. **不入发布物清单**：`scripts/release.ps1` 的 3/9 白名单（8 件套）不含任何 `.so`；`dist\v<ver>\SHA256SUMS.txt` 与 `latest.json` 也不含它。`scripts/release-evidence.ps1` 只是**打印**它的哈希（供人读），**不参与** `EVIDENCE=OK/FAIL` 判定。
   → 结论：**so 只随 APK 走**；改 so 不需要、也不允许动 exe/OTA 清单。
3. **禁止情形**：
   - 只改 `internal/webui/dist` 而不重跑 `build-engine.ps1` → APK 里仍是旧 WebUI（真机曾出现「我的」页版本号显示 v1.4.10 的事故）；
   - 拿 `dist\` 里的 so（若存在）替代入库 so 打 APK —— 构建位/归档位都不能默认可信，判定见 §5。

---

## 5. 与源码是否一致：判定方法与当前实测结论

### 5.1 判定方法（唯一可靠做法：重跑 + 比哈希）

so 的输入 = `cmd/` + `internal/`（其中 `internal/webui/dist` 以字节形式 embed）。因此：

```powershell
# ① 记录当前入库 so 的哈希
$so = 'android-shell\app\src\main\jniLibs\arm64-v8a\libxdengine.so'
$before = (Get-FileHash $so -Algorithm SHA256).Hash
# ② 从当前源树重建（覆盖同一个输出路径）
powershell -NoProfile -ExecutionPolicy Bypass -File .\android-shell\build-engine.ps1
$after = (Get-FileHash $so -Algorithm SHA256).Hash
# ③ 一致 → 两个哈希相等（-trimpath 保证可复现）；不等 → 入库 so 不是当前源树构建的
"before=$before"; "after =$after"; "same=" + ($before -eq $after)
```

**辅助判据（不判等，只提示）**：

- so 的 mtime **必须晚于** `cmd/`、`internal/`（含 `internal/webui/dist`）里最新被改文件的 mtime，否则一定是旧产物；
- `git log -1 --format=%h -- cmd internal internal/webui` 给出的提交，应 ≥ so 构建时刻对应的提交；
- 反例教训（`AGENTS.md` 可信度原则）：**同尺寸不同字节**、mtime 更新都不代表正本，只能靠哈希。

### 5.2 当前实测（2026-12-11 22:2x）：**入库 so 的 embed WebUI 落后于工作树**

从 so 中直接抽出被 embed 的 `index.html`（`<!DOCTYPE html` … `</html>`，off=`12,438,176`）与工作树版本逐字节比对：

| 项 | 被 embed（so 内） | 工作树 / 仓库 HEAD |
|---|---|---|
| 字节数 | 34,309 B | 34,312 B |
| SHA-256 | `b2b60bd5…0d48a2c4` | `625af121…1c07487d` |
| 首个差异（offset 2745） | `app.css?v=1.4.10.20261210182236` | `app.css?v=1.4.14.20261211203408` |

- `app.js` 一致（尾部指纹在 so 中命中，off=`12,857,861`）；差异只在 `index.html` 的缓存戳（so 建于 `20:31:51`，`index.html` 于 `20:34:08` 被改写成 v1.4.14 戳）。
- **判定**：入库 so 与当前源树**不完全一致**（差 3 字节 / 1 处缓存戳）。若直接用这份 so 打 APK，WebUI 的 `app.css?v=` 仍是 v1.4.10 世代的戳（CSS 可能被旧缓存命中）。
- **处置（下次打 APK 前必做）**：重跑 `android-shell/build-engine.ps1` 覆盖 so，重算 sha 并更新本文件 §1 的指纹；本文件不改动历史值——历史值保留并标注「旧构建」。
- 复算命令（30 秒内可复现）：

  ```powershell
  $so='android-shell\app\src\main\jniLibs\arm64-v8a\libxdengine.so'
  $L1=[Text.Encoding]::GetEncoding(28591); $t=$L1.GetString([IO.File]::ReadAllBytes($so))
  $i=$t.IndexOf('<!DOCTYPE html'); $j=$t.IndexOf('</html>',$i); $e=$L1.GetBytes($t.Substring($i,($j+7)-$i))
  $c=[IO.File]::ReadAllBytes('internal\webui\dist\index.html')
  "embedded={0}B worktree={1}B" -f $e.Length,$c.Length
  # 打印首个差异处上下文即可看到 app.css?v= 戳
  ```

---

### 5.3 当前 so 缓存戳状态与修复方法（SO-STAMP-20261211，2026-12-11 23:0x 复测）

**当前状态：入库 so 内嵌 WebUI 仍停在 `v1.4.10` 世代 → 打 APK 会成为「新包 + 旧 WebUI」。尚未重建，需在下次打 APK 前处置。**

| 项 | 值（本次实测） |
|---|---|
| so 内首个 `?v=` | 字节偏移 `12,440,913` → `?v=1.4.10.20261210182236` |
| `internal/webui/dist/index.html` 缓存戳（2 处相同） | `?v=1.4.14.20261211203408` |
| `desktop/src-tauri/tauri.conf.json` → `version` | `1.4.14` |
| 判定 | `SO-STAMP=MISMATCH so=1.4.10 webui=1.4.14 target=1.4.14`（so 内**找不到** `?v=1.4.14.`） |

一条命令复测（不编译、不重写 so，约 2 秒）：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\android-shell\build-engine.ps1 -StampCheckOnly
# 当前输出（末两行）：
#   so 内嵌戳       : 1.4.10   (33816872 bytes; …\libxdengine.so)
#   SO-STAMP=MISMATCH so=1.4.10 webui=1.4.14 target=1.4.14
# exit=1（throw 附带修复提示）
```

**修复方法（顺序不可换）**：

1. **先把 WebUI 产物同步到 embed 源**：`web/dist`（新构建的 dist）→ `internal/webui/dist`，确认其中 `index.html` 的 `app.css?v=<ver>.` 的 `<ver>` 已等于 `desktop/src-tauri/tauri.conf.json` 的 `version`（本次目标 `1.4.14`）；
2. **重跑引擎构建**：`powershell -NoProfile -ExecutionPolicy Bypass -File .\android-shell\build-engine.ps1`——构建结束后脚本**自动**做 SO-STAMP 自检（`SO-STAMP=OK ver=1.4.14` 才通过，否则 `throw`）；
3. **复算并登记新指纹**：`Get-FileHash` + `Length` + `LastWriteTime` 更新本文 §1 与仓库根 `BUILD-MANIFEST.md`（§1 现有的 `e38344b5…c99084 / 33,816,872 / 20:31:51` 标注为「旧构建」，历史值不删除）；
4. **复核**：再跑一次 `-StampCheckOnly`，必须 `SO-STAMP=OK ver=<ver>`、exit 0。

**已自动化的两道闸（本次新增，杜绝复发）**：

| 位置 | 行为 | 强度 |
|---|---|---|
| `android-shell/build-engine.ps1`（构建后） | 读 `internal/webui/dist/index.html` 首个 `?v=<ver>.<stamp>` 的 ver 段，与 `tauri.conf.json` 的 `version` 比对，并字节搜索新 so 是否含 `?v=<ver>.`；不一致 → `SO-STAMP=MISMATCH so=… webui=… target=…` + `throw` | **硬失败**（不给旧 WebUI 入库机会）；`-StampCheckOnly` 可跳过编译单跑 |
| `scripts/release.ps1` 0b/9 | 检查**已入库** so 是否含 `?v=<本次发布版本>.`：含 → `PREFLIGHT so-stamp=OK`；不含 → 黄字 `PREFLIGHT so-stamp=STALE（APK 会是新包旧 WebUI；打 APK 前请重跑 android-shell/build-engine.ps1）` + RLog | **警告级**（exe/OTA 发布链不依赖 so，不 throw） |

> 与 §5.2 的关系：§5.2 记录的是「当时手工抽取 embed 字节」的一次性取证；§5.3 给出**可复跑**的判定入口（`-StampCheckOnly`）与修复步骤，并把同一判据前置进构建与发布两条链。

---

## 6. 与发布流程的关系（本次新增的硬闸）

- `scripts/release.ps1` 3b/9「发布证据硬闸」在任何远端写入之前调用 `scripts/release-evidence.ps1`；`EVIDENCE=FAIL` 即中止。
- so **不在**该硬闸的清单校验范围内（它不是发布物），但 `release-evidence.ps1` 会**打印它的 size/mtime/sha**——凡与本文档 §1 记录不一致，按「中间构建作废」处理并更新本文档。
- 打 APK 属于移动端发布链，判据（`AGENTS.md` 第 1 条）：装包后「我的」页版本号 = 目标版本号；否则先执行 §5.2 的处置。
- **evidence-gate 跳过的留痕口径（SKIP-REASON-20261211）**：`release.ps1 -SkipEvidenceGate` 现在**必须**配 `-SkipEvidenceReason "<理由>"`（缺则 0/9 `throw`，无环境变量隐式放行）；跳过时 release-log 记 `证据门禁被跳过；理由：<reason>`，审计 grep 该串即可查到"谁因为什么绕过了证据门禁"。
- **so 缓存戳 preflight（SO-STAMP-20261211）**：`release.ps1` 新增 0b/9，对**已入库** so 做 `?v=<Version>.` 检查——含则打印 `PREFLIGHT so-stamp=OK`，陈旧则黄字 `PREFLIGHT so-stamp=STALE（APK 会是新包旧 WebUI；打 APK 前请重跑 android-shell/build-engine.ps1）` 并写 release-log，**不 throw**（exe/OTA 发布链不依赖 so）；构建侧硬闸与修复步骤见 §5.3。
- **OTA 留痕增强（2026-12-11 追加）**：3b/9 豁免的 release-log 条目改为 `GATE=WARN(ota-pending) 发布于 <yyyy-MM-ddTHH:mm:ss+08:00>，预计 ≤30min 内由 7b/9 复验闭环`（stdout 仍保留精确串 `GATE=WARN(ota-pending)` 供 grep）；7b/9 复验成功后把本次 evidence 的 `BASELINE-OK=n / NOT-BASELINE=m / rebuilt-after-release=k` 计数行与 `EVIDENCE=OK` 追加进 release-log；`-SkipSite` 时明确记「本次未部署站点，OTA 未推进；发布闭环需在部署后手动补跑 release-evidence 并追加 release-log」。

---

## 7. 附带清理：鸿蒙侧 `rawfile/index.html` 已移除（免二次考古）

`harmony/entry/src/main/resources/rawfile/index.html` 已无引用（`git grep "rawfile/index.html" -- harmony` 零命中），WebUI 统一由引擎内嵌 dist 提供，故于 v1.4.13/v1.4.14 提交中移除（最后一次改动该路径的提交 = `ee00093`）；如需考古无需再 grep。

> 与本文档的关系：这条清理正是「WebUI 只从 so 内嵌 dist 提供」的直接推论（见 §4.1）——so 是 WebUI 的唯一来源，鸿蒙壳不再需要独立 `rawfile/index.html` 副本，避免"改了一份、另一份遗漏"的双份资产问题。
> 入库二进制的统一登记表（含本文档 §1 的三要素 + 一条命令复算）见仓库根 **[BUILD-MANIFEST.md](../BUILD-MANIFEST.md)**。

---

## 附录：本次核实的命令与原始输出（节选）

```text
> Get-FileHash …\libxdengine.so -Algorithm SHA256
e38344b5298b95db54dc2f688d0f15d3513fb1c5e5273eea4f7f55a516c99084   length=33816872   mtime=2026-12-11 20:31:51

> git -C XDownload log -1 --format='%h %H %ad %s' --date=iso -- cmd internal
ee00093 ee00093541ae9141b39760061ee9278708933eec 2026-12-11 22:03:49 +0800 feat(mobile): M3/M4 手机能力与引擎能力补齐

> git -C XDownload log -1 --format='%h %ad' --date=iso -- android-shell/app/src/main/jniLibs
ee00093 2026-12-11 22:03:49 +0800

> build-engine.ps1:18-24
$env:GOOS = "android"; $env:GOARCH = "arm64"; $env:CGO_ENABLED = "0"
go build -trimpath -ldflags "-s -w -checklinkname=0" -o $out .\cmd\XDownload
```

_撰写：release-gate 子代理，2026-12-11 22:2x；不含任何远端写操作。_
