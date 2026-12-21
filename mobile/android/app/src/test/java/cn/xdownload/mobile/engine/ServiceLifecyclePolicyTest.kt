package cn.xdownload.mobile.engine

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** JVM 单测：前台服务生命周期状态机（A-LC-1..3 / A-FGS-1..3 的判定部分，纯逻辑）。 */
class ServiceLifecyclePolicyTest {

    @Test
    fun activeTaskStartsForegroundAndCancelsIdle() {
        val p = ServiceLifecyclePolicy()
        val d = p.onState(1_000L, activeTasks = 1, uiAttached = false, userOperation = false)
        assertEquals(listOf(LifecycleAction.START_FOREGROUND), d.actions)
        assertTrue(d.foreground)
        assertNull(d.idleDeadlineMs)
    }

    @Test
    fun idleWithoutUiStopsAfterSixtySeconds() {
        val p = ServiceLifecyclePolicy()
        val d = p.onState(1_000L, activeTasks = 0, uiAttached = false, userOperation = false)
        assertTrue(d.actions.isEmpty())
        assertEquals(61_000L, d.idleDeadlineMs)
        // 59 s 时不到点
        val early = p.onIdleTick(60_000L, 0, uiAttached = false, userOperation = false)
        assertTrue(early.actions.isEmpty())
        // 到点：先撤前台（如仍在）再 stopSelf
        val due = p.onIdleTick(61_000L, 0, uiAttached = false, userOperation = false)
        assertEquals(listOf(LifecycleAction.STOP_SELF_IDLE), due.actions)
        assertNull(due.idleDeadlineMs)
    }

    @Test
    fun newTaskInsideGraceCancelsIdleExit() {
        val p = ServiceLifecyclePolicy()
        p.onState(0L, activeTasks = 0, uiAttached = false, userOperation = false)
        val resumed = p.onState(59_000L, activeTasks = 1, uiAttached = false, userOperation = false)
        assertEquals(listOf(LifecycleAction.START_FOREGROUND), resumed.actions)
        assertNull(resumed.idleDeadlineMs)
        val tick = p.onIdleTick(70_000L, activeTasks = 1, uiAttached = false, userOperation = false)
        assertTrue(tick.actions.isEmpty())
    }

    @Test
    fun uiBindingKeepsServiceAliveWithoutForeground() {
        val p = ServiceLifecyclePolicy()
        val d = p.onState(0L, activeTasks = 0, uiAttached = true, userOperation = false)
        assertTrue(d.actions.isEmpty())
        assertNull(d.idleDeadlineMs)
        assertFalse(d.foreground)
        val tick = p.onIdleTick(120_000L, activeTasks = 0, uiAttached = true, userOperation = false)
        assertTrue(tick.actions.isEmpty())
    }

    @Test
    fun allPausedDropsForegroundButKeepsBoundService() {
        val p = ServiceLifecyclePolicy()
        p.onState(0L, activeTasks = 2, uiAttached = false, userOperation = false)
        val d = p.onState(1_000L, activeTasks = 0, uiAttached = true, userOperation = false)
        assertEquals(listOf(LifecycleAction.STOP_FOREGROUND), d.actions)
        assertFalse(d.foreground)
        assertNull(d.idleDeadlineMs)
    }

    @Test
    fun leavingUiAfterPauseStartsIdleGrace() {
        val p = ServiceLifecyclePolicy()
        p.onState(0L, activeTasks = 1, uiAttached = true, userOperation = false)
        p.onState(1_000L, activeTasks = 0, uiAttached = true, userOperation = false)
        val d = p.onState(2_000L, activeTasks = 0, uiAttached = false, userOperation = false)
        assertEquals(62_000L, d.idleDeadlineMs)
        val due = p.onIdleTick(62_000L, 0, uiAttached = false, userOperation = false)
        assertTrue(due.actions.contains(LifecycleAction.STOP_SELF_IDLE))
    }

    @Test
    fun userOperationCountsAsForegroundAndBlocksIdle() {
        val p = ServiceLifecyclePolicy()
        val d = p.onState(0L, activeTasks = 0, uiAttached = true, userOperation = true)
        assertEquals(listOf(LifecycleAction.START_FOREGROUND), d.actions)
        assertNull(d.idleDeadlineMs)
        val after = p.onState(2_000L, activeTasks = 0, uiAttached = false, userOperation = false)
        assertEquals(listOf(LifecycleAction.STOP_FOREGROUND), after.actions)
        assertNotNull(after.idleDeadlineMs)
    }

