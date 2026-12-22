package cn.xdownload.mobile.engine

import java.io.ByteArrayOutputStream
import java.nio.ByteBuffer
import java.nio.charset.CharacterCodingException
import java.nio.charset.CodingErrorAction

/**
 * Pure (Android-framework-free) SAF target parsing and path rules used by AndroidHostOps.
 *
 * targetRef grammar: "saf:content://<authority>/tree/<percent-encoded tree document id>".
 * The tree URI is the one returned by ACTION_OPEN_DOCUMENT_TREE and persisted by the debug
 * picker (`filesDir/saf-tree.txt`). Its decoded tree document id (e.g. "primary:Download/XDownload")
 * is the root under which relative paths are resolved.
 */

/** Negative codes shared with libxdhost.so (see native/xdhost_jni.cpp HostOpenWrite switch). */
internal object HostErr {
    const val GENERIC = -1
    const val PERMISSION = -2
    const val UNSUPPORTED = -3
    const val INVALID = -4
}

internal enum class HostTargetKind { MEDIASTORE_DOWNLOADS, SAF_TREE, PRIVATE, UNSUPPORTED }

/** targetRef prefix dispatch kept pure so JVM tests can pin the switch table. */
internal object HostTargetRouting {
    const val SAF_PREFIX = "saf:"

    fun classify(targetRef: String): HostTargetKind = when {
        targetRef == AndroidHostOps.TARGET_MEDIASORE_DOWNLOADS -> HostTargetKind.MEDIASTORE_DOWNLOADS
        targetRef == AndroidHostOps.TARGET_PRIVATE -> HostTargetKind.PRIVATE
        targetRef.startsWith(SAF_PREFIX) -> HostTargetKind.SAF_TREE
        else -> HostTargetKind.UNSUPPORTED
    }
}

internal sealed class SafParseResult {
    data class Ok(val target: SafTarget) : SafParseResult()
    data class Err(val code: Int, val reason: String) : SafParseResult()
}

internal data class SafTarget(
    val treeUri: String,
    val authority: String,
    val treeDocumentId: String,
) {
    companion object {
        private const val PREFIX = HostTargetRouting.SAF_PREFIX
        private const val SCHEME = "content://"
        private val AUTHORITY_RE = Regex("[A-Za-z0-9._-]+")

        /** Parses a `saf:` targetRef. Invalid input maps to [HostErr.INVALID] (JNI -4 -> E_INVALID). */
        fun parse(targetRef: String): SafParseResult {
            if (!targetRef.startsWith(PREFIX)) {
                return SafParseResult.Err(HostErr.INVALID, "missing_saf_prefix")
            }
            val raw = targetRef.substring(PREFIX.length)
            if (raw.isEmpty()) {
                return SafParseResult.Err(HostErr.INVALID, "empty_saf_target")
            }
            if (raw.any { it.code <= 0x20 || it.code == 0x7f }) {
                return SafParseResult.Err(HostErr.INVALID, "whitespace_or_control")
            }
            if (!raw.startsWith(SCHEME)) {
                return SafParseResult.Err(HostErr.INVALID, "not_content_uri")
            }
            if (raw.contains('?') || raw.contains('#')) {
                return SafParseResult.Err(HostErr.INVALID, "query_or_fragment")
            }
            val rest = raw.substring(SCHEME.length)
            val slash = rest.indexOf('/')
            if (slash <= 0) {
                return SafParseResult.Err(HostErr.INVALID, "missing_authority_or_path")
            }
            val authority = rest.substring(0, slash)
            if (!AUTHORITY_RE.matches(authority)) {
                return SafParseResult.Err(HostErr.INVALID, "bad_authority")
            }
            val path = rest.substring(slash)
            if (!path.startsWith("/tree/")) {
                return SafParseResult.Err(HostErr.INVALID, "missing_tree_segment")
            }
            val afterTree = path.substring("/tree/".length)
            // OpenDocumentTree yields /tree/<docId>; reject suffixes (e.g. /document/<id>) and empty ids.
            if (afterTree.isEmpty() || afterTree.contains('/')) {
                return SafParseResult.Err(HostErr.INVALID, "unexpected_tree_suffix")
            }
            val decoded = SafUris.percentDecode(afterTree)
                ?: return SafParseResult.Err(HostErr.INVALID, "bad_percent_encoding")
            if (decoded.isEmpty()) {
                return SafParseResult.Err(HostErr.INVALID, "empty_tree_document_id")
            }
            if (decoded.any { it.code < 0x20 || it.code == 0x7f }) {
                return SafParseResult.Err(HostErr.INVALID, "control_in_tree_document_id")
            }
            return SafParseResult.Ok(
                SafTarget(
                    treeUri = SafUris.treeUri(authority, decoded),
                    authority = authority,
                    treeDocumentId = decoded,
                ),
            )
        }
    }
}

