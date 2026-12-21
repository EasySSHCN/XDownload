package cn.xdownload.mobile.feature.newtask

import cn.xdownload.mobile.contract.ChecksumAlgo
import cn.xdownload.mobile.contract.ChecksumSpec
import cn.xdownload.mobile.contract.ConflictPolicy
import cn.xdownload.mobile.contract.ErrorCode
import cn.xdownload.mobile.contract.ErrorObject
import cn.xdownload.mobile.contract.TaskKind

/** Storage target refs used by the new-task sheet (contract strings, frozen). */
internal const val TARGET_PRIVATE = "private"
internal const val TARGET_MEDIASTORE_DOWNLOADS = "mediastore:downloads"

/** Plan A diagnostic marker carried in `E_CONFLICT.detail` when an ask preflight hit. */
internal const val E04_ASK_MARKER = "E04_ASK"

/** Any storage target other than the app-private one is a host-managed target. */
internal fun isHostTargetRef(targetRef: String?): Boolean =
    !targetRef.isNullOrBlank() && targetRef != TARGET_PRIVATE

/**
 * Conflict choices offered on the new-task sheet.  The ask policy is available
 * only for the private target: host targets (mediastore / saf) reject ask with
 * E_UNSUPPORTED (LEAD D2), so the choice is removed instead of shown as a fake
 * option.  `null` keeps the existing "use setting" default.
 */
internal fun conflictChoicesFor(targetRef: String?): List<ConflictPolicy?> =
    if (isHostTargetRef(targetRef)) {
        listOf(null, ConflictPolicy.RENAME, ConflictPolicy.OVERWRITE, ConflictPolicy.SKIP)
    } else {
        listOf(null, ConflictPolicy.ASK, ConflictPolicy.RENAME, ConflictPolicy.OVERWRITE, ConflictPolicy.SKIP)
    }

/**
 * True when the engine response is the conflict=ask preflight (E_CONFLICT with
 * the E04_ASK diagnostic marker), which the sheet turns into the
 * rename / overwrite / skip dialog.
 */
internal fun isConflictAskError(error: ErrorObject?): Boolean =
    error?.code == ErrorCode.E_CONFLICT &&
        error.detail?.contains(E04_ASK_MARKER) == true

/** Checksum algorithms offered by the new-task sheet (frozen v1 ChecksumSpec.algo values). */
internal val CHECKSUM_CHOICES: List<ChecksumAlgo?> =
    listOf(null, ChecksumAlgo.MD5, ChecksumAlgo.SHA1, ChecksumAlgo.SHA256, ChecksumAlgo.SHA512)

/** Digest length in hex characters for one v1 checksum algorithm. */
internal fun checksumHexLength(algo: ChecksumAlgo): Int = when (algo) {
    ChecksumAlgo.MD5 -> 32
    ChecksumAlgo.SHA1 -> 40
    ChecksumAlgo.SHA256 -> 64
    ChecksumAlgo.SHA512 -> 128
}

/**
 * Validates the expected digest input for the selected algorithm: exactly the v1 digest
 * length in hex characters (case-insensitive; surrounding whitespace is ignored).
 */
internal fun isValidChecksumHex(algo: ChecksumAlgo, expected: String): Boolean {
    val v = expected.trim()
    if (v.length != checksumHexLength(algo)) return false
    return v.all { it in '0'..'9' || it in 'a'..'f' || it in 'A'..'F' }
}

/** Trims and lowercases an expected digest (the engine normalises stored values to lowercase). */
internal fun normalizeChecksumHex(expected: String): String = expected.trim().lowercase()

/**
 * Builds the frozen v1 `options.checksum` value. Returns null when no algorithm is selected
 * (no checksum field is sent at all). Throws when the digest does not match the algorithm.
 */
internal fun buildChecksumSpec(algo: ChecksumAlgo?, expected: String): ChecksumSpec? {
    if (algo == null) return null
    require(isValidChecksumHex(algo, expected)) { "invalid checksum digest for ${algo.wire}" }
    return ChecksumSpec(algo = algo, expected = normalizeChecksumHex(expected))
}

/**
 * `task.add` URL kind. Auto leaves `kind` absent so the engine detects `.m3u8` by suffix;
 * forcing HLS sends explicit `kind=hls` (v1 `urls[].kind`) without any Content-Type probing.
 */
internal fun taskUrlKind(forceHls: Boolean): TaskKind? = if (forceHls) TaskKind.HLS else null

/** Outcome of one new-task submission, consumed by the sheet. */
sealed interface NewTaskSubmitResult {
    /** Tasks were created (count may be zero for an empty selection). */
    data class Added(val count: Int) : NewTaskSubmitResult

    /** E_CONFLICT with E04_ASK: show the rename / overwrite / skip dialog. */
    data object AskConflict : NewTaskSubmitResult

    /** Any other failure; the caller already placed the localised error in errorText. */
    data object Failed : NewTaskSubmitResult
}
