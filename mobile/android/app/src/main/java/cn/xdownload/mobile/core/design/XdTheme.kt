package cn.xdownload.mobile.core.design

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Shapes
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import cn.xdownload.mobile.ThemeMode

/**
 * 设计 Token（主方案 §10.1，品牌色沿用旧手机版规范）：
 * primary #8B5CF6 / accent #22C55E / bg #F6F7F9 | #0F1115 / surface #FFFFFF | #171A20。
 * 说明：token 真源后续由 mobile/contracts/tokens.json 生成 XdColors.kt；本增量先手写落点，
 * 数值与 §10.1 表一致，迁移到生成器时保持语义名不变。
 */
object XdPalette {
    val Primary = Color(0xFF8B5CF6)
    val OnPrimary = Color(0xFFFFFFFF)
    val PrimaryTextLight = Color(0xFF6D28D9)
    val PrimaryTextDark = Color(0xFFC4B5FD)

    val Accent = Color(0xFF22C55E)
    val AccentTextLight = Color(0xFF15803D)
    val AccentTextDark = Color(0xFF22C55E)

    val BackgroundLight = Color(0xFFF6F7F9)
    val BackgroundDark = Color(0xFF0F1115)
    val SurfaceLight = Color(0xFFFFFFFF)
    val SurfaceDark = Color(0xFF171A20)
    val SurfaceVariantLight = Color(0xFFEEF0F4)
    val SurfaceVariantDark = Color(0xFF20242C)

    val TextLight = Color(0xFF1C1E21)
    val TextDark = Color(0xFFE5E7EB)
    val MutedLight = Color(0xFF6B7280)
    val MutedDark = Color(0xFF9CA3AF)

    val DividerLight = Color(0x14000000) // rgba(0,0,0,.08)
    val DividerDark = Color(0x14FFFFFF)  // rgba(255,255,255,.08)

    val Warning = Color(0xFFF0961E)
    val WarningTextLight = Color(0xFFB45309)
    val WarningTextDark = Color(0xFFF0961E)

    val ErrorLight = Color(0xFFE05A5A)
    val ErrorDark = Color(0xFFF87171)

    // 主按钮渐变 linear-gradient(135deg,#8B5CF6,#22C55E)
    val GradientStart = Color(0xFF8B5CF6)
    val GradientEnd = Color(0xFF22C55E)
}

@Immutable
data class XdColors(
    val primary: Color,
    val onPrimary: Color,
    val primaryText: Color,
    val accent: Color,
    val accentText: Color,
    val background: Color,
    val surface: Color,
    val surfaceVariant: Color,
    val text: Color,
    val muted: Color,
    val divider: Color,
    val warning: Color,
    val warningText: Color,
    val error: Color,
    val gradientStart: Color,
    val gradientEnd: Color,
    val isDark: Boolean,
)

val LightXdColors = XdColors(
    primary = XdPalette.Primary,
    onPrimary = XdPalette.OnPrimary,
    primaryText = XdPalette.PrimaryTextLight,
    accent = XdPalette.Accent,
    accentText = XdPalette.AccentTextLight,
    background = XdPalette.BackgroundLight,
    surface = XdPalette.SurfaceLight,
    surfaceVariant = XdPalette.SurfaceVariantLight,
    text = XdPalette.TextLight,
    muted = XdPalette.MutedLight,
    divider = XdPalette.DividerLight,
    warning = XdPalette.Warning,
    warningText = XdPalette.WarningTextLight,
    error = XdPalette.ErrorLight,
    gradientStart = XdPalette.GradientStart,
    gradientEnd = XdPalette.GradientEnd,
    isDark = false,
)

val DarkXdColors = XdColors(
    primary = XdPalette.Primary,
    onPrimary = XdPalette.OnPrimary,
    primaryText = XdPalette.PrimaryTextDark,
    accent = XdPalette.Accent,
    accentText = XdPalette.AccentTextDark,
    background = XdPalette.BackgroundDark,
    surface = XdPalette.SurfaceDark,
    surfaceVariant = XdPalette.SurfaceVariantDark,
    text = XdPalette.TextDark,
    muted = XdPalette.MutedDark,
    divider = XdPalette.DividerDark,
    warning = XdPalette.Warning,
    warningText = XdPalette.WarningTextDark,
    error = XdPalette.ErrorDark,
    gradientStart = XdPalette.GradientStart,
    gradientEnd = XdPalette.GradientEnd,
    isDark = true,
)

