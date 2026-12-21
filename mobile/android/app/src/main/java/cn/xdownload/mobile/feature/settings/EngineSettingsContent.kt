package cn.xdownload.mobile.feature.settings

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Add
import androidx.compose.material.icons.outlined.Remove
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.RadioButton
import androidx.compose.material3.RadioButtonDefaults
import androidx.compose.material3.Slider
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
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import cn.xdownload.mobile.R
import cn.xdownload.mobile.contract.ConflictPolicy
import cn.xdownload.mobile.contract.ErrorObject
import cn.xdownload.mobile.contract.SettingsValues
import cn.xdownload.mobile.core.design.XdDivider
import cn.xdownload.mobile.core.design.XdGradientButton
import cn.xdownload.mobile.core.design.XdRadius
import cn.xdownload.mobile.core.design.XdSpacing
import cn.xdownload.mobile.core.design.XdTheme
import cn.xdownload.mobile.feature.tasks.formatActionError
import kotlin.math.roundToInt

/**
 * 「下载」分组的真实引擎设置页：读取 settings.get，编辑后经 settings.patch 提交。
 * defaultTargetRef 可在应用私有 / 公共下载目录之间切换；当前值为 SAF 树 URI 时只读显示。
 */
@Composable
internal fun EngineSettingsContent(
    viewModel: SettingsViewModel,
    onMessage: (String) -> Unit,
    modifier: Modifier = Modifier,
) {
    val xd = XdTheme.colors
    val context = LocalContext.current
    val state by viewModel.uiState.collectAsStateWithLifecycle()
    var resetTick by remember { mutableStateOf(0) }

    LaunchedEffect(viewModel) {
        viewModel.events.collect { event ->
            when (event) {
                SettingsEvent.Saved -> onMessage(context.getString(R.string.settings_engine_saved))
                is SettingsEvent.SaveFailed -> {
                    resetTick++
                    onMessage(
                        context.getString(
                            R.string.settings_engine_save_failed_rollback,
                            formatActionError(context, event.error),
                        ),
                    )
                }
                SettingsEvent.ReloadedAfterConflict -> {
                    resetTick++
                    onMessage(context.getString(R.string.settings_engine_conflict_reloaded))
                }
            }
        }
    }
    LaunchedEffect(Unit) { viewModel.load(force = true) }

    val loadedValues = state.values
    when {
        loadedValues != null -> {
            val values = loadedValues
            val controlsEnabled = !state.saving && !state.loading
            Column(
                modifier = modifier
                    .fillMaxSize()
                    .verticalScroll(rememberScrollState())
                    .padding(horizontal = XdSpacing.lg),
            ) {
                if (state.loading || state.saving) {
                    LinearProgressIndicator(
                        modifier = Modifier.fillMaxWidth(),
                        color = xd.primary,
                        trackColor = xd.surfaceVariant,
                    )
                    Text(
                        text = stringResource(
                            if (state.saving) R.string.settings_engine_saving
                            else R.string.settings_engine_loading,
                        ),
                        style = MaterialTheme.typography.bodySmall,
                        color = xd.muted,
                        modifier = Modifier.padding(vertical = XdSpacing.xs),
                    )
                } else {
                    Spacer(Modifier.height(XdSpacing.sm))
                }
                state.loadError?.let { error ->
                    LoadErrorBanner(error = error, onRetry = viewModel::retryLoad)
                    Spacer(Modifier.height(XdSpacing.sm))
                }
                TargetRefCard(
                    values = values,
                    enabled = controlsEnabled,
                    onSelect = viewModel::setDefaultTargetRef,
                )
                Spacer(Modifier.height(XdSpacing.md))
                RelDirCard(
                    values = values,
                    resetTick = resetTick,
                    enabled = controlsEnabled,
                    onSubmit = viewModel::updateDefaultRelDir,
                )
                Spacer(Modifier.height(XdSpacing.md))
                ConflictCard(
                    values = values,
                    enabled = controlsEnabled,
                    onSelect = viewModel::setConflict,
                )
                Spacer(Modifier.height(XdSpacing.md))
                MaxConcurrentCard(
                    values = values,
                    enabled = controlsEnabled,
                    onValueChange = viewModel::setMaxConcurrent,
                )
                Spacer(Modifier.height(XdSpacing.md))
                ConnectionsCard(
                    values = values,
                    resetTick = resetTick,
                    enabled = controlsEnabled,
                    onValueChange = viewModel::setConnectionsPerTask,
                )
                Spacer(Modifier.height(XdSpacing.md))
                GlobalLimitCard(
                    values = values,
                    resetTick = resetTick,
                    enabled = controlsEnabled,
                    onApply = viewModel::setGlobalLimitBps,
                )
                Spacer(Modifier.height(XdSpacing.xl))
            }
        }

        state.loading -> LoadingBlock(modifier)

        state.loadError != null -> LoadFailedBlock(
            error = state.loadError,
            onRetry = viewModel::retryLoad,
            modifier = modifier,
        )

        else -> LoadingBlock(modifier)
    }
}

