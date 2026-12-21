package cn.xdownload.mobile

import android.content.Context
import android.content.SharedPreferences
import android.content.res.Configuration
import android.os.LocaleList
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import java.util.Locale

/** 外观主题模式（主方案 §10.3）：浅色 / 深色 / 跟随系统。 */
enum class ThemeMode(val storageKey: String) {
    SYSTEM("system"),
    LIGHT("light"),
    DARK("dark"),
    ;

    companion object {
        fun fromStorage(value: String?): ThemeMode = entries.firstOrNull { it.storageKey == value } ?: SYSTEM
    }
}

/** 应用语言（主方案 §9.5 / §11.1）：跟随系统 / 简中 / 繁中 / English / 한국어。 */
enum class AppLanguage(val storageKey: String, val tag: String) {
    SYSTEM("system", ""),
    ZH_CN("zh-CN", "zh-CN"),
    ZH_TW("zh-TW", "zh-TW"),
    EN("en", "en"),
    KO("ko", "ko"),
    ;

    companion object {
        fun fromStorage(value: String?): AppLanguage = entries.firstOrNull { it.storageKey == value } ?: SYSTEM
    }
}

/**
 * 轻量偏好存储（SharedPreferences + StateFlow）。
 * 主题 / 语言 / 后续设置项统一走这里，避免 ViewModel 持有 Context。
 */
class AppPreferences private constructor(private val prefs: SharedPreferences) {

    private val _themeMode = MutableStateFlow(ThemeMode.fromStorage(prefs.getString(KEY_THEME, null)))
    val themeMode: StateFlow<ThemeMode> = _themeMode.asStateFlow()

    private val _language = MutableStateFlow(AppLanguage.fromStorage(prefs.getString(KEY_LANGUAGE, null)))
    val language: StateFlow<AppLanguage> = _language.asStateFlow()

    fun setThemeMode(mode: ThemeMode) {
        prefs.edit().putString(KEY_THEME, mode.storageKey).apply()
        _themeMode.value = mode
    }

    fun setLanguage(language: AppLanguage) {
        prefs.edit().putString(KEY_LANGUAGE, language.storageKey).apply()
        _language.value = language
    }

    /** 通知权限用途说明是否已经展示过（首次运行先说明用途，再弹系统授权框）。 */
    fun isNotifRationaleSeen(): Boolean = prefs.getBoolean(KEY_NOTIF_RATIONALE_SEEN, false)

    fun setNotifRationaleSeen() {
        prefs.edit().putBoolean(KEY_NOTIF_RATIONALE_SEEN, true).apply()
    }

    /** 是否曾发起过系统通知权限请求（用于区分「首次」与「永久未授予」，见 NotifPermissionPolicy）。 */
    fun isNotifPermissionRequested(): Boolean = prefs.getBoolean(KEY_NOTIF_PERMISSION_REQUESTED, false)

    fun setNotifPermissionRequested() {
        prefs.edit().putBoolean(KEY_NOTIF_PERMISSION_REQUESTED, true).apply()
    }

    companion object {
        const val PREFS_NAME = "xd_prefs"
        internal const val KEY_THEME = "theme_mode"
        internal const val KEY_LANGUAGE = "language"
        internal const val KEY_NOTIF_RATIONALE_SEEN = "notif_rationale_seen"
        internal const val KEY_NOTIF_PERMISSION_REQUESTED = "notif_permission_requested"

        fun create(context: Context): AppPreferences =
            AppPreferences(context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE))
    }
}

/**
 * 语言包装：在 Activity.attachBaseContext 中按持久化语言创建本地化 Context。
 * 系统模式直接返回原 Context（跟随系统资源限定符）；
 * 设置模式切换后调用 Activity.recreate()，Compose 的 stringResource 读取新的 Resources。
 */
object LocaleHelper {
    fun wrap(base: Context): Context {
        val prefs = base.getSharedPreferences(AppPreferences.PREFS_NAME, Context.MODE_PRIVATE)
        val language = AppLanguage.fromStorage(prefs.getString(AppPreferences.KEY_LANGUAGE, null))
        if (language == AppLanguage.SYSTEM) return base
        val locale = Locale.forLanguageTag(language.tag)
        val config = Configuration(base.resources.configuration)
        config.setLocales(LocaleList(locale))
        return base.createConfigurationContext(config)
    }
}
