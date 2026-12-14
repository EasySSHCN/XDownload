---
title: scheduler 热更注入字段必须加锁；webhook 与下载后命令分两路派发且接线须无条件注入
author: DSH
date: 2026-12-07
branch: main
id: l-c26daa5e
scope: repo
status: active
src: agent
touches:
  - "internal/core/scheduler/scheduler.go#SetNotifier"
  - "internal/core/scheduler/scheduler.go#notifyTerminal"
---

## Decided
1. `internal/core/scheduler/scheduler.go` 里任何会被设置页热更的注入字段都要有专属 mutex（先例 `verifyMu`/`btCfgMu`/`limitMu`）。R-20261207 终审给 `SetNotifier`/`notifyTerminal` 加了 `notifierMu`——热更路径（`cmd/XDownload/main.go` saveConfig 段）与任务 goroutine 的终态读取并发，裸写裸读就是数据竞争。
2. `notifyTerminal` 里 webhook POST 与 `RunOnSuccessCmd` 各起一个 goroutine、失败打 `log.Printf("[webhook] …")`：webhook 端点故障时的退避重试不能拖住本地"下载后脚本"，错误也不能 `_ =` 静默丢。
3. 接线时必须**无条件** `sched.SetNotifier(webhook.New(cfg.Webhook))`：`webhook.url` 为空时 `Notify` 自身 no-op，`on_success_cmd` 独立生效；按 `URL != ""` 门控会让只配脚本的配置永不执行。

## Tried and ruled out
- 单 goroutine 串行 `Notify` 再 `RunOnSuccessCmd`：端点重试（1s/2s/4s + 每次超时）把脚本拖住十几秒以上。
- fire-and-forget 计入 `s.wg`：`Shutdown` 的 10s 窗不该等外呼重试；可靠投递属新需求（落地重发队列），当前不做。

## Watch out
`SetIndexHub`（P8，已提交）仍是同样的无锁裸写，且在热更路径被调用——未修，待 lead 定。回归线：`scheduler_webhook_test.go#TestWebhookCmdNotBlockedByNotify`；异步副作用的单测必须轮询等待（`waitForEvents`/`waitForCmds`），收到事件后立即断言另一路会有竞态窗口。
