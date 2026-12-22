package cn.xdownload.mobile

import android.Manifest
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.util.Log
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.padding
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Download
import androidx.compose.material.icons.outlined.Person
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Icon
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.NavigationBarItemDefaults
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.core.content.ContextCompat
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.lifecycleScope
import androidx.lifecycle.viewmodel.compose.viewModel
import androidx.navigation.NavGraph.Companion.findStartDestination
import androidx.navigation.NavHostController
import androidx.navigation.NavType
import androidx.navigation.compose.NavHost
import androidx.navigation.compose.composable
import androidx.navigation.compose.currentBackStackEntryAsState
import androidx.navigation.compose.rememberNavController
import androidx.navigation.navArgument
import cn.xdownload.mobile.contract.ErrorCode
import cn.xdownload.mobile.contract.ErrorObject
import cn.xdownload.mobile.contract.TaskAddOptions
import cn.xdownload.mobile.data.EngineException
import cn.xdownload.mobile.core.design.XdFab
import cn.xdownload.mobile.core.design.XdSnackbarHost
import cn.xdownload.mobile.core.design.XdTheme
import cn.xdownload.mobile.engine.AndroidSecretStore
import cn.xdownload.mobile.engine.EngineService
import cn.xdownload.mobile.engine.SecretStoreException
import cn.xdownload.mobile.feature.detail.TaskDetailScreen
import cn.xdownload.mobile.feature.newtask.NewTaskSheet
import cn.xdownload.mobile.feature.newtask.NewTaskSubmitResult
import cn.xdownload.mobile.feature.newtask.isConflictAskError
import cn.xdownload.mobile.feature.newtask.taskUrlKind
import cn.xdownload.mobile.feature.settings.SettingsScreen
import cn.xdownload.mobile.feature.settings.SettingsSubScreen
import cn.xdownload.mobile.feature.settings.SettingsViewModel
import cn.xdownload.mobile.feature.tasks.TasksEvent
import cn.xdownload.mobile.feature.tasks.TasksScreen
import cn.xdownload.mobile.feature.tasks.TasksViewModel
import cn.xdownload.mobile.feature.tasks.formatActionError
import cn.xdownload.mobile.feature.tasks.formatActionErrors
import cn.xdownload.mobile.share.ShareEmptyReason
import cn.xdownload.mobile.share.ShareIntentParser
import cn.xdownload.mobile.share.ShareParseResult
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.File
import java.io.FileOutputStream

class MainActivity : ComponentActivity() {
    private val notificationPermissionLauncher =
        registerForActivityResult(ActivityResultContracts.RequestPermission()) { /* 未授权时仅不显示通知 */ }

    // 仅 debug 构建：W2 SAF 窗口的目录选择探针（Intent extra xdPickSaf=true 触发）。
    // 结果写入 filesDir/saf-tree.txt，W2 脚本用 `run-as ... cat files/saf-tree.txt` 读取。
    private val safPickerLauncher =
        registerForActivityResult(ActivityResultContracts.OpenDocumentTree()) { uri -> handleSafPickResult(uri) }

    // 待处理分享结果（Compose 可观察状态）：重复分享直接替换，不叠加。
    private val pendingShare = mutableStateOf<ShareParseResult?>(null)
    private var shareSeq = 0

    // 仅 debug：xdUiOpenNewTask/xdUiPrefillUrl 的最小导航入口（打开真实 NewTaskSheet 并预填 URL）。
    private val debugNewTaskRequest = mutableStateOf<DebugNewTaskRequest?>(null)
    private var debugNewTaskSeq = 0

