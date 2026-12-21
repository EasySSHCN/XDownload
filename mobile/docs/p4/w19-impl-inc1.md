# W-19 旧壳导出热修实现（inc1，1.4.21 / versionCode 1042100）

> 日期：2026-12-21 ｜ 依据：`w19-execution-plan.md` / `w19-compat-matrix.md` / `w19-rollback.md` + LEAD 2026-12-20 22:56 五项裁定（版本/最小例外/发布窗口/CH 口径/manifest schema）｜ 执行：w19-impl 子代理
> 红线遵守：零 commit/push、零 releases/ 触碰、零真机（CH-A 属另批，未申请）、零 website/ 改动、零 coord/ 改动；除线上 latest 复核（只读 HTTP）与构建依赖解析（Maven 只读拉取，见 §6 限制）外无外发网络。

## 1. 线上 latest 复核（构建前，只读）

- `https://xdownload.cn/versions/latest.json`（2026-12-21 21:1x）：`version=1.4.20`、full.sha256=`44957808…ed9d97`、size=34,234,368。
- `https://xdownload.cn/version.txt`：`v1.4.20`。
- 结论：目标版本 **1.4.21 / versionCode 1042100** 成立（下一补丁），不顺延。与执行单 §1（2026-12-20 22:44 查证 1.4.20）一致。

## 2. diff 清单（本棒全部改动）

