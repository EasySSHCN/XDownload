# W-15 第三增量：Android release keystore 自建与 stable/android pin + 官网 2.0 链接统一 + OTA/trust 入 CI

> 日期：2026-12-20 ｜ 范围：非真机、主机侧 keystore/签名/Node/文档/本地 website ｜ 未发布、未部署、未 git commit。
> 冻结面：P1 criteria/evidence/证据、既有 APK、主清单、既有 cha-* 脚本、契约、Android 源码、Go 源码、公共 latest/OTA、生产网站均未写入。
> 产物：`secrets/android-release/{xdownload-release.p12,keystore.pass}`（受控，内容不展示）、`ota/mobile/trust.json`、`mobile/tools/ota/{ota-tool.mjs,selftest.mjs,README.md}`、`mobile/tools/ci/{run-mobile-ci.ps1,ota-trust-gate.ps1}`、本地 `website/{download.html,en/download.html}`、本文件及输出证据。

## 1. LEAD 2026-12-20 22:01 裁定落实

| 裁定 | 落实结果 |
|---|---|
| ① Android pin 自建 | 项目自建专用 release keystore（PKCS12 / RSA4096 / alias `xdownload_release` / 10000 天 / `CN=XDownload,O=XDownload`），口令随机 32B；实际重签 APK 取证书 DER SHA-256 写入 `stable/android`（pinned、release、debugOnly=false）；未复用 Windows 签名。 |
| ② 官网路径统一 | 本地 `website/download.html` 与 `website/en/download.html` 的 2.0 移动端段落统一使用 `https://xdownload.cn/ota/mobile/files/android\|harmony/<file>`；旧 1.x `/downloads/...` 原样保留；仅本地 diff/静态校验，未部署。 |
| ③ Harmony pending | `stable/harmony` 保持 `pending-release-cert`，`beta/harmony` 保持 `pending-development-cert`，`certSha256=null`；不虚填、不作为对外可用渠道、不阻塞 Android。 |
| ④ CI 与其它 | `run-mobile-ci.ps1` 第 16 步 `ota-trust-gate` 校验 trust + selftest；stable 必须 pinned+release+debugOnly=false 且 `!= beta` debug pin；缺失 trust 为 exit 3/IO；pending/不匹配 fail-closed。未写公共 latest/OTA。 |

## 2. Keystore 生成与受控存放（不展示口令/私钥）

- 路径：`secrets/android-release/xdownload-release.p12`（4318B）；口令文件 `secrets/android-release/keystore.pass`（32 随机字节转 64 位十六进制文本，长度 64，内容未打印/未入库/未进入发布物）；`secrets/` 已在 `.gitignore`。
- 规格（keytool -list -v 公共元数据）：`Alias name: xdownload_release`；`Entry type: PrivateKeyEntry`；`Subject Public Key Algorithm: 4096-bit RSA key`；`Signature algorithm name: SHA256withRSA`；`Owner/Issuer: CN=XDownload, O=XDownload`；有效期 `2026-12-20 22:13:32 CST` 至 `2054-05-07 22:13:32 CST`（10000 天，约 27.4 年）；证书 DER SHA-256（keytool 指纹，与 APK 签名证书一致）`6cc9197c865912a153ff074f3b09634e191b218006f79ddee8b75421a506183e`。
- 生成命令（JDK 17 `keytool.exe`；口令经 `-storepass:file` 传入，不进入命令行/日志）：
```powershell
keytool -genkeypair -alias xdownload_release -keyalg RSA -keysize 4096 -sigalg SHA256withRSA `
  -dname "CN=XDownload,O=XDownload" -validity 10000 -storetype PKCS12 `
  -keystore secrets/android-release/xdownload-release.p12 `
  -storepass:file secrets/android-release/keystore.pass -noprompt
```
- ACL 实际状态（Get-Acl）：`secrets/android-release`、`xdownload-release.p12`、`keystore.pass` 三项均仅 `NT AUTHORITY\SYSTEM:FullControl` 与 `HP7XMNET2021061\<LOCAL_USER>:FullControl`，均为显式项（继承已移除）。既存 `secrets/` 与 `secrets/keys/` 仍为原继承 ACL（本增量未触碰）。

## 3. 内部重签 APK 与 DER 指纹（非公开发布）

- 输入：`mobile/android/build/apk/XDownload-Mobile-P2-close-debug.apk`（size 69211266；sha256 `5a32a16730cce0365c6fafba44dd2e877cd19347a5d0d0288dd137c81ac1a562`，未修改）；另一既有 APK `XDownload-Mobile-P2-s01probe-debug.apk`（sha256 `1eb47aaddaaffc1f589f8e15f5df9a429b791092683e11e198c9eee12e903c85`）亦未修改。
- 输出：`mobile/android/build/release-key-pin/apk-with-release-key.apk`（内部 pin 用签名产物；size 69229417；sha256 `6791e0978863d3ec9a1dfae24aaa6fc05b0dddade0d822afa62af41d10855b50`；同目录有 apksigner 生成的 `.idsig` 559540B）。产物位于内部 build 路径，未进入公共目录、未替换既有冻结 APK、未写主清单。
- 签名命令（Android SDK build-tools 36.0.0 `apksigner.bat`，JDK 17；口令仅经 `--ks-pass file:` 传给签名工具）：
```powershell
apksigner sign --ks secrets/android-release/xdownload-release.p12 --ks-type PKCS12 `
  --ks-key-alias xdownload_release --ks-pass file:secrets/android-release/keystore.pass `
  --v1-signing-enabled true --v2-signing-enabled true --v3-signing-enabled true `
  --out mobile/android/build/release-key-pin/apk-with-release-key.apk `
  mobile/android/build/apk/XDownload-Mobile-P2-close-debug.apk
