package cn.xdownload.mobile.feature.settings

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import cn.xdownload.mobile.AppLanguage
import cn.xdownload.mobile.AppPreferences
import cn.xdownload.mobile.BuildConfig
import cn.xdownload.mobile.R
import cn.xdownload.mobile.ThemeMode
import cn.xdownload.mobile.core.design.XdDivider
import cn.xdownload.mobile.core.design.XdRadius
import cn.xdownload.mobile.core.design.XdSettingsRow
import cn.xdownload.mobile.core.design.XdSpacing
import cn.xdownload.mobile.core.design.XdTheme

/** 「我的 / 设置」根页：版本卡 + 七个设置分组入口（外观摘要随主题/语言实时变化）。 */
@Composable
fun SettingsScreen(
    preferences: AppPreferences,
    onOpenSection: (SettingsSection) -> Unit,
    modifier: Modifier = Modifier,
) {
    val xd = XdTheme.colors
    val themeMode by preferences.themeMode.collectAsStateWithLifecycle()
    val language by preferences.language.collectAsStateWithLifecycle()
    val themeLabel = stringResource(themeLabelRes(themeMode))
    val languageLabel = stringResource(languageLabelRes(language))

    LazyColumn(
        modifier = modifier.fillMaxSize(),
        contentPadding = PaddingValues(bottom = 96.dp),
    ) {
        item {
            Text(
                text = stringResource(R.string.settings_title),
                style = MaterialTheme.typography.titleLarge,
                color = xd.text,
                modifier = Modifier.padding(horizontal = XdSpacing.lg, vertical = XdSpacing.md),
            )
        }
        item {
            Surface(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = XdSpacing.lg),
                shape = RoundedCornerShape(XdRadius.lg),
                color = xd.surface,
                border = BorderStroke(1.dp, xd.divider),
            ) {
                Column(Modifier.padding(XdSpacing.lg)) {
                    Text(
                        text = "XDownload",
                        style = MaterialTheme.typography.titleLarge,
                        color = xd.text,
                    )
                    Spacer(Modifier.height(XdSpacing.xs))
                    Text(
                        text = stringResource(R.string.settings_version_line, BuildConfig.VERSION_NAME),
                        style = MaterialTheme.typography.bodySmall.copy(fontFeatureSettings = "tnum"),
                        color = xd.muted,
                    )
                }
            }
        }
        item {
            Spacer(Modifier.height(XdSpacing.md))
        }
        item {
            Surface(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = XdSpacing.lg),
                shape = RoundedCornerShape(XdRadius.lg),
                color = xd.surface,
                border = BorderStroke(1.dp, xd.divider),
            ) {
                Column {
                    SettingsSection.entries.forEachIndexed { index, section ->
                        val summary = if (section == SettingsSection.APPEARANCE) {
                            "$themeLabel · $languageLabel"
                        } else {
                            stringResource(section.summaryRes)
                        }
                        XdSettingsRow(
                            title = stringResource(section.titleRes),
                            summary = summary,
                            icon = section.icon,
                            showChevron = true,
                            onClick = { onOpenSection(section) },
                        )
                        if (index != SettingsSection.entries.lastIndex) {
                            XdDivider(Modifier.padding(horizontal = XdSpacing.lg))
                        }
                    }
                }
            }
        }
    }
}

internal fun themeLabelRes(mode: ThemeMode): Int = when (mode) {
    ThemeMode.SYSTEM -> R.string.theme_system
    ThemeMode.LIGHT -> R.string.theme_light
    ThemeMode.DARK -> R.string.theme_dark
}

internal fun languageLabelRes(language: AppLanguage): Int = when (language) {
    AppLanguage.SYSTEM -> R.string.lang_auto
    AppLanguage.ZH_CN -> R.string.lang_zh_CN
    AppLanguage.ZH_TW -> R.string.lang_zh_TW
    AppLanguage.EN -> R.string.lang_en
    AppLanguage.KO -> R.string.lang_ko
}