@Composable
private fun LoadingBlock(modifier: Modifier = Modifier) {
    val xd = XdTheme.colors
    Box(modifier = modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
        Column(horizontalAlignment = Alignment.CenterHorizontally) {
            CircularProgressIndicator(color = xd.primary)
            Spacer(Modifier.height(XdSpacing.md))
            Text(
                text = stringResource(R.string.settings_engine_loading),
                style = MaterialTheme.typography.bodyMedium,
                color = xd.muted,
            )
        }
    }
}

@Composable
private fun LoadFailedBlock(
    error: ErrorObject?,
    onRetry: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val xd = XdTheme.colors
    val context = LocalContext.current
    Column(
        modifier = modifier
            .fillMaxSize()
            .padding(XdSpacing.xl),
        verticalArrangement = Arrangement.Center,
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Text(
            text = stringResource(R.string.settings_engine_load_failed),
            style = MaterialTheme.typography.titleMedium,
            color = xd.text,
        )
        Spacer(Modifier.height(XdSpacing.sm))
        Text(
            text = formatActionError(context, error),
            style = MaterialTheme.typography.bodySmall,
            color = xd.muted,
            textAlign = TextAlign.Center,
        )
        Spacer(Modifier.height(XdSpacing.lg))
        XdGradientButton(
            text = stringResource(R.string.settings_engine_retry),
            onClick = onRetry,
        )
    }
}

@Composable
private fun LoadErrorBanner(error: ErrorObject, onRetry: () -> Unit) {
    val xd = XdTheme.colors
    val context = LocalContext.current
    Surface(
        modifier = Modifier
            .fillMaxWidth()
            .padding(top = XdSpacing.sm),
        shape = RoundedCornerShape(XdRadius.lg),
        color = xd.surface,
        border = BorderStroke(1.dp, xd.divider),
    ) {
        Column(Modifier.padding(horizontal = XdSpacing.lg, vertical = XdSpacing.md)) {
            Text(
                text = stringResource(R.string.settings_engine_load_failed),
                style = MaterialTheme.typography.bodyLarge,
                color = xd.text,
            )
            Text(
                text = formatActionError(context, error),
                style = MaterialTheme.typography.bodySmall,
                color = xd.muted,
            )
            TextButton(onClick = onRetry) {
                Text(stringResource(R.string.settings_engine_retry))
            }
        }
    }
}

@Composable
private fun SettingCard(
    field: EngineSettingField,
    content: @Composable () -> Unit,
) {
    val xd = XdTheme.colors
    Surface(
        modifier = Modifier.fillMaxWidth(),
        shape = RoundedCornerShape(XdRadius.lg),
        color = xd.surface,
        border = BorderStroke(1.dp, xd.divider),
    ) {
        Column(Modifier.padding(XdSpacing.lg)) {
            Text(
                text = stringResource(field.titleRes),
                style = MaterialTheme.typography.bodyLarge,
                color = xd.text,
            )
            Spacer(Modifier.height(2.dp))
            Text(
                text = stringResource(field.hintRes),
                style = MaterialTheme.typography.bodySmall,
                color = xd.muted,
            )
            Spacer(Modifier.height(XdSpacing.md))
            content()
        }
    }
}

