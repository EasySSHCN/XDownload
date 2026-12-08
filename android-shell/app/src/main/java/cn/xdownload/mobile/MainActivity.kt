package cn.xdownload.mobile

import android.annotation.SuppressLint
import android.content.ActivityNotFoundException
import android.content.Intent
import android.net.Uri
import android.os.Bundle
import android.util.Log
import android.webkit.ConsoleMessage
import android.webkit.JavascriptInterface
import android.webkit.RenderProcessGoneDetail
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.activity.addCallback
import androidx.appcompat.app.AppCompatActivity
import java.io.BufferedReader
import java.io.File
import java.io.FileOutputStream
import java.io.InputStreamReader
import java.net.HttpURLConnection
import java.net.URL
import java.security.SecureRandom
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicReference
import kotlin.concurrent.thread

/**
 * XDownload Android 壳（Kotlin WebView）。
 *
 * 生命周期（对齐桌面 Tauri 壳 desktop/src-tauri/src/main.rs 的 spawn/poll/kill 行为）：
 *  1. onCreate   ：经 /system/bin/sh -c 包装拉起引擎 `applicationInfo.nativeLibraryDir/libxdengine.so --headless
 *                  --rpc-port 16800 --rpc-token <每次启动随机 32hex>`（sh 先把 $$ 写入 xd/engine.pid 再 exec，
 *                  exec 后同 pid 即引擎进程）。引擎数据目录通过环境变量 APPDATA=filesDir 注入
 *                  （引擎 config.DataDir = %APPDATA%\xdownload）。
 *  2. 就绪轮询  ：后台线程探测 `http://127.0.0.1:<port>/ui/?probe=1 == 200`，最多 15s
 *                  （30 × 500ms，与桌面壳一致）；引擎若因端口占用自动后移（16800→16801…），
 *                  从其 stdout 的 "on http://127.0.0.1:PORT/" 行解析真实端口。
 *  3. WebView    ：加载 `http://127.0.0.1:<port>/ui/?token=<token>`；引擎同源请求留在 WebView，
 *                  其余外链交系统浏览器；返回键 = WebView 后退，无历史则退出。
 *  4. onDestroy  ：先 RPC `aria2.shutdown`（引擎调度器落盘任务位图/状态）→ 等待 ≤1.5s →
 *                  Process.destroy()（SIGKILL，等价桌面壳 child.kill()）。
 *
 * 单实例：引擎为 --headless 无互斥体目标；壳在 spawn 前按 filesDir/xd/engine.pid 清扫上次残留
 * （同 UID 可 kill），保证 16800 可用。
 */
class MainActivity : AppCompatActivity() {

    private lateinit var webView: WebView
    private val engine = AtomicReference<Process?>(null)
    private val enginePort = AtomicInteger(RPC_PORT)
    private val token: String = randomToken()
    private var engineLog: File? = null

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        configureWebView()
        webView.loadDataWithBaseURL(null, loadingHtml(), "text/html", "utf-8", null)

        if (!startEngine()) {
            webView.loadDataWithBaseURL(
                null, errorHtml("引擎启动失败", "无法执行 ${File(applicationInfo.nativeLibraryDir, ENGINE_LIB)}\n" +
                    "（需 android:extractNativeLibs=\"true\" 与 arm64-v8a 设备）"),
                "text/html", "utf-8", null,
            )
            return
        }

        // 引擎就绪轮询必须离开主线程（NetworkOnMainThreadException）
        thread(name = "engine-ready", isDaemon = true) {
            val ok = waitEngineReady()
            runOnUiThread {
                if (isFinishing || isDestroyed) return@runOnUiThread
                if (ok) {
                    Log.i(TAG, "engine ready on port ${enginePort.get()}, loading UI")
                    webView.loadUrl(engineUiUrl())
                } else {
                    val p = engine.get()
                    val code = p?.let { if (it.isAlive) "alive" else "exit=${it.exitValue()}" }
                    Log.e(TAG, "engine not ready in ${READY_TIMEOUT_MS}ms ($code)")
                    webView.loadDataWithBaseURL(
                        null, errorHtml("引擎未在 ${READY_TIMEOUT_MS / 1000} 秒内就绪", logTail()),
                        "text/html", "utf-8", null,
                    )
                }
            }
        }

