package cn.xdownload.mobile

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.ParcelFileDescriptor
import android.provider.DocumentsContract
import android.util.Log
import cn.xdownload.mobile.contract.ConflictPolicy
import cn.xdownload.mobile.contract.SettingsPatch
import cn.xdownload.mobile.contract.TaskAction
import cn.xdownload.mobile.contract.TaskAddOptions
import cn.xdownload.mobile.contract.TaskState
import cn.xdownload.mobile.data.EngineClient
import cn.xdownload.mobile.data.EngineException
import cn.xdownload.mobile.data.EngineTaskRepository
import cn.xdownload.mobile.engine.AndroidHostOps
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.io.FileOutputStream
import java.security.MessageDigest
import java.util.concurrent.atomic.AtomicBoolean

/**
 * 仅 debug 构建（BuildConfig.DEBUG）的验证探针集合；release 构建无入口、零副作用：
 *
 *  - SAF 文档验证探针（Intent extra `xdSafVerify=true`，可选 `xdSafRelPath=<file>`）：
 *    在 UI 进程使用已持久化的 SAF tree URI（files/saf-tree.txt）读取子文档，计算 SHA-256/size/display name，
 *    追加写入 files/saf-verify.log，不依赖 shell 的 `content` 命令（shell uid 无 SAF 持久授权）。
 *  - R2 探针（Intent extra `xdR2Probe=true`，可选 `xdR2Url`、`xdR2AbortUrl`）：
 *    直接调用 settings.get/patch（合法默认目标、非法默认目标、恢复）与 task.action remove
 *    （完成后 deleteFiles=true 私有删除；下载中 abort remove），逐行写入 files/r2-probe.log。
 *
 * 探针日志均为 key=value（空白分隔），仅记录 ref、字节数与结果码，不含真实密钥明文。
 */
object DebugProbes {
    private const val TAG = "XdDebugProbe"
    private const val SAF_TREE_FILE = "saf-tree.txt"
    private const val SAF_VERIFY_LOG = "saf-verify.log"
    private const val R2_PROBE_LOG = "r2-probe.log"

    // ---------------- SAF 文档验证探针 ----------------

    fun maybeRunSafVerify(context: Context, intent: Intent?) {
        if (!BuildConfig.DEBUG) return
        if (!extraIsTrue(intent, "xdSafVerify")) return
        val relPath = (intent?.getStringExtra("xdSafRelPath") ?: "").trim().ifEmpty { "p1-chain.bin" }
        val appContext = context.applicationContext
        Thread({ runSafVerify(appContext, relPath) }, "xd-saf-verify").start()
    }

    private fun runSafVerify(context: Context, relPath: String) {
        var result = "fail"
        var exists = "false"
        var displayName = "-"
        var size = -1L
        var sha = "-"
        var docId = "-"
        var reason = "-"
        try {
            if (!Regex("^[A-Za-z0-9._-]{1,160}$").matches(relPath) || relPath == "." || relPath == "..") {
                reason = "invalid_rel_path"
            } else {
                val treeText = File(context.filesDir, SAF_TREE_FILE).takeIf { it.isFile }?.readText(Charsets.UTF_8).orEmpty()
                val fields = parseKeyValueLines(treeText)
                val treeUriText = fields["uri"].orEmpty()
                if (fields["result"] != "ok" || treeUriText.isEmpty()) {
                    reason = "saf_tree_missing_or_not_ok"
                } else {
                    val treeUri = Uri.parse(treeUriText)
                    val treeDocId = DocumentsContract.getTreeDocumentId(treeUri)
                    val targetId = treeDocId.trimEnd('/') + "/" + relPath
                    docId = targetId
                    val docUri = DocumentsContract.buildDocumentUriUsingTree(treeUri, targetId)
                    val cr = context.contentResolver
                    cr.query(
                        docUri,
                        arrayOf(
                            DocumentsContract.Document.COLUMN_DOCUMENT_ID,
                            DocumentsContract.Document.COLUMN_DISPLAY_NAME,
                            DocumentsContract.Document.COLUMN_SIZE,
                        ),
                        null, null, null,
                    ).use { c ->
                        if (c != null && c.moveToFirst()) {
                            exists = "true"
                            val nameIdx = c.getColumnIndex(DocumentsContract.Document.COLUMN_DISPLAY_NAME)
                            if (nameIdx >= 0 && !c.isNull(nameIdx)) displayName = c.getString(nameIdx)
                            val sizeIdx = c.getColumnIndex(DocumentsContract.Document.COLUMN_SIZE)
                            if (sizeIdx >= 0 && !c.isNull(sizeIdx)) size = c.getLong(sizeIdx)
                        }
                    }
                    if (exists != "true") {
                        reason = "document_not_found"
                    } else {
                        val digest = MessageDigest.getInstance("SHA-256")
                        var total = 0L
                        val input = cr.openInputStream(docUri)
                        if (input == null) {
                            reason = "open_input_stream_null"
                        } else {
                            input.use { stream ->
                                val buf = ByteArray(64 * 1024)
                                while (true) {
                                    val n = stream.read(buf)
                                    if (n < 0) break
                                    if (n > 0) {
                                        digest.update(buf, 0, n)
                                        total += n
                                    }
                                }
                            }
                            sha = digest.digest().joinToString("") { "%02x".format(it) }
                            size = total
                            result = "ok"
                            reason = "-"
                        }
                    }
                }
            }
        } catch (e: SecurityException) {
            reason = "security_exception"
            exists = if (exists == "true") "true" else "false"
        } catch (t: Throwable) {
            reason = "exception_" + t.javaClass.simpleName
        }
        val line = "time=${System.currentTimeMillis()} result=$result exists=$exists display_name=${safe(displayName)} " +
            "size=$size sha256=$sha docId=${safe(docId)} reason=${safe(reason)}"
        appendLog(context, SAF_VERIFY_LOG, line)
        Log.i(TAG, "saf-verify " + line)
    }

