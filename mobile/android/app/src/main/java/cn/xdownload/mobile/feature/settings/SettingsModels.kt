package cn.xdownload.mobile.feature.settings

import androidx.annotation.StringRes
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Download
import androidx.compose.material.icons.outlined.Info
import androidx.compose.material.icons.outlined.Notifications
import androidx.compose.material.icons.outlined.Palette
import androidx.compose.material.icons.outlined.Storage
import androidx.compose.material.icons.outlined.SwapVert
import androidx.compose.material.icons.outlined.Wifi
import androidx.compose.ui.graphics.vector.ImageVector
import cn.xdownload.mobile.R
import cn.xdownload.mobile.contract.SettingKey

/** 「我的 / 设置」分组（主方案 §9.5）：下载 / 网络与代理 / BT / 通知与后台 / 外观 / 存储 / 关于与更新。 */
enum class SettingsSection(
    val key: String,
    @StringRes val titleRes: Int,
    @StringRes val summaryRes: Int,
    val icon: ImageVector,
) {
    DOWNLOAD("download", R.string.settings_download, R.string.settings_download_summary, Icons.Outlined.Download),
    NETWORK("network", R.string.settings_group_network, R.string.settings_network_summary, Icons.Outlined.Wifi),
    BT("bt", R.string.settings_bt, R.string.settings_bt_summary, Icons.Outlined.SwapVert),
    NOTIFY("notify", R.string.settings_group_notify, R.string.settings_notify_summary, Icons.Outlined.Notifications),
    APPEARANCE("appearance", R.string.settings_group_appearance, R.string.settings_appearance_summary, Icons.Outlined.Palette),
    STORAGE("storage", R.string.settings_group_storage, R.string.settings_storage_summary, Icons.Outlined.Storage),
    ABOUT("about", R.string.settings_group_about, R.string.settings_about_summary, Icons.Outlined.Info),
    ;

    companion object {
        fun fromKey(key: String?): SettingsSection? = entries.firstOrNull { it.key == key }
    }
}

/** 设置项描述（占位分组用）。 */
data class SettingsItem(
    @StringRes val titleRes: Int,
    @StringRes val summaryRes: Int? = null,
)

/**
 * 引擎设置最小键集（与 engine-api.schema.json 的 SettingKey / SettingsValues 一一对应）。
 * defaultTargetRef 可选 private / mediastore:downloads；当前值为 saf: 树 URI 时在页面只读显示。
 */
enum class EngineSettingField(
    val key: SettingKey,
    @StringRes val titleRes: Int,
    @StringRes val hintRes: Int,
    val editable: Boolean,
) {
    DEFAULT_TARGET_REF(
        SettingKey.DEFAULT_TARGET_REF,
        R.string.settings_default_target_ref,
        R.string.settings_default_target_ref_hint,
        true,
    ),
    DEFAULT_REL_DIR(
        SettingKey.DEFAULT_REL_DIR,
        R.string.settings_default_rel_dir,
        R.string.settings_default_rel_dir_hint,
        true,
    ),
    CONFLICT(
        SettingKey.CONFLICT,
        R.string.settings_conflict_policy,
        R.string.settings_conflict_policy_hint,
        true,
    ),
    MAX_CONCURRENT(
        SettingKey.MAX_CONCURRENT,
        R.string.settings_max_concurrent,
        R.string.settings_max_concurrent_hint,
        true,
    ),
    CONNECTIONS_PER_TASK(
        SettingKey.CONNECTIONS_PER_TASK,
        R.string.settings_connections_per_task,
        R.string.settings_connections_per_task_hint,
        true,
    ),
    GLOBAL_LIMIT_BPS(
        SettingKey.GLOBAL_LIMIT_BPS,
        R.string.settings_global_limit,
        R.string.settings_global_limit_hint,
        true,
    ),
}

/** 其余分组的占位条目（词条优先复用 internal/webui/dist/locales 已有 key）。 */
val PlaceholderItems: Map<SettingsSection, List<SettingsItem>> = mapOf(
    SettingsSection.NETWORK to listOf(
        SettingsItem(R.string.m_wifi_only, R.string.m_wifi_only_desc),
        SettingsItem(R.string.settings_item_proxy, R.string.settings_item_proxy_desc),
        SettingsItem(R.string.settings_item_tls, R.string.settings_item_tls_desc),
    ),
    SettingsSection.BT to listOf(
        SettingsItem(R.string.settings_seed_enabled),
        SettingsItem(R.string.settings_seed_rate_limit),
        SettingsItem(R.string.settings_limit_up, R.string.settings_limit_hint),
    ),
    SettingsSection.NOTIFY to listOf(
        SettingsItem(R.string.m_boot_title, R.string.m_boot_desc),
        SettingsItem(R.string.m_haptic_title, R.string.m_haptic_desc),
    ),
    SettingsSection.APPEARANCE to emptyList(),
    SettingsSection.STORAGE to listOf(
        SettingsItem(R.string.settings_item_storage_usage),
        SettingsItem(R.string.settings_item_clear_cache),
        SettingsItem(R.string.settings_item_clear_logs),
        SettingsItem(R.string.task_detail_dir),
    ),
    SettingsSection.ABOUT to listOf(
        SettingsItem(R.string.about_app_version),
        SettingsItem(R.string.m_upd_apk_only),
        SettingsItem(R.string.misc_feedback),
        SettingsItem(R.string.settings_item_license),
    ),
)
