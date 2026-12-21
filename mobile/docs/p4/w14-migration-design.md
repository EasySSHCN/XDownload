# W-14 迁移器设计 / 原型规划（导入格式冻结提案）

> 状态：设计冻结提案 + 合成夹具，未实现 Go 迁移器；不碰 P1 行为/契约/既有 APK。日期：2026-12-20。
> 依据：`docs/手机端重构-P0证据-签名与数据基线-20261219.md` §B、`docs/手机端重构-签名连续性方案A-执行单-20261219.md` §5、`mobile/docs/p1/p1-gaps-h03-b02.md`、LEAD 21:02 裁定 B/D/C。

## 1. 数据来源与格式（只读基线）

| 来源 | 位置/格式 | W-14 处理 |
|---|---|---|
| Android 旧本地引擎 | `filesDir/xdownload/db/tasks.json`：v2 envelope `{schemaVersion:2,rows:[TaskRow]}`；兼容 v1 裸数组；`bak1..3` 备份链；`segments` 内嵌行内；`.xd` sidecar `{magic:"XDSIDECAR1",task,export}` | 适配器读主→bak1..3；高版本/全损坏则中止并回退；仅取安全字段与可续传分段 |
| Android 旧配置 | `xdownload/config.json`（无 schemaVersion、可含 BOM）、`shared_prefs/xd-shell.xml`、`filesDir/downloads/`、`files/xdownload/downloads/` | 只迁白名单非敏感设置；文件目录仅作路径提示/已完成文件关联，原文件保留 |
| Android 凭据/日志 | `rpc.token`、任务行 `headers`/`proxy` 明文（H-03 已清）、`headers_ref`/`proxy_ref`、`xdownload.log`、`xd-shell.xml` 的 `engine_token`、`cacheDir/torrents` | 一律排除；请求头/代理口令由用户在新版重填；H-03 清理逻辑继续生效 |
| 鸿蒙旧网关壳 | `xdownload_gateway`（`gateway_url`；旧 `rpc_token` 已迁 Asset 或 `secure_fallback`）、Asset alias `cn_xdownload_mobile_rpc_token`、`xdownload_card(_ids)`、`filesDir/downloads/`；无本地引擎库 | 排除 token/Asset/卡片；下载文件保留原位或经 W-19 导出；任务列表由 W-19 经网关 RPC 导出后按统一格式导入 |
| W-19 过渡热修导出 | `<exportDir>/tasks.json`（`schema:"xdownload-legacy-export@1"`）、`manifest.json`（文件列表/大小/SHA-256/时间/版本）、可选 `files/` | **用户态导入格式冻结为 xdownload-legacy-export@1**；W-19 实现须与该 schema 对齐，改动先报 LEAD |

**冻结决定**：用户可见导入契约 = W-19 `xdownload-legacy-export@1`；Android 同签名覆盖/Beta 首启迁移使用内部只读适配器读取旧引擎 `tasks.json`（v1/v2），不新增第二套用户导入 schema；两类来源归一化为内部 `ImportTask` 后走同一条预览/逐条结果/提交管线。

## 2. 内部模型与映射（对齐 W-19）

`ImportTask {kind, urls[], name, status, totalBytes, completedBytes, savePathHint, sha256?, createdAt, segments?}`；`status` 采用旧导出语义（completed/downloading/paused/error；缺失按 paused）。到新引擎 `TaskRow` 的映射：

- 新 `id` 重新生成；`uris`=URL JSON 数组；`type` 映射 `hls`/BT，其余留空；`dir`=新版 workDir（`filesDir/downloads`）；`out` 仅取 basename，剥路径穿越（`..`/绝对路径/分隔符）；`created_at` 保留，`updated_at=now`。
- 状态：导入项默认 **paused**（不自动开始）；`downloading`/`paused` 无分段时仅作为待重新添加的链接（预览标“无断点”）；仅内部快照适配器携带合法 `segments` 且 `savePathHint` 可安全映射时保留分段以接续；`completed` 且有可校验文件时按已完成关联，否则降级为 paused 重新添加。
- 完成文件：仅当文件位于导出包 `files/`（或旧 downloads 安全根）且 size/SHA-256 匹配时关联；复制到新 workDir 用临时件+rename，**原导出目录只读保留**；缺失/摘要不符→该条标失败/重新添加，不覆盖、不静默丢。
- 设置：只迁 `downloadDir` 安全映射提示、`maxConcurrent` 等白名单数值（逐项校验范围，越界用新版默认并记录）；其余设置不迁。

## 3. 迁移流程（备份→暂存→原子提交→校验→标记）

