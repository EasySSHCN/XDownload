package cn.xdownload.mobile.engine

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Intent
import android.content.pm.PackageManager
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.Handler
import android.os.HandlerThread
import android.os.IBinder
import android.os.Looper
import android.os.RemoteCallbackList
import android.os.SystemClock
import android.util.Log
import androidx.core.app.NotificationCompat
import cn.xdownload.mobile.BuildConfig
import cn.xdownload.mobile.MainActivity
import cn.xdownload.mobile.R
import cn.xdownload.mobile.S01NetProbe
import cn.xdownload.mobile.feature.tasks.formatSpeed
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.util.concurrent.ConcurrentHashMap

/**
 * Bound + foreground service living in the :engine process. Owns the Go engine handle
 * (libxdengine.so via the libxdhost.so JNI shim), starts the engine with private storage
 * locations, fans events out to registered UI-process callbacks over oneway AIDL and posts
 * completion/failure/wake-up notifications.
 *
 * P2 Alpha 第一增量（§5.6）：
 *  - 生命周期由纯状态机 [ServiceLifecyclePolicy] 驱动（主线程串行执行）：
 *    有活动任务或用户操作 → 前台；活动任务归零 → 撤前台；无活动任务 + 无 UI 绑定 + 无操作 60 s → stopSelf(reason=idle)；
 *  - AIDL setUiVisible 由主进程 MainActivity.onStart/onStop 驱动（UI 绑定计数语义）；
 *  - onTimeout：落盘暂停活动任务 → 撤前台 → 低优先级通知（带「继续」动作，PendingIntent 回 MainActivity 携带
 *    ACTION_RESUME_FROM_TIMEOUT）→ 无 UI 绑定时 stopSelf(reason=timeout)；
 *  - 进度通知带「暂停全部」动作（PendingIntent 直达本服务，不拉起 UI）；
 *  - 最近一次“存在未完成任务”状态写入 [EngineStateStore]，供 BootReceiver 仅投递通知、不启动 FGS。
 *
 * Config keys passed to xd_create / engine.start: dataDir = filesDir/engine,
 * workDir = filesDir/downloads, logLevel = info (see internal/engineffi.createConfig).
 */
class EngineService : Service() {
    private var handle: Long = 0L
    private var ticket: Long = 0L
    private var hostOps: AndroidHostOps? = null
    private val callbackRef = 1L
    private val policy = ServiceLifecyclePolicy()

    @Volatile
    private var foregroundStarted = false

    @Volatile
    private var uiAttached = false

    // 由 eventsHandler 维护、主线程只读的快照（volatile）。
    @Volatile
    private var inFlightCount = 0

    @Volatile
    private var waitingCount = 0

    @Volatile
    private var activeSpeedBps = 0L

    @Volatile
    private var idleStopped = false

    private var userOperation = false

    private lateinit var eventsThread: HandlerThread
    private lateinit var eventsHandler: Handler
    private lateinit var mainHandler: Handler
    private lateinit var notificationManager: NotificationManager

    private val callbacks = RemoteCallbackList<IEngineCallback>()
    private val taskNames = ConcurrentHashMap<String, String>()

    /** v=2 信封请求 id 序列（线程安全自增，格式 xd-<seq>）。 */
    private val envelopeSeq = java.util.concurrent.atomic.AtomicLong(0L)

    private fun envelopeId(): String = "xd-" + envelopeSeq.incrementAndGet()

    // Latest task states/speeds (eventsHandler thread only) drive snapshot/nofitication text.
    private data class TaskSnap(val state: String, val speedBps: Long)
    private val taskSnaps = HashMap<String, TaskSnap>()
    private var statsActive = 0
    private var statsWaiting = 0
    private var statsSpeedBps = 0L
    private var lastProgressNotifyMs = 0L
    private var progressFlushScheduled = false
    private var lastUnfinishedFlag: Boolean? = null

    private val idleTickRunnable = Runnable {
        val d = policy.onIdleTick(SystemClock.elapsedRealtime(), activeTaskCount(), uiAttached, userOperation)
        applyDecision(d)
    }

    private val userOpEndRunnable = Runnable {
        userOperation = false
        recomputeLifecycle()
    }