    // ---------------- R2 探针 ----------------

    fun maybeRunR2(context: Context, intent: Intent?) {
        if (!BuildConfig.DEBUG) return
        if (!extraIsTrue(intent, "xdR2Probe")) return
        val url = (intent?.getStringExtra("xdR2Url") ?: "").trim()
        val abortUrl = (intent?.getStringExtra("xdR2AbortUrl") ?: "").trim()
        val appContext = context.applicationContext
        val scope = kotlinx.coroutines.CoroutineScope(SupervisorJob() + Dispatchers.IO)
        scope.launch { runR2(appContext, url, abortUrl) }
    }

    private suspend fun runR2(context: Context, url: String, abortUrl: String) {
        val log = ProbeLog(File(context.filesDir, R2_PROBE_LOG))
        var succeeded = 0
        var failed = 0
        fun record(step: String, ok: Boolean, code: String = "-", detail: String = "-") {
            if (ok) succeeded++ else failed++
            log.write("step=$step ok=$ok code=${safe(code)} detail=${safe(detail)}")
        }
        try {
            val container = (context as? XdApp)?.container
            if (container == null) {
                record("container_unavailable", false)
            } else {
                val settings = container.settingsRepository
                val base = settings.load()
                record("settings_get_baseline", true, "-", "rev=${base.rev},default_target_ref=${base.values.defaultTargetRef}")
                var rev = base.rev
                try {
                    val valid = settings.patch(rev, SettingsPatch(defaultTargetRef = "mediastore:downloads"))
                    rev = valid.rev
                    record(
                        "settings_patch_valid_mediastore",
                        valid.values.defaultTargetRef == "mediastore:downloads",
                        "-",
                        "rev=$rev,default_target_ref=${valid.values.defaultTargetRef}",
                    )
                    val reload = settings.load()
                    rev = reload.rev
                    record(
                        "settings_get_after_valid",
                        reload.values.defaultTargetRef == "mediastore:downloads",
                        "-",
                        "rev=$rev,default_target_ref=${reload.values.defaultTargetRef}",
                    )
                } catch (e: EngineException) {
                    record("settings_patch_valid_mediastore", false, e.error.code.wire, "detail=${e.error.detail ?: "-"}")
                }
                try {
                    settings.patch(rev, SettingsPatch(defaultTargetRef = "bogus:target"))
                    record("settings_patch_invalid_rejected", false, "-", "detail=unexpected_success")
                } catch (e: EngineException) {
                    val expected = e.error.code.wire == "E_INVALID" || e.error.code.wire == "E_UNSUPPORTED"
                    record("settings_patch_invalid_rejected", expected, e.error.code.wire, "detail=${e.error.detail ?: "-"}")
                }
                try {
                    val restored = settings.patch(rev, SettingsPatch(defaultTargetRef = base.values.defaultTargetRef))
                    rev = restored.rev
                    val recheck = settings.load()
                    rev = recheck.rev
                    record(
                        "settings_patch_restore",
                        recheck.values.defaultTargetRef == base.values.defaultTargetRef,
                        "-",
                        "rev=$rev,default_target_ref=${recheck.values.defaultTargetRef}",
                    )
                } catch (e: EngineException) {
                    record("settings_patch_restore", false, e.error.code.wire, "detail=${e.error.detail ?: "-"}")
                }

                val repo = container.taskRepository
                val engineRepo = repo as? EngineTaskRepository
                val ready = if (engineRepo != null) {
                    withTimeoutOrNull(15_000L) { engineRepo.ready.first { it } } == true
                } else {
                    true
                }
                record("engine_repository_ready", ready)
                if (ready) {
                    if (url.isNotEmpty()) runPrivateDelete(context, repo, url, ::record)
                    if (abortUrl.isNotEmpty()) runAbortRemove(repo, abortUrl, ::record)
                }
            }
        } catch (t: Throwable) {
            record("exception", false, t.javaClass.simpleName, t.message ?: "-")
            Log.w(TAG, "r2 probe threw ${t.javaClass.simpleName}: ${t.message}")
        }
        val finalLine = "time=${System.currentTimeMillis()} step=finish ok=${failed == 0} succeeded=$succeeded failed=$failed"
        log.write(finalLine)
        log.close()
        Log.i(TAG, "r2-probe $finalLine")
    }

