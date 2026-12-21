package cn.xdownload.mobile.core.design

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

/**
 * 任务卡片（组件只接收语义参数，不接收业务实体；主方案 §10.2）。
 * 名称最多两行 → 状态徽标 → 进度/百分比 → 速度/ETA/大小。
 * 点击进详情；长按进入删除确认（占位）；右上菜单由调用方以 menuContent 槽传入。
 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
fun TaskCard(
    name: String,
    stateLabel: String,
    stateTone: XdStatusTone,
    progress: Float,
    progressText: String,
    infoLine: String,
    sizeText: String,
    onClick: () -> Unit,
    onLongClick: () -> Unit,
    modifier: Modifier = Modifier,
    menuContent: @Composable () -> Unit = {},
) {
    val xd = XdTheme.colors
    val shape = RoundedCornerShape(XdRadius.lg)
    Surface(
        modifier = modifier
            .fillMaxWidth()
            .clip(shape)
            // a11y：整卡合并为一个按钮节点（名称/状态/进度/大小/信息行按顺序朗读）；
            // 右上菜单是独立可点击节点，合并语义会在该节点处止步，仍可单独聚焦。
            .semantics(mergeDescendants = true) {}
            .combinedClickable(onClick = onClick, onLongClick = onLongClick, role = Role.Button),
        shape = shape,
        color = xd.surface,
        border = BorderStroke(1.dp, xd.divider),
    ) {
        Column(Modifier.padding(XdSpacing.lg)) {
            Row(verticalAlignment = Alignment.Top) {
                Column(Modifier.weight(1f)) {
                    Text(
                        text = name,
                        style = MaterialTheme.typography.titleMedium,
                        color = xd.text,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Spacer(Modifier.height(6.dp))
                    StatusBadge(label = stateLabel, tone = stateTone)
                }
                Box {
                    menuContent()
                }
            }
            Spacer(Modifier.height(XdSpacing.md))
            Row(verticalAlignment = Alignment.Bottom) {
                Text(
                    text = progressText,
                    style = MaterialTheme.typography.titleSmall.copy(fontFeatureSettings = "tnum"),
                    color = xd.text,
                )
                Spacer(Modifier.weight(1f))
                Text(
                    text = sizeText,
                    style = MaterialTheme.typography.bodySmall.copy(fontFeatureSettings = "tnum"),
                    color = xd.muted,
                    maxLines = 1,
                )
            }
            Spacer(Modifier.height(XdSpacing.sm))
            // 进度百分比已由上方文本提供，避免合并语义下重复朗读。
            XdProgressBar(progress = progress, contentDescription = null)
            Spacer(Modifier.height(XdSpacing.sm))
            Text(
                text = infoLine,
                style = MaterialTheme.typography.bodySmall.copy(fontFeatureSettings = "tnum"),
                color = xd.muted,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}
