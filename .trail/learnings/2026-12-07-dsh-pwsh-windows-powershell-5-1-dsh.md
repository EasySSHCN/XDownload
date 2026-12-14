---
title: DSH pwsh 工具实际宿主是 Windows PowerShell 5.1；gofmt 会改写 doc comment 里的连续单引号
author: DSH
date: 2026-12-07
branch: main
id: l-aa1ef1bb
scope: repo
status: active
src: agent
---

## Decided
1. DSH 的 `pwsh` 工具在本机实际由 `C:\WINDOWS\System32\WindowsPowerShell\v1.0\powershell.exe`（5.1 Desktop）执行，PATH 上没有 pwsh 7。新写 `.ps1` 要按 5.1 兼容：不要用 .NET Core 独有 API（如 `ProcessStartInfo.ArgumentList`，改手工 `Quote-Arg` 拼 `Arguments`），且含中文的脚本必须带 UTF-8 BOM。已按此落地 `scripts/xd-tools-json-e2e.ps1`（真实进程 7 组断言，5.1 实跑 PASS）。
2. `gofmt` 会把 doc comment 里的 `''` 改写成智能引号 `”`，反引号 code span 也挡不住。注释里不要出现连续两个单引号——改写成"两个单引号"等文字描述（`internal/mcp/resolve.go#parseFilename` 已中招后改写）。

## Tried and ruled out
- e2e 脚本里用 `psi.ArgumentList.Add()`：.NET Framework 没有该属性，5.1 直接失败。
- 脚本里写 `filename*=UTF-8''...` 的 doc comment：gofmt -w 后变成 `UTF-8”...`，与代码语义不符。

## Watch out
用 edit/write 工具改过 `.ps1` 后 BOM 会丢，每次改完都要补：`[IO.File]::WriteAllText($p, (Get-Content -Raw -Encoding UTF8 $p), [Text.UTF8Encoding]::new($true))`（与既有 learning "PS1 中文脚本必须补 UTF-8 BOM" 同源，这里是它在 DSH 工具宿主为 5.1 这一事实下的补充）。
