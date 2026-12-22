package cn.xdownload.mobile.data

import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.ServiceConnection
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.os.SystemClock
import android.util.Log
import androidx.core.content.ContextCompat
import cn.xdownload.mobile.contract.ErrorCode
import cn.xdownload.mobile.contract.ErrorObject
import cn.xdownload.mobile.engine.EngineDegradedNotifier
import cn.xdownload.mobile.engine.EngineRestartAction
import cn.xdownload.mobile.engine.EngineRestartDecision
import cn.xdownload.mobile.engine.EngineRestartPolicy
import cn.xdownload.mobile.engine.EngineService
import cn.xdownload.mobile.engine.IEngineCallback
import cn.xdownload.mobile.engine.IEngineService
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import org.json.JSONObject

/**
 * Binds to [EngineService] in the `:engine` process, registers the oneway event callback and
 * exposes synchronous `call(method, params)` as a suspend function that parses the contract
 * response envelope ([EngineJson.parseResponse]).
 *
 * P2 Alpha 第一增量：绑定随 UI 可见性（[setUiVisible]）建立/释放 —— MainActivity.onStart 绑定、
 * onStop 解绑；无 UI 绑定时 :engine 服务按自身生命周期（活动任务前台 / 空闲 60 s 退出）收口。
 * 任何 [call] 仍会按需 ensureBound（P1 harness 与后台动作不受影响）。
 *
 * P2 收口第一增量（A-LC-4）：绑定失联由 [EngineRestartPolicy] 限次 —— 10 s 内最多 2 次自动重绑，
 * 第 3 次进入 degraded（不再自动重绑，通知 + 可观察状态给 UI 横幅），用户恢复 [recoverFromDegraded]
 * 或引擎恢复健康 [markHealthy] 时清零计数。重绑成功后 EngineService.onCreate → engine.start →
 * 任务快照 → ServiceLifecyclePolicy 在活动任务存在时重新进入前台，恢复下载。
 *
 * onServiceConnected / onServiceDisconnected run on the main looper. Event callbacks arrive
 * on a Binder thread; [eventListener] must not block.
 */
