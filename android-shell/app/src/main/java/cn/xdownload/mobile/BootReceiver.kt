package cn.xdownload.mobile

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.util.Log

/**
 * F5 开机自启（MOBUI-20261210 · 方案 §7 F5 / §8 Android「前台服务」）。
 *
 * 行为：
 *  1. 系统开机广播（BOOT_COMPLETED）到达后读 SharedPreferences 开关 `boot_autostart`
 *     （默认 false，由 WebUI 经 `XdShell.setBootAutostart(true)` 打开）；
 *  2. 开关为开 → startForegroundService(DownloadForegroundService, action=BOOT)；
 *     服务立刻发「后台下载服务已启动，点按打开」通知，然后按原有 2s 心跳探测引擎：
 *     开机时引擎（随 MainActivity 进程走）尚未启动 → 探测恒失败 → 到点自行退出，
 *     **不崩溃、不空转常驻**（见 DownloadForegroundService.BOOT_FAIL_STOP_ROUNDS）；
 *  3. 开关为关 → 什么都不做（默认态，零打扰）。
 *
 * 为什么不在广播里直接 startActivity：
 *  · Android 10+ 限制后台启动 Activity（BAL）：广播接收器里 startActivity 会被系统丢弃或
 *    给用户闪一个无上下文的界面；正确路径是「通知 → 用户点按 → MainActivity」，
 *    通知的 contentIntent 已由服务构建。
 *
 * LOCKED_BOOT_COMPLETED（directBootAware=true 才能收到）：设备刚上电、用户还没解锁时，
 * 凭据加密存储（SharedPreferences）与 nativeLibraryDir 都不可用，读不到开关也起不了引擎，
 * 故只记日志并等 BOOT_COMPLETED（解锁后必到）再处理。
 */
class BootReceiver : BroadcastReceiver() {

    override fun onReceive(ctx: Context, intent: Intent?) {
        when (intent?.action) {
            Intent.ACTION_LOCKED_BOOT_COMPLETED -> {
                Log.i(TAG, "locked boot: defer autostart to BOOT_COMPLETED (credential storage unavailable)")
                return
            }
            Intent.ACTION_BOOT_COMPLETED -> Unit
            else -> return
        }
        val enabled = runCatching {
            ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
                .getBoolean(KEY_BOOT_AUTOSTART, false)
        }.getOrElse {
            // 少数 ROM 在异常状态下取不到 prefs：按「关」处理，绝不在读失败时擅自拉起服务
            Log.w(TAG, "read boot_autostart failed: $it")
            false
        }
        if (!enabled) {
            Log.i(TAG, "boot autostart off (boot_autostart=false)")
            return
        }
        try {
            // Android 12+ 的后台前台服务限制对 BOOT_COMPLETED 有豁免；个别 ROM/受限系统仍会拒绝，
            // 这里捕获后静默降级（不启动服务，用户手动打开 App 一切照旧）。
            ctx.startForegroundService(DownloadForegroundService.bootIntent(ctx))
            Log.i(TAG, "boot autostart: foreground service requested")
        } catch (e: Exception) {
            Log.w(TAG, "boot autostart: startForegroundService refused: $e")
        }
    }

    companion object {
        private const val TAG = "XdShell"

        /** 壳的唯一 SharedPreferences 文件（nit 去重：直接引用 [MainActivity.PREFS]，不再复制字面量）。 */
        const val PREFS = MainActivity.PREFS

        /** F5 开关键：true = 开机自启下载前台服务（默认 false）。 */
        const val KEY_BOOT_AUTOSTART = "boot_autostart"
    }
}
