# P0 W-03/W-04 真机探测计划
日期：2026-12-20

> 说明：本计划只列待执行探测项；所有设备操作须在通道获批后执行。

| 项 | 目的 | 通道/平台 | 预计时长 | 操作要点 | 判定输出 | 收尾 |
|---|---|---|---|---|---|---|
| W-03a MediaStore Downloads fd 随机写 / IS_PENDING / 删除 | 验证 Android 下载目录的 fd 写入、待发布与删除语义 | CH-A / Android | 20–30 分钟 | 通过 MediaStore 创建 Downloads 条目并置 `IS_PENDING=1`；对 fd 做随机写与 `pwrite` 偏移检查；置 `IS_PENDING=0` 后校验文件；删除条目并核对查询结果与物理文件。 | 记录 fd 可写偏移、`IS_PENDING` 前后查询、删除后文件状态、异常码与截图。 | 停止测试 APP、`pm clear <包名>`、回桌面；保留干净 APP；释放 CH-A。 |
| W-03b SAF 目录树 fd/rename/原子提交 | 验证 SAF 目录树内 fd 写入、rename 与原子提交 | CH-A / Android | 20–30 分钟 | 选择目录树并取文件 fd；写入临时文件、`fsync`/`close`；用 `rename` 切到最终名；重启后复核目录授权与文件可见性。 | 记录 fd 读写结果、rename 前后目录树、重启后授权状态、失败时残留文件。 | 停止测试 APP、`pm clear <包名>`、回桌面；保留干净 APP；释放 CH-A。 |
| W-03c 鸿蒙 DocumentViewPicker fd/持久化授权 | 验证鸿蒙文件选择器的 fd 写入与授权持久化 | CH-B / HarmonyOS | 20–30 分钟 | 调 DocumentViewPicker 选择文件/目录；取 fd 写入并关闭；重开 APP 复核授权与文件访问；记录 `uri` 与权限结果。 | 记录 fd 可写性、重开后的授权状态、`uri` 访问结果、弹窗截图。 | 停止测试 APP、`bm clean -n <bundleName>`、回桌面；保留干净 APP；释放 CH-B。 |
| W-03d BT 多文件目录提交 | 验证 BT 多文件下载的目录提交与失败清理 | CH-A / Android | 30–40 分钟 | 创建多文件 torrent 并开始下载；观察临时目录、文件集合与完成后的目录提交；模拟中断后续传，记录失败清理行为。 | 记录目录树变化、提交/清理结果、续传后文件哈希或完整性结果。 | 停止测试 APP、`pm clear <包名>`、回桌面；保留干净 APP；释放 CH-A。 |
| W-04a Android dataSync 6h/24h/onTimeout 实测 | 验证 dataSync 连续任务配额与超时回调 | CH-A / Android | 6–24 小时（分段） | 启动 dataSync 连续任务并记录起止时间；观测 6h/24h 限制与 `onTimeout` 触发；记录任务取消/通知状态与日志。 | 记录实际存活时长、超时触发时刻、回调参数、任务与通知状态。 | 停止测试 APP、`pm clear <包名>`、回桌面；保留干净 APP；释放 CH-A。 |
| W-04b Android 绑定/解绑/开机限制/通知可达性 | 验证服务绑定、解绑、开机限制与通知可达性 | CH-A / Android | 30–45 分钟 | 启动并绑定前台服务/dataSync 任务；执行解绑、重启或开机验证；切换通知权限开关并检查通知可达性。 | 记录绑定/解绑状态、开机后限制、通知权限与通知到达结果、日志。 | 停止测试 APP、`pm clear <包名>`、回桌面；保留干净 APP；释放 CH-A。 |
| W-04c 鸿蒙连续任务时长/回调/恢复 | 验证鸿蒙连续任务配额、回调、锁屏/低电/被杀/断网与恢复 | CH-B / HarmonyOS | 60–120 分钟 | 申请 `DATA_TRANSFER` 连续任务；用 `hdc shell hilog -x` 抓取 `continuousTaskCancel/Suspend/Active`；逐项覆盖锁屏、低电、强杀、断网与恢复。 | 记录任务类型、存活时长、回调字段与时间线、通知截图、恢复与续传结果。 | 停止测试 APP、`bm clean -n <bundleName>`、回桌面；保留干净 APP；恢复设备原设置；释放 CH-B。 |

## 执行约束
- 需先 `coord_apply` 获批；同一项目同一时刻只占一条通道（CH-A/B/C/D 均适用）。
- 收尾按 XDownload AGENTS：停止 APP、清测试数据、保留干净 APP、恢复设备原设置、释放通道并回报。
- 本文件不执行任何命令；通道未获批前不进行任何设备操作。
