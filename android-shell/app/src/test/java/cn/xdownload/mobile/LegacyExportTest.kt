package cn.xdownload.mobile

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * W-19 导出构造器单测（纯 JVM）：白名单/敏感键排除/枚举校验/URL 校验/manifest 结构。
 * 依据 w19-execution-plan.md §8 验证清单 ①②（导出对象键集合 = 白名单；敏感键注入仍整批 E_SENSITIVE）。
 */
class LegacyExportTest {

    private fun baseOptions(tasksJson: String, extra: String = ""): String {
        return """{"schema":"xdownload-legacy-export@1","exportedAt":1767225600,
            "appVersion":"1.4.21","platform":"android","mode":"local",
            "settings":{"downloadDir":"downloads","maxConcurrent":3},
            "tasks":$tasksJson$extra}""".replace("\n", " ")
    }

    // ---- 白名单 / schema ----

    @Test
    fun `ok path builds whitelisted tasks and manifest`() {
        val tasks = """[{"kind":"https","urls":["https://example.com/a.zip"],
            "name":"a.zip","status":"completed","totalBytes":100,"completedBytes":100,
            "sha256":"${"a".repeat(64)}","createdAt":1767000000}]"""
        val r = LegacyExport.buildExport(baseOptions(tasks), emptyList())
        assertTrue(r is LegacyExport.BuildResult.Ok)
        r as LegacyExport.BuildResult.Ok
        val m = LegacyExport.parseJson(r.tasksJson) as Map<*, *>
        assertEquals(LegacyExport.SCHEMA_TASKS, m["schema"])
        val tasks0 = (m["tasks"] as List<*>)[0] as Map<*, *>
        // 键集合 = 白名单（重建后仅出现提供过的键）
        assertTrue(tasks0.keys.all { LegacyExport.normKey(it.toString()) in
            LegacyExport.TASK_FIELDS.map { LegacyExport.normKey(it) }.toSet() })
        assertFalse(tasks0.containsKey("id"))
        assertFalse(tasks0.containsKey("headers"))
        val mv = LegacyExport.parseJson(r.manifestJson) as Map<*, *>
        assertEquals(LegacyExport.SCHEMA_MANIFEST, mv["schema"])
        assertTrue(mv.containsKey("files"))
        assertTrue(mv.containsKey("warnings"))
        assertTrue(mv.containsKey("complete"))
    }

    @Test
    fun `unknown top key rejected`() {
        val tasks = """[]"""
        val r = LegacyExport.buildExport(baseOptions(tasks, extra = ""","bogus":1"""), emptyList())
        assertTrue(r is LegacyExport.BuildResult.Fail)
        assertEquals(LegacyExport.E_SCHEMA, (r as LegacyExport.BuildResult.Fail).code)
    }

    /** W-19 r4 回归（CH-A r3 复验实证）：空任务（tasks:[]）必须 Ok 落盘——
     *  tasks.json 七键结构 + tasks=[] + manifest complete:true，warnings 不含 no-tasks-exported
     *  （0 输入 0 输出是正常全新安装场景，不是告警）。壳端绝不早退。 */
    @Test
    fun `empty tasks array exports ok with zero tasks`() {
        val r = LegacyExport.buildExport(baseOptions("[]"), emptyList())
        assertTrue(r is LegacyExport.BuildResult.Ok)
        r as LegacyExport.BuildResult.Ok
        val m = LegacyExport.parseJson(r.tasksJson) as Map<*, *>
        assertEquals(LegacyExport.SCHEMA_TASKS, m["schema"])
        assertTrue(m.containsKey("tasks"))
        assertEquals(0, (m["tasks"] as List<*>).size)
        val mv = LegacyExport.parseJson(r.manifestJson) as Map<*, *>
        assertEquals(LegacyExport.SCHEMA_MANIFEST, mv["schema"])
        assertEquals(true, mv["complete"])
        val ws = mv["warnings"] as List<*>
        assertFalse(ws.contains("no-tasks-exported"))
    }

