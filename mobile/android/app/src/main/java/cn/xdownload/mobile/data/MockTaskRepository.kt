package cn.xdownload.mobile.data

import cn.xdownload.mobile.contract.ErrorCode
import cn.xdownload.mobile.contract.ErrorObject
import cn.xdownload.mobile.contract.QueueStats
import cn.xdownload.mobile.contract.TaskAction
import cn.xdownload.mobile.contract.TaskActionItemResult
import cn.xdownload.mobile.contract.TaskActionResult
import cn.xdownload.mobile.contract.TaskAddOptions
import cn.xdownload.mobile.contract.TaskAddResult
import cn.xdownload.mobile.contract.TaskAddTaskResult
import cn.xdownload.mobile.contract.TaskAddUrl
import cn.xdownload.mobile.contract.TaskKind
import cn.xdownload.mobile.contract.TaskState
import cn.xdownload.mobile.contract.TaskSummary
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import java.util.concurrent.atomic.AtomicLong
import kotlin.math.abs

/**
 * Mock 任务仓库：6 条假任务 + 1s 进度 tick（可通过 setTickingEnabled(false) 关闭）。
 * 仅用于 P1 UI 骨架联调，不接引擎、不发起任何网络请求。
 */
class MockTaskRepository(
    private val clockMs: () -> Long = { System.currentTimeMillis() },
    private val tickIntervalMs: Long = 1_000L,
    autoTick: Boolean = true,
) : TaskRepository {

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
    private val idCounter = AtomicLong(100)
    private var tickerJob: Job? = null
    private var tickCount = 0L

    private val _tasks = MutableStateFlow(seedTasks(clockMs() / 1000L))

    init {
        if (autoTick) setTickingEnabled(true)
    }

    override fun observeTasks(): Flow<List<TaskSummary>> = _tasks.asStateFlow()

    override fun setTickingEnabled(enabled: Boolean) {
        if (enabled) {
            if (tickerJob?.isActive == true) return
            tickerJob = scope.launch {
                while (isActive) {
                    delay(tickIntervalMs)
                    tick()
                }
            }
        } else {
            tickerJob?.cancel()
            tickerJob = null
        }
    }

    private fun tick() {
        tickCount += 1
        val nowSec = clockMs() / 1000L
        _tasks.update { list ->
            list.map { task ->
                when {
                    task.state == TaskState.DOWNLOADING -> {
                        val speed = task.speedBps.coerceAtLeast(1L)
                        val total = task.totalBytes
                        val nextCompleted = if (total != null) {
                            minOf(total, task.completedBytes + speed)
                        } else {
                            task.completedBytes + speed
                        }
                        if (total != null && nextCompleted >= total) {
                            task.copy(
                                rev = task.rev + 1,
                                state = TaskState.COMPLETED,
                                completedBytes = total,
                                speedBps = 0,
                                etaSec = 0,
                                connections = 0,
                                completedAt = nowSec,
                            )
                        } else {
                            val remaining = total?.let { (it - nextCompleted).coerceAtLeast(0L) }
                            val eta = remaining?.let { it / speed }
                            task.copy(
                                rev = task.rev + 1,
                                completedBytes = nextCompleted,
                                etaSec = eta,
                            )
                        }
                    }

                    task.state == TaskState.CONNECTING && tickCount % 2L == 0L -> {
                        val speed = speedForId(task.id)
                        task.copy(
                            rev = task.rev + 1,
                            state = TaskState.DOWNLOADING,
                            speedBps = speed,
                            etaSec = task.totalBytes?.let { (it - task.completedBytes).coerceAtLeast(0L) / speed },
                        )
                    }

                    // 等待中 / 暂停 / 校验 / 完成 / 失败：保持原状态
                    else -> task
                }
            }
        }
    }

    override suspend fun addTasks(
        urls: List<String>,
        options: TaskAddOptions?,
        urlKind: TaskKind?,
    ): TaskAddResult {
        val clean = urls.map { it.trim() }.filter { it.isNotEmpty() }
        val nowSec = clockMs() / 1000L
        val created = clean.map { url ->
            val seq = idCounter.incrementAndGet()
            val id = "mock-$seq"
            val kind = urlKind ?: kindOf(url)
            val total = 20_000_000L + abs(url.hashCode().toLong() % 480_000_000L)
            val speed = speedForId(id)
            val startPaused = options?.startPaused == true
            TaskSummary(
                id = id,
                rev = 1L,
                kind = kind,
                state = if (startPaused) TaskState.PAUSED else TaskState.DOWNLOADING,
                name = nameOf(url, seq),
                totalBytes = total,
                completedBytes = 0L,
                speedBps = if (startPaused) 0L else speed,
                etaSec = if (startPaused) null else total / speed,
                connections = if (startPaused) 0L else 4L,
                targetRef = url,
                relPath = options?.relDir ?: DEFAULT_DIR,
                error = null,
                createdAt = nowSec,
                startedAt = if (startPaused) null else nowSec,
                completedAt = null,
            )
        }
        if (created.isNotEmpty()) {
            _tasks.update { it + created }
        }
        return TaskAddResult(
            tasks = created.map { TaskAddTaskResult(id = it.id, state = it.state, name = it.name) },
        )
    }

    override suspend fun performAction(
        ids: List<String>,
        action: TaskAction,
        deleteFiles: Boolean?,
    ): TaskActionResult {
        val nowSec = clockMs() / 1000L
        val known = _tasks.value.associateBy { it.id }
        val results = ids.map { id ->
            val task = known[id]
            if (task == null) {
                TaskActionItemResult(
                    id = id,
                    ok = false,
                    error = ErrorObject(code = ErrorCode.E_NOT_FOUND, retryable = false, detail = "mock: task not found"),
                )
            } else {
                TaskActionItemResult(id = id, ok = true, error = null)
            }
        }
        val idSet = ids.toSet()
        _tasks.update { list ->
            list.mapNotNull { task ->
                if (task.id !in idSet) return@mapNotNull task
                when (action) {
                    TaskAction.PAUSE -> {
                        if (task.state == TaskState.WAITING || task.state == TaskState.CONNECTING ||
                            task.state == TaskState.DOWNLOADING || task.state == TaskState.VERIFYING
                        ) {
                            task.copy(rev = task.rev + 1, state = TaskState.PAUSED, speedBps = 0L)
                        } else {
                            task
                        }
                    }

                    TaskAction.RESUME -> {
                        if (task.state == TaskState.PAUSED || task.state == TaskState.FAILED) {
                            val speed = speedForId(task.id)
                            task.copy(
                                rev = task.rev + 1,
                                state = TaskState.DOWNLOADING,
                                speedBps = speed,
                                etaSec = task.totalBytes?.let { (it - task.completedBytes).coerceAtLeast(0L) / speed },
                                connections = 4L,
                                error = null,
                                startedAt = task.startedAt ?: nowSec,
                                completedAt = null,
                            )
                        } else {
                            task
                        }
                    }

                    TaskAction.RETRY -> {
                        // v2 新增动作：failed 任务重试 = 重新进入下载（mock 语义与 resume 一致）。
                        if (task.state == TaskState.FAILED) {
                            val speed = speedForId(task.id)
                            task.copy(
                                rev = task.rev + 1,
                                state = TaskState.DOWNLOADING,
                                speedBps = speed,
                                etaSec = task.totalBytes?.let { (it - task.completedBytes).coerceAtLeast(0L) / speed },
                                connections = 4L,
                                error = null,
                                startedAt = task.startedAt ?: nowSec,
                                completedAt = null,
                            )
                        } else {
                            task
                        }
                    }

                    TaskAction.REMOVE -> null

                    TaskAction.RE_TRIGGER_PUBLISH -> {
                        // v2 S2b2 遗留项：目录发布失败重试发布（mock 无宿主 staging，任务状态不变）。
                        task
                    }
                }
            }
        }
        return TaskActionResult(results = results)
    }

    /** 供「关于/调试」占位：mock 队列统计（契约 QueueStats 形状）。 */
    fun queueStats(): QueueStats {
        val list = _tasks.value
        return QueueStats(
            active = list.count { it.state == TaskState.DOWNLOADING || it.state == TaskState.CONNECTING }.toLong(),
            waiting = list.count { it.state == TaskState.WAITING }.toLong(),
            paused = list.count { it.state == TaskState.PAUSED }.toLong(),
            speedBps = list.filter { it.state == TaskState.DOWNLOADING }.sumOf { it.speedBps },
            sessionDown = list.sumOf { it.completedBytes },
            sessionUp = 0L,
            upBps = 0L,
        )
    }

    private fun kindOf(url: String): TaskKind = when {
        url.startsWith("magnet:", ignoreCase = true) -> TaskKind.MAGNET
        url.endsWith(".torrent", ignoreCase = true) -> TaskKind.BT
        url.startsWith("ftp://", ignoreCase = true) || url.startsWith("ftps://", ignoreCase = true) -> TaskKind.FTP
        url.contains(".m3u8", ignoreCase = true) -> TaskKind.HLS
        else -> TaskKind.HTTP
    }

    private fun nameOf(url: String, seq: Long): String {
        if (url.startsWith("magnet:", ignoreCase = true)) {
            val dn = Regex("[?&]dn=([^&]+)").find(url)?.groupValues?.getOrNull(1)
            return dn?.let { java.net.URLDecoder.decode(it, "UTF-8") } ?: "magnet-${seq}.torrent"
        }
        val withoutQuery = url.substringBefore('?').substringBefore('#').trimEnd('/')
        val segment = withoutQuery.substringAfterLast('/')
        return segment.ifBlank { "download-$seq.bin" }
    }

    private fun speedForId(id: String): Long = 600_000L + abs(id.hashCode().toLong() % 900_000L)

    companion object {
        const val DEFAULT_DIR = "Download/XDownload/"
    }
}

