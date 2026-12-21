package cn.xdownload.mobile.engine

import android.util.Log
import java.util.concurrent.ConcurrentHashMap

/**
 * JNI bridge loaded inside the :engine process (EngineService).
 *
 * Library order matters: libxdengine.so (Go c-shared, W-06/W-07 C ABI v1) is loaded first,
 * then libxdhost.so (JNI shim, DT_NEEDED libxdengine.so, RUNPATH $ORIGIN).
 *
 * Kotlin callbacks are addressed by a small numeric ref; the native shim passes the ref as
 * userdata and calls [onNativeEvent] from the Go engine event thread (which attaches itself
 * with AttachCurrentThread). The callback must only enqueue work and never call back into
 * the engine synchronously.
 */
object EngineHost {
    private const val TAG = "XdEngineHost"

    init {
        System.loadLibrary("xdengine")
        System.loadLibrary("xdhost")
    }

    external fun nativeAbiVersion(): Int
    external fun nativeCreate(configJson: String?): Long

    /**
     * Registers the host storage callbacks (xd_set_host_ops) for [handle]. The native shim
     * keeps a global ref to [hostOps] until nativeDestroy; returns xd_set_host_ops' rc
     * (0 ok, -1 unknown handle / JNI setup failure).
     */
    external fun nativeSetHostOps(handle: Long, hostOps: AndroidHostOps): Int
    external fun nativeCall(handle: Long, method: String, params: String?): String
    external fun nativeSubscribe(handle: Long, callbackRef: Long): Long
    external fun nativeUnsubscribe(handle: Long, ticket: Long): Int
    external fun nativeDestroy(handle: Long)

    private val callbacks = ConcurrentHashMap<Long, (String) -> Unit>()

    fun registerCallback(ref: Long, cb: (String) -> Unit) {
        callbacks[ref] = cb
    }

    fun unregisterCallback(ref: Long) {
        callbacks.remove(ref)
    }

    /** Called from native (Go event thread). Must stay lightweight and never throw. */
    @JvmStatic
    fun onNativeEvent(callbackRef: Long, json: String) {
        val cb = callbacks[callbackRef]
        if (cb == null) {
            Log.w(TAG, "native event without callback ref=$callbackRef")
            return
        }
        try {
            cb(json)
        } catch (t: Throwable) {
            Log.e(TAG, "native event callback threw ${t.javaClass.simpleName}: ${t.message}")
        }
    }
}