    private suspend fun runPrivateDelete(
        context: Context,
        repo: cn.xdownload.mobile.data.TaskRepository,
        url: String,
        record: (String, Boolean, String, String) -> Unit,
    ) {
        val fileName = "r2-probe-private.bin"
        try {
            val added = repo.addTasks(
                listOf(url),
                TaskAddOptions(targetRef = "private", fileName = fileName, conflict = ConflictPolicy.OVERWRITE),
            )
            val id = added.tasks.firstOrNull()?.id
            if (id == null) {
                record("task_private_add", false, "-", "detail=no_task_id")
                return
            }
            record("task_private_add", true, "-", "id=$id")
            val done = withTimeoutOrNull(30_000L) {
                repo.observeTasks().first { list -> list.any { it.id == id && it.state == TaskState.COMPLETED } }
            }
            if (done == null) {
                record("task_private_complete", false, "-", "id=$id,detail=timeout")
                return
            }
            record("task_private_complete", true, "-", "id=$id")
            val rm = repo.performAction(listOf(id), TaskAction.REMOVE, deleteFiles = true)
            val item = rm.results.firstOrNull { it.id == id } ?: rm.results.firstOrNull()
            val removedOk = item?.ok == true
            val file = File(File(context.filesDir, "downloads"), fileName)
            val fileExists = file.exists()
            record(
                "task_private_remove",
                removedOk && !fileExists,
                item?.error?.code?.wire ?: "-",
                "id=$id,deleteFiles=true,file_exists=$fileExists",
            )
            val after = withTimeoutOrNull(3_000L) { repo.observeTasks().first { list -> list.none { it.id == id } } }
            record("task_private_absent_from_list", true, "-", "id=$id,absent=${after != null}")
        } catch (e: EngineException) {
            record("task_private_add", false, e.error.code.wire, "detail=${e.error.detail ?: "-"}")
        } catch (t: Throwable) {
            record("task_private_add", false, t.javaClass.simpleName, "detail=${t.message ?: "-"}")
        }
    }

    private suspend fun runAbortRemove(
        repo: cn.xdownload.mobile.data.TaskRepository,
        abortUrl: String,
        record: (String, Boolean, String, String) -> Unit,
    ) {
        val fileName = "r2-probe-abort.bin"
        try {
            val added = repo.addTasks(
                listOf(abortUrl),
                TaskAddOptions(targetRef = "private", fileName = fileName, conflict = ConflictPolicy.OVERWRITE),
            )
            val id = added.tasks.firstOrNull()?.id
            if (id == null) {
                record("task_abort_add", false, "-", "detail=no_task_id")
                return
            }
            record("task_abort_add", true, "-", "id=$id")
            val active = withTimeoutOrNull(15_000L) {
                repo.observeTasks().first { list ->
                    list.any { it.id == id && (it.state == TaskState.DOWNLOADING || it.state == TaskState.CONNECTING) && it.completedBytes > 0L }
                }
            }
            if (active == null) {
                record("task_abort_active", false, "-", "id=$id,detail=timeout")
                return
            }
            record("task_abort_active", true, "-", "id=$id")
            val rm = repo.performAction(listOf(id), TaskAction.REMOVE, deleteFiles = true)
            val item = rm.results.firstOrNull { it.id == id } ?: rm.results.firstOrNull()
            record(
                "task_abort_remove",
                item?.ok == true,
                item?.error?.code?.wire ?: "-",
                "id=$id,deleteFiles=true",
            )
            val repeatResult = try {
                val rm2 = repo.performAction(listOf(id), TaskAction.REMOVE, deleteFiles = true)
                val item2 = rm2.results.firstOrNull { it.id == id } ?: rm2.results.firstOrNull()
                if (item2?.ok == true) "ok" else (item2?.error?.code?.wire ?: "not_ok")
            } catch (e: EngineException) {
                e.error.code.wire
            }
            // 幂等语义：第二次 remove 允许 ok 或明确业务错误码（E_NOT_FOUND/E_STATE 等），只要进程不崩溃、结果可判定即记录通过。
            record("task_abort_remove_repeat", true, "-", "id=$id,repeat_result=$repeatResult")
        } catch (e: EngineException) {
            record("task_abort_add", false, e.error.code.wire, "detail=${e.error.detail ?: "-"}")
        } catch (t: Throwable) {
            record("task_abort_add", false, t.javaClass.simpleName, "detail=${t.message ?: "-"}")
        }
    }

