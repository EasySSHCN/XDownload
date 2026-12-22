package cn.xdownload.mobile.data

import cn.xdownload.mobile.contract.ChecksumAlgo
import cn.xdownload.mobile.contract.ChecksumStatus
import cn.xdownload.mobile.contract.ChecksumStatusKind
import cn.xdownload.mobile.contract.ConnectionEntry
import cn.xdownload.mobile.contract.ConnectionState
import cn.xdownload.mobile.contract.ProbeKind
import cn.xdownload.mobile.contract.ProbeResult
import cn.xdownload.mobile.contract.TrackerEntryV2
import cn.xdownload.mobile.contract.TaskDetail
import cn.xdownload.mobile.contract.UrlProbeParams
import cn.xdownload.mobile.contract.ConflictPolicy
import cn.xdownload.mobile.contract.ErrorCode
import cn.xdownload.mobile.contract.ErrorObject
import cn.xdownload.mobile.contract.SettingsGetResult
import cn.xdownload.mobile.contract.SettingsPatch
import cn.xdownload.mobile.contract.SettingsValues
import cn.xdownload.mobile.contract.TaskActionItemResult
import cn.xdownload.mobile.contract.TaskActionResult
import cn.xdownload.mobile.contract.TaskAddOptions
import cn.xdownload.mobile.contract.TaskAddResult
import cn.xdownload.mobile.contract.TaskAddTaskResult
import cn.xdownload.mobile.contract.TaskKind
import cn.xdownload.mobile.contract.TaskState
import cn.xdownload.mobile.contract.TaskSummary
import org.json.JSONArray
import org.json.JSONException
import org.json.JSONObject

/** Engine business/protocol error mapped from the response envelope's `error` object. */
class EngineException(val error: ErrorObject) : Exception(error.detail ?: error.code.wire)

/**
 * Contract v1 JSON <-> generated Kotlin models (org.json only, no serialization dependency).
 * Presence rule (contract D-06): a required field that is absent is an error; `null` is only
 * accepted where the schema allows null.
 */
object EngineJson {

    fun parseResponse(raw: String): JSONObject {
        val obj = try {
            JSONObject(raw)
        } catch (t: Throwable) {
            throw EngineException(ErrorObject(ErrorCode.E_BAD_RESPONSE, false, "invalid JSON response"))
        }
        // W-13 v2：CallEnvelope 响应为 {v:2,id,result?,error?}（无 ok 字段，error 缺席=成功）。
        // v1 分支（v:1 + ok 布尔）保持原语义不动。
        if (obj.optInt("v", 0) == 2 && !obj.has("ok")) {
            val result = obj.optJSONObject("result")
            if (result != null) return result
            val errorObj = obj.optJSONObject("error")
                ?: throw EngineException(ErrorObject(ErrorCode.E_BAD_RESPONSE, false, "v2 envelope missing result/error"))
            throw EngineException(parseError(errorObj))
        }
        if (obj.optBoolean("ok", false)) {
            return obj.optJSONObject("result") ?: JSONObject()
        }
        val errorObj = obj.optJSONObject("error")
            ?: throw EngineException(ErrorObject(ErrorCode.E_BAD_RESPONSE, false, "missing error object"))
        throw EngineException(parseError(errorObj))
    }

    fun parseError(o: JSONObject): ErrorObject {
        val wire = o.optString("code", "")
        val parsed = ErrorCode.fromWire(wire)
        val code = parsed ?: ErrorCode.E_INTERNAL
        val retryable = if (o.has("retryable") && !o.isNull("retryable")) {
            o.getBoolean("retryable")
        } else {
            code.defaultRetryable
        }
        val detail = if (o.has("detail") && !o.isNull("detail")) o.getString("detail") else null
        return ErrorObject(
            code = code,
            retryable = retryable,
            detail = detail ?: if (parsed == null) "unknown error code: $wire" else null,
        )
    }

    private fun requiredString(o: JSONObject, key: String): String {
        if (!o.has(key) || o.isNull(key)) throw JSONException("missing $key")
        return o.getString(key)
    }

    private fun requiredLong(o: JSONObject, key: String): Long {
        if (!o.has(key) || o.isNull(key)) throw JSONException("missing $key")
        return o.getLong(key)
    }

    private fun optionalLong(o: JSONObject, key: String): Long? =
        if (o.has(key) && !o.isNull(key)) o.getLong(key) else null

