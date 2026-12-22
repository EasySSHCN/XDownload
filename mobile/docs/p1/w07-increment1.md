# W-07 第一增量 · 宿主回调 ABI + 存储 fd/密钥最小接线

- 日期：2026-12-20
- 角色：引擎子代理（W-07 第一增量 / W-07 hostops）
- 基线：`docs/手机端重构-P0裁定记录-20261220.md`、主方案 v1.1 §5.2（`xd_host_ops`）/§6（存储）、`mobile/contracts/README.md`（v1 冻结）、`mobile/docs/p1/w06-increment1.md`
- 范围：仅在 W-06 新增目录内改动：`internal/enginefacade/`、`internal/engineffi/`、`cmd/xdengine/`；另新增本文与 `mobile/contracts/README.md` §14 说明。`go.mod` 零改动；`mobile/spike/`、桌面入口、Android/Harmony 壳、`releases/`、`internal/core/scheduler`、`persist`、`rpc` 均零改动；未开真机/模拟器。

---

## 1. 文件清单与行数（改动后）

| 文件 | 行数 | 变更 |
|---|---:|---|
| `internal/enginefacade/errors.go` | 80 | 修改（+14）：补 `E_STORAGE_COMMIT`/`E_STORAGE_EXPORT`/`E_BAD_RESPONSE` 常量、18 码表 `knownErrorCodes`、retryable 默认值对齐 `errors.json` |
| `internal/enginefacade/facade.go` | 707 | 修改（+39）：Engine 增加 `hostOps/hostTasks/hostWG`；`Info` 按需追加 `storage:host`；`Destroy` 先 abort 未提交宿主条目并等待发布 worker；`observeLocked` 终态触发发布；`summaryLocked` 输出 host `targetRef/relPath` |
| `internal/enginefacade/tasks.go` | 487 | 修改（+78）：`task.add` 支持非 `private` `targetRef`（`open_write`）、`headersRef/proxyRef`（`resolve_secret` 一次解析+注入）、多 URL 失败回滚；`task.action remove` 接 `delete_entry` |
| `internal/enginefacade/hostops.go` | 404 | **新增**：`HostOps` Go 接口、`SetHostOps`、`NewHostError`、错误码前缀解析、`resolve_secret` 键/格式/校验、host 任务状态机、暂存发布 worker（`os.NewFile(uintptr(fd))` 写入+`close_file`）、`abortOpenHostLocked`、`HostTaskInfo` 诊断口 |
| `internal/enginefacade/hostops_test.go` | 446 | **新增**：4 个单测（host fd 下载+完成回调+删除回调、失败 abort、secret 头/代理注入与错误、缺 ops 与错误码映射/私有删除） |
| `internal/engineffi/engineffi.go` | 275 | 修改（+21）：`SetHostOps(h, ops)`（0/-1） |
| `internal/engineffi/hostops_test.go` | 136 | **新增**：经 `engineffi` 句柄路径的 `SetHostOps` 语义 + host 目标下载/删除端到端 |
| `cmd/xdengine/main.go` | 330 | 修改（+208）：C 结构体 `xd_host_ops`、静态 inline 转发函数、`//export xd_set_host_ops`、`cHostOps` 适配器、结构体拷贝生命周期（`hostOpsByHandle`，`xd_destroy` 时释放） |
| `cmd/xdengine/xd_engine.h` | 107 | 修改（+58）：`xd_host_ops` 结构体与语义注释、`xd_set_host_ops` 声明与所有权/线程约定、`xd_destroy` 说明 |
| `mobile/docs/p1/w07-increment1.md` | 本文 | **新增** |

新增代码合计（不含本文）：**986 行**（`hostops.go` 404 + `hostops_test.go` 446 + `engineffi/hostops_test.go` 136）；改动代码净增约 380 行。

---

## 2. C ABI 变化

### 2.1 选择：新增 `xd_set_host_ops`，保持 `xd_create(config_json)` 签名

```c
typedef struct xd_host_ops {
    void* userdata;
    int (*open_write)(void* ud, const char* target_ref, const char* rel_path,
                      int64_t size_hint, int* out_fd, char* err, size_t errlen);
    int (*close_file)(void* ud, const char* target_ref, const char* rel_path,
                      int fd, int commit, int64_t final_size);
    int (*delete_entry)(void* ud, const char* target_ref, const char* rel_path);
    int (*resolve_secret)(void* ud, const char* ref, const char* key,
                          char* out_value, size_t out_len);
} xd_host_ops;

int32_t xd_set_host_ops(xd_handle h, const xd_host_ops* ops);
```

