# P1 缺口闭环记录：H-03 密钥明文持久化 / B-02 native 清单不一致

- 日期：2026-12-20
- 角色：P1 子代理（复审准备缺口处理）
- 允许改动范围：`internal/enginefacade/`、`internal/core/scheduler/`（含为 H-03 必需的 `internal/core/persist/` 行字段与备份清理）、`mobile/android/build/SHA256SUMS.txt` 的 native 条目、本文件。
- 未触碰：Android 源码、APK（`mobile/android/build/apk/*` 与 `app/build/outputs/apk/*`）、脚本、`mobile/contracts/`、`build/symbols.txt`、`build/hostops*/symbols.txt`；未开真机、未执行 adb/hdc 命令；未执行 git commit/push。
- 结论摘要：**B-02 已对齐并更新主清单 3 行 native 条目**；**H-03 已修**（ref 派生请求头/代理明文零落盘、同进程下载/暂停/续传通过、新进程经 hostOps 重解析通过、旧版明文迁移清理通过、桌面直接传值持久化行为保持原样）。

---

## B-02 native 清单不一致

### B-02-1 当前可追溯结论

| 文件 | size (bytes) | SHA-256 | mtime | 来源/对应 |
|---|---:|---|---|---|
| `app/src/main/jniLibs/arm64-v8a/libxdengine.so` | 28,742,120 | `DA2513092569A773B714F40285D7E8483840E5D9BBF61D6A8E2E690C8302811D` | 2026-12-20 11:08:20 | 当前引擎 so；与 `build/native/libxdengine.so`、`build/hostops-fix/SHA256SUMS.txt` 一致 |
| `app/src/main/jniLibs/arm64-v8a/libxdhost.so` | 254,848 | `4B5A38FA6759474DAB26F0F89904D59B21B72AED460E542E1DE09A81025F1D2A` | 2026-12-20 11:08:22 | 当前 JNI 宿主 so；与 `build/native/libxdhost.so`、`build/hostops-fix/SHA256SUMS.txt` 一致 |
| `build/hostops-fix/symbols.txt` | 77,123 | `0A7372F3F055341366845986527FBC025744B153461E38B9792CAA86932F9FAD` | 2026-12-20 11:08:22 | 当前引擎 so 的 `llvm-nm -D --defined-only` 结果；含 8 个导出 `xd_*` 与 `ENGINE_XD_SYMBOLS=...` |
| `build/symbols.txt` | 76,141 | `A11D07AF7BF3576E59B09B6CABE110C7CBFFDB36B2C8A14EF32BAA142F42601D` | 2026-12-20 09:33:50 | 历史 symbols（与旧版 so 对应），主清单已改用当前 symbols 路径 |
| `build/hostops/symbols.txt` | 77,123 | `15FB0224D4BC72D918C8BF390ECE9A0A72A5D3E793B5816A7B38FD55079E31B9` | 2026-12-20 10:51:31 | hostops 中间构建 symbols（仅留档） |

- 构建来源（`build/native/go-build.log`、`build/native/jni-build.log`，mtime 11:08:20 / 11:08:22，均 `EXIT: 0`）：
  - `go build -buildmode=c-shared -trimpath -ldflags -s -w -checklinkname=0 -o .../build/native/libxdengine.so ./cmd/xdengine`
  - `clang++ --target=aarch64-linux-android24 -fPIC -shared -std=c++17 -O2 ... -o .../build/native/libxdhost.so .../native/xdhost_jni.cpp`（链接 `libxdengine`，NDK r27c）
- 当前 jniLibs 两个 so 与 `build/native/` 两个 so 逐字节一致；`build/hostops-fix/SHA256SUMS.txt` 记录的两个 so 哈希/大小与本表一致。
- 主清单 `build/SHA256SUMS.txt` 更新后：763 bytes，SHA-256 `97578E7ECCBCE3F9979071391264BB37034FABBA27C39B462E29B624F26533B0`；native 3 行与当前 jniLibs/服务构建结果一致；APK 3 行保持冻结值。