    override fun attachBaseContext(newBase: Context) {
        // 应用内语言（简中/繁中/English/한국어）通过本地化 Context 生效；自动模式沿用系统资源。
        super.attachBaseContext(LocaleHelper.wrap(newBase))
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        // 仅 debug：截图矩阵/手动走查用方向键（xdUiLang / xdUiTheme）；语言变化需重建 Activity 使 attachBaseContext 生效。
        if (applyUiDebugExtras(intent) && savedInstanceState == null) {
            recreate()
            return
        }
        val container = (application as XdApp).container
        // 超时通知 / 「继续」按钮携带 resume_from_timeout：转交 :engine 做前台恢复（仅冷启首帧处理）。
        if (savedInstanceState == null) handleEngineAction(intent)
        // 仅 debug 构建：Intent 带 --es xdP1Url 时启动 P1 自动链路 harness（无 extra 时零副作用）。
        if (BuildConfig.DEBUG && savedInstanceState == null) {
            P1ChainHarness.maybeStart(applicationContext, intent)
            maybePickSafTree(intent)
            maybeHandleSecretProbe(intent)
            DebugProbes.maybeRunSafVerify(applicationContext, intent)
            DebugProbes.maybeRunR2(applicationContext, intent)
            DebugProbes.maybeRunSafOps(applicationContext, intent)
            E04UiLegacyProbe.maybeRun(applicationContext, intent)
            S01NetProbe.maybeRunMain(applicationContext, intent)
            maybeHandleUiDebugNav(intent)
        }
        // 冷启动走 onCreate（配置重建不重复消费旧 intent）；运行中收到分享走 onNewIntent。
        if (savedInstanceState == null) handleShareIntent(intent, "onCreate")
        val debugInitialRoute = if (BuildConfig.DEBUG && intent?.getStringExtra(EXTRA_UI_SCREEN)?.trim() == "settings") {
            Routes.SETTINGS
        } else {
            Routes.TASKS
        }
        setContent {
            val themeMode by container.preferences.themeMode.collectAsStateWithLifecycle()
            val share by pendingShare
            var showNotifRationale by remember { mutableStateOf(shouldOfferNotifRationale(container.preferences)) }
            XdTheme(themeMode = themeMode) {
                XdRoot(
                    container = container,
                    onRecreate = { recreate() },
                    pendingShare = share,
                    onShareConsumed = { pendingShare.value = null },
                    debugNewTaskRequest = debugNewTaskRequest.value,
                    onDebugNewTaskConsumed = { debugNewTaskRequest.value = null },
                    initialRoute = debugInitialRoute,
                )
                if (showNotifRationale) {
                    // 先说明通知用途，再弹系统授权框（主方案 §7.3 / §9.6）。
                    AlertDialog(
                        onDismissRequest = {
                            container.preferences.setNotifRationaleSeen()
                            showNotifRationale = false
                        },
                        title = { Text(stringResource(R.string.notif_rationale_title)) },
                        text = { Text(stringResource(R.string.notif_rationale_body)) },
                        confirmButton = {
                            TextButton(onClick = {
                                container.preferences.setNotifRationaleSeen()
                                container.preferences.setNotifPermissionRequested()
                                showNotifRationale = false
                                notificationPermissionLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
                            }) {
                                Text(stringResource(R.string.notif_rationale_allow))
                            }
                        },
                        dismissButton = {
                            TextButton(onClick = {
                                container.preferences.setNotifRationaleSeen()
                                showNotifRationale = false
                            }) {
                                Text(stringResource(R.string.notif_rationale_later))
                            }
                        },
                    )
                }
            }
        }
    }

    override fun onStart() {
        super.onStart()
        // UI 前台绑定：:engine 以“UI 可见”作为无活动任务时不退出空闲计时的依据（A-LC-1/2）。
        (application as XdApp).container.taskRepository.setUiVisible(true)
    }

    override fun onStop() {
        // 离开 UI 即解绑；活动任务由前台服务继续，无活动任务时服务进入 60 s 空闲退出（A-LC-2/3）。
        (application as XdApp).container.taskRepository.setUiVisible(false)
        super.onStop()
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        handleEngineAction(intent)
        if (BuildConfig.DEBUG) {
            if (applyUiDebugExtras(intent)) {
                recreate()
                return
            }
            // singleTask 下运行中的调试启动（am start --es xdP1Url）也走 onNewIntent；harness 自带 once 守卫与 extra 判空。
            P1ChainHarness.maybeStart(applicationContext, intent)
            maybePickSafTree(intent)
            maybeHandleSecretProbe(intent)
            DebugProbes.maybeRunSafVerify(applicationContext, intent)
            DebugProbes.maybeRunR2(applicationContext, intent)
            DebugProbes.maybeRunSafOps(applicationContext, intent)
            E04UiLegacyProbe.maybeRun(applicationContext, intent)
            S01NetProbe.maybeRunMain(applicationContext, intent)
            maybeHandleUiDebugNav(intent)
        }
        handleShareIntent(intent, "onNewIntent")
    }

    /** 通知权限用途说明是否应在本次启动展示（Android 13+，未授权且尚未说明过）。 */
    private fun shouldOfferNotifRationale(prefs: AppPreferences): Boolean =
        Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
            checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED &&
            !prefs.isNotifRationaleSeen()

