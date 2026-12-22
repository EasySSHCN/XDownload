# W-03 存储 fd 能力矩阵（主机侧预研 · 日期 2026-12-19）

> 范围：W-03 主机侧预研与真机探测单。**本轮零真机操作、生产代码零改动**；矩阵中“预期”均为主机侧静态依据，**每格标注〔待真机确认〕**，真机窗口只做确认。
> 依据文件：
> - Android SDK platform 35：`B:\dev\android-sdk\platforms\android-35\android.jar`（`javap`）
> - Android SDK sources 35：`B:\dev\android-sdk\sources\android-35\android\provider\MediaStore.java`、`android\provider\DocumentsContract.java`、`android\os\ParcelFileDescriptor.java`、`android\content\Intent.java`
> - 既有壳代码：`android-shell/app/src/main/java/cn/xdownload/mobile/DownloadStore.kt`、`MainActivity.kt`
> - 鸿蒙 SDK（OpenHarmony Ets 26.0.1）：`C:\Program Files\Huawei\DevEco Studio\sdk\default\openharmony\ets\api\@ohos.file.picker.d.ts`、`@ohos.file.fs.d.ts`
> - 方案：`docs/XDownload手机端完全重构开发与设计方案.md` §6.1–6.3

## 1. 总览矩阵

图例：**支持·预期** = 文档/签名/源码层面预期成立；**条件支持·预期** = 依 provider/设备/API 而变；**不支持·预期** = 无对应机制；〔待真机确认〕= 本轮未实测；〔N/A主机〕= 主机侧无法给出预期。