    private val binder = object : IEngineService.Stub() {
        override fun call(method: String?, params: String?): String {
            val m = method ?: ""
            val p = params ?: "{}"
            if (handle == 0L) {
                return "{\"v\":1,\"ok\":false,\"error\":{\"code\":\"E_STATE\",\"retryable\":true,\"detail\":\"no_handle\"}}"
            }
            return try {
                // W-13 v2 信封路由：v2-only 方法 / BT-magnet-ftp task.add / include task.get /
                // retry+retrigger_publish task.action 走 CallEnvelope/v=2（xd_call method=""+
                // 完整信封 params，engineffi isEnvelopeRequest 分流）；其余方法保持 v1 两参不动。
                val resp = if (EngineCallRouter.route(m, p)) {
                    val envelope = try {
                        EngineCallRouter.buildEnvelope(m, p, envelopeId())
                    } catch (t: Throwable) {
                        Log.w(TAG, "v2 envelope build failed for $m: ${t.javaClass.simpleName}")
                        null
                    }
                    if (envelope != null) {
                        EngineHost.nativeCall(handle, "", envelope)
                    } else {
                        // 信封构造失败 fail-closed：回落 v1 两参，由引擎校验拒绝。
                        EngineHost.nativeCall(handle, m, p)
                    }
                } else {
                    EngineHost.nativeCall(handle, m, p)
                }
                if (idleStopped) {
                    // 空闲退出已请求但本服务仍被新绑定/调用使用：撤销退出标记并重算前台状态。
                    mainHandler.post {
                        idleStopped = false
                        recomputeLifecycle()
                    }
                }
                resp
            } catch (t: Throwable) {
                Log.e(TAG, "call $m threw ${t.javaClass.simpleName}: ${t.message}")
                "{\"v\":1,\"ok\":false,\"error\":{\"code\":\"E_INTERNAL\",\"retryable\":true,\"detail\":\"jni_exception\"}}"
            }
        }

        override fun registerCallback(cb: IEngineCallback?) {
            if (cb != null) callbacks.register(cb)
        }

        override fun unregisterCallback(cb: IEngineCallback?) {
            if (cb != null) callbacks.unregister(cb)
        }

        override fun setUiVisible(visible: Boolean) {
            mainHandler.post {
                if (visible) idleStopped = false
                uiAttached = visible
                recomputeLifecycle()
            }
        }
    }

