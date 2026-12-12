# XDownload v1.4.19 发布前置「五样」核算（只读）

- 核算时间：2026-12-12 21:05–21:12（Asia/Shanghai）
- 核算口径：**只读**。未构建、未签名、未部署、未发布、未改动任何产物与需求池。
- 数据来源：本机实测（`Get-FileHash` / `(Get-Item).Length` / 线上 GET 回读）。
- 源码状态：`git log -1` = `6dc3976 2026-12-12 21:01:39 +0800 chore(build): v1.4.19 重建与出生证明`，工作树干净。
- 说明：`Get-FileHash` 输出为大写，下文统一转小写书写（与 `SHA256SUMS.txt` / `latest.json` 口径一致）；体积一律取 `(Get-Item <path>).Length`（等价 `Get-ItemLength`，PowerShell 无同名 cmdlet）。

---

## 1. 四端哈希与体积（实测复算）

```powershell
$root='B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload'
foreach($f in @('android-shell\app\build\outputs\apk\debug\app-debug.apk',
                'harmony\entry\build\default\outputs\default\entry-default-signed.hap',
                'android-shell\app\src\main\jniLibs\arm64-v8a\libxdengine.so')){
  $p=Join-Path $root $f; $it=Get-Item -LiteralPath $p
  "RESULT|{0}|size={1}|sha256={2}|mtime={3:yyyy-MM-dd HH:mm:ss}" -f $f,$it.Length,(Get-FileHash -LiteralPath $p -Algorithm SHA256).Hash.ToLower(),$it.LastWriteTime
}
```

结果（实测）：

| # | 端 | 路径 | size (B) | sha256 | mtime |
|---|---|---|---|---|---|
| 1 | Windows exe | `dist/v1.4.19/XDownload-1.4.19-portable.exe` | — | — | — |
| 2 | Android APK | `android-shell/app/build/outputs/apk/debug/app-debug.apk` | 15,928,170 | `1207784a41da4f26c8df06ac263a3b3a40e5aa7e76e15d1ce00866e0ce252b07` | 2026-12-12 20:54:02 |
| 3 | HarmonyOS HAP | `harmony/entry/build/default/outputs/default/entry-default-signed.hap` | 402,817 | `19f74b4c4099b555bb15219d8713c2c43b2cc601352d974f2bd078c764753df4` | 2026-12-12 20:59:19 |
| 4 | Android 引擎 so（已入库） | `android-shell/app/src/main/jniLibs/arm64-v8a/libxdengine.so` | 33,816,872 | `1b4a7fdd3f9d590eb00a2e1f890efe933af2a7a803654d0a062a5e0a92d8544b` | 2026-12-12 20:41:56 |

**exe 待流水线生成**。实测确认本机不存在任何 v1.4.19 版 exe / dist 目录 / 归档目录：

```powershell
Test-Path 'dist\v1.4.19'            # False
Test-Path '软件端\v1.4.19'          # False
Get-ChildItem -Recurse -Filter 'XDownload-1.4.19*' -File | Select-Object FullName
# （无输出：磁盘上不存在 XDownload-1.4.19-portable.exe / .sig / 源码包）
```

即 exe / `.sig` / `latest.json` / `SHA256SUMS.txt` 四行**只能由 `scripts/release.ps1` 在 2/9–4/9 产出**，本报告不复算、不预填。

旁证三条（同一次实测）：

```powershell
findstr /C:"1.4.19.20261212203517" "android-shell\app\src\main\jniLibs\arm64-v8a\libxdengine.so"
# <link rel="stylesheet" href="app.css?v=1.4.19.20261212203517">
# <script src="app.js?v=1.4.19.20261212203517"></script>      （findstr exit=0 → so 内嵌戳确为 1.4.19）
```

- 入库 so 哈希 `1b4a7fdd…544b` 与 `BUILD-MANIFEST.md` §1.1 登记值**逐字节一致**（清单值 = 本次实测值，非沿用旧值）。
- APK `1207784a…2b07` / 15,928,170 B、HAP `19f74b4c…3df4` / 402,817 B 亦与 `BUILD-MANIFEST.md` §1.1 一致。
- APK/HAP 的 `versionName=1.4.19` 属构建产物内证，`BUILD-MANIFEST.md:45/48` 已由 `aapt2 dump badging` 与解包 `module.json` 取证；本报告只复算**哈希/体积/mtime**，未重复解包。