apksigner verify --verbose --print-certs mobile/android/build/release-key-pin/apk-with-release-key.apk
```
- 实测（`w15-inc3-apksigner-verify.txt`）：`Verifies`；APK 含 v2 与 v3 签名块（加 `--min-sdk-version 24` 校验时 `v2: true`、`v3: true`；默认按 manifest minSdk 29 校验时使用 `v3: true`、`v2: false`、`v1: false`）；`Signer #1 certificate DN: CN=XDownload, O=XDownload`；`certificate SHA-256 digest: 6cc9197c865912a153ff074f3b09634e191b218006f79ddee8b75421a506183e`；key algorithm RSA，key size 4096。
- Node 工具与 selftest 不读取 keystore/口令/私钥；仅 apksigner 在签名步骤读取口令文件。私钥与口令未打印、未以文本形式输出。

## 4. trust.json 更新前后

| 渠道/平台 | 更新前 | 更新后 |
|---|---|---|
| stable/android | `pending-release-cert`，null | `pinned`，`6cc9197c865912a153ff074f3b09634e191b218006f79ddee8b75421a506183e`，`release`，`debugOnly=false` |
| stable/harmony | `pending-release-cert`，null | 保持 `pending-release-cert`，null（不虚填） |
| beta/android | `pinned`，debug `77948686fcedac944d9a76e50ede0b8e6a8d54aa9d0771ae9fe269f79792a8d0` | 保持（debug、debugOnly=true） |
| beta/harmony | `pending-development-cert`，null | 保持 `pending-development-cert`，null |

- `source` 写明 `apksigner verify --print-certs mobile/android/build/release-key-pin/apk-with-release-key.apk`、内部 pin-signed 说明、APK sha256、DN/RSA4096/v3。未新增字段（保持严格 5 字段 schema）。
- `ota/mobile/trust.json` 新 sha256 = `5778db638b5ce242ac85774f9a9265bbf291fb1b04d4334916b719c73941f545`（size 1697）。
- 交叉校验：stable pin（`6cc9197c…`）≠ beta/android debug pin（`77948686…`）；`check-trust` 对 pending trust 夹具 exit 16/TRUST，对缺失文件 exit 3/IO。

## 5. ota-tool.mjs / selftest.mjs / README 更新

- `ota-tool.mjs`：新增 `assertStableAndroidReleasePin`（稳定渠道 Android 必须 pinned+release+debugOnly=false 且不与任一 beta pin 相同）与 CLI `check-trust [--trust FILE]`；verify/readback 的既有签名、URL、trust、回读语义保持；帮助文本更新。`check-trust` 正常输出 stable/android pinned 与 harmony pending 状态 JSON（无秘密）。
- `selftest.mjs`：原 68 用例语义保留/更新（01–67 除 41 外保持；41 改核对默认 trust 新状态；68 改为默认 trust 对 stable 非 pin 证书 fail-closed，pending 阻断由夹具 trust 用例 43 覆盖）；新增 69–72（默认 trust stable/android release pin 正例；stable/harmony pending 阻断；beta/harmony pending 阻断；stable 使用 beta debug 证书阻断）。
- 结果：`node mobile/tools/ota/ota-tool.mjs selftest --log mobile/docs/p4/w15-inc3-selftest-output.txt` → exit 0；`OTA-SELFTEST=PASS total=72 pass=72 failed=0`（输出 sha256 `e3a15910b2205b9cf12bb3e57fc69ff7b6f962011f62c53d8a0cbba302de88f0`）。README 已更新 pin 流程、trust 当前值、check-trust、72 用例与未决项。

## 6. 官网 2.0 移动端链接（本地 diff/校验，未部署）

