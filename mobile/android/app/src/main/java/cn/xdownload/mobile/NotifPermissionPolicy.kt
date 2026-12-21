package cn.xdownload.mobile

/** 通知权限引导动作（P2 收口 inc1：永久未授予时不再重复无效的系统请求框）。 */
enum class NotifPermissionGuidance {
    /** 已授予。 */
    GRANTED,

    /** 可继续弹系统运行期授权框（首次，或系统仍允许说明后重试）。 */
    REQUEST,

    /** 系统不再弹授权框（永久拒绝/用户关闭）或 Android 13 以下：跳到系统通知设置页。 */
    OPEN_SYSTEM_SETTINGS,
}

/**
 * 纯判定：Android 13+ 首次请求前 / `shouldShowRequestPermissionRationale=true` 时走运行期授权，
 * 其余未授予情形走系统通知设置（`requestedBefore && !shouldShowRationale` 即永久未授予）。
 */
object NotifPermissionPolicy {
    const val TIRAMISU_SDK = 33

    fun decide(
        sdkInt: Int,
        granted: Boolean,
        requestedBefore: Boolean,
        shouldShowRationale: Boolean,
    ): NotifPermissionGuidance = when {
        granted -> NotifPermissionGuidance.GRANTED
        sdkInt < TIRAMISU_SDK -> NotifPermissionGuidance.OPEN_SYSTEM_SETTINGS
        !requestedBefore || shouldShowRationale -> NotifPermissionGuidance.REQUEST
        else -> NotifPermissionGuidance.OPEN_SYSTEM_SETTINGS
    }
}
