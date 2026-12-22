# BT 复验窗 confirm.md（req-mxxyixan-k0aq8s，CH-A，2026-12-22 08:20–08:33）

结论：**J1 FAIL（v2 路由生效但 magnet 被 probe 误探查 → 任务 error，未进入引擎处理）；J2/J3/J4 NOT_RUN（判据前置不满足，异常即停未试错）。**

- P0 载体：PASS。APK mobile/android/build/p4-v2route-20261222/XDownload-Mobile-P4-v2route-20261222-debug.apk 装前 SHA256=00AD9BE9E573F6C35ECDDC8AE5021FC5DFA7A8EADBB801DA020803431D66A3D5（全值一致）→ install Success → pm clear+grant → am start COLD 803ms → 前台断言 cn.xdownload.mobile.dev PASS。
- J1 v2-only 路由磁力 task.add：**FAIL（两段）**。①路由段 PASS：UI 新建下载 sheet（step-02d-prefill.png，debug extra xdUiOpenNewTask+xdUiPrefillUrl 预填，magnet-used.txt 磁力 btih=a88fda5954e89178c372716a6a78b8180ed4dad3）→ 点「添加任务」→ **任务创建成功，无 E_UNSUPPORTED·only http(s)**（对照上棒 FAIL；tasks.json 落行 id=2d5fbbdc083b7364，task.add 实际走 v2 信封——v1 硬拒路径未触发，行为级证据）。②引擎段 FAIL：任务立即 state=error，errorMessage=`probe failed on all 1 uri(s): Get "magnet:?xt=…": unsupported protocol scheme "magnet"`——**引擎 v2 task.add 接受 magnet 后仍在 probe 阶段对 magnet URI 跑 HTTP 探查**，未按 kind=bt/magnet 跳过，任务未进入 downloading/连接中。截图 step-03-after-add.png + ui-after-add.xml（download.bt 失败 0%）+ device-tasks.json。
- J2 多文件落盘：NOT_RUN（任务未进入引擎处理即 error；files/downloads 空，device-downloads-ls.txt 留证；无 E_STORAGE_COMMIT 观测面）。
- J3 真实 announce 观测：NOT_RUN（无进行中任务；task.get include=trackers 判据外零试错，外呼例外未消费——本轮无任何 BT 网络流量出机）。
- J4 retrigger_publish：NOT_RUN（无任务无发布面；UI 无「重试发布」入口触发面）。
- 判据外观察：①壳侧 EngineCallRouter 无 logcat 日志行，v2 路由证据只能行为级（任务创建+无 E_UNSUPPORTED），logcat-add.txt 无 xd_call/信封行（引擎进程 logcat 静默）；②input text 对 `?` 会吞字/变异（实测 3 次两形态），磁力 UI 输入须走 debug prefill extra。
- 收尾：dev 包 am force-stop+KEYCODE_HOME+pm clear Success+**uninstall Success（测试专用包已卸载不在机）**；pm list 仅正式包 cn.xdownload.mobile（零操作）；前台华为桌面；reverse --list 空（全程未用 --remove-all、未连 192.168.200.25、无 reverse 映射、无 fixture）。
- 证据目录：mobile/docs/p4/bt-e2e-r2-20261222/（本文件+截图 5+UI dump 7+logcat 3+device-tasks.json+device-downloads-ls.txt+magnet-used.txt 副本）。
