BT-END=FAIL
J1-ROUTER=行为级PASS：debug prefill（xdUiOpenNewTask+xdUiPrefillUrl）注入当窗 magnet（btih=c8488276…，x.pe=192.168.200.25:22345 原样，ui-prefill.xml）→「添加任务」→ 任务落地 downloading（ui-after-add.xml），tasks.json uris 原样含 x.pe（device-tasks-1.json），无 E_UNSUPPORTED、无 HTTP probe 错误。
J1-DIAL=FAIL：任务创建后 t1..t12（约 205s，12:44:14–12:47:02）netstat -tan 采样零 socket 到 22345（含 SYN_SENT，netstat 输出零命中）；seedbox 侧 debug-handshake 零入站握手；180s 后任务 error「获取磁力元数据超时：180 秒内未连接到任何节点/做种（E_INTERNAL）」（ui-detail.xml/step3-detail-fail.png）——拨号段再次零外拨，修复（SEEDBOX_READY）已生效但引擎→seedbox 出站拨号仍未发生。
J2=FAIL：无文件落盘（元数据未就绪 total=0，sha 无从核对）；发布链未达。
J3=未取得：任务未达 metadata-ready，UI 无 tracker 区（ui-state4.xml）；TrackerFace/announce 真实观测未达成（如实）。
J4=PASS：重试行为级 PASS（详情页「重试」→ state=running「下载中」、按钮变「暂停」，ui-after-retry.xml/step4-after-retry.png）；任务行数 rows=1 无重复（device-tasks-retry.json）；静态复核：BT/磁力跳过单文件同名预检（internal/rpc/rpc.go:1437）、目录发布冲突 errConflict（internal/enginefacade/tasks.go:276）、用例在位（internal/rpc/rpc_test.go:199）。
S0=SEEDBOX_READY 必达 ✓：build\xd-seedbox.exe -payload btfin-payload.bin（5,242,880B，SHA256 B26D7E22…430A1）-host 192.168.200.25 -port 22345 -debug-handshake，SEEDBOX_LISTEN=192.168.200.25:22345、SEEDBOX_MAGNET=当窗新产出（seed-magnet5.txt）；注意 go run 因缺 gcc cgo 失败，CGO_ENABLED=0 go build 成功。
APK=954FE2A8827A2A348C715C805EDF29D7E63BAAA72AFF25E2357EC8A2F499AC1E（80,341,323B）装前全值核对一致，install -r -t Success。
J5=收尾完成：dev 包 uninstall Success、HOME 回桌面；pm list 仅 cn.xdownload.mobile；reverse 表空（宿主侧复核）；22345 清零、seedbox/go 进程清零。
判定：J1 双断言=路由段 PASS + 拨号段 FAIL → 窗口 FAIL；分型=既非 unloaded 错配亦非 EOF（零入站、零拨号 socket），与 bt-diag3 EOF 形态不同，引擎出站拨号路径仍断，转 lead 裁定。
产物：本目录 confirm.md、step1~4 截图×4、ui-*.xml×5、device-tasks*.json×2、magnet-used.txt、seed-magnet5.txt、seedbox-keylog.txt、logcat-full.txt（采集已停）。
