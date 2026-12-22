# XDownload Mobile OTA 工具（W-15 第三增量：Android release pin + 渠道证书 pin + 规范域名）

> 状态：非真机、仅 Node 工具与自测；未写公共 `latest.json` / OTA / 渠道，未部署官网，不替代 Android 应用内安装与发布流程。
> 文件：`ota-tool.mjs`（CLI/库）、`selftest.mjs`（自测）、本 README；记录见 `mobile/docs/p4/w15-ota-inc3.md`（第二增量见 `w15-ota-inc2.md`，第一增量见 `w15-ota-inc1.md`）。
> 落地公钥/信任文件：`ota/mobile/pubkey.ed25519`（仅公钥）、`ota/mobile/trust.json`。

## 1. 清单与签名口径（schema v1，沿用第一增量）

- 签名算法：Ed25519 **对 `manifest.json` 原始字节直接签名**；`.sig` 为单行标准 base64（解码 64B），沿用设计 §15.3。
- 清单字段（全部必填，严格 13 字段，不接受 `keyId`/未知键）：
  `platform`(`android|harmony`)、`abi`、`version`(semver)、`versionCode`(正整数)、`url`(见 §3 包地址)、`sha256`(小写 64-hex)、`size`(正整数)、`channel`(`stable|beta|internal`)、`minVersion`(semver)、`notes`(字符串或对象)、`rolloutPercent`(0..100 整数)、`sigVersion`(必须 1)、`certSha256`(小写 64-hex，DER 证书 SHA-256)。
- 解析拦截：UTF-8 BOM、非法 UTF-8、非法 JSON、任意层级重复键、缺字段、未知字段、类型/范围错误、`sigVersion!=1`、非规范包地址。
- 与桌面 OTA 的差异（不可互换）：桌面清单签名覆盖 `version/url/sha256/size` 规范串且 `sig` 为 hex；移动端按本 schema 对原始字节签名且独立 `.sig`。两者共用 Ed25519 密钥格式。

## 2. 公钥与渠道信任库

### 2.1 移动端公钥（只放公钥）

- 默认公钥路径：`ota/mobile/pubkey.ed25519`（指向仓库内 `mobile/tools/ota/../../..` 的 `ota/mobile/pubkey.ed25519`）。文件为 64 个十六进制字符（32B raw Ed25519 公钥的 hex 文本），指纹口径 = `SHA-256(32B raw pubkey)` = `fe0efab688667c32aec5b3a511e20ad97ac8d04678661d31cbd14b7b6e6ec340`，与桌面 `internal/update/update.go` 的 `ManifestPubKeyHex` 一致。
- 使用默认公钥路径（或显式 `--pubkey ota/mobile/pubkey.ed25519` 且未给指纹参数）时，工具自动按内置 `PINNED_PUBKEY_FINGERPRINT` 校验；不匹配 → exit 17 / `PUBKEY`。
- `--expect-pubkey-fingerprint HEX`（小写 64-hex）可为任意公钥追加指纹 pin；`--pubkey` / `XD_OTA_PUBKEY` 覆盖路径。输出只打印公钥指纹，不打印密钥内容。
- 私钥：`sign --key FILE` 或 `XD_OTA_SIGNING_KEY`；工具不自动读取 `secrets/keys/*`，签名步骤由受控发布侧显式提供。`selftest` 仅使用 OS 临时目录中的 EPHEMERAL `*-TEST-ONLY` 密钥并在结束后删除，不读取生产私钥。

### 2.2 渠道证书 pin（`ota/mobile/trust.json`）

```json
{
  "schemaVersion": 1,
  "channels": {
    "stable": { "android": { "status": "pending-release-cert", "certSha256": null, "certType": "release", "debugOnly": false, "source": "..." },
                "harmony": { "status": "pending-release-cert", "certSha256": null, "certType": "release", "debugOnly": false, "source": "..." } },
    "beta":   { "android": { "status": "pinned", "certSha256": "7794...a8d0", "certType": "debug", "debugOnly": true, "source": "..." },
                "harmony": { "status": "pending-development-cert", "certSha256": null, "certType": "development", "debugOnly": true, "source": "..." } }
  }
}
```

- 字段（严格，未知键报错）：`schemaVersion=1`；`channels` 恰为 `stable`/`beta`；各渠道恰为 `android`/`harmony`。
- 每个平台项字段：`status`、`certSha256`、`certType`、`debugOnly`、`source`。
  - `stable`：`status` ∈ `pinned|pending-release-cert`；`certType` 必须 `release`；`debugOnly` 必须 `false`。`pending-*` 时 `certSha256=null`，`pinned` 时必须是**证书 DER SHA-256**（小写 64-hex，不是 PEM 文件哈希）。
  - `beta`：`status` ∈ `pinned|pending-development-cert`；`certType` ∈ `debug|development`；`debugOnly` 必须 `true`（仅 beta，禁止用于 stable）。
  - 交叉校验：任一 `stable` 的 pinned 指纹与任一 `beta` 的 pinned 指纹相同 → 整库驳回（stable 阻断）。
