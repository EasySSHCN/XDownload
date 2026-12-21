package cn.xdownload.mobile.engine

/**
 * 引擎前台服务生命周期的副作用指令（主方案 §5.6 / §7.2）。
 * 策略本身只做纯状态推导，不依赖 Android API，便于 JVM 单测覆盖 A-LC-1..3 / A-FGS-1..3 的判定部分。
 */
enum class LifecycleAction {
    /** 进入前台（startForeground + 常驻进度通知）。 */
    START_FOREGROUND,

    /** 离开前台并移除前台通知（stopForeground(REMOVE)）。 */
    STOP_FOREGROUND,

    /** 空闲宽限到期：引擎刷盘后 stopSelf（日志须记录 stopSelf(reason=idle)）。 */
    STOP_SELF_IDLE,
}

/** 策略输出：要执行的副作用 + 当前是否需要调度空闲检查。 */
data class LifecycleDecision(
    val actions: List<LifecycleAction> = emptyList(),
    val foreground: Boolean = false,
    /** 非空表示宿主应在该绝对时刻（elapsedRealtime）执行一次 onIdleTick；null 表示取消空闲检查。 */
    val idleDeadlineMs: Long? = null,
)

/**
 * 纯状态机：活动任务 = waiting / connecting / downloading / verifying（paused 不算活动）。
 *
 * 规则（§5.6）：
 *  - 仅当有活动任务（或用户即时操作）且未被 onTimeout 阻断时进入前台；
 *  - 活动任务归零 / 被暂停 / 完成 → 立即停止前台并撤销前台通知；
 *  - 无活动任务、无 UI 绑定、无用户即时操作持续 idleGraceMs（默认 60 s）→ STOP_SELF_IDLE；
 *    期间任何活动任务/绑定/操作立即取消计时；
 *  - onTimeout：立即停止前台并阻断自动重新前台（timeoutBlocked），无 UI 绑定时直接退出；
 *  - 用户点按「继续」/ 主动发起新下载（onUserInitiated）：解除阻断，按当前活动任务重新判定。
 */
class ServiceLifecyclePolicy(private val idleGraceMs: Long = IDLE_GRACE_MS) {

    var foreground: Boolean = false
        private set

    var timeoutBlocked: Boolean = false
        private set

    var idleDeadlineMs: Long? = null
        private set

    fun snapshot(): LifecycleDecision = LifecycleDecision(
        actions = emptyList(),
        foreground = foreground,
        idleDeadlineMs = idleDeadlineMs,
    )

    /** 任务状态 / UI 绑定 / 用户操作变化后的重算。 */
    fun onState(
        nowMs: Long,
        activeTasks: Int,
        uiAttached: Boolean,
        userOperation: Boolean,
    ): LifecycleDecision {
        val hasActive = activeTasks > 0
        val wantForeground = (hasActive || userOperation) && !timeoutBlocked
        val actions = ArrayList<LifecycleAction>()
        if (wantForeground && !foreground) {
            foreground = true
            actions.add(LifecycleAction.START_FOREGROUND)
        } else if (!wantForeground && foreground) {
            foreground = false
            actions.add(LifecycleAction.STOP_FOREGROUND)
        }

        val idle = !hasActive && !uiAttached && !userOperation && !timeoutBlocked
        val timeoutIdle = timeoutBlocked && !hasActive && !uiAttached && !userOperation
        if (wantForeground) {
            idleDeadlineMs = null
        } else if (timeoutIdle) {
            // 已因 onTimeout 阻断：任务暂停完成且 UI 也离开后立即退出（不再等待 60 s 宽限）。
            idleDeadlineMs = null
            if (!foreground) actions.add(LifecycleAction.STOP_SELF_IDLE)
        } else if (idle) {
            if (idleDeadlineMs == null) idleDeadlineMs = nowMs + idleGraceMs
        } else {
            idleDeadlineMs = null
        }
        return LifecycleDecision(actions, foreground, idleDeadlineMs)
    }

    /** 空闲检查到点（或宿主因新事件提前触发）：只有条件仍成立且已到点才退出。 */
    fun onIdleTick(
        nowMs: Long,
        activeTasks: Int,
        uiAttached: Boolean,
        userOperation: Boolean,
    ): LifecycleDecision {
        if (timeoutBlocked || activeTasks > 0 || uiAttached || userOperation) {
            idleDeadlineMs = null
            return LifecycleDecision(emptyList(), foreground, null)
        }
        val deadline = idleDeadlineMs
        if (deadline == null) return LifecycleDecision(emptyList(), foreground, null)
        if (nowMs < deadline) return LifecycleDecision(emptyList(), foreground, deadline)
        val actions = ArrayList<LifecycleAction>()
        if (foreground) {
            foreground = false
            actions.add(LifecycleAction.STOP_FOREGROUND)
        }
        actions.add(LifecycleAction.STOP_SELF_IDLE)
        idleDeadlineMs = null
        return LifecycleDecision(actions, foreground, null)
    }

    /**
     * 系统 dataSync FGS 限额触发 Service.onTimeout：
     * 立即停止前台、阻断自动重新前台；无 UI 绑定时由宿主直接退出（不再等待 60 s 宽限）。
     */
    fun onTimeout(nowMs: Long, uiAttached: Boolean): LifecycleDecision {
        timeoutBlocked = true
        idleDeadlineMs = null
        val actions = ArrayList<LifecycleAction>()
        if (foreground) {
            foreground = false
            actions.add(LifecycleAction.STOP_FOREGROUND)
        }
        if (!uiAttached) actions.add(LifecycleAction.STOP_SELF_IDLE)
        return LifecycleDecision(actions, foreground, null)
    }

    /** 用户点按超时通知的「继续」或主动发起新的前台工作：解除 timeout 阻断后重算。 */
    fun onUserInitiated(
        nowMs: Long,
        activeTasks: Int,
        uiAttached: Boolean,
        userOperation: Boolean,
    ): LifecycleDecision {
        timeoutBlocked = false
        return onState(nowMs, activeTasks, uiAttached, userOperation)
    }

    companion object {
        const val IDLE_GRACE_MS = 60_000L
    }
}
