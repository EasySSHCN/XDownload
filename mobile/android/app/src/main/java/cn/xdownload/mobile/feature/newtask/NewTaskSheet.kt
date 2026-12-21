package cn.xdownload.mobile.feature.newtask

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import cn.xdownload.mobile.R
import cn.xdownload.mobile.contract.ChecksumAlgo
import cn.xdownload.mobile.contract.ChecksumSpec
import cn.xdownload.mobile.contract.ConflictPolicy
import cn.xdownload.mobile.contract.ProbeKind
import cn.xdownload.mobile.contract.ProbeResult
import cn.xdownload.mobile.core.design.XdGradientButton
import cn.xdownload.mobile.core.design.XdMinTouchTarget
import cn.xdownload.mobile.core.design.XdRadius
import cn.xdownload.mobile.core.design.XdSpacing
import cn.xdownload.mobile.core.design.XdTheme
import cn.xdownload.mobile.data.EngineException
import cn.xdownload.mobile.feature.tasks.formatActionError
import cn.xdownload.mobile.feature.tasks.formatBytes
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/**
 * 新建任务 bottom sheet（主方案 §9.4 的 P1 轻量版）：
 * 多行 URL 输入 + 保存位置（应用私有 / 公共下载目录）+ 冲突策略 + 空输入校验 + 调用仓库添加
 * （真实引擎 task.add）并回到列表。应用私有传 "private"；公共下载目录传
 * "mediastore:downloads"（MediaStore Downloads → Download/XDownload/）。
 * 公共目录去掉「询问」冲突选项（引擎对 host 目标 ask 返回 E_UNSUPPORTED）。
 * 命中私有目标同名冲突（E_CONFLICT + E04_ASK）时弹三选一：重命名 / 覆盖 / 跳过，
 * 选定后以显式 conflict 重提同一 URL 与选项；取消保持 sheet 不提交。
 */
