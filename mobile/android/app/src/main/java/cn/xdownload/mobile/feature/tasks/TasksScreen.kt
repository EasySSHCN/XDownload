package cn.xdownload.mobile.feature.tasks

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Check
import androidx.compose.material.icons.outlined.MoreVert
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.FilterChip
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import cn.xdownload.mobile.R
import cn.xdownload.mobile.contract.TaskState
import cn.xdownload.mobile.contract.TaskSummary
import cn.xdownload.mobile.core.design.EmptyState
import cn.xdownload.mobile.core.design.SkeletonCard
import cn.xdownload.mobile.core.design.StatusBadge
import cn.xdownload.mobile.core.design.TaskCard
import cn.xdownload.mobile.core.design.XdRadius
import cn.xdownload.mobile.core.design.XdSpacing
import cn.xdownload.mobile.core.design.XdStatusTone
import cn.xdownload.mobile.core.design.XdTheme

@Composable
fun TasksScreen(
    state: TasksUiState,
    onFilterChange: (TaskFilter) -> Unit,
    onOpenTask: (String) -> Unit,
    onPause: (String) -> Unit,
    onResume: (String) -> Unit,
    onRetry: (String) -> Unit,
    onRemove: (String) -> Unit,
    onEmptyAction: () -> Unit,
    onRetryConnect: () -> Unit,
    onRecoverEngine: () -> Unit,
    modifier: Modifier = Modifier,
) {
    var pendingDelete by remember { mutableStateOf<TaskSummary?>(null) }
    val loadingLabel = stringResource(R.string.tasks_loading)

    pendingDelete?.let { task ->
        AlertDialog(
            onDismissRequest = { pendingDelete = null },
            title = { Text(stringResource(R.string.task_delete_confirm_title)) },
            text = { Text(stringResource(R.string.task_delete_confirm_body, task.name)) },
            confirmButton = {
                TextButton(onClick = {
                    pendingDelete = null
                    onRemove(task.id)
                }) {
                    Text(stringResource(R.string.task_delete_confirm_ok), color = XdTheme.colors.error)
                }
            },
            dismissButton = {
                TextButton(onClick = { pendingDelete = null }) {
                    Text(stringResource(R.string.task_cancel))
                }
            },
        )
    }

    Column(modifier = modifier.fillMaxSize()) {
        SummaryBar(
            totalSpeedBps = state.totalSpeedBps,
            activeCount = state.activeCount,
            totalCount = state.tasks.size,
        )
        FilterRow(state = state, onFilterChange = onFilterChange)

        // A-LC-4：:engine 连续失联超限 → degraded 持续横幅；点按「恢复」清零计数并重绑。
        if (state.engineDegraded) {
            Surface(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = XdSpacing.lg, vertical = XdSpacing.xs),
                shape = RoundedCornerShape(XdRadius.lg),
                color = XdTheme.colors.error.copy(alpha = 0.12f),
                border = BorderStroke(1.dp, XdTheme.colors.error.copy(alpha = 0.4f)),
            ) {
                Row(
                    modifier = Modifier.padding(start = XdSpacing.lg, end = XdSpacing.sm, top = XdSpacing.xs, bottom = XdSpacing.xs),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(
                        text = stringResource(R.string.tasks_engine_degraded_banner),
                        style = MaterialTheme.typography.bodySmall,
                        color = XdTheme.colors.text,
                        modifier = Modifier.weight(1f),
                    )
                    TextButton(onClick = onRecoverEngine) {
                        Text(stringResource(R.string.tasks_engine_degraded_action), color = XdTheme.colors.primaryText)
                    }
                }
            }
        }

        // 已有快照但最近一次同步失败：保留列表并显示可重试横幅（不静默展示陈旧数据）。
        if (state.syncFailed && state.tasks.isNotEmpty()) {
            Surface(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = XdSpacing.lg, vertical = XdSpacing.xs),
                shape = RoundedCornerShape(XdRadius.lg),
                color = XdTheme.colors.warning.copy(alpha = 0.12f),
                border = BorderStroke(1.dp, XdTheme.colors.warning.copy(alpha = 0.4f)),
            ) {
                Row(
                    modifier = Modifier.padding(start = XdSpacing.lg, end = XdSpacing.sm, top = XdSpacing.xs, bottom = XdSpacing.xs),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(
                        text = stringResource(R.string.tasks_engine_error_banner),
                        style = MaterialTheme.typography.bodySmall,
                        color = XdTheme.colors.text,
                        modifier = Modifier.weight(1f),
                    )
                    TextButton(onClick = onRetryConnect) {
                        Text(stringResource(R.string.tasks_retry), color = XdTheme.colors.primaryText)
                    }
                }
            }
        }

        if (state.visibleTasks.isEmpty()) {
            if (!state.loaded) {
                // 首载骨架屏（4 语言/双主题共用；语义标签供读屏播报加载状态）。
                LazyColumn(
                    modifier = Modifier
                        .fillMaxSize()
                        .semantics { contentDescription = loadingLabel },
                    contentPadding = PaddingValues(start = XdSpacing.lg, end = XdSpacing.lg, top = XdSpacing.xs, bottom = 96.dp),
                    verticalArrangement = Arrangement.spacedBy(XdSpacing.md),
                ) {
                    items(count = 3) { SkeletonCard() }
                }
            } else {
                Box(
                    modifier = Modifier
                        .fillMaxSize()
                        .padding(bottom = 72.dp),
                    contentAlignment = Alignment.Center,
                ) {
                    when {
                        state.syncFailed -> EmptyState(
                            title = stringResource(R.string.tasks_engine_error_title),
                            hint = stringResource(R.string.tasks_engine_error_hint),
                            actionLabel = stringResource(R.string.tasks_retry),
                            onAction = onRetryConnect,
                        )

                        state.filter == TaskFilter.ALL -> EmptyState(
                            title = stringResource(R.string.tasks_empty_title),
                            hint = stringResource(R.string.m_empty_hint),
                            actionLabel = stringResource(R.string.task_new_download),
                            onAction = onEmptyAction,
                        )

                        else -> EmptyState(
                            title = stringResource(R.string.tasks_empty_title),
                            hint = stringResource(R.string.tasks_empty_filter),
                        )
                    }
                }
            }
        } else {
            LazyColumn(
                modifier = Modifier.fillMaxSize(),
                contentPadding = PaddingValues(start = XdSpacing.lg, end = XdSpacing.lg, top = XdSpacing.xs, bottom = 96.dp),
                verticalArrangement = Arrangement.spacedBy(XdSpacing.md),
            ) {
                items(items = state.visibleTasks, key = { it.id }) { task ->
                    TaskItem(
                        task = task,
                        onOpen = { onOpenTask(task.id) },
                        onPause = { onPause(task.id) },
                        onResume = { onResume(task.id) },
                        onRetry = { onRetry(task.id) },
                        onDeleteRequest = { pendingDelete = task },
                    )
                }
            }
        }
    }
}