### B-02-2 更新的行（旧值 → 新值）

| 行 | 旧值 | 新值 |
|---|---|---|
| 1 | `991A9DF330D6DDC59B8B43240AAA9D9F6C9CA8818D0B21F87D186CCB35CF5157  app/src/main/jniLibs/arm64-v8a/libxdengine.so  size=28725384` | `DA2513092569A773B714F40285D7E8483840E5D9BBF61D6A8E2E690C8302811D  app/src/main/jniLibs/arm64-v8a/libxdengine.so  size=28742120` |
| 2 | `C92996AF15407701E796802AE73EBFA4752D8BE267032E9B1193E4EA881B93F7  app/src/main/jniLibs/arm64-v8a/libxdhost.so  size=239328` | `4B5A38FA6759474DAB26F0F89904D59B21B72AED460E542E1DE09A81025F1D2A  app/src/main/jniLibs/arm64-v8a/libxdhost.so  size=254848` |
| 3 | `A11D07AF7BF3576E59B09B6CABE110C7CBFFDB36B2C8A14EF32BAA142F42601D  build/symbols.txt  size=76141` | `0A7372F3F055341366845986527FBC025744B153461E38B9792CAA86932F9FAD  build/hostops-fix/symbols.txt  size=77123` |

未变项（逐行保持原值，已复算）：

| 行 | 路径 | size | SHA-256 |
|---|---|---:|---|
| 4 | `build/apk/XDownload-Mobile-P1-W10-debug.apk` | 68,547,707 | `F21CF5C35967FC3A6CA96218CBE9E06BE9B61EEBF6D47936757D853CD59C3B29` |
| 5 | `build/apk/XDownload-Mobile-P1-W10-hostops-harness-debug.apk` | 68,613,095 | `82B13D92BA1564DCA1C4B2B4DC4D55A2917BD7029919DBBB9BF58ABF6B1BD165` |
| 6 | `build/apk/XDownload-Mobile-P1-W10-hostops-fixed-debug.apk` | 68,617,323 | `8B7AB2572A744806C34055F96A4E5AC197A356F4B471E9D63D5ED940B5A79734` |

### B-02-3 冻结 APK 内 so 与 jniLibs 关系

| APK（`build/apk/`） | APK size / SHA-256 | 内嵌 `libxdengine.so` | 内嵌 `libxdhost.so` | 与当前 jniLibs 关系 |
|---|---|---|---|---|
| `XDownload-Mobile-P1-W09-settings-debug.apk` | 69,138,819 / `3BEA3ED5…C7008D8` | 28,742,120 / `DA251309…02811D` | 254,848 / `4B5A38FA…5F1D2A` | 一致（当前） |
| `XDownload-Mobile-P1-W10-debug.apk` | 68,547,707 / `F21CF5C3…9C3B29` | 28,725,384 / `991A9DF3…CF5157` | 239,328 / `C92996AF…1B93F7` | 历史旧 so（主清单旧 native 行即此版） |
| `XDownload-Mobile-P1-W10-hostops-debug.apk` | 68,611,291 / `12D94718…9DC15B` | 28,742,120 / `DA251309…02811D` | 254,480 / `1EEC30C0…4C9C1` | engine 一致；host 为 hostops 中间构建 |
| `XDownload-Mobile-P1-W10-hostops-fixed-debug.apk` | 68,617,323 / `8B7AB257…A79734` | 28,742,120 / `DA251309…02811D` | 254,848 / `4B5A38FA…5F1D2A` | 一致（当前） |
| `XDownload-Mobile-P1-W10-hostops-harness-debug.apk` | 68,613,095 / `82B13D92…B1BD165` | 28,742,120 / `DA251309…02811D` | 254,480 / `1EEC30C0…4C9C1` | engine 一致；host 为 hostops 中间构建 |
| `XDownload-Mobile-P1-W10-saf-debug.apk` | 68,863,166 / `DDDF70A5…4DC611` | 28,742,120 / `DA251309…02811D` | 254,848 / `4B5A38FA…5F1D2A` | 一致（当前） |
| `XDownload-Mobile-P1-W10-secretstore-debug.apk` | 68,889,830 / `9D0A977F…514E0D54` | 28,742,120 / `DA251309…02811D` | 254,848 / `4B5A38FA…5F1D2A` | 一致（当前） |
| `XDownload-Mobile-P1-W10-share-debug.apk` | 68,823,506 / `2414B6A9…641E1BAD` | 28,742,120 / `DA251309…02811D` | 254,848 / `4B5A38FA…5F1D2A` | 一致（当前） |