| 能力 | MediaStore Downloads（API 29+） | SAF 目录树（ACTION_OPEN_DOCUMENT_TREE） | 鸿蒙 DocumentViewPicker（save/select URI） |
|---|---|---|---|
| 随机写 pwrite（指定偏移写） | 支持·预期：本地文件由 MediaProvider 返回文件型 fd，`"rw"` 打开后可 seek/写；依据 `ParcelFileDescriptor.parseMode`（"rw"=O_RDWR）与 `MediaStore.MediaColumns.DATA` 注释推荐 `openFileDescriptor`；**API 29 insert 后 `openOutputStream` 是否可用见下**〔待真机确认〕 | 条件支持·预期：本地 ExternalStorageProvider 返回文件型 fd，可随机写；云盘 provider 可为流式〔待真机确认〕 | 条件支持·预期：`fileIo.writeSync(fd, buffer, {offset})` 支持指定偏移写；Document URI 用 `fs.openSync(uri, READ_WRITE)` 得到的 fd 是否可偏移写〔待真机确认〕 |
| lseek | 支持·预期：同上，`Os.lseek` 作用于 fd；依据 Android fd 语义〔待真机确认〕 | 条件支持·预期：本地 fd 支持；流式 provider 失败〔待真机确认〕 | 支持·预期：`fileIo.lseek(fd, offset, whence)`（`@ohos.file.fs.d.ts:1689`）〔待真机确认〕 |
| ftruncate | 支持·预期：`Os.ftruncate`/`FileChannel.truncate` 作用于 fd〔待真机确认〕 | 条件支持·预期：本地 fd 支持〔待真机确认〕 | 支持·预期：`fileIo.truncateSync(fd, len)` 接受 `string \| number`（fd）（`@ohos.file.fs.d.ts:3430`）〔待真机确认〕 |
| 打开既有文件续写（非截断） | 预期支持：`openFileDescriptor(uri,"rw")` 非截断；已发布条目再打开是否需重取授权/是否受 API 29 限制〔待真机确认〕 | 支持·预期：对已创建子文档 URI `openFileDescriptor("rw")`，mtime/size 保留〔待真机确认〕 | 条件支持·预期：picker 返回的 save URI 每次保存是否生成新 URI、能否复开旧 URI〔待真机确认〕 |
| rename | 条件支持·预期：`ContentResolver.update` 改 `DISPLAY_NAME`（API 30+ 亦接受 `RELATIVE_PATH`）；同名冲突规则由系统决定〔待真机确认〕 | 条件支持·预期：`DocumentsContract.renameDocument`（API 21+），仅 provider 置 `FLAG_SUPPORTS_RENAME` 时可用〔待真机确认〕 | 条件支持·预期：`fileIo.rename`/`renameSync` 接受 path；对 Document URI 是否可用〔待真机确认〕 |
| mkdir | 预期不支持显式建目录：`MediaStore.Downloads` 无建目录 API，`RELATIVE_PATH` 在 insert 时隐式建子目录（`DownloadStore.kt:65`）〔待真机确认〕 | 支持·预期：`createDocument(resolver, parentDocUri, MIME_TYPE_DIR, name)`；依赖 provider `FLAG_SUPPORTS_CREATE`〔待真机确认〕 | 预期仅 path 可用：`fileIo.mkdir`/`mkdirSync`（`@ohos.file.fs.d.ts:1890,1918`）；对选择器目录 URI 是否可用〔待真机确认〕 |
| 原子提交 / IS_PENDING | 支持·预期：`IS_PENDING=1` insert，写完 update 为 0 才可见；依据 `MediaStore.java:1638-1649`（pending 仅 owner 可打开、发布或过期）；既有实现 `DownloadStore.kt:66,95`〔待真机确认〕 | **不支持·预期**：SAF 无 IS_PENDING/目录事务；靠临时名 → 重命名 → 失败清理补偿〔待真机确认〕 | **不支持·预期**：picker/fs 无 IS_PENDING；同样靠临时名改名补偿〔待真机确认〕 |
| 删除自家文件 | API 29 预期 `resolver.delete` 可删本应用创建项；API 30+ 预期仍可删本应用项；系统对 pending 记录清理有期限（`DATE_EXPIRES` 注释 `MediaStore.java:1642-1644`）〔待真机确认〕 | 支持·预期：`DocumentsContract.deleteDocument`，依赖 `FLAG_SUPPORTS_DELETE` 与树授权范围〔待真机确认〕 | 条件支持·预期：`fileIo.unlink`/`unlinkSync` 接受 path；对 URI 是否可用〔待真机确认〕 |
| 删除非自家/需用户确认 | API 30+：`MediaStore.createDeleteRequest(resolver, uris)` 返回 `PendingIntent`，用户确认后系统删项（`MediaStore.java:1508-1538`）；API 29 无此方法〔待真机确认〕 | 依赖授权：树内非本应用创建且无写权限的文档，`deleteDocument` 预期抛 `SecurityException` 或返回 false〔待真机确认〕 | 系统文件选择器授权范围内删除；范围外预期返回错误码〔待真机确认〕 |
| 导出/公共可见性 | 发布（IS_PENDING=0）后 Downloads/Files 可见，`SIZE`/哈希一致；`Download/XDownload/` 子目录由 RELATIVE_PATH 指定〔待真机确认〕 | 写入的文件在文件管理器对应目录可见；改名校验〔待真机确认〕 | 保存 URI 落盘后文件管理器可见；导出复制后校验大小/哈希〔待真机确认〕 |
| 多文件目录原子事务 | **不支持·预期**：仅逐文件 IS_PENDING，整体先写 `work/<taskId>/` 再逐文件 commit〔待真机确认〕 | **不支持·预期**：无目录事务；补偿事务，失败保留 work/ 并返回 `E_STORAGE_COMMIT`〔待真机确认〕 | **不支持·预期**：同 SAF 补偿事务〔待真机确认〕 |
| 持久授权 | URL 授权随条目存在（本应用创建项可再访问）；跨进程/重启后的访问预期依 MediaStore 条目权限〔待真机确认〕 | 支持·预期：`takePersistableUriPermission(uri, READ\|WRITE)` 持久化（既有 `MainActivity.kt:1086-1089`）；重启后仍可访问〔待真机确认〕 | 条件支持·预期：picker 返回 URI 的读写授权在应用重启后是否保留〔待真机确认〕；`DocumentViewPicker` 有 `DocumentSelectMode.FOLDER`（`@ohos.file.picker.d.ts:307-334`） |

## 2. 分 API 预期（MediaStore Downloads）

