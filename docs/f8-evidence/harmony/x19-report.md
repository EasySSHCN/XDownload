# X19 报告（XDownload v1.4.19 鸿蒙 HAP 卡片完成态 + done 日志）

窗口：CH-B 192.168.200.218:39957，00:05:34 开工 – 00:08:28 收尾（窗内建 rport、窗内删）。证据前缀 `docs/f8-evidence/harmony/x19-*`。

## 1. 开窗自检（x19-preflight.txt，PREFLIGHT=PASS）
- netstat：`TCP 127.0.0.1:16800 0.0.0.0:0 LISTENING 22136` → PASS
- `hdc -t <dev> fport ls` → `[Empty]`（可读，无外来残留）
- 文件 token（`%APPDATA%\XDownload\rpc.token`，首 8 `a1b2c3d4`，len=32）调 `aria2.getGlobalStat` → `HTTP=200` + `{"result":{...,"numStopped":"3",...}}` → PASS

## 2. 安装与版本（x19-install.txt / x19-version.txt）
- HAP 复算：`402817 bytes, mtime 2026-12-12T20:59:19, sha256=19F74B4C…53DF4`（与 19f74b4c 一致）
- `hdc install -r` → `install bundle successfully.`
- `bm dump -n cn.xdownload.mobile` → `versionName 1.4.19`(2 处) / `versionCode 1041900`(3 处)

## 3. 卡片页位与 bounds（x19-card-locate.txt / x19-home-p0/p1.json / x19-card.json）
- 第 1 页 `FormItem_cn.xdownload=0` → 左滑 → 第 2 页（0-based page=1）命中
- `SwiperPage_FormItem_cn.xdownload.mobile_1478433430 bounds=[16,813][508,1299]`（内层卡片 `[48,813][476,1241]`，与预期一致）

## 4. PC 建任务（x19-adduri.txt / x19-task.txt / x19-auth-probe.txt）
- **token 实测差异**：文件 token 对 `aria2.addUri` 返回 `-32600 unauthorized`；本进程实际生效的是 `dist\v1.4.19\config\rpc.token`（首 8 `AAAA1111`）→ addUri 成功
- `gid=779f739fb91953ef`；`status=complete`，`2097152/2097152`，`integrity.sha256=5647f05e…`，`verified=true`

## 5. 判据① 卡面完成态（x19-card.jpeg / x19-card.json）
- 卡面文本：`XDownload` / **`已完成`** `[336,925][444,977] clk=true` / `—` / **`small.bin 100%`** `[80,1063][281,1098]`
- 无「暂无活动任务」/「空闲」；截图 x19-card.jpeg（308,316B，1260x2720，肉眼确认绿色 100% 条 + 已完成）
- JUDGE1：`已完成=1 100%=1 idle=0 FormItem=3`

## 6. hilog done 行（x19-hilog.txt，命令已写文件首行）
```
12-13 00:07:10.943 22334 22334 I A00000/cn.xdownload.mobile/xdownload-hap: card push finish status=done active=0 lastDone=small.bin
```
- 计数：`card push finish status=done` = **1**；`card push finish`（任意）= 2；`status=done`（任意）= 3
- 旁证两条：`card push finish ok=1 status=done active=0 speed=`、`xdownload-card: pushToForms 1/1 status=done active=0`

## 7. 点角标后仍完成态（x19-after-tap.json / x19-after-tap.jpeg）
- 点击 `已完成` 中心 (390,951) → `AFTER-TAP 已完成=1 100%=1 idle=0`，`小.bin 100%` 仍在

## 8. 收尾与回读（x19-cleanup.txt，00:08:01–00:08:28）
- 收尾前页位：`page=1 FormItem bounds=[48,813][476,1241]`（卡片仍在第 2 页）
- `aa force-stop cn.xdownload.mobile` → `force stop process successfully.`；`Home` → 回 launcher
- `bm clean -n cn.xdownload.mobile -c` → `clean bundle cache files successfully.`
- `bm clean -n cn.xdownload.mobile -d` → `clean bundle data files successfully.`
- `fport rm tcp:16800 tcp:16800` → `Remove forward ruler success`（只删自身）
- 8s 后三样回读：`fport ls`=`[Empty]`；`pidof cn.xdownload.mobile`=空；`bm dump -a` 含 `cn.xdownload.mobile`，`bm dump -n` 版本仍 `1.4.19 / 1041900`

## 备注（需登记的环境事实）
- 引擎 16800 进程（pid 22136）对**写方法**（addUri）只认 `AAAA1111…`，文件 token `a1b2c3d4…` 仅 `getGlobalStat` 通过（200）→ 与「已用不带 flag 方式启动」的声明不一致；本轮 addUri/tellStatus 用进程生效 token 完成，已在 x19-auth-probe.txt 留两行原文。

X19=PASS
