package cn.xdownload.mobile

import java.security.MessageDigest

/**
 * W-19 旧壳导出（1.4.21 热修）：导出 JSON 白名单构造与敏感键排除（纯 JVM，无 Android 依赖，可单测）。
 *
 * 依据：`mobile/docs/p4/w19-execution-plan.md` §3/§7/§8、`w19-compat-matrix.md` §4/§6、
 * LEAD 2026-12-20 22:56 裁定⑤（manifest schema `xdownload-legacy-export-manifest@1` 定稿，
 * 网关 host 仅入 manifest；敏感键整批排除照 W-14）。
 *
 * 契约（冻结 `xdownload-legacy-export@1`，与 `internal/migrate/export.go` 解析侧一致）：
 *  · 顶层白名单：schema / exportedAt / appVersion / platform / mode / settings / tasks；
 *  · 任务白名单：kind/urls/name/status/totalBytes/completedBytes/savePathHint/sha256/
 *    etag/lastModified/createdAt/updatedAt/finishedAt（无 id/state/out/total/done/headers/proxy）；
 *  · kind ∈ http/https/hls/magnet/bittorrent；status ∈ completed/downloading/paused/error；
 *  · 大小非负且 completed ≤ total；sha256 若有须 64 位 hex；urls 非空；
 *    http(s)/hls 须 http(s)+host，magnet 须 `magnet:` 前缀；
 *  · settings 仅 downloadDir / maxConcurrent(1..64)；
 *  · 敏感键（整份 JSON 递归扫描，键名忽略大小写与 `_`/`-`/`.`）命中任一 → 整批 E_SENSITIVE。
 *
 * 导出 JSON 一律由白名单字段重新构造，不整份复制调用方对象；URL 含 userinfo 或
 * `token=` 类敏感 query 的条目判 fail（不静默丢弃，记入 manifest.warnings）。
 */
object LegacyExport {

    const val SCHEMA_TASKS = "xdownload-legacy-export@1"
    const val SCHEMA_MANIFEST = "xdownload-legacy-export-manifest@1"

    /** Android 导出根（公共 Download 下；API 26–28 回退私有 filesDir/downloads/export-<ts>/）。 */
    const val EXPORT_ROOT = "XDownload-export"

    // ---- 白名单 ----
    val TOP_FIELDS: Set<String> = setOf(
        "schema", "exportedAt", "appVersion", "platform", "mode", "settings", "tasks",
        // 可选透传键（2026-12-21 r2 修正）：files[]（壳端 startLegacyExport 消费）与
        // gatewayHost（网关模式回填 manifest）。tasks.json 重建仍只含上方七键，
        // 这两键只允许出现在输入 optionsJson，不入 tasks.json。
        "files", "gatewayHost",
    )
    val TASK_FIELDS: Set<String> = setOf(
        "kind", "urls", "name", "status", "totalBytes", "completedBytes", "savePathHint",
        "sha256", "etag", "lastModified", "createdAt", "updatedAt", "finishedAt",
    )
    val SETTINGS_FIELDS: Set<String> = setOf("downloadDir", "maxConcurrent")
    val KINDS: Set<String> = setOf("http", "https", "hls", "magnet", "bittorrent")
    val STATUSES: Set<String> = setOf("completed", "downloading", "paused", "error")
    val PLATFORMS: Set<String> = setOf("android", "harmony")
    val MODES: Set<String> = setOf("local", "gateway")

    /** 任务条目级失败原因（写进 manifest.warnings；条目本身不入 tasks.json）。 */
    const val E_SENSITIVE = "E_SENSITIVE"
    const val E_SCHEMA = "E_SCHEMA"
    const val E_URL = "url-sensitive"

    // ---- 敏感键判定（W-14 口径：忽略大小写与 _/-/. 分隔符） ----

    /** 规范化键名：小写并剥 `_`/`-`/`.`。 */
    fun normKey(key: String): String = key.lowercase().filter { it !in "_-." }

    /** 精确命中的规范化敏感键。 */
    private val SENSITIVE_EXACT: Set<String> = setOf(
        "headers", "header", "cookies", "cookie", "auth", "authorization",
        "password", "passwd", "secret", "credential", "credentials",
        "apikey", "headersref", "proxyref", "gatewaytoken", "rpctoken",
        "enginetoken", "securefallback", "tokensource", "proxyusername", "proxypassword",
    )