    override fun onCreate() {
        super.onCreate()
        mainHandler = Handler(Looper.getMainLooper())
        eventsThread = HandlerThread("xd-events").also { it.start() }
        eventsHandler = Handler(eventsThread.looper)
        notificationManager = getSystemService(NotificationManager::class.java)
        createChannels()

        EngineHost.registerCallback(callbackRef) { json ->
            // Leave the Go event thread immediately; only enqueue work.
            eventsHandler.post { onEngineEvent(json) }
        }

        val dataDir = File(filesDir, "engine")
        val workDir = File(filesDir, "downloads")
        dataDir.mkdirs()
        workDir.mkdirs()
        val config = JSONObject()
            .put("dataDir", dataDir.absolutePath)
            .put("workDir", workDir.absolutePath)
            .put("logLevel", "info")
            .toString()
        val abi = try {
            EngineHost.nativeAbiVersion()
        } catch (t: Throwable) {
            Log.e(TAG, "nativeAbiVersion failed: ${t.javaClass.simpleName}: ${t.message}")
            -1
        }
        handle = try {
            EngineHost.nativeCreate(config)
        } catch (t: Throwable) {
            Log.e(TAG, "nativeCreate failed: ${t.javaClass.simpleName}: ${t.message}")
            0L
        }
        Log.i(TAG, "engine created handle=$handle abi=$abi dataDir=${dataDir.absolutePath}")
        if (handle == 0L) return

        // Host storage callbacks (xd_host_ops): MediaStore Downloads ("mediastore:downloads"),
        // SAF trees and private-target delete. Registered before subscribe/start so task.add can use them.
        val ops = AndroidHostOps(this, workDir)
        hostOps = ops
        val hostOpsRc = try {
            EngineHost.nativeSetHostOps(handle, ops)
        } catch (t: Throwable) {
            Log.e(TAG, "nativeSetHostOps threw ${t.javaClass.simpleName}: ${t.message}")
            -1
        }
        if (hostOpsRc == 0) {
            Log.i(TAG, "host ops registered rc=0 target=mediastore:downloads workDir=${workDir.absolutePath}")
        } else {
            Log.w(TAG, "host ops registration failed rc=$hostOpsRc (non-private targets stay unavailable)")
        }

        ticket = EngineHost.nativeSubscribe(handle, callbackRef)
        Log.i(TAG, "subscribed ticket=$ticket")
        val startParams = JSONObject()
            .put("dataDir", dataDir.absolutePath)
            .put("workDir", workDir.absolutePath)
            .put("logLevel", "info")
            .toString()
        val startResp = try {
            EngineHost.nativeCall(handle, "engine.start", startParams)
        } catch (t: Throwable) {
            Log.e(TAG, "engine.start threw ${t.javaClass.simpleName}: ${t.message}")
            ""
        }
        Log.i(TAG, "engine.start -> $startResp")

        // Seed lifecycle snapshot from the persisted task store (no reliance on event replay).
        eventsHandler.post { seedTaskSnapsFromList() }
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val action = intent?.action ?: return START_NOT_STICKY
        // Debug-only S-01 app probe: runs in this :engine process and does not touch service state.
        if (BuildConfig.DEBUG && action == ACTION_S01_NET_PROBE) {
            S01NetProbe.runProbe(applicationContext, "engine")
            return START_NOT_STICKY
        }
        // A new start command cancels a previously requested idle exit.
        idleStopped = false
        when (action) {
            ACTION_USER_WORK -> {
                // Started via startForegroundService from a user-initiated task.add/resume.
                if (!foregroundStarted) startForegroundCompat(currentNotificationText())
                beginUserOperation()
                val d = policy.onUserInitiated(
                    SystemClock.elapsedRealtime(), activeTaskCount(), uiAttached, userOperation,
                )
                applyDecision(d)
            }

            ACTION_PAUSE_ALL -> {
                if (!foregroundStarted) startForegroundCompat(currentNotificationText())
                eventsHandler.post { pauseAllTasks() }
                recomputeLifecycle()
            }

            ACTION_RESUME_FROM_TIMEOUT -> {
                if (!foregroundStarted) startForegroundCompat(currentNotificationText())
                beginUserOperation()
                notificationManager.cancel(NOTIFY_ID_TIMEOUT)
                val d = policy.onUserInitiated(
                    SystemClock.elapsedRealtime(), activeTaskCount(), uiAttached, userOperation,
                )
                applyDecision(d)
                eventsHandler.post { resumeTimeoutPausedTasks() }
            }
        }
        return START_NOT_STICKY
    }

    override fun onBind(intent: Intent?): IBinder = binder

    // ---------------------------------------------------------------- lifecycle (main thread)

    private fun activeTaskCount(): Int = inFlightCount + waitingCount

    private fun recomputeLifecycle() {
        if (idleStopped) return
        val d = policy.onState(SystemClock.elapsedRealtime(), activeTaskCount(), uiAttached, userOperation)
        applyDecision(d)
    }

    private fun applyDecision(d: LifecycleDecision) {
        for (action in d.actions) {
            when (action) {
                LifecycleAction.START_FOREGROUND -> if (!foregroundStarted) {
                    startForegroundCompat(currentNotificationText())
                }

                LifecycleAction.STOP_FOREGROUND -> stopForegroundCompat()

                LifecycleAction.STOP_SELF_IDLE -> {
                    stopForegroundCompat()
                    stopSelfIdle()
                }
            }
        }
        scheduleIdleCheck(d.idleDeadlineMs)
    }

    private fun scheduleIdleCheck(deadlineMs: Long?) {
        mainHandler.removeCallbacks(idleTickRunnable)
        if (deadlineMs == null || idleStopped) return
        val delay = (deadlineMs - SystemClock.elapsedRealtime()).coerceAtLeast(0L)
        mainHandler.postDelayed(idleTickRunnable, delay)
    }

