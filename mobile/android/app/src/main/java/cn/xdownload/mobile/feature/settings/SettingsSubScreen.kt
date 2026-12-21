package cn.xdownload.mobile.feature.settings

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.RadioButton
import androidx.compose.material3.RadioButtonDefaults
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import cn.xdownload.mobile.AppLanguage
import cn.xdownload.mobile.AppPreferences
import cn.xdownload.mobile.R
import cn.xdownload.mobile.ThemeMode
import cn.xdownload.mobile.core.design.XdDivider
import cn.xdownload.mobile.core.design.XdRadius
import cn.xdownload.mobile.core.design.XdSectionHeader
import cn.xdownload.mobile.core.design.XdSettingsRow
import cn.xdownload.mobile.core.design.XdSpacing
import cn.xdownload.mobile.core.design.XdTheme

/**
 * 设置二级页：
 *  - 下载：真实引擎设置（settings.get / settings.patch，共 6 个冻结键）；
 *  - 外观：主题（浅/深/跟随）+ 语言（自动/简中/繁中/English/한국어）可用；
 *  - 其余分组：占位条目列表（点按提示占位），后续增量接入真实设置读写。
 */
@Composable
fun SettingsSubScreen(
    sectionKey: String?,
    preferences: AppPreferences,
    settingsViewModel: SettingsViewModel,
    onBack: () -> Unit,
    onRecreate: () -> Unit,
    onMessage: (String) -> Unit,
    modifier: Modifier = Modifier,
) {
    val xd = XdTheme.colors
    val context = LocalContext.current
    val section = SettingsSection.fromKey(sectionKey)
    val themeMode by preferences.themeMode.collectAsStateWithLifecycle()
    val language by preferences.language.collectAsStateWithLifecycle()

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
                text = section?.let { stringResource(it.titleRes) } ?: stringResource(R.string.settings_title),
                style = MaterialTheme.typography.titleLarge,
                color = xd.text,
            )
        }

        when {
            section == null -> {
                Text(
                    text = stringResource(R.string.settings_section_missing),
                    style = MaterialTheme.typography.bodyMedium,
                    color = xd.muted,
                    modifier = Modifier.padding(XdSpacing.lg),
                )
            }

            section == SettingsSection.DOWNLOAD -> {
                EngineSettingsContent(
                    viewModel = settingsViewModel,
                    onMessage = onMessage,
                    modifier = Modifier.fillMaxSize(),
                )
            }

            section == SettingsSection.NOTIFY -> {
                NotifySettingsContent(modifier = Modifier.fillMaxSize())
            }

            section == SettingsSection.APPEARANCE -> {
                Column(
                    modifier = Modifier
                        .fillMaxSize()
                        .verticalScroll(rememberScrollState())
                        .padding(horizontal = XdSpacing.lg),
                ) {
                    XdSectionHeader(stringResource(R.string.settings_theme))
                    Surface(
                        modifier = Modifier.fillMaxWidth(),
                        shape = RoundedCornerShape(XdRadius.lg),
                        color = xd.surface,
                        border = BorderStroke(1.dp, xd.divider),
                    ) {
                        Column {
                            ThemeMode.entries.forEachIndexed { index, mode ->
                                ChoiceRow(
                                    label = stringResource(themeLabelRes(mode)),
                                    selected = themeMode == mode,
                                    onClick = { preferences.setThemeMode(mode) },
                                )
                                if (index != ThemeMode.entries.lastIndex) XdDivider()
                            }
                        }
                    }

                    Spacer(Modifier.height(XdSpacing.lg))

                    XdSectionHeader(stringResource(R.string.settings_language))
                    Surface(
                        modifier = Modifier.fillMaxWidth(),
                        shape = RoundedCornerShape(XdRadius.lg),
                        color = xd.surface,
                        border = BorderStroke(1.dp, xd.divider),
                    ) {
                        Column {
                            AppLanguage.entries.forEachIndexed { index, lang ->
                                ChoiceRow(
                                    label = stringResource(languageLabelRes(lang)),
                                    selected = language == lang,
                                    onClick = {
                                        if (language != lang) {
                                            preferences.setLanguage(lang)
                                            onRecreate()
                                        }
                                    },
                                )
                                if (index != AppLanguage.entries.lastIndex) XdDivider()
                            }
                        }
                    }

                    Spacer(Modifier.height(XdSpacing.sm))
                    Text(
                        text = stringResource(R.string.settings_language_restart_hint),
                        style = MaterialTheme.typography.bodySmall,
                        color = xd.muted,
                        modifier = Modifier.padding(horizontal = XdSpacing.lg, vertical = XdSpacing.xs),
                    )
                    Spacer(Modifier.height(XdSpacing.xl))
                }
            }

            else -> {
                val items = PlaceholderItems[section].orEmpty()
                Column(
                    modifier = Modifier
                        .fillMaxSize()
                        .verticalScroll(rememberScrollState())
                        .padding(horizontal = XdSpacing.lg),
                ) {
                    Surface(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(top = XdSpacing.sm),
                        shape = RoundedCornerShape(XdRadius.lg),
                        color = xd.surface,
                        border = BorderStroke(1.dp, xd.divider),
                    ) {
                        Column {
                            items.forEachIndexed { index, item ->
                                XdSettingsRow(
                                    title = stringResource(item.titleRes),
                                    summary = item.summaryRes?.let { stringResource(it) },
                                    trailing = {
                                        Text(
                                            text = stringResource(R.string.settings_placeholder_badge),
                                            style = MaterialTheme.typography.labelMedium,
                                            color = xd.muted,
                                            modifier = Modifier
                                                .clip(RoundedCornerShape(XdRadius.pill))
                                                .background(xd.surfaceVariant)
                                                .padding(horizontal = XdSpacing.sm, vertical = 2.dp),
                                        )
                                    },
                                    onClick = { onMessage(context.getString(R.string.placeholder_coming_soon)) },
                                )
                                if (index != items.lastIndex) {
                                    XdDivider(Modifier.padding(horizontal = XdSpacing.lg))
                                }
                            }
                        }
                    }
                    Spacer(Modifier.height(XdSpacing.md))
                    Text(
                        text = stringResource(R.string.settings_sub_placeholder),
                        style = MaterialTheme.typography.bodySmall,
                        color = xd.muted,
                        modifier = Modifier.padding(horizontal = XdSpacing.lg),
                    )
                    Spacer(Modifier.height(XdSpacing.xl))
                }
            }
        }
    }
}

@Composable
private fun ChoiceRow(
    label: String,
    selected: Boolean,
    onClick: () -> Unit,
) {
    val xd = XdTheme.colors
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .defaultMinSize(minHeight = 56.dp)
            .clickable(role = Role.RadioButton, onClick = onClick)
            .padding(horizontal = XdSpacing.lg, vertical = XdSpacing.sm),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        RadioButton(
            selected = selected,
            onClick = null,
            colors = RadioButtonDefaults.colors(selectedColor = xd.primary, unselectedColor = xd.muted),
        )
        Spacer(Modifier.width(XdSpacing.md))
        Text(
            text = label,
            style = MaterialTheme.typography.bodyLarge,
            color = xd.text,
        )
    }
}
