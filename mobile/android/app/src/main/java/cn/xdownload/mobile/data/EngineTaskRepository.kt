package cn.xdownload.mobile.data

import android.app.Application
import android.content.Context
import android.util.Log
import cn.xdownload.mobile.contract.ErrorCode
import cn.xdownload.mobile.contract.ErrorObject
import cn.xdownload.mobile.contract.ProbeResult
import cn.xdownload.mobile.contract.TaskAction
import cn.xdownload.mobile.contract.TaskActionResult
import cn.xdownload.mobile.contract.TaskAddOptions
import cn.xdownload.mobile.contract.TaskAddResult
import cn.xdownload.mobile.contract.TaskDetail
import cn.xdownload.mobile.contract.TaskKind
import cn.xdownload.mobile.contract.TaskSummary
import cn.xdownload.mobile.contract.UrlProbeParams
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import org.json.JSONArray
import org.json.JSONObject

/**
 * Real engine repository (W-10 increment 1, extended in P2 Alpha inc1).
 *
 *  - Binds [EngineClient] to EngineService in the :engine process on demand / while UI is visible.
 *  - Seeds the local snapshot with `task.list` (all pages) after every (re)connect.
 *  - Applies `task.upsert` / `task.removed` events from the engine event stream.
 *  - Calls `task.add` / `task.action` through the contract envelope; failures surface as
 *    [EngineException] carrying the contract `ErrorObject` (no UI-specific remapping).
 *  - Exposes initial-sync readiness and failure for loading / error UI states.
 *
 * Events that arrive while the initial `task.list` is in flight are buffered and replayed on
 * top of the snapshot, so the resulting state converges on the latest engine state.
 */
class EngineTaskRepository(context: Context) : TaskRepository {
    private val appContext: Context = context.applicationContext
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val lock = Any()
    private val _tasks = MutableStateFlow<List<TaskSummary>>(emptyList())
    // 引擎就绪信号：EngineClient 连接且首轮 task.list 同步落定后才为 true（P1 自动链路 harness 等待用）。
    private val _ready = MutableStateFlow(false)
    val ready: StateFlow<Boolean> = _ready.asStateFlow()
    private val _syncFailed = MutableStateFlow(false)
    // A-LC-4：:engine 连续失联超限 → degraded（UI 横幅）；用户恢复/同步成功后清除。
    private val _degraded = MutableStateFlow(false)
    private val byId = LinkedHashMap<String, TaskSummary>()
    private val pendingEvents = ArrayList<String>()
    private var synced = false

    // Application.onCreate also runs in the :engine process; only the main process binds.
    private val isMainProcess: Boolean =
        Application.getProcessName() == appContext.packageName

    private val client: EngineClient by lazy {
        EngineClient(
            appContext,
            object : EngineClient.Listener {
                override fun onEngineConnected() {
                    startInitialSync()
                }

                override fun onEngineRestartScheduled(attempt: Int, delayMs: Long) {
                    Log.i(TAG, "engine restart scheduled attempt=$attempt delayMs=$delayMs")
                }

                override fun onEngineDegraded() {
                    Log.w(TAG, "engine degraded (restart limit exceeded); awaiting user recovery")
                    _degraded.value = true
                }

                override fun onEngineHealthy() {
                    _degraded.value = false
                }
            },
        ).also { c ->
            c.eventListener = { json -> onEvent(json) }
        }
    }

    init {
        // P2：绑定改为由 UI 可见性（setUiVisible）或按需 call 触发；Application 启动不再隐式常驻绑定。
        if (!isMainProcess) {
            _ready.value = true
        }
    }

    override fun observeTasks(): Flow<List<TaskSummary>> = _tasks.asStateFlow()

    override fun observeEngineReady(): Flow<Boolean> = _ready.asStateFlow()

    override fun observeEngineError(): Flow<Boolean> = _syncFailed.asStateFlow()

    override fun observeEngineDegraded(): Flow<Boolean> = _degraded.asStateFlow()

    override fun retryConnect() {
        if (!isMainProcess) return
        _syncFailed.value = false
        if (client.isDegraded()) {
            // 错误态「重试」等价于用户显式恢复：先清零重启计数再重绑。
            client.recoverFromDegraded()
            return
        }
        client.ensureBound()
        if (client.isConnected()) {
            startInitialSync()
        } else {
            client.setUiVisible(true)
        }
    }

    override fun recoverEngine() {
        if (!isMainProcess) return
        _syncFailed.value = false
        _degraded.value = false
        client.recoverFromDegraded()
        if (client.isConnected()) startInitialSync()
    }

    override fun setUiVisible(visible: Boolean) {
        if (!isMainProcess) return
        if (visible) {
            client.setUiVisible(true)
        } else {
            // 离开 UI：快照保留但标记为未就绪，下次回到 UI 重新同步后再生效（避免展示陈旧数据）。
            synchronized(lock) { synced = false }
            _syncFailed.value = false
            _ready.value = false
            client.setUiVisible(false)
        }
    }

