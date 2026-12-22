# Beta 观测记录 O7 — fixture 响应异常（A04-4 待修）

- 来源清单：mobile/docs/p2/beta-obs-list-20261222.md
- 关联 API：与 API 无关
- 观测方法：P1ChainHarness 修复后复测
- 通过判据：harness 全链 PASS

## 记录（beta 期间逐条追加，按日期倒序）

| 日期 | 用户/环境（API 级、机型） | 现象/日志路径 | 判定（过/P1/复现中） | 处置 |
|---|---|---|---|---|

## 处置纪律
- 功能级问题 → 修复+回归后才能进 Release（LEAD 降级条件原文，不许带已知 API 缺陷跳过）。
- 证据（截图/logcat/hilog 路径）留在本目录，不放设备。