@Composable
private fun SummaryBar(
    totalSpeedBps: Long,
    activeCount: Int,
    totalCount: Int,
) {
    val xd = XdTheme.colors
    Surface(
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = XdSpacing.lg, vertical = XdSpacing.sm),
        shape = RoundedCornerShape(XdRadius.lg),
        color = xd.surface,
        border = BorderStroke(1.dp, xd.divider),
    ) {
        Row(
            modifier = Modifier.padding(horizontal = XdSpacing.lg, vertical = XdSpacing.md),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Column(Modifier.weight(1f)) {
                Text(
                    text = stringResource(R.string.m_speed_global),
                    style = MaterialTheme.typography.bodySmall,
                    color = xd.muted,
                )
                Spacer(Modifier.height(2.dp))
                Text(
                    text = formatSpeed(totalSpeedBps),
                    style = MaterialTheme.typography.titleLarge.copy(fontFeatureSettings = "tnum"),
                    color = xd.text,
                )
            }
            Column(horizontalAlignment = Alignment.End) {
                Text(
                    text = stringResource(R.string.tasks_active_badge, activeCount),
                    style = MaterialTheme.typography.labelLarge.copy(fontFeatureSettings = "tnum"),
                    color = xd.primaryText,
                )
                Spacer(Modifier.height(2.dp))
                Text(
                    text = stringResource(R.string.tasks_total_badge, totalCount),
                    style = MaterialTheme.typography.bodySmall.copy(fontFeatureSettings = "tnum"),
                    color = xd.muted,
                )
            }
        }
    }
}

