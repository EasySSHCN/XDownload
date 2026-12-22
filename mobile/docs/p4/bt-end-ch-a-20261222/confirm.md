BT-END=FAIL
J1-ROUTER=行为级PASS：debug prefill(xdUiOpenNewTask+xdUiPrefillUrl 单引号转义) 注入 magnet(btih=a7027a2d…, x.pe=192.168.200.25:22345 原样入 sheet/ui-prefill-sheet2.xml) → 「添加任务」→ tasks.json(id=a16d80a1d48de55e) uris 原样含 x.pe，无 E_UNSUPPORTED、无 HTTP probe 错误（对照 r2）；logcat `XdCallRouter route=v2` 行不可观测（logd 压制，logcat-full.txt 1.32MB 全系统行，与 r2/final 窗一致；代码 Log.i 无条件在场 EngineCallRouter.kt:56）。
J1-DIAL=FAIL：首加 t0..t13（0~205s，netstat-t*.txt）+ retry t1..t8（netstat-retry-*.txt）共约 7 分钟采样，设备侧零 socket 到 192.168.200.25:22345（含 SYN_SENT 态）；180s 后 metadata_state=failed（"获取磁力元数据超时"），与 bt-diag 窗形态①同表现。so 标记 BT-LOOPBACK-MODE=FOUND、so SHA 6DC7A4DB0679… 已装前核对；seedbox 侧 SEEDBOX_READY（TCP/UDP 22345 LISTENING）全程零入站 peer。
J2=FAIL：无文件落盘（元数据未就绪，total=0）。
J3=未取得：任务未达 metadata-ready，UI 无 tracker 区；TrackerFace/announce 真实观测未达成（如实记）。
J4=retry v2 行为级PASS：详情页「重试」→ state=running/metadata_state=fetching 重启（device-tasks-retry.json），无重复任务行（目录/任务去重行为级）；静态复核：BT/magnet 跳过单文件同名预检（rpc.go:1437），目录发布冲突走 errConflict "destination already exists"（enginefacade/tasks.go:276）。
J5=收尾完成：dev 包 uninstall Success+pm clear+HOME；pm list 仅 cn.xdownload.mobile；adb reverse 空；22345 监听清零、seedbox/go 进程清零；logcat 停采。
产物：本目录 confirm.md、step-01~05 截图、ui-*.xml×7、netstat-*.txt×18、logcat-full.txt、logcat-router.txt、device-tasks*.json×3、magnet-used.txt、perm-dump.xml；seedbox 磁力 build/seed-magnet2.txt。
判定：J1 双断言=路由段 PASS（行为级）+拨号段 FAIL → 窗口 FAIL（loopback 修复未消除零拨号，形态与诊断窗一致，转 lead 裁定）。