    private fun beginUserOperation() {
        userOperation = true
        mainHandler.removeCallbacks(userOpEndRunnable)
        mainHandler.postDelayed(userOpEndRunnable, USER_OP_GRACE_MS)
    }

    private fun stopSelfIdle() {
        if (idleStopped) return
        idleStopped = true
        mainHandler.removeCallbacks(idleTickRunnable)
        mainHandler.removeCallbacks(userOpEndRunnable)
        // 主方案 §5.6：日志出现 stopSelf(reason=idle)；onDestroy → nativeDestroy 内引擎同步落盘（stopLocked）。
        Log.i(TAG, "stopSelf(reason=idle)")
        stopSelf()
    }

    private fun postLifecycleRecompute() {
        mainHandler.post { recomputeLifecycle() }
    }

    // ---------------------------------------------------------------- engine events (eventsHandler)

    private fun onEngineEvent(json: String) {
        val event = try {
            JSONObject(json)
        } catch (t: Throwable) {
            Log.w(TAG, "malformed event: ${t.message}")
            return
        }
        when (event.optString("type")) {
            "task.upsert" -> {
                val task = event.optJSONObject("data")?.optJSONObject("task")
                val id = task?.optString("id", "").orEmpty()
                if (id.isNotEmpty()) {
                    val name = task?.optString("name", "").orEmpty()
                    if (name.isNotEmpty()) taskNames[id] = name
                    val state = task?.optString("state", "").orEmpty()
                    if (state.isNotEmpty()) {
                        taskSnaps[id] = TaskSnap(state, task?.optLong("speedBps", 0L) ?: 0L)
                    }
                    updateActiveSnapshot()
                    scheduleProgressUpdate()
                    postLifecycleRecompute()
                }
            }

            "task.removed" -> {
                val id = event.optJSONObject("data")?.optString("id", "").orEmpty()
                if (id.isNotEmpty()) {
                    taskNames.remove(id)
                    taskSnaps.remove(id)
                    if (taskSnaps.isEmpty()) clearStatsSnapshot()
                    updateActiveSnapshot()
                    scheduleProgressUpdate()
                    postLifecycleRecompute()
                }
            }

            "queue.stats" -> {
                val stats = event.optJSONObject("data")
                if (stats != null) {
                    statsActive = stats.optInt("active", 0).coerceAtLeast(0)
                    statsWaiting = stats.optInt("waiting", 0).coerceAtLeast(0)
                    statsSpeedBps = stats.optLong("speedBps", 0L).coerceAtLeast(0L)
                    updateActiveSnapshot()
                    scheduleProgressUpdate()
                    postLifecycleRecompute()
                }
            }

            "task.notify" -> {
                val data = event.optJSONObject("data")
                val id = data?.optString("id", "").orEmpty()
                val kind = data?.optString("kind", "").orEmpty()
                if (id.isNotEmpty() && (kind == "completed" || kind == "failed")) {
                    postTaskNotification(id, taskNames[id] ?: id, kind == "completed")
                }
            }

            else -> Unit
        }
        fanOut(json)
    }

    private fun updateActiveSnapshot() {
        val snapsInFlight = taskSnaps.values.count {
            it.state == "connecting" || it.state == "downloading" || it.state == "verifying"
        }
        val snapsWaiting = taskSnaps.values.count { it.state == "waiting" }
        val snapSpeed = taskSnaps.values.filter { it.state == "downloading" }.sumOf { it.speedBps }
        if (taskSnaps.isNotEmpty()) {
            inFlightCount = snapsInFlight
            waitingCount = snapsWaiting
            activeSpeedBps = if (snapSpeed > 0L) snapSpeed else statsSpeedBps
        } else {
            inFlightCount = statsActive
            waitingCount = statsWaiting
            activeSpeedBps = statsSpeedBps
        }
        val hasUnfinished = if (taskSnaps.isNotEmpty()) {
            taskSnaps.values.any { it.state != "completed" && it.state != "failed" }
        } else {
            statsActive + statsWaiting > 0
        }
        if (lastUnfinishedFlag != hasUnfinished) {
            lastUnfinishedFlag = hasUnfinished
            try {
                EngineStateStore.setHasUnfinished(this, hasUnfinished)
            } catch (t: Throwable) {
                Log.w(TAG, "persist has_unfinished failed: ${t.javaClass.simpleName}")
            }
        }
    }

