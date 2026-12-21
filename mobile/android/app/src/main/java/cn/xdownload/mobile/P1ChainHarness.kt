package cn.xdownload.mobile

import android.content.Context
import android.content.Intent
import android.util.Log
import cn.xdownload.mobile.contract.TaskAction
import cn.xdownload.mobile.contract.TaskAddOptions
import cn.xdownload.mobile.contract.TaskSummary
import cn.xdownload.mobile.data.EngineException
import cn.xdownload.mobile.data.EngineTaskRepository
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.filterNotNull
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull
import java.io.File
import java.io.FileOutputStream
import java.util.concurrent.atomic.AtomicBoolean

/**
 * P1 真链路验证 harness（仅 debug 构建生效，由 MainActivity 在 [BuildConfig.DEBUG] 守卫下调用）。
 *
 * 触发：`am start ... --es xdP1Url <url>`。无该 extra 时零副作用，手动使用行为不受影响。
 * 可选：`--es xdP1Target <targetRef>`（如 `mediastore:downloads`）；缺省时 options=null，保持私有默认行为。
 *
 * 执行路径与 UI 完全一致：
 *  - NewTaskSheet → TasksViewModel.addTasks → TaskRepository.addTasks（本类直接调仓库同一入口）
 *  - TasksViewModel.pause/resume → TaskRepository.performAction（本类用同一 performAction）
 *    （AppContainer.USE_MOCK_ENGINE=false 时 AppContainer.taskRepository 即 EngineTaskRepository）
 *
 * 流程：等待仓库就绪 → add → 观察到 downloading 且 completedBytes>0 → pause →
 * 确认 paused 且 completedBytes 冻结 ≥2s（允许暂停后 1 tick 落盘噪点）→ resume →
 * 观察到 completedBytes 增长 → completed（completedBytes==totalBytes==URL 中 size）。
 *
 * 日志：`<filesDir>/p1-chain.log`，每行
 *   `<epochMs> <phase> <taskId> <state> <completedBytes> <totalBytes> <speedBps> <detail>`
 * phase: trigger/snapshot/add/downloading/paused-frozen/resumed/completed/PASS/FAIL；
 * detail 中空白替换为 `_`，保证按空白切分恒为 8 列。每行 append 后立即 flush。
 */
object P1ChainHarness {
    const val EXTRA_URL = "xdP1Url"
    const val EXTRA_TARGET = "xdP1Target"
    const val EXTRA_HEADERS_REF = "xdP1HeadersRef"
    const val EXTRA_PROXY_REF = "xdP1ProxyRef"

    /** SecretStore ref 规则（与 SecretStoreRules 一致）：仅 ASCII 字母数字点下划线连字符，1..128。 */
    private val REF_RE = Regex("^[A-Za-z0-9._-]{1,128}$")

    private const val TAG = "XdP1Harness"
    private const val LOG_NAME = "p1-chain.log"

    private const val READY_TIMEOUT_MS = 25_000L
    private const val DOWNLOADING_TIMEOUT_MS = 25_000L
    private const val PAUSE_TIMEOUT_MS = 10_000L
    private const val FREEZE_CONFIRM_MS = 2_000L
    private const val FREEZE_TIMEOUT_MS = 15_000L
    private const val RESUME_TIMEOUT_MS = 20_000L
    private const val COMPLETE_TIMEOUT_MS = 45_000L
    private const val OVERALL_TIMEOUT_MS = 90_000L
    private const val FREEZE_POLL_MS = 200L

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val started = AtomicBoolean(false)

    /** 仅在 debug 构建且 Intent 携带 xdP1Url 时启动一次；其余情况直接返回。 */
    fun maybeStart(context: Context, intent: Intent?) {
        if (!BuildConfig.DEBUG) return
        val url = intent?.getStringExtra(EXTRA_URL)?.trim().orEmpty()
        if (url.isEmpty()) return
        val targetRef = intent?.getStringExtra(EXTRA_TARGET)?.trim().orEmpty().ifEmpty { null }
        val headersRef = intent?.getStringExtra(EXTRA_HEADERS_REF)?.trim().orEmpty().ifEmpty { null }
        val proxyRef = intent?.getStringExtra(EXTRA_PROXY_REF)?.trim().orEmpty().ifEmpty { null }
        if (!started.compareAndSet(false, true)) {
            Log.i(TAG, "already started in this process; ignoring duplicate intent")
            return
        }
        val appContext = context.applicationContext
        scope.launch {
            val log = ChainLog(File(appContext.filesDir, LOG_NAME))
            try {
                if (headersRef != null && !REF_RE.matches(headersRef)) {
                    log.write("FAIL", "-", "none", 0, 0, 0, "reason=invalid_headers_ref")
                    return@launch
                }
                if (proxyRef != null && !REF_RE.matches(proxyRef)) {
                    log.write("FAIL", "-", "none", 0, 0, 0, "reason=invalid_proxy_ref")
                    return@launch
                }
                val outcome = withTimeoutOrNull(OVERALL_TIMEOUT_MS) {
                    execute(appContext, url, targetRef, headersRef, proxyRef, log)
                }
                if (outcome == null) {
                    log.write("FAIL", "-", "timeout", 0, 0, 0, "reason=overall_timeout_ms=$OVERALL_TIMEOUT_MS")
                }
            } catch (t: Throwable) {
                val detail = "reason=exception_class=${t.javaClass.simpleName},message=${sanitize(t.message ?: "-")}"
                log.write("FAIL", "-", "error", 0, 0, 0, detail)
                Log.e(TAG, "harness aborted: ${t.javaClass.simpleName}: ${t.message}")
            } finally {
                log.close()
            }
        }
    }

