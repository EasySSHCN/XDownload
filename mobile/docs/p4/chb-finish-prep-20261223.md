# E2E8 CH-B 收尾准备（PC 本机回环预演，2026-12-23）
## 结果：PASS（exit 0，10/10，零真机零外发）
- 判据脚本：`mobile/tools/chb-finish-check.ps1`（起 seedbox+gwrun2、RPC task.add、SSE 抓终态通知、SHA 对账、收尾清零）。
- 预演证据：`build/chb-finish-20261223/run-20261223-082331/`（`result.log`、`taskadd.json`、`taskdetail-completed.json`、`tasklist-completed.json`、`notify-completed.txt`、`sha-check.txt`、`cleanup.txt`、各进程日志）。
- 链路：seedbox(127.0.0.1:22346) → gwrun2(127.0.0.1:22345) pair → task.add seedbox magnet（`x.pe=127.0.0.1:22346`）→ completed 2,097,152B → SSE `task.notify` completed → SHA 一致（`e2a391c8…f5b8`）→ 收尾进程 0/端口 free。
- 离线护栏：gwrun2 使用 `-bt-loopback -bt-nodht -bt-no-public-trackers`；loopback 路径同步关闭 anacrolix UPnP/NAT-PMP；`task.get include=["trackers"]` 为 0 条，gw 日志无 `tracker-source=`/`AddPortMapping`。新增开关均为 DEBUG-ONLY，默认关闭，生产路径零差异；`go test` bt/enginefacade/gateway 通过。
- 收尾证据：`cleanup.txt` 记录 gw/seed/SSE curl 全 `alive=False`，22345/22346 `free:True`。未 commit/push，未触真机、website、coord。

## 窗内剩余动作（仅 CH-B）
1. 解锁设备、移遮挡；读监管占用表确认独占；按执行单启动 PC seedbox 与离线 gwrun2。
2. `hdc tconn <CH_B_TARGET>`；`hdc rport tcp:23446 tcp:22345` 与 `hdc rport tcp:23447 tcp:22346`；`hdc fport ls` 留证。
3. 设备配对入 WebUI；PC RPC `task.add` 投 seedbox magnet；等 `completed`，采 WebUI 完成截图/layout 与 hilog 终态通知。
4. PC SSE 抓 `task.notify completed`，复算 `<gwdata>\work\<relPath>` SHA256 对账；证据落 `mobile/docs/p4/e2e8-ch-b-20261223/`。
5. tracker UI：Harmony 无状态面记 `NOT_PRESENT`；announce 无 `tr=` 场景记 `NOT_RUN`；Android tracker UI 复验排 CH-A 另批。
6. 收尾：停 APP/清数据/卸载测试专用 HAP→HOME；`hdc fport rm` 仅删本会话两条；杀 PC 进程确认 22345/22346 free；写 `confirm.md`。
