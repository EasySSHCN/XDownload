# 复审前 CH-A 短窗执行单（E-04 Android UI 点击 + H-03 旧明文迁移/重新 add）

- 状态：待 LEAD 批准 CH-A 15–20 min 短窗；**本任务只准备，未开设备、未执行任何 adb 设备命令**。
- 通道：CH-A（Mate 40 Pro，adb `192.168.200.161:5555`）；经 `coord_apply` → LEAD `coord_approve`；同一项目同一时刻仅占一条通道。
- 目的：补齐复审前设备证据——**A. E-04 Android UI 直接点击**（设置 defaultTargetRef 切换、冲突 ask 弹窗）；**B. H-03 旧明文迁移设备侧 + 重新 add**（tasks.json 明文清除 + resume 返回 E_STATE + 复核行保留 + P1ChainHarness 重新 add 成功）。
- 修复说明见 `mobile/docs/p1/pre-review-fix.md`（H-03 resume 探针取码假阴性、A 段被跳过、补重新 add）；脚本调用拼写修复与 AST 静态接线自检见 `mobile/docs/p1/pre-review-typo-fix.md`；两处宿主侧缺陷（A 段 UI 选中态依赖 checkable、reAdd URL 未引用被 sh 在 `&` 截断）修复见 `mobile/docs/p1/pre-review-fix2.md`；A2 重命名任务完成判据格式修复（探针 name/rel_path URL 解码、契约状态 `completed`、4096/error 校验）见 `mobile/docs/p1/pre-review-fix3.md`。

## 候选产物与脚本

| 项 | 值 |
|---|---|
| 候选 APK | `mobile/android/build/apk/XDownload-Mobile-P2-e04ui-legacy-fix-debug.apk`（**69,013,246 bytes**，SHA-256 `FFAE2F8DD50B8A66CB539F30B79BC819407F57344F74868D65C08484B3EB58AA`） |
| 新清单 | `mobile/android/build/e04ui-fix/SHA256SUMS.txt`（sha256 `672CB5D96DA99928505A178E91D3F8D602F2E2DD7C4ED3D0C0486C19882D472C`；只登记本轮候选，主清单零改动） |
| 脚本 | `mobile/android/scripts/cha-pre-review-test.ps1`（169,534 bytes / 2,667 行，SHA-256 `07B9DDE7BC5EEFCB5480E8D5CBE2A264E6FDD887046238918C8AB768B48FA222`；UTF-8 BOM `EF BB BF`；PS 5.1 Parser 0 错） |
| 脚本自检 | `SELFTEST result=PASS pass=49 fail=0 total=49`（新增 47–49：重命名任务 URL 编码 name/rel_path 解码后 completed 通过、非 completed 状态判否、4096/total/error/name 校验；原 16 改为 completed 契约态）；`-WhatIf` exit 0；`-HostPreflightOnly` exit 0（含 p1-chain HEAD 200/size=6291456、fixture.log 在运行中可共享读取）；AST 接线自检 690 条具名命令 / 82 个脚本内函数 / 0 未定义 |
| Android 单测 | 46 tests / 0 failures / 0 errors / 0 skipped（未新增 JVM 单测） |
| 冻结件 | 既有 `build/apk/*.apk`、`build/SHA256SUMS.txt`、`cha-chain/w1/w2/w3-test.ps1`、既有探针 APK 全部未变（复核见 `pre-review-fix.md`） |

## 推荐命令（窗口内以实际 `-OutDir` 为准）

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File `
  mobile/android/scripts/cha-pre-review-test.ps1 `
  -Serial 192.168.200.161:5555 -Port 18771 `
  -Apk mobile/android/build/apk/XDownload-Mobile-P2-e04ui-legacy-fix-debug.apk `
  -ExpectedSha256 FFAE2F8DD50B8A66CB539F30B79BC819407F57344F74868D65C08484B3EB58AA
