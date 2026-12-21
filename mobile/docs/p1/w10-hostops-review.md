# W-10 hostops 独立复核（主机侧只读审查）

- 日期：2026-12-20
- 范围：工作区根/XDownload AGENTS、`w10-increment3/4.md`、`w10-chain-harness.md`、`cha-device-plan.md`、Android hostops/JNI/Go hostops 与 `cha-hostops-test.ps1`、`P1ChainHarness.kt`。
- 约束：未开真机、未执行 adb 设备命令、未改代码/脚本/构建产物；除本报告外未写入文件。

## 1. 结论摘要

**结论：需先修，暂不放行。** 阻断项 2 个：

1. **H1**：公共目标运行时，engine 按设计在 `files/downloads/.host-stage/<id>/<name>` 保留暂存文件；脚本按“全树同名叶子”判私有文件，**任何公共目标成功后都会误报 `private_dir_contains_public_file`，PASS 必被降为 FAIL**。
2. **H2**：`AndroidHostOps.deleteEntry` 未命中返回 `1`，Go 侧把任何非 0 结果映射为 `E_INTERNAL`；`remove(deleteFiles=true)` 先 abort 删除 pending 行，再 `DeleteEntry` 必然查不到行，导致宿主任务删除动作报错且任务残留。

建议同一轮一并修 M1–M5（判据误绿、异步提交竞态、预检分类、reverse 共享风险、权限弹窗导致的通知误归因），再进 CH-A。

## 2. 问题清单（按严重度）

### High

- **H1 私有文件判据误命中 `.host-stage` 暂存文件** — `mobile/android/scripts/cha-hostops-test.ps1:1495-1518`、`internal/enginefacade/tasks.go:258,276`、`mobile/docs/p1/w07-increment1.md:217`。
  - 问题：脚本用 `run-as ... find files -type f` 全树结果按叶子名等于 `PublicDirName` 判 `privatePresent`。公共目标固定写入 `files/downloads/.host-stage/<随机ID>/<name>` 暂存，且成功发布后保留到任务移除。
  - 触发：任意 `targetRef=mediastore:downloads` 下载（成功或失败）。结果：`privateTargetFilePresent=True`，`private_dir_contains_public_file` 必现。
  - 最小修正：只检查直接私有落点 `files/downloads/<PublicDirName>`（现有 `privProbe` 已覆盖），或严格排除 `.host-stage/` 且只匹配一层路径；不要按全树叶子名判定。

- **H2 `delete_entry` 未命中返回码与 Go 契约冲突** — `mobile/android/app/src/main/java/cn/xdownload/mobile/engine/AndroidHostOps.kt:205-210`、`cmd/xdengine/main.go:186-189`、`internal/enginefacade/tasks.go:574-591`、`cmd/xdengine/xd_engine.h:45-47`。
  - 问题：Android 未命中返回 `1`；`cHostOps.DeleteEntry` 对任何非 0 都返回 `E_INTERNAL`。`remove deleteFiles=true` 又先 `abortOpenHostLocked`（`close_file(commit=0)` 已删 pending 行），再 `DeleteEntry`。
  - 触发：对下载中、已失败或已 abort 的宿主任务执行移除并删文件。结果：文件已清理但动作报错，`sched.Remove` 未执行，任务残留；重试同样失败。
  - 最小修正：统一“删除幂等”语义——Android 未命中返回 `0`，或 Go 侧把“not found”映射为成功；补 `remove deleteFiles=true` 的宿主任务回归用例。

### Medium

- **M1 公共判据可绕开 MediaStore 主证据而假绿** — `cha-hostops-test.ps1:465-474,1529-1591`。
  - 问题：首次 query 非 0 时会退化到无 `is_pending` 查询；公共判据对 `publicQuery.Result.ExitCode!=0`、`publicRow==null` 只记 WARN，随后仅凭文件可见性+哈希即可 PASS；`isPendingConfirmedBy=file_visibility` 同样不足以证明 pending 已清除。
  - 触发：content query 失败、行被隐藏或列不支持。结果：hostops/MediaStore 写入证据缺失仍可能出绿。
  - 最小修正：公共目标要求 query `exit=0` 且匹配行存在；`is_pending` 仅在“列确实不支持”的明确分支降级，并把该分支记为弱证据/UNVERIFIED，不应静默等同 PASS。

