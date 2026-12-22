# XDownload 夜间状态总账（2026-12-12）

- 核算时间：2026-12-12 23:48–23:58（Asia/Shanghai）
- 口径：**只读**。未构建、未签名、未部署、未发布、未触碰真机（CH-A / CH-B 均未申请、未占用）。
- 数据来源：本机 `Get-FileHash` / `Get-Item.Length`、线上 HTTP 回读、GitHub Releases API、`reqpool/requirements-pool.json`、`scripts/release-log.md`。
- 当前 HEAD：`d6e18a1`（2026-12-12 22:05:14 +0800，`docs(release): token 重启稳定性实验结论`）。

---

## 1. v1.4.19 发布结论：已完成（7b 复验闭环）

### 1.1 四端哈希与体积（本次实测复算，非沿用）

```powershell
$root='B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload'
foreach($f in @('dist\v1.4.19\XDownload-1.4.19-portable.exe',
                'android-shell\app\build\outputs\apk\debug\app-debug.apk',
                'harmony\entry\build\default\outputs\default\entry-default-signed.hap',
                'android-shell\app\src\main\jniLibs\arm64-v8a\libxdengine.so')){
  $p=Join-Path $root $f; $it=Get-Item -LiteralPath $p
  "RESULT|{0}|size={1}|sha256={2}|mtime={3:yyyy-MM-dd HH:mm:ss}" -f $f,$it.Length,(Get-FileHash -LiteralPath $p -Algorithm SHA256).Hash.ToLower(),$it.LastWriteTime
}
```

| # | 端 | 路径 | size (B) | sha256 | mtime |
|---|---|---|---|---|---|
| 1 | Windows exe | `dist/v1.4.19/XDownload-1.4.19-portable.exe` | 33,912,320 | `8a2a54c2e6cf1bcfe167333e6777f28c29efb0696aaa0a650e9c35994da8d8e6` | 2026-12-12 21:27:57 |
| 2 | Android APK | `android-shell/app/build/outputs/apk/debug/app-debug.apk` | 15,928,170 | `1207784a41da4f26c8df06ac263a3b3a40e5aa7e76e15d1ce00866e0ce252b07` | 2026-12-12 20:54:02 |
| 3 | HarmonyOS HAP | `harmony/entry/build/default/outputs/default/entry-default-signed.hap` | 402,817 | `19f74b4c4099b555bb15219d8713c2c43b2cc601352d974f2bd078c764753df4` | 2026-12-12 20:59:19 |
| 4 | Android 引擎 so | `android-shell/app/src/main/jniLibs/arm64-v8a/libxdengine.so` | 33,816,872 | `1b4a7fdd3f9d590eb00a2e1f890efe933af2a7a803654d0a062a5e0a92d8544b` | 2026-12-12 20:41:56 |

三份移动侧产物与 `BUILD-MANIFEST.md` 登记值逐字节一致；exe 为流水线 21:27:57 产出，与 `SHA256SUMS.txt` 及 GitHub 附件 digest 双向匹配。

### 1.2 线上四值（23:52 实测回读）

| 行 | 位置 | 实测值 |
|---|---|---|
| ① | `https://xdownload.cn/version.txt` | `v1.4.19` |
| ② | `https://xdownload.cn/versions/latest.json` | `version=1.4.19` / `channel=stable` / `full.sha256=8a2a54c2…d8e6` / `full.size=33912320` / `full.url=…/v1.4.19/XDownload-1.4.19-portable.exe` |
| ③ | `https://xdownload.cn/assets/js/main.js` | `SOFTWARE_VERSION = "v1.4.19"` / `SITE_VERSION = "v1.5.20"` |
| ④ | `https://xdownload.cn/` | `v1.4.19`×4；`/download.html` `v1.4.19`×7、`1.4.19`×10；`/en/download.html` `v1.4.19`×10、`1.4.19`×10（历史表 1.4.18 / 1.4.17，1.4.16 已消失） |

线上 `latest.json` 的 `full.signature` = `9e9ec612…51900`（128 hex，取自 `XDownload-1.4.19-portable.exe.sig`，未二次编码）。

### 1.3 SUMS 口径：只随 Release 发布，站点不发布

- 站点侧实测 404：`https://xdownload.cn/SHA256SUMS.txt` → **404**；`https://xdownload.cn/versions/SHA256SUMS.txt` → **404**。引用站点 404 **不算**证据缺口。
- `dist/v1.4.19/SHA256SUMS.txt`（362 B，sha256 `4927e2f4…cc06`）实测 **4 行**，且与 GitHub Release 附件 digest 逐行相等：

```
16d8e60519a942deee1537b6c014fe5ed9bf050806d81a91a8c87a62f53ee19f  latest.json
8a2a54c2e6cf1bcfe167333e6777f28c29efb0696aaa0a650e9c35994da8d8e6  XDownload-1.4.19-portable.exe
3ddb688900add82e142d38ffe063826de3b0e3ff848b41b6c2c1705e4b44305b  XDownload-1.4.19-portable.exe.sig
14af2ae11e72318a2403d5b0431645199c62d816ab8bd947aee447a2828d827c  xdownload-api.exe
```

- 复算链：`Get-FileHash 本地产物` → 比 `dist\v<ver>\SHA256SUMS.txt` 行 → 比 GitHub 附件 `digest`（双向匹配）。

