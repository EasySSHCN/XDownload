# w13-v2 S5 缺陷修复（R-S5-1 / R-S5-2，2026-12-21）

## 根因

1. **R-S5-1**：`url.probe` 引擎实现**一直存在**（`internal/enginefacade/w13_v2.go:449 handleUrlProbe`，v2 信封分发 `callV2Method` 亦有分支）——S2 文档未说谎。缺口在分发通道：Android 壳经 `EngineService.kt:113 nativeCall(handle, m, p)` **两参旧路径** → `internal/engineffi/engineffi.go:229` → `Engine.Call`（`facade.go:487-520`），该 v1 分发 switch 没有 v2-only 方法 → `unknown method: url.probe`（真机 j2-typed.png 与 `facade.go:519` 文案逐字吻合）。v2 信封路径（空 method + 完整信封）Android 从未使用。
2. **R-S5-2**：详情页失败原因直出 `task.error?.detail`（`TaskDetailScreen.kt` 原文），`TaskErrorText.kt` 的 `formatActionError`（label+code 标签格式）只接了动作错误（ActionFailed/newtask/probe），未接任务失败摘要路径。

## 修复

1. `internal/enginefacade/facade.go`：`Engine.Call` 分发 switch 追加 `case "url.probe": return e.handleUrlProbe(params)`。结果与 v2 信封路径同形；**不翻转 v2Mode**（v1 事件形状保持零差异）。task.update/selectFiles/reorder 不在本缺陷范围，未动。
2. `mobile/android/.../feature/detail/TaskDetailScreen.kt`：失败原因块改走 `formatActionError(ctx, task.error)` → 「<文案>（<code>）」v2 标签 + 原文 detail 附加诊断；`task.error == null` 时保持原行为（无 detail 则不出块），不丢引擎原文。
3. 新增单测 `internal/enginefacade/w13_v2_test.go TestUrlProbeLegacyCallPath`：两参旧路径 `e.Call("url.probe", …)` 返回 HLS 建议 + 断言 v2Mode 未被翻转。

## 验证证据（命令原文 + exit code）

| 命令 | exit | 结果 |
|---|---|---|
| `$env:CGO_ENABLED="0"; go vet ./internal/enginefacade/...` | 0 | 无输出 |
| `go test ./internal/enginefacade/... ./internal/engineffi/... -count=1`（CGO_ENABLED=0） | 0 | ok 20.094s / ok 1.511s（含新增 TestUrlProbeLegacyCallPath） |
| `node mobile/tools/ci/w13-v2-regression.mjs --out-dir mobile/android/build/p4-w13v2-s5fix/regression` | 0 | `W13-V2-REGRESSION PASS checks=5 failures=0`（mock 14/14+15/15、real 17/17+18/18，归档该目录） |
| `node mobile/tools/contract-check.mjs --both` | 0 | `V2-CHECK PASS checks=79 examples=12` + `CONTRACT-CHECK PASS checks=39 examples=9` + `CONTRACT-CHECK v2=PASS`（v1 基线逐字节一致，20 冻结文件 SHA 复验通过） |

## NOT_RUN / 排队

- **Android gradle 构建**：NOT_RUN（截至本文写作时 w19-impl 的 gradlew PID 15472 在本仓库 android-shell 构建中 + 3 Gradle daemon + 2 KotlinCompileDaemon）。按纪律排队重试至无 XDownload gradle 进程后再构建；新 APK 另存 `mobile/android/build/p4-w13v2-s5fix/`，不覆盖冻结件 p4-w13v2-s4。结论以本文件追加的构建记录为准。
- **真机复验**：NOT_RUN（本窗未申请，复验归 LEAD 裁定另窗）。

## 构建记录（gradle 排队后追加）

- 排队：21:17 检测到 w19-impl gradlew PID 15472 + 3 Gradle daemon + 2 KotlinCompileDaemon；30s 轮询，**21:21:03 清零**后构建（等待约 4 分钟，未抢并发）。
- `gradlew.bat :app:assembleDebug :app:testDebugUnitTest --console=plain --no-daemon`（mobile/android，日志 `build/p4-w13v2-s5fix/gradle.log`）→ exit 0，`BUILD SUCCESSFUL in 1m 6s`（46 tasks，7 executed）。
- 新 APK（另存，未覆盖冻结件 p4-w13v2-s4）：`mobile/android/build/p4-w13v2-s5fix/XDownload-Mobile-P4-w13v2-s5fix-debug.apk`，SHA256 `8881C68D91C67B39F0737AAB1EFF93E4AA15B488BFDA10929F26578A47AB08BE`，69,833,118B。
- `mobile/android/scripts/check-version.ps1 -Apk <上路径>` → exit 0，`APK-VERSION result=OK package=cn.xdownload.mobile.dev versionName=2.0.0-dev versionCode=2000000`。
- 真机复验：NOT_RUN（本窗未申请，归 LEAD 裁定另窗）。
- 禁 commit/push：未执行任何 git commit/push。
