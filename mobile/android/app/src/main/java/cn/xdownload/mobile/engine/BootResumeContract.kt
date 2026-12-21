package cn.xdownload.mobile.engine

/**
 * 开机续传的纯判定（主方案 §5.6「开机续传 UX」）。
 * BOOT_COMPLETED 只允许「登记待续传 + 投递通知」，禁止在广播里直接启动 dataSync 前台服务。
 */
object BootResumeContract {
    const val ACTION_BOOT_COMPLETED = "android.intent.action.BOOT_COMPLETED"

    /** 是否为开机广播且确实存在未完成下载（由 :engine 进程在最近一次活动任务快照时落盘）。 */
    fun shouldNotify(action: String?, hasUnfinished: Boolean): Boolean =
        action == ACTION_BOOT_COMPLETED && hasUnfinished
}
