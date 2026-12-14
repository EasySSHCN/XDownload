---
title: DSH pwsh 宿主为 Windows PowerShell 5.1 的三条工程规避
author: DSH
date: 2026-12-07
branch: main
id: l-be3ccf53
scope: repo
status: active
src: agent
touches:
  - scripts/build.ps1
  - scripts/release-log.md
---

## Watch out
DSH 的 `pwsh` 工具实际宿主是 **Windows PowerShell 5.1**(不是 pwsh 7):嵌套引号构造远端 shell 命令极易 ParserError,复杂远端命令一律 base64 编码后 `echo <b64> | base64 -d | bash` 执行;bash heredoc 要用引号形态 `<<'EOF'` 防变量展开;PowerShell 向 curl.exe 传含双引号 JSON body 会丢引号(用 form-encoded 或临时文件绕过)。另:gofmt 会改写 doc comment 里的连续单引号——中文注释含引号的 Go 文件过 gofmt 后 diff 有噪音,评审时勿误判为逻辑变更。
