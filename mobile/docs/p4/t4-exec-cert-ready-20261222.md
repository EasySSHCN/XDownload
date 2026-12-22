# T4 · cert 到位即实施 · 执行单草案（2026-12-22 t4-harm-arch）

> 性质：代码侧先行收口清单，cert/资源到位后逐项执行。对照 harm-hap-prep-20261222.md 缺口 G1-G5。
> 原则：cert 到位 ≠ 等开工 —— 本单内"已完成"项均已零网络零真机落地。

## 代码侧已完成（本轮 T4，无需 cert）

| # | 项 | 产物 | 状态 |
|---|---|---|---|
| C-1 | 2.0 Harmony 分层架构文档（壳层/引擎通信层/本地能力层 + nxd 桥面 + 20 码对齐 + 四语言键位 + Android 同构对照） | `mobile/docs/p4/t4-harm-arch-20261222.md` | DONE |
| C-2 | 接口先行 ArkTS：NxdJsBridge/NxdShellEvents/NxdError/TaskKind + 20 码映射 + classifyUrl 纯函数（全 JSDoc） | `harmony/entry/src/main/ets/common/gatewaybridge.ets` | DONE（CompileArkTS 编译通过，随 debug HAP exit 0） |
| C-3 | 单测框架：hypium 用例骨架（31 断言面）+ 等价执行器 | `harmony/entry/src/test/{LocalUnit,List}.test.ets` + `harmony/scripts/test-gatewaybridge.cjs` | DONE（等价执行器 8/8 PASS exit 0，20 码+retryable 与 errors.v2.json 真源逐码比对一致） |
| C-4 | debug 构建留证（零覆盖） | `harmony/build/harmony/XDownload-2.0.0-harmony-debug-20261222-202708.hap` sha256=445796ec…c914b size=474590 | DONE（BUILD-EXIT=0） |

## 待 cert / 资源到位项（逐项执行单）

### E-1（G1）release 真实签名
- 前置：LB 提供 AGC release p12 / p7b / cer。
- 命令：`powershell -File harmony/scripts/build-hap.ps1 -Stage release -StoreFile <p12> -StorePassword <pwd> -KeyAlias releaseKey -KeyPassword <pwd> -Profile <p7b> -Cert <cer>`。
- 验收：BUILD-EXIT=0 且 release HAP `arcgistore` 签名段存在；SHA256SUMS 追加 + BUILD-MANIFEST.md 生证明登记。
- 现状：release 分支缺材料 fail-fast `WAIT-CERT` exit 2（已在流水线内置，不虚签）。

### E-2（G4）beta/harmony 证书 pin 入 ota trust.json
- 前置：cert DER（与 beta-prep 同源）。
- 动作：公钥指纹/DER sha256 写 ota trust.json harmony 正式+beta 段 → `check-trust` 复验 exit 0。

### E-3（G5）AGC client id / release fingerprint 回填
- 前置：LB AGC 后台取值。
- 动作：module.json5 / build-profile.json5 回填 → assembleHap 复构建 exit 0。

### E-4（无 cert 也可做，仅差 ohpm 网络）hypium 单测真跑
- 现状：`hvigorw test` 目标存在（UnitTestArkTS 已执行到编译段），失败唯一原因 = `@ohos/hypium` 未安装（本轮禁外发网络）。
- 动作：允许 ohpm registry 的窗口内 `ohpm install @ohos/hypium` → `hvigorw test --mode module -p module=entry@default` exit 0 → 回执替换等价执行器证据。

### E-5（G2/G3）AGC 上架元数据 + 品牌资源
- 前置：LB W-20 回填（隐私声明 URL/版权信息/正式 2.0 startIcon/app_icon/启动页品牌色定稿）。
- 动作：资源落包 + module 内嵌隐私入口 → assembleHap 复构建 → 截图留证（零真机，产物级复核）。

### E-6（G1 后续）AGC 上架提交
- 前置：E-1~E-5 全绿。
- 动作：证书/隐私声明/截图/版本说明 → AGC 提交（W-20）。

## 红线确认
- 零 commit / 零 push / 零真机（CH-B 零申请）/ 零外发网络 / 零覆盖既有产物（含 48050246 证据件）——本轮全程未触。
