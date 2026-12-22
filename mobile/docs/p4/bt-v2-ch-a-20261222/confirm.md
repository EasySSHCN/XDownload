BT-END=PASS
J2-SHA=设备 files/downloads/btfin2-payload.bin sha256=6598e8a3b7e96d826172e45b0fcd643838cc6cd9e434bc66a1913c15fb741472 == payload build/btfin2-payload.bin 全值一致；total=5242880B、state=done、UI 5.0MB/5.0MB 100%（step1-list-completed.png）。
S0=SEEDBOX_READY ✓：CGO_ENABLED=0 go run ./cmd/xd-seedbox -payload build\btfin2-payload.bin -name btfin2 -host 192.168.200.25 -port 22345 -debug-handshake；SEEDBOX_LISTEN=192.168.200.25:22345、SEEDBOX_MAGNET=当窗新磁力 btih=c6fcdee5955aa387699b0d467641faf5ea89c25c（seed-magnet6.txt），VerifyData 全 piece 机制在场（13:22:45 piece=0..159 correct=true）。注：go run 缺 gcc cgo 首次失败，CGO_ENABLED=0 后成功。
APK=954FE2A8827A2A348C715C805EDF29D7E63BAAA72AFF25E2357EC8A2F499AC1E（80,341,323B）装前全值核对一致，install -r Success。
J1-DIAL=PASS：任务创建同秒 13:25:59.662/.665 seedbox debug-handshake 入站 accepted udp+tcp at 192.168.200.25:22345 from 192.168.200.x（seedbox-keylog.txt）；下载 1s 内完成、平均 5.0MB/s、连接数 32（step2-detail.png）——出站拨号→握手→传输全链首次真机闭环。
J2=PASS：见首两行；引擎落盘只读文件 (-r--r--r--) 无 error 字段。
J3=PARTIAL（如实）：UI 无 tracker 区（ui-detail-scroll.xml：活跃连接明细「暂无活跃连接」）；当窗磁力无 tr= 参数，无 announce 目标，announce 真实观测未达成；与上窗一致，不判 FAIL。
J4=PASS：retry/去重复核——同 magnet 二次添加立即 completed（BT 引擎复用完整数据，13:28 第二任务 100%），落盘 files/downloads 仅唯一 btfin2-payload.bin 5,242,880B、零 (1)/(2) 重复文件（step3-dup-add.png）；静态复核 BT/磁力跳过单文件同名预检（internal/rpc/rpc.go:1437）、目录冲突 errConflict（internal/enginefacade/tasks.go:276）在位。
J5=收尾完成：dev 包 cn.xdownload.mobile.dev uninstall Success、HOME 回桌面；pm list 仅 cn.xdownload.mobile；reverse 表空（只读核对，未执行 --remove-all）；22345=CLEAR、seedbox/go 进程清零；全程未触碰 192.168.200.25 手机侧连接红线例外仅 BT seedbox LAN。
证据：本目录 step1~3 截图、ui-detail-scroll.xml、device-tasks-fin.json（2526B）、magnet-used.txt、seed-magnet6.txt、seedbox-keylog.txt（注：后台 Tee 管道 120 列截断长行，源 IP 后缀缺失，入站时刻与 accepted 行完整可辨）。
判据：J2 sha 全值一致 = 终验主判据达成；J1 拨号段历史 FAIL 根因已消（seedbox 三连修 size/dataDir/VerifyData 后真机闭环）。BT-END=PASS。
