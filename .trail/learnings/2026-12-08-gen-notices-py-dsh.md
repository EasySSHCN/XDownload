---
title: gen-notices.py 的三个平台/行尾陷阱
author: DSH
date: 2026-12-08
branch: main
id: l-15c165cc
scope: repo
status: active
src: agent
touches:
  - THIRD-PARTY-NOTICES
---

## Decided
`tools/gen-notices.py`（THIRD-PARTY-NOTICES 确定性生成器）在 R-20261207-011 终审时按以下口径加固，后续改动请保持：

1. **闭包取多平台并集**：`go list -deps ./...` 的包集合随 GOOS/GOARCH 变化（windows 89 个模块；linux/darwin/android 87 个，少 `github.com/jchv/go-webview2` 与 `github.com/jchv/go-winloader`）。按 `CLOSURE_TARGETS`（7 个目标）逐目标收集后取并集，输出才与执行宿主无关。新增 `run_go(..., target)` 参数，未给 target 时清除调用方的 GOOS/GOARCH/GOFLAGS，并强制 CGO_ENABLED=0。
2. **比对按 LF 规范化**：本仓库 `core.autocrlf=true`，重新检出的文件是 CRLF；`--check/--diff/--audit` 通过 `read_existing()` 先把 `\r\n` 归一成 `\n` 再比，仅行尾不同时 `--check` 仍退出 0 并说明。直接逐字节比会让 CI/同事机器上的幂等自检误报。
3. **转义规则同 Go**：模块缓存目录名用 `escape_string()`（仅 ASCII 大写字母 → `!`+小写，路径与版本都转义），与 `golang.org/x/mod` 的 `module.EscapePath/EscapeVersion` 逐字一致（见 GOROOT `src/cmd/vendor/golang.org/x/mod/module/module.go` 的 `escapeString`）。自创 hex 转义或漏转义版本号会把模块目录算错。

另外 `render()` 内部自己按 casefold 排序，不依赖调用方先排序。

## Tried and ruled out
- 生成器原先的 `escape_module_path`（对 `:` 等做 `!xx` hex 转义、版本不转义）：与 Go 不一致，已替换。
- 头部声明"`-` 版权行 = 许可文件或源码头都没有版权行"：生成器根本不读源码头（logr/stdr 源码头有版权行），措辞已更正。

## Watch out
- 回归线在 `tools/gen-notices_test.py`（15 例，含一项需要 go 工具链的集成测试：清单内每个模块都能在模块缓存里按转义规则找到目录）。改生成器后跑它 + `python tools/gen-notices.py --check`。
- 在 PowerShell 里用 `>` 重定向 `--stdout` 会被转码，不能用来做逐字节比对；要用 `cmd /c "... --stdout > file"`。
- 若未来 mcp 被接线进主程序或引入 build tag 隔离，闭包口径（`./...` 全量 vs 实际链接图）需要重新确认。
