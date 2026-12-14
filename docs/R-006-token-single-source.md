# R-20261212-006 引擎 token 双源 → 单源化（实现与验收）

> 状态：**已实现，待随版本发布**（2026-12-13）。发布前不在线上生效，线上 v1.4.19 仍为旧行为。

## 1. 缺陷与真因

- **现象**：脚本/自动化调 `aria2.addUri` 报 `-32600 unauthorized`，而 `aria2.getGlobalStat` 有时正常。日志只有一行 `unauthorized`，无法判断引擎到底用了哪份 token。
- **真因**：引擎按运行形态把 token 写到两个位置——
  - portable（exe 名含 `portable` 或存在 `portable.flag`）：`<exe目录>\config\rpc.token`
  - 非 portable：`%APPDATA%\xdownload\rpc.token`
  两者**互不同步**；`--rpc-token <T>` 历史上只对本进程生效、不回写，于是"带 flag 起过一次"或"两种形态各起一次"后，两份值不同，调用方拿 A 的 token 打 B 的实例必然 401。

## 2. 修法（唯一实现点 `internal/config/token.go`）

1. **解析优先级**：`--rpc-token` flag → `dataDir\rpc.token` → `%APPDATA%\xdownload\rpc.token`（采纳并回填 primary）→ 新建 32-hex。
2. **写入收敛**：以上任一结果都**同时写两份**（0600）。两份不一致时以 primary 为准覆盖 mirror，并打印
   `TOKEN-MISMATCH primary=<p>(first4=xxxx) mirror=<m>(first4=yyyy) action=converge-to-primary`。
3. **启动可观测**：每次启动固定输出
   - `token-source=<flag | file:<abs> | created:<abs> | file:<abs>(adopted-from-mirror)>`
   - `token-file=<abs> token-prefix=<前4位>…`
   同时向 stderr 打一行 `token-source=…`（headless 部署按 stdout/stderr 采集时可见）。
4. **401 自证**：`internal/rpc` 的 `Server` 新增 `TokenSource` / `TokenFile`；未授权时
   - 响应体：`unauthorized (token-source=<源>)`（保留旧前缀 `unauthorized`，兼容既有断言）
   - 日志：`RPC 401 <method> token-source=<源> token-file=<实际路径> expect=<前4位>… len=<n>`
   - 未注入来源（库形态/单测）时文案与旧版完全一致。

## 3. 验收

| 层 | 判据 | 结果 |
|---|---|---|
| L1 源 | `internal/config/token.go`、`cmd/XDownload/main.go`、`internal/rpc/rpc.go` diff | 已改 |
| L2 单测 | `go test ./internal/config ./internal/rpc` | PASS（含 6 条 token 解析/收敛用例 + 2 条 401 用例） |
| L3 行为 | 临时目录起 headless 引擎：日志出现 `token-source=`；错 token → 401 且响应体含 `token-source=`；文件 token → 200 | 见 §4 实测记录 |
| L4 文档 | README「RPC token 与 portable」、`AGENTS.md` 第 14 条、本文件 | 已更新 |

## 4. 实测记录（本地沙盘，2026-12-13 10:09 / 10:12）

脚本：`scripts/r006-token-e2e.ps1`（自建临时目录、自建二进制、跑完自动清理，不碰 `dist/` 与 `releases/`）。

- 二进制：临时目录内 `go build -o XDownload-1.4.19-portable.exe ./cmd/XDownload`（不进 `dist/`、不覆盖发布产物）。
- 环境：`APPDATA=<临时>/appdata`，exe 同目录无 `portable.flag`（靠文件名判定 portable），`-headless -rpc-port 16977`。
- 实测输出（截取关键行）：

```
LOG-token-source=True
  LOG> ... token-source=created:C:\...\Temp\xd-r006-...\config\rpc.token
  LOG> ... token-file=C:\...\Temp\xd-r006-...\config\rpc.token token-prefix=0a03...
PRIMARY-EXISTS=True MIRROR-EXISTS=True SAME=True LEN=32
WRONG-RESP={"id":"1","error":{"code":-32600,"message":"unauthorized (token-source=created:C:\\...\\config\\rpc.token)"}}
RIGHT-RESP={"id":"1","error":{"code":-32601,"message":"method not found: aria2.purgeDownloadResult"}}
LOG-401=True LOG-token-file=True LOG-expect=True
  LOG> ... RPC 401 aria2.purgeDownloadResult token-source=created:C:\...\config\rpc.token token-file=... expect=0a03... len=32
R006-E2E=PASS
TMP-CLEANED=True
```

- 判读：错 token 被 401 且响应体带来源；用文件 token 同一调用通过鉴权（返回 `-32601 method not found` 属该方法未实现，**不是**鉴权失败）；两份 token 文件同值；日志可自证来源/路径/前 4 位；临时目录已清理。
- 单测：`go test ./internal/config ./internal/rpc ./cmd/...` 全绿（含 6 条 token 解析用例 + 2 条 401 用例）。


## 5. 兼容与回退

- 旧 `%APPDATA%\XDownload\rpc.token`（大小写不敏感）继续被识别；`<16` 字节的旧文件视为无效并重新生成（不再永久沿用脏值）。
- 回退：还原 `cmd/XDownload/main.go` 的 token 段与 `internal/config/token.go` 即可；无 schema/配置迁移，无数据目录变更。