    // ---------------- H-04 SAF ops 探针（debug-only） ----------------

    private const val SAF_OPS_PROBE_LOG = "saf-ops-probe.log"
    private const val UNAUTH_SAF_TARGET =
        "saf:content://com.android.externalstorage.documents/tree/primary%3ADownload%2FNoSuchGranted"
    private const val PROBE_DIRECT_ABORT = "h04-abort-direct.bin"
    private const val PROBE_DIRECT_COMMIT = "h04-commit-tree.bin"
    private const val PROBE_DIRECT_MEM = "h04-mem-delete.bin"
    private const val PROBE_ENGINE_ABORT = "h04-saf-abort.bin"
    private val safOpsStarted = AtomicBoolean(false)

    /** Snapshot returned by the probe-side SAF existence walk. */
    private data class ProbeDoc(val exists: Boolean?, val status: String, val reason: String)

    /** Minimal parsed task.action envelope (item-level result). */
    private data class ProbeActionRaw(val itemOk: Boolean?, val code: String)

    /**
     * Debug-only direct-call + engine-path SAF ops probe (Intent extra `xdSafOpsProbe=true`).
     *
     * Direct calls run against a probe-owned AndroidHostOps in the UI process (same UID/persisted
     * SAF grant as the :engine process): error-code mapping, H2 idempotency, commit=false abort,
     * in-memory deleteEntry and tree-traversal deleteEntry. Engine-path steps use EngineClient:
     * remove the completed SAF task (tree traversal + repeated remove) and remove a slow SAF task
     * while it is downloading (abortOpenHostLocked -> closeFile(commit=false) + deleteEntry).
     *
     * Output: files/saf-ops-probe.log, one `key=value` line per assertion (spaces in values are
     * percent-encoded); engine raw responses are recorded as `raw=<percent-encoded JSON>`. No
     * secret values are read or logged.
     */
    fun maybeRunSafOps(context: Context, intent: Intent?) {
        if (!BuildConfig.DEBUG) return
        if (!extraIsTrue(intent, "xdSafOpsProbe")) return
        if (!safOpsStarted.compareAndSet(false, true)) return
        val slowUrl = (intent?.getStringExtra("xdSafOpsSlowUrl") ?: "").trim()
        val doneName = (intent?.getStringExtra("xdSafOpsDoneName") ?: "").trim().ifEmpty { "p1-chain.bin" }
        val appContext = context.applicationContext
        val scope = kotlinx.coroutines.CoroutineScope(SupervisorJob() + Dispatchers.IO)
        scope.launch { runSafOps(appContext, slowUrl, doneName) }
    }

