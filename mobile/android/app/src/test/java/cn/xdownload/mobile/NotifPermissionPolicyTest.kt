package cn.xdownload.mobile

import org.junit.Assert.assertEquals
import org.junit.Test

/** JVM 单测：通知权限引导判定（首次可请求 / 可说明可重试 / 永久未授予转系统设置）。 */
class NotifPermissionPolicyTest {

    @Test
    fun grantedAlwaysReturnsGranted() {
        assertEquals(
            NotifPermissionGuidance.GRANTED,
            NotifPermissionPolicy.decide(33, granted = true, requestedBefore = true, shouldShowRationale = false),
        )
        assertEquals(
            NotifPermissionGuidance.GRANTED,
            NotifPermissionPolicy.decide(29, granted = true, requestedBefore = false, shouldShowRationale = false),
        )
    }

    @Test
    fun preTiramisuDeniedOpensSystemSettings() {
        assertEquals(
            NotifPermissionGuidance.OPEN_SYSTEM_SETTINGS,
            NotifPermissionPolicy.decide(32, granted = false, requestedBefore = false, shouldShowRationale = false),
        )
    }

    @Test
    fun firstRequestBeforeAnyPromptAsksSystemDialog() {
        assertEquals(
            NotifPermissionGuidance.REQUEST,
            NotifPermissionPolicy.decide(33, granted = false, requestedBefore = false, shouldShowRationale = false),
        )
    }

    @Test
    fun deniedOnceWithRationaleCanAskAgain() {
        assertEquals(
            NotifPermissionGuidance.REQUEST,
            NotifPermissionPolicy.decide(34, granted = false, requestedBefore = true, shouldShowRationale = true),
        )
    }

    @Test
    fun permanentlyDeniedOpensSystemSettings() {
        assertEquals(
            NotifPermissionGuidance.OPEN_SYSTEM_SETTINGS,
            NotifPermissionPolicy.decide(35, granted = false, requestedBefore = true, shouldShowRationale = false),
        )
    }

    @Test
    fun deniedBeforeFlagSavedStillAllowsRequestWhenRationaleShown() {
        // 兼容旧版本未写 requested 标记但系统仍允许说明后请求的情况。
        assertEquals(
            NotifPermissionGuidance.REQUEST,
            NotifPermissionPolicy.decide(35, granted = false, requestedBefore = false, shouldShowRationale = true),
        )
    }
}