    /** 前缀命中（proxy*）。 */
    private const val SENSITIVE_PREFIX = "proxy"

    /** 递归扫描已解析 JSON 的所有对象键：命中任一敏感键返回规范化键名，否则 null。 */
    fun scanSensitiveKeys(node: Any?): String? {
        return when (node) {
            is Map<*, *> -> {
                for ((k, v) in node) {
                    val nk = normKey(k.toString())
                    if (isSensitiveKey(nk)) return nk
                    scanSensitiveKeys(v)?.let { return it }
                }
                null
            }
            is List<*> -> {
                for (v in node) scanSensitiveKeys(v)?.let { return it }
                null
            }
            else -> null
        }
    }

    /** 单键判定（规范名 → 命中？）。对包含 token 字样的键也命中（gateway_token 等）。 */
    fun isSensitiveKey(normKey: String): Boolean =
        normKey.contains("token") ||
            normKey.startsWith(SENSITIVE_PREFIX) ||
            normKey in SENSITIVE_EXACT

    // ---- 校验 ----

    /** 64 位小写/大写 hex。 */
    fun isSha256Hex(s: String): Boolean =
        s.length == 64 && s.all { it in '0'..'9' || it in 'a'..'f' || it in 'A'..'F' }

    /**
     * URL 合法性：http/https 须 scheme+host；hls 同 http(s)（.m3u8 由调用方归类）；
     * magnet 须 `magnet:` 前缀。含 userinfo（`user:pass@`）或敏感 query（token/key/passwd 等参数名）
     * 的 URL 一律 fail（E_URL，条目级，不整批）。
     */
    fun isValidTaskUrl(kind: String, url: String): Boolean {
        val u = url.trim()
        if (u.isEmpty()) return false
        if (kind == "magnet") {
            return u.startsWith("magnet:") && u.length > "magnet:".length
        }
        val m = Regex("^(?i)(https?)://([^/?#]+)([/?#].*)?$").find(u) ?: return false
        val authority = m.groupValues[2]
        if (authority.isEmpty()) return false
        if (authority.contains('@')) return false // userinfo
        // 敏感 query 参数名（与敏感键口径一致，剥分隔符匹配）
        val query = m.groupValues[3].substringAfter('?', "")
        if (query.isNotEmpty()) {
            for (pair in query.split('&')) {
                val name = normKey(pair.substringBefore('='))
                if (name.isNotEmpty() && (isSensitiveKey(name) || name == "key" || name == "session" || name == "sid")) {
                    return false
                }
            }
        }
        return true
    }

    // ---- 最小 JSON 解析（对象=Map、数组=List、字符串/数字/布尔/null；仅够本格式使用） ----

    /**
     * 严格 JSON 解析：非法输入抛 [MalformedJsonException]（导出端 fail-fast，不猜结构）。
     * 数字统一 [Double]（整数场景由调用方 toLong 比较）。
     */
    fun parseJson(text: String): Any? {
        val p = Parser(text)
        val v = p.parseValue()
        p.skipWs()
        if (!p.atEnd()) throw MalformedJsonException("trailing content at ${p.pos}")
        return v
    }

    class MalformedJsonException(msg: String) : Exception(msg)

    private class Parser(private val s: String) {
        var pos = 0

        fun atEnd(): Boolean = pos >= s.length

        fun skipWs() {
            while (pos < s.length && s[pos].isWhitespace()) pos++
        }

        fun parseValue(): Any? {
            skipWs()
            if (atEnd()) throw MalformedJsonException("unexpected end")
            return when (s[pos]) {
                '{' -> parseObj()
                '[' -> parseArr()
                '"' -> parseStr()
                't' -> lit("true", true)
                'f' -> lit("false", false)
                'n' -> lit("null", null)
                else -> parseNum()
            }
        }

        private fun lit(word: String, v: Any?): Any? {
            if (pos + word.length > s.length || s.substring(pos, pos + word.length) != word) {
                throw MalformedJsonException("bad literal at $pos")
            }
            pos += word.length
            return v
        }

