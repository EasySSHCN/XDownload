package cn.xdownload.mobile

import android.app.PendingIntent
import android.appwidget.AppWidgetManager
import android.appwidget.AppWidgetProvider
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.util.Log
import android.view.View
import android.widget.RemoteViews
import kotlin.concurrent.thread

/**
 * F8 桌面小组件（MOBUI-20261211 · 方案 §7 F8「显示整体速度 + 当前任务进度，点击直达任务页」）。
 *
 * 数据流（全部只读，不改引擎状态）：
 *  1. MainActivity 引擎就绪后把真实 RPC 端点写进 SharedPreferences（`xd-shell`）：
 *     `engine_port`（int，引擎可能因端口占用后移，故不写死 16800）与 `engine_token`
 *     （每次启动随机 32hex，引擎 `--rpc-token` 启动参数同值）；
 *  2. 本 Provider 的 onUpdate 在后台线程 `POST http://127.0.0.1:<engine_port>/jsonrpc`
 *     `Authorization: Bearer <engine_token>`，调用 `aria2.tellActive`（与 EngineRpc /
 *     WebUI app.js 同一鉴权口径，见 EngineRpc.kt 头注释与 rpc.go）；
 *  3. 取「总速度 = 各活动任务 downloadSpeed 之和」「当前任务 = 首个活动任务的文件名 +
 *     completedLength/totalLength 百分比」填进 RemoteViews；
 *  4. 引擎未运行（MainActivity 退出会杀引擎并清掉 `engine_port`，且 RPC 不可达）→ 显示
 *     `widget_engine_off`（「引擎未启动」）；引擎在跑但没有活动任务 → `widget_no_task`。
 *
 * 刷新时机（三条通道；第三条专治「系统周期 30 分钟 → 数据过期」的时效问题）：
 *  · 系统按 `res/xml/speed_widget_info.xml` 的 `updatePeriodMillis=1800000`（30 分钟）回调 onUpdate
 *    （这是 AppWidget 的最小允许周期，更短会被系统钳到 30 分钟）；
 *  · 每次 onUpdate（添加小组件、开机、桌面重启、系统补发）；
 *  · **下载期间实时直推**：[DownloadForegroundService] 的 2s 轮询拿到 tellActive 快照后调用
 *    [pushUpdate]，按 [PUSH_MIN_INTERVAL_MS]（5s）节流，用 `AppWidgetManager.updateAppWidget`
 *    直接写 RemoteViews —— 不等系统周期、不额外唤醒进程（下载期间前台服务本就常驻，
 *    无需 AlarmManager 定时唤醒）；引擎无活动任务 / 空闲 / 不可达时**不推**，桌面保留上一帧，
 *    由下一拍 onUpdate 兜底纠正；
 *  · MainActivity 引擎就绪 / 引擎退出时经 [requestUpdate] 主动补一次（不必等 30 分钟）。
 *
 * Android 12+ 限制：RemoteViews 只能用白名单布局/控件，故布局仅 TextView、LinearLayout、
 * ProgressBar，不引入任何自定义 View；圆角背景用 shape drawable（资源侧生效，无需自定义 View）。
 *
 * API 26–30 兼容点（就地说明，不外链其它文档）：
 *  · `goAsync()` 持有一次 PendingResult，`finally { finish() }` 释放（广播返回后进程不被立刻回收）；
 *  · `PendingIntent.FLAG_IMMUTABLE` 自 API 23 可用，`ProgressBar` 的 progressTint 自 API 21 可用，
 *    均低于 minSdk 26；`RemoteViews.setProgressBar` 自 API 16 可用。
 */
class SpeedWidgetProvider : AppWidgetProvider() {

    /**
     * onUpdate 在主线程回调，RPC 有最长超时 → 必须挪到后台线程。
     * 广播返回后系统可能回收进程，故用 goAsync() 持有一次待结束的 PendingResult，
     * 在 finally 里 finish()（API 26–30 同样有效）。
     * 线程体整体兜 [Throwable]：后台线程的逃逸异常会直接杀掉整个壳进程（引擎随之退出）。
     */
    override fun onUpdate(context: Context, appWidgetManager: AppWidgetManager, appWidgetIds: IntArray) {
        if (appWidgetIds.isEmpty()) return
        val appCtx = context.applicationContext
        val pending = goAsync()
        thread(name = "xd-widget-update", isDaemon = true) {
            try {
                val views = buildViews(appCtx)
                for (id in appWidgetIds) {
                    runCatching { appWidgetManager.updateAppWidget(id, views) }
                        .onFailure { Log.w(TAG, "updateAppWidget($id) failed: $it") }
                }
            } catch (t: Throwable) {
                // 只记日志 + 正常 finish()：小组件渲染失败不得杀进程，也不得把广播拖到 ANR
                Log.w(TAG, "widget onUpdate failed: $t")
            } finally {
                runCatching { pending.finish() }
            }
        }
    }

