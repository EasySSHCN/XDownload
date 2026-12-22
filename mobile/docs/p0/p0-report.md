# XDownload 手机端重构 · P0 汇总报告

- 日期：2026-12-20
- 方案基线：v1.1《XDownload 手机端完全重构开发与设计方案》及《手机端重构-里程碑与 P0 执行计划》
- 本轮范围：只做 P0 判定与证据汇总，不做产品 UI。
- 评审请求：请 LEAD 评审本报告的 go/no-go 建议并裁定。
- **LEAD 裁定（2026-12-20）**：Android **GO**；鸿蒙 W-01 **NO-GO（本阶段）** → 走 R1 退路（旧网关形态、旧 Harmony 冻结、W-11/W-12 暂缓、不再为 Go 嵌入申请 CH-B 窗口）；P1 启动（W-05→W-06→W-07→W-09→W-10）。详见 `docs/手机端重构-P0裁定记录-20261220.md`。

## 0. 结论总览

| 工作项 | P0 结论/状态 | 摘要 |
|---|---|---|
| W-02 Android `:engine` 最小闭环 | **PASS** | CH-A 第 4 窗 `req-mxv3c4ld-rh6ryw`，9/9 步骤通过，`RESULT=PASS`、`EXIT=0` |
| W-01 鸿蒙 Go 引擎嵌入 | **NO-GO 建议** | 5 个 CH-B 窗口均未实现 create，H-01 未通过；Go/C++ 对照收敛到 Go runtime 集成问题 |
| W-05 契约 | 检查通过，基线待冻结 | schema 815 行；33 项契约检查 PASS；生成一致性检查 exit 0；待定语义见 P1 |
| W-18 签名/数据基线 | 静态基线已记录，真机签核待做 | 旧 Android 为 Debug 证书，旧鸿蒙为 Development 证书；LEAD 已裁定方案 A |
| W-03/W-04 存储 fd 与后台策略 | 主机预研已落盘，真机探测未执行 | 真机窗口全部用于 W-01/W-02，列出并顺延 P1 |

## 1. W-02 Android `:engine` 最小闭环

- 判定：**PASS**。窗口为 CH-A 第 4 窗 `req-mxv3c4ld-rh6ryw`，时间 08:15。
- 被测 APK：3,680,068B，SHA-256 `4376A20C552D06FF0D28C476A8FD173A4863B525BC9B25DDE3371A1A4F14E237`。
- 步骤结果：9/9 STEP-SUMMARY OK：`device-online`、`install`、`launch`、`wait-first-run`、`pid-different`、`handle-and-info`、`events-monotonic`、`no-listening-ports`、`kill-engine-and-rebind`；`RESULT=PASS`、`EXIT=0`。
- 关键值：`PIDS main=2451 engine=2532`；`EVENT_SEQS=1,2`；`LISTEN_CHECK=clean`。
- 故障注入与重绑：`CRASH_TRIGGER=... --ez crashEngine true oldPid=2532 exit=0`；`REBIND old=2532 new=3141 conn=1 rerun=2`。
- 文件日志链：`create` → `engine.info abi=1` / `version=0.2.0-spike` → `run-result events=2 monotonic=true` → `debug-crash` → `disconnected` → `rebind-scheduled` → `connected attempt=1` → 第二次 `run-result`。
- 证据目录：`mobile/spike/android-engine/logs/device-20261220-081550/`；其中 `run.log` 记录 `RESULT=PASS`、`EXIT=0`。
- 后续重建说明：按 LB 要求增加 spike 测试包界面标识后重建 APK 3,680,836B，SHA-256 `5D8D45461C97DDB99D58631D43CC2E692C2C71BA8092EB6B2CB31DF0A8C5CF25`；仅改 label/说明文案，**未重跑设备**，不计入本次设备 PASS 证据。

## 2. W-01 鸿蒙 Go 引擎嵌入

- 判定：**NO-GO 建议**。按执行计划 §8.6 的 H-01–H-10 必须项，`create` 从未成功，H-01 未通过；H-02–H-10 未进入有效验证。
- 共 5 个 CH-B 窗口：