    /** 超时通知携带的 resume_from_timeout：转交 :engine 前台恢复（MainActivity 处于前台可启动 FGS）。 */
    private fun handleEngineAction(intent: Intent?) {
        if (intent == null) return
        val action = intent.getStringExtra(EngineService.EXTRA_XD_ACTION) ?: return
        if (action == EngineService.ACTION_RESUME_FROM_TIMEOUT) {
            try {
                ContextCompat.startForegroundService(
                    this,
                    Intent(this, EngineService::class.java).setAction(EngineService.ACTION_RESUME_FROM_TIMEOUT),
                )
                Log.i(TAG, "resume_from_timeout forwarded to EngineService")
            } catch (t: Throwable) {
                Log.w(TAG, "resume_from_timeout start failed: ${t.javaClass.simpleName}: ${t.message}")
            }
        } else if (action == EngineService.ACTION_RECOVER_ENGINE) {
            // A-LC-4：degraded 通知/横幅点按恢复 —— 主进程清零计数并重绑；用户动作允许前台工作。
            (application as XdApp).container.taskRepository.recoverEngine()
            try {
                ContextCompat.startForegroundService(
                    this,
                    Intent(this, EngineService::class.java).setAction(EngineService.ACTION_USER_WORK),
                )
                Log.i(TAG, "recover_engine forwarded (policy reset + rebind + foreground work)")
            } catch (t: Throwable) {
                Log.w(TAG, "recover_engine start failed: ${t.javaClass.simpleName}: ${t.message}")
            }
        }
        intent.removeExtra(EngineService.EXTRA_XD_ACTION)
    }

    /**
     * 仅 debug：`--es xdUiLang zh-CN|zh-TW|en|ko|system`、`--es xdUiTheme light|dark|system`
     * 写入本机偏好用于四语言/双主题截图矩阵；返回 true 表示语言发生变化需重建 Activity。
     */
    private fun applyUiDebugExtras(intent: Intent?): Boolean {
        if (!BuildConfig.DEBUG || intent == null) return false
        val prefs = (application as XdApp).container.preferences
        var languageChanged = false
        val langTag = intent.getStringExtra(EXTRA_UI_LANG)?.trim()?.lowercase()
        if (!langTag.isNullOrEmpty()) {
            val lang = when (langTag) {
                "zh-cn" -> AppLanguage.ZH_CN
                "zh-tw" -> AppLanguage.ZH_TW
                "en" -> AppLanguage.EN
                "ko" -> AppLanguage.KO
                "system" -> AppLanguage.SYSTEM
                else -> null
            }
            if (lang != null && lang != prefs.language.value) {
                prefs.setLanguage(lang)
                languageChanged = true
            }
        }
        val themeTag = intent.getStringExtra(EXTRA_UI_THEME)?.trim()?.lowercase()
        if (!themeTag.isNullOrEmpty()) {
            val mode = when (themeTag) {
                "light" -> ThemeMode.LIGHT
                "dark" -> ThemeMode.DARK
                "system" -> ThemeMode.SYSTEM
                else -> null
            }
            if (mode != null && mode != prefs.themeMode.value) prefs.setThemeMode(mode)
        }
        return languageChanged
    }

    /** Debug-only navigation entry: `--ez xdUiOpenNewTask true [--es xdUiPrefillUrl <url>]` opens the real sheet. */
    private fun maybeHandleUiDebugNav(intent: Intent?) {
        if (!BuildConfig.DEBUG || intent == null) return
        @Suppress("DEPRECATION")
        val raw = intent.extras?.get(EXTRA_UI_OPEN_NEW_TASK) ?: return
        val open = raw == true || (raw is String && raw.equals("true", ignoreCase = true))
        if (!open) return
        val prefill = (intent.getStringExtra(EXTRA_UI_PREFILL_URL) ?: "").trim()
        debugNewTaskSeq += 1
        debugNewTaskRequest.value = DebugNewTaskRequest(debugNewTaskSeq, prefill)
    }

    /** 仅 debug：Intent 带 `--ez xdPickSaf true` 时启动系统目录选择器（OpenDocumentTree）。 */
    private fun maybePickSafTree(intent: Intent?) {
        if (!BuildConfig.DEBUG) return
        if (intent?.getBooleanExtra(EXTRA_PICK_SAF, false) != true) return
        try {
            // 传 null 让系统选择器从根目录开始，由操作员导航到 Download/XDownload。
            safPickerLauncher.launch(null)
            Log.i(TAG, "xdPickSaf launch OpenDocumentTree")
        } catch (t: Throwable) {
            val detail = "launch_failed ${t.javaClass.simpleName}: ${t.message ?: "-"}"
            Log.w(TAG, "xdPickSaf $detail")
            writeSafTreeResult(
                "result=fail\n" +
                    "error=${sanitizeSafLine(detail)}\n" +
                    "requested_flags=0\n" +
                    "persisted_flags=0\n" +
                    "time=${System.currentTimeMillis()}\n",
            )
        }
    }

