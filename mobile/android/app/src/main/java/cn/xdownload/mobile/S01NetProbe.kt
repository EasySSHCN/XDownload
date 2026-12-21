package cn.xdownload.mobile

import android.app.Application
import android.content.Context
import android.content.Intent
import android.os.Build
import android.os.Process
import android.system.Os
import android.util.Log
import cn.xdownload.mobile.engine.EngineService
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.nio.file.Files
import java.nio.file.Paths

/**
 * Debug-only S-01 no-listen app probe (guarded by BuildConfig.DEBUG everywhere; no release behavior).
 *
 * Trigger: MainActivity debug intent extra `xdS01NetProbe=true`.
 *  - The main process reads its own /proc/self/ns/net and /proc/self/net/tcp|tcp6 and writes
 *    files/s01-net-probe-main.log (one key=value line, complete=1 last) plus raw tables
 *    files/s01-net-probe-main-tcp.txt / -tcp6.txt.
 *  - The same intent starts EngineService with ACTION_S01_NET_PROBE (app is foreground, so
 *    startService is allowed on O+); onStartCommand runs the same probe in the :engine process
 *    and writes files/s01-net-probe-engine.log (+ raw tables).
 *  - files/s01-net-probe-trigger.log records whether startService was accepted.
 * Values are %-encoded so each probe log is exactly one line; no secrets are logged.
 */
object S01NetProbe {
    private const val TAG = "XdS01NetProbe"
    const val EXTRA_S01_NET_PROBE = "xdS01NetProbe"
    const val MAIN_LOG = "s01-net-probe-main.log"
    const val ENGINE_LOG = "s01-net-probe-engine.log"
    const val TRIGGER_LOG = "s01-net-probe-trigger.log"

    /** MainActivity entry: runs the main probe off the UI thread and requests the :engine probe. */
    fun maybeRunMain(context: Context, intent: Intent?) {
        if (!BuildConfig.DEBUG) return
        if (intent == null) return
        if (!extraIsTrue(intent, EXTRA_S01_NET_PROBE)) return
        val appContext = context.applicationContext
        Thread({ runProbe(appContext, "main") }, "xd-s01-net-probe-main").start()
        var started = false
        var startError = "-"
        try {
            started = appContext.startService(
                Intent(appContext, EngineService::class.java).setAction(EngineService.ACTION_S01_NET_PROBE),
            ) != null
        } catch (t: Throwable) {
            startError = errText(t)
            Log.w(TAG, "engine probe startService failed: $startError")
        }
        writeTextAtomic(
            appContext,
            TRIGGER_LOG,
            "time=${System.currentTimeMillis()} proc=main engineStartService=${if (started) "ok" else "fail"} engineStartError=$startError complete=1\n",
        )
    }

    /**
     * Runs the probe in the current process. [role] is "main" or "engine" and selects the
     * log/raw file names; the process identity is always this process (self).
     */
    fun runProbe(context: Context, role: String) {
        if (!BuildConfig.DEBUG) return
        if (role != "main" && role != "engine") return
        val appUid = Process.myUid()
        val fields = LinkedHashMap<String, String>()
        val errors = ArrayList<String>()
        fields["proc"] = role
        fields["time"] = System.currentTimeMillis().toString()
        fields["pid"] = Process.myPid().toString()
        fields["appUid"] = appUid.toString()
        fields["processName"] = runCatching { Application.getProcessName() }.getOrDefault("-")
        fields["model"] = runCatching { Build.MODEL }.getOrDefault("-")
        fields["sdkInt"] = Build.VERSION.SDK_INT.toString()

        // ---- /proc/self/ns/net inode: readlink first, Os.stat fallback. ----
        val nsPath = "/proc/self/ns/net"
        var nsInode = ""
        var nsRaw = ""
        var nsMethod = "-"
        var readlinkOk = false
        var readlinkRaw = ""
        var readlinkErr = "-"
        try {
            readlinkRaw = Files.readSymbolicLink(Paths.get(nsPath)).toString()
            readlinkOk = true
            nsRaw = readlinkRaw
            nsMethod = "readSymbolicLink"
            nsInode = S01NetProbeParser.parseNetnsInode(readlinkRaw).orEmpty()
            if (nsInode.isEmpty()) readlinkErr = "unparsed:$readlinkRaw"
        } catch (t: Throwable) {
            readlinkErr = errText(t)
        }
        var statOk = false
        var statErr = "-"
        if (nsInode.isEmpty()) {
            try {
                val st = Os.stat(nsPath)
                statOk = true
                nsInode = st.st_ino.toString()
                nsRaw = "stat:st_ino=$nsInode"
                nsMethod = if (readlinkOk) "readSymbolicLink+Os.stat" else "Os.stat"
            } catch (t: Throwable) {
                statErr = errText(t)
                errors.add("netns:$statErr")
            }
        }
        if (nsInode.isEmpty()) errors.add("netns_inode_missing")
        fields["netnsInode"] = nsInode
        fields["netnsRaw"] = nsRaw.ifEmpty { "-" }
        fields["netnsMethod"] = nsMethod
        fields["netnsPath"] = nsPath
        fields["netnsReadlinkOk"] = readlinkOk.toString()
        fields["netnsReadlinkRaw"] = readlinkRaw.ifEmpty { "-" }
        fields["netnsReadlinkError"] = readlinkErr
        fields["netnsStatOk"] = statOk.toString()
        fields["netnsStatError"] = statErr

        // ---- /proc/self/net/tcp and tcp6 (app domain; may be denied by SELinux -> recorded as-is). ----
        val tcp = readAndParseFamily(context, role, "tcp", appUid, errors)
        for ((k, v) in tcp.fields) fields[k] = v
        val tcp6 = readAndParseFamily(context, role, "tcp6", appUid, errors)
        for ((k, v) in tcp6.fields) fields[k] = v

        fields["error"] = if (errors.isEmpty()) "-" else errors.joinToString(";")
        fields["complete"] = "1"
        val logName = if (role == "engine") ENGINE_LOG else MAIN_LOG
        writeTextAtomic(context, logName, S01NetProbeParser.formatFields(fields) + "\n")
        Log.i(TAG, "probe done proc=$role pid=${Process.myPid()} netnsInode=${nsInode.ifEmpty { "-" }} errors=${errors.size}")
    }