---

## 2. 四行回读预期（发布后逐项核对表）

### 2.1 本地现状（实测，发布前基线）

```powershell
Get-Content website\version.txt -Raw ; [IO.File]::ReadAllBytes('website\version.txt') | % { $_.ToString('X2') }
Get-Content website\versions\latest.json -Raw
Select-String -Path website\assets\js\main.js -Pattern 'SOFTWARE_VERSION|SITE_VERSION'
```

| 文件 | size | sha256 | mtime | 版本串现状 |
|---|---|---|---|---|
| `website/version.txt` | 9 B（`76 31 2E 34 2E 31 39 0D 0A` = `v1.4.19`+CRLF） | `9225dc293ef5fa66a5a05aaf7d06aeb94ea4d06a83374e4c7ca6ded7c4112602` | 2026-12-12 20:36:33 | **v1.4.19（已就位）** |
| `website/versions/latest.json` | 489 B | `aff1d271a9c312f7e73e84a91ef6d53d2e3772a316077f54bc51b64c0b1d90db` | 2026-12-12 09:14:21 | `"version": "1.4.18"`（**仍是上一版**） |
| `website/assets/js/main.js` | 3,855 B | `c295c93562ff34f5f42f76e8c028b8e9bbb2ff8b7b7cee72cf85ddd1c3ea2370` | 2026-12-12 20:37:48 | `SOFTWARE_VERSION="v1.4.19"` / `SITE_VERSION="v1.5.20"`（**已就位**） |

> 注意：`website/versions/latest.json` 的 sha256 `aff1d271…` 与 `dist/v1.4.18/latest.json` 的 sha256 **完全相同**（见 §3），说明本地 OTA 清单尚未推进——按 `scripts/release.ps1:100 Write-OtaManifest()`，该文件在 3/9（签名后）与 4/9 各写一次，是 exe 落盘后的派生物，**发布前不应为 1.4.19**。

### 2.2 发布后应核对的字段名与期望值

| 行 | 文件 / 位置 | 应核对的具体字段 | 期望值 |
|---|---|---|---|
| ① | `/version.txt`（本地 `website/version.txt`） | 文件全文（去 CRLF） | `v1.4.19`；HTTP 头 `Cache-Control: no-store` |
| ② | `/versions/latest.json`（本地 `website/versions/latest.json`，并与 `dist/v1.4.19/latest.json` 同字节） | `version` | `"1.4.19"` |
|  |  | `channel` | `"stable"` |
|  |  | `full.url` | `https://api.xdownload.cn/v1/update/download/v1.4.19/XDownload-1.4.19-portable.exe` |
|  |  | `full.sha256` | **= 待发布后填 exe 的 sha256**（3/9 由 `Get-FileHash` 现算，禁止预填） |
|  |  | `full.size` | **= 待发布后填 exe 的字节数**（`(Get-Item $exe).Length`） |
|  |  | `full.signature` | 128 位 hex（64 字节 Ed25519 签名的 hex 文本，取自 `XDownload-1.4.19-portable.exe.sig`，**不得二次 hex 编码**，`release.ps1:110` OTASIG-20261205） |
| ③ | `/assets/js/main.js` | `SOFTWARE_VERSION` | `"v1.4.19"`（带 `v`） |
|  |  | `SITE_VERSION` | `"v1.5.20"`（带 `v`） |
| ④ | 五下载页 + 首页版本串 | 见下表 | 全部 `v1.4.19` / `1.4.19`（历史表保留 1.4.18、1.4.17，不再出现 1.4.16） |

### 2.3 官网五下载页与首页版本串（本地现状 + 期望）

本地实测（正则 `v?1\.4\.1[0-9]` 计数）：

```powershell
foreach($p in @('website\download.html','website\en\download.html','website\zh\download.html',
                'website\tw\download.html','website\ko\download.html',
                'website\index.html','website\en\index.html')){
  $t=[IO.File]::ReadAllText((Join-Path $root $p),[Text.Encoding]::UTF8)
  "$p -> " + (([regex]::Matches($t,'v?1\.4\.1[0-9]') | % Value | Group-Object | % { $_.Name + 'x' + $_.Count }) -join ', ')
}
```