    fun parseTaskSummary(o: JSONObject): TaskSummary {
        val kindWire = requiredString(o, "kind")
        val stateWire = requiredString(o, "state")
        val kind = TaskKind.fromWire(kindWire) ?: throw JSONException("unknown kind: $kindWire")
        val state = TaskState.fromWire(stateWire) ?: throw JSONException("unknown state: $stateWire")
        val error = if (o.has("error") && !o.isNull("error")) parseError(o.getJSONObject("error")) else null
        return TaskSummary(
            id = requiredString(o, "id"),
            rev = requiredLong(o, "rev"),
            kind = kind,
            state = state,
            name = requiredString(o, "name"),
            totalBytes = optionalLong(o, "totalBytes"),
            completedBytes = requiredLong(o, "completedBytes"),
            speedBps = requiredLong(o, "speedBps"),
            etaSec = optionalLong(o, "etaSec"),
            connections = requiredLong(o, "connections"),
            targetRef = requiredString(o, "targetRef"),
            relPath = requiredString(o, "relPath"),
            error = error,
            createdAt = requiredLong(o, "createdAt"),
            startedAt = optionalLong(o, "startedAt"),
            completedAt = optionalLong(o, "completedAt"),
        )
    }

    /**
     * Builds task.add params. targetRef omitted = private; unsupported options pass through so
     * the engine reports E_UNSUPPORTED. [urlKind] adds the frozen v1 `urls[].kind` to every URL
     * (null = absent, letting the engine auto-detect `.m3u8`).
     */
    fun buildTaskAddParams(
        urls: List<String>,
        options: TaskAddOptions?,
        urlKind: TaskKind? = null,
    ): JSONObject = JSONObject(taskAddParamsMap(urls, options, urlKind))

    /**
     * Pure map form of the task.add params (org.json JSONObject is an Android stub under JVM
     * unit tests, so tests assert this exact shape; [buildTaskAddParams] wraps it 1:1).
     */
    internal fun taskAddParamsMap(
        urls: List<String>,
        options: TaskAddOptions?,
        urlKind: TaskKind? = null,
    ): Map<String, Any?> {
        val urlList = ArrayList<Map<String, Any?>>(urls.size)
        urls.forEach { url ->
            val entry = LinkedHashMap<String, Any?>()
            entry["url"] = url
            if (urlKind != null) entry["kind"] = urlKind.wire
            urlList.add(entry)
        }
        val params = LinkedHashMap<String, Any?>()
        params["urls"] = urlList
        if (options != null) {
            val opt = LinkedHashMap<String, Any?>()
            options.targetRef?.let { opt["targetRef"] = it }
            options.relDir?.let { opt["relDir"] = it }
            options.fileName?.let { opt["fileName"] = it }
            options.headersRef?.let { opt["headersRef"] = it }
            options.proxyRef?.let { opt["proxyRef"] = it }
            options.conflict?.let { opt["conflict"] = it.wire }
            options.startPaused?.let { opt["startPaused"] = it }
            options.connections?.let { opt["connections"] = it }
            options.checksum?.let {
                val cs = LinkedHashMap<String, Any?>()
                cs["algo"] = it.algo.wire
                cs["expected"] = it.expected
                opt["checksum"] = cs
            }
            if (opt.isNotEmpty()) params["options"] = opt
        }
        return params
    }

    fun parseTaskAddResult(o: JSONObject): TaskAddResult {
        val arr = o.optJSONArray("tasks") ?: throw JSONException("missing tasks")
        val tasks = ArrayList<TaskAddTaskResult>(arr.length())
        for (i in 0 until arr.length()) {
            val item = arr.getJSONObject(i)
            val stateWire = requiredString(item, "state")
            val state = TaskState.fromWire(stateWire) ?: throw JSONException("unknown state: $stateWire")
            val name = if (item.has("name") && !item.isNull("name")) item.getString("name") else null
            tasks.add(TaskAddTaskResult(id = requiredString(item, "id"), state = state, name = name))
        }
        return TaskAddResult(tasks = tasks)
    }

    fun buildTaskActionParams(ids: List<String>, action: String, deleteFiles: Boolean?): JSONObject {
        val idArray = JSONArray()
        ids.forEach { idArray.put(it) }
        val params = JSONObject().put("ids", idArray).put("action", action)
        if (deleteFiles != null) params.put("deleteFiles", deleteFiles)
        return params
    }

    fun parseTaskActionResult(o: JSONObject): TaskActionResult {
        val arr = o.optJSONArray("results") ?: throw JSONException("missing results")
        val results = ArrayList<TaskActionItemResult>(arr.length())
        for (i in 0 until arr.length()) {
            val item = arr.getJSONObject(i)
            val ok = if (item.has("ok") && !item.isNull("ok")) item.getBoolean("ok") else false
            val error = if (item.has("error") && !item.isNull("error")) parseError(item.getJSONObject("error")) else null
            results.add(TaskActionItemResult(id = requiredString(item, "id"), ok = ok, error = error))
        }
        return TaskActionResult(results = results)
    }

