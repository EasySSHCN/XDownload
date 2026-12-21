package cn.xdownload.mobile.engine

import android.Manifest
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import android.util.Log
import androidx.core.app.NotificationCompat
import androidx.core.content.ContextCompat
import cn.xdownload.mobile.MainActivity
import cn.xdownload.mobile.R

/**
 * A-LC-4 degraded 通知：主进程的 [cn.xdownload.mobile.data.EngineClient] 在连续失联超限后投递
 * 「后台下载已中断，点此恢复」；点按进入 MainActivity（xdAction=recover_engine）重置计数并重绑。
 * 通知权限未授予时只记日志，UI 横幅仍由可观察的 degraded 状态驱动。
 */
object EngineDegradedNotifier {
    private const val TAG = "XdEngineDegraded"
    private const val CHANNEL_ENGINE = "xd_engine"
    const val NOTIFY_ID_DEGRADED = 0x58440004
    private const val REQ_RECOVER = 0x58440104

    fun notifyDegraded(context: Context) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
            ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS) !=
            PackageManager.PERMISSION_GRANTED
        ) {
            Log.i(TAG, "degraded notification skipped (POST_NOTIFICATIONS not granted)")
            return
        }
        try {
            val nm = context.getSystemService(NotificationManager::class.java) ?: return
            nm.createNotificationChannel(
                NotificationChannel(
                    CHANNEL_ENGINE,
                    context.getString(R.string.notif_channel_engine),
                    NotificationManager.IMPORTANCE_LOW,
                ),
            )
            val intent = Intent(context, MainActivity::class.java).apply {
                flags = Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP
                putExtra(EngineService.EXTRA_XD_ACTION, EngineService.ACTION_RECOVER_ENGINE)
            }
            val pi = PendingIntent.getActivity(
                context,
                REQ_RECOVER,
                intent,
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            )
            val text = context.getString(R.string.notif_engine_degraded)
            val notification = NotificationCompat.Builder(context, CHANNEL_ENGINE)
                .setSmallIcon(android.R.drawable.stat_sys_warning)
                .setContentTitle(context.getString(R.string.app_name))
                .setContentText(text)
                .setStyle(NotificationCompat.BigTextStyle().bigText(text))
                .setAutoCancel(true)
                .setPriority(NotificationCompat.PRIORITY_LOW)
                .setContentIntent(pi)
                .addAction(0, context.getString(R.string.tasks_engine_degraded_action), pi)
                .build()
            nm.notify(NOTIFY_ID_DEGRADED, notification)
            Log.i(TAG, "degraded notification posted")
        } catch (t: Throwable) {
            Log.w(TAG, "degraded notification failed: ${t.javaClass.simpleName}: ${t.message}")
        }
    }

    fun cancel(context: Context) {
        try {
            context.getSystemService(NotificationManager::class.java)?.cancel(NOTIFY_ID_DEGRADED)
        } catch (t: Throwable) {
            Log.w(TAG, "degraded notification cancel failed: ${t.javaClass.simpleName}: ${t.message}")
        }
    }
}
