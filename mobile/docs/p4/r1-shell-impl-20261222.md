# R1 · Harmony 网关回退壳 ArkTS 实现（2026-12-22 r1-shell-impl）

> 基线：t4-harm-arch-20261222.md 三层架构/接口清单。零 commit / 零真机 / 零外发网络 / 产物零覆盖。

## 1. 实现清单（2.0 网关壳主流程）

1. **nxd 桥 7 方法面**（Index.ets NxdBridge + javaScriptProxy methodList 7 项）：
   downloadTask / vibrate / getHaptic / setHaptic / exportLegacy（R1 原有）+
   **openNewTask(urls)**（parseShareUrls 校验→jsCallNxdOpen 转发 WebUI）+
   **engineStatus()**（engineStatusJson 快照单源，无轮询时 `'{}'`）。
2. **NxdShellEvents 7 回推面**：nxdOnProgress / nxdOnExportProgress / nxdOnExportResult /
   nxdOnNetworkMetered / nxdAndroidBack（R1 原有）+ **nxdOnEngineState**（每拍快照 JSON）+
   **nxdOnTaskUpsert**（终态 completed/failed，v2 预留载荷 taskUpsertJson）。
3. **错误映射接线**：pushExportResult 对遗留码（E_BUSY/E_NO_GATEWAY/E_EMPTY/E_WRITE）经
   `mapLegacyExportCode→mapErrorCode` 归一 v2 20 码，回推体并排新增 errCode/errRetryable/errKey；
   downloadTask 失败路径 `mapErrorCode('E_NETWORK')` 落 hilog 可 grep。
4. **URL/kind 判定接线**：drainPendingShare 用 parseShareUrls（过滤/去重/上限 50）+
   classifyUrl 分 kind 记日志，转发串与 Android 壳契约一致。
5. **文件桥接**（R1 原有保留）：filesDir/downloads 保存目录、.part→rename 转正、
   `sanitizeFileName` 防目录穿越（gatewaybridge 单源，Index 复用）。
6. **通知桥接**（R1 原有保留）：dlnotify 回传通知 2001 / 引擎进度 2002 / 终态 2003，
   四语言 notice.* 口径不变。
7. **SAF/HM（方案 B）**：本 SDK 无 FOLDER_SELECT，目录选择维持 NOT_RUN；导出落私有
   filesDir/downloads/XDownload-export-<ts>/，回执如实回报 dir（沿 LEAD 裁定④）。
8. **gatewaybridge 纯函数单源化重构**：normalizeGwBase/deriveGwBase/文件名清洗全部收敛到
   normalizeGatewayBase / sanitizeFileName（Index 委托调用，消除双份实现）。

## 2. 证据

- **等价单测**：`node harmony/scripts/test-gatewaybridge.cjs` → `GATEWAYBRIDGE-EQUIV-TEST=PASS
  passed=16 failed=0`，exit 0。16 项含：20 码/errs.v2.json 逐码比对、retryable 表、
  classifyUrl 7 例、sanitizeFileName/normalizeGatewayBase/parseShareUrls/mapLegacyExportCode/
  engineStatusJson/taskUpsertJson、桥方法面+回推面 7+7 名称契约存在性断言。
- **ArkTS 编译**：hvigor `:entry:default@CompileArkTS` Finished，`assembleHap BUILD SUCCESSFUL`，
  exit 0（仅既有 deprecation WARN，无错误）。
- **debug HAP**（新名零覆盖，另存 harmony/build/harmony/）：
  `XDownload-2.0.0-harmony-debug-20261222-203952.hap`
  sha256=`bcd7aa707a2d577eda52b60c2d316c5991e3ab589c208dce31b560d46018dedd`
  size=501503（构建脚本已自动追加 SHA256SUMS.txt）。

## 3. NOT_RUN

- 真机 CH-B 验证：本轮未申请通道（零申请）——nxd 7 方法/7 回推仅静态+等价单测证据。
- cert 签发环节：release 签名/AGC/品牌资源（G1-G5，见 t4-exec-cert-ready-20261222.md）。
- hypium 真跑：@ohos/hypium 本地缓存缺失，ohpm 需外发网络（E-4 口径沿用）。
- nxdOnTaskUpsert 仅推终态预留载荷，全量 TaskSummary 待 XdModelsV2 RPC 接入。