    /** 首次添加时 onUpdate 已会回调；这里再补一次，覆盖「添加后立刻进桌面」的时序空窗。 */
    override fun onEnabled(context: Context) {
        requestUpdate(context)
    }

    /**
     * 现取一次 RPC 快照并渲染（系统周期 / 引擎就绪 / 引擎退出三条路径共用）。
     *
     * RPC 超时用 [WIDGET_RPC_TIMEOUT_MS]（1200ms）而非 EngineRpc 默认 2500ms：小组件是「可丢弃的
     * 旁路展示」，卡住的请求只会推迟桌面刷新，还可能撑过广播窗口；失败即按「引擎未启动」渲染。
     */
    private fun buildViews(ctx: Context): RemoteViews {
        val sp = runCatching { ctx.getSharedPreferences(MainActivity.PREFS, Context.MODE_PRIVATE) }.getOrNull()
        val port = sp?.getInt(MainActivity.KEY_ENGINE_PORT, 0) ?: 0
        val token = sp?.getString(MainActivity.KEY_ENGINE_TOKEN, "").orEmpty()
        // 端口为 0（从未就绪/已退出）时不必发请求，直接按「引擎未启动」渲染
        val snap = if (port > 0) EngineRpc.active(port, token, WIDGET_RPC_TIMEOUT_MS) else null

        return when {
            snap == null -> widgetViews(
                ctx,
                speedText = ctx.getString(R.string.widget_speed_off),
                taskText = ctx.getString(R.string.widget_engine_off),
                pct = 0,
                showProgress = false,
            )
            snap.count <= 0 -> widgetViews(
                ctx,
                speedText = ctx.getString(R.string.widget_speed_fmt, EngineRpc.fmtSize(0)),
                taskText = ctx.getString(R.string.widget_no_task),
                pct = 0,
                showProgress = false,
            )
            else -> {
                val name = snap.firstName.ifBlank { ctx.getString(R.string.widget_no_task) }
                val pct = WidgetProgress.percent(snap.done, snap.total)
                // BT/流式任务 totalLength 未知（0）时百分比无意义：只显示任务名，不伪造 0%
                val taskText = if (snap.total > 0) ctx.getString(R.string.widget_task_fmt, name, pct) else name
                widgetViews(
                    ctx,
                    speedText = ctx.getString(R.string.widget_speed_fmt, EngineRpc.fmtSize(snap.speed)),
                    taskText = taskText,
                    pct = pct,
                    showProgress = snap.total > 0,
                )
            }
        }
    }

    companion object {
        private const val TAG = "XdShell"

        /**
         * 点击直达任务页的 Intent extra（MainActivity 读后立即 `removeExtra` 清掉，
         * 防止 singleTask 复用同一 Intent 时重复触发）。
         */
        const val EXTRA_OPEN_TASKS = "open_tasks"

        /**
         * 前台服务直推节流窗口（F8 时效修正）：服务 2s 一拍，最多每 5s 落一次 updateAppWidget。
         * 与方案「进度类 UI 刷新 ≥5s」一致，避免桌面高频重绘给 Shell/SystemUI 加压力。
         */
        const val PUSH_MIN_INTERVAL_MS = 5_000L

        /**
         * 主动请求一次刷新（引擎就绪 / 引擎退出时由 MainActivity 调用）。
         * 无小组件实例时直接返回，不做无谓广播。
         */
        fun requestUpdate(ctx: Context) {
            val mgr = AppWidgetManager.getInstance(ctx) ?: return
            val ids = widgetIds(ctx, mgr)
            if (ids.isEmpty()) return
            runCatching {
                ctx.sendBroadcast(
                    Intent(ctx, SpeedWidgetProvider::class.java)
                        .setAction(AppWidgetManager.ACTION_APPWIDGET_UPDATE)
                        .putExtra(AppWidgetManager.EXTRA_APPWIDGET_IDS, ids),
                )
            }.onFailure { Log.w(TAG, "widget refresh broadcast failed: $it") }
        }

        /**
         * F3/F8 联动：由 [DownloadForegroundService] 在拿到活动任务快照后调用，**直推**小组件
         * （`AppWidgetManager.updateAppWidget`，不走广播、不依赖 30 分钟系统周期、不再发一次 RPC）。
         *
         * 调用方负责两件事：①节流（≥[PUSH_MIN_INTERVAL_MS] 一次）；②只在有活动任务时调用
         * （空闲 / 引擎不可达不推，避免把「无任务」反复写进桌面）。
         *
         * [pct] 取 0–100；传负数表示总长度未知（BT/流式）→ 隐藏进度条，与 [buildViews] 同口径。
         * 本方法跑在服务的轮询线程链路上：无小组件实例、渲染异常、RemoteViews 越界一律只记日志，
         * 绝不向调用方抛——小组件失败不能拖累常驻通知与下载本身。
         */
        fun pushUpdate(ctx: Context, speedText: String, taskText: String, pct: Int) {
            val appCtx = ctx.applicationContext
            val mgr = AppWidgetManager.getInstance(appCtx) ?: return
            val ids = widgetIds(appCtx, mgr)
            if (ids.isEmpty()) return
            val views = runCatching {
                widgetViews(appCtx, speedText, taskText, pct.coerceIn(0, 100), pct >= 0)
            }.onFailure { Log.w(TAG, "pushUpdate render failed: $it") }.getOrNull() ?: return
            for (id in ids) {
                runCatching { mgr.updateAppWidget(id, views) }
                    .onFailure { Log.w(TAG, "pushUpdate($id) failed: $it") }
            }
        }
    }
}