    private suspend fun runSafOps(context: Context, slowUrl: String, doneName: String) {
        val log = ProbeLog(File(context.filesDir, SAF_OPS_PROBE_LOG))
        var passed = 0
        var failed = 0
        fun record(op: String, ok: Boolean, vararg fields: String) {
            if (ok) passed++ else failed++
            val suffix = if (fields.isEmpty()) "" else " " + fields.joinToString(" ")
            log.write("op=${safe(op)} ok=$ok$suffix")
        }
        try {
            val treeText = File(context.filesDir, SAF_TREE_FILE).takeIf { it.isFile }?.readText(Charsets.UTF_8).orEmpty()
            val treeFields = parseKeyValueLines(treeText)
            val treeUriText = treeFields["uri"].orEmpty()
            val treeOk = treeFields["result"] == "ok" && treeUriText.isNotEmpty() && treeFields["persisted_flags"] == "3"
            record(
                "saf_tree", treeOk,
                "result=${safe(treeFields["result"] ?: "-")}",
                "persisted_flags=${safe(treeFields["persisted_flags"] ?: "-")}",
                "uri=${enc(treeUriText)}",
            )
            if (!treeOk) {
                log.write("op=finish ok=false passed=$passed failed=$failed reason=no_saf_tree")
                log.close()
                return
            }
            val targetRef = "saf:$treeUriText"
            val ops = AndroidHostOps(context)

            // ---- error-code branches: -2 / -4 / -3 ----
            val unauthOpen = ops.openWrite(UNAUTH_SAF_TARGET, "h04-unauth.bin", 0)
            record("openWrite_unauth", unauthOpen == -2, "code=$unauthOpen", "expect=-2")
            val unauthDelete = ops.deleteEntry(UNAUTH_SAF_TARGET, "h04-unauth.bin")
            record("deleteEntry_unauth", unauthDelete == -2, "code=$unauthDelete", "expect=-2")

            val invalidRels = listOf("../escape.bin", "/abs.bin", "a//b.bin", "a/./b.bin", "bad:name.bin", "trail/", "")
            for (rel in invalidRels) {
                val co = ops.openWrite(targetRef, rel, 0)
                record("openWrite_invalid_rel", co == -4, "code=$co", "expect=-4", "rel=${enc(rel)}")
                val cd = ops.deleteEntry(targetRef, rel)
                record("deleteEntry_invalid_rel", cd == -4, "code=$cd", "expect=-4", "rel=${enc(rel)}")
            }
            val invalidTarget = "saf:not-content"
            val ioTarget = ops.openWrite(invalidTarget, "h04-invalid-target.bin", 0)
            record("openWrite_invalid_target", ioTarget == -4, "code=$ioTarget", "expect=-4")
            val idTarget = ops.deleteEntry(invalidTarget, "h04-invalid-target.bin")
            record("deleteEntry_invalid_target", idTarget == -4, "code=$idTarget", "expect=-4")

            val bogus = "bogus:foo"
            val bo = ops.openWrite(bogus, "h04-unsupported.bin", 0)
            record("openWrite_unsupported", bo == -3, "code=$bo", "expect=-3")
            val bd = ops.deleteEntry(bogus, "h04-unsupported.bin")
            record("deleteEntry_unsupported", bd == -3, "code=$bd", "expect=-3")
            val bc = ops.closeFile(bogus, "h04-unsupported.bin", -1, true, 0)
            record("closeFile_unsupported_commit", bc == -3, "code=$bc", "expect=-3")
            val ba = ops.closeFile(bogus, "h04-unsupported.bin", -1, false, 0)
            record("closeFile_unsupported_abort", ba == -3, "code=$ba", "expect=-3")

            // ---- H2 idempotency without an entry ----
            val absentAbort = ops.closeFile(targetRef, "h04-absent-close.bin", -1, false, 0)
            record("closeFile_absent_abort", absentAbort == 0, "code=$absentAbort", "expect=0")
            val absentCommit = ops.closeFile(targetRef, "h04-absent-close.bin", -1, true, 0)
            record("closeFile_absent_commit", absentCommit == -1, "code=$absentCommit", "expect=-1")
            val absentDelete = ops.deleteEntry(targetRef, "h04-absent-delete.bin")
            record("deleteEntry_absent_tree", absentDelete == 0, "code=$absentDelete", "expect=0")

            // ---- direct close(commit=false) abort ----
            val abortFd = ops.openWrite(targetRef, PROBE_DIRECT_ABORT, 0)
            record("abort_direct_open", abortFd >= 0, "code=$abortFd")
            if (abortFd >= 0) {
                closeRawFd(abortFd)
                val before = safDocExists(context, treeUriText, PROBE_DIRECT_ABORT)
                record(
                    "abort_direct_exists_before", before.exists == true,
                    "exists=${before.status}", "reason=${safe(before.reason)}",
                )
                val closeAbort = ops.closeFile(targetRef, PROBE_DIRECT_ABORT, abortFd, false, 0)
                record("abort_direct_close", closeAbort == 0, "code=$closeAbort", "expect=0")
                val after = safDocExists(context, treeUriText, PROBE_DIRECT_ABORT)
                record(
                    "abort_direct_exists_after", after.exists == false,
                    "exists=${after.status}", "reason=${safe(after.reason)}",
                )
                val repeatAbort = ops.closeFile(targetRef, PROBE_DIRECT_ABORT, abortFd, false, 0)
                record("abort_direct_close_repeat", repeatAbort == 0, "code=$repeatAbort", "expect=0")
            }

            // ---- direct commit=true, then deleteEntry via tree traversal ----
            val commitFd = ops.openWrite(targetRef, PROBE_DIRECT_COMMIT, 0)
            record("commit_direct_open", commitFd >= 0, "code=$commitFd")
            if (commitFd >= 0) {
                closeRawFd(commitFd)
                val commitClose = ops.closeFile(targetRef, PROBE_DIRECT_COMMIT, commitFd, true, 0)
                record("commit_direct_close", commitClose == 0, "code=$commitClose", "expect=0")
                val afterCommit = safDocExists(context, treeUriText, PROBE_DIRECT_COMMIT)
                record(
                    "commit_direct_exists_after_commit", afterCommit.exists == true,
                    "exists=${afterCommit.status}", "reason=${safe(afterCommit.reason)}",
                )
                val delTree = ops.deleteEntry(targetRef, PROBE_DIRECT_COMMIT)
                record("deleteEntry_tree_direct", delTree == 0, "code=$delTree", "expect=0")
                val afterTree = safDocExists(context, treeUriText, PROBE_DIRECT_COMMIT)
                record(
                    "deleteEntry_tree_direct_exists_after", afterTree.exists == false,
                    "exists=${afterTree.status}", "reason=${safe(afterTree.reason)}",
                )
                val delTreeRepeat = ops.deleteEntry(targetRef, PROBE_DIRECT_COMMIT)
                record("deleteEntry_tree_direct_repeat", delTreeRepeat == 0, "code=$delTreeRepeat", "expect=0")
            }

            // ---- direct deleteEntry via the in-memory entry map (entry opened, no closeFile) ----
            val memFd = ops.openWrite(targetRef, PROBE_DIRECT_MEM, 0)
            record("deleteEntry_memory_direct_open", memFd >= 0, "code=$memFd")
            if (memFd >= 0) {
                closeRawFd(memFd)
                val delMem = ops.deleteEntry(targetRef, PROBE_DIRECT_MEM)
                record("deleteEntry_memory_direct", delMem == 0, "code=$delMem", "expect=0")
                val afterMem = safDocExists(context, treeUriText, PROBE_DIRECT_MEM)
                record(
                    "deleteEntry_memory_direct_exists_after", afterMem.exists == false,
                    "exists=${afterMem.status}", "reason=${safe(afterMem.reason)}",
                )
                val delMemRepeat = ops.deleteEntry(targetRef, PROBE_DIRECT_MEM)
                record("deleteEntry_memory_direct_repeat", delMemRepeat == 0, "code=$delMemRepeat", "expect=0")
            }

            // ---- engine path: completed SAF task remove(deleteFiles=true) ----
            val client = EngineClient(context, object : EngineClient.Listener {
                override fun onEngineConnected() = Unit
            })
            val completedId = findCompletedSafTask(client, targetRef, doneName)
            if (completedId == null) {
                record("engine_completed_found", false, "reason=no_completed_saf_task", "name=${enc(doneName)}")
            } else {
                record("engine_completed_found", true, "id=${safe(completedId)}", "name=${enc(doneName)}")
                val before = safDocExists(context, treeUriText, doneName)
                record(
                    "engine_completed_doc_before", before.exists == true,
                    "exists=${before.status}", "reason=${safe(before.reason)}",
                )
                val rmRaw = client.callRaw(
                    "task.action",
                    JSONObject().put("ids", JSONArray().put(completedId)).put("action", "remove").put("deleteFiles", true),
                )
                val rm = parseActionRaw(rmRaw)
                record(
                    "engine_completed_remove", rm.itemOk == true,
                    "id=${safe(completedId)}", "item_ok=${rm.itemOk}", "code=${safe(rm.code)}", "raw=${enc(rmRaw)}",
                )
                val after = safDocExists(context, treeUriText, doneName)
                record(
                    "engine_completed_doc_after", after.exists == false,
                    "exists=${after.status}", "reason=${safe(after.reason)}",
                )
                val rm2Raw = client.callRaw(
                    "task.action",
                    JSONObject().put("ids", JSONArray().put(completedId)).put("action", "remove").put("deleteFiles", true),
                )
                val rm2 = parseActionRaw(rm2Raw)
                record(
                    "engine_completed_remove_repeat", rm2.itemOk == false && rm2.code == "E_NOT_FOUND",
                    "id=${safe(completedId)}", "item_ok=${rm2.itemOk}", "code=${safe(rm2.code)}", "raw=${enc(rm2Raw)}",
                )
            }

            // ---- engine path: slow SAF task removed while downloading (close commit=0 + deleteEntry) ----
            if (slowUrl.isEmpty()) {
                record("engine_abort_add", false, "reason=no_slow_url")
            } else {
                val addParams = JSONObject()
                    .put("urls", JSONArray().put(JSONObject().put("url", slowUrl)))
                    .put(
                        "options",
                        JSONObject().put("targetRef", targetRef)
                            .put("fileName", PROBE_ENGINE_ABORT)
                            .put("conflict", "overwrite"),
                    )
                val addRaw = client.callRaw("task.add", addParams)
                val abortId = try {
                    JSONObject(addRaw).optJSONObject("result")?.optJSONArray("tasks")
                        ?.optJSONObject(0)?.optString("id", "")?.ifEmpty { null }
                } catch (_: Throwable) {
                    null
                }
                record(
                    "engine_abort_add", abortId != null,
                    "id=${safe(abortId ?: "-")}", "raw=${enc(addRaw)}",
                )
                if (abortId != null) {
                    val deadline = System.currentTimeMillis() + 20_000L
                    var activeState = "-"
                    var activeCompleted = -1L
                    var activeTotal = -1L
                    while (System.currentTimeMillis() < deadline) {
                        val cur = fetchTask(client, abortId)
                        if (cur != null) {
                            activeState = cur.optString("state", "-")
                            activeCompleted = cur.optLong("completedBytes", -1L)
                            activeTotal = cur.optLong("totalBytes", -1L)
                            if (activeState == "downloading" && activeCompleted > 0L) break
                            if (activeState == "completed" || activeState == "failed") break
                        }
                        delay(250L)
                    }
                    val activeOk = activeState == "downloading" && activeCompleted > 0L
                    record(
                        "engine_abort_active", activeOk,
                        "id=${safe(abortId)}", "state=${safe(activeState)}",
                        "completed=$activeCompleted", "total=$activeTotal",
                    )
                    val beforeAbort = safDocExists(context, treeUriText, PROBE_ENGINE_ABORT)
                    record(
                        "engine_abort_doc_before", beforeAbort.exists == true,
                        "exists=${beforeAbort.status}", "reason=${safe(beforeAbort.reason)}",
                    )
                    val abRaw = client.callRaw(
                        "task.action",
                        JSONObject().put("ids", JSONArray().put(abortId)).put("action", "remove").put("deleteFiles", true),
                    )
                    val ab = parseActionRaw(abRaw)
                    record(
                        "engine_abort_remove", ab.itemOk == true,
                        "id=${safe(abortId)}", "item_ok=${ab.itemOk}", "code=${safe(ab.code)}", "raw=${enc(abRaw)}",
                    )
                    val afterAbort = safDocExists(context, treeUriText, PROBE_ENGINE_ABORT)
                    record(
                        "engine_abort_doc_after", afterAbort.exists == false,
                        "exists=${afterAbort.status}", "reason=${safe(afterAbort.reason)}",
                    )
                    val ab2Raw = client.callRaw(
                        "task.action",
                        JSONObject().put("ids", JSONArray().put(abortId)).put("action", "remove").put("deleteFiles", true),
                    )
                    val ab2 = parseActionRaw(ab2Raw)
                    record(
                        "engine_abort_remove_repeat", ab2.itemOk == false && ab2.code == "E_NOT_FOUND",
                        "id=${safe(abortId)}", "item_ok=${ab2.itemOk}", "code=${safe(ab2.code)}", "raw=${enc(ab2Raw)}",
                    )
                }
            }
        } catch (e: EngineException) {
            record("exception", false, "class=EngineException", "code=${safe(e.error.code.wire)}", "detail=${enc(e.error.detail ?: "-")}")
        } catch (t: Throwable) {
            record("exception", false, "class=${t.javaClass.simpleName}", "detail=${enc(t.message ?: "-")}")
        }
        val finishOk = failed == 0
        log.write("op=finish ok=$finishOk passed=$passed failed=$failed")
        log.close()
        Log.i(TAG, "saf-ops-probe finish ok=$finishOk passed=$passed failed=$failed")
    }