@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun NewTaskSheet(
    onDismiss: () -> Unit,
    onAdded: (Int) -> Unit,
    onSubmit: suspend (
        urls: List<String>,
        conflict: ConflictPolicy?,
        targetRef: String?,
        checksum: ChecksumSpec?,
        forceHls: Boolean,
    ) -> NewTaskSubmitResult,
    /** v2 url.probe（新建页输入停顿后自动调用，Q5）；探查失败由 sheet 内部呈现，不阻断提交。 */
    onProbe: suspend (String) -> ProbeResult,
    errorText: String? = null,
    onClearError: () -> Unit = {},
    initialText: String = "",
) {
    val xd = XdTheme.colors
    val context = LocalContext.current
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    val scope = rememberCoroutineScope()
    // 分享预填：初值取 initialText；调用方以 key(代次) 重建弹层来实现“重复分享替换内容”。
    var input by rememberSaveable { mutableStateOf(initialText) }
    var showError by rememberSaveable { mutableStateOf(false) }
    var conflict by rememberSaveable { mutableStateOf<String?>(null) }
    var storage by rememberSaveable { mutableStateOf(TARGET_PRIVATE) }
    // v1 现有字段：options.checksum（algo + expected）与 urls[].kind（显式 HLS）。
    var checksumAlgoWire by rememberSaveable { mutableStateOf<String?>(null) }
    var checksumExpected by rememberSaveable { mutableStateOf("") }
    var forceHls by rememberSaveable { mutableStateOf(false) }
    // v2 自动探查（Q5，默认 ON）：输入停顿 800ms 后对首条 http(s) 链接调用 url.probe。
    var probeEnabled by rememberSaveable { mutableStateOf(true) }
    var probeRunning by remember { mutableStateOf(false) }
    var probeResult by remember { mutableStateOf<ProbeResult?>(null) }
    var probeError by remember { mutableStateOf<String?>(null) }
    var submitting by remember { mutableStateOf(false) }
    var showAskDialog by remember { mutableStateOf(false) }
    val checksumAlgo = checksumAlgoWire?.let { ChecksumAlgo.fromWire(it) }
    val checksumInvalid = checksumAlgo != null && !isValidChecksumHex(checksumAlgo, checksumExpected)

    // 探查目标：输入的首条 http(s) 链接（多行时只探第一条；ftp/magnet 不探查）。
    val probeUrl = input.split('\n', '\r')
        .map { it.trim() }
        .firstOrNull { it.isNotEmpty() }
        ?.takeIf { it.startsWith("http://") || it.startsWith("https://") }

    LaunchedEffect(probeUrl, probeEnabled) {
        if (!probeEnabled || probeUrl == null) {
            probeResult = null
            probeError = null
            probeRunning = false
            return@LaunchedEffect
        }
        probeRunning = true
        delay(800)
        probeResult = try {
            val r = onProbe(probeUrl)
            probeError = null
            // kind 仅建议值（用户可改）：建议 HLS 时自动选中“强制 HLS”chip。
            if (r.kind == ProbeKind.HLS) forceHls = true
            r
        } catch (e: EngineException) {
            probeError = formatActionError(context, e.error)
            null
        } catch (t: Throwable) {
            probeError = t.message ?: t.javaClass.simpleName
            null
        }
        probeRunning = false
    }

    fun submit(overrideConflict: ConflictPolicy? = null) {
        val urls = input.split('\n', '\r').map { it.trim() }.filter { it.isNotEmpty() }
        if (urls.isEmpty()) {
            showError = true
            return
        }
        if (checksumInvalid) return
        if (submitting) return
        if (errorText != null) onClearError()
        submitting = true
        val checksum = buildChecksumSpec(checksumAlgo, checksumExpected)
        scope.launch {
            val parsedConflict = overrideConflict ?: conflict?.let { ConflictPolicy.fromWire(it) }
            val result = onSubmit(urls, parsedConflict, storage, checksum, forceHls)
            submitting = false
            when (result) {
                is NewTaskSubmitResult.Added -> {
                    showAskDialog = false
                    if (result.count >= 0) onAdded(result.count)
                }
                NewTaskSubmitResult.AskConflict -> showAskDialog = true
                NewTaskSubmitResult.Failed -> Unit
            }
        }
    }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = sheetState,
        containerColor = xd.surface,
        contentColor = xd.text,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .imePadding()
                .padding(horizontal = XdSpacing.lg)
                .padding(bottom = XdSpacing.xl),
        ) {
            Text(
                text = stringResource(R.string.m_new_title),
                style = MaterialTheme.typography.titleLarge,
                color = xd.text,
            )
            Spacer(Modifier.height(XdSpacing.md))

            OutlinedTextField(
                value = input,
                onValueChange = { value ->
                    input = value
                    if (showError && value.isNotBlank()) showError = false
                    if (errorText != null) onClearError()
                },
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(min = 128.dp),
                placeholder = { Text(stringResource(R.string.m_new_url_ph)) },
                isError = showError,
                supportingText = if (showError) {
                    { Text(stringResource(R.string.new_url_required), color = xd.error) }
                } else {
                    null
                },
                minLines = 4,
                maxLines = 8,
                colors = OutlinedTextFieldDefaults.colors(
                    focusedBorderColor = xd.primary,
                    unfocusedBorderColor = xd.divider,
                    cursorColor = xd.primary,
                    focusedContainerColor = xd.surface,
                    unfocusedContainerColor = xd.surface,
                    focusedTextColor = xd.text,
                    unfocusedTextColor = xd.text,
                    focusedPlaceholderColor = xd.muted,
                    unfocusedPlaceholderColor = xd.muted,
                ),
            )

            if (!errorText.isNullOrBlank()) {
                Spacer(Modifier.height(XdSpacing.xs))
                Text(
                    text = errorText,
                    style = MaterialTheme.typography.bodySmall,
                    color = xd.error,
                )
            }

            // ---- v2 自动探查（Q5：默认 ON；输入停顿后 url.probe，结果仅建议值）----
            Spacer(Modifier.height(XdSpacing.sm))
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    text = stringResource(R.string.new_probe_toggle),
                    style = MaterialTheme.typography.bodySmall,
                    color = xd.muted,
                    modifier = Modifier.weight(1f),
                )
                Switch(
                    checked = probeEnabled,
                    onCheckedChange = { probeEnabled = it },
                )
            }
            if (probeEnabled && probeUrl != null) {
                when {
                    probeRunning -> Text(
                        text = stringResource(R.string.new_probe_running),
                        style = MaterialTheme.typography.bodySmall,
                        color = xd.muted,
                    )
                    probeError != null -> Text(
                        text = probeError.orEmpty(),
                        style = MaterialTheme.typography.bodySmall,
                        color = xd.error,
                    )
                    probeResult != null -> probeResult?.let { r ->
                        val kindLabel = stringResource(
                            when (r.kind) {
                                ProbeKind.HTTP -> R.string.probe_kind_http
                                ProbeKind.HLS -> R.string.probe_kind_hls
                                ProbeKind.UNKNOWN -> R.string.probe_kind_unknown
                            },
                        )
                        Text(
                            text = buildString {
                                append(stringResource(R.string.probe_label_kind)).append(": ").append(kindLabel)
                                r.statusCode?.let { append(" · ").append(stringResource(R.string.probe_label_status)).append(": ").append(it) }
                                r.totalBytes?.let { append(" · ").append(stringResource(R.string.probe_label_size)).append(": ").append(formatBytes(it)) }
                                r.fileNameHint?.let { append(" · ").append(stringResource(R.string.probe_label_filename)).append(": ").append(it) }
                            },
                            style = MaterialTheme.typography.bodySmall,
                            color = xd.primaryText,
                        )
                    }
                }
            }

            Spacer(Modifier.height(XdSpacing.md))

            // 链接类型：自动（省略 kind，由引擎按 .m3u8 后缀识别）或强制 HLS（urls[].kind=hls）。
            Text(
                text = stringResource(R.string.new_kind_title),
                style = MaterialTheme.typography.titleSmall,
                color = xd.text,
            )
            Spacer(Modifier.height(XdSpacing.xs))
            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(XdSpacing.sm),
                verticalArrangement = Arrangement.spacedBy(XdSpacing.xs),
            ) {
                listOf(false to R.string.new_kind_auto, true to R.string.new_kind_hls).forEach { (forced, labelRes) ->
                    FilterChip(
                        selected = forceHls == forced,
                        onClick = {
                            forceHls = forced
                            if (errorText != null) onClearError()
                        },
                        label = {
                            Text(
                                text = stringResource(labelRes),
                                style = MaterialTheme.typography.labelLarge,
                            )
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

            Spacer(Modifier.height(XdSpacing.md))

            // 保存位置：应用私有（默认，targetRef 省略）或公共下载目录（mediastore:downloads）。
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(RoundedCornerShape(XdRadius.md))
                    .background(xd.surfaceVariant)
                    .padding(horizontal = XdSpacing.md, vertical = XdSpacing.md),
            ) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Icon(
                        imageVector = Icons.Outlined.Folder,
                        contentDescription = null,
                        tint = xd.muted,
                        modifier = Modifier.size(20.dp),
                    )
                    Spacer(Modifier.width(XdSpacing.sm))
                    Text(
                        text = stringResource(R.string.m_new_save_to),
                        style = MaterialTheme.typography.bodySmall,
                        color = xd.muted,
                    )
                }
                Spacer(Modifier.height(XdSpacing.xs))
                val storageOptions: List<Pair<String, Int>> = listOf(
                    TARGET_PRIVATE to R.string.m_new_storage_private,
                    TARGET_MEDIASTORE_DOWNLOADS to R.string.m_new_storage_public,
                )
                FlowRow(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(XdSpacing.sm),
                    verticalArrangement = Arrangement.spacedBy(XdSpacing.xs),
                ) {
                    storageOptions.forEach { (wire, labelRes) ->
                        FilterChip(
                            selected = storage == wire,
                            onClick = {
                                storage = wire
                                // 公共目录不支持「询问」：切到 host 目标时清掉已选的 ask。
                                if (isHostTargetRef(wire) && conflict == ConflictPolicy.ASK.wire) {
                                    conflict = null
                                }
                                if (errorText != null) onClearError()
                            },
                            label = {
                                Text(
                                    text = stringResource(labelRes),
                                    style = MaterialTheme.typography.labelLarge,
                                )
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
                Spacer(Modifier.height(XdSpacing.xs))
                Text(
                    text = if (isHostTargetRef(storage)) {
                        "Download/XDownload/"
                    } else {
                        stringResource(R.string.m_new_storage_private_hint)
                    },
                    style = MaterialTheme.typography.bodySmall,
                    color = xd.muted,
                )
            }

            Spacer(Modifier.height(XdSpacing.md))
            Text(
                text = stringResource(R.string.m_new_conflict),
                style = MaterialTheme.typography.titleSmall,
                color = xd.text,
            )
            Spacer(Modifier.height(XdSpacing.xs))

            val conflictOptions: List<Pair<String?, Int>> = conflictChoicesFor(storage).map { policy ->
                policy?.wire to conflictChoiceLabelRes(policy)
            }
            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(XdSpacing.sm),
                verticalArrangement = Arrangement.spacedBy(XdSpacing.xs),
            ) {
                conflictOptions.forEach { (wire, labelRes) ->
                    val selected = conflict == wire
                    FilterChip(
                        selected = selected,
                        onClick = { conflict = wire },
                        label = {
                            Text(
                                text = stringResource(labelRes),
                                style = MaterialTheme.typography.labelLarge,
                            )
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
            if (isHostTargetRef(storage)) {
                Spacer(Modifier.height(XdSpacing.xs))
                Text(
                    text = stringResource(R.string.new_conflict_ask_host_disabled),
                    style = MaterialTheme.typography.bodySmall,
                    color = xd.muted,
                )
            }

            Spacer(Modifier.height(XdSpacing.md))
            Text(
                text = stringResource(R.string.new_checksum_title),
                style = MaterialTheme.typography.titleSmall,
                color = xd.text,
            )
            Spacer(Modifier.height(XdSpacing.xs))
            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(XdSpacing.sm),
                verticalArrangement = Arrangement.spacedBy(XdSpacing.xs),
            ) {
                CHECKSUM_CHOICES.forEach { choice ->
                    val wire = choice?.wire
                    val selected = checksumAlgoWire == wire
                    FilterChip(
                        selected = selected,
                        onClick = {
                            checksumAlgoWire = wire
                            if (wire == null) checksumExpected = ""
                            if (errorText != null) onClearError()
                        },
                        label = {
                            Text(
                                text = choice?.wire?.uppercase() ?: stringResource(R.string.new_checksum_none),
                                style = MaterialTheme.typography.labelLarge,
                            )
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
            if (checksumAlgo != null) {
                Spacer(Modifier.height(XdSpacing.xs))
                val checksumError = checksumExpected.isNotEmpty() && !isValidChecksumHex(checksumAlgo, checksumExpected)
                OutlinedTextField(
                    value = checksumExpected,
                    onValueChange = { value ->
                        checksumExpected = value
                        if (errorText != null) onClearError()
                    },
                    modifier = Modifier.fillMaxWidth(),
                    placeholder = {
                        Text(
                            stringResource(
                                R.string.new_checksum_expected_ph,
                                checksumAlgo.wire.uppercase(),
                            ),
                        )
                    },
                    isError = checksumError,
                    supportingText = {
                        Text(
                            text = stringResource(R.string.new_checksum_hint, checksumHexLength(checksumAlgo)),
                            color = if (checksumError) xd.error else xd.muted,
                        )
                    },
                    singleLine = true,
                    colors = OutlinedTextFieldDefaults.colors(
                        focusedBorderColor = xd.primary,
                        unfocusedBorderColor = xd.divider,
                        cursorColor = xd.primary,
                        focusedContainerColor = xd.surface,
                        unfocusedContainerColor = xd.surface,
                        focusedTextColor = xd.text,
                        unfocusedTextColor = xd.text,
                        focusedPlaceholderColor = xd.muted,
                        unfocusedPlaceholderColor = xd.muted,
                    ),
                )
            }

            Spacer(Modifier.height(XdSpacing.xs))
            Text(
                text = stringResource(R.string.new_options_placeholder),
                style = MaterialTheme.typography.bodySmall,
                color = xd.muted,
            )

            Spacer(Modifier.height(XdSpacing.lg))
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                OutlinedButton(
                    onClick = onDismiss,
                    modifier = Modifier
                        .weight(1f)
                        .heightIn(min = XdMinTouchTarget),
                    shape = RoundedCornerShape(XdRadius.md),
                ) {
                    Text(stringResource(R.string.m_new_cancel))
                }
                Spacer(Modifier.width(XdSpacing.md))
                XdGradientButton(
                    text = stringResource(R.string.m_new_add),
                    onClick = { submit() },
                    enabled = !submitting && !checksumInvalid,
                    modifier = Modifier.weight(1f),
                )
            }
        }
    }

    if (showAskDialog) {
        AlertDialog(
            onDismissRequest = { showAskDialog = false },
            title = { Text(stringResource(R.string.new_conflict_ask_title)) },
            text = { Text(stringResource(R.string.new_conflict_ask_message)) },
            confirmButton = {
                TextButton(
                    onClick = {
                        showAskDialog = false
                        submit(overrideConflict = ConflictPolicy.RENAME)
                    },
                    enabled = !submitting,
                ) { Text(stringResource(R.string.m_new_conflict_rename)) }
            },
            dismissButton = {
                Row {
                    TextButton(
                        onClick = {
                            showAskDialog = false
                            submit(overrideConflict = ConflictPolicy.OVERWRITE)
                        },
                        enabled = !submitting,
                    ) { Text(stringResource(R.string.m_new_conflict_overwrite)) }
                    TextButton(
                        onClick = {
                            showAskDialog = false
                            submit(overrideConflict = ConflictPolicy.SKIP)
                        },
                        enabled = !submitting,
                    ) { Text(stringResource(R.string.new_conflict_skip)) }
                    TextButton(
                        onClick = { showAskDialog = false },
                        enabled = !submitting,
                    ) { Text(stringResource(R.string.m_new_cancel)) }
                }
            },
        )
    }
}

private fun conflictChoiceLabelRes(policy: ConflictPolicy?): Int = when (policy) {
    null -> R.string.m_new_conflict_default
    ConflictPolicy.ASK -> R.string.m_new_conflict_ask
    ConflictPolicy.RENAME -> R.string.m_new_conflict_rename
    ConflictPolicy.OVERWRITE -> R.string.m_new_conflict_overwrite
    ConflictPolicy.SKIP -> R.string.new_conflict_skip
}