    /** Parses `settings.get` / `settings.patch` results: required `rev` and the six frozen keys. */
    fun parseSettingsResult(o: JSONObject): SettingsGetResult {
        val rev = requiredLong(o, "rev")
        if (rev < 0) throw JSONException("negative settings rev")
        return SettingsGetResult(rev = rev, values = parseSettingsValues(o))
    }

    fun parseSettingsValues(o: JSONObject): SettingsValues {
        val values = o.optJSONObject("values") ?: throw JSONException("missing values")
        val targetRef = requiredString(values, "defaultTargetRef")
        if (targetRef.isEmpty()) throw JSONException("empty defaultTargetRef")
        val relDir = requiredString(values, "defaultRelDir")
        val conflictWire = requiredString(values, "conflict")
        val conflict = ConflictPolicy.fromWire(conflictWire)
            ?: throw JSONException("unknown conflict: $conflictWire")
        val maxConcurrent = requiredLong(values, "maxConcurrent")
        if (maxConcurrent < 1 || maxConcurrent > 16) throw JSONException("maxConcurrent out of range")
        val connectionsPerTask = requiredLong(values, "connectionsPerTask")
        if (connectionsPerTask < 1 || connectionsPerTask > 64) {
            throw JSONException("connectionsPerTask out of range")
        }
        val globalLimitBps = requiredLong(values, "globalLimitBps")
        if (globalLimitBps < 0) throw JSONException("globalLimitBps negative")
        return SettingsValues(
            defaultTargetRef = targetRef,
            defaultRelDir = relDir,
            conflict = conflict,
            maxConcurrent = maxConcurrent,
            connectionsPerTask = connectionsPerTask,
            globalLimitBps = globalLimitBps,
        )
    }

    /** Builds `settings.patch` params from a typed patch (null fields stay absent). */
    fun buildSettingsPatchParams(rev: Long, patch: SettingsPatch): JSONObject {
        if (rev < 0) throw JSONException("negative settings rev")
        val body = JSONObject()
        patch.defaultTargetRef?.let { body.put("defaultTargetRef", it) }
        patch.defaultRelDir?.let { body.put("defaultRelDir", it) }
        patch.conflict?.let { body.put("conflict", it.wire) }
        patch.maxConcurrent?.let { body.put("maxConcurrent", it) }
        patch.connectionsPerTask?.let { body.put("connectionsPerTask", it) }
        patch.globalLimitBps?.let { body.put("globalLimitBps", it) }
        if (body.length() == 0) throw JSONException("empty settings patch")
        return JSONObject().put("rev", rev).put("patch", body)
    }

    // ---- v2（W-13 schema v2 S4 同步，2026-12-21）----

    /**
     * Builds `task.get` params for the v2 TaskDetail surface. [include] null/empty = summary
     * only; v2 detail blocks: files/peers/connections/segments/trackers (connectionList naming
     * per LEAD 裁定③).
     */
    fun buildTaskGetDetailParams(id: String, include: List<String>? = null): JSONObject =
        JSONObject(taskGetDetailParamsMap(id, include))

    internal fun taskGetDetailParamsMap(id: String, include: List<String>?): Map<String, Any?> {
        val params = LinkedHashMap<String, Any?>()
        params["id"] = id
        if (include != null && include.isNotEmpty()) params["include"] = include.toList()
        return params
    }

    /** Builds `url.probe` params (v2): only http/https URLs; refs pass through unresolved. */
    fun buildUrlProbeParams(params: UrlProbeParams): JSONObject = JSONObject(urlProbeParamsMap(params))

    internal fun urlProbeParamsMap(params: UrlProbeParams): Map<String, Any?> {
        val map = LinkedHashMap<String, Any?>()
        map["url"] = params.url
        params.headersRef?.let { map["headersRef"] = it }
        params.proxyRef?.let { map["proxyRef"] = it }
        return map
    }

    /** Parses `ChecksumStatus` (v2 task summary/detail optional block; skipped requires reason upstream). */
    fun parseChecksumStatus(o: JSONObject): ChecksumStatus {
        val algoWire = requiredString(o, "algo")
        val algo = ChecksumAlgo.fromWire(algoWire) ?: throw JSONException("unknown checksum algo: $algoWire")
        val statusWire = requiredString(o, "status")
        val status = ChecksumStatusKind.fromWire(statusWire)
            ?: throw JSONException("unknown checksum status: $statusWire")
        val reason = if (o.has("reason") && !o.isNull("reason")) o.getString("reason") else null
        return ChecksumStatus(
            algo = algo,
            expected = requiredString(o, "expected"),
            actual = optionalStringOrNull(o, "actual"),
            status = status,
            reason = reason,
        )
    }

