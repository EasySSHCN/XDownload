package cn.xdownload.mobile.share

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.ByteArrayInputStream

/**
 * JVM 单测：分享文本 URL 提取 + .torrent 的 info 原始切片 SHA-1 + magnet 生成。
 * 纯 Kotlin（无 Android 依赖）。种子样本的期望 SHA-1 由独立工具（.NET SHA1）预先算出并硬编码。
 */
class SharePayloadParserTest {

    // ---- 文本 URL 提取 ----

    @Test
    fun extractsMultilineUrls() {
        val text = """
            https://example.com/a.zip
            http://example.com/b.bin
            ftp://example.com/dir/c.iso
            magnet:?xt=urn:btih:0123456789abcdef0123456789ABCDEF01234567&dn=name
            https://cdn.example.com/live/index.m3u8?token=abc
        """.trimIndent()
        assertEquals(
            listOf(
                "https://example.com/a.zip",
                "http://example.com/b.bin",
                "ftp://example.com/dir/c.iso",
                "magnet:?xt=urn:btih:0123456789abcdef0123456789ABCDEF01234567&dn=name",
                "https://cdn.example.com/live/index.m3u8?token=abc",
            ),
            ShareLinkExtractor.extract(text),
        )
    }

    @Test
    fun extractsLinksMixedInProseAndTrimsTrailingPunctuation() {
        val text = "下载链接：https://example.com/file.zip，请用浏览器打开；备用(https://example.com/mirror/file.zip)。" +
            "磁力: magnet:?xt=urn:btih:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA&dn=x 末尾 https://example.com/end)."
        assertEquals(
            listOf(
                "https://example.com/file.zip",
                "https://example.com/mirror/file.zip",
                "magnet:?xt=urn:btih:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA&dn=x",
                "https://example.com/end",
            ),
            ShareLinkExtractor.extract(text),
        )
    }

    @Test
    fun deduplicatesAndRejectsNonLinks() {
        assertEquals(
            listOf("https://example.com/again", "ftp://host/x"),
            ShareLinkExtractor.extract(
                "https://example.com/again https://example.com/again ftp://host/x https://example.com/again",
            ),
        )
        assertTrue(ShareLinkExtractor.extract("").isEmpty())
        assertTrue(ShareLinkExtractor.extract(null).isEmpty())
        assertTrue(ShareLinkExtractor.extract("hello world no links here").isEmpty())
        assertTrue(ShareLinkExtractor.extract("http:// https://? ftp:// magnet:? magnet:?dn=x").isEmpty())
        assertTrue(ShareLinkExtractor.extract("abchttp://example.com/x").isEmpty())
    }

    // ---- torrent → magnet（最小 bencode 样本） ----

    private val info = "d4:name8:test.bin6:lengthi100ee"

    @Test
    fun torrentInfoHashMatchesKnownSha1() {
        // info 原始字节：d4:name8:test.bin6:lengthi100ee → SHA1 39aaa931c7702f7e1f826337a1eda907785e67a6
        val torrent = "d8:announce31:http://tracker.example/announce4:info${info}7:comment5:helloe"
        assertEquals(
            "magnet:?xt=urn:btih:39aaa931c7702f7e1f826337a1eda907785e67a6&dn=test.bin",
            TorrentMagnet.fromBytes(torrent.toByteArray(Charsets.UTF_8)),
        )
    }

    @Test
    fun outerDictionaryKeyOrderDoesNotChangeInfoSliceOrHash() {
        // 同一 info 片段：announce 在 info 前 / 在 info 后 / 额外嵌套字典与列表 → 得到同一磁力。
        val before = "d8:announce31:http://tracker.example/announce4:info${info}7:comment5:helloe"
        val after = "d4:info${info}8:announce31:http://tracker.example/announce7:comment5:helloe"
        val nested = "d1:ad4:name12:my movie.mp46:lengthi42ee4:info${info}4:listl1:x1:ye1:z3:abce"

        val expected = "magnet:?xt=urn:btih:39aaa931c7702f7e1f826337a1eda907785e67a6&dn=test.bin"
        assertEquals(expected, TorrentMagnet.fromBytes(before.toByteArray(Charsets.UTF_8)))
        assertEquals(expected, TorrentMagnet.fromBytes(after.toByteArray(Charsets.UTF_8)))
        assertEquals(expected, TorrentMagnet.fromBytes(nested.toByteArray(Charsets.UTF_8)))
    }