| 页面 | size | mtime | 版本命中（实测） | 应核对字段 | 期望 |
|---|---|---|---|---|---|
| `download.html`（中文主下载页） | 24,170 | 20:37:11 | `v1.4.19`×7、`1.4.19`×10、`v1.4.18`×1、`v1.4.17`×1 | `<span class="ver-badge" data-version>`、`<strong data-version>`、`.dl-file` 文件名、`data-dl` 属性、历史表第 1 行、`meta description/og/twitter`、`Get-FileHash`/`sha256sum`/`certutil` 示例行 | 新版本一律 `v1.4.19`；文件名 `XDownload-1.4.19-portable.exe`；历史表 3 行 = 1.4.19 / 1.4.18 / 1.4.17 |
| `en/download.html` | 20,143 | 20:37:14 | `v1.4.19`×10、`1.4.19`×10、`v1.4.18`×1、`v1.4.17`×1 | `<title>`、`meta description/og/twitter`、`data-version`、`dl-file`/`data-dl`、历史表、示例命令 | 同上（`Current version <strong data-version>v1.4.19`） |
| `zh/download.html`（跳转桩） | 425 | 20:36:33 | `v1.4.19`×1 | `<title>download.html moved - XDownload v1.4.19` | `v1.4.19` |
| `tw/download.html`（跳转桩） | 425 | 20:36:33 | `v1.4.19`×1 | 同上 | `v1.4.19` |
| `ko/download.html`（跳转桩） | 422 | 20:36:33 | `v1.4.19`×1 | 同上 | `v1.4.19` |
| `index.html`（中文首页） | 14,846 | 20:36:33 | `v1.4.19`×4 | `.ver-badge[data-version]`、主按钮 `span[data-version]`、`code[data-version]`、大图 `alt` | 4 处全 `v1.4.19` |
| `en/index.html`（英文首页） | 15,175 | 20:36:33 | `v1.4.19`×4 | 同上 | 4 处全 `v1.4.19` |

> 陷阱一条：中文 `download.html` 的 `<title>` 为 `下载 — XDownload`，**不含版本号**（仅英文页 title 带 `v1.4.19`）。回读时不要因中文 title 无版本串判 FAIL。

### 2.4 线上基线（本次实测，用于"发布后应有变化"的对照）

```powershell
Invoke-WebRequest -Uri 'https://xdownload.cn/version.txt' -UseBasicParsing | % Content
Invoke-WebRequest -Uri 'https://xdownload.cn/versions/latest.json' -UseBasicParsing | % Content
Invoke-WebRequest -Uri 'https://xdownload.cn/assets/js/main.js' -UseBasicParsing | % Content | Select-String 'SOFTWARE_VERSION|SITE_VERSION'
```

| 线上位置 | 实测现状（21:10） | 发布后期望 |
|---|---|---|
| `https://xdownload.cn/version.txt` | `v1.4.18`（`Cache-Control: no-store`，`Last-Modified: Sat, 12 Dec 2026 05:37:24 GMT`） | `v1.4.19` |
| `https://xdownload.cn/versions/latest.json` | `"version": "1.4.18"` / `sha256=18718f96…6ee8` / `size=33912320` | `1.4.19` + 新 exe sha256/size |
| `https://xdownload.cn/assets/js/main.js` | `SOFTWARE_VERSION="v1.4.18"` / `SITE_VERSION="v1.5.19"` | `v1.4.19` / `v1.5.20` |
| `https://xdownload.cn/` | `v1.4.18`×4 | `v1.4.19`×4 |
| `https://xdownload.cn/download.html` | `v1.4.18`×7、`1.4.18`×10、`v1.4.17`/`1.4.17`、`v1.4.16`/`1.4.16` 各 1 | `v1.4.19`×7、历史表 1.4.18/1.4.17，**1.4.16 消失** |
| `https://xdownload.cn/en/download.html` | `v1.4.18`×10、`1.4.18`×10、`v1.4.17`/`1.4.17`、`v1.4.16`/`1.4.16` 各 1 | 同上 |

结论：**本地已 bump、线上仍 1.4.18** —— 这正是 `release.ps1` 3b/9 预期会命中 `GATE=WARN(ota-pending)` 的状态（OTA 只能由 7/9 部署推进），不是缺陷。

---

## 3. SUMS 行数