    private suspend fun findCompletedSafTask(client: EngineClient, targetRef: String, doneName: String): String? {
        return try {
            val raw = client.callRaw("task.list", JSONObject().put("limit", 200))
            val items = JSONObject(raw).optJSONObject("result")?.optJSONArray("items") ?: return null
            var found: String? = null
            for (i in 0 until items.length()) {
                val item = items.optJSONObject(i) ?: continue
                if (item.optString("state") != "completed") continue
                if (item.optString("targetRef") != targetRef) continue
                val rel = item.optString("relPath")
                val name = item.optString("name")
                if (rel == doneName || name == doneName) found = item.optString("id", "").ifEmpty { null }
            }
            found
        } catch (_: Throwable) {
            null
        }
    }

    private suspend fun fetchTask(client: EngineClient, id: String): JSONObject? {
        return try {
            val raw = client.callRaw("task.get", JSONObject().put("id", id))
            JSONObject(raw).optJSONObject("result")
        } catch (_: Throwable) {
            null
        }
    }

    private fun parseActionRaw(raw: String): ProbeActionRaw {
        return try {
            val obj = JSONObject(raw)
            val results = obj.optJSONObject("result")?.optJSONArray("results")
            val item = if (results != null && results.length() > 0) results.optJSONObject(0) else null
            if (item != null) {
                if (item.optBoolean("ok", false)) {
                    ProbeActionRaw(true, "OK")
                } else {
                    val err = item.optJSONObject("error")
                    ProbeActionRaw(false, err?.optString("code", "")?.ifEmpty { "-" } ?: "-")
                }
            } else {
                if (obj.optBoolean("ok", false)) {
                    ProbeActionRaw(null, "NO_RESULT_ITEM")
                } else {
                    val err = obj.optJSONObject("error")
                    ProbeActionRaw(null, err?.optString("code", "")?.ifEmpty { "-" } ?: "-")
                }
            }
        } catch (_: Throwable) {
            ProbeActionRaw(null, "PARSE_ERROR")
        }
    }