- **M2 PASS 与宿主 commit 异步，存在误红竞态** — `P1ChainHarness.kt:322-330`、`internal/enginefacade/facade.go:553-565`、`internal/enginefacade/hostops.go:321-365`、`cha-hostops-test.ps1:1529`。
  - 问题：harness 观察到 scheduler `completed` 即写 PASS；`publishHostTask` 是随后异步执行 `io.Copy → Sync → Close → CloseFile(commit=true)`。脚本在 PASS 后单次查公共行/文件，无等待。
  - 触发：后台发布尚未完成或较慢。结果：可能读到缺文件/仍 pending，产生误 FAIL。
  - 最小修正：脚本在 PASS 后轮询公共行直到 `is_pending=0` 且文件存在、哈希匹配（设 10–15s 上限）；更彻底是 harness 在 PASS 前等待 host commit 状态。

- **M3 fixture 端口占用被误判为 FAIL 而非 ABORT** — `cha-hostops-test.ps1:1277-1280,1632-1645`。
  - 问题：启动 fixture 前已设 `Stage='run'`；端口被占或 `/healthz` 失败进入 catch 后，按 `run` 记 FAIL、exit 1。文档约定这些预检问题是 ABORT、exit 2。
  - 触发：`18766` 被占用或 fixture 启动失败。结果：窗口被记作产品失败，消耗真机时间。
  - 最小修正：fixture 启动与健康检查保持在 preflight stage，或为端口/健康失败输出专用 ABORT 分支。

- **M4 预存 `adb reverse` 映射可能被脚本清理** — `cha-hostops-test.ps1:1298-1303,1057-1061`。
  - 问题：脚本直接执行 `reverse tcp:P tcp:P` 并置 `ReverseAdded=true`，未先记录同端口映射是否原本存在；清理时无条件删除该端口映射。
  - 触发：共享设备已有同端口 reverse。结果：可能删除其他会话的映射，与项目“只删本会话自己的映射”红线冲突。
  - 最小修正：添加前查 `reverse --list`；若 `tcp:P` 已存在则直接 ABORT；只有本轮新成功添加的映射才在 finally 删除。

- **M5 权限弹窗未处理时，通知判据形成硬失败且归因易错** — `cha-hostops-test.ps1:1333-1335,1364-1372,1602`。
  - 问题：`sdk<33` 时 `notificationExpected=True` 与权限态无关；弹窗步骤的非 `allowed` 状态均不阻断。若弹窗未识别/未点击，通知被系统拦截，后续 `completion_notification_not_found` 直接使整条链 FAIL。
  - 触发：权限弹窗出现延迟、`uiautomator dump` 失败或按钮识别条件未命中。结果：把环境/权限问题记成产品通知缺陷，并可能阻断 hostops 主链结论。
  - 最小修正：把通知判据与 hostops 判据分开；当 `PERMISSION_DIALOG` 非 `allowed` 且 `dumpsys package` 未授予时，通知项记 `UNVERIFIED(permission)`，主链只按 hostops/文件判据出结论。

- **M6 进程被杀/commit 失败会留下隐藏 pending 行** — `AndroidHostOps.kt:120-143`、`EngineService.kt:120-134`。
  - 问题：`closeFile` 仅从内存 `entries` 取记录；`commit=true` 的 update 返回 0 行时记录已被移除但行仍是 `IS_PENDING=1`；进程在 `openWrite` 到 `closeFile` 之间被杀时没有回调；服务启动时没有 pending 行回收。
  - 触发：强杀进程、异常退出、MediaProvider update 返回 0 行、abort 删除返回 0 行。结果：`Download/XDownload/` 下留下其他应用不可见的 pending 行，长期无回收。
  - 最小修正：App 启动时查询本应用在 `Download/XDownload/` 下的 pending 行并清理/记数；commit 失败保留可重试定位信息；至少在日志/资源中记录 pending 遗留。

### Low