        private fun parseObj(): Map<String, Any?> {
            pos++ // {
            val out = LinkedHashMap<String, Any?>()
            skipWs()
            if (!atEnd() && s[pos] == '}') { pos++; return out }
            while (true) {
                skipWs()
                val k = parseStr()
                skipWs()
                if (atEnd() || s[pos] != ':') throw MalformedJsonException("expected ':' at $pos")
                pos++
                out[k] = parseValue()
                skipWs()
                if (atEnd()) throw MalformedJsonException("unterminated object")
                when (s[pos]) {
                    ',' -> pos++
                    '}' -> { pos++; return out }
                    else -> throw MalformedJsonException("expected ',' or '}' at $pos")
                }
            }
        }

        private fun parseArr(): List<Any?> {
            pos++ // [
            val out = ArrayList<Any?>()
            skipWs()
            if (!atEnd() && s[pos] == ']') { pos++; return out }
            while (true) {
                out.add(parseValue())
                skipWs()
                if (atEnd()) throw MalformedJsonException("unterminated array")
                when (s[pos]) {
                    ',' -> pos++
                    ']' -> { pos++; return out }
                    else -> throw MalformedJsonException("expected ',' or ']' at $pos")
                }
            }
        }

        private fun parseStr(): String {
            if (atEnd() || s[pos] != '"') throw MalformedJsonException("expected string at $pos")
            pos++
            val sb = StringBuilder()
            while (true) {
                if (atEnd()) throw MalformedJsonException("unterminated string")
                val c = s[pos++]
                when {
                    c == '"' -> return sb.toString()
                    c == '\\' -> {
                        if (atEnd()) throw MalformedJsonException("bad escape")
                        when (val e = s[pos++]) {
                            '"' -> sb.append('"')
                            '\\' -> sb.append('\\')
                            '/' -> sb.append('/')
                            'b' -> sb.append('\b')
                            'f' -> sb.append('\u000C')
                            'n' -> sb.append('\n')
                            'r' -> sb.append('\r')
                            't' -> sb.append('\t')
                            'u' -> {
                                if (pos + 4 > s.length) throw MalformedJsonException("bad \\u")
                                val hex = s.substring(pos, pos + 4)
                                pos += 4
                                sb.append(hex.toInt(16).toChar())
                            }
                            else -> throw MalformedJsonException("bad escape \\$e")
                        }
                    }
                    else -> sb.append(c)
                }
            }
        }

        private fun parseNum(): Any {
            val start = pos
            if (!atEnd() && (s[pos] == '-' || s[pos] == '+')) pos++
            var sawDot = false
            while (pos < s.length && (s[pos].isDigit() || s[pos] == '.' || s[pos] == 'e' ||
                        s[pos] == 'E' || s[pos] == '-' || s[pos] == '+')
            ) {
                if (s[pos] == '.') sawDot = true
                pos++
            }
            val t = s.substring(start, pos)
            if (t.isEmpty()) throw MalformedJsonException("bad number at $start")
            return try {
                if (sawDot || t.contains('e') || t.contains('E')) t.toDouble() else t.toLong()
            } catch (e: NumberFormatException) {
                throw MalformedJsonException("bad number '$t'")
            }
        }
    }

    // ---- 导出构造（白名单重建 + 校验） ----

    /** 构造结果：Ok(带 tasksJson 文本) / Fail(错误码 + 细节)。 */
    sealed class BuildResult {
        data class Ok(val tasksJson: String, val manifestJson: String, val warnings: List<String>) : BuildResult()
        data class Fail(val code: String, val detail: String) : BuildResult()
    }

