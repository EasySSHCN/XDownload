# Harmony R1 网关壳 → 正式 HAP 产出 · 架构与流水线准备（2026-12-22 harm-hap 子代理）

> 零发布/零真机（CH-B 零申请）/零 commit；debug HAP 另存 build/harmony/，未覆盖 48050246 证据件。

## 1. 现状盘点（R1 已交付）
- 载体：harmony/ ArkWeb 网关壳（Index.ets 网关 + enginewatch/dlnotify/netmeter/i18n/legacyexport/sharebridge/securestore；SpeedCard 2x2）；module.json5 权限 INTERNET/GET_NETWORK_INFO/VIBRATE，分享/URI skills 已配。
- P3 R1：模式提示/迁移入口/四语言词条三源同步已交付；debug HAP `48050246…`(441,022B, 2026-12-21) 为本地证据。

## 2. 2.0 正式发布缺口清单（上架 AGC 基本面）
| # | 缺口 | 状态 |
|---|------|------|
| G1 | release 签名 profile/cert（AGC 发布证书 + p7b profile，p12 pin 入 trust） | NOT_RUN · 等 LB（cert 未到位；build-profile.json5 "release" 材料路径指向 D:/harmony-key/，有效性未验） |
| G2 | AGC 上架：隐私声明入口（module 内嵌或官网 URL）、版权/开发者信息、AppGallery Connect 元数据 | NOT_RUN · 等 LB（W-20 AGC 回填） |
| G3 | 品牌资源：startIcon/app_icon 需正式 2.0 品牌图 + 启动页 startWindowBackground 品牌色复核 | NOT_RUN · 等 LB 定稿 |
| G4 | beta/harmony 证书 pin 入 ota trust.json（与 beta-prep 同源） | NOT_RUN · 等 cert DER |
| G5 | AGC API 客户端 id / signing release fingerprint 回填 | NOT_RUN · 等 LB |

## 3. 本轮架构先行（已落地，无 cert 部分）
- **流水线** `harmony/scripts/build-hap.ps1`（PS 5.1 + UTF-8 BOM；口径参照 android build-native）：
  1. `-Stage debug|beta|release` + 可选 `-VersionName/-VersionCode` 临时注入 app.json5（finally 恢复原文件，版本位单源不动）；
  2. `hvigorw assembleHap --mode module -p product=default -p buildMode=<mode> --no-daemon`；exit≠0 即 throw，跨步骤 $LASTEXITCODE 清零；
  3. 产物命名 `XDownload-<ver>-harmony-<stage>.hap` → `harmony/build/harmony/`，同名不覆盖（时间戳后缀）；
  4. sha256+size+mtime 追加 `harmony/build/harmony/SHA256SUMS.txt`（入库前需按 BUILD-MANIFEST 口径补构建来源）；
  5. release 缺 StoreFile/Profile/Cert 任一 → fail-fast `WAIT-CERT` exit 2，绝不虚签；路径参数化，cert 到位即一行调用。
- **版本位**：app.json5 → 2.0.0 / 2000100（正式）；beta=2.0.0-beta / 2000000（与 beta-prep-20261222 口径一致，预留 2000001..2000099）。Harmony 侧 versionName 由 bundleManager 运行时读取，无独立 i18n 版本串需改。
- **自测**：`-SelfTest` → `[F1] release fail-fast=OK exit=2`、`[F2] 版本注入 roundtrip=OK`、`[F3] 命名规范=OK`，`BUILD-HAP-SELFTEST=PASS` exit 0。
- **debug HAP**：见回执行（BUILD-EXIT 与 HAP-OUT/SHA256）；存 build/harmony/，未发布未覆盖 48050246。

## 4. cert 到位后剩余动作（≤5 步）
1. LB 提供 AGC release p12/p7b/cer → `.\scripts\build-hap.ps1 -Stage release -StoreFile .. -StorePassword .. -KeyAlias releaseKey -KeyPassword .. -Profile .. -Cert ..`。
2. 复算产物 SHA256 → BUILD-MANIFEST.md 登记生证明（脚本+命令+源提交）。
3. 公钥指纹/DER sha256 入 ota trust.json（harmony 正式+beta 段）→ check-trust 复验 exit 0。
4. G2/G3 品牌与隐私入口落包复构建。
5. AGC 上架提交（W-20）：证书、隐私声明、截图、版本说明 → 回填 G5。

## 5. NOT_RUN 汇总
- release 真实签名/验证：等 cert（G1）。
- CH-B 真机安装冒烟：零申请（红线）。
- AGC 上架元数据与 pin 回填：等 LB（W-20）。
