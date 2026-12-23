# W-20 / Harmony cert 就绪核对（2026-12-23）

> 对照 `docs/手机端重构-AGC-profile变更核对清单-20261219.md`、`ota/mobile/trust.json`、`mobile/tools/ota/ota-tool.mjs`（2026-12-23 实测：`check-trust` exit 0；`selftest` 86/86 PASS；全部本地只读/零外发）。

## 1. W-20 清单回填状态（逐项）

| 清单项 | 当前值/状态 | 标注 |
|---|---|---|
| §2 bundleName | `cn.xdownload.mobile` | 已填（事实基线，未变） |
| §2 工程 versionName/versionCode | 清单写 `1.4.19/1041900`→目标 `2.0.0/2000000`；现 `harmony/AppScope/app.json5:5-8` 为 `2.0.0/2000100`（harm-hap 预留 beta 号段） | 已填但已漂移；**2000000 vs 2000100 口径待 LEAD/LB 定版** |
| §2 当前 release profile 文件 | `<LOCAL_HOME>/harmony-key/XDownload-releaseRelease.p7b`（2026-12-03，4078B） | 已填（旧件在位） |
| §2 profile version-name/version-code | `2.0.0 / 2` | 已填；**version-code=2 未更新** |
| §2 profile type / 分发类型 | `release / app_gallery` | 已填；分发类型对侧载影响**仍空** |
| §2 profile bundle-name | `cn.xdownload.mobile` | 已填 |
| §2 release 证书 SHA-256 / DN / 有效期 | `f899f425…31da` / `CN=王振安…Release` / 2026-12-03–2029-12-03 | 已填（未变） |
| §2 工程 signing 现状 | 产品 `default` 仍指向 `default`；`release` 配置指向旧 p7b/cer（`harmony/build-profile.json5:17-28`） | 已填；P2 未切 |
| §2 旧分发 HAP 签名 | Development `5be864bb…` | 已填 |
| §2 账号/口令 | 口令由 LB 持有，不入库/文档 | 已填（边界口径） |

**LB 侧请求项（§1/§3）**：更新 AGC release profile（versionName 2.0.0 / versionCode 目标值 / p7b）→ **仍空**；确认 `app_gallery` 是否影响官网侧载 → **仍空**；回传 p7b 路径/APP ID/证书别名 → **仍空**（`<LOCAL_HOME>/harmony-key/` 仅有旧 p7b，无 `XDownload-releaseRelease-2.0.0.p7b`）；AGC 版本配置同步 → **仍空**。

## 2. 项目侧 P1–P8 回填状态

| 项 | 状态 | 现状/证据 |
|---|---|---|
| P1 版本位单源 | **仍空（部分）** | app.json5 现为 2.0.0/2000100，不是由 `mobile/version.json` 生成；与清单 2000000 冲突 |
| P2 build-profile release + 默认切 release | **仍空** | `harmony/build-profile.json5:17-38` release 材料指旧件，`default` 产品 signingConfig=default |
| P3 release 构建 | **仍空** | 无 release HAP；`harmony/build/harmony/` 仅 debug HAP（最新 2026-12-23 03:26） |
| P4 release HAP 验签/解包核对 | **仍空** | 无产物可验 |
| P5 证书指纹/profile version-code 核对 | **仍空** | 待 P4 |
| P6 产物登记 + manifest certSha256 | **仍空** | 无 stable HAP/`ota/mobile/manifest.json` |
| P7 CH-B 侧载/全新安装/旧签名负例 | **仍空** | 未申请窗口（禁真机） |
| P8 回填 P0 证据 A 节 + inbox | **仍空** | 无新 p7b/profile 字段记录 |

## 3. harmony trust.json 双 pending 对应关系

| trust 条目 | 当前状态 | 对应证书/解锁条件 | 阻断面 |
|---|---|---|---|
| `stable/harmony` | `pending-release-cert` / `certSha256=null`（`trust.json:12-18`） | 正式 release profile 证书 DER SHA-256（目标指纹 `f899f425…`，以实际 release HAP 提取为准） | Harmony stable OTA 校验阻断 |
| `beta/harmony` | `pending-development-cert` / `certSha256=null`（`trust.json:28-34`） | 实际 dev/beta HAP 的 Development 证书 DER SHA-256 | Harmony beta OTA 校验阻断 |
| `stable/android` | `pinned` / `6cc9197c…` / release / `debugOnly=false`（`trust.json:5-11`） | 已就绪 | 无 |
| `beta/android` | `pinned` / `77948686…` / debug / `debugOnly=true`（`trust.json:20-27`） | 已就绪（仅 beta） | 无 |

## 4. ota-tool pin 就绪命令（cert DER 到位后一条）

```powershell
node mobile/tools/ota/ota-tool.mjs pin --channel stable --platform harmony --cert-sha256 <64-hex-lowercase> --cert-der <cert.der> --source "hap-sign-tool verify-app: DER certificate SHA-256 from <RELEASE_HAP>"
```

> `--cert-der` 会复算 DER SHA-256 必须与 `--cert-sha256` 一致；只允许 `pending-* → pinned`，异证书覆盖被阻断（`ota-tool.mjs:428-469`）。beta/harmony 同法用实际 dev HAP 回填（`--channel beta`）。

## 5. cert 到位后 ≤5 步动作（引用 t4-exec-cert-ready 与 harm-hap-prep）

1. **LB 回填** AGC release profile（versionCode 口径先定）+ p12/p7b/cer 路径；核对 `harmony/scripts/build-hap.ps1 -Stage release` 材料门禁（现状缺材料 fail-fast `WAIT-CERT`，`harm-hap-prep-20261222.md:29-34`）。
2. **出正式 HAP**：`.\harmony\scripts\build-hap.ps1 -Stage release -StoreFile <p12> -StorePassword <pwd> -KeyAlias releaseKey -KeyPassword <pwd> -Profile <p7b> -Cert <cer>` → 复算 SHA-256 → 登记 `harmony/build/harmony/SHA256SUMS.txt` 与 `BUILD-MANIFEST.md`（`t4-exec-cert-ready:17-21`）。
3. **证书 pin**：`ota-tool hap-cert --hap <release HAP>` 提取 DER → 第 4 节命令 `pin stable/harmony`；beta/harmony 用实际 dev HAP 同法回填 → `check-trust` exit 0（`t4-exec-cert-ready:23-25`、`harm-eng2-20261222.md:26-30`）。
4. **G2/G3 落包复构建**：品牌资源/隐私入口/AGC 元数据回填（W-20）→ assembleHap 复构建、产物级复核（`t4-exec-cert-ready:35-37`）。
5. **CH-B 与 AGC**：侧载安装/证书/旧签名覆盖负例（W-20 P7）→ AGC 上架提交（`t4-exec-cert-ready:39-41`、`docs/手机端重构-AGC-profile变更核对清单-20261219.md:60-67`）。

**结论**：cert 仍是唯一 LB 侧外阻；工程侧已就绪（pin CLI、selftest 86/86、build-hap fail-fast、hap-cert 提取）。开工前先解决 **stable versionCode 2000000 vs 2000100** 与 AGC profile 更新口径。
