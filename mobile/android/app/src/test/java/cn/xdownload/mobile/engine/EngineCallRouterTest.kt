package cn.xdownload.mobile.engine

import cn.xdownload.mobile.data.EngineException
import cn.xdownload.mobile.data.EngineJson
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * W-13 v2 信封路由单测（2026-12-22，BT 真机 FAIL 根因修复）：
 * 覆盖 v1 方法走旧路 / v2 方法走信封 / 未知方法 fail-closed 三类分支，
 * 以及 v=2 请求信封与响应信封的构造/解析形状。
 * JVM 单测使用真实 org.json（build.gradle.kts testImplementation org.json:json）。
 */
class EngineCallRouterTest {

    private fun envelope(method: String, params: String): String =
        EngineCallRouter.buildEnvelope(method, params, "xd-1")

    // ---- v1 方法保持两参不动（不翻转既有行为）----

    @Test
    fun `v1-only methods stay on two-arg path`() {
        assertFalse(EngineCallRouter.needsV2("engine.start", "{}"))
        assertFalse(EngineCallRouter.needsV2("engine.info", "{}"))
        assertFalse(EngineCallRouter.needsV2("task.list", "{}"))
        assertFalse(EngineCallRouter.needsV2("settings.get", "{}"))
        assertFalse(EngineCallRouter.needsV2("settings.patch", "{}"))
        assertFalse(EngineCallRouter.needsV2("queue.stats", "{}"))
        assertFalse(EngineCallRouter.needsV2("events.resync", "{}"))
    }

    @Test
    fun `task add http and hls stay v1`() {
        assertFalse(EngineCallRouter.needsV2("task.add", """{"urls":[{"url":"https://a/f.mp4"}]}"""))
        assertFalse(
            EngineCallRouter.needsV2(
                "task.add",
                """{"urls":[{"url":"https://a/index.m3u8","kind":"hls"}]}""",
            ),
        )
        // kind 省略由引擎推导；http URL 即便显式 http kind 也保持 v1
        assertFalse(
            EngineCallRouter.needsV2(
                "task.add",
                """{"urls":[{"url":"https://a/f.mp4","kind":"http"}]}""",
            ),
        )
    }

    @Test
    fun `task action pause resume remove stay v1`() {
        assertFalse(EngineCallRouter.needsV2("task.action", """{"ids":["t1"],"action":"pause"}"""))
        assertFalse(EngineCallRouter.needsV2("task.action", """{"ids":["t1"],"action":"resume"}"""))
        assertFalse(EngineCallRouter.needsV2("task.action", """{"ids":["t1"],"action":"remove"}"""))
    }

    @Test
    fun `task get without include stays v1`() {
        assertFalse(EngineCallRouter.needsV2("task.get", """{"id":"t1"}"""))
        assertFalse(EngineCallRouter.needsV2("task.get", """{"id":"t1","include":null}"""))
    }

    // ---- v2-only 方法走信封 ----

    @Test
    fun `v2-only methods route to envelope`() {
        assertTrue(EngineCallRouter.needsV2("task.selectFiles", """{"id":"t1","index":[0,1]}"""))
        assertTrue(EngineCallRouter.needsV2("task.update", """{"id":"t1","patch":{"limitBps":1024}}"""))
        assertTrue(EngineCallRouter.needsV2("task.reorder", """{"order":["a","b"]}"""))
        assertTrue(EngineCallRouter.needsV2("url.probe", """{"url":"https://a/f.mp4"}"""))
    }

    @Test
    fun `task add bt magnet ftp routes to envelope`() {
        // 显式 kind
        assertTrue(EngineCallRouter.needsV2("task.add", """{"urls":[{"url":"magnet:?xt=urn:btih:abc","kind":"magnet"}]}"""))
        assertTrue(EngineCallRouter.needsV2("task.add", """{"urls":[{"url":"magnet:?xt=urn:btih:abc","kind":"bt"}]}"""))
        assertTrue(EngineCallRouter.needsV2("task.add", """{"urls":[{"url":"ftp://h/f","kind":"ftp"}]}"""))
        // kind 省略，URL 前缀判定（v2 TaskAddParams：bt/magnet 仅接受 magnet: URI）
        assertTrue(EngineCallRouter.needsV2("task.add", """{"urls":[{"url":"magnet:?xt=urn:btih:abc"}]}"""))
        assertTrue(EngineCallRouter.needsV2("task.add", """{"urls":[{"url":"FTP://H/F"}]}"""))
        // 混合列表：任一条目命中即整单走 v2（v2 引擎按 kind/URL 逐条校验）
        assertTrue(
            EngineCallRouter.needsV2(
                "task.add",
                """{"urls":[{"url":"https://a/f.mp4"},{"url":"magnet:?xt=urn:btih:abc"}]}""",
            ),
        )
    }

