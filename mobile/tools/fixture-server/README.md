# fixture-server（W-08 第一增量）

本地/CI 用 HTTP 夹具服务器，零依赖（仅 Node.js 内置模块；Node v24.22.2 实测）。位于 `mobile/tools/fixture-server/`，不依赖引擎/端代码，不发起任何外呼。

## 快速开始

```powershell
# 在 XDownload 仓库根执行
node mobile/tools/fixture-server/server.mjs --root mobile/contracts/examples --port 0
# 启动后 stdout 第一行固定为：FIXTURE_LISTENING port=<实际端口>

# 自测（自起子进程、结束必停；39 项检查，含 W-08 P2 扩展的 HLS/redirect/stall/429 与 HLS 无后缀别名 playlist）
node mobile/tools/fixture-server/selftest.mjs
```

## CLI 参数

| 参数 | 默认 | 说明 |
|---|---|---|
| `--host <addr>` | `127.0.0.1` | 监听地址（仅本机回环；真机/模拟器接入走端口转发，属后续增量） |
| `--port <n>` | `0` | 监听端口；0 表示由系统分配，实际端口见 `FIXTURE_LISTENING` 行 |
| `--root <dir>` | 当前目录 | `/files/<name>` 读取的文件根目录（须为已存在目录） |
| `--no-range` | 关 | 忽略 Range，始终 200 全量；响应头 `Accept-Ranges: none` |
| `--no-etag` | 关 | 不发送 ETag、忽略 If-Range（Range 仍按单段处理） |
| `--throttle-bps <n>` | `0`（不限速） | 默认限速 bytes/s；可用查询参数 `rate` / `throttleBps` 按请求覆盖（0=不限速） |
| `--chunk-size <n>` | `65536` | 流式分块大小（256..8 MiB）；限速流每次写 ≤ chunk-size |
| `--fault-once <code>` | 关 | 本进程首个 `/files/*` 请求返回该状态码一次，之后正常 |
| `--etag-v1` / `--etag-v2` | `v1` | ETag 版本前缀；运行期可用查询参数 `etag=v1|v2` 按请求覆盖（用于 If-Range 版本变化测试） |
| `--log-file <path>` | 关 | 追加请求摘要日志（每行带 ISO 时间戳前缀 + `REQ ...`） |
| `--help` | — | 打印用法并退出 0 |

参数错误/`--root` 非法：stderr 输出 `FIXTURE_ARG_ERROR ...`，退出码 2。监听失败：`FIXTURE_LISTEN_ERROR ...`，退出码 1。
收到 `SIGINT`/`SIGTERM` 时输出 `FIXTURE_SHUTDOWN signal=...` 并关闭连接后退出。

## 路由

| 路由 | 行为 |
|---|---|
| `GET|HEAD /healthz` | 200，正文 `ok`（`text/plain; charset=utf-8`） |
| `GET|HEAD /files/<name>` | 读取 `--root` 下文件；`?size=N&seed=S` 时改为合成内容（流式生成，内存占用与文件大小无关） |
| `GET|HEAD /fault/status?code=500&once=1` | 返回 `code`；`once=1` 时本进程内该 code 首次返回 `code`，再次返回 200（按 code 分别计数） |
| `GET|HEAD /fault/drop?after=N&size=M&seed=S` | 200 + 完整 `Content-Length`，发送 N 字节后销毁连接；`size` 缺省 `max(1048576, N+1024)` |
| `GET|HEAD /fault/status?code=429&once=1&retryAfter=7` | 返回 code；`once=1` 首次返回 code 再 200；`retryAfter` 附 `Retry-After: <秒>` |
| `GET|HEAD /hls/<name>/index.m3u8?segments=10&segSize=65536&seed=0[&rate=N]`（同义路径 `/hls/<name>/playlist`，无 `.m3u8` 后缀，供显式 `kind=hls` 用例） | HLS 点播清单（`application/vnd.apple.mpegurl`；`#EXTM3U`、`#EXT-X-TARGETDURATION:2`、`#EXTINF:2.000` × segments、`#EXT-X-ENDLIST`；分片 URL 为相对 `seg-<i>.ts?segSize=..&seed=..[&rate=..]`） |
| `GET|HEAD /hls/<name>/seg-<i>.ts?segSize=N&seed=S[&rate=&slowStart=&dropAfter=]` | HLS 分片（`video/mp2t`）；内容 = `/files` 同款确定性合成内容，`seed' = hlsSegmentSeed(S, i)`（导出函数可复算）；`i` 0..199，越界 400 |
| `GET|HEAD /redirect?to=/files/x&hops=N&code=302` | 重定向链：`to` 仅接受以单个 `/` 开头的本地路径（绝对 URL/`//host` 返回 400 防开放跳转）；`hops=N` 先经 N 次 `/redirect` 再落到 `to`；`code` 限 301/302/303/307/308 |
| 其他 | 404 JSON `{ "error": "not_found", ... }` |