    /**
     * OpenDocumentTree 回调：取持久读写授权并落盘 filesDir/saf-tree.txt。
     * 格式（每行 key=value，机器可解析）：result=ok|fail|cancel, uri=..., requested_flags=...,
     * persisted_flags=..., error=..., time=...。
     */
    private fun handleSafPickResult(uri: Uri?) {
        if (!BuildConfig.DEBUG) return
        val now = System.currentTimeMillis()
        if (uri == null) {
            Log.i(TAG, "xdPickSaf cancelled")
            writeSafTreeResult("result=cancel\nrequested_flags=0\npersisted_flags=0\ntime=$now\n")
            return
        }
        val requestedFlags = Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION
        var error = ""
        try {
            contentResolver.takePersistableUriPermission(uri, requestedFlags)
        } catch (t: Throwable) {
            error = "${t.javaClass.simpleName}: ${t.message ?: "-"}"
            Log.w(TAG, "xdPickSaf takePersistableUriPermission failed: $error")
        }
        var persistedFlags = 0
        try {
            val perm = contentResolver.persistedUriPermissions.firstOrNull { it.uri == uri }
            if (perm != null) {
                if (perm.isReadPermission) persistedFlags = persistedFlags or Intent.FLAG_GRANT_READ_URI_PERMISSION
                if (perm.isWritePermission) persistedFlags = persistedFlags or Intent.FLAG_GRANT_WRITE_URI_PERMISSION
            }
        } catch (t: Throwable) {
            if (error.isEmpty()) error = "persisted_query ${t.javaClass.simpleName}: ${t.message ?: "-"}"
            Log.w(TAG, "xdPickSaf persistedUriPermissions query failed: ${t.javaClass.simpleName}: ${t.message}")
        }
        val ok = error.isEmpty() && persistedFlags == requestedFlags
        val content = buildString {
            append("result=").append(if (ok) "ok" else "fail").append('\n')
            append("uri=").append(sanitizeSafLine(uri.toString())).append('\n')
            append("requested_flags=").append(requestedFlags).append('\n')
            append("persisted_flags=").append(persistedFlags).append('\n')
            if (error.isNotEmpty()) append("error=").append(sanitizeSafLine(error)).append('\n')
            append("time=").append(now).append('\n')
        }
        writeSafTreeResult(content)
        Log.i(TAG, "xdPickSaf result ok=$ok uri=$uri persisted_flags=$persistedFlags requested_flags=$requestedFlags error=$error")
        val toast = if (ok) "SAF tree saved" else "SAF pick failed: $error"
        runCatching { Toast.makeText(this, toast, Toast.LENGTH_LONG).show() }
    }

    private fun writeSafTreeResult(content: String) {
        try {
            val file = File(applicationContext.filesDir, SAF_TREE_FILE)
            file.parentFile?.mkdirs()
            file.writeText(content, Charsets.UTF_8)
        } catch (t: Throwable) {
            Log.e(TAG, "xdPickSaf write $SAF_TREE_FILE failed: ${t.javaClass.simpleName}: ${t.message}")
        }
    }

    private fun sanitizeSafLine(value: String): String =
        value.replace('\n', ' ').replace('\r', ' ').replace(' ', '_')

    /**
     * 仅 debug：Intent 带 [EXTRA_SECRET_REF] 时执行 SecretStore 探针（其余情况零副作用）：
     *  - 带 [EXTRA_SECRET_DELETE]（boolean true 或字符串 "true"）→ remove(ref)；
     *  - 带 [EXTRA_SECRET_VALUE] → put(ref, value) 后读回校验；
     *  - 只带 ref → get(ref)。
     * 结果追加写入 filesDir/secretstore-probe.log；只记录 ref 名/长度与 value 字节数，
     * 任何情况下都不把 value 明文写入日志或 Logcat。Release 构建中该分支恒不执行。
     */
    private fun maybeHandleSecretProbe(intent: Intent?) {
        if (!BuildConfig.DEBUG) return
        if (intent == null || !intent.hasExtra(EXTRA_SECRET_REF)) return
        val ref = (rawIntentExtra(intent, EXTRA_SECRET_REF) as? String).orEmpty()
        val hasValue = intent.hasExtra(EXTRA_SECRET_VALUE)
        val value = rawIntentExtra(intent, EXTRA_SECRET_VALUE) as? String
        val rawDelete = rawIntentExtra(intent, EXTRA_SECRET_DELETE)
        val delete = rawDelete == true || (rawDelete is String && rawDelete.equals("true", ignoreCase = true))
        val appContext = applicationContext
        // Keystore + SharedPreferences commit may block; run off the main thread.
        Thread({ runSecretProbe(appContext, ref, hasValue, value, delete) }, "xd-secret-probe").start()
    }

