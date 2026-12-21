package cn.xdownload.mobile.feature.settings

import androidx.annotation.StringRes
import cn.xdownload.mobile.R
import cn.xdownload.mobile.contract.ConflictPolicy
import cn.xdownload.mobile.contract.SettingsPatch
import cn.xdownload.mobile.contract.SettingsValues

/** JSON 安全整数上界（contract §3.1），全局限速换算时同样遵守。 */
internal const val MAX_SAFE_JSON_INT = 9007199254740991L

/**
 * Mirrors enginefacade.cleanRelDir for the editable relative subfolder:
 * backslashes become '/', '.' and empty segments are dropped, '..' or an absolute
 * leading slash is rejected, and NUL is rejected. Returns the normalized value or null.
 */
internal fun normalizeRelDir(input: String): String? {
    if (input.indexOf('\u0000') >= 0) return null
    val normalized = input.replace('\\', '/')
    val rawSegments = normalized.split('/')
    if (rawSegments.any { it == ".." }) return null
    if (normalized.startsWith('/')) return null
    val segments = rawSegments.filter { it.isNotEmpty() && it != "." }
    return segments.joinToString("/")
}

/** Converts an integer KB/s limit to the contract's bytes/second value; null means invalid input. */
internal fun kbToBps(kb: Long): Long? {
    if (kb < 0 || kb > MAX_SAFE_JSON_INT / 1024L) return null
    return kb * 1024L
}

/** Engine scheduler rounds non-zero limits UP to whole KB/s; this mirrors the display conversion. */
internal fun bpsToKbCeil(bps: Long): Long {
    if (bps <= 0L) return 0L
    return bps / 1024L + if (bps % 1024L == 0L) 0L else 1L
}

/** Applies the non-null keys of a typed patch for optimistic UI state. */
internal fun SettingsPatch.applyTo(base: SettingsValues): SettingsValues = SettingsValues(
    defaultTargetRef = defaultTargetRef ?: base.defaultTargetRef,
    defaultRelDir = defaultRelDir ?: base.defaultRelDir,
    conflict = conflict ?: base.conflict,
    maxConcurrent = maxConcurrent ?: base.maxConcurrent,
    connectionsPerTask = connectionsPerTask ?: base.connectionsPerTask,
    globalLimitBps = globalLimitBps ?: base.globalLimitBps,
)

/** Target refs editable from the settings page (SAF URIs are shown read-only). */
internal const val TARGET_REF_PRIVATE = "private"
internal const val TARGET_REF_MEDIASTORE_DOWNLOADS = "mediastore:downloads"

/** True only for the two choices the settings page submits. */
internal fun validTargetChoice(value: String): Boolean =
    value == TARGET_REF_PRIVATE || value == TARGET_REF_MEDIASTORE_DOWNLOADS

/** True when the current value is a SAF tree URI (kept visible but not editable here). */
internal fun isSafTargetRef(value: String): Boolean = value.startsWith("saf:")

@StringRes
internal fun conflictPolicyLabelRes(policy: ConflictPolicy): Int = when (policy) {
    ConflictPolicy.ASK -> R.string.settings_conflict_ask
    ConflictPolicy.OVERWRITE -> R.string.settings_conflict_overwrite
    ConflictPolicy.RENAME -> R.string.settings_conflict_rename
    ConflictPolicy.SKIP -> R.string.settings_conflict_skip
}
