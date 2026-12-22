package cn.xdownload.mobile.feature.detail

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import cn.xdownload.mobile.R
import cn.xdownload.mobile.contract.ConnectionEntry
import cn.xdownload.mobile.contract.ConnectionState
import cn.xdownload.mobile.contract.TaskDetail
import cn.xdownload.mobile.contract.TaskState
import cn.xdownload.mobile.contract.TaskSummary
import cn.xdownload.mobile.contract.TrackerEntryV2
import cn.xdownload.mobile.core.design.EmptyState
import cn.xdownload.mobile.core.design.StatusBadge
import cn.xdownload.mobile.core.design.XdGradientButton
import cn.xdownload.mobile.core.design.XdInfoRow
import cn.xdownload.mobile.core.design.XdMetricTile
import cn.xdownload.mobile.core.design.XdMinTouchTarget
import cn.xdownload.mobile.core.design.XdProgressBar
import cn.xdownload.mobile.core.design.XdRadius
import cn.xdownload.mobile.core.design.XdSpacing
import cn.xdownload.mobile.core.design.XdSpeedCurvePlaceholder
import cn.xdownload.mobile.core.design.XdStatusTone
import cn.xdownload.mobile.core.design.XdTheme
import cn.xdownload.mobile.feature.tasks.formatActionError
import cn.xdownload.mobile.feature.tasks.formatBytes
import cn.xdownload.mobile.feature.tasks.formatDuration
import cn.xdownload.mobile.feature.tasks.formatEta
import cn.xdownload.mobile.feature.tasks.formatSpeed
import cn.xdownload.mobile.feature.tasks.formatTimestamp
import cn.xdownload.mobile.feature.tasks.isActiveState
import cn.xdownload.mobile.feature.tasks.progressFraction
import cn.xdownload.mobile.feature.tasks.progressPercentText
import cn.xdownload.mobile.feature.tasks.saveDirDisplay

/**
 * 任务详情（主方案 §9.3 的 P1 轻量版）：
 * 标题+状态、大进度、指标格、速度曲线占位、信息行、暂停/继续/重试/删除（mock）。
 */
