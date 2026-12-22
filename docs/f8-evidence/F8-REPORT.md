# F8 真机取证记录（CH-A / 192.168.200.161:5555）

- 窗口：2026-12-12 05:41–05:56（CH-A，lead 申请 req-mxjifm8e-a7f839）
- 产物：android-shell/app/build/outputs/apk/debug/app-debug.apk
  - SHA256(复算)=EFB4CF27015C24E60EFF5FF13051E7CB47EB0FE37A3D13C08FADFA2C74DDD6F3
  - SIZE=15,927,898 B ✔（与申请一致）
- 装前：versionName=1.4.14 / lastUpdateTime=2026-12-11 20:31:59
- 装后：versionName=1.4.17 / lastUpdateTime=2026-12-12 05:43:59（`adb install -r` Success，保留数据）
- 设备：NOH-AN00，wm size Override 1152x2376
- 红线：全程只连 192.168.200.161:5555，未连 192.168.200.25

## 命令原文（关键行）

1. 装包 / 版本
```
adb -s 192.168.200.161:5555 install -r app-debug.apk        -> Success
adb shell dumpsys package cn.xdownload.mobile | grep -iE 'versionName|SpeedWidgetProvider'
  -> 768aa75 cn.xdownload.mobile/.SpeedWidgetProvider filter 6fe6a0a
  -> versionName=1.4.17   lastUpdateTime=2026-12-12 05:43:59
adb shell am start -W -n cn.xdownload.mobile/.MainActivity
  -> Status: ok / LaunchState: COLD / TotalTime: 626
```

2. 小组件注册 / 放置
```
adb shell dumpsys appwidget | grep -i xdownload
  -> [76] provider ProviderId{user:0, app:10215, cmp:ComponentInfo{cn.xdownload.mobile/cn.xdownload.mobile.SpeedWidgetProvider}}
adb shell cmd appwidget
  -> No shell command implementation.        （无子命令，自动放置不可用）
# 系统 picker：am start -a android.appwidget.action.APPWIDGET_PICK --ei appWidgetId 1000
  -> 列表命中条目「XDownload 速度」 bounds=[36,1959][1116,2102]；点选后 dumpsys appwidget 的 "Widgets:" 段为空
# 桌面长按（input swipe 800/1500ms、input motionevent DOWN/UP 900ms 各试一次）均未进入桌面编辑态
  -> uiautomator dump 中无「窗口小工具」入口
```

3. 触觉开关
```
adb shell run-as cn.xdownload.mobile cat shared_prefs/xd-shell.xml | grep -i haptic
  切换前：无 haptic 键（默认生效）
  切换后：<boolean name="haptic" value="false" />
  shared_prefs 目录：AwOriginVisitLoggerPrefs.xml / WebViewChromiumPrefs.xml / xd-shell.xml
```

4. 仅 WiFi
```
# 下载 → 手机分组
仅 WiFi 自动下载 | android.widget.TextView | bounds=[81,1365][879,1434]
触觉反馈        | android.widget.TextView | bounds=[81,1962][879,2031]
# 点击开关后屏幕出现绿色 toast「已保存」，开关为开启态（06-wifi-only.png）
```

5. crash
```
adb shell logcat -b crash -d        -> 0 行（CRASH_LINES=0，两次回读均为 0）
```

6. 收尾
```
adb shell am force-stop cn.xdownload.mobile
adb shell input keyevent KEYCODE_HOME
adb shell pm clear cn.xdownload.mobile        -> Success
adb shell pm list packages | grep xdownload   -> package:cn.xdownload.mobile   （未卸载）
adb shell dumpsys package ... -> versionName=1.4.17 lastUpdateTime=2026-12-12 05:43:59
adb shell pidof cn.xdownload.mobile -> NO_PROC
mCurrentFocus = com.huawei.android.launcher/...UniHomeLauncher
```

## 截图

| 文件 | 内容 |
|---|---|
| 01-launch.png | 冷启任务页（全部速度卡片 + 下载/等待/完成 + 暂无任务，点 + 新建） |
| 02-widget-picker.png | 系统「选择窗口小工具」列表（含 XDownload 条目一屏） |
| 03-widget-NOT-placed-desktop-empty.png | 选完条目后回桌面，桌面上**无**小组件（放置未成功） |
| 05-haptic-row.png | 下载页手机分组：仅 WiFi 自动下载 / 开机自启下载服务 / 触觉反馈 |
| 06-wifi-only.png | 仅 WiFi 自动下载=开 + 绿色「已保存」toast |
