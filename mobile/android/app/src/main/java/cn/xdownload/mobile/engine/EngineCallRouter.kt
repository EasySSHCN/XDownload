package cn.xdownload.mobile.engine

import org.json.JSONArray
import org.json.JSONObject

/**
 * W-13 schema v2 · Android 壳 v2 信封路由（S3 FFI 设计，mobile/docs/p4/w13-v2-s3-s2b.md）：
 *
 * FFI C ABI 不变（xd_call 两参签名冻结，engineffi.ABI=1）。v2 请求复用既有 xd_call JSON 通道：
 * method 传空串、params 传完整请求信封 {v:2,id,method,params}，Go engineffi 侧
 * isEnvelopeRequest() 检测到空方法+含 method 键的对象后经 Engine.CallEnvelope 派发；
 * method 非空的 v1 两参路径逐字节不变（不翻转既有行为）。
 *
 * 路由清单依据（以 mobile/contracts/v2/engine-api.v2.schema.json 与生成物为准）：
 *  - v2-only 方法（v1 无此方法，只能走信封）：task.selectFiles / task.update / task.reorder / url.probe
 *  - task.add：v1 分支硬拒非 http(s)（tasks.go），v2 起 urls[].kind 全量启用 http/hls/ftp/bt/magnet
 *    （bt/magnet 仅接受 magnet: URI）→ kind∈{bt,magnet,ftp} 或 URL 前缀 magnet:/ftp(s): 走 v2，
 *    纯 http/hls 保持 v1；
 *  - task.get：include 非空数组 = v2 TaskDetail 面（files/peers/connections/segments/trackers）→ v2，
 *    无 include（仅摘要）保持 v1；
 *  - task.action：action∈{retry,retrigger_publish} 为 v2 追加动作 → v2；pause/resume/remove 保持 v1；
 *  - 其余方法（engine.start/info/stop、task.list、settings.*、queue.stats、events.resync 及未知方法）
 *    一律 v1 两参——未知方法走 v1 fail-closed（引擎 v1 分支报 E_UNSUPPORTED/E_INVALID），壳层不擅自升级。
 *
 * 解析失败/畸形 params 一律回落 v1（fail-closed：由引擎 v1 校验拒绝，壳层不猜）。
 */
object EngineCallRouter {

    private const val TAG = "XdCallRouter"

    /** v2-only 方法：v1 契约不存在，只能走 CallEnvelope/v=2。 */
    val V2_ONLY_METHODS: Set<String> = setOf(
        "task.selectFiles",
        "task.update",
        "task.reorder",
        "url.probe",
    )

    /** v2 起 task.add 全量启用的 kind（v1 仅 http/hls）。 */
    private val V2_TASK_ADD_KINDS: Set<String> = setOf("bt", "magnet", "ftp")

    /** v2 追加的 task.action 动作。 */
    private val V2_TASK_ACTIONS: Set<String> = setOf("retry", "retrigger_publish")

    /** v2 起可由 URL 前缀直接判定的协议（与 TaskAddParams.v2 描述一致：bt/magnet 仅 magnet: URI）。 */
    private val V2_URL_PREFIXES = listOf("magnet:", "ftp://", "ftps://")

    /**
     * 路由判定 + 行为级/日志级双证（BT-PROBE-FIX-20261222，LEAD 记录的观测缺口）：
     * 命中路由以 Log.i 固化（route=v2 envelope / route=v1 two-arg，含方法名），
     * 供复验窗 logcat 与行为（FFI 通道形状）互证。needsV2 保持纯函数供单测直调。
     */
    fun route(method: String, paramsJson: String?): Boolean {
        val v2 = needsV2(method, paramsJson)
        if (v2) {
            android.util.Log.i(TAG, "route=v2 envelope method=${method.trim()}")
        } else {
            android.util.Log.i(TAG, "route=v1 two-arg method=${method.trim()}")
        }
        return v2
    }

    /**
     * 路由判定：true = 该调用需走 v=2 信封（method="" + 完整信封 params）；
     * false = 保持 v1 两参不动。永不抛异常——任何解析失败一律 v1。
     */
    fun needsV2(method: String, paramsJson: String?): Boolean {
        val m = method.trim()
        if (m.isEmpty()) return false // 已经是信封（不应出现在 AIDL 入口），按 v1 透传
        if (m in V2_ONLY_METHODS) return true
        val params = try {
            JSONObject(paramsJson ?: "{}")
        } catch (t: Throwable) {
            return false
        }
        return when (m) {
            "task.add" -> taskAddNeedsV2(params)
            "task.get" -> taskGetNeedsV2(params)
            "task.action" -> params.optString("action", "").trim() in V2_TASK_ACTIONS
            else -> false
        }
    }

    private fun taskAddNeedsV2(params: JSONObject): Boolean {
        val urls = params.optJSONArray("urls") ?: return false
        for (i in 0 until urls.length()) {
            val entry = urls.optJSONObject(i) ?: continue
            val kind = entry.optString("kind", "").trim()
            if (kind in V2_TASK_ADD_KINDS) return true
            val url = entry.optString("url", "").trim()
            if (V2_URL_PREFIXES.any { url.startsWith(it, ignoreCase = true) }) return true
        }
        return false
    }

    private fun taskGetNeedsV2(params: JSONObject): Boolean {
        val include: JSONArray = params.optJSONArray("include") ?: return false
        return include.length() > 0
    }

    /**
     * 构造 v=2 请求信封：{v:2, id, method, params}。params 必须是 JSON 对象（v2 schema 约束）。
     * 解析失败抛 JSONException——调用方（EngineService）已先经 needsV2 判定且 catch 兜底。
     */
    fun buildEnvelope(method: String, paramsJson: String, id: String): String {
        val envelope = JSONObject()
        envelope.put("v", 2)
        envelope.put("id", id)
        envelope.put("method", method.trim())
        envelope.put("params", JSONObject(paramsJson))
        return envelope.toString()
    }
}
