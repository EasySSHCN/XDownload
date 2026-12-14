# 真机窗口 SOP · CH-B（HarmonyOS Mate 60 Pro）

> 版本 v1.0 / 2026-12-12 夜定稿。窗口**只做确认，不做试错**：能在 dump/fixture 上离线判定的，先写断言再申请窗口。
> 本轮对象：HAP v1.4.19（`19f74b4c…` / 402,817 B / versionCode 1041900），bundle `cn.xdownload.mobile`。

## 0. 开工前置自检（四条全过才动设备，任一不过即停）

1. **通道在线**：`hdc list targets` → 必须出现 `192.168.200.218:<port>`（端口每次可能变，以实测为准；2026-12-12 为 `192.168.200.218:35457`）。记 `$S=192.168.200.218:<port>`。
2. **无自身残留进程**：`hdc -t $S shell pidof cn.xdownload.mobile` → **期望空输出**；有 PID 说明上一棒没收尾，先 `aa force-stop` 再继续。
3. **端口只断言自身**：`hdc -t $S fport ls` → 只确认「**不含**我这次要用的 `tcp:16800`」；其他会话的映射一律不动（红线：禁止整表清理）。
4. **引擎 + 文件 token**：`netstat -ano | findstr :16800` 有 LISTENING；然后
   `$tok=(Get-Content "$env:APPDATA\XDownload\rpc.token" -Raw).Trim()`
   `curl -s -o NUL -w "%{http_code}" -X POST http://127.0.0.1:16800/jsonrpc -H "Authorization: Bearer $tok" -H "Content-Type: application/json" -d '{"jsonrpc":"2.0","id":"pre","method":"aria2.getGlobalStat","params":[]}'`
   → 必须 **200**。**只认文件 token**；不得用 `-rpc-token` flag 的值测出 200 就开工（flag 不回写文件，见踩坑 1）。

## 1. 窗口内纪律（五条）

1. **rport 窗内建、窗内删，同一执行者**：建 `hdc -t $S rport tcp:16800 tcp:16800`；收尾 `hdc -t $S rport rm tcp:16800 tcp:16800`。禁止提前建、禁止留给下一棒删。
2. **每步 dump 取坐标**：`hdc -t $S shell "uitest dumpLayout -p /data/local/tmp/l.json"` → `hdc -t $S file recv /data/local/tmp/l.json .\l.json`；用 `docs/card-final2/nodes.ps1 -File l.json -Flag click` 列可点击节点与 bounds，坐标取 bounds 中心，不凭记忆点。
3. **点击前断言前台包**：`hdc -t $S shell "hidumper -s WindowManagerService -a '-a'" | Select-String 'cn.xdownload.mobile'`，无命中立即中止（多会话共机，"独占"假设不成立）。
4. **hilog 判据贴整行原文**：`hdc -t $S shell "hilog -x" | Select-String 'card push finish'`，把整行（时间/pid/域/正文）原样写进证据；无命中须同时给命令、退出码、命中计数（0 字节文件不算证据）。
5. **每 2 分钟活性检查**：`hdc -t $S shell snapshot_display -f /data/local/tmp/s.jpeg` 拉回比 sha256；画面哈希不变且进程在 → 判疑似卡死，停手写台账并释放窗口。

## 2. 收尾三样（原文贴进证据，缺一视为未收尾）

1. `hdc -t $S fport ls` → 输出**不含 `tcp:16800`**（我的条目已删，别人的保留）。
2. `hdc -t $S shell pidof cn.xdownload.mobile` → **空**。
3. `hdc -t $S shell "bm dump -n cn.xdownload.mobile | Select-String 'versionName|versionCode'"` → 包在装（1.4.19 / 1041900），**不得卸载**。

清数据与卡片保护：`aa force-stop cn.xdownload.mobile` → HOME → `bm clean -n cn.xdownload.mobile -c` → `bm clean -n cn.xdownload.mobile -d`。
**执行 `bm clean -c/-d` 之前先 dump 记卡片页位**：找 `FormComponent`，记「第 N 页 + bounds」（如第 2 页 `[48,813][476,1241]`）——clean 会连带清掉卡片实例，不记就会把"卡被清了"误判成"无卡/功能缺失"。

## 3. 今日踩坑（各一行）

1. **`-rpc-token` 不回写 `rpc.token`**：带 flag 起过之后文件仍是旧值，再用 flag 值调 RPC 得 `-32600`；规矩=只用文件 token 自检（R-20261212-006）。
2. **提前建 rport 无人删**：设备端口残留，下一棒建不上/映射错乱；规矩=窗内建窗内删、同一执行者。
3. **卡片实例被 `bm clean -d` 清掉**：逐页扫描 `FormItem=0` 被误判"无卡"；规矩=clean 前 dump 记页位，下次直接滑到该页定位。
4. **`uitest uiInput longClick x y 600` 第三参是 displayId**，不是时长 → 报 Invalid display id 或落默认屏；长按用 `uitest uiInput longClick x y` 或 `uinput -T -m x y x y 600`。
5. **`dircFling 0` 会滑到负一屏**：桌面翻页用 `swipe` 或 `dircFling 1`。

## 4. 明日唯一待办

装 `19f74b4c…`/402,817 B HAP → `versionName=1.4.19` → 任务 complete → 卡面「已完成 / small.bin 100%」→ **hilog 整行命中 `card push finish status=done`** → 加角标后仍完成态。
取证不成则该项继续挂"未验证"，不得用 20:35 旧包旁证结项。

## 5. 窗口回执（写给台账/收件箱）

一行：`[XDownload+HH:mm] CH-B 窗：前置4条=OK / rport=窗内建删 / 判据=<整行原文> / 收尾3样=OK / 释放 CH-B`。
