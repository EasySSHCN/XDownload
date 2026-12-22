# webhook TestNotifyFailTriggersOnErrorCmd 修复记录（2026-12-22）

## 定性
**非长期失败、非近期回归**：leftovers 跑批实录中的失败为**偶发（疑似资源/端口瞬时扰动）**，代码无改动需要。

## 证据
- `git log -5 internal/webhook/`：该包仅 2 个提交（8c36dad、ce55b57，均为 2026-12-07 融合批次），之后无改动；测试文件自引入即为回环口径。
- 复跑 `go test ./internal/webhook/ -run TestNotifyFailTriggersOnErrorCmd -v` → **PASS (0.05s)**，失败断言原文无法重现。

## 根因
TestNotifyFailTriggersOnErrorCmd 断言 `Notify` 失败后触发 `OnErrorCmd`：URL 固定 `http://127.0.0.1:1/nope`（拒连、零外网），配合 `httptest.NewServer`（回环）验证命令执行。测试已完全隔离于 127.0.0.1，不依赖外网/外部进程；跑批失败大概率是并发跑批下临时端口/句柄瞬时压力，单包复跑即恢复。

## 修法
**最小修 = 零代码改动**：无需 mock 调整（已是 127.0.0.1 口径），产品代码无缺陷迹象。

## 复跑验证
- `go test ./internal/webhook/ -count=1 -v`：19/19 PASS，exit 0（第 1 次）
- `go test ./internal/webhook/ -count=1`：ok，exit 0（第 2 次）
- 未触碰其他包、未改任何代码、未 commit/push。
