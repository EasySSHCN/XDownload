package cn.xdownload.mobile

import android.Manifest
import android.annotation.SuppressLint
import android.content.ActivityNotFoundException
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Color
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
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
import android.widget.Toast
import androidx.activity.OnBackPressedCallback
import androidx.appcompat.app.AppCompatActivity
import androidx.core.view.ViewCompat
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import org.json.JSONObject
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
 *                  其余外链交系统浏览器；返回键见下「返回栈」。
 *  4. onDestroy  ：先 RPC `aria2.shutdown`（引擎调度器落盘任务位图/状态）→ 等待 ≤1.5s →
 *                  Process.destroy()（SIGKILL，等价桌面壳 child.kill()）。
 *
 * 单实例：引擎为 --headless 无互斥体目标；壳在 spawn 前按 filesDir/xd/engine.pid 清扫上次残留
 * （同 UID 可 kill），保证 16800 可用。
 *
 * MOBUI-20261210 壳端配套（《XDownload手机版UI设计方案》v1.2 §8 Android 表，M3 收敛版）：
 *  · edge-to-edge   ：WindowCompat.setDecorFitsSystemWindows(false)，WebView 铺满窗口；系统栏 inset 经
 *                      CSS 变量 --xd-safe-{top,bottom,left,right} 注入页面（WebUI 取 env() 与变量的较大值），
 *                      键盘弹出时 WebView 自行缩高避让；系统栏图标明暗随页面主题。
 *  · 平台注入       ：引擎 UI onPageFinished → `window.nxdPlatform="android"`。
 *  · 返回栈         ：返回键先问 `window.nxdAndroidBack()`（同步 boolean；2s 无应答按 false）→
 *                      true = WebUI 已消费（sheet/详情页/二级页/批量态）；false = 现状行为
 *                      （WebView.canGoBack() 后退，否则 finish → onDestroy 杀引擎）。
 *  · 分享接收       ：ACTION_SEND(text/plain) → 提取首个 http(s)/magnet 链接 → `window.nxdOpenNewTask(url)`
 *                      （页面未就绪时缓存 pendingShare，冷启动待 UI 加载后投递；桥函数就绪前 10×200ms 短轮询）。
 *  · 前台服务       ：活动任务 > 0 时拉起 DownloadForegroundService（F3 常驻进度通知）；onDestroy 停止。
 *  · 网络监听       ：NetworkMonitor → `window.nxdOnNetworkMetered(boolean)`（F1 计费网络提示）。
 */
class MainActivity : AppCompatActivity() {

    private lateinit var webView: WebView
    private val engine = AtomicReference<Process?>(null)
    private val enginePort = AtomicInteger(RPC_PORT)
    private val token: String = randomToken()
    private var engineLog: File? = null

    // ------------------------------------------------------------------ MOBUI：壳端配套状态
    private val uiHandler = Handler(Looper.getMainLooper())
    private lateinit var backCallback: OnBackPressedCallback
    @Volatile private var destroyed = false
    private var uiReady = false            // 引擎 WebUI 页面已加载完成（/ui/ 的 onPageFinished）
    private var started = false            // Activity 处于 started 区间（前台服务只在此区间拉起）
    private var resumed = false            // 处于 resumed 区间（运行时权限请求只在此区间发起）
    private var engineReady = false        // 引擎就绪轮询已通过
    private var pendingShare: String? = null   // 冷启动分享：待页面就绪后投递的链接
    private var shareTries = 0
    private var backPending = false        // 返回键桥在途（防连按重入）
    private var networkMonitor: NetworkMonitor? = null
    @Volatile private var meteredNow: Boolean? = null
    @Volatile private var watchGen = 0
    @Volatile private var lastFgsStartAt = 0L
    // 系统栏 inset（px）→ 注入页面 CSS 变量
    @Volatile private var safeTop = 0
    @Volatile private var safeBottom = 0
    @Volatile private var safeLeft = 0
    @Volatile private var safeRight = 0

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        configureWebView()
        webView.loadDataWithBaseURL(null, loadingHtml(), "text/html", "utf-8", null)

