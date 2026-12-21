package cn.xdownload.mobile.engine

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/** 开机续传纯判定单测：只有 BOOT_COMPLETED 且确有未完成下载才允许投递通知。 */
class BootResumeContractTest {

    @Test
    fun bootWithUnfinishedNotifies() {
        assertTrue(BootResumeContract.shouldNotify(BootResumeContract.ACTION_BOOT_COMPLETED, hasUnfinished = true))
    }

    @Test
    fun bootWithoutUnfinishedStaysSilent() {
        assertFalse(BootResumeContract.shouldNotify(BootResumeContract.ACTION_BOOT_COMPLETED, hasUnfinished = false))
    }

    @Test
    fun otherActionsNeverNotify() {
        assertFalse(BootResumeContract.shouldNotify(null, hasUnfinished = true))
        assertFalse(BootResumeContract.shouldNotify("android.intent.action.MY_PACKAGE_REPLACED", hasUnfinished = true))
        assertFalse(BootResumeContract.shouldNotify("", hasUnfinished = true))
    }
}