- **为何保持 `xd_create` 原签名**：主方案 §5.2 草案是 `xd_create(config_json, host_ops)`；本增量把 host ops 作为独立注册函数追加。理由：① W-06 全部既有测试与调用方（`engineffi.Create(config)`、`xd_create(const char*)`）零适配；② 宿主可先 create 再注册（JNI/NAPI 垫片初始化顺序更灵活）；③ 只追加符号与结构体类型，属兼容变更。
- **ABI 版本**：`xd_abi_version()` 保持 `1`（既有函数签名/信封/句柄语义零变更，仅追加导出函数与类型）。`xd_engine.h` 注释与 `README.md` §14 已记录。
- **返回值**：`xd_set_host_ops` 成功 `0`；`h==0`、未知/已销毁句柄、结构体拷贝分配失败返回 `-1`；`ops==NULL` 清除回调表并返回 `0`（未知句柄仍 `-1`）。
- **结构体拷贝**：`xd_set_host_ops` 内部 `malloc + memcpy` 复制结构体内容（函数指针 + userdata），调用方返回后即可释放自己的 struct；库内拷贝在 `xd_destroy` 时统一释放（同一句柄多次注册的旧拷贝保留到 destroy，避免在途任务引用悬空）。
- **为什么未加 `commit_dir`/`size` 字段**：本增量按任务给定的 4 个回调 + `userdata` 落地；`commit_dir`（BT 多文件原子提交）留待下一增量，届时按“结构体只追加带 size 参数”的规则评审。

### 2.2 符号表验证（NDK r27c，c-shared，Android arm64）

`llvm-nm -D --defined-only` 命中 8 个导出：`xd_abi_version`、`xd_create`、`xd_set_host_ops`、`xd_call`、`xd_subscribe`、`xd_unsubscribe`、`xd_destroy`、`xd_free`。

---

## 3. 所有权 / 线程 / 生命周期约定

| 项 | 约定 |
|---|---|
| 回调线程 | `open_write`/`delete_entry`/`resolve_secret` 在 `task.add`/`task.action` 调用线程执行（facade 持内部锁）；`close_file` 在完成/失败后的发布 worker goroutine 执行。宿主实现须线程安全。 |
| 重入 | 回调内不得同步回调同一句柄的 `xd_call`/`xd_set_host_ops`/`xd_destroy`（与事件回调同规，避免锁重入）；只做投递/IO 即可。 |
| `userdata` 生命周期 | 须存活到 `xd_destroy(h)` 返回；即使中途 `xd_set_host_ops(h, NULL)` 或替换，在途回调仍可能使用旧 `userdata`。 |
| fd 所有权 | `open_write` 返回的 fd **归引擎所有**；宿主须用 `detachFd()`/`dup()` 等方式交出独占所有权。引擎以 `os.NewFile(uintptr(fd), rel_path)` 包装，写入/提交后由引擎 `Close()`。 |
| `close_file.fd` | 仅作标识回传；调用 `close_file` 前引擎已关闭 fd，宿主不得在该回调中再读写/关闭它，只做元数据提交（MediaStore `IS_PENDING=0`）或半成品清理。 |
| `close_file.commit/final_size` | `commit=1`：`final_size` = 实际写入 fd 的字节数（`io.Copy` 返回值）；`commit=0`：`final_size` = 暂存目录中部分数据大小（无暂存文件时为 0）。 |
| `xd_destroy` | 停止引擎（flush）→ 对仍处 `open` 的宿主任务逐个 `Close()` fd 并 `close_file(commit=0, final_size=暂存大小)` → `WaitGroup.Wait()` 等在途发布 worker → 排空事件 → 释放句柄与 host ops 拷贝。返回后不再有该句柄的宿主回调。 |
| `engine.stop` | 已暂停/运行中的宿主任务保持 fd 打开、暂存保留；下次 `engine.start` 后任务恢复为 paused，可继续 `resume`（同一句柄实例内）。 |

---

## 4. 存储接线（最小可跑 HTTP 单文件）

### 4.1 路径

