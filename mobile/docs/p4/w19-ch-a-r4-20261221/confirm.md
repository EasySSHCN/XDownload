# CH-A r4 复验窗 confirm（2026-12-21 23:01–23:09）

- 载体①= s5fix-r3（mobile 2.0 壳 dev 包 cn.xdownload.mobile.dev，SHA256 51D93BAEFC2B…1201 装前核对一致）；载体②= 1.4.21-r4（正式包名 debug 签名，DE835B7B6759…C20A 核对一致，aapt=cn.xdownload.mobile/1042100/1.4.21）。
- J4-ASSERT=FAIL
  - 步骤：install dev → am start → 通知权限允许 → FAB 新建 → URL http://127.0.0.1:9/never.bin → 添加 → 任务失败 → 进详情。
  - 实测：详情失败原因=「操作失败：内部错误，请重试（E_INTERNAL） · probe failed on all 1 uri(s): … connection refused」，code=E_INTERNAL，非 E_PROBE_FAILED；标签「文案（CODE）」v2 格式在场。
  - 证据：j4-detail-fail.png / j4-detail-uix.xml。
  - 判据判读：E_INTERNAL→E_PROBE_FAILED 映射未生效 → S5 收口条件不成立（按批注：不 PASS 则 S5 收口撤销并回报）。
- E1 空任务导出=PASS：迁移页入口在场，开始导出后明确提示「导出完成：Download/XDownload-export/20261221-230626 · 0 · 0」，产物落盘 tasks.json（tasks=[]，schema=xdownload-legacy-export@1，appVersion=1.4.21）+ manifest.json（schema=…manifest@1，complete=true）。证据 e1-tasks.json / e1-manifest.json / e1-export-done.png。
- E2 带任务导出=PASS：添加不可达任务 never2.bin → 导出「…20261221-230807 · 1 · 0」，tasks.json 含 1 条任务（status=error 如实导出，非敏感未跳过），manifest complete=true。证据 e2-tasks.json / e2-manifest.json / e2-export-done.png。
- E3 「正在导出」时长：E1 点击≈23:06:25 → 完成提示 ≤3s（产物目录时间戳 23:06:26）；E2 点击≈23:08:06 → 产物 23:08:07，≈1–2s。无卡顿。
- 收尾①：cn.xdownload.mobile.dev 已 uninstall Success，HOME 回桌面（final-focus 记录）。
- 收尾②：正式包 force-stop + pm clear Success，HOME 回桌面；pm list 仅 cn.xdownload.mobile 保留在机（final-pm-packages.txt）。
- 备注：/sdcard/Download/XDownload-export/20261221-223759 为 r3 窗残留，本窗未动。
- 通道 req-mxxek6oc-m7h5n9 已 coord_release。