1. **预检**：引擎/任务写盘停止；校验来源可解析、目标空间 ≥ 2×载荷+32MiB；生成 `migrationId`；已有 `state.json` 为 `migrated` 时默认跳过（重跑需显式参数）。
2. **备份**：旧数据目录（或导出目录）复制到 `filesDir/engine/migration/backups/<id>/`；逐文件写 `backup-manifest.json`（相对路径、size、SHA-256、时间）；回读逐项复算，全部匹配后才标 `backed-up`；旧数据本身保持只读。
3. **解析/归一化**：严格 UTF-8/JSON/schema 校验；排除凭据键（`headers/proxy/cookie/token/password/secret/authorization` 等递归扫描命中即该条失败）；去重/冲突判定；结果写 `preview.json`（逐条 `add|skip|fail|completed-link` + 原因）。
4. **暂存**：在 `filesDir/engine/migration/staging/<id>/` 生成新任务库候选（一次性写完整文件+fsync），不碰活动库；校验候选可重新解析、条数一致、摘要匹配。
5. **切换**：活动新库若存在先纳入备份；`rename` 暂存库到活动位置（同盘原子替换）；启动引擎读取核验任务数/ID/状态；成功写 `state.json`：`{phase:"migrated",migrationId,sourceSha256,backupManifestSha256,newStoreSha256,counts,at}` 并回读。
6. **失败回退**：任一步异常→保留来源与备份；活动库恢复为迁移前版本（无旧活动库则清空新库候选），清除/降级暂存；`state.json` 记 `phase:"failed"`（带阶段/错误码/是否已恢复）；旧数据与导出目录保持可用。崩溃后首启按 `state.json` 阶段先恢复/重试，`committing` 状态以备份哈希和活动库哈希二选一裁决。

## 4. 安全/去重/冲突边界

- **凭据不迁移**：不复制 `rpc.token`、网关 token、Asset/secure_fallback、请求头、Cookie、代理口令、签名密钥、`engine_token`、日志；不带 `headers_ref`/`proxy_ref`（跨端不通用，预览提示重填）；导出 JSON 与 manifest 做敏感键扫描，命中即整体/逐条失败。
- **去重**：同批 identity=`sha256(kind|排序后的 urls|name)` 取首条，其余 `skip-duplicate`；与新版已有任务同 identity 默认 `skip`；已完成文件冲突按新旧 SHA/大小判定，同摘要可复用，异摘要走冲突策略。
- **冲突**：同名/同 URL 已有任务按设置策略“重命名/跳过/询问”；预览页逐条展示，默认询问，不静默覆盖；文件复制只在目标不存在或用户确认覆盖时进行。
- **不自动开始**：导入完成均 paused；用户在预览勾选“导入后开始”才置队列。

## 5. 回退演练与判据（无真机，合成夹具）

- 夹具：`mobile/docs/p4/fixtures/legacy-export-sample.TEST-ONLY.json`（合成 URL/路径/摘要，不含真实凭据，模式 `xdownload-legacy-export@1`）。
- 用例 A 正常：备份清单逐文件哈希一致 → 导入 → 新库可解析、条数/ID/状态一致、`migrated` 标记回读一致；旧数据与导出目录逐字节未变。
- 用例 B 损坏：主/备份库损坏、JSON 截断、缺必需字段、敏感键注入 → 逐条/整批失败、旧库与备份哈希一致、标记为 failed/未写 migrated。
- 用例 C 空间不足：预检/暂存写失败 → 活动库未变，回退后哈希等于迁移前。
- 用例 D 中断：在 backed-up/staging/committing/verifying 各点杀进程 → 首启恢复后活动库可解析且状态明确；复核备份清单全匹配。
- 用例 E 回滚：迁移成功后执行回滚，活动库 SHA=迁移前 SHA、旧数据保留、`migrated` 标记失效/归档；旧版可读旧库。
- 通过判据：三类故障均回退且备份校验一致；逐条结果无静默丢失；`migrated` 仅在最终校验通过后出现。

## 6. 原型落点 / 下一棒

- 下一棒实现：`mobile/engine/migrate/`（Go：legacy snapshot 适配器、W-19 格式解析、backup/manifest、staging/atomic swap、state 标记、冲突/去重）+ 单测与上述 A–E 夹具；`internal/enginefacade` 启动前调用；Android host 选择器/预览 UI 与 W-19 两端导出（旧壳最小改动，走 1.x 发布链）另棒。
- 本增量仅新增：本设计 + TEST-ONLY 夹具；Go/JS 迁移实现与 P1 行为未动。
- 需 LEAD/发布侧确认：① 用户导入格式冻结为 `xdownload-legacy-export@1`；② Beta 覆盖首启内部适配器范围（仅 tasks/白名单 settings）；③ 新库/备份/标记目录命名（本稿 `filesDir/engine/migration/`）与保留策略；④ 冲突默认“询问”与完成文件复制策略；⑤ W-19 版本号/发布链排期按裁定 B 执行。
- 风险剩余：旧真机样本（P0 E-02/E-03/E-09）仍待取；BT/HLS 旧分段恢复与 SAF/公共目录映射需在实现棒和 CH-A 演练窗验证；W-19 导出格式若变更须先更新本节冻结版本。