- `task.add.options.targetRef` 非空且非 `"private"` → 走宿主存储；省略时取 `settings.defaultTargetRef`（当前设置校验只放行 `private`，故等价于 private）。
- 未注册 host ops 时非私有 `targetRef` 返回 `E_UNSUPPORTED`（既有 W-06 测试行为保持一致）。
- `relPath = relDir + "/" + name`（`relDir` 经 `cleanRelDir`；`name` 取 `options.fileName`，缺省按调度器 `guessName` 同口径从 URL 推导，空/`.`/`..` 回落 `download.bin`）。
- 宿主任务在 `task.add` 时即调用 `open_write(targetRef, relPath, size_hint=0)` 拿 fd；`TaskSummary.targetRef/relPath` 输出宿主目标与相对路径（而非私有暂存路径）。
- **暂存发布（staging fallback）**：受“仅改新增目录、零改动 `internal/core/scheduler`/`segmenter`”约束，既有下载链路只按路径打开目标文件；本增量让调度器把数据写到 `<workDir>/.host-stage/<随机ID>/<name>`，到达终态后由发布 worker 打开 fd 对应的 `os.File`：`Truncate(0)` → `Seek(0)`（`io.Copy` 从文件头写入）→ `Sync()` → `Close()` → `close_file(commit=1, final_size=n)`。下载完成前数据不进入宿主 fd；这对应主方案 §6.3 的暂存回退口径，后续增量可换直写。
- 任务完成（`StateDone`→契约 `completed`）触发 `commit=true`；任务失败（`StateError`→契约 `failed`）触发 `commit=false`（引擎关闭 fd 并调用 `close_file`，目标零写入）。
- 发布失败（暂存读失败/Truncate/Write/Sync/Close 失败）时，引擎仍以 `commit=false` 调 `close_file`，并发出 `engine.warning {code:"W_HOST_WRITE", detail:"..."}`；`close_file(commit=true)` 失败映射 `E_STORAGE_COMMIT` 并同样发告警。任务在调度器侧仍为 completed（状态机归属既有 scheduler，本增量零改动）。
- `task.action remove`：
  - `deleteFiles=false`：若该任务仍处 `open`，先 `Close()` + `close_file(commit=0)`，再 `scheduler.Remove`（目标保留）。
  - `deleteFiles=true`：未注册 host ops → 逐项 `ok:false` + `E_UNSUPPORTED`（W-06 行为）；已注册 host ops → 先 abort `open` 任务（`close_file(commit=0)`）→ 调 `delete_entry(targetRef, relPath)`（含私有目标 `targetRef="private"`，`relPath` 取摘要）→ 成功后 `scheduler.Remove`；`delete_entry` 失败则该项 `ok:false` 且任务保留。若任务正处 `publishing`，返回 `E_STATE` 避免与发布 worker 竞争。
- 多 URL `task.add`：逐个建任务；任一 `open_write`/`AddURIOpts`/`Start`/`Pause` 失败时，对本次已建的宿主任务执行 `close_file(commit=0)` + `scheduler.Remove` 回滚（私有任务保持 W-06 既有行为）。

### 4.2 密钥接线（`headersRef` / `proxyRef`）

- 非空 `headersRef`/`proxyRef` 且未注册 host ops → 对应 `E_UNSUPPORTED`（既有测试保持通过）。
- 每次 `task.add` 调用对每个 `ref` 调用一次 `resolve_secret`（“取一次”，多 URL 共享同一次结果）：
  - `headersRef` → `key="headers"`；值约定：空串/`null` 表示无请求头；否则为 JSON 对象字符串 `{"Header-Name":"value",...}`（header 名按 RFC 7230 token 校验，值禁 CR/LF/NUL）。非法 JSON/非法名值 → `E_INVALID`。结果作为 `scheduler.TaskOpts.Header` 注入（探测/分片/HLS 链路复用既有 `t.Header`）。
  - `proxyRef` → `key="proxy"`；值约定：空串表示无代理；否则须为 `http/https/socks5/socks5h` 且含 host 的 URL，非法 → `E_INVALID`。结果写入 `t.Proxy`（既有 `clientFor` 任务级代理缓存消费）。
  - 回调错误映射：`*Error` 原样透传；Go 侧普通 error 走 ops 默认码（resolve 默认 `E_STORAGE_PERMISSION`）；C 侧返回码：`1→E_NOT_FOUND`、`2→E_STORAGE_PERMISSION`、`3→E_LIMIT`（缓冲区 8192B）、其他非零→`E_INTERNAL`。
