package cn.xdownload.mobile

import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.os.Handler
import android.os.Looper

/**
 * F1 仅 WiFi / 计费网络提示 —— 壳侧网络监听（MOBUI-20261210 · 方案 §7 F1 / §8 Android「网络监听」）。
 *
 * ConnectivityManager.registerNetworkCallback 监听默认网络能力变化，按
 * NET_CAPABILITY_NOT_METERED 判定「是否计费网络」，变化时经桥 `window.nxdOnNetworkMetered(boolean)`
 * 通知 WebUI（WebUI 侧显示计费提示条；本期仅提示，不自动暂停）。
 *
 * 时序：
 *  · start() 立即推送一次当前状态（设备启动即在蜂窝网络时提示条不漏报）；
 *  · 回调线程 = ConnectivityThread（非主线程）→ onChange 统一切回主线程，供 WebView 调用；
 *  · 网络丢失（activeNetwork == null）期间保持上一次状态，避免把「无网络」误报成「计费网络」。
 * 需要 ACCESS_NETWORK_STATE（普通权限，Manifest 声明）。
 */
class NetworkMonitor private constructor(
    private val cm: ConnectivityManager,
    private val onChange: (Boolean) -> Unit,
) {
    private val main = Handler(Looper.getMainLooper())
    private var registered = false
    @Volatile private var last: Boolean? = null

    private val callback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) = push()
        override fun onCapabilitiesChanged(network: Network, networkCapabilities: NetworkCapabilities) = push()
        override fun onLost(network: Network) = push()
    }

    private fun start(): Boolean {
        if (registered) return true
        registered = try {
            // INTERNET 能力 + 默认网络：WiFi → 蜂窝切换、计费属性变化都会回调
            cm.registerNetworkCallback(
                NetworkRequest.Builder().addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET).build(),
                callback,
            )
            true
        } catch (e: Exception) {
            android.util.Log.w("XdShell", "registerNetworkCallback failed: $e")
            false
        }
        push()
        return registered
    }

    /** 停止监听（幂等；MainActivity.onDestroy 调用）。 */
    fun stop() {
        if (!registered) return
        registered = false
        try {
            cm.unregisterNetworkCallback(callback)
        } catch (_: Exception) {
            // 已注销 / 系统已回收：幂等忽略
        }
    }

    /** 回调线程：读默认网络能力，变化才上报。 */
    private fun push() {
        val metered = currentMetered() ?: return
        if (metered == last) return
        last = metered
        main.post { onChange(metered) }
    }

    /** 当前默认网络是否计费；无网络 / 读不到能力时返回 null（保持上一次状态）。 */
    private fun currentMetered(): Boolean? = try {
        val nw = cm.activeNetwork ?: return null
        val caps = cm.getNetworkCapabilities(nw) ?: return null
        !caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED)
    } catch (_: Exception) {
        null
    }

    companion object {
        private const val TAG = "XdShell"

        /**
         * 开始监听；注册成功返回实例（调用方在 onDestroy 时 stop()），失败返回 null。
         * [onChange] 在主线程回调，参数 true = 计费网络（蜂窝 / 运营商热点）。
         */
        fun start(context: Context, onChange: (Boolean) -> Unit): NetworkMonitor? {
            val cm = context.applicationContext.getSystemService(ConnectivityManager::class.java)
            if (cm == null) {
                android.util.Log.w(TAG, "ConnectivityManager unavailable")
                return null
            }
            val m = NetworkMonitor(cm, onChange)
            return if (m.start()) m else null
        }
    }
}