/** 6 条种子任务：3 活动（2 下载中 + 1 等待）、1 已暂停、1 已完成、1 失败。 */
internal fun seedTasks(nowSec: Long): List<TaskSummary> = listOf(
    TaskSummary(
        id = "t1",
        rev = 3L,
        kind = TaskKind.HTTP,
        state = TaskState.DOWNLOADING,
        name = "ubuntu-24.04.2-desktop-amd64.iso",
        totalBytes = 6_000_000_000L,
        completedBytes = 4_080_000_000L,
        speedBps = 2_100_000L,
        etaSec = 914L,
        connections = 8L,
        targetRef = "https://releases.ubuntu.com/24.04.2/ubuntu-24.04.2-desktop-amd64.iso",
        relPath = MockTaskRepository.DEFAULT_DIR,
        error = null,
        createdAt = nowSec - 3_600L,
        startedAt = nowSec - 3_500L,
        completedAt = null,
    ),
    TaskSummary(
        id = "t2",
        rev = 5L,
        kind = TaskKind.HTTP,
        state = TaskState.DOWNLOADING,
        name = "XDownload-Setup-1.4.19.exe",
        totalBytes = 85_000_000L,
        completedBytes = 27_000_000L,
        speedBps = 1_200_000L,
        etaSec = 48L,
        connections = 4L,
        targetRef = "https://download.xdownload.cn/releases/v1.4.19/XDownload-Setup-1.4.19.exe",
        relPath = MockTaskRepository.DEFAULT_DIR,
        error = null,
        createdAt = nowSec - 900L,
        startedAt = nowSec - 880L,
        completedAt = null,
    ),
    TaskSummary(
        id = "t3",
        rev = 8L,
        kind = TaskKind.MAGNET,
        state = TaskState.PAUSED,
        name = "debian-12.5.0-amd64-netinst.iso",
        totalBytes = 660_000_000L,
        completedBytes = 231_000_000L,
        speedBps = 0L,
        etaSec = null,
        connections = 0L,
        targetRef = "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=debian-12.5.0-amd64-netinst.iso",
        relPath = MockTaskRepository.DEFAULT_DIR,
        error = null,
        createdAt = nowSec - 7_200L,
        startedAt = nowSec - 7_100L,
        completedAt = null,
    ),
    TaskSummary(
        id = "t4",
        rev = 12L,
        kind = TaskKind.HTTP,
        state = TaskState.COMPLETED,
        name = "archlinux-2026.12.01-x86_64.iso",
        totalBytes = 1_250_000_000L,
        completedBytes = 1_250_000_000L,
        speedBps = 0L,
        etaSec = 0L,
        connections = 0L,
        targetRef = "https://mirrors.example.org/archlinux/iso/2026.12.01/archlinux-2026.12.01-x86_64.iso",
        relPath = MockTaskRepository.DEFAULT_DIR,
        error = null,
        createdAt = nowSec - 9_000L,
        startedAt = nowSec - 8_900L,
        completedAt = nowSec - 7_300L,
    ),
    TaskSummary(
        id = "t5",
        rev = 4L,
        kind = TaskKind.HTTP,
        state = TaskState.FAILED,
        name = "big-buck-bunny-4k.mkv",
        totalBytes = 3_200_000_000L,
        completedBytes = 1_100_000_000L,
        speedBps = 0L,
        etaSec = null,
        connections = 0L,
        targetRef = "https://media.example.org/demo/big-buck-bunny-4k.mkv",
        relPath = MockTaskRepository.DEFAULT_DIR,
        error = ErrorObject(code = ErrorCode.E_NETWORK, retryable = true, detail = "mock: connection reset by peer"),
        createdAt = nowSec - 5_400L,
        startedAt = nowSec - 5_300L,
        completedAt = null,
    ),
    TaskSummary(
        id = "t6",
        rev = 1L,
        kind = TaskKind.HTTP,
        state = TaskState.WAITING,
        name = "dataset-2026.tar.zst",
        totalBytes = 540_000_000L,
        completedBytes = 0L,
        speedBps = 0L,
        etaSec = null,
        connections = 0L,
        targetRef = "https://data.example.org/datasets/dataset-2026.tar.zst",
        relPath = MockTaskRepository.DEFAULT_DIR,
        error = null,
        createdAt = nowSec - 120L,
        startedAt = null,
        completedAt = null,
    ),
)
