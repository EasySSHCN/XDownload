package cn.xdownload.mobile.feature.tasks

import android.content.Context
import cn.xdownload.mobile.R
import cn.xdownload.mobile.contract.ErrorCode
import cn.xdownload.mobile.contract.ErrorObject

/** 错误码 -> 本地化提示文案资源（按 contract ErrorCode 分支，detail 只作附加诊断）。 */
fun errorCodeLabelRes(code: ErrorCode?): Int = when (code) {
    ErrorCode.E_STATE -> R.string.error_E_STATE
    ErrorCode.E_NOT_FOUND -> R.string.error_E_NOT_FOUND
    ErrorCode.E_INVALID -> R.string.error_E_INVALID
    ErrorCode.E_STORAGE_PERMISSION -> R.string.error_E_STORAGE_PERMISSION
    ErrorCode.E_STORAGE_CAPABILITY -> R.string.error_E_STORAGE_CAPABILITY
    ErrorCode.E_STORAGE_COMMIT -> R.string.error_E_STORAGE_COMMIT
    ErrorCode.E_STORAGE_EXPORT -> R.string.error_E_STORAGE_EXPORT
    ErrorCode.E_DISK_FULL -> R.string.error_E_DISK_FULL
    ErrorCode.E_NETWORK -> R.string.error_E_NETWORK
    ErrorCode.E_LIMIT -> R.string.error_E_LIMIT
    ErrorCode.E_CANCELLED -> R.string.error_E_CANCELLED
    ErrorCode.E_UNSUPPORTED -> R.string.error_E_UNSUPPORTED
    ErrorCode.E_CONFLICT -> R.string.error_E_CONFLICT
    ErrorCode.E_INTERNAL -> R.string.error_E_INTERNAL
    ErrorCode.E_PAYLOAD_TOO_LARGE -> R.string.error_E_PAYLOAD_TOO_LARGE
    ErrorCode.E_BAD_RESPONSE -> R.string.error_E_BAD_RESPONSE
    ErrorCode.E_TIMEOUT -> R.string.error_E_TIMEOUT
    ErrorCode.E_VERSION -> R.string.error_E_VERSION
    // v2 追加（errors.v2.json 20 码；2026-12-21 S4 同步）：
    ErrorCode.E_CHECKSUM_MISMATCH -> R.string.error_E_CHECKSUM_MISMATCH
    ErrorCode.E_PROBE_FAILED -> R.string.error_E_PROBE_FAILED
    null -> R.string.error_unknown
}

/**
 * 第二道防线兜底映射（2026-12-21 LEAD 裁定，J4 第 3 次）：
 * engine 侧已按源头分类 probe 全失败 → E_PROBE_FAILED（facade.go summaryLocked
 * 去 v2Mode 门控）；此处再对**任意失败码**的 detail 做关键词兜底——detail 含
 * "probe failed"（scheduler.go:1692 聚合行固定前缀，大小写不敏感）⇒ 展示层按
 * E_PROBE_FAILED 呈现，防其他失败码同类漏映射一起收。20 码内语义安全：
 * E_PROBE_FAILED 本身 retryable=true 且已含本地化文案，不新增码。
 */
fun effectiveDisplayCode(error: ErrorObject?): ErrorCode? {
    if (error == null) return null
    if (error.code == ErrorCode.E_PROBE_FAILED) return error.code
    val detail = error.detail?.lowercase() ?: return error.code
    return if ("probe failed" in detail) ErrorCode.E_PROBE_FAILED else error.code
}

/** 单条错误：本地化原因 + 错误码；有 detail 时追加截断诊断，不以 detail 作为唯一提示。 */
fun formatActionError(context: Context, error: ErrorObject?): String {
    val code = effectiveDisplayCode(error)
    val label = context.getString(errorCodeLabelRes(code))
    val wire = code?.wire ?: context.getString(R.string.error_unknown)
    val base = context.getString(R.string.error_action_failed, label, wire)
    val detail = error?.detail?.trim().orEmpty()
    return if (detail.isEmpty()) base else "$base · ${detail.take(160)}"
}

/** 多条逐项错误：按（兜底后）错误码去重后合并展示。 */
fun formatActionErrors(context: Context, errors: List<ErrorObject>): String {
    if (errors.isEmpty()) return formatActionError(context, null)
    val codes = errors.map { effectiveDisplayCode(it) }.distinct()
    val labels = codes.joinToString("、") { context.getString(errorCodeLabelRes(it)) }
    val wires = codes.joinToString(", ") { it?.wire ?: context.getString(R.string.error_unknown) }
    val base = context.getString(R.string.error_action_failed, labels, wires)
    val detail = errors.firstNotNullOfOrNull { error ->
        error.detail?.trim()?.takeIf { it.isNotEmpty() }
    }
    return if (detail == null) base else "$base · ${detail.take(160)}"
}
