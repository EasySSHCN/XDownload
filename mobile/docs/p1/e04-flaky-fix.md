# E-04 组合测试偶发失败查因与修复（enginefacade Windows 句柄 / H-03 超时）

- 日期：2026-12-20
- 角色：`e04-test-flaky` 子代理（短任务）
- 范围：仅测试文件（`internal/enginefacade/*_test.go`、`internal/engineffi/hostops_test.go`）；生产代码零改动；未开真机、未执行 adb/hdc；未 commit/push。
- 证据目录：`mobile/android/build/e04-flaky-fix/`（各轮日志与独立复现程序 `handle-repro/`）。

## 1. 现象（来源 `e04-final-build.md` §1.1）

- 组合跑首轮：`enginefacade` FAIL 600.955s，`panic: test timed out after 10m0s`，running tests: `TestH03RefSecretsNotPersistedAndLifecycle (9m48s)`；其余四包 ok。
- 组合跑复跑：`enginefacade` FAIL 9.605s，`panic: The handle is invalid.`，栈顶 `internal/poll.(*FD).cancelIO` ← `net/http.(*connReader).backgroundRead`。
- H-03 单跑与 enginefacade 单包复跑均 PASS。

## 2. 复现

工作目录 `XDownload/`，`$env:CGO_ENABLED='0'`，Go `go1.26.11 windows/amd64`。

| 轮次 | 命令 | 退出码 | 耗时 | 关键输出 | 日志 |
|---|---|---:|---:|---|---|
| 修复前组合 #1 | 任务要求完整组合命令 | 0 | 38.70s | 五包 ok | `pre-round1-pass.log` |
| 修复前组合 #2 | 同上 | 0 | 31.02s | 五包 ok | `pre-round2-pass.log` |
| 修复前 `-count=5` enginefacade | `go test -count=5 ./internal/enginefacade/...` | 1 | 65.63s | 3 个失败（见下） | `pre-count5-fail.log` |
| 修复前 `-race` | `CGO_ENABLED=0 go test -race ./internal/enginefacade/...` | 2 | — | `-race requires cgo`；`CGO_ENABLED=1` 时 `cgo: C compiler "gcc" not found` | `race-attempt.log` |

`pre-count5-fail.log` 逐行证据：
- L1-L2：`TestE04ConflictAskPolicy` — `probe failed ... dial tcp 127.0.0.1:54057: connectex: ... actively refused it`（服务器存活期间监听套接字被外部关闭）。
- L3-L4：`TestHostSecretResolveHeadersAndProxy` — `写盘失败 offset=0: write ...\work\h.bin: The handle is invalid.`
- L5-L6：`TestE04ConflictAskPolicy` — `写盘失败 offset=0: write ...\work\fresh.bin: The handle is invalid.`

修复前本机空载组合跑 2 轮均通过，说明原记录两次失败依赖并发负载/GC 时机（原日志在 `mobile/android/build/e04-final/`）。

## 3. 根因

### 3.1 已排除

- **共享端口/全局 server/`t.Parallel`**：两包测试无 `t.Parallel`；每个用例用 `t.TempDir()` 独立 dataDir/workDir；HTTP 夹具全部 `127.0.0.1:0` 临时端口。
- **H-03 断言等待过短**：`waitCompleted` 上限 20s、`waitFor` 5s、`waitTaskState` 20s；首轮是整测试 600s 超时，栈在 `facade_test.go:164`（`waitCompleted` 内），不是断言超时。
- **E-04 maxConcurrent/queue 挂死**：修复后 `TestE04*` 在 `-count=10`、`-count=5` 全 PASS。
- **`t.Cleanup` 顺序本身**：服务器 `defer Close` 早于引擎 `Destroy` 属可改进点（已加固），但不产生 `The handle is invalid`。

### 3.2 实际根因（测试夹具跨用例二次关闭已复用的句柄）

1. 生产契约 `internal/enginefacade/hostops.go:26-30`：`OpenWrite` 返回 fd，**引擎用 `os.NewFile` 包装并关闭它**；`hostops.go:297/337/361` 即如此做。
2. 旧夹具 `internal/enginefacade/hostops_test.go`（修复前 L87/L89）：`fd := int(file.Fd())` 交给引擎，同时把原 `*os.File` 存进 `fakeHost.keep`；`internal/engineffi/hostops_test.go`（修复前 L35-L36）的 `ffiFakeHost.keep` 同型。
3. 引擎侧 `os.NewFile` 已对同一 HANDLE 执行 `CloseHandle`；夹具的 `*os.File` 从不 `Close`，只在用例内保活。用例结束 `fakeHost` 不可达后，GC 终结器 `runtime.SetFinalizer(f.file, (*file).close)`（`C:/go/src/os/file_windows.go:115`）再次 `CloseHandle` 同一句柄值。Windows 会复用句柄值，第二次关闭落在**后来的**测试文件、socket 或 httptest 监听套接字上。
4. 三类失败签名一一对应：`write ... h.bin/fresh.bin: The handle is invalid`（新下载文件句柄被旧终结器关掉）、`connectex ... actively refused`（监听套接字被关，`resilientServer` 正在重绑）、`cancelIO ... The handle is invalid`（在途 socket 被关后 `CancelIoEx` 拿到无效句柄）。
5. 独立复现 `handle-repro/main.go`（仅标准库）：`os.OpenFile` 取 fd → `os.NewFile(fd).Close()`（模拟引擎）→ 打开新文件（复用同一句柄值 `328`）→ 置空原 `*os.File` 并 `runtime.GC()` → 写新文件输出 `err=...: The handle is invalid`，与日志逐字一致。
6. 600s 超时（`go-test.log:1-3,150`）同族：在途文件/网络句柄被陈旧终结器关闭后，持久化/写入 goroutine 停在无效句柄路径，直到整包 10 分钟超时；当时未记录“具体哪个句柄值被复用”，此点为同源推断。

