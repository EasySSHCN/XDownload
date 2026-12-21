# W-08 P2 扩展：HLS/健壮性夹具 + runner 未知事件容忍（2026-12-20）

- 角色：`p2-plan-w08`（与 `p2-android-alpha` 并行；本代理未启动任何 Android/Gradle 构建，未开真机、未执行 adb/hdc）。
- 范围：仅 `mobile/tools/fixture-server/{server.mjs,selftest.mjs,README.md}`、`mobile/tools/contract-runner/{runner.mjs,adapter-mock.mjs,unknown-event.selftest.mjs,README.md}`、本文件；`mobile/contracts/**`（schema/errors/生成物/既有用例）、`internal/**`、`cmd/**`、P1 criteria/证据/候选 APK/主清单/既有脚本均未触碰。
- 结论：fixture selftest **38/38 PASS（exit 0，原 29 + 新增 9）**；contract-check **39 checks（exit 0）**；codegen `--check` **9 files（exit 0）**；runner MOCK **11/11（exit 0）**；adapter-mock **11/11（exit 0）**；未知事件自测 **4/4（exit 0，含默认硬失败负例 exit 1）**。真实 Go adapter selftest 本棒未运行（需 `go build`，与并发 Gradle 构建错峰，见 §4）。

## 1. 缺口确认（实测于 2026-12-20 20:5x）

- `server.mjs`（849 行旧版）有 Range/ETag/限速/慢首包/断流/一次性状态码/绝对 URI 与请求头哈希日志，**无** HLS 清单与分片、无重定向、无 body 停顿、无 `Retry-After`；README「已知限制」自述缺 HLS/FTP/BT/重定向/缺 Content-Length/磁盘满。
- `runner.mjs` 的 `onEvent` 对未知事件类型按 `Event.type` 枚举硬失败（与契约 §10.3「未知事件忽略并计数」不一致），README 已知限制第 4 条自述待补开关。
- 主方案 §13.2 明确要求夹具含「HLS 切片」；W-13 第一批以 HLS 为先；W-10 超时/取消与 P4 校验/重试需要停顿与 429 夹具。BT/FTP/缺 Content-Length/磁盘满维持后续增量。

## 2. 改动

### 2.1 fixture-server（`server.mjs`）

- **HLS 点播**：`GET|HEAD /hls/<name>/index.m3u8?segments=N&segSize=B&seed=S[&rate=R]` → `application/vnd.apple.mpegurl`，`#EXTM3U`、`#EXT-X-VERSION:3`、`#EXT-X-TARGETDURATION:2`、`#EXT-X-MEDIA-SEQUENCE:0`、`N×(#EXTINF:2.000, + seg-<i>.ts?... )`、`#EXT-X-ENDLIST`；`GET|HEAD /hls/<name>/seg-<i>.ts?segSize=&seed=[&rate=&slowStart=&dropAfter=]` → `video/mp2t`，`i` 0..199。分片内容 = `syntheticChunks(hlsSegmentSeed(seed,i), 0, segSize)`，与 `/files` 合成内容同源、可逐字节复算；`hlsSegmentSeed` 已导出。
- **重定向**：`GET|HEAD /redirect?to=/path&hops=N&code=302`；`to` 仅接受单个 `/` 开头的本地路径（`https://…`、`//host` → 400，防开放跳转）；`code` 限 301/302/303/307/308；`hops=1..10` 生成 `N` 跳后再落到 `to`。
- **停顿**：`/files/...?stallAfter=N&stallMs=T`（T 1..120000）在写出 N 字节后停顿 T ms 再继续，不主动断开；日志 `note=stall`，客户端断开追加 `aborted`；`stallAfter` 配 `stallMs=0` → 400。
- **Retry-After**：`/fault/status?code=429&once=1&retryAfter=7` 与 `/files/...?fault=429&retryAfter=7` 附 `Retry-After: 7`。
- 参数校验均为 400 JSON；既有 29 项行为保持不变。

### 2.2 contract-runner

- `runner.mjs` 新增 `--ignore-unknown-events`（默认关，默认口径保持硬失败）：type 不在 `$defs.eventData` 的事件被忽略并计数，`seq` 仍纳入连续性统计（不校验 data）；结果 JSON 新增 `unknownEvents:{ignore,count,events:[{type,seq}]}`；seq 跟踪抽为 `trackSeq()`（已知/未知事件共用）。
- `adapter-mock.mjs` 新增测试开关 `XD_ADAPTER_INJECT_UNKNOWN=1`：先发 `future.event`（seq=1），MOCK 自身事件 seq 整体 +1（2..N+1）。
- 新增 `unknown-event.selftest.mjs`（4 项：mock 基线、子进程适配器基线、未知事件无开关 exit 1、带开关 exit 0 且 count=1/seq 1..10）。