    private fun seedTaskSnapsFromList() {
        if (handle == 0L) {
            updateActiveSnapshot()
            postLifecycleRecompute()
            return
        }
        try {
            var cursor: String? = null
            var pages = 0
            do {
                val params = JSONObject().put("limit", 200)
                if (cursor != null) params.put("cursor", cursor)
                val resp = EngineHost.nativeCall(handle, "task.list", params.toString())
                val obj = JSONObject(resp)
                if (!obj.optBoolean("ok")) break
                val result = obj.optJSONObject("result") ?: break
                val items = result.optJSONArray("items") ?: break
                for (i in 0 until items.length()) {
                    val t = items.optJSONObject(i) ?: continue
                    val id = t.optString("id", "").orEmpty()
                    if (id.isEmpty()) continue
                    val name = t.optString("name", "").orEmpty()
                    if (name.isNotEmpty()) taskNames[id] = name
                    val state = t.optString("state", "").orEmpty()
                    if (state.isNotEmpty()) taskSnaps[id] = TaskSnap(state, t.optLong("speedBps", 0L))
                }
                cursor = if (result.has("nextCursor") && !result.isNull("nextCursor")) {
                    result.getString("nextCursor")
                } else {
                    null
                }
                pages++
            } while (cursor != null && pages < MAX_LIST_PAGES)
        } catch (t: Throwable) {
            Log.w(TAG, "seed task.list failed: ${t.javaClass.simpleName}: ${t.message}")
        }
        updateActiveSnapshot()
        scheduleProgressUpdate()
        postLifecycleRecompute()
    }

    /** Collect ids of tasks in the given states via task.list pagination (eventsHandler only). */
    private fun collectIdsByStates(states: Set<String>): List<String> {
        val ids = ArrayList<String>()
        if (handle == 0L) return ids
        try {
            var cursor: String? = null
            var pages = 0
            do {
                val params = JSONObject().put("limit", 200)
                if (cursor != null) params.put("cursor", cursor)
                val resp = EngineHost.nativeCall(handle, "task.list", params.toString())
                val obj = JSONObject(resp)
                if (!obj.optBoolean("ok")) break
                val result = obj.optJSONObject("result") ?: break
                val items = result.optJSONArray("items") ?: break
                for (i in 0 until items.length()) {
                    val t = items.optJSONObject(i) ?: continue
                    if (t.optString("state", "") in states) {
                        val id = t.optString("id", "")
                        if (id.isNotEmpty()) ids.add(id)
                    }
                }
                cursor = if (result.has("nextCursor") && !result.isNull("nextCursor")) {
                    result.getString("nextCursor")
                } else {
                    null
                }
                pages++
            } while (cursor != null && pages < MAX_LIST_PAGES)
        } catch (t: Throwable) {
            Log.w(TAG, "collect task ids failed: ${t.javaClass.simpleName}: ${t.message}")
        }
        return ids
    }

    private fun callTaskAction(ids: List<String>, action: String) {
        if (handle == 0L || ids.isEmpty()) return
        try {
            val arr = JSONArray()
            ids.forEach { arr.put(it) }
            val params = JSONObject().put("ids", arr).put("action", action)
            val resp = EngineHost.nativeCall(handle, "task.action", params.toString())
            Log.i(TAG, "task.action($action) ids=${ids.size} -> $resp")
        } catch (t: Throwable) {
            Log.w(TAG, "task.action($action) threw ${t.javaClass.simpleName}: ${t.message}")
        }
    }

    private fun pauseAllTasks() {
        val ids = collectIdsByStates(ACTIVE_STATES)
        Log.i(TAG, "pauseAll ids=${ids.size}")
        callTaskAction(ids, "pause")
    }