- **L1 内存表键含 fd，重复 relPath 并发时有覆盖竞态** — `AndroidHostOps.kt:49-50,105,120,269`、`tasks.go:239-247`。
  - 触发：任务 A 发布 `Close(fd)` 后到 `closeFile` 回调前，任务 B 同 relPath `openWrite` 复用同一 fd（宿主目标未做冲突策略）。
  - 结果：B 的 Entry 覆盖 A，A 的 closeFile 可能提交 B 的 row，B 随后找不到记录。
  - 最小修正：用 uri 作键或加单调序号，重复键时保留旧 entry 并走 relPath 查询兜底。

- **L2 文件名/子目录仅做遍历校验，MediaStore 归一化规则未覆盖** — `settings.go:147-154`、`AndroidHostOps.kt:324-332`。
  - 触发：文件名含控制字符、冒号等 MediaProvider 可能替换的字符。结果：实际 `DISPLAY_NAME` 与 relPath basename 可能不同，delete fallback 精确查询失配。
  - 最小修正：进入 JNI 前按 MediaStore 规则拦截/转义，或从 insert 后回读实际 `DISPLAY_NAME` 建立映射。本轮 `p1-chain.bin` 不受影响；中文名经 UTF-8/UTF-16 链路可透传。

- **L3 下载中通知抓取时机偏晚，常见 miss** — `cha-hostops-test.ps1:1386-1394`、`P1ChainHarness.kt:178-180`、`EngineService.kt:290-307`。
  - 触发：脚本首次 1s 轮询看到 `downloading` 后才截图并抓通知；harness 见 `completedBytes>0` 后立即 pause，paused 不计 active，通知文本已离开“下载中”。
  - 结果：`progress_notification=miss` 属正常时序，不应作为失败；该项本来就是非硬判据。
  - 最小修正：保持非判据；若要提高命中，可在 `am start` 后并行高频抓取，或让 harness 暂停前保留可观察窗口。

- **L4 连续 `GetMethodID` 后才检查异常** — `native/xdhost_jni.cpp:559-578`。
  - 触发：未来方法签名变更导致首个 `GetMethodID` 失败，后续 JNI 调用仍带 pending exception 执行。当前四个签名匹配，本轮不会触发。
  - 最小修正：每次 `GetMethodID` 后立刻 `ExceptionCheck/ExceptionClear` 并清理缓存。

## 3. 已排除项（核对无误）