        // 返回键：先交 WebUI 返回栈（nxdAndroidBack），未消费再走 WebView 后退 / 退出（退出 = onDestroy 杀引擎）
        backCallback = object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() = onBackKey()
        }
        onBackPressedDispatcher.addCallback(this, backCallback)
        networkMonitor = NetworkMonitor.start(this) { metered ->
            meteredNow = metered
            if (uiReady) runJs("window.nxdOnNetworkMetered($metered);")
        }
        handleShareIntent(intent)

        if (!startEngine()) {
            webView.loadDataWithBaseURL(
                null, errorHtml(
                    getString(R.string.shell_start_failed),
                    getString(R.string.shell_start_failed_detail, File(applicationInfo.nativeLibraryDir, ENGINE_LIB).absolutePath),
                ),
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
                    engineReady = true
                    webView.loadUrl(engineUiUrl())
                    startActiveWatch()
                } else {
                    val p = engine.get()
                    val code = p?.let { if (it.isAlive) "alive" else "exit=${it.exitValue()}" }
                    Log.e(TAG, "engine not ready in ${READY_TIMEOUT_MS}ms ($code)")
                    webView.loadDataWithBaseURL(
                        null, errorHtml(getString(R.string.shell_not_ready, READY_TIMEOUT_MS / 1000), logTail()),
                        "text/html", "utf-8", null,
                    )
                }
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        // launchMode=singleTask：应用已在运行时系统分享走这里（Activity 不重建，引擎不受影响）
        setIntent(intent)
        handleShareIntent(intent)
    }

    override fun onStart() {
        super.onStart()
        started = true
        startActiveWatch()
    }

    override fun onStop() {
        started = false
        watchGen++   // 停掉活动任务巡检线程
        // 末次探测：覆盖「刚加任务立刻按 Home」的竞态——引擎仍有活动任务则尽力拉起前台服务
        if (engineReady && !destroyed) {
            val port = enginePort.get()
            val tok = token
            thread(name = "xd-last-probe", isDaemon = true) {
                if (destroyed) return@thread
                val n = runCatching { EngineRpc.active(port, tok)?.count ?: 0 }.getOrDefault(0)
                if (n > 0 && !destroyed) runOnUiThread { tryStartForegroundService(askPermission = false) }
            }
        }
        super.onStop()
    }

    override fun onResume() {
        super.onResume()
        resumed = true
    }

    override fun onPause() {
        resumed = false
        super.onPause()
    }

    override fun onDestroy() {
        destroyed = true
        started = false
        resumed = false
        uiReady = false
        watchGen++
        networkMonitor?.stop()
        networkMonitor = null
        // F3：常驻通知前台服务随宿主退出（引擎在本 Activity 销毁时关闭）
        try {
            stopService(Intent(this, DownloadForegroundService::class.java))
        } catch (e: Exception) {
            Log.w(TAG, "stop DownloadForegroundService failed: $e")
        }
        uiHandler.removeCallbacksAndMessages(null)
        val p = engine.getAndSet(null)
        // 网络 + 等待不能阻塞主线程；线程内完成 优雅 shutdown → destroy（既有链路原样保留）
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
        val f = engineLog ?: return getString(R.string.shell_log_missing)
        return runCatching {
            f.readLines().takeLast(40).joinToString("\n")
        }.getOrDefault(getString(R.string.shell_log_unreadable))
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

            /** 页面主题探针回传（JS 桥线程）：true = 页面为深色 → 系统栏图标保持浅色。 */
            @JavascriptInterface
            fun uiDark(dark: Boolean) {
                runOnUiThread { if (!destroyed) setBarsAppearance(lightBars = !dark) }
            }
        }, "XdShell")

        webView.webViewClient = object : WebViewClient() {
            override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
                val u = request.url
                if (isEngineUrl(u) || u.scheme == "about" || u.scheme == "data") return false
                openExternal(u)
                return true
            }

            override fun onPageFinished(view: WebView, url: String?) {
                // 只对引擎 UI 页生效（壳自身的 data: 加载/错误页不注入）
                if (url == null || !isEngineUiUrl(url)) return
                uiReady = true
                // 契约：壳 → WebUI 平台标识（WebUI 每次渲染读取，不缓存；注入后下一帧即生效）
                runJs("window.nxdPlatform='android';")
                pushSafeArea()
                runJs(THEME_PROBE_JS)
                meteredNow?.let { m -> runJs("window.nxdOnNetworkMetered($m);") }
                deliverPendingShare()
            }

            override fun onReceivedError(view: WebView, request: WebResourceRequest, error: WebResourceError) {
                if (request.isForMainFrame) {
                    uiReady = false
                    Log.e(TAG, "main-frame error ${error.errorCode} ${error.description} ${request.url}")
                    view.loadDataWithBaseURL(
                        null, errorHtml(
                            getString(R.string.shell_page_failed),
                            "${error.description} (${error.errorCode})\n${request.url}",
                        ),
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
        // edge-to-edge：系统栏 inset 透传。WebView 不自行留白（内容铺到系统栏下方，由 WebUI 按
        // --xd-safe-* 留出安全区）；仅键盘弹出时用底部内边距把网页视口顶到键盘上方。
        ViewCompat.setOnApplyWindowInsetsListener(webView) { v, insets ->
            val bars = insets.getInsets(WindowInsetsCompat.Type.systemBars())
            val imeVisible = insets.isVisible(WindowInsetsCompat.Type.ime())
            val ime = insets.getInsets(WindowInsetsCompat.Type.ime())
            safeTop = bars.top
            safeBottom = if (imeVisible) 0 else bars.bottom
            safeLeft = bars.left
            safeRight = bars.right
            val pad = if (imeVisible) maxOf(0, ime.bottom - bars.bottom) else 0
            if (v.paddingBottom != pad) v.setPadding(0, 0, 0, pad)
            pushSafeArea()
            insets
        }
    }

    /** edge-to-edge：内容铺到状态栏/导航栏下方，系统栏透明（targetSdk 34 未强制，显式开启）。 */
    private fun enableEdgeToEdge() {
        WindowCompat.setDecorFitsSystemWindows(window, false)
        window.statusBarColor = Color.TRANSPARENT
        window.navigationBarColor = Color.TRANSPARENT
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            // Android 10+ 对透明系统栏强制加对比度遮罩 → 关掉才是真透明
            window.isStatusBarContrastEnforced = false
            window.isNavigationBarContrastEnforced = false
        }
    }

    /** 系统栏图标明暗随页面主题：浅色页面用深色图标（否则状态栏时间/电量不可见）。 */
    private fun setBarsAppearance(lightBars: Boolean) {
        try {
            val c = WindowInsetsControllerCompat(window, window.decorView)
            c.isAppearanceLightStatusBars = lightBars
            c.isAppearanceLightNavigationBars = lightBars
        } catch (e: Exception) {
            Log.w(TAG, "setBarsAppearance failed: $e")
        }
    }

    /** 把系统栏 inset 写入页面 CSS 变量（WebUI：max(env(safe-area-inset-*), var(--xd-safe-*))）。 */
    private fun pushSafeArea() {
        if (!uiReady) return
        runJs(
            "(function(){var s=document.documentElement.style;" +
                "s.setProperty('--xd-safe-top','${safeTop}px');" +
                "s.setProperty('--xd-safe-bottom','${safeBottom}px');" +
                "s.setProperty('--xd-safe-left','${safeLeft}px');" +
                "s.setProperty('--xd-safe-right','${safeRight}px');})()",
        )
    }

    /** 主线程执行 JS；[cb] 收到 evaluateJavascript 的原始结果字面量（"true" / "null" …），页面已销毁时收到 null。 */
    private fun runJs(js: String, cb: ((String?) -> Unit)? = null) {
        if (destroyed) {
            cb?.invoke(null)
            return
        }
        try {
            webView.evaluateJavascript(js) { raw -> if (!destroyed) cb?.invoke(raw) }
        } catch (e: Exception) {
            Log.w(TAG, "evaluateJavascript failed: $e")
            cb?.invoke(null)
        }
    }

    private fun isEngineUrl(u: Uri): Boolean =
        (u.scheme == "http" || u.scheme == "https") &&
            u.host in ENGINE_HOSTS && (u.port == -1 || u.port == enginePort.get())

    private fun isEngineUiUrl(url: String): Boolean = try {
        val u = Uri.parse(url)
        isEngineUrl(u) && u.path?.startsWith("/ui/") == true
    } catch (_: Exception) {
        false
    }

    private fun openExternal(u: Uri) {
        try {
            startActivity(Intent(Intent.ACTION_VIEW, u))
        } catch (e: ActivityNotFoundException) {
            Log.w(TAG, "no handler for $u")
        }
    }

    // ------------------------------------------------------------------ MOBUI：返回栈

    /** 返回键：WebUI 返回栈优先（sheet → 详情页 → 设置二级页 → 批量态），未消费再走壳的现状行为。 */
    private fun onBackKey() {
        if (backPending || isFinishing || destroyed) return
        if (!uiReady) {          // 加载页/错误页/引擎未就绪：桥不存在，直接走现状行为（不等 2s 超时）
            legacyBack()
            return
        }
        backPending = true
        val timeout = Runnable {
            if (backPending) {   // 页面无应答（JS 线程卡死等）：按 false 处理
                backPending = false
                legacyBack()
            }
        }
        uiHandler.postDelayed(timeout, BACK_BRIDGE_TIMEOUT_MS)
        runJs("(function(){try{return !!(window.nxdAndroidBack&&window.nxdAndroidBack())}catch(e){return false}})()") { raw ->
            uiHandler.removeCallbacks(timeout)
            if (!backPending) return@runJs   // 超时分支已执行，丢弃迟到结果
            backPending = false
            if (raw != "true") legacyBack()  // null（页面无 JS / 桥缺失）同样按 false
        }
    }

    /** 改造前的返回行为：WebView 有历史则后退，否则退出（退出 = onDestroy 杀引擎）。 */
    private fun legacyBack() {
        if (webView.canGoBack()) {
            webView.goBack()
        } else {
            backCallback.isEnabled = false
            onBackPressedDispatcher.onBackPressed()
        }
    }

    // ------------------------------------------------------------------ MOBUI：系统分享接收（F2）

    /**
     * 解析 ACTION_SEND：返回首个 http(s)/magnet 链接；分享了文本但不含链接返回空串；非分享 Intent 返回 null。
     */
    private fun extractShareLink(i: Intent?): String? {
        if (i == null || i.action != Intent.ACTION_SEND) return null
        var text = i.getStringExtra(Intent.EXTRA_TEXT)
        val cd = i.clipData
        if (text.isNullOrBlank() && cd != null && cd.itemCount > 0) {
            text = cd.getItemAt(0).coerceToText(this).toString()
        }
        if (text.isNullOrBlank()) return ""
        val m = SHARE_LINK_REGEX.find(text) ?: return ""
        return trimLinkTail(m.value)
    }

    /**
     * 剔除链接尾部粘连的句读/引号（中英文；聊天分享常在链接后紧跟句号）；
     * 右圆括号仅在多于左括号时剔除——保留维基式含括号 URL（/wiki/Foo_(bar)）。
     */
    private fun trimLinkTail(url: String): String {
        var s = url
        while (s.isNotEmpty()) {
            val c = s.last()
            if (c in ".,;:!?，。；：！？、\"'“”‘’") {
                s = s.dropLast(1)
                continue
            }
            if (c == ')' && s.count { it == ')' } > s.count { it == '(' }) {
                s = s.dropLast(1)
                continue
            }
            break
        }
        return s
    }

    private fun handleShareIntent(i: Intent?) {
        val link = extractShareLink(i) ?: return
        if (link.isEmpty()) {
            Toast.makeText(this, R.string.share_no_link, Toast.LENGTH_SHORT).show()
            return
        }
        pendingShare = link
        shareTries = 0
        deliverPendingShare()
    }

    /** 冷启动分享：页面就绪（桥函数存在且启动遮罩已撤）后投递；就绪前 10 × 200ms 短轮询。 */
    private fun deliverPendingShare() {
        val link = pendingShare ?: return
        if (!uiReady || destroyed || isFinishing) return
        if (shareTries >= SHARE_MAX_TRIES) {
            pendingShare = null
            return
        }
        shareTries++
        runJs(
            "(function(){try{return typeof window.nxdOpenNewTask==='function'" +
                "&&!document.body.classList.contains('xd-boot')}catch(e){return false}})()",
        ) { raw ->
            val l = pendingShare
            if (l == null || !uiReady || destroyed) return@runJs
            if (raw == "true") {
                pendingShare = null
                runJs("window.nxdOpenNewTask(${JSONObject.quote(l)});")
            } else if (shareTries >= SHARE_MAX_TRIES) {
                pendingShare = null
            } else {
                uiHandler.postDelayed({ deliverPendingShare() }, SHARE_RETRY_MS)
            }
        }
    }

    // ------------------------------------------------------------------ MOBUI：前台服务（F3）

    /**
     * 活动任务巡检（引擎就绪 + Activity started 期间，1s 一拍）：tellActive > 0 且前台服务未运行 → 拉起。
     * Android 12+ 禁止后台启动前台服务，故巡检只在 Activity 可见区间运行；onStop 另做末次探测兜底。
     */
    private fun startActiveWatch() {
        if (!started || !engineReady || destroyed || isFinishing) return
        val gen = ++watchGen
        thread(name = "xd-active-watch", isDaemon = true) {
            while (gen == watchGen && started && !destroyed) {
                val n = runCatching { EngineRpc.active(enginePort.get(), token)?.count ?: 0 }.getOrDefault(0)
                if (n > 0 && !DownloadForegroundService.isRunning) {
                    runOnUiThread { if (gen == watchGen && started) tryStartForegroundService(askPermission = true) }
                }
                try {
                    Thread.sleep(WATCH_POLL_MS)
                } catch (_: InterruptedException) {
                    return@thread
                }
            }
        }
    }

    private fun tryStartForegroundService(askPermission: Boolean) {
        if (destroyed || isFinishing || !engineReady || DownloadForegroundService.isRunning) return
        val now = System.currentTimeMillis()
        if (now - lastFgsStartAt < FGS_START_COOLDOWN_MS) return
        lastFgsStartAt = now
        if (askPermission) askNotificationPermissionOnce()
        try {
            startForegroundService(DownloadForegroundService.intent(this, enginePort.get(), token))
        } catch (e: Exception) {
            // Android 12+：不在前台启动位时抛 ForegroundServiceStartNotAllowedException；静默降级（无前台服务）
            Log.w(TAG, "foreground service start not allowed: $e")
        }
    }

    /**
     * Android 13+ 通知运行时权限：仅在首次出现活动任务且页面可见时请求一次（用户拒绝/永不再问后不再打扰）。
     * 未授权时前台服务照常运行，仅通知不展示（不崩溃）。
     */
    private fun askNotificationPermissionOnce() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU || !resumed) return
        if (checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED) return
        val sp = getSharedPreferences(PREFS, MODE_PRIVATE)
        if (sp.getBoolean(KEY_NOTIF_ASKED, false)) return
        sp.edit().putBoolean(KEY_NOTIF_ASKED, true).apply()
        try {
            requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS), REQ_POST_NOTIFICATIONS)
        } catch (e: Exception) {
            Log.w(TAG, "requestPermissions(POST_NOTIFICATIONS) failed: $e")
        }
    }

    // ------------------------------------------------------------------ pages

    /** 壳自身页面通用样式：深色底 + 安全区内边距（edge-to-edge 下不被状态栏/导航栏压住）。 */
    private fun shellCss(extra: String): String = """
:root{--st:${safeTop}px;--sb:${safeBottom}px;--sl:${safeLeft}px;--sr:${safeRight}px}
body{margin:0;background:#0f1115;color:#e5e7eb;font:15px system-ui,sans-serif;box-sizing:border-box;
padding:calc(24px + var(--st)) calc(24px + var(--sr)) calc(24px + var(--sb)) calc(24px + var(--sl))}
$extra"""

    private fun esc(s: String): String = s.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;")

    private fun loadingHtml(): String = """<!doctype html><html><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1,viewport-fit=cover">
<style>${shellCss(
        "height:100vh;display:flex;flex-direction:column;align-items:center;justify-content:center;gap:18px",
    )}
.s{width:38px;height:38px;border:3px solid #2a2f3a;border-top-color:#4f8cff;border-radius:50%;animation:r .9s linear infinite}
@keyframes r{to{transform:rotate(360deg)}}</style></head>
<body><div class="s"></div><div>${esc(getString(R.string.shell_starting))}</div></body></html>"""

    private fun errorHtml(title: String, detail: String): String = """<!doctype html><html><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1,viewport-fit=cover">
<style>${shellCss("")}
h2{color:#ef4444;font-size:18px;margin:0 0 16px}pre{white-space:pre-wrap;word-break:break-all;color:#9ca3af;font-size:12px;
background:#171a20;border-radius:8px;padding:12px;max-height:50vh;overflow:auto}
button{margin-top:20px;background:#4f8cff;color:#fff;border:0;border-radius:8px;padding:12px 28px;font-size:15px}</style></head>
<body><h2>${esc(title)}</h2><pre>${esc(detail)}</pre><button onclick="XdShell.retry()">${esc(getString(R.string.shell_retry))}</button></body></html>"""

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

        // MOBUI-20261210：桥时序参数
        private const val BACK_BRIDGE_TIMEOUT_MS = 2_000L     // 返回键桥：nxdAndroidBack 无应答按 false
        private const val SHARE_MAX_TRIES = 10                // 分享投递：桥函数就绪前短轮询次数
        private const val SHARE_RETRY_MS = 200L
        private const val WATCH_POLL_MS = 1_000L              // 活动任务巡检间隔
        private const val FGS_START_COOLDOWN_MS = 3_000L      // 前台服务拉起冷却（startForegroundService 异步生效）
        private const val PREFS = "xd-shell"
        private const val KEY_NOTIF_ASKED = "notif_asked"
        private const val REQ_POST_NOTIFICATIONS = 1001
        /** 分享文本中的可下载链接：http(s):// 或 magnet:?xt=，遇空白/引号/尖括号结束。 */
        private val SHARE_LINK_REGEX = Regex("""(?i)(?:https?://|magnet:\?xt=)[^\s<>"'\\\u3000]+""")

        /**
         * 页面主题探针：按 body 背景亮度判定深浅并回传壳（系统栏图标明暗跟随 WebUI 的
         * light/dark/follow-system/皮肤包；桌面与移动断点、语言切换均适用，不依赖具体 token 名）。
         */
        private const val THEME_PROBE_JS = """(function(){
  if (window.__xdThemeProbe) return; window.__xdThemeProbe = 1;
  function rep(){ try {
    var c = getComputedStyle(document.body).backgroundColor;
    var a = (c.match(/[\d.]+/g) || []).map(parseFloat);
    if (a.length < 3) return;
    var lum = (0.2126 * a[0] + 0.7152 * a[1] + 0.0722 * a[2]) / 255;
    if (window.XdShell && XdShell.uiDark) XdShell.uiDark(lum < 0.5);
  } catch (e) {} }
  rep();
  try {
    new MutationObserver(rep).observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme', 'style', 'class'] });
    new MutationObserver(rep).observe(document.body, { attributes: true, attributeFilter: ['style', 'class'] });
  } catch (e) {}
  try {
    var mq = window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)');
    if (mq && mq.addEventListener) mq.addEventListener('change', rep);
  } catch (e) {}
  setTimeout(rep, 300); setTimeout(rep, 1500);
})()"""

        private fun randomToken(): String {
            val b = ByteArray(16)
            SecureRandom().nextBytes(b)
            return b.joinToString("") { String.format("%02x", it) }
        }
    }
}
