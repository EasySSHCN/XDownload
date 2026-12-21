package cn.xdownload.mobile

/**
 * Pure (JVM-testable, no Android imports) parsing/verdict helpers for the debug-only S-01
 * no-listen app probe. See [S01NetProbe] for the runtime side.
 *
 * /proc/net/tcp* uses a header whose token count differs from data rows ("tx_queue rx_queue"
 * and "tr tm->when" are split in the header but joined with ':' in rows). Like the device
 * script parser, the header is checked for local_address / rem(ote)_address / st / uid and
 * data rows are then read at fixed columns: 1 local_address, 3 st, 7 uid, 9 inode.
 */
object S01NetProbeParser {
    data class TcpRow(val localAddress: String, val state: String, val uid: Int, val inode: String, val rawLine: String)

    data class TcpTable(val headerOk: Boolean, val reason: String, val rows: List<TcpRow>) {
        fun appUidRows(uid: Int): Int = rows.count { it.uid == uid }
        fun appUidListenCount(uid: Int): Int = rows.count { it.uid == uid && it.state == "0A" }
        fun otherUidRows(uid: Int): Int = rows.count { it.uid != uid }
        fun otherUidListenCount(uid: Int): Int = rows.count { it.uid != uid && it.state == "0A" }
        fun totalListenCount(): Int = rows.count { it.state == "0A" }
    }

    data class GateResult(
        val pass: Boolean,
        val failures: List<String>,
        val netnsEqual: Boolean,
        val shellInode: String,
        val mainInode: String,
        val engineInode: String,
    )

    private val HEADER_ROW = Regex("""local_address\s+rem(?:ote)?_address\s+st\b""", RegexOption.IGNORE_CASE)
    private val HEADER_ST = Regex("""\bst\b""")
    private val LOCAL_ADDR = Regex("""^[0-9A-Fa-f]+:[0-9A-Fa-f]+$""")
    private val STATE = Regex("""^[0-9A-Fa-f]{2}$""")
    private val NETNS = Regex("""net:\[(\d+)]""")
    private val WHITESPACE = Regex("""\s+""")

    /** Extracts the numeric netns inode from `net:[4026532039]`; returns null when absent. */
    fun parseNetnsInode(raw: String?): String? {
        if (raw == null) return null
        return NETNS.find(raw)?.groupValues?.get(1)
    }

    /** Parses a `/proc/net/tcp` or `/proc/net/tcp6` table. Never throws on malformed text. */
    fun parseTcpTable(text: String?, family: String = "tcp"): TcpTable {
        if (text == null) return TcpTable(false, "read_failed", emptyList())
        if (text.isBlank()) return TcpTable(false, "empty", emptyList())
        var headerOk = false
        val rows = ArrayList<TcpRow>()
        for (rawLine in text.split('\n')) {
            val line = rawLine.trimEnd('\r')
            if (!headerOk) {
                if (HEADER_ROW.containsMatchIn(line)) {
                    val lower = line.lowercase()
                    if (lower.contains("local_address") && lower.contains("uid") && HEADER_ST.containsMatchIn(lower)) {
                        headerOk = true
                    }
                }
                continue
            }
            val trim = line.trim()
            if (trim.isEmpty()) continue
            val parts = trim.split(WHITESPACE)
            if (parts.size < 8) continue
            val local = parts[1]
            val state = parts[3].uppercase()
            if (!LOCAL_ADDR.matches(local) || !STATE.matches(state)) continue
            val uid = parts[7].toIntOrNull() ?: continue
            val inode = if (parts.size > 9) parts[9] else ""
            rows.add(TcpRow(local, state, uid, inode, trim))
        }
        if (!headerOk) return TcpTable(false, "header_missing", emptyList())
        return TcpTable(true, "ok", rows)
    }

    fun encode(value: String): String = value
        .replace("%", "%25")
        .replace(" ", "%20")
        .replace("\t", "%09")
        .replace("\r", "%0D")
        .replace("\n", "%0A")

