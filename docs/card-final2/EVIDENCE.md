# CH-B 卡片终验第2轮（08:24–08:34）证据原文

## hilog（`hdc shell "hilog -x | grep -i speed_card"`，原样，08:30:44）
12-12 08:29:55.742  3820 25301 I A01B00/com.ohos.sceneboard/SCB: RdbOperation_RdbStoreHelper: 1797035395742 executeInfo: UPDATE g**ut_i*fo SET ... i*fo_n*me=speed_card,b**le_n*me=cn.xdownload.mobile,a**ty_n*me=SpeedCardAbility,...
12-12 08:29:56.330  3820  3820 I A01C05/com.ohos.sceneboard/FORM: FormCenterFormItem --> deleteNoUseCard. cardId:361607006 cardName:speed_card bundleName:cn.xdownload.mobile isAddingToDesktop:true isScreenLock:false
12-12 08:30:44.456  3820  3820 I A01C06/com.ohos.sceneboard/ICON: CloseAppManager --> getCardAlign cn.xdownload.mobile speed_card 0
12-12 08:30:44.747 47508 47508 I A00000/cn.xdownload.mobile/xdownload: card want from=speed_card → task page

## 进程（点击卡片后）
20020296      47508    596 0 16:31:51 ?     00:00:00 cn.xdownload.mobile

## 步骤坐标（1260x2720）
- 长按空白 uinput -T -m 1100 600 1100 600 900 → 「编辑桌面」bounds [489,479][1048,540]，点击 (768,509) PASS
- 底部「卡片」[409,2560][604,2598]，点击 (506,2579) PASS（卡片抽屉打开）
- 搜索框 SearchField [169,383][1104,513]，`uitest uiInput inputText 636 448 XDownload` PASS
- 结果行 XDownload [299,630][1143,734]/[299,734][1078,838]，点击 (630,730) PASS（卡片详情页）
- 「添加至桌面」[500,2525][761,2603]，按钮 [52,2499][1208,2629]，点击 (630,2564) PASS（卡片落在第3页）
- Back 退出编辑后卡片 FormComponent [48,263][476,691]，点击卡心 (262,477) → 拉起 App（见上 hilog + g2-tap.jpeg）

## 数据步骤（STEP 4 FAIL）
`https://api.xdownload.cn/ui/` 为首屏网关配置页的 hint 文本，输入框实际为空；
点击「保存并进入」返回红条「地址为空，无法保存」（s9a.jpeg）→ 无任务、卡面仍「引擎未连接 / 无法连接引擎」（g3-data.jpeg）。

## 收尾
aa force-stop cn.xdownload.mobile → force stop process successfully.
bm clean -n cn.xdownload.mobile -c → clean bundle cache files successfully.
bm clean -n cn.xdownload.mobile -d → clean bundle data files successfully.
HOME → ps 计数 0；bm dump 回读 versionName 1.4.17 / versionCode 1041700（包保留，未卸载）。
卡片保留在桌面第 3 页（final.jpeg，页面指示器 3 点）。
