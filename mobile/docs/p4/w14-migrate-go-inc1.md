# W-14 第一增量：Go 迁移器（xdownload-legacy-export@1）

> 日期：2026-12-20 ｜ 非真机、仅 Go 包与单测 ｜ 冻结面未动：契约 v1、Android 源码、P1 criteria/evidence/证据、既有 APK、主清单、既有 cha-* 脚本。
> 依据：`mobile/docs/p4/w14-migration-design.md`、P0 数据基线、`mobile/docs/p1/p1-gaps-h03-b02.md`、LEAD 2026-12-20 四项确认。

## 1. 落点与文件

- 实际模块根为 `XDownload/go.mod`（`module github.com/xdownload/xdownload`，`go 1.26.0`）；`mobile/engine/` 目录不存在，按现有模块布局落点为 **`XDownload/internal/migrate/`**（package `migrate`）。未改 `go.mod`/`go.sum`，无新依赖、无网络调用。
- 文件：`types.go`（383 行）、`export.go`（513）、`backup.go`（294）、`store.go`（253）、`migrate.go`（492）、`rollback.go`（135）、`migrate_test.go`（1166）。SHA-256 与行数以交付回执为准。

## 2. 公共 API

| API | 作用 |
|---|---|
| `Run(Options) (*Result, error)` | 校验→规划→备份→预览→暂存→原子切换→校验→`migrated` 标记→备份保留清理 |
| `Rollback(RollbackOptions) (*RollbackResult, error)` | 一键回退：恢复迁移前活动库、归档旧标记、写 `rolled-back` |
| `PruneBackups(migrationDir, RetentionOptions) (*RetentionResult, error)` | 备份保留：最近 2 份或 30 天内（取较大范围），当前迁移备份受保护 |
| `ReadState(migrationDir) (*State, error)` | 读取 `state.json`（缺失返回 `os.ErrNotExist`） |
| `Identity(kind, urls, name) string` | 去重身份：`sha256(kind|排序 URL 用 \n 连接|name)` |

- `Options`：`ExportPath`、`ExportDir`（默认导出 JSON 所在目录）、`DataDir`、`MigrationDir`（默认 `DataDir/migration`）、`WorkDir`（默认 `DataDir/work`，与 `enginefacade` 默认一致）、`Conflict`（`ask` 默认/`skip`/`rename`）、`Sensitive`（`reject`）、`AllowRerun`、`RetentionCount`（2）、`RetentionDays`（30）、`Now`。
- 错误为 `*Error{Code,Stage,Entry,Detail}`；阶段 `preflight/backup/normalize/preview/staging/switch/verify/marker/prune`；错误码 `E_FORMAT/E_SCHEMA/E_SENSITIVE/E_BACKUP/E_STAGE/E_SWITCH/E_VERIFY/E_MARKER/E_CONFLICT/E_STATE/E_ALREADY_MIGRATED/E_NO_TASKS/E_ROLLBACK/E_CONFLICT_WITH_NEW_STORE` 等。`Detail` 只含键路径、阶段、哈希，不含值。

## 3. 导入格式与敏感键

