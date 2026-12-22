# XDownload 项目规范（AGENTS.md）

> 进入本目录工作的任何会话/子代理开工前必读。项目级规范优先于工作区根 AGENTS.md。

## 真机测试执行安排（LB 2026-12-10 14:15 授权，lead 落账）

1. **已批准**：XDownload 手机版真机测试窗口已获 LB 授权，无需重复申请。
2. **窗口**：CH-A（Mate40 Pro 安卓侧）第 3 棒进行中（13:21 起 ≤1h，14:21 到线，到期自动释放）；CH-B（Mate60 Pro 鸿蒙侧）**16:06 起 ≤1h**（等 EasySSH 的 CH-B 释放）。开工前先读《工作区根/真机通道监管.md》占用表确认上一棒已释放（有释放行再开）。
3. **通道命令**：CH-A `adb -s 192.168.200.161:5555`；CH-B **端口会变**，以 `hdc list targets` 实测为准（2026-12-12 为 `192.168.200.218:35457`；38735/38847 均已失效）。**设备锁屏时 `aa start` 报 `10106102 The device screen is locked`，且顶部遮挡会触发防误触，UI 自动化全阻断**——真机窗开工前必须先请 LB 解锁并移开遮挡。
4. **执行内容**：按本项目测试文档跑真机冒烟/UI 验证（install→am start/aa start→分分辨率截图/logcat/hilog→四语言与深浅色验证），完成后把结果（通过项/问题/截图路径）写进监管台账申请区，并**立即追加 `[XDownload+HH:mm] 释放 CH-x` 行**（单通道完成立即释放，不整单拖）。
6. **真机红线（2026-12-12 新增，立即生效）**：①**禁止 `adb reverse --remove-all`**；CH-B 上 `hdc fport rm` 只能删本会话自己的端口，**禁止整表清理**（会静默破坏同机其他会话的映射）。②设备脚本每次 `input`/`uitest` 点击前**必须断言前台包名**（CH-A `dumpsys window | grep mCurrentFocus` 应为 `cn.xdownload.mobile`；CH-B 用 `dump`/`aa dump` 确认最上层是本包），不符立即中止——多会话共用真机时“独占”假设不成立（同日实证：Jmail 脚本把 EasyRDP 界面当 Jmail 点击）。③换手纪律：窗口结束/被收回后停脚本与看门狗，待 LEAD 实测设备回桌面、无测试进程后才派下一棒。
5. **红线**（LB 指令，最高优先级）：禁止手机端 APP 连接本机桌面 192.168.200.25 测试；RDP 类测试只许连 192.168.200.26:3389（RDP，账号 `xmmaster`，**口令见环境变量 `EASYRDP_TEST_WIN_PWD`——不入库、不入文档**）；出现 .25 连接尝试即违规裁撤上报。

## 纪律

- 真机通道使用遵守《真机通道监管.md》全部规则（审批制、单通道先完成先释放、写冲突纪律）。
- 测试结果不得以"连本机桌面"作为通过依据。

## 测试收尾规范（LB 永久规定，2026-12-10 14:26，每次真机测试结束必须执行）

1. **退出测试 APP 返回桌面**：Android —— `adb -s 192.168.200.161:5555 shell am force-stop <包名>`，再 `adb ... shell input keyevent KEYCODE_HOME`；鸿蒙 —— `hdc tconn 192.168.200.218:38735` 后 `hdc shell aa force-stop <bundleName>`，回桌面。
2. **清除测试数据**：Android —— `adb ... shell pm clear <包名>`；鸿蒙 —— `hdc ... shell bm clean -n <bundleName>`。
3. **保留干净的正式产品 APP 在真机上供 LB 使用**——正式产品 APP 不得卸载，只清数据；LB 打开即为首次运行状态。**测试专用包按第 5 条卸载例外**。
4. 缺任何一步视为违规，lead 巡检发现可裁撤占用并要求补做收尾。
5. **测试专用包收尾必须卸载（LB 2026-12-20 规定，最高优先）**：任何 spike / 半成品 / 测试专用包（如 `cn.xdownload.spike.android`、`cn.xdownload.mobile.dev` 等中间验证包）窗口收尾必须 `adb uninstall <包名>`（鸿蒙：`bm clean -c -d -n <bundle>` 后卸载）删除并清除数据，**不得留在桌面/留在机内**；只保留可供 LB 使用的正式产品 APP（XDownload 正式版 `cn.xdownload.mobile`）；证据留在工作区（不放设备）；后续窗口回执必须注明「已卸载测试包」。

