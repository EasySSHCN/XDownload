package cn.xdownload.mobile

import org.junit.Assert.assertEquals
import org.junit.Test

/**
 * F8-20261211：桌面小组件进度百分比的 JVM 单测（`:app:testDebugUnitTest`）。
 *
 * 覆盖边界：total 未知（BT/流式任务的 totalLength=0）→ 0；done 越界钳制；
 * 超大文件不因 `done*100` 溢出（实现用 Double 计算）。
 */
class WidgetProgressTest {

    @Test
    fun percent_normal() {
        assertEquals(0, WidgetProgress.percent(0, 100))
        assertEquals(50, WidgetProgress.percent(50, 100))
        assertEquals(100, WidgetProgress.percent(100, 100))
        // 向下取整：99.9% 不显示成 100%（完成态由 status 判定，不由百分比推断）
        assertEquals(99, WidgetProgress.percent(999, 1000))
    }

    @Test
    fun percent_unknownTotal_isZero() {
        // BT/流式任务 totalLength 未知：小组件改为只显示任务名，不伪造 0%
        assertEquals(0, WidgetProgress.percent(123, 0))
        assertEquals(0, WidgetProgress.percent(123, -1))
    }

    @Test
    fun percent_outOfRange_isClamped() {
        assertEquals(100, WidgetProgress.percent(200, 100))   // 引擎偶发 done > total（分片重叠）
        assertEquals(0, WidgetProgress.percent(-5, 100))
    }

    @Test
    fun percent_largeFile_noOverflow() {
        val total = 9_000_000_000_000_000_000L
        assertEquals(50, WidgetProgress.percent(total / 2, total))
        assertEquals(100, WidgetProgress.percent(total, total))
    }
}
