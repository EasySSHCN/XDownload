# XDownload

Windows 单 exe 多协议下载器（HTTP/HTTPS/FTP 动态分段 + 断点续传 + aria2 兼容 RPC + 内嵌 WebUI + 四语言）。

设计文档见 `docs/XDownload设计方案v2.md` 与 `docs/XDownload软件开发手册.md`。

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
pwsh scripts/build.ps1            # i18n 校验 → 单测 → 发布构建 → SHA-256
```
依赖：Go 1.25（路径可在脚本内改）。

## 许可
MIT — 见 LICENSE。
