package cn.xdownload.mobile.feature.settings

import cn.xdownload.mobile.contract.ConflictPolicy
import cn.xdownload.mobile.contract.SettingsPatch
import cn.xdownload.mobile.contract.SettingsValues
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class SettingsFormatTest {

    @Test
    fun engineFieldsMatchFrozenSettingKeys() {
        assertEquals(
            listOf(
                "defaultTargetRef",
                "defaultRelDir",
                "conflict",
                "maxConcurrent",
                "connectionsPerTask",
                "globalLimitBps",
            ),
            EngineSettingField.entries.map { it.key.wire },
        )
        assertEquals(
            listOf(true, true, true, true, true, true),
            EngineSettingField.entries.map { it.editable },
        )
    }

    @Test
    fun targetChoicesAcceptPrivateAndMediaStoreAndShowSafReadOnly() {
        assertEquals(true, validTargetChoice("private"))
        assertEquals(true, validTargetChoice("mediastore:downloads"))
        assertEquals(false, validTargetChoice("saf:content://com.example/tree/primary%3ADownload"))
        assertEquals(false, validTargetChoice("foo:bar"))
        assertEquals(false, validTargetChoice(""))
        assertEquals(true, isSafTargetRef("saf:content://com.example/tree/primary%3ADownload"))
        assertEquals(false, isSafTargetRef("private"))
        assertEquals(false, isSafTargetRef("mediastore:downloads"))
        val saf = "saf:content://com.example/tree/primary%3ADownload"
        val patched = SettingsPatch(defaultTargetRef = "mediastore:downloads").applyTo(
            SettingsValues(
                defaultTargetRef = saf,
                defaultRelDir = "",
                conflict = ConflictPolicy.ASK,
                maxConcurrent = 5,
                connectionsPerTask = 32,
                globalLimitBps = 0,
            ),
        )
        assertEquals("mediastore:downloads", patched.defaultTargetRef)
        assertEquals(ConflictPolicy.ASK, patched.conflict)
    }

    @Test
    fun relativeDirectoryNormalizationMirrorsEngineRules() {
        assertEquals("", normalizeRelDir(""))
        assertEquals("", normalizeRelDir("."))
        assertEquals("Download/XDownload", normalizeRelDir("Download\\XDownload\\"))
        assertEquals("a/b", normalizeRelDir("./a//b/"))
        assertNull(normalizeRelDir("../escape"))
        assertNull(normalizeRelDir("a/../b"))
        assertNull(normalizeRelDir("/absolute"))
        assertNull(normalizeRelDir("bad\u0000name"))
    }

    @Test
    fun limitKbConversionRoundsUpAndRejectsOverflow() {
        assertEquals(0L, kbToBps(0))
        assertEquals(1024L, kbToBps(1))
        assertEquals(1L, bpsToKbCeil(1))
        assertEquals(2L, bpsToKbCeil(1500))
        assertEquals(2L, bpsToKbCeil(2048))
        assertEquals(0L, bpsToKbCeil(0))
        assertNull(kbToBps(-1))
        assertNull(kbToBps(MAX_SAFE_JSON_INT))
    }

    @Test
    fun patchAppliesOnlyProvidedKeys() {
        val base = SettingsValues(
            defaultTargetRef = "private",
            defaultRelDir = "",
            conflict = ConflictPolicy.RENAME,
            maxConcurrent = 5,
            connectionsPerTask = 32,
            globalLimitBps = 0,
        )
        val patched = SettingsPatch(conflict = ConflictPolicy.SKIP, maxConcurrent = 8).applyTo(base)
        assertEquals("private", patched.defaultTargetRef)
        assertEquals("", patched.defaultRelDir)
        assertEquals(ConflictPolicy.SKIP, patched.conflict)
        assertEquals(8L, patched.maxConcurrent)
        assertEquals(32L, patched.connectionsPerTask)
        assertEquals(0L, patched.globalLimitBps)
    }
}