    @Test
    fun timeoutStopsForegroundAndBlocksAutoRestart() {
        val p = ServiceLifecyclePolicy()
        p.onState(0L, activeTasks = 1, uiAttached = false, userOperation = false)
        val d = p.onTimeout(10_000L, uiAttached = false)
        assertTrue(p.timeoutBlocked)
        assertTrue(d.actions.contains(LifecycleAction.STOP_FOREGROUND))
        assertTrue(d.actions.contains(LifecycleAction.STOP_SELF_IDLE))
        assertNull(d.idleDeadlineMs)
        // 任务事件稍后到达（active 仍 >0）也不得自动重新前台
        val after = p.onState(10_100L, activeTasks = 1, uiAttached = false, userOperation = false)
        assertFalse(after.actions.contains(LifecycleAction.START_FOREGROUND))
        assertNull(after.idleDeadlineMs)
        // 到点 tick 也不应再发 stopSelf（已退出/不重复）
        val tick = p.onIdleTick(200_000L, activeTasks = 1, uiAttached = false, userOperation = false)
        assertTrue(tick.actions.isEmpty())
    }

    @Test
    fun timeoutWithUiAttachedKeepsBoundService() {
        val p = ServiceLifecyclePolicy(idleGraceMs = 5_000L)
        p.onState(0L, activeTasks = 1, uiAttached = true, userOperation = false)
        val d = p.onTimeout(1_000L, uiAttached = true)
        assertEquals(listOf(LifecycleAction.STOP_FOREGROUND), d.actions)
        assertTrue(p.timeoutBlocked)
        assertFalse(d.actions.contains(LifecycleAction.STOP_SELF_IDLE))
    }

    @Test
    fun timeoutWithUiStopsWhenUiLeavesAndNoActiveTasks() {
        val p = ServiceLifecyclePolicy()
        p.onState(0L, activeTasks = 1, uiAttached = true, userOperation = false)
        p.onTimeout(1_000L, uiAttached = true)
        // 任务已被暂停（active=0），UI 绑定随后离开：不再等待宽限，直接 stopSelf。
        val d = p.onState(2_000L, activeTasks = 0, uiAttached = false, userOperation = false)
        assertEquals(listOf(LifecycleAction.STOP_SELF_IDLE), d.actions)
        assertNull(d.idleDeadlineMs)
    }

    @Test
    fun resumeFromTimeoutStartsForegroundAgain() {
        val p = ServiceLifecyclePolicy()
        p.onState(0L, activeTasks = 1, uiAttached = false, userOperation = false)
        p.onTimeout(1_000L, uiAttached = false)
        val resumed = p.onUserInitiated(2_000L, activeTasks = 1, uiAttached = true, userOperation = true)
        assertFalse(p.timeoutBlocked)
        assertEquals(listOf(LifecycleAction.START_FOREGROUND), resumed.actions)
        assertTrue(resumed.foreground)
    }

    @Test
    fun activityDropsToZeroStopsForegroundImmediately() {
        val p = ServiceLifecyclePolicy()
        p.onState(0L, activeTasks = 3, uiAttached = false, userOperation = false)
        val d = p.onState(5_000L, activeTasks = 0, uiAttached = false, userOperation = false)
        assertEquals(listOf(LifecycleAction.STOP_FOREGROUND), d.actions)
        assertFalse(d.foreground)
        assertEquals(65_000L, d.idleDeadlineMs)
    }

    @Test
    fun customGraceIsHonored() {
        val p = ServiceLifecyclePolicy(idleGraceMs = 3_000L)
        val d = p.onState(100L, 0, uiAttached = false, userOperation = false)
        assertEquals(3_100L, d.idleDeadlineMs)
        val notYet = p.onIdleTick(3_099L, 0, false, false)
        assertTrue(notYet.actions.isEmpty())
        val due = p.onIdleTick(3_100L, 0, false, false)
        assertEquals(listOf(LifecycleAction.STOP_SELF_IDLE), due.actions)
    }
}