- 结论：主清单 native 行描述“当前 jniLibs / 当前服务构建产物”，APK 行描述“冻结 APK 字节”；二者按不同对象分别可追溯。冻结 APK 中 `F21…`（W10 基线）与 `82B1…`（hostops-harness）内嵌历史/中间 so 属其冻结时点固有状态，APK 条目保持原哈希即可保证可追溯；最新 APK（W09/W10-saf/secretstore/share/hostops-fixed）均内嵌当前两个 so，与 jniLibs 一致。

### B-02-4 历史清单差异

| 清单 | 记录的 native so | 记录的 symbols | 结论 |
|---|---|---|---|
| `build/SHA256SUMS.txt`（更新前） | engine `991A9D…` 28,725,384（旧 W10）；host `C92996…` 239,328（旧 W10） | `build/symbols.txt` `A11D07…` 76,141 | 落后于当前 jniLibs，已按上表更新 |
| `build/hostops/SHA256SUMS.txt`（10:51:31） | engine `DA2513…` 28,742,120（当前）；host `1EEC30…` 254,480（中间） | `build/hostops/symbols.txt` `15FB02…` 77,123 | hostops 中间构建留档 |
| `build/hostops-fix/SHA256SUMS.txt`（11:08:22） | engine `DA2513…` 28,742,120；host `4B5A38…` 254,848 | `build/hostops-fix/symbols.txt` `0A7372…` 77,123 | 当前服务构建结果，与更新后的主清单 native 3 行一致 |
| `build/secretstore/SHA256SUMS.txt` | 未列 so | 未列 | 仅登记候选 APK `9D0A…` |
| `build/saf/SHA256SUMS.txt` | 未列 so | 未列 | 仅登记 SAF/Share/W09 候选 APK |
| `build/share/SHA256SUMS.txt` | 未列 so | 未列 | 仅登记 Share/SAF/W09 候选 APK |
| `build/settings/SHA256SUMS.txt` | 未列 so | 未列 | 仅登记 W09-settings APK |

### B-02-5 复核命令

```powershell
Set-Location XDownload/mobile/android
Get-ChildItem app/src/main/jniLibs/arm64-v8a/libxd*.so | ForEach-Object {
  "{0}  {1}  size={2}" -f (Get-FileHash -Algorithm SHA256 $_.FullName).Hash, $_.Name, $_.Length
}
Get-Content build/SHA256SUMS.txt
Get-Content build/hostops-fix/SHA256SUMS.txt
```

- 预期：jniLibs engine `DA2513…`/28,742,120；host `4B5A38…`/254,848；主清单前 3 行与之一致，后 3 行 APK 哈希与上表一致。
- APK 内嵌 so 复核（只读 zip，APK 原样保留）：用 `System.IO.Compression.ZipFile` 读取各 APK 的 `lib/arm64-v8a/libxdengine.so`、`lib/arm64-v8a/libxdhost.so` 条目并计算 SHA-256，结果与 B-02-3 表一致。
- 本次实测结果：`Get-FileHash` 与本文件表格一致；主清单 6 行逐行回读核对通过。

---

## H-03 密钥明文持久化

### H-03-1 改前调用链与持久化路径（文件:行）