    private fun pauseActiveTasksForTimeout() {
        val ids = collectIdsByStates(ACTIVE_STATES)
        try {
            EngineStateStore.saveTimeoutPausedIds(this, ids)
        } catch (t: Throwable) {
            Log.w(TAG, "persist timeout ids failed: ${t.javaClass.simpleName}")
        }
        Log.i(TAG, "timeout persist+pause ids=${ids.size}")
        callTaskAction(ids, "pause")
    }

    private fun resumeTimeoutPausedTasks() {
        val ids = try {
            EngineStateStore.takeTimeoutPausedIds(this)
        } catch (t: Throwable) {
            Log.w(TAG, "read timeout ids failed: ${t.javaClass.simpleName}")
            emptyList()
        }
        Log.i(TAG, "resumeFromTimeout ids=${ids.size}")
        callTaskAction(ids, "resume")
    }

    private fun fanOut(json: String) {
        val n = callbacks.beginBroadcast()
        try {
            for (i in 0 until n) {
                try {
                    callbacks.getBroadcastItem(i).onEvent(json)
                } catch (t: Throwable) {
                    Log.w(TAG, "callback fanout failed: ${t.javaClass.simpleName}")
                }
            }
        } finally {
            callbacks.finishBroadcast()
        }
    }

    // ---------------------------------------------------------------- notifications

    private fun createChannels() {
        val tasks = NotificationChannel(
            CHANNEL_TASKS,
            getString(R.string.notif_channel_tasks),
            NotificationManager.IMPORTANCE_DEFAULT,
        )
        val engine = NotificationChannel(
            CHANNEL_ENGINE,
            getString(R.string.notif_channel_engine),
            NotificationManager.IMPORTANCE_LOW,
        )
        notificationManager.createNotificationChannel(tasks)
        notificationManager.createNotificationChannel(engine)
    }

