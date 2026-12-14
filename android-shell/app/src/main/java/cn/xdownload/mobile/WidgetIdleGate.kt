package cn.xdownload.mobile

/**
 * 小组件「活动态翻转」闸门（v1.4.17 候选 · AGENTS.md 第 11 条 nit 修复）。
 *
 * 背景：`DownloadForegroundService` 每 [POLL_MS]（2s）拉一次 `tellActive`，引擎 RPC 单次超时
 * （2.5s）或瞬时不可达会让这一拍返回 null。旧实现**单拍 null 即**把 `wasActive` 置 false 并
 * `refreshWidgetOnIdle()`，桌面小组件随即渲染成「暂无活动任务」；下一拍成功又推回进度帧 ——
 * 下载中桌面会闪约 6s 的错误文案。
 *
 * 修法：null 视为**可疑信号**而非「空闲事实」，需连续 [NULL_FLIP_THRESHOLD] 拍
 * （≈7s = 2×2s 轮询 + 2×2.5s 超时，覆盖单次 RPC 超时与一次重试）才认定离开活动态；期间保持上一帧不动。任一成功快照 —— 含
 * `count == 0` 的真实空闲 —— 都把连续失败计数清零，因此：
 *  · 真实空闲（count 由 >0 变 0）仍是**立即**边沿刷新一次，不增加延迟；
 *  · 单次抖动不会翻帧，连续抖动 ≥2 拍才翻一次，且边沿只消费一次（不会每拍重复刷新）。
 *
 * 本对象为**纯函数**（不引 Android 类型），只吃 [Kind] 与上一次的状态、吐新状态 + 是否刷新，
 * 故可用 JVM 单测（`:app:testDebugUnitTest`）直接覆盖三态；服务侧只做状态搬运。
 */
internal object WidgetIdleGate {

    /** 连续 null 拍数达到该阈值才允许 true→false 翻转（2 拍 ≈7s = 2×2s 轮询 + 2×2.5s 超时）。 */
    const val NULL_FLIP_THRESHOLD = 2

    /** 本拍快照的归一化三态：有活动任务 / 成功快照但无活动任务 / 快照不可达（RPC 失败）。 */
    enum class Kind { ACTIVE, IDLE, UNREACHABLE }

    /**
     * 闸门状态（服务侧持有）：
     * @param wasActive 上一拍是否处于活动态（仅 true→false 边沿触发一次小组件补刷）
     * @param consecutiveNullSnaps 连续不可达拍数；任一成功快照清零
     */
    data class State(val wasActive: Boolean = false, val consecutiveNullSnaps: Int = 0)

    /**
     * 一次判定结果。
     * @param refreshWidget 本拍是否应执行 `refreshWidgetOnIdle()`（只在真正的 true→false 边沿为 true）
     */
    data class Decision(val state: State, val refreshWidget: Boolean)

    /**
     * 推进一拍。
     *
     * @param state 上一拍状态
     * @param kind 本拍快照类型
     * @return 新状态 + 本拍是否刷新小组件
     */
    fun next(state: State, kind: Kind): Decision = when (kind) {
        // 成功快照且有活动任务：确认活动态，清零失败计数（不需要刷小组件，进度由节流直推负责）
        Kind.ACTIVE -> Decision(State(wasActive = true, consecutiveNullSnaps = 0), refreshWidget = false)

        // 成功快照且 count==0：真实空闲 → 边沿立即刷新（保持原语义），并清零失败计数
        Kind.IDLE -> Decision(
            State(wasActive = false, consecutiveNullSnaps = 0),
            refreshWidget = state.wasActive,
        )

        // 不可达：先攒拍数，连续 ≥NULL_FLIP_THRESHOLD 才认「离开活动态」并补刷一次
        Kind.UNREACHABLE -> {
            val nulls = state.consecutiveNullSnaps + 1
            val flip = state.wasActive && nulls >= NULL_FLIP_THRESHOLD
            Decision(
                State(wasActive = if (flip) false else state.wasActive, consecutiveNullSnaps = nulls),
                refreshWidget = flip,
            )
        }
    }
}
