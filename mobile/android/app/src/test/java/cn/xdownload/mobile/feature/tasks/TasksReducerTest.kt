package cn.xdownload.mobile.feature.tasks

import cn.xdownload.mobile.contract.TaskKind
import cn.xdownload.mobile.contract.TaskState
import cn.xdownload.mobile.contract.TaskSummary
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/** 纯函数 reducer / filter / 格式化单测（W-09 第一增量，主机 JVM 运行）。 */
class TasksReducerTest {

    private fun task(
        id: String,
        state: TaskState,
        total: Long? = 1_000L,
        completed: Long = 0L,
        speed: Long = 0L,
    ): TaskSummary = TaskSummary(
        id = id,
        rev = 1L,
        kind = TaskKind.HTTP,
        state = state,
        name = "$id.bin",
        totalBytes = total,
        completedBytes = completed,
        speedBps = speed,
        etaSec = null,
        connections = 0L,
        targetRef = "https://example.org/$id.bin",
        relPath = "Download/",
        error = null,
        createdAt = 1L,
        startedAt = null,
        completedAt = null,
    )

    private val sample = listOf(
        task("a", TaskState.DOWNLOADING, completed = 400L, speed = 1_000L),
        task("b", TaskState.WAITING),
        task("c", TaskState.CONNECTING),
        task("d", TaskState.VERIFYING, completed = 900L, speed = 300L),
        task("e", TaskState.PAUSED, completed = 100L),
        task("f", TaskState.COMPLETED, completed = 1_000L),
        task("g", TaskState.FAILED),
        task("h", TaskState.FAILED),
    )

    @Test
    fun filterCountsGroupStates() {
        val counts = countByFilter(sample)
        assertEquals(8, counts[TaskFilter.ALL])
        assertEquals(4, counts[TaskFilter.ACTIVE])
        assertEquals(1, counts[TaskFilter.PAUSED])
        assertEquals(1, counts[TaskFilter.COMPLETED])
        assertEquals(2, counts[TaskFilter.FAILED])
    }

    @Test
    fun reduceAppliesFilterAndAggregatesSpeedAndActiveCount() {
        val state = reduceTasks(sample, TaskFilter.PAUSED)
        assertEquals(TaskFilter.PAUSED, state.filter)
        assertEquals(listOf("e"), state.visibleTasks.map { it.id })
        assertEquals(8, state.tasks.size)
        // 只有 DOWNLOADING 计入总速度：a=1000（d 处于 VERIFYING，不计入）
        assertEquals(1_000L, state.totalSpeedBps)
        assertEquals(4, state.activeCount)
        assertTrue(state.loaded)
    }

    @Test
    fun reduceActiveFilterIncludesWaitingConnectingDownloadingVerifying() {
        val state = reduceTasks(sample, TaskFilter.ACTIVE)
        assertEquals(listOf("a", "b", "c", "d"), state.visibleTasks.map { it.id })
        assertTrue(matchesFilter(sample[3], TaskFilter.ACTIVE))
        assertFalse(matchesFilter(sample[4], TaskFilter.ACTIVE))
    }

    @Test
    fun reduceEmptyListPreservesFilterAndCountsZero() {
        val state = reduceTasks(emptyList(), TaskFilter.FAILED, loaded = true)
        assertTrue(state.visibleTasks.isEmpty())
        assertEquals(0, state.counts[TaskFilter.ALL] ?: -1)
        assertEquals(0L, state.totalSpeedBps)
        assertEquals(0, state.activeCount)
    }

    @Test
    fun reduceCarriesLoadingAndSyncFailureFlags() {
        val loading = reduceTasks(emptyList(), TaskFilter.ALL, loaded = false)
        assertFalse(loading.loaded)
        assertFalse(loading.syncFailed)
        val failed = reduceTasks(emptyList(), TaskFilter.ALL, loaded = true, syncFailed = true)
        assertTrue(failed.loaded)
        assertTrue(failed.syncFailed)
        val ok = reduceTasks(sample, TaskFilter.ALL)
        assertTrue(ok.loaded)
        assertFalse(ok.syncFailed)
    }

    @Test
    fun reduceCarriesEngineDegradedFlagForBanner() {
        val normal = reduceTasks(sample, TaskFilter.ALL)
        assertFalse(normal.engineDegraded)
        val degraded = reduceTasks(sample, TaskFilter.ALL, engineDegraded = true)
        assertTrue(degraded.engineDegraded)
        assertTrue(degraded.loaded)
        assertEquals(8, degraded.tasks.size)
    }

    @Test
    fun progressHandlesUnknownAndOverflowTotals() {
        assertEquals(0.4f, progressFraction(task("x", TaskState.DOWNLOADING, total = 1_000L, completed = 400L)), 0.0001f)
        assertEquals(1f, progressFraction(task("x", TaskState.DOWNLOADING, total = 1_000L, completed = 5_000L)), 0.0001f)
        assertEquals(0f, progressFraction(task("x", TaskState.DOWNLOADING, total = null, completed = 500L)), 0.0001f)
        assertEquals(0f, progressFraction(task("x", TaskState.DOWNLOADING, total = 0L, completed = 0L)), 0.0001f)
        assertEquals("40%", progressPercentText(task("x", TaskState.DOWNLOADING, total = 1_000L, completed = 400L)))
    }

    @Test
    fun formattersRenderBytesSpeedEtaAndDuration() {
        assertEquals("512 B", formatBytes(512L))
        assertEquals("1.0 KB", formatBytes(1_024L))
        assertEquals("1.5 MB", formatBytes(1_572_864L))
        assertEquals("--", formatBytes(null))
        assertEquals("0 B/s", formatSpeed(0L))
        assertEquals("1.5 MB/s", formatSpeed(1_572_864L))
        assertEquals("--", formatEta(null))
        assertEquals("--", formatEta(-1L))
        assertEquals("15:14", formatEta(914L))
        assertEquals("1:01:01", formatEta(3_661L))
        assertEquals("42s", formatDuration(42L))
        assertEquals("2m 5s", formatDuration(125L))
        assertEquals("1h 2m", formatDuration(3_725L))
    }
}
