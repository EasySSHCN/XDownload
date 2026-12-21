# CH-A hostops 窗口 ABORT 分析（2026-12-20 11:49）

- 窗口：req-mxvakw67-53qsf1；结果 ABORT / exit=2（单窗一次，未重试）
- 设备：USB PQY0221128016894（NOH-AN00，Android 12 / sdk31）
- APK：XDownload-Mobile-P1-W10-hostops-fixed-debug.apk 68,617,323B，SHA256 8B7AB2572A744806C34055F96A4E5AC197A356F4B471E9D63D5ED940B5A79734（一致）
- 脚本：cha-hostops-test.ps1，SHA256 1E6011DE80BA594CEA265DD715D18C235C914976C428A3B01A65FCD5AFDD7EDA（一致）

## 中止点

preflight 预清理：脚本执行

`content query --uri content://media/external/downloads --projection _id:_display_name:relative_path:size:_data:is_pending`

设备返回 `Error while accessing provider:media` / `java.lang.IllegalArgumentException: Invalid column size`，脚本记录 `preclean_public public_cleanup_error` 并判 `preclean_public_cleanup_error`，Stage=preflight，未进入 fixture/reverse/install/harness。

## 根因（已复现）

该 ROM 的 `content query` 将投影原样交给 MediaProvider；Downloads 集合认 `_size`，不认 `size`。用 `_id:_display_name:relative_path:_data:is_pending`（去掉 size）查询 exit=0 并返回现有行；加回 `size` 即报 Invalid column size（见 post-abort-verification.txt §6/§7）。

脚本中受影响位置（查询投影均含 `size`）：第 659/661/664 行（清理/预清理）、第 649 行默认参数、第 743/750 行（Get-PublicTargetSnapshot）。建议窗口外统一改为 `_size`（解析时映射回 size）并复验预清理、三证查询与 fallback 分支。

## 判据状态

全部 NOT_EVALUATED：未安装 dev 包、未执行 harness、无 p1-chain.log、无公共 MediaStore 写入、无 PERMISSION_DIALOG、无通知/进度通知/fixture 206。

## 收尾核验

dev 包未安装、pm path 空、不在机；仅真实 cn.xdownload.mobile（1.4.17/vc1041700，lastUpdateTime 2026-12-12 05:43:59）在机且零操作；公共 /sdcard/Download/XDownload/ 不存在、MediaStore 无 p1-chain 行；reverse --list 空；18766 无监听、无 fixture 残留；dev force-stop + KEYCODE_HOME，前台华为桌面；coord_release ok/status=released。