    override suspend fun addTasks(
        urls: List<String>,
        options: TaskAddOptions?,
        urlKind: TaskKind?,
    ): TaskAddResult {
        val clean = urls.map { it.trim() }.filter { it.isNotEmpty() }
        if (clean.isEmpty()) {
            throw EngineException(ErrorObject(ErrorCode.E_INVALID, false, "urls is empty"))
        }
        val params = EngineJson.buildTaskAddParams(clean, options, urlKind)
        val result = client.call("task.add", params)
        return try {
            EngineJson.parseTaskAddResult(result)
        } catch (t: Throwable) {
            throw badResponse("task.add", t)
        }
    }

    override suspend fun performAction(
        ids: List<String>,
        action: TaskAction,
        deleteFiles: Boolean?,
    ): TaskActionResult {
        val params = EngineJson.buildTaskActionParams(ids, action.wire, deleteFiles)
        val result = client.call("task.action", params)
        return try {
            EngineJson.parseTaskActionResult(result)
        } catch (t: Throwable) {
            throw badResponse("task.action", t)
        }
    }

    override suspend fun probeUrl(url: String): ProbeResult {
        val params = EngineJson.buildUrlProbeParams(UrlProbeParams(url = url.trim()))
        val result = client.call("url.probe", params)
        return try {
            EngineJson.parseProbeResult(result)
        } catch (t: Throwable) {
            throw badResponse("url.probe", t)
        }
    }

    override suspend fun fetchTaskDetail(id: String, include: List<String>?): TaskDetail {
        val params = EngineJson.buildTaskGetDetailParams(id, include)
        val result = client.call("task.get", params)
        return try {
            EngineJson.parseTaskDetail(result)
        } catch (t: Throwable) {
            throw badResponse("task.get", t)
        }
    }

    private fun startInitialSync() {
        synchronized(lock) {
            synced = false
            _ready.value = false
            _syncFailed.value = false
            pendingEvents.clear()
        }
        scope.launch {
            try {
                val all = fetchAllTasks()
                synchronized(lock) {
                    byId.clear()
                    all.forEach { byId[it.id] = it }
                    val buffered = pendingEvents.toList()
                    pendingEvents.clear()
                    buffered.forEach { applyEventLocked(it) }
                    synced = true
                    publishLocked()
                    _ready.value = true
                    _syncFailed.value = false
                }
                // 首轮 task.list 成功 = 引擎真正恢复：清零 A-LC-4 重启计数并清除 degraded。
                client.markHealthy()
                Log.i(TAG, "initial sync ok tasks=${all.size}")
            } catch (t: Throwable) {
                synchronized(lock) { _syncFailed.value = true }
                Log.w(TAG, "initial task.list sync failed: ${t.javaClass.simpleName}: ${t.message}")
            }
        }
    }

    private suspend fun fetchAllTasks(): List<TaskSummary> {
        val all = ArrayList<TaskSummary>()
        var cursor: String? = null
        var pages = 0
        do {
            val params = JSONObject().put("limit", PAGE_LIMIT)
            if (cursor != null) params.put("cursor", cursor)
            val result = client.call("task.list", params)
            val items = result.optJSONArray("items") ?: JSONArray()
            for (i in 0 until items.length()) {
                all.add(EngineJson.parseTaskSummary(items.getJSONObject(i)))
            }
            cursor = if (result.has("nextCursor") && !result.isNull("nextCursor")) {
                result.getString("nextCursor")
            } else {
                null
            }
            pages++
        } while (cursor != null && pages < MAX_PAGES)
        return all
    }

    private fun onEvent(json: String) {
        synchronized(lock) {
            if (!synced) {
                if (pendingEvents.size < MAX_PENDING_EVENTS) pendingEvents.add(json)
                return
            }
            applyEventLocked(json)
            publishLocked()
        }
    }

    private fun applyEventLocked(json: String) {
        val event = try {
            JSONObject(json)
        } catch (t: Throwable) {
            Log.w(TAG, "drop malformed event: ${t.message}")
            return
        }
        when (event.optString("type")) {
            "task.upsert" -> {
                val data = event.optJSONObject("data") ?: return
                val taskObj = data.optJSONObject("task") ?: return
                val task = try {
                    EngineJson.parseTaskSummary(taskObj)
                } catch (t: Throwable) {
                    Log.w(TAG, "drop malformed task.upsert: ${t.message}")
                    return
                }
                val prev = byId[task.id]
                if (prev == null || task.rev >= prev.rev) {
                    byId[task.id] = task
                }
            }

            "task.removed" -> {
                val id = event.optJSONObject("data")?.optString("id", "").orEmpty()
                if (id.isNotEmpty()) byId.remove(id)
            }

            else -> Unit
        }
    }

    private fun publishLocked() {
        _tasks.value = byId.values.toList()
    }

    private fun badResponse(method: String, t: Throwable): EngineException =
        EngineException(
            ErrorObject(
                ErrorCode.E_BAD_RESPONSE,
                false,
                "$method response invalid: ${t.message ?: t.javaClass.simpleName}",
            ),
        )

    companion object {
        private const val TAG = "XdEngineRepo"
        private const val PAGE_LIMIT = 200
        private const val MAX_PAGES = 50
        private const val MAX_PENDING_EVENTS = 4096
    }
}