| API / 版本 | 主机侧预期（依据） | 真机确认点 |
|---|---|---|
| API 29 (Android 10 / Q) | `MediaStore.Downloads`、`RELATIVE_PATH`、`IS_PENDING` 均为 API 29 引入（`MediaStore.java` 对应列注释 + `DownloadStore.kt:47-68`）；`createDeleteRequest` 不存在（API 30+，见下）；insert 同名/`openOutputStream` 失败路径代码已记录（`DownloadStore.kt:73-79` 注释） | ① insert(IS_PENDING=1) → open("rw") 成功否；② 同名 insert 行为（自动改名/报错/新建重复）；③ `resolver.delete` 删自家 pending/已发布项；④ 重启后旧 URI 续写 |
| API 30 (Android 11 / R) | `MediaStore.createDeleteRequest` 可用（`MediaStore.java:1535`）；`_data` 对 target R+ 只读（`MediaStore.java:1551-1555`）；pending 过滤默认生效（`MediaStore.java:1114-1124`） | ① 删自家文件是否弹确认；② createDeleteRequest 取消/确认两分支；③ 发布后可见性 |
| API 33 (Android 13 / T) | `POST_NOTIFICATIONS` 影响通知（不属本表）；存储接口预期与 API 30 同；`MediaStore.Downloads`/`IS_PENDING` 不变（javap `android-35`） | 与 API 30 同批回归；重点确认 open("rw") 续写与 truncate |
| API 35 (Android 15 / V) | 接口面同 API 33（javap 35 已核对 `createDeleteRequest`/`createWriteRequest`/`IS_PENDING`/`RELATIVE_PATH`）；MediaStore 对下载目录权限策略以系统实现为准 | ① 前后台期间写入行为一致；② 大文件（跨 4GB 边界可选）偏移写；③ pending 过期清理 |
| API 29 与 30+ 差异小结 | 预期差异：API 29 无 `createDeleteRequest`；API 30+ 非自家条目删除需用户确认；`DISPLAY_NAME` 改名对 pending 项是否允许〔待真机确认〕 | 同一探测 App 在两档设备上分别跑 W3-A02/A06 |

> 注：本机 SDK 仅含 platform 35 桩；API 29/30/33 的行为差异依据 SDK sources 注释与既有代码注释，凡未实测处一律待真机确认。

## 3. 真机探测单（W-03）

> 通用约定：探测 App 包名占位 `[PROBE_PKG]`（后续做 probe 原型时固定）；adb 通道 CH-A `adb -s 192.168.200.161:5555`；hdc 通道 CH-B 以 `hdc list targets` 实测端口为准。每条把原始输出存 `RESULT_DIR/w3-<id>.txt`。任何一步出现异常即停、留日志、报 LEAD（不重复试错）。
> 探测 App 需自绘最小用例 UI/按钮或 `am start` 带 extra 触发；本轮只交执行单。日志过滤：`adb logcat -s XdStorageProbe:V ActivityManager:E`；`hdc shell hilog | grep -i XdStorageProbe`。

### 3.1 MediaStore Downloads（CH-A）