### 1.4 双仓与 7b 复验

| 项 | 实测值 |
|---|---|
| GitHub Release | `id=479501587`，tag `v1.4.19`，`published_at=2026-12-12T13:34:52Z`（= 21:34:52 +08）；四附件 digest 与本地 4/4 一致 |
| Gitee Release | `id=1442982`（release-log 21:35:58，发布完成） |
| 7b/9 发布后复验 | 21:34:30 `计数: BASELINE-OK=4 / NOT-BASELINE=0 / rebuilt-after-release=0` + **`EVIDENCE=OK`** → 日志行「7b/9 发布后复验通过（EVIDENCE=OK）」 |
| 9/9 池回写 | 21:36:12 自动生成标志并回写 1 条；21:36:12「发布流程完成 ✓（v1.4.19 / 官网 v1.5.20）」 |

> 3b/9 的 `GATE=WARN(ota-pending)` 属首发豁免（OTA 只能由 7/9 推进），已由 7b/9 闭环，不是放行凭据。

---

## 2. 需求池统计（`reqpool/requirements-pool.json`，196,979 B，mtime 22:05:11）

```powershell
$j=Get-Content reqpool\requirements-pool.json -Raw -Encoding UTF8 | ConvertFrom-Json
$j.items.Count                                    # 101
$j.items | Group-Object status | % { '{0}={1}' -f $_.Name,$_.Count }
```

**原值**：

- `total = 101`
- 状态分布：`完成发布 = 100`，`待开发 = 1`
- `待验证/已开发/暂缓/拒绝 = 0`

**仍开着（唯一非完成项）**：

| id | 状态 | 标题 | 性质 |
|---|---|---|---|
| `R-20261212-006` | 待开发 | 引擎 RPC token 持久化：`-rpc-token` 只对当次进程生效且不回写 `rpc.token`，重启后客户端 `-32600` | **可用性改进**（非 v1.4.19 阻塞） |

R-006 关键事实（两次重启实验已定论，详见池内 `detail` / `statusHistory`）：

1. `T1`：带 `-rpc-token AAAA…` 启动 → `AAAA…` 调 `aria2.*` = **200**，文件旧 token `a1b2…` = **-32600**。
2. `T2`：不带 flag 重启 → 文件 `a1b2…` 调 RPC = **200**（旧 token 恢复生效）。
3. 补充（22:04）：读 `rpc.token` → 重启引擎 → 再读，值未变（sha 同为 `C6E10D0DD8B8`、len=32、旧 token RPC 200）→ **重启不轮换 token**；`-32600` 仅在"以不同 `-rpc-token` flag 启动"时出现。
4. 结论：token 持久化本身稳定，缺口 = flag 覆盖未落盘 + 无告警 → 降级为改进项。修复方向：flag 生效时回写文件（单一事实源）/ 启动时不一致即 WARN 并同步 / `401` 响应体标注 token 来源。

---

## 3. 今日未验证 / 遗留

### 3.1 未验证：`card push finish status=done` 新日志（待 00:05 窗取证）

- 该日志为 **v1.4.19 新增**；截至发布仍未在**新包**上取证（21:34 窗失败因引擎 token unauthorized，21:48 窗未获批）。
- 已有旁证：20:35 窗在**同代码但未 bump 版本串**的 HAP（403,044 B / `2e63ceda…`）上取到卡面「已完成 / small.bin 100%」与 `status=done lastDone=small.bin` —— 可证功能，**不能替代新包日志证据**。
- 00:05 窗判据（整行原文）：装 `19f74b4c…`/402,817 B HAP → `versionName=1.4.19` → 任务 complete → 卡面完成态 → **hilog 命中 `card push finish status=done` 整行** → 加角标后仍完成态。
- 该窗若再失败，此项继续挂"未验证"，不得以 20:35 旁证结项。

### 3.2 遗留：GitHub `main` 落后，本地 ahead = 11

```powershell
git rev-parse --abbrev-ref HEAD          # main
git rev-parse HEAD                       # d6e18a11d9c200fb7f127d2c558f2f7007ae153b
git rev-parse origin/main                # 5a64eb1bb6e81fc2a3583519cc3b43ef7e5d7e2e
git rev-list --left-right --count origin/main...HEAD   # 0   11
```

- **ahead = 11 / behind = 0**：本地 `main` 比 `origin/main`（`5a64eb1`）多 11 个提交，GitHub 侧代码与 `v1.4.19` tag 指针仍停在 `5a64eb1`。
- 成因（release-log 21:42:16）：21:38 起 `github.com:443` 不可达（4 次 push 均 connect timeout；22 端口可达但本机无 GitHub SSH 公钥）。Release 附件与 API 正常，仅 git 传输受阻。
- 闭环动作（网络恢复后）：`git push -f origin v1.4.19` → `git push origin main`。
- 对照：Gitee 已对齐 —— `gitee/main = d6e18a1`，`left-right = 0 0`，tag `v1.4.19` 已推。

### 3.3 其他状态

- 工作树：20 项**全部为未跟踪**文件（`??`，均在 `docs/f8-evidence/harmony/w19-*` / `x19*`，21:xx 窗口证据），无已跟踪文件改动；未提交、未 push。
- 真机：CH-A / CH-B 本会话均未占用，无残留窗口。

---

STATUS-NIGHT=OK
