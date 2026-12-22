DIAG-FORM2=④其他（①listen 已建立 ②x.pe 已到达且 TCP 拨通 ③dial 未被拒——BT 协议握手两态均失败；归修复棒）
- 窗口：CH-A req-mxy4h5dg-aq6sgg，2026-12-22 11:07-11:25；设备 192.168.200.161:5555；APK p4-btloop2 SHA256=58E3A1A5AC92950E…（装前全值核对一致）；seedbox SEEDBOX_READY（192.168.200.25:22345，btdemo，btih=390bfa96…dbfc9）。
- 形态a ListenAddrs：`manager-init listen=[0.0.0.0:38993 [::]:38993 0.0.0.0:38993 [::]:38993] nodht=false`（两次重启 38993/39293，均 LAN 全址监听）→ loopback 修复已生效，listen 已建立。
- 形态b x.pe 到达值：`add-magnet hash=390bfa96 x.pe=[192.168.200.25:22345] trackers=7 info-bytes=false`；随后 `*torrent.PeerConn …: inited with remoteAddr 192.168.200.25:22345 network tcp4 outgoing true`（每次 add 两路：obfuscation true/false 各一）→ TCP 已建立。
- 形态c 错误桥接：`error doing protocol handshake with header obfuscation true`（client.go:980）与 `… obfuscation false`（client.go:1010）双态均失败，紧跟 inited 同毫秒；dial/conn refused 零命中（tracker 域名 no such host 为外网 DNS，与本链路无关）。
- 形态d 终态：tasks.json 两任务 state=error、metadata_state=failed、total=0，errorMessage「获取磁力元数据超时：180 秒内未连接到任何节点/做种」；netstat t0/t1/t2（add 后 0s/45s/90s）均无 192.168.200.25 socket（握手秒断，采样窗口内已不存在）。
- 附带：DHT IPv6 路径 sendto network is unreachable（设备无 IPv6 出口，正常）；upnp netlinkrib permission denied（SELinux 只读限制，非本链路）；logcat 引擎行仍被 logd 压制（1.1MB 全系统行无 xdengine/bt 命中，与历窗一致）。
- 修复棒方向：TCP 通、握手断——查 anacrolix 客户端对 x.pe 的握手实现与 xd-seedbox 应答侧（加密/协议版本/infohash 匹配），diag 可加握手失败底层 err 透出。
- 产物：bt-diag.log 原件（313KB）、logcat-window.txt、netstat-t0/t1/t2.txt、step-01/02/03 截图、ui-*.xml、device-tasks.json、seed-magnet.txt、payload.bin。
- 收尾：cn.xdownload.mobile.dev 已 uninstall；pm list 仅剩正式包 cn.xdownload.mobile；pm clear+HOME 已执行；seedbox 进程/22345 已清零；未 commit/push，未碰 website/coord 写目录（inbox 回执除外）。