1. `task.add` 入口：`internal/enginefacade/tasks.go:200` 调 `e.resolveTaskSecrets(opts.HeadersRef, opts.ProxyRef)`。
2. ref 解析：`internal/enginefacade/hostops.go:224-260`（当前函数 `resolveTaskSecrets`/`resolveTaskSecretsWith`）；`headersRef` 走 `HostOps.ResolveSecret(ref,"headers")`（`hostops.go:244`），`proxyRef` 走 `ResolveSecret(ref,"proxy")`（`hostops.go:255`）；解析值经 `parseHeadersSecret` / `validProxySecret` 校验（`hostops.go:242-258`）。
3. 注入调度器：`internal/enginefacade/tasks.go:269-274` 把 `secrets.headers` 作为 `scheduler.TaskOpts.Header` 传入 `AddURIOpts`；`tasks.go:290` 把 `secrets.proxy` 写入 `t.Proxy`（内存）。
4. scheduler 建任务：`internal/core/scheduler/scheduler.go:551`（`addURIPlain`，HTTP 路径）与 `scheduler.go:627`（`AddHLSOpts`）写入 `Task.Header` / `Task.Proxy`；改前 `persist` 无条件落盘。
5. 持久化构造：`internal/core/scheduler/scheduler.go:824` `persist(t)` 构造 `persist.TaskRow`，改前 `Headers: t.Header` / `Proxy: t.Proxy` 直接赋值；`internal/core/persist/persist.go:297` `Upsert` 写内存行，`persist.go:329` `flushLocked` 序列化写入 `<dataDir>/db/tasks.json`（路径见 `persist.go:204`）。`Pause`/终态/`Shutdown` 触发 `persist` + `Flush`，故解析后的 `headers` / `proxy` 明文进入 tasks.json。
6. 恢复路径改前：`internal/core/scheduler/scheduler.go:451-478` `restore()` 把 `row.Headers` / `row.Proxy` 直接还原到 `Task.Header` / `Task.Proxy`。
7. 其它持久化/日志排查：
   - `internal/enginefacade/settings.go`：`SettingsValues` 仅含 `defaultTargetRef/defaultRelDir/conflict/maxConcurrent/connectionsPerTask/globalLimitBps`，无请求头/代理字段；既有 `hostops_test.go` 亦断言 `settings.json` 无解析值。
   - 日志：`internal/core/scheduler/scheduler_edit.go:462` 代理构建失败日志原输出完整代理 URL（可能含 `user:pass`）；本轮改为 `redactProxyForLog`（`scheduler_edit.go:547`，使用 `url.Redacted()`）输出脱敏形式。`internal/enginefacade` 代码路径无解析值日志；Android SecretStore 侧仅 `resolveSecret ok key=... ref=... bytes=...`（w10-secretstore-increment.md §2.5），SharedPreferences 只存 `v1:` 信封密文（同文 §2.1）。
   - 持久化备份链：`internal/core/persist/snapshot.go` 维护 `tasks.json.bak1..bak3`，旧版明文可能经轮换进入备份；本轮纳入清理（见下）。
   - `persist.ExportSidecar`（`persist.go`，桌面迁移用）对直接传值任务保持原有行为；ref 派生任务的行内无明文，故 sidecar 亦无明文。

### H-03-2 所选方案与选型理由

方案：**“ref 与解析值分离 + 恢复时重解析”**（改动集中在 scheduler/persist 与 enginefacade，协议/Android 零改动）。

