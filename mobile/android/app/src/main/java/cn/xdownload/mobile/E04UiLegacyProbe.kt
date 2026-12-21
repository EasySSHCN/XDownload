package cn.xdownload.mobile

import android.content.Context
import android.content.Intent
import android.util.Log
import cn.xdownload.mobile.data.EngineClient
import cn.xdownload.mobile.data.EngineException
import cn.xdownload.mobile.data.EngineTaskRepository
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.io.FileOutputStream
import java.util.concurrent.atomic.AtomicInteger

/**
 * Debug-only probes for the E-04 UI / H-03 legacy-plaintext window (BuildConfig.DEBUG guard, no entry in release):
 *  - `xdE04UiProbe=true` [optional `xdE04ProbeTag=<tag>`]: reads settings.get and the current task list summary and
 *    appends one line per fact to files/e04ui-probe.log;
 *  - `xdLegacyResume=<taskId>`: calls task.action {ids:[taskId],action:"resume"} and appends the raw engine response
 *    JSON to files/legacy-probe.log.
 * Values are single-line key=value with %-encoding for whitespace; no secret plaintext is logged.
 */
object E04UiLegacyProbe {
    private const val TAG = "XdE04UiLegacyProbe"
    const val E04_LOG = "e04ui-probe.log"
    const val LEGACY_LOG = "legacy-probe.log"
    const val EXTRA_E04 = "xdE04UiProbe"
    const val EXTRA_E04_TAG = "xdE04ProbeTag"
    const val EXTRA_LEGACY_RESUME = "xdLegacyResume"
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val seq = AtomicInteger(0)
    private val logLock = Any()

    fun maybeRun(context: Context, intent: Intent?) {
        if (!BuildConfig.DEBUG) return
        if (intent == null) return
        if (extraIsTrue(intent, EXTRA_E04)) {
            val tag = enc(intent.getStringExtra(EXTRA_E04_TAG) ?: "")
            val appContext = context.applicationContext
            val n = seq.incrementAndGet()
            scope.launch { runE04(appContext, tag, n) }
        }
        val legacyId = (intent.getStringExtra(EXTRA_LEGACY_RESUME) ?: "").trim()
        if (legacyId.isNotEmpty()) {
            val appContext = context.applicationContext
            scope.launch { runLegacyResume(appContext, legacyId) }
        }
    }

    private suspend fun runE04(context: Context, tag: String, n: Int) {
        val container = (context as? XdApp)?.container
        if (container == null) {
            appendLog(context, E04_LOG, "time=${System.currentTimeMillis()} seq=$n tag=$tag step=probe result=fail code=container_unavailable")
            return
        }
        try {
            val s = container.settingsRepository.load()
            appendLog(
                context, E04_LOG,
                "time=${System.currentTimeMillis()} seq=$n tag=$tag step=settings result=ok rev=${s.rev} " +
                    "default_target_ref=${enc(s.values.defaultTargetRef)} conflict=${enc(s.values.conflict.wire)} " +
                    "default_rel_dir=${enc(s.values.defaultRelDir)} max_concurrent=${s.values.maxConcurrent} " +
                    "connections_per_task=${s.values.connectionsPerTask} global_limit_bps=${s.values.globalLimitBps}",
            )
        } catch (e: EngineException) {
            appendLog(context, E04_LOG, "time=${System.currentTimeMillis()} seq=$n tag=$tag step=settings result=fail code=${enc(e.error.code.wire)} detail=${enc(e.error.detail ?: "-")}")
        } catch (t: Throwable) {
            appendLog(context, E04_LOG, "time=${System.currentTimeMillis()} seq=$n tag=$tag step=settings result=fail code=exception detail=${enc(t.javaClass.simpleName)}")
        }
        try {
            val repo = container.taskRepository as? EngineTaskRepository
            if (repo == null) {
                appendLog(context, E04_LOG, "time=${System.currentTimeMillis()} seq=$n tag=$tag step=tasks result=fail code=repository_unavailable")
                return
            }
            val ready = withTimeoutOrNull(10_000L) { repo.ready.first { it } } == true
            val tasks = repo.observeTasks().first()
            appendLog(context, E04_LOG, "time=${System.currentTimeMillis()} seq=$n tag=$tag step=tasks result=${if (ready) "ok" else "not_ready"} count=${tasks.size}")
            for (t in tasks) {
                appendLog(
                    context, E04_LOG,
                    "time=${System.currentTimeMillis()} seq=$n tag=$tag step=task id=${enc(t.id)} name=${enc(t.name)} " +
                        "state=${enc(t.state.wire)} rel_path=${enc(t.relPath)} target_ref=${enc(t.targetRef)} " +
                        "completed=${t.completedBytes} total=${t.totalBytes ?: -1L} error=${enc(t.error?.code?.wire ?: "-")}",
                )
            }
        } catch (t: Throwable) {
            appendLog(context, E04_LOG, "time=${System.currentTimeMillis()} seq=$n tag=$tag step=tasks result=fail code=${enc(t.javaClass.simpleName)}")
        }
    }

