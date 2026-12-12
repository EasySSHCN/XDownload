# 【已被 e2/e3/e4 系列取代】

# XDownload 鸿蒙卡片 B 项（卡面数据）取证 — CH-B 08:46–08:54

设备：ALN-AL00 @ 192.168.200.218:35457（未连 .25）；包 cn.xdownload.mobile

## 步骤结果
| # | 步骤 | 结果 | 坐标 / 证据 |
|---|---|---|---|
| 1 | HOME→卡片点击拉起 | 部分：HOME PASS（No Error）；卡片不在首页，`dircFling 1` 不翻页，改用 `swipe 1000 1300 150 1300` 才到卡片页（b0-home.jpeg / b3-s1.json）；本窗改用 `aa start -a EntryAbility -b cn.xdownload.mobile`（start ability successfully） | b0-home.json(200656) / b3-card.json(97464) |
| 2 | 保存并进入 | PASS 定位+点击：按钮 `[650,1459][1125,1602]` 中心 (888,1530)；先报「地址为空，无法保存」，填 URL 后再点 → 弹通知权限 → 点「允许」`[657,1556][1156,1686]` 中心 (906,1621) → WebView 载入 `https://api.xdownload.cn/ui/` 返回 **404 Not Found (nginx)**，**未进任务页**（无任务列表/无「+」） | 按钮 dump b1-taskpage-after.json；404 页 b1-taskpage.jpeg / b1-taskpage.json |
| 3 | 建任务 | FAIL（前置不成立）：无任务页、无「+」、无 URL 输入框可 dump，任务未创建，无 b2 截图 | — |
| 4 | 卡面数据 | FAIL：卡面三项全零 —— 速度 `—`、状态 `无法连接引擎`、进度 `0.000000`（卡内文本 XDownload [80,382][282,420] / 引擎未连接 [282,375][444,427] / 0.000000 [80,569][444,580]） | b3-card.jpeg(322,033B) / b3-card.json |
| 5 | 角标刷新 | 未取证：dump 中卡右上无独立可点状态节点（无 clickable 角标），未点击 | b3-card.json |
| 6 | 收尾 | PASS：`aa force-stop` success、`bm clean -c`/`-d` success、HOME；回读 `bm dump -a` 仍见 cn.xdownload.mobile（未卸载）、`ps -ef|grep xdownload|wc -l` = 0、卡片仍在（引擎未连接） | b6-final.jpeg / b6-final.json |
| — | hilog | 301 行（含 refresh 28 行、speed_card 0 行），其中 `xdownload-eng: tellActive failed: rpc parse failed` 为引擎侧 RPC 失败 | b4-hilog.txt(59,204B) |

## 根因（本窗实测，供下一窗直接改入口）
1. `harmony/entry/src/main/ets/pages/Index.ets:1237` 的 `https://api.xdownload.cn/ui/` 只是 **placeholder（hint）**，输入框实际为空 → 不填则「地址为空，无法保存」（与 card-final2/EVIDENCE.md 第 21 行同因）。
2. 手工填入该地址后，WebView 直接 **404**（本机同 URL 亦 404）——该路径在 nginx 上无 WebUI。
3. nginx 的引擎反代是 `/gw/ → 127.0.0.1:16800`（见 website/gw-admin-console.html）。实测 `https://api.xdownload.cn/gw/ui/` 返回 **502 Bad Gateway** → 远端下载引擎进程当前未运行。
   结论：卡面数据依赖「App→网关引擎」链路，引擎 502 期间卡片只能停在「无法连接引擎 / 0.000000」，与手机侧缺陷无关。

## 建议下一窗（≤5min）
`aa start ... --ps gateway_url "https://api.xdownload.cn/gw/ui/" --ps rpc_token "<TOKEN>"` 前先确认 `/gw/ui/` 返回 200；或临时把 WebUI 指到 PC 侧 `hdc rport tcp:16800 tcp:16800` + `http://127.0.0.1:16800/ui/`（禁连 .25），任务建起后再回桌面看卡面速度。

CARD-DATA=FAIL