### 3.1 `dist/v1.4.19/SHA256SUMS.txt` 由流水线生成（实测：现不存在）

```powershell
Test-Path 'dist\v1.4.19\SHA256SUMS.txt'   # False
```

生成逻辑（`scripts/release.ps1:292-296` 与 `:311-314` 两处终算，`3/9` + `4/9`）：

```powershell
Set-Location $dist
$lines = Get-ChildItem -File | Where-Object { $_.Name -ne 'SHA256SUMS.txt' } |
    ForEach-Object { "$((Get-FileHash $_.FullName -Algorithm SHA256).Hash.ToLower())  $($_.Name)" }
[IO.File]::WriteAllLines((Join-Path $dist 'SHA256SUMS.txt'), $lines, [Text.UTF8Encoding]::new($false))
```

即**行数 = 3/9 白名单落盘后 dist 目录内的顶层文件数（不含自身）**。白名单 8 件套见 `release.ps1:283-284`：exe / exe.sig / win32-x64-portable.zip / src.tar.gz / `xdownload-api.exe` / `latest.json` / `SHA256SUMS.txt` / `使用说明.txt`；其中 zip 与 src.tar.gz 自 v1.4.18 起不再随版发布，`使用说明.txt` 全仓无生成点（`Select-String -Path scripts\release.ps1 -Pattern '使用说明'` 仅命中白名单那一行）。

→ **v1.4.19 预期 4 行**：`XDownload-1.4.19-portable.exe` / `XDownload-1.4.19-portable.exe.sig` / `xdownload-api.exe` / `latest.json`。

### 3.2 历史对照：`dist/v1.4.18/SHA256SUMS.txt` 实测 4 行

```powershell
[IO.File]::ReadAllLines('dist\v1.4.18\SHA256SUMS.txt')   # 返回 4 个元素
[IO.File]::ReadAllLines('dist\v1.4.18\SHA256SUMS.txt').Count   # 4
```

```
aff1d271a9c312f7e73e84a91ef6d53d2e3772a316077f54bc51b64c0b1d90db  latest.json
18718f962215011680e6047fc9d13ab01c0518e9bfabe218aaf26259c6ba6ee8  XDownload-1.4.18-portable.exe
109e332a9c01ae3b4f3d3b152bedb460d9bcdb231c5e9613e0f74df11be5d042  XDownload-1.4.18-portable.exe.sig
709db7488981aa91a483136b95861e6ab79843b0952f3062a2134b4978164a98  xdownload-api.exe
```