    /** Reads an extra as-is (Boolean/String/etc.) without Bundle's type-mismatch warning. */
    @Suppress("DEPRECATION")
    private fun rawIntentExtra(intent: Intent, name: String): Any? = intent.extras?.get(name)

    private fun runSecretProbe(context: Context, ref: String, hasValue: Boolean, value: String?, delete: Boolean) {
        val store = AndroidSecretStore(context)
        var op = "none"
        var result = "fail"
        var code = "-"
        var valueBytes = -1
        var readback = "none"
        var removed = "none"
        try {
            when {
                delete -> {
                    op = "remove"
                    val existed = store.remove(ref)
                    removed = existed.toString()
                    val after = store.get(ref)
                    readback = if (after == null) "absent" else "present"
                    result = if (after == null) "ok" else "fail"
                    if (after != null) code = "STILL_PRESENT"
                }

                hasValue -> {
                    op = "put"
                    if (value == null) {
                        code = "VALUE_NOT_STRING"
                    } else {
                        valueBytes = value.toByteArray(Charsets.UTF_8).size
                        store.put(ref, value)
                        val got = store.get(ref)
                        readback = when {
                            got == null -> "missing"
                            got == value -> "match"
                            else -> "mismatch"
                        }
                        result = if (got == value) "ok" else "fail"
                        if (got != value && code == "-") code = "READBACK_MISMATCH"
                    }
                }

                else -> {
                    op = "get"
                    val got = store.get(ref)
                    if (got == null) {
                        readback = "absent"
                    } else {
                        readback = "present"
                        valueBytes = got.toByteArray(Charsets.UTF_8).size
                    }
                    result = "ok"
                }
            }
        } catch (e: SecretStoreException) {
            code = e.code.name
        } catch (t: Throwable) {
            code = "UNEXPECTED_${t.javaClass.simpleName}"
        }
        val line = buildString {
            append("time=").append(System.currentTimeMillis())
            append(" op=").append(op)
            append(" result=").append(result)
            append(" code=").append(code)
            append(" ref=").append(sanitizeProbeField(ref))
            append(" ref_len=").append(ref.length)
            append(" value_len=").append(valueBytes)
            append(" readback=").append(readback)
            if (removed != "none") append(" removed=").append(removed)
            append('\n')
        }
        appendSecretProbeLog(context, line)
        Log.i(TAG, "xdSecretProbe " + line.trim())
    }

    private fun sanitizeProbeField(ref: String): String {
        val safe = buildString {
            for (ch in ref) {
                append(if (ch.isLetterOrDigit() && ch.code < 0x80 || ch == '.' || ch == '_' || ch == '-') ch else '_')
            }
        }
        return if (safe.length > 160) safe.substring(0, 160) else safe
    }

    private fun appendSecretProbeLog(context: Context, line: String) {
        synchronized(secretProbeLogLock) {
            try {
                val file = File(context.filesDir, SECRET_PROBE_FILE)
                file.parentFile?.mkdirs()
                FileOutputStream(file, true).use { it.write(line.toByteArray(Charsets.UTF_8)) }
            } catch (t: Throwable) {
                Log.e(TAG, "xdSecretProbe log write failed: ${t.javaClass.simpleName}: ${t.message}")
            }
        }
    }

    /** 解析当前 intent 的 ACTION_SEND：流读取/种子解析放 IO 线程；序号保证后到的分享覆盖先到的。 */
    private fun handleShareIntent(intent: Intent?, via: String) {
        if (intent?.action != Intent.ACTION_SEND) return
        shareSeq++
        val seq = shareSeq
        val appContext = applicationContext
        lifecycleScope.launch {
            val parsed = withContext(Dispatchers.IO) {
                try {
                    ShareIntentParser.parse(intent, appContext.contentResolver)
                } catch (t: Throwable) {
                    // 任何解析异常都收敛为空结果提示，不让进程崩溃。
                    ShareParseResult.Empty(ShareEmptyReason.TORRENT_INVALID)
                }
            }
            if (seq == shareSeq) {
                pendingShare.value = parsed
                if (BuildConfig.DEBUG) appendShareProbeLog(appContext, via, seq, parsed)
            }
        }
    }