- 现状：本地 `website/download.html` 与 `website/en/download.html` 原先只有 1.3.1 移动端卡片（`/downloads/...`），无 2.0 移动端段落。按裁定 ② 在保留旧 1.x 卡片原样不动的前提下新增 2.0 移动端段落（Android 与 Harmony 各一卡），直链统一为：
  - `https://xdownload.cn/ota/mobile/files/android/XDownload-2.0.0-android-arm64.apk`
  - `https://xdownload.cn/ota/mobile/files/harmony/XDownload-2.0.0-harmony.hap`（卡片标注 pending、`aria-disabled="true"`、`rel="nofollow"`，不作为对外可用渠道）
- 旧 1.x 链接保持：`/downloads/android/XDownload-1.3.1-android.apk`、`/downloads/harmony/XDownload-1.3.1-harmony.hap` 各页各 1 处。未扩白名单、未改主机；无数据文件/生成器需要重生成（`bump-site-version.py` 只写版本/更新记录；`gen-redirect-stubs.py` 只生成语言桩页；新卡片未用 `data-dl`，`verify-site-release.ps1` G4 既有引用面保持）。
- 本地校验：`WEBSITE-DOWNLOAD-VALIDATION=PASS checks_failed=0 pages=2`（doctype、唯一 `</html>`、2.0 两平台 canonical 链接各 1、无 http/www/查询串/片段、2.0 段无 `/downloads/`、旧 1.x 链接保留、harmony `aria-disabled`）；diff 见 `mobile/docs/p4/website-download-diff-20261220.txt`（sha256 `e87310babfe58d03e6928bae40f0eec1fb8249aea9f784cc3080c904a775335c`），校验输出见 `website-download-validation-20261220.txt`。
- 既有 `scripts/check-version-sync.ps1 -Version 1.4.20 -Scope All` 的下载页子项通过（5 个下载页均含 v1.4.20）；全站门禁因既有 `index.html` 的 v1.4.19 与 `versions/latest.json` 1.4.19 差异 exit 1（与本次下载页改动无关，既有状态）。
- 2.0 文件名采用签名连续性执行单示例命名（`XDownload-2.0.0-android-arm64.apk` / `XDownload-2.0.0-harmony.hap`）；正式发布时须与 manifest 的 `<file>` 对齐。

## 7. CI 接入与全量运行

- `mobile/tools/ci/run-mobile-ci.ps1` 新增第 16 步 `ota-trust-gate`（原 15 步 + 新增 1 步）；新脚本 `mobile/tools/ci/ota-trust-gate.ps1` 依次运行：
  1. `node mobile/tools/ota/ota-tool.mjs selftest --log <OutDir>/ota-selftest.log`
  2. `node mobile/tools/ota/ota-tool.mjs check-trust --trust ota/mobile/trust.json`
  任一步非 0 或日志缺失即失败；默认 trust 缺失为 exit 3/IO，pending/不匹配为 exit 16/TRUST（selftest 用例 43/44/45/47/48/50/51/68/70/71/72 覆盖）。
- 全量命令：`powershell -NoProfile -ExecutionPolicy Bypass -File mobile/tools/ci/run-mobile-ci.ps1 -OutDir build\ci\w15-inc3-full-20261220 -LogFile mobile\docs\p4\w15-inc3-ci-full-20261220.log`；`SkipGo=False`、`Fast=False`。
- 结果：exit 0；`RESULT: PASS run=16 pass=16 fail=0 skip=0 notrun=0 elapsed=245.7s`；`ota-trust-gate` PASS（selftest 72/72，check-trust exit 0）；全量日志 `mobile/docs/p4/w15-inc3-ci-full-20261220.log`，`summary.json` 位于 `build/ci/w15-inc3-full-20261220/summary.json`。Go adapter 两步真实 `go build` 通过（本机 Go 1.26.11），Android Gradle 未使用。

## 8. 并发、冻结面与未决项

- 并发：22:08 初查发现 p4-engine-align 的 `go.exe test -list ^Test ./internal/core/persist`（PID 12824）与持久 hvigor Java daemon（PID 19528），随后先做 keystore/网站/Node 工作；22:17 复查无 go/gradle 活动构建（仅 hvigor daemon 与 DSH 进程），再运行全量 CI；CI 内含 Go adapter 两步真实 `go build`，全绿。
- 冻结核对：既有 APK 哈希未变（见 §3）；未改 P1 criteria/evidence/证据、主清单、既有 cha-* 脚本、契约、Android 源码、Go 源码；仅写 `ota/mobile/trust.json`（未生成公共 manifest）；未开真机、未执行 adb/hdc、未运行 Windows 端产物、未写公共 latest/OTA、未部署生产、未 git commit。
- 未决项：① Harmony release/development 证书 DER SHA-256（`stable/harmony`、`beta/harmony` 保持 pending，不阻塞 Android）；② 正式 2.0 Android release 构建与签名的真实产物验收、公共 `ota/mobile/manifest.json`/`.sig` 与包体发布审批；③ 官网本地下载页变更的生产部署审批；④ 2.0 实际文件名与页面占位命名的发布前对齐。
