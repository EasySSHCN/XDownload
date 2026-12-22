# S-01 no-listen（P2 候选组合证据）关闭记录

- 记录日期：2026-12-20（Asia/Shanghai）
- 依据：LEAD 2026-12-20 21:52 / 22:01 书面确认（S-01 组合口径与候选绑定）。本记录写入 P2 交付/criteria 注释；P1 第三轮 CONDITIONAL 条件完成结论保持不变，不追溯改写。
- 范围：S-01 no-listen MUST 子项（当前 P2 候选设备侧 LISTEN 快照）。不改标 FFAE 旧窗/旧证据。

## 候选与绑定

- 受测 APK：`mobile/android/build/apk/XDownload-Mobile-P2-s01probe-debug.apk`，69,240,030 B，SHA-256 `1EB47AADDAAFFC1F589F8E15F5DF9A429B791092683E11E198C9EEE12E903C85`（debug-only 探针；listener 路径未改）。
- 脚本：`mobile/android/scripts/cha-s01-appprobe-test2.ps1`，2,053 行 / 118,141 B，SHA-256 `F3219C75D8AB4C064BC6896025C2A519E001A86EB62B21E32363285CB2D23690`；SelfTest 46/46；run.log 首行 `SCRIPT_SHA256` 与 result.json `scriptSha256` 一致；APK size/SHA 与结果一致。
- 设备/窗口：CH-A `192.168.200.161:5555`（WiFi adb，NOH-AN00/sdk31）；窗口 `req-mxvwulbf-y1rd38`（单窗一次、未重试；运行期未读 run.log/OutDir）。
- 证据目录：`mobile/docs/p1/evidence/cha-s01-appprobe-20261220-2159/`（result.json、run.log、cleanup.log、探针日志、原始 tcp/tcp6 表、ps/dumpsys、shell netns、截图等）。

## 组合判据与实测结果（全部 PASS，result=PASS / exit 0）

| 判据 | 实测 |
|---|---|
| netns 同一性（app 探针 + shell） | main PID 31862、`:engine` PID 31929 的 `/proc/self/ns/net`（app 域 `readSymbolicLink`）inode=4026532039；shell `/proc/self/ns/net`（readlink）inode=4026532039；`mainInode=engineInode=shellInode`、`equal=true` |
| app 进程 tcp/tcp6 表（shell domain 读 app PID 视图） | shell（非 run-as）读 main 与 engine 的 `/proc/<pid>/net/tcp`+`tcp6` 4/4 `ok=true`、exit 0、stderr 空；表头自适配解析 state 0A / uid |
| appUid LISTEN(tcp/tcp6)=0 | appUid=10364（=dev uid）；main：tcp rows16/appUidRows0/listen0、tcp6 rows26/appUidRows0/tcp6Listen0；engine：tcp rows16/appUidRows0/listen0、tcp6 rows25/appUidRows0/tcp6Listen0 |
| otherUid 对照（表完整性） | main otherUidRows 16(tcp)/26(tcp6)，otherUidListen 5/1；engine otherUidRows 16/25，otherUidListen 5/1（均 >0） |
| app 域直接读 `/proc/self/net/tcp*` | EACCES（SELinux 限制）；按 LEAD 裁定仅记 `infoOnly=true, gateRelevant=false`，不参与判据、不补位 |
| 服务/引擎 | engine ready 555ms；EngineService present/created（foreground=false）；engineStartService=ok |
| 汇总字段 | `gate.pass=true`、`failures=[]`、`cleanupIssues=[]`、`netns.equal=true`、`result=PASS`、`reason=s01_app_probe_passed` |

## 收尾（已核验）

- `adb uninstall cn.xdownload.mobile.dev` Success（已卸载测试包、不在机）；force-stop + HOME + pm clear 完成。
- 真实包 `cn.xdownload.mobile` 只读核验 1.4.17/vc1041700，firstInstallTime/lastUpdateTime 未变，零操作。
- `/sdcard/xd-s01-perm.xml` absent；无 fixture、无 reverse、无 xdownload 进程；前台华为桌面；`coord_release` ok；台账+inbox 已记。

## 与 FFAE 的差异与结论边界

- 与 P1 冻结候选 `FFAE2F8D…` 的差异仅在 debug-only 的 `S01NetProbe`（探针解析/采集、MainActivity debug extra、EngineService debug action 与对应单测）；监听/网络行为代码未改（无新增监听路径）。
- **不改标** FFAE 旧窗口/旧证据：P1 条件完成按第三轮 CONDITIONAL 结论保留；S-01 no-listen 该子项在 P1 阶段为 LEAD 书面接受的 DEFERRED。本记录仅按 LEAD 21:52 / 22:01 裁定，在 **P2 交付/criteria 注释**中把 S-01 子项记为 **P2 候选 `1EB47AAD…` 的组合证据 closed**。
- 若后续独立审核要求 FFAE 本体复验，由 LEAD 裁定；后续 P2/P4 设备回归应继续把 no-listen（netns 同一 + shell PID 表 appUid LISTEN=0 + otherUid 对照）列入检查矩阵。

## 关联文档

- `mobile/docs/p1/s01-appprobe-window-execution.md`（执行单）
- `mobile/docs/p1/s01-appprobe-fix.md`（脚本根因/修复）
- `mobile/docs/p1/s01-app-probe-increment.md`（探针增量与风险）
- `mobile/docs/p2/p2-android-alpha-inc1.md`、`p2-android-close-inc1.md`（P2 交付）
