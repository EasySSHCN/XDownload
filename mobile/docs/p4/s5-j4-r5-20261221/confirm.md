J4-ASSERT=PASS（命中路径=engine分类）
载体=s5fix-r4 mobile 2.0 壳 dev 包；APK=mobile/android/build/p4-w13v2-s5fix-r4/XDownload-Mobile-P4-w13v2-s5fix-r4-debug.apk，SHA256=78EB19847C75389A29CAF06BAAE859633A7F0282945C980F71510628A372C348（装前全值核对一致，80,878,873B）。
流程：install -r Success → am start COLD ok 961ms → permissioncontroller 通知弹窗 dump 确认后点「允许」→ 前台断言 cn.xdownload.mobile.dev ✓ → xdUiOpenNewTask+xdUiPrefillUrl=http://127.0.0.1:9/never.bin → sheet dump 确认预填 → 滚动后点「添加任务」→ 任务失败 → 点任务行进详情。
J4 判据命中：失败原因=「操作失败：链接探查失败，请检查链接或网络后重试（E_PROBE_FAILED） · probe failed on all 1 uri(s): Get "http://127.0.0.1:9/never.bin": dial tcp 127.0.0.1:9: connect: connection refused」——`<文案>（E_PROBE_FAILED）`标签格式在场，code 精确=E_PROBE_FAILED（非 E_INTERNAL、非裸原文）。
命中路径区分：文案后缀带引擎原始 detail（probe failed on all 1 uri(s)…connection refused），属 engine 分类路径（引擎 probe-failed→壳映射），非 Android TaskErrorText detail 兜底。
所有 input 点击前断言前台=cn.xdownload.mobile.dev；未用 adb reverse --remove-all；未连 192.168.200.25；单次观测零试错。
收尾：force-stop → HOME → pm clear → uninstall cn.xdownload.mobile.dev=Success → pm list 仅 cn.xdownload.mobile（正式包保留）。
证据：step1-fail-detail.png（任务详情失败原因卡片截图）、dump-newtask.xml / dump-newtask2.xml / dump-after-add.xml / dump-detail.xml（UI dump）。
结论：S5 第三次机会冻结条款 → J4-ASSERT=PASS，S5 收口闭环成立。
