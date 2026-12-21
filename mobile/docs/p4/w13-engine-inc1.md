# W-13 引擎第一批增量：HLS 接线 + 期望校验（p4-engine-align）

> 范围：`internal/enginefacade`、`internal/core/scheduler`、`internal/core/persist` 与本文件。未启动 Android/Gradle 构建，未开真机、未执行 adb/hdc；契约 schema v1、errors.json、生成物、Android 源码、P1 criteria/证据、候选 APK/主清单/cha-* 脚本均未改。工作树增量，未提交。

## 1. 现状盘点（Go 引擎 × 契约 v1，本轮前）

| 能力 | Go 引擎 | 契约 v1 | facade/ffi 接线（本轮前） |
|---|---|---|---|
| HLS 点播/直播 | 具备：`scheduler.AddHLSOpts`/`runHLSTask`（`scheduler_hls.go`）、`internal/core/hls`（48 个测试函数） | `TaskKind` 含 `hls`；`urls[].kind`、`TaskSummary.kind` | 仅 `.m3u8` 后缀经 `scheduler.AddURI*` 隐式成 HLS；显式 `kind=hls` 返回 E_UNSUPPORTED；caps 无 `hls` |
| 期望校验 | `integrity` 做本地指纹/分块；无期望摘要比对 | `TaskAddOptions.checksum`（`ChecksumSpec`：md5/sha1/sha256/sha512 + expected）已冻结 | 传 `checksum` 返回 E_UNSUPPORTED |
| 代理 | `scheduler.clientFor`/`ApplyRuntimeSecrets`、任务级 `Header/Proxy` | `headersRef`、`proxyRef` | H-03 已接线：host `resolve_secret` 解析，明文零落盘，重启动重解析；HLS 经 `clientFor(t)`/`t.Header` 消费 |
| 限速 | `ApplyLimits(globalKB, taskKB)` + `segmenter.WithLimiter` | `settings.globalLimitBps`（bytes/s） | 已接线：engine.start 与 settings.patch 下发 |
| 连接/并发 | `maxConcurrent`、`connectionsPerTask`、任务级 `Connections`（E-04） | `settings.maxConcurrent/connectionsPerTask`、`options.connections` | 已接线并验（`e04_phase2_test.go`） |
| BT / magnet | `runBTTask`、`scheduler_bt_select.go`、`internal/core/bt` | `kind` 含 bt/magnet；缺 `task.selectFiles`、详情 files/peers/connections/trackers、`task.update` | 返回 E_UNSUPPORTED |
| FTP | 桌面 rpc 支持；scheduler/segmenter 具备传输能力 | `kind` 含 ftp | 返回 E_UNSUPPORTED |
| 任务详情扩展 | HTTP ConnHub/段位图存在 | `task.get include` 枚举已列，结果仍为 TaskSummary | 只返核心字段 |

## 2. 本轮实现与接线

- **HLS（`tasks.go`/`facade.go`）**：`urls[].kind` 放行 `http|hls`（其余枚举不合法→E_INVALID；`ftp|bt|magnet`→E_UNSUPPORTED）；URL 仍限 http(s)。显式 `kind=hls` 或 `.m3u8` 后缀（忽略 query）→ `scheduler.AddHLSOpts`；私有/宿主目标文件名统一走 `hls.OutputName`（如 `/playlist`→`playlist.ts`），与冲突预检一致。`Caps()` 追加 `hls`。
- **期望校验（`tasks.go`）**：解析 `options.checksum`；`null` 视为未提供；obj 的 `algo` 限四值，`expected` 须为对应长度 hex（32/40/64/128，大小写不敏感，落库转小写），否则 E_INVALID。通过 `scheduler.TaskOpts{ChecksumAlgo,ChecksumExpected}` 传给 `AddURIOpts` 与 `AddHLSOpts`。
- **调度层（`scheduler.go`/`scheduler_checksum.go`/`scheduler_hls.go`/`persist.go`）**：`Task`/`TaskOpts` 增字段；`TaskRow` 增 `checksum_algo`/`checksum_expected`（tasks.json 内部字段，旧档缺键=不校验）；restore 回填。新增 `VerifyTaskChecksum`：进入 done 前实算成品摘要，不一致置 error、`ErrMsg="checksum mismatch (algo): expected X got Y"` 并走失败通知；HTTP `runTask` 与 HLS `runHLSTask` 均接入，HLS 直播分支用最终 `dst`。既有异步指纹/坏块校验仅在成功终态运行，逻辑未变。
- **未改**：`internal/engineffi`、`cmd/xdengine`、`cmd/xdengine-adapter`（透传；原测试全绿）；schema/errors/生成物/Android。
- **测试期望修正**：`facade_test.go` 原 `checksum`→E_UNSUPPORTED 用例（短 hex）改为 E_INVALID（校验已实现）。

## 3. Go 测试与校验命令（XDownload 仓库根，Go 1.26.11 windows/amd64，CGO_ENABLED=0）

