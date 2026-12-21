package cn.xdownload.mobile.engine

import android.content.ContentResolver
import android.content.ContentUris
import android.content.ContentValues
import android.content.Context
import android.net.Uri
import android.provider.DocumentsContract
import android.provider.DocumentsContract.Document
import android.provider.MediaStore
import android.util.Log
import android.webkit.MimeTypeMap
import java.io.File
import java.io.FileNotFoundException
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicLong

/**
 * Minimal Android implementation of the engine host storage callbacks (xd_host_ops).
 *
 * Wired through [EngineHost.nativeSetHostOps] / libxdhost.so. The Go engine calls these
 * methods from engine threads (task.add thread, delete thread, publish worker goroutine), so
 * every method here is thread-safe and does only IO; none of them calls back into the engine.
 *
 * Supported targetRef:
 *  - "mediastore:downloads": MediaStore Downloads under Download/XDownload/<relDir>/, inserted
 *    with IS_PENDING=1 and published with IS_PENDING=0 on closeFile(commit=true). Aborted entries
 *    are deleted on closeFile(commit=false).
 *  - "saf:<tree-uri>": a persisted ACTION_OPEN_DOCUMENT_TREE grant, e.g.
 *    "saf:content://com.android.externalstorage.documents/tree/primary%3ADownload%2FXDownload".
 *    Directories/files are created under the tree root via DocumentsContract; the file fd is
 *    detached and owned by the engine. SAF has no IS_PENDING, so commit=true is a no-op apart
 *    from dropping the in-memory entry; abort deletes the document.
 *  - "private": only deleteEntry is handled here (the engine writes private tasks itself and
 *    calls delete_entry with targetRef="private" when deleteFiles=true with host ops registered).
 *  - other targetRef: E_UNSUPPORTED (-3).
 *
 * Negative return codes of [openWrite] are mapped by libxdhost.so into the contract error text
 * consumed by enginefacade.NewHostError: -2 -> E_STORAGE_PERMISSION, -3 -> E_UNSUPPORTED,
 * -4 -> E_INVALID, any other negative -> E_INTERNAL. For SAF, SecurityException maps to -2,
 * IllegalArgumentException/invalid encoding/path to -4, UnsupportedOperationException to -3,
 * FileNotFoundException and other failures to -1.
 */