| ID | 探测项 | adb 步骤 | 判定输出 | 失败处理 |
|---|---|---|---|---|
| W3-A01 | 设备/API 基线 | `adb shell getprop ro.build.version.sdk`；`getprop ro.build.version.release`；`getprop ro.product.model`；`dumpsys package [PROBE_PKG] \| grep -E 'targetSdk\|versionName'`；`adb shell sm list-volumes` | 记录 SDK=29/30/33/35；targetSdk；外部卷状态 mounted | 记录实际值；若 CH-A 低于探测目标档，在结果里标 `UNVERIFIED(API<target)` |
| W3-A02 | IS_PENDING 插入 + 随机写/lseek/ftruncate | ① 启动 probe：insert Downloads(RELATIVE_PATH=`Download/XDownload`, DISPLAY_NAME=`probe-a02.bin`, MIME=`application/octet-stream`, IS_PENDING=1)；② `openFileDescriptor(uri,"rw")`；③ `Os.pwrite(fd, "AAAA", 0, 4096)`；`Os.lseek(fd,0,SEEK_CUR)` 读回位置；`Os.lseek(fd,0,SEEK_END)` 得长度；`Os.ftruncate(fd, 2048)`；④ 关 fd 后同 URI 重开 `"r"` 校对；⑤ logcat 抓 probe 输出；`adb shell content query --uri content://media/external/downloads --projection _display_name:relative_path:is_pending:_size` | 各步返回 0/长度；最终 size=2048；前 4 字节 AAAA；`is_pending=1` 时第三方查询默认不可见 | 任一步 `EACCES`/`EINVAL`/`EBADF`：记 errno、API、模式；归入“需暂存”或“条件支持”；保留日志，不塌窗重试 |
| W3-A03 | pending 可见性与发布 | ① pending 时用 `content query`（默认）与带 `QUERY_ARG_MATCH_PENDING` 探测 App 查询；`adb shell ls -l /sdcard/Download/XDownload/`（若 shell 可读）② probe `resolver.update(uri, IS_PENDING=0)`；③ 再查 Downloads/Files：`adb shell content query --uri content://media/external/downloads --projection _display_name:is_pending:_size`；`adb shell ls -l /sdcard/Download/XDownload/probe-a03.bin`（若可读） | pending 期：默认查询 0 行 / 文件管理器不可见；发布后 is_pending=0、行可见、size 一致 | 若 pending 仍可见：记 ROM/API 偏差并调整“下载中不可见”文案；发布失败记返回码 |
| W3-A04 | 进程重启后续写 | ① 发布 probe-a02 后 `adb shell am force-stop [PROBE_PKG]`；② 重新启动 probe，按保存的 URI（ContentResolver persisted? 或重新 query by DISPLAY_NAME）重开 `"rw"`（非截断），`lseek(END)` 读长度，`pwrite` 覆写尾部并读回；③ `adb logcat -d \| grep XdStorageProbe` | 重启后可得 URI；长度保留；续写结果字节一致 | 重开失败：记录异常（`FileNotFoundException`/`SecurityException`）与 API；策略改为“重查 URI + 续传校验或暂存” |
| W3-A05 | 同名冲突行为 | 连续 3 次 insert 同名 `probe-dup.bin`（各自 pending=1 后发布）；`adb shell content query --uri content://media/external/downloads --projection _display_name:_size --where "_display_name LIKE 'probe-dup%'"` | 系统重命名规则（如 `probe-dup (1).bin`）或报错；记录实际 DISPLAY_NAME | 若系统静默覆盖/命名不定：引擎冲突策略固定为宿主先查询去重（rename/overwrite/skip/ask） |
| W3-A06 | 删除自家 + createDeleteRequest | ① `resolver.delete` 删自家 pending 项与已发布项，记录返回值；② API 30+：`MediaStore.createDeleteRequest(resolver, listOf(uri))` → `startIntentSenderForResult`；分支 a 点取消；分支 b 点允许；`adb shell content query` 核对；③ 对非本应用创建的条目（若设备已有，或另一 probe 签名的条目）发起 createDeleteRequest，记录结果 | 自家 delete 返回行数=1；createDeleteRequest 取消→条目仍在、结果非 RESULT_OK；允许→条目消失、结果 RESULT_OK；非自家无授权项走确认框 | API 29 `createDeleteRequest` 不存在→走 `E_STORAGE_PERMISSION`/提示手动；系统删除失败标 `skipped` |
| W3-A07 | 导出可见性与哈希 | probe 发布大小为 N 的文件；`adb shell content query ...` 取 `_size`；`adb pull /sdcard/Download/XDownload/[file]`；PC 侧 `Get-FileHash -Algorithm SHA256` 与 probe 计算值比对；`adb shell am start -a android.intent.action.VIEW -t application/octet-stream`（可选） | `_size`=N；sha256 一致；文件管理器可打开 | 可见性异常记录 ROM；哈希不一致标 FAIL 并保留样本 |
| W3-A08 | 失败路径（open 失败/pending 清理） | probe 构造 `openOutputStream` 失败（如非法 MIME/路径或模拟空间不足：可用 `adb shell cmd` 无；改为对已删除 URI 重开）；核对 `DownloadStore.kt:73-79` 的 delete 清理是否生效（logcat + content query） | 失败后 pending 记录不残留（或按系统过期规则清理）；无半成品可见 | 残留记录记 `cleanup=pending_expire`，在 W-07 实现里补显式 delete |

### 3.2 SAF 目录树（CH-A）