## 测试时机门槛（LB 2026-12-10 15:18 批准，真机测试申请必须满足）

1. **构建产物定稿**：APK/HAP 体量正常、含引擎与资源（非壳包）。参考：HAP 仅 218KB 属壳包级别，不满足。
2. **无已知 P0/交互级 bug**：申请时须声明当前缺陷清单状态（如 "#toast 拦截返回键" 这类交互 bug 修完才能测）。
3. **本轮开发已收口**：工作区无大量未提交脏改动（或已明确说明待测版本范围）。
4. **不满足任一条件 → 只登记排队待里程碑，不激活通道**。满足后提交"可测里程碑声明"（含版本号/产物路径/SHA256/缺陷清单）再申请。
5. 本会话目前 47 个未提交改动（android-shell/harmony/i18n 等）须先收口（提交或明确待测范围），否则真机测试申请不批。

## 构建产物保护红线（lead 2026-12-10 15:30 据 Jmail 事件排查结论，立即生效）

1. **禁止在本仓库执行 git clean -x / -X / -fdx / -fdX**——本仓库 `.gitignore` 忽略 `releases/`、`build/`、`target/`、`desktop-inner-build/`，深度 clean 会整体删除发布归档与构建输出（不可恢复）。
2. `releases/` 为发布归档，任何情况下不得删除/清空；清理旧版本先留副本到 `releases-backup/`（工作区已有每日备份任务覆盖本目录）。
3. 构建脚本清理输出目录前必须备份或使用安全模式（先构造新目录再切换），禁止裸 `Remove-Item -Recurse` 指向产物目录。
4. 产物缺失：先按发布记录重新构建并校验 SHA，再报告 lead 记录，不得静默处理。

## 通道申请与批复的 Pull 兜底约定（lead 2026-12-10 18:20，应对会话繁忙时通知排队）

1. **开工前必查**：每次准备真机测试前，先执行 coord_status 查看自己申请的实时状态（active=已批可直接开工；pending=排队中；released=已结束），并读《真机通道监管.md》申请区自己行的批复列。
2. **不依赖提醒**：lead 的直投通知可能因你会话繁忙而排队延迟——**coord 队列与台账批复列才是权威**，看到 active 即视为已批，按批复约束开工，无需等提醒。
3. **主动释放**：完成/放弃窗口时立即 coord_release + 台账追加释放行，让下一顺位会话能及时看到。
4. **回报**：进度与阻塞写台账申请区（一行摘要），lead 每 10 分钟巡检读取。

## 申请后必须发提醒（LB 2026-12-10 18:26 批准）

提交通道申请（coord_apply 或台账登记）后，**立即**用 schedule_create 给 lead 发一条提醒（target="session:session-c9c73972-aa41-4a2c-9509-f4d4dce860fc"，一次性 rrule，现在+1分钟），内容模板：
`
【通道申请提醒】lead 请批：req-<id> / 台账行 [项目+HH:mm] / 通道 CH-x / 用途 / 预计时长 / 产物版本+SHA
`
- 提醒即时到达 lead（不等 10 分钟巡检），**不发则最长等 10 分钟**；
- lead 批复后会直投通知你（若你正忙可能在队列中——同时以 coord 状态 + 台账批复为准，见上节 Pull 兜底）。

## 测试窗口进度心跳（lead 2026-12-10 18:30，应对"黑屏卡死浪费通道"）