- 行数：**4**；文件清单：`latest.json` / `XDownload-1.4.18-portable.exe` / `XDownload-1.4.18-portable.exe.sig` / `xdownload-api.exe`。
- `v1.4.17` 与 `v1.4.16` 同为 4 行（实测 `…ReadAllLines(...).Count` = 4 / 4），口径稳定。
- `dist/v1.4.18/` 顶层实有文件亦为这 4 件 + 自身 SUMS（`Get-ChildItem dist\v1.4.18 -File`）。
- **卫生项**：`dist/v1.4.18/` 下有一个 `config/` 子目录（WebView2 运行时残留，`EBWebView` 缓存/History），非发布物。3/9 白名单校验 `Get-ChildItem $dist`（含目录）会把它 Move 到 `media-dev\v$Version\`，因此 **v1.4.19 不要在同一目录内就地运行 exe**，否则同样会落下 `config/`。
- 校验要点：SUMS 里 `latest.json` 那一行的哈希必须等于 `full.sha256` 所指向 exe 之外的**清单自身**哈希；发布后 `scripts/release-evidence.ps1 -Version 1.4.19` 的 `[清单校验]` 必须 4/4 `match`，否则 3b/9 证据不成立。

---

## 4. 需求池回写

### 4.1 实测统计

```powershell
$raw=[IO.File]::ReadAllText('reqpool\requirements-pool.json',[Text.Encoding]::UTF8)
$j=$raw | ConvertFrom-Json
$j.items.Count                                  # 100
$j.items | Group-Object status | % { '{0}={1}' -f $_.Name,$_.Count }
$j.items | ? { $_.id -eq 'R-20261212-005' } | Select id,status,type,releaseVersion,createdAt
```

- 池文件：`reqpool/requirements-pool.json`，194,647 B，mtime 2026-12-12 19:13:02。
- **total = 100**。
- 状态分布（实测）：`完成发布 = 99`、`待开发 = 1`。（受控词表见 `meta.statusFlow`：记录/待开发/已开发/完成发布/暂缓/拒绝。）
- 唯一非完成项：`R-20261212-005`（type=需求，status=**待开发**，`releaseVersion` 为空，createdAt 2026-12-12T19:12:48）。

### 4.2 本次应收敛的 id

| id | 当前状态 | 应回写为 | 触发依据 |
|---|---|---|---|
| `R-20261212-005` | 待开发 | **完成发布** + `releaseVersion="v1.4.19"` + `statusHistory` 追加 `{"status":"完成发布","note":"随 v1.4.19 发布"}` | 功能已随 v1.4.19 实现（`3356361 feat(harmony): 卡片完成态（tellStopped→done）R-20261212-005`）且真机 PASS（`d0e146e docs(qa): R-005 完成态真机 PASS 证据（卡片已完成/small.bin 100%/hilog status=done）`）；changelog v1.4.19 首条即该项 |

### 4.3 回写后期望

- `完成发布 = 100`，`待开发 = 0`，`total = 100` → 即 **100 = 100 完成发布**（池全清，满足"需求池全部记录完成"的交付判据）。

### 4.4 ⚠ 发布前必做 1 动作（否则回写会被静默跳过）

`release.ps1:598-610` 的 9/9 逻辑：`reqpool\release-request.json` 缺失时，**只从 `status ∈ {已完成开发, 已开发}` 的条目**自动生成 `pendingIds`；`R-20261212-005` 现为 `待开发` → 自动生成会得到 0 条 → 日志只写一行 `9/9 需求池回写：无待回写条目（跳过）`，**不算失败**，发布照常走完，池却仍停在 99/100。

实测确认标志文件当前不存在：

```powershell
Test-Path reqpool\release-request.json   # False
```

两条可选路径（发布前二选一，均属发布流程动作，本报告未执行）：

1. **先把状态推进到"已开发"**（受控脚本，可留痕）：
   ```powershell
   python scripts\pool-setstatus.py -i R-20261212-005 -s 已开发 -n "v1.4.19 实现+真机 PASS，待随版发布回写"
   ```
   之后 9/9 会自动把它写进 `release-request.json`。
2. **显式给 ids 回写**（发布后单独跑）：
   ```powershell
   python scripts\pool-close.py -v 1.4.19 -ids R-20261212-005
   ```
   `pool-close.py:57-64` 会置 `status=完成发布` / `releaseVersion="v1.4.19"` / 追加 `statusHistory`，并在 `:76-85` 做**写后读回复核**（`status` 与 `releaseVersion` 双匹配），最后 `reqpool/pool-close.log` 记一行。

历史口径对照（`Get-Content reqpool\pool-close.log -Tail 6`）：v1.4.15/16/17/18 每次均"1 条 → 完成发布"，即**每版收敛 1 条**是既有节奏，本次 1 条（R-005）符合。

---

## 5. 大图（首页截图）核对与"是否重拍"结论

### 5.1 实测（本地）

```powershell
foreach($f in @('website\assets\img\app-screenshot.png','website\assets\img\app-screenshot.webp')){
  $it=Get-Item $f; "IMG|$f|size={0}|sha256={1}|mtime={2:yyyy-MM-dd HH:mm:ss}" -f $it.Length,(Get-FileHash $f -Algorithm SHA256).Hash.ToLower(),$it.LastWriteTime
}
Select-String -Path website\index.html,website\en\index.html -Pattern 'app-screenshot'
```

| 文件 | size (B) | sha256 | mtime |
|---|---|---|---|
| `website/assets/img/app-screenshot.png` | 52,645 | `86039cdfaf796860aa86d7838eaf2b7f539bb949244475f5a527039975f0432e` | 2026-12-12 09:33:52 |
| `website/assets/img/app-screenshot.webp` | 34,702 | `3a49172ff6f08b7816b8714ce687298a26e6fa6f6b8a3182b1256584c8a5e073` | 2026-12-12 09:33:52 |

引用与 `?v=` 实测：

| 页面 | 行 | 引用 |
|---|---|---|
| `website/index.html` | 129 | `<source srcset="assets/img/app-screenshot.webp?v=12" type="image/webp">` |
| `website/index.html` | 130 | `<img src="assets/img/app-screenshot.png?v=9" width="1161" height="778" … alt="XDownload v1.4.19 界面…">` |
| `website/en/index.html` | 128 | `<source srcset="../assets/img/app-screenshot.webp?v=10" …>` |
| `website/en/index.html` | 129 | `<img src="../assets/img/app-screenshot.png?v=8" width="906" height="607" …>` |

现状备注：同一对文件在 CN 页 `?v=` 为 9（png）/12（webp），EN 页为 8/10 —— **历史各自 bump 的遗留，不影响功能**；若本次重拍，两个文件在两种页面上的 `?v=` 应统一 bump 到同一新值。

### 5.2 线上与本地是否一致（实测）

```powershell
Invoke-WebRequest -Uri 'https://xdownload.cn/assets/img/app-screenshot.png'  -OutFile $tmp\a.png  -UseBasicParsing ; Get-FileHash $tmp\a.png  -Algorithm SHA256
Invoke-WebRequest -Uri 'https://xdownload.cn/assets/img/app-screenshot.webp' -OutFile $tmp\a.webp -UseBasicParsing ; Get-FileHash $tmp\a.webp -Algorithm SHA256
```

| 线上 | Content-Length | sha256 | 与本地对比 |
|---|---|---|---|
| `/assets/img/app-screenshot.png` | 52,645 | `86039cdf…432e` | **逐字节一致** |
| `/assets/img/app-screenshot.webp` | 34,702 | `3a49172f…e073` | **逐字节一致** |

缓存头实测（`HEAD app-screenshot.png?v=9` / `.webp?v=12`）：`Cache-Control: no-store`，`ETag` 分别为 `"6b1cdda0-cda5"` / `"6b1cdd9f-878e"`，`Last-Modified: Sat, 12 Dec 2026 05:37:36/05:37:35 GMT`。
→ 站点对静态图**本就 `no-store`**，`?v=` 实际上不是缓存必需项，只是"图片版本"可视化标记；因此**不能靠 `?v=` 判断线上是否换图**，只能比 sha256/size。

### 5.3 结论：v1.4.19 无需重拍

理由（可复核）：

1. **主窗口 UI 无可见变化**。v1.4.19 的变更是：①鸿蒙 `form` 卡片"已完成"完成态（`SpeedCard.ets` / `SpeedCardAbility.ets` / `widgets.abc`，属**桌面卡片**，不在 App 主窗口）；②四语 `statusDone` 词条（鸿蒙 `string.json`）；③`smoke-gate.ps1` 既有实例前置检查（脚本，非界面）。changelog v1.4.19 段实测全文无一条涉及桌面 WebUI 布局（`website/changelog.html` 第 71–79 行）。
2. **桌面端 exe 未改**：v1.4.19 是"卡片完成态 + 门禁"收尾版，`internal/webui/dist` 与 `web/dist` 仅改缓存戳 `?v=1.4.19.20261212203517`（两份 `index.html` 均为 34,312 B、sha256 `fc11964b397e441d5780603315039e13078039d9945bd6c7b2b8e81be0dfd541` 逐字节一致（实测 `web\dist\index.html` = `internal\webui\dist\index.html`）），DOM/样式未动 → 截图内容不变。
3. **现有大图已是最新一版 UI**：文件 mtime 2026-12-12 09:33:52（v1.4.18 发布后随即更新，`site-updates.json` 记 "v1.4.18 首页大图随版更新"），线上与本地 sha256 一致 → 线上大图 = 当前 UI，无"旧图挂在 1.4.19 页"的问题。
4. 若强行重拍，唯一收益是 `alt` 文案一致性；而 `alt` 已是 `XDownload v1.4.19 界面…`（中文页实测），无需换图即可对齐。

### 5.4 线上三检做法（发布后逐条执行）

1. **检字节**（唯一硬判据）：`GET https://xdownload.cn/assets/img/app-screenshot.png` 与 `.webp`，比 `Content-Length` 与 sha256 = `86039cdf…432e` / `3a49172f…e073`（不换图时）——一致即线上图未被替换/损坏。
   ```powershell
   (Invoke-WebRequest -Uri 'https://xdownload.cn/assets/img/app-screenshot.png' -UseBasicParsing).RawContentLength
   ```