| ID | 探测项 | adb 步骤 | 判定输出 | 失败处理 |
|---|---|---|---|---|
| W3-S01 | 选树 + persistable 授权 + 重启保留 | probe 按钮 `ACTION_OPEN_DOCUMENT_TREE`（系统文件选择器通常需人工点选；窗口内人工操作一次）→ `takePersistableUriPermission(uri, READ\|WRITE)`；`adb shell dumpsys activity provider`（或 `content query` 树 URI）；`adb shell am force-stop [PROBE_PKG]` 后重启校验 `contentResolver.persistedUriPermissions`；**不重启设备**（设备重启另需批准） | 持久授权列含该 tree Uri（read/write）；重启进程后可持久化打开 | 捕获 `SecurityException`：记录 provider；回退“每次由用户选目录” |
| W3-S02 | 创建子文件 + 随机写 | 用 `DocumentsContract.createDocument(resolver, treeDocUri, "application/octet-stream", "probe-s02.bin")` 得 docUri；`openFileDescriptor(docUri,"rw")`；`Os.pwrite` 偏移 4096 写 4 字节、`lseek`、`ftruncate(2048)`；关闭后重开读回 | pwrite/lseek/ftruncate 返回/长度符合；`SIZE` 列=2048；`LAST_MODIFIED` 更新 | 抛 `UnsupportedOperationException`/`EINVAL`：记 provider 与文档 flags；该 provider 归暂存 |
| W3-S03 | 既有文件非截断续写 | 对已存在子文档 `openFileDescriptor(docUri,"rw")`（注意不是 `"rwt"`）；读长度；`pwrite` 尾部；关闭重开校验 | 旧内容保留、尾部更新；长度正确 | 若 `"rw"` 触发截断/失败：改用 `"rwt"` 全量重写并标记该 provider 需暂存 |
| W3-S04 | mkdir + 列子项 | `createDocument(resolver, treeDocUri, DocumentsContract.Document.MIME_TYPE_DIR, "probe-dir")`；`buildChildDocumentsUriUsingTree(treeUri, dirDocId)` + query `_display_name`/`document_id`/`flags`；再在其中建文件 | 目录创建成功；子项可枚举；flags 含 `FLAG_SUPPORTS_WRITE`（1<<1）等 | 返回 null/抛异常：mkdir 记为不支持；BT 多文件在该目录退化为“平铺”或暂存后导出 |
| W3-S05 | rename / moveDocument | 对 probe-s02 调 `renameDocument(resolver, docUri, "probe-s02-renamed.bin")`；再对另一目录调 `moveDocument`（若 flags 含 `FLAG_SUPPORTS_MOVE 1<<8`）；记录返回 Uri 与 flags | 重命名成功且 old Uri 失效、新 Uri 可读；move 仅在 flags 支持时成功 | 不支持时：rename 失败→临时名策略改为“直接以最终名创建”；move 失败→不依赖 move，记录 `E_STORAGE_COMMIT` 分支 |
| W3-S06 | deleteDocument | 对自建文件与树内既有文件分别 `DocumentsContract.deleteDocument`；再对树外 URI 试删（预期抛 `SecurityException`） | 自建文件返回 true 且消失；树外抛异常；既有文件依授权 | 删除 false/异常：任务删除文件列 `skipped` 并提示手动处理，任务不标成功删除 |
| W3-S07 | 权限撤销/失效 | 在系统设置“应用权限/已授权 URI”撤销该 tree 授权（人工）或删除该目录；probe 再 `openFileDescriptor` | 抛 `SecurityException`/`FileNotFoundException`；probe 映射 `E_STORAGE_PERMISSION`，任务转“需重新选择目录” | 记录异常类与 errno；W-07 统一映射错误码 |
| W3-S08 | 暂存→临时名→改名补偿提交（多文件） | probe 在私有 `work/` 生成 3 个小文件；逐个 `createDocument` 为 `name.tmp-<n>`，流式复制后校验大小；全部成功后 `renameDocument` 去 `.tmp`；中途注入一次失败（第 2 个失败）观察清理 | 成功：3 个最终名文件、哈希一致；失败：已建临时文件被删或保留待补偿，返回 `E_STORAGE_COMMIT`，work/ 保留 | 改名失败的 provider：补偿改为“直接最终名 + 失败删除”，并在结果标 `commit=best-effort` |
| W3-S09 | 非本地 provider 抽样（条件项） | 若系统有云盘/第三方 DocumentsProvider，选其目录重复 W3-S02/S03；否则标 N/A | 记录 provider authority、flags、fd 是否可 seek/truncate | 无此类 provider → `N/A(无第三方provider)`；不阻塞结论 |

### 3.3 鸿蒙 DocumentViewPicker（CH-B）

