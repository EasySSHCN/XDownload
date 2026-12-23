# T3 webhook 偶发修复 — TestNotifyFailTriggersOnErrorCmd 确定性全绿（2026-12-22）

## 根因（触发条件）
`cmd_test.go` 轮询断言为「文件一出现即断言内容」：cmd 重定向先建文件再写入，
并发跑批（-count 高频 + 多包并行）下读到未写入/未刷盘的瞬时空文件 → 立即
t.Fatalf（假阴性），与端口/句柄无关——失败语义在测试侧，非生产代码。
## 加固
判定改为「内容出现才算成功」：不匹配继续 20ms 轮询至 5s deadline，超时才失败
并携带最终产物内容；无重试注解、不改生产语义、不移除隔离。
## 复跑矩阵（go test ./internal/webhook/ -count=5，exit 0=PASS）
- Round1 9.1s  PASS exit 0
- Round2 6.6s  PASS exit 0
- Round3 11.1s PASS exit 0
- 附加：-race 轮因本机无 gcc 未执行（环境限制，非测试失败）
## 范围
仅 internal/webhook/cmd_test.go TestNotifyFailTriggersOnErrorCmd；零 commit/push。