`/files` 查询参数：

| 参数 | 说明 |
|---|---|
| `size=N` | 合成内容长度（0..8 GiB）；省略则读 root 下的 `name` 文件 |
| `seed=S` | 合成内容种子（默认 0；同一 size+seed 内容逐字节确定，支持随机 Range 访问/续传校验） |
| `etag=v1|v2|...` | 覆盖 ETag 版本（`[A-Za-z0-9._-]{1,32}`） |
| `rate=N` / `throttleBps=N` | 本请求限速 bytes/s（覆盖 CLI 默认） |
| `slowStart=ms` / `delayMs=ms` / `ttfbMs=ms` | 发响应头前等待毫秒数（上限 120000） |
| `dropAfter=N` | 发送 N 字节后销毁连接（响应头仍带完整 Content-Length） |
| `stallAfter=N&stallMs=T` | 写出 N 字节后停顿 T 毫秒（1..120000）再继续，不主动断开（超时/取消夹具；日志 `note=stall`，客户端断开追加 `aborted`） |
| `fault=CODE` | 直接返回指定 HTTP 状态码（100..599）；`fault=429&retryAfter=7` 附 `Retry-After` |
| `size/seed/rate/delay/dropAfter/stallAfter/stallMs` 非法 | 400 JSON（`{ "error": "..." }`） |

## Range / ETag 语义

- 仅支持**单段** Range：`bytes=start-end`、`bytes=start-`、`bytes=-suffix`。
- 正常段：`206` + `Content-Range: bytes s-e/size` + `Content-Length: e-s+1` + `Accept-Ranges: bytes`。
- 多段（带逗号）或语法不合法：忽略 Range 返回 `200` 全量。
- 不可满足（start ≥ size、suffix=0、空文件带 Range、start > end）：`416` + `Content-Range: bytes */size`。
- `end` 超过文件尾时钳制到 `size-1`；suffix 大于文件大小时返回整段（206）。
- ETag 格式：`"xd-<version>-<size>-<tag>"`；文件 tag 取 `m<mtimeMs>`，合成内容取 `seed<seed>`。
- 带 `Range` 且 `If-Range` 等于当前 ETag：按 Range 处理（206）；不等：忽略 Range 返回 200 全量（并带新 ETag）。
- `--no-etag` 时 `If-Range` 被忽略，Range 仍生效。
- `--no-range` 时 Range/If-Range/416 判定全部跳过，返回 200 全量。
- `HEAD` 与 GET 走同一 Range/ETag 计算并返回相同状态与头，但无响应体（因此不触发 drop 流程）。

## 限速（token bucket）

- 每请求独立令牌桶：容量 `chunk-size`，速率 `rate` bytes/s，初始令牌 0。
- 每次唤醒至少攒够约 20ms 的额度（`min(chunkSize, floor(rate/50))`，下限 1 字节）再写，避免逐字节写放大。
- 实测口径：`selftest` 用 `--throttle-bps 262144 --chunk-size 16384` 下载 262144 字节，断言测得速率 `≤ 262144×1.15` 且耗时 `≥ 理论值×0.9`。Linux/Windows 调度抖动会让测速略低于上限（属正常）。
- 限速在写响应体阶段生效；响应头/首包延迟不单独计时。

