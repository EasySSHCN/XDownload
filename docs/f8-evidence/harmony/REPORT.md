# 【已被 e2/e3/e4 系列取代】

﻿# XDownload 鸿蒙 F8 服务卡片 真机取证报告（CH-B，07:16–07:28）
产物：entry-default-signed.hap  SHA256=659ae0611609192868383e556fdc09cf6ee4d29c86974aab08ed6ec962edbf7e  364,077B（复算一致）
连接：`hdc tconn 192.168.200.218:38735` → [Fail]Connect failed（端口失效）；`hdc list targets` → 192.168.200.218:35457（改用此 serial，全程未连 .25）

1. 安装+版本核对 — **PASS**
   `hdc -t S install -r ...entry-default-signed.hap` → `install bundle successfully`
   `bm dump -n cn.xdownload.mobile` → `"versionCode": 1041700` / `"versionName": "1.4.17"`
   证据：1-connect.txt / 1-bmdump.txt / 0-sha.txt

2. 启动 EntryAbility — **FAIL（设备锁屏，无法拉起）**
   `aa start -a EntryAbility -b cn.xdownload.mobile` → `Error Code:10106102 The device screen is locked during the application launch`（developer mode 下不能自动解锁）；重试 1 次同错
   证据：2-launch.txt；锁屏态截图 h1-locked.jpeg（实际名为快照原始 jpeg）

3. 桌面添加卡片 — **未取证（前置阻塞）**
   屏幕处于**锁屏 + 防误触模式**（"请勿遮挡屏幕顶端"，顶部接近传感器被遮），`uinput` 滑动/HOME 均无法越过锁屏；按提示点下方两次强行退出亦无效（u1–u4 四张快照同一锁定态）
   证据：u1-after-swipe.jpeg / u2-after-wakeup.jpeg / u3-pocket-exit.jpeg / u4-pocket-retry.jpeg

4. 卡片数据（总速度/任务数/百分比）— **未取证**（卡片未放置；hilog 无 FormExtension 回调可采）
5. 点击卡片 → EntryAbility — **未取证**
6. 刷新角标 onFormEvent — **未取证**

附：卡片**注册**侧静态证据（非放置判据）— `bm dump` 中 bundle 声明 form 扩展：
   `"extensionTypeName": "form"` / `"resource": "$profile:form_config"` / `"srcEntrance": "./ets/form/SpeedCardAbility.ets"` / `"process": "cn.xdownload.mobile:form"`
   证据：4-form-registration.txt（= 注册存在，**不能**替代放置/渲染判据）

7. 收尾 — **PASS**
   `aa force-stop cn.xdownload.mobile` → success；`uinput -K -d 1 -u 1`(HOME)；`bm clean -c -n` success；`bm clean -d -n` success
   `bm dump -a | xdownload` → `cn.xdownload.mobile` 仍在（未卸载）；`pidof` → 空；回读版本仍 1.4.17/1041700
   证据：7-cleanup.txt / 7-post-clean-version.txt

阻塞根因：设备物理锁屏且顶部被遮挡触发防误触，UI 交互全阻断（非 APP 缺陷）。需 LB 解锁并移开遮挡后重开窗口，卡片放置/渲染/跳转/刷新四项方可取证。
HARMONY-CARD=FAIL
