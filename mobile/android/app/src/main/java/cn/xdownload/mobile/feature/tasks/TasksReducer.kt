package cn.xdownload.mobile.feature.tasks

import cn.xdownload.mobile.contract.TaskState
import cn.xdownload.mobile.contract.TaskSummary
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import kotlin.math.roundToInt

/** 任务页筛选（主方案 §9.2：全部 / 下载中 / 已暂停 / 已完成 / 失败）。 */
enum class TaskFilter(val storageKey: String) {
    ALL("all"),
    ACTIVE("active"),
    PAUSED("paused"),
    COMPLETED("completed"),
    FAILED("failed"),
}

/**
 * 任务页 UI 状态（单向数据流：Repository → ViewModel → StateFlow<TasksUiState> → Compose）。
 *  - loaded=false：首轮 task.list 未完成 → 骨架屏；
 *  - syncFailed=true：首轮同步失败 → 错误态/横幅（可重试）。
 */
data class TasksUiState(
    val tasks: List<TaskSummary> = emptyList(),
    val visibleTasks: List<TaskSummary> = emptyList(),
    val filter: TaskFilter = TaskFilter.ALL,
    val counts: Map<TaskFilter, Int> = emptyMap(),
    val totalSpeedBps: Long = 0L,
    val activeCount: Int = 0,
    val loaded: Boolean = false,
    val syncFailed: Boolean = false,
    /** A-LC-4：:engine 连续失联超限进入 degraded，显示「后台下载已中断，点此恢复」横幅。 */
    val engineDegraded: Boolean = false,
)

/** 活动态：等待 / 连接中 / 下载中 / 校验中都计入「下载中」筛选与活动数。 */
fun isActiveState(state: TaskState): Boolean =
    state == TaskState.WAITING || state == TaskState.CONNECTING ||
        state == TaskState.DOWNLOADING || state == TaskState.VERIFYING

fun matchesFilter(task: TaskSummary, filter: TaskFilter): Boolean = when (filter) {
    TaskFilter.ALL -> true
    TaskFilter.ACTIVE -> isActiveState(task.state)
    TaskFilter.PAUSED -> task.state == TaskState.PAUSED
    TaskFilter.COMPLETED -> task.state == TaskState.COMPLETED
    TaskFilter.FAILED -> task.state == TaskState.FAILED
}

fun countByFilter(tasks: List<TaskSummary>): Map<TaskFilter, Int> =
    TaskFilter.entries.associateWith { filter -> tasks.count { matchesFilter(it, filter) } }

fun filterTasks(tasks: List<TaskSummary>, filter: TaskFilter): List<TaskSummary> =
    tasks.filter { matchesFilter(it, filter) }

/** 纯函数 reducer：由任务快照 + 当前筛选推导整页状态（可单测）。 */
fun reduceTasks(
    tasks: List<TaskSummary>,
    filter: TaskFilter,
    loaded: Boolean = true,
    syncFailed: Boolean = false,
    engineDegraded: Boolean = false,
): TasksUiState {
    val counts = countByFilter(tasks)
    return TasksUiState(
        tasks = tasks,
        visibleTasks = filterTasks(tasks, filter),
        filter = filter,
        counts = counts,
        totalSpeedBps = tasks.filter { it.state == TaskState.DOWNLOADING }.sumOf { it.speedBps },
        activeCount = counts[TaskFilter.ACTIVE] ?: 0,
        loaded = loaded,
        syncFailed = syncFailed,
        engineDegraded = engineDegraded,
    )
}

fun progressFraction(task: TaskSummary): Float {
    val total = task.totalBytes ?: return 0f
    if (total <= 0L) return 0f
    return (task.completedBytes.toDouble() / total.toDouble()).coerceIn(0.0, 1.0).toFloat()
}

fun progressPercentText(task: TaskSummary): String =
    "${(progressFraction(task) * 100f).roundToInt()}%"

/** 二进制单位（KiB/MiB 语义，界面沿用 KB/MB/GB 简写）。 */
fun formatBytes(bytes: Long?): String {
    if (bytes == null || bytes < 0L) return "--"
    val units = arrayOf("B", "KB", "MB", "GB", "TB")
    var value = bytes.toDouble()
    var index = 0
    while (value >= 1024.0 && index < units.lastIndex) {
        value /= 1024.0
        index++
    }
    return if (index == 0) "$bytes B" else String.format(Locale.US, "%.1f %s", value, units[index])
}

fun formatSpeed(bps: Long): String =
    if (bps <= 0L) "0 B/s" else formatBytes(bps) + "/s"

fun formatEta(sec: Long?): String {
    if (sec == null || sec < 0L) return "--"
    val hours = sec / 3600L
    val minutes = (sec % 3600L) / 60L
    val seconds = sec % 60L
    return if (hours > 0L) {
        String.format(Locale.US, "%d:%02d:%02d", hours, minutes, seconds)
    } else {
        String.format(Locale.US, "%d:%02d", minutes, seconds)
    }
}

fun formatDuration(sec: Long): String {
    val safe = sec.coerceAtLeast(0L)
    val hours = safe / 3600L
    val minutes = (safe % 3600L) / 60L
    val seconds = safe % 60L
    return when {
        hours > 0L -> "${hours}h ${minutes}m"
        minutes > 0L -> "${minutes}m ${seconds}s"
        else -> "${seconds}s"
    }
}

fun formatTimestamp(epochSec: Long): String {
    if (epochSec <= 0L) return "--"
    val format = SimpleDateFormat("yyyy-MM-dd HH:mm", Locale.US)
    return format.format(Date(epochSec * 1000L))
}

/**
 * 保存目录显示拼接（bt-e2e-r3 附带发现②修复）：
 * 引擎 summary relPath = relDir/<容器名>（BT 任务容器名 download.bt，且 name 与容器同名）；
 * 旧实现 "${relPath}${name}" 裸拼接产生 "download.btdownload.bt"。
 * 规则：relPath 末段已含 name（BT 目录容器）→ 只显示 relPath；否则补 "/" 分隔。
 */
fun saveDirDisplay(relPath: String, name: String): String {
    val dir = relPath.trim().trimEnd('/')
    val base = name.trim().trim('/')
    if (dir.isEmpty()) return base
    if (base.isEmpty()) return dir
    if (dir == base || dir.endsWith("/$base")) return dir
    return "$dir/$base"
}
