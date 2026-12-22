package cn.xdownload.mobile.data

import cn.xdownload.mobile.contract.ConnectionState
import cn.xdownload.mobile.contract.ErrorCode
import cn.xdownload.mobile.contract.ProbeKind
import cn.xdownload.mobile.contract.RequestMethod
import cn.xdownload.mobile.contract.TaskAction
import cn.xdownload.mobile.contract.UrlProbeParams
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * W-13 schema v2 S4：契约模型同步与 v2 JSON 构造的单测（JVM 纯函数，
 * 不触碰 org.json 运行时 —— 参见 EngineJsonTaskAddTest 的同一口径）。
 */
class EngineJsonV2Test {

    // ---- v2 枚举同步（errors.v2.json 20 码 / RequestMethod 15 方法 / TaskAction retry）----

    @Test
    fun `v2 error codes synced with defaults`() {
        assertEquals(20, ErrorCode.values().size)
        val checksum = ErrorCode.E_CHECKSUM_MISMATCH
        assertEquals("E_CHECKSUM_MISMATCH", checksum.wire)
        assertFalse(checksum.defaultRetryable)
        val probe = ErrorCode.E_PROBE_FAILED
        assertEquals("E_PROBE_FAILED", probe.wire)
        assertTrue(probe.defaultRetryable)
        assertEquals(ErrorCode.E_CHECKSUM_MISMATCH, ErrorCode.fromWire("E_CHECKSUM_MISMATCH"))
        assertEquals(ErrorCode.E_PROBE_FAILED, ErrorCode.fromWire("E_PROBE_FAILED"))
    }

    @Test
    fun `v2 request methods synced`() {
        assertEquals(15, RequestMethod.values().size)
        assertEquals("task.selectFiles", RequestMethod.TASK_SELECT_FILES.wire)
        assertEquals("task.update", RequestMethod.TASK_UPDATE.wire)
        assertEquals("task.reorder", RequestMethod.TASK_REORDER.wire)
        assertEquals("url.probe", RequestMethod.URL_PROBE.wire)
    }

    @Test
    fun `v2 task action retry synced`() {
        assertEquals("retry", TaskAction.RETRY.wire)
        assertEquals(TaskAction.RETRY, TaskAction.fromWire("retry"))
    }

    @Test
    fun `v2 task action retrigger_publish synced`() {
        assertEquals("retrigger_publish", TaskAction.RE_TRIGGER_PUBLISH.wire)
        assertEquals(TaskAction.RE_TRIGGER_PUBLISH, TaskAction.fromWire("retrigger_publish"))
    }

    @Test
    fun `connection state enum matches v2 closed set`() {
        assertEquals(
            listOf("connecting", "active", "idle", "error"),
            ConnectionState.values().map { it.wire },
        )
    }

    @Test
    fun `probe kind enum matches v2 closed set`() {
        assertEquals(
            listOf("http", "hls", "unknown"),
            ProbeKind.values().map { it.wire },
        )
    }

    // ---- url.probe / task.get 参数构造 ----

    @Test
    fun `urlProbeParamsMap minimal`() {
        val map = EngineJson.urlProbeParamsMap(UrlProbeParams(url = "http://example.com/a.m3u8"))
        assertEquals(
            linkedMapOf<String, Any?>("url" to "http://example.com/a.m3u8"),
            map,
        )
    }

    @Test
    fun `urlProbeParamsMap passes refs through unresolved`() {
        val map = EngineJson.urlProbeParamsMap(
            UrlProbeParams(url = "https://example.com/v.bin", headersRef = "sec:hdr1", proxyRef = "sec:px1"),
        )
        assertEquals(3, map.size)
        assertEquals("sec:hdr1", map["headersRef"])
        assertEquals("sec:px1", map["proxyRef"])
    }

    @Test
    fun `taskGetDetailParamsMap summary only when include absent`() {
        val map = EngineJson.taskGetDetailParamsMap("task-1", null)
        assertEquals(linkedMapOf<String, Any?>("id" to "task-1"), map)
        assertTrue(EngineJson.taskGetDetailParamsMap("task-1", emptyList()).containsKey("id"))
        assertNull(EngineJson.taskGetDetailParamsMap("task-1", emptyList())["include"])
    }

    @Test
    fun `taskGetDetailParamsMap include connections`() {
        val map = EngineJson.taskGetDetailParamsMap("task-1", listOf("connections"))
        assertEquals(listOf("connections"), map["include"])
    }

    // ---- 推进令③：TrackerState 闭集与 TrackerEntry 解析（include=trackers 聚合观测面）----

    @Test
    fun `tracker state closed set matches v2 schema`() {
        assertEquals(
            setOf("idle", "working", "error", "disabled"),
            EngineJson.TRACKER_STATES,
        )
    }
}
