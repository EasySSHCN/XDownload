---
title: HLS 续传重放：保留 .done、入账 bytesTotal、滑窗历史段回写
author: DSH
date: 2026-12-08
branch: main
id: l-e56b2c11
scope: repo
status: active
src: agent
touches:
  - "internal/core/hls/engine.go#replayAndInit"
  - "internal/core/hls/engine.go#dispatchPending"
---

## Decided
`internal/core/hls/engine.go#replayAndInit` 的续传语义（R-20261207-013 + 终审 2026-12-08）：
- 重放消费后**不删** `.done`（旧的 `os.Remove` 是多暂停下已完成分片被重取的直接原因）：每轮 `run` 以 `O_TRUNC` 重开输出，`.done` 是完成集唯一持久化载体，清理只在 VOD 成功收尾 `RemoveAll`。
- 每回写一段（含 fMP4 init 段）同步 `e.bytesTotalExpected.Add(len)`：这些字节计入 `bytesDone`，而 `dispatchPending` 对 `SeqNo <= replayed` 直接 continue 不入账，所以入账点只能在重放处，否则恢复后 `bytesTotal < bytesDone`。
- `seq < media.MediaSequence` 的 `.done` 作为"历史段"全量按序回写：直播暂停期间清单窗口滑动后，这些已录分片不在当前清单内、dispatch 永远不会再派发，不回写就丢录（R-012 改成"自 MediaSequence 起连续前缀"时引入）。历史与窗口之间留缺口时游标对齐窗口起点。

## Tried and ruled out
- 只重放 `[MediaSequence, X]` 连续前缀（R-012 做法）：滑窗直播恢复丢前半段。
- 靠 dispatch 给已重放分片补 `bytesTotal`：它对已重放分片不执行任何入账分支。

## Watch out
- 回归线在 `internal/core/hls/engine_resume_review_test.go`：续传进度口径、fMP4 init 口径、断档完成集多暂停、直播刷新多暂停、滑窗恢复。
- 历史段回写会把同名 dst 遗留临时目录里 `seq < MediaSequence` 的陈旧 `.done` 也当历史回写（临时目录无清单身份标记，既有风险扩面）。
- 直播 writer 等一个永不可得的 `.done` 时没有超时（`writerWG.Wait()` 在 60s stalled 检测之前）。