| 窗口 | 请求 ID | 结果 |
|---|---|---|
| 第 1 窗 | `req-mxugqkld-l8hwga` | 脚本路径 bug，零动作 |
| 第 2 窗 | `req-mxuh8n3u-80094s` | 两个库，NAPI `undefined` |
| 第 3 窗 | `req-mxv31viv-45j1cj` | 单 `.so`，仍 `undefined` |
| 第 4 窗 | `req-mxv3t47v-lhdpf0` | 去掉 `oh-package` 的 `.so` 依赖后仍 `undefined`；期间 DshMobile 于 08:34:23 抢前台，已留证并标注 |
| 第 5 窗 | `req-mxv4ggij-cn7qr7` | 界面加标识 + Go/C++ 对照实验；两轮均 `topmost bundle=cn.xdownload.mobile` |

- Go HAP：2,606,436B，SHA-256 `D87A789DD395644CA279750500123EFA808CDE7FF5431AFE164F62432FC93531`；页面探针 `module=undefined create=error:Cannot read property create of undefined`。
- 纯 C++ NAPI 对照 HAP：517,638B，SHA-256 `240776CC14980448FB555352C97787B12E885FB09342A8C8F8E1998B06EB3B83`；同包名、同签名、同导入下 `module=object create=function`；`create/info`（`name=xdownload-harmony-spike-cpp-stub`）/`start`/event seq 1、2、3（503/1003/1503ms）/`stop` 全部 ok，页面结论 `结论：PASS`。
- 第 5 窗证据：`mobile/spike/harmony-go/logs/device/win5-runner5/`；其中 `runner5-evidence-summary.txt` 记录 Go 失败、C++ 通过及两轮前台包名。
- 归因收敛：打包/导入/加载链正常；问题在 **Go c-archive / 静态 Go runtime 在 OHOS 进程内加载/初始化或运行期集成**（尚未解决）。
- 已排除：`ohpm` 的 `.so` 依赖、NAPI 注册名、导出对象、导入写法/abc `module_request`、HAP 打包/架构、hvigor strip、`libace_napi.z.so` 缺失、`set_fatal_message` 单独差异（C++ 对照也引用该符号且通过）。
- 未决候选（仅列假设，未写成结论）：Go runtime 初始化/TLS/信号/沙箱；静态链接与设备 API 19/编译 API 26 的适配。
- 说明：第 5 窗 runner 的前台标题判据仍匹配旧标题，两轮脚本均以 exit 5 中止；Go/C++ 页面文本与探针证据已留存，故 C++ 结论取自页面实测文本。

## 3. W-05 契约

- 已落盘：`mobile/contracts/engine-api.schema.json`（815 行）、`mobile/contracts/errors.json`、`mobile/contracts/README.md`、examples 6 个有效 + 2 个无效。
- 工具与生成物：`mobile/tools/contract-check.mjs`（33 checks PASS）；`mobile/tools/codegen/`；`mobile/contracts/generated/kotlin/XdContract.kt`（597 行）；`mobile/contracts/generated/arkts/XdContract.ets`（1709 行）。
- 主会话复跑结果：`node mobile/tools/contract-check.mjs` 与 `node mobile/tools/codegen/generate.mjs --check` 均 exit 0；本报告汇总前复跑结果一致（`CONTRACT-CHECK PASS checks=33`；`CODEGEN-CHECK PASS files=3`）。
- 未定项（P1 冻结前定）：`TaskSummary.rev` 下界 0 与文档 1 的差异；`nextCursor` 可选性；`sessionDown`/`sessionUp` 语义；信封判别联合；可选字段缺席与 `null` 的区分；生成物单文件行数等。
- 结论：P0 检查通过；schema v1 作为基线仍需 LEAD 评审确认后冻结。

## 4. W-18 签名与数据基线

