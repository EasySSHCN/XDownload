---
title: HLS 暂停/恢复测试桩：残留 handler 与在途未消费造成的 hits 假阳性
author: DSH
date: 2026-12-08
branch: main
id: l-001dc9f6
scope: repo
status: active
src: agent
touches:
  - internal/core/hls/zz_review_probe_test.go
---

## Decided
`internal/core/hls` 里带"闸门 + hits 完整取回计数"的暂停/恢复测试（`zz_review_probe_test.go`、`engine_resume_review_test.go`）必须同时做三件事，断言"每个分片只完整取回一次（hits 全 1）"才稳定（40 轮复跑实测，高负载下必现）：
1. **轮次令牌**：每轮 `Download` 前自增 round，清单里的分片 URL 带 `?r=<round>`；服务端对过期令牌直接 404、不进闸门不计数。上一轮被取消的请求可能"字节已发出、handler 尚未启动"而迟到，只等 inflight 归零等不到它。
2. **inflight 归零等待**：取消返回后等被闸门挂起的残留 handler 全部退出（连接断开 → ctx 取消）再进下一轮；否则下一轮放行闸门时残留 handler 会把响应写给已断开的连接并计数。
3. **暂停条件覆盖本轮全部已放行分片**：只等某一片 `.done` 就取消，其余在途分片会"服务端已写完、客户端未消费"，下一轮合理重取却被计成重复取回。

## Tried and ruled out
- 只把断言收窄到 `hits[0]/[1]`（原探针做法）： hides 竞态而不是消除它，需求口径是全 1。
- handler 入口计数：暂停轮必然有 in-flight 请求被取消，"全 1"物理不可达；计数点必须在闸门放行 + `w.Write` 之后。

## Watch out
- HLS 引擎每次 `Download` 用共享 `http.DefaultTransport` 连接池，轮次之间的连接复用是正常的，不是重复请求的来源。
- 单元测试默认无 `-race`（CGO_ENABLED=0），闸门/计数状态仍要按并发安全写（atomic + mutex）。
