package cn.xdownload.mobile

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.pm.ServiceInfo
import android.Manifest
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.util.Log
import kotlin.concurrent.thread

/**
 * F3 常驻进度通知（MOBUI-20261210 · 方案 §7 F3 / §8 Android「前台服务」）。
 *
 * 职责仅两件：
 *  1. 把宿主进程提到前台服务优先级（下载进行中不被系统当缓存应用回收/冻结）；
 *  2. 常驻通知显示「当前任务 + 活动数 + 总速度」；活动任务归零且核对为完成时补发一条完成通知。
 *
 * 生命周期（全部由 MainActivity 驱动，服务自身不自启）：
 *  · MainActivity.onStart / 引擎就绪后 / onStop 末次探测：tellActive 非空 → startForegroundService；
 *  · MainActivity.onDestroy（= 杀引擎）→ stopService；
 *  · 服务内 2s 轮询 tellActive：连续 IDLE_STOP_ROUNDS 轮无活动任务 → 自行 stopSelf；
 *    连续 FAIL_STOP_ROUNDS 轮 RPC 失败（引擎已退出）→ 自行 stopSelf。
 *
 * targetSdk 34 约束：
 *  · foregroundServiceType="dataSync"（Manifest）+ FOREGROUND_SERVICE_DATA_SYNC 权限；
 *  · Android 12+ 禁止后台启动前台服务 → 拉起点全部位于 Activity started 区间，
 *    startForegroundService 处捕获 ForegroundServiceStartNotAllowedException（见 MainActivity）；
 *  · Android 13+ 未授予 POST_NOTIFICATIONS：startForeground 仍成功，通知不展示（降级不崩溃）。
 *
 * F5 开机自启（BootReceiver → action=BOOT）：
 *  · boot 实例没有引擎 port/token（引擎随 MainActivity 进程走），先发「后台下载服务已启动，点按打开」
 *    通知；探测轮询照常运行，引擎不可达 → BOOT_FAIL_STOP_ROUNDS 后自行 stopSelf（不崩溃、不空转）；
 *  · 用户点通知打开 App 后，MainActivity 用真实 port/token 重新下发同一条 startForegroundService，
 *    onStartCommand 里原地升级为正常进度服务（见 isRunningFor / MainActivity.tryStartForegroundService）。
 */
class DownloadForegroundService : Service() {

    private val main = Handler(Looper.getMainLooper())