    /**
     * 仅 debug：记录分享解析结果（files/share-probe.log），供 W3 冷启/运行中分享设备验证读取。
     * 只记录通路、序号、结果类型、链接数量与去换行后的文本（测试夹具 URL，非真实密钥）。
     */
    private fun appendShareProbeLog(context: Context, via: String, seq: Int, parsed: ShareParseResult) {
        try {
            val kind: String
            val text: String
            when (parsed) {
                is ShareParseResult.Links -> {
                    kind = "links"
                    text = parsed.text
                }
                is ShareParseResult.Empty -> {
                    kind = "empty_" + parsed.reason.name.lowercase()
                    text = ""
                }
            }
            val safeText = text.replace('\n', '|').replace('\r', '|').replace(' ', '_').take(300)
            val line = "time=${System.currentTimeMillis()} via=$via seq=$seq result=$kind text=$safeText\n"
            synchronized(shareProbeLogLock) {
                FileOutputStream(File(context.filesDir, SHARE_PROBE_FILE), true).use {
                    it.write(line.toByteArray(Charsets.UTF_8))
                }
            }
            Log.i(TAG, "xdShareProbe " + line.trim())
        } catch (t: Throwable) {
            Log.w(TAG, "xdShareProbe log write failed: ${t.javaClass.simpleName}: ${t.message}")
        }
    }

    private companion object {
        const val TAG = "XdMainActivity"
        const val EXTRA_PICK_SAF = "xdPickSaf"
        const val SAF_TREE_FILE = "saf-tree.txt"
        const val EXTRA_SECRET_REF = "xdSecretRef"
        const val EXTRA_SECRET_VALUE = "xdSecretValue"
        const val EXTRA_SECRET_DELETE = "xdSecretDelete"
        const val EXTRA_UI_OPEN_NEW_TASK = "xdUiOpenNewTask"
        const val EXTRA_UI_PREFILL_URL = "xdUiPrefillUrl"
        const val EXTRA_UI_LANG = "xdUiLang"
        const val EXTRA_UI_THEME = "xdUiTheme"
        const val EXTRA_UI_SCREEN = "xdUiScreen"
        const val SECRET_PROBE_FILE = "secretstore-probe.log"
        const val SHARE_PROBE_FILE = "share-probe.log"
        val secretProbeLogLock = Any()
        val shareProbeLogLock = Any()
    }
}

/** Debug-only request to open the real new-task sheet prefilled (never created in release builds). */
data class DebugNewTaskRequest(val seq: Int, val text: String)

private object Routes {
    const val TASKS = "tasks"
    const val SETTINGS = "settings"
    const val DETAIL = "detail/{taskId}"
    const val SETTINGS_SECTION = "settingsSection/{sectionKey}"

    fun detail(taskId: String): String = "detail/$taskId"
    fun section(key: String): String = "settingsSection/$key"
}

/**
 * 根导航（主方案 §9.1）：
 *  - 底部导航「任务 / 我的」+ FAB（新建）；
 *  - 任务 → 任务详情；我的 → 设置分组 → 二级页；FAB → 新建任务 bottom sheet。
 */
