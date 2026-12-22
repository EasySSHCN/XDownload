package cn.xdownload.mobile.engine

import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Test

/**
 * P2 H-04 D1/D2 宿主侧 mock 单测（LEAD 2026-12-20 18:20 方案 B 条件①）。
 *
 * 用 fake [HostGateway] 构造 provider 侧行为，覆盖 P1 safops 1747 无法在真机上构造的两个
 * DEFERRED 分支（见 mobile/docs/p1/p1-review-criteria.md §5/§5.1）：
 *  - D1：provider 对 SAF 操作抛 UnsupportedOperationException → openWriteSaf / deleteEntrySaf
 *    的 catch 映射为 -3（ERR_UNSUPPORTED，libxdhost -> E_UNSUPPORTED）；
 *  - D2：deleteDocument 返回 false 且文档仍存在 → in-memory 与树遍历两条复查路径均返回
 *    -1（ERR_GENERIC，retryable）；返回 false 但文档已被并发移除 → 幂等 0（H2）。
 *
 * 纯 JVM：不依赖 Robolectric/Mockito/网络；Android 侧仅触碰编译期内联常量与 android.util.Log
 * （unitTests.isReturnDefaultValues=true 时为 no-op）。设备侧行为不变（FrameworkHostGateway
 * 与 P1 safops 1747 冻结实现逐调用一致）。
 */
class AndroidHostOpsSafBranchTest {

    private val treeRef =
        "saf:content://com.android.externalstorage.documents/tree/primary%3ADownload%2FXDownload"
    private val rootDocId = ROOT_DOC_ID

    private companion object {
        const val ROOT_DOC_ID = "primary:Download/XDownload"
    }

    /** In-memory DocumentsProvider stand-in for the SAF branches under test. */
    private class FakeSafGateway : HostGateway {
        val children = LinkedHashMap<String, MutableList<SafChildRow>>()
        val existingUris = LinkedHashSet<String>()
        var failQueryWithUoe = false
        var deleteFalseKeepDoc = false
        var deleteFalseDocGone = false
        var deleteFalseAbortMode = false
        private var createdSeq = 0

        private fun docIdOf(uri: String): String? = SafUris.documentIdFromUri(uri)

        private fun removeFromModel(uri: String) {
            val docId = docIdOf(uri)
            if (docId != null) {
                children.values.forEach { it.removeAll { r -> r.documentId == docId } }
            }
            existingUris.remove(uri)
        }

        override fun queryChildren(treeUri: String, parentDocumentId: String): List<SafChildRow>? {
            if (failQueryWithUoe) throw UnsupportedOperationException("provider refuses listing")
            return children[parentDocumentId]?.toList()
        }

        override fun queryDocumentExists(documentUri: String): Boolean = documentUri in existingUris

        override fun createDocument(parentUri: String, mime: String, name: String): String? {
            if (failQueryWithUoe) throw UnsupportedOperationException("provider refuses create")
            createdSeq += 1
            val docId = "doc$createdSeq-$name"
            val uri = SafUris.documentUri("com.android.externalstorage.documents", ROOT_DOC_ID, docId)
            existingUris.add(uri)
            children.getOrPut(ROOT_DOC_ID) { mutableListOf() }.add(SafChildRow(docId, name, mime))
            return uri
        }

        override fun deleteDocument(documentUri: String): Boolean = when {
            deleteFalseKeepDoc -> false // provider refused, document remains (D2)
            deleteFalseDocGone -> { removeFromModel(documentUri); false } // refused, gone concurrently
            deleteFalseAbortMode -> false // abort path, H2 idempotent
            else -> { removeFromModel(documentUri); true }
        }

        override fun openFileDescriptor(uriString: String, mode: String): Int = 100

        override fun insertPendingDownload(displayName: String, mime: String, relativePath: String): String =
            throw IllegalStateException("MediaStore path not used in SAF tests")

        override fun updateIsPendingZero(uriString: String): Int =
            throw IllegalStateException("MediaStore path not used in SAF tests")

        override fun deleteRow(uriString: String): Int =
            throw IllegalStateException("MediaStore path not used in SAF tests")

        override fun queryDownloadIds(relativePath: String, displayName: String): List<String> =
            throw IllegalStateException("MediaStore path not used in SAF tests")
    }

    private fun newOps(gateway: FakeSafGateway): AndroidHostOps =
        AndroidHostOps(workDir = File(System.getProperty("java.io.tmpdir")), secretStore = null, gateway = gateway)

