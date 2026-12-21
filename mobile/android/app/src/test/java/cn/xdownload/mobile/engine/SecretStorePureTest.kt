package cn.xdownload.mobile.engine

import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import java.util.Base64

/**
 * JVM tests for the pure parts of the encrypted secret store (envelope codec, ref/value rules).
 * The Android Keystore / SharedPreferences path is not exercised here; it stays UNVERIFIED until
 * a device run.
 */
class SecretStorePureTest {

    private val iv12 = ByteArray(SecretEnvelope.IV_BYTES) { (it + 1).toByte() }
    private val tag16 = ByteArray(SecretEnvelope.TAG_BYTES) { (0x40 + it).toByte() }
    private val ct20 = ByteArray(20) { (0x20 + it).toByte() }

    private fun ok(encoded: String): SecretEnvelopeResult.Ok {
        val result = SecretEnvelope.decode(encoded)
        assertTrue("expected Ok for $encoded but was $result", result is SecretEnvelopeResult.Ok)
        return result as SecretEnvelopeResult.Ok
    }

    private fun err(encoded: String?, expected: SecretStoreException.Code, label: String = "") {
        val result = SecretEnvelope.decode(encoded)
        assertTrue("expected Err for ${label.ifEmpty { encoded }} but was $result", result is SecretEnvelopeResult.Err)
        assertEquals("code for ${label.ifEmpty { encoded }}", expected, (result as SecretEnvelopeResult.Err).code)
    }

    private fun expectStoreError(expected: SecretStoreException.Code, block: () -> Unit) {
        try {
            block()
            fail("expected SecretStoreException($expected)")
        } catch (e: SecretStoreException) {
            assertEquals(expected, e.code)
        }
    }

    @Test
    fun envelopeRoundTrip() {
        val encoded = SecretEnvelope.encode(iv12, ct20 + tag16)
        assertTrue(encoded.startsWith("v1:"))
        val decoded = ok(encoded)
        assertEquals(SecretEnvelope.VERSION, decoded.version)
        assertArrayEquals(iv12, decoded.iv)
        assertArrayEquals(ct20 + tag16, decoded.ciphertext)
    }

    @Test
    fun envelopeLayoutIsVersionBase64IvBase64Ciphertext() {
        val encoder = Base64.getEncoder()
        val encoded = SecretEnvelope.encode(iv12, ct20)
        assertEquals("v1:${encoder.encodeToString(iv12)}:${encoder.encodeToString(ct20)}", encoded)
        val parts = encoded.split(":")
        assertEquals(3, parts.size)
        assertEquals("v1", parts[0])
        assertArrayEquals(iv12, Base64.getDecoder().decode(parts[1]))
        assertArrayEquals(ct20, Base64.getDecoder().decode(parts[2]))
    }

    @Test
    fun emptyPlaintextIsOnlyTheTagAndIsAccepted() {
        val decoded = ok(SecretEnvelope.encode(iv12, tag16))
        assertEquals(SecretEnvelope.TAG_BYTES, decoded.ciphertext.size)
        assertArrayEquals(tag16, decoded.ciphertext)
    }

    @Test
    fun corruptedOrMalformedEnvelopesAreRejected() {
        val goodIv = Base64.getEncoder().encodeToString(iv12)
        val goodCt = Base64.getEncoder().encodeToString(ct20)
        val shortIv = Base64.getEncoder().encodeToString(ByteArray(11))
        val longIv = Base64.getEncoder().encodeToString(ByteArray(13))
        val shortCt = Base64.getEncoder().encodeToString(ByteArray(15))
        val c = SecretStoreException.Code.CORRUPT_ENVELOPE

        err(null, c, "null")
        err("", c, "empty")
        err("v1", c, "single part")
        err("v1:$goodIv", c, "two parts")
        err("v1:$goodIv:$goodCt:extra", c, "four parts")
        err("x1:$goodIv:$goodCt", c, "bad version tag")
        err("1:$goodIv:$goodCt", c, "missing v prefix")
        err("v1:!!!!:$goodCt", c, "bad iv base64")
        err("v1:$goodIv:!!!!", c, "bad ciphertext base64")
        err("v1::$goodCt", c, "empty iv")
        err("v1:$goodIv:", c, "empty ciphertext")
        err("v1:$shortIv:$goodCt", c, "11-byte iv")
        err("v1:$longIv:$goodCt", c, "13-byte iv")
        err("v1:$goodIv:$shortCt", c, "15-byte ciphertext (no full tag)")
        err("v1: $goodIv:$goodCt", c, "iv with whitespace")
        err("v1:$goodIv:$goodCt\n", c, "trailing newline")
        err("v1:$goodIv:$goodCt=broken", c, "extra base64 padding tail")
    }