| ID | 探测项 | hdc 步骤 | 判定输出 | 失败处理 |
|---|---|---|---|---|
| W3-H01 | save URI + 随机写 | probe（API 12+）`new picker.DocumentViewPicker(context).save({newFileNames:["probe-h01.bin"]})` → 返回 `uri`；`fs.openSync(uri, fs.OpenMode.READ_WRITE)`；`fs.writeSync(fd, buf, {offset:4096})`；`fs.lseek(fd,0,fs.WhenceType.SEEK_CUR/END)`；`fs.truncateSync(fd, 2048)`；`fs.closeSync(fd)`；重开读回；`hdc shell hilog \| grep -i XdStorageProbe` | 返回单 URI；open 成功；offset 写/seek/truncate 的返回/异常码记录；最终长度 2048 | 抛 `13900020`/`13900011` 等：记录错误码；该能力归暂存；`fs.openSync` 不接受 URI 时改用 `fs.open` 同参验证 |
| W3-H02 | 同名保存/覆盖与 autoCreateEmptyFile | 连续两次 `save({newFileNames:["probe-h02.bin"]})`；记录两次返回 URI、系统是否提示覆盖/自动改名；再测 `{newFileNames:["probe-h02b.bin"], autoCreateEmptyFile:false}`（API 23+，设备 API 不足则跳过并记 `UNVERIFIED(API<23)`） | 两次 URI 是否不同；是否弹出覆盖确认；false 时是否返回不存在的 URI | API<23 跳过；若覆盖不可控→引擎冲突策略固定为保存前用唯一文件名 |
| W3-H03 | select FILE/FOLDER 与跨重启授权 | `select({selectMode: DocumentSelectMode.FOLDER})` 返回目录 URI（API 11+）；`select({selectMode: FILE, maxSelectNumber: 2})` 返回文件 URI；记录 URI 形态；`hdc shell aa force-stop cn.xdownload.mobile` 后重启 probe 对旧 URI 调 `fs.openSync(uri, READ_WRITE)` | 目录/多文件 URI 可取；重启后旧 URI 能否打开（授权保留/报错码） | 若重启后授权失效：设计为每次会话重选目录或只对保存 URI 单次写；记入 W-07 权限模型 |
| W3-H04 | URI 上 rename/mkdir/unlink | 对 probe-h01 保存 URI 调 `fs.rename(oldUri,newUri)`（或 renameSync）、对选择器目录 URI 调 `fs.mkdir`、对 URI 调 `fs.unlinkSync(uri)`；记录异常码 | 记录每个操作成功/错误码；若仅 path 可用则标“URI 不支持” | 统一归为“URI 不支持 rename/mkdir”；BT 提交补偿改为最终名直接写 + 失败删除 |
| W3-H05 | 导出/可见性/哈希 | 将私有目录固定字节文件经 `save` 选择的 URI 用 `fs.copyFile` 或 循环 `writeSync` 复制；`hdc file recv` 拉回 PC `Get-FileHash`；`hdc shell ls -l` 文件管理器路径（若可查） | 哈希/大小一致；文件管理器可见 | 拷贝失败记错误码；导出失败保留源文件并返回 `E_STORAGE_EXPORT` |
| W3-H06 | 多文件临时名→改名补偿 | 同 W3-S08 在 picker 目录 URI（若 H03 证明可枚举/可建文件）或多次 `save` 上执行；注入第 2 个失败 | 成功：全部文件最终名；失败：临时文件清理/保留，返回 `E_STORAGE_COMMIT` | 若 picker 无目录 URI 写入能力：BT 多文件固定走“私有目录 → 完成后逐文件 save 导出” |

## 4. 三场景选定策略与回退（主机侧建议）

