package cn.xdownload.mobile

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** JVM 单测：S-01 app 内探针的 netns inode / proc net 表解析 / 探针日志编码 / 最终判据。 */
class S01NetProbeParseTest {

    private val tcpHeader =
        "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode"
    private val tcp6Header =
        "  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode"

    private fun row(sl: Int, state: String, uid: Int, inode: String = "111"): String =
        "   $sl: 00000000:1F90 00000000:0000 $state 00000000:00000000 00:00000000 00000000 $uid        0 $inode 1 0000000000000000 100 0 0 10 0"

    private fun table(header: String, vararg rows: String): String =
        (listOf(header) + rows).joinToString("\n") + "\n"

    private fun probe(
        role: String,
        inode: String = "4026532039",
        uid: Int = 10362,
        tcpReadOk: Boolean = true,
        tcp6ReadOk: Boolean = true,
        listen: Int = 0,
        listen6: Int = 0,
        other: Int = 16,
        other6: Int = 19,
        complete: String = "1",
        proc: String = role,
        appUidText: String = uid.toString(),
    ): Map<String, String> = linkedMapOf(
        "proc" to proc,
        "complete" to complete,
        "netnsInode" to inode,
        "appUid" to appUidText,
        "tcpReadOk" to tcpReadOk.toString(),
        "tcpParseOk" to tcpReadOk.toString(),
        "tcp6ReadOk" to tcp6ReadOk.toString(),
        "tcp6ParseOk" to tcp6ReadOk.toString(),
        "listenCount" to listen.toString(),
        "tcp6ListenCount" to listen6.toString(),
        "otherUidRows" to other.toString(),
        "otherUidRows6" to other6.toString(),
    )

    // ---- netns inode ----

    @Test
    fun netnsInodeFromReadlinkRaw() {
        assertEquals("4026532039", S01NetProbeParser.parseNetnsInode("net:[4026532039]"))
        assertEquals("4026532039", S01NetProbeParser.parseNetnsInode("net:[4026532039]\n"))
    }

    @Test
    fun netnsInodeInvalidOrMissing() {
        assertNull(S01NetProbeParser.parseNetnsInode(null))
        assertNull(S01NetProbeParser.parseNetnsInode(""))
        assertNull(S01NetProbeParser.parseNetnsInode("stat:st_ino=4026532039"))
        assertNull(S01NetProbeParser.parseNetnsInode("net:[]"))
    }

    // ---- /proc/net/tcp table ----

    @Test
    fun parseTcpTableWithAppListenRows() {
        val table = S01NetProbeParser.parseTcpTable(
            table(tcpHeader, row(0, "0A", 10362), row(1, "01", 10362), row(2, "0A", 1000), row(3, "01", 5525)),
            "tcp",
        )
        assertTrue(table.headerOk)
        assertEquals("ok", table.reason)
        assertEquals(4, table.rows.size)
        assertEquals(2, table.appUidRows(10362))
        assertEquals(1, table.appUidListenCount(10362))
        assertEquals(2, table.otherUidRows(10362))
        assertEquals(1, table.otherUidListenCount(10362))
        assertEquals(2, table.totalListenCount())
    }

    @Test
    fun parseTcpTableRealDeviceShapeNoAppRows() {
        // Same shape as the 20261220-2127 window: other-uid listener + app-uid 0 rows.
        val table = S01NetProbeParser.parseTcpTable(
            table(tcpHeader, row(0, "0A", 5525), row(1, "0A", 1000), row(2, "08", 10226), row(3, "01", 10038)),
            "tcp",
        )
        assertTrue(table.headerOk)
        assertEquals(4, table.rows.size)
        assertEquals(0, table.appUidRows(10362))
        assertEquals(0, table.appUidListenCount(10362))
        assertEquals(4, table.otherUidRows(10362))
        assertEquals(2, table.otherUidListenCount(10362))
    }

