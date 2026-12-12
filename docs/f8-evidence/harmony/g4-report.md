# CH-B 窗口 14:40-14:52 XDownload R-004 补验结果

- 设备 192.168.200.218:39957 ; 引擎 http://127.0.0.1:16800/ui/ (200, 34312B) ; rport tcp:16800
- 配置页 URL/Token 填入并回读一致 -> 保存并进入 -> 任务页 (g2-taskpage.jpeg / g2-taskpage.json)
- 任务页原文: 下载 / 等待 5 / 完成 3 / 暂无任务，点 ＋ 新建 ; 计费网络条 当前为计费网络，下载将消耗流量 / 仍要下载
- PC 侧小任务 aria2.addUri gid=e272ecc8275e7645 small.bin 2097152B -> status=complete, integrity sha256 verified=true, elapsed=1s
- HOME 后桌面 dump (g3-card-done.json/.jpeg): 无任何 XDownload 卡片; FormItem 仅天气 SwiperPage_FormItem_com.huawei.hmsapp.totemweather_1762590449848; 各页只有 App 图标
- 卡片补救: 长按空白 -> 编辑桌面 -> 卡片 面板已开 (g3-cardpanel.json); 面板内 搜索 [847,1388][1127,1452] 点击后无输入框/IME (g3-search.json)，窗口用尽未添加
- 判据① FAIL (无卡片可观测; 任务在引擎侧 complete)
- 判据② FAIL/未取证 (无角标可点, hilog 无 onFormEvent)
- 收尾 aa force-stop ok / HOME ok / bm clean -c -d ok / fport rm tcp:16800 -> [Empty] / 包保留 cn.xdownload.mobile / 无残留进程