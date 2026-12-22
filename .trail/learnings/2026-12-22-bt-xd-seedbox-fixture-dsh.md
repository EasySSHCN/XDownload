---
title: BT 真机零拨号回归根因 = xd-seedbox fixture 拒连，非引擎
author: DSH
date: 2026-12-22
branch: main
id: l-dabcbcd0
scope: repo
status: active
src: agent
touches:
  - BUILD-MANIFEST.md
---

## Decided
2026-12-22 bt-regress 排查：真机「零拨号」（so 6d492a65 窗）与 diag3「EOF 握手」的根因都是 **xd-seedbox fixture**，不是 hs2 旋钮/引擎拨号链。修复（cmd/xd-seedbox/main.go，BT-REGRESS-20261222）：①payload 给出时 `-dataDir` 缺省 = payload 所在目录（原默认临时目录导致 VerifyData 全 piece correct=false → accept 后 `rejecting accepted conn` 拒连）；②SEEDBOX_READY 前必须等 VerifyData 全部 piece 完成（120s 超时 fail）。

## Tried and ruled out
hs2 的 BTNoDHT/BTDebug 旋钮、applyDiagClientTweaks 接线、facade BT 注入——PC 生产腿同源复跑（facade TestBTProductionManagerLegViaFacade + adapter drive.mjs）证明拨号正常；seedbox err 日志 14 次 rejecting 为引擎拨号实证。

## Watch out
①真机「零拨号」是假阴性：拒连发生在 BT 握手前（accept→RST 毫秒级），netstat 12 拍与 seedbox 侧握手日志都采不到——判拨号必须用 seedbox debug 日志双证。②BUILD-MANIFEST.md 中 libxdengine.so 哈希 `…afaf…` 是笔误，正确值 `…afa2…`（6d492a65122cafa2f5d11cb02a93414a950e5dfcd65c367adb601fb540c4cb29，已改）；so 构建可复现（两次构建逐字节一致）。③PC 回环复跑用 CGO_ENABLED=0 + adapter 的 DEBUG 旋钮（-bt-no-dht）合规（外呼仅回环），引擎生产路径语义零变化。