/** 间距（4 的倍数）：4 / 8 / 12 / 16 / 24 / 32。 */
object XdSpacing {
    val xs = 4.dp
    val sm = 8.dp
    val md = 12.dp
    val lg = 16.dp
    val xl = 24.dp
    val xxl = 32.dp
}

/** 圆角：8 / 12 / 16 / pill。 */
object XdRadius {
    val sm = 8.dp
    val md = 12.dp
    val lg = 16.dp
    val pill = 50
}

/** 触控目标下限（Android ≥ 48dp）。 */
val XdMinTouchTarget = 48.dp

/** 数字等宽样式（tabular-nums）。 */
val XdNumericTextStyle = TextStyle(fontFeatureSettings = "tnum")

private val XdShapes = Shapes(
    extraSmall = RoundedCornerShape(8.dp),
    small = RoundedCornerShape(8.dp),
    medium = RoundedCornerShape(12.dp),
    large = RoundedCornerShape(16.dp),
    extraLarge = RoundedCornerShape(24.dp),
)

private val XdTypography = Typography(
    headlineSmall = TextStyle(fontWeight = FontWeight.SemiBold, fontSize = 22.sp, lineHeight = 28.sp),
    titleLarge = TextStyle(fontWeight = FontWeight.SemiBold, fontSize = 20.sp, lineHeight = 26.sp),
    titleMedium = TextStyle(fontWeight = FontWeight.SemiBold, fontSize = 16.sp, lineHeight = 22.sp),
    titleSmall = TextStyle(fontWeight = FontWeight.SemiBold, fontSize = 14.sp, lineHeight = 20.sp),
    bodyLarge = TextStyle(fontWeight = FontWeight.Normal, fontSize = 16.sp, lineHeight = 24.sp),
    bodyMedium = TextStyle(fontWeight = FontWeight.Normal, fontSize = 14.sp, lineHeight = 20.sp),
    bodySmall = TextStyle(fontWeight = FontWeight.Normal, fontSize = 12.sp, lineHeight = 16.sp),
    labelLarge = TextStyle(fontWeight = FontWeight.SemiBold, fontSize = 14.sp, lineHeight = 20.sp),
    labelMedium = TextStyle(fontWeight = FontWeight.Medium, fontSize = 12.sp, lineHeight = 16.sp),
    labelSmall = TextStyle(fontWeight = FontWeight.Medium, fontSize = 12.sp, lineHeight = 16.sp),
    // 最小字号 12（主方案 §10.1）
)

val LocalXdColors = staticCompositionLocalOf { LightXdColors }

object XdTheme {
    val colors: XdColors
        @Composable get() = LocalXdColors.current
}

@Composable
fun XdTheme(
    themeMode: ThemeMode = ThemeMode.SYSTEM,
    content: @Composable () -> Unit,
) {
    val dark = when (themeMode) {
        ThemeMode.SYSTEM -> isSystemInDarkTheme()
        ThemeMode.LIGHT -> false
        ThemeMode.DARK -> true
    }
    val xd = if (dark) DarkXdColors else LightXdColors
    val materialColors = if (dark) {
        darkColorScheme(
            primary = xd.primary,
            onPrimary = xd.onPrimary,
            secondary = xd.accent,
            onSecondary = Color.White,
            background = xd.background,
            onBackground = xd.text,
            surface = xd.surface,
            onSurface = xd.text,
            surfaceVariant = xd.surfaceVariant,
            onSurfaceVariant = xd.muted,
            outline = xd.muted,
            error = xd.error,
            onError = Color.White,
        )
    } else {
        lightColorScheme(
            primary = xd.primary,
            onPrimary = xd.onPrimary,
            secondary = xd.accent,
            onSecondary = Color.White,
            background = xd.background,
            onBackground = xd.text,
            surface = xd.surface,
            onSurface = xd.text,
            surfaceVariant = xd.surfaceVariant,
            onSurfaceVariant = xd.muted,
            outline = xd.muted,
            error = xd.error,
            onError = Color.White,
        )
    }
    CompositionLocalProvider(LocalXdColors provides xd) {
        MaterialTheme(
            colorScheme = materialColors,
            typography = XdTypography,
            shapes = XdShapes,
            content = content,
        )
    }
}
