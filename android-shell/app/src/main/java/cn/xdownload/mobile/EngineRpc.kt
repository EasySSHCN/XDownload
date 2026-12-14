package cn.xdownload.mobile

import org.json.JSONArray
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL

/**
 * 壳 → 本机引擎 JSON-RPC 最小客户端（MOBUI-20261210 / F3）。
 *
 * 与 MainActivity.rpcShutdown() / WebUI app.js rpc() 同口径：
 *  · `POST http://127.0.0.1:<port>/jsonrpc`，`Authorization: Bearer <token>`；
 *  · 方法名沿用 aria2 兼容词表（aria2.tellActive / aria2.tellStopped）；
 *  · 只读：本对象不发起任何改写引擎状态的调用（shutdown 仍在 MainActivity 原函数内）。
 * 引擎端口与令牌由 MainActivity 启动时确定并透传，这里不改端口/token 逻辑。
 */
internal object EngineRpc {
    private const val HOST = "127.0.0.1"
    private const val TIMEOUT_MS = 2500

    /**
     * 一次 aria2.tellActive 快照：活动条数 / 总速度 / gid 列表 / 首个任务的文件名。
     *
     * F8（桌面小组件）：额外带首个任务的已完成字节与总字节（[done] / [total]），供小组件算百分比；
     * 其余调用方（F3 前台服务等）不读这两个字段，默认 0 不改变既有行为。
     */
    class Snapshot(
        val count: Int,
        val speed: Long,
        val gids: List<String>,
        val firstName: String,
        val done: Long = 0,
        val total: Long = 0,
    )

    private class Reply(val ok: Boolean, val result: JSONArray?) {
        companion object {
            val FAIL = Reply(false, null)
        }
    }

    /**
     * 调用返回数组型 result 的只读方法；网络/协议失败或 JSON-RPC error 返回 [Reply.FAIL]。
     *
     * [timeoutMs] 为连接/读取超时（缺省 [TIMEOUT_MS]＝2500ms）。F3 前台服务与 F8 小组件对
     * 「慢请求」的容忍度不同：小组件是旁路展示，经 [active] 传 1200ms，快速失败好过拖住刷新。
     */
    private fun callArray(port: Int, token: String, method: String, timeoutMs: Int = TIMEOUT_MS): Reply {
        if (port <= 0) return Reply.FAIL
        var c: HttpURLConnection? = null
        return try {
            c = URL("http://$HOST:$port/jsonrpc").openConnection() as HttpURLConnection
            c.requestMethod = "POST"
            c.connectTimeout = timeoutMs
            c.readTimeout = timeoutMs
            c.setRequestProperty("Authorization", "Bearer $token")
            c.setRequestProperty("Content-Type", "application/json")
            c.doOutput = true
            // params 为空数组：引擎对 tell* 方法不读参数（rpc.go tellActive/tellStopped 分支），
            // 鉴权走 Header Bearer（rpc.go:307），与 WebUI `rpc(tabMethods[activeTab])` 形态一致。
            val body = JSONObject()
                .put("jsonrpc", "2.0")
                .put("id", "xd-shell")
                .put("method", method)
                .put("params", JSONArray())
            c.outputStream.use { it.write(body.toString().toByteArray(Charsets.UTF_8)) }
            if (c.responseCode != 200) return Reply.FAIL
            val text = c.inputStream.bufferedReader().use { it.readText() }
            val j = JSONObject(text)
            if (j.has("error") && !j.isNull("error")) Reply.FAIL else Reply(true, j.optJSONArray("result"))
        } catch (_: Exception) {
            Reply.FAIL
        } finally {
            c?.disconnect()
        }
    }

    /**
     * 活动任务快照；引擎不可达 / RPC 失败返回 null。
     *
     * [timeoutMs] 缺省 2500ms（F3 前台服务、MainActivity 巡检等既有调用方行为不变）；
     * F8 小组件（SpeedWidgetProvider）传 1200ms，见 [callArray] 说明。
     */
    fun active(port: Int, token: String, timeoutMs: Int = TIMEOUT_MS): Snapshot? {
        val arr = callArray(port, token, "aria2.tellActive", timeoutMs).takeIf { it.ok }?.result ?: return null
        val gids = ArrayList<String>(arr.length())
        var speed = 0L
        var first = ""
        var firstDone = 0L
        var firstTotal = 0L
        var firstPicked = false
        for (i in 0 until arr.length()) {
            val o = arr.optJSONObject(i) ?: continue
            gids.add(o.optString("gid", ""))
            speed += o.optString("downloadSpeed").toLongOrNull() ?: 0L
            if (!firstPicked) {
                // 首个非空任务即「当前任务」：小组件显示它的名字 + 进度（aria2 的数值字段均为字符串）
                firstPicked = true
                first = fileName(o.optJSONArray("files")?.optJSONObject(0)?.optString("path").orEmpty())
                firstDone = o.optString("completedLength").toLongOrNull() ?: 0L
                firstTotal = o.optString("totalLength").toLongOrNull() ?: 0L
            }
        }
        return Snapshot(gids.size, speed, gids, first, firstDone, firstTotal)
    }

    /**
     * 给定 gid 中已处于 complete 状态的任务文件名（F3「完成：系统通知」判据）。
     * tellStopped 失败返回空表 —— 宁可少发一条完成通知，也不把暂停/删除误报成完成。
     */
    fun completedNames(port: Int, token: String, gids: Collection<String>): List<String> {
        if (gids.isEmpty()) return emptyList()
        val arr = callArray(port, token, "aria2.tellStopped").takeIf { it.ok }?.result ?: return emptyList()
        val out = ArrayList<String>()
        for (i in 0 until arr.length()) {
            val o = arr.optJSONObject(i) ?: continue
            if (o.optString("status") != "complete" || !gids.contains(o.optString("gid"))) continue
            out.add(fileName(o.optJSONArray("files")?.optJSONObject(0)?.optString("path").orEmpty()))
        }
        return out
    }

    /** 1024 进制体积格式化（与 WebUI fmtSize 同口径：B 保留整数，其余两位小数）。 */
    fun fmtSize(n: Long): String {
        var v = n.toDouble()
        val units = arrayOf("B", "KB", "MB", "GB", "TB")
        var i = 0
        while (v >= 1024 && i < units.size - 1) {
            v /= 1024
            i++
        }
        return (if (i > 0) String.format(java.util.Locale.US, "%.2f", v) else Math.round(v).toString()) + " " + units[i]
    }

    private fun fileName(p: String): String {
        val cut = p.trimEnd('/', '\\')
        val i = Math.max(cut.lastIndexOf('/'), cut.lastIndexOf('\\'))
        return if (i >= 0 && i < cut.length - 1) cut.substring(i + 1) else cut
    }
}
