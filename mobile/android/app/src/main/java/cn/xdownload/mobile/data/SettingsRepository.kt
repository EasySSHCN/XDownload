package cn.xdownload.mobile.data

import android.app.Application
import android.content.Context
import android.util.Log
import cn.xdownload.mobile.contract.ErrorCode
import cn.xdownload.mobile.contract.ErrorObject
import cn.xdownload.mobile.contract.SettingsGetResult
import cn.xdownload.mobile.contract.SettingsPatch
import org.json.JSONObject

/**
 * Engine settings repository (W-09 increment 2).
 *
 * Binds its own [EngineClient] to the same `:engine` service used by [EngineTaskRepository]
 * and maps `settings.get` / `settings.patch` through the contract envelope.
 * Business errors stay as [EngineException] with the contract [ErrorObject].
 */
class SettingsRepository(context: Context) {
    private val appContext: Context = context.applicationContext

    // Application.onCreate also runs in the :engine process; only the main process binds.
    private val isMainProcess: Boolean =
        Application.getProcessName() == appContext.packageName

    private val client: EngineClient by lazy {
        EngineClient(
            appContext,
            object : EngineClient.Listener {
                override fun onEngineConnected() = Unit
            },
        )
    }

    init {
        if (isMainProcess) client.ensureBound()
    }

    suspend fun load(): SettingsGetResult = call("settings.get", JSONObject())

    suspend fun patch(rev: Long, patch: SettingsPatch): SettingsGetResult {
        val params = try {
            EngineJson.buildSettingsPatchParams(rev, patch)
        } catch (t: Throwable) {
            throw EngineException(
                ErrorObject(
                    ErrorCode.E_INVALID,
                    false,
                    "settings.patch params invalid: ${t.message ?: t.javaClass.simpleName}",
                ),
            )
        }
        return call("settings.patch", params)
    }

    private suspend fun call(method: String, params: JSONObject): SettingsGetResult {
        val result = client.call(method, params)
        return try {
            EngineJson.parseSettingsResult(result)
        } catch (t: Throwable) {
            Log.w(TAG, "$method response invalid: ${t.javaClass.simpleName}: ${t.message}")
            throw EngineException(
                ErrorObject(
                    ErrorCode.E_BAD_RESPONSE,
                    false,
                    "$method response invalid: ${t.message ?: t.javaClass.simpleName}",
                ),
            )
        }
    }

    companion object {
        private const val TAG = "XdSettingsRepo"
    }
}
