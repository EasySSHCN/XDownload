---
title: release.ps1 需求池回写依赖 release-request.json
author: DSH
date: 2026-12-05
branch: main
id: l-577a9f6c
scope: repo
status: active
src: agent
touches:
  - scripts/release.ps1
  - scripts/pool-close.py
---

release.ps1 第 9/9 步的需求池回写在 release-request.json 不存在时静默跳过——发布完成后需人工执行 python scripts/pool-close.py -v <ver> -ids <id> 回写登记，否则需求池状态与发布脱节。入口规范见 reqpool 流水线。