1. **每 5 分钟一行**：窗口内每 5 分钟在台账申请区追加一行进度（[项目+HH:mm] 进行中：<当前步骤/现象>），哪怕"卡住了"也要写（写"黑屏 P0，正在裁剪"也是进度）。
2. **判定**：连续 10 分钟无进度行 + lead 实测画面无变化 → lead 直投询问；确认卡死 → 立即 release 让位，缺陷转项目侧。
3. **自觉优先**：发现测试卡死/黑屏/P0 时**立即收尾释放**（参考 EasyRDP 2026-12-10 18:27 正确处理），不占用窗口等修复。
4. **画面静止也算信息**：若画面长时间不变（黑屏、停在启动图），立即在台账写明现象并判断 app 进程是否活着（db shell ps -A | grep <包名>），据此决定继续/放弃。

## 测试中截图自检（lead 2026-12-10 18:32，修正：EasyRDP 黑屏事件非自主发现，是 LB 询问后才发现）

1. **每个关键步骤后必须截图并存到 PC 侧**（db exec-out screencap -p > step-N.png / hdc shell snapshot_display），**并检查截图**（文件大小异常/黑屏纯色即异常）。
2. **每 2 分钟至少截一次屏**做"活性检查"：画面与上次完全相同（哈希一致）且进程在 → 立即判定疑似卡死，写入台账并决定放弃/继续。
3. **不要凭"进程活着/无 crash 日志"判断正常**——黑屏卡死时进程照样活着、日志干净（EasyRDP 2026-12-10 18:27 实证：App 进程活、画面停启动图、3389 从未建立、无 native crash）。
4. **发现卡死的处置**：立即在台账写现象（截图路径+进程状态+连接状态）→ coord_release 让位 → 缺陷转项目侧修复；不要占用窗口等修复。

## 构建链坑位（2026-12-11 真机复盘，下个会话必读）

> **⚠ 可信度原则（2026-12-11 立，本节最高判据，先于以下全部条目）**
> **归档位（`软件端/`）与构建位（`dist/`）都不能默认可信——两者都可能是重建/中间产物（实证：v1.4.3 exe 同尺寸不同字节，`dist` 为中间构建；v1.2.8 zip `软件端` 被覆盖而 `dist` 才是正本）。唯一裁决 = 与发布侧双向匹配：文件 size+sha256 必须同时匹配 (a) 已发布清单 `SHA256SUMS.txt`/`latest.json` 与 (b) 远端 Release 附件 digest（GitHub 用 API digest，Gitee 用下载复算）。两侧仅一侧匹配 → 判"来源存疑"，不得作为重传/发布源。**
> 落地：`scripts/release-evidence.ps1` 已内置该裁决（见本节第 7 条）。

1. **打 APK 前必须先重建引擎 so**：`android-shell/build-engine.ps1`（默认 `GoRepo` 曾拼成 `XDownload\XDownload` 导致 Push-Location 失败、需手传 `-GoRepo`；已修为仓库根）。引擎 so 会内嵌 `internal/webui/dist`，**只改 web/dist 不重建 so，APK 里仍是旧 WebUI**（真机曾出现版本显示 v1.4.10 的事故）。判据：装包后「我的」页版本号 = 目标版本。**so 缓存戳 preflight 已自动化（build-engine 硬失败 + release.ps1 警告）**：`build-engine.ps1` 构建完读 so 内嵌 `app.css?v=<ver>.<stamp>` 的 ver 段与 `desktop/src-tauri/tauri.conf.json` 的 `version` 比对，不一致即 `SO-STAMP=MISMATCH` + `throw`（并有 `-StampCheckOnly` 只比对不编译）；`scripts/release.ps1` 0b/9 对**已入库** so 做同一检查，陈旧只打黄字 `PREFLIGHT so-stamp=STALE` + RLog、**不阻断 exe 发布**。
2. **SAF「选择目录」按钮不要塞进路径行 flex 容器**：会溢出到可视区外（真机不可见）；应作为独立 `.srow` 插在该行之后。
3. **平台判定不要只信 `nxdPlatform`**：壳在 `onPageFinished` 注入，存在时序窗口；`isAndroid()` 需加 `window.XdShell` 能力兜底，否则依赖平台的设置项会被 `m-hide` 永久隐藏。
4. **`ACTION_SEND` 投递到已运行实例**（singleTask → onNewIntent）时，若正停在设置二级页，新建 sheet 会被压住；`nxdOpenNewTask` 需先 `closeSet()` 再 `openSheet`。
5. **`.torrent` 分享不能投裸路径**：引擎 BT 分支只认 `magnet:`，壳侧需按 bencode 的 `info` 字典算 SHA-1 生成 `magnet:?xt=urn:btih:<hex>`。
6. 真机验证收尾：**正式产品 APP 只 `pm clear`、不得 uninstall**；**测试专用包（spike/半成品/中间验证包）必须卸载**（LB 2026-12-20 规定，见「测试收尾规范」第 5 条）。
10. **跨步骤判断退出码前必须清零**：调用子进程/脚本后若捕获其退出码，判定完立即把 $LASTEXITCODE 置 0，否则上一步的失败会污染下一步的 if ($LASTEXITCODE) / Step 判定（2026-12-11 实证：3b/9 豁免放行后残留 exit=1 使 4/9 误判中止）。