- **明文落盘口径**：facade 自身零写入（`settings.json` 等不包含解析值，测试断言）；解析值仅驻留内存于任务字段。**已知残留**：既有 `scheduler.persist` 会把 `Task.Header`/`Task.Proxy` 原样写入 `<dataDir>/db/tasks.json`（W-06 文档 §8 已标注）；脱敏/清除需改 `internal/core/scheduler` 的 `persist`/`UpdateTask`，超出本增量允许改动范围，列为 §9 未完成项。宿主 `resolve_secret` 每次只返回 `ref` 对应的当前值，任务文件中的残留由宿主私有数据目录权限保护，待后续增量在 scheduler 层收敛。

---

## 5. 错误映射（宿主回调 → 契约码）

| 来源 | 规则 |
|---|---|
| `open_write` 返回非零 | `err` 缓冲区文本若以契约码开头（`E_STORAGE_PERMISSION: denied` / `E_DISK_FULL` 等 18 码之一）→ 该码 + 余下文本为 detail；否则 `E_INTERNAL` + 原文。`out_fd<0` → `E_INTERNAL`。 |
| `close_file` 返回非零 | `commit=1` → `E_STORAGE_COMMIT`（retryable=true，对齐 `errors.json`）；`commit=0` → `E_INTERNAL`。同时发 `engine.warning W_HOST_WRITE`。 |
| `delete_entry` 返回非零 | `E_INTERNAL`（detail 带 `delete_entry:` 前缀）；该项 `ok:false`，任务保留。 |
| `resolve_secret` | 见 §4.2；缺 ops → `E_UNSUPPORTED`。 |
| Go 接口注入 | 回调返回 `*enginefacade.Error` 时原样使用其 code；普通 error 用该 ops 默认码（open_write/resolve → `E_STORAGE_PERMISSION`；delete_entry → `E_INTERNAL`）。 |

---

## 6. 测试与构建命令（命令 + 退出码 + 关键输出）

执行目录：`XDownload/`；环境：Windows x64、Go `go1.26.11 windows/amd64`、`CGO_ENABLED=0`（纯 Go 测试）。

1. 格式：
```powershell
cd XDownload
gofmt -l internal\enginefacade internal\engineffi cmd\xdengine
```
退出码 `0`（无输出）。

2. 单测（要求命令）：
```powershell
cd XDownload
$env:CGO_ENABLED='0'
go test -count=1 -v ./internal/enginefacade/... ./internal/engineffi/...
```
退出码：`0`。输出：
```text
--- PASS: TestLifecycleInfoStartStopEvents (0.01s)
--- PASS: TestTaskAddListGetActionDownload (0.31s)
--- PASS: TestTaskListPaginationAndSort (0.09s)
--- PASS: TestSettingsGetPatchPersistence (0.02s)
--- PASS: TestEventsResyncAndRetention (0.03s)
--- PASS: TestUnsupportedAndValidationErrors (0.03s)
--- PASS: TestHostTargetDownloadPublishesToFdAndDeleteCallback (0.16s)
--- PASS: TestHostTargetFailureAbortsFd (0.10s)
--- PASS: TestHostSecretResolveHeadersAndProxy (0.22s)
--- PASS: TestHostMissingOpsErrorsAndDeletePrivate (0.03s)
ok  	github.com/xdownload/xdownload/internal/enginefacade	2.033s
--- PASS: TestAbiAndCreateConfig (0.00s)
--- PASS: TestCallEnvelopesAndPayloadLimit (0.03s)
--- PASS: TestSubscribeEventsAndUnsubscribe (0.22s)
--- PASS: TestConcurrentCalls (0.00s)
--- PASS: TestSetHostOpsThroughFFI (0.25s)
ok  	github.com/xdownload/xdownload/internal/engineffi	1.507s
```
（W-06 原有 6+4 个用例全部保持 PASS。）

3. vet / build：
```powershell
cd XDownload
$env:CGO_ENABLED='0'
go vet ./internal/enginefacade/... ./internal/engineffi/...
go build ./internal/enginefacade/... ./internal/engineffi/... ./cmd/xdengine
```
退出码均为 `0`。

