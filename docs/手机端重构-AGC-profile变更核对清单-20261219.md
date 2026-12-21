# XDownload 手机端重构 · AGC release profile 变更核对清单（W-20）

> 日期：2026-12-19 ｜ 依据：LEAD 裁定（2026-12-19）：profile version-code 对齐由 **XDownload-重构 项目会话**负责材料/提交；**AGC 与签名账号侧实际操作由 LB（账号持有人）执行**。
> 目标：v2.0 正式版 HAP 用 release 证书（`f899f425…`）与 profile（versionName 2.0.0 / versionCode 2000000 / bundleName `cn.xdownload.mobile`）签名；不得用非正式签名冒充 release。
> 配套：`docs/手机端重构-签名连续性方案A-执行单-20261219.md`、`docs/手机端重构-P0证据-签名与数据基线-20261219.md` A 节。

---

## 1. 给 LEAD 转 LB 的请求（一页）

请 LB（账号持有人）在 AGC/签名账号侧执行并回传：

1. **更新 release profile**：bundleName `cn.xdownload.mobile`，versionName `2.0.0`，versionCode `2000000`，type `release`，证书用现有 release 证书（MD5 指纹见 §2，SHA-256 `f899f425…`），生成新 `.p7b`。
2. **确认分发类型**：当前 p7b 的 `app-distribution-type=app_gallery`。确认该类型是否影响官网侧载（系统安装器/官网下载）安装；若影响，需以何分发类型重新生成 profile（账号侧操作）。
3. **回传材料**：新 `.p7b` 放到约定目录并告知 LEAD——建议 `D:/harmony-key/XDownload-releaseRelease-2.0.0.p7b`（文件名可换，路径由 LB 确认）；**消息/文档里不出现口令、私钥或密钥库密码**，只给路径与证书指纹。
4. 如 AGC 后台还有版本配置（versionCode/versionName）需要改为 2.0.0/2000000，请一并更新；上架继续延后（本期只做侧载分发，不提交应用市场审核）。

---

## 2. 项目侧已核对的输入（事实基线，均来自本机只读证据）

| 项 | 当前值 | 目标值 | 来源 |
|---|---|---|---|
| bundleName | `cn.xdownload.mobile` | 不变 | `harmony/AppScope/app.json5` |
| 当前工程 versionName / versionCode | `1.4.19` / `1041900` | `2.0.0` / `2000000`（由 `mobile/version.json` 单源生成） | `harmony/AppScope/app.json5`；目标见主方案 §15.1 |
| 当前 release profile 文件 | `D:/harmony-key/XDownload-releaseRelease.p7b` | 新 p7b（version-code=2000000） | P0 证据 A 节（hap-sign-tool 解出） |
| profile 内 version-name / version-code | `2.0.0` / `2` | `2.0.0` / `2000000` | 同上（现有 profile 的 version-code 与目标口径不一致，需更新） |
| profile type / 分发类型 | `release` / `app_gallery` | `release` / 待 LB 确认（侧载场景） | 同上 |
| profile bundle-name | `cn.xdownload.mobile` | 不变 | 同上 |
| 现有 release 证书 SHA-256 | `f899f42575ce77b6035c49afabba3e16c07bba2444c58531060f48c6f94331da` | 不变（除非 LB 决定轮换） | 同上 |
| release 证书 DN / 有效期 | `CN="王振安(1900680567217742401)\,Release", OU=1900680567217742401, O=王振安, C=CN` / 2026-12-03 至 2029-12-03 | 不变 | 同上 |
| 工程 signing 现状 | `build-profile.json5` 有 `signingConfigs.release`，但产品 `default` 的 `signingConfig` 仍为调试 `default`；尚未用 release 签名构建正式包 | 2.0 正式版构建时切 `release` | `harmony/build-profile.json5`；P0 证据 A 节 |
| 旧分发 HAP 签名 | Development 证书 `5be864bb…`（debug profile，限 2 个 UDID） | 正式版与之不同 → 走卸载重装+导出导入（方案 A） | P0 证据 A 节 |
| 账号/口令 | 加密串在 signing 材料中；口令由 LB 持有 | 不入库、不入文档、不进消息 | P0 证据 A 节 |

> 说明：密钥库/证书/Profile 的真实口令与私钥内容不在本清单中出现；项目侧只声明路径、指纹和字段。

---

## 3. LB 在 AGC/签名账号侧操作步骤（占位符由 LB 填）

