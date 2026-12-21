package cn.xdownload.mobile.engine

import android.Manifest
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import android.util.Log
import androidx.core.app.NotificationCompat
import androidx.core.content.ContextCompat
import cn.xdownload.mobile.R

/**
 * 开机续传 UX（主方案 §5.6）：BOOT_COMPLETED 只做两件事 —— 读取「存在未完成任务」标记并投递通知；
 * 不启动 dataSync 前台服务（Android 15 起系统限制后台启动 FGS），由用户点按通知/打开 App 后续跑。
 * 实际续传由 MainActivity.onStart 绑定 :engine、服务拉起引擎并从任务库恢复完成。
 */
class BootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent?) {
        val hasUnfinished = try {
            EngineStateStore.hasUnfinished(context)
        } catch (t: Throwable) {
            false
        }
        if (!BootResumeContract.shouldNotify(intent?.action, hasUnfinished)) {
            Log.i(TAG, "boot action ignored action=${intent?.action} hasUnfinished=$hasUnfinished")
            return
        }
        postBootNotification(context)
    }

    private fun postBootNotification(context: Context) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
            ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
        ) {
            Log.i(TAG, "boot notification skipped (POST_NOTIFICATIONS not granted)")
            return
        }
        try {
            val nm = context.getSystemService(NotificationManager::class.java) ?: return
            nm.createNotificationChannel(
                NotificationChannel(
                    CHANNEL_TASKS,
                    context.getString(R.string.notif_channel_tasks),
                    NotificationManager.IMPORTANCE_DEFAULT,
                ),
            )
            val launch = context.packageManager.getLaunchIntentForPackage(context.packageName) ?: return
            val pi = PendingIntent.getActivity(
                context,
                REQ_BOOT_OPEN,
                launch,
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            )
            val text = context.getString(R.string.notif_boot_resume)
            val notification = NotificationCompat.Builder(context, CHANNEL_TASKS)
                .setSmallIcon(android.R.drawable.stat_sys_download)
                .setContentTitle(context.getString(R.string.app_name))
                .setContentText(text)
                .setAutoCancel(true)
                .setPriority(NotificationCompat.PRIORITY_DEFAULT)
                .setContentIntent(pi)
                .addAction(0, context.getString(R.string.notif_action_open_app), pi)
                .build()
            nm.notify(NOTIFY_ID_BOOT, notification)
            Log.i(TAG, "boot notification posted (no FGS started)")
        } catch (t: Throwable) {
            Log.w(TAG, "boot notification failed: ${t.javaClass.simpleName}: ${t.message}")
        }
    }

    companion object {
        private const val TAG = "XdBootReceiver"
        private const val CHANNEL_TASKS = "xd_tasks"
        private const val NOTIFY_ID_BOOT = 0x58440003
        private const val REQ_BOOT_OPEN = 0x58440103
    }
}
