# W-13 v1 缺口清单（schema v2 评审输入）

> 日期：2026-12-20 ｜ 范围：只读核对（Go/契约/生成物/Android/工具链），未改代码/契约/生成物/Android/APK/P1 证据，未开真机、未构建。
> 依据：LEAD 2026-12-20 21:02 裁定 C（不升 v2 先列缺口）与 22:14 裁定 ①–⑤；基线：《XDownload手机端完全重构开发与设计方案》§19、`mobile/contracts/README.md` §10.2/§12。
> **本文所有条目均“不属 v1 冻结变更，待 v2 评审”；v1 保持冻结，现状行为维持原样（E_UNSUPPORTED / 字段被忽略 / 无方法），本清单为零改动提案输入。**
> LEAD 22:14 ⑤：Android 选项与 p4 cases 在 v1 内做，属另一棒，不在本清单范围。

## 逐项缺口（证据均为当前工作树只读核对）

| # | 缺口 | v1 现状与代码证据 | 期望能力 | 影响用户场景 | 当前行为 |
|---|---|---|---|---|---|
| G-01 | BT/磁力任务创建 | schema `TaskKind` 已含 `bt`/`magnet`（`engine-api.schema.json:75-78`）；facade 仅放行 http/hls，其余 kind 直接 E_UNSUPPORTED（`internal/enginefacade/tasks.go:55-60`），URL 仅 http(s)（`tasks.go:62-64`）；caps 无 bt/magnet（`internal/enginefacade/facade.go:234-242`）。Go 侧已有磁力分支 `scheduler.go:773-776`、`runBTTask` `scheduler.go:826` | `task.add` 接受 bt/magnet，元数据获取、文件选择、目录原子提交，caps 增能力位 | 新建页粘贴磁力链接、`.torrent` 分享进入新建 | `task.add` 返回 E_UNSUPPORTED（`kind bt is not enabled yet` / `only http(s) URLs are enabled`） |
| G-02 | `task.selectFiles`（文件勾选） | schema `methods` 无此方法（`engine-api.schema.json:632-678`），facade `Call` 无分支（`facade.go:461-494`）；Go 侧已实现 `SelectBTFiles`（`internal/core/scheduler/scheduler_bt_select.go:34`）与 `bt.Torrent.Files`（`internal/core/bt/select.go:151`） | 按文件索引提交勾选集合（0 起），未就绪/终态/非 BT 有明确错误 | BT 详情页勾选/取消勾选文件 | facade 走 default 返回 `E_INVALID`（unknown method），引擎已有的选择能力未暴露 |
| G-03 | BT 文件/Peer/Tracker 详情 | `TaskSummary` 无文件/Peer/Tracker 字段（`engine-api.schema.json:127-201`）；Go 侧有 `PeerStats`/`PeerSnapshot`（`internal/core/bt/bt.go:360,375`）、`Trackers`（`internal/core/bt/trackers.go:552`）、`Files`（`select.go:151`）、`Task.BTSession`（`scheduler.go:244`） | 详情返回 files/peers/trackers 及选中态、进度、来源 | 详情页文件列表、做种/下载统计、Tracker 列表 | 无字段可返回，仅 TaskSummary 核心字段 |
| G-04 | `task.update` | schema 无方法（`engine-api.schema.json:632-678`）、facade 无分支（`facade.go:461-494`）；Go 侧 `scheduler.UpdateTask` 支持改 URI/Header/Proxy（`internal/core/scheduler/scheduler_edit.go:64-98`），BT 任务返回 ErrEditBT（`scheduler_edit.go:81-83`） | 修改链接/请求头/代理/校验/限速等（按字段界定可改范围与生效方式） | 任务已建后改源、换代理、改用请求头、调限速 | `E_INVALID`（unknown method）；无字段级更新入口 |
| G-05 | `task.action` 的 `retry` 与 `task.reorder` | action 枚举仅 `pause|resume|remove`（`engine-api.schema.json:415-421`、`tasks.go:572`）；README 把 `retry`/`reorder` 列为 P4 扩展（`mobile/contracts/README.md:198`） | 失败任务原地重试；队列内调整顺序 | 失败任务一键重试；等待队列排序 | `retry`/`reorder` 返回 `E_INVALID`（action/方法不识别） |
| G-06 | FTP 任务 | `TaskKind` 枚举已含 `ftp`（`engine-api.schema.json:75-78`）；facade 非 http(s) URL → E_UNSUPPORTED（`tasks.go:62-64`），`kind=ftp` 亦 E_UNSUPPORTED（`tasks.go:58-60`） | 接入 FTP/FTPS 下载（传输层 scheduler 已具备） | 新建页粘贴 ftp:// 链接 | `E_UNSUPPORTED`（`only http(s) URLs are enabled`） |
| G-07 | 任务级限速 | `TaskAddOptions` 无 limitBps（`engine-api.schema.json:284-297`）；设置仅 `globalLimitBps`（`engine-api.schema.json:257-260`）；facade 固定 `ApplyLimits(bpsToKB(GlobalLimitBps), 0)`（`facade.go:339`、`internal/enginefacade/settings.go:360`）；scheduler 的 `ApplyLimits(globalDownKB, taskKB)`（`scheduler.go:455-457`）只有一个调度器级 taskKB，注入同一下载限速器（`scheduler.go:526`） | 每任务独立限速，与全局限速叠加取最小；任务详情展示/修改 | 单任务限速不拖慢其它任务；下载时限速、BT 限速 | 无任务级字段；只能改全局 settings.globalLimitBps（影响全部任务） |
| G-08 | 校验状态字段与专用错误码 | `TaskSummary` 无校验字段（`engine-api.schema.json:127-201`），`TaskField` 枚举无 `checksum`（`engine-api.schema.json:93-114`）；`errors.json` 18 码无校验专用码。校验已在 w13 接线，但失败统一落 `failed` + `E_INTERNAL` + `retryable=true` + detail 文本（`facade.go:745-747`、`scheduler_checksum.go:60`、`w13-engine-inc1.md` §4） | 专用校验状态字段（进度/期望值/实际值/结果）与专用错误码，UI 可区分“校验失败”与“下载失败” | 详情页展示校验中/校验通过/校验失败与期望-实际摘要；通知与错误态专用文案、正确重试语义 | 仅 `state=failed`、`error.code=E_INTERNAL`、`detail="checksum mismatch (algo): expected X got Y"` |
| G-09 | 无后缀 HLS 的类型探测 | `task.add` 只在显式 `kind=hls` 或 `.m3u8` 后缀（忽略 query）时走 HLS（`tasks.go:328`、`internal/core/hls/hls.go:70`）；`AddURI` 保持零网络请求（`scheduler.go:728` 注释），facade 无 Content-Type 探测 | 独立的 URL 类型探查能力（不在 task.add 内联网），或调用方显式 `kind=hls` | 无后缀 CDN 的 m3u8 链接；新建页自动识别类型 | 未传 `kind=hls` 的无后缀 m3u8 被当普通 HTTP 文件落盘；无探测接口（LEAD 22:14 ④：v1 不做 task.add 探测，调用方显式传 kind） |
| G-10 | `task.get include` 详情字段 | `include` 枚举已列 `files/peers/connections/segments/trackers`（`engine-api.schema.json:393-401`），但返回类型仍为 `TaskSummary`（`engine-api.schema.json:654-657`）；facade 校验选择器合法后仍只回摘要（`tasks.go:528-545`） | `TaskDetail`：按 include 返回对应详情结构（文件/Peer/连接/分片/校验/平均速度/耗时/源地址） | 详情页分片热力条、连接列表、速度/指标、校验状态、BT 文件与 Peer 面板 | include 被接受但被忽略，只返回 TaskSummary（无详情字段） |
| G-11 | BT 多文件目录提交与导出 | `E_STORAGE_COMMIT`/`E_STORAGE_EXPORT` 已在错误码表（`errors.json:52-69`、`mobile/contracts/README.md:136`），但 host ops 仅 `open_write/close_file/delete_entry/resolve_secret`（`internal/enginefacade/hostops.go:25-45`），无目录提交/导出路径 | BT 多文件任务暂存完成后原子提交到宿主目标；导出到用户目录 | BT 多文件下载到 SAF/MediaStore 目标；完成后导出 | 仅单文件 `close_file(commit)` 通路；这两个错误码暂无生产点 |
| G-12 | 私有任务 `deleteFiles` | `task.action(remove, deleteFiles=true)` 在无 host ops 时返回 E_UNSUPPORTED（`tasks.go:640-644`），私有存储目标也用同一判定 | 删除任务时同时清理私有目录已下载文件 | 列表删除任务并勾选删除文件 | 无 host ops 时 `E_UNSUPPORTED`；有 host ops 才走 `delete_entry` |
| G-13 | `events.subscribe` 契约归位 | caps 宣称 `events.subscribe`（`facade.go:240`），但 JSON 方法枚举无此方法（`engine-api.schema.json:695-709`）；事件订阅实际走 C ABI `xd_subscribe`（`cmd/xdengine/main.go:287`） | 文档/契约明确“订阅走 FFI 回调”，或补 JSON 方法定义 | 契约工具/新客户端经 JSON 通道订阅事件 | 无 JSON 方法；caps 字符串与方法枚举存在口径差 |
| G-14 | 设置分组与 BT 设置项 | `settings.get` 的 `group` 非空即 E_UNSUPPORTED（`internal/enginefacade/settings.go:259`）；`SettingKey` 仅 6 键（`engine-api.schema.json:115-126`），无做种/上传限速/DHT 等 BT 设置 | 设置分组与 BT 相关设置键（设计 §19 设置-BT） | 设置页“BT/做种/上传”分组与读写 | group 返回 E_UNSUPPORTED；BT 设置无字段可存 |

## 已具备（排除项，非缺口）

- HLS 显式 `kind=hls`、`.m3u8` 后缀、期望校验实算、headersRef/proxyRef、连接数、全局限速均已接线（`w13-engine-inc1.md` §2；`facade.go:315-332`、`scheduler.go:455`）；本轮缺口清单不再重复。
- 引擎内部已有 BT 传输/选文件/peer/tracker 采集能力（`internal/core/bt`、`internal/core/scheduler/scheduler_bt_select.go`），缺口在契约门面与详情模型，非传输层从零实现。
- 引擎 `task.get` 已拦截非法 include 选择器（`tasks.go:528-532`），缺口仅是“合法选择器无数据返回”。

## 结论建议

1. G-01～G-04、G-07、G-08、G-10、G-11 属 schema v2 主线（见 `w13-schema-v2-proposal.md`）；G-05、G-06、G-09 的接口形态同表评审；G-12～G-14 为附带发现，是否纳入 v2 由 LEAD 定夺。
2. v1 冻结不动；以上条目在评审通过前维持现行行为（E_UNSUPPORTED/字段忽略/无方法/无字段），待 v2 方案批准后按阶段实施。