1. `scheduler.Task` 新增运行时字段 `HeadersRef` / `ProxyRef`（`scheduler.go:89-90`，`json:"-"`）；`TaskOpts` 新增同名输入（`scheduler.go:511-515`）；`addURIPlain`/`AddHLSOpts` 记录（`scheduler.go:573-574`、`645-646`）。
2. `persist.TaskRow` 新增 `headers_ref` / `proxy_ref` 字段（`persist.go:87-88`，ref 本身非密钥，允许落盘）；`persist()`（`scheduler.go:824-850`）仅当对应 ref 为空时才写 `Headers`/`Proxy` —— 即 **ref 派生的解析值零落盘**，桌面直接传值（ref 为空）落盘口径与引入前一致（`scheduler.go:840-845`）。
3. `restore()`（`scheduler.go:451-478`）对 ref 非空任务不还原明文（`restoreRowHeaders`/`restoreRowProxy`，`scheduler.go:856-866`），改为由上层重解析；直接传值任务仍按 `row.Headers`/`row.Proxy` 原样恢复。
4. `enginefacade.Start`（`facade.go:307`，调度器创建 `facade.go:356`）在进入 running 前调用 `rehydrateRestoredSecrets`（`facade.go:369` 调用、`facade.go:161-204` 实现）：遍历恢复任务，对带 ref 的任务用 `resolveTaskSecretsWith` 经 hostOps 重解析，并调用 `scheduler.ApplyRuntimeSecrets`（`scheduler.go:874`）把值注入内存（persist 仍因 ref 非空跳过明文）。
5. 重解析失败的显式失败语义（不留静默坏任务）：`facade.go:211` `retryUnresolvedSecretsLocked` 把错误记入 `unresolvedSecrets`；`task.action resume` 在调 `sched.Start` 前检查（`tasks.go:558`），失败时逐项返回契约错误（如 host ops 未注册 → `E_UNSUPPORTED`、secret 缺失 → `E_NOT_FOUND`、非法 JSON/代理 → `E_INVALID`）；后续在 `SetHostOps` 注册后再次 resume 会自动重试解析（`facade.go:211`）。
6. 旧版明文迁移：`rehydrateRestoredSecrets` 对“无 ref 但含 headers/proxy”的旧任务调用 `ScrubPersistedSecrets`（`scheduler.go:894`）清除内存值并重写主快照，resume 返回 `E_STATE` 明确要求 remove 后按 ref 重新 add；若发生清理则 `PurgePersistedBackups`（`scheduler.go:921`，`persist.go:229`）删除旧备份链；无旧主行时 `SanitizePersistedBackups`（`scheduler.go:927`，`persist.go:240`）逐份清除 bak1..bak3 中 `headers`/`proxy` 明文但保留其余任务行供恢复。
7. 日志脱敏：`scheduler_edit.go:462` 仅输出 `url.Redacted()` 形式。

为何未选其它方向：
- “Task 敏感字段加 `json:"-"` 完全不入盘”会把 ref 一起丢掉，新进程无从重解析；本轮同时落盘 ref（非密钥）并在恢复时通过 hostOps 重解析，满足新进程续用。
- “终态后清零字段并重写”覆盖不到暂停中/运行中/崩溃窗口，且 ref 丢失后恢复语义同样缺失。
- “facade 仅在 Add 后脱敏”覆盖不到 scheduler 自身在 Pause/终态/Shutdown 触发的 `persist`，改动落在 scheduler `persist()` 才是唯一闭环点。

Android 侧顺序核对：`EngineService.kt:125` 先 `EngineHost.nativeSetHostOps(handle, ops)`，`:144` 再 `engine.start`，因此新进程 `Start` 时 hostOps 已就绪，恢复任务可在启动阶段完成重解析。若宿主注册顺序变化或 secret 暂缺，resume 的显式错误与重试仍兜底。

### H-03-3 tasks.json 前后样例（脱敏）

改前（带 `headersRef`/`proxyRef` 的移动端任务；真实值不在此复现）：

```json
{
  "headers": { "X-Secret-Test": "<REDACTED_HEADER_VALUE>" },
  "proxy": "http://<REDACTED_USER>:<REDACTED_PASSWORD>@127.0.0.1:PORT"
}
```

改后（同一任务）：

```json
{
  "headers_ref": "hdr-1",
  "proxy_ref": "proxy-1"
}
```