## 4. 修法（只动测试文件，断言强度不变）

1. `internal/enginefacade/hostops_test.go`
   - L58-L76：新增 `fixtureOpenFiles`（包级、带锁）与 `keepFixtureFile`；L87-L110 `OpenWrite` 交出 fd 后调用 `keepFixtureFile(file)`，删掉只保活到用例结束的 `fakeHost.keep`。夹具 `*os.File` 在测试二进制生命周期内始终可达 → 终结器不触发 → 引擎侧 `CloseHandle` 成为唯一一次关闭。
2. `internal/engineffi/hostops_test.go`
   - L25-L38 新增 `ffiFixtureOpenFiles`/`keepFFIFixtureFile`；L49 `OpenWrite` 调用之，删掉 `ffiFakeHost.keep`。
3. 清理顺序加固（防用例失败时 `httptest.Close` 等在途 handler 写阻塞）：
   - `internal/enginefacade/h03_persist_secrets_test.go` L42-L55（`proxySrv`/`gs` 用 `t.Cleanup` 且在 `newTestEngine` 之前登记）；
   - `internal/enginefacade/e04_test.go` L192-L201；`internal/enginefacade/e04_phase2_test.go` L20-L28、L188-L196（同样在 `newTestEngine` 前登记 server cleanup）。LIFO 下引擎先 `Destroy`（取消下载、关客户端连接），服务器后关闭。
4. 未删除/放宽任何断言；H-03/E-04 断言全部保留。

## 5. 验证（修复后，工作目录 `XDownload/`，`CGO_ENABLED=0`）

| 命令 | 退出码 | 耗时 | 关键输出 | 日志 |
|---|---|---:|---|---|
| 完整组合命令（第 1 次） | 0 | 37.26s | enginefacade 15.648s / engineffi 1.773s / adapter 3.199s / scheduler 29.818s / persist 2.709s 全 ok | `after-round1.log` |
| 完整组合命令（第 2 次） | 0 | 30.34s | enginefacade 15.584s / engineffi 2.401s / adapter 2.599s / scheduler 24.547s / persist 2.798s 全 ok | `after-round2.log` |
| `go test -count=1 ./internal/enginefacade/...` | 0 | 19.41s | `ok ... 14.481s` | `post-count1.log` |
| `go test -count=5 ./internal/enginefacade/...` | 0 | 69.01s | `ok ... 65.195s` | `post-count5.log` |
| `go test -count=10 -timeout 15m ./internal/enginefacade/...`（加压） | 0 | 132.74s | `ok ... 128.119s` | `count10-after.log` |
| `GOGC=5 go test -count=3 -timeout 5m ./internal/enginefacade/...`（强制高频 GC，加速终结器触发） | 0 | 46.43s | `ok ... 40.284s` | `gc5-after.log` |
| `go test -count=1 -v -run 'TestH03|TestE04' ./internal/enginefacade/` | 0 | — | H-03 4/4 PASS、E-04 5/5 PASS | `h03-e04-verbose.log` |
| `go test -count=1 ./internal/engineffi/...` | 0 | — | `ok ... 1.545s` | `engineffi-post.log` |
| `go vet ./internal/enginefacade/... ./internal/engineffi/...` | 0 | — | 无输出 | `vet.log` |
| `gofmt -l` 修改的 5 个文件 | 0 | — | 无输出 | — |
| `go test -race`（CGO_ENABLED=0 / 1） | 2 / 1 | — | `-race requires cgo`；`cgo: C compiler "gcc" not found` | `race-attempt.log` |

H-03/E-04 用例明细（`h03-e04-verbose.log`）：`TestE04MaxConcurrentGate` 0.11s、`TestE04ConnectionsWiring` 7.49s、`TestE04DefaultTargetRefSettingsAndTaskAdd` 0.07s、`TestE04InvalidStoredDefaultTargetRefRejected` 0.01s、`TestE04ConflictAskPolicy` 0.50s、`TestH03RefSecretsNotPersistedAndLifecycle` 1.30s、`TestH03RestartRehydratesRefsAndExplicitFailure` 1.54s、`TestH03LegacyPlaintextScrubbedOnStart` 0.07s、`TestH03BackupPlaintextScrubbedWhenPrimaryClean` 0.08s。

修复前基线对照：`pre-count5-fail.log` 同一 `-count=5` 出现 3 个失败；修复后同命令 0 失败，且 `-count=10`、组合跑 2 次、单包均 0 失败。

## 6. 剩余风险

- 根因是 Windows 句柄生命周期；修复以“夹具 `*os.File` 常驻到测试进程结束”消除二次关闭，代价是测试进程内少量对象常驻（句柄已由引擎关闭一次，不再重复关闭），仅影响测试二进制。
- `resilientServer` 在 accept 套接字真损坏时仍有“关旧监听→重绑同地址”的毫秒级窗口；修复后 2 次组合 + `-count=10` 未再触发 `actively refused`，若再现可继续把服务器重建改为对用例透明的重连重试。
- 600s 超时当时确切被复用的句柄值未落日志；当前归因基于同一 `ERROR_INVALID_HANDLE` 家族、夹具代码路径与独立复现。若后续无句柄错误仍偶发超时，应保留新的 goroutine dump 深挖 `persist.Store.flushLocked`/`Engine.tickLoop` 锁链。
- `-race` 因本机缺 C 编译器未执行（`race-attempt.log`），建议在装有 gcc 的机器补跑 `CGO_ENABLED=1 go test -race ./internal/enginefacade/...`。