// ----------------------------------------------------------------------------- 文件级私有实现
//
// 抽成顶层私有函数（而非类成员）的原因：onUpdate 的实例路径与 [SpeedWidgetProvider.pushUpdate]
// 的 companion 路径要共用同一套渲染/Intent 构造，放文件级既能被两处调用，也不会把 API 面暴露出去。

/** 点击 PendingIntent 的 requestCode（与其它模块不冲突即可，唯一即可）。 */
private const val REQ_OPEN = 2001

/**
 * 小组件 RPC 超时（F8 时效 + nit）：1200ms。小组件是旁路展示，宁可显示上一帧/「引擎未启动」，
 * 也不要让一次卡住的 tellActive 占住广播窗口；F3 前台服务仍用 EngineRpc 默认 2500ms。
 */
private const val WIDGET_RPC_TIMEOUT_MS = 1200

/** 取当前所有实例 id（无实例返回空数组；失败一律按空处理）。 */
private fun widgetIds(ctx: Context, mgr: AppWidgetManager): IntArray = runCatching {
    mgr.getAppWidgetIds(ComponentName(ctx, SpeedWidgetProvider::class.java))
}.getOrDefault(IntArray(0))

/** 组装 RemoteViews：标题 + 整体速度 + 当前任务（名+百分比+进度条）+ 脚注「点按打开」。 */
private fun widgetViews(
    ctx: Context,
    speedText: String,
    taskText: String,
    pct: Int,
    showProgress: Boolean,
): RemoteViews {
    val views = RemoteViews(ctx.packageName, R.layout.speed_widget)
    views.setOnClickPendingIntent(R.id.widget_root, widgetOpenIntent(ctx))
    views.setTextViewText(R.id.widget_speed, speedText)
    views.setTextViewText(R.id.widget_task, taskText)
    views.setTextViewText(R.id.widget_footer, ctx.getString(R.string.widget_footer))
    if (showProgress) {
        views.setProgressBar(R.id.widget_progress, 100, pct.coerceIn(0, 100), false)
        views.setViewVisibility(R.id.widget_progress, View.VISIBLE)
    } else {
        views.setViewVisibility(R.id.widget_progress, View.GONE)
    }
    // 读屏：整块小组件一次播报（标题之外的三行合成一句，避免逐个焦点）
    views.setContentDescription(
        R.id.widget_root,
        ctx.getString(R.string.widget_title) + ", " + speedText + ", " + taskText + ", " +
            ctx.getString(R.string.widget_footer),
    )
    return views
}

/**
 * 点击直达任务页：MainActivity 为 singleTask，已在运行则复用实例（onNewIntent，引擎不重启）。
 *
 * F8 修正（点击直达任务页）：带 [SpeedWidgetProvider.EXTRA_OPEN_TASKS]，MainActivity 读到后在
 * 页面就绪时注入 `window.nxdOpenTasks()`，把 WebUI 收起到「任务」页而不是停在离开时的二级页。
 * `FLAG_UPDATE_CURRENT` 保证 extra 被刷新写进已存在的 PendingIntent（否则单例 PendingIntent
 * 会一直用首次创建的 extra）。
 */
private fun widgetOpenIntent(ctx: Context): PendingIntent = PendingIntent.getActivity(
    ctx,
    REQ_OPEN,
    Intent(ctx, MainActivity::class.java)
        .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP)
        .putExtra(SpeedWidgetProvider.EXTRA_OPEN_TASKS, true),
    PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
)

/**
 * F8 纯计算：已完成字节 / 总字节 → 百分比（0–100）。
 *
 * 抽成无 Android 依赖的对象以便 JVM 单测（`WidgetProgressTest`）覆盖边界：
 * total 未知（0/负数）→ 0；done 越界钳制；用 Double 计算避免 done*100 在超大文件上溢出。
 */
internal object WidgetProgress {
    fun percent(done: Long, total: Long): Int {
        if (total <= 0) return 0
        val d = done.coerceIn(0L, total)
        return Math.floor(d.toDouble() * 100.0 / total.toDouble()).toInt().coerceIn(0, 100)
    }
}