@Composable
fun TaskDetailScreen(
    task: TaskSummary?,
    onBack: () -> Unit,
    onPause: (String) -> Unit,
    onResume: (String) -> Unit,
    onRetry: (String) -> Unit,
    onRetryPublish: (String) -> Unit,
    onRemove: (String) -> Unit,
    modifier: Modifier = Modifier,
    /** v2 task.get detail（include=connections → connectionList 活跃连接明细；include=trackers → tracker 聚合闭集，LEAD 推进令③）。 */
    detailProvider: suspend (String) -> TaskDetail? = { null },
    /** 任一 task.action 进行中 → 详情页动作按钮统一禁用（推进令③④：禁用语义，防并发重复动作）。 */
    actionBusy: Boolean = false,
) {
    val xd = XdTheme.colors
    var confirmDelete by remember { mutableStateOf(false) }
    // v2 活跃连接明细：进入详情页/任务变化时拉取一次 task.get include=connections；失败静默（空态展示）。
    var connectionList by remember(task?.id) { mutableStateOf<List<ConnectionEntry>?>(null) }
    // v2 tracker 聚合闭集观测面：include=trackers（TrackerFace 聚合，非 per-tracker announce 真值）。
    var trackers by remember(task?.id) { mutableStateOf<List<TrackerEntryV2>?>(null) }
    var effectiveLimitBps by remember(task?.id) { mutableStateOf<Long?>(null) }
    // v2 S2b2 遗留项：目录发布失败且私有 staging 完整 → 详情页展示「重试发布」。
    var publishRetryable by remember(task?.id) { mutableStateOf<Boolean?>(null) }
    LaunchedEffect(task?.id, task?.rev) {
        val id = task?.id ?: return@LaunchedEffect
        try {
            val detail = detailProvider(id)
            connectionList = detail?.connectionList
            trackers = detail?.trackers
            effectiveLimitBps = detail?.effectiveLimitBps
            publishRetryable = detail?.publishRetryable
        } catch (_: Throwable) {
            connectionList = null
            trackers = null
            effectiveLimitBps = null
            publishRetryable = null
        }
    }

    Column(modifier = modifier.fillMaxSize()) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = XdSpacing.sm, vertical = XdSpacing.sm),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            IconButton(onClick = onBack) {
                Icon(
                    imageVector = Icons.AutoMirrored.Outlined.ArrowBack,
                    contentDescription = stringResource(R.string.m_detail_back),
                    tint = xd.text,
                )
            }
            Text(
                text = stringResource(R.string.detail_title),
                style = MaterialTheme.typography.titleLarge,
                color = xd.text,
            )
        }

        if (task == null) {
            Column(
                modifier = Modifier
                    .fillMaxSize()
                    .padding(bottom = 72.dp),
                verticalArrangement = Arrangement.Center,
                horizontalAlignment = Alignment.CenterHorizontally,
            ) {
                EmptyState(
                    title = stringResource(R.string.detail_not_found),
                    hint = stringResource(R.string.detail_not_found_hint),
                    actionLabel = stringResource(R.string.m_detail_back),
                    onAction = onBack,
                )
            }
            return@Column
        }

        if (confirmDelete) {
            AlertDialog(
                onDismissRequest = { confirmDelete = false },
                title = { Text(stringResource(R.string.task_delete_confirm_title)) },
                text = { Text(stringResource(R.string.task_delete_confirm_body, task.name)) },
                confirmButton = {
                    TextButton(onClick = {
                        confirmDelete = false
                        onRemove(task.id)
                        onBack()
                    }) {
                        Text(stringResource(R.string.task_delete_confirm_ok), color = xd.error)
                    }
                },
                dismissButton = {
                    TextButton(onClick = { confirmDelete = false }) {
                        Text(stringResource(R.string.task_cancel))
                    }
                },
            )
        }

        Column(
            modifier = Modifier
                .fillMaxSize()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = XdSpacing.lg)
                .padding(bottom = XdSpacing.xxl),
        ) {
            // ---- 头部：名称 + 状态 + 大进度 + 主操作 ----
            Surface(
                modifier = Modifier.fillMaxWidth(),
                shape = RoundedCornerShape(XdRadius.lg),
                color = xd.surface,
                border = BorderStroke(1.dp, xd.divider),
            ) {
                Column(Modifier.padding(XdSpacing.lg)) {
                    Text(
                        text = task.name,
                        style = MaterialTheme.typography.titleLarge,
                        color = xd.text,
                    )
                    Spacer(Modifier.height(XdSpacing.sm))
                    StatusBadge(
                        label = detailStatusLabel(task.state),
                        tone = detailStatusTone(task.state),
                    )
                    Spacer(Modifier.height(XdSpacing.lg))
                    Row(verticalAlignment = Alignment.Bottom) {
                        Text(
                            text = progressPercentText(task),
                            style = MaterialTheme.typography.headlineSmall.copy(fontFeatureSettings = "tnum"),
                            color = xd.text,
                        )
                        Spacer(Modifier.weight(1f))
                        Text(
                            text = "${formatSpeed(task.speedBps)} · ${stringResource(R.string.task_eta, formatEta(task.etaSec))}",
                            style = MaterialTheme.typography.bodySmall.copy(fontFeatureSettings = "tnum"),
                            color = xd.muted,
                        )
                    }
                    Spacer(Modifier.height(XdSpacing.sm))
                    XdProgressBar(
                        progress = progressFraction(task),
                        contentDescription = "${task.name} ${progressPercentText(task)}",
                    )

                    if (task.state == TaskState.FAILED) {
                        Spacer(Modifier.height(XdSpacing.md))
                        Surface(
                            modifier = Modifier.fillMaxWidth(),
                            shape = RoundedCornerShape(XdRadius.md),
                            color = xd.error.copy(alpha = 0.12f),
                        ) {
                            Column(Modifier.padding(XdSpacing.md)) {
                                Text(
                                    text = stringResource(R.string.detail_error_title),
                                    style = MaterialTheme.typography.titleSmall,
                                    color = xd.error,
                                )
                                if (!task.error?.detail.isNullOrBlank() || task.error != null) {
                                    Spacer(Modifier.height(2.dp))
                                    // R-S5-2（2026-12-21）：失败原因套 v2 码映射标签
                                    // 「<文案>（<code>）」，原文 detail 作附加诊断；
                                    // 无 error/code 时回退引擎原文不丢信息。
                                    val ctx = LocalContext.current
                                    val errText = task.error?.let { formatActionError(ctx, it) }
                                        ?: task.error?.detail.orEmpty()
                                    Text(
                                        text = errText,
                                        style = MaterialTheme.typography.bodySmall,
                                        color = xd.text,
                                    )
                                }
                            }
                        }
                    }

                    Spacer(Modifier.height(XdSpacing.lg))
                    // 推进令③④：动作进行中（actionBusy）统一禁用全部入口，防并发重复动作；
                    // retry 入口仅 failed 态出现（契约 task.action retry 仅 state=failed 有效）。
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        val primaryLabel: Int? = when {
                            isActiveState(task.state) -> R.string.task_pause
                            task.state == TaskState.PAUSED -> R.string.task_resume
                            task.state == TaskState.FAILED -> R.string.m_card_retry
                            else -> null
                        }
                        if (primaryLabel != null) {
                            XdGradientButton(
                                text = stringResource(primaryLabel),
                                onClick = {
                                    when (primaryLabel) {
                                        R.string.task_pause -> onPause(task.id)
                                        R.string.task_resume -> onResume(task.id)
                                        else -> onRetry(task.id)
                                    }
                                },
                                enabled = !actionBusy,
                                modifier = Modifier.weight(1f),
                            )
                            Spacer(Modifier.width(XdSpacing.md))
                        }
                        if (publishRetryable == true) {
                            // S2b2 遗留项：发布失败收口后可重试发布（不重下）；资格由引擎
                            // task.get publishRetryable 判定，动作错误经 TaskErrorText 呈现。
                            OutlinedButton(
                                onClick = { onRetryPublish(task.id) },
                                enabled = !actionBusy,
                                modifier = Modifier
                                    .weight(1f)
                                    .heightIn(min = XdMinTouchTarget),
                                shape = RoundedCornerShape(XdRadius.md),
                                border = BorderStroke(1.dp, xd.accent.copy(alpha = 0.6f)),
                            ) {
                                Text(stringResource(R.string.detail_retry_publish), color = xd.text)
                            }
                            Spacer(Modifier.width(XdSpacing.md))
                        }
                        OutlinedButton(
                            onClick = { confirmDelete = true },
                            enabled = !actionBusy,
                            modifier = Modifier
                                .weight(1f)
                                .heightIn(min = XdMinTouchTarget),
                            shape = RoundedCornerShape(XdRadius.md),
                            border = BorderStroke(1.dp, xd.error.copy(alpha = 0.6f)),
                        ) {
                            Text(stringResource(R.string.task_remove), color = xd.error)
                        }
                    }
                }
            }

            Spacer(Modifier.height(XdSpacing.md))

            // ---- 指标格 ----
            val elapsedSec = ((task.completedAt ?: (System.currentTimeMillis() / 1000L)) -
                (task.startedAt ?: task.createdAt)).coerceAtLeast(0L)
            val avgSpeed = if (elapsedSec > 0L) task.completedBytes / elapsedSec else task.speedBps
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(XdSpacing.md),
            ) {
                XdMetricTile(
                    label = stringResource(R.string.detail_metric_downloaded),
                    value = "${formatBytes(task.completedBytes)} / ${
                        task.totalBytes?.let { formatBytes(it) } ?: stringResource(R.string.m_card_unknown)
                    }",
                    modifier = Modifier.weight(1f),
                )
                XdMetricTile(
                    label = stringResource(R.string.task_detail_avg_speed),
                    value = formatSpeed(avgSpeed),
                    modifier = Modifier.weight(1f),
                )
            }
            Spacer(Modifier.height(XdSpacing.md))
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(XdSpacing.md),
            ) {
                XdMetricTile(
                    label = stringResource(R.string.task_elapsed),
                    value = formatDuration(elapsedSec),
                    modifier = Modifier.weight(1f),
                )
                XdMetricTile(
                    label = stringResource(R.string.detail_metric_connections),
                    value = task.connections.toString(),
                    modifier = Modifier.weight(1f),
                )
            }

            Spacer(Modifier.height(XdSpacing.lg))

            // ---- 速度曲线占位 ----
            XdSpeedCurvePlaceholder(
                title = stringResource(R.string.detail_curve_title),
                hint = stringResource(R.string.detail_curve_placeholder),
            )

            Spacer(Modifier.height(XdSpacing.lg))

            // ---- 信息行 ----
            Surface(
                modifier = Modifier.fillMaxWidth(),
                shape = RoundedCornerShape(XdRadius.lg),
                color = xd.surface,
                border = BorderStroke(1.dp, xd.divider),
            ) {
                Column(Modifier.padding(horizontal = XdSpacing.lg, vertical = XdSpacing.sm)) {
                    XdInfoRow(
                        label = stringResource(R.string.task_detail_url),
                        value = task.targetRef,
                    )
                    XdInfoRow(
                        label = stringResource(R.string.task_detail_dir),
                        value = saveDirDisplay(task.relPath, task.name),
                    )
                    XdInfoRow(
                        label = stringResource(R.string.task_detail_created),
                        value = formatTimestamp(task.createdAt),
                    )
                    effectiveLimitBps?.let { eff ->
                        XdInfoRow(
                            label = stringResource(R.string.detail_effective_limit),
                            value = formatSpeed(eff),
                        )
                    }
                }
            }

            // ---- v2 活跃连接明细（connectionList；与 connections 配置上限并列不同义）----
            Spacer(Modifier.height(XdSpacing.md))
            Surface(
                modifier = Modifier.fillMaxWidth(),
                shape = RoundedCornerShape(XdRadius.lg),
                color = xd.surface,
                border = BorderStroke(1.dp, xd.divider),
            ) {
                Column(Modifier.padding(horizontal = XdSpacing.lg, vertical = XdSpacing.sm)) {
                    Text(
                        text = stringResource(R.string.detail_conn_title),
                        style = MaterialTheme.typography.titleSmall,
                        color = xd.text,
                    )
                    Spacer(Modifier.height(XdSpacing.xs))
                    val conns = connectionList
                    if (conns.isNullOrEmpty()) {
                        Text(
                            text = stringResource(R.string.detail_conn_empty),
                            style = MaterialTheme.typography.bodySmall,
                            color = xd.muted,
                        )
                    } else {
                        conns.forEach { conn ->
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(vertical = 2.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Text(
                                    text = conn.remote ?: conn.id,
                                    style = MaterialTheme.typography.bodySmall.copy(fontFeatureSettings = "tnum"),
                                    color = xd.text,
                                    modifier = Modifier.weight(1f),
                                )
                                Text(
                                    text = connectionStateLabel(conn.state),
                                    style = MaterialTheme.typography.labelSmall,
                                    color = xd.muted,
                                )
                                Spacer(Modifier.width(XdSpacing.sm))
                                Text(
                                    text = formatSpeed(conn.downBps),
                                    style = MaterialTheme.typography.bodySmall.copy(fontFeatureSettings = "tnum"),
                                    color = xd.muted,
                                )
                            }
                        }
                    }
                }
            }

            // ---- v2 tracker 聚合闭集观测面（include=trackers；TrackerFace 聚合，非 per-tracker announce 真值）----
            Spacer(Modifier.height(XdSpacing.md))
            Surface(
                modifier = Modifier.fillMaxWidth(),
                shape = RoundedCornerShape(XdRadius.lg),
                color = xd.surface,
                border = BorderStroke(1.dp, xd.divider),
            ) {
                Column(Modifier.padding(horizontal = XdSpacing.lg, vertical = XdSpacing.sm)) {
                    Text(
                        text = stringResource(R.string.detail_tracker_title),
                        style = MaterialTheme.typography.titleSmall,
                        color = xd.text,
                    )
                    Spacer(Modifier.height(XdSpacing.xs))
                    Text(
                        text = stringResource(R.string.detail_tracker_hint),
                        style = MaterialTheme.typography.labelSmall,
                        color = xd.muted,
                    )
                    Spacer(Modifier.height(XdSpacing.xs))
                    val entries = trackers
                    if (entries.isNullOrEmpty()) {
                        Text(
                            text = stringResource(R.string.detail_tracker_empty),
                            style = MaterialTheme.typography.bodySmall,
                            color = xd.muted,
                        )
                    } else {
                        entries.forEach { tr ->
                            Column(Modifier.fillMaxWidth().padding(vertical = 2.dp)) {
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    Text(
                                        text = tr.url,
                                        style = MaterialTheme.typography.bodySmall.copy(fontFeatureSettings = "tnum"),
                                        color = xd.text,
                                        modifier = Modifier.weight(1f),
                                    )
                                    if (tr.seeds != null || tr.peers != null) {
                                        Text(
                                            text = "S:${tr.seeds ?: "-"} P:${tr.peers ?: "-"}",
                                            style = MaterialTheme.typography.bodySmall.copy(fontFeatureSettings = "tnum"),
                                            color = xd.muted,
                                        )
                                        Spacer(Modifier.width(XdSpacing.sm))
                                    }
                                    Text(
                                        text = trackerStateLabel(tr.state),
                                        style = MaterialTheme.typography.labelSmall,
                                        color = when (tr.state) {
                                            "working" -> xd.accent
                                            "error" -> xd.error
                                            "disabled" -> xd.muted
                                            else -> xd.muted
                                        },
                                    )
                                }
                                if (!tr.lastError.isNullOrBlank()) {
                                    Text(
                                        text = tr.lastError,
                                        style = MaterialTheme.typography.labelSmall,
                                        color = xd.muted,
                                    )
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun detailStatusLabel(state: TaskState): String = stringResource(
    when (state) {
        TaskState.WAITING -> R.string.status_waiting
        TaskState.CONNECTING -> R.string.status_connecting
        TaskState.DOWNLOADING -> R.string.status_downloading
        TaskState.VERIFYING -> R.string.status_verifying
        TaskState.PAUSED -> R.string.m_card_paused
        TaskState.COMPLETED -> R.string.status_completed
        TaskState.FAILED -> R.string.m_card_failed
    },
)

/** v2 ConnectionState → 本地化标签（连接明细行）。 */
@Composable
private fun connectionStateLabel(state: ConnectionState): String = stringResource(
    when (state) {
        ConnectionState.CONNECTING -> R.string.detail_conn_state_connecting
        ConnectionState.ACTIVE -> R.string.detail_conn_state_active
        ConnectionState.IDLE -> R.string.detail_conn_state_idle
        ConnectionState.ERROR -> R.string.detail_conn_state_error
    },
)

/** v2 TrackerState（闭集 wire 字符串）→ 本地化标签；未知值按 wire 原样展示（fail-open 展示不吞）。 */
@Composable
private fun trackerStateLabel(state: String): String = when (state) {
    "idle" -> stringResource(R.string.detail_tracker_state_idle)
    "working" -> stringResource(R.string.detail_tracker_state_working)
    "error" -> stringResource(R.string.detail_tracker_state_error)
    "disabled" -> stringResource(R.string.detail_tracker_state_disabled)
    else -> state
}

private fun detailStatusTone(state: TaskState): XdStatusTone = when (state) {
    TaskState.WAITING -> XdStatusTone.NEUTRAL
    TaskState.CONNECTING -> XdStatusTone.WARNING
    TaskState.DOWNLOADING -> XdStatusTone.PRIMARY
    TaskState.VERIFYING -> XdStatusTone.WARNING
    TaskState.PAUSED -> XdStatusTone.NEUTRAL
    TaskState.COMPLETED -> XdStatusTone.ACCENT
    TaskState.FAILED -> XdStatusTone.ERROR
}
