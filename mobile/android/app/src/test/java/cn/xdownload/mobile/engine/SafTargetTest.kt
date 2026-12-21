package cn.xdownload.mobile.engine

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** JVM tests for pure SAF target/path/URI rules and targetRef dispatch (no Android framework). */
class SafTargetTest {

    private val authority = "com.android.externalstorage.documents"
    private val validRef = "saf:content://$authority/tree/primary%3ADownload%2FXDownload"

    private fun okTarget(ref: String): SafTarget {
        val parsed = SafTarget.parse(ref)
        assertTrue("expected Ok for $ref but was $parsed", parsed is SafParseResult.Ok)
        return (parsed as SafParseResult.Ok).target
    }

    private fun errCode(ref: String): Int {
        val parsed = SafTarget.parse(ref)
        assertTrue("expected Err for $ref but was $parsed", parsed is SafParseResult.Err)
        return (parsed as SafParseResult.Err).code
    }

    @Test
    fun validSafTargetParsesTreeUri() {
        val target = okTarget(validRef)
        assertEquals(authority, target.authority)
        assertEquals("primary:Download/XDownload", target.treeDocumentId)
        assertEquals("content://$authority/tree/primary%3ADownload%2FXDownload", target.treeUri)
        assertEquals(HostErr.INVALID, errCode("saf:"))
    }

    @Test
    fun invalidSafTargetsMapToInvalidCode() {
        val bad = listOf(
            "saf:",
            "saf:  ",
            "saf:content://",
            "saf:content:///tree/x",
            "saf:content://$authority",
            "saf:content://$authority/tree/",
            "saf:content://$authority/document/primary%3ADownload",
            "saf:content://$authority/tree/primary%3ADownload/document/primary%3ADownload%2Fx",
            "saf:content://$authority/tree/primary%3ADownload%2FXDownload/",
            "saf:content://$authority/tree/%ZZ",
            "saf:content://$authority/tree/%2",
            "saf:content://$authority/tree/%FF",
            "saf:content://$authority/tree/primary%3ADownload?x=1",
            "saf:content://$authority/tree/primary%3ADownload#frag",
            "saf:http://$authority/tree/x",
            "saf:content://bad authority/tree/x",
            "saf:content://$authority/tree/primary%3ADownload%2FXDownload ",
            "content://$authority/tree/primary%3ADownload%2FXDownload",
        )
        for (ref in bad) {
            assertEquals("ref=$ref", HostErr.INVALID, errCode(ref))
        }
    }

    @Test
    fun documentUriConstructionMatchesDocumentsContractLayout() {
        assertEquals(
            "content://$authority/tree/primary%3ADownload%2FXDownload/document/primary%3ADownload%2FXDownload%2Fprobe.bin",
            SafUris.documentUri(authority, "primary:Download/XDownload", "primary:Download/XDownload/probe.bin"),
        )
        assertEquals(
            "content://$authority/tree/primary%3ADownload%2FXDownload/document/primary%3ADownload%2FXDownload%2Fsub",
            SafUris.documentUri(authority, "primary:Download/XDownload", "primary:Download/XDownload/sub"),
        )
        assertEquals(
            "content://$authority/tree/primary%3ADownload%2FXDownload",
            SafUris.treeUri(authority, "primary:Download/XDownload"),
        )
        // Spaces and non-ASCII are UTF-8 percent-encoded.
        assertEquals("a%20b%2F%E4%B8%AD.txt", SafUris.percentEncode("a b/中.txt"))
        assertEquals("a b/中.txt", SafUris.percentDecode("a%20b%2F%E4%B8%AD.txt"))
        assertEquals("primary:Download/XDownload", SafUris.percentDecode("primary%3ADownload%2FXDownload"))
        assertEquals("abc", SafUris.percentDecode("abc"))
        assertNull(SafUris.percentDecode("%GG"))
        assertNull(SafUris.percentDecode("abc%2"))
        assertNull(SafUris.percentDecode("%FF"))
        assertNull(SafUris.percentDecode("中"))
    }

    @Test
    fun safeRelPathsAreAccepted() {
        assertEquals(listOf("file.bin"), SafPaths.parts("file.bin"))
        assertEquals(listOf("sub", "dir", "file.txt"), SafPaths.parts("sub/dir/file.txt"))
        assertEquals(listOf("中文目录", "文件 名字.bin"), SafPaths.parts("中文目录/文件 名字.bin"))
        assertEquals(listOf(".hidden"), SafPaths.parts(".hidden"))
    }

    @Test
    fun unsafeRelPathsAreRejected() {
        val bad = listOf(
            "",
            "/",
            "/abs/file.bin",
            "trail/",
            "a//b",
            ".",
            "..",
            "../escape.bin",
            "a/../b.bin",
            "./a.bin",
            "a/./b.bin",
            "a\\b.bin",
            "sub\\file.bin",
            "a:b",
            "a*b",
            "a?b",
            "a\"b",
            "a<b",
            "a>b",
            "a|b",
            "line\nbreak",
            "nul\u0000byte",
            "x".repeat(SafPaths.MAX_SEGMENT_LENGTH + 1),
            "${"d/".repeat(2100)}f",
        )
        for (path in bad) {
            assertNull("path=$path", SafPaths.parts(path))
        }
    }

    @Test
    fun targetRefDispatchKeepsMediaStoreAndAddsSaf() {
        assertEquals(
            HostTargetKind.MEDIASTORE_DOWNLOADS,
            HostTargetRouting.classify("mediastore:downloads"),
        )
        assertEquals(HostTargetKind.PRIVATE, HostTargetRouting.classify("private"))
        assertEquals(HostTargetKind.SAF_TREE, HostTargetRouting.classify(validRef))
        // Empty saf tree still routes to the SAF handler, which maps the parse error to -4.
        assertEquals(HostTargetKind.SAF_TREE, HostTargetRouting.classify("saf:"))
        assertEquals(HostTargetKind.UNSUPPORTED, HostTargetRouting.classify("picker:content://x"))
        assertEquals(HostTargetKind.UNSUPPORTED, HostTargetRouting.classify("mediastore:other"))
        assertEquals(HostTargetKind.UNSUPPORTED, HostTargetRouting.classify(""))
    }

    @Test
    fun mediaStorePathBehaviourUnchanged() {
        // Regression pin: MediaStore rules stay exactly as before the SAF switch was added.
        assertEquals("Download/XDownload/", MediaStorePaths.relativePathFor("file.bin"))
        assertEquals("Download/XDownload/sub/", MediaStorePaths.relativePathFor("sub/file.bin"))
        assertEquals("file.bin", MediaStorePaths.displayNameFor("sub/file.bin"))
        assertNull(MediaStorePaths.relativePathFor("../escape.bin"))
    }
}
