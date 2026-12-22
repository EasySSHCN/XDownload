HANDSHAKE-ERR=EOF（bittorrent protocol handshake: while reading: EOF）
- 原文摘录（client.go:1047，仅对 x.pe 192.168.200.25:22345 一处）：
`time=2026-12-22T03:58:15.163Z level=DEBUG msg="error establishing outgoing connection to 192.168.200.25:22345: bittorrent protocol handshake: while reading: EOF" names="[github.com/anacrolix/torrent client.go:1047]"`
- 次要：tracker 外网 DNS（tracker.tamersunion.net no such host）与本链路无关；36.249.140.6（tracker 返回 peer）为 `all initial dials failed`（远端不可达，非 seedbox）。
- 对照上一棒（bt-diag2）：形态一致——TCP 拨通后 BT 协议握手被 seedbox 侧断开（对端在读完我方握手前关闭），EOF 归 seedbox 应答侧修复方向；与 bt-hs-fix-20261222.md 所述「diag 底层 err 透出」判据吻合。
- 窗口：CH-A req-mxy64sel-angb3g，2026-12-22 11:53 起 20min；设备 192.168.200.161:5555。
- APK：p4-bths-20261222 debug，SHA256=11CF7EB1A1B7A83F2362A04047F569E5713BF30D83378654F61033F131B526BC（装前全值核对一致），包 cn.xdownload.mobile.dev。
- 注入：SEEDBOX_READY（magnet btih=3d3e4422adfc3e2ee655b4f8fba354cff48287dd, x.pe=192.168.200.25:22345, build/seed-magnet4.txt）；debug extra xdUiOpenNewTask+xdUiPrefillUrl 预填成功（ui-prefill-sheet2.xml 含 magnet 原文）→「添加任务」→ 任务创建。
- 红线：点击前均断言前台包名（perm 弹窗=permissioncontroller、页面=cn.xdownload.mobile.dev）；未用 adb reverse --remove-all；仅 seedbox 外呼 .25。
- 收尾：seedbox 进程/22345 清零（=0）；dev 已 uninstall（Success）；pm list 仅正式包 cn.xdownload.mobile；HOME 已回。未 commit/push，未碰 website/coord 写目录（inbox 回执除外）。
- 产物：本目录 bt-diag.log 原件（47KB）；工作副本 build/bt-diag3/（perm.xml、ui-prefill-sheet*.xml、ui-sheet-scrolled.xml、step-01/02 截图）。