7. **发布后必须跑 scripts/release-evidence.ps1 -Version <v>**：一次输出 exe/APK/so 三哈希（带 mtime）+ 官网 version.txt/main.js/latest.json + 双仓 Release + 池统计；**哈希与 mtime 一并记录，凡与历史值不一致的旧值一律标注「中间构建作废」**（今天两次哈希错位均源于此）。
   - **（2026-12-11 21:5x 增强）脚本现含四段硬化检查**：`[清单校验]`（`dist\v<v>\SHA256SUMS.txt` 逐文件 sha256，任一 MISMATCH/MISSING 即证据不成立）、`[rebuilt 判定]`（dist 与 软件端 同名 exe 的 size+sha 对比，**size 相同但 sha 不同 → `REBUILT?` 并打印双方 mtime/sha**）、`[BASELINE(GitHub digest)]`（取 `api.github.com/.../releases/tags/v<v>` 附件 digest 为唯一裁决：`GitHub匹配` / `不匹配（勿作重传源）` / `不可达` / `无记录`，四行覆盖 exe/sig/latest.json/SHA256SUMS）、`[OTA 一致性]`（线上 `/versions/latest.json` vs 本地 `version`/`full.sha256`/`full.size`，不一致以线上为准；线上已推进到更高版本时对历史版本只提示不判 FAIL）。
   - **终局行 `EVIDENCE=OK` / `EVIDENCE=FAIL: <原因列表>`，exit 0/1——`EVIDENCE=FAIL` 即视为发布未完成，必须处置后才能收口**；自测分支 `-SelfTest`（临时目录构造 mismatch，验证 FAIL 分支与清理，不留残留）。
   - 网络不可达时优雅降级：GitHub API → `baseline=不可达` 不作裁决，OTA → 跳过并标注，脚本不崩。
   - **（2026-12-11 22:1x 二轮加强）新增两项显式判定，读输出只看这两行即可，不必自己推**：
     1. **`rebuilt-after-release` 标记**：对 `dist\v<ver>\` 下 exe / `.sig` / `latest.json` / `SHA256SUMS.txt`，若 mtime **晚于该版本发布时刻** → 逐行打印 `⚠ rebuilt-after-release <file> mtime=<..> release=<..>`，并计数 `rebuilt-after-release=k`。发布时刻优先级：① GitHub Release `published_at`（`api.github.com/repos/EasySSHCN/XDownload/releases/tags/v<ver>`）② 线上 `versions/latest.json` 的 `pub_date`（**须版本相符**）③ 都取不到 → `release-time=unknown`，**照常标注但不判 FAIL**。含义 = 「发布之后该文件被重写/重建」；若字节仍与 GitHub digest 一致则内容无误，**但不得再用 mtime 反推哪份是正本**（v1.4.3 实证：dist mtime 更晚却是中间构建）。
     2. **`BASELINE-OK` / `NOT-BASELINE` 显式判定**：exe / `.sig` / `latest.json` / `SHA256SUMS.txt` 每件**显式**输出一行 `BASELINE-OK <file> size=… sha256=… local-sums=match|mismatch|未收录 github=match|mismatch|无记录|unreachable` 或 `NOT-BASELINE <file> reason=local-sums-mismatch,github-digest-mismatch`，并计数 `BASELINE-OK=n / NOT-BASELINE=m`。依据仍是**双向匹配**：文件 sha256 须同时匹配 GitHub 附件 digest 与 `dist\v<ver>\SHA256SUMS.txt` 记录 —— 任一侧不符即 `NOT-BASELINE` 并计入 `EVIDENCE=FAIL`（`无记录`/`unreachable` 单侧匹配只标注来源存疑，不判 FAIL）。**禁止自己按「尺寸相同/时间更新」推正本，只认 `BASELINE-OK` 那一行。**
     3. 终局行格式：`- 计数: BASELINE-OK=n / NOT-BASELINE=m / rebuilt-after-release=k` 紧跟 `EVIDENCE=OK|FAIL: <原因列表>`；`-SelfTest` 已覆盖 rebuilt-after-release 边界（mtime 早/晚、release-time 未知、文件缺失）与发布时刻优先级。
        - **（OTA-LOOP-20261211）首发豁免必须留痕、必须复验闭环**：`release.ps1` 3b/9 的放行**仅限**「失败项唯一 = 线上 OTA 未推进」（OTA 只能由 7/9 部署推进，部署前结构上不可证）；此时除 WARN 外**必须打印并 RLog 精确串 `GATE=WARN(ota-pending)`**（审计口径：`grep "GATE=WARN(ota-pending)" scripts/release-log.md`）；其余任何失败项仍 `throw`，不得放行。
        - **7b/9 发布后复验（不可豁免）**：7/9 官网部署（含 OTA 清单部署）成功后**必须重跑** `scripts/release-evidence.ps1 -Version <v>`，此时不再豁免——**必须 `EVIDENCE=OK`**，否则红字 + RLog `✗ 发布后复验失败` + `throw`，阻止 8/9 双仓发布与 9/9 回写。收口判据：发布日志须出现 `7b/9 发布后复验通过（EVIDENCE=OK）`。
        - `-SkipEvidenceGate` **同时跳过 3b/9 与 7b/9 两处证据检查**，并留痕「两处证据检查均被跳过」（应急口子，事后必须补跑 release-evidence 并归档）；**且必须配 `-SkipEvidenceReason "<理由>"`，否则 0/9 直接 `throw`**（详见下条 SKIP-REASON-20261211）；`-SkipSite` 时 7/9 未部署、线上 OTA 不会推进，7b/9 同样跳过并留痕（不误判为发布失败）。
        - 自测：`scripts/test-ota-loop.ps1`（沙盘 + 证据桩，零网络、不碰仓库 `dist/`与`软件端/`）证明三态——仅 OTA 未推进 → 3b 放行且日志含 `GATE=WARN(ota-pending)`；OTA 推进后复验非 OK → 7b `throw` 且 8/9 不执行；双 OK → 走到 9/9；终局 `OTA-LOOP-SELFTEST=OK`（同时打印 `GATE-SELFTEST=OK`）。
        - **（SKIP-REASON-20261211）跳过证据门禁必须带理由、禁止隐式绕过**：`-SkipEvidenceGate` **必须**同时给 `-SkipEvidenceReason "<非空理由>"`，否则在 0/9（任何节点执行前）立即 `throw` 并打印用法；跳过时 release-log 两处都记 `证据门禁被跳过；理由：<reason>`（grep 口径），并保留「两处证据检查均被跳过」留痕。脚本**不读任何环境变量**做放行默认值。自测断言：`scripts/test-evidence-gate.ps1` / `scripts/test-ota-loop.ps1` 的 `[F]` 用例 = 无理由跳过 → throw 且 1/9 起零执行，`[D]` 用例 = 有理由 → 放行且日志含理由。
8. **`harmony/entry/src/main/resources/rawfile/index.html` 已无引用**（`git grep "rawfile/index.html" -- harmony` 零命中），WebUI 统一由引擎内嵌 dist 提供，故于 v1.4.13/v1.4.14 提交中移除（最后一次改动该文件即 `ee00093`）；如需考古无需再 grep。
9. **入库二进制必须给出生证明**：`.so`/`.exe`/`.apk`/`.hap` 入库前必须登记 `sha256` + `size`/`mtime` + 构建来源（脚本+命令原文+环境变量+源提交），清单见仓库根 `BUILD-MANIFEST.md`（可直接 `Get-FileHash` 复算）；缺任一项不得入库，已入库缺证明的先补齐再改。口径详文见 `docs/build-provenance-20261211.md`。

11. **小组件空闲翻转需连续 2 拍确认**（v1.4.17 起）：`WidgetIdleGate` 以 `NULL_FLIP_THRESHOLD=2` 判定——单拍 `snap=null`（RPC 超时）不翻帧，连续 2 拍空快照才切「暂无活动任务」并刷新一次；真实空闲（`count==0`）仍立即刷新。**代价**：进入空闲后约 7s（2×2s 轮询 + 2×2.5s 超时）才翻帧；回退法：阈值改 1 即恢复旧语义。

13. **收尾前记录卡片页位（2026-12-12）**：`bm clean -c/-d` 可能连带清掉桌面卡片实例（实证：08:49 卡片在 `WorkSpace_1`，18:45 逐页扫描两页 `FormItem=0`）。真机收尾前**先 dump 记录卡片所在页码与 `FormItem` bounds**（如“第 2 页 `[48,813][476,1241]`”），下次窗口直接滑到该页定位，避免再把“无卡”误判成“搜不到/功能缺失”。
12. **鸿蒙真机自动化三坑（2026-12-12 CH-B 实测）**：①`uitest uiInput longClick <x> <y> 600` 第三参是 **displayId 不是时长**（传 0/600 会报 Invalid display id 或落到默认屏），长按改用 `uitest uiInput longClick <x> <y>` 或 `uinput -T -m x y x y 600`；②桌面翻页用 `swipe` 或 `dircFling 1`，**`dircFling 0` 会滑到负一屏**；③**长按桌面卡片（HarmonyOS 5）给的是「编辑桌面」菜单，不含「移除」**——移除需进编辑模式后找角标×/拖拽移除区，勿假设“长按卡心出移除”。

15. **构建链口径：移动壳 so=mobile/android/scripts/build-native.ps1；android-shell/build-engine.ps1=desktop 链，勿混用**（LEAD 2026-12-22 裁定，来源：BT 真机端到端窗 mobile/docs/p4/bt-e2e-ch-a-20261222/confirm.md 附带发现①）。Android 壳 APK 的 libxdengine.so/libxdhost.so 只由 `mobile/android/scripts/build-native.ps1` 构建（cmd/xdengine c-shared + xdhost_jni.cpp）；`android-shell/build-engine.ps1` 目标为 cmd/XDownload 桌面 main，不含 facade C ABI 面——错用会产出“能装但引擎调不通”的壳包。判据：`mobile/android/build/symbols.txt` 内 ENGINE_XD_SYMBOLS 八符号齐全 + so 内 retrigger_publish/url.probe 等标记抽验。

14. **引擎 token 单源化（R-20261212-006 已修，2026-12-13）**：历史上 portable(`<exe>\config\rpc.token`) 与非 portable(`%APPDATA%\xdownload\rpc.token`) 各写一份、内容不同 → 用 A 的 token 调 B 的实例报 `-32600 unauthorized`，且日志无法自证来源。**现行规则（代码已实现，唯一实现点 `internal/config/token.go`）**：
    - **解析优先级**：`--rpc-token` flag > `dataDir\rpc.token` > `%APPDATA%\xdownload\rpc.token`（采纳并回填 primary）> 新建 32-hex；
    - **写入**：上述任一结果都**同时写两份**，`TOKEN-MISMATCH` 时以 primary 为准收敛 mirror（日志留双方路径+前 4 位）；
    - **可观测**：启动日志固定 `token-source=<flag|file:<path>|created:<path>>`，另有 `token-file=`/`token-prefix=xxxx…`；RPC 401 响应体带 `token-source=`，日志 `RPC 401 <method> token-source=… token-file=… expect=xxxx… len=32`；
    - **排障口径**：遇 `-32600` 先 grep 启动日志 `token-source=` 与 `RPC 401` 行，比对 `token-file` 与调用方读取的那份是否同一路径；**不要再用"带 flag 起过一次"当解释**（该坑已由回写两份消除）。
    - 历史实验留档：`T1 flag=AAAA… → AAAA 200 / file a1b2… -32600`（修前）；回归用例 `internal/config/token_test.go`、`internal/rpc/rpc_401_source_test.go`。

## 会话工作纪律（本项目落地，2026-12-11 LB 下达）

1. **按《手机版 UI 设计方案》/需求池/本 AGENTS.md 推进，不因等 LEAD/通道/审批停摆**：不需真机的活（代码/构建/单测/文档/方案核对）先做；需通道的先申请再继续做别的。
2. **优先派子代理并行**：实现/测试/审计/构建/文档/调研默认分派；brief 写清目标、约束、验收判据、产物路径，要求子代理先读本项目 AGENTS.md。
3. **主会话只做调度**：拆任务、派活、收结果、决策、汇报；不开长构建占主线（LEAD 消息 1–2 分钟内可回）。
4. **与 LEAD 沟通点对点**：审批/阻塞/需决策 → `broadcast_sessions` 直投 `session-60ba8979-3a80-4db5-931e-87fc498d728f`；进度/回执 → `coord/inbox/XDownload.md`；不用定时任务代发。
5. 状态类结论当场实测（不沿用几分钟前判断）；发布后固定跑 `scripts/release-evidence.ps1`，`EVIDENCE=FAIL` 视为未完成。

## 手机端完全重构会话规矩（LB 2026-12-19 定；本会话纳入 LEAD 管理）

1. **主会话只调度**：拆任务、派子代理（并发上限 2）、收结果、决策、汇报；不开长构建/长测试占主线，保持 1–2 分钟内可回 LEAD。
2. **汇报分流**：进度/回执写 `coord/inbox/XDownload-重构.md`；仅审批/阻塞/需决策才用 `broadcast_sessions` 直投 LEAD（先读 `coord/LEAD-SESSION.md` 取最新会话 ID）。不用定时任务做常规通讯。
3. **通道**：真机走 `coord_apply` → LEAD `coord_approve`；同一项目同一时刻只占一条通道（CH-A/B/C/D）；收尾按本项目「测试收尾规范」；真机窗口只做确认，不做试错。
4. **DSH 重启纪律**：若需重启 DSH Host，先向 LEAD 提交重启申请（命令/脚本 + 参数、预计中断时长、成功判据、回滚方案）→ 只等 LEAD 通知；LEAD 挂自唤醒并亲自执行重启，LEAD 被唤醒后唤醒本会话；不得擅自重启（LB 直接指示除外）。首次回报 LEAD 时确认本条已写入。
5. **方案基线**：`docs/XDownload手机端完全重构开发与设计方案.md`（v1.1 起）、`docs/手机端重构方案评审意见-20261219.md`、`docs/手机端重构方案-修订对照表-20261219.md`、`docs/手机端重构-里程碑与P0执行计划.md`。
6. 其余遵守本文件全部红线（本机禁运行被测 Windows 端、构建产物保护、发布证据链、演示/证据口径等）。
7. **测试专用包收尾卸载（LB 2026-12-20 规定）**：spike / 半成品 / 测试专用包（`cn.xdownload.spike.android`、`cn.xdownload.mobile.dev` 等）窗口收尾必须 `adb uninstall <包名>`（鸿蒙 `bm clean -c -d -n <bundle>` 后卸载）删除并清数据，不得留桌面/留机；只保留可供 LB 使用的正式产品 APP（`cn.xdownload.mobile`）；证据留在工作区；窗口回执必须注明已卸载测试包。