- 当前值（2026-12-20，第三增量）：`stable/android` 已 pin 项目自建 Android release 证书 DER SHA-256 `6cc9197c865912a153ff074f3b09634e191b218006f79ddee8b75421a506183e`（`status=pinned`、`certType=release`、`debugOnly=false`），来源 `apksigner verify --print-certs mobile/android/build/release-key-pin/apk-with-release-key.apk`。该 APK 是用项目自建 PKCS12 release keystore（alias `xdownload_release`、RSA4096、`CN=XDownload,O=XDownload`）对既有 debug APK 重新签出的**内部 pin 用产物**（非公开发布，原 APK 字节未改；签名方案 v2+v3，默认 minSdk 29 校验走 v3）。`beta/android` 仍为 debug pin `77948686fcedac944d9a76e50ede0b8e6a8d54aa9d0771ae9fe269f79792a8d0`（来源为既有 debug APK，DN `C=US, O=Android, CN=Android Debug`）；`stable/harmony` 为 `pending-release-cert`，`beta/harmony` 为 `pending-development-cert`（未提供证书 DER SHA-256，不虚填，校验继续阻断）。
- 自建 keystore 与随机 32B 口令文件只位于 `secrets/android-release/`（`secrets/` 已 gitignore；该目录及两文件 ACL 仅 SYSTEM + ZhenAn）；口令不打印/不入库/不进发布物，工具与 selftest 不读取该口令或私钥，只有 `apksigner` 签名时经 `--ks-pass file:` 读取。
- 工具读取与默认路径：`verify`/`readback` 默认加载 `ota/mobile/trust.json`（`--trust FILE` 或 `XD_OTA_TRUST` 覆盖）。缺失/不匹配/pending/结构错误 → exit 16 / `TRUST`；trust 文件缺失 → exit 3 / `IO`；重复键 → exit 6 / `DUPLICATE_KEY`。`verify` 结果 JSON 增加 `trustPin`（channel/platform/certSha256/certType/debugOnly/status）。
- CI 校验：`check-trust` 加载默认 trust 并要求 `stable/android` 为 `pinned` + `release` + `debugOnly=false`，且其 pin 不等于任一 beta pin（`validateTrustStore` 同步做交叉校验）；trust 缺失 → exit 3 / `IO`，其余不满足 → exit 16 / `TRUST`。`mobile/tools/ci/ota-trust-gate.ps1` 依次运行 `selftest --log <out>/ota-selftest.log` 与 `check-trust --trust ota/mobile/trust.json`，已接入 `run-mobile-ci.ps1` 第 16 步。发布前同时校验 `ota/mobile/pubkey.ed25519` 指纹 = `fe0efab6…`。

## 3. 规范域名与路径（canonical `https://xdownload.cn`）

- 固定地址（HTTPS，无凭据/查询串/片段，默认 443 端口）：
  - 清单 `https://xdownload.cn/ota/mobile/manifest.json`
  - 签名 `https://xdownload.cn/ota/mobile/manifest.json.sig`
  - 公钥 `https://xdownload.cn/ota/mobile/pubkey.ed25519`
  - 包 `https://xdownload.cn/ota/mobile/files/android|harmony/<file>`（路径段须与 `manifest.platform` 一致，`<file>` 单个安全文件名）
- 主机白名单严格为 `xdownload.cn`：`www.xdownload.cn`、任意子域（如 `cdn.xdownload.cn`）、其它主机、非 HTTPS、非默认端口均阻断（exit 13 / `URL`）。`--allow-host` 仅接受 `xdownload.cn`，传入其它值报 exit 13 / `URL`。
- 回读：`readback` 默认仅允许规范清单/签名地址；`--allow-host` 仅能写 `xdownload.cn`；拦截 301/302/303/307/308 等重定向（含跨站与到 `www` 的重定向）→ exit 15 / `READBACK`；不抓取清单内包地址；响应上限 1MiB。
- 测试专用 `--fixture-loopback`：仅用于 `selftest` 的 `127.0.0.1` 本地 HTTP 夹具；生产流程不传此参数，未传时 loopback 回读同样按非白名单阻断。

## 4. CLI 与退出码