    @Test
    fun parseTcp6TableAcceptsRemoteAddressHeader() {
        val table = S01NetProbeParser.parseTcpTable(
            table(tcp6Header, row(0, "0A", 2000), row(1, "0A", 10362)),
            "tcp6",
        )
        assertTrue(table.headerOk)
        assertEquals(2, table.rows.size)
        assertEquals(1, table.appUidRows(10362))
        assertEquals(1, table.appUidListenCount(10362))
        assertEquals(1, table.otherUidRows(10362))
    }

    @Test
    fun parseTcpTableHeaderMissingIsNotOk() {
        val badText = "garbage\n" + row(0, "0A", 10362)
        val table = S01NetProbeParser.parseTcpTable(badText, "tcp")
        assertFalse(table.headerOk)
        assertEquals("header_missing", table.reason)
        assertTrue(table.rows.isEmpty())
    }

    @Test
    fun parseTcpTableEmptyOrBlankIsNotOk() {
        val empty = S01NetProbeParser.parseTcpTable("", "tcp")
        assertFalse(empty.headerOk)
        assertEquals("empty", empty.reason)
        val nil = S01NetProbeParser.parseTcpTable(null, "tcp")
        assertFalse(nil.headerOk)
        assertEquals("read_failed", nil.reason)
    }

    @Test
    fun parseTcpTableHeaderOnlyHasZeroRowsButHeaderOk() {
        val table = S01NetProbeParser.parseTcpTable(table(tcpHeader), "tcp")
        assertTrue(table.headerOk)
        assertEquals(0, table.rows.size)
        assertEquals(0, table.appUidListenCount(10362))
        assertEquals(0, table.otherUidRows(10362))
    }

    @Test
    fun parseTcpTableSkipsMalformedRows() {
        val malformed = "   9: zzzz 00000000:0000 0A 00000000:00000000 00:00000000 00000000 10362 0 1"
        val table = S01NetProbeParser.parseTcpTable(
            table(tcpHeader, row(0, "0A", 5525), malformed, row(2, "01", 10362)),
            "tcp",
        )
        assertEquals(2, table.rows.size)
        assertEquals(1, table.appUidRows(10362))
        assertEquals(1, table.otherUidRows(10362))
    }

    // ---- key=value probe log ----

    @Test
    fun probeLogEncodeDecodeRoundTrip() {
        val original = "net:[4026532039]\nwith space\tand %25"
        val encoded = S01NetProbeParser.encode(original)
        assertFalse(encoded.contains(" "))
        assertFalse(encoded.contains("\n"))
        assertEquals(original, S01NetProbeParser.decode(encoded))
        assertEquals("%25", S01NetProbeParser.encode("%"))
    }

    @Test
    fun formatAndParseProbeLine() {
        val fields = linkedMapOf(
            "proc" to "engine",
            "netnsRaw" to "net:[4026532039]",
            "error" to "FileNotFoundException: open failed: EACCES (Permission denied)",
            "complete" to "1",
        )
        val line = S01NetProbeParser.formatFields(fields)
        assertFalse(line.contains("\n"))
        val parsed = S01NetProbeParser.parseKeyValues(line + "\n")
        assertEquals(fields, parsed)
    }

    // ---- final gate ----

    @Test
    fun gatePassesWithEqualNetnsAndZeroAppListen() {
        val result = S01NetProbeParser.evaluateGate(
            probe("main"), probe("engine"), "4026532039", 10362,
        )
        assertTrue(result.failures.toString(), result.pass)
        assertTrue(result.failures.isEmpty())
        assertTrue(result.netnsEqual)
        assertEquals("4026532039", result.mainInode)
        assertEquals("4026532039", result.engineInode)
    }

    @Test
    fun gateFailsOnNetnsMismatch() {
        val result = S01NetProbeParser.evaluateGate(
            probe("main"), probe("engine", inode = "4026532040"), "4026532039", 10362,
        )
        assertFalse(result.pass)
        assertFalse(result.netnsEqual)
        assertTrue(result.failures.contains("netns_inode_mismatch"))
    }

