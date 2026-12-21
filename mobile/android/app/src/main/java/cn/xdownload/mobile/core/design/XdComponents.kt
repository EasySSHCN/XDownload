package cn.xdownload.mobile.core.design

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Add
import androidx.compose.material.icons.outlined.ChevronRight
import androidx.compose.material.icons.outlined.Inbox
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Snackbar
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.semantics.ProgressBarRangeInfo
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.progressBarRangeInfo
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.foundation.layout.PaddingValues

/** 状态语义色档（颜色不作为唯一状态指示，徽标同时带文字与色点）。 */
enum class XdStatusTone { NEUTRAL, PRIMARY, ACCENT, WARNING, ERROR }

@Composable
fun StatusBadge(
    label: String,
    tone: XdStatusTone,
    modifier: Modifier = Modifier,
) {
    val xd = XdTheme.colors
    val bg: Color
    val fg: Color
    when (tone) {
        XdStatusTone.NEUTRAL -> { bg = xd.surfaceVariant; fg = xd.muted }
        XdStatusTone.PRIMARY -> { bg = xd.primary.copy(alpha = 0.14f); fg = xd.primaryText }
        XdStatusTone.ACCENT -> { bg = xd.accent.copy(alpha = 0.16f); fg = xd.accentText }
        XdStatusTone.WARNING -> { bg = xd.warning.copy(alpha = 0.16f); fg = xd.warningText }
        XdStatusTone.ERROR -> { bg = xd.error.copy(alpha = 0.16f); fg = xd.error }
    }
    Row(
        modifier = modifier
            .clip(RoundedCornerShape(XdRadius.pill))
            .background(bg)
            .padding(horizontal = XdSpacing.sm, vertical = 2.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(
            Modifier
                .size(6.dp)
                .clip(CircleShape)
                .background(fg),
        )
        Spacer(Modifier.width(XdSpacing.xs))
        Text(text = label, style = MaterialTheme.typography.labelMedium, color = fg, maxLines = 1)
    }
}

/** 进度条：可访问性语义报告百分比与状态（主方案 §11.2）。 */
@Composable
fun XdProgressBar(
    progress: Float,
    modifier: Modifier = Modifier,
    contentDescription: String? = null,
) {
    val xd = XdTheme.colors
    val clamped = progress.coerceIn(0f, 1f)
    val desc = contentDescription
    Box(
        modifier = modifier
            .fillMaxWidth()
            .height(8.dp)
            .clip(RoundedCornerShape(XdRadius.pill))
            .background(xd.surfaceVariant)
            .semantics {
                progressBarRangeInfo = ProgressBarRangeInfo(clamped, 0f..1f)
                if (desc != null) this.contentDescription = desc
            },
    ) {
        if (clamped > 0f) {
            Box(
                Modifier
                    .fillMaxHeight()
                    .fillMaxWidth(clamped)
                    .clip(RoundedCornerShape(XdRadius.pill))
                    .background(Brush.horizontalGradient(listOf(xd.primary, xd.accent))),
            )
        }
    }
}

/** 主按钮：品牌渐变（135deg 语义，横向渐变近似）。 */
@Composable
fun XdGradientButton(
    text: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
) {
    val xd = XdTheme.colors
    val brush = if (enabled) {
        Brush.horizontalGradient(listOf(xd.gradientStart, xd.gradientEnd))
    } else {
        SolidColor(xd.muted.copy(alpha = 0.35f))
    }
    Box(
        modifier = modifier
            .defaultMinSize(minHeight = XdMinTouchTarget)
            .clip(RoundedCornerShape(XdRadius.md))
            .background(brush)
            .clickable(enabled = enabled, role = Role.Button, onClick = onClick)
            .semantics { role = Role.Button },
        contentAlignment = Alignment.Center,
    ) {
        Text(
            text = text,
            color = Color.White,
            style = MaterialTheme.typography.labelLarge,
            modifier = Modifier.padding(horizontal = XdSpacing.xl, vertical = XdSpacing.md),
        )
    }
}

/** 圆形 FAB（新建下载）：渐变底 + 白色加号。 */
@Composable
fun XdFab(
    onClick: () -> Unit,
    contentDescription: String,
    modifier: Modifier = Modifier,
) {
    val xd = XdTheme.colors
    Box(
        modifier = modifier
            .size(56.dp)
            .clip(CircleShape)
            .background(Brush.linearGradient(listOf(xd.gradientStart, xd.gradientEnd)))
            .clickable(role = Role.Button, onClick = onClick)
            .semantics { this.contentDescription = contentDescription },
        contentAlignment = Alignment.Center,
    ) {
        Icon(imageVector = Icons.Outlined.Add, contentDescription = null, tint = Color.White)
    }
}

@Composable
fun XdSnackbarHost(
    hostState: SnackbarHostState,
    modifier: Modifier = Modifier,
) {
    val xd = XdTheme.colors
    SnackbarHost(hostState = hostState, modifier = modifier) { data ->
        Snackbar(
            snackbarData = data,
            shape = RoundedCornerShape(XdRadius.md),
            containerColor = if (xd.isDark) xd.surfaceVariant else Color(0xFF1C1E21),
            contentColor = Color.White,
        )
    }
}

@Composable
fun XdSectionHeader(
    title: String,
    modifier: Modifier = Modifier,
) {
    Text(
        text = title,
        style = MaterialTheme.typography.titleSmall,
        color = XdTheme.colors.primaryText,
        modifier = modifier.padding(horizontal = XdSpacing.lg, vertical = XdSpacing.sm),
    )
}

/** 空态：简插画（图标占位）+ 引导文案 + 可选引导按钮。 */
@Composable
fun EmptyState(
    title: String,
    hint: String,
    modifier: Modifier = Modifier,
    actionLabel: String? = null,
    onAction: (() -> Unit)? = null,
) {
    val xd = XdTheme.colors
    Column(
        modifier = modifier
            .fillMaxWidth()
            .padding(XdSpacing.xxl),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Icon(
            imageVector = Icons.Outlined.Inbox,
            contentDescription = null,
            tint = xd.muted,
            modifier = Modifier.size(56.dp),
        )
        Spacer(Modifier.height(XdSpacing.lg))
        Text(text = title, style = MaterialTheme.typography.titleMedium, color = xd.text, textAlign = TextAlign.Center)
        Spacer(Modifier.height(XdSpacing.sm))
        Text(text = hint, style = MaterialTheme.typography.bodyMedium, color = xd.muted, textAlign = TextAlign.Center)
        if (actionLabel != null && onAction != null) {
            Spacer(Modifier.height(XdSpacing.lg))
            Button(
                onClick = onAction,
                colors = ButtonDefaults.buttonColors(containerColor = xd.primary, contentColor = xd.onPrimary),
            ) {
                Text(text = actionLabel)
            }
        }
    }
}

/** 骨架卡片（首载占位，主方案 §9.2/§10.2）：纯视觉占位，语义由外层容器补充。 */
@Composable
fun SkeletonCard(modifier: Modifier = Modifier) {
    val xd = XdTheme.colors
    Surface(
        modifier = modifier.fillMaxWidth(),
        shape = RoundedCornerShape(XdRadius.lg),
        color = xd.surface,
        border = BorderStroke(1.dp, xd.divider),
    ) {
        Column(Modifier.padding(XdSpacing.lg)) {
            Box(
                Modifier
                    .fillMaxWidth(0.6f)
                    .height(16.dp)
                    .clip(RoundedCornerShape(XdRadius.sm))
                    .background(xd.surfaceVariant),
            )
            Spacer(Modifier.height(XdSpacing.sm))
            Box(
                Modifier
                    .fillMaxWidth(0.3f)
                    .height(12.dp)
                    .clip(RoundedCornerShape(XdRadius.pill))
                    .background(xd.surfaceVariant),
            )
            Spacer(Modifier.height(XdSpacing.lg))
            Box(
                Modifier
                    .fillMaxWidth()
                    .height(8.dp)
                    .clip(RoundedCornerShape(XdRadius.pill))
                    .background(xd.surfaceVariant),
            )
            Spacer(Modifier.height(XdSpacing.sm))
            Box(
                Modifier
                    .fillMaxWidth(0.5f)
                    .height(12.dp)
                    .clip(RoundedCornerShape(XdRadius.sm))
                    .background(xd.surfaceVariant),
            )
        }
    }
}

/** 设置行：标题 + 当前值摘要/说明副文案 + 可选尾控件；最小触控高度 56dp。 */
@Composable
fun XdSettingsRow(
    title: String,
    modifier: Modifier = Modifier,
    summary: String? = null,
    icon: ImageVector? = null,
    trailing: (@Composable () -> Unit)? = null,
    enabled: Boolean = true,
    showChevron: Boolean = false,
    onClick: (() -> Unit)? = null,
) {
    val xd = XdTheme.colors
    val clickModifier = if (onClick != null) {
        Modifier.clickable(enabled = enabled, role = Role.Button, onClick = onClick)
    } else {
        Modifier
    }
    Row(
        modifier = modifier
            .fillMaxWidth()
            .then(clickModifier)
            .defaultMinSize(minHeight = 56.dp)
            .padding(horizontal = XdSpacing.lg, vertical = XdSpacing.md),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (icon != null) {
            Icon(
                imageVector = icon,
                contentDescription = null,
                tint = if (enabled) xd.muted else xd.muted.copy(alpha = 0.5f),
                modifier = Modifier.size(22.dp),
            )
            Spacer(Modifier.width(XdSpacing.md))
        }
        Column(Modifier.weight(1f)) {
            Text(
                text = title,
                style = MaterialTheme.typography.bodyLarge,
                color = if (enabled) xd.text else xd.muted,
            )
            if (!summary.isNullOrEmpty()) {
                Spacer(Modifier.height(2.dp))
                Text(
                    text = summary,
                    style = MaterialTheme.typography.bodySmall,
                    color = xd.muted,
                )
            }
        }
        if (trailing != null) {
            Spacer(Modifier.width(XdSpacing.sm))
            trailing()
        } else if (showChevron) {
            Icon(
                imageVector = Icons.Outlined.ChevronRight,
                contentDescription = null,
                tint = xd.muted,
            )
        }
    }
}

@Composable
fun XdDivider(modifier: Modifier = Modifier) {
    Box(
        modifier
            .fillMaxWidth()
            .height(1.dp)
            .background(XdTheme.colors.divider),
    )
}

/** 指标格：标签 + 等宽数值。 */
@Composable
fun XdMetricTile(
    label: String,
    value: String,
    modifier: Modifier = Modifier,
) {
    val xd = XdTheme.colors
    Column(
        modifier = modifier
            .clip(RoundedCornerShape(XdRadius.md))
            .background(xd.surfaceVariant)
            .padding(XdSpacing.md),
    ) {
        Text(text = label, style = MaterialTheme.typography.bodySmall, color = xd.muted, maxLines = 1)
        Spacer(Modifier.height(XdSpacing.xs))
        Text(
            text = value,
            style = MaterialTheme.typography.titleSmall.copy(fontFeatureSettings = "tnum"),
            color = xd.text,
            maxLines = 1,
        )
    }
}

/** 信息行：标签 + 完整值（链接/目录/时间不截断换行显示）。 */
@Composable
fun XdInfoRow(
    label: String,
    value: String,
    modifier: Modifier = Modifier,
) {
    val xd = XdTheme.colors
    Column(modifier = modifier.fillMaxWidth().padding(vertical = XdSpacing.sm)) {
        Text(text = label, style = MaterialTheme.typography.bodySmall, color = xd.muted)
        Spacer(Modifier.height(2.dp))
        Text(text = value, style = MaterialTheme.typography.bodyMedium, color = xd.text)
    }
}

/** 速度曲线占位：Canvas 虚线基线 + 文案（真实 1 Hz 采样曲线待接引擎后绘制）。 */
@Composable
fun XdSpeedCurvePlaceholder(
    title: String,
    hint: String,
    modifier: Modifier = Modifier,
) {
    val xd = XdTheme.colors
    Surface(
        modifier = modifier.fillMaxWidth(),
        shape = RoundedCornerShape(XdRadius.lg),
        color = xd.surface,
        border = BorderStroke(1.dp, xd.divider),
    ) {
        Column(Modifier.padding(XdSpacing.lg)) {
            Text(text = title, style = MaterialTheme.typography.titleSmall, color = xd.text)
            Spacer(Modifier.height(XdSpacing.md))
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .height(120.dp)
                    .clip(RoundedCornerShape(XdRadius.sm))
                    .background(xd.surfaceVariant),
                contentAlignment = Alignment.Center,
            ) {
                Canvas(
                    modifier = Modifier
                        .fillMaxSize()
                        .padding(horizontal = XdSpacing.md, vertical = XdSpacing.lg),
                ) {
                    val mid = size.height / 2f
                    drawLine(
                        color = xd.divider,
                        start = androidx.compose.ui.geometry.Offset(0f, mid),
                        end = androidx.compose.ui.geometry.Offset(size.width, mid),
                        strokeWidth = 2.dp.toPx(),
                        pathEffect = PathEffect.dashPathEffect(floatArrayOf(12f, 12f)),
                    )
                }
                Text(text = hint, style = MaterialTheme.typography.bodySmall, color = xd.muted)
            }
        }
    }
}

/** 统一内容边距（16dp）。 */
val XdScreenPadding = PaddingValues(horizontal = XdSpacing.lg, vertical = XdSpacing.md)