## 合成内容

- 每 4096 字节为一个块，块内为 xorshift32 伪随机序列，种子 = `seed ^ (blockIndex+1)*0x9e3779b1`。
- 任意 Range 起点都按块生成对应片段，因此同一 `size+seed` 的全量与分段响应逐字节一致（用于续传比对）。
- 生成过程按 `chunk-size` 分块，内存占用恒定；1 GiB/断点测试只需请求需要的区间。

## 请求日志

- 每个响应在 `close` 时输出一行到 stdout（`--log-file` 同时追加一份）：
  `REQ ts=<ISO> method=<M> path=<path?query> range=<Range|-> status=<S> bytes=<N> [etag=...] [rate=...] [note=drop|aborted|fault-drop]`
- `bytes` 为实际写出的响应体字节数（HEAD/416 为 0；断流时为断流前写出的字节数）。
- 日志写出失败只在 stderr 记 `FIXTURE_LOG_ERROR`，不影响响应。

## 自测覆盖（selftest.mjs，39 项）

healthz、普通 200 全量、HEAD、路径穿越拦截、合成全量、Range 206+Content-Range、续传二次 Range、open-ended、suffix、416、If-Range 匹配/不符、ETag v1→v2 变化→200、slowStart、query fault、`dropAfter` 断流后续传、`/fault/drop` 断流后续传、日志文件文案、`--fault-once` 500→200、`/fault/status once` 503→200、`--no-range`、`--no-etag`、限速上界；**W-08 P2 扩展**：HLS 清单（4 段/ENDLIST/Content-Type）、HLS 分片（4×2048 与 `/files` 同种子逐字节一致）、HLS 重复请求确定性、HLS 非法参数/HEAD、redirect 302 与 `hops=2&code=301` 链、redirect 拦截非本地目标、stall 600ms 后完整、stall 期间客户端 abort 日志、`/fault/status 429 once + Retry-After`。

请求日志补充：`--log-header <names>` 记录指定请求头值的 SHA-256（`hdr.<lower>=<hex|->`，不记明文）；请求行是绝对 URI（经 HTTP 代理访问）时记 `note=proxy_absolute_form`。

`selftest.mjs` 每个场景用独立子进程 + `--port 0`，结束后 `kill` 并等待 `exit`，不保留后台进程。

## 已知限制（后续增量）

- 仍缺：FTP 小样本、BT 种子/多文件、Content-Length 缺失（chunked）、磁盘满/限容夹具（主方案 §13.2 其余部分，留待后续 W-08 增量）。
- HLS 仅点播明文 TS（无直播/无 `#EXT-X-KEY`/无 `EXT-X-MAP`/无 variant playlist）；分片索引不做清单状态校验（`seg-<i>.ts` 只要 0..199 即响应）；清单不按客户端 UA/头变化。
- redirect 只支持本地绝对路径目标（不支持跳到外部主机）；`stall` 是一次性停顿，不是渐进降速；`Retry-After` 仅作响应头，不触发额外行为。
- 仅本机 HTTP（无 TLS、无鉴权）；真机接入需宿主做端口转发或局域网可达（走真机通道审批）。
- 多段 Range 统一忽略为 200；不做 `multipart/byteranges`。
- `--fault-once`、`/fault/status once` 的计数仅在当前服务器进程内有效，重启重置。
- ETag 基于 size + seed（合成）或 size + mtime（文件），不做内容哈希；文件重写但 size 与 mtime 均未变化时 ETag 不变。
- `slowStart` 是响应头前的固定延迟，不是渐进式限速模型。
- 断流依赖 TCP 断开（客户端通常得到 `UND_ERR_SOCKET` / 连接中断）；不同客户端的错误文案可能不同。
- 限速精度取决于 Node 事件循环与操作系统调度；结论按"测得速率上界 + 容差"口径，不做硬实时承诺。
