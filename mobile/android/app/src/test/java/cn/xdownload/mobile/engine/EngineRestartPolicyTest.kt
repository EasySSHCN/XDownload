package cn.xdownload.mobile.engine

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/** JVM 单测：A-LC-4 :engine 自动重绑/重启限次/degraded/恢复（纯状态机）。 */
class EngineRestartPolicyTest {

    @Test
    fun firstTwoLossesRebindAndThirdWithinWindowDegrades() {
        val p = EngineRestartPolicy()
        val first = p.onBindingLost(1_000L)
        assertEquals(EngineRestartAction.REBIND, first.action)
        assertEquals(1, first.attempt)
        assertEquals(500L, first.delayMs)
        assertFalse(p.degraded)

        val second = p.onBindingLost(2_000L)
        assertEquals(EngineRestartAction.REBIND, second.action)
        assertEquals(2, second.attempt)
        assertFalse(p.degraded)

        val third = p.onBindingLost(3_000L)
        assertEquals(EngineRestartAction.DEGRADED, third.action)
        assertEquals(2, third.attempt)
        assertEquals(0L, third.delayMs)
        assertTrue(p.degraded)
        assertEquals(2, p.recentRestartCount(3_000L))
    }

    @Test
    fun degradedIgnoresFurtherLossCallbacks() {
        val p = EngineRestartPolicy()
        p.onBindingLost(0L)
        p.onBindingLost(100L)
        assertEquals(EngineRestartAction.DEGRADED, p.onBindingLost(200L).action)
        val again = p.onBindingLost(300L)
        assertEquals(EngineRestartAction.IGNORE_DEGRADED, again.action)
        assertTrue(p.degraded)
        assertEquals(2, again.attempt)
    }

    @Test
    fun healthySyncResetsCounterAndDegraded() {
        val p = EngineRestartPolicy()
        p.onBindingLost(0L)
        p.onBindingLost(100L)
        p.onHealthy(200L)
        assertFalse(p.degraded)
        assertEquals(0, p.recentRestartCount(200L))
        // 成功重置后重新从第 1 次计，仍允许 2 次自动重绑。
        assertEquals(1, p.onBindingLost(300L).attempt)
        assertEquals(EngineRestartAction.REBIND, p.onBindingLost(400L).action)
        assertEquals(EngineRestartAction.DEGRADED, p.onBindingLost(500L).action)
    }

    @Test
    fun healthyAlsoClearsDegraded() {
        val p = EngineRestartPolicy()
        p.onBindingLost(0L)
        p.onBindingLost(100L)
        p.onBindingLost(200L)
        assertTrue(p.degraded)
        p.onHealthy(300L)
        assertFalse(p.degraded)
        assertEquals(0, p.recentRestartCount(300L))
        assertEquals(EngineRestartAction.REBIND, p.onBindingLost(400L).action)
    }

    @Test
    fun windowExpiryDropsOldRestarts() {
        val p = EngineRestartPolicy()
        assertEquals(EngineRestartAction.REBIND, p.onBindingLost(0L).action)
        assertEquals(EngineRestartAction.REBIND, p.onBindingLost(5_000L).action)
        // 10_001 时 0 已过期、5_000 仍在窗口内。
        assertEquals(1, p.recentRestartCount(10_001L))
        // 15_001 时两条都已满 10 s 过期，窗口清零后可重新自动重绑。
        assertEquals(0, p.recentRestartCount(15_001L))
        val later = p.onBindingLost(15_001L)
        assertEquals(EngineRestartAction.REBIND, later.action)
        assertEquals(1, later.attempt)
        assertFalse(p.degraded)
    }

    @Test
    fun boundaryAtWindowEdgeExpiresAtExactlyWindowAge() {
        val p = EngineRestartPolicy(windowMs = 10_000L)
        p.onBindingLost(1_000L)
        assertEquals(1, p.recentRestartCount(10_999L))
        assertEquals(0, p.recentRestartCount(11_000L))
    }

    @Test
    fun userRecoveryResetsDegradedAndCounter() {
        val p = EngineRestartPolicy()
        p.onBindingLost(0L)
        p.onBindingLost(100L)
        p.onBindingLost(200L)
        assertTrue(p.degraded)
        val recovered = p.onUserRecovery(300L)
        assertEquals(EngineRestartAction.REBIND, recovered.action)
        assertEquals(0, recovered.attempt)
        assertFalse(p.degraded)
        assertEquals(0, p.recentRestartCount(300L))
        // 恢复后再次失联重新从第 1 次计，不会立即 degraded。
        assertEquals(1, p.onBindingLost(400L).attempt)
        assertFalse(p.degraded)
    }

    @Test
    fun customWindowAndMaxAreHonored() {
        val p = EngineRestartPolicy(windowMs = 3_000L, maxRestarts = 1, rebindDelayMs = 250L)
        val first = p.onBindingLost(0L)
        assertEquals(EngineRestartAction.REBIND, first.action)
        assertEquals(250L, first.delayMs)
        assertEquals(EngineRestartAction.DEGRADED, p.onBindingLost(1_000L).action)
        assertTrue(p.degraded)
    }
}