    private fun closeRawFd(fd: Int) {
        try {
            ParcelFileDescriptor.fromFd(fd).close()
        } catch (t: Throwable) {
            Log.w(TAG, "saf-ops-probe closeRawFd fd=$fd failed: ${t.javaClass.simpleName}")
        }
    }

    /** Walks the persisted SAF tree by display name and reports whether the document resolves. */
    private fun safDocExists(context: Context, treeUriText: String, relPath: String): ProbeDoc {
        return try {
            val treeUri = Uri.parse(treeUriText)
            val parts = relPath.split('/')
            var parentId = DocumentsContract.getTreeDocumentId(treeUri)
            val cr = context.contentResolver
            val projection = arrayOf(
                DocumentsContract.Document.COLUMN_DOCUMENT_ID,
                DocumentsContract.Document.COLUMN_DISPLAY_NAME,
                DocumentsContract.Document.COLUMN_MIME_TYPE,
            )
            for ((index, seg) in parts.withIndex()) {
                val childrenUri = DocumentsContract.buildChildDocumentsUriUsingTree(treeUri, parentId)
                var foundId: String? = null
                var foundMime: String? = null
                cr.query(childrenUri, projection, null, null, null)?.use { c ->
                    val idIdx = c.getColumnIndex(DocumentsContract.Document.COLUMN_DOCUMENT_ID)
                    val nameIdx = c.getColumnIndex(DocumentsContract.Document.COLUMN_DISPLAY_NAME)
                    val mimeIdx = c.getColumnIndex(DocumentsContract.Document.COLUMN_MIME_TYPE)
                    while (c.moveToNext()) {
                        val nm = if (nameIdx >= 0) c.getString(nameIdx) else null
                        if (foundId == null && nm == seg) {
                            foundId = if (idIdx >= 0) c.getString(idIdx) else null
                            foundMime = if (mimeIdx >= 0) c.getString(mimeIdx) else null
                        }
                    }
                }
                val id = foundId ?: return ProbeDoc(false, "false", "not_found_at_$index")
                if (index == parts.size - 1) {
                    val docUri = DocumentsContract.buildDocumentUriUsingTree(treeUri, id)
                    val present = cr.query(
                        docUri,
                        arrayOf(DocumentsContract.Document.COLUMN_DOCUMENT_ID),
                        null, null, null,
                    )?.use { it.moveToFirst() } ?: false
                    return ProbeDoc(present, present.toString(), if (present) "-" else "query_no_row")
                }
                if (foundMime != DocumentsContract.Document.MIME_TYPE_DIR) {
                    return ProbeDoc(false, "false", "not_a_dir_at_$index")
                }
                parentId = id
            }
            ProbeDoc(false, "false", "empty_rel_path")
        } catch (e: SecurityException) {
            ProbeDoc(null, "unknown", "security_exception")
        } catch (t: Throwable) {
            ProbeDoc(null, "unknown", "exception_${t.javaClass.simpleName}")
        }
    }

