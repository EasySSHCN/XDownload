package cn.xdownload.mobile

import android.content.ContentValues
import android.content.Context
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.provider.MediaStore
import java.io.File
import java.io.OutputStream

/**
 * F4 存储位置（收敛版，MOBUI-20261210 · 方案 §7 F4）：公共 Download 目录写入工具。
 *
 * 本期只落地「工具类 + 常量」，**不接 UI、不做 SAF 目录树**：
 *  · API 29+（Android 10）：经 MediaStore.Downloads 写公共 `Download/XDownload/`，免存储权限；
 *    写入期间 IS_PENDING=1 对其他应用不可见，写完置 0 原子可见；
 *  · API 26–28：回退应用私有目录 `filesDir/downloads`（公共目录写入需已废弃的 WRITE_EXTERNAL_STORAGE，
 *    不申请）。
 *
 * 与引擎的关系：引擎自身仍按 `download.dir` 直接落盘（默认 `<APPDATA>/xdownload/downloads`，
 * 即应用私有目录）。后续接入 UI 时，由壳侧把「引擎私有目录的完成文件」经本工具转存到公共目录。
 */
object DownloadStore {
    /** 公共 Download 下的应用子目录名（与桌面端默认下载目录同名口径）。 */
    const val SUB_DIR = "XDownload"

    /** W-19：旧壳导出根目录（公共 Download 下，<EXPORT_ROOT>/<ts>/tasks.json|manifest.json|files/<out>）。 */
    const val EXPORT_ROOT = "XDownload-export"

    /** 引擎私有下载目录相对 filesDir 的路径（config.DataDir = %APPDATA%\xdownload）。 */
    const val ENGINE_DOWNLOADS_REL = "xdownload/downloads"

    private const val MIME_FALLBACK = "application/octet-stream"

    /** API 26–28 回退目录（应用私有，卸载即清除；无需权限）。 */
    fun appDownloadsDir(context: Context): File =
        File(context.filesDir, "downloads").apply { mkdirs() }

