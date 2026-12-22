# XDownload 鸿蒙服务卡片真机取证（CH-B 07:21–07:31 重试）

设备：ALN-AL00 @ 192.168.200.218:35457（未连 .25）
产物：entry-default-signed.hap 364,077B SHA256=659AE0611609192868383E556FDC09CF6EE4D29C86974AAB08ED6EC962EDBF7E

## 关键突破（前两轮 FAIL 的根因）
前两轮"长按桌面空白→找服务卡片"失败，是因为**入口不在长按气泡里**。HarmonyOS 5 正确路径：
长按桌面空白 → 点气泡「编辑桌面」→ 底部工具栏 **「卡片」** → 搜索框输入 `XDownload` → 点搜索结果 → 详情页底部 **「添加至桌面」**。

## 步骤结果
| # | 步骤 | 结果 | 证据 |
|---|---|---|---|
| 1 | hdc install -r + 版本核对 | PASS install bundle successfully；versionCode=1041700 / versionName=1.4.17；bm dump 中 form 扩展 SpeedCardAbility 已注册 | 1-bmdump.txt / 7-post-clean-bmdump.txt |
| 2 | 解锁态确认 | PASS 桌面截图无锁屏；`aa start -a EntryAbility` 返回 start ability successfully（无 10106102 防误触） | s0-home.jpeg / s1-appstart.jpeg |
| 3 | 添加卡片 | PASS 卡片选择器打开→搜索 XDownload 命中→添加至桌面，自动落第二页 | r1-picker.jpeg / r1b-search.jpeg / r1c-carddetail.jpeg / r2-placed.jpeg |
| 4 | 渲染与数据 | PASS（状态态） 卡面真实渲染非空白：「XDownload / 引擎未连接 / 无法连接引擎 / 进度条占位」；dump 节点 bounds 非零 `XDownload [364,699][487,738]`、`引擎未连接 [211,742][261,800]` | r2-placed.jpeg / r2-placed.json |
| 5 | 点击卡片进 App | FAIL 点击卡片主体(350,780)后仍停留桌面，未拉起 App | r3-tap.jpeg |
| 6 | 角标刷新 | 未取证 卡面无右上角状态区可点 | — |
| 7 | 收尾 | PASS force-stop + HOME + bm clean -c/-d 均 success；回读包仍在（1041700/1.4.17），ps 计数 0 | 7-cleanup 回显 / 7-post-clean-bmdump.txt |

## hilog（sceneboard 卡片链路）
`hilog-form.txt`：FormManagerView / FormEditView close、`PhoneLayoutRulesControllers --> calculateForm phone start, sizeInfo: 50, 34.67, 25.62, 0` —— 系统侧卡片布局添加成功；无 XDownload FormExtension 拉取日志（App 被 force-stop，引擎未连接，卡片降级显示属预期）。

## 待修/待查
1. 卡片点击未跳转 App（引擎未连接态下点击无响应）——需查 SpeedCardAbility/EntryAbility 的 want 与卡片 onClick 是否在未连接态被短路。
2. 卡片"数据"只出状态文案，未见速度/任务数——需引擎连接态下复验（需 App 运行+有任务）。

HARMONY-CARD=PARTIAL