    fun decode(value: String): String = value
        .replace("%0A", "\n")
        .replace("%0D", "\r")
        .replace("%09", "\t")
        .replace("%20", " ")
        .replace("%25", "%")

    /** One single-line key=value log line (values %-encoded so whitespace never splits a token). */
    fun formatFields(fields: Map<String, String>): String =
        fields.entries.joinToString(" ") { "${it.key}=${encode(it.value)}" }

    fun parseKeyValues(line: String?): Map<String, String> {
        val out = LinkedHashMap<String, String>()
        if (line == null) return out
        val first = line.split('\n').firstOrNull { it.isNotBlank() }?.trim() ?: return out
        for (token in first.split(WHITESPACE)) {
            val eq = token.indexOf('=')
            if (eq <= 0) continue
            out[token.substring(0, eq)] = decode(token.substring(eq + 1))
        }
        return out
    }

    /**
     * Final S-01 app-probe verdict. Both app-process probes (main + :engine) must have run to
     * completion in the app's own domain, read netns + tcp/tcp6 successfully, report zero
     * appUid LISTEN sockets in both families, carry otherUid control rows in both tables, and
     * agree with the shell's own netns inode.
     */
    fun evaluateGate(
        main: Map<String, String>,
        engine: Map<String, String>,
        shellInode: String,
        expectedUid: Int = 0,
    ): GateResult {
        val failures = ArrayList<String>()
        val probes = listOf("main" to main, "engine" to engine)
        for ((role, m) in probes) {
            if (m.isEmpty()) {
                failures.add("${role}_probe_log_missing")
                continue
            }
            if (m["proc"] != role) failures.add("${role}_probe_role_mismatch")
            if (m["complete"] != "1") failures.add("${role}_probe_incomplete")
            if (m["netnsInode"].isNullOrEmpty()) failures.add("${role}_netns_inode_missing")
            if (m["tcpReadOk"] != "true") failures.add("${role}_tcp_read_failed")
            if (m["tcp6ReadOk"] != "true") failures.add("${role}_tcp6_read_failed")
            if (m["tcpParseOk"] != "true") failures.add("${role}_tcp_parse_failed")
            if (m["tcp6ParseOk"] != "true") failures.add("${role}_tcp6_parse_failed")

            val tcpListen = m["listenCount"]?.toIntOrNull()
            if (tcpListen == null) failures.add("${role}_tcp_listen_count_missing")
            else if (tcpListen != 0) failures.add("${role}_app_listen_found_tcp")

            val tcp6Listen = m["tcp6ListenCount"]?.toIntOrNull()
            if (tcp6Listen == null) failures.add("${role}_tcp6_listen_count_missing")
            else if (tcp6Listen != 0) failures.add("${role}_app_listen_found_tcp6")

            val otherTcp = m["otherUidRows"]?.toIntOrNull()
            if (otherTcp == null || otherTcp <= 0) failures.add("${role}_other_uid_control_missing_tcp")
            val otherTcp6 = m["otherUidRows6"]?.toIntOrNull()
            if (otherTcp6 == null || otherTcp6 <= 0) failures.add("${role}_other_uid_control_missing_tcp6")

            val uid = m["appUid"]?.toIntOrNull()
            if (uid == null || uid <= 0) failures.add("${role}_app_uid_invalid")
            else if (expectedUid > 0 && uid != expectedUid) failures.add("${role}_app_uid_mismatch")
        }

        val mainInode = main["netnsInode"].orEmpty()
        val engineInode = engine["netnsInode"].orEmpty()
        val shell = shellInode.trim()
        if (shell.isEmpty()) failures.add("shell_netns_inode_missing")
        val netnsEqual = mainInode.isNotEmpty() && mainInode == engineInode && mainInode == shell
        if (shell.isNotEmpty() && !netnsEqual) failures.add("netns_inode_mismatch")

        val distinct = failures.distinct()
        return GateResult(
            pass = distinct.isEmpty(),
            failures = distinct,
            netnsEqual = netnsEqual,
            shellInode = shell,
            mainInode = mainInode,
            engineInode = engineInode,
        )
    }
}