| 文件 | 改动 |
|---|---|
| `android-shell/app/src/main/java/cn/xdownload/mobile/LegacyExport.kt` | **新增**（纯 JVM）：`xdownload-legacy-export@1` 白名单重建 + 递归敏感键扫描（normKey 剥 `_`/`-`/`.`，token/proxy*/headers/… 命中整批 `E_SENSITIVE`）+ 枚举/数值/URL（userinfo、敏感 query → 条目 `url-sensitive` 不静默丢弃）校验 + 最小 JSON 解析/序列化（fail-fast）+ `buildManifest`（`xdownload-legacy-export-manifest@1`，gatewayHost 仅 host）+ rel 段清洗 + SHA-256 实算 |
| `android-shell/.../DownloadStore.kt` | 增 `EXPORT_ROOT` 常量与 `openExportWrite(context, tsDir, relPath)`：MediaStore `Download/XDownload-export/<ts>/[files/]<name>`（IS_PENDING=1 原子可见，API 29+ 免权限、多层 RELATIVE_PATH）；API 26–28 回退私有 `filesDir/downloads/export-<ts>/<rel>` |
| `android-shell/.../MainActivity.kt` | 增桥方法 `XdShell.exportLegacy(optionsJson)` / `cancelLegacyExport()`；`startLegacyExport`（单线程写，取消标志轮询）：校验失败 fail-fast 回 `nxdOnExportResult{ok:false,code}` → files/ 复制（大小+SHA 双对齐，不符记 warnings 不入 manifest.files；空间预检 ≥文件+32MiB）→ `buildManifest` 回填 → tasks.json/manifest.json 转正 → 结果回执（dir/taskCount/fileCount/warnings）；进度回推 `nxdOnExportProgress` |
| `android-shell/app/build.gradle.kts` | `versionCode 1041900→1042100`、`versionName 1.4.19→1.4.21` |
| `harmony/entry/src/main/ets/common/legacyexport.ets` | **新增**（纯映射）：getTaskDetail 行 → LegacyTask 白名单重建（statusOf/kindOf/isUrlSensitive）；`buildTasksJson`/`buildManifestJson`/`hostOnly`（同 Android 口径） |
| `harmony/entry/src/main/ets/pages/Index.ets` | `NxdBridge`+`nxdProxy`+`methodList` 增 `exportLegacy`；`JS_MIGRATE_INJECT`（方案 B：任务页注入浮动「导出任务(JSON)」按钮+说明条，幂等、200ms 重试一次）；`startLegacyExport`（网关 RPC aria2.tell*→getTaskDetail 映射；`DocumentViewPicker` FOLDER_SELECT 选目录，失败回退私有 filesDir/downloads；`XDownload-export-<ts>/` 先 `.part` 后 rename 转正写 tasks.json/manifest.json；token 只入本机 RPC 请求、零落导出文件）；versionCode/Name 在 app.json5 |
| `harmony/AppScope/app.json5` | `versionCode 1041900→1042100`、`versionName 1.4.19→1.4.21` |
| `scripts/release.ps1` | 3/9 白名单扩移动包 3 件套：`XDownload-$Version-android-arm64.apk` / `XDownload-$Version-harmony.hap` / `xdownload-legacy-export-sample-$Version.json`（仅校验逻辑，未发布） |
| `scripts/release-evidence.ps1` | 增「移动包段」（5b）：`dist\mobile\v<ver>\` 3 件套+MOBILE-ARTIFACTS.md+SHA256SUMS.txt 逐件 sha256↔移动清单比对（MOBILE-OK/NOT-MOBILE 显式判定）；目录缺失=本轮未归档（提示跳过不判 FAIL，历史版本兼容） |
| `android-shell/app/src/test/.../LegacyExportTest.kt` | **新增** JVM 单测 14 用例（见 §3） |

- 冻结面零改动：未动 WebUI `web/dist`、`internal/webui/dist`、引擎 so、P1/P2 候选 APK（6 枚冻结件 SHA 未触碰）、`internal/migrate/`、`releases/`。
- 非本棒改动（如实记录）：`git status` 中 `mobile/android/app/.../MainActivity.kt`（2.0 Android 线）为并行的另一会话所改，w19-impl 未触碰该文件。
- WebUI `migrate` 分组/四语言 `m.mig.*` 词条与 so 重嵌（执行单 §5 WebUI 行）**不在本 inc**——LEAD 裁定②「web dist/so 仅在确需重打包时动，先出最小 diff 清单」；Android 侧入口由 WebUI 后续棒接线（桥已就绪）。

## 3. 测试 / 构建证据（命令原文 + exit code）

- 进程前置检查（2026-12-21 21:01，串行判据）：无 XDownload go/gradle/hvigor 进程（现存 java 为 DshMobile 项目 daemon/单测；构建期间另有其它会话在 `mobile/android`（2.0 线）起 gradle 构建，不同项目目录、互不触碰，已记录）。
- Android：`gradlew.bat -p android-shell :app:clean :app:testDebugUnitTest :app:assembleDebug --console=plain` → 首跑 `--offline` exit 1（传递依赖 lifecycle-runtime-ktx 2.6.2 等无缓存）；改在线解析后 **exit 0 / BUILD SUCCESSFUL**（第二轮 `:app:testDebugUnitTest :app:assembleDebug` exit 0，41 tests/0 FAIL：LegacyExportTest 15 + SafPathMapperTest 17 + WidgetIdleGateTest 5 + WidgetProgressTest 4；首轮 41 tests/2 FAIL（hostOnly userinfo 截断、控制字符未折叠连续段）已修后全绿）。
- APK 产物（另存，不覆盖冻结件）：`dist/mobile/P4-w19-1.4.21/XDownload-1.4.21-android-arm64-debug.apk`；SHA256 `b0c2b593bc9b1f84e4618637a261e252050769ee0ec8c3864e363d6f03cb6515`；大小 16,034,907 B。
- 版本回读（aapt dump badging）：`name='cn.xdownload.mobile' versionCode='1042100' versionName='1.4.21'`，native-code arm64-v8a ✓。
- Harmony：`hvigorw.bat assembleHap --mode module -p product=default --no-daemon`（harmony/）→ 首跑 CompileArkTS 5 ERROR（`exportBusy` 误声明到配置页 struct；本 SDK `DocumentSelectMode` 无 `FOLDER_SELECT`）→ 修正后 **exit 0 / BUILD SUCCESSFUL**（debug 签名 HAP，仅本地证据不发布）：`dist/mobile/P4-w19-1.4.21/XDownload-1.4.21-harmony-debug.hap`；SHA256 `a8e1b76bfce74380d8e3d01d57c8f9c5896336d20bcc7ab6f4e155e94500fed2`；大小 474,584 B；pack.info 回读 `version{code:1042100,name:"1.4.21"}` ✓。
- 脚本语法门禁：两脚本 `[System.Management.Automation.Language.Parser]::ParseFile` errs=0（本棒曾因 edit 重写丢失 UTF-8 BOM 致 PS5.1 ANSI 假错，已补回 BOM——与 HEAD 对比 errs 0→0）。

## 4. 兼容矩阵核对（对照 w19-compat-matrix.md）

- §1 版本：1.4.21/1042100 > 1.4.19(1041900)/1.4.10(1041000)，覆盖安装单调递增 ✓；签名沿用旧 Debug/Development 证书（未动签名配置）✓。
- §2 Android：minSdk26/target34/compile35 不变 ✓；MediaStore 子目录经 RELATIVE_PATH（API 29+ 免权限）+ API 26–28 私有回退 ✓；未新增权限 ✓。
- §3 Harmony：仅 Index.ets+新 common 文件，`module.json5` 权限表未动（无存储权限，导出走 picker 用户授权；picker 失败回退私有目录）✓；未配置网关 → `E_NO_GATEWAY`（不显示 WebUI 入口的口径一致，注入按钮仅在有 nxd 桥页面出现）。
- §4 映射：`uris→urls`、`out→name`、`total/done→totalBytes/completedBytes`、`bt→bittorrent`、HLS 按 `.m3u8`、无 sha 完成任务由 WebUI 侧降级（桥不臆造 etag/lastModified/updatedAt/finishedAt——Harmony 侧仅透出 `createdAt`，缺省省略）✓。
- §6 凭据：两端白名单重建、递归敏感键扫描（Android）+ 条目级 URL 敏感排除（两端）；token 只作本机请求、不入任何导出文件 ✓。
- manifest `xdownload-legacy-export-manifest@1`：exportedAt/appVersion/platform/mode/files/warnings/complete/gatewayHost（仅 host，无 token）✓。

## 5. 回滚路径（对照 w19-rollback.md §3.1）

- 改动前基线未 commit；回退 = 逐文件反向应用 §2 diff（新文件 LegacyExport.kt / legacyexport.ets / LegacyExportTest.kt 直接删除）→ 重新 `:app:clean :app:assembleDebug`；`dist/mobile/P4-w19-1.4.21/` 整目录移 `media-dev/`。冻结件/线上/发布链零影响。
- 用户侧回滚不变：同旧签名覆盖安装 1.4.20/1.4.19（`w19-rollback.md` §3.2 口径）。

## 6. NOT_RUN / 限制（如实）

1. **真机覆盖安装+导出确认（CH-A）**：属另批窗口，本棒未申请、未触碰任何真机/adb/hdc。NOT_RUN。
2. **CH-B（Harmony 真机）**：LEAD 裁定④零申请。Harmony 导出链（picker/网关 RPC/写入）仅编译级验证；`picker.DocumentSelectMode.FOLDER_SELECT` 与 `ctx` 下网关 RPC 行为待真机窗。NOT_RUN。
3. **WebUI migrate 分组/四语言词条/so 重嵌**：不在本 inc（LEAD 裁定②留待确需重打包时先出最小 diff）；Android 桥 `exportLegacy` 暂无 WebUI 调用方（Harmony 侧方案 B 注入按钮即调用方）。NOT_RUN。
4. **Android 端到端导出写盘**：`openExportWrite`/`startLegacyExport` 为 Android API 依赖路径，主机 JVM 单测覆盖纯函数层；MediaStore 多层 RELATIVE_PATH 行为待 CH-A。NOT_RUN。
5. **构建依赖在线解析**：`lifecycle-runtime-ktx 2.6.2` 等传递依赖无离线缓存（`--offline` 实证失败，exit 1），历史构建同为在线解析；本轮改在线构建——Maven 依赖只读拉取，未夹带任何项目数据外发。
6. **Harmony picker 选目录**：本 SDK（hvigor 编译实证）`DocumentSelectMode` 无 `FOLDER_SELECT`，本 inc 导出目录回退私有 `filesDir/downloads/XDownload-export-<ts>/`（随卸载清除，结果回执如实回报 dir）；picker 方案列 NOT_RUN，与 LEAD 裁定④「Harmony 导出能力并入 2.0」口径一致。`fs.renameSync` 转正、网关 RPC 取任务链路同样仅编译级验证。NOT_RUN。
7. 导出 JSON 样本 `xdownload-legacy-export-sample-1.4.21.json`（发布 3 件套之一）由 CH-A 真机导出后归档，本棒不臆造样本入库。
8. Android 桥 `exportLegacy` 的 `files` 参数（已完成文件复制）依赖 WebUI 侧提供 source 路径；WebUI 接线（第 3 条）落地前 files/ 恒空、manifest.files=[]（已在 warnings 记 files-not-exported 的对等说明由调用方侧处理）。