/** Pure URI construction for SAF tree/document URIs (matches DocumentsContract path layout). */
internal object SafUris {
    private const val HEX = "0123456789ABCDEF"

    fun percentEncode(value: String): String {
        val sb = StringBuilder(value.length + 16)
        for (b in value.toByteArray(Charsets.UTF_8)) {
            val c = b.toInt() and 0xFF
            val unreserved = (c in 'A'.code..'Z'.code) || (c in 'a'.code..'z'.code) ||
                (c in '0'.code..'9'.code) || c == '-'.code || c == '_'.code || c == '.'.code || c == '~'.code
            if (unreserved) {
                sb.append(c.toChar())
            } else {
                sb.append('%')
                sb.append(HEX[(c shr 4) and 0xF])
                sb.append(HEX[c and 0xF])
            }
        }
        return sb.toString()
    }

    /** Strict percent-decoding: every '%' needs two hex digits, bytes must be valid UTF-8. */
    fun percentDecode(value: String): String? {
        val out = ByteArrayOutputStream(value.length)
        var i = 0
        while (i < value.length) {
            val ch = value[i]
            if (ch == '%') {
                if (i + 2 >= value.length) return null
                val hi = hexValue(value[i + 1])
                val lo = hexValue(value[i + 2])
                if (hi < 0 || lo < 0) return null
                out.write((hi shl 4) or lo)
                i += 3
            } else {
                if (ch.code > 0x7E) return null
                out.write(ch.code)
                i += 1
            }
        }
        return try {
            Charsets.UTF_8.newDecoder()
                .onMalformedInput(CodingErrorAction.REPORT)
                .onUnmappableCharacter(CodingErrorAction.REPORT)
                .decode(ByteBuffer.wrap(out.toByteArray()))
                .toString()
        } catch (e: CharacterCodingException) {
            null
        }
    }

    fun treeUri(authority: String, treeDocumentId: String): String =
        "content://$authority/tree/${percentEncode(treeDocumentId)}"

    fun documentUri(authority: String, treeDocumentId: String, documentId: String): String =
        "content://$authority/tree/${percentEncode(treeDocumentId)}/document/${percentEncode(documentId)}"

    /**
     * Pure DocumentsContract.getDocumentId equivalent: extracts and percent-decodes the
     * "/document/<id>" segment; null when the URI is not a document URI (the framework call
     * throws IllegalArgumentException for that case).
     */
    fun documentIdFromUri(uri: String): String? {
        val marker = "/document/"
        val idx = uri.lastIndexOf(marker)
        if (idx < 0) return null
        return percentDecode(uri.substring(idx + marker.length))
    }

    private fun hexValue(ch: Char): Int = when (ch) {
        in '0'..'9' -> ch - '0'
        in 'a'..'f' -> ch - 'a' + 10
        in 'A'..'F' -> ch - 'A' + 10
        else -> -1
    }
}

/** Path safety for SAF display names: '/' separated, no empty segments, no traversal, FAT-safe. */
internal object SafPaths {
    const val MAX_SEGMENT_LENGTH = 255
    const val MAX_TOTAL_LENGTH = 4096
    private const val ILLEGAL_CHARS = "\\:*?\"<>|"

    fun parts(relPath: String): List<String>? {
        if (relPath.isEmpty() || relPath.length > MAX_TOTAL_LENGTH) return null
        if (relPath.startsWith("/") || relPath.endsWith("/")) return null
        val parts = relPath.split('/')
        if (parts.isEmpty()) return null
        for (part in parts) {
            if (part.isEmpty() || part == "." || part == "..") return null
            if (part.length > MAX_SEGMENT_LENGTH) return null
            for (ch in part) {
                if (ch.code < 0x20 || ch.code == 0x7f) return null
                if (ILLEGAL_CHARS.indexOf(ch) >= 0) return null
            }
        }
        return parts
    }
}