- **targetRef 链路**：`NewTaskSheet.kt:184-187,217-218` 写入 `mediastore:downloads`；`MainActivity.kt:227-232` → `TaskAddOptions`；`EngineJson.kt:98-116` → `task.add.options.targetRef`；`EngineTaskRepository.kt:71-77` 透传。链路成立。
- **relPath 构造一致**：Go `tasks.go:242-247` 用 `relDir` + `opts.fileName`（缺省 URL basename）；`hostops.go:278-283` 拼 `relDir/name`；Android `relativePathFor` 得 `Download/XDownload/<relDir>/`，basename 为 `DISPLAY_NAME`。根目录、子目录、中文名路径语义一致。
- **RELATIVE_PATH trailing slash**：`AndroidHostOps.kt:312-318` 始终生成带尾部 `/` 的 `Download/XDownload/`；MediaStore 文档与常规输出均带尾部 `/`。脚本 `Select-PublicMediaRows` 先 `Trim('/')` 比较，query/清理不因尾部斜杠失配；`deleteEntry` fallback 用同一带 `/` 值。真机 ROM 行为仍属 UNVERIFIED。
- **fd 关闭顺序**：`hostops.go:291-298`（abort）与 `348,365`（publish）均先 `Close(fd)` 再 `CloseFile`；`fd` 只作标识，Android `closeFile` 未再读写/关闭 fd。符合头文件约定。
- **常规失败/移除/销毁的 abort 覆盖**：失败终态 `facade.go:560-565` 触发 `commit=false`；`remove` `tasks.go:581-593` 先 abort；`Destroy` `facade.go:439-444` 遍历 abort 并等 hostWG。正常回调生命周期内会清理 pending 行（进程强杀例外见 M6）。
- **JNI 结构体/签名**：`xdhost_jni.cpp:585-591` 与 `xd_engine.h:57-66` 字段顺序一致；四个函数指针的 `int64_t/int/char*/size_t` 类型一致；Kotlin 四个方法名与 JNI 签名 `(String,String,J)I`、`(String,String,IZJ)I`、`(String,String)I`、`(String,String)String` 一致。
- **JNI 全局引用与回调线程**：`g_host_refs` 按 handle 保存 global ref，`nativeDestroy` 在 `xd_destroy` 返回后才释放（`607-624`）；重复注册的旧 ref 也保留到 destroy。回调用 `GetEnv`/`AttachCurrentThread`，自动 detach；局部 jstring 均释放，异常后 `ExceptionClear`，返回值映射与文档一致。未发现 High 风险 JNI 缺陷。
- **content query 解析**：标准输出 `Row: 0 key=value, ...` 与 `ConvertFrom-MediaStoreRows`（`186-195`）匹配；`is_pending` 是 API 29+ MediaStore 列，`Get-PublicMediaPendingState` 接受 `0/1/true/false/空`。EMUI 实机输出未取证，属 UNVERIFIED。
- **sha256sum 与回退**：设备侧此前已成功跑过 `run-as ... sha256sum`（`evidence/cha-chain-20261220-1031/sha256-device.txt`）；脚本公共路径优先 `sha256sum`，失败回退 `adb exec-out cat` 到主机临时文件再算，6MiB 体量可行且 `exec-out` 不经过 TTY 换行转换。
- **公共路径与 `_data`**：`Resolve-PublicDownloadCandidates` 优先 `_data`，并回退 `/sdcard/Download/XDownload/<name>` 与 `/storage/emulated/0/...`；`Test-PublicDataPath` 对 `_data` 做尾部路径约束。`/sdcard` 与 `/storage/emulated/0` 互为同一卷，覆盖合理。
- **P1ChainHarness targetRef**：`P1ChainHarness.kt:67-69,116-118` 读取并 trim `xdP1Target`；空串走 `options=null`，非空构造 `TaskAddOptions(targetRef=...)`；`EngineJson` 只写 targetRef，conflict 保持默认。
- **通知分块解析**：窗口 4 `dumpsys-notification.txt` 实际存在 `Notification List:` → `Lights List:` 边界，`Test-TaskNotificationPresent` 在该边界内匹配 `NotificationRecord` 与 `xd_tasks`，不会把 `AppSettings` 的 channel 定义算命中；`Test-ProgressNotificationPresent` 同样按活动块匹配。
- **时长预算**：6MiB/512KiB/s≈12s + 暂停冻结≥2s + 弹窗最多 10s + adb 开销，`-TimeoutSec 90` 与 harness 90s 上限可覆盖；主要风险是 M2 的提交竞态，不是总时长。

## 4. 对下一窗口的建议

1. **先修 H1/H2**，并扩 `-SelfTest`：`.host-stage/<id>/<name>` 不得计入私有文件；公共判据必须要求 `publicMediaRowFound=True` 且 `is_pending=0`；端口占用与 reverse 预存映射应走 ABORT 分支。
2. 公共判据按“三证齐全”判 PASS：MediaStore 行存在 + `is_pending=0` + 设备侧哈希等于 `expectedSha256`；`publicMediaRowFound=False` 或 query exit≠0 时记 FAIL/UNVERIFIED，不按文件可见性直接放行。
3. 窗口 runner 先看 `PERMISSION_DIALOG`：若非 `allowed` 且 `dumpsys package` 未授予，`completion_notification_not_found` 记环境/权限项，不归因 hostops；`progress_notification=miss` 不作失败。
4. `privateTargetFilePresent` 必须按直系 `files/downloads/<name>` 判定；看到 `.host-stage` 路径不算 private fallback 证据。
5. 进入窗口前检查 `result.json.resources.cleanupIssues`、`only_real_package=True`、`public_test_file_remaining=False`；若端口或 reverse 预检命中，直接 ABORT 并释放，不安装 APK。

## 5. 自检

- 禁用词自检：按任务给定 14 词表对本报告全文做字面子串检索，0 命中（范围：本报告；维度：字面量）。