- 说明：为聚焦展示，仅列关键字段；完整行还含 `id/uris/state/dir/out/total/done/etag/last_modified/created_at/updated_at/...`。`headers_ref`/`proxy_ref` 为 ref 名称（非密钥）；`headers`/`proxy` 键在 ref 派生任务中不出现在对象中（`omitempty` + persist 跳过）。
- 桌面直接传值任务（无 ref）保持原形态：`"headers": {...}` 与 `"proxy": "..."` 照常落盘并可恢复。

### H-03-4 测试（命令 + 退出码 + 关键断言）

新增测试文件：`internal/enginefacade/h03_persist_secrets_test.go`（4 个用例，341 行）。

| 用例 | 关键断言 |
|---|---|
| `TestH03RefSecretsNotPersistedAndLifecycle` | 带 `headersRef`+`proxyRef`（代理 URL 含口令占位）的暂停任务 add 后读**实际文件** `<dataDir>/db/tasks.json`：不含 `s3cr3t-token`、`h03-proxy-pass`、完整代理 URL；含 `"headers_ref": "hdr-1"`、`"proxy_ref": "proxy-1"`。resume 后本地 httptest 代理收到 `X-Secret-Test: s3cr3t-token`，下载内容逐字节一致；完成态再次读文件仍无明文。另用 gated 本地服务器下载 256KiB：进入 downloading→pause→读文件无明文→放行→resume→completed→文件逐字节一致→读文件无明文。 |
| `TestH03RestartRehydratesRefsAndExplicitFailure` | 第一进程 add 暂停 ref 任务后 Destroy；第二进程新 `Engine` 注册 hostOps 后 Start：`ResolveSecret(hdr-restart,"headers")` 调用 1 次，resume 成功、服务端收到重解析头，tasks.json 无明文。第三进程不注册 hostOps 启动：resume 返回 `E_UNSUPPORTED`（逐项错误，未运行）；随后 `SetHostOps` 再 resume 成功完成；tasks.json 始终无明文。 |
| `TestH03LegacyPlaintextScrubbedOnStart` | 构造旧版 tasks.json（及 bak1）含 `headers`/`proxy` 明文且无 ref：Start 后主文件与备份链均无明文；该任务保留为 paused，resume 返回 `E_STATE` 显式错误。 |
| `TestH03BackupPlaintextScrubbedWhenPrimaryClean` | 主文件无明文、bak1 含旧明文：Start 后 bak1 明文被清除，同时保留非敏感任务行（`legacy-bak`）供恢复。 |

桌面直接传值回归（既有 scheduler 测试，保持通过）：`TestHeaderPersistRestoreRoundTrip`（`scheduler_header_test.go:152-178`，无 ref 的 Header 落盘并经 scheduler 重启恢复一致）、`TestUpdateTaskPersistRestoreProxy`（`scheduler_edit_test.go:576-590`，直接 proxy/header 落盘与恢复一致）。

执行命令与退出码（工作目录 `XDownload`，`$env:CGO_ENABLED='0'`）：

```powershell
go test -count=1 -run 'TestH03' -v ./internal/enginefacade/...
# => 4/4 PASS，ok ... 2.959s；EXIT=0

go test -count=1 ./internal/enginefacade/... ./internal/engineffi/... ./cmd/xdengine-adapter/... ./internal/core/scheduler/... ./internal/core/persist/...
# => ok enginefacade / engineffi / xdengine-adapter / scheduler / persist；EXIT=0（enginefacade 测试数 17）

go test -count=1 ./internal/enginefacade/... ./internal/engineffi/... ./cmd/xdengine-adapter/...
# => ok 三个包；EXIT=0

go vet ./internal/enginefacade/... ./internal/engineffi/... ./cmd/xdengine-adapter/... ./internal/core/scheduler/... ./internal/core/persist/...
# => 无输出；EXIT=0

go build ./internal/enginefacade/... ./internal/engineffi/... ./cmd/xdengine
# => 无输出；EXIT=0
```

- 兼容性：`hostops_test.go` 的 `TestHostSecretResolveHeadersAndProxy` 保持通过（resolveSecret 语义与返回码未变；`resolveTaskSecrets` 仅拆出 `resolveTaskSecretsWith(ops, ...)` 供恢复路径复用）。

