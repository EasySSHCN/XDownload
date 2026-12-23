# E2E3 窗三执行单（CH-B 离线件固化 · 2026-12-23 w3-plan，零真机窗口）
> 基线：e2e2-ch-b-20261222/confirm.md 口径 + gwrun2 runner（tmp/gwrun2）+ cmd/xd-seedbox。
> 端口方案：gateway/seedbox 统一 **22345**（LB 已加 TCP+UDP 双规则，见 gw-rpc-20261222.md 附注；不再申请 22445-22447）。
> 开窗前置：设备解锁无遮挡、`hdc list targets` 实测 serial、PC 防火墙 22345 双协议放行确认。

## 阶段 A：网关配对+数据面（PC gateway 0.0.0.0:22345）
- A0 准备：`mobile/tools/e2e3-pc-prep.ps1 -Stage pair`（生成随机 32-hex token 落 build/e2e3/token.txt，打印启动命令）。
- A1 启动 gateway：`tmp\gwrun2\gwrun2.exe -gateway 0.0.0.0:22345 -token <TOKEN> -datadir build\e2e3\gwdata`（如 exe 缺失先 `CGO_ENABLED=0 go build -o tmp\gwrun2\gwrun2.exe .\tmp\gwrun2`）。
  判据：stderr `GWRUN2_READY` + log `GATEWAY_LISTEN=0.0.0.0:22345`；本机自测 `curl http://127.0.0.1:22345/gw/pair -H "Authorization: Bearer <TOKEN>" -d "{}"` → 200 paired:true contractVersion=2（留证 pc-pair-selftest.txt）。
- A2 P1 错 token prefill：`hdc shell aa start -b cn.xdownload.mobile -a EntryAbility --ps xdPairHost <LAN_HOST> --ps xdPairPort 22345 --ps xdPairToken wrong-token --ps xdPairAutoSubmit 1`
  判据：hilog `pair prefill want parsed`+`applied` → `/gw/pair` 401（PC log `RPC 401`）→ UI 错误横幅（截图 p1-wrong-token）。
- A3 P2 对 token resync 对账：同上但 `--ps xdPairToken <TOKEN>`。判据：pairOk 提示进入 WebUI；hilog `gw2 resync count=N`，N 与 PC `task.list`（本机 curl /gw/rpc task.list）条数一致（截图+双侧数字对账留证）。
- A4 P4 kill+重启重连增量：`task-add` 建 1 任务 → `Stop-Process` gwrun2 → 用同 token 同 datadir 重启（A1 命令）→ 手机 15s 内 `sse reconnect` → `events.resync{sinceSeq}` 增量补齐且 count=N 不回退为全量 reset:false。
  判据：hilog 重连+resync 行；PC log 两次 GATEWAY_LISTEN；任务列表对账一致（截图）。
- A5 P5 无参 legacy 回退：`aa start` **不带任何 xdPair\* 参数**。判据：hilog 无 `pair prefill want parsed`（零副作用）；配置页手动输 legacy R1 地址提交 → 照常进入 WebUI（unreachable→R1 回退口径），EngineWatch 常驻不受影响。legacy 网关可选用 `gwrun2.exe -gateway 0.0.0.0:22345 … -legacy 0.0.0.0:22447` 起（22447 无防火墙规则时判 SKIP-NET，以本机 curl /gw/pair 404/无 pair 留证即可收口）。

## 阶段 B：BT 下载（gateway 停 → seedbox 起，同端口 22345）
- B1 停 gateway：`Stop-Process -Name gwrun2`；判据 22345 TCP 监听清零（`Get-NetTCPConnection -LocalPort 22345` 空留证）。
- B2 起 seedbox（当窗新 payload）：先造 payload `build\e2e3\e2e3-payload.bin`（如 2MB 随机，记录 SHA256），`$env:CGO_ENABLED='0'; go run .\cmd\xd-seedbox -payload build\e2e3\e2e3-payload.bin -name e2e3 -host <LAN_HOST> -port 22345 -debug-handshake`。
  判据：stderr `SEEDBOX_READY` + `SEEDBOX_LISTEN=<LAN_HOST>:22345` + `SEEDBOX_MAGNET=btih=<当窗新值>`（落 build/e2e3/seed-magnet.txt）。
- B3 P3 magnet prefill BT 下载：`aa start --ps xdPairHost <LAN_HOST> --ps xdPairPort 22345 --ps xdPairToken <TOKEN> --ps xdPairAutoSubmit 1` 配对后，通过任务添加入口投 `SEEDBOX_MAGNET` 磁力。
  判据：hilog/PC log BT 连接建立（-debug-handshake 握手留证）→ 进度推进 → state=completed；`task.get` 读 sha256 与 B2 payload SHA256 一致（留证 sha-check.txt）。
- B4 阶段 B 收尾判据即 B3；失败即按"卡死即停"纪律收尾释放。

## 证据要求（沿用 e2e2 口径，落 mobile/docs/p4/e2e3-ch-b-20261223/）
每步：hilog 截段 / 截图 jpeg / PC log / aa-start.txt / ports-before-after.txt / pc-procs 文本；token 只落 build/e2e3/token.txt（ACL 收紧），证据文件不得含明文 token（脱敏前 4 位）。

## 清理清单
- PC：Stop-Process gwrun2 / xd-seedbox（进程清零留证）；22345(+22447 若用) 监听清零留证；build/e2e3 证据归档后可留工作区。
- 设备：`hdc shell aa force-stop cn.xdownload.mobile` → `bm clean -c -d -n cn.xdownload.mobile` → 测试 debug HAP `bm uninstall`（正式包只清数据不卸载）→ 回桌面 HOME；卡片页位先 dump 记录；禁触 fport 整表。

## 预演冲突修订（2026-12-23 PC 侧全链预演，详见 e2e3-rehearsal-20261223.md）
- **A3**：`task.list` 默认不含 completed，对账须带 `include:["completed"]`（否则 count=0）。
- **B3**：`task.get` 无 sha256 字段——sha 对账改为 PC 侧对产物文件（workDir\<relPath>）复算 SHA256；magnet 任务
  `task.add` 即自动开始（无需 resume）；`task.action` resume 参数是 `ids:[...]` 数组口径。
- **A4 已证**：同 token 同 datadir 重启后 `events.resync{sinceSeq}` reset=false / sessionSeq=1 不回退（PC 脚本实测）。
- 预演工具：scripts/gw-rehearsal.mjs、scripts/bt-rehearsal.mjs（窗内 PC 侧对账可复用）。