## 3. 测试命令与输出（XDownload 仓库根，Node v24.22.2）

| 命令 | exit | 关键输出 |
|---|---:|---|
| `node mobile/tools/fixture-server/selftest.mjs` | 0 | `FIXTURE-SELFTEST PASS checks=38 failures=0`；新增：HLS playlist 4 段 + ENDLIST、4×2048 分片与 `/files` 同种子一致、重复请求一致、非法参数/HEAD、redirect 302 + hops=2&code=301、拦截非本地目标、stall 600ms（实测 elapsedMs=616）、abort 日志含 stall+aborted、429 once + Retry-After=7 |
| `node mobile/tools/contract-check.mjs` | 0 | `CONTRACT-CHECK PASS checks=39 examples=9 files (6 valid, 3 invalid expected)` |
| `node mobile/tools/codegen/generate.mjs --check` | 0 | `CODEGEN-CHECK PASS files=9 out=mobile/contracts/generated` |
| `node mobile/tools/contract-runner/runner.mjs --cases mobile/contracts/cases/p1-chain.cases.json --adapter mock` | 0 | `RUNNER PASS ... steps=11/11 validations=45 events=9 seq=1..9 monotonic=true contiguous=true` |
| `node mobile/tools/contract-runner/runner.mjs --cases mobile/contracts/cases/p1-chain.cases.json --adapter "node mobile/tools/contract-runner/adapter-mock.mjs"` | 0 | `RUNNER PASS ... steps=11/11 ... seq=1..9` |
| 同上 + `XD_ADAPTER_INJECT_UNKNOWN=1`（无开关） | 1 | `RUNNER FAIL ... steps=2/11`，`$.type: value "future.event" not in enum [...]`（默认仍硬失败） |
| 同上 + `--ignore-unknown-events --json-out <tmp>` | 0 | `RUNNER PASS ... seq=1..10 contiguous=true`；JSON `unknownEvents.ignore=true,count=1,events[0]={type:"future.event",seq:1}` |
| `node mobile/tools/contract-runner/unknown-event.selftest.mjs` | 0 | `UNKNOWN-EVENT-SELFTEST PASS checks=4 failures=0` |

- 结束后扫描 `node.exe` 中 `fixture-server[\\/]server.mjs` 残留 = 0（selftest `finally` 停子进程）。
- 未运行：`mobile/tools/contract-runner/adapters/xdengine-adapter.selftest.mjs`（内部 `go build`，本棒按「不启动长构建、与并发 Gradle 错峰」约束跳过；下一棒 CI 串行时补跑）。

## 4. 并发状态

- 开工时见 `java.exe` pid 17924（命令行含 GradleDaemon，启动于 17:48:16），判定为 Gradle 守护进程；本棒全程未执行任何 Gradle/Go 构建，未新起构建进程；未占用真机通道。

## 5. 新能力边界

- HLS：仅点播明文 TS；无直播、无 `#EXT-X-KEY`/`EXT-X-MAP`/variant playlist；分片段不做清单状态校验；不模拟引擎多连接/分片调度。
- redirect：只跳本地路径；stall：单次停顿；`Retry-After` 仅响应头；夹具仍为明文本机 HTTP。
- runner 开关仅影响未知事件；已知事件仍按 schema 严格校验；未知事件不做 data 校验、不计入 `events` 缓冲区（只进 `unknownEvents` 与 `seqs`）。`p1-chain.cases.json` 与 `p1-chain-real.cases.json` 原样，用例语义未变。
- 契约 schema v1、错误码、生成物语义均保持原样；本扩展属工具/夹具能力，不构成契约变更。

## 6. 下一扩展建议（按缺口优先级）

1. BT 种子/多文件夹具（tracker + bencoded info hash + 多文件目录）与 FTP 小样本；对应 W-13 BT/FTP 与目录原子提交用例。
2. 缺 Content-Length（chunked）与磁盘满/限容夹具；对应引擎未知总量进度与 `E_DISK_FULL`。
3. `contracts/cases/p4-*.cases.json` 用例：HLS（用本夹具的 `index.m3u8` 经真实 Go adapter 跑 `task.add kind=hls`）、校验失败、取消/超时（`stall` + `E_CANCELLED`/`E_TIMEOUT`）；需先确认 facade 的 HLS/错误码接线。
4. `mobile/tools/ci/` 一条命令串联：contract-check + codegen `--check` + fixture selftest + runner mock + 未知事件自测 + 真实 adapter selftest（含 Go 构建，单独串行），归档 `--json-out`。

## 7. 禁用词自检

- 用任务给定禁用词表（中文 14 项 + 英文对应项）对本次新增/修改的 9 个文件全文做字面检索，0 命中（扫描词表不在文档内重复；范围：§2 所列文件 + 本文件 + 执行计划；维度：字面子串；结果以交付回报扫描脚本输出为准）。