@Composable
fun XdRoot(
    container: AppContainer,
    onRecreate: () -> Unit,
    pendingShare: ShareParseResult? = null,
    onShareConsumed: () -> Unit = {},
    debugNewTaskRequest: DebugNewTaskRequest? = null,
    onDebugNewTaskConsumed: () -> Unit = {},
    initialRoute: String = Routes.TASKS,
) {
    val navController = rememberNavController()
    val tasksViewModel: TasksViewModel = viewModel(factory = TasksViewModel.factory(container.taskRepository))
    val settingsViewModel: SettingsViewModel = viewModel(
        factory = SettingsViewModel.factory(container.settingsRepository),
    )
    val tasksState by tasksViewModel.uiState.collectAsStateWithLifecycle()
    val backStackEntry by navController.currentBackStackEntryAsState()
    val currentRoute = backStackEntry?.destination?.route
    val showRootBars = currentRoute == Routes.TASKS || currentRoute == Routes.SETTINGS

    var showNewTaskSheet by rememberSaveable { mutableStateOf(false) }
    var newTaskError by remember { mutableStateOf<String?>(null) }
    // 新建弹层的预填文本与代次：分享打开时预填（多链接换行连接）；代次变化会重建弹层，重复分享直接替换内容。
    var newTaskInitialText by rememberSaveable { mutableStateOf("") }
    var sheetSeed by rememberSaveable { mutableIntStateOf(0) }
    val snackbarHostState = remember { SnackbarHostState() }
    val scope = rememberCoroutineScope()
    val context = LocalContext.current

    val showMessage: (String) -> Unit = { text ->
        scope.launch {
            snackbarHostState.currentSnackbarData?.dismiss()
            snackbarHostState.showSnackbar(text)
        }
    }

    val openEmptyNewTaskSheet: () -> Unit = {
        newTaskError = null
        newTaskInitialText = ""
        sheetSeed += 1
        showNewTaskSheet = true
    }

    // ACTION_SEND 分享结果：先回到根（任务页，清掉设置二级页/详情页/已有弹层），再打开新建弹层预填，不自动提交。
    LaunchedEffect(pendingShare) {
        when (val share = pendingShare) {
            null -> Unit
            is ShareParseResult.Links -> {
                if (currentRoute != Routes.TASKS) {
                    val popped = navController.popBackStack(Routes.TASKS, inclusive = false)
                    if (!popped) {
                        navController.navigate(Routes.TASKS) {
                            popUpTo(navController.graph.id) { inclusive = true }
                            launchSingleTop = true
                        }
                    }
                }
                newTaskError = null
                newTaskInitialText = share.text
                sheetSeed += 1
                showNewTaskSheet = true
            }
            is ShareParseResult.Empty -> {
                val messageRes = when (share.reason) {
                    ShareEmptyReason.NO_LINK -> R.string.share_no_link
                    ShareEmptyReason.TORRENT_INVALID -> R.string.share_torrent_invalid
                    ShareEmptyReason.TORRENT_TOO_LARGE -> R.string.share_torrent_too_large
                }
                showMessage(context.getString(messageRes))
            }
        }
        if (pendingShare != null) onShareConsumed()
    }

    // Debug-only 导航入口：回到任务根页并打开真实的 NewTaskSheet（预填 URL，仍由真实点击「添加任务」提交）。
    LaunchedEffect(debugNewTaskRequest?.seq) {
        val req = debugNewTaskRequest ?: return@LaunchedEffect
        if (currentRoute != Routes.TASKS) {
            val popped = navController.popBackStack(Routes.TASKS, inclusive = false)
            if (!popped) {
                navController.navigate(Routes.TASKS) {
                    popUpTo(navController.graph.id) { inclusive = true }
                    launchSingleTop = true
                }
            }
        }
        newTaskError = null
        newTaskInitialText = req.text
        sheetSeed += 1
        showNewTaskSheet = true
        onDebugNewTaskConsumed()
    }

    // 动作结果返回后的界面反馈：逐项错误 / 删除成功（由 ViewModel 在收到引擎结果后发出）。
    LaunchedEffect(tasksViewModel) {
        tasksViewModel.events.collect { event ->
            when (event) {
                TasksEvent.TaskRemoved -> showMessage(context.getString(R.string.task_deleted))
                is TasksEvent.ActionFailed -> showMessage(formatActionErrors(context, event.errors))
            }
        }
    }

    Scaffold(
        containerColor = XdTheme.colors.background,
        snackbarHost = { XdSnackbarHost(snackbarHostState) },
        bottomBar = {
            if (showRootBars) {
                XdBottomBar(
                    currentRoute = currentRoute,
                    onNavigate = { route -> navController.navigateRoot(route) },
                )
            }
        },
        floatingActionButton = {
            if (showRootBars) {
                XdFab(
                    onClick = openEmptyNewTaskSheet,
                    contentDescription = stringResource(R.string.task_new_download),
                )
            }
        },
    ) { padding ->
        NavHost(
            navController = navController,
            startDestination = initialRoute,
            modifier = Modifier.padding(padding),
        ) {
            composable(Routes.TASKS) {
                TasksScreen(
                    state = tasksState,
                    onFilterChange = tasksViewModel::setFilter,
                    onOpenTask = { id -> navController.navigate(Routes.detail(id)) },
                    onPause = tasksViewModel::pause,
                    onResume = tasksViewModel::resume,
                    onRetry = tasksViewModel::retry,
                    onRemove = tasksViewModel::remove,
                    onEmptyAction = openEmptyNewTaskSheet,
                    onRetryConnect = tasksViewModel::retryConnect,
                    onRecoverEngine = tasksViewModel::recoverEngine,
                )
            }
            composable(
                route = Routes.DETAIL,
                arguments = listOf(navArgument("taskId") { type = NavType.StringType }),
            ) { entry ->
                val taskId = entry.arguments?.getString("taskId").orEmpty()
                val task = tasksState.tasks.firstOrNull { it.id == taskId }
                val actionBusy by tasksViewModel.actionBusy.collectAsStateWithLifecycle()
                TaskDetailScreen(
                    task = task,
                    onBack = { navController.popBackStack() },
                    onPause = tasksViewModel::pause,
                    onResume = tasksViewModel::resume,
                    onRetry = tasksViewModel::retry,
                    onRetryPublish = tasksViewModel::retryPublish,
                    onRemove = tasksViewModel::remove,
                    actionBusy = actionBusy,
                    detailProvider = { id ->
                        container.taskRepository.fetchTaskDetail(
                            id,
                            listOf(
                                cn.xdownload.mobile.contract.TaskInclude.CONNECTIONS.wire,
                                cn.xdownload.mobile.contract.TaskInclude.TRACKERS.wire,
                            ),
                        )
                    },
                )
            }
            composable(Routes.SETTINGS) {
                SettingsScreen(
                    preferences = container.preferences,
                    onOpenSection = { section -> navController.navigate(Routes.section(section.key)) },
                )
            }
            composable(
                route = Routes.SETTINGS_SECTION,
                arguments = listOf(navArgument("sectionKey") { type = NavType.StringType }),
            ) { entry ->
                SettingsSubScreen(
                    sectionKey = entry.arguments?.getString("sectionKey"),
                    preferences = container.preferences,
                    settingsViewModel = settingsViewModel,
                    onBack = { navController.popBackStack() },
                    onRecreate = onRecreate,
                    onMessage = showMessage,
                )
            }
        }
    }

    if (showNewTaskSheet) {
        key(sheetSeed) {
            NewTaskSheet(
                initialText = newTaskInitialText,
                onDismiss = {
                    showNewTaskSheet = false
                    newTaskError = null
                    newTaskInitialText = ""
                },
                onAdded = { count ->
                    showNewTaskSheet = false
                    newTaskError = null
                    newTaskInitialText = ""
                    if (count > 0) showMessage(context.getString(R.string.task_added, count))
                    navController.navigateRoot(Routes.TASKS)
                },
                onSubmit = { urls, conflict, targetRef, checksum, forceHls ->
                    try {
                        newTaskError = null
                        NewTaskSubmitResult.Added(
                            tasksViewModel.addTasks(
                                urls,
                                TaskAddOptions(
                                    checksum = checksum,
                                    conflict = conflict,
                                    targetRef = targetRef,
                                ),
                                taskUrlKind(forceHls),
                            ).tasks.size,
                        )
                    } catch (e: EngineException) {
                        if (isConflictAskError(e.error)) {
                            // 私有目标同名冲突（方案 A）：由 sheet 弹三选一后带显式 conflict 重提。
                            NewTaskSubmitResult.AskConflict
                        } else {
                            // 按 contract 错误码给出本地化提示，detail 仅作附加诊断（在 sheet 内直接可见）。
                            newTaskError = formatActionError(context, e.error)
                            NewTaskSubmitResult.Failed
                        }
                    } catch (t: Throwable) {
                        newTaskError = formatActionError(
                            context,
                            ErrorObject(
                                code = ErrorCode.E_INTERNAL,
                                retryable = true,
                                detail = "${t.javaClass.simpleName}: ${t.message}",
                            ),
                        )
                        NewTaskSubmitResult.Failed
                    }
                },
                onProbe = { url ->
                    container.taskRepository.probeUrl(url)
                },
                errorText = newTaskError,
                onClearError = { newTaskError = null },
            )
        }
    }
}

