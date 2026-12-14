# XDownload

Windows 单 exe 多协议下载器（HTTP/HTTPS 动态分段（FTP 规划中） + 断点续传 + aria2 兼容 RPC + 内嵌 WebUI + 四语言）。

设计文档见 `docs/XDownload设计方案v2.md` 与 `docs/XDownload软件开发手册.md`。

- **RPC token 与 portable（v1.4.20 起单源化）**：portable 版写 `dist\v<ver>\config\rpc.token`，非 portable 写 `%APPDATA%\XDownload\rpc.token` —— **两份内容自动保持一致**：首次生成、`--rpc-token` 注入、两份不一致（以 portable 那份为准并收敛另一份）都会同时写两边。启动日志固定有一行 `token-source=<flag|file:<路径>|created:<路径>>`，401 响应体也带 `token-source=`，日志再补 `token-file=` 与 token 前 4 位。脚本/自动化仍建议读 `config\rpc.token`（portable）或 `%APPDATA%` 那份，两者等价；若被手改成不一致，重启一次即自动收敛（日志出现 `TOKEN-MISMATCH … action=converge-to-primary`）。

## 快速开始
```
xdownload.exe                     # GUI 模式（托盘 + WebUI 自动打开）
xdownload.exe --headless          # 服务模式（纯 RPC + WebUI，无托盘）
xdownload.exe --add <url>         # 添加任务
xdownload.exe --portable          # 便携模式（配置写 exe 同目录 config/）
```
WebUI: `http://127.0.0.1:16800/ui/?token=<rpc.token 内容>`
RPC:   `http://127.0.0.1:16800/jsonrpc`（aria2 兼容子集，Bearer token）

## 构建
```
pwsh scripts/build-single-portable.ps1 -Version 1.4.11   # 单进程便携版构建（含 i18n 校验与单测；-SkipTests 可跳过）
```
依赖：Go 1.25（路径可在脚本内改）。

## 许可
MIT — 见 LICENSE。

## 当前版本 v1.4.19（2026-12-12）
- 鸿蒙卡片「已完成」完成态（R-20261212-005）：活动任务清零时再查 `aria2.tellStopped`，取最近一条 `complete` 作为 `lastDone` → 卡面显示「已完成 / 任务名 / 100% / 速度 —」；查不到才回落「空闲」。`tellStopped` 与 App 推送两侧共用唯一构造点 `donePayload()`，完成边沿推 done 帧且至少停留 30s；四语 `statusDone` 词条随包
- 鸿蒙动态卡片（form_config isDynamic=true + updateDuration=1/30min 周期刷新，router 点按直达拉起 App）
- 卡片实时推送（App 侧引擎轮询 tick 内 ≥5s 节流 updateForm：速度变化/完成/空闲三类事件即时上卡）+ 点卡直达任务页（hilog 取证 from=speed_card）
- **B 项进展**：R-20261212-003（卡面数据）已验证：CH-B 13:10-13:18 卡面实测「下载中 / big2 (2).bin 37% / 37.000000」；**速度字段未取证**（采样 0 B/s，泵源中途被杀）；**角标刷新未取证** → 另立 R-20261212-004 待验证
- 鸿蒙触觉反馈（@ohos.vibrator 桥 + VIBRATE 权限，设置开关与 Android 同语义、同落盘键，无马达设备静默降级）
- 小组件空闲抖动修复（活动态需连续 2 拍确认才翻转，消除引擎 RPC 单次超时导致的约 6s 假空闲闪烁）
- 桌面小组件（Android AppWidget 4 项数据 5s 节流直推 / 鸿蒙 2x2 卡片三重刷新，点击直达任务页）——**需用户手动添加到桌面**；自动化环境无法放置，出数/直达待真机补验（R-20261212-002，状态=待验证），不作通过结论
- 触觉反馈开关（新建、暂停/继续、删除、错误四类操作，可整体关闭）
- BT 文件选择（手机端详情页勾选，进度按已选文件统计）
- 桌面任务编辑（链接/请求头/任务级代理，可清除代理）
- 全局 net.proxy 真正生效（http/https/socks5）
- 直播录制：AES-128 加密、fMP4（EXT-X-MAP）、同注册域跨主机 CDN
- 手机 M3/M4：仅 WiFi、分享接收、常驻通知、SAF 目录、剪贴板提示、开机自启、电量/存储守护
- 鸿蒙：计费网络监听 + 进度/完成通知 + 四语言扩键

## 删库重发声明（2026-12-14）

本仓库于 2026-12-14 删除重建（Gitee easyssh/XDownload 与 GitHub EasySSHCN/XDownload 同步执行），以单次提交重发全部源码。原因：历史提交中曾含内部测试环境信息。旧 tag v1.4.15–v1.4.19 与旧 Release 附件不再重发；自 v1.4.20 起以全新干净历史发布。
