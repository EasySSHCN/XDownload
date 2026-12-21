# 鸿蒙连续任务（W-04）代码缺口与实测清单
日期：2026-12-20
状态：UNVERIFIED（待真机实测）

## ① 现网代码缺口
- 方案要求：主方案 v1.1 §8.3 要求鸿蒙下载使用连续任务/数据传输类后台任务，并显示常驻通知；权限为 `KEEP_BACKGROUND_RUNNING`。
- 权限声明缺口：依据 P0 证据 D 节（`XDownload/docs/手机端重构-P0证据-签名与数据基线-20261219.md` D 节），当前 `harmony/entry/src/main/module.json5` 无 `KEEP_BACKGROUND_RUNNING`。
- 任务调用缺口：当前代码中无 `backgroundTaskManager` 调用；P0 证据 D 节记录 `dlnotify.ets`、`Index.ets`、`SpeedCardAbility.ets` 的通知/卡片依赖页面前台轮询驱动。
- 退后台行为：P0 证据 D 节记录退后台即停轮询并撤下常驻通知，与 §8.3 的连续下载/常驻通知目标存在差距。
- 上述为代码与证据基线事实；连续任务类型、配额、回调与实际存活表现尚待真机取证。

## ② SDK 核对结果
- 已定位本机 SDK 文件：`C:\Program Files\Huawei\DevEco Studio\sdk\default\openharmony\ets\api\@ohos.resourceschedule.backgroundTaskManager.d.ts`。
- `startBackgroundRunning` 重载：行 784（callback）、行 819（Promise）、行 856（`bgModes: string[]` + `WantAgent`）、行 893（`ContinuousTaskRequest`）。
- `stopBackgroundRunning`：行 1054（callback）、行 1081（Promise）、行 1111（按 `continuousTaskId`）。
- 任务事件回调：行 1168 `on('continuousTaskCancel')`、行 1204 `on('continuousTaskSuspend')`、行 1234 `on('continuousTaskActive')`；对应 `off` 在行 1184、1219、1249。
- 枚举：`BackgroundMode` 行 1257，`DATA_TRANSFER = 1` 行 1274；SDK 注释包含 DATA_TRANSFER 取消/低速率/未更新进度等策略（行 1265、1662、1801）。
- 说明：以上仅核对本地 SDK 声明与注释，具体配额、权限弹窗和运行时行为以目标 API 官方接口与真机实测为准。

## ③ 待真机实测清单（W-04）
1. 连续任务类型：`DATA_TRANSFER` 与下载场景匹配度；`BackgroundMode` 与字符串数组模式的实际可用性。
2. 配额：单次/每日/连续运行上限、低电与省电模式限制；记录取消/挂起/恢复原因码。
3. 回调：`continuousTaskCancel`、`continuousTaskSuspend`、`continuousTaskActive` 的触发条件、字段、线程与回调时序。
4. 权限弹窗：首次申请后台任务/通知权限的弹窗文案、未授权后的表现、重新授权路径；补 `KEEP_BACKGROUND_RUNNING` 声明后复测。
5. 锁屏：锁屏期间任务是否保持、常驻通知是否可见/可点、解锁后状态是否恢复。
6. 低电：低电模式、省电模式、电量阈值下的限流/取消/恢复表现。
7. 后台可运行时长：切后台后按分钟记录任务存活、下载速率、通知状态和终止原因。
8. 被杀恢复：`aa force-stop` 与系统回收后的恢复路径、任务 ID/通知/续传状态。
9. 断网与切网：断网/切网时任务保持或取消、重连后续传、通知更新。
10. 通知要求：常驻通知标题/内容/按钮/进度更新频率、通知权限关闭时的表现、`WantAgent` 跳转。
11. 组件对比：退后台后 `dlnotify.ets`、`Index.ets`、`SpeedCardAbility.ets` 的通知/卡片是否仍更新。
12. 资源与速率：连续任务期间 CPU/耗电/温升/下载速率，以及低速率取消阈值的实际表现。

## ④ hdc 探测步骤（先获批 CH-B 通道后执行）
1. 前置：`coord_apply` 申请 CH-B，获批后 `hdc list targets` 核对当前端口；`uitest dumpLayout` 输出 >1KB 确认已解锁，锁屏时先请人工解锁并移开遮挡。
2. 常亮记录：先执行 `hdc shell "power-shell setmode"` 记录原值，再按项目规范设置常亮；收尾恢复原值。
3. 复现：安装并 `aa start` 启动下载，记录开始时间；切后台、锁屏、低电、断网分别复现。
4. 日志：`hdc shell hilog -x | Select-String -Pattern 'ContinuousTask|backgroundTaskManager|DATA_TRANSFER|continuousTaskCancel|continuousTaskSuspend|continuousTaskActive|KEEP_BACKGROUND_RUNNING'`，保留原始日志与时间戳。
5. 状态：`hdc shell bm dump -n <bundleName>` 查包与权限；`hdc shell aa dump` 查任务栈；截图记录通知与页面。
6. 强杀：`hdc shell aa force-stop <bundleName>`，观察通知、任务回调、重启后的恢复与续传；只操作本测试包。
7. 收尾：`hdc shell aa force-stop <bundleName>`，回桌面；`hdc shell bm clean -n <bundleName>` 清测试数据；保留干净 APP，恢复常亮原值并释放通道。

## ⑤ 结论与未决项
- 结论：当前代码缺口已确认；连续任务的类型、配额、回调、权限弹窗、锁屏/低电/后台时长、被杀恢复、断网与通知表现均为 `UNVERIFIED`，待真机实测。
- 未决项：`KEEP_BACKGROUND_RUNNING` 声明补齐方案、`DATA_TRANSFER` 模式选型、常驻通知与 `WantAgent` 设计、任务取消/挂起后的恢复策略、低速率/长时间未更新进度的保活策略。
- 本文件只记录事实与测试清单；执行前按 XDownload AGENTS 完成通道审批与收尾。