class EngineClient(
    context: Context,
    private val listener: Listener,
) {
    interface Listener {
        fun onEngineConnected()

        /** 自动重绑已排期（attempt 为 1..max）。 */
        fun onEngineRestartScheduled(attempt: Int, delayMs: Long) {}

        /** 窗口内失联超限：进入 degraded，需要用户点按恢复。 */
        fun onEngineDegraded() {}

        /** 引擎恢复健康或用户恢复：degraded 清除。 */
        fun onEngineHealthy() {}
    }

    private val appContext: Context = context.applicationContext
    private val mainHandler = Handler(Looper.getMainLooper())
    private val lock = Any()
    private var service: IEngineService? = null
    private var bindRequested = false
    private var uiVisible = false
    private var degradedFlag = false
    private val restartPolicy = EngineRestartPolicy()
    private val waiters = mutableListOf<CompletableDeferred<IEngineService>>()

    @Volatile
    var eventListener: ((String) -> Unit)? = null

    private val rebindRunnable = Runnable {
        val shouldRebind = synchronized(lock) {
            if (degradedFlag) {
                false
            } else {
                bindRequested = false
                uiVisible || waiters.isNotEmpty()
            }
        }
        if (shouldRebind) ensureBoundInternal()
    }

    private val callback = object : IEngineCallback.Stub() {
        override fun onEvent(eventJson: String?) {
            val json = eventJson ?: return
            try {
                eventListener?.invoke(json)
            } catch (t: Throwable) {
                Log.w(TAG, "event listener threw ${t.javaClass.simpleName}: ${t.message}")
            }
        }
    }

    private val connection = object : ServiceConnection {
        override fun onServiceConnected(name: ComponentName?, binder: IBinder?) {
            val svc = IEngineService.Stub.asInterface(binder) ?: return
            mainHandler.removeCallbacks(rebindRunnable)
            synchronized(lock) {
                service = svc
                bindRequested = true
                val pending = waiters.toList()
                waiters.clear()
                pending.forEach { it.complete(svc) }
            }
            try {
                svc.registerCallback(callback)
                // Push the current UI visibility so a re-created service starts in the right state.
                svc.setUiVisible(uiVisible)
            } catch (t: Throwable) {
                Log.w(TAG, "registerCallback failed: ${t.javaClass.simpleName}: ${t.message}")
            }
            Log.i(
                TAG,
                "engine service connected uiVisible=$uiVisible degraded=${isDegraded()} " +
                    "recentRestarts=${recentRestartCount()}",
            )
            listenerSafe { it.onEngineConnected() }
        }

        override fun onServiceDisconnected(name: ComponentName?) {
            Log.w(TAG, "engine service disconnected; applying restart policy")
            handleBindingLost("disconnected")
        }

        override fun onBindingDied(name: ComponentName?) {
            Log.w(TAG, "engine binding died; applying restart policy")
            try {
                appContext.unbindService(this)
            } catch (_: Throwable) {
            }
            handleBindingLost("binding_died")
        }

        override fun onNullBinding(name: ComponentName?) {
            Log.w(TAG, "engine service returned null binding; applying restart policy")
            handleBindingLost("null_binding")
        }
    }

    fun isConnected(): Boolean = synchronized(lock) { service != null }

    /** A-LC-4：当前是否处于 degraded（UI 横幅与通知共用）。 */
    fun isDegraded(): Boolean = synchronized(lock) { degradedFlag }

    /** 当前 10 s 窗口内已消耗的自动重启次数（诊断/测试）。 */
    fun recentRestartCount(): Int = synchronized(lock) {
        restartPolicy.recentRestartCount(SystemClock.elapsedRealtime())
    }

    /** UI 绑定信号（MainActivity.onStart/onStop）；不可见且无在途等待时释放绑定。 */
    fun setUiVisible(visible: Boolean) {
        mainHandler.post {
            uiVisible = visible
            val svc = synchronized(lock) { service }
            if (visible) {
                ensureBoundInternal()
                svc?.let { runCatching { it.setUiVisible(true) } }
            } else {
                svc?.let { runCatching { it.setUiVisible(false) } }
                maybeUnbindWhenHidden()
            }
        }
    }

    fun ensureBound() {
        mainHandler.post { ensureBoundInternal() }
    }

    /**
     * 引擎恢复健康（EngineTaskRepository 首轮 task.list 同步成功）：清零重启计数并清除 degraded。
     * 仅在真正恢复后调用，绑定成功本身不重置计数（避免崩溃循环被误判为恢复）。
     */
    fun markHealthy() {
        val wasDegraded = synchronized(lock) {
            val was = degradedFlag
            restartPolicy.onHealthy(SystemClock.elapsedRealtime())
            degradedFlag = false
            was
        }
        EngineDegradedNotifier.cancel(appContext)
        Log.i(TAG, "engine healthy wasDegraded=$wasDegraded")
        listenerSafe { it.onEngineHealthy() }
    }

    /**
     * A-LC-4 用户恢复（UI 横幅「恢复」/ degraded 通知）：清零计数、解除 degraded、重新绑定。
     * 绑定后 EngineService 重建 → engine.start 续传，活动任务使 ServiceLifecyclePolicy 重新进入前台。
     */
    fun recoverFromDegraded() {
        mainHandler.post {
            mainHandler.removeCallbacks(rebindRunnable)
            val hadService = synchronized(lock) {
                restartPolicy.onUserRecovery(SystemClock.elapsedRealtime())
                degradedFlag = false
                if (service == null) bindRequested = false
                service != null
            }
            EngineDegradedNotifier.cancel(appContext)
            Log.i(TAG, "user recovery requested hadService=$hadService; restart policy reset")
            listenerSafe { it.onEngineHealthy() }
            if (!hadService) ensureBoundInternal()
        }
    }

    private fun ensureBoundInternal() {
        val shouldBind = synchronized(lock) {
            if (degradedFlag || service != null || bindRequested) {
                false
            } else {
                bindRequested = true
                true
            }
        }
        if (!shouldBind) return
        val bound = try {
            appContext.bindService(
                Intent(appContext, EngineService::class.java),
                connection,
                Context.BIND_AUTO_CREATE,
            )
        } catch (t: Throwable) {
            Log.w(TAG, "bindService threw: ${t.javaClass.simpleName}: ${t.message}")
            false
        }
        if (!bound) {
            synchronized(lock) { bindRequested = false }
            Log.w(TAG, "bindService returned false")
            handleBindingLost("bind_false", force = true)
        }
    }

    private fun maybeUnbindWhenHidden() {
        val shouldUnbind = synchronized(lock) {
            if (uiVisible || waiters.isNotEmpty() || service == null) {
                false
            } else {
                service = null
                bindRequested = false
                true
            }
        }
        if (!shouldUnbind) return
        try {
            appContext.unbindService(connection)
            Log.i(TAG, "engine service unbound (ui hidden)")
        } catch (t: Throwable) {
            Log.w(TAG, "unbindService threw: ${t.javaClass.simpleName}: ${t.message}")
        }
    }

    /** 失联入口（主线程）：按 EngineRestartPolicy 决策重绑、转 degraded 或忽略重复回调。 */
    private fun handleBindingLost(reason: String, force: Boolean = false) {
        if (Looper.myLooper() != Looper.getMainLooper()) {
            mainHandler.post { handleBindingLost(reason, force) }
            return
        }
        mainHandler.removeCallbacks(rebindRunnable)
        val decision: EngineRestartDecision
        val becameDegraded: Boolean
        synchronized(lock) {
            val hadBinding = force || service != null || bindRequested
            if (!hadBinding) {
                Log.i(TAG, "binding loss ignored (no active binding) reason=$reason")
                return
            }
            service = null
            bindRequested = false
            val wasDegraded = degradedFlag
            decision = restartPolicy.onBindingLost(SystemClock.elapsedRealtime())
            degradedFlag = restartPolicy.degraded
            becameDegraded = degradedFlag && !wasDegraded
            if (degradedFlag) failWaitersLocked()
        }
        Log.w(
            TAG,
            "engine binding lost reason=$reason action=${decision.action} " +
                "attempt=${decision.attempt} degraded=$degradedFlag",
        )
        when (decision.action) {
            EngineRestartAction.REBIND -> {
                listenerSafe { it.onEngineRestartScheduled(decision.attempt, decision.delayMs) }
                mainHandler.postDelayed(rebindRunnable, decision.delayMs)
            }

            EngineRestartAction.DEGRADED -> if (becameDegraded) {
                EngineDegradedNotifier.notifyDegraded(appContext)
                listenerSafe { it.onEngineDegraded() }
            }

            EngineRestartAction.IGNORE_DEGRADED -> Unit
        }
    }

    private fun failWaitersLocked() {
        val pending = waiters.toList()
        waiters.clear()
        pending.forEach {
            it.completeExceptionally(
                EngineException(ErrorObject(ErrorCode.E_STATE, false, "engine degraded")),
            )
        }
    }

    private fun listenerSafe(block: (Listener) -> Unit) {
        try {
            block(listener)
        } catch (t: Throwable) {
            Log.w(TAG, "connect listener threw: ${t.javaClass.simpleName}")
        }
    }

    private suspend fun awaitService(timeoutMs: Long): IEngineService {
        synchronized(lock) {
            if (degradedFlag) {
                throw EngineException(ErrorObject(ErrorCode.E_STATE, false, "engine degraded"))
            }
            service?.let { return it }
        }
        ensureBound()
        val deferred: CompletableDeferred<IEngineService>
        synchronized(lock) {
            if (degradedFlag) {
                throw EngineException(ErrorObject(ErrorCode.E_STATE, false, "engine degraded"))
            }
            service?.let { return it }
            deferred = CompletableDeferred()
            waiters.add(deferred)
        }
        val svc = withTimeoutOrNull(timeoutMs) { deferred.await() }
        if (svc != null) return svc
        synchronized(lock) { waiters.remove(deferred) }
        throw EngineException(ErrorObject(ErrorCode.E_STATE, true, "engine service not connected"))
    }

    /** Executes a contract method. Throws [EngineException] for business errors or a missing service. */
    suspend fun call(method: String, params: JSONObject): JSONObject = withContext(Dispatchers.IO) {
        EngineJson.parseResponse(callRaw(method, params))
    }

    /** Raw contract envelope string for debug probes; binder failures still map to [EngineException]. */
    suspend fun callRaw(method: String, params: JSONObject): String = withContext(Dispatchers.IO) {
        maybeStartEngineForWork(method, params)
        val svc = awaitService(CALL_TIMEOUT_MS)
        try {
            svc.call(method, params.toString())
        } catch (t: Throwable) {
            Log.w(TAG, "binder call $method failed: ${t.javaClass.simpleName}: ${t.message}")
            throw EngineException(
                ErrorObject(ErrorCode.E_STATE, true, "engine call failed: ${t.javaClass.simpleName}"),
            )
        }
    }

    /**
     * 用户触发的工作（task.add / task.action resume）通知服务进入前台（设计 §7.4）。
     * 仅在应用处于前台可启动 FGS 的时机由 UI/用户动作触发；失败只记日志，调用本身继续。
     */
    private fun maybeStartEngineForWork(method: String, params: JSONObject) {
        val needsWork = method == "task.add" ||
            (method == "task.action" && params.optString("action", "") in setOf("resume", "retry"))
        if (!needsWork) return
        try {
            ContextCompat.startForegroundService(
                appContext,
                Intent(appContext, EngineService::class.java).setAction(EngineService.ACTION_USER_WORK),
            )
        } catch (t: Throwable) {
            Log.w(TAG, "startForegroundService(USER_WORK) failed: ${t.javaClass.simpleName}: ${t.message}")
        }
    }

    companion object {
        private const val TAG = "XdEngineClient"
        private const val CALL_TIMEOUT_MS = 8_000L
    }
}