2. **检引用**：`GET /` 与 `/en/index.html`，确认 `img src` / `source srcset` 的 `?v=` 与本地一致（CN 9/12、EN 8/10）；若重拍则两页四值必须同时等于新值。
3. **检可解码**：`Invoke-WebRequest -OutFile` 后 `Get-FileHash` 且文件能被解码（PNG 校验 `89 50 4E 47` 头、WebP `RIFF….WEBP`），排除 CDN 返回截断体/错误页伪装 200。
   ```powershell
   [IO.File]::ReadAllBytes($f)[0..7] | % { $_.ToString('X2') }   # png: 89 50 4E 47 0D 0A 1A 0A
   ```
   > 因站点 `no-store`，三检无需担心 CDN 缓存陈旧；仍建议部署后 5 分钟复取一次，比 `ETag`/`Last-Modified` 是否变化，作为"线上确已刷新"的旁证（`no-store` 时 Caddy/nginx 侧若启用 ETag，内容替换后 ETag 必变）。

---

## 6. 发布前检查清单（本报告口径汇总）

| # | 项 | 状态 | 依据 |
|---|---|---|---|
| 1 | so / APK / HAP 三件哈希+体积+mtime 实测，且与 `BUILD-MANIFEST.md` 登记值一致 | ✅ | §1 |
| 2 | exe / `.sig` / `latest.json` / `SHA256SUMS.txt` 明确"待流水线生成" | ✅ 已声明 | §1、§3.1 |
| 3 | `version.txt` = `v1.4.19`、`main.js` = `v1.4.19`/`v1.5.20`、五下载页+首页 = `1.4.19` | ✅ 本地已就位 | §2.1、§2.3 |
| 4 | `versions/latest.json` 仍为 1.4.18 → 预期由 3/9 `Write-OtaManifest` 推进 | ✅ 符合流程 | §2.1、§2.4 |
| 5 | `SHA256SUMS.txt` 预期 4 行，历史 v1.4.16/17/18 均 4 行 | ✅ 口径稳定 | §3 |
| 6 | 需求池 100 条，99 完成发布 + 1 待开发（R-20261212-005） | ✅ 待回写 | §4.1 |
| 7 | 池回写前提：R-005 需先转"已开发"或发布后显式 `-ids`，否则 9/9 静默跳过 | ⚠ **发布前必做 1 动作** | §4.4 |
| 8 | 首页大图不需重拍；线上=本地逐字节一致 | ✅ | §5.2、§5.3 |
| 9 | 未构建 / 未签名 / 未部署 / 未发布 / 未改产物 / 未改需求池 | ✅ 只读 | 全文 |