```

- 主机预检：APK SHA/包名/可启动 Activity（aapt）、fixture-server/node/adb 存在性、脚本 SHA；不执行设备动作。
- 全程仅访问 `127.0.0.1:18771` fixture（`adb reverse tcp:18771` 仅本端口；收尾只 `reverse --remove tcp:18771`，不做整表清理）。

## 步骤与预计时长（合计 15–20 min；顺序 A → B → 重新 add）

1. **预检/安装（2–3 min）**：设备在线 → 启动 fixture（`127.0.0.1`）→ `reverse` 本端口 → `install -r` dev APK → force-stop → `pm clear` → `pm grant POST_NOTIFICATIONS`（回读 granted=true）。
2. **A. E-04 Android UI（6–8 min，独立 try 分段）**：
   - A1 设置页 defaultTargetRef：启动 → 探针 `tag=before`（基线 private，作为初始态硬判据）→ dump 定位并点击底部「我的」→ 点击「下载」→ 进入「默认保存位置」→ dump 仅要求两个选项文本节点存在且文本 bounds 中心可点（华为 Compose 的 `checkable/checked` 可能为 false，仅作辅助记录）→ 点击「公共下载目录（Download/XDownload）」文本中心 → 轮询 `xdE04UiProbe`（settings.get）回读 `default_target_ref=mediastore:downloads`（硬判据）→ 点击「应用私有」文本中心 → 回读 `private`（硬判据）；探针未变即 FAIL。
   - A2 冲突 ask 三选一：`run-as` 写 1 字节 `files/downloads/e04ui-conflict.bin`（内容 `x`）→ 调试导航入口 `xdUiOpenNewTask` + `xdUiPrefillUrl` 打开真实 NewTaskSheet（预填 `http://127.0.0.1:18771/files/e04ui-conflict.bin?size=4096&seed=12`）→ 点击「询问」chip → 点击「添加任务」→ dump 等待弹窗「目标文件已存在」/「请选择处理方式：重命名、覆盖或跳过。」→ 点击弹窗「重命名」→ 轮询探针任务列表到 `e04ui-conflict (1).bin`、`state=completed`（name/rel_path URL 解码后相等、`completed==total==4096`、`error=-`）→ `run-as` 校验原占位文件仍为 1 字节 `x`、新文件 4096 字节 → 再次打开 sheet + 询问 + 添加 → 弹窗点「取消」→ 断言弹窗消失、sheet 仍在、任务数不变、无 `(2)` 文件、两文件未变。
   - A 段失败只记 `e04ui.status=FAIL`，**不跳过 B 段**。
3. **B. H-03 旧明文迁移 + 重新 add（6–8 min，独立 try 分段）**：
   - force-stop + `pm clear` + 重新授权通知 → `run-as` 写 `files/engine/db/tasks.json` + `tasks.json.bak1`（id `e04a1e6ac0000001`、state `paused`、headers `X-Legacy-Placeholder` / proxy 含口令占位、无 `headers_ref/proxy_ref`）→ 记录原文件 → 普通启动 → 轮询 `run-as cat tasks.json` 到明文清除且任务行仍在（paused、无 headers/proxy 键）→ 检查 `tasks.json.bak1..3`（清除或清白）→ `am start --es xdLegacyResume e04a1e6ac0000001` → 轮询 `files/legacy-probe.log`：解析 `result.results[0]`（item `ok=false` + `error.code` 才取码；item `ok=true` 才为 `code=OK`；顶层 `ok=true` 不等于成功），要求 `code=E_STATE` 且 detail/raw 含 `older engine version` → 再读 tasks.json 仍清白且行在 → force-stop → `run-as` 删除 `files/p1-chain.log` → `am start -W -n cn.xdownload.mobile.dev/cn.xdownload.mobile.MainActivity --es xdP1Url 'http://127.0.0.1:18771/files/p1-chain.bin?size=6291456&seed=7&throttleBps=524288'`（默认 private；冷启避开 harness once 守卫；URL 经 POSIX 单引号转义，设备 sh 不会在 `&` 处截断）→ 轮询 `files/p1-chain.log` 直到新文件出现且末行 `PASS ... completed 6291456`（≤100s；每行 8 列、completed 单调、`paused-frozen` 冻结 ≥2s、`resumed`、`completed`）→ 记录 `reAddPass=true` 与关键行；失败记 `readd_*` 并留 logcat/dump。
   - B 段失败只记 `legacy.status=FAIL`；两段各自记录结果，最终 verdict 任一失败=FAIL；清理始终执行。
4. **收尾（1–2 min）**：停 fixture → `reverse --remove tcp:18771`（回读列表）→ force-stop dev → `KEYCODE_HOME` → `pm clear dev` → `adb uninstall cn.xdownload.mobile.dev` → `pm list packages` 核对仅真实包 `cn.xdownload.mobile`。

## 判据（全部 PASS 才 PASS，exit 0）