@Composable
private fun XdBottomBar(
    currentRoute: String?,
    onNavigate: (String) -> Unit,
) {
    val xd = XdTheme.colors
    NavigationBar(containerColor = xd.surface) {
        val items = listOf(
            Triple(Routes.TASKS, R.string.nav_tasks, Icons.Outlined.Download),
            Triple(Routes.SETTINGS, R.string.nav_mine, Icons.Outlined.Person),
        )
        items.forEach { (route, labelRes, icon) ->
            val selected = currentRoute == route
            NavigationBarItem(
                selected = selected,
                onClick = { if (!selected) onNavigate(route) },
                icon = { Icon(imageVector = icon, contentDescription = null) },
                label = { Text(stringResource(labelRes)) },
                colors = NavigationBarItemDefaults.colors(
                    selectedIconColor = xd.primaryText,
                    selectedTextColor = xd.primaryText,
                    indicatorColor = xd.primary.copy(alpha = 0.16f),
                    unselectedIconColor = xd.muted,
                    unselectedTextColor = xd.muted,
                ),
            )
        }
    }
}

private fun NavHostController.navigateRoot(route: String) {
    navigate(route) {
        popUpTo(graph.findStartDestination().id) {
            saveState = true
        }
        launchSingleTop = true
        restoreState = true
    }
}
