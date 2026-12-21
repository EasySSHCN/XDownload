# W-15 第一增量：OTA 清单/验签/回读/防降级工具原型

> 日期：2026-12-20 ｜ 范围：非真机、仅 Node 工具与文档 ｜ 未写公共 latest/OTA/渠道，不冒充正式发布；P1 criteria/证据/候选 APK/主清单/既有 cha-* 脚本/契约 v1/Android 源码保持原样。
> 产物：`mobile/tools/ota/ota-tool.mjs`、`selftest.mjs`、`README.md`；`mobile/docs/p4/w15-ota-inc1.md`、`w15-selftest-output.txt`；W-14 设计见同目录 `w14-migration-design.md`。

## 1. 现有 OTA 盘点与取舍

- 桌面链：`internal/update/update.go` 的 `Manifest` 仅 `version/url/sha256/size` 入规范串，Ed25519 签名为 `sig`（hex）；`PubKeyHex`/`PubKeysHex` 包级注入，`ManifestPubKeyHex` 为清单内置公钥；`cmd/xd-tools` 提供 `sign-manifest`/`verify-manifest`，`scripts/regen-ota.ps1` 签桌面清单。移动端按设计 §15.3 采用**原始字节签名 + 独立 `.sig`（base64）+ `sigVersion`/`certSha256`**，与桌面签名字节域不同（两套产物不互换）。
- 密钥/证书：`secrets/keys/manifest-ed25519.private.key`（128B 文本，存在；未读取内容）、`secrets/keys/manifest-ed25519.public.key`（32B，仅只读指纹）。公钥指纹 `fe0efab688667c32aec5b3a511e20ad97ac8d04678661d31cbd14b7b6e6ec340` 与 `internal/update/update.go:46` 内置值**一致**；本轮未新建/导出/打印密钥内容，未用生产私钥签名。
- 设计/裁定：manifest 保持 13 字段，无 `keyId`（裁定 C 不升 v2）；`sigVersion=1`；`certSha256` 小写 64-hex；channel=`stable|beta|internal`；`platform`/`abi`/`minVersion`/`rolloutPercent` 在签名字节内，改任一字段即验签失败。
- 排除的方向：未沿用桌面 4 字段规范串/hex `sig`（与 §15.3 冲突）；未新增 `keyId`；未增加 `keygen` 命令；未实现 Android 安装/APK 证书解析/鸿蒙侧载页面；未创建公共 `ota/mobile/manifest.json`。

## 2. 工具行为（schema v1）

- `sign`：`--manifest --key [--out] [--force]`；先严格校验（UTF-8 无 BOM、JSON、任意层级重复键、13 必需字段、未知字段、类型/范围、`sigVersion=1`、`certSha256` 小写、`url` 须 https 无凭据），再 Ed25519 签原始字节，默认写 `<manifest>.sig`（base64 64B+换行），写后回读长度。
- `verify`：严格解析/重复键 → 字段/证书格式 → 验签 → 可选 `--expect-cert-sha256` → platform/abi 期望 → 可选本地包体 `size`+`sha256` → 防降级 → `minVersion` → rollout。防降级阈值 `max(currentVersionCode, highestVersionCode)`，`versionCode <= 阈值` 即拦截；SemVer 支持 prerelease；rollout 桶=`sha256("xdownload-ota-v1:"+platform+":"+channel+":"+installId)` 前 4 字节大端 `%100`，0 未命中、100 命中、部分灰度缺 `installId` 未命中。
- `readback`：本地文件或 HTTP(S) 回读 `manifest`+`.sig` 后走完整 verify；`--expect-sha256` 校验原始字节摘要；URL 模式 `--local-manifest` 做逐字节比对；`--package` 可选校验本地包体。回读默认仅 loopback（`localhost`/`127.0.0.1`/`::1`）；其他 host 须显式 `--allow-host` 且 https；拦截重定向、凭据 URL、>1MiB 响应；不抓取清单 `url` 字段。
- 退出码：0 OK；2 用法；3 I/O；4 JSON；5 schema；6 重复键；7 签名/验签；8 证书；9 platform/abi；10 降级；11 minVersion；12 灰度未命中；13 URL/主机；14 包体；15 回读/比对。stdout 末行为 JSON（不输出 `.sig`/密钥原文）。
- 密钥接入：`--key/--pubkey` 或 `XD_OTA_SIGNING_KEY/XD_OTA_PUBKEY`；支持现有 128-hex 私钥/64-hex 公钥及 PKCS8/SPKI PEM 或 32B raw。工具不自动读 `secrets/keys/*`，不硬编码秘密。

## 3. 验证命令、exit code 与结果

```powershell
Set-Location XDownload
node mobile/tools/ota/ota-tool.mjs selftest --log mobile/docs/p4/w15-selftest-output.txt
# exit 0；OTA-SELFTEST=PASS total=36 pass=36 failed=0（日志 38 行，真实输出见文件）
```

