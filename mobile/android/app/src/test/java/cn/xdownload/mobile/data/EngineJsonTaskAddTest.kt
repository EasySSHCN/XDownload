package cn.xdownload.mobile.data

import cn.xdownload.mobile.contract.ChecksumAlgo
import cn.xdownload.mobile.contract.ChecksumSpec
import cn.xdownload.mobile.contract.ConflictPolicy
import cn.xdownload.mobile.contract.TaskAddOptions
import cn.xdownload.mobile.contract.TaskKind
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Test

class EngineJsonTaskAddTest {

    @Test
    fun minimalTaskAddHasOnlyUrlEntries() {
        val map = EngineJson.taskAddParamsMap(listOf("https://example.test/a.bin"), null, null)
        assertEquals(setOf("urls"), map.keys)
        @Suppress("UNCHECKED_CAST")
        val urls = map["urls"] as List<Map<String, Any?>>
        assertEquals(1, urls.size)
        assertEquals("https://example.test/a.bin", urls[0]["url"])
        assertFalse(urls[0].containsKey("kind"))
        assertFalse(map.containsKey("options"))
    }

    @Test
    fun forcedHlsWritesKindOnEveryUrl() {
        val map = EngineJson.taskAddParamsMap(
            listOf("https://example.test/playlist", "https://example.test/other.m3u8"),
            null,
            TaskKind.HLS,
        )
        @Suppress("UNCHECKED_CAST")
        val urls = map["urls"] as List<Map<String, Any?>>
        assertEquals(2, urls.size)
        assertEquals("hls", urls[0]["kind"])
        assertEquals("hls", urls[1]["kind"])
        assertEquals(listOf("url", "kind"), urls[0].keys.toList())
    }

    @Test
    fun checksumAndExistingOptionsSerializeWithV1FieldNames() {
        val expected = "4dd90da9d988d39aaf1a23d2f73bfbf435f09abdb4aaf197f2d4e339b163d5f4"
        val options = TaskAddOptions(
            targetRef = "private",
            relDir = "XDownload",
            headersRef = "hdr-ref",
            proxyRef = "proxy-ref",
            checksum = ChecksumSpec(ChecksumAlgo.SHA256, expected),
            conflict = ConflictPolicy.RENAME,
            startPaused = true,
            connections = 2L,
        )
        val map = EngineJson.taskAddParamsMap(listOf("https://example.test/f.bin"), options, null)
        assertEquals(setOf("urls", "options"), map.keys)
        @Suppress("UNCHECKED_CAST")
        val urls = map["urls"] as List<Map<String, Any?>>
        assertFalse(urls[0].containsKey("kind"))
        @Suppress("UNCHECKED_CAST")
        val opt = map["options"] as Map<String, Any?>
        assertEquals(
            setOf(
                "targetRef", "relDir", "headersRef", "proxyRef", "checksum",
                "conflict", "startPaused", "connections",
            ),
            opt.keys,
        )
        assertEquals("private", opt["targetRef"])
        assertEquals("XDownload", opt["relDir"])
        assertEquals("hdr-ref", opt["headersRef"])
        assertEquals("proxy-ref", opt["proxyRef"])
        assertEquals("rename", opt["conflict"])
        assertEquals(true, opt["startPaused"])
        assertEquals(2L, opt["connections"])
        @Suppress("UNCHECKED_CAST")
        val cs = opt["checksum"] as Map<String, Any?>
        assertEquals(setOf("algo", "expected"), cs.keys)
        assertEquals("sha256", cs["algo"])
        assertEquals(expected, cs["expected"])
    }

    @Test
    fun checksumOnlyOptionsOmitAbsentKeys() {
        val options = TaskAddOptions(checksum = ChecksumSpec(ChecksumAlgo.MD5, "84d6b5ae8301db0972b745e40bbe3298"))
        val map = EngineJson.taskAddParamsMap(listOf("https://example.test/f.bin"), options, null)
        @Suppress("UNCHECKED_CAST")
        val opt = map["options"] as Map<String, Any?>
        assertEquals(setOf("checksum"), opt.keys)
        @Suppress("UNCHECKED_CAST")
        val cs = opt["checksum"] as Map<String, Any?>
        assertEquals("md5", cs["algo"])
    }
}
