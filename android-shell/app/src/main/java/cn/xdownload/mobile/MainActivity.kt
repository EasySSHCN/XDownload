package cn.xdownload.mobile

import android.Manifest
import android.annotation.SuppressLint
import android.content.ActivityNotFoundException
import android.content.Intent
import android.content.IntentFilter
import android.content.pm.PackageManager
import android.graphics.Color
import android.net.Uri
import android.os.BatteryManager
import android.os.Build
import android.os.Bundle
import android.os.Environment
import android.os.Handler
import android.os.Looper
import android.os.StatFs
import android.os.VibrationEffect
import android.os.Vibrator
import android.os.VibratorManager
import android.provider.DocumentsContract
import android.provider.Settings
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
import androidx.activity.result.ActivityResultLauncher
import androidx.activity.result.contract.ActivityResultContracts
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
 *  · SAF 目录       ：`XdShell.pickDownloadDir()` → ACTION_OPEN_DOCUMENT_TREE → tree Uri 映射为引擎可用的
 *                     文件系统路径（`primary:Download/x` → /storage/emulated/0/Download/x；
 *                     `1A2B-3C4D:foo` → /storage/1A2B-3C4D/foo）→ `window.nxdOnDirPicked(path)`；
 *                     映射失败/用户取消 → `window.nxdOnDirPickFailed(msg)`（F4）。不申请存储权限。
 *                     P2：相对段含 `..` 直接拒绝（不拼路径），normalize 后还要在卷根内
 *                     （`SafPathMapper`，JVM 单测覆盖）；映射成功后登记 tree 根，任何交回 WebUI
 *                     的路径都先校验仍在该根内（`saf_tree_root` / `saf_allowed_root`）。
 *  · 开机自启开关   ：`XdShell.setBootAutostart(boolean)` / `getBootAutostart()` → SharedPreferences
 *                     键 `boot_autostart`（默认 false），由 BootReceiver 在 BOOT_COMPLETED 时读取（F5）。
 *  · 电量/存储守护   ：30s 上报 `{battery,charging,freeBytes}` → `window.nxdOnDeviceState(obj)`（F7）；
 *                     阈值判定（低电量/存储不足）全部在 WebUI，壳只报事实。
 *  · 触觉反馈       ：`XdShell.vibrate(kind)`（kind=pause/resume/delete/done）关键操作 10–25ms 短震；
 *                     开关存 `xd-shell/haptic`（默认开），`getHaptic()`/`setHaptic()` 供设置页读写。
 *                     振动器优先 `VibratorManager.defaultVibrator`（API 31+），否则 `Vibrator` 服务。
 *  · 桌面小组件     ：引擎就绪时把真实 RPC 端点（port/token）写入 `xd-shell/engine_port|engine_token`
 *                     供 `SpeedWidgetProvider` 读取；引擎退出时清掉端口并主动刷新一次小组件（F8）。
 *  · 小组件跳转     ：小组件 PendingIntent 带 `EXTRA_OPEN_TASKS` → onCreate/onNewIntent 读后即清
 *                     → 页面就绪后注入 `window.nxdOpenTasks()`（WebUI 收起弹层并切「任务」页）。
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
    private var pendingOpenTasks = false       // F8 小组件点按：待页面就绪后注入 nxdOpenTasks()
    private var openTasksTries = 0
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
    // F7：上次上报的设备状态 JSON（仅变化时投递，避免 30s 空刷页面）
    @Volatile private var lastDeviceJson: String? = null
    // F4：映射成功但写探测失败、等「所有文件访问权限」授权的目录（授权回来后自动重试）
    @Volatile private var pendingTreePath: String? = null
    /**
     * P2-20261211（授权前缀校验）：最近一次 SAF 映射成功得到的 tree 根（内存 + SharedPreferences
     * `saf_tree_root`）。**每次**把路径交回 WebUI 之前都用 `SafPathMapper.isWithin` 校验仍在根内，
     * 防止映射结果被改成任意公共路径；`saf_allowed_root` 另存最后一次「探测通过、已交付」的目录，
     * 重启后可复核（WebUI 侧无路径写入入口，壳侧是唯一产生路径的地方）。
     */
    @Volatile private var treeRoot: String? = null

    /**
     * F4 SAF 目录选择器：ActivityResult 契约必须在 Activity 进入 STARTED 之前注册，
     * 故放在属性初始化（构造期）而非 onCreate；回调在主线程。
     */
    private val openTreeLauncher: ActivityResultLauncher<Uri?> =
        registerForActivityResult(ActivityResultContracts.OpenDocumentTree()) { uri -> onTreePicked(uri) }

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
        handleShellIntent(intent)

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
                    rememberEngineEndpoint()          // F8：小组件按同一 port/token 只读 RPC
                    webView.loadUrl(engineUiUrl())
                    SpeedWidgetProvider.requestUpdate(this)   // F8：不必等 30 分钟系统周期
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
        // launchMode=singleTask：应用已在运行时系统分享 / 小组件点按走这里（Activity 不重建，引擎不受影响）
        setIntent(intent)
        handleShellIntent(intent)
    }

    override fun onStart() {
        super.onStart()
        started = true
        startActiveWatch()
        if (engineReady) startDeviceWatch()   // F7：电量/存储守护（回到前台立即补报一次）
    }

    override fun onStop() {
        started = false
        watchGen++   // 停掉活动任务巡检线程
        uiHandler.removeCallbacks(deviceWatch)   // F7 轮询随页面退后台停摆（WebUI 未可见时不刷状态）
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
        // F4：从「所有文件访问权限」设置页返回时复查授权，已获得则重试上次选择的目录
        if (pendingTreePath != null && hasAllFilesAccess()) retryPendingDir()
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
        // F8：引擎随本 Activity 退出 → 清掉小组件用的 RPC 端点，并主动刷一次「引擎未启动」
        forgetEngineEndpoint()
        SpeedWidgetProvider.requestUpdate(this)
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

    /**
     * F8：把本次引擎的真实 RPC 端点写进 `xd-shell`，供 [SpeedWidgetProvider] 在
     * 小组件刷新时复用同一 port/token（引擎可能因 16800 被占后移到 16801…，故不能写死端口）。
     * 只写端口与令牌，不写任何任务数据——小组件每次刷新都现取 tellActive。
     */
    private fun rememberEngineEndpoint() {
        val port = enginePort.get()
        if (port <= 0) return
        runCatching {
            getSharedPreferences(PREFS, MODE_PRIVATE).edit()
                .putInt(KEY_ENGINE_PORT, port)
                .putString(KEY_ENGINE_TOKEN, token)
                .apply()
        }.onFailure { Log.w(TAG, "remember engine endpoint failed: $it") }
    }

    /** F8：引擎退出即清端口（令牌留着无害，但端口失效会让小组件白发一次请求）。 */
    private fun forgetEngineEndpoint() {
        runCatching {
            getSharedPreferences(PREFS, MODE_PRIVATE).edit().remove(KEY_ENGINE_PORT).apply()
        }.onFailure { Log.w(TAG, "forget engine endpoint failed: $it") }
    }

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

            /**
             * F4：打开系统目录选择器（ACTION_OPEN_DOCUMENT_TREE / SAF）。
             * 结果异步回传：`window.nxdOnDirPicked(<path>)` 或 `window.nxdOnDirPickFailed(<msg>)`。
             * 不申请 READ/WRITE_EXTERNAL_STORAGE——SAF 授权由 takePersistableUriPermission 持久化。
             */
            @JavascriptInterface
            fun pickDownloadDir() {
                runOnUiThread { if (!destroyed && !isFinishing) launchTreePicker() }
            }

            /**
             * F4 兜底：是否已获得「所有文件访问权限」（MANAGE_EXTERNAL_STORAGE）。
             * API < 30（Android 10 及以下无该权限体系）恒为 true。
             * WebUI 用它区分「没权限」（提示去授权）与「目录本身写不了」（提示换目录）。
             */
            @JavascriptInterface
            fun hasAllFilesAccess(): Boolean = this@MainActivity.hasAllFilesAccess()

            /**
             * F4 兜底：跳系统「所有文件访问权限」页（Android 11+，带 package: 直达本应用）。
             * API < 30 直接返回；已授权则立刻重试上次选择的目录。用户返回后 onResume 会再复查一次。
             */
            @JavascriptInterface
            fun requestAllFilesAccess() {
                runOnUiThread { if (!destroyed && !isFinishing) openAllFilesAccessSettings() }
            }

            /**
             * F5：开机自启开关写 SharedPreferences（键 `boot_autostart`，默认 false），返回落盘后的当前值。
             * BootReceiver 在 BOOT_COMPLETED 时读取该键决定是否拉起下载前台服务。
             */
            @JavascriptInterface
            fun setBootAutostart(enabled: Boolean): Boolean {
                runCatching {
                    getSharedPreferences(BootReceiver.PREFS, MODE_PRIVATE).edit()
                        .putBoolean(BootReceiver.KEY_BOOT_AUTOSTART, enabled).apply()
                }.onFailure { Log.w(TAG, "setBootAutostart failed: $it") }
                return getBootAutostart()
            }

            /** F5：开机自启开关当前值（设置页回显；未设置过 = false）。 */
            @JavascriptInterface
            fun getBootAutostart(): Boolean = runCatching {
                getSharedPreferences(BootReceiver.PREFS, MODE_PRIVATE)
                    .getBoolean(BootReceiver.KEY_BOOT_AUTOSTART, false)
            }.getOrDefault(false)

            /**
             * F8 触觉反馈：关键操作短震。kind = pause / resume / delete / done（未知值按 10ms 处理）。
             * 开关关闭时直接返回；桥线程调用，Vibrator 本身线程安全。
             */
            @JavascriptInterface
            fun vibrate(kind: String) {
                this@MainActivity.vibrateFor(kind)
            }

            /** F8：触觉开关当前值（设置页回显；默认开）。 */
            @JavascriptInterface
            fun getHaptic(): Boolean = hapticEnabled()

            /** F8：写触觉开关，返回落盘后的当前值（与 setBootAutostart 同范式：同步返回）。 */
            @JavascriptInterface
            fun setHaptic(enabled: Boolean): Boolean = setHapticPref(enabled)

            /**
             * W-19（1.4.21 热修）：旧壳导出桥。WebUI/注入方传 optionsJson（白名单构造的
             * `xdownload-legacy-export@1` 顶层对象 + files 数组），壳侧校验（敏感键整批排除，
             * E_SENSITIVE/E_SCHEMA fail-fast，均发生在写盘之前）后写
             * `Download/XDownload-export/<ts>/`（API 26–28 回退私有 filesDir/downloads/export-<ts>/）：
             * tasks.json + manifest.json（`xdownload-legacy-export-manifest@1`，网关 host 仅入 manifest）
             * + 可选 files/<out>（复制，不移动；大小+SHA 双对齐才入 manifest）。
             * 进度/结果回调：window.nxdOnExportProgress(payload) / window.nxdOnExportResult(payload)。
             * 取消：XdShell.cancelLegacyExport()（未完成目录不出现正式 tasks.json）。
             */
            @JavascriptInterface
            fun exportLegacy(optionsJson: String) {
                startLegacyExport(optionsJson)
            }

            /** W-19：取消进行中的导出（写线程在下一次写入前检查取消标志，清理临时件）。 */
            @JavascriptInterface
            fun cancelLegacyExport() {
                legacyExportCancelled.set(true)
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
                startDeviceWatch()   // F7：页面就绪立即上报一次电量/存储事实（之后 30s 一拍）
                deliverPendingOpenTasks()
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

    // ------------------------------------------------------------------
    // W-19（1.4.21 热修）：旧壳导出实现（单线程串行；敏感键排除在写盘之前；临时件先写后转正）。
    // ------------------------------------------------------------------

    private fun exportProgress(payload: String) {
        Log.i(TAG, "legacy export progress: ${payload.take(120)}")
        deliverExportJs("window.nxdOnExportProgress", "window.nxdOnExportProgress && window.nxdOnExportProgress($payload);")
    }

    private fun exportResult(payload: String) {
        Log.i(TAG, "legacy export result: ${payload.take(160)}")
        deliverExportJs("window.nxdOnExportResult", "window.nxdOnExportResult && window.nxdOnExportResult($payload);")
    }

    /**
     * W-19 r4（CH-A r3 复验实证：空任务导出 UI 复位但无产物、失败原因不可见）：回调投递兜底。
     * 先探测 JS 端回调是否已定义再注入——`window.nxdOnExportXxx && …` 短路会静默丢失回调
     * （壳认为已通知、JS 无感知）；未定义时主线程 1s 间隔重试至多 5 次，全失败 Log.e 留痕。
     * 配合 JS 端 10s 看门狗（app.js r4），回调链任一环丢失均可观测。
     */
    private val exportUiHandler = Handler(Looper.getMainLooper())

    private fun deliverExportJs(probe: String, js: String, attempt: Int = 0) {
        runJs("!!($probe)") { defined ->
            if (defined == "true") {
                runJs(js)
            } else if (attempt < 5 && !destroyed) {
                Log.w(TAG, "export JS callback $probe not defined yet (attempt $attempt), retry in 1s")
                exportUiHandler.postDelayed({ deliverExportJs(probe, js, attempt + 1) }, 1000)
            } else {
                Log.e(TAG, "export JS callback $probe absent after ${attempt + 1} attempts; callback dropped")
            }
        }
    }

    /**
     * optionsJson 契约：`{schema:"xdownload-legacy-export@1",exportedAt,appVersion,platform,mode,
     * settings?,tasks:[...]}` + 顶层可选 `gatewayHost`（仅 host，壳侧只透传不加工）；
     * `files`：`[{out, source}]`——out 为导出内相对名（files/<out>），source 为应用私有目录
     * 绝对路径（filesDir/xdownload/downloads/…）。shell 复制后实算 size+sha256 写入 manifest.files。
     */
    private fun startLegacyExport(optionsJson: String) {
        // files 数组（可选）：[{out, source}]——桥线程解析后暂存，写线程消费
        val files = try {
            val root = LegacyExport.parseJson(optionsJson) as? Map<*, *>
            ((root?.get("files") as? List<*>) ?: emptyList<Any?>()).mapNotNull { e ->
                val m = e as? Map<*, *> ?: return@mapNotNull null
                mapOf<String, Any?>("out" to m["out"], "source" to m["source"])
            }
        } catch (_: Exception) {
            emptyList<Map<String, Any?>>()
        }
        legacyExportFiles.set(files)
        legacyExportCancelled.set(false)
        thread(name = "legacy-export") {
            val ts = SimpleDateFormat("yyyyMMdd-HHmmss", Locale.US).format(Date())
            try {
                when (val built = LegacyExport.buildExport(optionsJson, emptyList())) {
                    is LegacyExport.BuildResult.Fail -> {
                        Log.w(TAG, "legacy export rejected: ${built.code} ${built.detail}")
                        exportResult("""{"ok":false,"code":"${built.code}","detail":${jsStr(built.detail)}}""")
                        return@thread
                    }
                    is LegacyExport.BuildResult.Ok -> {
                        // files/ 复制（大小+SHA 双对齐；不符则该条不写入 manifest.files 并记 warnings）
                        val manifestFiles = ArrayList<Map<String, Any?>>()
                        val fileWarns = ArrayList<String>()
                        var copied = 0
                        for ((idx, f) in files.withIndex()) {
                            if (legacyExportCancelled.get()) break
                            val out = LegacyExport.sanitizeRelSegment(f["out"]?.toString() ?: "") ?: continue
                            val src = f["source"]?.toString() ?: continue
                            val sf = File(src)
                            if (!sf.isFile) { fileWarns.add("files[$idx] source-missing"); continue }
                            // 目标可用空间预检（≥ 文件大小 + 32 MiB）
                            try {
                                val stat = StatFs(Environment.getExternalStorageDirectory().absolutePath)
                                if (stat.availableBytes < sf.length() + 32L * 1024 * 1024) {
                                    fileWarns.add("files[$idx] space-low"); continue
                                }
                            } catch (_: Exception) { /* 预检失败不阻塞，写入失败会逐条报 */ }
                            exportProgress("""{"phase":"copy","index":$idx,"done":$copied,"total":${files.size}}""")
                            val w = DownloadStore.openExportWrite(this, ts, "files/$out")
                                ?: run { fileWarns.add("files[$idx] write-failed"); continue }
                            val ok = try {
                                val data = sf.readBytes()
                                w.second.use { it.write(data) }
                                val sha = LegacyExport.sha256HexOf(data)
                                manifestFiles.add(mapOf(
                                    "path" to "files/$out",
                                    "size" to data.size.toLong(),
                                    "sha256" to sha,
                                    "taskIndex" to -1L,
                                ))
                                copied++
                                true
                            } catch (e: Exception) {
                                Log.w(TAG, "export copy failed[$idx]: $e")
                                fileWarns.add("files[$idx] copy-failed")
                                false
                            }
                            if (!ok) runCatching { w.second.close() }
                        }
                        if (legacyExportCancelled.get()) {
                            exportResult("""{"ok":false,"code":"cancelled","detail":""}""")
                            return@thread
                        }
                        // manifest.json 回填 files 与文件级 warnings
                        val manifestText = when (val m = LegacyExport.buildManifest(
                            optionsJson, manifestFiles, fileWarns,
                        )) {
                            is LegacyExport.BuildResult.Fail -> {
                                exportResult("""{"ok":false,"code":"${m.code}","detail":${jsStr(m.detail)}}""")
                                return@thread
                            }
                            is LegacyExport.BuildResult.Ok -> m.manifestJson
                        }
                        val write1 = DownloadStore.openExportWrite(this, ts, "tasks.json", "application/json")
                            ?: throw IllegalStateException("open tasks.json failed")
                        write1.second.use { it.write(built.tasksJson.toByteArray(Charsets.UTF_8)) }
                        val write2 = DownloadStore.openExportWrite(this, ts, "manifest.json", "application/json")
                            ?: throw IllegalStateException("open manifest.json failed")
                        write2.second.use { it.write(manifestText.toByteArray(Charsets.UTF_8)) }
                        val shown = write1.third.substringBeforeLast('/')
                        exportResult("""{"ok":true,"dir":${jsStr(shown)},"taskCount":${countTasks(built.tasksJson)},"fileCount":$copied,"warnings":${LegacyExport.toJson(built.warnings + fileWarns)}}""")
                        Log.i(TAG, "legacy export done: $shown tasks+manifest files=$copied")
                    }
                }
            } catch (e: Exception) {
                Log.e(TAG, "legacy export failed: $e")
                exportResult("""{"ok":false,"code":"E_INTERNAL","detail":${jsStr(e.message ?: "export failed")}}""")
            }
        }
    }

    private fun jsStr(s: String): String = LegacyExport.toJson(s)

    /** 已写盘 tasks.json 的任务计数（粗解析；仅供结果回执显示）。 */
    private fun countTasks(tasksJson: String): Int = try {
        (LegacyExport.parseJson(tasksJson) as? Map<*, *>)?.get("tasks")?.let { it as? List<*> }?.size ?: 0
    } catch (_: Exception) { 0 }

    /** 取消标志（桥线程置位，写线程轮询）。 */
    private val legacyExportCancelled = java.util.concurrent.atomic.AtomicBoolean(false)

    /** 导出文件清单（由 optionsJson 附带的 files 数组，桥线程解析后暂存，写线程消费）。 */
    private val legacyExportFiles = AtomicReference<List<Map<String, Any?>>>(emptyList())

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

    /**
     * 壳层 Intent 入口（onCreate 冷启动 / onNewIntent 复用实例共用）：
     *  ① F8 桌面小组件点按 → 直达任务页（extra [SpeedWidgetProvider.EXTRA_OPEN_TASKS]）；
     *  ② F2 系统分享 / 打开 → 新建任务预填（原 [handleShareIntent] 链路，行为不变）。
     *
     * extra **读后即清**：singleTask 下 `setIntent()` 保存的 Intent 会在重建（如旋转）时再次走
     * onCreate，不清掉就会重复跳页。分享类 Intent（ACTION_SEND/ACTION_VIEW）优先——它本身要打开
     * 新建 sheet，此时再切任务页没有意义，故直接跳过 ①。
     */
    private fun handleShellIntent(i: Intent?) {
        if (i == null) return
        val shareLike = i.action == Intent.ACTION_SEND || i.action == Intent.ACTION_VIEW
        if (i.getBooleanExtra(SpeedWidgetProvider.EXTRA_OPEN_TASKS, false)) {
            i.removeExtra(SpeedWidgetProvider.EXTRA_OPEN_TASKS)
            if (!shareLike) {
                pendingOpenTasks = true
                openTasksTries = 0
                deliverPendingOpenTasks()
            }
        }
        handleShareIntent(i)
    }

    /**
     * F8「点击直达任务页」：页面就绪后注入 `window.nxdOpenTasks()`（WebUI 侧收起所有弹层并切到
     * 底部导航「任务」+「进行中」分段）。与 [deliverPendingShare] 同范式：桥函数就绪前
     * 10 × 200ms 短轮询，超时即放弃。
     *
     * 该动作只做「定位」，不新建/不改任何任务，故失败不需要给用户提示（下次点按重来即可）。
     */
    private fun deliverPendingOpenTasks() {
        if (!pendingOpenTasks) return
        if (!uiReady || destroyed || isFinishing) return
        if (openTasksTries >= OPEN_TASKS_MAX_TRIES) {
            pendingOpenTasks = false
            return
        }
        openTasksTries++
        runJs(
            "(function(){try{return typeof window.nxdOpenTasks==='function'" +
                "&&!document.body.classList.contains('xd-boot')}catch(e){return false}})()",
        ) { raw ->
            if (!pendingOpenTasks || !uiReady || destroyed) return@runJs
            if (raw == "true") {
                pendingOpenTasks = false
                runJs("window.nxdOpenTasks&&window.nxdOpenTasks();")
            } else if (openTasksTries >= OPEN_TASKS_MAX_TRIES) {
                pendingOpenTasks = false
            } else {
                uiHandler.postDelayed({ deliverPendingOpenTasks() }, SHARE_RETRY_MS)
            }
        }
    }

    private fun handleShareIntent(i: Intent?) {
        if (i == null) return
        val link = extractShareLink(i)          // null = 非 SEND；"" = SEND 但文本里没有链接
        if (!link.isNullOrEmpty()) {
            deliverShareLink(link)
            return
        }
        // F2 扩展：.torrent 文件（ACTION_SEND/VIEW application/x-bittorrent）→ 落盘 cache 后交 WebUI
        val local = copySharedTorrent(i)
        if (local != null) {
            // P1-2：引擎 BT 分支只认 magnet:（裸 .torrent 路径会被当 http URL 探测失败）。
            // 这里按 bencode 的 info 字典算 info-hash → 生成 magnet 投递；解析失败给明确提示。
            val magnet = torrentToMagnet(local)
            if (magnet != null) {
                deliverShareLink(magnet)
            } else {
                Toast.makeText(this, R.string.share_torrent_bad, Toast.LENGTH_SHORT).show()
            }
            return
        }
        if (link != null) Toast.makeText(this, R.string.share_no_link, Toast.LENGTH_SHORT).show()
    }

    private fun deliverShareLink(target: String) {
        pendingShare = target
        shareTries = 0
        deliverPendingShare()
    }

    /**
     * 分享/打开的 .torrent：把 content:// 流复制到 cacheDir/torrents（引擎与 WebUI 都能读的裸路径），
     * 以绝对路径投递给 `nxdOpenNewTask`——WebUI 侧按「本地 .torrent 文件」预填新建任务。
     * 非 torrent、流不可读或超过 20MB 返回 null（保持原「无链接」提示，不产生半截文件）。
     */
    @Suppress("DEPRECATION")   // EXTRA_STREAM 的 getParcelableExtra(String) 在 API 33+ 才被新签名取代
    private fun copySharedTorrent(i: Intent): File? {
        val uri = when (i.action) {
            Intent.ACTION_VIEW -> i.data
            Intent.ACTION_SEND -> i.getParcelableExtra(Intent.EXTRA_STREAM) as? Uri
            else -> null
        } ?: return null
        val type = i.type.orEmpty().lowercase(Locale.US)
        val name = uri.lastPathSegment.orEmpty()
        if (type != MIME_TORRENT && !name.endsWith(".torrent", ignoreCase = true)) return null
        return try {
            val dir = File(cacheDir, "torrents").apply { mkdirs() }
            val out = File(dir, "shared-${System.currentTimeMillis()}.torrent")
            val copied = contentResolver.openInputStream(uri)?.use { input ->
                out.outputStream().use { output -> input.copyTo(output) }
            } ?: return null
            if (copied <= 0 || copied > TORRENT_MAX_BYTES) {
                out.delete()
                null
            } else {
                Log.i(TAG, "shared torrent saved: $out ($copied bytes) from $uri")
                out
            }
        } catch (e: Exception) {
            Log.w(TAG, "copy shared torrent $uri failed: $e")
            null
        }
    }

    /**
     * .torrent → magnet：按 bencode 取顶层 "info" 字典字节区间做 SHA-1（BEP 3 info-hash），
     * 生成 `magnet:?xt=urn:btih:<hex40>`；最小 bencode 解析（dict/list/int/string），失败返回 null。
     */
    private fun torrentToMagnet(f: File): String? {
        return try {
            val b = f.readBytes()
            if (b.size < 2 || b[0] != '{'.code.toByte()) return null
            var i = 1
            var infoStart = -1
            var infoEnd = -1
            while (i < b.size && b[i] != 'e'.code.toByte()) {
                val ks = bencodeString(b, i) ?: return null
                i = ks.second
                val vStart = i
                i = bencodeSkip(b, i) ?: return null
                if (String(ks.first, Charsets.UTF_8) == "info") { infoStart = vStart; infoEnd = i }
            }
            if (infoStart < 0 || infoEnd <= infoStart) return null
            val md = java.security.MessageDigest.getInstance("SHA-1")
            md.update(b, infoStart, infoEnd - infoStart)
            val hex = md.digest().joinToString("") { "%02x".format(it) }
            "magnet:?xt=urn:btih:$hex"
        } catch (e: Exception) {
            Log.w(TAG, "torrentToMagnet failed: $e")
            null
        }
    }

    /** 从 from 起找目标字节（ByteArray.indexOf 无起始偏移重载）。 */
    private fun findByte(b: ByteArray, from: Int, v: Byte): Int {
        var i = from
        while (i < b.size) { if (b[i] == v) return i; i++ }
        return -1
    }

    /** bencode 字符串：返回 (字节, 结束位置)；非字符串返回 null。 */
    private fun bencodeString(b: ByteArray, at: Int): Pair<ByteArray, Int>? {
        var i = at
        var n = 0
        while (i < b.size && b[i] in '0'.code.toByte()..'9'.code.toByte()) {
            n = n * 10 + (b[i] - '0'.code.toByte())
            if (n > 64 * 1024 * 1024) return null
            i++
        }
        if (i == at || i >= b.size || b[i] != ':'.code.toByte()) return null
        i++
        if (n < 0 || i + n > b.size) return null
        return Pair(b.copyOfRange(i, i + n), i + n)
    }

    /** 跳过任意 bencode 值，返回结束位置。 */
    private fun bencodeSkip(b: ByteArray, at: Int): Int? {
        if (at >= b.size) return null
        return when (b[at].toInt().toChar()) {
            'i' -> { val e = findByte(b, at + 1, 'e'.code.toByte()); if (e < 0) null else e + 1 }
            'l', 'd' -> {
                var i = at + 1
                while (i < b.size && b[i] != 'e'.code.toByte()) {
                    i = if (b[i] in '0'.code.toByte()..'9'.code.toByte()) (bencodeString(b, i)?.second ?: return null) else (bencodeSkip(b, i) ?: return null)
                }
                if (i >= b.size) null else i + 1
            }
            else -> bencodeString(b, at)?.second
        }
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
                if (n > 0 && !DownloadForegroundService.isRunningFor(enginePort.get())) {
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
        if (destroyed || isFinishing || !engineReady) return
        // 已有实例且已绑定真实引擎端口 → 不必重拉；开机自启留下的 boot 实例（port=0）在此用真实
        // port/token 重新下发，onStartCommand 里原地升级为可轮询的服务（不重复启动新实例）。
        if (DownloadForegroundService.isRunningFor(enginePort.get())) return
        val now = System.currentTimeMillis()
        if (now - lastFgsStartAt < FGS_START_COOLDOWN_MS) return
        lastFgsStartAt = now
        if (askPermission) askNotificationPermissionOnce()
        try {
            startForegroundService(DownloadForegroundService.serviceIntent(this, enginePort.get(), token))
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

    // ------------------------------------------------------------------ MOBUI：SAF 目录选择（F4）

    /**
     * 打开系统目录选择器（ACTION_OPEN_DOCUMENT_TREE）。
     * 传 null：不固定初始目录，交给系统记住上次位置；Activity 销毁后不再拉起。
     */
    private fun launchTreePicker() {
        pendingTreePath = null          // 新一轮选择：作废上一轮的待重试目录
        try {
            openTreeLauncher.launch(null)
        } catch (e: Exception) {
            // 少数 ROM/无 DocumentsUI 环境会抛 ActivityNotFoundException
            Log.w(TAG, "OpenDocumentTree launch failed: $e")
            deliverDirPickFailed(getString(R.string.saf_map_failed_fmt, e.message ?: e.javaClass.simpleName))
        }
    }

    /**
     * SAF 结果回调（主线程）：持久化授权 → tree Uri 映射成文件系统路径 → 写探测 → 回传 WebUI。
     * 用户取消（uri == null）按失败回传，让 WebUI 能清掉「等待选择」态。
     */
    private fun onTreePicked(uri: Uri?) {
        if (destroyed || isFinishing) return
        if (uri == null) {
            pendingTreePath = null
            deliverDirPickFailed(getString(R.string.saf_cancelled))
            return
        }
        // 持久化读/写授权：重启后引擎（直接按路径写盘）仍保有该目录的授权语义
        try {
            contentResolver.takePersistableUriPermission(
                uri,
                Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION,
            )
        } catch (e: Exception) {
            // 只读授权/不支持持久化的 provider：不阻断（路径照样可用则继续，否则由映射阶段报错）
            Log.w(TAG, "takePersistableUriPermission($uri) failed: $e")
        }
        val path = try {
            treeToPath(uri)
        } catch (e: Exception) {
            pendingTreePath = null
            treeRoot = null
            forgetSafPath(KEY_SAF_TREE_ROOT)   // 映射失败：清掉旧登记的根，避免与新选择混淆
            Log.w(TAG, "map tree $uri failed: $e")
            deliverDirPickFailed(e.message ?: getString(R.string.saf_map_failed_fmt, uri.toString()))
            return
        }
        // P2：先登记本次 tree 根（映射结果本身），finishTreePath/授权重试返回前都以此为前缀基准
        treeRoot = path
        rememberSafPath(KEY_SAF_TREE_ROOT, path)
        // 写探测：SAF 给的是 Uri 级授权，引擎按裸路径写公共目录可能被 scoped storage 拦（EACCES），
        // 故「能映射」≠「能写」。失败回传固定代码串 need_all_files，由 WebUI 引导授权后自动重试。
        finishTreePath(path)
    }

    /**
     * 写探测 + 结果投递（后台线程探测，主线程回传）。
     * 成功 → `window.nxdOnDirPicked(path)`；失败 → `window.nxdOnDirPickFailed("need_all_files")`
     * （固定 ASCII 代码串；WebUI 可再用 hasAllFilesAccess() 区分「没授权」与「目录本身写不了」）。
     */
    private fun finishTreePath(path: String) {
        // P2（授权前缀校验）：交付前复核映射结果仍在本次 tree 根内。
        // treeToPath 已做 normalize，这里复用同一纯函数做前缀判定（根缺失时以本次结果自身为根）。
        val root = treeRoot ?: loadSafPath(KEY_SAF_TREE_ROOT) ?: path
        if (!SafPathMapper.isWithin(root, path)) {
            pendingTreePath = null
            Log.w(TAG, "SAF path rejected (outside tree root=$root): $path")
            deliverDirPickFailed(getString(R.string.saf_path_rejected))
            return
        }
        thread(name = "xd-saf-probe", isDaemon = true) {
            val ok = probeWritable(path)
            runOnUiThread {
                if (destroyed || isFinishing) return@runOnUiThread
                if (ok) {
                    pendingTreePath = null
                    // P2：探测通过即登记「授权根」——此后交付给 WebUI 的路径都必须落在它之内
                    rememberSafPath(KEY_SAF_ALLOWED_ROOT, path)
                    Log.i(TAG, "SAF dir writable: $path")
                    runJs("window.nxdOnDirPicked(${JSONObject.quote(path)});")
                } else {
                    pendingTreePath = path      // 记住待重试目录：授权返回后 onResume 自动再探一次
                    Log.w(TAG, "SAF dir not writable by raw path: $path (allFilesAccess=${hasAllFilesAccess()})")
                    deliverDirPickFailed(CODE_NEED_ALL_FILES)
                }
            }
        }
    }

    /**
     * 写探测：在选定目录里真实 create → delete 一个探针文件。
     * 探针名固定（`.xd-write-probe`），进程被杀留下的残留会先被清掉。
     */
    private fun probeWritable(path: String): Boolean {
        val dir = File(path)
        if (!dir.isDirectory) {
            Log.w(TAG, "probe: not a directory: $path")
            return false
        }
        val probe = File(dir, PROBE_NAME)
        return try {
            if (probe.exists()) probe.delete()
            if (!probe.createNewFile()) return false
            probe.delete()
        } catch (e: Exception) {
            Log.w(TAG, "probe write failed under $path: $e")
            false
        }
    }

    /** 「所有文件访问权限」（MANAGE_EXTERNAL_STORAGE）：API < 30 无该权限体系，按已获得处理。 */
    private fun hasAllFilesAccess(): Boolean =
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) Environment.isExternalStorageManager() else true

    /** 跳「所有文件访问权限」设置页：优先按应用直达，ROM 缺入口时退回总列表。 */
    private fun openAllFilesAccessSettings() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R) return
        if (hasAllFilesAccess()) {          // 已授权：不必跳页，直接重试待定目录
            retryPendingDir()
            return
        }
        try {
            startActivity(
                Intent(
                    Settings.ACTION_MANAGE_APP_ALL_FILES_ACCESS_PERMISSION,
                    Uri.parse("package:$packageName"),
                ),
            )
        } catch (e: Exception) {
            Log.w(TAG, "ACTION_MANAGE_APP_ALL_FILES_ACCESS_PERMISSION failed: $e")
            try {
                startActivity(Intent(Settings.ACTION_MANAGE_ALL_FILES_ACCESS_PERMISSION))
            } catch (e2: Exception) {
                Log.w(TAG, "ACTION_MANAGE_ALL_FILES_ACCESS_PERMISSION failed: $e2")
            }
        }
    }

    /**
     * 授权返回后的重试：onResume 复查到已获得所有文件访问权限 → 对 pendingTreePath 重新写探测，
     * 成功补投 nxdOnDirPicked（用户不必重选目录）；仍失败则清 pending 并回传本地化「不可写」文案。
     */
    private fun retryPendingDir() {
        val path = pendingTreePath ?: return
        if (!uiReady || destroyed || isFinishing) return   // 页面没就绪时保留 pending，下次 onResume 再来
        // P2（授权前缀校验）：重试路径同样必须仍在已登记的 tree 根内（pendingTreePath 是内存态，防御被改）。
        // 根记录缺失（理论上不存在：pendingTreePath 只在登记根之后才会被置上）退回以自身为根，避免误拒重试。
        if (!SafPathMapper.isWithin(treeRoot ?: loadSafPath(KEY_SAF_TREE_ROOT) ?: path, path)) {
            pendingTreePath = null
            Log.w(TAG, "retry path rejected (outside tree root): $path")
            deliverDirPickFailed(getString(R.string.saf_path_rejected))
            return
        }
        pendingTreePath = null
        thread(name = "xd-saf-reprobe", isDaemon = true) {
            val ok = probeWritable(path)
            runOnUiThread {
                if (destroyed || isFinishing) return@runOnUiThread
                if (ok) {
                    rememberSafPath(KEY_SAF_ALLOWED_ROOT, path)
                    Log.i(TAG, "SAF dir writable after all-files access: $path")
                    runJs("window.nxdOnDirPicked(${JSONObject.quote(path)});")
                } else {
                    Log.w(TAG, "SAF dir still not writable (all-files access granted): $path")
                    deliverDirPickFailed(getString(R.string.saf_not_writable))
                }
            }
        }
    }

    private fun deliverDirPickFailed(msg: String) {
        runJs("window.nxdOnDirPickFailed(${JSONObject.quote(msg)});")
    }

    /**
     * SAF tree Uri → 引擎可用的文件系统绝对路径（引擎按裸路径读写，不认 content://）。
     *
     * DocumentsContract.getTreeDocumentId 的形态是 `<卷ID>:<卷内相对路径>`：
     *  · `primary:Download/x` → Environment.getExternalStorageDirectory() + /Download/x
     *    （不硬编码 /storage/emulated/0：多用户/工作资料设备的路径不同）；
     *  · `1A2B-3C4D:foo`      → /storage/1A2B-3C4D/foo（可移除卷 / SD 卡，UUID 由挂载表反查）；
     *  · `home:`              → 公共 Documents 目录。
     * 卷无法解析时抛异常（宁可不返回路径，也不猜一个可能写错分区的目录）。
     *
     * P2-20261211：相对段判 `..`、`Path.normalize`、卷根前缀校验全部收敛到纯函数
     * [SafPathMapper.join]（`app/src/test/.../SafPathMapperTest.kt` 覆盖）——`primary:Download/../..`
     * 这类穿越写法在归一前就被拒绝，绝不拼出卷根之外的路径。
     */
    private fun treeToPath(uri: Uri): String {
        val docId = DocumentsContract.getTreeDocumentId(uri)
            ?: throw IllegalStateException(getString(R.string.saf_map_failed_fmt, uri.toString()))
        val vol = docId.substringBefore(':', "").trim()
        val rel = docId.substringAfter(':', "")
        if (vol.isEmpty()) throw IllegalStateException(getString(R.string.saf_map_failed_fmt, docId))
        val root = when {
            vol.equals("primary", ignoreCase = true) ->
                Environment.getExternalStorageDirectory().absolutePath
            vol.equals("home", ignoreCase = true) ->
                Environment.getExternalStoragePublicDirectory(Environment.DIRECTORY_DOCUMENTS).absolutePath
            else -> volumeRoot(vol)
                ?: throw IllegalStateException(getString(R.string.saf_map_failed_fmt, docId))
        }
        return when (val mapped = SafPathMapper.join(root, rel)) {
            is SafPathMapper.Result.Ok -> mapped.path
            is SafPathMapper.Result.Fail -> {
                Log.w(TAG, "map tree $docId rejected: ${mapped.reason} (rel=${mapped.detail})")
                // 穿越单独提示（用户要换目录而不是去授权存储权限）
                throw IllegalStateException(
                    if (mapped.reason == SafPathMapper.FailReason.TRAVERSAL) {
                        getString(R.string.saf_path_rejected)
                    } else {
                        getString(R.string.saf_map_failed_fmt, docId)
                    },
                )
            }
        }
    }

    /** P2：SAF 路径登记的读写（`saf_tree_root` / `saf_allowed_root`，与 boot_autostart 同一 prefs 文件）。 */
    private fun rememberSafPath(key: String, path: String) {
        runCatching {
            getSharedPreferences(PREFS, MODE_PRIVATE).edit().putString(key, path).apply()
        }.onFailure { Log.w(TAG, "remember $key failed: $it") }
    }

    private fun loadSafPath(key: String): String? = runCatching {
        getSharedPreferences(PREFS, MODE_PRIVATE).getString(key, null)?.takeIf { it.isNotBlank() }
    }.getOrNull()

    private fun forgetSafPath(key: String) {
        runCatching {
            getSharedPreferences(PREFS, MODE_PRIVATE).edit().remove(key).apply()
        }.onFailure { Log.w(TAG, "forget $key failed: $it") }
    }

    /**
     * 可移除卷 UUID → 挂载根。遍历 getExternalFilesDirs（形如
     * /storage/1A2B-3C4D/Android/data/<pkg>/files）取 "/Android/" 前的挂载前缀，
     * 按去掉连字符的 UUID 比较；反查不到再试 /storage/<uuid>，仍无则返回 null。
     */
    private fun volumeRoot(uuid: String): String? {
        val want = uuid.replace("-", "").lowercase(Locale.US)
        var candidate: String? = null
        for (dir in getExternalFilesDirs(null)) {
            val p = dir?.absolutePath ?: continue
            val cut = p.indexOf("/Android/")
            if (cut <= 0) continue
            val root = p.substring(0, cut)
            val name = root.substringAfterLast('/').replace("-", "").lowercase(Locale.US)
            if (name == want) return root
            if (candidate == null) candidate = root
        }
        val direct = File("/storage/$uuid")
        if (direct.isDirectory) return direct.absolutePath
        Log.w(TAG, "volume $uuid unresolved (candidates=$candidate)")
        return null
    }

    // ------------------------------------------------------------------ MOBUI：电量/存储守护（F7）

    /**
     * 30s 一拍的设备状态巡检：电池百分比 / 是否充电 / data 分区可用字节。
     * 只在事实变化时投递（App 前台 + 页面就绪区间），阈值判定与提示文案全部在 WebUI。
     */
    private val deviceWatch = object : Runnable {
        override fun run() {
            pushDeviceState(force = false)
            if (started && uiReady && !destroyed) uiHandler.postDelayed(this, DEVICE_POLL_MS)
        }
    }

    private fun startDeviceWatch() {
        uiHandler.removeCallbacks(deviceWatch)
        pushDeviceState(force = true)   // 页面刚就绪/回到前台：强制投一次，WebUI 不必等首个 30s
        if (started && uiReady && !destroyed) uiHandler.postDelayed(deviceWatch, DEVICE_POLL_MS)
    }

    private fun pushDeviceState(force: Boolean) {
        if (!uiReady || destroyed) return
        val json = deviceStateJson() ?: return
        if (!force && json == lastDeviceJson) return
        lastDeviceJson = json
        runJs("window.nxdOnDeviceState($json);")
    }

    private fun deviceStateJson(): String? = try {
        JSONObject()
            .put("battery", batteryPercent())
            .put("charging", isCharging())
            .put("freeBytes", StatFs(Environment.getDataDirectory().absolutePath).availableBytes)
            .toString()
    } catch (e: Exception) {
        Log.w(TAG, "read device state failed: $e")
        null
    }

    /** ACTION_BATTERY_CHANGED 是 sticky 广播：registerReceiver(null, …) 只读取当前值，不注册常驻接收者。 */
    private fun batterySticky(): Intent? = try {
        registerReceiver(null, IntentFilter(Intent.ACTION_BATTERY_CHANGED))
    } catch (e: Exception) {
        Log.w(TAG, "read battery sticky failed: $e")
        null
    }

    /** 电量百分比（0–100）；读不到返回 -1（WebUI 按「未知」处理，不误报低电量）。 */
    private fun batteryPercent(): Int {
        val i = batterySticky()
        val level = i?.getIntExtra(BatteryManager.EXTRA_LEVEL, -1) ?: -1
        val scale = i?.getIntExtra(BatteryManager.EXTRA_SCALE, -1) ?: -1
        if (level >= 0 && scale > 0) return (level * 100 / scale).coerceIn(0, 100)
        // 部分 ROM 不发 sticky 广播：退回 BatteryManager 属性
        val p = getSystemService(BatteryManager::class.java)
            ?.getIntProperty(BatteryManager.BATTERY_PROPERTY_CAPACITY) ?: -1
        return if (p in 0..100) p else -1
    }

    private fun isCharging(): Boolean {
        val i = batterySticky() ?: return false
        val status = i.getIntExtra(BatteryManager.EXTRA_STATUS, -1)
        val plugged = i.getIntExtra(BatteryManager.EXTRA_PLUGGED, 0)
        return status == BatteryManager.BATTERY_STATUS_CHARGING ||
            status == BatteryManager.BATTERY_STATUS_FULL ||
            plugged != 0
    }

    // ------------------------------------------------------------------ MOBUI：触觉反馈（F8）

    /** F8：触觉开关（`xd-shell/haptic`，默认 on —— 与设置页开关默认态一致）。 */
    private fun hapticEnabled(): Boolean = runCatching {
        getSharedPreferences(PREFS, MODE_PRIVATE).getBoolean(KEY_HAPTIC, true)
    }.getOrDefault(true)

    /** F8：写开关并回读（写失败时回读仍返回真实落盘值，WebUI 不会留下假开关态）。 */
    private fun setHapticPref(enabled: Boolean): Boolean {
        runCatching {
            getSharedPreferences(PREFS, MODE_PRIVATE).edit().putBoolean(KEY_HAPTIC, enabled).apply()
        }.onFailure { Log.w(TAG, "setHaptic($enabled) failed: $it") }
        return hapticEnabled()
    }

    /**
     * F8：关键操作轻震（10–25ms，方案 §6.0「触觉」行）。
     * kind → 时长：pause/resume 12ms（轻确认）、delete 20ms（略重）、done 25ms（最长，完成感）。
     * 振子：API 31+ 走 `VibratorManager.defaultVibrator`（多振子设备取系统默认），
     * 更低版本用 `Vibrator` 服务（API 26 起 `VibrationEffect` 恒可用，无需旧的 vibrate(long) 分支）。
     * 无振子（模拟器/部分平板）或勿扰/省电模式拒绝时静默返回——触觉只是锦上添花，不影响操作。
     */
    private fun vibrateFor(kind: String) {
        if (!hapticEnabled()) return
        val ms = when (kind) {
            "pause", "resume" -> HAPTIC_MS_CONFIRM
            "delete" -> HAPTIC_MS_DELETE
            "done" -> HAPTIC_MS_DONE
            else -> HAPTIC_MS_FALLBACK
        }
        try {
            val vib: Vibrator? = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                getSystemService(VibratorManager::class.java)?.defaultVibrator
            } else {
                getSystemService(Vibrator::class.java)
            }
            if (vib == null || !vib.hasVibrator()) return
            vib.vibrate(VibrationEffect.createOneShot(ms, VibrationEffect.DEFAULT_AMPLITUDE))
        } catch (e: Exception) {
            Log.w(TAG, "vibrate($kind) failed: $e")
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
        // F8 触觉时长（nit：抽常量，避免散落魔数；方案 §6.0「10–25ms 短震」）
        private const val HAPTIC_MS_CONFIRM = 12L             // pause / resume：轻确认
        private const val HAPTIC_MS_DELETE = 20L              // delete：略重
        private const val HAPTIC_MS_DONE = 25L                // done：最长，完成感
        private const val HAPTIC_MS_FALLBACK = 10L            // 未知 kind（含旧版 WebUI 传值）
        private const val SHARE_MAX_TRIES = 10                // 分享投递：桥函数就绪前短轮询次数
        private const val OPEN_TASKS_MAX_TRIES = 10           // 小组件点按直达任务页：桥函数就绪前短轮询次数
        private const val SHARE_RETRY_MS = 200L
        private const val WATCH_POLL_MS = 1_000L              // 活动任务巡检间隔
        private const val FGS_START_COOLDOWN_MS = 3_000L      // 前台服务拉起冷却（startForegroundService 异步生效）
        private const val DEVICE_POLL_MS = 30_000L            // F7 电量/存储守护上报间隔（事实变化才投递）
        private const val MIME_TORRENT = "application/x-bittorrent"
        private const val TORRENT_MAX_BYTES = 20L * 1024 * 1024   // 分享进来的 .torrent 体积上限
        private const val PROBE_NAME = ".xd-write-probe"      // F4 写探测文件名（create → delete）
        /** F4 固定 ASCII 代码串：目录映射成功但裸路径不可写 → 提示授予「所有文件访问权限」 */
        private const val CODE_NEED_ALL_FILES = "need_all_files"
        /**
         * 壳层唯一的 SharedPreferences 文件（nit 去重：SpeedWidgetProvider / BootReceiver 均引用本常量，
         * 不再各自声明 `"xd-shell"` 字面量）。
         */
        internal const val PREFS = "xd-shell"                  // boot_autostart / engine_port / haptic / saf_tree_root 都落这里
        private const val KEY_NOTIF_ASKED = "notif_asked"
        /** F8：小组件复用的引擎 RPC 端点（引擎就绪写入，退出清端口；token 每次启动随机） */
        const val KEY_ENGINE_PORT = "engine_port"
        const val KEY_ENGINE_TOKEN = "engine_token"
        /** F8：触觉反馈开关（默认 true，`XdShell.getHaptic/setHaptic` 读写） */
        private const val KEY_HAPTIC = "haptic"
        /** P2：最近一次 SAF 映射成功的 tree 根（交回 WebUI 前的前缀基准） */
        private const val KEY_SAF_TREE_ROOT = "saf_tree_root"
        /** P2：最后一次「写探测通过、已交付 WebUI」的授权根目录 */
        private const val KEY_SAF_ALLOWED_ROOT = "saf_allowed_root"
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