1. 登录 AGC 账号 → 进入应用 `XDownload`（APP ID：`[AGC_APP_ID]`，bundleName `cn.xdownload.mobile`）。
2. 打开「证书、App 包与 Profile」/「Profile 管理」→ 找到现有 release 证书（指纹核对：SHA-256 `f899f425…`；如列表显示 MD5 指纹，按 AGC 展示核对）。
3. 更新/新建 **Release Profile**：
   - 应用包名：`cn.xdownload.mobile`
   - 版本号（versionName）：`2.0.0`
   - 版本代码（versionCode）：`2000000`
   - Profile 类型：`release`
   - 分发类型：按第 1 节第 2 点确认结果选择（`[LB 确认后的分发类型]`）
   - 绑定证书：现有 release 证书 `[证书别名/ID]`
4. 下载新 Profile（`.p7b`）→ 存放到 `[约定目录，如 D:/harmony-key/XDownload-releaseRelease-2.0.0.p7b]`。
5. 若 AGC 后台「版本信息」存在旧版本号配置，将 versionCode/versionName 同步为 2.0.0/2000000（不提交审核、不上架）。
6. 回执 LEAD：新 p7b 路径 + 证书 SHA-256 + profile 解出字段（version-name、version-code、type、app-distribution-type、bundle-name）+ 确认的分发类型结论。
   - 不要发送口令/私钥内容。

---

## 4. LB 回传后项目侧的回填与验证清单

- [ ] **P1**：把 `harmony/AppScope/app.json5` 的 versionName/versionCode 改为由 `mobile/version.json` 生成的 `2.0.0` / `2000000`（dev 阶段按单源执行）。
- [ ] **P2**：更新 `harmony/build-profile.json5` 的 `signingConfigs.release` 指向新 p7b；**默认构建切到 release 签名**（通过构建参数/flavor 显式启用，日常 debug 不变）；口令由环境变量注入、不入库。
- [ ] **P3**：执行 release 构建（`hvigor assembleHap --mode module -p product=default -p buildMode=release` 或工程等价命令，构建前确认版本基线），**同一时刻只有一个构建进程**。
- [ ] **P4**：`hap-sign-tool verify-app` 验证签名通过；解包读取 `module.json`：versionName=`2.0.0`、versionCode=`2000000`、bundleName=`cn.xdownload.mobile`。
- [ ] **P5**：证书指纹核对：签名证书 SHA-256 必须等于 `f899f42575ce77b6035c49afabba3e16c07bba2444c58531060f48c6f94331da`（或 LB 轮换后的新指纹，须有记录）；profile 的 version-code=2000000。
- [ ] **P6**：登记产物（SHA-256/size/构建来源/证书指纹/profile 字段）到 `BUILD-MANIFEST` 与发布证据；正式产物按 `stable` channel 写入 `ota/mobile/manifest.json` 的 `certSha256`。
- [ ] **P7**：经 `coord_apply` 申请 CH-B 窗口做只读/安装确认：a) 新 release HAP 侧载安装可用（验证 `app_distribution_type` 影响）；b) 全新安装 release 证书 + 旧导出包导入路径；c) 覆盖安装旧 1.x（旧签名）为负例：系统提示签名不一致并中止；d) 收尾按 XDownload AGENTS（`aa force-stop`、`bm clean`、保留 App 不卸载、释放通道）。
- [ ] **P8**：把新 p7b/profile 字段与验证结论回填到 `docs/手机端重构-P0证据-签名与数据基线-20261219.md` 的 A 节或新记录，并写 `coord/inbox/XDownload-重构.md`。

---

## 5. P0 出口判据（本清单相关）

1. 本清单已交 LEAD 并转 LB（时间、消息记录可查）；
2. LB 回传新 p7b 后，P4–P6 的核对记录齐全（证书指纹、versionCode、签名验证输出）；
3. 侧载可用性与 `app-distribution-type` 的结论有记录（若受限，记录替代路径与责任方）；
4. 不得用旧 Debug/Development 证书或非正式签名产物冒写 `stable` 清单（违反即回退重做）。

---

## 6. 未决/需 LB 确认

| # | 事项 | 需谁/何时 |
|---|---|---|
| A | `app-distribution-type=app_gallery` 是否影响官网侧载安装（目标真机 HarmonyOS 当前版本） | LB/账号侧确认 + CH-B 侧载实测（P7） |
| B | AGC 应用 APP ID、release 证书在 AGC 中的显示别名/ID、Profile 存放目录 | LB 回传 |
| C | 若 AGC 要求 release profile 的 versionCode 只能随上架版本递增（是否接受 2000000 而非 AGC 版本序列），请以 AGC 控制台提示为准并记录 | LB 操作时记录 |
| D | 正式版 Android 新 release 证书方案（生成方式/保管人/CI 注入）另行在 Android 发布计划中定，不属本 Harmony 清单范围 | 项目会话 + LEAD（P0 提出） |
