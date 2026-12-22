# W-19 CH-A R2 复验确认（req-mxxcq59k-bqafu9，2026-12-21 22:10–22:20）

APK① mobile/android/build/p4-w13v2-s5fix-r2/XDownload-Mobile-P4-w13v2-s5fix-r2-debug.apk SHA256 3570087E…32C4 装前核对一致。
APK② dist/mobile/P4-w19-1.4.21/XDownload-1.4.21-android-arm64-debug-r2.apk SHA256 E9685134…4C46E7 装前核对一致。

## 任务① J2R2/J4R2（dev 包 cn.xdownload.mobile.dev）
- J2R2 **PASS**：新建页输入 http://127.0.0.1:1/live/index.m3u8 → 探查失败文案「操作失败：链接探查失败，请检查链接或网络后重试（E_PROBE_FAILED）· url.probe failed at request stage: Get … connection refused」——v2「文案(CODE)·detail」映射格式，非 E_INVALID·unknown method。证据 screens/j2r2-04-probe.png、j2r2-08.png（正文截图）。
- J4R2 **PASS（含备注）**：必失败任务 127.0.0.1:9/never.bin → 详情页失败原因「操作失败：内部错误，请重试（E_INTERNAL）· probe failed on all 1 uri(s): Get … connection refused」——v2 格式非裸原文；code=E_INTERNAL 而非 E_PROBE_FAILED，probe 场景码语义偏差交 LEAD 裁定。证据 screens/j4r2-03-detail.png、j4r2-04-detail-final.png。
- 收尾① PASS：dev 包 uninstall=Success，pm list 仅剩 cn.xdownload.mobile。

## 任务② W-19 导出桥闭环（正式包 cn.xdownload.mobile，debug 签名 1.4.21/vc1042100）
- W0R **PASS**：备份先行——/sdcard/Download/XDownload pull 至 backup/Download-XDownload（空目录留证）；私有 files 经 run-as 全列（db/downloads/themes 均空，仅运行态小文件），listing 存 backup/private-files-listing.txt、private-db-listing.txt。
- W1R **PASS**：aapt 回读 package=cn.xdownload.mobile versionCode=1042100 versionName=1.4.21 → install -r -d Success → dumpsys versionName=1.4.21（firstInstall 2026-12-03 保留，lastUpdate 2026-12-21 22:18）→ am start COLD ok。证据 screens/w1r-01-launch.png、w1r-02-loaded.png。
- W2R **FAIL（唯一失败项=导出产物落盘）**：
  - 「迁移到新版」入口在场（我的页 [39,1419][1113,1587]）✓
  - 点击可达导出流程（面板：tasks.json+manifest.json 说明/敏感任务自动跳过/复制已完成文件勾选/开始导出）✓ 证据 screens/w2r-01-mine.png、w2r-02-migrate-entry.png
  - 触发导出 ✓ → 响应「导出失败：当前环境不支持迁移导出」（screens/w2r-03-export.png、w2r-04-export-failed.png）
  - 产物落盘 ✗：私有 files find 无 tasks.json/manifest.json，/sdcard/Download/XDownload 无产物；engine.log 无 migration/export RPC 记录 → 失败发生在壳/JS 层环境判定，未触达引擎。
  - manifest@1 抽验：无产物，未执行。
  - 观察项：内嵌 WebUI 自报 v1.4.20-0.20261221135343-76d63bd06122（非 1.4.21 stamp），升级/关于行同步显示；APK 外壳 1.4.21。
- W3R **PASS**：正式产品包按规范 force-stop + pm clear=Success + HOME 回桌面；**1.4.21 debug 签名包已清数据保留在机**（未卸载）；pm list 仅 cn.xdownload.mobile；收尾后前台=com.huawei.android.launcher。

证据目录：mobile/docs/p4/w19-ch-a-r2-20261221/（screens/、backup/、本文件）。全程无 adb reverse、未连 192.168.200.25、零外发网络。