    @Test
    fun infoDictionaryKeyOrderChangesHashAsSpecRequires() {
        // info 字典内部键顺序（length 在前）属于被哈希的原始字节：hash 必须随原始字节变化。
        val reordered = "d4:infod6:lengthi100e4:name8:test.bine8:announce31:http://tracker.example/announcee"
        assertEquals(
            "magnet:?xt=urn:btih:869842b5c080b59478479d4589b94257e65cc492&dn=test.bin",
            TorrentMagnet.fromBytes(reordered.toByteArray(Charsets.UTF_8)),
        )
    }

    @Test
    fun utf8DisplayNameIsUrlEncodedAndNameUtf8Wins() {
        // info = d4:name10:电影.mp46:lengthi42ee → SHA1 a7b35527c6705a13c1eefc314f44e00e9b0afe5c
        val utf8Info = "d4:name10:电影.mp46:lengthi42ee"
        val torrent = "d4:info${utf8Info}e"
        assertEquals(
            "magnet:?xt=urn:btih:a7b35527c6705a13c1eefc314f44e00e9b0afe5c&dn=%E7%94%B5%E5%BD%B1.mp4",
            TorrentMagnet.fromBytes(torrent.toByteArray(Charsets.UTF_8)),
        )

        // name.utf-8 优先于 name；空格编码为 %20；info = d4:name5:plain10:name.utf-86:测试e
        val prefInfo = "d4:name5:plain10:name.utf-86:测试e"
        val pref = "d1:ad4:name12:my movie.mp46:lengthi42ee4:info${prefInfo}4:listl1:x1:ye1:z3:abce"
        assertEquals(
            "magnet:?xt=urn:btih:98ca6dd86131e4ea95e23a808a73f463cc5a17bb&dn=%E6%B5%8B%E8%AF%95",
            TorrentMagnet.fromBytes(pref.toByteArray(Charsets.UTF_8)),
        )
        // 空格编码：info = d4:name12:my movie.mp46:lengthi42ee → SHA1 fd09fe1150f920458e663cc14ffe666b5a2d9734
        val spaceInfo = "d4:name12:my movie.mp46:lengthi42ee"
        assertEquals(
            "magnet:?xt=urn:btih:fd09fe1150f920458e663cc14ffe666b5a2d9734&dn=my%20movie.mp4",
            TorrentMagnet.fromBytes("d4:info${spaceInfo}e".toByteArray(Charsets.UTF_8)),
        )
    }

    @Test
    fun malformedTorrentsReturnNullWithoutThrowing() {
        val bad = listOf(
            "",
            "hello",
            "d",
            "de", // 空字典：没有 info
            "d4:infod4:name8:test.bin", // info 字典未闭合 / 截断
            "l4:infoe", // 顶层不是字典
            "d4:infoi123ee", // info 不是字典
            "d4:info${info}4:info${info}e", // 重复 info 键
            "d4:info5:shortee", // info 值长度越界
            "d4:infod4:name8:test.bini100ee", // 缺整数结尾 e / 截断
            "d4:infod4:name99999999999:testee", // 字符串长度越界
            "d8:announce31:http://tracker.example/announce4:infod4:name8:test.bin6:lengthi100e", // 缺结尾
        )
        for (sample in bad) {
            val result = TorrentMagnet.fromBytes(sample.toByteArray(Charsets.UTF_8))
            assertNull("expected null for sample: $sample", result)
        }
        // 超过 10MB 上限直接返回 null（不解析）
        assertNull(TorrentMagnet.fromBytes(ByteArray(TorrentMagnet.MAX_TORRENT_BYTES + 1)))
        // 深层嵌套保护：不崩溃
        val deep = "d4:info" + "l".repeat(100) + "e".repeat(100) + "e"
        assertNull(TorrentMagnet.fromBytes(deep.toByteArray(Charsets.UTF_8)))
    }

    // ---- 流读取上限 ----

    @Test
    fun limitedStreamReadEnforcesMaxBytes() {
        val exact = ByteArray(64) { it.toByte() }
        assertNotNull(readStreamLimited(ByteArrayInputStream(exact), 64))
        assertEquals(64, readStreamLimited(ByteArrayInputStream(exact), 64)!!.size)
        assertNull(readStreamLimited(ByteArrayInputStream(exact), 63))
        assertEquals(0, readStreamLimited(ByteArrayInputStream(ByteArray(0)), 0)!!.size)
        assertNull(readStreamLimited(ByteArrayInputStream(ByteArray(1)), 0))
    }
}
