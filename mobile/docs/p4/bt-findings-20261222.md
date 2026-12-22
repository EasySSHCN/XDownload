# BT r3 真机附带发现核查与修复（①retry 路由 / ②保存目录拼接）

> 日期：2026-12-22 ｜ 子代理：bt-findings ｜ 证据基线：`mobile/docs/p4/bt-e2e-r3-20261222/confirm.md`、路由清单 `mobile/docs/p4/v2-route-20261222.md` §一。红线遵守：未运行任何 go test（静态 grep/read 核查）；Kotlin JVM 单测在 `--offline` 下运行（零外发网络、不触发 go 构建）。

## ① retry 路由 v1/v2 不一致 — 根因=壳调用点映射错误（非清单漏项、非 Router 分歧）

- **根因**：`TasksViewModel.retry()`（`mobile/android/app/.../feature/tasks/TasksViewModel.kt` L94-96 原实现）把 UI「重试」映射为 `TaskAction.RESUME`（wire="resume"）→ `EngineCallRouter.needsV2` 按 V2_TASK_ACTIONS={retry,retrigger_publish} 正确判 v1。Router、路由清单、v2 生成物三者口径一致且逐条对齐（task.action v2 追加动作齐全），漏的是 UI 调用点自己降级成了 resume。
- **修复**：retry() 改发 `TaskAction.RETRY`；映射抽纯函数 `TasksViewModel.retryTaskAction()` 供单测锁定；`EngineClient.maybeStartEngineForWork` 的前台工作判定同步纳入 action=retry（与 resume 同为用户触发工作，设计 §7.4）。引擎侧 v2 retry 分支已存在（`internal/enginefacade/tasks.go:675/747`，allow/reject 口径经 s2b2 测试覆盖），Go 零改动。

## ② 保存目录显示「download.btdownload.bt」— 根因=显示层裸拼接

- **根因**：`TaskDetailScreen.kt` L359 保存目录行 `value = "${task.relPath}${task.name}"`。BT 任务在宿主/私有目标为整目录容器发布：summary relPath=容器目录（本例 "download.bt"，引擎 BT 命名口径 `internal/enginefacade/tasks.go:857`），且容器名 name 与之同名 → 裸拼接出 "download.btdownload.bt"。数据层（relPath/name）本身正确，纯显示缺陷。
- **修复**：新增纯函数 `saveDirDisplay(relPath, name)`（`feature/tasks/TasksReducer.kt`）：末段已含 name（目录容器，含尾斜杠形态）→ 只显示 relPath；否则以 "/" 拼接；空输入降级。TaskDetailScreen 改用它（同页无第二处裸拼接，grep 全仓确认）。

## 验证证据

- Kotlin JVM 单测（`mobile/android` 下 `.\gradlew.bat :app:testDebugUnitTest --offline`）：**147 tests / 0 failures / 0 errors**（基线 141 + 新增 `BtR3FindingsTest` 6 用例：retry 映射=retry、retry 路由 v2 & resume 保持 v1、BT 容器名去重、尾斜杠去重、文件任务 "/" 拼接、空输入降级）。
- 定向复跑：`BtR3FindingsTest` + `EngineCallRouterTest` BUILD SUCCESSFUL。
- go 静态核查：本棒未改任何 Go 文件（修复仅 Kotlin 3 文件 + 新测试 1 文件）；go test 冻结令下 **NOT_RUN**，改绑后统一构建时按既有 v2-route §三口径复验即可。
- 未动监听类代码（无 127.0.0.1 绑定面新增）；未 commit/push、未真机、未碰 website/coord、全程零外发网络（gradle --offline）。

## 残留

- 新 APK 不重出（等改绑清零后统一构建）；真机复验判据：详情页保存目录显示 "download.bt"（单段）；点「重试」logcat 出 `route=v2 envelope method=task.action`。
- 速度曲线占位（发现③）不在本棒范围。
