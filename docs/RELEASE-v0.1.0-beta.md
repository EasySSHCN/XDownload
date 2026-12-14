# XDownload v0.1.0-beta（内测版）发布说明

发布日期：2026-11-22　|　通道：beta（内测）　|　许可证：MIT

## 交付物
| 文件 | 说明 |
|---|---|
| `xdownload-v0.1.0-beta-windows-x64.exe` | 主程序，单文件绿色版，约 7.3 MB，windowsgui 子系统（无黑色控制台窗口），内嵌应用图标与原生 Win32 托盘 |
| `xdownload-v0.1.0-beta-windows-x64.exe.sha256` | SHA-256 校验值 |

> 2026-11-22 修复更新（二进制已替换）：
> 1. GUI 子系统 + 内嵌 exe/托盘图标（双击不再弹黑色控制台）；
> 2. GUI 模式补上 HTTP 服务循环（此前浏览器访问 WebUI 挂起）；启动自动打开 WebUI；
> 3. 移除第三方托盘库，改为直写 Win32 Shell_NotifyIcon 实现——修复托盘库初始化失败时内部 goroutine 裸 panic 导致的"进程无声退出"（即"任务管理器有进程但什么都看不到"的根因）；
> 4. 托盘不可用（如非交互会话）时应用主体照常运行，托盘静默降级；
> 5. 单实例语义：端口占用时自动探测已有实例并唤起其 WebUI；运行日志写 `%APPDATA%\xdownload\xdownload.log`。
>
> 当前 SHA-256: `0f48c7a669720be82f7afb0cb947012c01f137398d9f3e42b8fbd25e841e7e22`
>
> 06:45 可观测版：日志初始化提前到 main 第一行，三级回退（%APPDATA%\xdownload → %TEMP%\xdownload → exe 同目录），
> ENTRY 行记录实际 logPath——日志必然存在于其中一处；GUI 模式所有控制台输出移除；
> 全局 panic 捕获落日志；单实例用命名互斥体。
> 注意：日志可能在 exe 同目录 `xdownload.log`（当 APPDATA 打开瞬时失败时的回退位置）。
>
> 22:57 加固版追加：全局 panic 捕获落日志（任何崩溃都会写 `%APPDATA%\xdownload\xdownload.log`）；
> 启动阶段全程日志（startup / listen / ready / browser / tray）；单实例改用命名互斥体；
> 移除 GUI 模式全部控制台输出。若双击后仍无界面，先看该日志——任何一步失败都会留痕。

## 本版包含（对照设计方案 M1 + 部分 M2/M3）
- **动态分段下载引擎**（internal/core/segmenter）：PROBE → SPLIT → TAIL 三阶段，自适应二分最慢段、4→32 连接自适应、指数退避重试（2s→300s 封顶，20 次上限）。
- **断点续传持久化**：位图每 5 秒原子落盘（tmp→rename），崩溃重启恢复非完成任务；ETag/Last-Modified 双校验，源文件变更自动拒绝续传并重新下载；`.xd` sidecar 迁移导出。
- **多源竞速**（internal/core/multiuri）：EWMA 速度评分排序，失败自动降级补源。
- **aria2 兼容 JSON-RPC**（internal/rpc）：addUri / remove / pause / unpause / tellActive / tellWaiting / tellStopped / getGlobalStat / shutdown 子集，Bearer token + `token:` 参数双鉴权，默认只绑 127.0.0.1:16800 —— AriaNg 可直管。
- **WebUI**（internal/webui，go:embed 内嵌）：任务三栏、新建对话框、实时刷新，浅色/深色/跟随系统主题（CSS token 架构，为 .xtheme 皮肤包预留）。
- **四语言 i18n**（internal/i18n）：zh-CN / zh-TW / en / ko 编译期内嵌 + locales/ 外挂合并，scripts/i18n-check.js 键集校验（CI 门禁）。
- **系统托盘**（internal/ui）：原生 Win32 实现，托盘菜单 + 实时速度 tooltip。
- **便携模式**：exe 同目录 portable.flag → 配置写本地目录；--headless 服务模式。
- **CLI**：--add / --dir / --rpc-port / --config / --version。

## 验收记录（本机实测）
- 单元测试：segmenter 分段数学/退避/续传校验、multiuri EWMA 评分、persist 往返 —— 全绿；go vet 干净；i18n 键集校验 OK。
- 端到端冒烟：headless 启动 → aria2 RPC addUri → 20MB 文件下载完成 → SHA-256 与源文件逐字节一致；WebUI `http://127.0.0.1:16800/ui/` 200；四语言 locale 均可分发。
- GUI 模式：双击 → 无控制台 → 浏览器自动打开 WebUI 正常渲染（用户实测确认）→ 托盘常驻，进程持续存活（此前托盘崩溃退出现象消除）。
- 单 exe 体积 7.3MB ≤ 20MB 指标；启动到 RPC 就绪 < 500ms。

## 已知限制（内测范围，按路线图后续版本补齐）
- BT/磁力、Metalink、嗅探、UPnP、浏览器接管扩展未含（M2 余量）。
- 在线升级全链路（差分+签名+自替换）未含（M4）。
- Win7/arm64 交叉构建、Windows 服务注册未含（M4）。
- 持久化层当前为原子 JSON（接口与 SQLite schema 对齐），SQLite 后端 M4 切换。
- RPC 为 HTTP JSON-RPC；WebSocket 推送在 M2 补齐。

## 升级与回滚
绿色单文件：直接替换 exe 即完成升级；保留旧副本即为回滚方案。