    /** Parses one v2 `ConnectionEntry` (state wire mapped to the closed v2 enum; unknown → E_BAD_RESPONSE path). */
    fun parseConnectionEntry(o: JSONObject): ConnectionEntry {
        val stateWire = requiredString(o, "state")
        val state = ConnectionState.fromWire(stateWire)
            ?: throw JSONException("unknown connection state: $stateWire")
        return ConnectionEntry(
            id = requiredString(o, "id"),
            url = optionalStringOrNull(o, "url"),
            remote = optionalStringOrNull(o, "remote"),
            state = state,
            downBps = requiredLong(o, "downBps"),
            upBps = requiredLong(o, "upBps"),
            source = optionalStringOrNull(o, "source"),
        )
    }

    /** v2 TrackerState 闭集（engine-api.v2.schema.json $defs/TrackerState）。 */
    internal val TRACKER_STATES: Set<String> = setOf("idle", "working", "error", "disabled")

    /** Parses one v2 `TrackerEntry`（state 严格落在 v2 TrackerState 闭集；未知 → E_BAD_RESPONSE 路径）。 */
    fun parseTrackerEntry(o: JSONObject): TrackerEntryV2 {
        val stateWire = requiredString(o, "state")
        if (stateWire !in TRACKER_STATES) {
            throw JSONException("unknown tracker state: $stateWire")
        }
        return TrackerEntryV2(
            url = requiredString(o, "url"),
            state = stateWire,
            peers = optionalLong(o, "peers"),
            seeds = optionalLong(o, "seeds"),
            lastError = optionalStringOrNull(o, "lastError"),
        )
    }

    /** Parses the v2 `task.get` result (TaskDetail). Unknown include blocks stay absent. */
    fun parseTaskDetail(o: JSONObject): TaskDetail {
        val summary = parseTaskSummary(o)
        fun longOpt(key: String): Long? = optionalLong(o, key)
        val checksum = if (o.has("checksum") && !o.isNull("checksum")) parseChecksumStatus(o.getJSONObject("checksum")) else null
        val connectionList = o.optJSONArray("connectionList")?.let { arr ->
            (0 until arr.length()).map { parseConnectionEntry(arr.getJSONObject(it)) }
        }
        val trackers = o.optJSONArray("trackers")?.let { arr ->
            (0 until arr.length()).map { parseTrackerEntry(arr.getJSONObject(it)) }
        }
        return TaskDetail(
            id = summary.id,
            rev = summary.rev,
            kind = summary.kind,
            state = summary.state,
            name = summary.name,
            totalBytes = summary.totalBytes,
            completedBytes = summary.completedBytes,
            speedBps = summary.speedBps,
            etaSec = summary.etaSec,
            connections = summary.connections,
            targetRef = summary.targetRef,
            relPath = summary.relPath,
            error = summary.error,
            createdAt = summary.createdAt,
            startedAt = summary.startedAt,
            completedAt = summary.completedAt,
            limitBps = longOpt("limitBps"),
            effectiveLimitBps = longOpt("effectiveLimitBps"),
            checksum = checksum,
            metadataState = optionalStringOrNull(o, "metadataState"),
            publishRetryable =
                if (o.has("publishRetryable") && !o.isNull("publishRetryable")) o.getBoolean("publishRetryable")
                else null,
            connectionList = connectionList,
            trackers = trackers,
            avgSpeedBps = longOpt("avgSpeedBps"),
            elapsedSec = longOpt("elapsedSec"),
            sourceUrls = o.optJSONArray("sourceUrls")?.let { arr ->
                (0 until arr.length()).map { arr.getString(it) }
            },
            truncated = o.optJSONArray("truncated")?.let { arr ->
                (0 until arr.length()).map { arr.getString(it) }
            },
        )
    }

    /** Parses the v2 `url.probe` result (ProbeResult; kind is a suggestion, never authoritative). */
    fun parseProbeResult(o: JSONObject): ProbeResult {
        val kindWire = requiredString(o, "kind")
        val kind = ProbeKind.fromWire(kindWire) ?: throw JSONException("unknown probe kind: $kindWire")
        return ProbeResult(
            kind = kind,
            contentType = optionalStringOrNull(o, "contentType"),
            statusCode = optionalLong(o, "statusCode"),
            finalUrl = optionalStringOrNull(o, "finalUrl"),
            totalBytes = optionalLong(o, "totalBytes"),
            fileNameHint = optionalStringOrNull(o, "fileNameHint"),
            probedAt = requiredLong(o, "probedAt"),
        )
    }

    private fun optionalStringOrNull(o: JSONObject, key: String): String? =
        if (o.has(key) && !o.isNull(key)) o.getString(key) else null
}
