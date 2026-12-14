# XDownload v0.2.0-beta（路线 B 桌面版）发布说明

发布日期：2026-11-27　|　通道：beta　|　许可证：MIT

## 交付物
```
C:\Users\dev\Desktop\XDownload\xdownload.exe
SHA-256 37a2292a3ee03340adc140042296cd214b56a5f35bf1fb4d52e1a2be21ce6c5f
```
单文件绿色版（17.9MB → v0.2 含 BT 后 32.9MB）：Tauri 2 壳 + Go 核心（编译期内嵌，启动自释放）。

## 相对 v0.1 的核心变更（路线 B 迁移 + M2 首批功能）
- **UI 宿主**：Go-webview2 → **Tauri 2**（原生窗口/托盘挂起问题根治，EasySSH 同栈）。
- **引擎**：Go 核心 sidecar（headless），与壳经本地 RPC/命令文件通信。
- **新增：WebSocket 实时推送**（`/ws`，500ms 快照，断线自动重连+轮询兜底）。
- **新增：BT/磁力下载**（anacrolix/torrent，DHT/LPD/PEX 默认开启，`magnet:` 直加）。
- **UI**：全中文四语言、底部状态栏（版本/版权）、保存路径系统选择器（归属窗口置顶）、
  右键打开文件/目录、标题栏即时跟随主题（150ms）、关 X 全退、双击单实例唤起。
- **托盘功能取消**（v0.2-beta 决策；环境托盘注册被压制，v0.3 评估恢复）。

## 已验证
- 单 exe 启动 → 原生窗口 + RPC + 引擎拉起全链路 ✅
- 下载/断点续传/右键打开目录/主题联动/多语言 ✅（用户桌面实测）
- 全部单测绿；`no-store` 缓存策略（UI 更新即时生效）✅

## 已知限制
- BT 客户端使 exe 增大（32.9MB > 20MB 指标）；v0.3 评估 UPX 压缩或 BT 组件按需分发。
- 双进程（壳+引擎）为路线 B 架构特性；单进程需 Rust 引擎重写（v0.3 评估）。
- 托盘取消（见上）；代码签名待 v1.0（消除 SmartScreen）。
- Win7/arm64、在线升级、SQLite 持久化、浏览器接管扩展：M3/M4 计划。

## 回滚
保留 v0.1 交付副本（`XDownload\xdownload\releases\`）即可回退。