    private suspend fun execute(
        context: Context,
        url: String,
        targetRef: String?,
        headersRef: String?,
        proxyRef: String?,
        log: ChainLog,
    ) {
        val app = context.applicationContext as? XdApp
        val repository = app?.container?.taskRepository as? EngineTaskRepository
        if (repository == null) {
            log.write("FAIL", "-", "none", 0, 0, 0, "reason=repository_unavailable")
            return
        }
        val expectedSize = Regex("[?&]size=(\\d+)").find(url)?.groupValues?.getOrNull(1)?.toLongOrNull()
        log.write(
            "trigger", "-", "none", 0, 0, 0,
            "url=$url,expectedSize=${expectedSize ?: -1L},target=${targetRef ?: "-"}," +
                "headersRef=${headersRef ?: "-"},proxyRef=${proxyRef ?: "-"}",
        )

        // 1) 等仓库绑定 + 首轮 task.list 同步完成（EngineTaskRepository.ready）。
        val ready = withTimeoutOrNull(READY_TIMEOUT_MS) { repository.ready.first { it } }
        if (ready != true) {
            log.write("FAIL", "-", "none", 0, 0, 0, "reason=engine_not_ready,timeoutMs=$READY_TIMEOUT_MS")
            return
        }

        // 2) 与 UI 新建提交同一入口：TaskRepository.addTasks(url, options)。
        //    未传 xdP1Target/xdP1HeadersRef/xdP1ProxyRef 时 options=null（现有默认）；
        //    传了则原样带入 TaskAddOptions（conflict 保持默认 null），由引擎经 SecretStore 解析 ref。
        val addOptions = if (targetRef == null && headersRef == null && proxyRef == null) {
            null
        } else {
            TaskAddOptions(targetRef = targetRef, headersRef = headersRef, proxyRef = proxyRef)
        }
        val addResult = try {
            repository.addTasks(listOf(url), addOptions)
        } catch (e: EngineException) {
            log.write(
                "FAIL", "-", "none", 0, 0, 0,
                "reason=task_add_error,code=${e.error.code.wire},detail=${sanitize(e.error.detail ?: "-")}",
            )
            return
        } catch (t: Throwable) {
            log.write("FAIL", "-", "none", 0, 0, 0, "reason=task_add_exception,class=${t.javaClass.simpleName}")
            return
        }
        val added = addResult.tasks.firstOrNull()
        if (added == null) {
            log.write("FAIL", "-", "none", 0, 0, 0, "reason=task_add_empty")
            return
        }
        val taskId = added.id
        log.write("add", taskId, added.state.wire, 0, 0, 0, "add_ok,name=${sanitize(added.name ?: "-")}")

        val latest = MutableStateFlow<TaskSummary?>(null)
        val collector = scope.launch {
            var lastKey = ""
            repository.observeTasks().collect { list ->
                val task = list.firstOrNull { it.id == taskId } ?: return@collect
                latest.value = task
                val key = "${task.rev}/${task.state.wire}/${task.completedBytes}"
                if (key != lastKey) {
                    lastKey = key
                    log.write(
                        "snapshot", taskId, task.state.wire, task.completedBytes,
                        task.totalBytes ?: -1L, task.speedBps,
                        "rev=${task.rev},target=${targetRef ?: "-"}",
                    )
                }
            }
        }
        try {
            // 3) 观察到 downloading 且 completedBytes > 0。
            val downloading = withTimeoutOrNull(DOWNLOADING_TIMEOUT_MS) {
                latest.filterNotNull().first { it.state.wire == "downloading" && it.completedBytes > 0L }
            }
            if (downloading == null) {
                val cur = latest.value
                log.write(
                    "FAIL", taskId, cur?.state?.wire ?: "unknown", cur?.completedBytes ?: 0,
                    cur?.totalBytes ?: -1L, cur?.speedBps ?: 0,
                    "reason=no_downloading_with_bytes,timeoutMs=$DOWNLOADING_TIMEOUT_MS",
                )
                return
            }
            log.write(
                "downloading", taskId, downloading.state.wire, downloading.completedBytes,
                downloading.totalBytes ?: -1L, downloading.speedBps,
                "total=${downloading.totalBytes ?: -1L}",
            )
            if (downloading.state.wire != "downloading") {
                log.write("FAIL", taskId, downloading.state.wire, downloading.completedBytes, downloading.totalBytes ?: -1L, downloading.speedBps, "reason=unexpected_state_before_pause")
                return
            }

            // 4) 暂停（与 TasksViewModel.pause 相同：performAction([id], PAUSE)）。
            val pauseResult = repository.performAction(listOf(taskId), TaskAction.PAUSE)
            val pauseItem = pauseResult.results.firstOrNull { it.id == taskId } ?: pauseResult.results.firstOrNull()
            if (pauseItem == null || !pauseItem.ok) {
                log.write(
                    "FAIL", taskId, downloading.state.wire, latest.value?.completedBytes ?: downloading.completedBytes,
                    latest.value?.totalBytes ?: -1L, latest.value?.speedBps ?: 0,
                    "reason=pause_rejected,code=${pauseItem?.error?.code?.wire ?: "none"},detail=${sanitize(pauseItem?.error?.detail ?: "-")}",
                )
                return
            }

            // 5) 确认进入 paused。
            val paused = withTimeoutOrNull(PAUSE_TIMEOUT_MS) {
                latest.filterNotNull().first { it.state.wire == "paused" }
            }
            if (paused == null) {
                val cur = latest.value
                log.write(
                    "FAIL", taskId, cur?.state?.wire ?: "unknown", cur?.completedBytes ?: 0,
                    cur?.totalBytes ?: -1L, cur?.speedBps ?: 0,
                    "reason=paused_state_not_reached,timeoutMs=$PAUSE_TIMEOUT_MS",
                )
                return
            }

            // 6) 冻结确认：paused 状态下 completedBytes 连续 ≥2s 不变（变化即重置窗口，天然容忍 1 tick 噪点）。
            var lastBytes = paused.completedBytes
            var stableSince = System.currentTimeMillis()
            var frozen: TaskSummary? = null
            var frozenAt = stableSince
            val freezeDeadline = stableSince + FREEZE_TIMEOUT_MS
            while (System.currentTimeMillis() < freezeDeadline) {
                delay(FREEZE_POLL_MS)
                val cur = latest.value ?: continue
                val now = System.currentTimeMillis()
                if (cur.state.wire == "completed") {
                    log.write(
                        "FAIL", taskId, cur.state.wire, cur.completedBytes, cur.totalBytes ?: -1L, cur.speedBps,
                        "reason=completed_during_pause",
                    )
                    return
                }
                if (cur.state.wire != "paused") {
                    // 暂离 paused：重置冻结窗口，等回到 paused 再计。
                    lastBytes = cur.completedBytes
                    stableSince = now
                    continue
                }
                if (cur.completedBytes != lastBytes) {
                    lastBytes = cur.completedBytes
                    stableSince = now
                    continue
                }
                val stableMs = now - stableSince
                if (stableMs >= FREEZE_CONFIRM_MS) {
                    frozen = cur
                    frozenAt = now
                    break
                }
            }
            if (frozen == null) {
                val cur = latest.value
                log.write(
                    "FAIL", taskId, cur?.state?.wire ?: "unknown", cur?.completedBytes ?: lastBytes,
                    cur?.totalBytes ?: -1L, cur?.speedBps ?: 0,
                    "reason=paused_not_frozen,windowMs=$FREEZE_TIMEOUT_MS,lastBytes=$lastBytes",
                )
                return
            }
            val frozenBytes = frozen.completedBytes
            val totalBytes = frozen.totalBytes ?: -1L
            if (totalBytes > 0L && frozenBytes >= totalBytes) {
                log.write("FAIL", taskId, frozen.state.wire, frozenBytes, totalBytes, frozen.speedBps, "reason=paused_at_total_no_room_to_resume")
                return
            }
            log.write(
                "paused-frozen", taskId, frozen.state.wire, frozenBytes, totalBytes, frozen.speedBps,
                "stableMs=${frozenAt - stableSince},thresholdMs=$FREEZE_CONFIRM_MS",
            )

            // 7) 续传（与 TasksViewModel.resume 相同：performAction([id], RESUME)）。
            val resumeResult = repository.performAction(listOf(taskId), TaskAction.RESUME)
            val resumeItem = resumeResult.results.firstOrNull { it.id == taskId } ?: resumeResult.results.firstOrNull()
            if (resumeItem == null || !resumeItem.ok) {
                log.write(
                    "FAIL", taskId, frozen.state.wire, frozenBytes, totalBytes, 0,
                    "reason=resume_rejected,code=${resumeItem?.error?.code?.wire ?: "none"},detail=${sanitize(resumeItem?.error?.detail ?: "-")}",
                )
                return
            }
            val resumed = withTimeoutOrNull(RESUME_TIMEOUT_MS) {
                latest.filterNotNull().first { it.state.wire == "downloading" && it.completedBytes > frozenBytes }
            }
            if (resumed == null) {
                val cur = latest.value
                log.write(
                    "FAIL", taskId, cur?.state?.wire ?: "unknown", cur?.completedBytes ?: frozenBytes,
                    cur?.totalBytes ?: -1L, cur?.speedBps ?: 0,
                    "reason=resume_not_observed,frozenBytes=$frozenBytes,timeoutMs=$RESUME_TIMEOUT_MS",
                )
                return
            }
            log.write(
                "resumed", taskId, resumed.state.wire, resumed.completedBytes, resumed.totalBytes ?: -1L,
                resumed.speedBps, "frozenBytes=$frozenBytes,delta=${resumed.completedBytes - frozenBytes}",
            )

            // 8) 等终态 completed（或 failed 提前失败）。
            val terminal = withTimeoutOrNull(COMPLETE_TIMEOUT_MS) {
                latest.filterNotNull().first { it.state.wire == "completed" || it.state.wire == "failed" }
            }
            if (terminal == null) {
                val cur = latest.value
                log.write(
                    "FAIL", taskId, cur?.state?.wire ?: "unknown", cur?.completedBytes ?: 0,
                    cur?.totalBytes ?: -1L, cur?.speedBps ?: 0,
                    "reason=completed_not_reached,timeoutMs=$COMPLETE_TIMEOUT_MS",
                )
                return
            }
            if (terminal.state.wire == "failed") {
                log.write(
                    "FAIL", taskId, terminal.state.wire, terminal.completedBytes, terminal.totalBytes ?: -1L,
                    terminal.speedBps,
                    "reason=task_failed,code=${terminal.error?.code?.wire ?: "none"},detail=${sanitize(terminal.error?.detail ?: "-")}",
                )
                return
            }
            val total = terminal.totalBytes
            if (total == null || terminal.completedBytes != total) {
                log.write(
                    "FAIL", taskId, terminal.state.wire, terminal.completedBytes, total ?: -1L,
                    terminal.speedBps, "reason=completed_bytes_mismatch",
                )
                return
            }
            if (expectedSize != null && total != expectedSize) {
                log.write(
                    "FAIL", taskId, terminal.state.wire, terminal.completedBytes, total,
                    terminal.speedBps, "reason=total_size_mismatch,expected=$expectedSize",
                )
                return
            }
            log.write(
                "completed", taskId, terminal.state.wire, terminal.completedBytes, total,
                terminal.speedBps, "expectedSize=${expectedSize ?: -1L}",
            )
            val ok = terminal.completedBytes == total && terminal.state.wire == "completed"
            log.write(
                if (ok) "PASS" else "FAIL", taskId, terminal.state.wire, terminal.completedBytes, total, 0,
                if (ok) "all_checks_ok" else "reason=final_check_failed",
            )
        } finally {
            collector.cancel()
        }
    }