    @Test
    fun `task get with include routes to envelope`() {
        assertTrue(EngineCallRouter.needsV2("task.get", """{"id":"t1","include":["trackers"]}"""))
        assertTrue(
            EngineCallRouter.needsV2("task.get", """{"id":"t1","include":["connections","files"]}"""),
        )
    }

    @Test
    fun `task action retry and retrigger publish route to envelope`() {
        assertTrue(EngineCallRouter.needsV2("task.action", """{"ids":["t1"],"action":"retry"}"""))
        assertTrue(
            EngineCallRouter.needsV2("task.action", """{"ids":["t1"],"action":"retrigger_publish"}"""),
        )
    }

    // ---- 未知方法 fail-closed（壳层不擅自升级，交引擎 v1 校验拒绝）----

    @Test
    fun `unknown method stays v1 fail-closed`() {
        assertFalse(EngineCallRouter.needsV2("foo.bar", "{}"))
        assertFalse(EngineCallRouter.needsV2("task.hack", """{"ids":["t1"],"action":"retry"}"""))
    }

    @Test
    fun `malformed params fail closed to v1`() {
        assertFalse(EngineCallRouter.needsV2("task.add", "not-json"))
        assertFalse(EngineCallRouter.needsV2("task.get", "[1,2,3]"))
        assertFalse(EngineCallRouter.needsV2("task.add", null))
        // v2-only 方法不存在 v1 分支：即使 params 畸形仍路由 v2，由引擎 v2 校验拒绝（fail-closed 不降级）。
        assertTrue(EngineCallRouter.needsV2("url.probe", ""))
        assertFalse(EngineCallRouter.needsV2("task.add", """{"urls":"not-an-array"}"""))
    }

    // ---- v=2 请求信封构造 ----

    @Test
    fun `envelope shape is v2 id method params`() {
        val env = envelope("task.add", """{"urls":[{"url":"magnet:?xt=urn:btih:abc"}]}""")
        val obj = JSONObject(env)
        assertEquals(2, obj.getInt("v"))
        assertEquals("xd-1", obj.getString("id"))
        assertEquals("task.add", obj.getString("method"))
        assertEquals(
            "magnet:?xt=urn:btih:abc",
            obj.getJSONObject("params").getJSONArray("urls").getJSONObject(0).getString("url"),
        )
    }

    @Test
    fun `envelope keeps empty params as object`() {
        val obj = JSONObject(envelope("task.update", "{}"))
        assertTrue(obj.getJSONObject("params").length() == 0)
    }

    // ---- v=2 响应信封解析（EngineJson.parseResponse 的 v2 分支）----

    @Test
    fun `v2 response with result parses as success`() {
        val raw = """{"v":2,"id":"xd-1","result":{"tasks":[{"id":"t1","state":"waiting"}]}}"""
        val result = EngineJson.parseResponse(raw)
        assertEquals("t1", result.getJSONArray("tasks").getJSONObject(0).getString("id"))
    }

    @Test
    fun `v2 response with error throws EngineException`() {
        val raw = """{"v":2,"id":"xd-1","error":{"code":"E_UNSUPPORTED","retryable":false,"detail":"x"}}"""
        try {
            EngineJson.parseResponse(raw)
            throw AssertionError("expected EngineException")
        } catch (e: EngineException) {
            assertEquals("E_UNSUPPORTED", e.error.code.wire)
            assertFalse(e.error.retryable)
        }
    }

    @Test
    fun `v2 envelope missing both result and error is bad response`() {
        try {
            EngineJson.parseResponse("""{"v":2,"id":"xd-1"}""")
            throw AssertionError("expected EngineException")
        } catch (e: EngineException) {
            assertEquals("E_BAD_RESPONSE", e.error.code.wire)
        }
    }

    @Test
    fun `v1 response parsing is unchanged`() {
        val result = EngineJson.parseResponse(
            """{"v":1,"ok":true,"result":{"rev":3}}""",
        )
        assertEquals(3, result.getInt("rev"))
        try {
            EngineJson.parseResponse(
                """{"v":1,"ok":false,"error":{"code":"E_NOT_FOUND","retryable":false}}""",
            )
            throw AssertionError("expected EngineException")
        } catch (e: EngineException) {
            assertEquals("E_NOT_FOUND", e.error.code.wire)
        }
    }

    @Test
    fun `v2 error retryable defaults from wire when absent`() {
        val raw = """{"v":2,"error":{"code":"E_PROBE_FAILED"}}"""
        try {
            EngineJson.parseResponse(raw)
            throw AssertionError("expected EngineException")
        } catch (e: EngineException) {
            assertTrue(e.error.retryable)
        }
    }
}
