package cn.xdownload.mobile.feature.tasks

import cn.xdownload.mobile.R
import cn.xdownload.mobile.contract.ErrorCode
import cn.xdownload.mobile.contract.ErrorObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class TaskErrorTextTest {

    @Test
    fun everyErrorCodeMapsToDistinctLocalizedLabel() {
        val labelRes = ErrorCode.values().map { errorCodeLabelRes(it) }
        assertEquals(ErrorCode.values().size, labelRes.distinct().size)
        assertTrue(labelRes.isNotEmpty())
    }

    @Test
    fun nullErrorCodeFallsBackToUnknown() {
        assertEquals(R.string.error_unknown, errorCodeLabelRes(null))
    }

    /** J4 第 3 次修复第二道防线：任意失败码的 detail 含 "probe failed" ⇒ E_PROBE_FAILED。 */
    @Test
    fun detailContainingProbeFailedFallsBackToProbeFailedCode() {
        val internal = ErrorObject(ErrorCode.E_INTERNAL, retryable = true, detail = "probe failed on all 1 uri(s): connection refused")
        assertEquals(ErrorCode.E_PROBE_FAILED, effectiveDisplayCode(internal))
        // 大小写不敏感
        val mixed = ErrorObject(ErrorCode.E_NETWORK, retryable = true, detail = "Probe Failed on all 2 uri(s)")
        assertEquals(ErrorCode.E_PROBE_FAILED, effectiveDisplayCode(mixed))
        // 已是 E_PROBE_FAILED 保持不变
        val probe = ErrorObject(ErrorCode.E_PROBE_FAILED, retryable = true, detail = "request stage refused")
        assertEquals(ErrorCode.E_PROBE_FAILED, effectiveDisplayCode(probe))
        // 其他 detail 不受影响
        val other = ErrorObject(ErrorCode.E_INTERNAL, retryable = true, detail = "unexpected state transition")
        assertEquals(ErrorCode.E_INTERNAL, effectiveDisplayCode(other))
        assertEquals(ErrorCode.E_INTERNAL, effectiveDisplayCode(ErrorObject(ErrorCode.E_INTERNAL, retryable = true, detail = null)))
    }
}