    private suspend fun runLegacyResume(context: Context, taskId: String) {
        val params = JSONObject()
        params.put("ids", JSONArray().put(taskId))
        params.put("action", "resume")
        val raw = try {
            val client = EngineClient(context, object : EngineClient.Listener {
                override fun onEngineConnected() = Unit
            })
            client.callRaw("task.action", params)
        } catch (e: EngineException) {
            appendLog(context, LEGACY_LOG, "time=${System.currentTimeMillis()} op=resume task=${enc(taskId)} result=binder_error code=${enc(e.error.code.wire)} detail=${enc(e.error.detail ?: "-")} env_ok=false")
            return
        } catch (t: Throwable) {
            appendLog(context, LEGACY_LOG, "time=${System.currentTimeMillis()} op=resume task=${enc(taskId)} result=exception code=${enc(t.javaClass.simpleName)} detail=${enc(t.message ?: "-")} env_ok=false")
            return
        }
        var code = "-"
        var detail = "-"
        var envOk = false
        try {
            val obj = JSONObject(raw)
            envOk = obj.optBoolean("ok", false)
            val results = obj.optJSONObject("result")?.optJSONArray("results")
            val item = if (results != null && results.length() > 0) results.optJSONObject(0) else null
            if (item != null) {
                if (item.optBoolean("ok", false)) {
                    code = "OK"
                } else {
                    val err = item.optJSONObject("error")
                    code = err?.optString("code", "")?.ifEmpty { "-" } ?: "-"
                    val rawDetail = err?.optString("detail", "")?.ifEmpty { "-" } ?: "-"
                    detail = decodeDetail(rawDetail).take(300).ifEmpty { "-" }
                }
            } else if (!envOk) {
                val err = obj.optJSONObject("error")
                code = err?.optString("code", "")?.ifEmpty { "-" } ?: "-"
                val rawDetail = err?.optString("detail", "")?.ifEmpty { "-" } ?: "-"
                detail = decodeDetail(rawDetail).take(300).ifEmpty { "-" }
            } else {
                code = "NO_RESULT_ITEM"
            }
        } catch (t: Throwable) {
            code = "PARSE_ERROR"
            detail = t.javaClass.simpleName
        }
        appendLog(
            context, LEGACY_LOG,
            "time=${System.currentTimeMillis()} op=resume task=${enc(taskId)} result=raw " +
                "code=${enc(code)} detail=${enc(detail)} env_ok=${envOk} raw=${enc(raw)}",
        )
        Log.i(TAG, "legacy resume probe task=$taskId code=$code env_ok=$envOk")
    }

    private fun decodeDetail(value: String): String = try {
        java.net.URLDecoder.decode(value, "UTF-8")
    } catch (t: Throwable) {
        value
    }

    private fun extraIsTrue(intent: Intent, name: String): Boolean {
        @Suppress("DEPRECATION")
        val raw = intent.extras?.get(name) ?: return false
        return raw == true || (raw is String && raw.equals("true", ignoreCase = true))
    }

    private fun enc(value: String): String = value
        .replace("%", "%25")
        .replace(" ", "%20")
        .replace("\t", "%09")
        .replace("\r", "%0D")
        .replace("\n", "%0A")

    private fun appendLog(context: Context, name: String, line: String) {
        synchronized(logLock) {
            try {
                val file = File(context.filesDir, name)
                file.parentFile?.mkdirs()
                FileOutputStream(file, true).use { it.write((line + "\n").toByteArray(Charsets.UTF_8)) }
            } catch (t: Throwable) {
                Log.e(TAG, "probe log write failed: ${t.javaClass.simpleName}: ${t.message}")
            }
        }
    }
}
