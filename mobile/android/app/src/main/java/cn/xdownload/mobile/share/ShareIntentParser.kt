package cn.xdownload.mobile.share

import java.io.ByteArrayOutputStream
import java.io.InputStream
import java.net.URLEncoder
import java.security.MessageDigest

/**
 * 纯 Kotlin 分享解析核心（不依赖 Android 框架，JVM 单测直接覆盖）：
 *  - [ShareLinkExtractor]：从 `EXTRA_TEXT` 提取 http/https/ftp/magnet 链接（多行、混排、去重、去尾标点）；
 *  - [TorrentMagnet]：最小 bencode 读取器，取顶层 `info` 字典的**原始字节切片**（不重编码）算 SHA-1，
 *    生成 `magnet:?xt=urn:btih:<40hex>[&dn=<name>]`（主方案 §7.5 / 旧经验“壳侧按 info 算 hash”）；
 *  - [readStreamLimited]：流读取上限保护（种子文件 ≤ 10MB）。
 */

/** 从分享文本中提取可下载链接。 */
object ShareLinkExtractor {
    // 候选串：http/https/ftp 只吃 ASCII URL 字符（避免把后接的中文正文/全角标点吞进链接）；
    // magnet:? 允许未编码的非 ASCII 字符（仅排除空白、引号、尖括号、控制字符与常见全角标点）。scheme 大小写不敏感。
    private val CANDIDATE = Regex(
        """(?:https?|ftp)://[A-Za-z0-9\-._~:/?#\[\]@!$&()*+,;=%]+|magnet:\?[^\s<>"'`\p{Cntrl}，。；：！？、（）【】《》]+""",
        RegexOption.IGNORE_CASE,
    )

    /** 提取并按出现顺序去重；未构成链接的候选（如 http:// 空主机）丢弃。 */
    fun extract(text: String?): List<String> {
        if (text.isNullOrBlank()) return emptyList()
        val out = LinkedHashSet<String>()
        for (match in CANDIDATE.findAll(text)) {
            val start = match.range.first
            if (start > 0) {
                val prev = text[start - 1]
                // 避免从 "abchttp://" / "x://http://" 这类串中间截断出伪链接；中文等非 ASCII 字符后允许直接跟链接。
                if (prev == ':' || prev == '/' || prev == '.' || (prev.isLetterOrDigit() && prev.code < 128)) continue
            }
            val cleaned = trimTrailing(match.value)
            if (isPlausible(cleaned)) out.add(cleaned)
        }
        return out.toList()
    }

    private fun isPlausible(url: String): Boolean {
        val lower = url.lowercase()
        if (lower.startsWith("magnet:")) {
            val q = url.indexOf('?')
            if (q < 0) return false
            // 至少带一个非空 xt 参数才视为可用磁力链接。
            return url.substring(q + 1).split('&').any { it.startsWith("xt=", ignoreCase = true) && it.length > 3 }
        }
        val schemeEnd = lower.indexOf("://")
        if (schemeEnd <= 0) return false
        val rest = url.substring(schemeEnd + 3)
        if (rest.isEmpty()) return false
        val authority = rest.substringBefore('/').substringBefore('?').substringBefore('#')
        return authority.isNotEmpty() && authority.any { it.isLetterOrDigit() }
    }

    private fun trimTrailing(raw: String): String {
        var end = raw.length
        while (end > 0) {
            val ch = raw[end - 1]
            val strip = when (ch) {
                '.', ',', ';', ':', '!', '?', '\'', '"' -> true
                '。', '，', '；', '：', '！', '？', '、', '…' -> true
                ')' -> count(raw, end, ')') > count(raw, end, '(')
                ']' -> count(raw, end, ']') > count(raw, end, '[')
                '}' -> count(raw, end, '}') > count(raw, end, '{')
                else -> false
            }
            if (!strip) break
            end--
        }
        return raw.substring(0, end)
    }

    private fun count(text: String, endExclusive: Int, target: Char): Int {
        var n = 0
        for (i in 0 until endExclusive) if (text[i] == target) n++
        return n
    }
}

/** 种子解析结果：`raw` 为 info 字典原始字节切片（含首尾 d/e），`name` 为可选显示名。 */
data class TorrentInfo(val raw: ByteArray, val name: String?)

/** 最小 bencode 解析器：只做边界/深度校验与跨度扫描，绝不重编码。 */
internal class BencodeReader(private val b: ByteArray) {
    private var pos = 0

    /** 解析顶层字典并返回 info 原始切片；结构非法返回 null。 */
    fun readTorrentInfo(): TorrentInfo? {
        if (b.isEmpty() || b[0] != 'd'.code.toByte()) return null
        pos = 1
        var infoStart = -1
        var infoEnd = -1
        while (true) {
            if (pos >= b.size) return null
            if (b[pos] == 'e'.code.toByte()) {
                pos++
                break
            }
            val key = readString() ?: return null
            if (key == "info") {
                if (infoStart >= 0) return null // 重复键视为非法
                if (pos >= b.size || b[pos] != 'd'.code.toByte()) return null
                infoStart = pos
                infoEnd = skipValue(1) ?: return null
            } else {
                skipValue(1) ?: return null
            }
        }
        if (infoStart < 0 || infoEnd <= infoStart) return null
        return TorrentInfo(raw = b.copyOfRange(infoStart, infoEnd), name = readInfoName(infoStart))
    }