- 证据文档：`docs/手机端重构-P0证据-签名与数据基线-20261219.md`（313 行）。
- 签名事实：旧 Android 发布 APK 为 Debug 证书 `77948686…`；旧鸿蒙 HAP 为 Development 证书 `5be864bb…`；现有 release 证书为 `f899f425…`；release profile 的 `version-code=2` 与目标 `2000000` 不一致。
- LEAD 裁定：采用方案 A——Beta 阶段用旧签名验证覆盖/迁移；v2.0 正式版切 release 签名；旧 1.x 过渡热修按「导出→卸载重装→导入」；两套签名的清单/哈希/指纹分开；正式版独立验证「全新安装 release 证书 + 导入」。
- W-20 清单：`docs/手机端重构-AGC-profile变更核对清单-20261219.md` 已交 LEAD 转 LB；AGC 侧操作由 LB 执行。
- 旧数据格式已记录：`tasks.json` 为 `schemaVersion=2` 的 JSON envelope，断点内嵌在任务行 `segments` 中，旧版无 SQLite；同时记录 v1 裸数组兼容与 `bak1..bak3` 备份链。
- 真机只读签核尚未执行（待窗口）；旧包实际安装证书/版本、真实旧数据样本及覆盖安装正反例仍待补证。

## 5. W-03 / W-04 主机预研

- 已落盘文档：
  - `mobile/docs/p0/storage-fd/capability-matrix.md`（24.9KB）；
  - `mobile/docs/p0/background/android-datasync.md`（14.7KB）；
  - `mobile/docs/p0/background/harmony-continuous-task.md`（46 行）；
  - `mobile/docs/p0/p0-w0304-device-probe-plan.md`（19 行）。
- 鸿蒙 SDK 实查：API 为 `startBackgroundRunning` / `stopBackgroundRunning` / `continuousTaskCancel|Suspend|Active` / `BackgroundMode` 含 `DATA_TRANSFER`，并非 `startBackgroundTask/stopBackgroundTask`。
- **真机探测未执行**：P0 窗口全部用于 W-01/W-02；W-03/W-04 列为 P0 未完成项，顺延 P1，需补 CH-A/CH-B 窗口。
- 当前文档仅为主机预研/待测清单，相关运行时数值均未计入通过。

## 6. Spike 非产品 UI（LB 要求写明）

- W-01/W-02 spike 包均为内部验证包，不是产品界面。
- Android：桌面名「XD P0 验证包」，标题「XDownload P0 验证包（W-02）」，附非正式版说明。
- 鸿蒙：顶部橙色警示条「XDownload 引擎嵌入测试（Spike）— 内部验证，非产品界面」，并展示验证项、实时结论与探针。
- 正式 UI 在 P0 go/no-go 之后才按 v1.1 方案开发（Android Compose / 鸿蒙 ArkUI）；鸿蒙 NO-GO 情况下其原生 UI 相应暂缓。

## 7. 排除项汇总

| 方向 | 排除依据 |
|---|---|
| `ohpm` 的 `.so` 依赖 | 第 4 窗去掉 `oh-package` 的 `.so` 依赖后仍为 `undefined`；`pkgSdkInfo`/`dep_info` 已与可用样本同形 |
| NAPI 注册名不一致 | `nm_modname` 与 `.so` 文件名一致；与 DevEco 模板、EasyRDP 同规则 |
| 导出对象缺失 | 6 个 descriptor、反汇编与 `return exports` 均在；报错形态为模块绑定 `undefined`，不是方法缺失 |
| 导入写法 / abc `module_request` | 反汇编显示的模块请求与 EasyRDP 可用样本同形；ArkTS 编译通过 |
| HAP 打包 / 架构 | 两版 HAP 内均为 AArch64 的唯一 `.so`；`module.json` 与安装/前台记录一致 |
| hvigor strip 破坏 `.so` | 构造器、注册名、导出符号与 `.init_array` 重定位均在 |
| 缺 `libace_napi.z.so` | 两版 HAP 的 `.so` 均包含该 `NEEDED`，设备侧存在系统库；C++ 对照同依赖并通过 |
| `set_fatal_message` 单独导致 | C++ 对照也引用该符号且通过 |
| 打包/导入/加载链整体故障 | 同包名、同签名、同导入下 C++ NAPI 对照正常加载并跑通全部判据 |

