# W-15 第二增量：OTA 公钥落盘、渠道证书 pin、规范域名与回读校验

> 日期：2026-12-20 ｜ 范围：非真机、仅 Node 工具/自测/文档 ｜ 未写公共 latest/OTA/渠道，未发外网；P1 criteria/证据/既有 APK/主清单/契约/Android/Go/既有 cha-* 保持原样。
> 产物：`ota/mobile/pubkey.ed25519`、`ota/mobile/trust.json`；更新 `mobile/tools/ota/{ota-tool.mjs,selftest.mjs,README.md}`；本文件与 `w15-inc2-selftest-output.txt`。

## 1. LEAD 2026-12-20 21:46 四项确认落实表

| 确认项 | 落实结果 |
|---|---|
| ① 公钥沿用现网清单 Ed25519 公钥 | `secrets/keys/manifest-ed25519.public.key` 仅公钥原样落盘 `ota/mobile/pubkey.ed25519`（64 hex 字符 = 32B raw 公钥 hex）；`SHA-256(32B raw)` = `fe0efab688667c32aec5b3a511e20ad97ac8d04678661d31cbd14b7b6e6ec340`，与桌面 `ManifestPubKeyHex` 一致。工具默认路径 + 内置 `PINNED_PUBKEY_FINGERPRINT` 自动校验（不匹配 exit 17/PUBKEY）。私钥未读/未打印/未复制；selftest 仅临时 EPHEMERAL TEST-ONLY 密钥并在结束删除。 |
| ② 渠道 certSha256 映射 | `ota/mobile/trust.json`（schemaVersion=1）按 stable/beta × android/harmony 分列；beta/android = 实际 debug APK 签名证书 DER SHA-256 `77948686fcedac944d9a76e50ede0b8e6a8d54aa9d0771ae9fe269f79792a8d0`（`apksigner verify --print-certs` 读 P2-close-debug `5a32a167…` 与 s01probe `1eb47aad…`，DN `CN=Android Debug`）；stable/android、stable/harmony `pending-release-cert`；beta/harmony `pending-development-cert`。工具 `verify`/`readback` 默认加载 trust.json，pending/不匹配/结构错误 → exit 16/TRUST，缺文件 → exit 3/IO。 |
| ③ 域名/白名单 | canonical `https://xdownload.cn`；清单 `/ota/mobile/manifest.json`、签名 `.sig`、公钥 `/ota/mobile/pubkey.ed25519`、包 `/ota/mobile/files/android\|harmony/<file>`（路径平台段须等于 manifest.platform）。`--allow-host` 仅接受 `xdownload.cn`；`www`/任意子域/其它主机/非 HTTPS/非默认端口/查询串/片段均 exit 13/URL；重定向（含跨站、跳 www）exit 15/READBACK。 |
| ④ W-14 四项确认 | 另行通知 `w14-migrate-go`；本子代理未改 W-14。 |

## 2. trust.json 结构与当前 pin

- 顶层严格字段：`schemaVersion: 1`、`channels`（恰为 `stable`/`beta`）；每渠道恰为 `android`/`harmony`；每项字段 `status`、`certSha256`、`certType`、`debugOnly`、`source`（未知/缺失键报错）。
- 证书指纹口径：**Android/Harmony 签名证书 DER 编码的 SHA-256**（小写 64-hex），取自 `apksigner verify --print-certs` / `hap verify` 的证书摘要，不是 PEM 文件哈希。
- 当前值：

| 渠道/平台 | status | certSha256 | certType | debugOnly | 来源 |
|---|---|---|---|---|---|
| stable/android | `pending-release-cert` | `null` | release | false | 待最终 release keystore 证书 DER SHA-256 |
| stable/harmony | `pending-release-cert` | `null` | release | false | 待最终 release profile 证书 DER SHA-256 |
| beta/android | `pinned` | `77948686fcedac944d9a76e50ede0b8e6a8d54aa9d0771ae9fe269f79792a8d0` | debug | true | `apksigner verify --print-certs` 读 P2-close-debug / s01probe-debug |
| beta/harmony | `pending-development-cert` | `null` | development | true | 待实际 HAP `hap verify` 输出 |

- stable 阻断规则：stable 条目 `status` 必须 `pinned`、`certType` 必须 `release`、`debugOnly` 必须 `false`、`certSha256` 为 64-hex DER 指纹；`pending-*`、`certSha256=null`、填 debug/development、`debugOnly=true` 均阻断（exit 16/TRUST）。另做交叉校验：任一 stable pinned 指纹若与任一 beta pinned 指纹相同（等价于用 debug 充 release）→ 整库驳回，stable 阻断。beta 必须 `debugOnly=true` 且 `certType ∈ debug|development`；manifest 的 `certSha256` 须等于对应渠道/平台 pin，否则 exit 16/TRUST。
- 当前 `beta/android` 为 debug 证书，仅用于 beta 验证；stable 在获取最终 release 证书 DER 指纹前保持阻断（工具与 selftest 均已覆盖）。

## 3. 域名白名单与路径校验

