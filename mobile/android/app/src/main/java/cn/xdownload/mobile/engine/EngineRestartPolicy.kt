package cn.xdownload.mobile.engine

/** A-LC-4 自动重绑策略的动作。 */
enum class EngineRestartAction {
    /** 允许自动重绑（第 1/2 次）。 */
    REBIND,

    /** 10 s 窗口内第 3 次失联：进入 degraded，不再自动重绑。 */
    DEGRADED,

    /** 已处于 degraded：忽略后续失联回调，等待用户点按恢复或恢复健康。 */
    IGNORE_DEGRADED,
}

data class EngineRestartDecision(
    val action: EngineRestartAction,
    /** 当前 10 s 窗口内已消耗的自动重启次数（DEGRADED 时等于上限）。 */
    val attempt: Int,
    val delayMs: Long = 0L,
)

/**
 * A-LC-4 纯状态机（主方案 §5.6）：
 *  - `:engine` 绑定失联（进程崩溃/onBindingDied/onNullBinding/bindService=false）后 10 s 窗口内
 *    自动重绑最多 [maxRestarts]（默认 2）次；
 *  - 窗口内第 3 次失联进入 degraded，不再自动重绑；
 *  - 引擎恢复健康（首轮 task.list 同步成功，即下载/列表真正恢复）或窗口过期 → 计数清零；
 *  - 用户在 degraded 横幅/通知点按「恢复」→ 清零计数并允许重新绑定。
 */
class EngineRestartPolicy(
    private val windowMs: Long = WINDOW_MS,
    private val maxRestarts: Int = MAX_AUTO_RESTARTS,
    private val rebindDelayMs: Long = REBIND_DELAY_MS,
) {
    private val restartTimesMs = ArrayDeque<Long>()

    var degraded: Boolean = false
        private set

    /** 绑定失联：返回自动重绑 / 转 degraded / 已 degraded 忽略。 */
    fun onBindingLost(nowMs: Long): EngineRestartDecision {
        if (degraded) {
            return EngineRestartDecision(EngineRestartAction.IGNORE_DEGRADED, recentRestartCount(nowMs))
        }
        prune(nowMs)
        if (restartTimesMs.size >= maxRestarts) {
            degraded = true
            return EngineRestartDecision(EngineRestartAction.DEGRADED, restartTimesMs.size)
        }
        restartTimesMs.addLast(nowMs)
        return EngineRestartDecision(EngineRestartAction.REBIND, restartTimesMs.size, rebindDelayMs)
    }

    /** 引擎恢复健康（首轮同步成功）：成功重置计数并退出 degraded。 */
    fun onHealthy(nowMs: Long) {
        prune(nowMs)
        restartTimesMs.clear()
        degraded = false
    }

    /** 用户点按恢复：清零计数、退出 degraded，下一次失联重新从第 1 次计。 */
    fun onUserRecovery(nowMs: Long): EngineRestartDecision {
        prune(nowMs)
        restartTimesMs.clear()
        degraded = false
        return EngineRestartDecision(EngineRestartAction.REBIND, 0, 0L)
    }

    fun recentRestartCount(nowMs: Long): Int {
        prune(nowMs)
        return restartTimesMs.size
    }

    private fun prune(nowMs: Long) {
        val cutoff = nowMs - windowMs
        while (restartTimesMs.isNotEmpty() && restartTimesMs.first() <= cutoff) {
            restartTimesMs.removeFirst()
        }
    }

    companion object {
        const val WINDOW_MS = 10_000L
        const val MAX_AUTO_RESTARTS = 2
        const val REBIND_DELAY_MS = 500L
    }
}