    // ---------- D1: provider UnsupportedOperationException -> catch -> -3 ----------

    @Test
    fun openWriteSaf_providerUoe_returnsMinus3() {
        val gw = FakeSafGateway().apply { failQueryWithUoe = true }
        val ops = newOps(gw)
        assertEquals(HostErr.UNSUPPORTED, ops.openWrite(treeRef, "logs/a.txt", 0))
        // Rollback path must not touch the provider after the mapped failure.
        assertEquals(0, gw.existingUris.size)
    }

    @Test
    fun deleteEntrySaf_treePath_providerUoe_returnsMinus3() {
        val gw = FakeSafGateway().apply { failQueryWithUoe = true }
        val ops = newOps(gw)
        assertEquals(HostErr.UNSUPPORTED, ops.deleteEntry(treeRef, "logs/a.txt"))
    }

    // ---------- D2: deleteDocument=false + document still present -> retryable -1 ----------

    @Test
    fun deleteEntrySaf_inMemoryDeleteFalseStillExists_returnsMinus1_thenRetrySucceeds() {
        val gw = FakeSafGateway()
        val ops = newOps(gw)
        assertEquals(100, ops.openWrite(treeRef, "a.txt", 0))
        gw.deleteFalseKeepDoc = true
        assertEquals(HostErr.GENERIC, ops.deleteEntry(treeRef, "a.txt"))
        // Provider refuses again, then accepts: entry retained for retry (M6-style semantics).
        gw.deleteFalseKeepDoc = false
        assertEquals(0, ops.deleteEntry(treeRef, "a.txt"))
        assertFalse(gw.existingUris.isNotEmpty())
    }

    @Test
    fun deleteEntrySaf_treePathDeleteFalseStillThere_returnsMinus1_thenAbsentIsIdempotentZero() {
        val gw = FakeSafGateway()
        val ops = newOps(gw)
        gw.children[rootDocId] = mutableListOf(SafChildRow("doc1-a.txt", "a.txt", "text/plain"))
        gw.deleteFalseKeepDoc = true
        assertEquals(HostErr.GENERIC, ops.deleteEntry(treeRef, "a.txt"))
        // Provider later removes it concurrently: deleteDocument=false + absent -> idempotent 0.
        gw.deleteFalseKeepDoc = false
        gw.deleteFalseDocGone = true
        assertEquals(0, ops.deleteEntry(treeRef, "a.txt"))
    }

    // ---------- D2: deleteDocument=false but document gone -> idempotent 0 ----------

    @Test
    fun deleteEntrySaf_inMemoryDeleteFalseDocGone_idempotentZero() {
        val gw = FakeSafGateway()
        val ops = newOps(gw)
        assertEquals(100, ops.openWrite(treeRef, "a.txt", 0))
        gw.deleteFalseDocGone = true
        assertEquals(0, ops.deleteEntry(treeRef, "a.txt"))
    }

    @Test
    fun deleteEntrySaf_treePathDeleteFalseGone_idempotentZero() {
        val gw = FakeSafGateway()
        val ops = newOps(gw)
        gw.children[rootDocId] = mutableListOf(SafChildRow("doc1-a.txt", "a.txt", "text/plain"))
        gw.deleteFalseDocGone = true
        assertEquals(0, ops.deleteEntry(treeRef, "a.txt"))
    }

    // ---------- H2 regression: closeFile(abort) with deleteDocument=false stays 0 ----------

    @Test
    fun closeFileSaf_abortWithDeleteFalse_returnsZero() {
        val gw = FakeSafGateway()
        val ops = newOps(gw)
        val fd = ops.openWrite(treeRef, "a.txt", 0)
        assertEquals(100, fd)
        gw.deleteFalseAbortMode = true
        assertEquals(0, ops.closeFile(treeRef, "a.txt", fd, commit = false, finalSize = 4096))
    }

    // ---------- Happy-path sanity: openWrite hands the fake fd to the engine ----------

    @Test
    fun openWriteSaf_happyPath_returnsDetachedFd() {
        val gw = FakeSafGateway()
        val ops = newOps(gw)
        assertEquals(100, ops.openWrite(treeRef, "a.txt", 4096))
        assertEquals(0, ops.closeFile(treeRef, "a.txt", 100, commit = true, finalSize = 4096))
    }
}