    private fun contentIntent(): PendingIntent? {
        val launch = packageManager.getLaunchIntentForPackage(packageName) ?: return null
        return PendingIntent.getActivity(
            this,
            0,
            launch,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
    }

    private fun pauseAllPendingIntent(): PendingIntent {
        val intent = Intent(this, EngineService::class.java).setAction(ACTION_PAUSE_ALL)
        return PendingIntent.getForegroundService(
            this,
            REQ_PAUSE_ALL,
            intent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
    }

    private fun resumeFromTimeoutPendingIntent(): PendingIntent {
        val intent = Intent(this, MainActivity::class.java).apply {
            flags = Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP
            putExtra(EXTRA_XD_ACTION, ACTION_RESUME_FROM_TIMEOUT)
        }
        return PendingIntent.getActivity(
            this,
            REQ_TIMEOUT_RESUME,
            intent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
    }

    private fun buildForegroundNotification(text: String): Notification =
        NotificationCompat.Builder(this, CHANNEL_ENGINE)
            .setSmallIcon(android.R.drawable.stat_sys_download)
            .setContentTitle(getString(R.string.app_name))
            .setContentText(text)
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .setPriority(NotificationCompat.PRIORITY_LOW)
            .setContentIntent(contentIntent())
            .addAction(0, getString(R.string.notif_action_pause_all), pauseAllPendingIntent())
            .build()

    private fun startForegroundCompat(text: String) {
        try {
            val notification = buildForegroundNotification(text)
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                startForeground(
                    FOREGROUND_NOTIFICATION_ID,
                    notification,
                    ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC,
                )
            } else {
                startForeground(FOREGROUND_NOTIFICATION_ID, notification)
            }
            foregroundStarted = true
        } catch (t: Throwable) {
            // Background start restrictions or a missing FGS type: keep running as a bound
            // service; task notifications still work without the foreground notification.
            Log.w(TAG, "startForeground unavailable: ${t.javaClass.simpleName}: ${t.message}")
        }
    }

    private fun stopForegroundCompat() {
        if (!foregroundStarted) return
        try {
            stopForeground(STOP_FOREGROUND_REMOVE)
        } catch (t: Throwable) {
            Log.w(TAG, "stopForeground failed: ${t.javaClass.simpleName}: ${t.message}")
        }
        foregroundStarted = false
    }

    private fun clearStatsSnapshot() {
        statsActive = 0
        statsWaiting = 0
        statsSpeedBps = 0L
    }

    private fun currentNotificationText(): String {
        val inFlight = inFlightCount
        val waiting = waitingCount
        return when {
            inFlight > 0 -> getString(R.string.notif_progress_downloading, inFlight, formatSpeed(activeSpeedBps))
            waiting > 0 -> getString(R.string.notif_progress_waiting, waiting)
            else -> getString(R.string.notif_engine_running)
        }
    }

    /** Trailing throttle: at most one FGS notification update per second, final state kept. */
    private fun scheduleProgressUpdate() {
        if (!foregroundStarted) return
        val now = SystemClock.elapsedRealtime()
        val elapsed = if (lastProgressNotifyMs == 0L) Long.MAX_VALUE else now - lastProgressNotifyMs
        if (elapsed < PROGRESS_NOTIFY_MIN_INTERVAL_MS) {
            if (!progressFlushScheduled) {
                progressFlushScheduled = true
                eventsHandler.postDelayed({
                    progressFlushScheduled = false
                    flushProgressNotification()
                }, PROGRESS_NOTIFY_MIN_INTERVAL_MS - elapsed)
            }
            return
        }
        flushProgressNotification()
    }

    private fun flushProgressNotification() {
        if (!foregroundStarted) return
        try {
            notificationManager.notify(FOREGROUND_NOTIFICATION_ID, buildForegroundNotification(currentNotificationText()))
            lastProgressNotifyMs = SystemClock.elapsedRealtime()
        } catch (t: Throwable) {
            Log.w(TAG, "progress notification update failed: ${t.javaClass.simpleName}: ${t.message}")
        }
    }

    /**
     * API 35+: dataSync foreground services are capped (6 h / 24 h). The system calls this when
     * the limit is reached; pause active tasks, leave the foreground state, post a dismissible
     * notice with a "resume" action and exit when no UI is bound.
     */
    override fun onTimeout(startId: Int, fgsType: Int) {
        Log.w(TAG, "foreground timeout startId=$startId fgsType=$fgsType; pausing and leaving foreground")
        mainHandler.post {
            val d = policy.onTimeout(SystemClock.elapsedRealtime(), uiAttached)
            if (d.actions.contains(LifecycleAction.STOP_FOREGROUND)) stopForegroundCompat()
            mainHandler.removeCallbacks(idleTickRunnable)
            postTimeoutNotification()
            val stopAfterPause = d.actions.contains(LifecycleAction.STOP_SELF_IDLE)
            eventsHandler.post {
                pauseActiveTasksForTimeout()
                mainHandler.post {
                    if (stopAfterPause && !uiAttached) {
                        idleStopped = true
                        Log.i(TAG, "stopSelf(reason=timeout)")
                        stopSelf()
                    } else {
                        recomputeLifecycle()
                    }
                }
            }
        }
    }

    private fun notificationsAllowed(): Boolean =
        Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU ||
            checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED

    private fun postTimeoutNotification() {
        if (!notificationsAllowed()) {
            Log.i(TAG, "timeout notification skipped (POST_NOTIFICATIONS not granted)")
            return
        }
        try {
            val text = getString(R.string.notif_timeout_paused)
            val pi = resumeFromTimeoutPendingIntent()
            val notification: Notification = NotificationCompat.Builder(this, CHANNEL_ENGINE)
                .setSmallIcon(android.R.drawable.stat_sys_warning)
                .setContentTitle(getString(R.string.app_name))
                .setContentText(text)
                .setStyle(NotificationCompat.BigTextStyle().bigText(text))
                .setAutoCancel(true)
                .setPriority(NotificationCompat.PRIORITY_LOW)
                .setContentIntent(pi)
                .addAction(0, getString(R.string.notif_action_resume), pi)
                .build()
            notificationManager.notify(NOTIFY_ID_TIMEOUT, notification)
        } catch (t: Throwable) {
            Log.w(TAG, "timeout notification failed: ${t.javaClass.simpleName}: ${t.message}")
        }
    }

    private fun postTaskNotification(taskId: String, taskName: String, completed: Boolean) {
        if (!notificationsAllowed()) {
            Log.i(TAG, "notify skipped (POST_NOTIFICATIONS not granted) task=$taskId")
            return
        }
        try {
            val textRes = if (completed) R.string.notif_completed else R.string.notif_failed
            val notification: Notification = NotificationCompat.Builder(this, CHANNEL_TASKS)
                .setSmallIcon(
                    if (completed) android.R.drawable.stat_sys_download_done else android.R.drawable.stat_notify_error,
                )
                .setContentTitle(taskName)
                .setContentText(getString(textRes))
                .setAutoCancel(true)
                .setPriority(NotificationCompat.PRIORITY_DEFAULT)
                .setContentIntent(contentIntent())
                .build()
            notificationManager.notify(NOTIFY_ID_TASK_BASE + (taskId.hashCode() and 0x0FFFFFFF), notification)
        } catch (t: Throwable) {
            Log.w(TAG, "notify failed: ${t.javaClass.simpleName}: ${t.message}")
        }
    }

    override fun onDestroy() {
        mainHandler.removeCallbacksAndMessages(null)
        eventsHandler.removeCallbacksAndMessages(null)
        EngineHost.unregisterCallback(callbackRef)
        if (handle != 0L) {
            if (ticket > 0) {
                try {
                    EngineHost.nativeUnsubscribe(handle, ticket)
                } catch (t: Throwable) {
                    Log.w(TAG, "unsubscribe failed: ${t.javaClass.simpleName}")
                }
            }
            try {
                // nativeDestroy → Engine.Destroy → stopLocked(flush) synchronously persists task state.
                EngineHost.nativeDestroy(handle)
            } catch (t: Throwable) {
                Log.w(TAG, "destroy failed: ${t.javaClass.simpleName}")
            }
            handle = 0L
            ticket = 0L
        }
        // nativeDestroy has returned, so the engine has no more host callbacks in flight.
        hostOps?.close()
        hostOps = null
        callbacks.kill()
        if (foregroundStarted) {
            stopForeground(STOP_FOREGROUND_REMOVE)
            foregroundStarted = false
        }
        if (::eventsThread.isInitialized) eventsThread.quitSafely()
        super.onDestroy()
    }

    companion object {
        private const val TAG = "XdEngineService"
        private const val CHANNEL_TASKS = "xd_tasks"
        private const val CHANNEL_ENGINE = "xd_engine"
        private const val FOREGROUND_NOTIFICATION_ID = 0x58440001
        private const val NOTIFY_ID_TASK_BASE = 0x58441000
        private const val NOTIFY_ID_TIMEOUT = 0x58440002
        private const val PROGRESS_NOTIFY_MIN_INTERVAL_MS = 1_000L
        private const val USER_OP_GRACE_MS = 1_500L
        private const val MAX_LIST_PAGES = 50
        private const val REQ_PAUSE_ALL = 0x58440101
        private const val REQ_TIMEOUT_RESUME = 0x58440102

        /** 主进程用户动作（task.add / resume）启动前台服务。 */
        const val ACTION_USER_WORK = "cn.xdownload.mobile.action.USER_WORK"

        /** 通知动作「暂停全部」。 */
        const val ACTION_PAUSE_ALL = "cn.xdownload.mobile.action.PAUSE_ALL"

        /** 超时通知「继续」→ MainActivity extra → 再经前台启动送到服务。 */
        const val ACTION_RESUME_FROM_TIMEOUT = "cn.xdownload.mobile.action.RESUME_FROM_TIMEOUT"

        /** A-LC-4 degraded 通知/横幅「恢复」→ MainActivity extra → 重置计数并重绑 :engine。 */
        const val ACTION_RECOVER_ENGINE = "cn.xdownload.mobile.action.RECOVER_ENGINE"

        /** 仅 debug：S-01 app 内探针在 :engine 进程执行的 action（BuildConfig.DEBUG 守卫）。 */
        const val ACTION_S01_NET_PROBE = "cn.xdownload.mobile.action.S01_NET_PROBE"

        /** MainActivity 携带的 Intent extra 名。 */
        const val EXTRA_XD_ACTION = "xdAction"

        private val ACTIVE_STATES = setOf("waiting", "connecting", "downloading", "verifying")
    }
}