| 场景 | 选定策略 | 直写/暂存 | 回退链 | 失败错误码 |
|---|---|---|---|---|
| Android 默认保存目标（MediaStore Downloads `Download/XDownload/`） | 单文件探测到 `pwrite/lseek/ftruncate` 全通 → 直写：insert(IS_PENDING=1, RELATIVE_PATH) → fd "rw" 随机写 → 校验 → `update(IS_PENDING=0)`；续传重开前先读 size 并 `ftruncate` 对齐 | 直写 | 探测失败 → 暂存 `work/` → 完成后流式复制到 pending 条目 → 发布；发布失败删 pending 并留 work/ | `E_STORAGE_CAPABILITY`（转暂存）、`E_STORAGE_COMMIT`（发布失败留 work）、`E_DISK_FULL` |
| 用户选目录（SAF 目录树 / 鸿蒙 picker 目录） | 先读 provider flags + 用探测 fd 做 `pwrite/lseek/ftruncate(当前大小)` 一次；全通直写；任一失败或流式 provider → 暂存回退；文件名冲突由宿主先查重 | 直写优先，条件不满足转暂存 | 暂存 `work/` → 完成后逐文件 createDocument 写入 → 关闭 → 校验 size/哈希 → 删除临时件；失败保留 work/ 并 `E_STORAGE_COMMIT` | `E_STORAGE_PERMISSION`（授权失效→暂停“需重新选择目录”）、`E_STORAGE_CAPABILITY`、`E_STORAGE_COMMIT` |
| BT 多文件（Android 私有 `filesDir/downloads/<任务名>/`；鸿蒙私有目录） | **固定暂存私有目录**：全部文件完成校验后提交。Android 目标为 SAF/MediaStore 时：逐文件 create/写入临时名 → 全部成功后 rename/发布；无目录事务，失败按补偿事务清理并保留 work/；任务置 `degraded`，可重试提交、不重下 | 暂存 | 提交可重试（幂等：已存在且哈希一致的文件跳过；冲突按设置）；整目录导出用 SAF 树或 picker 逐文件复制 | `E_STORAGE_COMMIT`（部分失败，不标完成）、`E_STORAGE_EXPORT`、`E_STORAGE_PERMISSION` |
| 鸿蒙默认保存（私有 `filesDir/downloads/`） | 直写私有目录（`fs.openSync(path, READ_WRITE\|CREATE\|TRUNC)` + offset 写）；完成后“保存到文件”走 picker `save` 导出单文件；BT 多文件逐文件导出 | 直写 | 导出失败保留私有源文件并返回 `E_STORAGE_EXPORT` | `E_STORAGE_EXPORT`、`E_DISK_FULL` |

### 4.1 关键补偿步骤（无目录事务平台）
1. 引擎先在 `work/<taskId>/` 生成全部文件并完成校验（大小/哈希）。
2. 宿主逐文件在目标创建临时名（SAF：`name.tmp-<n>`；MediaStore：`DISPLAY_NAME=name.tmp-<n>` 且 `IS_PENDING=1`；鸿蒙：目标目录 `name.tmp-<n>`）。
3. 每个文件写入→关闭→回读大小/哈希；失败则删除该临时项并中止后续。
4. 全部写入成功后统一改名/发布（SAF `renameDocument`；MediaStore 去掉 `.tmp` 通过 `update(DISPLAY_NAME)` + `IS_PENDING=0`；鸿蒙 `rename`，不支持时改为“最终名 + 失败删除”）。
5. 任一步失败：清理本次已建临时项；保留 `work/`；返回 `E_STORAGE_COMMIT` 与已提交/失败清单；任务 `degraded` 可重试；**不得**把部分提交标为完成。
6. 已提交文件登记在任务库；重试时按哈希跳过已成功文件。

## 5. 主机侧排除项（依据）
- **排除“当前 `android-shell` 已有 fd 随机写实现”**：`DownloadStore.kt:44-100` 仅 `resolver.openOutputStream(uri)` 顺序流写；`MainActivity.kt:1086-1089` 只做 persistable 授权，随后 `treeToPath(uri)` 映射裸路径（`MainActivity.kt:1094-1109`），**无 SAF fd/DocumentFile 调用**（grep `openFileDescriptor`/`DocumentFile`/`createDeleteRequest` 在 `android-shell/app/src/main` 0 命中，范围：该目录；`IS_PENDING` 命中仅在 `DownloadStore.kt:66,95`）。
- **排除“鸿蒙现有代码已用 DocumentViewPicker / 长时任务”**：`harmony/entry/src/main/ets` grep `DocumentViewPicker|filePicker|backgroundTaskManager|KEEP_BACKGROUND_RUNNING` 0 命中；`module.json5:15-31` 仅 INTERNET/GET_NETWORK_INFO/VIBRATE（与 P0 证据 D 节一致）。
- **排除“沙箱可从 SDK 直接判定 API 29/30/33 运行时行为”**：本机仅有 platform 35 桩 jar 与 sources 35；低版本行为差异须真机确认（已列矩阵待确认项）。

## 6. 自查
- 禁用词逐词 grep（范围：本文件全文；维度：任务列出禁用词）结果见回报与总执行单 §5。
- 本文件新增；未修改既有文档/代码；未运行真机命令。
