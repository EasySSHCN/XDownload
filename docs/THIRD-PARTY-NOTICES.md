# 第三方组件清单与许可（THIRD-PARTY-NOTICES）

> 2026-12-13 新增（E 类 H-119/H-120，LEAD 批准）

本文件列出 XDownload 的**直接依赖**及其许可与用途。**完整依赖清单以 `go.sum` 为准**（含全部间接依赖）；全部传递依赖的许可全文已由 `tools/gen-notices.py` 从模块缓存逐字聚合到仓库根 `THIRD-PARTY-NOTICES`（当版统计：MIT ×45、BSD-3-Clause ×19、Apache-2.0 ×12、MPL-2.0 ×7、BSD-2-Clause ×3、ISC ×3），发布物应同时附带该文件。

## 1 直接依赖（取自 `go.mod` require 第一段，11 项 + 1 项功能相关 indirect）

| # | 组件 | 版本 | 许可 | 用途（代码引用位） |
|---:|---|---|---|---|
| 1 | `github.com/anacrolix/torrent` | v1.63.0 | MPL-2.0 | BT 引擎（`internal/core/bt/bt.go`、`select.go`） |
| 2 | `github.com/anacrolix/dht/v2`（`go.mod` 标 indirect，功能上直连依赖） | v2.23.1-0.20260525063928-ec3a9bd99456 | MPL-2.0 | DHT/peer 发现；`go list -deps ./cmd/XDownload` 闭包内命中 `anacrolix/dht/v2/*` |
| 3 | `github.com/anacrolix/log` | v0.17.1-0.20251118025802-918f1157b7bb | MPL-2.0 | torrent/DHT 日志适配（`internal/core/natp/natp.go`） |
| 4 | `github.com/anacrolix/upnp` | v0.1.4 | MPL-2.0 | NAT 端口映射（`internal/core/natp/natp.go`） |
| 5 | `github.com/dop251/goja` | v0.0.0-20260106131823-651366fbe6e3 | MIT | JS 扩展运行时（`internal/ext/engine.go`、`fetch.go`） |
| 6 | `github.com/gorilla/websocket` | v1.5.3 | BSD-2-Clause | RPC WebSocket 推送（`internal/rpc/ws.go`） |
| 7 | `github.com/jchv/go-webview2` | v0.0.0-20260205173254-56598839c808 | MIT | Windows 桌面 WebView2 壳（`internal/ui/webview_windows.go`） |
| 8 | `github.com/modelcontextprotocol/go-sdk` | v1.7.0 | Apache-2.0 | MCP Server（`internal/mcp/mcp.go`、`tools.go`） |
| 9 | `github.com/refraction-networking/utls` | v1.8.2 | BSD-3-Clause | TLS 指纹伪装（`internal/core/tlsfp/dial.go`、`router.go`、`tlsfp.go`） |
| 10 | `golang.org/x/net` | v0.60.0 | BSD-3-Clause | `http2`/`idna`/`proxy`/`publicsuffix`/`httpguts`（`internal/core/tlsfp`、`internal/rpc`、`internal/ext` 等） |
| 11 | `golang.org/x/sys` | v0.48.0 | BSD-3-Clause | Windows 注册表与系统调用、`unix` syscall（`cmd/XDownload/*_windows.go`、`internal/ui/*.go`、`internal/rpc/platform_*`） |
| 12 | `golang.org/x/time` | v0.15.0 | BSD-3-Clause | `rate` 限速器（`internal/core/limit/limit.go`、`internal/core/bt/bt.go`） |

**许可判定依据**：仓库根 `THIRD-PARTY-NOTICES` 由 `tools/gen-notices.py` 按「`GOMODCACHE/<module>@<version>/LICENSE` 原文逐字读取 + Apache-2.0/MPL-2.0/ISC/MIT/BSD-3/BSD-2 特征匹配」生成，可用 `python tools/gen-notices.py --check` 复算；上表许可全部有该文件对应行，**无 `待核` 项**。

## 2 需要留意的许可义务

| 许可 | 组件 | 义务要点 |
|---|---|---|
| MPL-2.0 | `anacrolix/torrent`、`anacrolix/dht`、`anacrolix/log`、`anacrolix/upnp` | 文件级弱 copyleft：**保留版权与许可声明**；仅当修改这些库的**源文件**时才需公开被修改文件的源码；以「未修改」静态链接进单 exe/HAP 不触发整程序开源义务 |
| Apache-2.0 | `modelcontextprotocol/go-sdk` | 保留版权/许可声明与上游 `NOTICE`（若提供）；修改文件需标注变更；含专利授权与防御性终止条款 |
| BSD-3-Clause | `golang.org/x/*`、`utls` | 保留版权声明、三条款与免责声明；**不得用作者名义背书**；`golang.org/x/*` 另附 `PATENTS`（额外专利授权，非许可条件） |
| BSD-2-Clause | `gorilla/websocket` | 保留版权声明与免责声明 |
| MIT | `dop251/goja`、`jchv/go-webview2` | 保留版权与许可声明 |

## 3 项目口径（不可协商）

1. **MPL-2.0 允许引入**（R-20261207 裁决）：MPL-2.0 属文件级弱 copyleft，不在《XDownload 软件开发手册》§10 的禁令内；未修改静态链接无整程序开源义务，义务仅为保留声明 + 上游源码可得。裁决依据：`docs/dev/R-20261207-终审报告.md` §①（含 LICENSE §1.10/§3.3/§3.4/§5.2 原文核对）。
2. **禁止 GPL / AGPL 依赖**：《XDownload 软件开发手册》§10 红线；本仓库为 MIT，引入 GPL/AGPL 会造成整程序传染。参考实现（如 GPL/AGPL 的同类下载器）只学设计与参数，**不搬代码**。

## 4 维护方式

- 依赖变更（改 `go.mod`/`go.sum`）后必须重跑 `python tools/gen-notices.py` 刷新仓库根 `THIRD-PARTY-NOTICES`，并用 `--check` 验证可复现（无时间戳，同输入同字节）。
- 本文件随直接依赖增删同步更新；新增依赖须先核许可（判断不了写 `待核`，不得臆造），命中 §3 第 2 条者不得引入。
- 商标与品牌使用另见 `docs/TRADEMARK.md`；本项目自身代码许可见仓库根 `LICENSE`（MIT）。