@Composable
private fun TargetRefCard(
    values: SettingsValues,
    enabled: Boolean,
    onSelect: (String) -> Unit,
) {
    val xd = XdTheme.colors
    val choices = listOf(
        TARGET_REF_PRIVATE to R.string.settings_target_private,
        TARGET_REF_MEDIASTORE_DOWNLOADS to R.string.settings_target_mediastore,
    )
    SettingCard(EngineSettingField.DEFAULT_TARGET_REF) {
        Column(Modifier.fillMaxWidth()) {
            choices.forEachIndexed { index, (wire, labelRes) ->
                SettingChoiceRow(
                    label = stringResource(labelRes),
                    selected = values.defaultTargetRef == wire,
                    enabled = enabled,
                    onClick = { onSelect(wire) },
                )
                if (index != choices.lastIndex) XdDivider()
            }
            if (isSafTargetRef(values.defaultTargetRef)) {
                Spacer(Modifier.height(XdSpacing.xs))
                Text(
                    text = stringResource(R.string.settings_target_saf_current),
                    style = MaterialTheme.typography.bodySmall,
                    color = xd.muted,
                )
                Spacer(Modifier.height(2.dp))
                Text(
                    text = values.defaultTargetRef,
                    style = MaterialTheme.typography.bodySmall,
                    color = xd.text,
                )
                Spacer(Modifier.height(XdSpacing.xs))
                Text(
                    text = stringResource(R.string.settings_target_saf_hint),
                    style = MaterialTheme.typography.bodySmall,
                    color = xd.muted,
                )
            }
        }
    }
}

@Composable
private fun RelDirCard(
    values: SettingsValues,
    resetTick: Int,
    enabled: Boolean,
    onSubmit: (String) -> Boolean,
) {
    val xd = XdTheme.colors
    var draft by remember { mutableStateOf(values.defaultRelDir) }
    var invalid by remember { mutableStateOf(false) }

    LaunchedEffect(values.defaultRelDir, resetTick) {
        draft = values.defaultRelDir
        invalid = false
    }

    SettingCard(EngineSettingField.DEFAULT_REL_DIR) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            OutlinedTextField(
                value = draft,
                onValueChange = {
                    draft = it
                    invalid = false
                },
                modifier = Modifier.weight(1f),
                enabled = enabled,
                singleLine = true,
                isError = invalid,
                placeholder = { Text(stringResource(R.string.settings_rel_dir_placeholder)) },
            )
            Spacer(Modifier.width(XdSpacing.sm))
            OutlinedButton(
                onClick = {
                    if (onSubmit(draft)) {
                        invalid = false
                        draft = normalizeRelDir(draft) ?: draft
                    } else {
                        invalid = true
                    }
                },
                enabled = enabled,
            ) {
                Text(stringResource(R.string.settings_apply))
            }
        }
        if (invalid) {
            Spacer(Modifier.height(XdSpacing.xs))
            Text(
                text = stringResource(R.string.settings_rel_dir_invalid),
                style = MaterialTheme.typography.bodySmall,
                color = xd.error,
            )
        }
    }
}

@Composable
private fun ConflictCard(
    values: SettingsValues,
    enabled: Boolean,
    onSelect: (ConflictPolicy) -> Unit,
) {
    SettingCard(EngineSettingField.CONFLICT) {
        Column {
            ConflictPolicy.entries.forEachIndexed { index, policy ->
                SettingChoiceRow(
                    label = stringResource(conflictPolicyLabelRes(policy)),
                    selected = values.conflict == policy,
                    enabled = enabled,
                    onClick = { onSelect(policy) },
                )
                if (index != ConflictPolicy.entries.lastIndex) XdDivider()
            }
        }
    }
}

@Composable
private fun SettingChoiceRow(
    label: String,
    selected: Boolean,
    enabled: Boolean,
    onClick: () -> Unit,
) {
    val xd = XdTheme.colors
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .clickable(enabled = enabled, role = Role.RadioButton, onClick = onClick)
            .padding(vertical = XdSpacing.sm),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        RadioButton(
            selected = selected,
            onClick = null,
            enabled = enabled,
            colors = RadioButtonDefaults.colors(
                selectedColor = xd.primary,
                unselectedColor = xd.muted,
            ),
        )
        Spacer(Modifier.width(XdSpacing.sm))
        Text(
            text = label,
            style = MaterialTheme.typography.bodyLarge,
            color = if (enabled) xd.text else xd.muted,
        )
    }
}

@Composable
private fun MaxConcurrentCard(
    values: SettingsValues,
    enabled: Boolean,
    onValueChange: (Long) -> Unit,
) {
    SettingCard(EngineSettingField.MAX_CONCURRENT) {
        NumericStepper(
            value = values.maxConcurrent,
            enabled = enabled,
            canDecrease = values.maxConcurrent > 1,
            canIncrease = values.maxConcurrent < 16,
            onDecrease = { onValueChange(values.maxConcurrent - 1) },
            onIncrease = { onValueChange(values.maxConcurrent + 1) },
        )
    }
}