- 冻结格式 `xdownload-legacy-export@1`；严格 UTF-8、无 BOM、单个 JSON 值、顶层字段白名单（`schema/exportedAt/appVersion/platform/mode/settings/tasks`）、`schema` 精确匹配、`tasks` 必填且为数组；任务字段白名单：`kind/urls/name/status/totalBytes/completedBytes/savePathHint/sha256/etag/lastModified/createdAt/updatedAt/finishedAt`；未知字段/非法类型/缺必填按条目 fail 或整批 `E_SCHEMA`。
- `kind` 允许 `http/https/hls/magnet/bittorrent`（`bt` 归一为 `bittorrent`）；`status` 允许 `completed/downloading/paused/error`，缺失按 `paused`；导入行一律 `paused`，`sourceStatus` 仅留作预览记录。`urls` 非空；http(s)/hls 要求 http(s)+host，magnet 要求 `magnet:`；`sha256` 若存在须为 64 位 hex。
- 敏感键递归扫描整份导出 JSON（键名忽略大小写与 `_`/`-`/`.`）：`headers/header/Cookie(s)/proxy*/auth/authorization/token/password/passwd/secret/credential/apiKey/headers_ref/proxy_ref/gateway_token/rpc_token/engine_token` 等；**命中任一键即整批 `E_SENSITIVE`**，发生在备份、预览、暂存、活动库写入之前；错误只列键路径。URL 含 userinfo 或敏感 query 参数（如 `token`）按条目 fail（`embedded credentials`/`sensitive query`），值不落盘、不进入活动库。
- 设置只投影白名单：`downloadDir`（必须为安全相对提示，越界/绝对/`..` 丢弃并记 issue）、`maxConcurrent`（1..64，越界用默认 5 并记 issue）；仅进入 `preview.json`/结果，本增量未写入新引擎设置文件。
- 任务归一化字段：`kind/urls/name/out/status(paused)/totalBytes/completedBytes/etag/lastModified/savePathHint/sha256/createdAt/updatedAt/finishedAt/identity`。`out` 仅取 `savePathHint`（或 `name`）的 basename，剥离 `/`、`\`、`..`、绝对路径与 Windows 保留字符。
- 完成文件：仅当导出目录存在 `files/<out>` 且为普通文件、大小（`totalBytes` 为 0 时跳过大小比较）与 SHA-256 均匹配时记录 `CompletedFileLinked=true`（`preview` 条目 `CompletedFileVerified=true`），任务仍为 `paused`；缺失/不匹配时降级 `paused` 并记 issue。**本增量不复制完成文件到 `workDir`，导出目录只读保留。**

## 4. 流程、路径与标记

- 活动库：`DataDir/db/tasks.json`（沿用既有 v2 envelope `{schemaVersion:2,rows:[...]}`，未新增引擎 schema）。工作目录：`DataDir/migration/`；`backups/<id>/source/`（导出目录逐文件副本）、`backups/<id>/backup-manifest.json`（相对路径/size/sha256/mtime，`xdownload-backup-manifest@1`）、`backups/<id>/active/tasks.json`（迁移前活动库原始字节）、`staging/<id>/tasks.json`、`preview.json`、`state.json`、`history/`。
- 流程：① 预检（严格解析+敏感扫描、已有 `migrated` 时默认跳过、活动库 v2/v1 只读解析、路径/同卷校验）→ ② 归一化/批内去重/冲突规划 → ③ 逐文件备份+清单写入+回读逐项复算（`backed-up` 语义）→ ④ 写 `preview.json` → ⑤ 活动库既有行原样保留（RawMessage）+ 新行生成候选，写入 `staging/<id>/tasks.json`（临时件+fsync+rename）并校验结构/行数/ID/全 paused/新行无敏感键 → ⑥ `os.Rename(staging → 活动库)` 原子切换（同文件系统；Windows 卷不同/跨设备失败时活动库未被替换）→ ⑦ 回读活动库复算 SHA、行数、ID、状态、结构 → ⑧ 写 `state.json`（`phase:"migrated"`、`version:"w14-inc1"`、时间、`sourceSha256`、`backupManifestSha256`、`newStoreSha256`、`previousStore*`、`workDir`、`counts`）并回读校验 → ⑨ 成功后清理旧备份（保留策略见 §6）并移除本次 staging。
- 新行字段仅：`id`（`mig-<identity 前16位>`，冲突时追加序号）、`uris`（URL JSON 数组字符串）、`state:"paused"`、`dir`（`WorkDir`）、`out`、`total`、`done`、`etag`、`last_modified`、`created_at`、`updated_at`、`type`（仅 `hls` 写 `hls`）。请求头、Cookie、代理、口令、token、`headers_ref`/`proxy_ref` 均未进入新行；既有行原样保留（H-03 清理逻辑继续生效）。
- 失败回退：任一步失败→若已切换则恢复迁移前活动库字节（校验 SHA；迁移前无活动库则移除新库并确认不存在），未切换则活动库保持原样；写 `state.json` `{phase:"failed", stage, errorCode, errorDetail, restored, ...}`；**迁移前数据、备份、导出目录保留**（不在迁移前删除旧数据）；`failed` 状态允许直接重跑。`migrated` 标记只在最终校验通过后出现。
- 成功后回退：`Rollback` 接受 `migrated` 或 `failed` 状态；优先从 `backups/<id>/active/tasks.json` 校验 `previousStoreSha256` 后原子恢复；迁移前无活动库时仅在现有活动库 SHA 等于 `newStoreSha256` 时移除（活动库已被改动则报 `E_CONFLICT_WITH_NEW_STORE` 并保持原样）；旧 `state.json` 存入 `history/state-<phase>-<id>.json`，随后写 `phase:"rolled-back"` 并回读；备份与导出目录保留。`failed` 且未切换、迁移前无活动库的回退为空操作并写 `rolled-back`。

## 5. 去重与冲突

- 批内身份重复：保留首条，后续 `skip-duplicate`（reason 含首条 index）。
- 与活动库已有任务身份相同：默认 `ask` → 该条 `conflict`，整批返回 `E_CONFLICT` / 结果 `needs-decision`，**不发生备份/暂存/切换，活动库字节不变**；`skip` → `skip-existing`（既有行保持原样）；`rename` → 新 `name="<原名> (n)"`、`out="<stem> (n)<ext>"`，重算 identity 后 `renamed` 加入，既有行保持原样。无自动覆盖路径。

## 6. LEAD 确认与保留/回退判据

- LEAD 确认已纳入：① 导入格式冻结 `xdownload-legacy-export@1`；② 迁移工作目录 `filesDir/engine/migration/`；③ 默认 `paused`、敏感键（凭据/headers/Cookie/代理口令/网关 token）排除、冲突默认“询问”；④ 保留/回退判据按下列实现并可测。
- 保留：清理**仅在 `migrated` 标记写入并回读成功后**执行；备份保留条件为“位于最新 `MinKeep=2` 份内 **或** 距 `Now` 小于 `Days=30` 天”，两个条件任一成立即保留（取较大保留范围）；本次迁移备份 `ProtectedID` 始终保留；清单损坏或解析失败的备份目录保守保留；清理失败只记录在 `RetentionResult.Errors`，不撤销 `migrated`。迁移前不清理任何旧数据。
- 回退：`Rollback` 提供一键恢复 API，覆盖成功迁移后与失败后两种状态；测试覆盖“最近 2 份在、第 3 份按策略清理、30 天内保留、回退后旧库字节与状态一致”。

## 7. 测试与结果

- 命令（工作目录 `XDownload`）：`go test -count=1 -v ./internal/migrate/` → **exit 0**，`8` 个顶层测试 + `32` 个子测试 = **40 PASS / 0 FAIL**；`go vet ./internal/migrate/` → exit 0；`go build ./internal/migrate/` → exit 0。运行前后检查 `java/javaw/gradle/kotlin/go` 与 `gradlew/GradleDaemon/KotlinCompileDaemon` 进程均为 0（本机 Go 测试已实际执行，未遇 Android 构建并发阻塞）。
- **A 正规样本**：`TestA_NormalSampleImport` 使用 `mobile/docs/p4/fixtures/legacy-export-sample.TEST-ONLY.json`（4 条合成任务）；断言 4 条全部 `paused`、v2 envelope、id/out/type/dir 映射、无敏感键、备份清单逐文件匹配、`migrated` 标记回读、导出目录逐字节未变、`AllowRerun=false` 跳过；子测试验证完成文件摘要匹配时 `CompletedFileVerified=true` 且仍 `paused`。
- **B 损坏/敏感**：`TestB_DamagedInvalidAndSensitive`（12 子测试）覆盖坏 JSON（`E_FORMAT`）、版本不符（`E_SCHEMA`）、缺 `tasks`（`E_SCHEMA`）、任务缺必填（条目 fail 其余导入）、`headers/Cookie/proxy/token/authorization/gateway_token` 六类键与 settings 敏感键整批 `E_SENSITIVE` 且活动库/备份/state 均未产生、URL userinfo/敏感 query 按条目 fail 且值未进入活动库。
- **C 暂存/切换/校验失败回退**：`TestC_StageAndVerifyFailureRollback`（4 子测试：staging before-write、staging after-validate、switch after-rename、verify after-check）；断言活动库 SHA 恢复基线、`failed` 状态 `restored=true`、备份仍可逐文件校验、失败后重跑成功。
- **D 冲突与已存在目标**：`TestD_ConflictPoliciesAndExistingTarget`（3 子测试）覆盖 `ask` 保持活动库字节不变且未生成备份、`skip` 保留既有行并新增、`rename` 新增 `(2)` 行且既有行原样；目标已存在时迁移前库进入 `backups/<id>/active/tasks.json` 且哈希一致。
- **E 标记失败**：`TestE_MarkerFailureRollbackAndRetry`（2 子测试：marker before-write/after-write）；断言活动库恢复、状态 `failed`/`E_MARKER`、`migrated` 未保留、重跑成功。
- **F 保留策略**：`TestF_BackupRetention`（5 子测试）覆盖 90/60/40/10 天组合仅清理超 30 天且非最新 2 份、少于 2 份全部保留、第二新虽超 30 天仍保留、当前保护与不可解析备份保留、成功 `Run` 后自动清理旧备份。
- **G 成功后回退**：`TestG_PostSuccessRollback`（5 子测试）覆盖恢复迁移前库与 `rolled-back`/归档、迁移前无库时移除新库、活动库迁移后被改动时保持原样并报 `E_CONFLICT_WITH_NEW_STORE`、`failed` 状态可回退、未切换的失败回退安全；回退后备份与导出目录保留、再次迁移成功。
- **H 批内去重与净化**：`TestH_BatchDedupeAndSanitize` 覆盖 URL 顺序无关身份、批内重复 skip、`../../etc/evil.sh` 归一为 `evil.sh`、settings 越界默认值与 issue、完成文件关联后导出目录文件保留。

## 8. 未决与后续接口

1. 需 LEAD/发布侧确认：目录命名与保留策略落设备路径（本包默认 `DataDir/migration`，Android 侧传入 `filesDir/engine` 即为 `filesDir/engine/migration`）；冲突默认 `ask` 的预览 UI 交互；W-19 导出端按 §3 字段与敏感键口径产出。
2. 本增量未实现：Android 旧 `tasks.json` v1/v2 内部只读适配器、`config.json`/`xd-shell.xml` 白名单设置迁移、完成文件复制到 `workDir`（临时件+rename）、BT/HLS 旧 `segments` 续传恢复、`facade` 接线。设计 §6 的 `mobile/engine/migrate/` 因模块布局未采用，后续若新建独立移动模块再评估包路径。
3. facade 接线说明（仅设计，未改代码）：在 `internal/enginefacade/facade.go` 的 `Start` 中、`scheduler.NewWithCfg(dataDir, ...)` 之前调用 `migrate.Run(Options{ExportPath, ExportDir, DataDir: dataDir, WorkDir: workDir})`；回退入口 `migrate.Rollback(RollbackOptions{DataDir: dataDir})`。默认启动路径保持现状，接线需另棒并补默认路径回归测试。
4. 与 W-15 无共享状态/文件；W-15 的 OTA 工具保持独立。Android 侧后续读取 `Result.Entries`/`Preview` 的 `status`（`add/renamed/skip-existing/skip-duplicate/conflict/fail`）做逐条展示与冲突选择；`migrated` 标记以 `ReadState` 为准。
5. 风险：本增量只覆盖单文件任务库；既有活动库原样保留（含历史行现状）；跨设备真实导出样本/大文件/低磁盘场景待 CH-A 后续演练；`state.json` 损坏按失败处理，不自动覆盖现场。