    @Test
    fun unknownVersionTagIsReportedSeparately() {
        val encoder = Base64.getEncoder()
        val v2 = "v2:${encoder.encodeToString(iv12)}:${encoder.encodeToString(ct20)}"
        err(v2, SecretStoreException.Code.UNSUPPORTED_ENVELOPE_VERSION)
        val v10 = "v10:${encoder.encodeToString(iv12)}:${encoder.encodeToString(ct20)}"
        err(v10, SecretStoreException.Code.UNSUPPORTED_ENVELOPE_VERSION)
        // A tag that is not v<digits> is corruption, not an unsupported version.
        err("vx:${encoder.encodeToString(iv12)}:${encoder.encodeToString(ct20)}", SecretStoreException.Code.CORRUPT_ENVELOPE)
    }

    @Test
    fun ciphertextLengthBounds() {
        val maxCt = ByteArray(SecretEnvelope.MAX_CIPHERTEXT_BYTES)
        val decoded = ok(SecretEnvelope.encode(iv12, maxCt))
        assertEquals(SecretEnvelope.MAX_CIPHERTEXT_BYTES, decoded.ciphertext.size)
        val tooLong = ByteArray(SecretEnvelope.MAX_CIPHERTEXT_BYTES + 1)
        val encoded = "v1:${Base64.getEncoder().encodeToString(iv12)}:${Base64.getEncoder().encodeToString(tooLong)}"
        err(encoded, SecretStoreException.Code.CORRUPT_ENVELOPE, "ciphertext over max")
    }

    @Test
    fun refValidation() {
        val valid = listOf("a", "xd_secret_v1", "headers.ref-1", "A.B_C-9", "0", "a".repeat(128))
        for (ref in valid) assertTrue("expected valid: $ref", SecretStoreRules.isValidRef(ref))

        val invalid = listOf(
            "",
            " ",
            "a".repeat(129),
            "a b",
            "a/b",
            "a\\b",
            "a:b",
            "a@b",
            "a+b",
            "a=b",
            "a,b",
            "ref\n",
            "ref\u0000",
            "中文",
            "réf",
            "ref#1",
            "ref?x",
            "ref%20",
            "ref:name",
            "ref .x",
        )
        for (ref in invalid) assertFalse("expected invalid: ${ref.replace("\n", "\\n").replace("\u0000", "\\0")}", SecretStoreRules.isValidRef(ref))
    }

    @Test
    fun onlyHeadersAndProxyKeysAreAccepted() {
        assertTrue(SecretStoreRules.isValidKey("headers"))
        assertTrue(SecretStoreRules.isValidKey("proxy"))
        assertFalse(SecretStoreRules.isValidKey(""))
        assertFalse(SecretStoreRules.isValidKey("Headers"))
        assertFalse(SecretStoreRules.isValidKey("HTTP_PROXY"))
        assertFalse(SecretStoreRules.isValidKey("headers "))
        assertFalse(SecretStoreRules.isValidKey("url"))
    }

    @Test
    fun valueLimitIsMeasuredInUtf8Bytes() {
        val max = SecretStoreRules.MAX_VALUE_BYTES
        val asciiMax = "a".repeat(max)
        assertEquals(max, SecretStoreRules.valueByteLength(asciiMax))
        SecretStoreRules.checkValue(asciiMax)

        expectStoreError(SecretStoreException.Code.VALUE_TOO_LARGE) {
            SecretStoreRules.checkValue("a".repeat(max + 1))
        }

        // '中' is 3 UTF-8 bytes: 21845 * 3 = 65535 (ok), 21846 * 3 = 65538 (too large).
        val multibyteOk = "中".repeat(max / 3)
        assertTrue(SecretStoreRules.valueByteLength(multibyteOk) <= max)
        SecretStoreRules.checkValue(multibyteOk)

        expectStoreError(SecretStoreException.Code.VALUE_TOO_LARGE) {
            SecretStoreRules.checkValue("中".repeat(max / 3 + 1))
        }
    }

    @Test
    fun emptyValueIsAllowedAndNulIsRejected() {
        SecretStoreRules.checkValue("")
        assertEquals(0, SecretStoreRules.valueByteLength(""))
        expectStoreError(SecretStoreException.Code.INVALID_VALUE) {
            SecretStoreRules.checkValue("{\"X-Test\":\"a\u0000b\"}")
        }
        expectStoreError(SecretStoreException.Code.INVALID_VALUE) {
            SecretStoreRules.checkValue("\u0000")
        }
    }
}