    /**
     * 由调用方（壳桥）传入的 optionsJson 构造 tasks.json + manifest.json 文本。
     *
     * optionsJson 结构（桥契约，均为白名单重建来源）：
     * `{ schema, exportedAt, appVersion, platform, mode, settings:{...}, tasks:[...] }`
     * —— 顶层键须在 [TOP_FIELDS]；任务键须在 [TASK_FIELDS]；settings 键须在 [SETTINGS_FIELDS]。
     * 任一未知键 / 枚举越界 / 类型不符 → E_SCHEMA 整批失败；
     * 敏感键命中 → E_SENSITIVE 整批失败（先于写盘）。
     *
     * manifest 按裁定⑤生成：`xdownload-legacy-export-manifest@1` + exportedAt/appVersion/platform/mode
     * + files[]（由 includeFiles 提供，壳侧复制后回填 size/sha256）+ warnings[] + gatewayHost（仅 host）。
     */
    fun buildExport(optionsJson: String, filesJson: List<Map<String, Any?>>): BuildResult {
        val root = try {
            parseJson(optionsJson)
        } catch (e: MalformedJsonException) {
            return BuildResult.Fail(E_SCHEMA, "optionsJson 解析失败: ${e.message}")
        } ?: return BuildResult.Fail(E_SCHEMA, "optionsJson 为空")

        if (root !is Map<*, *>) return BuildResult.Fail(E_SCHEMA, "顶层须为对象")

        // 敏感键整批扫描（整份 optionsJson，含嵌套；发生在写盘之前）
        scanSensitiveKeys(root)?.let {
            return BuildResult.Fail(E_SENSITIVE, "命中敏感键: $it")
        }

        for (k in root.keys) {
            if (normKey(k.toString()) !in TOP_FIELDS.map { normKey(it) }.toSet()) {
                return BuildResult.Fail(E_SCHEMA, "未知顶层键: $k")
            }
        }
        val schema = root["schema"]
        if (schema != SCHEMA_TASKS) return BuildResult.Fail(E_SCHEMA, "schema 必须为 $SCHEMA_TASKS")
        val platform = root["platform"]?.toString() ?: return BuildResult.Fail(E_SCHEMA, "缺 platform")
        if (platform !in PLATFORMS) return BuildResult.Fail(E_SCHEMA, "platform 越界: $platform")
        val mode = root["mode"]?.toString() ?: "local"
        if (mode !in MODES) return BuildResult.Fail(E_SCHEMA, "mode 越界: $mode")
        val appVersion = root["appVersion"]?.toString() ?: ""
        val exportedAt = (root["exportedAt"] as? Long) ?: (root["exportedAt"] as? Double)?.toLong()
            ?: return BuildResult.Fail(E_SCHEMA, "缺 exportedAt")

        // settings 白名单
        val settingsIn = root["settings"] as? Map<*, *> ?: emptyMap<Any?, Any?>()
        for (k in settingsIn.keys) {
            if (normKey(k.toString()) !in SETTINGS_FIELDS.map { normKey(it) }.toSet()) {
                return BuildResult.Fail(E_SCHEMA, "settings 未知键: $k")
            }
        }
        val maxConcurrent = (settingsIn["maxConcurrent"] as? Long)
            ?: (settingsIn["maxConcurrent"] as? Double)?.toLong()
        if (maxConcurrent != null && (maxConcurrent < 1 || maxConcurrent > 64)) {
            return BuildResult.Fail(E_SCHEMA, "maxConcurrent 越界: $maxConcurrent")
        }

        // tasks 校验（逐条；不整份复制调用方行，只按白名单重建）
        val tasksIn = root["tasks"] as? List<*> ?: return BuildResult.Fail(E_SCHEMA, "缺 tasks 数组")
        val warnings = ArrayList<String>()
        val rebuiltTasks = ArrayList<Map<String, Any?>>()
        for ((idx, raw) in tasksIn.withIndex()) {
            if (raw !is Map<*, *>) return BuildResult.Fail(E_SCHEMA, "tasks[$idx] 非对象")
            for (k in raw.keys) {
                if (normKey(k.toString()) !in TASK_FIELDS.map { normKey(it) }.toSet()) {
                    return BuildResult.Fail(E_SCHEMA, "tasks[$idx] 未知键: $k")
                }
            }
            val kind = raw["kind"]?.toString() ?: return BuildResult.Fail(E_SCHEMA, "tasks[$idx] 缺 kind")
            if (kind !in KINDS) return BuildResult.Fail(E_SCHEMA, "tasks[$idx] kind 越界: $kind")
            val urls = raw["urls"] as? List<*> ?: return BuildResult.Fail(E_SCHEMA, "tasks[$idx] 缺 urls")
            if (urls.isEmpty()) return BuildResult.Fail(E_SCHEMA, "tasks[$idx] urls 为空")
            val urlStrings = urls.map { it.toString() }
            if (urlStrings.any { !isValidTaskUrl(kind, it) }) {
                warnings.add("task[$idx] url-sensitive")
                continue // 条目级 fail：不入 tasks.json，manifest.warnings 记原因（不静默丢弃）
            }
            val name = raw["name"]?.toString()
                ?: urlStrings.first().substringBefore('?').substringAfterLast('/')
                    .ifEmpty { return BuildResult.Fail(E_SCHEMA, "tasks[$idx] 缺 name") }
            if (name.isEmpty()) return BuildResult.Fail(E_SCHEMA, "tasks[$idx] name 为空")
            val status = raw["status"]?.toString() ?: "paused"
            if (status !in STATUSES) return BuildResult.Fail(E_SCHEMA, "tasks[$idx] status 越界: $status")
            val total = numToLong(raw["totalBytes"]) ?: return BuildResult.Fail(E_SCHEMA, "tasks[$idx] totalBytes 非数值")
            val done = numToLong(raw["completedBytes"]) ?: return BuildResult.Fail(E_SCHEMA, "tasks[$idx] completedBytes 非数值")
            if (total < 0 || done < 0) return BuildResult.Fail(E_SCHEMA, "tasks[$idx] 大小为负")
            if (done > total) return BuildResult.Fail(E_SCHEMA, "tasks[$idx] completed > total")
            val sha = raw["sha256"]?.toString()
            if (sha != null && sha.isNotEmpty() && !isSha256Hex(sha)) {
                return BuildResult.Fail(E_SCHEMA, "tasks[$idx] sha256 非 64 位 hex")
            }
            val t = LinkedHashMap<String, Any?>()
            t["kind"] = kind
            t["urls"] = urlStrings
            t["name"] = name
            t["status"] = status
            t["totalBytes"] = total
            t["completedBytes"] = done
            raw["savePathHint"]?.let { t["savePathHint"] = it.toString() }
            if (!sha.isNullOrEmpty()) t["sha256"] = sha
            for (opt in listOf("etag", "lastModified", "createdAt", "updatedAt", "finishedAt")) {
                raw[opt]?.let { t[opt] = it }
            }
            rebuiltTasks.add(t)
        }
        // 仅当「有输入任务但全部被跳过」才告警；tasksIn 为空（全新安装空任务导出）是正常
        // 场景，不得产生 no-tasks-exported（r4 回归：0==0 曾误触发，污染 manifest.warnings）。
        if (tasksIn.isNotEmpty() && rebuiltTasks.isEmpty() && warnings.size == tasksIn.size) {
            warnings.add("no-tasks-exported")
        }

        // settings 仅白名单两键重建
        val settings = LinkedHashMap<String, Any?>()
        settingsIn["downloadDir"]?.let { settings["downloadDir"] = it.toString() }
        maxConcurrent?.let { settings["maxConcurrent"] = it }

        val tasksTop = LinkedHashMap<String, Any?>()
        tasksTop["schema"] = SCHEMA_TASKS
        tasksTop["exportedAt"] = exportedAt
        tasksTop["appVersion"] = appVersion
        tasksTop["platform"] = platform
        tasksTop["mode"] = mode
        if (settings.isNotEmpty()) tasksTop["settings"] = settings
        tasksTop["tasks"] = rebuiltTasks

        val manifest = LinkedHashMap<String, Any?>()
        manifest["schema"] = SCHEMA_MANIFEST
        manifest["exportedAt"] = exportedAt
        manifest["appVersion"] = appVersion
        manifest["platform"] = platform
        manifest["mode"] = mode
        manifest["files"] = filesJson
        manifest["warnings"] = warnings
        manifest["complete"] = true
        // gatewayHost 仅 host（不带 scheme/端口外的任何内容、不带 token）——由壳侧提取后传入
        root["gatewayHost"]?.let { manifest["gatewayHost"] = it.toString() }

        return BuildResult.Ok(
            tasksJson = toJson(tasksTop),
            manifestJson = toJson(manifest),
            warnings = warnings,
        )
    }

