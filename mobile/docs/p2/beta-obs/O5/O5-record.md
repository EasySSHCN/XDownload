# Beta 观测记录 O5 — EMUI provider is_pending 静默丢弃

- 来源清单：mobile/docs/p2/beta-obs-list-20261222.md
- 关联 API：API31/EMUI
- 观测方法：下载队列 pending 入库路径（已实证）
- 通过判据：队列不丢任务（壳侧补偿策略生效）

## 记录（beta 期间逐条追加，按日期倒序）

| 日期 | 用户/环境（API 级、机型） | 现象/日志路径 | 判定（过/P1/复现中） | 处置 |
|---|---|---|---|---|

## 处置纪律
- 功能级问题 → 修复+回归后才能进 Release（LEAD 降级条件原文，不许带已知 API 缺陷跳过）。
- 证据（截图/logcat/hilog 路径）留在本目录，不放设备。