### H-03-5 剩余风险与限制

1. **旧版明文清理仅在 `enginefacade.Start` 的移动端数据目录触发**（`mobile` 引擎私有 `filesDir/engine`）；桌面 scheduler 直接传值的持久化行为按要求保持原样，桌面数据文件若含直接传入的 headers/proxy 不经过该迁移逻辑。
2. **主快照写入失败的极端窗口**：迁移时 `ScrubPersistedSecrets` 依赖 `persist + Flush` 成功；若磁盘满/只读导致写失败，主文件可能仍保留旧明文（备份链已被清理）；该场景与 persist 现有失败语义一致（dirty 保留、下拍重试），本轮未额外引入新的重试通道。
3. **日志面**：`scheduler_edit.go` 代理构建失败日志已脱敏；其它既有日志（如 scheduler 其他模块的 `editLogf`）与 Go 标准 `log` 未逐一审计；facade 路径无解析值日志。Android 侧 `resolveSecret` 日志只含 ref/字节数，SharedPreferences 仅信封密文。
4. **任务编辑（桌面 `UpdateTask`）**：若未来移动端开放任务编辑并针对带 ref 的任务直接改 header/proxy，`Task.HeadersRef/ProxyRef` 仍会令 persist 跳过写入；当前移动端契约未暴露 task.edit，P1 无此路径，后续开放时需在 edit 中清空对应 ref 或改走 SecretStore。
5. **恢复需要同一 ref 可解析**：新进程若宿主未注册 hostOps 或 SecretStore 中 ref 缺失/损坏，任务保持 paused，resume 逐项返回显式契约错误（`E_UNSUPPORTED`/`E_NOT_FOUND`/`E_INTERNAL` 等）并要求重试或重新 add；不会静默无头运行。
6. **设备侧未验证项**：本轮仅主机侧 Go 测试（httptest/本地 fake host），未开真机；`headersRef`/`proxyRef` 端到端（Android SecretStore→JNI→Go→tasks.json 实际设备路径）仍属 w10-secretstore-increment.md §6 的 UNVERIFIED 项，需后续 CH-A 窗口按既有 W2/W3 清单复验。

### H-03-6 给 LEAD 的决策选项

- **选项 A（推荐，已按此实现）**：H-03 本轮已修并具备主机侧测试证据；复审可将 H-03 从 UNVERIFIED 改为 PASS（设备侧 SecretStore 端到端项仍按 H-02/H-03 的既有 UNVERIFIED 清单保留，不混写）。
- **选项 B**：若 LEAD 要求“设备实机 tasks.json 零明文”作为 H-03 PASS 前置，则将 H-03 保持 UNVERIFIED 直至 CH-A 窗口补跑 `headersRef`/`proxyRef` 任务后 `run-as ... cat files/engine/db/tasks.json` 检索；代码修复与主机侧证据作为前置条件先归档。
- **选项 C**：若 LEAD 对旧版设备数据迁移策略（legacy 任务清除后 resume 返回 `E_STATE`、需重新 add）有不同口径，可改为保留旧任务并要求用户手动重填 ref；需 LEAD 书面确认后另行调整。

---

## 自检

- 禁用词自检：对本文件与本次新增/改动文件（`internal/enginefacade/facade.go`、`tasks.go`、`hostops.go`、`h03_persist_secrets_test.go`、`internal/core/scheduler/scheduler.go`、`scheduler_edit.go`、`internal/core/persist/persist.go`、`mobile/android/build/SHA256SUMS.txt`、本文件）按给定禁用词表做字面检索，新增内容 0 命中（既有代码注释中的历史用词未改动，与本次改动行无关）。
- 未触碰：APK 文件、Android 源码、脚本、契约、`build/symbols.txt` 与 `build/hostops*/symbols.txt` 内容均未改动；仅 `mobile/android/build/SHA256SUMS.txt` 前 3 行更新。
