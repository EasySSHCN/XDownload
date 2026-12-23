# E2E8 CH-B 收尾窗执行单（2026-12-23）
> 范围：仅 CH-B（Mate60 Pro/Harmony）收尾；除 hdc 本机回环/隧道外零外发，禁 commit/push。Android tracker UI 复验列 CH-A 另批。
> 前置：读监管占用表确认上一棒已释放；设备解锁移遮挡；正式包只清数据，测试专用包收尾卸载；证据目录 `mobile/docs/p4/e2e8-ch-b-20261223/`。

## 0. PC 准备（本机回环）
1. 工具：`build\chb-finish-20261223\bin\gwrun2.exe`（含 `-bt-loopback -bt-nodht -bt-no-public-trackers`）与 `xd-seedbox.exe`；token 只落 build 临时文件，证据不记明文。
2. 造 2MiB payload 并记 SHA256；确认 22345/22346 无监听：`Get-NetTCPConnection -State Listen -LocalPort 22345,22346` 应为空。
3. 起 seedbox：`xd-seedbox.exe -payload <payload> -name e2e8 -host 127.0.0.1 -port 22346 -debug-handshake -magnet-out <magnet.txt>`；等 `SEEDBOX_READY`，magnet 须含 `x.pe=127.0.0.1:22346`。
4. 起 gwrun2：`gwrun2.exe -gateway 127.0.0.1:22345 -token <TOKEN> -datadir <gwdata> -bt-loopback -bt-nodht -bt-no-public-trackers -bt-debug`；等 `GWRUN2_READY`，`POST /gw/pair` 返回 200 paired:true。
5. 本机预演复核：`powershell -NoProfile -ExecutionPolicy Bypass -File .\mobile\tools\chb-finish-check.ps1 -TimeoutSec 60`；应 exit 0 + `CHB-FINISH-CHECK=OK`。

## 1. CH-B 映射与设备接入
6. `hdc list targets` 取实测 `<CH_B_TARGET>` 后 `hdc tconn <CH_B_TARGET>`。
7. 仅增本会话映射：`hdc rport tcp:23446 tcp:22345`（手机 23446→PC gw 22345）、`hdc rport tcp:23447 tcp:22346`（手机 23447→PC seedbox 22346）；`hdc fport ls > fport-after-add.txt` 留证。
8. Harmony 壳配对用 `xdPairHost=http://127.0.0.1:23446/gw`（或 UI 填 `127.0.0.1:23446`），启动壳确认 WebUI「已连接」；截图+hilog 落证。下载数据面由 PC gw 直连 127.0.0.1:22346；23447 映射仅备查。
9. rport 语法先例：添加用 `hdc rport tcp:<设备口> tcp:<PC口>`；删除用 `hdc fport rm tcp:<设备口> tcp:<PC口>`（e2e6 实证 rport rm 被拒）。

## 2. P3 有源下载完成态 + 终态通知（本窗）
10. PC 调 RPC：`POST /gw/rpc`，body `{"v":2,"id":"e2e8-add","method":"task.add","params":{"urls":[{"url":"<seedbox magnet>","kind":"bt"}]}}`，记 taskId。
11. 轮询 `task.get {"id":taskId,"include":["trackers"]}` 至 `state=completed`，核对 `totalBytes=completedBytes=2097152`、`metadataState=ready`。
12. 设备 WebUI 任务页截图（完成/100%）+ layout.json；hilog 过滤壳回推/通知证据。
13. PC SSE 抓 `task.notify{kind:"completed"}` 与设备 hilog `nxdOnTaskUpsert`/dlnotify 终态通知条双侧对账。
14. SHA 对账：`Get-FileHash <gwdata>\work\<relPath> -Algorithm SHA256` == payload SHA，写 sha-check.txt。
15. **P3 PASS**：completed + WebUI 完成截图 + 设备终态通知 hilog（nxdOn*/dlnotify）+ SHA 全一致。任一缺失/超时/失败=**FAIL**，原样留日志。

## 3. tracker UI 与 announce（分列）
| 项 | CH-B 本窗（Harmony） | CH-A 另批（Android） |
|---|---|---|
| tracker UI | `harmony/` 与 WebUI 无 tracker 状态面（grep 零命中）→ 记 **NOT_PRESENT**，仅留详情页截图与源码检索记录，不判 FAIL | 复验 `TaskDetailScreen`「Tracker 状态」区：`include=["trackers"]` 数据一致、空态可见、状态属 idle/working/error/disabled 闭集、聚合 hint 在场 |
| announce | seedbox magnet 无 `tr=` → **NOT_RUN**，如实记录 | 有 `tr=`/TrackerFace 可观测时：`task.get include:["trackers"]` 有条目、state 在闭集、聚合口径（working=发现链路产出，非 per-tracker 真值）→ PASS；无 `tr=` 仍 NOT_RUN |

## 4. 收尾清单（PASS/FAIL 均执行）
16. `aa force-stop <bundle>`；测试专用 HAP `bm clean -c -d` 后卸载；正式包只 `bm clean -n`；回桌面；`bm dump` 查无测试包 + home 截图。
17. 仅删本会话两条：`hdc fport rm tcp:23446 tcp:22345`、`hdc fport rm tcp:23447 tcp:22346`；`hdc fport ls > fport-after-rm.txt`，回到 `[Empty]` 或仅余他人既有条目（严禁整表清理）。
18. PC 停 gwrun2/seedbox/SSE curl；确认 22345/22346 无监听、进程 0，写 cleanup.txt。
19. 证据归位：taskadd/taskdetail/tasklist.json、webui-completed 截图+layout、hilog-notify、sse-notify、sha-check、fport-before/after、cleanup、home、confirm.md（PASS/FAIL+偏差）。