@Composable
private fun NumericStepper(
    value: Long,
    enabled: Boolean,
    canDecrease: Boolean,
    canIncrease: Boolean,
    onDecrease: () -> Unit,
    onIncrease: () -> Unit,
) {
    val xd = XdTheme.colors
    Row(
        modifier = Modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.End,
    ) {
        IconButton(onClick = onDecrease, enabled = enabled && canDecrease) {
            Icon(
                imageVector = Icons.Outlined.Remove,
                contentDescription = stringResource(R.string.settings_decrease),
                tint = if (enabled && canDecrease) xd.text else xd.muted,
            )
        }
        Text(
            text = value.toString(),
            style = MaterialTheme.typography.titleMedium.copy(fontFeatureSettings = "tnum"),
            color = xd.text,
            textAlign = TextAlign.Center,
            modifier = Modifier.width(56.dp),
        )
        IconButton(onClick = onIncrease, enabled = enabled && canIncrease) {
            Icon(
                imageVector = Icons.Outlined.Add,
                contentDescription = stringResource(R.string.settings_increase),
                tint = if (enabled && canIncrease) xd.text else xd.muted,
            )
        }
    }
}

@Composable
private fun ConnectionsCard(
    values: SettingsValues,
    resetTick: Int,
    enabled: Boolean,
    onValueChange: (Long) -> Unit,
) {
    val xd = XdTheme.colors
    var sliderValue by remember { mutableStateOf<Float?>(null) }

    LaunchedEffect(values.connectionsPerTask, resetTick) {
        sliderValue = null
    }

    SettingCard(EngineSettingField.CONNECTIONS_PER_TASK) {
        Column(Modifier.fillMaxWidth()) {
            Text(
                text = values.connectionsPerTask.toString(),
                style = MaterialTheme.typography.titleMedium.copy(fontFeatureSettings = "tnum"),
                color = xd.text,
                textAlign = TextAlign.Center,
                modifier = Modifier.fillMaxWidth(),
            )
            Slider(
                value = sliderValue ?: values.connectionsPerTask.toFloat(),
                onValueChange = { sliderValue = it },
                onValueChangeFinished = {
                    val chosen = (sliderValue ?: values.connectionsPerTask.toFloat())
                        .roundToInt()
                        .coerceIn(1, 64)
                        .toLong()
                    sliderValue = null
                    onValueChange(chosen)
                },
                valueRange = 1f..64f,
                steps = 62,
                enabled = enabled,
            )
        }
    }
}

@Composable
private fun GlobalLimitCard(
    values: SettingsValues,
    resetTick: Int,
    enabled: Boolean,
    onApply: (Long) -> Unit,
) {
    val xd = XdTheme.colors
    var draft by remember { mutableStateOf(bpsToKbCeil(values.globalLimitBps).toString()) }
    var invalid by remember { mutableStateOf(false) }

    LaunchedEffect(values.globalLimitBps, resetTick) {
        draft = bpsToKbCeil(values.globalLimitBps).toString()
        invalid = false
    }

    SettingCard(EngineSettingField.GLOBAL_LIMIT_BPS) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            OutlinedTextField(
                value = draft,
                onValueChange = {
                    draft = it
                    invalid = false
                },
                modifier = Modifier.weight(1f),
                enabled = enabled,
                singleLine = true,
                isError = invalid,
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
            )
            Spacer(Modifier.width(XdSpacing.sm))
            OutlinedButton(
                onClick = {
                    val kb = draft.trim().toLongOrNull()
                    val bps = kb?.let { kbToBps(it) }
                    if (bps == null) {
                        invalid = true
                    } else {
                        invalid = false
                        onApply(bps)
                    }
                },
                enabled = enabled,
            ) {
                Text(stringResource(R.string.settings_apply))
            }
        }
        if (invalid) {
            Spacer(Modifier.height(XdSpacing.xs))
            Text(
                text = stringResource(R.string.settings_limit_invalid),
                style = MaterialTheme.typography.bodySmall,
                color = xd.error,
            )
        }
        Spacer(Modifier.height(XdSpacing.xs))
        Text(
            text = stringResource(R.string.settings_global_limit_current, values.globalLimitBps),
            style = MaterialTheme.typography.bodySmall.copy(fontFeatureSettings = "tnum"),
            color = xd.muted,
        )
    }
}
