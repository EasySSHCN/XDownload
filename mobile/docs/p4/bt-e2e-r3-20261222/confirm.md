J1-ROUTER=PASS（08:53:32.673 I/XdCallRouter(24996): route=v2 envelope method=task.add）

- APK：XDownload-Mobile-p4-btprobe-20261222-debug.apk，SHA256 47FBB28C…D3014128 与判据一致，`adb install -r` Success。
- 注入方式：UI 输入不可靠 → debug extra `--ez xdUiOpenNewTask true --es xdUiPrefillUrl "magnet:?xt=urn:btih:c12fe1c06bba254a9dc9f519b63551f987af5e94&dn=webtorrent-test.jpg&tr=…"`（MainActivity.maybeHandleUiDebugNav），prefill 成功（step-1-prefill.png），点「添加任务」后任务落地。
- J1 判据双证达成：logcat `route=v2 envelope method=task.add`（上方摘录）+ tasks.json `state=running, metadata_state=fetching`（BT 子系统真实拉元信息，非 probe failed/unsupported scheme）；任务卡「下载中」、连接数 32（BT 建连面，step-3/4/5 截图）。
- 下载完成未达成：该测试磁力公网无源，180s 元信息超时 → `metadata_state=failed`，UI 失败原因「获取磁力元数据超时：180 秒内未连接到任何节点/做种」（step-9-after180s.png）；点「重试」后回到 running（task.action 路由 logcat `route=v1 two-arg method=task.action` 08:57:16.347 —— retry 未走 v2 集合，与 EngineCallRouter.V2_TASK_ACTIONS 含 retry 的预期不符，见附带发现）。
- J2=PARTIAL：元信息未获取成功（磁力无源），零数据落盘；staging 面 = files/downloads/{,.torrent.db,wal,shm} 与 files/engine/bt/ 同结构，无异常增长、无残留脏文件（db 快照已拉回 db/）。
- J3=PARTIAL：任务详情页无 tracker 区（UI 无 TrackerFace 展示面）；task.get include=trackers 无法从壳外 RPC 触发（引擎为 C ABI 内嵌无 TCP 面，且禁 adb reverse --remove-all），tr= 去重仅单测覆盖。step-5/6/7 截图为详情页全部区块。
- J4=NOT_RUN：任务无 E_STORAGE_COMMIT 目录发布失败态，无 publishRetryable 面，UI「重试」为 task.action retry（非 retrigger_publish）。
- 附带发现：① retry 动作按契约应走 v2（V2_TASK_ACTIONS={retry,retrigger_publish}），实测 route=v1 two-arg —— 待核对 UI 调用路径或路由判定；② 保存目录字段展示「download.btdownload.bt」疑似拼接重复；③ 速度曲线仍为占位（接入引擎后 1Hz 采样）。
- 证据：step-1~9 截图、ui1.xml、logcat-tracker.txt（XdCallRouter 全量）、logcat-full.txt、db/.torrent.db{,-wal,-shm}。
- 收尾：cn.xdownload.mobile.dev 已 `adb uninstall`（测试专用包，含数据一并清除）；HOME 回桌面；`pm list packages | grep xdownload` 仅剩 cn.xdownload.mobile 正式包，未动。
