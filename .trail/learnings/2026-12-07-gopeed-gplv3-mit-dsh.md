---
title: "gopeed 调研:GPLv3 红线与 MIT 组件白名单结论"
author: DSH
date: 2026-12-07
branch: main
id: l-120ead9f
scope: repo
status: active
src: agent
touches:
  - internal/rpc/rpc.go
---

## Decided
gopeed(GopeedLab/gopeed, GPLv3)调研结论,方案全文 docs/gopeed机制调研与XDownload融合方案.md(R-20261207 系列 7 条入池草稿)。

1. **GPL 红线**:gopeed 本体 GPLv3 → 零代码移植,只借鉴机制/API 形状/协议行为(同 GD 清单 §0 范式)。
2. **可引入(MIT)**:`monkeyWie/goed2k`(eD2k)——反转 R-20261205-014"远期自研"为"MIT 库引入";`dop251/goja`(JS 扩展引擎);`modelcontextprotocol/go-sdk`(MCP 官方 SDK);`tetratelabs/wazero`(Apache-2.0)。
3. **禁入(GPL)**:`gruf/go-ffmpreg`(FFmpeg WASM blob 为 GPLv3 构建)——音视频合流改走 yt-dlp 外部进程(并入 R-20261205-015)。
4. **插件体系(对应 internal/ext 未来包,R-20261205-017 远期评估)**:gopeed 的 goja 单运行时+四钩子+match 激活+声明式 setting 是最佳参照,证据 pkg/download/extension.go(A 级图谱证据)。
5. XDownload 优势保持项(gopeed 无对应):internal/core/tlsfp、internal/core/multiuri P2SP、internal/core/natp UPnP、internal/rpc aria2 兼容。

## Watch out
- 行号引用基于 2026-12-07 gopeed@main 快照(tmp\oss-study\gopeed,临时区可能清理,重查需重新 clone+trail build)。
- mholt/archives、bodgit/sevenzip 引入前必须复核 LICENSE(R-20261207-005 前置条件)。