    @Test
    fun gateFailsOnMissingInodeOrShellInode() {
        val missingMain = S01NetProbeParser.evaluateGate(probe("main", inode = ""), probe("engine"), "4026532039", 10362)
        assertTrue(missingMain.failures.contains("main_netns_inode_missing"))
        val missingShell = S01NetProbeParser.evaluateGate(probe("main"), probe("engine"), "", 10362)
        assertTrue(missingShell.failures.contains("shell_netns_inode_missing"))
        assertFalse(missingShell.pass)
    }

    @Test
    fun gateFailsOnAppListenTcpAndTcp6() {
        val tcp = S01NetProbeParser.evaluateGate(probe("main", listen = 1), probe("engine"), "4026532039", 10362)
        assertTrue(tcp.failures.contains("main_app_listen_found_tcp"))
        val tcp6 = S01NetProbeParser.evaluateGate(probe("main"), probe("engine", listen6 = 2), "4026532039", 10362)
        assertTrue(tcp6.failures.contains("engine_app_listen_found_tcp6"))
    }

    @Test
    fun gateFailsOnReadFailures() {
        val mainTcp = S01NetProbeParser.evaluateGate(
            probe("main", tcpReadOk = false, other = 0), probe("engine"), "4026532039", 10362,
        )
        assertTrue(mainTcp.failures.contains("main_tcp_read_failed"))
        assertTrue(mainTcp.failures.contains("main_tcp_parse_failed"))
        val engineTcp6 = S01NetProbeParser.evaluateGate(
            probe("main"), probe("engine", tcp6ReadOk = false, other6 = 0), "4026532039", 10362,
        )
        assertTrue(engineTcp6.failures.contains("engine_tcp6_read_failed"))
        assertTrue(engineTcp6.failures.contains("engine_other_uid_control_missing_tcp6"))
    }

    @Test
    fun gateFailsOnMissingOtherUidControl() {
        val tcp = S01NetProbeParser.evaluateGate(probe("main", other = 0), probe("engine"), "4026532039", 10362)
        assertTrue(tcp.failures.contains("main_other_uid_control_missing_tcp"))
        val tcp6 = S01NetProbeParser.evaluateGate(probe("main"), probe("engine", other6 = 0), "4026532039", 10362)
        assertTrue(tcp6.failures.contains("engine_other_uid_control_missing_tcp6"))
    }

    @Test
    fun gateFailsOnMissingOrIncompleteProbeLogs() {
        val missingEngine = S01NetProbeParser.evaluateGate(probe("main"), emptyMap(), "4026532039", 10362)
        assertTrue(missingEngine.failures.contains("engine_probe_log_missing"))
        val incomplete = S01NetProbeParser.evaluateGate(
            probe("main", complete = "0"), probe("engine"), "4026532039", 10362,
        )
        assertTrue(incomplete.failures.contains("main_probe_incomplete"))
        val swapped = S01NetProbeParser.evaluateGate(
            probe("main", proc = "engine"), probe("engine"), "4026532039", 10362,
        )
        assertTrue(swapped.failures.contains("main_probe_role_mismatch"))
    }

    @Test
    fun gateFailsOnUidMismatchOrInvalidUid() {
        val mismatch = S01NetProbeParser.evaluateGate(probe("main"), probe("engine"), "4026532039", 10363)
        assertTrue(mismatch.failures.contains("main_app_uid_mismatch"))
        assertTrue(mismatch.failures.contains("engine_app_uid_mismatch"))
        val invalid = S01NetProbeParser.evaluateGate(
            probe("main", appUidText = "x"), probe("engine"), "4026532039", 10362,
        )
        assertTrue(invalid.failures.contains("main_app_uid_invalid"))
    }

    @Test
    fun gateFailsWhenListenCountersMissing() {
        val main = probe("main").toMutableMap()
        main.remove("listenCount")
        main.remove("tcp6ListenCount")
        val result = S01NetProbeParser.evaluateGate(main, probe("engine"), "4026532039", 10362)
        assertTrue(result.failures.contains("main_tcp_listen_count_missing"))
        assertTrue(result.failures.contains("main_tcp6_listen_count_missing"))
        assertFalse(result.pass)
    }
}
