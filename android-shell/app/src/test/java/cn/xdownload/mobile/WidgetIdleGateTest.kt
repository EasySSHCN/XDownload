package cn.xdownload.mobile

import cn.xdownload.mobile.WidgetIdleGate.Kind
import cn.xdownload.mobile.WidgetIdleGate.State
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * v1.4.17 候选：小组件活动态闸门（[WidgetIdleGate]）JVM 单测（`:app:testDebugUnitTest`）。
 *
 * 对应 AGENTS.md 第 11 条 nit：旧实现单拍 null 即翻成「暂无活动任务」，桌面闪约 6s。
 * 这里只测纯函数三态，不依赖 Android 栈：
 *  · null×1 不翻转（保持活动帧，不清边沿）；
 *  · null×2 才翻转并刷新一次；
 *  · null 之后任一成功快照（含 count==0 的真实空闲）把连续失败计数清零；
 *  · 真实空闲仍按原语义**立即**边沿刷新，且边沿只消费一次。
 */
class WidgetIdleGateTest {

    /** 活动态起点（服务侧：上一拍 tellActive count>0）。 */
    private val active = State(wasActive = true, consecutiveNullSnaps = 0)

    @Test
    fun nullOnce_doesNotFlip() {
        // 单拍 RPC 超时（2.5s）落在 2s 轮询里：这一拍只是可疑信号，不能翻帧
        val d = WidgetIdleGate.next(active, Kind.UNREACHABLE)
        assertTrue("null×1 后仍应视为活动态（保持上一帧）", d.state.wasActive)
        assertFalse("null×1 不得触发小组件补刷", d.refreshWidget)
        assertEquals(1, d.state.consecutiveNullSnaps)
    }

    @Test
    fun nullTwice_flipsAndRefreshesOnce() {
        val first = WidgetIdleGate.next(active, Kind.UNREACHABLE)
        val second = WidgetIdleGate.next(first.state, Kind.UNREACHABLE)
        assertFalse("null×2（≥阈值）才翻转活动态", second.state.wasActive)
        assertTrue("翻转那一拍补刷一次小组件", second.refreshWidget)

        // 边沿只消费一次：第 3 拍 null 不再重复刷新
        val third = WidgetIdleGate.next(second.state, Kind.UNREACHABLE)
        assertFalse("边沿已消费，后续 null 不重复刷新", third.refreshWidget)
        assertFalse(third.state.wasActive)
    }

    @Test
    fun successAfterNull_resetsCounter() {
        val afterNull = WidgetIdleGate.next(active, Kind.UNREACHABLE)
        assertEquals(1, afterNull.state.consecutiveNullSnaps)

        // 任一成功快照（此处为仍有活动任务）→ 计数清零，且不因「恢复」而刷小组件
        val recovered = WidgetIdleGate.next(afterNull.state, Kind.ACTIVE)
        assertEquals("成功快照必须清零连续失败计数", 0, recovered.state.consecutiveNullSnaps)
        assertTrue(recovered.state.wasActive)
        assertFalse("恢复活动态无需补刷（进度由 5s 节流直推负责）", recovered.refreshWidget)

        // 清零后再次单拍 null：重新从 1 起算，仍不翻转
        val again = WidgetIdleGate.next(recovered.state, Kind.UNREACHABLE)
        assertEquals(1, again.state.consecutiveNullSnaps)
        assertTrue(again.state.wasActive)
        assertFalse(again.refreshWidget)
    }

    @Test
    fun realIdle_refreshesImmediatelyOnce() {
        // 真实空闲（snap != null && count == 0）：保持原语义 —— 边沿立即刷新，不等 2 拍
        val idle = WidgetIdleGate.next(active, Kind.IDLE)
        assertFalse(idle.state.wasActive)
        assertTrue("真实空闲仍在边沿立即刷新一次", idle.refreshWidget)

        val idleAgain = WidgetIdleGate.next(idle.state, Kind.IDLE)
        assertFalse("无活动态重复空闲不再刷新", idleAgain.refreshWidget)
        // 断言对象必须是本拍结果 idleAgain（早先的 idle 是上一拍对象，断言它等于没断言本拍状态）
        assertEquals("连续空闲拍上计数保持清零", 0, idleAgain.state.consecutiveNullSnaps)
        assertFalse(idleAgain.state.wasActive)
    }

    @Test
    fun successfulIdle_zeroesNullStreak() {
        // null×1 之后引擎恢复但确实无任务（count==0）：计数清零，且这是真实空闲边沿 → 立即刷新一次
        val afterNull = WidgetIdleGate.next(active, Kind.UNREACHABLE)
        val idle = WidgetIdleGate.next(afterNull.state, Kind.IDLE)
        assertEquals("成功快照（含 count==0）必须清零连续失败计数", 0, idle.state.consecutiveNullSnaps)
        assertFalse(idle.state.wasActive)
        assertTrue("真实空闲边沿仍立即刷新", idle.refreshWidget)

        // null 后的成功空闲再拍一次：计数仍为 0、处于空闲态，且不重复刷新
        val idleAgain = WidgetIdleGate.next(idle.state, Kind.IDLE)
        assertEquals("null 后的成功空闲不得残留失败计数", 0, idleAgain.state.consecutiveNullSnaps)
        assertFalse("空闲态重复快照不再补刷", idleAgain.refreshWidget)
        assertFalse(idleAgain.state.wasActive)
    }
}
