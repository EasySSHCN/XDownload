# w13-v2 S5 CH-A 真机确认报告（2026-12-21）

- 窗口：21:05 开工 → 21:14 收尾完成（coord req-mxxae6vc-f2brds，45min 批复内）
- 设备：Mate40 Pro（NOH-AN00，192.168.200.161:5555）
- APK：mobile/android/build/p4-w13v2-s4/XDownload-Mobile-P4-w13v2-s4-debug.apk（69,833,118B）
- SHA256：E017CAE784CE36581E2C9124E363EB0DA86E53260D00FBB2F147B1B796703C9E（装包前 Get-FileHash 核对一致）
- 包名：cn.xdownload.mobile.dev；判据脚本先写死后执行（run-judges.ps1）；每次点击前断言前台包名，全程无 FATAL

## J1–J5 逐条结论

| # | 结论 | 证据 |
|---|------|------|
| J1 安装+启动 | **PASS** | install Success；pm list 见 cn.xdownload.mobile.dev；主界面正常渲染（全部速度卡/三态 chip/空态/底部导航），非黑屏：j1-main.png（113,937B）；启动时通知权限弹窗改用 pm grant 免点击（j1-permdialog.png 因 PS 重定向损坏留档，改用 /sdcard screencap+pull） |
| J2 新建页探查 | **PASS** | 自动探查开关默认 ON 可见（j2-sheet.png 紫色滑块）；输入 http://192.168.200.26:1/live.m3u8 后 ~1s 出现探查结果文案「操作失败：请求参数无效（E_INVALID）· unknown method: url.probe」（j2-typed.png）——探查动作发生且错误码映射标签格式（中文说明+码+原文）符合 v2 规范。**发现：引擎未实现 url.probe 方法（探查 RPC 404 类），探查链路走 E_INVALID 映射而非引擎真实探查** |
| J3 详情页 | **PASS（带备注）** | 提交 live.ts 任务成功（j3-after-add.png：下载中 0%，已添加 1 个任务 toast）；详情页正常：已下载/平均速度/已用时长/连接数/速度曲线占位/下载链接/保存目录/创建时间（j3-detail-1/2.png）；**活跃连接明细 connectionList 区存在**（空态「暂无活跃连接」，j3-detail-2/3.png，j3-ui.xml 含「活跃连接」节点）不崩溃；**effectiveLimitBps 行未在 UI 观察到**（j3-ui.xml 无「限速/Bps」节点）——可能仅限速任务或有连接时渲染，窗口内不做试错，如实记录 |
| J4 错误文案抽验 | **FAIL（如实记录）** | 构造必然失败任务 http://127.0.0.1:9/never.bin → 任务卡「失败」（j4-submitted2.png）；详情失败原因显示**原始引擎文案**「probe failed on all 1 uri(s): Get …connect: connection refused」（j4-error-detail.png），**未见 v2 新码映射标签（非 E_PROBE_FAILED/E_CHECKSUM_MISMATCH 格式）**——任务失败详情路径的 v2 文案映射未生效。附加证据：SHA256 校验选中无摘要时「添加任务」按钮正确禁用（j4-submitted.png），表单校验生效 |
| J5 收尾 | **PASS** | am force-stop + pm clear + KEYCODE_HOME → 前台回桌面（launcher）；**adb uninstall cn.xdownload.mobile.dev = Success**；卸载后 pm list packages 仅剩正式包 cn.xdownload.mobile（零操作，保留）；adb devices 在线留证 |

## 现象与转项目侧

1. R-S5-1（新增）：引擎侧缺 `url.probe` RPC 方法，自动探查在新机/新任务上必然报 unknown method → 探查功能当前不可用（UI 映射层工作正常）。
2. R-S5-2：任务失败详情的失败原因未套 v2 错误码文案映射（应为 E_PROBE_FAILED 标签+中文说明，现直出引擎原文）。
3. 备注：详情页 effectiveLimitBps 行未观察到，待 S4 文档核对渲染条件后补验。

## 产物清单（本目录）

run-judges.ps1 / run.log / j1-main.png / j2-sheet.png / j2-typed.png / j2-bottom.png / j3-after-add.png / j3-detail-1..3.png / j3-ui.xml / j4-fab.png / j4-typed.png / j4-submitted.png / j4-submitted2.png / j4-error-detail.png / j4-ui.xml / j1-permdialog.png（损坏留档）
