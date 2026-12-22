E2E=PARTIAL
窗口：CH-B req-mxyq599a-ryq8v0，2026-12-22 21:29–21:59（30min），设备 <LAN_HOST>:36393。
S0=PASS：PC 网关 runner（tmp/gwrun，enginefacade+internal/gateway v2）GATEWAY_LISTEN=<LAN_HOST>:22445 + FIXTURE(22446/f.bin,2MB) + legacy 无 /gw/pair(22447)；token=<TEST_TOKEN>（pc-token.txt）；seedbox SEEDBOX_READY <LAN_HOST>:22345 btih=7e34d52dc0e37373b148285740c01be675a654cc（seed-magnet.txt）。
R1=PASS：HAP SHA256 f0e9b13c…74357 装前核对 MATCH（558,243B）；hdc install -r 成功；bm dump 回核 versionName=2.0.0；aa start 前台断言 cn.xdownload.mobile；开窗三步 dumpLayout=11669B>1KB；截图 step1-launch.jpeg。
P1=FAIL(未闭环)：地址框/Token 框自动化受键盘坐标漂移+焦点错位干扰（l2-l9 各 dump 留证）；错 token 提交时被首启通知权限弹窗截断（p1-wrong-token-401.jpeg 实拍=弹窗非 401 文案）；正确 token「连接测试」未达（前台两次被 com.tencent.wechat 通知/com.ohos.notificationdialog 抢占，FG_BAD 记录在案）。401 提示与 gw2.pairOk 双截图均未取得。
P2=NOT_RUN：PC task.list=3（2 HTTP completed + 1 magnet downloading，list 输出在 pc-gateway.log 同窗日志/本 confirm 上文）已就绪，但手机配对未完成，无 hilog gw2 resync count=N。
P3=NOT_RUN（前置 P1 未过）；P4=NOT_RUN（网关进程在跑未重启）；P5=NOT_RUN（legacy 22447 已监听，未入机验证）。
设备侧现象记录：①输入法下 TextInput 坐标随键盘上移（l9 实测 token y=675、连接测试 y=968-1111）；②BACK 收键盘一次后再次 BACK 即退出应用（两次走失至 DshMobile/桌面）；③顶部 y=250 点击会拉通知栏并联动微信（l6 dump=通知面+WeChat）。
收尾：aa force-stop ✓；bm clean -c -d ✓；bm uninstall cn.xdownload.mobile=成功（post-uninstall-check.txt 报 failed to get information=已卸）；HOME/BACK ✓；PC 网关/seedbox/go 进程清零=PROC_LEFT 0；22345/22445/22446/22447 监听清零。测试 debug HAP 已卸载留证；正式包零操作。tmp/gwrun 临时源码与 build/gw-e2e-* 数据目录留存待清（PC 侧，不属设备）。
结论：S0/R1 全 PASS；数据面 P1-P5 因 UI 自动化焦点/弹窗干扰未闭环，主链代码无否证；建议下窗：①先过首启通知权限弹窗再进判据；②键盘开启时以 l9 坐标系操作（token≈675、按钮≈968）；③用「连接测试」按钮替代整页提交以避开滚动。
证据清单：step0 前无；step1-launch.jpeg；ui-dump-l1/l2/l3/l4/l5/l6/l7/l9/p1w/p1w2/p1o/fg/finish-home.json；p1-wrong-token-401.jpeg（弹窗实拍）；p1-pairtest-correct.jpeg（桌面态实拍，未达）；pc-token/pc-gateway.log/pc-gateway.err.log/seedbox-keylog.txt/seed-magnet.txt/install.log/version-backcheck.txt/uninstall.log/post-uninstall-check.txt/pc-ports-after.txt。