    private fun numToLong(v: Any?): Long? = when (v) {
        is Long -> v
        is Int -> v.toLong()
        is Double -> if (v == Math.floor(v) && !v.isInfinite()) v.toLong() else null
        else -> null
    }

    /**
     * 独立构造 manifest.json 文本（files 复制完成后回填；沿用 optionsJson 的顶层事实字段）。
     * 敏感键扫描同样先于本函数调用方写盘执行（bridge 主路径已整批扫描过 optionsJson）。
     */
    fun buildManifest(
        optionsJson: String,
        files: List<Map<String, Any?>>,
        extraWarnings: List<String>,
    ): BuildResult {
        val root = try {
            parseJson(optionsJson) as? Map<*, *>
        } catch (e: MalformedJsonException) {
            return BuildResult.Fail(E_SCHEMA, "optionsJson 解析失败: ${e.message}")
        } ?: return BuildResult.Fail(E_SCHEMA, "optionsJson 非对象")
        scanSensitiveKeys(root)?.let { return BuildResult.Fail(E_SENSITIVE, "命中敏感键: $it") }
        val manifest = LinkedHashMap<String, Any?>()
        manifest["schema"] = SCHEMA_MANIFEST
        manifest["exportedAt"] = numToLong(root["exportedAt"]) ?: return BuildResult.Fail(E_SCHEMA, "缺 exportedAt")
        manifest["appVersion"] = root["appVersion"]?.toString() ?: ""
        manifest["platform"] = root["platform"]?.toString() ?: "android"
        manifest["mode"] = root["mode"]?.toString() ?: "local"
        manifest["files"] = files
        manifest["warnings"] = extraWarnings
        manifest["complete"] = true
        root["gatewayHost"]?.let { manifest["gatewayHost"] = it.toString() }
        return BuildResult.Ok("", toJson(manifest), extraWarnings)
    }

