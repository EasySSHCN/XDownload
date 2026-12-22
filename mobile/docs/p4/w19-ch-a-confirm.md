# W-19+S5 CH-A 串行双任务窗确认（req-mxxbe9gn-cyo52j）

窗口：2026-12-21 21:34–21:49 +08:00 ｜ 设备 CH-A Mate40 Pro（192.168.200.161:5555）｜ 执行：cha-final

## 任务① S5 复验（APK 8881C68D91C67B39F0737AAB1EFF93E4AA15B488BFDA10929F26578A47AB08BE / 69,833,118B，装前核对一致，包名 cn.xdownload.mobile.dev v2.0.0-dev）

- J2R **FAIL**：新建页输入 HLS（https://test-streams.mux.dev/x36xhzz/x36xhzz.m3u8），探查返回「操作失败： 请求参数无效（E_INVALID） · unknown method: url.probe」——与修复前完全一致，url.probe 修复未生效（非映射格式，非有效结果）。证据 s5-03/04。
- J2R 备用判据（必失败地址 http://127.0.0.1:9/never.bin 输入后探查）同样报 E_INVALID·unknown method: url.probe，非 E_PROBE_FAILED 映射 → 映射闭环证据 FAIL。证据 s5-10。
- J4R **FAIL（格式达成、code 值不符）**：必失败任务详情显示「失败原因 操作失败： 内部错误，请重试（E_INTERNAL） · probe failed on all 1 uri(s): Get "http://127.0.0.1:9/never.bin": dial tcp 127.0.0.1:9: connect: connection refused」——「文案（CODE）」v2 标签结构已生效、非裸原文；但探查类错误 code=E_INTERNAL 而非预期 E_PROBE_FAILED。证据 s5-12/13。
- 根因方向：s5fix APK 内 WebUI/映射未生效（疑似 so 未重嵌新 WebUI，AGENTS 构建坑位 1 同型），交项目侧处置。

## 任务② W-19（APK b0c2b593bc9b1f84e4618637a261e252050769ee0ec8c3864e363d6f03cb6515 / 16,034,907B，装前核对一致）

- W0 PASS：备份先行完成。可备份项 /sdcard/Download/XDownload = 空目录（0 文件，已 pull 留样 backup\sdcard-Download-XDownload）；/sdcard/XDownload、/sdcard/Android/data/cn.xdownload.mobile 不存在；私有数据「不可备份（release 包）」（run-as 不可用，/data/data 读被拒）。
- W1 PASS（更正说明）：执行单/任务单称「1.4.21 dev 包」，aapt 实测该 APK 包名=cn.xdownload.mobile、versionName=1.4.21/versionCode=1042100（旧 debug 签名），即覆盖安装正式包对象；install -r Success，firstInstall 2026-12-03 20:38:49 保留、lastUpdateTime 21:42:00、versionName=1.4.21 回读一致；am start COLD 正常（w19-02）。任务单「dumpsys cn.xdownload.mobile.dev versionName=1.4.21」核对口径系笔误，实际以 aapt+正式包 dumpsys 核对通过。
- W2 **FAIL**：1.4.21 壳正常启动，但「我的」页显示 v1.4.19、设置列表到底（不可滚动）无「迁移到新版」入口——内嵌 WebUI/引擎仍为 1.4.19，migrate 分组未出现，导出桥无 UI 触发路径；导出产物落盘未验证。证据 w19-03/04。异常即停未试错其它触发链路。
- W3 PASS：dev 包（cn.xdownload.mobile.dev v2.0.0-dev，任务①残留）已 uninstall Success 不在机；已回桌面（前台华为桌面）；正式包 1.4.21 在机保留（lastUpdateTime 21:42:00 未再变，本次未做 pm clear，遵任务单「正式包零操作」）；ps 无前台测试进程。
- 结论：**W-19 真机确认=FAIL，1.4.21 不可发布**（W2 导出链路未落地；须重嵌 1.4.21 WebUI（含 migrate 分组）重建 APK 后另批窗口）。

## 证据目录

mobile/docs/p4/w19-ch-a-20261221/（s5-01…s5-13、w19-01…05 截图+XML、backup\、本文件）