| 类别（selftest 用例号） | 结果（真实 exit/code） |
|---|---|
| 正例：sign/verify、包体、HEX/PEM 密钥（01–05） | exit 0 / OK |
| 写保护/坏清单签名输入（06–07） | exit 3/IO；exit 5/SCHEMA（坏清单未产出 `.sig`） |
| 篡改清单、改签名字节、坏 base64、错公钥（08–11） | exit 7 / SIGNATURE |
| 重复键、缺字段、未知 `keyId`、`sigVersion=2`（12–15） | 6/DUPLICATE_KEY、5/SCHEMA（其余 3 项） |
| 证书大写、期望证书不符（16–17） | exit 8 / CERT |
| platform/abi 不符（18–19） | exit 9 / PLATFORM |
| 降级：等于、更低、历史最高（20–22） | exit 10 / DOWNGRADE |
| minVersion 不足（23） | exit 11 / MIN_VERSION |
| 包体篡改、非 https url（24–25） | 14/PACKAGE；13/URL |
| 灰度 0、50 命中/未命中/缺 installId（26–29） | 12/ROLLOUT；0/OK；12/ROLLOUT；12/ROLLOUT |
| 本地回读 OK/摘要不符（30–31） | 0/OK；15/READBACK |
| loopback HTTP 回读 OK、远端篡改、本地副本不符（32–34） | 0/OK；7/SIGNATURE；15/READBACK |
| 非白名单主机、302 重定向（35–36） | 13/URL；15/READBACK |

只读盘点命令（Node 读取公钥文件与 `update.go` 常量）：输出 `publicKeyBytes=32`、`publicKeyFingerprintSha256=fe0efab6…`、`builtinMatchesFile=true`、`privateKeyFileExists=true`、`privateKeyBytes=128`；未打印任何密钥正文或私钥内容。

## 4. 产物哈希与改动文件

| 文件 | SHA-256 |
|---|---|
| `mobile/tools/ota/ota-tool.mjs` | `5cc8c453769bc96bda02af63308868c2b783f759f5bd477a6fa963a895e33953` |
| `mobile/tools/ota/selftest.mjs` | `97ca36259bf2944afac809ee13de8e94adc928a86a1c52788d1de128ecfa09c2` |
| `mobile/tools/ota/README.md` | `948ae7a05189fa1668ee165276f188e6a3684dccb34267857e802f6a44b7656a` |
| `mobile/docs/p4/w15-selftest-output.txt` | `d9af6b403d834589203c5f34bef153c9e041325dc51e335a592625ad7cd1680c` |

新增（未改冻结面）：上述 4 件 + 本文件 + `mobile/docs/p4/w14-migration-design.md` + `mobile/docs/p4/fixtures/legacy-export-sample.TEST-ONLY.json`。

## 5. 并发/构建状态

- 开始时本机观测到 2 个 Gradle/Kotlin 相关 `java.exe` 进程（PID 19000、10320，命令行含 Gradle/Kotlin 缓存与编译器），按约束未并发启动 Go 构建或长测试；本次仅运行 Node 工具与自测（<1 分钟），未启动 Android Gradle、未开真机、未执行 adb/hdc、未运行 Windows 端可执行文件。
- 未跑 Go 构建/测试：Go 侧本轮无改动，且 Android 构建进程在跑；不把“未跑”写成通过。

## 6. 未决输入（需 LEAD/发布侧）

1. 生产公钥最终确认：是否以现有 `secrets/keys/manifest-ed25519.public.key`（指纹 `fe0efab688667c32aec5b3a511e20ad97ac8d04678661d31cbd14b7b6e6ec340`）作为移动端内置公钥；后续由发布/Android 棒落 `ota/mobile/pubkey.ed25519`（本轮未复制密钥）。
2. 每渠道 `certSha256` 映射：Beta（Android Debug `77948686…` / Harmony Development `5be864bb…`）与正式 release（如 Harmony `f899f425…`）的正式证书值/渠道绑定需发布侧给定；工具已留 `--expect-cert-sha256` 注入点。
3. 生产 OTA manifest 回读域名/URL 与发布回读时机；生产读取时 `--allow-host` 白名单由 LEAD/发布侧确认。本轮未做公网访问。
4. Android 下一棒：`platform/update/` 客户端验签/版本比较/下载/APK 包名、签名证书、versionCode 校验/系统安装确认/重启回读；鸿蒙侧载引导。当前工具只做清单与包体摘要层，未验证 APK 内部签名/包名。
5. W-14：`w14-migration-design.md` 的导入格式冻结提案（`xdownload-legacy-export@1`）、目录/保留策略、冲突默认策略待 LEAD 确认。

## 7. 剩余 P4 清单

- W-13（另一代理）：BT/HLS/代理/校验/限速第一批与功能矩阵；本轮未触碰。
- W-14：`mobile/engine/migrate/` Go 实现（backup/manifest、legacy snapshot 适配器、W-19 格式解析、staging/原子切换、`migrated` 标记/回退、冲突去重）+ 夹具/故障用例 + facade 接入 + CH-A 演练。
- W-15：Android `platform/update/` 与系统安装确认、鸿蒙官网/系统确认侧载引导、P4 OTA 用例、发布回读脚本/渠道证书映射、真机 OTA-1..7 验证。
- W-19：W-14 格式冻结后按裁定 B 走 1.x 旧发布链；两端导出入口（不含凭据）与旧签名覆盖安装证据。