---

PREP-READY=OK

## SHA256SUMS 发布口径（2026-12-12 定）

**结论：站上不提供 SHA256SUMS.txt（/SHA256SUMS.txt、/versions/…、/releases/v1.4.19/… 实测均 404）；校验清单只随 Release 附件发布。**

- GitHub Release 1.4.19 附件实测：latest.json、SHA256SUMS.txt、XDownload-1.4.19-portable.exe、XDownload-1.4.19-portable.exe.sig
- 官网只发布：ersion.txt、ersions/latest.json、安装包；**不发布 SUMS**
- 因此"线上四行回读"中的 SUMS 行应改为：**dist\\v<ver>\\SHA256SUMS.txt（本地归档）+ Release 附件**，不是站点 URL；引用站点 404 不算证据缺口
- 复算方式：Get-FileHash 本地产物 → 与 dist\\v<ver>\\SHA256SUMS.txt 行比对 → 与 GitHub 附件 digest 比对（双向匹配）

## 未验证项（v1.4.19 专项）

- **card push finish status=done 日志**：该日志为 **v1.4.19 新增**，**截至发布时尚未真机取证**（21:34/21:48 两窗均未取到：前者引擎 unauthorized、后者未获批）。20:35 窗在**同一份代码、未 bump 版本串的 HAP（403,044B / 2e63ceda…）**上已取证卡面「已完成 / small.bin 100%」与 status=done lastDone=small.bin，可作功能证据，但**不能替代新包日志证据**。
- 补验窗判据：装 1.4.19 HAP（19f74b4c…/402,817B）→ versionName 1.4.19 → 任务 complete → 卡面完成态 → **hilog 命中 card push finish status=done 整行** → 角标后仍完成态。
