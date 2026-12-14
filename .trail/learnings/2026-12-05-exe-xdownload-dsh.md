---
title: "产物 exe 被占用需先关 XDownload"
author: DSH
date: 2026-12-05
branch: main
id: l-b76db559
scope: repo
status: active
src: agent
touches:
  - scripts/release.ps1
---

构建/发布时产物 exe 被运行中的 XDownload 实例锁定（本机 P:\Program Files (x86)\XDownload 常驻），先关闭再打包；SHA256SUMS.txt 为全量重写非追加（scripts/release.ps1 第 3/9 步）。
