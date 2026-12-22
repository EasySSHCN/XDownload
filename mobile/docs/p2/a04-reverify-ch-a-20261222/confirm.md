# A-04 复验窗回执（CH-A，2026-12-22，req-mxyf0989-po7jru）
A-04=STILL-DEFERRED

- 设备：NOH-AN00（Mate40 Pro），API 31/EMUI——执行单 §4 口径：API29/30/33/35 与 API35 dataSync 设备不在库 → 相关子项保持 DEFERRED，不改 PASS。
- APK：`mobile/android/build/p4-btreg-20261222/xdownload-mobile-p4-btreg-20261222-debug.apk`（执行单指定 954fe2a8…，实测 SHA256 `954FE2A8827A2A348C715C805EDF29D7E63BAAA72AFF25E2357EC8A2F499AC1E`，80,341,323B；包名 `cn.xdownload.mobile.dev` targetSdk 35，aapt badging 核验）。
- 判据脚本 `mobile/tools/a04-reverify-criteria.ps1` 冻结（SHA `D0A4F85C…`，SelfTest 4/4），窗内未改。
- A04-1（MediaStore 差异）：STILL-DEFERRED。API29/30/33/35 无设备。API31 增量观测：shell-uid `content insert --bind is_pending:i:1` exit=0 但行被 EMUI provider 静默丢弃（3 次一致，`a04-1-ins-pending.txt`/全表 query 无行）；不 bind pending 时 `a04probe1.bin` 发布 is_pending=0 成功。app-uid 三证未在本窗取得（见 A04-4 故障），P1 1230 旧证据维持。
- A04-2（API35 dataSync 6h/24h+onTimeout）：not_run(api_level=31<35)，判据函数自动口径。
- A04-3（开机/FGS 后台限制）：not_run（boot 探针需重启设备，窗内不重启）。
- A04-4（旧 URI 重启续写）：NOT_RUN(fixture_env)。P1ChainHarness 链 3 次触发（add_ok→connecting），引擎请求 1 次到达 PC fixture 但响应异常（16:14:00 写流超长 ERR）；HttpListener ERR→v2 写流超长→v3 TcpListener 监听不可达，按"异常即停不试错"停止。证据：`p1-chain-final.log`、`fixture.log`、`am-start-harness*.log`。
- A04-5（权限撤销→-2 映射）：NOT_RUN（SAF 持久授权撤销须系统设置手动 UI，触红线"点击前前台必须为本包"）；映射参考证据维持 1747 窗 `openWrite_unauth code=-2`（未授权 tree 路径），本窗未新增。
- S-01-no-listen：执行单不含该项 → 未执行。
- 前台断言：每次 am start 后 `mCurrentFocus=cn.xdownload.mobile.dev/…` 全部符合（`focus-*.txt`）；全程零 UI 点击、零 .25 连接、未用 `reverse --remove-all`（仅单条 remove 本窗自己的映射）。
- 收尾：force-stop→HOME→`pm clear`→`adb uninstall cn.xdownload.mobile.dev` Success→reverse 已清→`pm list` 仅剩 `package:cn.xdownload.mobile`（`pm-list-final.txt`）。已卸载测试包。
- 产物：本目录（截图 step-1..step-5、focus、install/am-start、a04-1 系列、p1-chain-final.log、fixture.log、result.json）。