    private fun sanitize(text: String): String = text.replace(Regex("\\s+"), "_").ifEmpty { "-" }

    /** 追加写日志；每行写出后立即 flush，进程被杀最多丢失当前未完成行。 */
    private class ChainLog(file: File) {
        private val lock = Any()
        private val stream: FileOutputStream = run {
            file.parentFile?.mkdirs()
            FileOutputStream(file, true)
        }
        @Volatile
        private var closed = false

        fun write(phase: String, taskId: String, state: String, completed: Long, total: Long, speed: Long, detail: String) {
            val safeDetail = sanitize(detail)
            val line = "${System.currentTimeMillis()} $phase ${taskId.ifEmpty { "-" }} ${state.ifEmpty { "-" }} " +
                "$completed $total $speed $safeDetail\n"
            synchronized(lock) {
                if (closed) return
                try {
                    stream.write(line.toByteArray(Charsets.UTF_8))
                    stream.flush()
                } catch (t: Throwable) {
                    Log.e(TAG, "log write failed: ${t.javaClass.simpleName}: ${t.message}")
                }
            }
        }

        fun close() {
            synchronized(lock) {
                if (closed) return
                closed = true
                try {
                    stream.flush()
                    stream.close()
                } catch (_: Throwable) {
                }
            }
        }
    }
}
