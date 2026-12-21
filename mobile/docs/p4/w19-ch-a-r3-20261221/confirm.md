# W19 CH-A r3 复验 confirm（2026-12-21 22:31–22:45，req-mxxdhp4w-11qmsz）

判据先写死；每次点击前断言前台包名；APK SHA256 装前核对一致（9AD55A92…E41）。

- R0 备份增量：PASS — /sdcard 应用数据目录为空（装机前已清数据），/sdcard/Download/XDownload 0 文件 pull 留证 backup/（0 files pulled 记录于此）。
- R1 install -r -d：PASS — Success；回读 versionName=1.4.21；「我的」页页头/升级/关于行均显示 v1.4.21（r1-02-mine.png），非 1.4.20-伪版本串。证据：r1-01-launch.png、r1-02-mine.png。
- R2 J4 code 映射断言：FAIL — 添加 127.0.0.1:9/never.bin 任务必失败（完成=1）；失败详情两处（列表卡片红字 r2-06-done.png、详情页 r2-07/08/09）均显示 raw parse 文案「probe failed on all 1 uri(s): parse …cannot contain colon」，无「（E_PROBE_FAILED）」v2 标签，code 断言不成立。
- R3 W2R 导出闭环：入口在场（r1-02-mine.png「迁移到新版」）→ 带任务导出 PASS：产物 /sdcard/Download/XDownload-export/20261221-223759/{tasks.json,manifest.json} 落盘；tasks.json 七键结构（schema/exportedAt/appVersion/platform/mode/settings/tasks）✓，manifest.json 含 xdownload-legacy-export-manifest@1 ✓、complete:true、无凭据/敏感键字段 ✓（样本已 pull samples/with-task-export）；注意唯一失败任务被跳过、tasks=[]（warnings 亦空，行为观察）。空任务态（删除任务后，r3-09-empty.png）导出 FAIL：两次点击「开始导出」（r3-12-empty-running.png 点后 2s 即复位，无「正在导出…」运行态；r3-10/11 同），均无新时间戳目录、tasks.json/manifest.json 无更新（mtime/exportedAt 仍 22:37:59），内部 files/ 亦无落盘——本轮修复点「0 任务仍落盘」复验不成立。导出过程中 UI 长时间停在「正在导出…」约 1 分钟（r3-02→r3-05），最后才出产物，交互响应慢（非判据内，仅记录）。
- R4 收尾：PASS — am force-stop + pm clear Success + HOME 回桌面（前台=UniHomeLauncher）；正式包保留不卸载：`pm list packages | grep xdownload` → package:cn.xdownload.mobile（r4-packages.txt）。无测试专用包需卸载。

J4-ASSERT=FAIL（失败详情显示 raw parse message，无 E_PROBE_FAILED v2 标签；E_INTERNAL 未出现，但 v2 标签格式断言不成立）

另报：R3 空任务态导出断言=FAIL（0 任务点击导出无产物落盘，修复点复验不成立；带任务导出本身 PASS）。
