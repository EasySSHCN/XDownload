# Beta 观测记录 O2 — dataSync onTimeout 行为

- 来源清单：mobile/docs/p2/beta-obs-list-20261222.md
- 关联 API：API35
- 观测方法：长任务前台服务 onTimeout 触发时 UI 状态
- 通过判据：降级提示可见、无崩溃

## 记录（beta 期间逐条追加，按日期倒序）

| 日期 | 用户/环境（API 级、机型） | 现象/日志路径 | 判定（过/P1/复现中） | 处置 |
|---|---|---|---|---|

## 处置纪律
- 功能级问题 → 修复+回归后才能进 Release（LEAD 降级条件原文，不许带已知 API 缺陷跳过）。
- 证据（截图/logcat/hilog 路径）留在本目录，不放设备。