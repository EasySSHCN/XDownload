# Beta 期 API 差异观测清单（LEAD 2026-12-22 16:1x 判据①降级口径附属件）

- 来源：A-04 复验窗 mobile/docs/p2/a04-reverify-ch-a-20261222/confirm.md（A-04=STILL-DEFERRED，卡点=设备 API 覆盖）。
- 降级口径：在库设备最大覆盖（CH-A API31/EMUI）+ 剩余 API 差异列入 beta 期观测；beta 期间发现 API 级问题→修复后再 Release（不许带已知 API 缺陷跳过）。

## 观测项（beta 真实使用期间）
| # | 差异 | 关联 API | 观测方法 | 判据 |
|---|---|---|---|---|
| O1 | dataSync 6h/24h 配额 | API35 | 用户长任务（>6h）下载场景收集 `quota exceeded` 反馈/日志 | 无功能性中断即过；中断→P1 修复 |
| O2 | dataSync onTimeout 行为 | API35 | 长任务前台服务 onTimeout 触发时 UI 状态 | 降级提示可见、无崩溃 |
| O3 | 开机自启后 FGS 限制 | API33+ | 重启后开机续传场景 | 任务恢复或明确失败文案，无静默丢失 |
| O4 | POST_NOTIFICATIONS 运行时授权差异 | API33+ | 首启通知权限拒绝/授予两路径 | degraded 横幅与设置引导生效 |
| O5 | EMUI provider is_pending 静默丢弃 | API31/EMUI（已实证） | 下载队列 pending 入库路径 | 队列不丢任务（壳侧补偿策略生效） |
| O6 | SAF 持久授权撤销 | 全 API | 系统设置撤销授权后下载到该目录 | -2 retryable 映射+重授权引导 |
| O7 | fixture 响应异常（A04-4 待修） | 与 API 无关 | P1ChainHarness 修复后复测 | harness 全链 PASS |

## 处置纪律
- beta 用户报障按 O1-O7 分类归档到 mobile/docs/p2/beta-obs/；
- 任一项出现功能级问题 → 修复+回归后才能进 Release（LEAD 降级条件原文）。
