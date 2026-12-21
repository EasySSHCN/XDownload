package cn.xdownload.mobile.feature.newtask

import cn.xdownload.mobile.contract.ChecksumAlgo
import cn.xdownload.mobile.contract.TaskKind
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class NewTaskOptionsTest {

    @Test
    fun checksumChoicesCoverFourAlgorithmsPlusOff() {
        assertEquals(
            listOf(null, ChecksumAlgo.MD5, ChecksumAlgo.SHA1, ChecksumAlgo.SHA256, ChecksumAlgo.SHA512),
            CHECKSUM_CHOICES,
        )
        assertEquals(32, checksumHexLength(ChecksumAlgo.MD5))
        assertEquals(40, checksumHexLength(ChecksumAlgo.SHA1))
        assertEquals(64, checksumHexLength(ChecksumAlgo.SHA256))
        assertEquals(128, checksumHexLength(ChecksumAlgo.SHA512))
    }

    @Test
    fun hexValidationChecksLengthCharsAndCase() {
        val md5 = "0123456789abcdef0123456789ABCDEF"
        assertTrue(isValidChecksumHex(ChecksumAlgo.MD5, md5))
        assertTrue(isValidChecksumHex(ChecksumAlgo.MD5, "  $md5  "))
        assertFalse(isValidChecksumHex(ChecksumAlgo.MD5, md5.dropLast(1)))
        assertFalse(isValidChecksumHex(ChecksumAlgo.MD5, md5 + "0"))
        assertFalse(isValidChecksumHex(ChecksumAlgo.MD5, "z" + md5.drop(1)))
        assertFalse(isValidChecksumHex(ChecksumAlgo.MD5, ""))
        assertTrue(isValidChecksumHex(ChecksumAlgo.SHA1, "3f3bc63d50b48a949bcf04cc23703cbc047666f3"))
        assertTrue(isValidChecksumHex(ChecksumAlgo.SHA256, "4dd90da9d988d39aaf1a23d2f73bfbf435f09abdb4aaf197f2d4e339b163d5f4"))
        assertTrue(
            isValidChecksumHex(
                ChecksumAlgo.SHA512,
                "971d95a45b720e2e09e3b85b3352d73050a289b8791fe1d3930dfa6ff4c27d8a" +
                    "1e62ce60b5598fb0dd06990ed21a9851a16864bb07d5c2fa2a58f5e36eb63476",
            ),
        )
        // wrong length for the selected algorithm is rejected even when hex
        assertFalse(isValidChecksumHex(ChecksumAlgo.SHA1, md5))
        assertFalse(isValidChecksumHex(ChecksumAlgo.SHA512, md5))
    }

    @Test
    fun buildChecksumSpecNormalizesAndOmitsWhenOff() {
        assertNull(buildChecksumSpec(null, "whatever"))
        val spec = buildChecksumSpec(ChecksumAlgo.SHA256, "  ABCDabcdABCDabcdABCDabcdABCDabcdABCDabcdABCDabcdABCDabcdABCDabcd  ")
        assertEquals(ChecksumAlgo.SHA256, spec!!.algo)
        assertEquals("abcdabcdabcdabcdabcdabcdabcdabcdabcdabcdabcdabcdabcdabcdabcdabcd", spec.expected)
        var threw = false
        try {
            buildChecksumSpec(ChecksumAlgo.MD5, "abc")
        } catch (e: RuntimeException) {
            threw = true
        }
        assertTrue("invalid digest must not produce a ChecksumSpec", threw)
    }

    @Test
    fun forceHlsMapsToExplicitV1UrlKindOnlyWhenSelected() {
        assertNull(taskUrlKind(false))
        assertEquals(TaskKind.HLS, taskUrlKind(true))
        assertEquals("hls", taskUrlKind(true)!!.wire)
    }
}
