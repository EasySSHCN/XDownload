package cn.xdownload.mobile.feature.newtask

import cn.xdownload.mobile.contract.ConflictPolicy
import cn.xdownload.mobile.contract.ErrorCode
import cn.xdownload.mobile.contract.ErrorObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class NewTaskPolicyTest {

    @Test
    fun hostTargetsAreEverythingExceptPrivate() {
        assertFalse(isHostTargetRef(null))
        assertFalse(isHostTargetRef(""))
        assertFalse(isHostTargetRef("private"))
        assertTrue(isHostTargetRef("mediastore:downloads"))
        assertTrue(isHostTargetRef("saf:content://com.example/tree/primary%3ADownload"))
    }

    @Test
    fun askChoiceIsOfferedForPrivateOnly() {
        val privateChoices = conflictChoicesFor(TARGET_PRIVATE)
        assertTrue(privateChoices.contains(ConflictPolicy.ASK))
        assertEquals(
            listOf(null, ConflictPolicy.ASK, ConflictPolicy.RENAME, ConflictPolicy.OVERWRITE, ConflictPolicy.SKIP),
            privateChoices,
        )
        for (host in listOf(TARGET_MEDIASTORE_DOWNLOADS, "saf:content://com.example/tree/primary%3ADownload")) {
            val choices = conflictChoicesFor(host)
            assertFalse("ask must be removed for host target $host", choices.contains(ConflictPolicy.ASK))
            assertEquals(listOf(null, ConflictPolicy.RENAME, ConflictPolicy.OVERWRITE, ConflictPolicy.SKIP), choices)
        }
    }

    @Test
    fun e04AskMarkerIsDetectedOnlyOnConflictErrors() {
        assertTrue(
            isConflictAskError(
                ErrorObject(ErrorCode.E_CONFLICT, true, "E04_ASK rel_path=a.bin reason=on_disk"),
            ),
        )
        assertFalse(
            isConflictAskError(
                ErrorObject(ErrorCode.E_CONFLICT, true, "destination already exists: a.bin"),
            ),
        )
        assertFalse(
            isConflictAskError(
                ErrorObject(ErrorCode.E_UNSUPPORTED, false, "E04_ASK rel_path=a.bin reason=on_disk"),
            ),
        )
        assertFalse(isConflictAskError(ErrorObject(ErrorCode.E_CONFLICT, true, null)))
        assertFalse(isConflictAskError(null))
    }
}
