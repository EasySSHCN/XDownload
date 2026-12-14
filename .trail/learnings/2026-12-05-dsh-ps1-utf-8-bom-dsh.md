---
title: "硬规则：DSH 会话改 PS1 中文脚本后必须补 UTF-8 BOM"
author: DSH
date: 2026-12-05
branch: main
id: l-e98ca8a5
scope: repo
status: active
src: agent
touches:
  - scripts/release.ps1
  - scripts/pool-add.ps1
---

DSH 会话的 edit 工具改 PS1 中文脚本会丢 UTF-8 BOM，PS5.1 解析直接爆炸（脚本含中文注释/字符串时）。每改完一个 .ps1 必须补 BOM：[IO.File]::WriteAllText(, (Get-Content  -Raw -Encoding UTF8), [Text.UTF8Encoding]::new(True))，或写入时就用带 BOM 的 UTF8Encoding(True)。涉及 scripts/release.ps1、pool-add.ps1 等全部中文脚本。