```text
node mobile/tools/ota/ota-tool.mjs sign --manifest FILE --key FILE [--out FILE] [--force]
node mobile/tools/ota/ota-tool.mjs verify --manifest FILE --sig FILE [--pubkey FILE] \
  --platform android|harmony --abi ABI --current-version VER --current-version-code N \
  [--highest-version-code N] [--trust FILE] [--expect-cert-sha256 HEX] \
  [--expect-pubkey-fingerprint HEX] [--install-id ID] [--package FILE]
node mobile/tools/ota/ota-tool.mjs readback (--url URL [--sig-url URL] [--local-manifest FILE] \
  [--allow-host xdownload.cn] [--expect-sha256 HEX] [--timeout-ms N] | --manifest FILE --sig FILE) <verify 公共参数>
node mobile/tools/ota/ota-tool.mjs check-trust [--trust FILE]
node mobile/tools/ota/ota-tool.mjs selftest [--log FILE]
```

- `verify` 顺序：严格解析/重复键 → 验签（先查公钥指纹）→ platform/abi → **trust 渠道 pin** → 期望证书 → 可选包体 size+sha256 → 防降级 → minVersion → rollout。
- `readback`：本地或 URL 回读 manifest/.sig 后执行完整 verify；URL 模式先校验清单/签名 URL 的主机、协议、端口、路径，再抓取并拦截重定向。
- 退出码：`0` OK，`2` 用法，`3` I/O，`4` JSON，`5` schema，`6` 重复键，`7` 验签/签名格式，`8` 证书，`9` platform/abi，`10` 降级，`11` minVersion，`12` 灰度未命中，`13` URL/主机/路径策略，`14` 包体，`15` 回读/重定向/比对，`16` 渠道信任库/pin，`17` 公钥指纹 pin。stdout 末行固定 JSON（不输出密钥与 `.sig` 正文）。

示例（占位路径；`[TEST_KEY]` 仅限 TEST-ONLY 临时钥，禁止发布使用）：

```powershell
node mobile/tools/ota/selftest
# 验证本地阶段产物（显式信任库/公钥；生产发布前 stable 仍为 pending 会被阻断）
node mobile/tools/ota/ota-tool.mjs verify --manifest [MANIFEST] --sig [SIG] \
  --pubkey ota/mobile/pubkey.ed25519 --trust ota/mobile/trust.json \
  --platform android --abi arm64-v8a --current-version 1.4.19 --current-version-code 1041900 \
  --package [PACKAGE]
# 生产回读：仅规范地址；stable/beta 证书 pin 由 trust.json 校验；不执行外网公网回读的原型阶段仅记录命令
node mobile/tools/ota/ota-tool.mjs readback --url https://xdownload.cn/ota/mobile/manifest.json \
  --pubkey ota/mobile/pubkey.ed25519 --trust ota/mobile/trust.json \
  --platform android --abi arm64-v8a --current-version 0.0.0 --current-version-code 0
```

## 5. 自测

`node mobile/tools/ota/selftest.mjs`（或 `node mobile/tools/ota/ota-tool.mjs selftest --log FILE`）。当前 **72** 个用例：原 68 项语义全部保留并更新（原 41 改为核对默认 trust：stable/android pinned+release+!debug、stable/harmony 与 beta/harmony pending、beta/android debug pin 且与 stable pin 不同；原 68 改为默认 trust 对 stable 非 pin 证书 fail-closed，pending 阻断由夹具 trust 用例 43 覆盖）；新增 69–72：默认 trust stable/android release pin 正例、stable/harmony pending 阻断、beta/harmony pending 阻断、stable 使用 beta debug 证书阻断。原 01–67 其余用例（含 stable==beta pin 驳回、pending/缺文件/未知字段、www/子域/HTTP/3xx fail-closed）保持通过。最近一次输出见 `mobile/docs/p4/w15-inc3-selftest-output.txt`（`OTA-SELFTEST=PASS total=72 pass=72 failed=0`，exit 0）。

## 6. 未完成 / 未决输入

- 未决（发布侧/LEAD）：HarmonyOS release profile 与 development profile 的证书 DER SHA-256（`stable/harmony`、`beta/harmony` 保持 pending，不作为对外可用渠道）；正式 Android release APK 构建/签名、公共 OTA 清单与官网正式发布的审批和部署。
- 官网路径（第三增量已本地统一）：`website/download.html`（及 `website/en/download.html`）新增 2.0 移动端段落，直链统一为 `https://xdownload.cn/ota/mobile/files/android|harmony/<file>`（与 manifest 同一源；旧 1.x `/downloads/...` 保留不动）；本轮仅改本地 website 并出 diff/静态校验，未部署生产、未扩白名单、未改主机。
- 安卓客户端：`platform/update/` 拉取、验签、下载、APK 包名/签名证书/versionCode 校验、系统安装确认、重启回读（本工具不触发）。
- 鸿蒙：只用已验签结果提示官网/系统确认侧载；不实现自装、不承诺商店更新。
- 发布侧：正式清单生成/部署/回读脚本、CI 证书提取比对脚本、公共 `ota/mobile/manifest.json`/`.sig` 的发布（本增量未创建公共 OTA 文件）。
