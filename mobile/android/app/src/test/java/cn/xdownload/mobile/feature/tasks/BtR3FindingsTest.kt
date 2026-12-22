package cn.xdownload.mobile.feature.tasks

import cn.xdownload.mobile.contract.TaskAction
import cn.xdownload.mobile.engine.EngineCallRouter
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * BT r3 真机附带发现回归（mobile/docs/p4/bt-e2e-r3-20261222/confirm.md ①②，2026-12-22）：
 * ① UI「重试」映射须为 v2 契约动作 retry（勿回退成 resume）；
 * ② 保存目录显示去重（BT 目录容器名与 name 同名时不得重复拼接）。
 */
class BtR3FindingsTest {

    // ---- 发现①：retry 动作映射与 v2 路由链 ----

    @Test
    fun `ui retry maps to contract retry action`() {
        assertEquals("retry", TasksViewModel.retryTaskAction().wire)
    }

    @Test
    fun `retry wire routes v2 envelope and resume stays v1`() {
        val retryParams = """{"ids":["t1"],"action":"${TaskAction.RETRY.wire}"}"""
        assertTrue(EngineCallRouter.needsV2("task.action", retryParams))
        assertEquals(
            "resume 必须保持 v1（路由清单：仅 retry/retrigger_publish 走 v2）",
            false,
            EngineCallRouter.needsV2("task.action", """{"ids":["t1"],"action":"resume"}"""),
        )
        assertTrue(EngineCallRouter.needsV2("task.action", """{"ids":["t1"],"action":"retrigger_publish"}"""))
    }

    // ---- 发现②：保存目录显示去重 ----

    @Test
    fun `bt dir container name is not duplicated`() {
        // 真机实测形态：relPath="download.bt"，name="download.bt" → 旧实现 "download.btdownload.bt"
        assertEquals("download.bt", saveDirDisplay("download.bt", "download.bt"))
    }

    @Test
    fun `trailing slash relPath dedupes`() {
        assertEquals("download.bt", saveDirDisplay("download.bt/", "download.bt"))
        assertEquals("Download", saveDirDisplay("Download/", ""))
    }

    @Test
    fun `file task joins dir and name with separator`() {
        assertEquals("Download/a.bin", saveDirDisplay("Download", "a.bin"))
        assertEquals("Download/a.bin", saveDirDisplay("Download/", "a.bin"))
    }

    @Test
    fun `empty inputs degrade gracefully`() {
        assertEquals("a.bin", saveDirDisplay("", "a.bin"))
        assertEquals("Download", saveDirDisplay("Download", ""))
        assertEquals("", saveDirDisplay("", ""))
    }
}