| 组 | 字段 | 判据 |
|---|---|---|
| A1 | `settingsTargetUiPublic` | 点击前前台包名 = dev；点击文本节点 bounds 中心；点击后轮询 `xdE04UiProbe` 读 settings.get 得 `default_target_ref=mediastore:downloads`（硬判据）；dump 的 checked 仅辅助（unknown 不判 FAIL）；探针未变即 FAIL |
| A1 | `settingsTargetUiPrivate` | 点击「应用私有」文本节点 bounds 中心；探针回读 `default_target_ref=private`（硬判据）；dump checked 仅辅助；初始态以基线探针 `private` 为准 |
| A2 | `askDialogShown` | dump 含标题「目标文件已存在」+ 消息「请选择处理方式：重命名、覆盖或跳过。」+ 重命名/覆盖/跳过/取消按钮（排除 sheet 内同名控件） |
| A2 | `askRenameTaskDone` | 点击弹窗「重命名」后探针任务列表出现任务：name 与 rel_path 经 URL 解码后均=`e04ui-conflict (1).bin`、state=`completed`（契约 `TaskState.COMPLETED` 的 wire 值；仅此状态通过）、`completed==total==4096`、`error=-` |
| A2 | `askRenameFileBehavior` | 原 `files/downloads/e04ui-conflict.bin` 仍为 1 字节内容 `x`；新 `files/downloads/e04ui-conflict (1).bin` 为 4096 字节 |
| A2 | `askCancelNoSubmit` | 第二次弹窗点「取消」后：弹窗标题消失、sheet 仍在、任务数与点取消前一致、无 `e04ui-conflict (2).bin`、两文件未变 |
| B | `legacyScrub` | 启动后 `tasks.json` 可解析、旧行仍在 paused、无 `headers`/`proxy` 键、无 legacy 占位明文（头名/头值/代理口令）；resume 后复核仍清白且行在 |
| B | `legacyRowPreserved` | 旧任务行 `id=e04a1e6ac0000001` 仍在且 state=`paused` |
| B | `legacyBackupClean` | `tasks.json.bak1..3` 若存在则不含 legacy 明文（实现会清除轮换备份；留 4s 重试窗口） |
| B | `legacyResumeEState` | `files/legacy-probe.log` 中 `op=resume task=e04a1e6ac0000001 result=raw code=E_STATE`，`env_ok` 保留，detail 解码后含 `older engine version` 或 raw 含 `"code":"E_STATE"` + `%20older%20engine%20version`/`older engine version`；顶层 `ok=true` 不作成功 |
| B | `reAddPass` | `files/p1-chain.log` 新文件存在，8 列且 completed 单调，含 `add/downloading/paused-frozen(stableMs>=2000)/resumed/completed`，末行 `PASS ... completed 6291456` 且 `all_checks_ok`；run.log 记 `READD_RESULT reAddPass=true`；另记 `READD_FIXTURE_REQ throttled_206=true`（fixture.log 出现带 `seed=7&throttleBps=524288` 的 206 限速请求，辅助证据，B 判据保持原样） |
| 收尾 | `cleanupIssues` | 仅本端口 reverse 已删、dev 包已卸载、`pm list packages` 中 xdownload 相关仅 `cn.xdownload.mobile` |

- 说明：H-03 的旧明文检查范围 = `files/engine/db/tasks.json` 与 `tasks.json.bak1..3`；占位值为测试夹具（非真实密钥）；`legacy-probe.log` 只记录错误响应与占位任务 id。
- 说明：A2 的「询问」chip 在 sheet 内真实点击（按文本节点 bounds 中心，不以 `checkable/checked` 作前置门槛或选中判据；选中结果由真实「添加任务」后弹出冲突对话框验证）；sheet 以 dump 同时含「添加任务」与预填 URL 文件名判定打开；「重命名」「覆盖」「跳过」「取消」均按弹窗 dump 文本节点 bounds 与弹窗出现前记录的 sheet 控件 bounds 差集定位，不硬编码坐标、不依赖 checkable 属性。
- 说明：分段执行 = A 独立 try → B 独立 try；`result.json.e04ui.status` / `result.json.legacy.status` 各自记录；最终任一失败=FAIL。

## 红线与失败留证

- **每次 `input tap/swipe` 前断言前台包名**（`dumpsys window` 最后 `mCurrentFocus`）：必须为 `cn.xdownload.mobile.dev`；若为 `com.android.permissioncontroller` 走既有权限弹窗点击逻辑（仅精确文本「允许」）；其余包名立即中止且不点击。
- 真实包 `cn.xdownload.mobile` 零操作（仅 `pm list packages` 只读核对）；HTTP 仅本机 fixture + 本端口 reverse；不执行 `svc wifi disable`；收尾卸载 `cn.xdownload.mobile.dev`。
- 失败时自动留存：`dump-fail-*.xml`、`screenshot-*.png`、`logcat-*.txt`、`e04ui-probe.log`/`legacy-probe.log`/`tasks-*.json`/`p1-chain-readd.log` 副本、`run.log`、`result.json`（`result=FAIL/ABORT`、`reason`、`e04ui`/`legacy` 字段与 `cleanupIssues`）；`finally` 仍执行收尾。
- 设备离线短路：`DEVICE_OFFLINE`，跳过设备侧清理；不做静默降级。

## 窗口回执要求

- 回执注明：APK SHA、脚本 SHA、`result.json` 路径、`e04ui`/`legacy` 各判据状态（含 `reAddPass`）、`READD_RESULT reAddPass=true` 行、cleanup 是否为空、`cn.xdownload.mobile.dev` 已卸载、真实包零操作确认、CH-A 已释放。