@Composable
private fun FilterRow(
    state: TasksUiState,
    onFilterChange: (TaskFilter) -> Unit,
) {
    val xd = XdTheme.colors
    LazyRow(
        modifier = Modifier.fillMaxWidth(),
        contentPadding = PaddingValues(horizontal = XdSpacing.lg, vertical = XdSpacing.xs),
        horizontalArrangement = Arrangement.spacedBy(XdSpacing.sm),
    ) {
        items(items = TaskFilter.entries.toList(), key = { it.name }) { filter ->
            val selected = state.filter == filter
            val count = state.counts[filter] ?: 0
            FilterChip(
                selected = selected,
                onClick = { onFilterChange(filter) },
                label = {
                    Text(
                        text = "${filterLabel(filter)} $count",
                        style = MaterialTheme.typography.labelLarge.copy(fontFeatureSettings = "tnum"),
                        maxLines = 1,
                    )
                },
                leadingIcon = if (selected) {
                    {
                        Icon(
                            imageVector = Icons.Outlined.Check,
                            contentDescription = null,
                            modifier = Modifier.size(FilterChipDefaults.IconSize),
                            tint = xd.primaryText,
                        )
                    }
                } else {
                    null
                },
                colors = FilterChipDefaults.filterChipColors(
                    containerColor = xd.surface,
                    labelColor = xd.text,
                    selectedContainerColor = xd.primary.copy(alpha = 0.16f),
                    selectedLabelColor = xd.primaryText,
                ),
            )
        }
    }
}

@Composable
private fun filterLabel(filter: TaskFilter): String = stringResource(
    when (filter) {
        TaskFilter.ALL -> R.string.filter_all
        TaskFilter.ACTIVE -> R.string.filter_active
        TaskFilter.PAUSED -> R.string.filter_paused
        TaskFilter.COMPLETED -> R.string.filter_completed
        TaskFilter.FAILED -> R.string.filter_failed
    },
)

@Composable
private fun statusPresentation(state: TaskState): Pair<String, XdStatusTone> = when (state) {
    TaskState.WAITING -> stringResource(R.string.status_waiting) to XdStatusTone.NEUTRAL
    TaskState.CONNECTING -> stringResource(R.string.status_connecting) to XdStatusTone.WARNING
    TaskState.DOWNLOADING -> stringResource(R.string.status_downloading) to XdStatusTone.PRIMARY
    TaskState.VERIFYING -> stringResource(R.string.status_verifying) to XdStatusTone.WARNING
    TaskState.PAUSED -> stringResource(R.string.m_card_paused) to XdStatusTone.NEUTRAL
    TaskState.COMPLETED -> stringResource(R.string.status_completed) to XdStatusTone.ACCENT
    TaskState.FAILED -> stringResource(R.string.m_card_failed) to XdStatusTone.ERROR
}

@Composable
private fun taskInfoLine(task: TaskSummary): String {
    return if (task.state == TaskState.DOWNLOADING) {
        "${formatSpeed(task.speedBps)} · ${stringResource(R.string.task_eta, formatEta(task.etaSec))}"
    } else {
        "${stringResource(R.string.task_detail_created)} ${formatTimestamp(task.createdAt)}"
    }
}

@Composable
private fun TaskItem(
    task: TaskSummary,
    onOpen: () -> Unit,
    onPause: () -> Unit,
    onResume: () -> Unit,
    onRetry: () -> Unit,
    onDeleteRequest: () -> Unit,
) {
    val xd = XdTheme.colors
    var menuOpen by remember { mutableStateOf(false) }
    val status = statusPresentation(task.state)
    val unknownSize = stringResource(R.string.m_card_unknown)
    val sizeText = "${formatBytes(task.completedBytes)} / ${
        task.totalBytes?.let { formatBytes(it) } ?: unknownSize
    }"

    TaskCard(
        name = task.name,
        stateLabel = status.first,
        stateTone = status.second,
        progress = progressFraction(task),
        progressText = progressPercentText(task),
        infoLine = taskInfoLine(task),
        sizeText = sizeText,
        onClick = onOpen,
        onLongClick = onDeleteRequest,
        menuContent = {
            IconButton(onClick = { menuOpen = true }) {
                Icon(
                    imageVector = Icons.Outlined.MoreVert,
                    contentDescription = stringResource(R.string.task_menu_more),
                    tint = xd.muted,
                )
            }
            DropdownMenu(expanded = menuOpen, onDismissRequest = { menuOpen = false }) {
                if (isActiveState(task.state)) {
                    DropdownMenuItem(
                        text = { Text(stringResource(R.string.task_pause)) },
                        onClick = {
                            menuOpen = false
                            onPause()
                        },
                    )
                }
                if (task.state == TaskState.PAUSED) {
                    DropdownMenuItem(
                        text = { Text(stringResource(R.string.task_resume)) },
                        onClick = {
                            menuOpen = false
                            onResume()
                        },
                    )
                }
                if (task.state == TaskState.FAILED) {
                    DropdownMenuItem(
                        text = { Text(stringResource(R.string.m_card_retry)) },
                        onClick = {
                            menuOpen = false
                            onRetry()
                        },
                    )
                }
                DropdownMenuItem(
                    text = { Text(stringResource(R.string.task_remove), color = xd.error) },
                    onClick = {
                        menuOpen = false
                        onDeleteRequest()
                    },
                )
            }
        },
    )
}
