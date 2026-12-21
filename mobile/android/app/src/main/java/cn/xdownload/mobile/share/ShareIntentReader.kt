package cn.xdownload.mobile.share

import android.content.ContentResolver
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.provider.OpenableColumns
import java.io.InputStream

/** 分享内容解析为空时的原因（界面据此选择提示文案）。 */
enum class ShareEmptyReason { NO_LINK, TORRENT_INVALID, TORRENT_TOO_LARGE }

/** 分享意图解析结果。 */
sealed interface ShareParseResult {
    /** 待预填到新建任务弹层的文本（多个链接以换行连接）；空串不会出现。 */
    data class Links(val text: String) : ShareParseResult

    /** 解析结果为空：给出提示，不打开弹层。 */
    data class Empty(val reason: ShareEmptyReason) : ShareParseResult
}

/**
 * Android 侧分享意图解析（主方案 §7.5）：
 *  - `EXTRA_TEXT` → 纯文本链接提取；
 *  - `EXTRA_STREAM`（`application/x-bittorrent` / `.torrent` / 文本无链接时的流）→ ContentResolver 读取
 *    （≤ [MAX_TORRENT_BYTES]）→ [TorrentMagnet] 取 info 原始字节 SHA-1 转 magnet；
 *  - 两者都有时合并（文本链接在前，magnet 在后，去重）；解析失败返回 [ShareParseResult.Empty] 由界面提示。
 */
object ShareIntentParser {
    const val MAX_TORRENT_BYTES = TorrentMagnet.MAX_TORRENT_BYTES

    fun parse(intent: Intent, resolver: ContentResolver): ShareParseResult {
        if (intent.action != Intent.ACTION_SEND) return ShareParseResult.Empty(ShareEmptyReason.NO_LINK)
        val mime = intent.type.orEmpty().lowercase()
        val text = intent.getCharSequenceExtra(Intent.EXTRA_TEXT)?.toString()
        val links = LinkedHashSet(ShareLinkExtractor.extract(text))

        var emptyReason: ShareEmptyReason? = null
        val uri = streamUri(intent)
        if (uri != null) {
            val resolvedType = runCatching { resolver.getType(uri) }.getOrNull().orEmpty().lowercase()
            val fileName = runCatching { displayName(resolver, uri) }.getOrNull()
            val looksTorrent = mime.contains("bittorrent") ||
                resolvedType.contains("bittorrent") ||
                fileName?.endsWith(".torrent", ignoreCase = true) == true
            // 已有文本链接且流不像种子时（部分浏览器把页面内容也挂在 STREAM）不读流。
            if (looksTorrent || links.isEmpty()) {
                when (val stream = readTorrentMagnet(resolver, uri)) {
                    is StreamResult.Magnet -> links.add(stream.magnet)
                    is StreamResult.TooLarge ->
                        if (links.isEmpty()) emptyReason = ShareEmptyReason.TORRENT_TOO_LARGE
                    is StreamResult.NotTorrent ->
                        if (links.isEmpty() && looksTorrent) emptyReason = ShareEmptyReason.TORRENT_INVALID
                    is StreamResult.Unreadable ->
                        if (links.isEmpty()) emptyReason = ShareEmptyReason.TORRENT_INVALID
                }
            }
        }

        return when {
            links.isNotEmpty() -> ShareParseResult.Links(links.joinToString("\n"))
            emptyReason == ShareEmptyReason.TORRENT_TOO_LARGE ->
                ShareParseResult.Empty(ShareEmptyReason.TORRENT_TOO_LARGE)
            emptyReason != null -> ShareParseResult.Empty(ShareEmptyReason.TORRENT_INVALID)
            else -> ShareParseResult.Empty(ShareEmptyReason.NO_LINK)
        }
    }

    private sealed interface StreamResult {
        data class Magnet(val magnet: String) : StreamResult
        data object TooLarge : StreamResult
        data object NotTorrent : StreamResult
        data object Unreadable : StreamResult
    }

    private fun readTorrentMagnet(resolver: ContentResolver, uri: Uri): StreamResult {
        val bytes = try {
            val stream: InputStream = resolver.openInputStream(uri) ?: return StreamResult.Unreadable
            stream.use { readStreamLimited(it, MAX_TORRENT_BYTES) ?: return StreamResult.TooLarge }
        } catch (t: Throwable) {
            // SecurityException / FileNotFoundException / 远端读取中断等一律按不可读处理，不让分享流程崩溃。
            return StreamResult.Unreadable
        }
        val magnet = TorrentMagnet.fromBytes(bytes) ?: return StreamResult.NotTorrent
        return StreamResult.Magnet(magnet)
    }

    private fun streamUri(intent: Intent): Uri? {
        val direct: Uri? = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            intent.getParcelableExtra(Intent.EXTRA_STREAM, Uri::class.java)
        } else {
            @Suppress("DEPRECATION")
            intent.getParcelableExtra(Intent.EXTRA_STREAM)
        }
        if (direct != null) return direct
        val clip = intent.clipData
        if (clip != null && clip.itemCount > 0) return clip.getItemAt(0).uri
        return null
    }

    private fun displayName(resolver: ContentResolver, uri: Uri): String? =
        resolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { cursor ->
            if (cursor.moveToFirst()) {
                val index = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME)
                if (index >= 0) cursor.getString(index) else null
            } else {
                null
            }
        }
}
