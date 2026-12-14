---
title: XDownload exe 体积归因：goja 闭包而非 MCP go-sdk
author: DSH
date: 2026-12-08
branch: main
id: l-5cdd7e74
scope: repo
status: active
src: agent
touches:
  - cmd/XDownload/extload.go
  - internal/ext/engine.go
  - internal/mcp/tools.go
  - go.mod
---

## Decided
XDownload 主程序 exe 从 v1.4.1 的 25.39 MB 涨到 v1.4.2 的 31.54 MB（+5.86 MiB），增长**全部来自 goja 扩展引擎闭包**（R-008 把 `internal/ext` 的启动装载接进 `cmd/XDownload/extload.go`）：goja 代码 +1.82 MB、dlclark/regexp2 +0.14 MB、golang.org/x/text 代码 +0.18 MB / 数据 +1.33 MB，以及连带的 runtime pclntab/funcdata +2.48 MB、类型元数据 +0.71 MB。

`internal/mcp` 与 `github.com/modelcontextprotocol/go-sdk` **不在任何 cmd 的链接闭包里**（`go list -deps ./cmd/XDownload` 不含；exe 符号零命中），对体积贡献 0 字节——给 mcp 加 build tag 隔离没有收益。R-20261207-011 据此不实施 tag 隔离；全仓也没有 `xdwithmcp` 这个 tag，`-tags xdwithmcp` 是空操作（代码符号与默认构建全等）。

体积构成（v1.4.2，PE 节）：`.text` 12.53 MiB、`.rdata` 14.67 MiB（其中 `runtime.pclntab` 9.0 MiB，无构建开关可裁）、`.data` 2.25 MiB。非标准库代码里 torrent 系（anacrolix + pion + roaring）≈3.3 MiB，goja 闭包 ≈1.9 MiB。

## Tried and ruled out
- build tag 隔离 `internal/mcp`：实测省 0 字节，不做。
- 从 go.mod 里"按需引用" go-sdk：go-sdk 本就不进链接图，无可裁对象。

## Watch out
- 需求池/报告里若写"体积增长来自 MCP go-sdk"，是错误归因，实际是 goja。
- 发布实物在仓库上一级的 `XDownload\dist\v<ver>\`，不在 git 仓库内；测基线用 `git archive <commit>` 导出后按 `scripts/build-single-portable.ps1` 的 flags 重建（含 PubKeyHex `-X`），与发布实物长度一致。flags 不一致会有 512 B 的 PE 对齐差。
- 要回到 20 MB 参考线，即便砍掉 goja 也只到 24.2 MiB，必须做产品决策（裁 BT/WebRTC 依赖、UPX、或修订参考线）。
- 扩展钩子（`RunOnResolve/RunOnDone`）目前生产侧没有调用方，只有启动时装载；一旦接线，注意 `--add` 常驻路径下首任务先于扩展装载启动。