    private class FamilyResult(val fields: LinkedHashMap<String, String>)

    private fun readAndParseFamily(
        context: Context,
        role: String,
        family: String,
        appUid: Int,
        errors: MutableList<String>,
    ): FamilyResult {
        val out = LinkedHashMap<String, String>()
        val prefix = if (family == "tcp6") "tcp6" else "tcp"
        val path = "/proc/self/net/$family"
        val rawName = "s01-net-probe-$role-$family.txt"
        val errName = "s01-net-probe-$role-$family.err.txt"
        var text = ""
        var readOk = false
        var readErr = "-"
        try {
            text = FileInputStream(path).use { String(it.readBytes(), Charsets.UTF_8) }
            readOk = true
        } catch (t: Throwable) {
            readErr = errText(t)
            errors.add("$family:$readErr")
            try {
                writeTextAtomic(context, errName, "path=$path error=$readErr\n")
            } catch (ignored: Throwable) {
                // best effort only
            }
        }
        if (readOk) {
            try {
                writeTextAtomic(context, rawName, text)
            } catch (t: Throwable) {
                errors.add("$family:raw_write:${errText(t)}")
            }
        }
        val table = if (readOk) {
            S01NetProbeParser.parseTcpTable(text, family)
        } else {
            S01NetProbeParser.TcpTable(false, "read_failed", emptyList())
        }
        val appRows = table.appUidRows(appUid)
        val appListen = table.appUidListenCount(appUid)
        val otherRows = table.otherUidRows(appUid)
        val otherListen = table.otherUidListenCount(appUid)
        out["${prefix}ReadOk"] = readOk.toString()
        out["${prefix}ReadError"] = readErr
        out["${prefix}Path"] = path
        out["${prefix}Rows"] = table.rows.size.toString()
        out["${prefix}HeaderOk"] = table.headerOk.toString()
        out["${prefix}ParseOk"] = table.headerOk.toString()
        out["${prefix}ParseReason"] = table.reason
        out["${prefix}TotalListenCount"] = table.totalListenCount().toString()
        if (family == "tcp6") {
            out["appUidRows6"] = appRows.toString()
            out["tcp6ListenCount"] = appListen.toString()
            out["otherUidRows6"] = otherRows.toString()
            out["otherUidListenCount6"] = otherListen.toString()
        } else {
            out["appUidRows"] = appRows.toString()
            out["listenCount"] = appListen.toString()
            out["otherUidRows"] = otherRows.toString()
            out["otherUidListenCount"] = otherListen.toString()
        }
        if (readOk && !table.headerOk) errors.add("$family:parse:${table.reason}")
        return FamilyResult(out)
    }

    private fun extraIsTrue(intent: Intent, name: String): Boolean {
        @Suppress("DEPRECATION")
        val raw = intent.extras?.get(name) ?: return false
        return raw == true || (raw is String && raw.equals("true", ignoreCase = true))
    }

    private fun errText(t: Throwable): String = "${t.javaClass.simpleName}: ${t.message ?: "-"}"

    private fun writeTextAtomic(context: Context, name: String, text: String) {
        val dir = context.filesDir
        dir.mkdirs()
        val target = File(dir, name)
        val tmp = File(dir, "$name.tmp")
        try {
            FileOutputStream(tmp, false).use {
                it.write(text.toByteArray(Charsets.UTF_8))
                it.fd.sync()
            }
            if (target.exists()) target.delete()
            if (!tmp.renameTo(target)) {
                FileOutputStream(target, false).use { it.write(text.toByteArray(Charsets.UTF_8)) }
                tmp.delete()
            }
        } catch (t: Throwable) {
            Log.e(TAG, "probe write failed name=$name: ${errText(t)}")
            try {
                FileOutputStream(target, false).use { it.write(text.toByteArray(Charsets.UTF_8)) }
            } catch (ignored: Throwable) {
                // nothing else to do
            }
        }
    }
}