    /** 从 info 字典取 name.utf-8（优先）或 name；不作为失败条件。 */
    private fun readInfoName(infoStart: Int): String? {
        pos = infoStart + 1
        var plain: String? = null
        var utf8: String? = null
        while (pos < b.size && b[pos] != 'e'.code.toByte()) {
            val key = readString() ?: return utf8 ?: plain
            if (key == "name" || key == "name.utf-8") {
                val value = readString() ?: return utf8 ?: plain
                if (key == "name.utf-8") utf8 = value else plain = value
            } else {
                skipValue(1) ?: return utf8 ?: plain
            }
        }
        return utf8 ?: plain
    }

    private fun readString(): String? {
        val span = readStringSpan() ?: return null
        return String(b, span.first, span.last - span.first + 1, Charsets.UTF_8)
    }

    /** 读取 `<len>:<bytes>`，返回 payload 的闭区间索引。 */
    private fun readStringSpan(): IntRange? {
        if (pos >= b.size) return null
        val first = b[pos]
        if (first < '0'.code.toByte() || first > '9'.code.toByte()) return null
        var len = 0
        var digits = 0
        while (pos < b.size && b[pos] in '0'.code.toByte()..'9'.code.toByte()) {
            if (digits >= 9) return null
            len = len * 10 + (b[pos] - '0'.code.toByte())
            digits++
            pos++
        }
        if (pos >= b.size || b[pos] != ':'.code.toByte()) return null
        pos++
        if (len > b.size - pos) return null
        val start = pos
        pos += len
        return start until pos
    }

    /** 跳过一个任意 bencode 值，返回该值结束后的位置；非法返回 null。 */
    private fun skipValue(depth: Int): Int? {
        if (depth > MAX_DEPTH || pos >= b.size) return null
        return when (b[pos]) {
            'i'.code.toByte() -> skipInteger()
            'l'.code.toByte() -> {
                pos++
                skipList(depth)
            }
            'd'.code.toByte() -> {
                pos++
                skipDict(depth)
            }
            else -> readStringSpan()?.let { it.last + 1 }
        }
    }

    private fun skipInteger(): Int? {
        pos++ // 'i'
        val start = pos
        if (pos < b.size && b[pos] == '-'.code.toByte()) pos++
        val digitsStart = pos
        while (pos < b.size && b[pos] in '0'.code.toByte()..'9'.code.toByte()) pos++
        if (pos == digitsStart || pos >= b.size || b[pos] != 'e'.code.toByte()) return null
        if (pos - start > 24) return null
        pos++
        return pos
    }

    private fun skipList(depth: Int): Int? {
        while (true) {
            if (pos >= b.size) return null
            if (b[pos] == 'e'.code.toByte()) {
                pos++
                return pos
            }
            skipValue(depth + 1) ?: return null
        }
    }

    private fun skipDict(depth: Int): Int? {
        while (true) {
            if (pos >= b.size) return null
            if (b[pos] == 'e'.code.toByte()) {
                pos++
                return pos
            }
            readStringSpan() ?: return null
            skipValue(depth + 1) ?: return null
        }
    }

    private companion object {
        const val MAX_DEPTH = 64
    }
}

/** `.torrent` bytes → magnet 链接。 */
object TorrentMagnet {
    const val MAX_TORRENT_BYTES = 10 * 1024 * 1024

    /** 解析失败返回 null（调用方给出提示，不崩溃）。 */
    fun fromBytes(bytes: ByteArray): String? {
        if (bytes.isEmpty() || bytes.size > MAX_TORRENT_BYTES) return null
        return runCatching {
            val info = BencodeReader(bytes).readTorrentInfo() ?: return null
            val hash = sha1Hex(info.raw)
            val name = info.name?.trim().orEmpty()
            val dn = if (name.isNotEmpty() && name != "." && name != "..") "&dn=" + urlEncode(name) else ""
            "magnet:?xt=urn:btih:$hash$dn"
        }.getOrNull()
    }

    internal fun sha1Hex(bytes: ByteArray): String =
        MessageDigest.getInstance("SHA-1").digest(bytes).joinToString("") { "%02x".format(it) }

    internal fun urlEncode(name: String): String =
        URLEncoder.encode(name, "UTF-8").replace("+", "%20")
}

/**
 * 从输入流读取至多 [maxBytes] 字节；超过上限返回 null（调用方按“过大”处理）。
 * 纯 JVM 可测；Android 侧传入 `ContentResolver.openInputStream(uri)` 的结果。
 */
fun readStreamLimited(input: InputStream, maxBytes: Int): ByteArray? {
    if (maxBytes < 0) return null
    val out = ByteArrayOutputStream()
    val buf = ByteArray(8 * 1024)
    var total = 0
    while (true) {
        val n = input.read(buf)
        if (n < 0) break
        if (n == 0) continue
        total += n
        if (total > maxBytes) return null
        out.write(buf, 0, n)
    }
    return out.toByteArray()
}