    /**
     * 打开一个写入目标。返回 (uri, stream)：uri 在 API 29+ 为 MediaStore content://（可交系统
     * 「下载」应用/文件管理器直接打开），API 26–28 为 file://。失败返回 null（调用方自行回退/提示）。
     *
     * @param displayName 目标文件名（仅文件名，不含路径分隔符）
     * @param mime        MIME 类型；空串按 [MIME_FALLBACK]
     */
    fun openWrite(context: Context, displayName: String, mime: String = MIME_FALLBACK): Pair<Uri, OutputStream>? {
        val safeName = sanitize(displayName)
        return try {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                openPublicWrite(context, safeName, mime.ifBlank { MIME_FALLBACK })
            } else {
                val f = File(appDownloadsDir(context), safeName)
                Pair(Uri.fromFile(f), f.outputStream())
            }
        } catch (_: Exception) {
            null
        }
    }

    /** API 29+：MediaStore.Downloads（公共目录，免权限）。 */
    private fun openPublicWrite(context: Context, name: String, mime: String): Pair<Uri, OutputStream>? {
        val resolver = context.contentResolver
        val values = ContentValues().apply {
            put(MediaStore.MediaColumns.DISPLAY_NAME, name)
            put(MediaStore.MediaColumns.MIME_TYPE, mime)
            // 相对路径：Download/XDownload/（Android 10 起公共集合只接受 RELATIVE_PATH，禁止绝对路径）
            put(MediaStore.MediaColumns.RELATIVE_PATH, Environment.DIRECTORY_DOWNLOADS + File.separator + SUB_DIR)
            put(MediaStore.MediaColumns.IS_PENDING, 1)
        }
        val collection = MediaStore.Downloads.EXTERNAL_CONTENT_URI
        val uri = resolver.insert(collection, values) ?: return null
        val stream = try {
            resolver.openOutputStream(uri)
        } catch (e: Exception) {
            // Android 10 上同名文件 insert 成功但 open 失败：清理 pending 记录后交调用方回退
            resolver.delete(uri, null, null)
            null
        }
        if (stream == null) {
            resolver.delete(uri, null, null)
            return null
        }
        return Pair(uri, object : OutputStream() {
            private var closed = false
            override fun write(b: Int) = stream.write(b)
            override fun write(b: ByteArray) = stream.write(b)
            override fun write(b: ByteArray, off: Int, len: Int) = stream.write(b, off, len)
            override fun flush() = stream.flush()
            override fun close() {
                if (closed) return
                closed = true
                try {
                    stream.close()
                } finally {
                    // 写完置 IS_PENDING=0：文件对其他应用可见；写入失败时保留 pending 由系统定期清理
                    runCatching {
                        resolver.update(uri, ContentValues().apply { put(MediaStore.MediaColumns.IS_PENDING, 0) }, null, null)
                    }
                }
            }
        })
    }

    /** 文件名去路径分隔符与非法字符（MediaStore DISPLAY_NAME 不允许 `/`）。 */
    private fun sanitize(name: String): String {
        val cut = name.trim().replace('\\', '/').substringAfterLast('/')
        val cleaned = cut.replace(Regex("[\\r\\n\\t\\u0000]"), "_").trim()
        return cleaned.ifEmpty { "download" }
    }

    // ------------------------------------------------------------------
    // W-19（1.4.21 热修）：旧壳导出写入。复用 MediaStore IS_PENDING 原子可见范式，
    // 扩展为「子目录相对路径」写入：Download/XDownload-export/<ts>/{tasks.json,manifest.json,files/<out>}。
    // API 26–28 回退私有 filesDir/downloads/export-<ts>/<rel>（无权限要求，卸载即清）。
    // ------------------------------------------------------------------

    /**
     * 打开导出写入目标。relPath 为 ts 目录下相对路径（`tasks.json` / `files/<out>`，段经
     * [LegacyExport.sanitizeRelSegment] 清洗）。返回 (uri, stream) 与显示路径；
     * 失败返回 null。IS_PENDING=1 写入期间不可见，close 后置 0（原子可见，与既有范式一致）。
     */
    fun openExportWrite(
        context: Context,
        tsDir: String,
        relPath: String,
        mime: String = MIME_FALLBACK,
    ): Triple<Uri, OutputStream, String>? {
        val segs = relPath.split('/').mapNotNull { LegacyExport.sanitizeRelSegment(it) }
        if (segs.isEmpty()) return null
        val safeRel = segs.joinToString(File.separator)
        val display = sanitize(segs.last())
        return try {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                val rel = (Environment.DIRECTORY_DOWNLOADS + File.separator + EXPORT_ROOT +
                    File.separator + tsDir + File.separator + segs.dropLast(1).joinToString(File.separator))
                    .trimEnd(File.separatorChar)
                openPublicWriteRel(context, rel, display, mime.ifBlank { MIME_FALLBACK })
            } else {
                val dir = File(appDownloadsDir(context), "export-$tsDir" + File.separator +
                    segs.dropLast(1).joinToString(File.separator))
                dir.mkdirs()
                val f = File(dir, display)
                Pair(Uri.fromFile(f), f.outputStream())
            }?.let { (uri, stream) ->
                val shown = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                    "${Environment.DIRECTORY_DOWNLOADS}/$EXPORT_ROOT/$tsDir/${segs.joinToString("/")}"
                } else {
                    uri.path ?: ""
                }
                Triple(uri, stream, shown)
            }
        } catch (_: Exception) {
            null
        }
    }

    /** MediaStore 写入（RELATIVE_PATH 可含多层子目录；IS_PENDING 原子可见）。 */
    private fun openPublicWriteRel(
        context: Context,
        relativePath: String,
        name: String,
        mime: String,
    ): Pair<Uri, OutputStream>? {
        val resolver = context.contentResolver
        val values = ContentValues().apply {
            put(MediaStore.MediaColumns.DISPLAY_NAME, name)
            put(MediaStore.MediaColumns.MIME_TYPE, mime)
            put(MediaStore.MediaColumns.RELATIVE_PATH, relativePath)
            put(MediaStore.MediaColumns.IS_PENDING, 1)
        }
        val collection = MediaStore.Downloads.EXTERNAL_CONTENT_URI
        val uri = resolver.insert(collection, values) ?: return null
        val stream = try {
            resolver.openOutputStream(uri)
        } catch (e: Exception) {
            resolver.delete(uri, null, null)
            null
        }
        if (stream == null) {
            resolver.delete(uri, null, null)
            return null
        }
        return Pair(uri, object : OutputStream() {
            private var closed = false
            override fun write(b: Int) = stream.write(b)
            override fun write(b: ByteArray) = stream.write(b)
            override fun write(b: ByteArray, off: Int, len: Int) = stream.write(b, off, len)
            override fun flush() = stream.flush()
            override fun close() {
                if (closed) return
                closed = true
                try {
                    stream.close()
                } finally {
                    runCatching {
                        resolver.update(uri, ContentValues().apply { put(MediaStore.MediaColumns.IS_PENDING, 0) }, null, null)
                    }
                }
            }
        })
    }
}
