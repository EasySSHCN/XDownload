# 浏览器接管扩展（MV3）

将浏览器下载/链接一键转交本机 XDownload 引擎。

## 安装（开发者模式，无需打包）
1. 打开 Chrome/Edge → `chrome://extensions`（Edge: `edge://extensions`）；
2. 右上角开启 **开发者模式**；
3. 点 **加载已解压的扩展程序** → 选择本目录（`XDownload/extension/`）；
4. 点击扩展图标 → 在弹窗中确认「引擎在线 ✓」。

## 配置
1. 启动 XDownload 桌面程序；
2. 打开 `XDownload` 目录下的 `config\rpc.token`（便携版为 `core\config\rpc.token`），复制 32 位 token；
3. 扩展弹窗 → 「设置」→ 粘贴 token → 保存；
4. 可选：开启「自动接管浏览器下载」，并可按扩展名过滤（如 `zip,rar,mp4,iso`）。

## 使用
- **右键任意链接** → 「用 XDownload 下载」；
- **浏览器开始下载时**（若开启自动接管）→ 自动取消原下载并转交引擎；
- 扩展图标徽标：`✓` = 引擎在线，`!` = 引擎未响应。

## 权限说明
- `downloads`：拦截/取消浏览器原下载；
- `contextMenus`：右键菜单；
- `host_permissions (127.0.0.1)`：仅访问本机引擎 RPC；
- token 鉴权 + 引擎仅绑定 127.0.0.1，无远程暴露。