class AndroidHostOps(
    context: Context,
    private val workDir: File = File(context.applicationContext.filesDir, "downloads"),
    private val secretStore: AndroidSecretStore = AndroidSecretStore(context),
) {
    private val resolver: ContentResolver = context.applicationContext.contentResolver

    /**
     * One opened host entry. fd is the engine-owned descriptor handed out by openWrite.
     * seq is a monotonic process-local id; the map key is derived from it so a duplicate
     * (targetRef, relPath, fd) can never overwrite an older entry (fd reuse race, L1).
     * safTreeUri/safCreated are only set for SAF targets.
     */
    private data class Entry(
        val targetRef: String,
        val relPath: String,
        val fd: Int,
        val uri: Uri,
        val displayName: String,
        val relativePath: String,
        val seq: Long,
        val key: String,
        val safTreeUri: String? = null,
        val safCreated: Boolean = false,
    )

    /** One SAF child document found by display name. */
    private data class SafChild(
        val documentId: String,
        val uri: Uri,
        val displayName: String,
        val mimeType: String,
    )

    /** Resolved SAF tree root; construction validates the tree URI via DocumentsContract. */
    private class SafSession(val target: SafTarget) {
        val treeUri: Uri = Uri.parse(target.treeUri)
        val rootDocumentId: String = DocumentsContract.getTreeDocumentId(treeUri)

        fun documentUri(documentId: String): Uri =
            Uri.parse(SafUris.documentUri(target.authority, target.treeDocumentId, documentId))
    }

    // Key: unique entry seq (no key collision even when the OS reuses an fd for the same relPath).
    private val entries = ConcurrentHashMap<String, Entry>()
    private val nextEntrySeq = AtomicLong(0)

    /**
     * Creates the destination and returns a detached fd owned by the engine (>= 0), or a
     * negative error code on failure. sizeHint is 0 when the size is unknown.
     */
    fun openWrite(targetRef: String, relPath: String, sizeHint: Long): Int =
        when (HostTargetRouting.classify(targetRef)) {
            HostTargetKind.MEDIASTORE_DOWNLOADS -> openWriteMediaStore(targetRef, relPath, sizeHint)
            HostTargetKind.SAF_TREE -> openWriteSaf(targetRef, relPath, sizeHint)
            else -> {
                Log.w(TAG, "openWrite unsupported targetRef=$targetRef")
                ERR_UNSUPPORTED
            }
        }

    private fun openWriteMediaStore(targetRef: String, relPath: String, sizeHint: Long): Int {
        val relativePath = MediaStorePaths.relativePathFor(relPath)
        val name = MediaStorePaths.displayNameFor(relPath)
        if (relativePath == null || name == null) {
            Log.w(TAG, "openWrite invalid relPath=$relPath")
            return ERR_INVALID
        }
        val mime = mimeTypeFor(name)
        val values = ContentValues().apply {
            put(MediaStore.Downloads.DISPLAY_NAME, name)
            put(MediaStore.Downloads.MIME_TYPE, mime)
            put(MediaStore.Downloads.RELATIVE_PATH, relativePath)
            put(MediaStore.Downloads.IS_PENDING, 1)
        }
        val uri = try {
            resolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values)
        } catch (e: SecurityException) {
            Log.w(TAG, "openWrite insert denied: ${e.javaClass.simpleName}: ${e.message}")
            return ERR_PERMISSION
        } catch (t: Throwable) {
            Log.w(TAG, "openWrite insert failed: ${t.javaClass.simpleName}: ${t.message}")
            null
        }
        if (uri == null) {
            Log.w(TAG, "openWrite insert returned null relPath=$relPath")
            return ERR_GENERIC
        }
        val fd = try {
            val pfd = resolver.openFileDescriptor(uri, "rw")
            if (pfd == null) {
                runCatching { resolver.delete(uri, null, null) }
                Log.w(TAG, "openWrite openFileDescriptor returned null relPath=$relPath")
                return ERR_GENERIC
            }
            // detachFd transfers ownership of the raw descriptor; the engine closes it later.
            pfd.detachFd()
        } catch (e: SecurityException) {
            runCatching { resolver.delete(uri, null, null) }
            Log.w(TAG, "openWrite openFileDescriptor denied: ${e.javaClass.simpleName}: ${e.message}")
            return ERR_PERMISSION
        } catch (t: Throwable) {
            runCatching { resolver.delete(uri, null, null) }
            Log.w(TAG, "openWrite openFileDescriptor failed: ${t.javaClass.simpleName}: ${t.message}")
            return ERR_GENERIC
        }
        val seq = nextEntrySeq.incrementAndGet()
        val entryKey = "entry:$seq"
        entries[entryKey] = Entry(targetRef, relPath, fd, uri, name, relativePath, seq, entryKey)
        Log.i(TAG, "openWrite ok relPath=$relPath fd=$fd relativePath=$relativePath mime=$mime hint=$sizeHint key=$entryKey")
        return fd
    }

    /**
     * SAF openWrite: walk relPath directory segments under the tree root (reusing existing
     * directories by display name), then reuse an existing file of the same name or create it
     * with createDocument. openFileDescriptor("rw").detachFd() hands the descriptor to the engine.
     */
    private fun openWriteSaf(targetRef: String, relPath: String, sizeHint: Long): Int {
        val target = when (val parsed = SafTarget.parse(targetRef)) {
            is SafParseResult.Ok -> parsed.target
            is SafParseResult.Err -> {
                Log.w(TAG, "openWrite saf invalid targetRef reason=${parsed.reason}")
                return parsed.code
            }
        }
        val parts = SafPaths.parts(relPath)
        if (parts == null) {
            Log.w(TAG, "openWrite saf invalid relPath=$relPath")
            return ERR_INVALID
        }
        val name = parts.last()
        val dirParts = parts.dropLast(1)
        val mime = mimeTypeFor(name)
        var createdFile = false
        var docUri: Uri? = null
        try {
            val session = SafSession(target)
            var parentId = session.rootDocumentId
            var parentUri = session.documentUri(parentId)
            for (dir in dirParts) {
                val existing = findChild(session, parentId, dir)
                if (existing != null) {
                    if (existing.mimeType != Document.MIME_TYPE_DIR) {
                        Log.w(TAG, "openWrite saf path segment is not a directory segment=$dir relPath=$relPath")
                        return ERR_INVALID
                    }
                    parentId = existing.documentId
                    parentUri = existing.uri
                } else {
                    val created = DocumentsContract.createDocument(
                        resolver,
                        parentUri,
                        Document.MIME_TYPE_DIR,
                        dir,
                    )
                    if (created == null) {
                        Log.w(TAG, "openWrite saf createDocument(dir) returned null segment=$dir relPath=$relPath")
                        return ERR_GENERIC
                    }
                    parentId = DocumentsContract.getDocumentId(created)
                    parentUri = created
                }
            }
            val existingFile = findChild(session, parentId, name)
            if (existingFile == null) {
                val created = DocumentsContract.createDocument(resolver, parentUri, mime, name)
                if (created == null) {
                    Log.w(TAG, "openWrite saf createDocument(file) returned null relPath=$relPath")
                    return ERR_GENERIC
                }
                docUri = created
                createdFile = true
            } else {
                if (existingFile.mimeType == Document.MIME_TYPE_DIR) {
                    Log.w(TAG, "openWrite saf file name collides with a directory relPath=$relPath")
                    return ERR_INVALID
                }
                docUri = existingFile.uri
            }
            val pfd = try {
                resolver.openFileDescriptor(docUri, "rw")
            } catch (e: SecurityException) {
                rollbackCreatedFile(createdFile, docUri, relPath)
                Log.w(TAG, "openWrite saf openFileDescriptor denied relPath=$relPath: ${e.javaClass.simpleName}: ${e.message}")
                return ERR_PERMISSION
            } catch (e: FileNotFoundException) {
                rollbackCreatedFile(createdFile, docUri, relPath)
                Log.w(TAG, "openWrite saf openFileDescriptor not found relPath=$relPath: ${e.message}")
                return ERR_GENERIC
            } catch (t: Throwable) {
                rollbackCreatedFile(createdFile, docUri, relPath)
                Log.w(TAG, "openWrite saf openFileDescriptor failed relPath=$relPath: ${t.javaClass.simpleName}: ${t.message}")
                return ERR_GENERIC
            }
            if (pfd == null) {
                rollbackCreatedFile(createdFile, docUri, relPath)
                Log.w(TAG, "openWrite saf openFileDescriptor returned null relPath=$relPath")
                return ERR_GENERIC
            }
            val fd = try {
                pfd.detachFd()
            } catch (t: Throwable) {
                runCatching { pfd.close() }
                rollbackCreatedFile(createdFile, docUri, relPath)
                Log.w(TAG, "openWrite saf detachFd failed relPath=$relPath: ${t.javaClass.simpleName}: ${t.message}")
                return ERR_GENERIC
            }
            val seq = nextEntrySeq.incrementAndGet()
            val entryKey = "entry:$seq"
            entries[entryKey] = Entry(
                targetRef = targetRef,
                relPath = relPath,
                fd = fd,
                uri = docUri,
                displayName = name,
                relativePath = dirParts.joinToString("/"),
                seq = seq,
                key = entryKey,
                safTreeUri = target.treeUri,
                safCreated = createdFile,
            )
            Log.i(
                TAG,
                "openWrite saf ok relPath=$relPath fd=$fd uri=$docUri tree=${target.treeUri} " +
                    "created=$createdFile mime=$mime hint=$sizeHint key=$entryKey",
            )
            return fd
        } catch (e: SecurityException) {
            rollbackCreatedFile(createdFile, docUri, relPath)
            Log.w(TAG, "openWrite saf denied relPath=$relPath: ${e.javaClass.simpleName}: ${e.message}")
            return ERR_PERMISSION
        } catch (e: IllegalArgumentException) {
            rollbackCreatedFile(createdFile, docUri, relPath)
            Log.w(TAG, "openWrite saf invalid argument relPath=$relPath: ${e.message}")
            return ERR_INVALID
        } catch (e: UnsupportedOperationException) {
            rollbackCreatedFile(createdFile, docUri, relPath)
            Log.w(TAG, "openWrite saf unsupported by provider relPath=$relPath: ${e.message}")
            return ERR_UNSUPPORTED
        } catch (e: FileNotFoundException) {
            rollbackCreatedFile(createdFile, docUri, relPath)
            Log.w(TAG, "openWrite saf file not found relPath=$relPath: ${e.message}")
            return ERR_GENERIC
        } catch (t: Throwable) {
            rollbackCreatedFile(createdFile, docUri, relPath)
            Log.w(TAG, "openWrite saf failed relPath=$relPath: ${t.javaClass.simpleName}: ${t.message}")
            return ERR_GENERIC
        }
    }

    private fun rollbackCreatedFile(created: Boolean, uri: Uri?, relPath: String) {
        if (!created || uri == null) return
        val ok = runCatching { DocumentsContract.deleteDocument(resolver, uri) }
            .getOrElse { t ->
                Log.w(TAG, "openWrite saf rollback failed relPath=$relPath uri=$uri: ${t.javaClass.simpleName}: ${t.message}")
                false
            }
        Log.i(TAG, "openWrite saf rollback created file relPath=$relPath uri=$uri deleted=$ok")
    }

    /**
     * Finalises (commit=true) or aborts (commit=false) the entry opened by [openWrite].
     * fd is informational only: the engine already closed it. Returns 0 on success, negative
     * on failure.
     *
     * MediaStore: commit=true -> IS_PENDING=0, commit=false -> delete the pending row.
     * SAF: no IS_PENDING; commit=true just drops the in-memory entry (the engine already wrote
     * and fsynced the fd), commit=false calls deleteDocument and always returns 0 after logging
     * (idempotent abort, H2).
     *
     * Idempotency (H2): aborts always return 0 when the entry is already gone or the row delete
     * affects 0 rows. A MediaStore commit that updates 0 rows keeps the entry in the map
     * (retryable) and logs the full locator (M6); it never reports 0 for a row that stayed pending.
     */
    fun closeFile(targetRef: String, relPath: String, fd: Int, commit: Boolean, finalSize: Long): Int =
        when (HostTargetRouting.classify(targetRef)) {
            HostTargetKind.MEDIASTORE_DOWNLOADS -> closeFileMediaStore(targetRef, relPath, fd, commit, finalSize)
            HostTargetKind.SAF_TREE -> closeFileSaf(targetRef, relPath, fd, commit, finalSize)
            else -> {
                Log.w(TAG, "closeFile unsupported targetRef=$targetRef")
                ERR_UNSUPPORTED
            }
        }

    private fun closeFileMediaStore(targetRef: String, relPath: String, fd: Int, commit: Boolean, finalSize: Long): Int {
        val entry = findEntryForClose(targetRef, relPath, fd)
        if (entry == null) {
            if (!commit) {
                Log.i(TAG, "closeFile abort idempotent: no entry relPath=$relPath fd=$fd size=$finalSize")
                return 0
            }
            Log.w(TAG, "closeFile commit no entry relPath=$relPath fd=$fd size=$finalSize")
            return ERR_GENERIC
        }
        return try {
            if (commit) {
                val values = ContentValues().apply {
                    put(MediaStore.Downloads.IS_PENDING, 0)
                }
                val rows = resolver.update(entry.uri, values, null, null)
                if (rows > 0) {
                    entries.remove(entry.key, entry)
                    Log.i(TAG, "closeFile committed relPath=$relPath fd=$fd size=$finalSize rows=$rows key=${entry.key}")
                    0
                } else {
                    // Keep the mapping so a retry can still locate the pending row; never report
                    // success for a row that stayed IS_PENDING=1 (M6).
                    Log.w(
                        TAG,
                        "closeFile commit updated 0 rows; keeping retryable entry " +
                            "uri=${entry.uri} relPath=$relPath relativePath=${entry.relativePath} " +
                            "displayName=${entry.displayName} fd=$fd size=$finalSize key=${entry.key}",
                    )
                    ERR_GENERIC
                }
            } else {
                val rows = resolver.delete(entry.uri, null, null)
                entries.remove(entry.key, entry)
                Log.i(TAG, "closeFile aborted relPath=$relPath fd=$fd size=$finalSize deletedRows=$rows key=${entry.key}")
                0
            }
        } catch (e: SecurityException) {
            Log.w(TAG, "closeFile denied relPath=$relPath fd=$fd: ${e.javaClass.simpleName}: ${e.message}")
            ERR_PERMISSION
        } catch (t: Throwable) {
            Log.w(TAG, "closeFile failed relPath=$relPath fd=$fd: ${t.javaClass.simpleName}: ${t.message}")
            ERR_GENERIC
        }
    }

    private fun closeFileSaf(targetRef: String, relPath: String, fd: Int, commit: Boolean, finalSize: Long): Int {
        val entry = findEntryForClose(targetRef, relPath, fd)
        if (entry == null) {
            if (!commit) {
                Log.i(TAG, "closeFile saf abort idempotent: no entry relPath=$relPath fd=$fd size=$finalSize")
                return 0
            }
            Log.w(TAG, "closeFile saf commit no entry relPath=$relPath fd=$fd size=$finalSize")
            return ERR_GENERIC
        }
        if (commit) {
            entries.remove(entry.key, entry)
            Log.i(TAG, "closeFile saf committed relPath=$relPath fd=$fd size=$finalSize uri=${entry.uri} key=${entry.key}")
            return 0
        }
        var deleted: Boolean? = null
        try {
            deleted = DocumentsContract.deleteDocument(resolver, entry.uri)
        } catch (e: FileNotFoundException) {
            Log.i(TAG, "closeFile saf abort idempotent: absent relPath=$relPath fd=$fd uri=${entry.uri}")
        } catch (e: SecurityException) {
            Log.w(TAG, "closeFile saf abort denied relPath=$relPath fd=$fd: ${e.javaClass.simpleName}: ${e.message}")
        } catch (e: IllegalArgumentException) {
            Log.w(TAG, "closeFile saf abort invalid uri relPath=$relPath fd=$fd: ${e.javaClass.simpleName}: ${e.message}")
        } catch (t: Throwable) {
            Log.w(TAG, "closeFile saf abort failed relPath=$relPath fd=$fd: ${t.javaClass.simpleName}: ${t.message}")
        }
        entries.remove(entry.key, entry)
        Log.i(TAG, "closeFile saf aborted relPath=$relPath fd=$fd size=$finalSize deleted=$deleted key=${entry.key}")
        return 0
    }

    /**
     * Deletes targetRef+relPath. Returns 0 on success **or when nothing matched** (idempotent
     * delete, H2: Go maps every non-zero result to E_INTERNAL, and `remove deleteFiles=true`
     * aborts first, so the pending row may already be gone). Negative on real failure.
     * MediaStore lookup first checks in-memory entries opened by this process, then queries
     * RELATIVE_PATH + DISPLAY_NAME. SAF lookup checks in-memory entries first, then walks the
     * tree by directory segments + display name and calls deleteDocument on the match.
     */
    fun deleteEntry(targetRef: String, relPath: String): Int =
        when (HostTargetRouting.classify(targetRef)) {
            HostTargetKind.PRIVATE -> deletePrivate(relPath)
            HostTargetKind.MEDIASTORE_DOWNLOADS -> deleteEntryMediaStore(targetRef, relPath)
            HostTargetKind.SAF_TREE -> deleteEntrySaf(targetRef, relPath)
            else -> {
                Log.w(TAG, "deleteEntry unsupported targetRef=$targetRef")
                ERR_UNSUPPORTED
            }
        }

    private fun deleteEntryMediaStore(targetRef: String, relPath: String): Int {
        var deleted = 0
        var failed = false
        val matched = entries.values
            .filter { it.targetRef == targetRef && it.relPath == relPath }
            .sortedBy { it.seq }
        for (entry in matched) {
            try {
                deleted += resolver.delete(entry.uri, null, null)
                entries.remove(entry.key, entry)
            } catch (e: SecurityException) {
                Log.w(TAG, "deleteEntry in-memory denied relPath=$relPath key=${entry.key}: ${e.message}")
                return ERR_PERMISSION
            } catch (t: Throwable) {
                // Keep the mapping so a retry can still find the row.
                failed = true
                Log.w(
                    TAG,
                    "deleteEntry in-memory failed relPath=$relPath key=${entry.key} uri=${entry.uri}: " +
                        "${t.javaClass.simpleName}: ${t.message}",
                )
            }
        }
        if (failed) return ERR_GENERIC
        if (deleted > 0) {
            Log.i(TAG, "deleteEntry removed in-memory entries relPath=$relPath rows=$deleted")
            return 0
        }
        val relativePath = MediaStorePaths.relativePathFor(relPath)
        val name = MediaStorePaths.displayNameFor(relPath)
        if (relativePath == null || name == null) {
            Log.w(TAG, "deleteEntry invalid relPath=$relPath")
            return ERR_INVALID
        }
        return try {
            val collection = MediaStore.Downloads.EXTERNAL_CONTENT_URI
            val ids = ArrayList<Long>()
            val selection = "${MediaStore.Downloads.RELATIVE_PATH}=? AND ${MediaStore.Downloads.DISPLAY_NAME}=?"
            resolver.query(
                collection,
                arrayOf(MediaStore.Downloads._ID),
                selection,
                arrayOf(relativePath, name),
                null,
            )?.use { cursor ->
                val idCol = cursor.getColumnIndexOrThrow(MediaStore.Downloads._ID)
                while (cursor.moveToNext()) ids.add(cursor.getLong(idCol))
            }
            var rows = 0
            for (id in ids) {
                rows += resolver.delete(ContentUris.withAppendedId(collection, id), null, null)
            }
            if (rows > 0) {
                Log.i(TAG, "deleteEntry removed queried rows relPath=$relPath rows=$rows")
            } else {
                Log.i(TAG, "deleteEntry no match (idempotent success) relPath=$relPath relativePath=$relativePath")
            }
            0
        } catch (e: SecurityException) {
            Log.w(TAG, "deleteEntry query denied relPath=$relPath: ${e.message}")
            ERR_PERMISSION
        } catch (t: Throwable) {
            Log.w(TAG, "deleteEntry query failed relPath=$relPath: ${t.javaClass.simpleName}: ${t.message}")
            ERR_GENERIC
        }
    }

    private fun deleteEntrySaf(targetRef: String, relPath: String): Int {
        val target = when (val parsed = SafTarget.parse(targetRef)) {
            is SafParseResult.Ok -> parsed.target
            is SafParseResult.Err -> {
                Log.w(TAG, "deleteEntry saf invalid targetRef reason=${parsed.reason}")
                return parsed.code
            }
        }
        val parts = SafPaths.parts(relPath)
        if (parts == null) {
            Log.w(TAG, "deleteEntry saf invalid relPath=$relPath")
            return ERR_INVALID
        }
        val matched = entries.values
            .filter { it.targetRef == targetRef && it.relPath == relPath }
            .sortedBy { it.seq }
        if (matched.isNotEmpty()) {
            var failed = false
            for (entry in matched) {
                try {
                    val ok = DocumentsContract.deleteDocument(resolver, entry.uri)
                    if (!ok && documentExists(entry.uri)) {
                        // Provider refused and the document is still there: keep the entry for retry.
                        failed = true
                        Log.w(TAG, "deleteEntry saf in-memory deleteDocument returned false relPath=$relPath key=${entry.key}")
                        continue
                    }
                    entries.remove(entry.key, entry)
                    Log.i(TAG, "deleteEntry saf in-memory removed relPath=$relPath key=${entry.key} deleted=$ok")
                } catch (e: FileNotFoundException) {
                    entries.remove(entry.key, entry)
                    Log.i(TAG, "deleteEntry saf in-memory already absent relPath=$relPath key=${entry.key}")
                } catch (e: SecurityException) {
                    Log.w(TAG, "deleteEntry saf in-memory denied relPath=$relPath key=${entry.key}: ${e.message}")
                    return ERR_PERMISSION
                } catch (e: IllegalArgumentException) {
                    Log.w(TAG, "deleteEntry saf in-memory invalid uri relPath=$relPath key=${entry.key}: ${e.message}")
                    return ERR_INVALID
                } catch (t: Throwable) {
                    failed = true
                    Log.w(
                        TAG,
                        "deleteEntry saf in-memory failed relPath=$relPath key=${entry.key} uri=${entry.uri}: " +
                            "${t.javaClass.simpleName}: ${t.message}",
                    )
                }
            }
            return if (failed) ERR_GENERIC else 0
        }
        return try {
            val session = SafSession(target)
            val child = findDocumentUnderTree(session, parts)
            if (child == null) {
                Log.i(TAG, "deleteEntry saf no match (idempotent success) relPath=$relPath tree=${target.treeUri}")
                return 0
            }
            if (child.mimeType == Document.MIME_TYPE_DIR) {
                Log.w(TAG, "deleteEntry saf target is a directory relPath=$relPath documentId=${child.documentId}")
                return ERR_INVALID
            }
            val ok = DocumentsContract.deleteDocument(resolver, child.uri)
            if (ok) {
                Log.i(TAG, "deleteEntry saf removed relPath=$relPath documentId=${child.documentId}")
                0
            } else {
                // deleteDocument=false can mean the provider removed it concurrently; verify.
                val stillThere = findDocumentUnderTree(session, parts) != null
                if (!stillThere) {
                    Log.i(TAG, "deleteEntry saf absent after delete (idempotent success) relPath=$relPath")
                    0
                } else {
                    Log.w(TAG, "deleteEntry saf deleteDocument returned false relPath=$relPath documentId=${child.documentId}")
                    ERR_GENERIC
                }
            }
        } catch (e: FileNotFoundException) {
            Log.i(TAG, "deleteEntry saf absent (idempotent success) relPath=$relPath")
            0
        } catch (e: SecurityException) {
            Log.w(TAG, "deleteEntry saf denied relPath=$relPath: ${e.javaClass.simpleName}: ${e.message}")
            ERR_PERMISSION
        } catch (e: IllegalArgumentException) {
            Log.w(TAG, "deleteEntry saf invalid target/uri relPath=$relPath: ${e.message}")
            ERR_INVALID
        } catch (e: UnsupportedOperationException) {
            Log.w(TAG, "deleteEntry saf unsupported by provider relPath=$relPath: ${e.message}")
            ERR_UNSUPPORTED
        } catch (t: Throwable) {
            Log.w(TAG, "deleteEntry saf failed relPath=$relPath: ${t.javaClass.simpleName}: ${t.message}")
            ERR_GENERIC
        }
    }

    /** True when the document URI still resolves; missing documents return false. */
    private fun documentExists(uri: Uri): Boolean =
        try {
            resolver.query(uri, arrayOf(Document.COLUMN_DOCUMENT_ID), null, null, null)?.use { it.moveToFirst() } ?: false
        } catch (e: FileNotFoundException) {
            false
        }

    /** Lists the children of parentDocumentId and returns the first one whose display name matches. */
    private fun findChild(session: SafSession, parentDocumentId: String, displayName: String): SafChild? {
        val childrenUri = DocumentsContract.buildChildDocumentsUriUsingTree(session.treeUri, parentDocumentId)
        val projection = arrayOf(
            Document.COLUMN_DOCUMENT_ID,
            Document.COLUMN_DISPLAY_NAME,
            Document.COLUMN_MIME_TYPE,
        )
        resolver.query(childrenUri, projection, null, null, null)?.use { cursor ->
            val idIdx = cursor.getColumnIndex(Document.COLUMN_DOCUMENT_ID)
            val nameIdx = cursor.getColumnIndex(Document.COLUMN_DISPLAY_NAME)
            val mimeIdx = cursor.getColumnIndex(Document.COLUMN_MIME_TYPE)
            if (idIdx < 0 || nameIdx < 0) return null
            while (cursor.moveToNext()) {
                val childName = cursor.getString(nameIdx) ?: continue
                if (childName != displayName) continue
                val docId = cursor.getString(idIdx) ?: continue
                val mime = if (mimeIdx >= 0) cursor.getString(mimeIdx) ?: DEFAULT_MIME else DEFAULT_MIME
                return SafChild(docId, session.documentUri(docId), childName, mime)
            }
        }
        return null
    }

    /** Resolves every directory segment then the final file name under the SAF tree root. */
    private fun findDocumentUnderTree(session: SafSession, parts: List<String>): SafChild? {
        var parentId = session.rootDocumentId
        for (i in 0 until parts.size - 1) {
            val dir = findChild(session, parentId, parts[i]) ?: return null
            if (dir.mimeType != Document.MIME_TYPE_DIR) return null
            parentId = dir.documentId
        }
        return findChild(session, parentId, parts.last())
    }

    /**
     * Resolves a secret for headersRef/proxyRef from the encrypted [AndroidSecretStore].
     *
     * Go (internal/enginefacade/hostops.go resolveTaskSecrets) calls
     * ResolveSecret(headersRef, "headers") and ResolveSecret(proxyRef, "proxy"): `ref` is the
     * user-supplied ref name and is the storage identity; `key` is only a discriminator between
     * the two uses (a stored value's shape depends on it: JSON header map vs proxy URL). The
     * same ref name therefore addresses one stored value; reusing a headers ref as proxyRef
     * returns the same value and Go's shape validation rejects it.
     *
     * Return contract (JNI -> Go): null means "not found" (JNI rc 1, E_NOT_FOUND). Keystore,
     * envelope, decrypt and storage failures throw [SecretStoreException]; libxdhost maps the
     * JNI exception to rc 4 (E_INTERNAL). Values longer than the 8192-byte engine buffer are
     * rejected by JNI with rc 3 (E_LIMIT). Nothing is logged or written in plaintext.
     */
    fun resolveSecret(ref: String, key: String): String? {
        if (!SecretStoreRules.isValidKey(key)) {
            Log.w(TAG, "resolveSecret unsupported key=$key refLen=${ref.length}")
            throw SecretStoreException(
                SecretStoreException.Code.UNSUPPORTED_KEY,
                "resolve_secret key must be headers or proxy",
            )
        }
        if (!SecretStoreRules.isValidRef(ref)) {
            Log.w(TAG, "resolveSecret invalid ref key=$key refLen=${ref.length}")
            throw SecretStoreException(
                SecretStoreException.Code.INVALID_REF,
                "resolve_secret ref rejected by validation",
            )
        }
        val value = try {
            secretStore.get(ref)
        } catch (e: SecretStoreException) {
            Log.w(TAG, "resolveSecret failed key=$key ref=$ref code=${e.code}")
            throw e
        }
        if (value == null) {
            Log.i(TAG, "resolveSecret not found key=$key ref=$ref")
            return null
        }
        Log.i(TAG, "resolveSecret ok key=$key ref=$ref bytes=${SecretStoreRules.valueByteLength(value)}")
        return value
    }

    /** Drops local maps after the engine handle has been destroyed (no callbacks remain). */
    fun close() {
        entries.clear()
    }

    private fun deletePrivate(relPath: String): Int {
        return try {
            val base = workDir.canonicalFile
            val target = File(workDir, relPath).canonicalFile
            if (target != base && !target.path.startsWith(base.path + File.separator)) {
                Log.w(TAG, "deleteEntry private path escapes workDir relPath=$relPath")
                return ERR_INVALID
            }
            when {
                !target.exists() -> {
                    Log.i(TAG, "deleteEntry private idempotent: absent relPath=$relPath")
                    0
                }
                target.isDirectory -> {
                    Log.w(TAG, "deleteEntry private target is a directory relPath=$relPath")
                    ERR_GENERIC
                }
                target.delete() -> {
                    Log.i(TAG, "deleteEntry private removed relPath=$relPath")
                    0
                }
                else -> ERR_GENERIC
            }
        } catch (e: SecurityException) {
            Log.w(TAG, "deleteEntry private denied relPath=$relPath: ${e.message}")
            ERR_PERMISSION
        } catch (t: Throwable) {
            Log.w(TAG, "deleteEntry private failed relPath=$relPath: ${t.javaClass.simpleName}: ${t.message}")
            ERR_GENERIC
        }
    }

    private fun mimeTypeFor(name: String): String {
        val dot = name.lastIndexOf('.')
        if (dot <= 0 || dot == name.length - 1) return DEFAULT_MIME
        val ext = name.substring(dot + 1).lowercase()
        return MimeTypeMap.getSingleton().getMimeTypeFromExtension(ext) ?: DEFAULT_MIME
    }

    /**
     * Finds the entry for closeFile by the full (targetRef, relPath, fd) tuple. When an fd was
     * reused for the same relPath before the older closeFile callback ran, both entries exist;
     * pick the oldest (lowest seq) so the older task is closed first and the newer one stays
     * intact for its own closeFile (L1).
     */
    private fun findEntryForClose(targetRef: String, relPath: String, fd: Int): Entry? =
        entries.values
            .filter { it.targetRef == targetRef && it.relPath == relPath && it.fd == fd }
            .minByOrNull { it.seq }

    companion object {
        private const val TAG = "XdAndroidHostOps"
        const val TARGET_MEDIASORE_DOWNLOADS = "mediastore:downloads"
        const val TARGET_PRIVATE = "private"
        const val DEFAULT_MIME = "application/octet-stream"

        // Negative openWrite codes; libxdhost.so maps them to contract error codes (see file KDoc).
        private const val ERR_GENERIC = HostErr.GENERIC
        private const val ERR_PERMISSION = HostErr.PERMISSION
        private const val ERR_UNSUPPORTED = HostErr.UNSUPPORTED
        private const val ERR_INVALID = HostErr.INVALID
    }
}

/**
 * Pure path rules shared by AndroidHostOps and JVM tests (no Android framework calls).
 * relPath is produced by the engine as relDir + "/" + name with '/' separators.
 */
internal object MediaStorePaths {
    // Environment.DIRECTORY_DOWNLOADS == "Download" on API 29+.
    private const val BASE = "Download/XDownload/"

    /** Returns the MediaStore RELATIVE_PATH ("Download/XDownload/<dir>/") or null if invalid. */
    fun relativePathFor(relPath: String): String? {
        val parts = partsOf(relPath) ?: return null
        val dir = parts.dropLast(1).joinToString("/")
        return if (dir.isEmpty()) BASE else "$BASE$dir/"
    }

    /** Returns the display name (basename) or null if relPath is invalid. */
    fun displayNameFor(relPath: String): String? = partsOf(relPath)?.lastOrNull()

    private fun partsOf(relPath: String): List<String>? {
        val normalized = relPath.replace('\\', '/').trim('/')
        if (normalized.isEmpty()) return null
        val parts = normalized.split('/').filter { it.isNotEmpty() }
        if (parts.isEmpty()) return null
        for (part in parts) {
            if (part == "." || part == ".." || part.indexOf('\u0000') >= 0) return null
        }
        return parts
    }
}