4. c-shared 交叉编译验证（Android arm64，NDK r27c；产物写 `%TEMP%`，未入仓库）：
```powershell
cd XDownload
$ndk='C:\Users\ZhenAn\AppData\Local\Android\Sdk\ndk\android-ndk-r27c\toolchains\llvm\prebuilt\windows-x86_64\bin'
$env:CC="$ndk\aarch64-linux-android24-clang.cmd"
$env:CXX="$ndk\aarch64-linux-android24-clang++.cmd"
$env:CGO_ENABLED='1'; $env:GOOS='android'; $env:GOARCH='arm64'
go build -buildmode=c-shared -trimpath -ldflags '-s -w -checklinkname=0' -o "$env:TEMP\xd-w07-cshared\libxdengine.so" ./cmd/xdengine
```
退出码 `0`；产物 `libxdengine.so` 28,456,432 字节，SHA-256 `318F5741B5A00F1EDC339444832C1305987F4CC669F70B64E7BBC196AE7C4046`（本次构建证据，环境相关，不入库）。导出符号（`llvm-nm -D --defined-only`，需用 `llvm-nm.exe`，`.cmd` 包装器在本机不存在）：
```text
xd_abi_version xd_call xd_create xd_destroy xd_free xd_set_host_ops xd_subscribe xd_unsubscribe
```

5. 未执行：真机/模拟器、设备通道、全仓库长测试、`go clean`、`releases/` 操作。

---

## 7. Android JNI 映射说明（留给 W-09/W-10 之后的下一增量）

- `EngineHost(JNI)` 在 `System.loadLibrary("xdengine")` 后，于 `xd_create` 成功后组一个 `xd_host_ops`：`userdata` 指向一个全局 `jobject`/结构体（保存 `JNIEnv` 缓存、`ContentResolver`、`SecretStore` 引用），4 个 C 回调经 `(*env)->CallXxxMethod` 调到 Kotlin。
- `open_write`：按 `target_ref` 前缀分派——`mediastore:*` 用 `ContentResolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values{RELATIVE_PATH=relDir, DISPLAY_NAME=name, IS_PENDING=1})` 后 `openFileDescriptor(uri,"rw")` 并 `detachFd()` 交 fd；`saf:<tree-uri>` 用 `DocumentsContract.createDocument`/`openFileDescriptor`；`picker:<uri>` 类似；失败在 `err` 写 `"E_STORAGE_PERMISSION: ..."` 等。
- `close_file`：`commit=1` 时按保存的 uri 把 `IS_PENDING` 置 0（SAF 无需额外提交）；`commit=0` 时 `ContentResolver.delete(uri)` 或关闭并清理暂存；`fd` 仅用于在宿主侧记录里定位条目，不再 `close`。
- `delete_entry`：MediaStore 走 `createDeleteRequest`/`delete`，SAF 走 `DocumentsContract.deleteDocument`；权限不足时返回非零（引擎侧该项 `ok:false`）。
- `resolve_secret`：Kotlin 侧 `SecretStore.get(ref)`（EncryptedSharedPreferences/Keystore 封装）按 `key=="headers"` 返回 JSON 对象串、`key=="proxy"` 返回 URL 串，写入 `out_value` 并 NUL 结尾；返回码按 §4.2。明文只在 JNI 调用期间过桥，引擎自有文件零写入（`tasks.json` 残留见 §4.2/§9）。
- `xd_set_host_ops` 在 `:engine` 服务 `onCreate` 中调用；`userdata` 全局引用在 `xd_destroy` 之后由 `EngineHost` 释放。
- 线程：回调可能来自 `:engine` 内 Binder 调用线程与发布 worker（Go 线程）；JNI 回调内用缓存的 `JavaVM*` `AttachCurrentThread`（首次），只做 IO/查询，不同步回调 `xd_call`。

---

## 8. 排除项（未采用方向与依据）

- **未改 `xd_create` 签名**：避免破坏 W-06 全部测试/调用方；`xd_set_host_ops` 可后置注册，且 ABI 版本保持 1。
- **未用 `/proc/self/fd/N` 符号链接让 scheduler 直写宿主 fd**：Windows 测试宿主无 `/proc`（本增量要求 `CGO_ENABLED=0` 可在宿主跑单测）；且宿主 fd 可能来自不可重开/流式的 provider，跨平台语义不一致；同时需要按任务伪造中间目录。改为私有暂存 + 完成时写入 fd，行为可在纯 Go 单测完整验证。
- **未改 `internal/core/scheduler`/`segmenter`/`persist`**：约束明确只动新增目录；因此直写、`close_file` 失败时翻转任务状态、`tasks.json` 敏感字段脱敏均留待后续增量（见 §9）。
- **未在 settings 放开非 `private` 的 `defaultTargetRef`**：本增量只接 `task.add.options.targetRef`；settings 校验与既有测试保持原样（§9）。
- **未加 `commit_dir`**：本增量按任务字段清单落地 4 回调；BT 多文件原子提交属下一增量。
- **未改 `mobile/contracts` schema/errors/生成物**：仅在 `README.md` 追加 §14 说明，`node mobile/tools/codegen/generate.mjs --check` 不受影响（零 schema 变更）。

