# BT 真机端到端窗 confirm.md（req-mxxxdaug-fkjazh，CH-A，2026-12-22 07:47–08:10）

结论：**P0/R1 PASS；J-BT1~J-BT4 全部 FAIL（BLOCKED）——壳层无 v2 信封路由，BT task.add 被 v1 fail-closed 硬拒；判据外零试错，异常即停收尾。**

- P0 构建载体：PASS。初 APK 80,878,873B/FEF5BEA9…58B58（so 缺 s2b2 标记）；重建引擎 so（mobile/android/scripts/build-native.ps1，cmd/xdengine c-shared）后终 APK **80,327,482B / 9DD8C0E66769CA80D8CF07E0D890D38BCD783BCABF5FF4A89106E707584E3C1B**，另存 mobile/android/build/p4-bt-e2e-20261222/。so=libxdengine.so 28,919,624B/20B4C7CD…A95E6CC（retrigger_publish/url.probe/trackerURLsFromMagnet/engine.warning 四标记全 True）。
- R1 安装启动：PASS。install Success → am start ok（COLD 1035ms）→ 通知权限弹窗前台断言 permissioncontroller 后点「允许」→ dev 包前台；「我的」页版本号=2.0.0-dev·P1。
- J-BT1 BT 多文件发布：**FAIL(BLOCKED)**。磁力 m??btih=a88fda5954e89178c372716a6a78b8180ed4dad3（WIRED CD，CC 授权多文件，magnet-used.txt）+ 保存到=公共下载目录 → 点「添加任务」→ sheet 错误「操作失败：当前功能暂不可用（E_UNSUPPORTED） · only http(s) URLs are enabled」。证据 step-06-bt-added.png + ui-bt-list.xml。多文件逐文件落盘未达（任务未创建）。
- J-BT2 降级策略：**FAIL(NOT_RUN)**——BT 任务不存在，发布/降级路由无法触发。
- J-BT3 真实 announce 观测：**FAIL(NOT_RUN)**——同上；零外呼实际发生（未有任何 BT 网络流量出机，外呼例外未消费）。
- J-BT4 retrigger_publish：**FAIL(NOT_RUN)**——无任务无发布失败态；UI「重试发布」入口无触发面。
- 根因（实查代码，非推测）：mobile 壳 `EngineService.call`→`EngineHost.nativeCall(handle, method, params)` 恒带命名方法 → FFI `Call(h, method≠"")` 走 v1 路径；全壳 grep 无 `CallEnvelope` 调用、无 `v=2` 信封构造。enginefacade v2 仅经 `CallEnvelope` 进入（w13_v2.go:868，v1 信封 fail-closed）；task.add v1 分支 tasks.go:80-82 硬拒非 http(s)。BT 能力壳层集成（S4 集成点）未落地。
- 附带发现①：android-shell/build-engine.ps1 目标为 cmd/XDownload（桌面 main，不含 facade C ABI 面），**非**移动壳载体正确构建脚本；正确为 mobile/android/scripts/build-native.ps1（cmd/xdengine c-shared）。
- 附带发现②：s2b2 两批改动仅覆盖 Go 引擎+契约+壳模型/UI，壳→引擎 v2 通道缺口未在本批闭环。
- logcat：logcat-tracker.txt（E_UNSUPPORTED/magnet 相关），logcat-early.txt（首轮失败）。
- 收尾：dev 包 am force-stop+HOME+pm clear Success+**uninstall Success**（测试专用包已卸载不在机）；pm list 仅正式包 cn.xdownload.mobile 零操作留证；前台华为桌面；设备 /sdcard 临时件已清；reverse --list 空（全程未用 --remove-all、未连 192.168.200.25、未做 adb reverse 映射）。
