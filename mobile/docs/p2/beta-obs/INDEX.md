# Beta 期 API 差异观测归档（O1-O7）

- 来源：mobile/docs/p2/beta-obs-list-20261222.md（A-04 降级口径）
- 用法：用户报障按观测项归类进 O*/；每项记录模板见 O*-record.md；功能级问题→修复+回归后才能进 Release。

| O1 | dataSync 6h/24h 配额 | API35 | 无功能性中断即过；中断→P1 修复 | O1/O1-record.md |
| O2 | dataSync onTimeout 行为 | API35 | 降级提示可见、无崩溃 | O2/O2-record.md |
| O3 | 开机自启后 FGS 限制 | API33+ | 任务恢复或明确失败文案，无静默丢失 | O3/O3-record.md |
| O4 | POST_NOTIFICATIONS 运行时授权差异 | API33+ | degraded 横幅与设置引导生效 | O4/O4-record.md |
| O5 | EMUI provider is_pending 静默丢弃 | API31/EMUI | 队列不丢任务（壳侧补偿策略生效） | O5/O5-record.md |
| O6 | SAF 持久授权撤销 | 全 API | -2 retryable 映射+重授权引导 | O6/O6-record.md |
| O7 | fixture 响应异常（A04-4 待修） | 与 API 无关 | harness 全链 PASS | O7/O7-record.md |

## LB 手机侧换装提示（2026-12-22 beta 构建，beta-build 会话）

- **换装操作**：LB 手机直接下载安装 `https://xdownload.cn/ota/mobile/files/android/XDownload-2.0.0-beta-android-arm64.apk`（2.0.0-beta / versionCode 2000000，debug 签名，包名 `cn.xdownload.mobile.dev`——与正式包 `cn.xdownload.mobile` 不同包名，可并存，覆盖安装不冲突）。
- **数据保留口径（如实记）**：beta 包为独立包名，**不读取正式版数据，首次运行为全新状态**；beta 渠道内后续升级（同包名 + versionCode 递增）保留 beta 自身数据。
- **真机零操作**：beta-build 会话未触碰任何真机；换装与验证全部由 LB 亲手完成。
- 报障归档：按上表 O1-O7 归类写入 O*-record.md。
