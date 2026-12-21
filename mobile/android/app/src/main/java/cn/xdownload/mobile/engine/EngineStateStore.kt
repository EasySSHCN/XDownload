package cn.xdownload.mobile.engine

import android.content.Context

/**
 * :engine 进程与服务外组件（BootReceiver）之间共享的轻量状态（SharedPreferences，仅布尔与任务 id 列表）。
 *  - has_unfinished：最近一次快照是否仍有未完成（非 completed/failed）任务，供 BOOT_COMPLETED 只读判断；
 *  - timeout_paused_ids：onTimeout 时被系统暂停的活动任务 id（换行分隔），供用户点按「继续」后恢复。
 */
object EngineStateStore {
    const val PREFS_NAME = "xd_engine_state"
    const val KEY_HAS_UNFINISHED = "has_unfinished"
    const val KEY_TIMEOUT_PAUSED_IDS = "timeout_paused_ids"

    fun hasUnfinished(context: Context): Boolean =
        context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE).getBoolean(KEY_HAS_UNFINISHED, false)

    fun setHasUnfinished(context: Context, value: Boolean) {
        context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE).edit().putBoolean(KEY_HAS_UNFINISHED, value).apply()
    }

    fun saveTimeoutPausedIds(context: Context, ids: List<String>) {
        val joined = ids.joinToString("\n")
        context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE).edit().putString(KEY_TIMEOUT_PAUSED_IDS, joined).apply()
    }

    fun takeTimeoutPausedIds(context: Context): List<String> {
        val prefs = context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
        val raw = prefs.getString(KEY_TIMEOUT_PAUSED_IDS, "").orEmpty()
        prefs.edit().remove(KEY_TIMEOUT_PAUSED_IDS).apply()
        return raw.split('\n').map { it.trim() }.filter { it.isNotEmpty() }
    }
}
