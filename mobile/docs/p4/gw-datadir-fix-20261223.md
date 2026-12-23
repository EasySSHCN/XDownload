# GW-DATADIR-FIX-20261223（gwrun2 datadir 装配面修复）

- 偏差来源：`mobile/docs/p4/e2e10-ch-b-20261223/confirm.md` — `-datadir` 未预建时 enginefacade 内 BT manager 创建失败被静默忽略，`task.add` 才报 E_INTERNAL「BT subsystem unavailable」；预建 datadir 后正常。
- 修复范围：仅 `mobile/tools/gwrun/main.go`（gwrun2 装配面），`internal/*` 语义零改动。
- 修法①：启动校验后即对 `-datadir` 与 `<datadir>/bt` 执行 `os.MkdirAll(0755)`，失败 `log.Fatalf("datadir: mkdir ...")` 明确退出。
- 修法②：在 `<datadir>/bt` 写/删探针文件 `.gwrun2-write-probe` 验证可写，失败明确退出（不留探针）。
- 修法③：`eng.Start(nil)` 后校验 `eng.State() == enginefacade.StateRunning`，不符 `log.Fatalf`；启动日志增 `DATADIR_READY=<datadir> bt=<datadir>/bt`、`ENGINE_STARTED state=running`。
- 构建：`CGO_ENABLED=0 go build -o mobile/tools/gwrun/gwrun2.exe ./mobile/tools/gwrun`（go1.26.11 windows/amd64）。
- 静态检查：`CGO_ENABLED=0 go vet ./mobile/tools/gwrun` exit 0；`go build` exit 0。
- 新产物：`gwrun2.exe` SHA-256 `E77D8B801FE6B2E174482D87ADDB498ADFEBB63EA49D3F8E7C3AB8C578F0A190`，size 38,535,168（旧 `4BE9E646…` 作废）。
- 冒烟（本机回环）：`-gateway 127.0.0.1:23545` + 不存在路径 `build/gw-datadir-fix-20261223/run-manual/absent-gwdata/nested` + `-bt-loopback -bt-nodht -bt-no-public-trackers`。
- 结果：自动创建 datadir 与 bt 子目录（探针已删）；`POST /gw/pair` 无 token → 401；`Authorization: Bearer <token>` → 200 `{"paired":true,...}`；`GATEWAY_LISTEN=127.0.0.1:23545`。
- 清理：停止进程后 PID 不存活、23545 监听数 0。
- 反例：`-datadir <已有文件路径>/sub` → 进程立即以 `datadir: mkdir ...` 退出（exit 1），不静默继续。
- 未做：无 commit/push、未碰 website/coord、未连真机、外呼仅 127.0.0.1。
