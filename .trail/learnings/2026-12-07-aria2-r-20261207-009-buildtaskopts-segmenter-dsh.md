---
title: aria2 任务头（R-20261207-009）：buildTaskOpts 解析期校验头名/头值并宽松丢弃；注入点唯一 segmenter.ApplyTaskHeaders
author: DSH
date: 2026-12-07
branch: main
id: l-cbb625a1
scope: repo
status: active
src: agent
touches:
  - "internal/rpc/rpc.go#buildTaskOpts"
  - "internal/core/segmenter/limiter.go#ApplyTaskHeaders"
  - "internal/core/hls/engine.go#applyTaskHeaders"
  - "internal/core/scheduler/scheduler.go#repairRange"
---

## Decided
1. `internal/rpc/rpc.go` 的 `buildTaskOpts`（aria2.addUri / xdownload.addUri 共用）对 `header` 数组项与 `user-agent`/`referer` 独立键做与 net/http 传输层同口径的校验（`golang.org/x/net/http/httpguts` 的 `ValidHeaderFieldName` / `ValidHeaderFieldValue`，x/net 已是 go.mod 直接依赖），不合法的项（头名含空格、值内含换行的头注入形态）**宽松丢弃**而不是放行；行尾换行裁剪后保留。
2. 任务级自定义头的叠加只有一个导出实现 `segmenter.ApplyTaskHeaders`（`internal/core/segmenter/limiter.go`），rpc 配额预估探测（`estimateRemoteSize`）、scheduler 坏块修复（`repairRange`）、segmenter 探测/分片全部复用；`internal/core/hls` 包内另有一份私有 `applyTaskHeaders`（清单识别 + `fetchBytes`）。调用方在叠加之后再设 `Range`/`If-Range` 即控制头优先。

为什么：非法头名/头值会让探测/分片的每个请求都在 net/http 层整体报错（`invalid header field name/value`），任务以 `probe failed on all N uri(s)` 失败、真实原因被掩盖（R-20261207-009/010 批次终审实测，变异回退后 `TestAddUriIllegalHeaderItemDroppedNotFatal` 即复现）。同一段循环此前在 rpc / scheduler / segmenter / hls×2 共 5 份拷贝。

## Tried and ruled out
- 非法头直接放行、交给 net/http 报错：错误信息被 `probe failed` 掩盖，用户无从排查。
- 各包各留一份 helper：拷贝漂移风险，已收敛。

## Watch out
- `Task.Header`（map）创建期写一次、此后只读共享，不加锁；`persist.TaskRow.Headers` 明文落盘（可含 Cookie/Authorization，与 aria2 save-session 一致），加密建议见 R-010 报告第四节 5。
- tlsfp 只作用于 TLS 握手层，不读写 HTTP 头：任务 UA 覆盖一切默认，指纹与 UA 的一致性由用户保证。
- 任务头对任务全部源生效（含 indexhub/accel 第三方镜像），是否对非同站源剥离敏感头——待 lead 决策，未改。
- 回归用例：`internal/rpc/rpc_header_test.go`（`TestBuildTaskOptsDropsIllegalHeaderNameOrValue` 等）、`internal/core/scheduler/scheduler_header_test.go`（`TestAddURIOptsHeadersOnMultiURIProbe` 闸门式断言覆盖 trusted/suggested 两个探测循环、`TestAddHLSOptsHeadersOnKeyFetch`）。新增注入点时这两处闸门测试会直接抓到漏头。
