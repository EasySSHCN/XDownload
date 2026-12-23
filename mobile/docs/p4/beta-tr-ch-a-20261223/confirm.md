BETA-TR=PASS
- 载体：APK dist/mobile/0.2.5-beta/XDownload-2.0.0-beta-android-arm64.apk，69,512,041B，SHA256 F80256F058551B8F9A051951E331EB0A9AC726DE726A39DECD826776B391B4CC（装前复算一致）；CH-A <LAN_HOST>:5555（Mate40 Pro NOH-AN00，API31）。
- T1 PASS：adb install -r 成功（dev 包 cn.xdownload.mobile.dev），monkey LAUNCHER 拉起，前台 MainActivity；首次通知权限弹窗经 pm grant POST_NOTIFICATIONS 后重启；主界面「暂无任务/新建下载/任务/我的」正常。证据 t1-main.png、t1-main.xml。
- T2 PASS：新建下载（关闭自动探查）+ 添加不可达小任务 http://127.0.0.1:9/small.bin → 立即 FAILED（E_PROBE_FAILED, connection refused）→ 进任务详情。详情页底部「Tracker 状态」区在场：
  - 区头：「Tracker 状态」；
  - 闭集 hint：「聚合闭集观测面：working=发现链路在产出；disabled=健康度移除；无 per-tracker announce 统计」；
  - 空态：「暂无 tracker 信息」（HTTP 任务无 tracker 信息，如实为空态；列表态/working/disabled 未构造，NOT_RUN）。
  证据 t2-detail.png、t2-detail-bottom.png、t2-detail-bottom.xml、t2-after-add.png。
- T3 PASS（retry 真机 + retrigger 静态）：FAILED 详情页动作区可见「重试」「删除」；点「重试」后再次以同一 E_PROBE_FAILED 收口（已用时长由 0s 变 49s，仍失败态），无崩溃。证据 t3-before-retry.xml、t3-after-retry-1s.png、t3-after-retry-4s.png、t3-after-retry.xml。
  - 语义静态核验：TaskDetailScreen.kt L256-261 主按钮仅 FAILED 出「重试」；L277-292「重试发布」仅 publishRetryable==true 出现；发布重试资格=dirPublish+done+E_STORAGE_COMMIT+staging 完整，本 HTTP 任务无 publishRetryable → 页面无「重试发布」按钮，符合预期。
  - 真机 retrigger_publish 按钮构造 NOT_RUN（需 BT/magnet 目录发布失败态，本窗仅 UI 核验，未连网关/无 BT 任务）。
- T4 PASS：force-stop → pm clear → adb uninstall dev（Success）→ KEYCODE_HOME → 前台 Huawei Launcher；pm list 仅 cn.xdownload.mobile（正式包零操作）；adb reverse --list 空（未执行 --remove-all）。已卸载测试包 cn.xdownload.mobile.dev。证据 t4-home.png、t4-pm-list.txt、t4-focus.txt、t4-reverse.txt。
- 备注：设备 logcat 被压制，t3-logcat.txt 仅见卸载统计事件；全程未连 <LAN_HOST>/网关，未执行 reverse --remove-all，点击前均断言 dev 前台（唯一例外：通知权限弹窗改走 pm grant，未点击）。
