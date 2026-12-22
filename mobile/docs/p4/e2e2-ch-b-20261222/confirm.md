E2E2=FAIL（环境阻塞：手机→PC 22445-22447 入站被防火墙拦截，P1-P5 未达判据；prefill 注入链路本身已实证生效）
窗口：CH-B req-mxyro2wh-w2z0n4（2026-12-22 21:56–22:16，20min），设备 <LAN_HOST>:36393。
S0=PASS：PC 网关 runner（tmp/gwrun2，enginefacade+internal/gateway v2）GATEWAY=<LAN_HOST>:22445 + LEGACY=22447（无 /gw/pair）+ FIXTURE=22446（f.bin 2MB）；token=<TEST_TOKEN>（pc-token.txt）；seedbox SEEDBOX_READY <LAN_HOST>:22345 btih=a1eab092fa3ef47c4a9c46ad2cc9712b0f542492（seed-magnet.txt）。
R1=PASS：HAP SHA256 1f7f530f…31c1 装前核对 MATCH（576,908B）；hdc install -r 成功；开窗三步预检 dumpLayout=60,193B>1KB、前台=cn.xdownload.mobile、无遮挡（step0-launch.jpeg）。
P1=FAIL(环境)：prefill 注入生效——hilog `pair prefill want parsed: host=<LAN_HOST> port=22445 auto=1` + `pair prefill applied`；AutoSubmit 触发提交；但 8s 后 `pair net err: Operation timeout`（hilog-p1.txt），UI 侧落「无法连接网关/页面加载失败 · 网络或服务器不可达」（p1-wrong-token-401c/e/f.jpeg 三态留证）。首启通知权限弹窗按断言点击通过（ui-perm.json，FG=com.ohos.notificationdialog）。
根因定位=PC 侧：netsh 防火墙仅 22345 TCP/UDP 放行（XDownload Seedbox BT），22445/22446/22447 无入站规则；PC 本机 curl /gw/pair 用同 token 200 OK 返回 v2 engine info（pc-pair-selftest.txt）⇒ 网关服务正常，仅手机入站被拦。申请管理员规则 `XDownload GW E2E2 TCP`（22445,22446,22447）已直投 LEAD，22:16 ETA 到点未落，按纪律不符即停收口。
P2/P3/P4/P5=NOT_RUN（前置 P1 网关不可达，未重试不占窗）。
R 收尾：aa force-stop ✓；bm clean -c -d ✓；bm uninstall cn.xdownload.mobile ✓（cleanup-postcheck.txt 报 failed to get information=已卸载留证）；HOME ✓；PC gwrun2/xd-seedbox 进程清零、22345/22445/22446/22447 监听清零（pc-procs-after.txt/pc-ports-after.txt=0）。测试 debug HAP 已卸载；正式包零操作；禁触 fport 整表（未用 fport）。
建议下窗：管理员加上述一条规则后原样重跑（HAP 同 SHA、token/magnet 由当窗重生成；判据 P1-P5 口径不变）。
