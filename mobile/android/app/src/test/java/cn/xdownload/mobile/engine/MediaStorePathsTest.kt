package cn.xdownload.mobile.engine

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

/** JVM tests for the pure MediaStore path rules used by AndroidHostOps (no Android framework). */
class MediaStorePathsTest {

    @Test
    fun rootFileMapsToXDownloadDirectory() {
        assertEquals("Download/XDownload/", MediaStorePaths.relativePathFor("file.bin"))
        assertEquals("file.bin", MediaStorePaths.displayNameFor("file.bin"))
    }

    @Test
    fun nestedRelPathKeepsSubdirectories() {
        assertEquals("Download/XDownload/sub/dir/", MediaStorePaths.relativePathFor("sub/dir/file.txt"))
        assertEquals("file.txt", MediaStorePaths.displayNameFor("sub/dir/file.txt"))
    }

    @Test
    fun slashNormalization() {
        assertEquals("Download/XDownload/sub/", MediaStorePaths.relativePathFor("\\sub\\file.bin"))
        assertEquals("file.bin", MediaStorePaths.displayNameFor("/sub/file.bin"))
    }

    @Test
    fun traversalAndEmptyPathsAreRejected() {
        assertNull(MediaStorePaths.relativePathFor("../escape.bin"))
        assertNull(MediaStorePaths.displayNameFor("a/../b.bin"))
        assertNull(MediaStorePaths.relativePathFor("a/./b.bin"))
        assertNull(MediaStorePaths.relativePathFor(""))
        assertNull(MediaStorePaths.relativePathFor("///"))
        assertNull(MediaStorePaths.displayNameFor("bad\u0000name.bin"))
    }
}
