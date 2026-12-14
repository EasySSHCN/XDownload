package cn.xdownload.mobile

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * P2-20261211：SAF 路径推导的 JVM 单测（`:app:testDebugUnitTest`）。
 *
 * 覆盖复审点：tree 相对段含 `..` 必须拒绝、normalize 后必须仍在卷根内、
 * 以及壳侧「返回前校验映射结果在已记录 tree 根内」所用的 [SafPathMapper.isWithin]。
 */
class SafPathMapperTest {

    private val primary = "/storage/emulated/0"

    // ---------------------------------------------------------------- 正常映射

    @Test
    fun join_underRoot_returnsAbsolutePath() {
        val r = SafPathMapper.join(primary, "Download/x")
        assertTrue(r is SafPathMapper.Result.Ok)
        assertEquals("/storage/emulated/0/Download/x", (r as SafPathMapper.Result.Ok).path)
    }

    @Test
    fun join_emptyRel_returnsRootItself() {
        val r = SafPathMapper.join(primary, "")
        assertTrue(r is SafPathMapper.Result.Ok)
        assertEquals(primary, (r as SafPathMapper.Result.Ok).path)
        // rel == null 与空串同义（provider 不回相对段）
        assertEquals(SafPathMapper.Result.Ok(primary), SafPathMapper.join(primary, null))
    }

    @Test
    fun join_extraSlashes_areNormalizedAndStayUnderRoot() {
        // provider 偶发 `primary:/Download//x/`：多写分隔符不应判失败，也不应跑出卷根
        val r = SafPathMapper.join("$primary/", "//Download//x//")
        assertTrue(r is SafPathMapper.Result.Ok)
        assertEquals("/storage/emulated/0/Download/x", (r as SafPathMapper.Result.Ok).path)
    }

    @Test
    fun join_removableVolume_keepsVolumeRoot() {
        val r = SafPathMapper.join("/storage/1A2B-3C4D", "foo")
        assertTrue(r is SafPathMapper.Result.Ok)
        assertEquals("/storage/1A2B-3C4D/foo", (r as SafPathMapper.Result.Ok).path)
    }

    // ---------------------------------------------------------------- 路径穿越

    @Test
    fun join_dotDotSegment_isRejected() {
        val r = SafPathMapper.join(primary, "../data/x")
        assertTrue(r is SafPathMapper.Result.Fail)
        assertEquals(SafPathMapper.FailReason.TRAVERSAL, (r as SafPathMapper.Result.Fail).reason)
    }

    @Test
    fun join_dotDotInMiddle_isRejected() {
        // `Download/../..` 归一后看似无害（= 卷根），但仍是穿越写法 → 归一前拒绝
        val r = SafPathMapper.join(primary, "Download/../..")
        assertTrue(r is SafPathMapper.Result.Fail)
        assertEquals(SafPathMapper.FailReason.TRAVERSAL, (r as SafPathMapper.Result.Fail).reason)
    }

    @Test
    fun join_bareDotDot_isRejected() {
        val r = SafPathMapper.join(primary, "..")
        assertTrue(r is SafPathMapper.Result.Fail)
        assertEquals(SafPathMapper.FailReason.TRAVERSAL, (r as SafPathMapper.Result.Fail).reason)
    }

    @Test
    fun join_dotDotWithSlashes_isRejected() {
        val r = SafPathMapper.join(primary, "/../etc")
        assertTrue(r is SafPathMapper.Result.Fail)
        assertEquals(SafPathMapper.FailReason.TRAVERSAL, (r as SafPathMapper.Result.Fail).reason)
    }

    @Test
    fun join_dotSegments_areAllowedAndCollapse() {
        // 单点段不是穿越，normalize 收敛即可
        val r = SafPathMapper.join(primary, "./Download/./x")
        assertTrue(r is SafPathMapper.Result.Ok)
        assertEquals("/storage/emulated/0/Download/x", (r as SafPathMapper.Result.Ok).path)
    }

    // ---------------------------------------------------------------- 卷根为空 / 非法

    @Test
    fun join_emptyRoot_isRejected() {
        val r = SafPathMapper.join("  ", "Download")
        assertTrue(r is SafPathMapper.Result.Fail)
        assertEquals(SafPathMapper.FailReason.EMPTY_ROOT, (r as SafPathMapper.Result.Fail).reason)
    }

    @Test
    fun join_nulByte_isRejected() {
        val r = SafPathMapper.join(primary, "Down\u0000load")
        assertTrue(r is SafPathMapper.Result.Fail)
        assertEquals(SafPathMapper.FailReason.INVALID_PATH, (r as SafPathMapper.Result.Fail).reason)
    }

    // ---------------------------------------------------------------- 前缀校验（授权根）

    @Test
    fun isWithin_samePath_true() {
        assertTrue(SafPathMapper.isWithin(primary, primary))
    }

    @Test
    fun isWithin_child_true() {
        assertTrue(SafPathMapper.isWithin("$primary/Download", "$primary/Download/x"))
    }

    @Test
    fun isWithin_siblingPrefix_false() {
        // 字符串前缀会误判；Path.startsWith 按元素比较 → false
        assertFalse(SafPathMapper.isWithin(primary, "/storage/emulated/0abc/Download"))
    }

    @Test
    fun isWithin_parent_false() {
        assertFalse(SafPathMapper.isWithin("$primary/Download", primary))
    }

    @Test
    fun isWithin_escapesViaDotDot_false() {
        assertFalse(SafPathMapper.isWithin("$primary/Download", "$primary/Download/../Documents"))
    }

    @Test
    fun isWithin_blank_false() {
        assertFalse(SafPathMapper.isWithin(null, primary))
        assertFalse(SafPathMapper.isWithin(primary, ""))
        assertFalse(SafPathMapper.isWithin("", primary))
    }
}