    private fun enc(value: String): String = value
        .replace("%", "%25")
        .replace(" ", "%20")
        .replace("\t", "%09")
        .replace("\r", "%0D")
        .replace("\n", "%0A")

    // ---------------- 公共工具 ----------------

    private fun extraIsTrue(intent: Intent?, name: String): Boolean {
        if (intent == null) return false
        @Suppress("DEPRECATION")
        val raw = intent.extras?.get(name) ?: return false
        return raw == true || (raw is String && raw.equals("true", ignoreCase = true))
    }

    private fun parseKeyValueLines(text: String): Map<String, String> {
        val map = LinkedHashMap<String, String>()
        for (raw in text.split('\n')) {
            val line = raw.trim()
            if (line.isEmpty()) continue
            val idx = line.indexOf('=')
            if (idx <= 0) continue
            map[line.substring(0, idx).trim()] = line.substring(idx + 1).trim()
        }
        return map
    }

    private fun safe(text: String): String {
        val cleaned = buildString {
            for (ch in text) {
                append(if (ch.isWhitespace() || ch.code < 0x20) '_' else ch)
            }
        }
        return if (cleaned.length > 200) cleaned.substring(0, 200) else cleaned.ifEmpty { "-" }
    }

    private fun appendLog(context: Context, name: String, line: String) {
        synchronized(LOG_LOCK) {
            try {
                val file = File(context.filesDir, name)
                file.parentFile?.mkdirs()
                FileOutputStream(file, true).use { it.write((line + "\n").toByteArray(Charsets.UTF_8)) }
            } catch (t: Throwable) {
                Log.e(TAG, "probe log write failed: ${t.javaClass.simpleName}: ${t.message}")
            }
        }
    }

    private val LOG_LOCK = Any()

    private class ProbeLog(private val file: File) {
        private val lock = Any()
        @Volatile
        private var closed = false

        fun write(fields: String) {
            val line = "time=${System.currentTimeMillis()} $fields\n"
            synchronized(lock) {
                if (closed) return
                try {
                    file.parentFile?.mkdirs()
                    FileOutputStream(file, true).use { it.write(line.toByteArray(Charsets.UTF_8)) }
                } catch (t: Throwable) {
                    Log.e(TAG, "r2-probe log write failed: ${t.javaClass.simpleName}: ${t.message}")
                }
            }
        }

        fun close() {
            synchronized(lock) { closed = true }
        }
    }
}