    // ---- 序列化（与解析器对称；字符串转义完备，键按插入序输出） ----

    fun toJson(v: Any?): String {
        val sb = StringBuilder()
        writeJson(sb, v)
        return sb.toString()
    }

    private fun writeJson(sb: StringBuilder, v: Any?) {
        when (v) {
            null -> sb.append("null")
            is String -> writeStr(sb, v)
            is Boolean -> sb.append(if (v) "true" else "false")
            is Long, is Int -> sb.append(v.toString())
            is Double -> {
                val l = v.toLong()
                sb.append(if (v == l.toDouble()) l.toString() else v.toString())
            }
            is Map<*, *> -> {
                sb.append('{')
                var first = true
                for ((k, vv) in v) {
                    if (!first) sb.append(',')
                    first = false
                    writeStr(sb, k.toString())
                    sb.append(':')
                    writeJson(sb, vv)
                }
                sb.append('}')
            }
            is List<*> -> {
                sb.append('[')
                var first = true
                for (vv in v) {
                    if (!first) sb.append(',')
                    first = false
                    writeJson(sb, vv)
                }
                sb.append(']')
            }
            else -> writeStr(sb, v.toString())
        }
    }

    private fun writeStr(sb: StringBuilder, s: String) {
        sb.append('"')
        for (c in s) {
            when {
                c == '"' -> sb.append("\\\"")
                c == '\\' -> sb.append("\\\\")
                c == '\n' -> sb.append("\\n")
                c == '\r' -> sb.append("\\r")
                c == '\t' -> sb.append("\\t")
                c < ' ' -> sb.append("\\u%04x".format(c.code))
                else -> sb.append(c)
            }
        }
        sb.append('"')
    }

    // ---- 工具 ----

    /**
     * 从网关/引擎 URL 提取仅 host 部分（manifest gatewayHost 用；不带 token/路径）。
     * 解析失败返回空串（不臆造）。
     */
    fun hostOnly(url: String): String {
        val m = Regex("^(?i)[a-z][a-z0-9+.\\-]*://([^/?#]+)").find(url.trim()) ?: return ""
        var authority = m.groupValues[1]
        val at = authority.indexOf('@')
        if (at >= 0) authority = authority.substring(at + 1) // 去 userinfo
        val slash = authority.indexOf('/')
        if (slash >= 0) authority = authority.substring(0, slash)
        return authority.lowercase()
    }

    /** 导出子路径段清洗：剥路径分隔符与 `..`，空段返回 null（调用方跳过该文件）。 */
    fun sanitizeRelSegment(seg: String): String? {
        val s = seg.trim().replace('\\', '/').substringAfterLast('/')
        if (s.isEmpty() || s == "." || s == "..") return null
        val cleaned = s.replace(Regex("[\\r\\n\\t\\u0000]+"), "_")
        return cleaned.ifEmpty { null }
    }

    /** 文件复制后校验 + SHA-256 实算（导出 files/ 关联口径：大小与 SHA 双对齐才写入 manifest）。 */
    fun sha256HexOf(data: ByteArray): String =
        MessageDigest.getInstance("SHA-256").digest(data).joinToString("") { "%02x".format(it) }
}