    /** r2 修正回归：可选透传键 files[] / gatewayHost 允许出现在 optionsJson（壳端消费），
     *  但 tasks.json 重建不得包含它们。 */
    @Test
    fun `optional passthrough keys accepted and excluded from tasks json`() {
        val tasks = """[{"kind":"https","urls":["https://e.com/a.zip"],"name":"a.zip",
            "status":"completed","totalBytes":100,"completedBytes":100}]"""
        val options = baseOptions(tasks,
            extra = ""","files":[{"out":"a.zip","source":"/data/local/a.zip"}],"gatewayHost":"gw.example.com"""")
        val r = LegacyExport.buildExport(options, emptyList())
        assertTrue(r is LegacyExport.BuildResult.Ok)
        r as LegacyExport.BuildResult.Ok
        val m = LegacyExport.parseJson(r.tasksJson) as Map<*, *>
        assertFalse(m.containsKey("files"))
        assertFalse(m.containsKey("gatewayHost"))
        val mv = LegacyExport.parseJson(r.manifestJson) as Map<*, *>
        assertEquals("gw.example.com", mv["gatewayHost"])
    }

    @Test
    fun `unknown task key rejected`() {
        val tasks = """[{"kind":"https","urls":["https://e.com/a"],"name":"a",
            "status":"paused","totalBytes":0,"completedBytes":0,"id":"x"}]"""
        val r = LegacyExport.buildExport(baseOptions(tasks), emptyList())
        assertTrue(r is LegacyExport.BuildResult.Fail)
        assertEquals(LegacyExport.E_SCHEMA, (r as LegacyExport.BuildResult.Fail).code)
    }

    @Test
    fun `settings unknown key rejected and maxConcurrent range enforced`() {
        val tasks = """[]"""
        assertTrue(LegacyExport.buildExport(baseOptions(tasks).replace("\"maxConcurrent\":3", "\"proxy_ref\":\"x\""), emptyList())
            is LegacyExport.BuildResult.Fail)
        assertTrue(LegacyExport.buildExport(baseOptions(tasks).replace("\"maxConcurrent\":3", "\"maxConcurrent\":65"), emptyList())
            is LegacyExport.BuildResult.Fail)
    }

    // ---- 敏感键整批排除（W-14 口径） ----

    @Test
    fun `sensitive key injection rejected as batch`() {
        val tasks = """[{"kind":"https","urls":["https://e.com/a"],"name":"a",
            "status":"paused","totalBytes":0,"completedBytes":0,"headers":{"Cookie":"x"}}]"""
        val r = LegacyExport.buildExport(baseOptions(tasks), emptyList())
        assertTrue(r is LegacyExport.BuildResult.Fail)
        assertEquals(LegacyExport.E_SENSITIVE, (r as LegacyExport.BuildResult.Fail).code)
    }

    @Test
    fun `sensitive key variants hit by normalization`() {
        // gateway_token / rpctoken / PROXY-USER / api.key 均命中
        assertTrue(LegacyExport.isSensitiveKey(LegacyExport.normKey("gateway_token")))
        assertTrue(LegacyExport.isSensitiveKey(LegacyExport.normKey("RPC-TOKEN")))
        assertTrue(LegacyExport.isSensitiveKey(LegacyExport.normKey("proxy.user")))
        assertTrue(LegacyExport.isSensitiveKey(LegacyExport.normKey("api.key")))
        assertFalse(LegacyExport.isSensitiveKey(LegacyExport.normKey("savePathHint")))
        assertFalse(LegacyExport.isSensitiveKey(LegacyExport.normKey("downloadDir")))
    }

    // ---- 枚举 / 数值 / URL 校验 ----

    @Test
    fun `enum bounds enforced`() {
        val badKind = baseOptions("""[{"kind":"ftp","urls":["ftp://e/a"],"name":"a",
            "status":"paused","totalBytes":0,"completedBytes":0}]""")
        assertTrue(LegacyExport.buildExport(badKind, emptyList()) is LegacyExport.BuildResult.Fail)
        val badStatus = baseOptions("""[{"kind":"https","urls":["https://e/a"],"name":"a",
            "status":"merging","totalBytes":0,"completedBytes":0}]""")
        assertTrue(LegacyExport.buildExport(badStatus, emptyList()) is LegacyExport.BuildResult.Fail)
    }

    @Test
    fun `completed greater than total rejected`() {
        val t = baseOptions("""[{"kind":"https","urls":["https://e/a"],"name":"a",
            "status":"downloading","totalBytes":10,"completedBytes":11}]""")
        assertTrue(LegacyExport.buildExport(t, emptyList()) is LegacyExport.BuildResult.Fail)
    }

    @Test
    fun `bad sha256 rejected`() {
        val t = baseOptions("""[{"kind":"https","urls":["https://e/a"],"name":"a",
            "status":"completed","totalBytes":0,"completedBytes":0,"sha256":"zz"}]""")
        assertTrue(LegacyExport.buildExport(t, emptyList()) is LegacyExport.BuildResult.Fail)
    }

    @Test
    fun `url validation`() {
        assertTrue(LegacyExport.isValidTaskUrl("https", "https://e.com/a.zip"))
        assertTrue(LegacyExport.isValidTaskUrl("magnet", "magnet:?xt=urn:btih:abc"))
        assertFalse(LegacyExport.isValidTaskUrl("magnet", "http://e.com/a"))
        assertFalse(LegacyExport.isValidTaskUrl("http", "notaurl"))
        // userinfo / 敏感 query → 条目级 fail（url-sensitive）
        assertFalse(LegacyExport.isValidTaskUrl("https", "https://user:pass@e.com/a"))
        assertFalse(LegacyExport.isValidTaskUrl("https", "https://e.com/a?token=secret"))
        assertTrue(LegacyExport.isValidTaskUrl("https", "https://e.com/a?name=x"))
    }

    @Test
    fun `url-sensitive entry warned not silently dropped`() {
        val tasks = """[{"kind":"https","urls":["https://e.com/a?token=1"],"name":"a",
            "status":"paused","totalBytes":0,"completedBytes":0},
            {"kind":"https","urls":["https://e.com/b"],"name":"b",
            "status":"paused","totalBytes":0,"completedBytes":0}]"""
        val r = LegacyExport.buildExport(baseOptions(tasks), emptyList())
        assertTrue(r is LegacyExport.BuildResult.Ok)
        r as LegacyExport.BuildResult.Ok
        val m = LegacyExport.parseJson(r.tasksJson) as Map<*, *>
        assertEquals(1, (m["tasks"] as List<*>).size)
        assertTrue(r.warnings.any { it.contains("url-sensitive") })
    }

    // ---- manifest / 工具 ----

    @Test
    fun `manifest hostOnly strips token and path`() {
        assertEquals("gw.xdownload.cn", LegacyExport.hostOnly("https://user:tok@gw.xdownload.cn/gw/ui/?token=zz"))
        assertEquals("gw.xdownload.cn", LegacyExport.hostOnly("http://gw.xdownload.cn/gw/"))
        assertEquals("", LegacyExport.hostOnly("not a url"))
    }

    @Test
    fun `buildManifest emits schema files warnings complete`() {
        val r = LegacyExport.buildManifest(
            baseOptions("[]"),
            listOf(mapOf("path" to "files/a.zip", "size" to 3L, "sha256" to "b".repeat(64), "taskIndex" to 0L)),
            listOf("files[0] note"),
        )
        assertTrue(r is LegacyExport.BuildResult.Ok)
        r as LegacyExport.BuildResult.Ok
        val m = LegacyExport.parseJson(r.manifestJson) as Map<*, *>
        assertEquals(LegacyExport.SCHEMA_MANIFEST, m["schema"])
        assertEquals(1, (m["files"] as List<*>).size)
        assertEquals(true, m["complete"])
    }

    @Test
    fun `rel segment sanitize`() {
        assertEquals("a.zip", LegacyExport.sanitizeRelSegment("/x/../a.zip"))
        assertNull(LegacyExport.sanitizeRelSegment(".."))
        assertNull(LegacyExport.sanitizeRelSegment("  "))
        assertEquals("a_b", LegacyExport.sanitizeRelSegment("a\r\nb"))
    }

    @Test
    fun `parse json rejects malformed`() {
        var threw = false
        try { LegacyExport.parseJson("{\"a\":}") } catch (_: LegacyExport.MalformedJsonException) { threw = true }
        assertTrue(threw)
        assertNull(LegacyExport.scanSensitiveKeys(mapOf("ok" to listOf(mapOf("safe" to 1)))))
        assertEquals("headers", LegacyExport.scanSensitiveKeys(mapOf("tasks" to listOf(mapOf("Hea-ders" to "x")))))
    }
}