    @Volatile private var running = true
    @Volatile private var port = 0
    @Volatile private var token = ""
    @Volatile private var bootMode = false   // F5：开机自启拉起的实例（无引擎参数）
    private var pollStarted = false
    private var hadActive = false       // 本轮服务生命周期内见过活动任务（用于判定「由活动转为无活动」）
    private var stopping = false        // 完成核对已派发，等待收尾（忽略后续轮询）
    private var lastGids: List<String> = emptyList()
    private var idleRounds = 0
    private var failRounds = 0

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        instance = this
        ensureChannel(this)
        // startForegroundService() 之后必须在本回调栈内尽快 startForeground()
        //（否则 5s 后 ForegroundServiceDidNotStartInTimeException / ANR）。
        // boot 文案在紧随其后的 onStartCommand 里换（此时才拿到启动 Intent 的 extra）。
        goForeground(getString(R.string.notif_running))
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        port = intent?.getIntExtra(EXTRA_PORT, port) ?: port
        token = intent?.getStringExtra(EXTRA_TOKEN) ?: token
        if (intent?.getBooleanExtra(EXTRA_BOOT, false) == true) bootMode = true
        if (port > 0 && bootMode) {
            // MainActivity 用真实引擎参数升级 boot 实例 → 退出 boot 语义，换成正常「连接引擎」文案
            bootMode = false
            failRounds = 0   // P1-5：boot 期的失败计数不能带入正式实例，否则下一拍即自停
            idleRounds = 0
            refreshProgress(getString(R.string.notif_running), getString(R.string.app_name))
        } else if (bootMode) {
            // F5 开机自启实例：换成「后台下载服务已启动，点按打开」（同 ID 原地刷新，不闪横幅）
            refreshProgress(getString(R.string.notif_boot_started), getString(R.string.app_name))
        }
        if (!pollStarted) {
            pollStarted = true
            thread(name = "xd-fgs-poll", isDaemon = true) { pollLoop() }
        }
        // 被系统杀死后不自动重拉：重启 Intent 为 null 拿不到 port/token，且引擎随 Activity 走
        return START_NOT_STICKY
    }

    override fun onDestroy() {
        running = false
        if (instance === this) instance = null
        main.removeCallbacksAndMessages(null)
        super.onDestroy()
    }

    // ------------------------------------------------------------------ poll

    private fun pollLoop() {
        while (running) {
            val snap = EngineRpc.active(port, token)
            if (!running) break
            main.post { onPoll(snap) }
            try {
                Thread.sleep(POLL_MS)
            } catch (_: InterruptedException) {
                break
            }
        }
    }

    private fun onPoll(snap: EngineRpc.Snapshot?) {
        if (!running || stopping) return
        if (snap == null) {                                   // 引擎不可达
            if (++failRounds >= failStopRounds()) stopQuietly()
            return
        }
        failRounds = 0
        if (snap.count > 0) {                                 // 有活动任务 → 刷新常驻进度通知
            hadActive = true
            idleRounds = 0
            lastGids = snap.gids
            refreshProgress(progressText(snap), if (snap.count > 1) pluralsActive(snap.count) else snap.firstName)
            return
        }
        if (hadActive) {                                      // 由活动转为无活动：等待任务列表稳定后核对是否完成
            if (++idleRounds < IDLE_STOP_ROUNDS) return
            stopping = true
            val gids = lastGids
            thread(name = "xd-fgs-done", isDaemon = true) {
                val names = EngineRpc.completedNames(port, token, gids)
                main.post {
                    if (!running) return@post
                    if (names.isNotEmpty()) postDone(names)
                    stopQuietly()
                }
            }
            return
        }
        if (++idleRounds >= IDLE_STOP_ROUNDS) stopQuietly()   // 启动即无活动任务（探测窗口内已结束/暂停）→ 静默退出
    }

    /**
     * 引擎不可达的容忍轮数：正常服务 30s（FAIL_STOP_ROUNDS）后收尾；
     * 开机自启实例放宽到 ≈5 分钟（BOOT_FAIL_STOP_ROUNDS），给用户留点通知打开 App 的窗口。
     */
    private fun failStopRounds(): Int = if (bootMode) BOOT_FAIL_STOP_ROUNDS else FAIL_STOP_ROUNDS

    private fun progressText(s: EngineRpc.Snapshot): String {
        val speed = getString(R.string.notif_speed_fmt, EngineRpc.fmtSize(s.speed))
        return if (s.count > 1) getString(R.string.notif_more_speed, s.firstName, s.count - 1, speed) else speed
    }

    private fun pluralsActive(n: Int): String =
        resources.getQuantityString(R.plurals.notif_active_n, n, n)

    // ------------------------------------------------------------------ notifications

    private fun goForeground(text: String, title: String = getString(R.string.app_name)) {
        val n = buildProgress(title, text)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            startForeground(NOTIF_ID, n, ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC)
        } else {
            startForeground(NOTIF_ID, n)
        }
    }

    /** 同一条常驻通知原地刷新（startForeground 重复调用在部分 ROM 上会闪横幅，改用 notify）。 */
    private fun refreshProgress(text: String, title: String) {
        if (!canNotify()) return
        notifySafely(NOTIF_ID, buildProgress(title, text))
    }

    private fun buildProgress(title: String, text: String): Notification {
        val b = Notification.Builder(this, CHANNEL_ID)
            .setSmallIcon(android.R.drawable.stat_sys_download)
            .setContentTitle(title)
            .setContentText(text)
            .setContentIntent(contentIntent())
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .setShowWhen(false)
            .setPriority(Notification.PRIORITY_LOW)
            .setCategory(Notification.CATEGORY_PROGRESS)
            .setVisibility(Notification.VISIBILITY_PUBLIC)
        // 静音：渠道 IMPORTANCE_LOW（无声音/无横幅）+ 不设置 defaults；进度刷新 setOnlyAlertOnce 不再提醒
        return b.build()
    }

    private fun postDone(names: List<String>) {
        if (!canNotify()) return
        val title = getString(R.string.notif_done_title)
        val text = if (names.size == 1) names[0]
        else resources.getQuantityString(R.plurals.notif_done_n, names.size, names.size)
        val b = Notification.Builder(this, CHANNEL_ID)
            .setSmallIcon(android.R.drawable.stat_sys_download_done)
            .setContentTitle(title)
            .setContentText(text)
            .setContentIntent(contentIntent())
            .setAutoCancel(true)
            .setPriority(Notification.PRIORITY_LOW)
            .setCategory(Notification.CATEGORY_STATUS)
        notifySafely(NOTIF_DONE_ID, b.build())
    }

    private fun contentIntent(): PendingIntent = PendingIntent.getActivity(
        this, 0,
        Intent(this, MainActivity::class.java)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP),
        PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
    )

    /** 通知可用性：总开关 + Android 13+ 运行时权限（未授权时静默跳过，不崩溃）。 */
    private fun canNotify(): Boolean {
        val nm = getSystemService(NotificationManager::class.java) ?: return false
        if (!nm.areNotificationsEnabled()) return false
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
            checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
        ) return false
        return true
    }

    private fun notifySafely(id: Int, n: Notification) {
        try {
            getSystemService(NotificationManager::class.java)?.notify(id, n)
        } catch (e: Exception) {
            Log.w(TAG, "notify($id) failed: $e")
        }
    }

    private fun stopQuietly() {
        if (!running) return
        running = false
        stopForeground(Service.STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    companion object {
        private const val TAG = "XdShell"
        private const val EXTRA_PORT = "port"
        private const val EXTRA_TOKEN = "token"
        private const val EXTRA_BOOT = "boot"       // F5：开机自启实例（无引擎参数）
        const val CHANNEL_ID = "download"
        private const val NOTIF_ID = 1001
        private const val NOTIF_DONE_ID = 1002
        private const val POLL_MS = 2_000L
        private const val IDLE_STOP_ROUNDS = 3      // 连续 3 轮（≈6s）无活动任务 → 收尾
        private const val FAIL_STOP_ROUNDS = 15     // 连续 15 轮（≈30s）RPC 失败 → 引擎已退出
        private const val BOOT_FAIL_STOP_ROUNDS = 150   // 开机自启实例：连续 150 轮（≈5min）不可达 → 收尾

        @Volatile private var instance: DownloadForegroundService? = null

        /** 与宿主同进程：直接读实例，避免 bindService 探测。 */
        val isRunning: Boolean get() = instance != null

        /**
         * 当前实例是否已绑定给定引擎端口。
         * boot 实例（port=0）恒为 false → MainActivity 可用真实 port/token 重新下发并原地升级。
         */
        fun isRunningFor(port: Int): Boolean = port > 0 && instance?.port == port

        fun serviceIntent(ctx: Context, port: Int, token: String): Intent =
            Intent(ctx, DownloadForegroundService::class.java)
                .putExtra(EXTRA_PORT, port)
                .putExtra(EXTRA_TOKEN, token)

        /** F5：开机自启启动意图（action=BOOT，无 port/token；引擎启动后由 Activity 升级）。 */
        fun bootIntent(ctx: Context): Intent =
            Intent(ctx, DownloadForegroundService::class.java).putExtra(EXTRA_BOOT, true)

        /** 渠道「download」必须在 startForeground() 之前注册（API 26–28 未注册渠道会抛 IllegalArgumentException）。 */
        fun ensureChannel(ctx: Context) {
            val nm = ctx.getSystemService(NotificationManager::class.java) ?: return
            if (nm.getNotificationChannel(CHANNEL_ID) != null) return
            val ch = NotificationChannel(
                CHANNEL_ID, ctx.getString(R.string.notif_channel_download),
                NotificationManager.IMPORTANCE_LOW,   // 进度通知静默：无声音、无横幅
            ).apply {
                description = ctx.getString(R.string.notif_channel_desc)
                setShowBadge(false)
            }
            nm.createNotificationChannel(ch)
        }
    }
}