| 命令 | exit | 结果 |
|---|---:|---|
| 改前基线：`go test -count=1 ./internal/enginefacade/... ./internal/engineffi/... ./cmd/xdengine-adapter/... ./internal/core/scheduler/... ./internal/core/hls/...` | 0 | 5 包 ok |
| 最终：`go test -count=1 -v ./internal/enginefacade/... ./internal/engineffi/... ./cmd/xdengine-adapter/... ./cmd/xdengine/... ./internal/core/scheduler/... ./internal/core/hls/... ./internal/core/segmenter/... ./internal/core/persist/...` | 0 | 7 包 ok；`cmd/xdengine` no test files；顶层 `--- PASS` 221，`--- FAIL` 0，`--- SKIP` 1（既有 hls 用例环境未就绪） |
| `go vet ./internal/enginefacade/... ./internal/engineffi/... ./cmd/xdengine-adapter/... ./internal/core/scheduler/... ./internal/core/persist/...` | 0 | 无输出 |
| `go build ./cmd/xdengine`（CGO_ENABLED=0） | 0 | 生成的临时 exe 已删除 |
| `node mobile/tools/contract-check.mjs` | 0 | `CONTRACT-CHECK PASS checks=39 examples=9 files` |
| `node mobile/tools/codegen/generate.mjs --check` | 0 | `CODEGEN-CHECK PASS files=9` |

- 测试函数计数（`go test -list '^Test'`）：enginefacade 32（新增 9）、engineffi 5、xdengine-adapter 2、scheduler 68、hls 48、segmenter 39、persist 28。
- 新增用例（`internal/enginefacade/w13_hls_checksum_test.go`）：HLS 显式 kind 端到端（12 段合并逐字节一致+事件）；`.m3u8` 后缀自动 kind；HLS 暂停/恢复；HLS 下载中移除（任务消失+临时目录清理）；HLS 负例（404/坏清单失败、ftp+kind=hls→E_UNSUPPORTED）；校验四算法匹配+不匹配（detail 含 algo/expected/actual）；HLS+校验；校验跨 restart 持久化（正确完成、错误失败）；非法 checksum 选项与 `null` 边界。

## 4. 契约兼容

- schema v1、errors.json、生成物、`contracts/cases` 零改动（contract-check 39 / codegen 9 复验通过）。
- 仅消费 v1 已冻结可选字段：`urls[].kind`、`options.checksum`、`TaskAddOptions` 其余既有键；`caps` 为开放字符串数组，追加 `hls` 属能力声明，不增字段语义。
- 失败呈现：校验不一致→任务 `failed`，`error.code=E_INTERNAL`、`retryable=true`、`error.detail` 携带 `checksum mismatch (algo): expected X got Y`；v1 `TaskSummary` 无校验状态专字段、错误码表无校验专用码（见 §6 缺口）。
- 行为变化：`kind=hls` 与 `checksum` 从 E_UNSUPPORTED 变为可用；对应旧单测期望已同步。

## 5. 未决项与下一 W-13 增量建议

1. **BT/magnet 接线（下一优先）**：引擎有 BT 传输/选文件，但 v1 缺 `task.selectFiles`、详情 files/peers/trackers、`task.update`；需 LEAD 裁定 v1 向后兼容可选字段或 schema v2 评审（含 codegen/FFI 兼容/桌面回归），先交缺口清单再动 facade。
2. **校验结果可观测性**：UI 需展示校验状态/实际问题值；建议 LEAD 定 v1 可选字段（如 checksum 状态）或 v2 评审；现状依赖 `failed + detail`。
3. **任务级限速**：v1 仅 `settings.globalLimitBps`；per-task 限速与 `task.update` 缺位，需 schema 决策。
4. **HLS 无后缀且未传 kind 的清单**：现由客户端传 `kind=hls` 或 `.m3u8` 后缀解决；引擎侧 Content-Type 探测会给 `task.add` 增加网络时延，待 LEAD 取舍。
5. **Android 新任务选项 + `p4-*.cases.json` + BT/FTP 夹具**：待 Android 源码解冻轮次与 W-08 后续增量。

## 6. 并发与未跑项

- 改前与跑测前实查 `go/java/javaw/gradle/kotlin/hvigor/node` 命令行含 XDownload 的进程：`NO-XDOWNLOAD-BUILD-PROCESS`，本轮未遇构建并发；全程未起 Android/Gradle/真机。
- 未跑：真机窗口、Android 构建/APK、`mobile/tools/fixture-server` selftest、contract-runner 真实 adapter（本轮未改这些工具；contract-check/codegen 已跑）。并行子代理 p3-r1-shell 的旧壳构建未与本轮 Go 测试并发（测试期间进程扫描为空）。

## 7. 禁用词自检

- 对 14 个中文禁用词与 19 个英文对应词做字面子串检索（UTF-8 原文）：本文件 0 命中；本轮新增/重写文件（`enginefacade/tasks.go`、`facade.go`、`types.go`、`w13_hls_checksum_test.go`、`scheduler_checksum.go`）0 命中；本轮在既有 `scheduler.go`/`scheduler_hls.go`/`persist.go` 中新增的行 0 命中（这 3 个文件的历史注释中有旧词，非本轮引入）。