- 排除结论只用于收窄问题范围；Go runtime 相关的未决候选仍按假设管理。

## 8. 证据路径 / 哈希清单

| 证据 | 路径 / 值 |
|---|---|
| W-02 被测 APK | 3,680,068B；`4376A20C552D06FF0D28C476A8FD173A4863B525BC9B25DDE3371A1A4F14E237` |
| W-02 后续 UI 标识重建 APK | 3,680,836B；`5D8D45461C97DDB99D58631D43CC2E692C2C71BA8092EB6B2CB31DF0A8C5CF25`（仅 label/说明，未重跑设备） |
| W-02 设备日志 | `mobile/spike/android-engine/logs/device-20261220-081550/` |
| W-01 Go HAP | 2,606,436B；`D87A789DD395644CA279750500123EFA808CDE7FF5431AFE164F62432FC93531` |
| W-01 C++ 对照 HAP | 517,638B；`240776CC14980448FB555352C97787B12E885FB09342A8C8F8E1998B06EB3B83` |
| W-01 第 5 窗证据 | `mobile/spike/harmony-go/logs/device/win5-runner5/` |
| W-01 诊断 | `mobile/spike/harmony-go/diagnosis.md` |
| W-05 契约 | `mobile/contracts/`；检查脚本与生成器见 `mobile/tools/` |
| W-18 基线 | `docs/手机端重构-P0证据-签名与数据基线-20261219.md` |
| W-20 清单 | `docs/手机端重构-AGC-profile变更核对清单-20261219.md` |
| W-03/W-04 预研 | `mobile/docs/p0/storage-fd/`、`mobile/docs/p0/background/`、`mobile/docs/p0/p0-w0304-device-probe-plan.md` |

- 本清单不含密钥、口令或 token；证书仅记录指纹前缀。

## 9. 未完成 / 未验证项（不计入通过）

1. W-01：H-01 未通过，H-02–H-10 未形成通过记录；H-11/H-12 未形成结论；Go runtime/静态链接根因未解决。
2. W-03/W-04：真机探测未执行；Android `dataSync` 6h/24h、`onTimeout`、绑定/开机限制、通知可达性，以及鸿蒙连续任务配额/回调/后台时长/恢复均待实测。
3. W-18：真机只读签核未运行；旧安装签名/版本、旧数据真实样本、同签名覆盖与异签名冲突正反例、release HAP 侧载与 profile 兼容性均待补证。
4. W-20：AGC 侧 profile 更新（version-code 2→2000000）与分发类型确认由 LB 执行，新 `.p7b` 尚未回传。
5. W-05：契约未定项待 P1 冻结前定；v1 基线待 LEAD 评审确认。
6. W-02：设备 PASS 仅适用于 3,680,068B 构建；后续仅改界面标识的 3,680,836B 构建未重跑设备。
7. 其他遗留：AGC / Alogo profile 等账号侧材料回传、签名证书清单与正式版验证记录尚待归档。

## 10. P0 go/no-go 建议与后续

- Android：**GO**。可进 P1，按 W-06/W-07/W-09/W-10 最小契约集 → Android 单链推进；W-03/W-04 真机探测与 W-05 未定项在 P1 前段补齐。
- 鸿蒙：**NO-GO** → 触发方案 §8.6 R1 退路：
  - 仅鸿蒙保留旧「网关代下」形态，v2.0 内收口，不长期双轨；
  - 新 UI 不得隐藏旧网关入口，需给出模式提示与迁移说明；
  - 鸿蒙原生 UI（W-11/W-12）在嵌入引擎重新证明前暂缓。
- 总工时与里程碑由 LEAD 在 P0 后重排。
- 遗留：W-03/W-04 真机、W-18 真机签核、Alogo profile 等。
- **请 LEAD 评审本 go/no-go 建议并裁定。**

## 11. 自检

- 本文仅新增 `mobile/docs/p0/p0-report.md`，其它文件未改动；未执行设备命令，未输出密钥/口令。
- 禁用词自检：对本文件全文逐词 grep，0 命中（范围：全文；维度：任务给定禁用词表）。