---

## 9. 未完成项 / 已知限制

| 项 | 现状 | 后续 |
|---|---|---|
| `commit_dir` / BT 多文件原子提交 | 未加入 `xd_host_ops` 与 ABI | 下一增量：结构体只追加（带 size 参数）并评审，接 BT 多文件补偿事务 |
| 直写宿主 fd（流式/分段直写） | 现状为私有暂存 → 完成后整文件写入 fd（`io.Copy`），大文件完成时有一次整文件复制与额外磁盘占用 | 后续在 scheduler/segmenter 增加可注入的 `open/write` 钩子或平台 `*os.File` 直写；并接宿主能力探测（lseek/ftruncate/pwrite → `E_STORAGE_CAPABILITY` 与暂存决策） |
| Android/Harmony 宿主实现 | 仅有 C ABI 与 Go 测试 fake | W-09/W-10 之后的下一增量按 §7 实现 `EngineHost` JNI / NAPI 映射与真机验证 |
| `headersRef`/`proxyRef` 明文落盘残留 | facade 自有文件零写入；既有 `scheduler.persist` 仍把 `Task.Header`/`Task.Proxy` 写入 `tasks.json` | 后续改 `scheduler`/`persist`：敏感字段不落盘或仅存 ref；或任务终态后清零并重写 |
| 恢复/跨会话的宿主任务 | `hostTasks` 只在内存；进程重启后由 scheduler 恢复的任务按 `private` 处理（`TaskSummary.targetRef` 回落 `private`），fd 不重建 | 任务库需持久化 `targetRef/relPath`（新字段）并在恢复时按 `t.Dir/t.Out` 重绑暂存与宿主条目 |
| 宿主任务失败后 resume | 失败时已 `close_file(commit=0)` 并关闭 fd；再 `resume` 只写暂存，不会重新 `open_write`/提交 | 后续在 resume 路径检测 `phase==aborted` 时重新 `open_write`（同 relPath）并重置状态 |
| `close_file` 失败时任务状态 | 任务在 scheduler 中仍为 completed，仅 `engine.warning W_HOST_WRITE` + `HostTaskInfo.closeErr` | 需 scheduler 允许 facade 置 `error/degraded` 并保留 `work/` 可重试提交（依赖 `E_STORAGE_COMMIT` 语义） |
| `settings.defaultTargetRef` 非私有 | 仍 `E_UNSUPPORTED` | 可在 host ops 注册后放开并用于 `task.add` 缺省 `targetRef`；需同步改 settings 校验与测试 |
| `task.add` 多 URL 部分失败回滚 | 仅回滚本次已建宿主任务；先前私有任务保持 W-06 行为（保留） | 后续统一 `task.add` 事务语义 |
| 文件大小上限 / 参数校验 | `headers` 值经 64KB `xd_call` 上限约束；C 侧 secret 输出缓冲 8192B | 后续按实测调整缓冲与单测 |
| 暂存目录清理 | `.host-stage/<id>/` 在成功发布后保留到任务移除（`verifyTask` 异步读取需要）；`remove` 时随任务清理 | 后续在 scheduler 校验完成后回收或独立清理任务 |

**说明**：以上限制均为本增量文件范围与 40–50 分钟时间盒下的明确取舍，已在代码/头文件/README 中留注解。

---

## 10. 自检

- 禁用词自检：对本次新增/改动文件（`internal/enginefacade/*.go`、`internal/engineffi/*.go`、`cmd/xdengine/*`、`mobile/docs/p1/w07-increment1.md`、`mobile/contracts/README.md` §14）按任务禁用词表逐词 grep，结果见回执（0 命中）。
- 未触碰路径：`git status --short` 显示本增量仅在 `internal/enginefacade/`、`internal/engineffi/`、`cmd/xdengine/`、`mobile/docs/p1/`、`mobile/contracts/README.md` 内有变化；`go.mod` 零变化。