- 回读清单/签名：仅 `https://xdownload.cn/ota/mobile/manifest.json` 与其 `.sig`，HTTPS、默认端口、无凭据/查询串/片段；`www.xdownload.cn`、`cdn.xdownload.cn` 等子域一律拒（严格 host 匹配，不设通配）。
- 包地址：`https://xdownload.cn/ota/mobile/files/<android|harmony>/<single-file>`，host 必须 `xdownload.cn`，平台段须与 manifest.platform 一致，文件名为单个安全段（不含 `/`、`..`、`%`、查询串）。
- `--allow-host`：仅 `xdownload.cn` 合法，其它值（含 `www.xdownload.cn`）exit 13/URL；`--fixture-loopback` 为 TEST-ONLY 自测开关（仅 127.0.0.1 本地夹具），未传时 loopback 也按非白名单拒。
- 重定向：`fetch` 使用 `redirect:'manual'`，任何 3xx（相对跳转、跨站跳转、跳 `www`）直接阻断 exit 15/READBACK。
- 回读校验仅覆盖 manifest/.sig（不抓取 manifest 内包地址）；回读时同样执行公钥指纹与 trust 渠道 pin 校验。

## 4. 自测命令、计数与新增负例

```powershell
Set-Location XDownload
node mobile/tools/ota/ota-tool.mjs selftest --log mobile/docs/p4/w15-inc2-selftest-output.txt
# exit 0；OTA-SELFTEST=PASS total=68 pass=68 failed=0（原 36 项全部保留 + 新增 32 项）
```

| 新增用例组（编号） | 结果（真实 exit/code） |
|---|---|
| 公钥指纹：仓内公钥核对、显式匹配、显式不匹配、默认路径加载（37–40） | 指纹 `fe0efab6…` 一致；0/OK；17/PUBKEY；7/SIGNATURE |
| trust.json 现状：beta/android debug pin、stable/harmony pending、beta/harmony pending（41） | 结构校验通过；`debugOnly=true`、stable=pending |
| 渠道 pin 行为：beta/android debug 通过、stable pending 阻断、beta 证书不符、beta/harmony pending、缺渠道（42–46） | 0/OK；16/TRUST（其余 4 项均 16/TRUST） |
| trust 负例：stable 填 debug certType、stable 复用 beta 指纹、beta 未标 debug-only、未知字段、缺文件（47–51） | 16/TRUST（4 项）；3/IO（缺文件） |
| 默认 trust 路径加载：beta/android 通过、stable pending 阻断（52、68） | 0/OK；16/TRUST |
| 包地址负例：www、子域、错路径 `/downloads/...`、平台段不一致、查询串（53–57） | 全部 13/URL |
| 规范 URL 矩阵（58）：清单/签名合法；www、子域、http、非 443、查询串、片段、错路径、串用路径、凭据、loopback 无开关、`--allow-host` 他域/www | 合法 2 项通过；其余全部 URL/13 |
| 回读负例：www 主机、子域主机、错清单路径、错签名路径、`--allow-host` 他域/www、loopback 缺夹具开关（59–65） | 全部 13/URL |
| 回读重定向：跨站 302、跳 www 302（66–67） | 全部 15/READBACK |

## 5. 冻结面与并发

- 冻结面复核：既有 APK 哈希不变（P2-close-debug `5a32a16730cce0365c6fafba44dd2e877cd19347a5d0d0288dd137c81ac1a562`、s01probe-debug `1eb47aaddaaffc1f589f8e15f5df9a429b791092683e11e198c9eee12e903c85`）；P1 criteria/契约 v1/主清单/Android 源码/Go 源码/既有 cha-* 脚本未写入（详见最终回报的哈希对照）。
- 本增量仅新增/修改：`ota/mobile/{pubkey.ed25519,trust.json}`、`mobile/tools/ota/{ota-tool.mjs,selftest.mjs,README.md}`、`mobile/docs/p4/{w15-ota-inc2.md,w15-inc2-selftest-output.txt}`。
- 并发：执行期间本机并发子代理 2/2（本代理 + s01-appprobe-fix）；只跑 Node 自测（约数秒），未启 Android/Go 构建、未开真机、未执行 adb/hdc、未运行 Windows 端产物、未访问公网。

## 6. 未决输入与 CI 接入建议

- 未决输入：① Android release keystore 证书 DER SHA-256；② HarmonyOS release profile 证书 DER SHA-256；③ HarmonyOS development profile 证书 DER SHA-256（需实际 HAP 的 `hap verify` 输出）；④ 官网现有移动端下载页为 `website/download.html`（host 为 `xdownload.cn`），页面内直链当前为 `/downloads/android|harmony/...`，与本工具规范包路径 `/ota/mobile/files/android|harmony/...` 不同，是否统一/复用由 LEAD/发布侧确认；本轮未扩白名单、未改官网。待上述证书到达后更新 `trust.json` 并将对应 `status` 改为 `pinned`（已按实际构建产物提取并复核）。
- CI 建议：a) 每次渠道构建后跑 `apksigner verify --print-certs <apk>`（Harmony 用发布侧 `hap verify` 等价输出），提取证书 DER SHA-256 与 `trust.json` 对应渠道/平台逐项比对，不等即失败；b) stable 构建额外断言 `status=pinned && certType=release && debugOnly=false`，`trust.json` 中 stable 与 beta 指纹集合无交集；c) 校验 `ota/mobile/pubkey.ed25519` 的 `SHA-256(32B raw)` = `fe0efab6…`；d) 用固定 fixture 跑 `node mobile/tools/ota/ota-tool.mjs selftest --log ...` 并对比 `total=68 failed=0`；e) 发布前用 `readback --url https://xdownload.cn/ota/mobile/manifest.json --trust ota/mobile/trust.json --pubkey ota/mobile/pubkey.ed25519` 做线上回读（需发布侧在受控窗口执行，本轮未发外网）。
