# DONE-STATE 复测（CH-B 20:35–20:47）

- 装包：`entry-default-signed.hap` size=403044 mtime=2026-12-12 20:31:02 sha256=2E63CEDAEAD8939EA45C97A939AA4B5B5DE233FFDD05859B62FADC96A4DA3FA1；`hdc install -r` → `install bundle successfully`；回读 `bm dump -n cn.xdownload.mobile` → versionName=1.4.18 / versionCode=1041800。（d1-pre-sha.txt / d1-install.txt / d1-bm.txt）
- 卡片定位：HOME 第 1 页 FormItem_cn.xdownload=0 → 左滑至第 2 页 → FormItem=6，卡片 bounds=[48,813][476,1241]，状态文本「已完成」bounds=[336,925][444,977]（d2-home1/d2-home2.json、d3-card-done-json.json）
- 任务：`aria2.addUri` gid=21aa15e43bb50847，`http://127.0.0.1:8898/small.bin`，tellStatus=complete 2097152/2097152（d3-adduri.txt / d3-tellstopped.txt）
- 判据① PASS：卡面文本 `XDownload | 已完成 | — | small.bin 100%`，截图 d3-card-done.jpeg（无「暂无活动任务」/「空闲」）
- 判据② PASS：点状态区触发 onFormEvent，`d4-after-tap.json` 仍含「已完成」+「100%」，截图 d4-badge.jpeg；hilog 原文（d4-hilog.txt / d4-hilog-done.txt）：
  - `12-12 20:37:50.706 22129 22129 I A00000/cn.xdownload.mobile:form/xdownload-card: card 1478433430 updated status=done active=0 lastDone=small.bin`
  - `12-12 20:38:43.881 22812 22812 I A00000/cn.xdownload.mobile:form/xdownload-card: onFormEvent 1478433430: {"method":"refresh","params":{"method":"refresh"},"action":"message"}`
  - `12-12 20:38:44.044 22812 22812 I ... xdownload-card: card 1478433430 updated status=done active=0 lastDone=small.bin`
- 收尾：`aa force-stop cn.xdownload.mobile` 成功 → HOME → `bm clean -n cn.xdownload.mobile -c/-d` 均 successfully → `fport rm tcp:16800 tcp:16800` 成功，8s 后 `fport ls`=[Empty]；APP 保留在机 versionName=1.4.18（d5-cleanup.txt）

DONE-STATE=PASS