        // 返回键：WebView 有历史则后退，否则退出（退出 = onDestroy 杀引擎）
        onBackPressedDispatcher.addCallback(this) {
            if (webView.canGoBack()) {
                webView.goBack()
            } else {
                isEnabled = false
                onBackPressedDispatcher.onBackPressed()
            }
        }
    }

    override fun onDestroy() {
        val p = engine.getAndSet(null)
        // 网络 + 等待不能阻塞主线程；线程内完成 优雅 shutdown → destroy
        thread(name = "engine-stop", isDaemon = true) { stopEngine(p) }
        webView.destroy()
        super.onDestroy()
    }

    // ------------------------------------------------------------------ engine

    private fun startEngine(): Boolean {
        val bin = File(applicationInfo.nativeLibraryDir, ENGINE_LIB)
        if (!bin.canExecute()) {
            Log.e(TAG, "engine binary not executable: $bin")
            return false
        }
        val xdDir = File(filesDir, "xd").apply { mkdirs() }
        engineLog = File(xdDir, "engine.log").also { if (it.length() > MAX_LOG_BYTES) it.delete() }
        sweepStaleEngine(xdDir)

        // 经 /system/bin/sh 启动：$$ 写入 pid 文件（exec 后同 pid 即为引擎进程），
        // 不依赖 java.lang.Process.pid()（AGP 9.5.2/Kotlin 2.2.10 下该 API 无法解析）。
        val pidFile = File(xdDir, "engine.pid")
        val pb = ProcessBuilder(
            "/system/bin/sh", "-c",
            "echo \$\$ > \"\$0\"; exec \"\$@\"",
            pidFile.absolutePath,
            bin.absolutePath,
            "--headless",
            "--rpc-port", RPC_PORT.toString(),
            "--rpc-token", token,
        ).directory(filesDir)
        pb.environment().apply {
            // 引擎按 Windows 习惯以 %APPDATA%\xdownload 为数据目录（config.DataDir / initLog / panicToFile）
            put("APPDATA", filesDir.absolutePath)
            put("HOME", filesDir.absolutePath)
            put("TMPDIR", cacheDir.absolutePath)
            // 引擎 i18n.Detect 按子串匹配 zh-tw/zh-hant/zh/ko；Android 语言标签 zh-Hans-CN / zh-Hant-TW 均可命中
            put("LANG", Locale.getDefault().toLanguageTag())
        }
        pb.redirectErrorStream(true)
        val p = try {
            pb.start()
        } catch (e: Exception) {
            Log.e(TAG, "spawn engine failed", e)
            return false
        }
        engine.set(p)
        Log.i(TAG, "engine spawned bin=$bin pidFile=$pidFile")
        pumpEngineLog(p, pidFile)
        return true
    }

    /** 清扫上次残留引擎：壳进程被系统杀死时子进程可能存活并占住 RPC 端口。 */
    private fun sweepStaleEngine(xdDir: File) {
        val pidFile = File(xdDir, "engine.pid")
        val pid = runCatching { pidFile.readText().trim().toIntOrNull() }.getOrNull()
        pidFile.delete()
        if (pid == null || pid <= 0 || pid == android.os.Process.myPid()) return
        val proc = File("/proc/$pid")
        val isEngine = runCatching { File(proc, "cmdline").readText().contains(ENGINE_LIB) }.getOrDefault(false)
        if (!isEngine) return
        Log.w(TAG, "killing stale engine pid=$pid")
        runCatching { android.os.Process.killProcess(pid) }
        var waited = 0
        while (waited < 3000 && proc.exists()) {
            Thread.sleep(50)
            waited += 50
        }
    }

    /** 引擎 stdout/stderr → filesDir/xd/engine.log；同时解析真实监听端口。 */
    private fun pumpEngineLog(p: Process, pidFile: File) {
        thread(name = "engine-log", isDaemon = true) {
            try {
                BufferedReader(InputStreamReader(p.inputStream, Charsets.UTF_8)).use { r ->
                    FileOutputStream(engineLog, true).bufferedWriter().use { w ->
                        // sh 已在 exec 前写入 pid；短重试容忍极小竞态
                        var pid = "?"
                        for (i in 0 until 20) {
                            pid = runCatching { pidFile.readText().trim() }.getOrDefault("?")
                            if (pid != "?") break
                            Thread.sleep(25)
                        }
                        w.write("---- ${SimpleDateFormat("yyyy-MM-dd HH:mm:ss", Locale.US).format(Date())} spawn pid=$pid ----")
                        w.newLine()
                        while (true) {
                            val line = r.readLine() ?: break
                            w.write(line)
                            w.newLine()
                            w.flush()
                            // "XDownload v1.2.9 headless: RPC+WebUI on http://127.0.0.1:16800/ (token ...)"
                            PORT_REGEX.find(line)?.let { m ->
                                m.groupValues[1].toIntOrNull()?.let { port ->
                                    enginePort.set(port)
                                    Log.i(TAG, "engine reported listening port $port")
                                }
                            }
                        }
                    }
                }
            } catch (e: Exception) {
                Log.w(TAG, "engine log pump ended: $e")
            }
        }
    }

    private fun waitEngineReady(): Boolean {
        val deadline = System.currentTimeMillis() + READY_TIMEOUT_MS
        while (true) {
            if (probeUi()) return true
            val p = engine.get()
            if (p != null && !p.isAlive) {
                Log.e(TAG, "engine exited early: code=${runCatching { p.exitValue() }.getOrDefault(-1)}")
                return false
            }
            if (System.currentTimeMillis() >= deadline) return false
            Thread.sleep(READY_POLL_MS)
        }
    }

    private fun probeUi(): Boolean = try {
        // AUTH-READ：引擎 v1.3.x 起 /ui/ 静态资源要求 token（webui.SetAuthToken），
        // 无 token 探测恒 401 → 就绪轮询永不通过（15s 超时错误页）。探测 URL 与
        // WebView 实际加载一致地携带 token（期望 200）；401 仅在 token 校验失配
        // 但引擎已监听时出现——与引擎端单实例探测同语义（main.go: 200 || 401 = 存活）。
        val c = URL("http://$ENGINE_HOST:${enginePort.get()}/ui/?probe=1&token=$token").openConnection() as HttpURLConnection
        c.connectTimeout = PROBE_TIMEOUT_MS
        c.readTimeout = PROBE_TIMEOUT_MS
        try {
            val code = c.responseCode
            code == 200 || code == 401
        } finally {
            c.disconnect()
        }
    } catch (_: Exception) {
        false
    }

    private fun engineUiUrl(): String = "http://$ENGINE_HOST:${enginePort.get()}/ui/?token=$token"

    private fun stopEngine(p: Process?) {
        if (p == null) return
        // 1) 优雅：aria2.shutdown → 引擎 scheduler.Shutdown()（任务位图/状态落盘）
        rpcShutdown()
        var waited = 0
        while (waited < GRACEFUL_WAIT_MS && p.isAlive) {
            Thread.sleep(50)
            waited += 50
        }
        // 2) 兜底：SIGKILL（引擎 headless 下 ServeMux 不会自行退出；与桌面壳 child.kill() 同语义）
        runCatching { p.destroy() }
        waited = 0
        while (waited < 2000 && p.isAlive) {
            Thread.sleep(50)
            waited += 50
        }
        Log.i(TAG, "engine stopped (alive=${p.isAlive})")
    }

    private fun rpcShutdown() {
        try {
            val c = URL("http://$ENGINE_HOST:${enginePort.get()}/jsonrpc").openConnection() as HttpURLConnection
            c.requestMethod = "POST"
            c.connectTimeout = PROBE_TIMEOUT_MS
            c.readTimeout = PROBE_TIMEOUT_MS
            c.setRequestProperty("Authorization", "Bearer $token")
            c.setRequestProperty("Content-Type", "application/json")
            c.doOutput = true
            c.outputStream.use { it.write(SHUTDOWN_RPC.toByteArray()) }
            Log.i(TAG, "aria2.shutdown → ${c.responseCode}")
        } catch (e: Exception) {
            Log.w(TAG, "aria2.shutdown failed: $e")
        }
    }

    private fun logTail(): String {
        val f = engineLog ?: return "(no engine log)"
        return runCatching {
            f.readLines().takeLast(40).joinToString("\n")
        }.getOrDefault("(unreadable engine log)")
    }

    // ------------------------------------------------------------------ webview

    @SuppressLint("SetJavaScriptEnabled")
    private fun configureWebView() {
        webView = WebView(this)
        setContentView(webView)
        with(webView.settings) {
            javaScriptEnabled = true
            domStorageEnabled = true
            databaseEnabled = true
            allowFileAccess = false
            allowContentAccess = false
            // false：window.open / target=_blank 不开新窗口，而是进入当前 WebView 的
            // shouldOverrideUrlLoading → 外链统一交系统浏览器
            setSupportMultipleWindows(false)
            setSupportZoom(false)
            builtInZoomControls = false
            displayZoomControls = false
            loadWithOverviewMode = true
            useWideViewPort = true
            mediaPlaybackRequiresUserGesture = true
            mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
            cacheMode = WebSettings.LOAD_DEFAULT
        }
        if (BuildConfig.DEBUG) {
            // chrome://inspect 远程调试（仅 debug 构建）
            WebView.setWebContentsDebuggingEnabled(true)
        }
        // 错误页「重试」按钮：重建 Activity（走完整 onCreate → 新引擎 + 新 WebView）
        webView.addJavascriptInterface(object {
            @JavascriptInterface
            fun retry() {
                runOnUiThread { recreate() }
            }
        }, "XdShell")

        webView.webViewClient = object : WebViewClient() {
            override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
                val u = request.url
                if (isEngineUrl(u) || u.scheme == "about" || u.scheme == "data") return false
                openExternal(u)
                return true
            }

            override fun onReceivedError(view: WebView, request: WebResourceRequest, error: WebResourceError) {
                if (request.isForMainFrame) {
                    Log.e(TAG, "main-frame error ${error.errorCode} ${error.description} ${request.url}")
                    view.loadDataWithBaseURL(
                        null, errorHtml("页面加载失败", "${error.description} (${error.errorCode})\n${request.url}"),
                        "text/html", "utf-8", null,
                    )
                }
            }

            override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
                // 渲染进程崩溃：必须销毁并重建 WebView（返回 false 会导致整个应用被杀）
                Log.e(TAG, "webview renderer gone (crash=${detail.didCrash()}) → recreate")
                recreate()
                return true
            }
        }
        webView.webChromeClient = object : WebChromeClient() {
            override fun onConsoleMessage(msg: ConsoleMessage): Boolean {
                Log.d(TAG, "web[${msg.messageLevel()}] ${msg.message()} @${msg.lineNumber()}")
                return true
            }
        }
    }

    private fun isEngineUrl(u: Uri): Boolean =
        (u.scheme == "http" || u.scheme == "https") &&
            u.host in ENGINE_HOSTS && (u.port == -1 || u.port == enginePort.get())

    private fun openExternal(u: Uri) {
        try {
            startActivity(Intent(Intent.ACTION_VIEW, u))
        } catch (e: ActivityNotFoundException) {
            Log.w(TAG, "no handler for $u")
        }
    }

    // ------------------------------------------------------------------ pages

    private fun loadingHtml(): String = """<!doctype html><html><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1,viewport-fit=cover">
<style>body{margin:0;background:#0f1115;color:#9ca3af;font:15px system-ui,sans-serif;display:flex;flex-direction:column;
align-items:center;justify-content:center;height:100vh;gap:18px}
.s{width:38px;height:38px;border:3px solid #2a2f3a;border-top-color:#4f8cff;border-radius:50%;animation:r .9s linear infinite}
@keyframes r{to{transform:rotate(360deg)}}</style></head>
<body><div class="s"></div><div>XDownload 引擎启动中…</div></body></html>"""

    private fun errorHtml(title: String, detail: String): String {
        val esc = detail.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;")
        return """<!doctype html><html><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1,viewport-fit=cover">
<style>body{margin:0;background:#0f1115;color:#e5e7eb;font:15px system-ui,sans-serif;padding:32px;box-sizing:border-box}
h2{color:#ef4444;font-size:18px;margin:0 0 16px}pre{white-space:pre-wrap;word-break:break-all;color:#9ca3af;font-size:12px;
background:#171a20;border-radius:8px;padding:12px;max-height:50vh;overflow:auto}
button{margin-top:20px;background:#4f8cff;color:#fff;border:0;border-radius:8px;padding:12px 28px;font-size:15px}</style></head>
<body><h2>$title</h2><pre>$esc</pre><button onclick="XdShell.retry()">重试</button></body></html>"""
    }

    companion object {
        private const val TAG = "XdShell"
        private const val ENGINE_LIB = "libxdengine.so"
        private const val RPC_PORT = 16800
        private const val ENGINE_HOST = "127.0.0.1"
        private val ENGINE_HOSTS = setOf("127.0.0.1", "localhost")
        private const val READY_TIMEOUT_MS = 15_000L
        private const val READY_POLL_MS = 500L
        private const val PROBE_TIMEOUT_MS = 800
        private const val GRACEFUL_WAIT_MS = 1_500L
        private const val MAX_LOG_BYTES = 2L * 1024 * 1024
        private const val SHUTDOWN_RPC = """{"jsonrpc":"2.0","id":"xd-shell","method":"aria2.shutdown"}"""
        private val PORT_REGEX = Regex("""on http://127\.0\.0\.1:(\d+)/""")

        private fun randomToken(): String {
            val b = ByteArray(16)
            SecureRandom().nextBytes(b)
            return b.joinToString("") { String.format("%02x", it) }
        }
    }
}
